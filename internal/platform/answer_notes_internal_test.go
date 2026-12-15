package platform

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/urmzd/humagen-sdk/durable/ledger"
	drun "github.com/urmzd/humagen-sdk/durable/run"
	"github.com/urmzd/humagen-sdk/orchestration/runtime"

	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/policy"
	"github.com/urmzd/humagen/pkg/runs"
	"github.com/urmzd/humagen/pkg/state"
	"github.com/urmzd/humagen/pkg/state/statetest"
	"github.com/urmzd/humagen/pkg/usage"
)

// clock is a time a test moves on.
type clock struct {
	mu sync.Mutex
	at time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.at
}

func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = c.at.Add(d)
}

// An approval noted by the process that took the answer is read by another
// process on the same store, which resumes the run: for the callee it was
// approved to reach, and nothing else. It is dropped and forgotten from
// either, expires, and a run holds a bounded number.
func TestAnApprovalNotedOnOneProcessIsReadOnAnother(t *testing.T) {
	statetest.Processes(t, func(t *testing.T, a, b state.Store) {
		c := &clock{at: time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)}
		answering, resuming := newApprovedCalls(a, c.now), newApprovedCalls(b, c.now)
		const tenant, run = "acme", "run-1"
		approved := func(key, callee string) bool {
			t.Helper()
			ok, err := resuming.approved(tenant, run, key, callee)
			if err != nil {
				t.Fatal(err)
			}
			return ok
		}
		if approved("call-1", "helper") {
			t.Fatal("a call nobody approved reads as approved")
		}
		if err := answering.note(tenant, run, map[string]string{"call-1": "helper", "call-1:action": "tool:agent"}); err != nil {
			t.Fatal(err)
		}
		if !approved("call-1", "helper") || !approved("call-1:action", "tool:agent") {
			t.Fatal("the other process does not read the approval")
		}
		if approved("call-1", "other") || approved("call-2", "helper") {
			t.Fatal("an approval reached another callee or another call")
		}
		if ok, _ := resuming.approved("globex", run, "call-1", "helper"); ok {
			t.Fatal("another tenant read the approval")
		}

		// A second approval in the same run keeps the first.
		if err := answering.note(tenant, run, map[string]string{"call-2": "helper"}); err != nil {
			t.Fatal(err)
		}
		if err := resuming.drop(tenant, run, "call-2"); err != nil {
			t.Fatal(err)
		}
		if approved("call-2", "helper") || !approved("call-1", "helper") {
			t.Fatal("dropping one approval did not keep the other")
		}

		// Expired: a run that never ended does not keep an approval.
		c.add(approvedCallKeep + time.Second)
		if approved("call-1", "helper") {
			t.Fatal("an expired approval still reads as approved")
		}
		if err := answering.note(tenant, run, map[string]string{"call-3": "helper"}); err != nil {
			t.Fatal(err)
		}
		if err := resuming.forget(tenant, run); err != nil {
			t.Fatal(err)
		}
		if approved("call-3", "helper") {
			t.Fatal("an ended run's approval was kept")
		}
		if _, err := resuming.table.Lookup(tenant, run); !errors.Is(err, state.ErrNotFound) {
			t.Fatalf("an ended run's record is still there: %v", err)
		}

		// Bounded: past the bound nothing is noted, and what was is kept.
		full := map[string]string{}
		for i := range maxApprovedPerRun {
			full[fmt.Sprintf("bulk-%d", i)] = "helper"
		}
		if err := answering.note(tenant, run, full); err != nil {
			t.Fatal(err)
		}
		if err := answering.note(tenant, run, map[string]string{"one-more": "helper"}); !errors.Is(err, errTooManyNotes) {
			t.Fatalf("an approval past the bound: %v", err)
		}
		if approved("one-more", "helper") || !approved("bulk-0", "helper") {
			t.Fatal("the bound changed what was noted")
		}
	})
}

