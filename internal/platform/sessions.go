package platform

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/urmzd/humagen-sdk/orchestration/event"
	"github.com/urmzd/humagen-sdk/orchestration/session"
	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/inbox"
	"github.com/urmzd/humagen/pkg/projects"
	"github.com/urmzd/humagen/pkg/runs"
	"github.com/urmzd/humagen/pkg/state"
	"github.com/urmzd/humagen/pkg/threads"
)

// SessionInput selects one agent's continuing conversation. Parent is a session
// ID; external places are accepted only by trusted connector ingress.
type SessionInput struct {
	ApprovalMode string   `json:"approval_mode,omitempty"`
	Uploads      []Upload `json:"uploads,omitempty"`
	Text         string   `json:"text"`
	Agent        string   `json:"agent,omitempty"`
	Parent       string   `json:"parent,omitempty"`
	Label        string   `json:"label,omitempty"`
	Fresh        bool     `json:"fresh,omitempty"`
	Project      string   `json:"project,omitempty"`
	SourceAlert  string   `json:"source_alert,omitempty"`
	// Image and Repos are the image the session's tools run in and the
	// repositories it works on, chosen from SessionOptions.
	Image string   `json:"image,omitempty"`
	Repos []string `json:"repos,omitempty"`
	// Workdir is a directory on the server's host for the session's agents
	// to work in, as an absolute path: only a local server takes one
	// (workdir.go). A child session left without one works in its
	// parent's.
	Workdir string `json:"workdir,omitempty"`
	// Surface and ActAs are a chat surface's thread and the person a
	// message from it is posted for: only that client's machine sends them,
	// and the place's root session is found or started (surface_sessions.go).
	Surface     *SurfaceRef `json:"surface,omitempty"`
	ActAs       *ActAs      `json:"act_as,omitempty"`
	SurfaceKind string      `json:"surface_kind,omitempty"`
	// PostOnly posts a surface's message without starting anything, as a
	// channel the app follows quietly, or catching a thread up, does.
	PostOnly bool `json:"post_only,omitempty"`
	// Listen, with Surface, posts a message that addressed nobody: a reply
	// in a thread that does not mention the app. It starts no session. In
	// one that is listening (threads.Thread.Listening) the agent is asked
	// whether the message calls for it; anywhere else it is ErrNotListening.
	Listen bool `json:"listen,omitempty"`
	// Command starts the session with a command run in its sandbox, typed
	// as "!" and the command, in place of a message to its agent: the
	// session's first message is the command and how it came out, and no
	// run starts (postCommand).
	Command bool `json:"command,omitempty"`
	// ForceAsk tightens approvals for the first message only.
	ForceAsk bool `json:"force_ask,omitempty"`
	// spoken marks the first message as said in voice mode, for a
	// conversation the messages API starts (sendToNewConsoleRoot).
	spoken bool
	// review is set only by ReviewAlert: a review session's label is
	// reserved, so no request starts one with words of its own.
	review bool
}

// SessionMessageOptions choose a mentioned agent's continuing or fresh child.
type SessionMessageOptions struct {
	Relay *ConsoleRelay `json:"relay,omitempty"`
	Agent string        `json:"agent,omitempty"`
	Fresh bool          `json:"fresh,omitempty"`
	Label string        `json:"label,omitempty"`
}
type SessionPostInput struct {
	MessageInput
	SessionMessageOptions
}
type SessionAuthor struct {
	Kind    string `json:"kind"`
	Name    string `json:"name"`
	Version string `json:"version,omitempty"`
	// Display is the name people see when it differs from Name: the
	// workspace's for its entry agent.
	Display string `json:"display,omitempty"`
}
type SessionPart struct {
	Type    string `json:"type"`
	Text    string `json:"text,omitempty"`
	Session string `json:"session,omitempty"`
	Agent   string `json:"agent,omitempty"`
	Status  string `json:"status,omitempty"`
}
type SessionFeedback struct {
	FindingID string `json:"finding_id,omitempty"`
	Rating    string `json:"rating"`
	Reason    string `json:"reason,omitempty"`
	Comment   string `json:"comment,omitempty"`
}
type SessionMessage struct {
	ID              string            `json:"id"`
	Session         string            `json:"session"`
	Author          SessionAuthor     `json:"author"`
	Status          string            `json:"status"`
	Parts           []SessionPart     `json:"parts"`
	At              time.Time         `json:"at"`
	Message         *threads.Message  `json:"message,omitempty"`
	Run             *runs.Run         `json:"run,omitempty"`
	Ask             *Ask              `json:"ask,omitempty"`
	Feedback        *SessionFeedback  `json:"feedback,omitempty"`
	FindingFeedback []SessionFeedback `json:"finding_feedback,omitempty"`
}
type SessionSummary struct {
	Conversation ThreadSummary `json:"conversation"`
	ID           string        `json:"id"`
	Agent        string        `json:"agent"`
	Parent       string        `json:"parent"`
	Label        string        `json:"label,omitempty"`
	Project      string        `json:"project"`
	Title        string        `json:"title"`
	Status       string        `json:"status"`
	UpdatedAt    time.Time     `json:"updated_at"`
	// Workdir is the directory on the server's host the session's agents
	// work in, when it was started with one (workdir.go).
	Workdir string `json:"workdir,omitempty"`
	// rank is how far the reader's open alerts raise the session in a
	// listing (prioritizeSessions): 0 for a session with none.
	rank int
}
type SessionView struct {
	Delivery string `json:"delivery,omitempty"`
	SessionSummary
	Usage *event.RunUsage `json:"usage,omitempty"`
	// Voice is what voice mode has used in the session, when it was used.
	Voice    *VoiceUsage           `json:"voice,omitempty"`
	Thread   threads.Thread        `json:"thread"`
	Messages []SessionMessage      `json:"messages"`
	Children []SessionSummary      `json:"children"`
	Links    []session.Link        `json:"links"`
	People   []threads.Participant `json:"people"`
	Next     string                `json:"next,omitempty"`
	Cursor   string                `json:"cursor"`
	More     bool                  `json:"more,omitempty"`
	Summary  string                `json:"summary,omitempty"`
	// WhoAnswers is who answers the session's messages that tag no agent.
	// It is absent where nobody chooses it, as in a GitHub session.
	WhoAnswers *WhoAnswers `json:"who_answers,omitempty"`
	// Coordinator is the agent that answers the session's messages that tag
	// no agent, and where that is set (coordinator.go): what Details shows
	// under Who coordinates. Absent when nobody does.
	Coordinator *Coordinator `json:"coordinator,omitempty"`
	// Posted is what the message just posted did, on a surface's post only.
	Posted *SessionPosted `json:"posted,omitempty"`
}

