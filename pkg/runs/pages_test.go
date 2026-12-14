package runs

import (
	"slices"
	"testing"
	"time"

	"github.com/urmzd/humagen/pkg/state"
	"github.com/urmzd/humagen/pkg/state/statetest"
)

// The order of conversations by activity is read a page at a time, the
// latest active first, from just after any place in it, on every backend.
func TestConversationsByActivityAreReadAPageAtATime(t *testing.T) {
	statetest.Each(t, func(t *testing.T, open func(*testing.T) state.Store) {
		x, err := Open(open(t))
		if err != nil {
			t.Fatal(err)
		}
		var want []string
		for i, id := range []string{"t0", "t1", "t2", "t3", "t4"} {
			record(t, x, "acme", id, "lead", "api", time.Duration(i)*time.Minute, nil)
			want = append([]string{id}, want...)
		}
		record(t, x, "globex", "other", "lead", "api", 0, nil)
		var got []string
		for after := ""; ; {
			page, next, err := x.ThreadsAfter("acme", after, 2)
			if err != nil {
				t.Fatal(err)
			}
			for _, s := range page {
				got = append(got, s.ID)
			}
			if next == "" {
				break
			}
			after = next
		}
		if !slices.Equal(got, want) {
			t.Fatalf("by activity = %v, want %v", got, want)
		}
		top, _, err := x.ThreadsAfter("acme", "", 1)
		if err != nil || len(top) != 1 {
			t.Fatal(top, err)
		}
		rest, _, err := x.ThreadsAfter("acme", ActivityAfter(top[0].UpdatedAt, top[0].ID), 10)
		if err != nil || len(rest) != 4 || rest[0].ID != "t3" {
			t.Fatalf("after the top = %+v, %v", rest, err)
		}
	})
}

// Newest keeps what its keeper keeps of each page, from the newest, until
// it has enough or has read as many as it may.
func TestNewestKeepsWhatItsKeeperKeepsFromTheNewest(t *testing.T) {
	statetest.Each(t, func(t *testing.T, open func(*testing.T) state.Store) {
		x, err := Open(open(t))
		if err != nil {
			t.Fatal(err)
		}
		for i := range 10 {
			agent := "lead"
			if i%3 == 0 {
				agent = "helper"
			}
			record(t, x, "acme", "r"+string(rune('0'+i)), agent, "api", time.Duration(i)*time.Minute, nil)
		}
		pages := 0
		helpers := func(page []Run) []Run {
			pages++
			return slices.DeleteFunc(page, func(r Run) bool { return r.Agent != "helper" })
		}
		ids := func(rs []Run) (out []string) {
			for _, r := range rs {
				out = append(out, r.ID)
			}
			return out
		}
		got, err := x.Newest("acme", 3, 2, 100, helpers)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(ids(got), []string{"r9", "r6", "r3"}) {
			t.Fatalf("the newest three helpers = %v", ids(got))
		}
		if pages != 4 {
			t.Fatalf("read %d pages of two to find them, want 4", pages)
		}
		// At most most runs are read, however few are kept.
		got, err = x.Newest("acme", 10, 2, 5, helpers)
		if err != nil || !slices.Equal(ids(got), []string{"r9", "r6"}) {
			t.Fatalf("within the newest five = %v, %v", ids(got), err)
		}
	})
}
