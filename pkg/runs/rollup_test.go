package runs

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/urmzd/humagen-sdk/orchestration/event"

	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/state"
	"github.com/urmzd/humagen/pkg/state/statetest"
)

// at fixes the clock an index reads its rollups' horizon by.
func at(x *Index, now time.Time) *Index {
	x.now = func() time.Time { return now }
	return x
}

func usd(micros int64) *event.RunUsage {
	return &event.RunUsage{Own: event.Usage{ModelCalls: 1, Cost: &event.Cost{Micros: micros, Currency: "USD"}}}
}

// bulk places n runs in a tenant, many in one write, as Record places one.
func bulk(t testing.TB, x *Index, tenant string, n int, mk func(i int) *Run) {
	t.Helper()
	for start := 0; start < n; start += 500 {
		err := x.do(tenant, func(tx *txn) error {
			for i := start; i < min(start+500, n); i++ {
				r := mk(i)
				r.Tenant, r.Citations = tenant, []Citation{}
				r.Thread, r.Root = cmpOr(r.Thread, r.ID), cmpOr(r.Root, r.ID)
				if r.Status == "" {
					r.Status = Completed
				}
				if r.UpdatedAt.IsZero() {
					r.UpdatedAt = r.CreatedAt
				}
				if err := tx.place(r); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// forget drops what this release keeps beside the runs (rollups, what each
// run counts, the agent and schedule lists, the mark), as a release before
// rollups left a tenant, and returns an index opened on it again.
func forget(t *testing.T, st state.Store, tenant string) *Index {
	t.Helper()
	for _, prefix := range []string{"r:", "v:", rollupRepairPrefix, "g:", "k:", rollupMarkKey} {
		for {
			recs, _, err := st.List(context.Background(), namespace, tenant, state.Query{Prefix: prefix, Limit: state.MaxList})
			if err != nil {
				t.Fatal(err)
			}
			if len(recs) == 0 {
				break
			}
			ops := make([]state.Op, len(recs))
			for i, r := range recs {
				ops[i] = state.Delete(tenant, r.Key)
			}
			if err := st.Write(context.Background(), namespace, ops...); err != nil {
				t.Fatal(err)
			}
		}
	}
	x, err := Open(st)
	if err != nil {
		t.Fatal(err)
	}
	return x
}

// keep runs the rollups' housekeeping until no backfill has steps left.
func keep(t *testing.T, x *Index) {
	t.Helper()
	for range 10_000 {
		more, err := x.KeepRollups(7)
		if err != nil {
			t.Fatal(err)
		}
		if !more {
			return
		}
	}
	t.Fatal("the backfill never finished")
}

// mixed records runs of two agents in two projects and none, some failed
// and some priced, over three days, and ends them through the index's own
// paths.
func mixed(t *testing.T, x *Index, tenant string, n int) {
	t.Helper()
	agents, projects := []string{"lead", "helper"}, []string{"", "Launch", "Field"}
	for i := range n {
		id := fmt.Sprintf("%s-%d", tenant, i)
		meta := map[string]string{}
		if p := projects[i%3]; p != "" {
			meta[MetaProject] = p
		}
		// Every 37 minutes and 13 seconds, so runs fall in every slot of
		// every level.
		start := time.Duration(i) * (37*time.Minute + 13*time.Second)
		record(t, x, tenant, id, agents[i%2], OriginAPI, start, meta)
		switch i % 4 {
		case 0:
			x.EndRecorded(tenant, id, Failed, "", "boom", usd(int64(100+i)), t0.Add(start+time.Second))
		case 1:
			x.EndRecorded(tenant, id, Completed, "ok", "", usd(int64(1000+i)), t0.Add(start+time.Second))
		case 2:
			// Priced calls folded while it works, and not ended.
			x.ObserveUsage(event.Envelope{Run: id, Tenant: tenant, Type: event.TypeUsageCall, Seq: 2,
				Data: event.UsageCall{AccountingID: id + "-a", Cost: &event.Cost{Micros: 7, Currency: "USD"}}})
			x.ObserveUsage(event.Envelope{Run: id, Tenant: tenant, Type: event.TypeUsageCall, Seq: 3,
				Data: event.UsageCall{AccountingID: id + "-b", Cost: &event.Cost{Micros: 9, Currency: "EUR"}}})
		}
	}
}

// windows are the scopes and starts the tests sum, each on a whole second.
func windows(tenant string) []struct {
	agent, project string
	since          time.Time
} {
	var out []struct {
		agent, project string
		since          time.Time
	}
	for _, scope := range [][2]string{{"", ""}, {"lead", ""}, {"", "Launch"}, {"helper", "Field"}, {"lead", "Field"}, {"nobody", ""}} {
		for _, since := range []time.Duration{0, 13 * time.Second, 59 * time.Minute, 3*time.Hour + 7*time.Minute + 30*time.Second, 25 * time.Hour, 49*time.Hour + 1, 80 * time.Hour} {
			out = append(out, struct {
				agent, project string
				since          time.Time
			}{scope[0], scope[1], t0.Add(since).Truncate(time.Second)})
		}
	}
	return out
}

func checkWindows(t *testing.T, x *Index, tenant string) {
	t.Helper()
	for _, w := range windows(tenant) {
		got, ok := x.window(tenant, w.agent, w.project, w.since)
		if !ok {
			t.Fatalf("%s/%s since %s: the rollups were not read", w.agent, w.project, w.since)
		}
		if want := x.readRecent(tenant, w.agent, w.project, w.since); got != want {
			t.Errorf("%s/%s since %s: rollups %+v, runs %+v", w.agent, w.project, w.since, got, want)
		}
	}
}

// A window summed from the rollups is what reading every run in it says,
// for every scope an alert rule names and a start in any slot of any
// level, on both backends.
func TestRollupsSumWhatTheRunsSay(t *testing.T) {
	statetest.Each(t, func(t *testing.T, open func(*testing.T) state.Store) {
		x, err := Open(open(t))
		if err != nil {
			t.Fatal(err)
		}
		at(x, t0.Add(4*24*time.Hour))
		mixed(t, x, "acme", 120)
		record(t, x, "globex", "other", "lead", OriginAPI, time.Hour, nil)
		checkWindows(t, x, "acme")
		if w := x.Recent("acme", "", "", t0); w.Total != 120 || w.Failed != 30 {
			t.Fatalf("all = %+v", w)
		}
		if w := x.Recent("globex", "", "", t0); w.Total != 1 {
			t.Fatalf("another tenant = %+v", w)
		}
	})
}

// A window counts to the second: a run that started in the second the
// window starts in counts, one in the second before does not.
func TestRollupsCountToTheSecond(t *testing.T) {
	x := at(NewIndex(), t0.Add(time.Hour))
	record(t, x, "acme", "early", "lead", OriginAPI, 4*time.Second+900*time.Millisecond, nil)
	record(t, x, "acme", "late", "lead", OriginAPI, 5*time.Second+100*time.Millisecond, nil)
	if w := x.Recent("acme", "", "", t0.Add(5*time.Second)); w.Total != 1 {
		t.Fatalf("since the 5th second: %+v", w)
	}
	if w := x.Recent("acme", "", "", t0.Add(5*time.Second+500*time.Millisecond)); w.Total != 1 {
		t.Fatalf("since half way through the 5th second: %+v", w)
	}
	if w := x.Recent("acme", "", "", t0.Add(4*time.Second)); w.Total != 2 {
		t.Fatalf("since the 4th second: %+v", w)
	}
}

// A window older than the horizon, or in a tenant whose runs from before
// rollups are not counted yet, is read run by run.
func TestRollupsAreReadOnlyWhenTheyCountEveryRun(t *testing.T) {
	st := state.NewMemory()
	x, _ := Open(st)
	at(x, t0.Add(time.Hour))
	record(t, x, "acme", "a", "lead", OriginAPI, 0, nil)
	if _, ok := x.window("acme", "", "", t0); !ok {
		t.Fatal("a tenant whose first run was counted did not read its rollups")
	}
	if _, ok := x.window("acme", "", "", t0.Add(time.Hour-RollupHorizon-time.Second)); ok {
		t.Fatal("a window past the horizon read the rollups")
	}
	x = at(forget(t, st, "acme"), t0.Add(time.Hour))
	if _, ok := x.window("acme", "", "", t0); ok {
		t.Fatal("a tenant from before rollups read them before its backfill")
	}
	if w := x.Recent("acme", "", "", t0); w.Total != 1 {
		t.Fatalf("read run by run: %+v", w)
	}
}

// The backfill counts the runs a release before rollups recorded, each
// once, and lists them by agent and schedule. A run of that release that
// this one changes first is counted by that change, and not again.
func TestTheBackfillCountsRunsFromBeforeRollups(t *testing.T) {
	statetest.Each(t, func(t *testing.T, open func(*testing.T) state.Store) {
		st := open(t)
		x, _ := Open(st)
		at(x, t0.Add(4*24*time.Hour))
		mixed(t, x, "acme", 90)
		// After the others: a read from the newest stops a little before
		// the window, by the order runs were recorded in.
		record(t, x, "acme", "nightly-1", "lead", "cron", 60*time.Hour, map[string]string{"cron_schedule": "nightly"})
		want := map[string]Window{}
		for _, w := range windows("acme") {
			want[w.agent+"/"+w.project+"/"+w.since.String()] = x.readRecent("acme", w.agent, w.project, w.since)
		}
		x = at(forget(t, st, "acme"), t0.Add(4*24*time.Hour))
		// A run in flight when this release started fails under it.
		x.End("acme", "acme-2", Failed, "", "late", t0.Add(80*time.Hour))
		keep(t, x)
		for _, w := range windows("acme") {
			got, ok := x.window("acme", w.agent, w.project, w.since)
			if !ok {
				t.Fatal("the backfill did not finish")
			}
			if exact := x.readRecent("acme", w.agent, w.project, w.since); got != exact {
				t.Errorf("%s/%s since %s: rollups %+v, runs %+v", w.agent, w.project, w.since, got, exact)
			}
		}
		if w := x.Recent("acme", "", "", t0); w.Failed != want["//"+t0.String()].Failed+1 {
			t.Fatalf("the late failure counted %d failures, want %d", w.Failed, want["//"+t0.String()].Failed+1)
		}
		if got := x.ForSchedule("acme", "nightly", 0, nil); len(got) != 1 || got[0].ID != "nightly-1" {
			t.Fatalf("the schedule's runs = %+v", got)
		}
		if got := x.AgentWindow("acme", "helper", t0, t0.Add(4*24*time.Hour), 200, func(Run) bool { return true }); len(got) != 45 {
			t.Fatalf("the agent's runs = %d, want 45", len(got))
		}
	})
}

// Windows, an agent's runs and a schedule's runs are exact past MaxScan
// runs: they are not cut at the newest MaxScan of the tenant's runs.
func TestWindowsAreExactPastMaxScan(t *testing.T) {
	x := at(NewIndex(), t0.Add(11*24*time.Hour))
	const n = MaxScan + 500
	bulk(t, x, "acme", 2, func(i int) *Run {
		return &Run{ID: fmt.Sprintf("rare-%d", i), Agent: "rare", Schedule: "monthly", CreatedAt: t0.Add(time.Duration(i) * time.Minute)}
	})
	bulk(t, x, "acme", n, func(i int) *Run {
		r := &Run{ID: fmt.Sprintf("r%d", i), Agent: "lead", CreatedAt: t0.Add(time.Hour + time.Duration(i)*40*time.Second)}
		if i%10 == 0 {
			r.Status, r.Usage = Failed, usd(3)
		}
		return r
	})
	if w := x.Recent("acme", "", "", t0); w.Total != n+2 || w.Failed != n/10 || w.Spent != 3*n/10 {
		t.Fatalf("the window = %+v, want %d runs, %d failed", w, n+2, n/10)
	}
	if w := x.readRecent("acme", "", "", t0); w.Total != MaxScan {
		t.Fatalf("read run by run, the window holds %d runs; the test needs it cut at %d", w.Total, MaxScan)
	}
	all := func(Run) bool { return true }
	if got := x.AgentWindow("acme", "rare", t0, t0.Add(31*24*time.Hour-time.Second), 5, all); len(got) != 2 || got[0].ID != "rare-1" {
		t.Fatalf("the rare agent's runs = %+v", got)
	}
	if got := x.ForSchedule("acme", "monthly", 20, nil); len(got) != 2 {
		t.Fatalf("the schedule's runs = %+v", got)
	}
}

// Summing a window reads the same statements however many runs started in
// it.
func TestWindowReadsAreFlatAsRunsGrow(t *testing.T) {
	st := &counted{Store: state.NewMemory()}
	x, _ := Open(st)
	at(x, t0.Add(10*24*time.Hour))
	reads := func() int64 {
		st.n.Store(0)
		x.Recent("acme", "lead", "", t0)
		return st.n.Load()
	}
	bulk(t, x, "acme", 100, func(i int) *Run {
		return &Run{ID: fmt.Sprintf("a%d", i), Agent: "lead", CreatedAt: t0.Add(time.Duration(i) * time.Minute)}
	})
	x.Recent("acme", "lead", "", t0) // the mark is read once
	few := reads()
	bulk(t, x, "acme", 5000, func(i int) *Run {
		return &Run{ID: fmt.Sprintf("b%d", i), Agent: "lead", CreatedAt: t0.Add(time.Duration(i) * 2 * time.Minute)}
	})
	if many := reads(); many != few || few > 1 {
		t.Fatalf("a window read %d statements over 100 runs and %d over 5,100", few, many)
	}
	if w := x.Recent("acme", "lead", "", t0); w.Total != 5100 {
		t.Fatalf("the window = %+v", w)
	}
}

// Two processes recording runs, folding the same usage and failures, and
// backfilling the same tenant at once count every run once.
func TestTwoProcessesCountEachRunOnce(t *testing.T) {
	statetest.Processes(t, func(t *testing.T, a, b state.Store) {
		one, other := two(t, a, b)
		now := t0.Add(24 * time.Hour)
		at(one, now)
		at(other, now)
		// Runs from before rollups in one tenant, backfilled by both.
		mixed(t, one, "older", 40)
		one = at(forget(t, a, "older"), now)
		other = at(forget(t, b, "older"), now)

		const runs = 40
		var wg sync.WaitGroup
		for w, x := range []*Index{one, other} {
			wg.Go(func() {
				for i := range runs {
					id := fmt.Sprintf("r%d", i)
					if i%2 == w {
						record(t, x, "acme", id, []string{"lead", "helper"}[i%2], OriginAPI, time.Duration(i)*time.Minute, map[string]string{MetaProject: "Launch"})
					}
				}
			})
			wg.Go(func() {
				for range 20 {
					if _, err := x.KeepRollups(3); err != nil {
						t.Error(err)
						return
					}
				}
			})
		}
		wg.Wait()
		for _, x := range []*Index{one, other} {
			wg.Go(func() {
				for i := range runs {
					id := fmt.Sprintf("r%d", i)
					for n := range 3 {
						x.ObserveUsage(event.Envelope{Run: id, Tenant: "acme", Type: event.TypeUsageCall, Seq: uint64(2 + n),
							Data: event.UsageCall{AccountingID: fmt.Sprintf("%s-%d", id, n), Cost: &event.Cost{Micros: 5, Currency: "USD"}}})
					}
					if i%3 == 0 {
						x.Observe(lifecycle(t, "acme", id, event.TypeFailed, 9, wire.Lifecycle{Error: "boom", Terminal: true}))
					} else {
						x.Observe(lifecycle(t, "acme", id, event.TypeCompleted, 9, wire.Lifecycle{Text: "done"}))
					}
				}
			})
		}
		wg.Wait()
		keep(t, one)
		for _, x := range []*Index{one, other} {
			w, ok := x.window("acme", "", "Launch", t0)
			if !ok || w.Total != runs || w.Failed != 14 || w.Spent != runs*15 {
				t.Fatalf("rollups = %+v (%v), want %d runs, 14 failed, %d spent", w, ok, runs, runs*15)
			}
			if exact := x.readRecent("acme", "", "Launch", t0); w != exact {
				t.Fatalf("rollups %+v, runs %+v", w, exact)
			}
			checkWindows(t, x, "older")
		}
	})
}

// Rollups past their horizon are dropped, and the ones a window may still
// read are kept.
func TestRollupsPastTheirHorizonAreDropped(t *testing.T) {
	st := state.NewMemory()
	x, _ := Open(st)
	at(x, t0.Add(time.Hour))
	record(t, x, "acme", "old", "lead", OriginAPI, 0, nil)
	record(t, x, "acme", "new", "lead", OriginAPI, 3*24*time.Hour, nil)
	at(x, t0.Add(rollupKeep+24*time.Hour))
	keep(t, x)
	recs, err := st.Load(context.Background(), namespace)
	if err != nil {
		t.Fatal(err)
	}
	cutoff := secondOf(t0.Add(24 * time.Hour))
	var kept int
	for _, r := range recs {
		var rest string
		switch {
		case strings.HasPrefix(r.Key, "v:"):
			rest = r.Key[len("v:"):]
		case strings.HasPrefix(r.Key, "r:"):
			rest = r.Key[len("r:d:"):]
		default:
			continue
		}
		bucket, err := strconv.ParseInt(rest[:strings.IndexByte(rest, ':')], 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		if bucket < cutoff {
			t.Errorf("%s outlived its horizon", r.Key)
		}
		kept++
	}
	if kept == 0 {
		t.Fatal("the new run's rollups were dropped")
	}
	if w := x.Recent("acme", "", "", t0.Add(3*24*time.Hour)); w.Total != 1 {
		t.Fatalf("the window after the prune = %+v", w)
	}
}

// The backfill is bounded: it reads back to the horizon, and at least the
// newest MaxScan runs, not a tenant's whole history.
func TestTheBackfillIsBounded(t *testing.T) {
	st := state.NewMemory()
	x, _ := Open(st)
	const n = MaxScan + 1000
	bulk(t, x, "acme", n, func(i int) *Run {
		return &Run{ID: fmt.Sprintf("r%d", i), Agent: "lead", CreatedAt: t0.Add(time.Duration(i) * time.Second)}
	})
	x = at(forget(t, st, "acme"), t0.Add(60*24*time.Hour))
	steps := 0
	for more := true; more; steps++ {
		var err error
		if more, err = x.KeepRollups(1); err != nil {
			t.Fatal(err)
		}
	}
	if pages := MaxScan/rollupPage + 1; steps > pages {
		t.Fatalf("the backfill took %d steps for %d runs that all started past the horizon, want at most %d", steps, n, pages)
	}
	if !x.rolledUp("acme") {
		t.Fatal("the backfill did not finish")
	}
	if got := x.AgentWindow("acme", "lead", t0, t0.Add(31*24*time.Hour), 1, func(Run) bool { return true }); len(got) != 1 || got[0].ID != fmt.Sprintf("r%d", n-1) {
		t.Fatalf("the agent's latest run = %+v", got)
	}
}

func TestRollupsRepairAnOldWriterAfterCompletion(t *testing.T) {
	st := state.NewMemory()
	x, _ := Open(st)
	at(x, t0.Add(time.Hour))
	record(t, x, "acme", "first", "lead", OriginAPI, 0, nil)
	if !x.rolledUp("acme") {
		t.Fatal("missing initial mark")
	}
	// Simulate an old writer by retaining the record but no indexes.
	forget(t, st, "acme")
	if err := x.write("acme", rollupMarkKey, rollupMark{Done: true}, 0); err != nil {
		t.Fatal(err)
	}
	keep(t, x)
	keep(t, x)
	if got, ok := x.window("acme", "", "", t0); !ok || got.Total != 1 {
		t.Fatalf("repaired window = %+v, ready %v", got, ok)
	}
}

// oldChangeRun writes the run record as a release without rollups did: it
// changes no counted value or rollup record and does not know the repair key.
func oldChangeRun(t *testing.T, x *Index, tenant, id string, change func(*Run)) {
	t.Helper()
	r, version, err := x.get(tenant, id)
	if err != nil {
		t.Fatal(err)
	}
	change(r)
	op, err := versioned(tenant, recKey(r.seq), stored(r), version)
	if err != nil {
		t.Fatal(err)
	}
	c, cancel := ctx()
	err = x.st.Write(c, namespace, op)
	cancel()
	if err != nil {
		t.Fatal(err)
	}
}

// A run backfilled while in flight remains repairable after an old replica
// changes its usage and terminal status without moving the tenant head.
func TestRollupsRepairChangesToABackfilledRun(t *testing.T) {
	st := state.NewMemory()
	x, _ := Open(st)
	at(x, t0.Add(time.Hour))
	record(t, x, "acme", "legacy", "lead", OriginAPI, 0, nil)
	x = at(forget(t, st, "acme"), t0.Add(time.Hour))
	keep(t, x)

	oldChangeRun(t, x, "acme", "legacy", func(r *Run) {
		r.Usage, r.final, r.UpdatedAt = usd(40), true, t0.Add(30*time.Minute)
	})
	keep(t, x)
	if w := x.Recent("acme", "", "", t0); w.Total != 1 || w.Failed != 0 || w.Spent != 40 {
		t.Fatalf("window after old usage update = %+v", w)
	}
	recs, _, err := st.List(context.Background(), namespace, "acme", state.Query{Prefix: rollupRepairPrefix, Limit: state.MaxList})
	if err != nil || len(recs) != 1 {
		t.Fatalf("repair trackers after usage update = %d, %v", len(recs), err)
	}

	oldChangeRun(t, x, "acme", "legacy", func(r *Run) {
		r.Status, r.Usage, r.UpdatedAt = Failed, usd(90), t0.Add(45*time.Minute)
	})
	keep(t, x)
	if w := x.Recent("acme", "", "", t0); w.Total != 1 || w.Failed != 1 || w.Spent != 90 {
		t.Fatalf("window after old terminal update = %+v", w)
	}
	recs, _, err = st.List(context.Background(), namespace, "acme", state.Query{Prefix: rollupRepairPrefix, Limit: state.MaxList})
	if err != nil || len(recs) != 0 {
		t.Fatalf("repair trackers after terminal update = %d, %v", len(recs), err)
	}
}