// SeesSession checks the session and every parent: sharing a child never leaks
// context from a parent whose access has since been revoked.
func (p *Platform) SeesSession(who auth.Principal, id string) bool {
	// One decision reads the session's record once: deciding asks about it
	// several times (its place, its channel, its ancestors, its forks).
	return p.Seer(who).Snapshot().Session(id)
}
func (p *Platform) SessionRecord(ctx context.Context, who auth.Principal, id string) (threads.Thread, error) {
	if !p.SeesSession(who, id) {
		return threads.Thread{}, threads.ErrNotFound
	}
	return p.Threads.Get(who.Tenant, id)
}
func (p *Platform) sessionAgent(ctx context.Context, who auth.Principal, project, explicit, text string) (string, string, error) {
	mentions, err := threads.Parse(text, tagLookup{ctx: ctx, p: p, tenant: who.Tenant, sees: p.Seer(who).Agent, tree: p.Projects.Tree(who.Tenant), project: project, person: who.Subject, console: true})
	if err != nil {
		return "", "", err
	}
	for _, m := range mentions {
		if m.Refused != "" {
			return "", "", fmt.Errorf("%w: No agent or person named @%s", threads.ErrInvalid, m.Name)
		}
	}
	if explicit == "" {
		// The one agent a message mentions answers it. Several are each
		// asked for the entry agent, which answers with what they said
		// (carryOut); without it, the first mentioned answers.
		if agents := mentionedAgents(mentions, ""); len(agents) == 1 {
			explicit = agents[0]
		} else if len(agents) > 1 {
			if explicit = p.entryFor(ctx, who.Tenant, project, p.Seer(who).Agent); explicit == "" {
				explicit = agents[0]
			}
		}
	}
	picked := ""
	if explicit == "" {
		d, why, err := p.DefaultForAs(who, "", project, "")
		if err != nil {
			return "", "", err
		}
		if why != "" {
			return "", "", fmt.Errorf("%w: %s", threads.ErrInvalid, why)
		}
		explicit = d.Agent
	}
	if explicit == "" || explicit == Open {
		// Nobody named and no agent set to answer: the message lands (land),
		// on the entry agent, which owns the session and calls whoever fits,
		// so a message in the console always reaches someone.
		landed, err := p.land(ctx, who.Tenant, project, text, p.Seer(who).Agent)
		if errors.Is(err, ErrNoDefault) {
			return "", "", fmt.Errorf("%w: no agent is available here to answer; mention one with @", threads.ErrInvalid)
		}
		if err != nil {
			return "", "", err
		}
		explicit, picked = landed[0].Agent, landed[0].Picked
	}
	if err := p.checkDefault(ctx, who.Tenant, project, explicit, p.Seer(who).Agent); err != nil {
		return "", "", err
	}
	return explicit, picked, nil
}
func (p *Platform) StartSession(ctx context.Context, who auth.Principal, in SessionInput) (SessionView, error) {
	if in.ApprovalMode != "" && (!slices.Contains(threads.ApprovalModes, in.ApprovalMode) || who.Kind != auth.User || in.Parent != "" || in.ActAs != nil || in.Surface != nil) {
		return SessionView{}, fmt.Errorf("%w: approval mode requires a new user session", threads.ErrInvalid)
	}
	if err := p.checkSessionChoice(ctx, who, in); err != nil {
		return SessionView{}, err
	}
	if err := checkUploads(in.Uploads); err != nil {
		return SessionView{}, err
	}
	in.Text = uploadText(in.Text, in.Uploads)
	ctx = context.WithValue(ctx, sessionReaderKey{}, who)
	if strings.HasPrefix(strings.TrimSpace(in.Label), reviewPrefix) && !in.review {
		return SessionView{}, fmt.Errorf("%w: a review session is opened with Review on its alert", threads.ErrInvalid)
	}
	if in.Command {
		// Refused before the session is made, so a command that cannot
		// run leaves no empty session behind.
		if in.ForceAsk {
			return SessionView{}, fmt.Errorf("%w: this approval setting applies only to a new agent request", threads.ErrInvalid)
		}
		if in.Surface != nil || in.ActAs != nil || in.PostOnly || in.Listen || in.Parent != "" || in.SourceAlert != "" {
			return SessionView{}, fmt.Errorf("%w: a command starts only a new session of your own, from the console", threads.ErrInvalid)
		}
		if _, err := p.checkCommandInput(MessageInput{Text: in.Text, Uploads: in.Uploads}); err != nil {
			return SessionView{}, err
		}
		if !who.Can(auth.RunsWrite) {
			return SessionView{}, auth.ErrForbidden
		}
	}
	// The workdir the request names, with its links resolved: a session
	// continued under the same label must already work there.
	asked := ""
	if in.Workdir != "" {
		if in.Surface != nil || in.ActAs != nil {
			return SessionView{}, fmt.Errorf("%w: a workdir is taken only for a session started on this machine", threads.ErrInvalid)
		}
		dir, err := p.checkWorkdir(in.Workdir)
		if err != nil {
			return SessionView{}, err
		}
		in.Workdir, asked = dir, dir
	}
	if in.Surface != nil {
		v, _, err := p.StartSurfaceSession(ctx, who, in)
		return v, err
	}
	if err := threads.CheckText(in.Text); err != nil {
		return SessionView{}, err
	}
	if _, _, _, _, err := p.author(who, nil); err != nil {
		return SessionView{}, err
	}
	if in.SourceAlert != "" {
		source, err := p.sourceAlertSession(ctx, who, in.SourceAlert)
		if err != nil {
			return SessionView{}, err
		}
		if in.Project != "" && projects.NameOf(in.Project) != source.Project {
			return SessionView{}, fmt.Errorf("%w: a fix session stays in its source alert's project", threads.ErrInvalid)
		}
		if in.Parent == "" {
			in.Parent = source.ID
		} else if !p.sessionDescendantOf(who.Tenant, in.Parent, source.ID) {
			return SessionView{}, fmt.Errorf("%w: a fix session stays in its source alert's session tree", threads.ErrInvalid)
		}
		if in.Label == "" {
			in.Label = "fix-" + in.SourceAlert
		}
	}
	project := in.Project
	var parent threads.Thread
	if in.Parent != "" {
		var err error
		parent, err = p.SessionRecord(ctx, who, in.Parent)
		if err != nil {
			return SessionView{}, err
		}
		if err = p.MayPost(who, Place{Project: parent.Project, Thread: parent.ID}); err != nil {
			return SessionView{}, err
		}
		if threads.Side(parent) {
			return SessionView{}, fmt.Errorf("%w: a side thread opens no sessions of its own", threads.ErrInvalid)
		}
		if project != "" && projects.NameOf(project) != parent.Project {
			return SessionView{}, fmt.Errorf("%w: a child stays in its parent's project", threads.ErrInvalid)
		}
		project = parent.Project
		if in.SourceAlert == "" {
			in.SourceAlert = parent.Session.SourceAlert
		}
		if in.Workdir == "" {
			in.Workdir, err = p.sessionWorkdir(who.Tenant, parent.ID)
			if err != nil {
				return SessionView{}, err
			}
		}
	}
	if project == "" && in.Parent == "" {
		pr, err := p.PersonalProject(who)
		if err != nil {
			return SessionView{}, err
		}
		project = pr.Name
	}
	project, ch, err := p.placeFor(who, project, "")
	if err != nil {
		return SessionView{}, err
	}
	agent, picked, err := p.sessionAgent(ctx, who, project, in.Agent, in.Text)
	if err != nil {
		return SessionView{}, err
	}
	ctx = withPicked(ctx, picked)
	par := in.Parent
	if par == "" {
		if strings.TrimSpace(in.Label) != "" {
			sum := sha256.Sum256([]byte(who.Subject + "\x00" + project))
			par = threads.ConsolePlace + hex.EncodeToString(sum[:16])
		} else {
			var b [16]byte
			if _, err := rand.Read(b[:]); err != nil {
				return SessionView{}, err
			}
			par = threads.ConsolePlace + hex.EncodeToString(b[:])
		}
	}
	rec, err := p.Sessions.Open(ctx, who.Tenant, session.Open{Parent: par, Agent: agent, Label: in.Label, Fresh: in.Fresh, Channel: wire.Channel(who.Tenant)})
	if err != nil {
		return SessionView{}, err
	}
	th := threads.Thread{ID: rec.ID, Project: project, Channel: ch.Name, Title: startTitle(in), TitleSource: threads.TitlePlaceholder, Visibility: threads.Private, Default: agent, Agents: []string{agent}, CreatedBy: who.Subject, Session: &threads.SessionIdentity{Agent: agent, Parent: rec.Key.Parent, Label: rec.Key.Label, SourceAlert: in.SourceAlert, Image: in.Image, Repos: slices.Clone(in.Repos), Workdir: in.Workdir}}
	if parent.ID != "" {
		th.Participants = slices.Clone(parent.Participants)
		th.Visibility = parent.Visibility
	}
	_, err = p.Threads.Create(who.Tenant, th, p.now())
	if err != nil && !errors.Is(err, threads.ErrExists) {
		return SessionView{}, err
	}
	created := err == nil
	existing, err := p.Threads.Get(who.Tenant, rec.ID)
	if err != nil {
		return SessionView{}, err
	}
	if existing.Session != nil && asked != "" && existing.Session.Workdir != asked {
		return SessionView{}, fmt.Errorf("%w: this session already works in another directory", threads.ErrInvalid)
	}
	if existing.Session == nil || existing.Session.SourceAlert != in.SourceAlert {
		return SessionView{}, fmt.Errorf("%w: this session belongs to another source alert", threads.ErrInvalid)
	}
	// Persist delegation before the first run can request approval. Never
	// change an existing session when a label resolves to a prior one.
	if created && in.ApprovalMode == threads.ApprovalAuto {
		existing, err = p.SetApprovalMode(who, rec.ID, in.ApprovalMode)
		if err != nil {
			return SessionView{}, err
		}
	}
	if _, err := p.PostMessage(ctx, who, rec.ID, MessageInput{Text: in.Text, Spoken: in.spoken, Uploads: in.Uploads, Command: in.Command, ForceAsk: in.ForceAsk}); err != nil {
		return SessionView{}, err
	}
	// A command is never sent to a model to name the session by.
	if created && !in.Command {
		p.nameSessionAtStart(ctx, who.Tenant, existing, in.Text)
	}
	return p.ReadSession(ctx, who, rec.ID, "", "", false)
}

