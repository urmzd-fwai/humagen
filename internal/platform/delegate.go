package platform

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	sdktypes "github.com/urmzd/humagen-sdk/agent/types"
	"github.com/urmzd/humagen-sdk/orchestration/event"
	"github.com/urmzd/humagen-sdk/orchestration/runtime"

	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/call"
	"github.com/urmzd/humagen/pkg/clients"
	"github.com/urmzd/humagen/pkg/inbox"
	"github.com/urmzd/humagen/pkg/locks"
	"github.com/urmzd/humagen/pkg/runs"
)

// Agents calling agents.
//
// Every run belongs to one origin: the run a person, a schedule or a trigger
// started. Under it runs nest as deep as the limits allow, and each one a run
// calls is a run in its own right, with an id, a stream and a record.
//
// A called run has one of two lifetimes, chosen when the call is made.
//
// Attached: the caller asked and is waiting for the answer. The run lives
// inside its caller's lifetime. The caller is not done until it is, and if
// the caller fails or is stopped, it is stopped too, and so is everything
// attached to it in turn. An agent attaches another by calling it with the
// agent tool.
//
// Delegated: the caller handed work over and carried on, by calling with the
// agent tool's background set. The run's lifetime is its own. It finishes whatever becomes of its caller, and its answer goes to
// the inbox, because the caller may be gone by then. What it attaches dies
// with it, not with whoever delegated to it.
//
// Stopping is the runtime's. A stop is a request published on the bus, which
// the attempt executing the run hears: the model call in flight is cancelled,
// the turn wraps up with what it had said, and the run ends with
// lifecycle.stopped. Until that event arrives the run is stopping, and from
// the moment it is asked it can start no further calls. A run whose turn
// finished before the request reached it ends as it would have, and is never
// reported stopped. Everything attached to a stopped run is asked to stop with
// it, through the runtime, all the way down.

// defaultConcurrency is how many runs execute at once when none is set. It is
// more than one because a run waiting on an attached run holds a place while
// the attached run needs another.
const defaultConcurrency = 4

// ErrBusy reports that no place is free for another run to wait in.
var ErrBusy = errors.New("platform: too many runs are waiting on other runs")

// busyPasses ends every refusal for want of a place. A run that holds a
// place is never refused one, so the run refused waits on nothing of its
// own: the place frees up only as other runs finish.
const busyPasses = "This passes as other runs finish: try again shortly, or go on without that answer and say so"

// busy is the refusal of a call to agent when no place is free. It says the
// refusal passes, so a model tries again later or goes on without the
// answer instead of failing its run.
func busy(agent string) error {
	return fmt.Errorf("%w, so %s cannot be asked right now. %s", ErrBusy, agent, busyPasses)
}

// slots is how many runs execute at once.
func (p *Platform) slots() int {
	if p.cfg.Concurrency > 0 {
		return p.cfg.Concurrency
	}
	return defaultConcurrency
}

// waitPlaces are the places of the runs on this process that wait on runs
// they called. A run waiting holds the execution slot it runs in, so the
// last slot is never given to a waiter: there is always one for work that
// answers somebody. A place is a run's, not a call's. A run that calls
// several agents at once holds one slot however many it waits on, so its
// calls share its place: a reviewer that asks four specialists in parallel
// takes one place, not four.
type waitPlaces struct {
	mu    sync.Mutex
	held  map[string]int
	total int
	// own numbers the places taken with no run to share them.
	own int
}

// take gives the run named key a place among slots, or shares the one it
// holds. An empty key is a place of its own. It returns the release, which
// is safe to call more than once, and false when no place is free.
func (w *waitPlaces) take(key string, slots int) (func(), bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.held == nil {
		w.held = map[string]int{}
	}
	if key == "" {
		w.own++
		key = "\x00own-" + strconv.Itoa(w.own)
	}
	if w.held[key] == 0 {
		if w.total+1 >= slots {
			return nil, false
		}
		w.total++
	}
	w.held[key]++
	var once sync.Once
	return func() {
		once.Do(func() {
			w.mu.Lock()
			defer w.mu.Unlock()
			if w.held[key]--; w.held[key] <= 0 {
				delete(w.held, key)
				w.total--
			}
		})
	}, true
}

