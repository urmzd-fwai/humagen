package platform_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	github "github.com/urmzd/humagen-sdk/orchestration/connectors/github"
	"github.com/urmzd/humagen-sdk/orchestration/event"
	"github.com/urmzd/humagen-sdk/orchestration/isolation"
	"github.com/urmzd/humagen-sdk/orchestration/runtime"
	"github.com/urmzd/humagen-sdk/orchestration/session"
	"github.com/urmzd/humagen-sdk/orchestration/signature"
	"github.com/urmzd/humagen-sdk/orchestration/turn/native"

	"github.com/urmzd/humagen/internal/dataguard"
	"github.com/urmzd/humagen/internal/egressscope"
	"github.com/urmzd/humagen/internal/guardtest"
	"github.com/urmzd/humagen/internal/platform"
	"github.com/urmzd/humagen/internal/webhooktest"
	"github.com/urmzd/humagen/pkg/accounts"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/clients"
	"github.com/urmzd/humagen/pkg/projects"
	"github.com/urmzd/humagen/pkg/runs"
	"github.com/urmzd/humagen/pkg/threads"
)

// guardedStage starts a primary sign-in platform on a guarded Anthropic
// declaration, as production runs: the built-in agents (the entry agent
// "humagen" included) on claude-sonnet-5-5, and the guard's scope taken
// from Platform.ModelEgressScope, as internal/app wires it. Its workspace
// has the projects site and docs.
func guardedStage(t *testing.T, f *fakes) (*platform.Platform, *guardtest.Models) {
	t.Helper()
	return modelStage(t, f, true)
}

// modelStage is guardedStage, with the Anthropic declaration guarded or, when
// guarded is false, sent straight to the API as a deployment without a
// data guard sends it.
func modelStage(t *testing.T, f *fakes, guarded bool) (*platform.Platform, *guardtest.Models) {
	t.Helper()
	m := guardtest.Start(t)
	var host atomic.Pointer[platform.Platform]
	block, keys := m.Anthropic()
	cfg := f.config()
	if guarded {
		registry := platform.NewProtectedChat(m.Guard, m.Scope(func(ctx context.Context) egressscope.Scope { return host.Load().ModelEgressScope(ctx) }), slog.New(slog.DiscardHandler), nil)
		registry.Declare("anthropic", "anthropic", block, keys)
		cfg.ProtectedChat = registry
	} else {
		var models *platform.ModelFactories
		cfg.Ext.Providers = map[string]native.ProviderFunc{"anthropic": models.DeclaredModel("anthropic", "anthropic", block, keys)(nil)}
	}
	policy, err := auth.ParsePolicy("test", "role operator { allow write on runs }\ngrant operator to anyone")
	if err != nil {
		t.Fatal(err)
	}
	cfg.Policy = policy
	cfg.Workspace = t.TempDir()
	cfg.Log = slog.New(slog.NewTextHandler(t.Output(), &slog.HandlerOptions{Level: slog.LevelWarn}))
	cfg.StopGrace = 2 * time.Second
	// A deployment without a guard may run a provider of its own only
	// without primary sign-in.
	cfg.RequirePrimaryPerson = guarded
	cfg.DeclaredKinds = map[string]string{"anthropic": "anthropic"}
	cfg.TestBuiltinProvider, cfg.TestBuiltinModel = "anthropic", "claude-sonnet-5-5"
	p, err := platform.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	host.Store(p)
	for _, id := range []string{"583231", "76"} {
		member, err := p.People.SignIn(t.Context(), tenant, "https://issuer.test", id)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.Accounts.Link(tenant, accounts.Account{Surface: accounts.GitHub, Subject: member, ID: id}); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- p.Run(ctx) }()
	t.Cleanup(func() {
		// A session's turn and its title run in the background, send through
		// http.DefaultTransport and log to this test. Let the turns end, then
		// wait for titles, before guardtest.Start's earlier cleanup puts that
		// transport back and closes the fake API.
		p.Drain()
		idle, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		if err := p.WaitIdle(idle); err != nil {
			t.Errorf("runs still in flight at the end of the test: %v", err)
		}
		cancel()
		if err := <-done; err != nil {
			t.Errorf("platform stopped with %v", err)
		}
		p.WaitTitles()
	})
	if err := p.EnsureBuiltins(ctx, tenant); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"site", "docs"} {
		if _, err := p.CreateProject(ctx, tenant, projects.Writer{By: "ada"}, platform.ProjectInput{Name: name}); err != nil {
			t.Fatal(err)
		}
	}
	return p, m
}

// homedClient is a GitHub client for acme homed in site, as an
// administrator sets one up in the console.
func homedClient(mutate func(*clients.Client)) platform.ClientInput {
	in := platform.ClientInput{
		Client: clients.Client{
			ID: "gh", Name: "GitHub", Surface: clients.GitHub, Enabled: true,
			Identity: clients.Identity{Owners: []string{"acme"}, Installation: "101"}, DefaultAgent: platform.BuiltinEntry,
			Home:   &clients.Home{Project: "site"},
			GitHub: &clients.GitHubOptions{Login: "humagen[bot]"},
		},
		Token: clients.SecretInput{Value: "token-gh"}, SigningSecret: clients.SecretInput{Value: "secret-gh"},
	}
	if mutate != nil {
		mutate(&in.Client)
	}
	return in
}

