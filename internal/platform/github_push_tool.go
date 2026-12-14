package platform

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strconv"
	"strings"

	sdktypes "github.com/urmzd/humagen-sdk/agent/types"
	transport "github.com/urmzd/humagen-sdk/orchestration/connectors/github"
	"github.com/urmzd/humagen-sdk/orchestration/event"
	"github.com/urmzd/humagen-sdk/orchestration/isolation"
	"github.com/urmzd/humagen-sdk/orchestration/runtime"
	"github.com/urmzd/humagen-sdk/sandbox/workspace"

	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/audit"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/clients"
	"github.com/urmzd/humagen/pkg/integrations/github"
	"github.com/urmzd/humagen/pkg/operations"
	"github.com/urmzd/humagen/pkg/runs"
)

// Pushing a fix to a pull request's branch (docs/reference/github.md,
// "Push a fix to a pull request's branch").
//
// A run asked on a GitHub pull request has the pull request's head checked
// out read only in its sandbox (pullCheckout), as a session's chosen
// repositories are. Its agent edits copies in its working directory and
// tests them there, then github_push_pr_branch commits the files it names
// on top of that head, on the pull request's own branch, with the GitHub
// App's token. It pushes only:
//
//	who    the person whose comment started the turn (the asker stamp admitted,
//	       githubAdmission), who can write to the repository now, and is one
//	       of the connection's askers when it names them
//	where  the pull request's own head branch: never a default or protected
//	       branch, and a fork's only when its author allows edits from
//	       maintainers and the installation reaches it
//	how    one commit on top of the checked-out head (GitHub's
//	       expectedHeadOid), never a force push
//	when   the connection turns pushes on (github.push_pull_requests) and
//	       allows the github_push_pr_branch action, and the workspace's
//	       action policy allows the call
//
// Anyone else, and anything another rule refuses, gets the change as a
// patch for the reply instead. The run stays in the connection's project
// (githubClientOwns), and the files go only to the repository they came
// from.

// ToolGitHubPushPR pushes a tested fix to the pull request a run was asked
// on.
const ToolGitHubPushPR = "github_push_pr_branch"

// Bounds on a push's patch, the reply's fallback.
const (
	// maxPushPatch is the most of a patch a refusal carries.
	maxPushPatch = 48 << 10
	// patchContext is how many unchanged lines a hunk shows on each side.
	patchContext = 3
)

// errNoPullSession refuses a push from a run no pull request asked for.
var errNoPullSession = fmt.Errorf("%w: only a run asked on a GitHub pull request pushes to that pull request's branch", operations.ErrDenied)

// pullSession is a run that may push to the pull request it was asked on.
type pullSession struct {
	// run is the run the tool is used in, and root the run the comment
	// started: the same run, or the root of the calls it made.
	run, root runs.Run
	client    clients.Client
	api       github.PullPushAPI
	reader    repoReader
	ref       github.Ref
	// asker is the GitHub login whose comment started the turn.
	asker   string
	askerID int64
}

func (s pullSession) repo() string { return s.ref.Owner + "/" + s.ref.Repo }

// pullRef is the ref a pull request's checkout is recorded under.
func pullRef(number int) string { return "pull/" + strconv.Itoa(number) }

// pushDenied is a push refused for reason.
func pushDenied(reason string) error { return fmt.Errorf("%w: %s", operations.ErrDenied, reason) }

