package platform

import (
	"context"
	"crypto/sha256"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	gh "github.com/urmzd/humagen-sdk/orchestration/connectors/github"
	chat "github.com/urmzd/humagen-sdk/orchestration/connectors/slack"
	"github.com/urmzd/humagen/pkg/audit"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/clients"
	"github.com/urmzd/humagen/pkg/integrations/slack"
	"github.com/urmzd/humagen/pkg/threads"
)

// ConsoleRelay is the destination shown at Send and the text before the
// console adds workbench activity. A client cannot select a different target.
type ConsoleRelay struct {
	Destination threads.Surface `json:"destination"`
	Text        string          `json:"text"`
	Key         string          `json:"key"`
}

func (r *ConsoleRelay) prepare(who auth.Principal, in *MessageInput) error {
	if who.Kind != auth.User || who.Subject == "" || !who.Can(auth.RunsRead) || !who.Can(auth.RunsWrite) || in.Surface != nil || in.ActAs != nil || in.Command || in.Spoken || in.Answers != nil || in.reply || in.messageKey != "" {
		return ErrForbidden
	}
	if r.Destination.Validate() != nil || strings.TrimSpace(r.Text) == "" || r.Key == "" || len(r.Key) > 128 || (r.Text != in.Text && !strings.HasPrefix(in.Text, r.Text+"\n\n[Done by hand since my last message: ")) {
		return threads.ErrInvalid
	}
	// Retrying one queued send must not start a second run or repost the text.
	in.messageKey = fmt.Sprintf("console-%x", sha256.Sum256([]byte(who.Subject+"\x00"+r.Key)))[:56]
	return nil
}

// BindSlackRelay connects the embedded app to its own existing bot resolver.
// Embedded apps have no connector seat. The platform never saves the token.
func (p *Platform) BindSlackRelay(tenant, team, client string, resolve func(context.Context) (string, error)) {
	if tenant != "" && team != "" && client == SlackAppClient(team) && resolve != nil {
		p.slackRelays.Store([3]string{tenant, team, client}, resolve)
	}
}

func (p *Platform) relaySlack(ctx context.Context, c clients.Client, sf threads.Surface, text string) error {
	var api slack.API
	if c.Managed == clients.ManagedApp {
		resolver, ok := p.slackRelays.Load([3]string{c.Tenant, c.Identity.Team, c.ID})
		if !ok || c.Slack.Machine == "" {
			return ErrForbidden
		}
		token, err := resolver.(func(context.Context) (string, error))(ctx)
		if err != nil || token == "" {
			return ErrForbidden
		}
		api = slack.NewHTTPAPI(token, guarded(p.clientHTTP(), p.guardFor(c), slack.Classifier{}))
	} else if host := p.surfaces[string(c.Surface)]; host != nil {
		if st := host.seat(c.Tenant, c.ID); st != nil && st.client.Identity.Team == c.Identity.Team {
			api = st.slackPoster
		}
	}
	if api == nil {
		return ErrForbidden
	}
	// Treat Slack control sequences such as broadcast mentions as text.
	text = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(text)
	ts, err := api.PostMessage(ctx, chat.Message{Workspace: c.Identity.Team, Channel: sf.Channel, ThreadTS: sf.TS, Text: text})
	if err != nil || ts == "" {
		return fmt.Errorf("Slack delivery unconfirmed")
	}
	return nil
}

func (p *Platform) relayGitHub(ctx context.Context, c clients.Client, sf threads.Surface, text string) error {
	host := p.surfaces[string(c.Surface)]
	if host == nil {
		return ErrForbidden
	}
	st := host.seat(c.Tenant, c.ID)
	if st == nil || st.commenter == nil || st.client.Identity.Installation != c.Identity.Installation {
		return ErrForbidden
	}
	owner, repo, _ := strings.Cut(sf.Channel, "/")
	_, number, _ := strings.Cut(sf.TS, "/")
	n, err := strconv.Atoi(number)
	if err != nil || n < 1 || strconv.Itoa(n) != number {
		return ErrForbidden
	}
	id, err := st.commenter.CreateComment(ctx, gh.Ref{Owner: owner, Repo: repo, Number: n}, text)
	if err != nil || id <= 0 {
		return fmt.Errorf("GitHub delivery unconfirmed")
	}
	return nil
}

// The console already accepted this turn. An unavailable integration must
// never turn it into a retry of the agent run.
func (p *Platform) relayConsole(ctx context.Context, who auth.Principal, id string, r ConsoleRelay, posted Posted) string {
	if posted.Repeated {
		return "unconfirmed"
	}
	if posted.Message.By != who.Subject || posted.Message.Via != threads.ViaConsole || posted.Message.ID == "" {
		return "blocked"
	}
	th, err := p.SessionRecord(ctx, who, id)
	if err != nil || th.Surface == nil || *th.Surface != r.Destination || th.Session == nil || th.ReadOnly || th.Archive != nil || th.Fork != nil || !sessionOf(th, who.Subject) || p.MayPost(who, Place{Project: th.Project, Thread: id}) != nil {
		return "blocked"
	}
	sf := *th.Surface
	c, err := p.Clients.Get(who.Tenant, sf.Client)
	if err != nil || !c.Enabled || !c.AllowsOutcomes() {
		return "blocked"
	}
	var send func(context.Context, clients.Client, threads.Surface, string) error
	switch c.Surface {
	case clients.Slack:
		if c.Slack == nil || c.Identity.Team == "" || sf.TS == "" || th.Session.Parent != surfacePlace(c.Identity.Team, sf.Channel, sf.TS) ||
			!c.AllowsAction("slack_post_message") || !slices.Contains(c.Slack.ActionChannels, sf.Channel) {
			return "blocked"
		}
		if d, bound := p.bridgeDirection(c, sf.Channel); bound {
			ch, ok := p.Projects.BoundTo(c.Tenant, c.ID, sf.Channel)
			if !d.AllowsOutcomes() || !ok || ch.Project != th.Project {
				return "blocked"
			}
		}
		send = p.relaySlack
	case clients.GitHub:
		if c.GitHub == nil || !c.AllowsAction("github_comment") || !slices.ContainsFunc(c.GitHub.ActionRepositories, func(repo string) bool { return strings.EqualFold(repo, sf.Channel) }) ||
			(!strings.HasPrefix(sf.TS, "issues/") && !strings.HasPrefix(sf.TS, "pull/")) || th.Session.Parent != "github://"+sf.Channel+"/"+sf.TS {
			return "blocked"
		}
		send = p.relayGitHub
	default:
		return "blocked"
	}
	name := strings.Join(strings.Fields(p.nameOf(who.Tenant, who.Subject)), " ")
	if name == "" || name == someone || strings.ContainsAny(name, "@<>") {
		return "blocked"
	}
	text := "Humagen on behalf of " + name + "\n\n" + r.Text
	if c.Surface == clients.Slack && utf8.RuneCountInString(text) > 40000 {
		return "blocked"
	}
	attempt, err := p.BeginAudit(who, audit.Change{Action: "session.relay", Resource: "session", ID: id, Subject: who.Subject, Route: "POST /api/v1/sessions/{id}/messages", Rule: string(auth.RunsWrite)})
	if err != nil {
		return "blocked"
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	err = send(ctx, c, sf, text)
	if completion := attempt.Finish(err); completion != nil {
		p.LogAuditCompletionFailure(completion)
	}
	if err != nil {
		return "unconfirmed"
	}
	return "sent"
}
