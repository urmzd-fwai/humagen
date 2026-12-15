package github

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/urmzd/humagen-sdk/orchestration/address"
	transport "github.com/urmzd/humagen-sdk/orchestration/connectors/github"
)

// Pushing a fix to a pull request's own branch (docs/reference/github.md,
// "Push a fix to a pull request's branch").
//
// The SDK's CommitChanges commits a /fix to a pull request's head, and
// refuses a fork's head by design. A push from a pull request's session
// also takes a fork whose author allows edits from maintainers, refuses a
// default or protected branch, and names who asked in the commit, so it
// lives here, beside the merge (merge.go). It commits as CommitChanges
// does, with GitHub's createCommitOnBranch and its expectedHeadOid: one new
// commit on top of the head the turn checked out, or nothing. No ref is
// moved any other way, so nothing is ever force pushed.
//
// The commit is sent with a token minted for the head's repository alone,
// with the permissions the push needs alone (repo_token.go).

// PullHead is where a pull request's head is, as GitHub says now.
type PullHead struct {
	Number int
	State  string
	SHA    string
	Branch string
	// Repository is the head's repository, owner/name. It is empty when
	// the fork the head was in is gone.
	Repository string
	// DefaultBranch is the head repository's default branch.
	DefaultBranch string
	// Base is the base repository, owner/name.
	Base string
	// MaintainerCanModify says the author of a fork's pull request allows
	// edits from maintainers.
	MaintainerCanModify bool
}

// Fork reports whether the head is in another repository than the base.
func (h PullHead) Fork() bool { return !strings.EqualFold(h.Repository, h.Base) }

// PullPush is one fix pushed to a pull request's head.
type PullPush struct {
	// Asker is the GitHub login whose comment started the turn. They must
	// be able to write to the base repository when the push is made.
	Asker string
	// AskerID is the signed GitHub account identity captured at admission.
	AskerID int64
	// Expected is the head the turn checked out. The commit goes on top of
	// it, or nowhere.
	Expected string
	// Changes are the files, bounded as /fix's are
	// (transport.ValidateChanges). Message is the commit's first line.
	Changes ChangeRequest
	// Body is the rest of the commit message: who asked, and where.
	Body string
	// Operation names the call, so a retry after a lost answer finds its
	// commit instead of pushing it twice. Only its hash is written.
	Operation string
}

// PushResult is the commit a push made.
type PushResult struct {
	SHA, URL, Repository, Branch string
	// Recovered says the commit was made by an earlier attempt of the same
	// call, whose answer was lost.
	Recovered bool
}

// PullPushAPI reads a pull request's head and pushes a fix to it.
type PullPushAPI interface {
	PullHead(context.Context, Ref) (PullHead, error)
	PushPullHead(context.Context, Ref, PullPush) (PushResult, error)
}

var _ PullPushAPI = (*HTTPAPI)(nil)

// The rules a push keeps. A push one refuses is a PushRefusal with the
// rule's name.
const (
	PushNotApp          = "not_app"
	PushPermission      = "permission"
	PushWriteAccess     = "write_access"
	PushClosed          = "closed"
	PushHeadMoved       = "head_moved"
	PushFork            = "fork"
	PushDefaultBranch   = "default_branch"
	PushProtectedBranch = "protected_branch"
)

// ErrPushRefused is what every PushRefusal is.
var ErrPushRefused = errors.New("github: the push was refused")

// ErrPushUnconfirmed means the mutation was sent and its outcome is unknown.
var ErrPushUnconfirmed = errors.New("github: the push outcome is unknown")

// PushRefusal is a push a rule refused, and why, in words for the person
// who asked.
type PushRefusal struct {
	Rule   string
	Reason string
	// Missing are the App permissions a PushPermission refusal names.
	Missing []Permission
	// Head is the pull request's head now, for PushHeadMoved.
	Head string
}

