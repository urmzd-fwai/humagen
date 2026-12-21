package platform

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/clients"
	"github.com/urmzd/humagen/pkg/inbox"
	"github.com/urmzd/humagen/pkg/join"
	"github.com/urmzd/humagen/pkg/projects"
	"github.com/urmzd/humagen/pkg/runs"
	"github.com/urmzd/humagen/pkg/threads"
)

// A thread on a client's surface, such as a Slack thread, is one thread here.
// The client's machine posts each person's message there with the surface it
// came from, and the platform finds the thread by that surface or starts it.
// Where it is filed is the platform's to decide, never the request's: in the
// channel the Slack channel is bound to, shared; or, outside a bound channel,
// in the client's home, private for a direct message or the assistant pane
// and shared otherwise. The message is Slack's own text, which the platform
// reads in the one grammar (slackText).
//
// A Slack thread under an announcement the client posted is that
// announcement's while the Slack channel stays bound to the announcement's
// project: the thread it starts is seeded with it (announcementAt), so its
// turns start with the announcement, from whoever posted it, and then the
// reply, as its poster's own message.

// SurfaceRef is where a message was posted on a client's surface.
type SurfaceRef struct {
	PublicContext string `json:"public_context,omitempty"`
	// Files asks the platform to ingest files from this verified Slack message.
	Files bool `json:"files,omitempty"`
	// Client is the client whose surface it is.
	Client string `json:"client"`
	// Channel is the Slack channel, or for a direct message the conversation.
	Channel string `json:"channel"`
	// TS is the thread's: the ts of its first message.
	TS string `json:"ts"`
	// Message is the message's own ts, which makes posting it again change
	// nothing. Empty is TS: the message that starts the thread.
	Message string `json:"message,omitempty"`
	// AppUser is the app's own bot user id, whose mention is how a channel
	// message reaches the app and is not a tag.
	AppUser string `json:"app_user,omitempty"`
	// Audience is who is in the conversation the message was asked in, which
	// a root session's audience follows. Nil is a direct message for a D
	// channel, and otherwise private to the person asking.
	Audience *SurfaceAudience `json:"audience,omitempty"`
	// ActionToken is Slack's short-lived token for acting on the person's
	// behalf in this turn. It is accepted and never kept or passed on.
	ActionToken string `json:"action_token,omitempty"`
}

// SurfaceAudience is a Slack conversation's kind and, for a private channel
// or a group direct message, its members now.
type SurfaceAudience struct {
	// Type is public_channel, private_channel, mpim (a group direct message)
	// or im (a direct message).
	Type string `json:"type"`
	// Members are the conversation's members by Slack user id, at most 500,
	// sent for a private channel or a group direct message.
	Members []string `json:"members,omitempty"`
}

func (r SurfaceRef) surface(client string) threads.Surface {
	return threads.Surface{Client: client, Channel: r.Channel, TS: r.TS}
}

func (r SurfaceRef) message() string { return cmp.Or(r.Message, r.TS) }

// ErrSurfacePlace is a surface's message that names where to file its thread.
var ErrSurfacePlace = fmt.Errorf("%w: a surface's thread is filed where its channel is bound, never where the request says", threads.ErrInvalid)

// ErrNotListening is a message that addressed nobody, posted where the app
// is not listening: no thread is there, or the thread did not begin with a
// message addressed to the app. Nothing of it is kept.
var ErrNotListening = errors.New("platform: nobody is listening in this thread: mention the app to ask it")

// ErrAnnouncementGone reports a reply to an announcement's post on a
// client's surface that starts nothing: the announcement was withdrawn, or
// it is a draft, which never reaches a channel.
var ErrAnnouncementGone = errors.New("platform: a reply to this announcement starts nothing")

// directMessage reports a Slack conversation with one person: a direct
// message or the assistant pane, whose ids start with D.
func directMessage(channel string) bool { return strings.HasPrefix(channel, "D") }

