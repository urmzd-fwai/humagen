package client

import (
	"encoding/json"
	"time"
)

// The types in this file mirror the server's JSON answers field for field.
// A field the CLI has no use for keeps its JSON as json.RawMessage, so a
// value read and written again is what the server sent.
// TestTheClientMirrorsEverySessionViewField in internal/httpapi fails when
// the server's session types gain, lose or change a field this file does not.

// Me is the caller as the server knows them (GET /api/v1/me).
type Me struct {
	Principal   Principal `json:"principal"`
	Permissions []string  `json:"permissions"`
	// FirstAdmin says the caller should set the workspace up: an admin of
	// a workspace nobody has set up yet.
	FirstAdmin bool `json:"first_admin"`
	// Handle is how the server names the caller elsewhere, as a session's
	// participants name people.
	Handle                      string    `json:"handle"`
	EmailNotificationsAvailable bool      `json:"email_notifications_available"`
	Ready                       Readiness `json:"ready"`
	// PersonalProject is the caller's own project, and WelcomeAnnouncement
	// the workspace's welcome post, for a person who holds a role.
	PersonalProject     string `json:"personal_project,omitempty"`
	WelcomeAnnouncement string `json:"welcome_announcement,omitempty"`
}

// Principal is who a request acts as.
type Principal struct {
	Subject string `json:"subject"`
	// Tenant is the workspace every read and write is confined to.
	Tenant string `json:"tenant"`
	// Kind is user or machine.
	Kind   string   `json:"kind"`
	Name   string   `json:"name,omitempty"`
	Email  string   `json:"email,omitempty"`
	Roles  []string `json:"roles,omitempty"`
	Scopes []string `json:"scopes,omitempty"`
}

// Readiness says whether the workspace's agents can answer now, and why not.
type Readiness struct {
	OK    bool   `json:"ok"`
	Cause string `json:"cause,omitempty"`
}

// Agent is an agent's latest revision (GET /api/v1/agents), with what the
// listing says of it beside the revision.
type Agent struct {
	Package         json.RawMessage `json:"package,omitempty"`
	Customized      bool            `json:"customized"`
	UpdateAvailable bool            `json:"update_available"`
	Spec            AgentSpec       `json:"spec"`
	Rev             int             `json:"rev"`
	Hash            string          `json:"hash"`
	CreatedAt       time.Time       `json:"created_at"`
	CreatedBy       string          `json:"created_by"`
	CreatedByName   string          `json:"created_by_name,omitempty"`

	// The rest comes from the listing, not the revision.

	// Builtin says the platform provides the agent, so it cannot be edited.
	Builtin bool `json:"-"`
	// Job is coordinator, a platform role, specialist or custom. A picker
	// leaves the platform roles out.
	Job string `json:"-"`
	// Home is the project the agent lives in, "" for the workspace, and
	// EnabledIn the projects that enable it, "~" for the workspace.
	Home      string   `json:"-"`
	EnabledIn []string `json:"-"`
	// Protected says the builder tools may not change the agent.
	Protected bool `json:"-"`
	// Hue is the agent's color, in degrees, and Look how it is drawn when
	// someone chose a look.
	Hue  float64 `json:"-"`
	Look *Look   `json:"-"`
}

// AgentSpec is the part of an agent's definition a client shows. The server
// sends more; this type keeps only these fields.
type AgentSpec struct {
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Model       string   `json:"model"`
	Provider    string   `json:"provider"`
	Tools       []string `json:"tools,omitempty"`
	Effort      string   `json:"effort,omitempty"`
	MaxSteps    int      `json:"max_steps,omitempty"`
	// Approvals are the tools whose every call waits for a person.
	Approvals []string `json:"approvals,omitempty"`
	// Spawn names the agents this agent may call.
	Spawn []string `json:"spawn,omitempty"`
	// TaggedOnly keeps the agent out of messages that do not name it.
	TaggedOnly bool `json:"tagged_only,omitempty"`
}

// AgentMarks are how agents are drawn (GET /api/v1/agent-hues): each agent's
// hue in degrees, and the look of each that has one.
type AgentMarks struct {
	Hues  map[string]float64 `json:"hues"`
	Looks map[string]Look    `json:"looks"`
}

