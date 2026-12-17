package threads_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/urmzd/humagen/pkg/state"
	"github.com/urmzd/humagen/pkg/state/statetest"
	"github.com/urmzd/humagen/pkg/threads"
)

// noTexts is a store that keeps no texts, so a threads store on it keeps
// and reads the word index, as an earlier release did.
type noTexts struct{ state.Store }

// counted counts the statements a store is asked, and the records they
// return.
type counted struct {
	state.Store
	statements, rows atomic.Int64
}

func (c *counted) Lookup(ctx context.Context, namespace, tenant, key string) (state.Record, error) {
	c.statements.Add(1)
	r, err := c.Store.Lookup(ctx, namespace, tenant, key)
	if err == nil {
		c.rows.Add(1)
	}
	return r, err
}

func (c *counted) List(ctx context.Context, namespace, tenant string, q state.Query) ([]state.Record, string, error) {
	c.statements.Add(1)
	recs, next, err := c.Store.List(ctx, namespace, tenant, q)
	c.rows.Add(int64(len(recs)))
	return recs, next, err
}

func (c *counted) LookupMany(ctx context.Context, namespace, tenant string, keys []string) ([]state.Record, error) {
	c.statements.Add(1)
	recs, err := state.LookupMany(ctx, c.Store, namespace, tenant, keys)
	c.rows.Add(int64(len(recs)))
	return recs, err
}

func (c *counted) SearchText(ctx context.Context, namespace, tenant string, q state.TextQuery) ([]state.TextHit, error) {
	c.statements.Add(1)
	hits, err := state.SearchText(ctx, c.Store, namespace, tenant, q)
	c.rows.Add(int64(len(hits)))
	return hits, err
}

func (c *counted) reset() { c.statements.Store(0); c.rows.Store(0) }