// retitleAfterGreeting gives a session that began with only a greeting the
// placeholder title of its first message that asks for something, and has it
// named from that message. It renames only a title the system derived from
// that greeting, never one a person set or a generated one.
func (p *Platform) retitleAfterGreeting(ctx context.Context, tenant string, th threads.Thread, text string, command bool) {
	if command || runs.Greeting(text) {
		return
	}
	head, err := p.Threads.Summary(tenant, th.ID)
	// A session started with a command waits for a message, as one started
	// with a greeting does.
	byCommand := th.TitleSource == threads.TitlePlaceholder && th.Title == runs.CommandTitle
	if err != nil || head.Messages == 0 || !runs.Greeting(head.First) && !byCommand {
		return
	}
	next := runs.SessionTitle(text)
	if next == "" {
		return
	}
	// A failed rename leaves the greeting title, which is still true.
	kept, changed, err := p.Threads.Retitle(tenant, th.ID, p.now(), func(cur threads.Thread) (string, string, bool) {
		derived := cur.TitleSource == threads.TitlePlaceholder || cur.TitleSource == "" && cur.Title == runs.SessionTitle(head.First)
		return next, threads.TitlePlaceholder, derived && (runs.Greeting(cur.Title) || cur.Title == runs.CommandTitle)
	})
	if err != nil || !changed {
		return
	}
	p.nameIfNameable(ctx, tenant, kept, text, namingGreeting)
}
func firstWords(text string, n int) string {
	text = strings.Join(strings.Fields(text), " ")
	r := []rune(text)
	if len(r) > n {
		return string(r[:n])
	}
	return text
}
func (p *Platform) PostSession(ctx context.Context, who auth.Principal, id string, in MessageInput, options ...SessionMessageOptions) (SessionView, error) {
	var option SessionMessageOptions
	if len(options) > 0 {
		option = options[0]
	}
	if option.Relay != nil {
		if err := option.Relay.prepare(who, &in); err != nil {
			return SessionView{}, err
		}
	}
	if r := option.Relay; r != nil && r.Retry != "" {
		view, err := p.ReadSession(ctx, who, id, "", "", true)
		if err != nil {
			return SessionView{}, err
		}
		m, err := p.Threads.Message(who.Tenant, id, r.Retry)
		if err != nil || m.By != who.Subject || m.SurfaceID != in.messageKey || m.Via != threads.ViaConsole {
			return SessionView{}, ErrForbidden
		}
		receipt, err := p.relayReceipts.Lookup(who.Tenant, relayKey(who, id, m.ID))
		if err != nil {
			return SessionView{}, ErrForbidden
		}
		copyRelay := *r
		copyRelay.Retry = ""
		if receipt.Value.Digest != relayDigest(copyRelay) {
			return SessionView{}, ErrForbidden
		}
		view.Delivery = p.queueRelay(who, id, *r, Posted{Message: m})
		return view, nil
	}
	posted, err := p.postSession(ctx, who, id, in, option)
	if err != nil {
		return SessionView{}, err
	}
	view, err := p.ReadSession(ctx, who, id, "", "", false)
	// What a message posted here did, as a surface's post is told: the rule
	// that decided it and why nothing, or whom, it started. A message that
	// opened a child session says it in the child.
	if posted.Message.ID != "" {
		sp := sessionPosted(posted)
		if option.Relay != nil {
			sp.OriginDelivery = p.queueRelay(who, id, *option.Relay, posted)
		}
		view.Posted = &sp
	}
	return view, err
}

// postSession posts a message in a session as PostSession does, and says what
// it did. A message that opens a child session says nothing: what it
// started is in the child.
func (p *Platform) postSession(ctx context.Context, who auth.Principal, id string, in MessageInput, option SessionMessageOptions) (Posted, error) {
	ctx = context.WithValue(ctx, sessionReaderKey{}, who)
	if (in.PostOnly || in.Answers != nil || in.Command) && (option.Agent != "" || option.Fresh || option.Label != "") {
		return Posted{}, fmt.Errorf("%w: child routing is only for a new agent request", threads.ErrInvalid)
	}
	th, err := p.SessionRecord(ctx, who, id)
	if err != nil {
		return Posted{}, err
	}
	// A chat surface's message is read in its own grammar, as the person it
	// is posted for, so its markup is never taken for a mention here.
	text, reader, err := p.sessionReading(who, in)
	if err != nil {
		return Posted{}, err
	}
	if _, _, err = p.sessionAgent(ctx, reader, th.Project, th.Answering(), text); err != nil {
		return Posted{}, err
	}
	p.retitleAfterGreeting(ctx, who.Tenant, th, text, in.Command)
	// A message that mentions another agent is answered in this session, by
	// that agent or, for several, by the entry agent with what each said
	// (carryOut). Only a request that asks for a child session by option
	// (an agent with fresh or a label) opens one, for the agent it names.
	if !in.PostOnly && in.Answers == nil && (option.Fresh || option.Label != "" || (option.Agent != "" && option.Agent != th.Answering())) {
		mentions, parseErr := threads.Parse(text, tagLookup{ctx: ctx, p: p, tenant: who.Tenant, sees: p.Seer(reader).Agent, tree: p.Projects.Tree(who.Tenant), project: th.Project, person: reader.Subject, console: true})
		if parseErr != nil {
			return Posted{}, parseErr
		}
		target := ""
		for _, mention := range mentions {
			if mention.Kind != threads.Agent || (option.Agent != "" && mention.Name != option.Agent) {
				continue
			}
			target = mention.Name
			break
		}
		if target == "" {
			return Posted{}, fmt.Errorf("%w: child routing must name an @agent in the message", threads.ErrInvalid)
		}
		if in.Surface != nil || in.ActAs != nil {
			if _, err := p.postSurfaceChild(ctx, who, th, in, text, target, option); err != nil {
				return Posted{}, err
			}
			return Posted{}, nil
		}
		posted := in
		posted.PostOnly = true
		if _, err := p.PostMessage(ctx, who, id, posted); err != nil {
			return Posted{}, err
		}
		if _, err := p.StartSession(ctx, who, SessionInput{Text: in.Text, Uploads: in.Uploads, Agent: target, Parent: id, Fresh: option.Fresh, Label: option.Label, ForceAsk: in.ForceAsk}); err != nil {
			return Posted{}, err
		}
		return Posted{}, nil
	}
	return p.PostMessage(ctx, who, id, in)
}
func sessionStatus(rr []runs.Run) string {
	status := "done"
	var latest time.Time
	for _, r := range rr {
		if !r.Status.Terminal() {
			if r.Status == runs.Parked {
				return "waiting"
			}
			return "working"
		}
		if r.UpdatedAt.After(latest) {
			latest = r.UpdatedAt
			switch r.Status {
			case runs.Failed:
				status = "failed"
			case runs.Stopped:
				status = "stopped"
			default:
				status = "done"
			}
		}
	}
	return status
}

// waitingOn is what the latest run parked on a person waits for: the tool
// an approval asks about, or the first line of a question, and its kind.
// Only a question a person answers counts, as askOf and questionParts decide
// it: a parent waiting on its delegation to a child agent waits on nobody. A
// run's questions are read as Waits orders them. Whom it waits on is not
// read from the run: see openQuestions.
func waitingOn(rr []runs.Run) (what, kind string) {
	var at time.Time
	var q *event.Question
	for i := range rr {
		r := &rr[i]
		if r.Status != runs.Parked || (q != nil && r.UpdatedAt.Before(at)) {
			continue
		}
		for _, w := range r.Waits() {
			if _, _, ok := questionParts(partKind(w)); ok && w.ID != "" {
				q, at = &w, r.UpdatedAt
				break
			}
		}
	}
	if q == nil {
		return "", ""
	}
	return attentionOf(questionPartOf(*q))
}

// questionPartOf is the parts of a question that say what it is about.
func questionPartOf(q event.Question) inbox.QuestionPart {
	part := inbox.QuestionPart{ID: q.ID, Kind: partKind(q), Prompt: q.Prompt}
	if q.Tool != nil {
		part.Tool = &inbox.QuestionTool{Name: q.Tool.Name}
	}
	return part
}

// attentionOf is what a question waits for, in a few words, and its kind:
// the tool an approval asks about, else the first line of what it asks.
func attentionOf(q inbox.QuestionPart) (what, kind string) {
	part, _, _ := questionParts(q.Kind)
	if part == inbox.PartApproval {
		if q.Tool != nil && q.Tool.Name != "" {
			return firstWords(q.Tool.Name, MaxAttention), WaitingApproval
		}
		return firstWords(firstLineOf(q.Prompt), MaxAttention), WaitingApproval
	}
	return firstWords(firstLineOf(q.Prompt), MaxAttention), WaitingQuestion
}

// openQuestions is the open questions the runs of some sessions wait on
// that the reader may answer, newest first, by the session each is about.
// A question is the reader's as answering decides it from what it was raised
// with and what they hold: mayAnswer, the rule checkAnswer holds every
// answer to and the inbox offers a question's actions by, so a listing never
// says a run waits on someone answering would refuse. A budget hold is
// billing:write's, though it is addressed to everyone.
//
// It reports the run, not the reader's notifications: a reader who hid,
// snoozed or deleted their copy of the message is still whom the run waits
// on, so no reader's marks are read. Questions for readable specialist
// threads also count on their parent session.
//
// The cost is one statement, whatever the inbox holds and however many
// sessions are asked about (inbox.Store.Asking: the tenant's newest
// inbox.MaxAsking live messages, in one list, with no lookup for any; the
// inbox keeps no index by session, so one session costs the same). known is
// false when the tenant holds more live messages than that: a session with
// no question here may still wait on the reader, and its row must say it
// waits without saying on whom (ThreadSummary.WaitingUnknown). A reader who
// may not write runs is asked nothing and nothing is read.
func (p *Platform) openQuestions(who auth.Principal, sessions []string, specialists map[string]string) (asks map[string][]inbox.QuestionPart, known bool) {
	if !who.Can(auth.RunsWrite) || len(sessions) == 0 {
		return nil, true
	}
	msgs, complete, err := p.Inbox.Asking(who.Tenant, sessions)
	if err != nil {
		p.log.Warn("platform: the questions waiting on a reader could not be read; sessions are listed without saying whom they wait on", "tenant", who.Tenant, "error", err)
		return nil, false
	}
	reader := readerOf(who)
	seer := p.Seer(who).Snapshot()
	asks = map[string][]inbox.QuestionPart{}
	for _, m := range msgs {
		for _, part := range m.Parts {
			if part.Question == nil || part.State != inbox.PartOpen {
				continue
			}
			if _, err := p.mayAnswer(who, reader, m, *part.Question); err == nil {
				asks[m.Source.Thread] = append(asks[m.Source.Thread], *part.Question)
				if parent := specialists[m.Source.Thread]; parent != "" && seer.Agent(m.Source.Agent) && seer.Session(m.Source.Thread) {
					asks[parent] = append(asks[parent], *part.Question)
				}
			}
		}
	}
	return asks, complete
}