// deliverGitHub posts a signed GitHub delivery to the platform.
func deliverGitHub(t *testing.T, p *platform.Platform, kind, delivery, body string) {
	t.Helper()
	mac := hmac.New(sha256.New, []byte("secret-gh"))
	mac.Write([]byte(body))
	r := httptest.NewRequest(http.MethodPost, "/connectors/github", strings.NewReader(body))
	r.Header.Set(signature.HeaderGitHubSignature, "sha256="+hex.EncodeToString(mac.Sum(nil)))
	r.Header.Set("X-GitHub-Event", kind)
	r.Header.Set("X-GitHub-Delivery", webhooktest.GitHubDeliveryID(delivery))
	w := httptest.NewRecorder()
	p.IngressHandler().ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("%s answered %d", delivery, w.Code)
	}
}

// githubMention posts a signed "@humagen" comment on a pull request by a
// collaborator, and returns the id of the event it raises.
func githubMention(t *testing.T, p *platform.Platform, delivery string, number int, login, text string) string {
	t.Helper()
	quoted := strconv.Quote(text)
	body := `{"action":"created","installation":{"id":101},"repository":{"full_name":"acme/site","name":"site","owner":{"login":"acme"}},` +
		`"sender":{"login":"` + login + `","type":"User","id":583231},"issue":{"number":` + strconv.Itoa(number) + `,"pull_request":{"url":"https://api.github.com/repos/acme/site/pulls/` + strconv.Itoa(number) + `"}},` +
		`"comment":{"id":` + strconv.Itoa(1000+number) + `,"body":` + quoted + `,"user":{"login":"` + login + `","id":583231},"author_association":"COLLABORATOR"}}`
	deliverGitHub(t, p, "issue_comment", delivery, body)
	return webhooktest.GitHubEventID(body)
}

// claimOf is a model attempt's context for a run, as its turn has it.
func claimOf(t *testing.T, run runs.Run) context.Context {
	return isolation.WithRun(t.Context(), isolation.NewRun(nil, isolation.Request{Tenant: run.Tenant, Run: run.ID}, nil))
}

// replaceGitHubClient replaces the client "gh" with in.
func replaceGitHubClient(t *testing.T, p *platform.Platform, in platform.ClientInput) {
	t.Helper()
	if _, err := p.UpdateClient(t.Context(), tenant, "gh", "test", in); err != nil {
		t.Fatal(err)
	}
}

// A pull request mention on a primary sign-in deployment starts a run that
// acts for nobody: GitHub logins map to no person there. Its model requests
// still carry the run's placement to the guard, the tenant and the project
// the client files in, while the client still holds the run: its asker may
// still ask, it is still homed there, and it is still enabled. Without a
// scope the chat transport withholds a request before the guard sees it,
// so the guard logs nothing.
func TestAGitHubMentionsFirstModelRequestCarriesItsProject(t *testing.T) {
	f := &fakes{}
	p, m := guardedStage(t, f)
	in := homedClient(nil)
	create(t, p, tenant, in)
	// The pull request as production saw it: a long description and ten
	// changed files whose patches get_context clips.
	pr := github.Context{}
	pr.Subject.Number, pr.Subject.Title, pr.Subject.State = 815, "Show agents and failures inside background tasks", "open"
	pr.Subject.Body = strings.Repeat("The console lists each background task with the agents it called and why a step failed. ", 40)[:3500]
	pr.Subject.Head.SHA, pr.Subject.Head.Ref = strings.Repeat("ab", 20), "feat/background-agents"
	pr.Subject.User.Login, pr.Subject.User.ID = "octocat", 583231
	for i := range 10 {
		pr.Files = append(pr.Files, github.ContextFile{Filename: "apps/console/src/task" + strconv.Itoa(i) + ".tsx", Status: "modified", Patch: "@@ -1,40 +1,60 @@\n" + strings.Repeat("+export const row = (task: Task) => task.agents.map((a) => a.name).join(\", \");\n", 40)})
	}
	if err := f.githubFor("token-gh").SeedContext(github.Ref{Owner: "acme", Repo: "site", Number: 815}, pr); err != nil {
		t.Fatal(err)
	}
	// The model reads the pull request before it answers, so the second
	// request carries the description and the clipped patches.
	m.Script(guardtest.ToolUse("toolu_1", platform.ToolGetContext, `{"request":"the pull request description and its patches"}`))
	run := await(t, p, runtime.RunID(tenant, githubMention(t, p, "mention-815", 815, "octocat", "@humagen review please")), runs.Completed)
	scopes, decisions, sent := m.Snapshot()
	t.Logf("run: agent=%s origin=%s project=%q thread=%q actor=%+v status=%s", run.Agent, run.Origin, run.Project, run.Thread, run.Actor, run.Status)
	t.Logf("scope function returned %v; guard decisions %+v; provider requests %v", scopes, decisions, sent)
	want := egressscope.Scope{Tenant: tenant, Project: "site"}
	if run.Actor.User != "" || len(decisions) < 2 {
		t.Fatalf("run for %q after %d model requests", run.Actor.User, len(decisions))
	}
	for i, d := range decisions {
		if d.Scope != want || !strings.HasSuffix(d.Destination, "/v1/messages") || d.Bytes != sent[i] {
			t.Fatalf("model request %d reached the guard as %+v and the provider with %d bytes", i, d, sent[i])
		}
	}
	ctx := claimOf(t, run)
	if got := p.ModelEgressScope(ctx); got != want {
		t.Fatalf("scope while the client holds the run = %+v", got)
	}
	for name, mutate := range map[string]func(*clients.Client){
		"the asker is no longer one of the client's askers": func(c *clients.Client) { c.GitHub.Askers = []string{"maintainer"} },
		"the client is homed in another project now":        func(c *clients.Client) { c.Home = &clients.Home{Project: "docs"} },
		"the client is homed at the root now":               func(c *clients.Client) { c.Home = nil },
		"the client is disabled":                            func(c *clients.Client) { c.Enabled = false },
	} {
		replaceGitHubClient(t, p, homedClient(mutate))
		if got := p.ModelEgressScope(ctx); got != (egressscope.Scope{}) {
			t.Fatalf("%s, and the run kept scope %+v", name, got)
		}
		replaceGitHubClient(t, p, in)
		if got := p.ModelEgressScope(ctx); got != want {
			t.Fatalf("after %s was undone, scope = %+v", name, got)
		}
	}
}