// waitFor takes a place for a run that is about to wait on a run it called
// (waitPlaces.take).
func (p *Platform) waitFor(tenant, run string) (func(), bool) {
	key := ""
	if run != "" {
		key = tenant + "\x00" + run
	}
	return p.waiting.take(key, p.slots())
}

// callKey names a call so that making it again joins the run it started. A
// turn that is retried asks the same thing of the same agent and gets the
// same run, not a second one.
func callKey(kind, target, text string) string {
	h := sha256.Sum256([]byte(kind + "\x00" + target + "\x00" + text))
	return kind + "-" + hex.EncodeToString(h[:8])
}

type calledRun struct {
	ToolCallID string         `json:"tool_call_id,omitempty"`
	Run        string         `json:"run"`
	Agent      string         `json:"agent"`
	Lifecycle  runs.Lifecycle `json:"lifecycle"`
}

func tell(ctx context.Context, report func(event.Action) error, tool string, child runs.Run, summary string) {
	info, _ := sdktypes.ToolCallInfoFromContext(ctx)
	data, _ := json.Marshal(calledRun{Run: child.ID, Agent: child.Agent, Lifecycle: child.Lifecycle, ToolCallID: info.ID})
	// Saying which run was started is a courtesy to whoever is watching. The
	// call stands whether or not it is heard.
	_ = report(event.Action{Name: tool, Summary: clip(summary, 200), Address: "run:" + child.ID, Data: data})
}

// attach is the runtime's Delegator: a turn tagged another agent and is
// waiting for its answer. The agent runs as a run attached to the caller.
func (p *Platform) attach(ctx context.Context, parent runtime.Request, target, text string, report func(event.Action) error) (string, error) {
	return p.waitForCall(ctx, parent, call.Request{
		Key: callKey("attach", target, text), Agent: target, Text: text, Mode: call.Subagent,
	}, runtime.DelegateToolName(target), report)
}

func (p *Platform) waitForCall(ctx context.Context, parent runtime.Request, req call.Request, tool string, report func(event.Action) error) (string, error) {
	// Keep one execution slot for work that can answer waiting callers.
	release, ok := p.waitFor(parent.Tenant, parent.RunID)
	if !ok {
		return "", busy(req.Agent)
	}
	// The place is given back once the run has ended, before its usage is
	// rolled up: waiting on the ledger is not waiting on a run.
	defer release()

	child, err := p.launchAttachedCall(ctx, parent, req, tool, report)
	if err != nil {
		return "", err
	}
	return p.awaitAttachedCall(ctx, parent, child, release)
}

func (p *Platform) launchAttachedCall(ctx context.Context, parent runtime.Request, req call.Request, tool string, report func(event.Action) error) (runs.Run, error) {
	child, err := p.call(ctx, parent.Tenant, parent.RunID, req, true, nil)
	if err != nil {
		return runs.Run{}, err
	}
	tell(ctx, report, tool, child, "Helper started")
	// A question the run asks a person is shown on the caller's stream too,
	// as lifecycle.child.parked: the caller is waiting on it as well.
	if err := runtime.WatchChildQuestions(ctx, child.ID); err != nil {
		p.log.Warn("platform: an attached run's questions will not show on its caller", "run", child.ID, "caller", parent.RunID, "error", err)
	}
	return child, nil
}