// latestFailure is why the latest turn failed, or "" when it did not: a turn
// still going or answered since leaves an earlier failure behind. Its error
// is read as shownRun shows it in th, so a run moved out of a private project
// does not name it.
func latestFailure(rr []runs.Run, th threads.Thread) string {
	var latest *runs.Run
	for i := range rr {
		r := &rr[i]
		if latest == nil || r.UpdatedAt.After(latest.UpdatedAt) {
			latest = r
		}
	}
	if latest == nil || latest.Status != runs.Failed {
		return ""
	}
	shown := shownRun(*latest, th, nil)
	return cmp.Or(firstWords(firstLineOf(cmp.Or(shown.Error, shown.Reason)), MaxAttention), "No reason was recorded.")
}

// firstLineOf is the first line of text that holds anything, trimmed.
func firstLineOf(text string) string {
	for line := range strings.Lines(text) {
		if t := strings.TrimSpace(line); t != "" {
			return t
		}
	}
	return ""
}

// sessionRow is a session placed in a listing before it is summarized: its
// record, what the run index keeps of it, when it last changed and how far
// the reader's open alerts raise it.
type sessionRow struct {
	head threads.Summary
	kept runs.ThreadSummary
	at   time.Time
	rank int
}

// SessionQuery selects the sessions a listing holds. Project "" is any
// project and "~" the workspace itself. Roots leaves out a session another
// session opened, and Mine keeps what the reader started or takes part in.
type SessionQuery struct {
	Parent, Agent, Project, Status string
	Roots, Mine                    bool
	// IncludeShared widens a personal root listing, never the reader's access.
	IncludeShared bool
}

// selects reports whether a session's record is one the query keeps for the
// reader subject, before what the reader may read and what status its turns
// give it are decided. An archived session leaves every listing.
func (q SessionQuery) selects(th threads.Thread, subject string) bool {
	if th.Session == nil || th.Archive != nil || (q.Parent != "" && th.Session.Parent != q.Parent) || (q.Agent != "" && th.Session.Agent != q.Agent) || (q.Project != "" && th.Project != projects.NameOf(q.Project)) {
		return false
	}
	if q.Roots && threads.SessionParent(th.Session.Parent) {
		return false
	}
	if !q.Mine || sessionOf(th, subject) {
		return true
	}
	if !q.IncludeShared || !q.Roots || subject == "" {
		return false
	}
	if th.Visibility == threads.Shared {
		return true
	}
	return ownerlessAutomation(th)
}

func ownerlessAutomation(th threads.Thread) bool {
	return th.Session != nil && th.Session.Automated && th.CreatedBy == "" && !slices.ContainsFunc(th.Participants, func(p threads.Participant) bool { return p.Kind == threads.Person })
}

// sessionSummary is one session at a glance, read on its own.
func (p *Platform) sessionSummary(who auth.Principal, th threads.Thread) SessionSummary {
	row := sessionRow{head: threads.Summary{Thread: th}, at: th.UpdatedAt}
	if head, err := p.Threads.Summary(who.Tenant, th.ID); err == nil {
		row.head.Messages, row.head.First = head.Messages, head.First
	}
	if kept, err := p.Runs.ConversationSummary(who.Tenant, th.ID); err == nil && kept.ID != "" {
		row.kept = kept
		if kept.UpdatedAt.After(row.at) {
			row.at = kept.UpdatedAt
		}
	}
	out, err := p.summarizeSessions(who, []sessionRow{row}, false)
	if err != nil {
		p.log.Warn("platform: a session's runs could not be read; it is shown without them", "session", th.ID, "error", err)
		return p.shownSessions(who.Tenant, []SessionSummary{p.summarizeSession(who, row, nil, threads.Message{}, false, nil)})[0]
	}
	return out[0]
}

// shownSessions is the last step of every path that returns session
// summaries: the people in each are named as the directory names them
// (ShowSummaries), in one reading of the directory for all of them.
func (p *Platform) shownSessions(tenant string, out []SessionSummary) []SessionSummary {
	conversations := make([]ThreadSummary, len(out))
	for i := range out {
		conversations[i] = out[i].Conversation
	}
	for i, shown := range p.ShowSummaries(tenant, conversations) {
		out[i].Conversation = shown
	}
	return out
}

// summarizeSessions is each row at a glance, in the rows' order. The turns
// and the latest message of every row are read together, so a page costs a
// few statements and not several a session. placed is for a listing: each
// summary then shows the time its row was ordered by, which a cursor names,
// whatever a turn that changed since says.
func (p *Platform) summarizeSessions(who auth.Principal, rows []sessionRow, placed bool) ([]SessionSummary, error) {
	ids := make([]string, len(rows))
	heads := make([]threads.Summary, len(rows))
	for i, row := range rows {
		ids[i], heads[i] = row.head.ID, row.head
	}
	turns, err := p.Runs.Conversations(who.Tenant, ids)
	if err != nil {
		return nil, err
	}
	last, err := p.Threads.LastMessages(who.Tenant, heads)
	if err != nil {
		return nil, err
	}
	// Whom the rows that wait on a person wait on is read once for all of
	// them (openQuestions), and not at all when none waits.
	var waiting []string
	specialists := map[string]string{}
	admissions, _ := p.Sessions.(session.AdmissionStore)
	for _, row := range rows {
		if row.kept.Waiting > 0 || slices.ContainsFunc(turns[row.head.ID], func(r runs.Run) bool { return r.Status == runs.Parked }) {
			waiting = append(waiting, row.head.ID)
		}
		th := row.head.Thread
		if admissions == nil || !who.Can(auth.RunsWrite) || th.Session == nil || th.Session.Agent != p.cfg.EntryAgent || threads.SessionParent(th.Session.Parent) {
			continue
		}
		claims, err := admissions.Reservations(context.Background(), who.Tenant, th.ID)
		if err != nil {
			continue
		}
		for _, claim := range claims {
			if isSpecialistReservation(claim.Call) {
				waiting = append(waiting, claim.Child)
				specialists[claim.Child] = th.ID
			}
		}
	}
	asks, known := p.openQuestions(who, waiting, specialists)
	out := make([]SessionSummary, len(rows))
	for i, row := range rows {
		message, said := last[row.head.ID]
		out[i] = p.summarizeSession(who, row, turns[row.head.ID], message, said, asks[row.head.ID])
		if c := &out[i].Conversation; !known && !c.WaitingOnYou && (c.Waiting > 0 || c.WaitingFor != "") {
			// Not found among what was read of the inbox, which is not all
			// of it: it waits, and on whom is not known.
			c.WaitingUnknown = true
		}
		if placed {
			out[i].UpdatedAt, out[i].Conversation.UpdatedAt = row.at, row.at
		}
	}
	return p.shownSessions(who.Tenant, out), nil
}

// summarizeSession is one row at a glance, from its turns and its latest
// message, said when it has one. The people in it are not yet named as the
// directory names them: shownSessions does that, and nothing is returned
// without it.
func (p *Platform) summarizeSession(who auth.Principal, row sessionRow, rr []runs.Run, message threads.Message, said bool, asks []inbox.QuestionPart) SessionSummary {
	th := row.head.Thread
	at := row.at
	for _, r := range rr {
		if r.UpdatedAt.After(at) {
			at = r.UpdatedAt
		}
	}
	summary := row.kept
	if summary.ID == "" {
		summary = runs.ThreadSummary{ID: th.ID, Origin: runs.OriginAPI, Agents: []string{}, People: []string{}, CreatedAt: th.CreatedAt, UpdatedAt: th.UpdatedAt}
	}
	summary.Project, summary.Channel, summary.Title, summary.Named = th.Project, th.Channel, th.Title, th.Title != ""
	summary.CreatedAt = th.CreatedAt
	summary.UpdatedAt = at
	for _, person := range th.Participants {
		if person.Kind == threads.Person && !slices.Contains(summary.People, person.Name) {
			summary.People = append(summary.People, person.Name)
		}
	}
	conversation := ThreadSummary{ThreadSummary: summary, TitleSource: th.TitleSource, Visibility: th.Visibility}
	conversation.Messages = row.head.Messages
	conversation.Source = threadSource(th)
	conversation.Joined = joinedSession(th, who.Subject)
	conversation.WaitingFor, conversation.WaitingKind = waitingOn(rr)
	if len(asks) > 0 {
		// What waits on the reader is said over what else waits.
		conversation.WaitingFor, conversation.WaitingKind = attentionOf(asks[0])
		conversation.WaitingOnYou = true
	}
	conversation.Failure = latestFailure(rr, th)
	if said {
		lastAgent := time.Time{}
		for _, run := range rr {
			if run.Status == runs.Completed && run.Answer != "" && run.UpdatedAt.After(lastAgent) {
				lastAgent = run.UpdatedAt
			}
		}
		if !message.At.Before(lastAgent) {
			conversation.Last = firstWords(message.Text, runs.MaxLast)
			conversation.LastBy = message.By
			conversation.LastAgent = false
		}
	}
	return SessionSummary{Conversation: conversation, ID: th.ID, Agent: th.Answering(), Parent: th.Session.Parent, Label: th.Session.Label, Project: th.Project, Title: th.Title, Status: sessionStatus(rr), UpdatedAt: at, Workdir: th.Session.Workdir, rank: row.rank}
}

