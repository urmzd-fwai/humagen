// Package threads keeps shared threads: the conversations people and agents
// have together in a project's channel.
//
// A thread is a humagen conversation with a record: the channel it is in, who
// takes part, its visibility and an optional default agent. Its turns are of
// two kinds. A message is a person's turn, kept here, and starts no run of
// its own. An agent's turn exists only as a run, kept in the run index and
// pointing at the message it answers. So no record here is ever an agent's
// words: a message's author is always a person's subject, and nothing in
// this package writes a turn for an agent. A thread a reply to an
// announcement started names it (Thread.Announcement) and starts with it,
// read from the inbox, from whoever posted it: it is no message here.
//
// The package also holds what the platform decides with, as pure functions:
// the tag grammar (Parse), what a message starts (Decide), the defaults set
// nearer a message than its project (Nearer) and the room's transcript
// (Ask).
//
// # Storage
//
// The Store reads and writes the database per request (pkg/state, per
// request): it holds no thread or message in memory, so any number of
// processes on one database agree, and it does not need pkg/state's
// single-writer lock. A conversation is its shard key, then time: its
// messages are appended under it, numbered from the head its record keeps,
// and never updated in place but to settle their tags.
//
// # Default deny
//
// A thread is shared, read by everyone who can see its project, or private,
// read by its participants alone: the platform's read rule confines every
// read path to them.
package threads

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/urmzd/humagen-sdk/orchestration/attachment"

	"github.com/urmzd/humagen/pkg/projects"
)

// Errors a caller can match.
var (
	// ErrNotFound reports a thread or a message the tenant does not have.
	ErrNotFound = errors.New("threads: not found")
	// ErrExists reports a thread id already taken.
	ErrExists = errors.New("threads: already exists")
	// ErrInvalid reports a record the store refuses.
	ErrInvalid = errors.New("threads: invalid")
	// ErrVersion reports a write that names a version that is not the
	// current one.
	ErrVersion = errors.New("threads: changed since it was read")
	// ErrFull reports a thread that holds as many messages as it may.
	ErrFull = errors.New("threads: this thread is full; start a new thread")
	// ErrPrivate reported a private thread while reads were not confined.
	// Nothing raises it any more.
	//
	// Deprecated: private threads are accepted.
	// path is confined.
	ErrPrivate = errors.New("threads: private threads need read confinement, not built")
	// ErrCursor reports a paging cursor this store did not issue.
	ErrCursor = errors.New("threads: invalid cursor")
	// ErrLimit reports a workspace, or a project, that holds as many
	// threads as it may.
	ErrLimit = errors.New("threads: limit reached")
)

// Bounds.
const (
	// MaxThreads is how many threads a workspace holds records of, and
	// MaxProjectThreads how many one project does, its root included, unless
	// the store was told a tenant's own (Store.Limit): they are the default
	// limits. A conversation from before threads counts once its record is
	// written, and a deleted conversation's record still counts.
	MaxThreads        = 10_000
	MaxProjectThreads = 2_000
	// MaxMessages is how many messages one thread holds.
	MaxMessages = 5000
	// MaxParticipants is how many people and agents one writer adds a
	// thread up to, counting the ones they are shown.
	MaxParticipants = 50
	// MaxHeld is the most participants a thread's record holds: with the
	// ones a writer was not shown and so did not count (Participants), and
	// the people who post and the agents who answer, who join up to it.
	MaxHeld = 2 * MaxParticipants
	// MaxText bounds a message, in characters.
	MaxText = 8000
	// MaxMentions is how many tags one message holds that each take a
	// lookup of their own: people, experts, roles and skills. Agents are
	// read in one roster read (Roster) and are not counted; their bound is
	// MaxText.
	MaxMentions = 10
	// MaxSkills is how many skills one message names. They are tags, so
	// they count toward MaxMentions too.
	MaxSkills = 4
	// MaxTitle bounds a thread's title, in characters.
	MaxTitle = 200
	// MaxName bounds a person's display name and a participant's name.
	MaxName = 200
	// MaxSurfaceID bounds a surface's id for a message, such as a Slack ts.
	MaxSurfaceID = 64
	// MaxPage bounds one page of messages or threads.
	MaxPage = 200
	// DefaultPage is a page of threads when none is asked for.
	DefaultPage = 50
	// MaxRouted is how many agents a thread selects to answer its untagged
	// messages.
	MaxRouted = 5
)

// How a thread's selected agents answer an untagged message.
const (
	// ModeJoin: each of them decides for itself whether to take the
	// message (pkg/join), and each that does answers.
	ModeJoin = "join"
	// modeBestFit is what ModeJoin was written as when one agent was picked.
	modeBestFit = "best_fit"
	// ModeAll: each of them, side by side, at most MaxAll.
	ModeAll = "all"
)

