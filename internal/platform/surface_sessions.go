package platform

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/urmzd/humagen-sdk/orchestration/session"
	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/clients"
	"github.com/urmzd/humagen/pkg/projects"
	"github.com/urmzd/humagen/pkg/runs"
	"github.com/urmzd/humagen/pkg/state"
	"github.com/urmzd/humagen/pkg/threads"
)

// A thread on a chat surface, such as a Slack thread, has one root session:
// the place's, keyed by its address (slack://<team>/<channel>/<thread ts>)
// and owned by the entry agent, like a console chat's. The chat service
// posts each person's message with the surface it came from and the person
// it acts for; the platform finds the place's root or starts it, files it
// where the Slack channel is bound (filedAt), and answers as it answers in
// the console: the one agent a message mentions answers it there, and a
// message naming nobody is the entry agent's.

// ErrSurfaceThreadBeforeSessions reports a surface thread that started as a
// conversation before root sessions, which stays one.
var ErrSurfaceThreadBeforeSessions = fmt.Errorf("%w: this thread started before sessions; post to it as a conversation, or start a new thread", threads.ErrExists)

// surfaceRootLabel labels a surface thread's root session when the place's
// unlabelled root was started by someone naming the place, not by a surface.
const surfaceRootLabel = "surface"

// surfacePlace is the address of a surface thread's root session.
func surfacePlace(team, channel, ts string) string {
	return "slack://" + team + "/" + channel + "/" + ts
}

