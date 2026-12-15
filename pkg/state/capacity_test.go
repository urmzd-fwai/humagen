package state_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/urmzd/humagen/pkg/state"
	"github.com/urmzd/humagen/pkg/state/statetest"
)

var testCapacity = state.Capacity{Base: "!n", Prefix: "!n:", Shards: 8}

func read(t *testing.T, st state.Store, tenant string) state.Count {
	t.Helper()
	n, err := testCapacity.Read(t.Context(), st, "counts", tenant)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// add adds n within limit as a store does: read, add, write at the versions
// read, again on a conflict. It reports false when the count has no room.
func add(st state.Store, tenant string, n, limit int) (bool, error) {
	ok := false
	err := state.Retry(func() error {
		c, err := testCapacity.Read(context.Background(), st, "counts", tenant)
		if err != nil {
			return err
		}
		if !c.Kept {
			c = c.Counted(0)
		}
		ops, room := c.Add(n, limit)
		if ok = room; !room {
			return nil
		}
		return st.Write(context.Background(), "counts", ops...)
	})
	return ok, err
}

// Writers adding at once on two processes never take the count past its
// cap, and the count is exact: as many adds succeed as the cap holds.
func TestACapacityIsNeverPassedByWritersAtOnce(t *testing.T) {
	statetest.Processes(t, func(t *testing.T, a, b state.Store) {
		const limit, writers = 50, 120
		var added atomic.Int64
		var wg sync.WaitGroup
		for i := range writers {
			st := []state.Store{a, b}[i%2]
			wg.Go(func() {
				ok, err := add(st, "acme", 1, limit)
				if err != nil {
					t.Error(err)
				}
				if ok {
					added.Add(1)
				}
			})
		}
		wg.Wait()
		if got := read(t, a, "acme").Total; added.Load() != limit || got != limit {
			t.Fatalf("%d adds succeeded and the count is %d, want both %d", added.Load(), got, limit)
		}
		if ok, err := add(b, "acme", 1, limit); ok || err != nil {
			t.Fatalf("an add past the cap = %v, %v", ok, err)
		}
	})
}

// Room taken away is spread across the shards, so the writers that use it
// pick among many shards, and a batch larger than one shard's share spans
// several.
func TestRemovingRecordsSpreadsTheRoom(t *testing.T) {
	st := state.NewMemory()
	const limit = 80 // ten a shard
	if ok, err := add(st, "acme", limit, limit); !ok || err != nil {
		t.Fatalf("filling the count = %v, %v", ok, err)
	}
	c := read(t, st, "acme")
	if err := st.Write(t.Context(), "counts", c.Remove(16, limit)...); err != nil {
		t.Fatal(err)
	}
	rows, _, err := st.List(t.Context(), "counts", "acme", state.Query{Prefix: "!n:", Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		var n int
		_ = json.Unmarshal(r.Value, &n)
		if n != 8 {
			t.Fatalf("shard %s holds %d after taking 16 from 8 full shards, want 8 in each", r.Key, n)
		}
	}
	if ok, err := add(st, "acme", 17, limit); ok || err != nil {
		t.Fatalf("17 into room for 16 = %v, %v", ok, err)
	}
	if ok, err := add(st, "acme", 16, limit); !ok || err != nil {
		t.Fatalf("16 into room for 16 = %v, %v", ok, err)
	}
	if got := read(t, st, "acme").Total; got != limit {
		t.Fatalf("count %d, want %d", got, limit)
	}
}

// A count an older release kept in one record stays part of the total:
// writers on this release add to the shards and leave it alone, and
// removing records takes from it first.
func TestACountKeptInOneRecordIsPartOfTheTotal(t *testing.T) {
	st := state.NewMemory()
	old, _ := json.Marshal(95)
	if err := st.Write(t.Context(), "counts", state.Put("acme", "!n", old)); err != nil {
		t.Fatal(err)
	}
	c := read(t, st, "acme")
	if !c.Kept || c.Total != 95 {
		t.Fatalf("read %+v", c)
	}
	for range 5 {
		if ok, err := add(st, "acme", 1, 100); !ok || err != nil {
			t.Fatalf("an add under the cap = %v, %v", ok, err)
		}
	}
	if ok, _ := add(st, "acme", 1, 100); ok {
		t.Fatal("an add passed the cap beside the old count")
	}
	base, err := st.Lookup(t.Context(), "counts", "acme", "!n")
	if err != nil || string(base.Value) != "95" || base.Version != 2 {
		t.Fatalf("expected one version change to fence the first shard: %s at %d, %v", base.Value, base.Version, err)
	}
	c = read(t, st, "acme")
	if err := st.Write(t.Context(), "counts", c.Remove(10, 100)...); err != nil {
		t.Fatal(err)
	}
	if raw, _ := st.Get(t.Context(), "counts", "acme", "!n"); string(raw) != "85" {
		t.Fatalf("the old count after removing 10 = %s, want 85", raw)
	}
	if got := read(t, st, "acme").Total; got != 90 {
		t.Fatalf("count %d, want 90", got)
	}
}

// A count not kept yet starts where its store says, and two writers that
// both start it conflict, so it is started once.
func TestACountIsStartedOnce(t *testing.T) {
	st := state.NewMemory()
	c := read(t, st, "acme")
	if c.Kept || c.Total != 0 {
		t.Fatalf("an empty count = %+v", c)
	}
	first, ok := c.Counted(7).Add(1, 100)
	second, ok2 := c.Counted(7).Add(1, 100)
	if !ok || !ok2 {
		t.Fatal("no room under the cap")
	}
	if err := st.Write(t.Context(), "counts", first...); err != nil {
		t.Fatal(err)
	}
	if err := st.Write(t.Context(), "counts", second...); !errors.Is(err, state.ErrConflict) {
		t.Fatalf("the second start = %v, want a conflict", err)
	}
	if got := read(t, st, "acme").Total; got != 8 {
		t.Fatalf("count %d, want 8", got)
	}
}

func TestACapacityNeedsItsKeys(t *testing.T) {
	for _, c := range []state.Capacity{{Prefix: "n:", Shards: 4}, {Base: "n", Shards: 4}, {Base: "n", Prefix: "n:"}, {Base: "n", Prefix: "n:", Shards: 101}} {
		if _, err := c.Read(t.Context(), state.NewMemory(), "counts", "acme"); !errors.Is(err, state.ErrInvalid) {
			t.Fatalf("%+v = %v", c, err)
		}
	}
}

func TestCompatibleCounterSurvivesCutover(t *testing.T) {
	st := state.NewMemory()
	ctx := t.Context()
	write := func(c state.Count) error {
		ops, ok := c.Add(1, 10)
		if !ok {
			t.Fatal("unexpected refusal")
		}
		return st.Write(ctx, "counts", ops...)
	}
	if err := write(read(t, st, "acme").Compatible()); err != nil {
		t.Fatal(err)
	}
	if raw, _ := st.Get(ctx, "counts", "acme", testCapacity.Base); string(raw) != "1" {
		t.Fatal("legacy reader missed a record")
	}
	stale := read(t, st, "acme").Compatible()
	if err := write(read(t, st, "acme")); err != nil {
		t.Fatal(err)
	}
	if err := write(stale); err == nil {
		t.Fatal("a stale writer crossed the cutover")
	}
	if err := write(read(t, st, "acme").Compatible()); err != nil {
		t.Fatal(err)
	}
	if got := read(t, st, "acme").Total; got != 3 {
		t.Fatalf("got %d", got)
	}
}
