package app

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/urmzd/humagen-sdk/orchestration/runtime"
	"github.com/urmzd/humagen-sdk/orchestration/signature"

	"github.com/urmzd/humagen/internal/egressscope"
	"github.com/urmzd/humagen/internal/guardtest"
	"github.com/urmzd/humagen/internal/platform"
	"github.com/urmzd/humagen/internal/webhooktest"
	"github.com/urmzd/humagen/pkg/accounts"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/integrations/github"
	"github.com/urmzd/humagen/pkg/projects"
	"github.com/urmzd/humagen/pkg/runs"
	"github.com/urmzd/humagen/pkg/state"
)

const guardTenant = "acme"

// githubEnv is a production-shaped environment for the GitHub client:
// primary sign-in maps no GitHub login to a person, so every run it starts
// acts for nobody.
func githubEnv(home string) map[string]string {
	vars := map[string]string{
		EnvGitHubToken: "ghs-env", EnvGitHubSecret: "env-github-secret-of-16-bytes", EnvGitHubOwners: "acme",
		EnvGitHubInstallation: "101", EnvGitHubLogin: "humagen[bot]",
	}
	if home != "" {
		vars[EnvGitHubHome] = home
	}
	return vars
}

// guardedEnvPlatform starts a primary sign-in platform whose model requests
// go through the real chat transport to a fake guard, with the built-in
// agents on a guarded Anthropic declaration, and seeds the environment's
// clients as the server does at start. before runs first, on the empty
// workspace.
func guardedEnvPlatform(t *testing.T, vars map[string]string, before func(*platform.Platform)) (*platform.Platform, *guardtest.Models) {
	t.Helper()
	m := guardtest.Start(t)
	var p *platform.Platform
	registry := platform.NewProtectedChat(m.Guard, m.Scope(func(ctx context.Context) egressscope.Scope { return p.ModelEgressScope(ctx) }), slog.New(slog.DiscardHandler), nil)
	block, keys := m.Anthropic()
	registry.Declare("anthropic", "anthropic", block, keys)
	refs, err := secretRefs("", guardTenant, envOf(vars))
	if err != nil {
		t.Fatal(err)
	}
	fake := github.NewFake()
	pr := github.Context{}
	pr.Subject.Number, pr.Subject.Title, pr.Subject.State = 815, "Show agents inside background tasks", "open"
	pr.Subject.Head.SHA, pr.Subject.Head.Ref = strings.Repeat("ab", 20), "feat/background-agents"
	pr.Subject.User.Login, pr.Subject.User.ID = "octocat", 583231
	if err := fake.SeedContext(github.Ref{Owner: "acme", Repo: "site", Number: 815}, pr); err != nil {
		t.Fatal(err)
	}
	policy, err := auth.ParsePolicy("test", "role operator { allow write on runs }\ngrant operator to anyone")
	if err != nil {
		t.Fatal(err)
	}
	p, err = platform.New(platform.Config{Policy: policy,
		Workspace: t.TempDir(), ClientInterval: -1, StopGrace: 2 * time.Second,
		RequirePrimaryPerson: true, ProtectedChat: registry, DeclaredKinds: map[string]string{"anthropic": "anthropic"},
		TestBuiltinProvider: "anthropic", TestBuiltinModel: "claude-sonnet-5-5",
		Env:        func(name string) (string, bool) { v, ok := vars[name]; return v, ok },
		SecretRefs: refs,
		GitHubAPI:  func(string) github.API { return fake },
	})
	if err != nil {
		t.Fatal(err)
	}
	member, err := p.People.SignIn(t.Context(), guardTenant, "https://issuer.test", "octocat")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Accounts.Link(guardTenant, accounts.Account{Surface: accounts.GitHub, Subject: member, ID: "583231", Login: "octocat"}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- p.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("platform shutdown: %v", err)
		}
	})
	if err := p.EnsureBuiltins(ctx, guardTenant); err != nil {
		t.Fatal(err)
	}
	if before != nil {
		before(p)
	}
	if err := seedClients(ctx, p, guardTenant, envOf(vars), true); err != nil {
		t.Fatal(err)
	}
	return p, m
}

