package platform

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/urmzd/humagen-sdk/durable/ledger"
	dqueue "github.com/urmzd/humagen-sdk/durable/queue"
	"github.com/urmzd/humagen-sdk/orchestration/bus"
	"github.com/urmzd/humagen-sdk/orchestration/deliverystate"
	"github.com/urmzd/humagen-sdk/orchestration/runtime"
	"github.com/urmzd/humagen/internal/runschema"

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
	"github.com/urmzd/humagen/pkg/background"
	"github.com/urmzd/humagen/pkg/blob"
	"github.com/urmzd/humagen/pkg/callpolicy"
	"github.com/urmzd/humagen/pkg/catalog"
	"github.com/urmzd/humagen/pkg/clients"
	"github.com/urmzd/humagen/pkg/connectionauth"
	"github.com/urmzd/humagen/pkg/contextflags"
	"github.com/urmzd/humagen/pkg/corpora"
	"github.com/urmzd/humagen/pkg/credentials"
	"github.com/urmzd/humagen/pkg/drive"
	"github.com/urmzd/humagen/pkg/egressguard"
	"github.com/urmzd/humagen/pkg/evals"
	"github.com/urmzd/humagen/pkg/feedback"
	"github.com/urmzd/humagen/pkg/images"
	"github.com/urmzd/humagen/pkg/inbox"
	"github.com/urmzd/humagen/pkg/journal"
	"github.com/urmzd/humagen/pkg/knowledge"
	"github.com/urmzd/humagen/pkg/library"
	"github.com/urmzd/humagen/pkg/locks"
	"github.com/urmzd/humagen/pkg/marks"
	"github.com/urmzd/humagen/pkg/memory"
	"github.com/urmzd/humagen/pkg/notice"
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
	"github.com/urmzd/humagen/pkg/state"
	"github.com/urmzd/humagen/pkg/threads"
	"github.com/urmzd/humagen/pkg/usage"
)

// Ledger is the run ledger the runtime executes from and the platform reads
// endings from.
type Ledger interface {
	ledger.Ledger
	ledger.RunGetter
}

// Backends are where the platform keeps what must outlive the process. The
// zero value keeps everything in memory, as a test wants. Each is chosen on
// its own; OpenPostgres chooses all of them on one database.
type Backends struct {
	// State is where humagen's own stores keep their records: people's own
	// credentials for tool providers, the inbox, preferences, memory,
	// projects, threads, limits, call policies, alerts, evals, the journal,
	// artifacts, the run index, the usage ledger and knowledge. Nil keeps
	// them in memory.
	State state.Store
	// Shared is where the stores that read and write per request keep their
	// records (see pkg/state): feedback, clients and their secrets (unless
	// Config sets its own), agent definitions, the skill library and agent
	// skill defaults, schedules, agent setups and workspace settings. They
	// need no lock, so Shared may be open in any number of processes at
	// once. Nil uses State.
	Shared state.Store
	// Agents is where agent definitions are kept, as SDK definitions.
	// Nil keeps them in memory.
	Agents wire.AgentStore
	// Ledger and Queue are anchor's run ledger and queue, which a run in
	// flight survives a restart in. Nil means anchor's in memory. Set both
	// or neither.
	Ledger Ledger
	Queue  dqueue.Queue
	// Bus is orchestration's Postgres bus on the same database: events in a table,
	// readers woken by LISTEN/NOTIFY. Nil means none was opened; the bus is
	// then whatever Config.Bus says.
	Bus bus.Bus
	// DeliveryState keeps connector message handles and accumulated rendering
	// across client rebuilds and replica changes. Nil keeps it in this platform.
	// Embedding programs can pass it to their own connectors' Config as well.
	DeliveryState deliverystate.Store
	// Outbox accepts a run into Ledger and publishes its accepted event on
	// Bus in one transaction (RFC 0006's outbox), so a crash cannot split
	// them. It is used only while the platform's bus is Bus. Nil publishes
	// the event, then registers the run.
	Outbox runtime.Outbox
	// Counters are the usage ledger's admission and spend counts in the
	// database State is on, shared by every process that opens it. Nil
	// keeps them in this process, which is right for one process only.
	Counters *usage.Counters
	// RoomCounters are a room's rate and each person's runs in flight
	// (pkg/rooms) on the same database. Nil keeps them in this process.
	RoomCounters *rooms.PostgresCounters
	// Notices carries the inbox's and the threads' change notices to every
	// process on the database (orchestration's bus.Notices, Postgres NOTIFY), so a
	// watcher on one replica hears a change made on another. Nil keeps
	// them in this process.
	Notices notice.Relay
	// Locks holds the locks that keep a check and the write it allows one
	// step across records (locks.go): a thread's moves and the runs filed
	// in it, a run's calls, an alert's review. On Postgres every process
	// on the database holds the same locks. Nil holds them in this
	// process, which is right for one process only.
	Locks locks.Locker
}

