// Package platform assembles the system: orchestration's connector registry, bus,
// egress and durable runtime, the cron trigger, and this repo's run index and
// call path.
//
//	trigger or API  →  Invoke  →  runtime  →  bus  →  egress  →  sinks
//	                     ↓                     ↓
//	                 run index  ←──────────  observer
//
// Read New top to bottom and you have read how the platform fits together.
package platform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/urmzd/humagen/internal/deploynames"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/urmzd/humagen-sdk/durable"
	"github.com/urmzd/humagen-sdk/durable/ledger"
	dqueue "github.com/urmzd/humagen-sdk/durable/queue"
	drun "github.com/urmzd/humagen-sdk/durable/run"
	"github.com/urmzd/humagen-sdk/durable/worker"
	"github.com/urmzd/humagen-sdk/orchestration/attachment/resolve"
	filesblob "github.com/urmzd/humagen-sdk/orchestration/blob"
	"github.com/urmzd/humagen-sdk/orchestration/bus"
	"github.com/urmzd/humagen-sdk/orchestration/connector"
	"github.com/urmzd/humagen-sdk/orchestration/connectors/cron"
	"github.com/urmzd/humagen-sdk/orchestration/egress"
	"github.com/urmzd/humagen-sdk/orchestration/event"
	"github.com/urmzd/humagen-sdk/orchestration/isolation"
	"github.com/urmzd/humagen-sdk/orchestration/runtime"
	"github.com/urmzd/humagen-sdk/orchestration/session"
	"github.com/urmzd/humagen-sdk/orchestration/turn"
	"github.com/urmzd/humagen-sdk/orchestration/turn/native"
	"github.com/urmzd/humagen-sdk/orchestration/turn/sandbox"
	"github.com/urmzd/humagen-sdk/sandbox/controlplane"
	"github.com/urmzd/humagen-sdk/sandbox/metrics"
	"github.com/urmzd/humagen-sdk/sandbox/node/inproc"
	"github.com/urmzd/humagen-sdk/sandbox/tool"
	"github.com/urmzd/humagen-sdk/sandbox/workspace"
	"github.com/urmzd/humagen/internal/a2apeer"
	"github.com/urmzd/humagen/internal/dataguard"
	"github.com/urmzd/humagen/internal/egressscope"
	"github.com/urmzd/humagen/pkg/credref"
	"github.com/urmzd/humagen/pkg/spec"
	"github.com/urmzd/humagen/pkg/toolprovider"

	"github.com/urmzd/humagen/internal/telemetry"
	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/internal/wire/sessionstate"
	"github.com/urmzd/humagen/pkg/accounts"
	"github.com/urmzd/humagen/pkg/agentcolors"
	"github.com/urmzd/humagen/pkg/agentlooks"
	"github.com/urmzd/humagen/pkg/alerts"
	"github.com/urmzd/humagen/pkg/appstate"
	"github.com/urmzd/humagen/pkg/artifacts"
	"github.com/urmzd/humagen/pkg/audit"
	"github.com/urmzd/humagen/pkg/auditrefs"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/background"
	"github.com/urmzd/humagen/pkg/blob"
	"github.com/urmzd/humagen/pkg/call"
	"github.com/urmzd/humagen/pkg/callpolicy"
	"github.com/urmzd/humagen/pkg/catalog"
	"github.com/urmzd/humagen/pkg/checkouts"
	"github.com/urmzd/humagen/pkg/clients"
	"github.com/urmzd/humagen/pkg/connectionauth"
	"github.com/urmzd/humagen/pkg/contextflags"
	"github.com/urmzd/humagen/pkg/corpora"
	"github.com/urmzd/humagen/pkg/credentials"
	"github.com/urmzd/humagen/pkg/drive"
	"github.com/urmzd/humagen/pkg/egressguard"
	"github.com/urmzd/humagen/pkg/evals"
	"github.com/urmzd/humagen/pkg/feedback"
	"github.com/urmzd/humagen/pkg/githubinstall"
	"github.com/urmzd/humagen/pkg/images"
	"github.com/urmzd/humagen/pkg/inbox"
	"github.com/urmzd/humagen/pkg/integrations/github"
	"github.com/urmzd/humagen/pkg/integrations/slack"
	"github.com/urmzd/humagen/pkg/join"
	"github.com/urmzd/humagen/pkg/journal"
	"github.com/urmzd/humagen/pkg/knowledge"
	"github.com/urmzd/humagen/pkg/leader"
	"github.com/urmzd/humagen/pkg/library"
	"github.com/urmzd/humagen/pkg/locks"
	"github.com/urmzd/humagen/pkg/marks"
	"github.com/urmzd/humagen/pkg/memory"
	"github.com/urmzd/humagen/pkg/notifications"
	"github.com/urmzd/humagen/pkg/operations"
	"github.com/urmzd/humagen/pkg/people"
	"github.com/urmzd/humagen/pkg/personctx"
	"github.com/urmzd/humagen/pkg/policy"
	"github.com/urmzd/humagen/pkg/prefs"
	"github.com/urmzd/humagen/pkg/projectforks"
	"github.com/urmzd/humagen/pkg/projects"
	"github.com/urmzd/humagen/pkg/readaudit"
	"github.com/urmzd/humagen/pkg/reposettings"
	"github.com/urmzd/humagen/pkg/rooms"
	"github.com/urmzd/humagen/pkg/runs"
	"github.com/urmzd/humagen/pkg/scratchpads"
	"github.com/urmzd/humagen/pkg/sessionlinks"
	"github.com/urmzd/humagen/pkg/sourcelinks"
	"github.com/urmzd/humagen/pkg/speech"
	"github.com/urmzd/humagen/pkg/state"
	"github.com/urmzd/humagen/pkg/threads"
	"github.com/urmzd/humagen/pkg/usage"
	"github.com/urmzd/humagen/pkg/webtools"
)

// ErrForbidden reports a call the caller's agent spec does not allow.
var ErrForbidden = errors.New("platform: forbidden")

