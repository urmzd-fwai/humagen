package platform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	ghtransport "github.com/urmzd/humagen-sdk/orchestration/connectors/github"
	"github.com/urmzd/humagen-sdk/orchestration/isolation"

	"github.com/urmzd/humagen/pkg/checkouts"
	"github.com/urmzd/humagen/pkg/integrations/github"
	"github.com/urmzd/humagen/pkg/runs"
	"github.com/urmzd/humagen/pkg/threads"
)

// A session's repositories in its runs' instances (docs/reference/sessions.md,
// "Repositories in the sandbox").
//
// When a run of a session that chose repositories leases its instance,
// runRepos checks each one out into the instance's /project, which is read
// only inside: /project/repos/<owner>/<name>, at one commit. The commit is
// the default branch's head when the run starts, or the ref the session
// pinned ("owner/name@ref"); once known it is kept on the run's record, so a
// retried attempt checks out the same commit.
//
// The checkout is read through the workspace's GitHub App, with a token
// minted for that one repository with read permissions only
// (github.RepoToken). The token lives in this process for the download and
// is never written into the instance, a file, a log or the model's context.
// A commit is downloaded once per tenant and kept on this host
// (pkg/checkouts); later runs copy it from there.
//
// A repository that cannot be checked out does not stop the run: the run's
// record says why (runs.RepoCheckout), /project/repos/checkouts.json tells
// the agent, and the session's Environment panel tells the person. A change
// to a repository goes through the fix pull request path, never a push from
// the instance: the instance holds no credential and no .git.

// Where a run's repositories are, inside its instance's ProjectDir.
const (
	// RepoCheckoutDir holds one directory per repository, owner/name.
	RepoCheckoutDir = "repos"
	// RepoCheckoutManifest lists each repository's commit, or why it is
	// missing. A GitHub owner name holds no dot, so it never names a
	// repository's directory.
	RepoCheckoutManifest = RepoCheckoutDir + "/checkouts.json"
)

// MaxCheckoutFileBytes is the largest file checked out; a larger one is
// skipped and listed. The other bounds on a run's repositories are the
// deployment's settings (Config.Checkouts, the System document's checkouts
// block), with pkg/checkouts' defaults.
const MaxCheckoutFileBytes = 8 << 20

// checkoutLimits are the deployment's bounds on a run's repositories, their
// defaults filled.
func (p *Platform) checkoutLimits() checkouts.Limits { return p.cfg.Checkouts.WithDefaults() }

// repoReader is a GitHub client that can read one repository through a
// token limited to it (github.HTTPAPI.RepoReader).
type repoReader interface {
	RepoReader(ctx context.Context, owner, repo string) (ghtransport.CheckoutAPI, error)
}

var _ repoReader = (*github.HTTPAPI)(nil)

// SessionRepo is one repository a session chose: "owner/name", and the
// ref it pinned, empty for the default branch.
type SessionRepo struct {
	Repo string
	Ref  string
}

// ParseSessionRepo reads a session's choice of a repository: "owner/name",
// or "owner/name@ref" to pin a branch, tag or full commit SHA. A pull
// request's ref is not taken: its head is whatever the person who opened it
// pushed, from a fork or not.
func ParseSessionRepo(s string) (SessionRepo, error) {
	repo, ref, pinned := strings.Cut(strings.TrimSpace(s), "@")
	owner, name, ok := strings.Cut(repo, "/")
	if !ok || owner == "" || name == "" || strings.Contains(name, "/") {
		return SessionRepo{}, fmt.Errorf("%w: a repo is owner/name, or owner/name@ref", threads.ErrInvalid)
	}
	if pinned {
		lower := strings.ToLower(ref)
		if !ghtransport.ValidCheckoutRef(ref) {
			return SessionRepo{}, fmt.Errorf("%w: %q is not a branch, tag or commit", threads.ErrInvalid, ref)
		}
		if strings.HasPrefix(lower, "pull/") || strings.HasPrefix(lower, "refs/pull/") {
			return SessionRepo{}, fmt.Errorf("%w: a session pins a branch, tag or commit, not a pull request's head", threads.ErrInvalid)
		}
	}
	return SessionRepo{Repo: repo, Ref: ref}, nil
}

