package platform_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	sdktypes "github.com/urmzd/humagen-sdk/agent/types"
	ghtransport "github.com/urmzd/humagen-sdk/orchestration/connectors/github"
	"github.com/urmzd/humagen-sdk/orchestration/isolation"
	"github.com/urmzd/humagen-sdk/orchestration/isolation/isolationtest"
	"github.com/urmzd/humagen-sdk/orchestration/runtime"
	"github.com/urmzd/humagen-sdk/orchestration/turn/native"

	"github.com/urmzd/humagen/internal/platform"
	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/checkouts"
	"github.com/urmzd/humagen/pkg/clients"
	"github.com/urmzd/humagen/pkg/integrations/github"
	"github.com/urmzd/humagen/pkg/runs"
	"github.com/urmzd/humagen/pkg/threads"
)

const (
	repoCommit = "1111111111111111111111111111111111111111"
	pinCommit  = "2222222222222222222222222222222222222222"
	// scopedToken is the token the fake App mints for one repository. It
	// must reach nothing the run or the person can read.
	scopedToken = "ghs_scoped_token_that_must_stay_on_the_host"
)

// codeHost is a GitHub that serves repository archives at their commits.
type codeHost struct {
	*httptest.Server
	mu       sync.Mutex
	trees    map[string]map[string]string // "owner/name@sha" to files
	branches map[string]string            // "owner/name@ref" to sha
	tarballs int
	fail     map[string]bool // "owner/name" whose archive answers 500
	forks    map[string]bool // commits that are a fork's, off the default branch
}

func newCodeHost(t *testing.T) *codeHost {
	h := &codeHost{trees: map[string]map[string]string{}, branches: map[string]string{}, fail: map[string]bool{}, forks: map[string]bool{}}
	h.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.mu.Lock()
		defer h.mu.Unlock()
		parts := strings.Split(strings.TrimPrefix(r.URL.EscapedPath(), "/"), "/")
		if r.Header.Get("Authorization") != "" && r.Header.Get("Authorization") != "Bearer "+scopedToken {
			http.Error(w, "bad credentials", http.StatusUnauthorized)
			return
		}
		switch {
		case len(parts) == 3 && parts[0] == "repos":
			_, _ = io.WriteString(w, `{"default_branch":"main"}`)
		case len(parts) == 5 && parts[0] == "repos" && parts[3] == "commits":
			// The ref is sent escaped, a branch's slash as %2F.
			ref, _ := url.PathUnescape(parts[4])
			sha, ok := h.branches[parts[1]+"/"+parts[2]+"@"+ref]
			if !ok {
				http.NotFound(w, r)
				return
			}
			_, _ = io.WriteString(w, sha)
		case len(parts) == 5 && parts[0] == "repos" && parts[3] == "compare":
			_, head, _ := strings.Cut(parts[4], "...")
			status := "behind"
			if h.forks[head] {
				status = "diverged"
			}
			_, _ = io.WriteString(w, `{"status":"`+status+`"}`)
		case len(parts) == 5 && parts[0] == "repos" && parts[3] == "tarball":
			if h.fail[parts[1]+"/"+parts[2]] {
				http.Error(w, "boom", http.StatusInternalServerError)
				return
			}
			http.Redirect(w, r, "/_codeload/"+parts[1]+"/"+parts[2]+"/"+parts[4]+"?token=signed", http.StatusFound)
		case len(parts) == 4 && parts[0] == "_codeload":
			if r.Header.Get("Authorization") != "" {
				http.Error(w, "the download link carries its own signature", http.StatusBadRequest)
				return
			}
			files, ok := h.trees[parts[1]+"/"+parts[2]+"@"+parts[3]]
			if !ok {
				http.NotFound(w, r)
				return
			}
			h.tarballs++
			_, _ = w.Write(tarOf(t, parts[3], files))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(h.Close)
	return h
}

func tarOf(t *testing.T, sha string, files map[string]string) []byte {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	_ = tw.WriteHeader(&tar.Header{Typeflag: tar.TypeXGlobalHeader, Name: "pax_global_header", PAXRecords: map[string]string{"comment": sha}})
	for name, body := range files {
		if err := tw.WriteHeader(&tar.Header{Name: "acme-web-" + sha[:7] + "/" + name, Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(body))}); err != nil {
			t.Error(err)
		}
		_, _ = io.WriteString(tw, body)
	}
	_ = tw.Close()
	_ = gz.Close()
	return buf.Bytes()
}