// sessionRows is the sessions a query selects, ordered as a listing shows
// them: the reader's open alerts first, by how urgent, then the latest
// changed. Whether the reader may read each is not yet decided: the snapshot
// returned decides it (seenSession), and holds back the record of a read it
// grants by exception until the caller discloses the rows it returns
// (disclosedSessions), so a reader who reads by exception is recorded for
// the sessions a response shows them and for no session that was only
// examined (Seer.Holding states the rule). A query that keeps the reader's
// own sessions, or one session's children, reads only the records the
// membership index names for them (threads.Store.Members); any other reads
// every record (up to workspace.limits.sessions), which SessionsPage does
// not, paging by activity instead (sessionsByActivity). What the run index keeps of them is
// read in one statement for every state.MaxList. A row's turns are not read
// here, so its place is by when its record or any run in it last changed.
func (p *Platform) sessionRows(who auth.Principal, q SessionQuery) ([]sessionRow, *Seer, error) {
	if q.Parent != "" && !p.seesParent(who, q.Parent) {
		return nil, nil, threads.ErrNotFound
	}
	heads, err := p.sessionHeads(who, q)
	if err != nil {
		return nil, nil, err
	}
	seer := p.Seer(who).Snapshot().Holding()
	ranks, err := p.sessionRanks(seer)
	if err != nil {
		return nil, nil, err
	}
	rows, err := p.rowsOf(who.Tenant, heads, ranks, seer)
	if err != nil {
		return nil, nil, err
	}
	sortSessionRows(rows)
	return rows, seer, nil
}

// membered reports whether a query's sessions are named by the membership
// index: the reader's own, or one parent's.
func (q SessionQuery) membered(subject string) bool {
	return q.Parent != "" || q.Mine && !q.IncludeShared && subject != ""
}

// sessionHeads is the records of the sessions a query selects, in no order:
// those the membership index names, when it names them, else every record.
func (p *Platform) sessionHeads(who auth.Principal, q SessionQuery) ([]threads.Summary, error) {
	selects := func(th threads.Thread) bool { return q.selects(th, who.Subject) }
	if !q.membered(who.Subject) {
		heads, _, err := p.Threads.Summaries(who.Tenant, selects)
		return heads, err
	}
	member := threads.PersonMember(who.Subject)
	if q.Parent != "" {
		member = threads.ParentMember(q.Parent)
	}
	ids, err := p.Threads.Members(who.Tenant, member)
	if err != nil {
		return nil, err
	}
	recs, err := p.Threads.ManySummaries(who.Tenant, ids)
	if err != nil {
		return nil, err
	}
	// The index may name a record that no longer names the member: each is
	// judged by what it says now.
	return slices.DeleteFunc(recs, func(h threads.Summary) bool { return !selects(h.Thread) }), nil
}

// rowsOf is a row for each record, with what the run index keeps of it, its
// place by its latest change, and how far the reader's alerts raise it, in
// the records' order. The seer is given the records.
func (p *Platform) rowsOf(tenant string, heads []threads.Summary, ranks map[string]int, seer *Seer) ([]sessionRow, error) {
	rows := make([]sessionRow, len(heads))
	ids := make([]string, len(heads))
	var parents []string
	for i, h := range heads {
		seer.Hold(h.Thread)
		rows[i], ids[i] = sessionRow{head: h, at: h.UpdatedAt}, h.ID
		if h.Session != nil && threads.SessionParent(h.Session.Parent) {
			parents = append(parents, h.Session.Parent)
		}
	}
	// Who reads a session is decided by the sessions above it too: their
	// records are read together, not one a row.
	seer.Read(parents...)
	kept, err := p.Runs.ConversationSummaries(tenant, ids)
	if err != nil {
		return nil, err
	}
	for i := range rows {
		id := rows[i].head.ID
		if k, ok := kept[id]; ok {
			rows[i].kept = k
			if k.UpdatedAt.After(rows[i].at) {
				rows[i].at = k.UpdatedAt
			}
		}
		rows[i].rank = ranks[id]
	}
	return rows, nil
}

// sortSessionRows puts rows in a listing's order: raised by alerts first,
// then the latest changed, then by id.
func sortSessionRows(rows []sessionRow) {
	slices.SortFunc(rows, func(a, b sessionRow) int {
		if a.rank != b.rank {
			return b.rank - a.rank
		}
		if n := b.at.Compare(a.at); n != 0 {
			return n
		}
		return strings.Compare(a.head.ID, b.head.ID)
	})
}

// keptStatus reports whether what the run index keeps of a row could give
// it a status: a session in flight has a run that has not ended, and a
// failed one a run that failed. The rest are left out before their turns
// are read.
func keptStatus(r sessionRow, status string) bool {
	switch status {
	case "working", "waiting":
		return r.kept.Active > 0
	case "failed":
		return r.kept.Failed > 0
	}
	return true
}

// sessionsByActivity is SessionsPage for a query the membership index does
// not name: the rows the reader's alerts raise first, read by id, then the
// rest in activity order (conversationsFrom). The rows are taken in that one
// order a batch at a time, until the page and one more row are found. Only
// the rows read are examined, and only the page is summarized and
// disclosed, as SessionsPage does.
//
// What a page costs does not depend on how many rows alerts raise: the
// raised rows are read together, the first batch of the activity order is
// read whether or not the page needs it, and a status is read for a batch
// of the one order, raised or not.
func (p *Platform) sessionsByActivity(who auth.Principal, q SessionQuery, limit int, after string) ([]SessionSummary, string, error) {
	cursorRank, cursorAt, cursorID := 0, int64(0), ""
	if after != "" {
		var err error
		if cursorRank, cursorAt, cursorID, err = decodeSessionListCursor(after); err != nil {
			return nil, "", err
		}
	}
	past := func(r sessionRow) bool {
		return after == "" || afterSessionPlace(r.rank, r.at, r.head.ID, cursorRank, cursorAt, cursorID)
	}
	seer := p.Seer(who).Snapshot().Holding()
	ranks, err := p.sessionRanks(seer)
	if err != nil {
		return nil, "", err
	}
	selects := func(th threads.Thread) bool { return q.selects(th, who.Subject) }
	// rowsFor is the rows of the records of ids the query selects, in a
	// listing's order.
	rowsFor := func(ids []string) ([]sessionRow, error) {
		recs, err := p.Threads.ManySummaries(who.Tenant, ids)
		if err != nil {
			return nil, err
		}
		rows, err := p.rowsOf(who.Tenant, slices.DeleteFunc(recs, func(h threads.Summary) bool { return !selects(h.Thread) }), ranks, seer)
		sortSessionRows(rows)
		return rows, err
	}
	raised := make([]string, 0, len(ranks))
	for id := range ranks {
		raised = append(raised, id)
	}
	ahead, err := rowsFor(raised)
	if err != nil {
		return nil, "", err
	}
	// The rest, in activity order, from the cursor when it is past the
	// raised rows.
	from := placed{}
	if after != "" && cursorRank == 0 {
		from = placed{id: cursorID, at: time.Unix(0, cursorAt)}
	}
	conversations := p.conversationsFrom(who.Tenant, from)
	var rest []sessionRow
	ended, cut := false, false
	readRest := func(n int) error {
		for len(rest) < n && !ended {
			want := max(n-len(rest), firstBatch(limit))
			batch, stopped, err := conversations.take(want)
			if err != nil {
				return err
			}
			ids := make([]string, 0, len(batch))
			for _, c := range batch {
				if ranks[c.id] == 0 {
					ids = append(ids, c.id)
				}
			}
			rows, err := rowsFor(ids)
			if err != nil {
				return err
			}
			rest = append(rest, rows...)
			if stopped {
				ended, cut = true, true
			} else if len(batch) < want {
				ended = true
			}
		}
		return nil
	}
	if err := readRest(firstBatch(limit)); err != nil {
		return nil, "", err
	}
	// next is the next n rows of the one order: raised, then the rest.
	next := func(n int) ([]sessionRow, error) {
		var out []sessionRow
		k := min(n, len(ahead))
		out, ahead = append(out, ahead[:k]...), ahead[k:]
		if len(out) < n {
			if err := readRest(n - len(out)); err != nil {
				return nil, err
			}
			k := min(n-len(out), len(rest))
			out, rest = append(out, rest[:k]...), rest[k:]
		}
		return out, nil
	}
	// The page is gathered from rows in order: those the reader may read,
	// past the cursor, of the status asked for. A status is known from a
	// session's turns, so the rows that could have it are summarized in
	// groups of as many as the page still wants (and one more, to know a
	// page follows), growing while a group finds none; without a status,
	// the page alone is summarized once known. So how many rows are
	// summarized depends on the rows that qualify, not on how many were
	// passed over to find them.
	var page, waiting []sessionRow
	var summarized []SessionSummary
	more := false
	group := 0
	fill := func() (bool, error) {
		for len(waiting) > 0 {
			if q.Status == "" {
				if len(page) == limit {
					more = true
					return true, nil
				}
				page, waiting = append(page, waiting[0]), waiting[1:]
				continue
			}
			k := min(len(waiting), max(limit+1-len(page), group))
			batch := waiting[:k]
			waiting = waiting[k:]
			all, err := p.summarizeSessions(who, batch, true)
			if err != nil {
				return false, err
			}
			found := false
			for i, v := range all {
				if v.Status != q.Status {
					continue
				}
				found = true
				if len(page) == limit {
					more = true
					return true, nil
				}
				page, summarized = append(page, batch[i]), append(summarized, v)
			}
			if !found {
				group = max(group*2, k*2)
			}
		}
		return false, nil
	}
	for n := firstBatch(limit); ; n = min(n*4, state.MaxList) {
		rows, err := next(n)
		if err != nil {
			return nil, "", err
		}
		for _, r := range rows {
			if past(r) && (q.Status == "" || keptStatus(r, q.Status)) && q.visible(seer, r) {
				waiting = append(waiting, r)
			}
		}
		done, err := fill()
		if err != nil {
			return nil, "", err
		}
		if done || len(rows) < n {
			break
		}
	}
	if cut && !more && len(ahead) == 0 && len(rest) == 0 {
		// A cursor names only a session this reader was shown. With none,
		// exposing where the hidden scan stopped would disclose it.
		out, err := p.pageOut(who, seer, page, summarized)
		if err != nil {
			return nil, "", err
		}
		return out, sessionPageCursor(page), nil
	}
	out, err := p.pageOut(who, seer, page, summarized)
	if err != nil {
		return nil, "", err
	}
	cursor := ""
	if more {
		cursor = sessionPageCursor(page)
	}
	return out, cursor, nil
}

