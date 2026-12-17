package platform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/urmzd/humagen/pkg/accounts"
	"github.com/urmzd/humagen/pkg/audit"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/clients"
	"github.com/urmzd/humagen/pkg/connectionauth"
	"github.com/urmzd/humagen/pkg/people"
	"github.com/urmzd/humagen/pkg/personctx"

	"github.com/urmzd/humagen/internal/slackmanifest"
)

// A person links their own GitHub or Slack account through the connection
// consent every person-scoped service uses, begun and finished only in their
// own browser (AuthorizeAccount, then CompleteAccount on the consent's
// return): the state is theirs alone, bound to a secret that browser holds,
// and spent once. An agent's tool or an MCP client is refused. The callback
// asks the surface who signed in (GitHub's GET /user, Slack's OpenID Connect
// userInfo) and keeps only the answer, in Accounts. The token is used for
// that one request, revoked at the surface after it, and never written:
// posting requires a separate grant bound to the resulting link.
//
// Whom a surface's user acts for reads the link first, then the client's
// people map, each time it is asked (surface_people.go). A link puts its
// person in the workspace's directory, seen on that surface.

// The account-link connections, one per surface.
const (
	GitHubAccount = "github-account"
	SlackAccount  = "slack-account"
)

// accountKind is the kind of a preset that links a surface account.
const accountKind = "account_oauth"

// ErrAccountRefused reports a sign-in Humagen will not link: a Slack user
// from a team none of the workspace's Slack clients serves, or an identity
// the surface did not vouch for.
var ErrAccountRefused = errors.New("account refused")

// accountSurface is the surface an account-link connection links on.
func accountSurface(name string) (string, bool) {
	switch name {
	case GitHubAccount:
		return accounts.GitHub, true
	case SlackAccount:
		return accounts.Slack, true
	}
	return "", false
}

// accountProvider is an account link's fixed endpoints. GitHub's is the
// GitHub App's own user authorization; Slack's is Sign in with Slack.
func accountProvider(name string) connectionauth.Provider {
	switch name {
	case GitHubAccount:
		// A GitHub App's user authorization takes no scopes: what its token
		// may do is the app's permissions, and it is used only for GET /user.
		// GitHub shows the account choice on every sign-in (select_account).
		// Slack's OpenID Connect authorize documents no prompt parameter.
		// The token is revoked after its one read (connectionauth.revoke).
		return connectionauth.Provider{Name: name, Resource: "https://api.github.com/", Issuer: "https://github.com", AuthorizationURL: "https://github.com/login/oauth/authorize", TokenURL: "https://github.com/login/oauth/access_token", Prompt: "select_account", Revoke: connectionauth.RevokeGitHubApp}
	case SlackAccount:
		// The scopes are the ones the Slack app's manifest lists as its
		// user scopes when it is built for linking, so the two cannot drift.
		return connectionauth.Provider{Name: name, Resource: "https://slack.com/api/", Issuer: "https://slack.com", AuthorizationURL: "https://slack.com/openid/connect/authorize", TokenURL: "https://slack.com/api/openid.connect.token", Scopes: append([]string(nil), slackmanifest.LinkUserScopes...), Revoke: connectionauth.RevokeSlack}
	}
	return connectionauth.Provider{}
}

// identityPath is where each surface says who the token is for.
var identityPath = map[string]string{GitHubAccount: "user", SlackAccount: "openid.connect.userInfo"}

