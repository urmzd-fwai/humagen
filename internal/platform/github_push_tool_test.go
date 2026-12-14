package platform_test

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	sdktypes "github.com/urmzd/humagen-sdk/agent/types"
	"github.com/urmzd/humagen-sdk/orchestration/isolation"
	"github.com/urmzd/humagen-sdk/orchestration/isolation/isolationtest"
	"github.com/urmzd/humagen-sdk/orchestration/runtime"
	"github.com/urmzd/humagen-sdk/orchestration/turn/native"

	"github.com/urmzd/humagen/internal/platform"
	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/audit"
	"github.com/urmzd/humagen/pkg/clients"
	"github.com/urmzd/humagen/pkg/integrations/github"
	"github.com/urmzd/humagen/pkg/operations"
	"github.com/urmzd/humagen/pkg/projects"
	"github.com/urmzd/humagen/pkg/runs"
)

const (
	pullHeadSHA   = "3333333333333333333333333333333333333333"
	pushedSHA     = "4444444444444444444444444444444444444444"
	failingScript = "#!/bin/sh\nexit 1\n"
	passingScript = "#!/bin/sh\nexit 0\n"
)

// pushingApp is the workspace's GitHub App for a pull request session: it
// reads acme/site's archives from the code host, says where pull request
// #7's head is, and records each push it is asked for, answering with
// answer when it is set.
type pushingApp struct {
	*appInstallation
	mu     sync.Mutex
	pushes []github.PullPush
	answer error
}

func (a *pushingApp) PullHead(_ context.Context, ref github.Ref) (github.PullHead, error) {
	return github.PullHead{Number: ref.Number, State: "open", SHA: pullHeadSHA, Branch: "fix-ci", Repository: "acme/site", DefaultBranch: "main", Base: "acme/site"}, nil
}

func (a *pushingApp) PushPullHead(_ context.Context, ref github.Ref, push github.PullPush) (github.PushResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if ref != (github.Ref{Owner: "acme", Repo: "site", Number: 7}) {
		return github.PushResult{}, errors.New("pushed to the wrong pull request")
	}
	a.pushes = append(a.pushes, push)
	if a.answer != nil {
		return github.PushResult{}, a.answer
	}
	return github.PushResult{SHA: pushedSHA, URL: "https://github.com/acme/site/commit/" + pushedSHA, Repository: "acme/site", Branch: "fix-ci"}, nil
}

type pushStage struct {
	p   *platform.Platform
	app *pushingApp
}

// stagePush is an isolated deployment whose GitHub client files its runs
// in site and answers with lead, on acme/site, whose pull request #7 has
// a failing check at its head. mutate changes the client.
func stagePush(t *testing.T, mutate func(*clients.Client)) *pushStage {
	t.Helper()
	f := &fakes{}
	host := newCodeHost(t)
	host.add("acme/site", "fix-ci", pullHeadSHA, map[string]string{"ci/check.sh": failingScript, "README.md": "# site\n"})
	app := &pushingApp{appInstallation: &appInstallation{installation: &installation{Fake: f.githubFor("token-gh"), repos: []string{"acme/site"}}, host: host, app: true}}
	// A comment on a pull request is pinned to its head when it arrives.
	pr := github.Context{}
	pr.Subject.Number, pr.Subject.Title, pr.Subject.State = 7, "Fix CI", "open"
	pr.Subject.Head.SHA, pr.Subject.Head.Ref = pullHeadSHA, "fix-ci"
	pr.Subject.User.Login, pr.Subject.User.ID = "ana", 583231
	if err := f.githubFor("token-gh").SeedContext(github.Ref{Owner: "acme", Repo: "site", Number: 7}, pr); err != nil {
		t.Fatal(err)
	}
	cfg := f.config()
	cfg.GitHubAPI = func(string) github.API { return app }
	cfg.Sandbox = isolation.Sandbox{Leaser: &isolationtest.Leaser{Dir: t.TempDir()}, Name: "test"}
	cfg.Log = slog.New(slog.NewTextHandler(t.Output(), &slog.HandlerOptions{Level: slog.LevelWarn}))
	p := stage(t, &cast{says: map[string][][]sdktypes.Delta{"lead": {say("Done.")}}}, cfg)
	if _, err := p.CreateProject(t.Context(), tenant, projects.Writer{By: "ada"}, platform.ProjectInput{Name: "site"}); err != nil {
		t.Fatal(err)
	}
	in := platform.ClientInput{
		Client: clients.Client{
			ID: "gh", Name: "GitHub", Surface: clients.GitHub, Enabled: true,
			Identity: clients.Identity{Owners: []string{"acme"}, Installation: "101"}, DefaultAgent: "lead",
			Home:   &clients.Home{Project: "site"},
			GitHub: &clients.GitHubOptions{Login: "humagen[bot]", PushPullRequests: true},
		},
		Token: clients.SecretInput{Value: "token-gh"}, SigningSecret: clients.SecretInput{Value: "secret-gh"},
	}
	if mutate != nil {
		mutate(&in.Client)
	}
	create(t, p, tenant, in)
	return &pushStage{p: p, app: app}
}

