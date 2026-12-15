package readaudit

import (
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

func TestCapacityRefusesAnUnrecordableRead(t *testing.T) {
	st := state.NewMemory()
	s, _ := Open(st)
	full, _ := json.Marshal(DefaultMaxRecords)
	if err := st.Write(t.Context(), namespace, state.Put("acme", countKey, full)); err != nil {
		t.Fatal(err)
	}
	if err := s.Add("acme", Record{Subject: "ana", Route: "GET /api/projects", At: time.Now()}); err == nil {
		t.Fatal("capacity permitted an unrecordable read")
	}
	if n, err := s.count("acme"); err != nil || n.Total != DefaultMaxRecords {
		t.Fatalf("capacity exceeded: %d, %v", n.Total, err)
	}
}

func TestListKeepsOnlyTheNewestBoundedRows(t *testing.T) {
	s, _ := Open(nil)
	at := time.Now().UTC()
	for i := range 600 {
		if err := s.Add("acme", Record{Subject: "ana", Route: "GET /api/projects", At: at.Add(time.Duration(i) * time.Second)}); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := s.List("acme", at, at.Add(time.Hour), 1000)
	if err != nil || len(rows) != 500 || !rows[0].At.Equal(at.Add(599*time.Second)) || !rows[499].At.Equal(at.Add(100*time.Second)) {
		t.Fatalf("unbounded or unordered rows: %d, %v", len(rows), err)
	}
}

// The reads one response shows are recorded together or not at all, on both
// backends: a set with an invalid record, or one that would pass the
// tenant's cap, writes none of them and leaves the count where it was.
func TestAResponsesReadsAreRecordedTogetherOrNotAtAll(t *testing.T) {
	statetest.Each(t, func(t *testing.T, open func(*testing.T) state.Store) {
		st := open(t)
		s, err := Open(st)
		if err != nil {
			t.Fatal(err)
		}
		at := time.Now().UTC()
		read := func(thread string) Record {
			return Record{Subject: "ana", Project: "launch", Thread: thread, Route: "GET /api/sessions", At: at}
		}
		kept := func() int {
			t.Helper()
			all, err := s.List("acme", at.Add(-time.Hour), at.Add(time.Hour), MaxRows)
			if err != nil {
				t.Fatal(err)
			}
			return len(all)
		}
		if err := s.AddAll("acme", []Record{read("s_a"), {Subject: "ana"}, read("s_c")}); err == nil || kept() != 0 {
			t.Fatalf("a set with an invalid record = %v, and kept %d records", err, kept())
		}
		if err := s.AddAll("acme", nil); err != nil || kept() != 0 {
			t.Fatalf("no records = %v, and kept %d", err, kept())
		}
		// Two records short of the cap.
		near, _ := json.Marshal(DefaultMaxRecords - 2)
		if err := st.Write(t.Context(), namespace, state.Put("acme", countKey, near)); err != nil {
			t.Fatal(err)
		}
		if err := s.AddAll("acme", []Record{read("s_a"), read("s_b"), read("s_c")}); err == nil || kept() != 0 {
			t.Fatalf("three records with room for two = %v, and kept %d records", err, kept())
		}
		if n, err := s.count("acme"); err != nil || n.Total != DefaultMaxRecords-2 {
			t.Fatalf("the refused set moved the count to %d, %v", n.Total, err)
		}
		if err := s.AddAll("acme", []Record{read("s_a"), read("s_b")}); err != nil || kept() != 2 {
			t.Fatalf("two records with room for two = %v, and kept %d records", err, kept())
		}
		if n, err := s.count("acme"); err != nil || n.Total != DefaultMaxRecords {
			t.Fatalf("the count after two records = %d, %v", n.Total, err)
		}
	})
}

// Reads recorded at once through two processes never take the tenant past
// its cap: exactly as many are recorded as it holds, and the rest refused.
func TestReadsAtOnceNeverPassTheCap(t *testing.T) {
	statetest.Processes(t, func(t *testing.T, a, b state.Store) {
		const limit, readers = 30, 80
		one, err := Open(a, WithMaxRecords(limit), WithSharding(true))
		if err != nil {
			t.Fatal(err)
		}
		two, err := Open(b, WithMaxRecords(limit), WithSharding(true))
		if err != nil {
			t.Fatal(err)
		}
		at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
		var recorded, refused atomic.Int64
		var wg sync.WaitGroup
		for i := range readers {
			s := []*Store{one, two}[i%2]
			wg.Go(func() {
				err := s.Add("acme", Record{Subject: fmt.Sprintf("p%02d", i), Route: "GET /x", At: at})
				switch {
				case err == nil:
					recorded.Add(1)
				case errors.Is(err, ErrCapacity):
					refused.Add(1)
				default:
					t.Error(err)
				}
			})
		}
		wg.Wait()
		if recorded.Load() != limit || refused.Load() != readers-limit {
			t.Fatalf("%d recorded and %d refused, want %d and %d", recorded.Load(), refused.Load(), limit, readers-limit)
		}
		if n, err := one.count("acme"); err != nil || n.Total != limit {
			t.Fatalf("count %d, %v", n.Total, err)
		}
	})
}

// A full read audit makes room from records its workspace's retention has
// passed before it refuses a read, and only those go.
func TestAFullReadAuditMakesRoomFromWhatRetentionPassed(t *testing.T) {
	statetest.Each(t, func(t *testing.T, open func(*testing.T) state.Store) {
		s, err := Open(open(t), WithMaxRecords(4), WithRetention(func(string) time.Duration { return time.Hour }))
		if err != nil {
			t.Fatal(err)
		}
		t0 := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
		read := func(at time.Time) Record { return Record{Subject: "ana", Route: "GET /x", At: at} }
		if err := s.AddAll("acme", []Record{read(t0), read(t0), read(t0.Add(90 * time.Minute)), read(t0.Add(90 * time.Minute))}); err != nil {
			t.Fatal(err)
		}
		if err := s.Add("acme", read(t0.Add(30*time.Minute))); !errors.Is(err, ErrCapacity) {
			t.Fatalf("a full read audit with nothing past retention = %v", err)
		}
		if err := s.AddAll("acme", []Record{read(t0.Add(2 * time.Hour)), read(t0.Add(2 * time.Hour))}); err != nil {
			t.Fatalf("a full read audit with two records past retention = %v", err)
		}
		kept, err := s.List("acme", t0.Add(-time.Hour), t0.Add(3*time.Hour), MaxRows)
		if err != nil || len(kept) != 4 {
			t.Fatalf("%d kept, %v", len(kept), err)
		}
		for _, r := range kept {
			if r.At.Before(t0.Add(time.Hour)) {
				t.Fatalf("kept a record past retention: %+v", r)
			}
		}
	})
}