func (p *Platform) awaitAttachedCall(ctx context.Context, parent runtime.Request, child runs.Run, release func()) (string, error) {
	target := child.Agent
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for {
		run, err := p.Runs.Get(parent.Tenant, child.ID)
		if err != nil {
			return "", err
		}
		if run.Status.Terminal() {
			release()
			// What it spent is the caller's spending too, however it ended.
			p.rollUp(ctx, child.ID)
		}
		switch run.Status {
		case runs.Completed:
			return calledAnswer(run), nil
		case runs.Failed:
			return "", fmt.Errorf("%s failed: %s", target, oneLine(run.Error, 300))
		case runs.Stopped:
			return "", fmt.Errorf("%s was stopped: %s", target, run.Cause)
		}
		// A caller that is itself over has nobody to give the answer to.
		if caller, err := p.Runs.Get(parent.Tenant, parent.RunID); err == nil && caller.Status.Terminal() {
			return "", fmt.Errorf("%w: the run that asked %s has ended", call.ErrInvalid, target)
		}
		select {
		case <-ctx.Done():
			// The runtime cancels a delegation when the turn that made it
			// is stopped, says so in the context's cause, and leaves the run
			// it started to this host. A stopped caller takes its attached
			// run along, in the same words. One whose worker merely went
			// away does not: its next attempt makes the same call and joins
			// the same run.
			if cause := context.Cause(ctx); errors.Is(cause, runtime.ErrStopped) {
				by := "system"
				var stopped *runtime.StoppedError
				if errors.As(cause, &stopped) && stopped.By != "" {
					by = stopped.By
				}
				caller, _ := p.Runs.Get(parent.Tenant, parent.RunID)
				if caller.ID == "" {
					caller = runs.Run{ID: parent.RunID, Agent: parent.Agent()}
				}
				if err := p.requestStop(context.WithoutCancel(ctx), child.Tenant, child.ID, attachedCause("stopped", caller), by); err != nil {
					p.log.Warn("platform: an attached run could not be asked to stop", "tenant", child.Tenant, "run", child.ID, "error", err)
				}
			}
			return "", ctx.Err()
		case <-tick.C:
		}
	}
}

// ledgerWait bounds how long a Delegator waits for the run ledger to record
// the end of a run it already saw end on the bus.
const ledgerWait = 10 * time.Second

// rollUp reports an attached run that has ended to the runtime, so the run
// that waited on it counts it in its own usage: in RunUsage.Children, and so
// in its Total. The runtime reads the child from the ledger and takes nothing
// from here but its id, and counts it once however often it is reported.
//
// The run's end is seen on the bus first, and the ledger records it a moment
// later, so this waits for the ledger, within a bound. A child it never sees
// end there is logged and not rolled up: its own calls are still counted in
// the usage ledger, under its own run.
//
// A delegated run is not rolled up: the turn that handed it over has moved on
// and may be gone, so there is no turn to report it to. Its spend counts
// against the same scopes as its caller's (see placeOf), and its own record
// says what it used.
func (p *Platform) rollUp(ctx context.Context, childID string) {
	deadline := time.Now().Add(ledgerWait)
	for {
		rec, err := p.ledger.GetRun(ctx, childID)
		if err == nil && rec.Status.Terminal() {
			break
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			p.log.Warn("platform: an attached run's end is not in the ledger, so its usage is not rolled up into its caller", "run", childID)
			return
		}
		select {
		case <-ctx.Done():
		case <-time.After(10 * time.Millisecond):
		}
	}
	if err := runtime.ReportChildUsage(ctx, childID); err != nil {
		p.log.Warn("platform: an attached run's usage could not be rolled up into its caller", "run", childID, "error", err)
	}
}