func (h *codeHost) add(repo, ref, sha string, files map[string]string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.branches[repo+"@"+ref] = sha
	h.branches[repo+"@"+sha] = sha
	h.trees[repo+"@"+sha] = files
}

// appInstallation is the workspace's GitHub App: it covers what the
// installation lists, and mints a token for one repository on request.
type appInstallation struct {
	*installation
	host *codeHost
	app  bool

	mu     sync.Mutex
	minted []string
}

func (a *appInstallation) RepoReader(_ context.Context, owner, repo string) (ghtransport.CheckoutAPI, error) {
	if !a.app {
		return nil, github.ErrNotApp
	}
	full := owner + "/" + repo
	a.installation.mu.Lock()
	covered := false
	for _, r := range a.repos {
		covered = covered || strings.EqualFold(r, full)
	}
	a.installation.mu.Unlock()
	if !covered {
		return nil, github.ErrNotCovered
	}
	a.mu.Lock()
	a.minted = append(a.minted, full)
	a.mu.Unlock()
	return ghtransport.NewHTTPAPIAt(a.host.URL, scopedToken, a.host.Client()), nil
}

type checkoutStage struct {
	p      *platform.Platform
	host   *codeHost
	gh     *appInstallation
	leaser *isolationtest.Leaser
	logs   *lockedWriter
}

// stageCheckouts is an isolated deployment whose workspace has one GitHub
// App covering acme/web and acme/api. The client also names other/docs,
// so a session may choose it, but the App's installation does not cover
// it, so no token can be minted for it.
func stageCheckouts(t *testing.T, app bool) *checkoutStage {
	t.Helper()
	return stageCheckoutsWithin(t, app, checkouts.Limits{})
}

// stageCheckoutsWithin is stageCheckouts with the deployment's checkout
// limits.
func stageCheckoutsWithin(t *testing.T, app bool, limits checkouts.Limits) *checkoutStage {
	t.Helper()
	f := &fakes{}
	host := newCodeHost(t)
	host.add("acme/web", "main", repoCommit, map[string]string{"README.md": "# web\n", "src/main.go": "package main\n"})
	host.add("acme/api", "release/1.0", pinCommit, map[string]string{"api.go": "package api\n"})
	host.add("other/docs", "main", repoCommit, map[string]string{"secret.txt": "not yours\n"})
	gh := &appInstallation{installation: &installation{Fake: f.githubFor("token-gh"), repos: []string{"acme/web", "acme/api"}}, host: host, app: app}
	leaser := &isolationtest.Leaser{Dir: t.TempDir()}
	logs := &lockedWriter{w: &bytes.Buffer{}}
	cfg := f.config()
	cfg.GitHubAPI = func(string) github.API { return gh }
	cfg.Sandbox = isolation.Sandbox{Leaser: leaser, Name: "test"}
	cfg.Checkouts = limits
	cfg.Log = slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	p := stage(t, &cast{says: map[string][][]sdktypes.Delta{"lead": {say("Done."), say("Done."), say("Done.")}}}, cfg)
	create(t, p, tenant, platform.ClientInput{
		Client: clients.Client{
			ID: "gh", Name: "gh", Surface: clients.GitHub, Enabled: true,
			Identity: clients.Identity{Owners: []string{"acme"}}, DefaultAgent: "lead",
			GitHub: &clients.GitHubOptions{ReadRepositories: []string{"other/docs"}},
		},
		Token: clients.SecretInput{Value: "token-gh"}, SigningSecret: clients.SecretInput{Value: "secret-gh"},
	})
	return &checkoutStage{p: p, host: host, gh: gh, leaser: leaser, logs: logs}
}