// StartSurfaceSession posts a person's message from a chat surface to that
// place's root session, starting the root when it is the thread's first
// message. started reports whether it did. Only the client's own machine may
// post, for a person of the client (act_as), and the request may not say
// where to file the session or who owns it.
func (p *Platform) StartSurfaceSession(ctx context.Context, who auth.Principal, in SessionInput) (out SessionView, started bool, err error) {
	if len(in.Uploads) > 0 {
		return SessionView{}, false, fmt.Errorf("%w: surface files cannot be mixed with inline uploads", threads.ErrInvalid)
	}
	if in.Surface == nil {
		return SessionView{}, false, fmt.Errorf("%w: a surface session needs its surface", threads.ErrInvalid)
	}
	ref := *in.Surface
	if in.Project != "" || in.Parent != "" || in.Agent != "" || in.Label != "" || in.Fresh || in.SourceAlert != "" {
		return SessionView{}, false, ErrSurfacePlace
	}
	if kind := strings.TrimSpace(in.SurfaceKind); kind != "" && kind != "slack" {
		return SessionView{}, false, fmt.Errorf("%w: surface kind %q is not one this server takes", threads.ErrInvalid, kind)
	}
	if err := threads.CheckText(in.Text); err != nil {
		return SessionView{}, false, err
	}
	c, err := p.surfaceHost(who, ref, in.ActAs)
	if err != nil {
		return SessionView{}, false, err
	}
	sf := ref.surface(c.ID)
	if err := sf.Validate(); err != nil {
		return SessionView{}, false, err
	}
	var personal projects.Project
	if p.cfg.RequirePrimaryPerson {
		if ref.PublicContext != "" || !directMessage(ref.Channel) {
			return p.publicSlackReply(ctx, who, c, in)
		}
		in.ActAs, personal, err = p.primarySlackDM(who, c, ref, in.ActAs)
		if err != nil {
			return SessionView{}, false, err
		}
	}
	post := MessageInput{Text: in.Text, ActAs: in.ActAs, Surface: &ref, PostOnly: in.PostOnly, ForceAsk: in.ForceAsk, heard: in.Listen}
	person, err := p.poster(who, in.ActAs)
	if err != nil {
		return SessionView{}, false, err
	}
	vis, people, aud, err := p.surfaceAudience(who, c, ref, person)
	if err != nil {
		return SessionView{}, false, err
	}
	if th, ok, err := p.Threads.BySurface(who.Tenant, sf); err != nil {
		return SessionView{}, false, err
	} else if ok {
		if personal.Name != "" && !privateSlackDMThread(th, personal.Name, person.Subject) {
			return SessionView{}, false, fmt.Errorf("%w: start a new direct message to file it in your personal project", ErrForbidden)
		}
		if th.Session == nil {
			return SessionView{}, false, ErrSurfaceThreadBeforeSessions
		}
		// Found by sf, so this holds; checked here in the same order as below.
		if err := surfaceRoot(th, sf); err != nil {
			return SessionView{}, false, err
		}
		// A conversation adopted as a session (threads.Adopted) stays as it
		// was filed: the place's members now are not made its people, and
		// no audience is kept for it, so its answers draw on what they drew
		// on as a conversation's.
		adopted := threads.Adopted(th)
		if in.Listen {
			// Refused before the root's people follow the conversation, so a
			// message that is not taken keeps nothing.
			if !p.listensTo(who, th, in.ActAs) {
				return SessionView{}, false, ErrNotListening
			}
		}
		// Who may post is checked before the root's people or audience
		// change, so a message that is not taken keeps nothing, and before
		// a listened reply is asked about, so a refused one spends nothing.
		if err := p.mayKeepFor(who, in.ActAs, th, postNeed(post), !adopted && vis == threads.Private && p.reportsMember(c, ref.Audience, person)); err != nil {
			return SessionView{}, false, err
		}
		if in.Listen {
			// Heard either way; answered only when the agent says it is for it,
			// and never where only a named agent answers: that asks nobody.
			post.PostOnly = post.PostOnly || whoAnswersFor(th, c.ID, true) == threads.AnswersNamed || !p.callsFor(ctx, who.Tenant, th, c.DefaultAgent, in.Text)
		}
		if !adopted && vis == threads.Private && ref.Audience != nil && len(ref.Audience.Members) > 0 {
			if err := p.keepAudience(who.Tenant, th, people); err != nil {
				return SessionView{}, false, err
			}
		}
		if !adopted {
			if err := p.audiences.Put(who.Tenant, th.ID, aud); err != nil {
				return SessionView{}, false, err
			}
		}
		out, err := p.surfacePost(ctx, who, th, post)
		return out, false, err
	}
	if in.Listen {
		return SessionView{}, false, ErrNotListening
	}
	at := filing{project: personal.Name, channel: projects.General, vis: threads.Private}
	if personal.Name == "" {
		at, err = p.filedAt(who.Tenant, c, ref.Channel)
		if err != nil {
			return SessionView{}, false, err
		}
	}
	owner := p.entryFor(ctx, who.Tenant, at.project, p.Seer(person).Agent)
	if owner == "" {
		// Without built-in agents the client's default owns the root, as it
		// answers the client's untagged messages.
		if owner = c.DefaultAgent; owner == "" || owner == Open {
			return SessionView{}, false, fmt.Errorf("%w: nobody answers this chat here: the server has no entry agent and %s names no default agent", ErrNoDefault, c.ID)
		}
	}
	// A channel thread whose first message was addressed to the app is
	// listened to once the app has answered there (listenOnAnswer); a direct
	// message needs no listening.
	addressed := !in.PostOnly && !directMessage(ref.Channel) && ref.message() == ref.TS
	startText, _ := p.surfaceText(who.Tenant, c, ref, in.Text)
	var th threads.Thread
	// The place's root is the surface's when a surface started it. A root
	// someone started there by naming the place stays theirs, as it is: the
	// surface's root is then opened beside it, under its own label.
	for _, label := range []string{"", surfaceRootLabel} {
		rec, err := p.Sessions.Open(ctx, who.Tenant, session.Open{Parent: surfacePlace(c.Identity.Team, ref.Channel, ref.TS), Agent: owner, Label: label, Channel: wire.Channel(who.Tenant)})
		if err != nil {
			return SessionView{}, false, err
		}
		th = threads.Thread{ID: rec.ID, Addressed: addressed, Project: at.project, Channel: at.channel, Visibility: vis, Participants: people, Title: runs.SessionTitle(startText), TitleSource: threads.TitlePlaceholder, Default: owner, Agents: []string{owner}, CreatedBy: humanSubject(person), Surface: &sf, Session: &threads.SessionIdentity{Agent: owner, Parent: rec.Key.Parent, Label: rec.Key.Label}}
		_, err = p.Threads.Create(who.Tenant, th, p.now())
		started = err == nil
		if err != nil && !errors.Is(err, threads.ErrExists) {
			return SessionView{}, false, err
		}
		if th, err = p.Threads.Get(who.Tenant, rec.ID); err != nil {
			return SessionView{}, false, err
		}
		if started || th.Surface != nil || th.Session == nil {
			break
		}
	}
	// The place's key can open a conversation's own id: another app of the
	// team adopted it (threads.Adopted), or an adoption has yet to finish and
	// it is still a conversation, which is not posted to as a session. An
	// adopted one keeps no audience, as above.
	if th.Session == nil {
		return SessionView{}, false, ErrSurfaceThreadBeforeSessions
	}
	if th.Surface == nil {
		return SessionView{}, false, fmt.Errorf("%w: this place's session was not started on a surface", threads.ErrExists)
	}
	// The place's key is the team's, so another client of the same team may
	// have started its root: that root is posted to only through its own
	// client, and nothing of the message is kept on it.
	if err := surfaceRoot(th, sf); err != nil {
		return SessionView{}, false, err
	}
	if personal.Name != "" && !privateSlackDMThread(th, personal.Name, person.Subject) {
		return SessionView{}, false, ErrForbidden
	}
	if !started {
		// Another message started the root first: who may post is checked
		// before its audience is kept, as above.
		if err := p.mayKeepFor(who, in.ActAs, th, postNeed(post), !threads.Adopted(th) && vis == threads.Private && p.reportsMember(c, ref.Audience, person)); err != nil {
			return SessionView{}, false, err
		}
	}
	if !threads.Adopted(th) {
		if err := p.audiences.Put(who.Tenant, th.ID, aud); err != nil {
			return SessionView{}, false, err
		}
	}
	// Only a newly linked owner's private DM gets the same starting choice
	// as the console. Retries and follow-ups preserve a manual switch.
	if started && personal.Name != "" && in.ActAs != nil && in.ActAs.slackDM != nil && !post.PostOnly {
		pref, err := p.Prefs.Get(who.Tenant, person.Subject)
		if err != nil {
			return SessionView{}, false, err
		}
		if !pref.Personal.ManualApprovals {
			th, err = p.SetApprovalMode(person, th.ID, threads.ApprovalAuto)
			if err != nil {
				return SessionView{}, false, err
			}
		}
	}
	out, err = p.surfacePost(ctx, who, th, post)
	if err == nil && started {
		p.nameSessionAtStart(ctx, who.Tenant, th, startText)
	}
	return out, started, err
}