// Config is what a running platform needs. Nothing here reads the environment,
// so a test can build a second platform in the same process.
type Config struct {
	// RequirePrimaryPerson checks the durable sign-in before releasing personal credentials.
	RequirePrimaryPerson bool
	// SessionAccess holds the configured application read policy by tenant.
	SessionAccess  map[string]*spec.SessionAccess
	A2APeers       map[string]spec.A2APeer
	A2ACredentials credref.Resolver
	// PublicURL is the configured canonical console URL for trusted backlinks.
	// It is not an input accepted from an agent or webhook.
	PublicURL string
	// GitHubLinks is whether what the platform posts on GitHub may link to
	// the console at PublicURL: a comment's or a review's session, and a
	// fix pull request's source session and alert. The server decides it
	// from its configuration (spec.GitHubLinksPublished). False links
	// nothing.
	GitHubLinks bool
	// Rooms is how conversations with many viewers are read and how fast
	// runs are admitted into them (pkg/rooms). Zero fields are its defaults.
	Rooms rooms.Config
	// RoomCounters keeps the room gate's counts. Nil is
	// Backends.RoomCounters, or in memory without them.
	RoomCounters rooms.Counters
	// Checkouts bound a session's repositories in its runs' instances:
	// the commits this host keeps, its downloads at once, the size of one
	// repository and of a run's, and how long they take. Zero fields are
	// pkg/checkouts' defaults.
	Checkouts checkouts.Limits
	// ProjectTemplates replaces the embedded file-defined catalog when non-nil.
	ProjectTemplates []projects.Template
	// Email is a configured relay and explicit tenant/subject recipient mapping. Nil disables email.
	Email *EmailConfig
	// Wording is each workspace's product name and the welcome and email
	// text its branding replaces. Nil is Humagen's own.
	Wording func(tenant string) Wording
	// EntryAgent names the workspace's entry agent, which owns each root
	// session that names nobody (entry.go). Empty is BuiltinEntry.
	EntryAgent string

	// AssignmentSources overrides the native resident source cursor for an embedding boundary. Nil uses this platform.
	AssignmentSources operations.SourceChanges
	// SourceDependencies optionally projects authoritative extra-store origin references.
	SourceDependencies SourceDependencyReader

	// Backends are where everything the platform keeps is kept. The zero
	// value is in memory, lost with the process. OpenPostgres fills it from
	// one database.
	Backends Backends
	// Connections seats connectors the embedding program built itself, after
	// the registry exists. Clients created through CreateClient need none.
	Connections func(wire.AgentStore) ([]Connection, error)
	// Clients keeps client records, and Secrets the secret values written for
	// them. Nil means on Backends.State, or in memory without one. Enabled
	// clients already in the store are started by New.
	Clients clients.Store
	Secrets clients.Secrets
	// ConnectionAuth configures encrypted, person-scoped service authorizations.
	ConnectionAuth *connectionauth.Config
	GitHubInstall  *githubinstall.Config
	// ConnectionCheckHTTP overrides native credential verification transport.
	// Nil uses public HTTPS with redirects refused; supplied clients are trusted.
	ConnectionCheckHTTP *http.Client
	// Env reads the process's environment for an "env:NAME" secret reference.
	// Nil resolves none.
	Env func(name string) (string, bool)
	// SecretRefs is which environment variables each tenant's clients may
	// reference, by tenant. The environment belongs to the whole process, so
	// this is the tenant boundary on it: a name is read for a tenant only if
	// it is listed here for that tenant. It is the server's configuration and
	// nothing in the API can change it. A tenant with no entry may reference
	// nothing, and can still write its secrets as values.
	SecretRefs map[string][]string
	// CredentialRefs is which references each tenant's people may give for
	// their own tool credentials, by tenant: each entry is how a reference
	// starts, naming the person whose it is ("op://People/{subject}/",
	// "keychain:humagen-people-{subject}/", "env:HUMAGEN_PERSON_{subject}_"), and
	// a person may give only their own (credentials.CheckStarts, Owns). A
	// reference is read with this process's own access (its environment,
	// its keychain, the 1Password account it signed in to), so this is the
	// server's configuration and nothing in the API can change it. A tenant
	// with no entry may reference nothing.
	CredentialRefs map[string][]string
	// CredentialValues is the tenants whose people may store a credential's
	// value with humagen, kept in Secrets as a client's secret is. Everyone
	// else may only reference one.
	CredentialValues map[string]bool
	// InboxRetention is how long each tenant's inbox keeps what was settled
	// for everyone before it is dropped, by tenant, as its Platform document
	// sets workspace.inbox_retention. A tenant with no entry keeps it
	// inbox.DefaultRetention, and none keeps it less than
	// inbox.MinRetention.
	InboxRetention map[string]time.Duration
	// AuditRecords is how many records each tenant's audit log keeps, and
	// ReadAuditRecords its read audit: the System document's audit block.
	// Zero keeps audit.DefaultMaxRecords and readaudit.DefaultMaxRecords.
	// A log at its cap first removes records older than InboxRetention.
	AuditRecords, ReadAuditRecords int
	ShardAuditCounts               bool
	// Retention is when each tenant's sessions nobody touched are archived
	// or deleted, and how long a session's runs stay in the run index, by
	// tenant, as its Platform document sets workspace.retention. A tenant
	// with no entry, and a part an entry leaves out, keeps everything.
	Retention map[string]spec.Retention
	// LedgerRetention is how long the run ledger keeps a run after it
	// ended, as execution.ledger_retention sets it. Zero keeps every run,
	// and so does a ledger that cannot drop runs (memory).
	LedgerRetention time.Duration
	// MentionKinds are the mention kinds each tenant's Platform document
	// declares besides the built-in ones, by tenant, as
	// workspace.mention_kinds sets them. The file owns them: nothing in the
	// API changes them.
	MentionKinds map[string][]MentionKind
	// WorkspaceLimits is how much each tenant holds, by tenant, as its
	// Platform document sets workspace.limits. A tenant with no entry, and a
	// limit an entry leaves out, has the default (WorkspaceLimits).
	WorkspaceLimits map[string]spec.Limits
	// SlackAPI and GitHubAPI build the API a client writes through from its
	// token. Nil means the real one over HTTP.
	SlackAPI func(token string) slack.API
	// SlackWebAPI is the root of Slack's Web API that linking an agent's own
	// Slack app asks who a bot token is. Empty means https://slack.com/api.
	SlackWebAPI string
	GitHubAPI   func(token string) github.API
	// PersonalHTTP is the client a person's own tool servers are reached
	// through. Nil means the default client over HTTP.
	PersonalHTTP *http.Client
	// ClientInterval coalesces a client's edits to its surface. Zero means
	// the connector's default.
	ClientInterval time.Duration
	// ClientHTTP is the HTTP client a client's connector reaches Slack or
	// GitHub through, under its credentials and its egress guard. Nil means
	// the default client.
	ClientHTTP *http.Client
	// EgressPolicy bounds what a client does after its surface refuses a
	// write: backoff, rate-limit pauses and the circuit breaker
	// (pkg/egressguard). Zero fields take the package's defaults.
	EgressPolicy egressguard.Policy
	// Workspace is the directory agents write artifacts under. Empty takes a
	// directory under the user's cache.
	Workspace string
	// Sandbox is where a run's tools execute: each turn's file tools,
	// shell and stdio MCP servers in an instance its Leaser starts for
	// that run (RFC 0004). The zero value is unisolated: tools run on this
	// host as they always did, the shell is refused, and New says so.
	Sandbox isolation.Sandbox
	// IsolatedWorkingFiles opts isolated workers into the versioned file
	// transport. It requires a compatible image and shared persistence.
	IsolatedWorkingFiles bool
	// MemorySearchCache is how many bytes of searched memory and files
	// content this process keeps (drive.WithSearchCache). Zero is
	// drive.DefaultSearchCache.
	MemorySearchCache int64
	// SandboxContained says a command in one of Sandbox's instances cannot
	// reach this host, as with the docker sandbox. Only then may a person
	// run a command of their own in a conversation's sandbox
	// (person_command.go). The zero value refuses.
	SandboxContained bool
	// HostWorkdirs lets a session name a directory on this host for its
	// agents to work in (workdir.go): set only on a server that listens on
	// a loopback address, by -host-workdirs. The zero value refuses.
	HostWorkdirs bool
	// SandboxOnHost says Sandbox runs tools as processes of this host, as
	// the local and unisolated sandboxes do, so they can work in a
	// directory of it. A session's workdir is refused without it.
	SandboxOnHost bool
	// SandboxImages lets workspaces add images of their own for sessions
	// to run in (images.go). Nil: every session runs Sandbox's own image.
	SandboxImages *ImageConfig
	// Blobs holds the bytes of published files. Nil means a disk store in
	// the workspace directory.
	Blobs blob.Store
	// Embedder gives knowledge passages vectors for hybrid search, filled in
	// the background while Run runs. Nil keeps search lexical.
	Embedder *dataguard.Embedding
	// UnprotectedEmbedder is available only when the deployment permits unguarded model access.
	UnprotectedEmbedder   knowledge.Embedder
	RequireEmbeddingGuard bool
	// Speech transcribes voice notes when a message arrives, before the run
	// it starts (TranscribeVoiceNotes). Nil transcribes nothing.
	Speech speech.Transcriber
	// BlockVoiceEgress disables audio and speech providers until the guard supports local recognition.
	BlockVoiceEgress bool
	// VoiceBuild builds a workspace's voice provider from its kind. Nil is
	// speech.New: groq or openai.
	VoiceBuild VoiceBuild
	// Live is the deployment's realtime voice provider and its bounds, for
	// live voice in a console session. The zero value is off.
	Live Live
	// Connectors are the catalog connectors the Platform documents declare.
	// The store's connectors become exactly these at start.
	Connectors []CatalogConnector
	// Bus carries every run's events. Nil means in memory, for one process.
	Bus bus.Bus
	// Limits bounds every tree of calls.
	Limits call.Limits
	// Concurrency is how many runs execute at once. Zero means
	// defaultConcurrency.
	Concurrency int
	// ScheduleCatchUp is how far back a process that becomes the leader
	// fires the schedule occurrences that fell due while no process led,
	// each once (scheduleClock). Zero fires none of them and keeps no
	// cursor, as a process did before the clock kept one.
	ScheduleCatchUp time.Duration
	// MaintenanceWorkers is how many workspaces the leader's pass of
	// workspace maintenance maintains at once (maintenance.workers). Zero
	// means spec.DefaultMaintenanceWorkers.
	MaintenanceWorkers int
	// Role is which parts of the platform this process runs: all of them
	// (the default), the API only, or the turns only. A role other than all
	// shares the run queue with other processes, so it needs Backends'
	// ledger and queue.
	Role ProcessRole
	// Leader elects the one process that runs the work done once per
	// deployment (Process). Nil leads always, which is right for one
	// process.
	Leader leader.Elector
	// StopGrace is how long a run asked to stop is given to wrap up before
	// its turn is cancelled. Zero means the runtime's default, ten seconds.
	StopGrace time.Duration
	// Stops replaces how a run is asked to stop. Nil means the runtime.
	// For tests only: it exists to test a deployment whose runtime cannot
	// interrupt a run, and a server never sets it.
	Stops func(context.Context, runtime.StopRequest) error
	// Backoff replaces how long a failed attempt waits before it is tried
	// again. Nil means anchor's, which doubles from a quarter second. For
	// tests only: it lets a test fail a run through all its attempts quickly.
	Backoff func(attempt int) time.Duration
	// QuestionTTL is how long a question a run parks on waits for an answer
	// before its default applies. Zero means the runtime's, a day.
	QuestionTTL time.Duration
	// OfflineHooks lets housekeeping run on the offline provider. It exists
	// for tests: an offline answer is a notice, not a title or a fact.
	OfflineHooks bool
	// ConfiguredModelsOnly holds agents to the providers someone set up:
	// those the deployment declares (Ext.Providers) and each workspace's
	// own (ModelProviders). The runtime's own offline, anthropic and openai
	// are refused, so nothing runs on a stand-in or on a key nobody chose
	// for it. The server sets it; a test that scripts the offline provider
	// leaves it off.
	ConfiguredModelsOnly bool
	// ModelKinds builds the providers workspaces set up. With Build nil no
	// workspace provider can run.
	ModelKinds ModelKinds
	// ProtectedChat accepts the trusted chat registry for this deployment.
	ProtectedChat *ProtectedChat
	// ShipBuiltins gives every workspace the platform's agents, each on the
	// model chain it ships with (BuiltinChain). The server sets it.
	ShipBuiltins bool
	// TestBuiltinProvider and TestBuiltinModel ship the platform's agents on
	// one model instead, such as the offline one a test scripts. For tests
	// only: nothing in the server sets them.
	TestBuiltinProvider, TestBuiltinModel string
	// DeclaredKinds is the kind of each provider the deployment declares,
	// by name, so the console can show its logo. A name with none is plain.
	DeclaredKinds map[string]string
	// AgentOptions are passed to every agent the sandbox builds. A test
	// uses them to script a model.
	AgentOptions []native.Option
	AgentTracing *telemetry.Agents
	// Runtime, when set, runs every turn in place of the native one, inside
	// the same sandbox sandbox. It brings its own models and tools: the
	// native options above do not reach it. Nil runs the native turn.
	Runtime turn.Runtime
	Log     *slog.Logger
	// Now is the clock. Nil means time.Now.
	Now func() time.Time
	// Router, when set, asks a workspace's agents whether to take a message
	// that names none (pkg/join), in place of the model the workspace's
	// settings name. A nil Asker for a workspace asks nobody there.
	Router func(tenant string) join.Asker
	// Titler, when set, names a workspace's sessions in place of the small
	// model of the session agent's provider (session_titles.go). A nil
	// Titler for a session leaves its placeholder title.
	Titler func(tenant, agent string) Titler
	// EventGroupOptions are added to every system event group's handler
	// (system_event_groups.go). A test shortens the backoff with them; a
	// server leaves them out.
	EventGroupOptions []bus.HandleOption
	// FoldWait is how long one try of a system event group's handler waits
	// for the run index to reach its event (untilFolded). Zero is
	// defaultFoldWait; a negative value does not wait. A test shortens it; a
	// server leaves it out.
	FoldWait time.Duration
	// EventPartitions is how many parts each tenant's run events are folded
	// in, by run, as execution.event_partitions sets it (event_partitions.go).
	// Every process on one bus must have the same. Zero is one.
	EventPartitions int
	// Ext is what a program built on humagen adds: model providers, tool
	// sources and MCP tool providers. The zero value adds nothing.
	Ext Extensions
	// Policy is the workspace's policy, which says what a person holds by
	// their subject alone. It decides what the person a client's own
	// connector maps a Slack user to may do, as a principal's policy does
	// for a caller of the API: nobody signed in, so the roles it grants
	// their subject are all that is known of them. Nil is the built-in
	// policy, which grants nobody anything by subject.
	Policy *auth.Policy
}