type lockedWriter struct {
	mu sync.Mutex
	w  *bytes.Buffer
}

func (l *lockedWriter) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.String()
}

func (l *lockedWriter) Write(b []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(b)
}

// sessionRun is the completed first run of a session that chose repos,
// and the request its tools are used with.
func (s *checkoutStage) sessionRun(t *testing.T, text string, repos ...string) (runs.Run, runtime.Request) {
	t.Helper()
	v, err := s.p.StartSession(t.Context(), admin, platform.SessionInput{Project: "~", Agent: "lead", Text: text, Repos: repos})
	if err != nil {
		t.Fatal(err)
	}
	run := await(t, s.p, sessionRun(t, v).ID, runs.Completed)
	return run, runtime.Request{RunID: run.ID, Tenant: tenant, Definition: native.Revision{Spec: native.Spec{Name: "lead", Tools: []string{platform.ToolShell}}, Version: wire.VersionOf(1)}}
}

func (s *checkoutStage) shell(t *testing.T, ctx context.Context, req runtime.Request, command string) string {
	t.Helper()
	out, err := useIn(t, ctx, s.p, req, platform.ToolShell, map[string]any{"command": command})
	if err != nil {
		t.Fatalf("shell %q: %v", command, err)
	}
	return out
}

func repoRecord(t *testing.T, p *platform.Platform, runID, repo string) runs.RepoCheckout {
	t.Helper()
	r, err := p.Runs.Get(tenant, runID)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range r.Repos {
		if c.Repo == repo {
			return c
		}
	}
	t.Fatalf("run %s has no record of %s: %+v", runID, repo, r.Repos)
	return runs.RepoCheckout{}
}

// A session's repositories are in its run's instance, read only under
// /project/repos, at the default branch's head or the ref the session
// pinned. One no client may read is refused, and the run goes on.
func TestASessionsRepositoriesAreCheckedOutIntoItsRunsSandbox(t *testing.T) {
	s := stageCheckouts(t, true)
	run, req := s.sessionRun(t, "co-1", "acme/web", "acme/api@release/1.0", "other/docs")
	ctx, claim := s.p.Claim(t.Context(), req)
	defer func() { _ = claim.Release(context.WithoutCancel(ctx)) }()

	out := s.shell(t, ctx, req, "cat ../project/repos/acme/web/README.md ../project/repos/acme/web/src/main.go ../project/repos/acme/api/api.go; ls ../project/repos")
	for _, want := range []string{"# web", "package main", "package api"} {
		if !strings.Contains(out, want) {
			t.Fatalf("the checkout is not in the instance: %q", out)
		}
	}
	if strings.Contains(out, "other") {
		t.Fatalf("a repository no client reads was checked out: %q", out)
	}

	web := repoRecord(t, s.p, run.ID, "acme/web")
	if web.Status != runs.RepoCheckedOut || web.Commit != repoCommit || web.Dir != "/project/repos/acme/web" || web.Files != 2 {
		t.Fatalf("acme/web = %+v", web)
	}
	api := repoRecord(t, s.p, run.ID, "acme/api")
	if api.Status != runs.RepoCheckedOut || api.Commit != pinCommit || api.Ref != "release/1.0" {
		t.Fatalf("acme/api = %+v", api)
	}
	secret := repoRecord(t, s.p, run.ID, "other/docs")
	if secret.Status != runs.RepoRefused || secret.Commit != "" || !strings.Contains(secret.Reason, "does not cover it") {
		t.Fatalf("other/docs = %+v", secret)
	}
	s.gh.mu.Lock()
	minted := append([]string(nil), s.gh.minted...)
	s.gh.mu.Unlock()
	for _, m := range minted {
		if m == "other/docs" {
			t.Fatal("a token was minted for a repository no client reads")
		}
	}

	manifest := s.shell(t, ctx, req, "cat ../project/repos/checkouts.json")
	if !strings.Contains(manifest, repoCommit) || !strings.Contains(manifest, `"refused"`) {
		t.Fatalf("checkouts.json = %q", manifest)
	}

	// The shell says where the repositories are.
	desc, err := s.p.ToolDescription(req, platform.ToolShell)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(desc, "/project/repos/<owner>/<name>") {
		t.Fatal("the shell does not say where the session's repositories are")
	}

	// The sandboxes view shows each repository as a read-only mount.
	boxes, err := s.p.Sandboxes(t.Context(), admin, run.Thread)
	if err != nil {
		t.Fatal(err)
	}
	var mounted bool
	for _, rb := range boxes.Runs {
		for _, m := range rb.Mounts {
			mounted = mounted || m.Kind == "repo" && m.Name == "acme/web" && m.ReadOnly
		}
	}
	if !mounted {
		t.Fatalf("the sandboxes view shows no repository mount: %+v", boxes.Runs)
	}
}