// errNotThatSurfaces is a surface's message for a thread another surface
// started.
var errNotThatSurfaces = fmt.Errorf("%w: this thread is not that surface's", threads.ErrInvalid)

// surfaceRoot checks that th, an existing root a surface's message is for,
// is that surface's (sf), as surfaceOfPost asks before posting, so its
// people and audience are changed only by its own surface.
func surfaceRoot(th threads.Thread, sf threads.Surface) error {
	if th.Surface == nil || *th.Surface != sf {
		return errNotThatSurfaces
	}
	return nil
}

// SessionPosted is what one posted message did: the message, the run it
// started, the people it told, the
// mentions it refused, and why it started what it did or nothing. Repeated
// is a message already posted, which starts nothing again.
type SessionPosted struct {
	OriginDelivery string               `json:"origin_delivery,omitempty"`
	PublicReply    string               `json:"public_reply,omitempty"`
	Message        SessionPostedMessage `json:"message"`
	Runs           []runs.Run           `json:"runs"`
	Notified       []string             `json:"notified"`
	Refused        []threads.Mention    `json:"refused"`
	Rule           threads.Rule         `json:"rule"`
	Reason         string               `json:"reason,omitempty"`
	Repeated       bool                 `json:"repeated,omitempty"`
}

// SessionPostedMessage is a posted message's id and its text as read.
type SessionPostedMessage struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