// mentionReview posts "@humagen review please" on acme/site#815, signed with
// the environment's secret, and waits for the run it starts to end.
func mentionReview(t *testing.T, p *platform.Platform, vars map[string]string) runs.Run {
	t.Helper()
	body := `{"action":"created","installation":{"id":101},"repository":{"full_name":"acme/site","name":"site","owner":{"login":"acme"}},` +
		`"sender":{"login":"octocat","type":"User","id":583231},"issue":{"number":815,"pull_request":{"url":"https://api.github.com/repos/acme/site/pulls/815"}},` +
		`"comment":{"id":1815,"body":"@humagen review please","user":{"login":"octocat","id":583231},"author_association":"COLLABORATOR"}}`
	mac := hmac.New(sha256.New, []byte(vars[EnvGitHubSecret]))
	mac.Write([]byte(body))
	r := httptest.NewRequest(http.MethodPost, "/connectors/github", strings.NewReader(body))
	r.Header.Set(signature.HeaderGitHubSignature, "sha256="+hex.EncodeToString(mac.Sum(nil)))
	r.Header.Set("X-GitHub-Event", "issue_comment")
	r.Header.Set("X-GitHub-Delivery", webhooktest.GitHubDeliveryID("mention-815"))
	w := httptest.NewRecorder()
	p.IngressHandler().ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("the mention answered %d", w.Code)
	}
	id := runtime.RunID(guardTenant, webhooktest.GitHubEventID(body))
	deadline := time.Now().Add(30 * time.Second)
	for {
		run, err := p.Runs.Get(guardTenant, id)
		if err == nil && run.Status.Terminal() {
			return run
		}
		if time.Now().After(deadline) {
			t.Fatalf("run %s did not end: %q %v", id, run.Status, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// With $HUMAGEN_GITHUB_HOME unset, the environment's GitHub client files
// its conversations in the github project, which the server creates at
// start. A mention's run is filed there, acts for nobody, and its first
// model request reaches the guard as the github project's.
func TestTheEnvironmentsGitHubClientFilesRunsInTheGitHubProject(t *testing.T) {
	vars := githubEnv("")
	vars[EnvGitHubFailedWorkflows] = "acme/site"
	p, m := guardedEnvPlatform(t, vars, nil)
	project, err := p.GetProject(guardTenant, DefaultGitHubHome)
	if err != nil {
		t.Fatalf("the github project was not created at start: %v", err)
	}
	if project.CreatedBy != "environment" {
		t.Fatalf("the github project was created by %q", project.CreatedBy)
	}
	// Starting again finds the project and creates nothing.
	if ready, err := githubHome(t.Context(), p, guardTenant, envOf(vars), true); err != nil || !ready {
		t.Fatalf("the second start's home: %v, %v", ready, err)
	}
	run := mentionReview(t, p, vars)
	scopes, decisions, sent := m.Snapshot()
	t.Logf("run: project=%q client=%q actor=%+v status=%s error=%q", run.Project, run.Client, run.Actor, run.Status, run.Error)
	t.Logf("scopes %v; guard decisions %+v; provider requests %v", scopes, decisions, sent)
	want := egressscope.Scope{Tenant: guardTenant, Project: DefaultGitHubHome}
	if run.Project != DefaultGitHubHome || run.Actor.User != "" || run.Client != defaultGitHubClient {
		t.Fatalf("the run is filed in %q for %q through %q", run.Project, run.Actor.User, run.Client)
	}
	if len(decisions) == 0 || decisions[0].Scope != want {
		t.Fatalf("the first model request reached the guard as %+v, want %+v", decisions, want)
	}
	if run.Status != runs.Completed {
		t.Fatalf("run %s: %s", run.Status, run.Error)
	}
}

// $HUMAGEN_GITHUB_HOME files the client's conversations in a project the
// workspace already has, and the server creates no github project.
func TestHUMAGEN_GITHUB_HOMEFilesRunsInTheProjectItNames(t *testing.T) {
	vars := githubEnv("site/general")
	p, m := guardedEnvPlatform(t, vars, func(p *platform.Platform) {
		if _, err := p.CreateProject(t.Context(), guardTenant, projects.Writer{By: "ada"}, platform.ProjectInput{Name: "site"}); err != nil {
			t.Fatal(err)
		}
	})
	if p.HasProject(guardTenant, DefaultGitHubHome) {
		t.Fatal("the github project was created beside the home the variable names")
	}
	run := mentionReview(t, p, vars)
	_, decisions, _ := m.Snapshot()
	want := egressscope.Scope{Tenant: guardTenant, Project: "site"}
	if run.Project != "site" || len(decisions) == 0 || decisions[0].Scope != want || run.Status != runs.Completed {
		t.Fatalf("run in %q ended %s (%s); guard decisions %+v, want %+v", run.Project, run.Status, run.Error, decisions, want)
	}
}

// A client homed at the workspace root files its runs in no project, so a
// chat guard sends none of their model requests: the transport withholds
// them before the guard is asked.
func TestAGitHubClientHomedAtTheRootSendsNothing(t *testing.T) {
	vars := githubEnv(projects.RootAddress)
	p, m := guardedEnvPlatform(t, vars, nil)
	run := mentionReview(t, p, vars)
	scopes, decisions, sent := m.Snapshot()
	t.Logf("run: project=%q status=%s; scopes %v; guard decisions %+v; provider requests %v", run.Project, run.Status, scopes, decisions, sent)
	if run.Project != "" || len(decisions) != 0 || len(sent) != 0 || run.Status != runs.Failed || !strings.Contains(run.Error, "data guard: request withheld by policy") {
		t.Fatalf("root run in %q ended %s (%s); scopes %v, guard decisions %+v, provider requests %v", run.Project, run.Status, run.Error, scopes, decisions, sent)
	}
	for _, s := range scopes {
		if s != (egressscope.Scope{}) {
			t.Fatalf("a root run was given scope %+v", s)
		}
	}
}

// A home the variable names that the workspace does not have stops the
// server, naming the variable; it never falls back to the root.
func TestAMissingGitHubHomeStopsTheServer(t *testing.T) {
	vars := githubEnv("launch")
	p, err := platform.New(platform.Config{Workspace: t.TempDir(), ClientInterval: -1,
		Env: func(name string) (string, bool) { v, ok := vars[name]; return v, ok }, SecretRefs: map[string][]string{guardTenant: {EnvGitHubToken, EnvGitHubSecret}},
		GitHubAPI: func(string) github.API { return github.NewFake() }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	err = seedClients(t.Context(), p, guardTenant, envOf(vars), true)
	if err == nil || !strings.Contains(err.Error(), EnvGitHubHome) || !strings.Contains(err.Error(), `"launch"`) {
		t.Fatalf("seeding a client homed in a missing project = %v", err)
	}
	if p.HasProject(guardTenant, DefaultGitHubHome) || p.HasProject(guardTenant, "launch") {
		t.Fatal("a project was created for a home the variable names")
	}
}

// The github project is not deleted while the environment's client files
// there: the delete names the client, and the next start finds the project.
// Deleted, its name could not be used again without projects:govern, which
// the server's start does not hold.
func TestTheGitHubHomeIsNotDeletedWhileTheEnvironmentFilesThere(t *testing.T) {
	vars := githubEnv("")
	st := state.NewMemory()
	start := func() *platform.Platform {
		t.Helper()
		p, err := platform.New(platform.Config{Workspace: t.TempDir(), ClientInterval: -1, Backends: platform.Backends{State: st},
			Env: func(name string) (string, bool) { v, ok := vars[name]; return v, ok }, SecretRefs: map[string][]string{guardTenant: {EnvGitHubToken, EnvGitHubSecret}},
			GitHubAPI: func(string) github.API { return github.NewFake() }})
		if err != nil {
			t.Fatal(err)
		}
		if err := seedClients(t.Context(), p, guardTenant, envOf(vars), true); err != nil {
			t.Fatalf("start: %v", err)
		}
		return p
	}
	p := start()
	// Someone who may read connections is told which one, and that its home
	// is the environment's to change.
	admin := auth.Principal{Tenant: guardTenant, Subject: "ada", Kind: auth.User, Roles: []auth.Role{auth.Admin}}
	err := p.DeleteProjectAs(t.Context(), admin, DefaultGitHubHome)
	if !errors.Is(err, projects.ErrInUse) || !strings.Contains(err.Error(), "the connection "+defaultGitHubClient+", which files its conversations there (set HUMAGEN_GITHUB_HOME to another project and restart the server)") {
		t.Fatalf("deleting the environment client's home as an admin = %v", err)
	}
	// Someone who may not read connections is told only that one is there.
	owner := auth.Principal{Tenant: guardTenant, Subject: "ana", Kind: auth.User, Scopes: []auth.Permission{auth.ProjectsRead, auth.ProjectsWrite}}
	err = p.DeleteProjectAs(t.Context(), owner, DefaultGitHubHome)
	if !errors.Is(err, projects.ErrInUse) || !strings.Contains(err.Error(), "a connection, which files its conversations there") || strings.Contains(err.Error(), defaultGitHubClient) {
		t.Fatalf("deleting the environment client's home without clients:read = %v", err)
	}
	if !p.HasProject(guardTenant, DefaultGitHubHome) {
		t.Fatal("the refused delete removed the project")
	}
	_ = p.Close()
	_ = start().Close()
}

// The variable reads as a client's home does in the console.
func TestHUMAGEN_GITHUB_HOMEReadsAsAClientsHome(t *testing.T) {
	for raw, want := range map[string]string{
		"":             `{"project":"github"}`,
		"site":         `{"project":"site"}`,
		"site/ops":     `{"project":"site","channel":"ops"}`,
		"~":            `{"project":"~"}`,
		" site/ops  ":  `{"project":"site","channel":"ops"}`,
		"~/announce-1": `{"project":"~","channel":"announce-1"}`,
	} {
		home, err := githubHomeEnv(envOf(map[string]string{EnvGitHubHome: raw}))
		got, _ := json.Marshal(home)
		if err != nil || string(got) != want {
			t.Errorf("%q = %s, %v; want %s", raw, got, err, want)
		}
	}
	for _, raw := range []string{"site/", "/general", "site/ops/x", "site/Ops", "-site", "site//ops"} {
		if _, err := githubHomeEnv(envOf(map[string]string{EnvGitHubHome: raw})); err == nil || !strings.Contains(err.Error(), EnvGitHubHome) {
			t.Errorf("%q was accepted: %v", raw, err)
		}
	}
}
