package inbox

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/urmzd/humagen/pkg/state"
	"github.com/urmzd/humagen/pkg/state/statetest"
)

// mixedInbox raises n messages addressed every way a message can be, to
// people p-0 to p-<people-1>, and leaves marks and changes of state on
// them, from a fixed seed so every backend holds the same inbox.
func mixedInbox(t *testing.T, s *Store, people, n int) {
	t.Helper()
	rng := rand.New(rand.NewPCG(7, 11))
	person := func() string { return fmt.Sprintf("p-%d", rng.IntN(people)) }
	kinds := []Kind{KindMention, KindFailure, KindAlert, KindResult, KindApproval, KindMemory, KindArtifact}
	for i := range n {
		m := Message{Kind: kinds[rng.IntN(len(kinds))], Subject: fmt.Sprintf("m%d", i), From: From{Kind: "agent", Name: "lead"}, Severity: Info,
			Source: Source{Project: []string{"", "launch", "vault"}[rng.IntN(3)], Thread: fmt.Sprintf("t-%d", rng.IntN(9))}}
		switch rng.IntN(8) {
		case 0, 1, 2:
			m.To = person()
		case 3:
			m.Audience = []string{person(), person()}
		case 4:
			m.Audience = []string{"role:admin", person()}
		case 5:
			m.Audience = []string{ProjectAudience(m.Source.Project)}
			m.Excluded = []string{person()}
		case 6:
			m.Audience = []string{OwnersAudience("launch"), "role:viewer"}
		}
		at := t0.Add(time.Duration(i/3) * time.Second)
		var raised Message
		var err error
		if i%37 == 0 {
			m.Kind, m.Audience, m.To = KindAnnouncement, []string{ProjectAudience("launch")}, ""
			m.Parts = []Part{{Type: PartText, Text: "news", State: PartInfo}}
			raised, err = s.Post(acme, m, at, PostCaps{PerProject: 1000, PerTenant: 1000})
		} else {
			raised, _, err = s.Raise(acme, fmt.Sprintf("k-%d", i), m, at)
		}
		if err != nil {
			t.Fatal(err)
		}
		who := person()
		switch rng.IntN(9) {
		case 0:
			_, err = s.Read(acme, raised.ID, who, true, at)
		case 1:
			_, _, err = s.Hide(acme, raised.ID, who, at)
		case 2:
			_, _, err = s.Delete(acme, raised.ID, who, at)
		case 3:
			_, _, err = s.Snooze(acme, raised.ID, who, at.Add(time.Duration(1+rng.IntN(3))*time.Hour), at)
		case 4:
			_, _, err = s.Dismiss(acme, raised.ID, who, at)
		case 5:
			if len(raised.Parts) == 0 {
				_, _, err = s.Withdraw(acme, raised.ID, who, "done", at)
			}
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

// pages reads every page of a query, following cursors, as ids, and the
// cursors it followed.
func pages(t *testing.T, s *Store, q Query) []string {
	t.Helper()
	out := []string{}
	for range 1000 {
		page, next, err := s.Page(acme, q)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range page {
			out = append(out, fmt.Sprintf("%s/%s/%v/%v", m.ID, m.State, m.Unread, m.Hidden))
		}
		out = append(out, "|"+next)
		if next == "" {
			return out
		}
		q.Before = next
	}
	t.Fatal("paging did not end")
	return nil
}

// routeQueries are the reads of what is open a reader makes: their inbox
// and its views, a kind, what needs them, the news, a project's own inbox,
// and pages small and large.
func routeQueries(now time.Time) []Query {
	out := []Query{}
	readers := []Query{
		{Reader: "p-1"},
		{Reader: "p-2", Roles: []string{"admin"}},
		{Reader: "p-3", Roles: []string{"viewer", "admin"}, ReaderProjects: []string{"", "launch"}, ReaderOwns: []string{"launch"}},
		{Reader: "p-4", ReaderProjects: []string{"vault"}},
		{Roles: []string{"admin"}},
	}
	for _, r := range readers {
		for _, v := range []func(q Query) Query{
			func(q Query) Query { return q },
			func(q Query) Query { q.View = ViewInbox; return q },
			func(q Query) Query { q.View = ViewUnread; return q },
			func(q Query) Query { q.State = Snoozed; return q },
			func(q Query) Query { q.Kind = KindMention; return q },
			func(q Query) Query { q.Needs = true; q.Limit = 7; return q },
			func(q Query) Query { q.News = true; return q },
			func(q Query) Query { q.Projects, q.Shared = []string{"launch"}, true; return q },
			func(q Query) Query { q.Limit = 3; return q },
			func(q Query) Query { q.Limit = MaxPage; return q },
		} {
			q := v(r)
			q.Now = now
			out = append(out, q)
		}
	}
	return out
}

// A page of what is open read from the reader's routes holds what the scan
// of every open message held, page by page with the same cursors, for
// every way a message is addressed and every view of it. A message under
// two of the reader's routes is listed once.
func TestRoutedPagesAreTheScansPages(t *testing.T) {
	statetest.Each(t, func(t *testing.T, open func(*testing.T) state.Store) {
		st := open(t)
		routed, err := OpenStore(st)
		if err != nil {
			t.Fatal(err)
		}
		mixedInbox(t, routed, 6, 900)
		scanned, err := OpenStore(st)
		if err != nil {
			t.Fatal(err)
		}
		scanned.scanLive = true
		for i, q := range routeQueries(t0.Add(time.Hour + time.Minute)) {
			got, want := pages(t, routed, q), pages(t, scanned, q)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("query %d %+v:\nroutes %v\nscan   %v", i, q, got, want)
			}
			seen := map[string]bool{}
			for _, line := range got {
				id, _, _ := strings.Cut(line, "/")
				if !strings.HasPrefix(line, "|") && seen[id] {
					t.Fatalf("query %d listed %s twice", i, id)
				}
				seen[id] = true
			}
		}
	})
}

// One page of a person's inbox costs about a page of reads, whether the
// workspace holds 20 people or 400 and however many messages they hold:
// the page reads only the routes of what may be the reader's.
func TestARoutedPageReadsAboutAPageAsPeopleGrow(t *testing.T) {
	statetest.Each(t, func(t *testing.T, open func(*testing.T) state.Store) {
		reads := map[int][2]int64{}
		for _, people := range []int{20, 400} {
			counted := &statements{Store: open(t)}
			s, err := OpenStore(counted)
			if err != nil {
				t.Fatal(err)
			}
			for i := range people * 15 {
				m := Message{Kind: KindMention, Subject: fmt.Sprintf("m%d", i), Source: Source{Project: "launch"}, To: fmt.Sprintf("p-%d", i%people)}
				if i%50 == 0 {
					m.To, m.Audience = "", []string{"role:admin"}
				}
				if _, _, err := s.Raise(acme, fmt.Sprintf("k-%d", i), m, t0.Add(time.Duration(i)*time.Second)); err != nil {
					t.Fatal(err)
				}
			}
			lists, lookups := counted.lists.Load(), counted.lookups.Load()
			q := Query{Reader: "p-3", Roles: []string{"admin"}, Limit: 100}
			page, _, err := s.Page(acme, q)
			if err != nil {
				t.Fatal(err)
			}
			if len(page) == 0 {
				t.Fatal("the reader's page is empty")
			}
			reads[people] = [2]int64{counted.lists.Load() - lists, counted.lookups.Load() - lookups}
		}
		small, large := reads[20], reads[400]
		if large[0] > small[0] || large[1] > small[1] || large[0]+large[1] > 12 {
			t.Fatalf("a page read %v (lists, lookups) among 20 people and %v among 400; want no more among 400, and a few", small, large)
		}
		t.Logf("lists and lookups of one page: %v among 20 people, %v among 400", small, large)
	})
}

// Messages an older release raised have no routes, and its write of the
// head drops the mark that says every open message has them: Page then
// scans, so nothing it raised is missed. Reroute files them and sets the
// mark, and the routes read what the scan read.
func TestRerouteFilesWhatAnOlderReleaseRaised(t *testing.T) {
	statetest.Each(t, func(t *testing.T, open func(*testing.T) state.Store) {
		st := open(t)
		s, err := OpenStore(st)
		if err != nil {
			t.Fatal(err)
		}
		mixedInbox(t, s, 5, 300)
		// What an older release left: no routes, and a head without the
		// mark.
		c, cancel := ctx()
		defer cancel()
		recs, _, err := st.List(c, namespace, acme, state.Query{Prefix: "r:", Limit: state.MaxList})
		if err != nil || len(recs) == 0 {
			t.Fatalf("routes %d, %v", len(recs), err)
		}
		for chunk := range slices.Chunk(recs, 100) {
			ops := []state.Op{}
			for _, r := range chunk {
				ops = append(ops, state.Delete(acme, r.Key))
			}
			if err := st.Write(c, namespace, ops...); err != nil {
				t.Fatal(err)
			}
		}
		if more, _, _ := st.List(c, namespace, acme, state.Query{Prefix: "r:", Limit: 1}); len(more) != 0 {
			t.Fatal("routes remain")
		}
		h, _, err := s.head(acme)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(struct {
			Next int64 `json:"next"`
		}{h.Next})
		if err := st.Write(c, namespace, state.Put(acme, headKey, raw)); err != nil {
			t.Fatal(err)
		}
		scanned, err := OpenStore(st)
		if err != nil {
			t.Fatal(err)
		}
		scanned.scanLive = true
		q := Query{Reader: "p-2", Roles: []string{"admin"}, Limit: 20, Now: t0.Add(time.Hour)}
		want := pages(t, scanned, q)
		if got := pages(t, s, q); !reflect.DeepEqual(got, want) {
			t.Fatalf("without routes, Page did not scan:\ngot  %v\nwant %v", got, want)
		}
		ok, err := s.Reroute(acme)
		if err != nil || !ok {
			t.Fatalf("Reroute: %v %v", ok, err)
		}
		if h, _, _ := s.head(acme); !h.Routed {
			t.Fatal("Reroute did not mark the head")
		}
		counted := &statements{Store: st}
		cs, err := OpenStore(counted)
		if err != nil {
			t.Fatal(err)
		}
		lists := counted.lists.Load()
		if got := pages(t, cs, q); !reflect.DeepEqual(got, want) {
			t.Fatalf("after Reroute:\ngot  %v\nwant %v", got, want)
		}
		if counted.lists.Load() == lists {
			t.Fatal("no reads counted")
		}
		// A message raised after is filed by its write, and keeps the mark.
		if _, _, err := s.Raise(acme, "after", Message{Kind: KindMention, To: "p-2"}, t0.Add(2*time.Hour)); err != nil {
			t.Fatal(err)
		}
		if h, _, _ := s.head(acme); !h.Routed {
			t.Fatal("a raise dropped the mark")
		}
		page, _, err := s.Page(acme, Query{Reader: "p-2", Limit: 1, Now: t0.Add(3 * time.Hour)})
		if err != nil || len(page) != 1 || page[0].Subject != "" || page[0].Key != "after" {
			t.Fatalf("the newest page %+v, %v", page, err)
		}
	})
}

// Settling a message takes it off its routes in the same write, so the
// routes hold only what is open.
func TestSettlingAMessageTakesItOffItsRoutes(t *testing.T) {
	statetest.Each(t, func(t *testing.T, open func(*testing.T) state.Store) {
		st := open(t)
		s, err := OpenStore(st)
		if err != nil {
			t.Fatal(err)
		}
		m, _, err := s.Raise(acme, "a", Message{Kind: KindMention, Audience: []string{"ada", "role:admin", ProjectAudience("launch")}}, t0)
		if err != nil {
			t.Fatal(err)
		}
		count := func() int {
			c, cancel := ctx()
			defer cancel()
			recs, _, err := st.List(c, namespace, acme, state.Query{Prefix: "r:", Limit: state.MaxList})
			if err != nil {
				t.Fatal(err)
			}
			return len(recs)
		}
		if n := count(); n != 3 {
			t.Fatalf("routes %d, want 3: ada, admin and every reader", n)
		}
		if _, _, err := s.Dismiss(acme, m.ID, "ada", t0); err != nil {
			t.Fatal(err)
		}
		if n := count(); n != 0 {
			t.Fatalf("routes %d after it was dismissed, want 0", n)
		}
	})
}

// ByKeys finds what ByKey finds for each key, in three statements for all
// of them, and leaves out a key with no message.
func TestByKeysIsByKeyForEachInThreeStatements(t *testing.T) {
	statetest.Each(t, func(t *testing.T, open func(*testing.T) state.Store) {
		counted := &statements{Store: open(t)}
		s, err := OpenStore(counted)
		if err != nil {
			t.Fatal(err)
		}
		keys := []string{"none", ""}
		for i := range 120 {
			key := fmt.Sprintf("alert:al-%d", i)
			keys = append(keys, key)
			if i%3 == 0 {
				continue
			}
			if _, _, err := s.Raise(acme, key, Message{Kind: KindAlert, Subject: key}, t0); err != nil {
				t.Fatal(err)
			}
		}
		lists, lookups := counted.lists.Load(), counted.lookups.Load()
		got, err := s.ByKeys(acme, keys)
		if err != nil {
			t.Fatal(err)
		}
		if l, k := counted.lists.Load()-lists, counted.lookups.Load()-lookups; l != 0 || k > 3 {
			t.Fatalf("ByKeys made %d lists and %d reads; want three reads", l, k)
		}
		for _, key := range keys {
			one, ok := s.ByKey(acme, key)
			many, found := got[key]
			if ok != found || ok && !reflect.DeepEqual(one, many) {
				t.Fatalf("%q: ByKey %v %v, ByKeys %v %v", key, one.ID, ok, many.ID, found)
			}
		}
	})
}