// cascade is what the ending of one run does to the runs around it.
func (p *Platform) cascade(ctx context.Context, run runs.Run) error {
	// A run that failed or was stopped takes what is attached to it along,
	// through the runtime, so each of them keeps what it had said. What it
	// delegated is not attached, and carries on.
	if run.Status == runs.Failed || run.Status == runs.Stopped {
		why := "failed"
		if run.Status == runs.Stopped {
			why = "stopped"
		}
		children, err := p.Runs.ReadAttached(run.Tenant, run.ID)
		if err != nil {
			return err
		}
		for _, child := range children {
			if err := p.requestStop(ctx, child.Tenant, child.ID, attachedCause(why, run), "system"); err != nil {
				return err
			}
		}
	}
	// A caller that had answered and was waiting on this run may be done now.
	if run.Parent != "" && run.Lifecycle == runs.Attached {
		var settleErr error
		parent, done := p.over(func() (runs.Run, bool) {
			var parent runs.Run
			var done bool
			parent, done, settleErr = p.Runs.SettleChecked(run.Tenant, run.Parent, p.now())
			return parent, done
		})
		if settleErr != nil {
			return settleErr
		}
		if done {
			p.ended(ctx, parent)
		}
	}
	// A delegated run's caller is not waiting and may be gone, so its answer
	// goes where a person will find it.
	if run.Lifecycle == runs.Delegated && run.Status == runs.Completed {
		return p.completionInbox(run.Tenant, "result:"+run.ID, inbox.Message{
			Kind: inbox.KindResult, Subject: run.Agent + " finished: " + oneLine(run.Text, 80),
			From: inbox.From{Kind: "agent", Name: run.Agent}, Severity: inbox.Info,
			Source: inbox.Source{Run: run.ID, Thread: run.Thread, Agent: run.Agent, Project: run.Project},
			Parts:  []inbox.Part{{Type: inbox.PartText, State: inbox.PartInfo, Text: clip(run.Answer, 4000)}},
		}, run.UpdatedAt)
	}
	return nil
}

// attachedCause says why an attached run was stopped: what became of the run
// it was attached to.
func attachedCause(what string, caller runs.Run) string {
	return fmt.Sprintf("The run it was attached to was %s (%s, %s)", what, caller.Agent, caller.ID)
}

// ErrStopUnavailable reports a runtime that cannot interrupt a run. The run is
// still recorded as asked to stop, so it can start nothing more, but the work
// it is doing carries on and it ends as its own events say.
var ErrStopUnavailable = errors.New("platform: this runtime cannot interrupt a run")

// stopper is the part of the runtime a stop goes through.
type stopper interface {
	Stop(ctx context.Context, req runtime.StopRequest) error
}

type stopFunc func(context.Context, runtime.StopRequest) error

func (f stopFunc) Stop(ctx context.Context, req runtime.StopRequest) error { return f(ctx, req) }

// requestStop asks a run, and everything attached to it, to stop.
//
// Each run is first marked stopping in the index, which is what refuses its
// further calls, and then asked through the runtime, which is what interrupts
// it. Each run is marked, and the runs attached to it read, under that run's
// call lock (lockCall), which its calls hold from their checks to their
// records in every process: a call either lands before the request, and its
// run is found and stopped with the rest, or after it and is refused. Asking
// the runtime reads and writes the ledger, so it is done after the locks are
// released.
//
// A run that has answered and is only held open by what it attached has no
// turn left to interrupt. It is not stopped: its attached runs are, and once
// they have ended it completes with the answer it gave.
//
// Asking is idempotent: a run already asked is asked again, which the runtime
// ignores, so a request whose publication failed can be retried. The error is
// the first request that could not be published. Every other run is still
// asked.
func (p *Platform) requestStop(ctx context.Context, tenant, runID, cause, by string) error {
	type ask struct {
		run   runs.Run
		cause string
	}
	var asks []ask
	var failed error
	// mark marks one run stopping, under its call lock, and returns what is
	// attached to it.
	mark := func(next ask) []ask {
		_, unlock, err := p.lock(ctx, lockCall, tenant, next.run.ID, locks.Exclusive)
		if err != nil {
			failed = cmp.Or(failed, err)
			return nil
		}
		defer unlock()
		// The tenant is checked before anything is marked.
		if _, err := p.Runs.Get(tenant, next.run.ID); err != nil {
			return nil
		}
		run, ok := p.Runs.AskStop(tenant, next.run.ID, p.now())
		if !ok {
			return nil
		}
		p.log.Info("platform: run asked to stop", "tenant", run.Tenant, "run", run.ID, "agent", run.Agent, "cause", next.cause, "by", by,
			"root", run.Root, "parent", run.Parent, "lifecycle", run.Lifecycle, "finishing", run.Finishing)
		if !run.Finishing {
			asks = append(asks, ask{run, next.cause})
		}
		var attached []ask
		for _, child := range p.Runs.AttachedTo(tenant, run.ID) {
			attached = append(attached, ask{child, attachedCause("stopped", run)})
		}
		return attached
	}
	for queue := []ask{{runs.Run{ID: runID}, cause}}; len(queue) > 0; queue = queue[1:] {
		queue = append(queue, mark(queue[0])...)
	}

	for _, a := range asks {
		err := p.stops.Stop(ctx, runtime.StopRequest{Tenant: a.run.Tenant, RunID: a.run.ID, Reason: a.cause, By: by})
		if errors.Is(err, runtime.ErrStopUnavailable) {
			err = fmt.Errorf("%w: %w", ErrStopUnavailable, err)
		}
		if err != nil {
			if failed == nil {
				failed = err
			}
			continue
		}
		// Stop says nothing about the run, by design. The ledger does: a run
		// it holds no request for has already ended there. It is settled from
		// the ledger now rather than reported as stopping.
		if p.asked != nil {
			if _, held, aerr := p.asked(ctx, a.run.Tenant, a.run.ID); aerr == nil && !held {
				p.settleFromLedger(ctx, a.run.Tenant, a.run.ID)
			}
		}
	}
	return failed
}