// Platform is the assembled system.
type Platform struct {
	relayReceipts *state.Table[relayReceipt]
	relayWork     sync.WaitGroup
	relaySlots    chan struct{}
	// liveOpen counts each workspace's live voice conversations open in
	// this process (voice_live.go).
	liveOpen liveCount
	// fileAgents is the agents the platform file (or an -agent flag)
	// declares in this process, by workspace and name (DeclareFileAgent).
	fileAgents sync.Map
	// builtinsRead is when a read of each workspace's agents last made sure
	// of its built-in agents (EnsureBuiltinsOnRead).
	builtinsRead builtinChecks
	// systemTools is the registry's own tools and how its API operations
	// reach the routes (systemtools.go).
	systemTools systemRegistry
	// renamedProviders notes, once per workspace and name, a stored model
	// provider name read as the name it was renamed to (readProvider).
	renamedProviders sync.Map
	// unknownTurns notes, once per conversation, that a turn before one
	// could not be read (completionPersonData).
	unknownTurns     sync.Map
	vaultRows        state.Store
	surfaceRecords   *surfaceRecords
	ConnectionAuth   *connectionauth.Manager
	GitHubInstall    *githubinstall.Manager
	connectionHealth *state.Table[connectionObservation]
	// deliveryFailures keeps the run messages a surface refused for good
	// (egress_guard.go).
	deliveryFailures *state.Table[deliveryFailure]
	memoryFailures   *egressguard.MemoryFailures
	// egressPauses keeps each client's rate-limit pause where every
	// replica's guard reads it (egress_guard.go).
	egressPauses *state.Table[egressguard.Pause]
	// reactionOwners keeps which delivery added each of a GitHub App's
	// status reactions (pkg/integrations/github/reactions.go).
	reactionOwners reactionOwners
	// linkPrompts remembers who was told how to link an account, in which
	// conversation (link_prompts.go), and notes counts the notes being
	// posted on GitHub.
	linkPrompts *state.Table[linkPrompt]
	// histories keeps each conversation's summary of its oldest turns
	// (history_summary.go).
	histories   *state.Table[historyRecord]
	promptSweep promptSweeper
	notes       sync.WaitGroup
	// pullReviews keeps automatic review's count and pause per pull request.
	pullReviews *state.Table[PullReview]
	// approvalClaims is where one approval of each commit is claimed, in
	// the store every replica shares (pkg/integrations/github).
	approvalClaims state.Store
	agentMail      *state.Table[agentMailbox]
	// sessionMessages caps what one run sends to other sessions
	// (message_session.go).
	sessionMessages *state.Table[messageSessionLog]
	Sessions        session.Store
	// Rooms holds the conversations followed on this server (pkg/rooms).
	Rooms    *rooms.Hub
	roomGate *rooms.Gate
	files    filesblob.Store
	// GoodAsks are the asks each agent answered well, which routing
	// searches beside its prompt (pkg/goodasks).
	GoodAsks goodAsksStore
	// entry is the entry agent's spawn list per workspace, and picks what
	// each of its picks came to (entry.go).
	entry entrySpawns
	picks *state.Table[pickRecord]
	// storeMu holds one store install or removal at a time, and storeNames
	// is each store agent's package, worked out once (agent_store.go).
	storeMu    sync.Mutex
	storeOnce  sync.Once
	storeNames map[string]storeListing
	// audiences is the latest audience of each surface root (surface_sessions.go).
	audiences *state.Table[SessionAudience]
	// contexts are get_context's resolvers by place scheme (context.go).
	contexts contextResolvers
	// deliveries is where each surface root answers (messages.go).
	deliveries *state.Table[rootDelivery]
	// health is the last health report and each component's recent checks.
	health healthBook
	// imageChecks are the image checks under way in this process
	// (images.go).
	imageChecks imageChecks

	a2a                    *a2apeer.Client
	cfg                    Config
	log                    *slog.Logger
	unreadSkills           unreadSkills
	role                   ProcessRole
	lead                   leadership
	now                    func() time.Time
	grounding              sourceGrounding
	sourceDependencyMu     sync.RWMutex
	sourceDependencyReader SourceDependencyReader

	// Agents keeps agent definitions. Read them through Catalog.
	Agents    wire.AgentStore
	Runs      *runs.Index
	Schedules *Schedules
	Journal   *journal.Journal
	Alerts    *alerts.Engine
	Knowledge *knowledge.Store
	// CatalogStore is the catalog: what exists in connected systems.
	CatalogStore *catalog.Store
	catalog      catalogState
	// Corpora are named bodies of knowledge, each holding sources and
	// connectors (docs/architecture/sources.md#corpora).
	Corpora *corpora.Store
	// Graph is each workspace's knowledge graph, one slice per corpus.
	Graph *GraphStore
	// audienceSource is who a surfaced session reaches, as its surface
	// last reported; the session API sets it. Nil reads as unknown.
	audienceSource func(tenant, session string) (ReportedAudience, bool)
	SourceLinks    *sourcelinks.Store
	Evals          *evals.Store
	Feedback       *feedback.Store
	Prefs          *prefs.Store
	// Marks is what each person marked on the conversations they read:
	// archived for them, when last read, and the tips they dismissed.
	Marks *marks.Store
	// PersonContexts is what each person brings to the runs that act for
	// them: their run settings, tool servers and memory volume.
	PersonContexts *personctx.Store
	runSettings    runSettings
	Memory         *memory.Store
	Drive          *drive.Store // versioned memory and file trees
	fileShares     state.Store
	// Web reads the public web for the web_search and web_fetch tools. Nil
	// uses the default client (pkg/webtools).
	Web                *webtools.Client
	SkillLibrary       *library.Store
	AgentSkillDefaults *library.DefaultsStore
	skillDefaultsMu    sync.Mutex
	Notifications      *notifications.Store
	// Background keeps the work agents do for people while nobody watches
	// (background.go).
	Background           *background.Store
	ContextFlags         *contextflags.Store
	SourceSuggestions    *sourcelinks.Suggestions
	SourceEvidence       *knowledge.EvidenceStore
	EmailNotifications   *notifications.Store
	emailCursor          int
	emailMu              sync.Mutex
	emailPreferenceLocks [64]sync.Mutex
	// emailWakes holds what the inbox's notices said changed, for the
	// email worker's next pass; emailOwner names this process in its
	// claims; emailSwept is set once its first pass checked everyone;
	// emailAllAt is when a change no one person was named for last
	// checked everyone in a workspace, and emailAllPending one waiting to.
	emailWakes      *emailWakes
	emailOwner      string
	emailSwept      bool
	emailAllAt      map[string]time.Time
	emailAllPending map[string]bool
	// AgentColors reserves each workspace's stable agent hues.
	AgentColors *agentcolors.Store
	// AgentLooks keeps how each agent is drawn and the name people see.
	AgentLooks *agentlooks.Store
	// RepoSettings keeps what the workspace set for each repository a
	// GitHub client covers (github_repo_settings.go).
	RepoSettings *reposettings.Store
	// Images keeps the sandbox images each workspace added.
	Images *images.Store
	// Scratchpads keeps each conversation's named scratchpads.
	Scratchpads *scratchpads.Store
	// AppState keeps what a program that calls the API as itself needs to
	// recover on another server: the Slack app's open streams, the runs it
	// follows and its plan canvases.
	AppState *appstate.Store
	// Projects is each tenant's tree of projects.
	Projects     *projects.Store
	ProjectForks *projectforks.Store
	// People is each tenant's directory of people.
	People *people.Store
	// Threads is each tenant's shared threads: their records and the
	// messages people post in them.
	Threads  *threads.Store
	Policies *policy.Store
	// CallPolicies is what each agent says about being called.
	operationContexts sync.Map
	// runClaims is each turn's claim on its isolated instance, by
	// operationExecutionKey, from runInstances until the claim is released.
	runClaims                  sync.Map
	agentTestGates             sync.Map
	assignmentSources          sync.Map
	assignmentSourceCursor     sync.Map
	assignmentSettlementCursor sync.Map
	operationReminderCursor    sync.Map
	operationScheduleCursor    sync.Map
	operationsIndexed          sync.Map
	CallPolicies               *callpolicy.Store
	Operations                 *operations.Store
	Usage                      *usage.Ledger
	Inbox                      *inbox.Store
	ReadAudit                  *readaudit.Store
	Audit                      *audit.Store
	Artifacts                  *artifacts.Index
	setups                     *agentSetups

	// egress is the sandbox egress this process counted and has not yet
	// written to Audit (egress.go).
	egress egressTallies

	AuditReferences *auditrefs.Store
	// Links seals the id a link posted outside the console names into an
	// opaque token (session_links.go).
	Links *sessionlinks.Store
	// Clients is the external clients each tenant answers through.
	Clients clients.Store
	// Credentials is each person's own credentials for person-scoped tool
	// providers. Values are kept in the store client secrets are kept in.
	Credentials *credentials.Store
	// Accounts is the GitHub and Slack accounts people linked to
	// themselves. A surface's user acts for the person who linked them
	// (surface_people.go).
	Accounts *accounts.Store
	// Blobs holds the bytes of published files.
	Blobs blob.Store
	// ToolProviders is the MCP servers agents reach through "mcp:<name>"
	// grants, and the tools accepted from each.
	ToolProviders toolprovider.Store
	// toolGrants expands a provider grant into its accepted tools, for a
	// run and for a person acting on a session's browser (browser_view.go).
	toolGrants browserGrants
	// closers release what New opened, in reverse, on Close.
	closers []func() error

	// dir is the workspace directory, resolved once.
	dir string
	// checkoutsState is this host's cache of checked-out commits
	// (repo_checkout.go).
	checkoutsState
	// waiting holds the places of runs that are waiting on a run attached
	// to them (waitPlaces).
	waiting waitPlaces
	// workspaces serializes a conversation's scratch directory on this
	// host: writes, a run's copy back, and the sweep (workspaceLock). The
	// directory is on this host's disk, so the lock is this process's.
	workspaces *locks.Memory
	// personCommands counts the commands people are running by hand.
	personCommands personCommands
	// computers owns the isolated leases kept across interactive connections.
	computers computerRegistry

	broker  bus.Bus
	sinks   *connector.Registry
	deliver *egress.Engine
	// watching is the tenants whose events are observed and delivered.
	watching tenants
	rt       *runtime.Runtime
	// plane runs every turn as a task (executor). Run closes it once its
	// loops have stopped, which waits for the tasks still running.
	plane *controlplane.Memory
	// stops is how a run is asked to stop: the runtime, unless a test
	// stands in for it.
	stops stopper
	// asked reads whether the runtime holds a stop request for a run.
	asked  func(ctx context.Context, tenant, runID string) (runtime.StopRecord, bool, error)
	ledger Ledger
	queue  dqueue.Queue
	// drain stops claims and new turns while work in flight finishes.
	drain *drain

	settings settings

	// observers reads the parts of each watched tenant's observer groups
	// this process owns (observers.go).
	observers observers
	// endings acts on runs' endings beside the fold (endings.go).
	endings endings
	// beforeEnding and afterFold, when set, run before a run's ending is
	// acted on and after an event is folded. Only tests set them.
	beforeEnding func(runs.Run)
	afterFold    func(event.Envelope)

	// surfaces is one per client surface, by address scheme. The map is
	// filled by New and never changes; what is seated on each does.
	surfaces map[string]*surface
	secrets  clients.Secrets
	// clientsMu serializes creating, updating and deleting clients.
	clientsMu sync.Mutex
	// clientSync is what this replica last read of the clients' change
	// count (client_sync.go).
	clientSync clientSyncState
	// workingRuns holds the temporary host working copy of each active attempt.
	workingRuns sync.Map
	// admitting holds runs between admission and their record, by run id.
	admitting         sync.Map
	publicationGuards []ConversationPublicationGuard
	// locks keeps a check and the write it allows one step across records,
	// in every process on the database (locks.go): a thread's moves and the
	// runs filed in it, a run's calls and its stop, an alert's review, a
	// project fork's copy, a run's answers and a tenant's storage.
	locks locks.Locker
	// afterAccept, when set, runs between a run's acceptance and its record.
	// Only tests set it, to stand for a loaded machine.
	afterAccept func(event.Envelope)
	// beforeMentionCalls, when set, runs before the platform decides which
	// of a message's mentioned agents it may call. Only tests set it, to
	// change where an agent lives in that moment.
	beforeMentionCalls func()
	// beforeCarryOut, when set, runs after a message is posted and before
	// what it starts is decided. Only tests set it, to move a thread then.
	beforeCarryOut func()
	// beforeQuestionKept, when set, runs after a question's message is
	// found missing and built, and before it is kept. Only tests set it, to
	// answer in that moment.
	beforeQuestionKept func()
	// beforeFeedbackClaim, when set, runs after a client's feedback poll
	// found its cursor due and before it claims the poll. Only tests set
	// it, to have two processes read the cursor in that moment.
	beforeFeedbackClaim func()
	// halting holds runs being stopped at a limit, by run id, so a run is
	// asked once however many of its calls cross it.
	halting sync.Map
	// holding holds the runs held at a limit for approval, by run id and
	// hold id, so a run is held once per hold however many calls cross it.
	holding sync.Map
	// grants are budget grants being answered, until the ledger has them,
	// in the store every process shares (answer_notes.go).
	grants pendingGrants
	// heard are the runs this process heard of from another and waited for
	// in vain (heard_runs.go).
	heard unrecorded

	// wakers are the timers that wake parked runs at their questions'
	// deadlines, stopped with the platform.
	wakers     sync.Mutex
	wakerSet   map[*time.Timer]struct{}
	wakersDone bool

	// admission serializes letting a run in with the writes, in this
	// process, to what admission reads. It is taken after every lock in
	// p.locks, never before one (locks.go).
	admission sync.Mutex
	// jobRecords keeps what each default handler did, for Automations ›
	// Housekeeping (housekeeping_records.go), and the naming records.
	jobRecords *state.Table[HousekeepingRun]
	// shadows keeps the runs each system event's group would have started
	// while its job is dispatched in shadow (system_event_groups.go).
	shadows *state.Table[shadowRecord]
	// outbox publishes a system event in the transaction of the write it
	// announces, when the state and the bus share one database; nil
	// publishes right after the write.
	outbox bus.TxPublisher
	// titling counts the session titles being generated (nameSession).
	titling sync.WaitGroup
	// triaging counts the triage agents being asked about alerts
	// (alertRaised).
	triaging sync.WaitGroup
	// triage queues alerts to be labelled, with each tenant's rate
	// (alert_triage.go).
	triage triageQueue
	// maintenance is workspace maintenance's passes and their turns
	// (workspace_maintenance.go).
	maintenance workspaceMaintenance
	// history is where each workspace's session retention read up to
	// (history_retention.go).
	history historyCursors

	// approved notes the calls to agents a person approved, until their run
	// ends, so the call path can tell an approved call from one nobody was
	// asked about, on whichever process resumes the run (answer_notes.go).
	approved approvedCalls

	// breakAnswerView makes an answer's message fail to be read back once
	// the answer is recorded. Only tests set it (BreakAnswerViews).
	breakAnswerView bool

	// posts is how fast people post in threads, which starts no run for
	// admission to count.
	posts postRate
}