// sessionRepos are the repositories the run's session chose, in order. A
// run that is not a session's has none.
func (p *Platform) sessionRepos(tenant, thread string) []SessionRepo {
	if thread == "" || p.Threads == nil {
		return nil
	}
	th, err := p.Threads.Get(tenant, thread)
	if err != nil || th.Session == nil {
		return nil
	}
	var out []SessionRepo
	for _, r := range th.Session.Repos {
		if sr, err := ParseSessionRepo(r); err == nil {
			out = append(out, sr)
		}
	}
	return out
}

// checkoutCache is this host's cache of checked-out commits, opened on
// first use under the platform's directory.
// It is held by this process alone (checkouts.ErrLocked for another
// process given the same directory) and released by Close.
func (p *Platform) checkoutCache() (*checkouts.Cache, error) {
	p.checkoutsMu.Lock()
	defer p.checkoutsMu.Unlock()
	if p.checkouts != nil {
		return p.checkouts, nil
	}
	if p.checkoutsClosed {
		return nil, errors.New("platform: closed")
	}
	c, err := checkouts.Open(filepath.Join(p.dir, "checkouts"), p.checkoutLimits().Options())
	if err != nil {
		// Asked again on the next checkout: another process may let go.
		return nil, err
	}
	p.checkouts = c
	return c, nil
}

// closeCheckouts lets another process open this server's checkouts.
func (p *Platform) closeCheckouts() error {
	p.checkoutsMu.Lock()
	defer p.checkoutsMu.Unlock()
	p.checkoutsClosed = true
	if p.checkouts == nil {
		return nil
	}
	err := p.checkouts.Close()
	p.checkouts = nil
	return err
}

// repoReaderFor is the reader of owner/name for the tenant: the first
// enabled GitHub client of the tenant that covers the repository and can
// mint a token for it alone. refused says why none may, in words for the
// person.
func (p *Platform) repoReaderFor(ctx context.Context, tenant, owner, name string) (reader repoReader, refused string) {
	repo := owner + "/" + name
	if !p.readableElsewhere(tenant, repo) {
		return nil, "its repository settings keep it to the runs it starts"
	}
	s := p.surfaces["github"]
	if s == nil {
		return nil, "this workspace has no GitHub client"
	}
	covered := false
	for _, st := range s.all() {
		c := st.client
		if c.Tenant != tenant || !c.Enabled {
			continue
		}
		named := c.GitHub != nil && slices.ContainsFunc(slices.Concat(c.GitHub.ReadRepositories, c.GitHub.ActionRepositories), func(r string) bool {
			return strings.EqualFold(strings.TrimSpace(r), repo)
		})
		if !named && !st.installed.Covers(ctx, owner, name) {
			continue
		}
		covered = true
		if st.repos != nil {
			return st.repos, ""
		}
	}
	if covered {
		return nil, "the GitHub client that reads it is not a GitHub App, so no token can be limited to this repository"
	}
	return nil, "no GitHub client of this workspace reads it"
}

// runRepos is the isolation.Files source of a run's repositories. Load
// never fails the lease: a repository it cannot check out is recorded and
// left out.
type runRepos struct {
	p           *Platform
	tenant, run string
}