// Routing is a thread's selected agents and how they answer, normalized:
// each agent once, in the order given, and a mode only with two or more,
// ModeJoin when none is named. It refuses more than MaxRouted agents, a
// mode that is neither, ModeAll over more than MaxAll agents, and a name no
// agent can have (ErrInvalid).
func Routing(agents []string, mode string) ([]string, string, error) {
	var out []string
	for _, a := range agents {
		if !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	if mode == modeBestFit {
		mode = ModeJoin
	}
	switch {
	case len(out) > MaxRouted:
		return nil, "", fmt.Errorf("%w: a thread selects at most %d agents", ErrInvalid, MaxRouted)
	case mode != "" && mode != ModeJoin && mode != ModeAll:
		return nil, "", fmt.Errorf("%w: a mode is join or all", ErrInvalid)
	}
	for _, a := range out {
		if a == OpenName || a == AutoName || !projects.ValidDefault(a) {
			return nil, "", fmt.Errorf("%w: no agent can be called %q", ErrInvalid, a)
		}
	}
	if len(out) < 2 {
		return out, "", nil
	}
	if mode == "" {
		mode = ModeJoin
	}
	if mode == ModeAll && len(out) > MaxAll {
		return nil, "", fmt.Errorf("%w: at most %d agents answer one message side by side; select fewer, or join", ErrInvalid, MaxAll)
	}
	return out, mode, nil
}

// Visibility says who reads a thread.
type Visibility string

const (
	// Shared is read by everyone who can see the thread's project.
	Shared Visibility = "shared"
	// Private is read by its participants only.
	Private Visibility = "private"
)

// Kinds of participant and of mention.
const (
	Person = "person"
	Agent  = "agent"
	// SME is a tag of a project's experts, for a topic or for any.
	SME = "sme"
	// Skill is a skill a message names, $<name> or @skill:<name>: the runs
	// it starts are told to use it. It notifies nobody.
	Skill = "skill"
	// Role is a tag of the people holding a policy role, through a mention
	// kind that resolves roles, such as @oncall:sre.
	Role = "role"
)

// ViaConsole is a message posted in the console.
const ViaConsole = "console"

// Participant is a person or an agent taking part in a thread.
type Participant struct {
	// Kind is person or agent.
	Kind string `json:"kind"`
	// Name is a person's subject or an agent's name.
	Name string `json:"name"`
	// Owner is the person who started the thread.
	Owner   bool      `json:"owner,omitempty"`
	AddedBy string    `json:"added_by,omitempty"`
	At      time.Time `json:"at"`
}

// Who gave a thread its title, as Thread.TitleSource says it.
const (
	TitlePlaceholder = "placeholder"
	TitleGenerated   = "generated"
	TitlePerson      = "person"
)

// SessionIdentity pins the agent and parent that own a session.
type SessionIdentity struct {
	// Automated records a verified automation trigger. Missing human identity
	// alone does not establish that a session came from automation.
	Automated   bool   `json:"automated,omitempty"`
	Agent       string `json:"agent"`
	Parent      string `json:"parent"`
	Label       string `json:"label,omitempty"`
	SourceAlert string `json:"source_alert,omitempty"`
	// Image and Repos are what the person chose when starting it: the id
	// of the image its tools run in (pkg/images; empty or "default" is the
	// deployment's own) and the repositories it works on.
	Image string   `json:"image,omitempty"`
	Repos []string `json:"repos,omitempty"`
	// Workdir is a local session's directory on the person's machine: an
	// absolute path on the server's host, with its links resolved, that
	// the session's runs work in (docs/reference/sessions.md). Only a
	// local server takes one. Empty is the conversation's own working
	// directory.
	Workdir string `json:"workdir,omitempty"`
	// Side marks a private side thread: one person's conversation with one
	// agent, opened from a session they read (Parent) and seeded with what
	// it held then. It is its starter's alone for as long as it exists: it
	// is never shared and no other person takes part in it (sideHeld).
	Side bool `json:"side,omitempty"`
}

// Side reports whether a conversation is a private side thread.
func Side(t Thread) bool { return t.Session != nil && t.Session.Side }

// sideHeld refuses a side thread that is no longer its starter's alone: one
// that is shared, has no starter, sits under no session, or has another
// person taking part.
func (t Thread) sideHeld() error {
	if !Side(t) {
		return nil
	}
	if t.Visibility != Private || strings.TrimSpace(t.CreatedBy) == "" || !SessionParent(t.Session.Parent) {
		return fmt.Errorf("%w: a side thread is its starter's alone, under the session it was opened from", ErrInvalid)
	}
	for _, p := range t.Participants {
		if p.Kind == Person && p.Name != t.CreatedBy {
			return fmt.Errorf("%w: a side thread is its starter's alone; no one else takes part in it", ErrInvalid)
		}
	}
	return nil
}

// Bounds on a session's chosen image and repositories.
const (
	MaxSessionRepos   = 10
	MaxSessionImage   = 64
	MaxSessionRepo    = 200
	MaxSessionWorkdir = 4096
)

// IDPrefix starts the id of every thread the store names ("th-" and 16
// hex digits).
const IDPrefix = "th-"

// SessionParent reports whether a session's parent is another session, as
// opposed to a place (console://..., slack://...): a session key's id
// ("s_...") or a conversation adopted as a session under its own id
// ("th-...", Store.Adopt). A "th-" parent that is no session reads as none
// wherever it is looked up.
func SessionParent(parent string) bool {
	return strings.HasPrefix(parent, "s_") || strings.HasPrefix(parent, IDPrefix)
}

// Adopted reports whether a session is a conversation from before sessions
// that was adopted as one, under the id it already had (Store.Adopt).
func Adopted(t Thread) bool {
	return t.Session != nil && strings.HasPrefix(t.ID, IDPrefix)
}

// Check refuses a stored choice that is out of bounds.
func (s SessionIdentity) Check() error {
	if len(s.Image) > MaxSessionImage || len(s.Repos) > MaxSessionRepos {
		return fmt.Errorf("%w: session environment or repos too long", ErrInvalid)
	}
	if len(s.Workdir) > MaxSessionWorkdir || s.Workdir != "" && !filepath.IsAbs(s.Workdir) {
		return fmt.Errorf("%w: a session's workdir is an absolute path of at most %d bytes", ErrInvalid, MaxSessionWorkdir)
	}
	for _, r := range s.Repos {
		if r == "" || len(r) > MaxSessionRepo {
			return fmt.Errorf("%w: session repo", ErrInvalid)
		}
	}
	return nil
}

// Who answers a conversation's messages that tag no agent (Thread.WhoAnswers).
const (
	// AnswersAgent: the conversation's own agent answers each of them: a
	// session's agent, or a thread's selected agents and default.
	AnswersAgent = "agent"
	// AnswersDecide: the agents decide. Each agent asked whether it takes the
	// message (pkg/join) answers it; where no router asks them, search picks
	// the best match, and with no match the conversation's agent answers.
	AnswersDecide = "decide"
	// AnswersNamed: no agent answers until a message names one with @, so
	// people talk freely.
	AnswersNamed = "named"
)

// WhoAnswersModes are the modes a person may choose.
var WhoAnswersModes = []string{AnswersAgent, AnswersDecide, AnswersNamed}

// ConsolePlace starts the parent of a session the console started: a root a
// person opened there.
const ConsolePlace = "console://"

// WhoAnswersOf is who answers t's untagged messages, and whether a person
// chose it. Unchosen it is AnswersAgent: a session's agent answers, and a
// thread that is no session answers as its own rules say (its selected
// agents, then its default). Nothing but a person choosing changes it, so a
// second person joining or a share never turns an agent off.
func WhoAnswersOf(t Thread) (mode string, chosen bool) {
	if t.WhoAnswers != "" {
		return t.WhoAnswers, true
	}
	return AnswersAgent, false
}

// Answering is the agent that answers a session now: the one it was handed
// to last (HandOff), else the one it was started for. For a thread that is no
// session it is the thread's default.
func (t Thread) Answering() string {
	if t.Session == nil || t.Default != "" {
		return t.Default
	}
	return t.Session.Agent
}

// Thread retains storage compatibility for sessions. A session's identity,
// Session.Agent among it, never changes: its agent's transcript is kept under
// it. Who answers the session changes by handing it off (Store.HandOff):
// Default and Agents then name the agent it was handed to.
type Thread struct {
	Session *SessionIdentity `json:"session,omitempty"`
	// ID is the conversation's id: its first run's, for a conversation from
	// before threads, or "th-" and 16 hex digits.
	ID string `json:"id"`
	// Project is the project it is filed in. "" is the root.
	Project string `json:"project"`
	// Channel is the project's channel it is in.
	Channel string `json:"channel"`
	Title   string `json:"title,omitempty"`
	// TitleSource is who gave the title: TitlePlaceholder, the start of the
	// first message, TitleGenerated, a model's name for it, or TitlePerson.
	// "" is a record from before sources were kept, or one started with a
	// title of its own. Only a placeholder is ever replaced by the platform.
	TitleSource string     `json:"title_source,omitempty"`
	Visibility  Visibility `json:"visibility"`
	// Participants are who takes part, in the order they joined.
	Participants []Participant `json:"participants"`
	// Default answers an untagged message here: an agent, or OpenName. ""
	// inherits from the channel.
	Default string `json:"default,omitempty"`
	// Agents are the agents selected to answer the thread's untagged
	// messages, at most MaxRouted, and Mode how: ModeJoin, the one that
	// fits each message best, or ModeAll, each of them side by side. A
	// message's tags win over them. Mode is "" with fewer than two.
	Agents []string `json:"agents,omitempty"`
	Mode   string   `json:"mode,omitempty"`
	// WhoAnswers is who answers its messages that tag no agent, as a person
	// chose it: AnswersAgent, AnswersDecide or AnswersNamed. "" is the
	// default WhoAnswersOf derives. It is changed on its own
	// (Store.SetWhoAnswers).
	WhoAnswers string `json:"who_answers,omitempty"`
	// Handoffs counts how often a session was handed to another agent
	// (Store.HandOff). Once it was, every agent answering it is sent the
	// conversation, as an agent joining it is.
	Handoffs int `json:"handoffs,omitempty"`
	// Surface is the one thread elsewhere this thread is, such as a Slack
	// thread: a client, its channel there and the thread's own id. It is
	// fixed when the thread is started, and one surface is one thread.
	Surface *Surface `json:"surface,omitempty"`
	// Addressed says the thread on its surface began with a message addressed
	// to the app: a mention in a channel thread's first message. Such a
	// thread is listened to once the app has answered there. A thread a later
	// mention started is not addressed: each mention there is answered once.
	Addressed bool `json:"addressed,omitempty"`
	// Listening says an addressed thread has had an answer from the app. A
	// refused mention, a failed run, or one still quiet or waiting on a
	// person answered nothing, and starts no listening (Store.Listen).
	Listening bool `json:"listening,omitempty"`
	// Listener is whose later messages that address nobody are read there:
	// the person whose mention the app answered most recently. The agent
	// decides of each whether it calls for it. Anyone else mentions the app
	// or an agent to ask, and their mention, once answered, makes them the
	// listener. An unmentioned follow-up never moves it.
	Listener *Listener `json:"listener,omitempty"`
	// Announcement is the inbox id of the announcement the thread was
	// started from: its surface is the announcement's post there, and a
	// reply to it started the thread. It is fixed when the thread is
	// started, only a thread with a surface has one, and the thread's
	// turns start with it.
	Announcement string `json:"announcement,omitempty"`
	ReadOnly     bool   `json:"read_only,omitempty"`
	// Fork is immutable passive history from another conversation.
	Fork *Fork `json:"fork,omitempty"`
	// Import is where a conversation continued from an imported one came
	// from, and the passive turns of it the agent is sent. It is fixed when
	// the thread is started, and a fork of the thread keeps it.
	Import *Import `json:"import,omitempty"`
	// Archive is set while the conversation is archived, and stays as a
	// tombstone once an admin approves its deletion (SetArchive, Purge).
	Archive *Archive `json:"archive,omitempty"`
	// Approval is how gated tool actions in it are approved, and who chose
	// it (SetApproval). Nil asks a person.
	Approval *Approval `json:"approval,omitempty"`
	// Version counts the edits made to the record: its title, visibility,
	// default and participants. Posting, and joining by posting, leave it.
	Version int `json:"version"`
	// Moves is a neutral indicator: earlier audience identities are never public.
	Moves   int `json:"moves,omitempty"`
	movedBy string
	// CreatedBy is the person who started the thread, its owner. A record
	// of a conversation from before threads that no person asked in, which
	// a change by someone who may not own it wrote, has none until a member
	// changes it (Store.Claim).
	CreatedBy string    `json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
	// UpdatedAt is when anything last happened in the thread: an edit or a
	// message.
	UpdatedAt time.Time `json:"updated_at"`
}

// Surface is a thread on a client's surface: for Slack, the client's id, the
// Slack channel and the ts of the thread's first message.
type Surface struct {
	Client  string `json:"client"`
	Channel string `json:"channel"`
	TS      string `json:"ts"`
}

// key is where a surface is found.
func (s Surface) key() string { return s.Client + "\x00" + s.Channel + "\x00" + s.TS }

// validSurface is a surface's channel or thread id: one token of what Slack
// and GitHub write, at most 100 characters.
var validSurface = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/#-]{0,99}$`)

// Validate checks a surface's ids.
func (s Surface) Validate() error { return s.validate() }

func (s Surface) validate() error {
	if !validVia.MatchString(s.Client) || !validSurface.MatchString(s.Channel) || !validSurface.MatchString(s.TS) {
		return fmt.Errorf("%w: a surface is a client's id, a channel and a thread's id there", ErrInvalid)
	}
	return nil
}

// AnswerRef names the question a message answers.
type AnswerRef struct {
	Run      string `json:"run"`
	Question string `json:"question"`
}

// Mention is one tag in a message.
type Mention struct {
	// Kind is agent, person, sme, skill or role.
	Kind string `json:"kind"`
	// Name is the agent ("*" for every agent asked), the person's subject, the topic
	// ("" for every expert), the skill or the role. A person nobody goes by
	// keeps the handle as written.
	Name string `json:"name"`
	// Run is the run an agent's tag started.
	Run string `json:"run,omitempty"`
	// Refused says why a tag started or notified nothing.
	Refused string `json:"refused,omitempty"`
}

// What a message posted while an agent worked does to that work
// (Followup.Outcome).
const (
	FollowupQueue   = "queue"
	FollowupReplace = "replace"
	FollowupStop    = "stop"
)

// Follow-up bounds.
const (
	// MaxFollowupReason bounds a follow-up's reason, in characters.
	MaxFollowupReason = 300
	// MaxFollowupWaiting is how many runs one follow-up waits on.
	MaxFollowupWaiting = 64
)

// Followup is what a message posted while agents worked in its thread does
// to that work: queued until it settles, replacing it, or stopping it
// (pkg/join decides). A queue or a replace starts what the message calls for
// once every run it waits on has ended; a stop starts nothing.
type Followup struct {
	// Outcome is FollowupQueue, FollowupReplace or FollowupStop.
	Outcome string `json:"outcome"`
	// Reason is why, in one line. A stop the poster forced says what they
	// wrote after "stop", which may be nothing.
	Reason string `json:"reason"`
	// Waiting are the runs it waits on: those working when it was posted
	// that its poster could stop, which a replace or a stop asked to stop.
	Waiting []string `json:"waiting"`
	// Handled is set once it was carried out: what it calls for was
	// started, or it was a stop.
	Handled bool `json:"handled,omitempty"`
}

func (f *Followup) validate() error {
	chars := utf8.RuneCountInString
	switch {
	case f.Outcome != FollowupQueue && f.Outcome != FollowupReplace && f.Outcome != FollowupStop:
		return fmt.Errorf("%w: a follow-up queues, replaces or stops", ErrInvalid)
	case chars(f.Reason) > MaxFollowupReason || !oneLine(f.Reason):
		return fmt.Errorf("%w: a follow-up's reason is one line of at most %d characters", ErrInvalid, MaxFollowupReason)
	case len(f.Waiting) == 0 || len(f.Waiting) > MaxFollowupWaiting:
		return fmt.Errorf("%w: a follow-up waits on 1 to %d runs", ErrInvalid, MaxFollowupWaiting)
	}
	for _, r := range f.Waiting {
		if r == "" || len(r) > MaxName || strings.ContainsFunc(r, func(c rune) bool { return unicode.IsSpace(c) || unicode.IsControl(c) }) {
			return fmt.Errorf("%w: a follow-up waits on runs by their ids", ErrInvalid)
		}
	}
	return nil
}

// Pending reports whether a follow-up is still to be carried out.
func (f *Followup) Pending() bool { return f != nil && !f.Handled }

// Message is a person's turn in a thread. It starts no run of its own.
type Message struct {
	// Followup is set on a message posted while agents worked in the
	// thread: what it does to that work.
	Followup    *Followup               `json:"followup,omitempty"`
	Attachments []attachment.Attachment `json:"attachments,omitempty"`
	// ID is "m-" and the message's place in the thread, from 1.
	ID     string `json:"id"`
	Thread string `json:"thread"`
	// Prev is the turn it follows: a message of the thread, or the run a
	// conversation from before threads ended on. "" starts the thread.
	Prev string `json:"prev,omitempty"`
	// By is the subject of the person who posted it. Never an agent.
	By string `json:"by"`
	// Name is what they were called when they posted.
	Name     string    `json:"name"`
	Text     string    `json:"text"`
	Mentions []Mention `json:"mentions"`
	// Answers is set when the message is recorded as a question's answer.
	Answers *AnswerRef `json:"answers,omitempty"`
	// Via is where it was posted: console, or a client's id.
	Via string `json:"via"`
	// Spoken is a message said in voice mode and transcribed.
	Spoken bool `json:"spoken,omitempty"`
	// ForceAsk is the approval override for the runs this message starts.
	ForceAsk bool `json:"force_ask,omitempty"`
	// Heard is a message on a surface that addressed nobody, read because
	// the thread listens to its poster: a reply with no mention of the app.
	// Unless it tags an agent it asked nothing, so its answer does not move
	// whom the thread listens to (Store.Listen).
	Heard bool `json:"heard,omitempty"`
	// EditedAt is when its author last corrected a spoken message's words.
	EditedAt *time.Time `json:"edited_at,omitempty"`
	// SurfaceID is the surface's own id for it, such as a Slack ts. A second
	// post with the same one is the first.
	SurfaceID string `json:"surface_id,omitempty"`
	// Command is set on a message that records a command its writer ran in
	// the session's sandbox, typed as "!" and the command. It starts no run:
	// the agent reads it with the next message posted after it (Commands).
	Command *Command `json:"command,omitempty"`
	// Handoff is set on the message that records a session handed to
	// another agent (Store.HandOff). It starts no run.
	Handoff *Handoff `json:"handoff,omitempty"`
	// WhoAnswers is set on the message that records a change of who answers
	// the conversation's untagged messages (Store.SetWhoAnswers). It starts
	// no run.
	WhoAnswers *WhoAnswersChange `json:"who_answers,omitempty"`
	// Unanswered is RuleNamed on a message that tagged no agent where only a
	// named agent answers, so nothing answered it.
	Unanswered Rule `json:"unanswered,omitempty"`
	// FromSession is set on a message an agent sent here from another
	// session (message_session), as the person its run acts for. By is still
	// that person.
	FromSession *FromSession `json:"from_session,omitempty"`
	At          time.Time    `json:"at"`
}

// MaxHops bounds an exchange between agents in different sessions: the
// messages they may send each other (FromSession.Hops) before a person
// posts in it again. Four is two round trips.
const MaxHops = 4

// FromSession is the session, agent and run a message came from, when an
// agent sent it from another session. It never names that session's
// project or title, which a reader of this session may not see: the
// session's ID opens it for a reader who may read it, and nobody else.
type FromSession struct {
	Session string `json:"session"`
	Agent   string `json:"agent"`
	Run     string `json:"run"`
	// Hops counts the messages agents have sent each other in this
	// exchange since a person last posted in it, this one included: 1 for
	// the first, at most MaxHops.
	Hops int `json:"hops"`
}

// FromSessionLabel is how a transcript names a message an agent sent from
// another session, after the person it was sent for.
func FromSessionLabel(f FromSession) string {
	return " via " + agentLabel(f.Agent) + " from session " + flat(f.Session)
}

// WhoAnswersChange is who answered a conversation's untagged messages before
// a person changed it, and after.
type WhoAnswersChange struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// whoAnswersWords says a mode in a line of the transcript.
var whoAnswersWords = map[string]string{
	AnswersAgent:  "the session's agent",
	AnswersDecide: "the agents decide",
	AnswersNamed:  "only an agent named with @",
}

// WhoAnswersText is what the message recording a change of who answers
// says, as the room's transcript reads it.
func WhoAnswersText(from, to string) string {
	return "Changed who answers untagged messages from " + whoAnswersWords[from] + " to " + whoAnswersWords[to] + "."
}

// Handoff is a session handed from one agent to another: the agent that
// answered it and the agent that answers it from then on.
type Handoff struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// HandoffText is what the message recording a handoff says, as the room's
// transcript reads it.
func HandoffText(from, to string) string {
	return "Handed this conversation from @" + from + " to @" + to + "."
}

// Command is a command a person ran in a session's sandbox, and how it came
// out. Its message's text is "!" and the command.
type Command struct {
	Command string `json:"command"`
	// ExitCode is the command's exit status, or -1 when it was stopped at
	// the time limit.
	ExitCode int  `json:"exit_code"`
	TimedOut bool `json:"timed_out,omitempty"`
	// Output is the end of stdout and stderr, as one stream, at most
	// MaxCommandOutput bytes. Truncated says earlier output was cut.
	Output     string `json:"output"`
	Truncated  bool   `json:"truncated,omitempty"`
	DurationMS int64  `json:"duration_ms"`
}

// MaxCommandOutput is the most output one command message keeps, in bytes.
const MaxCommandOutput = 16 << 10

func (m Message) clone() Message {
	if m.Followup != nil {
		f := *m.Followup
		f.Waiting = slices.Clone(f.Waiting)
		m.Followup = &f
	}
	m.Attachments = slices.Clone(m.Attachments)
	m.Mentions = cloneMentions(m.Mentions)
	if m.Answers != nil {
		a := *m.Answers
		m.Answers = &a
	}
	if m.EditedAt != nil {
		at := *m.EditedAt
		m.EditedAt = &at
	}
	if m.Command != nil {
		c := *m.Command
		m.Command = &c
	}
	if m.Handoff != nil {
		h := *m.Handoff
		m.Handoff = &h
	}
	if m.WhoAnswers != nil {
		w := *m.WhoAnswers
		m.WhoAnswers = &w
	}
	if m.FromSession != nil {
		f := *m.FromSession
		m.FromSession = &f
	}
	return m
}

func cloneMentions(ms []Mention) []Mention {
	out := make([]Mention, len(ms))
	copy(out, ms)
	return out
}

func (t Thread) clone() Thread {
	ps := make([]Participant, len(t.Participants))
	copy(ps, t.Participants)
	t.Participants = ps
	t.Agents = slices.Clone(t.Agents)
	if t.Session != nil {
		identity := *t.Session
		identity.Repos = slices.Clone(identity.Repos)
		t.Session = &identity
	}
	t.Fork = t.Fork.clone()
	t.Import = t.Import.clone()
	t.Archive = t.Archive.clone()
	t.Approval = t.Approval.clone()
	if t.Surface != nil {
		sf := *t.Surface
		t.Surface = &sf
	}
	return t
}

// has reports whether someone takes part already.
func (t Thread) has(kind, name string) bool {
	for _, p := range t.Participants {
		if p.Kind == kind && p.Name == name {
			return true
		}
	}
	return false
}

var (
	validID = regexp.MustCompile(`^(th-[0-9a-f]{16}|r[0-9a-f]{32}|s_[0-9a-f]{32})$`)
	// validRun is a run's id, as a message's Prev or an answer names it.
	validRun = regexp.MustCompile(`^r[0-9a-f]{32}$`)
	// validVia is a client's id.
	validVia = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)
	// validInboxID is an inbox message's id, as a thread names the
	// announcement it was started from.
	validInboxID = regexp.MustCompile(`^m-[0-9]{1,18}$`)
)

