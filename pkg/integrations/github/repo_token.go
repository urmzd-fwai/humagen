package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	transport "github.com/urmzd/humagen-sdk/orchestration/connectors/github"
)

// A repository reader is the client's GitHub App acting for one repository
// only, read only: an installation token minted with that one repository
// and the contents and metadata read permissions, and nothing else. A
// checkout of a session's repository (internal/platform/repo_checkout.go)
// reads through one, so the token it holds could not write, and could not
// read any other repository the installation covers.

// ErrNotApp reports a client that authenticates with a token of its own,
// not as a GitHub App: GitHub mints no token narrowed to one repository for
// it.
var ErrNotApp = errors.New("github: the client is not a GitHub App, so no token can be limited to one repository")

// ErrNotCovered reports a repository the App's installation does not
// cover: GitHub mints no token for it.
var ErrNotCovered = errors.New("github: the App's installation does not cover the repository")

// RepoTokenPermissions are the only permissions a repository reader's
// token is asked for and accepted with.
var RepoTokenPermissions = map[string]string{"contents": "read", "metadata": "read"}

// RepoToken returns an installation token for owner/repo alone, with
// RepoTokenPermissions alone. A token GitHub answers with wider
// permissions, or for any other repository, is refused, so a reader never
// holds more than it asked for.
//
// The token is kept in this process, by repository, and given again while
// it outlives the caller: past ctx's deadline, or repoTokenHold from now
// for a ctx without one, by repoTokenSkew. Reuse widens nothing: the next
// checkout of the repository would be minted the same token's scope, one
// repository read only, by the same App installation, and whether the
// repository may be read at all is decided before each checkout asks
// (internal/platform/repo_checkout.go). A token GitHub refuses is dropped
// (forgetRepoToken), so a revoked one is not given again.
func (s *AppTokenSource) RepoToken(ctx context.Context, repo string) (string, error) {
	now := s.now()
	need := now.Add(repoTokenHold)
	if deadline, ok := ctx.Deadline(); ok {
		need = deadline
	}
	key := strings.ToLower(repo)
	s.repoMu.Lock()
	if t, ok := s.repoTokens[key]; ok && t.expiresAt.After(need.Add(repoTokenSkew)) {
		s.repoMu.Unlock()
		return t.token, nil
	}
	s.repoMu.Unlock()
	token, expiresAt, err := s.repoToken(ctx, "", repo, RepoTokenPermissions)
	if err != nil {
		return "", err
	}
	s.keepRepoToken(key, repoTokenEntry{token: token, expiresAt: expiresAt}, now)
	return token, nil
}

// How long a repository token is reused: until it would expire within
// repoTokenSkew of the end of its caller's context, or of repoTokenHold
// from now when the context has none. At most maxRepoTokens are kept.
const (
	repoTokenHold = 10 * time.Minute
	repoTokenSkew = time.Minute
	maxRepoTokens = 256
)

// repoTokenEntry is one repository's token and when GitHub says it
// expires.
type repoTokenEntry struct {
	token     string
	expiresAt time.Time
}

func (s *AppTokenSource) now() time.Time {
	if s.clock != nil {
		return s.clock().UTC()
	}
	return time.Now().UTC()
}

// keepRepoToken keeps t for key. Past maxRepoTokens the expired go first,
// then the one that expires soonest.
func (s *AppTokenSource) keepRepoToken(key string, t repoTokenEntry, now time.Time) {
	s.repoMu.Lock()
	defer s.repoMu.Unlock()
	if s.repoTokens == nil {
		s.repoTokens = map[string]repoTokenEntry{}
	}
	if _, ok := s.repoTokens[key]; !ok && len(s.repoTokens) >= maxRepoTokens {
		soonest := ""
		for k, e := range s.repoTokens {
			if !e.expiresAt.After(now) {
				delete(s.repoTokens, k)
				continue
			}
			if soonest == "" || e.expiresAt.Before(s.repoTokens[soonest].expiresAt) {
				soonest = k
			}
		}
		if len(s.repoTokens) >= maxRepoTokens {
			delete(s.repoTokens, soonest)
		}
	}
	s.repoTokens[key] = t
}

// forgetRepoToken drops repo's kept token when it is still token, so a
// token GitHub refused is minted again and a newer one is kept.
func (s *AppTokenSource) forgetRepoToken(repo, token string) {
	key := strings.ToLower(repo)
	s.repoMu.Lock()
	defer s.repoMu.Unlock()
	if t, ok := s.repoTokens[key]; ok && t.token == token {
		delete(s.repoTokens, key)
	}
}