// A grant being answered is counted by any process that judges the run's
// spend, before its ledger entry lands; once the ledger has it, it is
// counted once, whether or not the note is still there; and a note left by a
// process that stopped counts no longer than pendingGrantKeep.
func TestAGrantBeingAnsweredIsCountedOnceWhereverTheRunIsJudged(t *testing.T) {
	statetest.Processes(t, func(t *testing.T, a, b state.Store) {
		c := &clock{at: time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)}
		process := func(st state.Store) *Platform {
			l, err := usage.Open(st)
			if err != nil {
				t.Fatal(err)
			}
			return &Platform{log: slog.New(slog.NewTextHandler(io.Discard, nil)), now: c.now, Usage: l, grants: newPendingGrants(st, c.now)}
		}
		answering, judging := process(a), process(b)
		scope := policy.Scope{Kind: policy.Tenant}
		applied := []policy.Applied{{Policy: policy.Policy{Scope: scope, Period: policy.Day, SpendLimit: 5000, Action: policy.Approve, MaxGrant: 10_000}}}
		run := runs.Run{ID: "run-1", Tenant: "acme", Agent: "lead"}
		spend := func() int64 {
			t.Helper()
			return judging.granted(run, applied)[scope].Spend
		}
		if got := spend(); got != 0 {
			t.Fatalf("granted %d before anyone answered", got)
		}
		if err := answering.grants.add(run.Tenant, run.ID, "budget.q.0", scope, policy.Grant{Spend: 10_000}); err != nil {
			t.Fatal(err)
		}
		if got := spend(); got != 10_000 {
			t.Fatalf("the judging process counts %d while the grant is answered, want 10,000", got)
		}
		// The answer's own order: the ledger entry, then the note goes.
		g := heldGrant{run: run, question: "budget.q.0", pol: applied[0].Policy, grant: policy.Grant{Spend: 10_000}, budget: budgetHold{Scope: scope, Limit: policy.LimitSpend}}
		e := usage.Entry{Kind: usage.Granted, Tenant: run.Tenant, Agent: run.Agent, RunID: run.ID, At: c.now(), Key: grantKey(g.question), Scope: &scope, Grant: &g.grant, By: "ana"}
		if _, _, err := answering.Usage.Record(e); err != nil {
			t.Fatal(err)
		}
		if got := spend(); got != 10_000 {
			t.Fatalf("with the note and the ledger entry both there, counted %d, want 10,000 once", got)
		}
		if err := answering.grants.drop(run.Tenant, run.ID, g.question); err != nil {
			t.Fatal(err)
		}
		if got := spend(); got != 10_000 {
			t.Fatalf("from the ledger alone, counted %d, want 10,000", got)
		}

		// endGrant does both, in that order; a second grant adds to the first.
		if err := answering.grants.add(run.Tenant, run.ID, "budget.q.1", scope, policy.Grant{Spend: 10_000}); err != nil {
			t.Fatal(err)
		}
		g.question = "budget.q.1"
		answering.endGrant(g, true, "ana")
		if got := spend(); got != 20_000 {
			t.Fatalf("after two grants, counted %d, want 20,000", got)
		}
		if p, _ := judging.grants.of(run.Tenant, run.ID); len(p) != 0 {
			t.Fatalf("a settled grant's note is still there: %+v", p)
		}

		// A grant whose answer was not the one recorded counts nothing.
		if err := answering.grants.add(run.Tenant, run.ID, "budget.q.2", scope, policy.Grant{Spend: 10_000}); err != nil {
			t.Fatal(err)
		}
		g.question = "budget.q.2"
		answering.endGrant(g, false, "ana")
		if got := spend(); got != 20_000 {
			t.Fatalf("an answer not recorded granted: counted %d, want 20,000", got)
		}

		// A process that stopped between the note and the ledger.
		if err := answering.grants.add(run.Tenant, run.ID, "budget.q.3", scope, policy.Grant{Spend: 10_000}); err != nil {
			t.Fatal(err)
		}
		c.add(pendingGrantKeep + time.Second)
		if got := spend(); got != 20_000 {
			t.Fatalf("an abandoned note still counts: %d, want 20,000", got)
		}
		if err := judging.forgetAnswerNotes(run.Tenant, run.ID); err != nil {
			t.Fatal(err)
		}
	})
}