// New assembles a platform. Nothing runs until Run is called.
func New(cfg Config) (*Platform, error) {
	if cfg.UnprotectedEmbedder != nil && (cfg.RequirePrimaryPerson || cfg.RequireEmbeddingGuard || cfg.Embedder != nil) {
		return nil, errors.New("knowledge.embedder: custom platform embedder lacks the deployment guard")
	}
	if cfg.Embedder != nil && !cfg.Embedder.Configured() {
		return nil, errors.New("knowledge.embedder: incomplete deployment guard")
	}
	if cfg.RequirePrimaryPerson || cfg.ProtectedChat != nil {
		if err := cfg.ProtectedChat.configure(&cfg); err != nil {
			return nil, err
		}
	}
	if cfg.BlockVoiceEgress {
		cfg.Speech = nil
		cfg.Live = Live{}
		cfg.VoiceBuild = nil
	}

	if err := spec.CheckA2APeers(cfg.A2APeers); err != nil {
		return nil, fmt.Errorf("platform: %w", err)
	}
	cfg.A2APeers = maps.Clone(cfg.A2APeers)
	if cfg.EntryAgent == "" {
		cfg.EntryAgent = BuiltinEntry
	}
	if !projects.ValidAgent(cfg.EntryAgent) {
		return nil, fmt.Errorf("platform: the entry agent's name %q is not an agent name", cfg.EntryAgent)
	}
	if cfg.ProjectTemplates == nil {
		cfg.ProjectTemplates = projects.DefaultTemplates()
	}
	if err := projects.ValidateTemplates(cfg.ProjectTemplates); err != nil {
		return nil, err
	}
	if err := validateEmail(cfg.Email); err != nil {
		return nil, err
	}
	if cfg.Email != nil {
		email := *cfg.Email
		email.Recipients = make(map[string]map[string]string, len(cfg.Email.Recipients))
		for tenant, people := range cfg.Email.Recipients {
			email.Recipients[tenant] = maps.Clone(people)
		}
		cfg.Email = &email
	}
	log := cfg.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	if err := cfg.Backends.check(); err != nil {
		return nil, err
	}
	role, err := ParseProcessRole(string(cfg.Role))
	if err != nil {
		return nil, err
	}
	if err := checkRole(role, cfg.Backends); err != nil {
		return nil, err
	}
	if err := credentials.CheckStarts(cfg.CredentialRefs); err != nil {
		return nil, fmt.Errorf("platform: CredentialRefs: %w", err)
	}
	p := &Platform{
		cfg: cfg, log: log, now: now, role: role,
		Agents: cfg.Backends.Agents,
		Blobs:  cfg.Blobs,
		broker: cfg.Bus,
		sinks:  connector.NewRegistry(),
		ledger: cfg.Backends.Ledger,
		queue:  cfg.Backends.Queue,
		locks:  cfg.Backends.Locks,

		workspaces: locks.NewMemory(),
	}
	if p.locks == nil {
		p.locks = locks.NewMemory()
	}
	if len(cfg.A2APeers) != 0 {
		p.a2a = a2apeer.New(cfg.Backends.State)
	}
	if p.Agents == nil {
		p.Agents = wire.NewMemoryAgentsAccepting(acceptProviderName, append(providers(), cfg.Ext.ProviderNames()...)...)
	}
	// A write to a workspace's agents has its next read check the built-ins again.
	if a, ok := p.Agents.(*wire.Agents); ok {
		a.OnWrite(p.builtinsRead.forget)
	}
	if p.ledger == nil {
		p.ledger, p.queue = ledger.NewMemory(), dqueue.NewMemory()
	}
	p.drain = newDrain()
	p.queue = p.drain.wrap(p.queue)
	dir := cfg.Workspace
	if dir == "" {
		dir = defaultWorkspace()
	}
	files, err := filesblob.NewFS(filepath.Join(dir, "attachments"))
	if err != nil {
		return nil, fmt.Errorf("platform: attachments: %w", err)
	}
	p.files = files
	p.closers = append(p.closers, files.Close)
	// Every store is in memory, reading back what Backends.State holds.
	if err := p.openStores(cfg); err != nil {
		return nil, err
	}
	// Every alert is labelled as it opens (alert_triage.go).
	p.Alerts.OnRaise(p.alertRaised)
	if err := p.declareConnectors(cfg.Connectors); err != nil {
		return nil, err
	}
	if cfg.SourceDependencies == nil {
		if err := p.RegisterSourceDependencyReader(outcomeSourceDependencies{p}); err != nil {
			return nil, err
		}
	}

	if err := p.RegisterPublicationGuard(forkPublicationGuard{p}); err != nil {
		return nil, err
	}

	provider := cfg.AssignmentSources
	if provider == nil {
		provider = p
	}
	if err := p.RegisterAssignmentSources(provider); err != nil {
		return nil, err
	}

	if p.broker == nil {
		p.broker = bus.NewMemory()
	}
	if err := p.openRooms(); err != nil {
		return nil, err
	}

	// Schedules are a trigger like any other: the cron connector raises tags
	// and never learns what a runtime is. It reads the store on every tick,
	// so a schedule created through the API takes effect without a restart.
	// The clock runs one connector for each zone schedules are read in
	// (schedule_clock.go).
	clock := newScheduleClock(p.Schedules, log, cfg.ScheduleCatchUp)
	if err := p.sinks.Register(clock); err != nil {
		return nil, fmt.Errorf("platform: register cron: %w", err)
	}
	// One surface per scheme, whether or not it has clients yet: clients are
	// created while the platform runs, and the router and the trigger loop
	// are given their connectors once.
	p.surfaces = make(map[string]*surface)
	for _, name := range clients.Surfaces() {
		s := &surface{name: string(name), p: p}
		if err := p.sinks.Register(s); err != nil {
			return nil, fmt.Errorf("platform: register %s: %w", name, err)
		}
		p.surfaces[s.name] = s
	}
	if cfg.Connections != nil {
		connections, err := cfg.Connections(p.Agents)
		if err != nil {
			return nil, fmt.Errorf("platform: connections: %w", err)
		}
		for _, connection := range connections {
			if err := p.static(connection); err != nil {
				return nil, err
			}
		}
	}
	p.primeClientSync()
	p.restore()

	// Delivery follows the channel: a run's events go to the sink of its
	// trigger's surface, rendered where the trigger came from.
	p.deliver = egress.New(p.broker, p.sinks, egress.WithLogger(log))

	// External tools: "mcp:<provider>[:write]" grants expand, per tenant,
	// into the tools accepted from that provider. Declared providers are
	// recorded before anything can run.
	startup, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	groups, closeGroups, err := p.toolGroups(startup)
	if err != nil {
		return nil, err
	}
	p.closers = append(p.closers, closeGroups)
	p.closers = append(p.closers, p.closeCheckouts)
	p.watchEmail()

	if p.cfg.Sandbox.Isolated() {
		p.log.Info("platform: sandbox: each run's tools execute in an instance of their own", "sandbox", p.cfg.Sandbox.String())
	} else {
		p.log.Warn("platform: sandbox: unisolated: tools run on this host with the server's privileges, and the shell is refused. Use it for development and tests only")
	}
	exec, err := p.executor(groups)
	if err != nil {
		_ = p.Close()
		return nil, err
	}
	opts := []runtime.Option{}
	if p.sharedWorkingFiles() {
		exec = p.withWorkingFiles(exec)
		opts = append(opts, runtime.WithActivityCommit(p.publishWorkingActivity))
	}
	exec = p.cfg.AgentTracing.Wrap(exec)
	// A run's ledger row and its accepted event commit together when both
	// are on the database the outbox writes to.
	if o := cfg.Backends.Outbox; o != nil && p.broker == cfg.Backends.Bus && p.ledger == cfg.Backends.Ledger {
		opts = append(opts, runtime.WithOutbox(o))
	}
	// A system event commits with the state write it announces when the
	// state and the bus are one database, as the run outbox's are.
	if txp, ok := p.broker.(bus.TxPublisher); ok && cfg.Backends.Outbox != nil && p.broker == cfg.Backends.Bus {
		p.outbox = txp
	}
	p.Threads.AnnounceSessions(p.announceSession)
	p.Threads.Limit(p.threadLimits)
	p.Alerts.Announce(p.announceAlerts)
	// The durable turn, composed on the flow runtime: the turn runtime, the
	// thread journal, child runs, and the surface message id that is kept on
	// the journal entry for a run's request.
	opts = append([]runtime.Option{
		runtime.WithRuntime(exec),
		runtime.WithEvents(turn.EventsDual),
		runtime.WithIngressMessages(),
		runtime.WithThreads(sessionstate.NewJournal(p.sharedState())),
		runtime.WithChildRuns(),
		runtime.WithMessageID(surfaceMessageID),
	}, opts...)
	// Model providers are not named here: the executor above was built with
	// the extension's providers and with resolveProvider, which finds a
	// workspace's own providers when a turn runs.
	opts = append(opts,
		runtime.WithSessions(p.runtimeSessions()), runtime.WithChildStarter(p.startSessionChild),
		runtime.WithChildRunID(func(parent runtime.Input, c runtime.SessionCall) string {
			return runtime.RunID(parent.Trigger.Tenant, call.TagID(parent.Trigger.ID, c.ID))
		}), runtime.WithLogger(log),
		runtime.WithStopGrace(cfg.StopGrace), runtime.WithStopLedger(p.ledger),
		runtime.WithWaker(p.queue), runtime.WithRoles(p.rolesOf),
		runtime.WithQuestionTTL(cfg.QuestionTTL),
	)
	// Every run gets runs.MaxTries, which the console counts tries against.
	rt, err := runtime.New(durable.New(p.ledger, p.queue, durable.WithDefaultMaxAttempts(runs.MaxTries)), p.Agents.Resolver(), p.broker, opts...)
	if err != nil {
		return nil, fmt.Errorf("platform: runtime: %w", err)
	}
	p.rt, p.stops = rt, rt
	p.asked = p.rt.StopRequested
	if cfg.Stops != nil {
		p.stops = stopFunc(cfg.Stops)
	}
	p.SetAgentCaller(p.runAgentCall)
	if err := p.registerOwnSystemTools(); err != nil {
		return nil, err
	}
	return p, nil
}

// executor builds the sandbox every turn runs in: a sandbox task under the
// NGAC policy compiled from the pinned revision's access grant.
func (p *Platform) executor(groups runtime.ToolGroupSource) (turn.Runtime, error) {
	dir := p.cfg.Workspace
	if dir == "" {
		dir = defaultWorkspace()
	}
	p.dir = dir
	ws, err := workspace.NewLocal(dir)
	if err != nil {
		return nil, fmt.Errorf("platform: workspace %q: %w", dir, err)
	}
	if p.Blobs == nil {
		blobs, err := blob.NewDisk(filepath.Join(dir, "blobs"))
		if err != nil {
			return nil, fmt.Errorf("platform: storage: %w", err)
		}
		p.Blobs = blobs
	}
	tools := tool.NewRegistry()
	plane := controlplane.NewMemory(inproc.NewFactory(tools, ws), metrics.Nop())
	p.plane = plane
	if p.cfg.Runtime != nil {
		inner := sandbox.Sandboxed(p.cfg.Runtime, sandbox.Plane{Control: plane, Tools: tools},
			sandbox.WithReplicas(p.slots()), sandbox.WithLogger(p.log))
		return callExecutor{checkPerson: p.checkTurnPerson, inner: inner, resolve: p.resolveRevision, repository: p.loadRepositoryGuidance, bind: p.bindOperationContext, release: p.releaseTurn, mentioned: p.callMentioned, entry: p.entryTurn, hear: p.hearTurn, calledFailed: p.calledFailedForGood, reviewed: p.reviewedTurn}, nil
	}
	exec, err := runtime.NewSandbox(plane, tools, p.Agents.Resolver(),
		runtime.WithCatalog(p.operationsCatalog(p.cfg.Ext.catalog(p.registryTools()), groups)),

		runtime.WithDelegator(p.attach),
		runtime.WithSessionRuntime(func() *runtime.Runtime { return p.rt }),
		// The agent tool is the one way a run calls an agent, so the
		// runtime's own calling verbs are not offered. Reading and citing
		// another session stays the runtime's.
		runtime.WithSessionTools(sessionReadTools...),
		// An agent's declared sources ground its turns, searched in the
		// run's tenant.
		runtime.WithKnowledge(p.knowledgeFor),
		runtime.WithCallTool(ToolAgent),
		// Each turn claims the instance its tools execute in.
		runtime.WithRunInstances(p.runInstances),
		// A run waiting on an attached run of the same agent holds one of
		// that agent's nodes, so there are as many as there are places.
		runtime.WithReplicas(p.slots()),
		runtime.WithAgentOptions(slices.Concat(p.nativeOptions(), p.cfg.AgentOptions, p.cfg.AgentTracing.NativeOptions(), []native.Option{native.WithAttachments(resolve.New(p.files))})...),
		// A run asked for a review gets a wrap-up step before its step
		// limit, and a guarded run with many tools sends a few of them;
		// every other run is left as it was.
		runtime.WithRequestAgentOptions(p.requestAgentOptions),
		runtime.WithSandboxLogger(p.log),
	)
	if err != nil {
		return nil, fmt.Errorf("platform: sandbox: %w", err)
	}
	var watchTurn func(tenant, run, asked string, report func(dataguard.Cut)) func()
	if p.cfg.ProtectedChat != nil {
		watchTurn = p.cfg.ProtectedChat.watchTurn
	}
	return callExecutor{protectedChat: p.cfg.ProtectedChat != nil, watchTurn: watchTurn, checkPerson: p.checkTurnPerson, inner: exec, resolve: p.resolveRevision, repository: p.loadRepositoryGuidance, bind: p.bindOperationContext, release: p.releaseTurn, mentioned: p.callMentioned, entry: p.entryTurn, hear: p.hearTurn, calledFailed: p.calledFailedForGood, reviewed: p.reviewedTurn}, nil
}

// Invoke accepts an event for the one agent it names and starts its run. The
// tenant's events are watched before the run is accepted, because accepting
// publishes the run's first event.
func (p *Platform) Invoke(ctx context.Context, tag event.Envelope) (runs.Run, error) {
	run, _, err := p.invoke(ctx, tag)
	return run, err
}

