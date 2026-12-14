package platform

import (
	"context"
	"os"
	"sync"
	"time"

	"github.com/urmzd/humagen/internal/wire"

	sdktypes "github.com/urmzd/humagen-sdk/agent/types"
	"github.com/urmzd/humagen-sdk/orchestration/address"
	"github.com/urmzd/humagen-sdk/orchestration/bus"
	"github.com/urmzd/humagen-sdk/orchestration/event"
	"github.com/urmzd/humagen-sdk/orchestration/isolation"
	"github.com/urmzd/humagen-sdk/orchestration/runtime"
	"github.com/urmzd/humagen-sdk/orchestration/turn/native"

	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/call"
	"github.com/urmzd/humagen/pkg/clients"
	"github.com/urmzd/humagen/pkg/runs"
	"github.com/urmzd/humagen/pkg/threads"
)

// SurfaceAnswered reports whether a client has an answer on record at a
// place on its surface: the thread a run answered in, or the answer's own
// message. A reply there continues it and a reaction there finds its run.
func (p *Platform) SurfaceAnswered(tenant, client string, at address.Address) bool {
	c, err := p.Clients.Get(tenant, client)
	return err == nil && p.continueSurface(c, at)
}

// UseTool calls one of a turn's file tools the way the agent loop would, and
// returns what the tool reported on the run's stream.
func (p *Platform) UseTool(ctx context.Context, req runtime.Request, name string, args map[string]any) (string, []event.Action, error) {
	var reported []event.Action
	tools, err := p.registryTools()(req, func(a event.Action) error {
		reported = append(reported, a)
		return nil
	})
	if err != nil {
		return "", nil, err
	}
	tool, err := tools.Lookup(name)
	if err != nil {
		return "", nil, err
	}
	out, err := tool.Execute(ctx, args)
	return out, reported, err
}

// ToolDescription is how a turn's tool describes itself to the model.
func (p *Platform) ToolDescription(req runtime.Request, name string) (string, error) {
	tools, err := p.registryTools()(req, func(event.Action) error { return nil })
	if err != nil {
		return "", err
	}
	tool, err := tools.Lookup(name)
	if err != nil {
		return "", err
	}
	return tool.Definition().Description, nil
}

// Claim is the claim a turn of req makes on an instance, on ctx, as the
// runtime would put it there; release it when the turn is over.
func (p *Platform) Claim(ctx context.Context, req runtime.Request) (context.Context, *isolation.Run) {
	run := p.runInstances(ctx, req)
	return isolation.WithRun(ctx, run), run
}

// SandboxDir is where a conversation's files are.
func (p *Platform) SandboxDir(tenant, thread string) string { return p.sandboxDir(tenant, thread) }

// SweepSandboxes runs the retention sweep now.
func (p *Platform) SweepSandboxes() { p.sweepSandboxes() }

// Age makes a conversation's files look untouched since a time.
func (p *Platform) Age(tenant, thread string, at time.Time) error {
	return os.Chtimes(p.sandboxDir(tenant, thread), at, at)
}

// ConnectorTools is the client actions a turn would be given.
func (p *Platform) ConnectorTools(req runtime.Request) (native.Tools, error) {
	return p.connectorTools(req, func(event.Action) error { return nil })
}

// Redeliver hands the platform an event again, as the bus may.
func (p *Platform) Redeliver(ctx context.Context, e event.Envelope) { p.observe(ctx, e) }

// Reconcile runs one pass of the ledger reconciler now.
func (p *Platform) Reconcile(ctx context.Context) { p.reconcile(ctx) }

// Retry asks a failed turn again, as pressing Retry on it in the inbox does,
// without the inbox's check that the part is still open: as two presses
// racing each other would.
func (p *Platform) Retry(ctx context.Context, who auth.Principal, runID string) (runs.Run, error) {
	return p.retry(ctx, who, runID)
}

// Ended acts on a run's ending again, as a second report of it would.
func (p *Platform) Ended(ctx context.Context, run runs.Run) { p.endNow(ctx, run) }

// CallApproval is callApproval, the decision the call tool will ask orchestration to
// hold a call on.
func (p *Platform) CallApproval(tenant, caller, callee string) (bool, []string, bool, time.Duration) {
	return p.callApproval(tenant, caller, callee)
}

// CallApproved makes a call as the call tool will once a person approved it.
func (p *Platform) CallApproved(ctx context.Context, tenant, runID string, req call.Request) (runs.Run, error) {
	return p.call(withApprovedCall(ctx, req.Agent), tenant, runID, req, false, nil)
}

// CallTargets is what the agent tool offers a caller's run.
func (p *Platform) CallTargets(tenant, runID, caller string, spawn []string) []string {
	return p.callTargets(tenant, runID, caller, spawn)
}

// CallToolApproval asks the call tool a turn would get whether a call needs
// approval, as the runtime's approval gate does.
func (p *Platform) CallToolApproval(req runtime.Request, args map[string]any) (native.ApprovalRequest, bool) {
	return declaredApproval(req, p.toolDeclaration(ToolAgent), sdktypes.ToolCallPart{Name: ToolAgent, Arguments: args})
}