// pullSessionOf is the pull request session a run may push in, read now,
// or why it may not. agent is the agent using the tool.
func (p *Platform) pullSessionOf(tenant, runID, agent string) (pullSession, error) {
	run, err := p.Runs.Get(tenant, runID)
	if err != nil || run.Tenant != tenant {
		return pullSession{}, errNoPullSession
	}
	root := run
	if run.Parent != "" {
		if root, err = p.Runs.Get(tenant, run.Root); err != nil || root.Tenant != tenant || root.Parent != "" {
			return pullSession{}, errNoPullSession
		}
	}
	if root.Origin != runs.OriginGitHub || root.Client == "" || run.Client != root.Client || run.Project != root.Project {
		return pullSession{}, errNoPullSession
	}
	repo, kind, number, ok := channelRepository(root.Tag().Channel)
	if !ok || kind != "pull" || number <= 0 {
		return pullSession{}, errNoPullSession
	}
	s := p.surfaces[github.Name]
	if s == nil {
		return pullSession{}, errNoPullSession
	}
	st := s.seat(tenant, root.Client)
	if st == nil {
		return pullSession{}, pushDenied("the GitHub connection that took this run is gone")
	}
	c, enabled := p.currentInstallation(st.client)
	switch {
	case !enabled || c.Surface != clients.GitHub || c.GitHub == nil:
		return pullSession{}, pushDenied("the GitHub connection that took this run is off")
	case !c.GitHub.PushPullRequests || !c.AllowsAction(ToolGitHubPushPR):
		return pullSession{}, pushDenied("this GitHub connection does not push to pull request branches")
	case !c.Routes(agent):
		return pullSession{}, pushDenied("this GitHub connection does not route to @" + agent)
	case st.pusher == nil || st.repos == nil:
		return pullSession{}, pushDenied("this GitHub connection is not a GitHub App, so it does not push")
	}
	meta := wire.Meta(root.Tag())
	asker := meta[metaGitHubAdmittedBy]
	if meta[metaGitHubAdmitted] != admittedAsker || asker == "" {
		return pullSession{}, pushDenied("only the person whose comment started this turn may have a fix pushed, and an automation or an automatic review started it")
	}
	if len(c.GitHub.Askers) > 0 && !slices.ContainsFunc(c.GitHub.Askers, func(a string) bool { return strings.EqualFold(a, asker) }) {
		return pullSession{}, pushDenied("@" + asker + " is not one of this GitHub connection's askers")
	}
	// The run is the connection's work in its own project, while the
	// reason it took the run still holds.
	if !p.githubClientOwns(root) {
		return pullSession{}, pushDenied("this run is not filed in the GitHub connection's project")
	}
	owner, name, _ := strings.Cut(repo, "/")
	askerID, _ := strconv.ParseInt(meta[metaGitHubAdmittedID], 10, 64)
	return pullSession{askerID: askerID, run: run, root: root, client: c, api: st.pusher, reader: st.repos, ref: github.Ref{Owner: owner, Repo: name, Number: number}, asker: asker}, nil
}

// githubPushOffered offers the push to a turn that may push. Any other is
// told to give a patch.
func (p *Platform) githubPushOffered(turn *ToolTurn) error {
	if _, err := p.pullSessionOf(turn.Request.Tenant, turn.Request.RunID, turn.Request.Agent()); err != nil {
		return &notOffered{err: err, note: "Do not push. Give the person the change as a unified diff in your reply."}
	}
	return nil
}

// pullCheckout checks the head of the pull request a run was asked on out
// into the run's instance, when the run may push to it: at the commit the
// run recorded, else at the head GitHub reports now. ok is false for any
// other run, which checks nothing out.
func (p *Platform) pullCheckout(ctx context.Context, run runs.Run, inst isolation.Instance, placed *int64) (runs.RepoCheckout, bool) {
	s, err := p.pullSessionOf(run.Tenant, run.ID, run.Agent)
	if err != nil {
		return runs.RepoCheckout{}, false
	}
	want := SessionRepo{Repo: s.repo(), Ref: pullRef(s.ref.Number)}
	if c, ok := pulledHead(run, want); ok {
		return p.placeRepo(ctx, run.Tenant, want, c.Commit, inst, placed, s.reader, ""), true
	}
	head, err := s.api.PullHead(ctx, s.ref)
	if err != nil {
		p.log.Warn("platform: a pull request's head was not read for its checkout", "run", run.ID, "repo", want.Repo, "error", err)
		return runs.RepoCheckout{Repo: want.Repo, Ref: want.Ref, Status: runs.RepoFailed, Reason: "the pull request's head could not be read"}, true
	}
	return p.placeRepo(ctx, run.Tenant, want, head.SHA, inst, placed, s.reader, ""), true
}