// sessionPageCursor continues after the last session a page discloses. An
// empty page has no safe continuation because the activity orders may have
// reached their scan bound only through filtered or hidden rows.
func sessionPageCursor(page []sessionRow) string {
	if len(page) == 0 {
		return ""
	}
	last := page[len(page)-1]
	return sessionListCursor(last.rank, last.at, last.head.ID)
}

// firstBatch is how many conversations a page reads of the activity order
// at first: one more than the page, and at least a batch, since a read of
// a few costs a statement as a read of many does.
func firstBatch(limit int) int { return max(limit+1, minBatch) }

// minBatch is the fewest conversations one read of the activity order asks
// for.
const minBatch = 64

// pageOut summarizes a page's rows, unless they were summarized to know
// their status, and discloses them.
func (p *Platform) pageOut(who auth.Principal, seer *Seer, page []sessionRow, summarized []SessionSummary) ([]SessionSummary, error) {
	out := summarized
	if len(out) != len(page) {
		var err error
		if out, err = p.summarizeSessions(who, page, true); err != nil {
			return nil, err
		}
	}
	if out == nil {
		out = []SessionSummary{}
	}
	return disclosedSessions(seer, out)
}

// seenSession reports whether the seer's reader may read a row's session,
// as that row's decision: what it is granted by exception is recorded when
// the row is disclosed.
func seenSession(seer *Seer, id string) bool {
	return seer.deciding(id, func() bool { return seer.Session(id) })
}

// seenSessions is the rows the seer's reader may read, in order.
func seenSessions(seer *Seer, rows []sessionRow) []sessionRow {
	return SessionQuery{}.visibleRows(seer, rows)
}

// Do not put other people's restricted channels in Recents through an
// administrator exception. A verified ownerless review remains subject to
// the regular permission and audit checks, as do the reader's own sessions.
func (q SessionQuery) visible(seer *Seer, r sessionRow) bool {
	if !seenSession(seer, r.head.ID) {
		return false
	}
	return !q.IncludeShared || !seer.exceptional(r.head.ID) || sessionOf(r.head.Thread, seer.who.Subject) || ownerlessAutomation(r.head.Thread)
}

func (q SessionQuery) visibleRows(seer *Seer, rows []sessionRow) []sessionRow {
	return slices.DeleteFunc(rows, func(r sessionRow) bool { return !q.visible(seer, r) })
}

// errReadUnrecorded refuses a listing whose reader was to be shown a session
// by exception that could not be recorded. It answers as a session that is
// not there does, and says nothing of which.
var errReadUnrecorded = fmt.Errorf("%w: sessions", threads.ErrNotFound)

// disclosedSessions records the reads by exception the summaries a response
// is about to return rest on, together, and returns the summaries. When the
// records cannot be written none is, and the whole answer is refused: no
// summary is returned, and the caller returns no cursor either, since a
// cursor names a row's identity, time and rank.
func disclosedSessions(seer *Seer, out []SessionSummary) ([]SessionSummary, error) {
	ids := make([]string, len(out))
	for i, v := range out {
		ids[i] = v.ID
	}
	if !seer.Disclose(ids...) {
		return nil, errReadUnrecorded
	}
	return out, nil
}

// sessionOf reports whether a person started a session or takes part in it.
func sessionOf(th threads.Thread, subject string) bool {
	if th.CreatedBy == subject {
		return true
	}
	for _, person := range th.Participants {
		if person.Kind == threads.Person && person.Name == subject {
			return true
		}
	}
	return false
}

// joinedSession reports that subject takes part in a session someone else
// started: the sidebar's Participated.
func joinedSession(th threads.Thread, subject string) bool {
	return subject != "" && th.CreatedBy != subject && sessionOf(th, subject)
}

// ListSessions is every session a query selects that the reader may read, at
// a glance, in a listing's order.
func (p *Platform) ListSessions(ctx context.Context, who auth.Principal, parent, agent, project, status string) ([]SessionSummary, error) {
	rows, seer, err := p.sessionRows(who, SessionQuery{Parent: parent, Agent: agent, Project: project})
	if err != nil {
		return nil, err
	}
	all, err := p.summarizeSessions(who, seenSessions(seer, rows), true)
	if err != nil {
		return nil, err
	}
	out := []SessionSummary{}
	for _, v := range all {
		if status == "" || status == v.Status {
			out = append(out, v)
		}
	}
	return disclosedSessions(seer, out)
}

// SessionsByID is each of several sessions at a glance, as a listing with
// the same query shows it, for the ones the query selects and the reader may
// read. They come in the order asked, each once, at most MaxByID of them. A
// session the query leaves out, archived, or not there is left out. It reads
// a few statements for all of them, never the tenant's whole list, so a
// console told that sessions changed reads those again and not its pages.
// Only what it returns is disclosed, as a page is (SessionsPage).
func (p *Platform) SessionsByID(ctx context.Context, who auth.Principal, q SessionQuery, ids []string) ([]SessionSummary, error) {
	if q.Parent != "" && !p.seesParent(who, q.Parent) {
		return nil, threads.ErrNotFound
	}
	ids = distinctIDs(ids, MaxByID)
	if len(ids) == 0 {
		return []SessionSummary{}, nil
	}
	heads, err := p.Threads.ManySummaries(who.Tenant, ids)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]threads.Summary, len(heads))
	for _, h := range heads {
		if q.selects(h.Thread, who.Subject) {
			byID[h.ID] = h
		}
	}
	seer := p.Seer(who).Snapshot().Holding()
	rows := make([]sessionRow, 0, len(byID))
	kept := make([]string, 0, len(byID))
	for _, id := range ids {
		if h, ok := byID[id]; ok {
			seer.Hold(h.Thread)
			rows = append(rows, sessionRow{head: h, at: h.UpdatedAt})
			kept = append(kept, id)
		}
	}
	summaries, err := p.Runs.ConversationSummaries(who.Tenant, kept)
	if err != nil {
		return nil, err
	}
	for i := range rows {
		if k, ok := summaries[rows[i].head.ID]; ok {
			rows[i].kept = k
			if k.UpdatedAt.After(rows[i].at) {
				rows[i].at = k.UpdatedAt
			}
		}
	}
	out, err := p.summarizeSessions(who, q.visibleRows(seer, rows), true)
	if err != nil {
		return nil, err
	}
	if q.Status != "" {
		out = slices.DeleteFunc(out, func(v SessionSummary) bool { return v.Status != q.Status })
	}
	return disclosedSessions(seer, out)
}