// repoToken mints an installation token for one repository with perms
// alone, and says when it expires. A token GitHub answers with any other
// permission, or for any other repository, is refused. owner, when set,
// must own the repository GitHub names in its answer: the installation's
// account names repositories by name alone, so a name is checked against
// its owner too.
func (s *AppTokenSource) repoToken(ctx context.Context, owner, repo string, perms map[string]string) (string, time.Time, error) {
	if repo == "" || strings.ContainsAny(repo, "/\r\n") {
		return "", time.Time{}, fmt.Errorf("github: a repository token needs a repository name")
	}
	now := s.now()
	jwtToken, err := SignAppJWT(s.appID, s.key, now)
	if err != nil {
		return "", time.Time{}, err
	}
	body, _ := json.Marshal(map[string]any{"repositories": []string{repo}, "permissions": perms})
	endpoint := fmt.Sprintf("%s/app/installations/%s/access_tokens", s.base, url.PathEscape(s.installationID))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", time.Time{}, err
	}
	req.Header.Set("Authorization", "Bearer "+jwtToken)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	resp, err := s.httpClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return "", time.Time{}, ctx.Err()
		}
		return "", time.Time{}, fmt.Errorf("github: repository token request failed")
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusUnprocessableEntity || resp.StatusCode == http.StatusNotFound:
		// GitHub answers 422 for a repository the installation does not
		// cover.
		return "", time.Time{}, fmt.Errorf("%w: %s", ErrNotCovered, repo)
	case resp.StatusCode < 200 || resp.StatusCode >= 300:
		return "", time.Time{}, fmt.Errorf("github: repository token request returned status %d", resp.StatusCode)
	}
	var out struct {
		Token        string            `json:"token"`
		ExpiresAt    time.Time         `json:"expires_at"`
		Permissions  map[string]string `json:"permissions"`
		Repositories []struct {
			Name     string `json:"name"`
			FullName string `json:"full_name"`
		} `json:"repositories"`
		RepositorySelection string `json:"repository_selection"`
	}
	const maxResponse = 1 << 20
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil || len(raw) > maxResponse || json.Unmarshal(raw, &out) != nil {
		return "", time.Time{}, fmt.Errorf("github: repository token response was invalid")
	}
	if out.Token == "" || len(out.Token) > 4096 || strings.ContainsAny(out.Token, "\r\n\t ") {
		return "", time.Time{}, fmt.Errorf("github: repository token response carried no valid token")
	}
	if !out.ExpiresAt.IsZero() && !out.ExpiresAt.After(now) {
		return "", time.Time{}, fmt.Errorf("github: repository token response was already expired")
	}
	// GitHub never widens what it was asked for; if it ever did, the token
	// is not used.
	for perm, level := range out.Permissions {
		if perms[perm] != level {
			return "", time.Time{}, fmt.Errorf("github: repository token carried permission %s:%s it was not asked for; it was not used", perm, level)
		}
	}
	names := make([]string, 0, len(out.Repositories))
	for _, r := range out.Repositories {
		if owner != "" && !strings.EqualFold(r.FullName, owner+"/"+repo) {
			return "", time.Time{}, fmt.Errorf("%w: %s/%s", ErrNotCovered, owner, repo)
		}
		names = append(names, strings.ToLower(r.Name))
	}
	if out.RepositorySelection == "all" || len(names) != 1 || !slices.Contains(names, strings.ToLower(repo)) {
		return "", time.Time{}, fmt.Errorf("github: repository token was not limited to %s; it was not used", repo)
	}
	expiresAt := out.ExpiresAt
	if expiresAt.IsZero() {
		// GitHub's tokens last an hour; one that says nothing is taken to
		// last a little less, as the installation's own token is.
		expiresAt = now.Add(55 * time.Minute)
	}
	return out.Token, expiresAt, nil
}

// RepoReader returns a reader of owner/repo alone, through a token
// RepoToken minted for it. A client that is no App has none (ErrNotApp).
// The reader's requests go through the client's egress guard, as every
// other request of the client does.
func (a *HTTPAPI) RepoReader(ctx context.Context, owner, repo string) (transport.CheckoutAPI, error) {
	if a.app == nil {
		return nil, ErrNotApp
	}
	token, err := a.app.RepoToken(ctx, repo)
	if err != nil {
		return nil, err
	}
	next := a.narrow
	if next == nil {
		next = http.DefaultTransport
	}
	refused := refusedToken{next: next, forget: func() { a.app.forgetRepoToken(repo, token) }}
	return transport.NewHTTPAPIAt(a.base, token, &http.Client{Transport: refused}), nil
}

// refusedToken drops the kept repository token when GitHub answers a
// request made with it 401, 403 or 404: a token revoked, or a repository
// the installation no longer reaches, is minted again, or refused, on the
// next checkout rather than given again until it expires.
type refusedToken struct {
	next   http.RoundTripper
	forget func()
}

func (t refusedToken) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.next.RoundTrip(req)
	if err == nil {
		switch resp.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound:
			t.forget()
		}
	}
	return resp, err
}