// pulledHead is the record of a run's checkout of its pull request's head.
func pulledHead(run runs.Run, want SessionRepo) (runs.RepoCheckout, bool) {
	for _, c := range run.Repos {
		if strings.EqualFold(c.Repo, want.Repo) && c.Ref == want.Ref && transport.ValidSHA(c.Commit) {
			return c, true
		}
	}
	return runs.RepoCheckout{}, false
}

func (p *Platform) githubPushTool(req runtime.Request, action func(event.Action) error) sdktypes.Tool {
	params := schema([]string{"message"}, map[string]string{
		"message": "One-line commit message, at most 200 bytes",
		"dir":     "Folder of the working directory that holds your edited files at their repository paths. Default: the working directory itself",
	})
	params.Properties["paths"] = sdktypes.PropertyDef{Type: sdktypes.SchemaArray, Description: "Repository paths you changed or added, each read from dir. At most 20 files in all", Items: &sdktypes.PropertyDef{Type: sdktypes.SchemaString}}
	params.Properties["deleted"] = sdktypes.PropertyDef{Type: sdktypes.SchemaArray, Description: "Repository paths to delete", Items: &sdktypes.PropertyDef{Type: sdktypes.SchemaString}}
	return &sdktypes.ToolFunc{Def: sdktypes.ToolDef{
		Name: ToolGitHubPushPR,
		Description: "Push your tested change to the branch of the GitHub pull request this conversation was asked on, as one commit on top of its head under " +
			isolation.ProjectDir + "/" + RepoCheckoutDir + "/<owner>/<name> (" + RepoCheckoutManifest + " names the commit, ref pull/<number>). " +
			"It pushes only for the person who asked, when they can write to the repository. When a rule refuses, it says why and returns the change as a patch: give that patch in your reply. Never claim a push without its commit.",
		Parameters: params,
	}, Fn: func(ctx context.Context, args map[string]any) (string, error) {
		s, err := p.pullSessionOf(req.Tenant, req.RunID, req.Agent())
		if err != nil {
			return "", fmt.Errorf("%w. Give the person the change as a unified diff in your reply", err)
		}
		head, ok := pulledHead(s.run, SessionRepo{Repo: s.repo(), Ref: pullRef(s.ref.Number)})
		if !ok || head.Status != runs.RepoCheckedOut {
			return "", pushDenied("the pull request's head is not checked out in this run's sandbox, so there is nothing to push on top of. Give the person the change as a unified diff in your reply")
		}
		changes, patch, err := p.pullChanges(ctx, req, s, args)
		if err != nil {
			return "", err
		}
		if s.askerID <= 0 {
			return "", fmt.Errorf("%w: the run has no verified GitHub user ID for the asker.\n\n%s", operations.ErrDenied, p.patchForReply(ctx, req, patch))
		}
		info, _ := sdktypes.ToolCallInfoFromContext(ctx)
		push := github.PullPush{Asker: s.asker, AskerID: s.askerID, Expected: head.Commit, Changes: changes, Body: p.pushBody(s), Operation: req.RunID + "/" + info.ID}

		project, person := p.operationPlace(req)
		actor := person
		if actor == "" {
			actor = "agent:" + req.Agent()
		}
		attempt, err := p.BeginAudit(auth.Principal{Tenant: req.Tenant, Subject: actor}, audit.Change{
			Action: "client.action", Resource: "client", ID: s.client.ID, Scope: "project", Project: project, Agent: req.Agent(), Thread: s.run.Thread,
			After: map[string]string{"action": ToolGitHubPushPR, "repository": s.repo(), "pull_request": strconv.Itoa(s.ref.Number), "asker": s.asker, "head": head.Commit, "files": strconv.Itoa(len(changes.Files))},
		})
		if err != nil {
			return "", err
		}
		result, err := s.api.PushPullHead(ctx, s.ref, push)
		if done := attempt.Finish(err); done != nil {
			p.LogAuditCompletionFailure(done)
		}
		if err != nil {
			if errors.Is(err, github.ErrPushUnconfirmed) {
				return "", fmt.Errorf("%w. Check the pull request's commit history before retrying or applying a patch", err)
			}
			reason := "GitHub did not take the commit (" + err.Error() + ")"
			var refused *github.PushRefusal
			if errors.As(err, &refused) {
				reason = refused.Reason
			}
			return "", fmt.Errorf("%w: not pushed: %s\n\n%s", operations.ErrDenied, reason, p.patchForReply(ctx, req, patch))
		}
		if action != nil {
			_ = action(event.Action{Name: ToolGitHubPushPR, Summary: fmt.Sprintf("Pushed commit %s to %s on %s", short(result.SHA), result.Branch, result.Repository)})
		}
		again := ""
		if result.Recovered {
			again = " An earlier attempt of this call had already made it."
		}
		return fmt.Sprintf("GitHub confirmed commit %s on %s, branch %s, on top of %s, pushed for @%s: %s.%s The pull request's checks now run on it.",
			result.SHA, result.Repository, result.Branch, short(head.Commit), s.asker, result.URL, again), nil
	}}
}