// An unlinked issue author cannot trigger even an owner's automation.
func TestIssueAutomationRequiresAnAuthorizedAuthor(t *testing.T) {
	f := &fakes{}
	p, m := guardedStage(t, f)
	triage := clients.GitHubAutomation{Name: "triage", Repository: "acme/repo", Event: "issues", Action: "opened", Agent: platform.BuiltinEntry, Instructions: "Investigate this issue."}
	withTriage := func(paused bool) platform.ClientInput {
		return homedClient(func(c *clients.Client) {
			rule := triage
			rule.Paused = paused
			c.GitHub.Askers, c.GitHub.Automations = []string{"maintainer"}, []clients.GitHubAutomation{rule}
		})
	}
	create(t, p, tenant, withTriage(false))
	deliverGitHub(t, p, "issues", "d1", `{"action":"opened","installation":{"id":101},"repository":{"full_name":"acme/repo","name":"repo","owner":{"login":"acme"}},"sender":{"login":"stranger","type":"User","id":999},"issue":{"number":7,"title":"Outsider title","body":"Outsider body","user":{"login":"stranger","id":999},"author_association":"NONE"}}`)
	if _, err := p.Runs.Get(tenant, runtime.RunID(tenant, "automation/gh/"+webhooktest.GitHubDeliveryID("d1")+"/triage")); !errors.Is(err, runs.ErrNotFound) {
		t.Fatalf("outsider triggered triage: %v", err)
	}
	deliverGitHub(t, p, "issues", "d2", `{"action":"opened","installation":{"id":101},"repository":{"full_name":"acme/repo","name":"repo","owner":{"login":"acme"}},"sender":{"login":"maintainer","type":"User","id":583231},"issue":{"number":8,"title":"Help","body":"Investigate","user":{"login":"maintainer","id":583231},"author_association":"MEMBER"}}`)
	run := await(t, p, runtime.RunID(tenant, "automation/gh/"+webhooktest.GitHubDeliveryID("d2")+"/triage"), runs.Completed)
	_, decisions, _ := m.Snapshot()
	want := egressscope.Scope{Tenant: tenant, Project: "site"}
	if run.Actor.User != "" || run.Project != "site" || len(decisions) == 0 || decisions[0].Scope != want {
		t.Fatalf("automation run for %q in %q; guard decisions %+v, want %+v", run.Actor.User, run.Project, decisions, want)
	}
	ctx := claimOf(t, run)
	replaceGitHubClient(t, p, withTriage(true))
	if got := p.ModelEgressScope(ctx); got != (egressscope.Scope{}) {
		t.Fatalf("a paused automation's run kept scope %+v", got)
	}
	replaceGitHubClient(t, p, homedClient(func(c *clients.Client) { c.GitHub.Askers = []string{"maintainer"} }))
	if got := p.ModelEgressScope(ctx); got != (egressscope.Scope{}) {
		t.Fatalf("a removed automation's run kept scope %+v", got)
	}
}

// An automatic review the client's owner switched on reaches the guard
// under the client's home, and loses its scope once review is switched off.
func TestAnAutomaticReviewReachesTheGuardWhileReviewIsOn(t *testing.T) {
	f := &fakes{}
	p, m := guardedStage(t, f)
	reviewing := func(on bool) platform.ClientInput {
		return homedClient(func(c *clients.Client) { c.GitHub.AutoReview = &clients.AutoReview{Enabled: &on} })
	}
	create(t, p, tenant, reviewing(true))
	sha := strings.Repeat("c", 40)
	deliverGitHub(t, p, "pull_request", "d1", `{"action":"opened","number":7,"installation":{"id":101},"repository":{"full_name":"acme/repo","name":"repo","owner":{"login":"acme"}},"sender":{"login":"human","type":"User","id":583231},"pull_request":{"number":7,"state":"open","draft":false,"title":"Fix","user":{"login":"human","id":583231},"author_association":"MEMBER","head":{"sha":"`+sha+`"}}}`)
	run := awaitEnded(t, p, runtime.RunID(tenant, "autoreview/gh/acme%2Frepo/7/"+sha))
	_, decisions, _ := m.Snapshot()
	want := egressscope.Scope{Tenant: tenant, Project: "site"}
	if run.Actor.User != "" || len(decisions) == 0 || decisions[0].Scope != want {
		t.Fatalf("automatic review %s (%s) for %q; guard decisions %+v, want %+v", run.Status, run.Error, run.Actor.User, decisions, want)
	}
	ctx := claimOf(t, run)
	replaceGitHubClient(t, p, reviewing(false))
	if got := p.ModelEgressScope(ctx); got != (egressscope.Scope{}) {
		t.Fatalf("a review switched off kept scope %+v", got)
	}
}