func (r *PushRefusal) Error() string        { return r.Reason }
func (r *PushRefusal) Is(target error) bool { return target == ErrPushRefused }

// Permission is one GitHub App repository permission at a level, both as
// GitHub names them ("contents", "write").
type Permission struct{ Name, Level string }

// permissionTitles are the names GitHub's App settings show.
var permissionTitles = map[string]string{
	"contents": "Contents", "pull_requests": "Pull requests", "workflows": "Workflows", "metadata": "Metadata",
}

var permissionRank = map[string]int{"read": 1, "write": 2, "admin": 3}

// String is the permission in the words the App's settings use: the
// "Contents" repository permission set to "Read and write".
func (p Permission) String() string {
	title := permissionTitles[p.Name]
	if title == "" {
		title = p.Name
	}
	level := "Read-only"
	switch p.Level {
	case "write":
		level = "Read and write"
	case "admin":
		level = "Admin"
	}
	return fmt.Sprintf("the %q repository permission set to %q", title, level)
}

// workflowDir holds the files GitHub lets an App change only with the
// Workflows permission.
const workflowDir = ".github/workflows/"

// PushPermissions are the App permissions a push of changes needs:
// Contents to commit, Pull requests to read the pull request, Metadata to
// read who may write, and Workflows when a workflow file changes.
func PushPermissions(changes ChangeRequest) []Permission {
	need := []Permission{{"contents", "write"}, {"pull_requests", "read"}, {"metadata", "read"}}
	if slices.ContainsFunc(changes.Files, func(f FileEdit) bool { return strings.HasPrefix(f.Path, workflowDir) }) {
		need = append(need, Permission{"workflows", "write"})
	}
	return need
}

// missingPermissions are those of need that granted does not hold at
// their level.
func missingPermissions(need []Permission, granted map[string]string) []Permission {
	var out []Permission
	for _, p := range need {
		if permissionRank[granted[p.Name]] < permissionRank[p.Level] {
			out = append(out, p)
		}
	}
	return out
}

// permissionRefusal says, in plain words, which permissions the App needs
// on repo.
func permissionRefusal(repo string, missing []Permission) *PushRefusal {
	names := make([]string, 0, len(missing))
	for _, p := range missing {
		names = append(names, p.String())
	}
	them := "it"
	if len(names) > 1 {
		them = "them"
	}
	return &PushRefusal{Rule: PushPermission, Missing: missing, Reason: fmt.Sprintf(
		"The GitHub App needs %s on %s to push this fix. An owner of the App adds %s in the App's settings under Permissions, then accepts the change on the installation.",
		strings.Join(names, " and "), repo, them)}
}

// pushStatus is a request of a push that GitHub refused: its status, its
// message made safe (refusal.go), and the permissions GitHub says the
// request needs (X-Accepted-GitHub-Permissions).
type pushStatus struct {
	status   int
	message  string
	accepted []Permission
}

func (e *pushStatus) Error() string {
	return fmt.Sprintf("github: GitHub answered %d: %s", e.status, e.message)
}

// acceptedPermission is one name=level pair of X-Accepted-GitHub-Permissions.
var acceptedPermission = regexp.MustCompile(`^([a-z_]{1,40})=(read|write|admin)$`)

// acceptedPermissions reads the first set of permissions GitHub says would
// have let a request through: "contents=write; metadata=read", with other
// sets after a comma.
func acceptedPermissions(header string) []Permission {
	first, _, _ := strings.Cut(header, ",")
	var out []Permission
	for _, pair := range strings.Split(first, ";") {
		if m := acceptedPermission.FindStringSubmatch(strings.TrimSpace(pair)); m != nil {
			out = append(out, Permission{m[1], m[2]})
		}
	}
	return out
}