// OpenPostgres puts every backend on one Postgres database: humagen's state
// (pkg/state), agent definitions (pkg/agents, on Backends.Shared), anchor's run ledger and queue
// (orchestration's pkg/durable), orchestration's Postgres event bus, and the usage ledger's
// shared counts (usage.Counters). Each migrates its own tables, idempotently. The
// caller owns the pool and closes it after calling release.
//
// Any number of processes may open one database: every store reads and
// writes it per request, and pkg/state takes no lock.
//
// providers are model provider names beyond orchestration's built-ins that agent
// specs may name, such as the extension providers a program registers.
func OpenPostgres(ctx context.Context, pool *pgxpool.Pool, providerNames ...string) (b Backends, release func() error, err error) {
	return OpenPostgresLogged(ctx, pool, nil, providerNames...)
}

// OpenPostgresLogged is OpenPostgres with the server's logger, which
// receives what a store moves when it opens. Nil logs to slog.Default().
func OpenPostgresLogged(ctx context.Context, pool *pgxpool.Pool, log *slog.Logger, providerNames ...string) (b Backends, release func() error, err error) {
	st, err := state.OpenPostgres(ctx, pool)
	if err != nil {
		return Backends{}, nil, err
	}
	defer func() {
		if err != nil {
			_ = st.Close()
		}
	}()
	shared, err := state.OpenPostgresShared(ctx, pool)
	if err != nil {
		return Backends{}, nil, err
	}
	names := append(providers(), providerNames...)
	defs, err := wire.OpenAgentsAccepting(shared, acceptProviderName, log, names...)
	if err != nil {
		return Backends{}, nil, err
	}
	l, q, err := runschema.Open(ctx, pool)
	if err != nil {
		return Backends{}, nil, err
	}
	events := bus.NewPostgres(pool)
	if err := events.Migrate(ctx); err != nil {
		return Backends{}, nil, err
	}
	delivery := deliverystate.NewPostgres(pool)
	if err := delivery.Migrate(ctx); err != nil {
		return Backends{}, nil, err
	}
	counters, err := usage.OpenCounters(ctx, pool)
	if err != nil {
		return Backends{}, nil, err
	}
	roomCounters, err := rooms.OpenPostgres(ctx, pool)
	if err != nil {
		return Backends{}, nil, err
	}
	held, err := locks.OpenPostgres(ctx, pool)
	if err != nil {
		return Backends{}, nil, err
	}
	release = func() error {
		held.Close()
		return st.Close()
	}
	return Backends{State: st, Shared: shared, Agents: defs, Ledger: l, Queue: q, Bus: events, Outbox: runschema.NewOutbox(pool, l, events), DeliveryState: delivery, Counters: counters, RoomCounters: roomCounters, Notices: bus.NewNotices(pool), Locks: held}, release, nil
}

func (b Backends) check() error {
	if (b.Ledger == nil) != (b.Queue == nil) {
		return errors.New("platform: backends: set the run ledger and queue together, or neither")
	}
	if b.Counters != nil && b.State == nil {
		return errors.New("platform: backends: shared usage counters need the state store on their database")
	}
	return nil
}