// invoke is Invoke, and says whether this call started the run: false when
// the tag joined the run it had already started, which the admission lock
// lets only one of two concurrent calls do.
func (p *Platform) invoke(ctx context.Context, tag event.Envelope) (runs.Run, bool, error) {
	if tag.Time.IsZero() {
		tag.Time = p.now()
	}
	wire.DeleteMeta(&tag, wire.MetaSession)
	wire.DeleteMeta(&tag, wire.MetaSourceAlert)
	wire.DeleteMeta(&tag, wire.MetaHandedOff)
	wire.DeleteMeta(&tag, wire.MetaRepositoryGuidance)
	if p.handedOffAt(ctx, tag) {
		meta := wire.Meta(tag)
		meta[wire.MetaHandedOff] = "true"
		wire.SetContext(&tag, meta)
	}
	if err := p.pinSessionSourceAlert(ctx, &tag); err != nil {
		return runs.Run{}, false, err
	}
	agent := wire.AgentOf(tag)
	if agent == "" {
		return runs.Run{}, false, fmt.Errorf("%w: event %q names no agent", runtime.ErrInvalid, tag.ID)
	}
	wire.SetAgent(&tag, agent)
	// Fail before anything is registered if the tag claims to come from an
	// agent but carries no usable edge.
	edge, err := call.EdgeOf(tag)
	if err != nil {
		return runs.Run{}, false, err
	}
	if err := p.refuseWhileDraining(edge); err != nil {
		return runs.Run{}, false, err
	}
	if _, err := call.InputOf(tag); err != nil {
		return runs.Run{}, false, err
	}
	// The run id is the runtime's, derived from the tenant and the tag id
	// together. Two tenants offering the same tag id name two different runs,
	// so a trigger's id, chosen outside, cannot join another tenant's run.
	runID := runtime.RunID(tag.Tenant, tag.ID)
	// Repository reads and blob writes have their own deadline. Keep them
	// outside the admission lock so another run can start while they wait.
	var requestedCommands []pinnedSkill
	if _, err := p.Runs.Get(tag.Tenant, runID); err != nil {
		if err := p.pinRepositoryGuidance(ctx, &tag, edge); err != nil {
			return runs.Run{}, false, err
		}
		if edge.IsRoot() {
			requestedCommands, err = p.invokedRepositorySkills(ctx, tag)
			if err != nil {
				return runs.Run{}, false, err
			}
		}
	}

	// A root run filed in a thread holds the thread's place, in every
	// process, until it is recorded: no share moves the thread meanwhile, so
	// the run is filed where the thread is (lockThread). A run filed by
	// carryOut holds it already.
	if edge.IsRoot() && wire.Origin(tag) == runs.OriginAPI {
		if thread := wire.Meta(tag)[runs.MetaThread]; thread != "" {
			var unlockThread func()
			if ctx, unlockThread, err = p.lockThreadFor(ctx, tag.Tenant, thread, locks.Shared); err != nil {
				return runs.Run{}, false, err
			}
			defer unlockThread()
		}
	}
	// Of two calls with this tag, in any process, one starts the run and the
	// other waits for it and joins it (lockRun).
	ctx, unlockRun, err := p.lock(ctx, lockRun, tag.Tenant, runID, locks.Exclusive)
	if err != nil {
		return runs.Run{}, false, err
	}
	defer unlockRun()
	// Admission and acceptance are one step, so the count a policy is judged
	// on always includes every run already let in.
	p.admission.Lock()
	defer p.admission.Unlock()
	// The same tag again joins the run it already started. It is not a new
	// run, so it is neither judged nor counted a second time.
	if existing, err := p.Runs.Get(tag.Tenant, runID); err == nil {
		return existing, false, nil
	}
	if err := p.keepAcceptedRepositoryGuidance(&tag, edge); err != nil {
		return runs.Run{}, false, err
	}
	project, within, client, err := p.placeOf(tag, edge)
	if err != nil {
		return runs.Run{}, false, err
	}
	tag = p.pin(tag, edge, project, within, p.sourcesFor(tag, edge, project))
	tag, err = p.pinAgentSkillDefaults(ctx, tag, edge, project)
	if err != nil {
		return runs.Run{}, false, err
	}
	// The one other way a child is told a skill: the host's own use_skill
	// call (use_skill.go).
	if tag, err = p.pinLoadedSkill(ctx, tag, edge); err != nil {
		return runs.Run{}, false, err
	}
	if err := pinInvokedRepositorySkills(&tag, requestedCommands); err != nil {
		return runs.Run{}, false, err
	}
	if tag, err = p.pinRunContext(ctx, tag, edge, project, within); err != nil {
		return runs.Run{}, false, err
	}
	if err := p.admit(tag, edge, project, within, client); err != nil {
		return runs.Run{}, false, err
	}
	// A schedule's run is a session in the schedule's project, made once
	// the run is admitted.
	if edge.Parent == "" && scheduledOrigin(tag) {
		tag = p.fileInScheduleSession(ctx, tag, project)
	}
	// A GitHub run is filed in its issue's or pull request's session.
	if wire.Origin(tag) == runs.OriginGitHub {
		if edge.Parent == "" {
			tag = p.fileInGitHubSession(ctx, tag, project, client)
			// Admission read no thread, so the session's own state is
			// checked here, now that it is known.
			if th, err := p.Threads.Get(tag.Tenant, wire.Meta(tag)[runs.MetaThread]); err == nil && th.ReadOnly {
				p.appendUsage(usage.Entry{Kind: usage.Ended, Tenant: tag.Tenant, RunID: runID, At: p.now()})
				return runs.Run{}, false, ErrForbidden
			}
		} else {
			wire.DeleteMeta(&tag, runs.MetaThread)
		}
	}
	if wire.Meta(tag)[MetaPersonalMemoryContext] == "true" || wire.Meta(tag)[MetaPrivateLibraryContext] == "true" {
		if err := p.ContextFlags.Mark(tag.Tenant, runID); err != nil {
			p.appendUsage(usage.Entry{Kind: usage.Ended, Tenant: tag.Tenant, RunID: runID, At: p.now()})
			return runs.Run{}, false, err
		}
	}
	// A turn sent a person's own layers in its text marks its conversation
	// before it is accepted, so a session's transcript never holds them
	// unmarked (personalTranscriptShared).
	if err := p.markPersonalTranscript(tag.Tenant, wire.Meta(tag)[runs.MetaThread], wire.TextOf(tag)); err != nil {
		p.appendUsage(usage.Entry{Kind: usage.Ended, Tenant: tag.Tenant, RunID: runID, At: p.now()})
		return runs.Run{}, false, err
	}
	// Accepting publishes the run's first event before the run is recorded,
	// and delivering that event needs to know which client raised it.
	settled := make(chan struct{})
	p.admitting.Store(runID, admitted{tenant: tag.Tenant, client: client, origin: wire.Origin(tag), actor: wire.ActorOf(tag), person: p.operationTagPerson(tag, edge), operationMeta: operationMetaOf(wire.Meta(tag)), place: p.placeAdmitted(tag, edge, runID, project), settled: settled})
	defer func() {
		p.admitting.Delete(runID)
		close(settled)
	}()
	p.watch(tag.Tenant)
	// The run id is RunID(tenant, event id): Humagen raises one event per
	// agent, so the event id already names the subscriber.
	// A run a held run calls may still be claimed while this process
	// drains, so the caller can finish.
	p.drain.called(edge.Parent, runID)
	var acc runtime.Acceptance
	// transcript is the session whose transcript the run answers from, if
	// any (admitForeign).
	var transcript string
	if child, ok := ctx.Value(sessionCallKey{}).(admittedSessionCall); ok {
		meta := wire.Meta(tag)
		meta[wire.MetaSession] = child.call.Session.ID
		wire.SetContext(&tag, meta)
		acc, err = p.rt.AcceptOwnSessionChild(ctx, tag, agent, child.call.Session, child.parent, child.call.QuestionID)
	} else if edge.Parent != "" {
		// Legacy edges name trigger tags; the durable parent is tenant-bound.
		acc, err = p.rt.AcceptOwnChild(ctx, tag, agent, runtime.RunID(tag.Tenant, edge.Parent))
	} else if wire.Origin(tag) == OriginEval && wire.Meta(tag)[metaEvalRevision] != "" {
		acc, err = p.rt.AcceptOwnVersion(ctx, tag, agent, wire.Meta(tag)[metaEvalRevision])
	} else if th, thErr := p.Threads.Get(tag.Tenant, wire.Meta(tag)[runs.MetaThread]); thErr == nil && th.Session != nil {
		rec, lookupErr := p.Sessions.Get(ctx, tag.Tenant, th.ID)
		key, isTranscript, github := githubRunConversation(tag, &th, &rec, agent, project)
		switch {
		case lookupErr != nil:
			err = lookupErr
		case github && wire.Meta(tag)[metaGitHubAdmitted] == admittedAutoReview:
			// File the review with its PR, but keep each commit's inference
			// separate from the PR discussion and earlier reviews.
			acc, err = p.rt.AcceptOwn(ctx, tag, agent)
		case github && !isTranscript:
			// A GitHub run that is not the session's transcript keeps a
			// conversation of its own there, keyed for its project.
			acc, err = p.acceptGitHubConversation(ctx, tag, agent, key)
		case !github && (rec.Key.Agent != strings.ToLower(strings.TrimSpace(agent)) || wire.Meta(tag)[wire.MetaHandedOff] == "true"):
			// Another agent answering in the session's conversation (the one a
			// message mentions, or the entry agent for several), or any agent
			// once the session was handed off: the session's transcript stays
			// its first agent's, and this run keeps one of its own, sent the
			// conversation in its place.
			acc, err = p.rt.AcceptOwn(ctx, tag, agent)
		default:
			meta := wire.Meta(tag)
			meta[wire.MetaSession] = rec.ID
			wire.SetContext(&tag, meta)
			acc, err = p.rt.AcceptOwnSession(ctx, tag, agent, rec)
			transcript = th.ID
		}
	} else if key, _, github := githubRunConversation(tag, nil, nil, agent, project); github {
		// A GitHub run filed in no session keeps its place's conversation
		// in its project.
		acc, err = p.acceptGitHubConversation(ctx, tag, agent, key)
	} else {
		acc, err = p.rt.AcceptOwn(ctx, tag, agent)
	}
	if err != nil {
		// It never started, so it holds no place.
		p.appendUsage(usage.Entry{Kind: usage.Ended, Tenant: tag.Tenant, RunID: runID, At: p.now()})
		return runs.Run{}, false, err
	}
	if p.afterAccept != nil {
		p.afterAccept(tag)
	}
	// The run index keeps the existing text projection for inspection. The
	// accepted tag keeps the shared block separate for inference and replay.
	// The asker's own layers stay in the ledger alone.
	recorded := tag
	wire.SetEphemeral(&recorded, "")
	if shared := wire.SharedOf(recorded); shared != "" {
		wire.SetText(&recorded, shared+"\n\n"+wire.TextOf(recorded))
		wire.SetShared(&recorded, "")
	}
	if err := p.Runs.Record(acc.RunID, recorded, wire.RevOf(acc.Version)); err != nil {
		return runs.Run{}, false, err
	}
	// A run a tree that read with a person's own account calls, and a later
	// turn of a conversation that did, carries that mark (private_tree.go).
	if p.admittedPrivate(tag, edge) {
		if err := p.markPrivateLocked(tag.Tenant, acc.RunID); err != nil {
			return runs.Run{}, false, err
		}
	}
	if transcript != "" {
		if err := p.admitForeign(tag.Tenant, acc.RunID, transcript, personOf(wire.ActorOf(tag))); err != nil {
			return runs.Run{}, false, err
		}
	}
	p.recordContextUse(tag, project)
	// What it was admitted with counts toward each shared skill's uses
	// (skill_uses.go).
	p.recordSkillUses(tag, edge, project, acc.RunID)
	// Who asked, by every name they go by now: a mapping removed later does
	// not let them approve their own calls.
	p.Runs.PinRequesters(tag.Tenant, acc.RunID, p.resolveRequester(tag.Tenant, tag, client))
	run, err := p.Runs.Get(tag.Tenant, acc.RunID)
	return run, true, err
}

// pin writes into a tag what the platform decides at admission, so every
// attempt of the run replays it: the ancestors its project counts toward and
// the knowledge sources its project's chain gives it, whatever the tag said,
// what the person it acts for is called (namedActor), and for a scheduled or
// run-now run its project's context ahead of the schedule's text, which the
// run's record keeps as what was asked. A called run keeps its explicit
// input.
func (p *Platform) pin(tag event.Envelope, edge call.Edge, project string, within, sources []string) event.Envelope {
	wire.SetActor(&tag, p.namedActor(tag.Tenant, wire.ActorOf(tag)))
	// What the platform pins is written to the request's context; the
	// body's typed fields are the trigger's and stay as they are.
	meta := wire.ContextOf(tag)
	if meta == nil {
		meta = map[string]string{}
	}
	if edge.Parent != "" {

		if parent, err := p.Runs.Get(tag.Tenant, edge.Parent); err == nil {
			for _, key := range []string{MetaPersonalMemoryContext, MetaPrivateLibraryContext} {
				if wire.Meta(parent.Tag())[key] == "true" {
					meta[key] = "true"
				}
			}
		}
	}
	delete(meta, runs.MetaWithin)
	if len(within) > 0 {
		meta[runs.MetaWithin] = strings.Join(within, ",")
	}
	// The old key too: SourcesOf falls back to it when the new one is absent.
	delete(meta, runs.MetaSources)
	delete(meta, runs.MetaSourcesV0)
	if len(sources) > 0 {
		meta[runs.MetaSources] = strings.Join(sources, ",")
	}
	delete(meta, metaForkSources)
	if edge.Parent != "" {
		if root, err := p.Runs.Get(tag.Tenant, runtime.RunID(tag.Tenant, edge.Root)); err == nil {
			if names, ok := wire.Meta(root.Tag())[metaForkSources]; ok {
				meta[metaForkSources] = names
			}
		}
	} else if names := p.forkSourceSelection(tag.Tenant, wire.Meta(tag)[runs.MetaThread]); names != nil {
		meta[metaForkSources] = strings.Join(*names, ",")
	}
	// Only the platform pins skills, on a person's message (answerMessage):
	// any other tag that carries the key is not believed.
	if wire.Origin(tag) != runs.OriginAPI || edge.Parent != "" {
		delete(meta, runs.MetaSkills)
		delete(meta, metaSkillTest)
	}
	scheduled := (wire.Origin(tag) == cron.Name || wire.Origin(tag) == runs.OriginManual || wire.Origin(tag) == runs.OriginAssignment) && edge.Parent == ""
	if scheduled {
		meta[runs.MetaAsk] = wire.TextOf(tag)
	}
	if scheduled {
		// turnContext marks meta when it sends a person's own notes
		// (MetaPersonalMemoryContext), so the mark is kept on the tag.
		text, shared, personal := p.turnContext(tag.Tenant, project, "", tag.Agent, personOf(wire.ActorOf(tag)), wire.TextOf(tag), meta)
		wire.SetText(&tag, text)
		wire.SetShared(&tag, shared)
		wire.SetEphemeral(&tag, personal)
	}
	wire.SetContext(&tag, meta)
	return tag
}

// Call has one run call another agent. It is the only path by which an agent
// starts another agent's run.
//
// Four things are checked, in this order: the caller's pinned spec must name
// the target in its spawn allowlist, the target's call policy must admit the
// caller, the tree's limits must allow the call, and the caller's remaining
// budget must cover the lease.
func (p *Platform) Call(ctx context.Context, tenant, runID string, req call.Request) (runs.Run, error) {
	return p.call(ctx, tenant, runID, req, false, nil)
}

// CallAs is Call as who asks it: an agent who may not read is not among the
// agents the caller's spec is shown to them to call, so it is refused as one
// its spawn allowlist does not name.
func (p *Platform) CallAs(ctx context.Context, who auth.Principal, runID string, req call.Request) (runs.Run, error) {
	return p.call(ctx, who.Tenant, runID, req, false, p.Seer(who).Agent)
}