// short is a commit's first 12 characters.
func short(sha string) string { return sha[:min(len(sha), 12)] }

// pushBody is the commit message's body: who asked, on which pull
// request, and the session it was made in, when GitHub posts may link to
// the console.
func (p *Platform) pushBody(s pullSession) string {
	body := fmt.Sprintf("Asked by @%s on %s#%d.", s.asker, s.repo(), s.ref.Number)
	if link := p.runSessionLink(s.root.Tenant, s.root.Tenant, s.root.ID); link != "" {
		body += "\nSession: " + link
	}
	return body
}

// patchForReply is what a refusal tells the agent to give the person.
func (p *Platform) patchForReply(ctx context.Context, req runtime.Request, patch string) string {
	if len(patch) <= maxPushPatch {
		return "Give the person this patch in your reply, in a diff code block:\n\n" + patch
	}
	_, area, err := p.pushArea(ctx, req)
	if err != nil {
		return fmt.Sprintf("The patch could not be saved: %v", err)
	}
	defer func() { _ = area.close() }()
	return savePushPatch(ctx, area, patch)
}

// savePushPatch saves the exact diff for publish_artifact. Large diffs may
// need several files to fit the working directory's per-file limit.
func savePushPatch(ctx context.Context, area fileArea, patch string) string {
	name := "pr-fix-" + rand.Text()
	var paths []string
	for len(patch) > 0 {
		size := min(MaxFileBytes, len(patch))
		file := name + ".patch"
		if size < len(patch) || len(paths) > 0 {
			file = fmt.Sprintf("%s.patch.%03d", name, len(paths)+1)
		}
		if _, err := writeSandbox(ctx, area, file, patch[:size]); err != nil {
			return fmt.Sprintf("The complete patch could not be saved: %v", err)
		}
		paths = append(paths, file)
		patch = patch[size:]
	}
	if len(paths) == 1 {
		return "Publish the saved patch with publish_artifact and give its link in your reply: " + paths[0]
	}
	return "Publish each saved patch part with publish_artifact. Give the links in this order and ask the person to concatenate the files in order before applying: " + strings.Join(paths, ", ")
}

