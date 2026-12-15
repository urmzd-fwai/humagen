package runs

import (
	"context"
	"fmt"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/urmzd/humagen-sdk/orchestration/runtime"

	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/call"
	"github.com/urmzd/humagen/pkg/state"
	"github.com/urmzd/humagen/pkg/state/statetest"
)

// noTexts is a store that keeps no texts, so an index on it scans for a
// search, as an earlier release did.
type noTexts struct{ state.Store }

// countedRuns counts the statements a store is asked, and the records they
// return.
type countedRuns struct {
	state.Store
	statements, rows atomic.Int64
}

func (c *countedRuns) Lookup(ctx context.Context, namespace, tenant, key string) (state.Record, error) {
	c.statements.Add(1)
	r, err := c.Store.Lookup(ctx, namespace, tenant, key)
	if err == nil {
		c.rows.Add(1)
	}
	return r, err
}

func (c *countedRuns) List(ctx context.Context, namespace, tenant string, q state.Query) ([]state.Record, string, error) {
	c.statements.Add(1)
	recs, next, err := c.Store.List(ctx, namespace, tenant, q)
	c.rows.Add(int64(len(recs)))
	return recs, next, err
}

func (c *countedRuns) LookupMany(ctx context.Context, namespace, tenant string, keys []string) ([]state.Record, error) {
	c.statements.Add(1)
	recs, err := state.LookupMany(ctx, c.Store, namespace, tenant, keys)
	c.rows.Add(int64(len(recs)))
	return recs, err
}

func (c *countedRuns) SearchText(ctx context.Context, namespace, tenant string, q state.TextQuery) ([]state.TextHit, error) {
	c.statements.Add(1)
	hits, err := state.SearchText(ctx, c.Store, namespace, tenant, q)
	c.rows.Add(int64(len(hits)))
	return hits, err
}