// A pull request mentioned before its client had a home has its session in
// the root, as #815's has in production. Once the client is homed, a new
// mention there is filed in a session of the pull request in the client's
// home, which reaches the guard as that project's; the root session keeps
// what it holds where it is. Later mentions find the new session, and a
// client moved between projects finds each project's session again.
func TestAMentionOnAPullWhoseSessionPredatesItsHomeReachesTheGuard(t *testing.T) {
	f := &fakes{}
	p, m := guardedStage(t, f)
	homed := func(project string) platform.ClientInput {
		return homedClient(func(c *clients.Client) {
			c.Home = nil
			if project != "" {
				c.Home = &clients.Home{Project: project}
			}
		})
	}
	create(t, p, tenant, homed(""))
	pr := github.Context{}
	pr.Subject.Number, pr.Subject.Title, pr.Subject.State = 815, "Show agents inside background tasks", "open"
	pr.Subject.Head.SHA = strings.Repeat("ab", 20)
	pr.Subject.User.Login, pr.Subject.User.ID = "octocat", 583231
	if err := f.githubFor("token-gh").SeedContext(github.Ref{Owner: "acme", Repo: "site", Number: 815}, pr); err != nil {
		t.Fatal(err)
	}
	mention := func(n int) runs.Run {
		t.Helper()
		return awaitEnded(t, p, runtime.RunID(tenant, githubMention(t, p, "m"+strconv.Itoa(n), 815, "octocat", "@humagen review please, pass "+strconv.Itoa(n))))
	}
	decided := func() int { _, d, _ := m.Snapshot(); return len(d) }
	before := mention(1)
	root, err := p.Threads.Get(tenant, before.Thread)
	if err != nil || root.Project != "" || before.Status != runs.Failed || decided() != 0 {
		t.Fatalf("before the home: run %s in %q, session %q (%v), %d guard decisions", before.Status, before.Project, root.Project, err, decided())
	}
	type step struct {
		home string
		// same is the step whose session a mention is filed in again.
		same int
	}
	sessions := map[int]string{}
	for i, s := range []step{{"site", -1}, {"site", 0}, {"docs", -1}, {"site", 0}} {
		replaceGitHubClient(t, p, homed(s.home))
		n := decided()
		run := mention(i + 2)
		th, err := p.Threads.Get(tenant, run.Thread)
		_, decisions, _ := m.Snapshot()
		want := egressscope.Scope{Tenant: tenant, Project: s.home}
		if err != nil || run.Status != runs.Completed || run.Project != s.home || th.Project != s.home || len(decisions) == n || decisions[n].Scope != want {
			t.Fatalf("step %d (home %s): run %s (%s) in %q, session %s in %q (%v); guard decisions %v", i, s.home, run.Status, run.Error, run.Project, run.Thread, th.Project, err, decisions[n:])
		}
		if th.ID == root.ID || th.Session == nil || th.Session.Label != "home:"+s.home || th.Surface == nil || *th.Surface != *root.Surface {
			t.Fatalf("step %d: session %+v is not the pull request's session in %s", i, th, s.home)
		}
		if s.same >= 0 && th.ID != sessions[s.same] {
			t.Fatalf("step %d: a later mention opened session %s, not %s", i, th.ID, sessions[s.same])
		}
		sessions[i] = th.ID
		if found, ok, err := p.Threads.BySurface(tenant, *root.Surface); err != nil || !ok || found.Project != s.home && s.same < 0 {
			t.Fatalf("step %d: the surface finds %+v (%v, %v)", i, found, ok, err)
		}
	}
	if kept, err := p.Threads.Get(tenant, root.ID); err != nil || kept.Project != "" {
		t.Fatalf("the root session was moved: %+v, %v", kept, err)
	}
}

// seedPull815 gives the fake GitHub acme/site#815.
func seedPull815(t *testing.T, f *fakes) {
	t.Helper()
	pr := github.Context{}
	pr.Subject.Number, pr.Subject.Title, pr.Subject.State = 815, "Show agents inside background tasks", "open"
	pr.Subject.Head.SHA = strings.Repeat("ab", 20)
	pr.Subject.User.Login, pr.Subject.User.ID = "octocat", 583231
	if err := f.githubFor("token-gh").SeedContext(github.Ref{Owner: "acme", Repo: "site", Number: 815}, pr); err != nil {
		t.Fatal(err)
	}
}

// carries reports whether a guard decision under project holds text.
func carries(decisions []guardtest.Decision, project, text string) bool {
	for _, d := range decisions {
		if d.Scope.Project == project && strings.Contains(d.Document, text) {
			return true
		}
	}
	return false
}

