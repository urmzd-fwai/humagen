package people_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/urmzd/humagen/pkg/people"
	"github.com/urmzd/humagen/pkg/state"
	"github.com/urmzd/humagen/pkg/state/statetest"
)

// counted counts the directory's reads: pages of keys, the records on them,
// and reads of many keys at once.
type counted struct {
	state.Store
	lists, listed, many, manyKeys atomic.Int64
}

func (c *counted) List(ctx context.Context, namespace, tenant string, q state.Query) ([]state.Record, string, error) {
	recs, next, err := c.Store.List(ctx, namespace, tenant, q)
	c.lists.Add(1)
	c.listed.Add(int64(len(recs)))
	return recs, next, err
}

func (c *counted) LookupMany(ctx context.Context, namespace, tenant string, keys []string) ([]state.Record, error) {
	c.many.Add(1)
	c.manyKeys.Add(int64(len(keys)))
	return state.LookupMany(ctx, c.Store, namespace, tenant, keys)
}

func (c *counted) reset() {
	c.lists.Store(0)
	c.listed.Store(0)
	c.many.Store(0)
	c.manyKeys.Store(0)
}

func handlesOf(page []people.Person) []string {
	out := []string{}
	for _, p := range page {
		out = append(out, p.Handle)
	}
	return out
}

func find(t *testing.T, s *people.Store, tenant, q string) []string {
	t.Helper()
	page, _, err := s.List(tenant, people.Query{Q: q})
	if err != nil {
		t.Fatalf("search %q: %v", q, err)
	}
	return handlesOf(page)
}

// A search finds a person by any place a word starts in their name or their
// handle, ignoring case and accents, by the text it found them at and then
// by handle; never by text inside a word, and never by subject.
func TestSearchFindsWhereWordsStart(t *testing.T) {
	statetest.Each(t, func(t *testing.T, open func(*testing.T) state.Store) {
		s, err := people.Open(open(t))
		if err != nil {
			t.Fatal(err)
		}
		for i, name := range []string{"Dana Scully", "Fox Mulder", "Zoë Núñez", "Dana Katherine Scully", "Seán O'Brien-Scully", ""} {
			mustSee(t, s, "acme", signIn(fmt.Sprintf("okta|%d", i), name))
		}
		for q, want := range map[string][]string{
			"scu":            {"dana-katherine-scully", "dana-scully", "sean-o-brien-scully"},
			"SCULLY":         {"dana-katherine-scully", "dana-scully", "sean-o-brien-scully"},
			"dana s":         {"dana-scully"},
			"dana  scully ":  {"dana-scully"},
			"katherine sc":   {"dana-katherine-scully"},
			"dana-k":         {"dana-katherine-scully"},
			"zoe":            {"zoe-nunez"},
			"ZOË N":          {"zoe-nunez"},
			"@zoe":           {"zoe-nunez"},
			"o'b":            {"sean-o-brien-scully"},
			"brien":          {"sean-o-brien-scully"},
			"5":              {"5"},
			"ully":           {},
			"ox":             {},
			"okta":           {},
			"-":              {},
			"nobody at all":  {},
			"fox mulder too": {},
		} {
			if got := find(t, s, "acme", q); !slices.Equal(got, want) {
				t.Errorf("search %q = %v, want %v", q, got, want)
			}
		}
		if got := find(t, s, "globex", "dana"); len(got) != 0 {
			t.Fatalf("another workspace's search found %v", got)
		}
	})
}

