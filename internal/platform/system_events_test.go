package platform_test

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/urmzd/humagen-sdk/agent/agenttest"
	sdktypes "github.com/urmzd/humagen-sdk/agent/types"
	"github.com/urmzd/humagen-sdk/orchestration/bus"
	"github.com/urmzd/humagen-sdk/orchestration/event"
	"github.com/urmzd/humagen-sdk/orchestration/turn/native"

	"github.com/urmzd/humagen/internal/platform"
	"github.com/urmzd/humagen/pkg/alerts"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/runs"
	"github.com/urmzd/humagen/pkg/state/statetest"
	"github.com/urmzd/humagen/pkg/threads"
)

// dispatch puts one event's job on hook, shadow or bus in the workspace,
// keeping the rest of its settings.
func dispatch(t *testing.T, p *platform.Platform, key, mode string) {
	t.Helper()
	s := p.Settings(tenant)
	events := map[string]platform.EventSetting{}
	for k, v := range s.Events {
		events[k] = v
	}
	v, chosen := events[key]
	if !chosen && key == platform.EventSummaryDue {
		// A dispatch-only edit preserves the inherited memory agent.
		v = s.Event(key)
	}
	v.Dispatch = mode
	events[key] = v
	s.Events = events
	if err := p.SetSettings(t.Context(), tenant, s); err != nil {
		t.Fatalf("dispatch %s on %s: %v", key, mode, err)
	}
}

// approvalRuns are the approval runs a workspace holds.
func approvalRuns(p *platform.Platform) []runs.Run {
	var out []runs.Run
	for _, r := range p.Runs.List(tenant, 1000) {
		if r.Origin == runs.OriginSystem && r.Agent == platform.BuiltinApprover {
			out = append(out, r)
		}
	}
	return out
}

// parkedEvent is the run.parked.v1 a run parked on its question with, as
// the approval group reads it.
func parkedEvent(t *testing.T, p *platform.Platform, run runs.Run) bus.Delivery {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	s, err := p.Broker().Subscribe(ctx, bus.Subscription{Tenant: tenant, Channels: []string{"humagen://"}, Types: []string{event.TypeParked}, Run: run.ID})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	e, err := s.Recv(ctx)
	if err != nil {
		t.Fatalf("no parked event for %s: %v", run.ID, err)
	}
	return bus.Delivery{Event: e, Pos: 1}
}

// heldInAuto stages the approval scenario with the approval group's
// dispatch set, and returns the run parked on its held call.
func heldInAuto(t *testing.T, mode string, answers ...string) (*platform.Platform, *cast, runs.Run) {
	t.Helper()
	p, c, first := judged(t, selfApproving, answers...)
	dispatch(t, p, platform.EventCallHeld, mode)
	if _, err := p.SetApprovalMode(admin, first.Thread, threads.ApprovalAuto); err != nil {
		t.Fatal(err)
	}
	return p, c, next(t, p, first)
}

const allowed = `{"decision": "allow", "reason": "The person asked lead to check it.", "references": ["admin: Check it"]}`

// On the bus the approval group decides a held call in an Auto session, and
// the hook does not.
func TestTheApprovalGroupDecidesAHeldCallOnTheBus(t *testing.T) {
	p, c, second := heldInAuto(t, platform.DispatchBus, allowed)
	await(t, p, second.ID, runs.Completed)
	if o := answeredFor(t, p, second.ID); o.Action != platform.ActApprove || o.By != admin.Subject {
		t.Fatalf("outcome = %+v", o)
	}
	if got := approvalRuns(p); len(got) != 1 {
		t.Fatalf("%d approval runs, want 1", len(got))
	}
	if asked := c.requests(platform.BuiltinApprover); len(asked) != 1 {
		t.Fatalf("the approval agent was asked %d times, want once", len(asked))
	}
}

