package threads_test

import (
	"errors"
	"testing"
	"time"

	"github.com/urmzd/humagen/pkg/state"
	"github.com/urmzd/humagen/pkg/state/statetest"
	"github.com/urmzd/humagen/pkg/threads"
)

// A tenant holds the limits the store is told for it, and another tenant
// keeps the defaults. A read of every record follows the limit, and reads
// what a tenant already holds when its limit was set lower since, so a
// lowered limit refuses new threads without breaking a list.
func TestATenantsOwnLimitsHoldItsThreads(t *testing.T) {
	statetest.Each(t, func(t *testing.T, open func(*testing.T) state.Store) {
		s, err := threads.Open(open(t))
		if err != nil {
			t.Fatal(err)
		}
		lim := threads.Limits{Threads: 3, ProjectThreads: 2}
		s.Limit(func(tenant string) threads.Limits {
			if tenant == "acme" {
				return lim
			}
			return threads.Limits{}
		})
		for range 2 {
			start(t, s, "acme", shared("Globex", "general"), msg("dana", "hi"))
		}
		if _, _, err := s.Start("acme", shared("Globex", "general"), msg("dana", "one more"), t0); !errors.Is(err, threads.ErrLimit) {
			t.Fatalf("one past the project's own limit = %v, want ErrLimit", err)
		}
		elsewhere, _ := start(t, s, "acme", shared("Initech", "general"), msg("dana", "hi"))
		if _, _, err := s.Start("acme", shared("Hooli", "general"), msg("dana", "one more"), t0); !errors.Is(err, threads.ErrLimit) {
			t.Fatalf("one past the workspace's own limit = %v, want ErrLimit", err)
		}
		// A move into a full project is refused by the same limit.
		if _, err := s.Share("acme", elsewhere.ID, elsewhere.Version, "Globex", "general", "", nil, "", nil, nil, "dana", t0); !errors.Is(err, threads.ErrLimit) {
			t.Fatalf("a move into a project at its own limit = %v, want ErrLimit", err)
		}
		for range 3 {
			start(t, s, "initech", shared("Globex", "general"), msg("dana", "hi"))
		}

		// Lowered below what it holds: no new thread, every list still reads.
		lim = threads.Limits{Threads: 1, ProjectThreads: 1}
		if _, _, err := s.Start("acme", shared("Hooli", "general"), msg("dana", "one more"), t0); !errors.Is(err, threads.ErrLimit) {
			t.Fatalf("a thread past a lowered limit = %v, want ErrLimit", err)
		}
		got, _, err := s.Summaries("acme", func(threads.Thread) bool { return true })
		if err != nil || len(got) != 3 {
			t.Fatalf("summaries past a lowered limit = %d, %v", len(got), err)
		}
		page, _, err := s.List("acme", threads.Query{Project: "Globex", Limit: 10})
		if err != nil || len(page) != 2 {
			t.Fatalf("a project's list past a lowered limit = %d, %v", len(page), err)
		}
		ids, err := s.Members("acme", threads.PersonMember("dana"))
		if err != nil || len(ids) != 3 {
			t.Fatalf("members past a lowered limit = %v, %v", ids, err)
		}
	})
}

// Idle lists the threads unchanged since a time, the longest unchanged
// first, a page at a time, and never one changed since.
func TestIdleListsTheLongestUnchangedFirst(t *testing.T) {
	statetest.Each(t, func(t *testing.T, open func(*testing.T) state.Store) {
		s, err := threads.Open(open(t))
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for i := range 5 {
			th, _, err := s.Start("acme", shared("Globex", "general"), msg("dana", "hi"), t0.Add(time.Duration(i)*time.Hour))
			if err != nil {
				t.Fatal(err)
			}
			ids = append(ids, th.ID)
		}
		// The oldest is active again: it is no longer idle.
		post(t, s, "acme", ids[0], msg("dana", "back"), t0.Add(10*time.Hour))

		var got []string
		after := ""
		for {
			page, next, err := s.Idle("acme", t0.Add(3*time.Hour), after, 1)
			if err != nil {
				t.Fatal(err)
			}
			for _, a := range page {
				got = append(got, a.ID)
				if a.Project != "Globex" || !a.At.Before(t0.Add(3*time.Hour)) {
					t.Fatalf("an idle entry = %+v", a)
				}
			}
			after = next
			if len(page) < 1 {
				break
			}
		}
		if want := []string{ids[1], ids[2]}; len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
			t.Fatalf("idle = %v, want %v", got, want)
		}
		if page, next, err := s.Idle("globex", t0.Add(time.Hour), "", 10); err != nil || len(page) != 0 || next != "" {
			t.Fatalf("another tenant's idle = %v %q %v", page, next, err)
		}
		// Read on from where a full read stopped, a thread that went idle
		// since is found, and none read already.
		later, _, err := s.Idle("acme", t0.Add(5*time.Hour), after, 10)
		if err != nil || len(later) != 2 || later[0].ID != ids[3] || later[1].ID != ids[4] {
			t.Fatalf("idle read on = %+v, %v", later, err)
		}
	})
}

// ArchiveIdle archives a thread only while it is unchanged since a time and
// not archived yet, so a message posted after retention read it keeps it.
func TestArchiveIdleLeavesAThreadChangedSince(t *testing.T) {
	s := threads.NewStore()
	quiet, _ := start(t, s, "acme", shared("Globex", "general"), msg("dana", "hi"))
	busy, _ := start(t, s, "acme", shared("Globex", "general"), msg("dana", "hi"))
	post(t, s, "acme", busy.ID, msg("dana", "still here"), t0.Add(48*time.Hour))
	a := &threads.Archive{By: "system:retention", At: t0.Add(72 * time.Hour), DeleteAfter: t0.Add(72*time.Hour + threads.DeletionDelay)}
	before := t0.Add(24 * time.Hour)
	if th, done, err := s.ArchiveIdle("acme", quiet.ID, a, before); err != nil || !done || th.Archive == nil || th.Archive.By != "system:retention" {
		t.Fatalf("an idle thread = %+v, %v, %v", th.Archive, done, err)
	}
	if _, done, err := s.ArchiveIdle("acme", quiet.ID, a, before); err != nil || done {
		t.Fatalf("archiving again = %v, %v", done, err)
	}
	if th, done, err := s.ArchiveIdle("acme", busy.ID, a, before); err != nil || done || th.Archive != nil {
		t.Fatalf("a thread changed since = %+v, %v, %v", th.Archive, done, err)
	}
}