// forbidden turns a request GitHub refused for want of a permission into
// the refusal that names it: the permissions GitHub says the request
// needs, else fallback. Any other error is returned as it is.
func forbidden(err error, repo string, fallback ...Permission) error {
	var refused *pushStatus
	if !errors.As(err, &refused) || refused.status != http.StatusForbidden || !strings.Contains(strings.ToLower(refused.message), "not accessible by integration") {
		return err
	}
	missing := refused.accepted
	if len(missing) == 0 {
		missing = fallback
	}
	return permissionRefusal(repo, missing)
}

// pushRequest sends one request of a push to GitHub, with token when it is
// set, and reads its JSON answer into out. It follows no redirect, so it
// only ever reaches the repository it names.
func (a *HTTPAPI) pushRequest(ctx context.Context, client *http.Client, token, method, endpoint string, in, out any) error {
	var body io.Reader
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	c := *client
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return ErrReadRedirected }
	resp, err := c.Do(req)
	if err != nil {
		return fmt.Errorf("github: GitHub could not be reached: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var refused struct {
			Message string `json:"message"`
		}
		_ = json.NewDecoder(io.LimitReader(resp.Body, maxRefusalBody)).Decode(&refused)
		return &pushStatus{status: resp.StatusCode, message: safeText(refused.Message, maxMessage, token), accepted: acceptedPermissions(resp.Header.Get("X-Accepted-GitHub-Permissions"))}
	}
	if out == nil {
		return nil
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(out); err != nil {
		return fmt.Errorf("github: GitHub's answer could not be read")
	}
	return nil
}

// pushOwner and pushName are the GitHub owner and repository names a push
// takes.
var (
	pushOwner = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,38}$`)
	pushName  = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,100}$`)
)

func validPushRepo(owner, name string) bool {
	return pushOwner.MatchString(owner) && pushName.MatchString(name) && name != "." && name != ".."
}

// PullHead reads where a pull request's head is now, with the client's own
// credential. It needs the App's Pull requests permission.
func (a *HTTPAPI) PullHead(ctx context.Context, ref Ref) (PullHead, error) {
	if !validPushRepo(ref.Owner, ref.Repo) || ref.Number <= 0 {
		return PullHead{}, fmt.Errorf("github: a pull request is owner/name and a number")
	}
	var pull struct {
		Number              int    `json:"number"`
		State               string `json:"state"`
		MaintainerCanModify bool   `json:"maintainer_can_modify"`
		Head                struct {
			SHA  string `json:"sha"`
			Ref  string `json:"ref"`
			Repo *struct {
				FullName      string `json:"full_name"`
				DefaultBranch string `json:"default_branch"`
			} `json:"repo"`
		} `json:"head"`
		Base struct {
			Repo struct {
				FullName string `json:"full_name"`
			} `json:"repo"`
		} `json:"base"`
	}
	base := ref.Owner + "/" + ref.Repo
	endpoint := fmt.Sprintf("%s/repos/%s/%s/pulls/%d", a.base, url.PathEscape(ref.Owner), url.PathEscape(ref.Repo), ref.Number)
	if err := a.pushRequest(ctx, a.http, a.token, http.MethodGet, endpoint, nil, &pull); err != nil {
		return PullHead{}, forbidden(err, base, Permission{"pull_requests", "read"})
	}
	if pull.Number != ref.Number || !strings.EqualFold(pull.Base.Repo.FullName, base) || !transport.ValidSHA(pull.Head.SHA) || !transport.ValidCheckoutRef(pull.Head.Ref) {
		return PullHead{}, fmt.Errorf("github: the pull request's head could not be read")
	}
	head := PullHead{Number: pull.Number, State: pull.State, SHA: strings.ToLower(pull.Head.SHA), Branch: pull.Head.Ref, Base: pull.Base.Repo.FullName, MaintainerCanModify: pull.MaintainerCanModify}
	if r := pull.Head.Repo; r != nil {
		owner, name, _ := strings.Cut(r.FullName, "/")
		if validPushRepo(owner, name) {
			head.Repository, head.DefaultBranch = r.FullName, r.DefaultBranch
		}
	}
	return head, nil
}