// ValidID reports whether an id can name a thread.
func ValidID(id string) bool { return validID.MatchString(id) }

// MessageID is the id of a thread's nth message.
func MessageID(n int) string { return fmt.Sprintf("m-%d", n) }

func oneLine(s string) bool {
	return utf8.ValidString(s) && !strings.ContainsFunc(s, unicode.IsControl)
}

// plain is text of several lines with no other control characters.
func plain(s string) bool {
	return utf8.ValidString(s) && !strings.ContainsFunc(s, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' && r != '\r' })
}

func validRouting(agents []string, mode string) bool {
	got, m, err := Routing(agents, mode)
	return err == nil && len(got) == len(agents) && m == mode
}

func validDefault(agent string) bool { return agent == "" || projects.ValidDefault(agent) }

// validAgentName is a name an agent can have: no default's "auto" or "*".
func validAgentName(agent string) bool {
	return agent != "" && agent != OpenName && agent != AutoName && projects.ValidDefault(agent)
}

func (p Participant) validate() error {
	switch {
	case p.Kind != Person && p.Kind != Agent:
		return fmt.Errorf("%w: a participant is a person or an agent", ErrInvalid)
	case strings.TrimSpace(p.Name) == "" || utf8.RuneCountInString(p.Name) > MaxName || !oneLine(p.Name):
		return fmt.Errorf("%w: a participant is named on one line of at most %d characters", ErrInvalid, MaxName)
	case p.Kind == Agent && (p.Name == OpenName || !projects.ValidDefault(p.Name)):
		return fmt.Errorf("%w: no agent can be called %q", ErrInvalid, p.Name)
	case p.Kind == Agent && p.Owner:
		return fmt.Errorf("%w: a thread is started by a person", ErrInvalid)
	}
	return nil
}

// validate checks a thread's record on its own. A private thread is a valid
// record, so one written later still loads; writing one is refused.
func (t Thread) validate() error {
	if t.ReadOnly && (t.Fork == nil || t.Surface != nil || len(t.Agents) > 0 || t.Default != "") {
		return fmt.Errorf("%w: an archive holds passive fork context only", ErrInvalid)
	}
	switch {
	case t.Session != nil && (t.Session.Agent == "" || t.Session.Parent == "" || len(t.Session.Label) > 128 || t.Default == "" || t.Default == OpenName || len(t.Agents) != 1 || t.Agents[0] != t.Default):
		return fmt.Errorf("%w: a session is answered by one agent", ErrInvalid)
	case t.Session != nil && t.Handoffs == 0 && t.Default != t.Session.Agent:
		return fmt.Errorf("%w: a session is answered by its own agent until it is handed off", ErrInvalid)
	case t.Handoffs < 0 || t.Handoffs > 0 && t.Session == nil:
		return fmt.Errorf("%w: only a session is handed off", ErrInvalid)
	case t.WhoAnswers != "" && !slices.Contains(WhoAnswersModes, t.WhoAnswers):
		return fmt.Errorf("%w: who answers is %s", ErrInvalid, strings.Join(WhoAnswersModes, ", "))
	case !ValidID(t.ID):
		return fmt.Errorf("%w: a thread's id is th- and 16 hex digits, or a run's id", ErrInvalid)
	case t.Project != projects.Root && !projects.ValidName(t.Project):
		return fmt.Errorf("%w: no project can be called %q", ErrInvalid, t.Project)
	case !projects.ValidChannel(t.Channel):
		return fmt.Errorf("%w: no channel can be called %q", ErrInvalid, t.Channel)
	case t.Visibility != Shared && t.Visibility != Private:
		return fmt.Errorf("%w: a thread is shared or private", ErrInvalid)
	case utf8.RuneCountInString(t.Title) > MaxTitle || !oneLine(t.Title):
		return fmt.Errorf("%w: a thread's title is one line of at most %d characters", ErrInvalid, MaxTitle)
	case t.TitleSource != "" && t.TitleSource != TitlePlaceholder && t.TitleSource != TitleGenerated && t.TitleSource != TitlePerson:
		return fmt.Errorf("%w: a title is a placeholder, generated or a person's", ErrInvalid)
	case !validDefault(t.Default):
		return fmt.Errorf("%w: a default is an agent's name or auto", ErrInvalid)
	case !validRouting(t.Agents, t.Mode):
		return fmt.Errorf("%w: a thread selects at most %d agents, join or all", ErrInvalid, MaxRouted)
	case len(t.Participants) > MaxHeld:
		return fmt.Errorf("%w: a thread holds at most %d participants", ErrInvalid, MaxHeld)
	case t.CreatedBy != "" && strings.TrimSpace(t.CreatedBy) == "":
		return fmt.Errorf("%w: a thread is started by someone", ErrInvalid)
	}
	if err := t.sideHeld(); err != nil {
		return err
	}
	if err := t.Fork.validate(t.ID); err != nil {
		return err
	}
	if err := t.Import.validate(t); err != nil {
		return err
	}
	if t.Surface != nil {
		if err := t.Surface.validate(); err != nil {
			return err
		}
	}
	if t.Announcement != "" && (t.Surface == nil || !validInboxID.MatchString(t.Announcement)) {
		return fmt.Errorf("%w: a thread started from an announcement is a surface's, and names it by its id", ErrInvalid)
	}
	seen := map[[2]string]bool{}
	for _, p := range t.Participants {
		if err := p.validate(); err != nil {
			return err
		}
		if seen[[2]string{p.Kind, p.Name}] {
			return fmt.Errorf("%w: %s takes part twice", ErrInvalid, p.Name)
		}
		seen[[2]string{p.Kind, p.Name}] = true
	}
	return nil
}

func (m Mention) validate() error {
	switch {
	case m.Kind != Agent && m.Kind != Person && m.Kind != SME && m.Kind != Skill && m.Kind != Role:
		return fmt.Errorf("%w: a mention is of an agent, a person, experts, a skill or a role", ErrInvalid)
	case m.Kind != SME && strings.TrimSpace(m.Name) == "":
		return fmt.Errorf("%w: a mention names someone", ErrInvalid)
	case utf8.RuneCountInString(m.Name) > MaxName || !oneLine(m.Name) || !oneLine(m.Refused) || len(m.Refused) > 500:
		return fmt.Errorf("%w: a mention is one line", ErrInvalid)
	case m.Run != "" && (m.Kind != Agent || !validRun.MatchString(m.Run)):
		return fmt.Errorf("%w: only an agent's tag starts a run", ErrInvalid)
	}
	return nil
}

// CheckText refuses a message's text that cannot be posted: empty, longer
// than MaxText, or not plain text. A post checks it before anything reads the
// text, so nothing is looked up for a message that is refused.
func CheckText(text string) error {
	switch {
	case strings.TrimSpace(text) == "":
		return fmt.Errorf("%w: a message says something", ErrInvalid)
	case len(text) > 4*MaxText || utf8.RuneCountInString(text) > MaxText || !plain(text):
		return fmt.Errorf("%w: a message is at most %d characters", ErrInvalid, MaxText)
	}
	return nil
}

// validate checks a message on its own, as it is posted: not its place in
// the thread, which the store fills in.
func (m Message) validate() error {
	chars := utf8.RuneCountInString
	switch {
	case strings.TrimSpace(m.By) == "" || chars(m.By) > MaxName || !oneLine(m.By):
		return fmt.Errorf("%w: a message is posted by a person", ErrInvalid)
	case chars(m.Name) > MaxName || !oneLine(m.Name):
		return fmt.Errorf("%w: a name is one line of at most %d characters", ErrInvalid, MaxName)
	case CheckText(m.Text) != nil:
		return CheckText(m.Text)
	case PerNameTags(m.Mentions) > MaxMentions:
		return fmt.Errorf("%w: a message tags at most %d people, experts, roles and skills", ErrInvalid, MaxMentions)
	case len(m.Mentions) > MaxText/2:
		// Each tag is written in the text, at least two characters apart.
		return fmt.Errorf("%w: a message holds more tags than its text can", ErrInvalid)
	case m.Via != ViaConsole && !validVia.MatchString(m.Via):
		return fmt.Errorf("%w: a message is posted in the console or through a client", ErrInvalid)
	case chars(m.SurfaceID) > MaxSurfaceID || !oneLine(m.SurfaceID):
		return fmt.Errorf("%w: a surface id is one line of at most %d characters", ErrInvalid, MaxSurfaceID)
	case m.Answers != nil && (!validRun.MatchString(m.Answers.Run) || strings.TrimSpace(m.Answers.Question) == "" || !oneLine(m.Answers.Question) || len(m.Answers.Question) > MaxName):
		return fmt.Errorf("%w: an answer names a run and its question", ErrInvalid)
	case m.Prev != "" && !validRun.MatchString(m.Prev) && !strings.HasPrefix(m.Prev, "m-"):
		return fmt.Errorf("%w: a message follows a message of its thread or a run", ErrInvalid)
	case m.Followup != nil && m.Answers != nil:
		return fmt.Errorf("%w: an answer is no follow-up", ErrInvalid)
	case m.Command != nil && (m.Followup != nil || m.Answers != nil || m.Text != "!"+m.Command.Command):
		return fmt.Errorf("%w: a command's message is \"!\" and the command, and nothing else", ErrInvalid)
	case m.Command != nil && (len(m.Command.Output) > MaxCommandOutput || !plain(m.Command.Output) || m.Command.DurationMS < 0):
		return fmt.Errorf("%w: a command's output is plain text of at most %d bytes", ErrInvalid, MaxCommandOutput)
	case m.Handoff != nil && (m.Followup != nil || m.Answers != nil || m.Command != nil || len(m.Mentions) > 0 || m.SurfaceID != ""):
		return fmt.Errorf("%w: a handoff's message records the handoff and nothing else", ErrInvalid)
	case m.WhoAnswers != nil && (m.Handoff != nil || m.Followup != nil || m.Answers != nil || m.Command != nil || len(m.Mentions) > 0 || m.SurfaceID != ""):
		return fmt.Errorf("%w: a change of who answers is recorded on its own", ErrInvalid)
	case m.WhoAnswers != nil && (whoAnswersWords[m.WhoAnswers.From] == "" || whoAnswersWords[m.WhoAnswers.To] == "" || m.WhoAnswers.From == m.WhoAnswers.To || m.Text != WhoAnswersText(m.WhoAnswers.From, m.WhoAnswers.To)):
		return fmt.Errorf("%w: who answers changes from one mode to another", ErrInvalid)
	case m.Unanswered != "" && m.Unanswered != RuleNamed:
		return fmt.Errorf("%w: a message goes unanswered only where an agent must be named", ErrInvalid)
	case m.Handoff != nil && (!validAgentName(m.Handoff.From) || !validAgentName(m.Handoff.To) || m.Handoff.From == m.Handoff.To || m.Text != HandoffText(m.Handoff.From, m.Handoff.To)):
		return fmt.Errorf("%w: a session is handed from one agent to another", ErrInvalid)
	case m.FromSession != nil && (m.Answers != nil || m.Command != nil || m.Handoff != nil || m.WhoAnswers != nil):
		return fmt.Errorf("%w: a message from another session is an agent's request and nothing else", ErrInvalid)
	case m.FromSession != nil && (strings.TrimSpace(m.FromSession.Session) == "" || chars(m.FromSession.Session) > MaxName || !oneLine(m.FromSession.Session) ||
		!validAgentName(m.FromSession.Agent) || !validRun.MatchString(m.FromSession.Run) || m.FromSession.Hops < 1 || m.FromSession.Hops > MaxHops):
		return fmt.Errorf("%w: a message from another session names its session, agent and run, and is one of at most %d in its exchange", ErrInvalid, MaxHops)
	}
	if m.Followup != nil {
		if err := m.Followup.validate(); err != nil {
			return err
		}
	}
	for _, mention := range m.Mentions {
		if err := mention.validate(); err != nil {
			return err
		}
	}
	return nil
}

// same reports whether two identities are equal.
func (s *SessionIdentity) same(o SessionIdentity) bool {
	return s.Agent == o.Agent && s.Parent == o.Parent && s.Label == o.Label && s.SourceAlert == o.SourceAlert &&
		s.Image == o.Image && slices.Equal(s.Repos, o.Repos) && s.Workdir == o.Workdir && s.Side == o.Side && s.Automated == o.Automated
}

// Listener is the person an addressed thread listens to, and their mention
// the app answered there, by its surface id (a Slack ts). Only an answer to
// a newer mention changes it, so a late answer to an older one does not take
// the thread back.
type Listener struct {
	Person  string `json:"person"`
	Message string `json:"message,omitempty"`
}