// pullChanges reads the files a push names from the run's working
// directory and the head they go on top of from its checkout: the change
// GitHub is sent, and the same change as a unified diff.
func (p *Platform) pullChanges(ctx context.Context, req runtime.Request, s pullSession, args map[string]any) (github.ChangeRequest, string, error) {
	message := strings.TrimSpace(arg(args, "message"))
	dir := strings.TrimSpace(arg(args, "dir"))
	if dir == "" {
		dir = "."
	}
	paths, err := pushPaths(args["paths"], "paths")
	if err != nil {
		return github.ChangeRequest{}, "", err
	}
	deleted, err := pushPaths(args["deleted"], "deleted")
	if err != nil {
		return github.ChangeRequest{}, "", err
	}
	if len(paths)+len(deleted) == 0 {
		return github.ChangeRequest{}, "", fmt.Errorf("%w: name the repository paths you changed (paths) or delete (deleted)", ErrSandbox)
	}
	inst, area, err := p.pushArea(ctx, req)
	if err != nil {
		return github.ChangeRequest{}, "", err
	}
	defer func() { _ = area.close() }()

	checkout := path.Join(RepoCheckoutDir, s.ref.Owner, s.ref.Repo)
	changes := github.ChangeRequest{Message: message}
	var patch strings.Builder
	for _, name := range paths {
		if slices.Contains(deleted, name) {
			return github.ChangeRequest{}, "", fmt.Errorf("%w: %q is both changed and deleted", ErrSandbox, name)
		}
		clean, err := cleanPath(path.Join(dir, name))
		if err != nil {
			return github.ChangeRequest{}, "", err
		}
		after, err := area.read(ctx, clean)
		if err != nil {
			return github.ChangeRequest{}, "", err
		}
		before, found, err := readCheckout(ctx, inst.Project(), path.Join(checkout, name))
		if err != nil {
			return github.ChangeRequest{}, "", err
		}
		if found && string(before) == string(after) {
			continue
		}
		changes.Files = append(changes.Files, github.FileEdit{Path: name, Content: string(after)})
		patch.WriteString(filePatch(name, string(before), string(after), !found, false))
	}
	for _, name := range deleted {
		before, found, err := readCheckout(ctx, inst.Project(), path.Join(checkout, name))
		if err != nil {
			return github.ChangeRequest{}, "", err
		}
		if !found {
			return github.ChangeRequest{}, "", fmt.Errorf("%w: %q is not in the checked-out head, so it cannot be deleted", ErrSandbox, name)
		}
		changes.Files = append(changes.Files, github.FileEdit{Path: name, Delete: true})
		patch.WriteString(filePatch(name, string(before), "", false, true))
	}
	if len(changes.Files) == 0 {
		return github.ChangeRequest{}, "", fmt.Errorf("%w: the files named are the same as the checked-out head, so there is nothing to push", ErrSandbox)
	}
	if err := transport.ValidateChanges(changes); err != nil {
		return github.ChangeRequest{}, "", err
	}
	return changes, patch.String(), nil
}

// pushArea opens the current isolated working directory. Closing it
// releases the working-files checkpoint lock.
func (p *Platform) pushArea(ctx context.Context, req runtime.Request) (isolation.Instance, fileArea, error) {
	claim, ok := isolation.RunFrom(ctx)
	if !ok || !claim.Isolated() {
		return nil, nil, fmt.Errorf("%w: a push reads the run's isolated sandbox, and this deployment runs tools on its own host. Give the person the change as a unified diff in your reply", ErrUnisolated)
	}
	inst, files, unlock, err := p.workingInstance(ctx, req, claim)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: the run's sandbox could not start: %w", ErrSandbox, err)
	}
	if files != nil {
		return inst, checkpointWorkingArea{files: files, inst: inst, unlock: unlock, now: p.now}, nil
	}
	unlock()
	return inst, workArea{ws: inst.Files()}, nil
}