// What an agent was told on a pull request under one project never reaches
// a request under another. An agent that is not the session's owner keeps
// a conversation of its own, which in a session labelled for a project is
// labelled for it too; the place's conversation it kept under docs stays
// there.
func TestAnotherAgentsHistoryStaysInItsProject(t *testing.T) {
	f := &fakes{}
	p, m := guardedStage(t, f)
	if _, err := p.InstallPackage(t.Context(), installer, "humagen/core"); err != nil {
		t.Fatal(err)
	}
	homed := func(project, agent string) platform.ClientInput {
		return homedClient(func(c *clients.Client) {
			c.Home, c.DefaultAgent = &clients.Home{Project: project}, agent
			c.Agents = []string{platform.BuiltinEntry, platform.BuiltinAnalyst}
		})
	}
	create(t, p, tenant, homed("docs", platform.BuiltinAnalyst))
	seedPull815(t, f)
	mention := func(delivery, text string) runs.Run {
		t.Helper()
		return await(t, p, runtime.RunID(tenant, githubMention(t, p, delivery, 815, "octocat", text)), runs.Completed)
	}
	owner := mention("m1", "@humagen review please")
	replaceGitHubClient(t, p, homed("docs", platform.BuiltinEntry))
	other := mention("m2", "@humagen remember DOCSERAMARKER")
	_, decisions, _ := m.Snapshot()
	if owner.Agent == other.Agent || other.Thread != owner.Thread || !carries(decisions, "docs", "DOCSERAMARKER") {
		t.Fatalf("no other agent answered in the docs session: %s then %s", owner.Agent, other.Agent)
	}
	n := len(decisions)
	replaceGitHubClient(t, p, homed("site", platform.BuiltinEntry))
	later := mention("m3", "@humagen what did I ask you to remember?")
	_, decisions, _ = m.Snapshot()
	if later.Agent != other.Agent || len(decisions) == n || !carries(decisions[n:], "site", "what did I ask you to remember?") {
		t.Fatalf("the later mention in site: %s %s, %d new guard decisions", later.Agent, later.Project, len(decisions)-n)
	}
	if carries(decisions[n:], "site", "DOCSERAMARKER") {
		t.Fatal("a request under site carries what the agent was told under docs")
	}
}

// A run that cannot be filed in its place's session in its own project (its
// home channel is archived) keeps its project's conversation of the place:
// what the place's earlier session holds under another project never
// reaches it.
func TestARunThatCannotBeFiledKeepsItsProjectsConversation(t *testing.T) {
	f := &fakes{}
	p, m := guardedStage(t, f)
	homed := func(project, channel string) platform.ClientInput {
		return homedClient(func(c *clients.Client) { c.Home = &clients.Home{Project: project, Channel: channel} })
	}
	create(t, p, tenant, homed("docs", ""))
	seedPull815(t, f)
	await(t, p, runtime.RunID(tenant, githubMention(t, p, "m1", 815, "octocat", "@humagen remember DOCSERAMARKER")), runs.Completed)
	if _, decisions, _ := m.Snapshot(); !carries(decisions, "docs", "DOCSERAMARKER") {
		t.Fatal("the docs session was not told the marker")
	}
	if _, err := p.CreateChannel(t.Context(), tenant, "site", projects.Writer{By: "ada"}, platform.ChannelInput{Name: "ops"}); err != nil {
		t.Fatal(err)
	}
	replaceGitHubClient(t, p, homed("site", "ops"))
	if _, err := p.ArchiveChannel(tenant, "site", "ops", projects.Writer{By: "ada"}); err != nil {
		t.Fatal(err)
	}
	_, before, _ := m.Snapshot()
	run := await(t, p, runtime.RunID(tenant, githubMention(t, p, "m2", 815, "octocat", "@humagen what did I ask you to remember?")), runs.Completed)
	_, after, _ := m.Snapshot()
	if run.Thread != run.ID || run.Project != "site" || !carries(after[len(before):], "site", "what did I ask you to remember?") {
		t.Fatalf("the unfiled run: thread %s, project %q, %d new guard decisions", run.Thread, run.Project, len(after)-len(before))
	}
	if carries(after[len(before):], "site", "DOCSERAMARKER") {
		t.Fatal("an unfiled run under site carries the docs session's history")
	}
}

// A run that could not be filed in docs keeps docs's conversation of its
// place. Rehomed to site, the place's first session opens in site, and
// neither its owner nor another agent there continues what was asked in
// docs: every conversation a GitHub run keeps is its project's. Within one
// project, two mentions continue one conversation.
func TestAnUnfiledRunsConversationStaysInItsProject(t *testing.T) {
	for _, tc := range []struct {
		name string
		// first answers in docs; site answers first in site, then later.
		first, site, later string
	}{
		{"the place's owner in site", platform.BuiltinEntry, platform.BuiltinEntry, platform.BuiltinEntry},
		{"another agent in site", platform.BuiltinAnalyst, platform.BuiltinEntry, platform.BuiltinAnalyst},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakes{}
			p, m := guardedStage(t, f)
			if _, err := p.InstallPackage(t.Context(), installer, "humagen/core"); err != nil {
				t.Fatal(err)
			}
			homed := func(project, channel, agent string) platform.ClientInput {
				return homedClient(func(c *clients.Client) {
					c.Home, c.DefaultAgent = &clients.Home{Project: project, Channel: channel}, agent
					c.Agents = []string{platform.BuiltinEntry, platform.BuiltinAnalyst}
				})
			}
			if _, err := p.CreateChannel(t.Context(), tenant, "docs", projects.Writer{By: "ada"}, platform.ChannelInput{Name: "ops"}); err != nil {
				t.Fatal(err)
			}
			create(t, p, tenant, homed("docs", "ops", tc.first))
			if _, err := p.ArchiveChannel(tenant, "docs", "ops", projects.Writer{By: "ada"}); err != nil {
				t.Fatal(err)
			}
			seedPull815(t, f)
			mention := func(delivery, text string) runs.Run {
				t.Helper()
				return await(t, p, runtime.RunID(tenant, githubMention(t, p, delivery, 815, "octocat", text)), runs.Completed)
			}
			if unfiled := mention("m1", "@humagen remember DOCSERAMARKER"); unfiled.Thread != unfiled.ID {
				t.Fatalf("the docs run was filed in %q", unfiled.Thread)
			}
			_, decisions, _ := m.Snapshot()
			if !carries(decisions, "docs", "DOCSERAMARKER") {
				t.Fatal("docs was not told the marker")
			}
			replaceGitHubClient(t, p, homed("site", "", tc.site))
			first := mention("m2", "@humagen remember SITEERAMARKER")
			replaceGitHubClient(t, p, homed("site", "", tc.later))
			_, decisions, _ = m.Snapshot()
			n := len(decisions)
			later := mention("m3", "@humagen what did I ask you to remember?")
			_, decisions, _ = m.Snapshot()
			if later.Thread != first.Thread || later.Agent != tc.later || len(decisions) == n {
				t.Fatalf("the later mention by %s is in %q, the first in %q", later.Agent, later.Thread, first.Thread)
			}
			if carries(decisions[n:], "site", "DOCSERAMARKER") {
				t.Fatal("a request under site carries what was asked under docs")
			}
			if tc.site == tc.later && !carries(decisions[n:], "site", "SITEERAMARKER") {
				t.Fatal("a second mention in site does not continue the first one's conversation")
			}
		})
	}
}