// referenceSet writes conversations a search is checked against, and
// returns their ids by name.
func referenceSet(t *testing.T, s *threads.Store) map[string]string {
	t.Helper()
	ids := map[string]string{}
	at := func(n int) time.Time { return t0.Add(time.Duration(n) * time.Minute) }
	th, _ := start(t, s, "acme", shared("Launch", "general"), msg("ada", "Launch plan for the Zephyr rollout"))
	ids["launch"] = th.ID
	post(t, s, "acme", th.ID, msg("ben", "zephyr: the café opens at 9; see https://example.com/zephyr-notes"), at(1))
	post(t, s, "acme", th.ID, msg("ada", "Budget numbers 2026 and Q4 zephyr"), at(2))
	th, _ = start(t, s, "acme", shared("Ops", "general"), msg("cy", "Pager rotation for ops"))
	ids["ops"] = th.ID
	post(t, s, "acme", th.ID, msg("cy", "ZEPHYR outage report, the café was closed"), at(3))
	post(t, s, "acme", th.ID, msg("dan", "Supercalifragilisticexpialidocious"+strings.Repeat("x", 70)+" word"), at(4))
	th, _ = start(t, s, "acme", threads.Thread{Project: "Launch", Channel: "general", Visibility: threads.Private}, msg("eve", "Private zephyr thoughts"))
	ids["private"] = th.ID
	th, _ = start(t, s, "acme", shared("Ops", "general"), msg("fay", "Archive me: zephyr leftovers"))
	ids["purged"] = th.ID
	if _, err := s.SetArchive("acme", th.ID, &threads.Archive{At: at(5), By: "fay"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Purge("acme", th.ID, "fay", at(6)); err != nil {
		t.Fatal(err)
	}
	th, _ = start(t, s, "other", shared("Launch", "general"), msg("zed", "zephyr in another workspace"))
	ids["other"] = th.ID
	return ids
}

// referenceQueries are what the reference set is searched for: a word, words
// in any order and case, punctuation, a number, a word past the kept length,
// a window, a filter, and queries that find nothing.
type referenceQuery struct {
	q     string
	since time.Time
	limit int
	keep  string // a thread name keep refuses, "" for none
}

var referenceQueries = []referenceQuery{
	{q: "zephyr"},
	{q: "ZEPHYR café"},
	{q: "café zephyr"},
	{q: "zephyr notes"},
	{q: "2026 q4"},
	{q: "launch plan"},
	{q: "Supercalifragilisticexpialidocious" + strings.Repeat("x", 70)},
	{q: "Supercalifragilisticexpialidocious" + strings.Repeat("x", 30)},
	{q: "zephyr", since: t0.Add(2 * time.Minute)},
	{q: "zephyr", limit: 2},
	{q: "zephyr", keep: "ops"},
	{q: "leftovers"},
	{q: "nothing says this"},
	{q: "?!"},
	{q: "a b c d e f g h i j k l m n o p q"},
}

func searched(t *testing.T, s *threads.Store, ids map[string]string, rq referenceQuery) []string {
	t.Helper()
	since := rq.since
	if since.IsZero() {
		since = t0
	}
	limit := rq.limit
	if limit == 0 {
		limit = 50
	}
	var keep func(threads.Thread) bool
	if rq.keep != "" {
		keep = func(th threads.Thread) bool { return th.ID != ids[rq.keep] }
	}
	hits, err := s.Search("acme", rq.q, since, limit, keep)
	if err != nil {
		t.Fatalf("%q: %v", rq.q, err)
	}
	names := map[string]string{}
	for name, id := range ids {
		names[id] = name
	}
	out := make([]string, len(hits))
	for i, m := range hits {
		out[i] = names[m.Thread] + "/" + m.ID
	}
	return out
}

func TestTextSearchFindsWhatTheWordIndexFound(t *testing.T) {
	statetest.Each(t, func(t *testing.T, open func(t *testing.T) state.Store) {
		st := open(t)
		earlier, err := threads.Open(noTexts{st})
		if err != nil {
			t.Fatal(err)
		}
		ids := referenceSet(t, earlier)
		want := make([][]string, len(referenceQueries))
		for i, rq := range referenceQueries {
			want[i] = searched(t, earlier, ids, rq)
		}
		// Thread ids break ties between messages said at once, and they
		// are random: the reference is compared as a set here.
		if got := slices.Sorted(slices.Values(want[0])); !slices.Equal(got, []string{"launch/m-1", "launch/m-2", "launch/m-3", "ops/m-2", "private/m-1"}) {
			t.Fatalf("the word index found %v", want[0])
		}

		s, err := threads.Open(st)
		if err != nil {
			t.Fatal(err)
		}
		// Before the texts are built a search reads the word index too.
		for i, rq := range referenceQueries {
			if got := searched(t, s, ids, rq); !slices.Equal(got, want[i]) {
				t.Fatalf("before building, %q found %v, want %v", rq.q, got, want[i])
			}
		}
		if err := s.BuildTexts("acme"); err != nil {
			t.Fatal(err)
		}
		for i, rq := range referenceQueries {
			if got := searched(t, s, ids, rq); !slices.Equal(got, want[i]) {
				t.Fatalf("after building, %q found %v, want %v", rq.q, got, want[i])
			}
		}
		if recs, _, err := st.List(t.Context(), "threads", "acme", state.Query{Prefix: "w:", Limit: 10}); err != nil || len(recs) != 0 {
			t.Fatalf("the word index is still kept: %d, %v", len(recs), err)
		}
		// What is posted and corrected after is found by what it says now.
		post(t, s, "acme", ids["ops"], threads.Message{By: "cy", Name: "Cy", Text: "Fresh zephyr follow-up", Spoken: true}, t0.Add(10*time.Minute))
		if got := searched(t, s, ids, referenceQuery{q: "fresh"}); !slices.Equal(got, []string{"ops/m-4"}) {
			t.Fatalf("a new message: %v", got)
		}
		if _, err := s.Correct("acme", ids["ops"], "m-4", "cy", "Corrected zephyr follow-up", t0.Add(11*time.Minute)); err != nil {
			t.Fatal(err)
		}
		if got := searched(t, s, ids, referenceQuery{q: "fresh"}); len(got) != 0 {
			t.Fatalf("a corrected message is found by what it said: %v", got)
		}
		if got := searched(t, s, ids, referenceQuery{q: "corrected"}); !slices.Equal(got, []string{"ops/m-4"}) {
			t.Fatalf("a corrected message: %v", got)
		}
		// Another tenant's texts were not built with acme's.
		if got, err := s.Search("other", "zephyr", t0, 10, nil); err != nil || len(got) != 1 || got[0].Thread != ids["other"] {
			t.Fatalf("the other workspace: %+v, %v", got, err)
		}
	})
}

func TestWordSearchReadsPastALoweredThreadLimit(t *testing.T) {
	st := state.NewMemory()
	s, err := threads.Open(noTexts{st})
	if err != nil {
		t.Fatal(err)
	}
	limit := state.MaxList + 1
	s.Limit(func(string) threads.Limits {
		return threads.Limits{Threads: limit, ProjectThreads: limit}
	})
	oldest, _, err := s.Start("acme", shared("Launch", "general"), msg("ada", "legacy only"), t0)
	if err != nil {
		t.Fatal(err)
	}
	for range state.MaxList {
		if _, _, err := s.Start("acme", shared("Launch", "general"), msg("ada", "ordinary"), t0.Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	limit = 1
	hits, err := s.Search("acme", "legacy only", time.Time{}, 10, nil)
	if err != nil || len(hits) != 1 || hits[0].Thread != oldest.ID {
		t.Fatalf("search past a lowered limit = %+v, %v", hits, err)
	}
}

func TestATenantStartedWithTextsNeedsNoBuild(t *testing.T) {
	st := state.NewMemory()
	s, err := threads.Open(st)
	if err != nil {
		t.Fatal(err)
	}
	th, _ := start(t, s, "acme", shared("Launch", "general"), msg("ada", "zephyr from the start"))
	if _, err := st.Lookup(t.Context(), "threads", "acme", "w!built"); err != nil {
		t.Fatalf("the first thread did not mark the texts built: %v", err)
	}
	if recs, _, err := st.List(t.Context(), "threads", "acme", state.Query{Prefix: "w:", Limit: 10}); err != nil || len(recs) != 0 {
		t.Fatalf("a word index was written: %d, %v", len(recs), err)
	}
	if got, err := s.Search("acme", "zephyr", t0, 10, nil); err != nil || len(got) != 1 || got[0].Thread != th.ID {
		t.Fatalf("search = %+v, %v", got, err)
	}
}

func TestTwoProcessesBuildTextsOnce(t *testing.T) {
	statetest.Processes(t, func(t *testing.T, a, b state.Store) {
		earlier, err := threads.Open(noTexts{a})
		if err != nil {
			t.Fatal(err)
		}
		var want []string
		for i := range 120 {
			th, _ := start(t, earlier, "acme", shared("Launch", "general"), msg("ada", fmt.Sprintf("note %d", i)))
			if i%7 == 0 {
				post(t, earlier, "acme", th.ID, msg("ben", "rare zephyr"), t0.Add(time.Duration(i)*time.Second))
				want = append(want, th.ID)
			}
		}
		x, err := threads.Open(a)
		if err != nil {
			t.Fatal(err)
		}
		y, err := threads.Open(b)
		if err != nil {
			t.Fatal(err)
		}
		errs := make(chan error, 2)
		go func() { errs <- x.BuildTexts("acme") }()
		go func() { errs <- y.BuildTexts("acme") }()
		for range 2 {
			if err := <-errs; err != nil {
				t.Fatal(err)
			}
		}
		hits, err := y.Search("acme", "zephyr", t0, 100, nil)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, m := range hits {
			got = append(got, m.Thread)
		}
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Fatalf("found %d of %d", len(got), len(want))
		}
	})
}

// A search for a rare word reads what it finds: as many statements and
// records with ten times the conversations.
func TestTextSearchReadsStayFlatAsThreadsGrow(t *testing.T) {
	statetest.Each(t, func(t *testing.T, open func(t *testing.T) state.Store) {
		measure := func(n int) (statements, rows int64) {
			c := &counted{Store: open(t)}
			s, err := threads.Open(c)
			if err != nil {
				t.Fatal(err)
			}
			for i := range n {
				th, _ := start(t, s, "acme", shared("Launch", "general"), msg("ada", fmt.Sprintf("common words in conversation %d", i)))
				if i == n/2 {
					post(t, s, "acme", th.ID, msg("ben", "the rare zephyr word"), t0.Add(time.Minute))
				}
			}
			c.reset()
			hits, err := s.Search("acme", "zephyr", t0, 20, nil)
			if err != nil || len(hits) != 1 {
				t.Fatalf("%d conversations: %+v, %v", n, hits, err)
			}
			return c.statements.Load(), c.rows.Load()
		}
		smallS, smallR := measure(20)
		largeS, largeR := measure(200)
		if smallS != largeS || smallR != largeR {
			t.Fatalf("reads grew: %d statements and %d records for 20 conversations, %d and %d for 200", smallS, smallR, largeS, largeR)
		}
	})
}

// buildOnWords finishes a tenant's text build the first time the word
// index is read: the moment a build that ends between a search's two reads
// would leave the least behind.
type buildOnWords struct {
	state.Store
	started atomic.Bool
	build   func()
}

func (b *buildOnWords) List(ctx context.Context, namespace, tenant string, q state.Query) ([]state.Record, string, error) {
	if namespace == "threads" && strings.HasPrefix(q.Prefix, "w:") && b.build != nil && b.started.CompareAndSwap(false, true) {
		b.build()
	}
	return b.Store.List(ctx, namespace, tenant, q)
}

func (b *buildOnWords) SearchText(ctx context.Context, namespace, tenant string, q state.TextQuery) ([]state.TextHit, error) {
	return state.SearchText(ctx, b.Store, namespace, tenant, q)
}

// A search while the texts are built finds what the word index found, even
// when the build ends and removes the word index between the search's reads.
func TestASearchDuringTheBuildLosesNothing(t *testing.T) {
	statetest.Each(t, func(t *testing.T, open func(t *testing.T) state.Store) {
		st := open(t)
		earlier, err := threads.Open(noTexts{st})
		if err != nil {
			t.Fatal(err)
		}
		ids := referenceSet(t, earlier)
		want := searched(t, earlier, ids, referenceQuery{q: "zephyr"})
		hooked := &buildOnWords{Store: st}
		s, err := threads.Open(hooked)
		if err != nil {
			t.Fatal(err)
		}
		hooked.build = func() {
			if err := s.BuildTexts("acme"); err != nil {
				t.Error(err)
			}
		}
		if got := searched(t, s, ids, referenceQuery{q: "zephyr"}); !slices.Equal(got, want) {
			t.Fatalf("found %v while the build ended, want %v", got, want)
		}
		if recs, _, err := st.List(t.Context(), "threads", "acme", state.Query{Prefix: "w:", Limit: 1}); err != nil || len(recs) != 0 {
			t.Fatalf("the build did not end: %d, %v", len(recs), err)
		}
	})
}