// Load implements isolation.Files.
func (r *runRepos) Load(ctx context.Context, inst isolation.Instance) error {
	run, err := r.p.Runs.Get(r.tenant, r.run)
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, r.p.checkoutLimits().RunTimeout)
	defer cancel()
	var placed int64
	var out []runs.RepoCheckout
	// A run asked on a pull request it may push to has the pull request's
	// head first, in place of the session's choice of the same repository
	// (github_push_tool.go).
	pulled, ok := r.p.pullCheckout(ctx, run, inst, &placed)
	wants := r.p.sessionRepos(r.tenant, run.Thread)
	if ok {
		out = append(out, pulled)
		wants = slices.DeleteFunc(wants, func(w SessionRepo) bool { return strings.EqualFold(w.Repo, pulled.Repo) })
	}
	if len(out) == 0 && len(wants) == 0 {
		return nil
	}
	pinned := map[string]string{}
	for _, c := range run.Repos {
		if c.Commit != "" {
			pinned[strings.ToLower(c.Repo)] = c.Commit
		}
	}
	for _, w := range wants {
		c := r.p.checkoutRepo(ctx, r.tenant, w, pinned[strings.ToLower(w.Repo)], inst, &placed)
		if c.Status != runs.RepoCheckedOut {
			r.p.log.Info("platform: a session's repository was not checked out", "run", r.run, "repo", c.Repo, "status", c.Status, "reason", c.Reason)
		}
		out = append(out, c)
	}
	if raw, err := json.MarshalIndent(out, "", "  "); err == nil {
		if err := inst.Project().Write(ctx, RepoCheckoutManifest, strings.NewReader(string(raw)+"\n")); err != nil {
			r.p.log.Info("platform: the run's repository list was not written", "run", r.run, "error", err)
		}
	}
	if err := r.p.Runs.RecordRepos(r.tenant, r.run, out); err != nil {
		r.p.log.Info("platform: the run's repository record was not kept", "run", r.run, "error", err)
	}
	return nil
}

// Save implements isolation.Files. /project is read only inside, so there
// is nothing to keep.
func (*runRepos) Save(context.Context, isolation.Instance) error { return nil }

// checkoutRepo checks w out into inst, at commit when one is pinned, and
// says what became of it. placed is what the run's earlier repositories
// hold.
func (p *Platform) checkoutRepo(ctx context.Context, tenant string, w SessionRepo, commit string, inst isolation.Instance, placed *int64) runs.RepoCheckout {
	owner, name, _ := strings.Cut(w.Repo, "/")
	reader, refused := p.repoReaderFor(ctx, tenant, owner, name)
	return p.placeRepo(ctx, tenant, w, commit, inst, placed, reader, refused)
}

// placeRepo checks w out into inst through reader, at commit when one is
// known. A nil reader is refused for the reason refused gives.
func (p *Platform) placeRepo(ctx context.Context, tenant string, w SessionRepo, commit string, inst isolation.Instance, placed *int64, reader repoReader, refused string) runs.RepoCheckout {
	owner, name, _ := strings.Cut(w.Repo, "/")
	dir := path.Join(RepoCheckoutDir, owner, name)
	rec := runs.RepoCheckout{Repo: w.Repo, Ref: w.Ref, Commit: commit}
	failed := func(status, reason string) runs.RepoCheckout {
		rec.Status, rec.Reason = status, reason
		return rec
	}
	// broke records a failure in words safe for the agent and the person,
	// and keeps the error itself in the server's log.
	broke := func(stage string, err error) runs.RepoCheckout {
		p.log.Warn("platform: a session's repository was not checked out", "repo", w.Repo, "stage", stage, "error", err)
		return failed(runs.RepoFailed, stage+": "+checkoutReason(err))
	}
	if reader == nil {
		return failed(runs.RepoRefused, refused)
	}
	api, err := reader.RepoReader(ctx, owner, name)
	switch {
	case errors.Is(err, github.ErrNotApp):
		return failed(runs.RepoRefused, "the GitHub client that reads it is not a GitHub App, so no token can be limited to this repository")
	case errors.Is(err, github.ErrNotCovered):
		return failed(runs.RepoRefused, "the GitHub App's installation does not cover it")
	case err != nil:
		return broke("no token could be minted for it", err)
	}
	if rec.Commit == "" {
		sha, err := api.ResolveCommit(ctx, owner, name, w.Ref)
		if err != nil {
			return broke("its commit could not be read", err)
		}
		rec.Commit = sha
	}
	cache, err := p.checkoutCache()
	if err != nil {
		return broke("this server cannot keep checkouts", err)
	}
	limits := p.checkoutLimits()
	entry, err := cache.Get(ctx, checkouts.Key{Tenant: tenant, Repo: w.Repo, Commit: rec.Commit}, func(ctx context.Context, root *os.Root) (checkouts.Meta, error) {
		ctx, cancel := context.WithTimeout(ctx, limits.RepoTimeout)
		defer cancel()
		c, err := api.Checkout(ctx, owner, name, rec.Commit, root, ghtransport.CheckoutLimits{
			Bytes: limits.RepoBytes, Files: limits.RepoFiles, Entries: limits.Entries(), FileBytes: MaxCheckoutFileBytes, Timeout: limits.RepoTimeout,
		})
		if err != nil {
			return checkouts.Meta{}, err
		}
		m := checkouts.Meta{Files: c.Files, Bytes: c.Bytes}
		for _, s := range c.Skipped {
			m.Skipped = append(m.Skipped, s.Path+": "+s.Reason)
		}
		return m, nil
	})
	if err != nil {
		return broke("it could not be downloaded", err)
	}
	defer func() { _ = entry.Close() }()
	if *placed+entry.Meta.Bytes > limits.RunBytes {
		return failed(runs.RepoFailed, fmt.Sprintf("the run's repositories would hold more than %d bytes together", limits.RunBytes))
	}
	if err := placeCheckout(ctx, entry.FS(), inst, dir); err != nil {
		return broke("it could not be placed in the sandbox", err)
	}
	*placed += entry.Meta.Bytes
	rec.Status, rec.Dir = runs.RepoCheckedOut, isolation.ProjectDir+"/"+dir
	rec.Files, rec.Bytes, rec.Cached = entry.Meta.Files, entry.Meta.Bytes, entry.Cached
	rec.Skipped = entry.Meta.Skipped
	return rec
}