// Look is how an agent is drawn and what it offers, as a person chose it.
type Look struct {
	DisplayName string    `json:"display_name,omitempty"`
	Character   string    `json:"character,omitempty"`
	Shape       string    `json:"shape,omitempty"`
	Face        string    `json:"face,omitempty"`
	Finish      string    `json:"finish,omitempty"`
	Hat         string    `json:"hat,omitempty"`
	Glasses     string    `json:"glasses,omitempty"`
	Headphones  bool      `json:"headphones,omitempty"`
	BowTie      bool      `json:"bow_tie,omitempty"`
	Greeting    string    `json:"greeting,omitempty"`
	Starters    []Starter `json:"starters,omitempty"`
	// ImageURL is where the console's drawn picture of the agent is served.
	ImageURL string `json:"image_url,omitempty"`
}

// Starter is one job an agent offers: a short title and the message it sends.
type Starter struct {
	Title  string `json:"title"`
	Prompt string `json:"prompt"`
}

// SessionOptions are what a person may choose when starting a session
// (GET /api/v1/sessions/options).
type SessionOptions struct {
	// Images are the deployment's default first, then the workspace's own;
	// only a ready one may be chosen.
	Images          []SessionImage `json:"images"`
	ImageRegistries []string       `json:"imageRegistries"`
	// Sandbox is where the images run, Isolated whether each run has an
	// instance of its own, and Terminal whether a person may run commands.
	Sandbox  string   `json:"sandbox"`
	Isolated bool     `json:"isolated"`
	Terminal bool     `json:"terminal"`
	Repos    []string `json:"repos"`
}

// SessionImage is an image a session's tools may run in.
type SessionImage struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Ref     string   `json:"ref"`
	Repos   []string `json:"repos,omitempty"`
	Digest  string   `json:"digest,omitempty"`
	Status  string   `json:"status"`
	Problem string   `json:"problem,omitempty"`
	Warm    bool     `json:"warm"`
	Default bool     `json:"default"`
}

// SessionQuery filters a listing of sessions (GET /api/v1/sessions). Zero
// values filter nothing. Limit is 1 to 200; 0 is the server's 50.
type SessionQuery struct {
	// Roots lists only sessions that are no other session's child, and Mine
	// only those the caller started or takes part in.
	Roots, Mine                           bool
	Status, Agent, Project, Parent, After string
	Limit                                 int
}

// SessionPage is one page of a session listing. Next is the After of the
// following page, "" on the last.
type SessionPage struct {
	Sessions []SessionSummary `json:"sessions"`
	Next     string           `json:"next"`
}

// SessionRead pages a session's messages (GET /api/v1/sessions/{id}). Since is
// a view's Cursor, and reads what came after it; Before is a view's Next,
// and reads the page before it. Both empty read the latest page.
type SessionRead struct {
	Since, Before string
}

// SessionSummary is a session at a glance. Conversation is the summary of
// its thread, the record a session is stored as.
type SessionSummary struct {
	Conversation ThreadSummary `json:"conversation"`
	ID           string        `json:"id"`
	// Agent is the agent the session was started for, and Parent the
	// session it is a child of, or the place it was started from.
	Agent     string    `json:"agent"`
	Parent    string    `json:"parent"`
	Label     string    `json:"label,omitempty"`
	Project   string    `json:"project"`
	Title     string    `json:"title"`
	Status    string    `json:"status"`
	UpdatedAt time.Time `json:"updated_at"`
	// Workdir is the directory on the server's host the session's agents
	// work in, when it was started with one.
	Workdir string `json:"workdir,omitempty"`
}

// ThreadSummary is what a session's runs and record say of it.
type ThreadSummary struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Named     bool      `json:"named"`
	Origin    string    `json:"origin"`
	Project   string    `json:"project,omitempty"`
	Channel   string    `json:"channel"`
	Agents    []string  `json:"agents"`
	People    []string  `json:"people"`
	Turns     int       `json:"turns"`
	Branches  int       `json:"branches"`
	Active    int       `json:"active"`
	Waiting   int       `json:"waiting"`
	Failed    int       `json:"failed"`
	Last      string    `json:"last,omitempty"`
	LastBy    string    `json:"last_by,omitempty"`
	LastAgent bool      `json:"last_agent,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`

	TitleSource string `json:"title_source,omitempty"`
	Visibility  string `json:"visibility"`
	Messages    int    `json:"messages"`
	Source      string `json:"source,omitempty"`
	Joined      bool   `json:"joined,omitempty"`
	// WaitingFor is what waits on a person, WaitingKind approval or
	// question, and WaitingOnYou whether the reader may answer it.
	WaitingFor     string `json:"waiting_for,omitempty"`
	WaitingKind    string `json:"waiting_kind,omitempty"`
	WaitingOnYou   bool   `json:"waiting_on_you"`
	WaitingUnknown bool   `json:"waiting_unknown,omitempty"`
	Failure        string `json:"failure,omitempty"`
}