// surfaceHost returns the client a surface's message came through, which
// must name the caller as its machine. To anyone else it is not found.
func (p *Platform) surfaceHost(who auth.Principal, ref SurfaceRef, as *ActAs) (clients.Client, error) {
	c, err := p.Clients.Get(who.Tenant, ref.Client)
	if err != nil || !machineOf(c, who) {
		return clients.Client{}, fmt.Errorf("%w: %q", clients.ErrNotFound, ref.Client)
	}
	if as == nil || as.Client != c.ID {
		return clients.Client{}, fmt.Errorf("%w: a surface's message is posted for a person of its client (act_as)", threads.ErrInvalid)
	}

	event := "app_mention"
	if directMessage(ref.Channel) {
		event = "message"
	}
	if !c.AllowsEvent(event) {
		return clients.Client{}, auth.ErrForbidden
	}
	if direction, bound := p.bridgeDirection(c, ref.Channel); bound && !direction.AllowsInbound() {
		return clients.Client{}, auth.ErrForbidden
	}
	return c, nil
}

// filing is where a thread a client starts on its surface is filed, and
// whether the Slack channel's binding filed it there.
type filing struct {
	project, channel string
	vis              threads.Visibility
	bound            bool
}

// filedAt is where a thread a client starts on its surface is filed.
func (p *Platform) filedAt(tenant string, c clients.Client, channel string) (filing, error) {
	if ch, bound := p.Projects.BoundTo(tenant, c.ID, channel); bound {
		return filing{project: ch.Project, channel: ch.Name, vis: threads.Shared, bound: true}, nil
	}
	if resource, ok := slackResource(channel); ok {
		if project, target, linked := p.linkedClientResource(c, resource); linked {
			return filing{project: project, channel: target, vis: threads.Shared, bound: true}, nil
		}
	}
	h := c.HomeOf()
	vis := threads.Shared
	if directMessage(channel) {
		vis = threads.Private
	}
	if _, err := p.Projects.Channel(tenant, h.Project, h.Channel); err != nil {
		where := h.Project
		if where == projects.Root {
			where = "the workspace"
		}
		return filing{}, fmt.Errorf("%w: %s's home, #%s in %s, is gone; give it another", projects.ErrNotFound, c.ID, h.Channel, where)
	}
	return filing{project: h.Project, channel: h.Channel, vis: vis}, nil
}

// surfaceText reads a Slack message in the one grammar, and says which of
// its mentions tagged nobody.
func (p *Platform) surfaceText(tenant string, c clients.Client, ref SurfaceRef, text string) (string, []threads.Mention) {
	if c.Surface != clients.Slack {
		return text, nil
	}
	cx := slackContext{AppUser: ref.AppUser, AppName: p.Names(tenant).Product(), Bots: p.teamBots(tenant, c), HandleOf: func(subject string) (string, bool) {
		if p.People == nil {
			return "", false
		}
		who, err := p.People.Get(tenant, subject)
		return who.Handle, err == nil && who.Handle != ""
	}}
	if c.Slack != nil {
		cx.People, cx.PersonOf = c.Slack.People, p.slackPeopleOf(c)
	}
	cx.Deferred = p.ownAppBots(tenant, c)
	out, refused := slackText(text, cx)
	var tags []threads.Mention
	for _, r := range refused {
		tags = append(tags, threads.Mention{Kind: threads.Person, Name: r.User, Refused: r.Reason})
	}
	return out, tags
}