// For each job, the hook and the group firing on one event, at once and
// again as after a lost lease, start exactly one run.
func TestAJobRunsOnceWhileBothPathsAreOn(t *testing.T) {
	t.Run("approval", func(t *testing.T) {
		p, c, second := heldInAuto(t, platform.DispatchBus, allowed, allowed, allowed)
		parked := parkedEvent(t, p, second)
		var wg sync.WaitGroup
		for range 3 {
			wg.Go(func() { _ = p.HandleSystemEvent(t.Context(), "event:call-held", parked) })
		}
		wg.Wait()
		await(t, p, second.ID, runs.Completed)
		// After the run went on, a redelivered event starts nothing.
		if err := p.HandleSystemEvent(t.Context(), "event:call-held", parked); err != nil {
			t.Fatal(err)
		}
		if got := approvalRuns(p); len(got) != 1 {
			t.Fatalf("%d approval runs, want 1", len(got))
		}
		if asked := c.requests(platform.BuiltinApprover); len(asked) != 1 {
			t.Fatalf("the approval agent was asked %d times, want once", len(asked))
		}
		within(t, "one usage entry for the approval", func() bool {
			got := approvalRuns(p)
			return len(got) == 1 && got[0].Status == runs.Completed
		})
	})
	t.Run("naming", func(t *testing.T) {
		var calls atomic.Int32
		p, th := namedSession(t, &calls)
		var wg sync.WaitGroup
		for range 4 {
			wg.Go(func() {
				_ = p.NameSessionNow(t.Context(), tenant, th, platform.TitleInput{Message: "Plan the spring harbour festival budget", Key: "first"})
			})
		}
		wg.Wait()
		if n := calls.Load(); n != 1 {
			t.Fatalf("the session was named %d times, want once", n)
		}
	})
}