// SessionView is a session with a page of its messages
// (GET /api/v1/sessions/{id}, and every session write).
type SessionView struct {
	Delivery string `json:"delivery,omitempty"`
	SessionSummary
	Usage    *RunUsage        `json:"usage,omitempty"`
	Voice    *VoiceUsage      `json:"voice,omitempty"`
	Thread   Thread           `json:"thread"`
	Messages []SessionMessage `json:"messages"`
	// Children are the session's child sessions: subagents' work under it.
	Children []SessionSummary `json:"children"`
	Links    []Link           `json:"links"`
	People   []Participant    `json:"people"`
	// Next is the Before of the page of earlier messages, Cursor the Since
	// that reads what comes after this page, and More whether earlier
	// messages are left.
	Next        string         `json:"next,omitempty"`
	Cursor      string         `json:"cursor"`
	More        bool           `json:"more,omitempty"`
	Summary     string         `json:"summary,omitempty"`
	WhoAnswers  *WhoAnswers    `json:"who_answers,omitempty"`
	Coordinator *Coordinator   `json:"coordinator,omitempty"`
	Posted      *SessionPosted `json:"posted,omitempty"`
}

// SessionMessage is one turn of a session: a person's message, or an
// agent's run. Exactly one of Message and Run is set.
type SessionMessage struct {
	ID      string        `json:"id"`
	Session string        `json:"session"`
	Author  SessionAuthor `json:"author"`
	Status  string        `json:"status"`
	Parts   []SessionPart `json:"parts"`
	At      time.Time     `json:"at"`
	Message *Message      `json:"message,omitempty"`
	Run     *Run          `json:"run,omitempty"`
	// Ask is set on a run parked on a question: whether the reader may
	// answer it, and whom it is for.
	Ask             *Ask              `json:"ask,omitempty"`
	Feedback        *SessionFeedback  `json:"feedback,omitempty"`
	FindingFeedback []SessionFeedback `json:"finding_feedback,omitempty"`
}

// SessionAuthor is who wrote a turn: a person or an agent.
type SessionAuthor struct {
	Kind    string `json:"kind"`
	Name    string `json:"name"`
	Version string `json:"version,omitempty"`
	Display string `json:"display,omitempty"`
}

// SessionPart is one part of a turn: text, or a child session.
type SessionPart struct {
	Type    string `json:"type"`
	Text    string `json:"text,omitempty"`
	Session string `json:"session,omitempty"`
	Agent   string `json:"agent,omitempty"`
	Status  string `json:"status,omitempty"`
}

// SessionFeedback is the reader's rating of a turn or of one finding.
type SessionFeedback struct {
	FindingID string `json:"finding_id,omitempty"`
	Rating    string `json:"rating"`
	Reason    string `json:"reason,omitempty"`
	Comment   string `json:"comment,omitempty"`
}