// SessionsPage is one page of the sessions a query selects that the reader
// may read: at most limit of them, after the place the previous page's
// cursor names, and the cursor of the page that follows ("" on the last).
// Only the page is summarized: the sessions before it are passed over by
// their place, and those after it are neither read nor, but for the one
// that says a page follows, decided. A status is known from a session's
// turns, so a query that names one reads the turns of every session it
// could hold. Either way only the page is disclosed: a reader who reads by
// exception is recorded for the sessions it returns (Seer.Holding), and
// when one of those records cannot be written the page is refused whole,
// with no rows and no cursor.
func (p *Platform) SessionsPage(ctx context.Context, who auth.Principal, q SessionQuery, limit int, after string) ([]SessionSummary, string, error) {
	if !q.membered(who.Subject) {
		return p.sessionsByActivity(who, q, limit, after)
	}
	rows, seer, err := p.sessionRows(who, q)
	if err != nil {
		return nil, "", err
	}
	if q.Status != "" {
		// A session in flight has a run that has not ended, and a failed one
		// a run that failed: what the index counts leaves the rest out
		// before their turns are read.
		rows = slices.DeleteFunc(rows, func(r sessionRow) bool { return !keptStatus(r, q.Status) })
		all, err := p.summarizeSessions(who, q.visibleRows(seer, rows), true)
		if err != nil {
			return nil, "", err
		}
		// The turns of every session the filter could hold were read to
		// know its status. That is the platform examining them: only the
		// page that is returned is disclosed, and recorded.
		page, next, err := PageSessions(slices.DeleteFunc(all, func(v SessionSummary) bool { return v.Status != q.Status }), limit, after)
		if err != nil {
			return nil, "", err
		}
		if page, err = disclosedSessions(seer, page); err != nil {
			return nil, "", err
		}
		return page, next, nil
	}
	start := 0
	if after != "" {
		rank, at, id, err := decodeSessionListCursor(after)
		if err != nil {
			return nil, "", err
		}
		start = len(rows)
		if i := slices.IndexFunc(rows, func(r sessionRow) bool { return afterSessionPlace(r.rank, r.at, r.head.ID, rank, at, id) }); i >= 0 {
			start = i
		}
	}
	picked := make([]sessionRow, 0, min(max(limit, 0), len(rows)-start))
	more := false
	for _, row := range rows[start:] {
		if !q.visible(seer, row) {
			continue
		}
		if len(picked) >= limit {
			more = true
			break
		}
		picked = append(picked, row)
	}
	out, err := p.summarizeSessions(who, picked, true)
	if err != nil {
		return nil, "", err
	}
	next := ""
	if more {
		next = sessionPageCursor(picked)
	}
	if out, err = disclosedSessions(seer, out); err != nil {
		return nil, "", err
	}
	return out, next, nil
}

// afterSessionPlace reports whether a session's place in a listing is
// strictly after the place a cursor names: lower in rank, or at its rank
// changed earlier, or at the same moment with a later id.
func afterSessionPlace(rank int, changed time.Time, id string, cursorRank int, cursorAt int64, cursorID string) bool {
	if rank != cursorRank {
		return rank < cursorRank
	}
	at := changed.UnixNano()
	return at < cursorAt || (at == cursorAt && id > cursorID)
}

// sessionListCursor names a session's place in a listing.
func sessionListCursor(rank int, changed time.Time, id string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(strconv.Itoa(rank) + ":" + strconv.FormatInt(changed.UnixNano(), 10) + ":" + id))
}

// PageSessions cuts one page from a listing ListSessions ordered: at most
// limit sessions, after the place the previous page's cursor names, and the
// cursor of the page that follows ("" on the last).
//
// A cursor is the place of the last session on a page: how far alerts raise
// it, when it last changed, and its id to break ties. The next page is every
// session strictly after that place, wherever the session that set it
// stands by then. So a session that changes while a reader pages, which
// moves it to the top, makes no later page repeat the sessions already
// read: it is absent from the pages still to come and present the next
// time the first page is read.
func PageSessions(rows []SessionSummary, limit int, after string) ([]SessionSummary, string, error) {
	start := 0
	if after != "" {
		rank, at, id, err := decodeSessionListCursor(after)
		if err != nil {
			return nil, "", err
		}
		start = len(rows)
		if i := slices.IndexFunc(rows, func(v SessionSummary) bool { return afterSessionPlace(v.rank, v.UpdatedAt, v.ID, rank, at, id) }); i >= 0 {
			start = i
		}
	}
	end := min(start+max(limit, 0), len(rows))
	next := ""
	if end < len(rows) && end > start {
		last := rows[end-1]
		next = sessionListCursor(last.rank, last.UpdatedAt, last.ID)
	}
	return rows[start:end], next, nil
}

func decodeSessionListCursor(c string) (rank int, at int64, id string, err error) {
	raw, err := base64.RawURLEncoding.DecodeString(c)
	if err != nil || len(c) > 2048 {
		return 0, 0, "", threads.ErrCursor
	}
	part := strings.SplitN(string(raw), ":", 3)
	if len(part) != 3 || part[2] == "" {
		return 0, 0, "", threads.ErrCursor
	}
	if rank, err = strconv.Atoi(part[0]); err != nil {
		return 0, 0, "", threads.ErrCursor
	}
	if at, err = strconv.ParseInt(part[1], 10, 64); err != nil {
		return 0, 0, "", threads.ErrCursor
	}
	return rank, at, part[2], nil
}

func sessionCursor(at time.Time) string {
	return base64.RawURLEncoding.EncodeToString([]byte(at.UTC().Format(time.RFC3339Nano)))
}

type sessionPosition struct {
	At time.Time `json:"at"`
	ID string    `json:"id"`
}

func readSessionCursor(raw string) (sessionPosition, error) {
	if raw == "" {
		return sessionPosition{}, nil
	}
	if len(raw) > 2048 {
		return sessionPosition{}, threads.ErrCursor
	}
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return sessionPosition{}, threads.ErrCursor
	}
	at, err := time.Parse(time.RFC3339Nano, string(b))
	if err == nil {
		return sessionPosition{At: at}, nil
	}
	var pos sessionPosition
	if err = json.Unmarshal(b, &pos); err != nil || pos.At.IsZero() || pos.ID == "" || len(pos.ID) > 200 {
		return sessionPosition{}, threads.ErrCursor
	}
	return pos, nil
}
func (p *Platform) ReadSession(ctx context.Context, who auth.Principal, id, since, before string, summary bool, around ...string) (SessionView, error) {
	// One reading of the session, so its record is read once however many of
	// its turns ask where they live: on a database each read is a round trip.
	seer := p.Seer(who).Snapshot()
	if !seer.Session(id) {
		return SessionView{}, threads.ErrNotFound
	}
	th, err := seer.record(id)
	if err != nil {
		return SessionView{}, err
	}
	after, err := readSessionCursor(since)
	if err != nil {
		return SessionView{}, err
	}
	anchor := ""
	if len(around) > 0 {
		anchor = around[0]
	}
	turns, next, handoff, err := p.sessionTurns(who.Tenant, th, since, before, anchor)
	if err != nil {
		return SessionView{}, err
	}
	turns = seer.Turns(th, turns)
	_, turns = p.ShowTurns(who.Tenant, seer.Thread(th), turns)
	turns = p.AsksIn(ctx, who, turns)
	view := SessionView{SessionSummary: p.sessionSummary(who, th), Messages: []SessionMessage{}, Children: []SessionSummary{}, Links: []session.Link{}, People: []threads.Participant{}, Next: next}
	shown := p.ShowThread(who.Tenant, seer.Thread(th))
	view.Thread = shown
	view.WhoAnswers = p.WhoAnswersIn(who.Tenant, th)
	view.Coordinator = p.coordinatorOf(ctx, seer, who.Tenant, th)
	handedFrom(view.Coordinator, handoff, seer)
	if store, ok := p.Sessions.(session.UsageStore); ok {
		usage, e := store.Usage(ctx, who.Tenant, id)
		if e != nil {
			return view, e
		}
		view.Usage = &usage
	}
	view.Voice = p.SessionVoiceUsage(who.Tenant, id)
	for _, pt := range shown.Participants {
		if pt.Kind == threads.Person {
			view.People = append(view.People, pt)
		}
	}
	last := th.UpdatedAt
	type changedMessage struct {
		message SessionMessage
		at      time.Time
	}
	var changes []changedMessage
	for _, t := range turns {
		m, updated, _ := sessionMessageOf(id, t)
		if t.Run != nil {
			r := *t.Run
			changed, err := p.Feedback.ChangedAt(who.Tenant, r.ID, who.Subject)
			if err != nil {
				return view, err
			}
			if changed.After(updated) {
				updated = changed
			}
			if f, err := p.Feedback.Own(who.Tenant, r.ID, who.Subject); err == nil {
				m.Feedback = &SessionFeedback{Rating: f.Rating, Reason: f.Reason, Comment: f.Comment}
			}
			if ratings, err := p.Feedback.OwnAll(who.Tenant, r.ID, who.Subject); err == nil {
				for _, f := range ratings {
					if f.FindingID != "" {
						m.FindingFeedback = append(m.FindingFeedback, SessionFeedback{FindingID: f.FindingID, Rating: f.Rating, Reason: f.Reason, Comment: f.Comment})
					}
				}
			}
		}
		if updated.After(last) {
			last = updated
		}
		if m.ID != "" && since == "" {
			view.Messages = append(view.Messages, m)
		} else if m.ID != "" && (updated.After(after.At) || (updated.Equal(after.At) && (after.ID == "" || m.ID > after.ID))) {
			changes = append(changes, changedMessage{message: m, at: updated})
		}
	}
	view.Cursor = sessionCursor(last)
	if since != "" {
		// A delta page advances only through returned changes. Timestamp ties
		// use message identity, so bursts larger than one page cannot be lost.
		slices.SortFunc(changes, func(a, b changedMessage) int {
			if n := a.at.Compare(b.at); n != 0 {
				return n
			}
			return strings.Compare(a.message.ID, b.message.ID)
		})
		view.More = len(changes) > MaxTurnPage
		changes = changes[:min(len(changes), MaxTurnPage)]
		view.Cursor = since
		for _, change := range changes {
			view.Messages = append(view.Messages, change.message)
		}
		if len(changes) > 0 {
			last := changes[len(changes)-1]
			b, _ := json.Marshal(sessionPosition{At: last.at, ID: last.message.ID})
			view.Cursor = base64.RawURLEncoding.EncodeToString(b)
		}
	}
	view.Children, err = p.ListSessions(ctx, who, id, "", "", "")
	if err != nil {
		return view, err
	}
	if len(view.Children) > session.MaxPage {
		view.Children = view.Children[:session.MaxPage]
	}
	links, err := p.Sessions.Links(ctx, who.Tenant, id, session.MaxPage)
	if err != nil {
		return view, err
	}
	for _, l := range links {
		if p.SeesSession(who, l.Target) {
			view.Links = append(view.Links, l)
		}
	}
	if summary {
		var lines []string
		for _, m := range view.Messages {
			for _, part := range m.Parts {
				if part.Text != "" {
					lines = append(lines, m.Author.Name+": "+firstWords(part.Text, 400))
				}
			}
		}
		view.Summary = strings.Join(lines, "\n")
		if len(view.Summary) > 8000 {
			view.Summary = firstWords(view.Summary, 8000)
		}
	}
	return view, nil
}