// A process that hears of a run admitted on another, before the other has
// written its record, waits for the record: the run's client, origin and
// record are read as they will be, not as a run with none. A run the
// runtime never accepted is not waited for, and one that never gets a
// record is waited for once.
func TestARunHeardOfBeforeItsRecordIsWaitedFor(t *testing.T) {
	st := state.NewMemory()
	idx, err := runs.Open(st)
	if err != nil {
		t.Fatal(err)
	}
	l := ledger.NewMemory()
	p := &Platform{Runs: idx, ledger: l, log: slog.New(slog.NewTextHandler(io.Discard, nil)), now: time.Now}
	const tenant = "acme"
	ctx := context.Background()
	raise := func(id string) (string, func()) {
		tag := wire.NewEvent(wire.Raise{ID: id, Tenant: tenant, Agent: "lead", Origin: "slack", Text: "hi", Context: map[string]string{runs.MetaClient: "team-app"}})
		runID := runtime.RunID(tenant, tag.ID)
		if err := l.Accept(ctx, drun.Run{ID: runID, Name: "turn", CreatedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
		return runID, func() {
			if err := idx.Record(runID, tag, 1); err != nil {
				t.Error(err)
			}
		}
	}
	later := func(record func()) {
		go func() {
			time.Sleep(150 * time.Millisecond)
			record()
		}()
	}

	id, record := raise("t-client")
	later(record)
	if got := p.clientOf(tenant, id); got != "team-app" {
		t.Fatalf("clientOf a run recorded a moment later = %q, want team-app", got)
	}
	id, record = raise("t-origin")
	later(record)
	if got := p.originOf(tenant, id); got != "slack" {
		t.Fatalf("originOf a run recorded a moment later = %q, want slack", got)
	}
	id, record = raise("t-record")
	later(record)
	if r, err := p.runRecordOf(tenant, id); err != nil || r.Client != "team-app" {
		t.Fatalf("runRecordOf a run recorded a moment later = %+v, %v", r, err)
	}

	// Never accepted: answered at once.
	start := time.Now()
	if got := p.clientOf(tenant, "r-unknown"); got != "" || time.Since(start) > recordWaitHeard/2 {
		t.Fatalf("a run nobody accepted: %q after %v", got, time.Since(start))
	}
	// Accepted and never recorded: waited for once.
	id, _ = raise("t-never")
	start = time.Now()
	if got := p.clientOf(tenant, id); got != "" || time.Since(start) < recordWaitHeard {
		t.Fatalf("a run never recorded: %q after %v, want empty after %v", got, time.Since(start), recordWaitHeard)
	}
	start = time.Now()
	if got := p.originOf(tenant, id); got != "" || time.Since(start) > recordWaitHeard/2 {
		t.Fatalf("a run waited for in vain was waited for again: %q after %v", got, time.Since(start))
	}
}

// The bound on runs waited for in vain forgets the oldest.
func TestUnrecordedRunsAreBounded(t *testing.T) {
	var u unrecorded
	for i := range maxUnrecorded + 10 {
		u.add("acme", fmt.Sprint(i))
	}
	if len(u.seen) != maxUnrecorded || len(u.order) != maxUnrecorded || u.has("acme", "0") || !u.has("acme", fmt.Sprint(maxUnrecorded+9)) {
		t.Fatalf("kept %d (order %d); oldest kept %v", len(u.seen), len(u.order), u.has("acme", "0"))
	}
}