func sessionPosted(p Posted) SessionPosted {
	return SessionPosted{Message: SessionPostedMessage{ID: p.Message.ID, Text: p.Message.Text}, Runs: nonNil(p.Runs), Notified: nonNil(p.Notified), Refused: nonNil(p.Refused), Rule: p.Rule, Reason: p.Reason, Repeated: p.Repeated}
}

func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

// surfacePost posts a message to its root session th, where it gets one
// answer: its owner's, the one other agent's it mentions, or for several
// mentions the entry agent's, with what each of them said (carryOut).
func (p *Platform) surfacePost(ctx context.Context, who auth.Principal, th threads.Thread, in MessageInput) (SessionView, error) {
	text, reader, err := p.sessionReading(who, in)
	if err != nil {
		return SessionView{}, err
	}
	if _, _, err = p.sessionAgent(ctx, reader, th.Project, th.Answering(), text); err != nil {
		return SessionView{}, err
	}
	p.retitleAfterGreeting(ctx, who.Tenant, th, text, false)
	posted, err := p.PostMessage(withSlackDM(ctx, in.ActAs), who, th.ID, in)
	if err != nil {
		return SessionView{}, err
	}
	sp := sessionPosted(posted)
	if in.ActAs != nil && in.ActAs.slackDM != nil {
		return SessionView{
			SessionSummary: p.sessionSummary(reader, th),
			Thread:         p.ShowThread(who.Tenant, p.Seer(reader).Thread(th)),
			Messages:       []SessionMessage{}, Children: []SessionSummary{}, Links: []session.Link{},
			People: []threads.Participant{}, Posted: &sp,
		}, nil
	}
	view, err := p.ReadSession(ctx, who, th.ID, "", "", false)
	view.Posted = &sp
	return view, err
}

// postSurfaceChild posts a message a surface asked a child session for by
// option: into the root, starting nothing there, then into the named agent's
// child session, where it answers.
func (p *Platform) postSurfaceChild(ctx context.Context, who auth.Principal, root threads.Thread, in MessageInput, text, agent string, option SessionMessageOptions) (Posted, error) {
	only := in
	only.PostOnly = true
	inRoot, err := p.PostMessage(ctx, who, root.ID, only)
	if err != nil || inRoot.Repeated {
		return inRoot, err
	}
	posted, _, err := p.postSurfaceChildOf(ctx, who, root, in, text, agent, option)
	if err != nil {
		return Posted{}, err
	}
	inRoot.Notified = append(inRoot.Notified, posted.Notified...)
	inRoot.Rule, inRoot.Reason, inRoot.Runs = posted.Rule, posted.Reason, posted.Runs
	return inRoot, nil
}

// postSurfaceChildOf posts text into agent's child session under root
// (continued, or fresh or labelled as asked), as the person it is posted
// for, where the agent answers it, and returns the child's id.
func (p *Platform) postSurfaceChildOf(ctx context.Context, who auth.Principal, root threads.Thread, in MessageInput, text, agent string, option SessionMessageOptions) (Posted, string, error) {
	// A review session's label is reserved for ReviewAlert.
	if strings.HasPrefix(strings.TrimSpace(option.Label), reviewPrefix) {
		return Posted{}, "", fmt.Errorf("%w: a review session is opened with Review on its alert", threads.ErrInvalid)
	}
	rec, err := p.Sessions.Open(ctx, who.Tenant, session.Open{Parent: root.ID, Agent: agent, Label: option.Label, Fresh: option.Fresh, Channel: wire.Channel(who.Tenant)})
	if err != nil {
		return Posted{}, "", err
	}
	child := threads.Thread{ID: rec.ID, Project: root.Project, Channel: root.Channel, Visibility: root.Visibility, CreatedBy: root.CreatedBy, Participants: slices.Clone(root.Participants), Default: agent, Agents: []string{agent}, Title: runs.SessionTitle(text), TitleSource: threads.TitlePlaceholder, Session: &threads.SessionIdentity{Agent: agent, Parent: root.ID, Label: rec.Key.Label, SourceAlert: root.Session.SourceAlert}}
	if _, err := p.Threads.Create(who.Tenant, child, p.now()); err != nil && !errors.Is(err, threads.ErrExists) {
		return Posted{}, "", err
	}
	posted, err := p.PostMessage(ctx, who, rec.ID, MessageInput{Text: text, ActAs: in.ActAs, ForceAsk: in.ForceAsk})
	return posted, rec.ID, err
}