// namedSession is a session with a placeholder title in a workspace whose
// titler counts its calls.
func namedSession(t *testing.T, calls *atomic.Int32) (*platform.Platform, threads.Thread) {
	t.Helper()
	c := &cast{says: map[string][][]sdktypes.Delta{"lead": {say("Sure.")}}}
	p := stage(t, c, platform.Config{Titler: func(string, string) platform.Titler {
		return platform.TitlerFunc(func(context.Context, platform.TitleInput) (string, error) {
			calls.Add(1)
			return "Harbour festival budget", nil
		})
	}})
	th, err := p.Threads.Create(tenant, threads.Thread{Title: "Plan the spring", TitleSource: threads.TitlePlaceholder, CreatedBy: admin.Subject,
		Channel: "general", Visibility: threads.Private, Default: "lead", Agents: []string{"lead"}, Session: &threads.SessionIdentity{Agent: "lead", Parent: "console://x"}}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return p, th
}

// A session is named once whichever path asks first.
func TestASessionIsNamedOnceWhileBothPathsAreOn(t *testing.T) {
	var calls atomic.Int32
	p, th := namedSession(t, &calls)
	in := platform.TitleInput{Message: "Plan the spring harbour festival budget", Key: "first"}
	for range 2 {
		if err := p.NameSessionNow(t.Context(), tenant, th, in); err != nil {
			t.Fatal(err)
		}
	}
	got, err := p.Threads.Get(tenant, th.ID)
	if err != nil || got.Title != "Harbour festival budget" || got.TitleSource != threads.TitleGenerated {
		t.Fatalf("thread = %+v, %v", got, err)
	}
	if n := calls.Load(); n != 1 {
		t.Fatalf("named %d times, want once", n)
	}
	page, _, err := p.HousekeepingRuns(t.Context(), admin, platform.HousekeepingNaming, "")
	if err != nil || len(page) != 1 || page[0].Produced != "Harbour festival budget" || page[0].Session != th.ID {
		t.Fatalf("naming records = %+v, %v", page, err)
	}
}

// In shadow the group records the run it would start and starts nothing:
// the hook's run is the only one, and the report matches it.
func TestAShadowGroupStartsNothing(t *testing.T) {
	p, c, second := heldInAuto(t, platform.DispatchShadow, allowed, allowed)
	await(t, p, second.ID, runs.Completed)
	if asked := c.requests(platform.BuiltinApprover); len(asked) != 1 {
		t.Fatalf("the approval agent was asked %d times, want once, by the hook", len(asked))
	}
	var report platform.ShadowReport
	within(t, "the shadow record matched the hook's run", func() bool {
		var err error
		report, err = p.ShadowReportOf(tenant, platform.EventCallHeld)
		return err == nil && report.Matched == 1
	})
	if len(report.Extra) != 0 || len(report.Missing) != 0 {
		t.Fatalf("report = %+v, want one match and nothing else", report)
	}
}

// A question no person answers, here one a dry run parks on, never gets an
// inbox item, so the approval group in shadow decides nothing for it and
// moves on. Waiting for the item held every approval event behind it until
// the event was set aside.
func TestAQuestionNoPersonAnswersDoesNotHoldTheApprovalGroup(t *testing.T) {
	p, _, first := judged(t, selfApproving, allowed)
	dispatch(t, p, platform.EventCallHeld, platform.DispatchShadow)
	if _, err := p.SetApprovalMode(admin, first.Thread, threads.ApprovalAuto); err != nil {
		t.Fatal(err)
	}
	dry, err := p.Converse(t.Context(), tenant, platform.Turn{ID: "api-dry", Agent: "lead", Text: "Check it", After: first.ID, Actor: event.Actor{ID: admin.Subject}, DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	await(t, p, dry.ID, runs.Parked)
	within(t, "the approval group moved past the dry run's question", func() bool {
		status, err := p.HousekeepingEvents(t.Context(), admin)
		if err != nil {
			return false
		}
		for _, e := range status {
			if e.Key == platform.EventCallHeld && e.Group != nil {
				return e.Group.Pending == 0 && len(e.Group.Dead) == 0
			}
		}
		return false
	})
	if got := approvalRuns(p); len(got) != 0 {
		t.Fatalf("%d approval runs for a dry run's question, want none", len(got))
	}
}

// A redelivered event starts nothing new: at-least-once runs a job once.
func TestARedeliveredEventStartsNothingNew(t *testing.T) {
	p, c, second := heldInAuto(t, platform.DispatchBus, allowed, allowed)
	await(t, p, second.ID, runs.Completed)
	parked := parkedEvent(t, p, second)
	for range 2 {
		if err := p.HandleSystemEvent(t.Context(), "event:call-held", parked); err != nil {
			t.Fatal(err)
		}
	}
	if got := approvalRuns(p); len(got) != 1 {
		t.Fatalf("%d approval runs, want 1", len(got))
	}
	if asked := c.requests(platform.BuiltinApprover); len(asked) != 1 {
		t.Fatalf("the approval agent was asked %d times, want once", len(asked))
	}
}

// A session's first write publishes session.started.v1, and a write that
// does not happen publishes nothing.
func TestAStateWriteAndItsEventCommitTogether(t *testing.T) {
	c := &cast{says: map[string][][]sdktypes.Delta{"lead": {say("Sure.")}}}
	p := stage(t, c, platform.Config{})
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	s, err := p.Broker().Subscribe(ctx, bus.Subscription{Tenant: tenant, Channels: []string{"humagen://"}, Types: []string{event.TypeSessionStarted}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	th := threads.Thread{ID: "th-00000000000000a1", Title: "One", CreatedBy: admin.Subject, Channel: "general", Visibility: threads.Private, Default: "lead", Agents: []string{"lead"}, Session: &threads.SessionIdentity{Agent: "lead", Parent: "console://x"}}
	if _, err := p.Threads.Create(tenant, th, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Threads.Create(tenant, th, time.Now()); err == nil {
		t.Fatal("a second session with the same id was made")
	}
	e, err := s.Recv(ctx)
	if err != nil {
		t.Fatal(err)
	}
	body, ok := e.Data.(event.SessionStarted)
	if !ok || body.Session != "th-00000000000000a1" || body.Agent != "lead" || e.Tenant != tenant {
		t.Fatalf("published %s %+v", e.Type, e.Data)
	}
	short, stop := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer stop()
	if e, err := s.Recv(short); err == nil {
		t.Fatalf("the refused write published %s %+v", e.Type, e.Data)
	}
}

// An alert opened on the bus is labelled from its event by the triage
// group, and the label is listed under Alert Triage.
func TestAnAlertIsTriagedFromItsEventOnTheBus(t *testing.T) {
	p, _ := triaged(t, nil, nil, nil, "")
	dispatch(t, p, platform.EventAlertOpened, platform.DispatchBus)
	run := fail(t, p, "api-1", "secret question one")
	a := alertOf(t, p, run.ID, "the triage group labelled the alert", func(tr alerts.Triage) bool { return tr.Source == alerts.TriageRules })
	var page []platform.HousekeepingRun
	within(t, "the label was recorded", func() bool {
		page, _, _ = p.HousekeepingRuns(t.Context(), admin, platform.HousekeepingTriage, "")
		return len(page) == 1
	})
	if page[0].Alert != a.ID || page[0].Model != "rules" || page[0].Outcome != platform.JobDone {
		t.Fatalf("record = %+v", page[0])
	}
}

// An event that keeps failing is set aside after its last try, the group
// moves past it, and admins are told once a day. Sent again once it can be
// handled, it is no longer set aside.
func TestAnEventPastItsTriesIsDeadAndCommitted(t *testing.T) {
	c := &cast{says: map[string][][]sdktypes.Delta{"lead": {say("Sure.")}}}
	p := stage(t, c, platform.Config{EventGroupOptions: []bus.HandleOption{bus.WithTries(2), bus.WithBackoff(time.Millisecond, 2*time.Millisecond)}})
	dispatch(t, p, platform.EventSessionStarted, platform.DispatchBus)
	// A session with no message yet: the naming group asks for its event
	// again until its last try.
	th, err := p.Threads.Create(tenant, threads.Thread{ID: "th-00000000000000e1", Title: "Empty", TitleSource: threads.TitlePlaceholder, CreatedBy: admin.Subject,
		Channel: "general", Visibility: threads.Private, Default: "lead", Agents: []string{"lead"}, Session: &threads.SessionIdentity{Agent: "lead", Parent: "console://x"}}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	var dead platform.DeadEvent
	within(t, "the event was set aside", func() bool {
		status, err := p.HousekeepingEvents(t.Context(), admin)
		if err != nil {
			return false
		}
		for _, e := range status {
			if e.Key == platform.EventSessionStarted && e.Group != nil && len(e.Group.Dead) == 1 && e.Group.Pending == 0 {
				dead = e.Group.Dead[0]
				return true
			}
		}
		return false
	})
	if dead.Tries != 2 || dead.Type != event.TypeSessionStarted || !strings.Contains(dead.Error, "no message yet") {
		t.Fatalf("dead event = %+v", dead)
	}
	if err := p.SettleWorkspaceAlerts(t.Context(), tenant); err != nil {
		t.Fatal(err)
	}
	if err := p.SettleWorkspaceAlerts(t.Context(), tenant); err != nil {
		t.Fatal(err)
	}
	told := 0
	for _, a := range kept(p.Alerts.Alerts(tenant)) {
		if strings.HasPrefix(a.Rule, "workspace/events.dead/") && a.Open() {
			told++
		}
	}
	if told != 1 {
		t.Fatalf("admins were told %d times, want once for the day", told)
	}

	// Once the session has its message, sending the event again names it.
	if _, _, err := p.Threads.Post(tenant, th.ID, threads.Message{By: admin.Subject, Text: "Plan the spring harbour festival budget"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := p.RetryDeadEvent(t.Context(), auth.Principal{Subject: "ann", Tenant: tenant, Kind: auth.User, Roles: []auth.Role{auth.Admin}}, dead.ID); err != nil {
		t.Fatalf("RetryDeadEvent: %v", err)
	}
	if err := p.RetryDeadEvent(t.Context(), admin, dead.ID); err == nil {
		t.Fatal("an event no longer set aside was sent again")
	}
}

// A session that is never named, such as a specialist's child session,
// which is announced and never gets a message of its own, does not hold the
// naming group: a session behind it is named at once. Waiting for its first
// message held every naming event behind it for a minute.
func TestASessionNamedByNothingDoesNotHoldTheNamingGroup(t *testing.T) {
	var calls atomic.Int32
	c := &cast{says: map[string][][]sdktypes.Delta{"lead": {say("Sure.")}}}
	p := stage(t, c, platform.Config{Titler: func(string, string) platform.Titler {
		return platform.TitlerFunc(func(context.Context, platform.TitleInput) (string, error) {
			calls.Add(1)
			return "Harbour festival budget", nil
		})
	}})
	dispatch(t, p, platform.EventSessionStarted, platform.DispatchBus)
	session := func(id string, s threads.SessionIdentity) threads.Thread {
		return threads.Thread{ID: id, Title: "Untitled", TitleSource: threads.TitlePlaceholder, CreatedBy: admin.Subject,
			Channel: "general", Visibility: threads.Private, Default: "lead", Agents: []string{"lead"}, Session: &s}
	}
	parent, err := p.Threads.Create(tenant, session("th-00000000000000e3", threads.SessionIdentity{Agent: "lead", Parent: "console://x"}), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := p.Threads.Post(tenant, parent.ID, threads.Message{By: admin.Subject, Text: "Review the festival plan"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	// The specialist's session under it: announced, never posted to.
	if _, err := p.Threads.Create(tenant, session("th-00000000000000e4", threads.SessionIdentity{Agent: "lead", Parent: parent.ID, Label: "specialist"}), time.Now()); err != nil {
		t.Fatal(err)
	}
	th, err := p.Threads.Create(tenant, session("th-00000000000000e5", threads.SessionIdentity{Agent: "lead", Parent: "console://y"}), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := p.Threads.Post(tenant, th.ID, threads.Message{By: admin.Subject, Text: "Plan the spring harbour festival budget"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	within(t, "the session behind the child session was named", func() bool {
		got, err := p.Threads.Get(tenant, th.ID)
		return err == nil && got.Title == "Harbour festival budget"
	})
	child, err := p.Threads.Get(tenant, "th-00000000000000e4")
	if err != nil || child.Title != "Untitled" {
		t.Fatalf("the child session = %q, %v; want it left as it was", child.Title, err)
	}
}

// delayedApprovalBus leaves approval events unread before the first process
// stops. All events, cursors and run records use the actual Postgres backend.
type delayedApprovalBus struct{ *bus.Postgres }

func (b delayedApprovalBus) Consume(ctx context.Context, group string, sub bus.Subscription) (bus.GroupStream, error) {
	if group == "event:call-held" {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return b.Postgres.Consume(ctx, group, sub)
}

func TestTheApprovalGroupResumesAHeldCallAfterAPostgresRestart(t *testing.T) {
	pool := statetest.Pool(t)
	var heldID string
	t.Run("park", func(t *testing.T) {
		b, release, err := platform.OpenPostgres(t.Context(), pool)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = release() })
		broker := b.Bus.(*bus.Postgres)
		b.Bus = delayedApprovalBus{broker}
		p, _, first := judgedOn(t, b, selfApproving, [][]sdktypes.Delta{say(allowed)})
		dispatch(t, p, platform.EventCallHeld, platform.DispatchBus)
		if _, err := p.SetApprovalMode(admin, first.Thread, threads.ApprovalAuto); err != nil {
			t.Fatal(err)
		}
		held := next(t, p, first)
		heldID = held.ID
		await(t, p, heldID, runs.Parked)
		parkedEvent(t, p, held)
		sub := bus.Subscription{Tenant: tenant, Channels: []string{"humagen://"}, Types: []string{event.TypeParked}, Run: heldID}
		lag, err := broker.Lag(t.Context(), "event:call-held", sub)
		if err != nil || lag.Pending != 1 {
			t.Fatalf("durable parked events waiting for approval = %d, want 1 (err %v)", lag.Pending, err)
		}
		if got := approvalRuns(p); len(got) != 0 {
			t.Fatalf("approval ran before restart: %v", got)
		}
	})
	if t.Failed() {
		return
	}
	b, release, err := platform.OpenPostgres(t.Context(), pool)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = release() })
	cfg := platform.Config{
		Backends: b, Bus: b.Bus, OfflineHooks: true, TestBuiltinProvider: "offline", TestBuiltinModel: "offline",
		AgentOptions: []native.Option{native.WithProvider(native.ProviderOffline, func(spec native.Spec) (sdktypes.Provider, error) {
			answer := "Done."
			if spec.Name == platform.BuiltinApprover {
				answer = allowed
			}
			return &agenttest.FunctionModel{Fn: func(context.Context, []sdktypes.Message, []sdktypes.ToolDef, agenttest.Request) (agenttest.Response, error) {
				return agenttest.Response{Text: answer}, nil
			}}, nil
		})},
	}
	p, _ := runningWith(t, cfg)
	await(t, p, heldID, runs.Completed)
	if o := answeredFor(t, p, heldID); o.Action != platform.ActApprove || o.By != admin.Subject {
		t.Fatalf("approval after restart = %+v", o)
	}
	if got := approvalRuns(p); len(got) != 1 {
		t.Fatalf("got %d approval runs across restart, want one", len(got))
	}
}

// The notice group recovers an alert committed before its inbox projection.
// Redelivery uses the same transport row and retains the original audience.
func TestSessionAlertNoticeGroupProjectsOnce(t *testing.T) {
	p, th := namedSession(t, &atomic.Int32{})
	dispatch(t, p, platform.EventAlertOpened, platform.DispatchBus)
	a, err := p.Alerts.CreateSession(tenant, alerts.Alert{
		Session: th.ID, Title: "Review this", Priority: alerts.Urgent, Who: []string{admin.Subject}, At: time.Now(),
	})
	if err != nil {
		t.Fatal(err)
	}
	key := "alert:" + a.ID
	within(t, "the notice group recorded the inbox transport", func() bool { _, ok := p.Inbox.ByKey(tenant, key); return ok })
	first, _ := p.Inbox.ByKey(tenant, key)
	d := bus.Delivery{Event: event.Envelope{Tenant: tenant, Data: event.AlertOpened{Alert: a.ID, Kind: "session"}}}
	if err := p.HandleSystemEvent(t.Context(), "event:alert-notice", d); err != nil {
		t.Fatal(err)
	}
	again, ok := p.Inbox.ByKey(tenant, key)
	if !ok || again.ID != first.ID || len(again.Audience) != 1 || again.Audience[0] != admin.Subject {
		t.Fatalf("notice after redelivery: %+v", again)
	}
}

func TestSummaryHandlerInheritsMemoryOnlyUntilChosen(t *testing.T) {
	cfg := platform.Settings{MemoryAgent: "scribe"}
	if v := cfg.Event(platform.EventSummaryDue); v.Agent != "scribe" || v.Off {
		t.Fatalf("legacy summaries should inherit memory, got %+v", v)
	}
	cfg.Events = map[string]platform.EventSetting{platform.EventSummaryDue: {}}
	if v := cfg.Event(platform.EventSummaryDue); v.Agent != platform.BuiltinHousekeeper || v.Off {
		t.Fatalf("explicit default should use the built-in handler, got %+v", v)
	}
	if v := cfg.Event(platform.EventTurnEnded); v.Agent != "scribe" {
		t.Fatalf("summary selection changed memory to %+v", v)
	}
	cfg.Events[platform.EventSummaryDue] = platform.EventSetting{Agent: "summarizer"}
	if v := cfg.Event(platform.EventSummaryDue); v.Agent != "summarizer" {
		t.Fatalf("explicit summary handler lost, got %+v", v)
	}
}