// StopRun asks a run to stop at a person's request. Everything attached to it
// is asked too. What it delegated keeps running and can be stopped by itself.
// It takes the person who asked for the run, or one who may add a turn where
// it lives (MayStop).
//
// It does not wait for the run. The run it returns is stopping, or already
// over: stopped, or completed or failed when its turn finished first. A run
// that has ended is returned as it is, so asking twice is safe.
func (p *Platform) StopRun(ctx context.Context, who auth.Principal, runID string) (runs.Run, error) {
	run, err := p.Runs.Get(who.Tenant, runID)
	if err != nil {
		return runs.Run{}, err
	}
	if err := p.MayStop(who, run); err != nil {
		return runs.Run{}, err
	}
	if run.Status.Terminal() {
		return run, nil
	}
	err = p.requestStop(ctx, who.Tenant, runID, "Stopped by "+p.NameOf(who.Tenant, who.Subject), who.Subject)
	now, gerr := p.Runs.Get(who.Tenant, runID)
	if gerr != nil {
		return runs.Run{}, gerr
	}
	return now, err
}

// errNothingToStop is stopFromSurface's answer for a run it did not ask to
// stop: one the client did not raise, one that has ended, or none at all.
var errNothingToStop = errors.New("platform: nothing to stop")

// stopFromSurface asks a run to stop for a person who pressed stop where the
// run is answering, such as a Slack session. The tenant and the client are
// those of the client whose secret verified the request, never the request's,
// and a run outside either does not exist to this caller.
//
// On Slack who pressed is decided first: a run is stopped by a person the
// client's team maps, or by the Slack user who asked for it (slackMayStop).
// Anyone else is refused with ErrForbidden and the run carries on. nil means
// the run was asked to stop; a run the client did not raise, or one that is
// over, is errNothingToStop, so nobody is told it stopped.
func (p *Platform) stopFromSurface(ctx context.Context, tenant, client, surface, runID, who string) error {
	run, err := p.Runs.Get(tenant, runID)
	if errors.Is(err, runs.ErrNotFound) {
		return errNothingToStop
	}
	if err != nil {
		return err
	}
	if surface == string(clients.Slack) && !p.slackMayStop(client, run, who) {
		return fmt.Errorf("%w: only a person the client maps, or whoever asked for the run, stops it from Slack", ErrForbidden)
	}
	if run.Client != client || run.Status.Terminal() {
		return errNothingToStop
	}
	by := surface + ":" + who
	return p.requestStop(ctx, tenant, runID, "Stopped by "+by, by)
}

