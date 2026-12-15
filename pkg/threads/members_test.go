package threads_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/urmzd/humagen/pkg/state"
	"github.com/urmzd/humagen/pkg/state/statetest"
	"github.com/urmzd/humagen/pkg/threads"
)

// membersOf is the sorted ids the membership index names under m.
func membersOf(t *testing.T, s *threads.Store, tenant string, m threads.Member) []string {
	t.Helper()
	ids, err := s.Members(tenant, m)
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(ids)
	return ids
}

func sorted(ids ...string) []string {
	slices.Sort(ids)
	return ids
}

// The membership index names a thread under the person who started it,
// each person taking part, and the session it was opened under, and moves
// with every write that changes them, on every backend.
func TestTheMembershipIndexFollowsWhoAThreadNames(t *testing.T) {
	statetest.Each(t, func(t *testing.T, open func(*testing.T) state.Store) {
		s, err := threads.Open(open(t))
		if err != nil {
			t.Fatal(err)
		}
		root := shared("Globex", "general")
		root.Session = &threads.SessionIdentity{Agent: "lead", Parent: "console:p"}
		root.Default, root.Agents = "lead", []string{"lead"}
		a, _ := start(t, s, "acme", root, msg("dana", "plan the renewal"))
		child := shared("Globex", "general")
		child.Session = &threads.SessionIdentity{Agent: "helper", Parent: a.ID}
		child.Default, child.Agents = "helper", []string{"helper"}
		b, _ := start(t, s, "acme", child, msg("dana", "check one part"))
		c, _ := start(t, s, "acme", shared("Globex", "general"), msg("eli", "another thread"))
		// Another workspace's thread is its own.
		start(t, s, "globex", shared("Globex", "general"), msg("dana", "elsewhere"))

		if got := membersOf(t, s, "acme", threads.PersonMember("dana")); !slices.Equal(got, sorted(a.ID, b.ID)) {
			t.Fatalf("dana's threads = %v", got)
		}
		if got := membersOf(t, s, "acme", threads.ParentMember(a.ID)); !slices.Equal(got, []string{b.ID}) {
			t.Fatalf("the session's children = %v", got)
		}
		if got := membersOf(t, s, "acme", threads.ParentMember("console:p")); !slices.Equal(got, []string{a.ID}) {
			t.Fatalf("the console's roots = %v", got)
		}
		// Posting takes a person in; joining adds them; removing takes them out.
		post(t, s, "acme", c.ID, msg("dana", "me too"), t0.Add(time.Minute))
		if _, err := s.Join("acme", a.ID, []threads.Participant{{Kind: threads.Person, Name: "fay", At: t0}}, t0.Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
		if got := membersOf(t, s, "acme", threads.PersonMember("dana")); !slices.Equal(got, sorted(a.ID, b.ID, c.ID)) {
			t.Fatalf("dana's threads after posting = %v", got)
		}
		if got := membersOf(t, s, "acme", threads.PersonMember("fay")); !slices.Equal(got, []string{a.ID}) {
			t.Fatalf("fay's threads after joining = %v", got)
		}
		cur, err := s.Get("acme", a.ID)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.Participants("acme", a.ID, cur.Version, nil, []string{"fay"}, func(threads.Participant) bool { return true }, "dana", t0.Add(2*time.Minute)); err != nil {
			t.Fatal(err)
		}
		if got := membersOf(t, s, "acme", threads.PersonMember("fay")); len(got) != 0 {
			t.Fatalf("fay's threads after leaving = %v", got)
		}
		if got := membersOf(t, s, "globex", threads.PersonMember("dana")); len(got) != 1 {
			t.Fatalf("dana's threads in another workspace = %v", got)
		}
	})
}

// Threads written before the index was kept are named by it once any
// process first reads it: it is built from every record, once.
func TestTheMembershipIndexIsBuiltForThreadsFromBefore(t *testing.T) {
	statetest.Each(t, func(t *testing.T, open func(*testing.T) state.Store) {
		st := open(t)
		s, err := threads.Open(st)
		if err != nil {
			t.Fatal(err)
		}
		a, _ := start(t, s, "acme", shared("Globex", "general"), msg("dana", "one"))
		b, _ := start(t, s, "acme", shared("Globex", "general"), msg("eli", "two"))
		post(t, s, "acme", b.ID, msg("dana", "joined"), t0.Add(time.Minute))
		// Take the index away, as a release before it left the records.
		ctx := context.Background()
		recs, _, err := st.List(ctx, "threads", "acme", state.Query{Prefix: "o", Limit: state.MaxList})
		if err != nil {
			t.Fatal(err)
		}
		var ops []state.Op
		for _, r := range recs {
			if strings.HasPrefix(r.Key, "o:") || r.Key == "o!built" {
				ops = append(ops, state.Delete("acme", r.Key))
			}
		}
		if len(ops) == 0 {
			t.Fatal("the index wrote no entries")
		}
		if err := st.Write(ctx, "threads", ops...); err != nil {
			t.Fatal(err)
		}
		// A new process must repair even if another pod marked the index built.
		if err := st.Write(ctx, "threads", state.Put("acme", "o!built", []byte(`{"at":"2026-01-01T00:00:00Z"}`))); err != nil {
			t.Fatal(err)
		}
		// A process of this release opens the store, and reads.
		again, err := threads.Open(st)
		if err != nil {
			t.Fatal(err)
		}
		if got := membersOf(t, again, "acme", threads.PersonMember("dana")); !slices.Equal(got, sorted(a.ID, b.ID)) {
			t.Fatalf("dana's threads from before = %v", got)
		}
		if got := membersOf(t, again, "acme", threads.PersonMember("eli")); !slices.Equal(got, []string{b.ID}) {
			t.Fatalf("eli's threads from before = %v", got)
		}
	})
}

// The activity index is read a page at a time, the most recently changed
// record first, and a page goes on from where the one before it ended.
func TestTheActivityIndexIsReadAPageAtATime(t *testing.T) {
	statetest.Each(t, func(t *testing.T, open func(*testing.T) state.Store) {
		s, err := threads.Open(open(t))
		if err != nil {
			t.Fatal(err)
		}
		var want []string
		for i := range 5 {
			th, _, err := s.Start("acme", shared("Globex", "general"), msg("dana", "hello"), t0.Add(time.Duration(i)*time.Minute))
			if err != nil {
				t.Fatal(err)
			}
			want = append([]string{th.ID}, want...)
		}
		var got []string
		for after := ""; ; {
			page, next, err := s.Activity("acme", after, 2)
			if err != nil {
				t.Fatal(err)
			}
			for _, a := range page {
				got = append(got, a.ID)
				if a.Project != "Globex" || a.At.IsZero() {
					t.Fatalf("an entry = %+v", a)
				}
			}
			if next == "" {
				break
			}
			after = next
		}
		if !slices.Equal(got, want) {
			t.Fatalf("by activity = %v, want %v", got, want)
		}
		// From just after a thread, the rest.
		page, _, err := s.Activity("acme", threads.ActivityAfter(t0.Add(3*time.Minute), want[1]), 10)
		if err != nil || len(page) != 3 || page[0].ID != want[2] {
			t.Fatalf("after the second = %+v, %v", page, err)
		}
	})
}