// startFromSurface posts a person's message from a client's surface: into
// the thread that surface already is, or into a new one filed from the
// binding.
func (p *Platform) startFromSurface(ctx context.Context, who auth.Principal, in ThreadInput) (Posted, error) {
	ref := *in.Surface
	c, err := p.surfaceHost(who, ref, in.ActAs)
	if err != nil {
		return Posted{}, err
	}
	if !c.AllowsEvent("app_mention") && !c.AllowsEvent("message") {
		return Posted{}, auth.ErrForbidden
	}
	if direction, bound := p.bridgeDirection(c, ref.Channel); bound {
		if !direction.AllowsInbound() {
			return Posted{}, auth.ErrForbidden
		}
		if !direction.AllowsOutcomes() {
			in.PostOnly = true
		}
	}
	if in.Project != "" || in.Channel != "" || in.Visibility != "" || in.Default != "" {
		return Posted{}, ErrSurfacePlace
	}
	// A message that names an agent's own app is that app's to answer.
	if p.deferredToOwnApp(who.Tenant, c, in.Text) {
		in.PostOnly = true
	}
	sf := ref.surface(c.ID)
	if err := sf.Validate(); err != nil {
		return Posted{}, err
	}
	post := MessageInput{Text: in.Text, PostOnly: in.PostOnly, ActAs: in.ActAs, Surface: &ref, heard: in.Listen}
	if th, ok, err := p.Threads.BySurface(who.Tenant, sf); err != nil {
		return Posted{}, err
	} else if ok {
		if in.Listen {
			if !p.listensTo(who, th, in.ActAs) {
				return Posted{}, ErrNotListening
			}
			// Refused before anything is asked, so a reply its poster may
			// not post spends nothing. PostMessage checks it again.
			if err := p.mayKeepFor(who, in.ActAs, th, postNeed(post), false); err != nil {
				return Posted{}, err
			}
			// Heard either way; answered only when the agent says it is for it,
			// and never where only a named agent answers: that asks nobody.
			post.PostOnly = post.PostOnly || whoAnswersFor(th, c.ID, true) == threads.AnswersNamed || !p.callsFor(ctx, who.Tenant, th, c.DefaultAgent, in.Text)
		}
		return p.PostMessage(ctx, who, th.ID, post)
	}
	if in.Listen {
		return Posted{}, ErrNotListening
	}
	if resource, ok := slackResource(ref.Channel); ok {
		if err := p.observeClientResource(c, resource); err != nil {
			return Posted{}, err
		}
	}
	at, err := p.filedAt(who.Tenant, c, ref.Channel)
	if err != nil {
		return Posted{}, err
	}
	seed, err := p.announcementAt(who.Tenant, c, ref, at)
	if err != nil {
		return Posted{}, err
	}
	in.Project, in.Channel, in.Visibility = at.project, at.channel, at.vis
	got, err := p.startThread(ctx, who, in, &surfaced{client: c, ref: ref, announcement: seed})
	if errors.Is(err, threads.ErrExists) {
		// Another post started it first: this one joins it.
		if th, ok, err := p.Threads.BySurface(who.Tenant, sf); err != nil {
			return Posted{}, err
		} else if ok {
			return p.PostMessage(ctx, who, th.ID, post)
		}
	}
	return got, err
}