// PushPullHead commits push's changes on top of the head the turn checked
// out, on the pull request's own head branch. It refuses, with a
// PushRefusal, when:
//
//   - the client is no GitHub App, or its installation lacks a permission
//     the push needs (the refusal names each one);
//   - the person who asked cannot write to the base repository now;
//   - the pull request is closed;
//   - its head is in a fork whose author did not allow edits from
//     maintainers, or one the installation does not reach;
//   - its head branch is its repository's default branch, or a protected
//     one;
//   - its head moved since the turn checked it out.
//
// GitHub checks the head again when it commits (expectedHeadOid), so a
// push that races another lands on neither.
func (a *HTTPAPI) PushPullHead(ctx context.Context, ref Ref, push PullPush) (PushResult, error) {
	if !validPushRepo(ref.Owner, ref.Repo) || ref.Number <= 0 {
		return PushResult{}, fmt.Errorf("github: a pull request is owner/name and a number")
	}
	if address.ValidWorkspace(push.Asker) != nil || !transport.ValidSHA(push.Expected) || push.Operation == "" || len(push.Body) > 4000 {
		return PushResult{}, fmt.Errorf("github: a push needs who asked, the head the turn checked out and the call it is")
	}
	if err := transport.ValidateChanges(push.Changes); err != nil {
		return PushResult{}, err
	}
	base := ref.Owner + "/" + ref.Repo
	if a.app == nil {
		return PushResult{}, &PushRefusal{Rule: PushNotApp, Reason: "The GitHub connection signs in with a personal token, not as a GitHub App, so it does not push."}
	}
	need := PushPermissions(push.Changes)
	installation, err := a.app.Installation(ctx)
	if err != nil {
		return PushResult{}, err
	}
	if missing := missingPermissions(need, installation.Permissions); len(missing) > 0 {
		return PushResult{}, permissionRefusal(base, missing)
	}
	if push.AskerID <= 0 {
		return PushResult{}, &PushRefusal{Rule: PushWriteAccess, Reason: "The run has no verified GitHub user ID for the asker."}
	}
	login, permission, err := a.linkedPermission(ctx, ref, push.AskerID)
	if err != nil {
		return PushResult{}, fmt.Errorf("github: @%s's access to %s could not be checked: %w", push.Asker, base, err)
	}
	if !strings.EqualFold(login, push.Asker) || (permission != "write" && permission != "admin") {
		return PushResult{}, &PushRefusal{Rule: PushWriteAccess, Reason: fmt.Sprintf("@%s cannot write to %s, so the fix was not pushed.", push.Asker, base)}
	}
	head, err := a.PullHead(ctx, ref)
	if err != nil {
		return PushResult{}, err
	}
	if head.State != "open" {
		return PushResult{}, &PushRefusal{Rule: PushClosed, Reason: fmt.Sprintf("Pull request #%d is not open.", ref.Number)}
	}
	if head.Repository == "" {
		return PushResult{}, &PushRefusal{Rule: PushFork, Reason: fmt.Sprintf("The repository pull request #%d came from is gone.", ref.Number)}
	}
	owner, name, _ := strings.Cut(head.Repository, "/")
	if head.Fork() {
		if !head.MaintainerCanModify {
			return PushResult{}, &PushRefusal{Rule: PushFork, Reason: fmt.Sprintf("Pull request #%d comes from the fork %s, and its author does not allow edits from maintainers.", ref.Number, head.Repository)}
		}
		if !strings.EqualFold(owner, installation.Account) {
			return PushResult{}, &PushRefusal{Rule: PushFork, Reason: fmt.Sprintf("Pull request #%d comes from the fork %s, which the GitHub App's installation does not reach.", ref.Number, head.Repository)}
		}
	}
	if head.DefaultBranch == "" {
		return PushResult{}, fmt.Errorf("github: the default branch of %s could not be read", head.Repository)
	}
	if head.Branch == head.DefaultBranch {
		return PushResult{}, &PushRefusal{Rule: PushDefaultBranch, Reason: fmt.Sprintf("The pull request's head is %s, the default branch of %s. Humagen never pushes to a default branch.", head.Branch, head.Repository)}
	}
	token, _, err := a.app.repoToken(ctx, owner, name, pushTokenPermissions(need))
	if errors.Is(err, ErrNotCovered) {
		return PushResult{}, &PushRefusal{Rule: PushFork, Reason: fmt.Sprintf("The GitHub App's installation does not reach %s, where the pull request's head is.", head.Repository)}
	}
	if err != nil {
		return PushResult{}, err
	}
	pusher := &http.Client{Transport: a.pushTransport(), Timeout: 30 * time.Second}
	if head.SHA != push.Expected {
		if done, ok := a.recoverPush(ctx, pusher, token, head, push); ok {
			return done, nil
		}
		return PushResult{}, headMoved(push.Expected, head.SHA)
	}
	protected, current, err := a.branchState(ctx, pusher, token, head)
	if err != nil {
		return PushResult{}, forbidden(err, head.Repository, Permission{"contents", "read"})
	}
	if protected {
		return PushResult{}, &PushRefusal{Rule: PushProtectedBranch, Reason: fmt.Sprintf("%s is a protected branch of %s. Humagen never pushes to a protected branch.", head.Branch, head.Repository)}
	}
	if current != push.Expected {
		return PushResult{}, headMoved(push.Expected, current)
	}
	result, err := a.commitOnHead(ctx, pusher, token, head, push)
	if errors.Is(err, ErrPushUnconfirmed) {
		// The response may have been lost after GitHub created the commit.
		// Re-read the branch and its marker without repeating the mutation.
		_, sha, readErr := a.branchState(ctx, pusher, token, head)
		if readErr == nil && sha != push.Expected {
			head.SHA = sha
			if recovered, ok := a.recoverPush(ctx, pusher, token, head, push); ok {
				return recovered, nil
			}
		}
	}
	return result, err
}

