package platform

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/urmzd/humagen-sdk/orchestration/bus"
	"github.com/urmzd/humagen-sdk/orchestration/event"
	"github.com/urmzd/humagen-sdk/orchestration/runtime"

	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/alerts"
	"github.com/urmzd/humagen/pkg/audit"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/runs"
	"github.com/urmzd/humagen/pkg/state"
	"github.com/urmzd/humagen/pkg/threads"
)

// System events on the bus (RFC 0021, decision 9).
//
// Each system event's job reads the bus through a consumer group of its own,
// one for each tenant, with the SDK's retrying handler (bus.Handle): a
// failing event is tried again with a backoff, and after its last try it is
// kept dead for the group, which moves past it. An admin may send a dead
// event again (RetryDeadEvent).
//
//	event:call-held        run.parked.v1           Approval
//	event:alert-opened     alert.opened.v1         Alert Triage
//	event:turn-ended       run.completed.v1        Memory
//	event:alert-notice     alert.opened.v1         Inbox notices
//	event:summary-due      session.summary_due.v1  Summaries
//	event:session-naming   session.started.v1,     Session Naming
//	                       run.completed.v1
//
// What a group does follows its event's dispatch (EventSetting.Dispatch):
// with "hook" it reads and commits and does nothing; with "shadow" it runs
// the same decision the hook makes and records the run it would start
// (shadowRecord), starting nothing; with "bus" it starts the job, and the
// hook returns. A job's run is sys-<hook>-<key> on both paths, and an
// accepted run is never accepted again, so while both are on one event
// starts one run.
//
// A group reads its events beside the observer, which folds run events into
// the run index. A handler that reads a run the index has not folded up to
// the event yet (runs.Index.GetFolded) asks for the event again, and the
// group looks again on its own for a while (untilFolded) before the try
// fails. A run that has ended counts as folded: the ledger may end it before
// its final event is observed, and the index then folds nothing more.
//
// The platform's records announce themselves through the outbox: a session's
// first write publishes session.started.v1, and the write that raises an
// alert publishes alert.opened.v1, in the same transaction on Postgres
// (publishWith). A completed turn claims a pending summary extract and
// announces session.summary_due.v1 in the same transaction.

// Consumer group names, one for each system event's job.
const (
	groupCallHeld      = "event:call-held"
	groupAlertOpened   = "event:alert-opened"
	groupAlertNotice   = "event:alert-notice"
	groupTurnEnded     = "event:turn-ended"
	groupSessionNaming = "event:session-naming"
	groupSummary       = "event:summary-due"
)

// systemGroup is one system event's consumer group.
type systemGroup struct {
	name   string
	event  string
	types  []string
	handle func(ctx context.Context, d bus.Delivery) error
}

func (p *Platform) systemGroups() []systemGroup {
	return []systemGroup{
		{name: groupCallHeld, event: EventCallHeld, types: []string{event.TypeParked}, handle: p.onCallHeld},
		{name: groupAlertOpened, event: EventAlertOpened, types: []string{event.TypeAlertOpened}, handle: p.onAlertOpened},
		{name: groupAlertNotice, event: EventAlertOpened, types: []string{event.TypeAlertOpened}, handle: p.onAlertNotice},
		{name: groupTurnEnded, event: EventTurnEnded, types: []string{event.TypeCompleted}, handle: p.onTurnEnded},
		{name: groupSummary, event: EventSummaryDue, types: []string{event.TypeSessionSummaryDue}, handle: p.onSummaryDue},
		{name: groupSessionNaming, event: EventSessionStarted, types: []string{event.TypeSessionStarted, event.TypeCompleted}, handle: p.onSessionNaming},
	}
}

// groupSubscription is what a group reads in a tenant.
func (p *Platform) groupSubscription(g systemGroup, tenant string) bus.Subscription {
	return bus.Subscription{Tenant: tenant, Channels: p.channels(), Types: g.types}
}

// errNotFolded asks for an event again: the run index has not folded the
// run up to it yet.
var errNotFolded = errors.New("platform: the run index has not reached this event yet")

// errSessionEmpty asks for a session.started.v1 again: the session's first
// message, posted right after the session is made, is not there yet. It is
// not the run index, so untilFolded does not wait on it within a try; the
// bus's own backoff tries again.
var errSessionEmpty = errors.New("platform: the session has no message yet")