// slackMayStop reports whether Slack user who may stop a run through a
// client: they asked for it (the run's own Slack user, or its root's), or
// the client's team maps them to a person now. The requester keeps the stop
// of their own run when the map no longer names them.
func (p *Platform) slackMayStop(client string, run runs.Run, who string) bool {
	who = strings.TrimSpace(who)
	if who == "" {
		return false
	}
	asked := func(r runs.Run) bool {
		return r.Client == client && r.Origin == runs.OriginSlack && !r.Actor.Bot && r.Actor.ID == who
	}
	if asked(run) {
		return true
	}
	if run.Root != "" && run.Root != run.ID {
		if root, err := p.Runs.Get(run.Tenant, run.Root); err == nil && asked(root) {
			return true
		}
	}
	c, err := p.Clients.Get(run.Tenant, client)
	if err != nil || !c.Enabled {
		return false
	}
	return p.slackPerson(c, who) != ""
}

// calledFailedForGood reports whether every one of a run's tool calls in
// calls, each named by the provider's call id, called an agent whose run
// failed and was not retried (failedForGood). It is how a caller's turn that
// ended at the tool error limit learns that another attempt is not worth
// its calls (callExecutor.Turn).
//
// A call that started no run (it was refused, or no place was free), one
// whose run was stopped, and one whose run failed after its attempts ran out
// all answer false: the caller's next attempt may go another way.
func (p *Platform) calledFailedForGood(ctx context.Context, req runtime.Request, calls []string) bool {
	if len(calls) == 0 || req.RunID == "" || ctx.Err() != nil {
		return false
	}
	parent, err := p.runRecordOf(req.Tenant, req.RunID)
	if err != nil {
		return false
	}
	held, err := p.Journal.Events(req.Tenant, []string{req.RunID})
	if err != nil {
		return false
	}
	seqs := callSeqs(held)
	for _, id := range calls {
		n, ok := seqs[id]
		if !ok {
			return false
		}
		// The run the call made, as call names it from the call's key.
		child, err := p.Runs.Get(req.Tenant, runtime.RunID(req.Tenant, call.TagID(parent.Tag().ID, toolUseID(req.RunID, n))))
		if err != nil || child.Status != runs.Failed || !p.failedForGood(child) {
			return false
		}
	}
	return true
}

// failedForGood reports whether a failed run's own failure ended it: the
// runtime published it as terminal, and did not retry the run. A run that
// failed because its attempts ran out has no such event: each of its
// failures might have passed.
//
// Two kinds of failure are terminal. One is a failure a retry would only
// repeat (the Humagen SDK's failure.Repeats): the output limit, the context window,
// the step limit. The other is an error marked not to be retried, which for
// a called run is an answer that fails its contract (callExecutor.Turn). A
// model could write a passing answer another time, so that one is not sure
// to repeat. It ends the caller all the same: the caller's model already
// asked again inside the turn before the tool error limit was reached, and
// each further attempt of the caller would ask at least twice more.
func (p *Platform) failedForGood(r runs.Run) bool {
	held, err := p.Journal.Events(r.Tenant, []string{r.ID})
	if err != nil {
		return false
	}
	for _, e := range held {
		switch f := e.Data.(type) {
		case event.Failed:
			if f.Terminal {
				return true
			}
		case *event.Failed:
			if f.Terminal {
				return true
			}
		}
	}
	return false
}

// calledAnswer is what a caller's model reads for a called run that
// completed: its answer, after a note when the agent reached its step limit
// and answered with its tools withheld, so the caller does not take a part
// of the work for all of it.
func calledAnswer(run runs.Run) string {
	if !run.Forced {
		return run.Answer
	}
	return "[" + run.Agent + " reached its step limit and answered from what it had found so far; its answer may be incomplete]\n" + run.Answer
}
