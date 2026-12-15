package platform

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/urmzd/humagen-sdk/orchestration/event"
	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/accounts"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/clients"
)

// Whom a GitHub or Slack user acts for.
//
// Primary sign-in leaves general surface impersonation disabled. The embedded
// Slack app has a dedicated linked-account path for personal direct messages.
// In legacy mode a surface user acts for the person who linked them, in that workspace
// (Accounts): a GitHub user by their numeric user id, which a rename does
// not change, and a Slack user by their user id in a team. A client's people
// map (github.people, slack.people) is read only for a user nobody linked,
// so a deployment that still sets one keeps working until people link.
//
// A link is read again every time it is used, and acts for nobody unless,
// at that moment:
//
//   - the person who linked it is still recorded in the workspace's
//     directory (people.Store), and
//   - on Slack, one of the workspace's enabled Slack clients still serves
//     the link's team.
//
// A link that fails a check is still a link: the map is not read in its
// place, so a person removed from the workspace, or a team no client serves
// now, acts for nobody, whatever an administrator's map says.
//
// When a link and a map name different people, the link wins: it is the
// person's own claim, proved by signing in to the surface, and the map is
// an administrator's assertion about someone else. The disagreement is
// logged, so the map can be corrected or retired.
//
// A surface user nobody linked and no map names acts for nobody, as an
// unmapped one always has (default deny).

// activeSubject resolves a mapped person at the time of the action.
func (p *Platform) activeSubject(tenant, subject string) string {
	if p.cfg.RequirePrimaryPerson && (subject == "" || p.People == nil || p.People.RequireActive(context.Background(), tenant, subject) != nil) {
		return ""
	}
	return subject
}

// linkedPerson is the person a surface user is linked to in a workspace,
// read now: who, and whether a link exists at all. A link that exists and
// fails a check, or one that cannot be read, is linked with nobody (""):
// the caller does not fall back to a map. team is the Slack team, empty on
// GitHub.
func (p *Platform) linkedPerson(tenant, surface, team, id string) (string, bool) {
	id = strings.TrimSpace(id)
	if tenant == "" || id == "" || (surface == accounts.Slack && team == "") {
		return "", false
	}
	held, err := p.Accounts.Get(tenant, surface, team, id)
	if errors.Is(err, accounts.ErrNotFound) {
		return "", false
	}
	if err != nil {
		p.log.Error("platform: a linked account could not be read, so its user acts for nobody", "tenant", tenant, "surface", surface, "error", err)
		return "", true
	}
	if surface == accounts.Slack && !p.servesSlackTeam(tenant, team) {
		p.log.Info("platform: a Slack link's team has no enabled Slack client, so its user acts for nobody", "tenant", tenant, "team", team)
		return "", true
	}
	if p.People == nil {
		return "", true
	}
	if _, err := p.People.Get(tenant, held.Subject); err != nil {
		p.log.Info("platform: the person a linked account names is not in the workspace, so its user acts for nobody", "tenant", tenant, "surface", surface)
		return "", true
	}
	return p.activeSubject(tenant, held.Subject), true
}

// githubLinked reports whether a GitHub user id is linked to anyone in a
// workspace, whether or not the link passes its checks now. It is what
// decides whether an asker is told how to link.
func (p *Platform) githubLinked(tenant string, id int64) bool {
	if id <= 0 {
		return false
	}
	_, err := p.Accounts.Get(tenant, accounts.GitHub, "", strconv.FormatInt(id, 10))
	return !errors.Is(err, accounts.ErrNotFound)
}

// githubLinkFound is the person who linked a GitHub user id in a
// workspace, checked now, and whether a link exists at all. A link never
// widens trust past the person's own role: a person the workspace's policy
// does not let start runs (runs:write, by subject, since a GitHub event
// carries no sign-in) is found with nobody. It reads no map.
func (p *Platform) githubLinkFound(tenant string, id int64) (string, bool) {
	if p.cfg.RequirePrimaryPerson || id <= 0 {
		return "", false
	}
	who, found := p.linkedPerson(tenant, accounts.GitHub, "", strconv.FormatInt(id, 10))
	if who != "" && !p.byPolicy(tenant, who).Can(auth.RunsWrite) {
		p.log.Info("platform: a GitHub link's person may not start runs, so its user acts for nobody", "tenant", tenant)
		return "", true
	}
	return who, found
}

// primaryGitHubAsker checks access without lending the person's credentials
// or review authority to the installation.
func (p *Platform) primaryGitHubAsker(tenant string, id int64) bool {
	if id <= 0 {
		return false
	}
	a, err := p.Accounts.Get(tenant, accounts.GitHub, "", strconv.FormatInt(id, 10))
	return err == nil && p.byPolicy(tenant, a.Subject).Can(auth.RunsWrite)
}

// githubAsker checks repository permissions and the workspace's access policy.
func (p *Platform) githubAsker(c clients.Client, kind string, body []byte) (string, bool, string) {
	if p.cfg.RequirePrimaryPerson && c.GitHub != nil {
		opts := *c.GitHub
		opts.People = nil
		c.GitHub = &opts
		login, allowed, why := c.GitHubAskerResolved(kind, body, nil)
		if allowed && login != "" && !p.primaryGitHubAsker(c.Tenant, clients.GitHubAskerID(kind, body)) {
			return login, false, "GitHub asker lacks active Humagen access"
		}
		return login, allowed, why
	}
	return c.GitHubAskerResolved(kind, body, func(_ string, id int64) (string, bool) {
		return p.githubLinkFound(c.Tenant, id)
	})
}