// errQuestionNotRaised asks for a run.parked.v1 again in shadow: the
// observer raises the question's inbox item on its own path, and it is not
// there yet. It is not the run index either, so untilFolded does not wait
// on it within a try. A question no person answers never gets one, and is
// not asked for (noPersonAnswers).
var errQuestionNotRaised = errors.New("platform: the question is not in the inbox yet")

// How long one try of a group's handler waits for the run index. The
// observer folds a run's events beside the group, seconds behind at most, so
// a handler that is told the index has not reached its event (errNotFolded)
// looks again on its own, with a growing pause, instead of failing the try.
// Each failed try spends one of the event's tries (bus.DefaultTries) and
// those are gone in 15 seconds, so an index a little behind made events
// dead. Past foldWait the try fails and the bus's own backoff takes over.
const (
	defaultFoldWait = 30 * time.Second
	foldPauseFirst  = 250 * time.Millisecond
	foldPauseMost   = 5 * time.Second
)

// untilFolded runs fn and, while it reports errNotFolded, runs it again
// after a pause that doubles, for at most the platform's fold wait
// (Config.FoldWait). Any other outcome, errSessionEmpty and
// errQuestionNotRaised among them, or the last errNotFolded, is the try's: a group holds its other events while it
// waits, so it waits only for the index, which is seconds behind.
func (p *Platform) untilFolded(fn func(ctx context.Context, d bus.Delivery) error) func(ctx context.Context, d bus.Delivery) error {
	wait := p.cfg.FoldWait
	if wait == 0 {
		wait = defaultFoldWait
	}
	return func(ctx context.Context, d bus.Delivery) error {
		deadline := time.Now().Add(wait)
		pause := foldPauseFirst
		for {
			err := fn(ctx, d)
			if !errors.Is(err, errNotFolded) || time.Now().Add(pause).After(deadline) {
				return err
			}
			t := time.NewTimer(pause)
			select {
			case <-ctx.Done():
				t.Stop()
				return err
			case <-t.C:
			}
			pause = min(2*pause, foldPauseMost)
		}
	}
}

// groupRestart is how long a group waits before it joins again after it
// stopped on an error of its own.
const groupRestart = 5 * time.Second

// runSystemGroup runs one group on a tenant until ctx ends. A group that
// stops on an error, one that could not record a dead event say, is joined
// again after a pause: the platform goes on.
func (p *Platform) runSystemGroup(ctx context.Context, tenant string, g systemGroup) error {
	if _, ok := p.broker.(bus.Groups); !ok {
		p.log.Warn("platform: the bus keeps no dead events, so system events stay on their hooks", "tenant", tenant, "group", g.name)
		return nil
	}
	opts := append([]bus.HandleOption{bus.WithOnFailure(func(f bus.Failure) {
		level := "will retry"
		if f.Dead {
			level = "dead"
		}
		p.log.Warn("platform: a system event could not be handled", "tenant", tenant, "group", f.Group, "event", f.Event.ID, "type", f.Event.Type, "try", f.Try, "outcome", level, "error", f.Err)
	})}, p.cfg.EventGroupOptions...)
	handle := p.untilFolded(g.handle)
	for {
		err := bus.Handle(ctx, p.broker, g.name, p.groupSubscription(g, tenant), handle, opts...)
		if ctx.Err() != nil {
			return nil
		}
		p.log.Error("platform: a system event group stopped; joining again", "tenant", tenant, "group", g.name, "error", err)
		t := time.NewTimer(groupRestart)
		select {
		case <-ctx.Done():
			t.Stop()
			return nil
		case <-t.C:
		}
	}
}