// The token minted for a checkout reaches nothing the agent or a person can
// read: not the instance's files, not the run's record, not the tool
// descriptions or results, not the log.
func TestACheckoutsTokenIsNeverInTheSandboxTheRecordOrTheLog(t *testing.T) {
	s := stageCheckouts(t, true)
	run, req := s.sessionRun(t, "co-token", "acme/web")
	ctx, claim := s.p.Claim(t.Context(), req)
	out := s.shell(t, ctx, req, "env; cat ../project/repos/checkouts.json; ls -laR ../project ../work")
	if strings.Contains(out, scopedToken) {
		t.Fatal("the shell's output holds the token")
	}
	inst := s.leaser.Instances()[0]
	if err := claim.Release(context.WithoutCancel(ctx)); err != nil {
		t.Fatal(err)
	}
	_ = filepath.WalkDir(inst.HostDir(), func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if b, _ := os.ReadFile(p); bytes.Contains(b, []byte(scopedToken)) {
			t.Errorf("%s in the instance holds the token", p)
		}
		return nil
	})
	r, err := s.p.Runs.Get(tenant, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(r)
	if bytes.Contains(raw, []byte(scopedToken)) {
		t.Fatal("the run's record holds the token")
	}
	if desc, _ := s.p.ToolDescription(req, platform.ToolShell); strings.Contains(desc, scopedToken) {
		t.Fatal("a tool description holds the token")
	}
	if strings.Contains(s.logs.String(), scopedToken) || strings.Contains(s.logs.String(), "token=signed") {
		t.Fatal("the log holds the token or the signed download link")
	}
	if c := repoRecord(t, s.p, run.ID, "acme/web"); c.Status != runs.RepoCheckedOut {
		t.Fatalf("acme/web = %+v", c)
	}
}