// pushPaths reads a push's list of repository paths: an array of strings,
// or that array as JSON text. Absent is none.
func pushPaths(v any, name string) ([]string, error) {
	bad := fmt.Errorf("%w: %s must be an array of at most 20 repository paths", ErrSandbox, name)
	var raw []any
	switch d := v.(type) {
	case nil:
		return nil, nil
	case []string:
		for _, s := range d {
			raw = append(raw, s)
		}
	case []any:
		raw = d
	case string:
		if strings.TrimSpace(d) == "" {
			return nil, nil
		}
		var list []string
		if len(d) > 16<<10 || json.Unmarshal([]byte(d), &list) != nil {
			return nil, bad
		}
		for _, s := range list {
			raw = append(raw, s)
		}
	default:
		return nil, bad
	}
	if len(raw) > 20 {
		return nil, bad
	}
	out := make([]string, 0, len(raw))
	for _, each := range raw {
		s, ok := each.(string)
		s = strings.TrimSpace(s)
		if !ok || s == "" || path.IsAbs(s) || path.Clean(s) != s || s == "." || s == ".." || strings.HasPrefix(s, "../") {
			return nil, fmt.Errorf("%w: %q is not a repository path", ErrSandbox, each)
		}
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out, nil
}

// readCheckout reads a file of the checked-out head. found is false for a
// file the head does not have.
func readCheckout(ctx context.Context, project workspace.Workspace, key string) ([]byte, bool, error) {
	r, err := project.Read(ctx, key)
	if errors.Is(err, workspace.ErrNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("%w: the checked-out head could not be read", ErrSandbox)
	}
	defer func() { _ = r.Close() }()
	b, err := io.ReadAll(io.LimitReader(r, MaxCheckoutFileBytes+1))
	if err != nil || len(b) > MaxCheckoutFileBytes {
		return nil, false, fmt.Errorf("%w: the checked-out head could not be read", ErrSandbox)
	}
	return b, true, nil
}

// patchLines splits text into lines that keep their newline, so a last
// line without one differs from the same line with one.
func patchLines(s string) []string {
	if s == "" {
		return nil
	}
	lines := strings.SplitAfter(s, "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// filePatch is one file's change as a unified diff that patch -p1 and git
// apply take: one hunk from the first line that differs to the last, with
// patchContext lines around it. Empty for no change.
func filePatch(name, before, after string, created, deleted bool) string {
	if before == "" && after == "" && (created || deleted) {
		mode := "new file mode"
		if deleted {
			mode = "deleted file mode"
		}
		return fmt.Sprintf("diff --git %s %s\n%s 100644\n", strconv.Quote("a/"+name), strconv.Quote("b/"+name), mode)
	}
	a, b := patchLines(before), patchLines(after)
	pre := 0
	for pre < len(a) && pre < len(b) && a[pre] == b[pre] {
		pre++
	}
	suf := 0
	for suf < len(a)-pre && suf < len(b)-pre && a[len(a)-1-suf] == b[len(b)-1-suf] {
		suf++
	}
	if pre == len(a) && pre == len(b) {
		return ""
	}
	lead, trail := min(patchContext, pre), min(patchContext, suf)
	start := pre - lead
	from, to := "a/"+name, "b/"+name
	if created {
		from = "/dev/null"
	}
	if deleted {
		to = "/dev/null"
	}
	var w strings.Builder
	fmt.Fprintf(&w, "--- %s\n+++ %s\n@@ -%s +%s @@\n", from, to,
		hunkRange(start, len(a)-suf+trail-start), hunkRange(start, len(b)-suf+trail-start))
	line := func(mark byte, s string) {
		w.WriteByte(mark)
		w.WriteString(s)
		if !strings.HasSuffix(s, "\n") {
			w.WriteString("\n\\ No newline at end of file\n")
		}
	}
	for _, s := range a[start:pre] {
		line(' ', s)
	}
	for _, s := range a[pre : len(a)-suf] {
		line('-', s)
	}
	for _, s := range b[pre : len(b)-suf] {
		line('+', s)
	}
	for _, s := range a[len(a)-suf : len(a)-suf+trail] {
		line(' ', s)
	}
	return w.String()
}

// hunkRange is a hunk's lines in unified form: the first, counted from 1,
// and how many. An empty range names the line before it.
func hunkRange(start, count int) string {
	if count == 0 {
		return fmt.Sprintf("%d,0", start)
	}
	return fmt.Sprintf("%d,%d", start+1, count)
}