// A search pages through everyone it finds once each, though most are found
// by several keys, and refuses a cursor it did not give.
func TestSearchPagesFindEachPersonOnce(t *testing.T) {
	statetest.Each(t, func(t *testing.T, open func(*testing.T) state.Store) {
		s, err := people.Open(open(t))
		if err != nil {
			t.Fatal(err)
		}
		var want []string
		for i := range 23 {
			p := mustSee(t, s, "acme", signIn(fmt.Sprintf("okta|d%d", i), fmt.Sprintf("Dana Dale %d", i)))
			want = append(want, p.Handle)
		}
		mustSee(t, s, "acme", signIn("okta|f", "Fox Mulder"))
		var got []string
		cursor := ""
		for range 20 {
			page, next, err := s.List("acme", people.Query{Q: "da", Limit: 4, Before: cursor})
			if err != nil {
				t.Fatal(err)
			}
			if len(page) > 4 {
				t.Fatalf("a page of %d", len(page))
			}
			got = append(got, handlesOf(page)...)
			if next == "" {
				break
			}
			cursor = next
		}
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Fatalf("paged %v,\nwant %v", got, want)
		}
		_, next, _ := s.List("acme", people.Query{Q: "da", Limit: 2})
		for _, q := range []people.Query{
			{Q: "da", Before: "dana-dale-1"},
			{Q: "da", Before: "~not base64!"},
			{Q: "fox", Before: next},
		} {
			if _, _, err := s.List("acme", q); !errors.Is(err, people.ErrInvalid) {
				t.Errorf("List(%+v) = %v, want ErrInvalid", q, err)
			}
		}
		if _, _, err := s.List("acme", people.Query{Before: next}); !errors.Is(err, people.ErrInvalid) {
			t.Errorf("a search's cursor without the search = %v, want ErrInvalid", err)
		}
	})
}

// A typeahead reads about one page of keys and the people they name, however
// many people the workspace has. Before search keys, it read every handle.
func TestASearchReadsAboutAPage(t *testing.T) {
	statetest.Each(t, func(t *testing.T, open func(*testing.T) state.Store) {
		st := &counted{Store: open(t)}
		s, err := people.Open(st)
		if err != nil {
			t.Fatal(err)
		}
		for i := range 600 {
			name := fmt.Sprintf("Walter Skinner %d", i)
			if i%60 == 0 {
				name = fmt.Sprintf("Dana Scully %d", i)
			}
			if _, err := s.Seen("acme", signIn(fmt.Sprintf("okta|%d", i), name), t0); err != nil {
				t.Fatal(err)
			}
		}
		for _, c := range []struct {
			q     string
			limit int
			found int
		}{{"dan", 6, 6}, {"dana scully 1", 9, 2}, {"walter", 50, 50}, {"nobody", 6, 0}} {
			st.reset()
			page, _, err := s.List("acme", people.Query{Q: c.q, Limit: c.limit})
			if err != nil || len(page) != c.found {
				t.Fatalf("search %q found %d, %v; want %d", c.q, len(page), err, c.found)
			}
			keys := int64(max(2*(c.limit+1), 16))
			if st.lists.Load() != 1 || st.listed.Load() > keys || st.many.Load() > 1 || st.manyKeys.Load() > keys {
				t.Fatalf("search %q read %d pages of %d keys and %d people in %d reads; a page is %d keys",
					c.q, st.lists.Load(), st.listed.Load(), st.manyKeys.Load(), st.many.Load(), keys)
			}
		}
	})
}

func write(t *testing.T, st state.Store, tenant string, ops ...state.Op) {
	t.Helper()
	if err := st.Write(context.Background(), "people", ops...); err != nil {
		t.Fatal(err)
	}
}

