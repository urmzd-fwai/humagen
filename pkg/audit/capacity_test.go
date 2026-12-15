package audit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/urmzd/humagen/pkg/state"
	"github.com/urmzd/humagen/pkg/state/statetest"
)

// conflicted is a store that counts the writes that lost to another writer.
// Each call takes a millisecond more, as a database's round trip does, so
// writers at once overlap on memory too.
type conflicted struct {
	state.Store
	n *atomic.Int64
}

func (c conflicted) Write(ctx context.Context, namespace string, ops ...state.Op) error {
	time.Sleep(time.Millisecond)
	err := c.Store.Write(ctx, namespace, ops...)
	if errors.Is(err, state.ErrConflict) {
		c.n.Add(1)
	}
	return err
}

func (c conflicted) LookupMany(ctx context.Context, namespace, tenant string, keys []string) ([]state.Record, error) {
	time.Sleep(time.Millisecond)
	return state.LookupMany(ctx, c.Store, namespace, tenant, keys)
}

// Many attempts begun at once through two processes all succeed, the count
// is exact, and they seldom write over each other: each adds to a shard of
// the count picked at random, not to one record every attempt changes. With
// one record, a hundred writers at once lose ten or more writes each; the
// bound here is four.
func TestBeginsAtOnceDoNotWaitOnOneRecord(t *testing.T) {
	statetest.Processes(t, func(t *testing.T, a, b state.Store) {
		var lost atomic.Int64
		one, err := Open(conflicted{a, &lost}, WithSharding(true))
		if err != nil {
			t.Fatal(err)
		}
		two, err := Open(conflicted{b, &lost}, WithSharding(true))
		if err != nil {
			t.Fatal(err)
		}
		now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
		change := Change{Action: "source.create", Resource: "source", ID: "x"}
		// The workspace's first attempt starts its count.
		if _, err := one.Begin("acme", "first", change, now); err != nil {
			t.Fatal(err)
		}
		lost.Store(0)
		const writers = 100
		var wg sync.WaitGroup
		for i := range writers {
			s := []*Store{one, two}[i%2]
			wg.Go(func() {
				if _, err := s.Begin("acme", fmt.Sprintf("p%03d", i), change, now); err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
		if n, err := one.count("acme"); err != nil || n.Total != writers+1 {
			t.Fatalf("count %d, %v", n.Total, err)
		}
		t.Logf("%d attempts begun at once lost %d writes to another writer", writers, lost.Load())
		if lost.Load() > 4*writers {
			t.Fatalf("%d attempts lost %d writes: they wait on one record", writers, lost.Load())
		}
	})
}

// A full log makes room from records its workspace's retention has passed
// before it refuses: an attempt then succeeds, and only records older than
// the retention go. With every record younger, it refuses, and nothing goes.
func TestAFullLogMakesRoomFromWhatRetentionPassed(t *testing.T) {
	statetest.Each(t, func(t *testing.T, open func(*testing.T) state.Store) {
		st := open(t)
		s, err := Open(st, WithMaxRecords(10), WithRetention(func(string) time.Duration { return time.Hour }))
		if err != nil {
			t.Fatal(err)
		}
		t0 := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
		change := Change{Action: "source.create", Resource: "source", ID: "x"}
		for i := range 10 {
			at := t0
			if i >= 6 {
				at = t0.Add(90 * time.Minute)
			}
			if err := s.Record("acme", "ada", change, at); err != nil {
				t.Fatal(err)
			}
		}
		// Every record is younger than an hour at t0+30m.
		if _, err := s.Begin("acme", "ada", change, t0.Add(30*time.Minute)); !errors.Is(err, ErrCapacity) {
			t.Fatalf("a full log with nothing past retention = %v, want ErrCapacity", err)
		}
		// At t0+2h the six from t0 are past it; the four from t0+90m are not.
		if _, err := s.Begin("acme", "ada", change, t0.Add(2*time.Hour)); err != nil {
			t.Fatalf("a full log with records past retention = %v", err)
		}
		rows, err := s.List("acme", Query{From: t0.Add(-time.Hour), To: t0.Add(3 * time.Hour), Limit: MaxRows}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 5 {
			t.Fatalf("%d records kept, want the four younger than retention and the new one", len(rows))
		}
		for _, r := range rows {
			if r.At.Before(t0.Add(time.Hour)) {
				t.Fatalf("a record younger than retention went, or an older one stayed: %+v", r)
			}
		}
		if n, err := s.count("acme"); err != nil || n.Total != 5 {
			t.Fatalf("count %d, %v", n.Total, err)
		}
	})
}

// Without a retention, a full log refuses until Retain makes room, and the
// cap left out is DefaultMaxRecords.
func TestAFullLogWithNoRetentionRefuses(t *testing.T) {
	st := state.NewMemory()
	s, err := Open(st, WithMaxRecords(3))
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	change := Change{Action: "source.create", Resource: "source", ID: "x"}
	for range 3 {
		if err := s.Record("acme", "ada", change, t0); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Begin("acme", "ada", change, t0.Add(365*24*time.Hour)); !errors.Is(err, ErrCapacity) {
		t.Fatalf("a full log with no retention = %v", err)
	}
	if err := s.Retain("acme", t0.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Begin("acme", "ada", change, t0.Add(365*24*time.Hour)); err != nil {
		t.Fatalf("after retention = %v", err)
	}
	if d, _ := Open(st, WithMaxRecords(0)); d.max != DefaultMaxRecords {
		t.Fatalf("the cap left out = %d", d.max)
	}
}

// Observed is one record of something already over: it spans from its
// first attempt to its last, keeps its outcome, and counts once.
func TestObservedIsOneRecordSpanningItsAttempts(t *testing.T) {
	s, err := Open(nil)
	if err != nil {
		t.Fatal(err)
	}
	first := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	last := first.Add(3 * time.Minute)
	change := Change{Action: "sandbox.egress", Resource: "egress_host", ID: "blocked.example:443", After: map[string]string{"requests": "40"}}
	if err := s.Observed("acme", "agent:writer", change, first, last, errors.New("refused")); err != nil {
		t.Fatal(err)
	}
	if err := s.Observed("acme", "agent:writer", change, last, first, nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("finished before it began = %v", err)
	}
	rows, err := s.List("acme", Query{From: first.Add(-time.Hour), To: first.Add(time.Hour)}, nil)
	if err != nil || len(rows) != 1 {
		t.Fatalf("%+v, %v", rows, err)
	}
	if r := rows[0]; r.Outcome != Failed || !r.At.Equal(first) || !r.FinishedAt.Equal(last) || r.After["requests"] != "40" {
		t.Fatalf("record = %+v", r)
	}
	if n, err := s.count("acme"); err != nil || n.Total != 1 {
		t.Fatalf("count %d, %v", n.Total, err)
	}
}

// A tenant counted by an older release, in one record, keeps its count:
// new attempts add beside it and retention takes from it first.
func TestACountAnOlderReleaseKeptStaysRight(t *testing.T) {
	st := state.NewMemory()
	s, err := Open(st, WithSharding(true))
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for i := range 3 {
		r := Record{ID: fmt.Sprintf("a_%032x", i+1), Actor: "ada", At: t0, Outcome: Pending, Change: Change{Action: "source.create", Resource: "source", ID: "old", Scope: "workspace"}}
		raw, _ := json.Marshal(r)
		if err := st.Write(t.Context(), namespace, state.Put("acme", r.ID, raw), state.Put("acme", indexKey(r), raw)); err != nil {
			t.Fatal(err)
		}
	}
	old, _ := json.Marshal(3)
	if err := st.Write(t.Context(), namespace, state.Put("acme", countKey, old)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Begin("acme", "ada", Change{Action: "source.create", Resource: "source", ID: "new"}, t0.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if n, err := s.count("acme"); err != nil || n.Total != 4 {
		t.Fatalf("count %d, %v", n.Total, err)
	}
	if err := s.Retain("acme", t0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if raw, _ := st.Get(t.Context(), namespace, "acme", countKey); string(raw) != "0" {
		t.Fatalf("the older count after retention = %s, want 0", raw)
	}
	if n, err := s.count("acme"); err != nil || n.Total != 1 {
		t.Fatalf("count %d, %v", n.Total, err)
	}
}