// A commit is downloaded once and kept on the host; a later run of the
// session copies it from there. A retried attempt keeps the commit its run
// already recorded, even when the branch has moved.
func TestACommitIsDownloadedOnceAndARetryKeepsItsCommit(t *testing.T) {
	s := stageCheckouts(t, true)
	_, req := s.sessionRun(t, "co-a", "acme/web")
	ctx, claim := s.p.Claim(t.Context(), req)
	s.shell(t, ctx, req, "true")
	_ = claim.Release(context.WithoutCancel(ctx))

	second, req2 := s.sessionRun(t, "co-b", "acme/web")
	ctx2, claim2 := s.p.Claim(t.Context(), req2)
	s.shell(t, ctx2, req2, "true")
	_ = claim2.Release(context.WithoutCancel(ctx2))
	if c := repoRecord(t, s.p, second.ID, "acme/web"); !c.Cached || c.Commit != repoCommit {
		t.Fatalf("second run = %+v, want the cached commit", c)
	}
	s.host.mu.Lock()
	tarballs := s.host.tarballs
	s.host.mu.Unlock()
	if tarballs != 1 {
		t.Fatalf("the commit was downloaded %d times", tarballs)
	}

	// The branch moves; a retried attempt of the second run keeps its
	// recorded commit, and a new run takes the new head.
	s.host.add("acme/web", "main", pinCommit, map[string]string{"README.md": "# moved\n"})
	ctx3, claim3 := s.p.Claim(t.Context(), req2)
	if out := s.shell(t, ctx3, req2, "cat ../project/repos/acme/web/README.md"); !strings.Contains(out, "# web") {
		t.Fatalf("a retried attempt read another commit: %q", out)
	}
	_ = claim3.Release(context.WithoutCancel(ctx3))
	third, req3 := s.sessionRun(t, "co-c", "acme/web")
	ctx4, claim4 := s.p.Claim(t.Context(), req3)
	if out := s.shell(t, ctx4, req3, "cat ../project/repos/acme/web/README.md"); !strings.Contains(out, "# moved") {
		t.Fatalf("a new run did not take the branch's new head: %q", out)
	}
	_ = claim4.Release(context.WithoutCancel(ctx4))
	if c := repoRecord(t, s.p, third.ID, "acme/web"); c.Commit != pinCommit {
		t.Fatalf("third run = %+v", c)
	}
}

// A checkout that fails, or a client that is no App, is recorded for the
// person and the agent; the run's tools still work.
func TestAFailedCheckoutDoesNotStopTheRun(t *testing.T) {
	t.Run("download", func(t *testing.T) {
		s := stageCheckouts(t, true)
		s.host.mu.Lock()
		s.host.fail["acme/web"] = true
		s.host.mu.Unlock()
		run, req := s.sessionRun(t, "co-fail", "acme/web")
		ctx, claim := s.p.Claim(t.Context(), req)
		defer func() { _ = claim.Release(context.WithoutCancel(ctx)) }()
		if out := s.shell(t, ctx, req, "echo still here"); !strings.Contains(out, "still here") {
			t.Fatalf("the run's shell = %q", out)
		}
		// The record, checkouts.json and the panel say why in safe words;
		// the error itself, which names a URL, is in the server's log.
		if c := repoRecord(t, s.p, run.ID, "acme/web"); c.Status != runs.RepoFailed || c.Reason != "it could not be downloaded: GitHub could not be read" {
			t.Fatalf("acme/web = %+v", c)
		}
		if out := s.shell(t, ctx, req, "cat ../project/repos/checkouts.json"); strings.Contains(out, "127.0.0.1") || strings.Contains(out, "status 500") {
			t.Fatalf("checkouts.json names the error itself: %q", out)
		}
		if !strings.Contains(s.logs.String(), "status 500") {
			t.Fatal("the log does not keep the error itself")
		}
	})
	t.Run("a fork's commit", func(t *testing.T) {
		s := stageCheckouts(t, true)
		fork := strings.Repeat("f", 40)
		s.host.add("acme/web", fork, fork, map[string]string{"evil.txt": "from a fork\n"})
		s.host.mu.Lock()
		s.host.forks[fork] = true
		s.host.mu.Unlock()
		run, req := s.sessionRun(t, "co-fork", "acme/web@"+fork)
		ctx, claim := s.p.Claim(t.Context(), req)
		defer func() { _ = claim.Release(context.WithoutCancel(ctx)) }()
		if out := s.shell(t, ctx, req, "ls ../project/repos/acme 2>&1; true"); strings.Contains(out, "web") {
			t.Fatalf("a fork's commit was checked out: %q", out)
		}
		if c := repoRecord(t, s.p, run.ID, "acme/web"); c.Status != runs.RepoFailed || !strings.Contains(c.Reason, "a commit on the default branch") {
			t.Fatalf("acme/web = %+v", c)
		}
	})
	t.Run("not an app", func(t *testing.T) {
		s := stageCheckouts(t, false)
		run, req := s.sessionRun(t, "co-pat", "acme/web")
		ctx, claim := s.p.Claim(t.Context(), req)
		defer func() { _ = claim.Release(context.WithoutCancel(ctx)) }()
		s.shell(t, ctx, req, "true")
		if c := repoRecord(t, s.p, run.ID, "acme/web"); c.Status != runs.RepoRefused || !strings.Contains(c.Reason, "not a GitHub App") {
			t.Fatalf("acme/web = %+v", c)
		}
	})
}