// LandFor is who answers an untagged message a client raised where nothing
// names an agent to, as stamp asks, in the client's home.
func (p *Platform) LandFor(ctx context.Context, c clients.Client, text string) ([]Answerer, error) {
	project, channel, _ := p.filedFor(c.Tenant, c, "")
	return p.landFor(ctx, c, p.clientPlace(c, project, channel, ""), text)
}

// DelayRecord holds every run between being accepted and being recorded, as
// a loaded machine can, so what a run does at once comes first. It is set
// before any run starts.
func (p *Platform) DelayRecord(d time.Duration) {
	p.afterAccept = func(event.Envelope) { time.Sleep(d) }
}

// AfterAccept runs fn between each run's acceptance and its record, with
// the run's locks and this process's admission held, as a slow record would.
func (p *Platform) AfterAccept(fn func(event.Envelope)) { p.afterAccept = fn }

// Untagged is the agent of a message a client's in-process connector raises
// naming no agent: none, which stamp resolves where the run is filed.
const Untagged = ""

// SeatPeer puts a connector of the test's own in place of the one a
// client's record built, as the platform runs a connector in process.
// What it raises is stamped as that client's.
func (p *Platform) SeatPeer(tenant, id string, peer Peer) error {
	c, err := p.Clients.Get(tenant, id)
	if err != nil {
		return err
	}
	p.seat(c, &seat{client: c, peer: peer})
	return nil
}

// HousekeepingTag is what a hook sends for a turn at a place: a run of
// origin system, read where the turn is.
func HousekeepingTag(tenant, id, agent string, turn Place) event.Envelope {
	return wire.NewEvent(wire.Raise{ID: id, Tenant: tenant, Agent: agent, Origin: runs.OriginSystem, Text: "title it", At: time.Now(), Context: map[string]string{metaPlaceProject: turn.Project, metaPlaceThread: turn.Thread}})
}

// RetainInbox runs one pass of inbox retention, as the platform's loop does
// every hour.
func (p *Platform) RetainInbox() { p.retainInbox(context.Background()) }

// SkillNamesOf is the names of the skills the runs a message starts are told
// to use, as a retry, which names no client, finds them.
func (p *Platform) SkillNamesOf(tenant string, th threads.Thread, m threads.Message) []string {
	var out []string
	for _, s := range p.skillsOfMessage(tenant, th, m, "") {
		out = append(out, s.Name)
	}
	return out
}

// BeforeCarryOut runs fn after each message is posted and before what it
// starts is decided, as a share landing then would.
func (p *Platform) BeforeCarryOut(fn func()) { p.beforeCarryOut = fn }

// BeforeQuestionKept runs fn after a question's message is found missing
// and built, and before it is kept, as a slow raise would.
func (p *Platform) BeforeQuestionKept(fn func()) { p.beforeQuestionKept = fn }

// BeforeMentionCalls runs fn once, before the platform next decides which of
// a message's mentioned agents it may call.
func (p *Platform) BeforeMentionCalls(fn func()) {
	var once sync.Once
	p.beforeMentionCalls = func() { once.Do(fn) }
}

// Ingest hands the platform an event a trigger published, as the tags loop
// does.
func (p *Platform) Ingest(ctx context.Context, e event.Envelope) { p.ingest(ctx, e) }

// ResolveSkills composes a request's pinned skills as a turn does, placing
// their supporting files for a model that reads this host's files, and
// ReleaseTurn gives back what the turn took.
func (p *Platform) ResolveSkills(req runtime.Request) (runtime.Request, error) {
	return withSkills(req, p.hostSkillFiles)
}

func (p *Platform) ReleaseTurn(req runtime.Request) { p.releaseTurn(req) }

// SetPersonCommandTimeout shortens how long a person's command may run.
func (p *Platform) SetPersonCommandTimeout(d time.Duration) { p.personCommands.timeout = d }

// SetImageCheckTimeout bounds one image's pull and first start to d, and
// returns what puts it back.
func SetImageCheckTimeout(d time.Duration) (restore func()) {
	was := imageCheckTimeout
	imageCheckTimeout = d
	return func() { imageCheckTimeout = was }
}

// SetImageBeats sets how often a check under way says so, how long a
// silent one is before it counts as stranded, and how often a process looks
// for those. It returns what puts them back.
func SetImageBeats(every, stale, sweep time.Duration) (restore func()) {
	wasEvery, wasStale, wasSweep := imageBeatEvery, imageBeatStale, imageSweepEvery
	imageBeatEvery, imageBeatStale, imageSweepEvery = every, stale, sweep
	return func() { imageBeatEvery, imageBeatStale, imageSweepEvery = wasEvery, wasStale, wasSweep }
}

// SweepImages resumes checks that have no active process.
func SweepImages(p *Platform) {
	p.adoptStrandedChecks()
}