// accountPreset fills a person's account-link preset: whether they may link,
// and the account they linked.
func (p *Platform) accountPreset(who auth.Principal, c *ConnectionPreset) error {
	surface, _ := accountSurface(c.ID)
	switch {
	case who.Kind == auth.Machine:
		c.Reason = "Sign in as a person to connect your account."
	case !p.ConnectionAuth.Available(c.ID):
		c.Reason = "An administrator must give Humagen the " + c.Name + " app's OAuth client before people can connect " + c.Name + "."
	default:
		c.Available = true
	}
	if who.Kind == auth.Machine {
		return nil
	}
	// On GitHub a link acts only within the role the policy grants the
	// person's subject (githubLinkFound): say so before and after linking
	// when that role cannot start runs, since a group's role does not count.
	if c.ID == GitHubAccount && !p.byPolicy(who.Tenant, who.Subject).Can(auth.RunsWrite) {
		c.AskingNeedsGrant = true
	}
	held, err := p.Accounts.Of(who.Tenant, surface, who.Subject)
	if errors.Is(err, accounts.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	c.Connected, c.Account = true, &held
	c.Posting = p.ConnectionAuth.PostingEnabled(who.Tenant, who.Subject, c.ID, postingID(held))
	return nil
}

// ErrAccountInConsole refuses an account link begun or finished anywhere but
// the person's own browser: an agent's tool, an MCP client, a token.
var ErrAccountInConsole = fmt.Errorf("%w: connect your account from the console, in your own browser", ErrForbidden)

// IsAccountLink reports whether a connection links a surface account.
func IsAccountLink(name string) bool {
	_, ok := accountSurface(name)
	return ok
}

// AuthorizeAccount starts a person's account link from their own browser.
// binding is a secret only that browser holds (a cookie the API sets), and
// the consent completes only with it (CompleteAccount).
func (p *Platform) AuthorizeAccount(ctx context.Context, who auth.Principal, name string, in ConnectionAuthorizationInput, binding string) (connectionauth.Authorization, error) {
	if !IsAccountLink(name) {
		return connectionauth.Authorization{}, ErrProviderNotFound
	}
	if who.Kind != auth.User || who.Subject == "" {
		return connectionauth.Authorization{}, ErrForbidden
	}
	if binding == "" {
		return connectionauth.Authorization{}, ErrAccountInConsole
	}
	if (in.Scope != "" && in.Scope != "person") || in.Endpoint != "" || in.Registration != nil {
		return connectionauth.Authorization{}, personctx.ErrInvalid
	}
	if !p.ConnectionAuth.Available(name) {
		return connectionauth.Authorization{}, connectionauth.ErrUnavailable
	}
	attempt, err := p.BeginAudit(who, audit.Change{Action: "connection.authorize", Resource: "connection", ID: name, Subject: who.Subject, Route: "POST /api/connections/{provider}/authorize", Rule: string(auth.RunsWrite)})
	if err != nil {
		return connectionauth.Authorization{}, err
	}
	var out connectionauth.Authorization
	if in.Posting {
		surface, _ := accountSurface(name)
		held, e := p.Accounts.Of(who.Tenant, surface, who.Subject)
		if e != nil || !who.Can(auth.RunsWrite) {
			err = ErrForbidden
		} else {
			out, err = p.ConnectionAuth.BeginPosting(ctx, who.Tenant, who.Subject, name, binding, postingID(held))
		}
	} else {
		out, err = p.ConnectionAuth.BeginBound(ctx, who.Tenant, who.Subject, name, accountProvider(name).Resource, binding)
	}
	if completion := attempt.Finish(err); completion != nil {
		p.LogAuditCompletionFailure(completion)
	}
	return out, err
}

// CompleteAccount finishes a person's account link: their own state, spent
// once, in the browser that began it (binding), then who the surface says
// signed in, linked to them. A user another person linked is refused
// (accounts.ErrClaimed).
func (p *Platform) CompleteAccount(ctx context.Context, who auth.Principal, name, nonce, code, binding string) error {
	if !IsAccountLink(name) {
		return ErrProviderNotFound
	}
	if who.Kind != auth.User || who.Subject == "" {
		return ErrForbidden
	}
	if binding == "" {
		p.EndAccountLink(who, nonce, "POST /api/connections/{provider}/callback")
		return ErrAccountInConsole
	}
	attempt, err := p.BeginAudit(who, audit.Change{Action: "connection.connect", Resource: "connection", ID: name, Subject: who.Subject, Route: "POST /api/connections/{provider}/callback", Rule: string(auth.RunsWrite)})
	if err != nil {
		return err
	}
	err = p.linkAccount(ctx, who, name, nonce, code, binding)
	var ended *connectionauth.EndedError
	if errors.As(err, &ended) {
		p.recordEnded(who, ended.Provider, "POST /api/connections/{provider}/callback")
	}
	if completion := attempt.Finish(err); completion != nil {
		p.LogAuditCompletionFailure(completion)
	}
	return err
}

// EndAccountLink ends the account link consent whose state a callback
// presented without the browser's secret, from a caller that is not a
// browser session, or in a tab that began no link, and records that it did,
// under the provider the consent was for. route is the route it came by.
// A consent ended completes nothing afterwards; a state that names none
// changes nothing.
func (p *Platform) EndAccountLink(who auth.Principal, nonce, route string) {
	if p.ConnectionAuth == nil || nonce == "" || who.Tenant == "" {
		return
	}
	provider, err := p.ConnectionAuth.BoundProvider(who.Tenant, nonce)
	if err != nil || provider == "" {
		return
	}
	attempt, err := p.BeginAudit(who, audit.Change{Action: "connection.end", Resource: "connection", ID: provider, Subject: who.Subject, Route: route, Rule: string(auth.RunsRead)})
	if err != nil {
		p.log.Warn("platform: an account link callback could not be audited", "tenant", who.Tenant, "provider", provider, "err", err)
		return
	}
	ended, err := p.ConnectionAuth.EndBound(who.Tenant, nonce)
	if ended != "" {
		p.log.Warn("platform: a callback that did not match an account link's consent ended it", "tenant", who.Tenant, "provider", ended, "by", who.Subject)
	} else if err == nil {
		err = connectionauth.ErrInvalid
	}
	if completion := attempt.Finish(err); completion != nil {
		p.LogAuditCompletionFailure(completion)
	}
}

// recordEnded logs and audits a consent a callback ended, under the
// provider the consent was for.
func (p *Platform) recordEnded(who auth.Principal, provider, route string) {
	p.log.Warn("platform: a callback that did not match an account link's consent ended it", "tenant", who.Tenant, "provider", provider, "by", who.Subject)
	attempt, err := p.BeginAudit(who, audit.Change{Action: "connection.end", Resource: "connection", ID: provider, Subject: who.Subject, Route: route, Rule: string(auth.RunsWrite)})
	if err != nil {
		p.log.Warn("platform: an account link callback could not be audited", "tenant", who.Tenant, "provider", provider, "err", err)
		return
	}
	if completion := attempt.Finish(nil); completion != nil {
		p.LogAuditCompletionFailure(completion)
	}
}

func (p *Platform) linkAccount(ctx context.Context, who auth.Principal, name, nonce, code, binding string) error {
	surface, _ := accountSurface(name)
	if handled, err := p.ConnectionAuth.CompletePosting(ctx, who.Tenant, who.Subject, name, nonce, code, binding, func(id connectionauth.PostingIdentity) bool {
		held, e := p.Accounts.Of(who.Tenant, surface, who.Subject)
		return e == nil && who.Can(auth.RunsWrite) && postingID(held) == id
	}); handled || err != nil {
		return err
	}
	raw, err := p.ConnectionAuth.CompleteIdentity(ctx, who.Tenant, who.Subject, name, nonce, code, identityPath[name], binding)
	if err != nil {
		return err
	}
	var a accounts.Account
	switch name {
	case GitHubAccount:
		a, err = githubIdentity(raw)
	case SlackAccount:
		a, err = slackIdentity(raw)
		if err == nil && !p.servesSlackTeam(who.Tenant, a.Team) {
			err = fmt.Errorf("%w: that Slack account is in a workspace none of this workspace's Slack apps is installed in", ErrAccountRefused)
		}
	default:
		err = ErrProviderNotFound
	}
	if err != nil {
		return err
	}
	a.Subject, a.At = who.Subject, p.now()
	if _, err = p.Accounts.Link(who.Tenant, a); err != nil {
		return err
	}
	p.seeLinked(who.Tenant, a)
	return nil
}

// seeLinked records in the workspace's directory that a person was seen on
// the surface they linked. The link holds either way.
func (p *Platform) seeLinked(tenant string, a accounts.Account) {
	source := people.GitHub
	if a.Surface == accounts.Slack {
		source = people.Slack
	}
	if p.People == nil {
		return
	}
	if _, err := p.People.Ensure(tenant, a.Subject, source, p.now()); err != nil && !errors.Is(err, people.ErrLimit) {
		p.log.Warn("platform: a linked person could not be recorded", "tenant", tenant, "surface", a.Surface, "error", err)
	}
}

// disconnectAccount unlinks a person's own account, and drops any consent
// they began and did not finish.
func (p *Platform) disconnectAccount(who auth.Principal, name string) error {
	if who.Kind != auth.User || who.Subject == "" {
		return ErrForbidden
	}
	surface, _ := accountSurface(name)
	attempt, err := p.BeginAudit(who, audit.Change{Action: "connection.disconnect", Resource: "connection", ID: name, Subject: who.Subject, Route: "DELETE /api/connections/{provider}", Rule: string(auth.RunsWrite)})
	if err != nil {
		return err
	}
	err = p.Accounts.Unlink(who.Tenant, surface, who.Subject)
	if err == nil && p.ConnectionAuth != nil {
		err = p.ConnectionAuth.Disconnect(who.Tenant, who.Subject, name)
	}
	if completion := attempt.Finish(err); completion != nil {
		p.LogAuditCompletionFailure(completion)
	}
	return err
}

// servesSlackTeam reports whether one of a workspace's enabled Slack clients
// is installed in a Slack team.
func (p *Platform) servesSlackTeam(tenant, team string) bool {
	all, err := p.Clients.List(tenant)
	if err != nil || team == "" {
		return false
	}
	for _, c := range all {
		if c.Surface == clients.Slack && c.Enabled && c.Identity.Team == team {
			return true
		}
	}
	return false
}

var (
	githubLogin = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})$`)
	slackUser   = regexp.MustCompile(`^[UW][A-Z0-9]{2,30}$`)
	slackTeam   = regexp.MustCompile(`^[TE][A-Z0-9]{2,30}$`)
)

// githubIdentity reads GET /user: the numeric id is the key, the login is
// for display. Only a user signs in; a bot or an organization is refused.
func githubIdentity(raw []byte) (accounts.Account, error) {
	var u struct {
		ID     int64  `json:"id"`
		Login  string `json:"login"`
		Avatar string `json:"avatar_url"`
		Type   string `json:"type"`
	}
	if json.Unmarshal(raw, &u) != nil || u.ID <= 0 || !githubLogin.MatchString(u.Login) || (u.Type != "" && u.Type != "User") {
		return accounts.Account{}, fmt.Errorf("%w: GitHub did not say which user signed in", ErrAccountRefused)
	}
	return accounts.Account{Surface: accounts.GitHub, ID: strconv.FormatInt(u.ID, 10), Login: u.Login, Avatar: httpsURL(u.Avatar)}, nil
}

// slackIdentity reads OpenID Connect userInfo: the user and team claims
// are the key, the name is for display.
func slackIdentity(raw []byte) (accounts.Account, error) {
	var u struct {
		OK      bool   `json:"ok"`
		User    string `json:"https://slack.com/user_id"`
		Team    string `json:"https://slack.com/team_id"`
		Name    string `json:"name"`
		Picture string `json:"picture"`
	}
	if json.Unmarshal(raw, &u) != nil || !u.OK || !slackUser.MatchString(u.User) || !slackTeam.MatchString(u.Team) {
		return accounts.Account{}, fmt.Errorf("%w: Slack did not say which user signed in", ErrAccountRefused)
	}
	name := strings.TrimSpace(u.Name)
	if r := []rune(name); len(r) > 200 {
		name = string(r[:200])
	}
	return accounts.Account{Surface: accounts.Slack, ID: u.User, Team: u.Team, Login: name, Avatar: httpsURL(u.Picture)}, nil
}

// httpsURL keeps an avatar only when it is an HTTPS address.
func httpsURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || len(raw) > 2048 {
		return ""
	}
	return raw
}

// LinkedAccounts is the accounts people in a workspace linked on a client's
// surface, for its administrators. Another tenant's client is not found.
func (p *Platform) LinkedAccounts(who auth.Principal, client string) ([]accounts.Account, error) {
	c, err := p.Clients.Get(who.Tenant, client)
	if err != nil {
		return nil, err
	}
	surface := ""
	switch c.Surface {
	case clients.GitHub:
		surface = accounts.GitHub
	case clients.Slack:
		surface = accounts.Slack
	default:
		return []accounts.Account{}, nil
	}
	team := ""
	if surface == accounts.Slack {
		// A Slack client lists the people of its own team.
		if team = c.Identity.Team; team == "" {
			return []accounts.Account{}, nil
		}
	}
	return p.Accounts.List(who.Tenant, surface, team, accounts.MaxList)
}

// UnlinkAccount removes the account a surface user linked, on a client's
// surface, as the workspace's administrator does for someone who left.
// Another tenant's client, or a user nobody linked
// there, is not found.
func (p *Platform) UnlinkAccount(who auth.Principal, client, id string) error {
	if !who.Can(auth.ClientsWrite) {
		return ErrForbidden
	}
	c, err := p.Clients.Get(who.Tenant, client)
	if err != nil {
		return err
	}
	surface, team := "", ""
	switch c.Surface {
	case clients.GitHub:
		surface = accounts.GitHub
	case clients.Slack:
		surface, team = accounts.Slack, c.Identity.Team
	default:
		return accounts.ErrNotFound
	}
	// The audit names the person whose account is removed.
	held, err := p.Accounts.Get(who.Tenant, surface, team, id)
	if err != nil {
		return err
	}
	attempt, err := p.BeginAudit(who, audit.Change{Action: "account.unlink", Resource: "linked_account", ID: surface + ":" + id, Scope: "workspace", Subject: held.Subject, Before: map[string]string{"subject": held.Subject}, Route: "DELETE /api/clients/{id}/accounts/{account}", Rule: string(auth.ClientsWrite)})
	if err != nil {
		return err
	}
	removed, err := p.Accounts.Remove(who.Tenant, surface, team, id)
	if err == nil {
		if p.ConnectionAuth != nil {
			provider := GitHubAccount
			if surface == accounts.Slack {
				provider = SlackAccount
			}
			err = p.ConnectionAuth.Disconnect(who.Tenant, removed.Subject, provider)
		}
		p.log.Info("platform: an administrator unlinked an account", "tenant", who.Tenant, "by", who.Subject, "surface", surface, "account", id, "person", removed.Subject)
	}
	if completion := attempt.Finish(err); completion != nil {
		p.LogAuditCompletionFailure(completion)
	}
	return err
}

func postingID(a accounts.Account) connectionauth.PostingIdentity {
	return connectionauth.PostingIdentity{User: a.ID, Team: a.Team, Linked: a.At.UTC().Format(time.RFC3339Nano)}
}