// callsFor asks the agents that answer a thread whether a message that
// addressed nobody calls for one of them: the question a message that names
// no agent is routed by (join.Route), asked of the thread's own agents (those
// it selected, its default, its session's and the client's named default,
// else those that answered in it),
// at most threads.MaxRouted. A thread with none of its own asks only the
// best few search finds for the message (join.Shortlist), as land does, so a
// reply no agent matches asks nobody. No agent to ask, an asker that fails,
// and a no all read the same: the message is kept and nobody answers. An
// agent never joins by accident.
func (p *Platform) callsFor(ctx context.Context, tenant string, th threads.Thread, clientDefault, message string) bool {
	names := slices.Clone(th.Agents)
	if th.Default != "" && th.Default != Open && !slices.Contains(names, th.Default) {
		names = append(names, th.Default)
	}
	if th.Session != nil && th.Answering() != "" && !slices.Contains(names, th.Answering()) {
		names = append(names, th.Answering())
	}
	if clientDefault != "" && clientDefault != Open && !slices.Contains(names, clientDefault) {
		names = append(names, clientDefault)
	}
	if len(names) == 0 {
		// A thread that chose no agent is answered by whoever answered
		// there: the agents of its own top-level runs, newest first.
		if rr, err := p.Runs.Conversation(tenant, th.ID); err == nil {
			for i := len(rr) - 1; i >= 0 && len(names) < threads.MaxRouted; i-- {
				if a := rr[i].Agent; rr[i].Parent == "" && a != "" && !slices.Contains(names, a) {
					names = append(names, a)
				}
			}
		}
	}
	keep := func(name string) bool { return len(names) == 0 || slices.Contains(names, name) }
	cs, err := p.candidates(ctx, tenant, p.Projects.Tree(tenant), th.Project, keep)
	if err != nil || len(cs) == 0 {
		return false
	}
	if len(names) == 0 {
		cs = join.Candidates(join.Search(cs, message, join.Shortlist))
	} else if len(cs) > threads.MaxRouted {
		cs = cs[:threads.MaxRouted]
	}
	if len(cs) == 0 {
		return false
	}
	return len(join.Joined(join.Route(ctx, p.asker(tenant, th.Project), cs, message))) > 0
}

// surfaced is a message's surface, as the platform has checked it, and the
// announcement a thread it starts is seeded with, if any.
type surfaced struct {
	client       clients.Client
	ref          SurfaceRef
	announcement string
}

// announcementAt is the announcement a new thread on a client's surface is
// seeded with: the one whose post there the client's machine recorded
// (RecordDelivery) as the Slack thread's own first message, since a reply to
// it is what starts the thread. It seeds only a thread the Slack channel's
// binding files in the announcement's own project, whose readers see that
// project. A thread filed anywhere else, after the Slack channel was bound
// to another project or unbound, starts as any other there, whatever became
// of the announcement. Where it would seed, one that was withdrawn, or a
// draft, starts nothing (ErrAnnouncementGone).
func (p *Platform) announcementAt(tenant string, c clients.Client, ref SurfaceRef, at filing) (string, error) {
	m, ok := p.Inbox.ByDelivery(tenant, c.ID, inbox.Delivery{Channel: ref.Channel, TS: ref.TS})
	if !ok || m.Kind != inbox.KindAnnouncement || !at.bound || m.Source.Project != at.project {
		return "", nil
	}
	if slices.ContainsFunc(m.Parts, func(pt inbox.Part) bool { return pt.Type == inbox.PartDraft }) {
		return "", fmt.Errorf("%w: it is a draft, which never reaches a channel", ErrAnnouncementGone)
	}
	if closedForAll(m) {
		return "", fmt.Errorf("%w: it was withdrawn", ErrAnnouncementGone)
	}
	return m.ID, nil
}

// closedForAll reports a message closed for everyone: an announcement
// withdrawn, or a draft published or discarded. A reader who hid a
// broadcast for themselves closed only their own copy.
func closedForAll(m inbox.Message) bool {
	return m.State == inbox.Dismissed || m.State == inbox.Resolved
}

// seedOf is the announcement a thread was started from, as it stands when
// the thread is read: who posted it, a person, an agent or humagen itself for
// a release's notes, and what it says, or only that it was withdrawn. It is
// read under the thread's own read rule, which is the announcement's
// project's, as announcementAt filed it.
func (p *Platform) seedOf(tenant string, th threads.Thread) (threads.Announcement, bool) {
	if th.Announcement == "" {
		return threads.Announcement{}, false
	}
	m, ok := p.Inbox.ByID(tenant, th.Announcement)
	if !ok || m.Kind != inbox.KindAnnouncement || m.Source.Project != th.Project {
		return threads.Announcement{}, false
	}
	a := threads.Announcement{ID: m.ID, By: m.From.Name, At: m.At}
	switch m.From.Kind {
	case "person":
		a.Kind = threads.Person
	case "agent":
		a.Kind = threads.Agent
	case "system":
		a.Kind = threads.System
	default:
		return threads.Announcement{}, false
	}
	if closedForAll(m) {
		a.Withdrawn = true
		return a, true
	}
	var texts []string
	for _, part := range m.Parts {
		if part.Type == inbox.PartText && part.Text != "" {
			texts = append(texts, part.Text)
		}
	}
	a.Subject, a.Text = m.Subject, strings.Join(texts, "\n\n")
	return a, true
}