// Thread is the record a session is stored as. A session's ID is its
// thread's.
type Thread struct {
	Session      *SessionIdentity `json:"session,omitempty"`
	ID           string           `json:"id"`
	Project      string           `json:"project"`
	Channel      string           `json:"channel"`
	Title        string           `json:"title,omitempty"`
	TitleSource  string           `json:"title_source,omitempty"`
	Visibility   string           `json:"visibility"`
	Participants []Participant    `json:"participants"`
	// Default is the agent that answers an untagged message, after a
	// handoff the agent it was handed to.
	Default      string          `json:"default,omitempty"`
	Agents       []string        `json:"agents,omitempty"`
	Mode         string          `json:"mode,omitempty"`
	WhoAnswers   string          `json:"who_answers,omitempty"`
	Handoffs     int             `json:"handoffs,omitempty"`
	Surface      json.RawMessage `json:"surface,omitempty"`
	Addressed    bool            `json:"addressed,omitempty"`
	Listening    bool            `json:"listening,omitempty"`
	Listener     json.RawMessage `json:"listener,omitempty"`
	Announcement string          `json:"announcement,omitempty"`
	ReadOnly     bool            `json:"read_only,omitempty"`
	Fork         json.RawMessage `json:"fork,omitempty"`
	Import       json.RawMessage `json:"import,omitempty"`
	Archive      json.RawMessage `json:"archive,omitempty"`
	// Approval is how gated tool calls are approved: nil asks a person.
	Approval  *Approval `json:"approval,omitempty"`
	Version   int       `json:"version"`
	Moves     int       `json:"moves,omitempty"`
	CreatedBy string    `json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// SessionIdentity is what a session was started as: its agent, which never
// changes, and its parent.
type SessionIdentity struct {
	Automated   bool     `json:"automated,omitempty"`
	Agent       string   `json:"agent"`
	Parent      string   `json:"parent"`
	Label       string   `json:"label,omitempty"`
	SourceAlert string   `json:"source_alert,omitempty"`
	Image       string   `json:"image,omitempty"`
	Repos       []string `json:"repos,omitempty"`
	Workdir     string   `json:"workdir,omitempty"`
	Side        bool     `json:"side,omitempty"`
}

// Approval is how a session's gated tool calls are approved, and who chose it.
type Approval struct {
	// Mode is ask or auto.
	Mode  string    `json:"mode"`
	By    string    `json:"by"`
	Roles []string  `json:"roles,omitempty"`
	At    time.Time `json:"at"`
}

// Participant is a person or an agent taking part in a session.
type Participant struct {
	Kind    string    `json:"kind"`
	Name    string    `json:"name"`
	Owner   bool      `json:"owner,omitempty"`
	AddedBy string    `json:"added_by,omitempty"`
	At      time.Time `json:"at"`
}

// Link is a session's link to another session.
type Link struct {
	Target    string    `json:"target"`
	Kind      string    `json:"kind"`
	CreatedAt time.Time `json:"created_at"`
}

// WhoAnswers is who answers a session's messages that tag no agent: agent,
// decide or named.
type WhoAnswers struct {
	Mode    string `json:"mode"`
	Chosen  bool   `json:"chosen"`
	Default string `json:"default"`
	Router  bool   `json:"router"`
}

// Coordinator is the agent that answers a session's untagged messages, and
// where that is set, and the agent the session was handed from, when its
// newest handoff handed it to that agent.
type Coordinator struct {
	Agent    string `json:"agent"`
	From     string `json:"from"`
	Previous string `json:"previous,omitempty"`
}

// VoiceUsage is what voice mode has used in a session.
type VoiceUsage struct {
	HeardMS     int64 `json:"heard_ms"`
	SpokenChars int64 `json:"spoken_chars"`
	Micros      int64 `json:"micros"`
	Calls       int   `json:"calls"`
	Unpriced    int   `json:"unpriced_calls,omitempty"`
}

// SessionPosted is what a message posted from a chat surface did.
type SessionPosted struct {
	OriginDelivery string        `json:"origin_delivery,omitempty"`
	PublicReply    string        `json:"public_reply,omitempty"`
	Message        PostedMessage `json:"message"`
	Runs           []Run         `json:"runs"`
	Notified       []string      `json:"notified"`
	Refused        []Mention     `json:"refused"`
	Rule           string        `json:"rule"`
	Reason         string        `json:"reason,omitempty"`
	Repeated       bool          `json:"repeated,omitempty"`
}

// PostedMessage is a posted message's id and its text as read.
type PostedMessage struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

// Message is a person's turn in a session. It starts no run of its own.
type Message struct {
	Followup    *Followup       `json:"followup,omitempty"`
	Attachments json.RawMessage `json:"attachments,omitempty"`
	ID          string          `json:"id"`
	Thread      string          `json:"thread"`
	Prev        string          `json:"prev,omitempty"`
	// By is the subject of the person who posted it, and Name what they
	// were called then.
	By       string    `json:"by"`
	Name     string    `json:"name"`
	Text     string    `json:"text"`
	Mentions []Mention `json:"mentions"`
	// Answers is set on a message recorded as a question's answer.
	Answers   *AnswerRef `json:"answers,omitempty"`
	Via       string     `json:"via"`
	Spoken    bool       `json:"spoken,omitempty"`
	ForceAsk  bool       `json:"force_ask,omitempty"`
	Heard     bool       `json:"heard,omitempty"`
	EditedAt  *time.Time `json:"edited_at,omitempty"`
	SurfaceID string     `json:"surface_id,omitempty"`
	// Command records a command its writer ran in the session's sandbox,
	// Handoff a handoff, and WhoAnswers a change of who answers. None
	// starts a run.
	Command    *Command          `json:"command,omitempty"`
	Handoff    *Handoff          `json:"handoff,omitempty"`
	WhoAnswers *WhoAnswersChange `json:"who_answers,omitempty"`
	Unanswered string            `json:"unanswered,omitempty"`
	// FromSession is set on a message an agent sent from another session,
	// for the person in By.
	FromSession *FromSession `json:"from_session,omitempty"`
	At          time.Time    `json:"at"`
}

// FromSession is the session, agent and run a message came from, and its
// place in the exchange between agents since a person last posted in it.
type FromSession struct {
	Session string `json:"session"`
	Agent   string `json:"agent"`
	Run     string `json:"run"`
	Hops    int    `json:"hops"`
}

// Followup is what a message posted while agents worked does to that work:
// queue, replace or stop.
type Followup struct {
	Outcome string   `json:"outcome"`
	Reason  string   `json:"reason"`
	Waiting []string `json:"waiting"`
	Handled bool     `json:"handled,omitempty"`
}

// Mention is one tag in a message.
type Mention struct {
	Kind    string `json:"kind"`
	Name    string `json:"name"`
	Run     string `json:"run,omitempty"`
	Refused string `json:"refused,omitempty"`
}

// AnswerRef names the question a message answers: a run, and the id of the
// question it is parked on.
type AnswerRef struct {
	Run      string `json:"run"`
	Question string `json:"question"`
}

// Command is a command a person ran in a session's sandbox, and how it came out.
type Command struct {
	Command    string `json:"command"`
	ExitCode   int    `json:"exit_code"`
	TimedOut   bool   `json:"timed_out,omitempty"`
	Output     string `json:"output"`
	Truncated  bool   `json:"truncated,omitempty"`
	DurationMS int64  `json:"duration_ms"`
}

// Handoff is a session handed from one agent to another.
type Handoff struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// WhoAnswersChange is who answered a session's untagged messages before a
// person changed it, and after.
type WhoAnswersChange struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// Run is one agent execution: an agent's turn in a session, or a call one
// agent made to another.
type Run struct {
	RetryOf   string          `json:"retry_of,omitempty"`
	Report    json.RawMessage `json:"report,omitempty"`
	Citations json.RawMessage `json:"citations"`
	ID        string          `json:"id"`
	TagID     string          `json:"tag_id"`
	Tenant    string          `json:"tenant"`
	Agent     string          `json:"agent"`
	Rev       int             `json:"rev"`
	Origin    string          `json:"origin"`
	Text      string          `json:"text"`
	Input     json.RawMessage `json:"input,omitempty"`
	Actor     json.RawMessage `json:"actor,omitzero"`
	// Root, Parent, Depth and Mode are the call the run was started with:
	// Mode is subagent, handoff or delegate, and empty on a root.
	Root        string          `json:"root"`
	Parent      string          `json:"parent,omitempty"`
	Depth       int             `json:"depth"`
	Mode        string          `json:"mode,omitempty"`
	CallID      string          `json:"call_id,omitempty"`
	Lifecycle   string          `json:"lifecycle,omitempty"`
	Schedule    string          `json:"schedule,omitempty"`
	Thread      string          `json:"thread"`
	Prev        string          `json:"prev,omitempty"`
	Picked      string          `json:"picked,omitempty"`
	Routed      string          `json:"routed,omitempty"`
	Project     string          `json:"project,omitempty"`
	Within      []string        `json:"within,omitempty"`
	Client      string          `json:"client,omitempty"`
	Channel     string          `json:"channel,omitempty"`
	Message     string          `json:"message,omitempty"`
	ForceAsk    bool            `json:"force_ask,omitempty"`
	RequestedBy string          `json:"requested_by,omitempty"`
	Review      json.RawMessage `json:"review,omitempty"`
	// Lease, Granted and Spent are micro-USD.
	Lease   int64     `json:"lease"`
	Granted int64     `json:"granted"`
	Spent   int64     `json:"spent"`
	Usage   *RunUsage `json:"usage,omitempty"`
	Calls   int       `json:"calls"`
	// Status is queued, running, parked, completed, failed or stopped.
	Status     string          `json:"status"`
	Assistance string          `json:"assistance,omitempty"`
	Answer     string          `json:"answer,omitempty"`
	Forced     bool            `json:"forced,omitempty"`
	Output     json.RawMessage `json:"output,omitempty"`
	Outcome    json.RawMessage `json:"outcome,omitempty"`
	Sandbox    json.RawMessage `json:"sandbox,omitempty"`
	Memory     json.RawMessage `json:"memory,omitempty"`
	Repos      json.RawMessage `json:"repos,omitempty"`
	// NeedsConnection are the connections the run needed and its person
	// had not made.
	NeedsConnection json.RawMessage `json:"needs_connection,omitempty"`
	Error           string          `json:"error,omitempty"`
	Reason          string          `json:"reason,omitempty"`
	// Question is what a parked run waits on a person for, and Questions
	// every one when it waits on more than one.
	Question        *Question  `json:"question,omitempty"`
	Questions       []Question `json:"questions,omitempty"`
	Cause           string     `json:"cause,omitempty"`
	Stopping        bool       `json:"stopping,omitempty"`
	StopRequestedAt time.Time  `json:"stop_requested_at,omitzero"`
	Finishing       bool       `json:"finishing,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

// Waits is every question the run waits on: Questions, or else Question.
func (r Run) Waits() []Question {
	if len(r.Questions) > 0 {
		return r.Questions
	}
	if r.Question != nil {
		return []Question{*r.Question}
	}
	return nil
}

// Question is what a parked run waits on a person for: an approval of a
// tool call, a choice among Options, or a reply. Answer it with its run's
// ID and its own ID (Client.Answer).
type Question struct {
	ID           string          `json:"id"`
	Kind         string          `json:"kind"`
	Agent        string          `json:"agent,omitempty"`
	Prompt       string          `json:"prompt"`
	Options      []string        `json:"options,omitempty"`
	Tool         *QuestionTool   `json:"tool,omitempty"`
	AskedOf      string          `json:"asked_of,omitempty"`
	Approvers    []string        `json:"approvers,omitempty"`
	SelfApproval bool            `json:"self_approval,omitempty"`
	ExpiresAt    time.Time       `json:"expires_at,omitzero"`
	Default      json.RawMessage `json:"default,omitempty"`
	At           time.Time       `json:"at,omitzero"`
	ChildRunID   string          `json:"child_run_id,omitempty"`
	Hold         json.RawMessage `json:"hold,omitempty"`
}

// QuestionTool is the tool call an approval asks about.
type QuestionTool struct {
	Name          string          `json:"name"`
	CallID        string          `json:"call_id"`
	Arguments     json.RawMessage `json:"arguments,omitempty"`
	Schema        json.RawMessage `json:"schema,omitempty"`
	ActsForPerson bool            `json:"acts_for_person,omitempty"`
}

// Ask is a question a run waits on, as the reader stands to it.
type Ask struct {
	// Question is the question's ID, as Run.Question.ID says it.
	Question string `json:"question"`
	// Yours says the reader may answer it.
	Yours    bool   `json:"yours"`
	For      string `json:"for"`
	OwnersOf string `json:"owners_of,omitempty"`
	Topic    string `json:"topic,omitempty"`
	Person   string `json:"person,omitempty"`
}

// RunUsage is what a run spent, split by who spent it.
type RunUsage struct {
	Own      Usage         `json:"own"`
	Children Usage         `json:"children,omitzero"`
	Total    Usage         `json:"total"`
	Context  *ContextUsage `json:"context,omitempty"`
}

// Usage is what some model calls cost, summed.
type Usage struct {
	ModelCalls         int            `json:"model_calls,omitempty"`
	Requests           int            `json:"requests,omitempty"`
	PromptTokens       int            `json:"prompt_tokens,omitempty"`
	CachedPromptTokens int            `json:"cached_prompt_tokens,omitempty"`
	CacheWriteTokens   int            `json:"cache_write_tokens,omitempty"`
	CompletionTokens   int            `json:"completion_tokens,omitempty"`
	ServerToolUses     map[string]int `json:"server_tool_uses,omitempty"`
	Cost               *Cost          `json:"cost,omitempty"`
	OtherCosts         []Cost         `json:"other_costs,omitempty"`
	UnpricedCalls      int            `json:"unpriced_calls,omitempty"`
}

// IsZero reports whether nothing was counted.
func (u Usage) IsZero() bool {
	return u.ModelCalls == 0 && u.Requests == 0 && u.PromptTokens == 0 && u.CompletionTokens == 0 &&
		u.CachedPromptTokens == 0 && u.CacheWriteTokens == 0 && u.Cost == nil && len(u.OtherCosts) == 0 &&
		u.UnpricedCalls == 0 && len(u.ServerToolUses) == 0
}

// Cost is an amount in micro-units of Currency.
type Cost struct {
	Micros   int64  `json:"micros"`
	Currency string `json:"currency"`
	AsOf     string `json:"as_of,omitempty"`
}

// ContextUsage is how full a run's context was at its latest model call.
type ContextUsage struct {
	Model  string `json:"model,omitempty"`
	Window int    `json:"window,omitempty"`
	Tokens int    `json:"tokens,omitempty"`
}

// SessionInput starts a session (POST /api/v1/sessions). Agent "" lets the
// workspace choose who answers. Parent, a session's ID, starts a child
// session under it.
type SessionInput struct {
	Uploads []Upload `json:"uploads,omitempty"`
	Text    string   `json:"text"`
	Agent   string   `json:"agent,omitempty"`
	Parent  string   `json:"parent,omitempty"`
	Label   string   `json:"label,omitempty"`
	Fresh   bool     `json:"fresh,omitempty"`
	Project string   `json:"project,omitempty"`
	// Image and Repos are chosen from SessionOptions.
	Image string   `json:"image,omitempty"`
	Repos []string `json:"repos,omitempty"`
	// Command runs Text, "!" and a command, in the session's sandbox
	// instead of asking an agent.
	Command bool `json:"command,omitempty"`
	// ForceAsk asks a person to approve every gated tool call of the first
	// message's runs.
	ForceAsk bool `json:"force_ask,omitempty"`
	// Workdir is a directory on the server's host for the session's agents
	// to work in, as an absolute path: the CLI sends the directory it runs
	// in. Only a local server takes one (StatusError 400 otherwise). A
	// child session left without one works in its parent's.
	Workdir string `json:"workdir,omitempty"`
}

// MessageInput posts a message in a session (POST /api/v1/sessions/{id}/messages).
// Agent names the agent to answer it; with Fresh, a new child session of that
// agent answers, under Label. Answers records the message as the reply to a
// question.
type MessageInput struct {
	Uploads  []Upload   `json:"uploads,omitempty"`
	Text     string     `json:"text"`
	After    string     `json:"after,omitempty"`
	Answers  *AnswerRef `json:"answers,omitempty"`
	ForceAsk bool       `json:"force_ask,omitempty"`
	Command  bool       `json:"command,omitempty"`
	Agent    string     `json:"agent,omitempty"`
	Fresh    bool       `json:"fresh,omitempty"`
	Label    string     `json:"label,omitempty"`
}

// Upload is a file sent with a message: its bytes, or a saved file.
type Upload struct {
	Name  string           `json:"name"`
	Data  []byte           `json:"data,omitempty"`
	Kind  string           `json:"kind,omitempty"`
	Saved *SavedAttachment `json:"saved,omitempty"`
}

// SavedAttachment names a saved file: a version of a drive file, or a share.
type SavedAttachment struct {
	Scope   string `json:"scope,omitempty"`
	Project string `json:"project,omitempty"`
	File    string `json:"file,omitempty"`
	Version int64  `json:"version,omitempty"`
	Share   string `json:"share,omitempty"`
}

// Answer answers a question a run waits on. Action is approve or deny for
// an approval, choose (with Choice) for a choice, and reply (with Text) for
// a reply. Arguments, on an approval, replace the tool call's arguments.
type Answer struct {
	Action    string          `json:"action"`
	Note      string          `json:"note,omitempty"`
	Choice    string          `json:"choice,omitempty"`
	Text      string          `json:"text,omitempty"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
}

// SessionEvent is one event of a session's stream. Kind is session (View
// is the session as it now stands), session-reset (View replaces every run
// event received before it), or run (Run is one event of a run in the
// session or its children, as the run event API sends it). ID is the
// stream's cursor: pass the last one to Watch to resume after it.
type SessionEvent struct {
	Kind string
	ID   string
	View *SessionView
	Run  json.RawMessage
}