// asked is the completed run a collaborator's mention on pull request #7
// started, and a turn of it with the coding tools.
func (s *pushStage) asked(t *testing.T, delivery, login string) (runs.Run, runtime.Request) {
	t.Helper()
	run := await(t, s.p, runtime.RunID(tenant, githubMention(t, s.p, delivery, 7, login, "@humagen fix the failing check")), runs.Completed)
	return run, runtime.Request{RunID: run.ID, Tenant: tenant, Definition: native.Revision{
		Spec:    native.Spec{Name: "lead", Tools: []string{platform.ToolShell, platform.ToolFileWrite, platform.ToolGitHubPushPR}},
		Version: wire.VersionOf(1),
	}}
}

// fix checks the pull request's head out, writes the fixed script into the
// working directory at its repository path under pr/, and asks for it to
// be pushed.
func (s *pushStage) fix(t *testing.T, req runtime.Request) (string, error) {
	t.Helper()
	ctx, claim := s.p.Claim(t.Context(), req)
	defer func() { _ = claim.Release(context.WithoutCancel(ctx)) }()
	out, err := useIn(t, ctx, s.p, req, platform.ToolShell, map[string]any{"command": "cat ../project/repos/acme/site/ci/check.sh ../project/repos/checkouts.json"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "exit 1") || !strings.Contains(out, `"ref": "pull/7"`) || !strings.Contains(out, pullHeadSHA) {
		t.Fatalf("the pull request's head is not checked out: %q", out)
	}
	// The script is fixed; the README is copied unchanged.
	for name, content := range map[string]string{"pr/ci/check.sh": passingScript, "pr/README.md": "# site\n"} {
		if _, err := useIn(t, ctx, s.p, req, platform.ToolFileWrite, map[string]any{"path": name, "content": content}); err != nil {
			t.Fatal(err)
		}
	}
	return useIn(t, ctx, s.p, req, platform.ToolGitHubPushPR, map[string]any{"message": "fix: make the check pass", "dir": "pr", "paths": []any{"ci/check.sh", "README.md"}})
}

// The person whose comment started the turn, who can write to the
// repository, has the tested file pushed to the pull request's branch: one
// commit on top of the head the run checked out, with only the file that
// changed, naming who asked. The push is audited.
func TestAWritersTestedFixIsPushedToThePullRequestsBranch(t *testing.T) {
	s := stagePush(t, nil)
	run, req := s.asked(t, "push-1", "ana")
	if run.Project != "site" {
		t.Fatalf("the run is filed in %q", run.Project)
	}
	// The connection's actions list the push, so an admin can turn it off.
	inventory, err := s.p.ClientCapabilities(tenant, "gh")
	if err != nil {
		t.Fatal(err)
	}
	listed := false
	for _, a := range inventory.Actions {
		listed = listed || a.ID == platform.ToolGitHubPushPR && a.Enabled
	}
	if !listed {
		t.Fatalf("the connection's actions do not list the push: %+v", inventory.Actions)
	}
	before := time.Now().Add(-time.Minute)
	out, err := s.fix(t, req)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, pushedSHA) || !strings.Contains(out, "fix-ci") || !strings.Contains(out, "@ana") {
		t.Fatalf("push = %q", out)
	}
	s.app.mu.Lock()
	pushes := append([]github.PullPush(nil), s.app.pushes...)
	s.app.mu.Unlock()
	if len(pushes) != 1 {
		t.Fatalf("pushed %d times", len(pushes))
	}
	push := pushes[0]
	if push.Asker != "ana" || push.AskerID != 583231 || push.Expected != pullHeadSHA || push.Changes.Message != "fix: make the check pass" ||
		len(push.Changes.Files) != 1 || push.Changes.Files[0] != (github.FileEdit{Path: "ci/check.sh", Content: passingScript}) {
		t.Fatalf("pushed %+v", push)
	}
	if !strings.Contains(push.Body, "Asked by @ana on acme/site#7.") || push.Operation == "" {
		t.Fatalf("the commit's body = %q", push.Body)
	}
	if c := repoRecord(t, s.p, run.ID, "acme/site"); c.Ref != "pull/7" || c.Commit != pullHeadSHA || c.Status != runs.RepoCheckedOut {
		t.Fatalf("the checkout = %+v", c)
	}
	records, err := s.p.Audit.List(tenant, audit.Query{From: before, To: time.Now().Add(time.Minute)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	audited := false
	for _, r := range records {
		audited = audited || r.Action == "client.action" && r.After["action"] == platform.ToolGitHubPushPR && r.After["asker"] == "ana" && r.After["head"] == pullHeadSHA && r.Outcome == audit.Succeeded
	}
	if !audited {
		t.Fatalf("the push was not audited: %+v", records)
	}
}

// Someone GitHub says cannot write to the repository gets the change as a
// patch for the reply, never a push.
func TestAnAskerWhoCannotWriteGetsAPatch(t *testing.T) {
	s := stagePush(t, nil)
	s.app.answer = &github.PushRefusal{Rule: github.PushWriteAccess, Reason: "@rex cannot write to acme/site, so the fix was not pushed."}
	_, req := s.asked(t, "push-2", "rex")
	_, err := s.fix(t, req)
	if !errors.Is(err, operations.ErrDenied) {
		t.Fatalf("err = %v, want a refusal", err)
	}
	for _, want := range []string{"not pushed: @rex cannot write to acme/site", "--- a/ci/check.sh\n+++ b/ci/check.sh\n@@ -1,2 +1,2 @@\n #!/bin/sh\n-exit 1\n+exit 0\n"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("the refusal lacks %q: %v", want, err)
		}
	}
}

// A connection that does not push, and a run no pull request asked for,
// are not offered the push and check nothing out for it.
func TestARunThatMayNotPushIsNotOfferedThePush(t *testing.T) {
	s := stagePush(t, func(c *clients.Client) { c.GitHub.PushPullRequests = false })
	_, req := s.asked(t, "push-3", "ana")
	ctx, claim := s.p.Claim(t.Context(), req)
	defer func() { _ = claim.Release(context.WithoutCancel(ctx)) }()
	out, err := useIn(t, ctx, s.p, req, platform.ToolShell, map[string]any{"command": "ls ../project/repos 2>&1; true"})
	if err != nil || strings.Contains(out, "acme") {
		t.Fatalf("a run that may not push checked the pull request out: %q, %v", out, err)
	}
	_, err = useIn(t, ctx, s.p, req, platform.ToolGitHubPushPR, map[string]any{"message": "fix", "paths": []any{"ci/check.sh"}})
	if !errors.Is(err, operations.ErrDenied) || !strings.Contains(err.Error(), "does not push to pull request branches") {
		t.Fatalf("err = %v", err)
	}

	console := stagePush(t, nil)
	_, req = console.asked(t, "push-4", "ana")
	req.RunID = "run-from-nowhere"
	if _, err := useIn(t, t.Context(), console.p, req, platform.ToolGitHubPushPR, map[string]any{"message": "fix", "paths": []any{"ci/check.sh"}}); !errors.Is(err, operations.ErrDenied) {
		t.Fatalf("a run no pull request asked for = %v", err)
	}
}

func TestAnUnconfirmedPushDoesNotOfferThePatch(t *testing.T) {
	s := stagePush(t, nil)
	s.app.answer = github.ErrPushUnconfirmed
	_, req := s.asked(t, "push-unconfirmed", "ana")
	_, err := s.fix(t, req)
	if !errors.Is(err, github.ErrPushUnconfirmed) || strings.Contains(err.Error(), "not pushed") || strings.Contains(err.Error(), "--- a/") {
		t.Fatalf("unconfirmed push: %v", err)
	}
}
