package operations_test

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/urmzd/humagen/pkg/operations"
	"github.com/urmzd/humagen/pkg/state"
	"github.com/urmzd/humagen/pkg/state/statetest"
)

// counted is a state store that counts its statements by kind.
type counted struct {
	state.Store
	mu sync.Mutex
	by map[string]int
}

func (c *counted) note(kind string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.by == nil {
		c.by = map[string]int{}
	}
	c.by[kind]++
}

func (c *counted) Lookup(ctx context.Context, ns, t, k string) (state.Record, error) {
	c.note("lookup")
	return c.Store.Lookup(ctx, ns, t, k)
}

func (c *counted) LookupMany(ctx context.Context, ns, t string, keys []string) ([]state.Record, error) {
	c.note("many")
	return c.Store.(state.Many).LookupMany(ctx, ns, t, keys)
}

func (c *counted) List(ctx context.Context, ns, t string, q state.Query) ([]state.Record, string, error) {
	c.note("list")
	return c.Store.List(ctx, ns, t, q)
}

func (c *counted) Write(ctx context.Context, ns string, ops ...state.Op) error {
	c.note("write")
	return c.Store.Write(ctx, ns, ops...)
}

func (c *counted) during(fn func()) map[string]int {
	c.mu.Lock()
	c.by = nil
	c.mu.Unlock()
	fn()
	c.mu.Lock()
	defer c.mu.Unlock()
	return maps.Clone(c.by)
}

func assignment(id string, due time.Time) operations.Assignment {
	return operations.Assignment{ID: id, Agent: "helper", Project: "p", Owner: "owner", Goal: "Inspect the queue", DoneWhen: "Report queued items", State: operations.Requested, DueAt: due}
}