// onCallHeld is the approval group's handler: a run parked on questions in
// an Auto session has the event's agent decide each it may.
func (p *Platform) onCallHeld(ctx context.Context, d bus.Delivery) error {
	e := d.Event
	body, err := wire.LifecycleOf(e)
	if err != nil || len(body.Questions) == 0 {
		return nil
	}
	run, folded, err := p.Runs.GetFolded(e.Tenant, e.Run, e.Seq)
	if err != nil {
		if errors.Is(err, runs.ErrNotFound) {
			return errNotFolded
		}
		return err
	}
	if !folded {
		return errNotFolded
	}
	mode, err := p.dispatchAt(e.Tenant, EventCallHeld, e.Time)
	if err != nil || mode == DispatchHook {
		return err
	}
	for _, q := range body.Questions {
		if noPersonAnswers(run, q) {
			// It never gets an inbox item, so the hook decides nothing for
			// it either: one an evaluation or a dry run asked, say.
			continue
		}
		if mode == DispatchShadow {
			// The shadow decides as the hook did when the run parked:
			// the hook may have answered it by now.
			m, ok := p.Inbox.ByKey(run.Tenant, questionKey(run.ID, q.ID))
			if !ok {
				// The observer raises it on its own path.
				return errQuestionNotRaised
			}
			if err := p.shadowStart(ctx, e.Tenant, EventCallHeld, e.ID, func(ctx context.Context) error {
				return p.autoApprove(ctx, run, q, m)
			}); err != nil {
				return err
			}
			continue
		}
		// A question answered since, or a run that went on, is not asked.
		if _, waits := run.WaitsOn(q.ID); !waits || run.Status != runs.Parked {
			continue
		}
		m, err := p.raiseQuestion(ctx, run, q, "")
		if err != nil {
			return err
		}
		if err := p.autoApprove(ctx, run, q, m); err != nil {
			return err
		}
	}
	return nil
}

// onAlertOpened is the triage group's handler: the rules label the alert,
// then the event's agent is asked when one is chosen.
func (p *Platform) onAlertOpened(ctx context.Context, d bus.Delivery) error {
	e := d.Event
	body, ok := e.Data.(event.AlertOpened)
	if !ok || body.Alert == "" {
		return nil
	}
	a, err := p.Alerts.Alert(e.Tenant, body.Alert)
	if err != nil {
		if errors.Is(err, alerts.ErrNotFound) {
			return nil
		}
		return err
	}
	mode, err := p.dispatchAt(e.Tenant, EventAlertOpened, a.At)
	if err != nil || mode == DispatchHook {
		return err
	}
	if a.Kind == alerts.Suggestion {
		return nil
	}
	if mode == DispatchShadow {
		// The hook labels it and spends the rate; the shadow only records
		// the run the agent's ask would be.
		agent := p.eventAgent(e.Tenant, EventAlertOpened)
		if agent == "" {
			return nil
		}
		if a.RunID != "" {
			if run, err := p.Runs.Get(e.Tenant, a.RunID); err == nil && (run.Origin == runs.OriginSystem || IsEvaluation(run)) {
				return nil
			}
		}
		return p.keepShadow(e.Tenant, EventAlertOpened, e.ID, []string{runtime.RunID(e.Tenant, "sys-"+hookTriage+"-"+a.ID)})
	}
	return p.triageBatch(e.Tenant, []alerts.Alert{a})
}