// call is Call. With grant, a call from a run that holds a lease and asked for
// none is granted one here, under the call lock: half of what the caller has
// left, whether it waits on the call or not. Half, because what the caller
// has left is read from the calls already counted, and the model call that
// asked for this one may not be counted yet: the other half holds room for
// it, and for anything else still in flight. Everything is trued up when the
// call settles. That is how an agent's own calls, waited on or in the background,
// lease budget, since a model never names an amount. A caller with nothing
// left is refused. sees, when set, is the agents whoever asks may read (see
// CallAs).
func (p *Platform) call(ctx context.Context, tenant, runID string, req call.Request, grant bool, sees func(string) bool) (runs.Run, error) {
	// The caller's calls are judged one at a time, from the read of what it
	// has used to the count of this call, in every process: two calls
	// cannot both fit under a fan-out or a budget only one of them fits
	// under, and a stop finds this call's run or refuses the call
	// (lockCall).
	ctx, unlockCall, err := p.lock(ctx, lockCall, tenant, runID, locks.Exclusive)
	if err != nil {
		return runs.Run{}, err
	}
	defer unlockCall()

	parent, err := p.runRecordOf(tenant, runID)
	if err != nil {
		return runs.Run{}, err
	}
	rev, err := p.Catalog().Get(ctx, tenant, parent.Agent, parent.Rev)
	if err != nil {
		return runs.Run{}, fmt.Errorf("platform: caller's spec: %w", err)
	}
	// One of the store's agents the workspace has not installed is refused
	// saying which package to install.
	if why := p.NotInstalled(ctx, tenant, req.Agent); why != "" {
		return runs.Run{}, fmt.Errorf("%w: %s", ErrNotAvailable, why)
	}
	// A skill the host loads (use_skill.go) is the caller's spec's
	// skills.loadable to allow, not its spawn allowlist: the call is to
	// skill-runner, keyed as the load said, for a skill the pinned spec
	// still names.
	if l, loads := loadingOf(ctx); loads {
		if req.Agent != BuiltinSkillRunner || l.tag != call.TagID(parent.Tag().ID, req.Key) || !rev.Spec.Loads(l.loaded.Name) {
			return runs.Run{}, fmt.Errorf("%w: refused by the caller: %q may not load %q", ErrForbidden, parent.Agent, l.loaded.Name)
		}
	} else if !slices.Contains(rev.Spec.Access.Spawn, req.Agent) || sees != nil && !sees(req.Agent) {
		return runs.Run{}, fmt.Errorf("%w: refused by the caller: %q may not call %q, which its spec's spawn allowlist does not name", ErrForbidden, parent.Agent, req.Agent)
	}
	if err := p.entryMayCall(tenant, rev, parent, req.Agent); err != nil {
		return runs.Run{}, err
	}
	if err := p.checkOperationCall(ctx, parent, req); err != nil {
		return runs.Run{}, err
	}
	// The callee agrees too: its call policy must admit the caller.
	if err := p.admitCall(ctx, tenant, parent.Agent, req.Agent); err != nil {
		return runs.Run{}, err
	}

	// A brief from a run asked on a GitHub issue or pull request names it,
	// so the agent called never has to ask where it is.
	brief := req.Text
	if line := placeLine(parent.Tag().Channel); line != "" && req.Input == nil && req.Text != "" && !strings.Contains(req.Text, line) {
		req.Text = strings.TrimRight(req.Text, " \t\n") + "\n\n" + line
	}
	input := req.Input
	if input == nil {
		input = &call.Input{Messages: []call.Message{{Role: "user", Content: []call.Part{call.TextPart{Text: req.Text}}}}, ResponseFormat: call.TextFormat{}}
	}
	if req.Input != nil && req.Text != "" {
		return runs.Run{}, fmt.Errorf("%w: use input or text, not both", call.ErrInvalid)
	}
	if strings.TrimSpace(req.Key) != "" {
		if existing, err := p.Runs.Get(tenant, runtime.RunID(tenant, call.TagID(parent.Tag().ID, req.Key))); err == nil {
			compare := req
			if grant && compare.Lease == 0 {
				compare.Lease = existing.Lease
			}
			same := sameCallInput(existing, compare, *input)
			if !same && brief != req.Text {
				// A call made before briefs named their place joins its run.
				before := compare
				before.Text = brief
				same = sameCallInput(existing, before, call.Input{Messages: []call.Message{{Role: "user", Content: []call.Part{call.TextPart{Text: brief}}}}, ResponseFormat: call.TextFormat{}})
			}
			if !same || !p.sameHandoffTerms(existing, req.Contract) {
				return runs.Run{}, fmt.Errorf("%w: call key already identifies a different call", call.ErrInvalid)
			}
			return existing, nil
		}
	}

	if grant && req.Lease == 0 && parent.Lease > 0 {
		left := parent.Left() / 2
		if left <= 0 {
			return runs.Run{}, fmt.Errorf("%w: %q has spent or handed on all of its budget of %s", call.ErrBudget, parent.Agent, money(parent.Lease))
		}
		req.Lease = left
	}
	lim, err := p.callLimits(parent, req.Agent)
	if err != nil {
		return runs.Run{}, err
	}
	tag, err := call.New(parent.Tag(), req, parent.State(), lim, p.now())
	if err != nil {
		return runs.Run{}, err
	}
	// Policy is checked before liveness, so a refusal always names the rule
	// that refused it. A run that was asked to stop is over as far as new
	// work goes, from the moment it was asked.
	if parent.Status.Terminal() || parent.Stopping {
		if existing, err := p.Runs.Get(tenant, runtime.RunID(tenant, tag.ID)); err == nil {
			return existing, nil
		}
		if parent.Stopping {
			return runs.Run{}, fmt.Errorf("%w: run %q was asked to stop and cannot make calls", call.ErrInvalid, runID)
		}
		return runs.Run{}, fmt.Errorf("%w: run %q has ended and cannot make calls", call.ErrInvalid, runID)
	}
	prepared, err := p.prepareCall(ctx, tenant, *input)
	if err != nil {
		return runs.Run{}, err
	}
	var frozen error
	wire.EditMeta(&tag, func(m map[string]string) { frozen = freezeInput(m, prepared) })
	if err := frozen; err != nil {
		return runs.Run{}, err
	}
	if wire.Meta(parent.Tag())[operations.MetaForceAsk] == "true" {
		wire.SetMeta(&tag, operations.MetaForceAsk, "true")
	}
	if allowed, ok := wire.Meta(parent.Tag())[operations.MetaTools]; ok {
		wire.SetMeta(&tag, operations.MetaTools, allowed)
	}
	wire.SetText(&tag, prepared.Messages[len(prepared.Messages)-1].Text)
	if _, err := p.recordHandoff(parent, req, tag, prepared); err != nil {
		return runs.Run{}, err
	}
	var finish func(bool)
	if coordinatorCall, _ := ctx.Value(specialistCallKey{}).(bool); coordinatorCall && p.isEntry(rev) {
		ctx, finish, err = p.specialistSession(ctx, parent, req, runtime.RunID(tenant, tag.ID))
		if err != nil {
			return runs.Run{}, err
		}
	}
	child, err := p.Invoke(ctx, tag)
	if finish != nil {
		finish(err == nil)
	}
	if err != nil {
		return runs.Run{}, err
	}
	p.Runs.Called(tenant, runID, req.Lease)
	return child, nil
}

// runRecordOf is the record of a run acting from inside its own turn: making a
// call, or using its files. A run starts before its record is written
// (Invoke accepts it, then records it, holding the admission lock
// throughout), so what it does at once can come before its record: one still
// being admitted is waited for, rather than refused as a run that does not
// exist.
func (p *Platform) runRecordOf(tenant, runID string) (runs.Run, error) {
	p.awaitAdmitted(runID)
	// A run admitted on another process, its turn claimed here before its
	// record was written there, is waited for (heard_runs.go).
	return p.recordHeard(tenant, runID)
}

// awaitAdmitted waits while this process is admitting a run: from before
// the run is accepted, which publishes its first event, until its record is
// written. What the run does or says at once then finds its record. Only
// that run's admission is waited for, not every admission in the process.
// A run another process admits is not waited for: its record is read when
// it is there, and the reconciler folds what came before it.
func (p *Platform) awaitAdmitted(runID string) {
	if v, ok := p.admitting.Load(runID); ok {
		if settled := v.(admitted).settled; settled != nil {
			<-settled
		}
	}
}

// reserved reports whether an origin is one only the platform may use.
func reserved(origin string) bool {
	switch origin {
	case call.Origin, runs.OriginAPI, runs.OriginSystem, runs.OriginManual, runs.OriginAssignment, OriginEval:
		return true
	}
	return false
}

// reconcileEvery is how often open runs are checked against the ledger.
const reconcileEvery = 2 * time.Second

// reconcile closes runs the ledger says are over but whose events never said so.
//
// The ledger is the authority on whether a run has ended. The usual way to
// learn it is the run's own completed or terminal-failed event, and this is the
// fallback for when there is none: a run that exhausts its retries is failed in
// the ledger with nothing further published.
func (p *Platform) reconcile(ctx context.Context) {
	p.reconcileOperationReminders(ctx)
	p.settleOperations(ctx)
	p.syncAssignmentSchedules()
	pending, err := p.Runs.PendingCompletions()
	if err != nil {
		p.log.Error("platform: pending completions could not be read", "error", err)
	}
	for _, run := range pending {
		if ctx.Err() != nil {
			return
		}
		p.ended(ctx, run)
	}
	p.settleOpenRuns(ctx)
}

// settleFromLedger ends a run the ledger says is over, with the outcome the
// runtime recorded, and reports whether the ledger says it is over. A run
// whose final event has not been observed yet ends here, and the event, when
// it arrives, changes nothing: it says the same thing.
func (p *Platform) settleFromLedger(ctx context.Context, tenant, id string) bool {
	rec, err := p.ledger.GetRun(ctx, id)
	if err != nil {
		return false
	}
	status := runs.Status("")
	switch rec.Status {
	case drun.StatusSucceeded:
		status = runs.Completed
	case drun.StatusFailed:
		status = runs.Failed
	default:
		return false
	}
	at := p.now()
	if !rec.CompletedAt.IsZero() {
		at = rec.CompletedAt
	}
	// What the runtime recorded the run used goes on the run in the write
	// that ends it, as its final event's would: whoever sees the run ended,
	// a caller rolling it up into its own usage among them, reads the whole
	// of it and never the part tallied from the events observed so far.
	//
	// A record that cannot be read is not the same as a run that has none
	// (one that made no model call): ending the run now would show it ended
	// with that partial tally, which a caller rolls up once and never again.
	// So the run is left as it is, nothing is acted on, and the next pass
	// reads again. Its own final event, if it arrives first, ends it with
	// the same record. While the ledger cannot be read the run stays open in
	// the index and each pass says so.
	var used *event.RunUsage
	u, ok, err := p.recordedUsage(ctx, runs.Run{ID: id})
	if err != nil {
		p.log.Warn("platform: a run the ledger says is over is not ended yet: what it used could not be read; the next pass reads again", "tenant", tenant, "run", id, "error", err)
		return true
	}
	if ok {
		used = &u
	}
	if status == runs.Completed {
		var out *runtime.Output
		if err := json.Unmarshal(rec.Output, &out); err != nil || out == nil {
			p.log.Warn("platform: a finished run has no readable result yet", "run", id, "error", err)
			return true
		}
		out.Usage = used
		if run, ended := p.over(func() (runs.Run, bool) {
			return p.Runs.EndRecordedOutput(tenant, id, *out, at)
		}); ended {
			p.log.Info("platform: run ended in the ledger before its final event was seen", "run", id, "status", run.Status)
			p.ended(ctx, run)
		}
		return true
	}
	if run, ended := p.over(func() (runs.Run, bool) { return p.Runs.EndRecorded(tenant, id, status, "", rec.Error, used, at) }); ended {
		p.log.Info("platform: run ended in the ledger before its final event was seen", "run", id, "status", status)
		p.ended(ctx, run)
	}
	return true
}

// observe folds one event from the bus into the platform: the journal, the
// run index, and what runs spend. The bus delivers at least once, so it is
// safe to see an event twice: the index ends a run once, and the usage ledger
// counts a call once.
func (p *Platform) observe(ctx context.Context, e event.Envelope) {
	if event.IsControl(e.Channel) || event.Family(e.Type) != "run" {
		// A request addressed to a run, such as a stop, or an event no run
		// published. The run's own events say what came of it.
		return
	}
	p.appendRunJournal(e)
	if wire.IsJournalMessage(e.Type) {
		p.observeJournalRecord(ctx, e)
		return
	}
	if event.HasPrefix(e.Type, "run.usage") {
		p.observeUsage(ctx, e)
		return
	}
	p.foldRunEvent(ctx, e)
}

// foldRunEvent applies one canonical lifecycle record or side effect.
//
// An event of a run this process is still admitting waits for that run's
// record (awaitAdmitted), so it is not folded into nothing. Only an event
// that can end its run takes the admission lock (over): marking the run
// ended and giving back its place are one step for this process's
// admissions, so none is refused for a place a run that has ended still
// holds. Every other event is folded without it, so the fold does not wait
// on admissions, nor they on it.
func (p *Platform) foldRunEvent(ctx context.Context, e event.Envelope) {
	p.awaitAdmitted(e.Run)
	if e.Type == event.TypeCitation {
		metadata, _, _ := p.trustedCitation(e)
		if err := p.Runs.RecordCitation(e, metadata); err != nil {
			p.log.Error("citation could not be retained", "error", err)
		}
	}
	var run runs.Run
	var ended bool
	if endsRun(e) {
		run, ended = p.over(func() (runs.Run, bool) { return p.Runs.Observe(e) })
	} else if run, ended = p.Runs.Observe(e); ended {
		// Observe ends a run only on the types endsRun names; this is
		// never taken, and frees the place all the same if it were.
		p.free(run)
	}
	p.observeQuestion(ctx, e)
	if ended {
		p.ended(ctx, run)
	}
}