func raw(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

// People kept before search keys are found once the directory is opened,
// though two processes open it at the same time.
func TestPeopleKeptBeforeSearchKeysAreFound(t *testing.T) {
	statetest.Processes(t, func(t *testing.T, a, b state.Store) {
		// As a release with handles and counts, and no search keys, kept them.
		for i, tenant := range []string{"acme", "acme", "globex"} {
			p := people.Person{Subject: fmt.Sprintf("okta|%d", i), Name: fmt.Sprintf("Dana Scully %d", i), Handle: fmt.Sprintf("dana-scully-%d", i), Roles: []string{}, Sources: []string{people.SignIn}, CreatedAt: t0}
			write(t, a, tenant, state.Put(tenant, p.Subject, raw(p)), state.Put(tenant, "\x1fh:"+p.Handle, raw(p)))
		}
		write(t, a, "acme", state.Put("acme", "\x1fcount", raw(2)))
		write(t, a, "globex", state.Put("globex", "\x1fcount", raw(1)))
		write(t, a, "", state.Put("", "indexed:v1", []byte("true")))
		var wg sync.WaitGroup
		stores := make([]*people.Store, 4)
		for i := range stores {
			wg.Go(func() {
				s, err := people.Open([]state.Store{a, b}[i%2])
				if err != nil {
					t.Error(err)
				}
				stores[i] = s
			})
		}
		wg.Wait()
		if t.Failed() {
			return
		}
		if got := find(t, stores[1], "acme", "scully"); !slices.Equal(got, []string{"dana-scully-0", "dana-scully-1"}) {
			t.Fatalf("acme found %v", got)
		}
		if got := find(t, stores[2], "globex", "dana s"); !slices.Equal(got, []string{"dana-scully-2"}) {
			t.Fatalf("globex found %v", got)
		}
	})
}

// A person's keys follow their name and handle: what they no longer go by
// finds nobody, a key left by an older process is never answered, and the
// next change to a person writes keys they were missing.
func TestSearchKeysFollowThePerson(t *testing.T) {
	statetest.Each(t, func(t *testing.T, open func(*testing.T) state.Store) {
		st := open(t)
		s, err := people.Open(st)
		if err != nil {
			t.Fatal(err)
		}
		// A handle made from the subject is made again from the first name.
		p := mustSee(t, s, "acme", signIn("okta|00u1dana", ""))
		if got := find(t, s, "acme", "00u"); !slices.Equal(got, []string{p.Handle}) {
			t.Fatalf("by subject's handle = %v", got)
		}
		p = mustSee(t, s, "acme", signIn("okta|00u1dana", "Dana"))
		if got := find(t, s, "acme", "00u"); len(got) != 0 {
			t.Fatalf("the handle she no longer has found %v", got)
		}
		// Her handle stays; her name's words move.
		mustSee(t, s, "acme", signIn("okta|00u1dana", "Dana Scully"))
		mustSee(t, s, "acme", signIn("okta|00u1dana", "Dana Mulder"))
		if got := find(t, s, "acme", "scu"); len(got) != 0 {
			t.Fatalf("a name she no longer has found %v", got)
		}
		if got := find(t, s, "acme", "mul"); !slices.Equal(got, []string{"dana"}) {
			t.Fatalf("her new name found %v", got)
		}
		left, _, err := st.List(context.Background(), "people", "acme", state.Query{Prefix: "\x1fs:", Limit: state.MaxList})
		if err != nil {
			t.Fatal(err)
		}
		var keys []string
		for _, r := range left {
			keys = append(keys, strings.ReplaceAll(r.Key, "\x1f", "|"))
		}
		if want := []string{"|s:dana|dana", "|s:dana mulder|dana", "|s:mulder|dana"}; !slices.Equal(keys, want) {
			t.Fatalf("keys %q, want %q", keys, want)
		}
		// An older process renamed her without moving her keys, and left
		// one for text she never had.
		write(t, st, "acme", state.Put("acme", "\x1fs:krycek\x1fdana", nil))
		if got := find(t, s, "acme", "kry"); len(got) != 0 {
			t.Fatalf("a key for text she does not have found %v", got)
		}
		// Her keys gone, as an older process would leave them; her next
		// change writes them again.
		var del []state.Op
		for _, r := range left {
			del = append(del, state.Delete("acme", r.Key))
		}
		write(t, st, "acme", del...)
		if got := find(t, s, "acme", "mul"); len(got) != 0 {
			t.Fatalf("found %v with no keys", got)
		}
		mustSee(t, s, "acme", signIn("okta|00u1dana", "Dana Mulder", "viewer"))
		if got := find(t, s, "acme", "mul"); !slices.Equal(got, []string{"dana"}) {
			t.Fatalf("after her next change, found %v", got)
		}
	})
}