// sessionMessageOf is a turn of session as a session message, and when it
// last changed: an agent's run, or a person's message. It is false for any
// other turn.
func sessionMessageOf(session string, t ThreadTurn) (SessionMessage, time.Time, bool) {
	if t.Run != nil {
		r := *t.Run
		return SessionMessage{ID: r.ID, Session: session, Author: SessionAuthor{Kind: "agent", Name: r.Agent, Version: fmt.Sprintf("%d.0.0", r.Rev)}, Status: sessionStatus([]runs.Run{r}), Parts: []SessionPart{{Type: "text", Text: r.Answer}}, At: r.CreatedAt, Run: &r, Ask: t.Ask}, r.UpdatedAt, true
	}
	if t.Message != nil {
		return SessionMessage{ID: t.Message.ID, Session: session, Author: SessionAuthor{Kind: "person", Name: t.Message.Name}, Status: "done", Parts: []SessionPart{{Type: "text", Text: t.Message.Text}}, At: t.Message.At, Message: t.Message}, t.Message.At, true
	}
	return SessionMessage{}, time.Time{}, false
}

func (p *Platform) LinkSession(ctx context.Context, who auth.Principal, id, target, kind string) error {
	th, err := p.SessionRecord(ctx, who, id)
	if err != nil {
		return err
	}
	if err = p.MayPost(who, Place{Project: th.Project, Thread: id}); err != nil {
		return err
	}
	if !p.SeesSession(who, target) {
		return threads.ErrNotFound
	}
	if kind == "" {
		kind = "context"
	}
	return p.Sessions.Link(ctx, who.Tenant, id, session.Link{Target: target, Kind: kind})
}
func (p *Platform) StopSession(ctx context.Context, who auth.Principal, id string, children bool) error {
	if !p.SeesSession(who, id) {
		return threads.ErrNotFound
	}
	rr, err := p.Runs.Conversation(who.Tenant, id)
	if err != nil && !errors.Is(err, runs.ErrNotFound) {
		return err
	}
	for _, r := range rr {
		if !r.Status.Terminal() {
			if _, err = p.StopRun(ctx, who, r.ID); err != nil {
				return err
			}
		}
	}
	if children {
		cc, err := p.ListSessions(ctx, who, id, "", "", "")
		if err != nil {
			return err
		}
		for _, c := range cc {
			if err = p.StopSession(ctx, who, c.ID, true); err != nil {
				return err
			}
		}
	}
	return nil
}

// SharedState is the store every server process shares, where a browser's
// sign-in is kept (httpapi.Authn.KeepSignInsIn).
func (p *Platform) SharedState() state.Store { return p.sharedState() }

func (p *Platform) sharedState() state.Store {
	if p.cfg.Backends.Shared != nil {
		return p.cfg.Backends.Shared
	}
	return p.cfg.Backends.State
}

// EnsureAlertSession gives a system problem a durable place where a person can
// reply. It does not call a model or grant anyone access to an existing session.
func (p *Platform) EnsureAlertSession(ctx context.Context, tenant, agent, project, owner, title string) (string, error) {
	if agent == "" || agent == Open {
		return "", fmt.Errorf("%w: an alert session needs one agent", threads.ErrInvalid)
	}
	visibility := threads.Private
	var ch projects.Channel
	var err error
	if owner == "" {
		visibility = threads.Shared
		project = projects.NameOf(project)
		if !p.HasProject(tenant, project) {
			return "", projects.ErrNotFound
		}
		ch, err = p.Projects.Channel(tenant, project, projects.General)
		if err != nil {
			return "", err
		}
		if ch.Archived {
			return "", projects.ErrInvalid
		}
		if err = p.checkDefault(ctx, tenant, project, agent, nil); err != nil {
			return "", err
		}
	} else {
		who := p.byPolicy(tenant, owner)
		if project == "" {
			pr, e := p.PersonalProject(who)
			if e != nil {
				return "", e
			}
			project = pr.Name
		}
		project, ch, err = p.placeFor(who, project, "")
		if err != nil {
			return "", err
		}
		if err = p.checkDefault(ctx, tenant, project, agent, p.Seer(who).Agent); err != nil {
			return "", err
		}
	}
	rec, err := p.Sessions.Open(ctx, tenant, session.Open{Parent: "system://alerts/" + owner + "/" + project, Agent: agent, Channel: wire.Channel(tenant)})
	if err != nil {
		return "", err
	}
	_, err = p.Threads.Create(tenant, threads.Thread{ID: rec.ID, Project: project, Channel: ch.Name, Title: firstWords(title, threads.MaxTitle), Visibility: visibility, CreatedBy: owner, Default: agent, Agents: []string{agent}, Session: &threads.SessionIdentity{Agent: agent, Parent: rec.Key.Parent, Label: rec.Key.Label}}, p.now())
	if errors.Is(err, threads.ErrExists) {
		err = nil
	}
	return rec.ID, err
}

// EnsureAlertSessionFromThread gives a legacy conversation a canonical reply
// place with the same audience. Only trusted attention projection calls it;
// an API caller cannot nominate another thread or manufacture participants.
func (p *Platform) EnsureAlertSessionFromThread(ctx context.Context, tenant, threadID, agent, title string) (string, error) {
	th, err := p.ThreadRecord(tenant, threadID)
	if err != nil {
		return "", err
	}
	if th.Session != nil {
		return th.ID, nil
	}
	if agent == "" || agent == Open {
		return "", threads.ErrInvalid
	}
	if err = p.checkDefault(ctx, tenant, th.Project, agent, nil); err != nil {
		return "", err
	}
	rec, err := p.Sessions.Open(ctx, tenant, session.Open{Parent: "legacy://" + th.ID, Agent: agent, Channel: wire.Channel(tenant)})
	if err != nil {
		return "", err
	}
	_, err = p.Threads.Create(tenant, threads.Thread{ID: rec.ID, Project: th.Project, Channel: th.Channel, Title: firstWords(title, threads.MaxTitle), Visibility: th.Visibility, CreatedBy: th.CreatedBy, Participants: slices.Clone(th.Participants), Default: agent, Agents: []string{agent}, Session: &threads.SessionIdentity{Agent: agent, Parent: rec.Key.Parent, Label: rec.Key.Label}}, p.now())
	if errors.Is(err, threads.ErrExists) {
		err = nil
	}
	return rec.ID, err
}

// seesParent reports whether a reader may list the sessions under a parent:
// a session they may read, or a schedule (ScheduleParent) filed where they
// may read. Each session listed is still one they may read.
func (p *Platform) seesParent(who auth.Principal, parent string) bool {
	if name, ok := strings.CutPrefix(parent, ScheduleParent("")); ok {
		sc, _, err := p.Schedules.Get(who.Tenant, name)
		return err == nil && p.Seer(who).Project(sc.Context[runs.MetaProject])
	}
	return p.SeesSession(who, parent)
}