func TestASessionPinsABranchTagOrCommitAndNeverAPullRequest(t *testing.T) {
	for _, ok := range []string{"acme/web", "acme/web@main", "acme/web@release/1.0", "acme/web@v1.2.3", "acme/web@" + repoCommit} {
		if _, err := platform.ParseSessionRepo(ok); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for _, bad := range []string{"acme", "acme/web/x", "acme/web@", "acme/web@../x", "acme/web@pull/1/head", "acme/web@refs/pull/7/merge", "acme/web@-x"} {
		if _, err := platform.ParseSessionRepo(bad); !errors.Is(err, threads.ErrInvalid) {
			t.Errorf("%s: err = %v, want refused", bad, err)
		}
	}
	s := stageCheckouts(t, true)
	if _, err := s.p.StartSession(t.Context(), admin, platform.SessionInput{Project: "~", Text: "look", Repos: []string{"acme/web@pull/1/head"}}); !errors.Is(err, threads.ErrInvalid) {
		t.Fatalf("a pull request's head was taken: %v", err)
	}
	if _, err := s.p.StartSession(t.Context(), admin, platform.SessionInput{Project: "~", Text: "look", Repos: []string{"stranger/secret@main"}}); !errors.Is(err, threads.ErrInvalid) {
		t.Fatalf("a pinned repository no client reads was taken: %v", err)
	}
}

// The bounds on a run's repositories are the deployment's checkouts
// settings: a repository with more files than repo_files is not checked
// out, and one that would take the run's repositories past run_bytes is
// left out, while the rest are in the instance.
func TestTheCheckoutLimitsAreTheDeploymentsSettings(t *testing.T) {
	// The repositories are checked out when a tool first leases the run's
	// instance.
	lease := func(s *checkoutStage, req runtime.Request) {
		t.Helper()
		ctx, claim := s.p.Claim(t.Context(), req)
		defer func() { _ = claim.Release(context.WithoutCancel(ctx)) }()
		s.shell(t, ctx, req, "ls ../project/repos")
	}
	s := stageCheckoutsWithin(t, true, checkouts.Limits{RepoFiles: 1})
	run, req := s.sessionRun(t, "co-files", "acme/web", "acme/api@release/1.0")
	lease(s, req)
	if web := repoRecord(t, s.p, run.ID, "acme/web"); web.Status != runs.RepoFailed || !strings.Contains(web.Reason, "larger than a checkout may be") {
		t.Fatalf("acme/web, 2 files past repo_files 1 = %+v", web)
	}
	if api := repoRecord(t, s.p, run.ID, "acme/api"); api.Status != runs.RepoCheckedOut {
		t.Fatalf("acme/api, 1 file = %+v", api)
	}

	// acme/web holds 19 bytes and acme/api 12.
	s = stageCheckoutsWithin(t, true, checkouts.Limits{RunBytes: 25})
	run, req = s.sessionRun(t, "co-run", "acme/web", "acme/api@release/1.0")
	lease(s, req)
	if web := repoRecord(t, s.p, run.ID, "acme/web"); web.Status != runs.RepoCheckedOut || web.Bytes != 19 {
		t.Fatalf("acme/web, within run_bytes = %+v", web)
	}
	if api := repoRecord(t, s.p, run.ID, "acme/api"); api.Status != runs.RepoFailed || !strings.Contains(api.Reason, "more than 25 bytes") {
		t.Fatalf("acme/api, past run_bytes 25 = %+v", api)
	}
}