// pushTokenPermissions are the permissions a push's own token is minted
// with: what the commit needs, and nothing to read the pull request with.
func pushTokenPermissions(need []Permission) map[string]string {
	out := map[string]string{}
	for _, p := range need {
		if p.Name != "pull_requests" {
			out[p.Name] = p.Level
		}
	}
	return out
}

// pushTransport is the transport a push's own token is sent through: the
// client's, under its egress guard, holding no token of the App's.
func (a *HTTPAPI) pushTransport() http.RoundTripper {
	if a.narrow != nil {
		return a.narrow
	}
	return http.DefaultTransport
}

func headMoved(expected, now string) *PushRefusal {
	return &PushRefusal{Rule: PushHeadMoved, Head: now, Reason: fmt.Sprintf(
		"The pull request's head moved from %s to %s after this turn checked it out, so nothing was pushed. Ask again to work on the new head.", short(expected), short(now))}
}

func short(sha string) string { return sha[:min(len(sha), 12)] }

// pushMarker is the line a push's commit carries, so a retry of the same
// call recognises it. It is a hash: the call's id is not written.
func pushMarker(operation string) string {
	sum := sha256.Sum256([]byte("humagen.github.push.v1\x00" + operation))
	return "Humagen-Push: " + hex.EncodeToString(sum[:8])
}