// Two runs that cannot be filed, one in docs and one in site, keep two
// conversations of the place: one per project.
func TestUnfiledRunsInTwoProjectsKeepTwoConversations(t *testing.T) {
	f := &fakes{}
	p, m := guardedStage(t, f)
	homed := func(project string) platform.ClientInput {
		return homedClient(func(c *clients.Client) { c.Home = &clients.Home{Project: project, Channel: "ops"} })
	}
	for _, project := range []string{"docs", "site"} {
		if _, err := p.CreateChannel(t.Context(), tenant, project, projects.Writer{By: "ada"}, platform.ChannelInput{Name: "ops"}); err != nil {
			t.Fatal(err)
		}
	}
	archive := func(project string) {
		t.Helper()
		if _, err := p.ArchiveChannel(tenant, project, "ops", projects.Writer{By: "ada"}); err != nil {
			t.Fatal(err)
		}
	}
	create(t, p, tenant, homed("docs"))
	archive("docs")
	seedPull815(t, f)
	await(t, p, runtime.RunID(tenant, githubMention(t, p, "m1", 815, "octocat", "@humagen remember DOCSERAMARKER")), runs.Completed)
	replaceGitHubClient(t, p, homed("site"))
	archive("site")
	_, before, _ := m.Snapshot()
	run := await(t, p, runtime.RunID(tenant, githubMention(t, p, "m2", 815, "octocat", "@humagen what did I ask you to remember?")), runs.Completed)
	_, after, _ := m.Snapshot()
	if run.Thread != run.ID || len(after) == len(before) {
		t.Fatalf("the site run is in %q with %d guard decisions", run.Thread, len(after)-len(before))
	}
	if carries(after[len(before):], "site", "DOCSERAMARKER") {
		t.Fatal("an unfiled run under site continues the unfiled docs run's conversation")
	}
}