// endsRun reports whether an event is of a kind that can end its run: the
// run index ends a run on these alone (runs.Index.Observe).
func endsRun(e event.Envelope) bool {
	switch e.Data.(type) {
	case event.Completed, event.Failed, event.Stopped:
		return true
	}
	return false
}

func (p *Platform) appendRunJournal(e event.Envelope) {
	if err := p.Journal.Append(e, p.originOf(e.Tenant, e.Run)); err != nil {
		p.log.Error("platform: event could not be kept in the journal", "tenant", e.Tenant, "run", e.Run, "seq", e.Seq, "error", err)
	}
}

// raise checks a run that has just ended against its tenant's alert rules.
func (p *Platform) raise(run runs.Run) error {
	if IsEvaluation(run) {
		return nil
	}
	spoken := false
	raised, err := p.Alerts.EvaluateOnce(run, p.Runs.Recent)
	if err != nil {
		return err
	}
	for _, a := range raised {
		p.log.Warn("platform: alert", "rule", a.Rule, "severity", a.Severity, "title", a.Title, "run", a.RunID)
		if err := p.inboxAlertCompletion(run.Tenant, a); err != nil {
			return err
		}
		spoken = spoken || a.RunID == run.ID
	}
	// A failure no rule was watching for still needs someone.
	if !spoken {
		return p.inboxFailure(run)
	}
	return nil
}

// RunTypes are the type prefixes the platform observes: every run event,
// the opt-in usage and compaction families among them.
var RunTypes = []string{"run", "run.usage", "run.context", "run.feedback"}

// channels are the channel roots every run publishes under: one per
// registered connector's scheme, and the channel of a run Humagen raises
// itself.
func (p *Platform) channels() []string {
	out := []string{wire.ChannelScheme + "://"}
	for _, name := range p.sinks.Names() {
		out = append(out, name+"://")
	}
	return out
}

// RunSubscription is what a reader of a tenant's runs subscribes to: the run
// events of every channel in tenant, narrowed to one run when run is set,
// resuming after from.
func (p *Platform) RunSubscription(tenant, run string, from uint64) bus.Subscription {
	return bus.Subscription{Tenant: tenant, Channels: p.channels(), Types: slices.Clone(RunTypes), Run: run, From: from}
}

// EventFilter narrows a reader's stream of run events. The zero filter is
// every run event in the tenant, the opt-in families included.
type EventFilter struct {
	// Channel is a channel prefix. Empty is every channel a run publishes on.
	Channel string
	// Types are type prefixes in the run family. Empty is RunTypes.
	Types []string
	// Run is one run's events.
	Run string
	// Agent is one agent's events. Only an old topic names one.
	Agent string
	// From resumes after this sequence within each run.
	From uint64
}

// Subscribe opens a stream of a tenant's run events, narrowed by f. The
// tenant is the caller's scope, never part of what a request names. A type
// outside the run family, or a control channel, is refused: those are the
// runtime's traffic and ingress, which no reader is owed.
func (p *Platform) Subscribe(ctx context.Context, tenant string, f EventFilter) (*Stream, error) {
	if tenant == "" {
		return nil, fmt.Errorf("%w: no tenant", bus.ErrInvalid)
	}
	sub := p.RunSubscription(tenant, f.Run, f.From)
	if f.Channel != "" {
		if event.IsControl(f.Channel) {
			return nil, fmt.Errorf("%w: channel %q is not a run channel", bus.ErrInvalid, f.Channel)
		}
		sub.Channels = []string{f.Channel}
	}
	if len(f.Types) > 0 {
		for _, t := range f.Types {
			if !event.HasPrefix(t, "run") {
				return nil, fmt.Errorf("%w: type %q is not a run type", bus.ErrInvalid, t)
			}
		}
		sub.Types = slices.Clone(f.Types)
	}
	// The broker's internal message subscription is wider than the public
	// text filter. Recv only projects text published without a legacy twin.
	text := slices.ContainsFunc(sub.Types, func(t string) bool { return event.HasPrefix(event.TypeText, t) })
	if text {
		sub.Types = append(sub.Types, event.TypeMessageDelta)
	}
	s, err := p.broker.Subscribe(ctx, sub)
	if err != nil {
		return nil, err
	}
	return &Stream{inner: s, tenant: tenant, agent: f.Agent, text: text}, nil
}

// Stream is one tenant's view of the bus.
type Stream struct {
	inner  bus.Stream
	tenant string
	agent  string
	text   bool
}

// Recv returns the next event in the stream's tenant.
func (s *Stream) Recv(ctx context.Context) (event.Envelope, error) {
	for {
		e, err := s.inner.Recv(ctx)
		if err != nil {
			return event.Envelope{}, err
		}
		// Requests addressed to runs are the runtime's traffic, not events
		// a reader of runs is owed.
		if e.Tenant != s.tenant || event.IsControl(e.Channel) || (s.agent != "" && e.Agent != s.agent) {
			continue
		}
		if wire.IsJournalMessage(e.Type) {
			if !s.text {
				continue
			}
			b, ok := e.Data.(event.MessageDelta)
			if !ok || b.TextProvenance != event.TextSole || b.LegacyTextSeq != 0 {
				continue
			}
			words := assistantTextDelta(e)
			if words == "" {
				continue
			}
			e.Type, e.Data = event.TypeText, event.Text{Text: words}
		}
		return e, nil
	}
}

// originOf is the origin of a run: the path its trigger came through. A run
// another process is admitting is waited for (heard_runs.go), so its first
// events are kept with their origin, and folded into its record, wherever
// they are observed.
func (p *Platform) originOf(tenant, runID string) string {
	if a, ok := p.admitting.Load(runID); ok {
		if a := a.(admitted); a.tenant == tenant {
			return a.origin
		}
	}
	if run, err := p.recordHeard(tenant, runID); err == nil {
		return run.Origin
	}
	return ""
}

// Close ends the stream.
func (s *Stream) Close() error { return s.inner.Close() }

// Run starts every long-lived loop and blocks until ctx is done or one fails.
func (p *Platform) Run(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer p.stopWakers()
	// An image check started while the platform ran ends with it.
	defer p.imageChecks.stop()
	defer p.computers.shutdown()
	indexContext := func(ctx context.Context) context.Context {
		if p.cfg.RequirePrimaryPerson {
			return egressscope.WithIndexOwnerCheck(ctx, p.People.RequireActive)
		}
		return ctx
	}
	embedder := p.cfg.UnprotectedEmbedder
	if p.cfg.Embedder != nil {
		embedder = p.cfg.Embedder
	}
	// Each process embeds what it wrote; the sweep of every tenant runs on
	// the leader alone ("embedding sweeps" below), so N processes do not
	// read every source and embed the same passages N times.
	p.Knowledge.ShareSweeps()
	p.CatalogStore.ShareSweeps()
	p.Knowledge.UseEmbedder(indexContext(ctx), embedder, p.log)
	p.CatalogStore.UseEmbedder(indexContext(ctx), embedder, p.log)

	var wg sync.WaitGroup
	errc := make(chan error, 8)
	loop := func(name string, fn func() error) {
		wg.Go(func() {
			if err := fn(); err != nil && !errors.Is(err, context.Canceled) {
				errc <- fmt.Errorf("platform: %s: %w", name, err)
				cancel()
			}
		})
	}

	// A run's ending is acted on beside the fold (endings.go).
	endingsDone := p.endings.start(ctx, endingWorkers, p.endNow)
	loop("endings", func() error { endingsDone(); return nil })

	// Each tenant's events are observed and delivered on their own: the bus
	// has no subscription across tenants. A tenant is watched from the first
	// run accepted for it, and at start from every run that had not ended.
	// Its observer groups read from their committed cursors, so the journal
	// and the index never miss a run's first event; this process reads the
	// parts of them it owns (observers.go).
	p.observers.begin(ctx, p, loop)
	for _, run := range p.Runs.Unfinished() {
		p.watch(run.Tenant)
	}
	// A tenant's loops run on a context of its own, which ends when it goes
	// idle here (idle_tenants.go).
	p.watching.begin(ctx, func(ctx context.Context, tenant string) {
		p.observers.watch(tenant)
		loop("egress "+tenant, func() error { return p.deliverTenant(ctx, tenant) })
		// Each system event's job reads through a group of its own
		// (system_event_groups.go).
		for _, g := range p.systemGroups() {
			loop(g.name+" "+tenant, func() error { return p.runSystemGroup(ctx, tenant, g) })
		}
	})
	loop("idle tenants", func() error { return p.unwatchIdle(ctx) })
	// A run another replica admitted is not watched here, and when that
	// replica stops, its tenant's observer and egress would have no member
	// left until a run is admitted again: the run goes on here (the queue
	// hands it over) while its events reach neither the index nor its
	// surfaces. So every replica joins the tenants with runs not yet ended.
	loop("watch unfinished", func() error {
		tick := time.NewTicker(unfinishedScan)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return nil
			case <-tick.C:
			}
			for _, run := range p.Runs.Unfinished() {
				p.watch(run.Tenant)
			}
		}
	})
	// A change to the inbox or the threads made on another process reaches
	// this process's watchers, and this process's reach theirs.
	if r := p.cfg.Backends.Notices; r != nil {
		report := func(what string) func(error) {
			return func(err error) {
				p.log.Warn("platform: notices could not reach other processes", "store", what, "err", err)
			}
		}
		loop("inbox notices", func() error { return p.Inbox.Relay(ctx, r, report("inbox")) })
		loop("threads notices", func() error { return p.Threads.Relay(ctx, r, report("threads")) })
	}
	// A process's own share: what it holds in memory or on its own disk.
	// Sandboxes are directories on this host.
	// Every replica seats every client; a change made on another reaches
	// this one's seats.
	loop("client sync", func() error { return p.syncClientsLoop(ctx) })
	// The egress gate serves this process's sandboxes, so what it counted
	// is this process's to write: each window as it passes, and the rest
	// when the platform stops.
	loop("egress audit", func() error {
		tick := time.NewTicker(egressFlushEvery)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				p.flushEgress(true)
				return nil
			case <-tick.C:
				p.flushEgress(false)
			}
		}
	})
	loop("sandbox sweep", func() error {
		tick := time.NewTicker(time.Hour)
		defer tick.Stop()
		for {
			p.sweepSandboxes()
			p.sweepWorkingAttempts(ctx)
			select {
			case <-ctx.Done():
				return nil
			case <-tick.C:
			}
		}
	})
	if p.role.Executes() {
		loop("worker", func() error {
			opts := []worker.Option{
				worker.WithRegistry(p.rt.Registry()),
				worker.WithConcurrency(p.slots()),
				worker.WithLogger(p.log),
			}
			if p.cfg.Backoff != nil {
				opts = append(opts, worker.WithBackoff(p.cfg.Backoff))
			}
			return worker.New(p.ledger, p.queue, opts...).Run(ctx)
		})
	}

	// Ingress adapters publish into one queue, read in order by one loop.
	tags := make(chan event.Envelope)
	publish := func(ctx context.Context, e event.Envelope) error {
		select {
		case tags <- e:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	// Every process checks images and looks for the checks a dead one left:
	// whichever finds one first starts it again.
	if c := p.cfg.SandboxImages; c != nil && c.Puller != nil {
		loop("images", func() error { return p.sweepImages(ctx) })
	}
	// The work done once per deployment runs on the elected leader only,
	// and moves to another process when this one stops leading.
	singletons := map[string]func(context.Context) error{
		"scheduled evals":     p.runEvalSchedule,
		"email notifications": p.runEmailNotifications,
		"background work":     p.runBackground,
		"source refresh":      p.refreshSources,
		"catalog crawl":       p.crawlCatalog,
		"knowledge graph":     p.refreshGraphs,
		"working files":       p.retainWorkingFiles,
		// Pending connector renders are kept in the delivery state every
		// process shares, so one process writes them: every process
		// flushing every client each second asked the same pending rows
		// N times and waited on each other's row locks. A client's
		// feedback poll is claimed as well (pollSurfaceFeedback).
		"connector flush": p.flushConnections,
		// Each process embeds what it wrote; the leader sweeps every
		// tenant for what is left (knowledge.Store.ShareSweeps).
		"embedding sweeps": func(ctx context.Context) error {
			ctx = indexContext(ctx)
			var sweeps sync.WaitGroup
			sweeps.Go(func() { p.Knowledge.Sweeps(ctx) })
			sweeps.Go(func() { p.CatalogStore.Sweeps(ctx) })
			sweeps.Wait()
			return nil
		},
		"run rollups": p.keepRunRollups,
		// Suggestions to the people who can act (workspace_maintenance.go).
		"workspace maintenance": p.runWorkspaceMaintenance,
		// What each workspace's retention puts away, and the runs the run
		// ledger no longer keeps (history_retention.go).
		"history retention": p.runHistoryRetention,
		"ledger retention":  p.runLedgerRetention,
		"inbox retention": func(ctx context.Context) error {
			tick := time.NewTicker(retainEvery)
			defer tick.Stop()
			for {
				p.retainInbox(ctx)
				select {
				case <-ctx.Done():
					return nil
				case <-tick.C:
				}
			}
		},
		"reconciler": func(ctx context.Context) error {
			tick := time.NewTicker(reconcileEvery)
			defer tick.Stop()
			for {
				select {
				case <-ctx.Done():
					return nil
				case <-tick.C:
					p.reconcile(ctx)
				}
			}
		},
	}
	if p.cfg.RequirePrimaryPerson && p.ConnectionAuth != nil {
		singletons["credential offboarding"] = p.runCredentialOffboarding
	}
	for _, t := range p.sinks.Triggers() {
		// The clock fires schedules: once per deployment. Every other
		// trigger is a webhook surface, which must accept on every process
		// a load balancer may send a delivery to.
		if t.Name() == cron.Name {
			singletons["trigger "+t.Name()] = func(ctx context.Context) error { return t.Ingest(ctx, p.admitTick) }
			continue
		}
		loop("trigger "+t.Name(), func() error { return t.Ingest(ctx, publish) })
	}
	loop("tags", func() error {
		for {
			select {
			case <-ctx.Done():
				return nil
			case tag := <-tags:
				p.ingest(ctx, tag)
			}
		}
	})
	loop("leadership", func() error {
		return p.campaign(ctx, singletons, func(name string, err error) {
			select {
			case errc <- fmt.Errorf("platform: %s: %w", name, err):
			default:
			}
			cancel()
		})
	})

	<-ctx.Done()
	// No tenant starts being watched once the loops are winding down.
	p.watching.end()
	wg.Wait()
	stopped := p.stopTurns()
	close(errc)
	return errors.Join(<-errc, stopped)
}

// turnStopGrace bounds how long a stopping platform waits for the turns
// still running to return once they are cancelled.
const turnStopGrace = 30 * time.Second

// stopTurns cancels the turns still running and waits for them. A turn is
// a task on the control plane, under the plane's context: a worker that
// stops gives its runs back, but the runtime only asks their tasks to abort
// and does not wait for them. Without this, a turn's tools could still be
// writing (to a conversation's directory, to a store) after Run returns,
// and after Close. The worker, which starts runs' turns, has stopped by
// now, so the plane is closed for good: a turn asked for later is refused.
func (p *Platform) stopTurns() error {
	if p.plane == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), turnStopGrace)
	defer cancel()
	if err := p.plane.Close(ctx); err != nil {
		return fmt.Errorf("platform: turns still running: %w", err)
	}
	return nil
}