// recoverPush finds the commit an earlier attempt of the same call made:
// the head now has one parent, the head the turn checked out, and carries
// the call's marker.
func (a *HTTPAPI) recoverPush(ctx context.Context, client *http.Client, token string, head PullHead, push PullPush) (PushResult, bool) {
	var commit struct {
		SHA     string `json:"sha"`
		URL     string `json:"html_url"`
		Parents []struct {
			SHA string `json:"sha"`
		} `json:"parents"`
		Commit struct {
			Message string `json:"message"`
		} `json:"commit"`
	}
	owner, name, _ := strings.Cut(head.Repository, "/")
	endpoint := fmt.Sprintf("%s/repos/%s/%s/commits/%s", a.base, url.PathEscape(owner), url.PathEscape(name), head.SHA)
	if a.pushRequest(ctx, client, token, http.MethodGet, endpoint, nil, &commit) != nil {
		return PushResult{}, false
	}
	if !strings.EqualFold(commit.SHA, head.SHA) || len(commit.Parents) != 1 || !strings.EqualFold(commit.Parents[0].SHA, push.Expected) ||
		!slices.Contains(strings.Split(commit.Commit.Message, "\n"), pushMarker(push.Operation)) {
		return PushResult{}, false
	}
	return PushResult{SHA: head.SHA, URL: commit.URL, Repository: head.Repository, Branch: head.Branch, Recovered: true}, true
}

// branchState reads whether the head branch is protected, and its commit.
func (a *HTTPAPI) branchState(ctx context.Context, client *http.Client, token string, head PullHead) (bool, string, error) {
	var branch struct {
		Name      string `json:"name"`
		Protected *bool  `json:"protected"`
		Commit    struct {
			SHA string `json:"sha"`
		} `json:"commit"`
	}
	owner, name, _ := strings.Cut(head.Repository, "/")
	endpoint := fmt.Sprintf("%s/repos/%s/%s/branches/%s", a.base, url.PathEscape(owner), url.PathEscape(name), url.PathEscape(head.Branch))
	if err := a.pushRequest(ctx, client, token, http.MethodGet, endpoint, nil, &branch); err != nil {
		return false, "", err
	}
	if branch.Protected == nil || branch.Name != head.Branch || !transport.ValidSHA(branch.Commit.SHA) {
		return false, "", fmt.Errorf("github: the pull request's branch could not be read")
	}
	return *branch.Protected, strings.ToLower(branch.Commit.SHA), nil
}

// graphqlEndpoint is GitHub's GraphQL API beside the REST API at a.base:
// /graphql on api.github.com, /api/graphql on GitHub Enterprise Server.
func (a *HTTPAPI) graphqlEndpoint() string {
	if strings.HasSuffix(a.base, "/api/v3") {
		return strings.TrimSuffix(a.base, "/v3") + "/graphql"
	}
	return a.base + "/graphql"
}