// openStores builds humagen's own stores on st, reading back what it holds. A
// nil st builds them in memory.
func (p *Platform) openStores(cfg Config) error {
	if p.cfg.Backends.DeliveryState == nil {
		p.cfg.Backends.DeliveryState = deliverystate.NewMemory()
	}
	st := cfg.Backends.State
	var errs []error
	keep := func(what string, err error) {
		if err != nil {
			errs = append(errs, fmt.Errorf("platform: %s: %w", what, err))
		}
	}
	// Stores that read and write per request open on the shared store,
	// which needs no lock; with none, they share st.
	perRequest := cfg.Backends.Shared
	if perRequest == nil {
		perRequest = st
	}
	p.vaultRows = perRequest
	p.surfaceRecords = newSurfaceRecords(perRequest)
	p.reactionOwners = newReactionOwners(perRequest, p.log)
	p.Sessions = sessionstate.New(perRequest, sessionstate.WithLogger(p.log))
	var err error
	p.AgentColors, err = agentcolors.Open(perRequest)
	keep("agent colors", err)
	p.AgentLooks, err = agentlooks.Open(perRequest)
	keep("agent looks", err)
	p.Images = images.Open(perRequest)
	p.Scratchpads = scratchpads.Open(perRequest)
	p.AppState = appstate.Open(perRequest)
	p.Runs, err = runs.Open(perRequest)
	keep("runs", err)
	p.Schedules, err = OpenSchedules(perRequest)
	keep("schedules", err)
	p.Journal, err = journal.Open(perRequest, 0)
	keep("journal", err)
	p.Alerts, err = alerts.Open(perRequest, alerts.WithLimit(p.alertLimit))
	keep("alerts", err)
	p.SourceLinks, err = sourcelinks.Open(perRequest)
	keep("source link rules", err)
	p.SourceSuggestions, err = sourcelinks.OpenSuggestions(perRequest)
	keep("source link suggestions", err)
	p.Knowledge, err = knowledge.Open(perRequest, knowledge.WithLimit(p.sourceLimit))
	keep("knowledge", err)
	p.CatalogStore, err = catalog.Open(perRequest)
	keep("catalog", err)
	p.Corpora, err = corpora.Open(perRequest, corpora.WithLimit(p.corpusLimit))
	keep("corpora", err)
	p.Graph, err = openGraph(perRequest)
	keep("knowledge graph", err)
	p.SourceEvidence, err = knowledge.OpenEvidenceStore(perRequest)
	keep("source citation evidence", err)
	p.Evals, err = evals.Open(perRequest)
	keep("evals", err)
	p.Feedback, err = feedback.Open(perRequest)
	keep("feedback", err)
	p.GoodAsks = openGoodAsks(perRequest)
	p.picks = pickStore(perRequest)
	p.audiences = audienceStore(perRequest)
	p.deliveries = deliveryStore(perRequest)
	relayStore := perRequest
	if relayStore == nil {
		relayStore = state.NewMemory()
	}
	p.relayReceipts = state.NewTable[relayReceipt](relayStore, "console-relays")
	p.relaySlots = make(chan struct{}, 32)
	// A conversation that came from a corpus item pulls that item.
	p.RegisterContextResolver("corpus", p.corpusContext)
	p.RegisterContextResolver("github", p.githubContext)
	p.Prefs, err = prefs.Open(perRequest)
	keep("prefs", err)
	p.Marks, err = marks.Open(perRequest)
	keep("marks", err)
	p.PersonContexts, err = personctx.Open(perRequest)
	keep("person contexts", err)
	p.ContextFlags, err = contextflags.Open(perRequest)
	keep("private context flags", err)
	p.Notifications, err = notifications.Open(perRequest)
	keep("native notifications", err)
	p.Background, err = background.Open(perRequest, background.WithLimits(p.backgroundLimits))
	keep("background work", err)
	p.AgentSkillDefaults, err = library.OpenDefaults(perRequest)
	keep("agent skill defaults", err)
	p.EmailNotifications, err = notifications.OpenEmail(perRequest)
	keep("email notifications", err)
	p.SkillLibrary, err = library.Open(perRequest)
	keep("skill library", err)
	// Memory is files: manifests on the shared store, content in the configured blob
	// store. With none, or one in memory, the content is kept beside the
	// manifests, so a restart that keeps the notes' places keeps their text.
	driveState := perRequest
	if driveState == nil {
		driveState = state.NewMemory()
	}
	p.fileShares = driveState
	var driveBlobs blob.Store = blob.NewState(driveState)
	if _, inMemory := cfg.Blobs.(*blob.Memory); cfg.Blobs != nil && !inMemory {
		driveBlobs = cfg.Blobs
	}
	p.Drive, err = drive.Open(driveState, driveBlobs, drive.WithScreen(memory.Screen), drive.WithClock(p.now), drive.WithSearchCache(cfg.MemorySearchCache))
	keep("drive", err)
	if err == nil {
		p.Memory, err = memory.Open(driveState, p.Drive)
		keep("memory", err)
	}
	// A deleted name is forgotten only once nothing is filed under it.
	p.ProjectForks, err = projectforks.Open(perRequest)
	keep("project forks", err)
	p.Projects, err = projects.Open(perRequest, projects.WithFiled(p.filedUnder), projects.WithTenantCaps(p.projectCaps))
	keep("projects", err)
	// An agent's name is a handle no person is given.
	p.People, err = people.Open(perRequest, people.WithTaken(p.agentTaken), people.WithLimits(p.peopleLimits))
	keep("people", err)
	p.Threads, err = threads.Open(perRequest)
	keep("threads", err)
	p.Policies, err = policy.Open(perRequest)
	keep("policies", err)
	p.setups, err = openAgentSetups(perRequest)
	keep("agent setups", err)
	keep("agent setup admission", p.RegisterAgentTestGate(setupGate{p: p}))
	p.Operations, err = operations.Open(perRequest)
	keep("operations", err)
	if err == nil {
		keep("operation publication guard", p.RegisterPublicationGuard(p))
	}
	p.CallPolicies, err = callpolicy.Open(perRequest)
	keep("call policies", err)
	var shared []usage.Option
	if cfg.Backends.Counters != nil {
		shared = append(shared, usage.WithCounters(cfg.Backends.Counters))
	}
	p.Usage, err = usage.Open(perRequest, shared...)
	keep("usage", err)
	p.AuditReferences, err = auditrefs.Open(perRequest)
	keep("audit references", err)
	p.Links, err = sessionlinks.Open(perRequest)
	keep("session links", err)
	// A log at its cap makes room from what its workspace's retention has
	// already passed before it refuses a record.
	p.Audit, err = audit.Open(perRequest, audit.WithSharding(cfg.ShardAuditCounts), audit.WithMaxRecords(cfg.AuditRecords), audit.WithRetention(p.inboxRetention))
	keep("audit", err)
	p.ReadAudit, err = readaudit.Open(perRequest, readaudit.WithSharding(cfg.ShardAuditCounts), readaudit.WithMaxRecords(cfg.ReadAuditRecords), readaudit.WithRetention(p.inboxRetention))
	keep("read audit", err)
	p.Inbox, err = inbox.OpenStore(perRequest)
	keep("inbox", err)
	p.Artifacts, err = artifacts.Open(perRequest)
	keep("artifacts", err)
	keep("settings", p.settings.open(perRequest))
	if len(errs) == 0 {
		// Projects once lived in settings; they move before anything reads
		// either.
		keep("projects", p.migrateProjects())
	}
	if len(errs) == 0 {
		// The baseline becomes the workspace's default, on the root the
		// projects' move may just have written.
		keep("agents", p.migrateBaseline())
	}

	p.Clients, p.secrets = cfg.Clients, cfg.Secrets
	if p.Clients == nil {
		p.Clients, err = clients.Open(perRequest)
		keep("clients", err)
	}
	if p.secrets == nil {
		p.secrets, err = clients.OpenSecrets(perRequest)
		keep("client secrets", err)
	}
	// People's values are kept where client secrets are, and guarded the
	// same way.
	p.Credentials, err = credentials.Open(perRequest, p.secrets)
	keep("credentials", err)
	if err == nil && cfg.RequirePrimaryPerson {
		p.Credentials.RequirePerson(p.People.RequireActive)
	}
	p.Accounts = accounts.Open(perRequest)
	p.connectionHealth = state.NewTable[connectionObservation](perRequest, "connection_health")
	p.deliveryFailures = state.NewTable[deliveryFailure](perRequest, "delivery_failures")
	p.egressPauses = state.NewTable[egressguard.Pause](perRequest, "egress_pauses")
	p.memoryFailures = egressguard.NewMemoryFailures()
	// A nil table counts nothing, so automatic review would never pause:
	// without a store, the count is kept in memory.
	reviews := perRequest
	if reviews == nil {
		reviews = state.NewMemory()
	}
	p.pullReviews = state.NewTable[PullReview](reviews, "pull_reviews")
	// Who was told how to link is kept with the reviews' count, in memory
	// without a store, so a note is still sent once.
	p.linkPrompts = state.NewTable[linkPrompt](reviews, "link_prompts")
	// One summary per conversation, its text bounded (threads.MaxSummary)
	// and its source too (maxSummarySource), kept with the reviews' count.
	p.histories = state.NewTable[historyRecord](reviews, "history_summaries")
	p.jobRecords = state.NewTable[HousekeepingRun](reviews, "housekeeping_records")
	p.shadows = state.NewTable[shadowRecord](reviews, "system_event_shadows")
	p.approvalClaims = reviews
	p.agentMail = state.NewTable[agentMailbox](reviews, "agent_mail")
	p.sessionMessages = state.NewTable[messageSessionLog](reviews, "session_messages")
	// What an answer decides before the runtime wakes its run, read by
	// whichever process resumes or judges the run (answer_notes.go).
	p.approved = newApprovedCalls(reviews, p.now)
	p.grants = newPendingGrants(reviews, p.now)
	p.RepoSettings = reposettings.Open(perRequest)
	if cfg.ConnectionAuth != nil {
		connectionConfig := *cfg.ConnectionAuth
		if cfg.RequirePrimaryPerson {
			connectionConfig.CheckPerson = p.People.RequireActive
			connectionConfig.RequireMCPAccounts = true
		}
		connectionConfig.OnAuthFailure = p.RecordConnectionAuthFailure
		connectionConfig.OnAuthRecovered = p.ResolveConnectionAuthFailure
		if connectionConfig.Log == nil {
			connectionConfig.Log = p.log
		}
		p.ConnectionAuth, err = connectionauth.New(perRequest, connectionConfig)
		keep("connection authorization", err)
	}
	keep("GitHub installation", p.configureGitHubInstall(perRequest, cfg.GitHubInstall))
	return errors.Join(errs...)
}