// SessionDigest is the digest a session's runs and a person's commands
// lease, or why they are refused one.
func SessionDigest(p *Platform, tenant, thread string) (string, error) {
	img, err := p.imageOf(tenant, thread)
	return img.Digest, err
}

// QuickToolSeedRetries makes a provider that was unreachable at start be
// asked again every few milliseconds, for the length of the test.
func QuickToolSeedRetries(t interface{ Cleanup(func()) }) {
	first, most := toolSeedRetry, toolSeedRetryMax
	toolSeedRetry, toolSeedRetryMax = 20*time.Millisecond, 50*time.Millisecond
	t.Cleanup(func() { toolSeedRetry, toolSeedRetryMax = first, most })
}

// ScoreOnline scores a finished run against its online checks, as the hook
// a run's end calls does.
func (p *Platform) ScoreOnline(run runs.Run) error { return p.scoreOnline(run) }

// WaitTitles returns once every session title being generated is kept or
// dropped.
func (p *Platform) WaitTitles() { p.titling.Wait() }

// WaitTriage waits for the triage agents being asked about alerts.
func (p *Platform) WaitTriage() { p.triaging.Wait() }

// CleanTitle is cleanTitle, for tests.
func CleanTitle(answer string) string { return cleanTitle(answer) }

// ThinTitle is thinTitle, for tests.
func ThinTitle(text string) bool { return thinTitle(text) }

// ClientAction calls a client's connector action from source, as a run's
// tool call reaches it, and returns the action's summary.
func (p *Platform) ClientAction(ctx context.Context, tenant, client, name string, source address.Address, args string) (string, error) {
	for _, s := range p.surfaces {
		st := s.seat(tenant, client)
		if st == nil {
			continue
		}
		for _, a := range st.peer.Actions() {
			if a.Name == name {
				r, err := a.Invoke(ctx, source, []byte(args))
				return r.Summary, err
			}
		}
	}
	return "", os.ErrNotExist
}

// BreakAnswerViews makes every answer's message fail to be read back once
// the answer is recorded.
func (p *Platform) BreakAnswerViews() { p.breakAnswerView = true }

// PrivateThread is privateThread: whether nothing of a conversation becomes
// project-wide.
func (p *Platform) PrivateThread(tenant, id string) bool { return p.privateThread(tenant, id) }

// HasHistorySummary reports whether a conversation keeps a summary of its
// oldest turns.
func (p *Platform) HasHistorySummary(tenant, thread string) bool {
	_, err := p.histories.Lookup(tenant, thread)
	return err == nil
}

// AfterTurn starts the housekeeping a finished turn calls for, as its
// completion does, and as a completion done again does once more.
func (p *Platform) AfterTurn(ctx context.Context, turn runs.Run) error {
	if err := p.titleAgentAfter(ctx, turn); err != nil {
		return err
	}
	if err := p.queueSummary(ctx, turn); err != nil {
		return err
	}
	return p.afterTurn(ctx, turn)
}

// HandleSystemEvent hands d to the handler of the system event group named
// group, as the bus would, again or for the first time.
func (p *Platform) HandleSystemEvent(ctx context.Context, group string, d bus.Delivery) error {
	for _, g := range p.systemGroups() {
		if g.name == group {
			return g.handle(ctx, d)
		}
	}
	return ErrNotDead
}

// SystemEventGroups are the system event groups' names.
func (p *Platform) SystemEventGroups() []string {
	var out []string
	for _, g := range p.systemGroups() {
		out = append(out, g.name)
	}
	return out
}

// Broker is the platform's bus.
func (p *Platform) Broker() bus.Bus { return p.broker }

// ShadowReportOf is the switch-over's comparison for one event.
func (p *Platform) ShadowReportOf(tenant, key string) (ShadowReport, error) {
	return p.shadowReport(tenant, key)
}

// NameSessionNow names a session from in now, as the naming group does.
func (p *Platform) NameSessionNow(ctx context.Context, tenant string, th threads.Thread, in TitleInput) error {
	return p.nameSessionNow(ctx, tenant, th, in)
}

// SettleWorkspaceAlerts runs one maintenance pass's workspace alerts.
func (p *Platform) SettleWorkspaceAlerts(ctx context.Context, tenant string) error {
	all, err := p.Alerts.Alerts(tenant)
	if err != nil {
		return err
	}
	return p.settleWorkspaceAlerts(ctx, tenant, all)
}

// LoadableSkillNames is the names of the skills a turn of req may load
// (loadablePinned), and NativeProvider names provider as a turn whose
// models run web search themselves names it (withNativeTools).
func (p *Platform) LoadableSkillNames(req runtime.Request) []string {
	var out []string
	for _, s := range p.loadablePinned(req) {
		out = append(out, s.Name)
	}
	return out
}

func NativeProvider(provider string) string { return nativeRef([]string{"web_search"}, provider) }

// UsedOutsideTools reports whether a turn reached outside the workspace with
// tools, the rule a person's memory learns from it by.
func (p *Platform) UsedOutsideTools(ctx context.Context, run runs.Run) bool {
	return p.usedOutsideTools(ctx, run)
}