// commitOnHead makes the push's one commit with createCommitOnBranch:
// GitHub adds it on top of expectedHeadOid, or refuses.
func (a *HTTPAPI) commitOnHead(ctx context.Context, client *http.Client, token string, head PullHead, push PullPush) (PushResult, error) {
	additions, deletions := []map[string]string{}, []map[string]string{}
	for _, file := range push.Changes.Files {
		if file.Delete {
			deletions = append(deletions, map[string]string{"path": file.Path})
			continue
		}
		additions = append(additions, map[string]string{"path": file.Path, "contents": base64.StdEncoding.EncodeToString([]byte(file.Content))})
	}
	body := strings.TrimSpace(push.Body)
	if body != "" {
		body += "\n\n"
	}
	input := map[string]any{
		"branch":          map[string]string{"repositoryNameWithOwner": head.Repository, "branchName": head.Branch},
		"expectedHeadOid": push.Expected,
		"message":         map[string]string{"headline": push.Changes.Message, "body": body + pushMarker(push.Operation)},
		"fileChanges":     map[string]any{"additions": additions, "deletions": deletions},
	}
	request := map[string]any{
		"query":     `mutation($input: CreateCommitOnBranchInput!) { createCommitOnBranch(input: $input) { commit { oid url } } }`,
		"variables": map[string]any{"input": input},
	}
	var answer struct {
		Data struct {
			Result *struct {
				Commit struct {
					OID string `json:"oid"`
					URL string `json:"url"`
				} `json:"commit"`
			} `json:"createCommitOnBranch"`
		} `json:"data"`
		Errors []struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"errors"`
	}
	workflows := slices.ContainsFunc(push.Changes.Files, func(f FileEdit) bool { return strings.HasPrefix(f.Path, workflowDir) })
	contents := Permission{"contents", "write"}
	if err := a.pushRequest(ctx, client, token, http.MethodPost, a.graphqlEndpoint(), request, &answer); err != nil {
		var status *pushStatus
		if errors.As(err, &status) && status.status >= 400 && status.status < 500 && status.status != http.StatusRequestTimeout {
			return PushResult{}, forbidden(err, head.Repository, contents)
		}
		return PushResult{}, fmt.Errorf("%w: %v", ErrPushUnconfirmed, err)
	}
	if len(answer.Errors) > 0 {
		e := answer.Errors[0]
		message := safeText(e.Message, maxMessage, token)
		lower := strings.ToLower(message)
		switch {
		case strings.Contains(lower, "expected branch to point to"):
			return PushResult{}, headMoved(push.Expected, "a newer commit")
		case strings.Contains(lower, "protected branch") || strings.Contains(lower, "repository rule"):
			return PushResult{}, &PushRefusal{Rule: PushProtectedBranch, Reason: fmt.Sprintf("GitHub's rules for %s on %s refused the commit: %s", head.Branch, head.Repository, message)}
		case workflows && strings.Contains(lower, "workflow"):
			return PushResult{}, permissionRefusal(head.Repository, []Permission{{"workflows", "write"}})
		case e.Type == "FORBIDDEN" || strings.Contains(lower, "not accessible by integration"):
			return PushResult{}, permissionRefusal(head.Repository, []Permission{contents})
		}
		return PushResult{}, fmt.Errorf("%w: GitHub returned %s", ErrPushUnconfirmed, message)
	}
	if answer.Data.Result == nil || !transport.ValidSHA(answer.Data.Result.Commit.OID) || answer.Data.Result.Commit.URL == "" {
		return PushResult{}, fmt.Errorf("%w: GitHub returned no commit receipt", ErrPushUnconfirmed)
	}
	return PushResult{SHA: strings.ToLower(answer.Data.Result.Commit.OID), URL: answer.Data.Result.Commit.URL, Repository: head.Repository, Branch: head.Branch}, nil
}

// AppInstallation is the App's installation as GitHub describes it: the
// account it is installed on, and the permissions it was granted.
type AppInstallation struct {
	Account     string
	Permissions map[string]string
}

// Installation reads the App's installation (GET
// /app/installations/{id}, signed with the App's own key).
func (s *AppTokenSource) Installation(ctx context.Context) (AppInstallation, error) {
	now := time.Now().UTC()
	if s.clock != nil {
		now = s.clock().UTC()
	}
	jwtToken, err := SignAppJWT(s.appID, s.key, now)
	if err != nil {
		return AppInstallation{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s/app/installations/%s", s.base, url.PathEscape(s.installationID)), nil)
	if err != nil {
		return AppInstallation{}, err
	}
	req.Header.Set("Authorization", "Bearer "+jwtToken)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	resp, err := s.httpClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return AppInstallation{}, ctx.Err()
		}
		return AppInstallation{}, fmt.Errorf("github: the App's installation could not be read")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return AppInstallation{}, fmt.Errorf("github: reading the App's installation returned status %d", resp.StatusCode)
	}
	var out struct {
		Account struct {
			Login string `json:"login"`
		} `json:"account"`
		Permissions map[string]string `json:"permissions"`
	}
	const maxResponse = 1 << 20
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil || len(raw) > maxResponse || json.Unmarshal(raw, &out) != nil || address.ValidWorkspace(out.Account.Login) != nil {
		return AppInstallation{}, fmt.Errorf("github: the App's installation could not be read")
	}
	if out.Permissions == nil {
		out.Permissions = map[string]string{}
	}
	return AppInstallation{Account: out.Account.Login, Permissions: out.Permissions}, nil
}