// onAlertNotice projects a session alert to its original audience. Alerts
// that themselves project an inbox item already have a transport.
func (p *Platform) onAlertNotice(_ context.Context, d bus.Delivery) error {
	e := d.Event
	body, ok := e.Data.(event.AlertOpened)
	if !ok || body.Kind != "session" {
		return nil
	}
	a, err := p.Alerts.Alert(e.Tenant, body.Alert)
	if errors.Is(err, alerts.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if a.Kind != "session" || a.Session == "" || a.Projection != "" || a.View(p.now()).State != alerts.OpenState {
		return nil
	}
	mode, err := p.dispatchAt(e.Tenant, EventAlertOpened, a.At)
	if err != nil || mode != DispatchBus {
		return err
	}
	return p.inboxAlertCompletion(e.Tenant, a)
}

// turnOf is the run a run.completed.v1 event ended, once the index folded
// it, and false for one no housekeeping follows: not a person's root turn,
// a background or evaluation run, or one that did not complete.
func (p *Platform) turnOf(e event.Envelope) (runs.Run, bool, error) {
	run, folded, err := p.Runs.GetFolded(e.Tenant, e.Run, e.Seq)
	if err != nil {
		if errors.Is(err, runs.ErrNotFound) {
			return runs.Run{}, false, errNotFolded
		}
		return runs.Run{}, false, err
	}
	if !folded {
		return runs.Run{}, false, errNotFolded
	}
	ok := run.Origin == runs.OriginAPI && run.Parent == "" && run.Status == runs.Completed &&
		wire.Meta(run.Tag())[metaBackground] == "" && !IsEvaluation(run)
	return run, ok, nil
}

// onTurnEnded is the memory group's handler: a person's turn that ended
// has the memory agent propose notes.
func (p *Platform) onTurnEnded(ctx context.Context, d bus.Delivery) error {
	e := d.Event
	run, ok, err := p.turnOf(e)
	if err != nil || !ok {
		return err
	}
	mode, err := p.dispatchAt(e.Tenant, EventTurnEnded, run.CreatedAt)
	if err != nil || mode == DispatchHook {
		return err
	}
	if mode == DispatchShadow {
		return p.shadowStart(ctx, e.Tenant, EventTurnEnded, e.ID, func(ctx context.Context) error { return p.afterTurn(ctx, run) })
	}
	return p.afterTurn(ctx, run)
}

// onSummaryDue reads the exact extract the completed turn claimed. The
// event carries only its identifiers, never the text of a conversation.
func (p *Platform) onSummaryDue(ctx context.Context, d bus.Delivery) error {
	e := d.Event
	body, ok := e.Data.(event.SessionSummaryDue)
	if !ok {
		return nil
	}
	cfg, err := p.settings.get(e.Tenant)
	if err != nil {
		return err
	}
	v := cfg.Event(EventSummaryDue)
	if v.Off || v.Agent == "" {
		return nil
	}
	run, err := p.Runs.Get(e.Tenant, body.Turn)
	if err != nil {
		return err
	}
	if run.Thread != body.Session || run.Status != runs.Completed {
		return nil
	}
	mode, err := p.dispatchAt(e.Tenant, EventSummaryDue, run.CreatedAt)
	if err != nil || mode == DispatchHook {
		return err
	}
	rec, err := p.histories.Lookup(e.Tenant, body.Session)
	if errors.Is(err, state.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, b := range rec.Value.Branches {
		if b.Asked != run.ID || b.Through != body.Through {
			continue
		}
		if mode == DispatchShadow {
			return p.shadowStart(ctx, e.Tenant, EventSummaryDue, e.ID, func(ctx context.Context) error { return p.startSummary(ctx, run, v.Agent, b) })
		}
		if !b.Model && b.Source != "" {
			return p.startSummary(ctx, run, v.Agent, b)
		}
	}
	return nil
}

// onSessionNaming is the naming group's handler: a session that starts is
// named from its first message, a short one from its first answer, and a
// session named by a model is named again as its topic moves.
func (p *Platform) onSessionNaming(ctx context.Context, d bus.Delivery) error {
	e := d.Event
	shadow := func(at time.Time, fn func(ctx context.Context) error) error {
		mode, err := p.dispatchAt(e.Tenant, EventSessionStarted, at)
		if err != nil || mode == DispatchHook {
			return err
		}
		if mode == DispatchShadow {
			return p.shadowStart(ctx, e.Tenant, EventSessionStarted, e.ID, fn)
		}
		return fn(ctx)
	}
	if body, ok := e.Data.(event.SessionStarted); ok {
		th, err := p.Threads.Get(e.Tenant, body.Session)
		if err != nil {
			if errors.Is(err, threads.ErrNotFound) {
				return nil
			}
			return err
		}
		if !nameableAtStart(th) {
			// Nothing names it whatever its first message says, so nothing
			// waits for that message: a child session, such as a
			// specialist's, which is announced and never posted to, would
			// otherwise hold every naming event behind it.
			return nil
		}
		return shadow(th.CreatedAt, func(ctx context.Context) error {
			head, err := p.Threads.Summary(e.Tenant, th.ID)
			if err != nil {
				return err
			}
			if head.Messages == 0 {
				// The first message is posted right after the session is
				// made; a session that stays empty is named by nothing.
				if p.now().Sub(th.CreatedAt) < time.Minute {
					return errSessionEmpty
				}
				return nil
			}
			// The summary contains text even for a command. As on the
			// direct path, never send that text to the title model.
			first, err := p.Threads.Message(e.Tenant, th.ID, threads.MessageID(1))
			if err != nil {
				return err
			}
			if first.Command != nil {
				return nil
			}
			return p.nameSessionStarted(ctx, e.Tenant, th, head.First)
		})
	}
	run, ok, err := p.turnOf(e)
	if err != nil || !ok {
		return err
	}
	return shadow(run.CreatedAt, func(ctx context.Context) error { return p.nameAfterTurn(ctx, run) })
}

// shadowRecord is a run, or a naming, a group would have started while its
// job is dispatched in shadow: kept 7 days, keyed by event, day and run.
type shadowRecord struct {
	Event string    `json:"event"`
	Run   string    `json:"run"`
	From  string    `json:"from"`
	At    time.Time `json:"at"`
}

// shadowKey is in a context whose hook starts are recorded, not made.
type shadowKey struct{}

// shadowStarts collects what a shadowed decision would have started.
type shadowStarts struct{ ids []string }

// shadowing is the collector a context carries, nil when a start starts.
func shadowing(ctx context.Context) *shadowStarts {
	s, _ := ctx.Value(shadowKey{}).(*shadowStarts)
	return s
}

// shadowStart runs a job's decision with its starts recorded, not made,
// and keeps what it would have started.
func (p *Platform) shadowStart(ctx context.Context, tenant, key, from string, decide func(ctx context.Context) error) error {
	starts := &shadowStarts{}
	if err := decide(context.WithValue(ctx, shadowKey{}, starts)); err != nil {
		return err
	}
	return p.keepShadow(tenant, key, from, starts.ids)
}

// keepShadow keeps the shadow records of ids, once each.
func (p *Platform) keepShadow(tenant, key, from string, ids []string) error {
	if p.shadows == nil || len(ids) == 0 {
		return nil
	}
	now := p.now()
	b := p.shadows.Batch()
	for _, id := range ids {
		b.Put(tenant, shadowKeyOf(key, now, id), shadowRecord{Event: key, Run: id, From: from, At: now})
	}
	if err := b.Commit(); err != nil {
		return err
	}
	p.trimShadows(tenant, key, now)
	return nil
}

// shadowKeyOf files a shadow record under its event and its UTC day.
func shadowKeyOf(key string, at time.Time, id string) string {
	return key + "/" + at.UTC().Format("20060102") + "/" + id
}

// trimShadows drops a day of an event's shadow records once it leaves the
// week, a bounded page at a time.
func (p *Platform) trimShadows(tenant, key string, now time.Time) {
	old := key + "/" + now.UTC().AddDate(0, 0, -8).Format("20060102") + "/"
	page, _, err := p.shadows.List(tenant, state.Query{Prefix: old, Limit: 200})
	if err != nil || len(page) == 0 {
		return
	}
	b := p.shadows.Batch()
	for _, it := range page {
		b.Delete(tenant, it.Key)
	}
	_ = b.Commit()
}

// ShadowReport is the switch-over's third step for one event: over the
// last 7 days, the runs its hook started and the runs its group would have.
// The job is ready to flip when Missing and Extra are both empty.
type ShadowReport struct {
	// Recorded counts the shadow records read, at most maxShadowRead.
	Recorded int `json:"recorded"`
	// Matched counts the records whose run the hook started.
	Matched int `json:"matched"`
	// Extra are records whose run the hook never started, at most 20.
	Extra []string `json:"extra"`
	// Missing are runs the hook started that no record names, at most 20.
	Missing []string `json:"missing"`
}

// maxShadowRead bounds the records one report reads.
const maxShadowRead = 1000

// shadowReport compares an event's shadow records with the runs its job
// started by its hook over the last week.
func (p *Platform) shadowReport(tenant, key string) (ShadowReport, error) {
	out := ShadowReport{Extra: []string{}, Missing: []string{}}
	info, ok := systemEvent(key)
	if !ok || p.shadows == nil {
		return out, nil
	}
	recorded := map[string]bool{}
	now := p.now()
	for day := 0; day < 7 && out.Recorded < maxShadowRead; day++ {
		prefix := key + "/" + now.UTC().AddDate(0, 0, -day).Format("20060102") + "/"
		page, _, err := p.shadows.List(tenant, state.Query{Prefix: prefix, Limit: maxShadowRead - out.Recorded})
		if err != nil {
			return out, err
		}
		for _, it := range page {
			out.Recorded++
			recorded[it.Value.Run] = true
		}
	}
	ids := make([]string, 0, len(recorded))
	for id := range recorded {
		if strings.HasPrefix(id, "naming/") {
			if found, _ := p.namingKept(tenant, id); found {
				out.Matched++
			} else if len(out.Extra) < 20 {
				out.Extra = append(out.Extra, id)
			}
			continue
		}
		ids = append(ids, id)
	}
	for start := 0; start < len(ids); start += state.MaxList {
		batch := ids[start:min(start+state.MaxList, len(ids))]
		found, err := p.Runs.Many(tenant, batch)
		if err != nil {
			return out, err
		}
		for _, id := range batch {
			if _, ok := found[id]; ok {
				out.Matched++
			} else if len(out.Extra) < 20 {
				out.Extra = append(out.Extra, id)
			}
		}
	}
	// What the hook started: the job's own records of runs that ended.
	if info.Housekeeping != "" && p.jobRecords != nil {
		page, _, err := p.jobRecords.List(tenant, state.Query{Prefix: "job/" + info.Housekeeping + "/", Limit: maxShadowRead})
		if err != nil {
			return out, err
		}
		cutoff := now.Add(-keepJobRecords)
		for _, it := range page {
			r := it.Value
			if r.Run == "" || r.At.Before(cutoff) || recorded[r.Run] || !sameEventJob(key, r) {
				continue
			}
			if len(out.Missing) < 20 {
				out.Missing = append(out.Missing, r.Run)
			}
		}
	}
	return out, nil
}

// sameEventJob reports whether a record is of the work key's group does:
// the naming group's records are the title agent's runs, the memory
// group's the memory, conversation and summary runs.
func sameEventJob(key string, r HousekeepingRun) bool {
	switch key {
	case EventTurnEnded:
		return r.Job == HousekeepingMemory
	}
	return r.Event == key
}

// namingKept reports whether the naming a shadow record names was made.
func (p *Platform) namingKept(tenant, id string) (bool, error) {
	if p.jobRecords == nil {
		return false, nil
	}
	_, err := p.jobRecords.Lookup(tenant, id)
	if errors.Is(err, state.ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

// publishWith is the Join that publishes events with the write that makes
// what they announce: through the outbox in the write's transaction when
// the state and the bus share a database, and on the bus right after the
// write otherwise. The tenant is watched first, so its groups read it.
func (p *Platform) publishWith(events ...event.Envelope) state.Join {
	return func(ctx context.Context, tx pgx.Tx) error {
		for _, e := range events {
			p.watch(e.Tenant)
			var err error
			if tx != nil && p.outbox != nil {
				err = p.outbox.PublishTx(ctx, tx, e)
			} else {
				err = p.broker.Publish(ctx, e)
			}
			if err != nil {
				return fmt.Errorf("platform: announce %s: %w", e.Type, err)
			}
		}
		return nil
	}
}

// systemEnvelope is a system event on the tenant's own channel.
func systemEnvelope(tenant, id string, body event.Body, at time.Time) event.Envelope {
	return event.Envelope{
		ID: body.Type() + ":" + id, Source: wire.SourceOf("system", tenant), Type: body.Type(),
		Channel: wire.Channel(tenant), Tenant: tenant, Time: at, Data: body,
	}
}

// announceSession is the event that announces a session the threads store
// opens.
func (p *Platform) announceSession(tenant string, t threads.Thread) state.Join {
	body := event.SessionStarted{Session: t.ID, Project: t.Project, Actor: event.Actor{ID: t.CreatedBy}}
	if t.Session != nil {
		body.Agent, body.Parent = t.Session.Agent, t.Session.Parent
	}
	return p.publishWith(systemEnvelope(tenant, t.ID, body, t.CreatedAt))
}

// announceAlerts are the events that announce alerts the engine raises.
// A suggestion is announced too: what reads it decides.
func (p *Platform) announceAlerts(tenant string, raised []alerts.Alert) state.Join {
	events := make([]event.Envelope, 0, len(raised))
	for _, a := range raised {
		events = append(events, systemEnvelope(tenant, a.ID, event.AlertOpened{
			Alert: a.ID, Kind: string(a.Kind), Severity: string(a.Severity), Rule: a.Rule,
			Project: a.Project, Session: a.Session, Run: a.RunID, Agent: a.Agent,
		}, a.At))
	}
	return p.publishWith(events...)
}

// EventGroupStatus is how one system event's consumer group stands in a
// workspace: how far behind it is, its dead events and, while its job is in
// shadow, the comparison with its hook.
type EventGroupStatus struct {
	Group    string `json:"group"`
	Dispatch string `json:"dispatch"`
	// Pending and Oldest are what the group has not handled yet, and when
	// the oldest of it was published.
	Pending int       `json:"pending"`
	Oldest  time.Time `json:"oldest,omitzero"`
	// Behind is true for a group more than maxGroupLag behind.
	Behind bool `json:"behind"`
	// Dead are the newest of its dead events, at most maxDeadShown, and
	// DeadCount all of them.
	Dead      []DeadEvent   `json:"dead"`
	DeadCount int           `json:"dead_count"`
	Shadow    *ShadowReport `json:"shadow,omitempty"`
}

// DeadEvent is one event a group gave up on.
type DeadEvent struct {
	// ID names it for RetryDeadEvent: its group and its position.
	ID    string    `json:"id"`
	Type  string    `json:"type"`
	Error string    `json:"error"`
	Tries int       `json:"tries"`
	At    time.Time `json:"at"`
}

// Bounds on a group's status.
const (
	maxGroupLag  = 5 * time.Minute
	maxDeadShown = 20
)

// deadID names a dead event: its group and its position.
func deadID(group string, pos uint64) string { return group + "~" + strconv.FormatUint(pos, 10) }

// parseDeadID reads a dead event's name.
func parseDeadID(id string) (string, uint64, bool) {
	group, pos, ok := strings.Cut(id, "~")
	n, err := strconv.ParseUint(pos, 10, 64)
	if !ok || err != nil || n == 0 {
		return "", 0, false
	}
	for _, g := range []string{groupCallHeld, groupAlertOpened, groupAlertNotice, groupTurnEnded, groupSessionNaming, groupSummary} {
		if g == group {
			return group, n, true
		}
	}
	return "", 0, false
}

// groupStatus reads one event's group in a tenant.
func (p *Platform) groupStatus(ctx context.Context, tenant string, g systemGroup) (EventGroupStatus, error) {
	out := EventGroupStatus{Group: g.name, Dispatch: p.dispatchOf(tenant, g.event), Dead: []DeadEvent{}}
	graves, ok := p.broker.(bus.Groups)
	if !ok {
		return out, nil
	}
	lag, err := graves.Lag(ctx, g.name, p.groupSubscription(g, tenant))
	if err != nil {
		return out, err
	}
	out.Pending, out.Oldest, out.DeadCount = lag.Pending, lag.Oldest, lag.Dead
	out.Behind = !lag.Oldest.IsZero() && p.now().Sub(lag.Oldest) > maxGroupLag
	dead, err := graves.DeadEvents(ctx, g.name, tenant, 0, maxDeadShown)
	if err != nil {
		return out, err
	}
	for _, d := range dead {
		out.Dead = append(out.Dead, DeadEvent{ID: deadID(g.name, d.Pos), Type: d.Event.Type, Error: oneLine(d.Err, 300), Tries: d.Tries, At: d.At})
	}
	if out.Dispatch == DispatchShadow && g.name != groupAlertNotice {
		r, err := p.shadowReport(tenant, g.event)
		if err != nil {
			return out, err
		}
		out.Shadow = &r
	}
	return out, nil
}

// ErrNotDead reports a dead event that is not there: retried already, or
// never dead.
var ErrNotDead = errors.New("platform: no such dead event")

// RetryDeadEvent sends one of a group's dead events to its handler again.
// The tenant is the admin's own.
func (p *Platform) RetryDeadEvent(ctx context.Context, who auth.Principal, id string) error {
	group, pos, ok := parseDeadID(id)
	if !ok {
		return ErrNotDead
	}
	graves, isGroups := p.broker.(bus.Groups)
	if !isGroups {
		return ErrNotDead
	}
	for _, g := range p.systemGroups() {
		if g.name != group {
			continue
		}
		err := bus.Redeliver(ctx, graves, g.name, who.Tenant, pos, g.handle)
		if errors.Is(err, bus.ErrNotDead) {
			return ErrNotDead
		}
		after := map[string]string{"group": group, "position": strconv.FormatUint(pos, 10), "outcome": "handled"}
		if err != nil {
			after["outcome"], after["error"] = "failed", oneLine(err.Error(), 300)
		}
		if err := p.RecordAudit(who, audit.Change{Action: "event.retried", Resource: "event", ID: id, After: after}); err != nil {
			p.log.Error("platform: a dead event's retry could not be audited", "tenant", who.Tenant, "event", id, "error", err)
		}
		return err
	}
	return ErrNotDead
}