// seedTurns is the turns a thread's room starts with: the imported
// conversation it continues, when it continues one, then the history it was
// forked with, then its announcement, when it was started from one.
func (p *Platform) seedTurns(tenant string, th threads.Thread) []threads.Turn {
	seed := append(threads.ImportSeed(th.Import), forkSeed(th)...)
	if a, ok := p.seedOf(tenant, th); ok {
		return append(seed, threads.AnnouncementTurn(a))
	}
	return seed
}

// surfaceOfPost checks a message posted with its surface into a thread: the
// thread must be that surface's.
func (p *Platform) surfaceOfPost(who auth.Principal, th threads.Thread, in MessageInput) (*surfaced, error) {
	if in.Surface == nil {
		return nil, nil
	}
	c, err := p.surfaceHost(who, *in.Surface, in.ActAs)
	if err != nil {
		return nil, err
	}
	if err := surfaceRoot(th, in.Surface.surface(c.ID)); err != nil {
		return nil, err
	}
	return &surfaced{client: c, ref: *in.Surface}, nil
}

// listenOnAnswer starts listening in an addressed thread once a run there
// has answered: it completed with words in its answer. A refused mention
// starts no run, and a run that failed, was stopped, or is still quiet or
// waiting on a person has answered nothing, so a later message that
// addresses nobody is not read until one does. A quiet run that answers
// later starts it when it ends.
//
// It listens to the person whose mention the run answered, and only an
// answer to a newer mention hands it to someone else (answered).
func (p *Platform) listenOnAnswer(run runs.Run) error {
	if run.Thread == "" || run.Status != runs.Completed || strings.TrimSpace(run.Answer) == "" {
		return nil
	}
	return p.answered(run.Tenant, run.Thread, wire.Meta(run.Tag())[runs.MetaMessage])
}

// answered records that the app answered message mid of a thread. Only a
// mention moves whom an addressed thread listens to: it listens to the
// poster of the newest mention answered there, by the mention's surface id.
// A heard reply that tags no agent asked nothing, so the listener's own
// unmentioned follow-ups neither move nor refresh it. A message from another
// session (message_session) carries an internal key, not a surface
// timestamp, so it never moves the listener.
func (p *Platform) answered(tenant, thread, mid string) error {
	m, err := p.Threads.Message(tenant, thread, mid)
	if err == nil && (m.FromSession != nil || (m.Heard && !tagsAgent(m))) {
		return nil
	}
	if err == nil {
		_, err = p.Threads.Listen(tenant, thread, m.By, m.SurfaceID, p.now())
	}
	if errors.Is(err, threads.ErrNotFound) {
		return nil
	}
	return err
}

// listensTo says whether a thread reads a message from as that addresses
// nobody: it is listening, to them. Only the person whose message the app
// answered most recently there may carry on without a mention.
func (p *Platform) listensTo(who auth.Principal, th threads.Thread, as *ActAs) bool {
	if !th.Listening || th.Listener == nil {
		return false
	}
	by, _, _, _, err := p.author(who, as)
	return err == nil && by != "" && by == th.Listener.Person
}

// tagsAgent says whether a message tags an agent, which asks as a mention of
// the app does.
func tagsAgent(m threads.Message) bool {
	return slices.ContainsFunc(m.Mentions, func(t threads.Mention) bool { return t.Kind == threads.Agent && t.Refused == "" })
}