// checkoutReason says why a checkout failed in words the agent and the
// person may read. An error's own text, which can name a URL or a path on
// the server, stays in the log.
func checkoutReason(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "it took too long"
	case errors.Is(err, context.Canceled):
		return "the run ended first"
	case errors.Is(err, ghtransport.ErrCheckoutTooLarge):
		return "it is larger than a checkout may be"
	case errors.Is(err, ghtransport.ErrCheckoutRef):
		return "the ref is not a branch, a tag, or a commit on the default branch"
	case errors.Is(err, ghtransport.ErrCheckoutNotFound):
		return "GitHub did not find it, or the ref, for this workspace's App"
	case errors.Is(err, ghtransport.ErrCheckoutArchive):
		return "GitHub's archive was not the commit's tree"
	case errors.Is(err, checkouts.ErrLocked):
		return "another server process holds this server's checkouts"
	}
	return "GitHub could not be read"
}

// placeCheckout copies a checked-out tree into the instance's ProjectDir
// under dir. A copy that fails partway removes what it wrote.
func placeCheckout(ctx context.Context, tree fs.FS, inst isolation.Instance, dir string) error {
	ws := inst.Project()
	var wrote []string
	err := fs.WalkDir(tree, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		f, err := tree.Open(name)
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		key := dir + "/" + name
		if err := ws.Write(ctx, key, f); err != nil {
			return err
		}
		wrote = append(wrote, key)
		return nil
	})
	if err != nil {
		for _, k := range wrote {
			_ = ws.Delete(context.WithoutCancel(ctx), k)
		}
	}
	return err
}

// repoCheckoutNote tells a run's model where its session's repositories
// are, for the shell's description. It is empty for a run with none.
func (p *Platform) repoCheckoutNote(tenant, runID string, tools []string) string {
	if runID == "" {
		return ""
	}
	run, err := p.runRecordOf(tenant, runID)
	if err != nil || len(p.sessionRepos(tenant, run.Thread)) == 0 {
		return ""
	}
	note := " This session's repositories are checked out read only under " + isolation.ProjectDir + "/" + RepoCheckoutDir + "/<owner>/<name>, one commit each, with no .git and no credential; " +
		isolation.ProjectDir + "/" + RepoCheckoutManifest + " says which commit each is at, or why one is missing."
	if slices.Contains(tools, "github_create_fix_pr") {
		note += " To change one, copy what you need into the working directory and propose the change with github_create_fix_pr."
	}
	return note
}

// checkoutsState is the platform's cache of checked-out commits.
type checkoutsState struct {
	checkoutsMu     sync.Mutex
	checkouts       *checkouts.Cache
	checkoutsClosed bool
}