// githubPerson is the person a GitHub user acts for through client c: the
// person who linked their user id, else the person the client's people map
// names their login, else nobody.
func (p *Platform) githubPerson(c clients.Client, login string, id int64) string {
	if p.cfg.RequirePrimaryPerson {
		return ""
	}
	mapped := ""
	if c.GitHub != nil && login != "" {
		mapped = c.GitHub.People[login]
	}
	if id <= 0 {
		return p.activeSubject(c.Tenant, mapped)
	}
	linked, found := p.githubLinkFound(c.Tenant, id)
	if !found {
		return p.activeSubject(c.Tenant, mapped)
	}
	if mapped != "" && mapped != linked {
		p.log.Warn("platform: a GitHub user's linked account and the client's people map name different people; the link wins",
			"tenant", c.Tenant, "client", c.ID, "github_user_id", id)
	}
	return linked
}

// githubAskerID is the GitHub user id of whoever a tag a GitHub connector
// raised acts as: the event's sender, when the sender is the actor. 0 when
// the tag does not say, as for a run another surface asked.
func githubAskerID(tag event.Envelope) int64 {
	login := strings.TrimSpace(wire.ActorOf(tag).ID)
	if login == "" || !strings.EqualFold(wire.Meta(tag)[metaGitHubSender], login) {
		return 0
	}
	id, err := strconv.ParseInt(wire.Meta(tag)[wire.MetaGitHubSenderID], 10, 64)
	if err != nil || id <= 0 {
		return 0
	}
	return id
}

// slackLinked is the person a Slack user in a team is linked to, checked
// now, and whether a link exists, with a disagreeing map logged. mapped is
// what the team's maps say, "" for nothing.
func (p *Platform) slackLinked(tenant, team, user, mapped string) (string, bool) {
	linked, found := p.linkedPerson(tenant, accounts.Slack, team, user)
	if found && mapped != "" && mapped != linked {
		p.log.Warn("platform: a Slack user's linked account and a client's people map name different people; the link wins",
			"tenant", tenant, "team", team, "user", user)
	}
	return linked, found
}

// actsFor is the person a Slack app built on the API acts for when it asks
// for a Slack user (act_as): the person who linked the user in the client's
// team, else the person the client's map names, as ActsFor reads it. It
// reports false unless the client is an enabled Slack client and machine is
// the credential it names.
func (p *Platform) actsFor(c clients.Client, machine, user string) (string, bool) {
	if p.cfg.RequirePrimaryPerson || c.Surface != clients.Slack || !c.Enabled || c.Slack == nil || c.Slack.Machine == "" || machine != c.Slack.Machine {
		return "", false
	}
	mapped, _ := c.ActsFor(machine, user)
	if linked, found := p.slackLinked(c.Tenant, c.Identity.Team, user, mapped); found {
		return linked, linked != ""
	}
	mapped = p.activeSubject(c.Tenant, mapped)
	return mapped, mapped != ""
}

// slackPeopleOf is how a Slack user is read in a client's text and
// mentions: the person actsFor names, by the client's own machine.
func (p *Platform) slackPeopleOf(c clients.Client) func(user string) (string, bool) {
	return func(user string) (string, bool) {
		if c.Slack == nil {
			return "", false
		}
		return p.actsFor(c, c.Slack.Machine, user)
	}
}

// maxLinkedPages bounds how many pages of a team's links one read walks:
// MaxList each, so 10,000 Slack users.
const maxLinkedPages = 50

// linkedSlackUsers is every Slack user linked in a client's team, by user
// id, a page at a time up to maxLinkedPages: the people a Slack app may be
// asked for beside those its map names. Each is read again through actsFor.
func (p *Platform) linkedSlackUsers(c clients.Client) []string {
	if c.Identity.Team == "" {
		return nil
	}
	var out []string
	after := ""
	for range maxLinkedPages {
		page, next, err := p.Accounts.Page(c.Tenant, accounts.Slack, c.Identity.Team, accounts.MaxList, after)
		if err != nil {
			p.log.Warn("platform: linked Slack accounts could not be listed", "tenant", c.Tenant, "client", c.ID, "error", err)
			return out
		}
		for _, a := range page {
			out = append(out, a.ID)
		}
		if next == "" || len(page) < accounts.MaxList {
			return out
		}
		after = next
	}
	p.log.Warn("platform: a Slack team has more linked accounts than one read walks; the rest are left out", "tenant", c.Tenant, "client", c.ID, "pages", maxLinkedPages)
	return out
}

// LinkedAccount is the account one surface user linked on a client's
// surface (a Slack client's own team), for a caller that resolves one user
// at a time, such as the Slack app. Another tenant's client, or a user
// nobody linked there, is not found. It reads the link and no check: who
// the user acts for is decided again on every call that acts.
func (p *Platform) LinkedAccount(who auth.Principal, client, id string) (accounts.Account, error) {
	c, err := p.Clients.Get(who.Tenant, client)
	if err != nil {
		return accounts.Account{}, err
	}
	switch c.Surface {
	case clients.GitHub:
		return p.Accounts.Get(who.Tenant, accounts.GitHub, "", id)
	case clients.Slack:
		if c.Identity.Team == "" {
			return accounts.Account{}, accounts.ErrNotFound
		}
		return p.Accounts.Get(who.Tenant, accounts.Slack, c.Identity.Team, id)
	}
	return accounts.Account{}, accounts.ErrNotFound
}

// someoneLinked reports whether anyone in a workspace linked an account on
// a surface (and Slack team).
func (p *Platform) someoneLinked(tenant, surface, team string) bool {
	all, err := p.Accounts.List(tenant, surface, team, 1)
	return err == nil && len(all) > 0
}