// Slack conversation kinds (SurfaceAudience.Type).
const (
	ChannelPublic  = "public_channel"
	ChannelPrivate = "private_channel"
	ChannelGroupDM = "mpim"
	ChannelDM      = "im"
)

// maxSurfaceMembers bounds the members one message may name.
const maxSurfaceMembers = 500

// SessionAudience is who a surface session was asked in front of, as the
// place said with its latest message: Kind public, private, group or
// direct; Members the people the client maps those members to; Unmapped the
// members it maps to nobody. Knowledge is gated on it at answer time.
type SessionAudience struct {
	Kind     string    `json:"kind"`
	Members  []string  `json:"members,omitempty"`
	Unmapped int       `json:"unmapped,omitempty"`
	At       time.Time `json:"at"`
}

// audienceStore keeps the latest audience of each surface root session.
func audienceStore(st state.Store) *state.Table[SessionAudience] {
	if st == nil {
		st = state.NewMemory()
	}
	return state.NewTable[SessionAudience](st, "session-audiences")
}

// SessionAudience is the latest audience of session's root, the place it
// belongs to. It is false for a session no surface reported one for.
func (p *Platform) SessionAudience(tenant, session string) (SessionAudience, bool) {
	id := session
	for range 64 {
		th, err := p.Threads.Get(tenant, id)
		if err != nil || th.Session == nil {
			return SessionAudience{}, false
		}
		if !threads.SessionParent(th.Session.Parent) {
			break
		}
		id = th.Session.Parent
	}
	it, err := p.audiences.Lookup(tenant, id)
	if err != nil {
		return SessionAudience{}, false
	}
	return it.Value, true
}

// surfaceAudience is who a surface thread's root session is for, by the
// place it was asked in: a public channel's is
// shared where it is filed; a private channel's or a group direct message's
// is private to the conversation's members now, those the client maps to a
// person; a direct message's is private to its person. The entry agent and
// the children it hands work to inherit it, and a child is never read by
// anyone who cannot read its root (SeesSession). aud is what is kept for the
// knowledge gate.
func (p *Platform) surfaceAudience(_ auth.Principal, c clients.Client, ref SurfaceRef, person auth.Principal) (threads.Visibility, []threads.Participant, SessionAudience, error) {
	return p.audienceOf(c, ref, person)
}