// runReference records turns a search is checked against: asked and
// answered words, a called run whose words are never found, another
// workspace, and turns at different times.
func runReference(t *testing.T, x *Index) {
	t.Helper()
	ask := func(id, tenant, text string, at time.Duration) {
		t.Helper()
		tag := wire.NewEvent(wire.Raise{ID: id, Tenant: tenant, Agent: "lead", Origin: OriginAPI, Text: "prepared context " + text, Context: map[string]string{MetaAsk: text}, At: t0.Add(at)})
		if err := x.Record(id, tag, 1); err != nil {
			t.Fatal(err)
		}
	}
	ask("r-plan", "acme", "Draft the Zephyr launch plan", 0)
	x.End("acme", "r-plan", Completed, "The plan: café opens at 9, budget 2026", "", t0.Add(time.Minute))
	ask("r-ops", "acme", "Summarize the outage", time.Minute)
	x.End("acme", "r-ops", Completed, "ZEPHYR was down; the café closed", "", t0.Add(2*time.Minute))
	ask("r-open", "acme", "zephyr question still open", 2*time.Minute)
	ask("r-other", "globex", "zephyr elsewhere", 0)
	root := wire.NewEvent(wire.Raise{ID: "root", Tenant: "acme", Agent: "lead", Origin: OriginAPI, Context: map[string]string{MetaAsk: "parent asks about rockets"}, At: t0.Add(3 * time.Minute)})
	child, err := call.New(root, call.Request{Key: "work", Agent: "helper", Text: "zephyr in a called run", Mode: call.Subagent},
		call.State{}, call.Limits{MaxDepth: 2, MaxFanOut: 2}, t0.Add(3*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if err := x.Record(runtime.RunID("acme", root.ID), root, 1); err != nil {
		t.Fatal(err)
	}
	if err := x.Record(runtime.RunID("acme", child.ID), child, 1); err != nil {
		t.Fatal(err)
	}
	x.End("acme", runtime.RunID("acme", child.ID), Completed, "zephyr child answer", "", t0.Add(4*time.Minute))
}

var runQueries = []struct {
	q     string
	since time.Duration
	limit int
}{
	{q: "zephyr"},
	{q: "café ZEPHYR"},
	{q: "plan 2026"},
	{q: "prepared"},
	{q: "rockets"},
	{q: "zephyr", since: 90 * time.Second},
	{q: "zephyr", limit: 1},
	{q: "nothing says this"},
	{q: "?!"},
}

func runSearched(x *Index, q string, since time.Duration, limit int) []string {
	if limit == 0 {
		limit = 50
	}
	var out []string
	for _, r := range x.Search("acme", q, t0.Add(since), limit, nil) {
		out = append(out, r.ID)
	}
	return out
}

func TestRunTextSearchFindsWhatTheScanFound(t *testing.T) {
	statetest.Each(t, func(t *testing.T, open func(t *testing.T) state.Store) {
		st := open(t)
		earlier, err := Open(noTexts{st})
		if err != nil {
			t.Fatal(err)
		}
		runReference(t, earlier)
		want := make([][]string, len(runQueries))
		for i, rq := range runQueries {
			want[i] = runSearched(earlier, rq.q, rq.since, rq.limit)
		}
		if !slices.Equal(want[0], []string{"r-open", "r-ops", "r-plan"}) {
			t.Fatalf("the scan found %v", want[0])
		}
		x, err := Open(st)
		if err != nil {
			t.Fatal(err)
		}
		for i, rq := range runQueries {
			if got := runSearched(x, rq.q, rq.since, rq.limit); !slices.Equal(got, want[i]) {
				t.Fatalf("before building, %q found %v, want %v", rq.q, got, want[i])
			}
		}
		if err := x.BuildTexts("acme"); err != nil {
			t.Fatal(err)
		}
		if ready, err := x.textsReady("acme"); err != nil || !ready {
			t.Fatalf("not built: %v", err)
		}
		for i, rq := range runQueries {
			if got := runSearched(x, rq.q, rq.since, rq.limit); !slices.Equal(got, want[i]) {
				t.Fatalf("after building, %q found %v, want %v", rq.q, got, want[i])
			}
		}
		// An answer recorded after is found by what it says.
		x.End("acme", "r-open", Completed, "answered with marmalade", "", t0.Add(5*time.Minute))
		if got := runSearched(x, "marmalade zephyr", 0, 0); !slices.Equal(got, []string{"r-open"}) {
			t.Fatalf("a new answer: %v", got)
		}
		// keep decides a page of turns at once.
		got := x.SearchPages("acme", "zephyr", t0, 50, func(page []Run) []Run {
			return slices.DeleteFunc(page, func(r Run) bool { return r.ID == "r-ops" })
		})
		if len(got) != 2 || got[0].ID != "r-open" || got[1].ID != "r-plan" {
			t.Fatalf("kept %+v", got)
		}
	})
}

func TestATenantsFirstRunMarksItsTextsBuilt(t *testing.T) {
	x := NewIndex()
	record(t, x, "acme", "r1", "lead", OriginAPI, 0, map[string]string{MetaAsk: "zephyr"})
	if ready, err := x.textsReady("acme"); err != nil || !ready {
		t.Fatalf("not built: %v", err)
	}
	if got := x.Search("acme", "zephyr", t0, 10, nil); len(got) != 1 {
		t.Fatalf("search = %+v", got)
	}
}

// A search for a rare word reads what it finds: as many statements and
// records with ten times the runs.
func TestRunTextSearchReadsStayFlatAsRunsGrow(t *testing.T) {
	statetest.Each(t, func(t *testing.T, open func(t *testing.T) state.Store) {
		measure := func(n int) (int64, int64) {
			c := &countedRuns{Store: open(t)}
			x, err := Open(c)
			if err != nil {
				t.Fatal(err)
			}
			for i := range n {
				text := fmt.Sprintf("common words %d", i)
				if i == n/2 {
					text = "the rare zephyr word"
				}
				record(t, x, "acme", fmt.Sprintf("r%d", i), "lead", OriginAPI, time.Duration(i)*time.Second, map[string]string{MetaAsk: text})
			}
			c.statements.Store(0)
			c.rows.Store(0)
			if got := x.Search("acme", "zephyr", t0, 20, nil); len(got) != 1 {
				t.Fatalf("%d runs: %+v", n, got)
			}
			return c.statements.Load(), c.rows.Load()
		}
		smallS, smallR := measure(20)
		largeS, largeR := measure(200)
		if smallS != largeS || smallR != largeR {
			t.Fatalf("reads grew: %d statements and %d records for 20 runs, %d and %d for 200", smallS, smallR, largeS, largeR)
		}
	})
}