// A session of a place opened before sessions were labelled for their
// project (its key names no project) is not continued, even in its own
// project: what it holds may be any project's. The next mention opens the
// place's session labelled for the project, and the surface finds that one.
func TestAnUnlabelledSessionOfAPlaceIsNotContinued(t *testing.T) {
	f := &fakes{}
	p, _ := guardedStage(t, f)
	create(t, p, tenant, homedClient(nil))
	seedPull815(t, f)
	place := "github://acme/site/pull/815"
	sf := threads.Surface{Client: "gh", Channel: "acme/site", TS: "pull/815"}
	rec, err := p.Sessions.Open(t.Context(), tenant, session.Open{Parent: place, Agent: platform.BuiltinEntry})
	if err != nil {
		t.Fatal(err)
	}
	legacy, err := p.Threads.Create(tenant, threads.Thread{ID: rec.ID, Project: "site", Channel: "general", Visibility: threads.Private, Default: platform.BuiltinEntry, Agents: []string{platform.BuiltinEntry}, Surface: &sf,
		Session: &threads.SessionIdentity{Agent: platform.BuiltinEntry, Parent: place}}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	run := await(t, p, runtime.RunID(tenant, githubMention(t, p, "m1", 815, "octocat", "@humagen review please")), runs.Completed)
	th, err := p.Threads.Get(tenant, run.Thread)
	if err != nil || th.ID == legacy.ID || th.Project != "site" || th.Session == nil || th.Session.Label != "home:site" {
		t.Fatalf("the mention is in %+v (%v), the unlabelled session is %s", th, err, legacy.ID)
	}
	if found, ok, err := p.Threads.BySurface(tenant, sf); err != nil || !ok || found.ID != th.ID {
		t.Fatalf("the surface finds %q, %v, %v", found.ID, ok, err)
	}
}

// A client that replaces another on the same repository and home names the
// same session key for a place, but the session there is on the other
// client's surface: its run is not filed in it, and the session keeps its
// surface.
func TestAnotherClientsSessionOfAPlaceIsNotFiledInto(t *testing.T) {
	f := &fakes{}
	p, _ := guardedStage(t, f)
	create(t, p, tenant, homedClient(nil))
	seedPull815(t, f)
	first := await(t, p, runtime.RunID(tenant, githubMention(t, p, "m1", 815, "octocat", "@humagen review please")), runs.Completed)
	if err := p.DeleteClient(t.Context(), tenant, "gh", "test"); err != nil {
		t.Fatal(err)
	}
	create(t, p, tenant, homedClient(func(c *clients.Client) { c.ID, c.Name = "gh2", "GitHub 2" }))
	seedPull815(t, f)
	later := await(t, p, runtime.RunID(tenant, githubMention(t, p, "m2", 815, "octocat", "@humagen review please again")), runs.Completed)
	if later.Client != "gh2" || later.Thread == first.Thread || later.Thread != later.ID {
		t.Fatalf("the replacing client's run (client %q) is in %q; the first client's session is %q", later.Client, later.Thread, first.Thread)
	}
	if held, err := p.Threads.Get(tenant, first.Thread); err != nil || held.Surface == nil || held.Surface.Client != "gh" {
		t.Fatalf("the first client's session = %+v, %v", held, err)
	}
}

// Who asked is who the asker check admitted, not who sent the event: a
// maintainer who marks an asker's pull request ready for review starts a run
// the asker asked for, and it keeps its scope while the asker may ask. What
// the host keeps of that never reaches the model.
func TestAnAskersPullMarkedReadyByAnotherSenderKeepsItsScope(t *testing.T) {
	f := &fakes{}
	p, m := guardedStage(t, f)
	askers := func(logins ...string) platform.ClientInput {
		return homedClient(func(c *clients.Client) { c.GitHub.Askers = logins })
	}
	create(t, p, tenant, askers("alice"))
	sha := strings.Repeat("d", 40)
	body := `{"action":"ready_for_review","number":9,"installation":{"id":101},"repository":{"full_name":"acme/site","name":"site","owner":{"login":"acme"}},"sender":{"login":"bob","type":"User","id":77},"pull_request":{"number":9,"state":"open","draft":false,"title":"Fix","body":"@humagen review please","user":{"login":"alice","id":76},"author_association":"MEMBER","head":{"sha":"` + sha + `"}}}`
	deliverGitHub(t, p, "pull_request", "rfr-9", body)
	run := await(t, p, runtime.RunID(tenant, webhooktest.GitHubEventID(body)), runs.Completed)
	_, decisions, _ := m.Snapshot()
	want := egressscope.Scope{Tenant: tenant, Project: "site"}
	if run.Actor.ID != "bob" || len(decisions) == 0 || decisions[0].Scope != want {
		t.Fatalf("run sent by %q; guard decisions %v, want %+v", run.Actor.ID, decisions, want)
	}
	for _, d := range decisions {
		if strings.Contains(d.Document, "github_admitted") || strings.Contains(d.Document, "github_asker") {
			t.Fatal("the model was shown why the client took the run")
		}
	}
	ctx := claimOf(t, run)
	replaceGitHubClient(t, p, askers("bob"))
	if got := p.ModelEgressScope(ctx); got != (egressscope.Scope{}) {
		t.Fatalf("the sender, not the asker, holds the run's scope: %+v", got)
	}
	replaceGitHubClient(t, p, askers("alice"))
	if got := p.ModelEgressScope(ctx); got != want {
		t.Fatalf("the asker's run = %+v, want %+v", got, want)
	}
	// A project a connection files in is not deleted from under it.
	if err := p.DeleteProject(t.Context(), tenant, "site", projects.Writer{By: "ada", Govern: true}); !errors.Is(err, projects.ErrInUse) || !strings.Contains(err.Error(), "the connection gh") {
		t.Fatalf("deleting the client's home = %v", err)
	}
}

// A console session is named by a small model in the background. That call
// is the session's: its tenant and project, while the person who started it
// is still active, never an empty scope the transport withholds.
func TestASessionTitleRequestCarriesTheSessionsProject(t *testing.T) {
	f := &fakes{}
	p, m := guardedStage(t, f)
	owner, err := p.People.SignIn(t.Context(), tenant, "https://primary.example", "synthetic")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.CreateProject(t.Context(), tenant, projects.Writer{By: owner}, platform.ProjectInput{Name: "launch"}); err != nil {
		t.Fatal(err)
	}
	who := auth.Principal{Tenant: tenant, Subject: owner, Kind: auth.User, Roles: []auth.Role{auth.Admin}}
	view, err := p.StartSession(t.Context(), who, platform.SessionInput{Project: "launch", Text: "Plan the launch checklist for the new billing page"})
	if err != nil {
		t.Fatal(err)
	}
	titled := func() (guardtest.Decision, bool) {
		_, decisions, _ := m.Snapshot()
		for _, d := range decisions {
			if d.Model == "claude-haiku-5-5" {
				return d, true
			}
		}
		return guardtest.Decision{}, false
	}
	deadline := time.Now().Add(20 * time.Second)
	for _, ok := titled(); !ok && time.Now().Before(deadline); _, ok = titled() {
		time.Sleep(20 * time.Millisecond)
	}
	scopes, decisions, sent := m.Snapshot()
	t.Logf("session %s; scope function returned %v; guard decisions %+v; provider requests %v", view.ID, scopes, decisions, sent)
	d, ok := titled()
	if !ok {
		t.Fatal("the title request never reached the guard")
	}
	if want := (egressscope.Scope{Tenant: tenant, Project: "launch"}); d.Scope != want {
		t.Fatalf("the title request reached the guard as %+v, want %+v", d.Scope, want)
	}
}

func TestWorkflowFailureAccessAndRedelivery(t *testing.T) {
	f := &fakes{}
	p, m := guardedStage(t, f)
	create(t, p, tenant, homedClient(func(c *clients.Client) {
		c.GitHub.Askers = []string{"octocat"}
		c.GitHub.Automations = []clients.GitHubAutomation{{Name: "ci", Event: "workflow_run", Action: "completed", Conclusion: "failure", Repository: "acme/site", Agent: platform.BuiltinEntry, Instructions: "Explain the failure."}}
	}))
	sha := strings.Repeat("a", 40)
	body := `{"action":"completed","installation":{"id":101},"repository":{"full_name":"acme/site","name":"site","owner":{"login":"acme"}},"sender":{"login":"octocat","id":583231,"type":"User"},"workflow_run":{"event":"pull_request","name":"Untrusted title","id":21,"run_attempt":2,"actor":{"login":"octocat","id":583231,"type":"User"},"triggering_actor":{"login":"octocat","id":583231,"type":"User"},"head_sha":"` + sha + `","head_repository":{"full_name":"acme/site"},"pull_requests":[{"number":815,"head":{"sha":"` + sha + `"}}],"conclusion":"failure"}}`
	id := runtime.RunID(tenant, "automation/gh/workflow-21-2/ci")
	for k, bad := range map[string]string{
		"unlinked":   strings.ReplaceAll(body, "583231", "999"),
		"foreign":    strings.Replace(body, `"head_repository":{"full_name":"acme/site"`, `"head_repository":{"full_name":"other/site"`, 1),
		"success":    strings.Replace(body, "failure", "success", 1),
		"bot":        strings.ReplaceAll(body, "User", "Bot"),
		"wrong-head": strings.Replace(body, sha, strings.Repeat("b", 40), 1),
	} {
		deliverGitHub(t, p, "workflow_run", k, bad)
		if _, err := p.Runs.Get(tenant, id); !errors.Is(err, runs.ErrNotFound) {
			t.Fatalf("%s started a run", k)
		}
	}
	deliverGitHub(t, p, "workflow_run", "first", body)
	run := await(t, p, id, runs.Completed)
	if !strings.Contains(run.Text, "Failed Actions run: 21, attempt 2") || strings.Contains(run.Text, "Untrusted title") || run.Actor.User != "" {
		t.Fatalf("bad workflow request: %s", run.Text)
	}
	eventually(t, "one failure report reaches the PR", func() bool { return len(f.githubFor("token-gh").Comments()) == 1 })
	_, _, before := m.Snapshot()
	deliverGitHub(t, p, "workflow_run", "second", body)
	_, _, after := m.Snapshot()
	if len(before) == 0 || len(after) != len(before) {
		t.Fatal("duplicate workflow response")
	}
}

// A guarded review that reads more than the guard's limit holds finishes:
// each model request is cut to fit before it is sent, and the run's stream
// says so, in a person's words, without the cut content.
func TestALongGuardedReviewFinishesAndSaysItWasShortened(t *testing.T) {
	f := &fakes{}
	p, m := guardedStage(t, f)
	create(t, p, tenant, homedClient(nil))
	pr := github.Context{}
	pr.Subject.Number, pr.Subject.Title, pr.Subject.State = 815, "Show agents and failures inside background tasks", "open"
	pr.Subject.Body = strings.Repeat("The console lists each background task with the agents it called. ", 60)[:3000]
	pr.Subject.Head.SHA = strings.Repeat("ab", 20)
	pr.Subject.User.Login, pr.Subject.User.ID = "octocat", 583231
	for i := range 10 {
		pr.Files = append(pr.Files, github.ContextFile{Filename: "apps/console/src/task" + strconv.Itoa(i) + ".tsx", Status: "modified", Patch: "@@ -1,40 +1,60 @@\n" + strings.Repeat("+export const row = (task: Task) => task.agents.map((a) => a.name).join(\", \");\n", 40)})
	}
	if err := f.githubFor("token-gh").SeedContext(github.Ref{Owner: "acme", Repo: "site", Number: 815}, pr); err != nil {
		t.Fatal(err)
	}
	// The model reads the pull request again and again, each read as large
	// as get_context returns, until the requests outgrow the limit.
	for i := range 6 {
		m.Script(guardtest.ToolUse("toolu_"+strconv.Itoa(i), platform.ToolGetContext, `{"request":"the description and patches, pass `+strconv.Itoa(i)+`"}`))
	}
	run := await(t, p, runtime.RunID(tenant, githubMention(t, p, "mention-long", 815, "octocat", "@humagen review please")), runs.Completed)
	_, decisions, sent := m.Snapshot()
	if len(decisions) < 7 {
		t.Fatalf("%d model requests, want the six reads and the answer", len(decisions))
	}
	largest := 0
	for i, d := range decisions {
		if d.Bytes > dataguard.MaxBytes || sent[i] != d.Bytes {
			t.Fatalf("model request %d was %d bytes (%d sent), over the guard's %d", i, d.Bytes, sent[i], dataguard.MaxBytes)
		}
		largest = max(largest, d.Bytes)
	}
	events, err := p.Journal.Events(tenant, []string{run.ID})
	if err != nil {
		t.Fatal(err)
	}
	var said []event.Action
	for _, e := range events {
		a, ok := e.Data.(event.Action)
		if p, isPtr := e.Data.(*event.Action); isPtr && p != nil {
			a, ok = *p, true
		}
		if ok && a.Name == platform.ActionGuardFit {
			said = append(said, a)
		}
	}
	if len(said) != 1 || !strings.HasPrefix(said[0].Summary, "To keep the request under the data guard's 64 KiB limit, Humagen removed ") || strings.Contains(said[0].Summary, "export const row") {
		t.Fatalf("the run said %+v about shortening; largest request %d bytes", said, largest)
	}
}