// audienceOf is surfaceAudience for a conversation on client c, mapping its
// members to people through the client.
func (p *Platform) audienceOf(c clients.Client, ref SurfaceRef, person auth.Principal) (vis threads.Visibility, people []threads.Participant, aud SessionAudience, err error) {
	kind, members := "", []string(nil)
	if ref.Audience != nil {
		kind, members = ref.Audience.Type, ref.Audience.Members
	}
	if kind == "" {
		// Nothing reported: a direct message by its id, and anything else
		// private to the person asking. A channel id does not say whether
		// the channel is public, so it is never assumed to be.
		kind = ChannelPrivate
		if directMessage(ref.Channel) {
			kind = ChannelDM
		}
	}
	if len(members) > maxSurfaceMembers {
		return "", nil, SessionAudience{}, fmt.Errorf("%w: an audience names at most %d members", threads.ErrInvalid, maxSurfaceMembers)
	}
	at := p.now()
	self := humanSubject(person)
	owner := threads.Participant{Kind: threads.Person, Name: self, Owner: true, At: at}
	aud = SessionAudience{At: at}
	switch kind {
	case ChannelPublic:
		aud.Kind = "public"
		return threads.Shared, nil, aud, nil
	case ChannelDM:
		aud.Kind, aud.Members = "direct", []string{self}
		return threads.Private, []threads.Participant{owner}, aud, nil
	case ChannelPrivate, ChannelGroupDM:
		aud.Kind = "private"
		if kind == ChannelGroupDM {
			aud.Kind = "group"
		}
		people = []threads.Participant{owner}
		aud.Members = []string{self}
		machine := ""
		if c.Slack != nil {
			machine = c.Slack.Machine
		}
		for _, u := range members {
			s, ok := p.actsFor(c, machine, u)
			if !ok || s == "" {
				aud.Unmapped++ // reads nothing here, and the knowledge gate fails closed on it
				continue
			}
			if !slices.Contains(aud.Members, s) {
				aud.Members = append(aud.Members, s)
				if len(people) < threads.MaxParticipants {
					people = append(people, threads.Participant{Kind: threads.Person, Name: s, AddedBy: self, At: at})
				}
			}
		}
		return threads.Private, people, aud, nil
	}
	return "", nil, SessionAudience{}, fmt.Errorf("%w: audience.type is public_channel, private_channel, mpim or im", threads.ErrInvalid)
}

// keepAudience makes a private root's people the conversation's members
// now: members who joined are added, people who left are removed. Its
// agents, and the person who started it, stay.
func (p *Platform) keepAudience(tenant string, th threads.Thread, people []threads.Participant) error {
	want := map[string]bool{}
	for _, pt := range people {
		want[pt.Name] = true
	}
	var add []threads.Participant
	for _, pt := range people {
		if !slices.ContainsFunc(th.Participants, func(have threads.Participant) bool { return have.Kind == threads.Person && have.Name == pt.Name }) {
			add = append(add, pt)
		}
	}
	var remove []string
	for _, have := range th.Participants {
		if have.Kind == threads.Person && !have.Owner && !want[have.Name] {
			remove = append(remove, have.Name)
		}
	}
	if len(add) == 0 && len(remove) == 0 {
		return nil
	}
	_, err := p.Threads.Participants(tenant, th.ID, th.Version, add, remove, func(threads.Participant) bool { return true }, "surface", p.now())
	return err
}

// reportsMember says whether a private channel's or a group direct
// message's members, as the client reports them, include person. The person
// a message is posted for is not one by posting it.
func (p *Platform) reportsMember(c clients.Client, a *SurfaceAudience, person auth.Principal) bool {
	if a == nil || (a.Type != ChannelPrivate && a.Type != ChannelGroupDM) || c.Slack == nil {
		return false
	}
	self := humanSubject(person)
	return slices.ContainsFunc(a.Members, func(u string) bool {
		s, ok := p.actsFor(c, c.Slack.Machine, u)
		return ok && s != "" && s == self
	})
}

// sessionReading is the text of a session message as mentions are read
// from it, and whom they are read as: a surface's message in that surface's
// grammar, as the person it is posted for; any other as posted, as who.
func (p *Platform) sessionReading(who auth.Principal, in MessageInput) (string, auth.Principal, error) {
	reader := who
	if in.ActAs != nil {
		person, err := p.poster(who, in.ActAs)
		if err != nil {
			return "", auth.Principal{}, err
		}
		reader = person
	}
	if in.Surface == nil {
		return in.Text, reader, nil
	}
	c, err := p.surfaceHost(who, *in.Surface, in.ActAs)
	if err != nil {
		return "", auth.Principal{}, err
	}
	text, _ := p.surfaceText(who.Tenant, c, *in.Surface, in.Text)
	return text, reader, nil
}