// admitTick is how the schedule clock publishes: a tick is accepted before
// the publish returns, so the clock keeps its place in a schedule only past
// occurrences that started their runs, and a new leader fires again any the
// last one may not have kept. The occurrence's id joins the run it started.
// A term that ends meanwhile reports it, and the tick stays owed.
func (p *Platform) admitTick(ctx context.Context, e event.Envelope) error {
	p.ingest(ctx, e)
	return ctx.Err()
}

// ingest accepts an event an ingress adapter published.
func (p *Platform) ingest(ctx context.Context, tag event.Envelope) {
	// A trigger's event cannot claim an origin the platform keeps for
	// itself. Lineage is only ever minted by Call, and the rest carry keys
	// the index believes.
	if reserved(wire.Origin(tag)) {
		p.log.Warn("platform: dropped a trigger event claiming a reserved origin", "event", tag.ID, "origin", wire.Origin(tag))
		return
	}
	// Who a run acts for is named only by a surface's stamp, from its
	// clients' people maps. Any other trigger's run, a schedule's, acts for
	// nobody, unless the server names someone below.
	if _, stamped := p.surfaces[wire.Origin(tag)]; !stamped {
		actor := wire.ActorOf(tag)
		actor.User = ""
		wire.SetActor(&tag, actor)
	}
	// A tick names no agent: the schedule it fires does.
	if tick, ok := tag.Data.(event.CronTick); ok && wire.AgentOf(tag) == "" {
		// A schedule that is gone is an error.
		sc, err := p.Schedules.Entry(tag.Tenant, tick.Schedule)
		if err != nil {
			p.log.Error("platform: accept event", "event", tag.ID, "type", tag.Type, "schedule", tick.Schedule, "error", err)
			return
		}
		// A paused schedule runs nothing on the clock. The connector is not
		// shown one (Schedules.Schedules), so its ticks normally stop at the
		// source: this catches the tick published just before the pause.
		// Run now does not come through here, and works while paused.
		if sc.Paused {
			p.log.Info("platform: a paused schedule's tick was not run", "event", tag.ID, "schedule", tick.Schedule)
			return
		}
		wire.SetAgent(&tag, sc.Agent)
		// A schedule in its owner's own Personal project acts for that
		// owner on its clock (personalScheduleOwner). The tick must carry
		// the words, the project and the creator the schedule holds now,
		// since its answer goes to the creator the tick names: one read
		// before an edit, or before the schedule was made again, runs for
		// nobody.
		if owner := p.personalScheduleOwner(tag.Tenant, sc); owner != "" && wire.TextOf(tag) == sc.Text && runs.ProjectOf(tag) == sc.Context[runs.MetaProject] && wire.Meta(tag)[metaCreatedBy] == sc.Context[metaCreatedBy] {
			wire.SetActor(&tag, PersonActor(owner))
		}
	}
	if r, err := p.Invoke(ctx, tag); err != nil {
		p.log.Error("platform: accept event", "event", tag.ID, "type", tag.Type, "agent", wire.AgentOf(tag), "error", err)
	} else {
		p.log.Info("platform: accepted", "run", r.ID, "agent", r.Agent, "origin", r.Origin)
	}
}

// ObserverGroup is the bus consumer group the platform folds each tenant's
// run events through, so with more than one replica each event is folded by
// one of them.
const ObserverGroup = "observer"

// Typed records use a separate cursor so a legacy replica cannot acknowledge
// past records it does not subscribe to during a rolling upgrade.
const journalMessageObserverGroup = "journal-message-observer"

func (p *Platform) observerSubscription(group, tenant string) bus.Subscription {
	sub := p.RunSubscription(tenant, "", 0)
	if group == journalMessageObserverGroup {
		sub.Types = []string{"run.message"}
	} else {
		sub.Types = append(sub.Types, "run.message")
	}
	return sub
}

// observeCommitEvery is how often the observer commits its cursor while
// events keep arriving. What it folded since the last commit is folded again
// by a replica that takes over after a crash.
const observeCommitEvery = 250 * time.Millisecond

// observeTenant folds one tenant's run events into the platform until ctx is
// done. It reads through a consumer group, or one part of it, that join
// joins: while another replica holds it it waits, and after falling behind
// or losing the lease it joins again and resumes from the committed cursor.
func (p *Platform) observeTenant(ctx context.Context, group, tenant string, observed bus.GroupStream, join func(context.Context) (bus.GroupStream, error)) error {
	var handled, committed uint64
	last := time.Now()
	commit := func(ctx context.Context) {
		if handled <= committed {
			return
		}
		if err := observed.Commit(ctx, handled); err == nil {
			committed = handled
		} else if ctx.Err() == nil && !errors.Is(err, bus.ErrLeaseLost) {
			p.log.Warn("platform: observer cursor not committed", "tenant", tenant, "error", err)
		}
		last = time.Now()
	}
	rejoin := func() error {
		final, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		commit(final)
		cancel()
		_ = observed.Close()
		handled, committed = 0, 0
		var err error
		observed, err = join(ctx)
		return err
	}
	defer func() {
		final, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		commit(final)
		cancel()
		_ = observed.Close()
	}()
	for {
		d, err := observed.Recv(ctx)
		switch {
		case ctx.Err() != nil:
			return nil
		case errors.Is(err, bus.ErrSlowConsumer):
			p.log.Warn("platform: observer fell behind, resuming from its cursor", "tenant", tenant, "group", group)
			if err := rejoin(); err != nil {
				return err
			}
			continue
		case errors.Is(err, bus.ErrLeaseLost):
			p.log.Info("platform: another replica took over observing", "tenant", tenant, "group", group)
			if err := rejoin(); err != nil {
				return err
			}
			continue
		case errors.Is(err, bus.ErrClosed):
			return nil
		case err != nil:
			return err
		}
		if group == journalMessageObserverGroup {
			// The compatibility cursor keeps typed records if an older
			// primary observer skips them. Only the ordered primary folds
			// usage and terminal records into accounting.
			p.appendRunJournal(d.Event)
		} else {
			p.observe(ctx, d.Event)
			if p.afterFold != nil {
				p.afterFold(d.Event)
			}
		}
		handled = d.Pos
		if time.Since(last) >= observeCommitEvery {
			commit(ctx)
		}
	}
}

// tenants is the set of tenants whose events the platform watches.
type tenants struct {
	mu   sync.Mutex
	seen map[string]bool
	// stops ends each started tenant's loops.
	stops   map[string]context.CancelFunc
	pending []string
	// ctx is what a started tenant's loops run on, each on a context of
	// its own under it.
	ctx   context.Context
	start func(ctx context.Context, tenant string)
	ended bool
}

// unfinishedScan is how often a process looks for tenants with runs not yet
// ended that it does not watch yet.
var unfinishedScan = 5 * time.Second

// watch has the platform observe and deliver a tenant's events, once, and
// tells the other processes to (observers.announce). Before Run it is
// remembered and started when Run begins.
func (p *Platform) watch(tenant string) {
	if p.watchHere(tenant) {
		p.observers.announce(tenant)
	}
}

// watchHere is watch in this process alone. It reports whether the tenant
// was not watched here before.
func (p *Platform) watchHere(tenant string) bool {
	w := &p.watching
	w.mu.Lock()
	defer w.mu.Unlock()
	if tenant == "" || w.seen[tenant] || w.ended {
		return false
	}
	if w.seen == nil {
		w.seen = map[string]bool{}
	}
	w.seen[tenant] = true
	if w.start == nil {
		w.pending = append(w.pending, tenant)
		return true
	}
	w.startLocked(tenant)
	return true
}

// unwatch stops observing and delivering a tenant's events in this process
// until it is watched again. Its groups keep their cursors on the bus.
func (p *Platform) unwatch(tenant string) {
	w := &p.watching
	w.mu.Lock()
	defer w.mu.Unlock()
	stop, ok := w.stops[tenant]
	if !ok {
		return
	}
	stop()
	delete(w.stops, tenant)
	delete(w.seen, tenant)
	p.observers.unwatch(tenant)
}

// watched is the tenants started in this process.
func (p *Platform) watched() []string {
	w := &p.watching
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Collect(maps.Keys(w.stops))
}

// startLocked starts tenant's loops on a context of its own. The caller
// holds w.mu.
func (w *tenants) startLocked(tenant string) {
	ctx, stop := context.WithCancel(w.ctx)
	if w.stops == nil {
		w.stops = map[string]context.CancelFunc{}
	}
	w.stops[tenant] = stop
	w.start(ctx, tenant)
}

// begin starts every tenant remembered so far, and every one after.
func (w *tenants) begin(ctx context.Context, start func(ctx context.Context, tenant string)) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.ctx, w.start = ctx, start
	for _, t := range w.pending {
		w.startLocked(t)
	}
	w.pending = nil
}

// end stops starting tenants.
func (w *tenants) end() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.start, w.ended = nil, true
}

// defaultWorkspace is where agents write their files when nothing is set:
// under the user cache directory, at the path stored records point at.
func defaultWorkspace() string {
	base, err := os.UserCacheDir()
	if err != nil {
		base = os.TempDir()
	}
	return deploynames.WorkspaceDir(base)
}

// surfaceMessageID names the surface message that raised a run, from the
// fields the triggers set. It is kept on the journal entry for the run's
// request, so a thread that is later reconciled with its surface recognises
// the message instead of journaling it a second time.
func surfaceMessageID(e event.Envelope) string {
	switch b := e.Data.(type) {
	case event.MessagePosted:
		if b.Slack != nil {
			return b.Slack.TS
		}
	case event.GitHubIssueCommentCreated:
		return commentID(b.CommentID)
	case event.GitHubReviewCommentCreated:
		return commentID(b.CommentID)
	case event.GitHubReviewSubmitted:
		return commentID(b.CommentID)
	}
	return ""
}

func commentID(id int64) string {
	if id == 0 {
		return ""
	}
	return strconv.FormatInt(id, 10)
}

// MarkURL is where Slack, or anyone, reads an agent's drawn picture: the
// console's canonical address, then the tenant and the picture's token. It
// is empty when no canonical address is configured, since a picture Slack
// cannot reach is no use to it.
func (p *Platform) MarkURL(tenant, token string) string {
	if p.cfg.PublicURL == "" || token == "" {
		return ""
	}
	base, err := url.Parse(p.cfg.PublicURL)
	if err != nil || (base.Scheme != "https" && base.Scheme != "http") || base.Host == "" {
		return ""
	}
	base.Path = strings.TrimRight(base.Path, "/") + "/agent-marks/" + url.PathEscape(tenant) + "/" + token + ".png"
	base.RawQuery, base.Fragment = "", ""
	return base.String()
}