// Due reads the deadlines that passed and the work that needs a person from
// their indexes: the statements a call costs do not grow with the
// assignments a tenant holds, and the one whose deadline passed is recorded
// as missed and noticed, as before.
func TestDueReadsTheIndexesNotEveryRecord(t *testing.T) {
	quiet := map[int]map[string]int{}
	for _, n := range []int{10, 600} {
		st := &counted{Store: state.NewMemory()}
		s, err := operations.Open(st)
		if err != nil {
			t.Fatal(err)
		}
		at := time.Now().UTC()
		for i := range n {
			if _, err := s.SetAssignment("t", assignment(fmt.Sprintf("later-%04d", i), at.Add(time.Duration(i+1)*time.Hour)), 0, "owner", at); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := s.SetAssignment("t", assignment("late", at.Add(time.Minute)), 0, "owner", at); err != nil {
			t.Fatal(err)
		}
		notices, err := s.Due("t", at.Add(2*time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		if len(notices) != 1 || notices[0].ID != "late" || notices[0].Kind != "assignment" {
			t.Fatalf("%d assignments: notices %+v, want the late one", n, notices)
		}
		if a, _, _ := s.Assignment("t", "late"); a.State != operations.NeedsPerson || !a.DeadlineMissed {
			t.Fatalf("the late assignment is %q (missed %v)", a.State, a.DeadlineMissed)
		}
		if a, _, _ := s.Assignment("t", "later-0000"); a.State != operations.Requested {
			t.Fatalf("an assignment not due yet is %q", a.State)
		}
		quiet[n] = st.during(func() {
			again, err := s.Due("t", at.Add(2*time.Minute))
			if err != nil || len(again) != 1 {
				t.Fatalf("a second call: %+v, %v", again, err)
			}
		})
	}
	if !maps.Equal(quiet[10], quiet[600]) {
		t.Fatalf("Due costs more with more assignments:\n10:  %v\n600: %v", quiet[10], quiet[600])
	}
}

// A class lists the assignments that are in it as they move in and out, a
// page at a time.
func TestAssignmentsInFollowsTheClass(t *testing.T) {
	statetest.Each(t, func(t *testing.T, open func(*testing.T) state.Store) {
		s, err := operations.Open(open(t))
		if err != nil {
			t.Fatal(err)
		}
		at := time.Now().UTC()
		ids := func(c operations.Class, after string, limit int) ([]string, string) {
			t.Helper()
			got, next, err := s.AssignmentsIn("t", c, after, limit)
			if err != nil {
				t.Fatal(err)
			}
			var out []string
			for _, a := range got {
				out = append(out, a.ID)
			}
			return out, next
		}
		for _, id := range []string{"a", "b", "c"} {
			a, err := s.SetAssignment("t", assignment(id, time.Time{}), 0, "owner", at)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.Reserve("t", a.ID, "run-"+id, a.Version, at); err != nil {
				t.Fatal(err)
			}
		}
		cron := assignment("nightly", time.Time{})
		cron.Cron, cron.Schedule = "0 3 * * *", "assignment-nightly"
		if _, err := s.SetAssignment("t", cron, 0, "owner", at); err != nil {
			t.Fatal(err)
		}
		if got, next := ids(operations.Settling, "", 2); !slices.Equal(got, []string{"a", "b"}) || next != "b" {
			t.Fatalf("first page = %v, next %q", got, next)
		}
		if got, next := ids(operations.Settling, "b", 2); !slices.Equal(got, []string{"c"}) || next != "" {
			t.Fatalf("second page = %v, next %q", got, next)
		}
		if got, _ := ids(operations.Scheduled, "", 0); !slices.Equal(got, []string{"nightly"}) {
			t.Fatalf("scheduled = %v", got)
		}
		if err := s.Settle("t", "run-b", true, at); err != nil {
			t.Fatal(err)
		}
		if got, _ := ids(operations.Settling, "", 0); !slices.Equal(got, []string{"a", "c"}) {
			t.Fatalf("after b settled = %v", got)
		}
		if got, _ := ids(operations.SourceWatching, "", 0); len(got) != 0 {
			t.Fatalf("source-watching = %v", got)
		}
	})
}

// A record written without its indexes, as a release before them wrote it,
// is found by none of the indexed reads until Reindex lists it. Reindex then
// writes nothing more, and drops an index key whose record is gone.
func TestReindexListsRecordsWrittenWithoutIndexes(t *testing.T) {
	statetest.Each(t, func(t *testing.T, open func(*testing.T) state.Store) {
		st := open(t)
		s, err := operations.Open(st)
		if err != nil {
			t.Fatal(err)
		}
		at := time.Now().UTC()
		// Written through the store, then stripped of its index keys.
		a, err := s.SetAssignment("t", assignment("old", at.Add(time.Minute)), 0, "owner", at)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.Reserve("t", a.ID, "run-old", a.Version, at); err != nil {
			t.Fatal(err)
		}
		ctx := context.Background()
		keys, _, err := st.List(ctx, "operations", "t", state.Query{Prefix: "ix:", Limit: 100})
		if err != nil || len(keys) == 0 {
			t.Fatalf("index keys = %v, %v", keys, err)
		}
		var drop []state.Op
		for _, k := range keys {
			drop = append(drop, state.Delete("t", k.Key))
		}
		orphan, _ := json.Marshal("assignment:gone")
		drop = append(drop, state.Put("t", "ix:settling:gone", orphan))
		if err := st.Write(ctx, "operations", drop...); err != nil {
			t.Fatal(err)
		}
		if got, _, _ := s.AssignmentsIn("t", operations.Settling, "", 0); len(got) != 0 {
			t.Fatalf("an unindexed record was listed: %+v", got)
		}

		n, err := s.Reindex("t")
		if err != nil || n != 1 {
			t.Fatalf("Reindex = %d, %v; want the one record", n, err)
		}
		if got, _, _ := s.AssignmentsIn("t", operations.Settling, "", 0); len(got) != 1 || got[0].ID != "old" {
			t.Fatalf("after Reindex the class holds %+v", got)
		}
		notices, err := s.Due("t", at.Add(2*time.Minute))
		if err != nil || len(notices) != 1 || notices[0].ID != "old" {
			t.Fatalf("after Reindex the missed deadline is %+v, %v", notices, err)
		}
		if n, err := s.Reindex("t"); err != nil || n != 0 {
			t.Fatalf("a second Reindex wrote %d records (%v)", n, err)
		}
		if _, err := st.Lookup(ctx, "operations", "t", "ix:settling:gone"); err == nil {
			t.Fatal("an index key naming no record was kept")
		}
	})
}
