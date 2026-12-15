// Package statetest holds every state.Store to one contract, and gives the
// stores built on one a way to run their own tests on every backend.
//
// The Postgres backend runs when HUMAGEN_POSTGRES_TEST_URL names a database.
// Each test gets its own schema, dropped when it ends.
package statetest

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/urmzd/humagen/pkg/state"
)

// URLEnv names the database the Postgres backend is tested against.
const URLEnv = "HUMAGEN_POSTGRES_TEST_URL"

// Backend opens a fresh, empty store.
type Backend struct {
	Name string
	Open func(t *testing.T) state.Store
}

// Backends are Memory always, and Postgres when URLEnv is set.
func Backends() []Backend {
	return []Backend{
		{Name: "memory", Open: func(*testing.T) state.Store { return state.NewMemory() }},
		{Name: "postgres", Open: func(t *testing.T) state.Store {
			t.Helper()
			st, _ := OpenPostgres(t)
			return st
		}},
	}
}

// Each runs fn once per backend, as a subtest named for it.
func Each(t *testing.T, fn func(t *testing.T, open func(t *testing.T) state.Store)) {
	t.Helper()
	for _, b := range Backends() {
		t.Run(b.Name, func(t *testing.T) { fn(t, b.Open) })
	}
}

var schemas atomic.Uint64

// Pool returns a pool on a new schema of the test database, dropped at the
// end of the test, or skips the test when URLEnv is unset.
func Pool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv(URLEnv) // or its old name, HUMAGEN_POSTGRES_TEST_URL
	if url == "" {
		t.Skip("set " + URLEnv + " to run against Postgres")
	}
	ctx := context.Background()
	schema := fmt.Sprintf("humagentest_%d_%d", time.Now().UnixNano(), schemas.Add(1))
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	cfg.MaxConns = 8
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	ident := pgx.Identifier{schema}.Sanitize()
	if _, err := pool.Exec(ctx, "CREATE SCHEMA "+ident); err != nil {
		pool.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DROP SCHEMA "+ident+" CASCADE")
		pool.Close()
	})
	return pool
}

// Processes runs fn once per backend with two stores that stand for two
// processes on one database: on Memory, one store twice; on Postgres, two
// OpenPostgresShared stores, each on its own pool, on one new schema. Only a
// store that reads and writes per request may be built on them.
func Processes(t *testing.T, fn func(t *testing.T, a, b state.Store)) {
	t.Helper()
	t.Run("memory", func(t *testing.T) {
		st := state.NewMemory()
		fn(t, st, st)
	})
	t.Run("postgres", func(t *testing.T) {
		pools := Pools(t, 2)
		var sts [2]state.Store
		for i, pool := range pools {
			st, err := state.OpenPostgresShared(context.Background(), pool)
			if err != nil {
				t.Fatal(err)
			}
			sts[i] = st
		}
		fn(t, sts[0], sts[1])
	})
}

// Pools returns n pools on one new schema of the test database, as Pool does
// for one.
func Pools(t *testing.T, n int) []*pgxpool.Pool {
	t.Helper()
	first := Pool(t)
	schema := first.Config().ConnConfig.RuntimeParams["search_path"]
	out := []*pgxpool.Pool{first}
	for range n - 1 {
		cfg := first.Config()
		cfg.ConnConfig.RuntimeParams["search_path"] = schema
		pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
		if err != nil {
			t.Fatal(err)
		}
		// Closed before the first pool's cleanup drops the schema.
		t.Cleanup(pool.Close)
		out = append(out, pool)
	}
	return out
}

// OpenPostgres returns a Postgres store on a new schema, and its pool.
func OpenPostgres(t *testing.T) (*state.Postgres, *pgxpool.Pool) {
	t.Helper()
	pool := Pool(t)
	st, err := state.OpenPostgres(context.Background(), pool)
	if err != nil {
		t.Fatal(err)
	}
	// Registered after the pool's cleanup, so it runs first.
	t.Cleanup(func() { _ = st.Close() })
	return st, pool
}

// Faulty wraps a store so a test can make its writes fail.
type Faulty struct {
	state.Store
	mu  sync.Mutex
	err error
}

// NewFaulty wraps st.
func NewFaulty(st state.Store) *Faulty { return &Faulty{Store: st} }

// Fail makes every write fail with err until it is called with nil.
func (f *Faulty) Fail(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.err = err
}

// Write implements state.Store.
func (f *Faulty) Write(ctx context.Context, namespace string, ops ...state.Op) error {
	f.mu.Lock()
	err := f.err
	f.mu.Unlock()
	if err != nil {
		return err
	}
	return f.Store.Write(ctx, namespace, ops...)
}

// SearchText implements state.Texts: the wrapped store's texts are searched
// as they are, and keep the texts its writes give it.
func (f *Faulty) SearchText(ctx context.Context, namespace, tenant string, q state.TextQuery) ([]state.TextHit, error) {
	return state.SearchText(ctx, f.Store, namespace, tenant, q)
}

// ErrInjected is the error a test makes a Faulty store fail with.
var ErrInjected = errors.New("statetest: injected write failure")

// Run holds a store to the contract. open must return an empty store.
func Run(t *testing.T, open func(t *testing.T) state.Store) {
	ctx := context.Background()

	t.Run("get missing", func(t *testing.T) {
		st := open(t)
		if _, err := st.Get(ctx, "ns", "t", "k"); !errors.Is(err, state.ErrNotFound) {
			t.Fatalf("Get = %v, want ErrNotFound", err)
		}
	})

	t.Run("put get replace delete", func(t *testing.T) {
		st := open(t)
		if err := st.Write(ctx, "ns", state.Put("t", "k", []byte(`{"a":1}`))); err != nil {
			t.Fatal(err)
		}
		if v, err := st.Get(ctx, "ns", "t", "k"); err != nil || string(v) != `{"a":1}` {
			t.Fatalf("Get = %q, %v", v, err)
		}
		if err := st.Write(ctx, "ns", state.Put("t", "k", []byte(`{"a":2}`))); err != nil {
			t.Fatal(err)
		}
		if v, _ := st.Get(ctx, "ns", "t", "k"); string(v) != `{"a":2}` {
			t.Fatalf("after replace = %q", v)
		}
		if err := st.Write(ctx, "ns", state.Delete("t", "k")); err != nil {
			t.Fatal(err)
		}
		if _, err := st.Get(ctx, "ns", "t", "k"); !errors.Is(err, state.ErrNotFound) {
			t.Fatalf("after delete = %v", err)
		}
		if err := st.Write(ctx, "ns", state.Delete("t", "missing")); err != nil {
			t.Fatalf("deleting a missing key = %v", err)
		}
	})

	t.Run("namespaces and tenants are apart", func(t *testing.T) {
		st := open(t)
		must(t, st.Write(ctx, "a", state.Put("t1", "k", []byte("1"))))
		must(t, st.Write(ctx, "a", state.Put("t2", "k", []byte("2"))))
		must(t, st.Write(ctx, "b", state.Put("t1", "k", []byte("3"))))
		for _, c := range []struct{ ns, tenant, want string }{{"a", "t1", "1"}, {"a", "t2", "2"}, {"b", "t1", "3"}} {
			if v, err := st.Get(ctx, c.ns, c.tenant, "k"); err != nil || string(v) != c.want {
				t.Fatalf("%s/%s = %q, %v, want %q", c.ns, c.tenant, v, err, c.want)
			}
		}
		recs, err := st.Load(ctx, "a")
		if err != nil || len(recs) != 2 {
			t.Fatalf("Load(a) = %v, %v", recs, err)
		}
	})

	t.Run("load orders by tenant then key as bytes", func(t *testing.T) {
		st := open(t)
		keys := []string{state.Seq(10), state.Seq(2), "B", "a", "Z", "_"}
		for _, k := range keys {
			must(t, st.Write(ctx, "ns", state.Put("t2", k, []byte(k))))
			must(t, st.Write(ctx, "ns", state.Put("t1", k, []byte(k))))
		}
		recs, err := st.Load(ctx, "ns")
		if err != nil {
			t.Fatal(err)
		}
		want := []string{state.Seq(2), state.Seq(10), "B", "Z", "_", "a"}
		if len(recs) != 2*len(want) {
			t.Fatalf("Load = %d records", len(recs))
		}
		for i, r := range recs {
			tenant := "t1"
			if i >= len(want) {
				tenant = "t2"
			}
			if r.Tenant != tenant || r.Key != want[i%len(want)] || string(r.Value) != r.Key {
				t.Fatalf("record %d = %s/%s %q, want %s/%s", i, r.Tenant, r.Key, r.Value, tenant, want[i%len(want)])
			}
		}
	})

	t.Run("write is all or none", func(t *testing.T) {
		st := open(t)
		must(t, st.Write(ctx, "ns", state.Put("t", "keep", []byte("1"))))
		err := st.Write(ctx, "ns", state.Put("t", "new", []byte("2")), state.Delete("t", "keep"), state.Op{Tenant: "t"})
		if err == nil {
			t.Fatal("a write with an empty key was accepted")
		}
		if _, err := st.Get(ctx, "ns", "t", "new"); !errors.Is(err, state.ErrNotFound) {
			t.Fatalf("a refused write left %q behind: %v", "new", err)
		}
		if _, err := st.Get(ctx, "ns", "t", "keep"); err != nil {
			t.Fatalf("a refused write deleted %q: %v", "keep", err)
		}
		if err := st.Write(ctx, "ns", state.Put("t", "a\x00b", []byte("1"))); !errors.Is(err, state.ErrInvalid) {
			t.Fatalf("a key with a NUL = %v, want ErrInvalid", err)
		}
		// Ops apply in order: a put then a delete of one key leaves nothing.
		must(t, st.Write(ctx, "ns", state.Put("t", "x", []byte("1")), state.Delete("t", "x")))
		if _, err := st.Get(ctx, "ns", "t", "x"); !errors.Is(err, state.ErrNotFound) {
			t.Fatalf("put then delete = %v", err)
		}
	})

	t.Run("values are kept byte for byte", func(t *testing.T) {
		st := open(t)
		raw := []byte("{\"text\":\"nul \\u0000 and é\", \"n\":  1}\x00\xff")
		must(t, st.Write(ctx, "ns", state.Put("", "k", raw)))
		v, err := st.Get(ctx, "ns", "", "k")
		if err != nil || !bytes.Equal(v, raw) {
			t.Fatalf("Get = %q, %v", v, err)
		}
		must(t, st.Write(ctx, "ns", state.Put("", "empty", nil)))
		if v, err := st.Get(ctx, "ns", "", "empty"); err != nil || len(v) != 0 {
			t.Fatalf("empty value = %q, %v", v, err)
		}
		// The caller's slice is not retained.
		raw[0] = 'X'
		if v, _ := st.Get(ctx, "ns", "", "k"); v[0] != '{' {
			t.Fatal("the store kept the caller's slice")
		}
	})

	t.Run("versions", func(t *testing.T) {
		st := open(t)
		must(t, st.Write(ctx, "ns", state.Put("t", "k", []byte("1"))))
		r, err := st.Lookup(ctx, "ns", "t", "k")
		if err != nil || r.Version != 1 || string(r.Value) != "1" || r.Tenant != "t" || r.Key != "k" {
			t.Fatalf("Lookup = %+v, %v", r, err)
		}
		must(t, st.Write(ctx, "ns", state.Put("t", "k", []byte("2"))))
		if r, _ := st.Lookup(ctx, "ns", "t", "k"); r.Version != 2 {
			t.Fatalf("after a second put, version = %d", r.Version)
		}
		recs, err := st.Load(ctx, "ns")
		if err != nil || len(recs) != 1 || recs[0].Version != 2 {
			t.Fatalf("Load = %+v, %v", recs, err)
		}
		if _, err := st.Lookup(ctx, "ns", "t", "missing"); !errors.Is(err, state.ErrNotFound) {
			t.Fatalf("Lookup(missing) = %v", err)
		}
		// A deleted key starts again at 1.
		must(t, st.Write(ctx, "ns", state.Delete("t", "k"), state.Put("t", "k", []byte("3"))))
		if r, _ := st.Lookup(ctx, "ns", "t", "k"); r.Version != 1 {
			t.Fatalf("after delete and put, version = %d", r.Version)
		}
	})

	t.Run("conditional writes", func(t *testing.T) {
		st := open(t)
		must(t, st.Write(ctx, "ns", state.Create("t", "k", []byte("a"))))
		if err := st.Write(ctx, "ns", state.Create("t", "k", []byte("b"))); !errors.Is(err, state.ErrConflict) {
			t.Fatalf("creating a key that has a record = %v, want ErrConflict", err)
		}
		must(t, st.Write(ctx, "ns", state.PutAt("t", "k", []byte("b"), 1)))
		if err := st.Write(ctx, "ns", state.PutAt("t", "k", []byte("c"), 1)); !errors.Is(err, state.ErrConflict) {
			t.Fatalf("a put at a stale version = %v, want ErrConflict", err)
		}
		if err := st.Write(ctx, "ns", state.PutAt("t", "gone", []byte("c"), 1)); !errors.Is(err, state.ErrConflict) {
			t.Fatalf("a put at a version of a missing key = %v, want ErrConflict", err)
		}
		if err := st.Write(ctx, "ns", state.DeleteAt("t", "k", 1)); !errors.Is(err, state.ErrConflict) {
			t.Fatalf("a delete at a stale version = %v, want ErrConflict", err)
		}
		if v, _ := st.Get(ctx, "ns", "t", "k"); string(v) != "b" {
			t.Fatalf("after refused writes = %q", v)
		}
		// A failed condition applies nothing, before it or after it.
		err := st.Write(ctx, "ns", state.Put("t", "before", []byte("1")), state.PutAt("t", "k", []byte("x"), 9), state.Put("t", "after", []byte("1")))
		if !errors.Is(err, state.ErrConflict) {
			t.Fatalf("a write with a stale op = %v, want ErrConflict", err)
		}
		for _, k := range []string{"before", "after"} {
			if _, err := st.Get(ctx, "ns", "t", k); !errors.Is(err, state.ErrNotFound) {
				t.Fatalf("a conflicting write left %q behind: %v", k, err)
			}
		}
		// Conditions see the ops before them in the same write.
		must(t, st.Write(ctx, "ns", state.Create("t", "n", []byte("1")), state.PutAt("t", "n", []byte("2"), 1), state.DeleteAt("t", "k", 2)))
		if r, _ := st.Lookup(ctx, "ns", "t", "n"); r.Version != 2 || string(r.Value) != "2" {
			t.Fatalf("create then put at 1 = %+v", r)
		}
		if _, err := st.Get(ctx, "ns", "t", "k"); !errors.Is(err, state.ErrNotFound) {
			t.Fatalf("delete at version = %v", err)
		}
		// A condition names a version or Missing, and a delete a version.
		for _, op := range []state.Op{{Tenant: "t", Key: "k", Value: []byte("1"), If: -2}, {Tenant: "t", Key: "k", If: state.Missing}} {
			if err := st.Write(ctx, "ns", op); !errors.Is(err, state.ErrInvalid) {
				t.Fatalf("op %+v = %v, want ErrInvalid", op, err)
			}
		}
		// A condition is per tenant.
		must(t, st.Write(ctx, "ns", state.Create("u", "n", []byte("1"))))
	})

	t.Run("compare and set racers", func(t *testing.T) {
		st := open(t)
		must(t, st.Write(ctx, "ns", state.Create("t", "count", []byte("0"))))
		const racers, each = 8, 10
		var wg sync.WaitGroup
		for range racers {
			wg.Go(func() {
				for range each {
					for {
						r, err := st.Lookup(ctx, "ns", "t", "count")
						if err != nil {
							t.Error(err)
							return
						}
						var n int
						_, _ = fmt.Sscan(string(r.Value), &n)
						err = st.Write(ctx, "ns", state.PutAt("t", "count", fmt.Appendf(nil, "%d", n+1), r.Version))
						if errors.Is(err, state.ErrConflict) {
							continue
						}
						if err != nil {
							t.Error(err)
						}
						break
					}
				}
			})
		}
		wg.Wait()
		r, err := st.Lookup(ctx, "ns", "t", "count")
		if err != nil || string(r.Value) != fmt.Sprint(racers*each) || r.Version != racers*each+1 {
			t.Fatalf("count = %q at version %d, %v; want %d at %d", r.Value, r.Version, err, racers*each, racers*each+1)
		}
	})

	t.Run("lookup many reads one tenant's keys that have a record", func(t *testing.T) {
		st := open(t)
		must(t, st.Write(ctx, "ns", state.Put("t", "a", []byte("1")), state.Put("t", "b", []byte("2")), state.Put("t", "b", []byte("3"))))
		must(t, st.Write(ctx, "ns", state.Put("u", "c", []byte("other tenant"))))
		must(t, st.Write(ctx, "other", state.Put("t", "d", []byte("other namespace"))))
		recs, err := state.LookupMany(ctx, st, "ns", "t", []string{"b", "a", "c", "d", "missing", "a"})
		must(t, err)
		got := map[string]string{}
		for _, r := range recs {
			got[r.Key] = fmt.Sprintf("%s@%d in %s", r.Value, r.Version, r.Tenant)
		}
		if len(recs) != 2 || got["a"] != "1@1 in t" || got["b"] != "3@2 in t" {
			t.Fatalf("lookup many = %v", got)
		}
		if recs, err := state.LookupMany(ctx, st, "ns", "t", nil); err != nil || len(recs) != 0 {
			t.Fatalf("no keys = %v, %v", recs, err)
		}
		if _, err := state.LookupMany(ctx, st, "ns", "t", make([]string, state.MaxList+1)); !errors.Is(err, state.ErrInvalid) {
			t.Fatalf("too many keys = %v, want ErrInvalid", err)
		}
		if _, err := state.LookupMany(ctx, st, "ns", "t", []string{""}); !errors.Is(err, state.ErrInvalid) {
			t.Fatalf("an empty key = %v, want ErrInvalid", err)
		}
	})

	t.Run("list pages a tenant by prefix", func(t *testing.T) {
		st := open(t)
		for i := range 25 {
			must(t, st.Write(ctx, "ns", state.Put("t", "m:a:"+state.Seq(int64(i)), []byte{byte(i)})))
		}
		must(t, st.Write(ctx, "ns", state.Put("t", "m:b:"+state.Seq(1), []byte("b"))))
		must(t, st.Write(ctx, "ns", state.Put("t", "m:", []byte("bare"))))
		must(t, st.Write(ctx, "ns", state.Put("t", "m;", []byte("next"))))
		must(t, st.Write(ctx, "ns", state.Put("u", "m:a:"+state.Seq(3), []byte("other tenant"))))
		must(t, st.Write(ctx, "other", state.Put("t", "m:a:"+state.Seq(3), []byte("other namespace"))))

		var got []string
		after := ""
		for pages := 0; ; pages++ {
			if pages > 10 {
				t.Fatal("the pages do not end")
			}
			recs, next, err := st.List(ctx, "ns", "t", state.Query{Prefix: "m:a:", After: after, Limit: 10})
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range recs {
				if r.Tenant != "t" || r.Version != 1 || len(r.Value) != 1 {
					t.Fatalf("record %+v", r)
				}
				got = append(got, r.Key)
			}
			if next == "" {
				break
			}
			if next != recs[len(recs)-1].Key {
				t.Fatalf("next = %q, last = %q", next, recs[len(recs)-1].Key)
			}
			after = next
		}
		if len(got) != 25 || got[0] != "m:a:"+state.Seq(0) || got[24] != "m:a:"+state.Seq(24) {
			t.Fatalf("pages = %v", got)
		}
		// A page that ends exactly at the last record says none follow, or
		// gives a cursor whose page is empty.
		recs, next, err := st.List(ctx, "ns", "t", state.Query{Prefix: "m:a:", After: got[19], Limit: 5})
		if err != nil || len(recs) != 5 {
			t.Fatalf("last page = %d, %v", len(recs), err)
		}
		if next != "" {
			if more, _, _ := st.List(ctx, "ns", "t", state.Query{Prefix: "m:a:", After: next, Limit: 5}); len(more) != 0 {
				t.Fatalf("past the last page = %d", len(more))
			}
		}

		// Newest first.
		recs, next, err = st.List(ctx, "ns", "t", state.Query{Prefix: "m:a:", Limit: 3, Desc: true})
		if err != nil || len(recs) != 3 || recs[0].Key != "m:a:"+state.Seq(24) || recs[2].Key != "m:a:"+state.Seq(22) || next != recs[2].Key {
			t.Fatalf("desc = %v, %q, %v", keys(recs), next, err)
		}
		recs, _, err = st.List(ctx, "ns", "t", state.Query{Prefix: "m:a:", After: next, Limit: 2, Desc: true})
		if err != nil || len(recs) != 2 || recs[0].Key != "m:a:"+state.Seq(21) {
			t.Fatalf("desc after = %v, %v", keys(recs), err)
		}

		// No prefix is the whole tenant, in byte order.
		recs, next, err = st.List(ctx, "ns", "t", state.Query{Limit: state.MaxList + 5})
		if err != nil || len(recs) != 28 || next != "" || recs[0].Key != "m:" || recs[27].Key != "m;" {
			t.Fatalf("whole tenant = %d records %q..., %q, %v", len(recs), keys(recs[:1]), next, err)
		}
		if recs, _, err := st.List(ctx, "ns", "t", state.Query{Prefix: "m:b:", Limit: 10}); err != nil || len(recs) != 1 || string(recs[0].Value) != "b" {
			t.Fatalf("prefix m:b: = %v, %v", keys(recs), err)
		}
		if recs, _, err := st.List(ctx, "ns", "t", state.Query{Prefix: "z", Limit: 10}); err != nil || len(recs) != 0 {
			t.Fatalf("an empty prefix range = %v, %v", keys(recs), err)
		}
		if recs, _, err := st.List(ctx, "ns", "nobody", state.Query{Limit: 10}); err != nil || len(recs) != 0 {
			t.Fatalf("another tenant = %v, %v", keys(recs), err)
		}
		for _, q := range []state.Query{{}, {Limit: -1}, {Prefix: "\xff", Limit: 1}} {
			if q.Prefix != "" {
				q.Prefix = string([]byte{0xff})
			}
			if _, _, err := st.List(ctx, "ns", "t", q); !errors.Is(err, state.ErrInvalid) {
				t.Fatalf("List(%+v) = %v, want ErrInvalid", q, err)
			}
		}
	})

	t.Run("list prefixes past the ASCII range", func(t *testing.T) {
		st := open(t)
		for _, k := range []string{"é", "éa", "é\U0010FFFF", "ê", "\U0010FFFF", "\U0010FFFFa", "\uD7FF", "\uD7FFz", "\uE000"} {
			must(t, st.Write(ctx, "ns", state.Put("t", k, []byte("v"))))
		}
		for _, c := range []struct {
			prefix string
			want   int
		}{{"é", 3}, {"\U0010FFFF", 2}, {"\uD7FF", 2}, {"ê", 1}} {
			recs, _, err := st.List(ctx, "ns", "t", state.Query{Prefix: c.prefix, Limit: 100})
			if err != nil || len(recs) != c.want {
				t.Fatalf("prefix %q = %v, %v, want %d", c.prefix, keys(recs), err, c.want)
			}
		}
	})

	t.Run("concurrent writers", func(t *testing.T) {
		st := open(t)
		var wg sync.WaitGroup
		for i := range 16 {
			wg.Go(func() {
				for j := range 10 {
					if err := st.Write(ctx, "ns", state.Put("t", fmt.Sprintf("%02d-%02d", i, j), []byte("v"))); err != nil {
						t.Error(err)
					}
				}
			})
		}
		wg.Wait()
		recs, err := st.Load(ctx, "ns")
		if err != nil || len(recs) != 160 {
			t.Fatalf("Load = %d, %v", len(recs), err)
		}
	})

	t.Run("texts", func(t *testing.T) { runTexts(t, open) })
}

// runTexts holds a store's texts to the contract (state.Texts).
func runTexts(t *testing.T, open func(t *testing.T) state.Store) {
	ctx := context.Background()
	base := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	at := func(n int) time.Time { return base.Add(time.Duration(n) * time.Minute) }
	search := func(t *testing.T, st state.Store, ns, tenant string, q state.TextQuery) []string {
		t.Helper()
		if q.Limit == 0 {
			q.Limit = 100
		}
		hits, err := state.SearchText(ctx, st, ns, tenant, q)
		if err != nil {
			t.Fatal(err)
		}
		return hitKeys(hits)
	}
	text := func(n int, words ...string) state.Text { return state.Text{At: at(n), Words: words} }

	t.Run("kept with the record, newest first", func(t *testing.T) {
		st := open(t)
		if !state.KeepsTexts(st) {
			t.Fatal("the store keeps no texts")
		}
		must(t, st.Write(ctx, "ns",
			state.Put("t", "a", []byte("1")).WithText(text(1, "launch", "plan")),
			state.Put("t", "b", []byte("2")).WithText(text(3, "launch", "notes")),
			state.Put("t", "c", []byte("3")).WithText(text(2, "plan", "launch", "launch")),
			state.Put("t", "d", []byte("4")),
		))
		if got := search(t, st, "ns", "t", state.TextQuery{Words: []string{"launch"}}); !slices.Equal(got, []string{"b", "c", "a"}) {
			t.Fatalf("launch = %v", got)
		}
		if got := search(t, st, "ns", "t", state.TextQuery{Words: []string{"plan", "launch"}}); !slices.Equal(got, []string{"c", "a"}) {
			t.Fatalf("plan launch = %v", got)
		}
		if got := search(t, st, "ns", "t", state.TextQuery{Words: []string{"plan", "notes"}}); len(got) != 0 {
			t.Fatalf("plan notes = %v", got)
		}
		if got := search(t, st, "ns", "t", state.TextQuery{Words: []string{"launch"}, Since: at(2)}); !slices.Equal(got, []string{"b", "c"}) {
			t.Fatalf("since = %v", got)
		}
	})

	t.Run("pages on from a hit, ties broken by key", func(t *testing.T) {
		st := open(t)
		var ops []state.Op
		for i := range 7 {
			ops = append(ops, state.Put("t", fmt.Sprintf("k%d", i), []byte("v")).WithText(text(i/2, "word")))
		}
		must(t, st.Write(ctx, "ns", ops...))
		var got []string
		var after *state.TextHit
		for range 10 {
			hits, err := state.SearchText(ctx, st, "ns", "t", state.TextQuery{Words: []string{"word"}, After: after, Limit: 3})
			if err != nil {
				t.Fatal(err)
			}
			got = append(got, hitKeys(hits)...)
			if len(hits) < 3 {
				break
			}
			after = &hits[len(hits)-1]
		}
		if want := []string{"k6", "k4", "k5", "k2", "k3", "k0", "k1"}; !slices.Equal(got, want) {
			t.Fatalf("pages = %v, want %v", got, want)
		}
	})

	t.Run("a put without a text keeps it, a delete removes it", func(t *testing.T) {
		st := open(t)
		must(t, st.Write(ctx, "ns", state.Put("t", "a", []byte("1")).WithText(text(1, "kept"))))
		must(t, st.Write(ctx, "ns", state.Put("t", "a", []byte("2"))))
		if got := search(t, st, "ns", "t", state.TextQuery{Words: []string{"kept"}}); !slices.Equal(got, []string{"a"}) {
			t.Fatalf("after a put = %v", got)
		}
		must(t, st.Write(ctx, "ns", state.Put("t", "a", []byte("3")).WithText(text(1, "changed"))))
		if got := search(t, st, "ns", "t", state.TextQuery{Words: []string{"kept"}}); len(got) != 0 {
			t.Fatalf("replaced = %v", got)
		}
		must(t, st.Write(ctx, "ns", state.Delete("t", "a")))
		if got := search(t, st, "ns", "t", state.TextQuery{Words: []string{"changed"}}); len(got) != 0 {
			t.Fatalf("after delete = %v", got)
		}
		// A record written again has no text until it is given one.
		must(t, st.Write(ctx, "ns", state.Put("t", "a", []byte("4"))))
		if got := search(t, st, "ns", "t", state.TextQuery{Words: []string{"changed"}}); len(got) != 0 {
			t.Fatalf("written again = %v", got)
		}
		must(t, st.Write(ctx, "ns", state.Put("t", "a", []byte("5")).WithText(text(1, "again"))))
		must(t, st.Write(ctx, "ns", state.Put("t", "a", []byte("6")).WithText(state.Text{At: at(1)})))
		if got := search(t, st, "ns", "t", state.TextQuery{Words: []string{"again"}}); len(got) != 0 {
			t.Fatalf("a text with no words = %v", got)
		}
	})

	t.Run("a text op sets the text of a record that is there", func(t *testing.T) {
		st := open(t)
		must(t, st.Write(ctx, "ns", state.Put("t", "a", []byte("1"))))
		must(t, st.Write(ctx, "ns", state.PutText("t", "a", text(1, "later")), state.PutText("t", "gone", text(1, "later"))))
		if got := search(t, st, "ns", "t", state.TextQuery{Words: []string{"later"}}); !slices.Equal(got, []string{"a"}) {
			t.Fatalf("text op = %v", got)
		}
		r, err := st.Lookup(ctx, "ns", "t", "a")
		if err != nil || string(r.Value) != "1" || r.Version != 1 {
			t.Fatalf("the record moved: %q at %d, %v", r.Value, r.Version, err)
		}
		// The same text again changes nothing a search sees.
		must(t, st.Write(ctx, "ns", state.PutText("t", "a", text(1, "later"))))
		if got := search(t, st, "ns", "t", state.TextQuery{Words: []string{"later"}}); !slices.Equal(got, []string{"a"}) {
			t.Fatalf("text op again = %v", got)
		}
	})

	t.Run("a write that fails keeps no text", func(t *testing.T) {
		st := open(t)
		must(t, st.Write(ctx, "ns", state.Put("t", "taken", []byte("1"))))
		err := st.Write(ctx, "ns",
			state.Put("t", "a", []byte("1")).WithText(text(1, "lost")),
			state.Create("t", "taken", []byte("2")),
		)
		if !errors.Is(err, state.ErrConflict) {
			t.Fatalf("err = %v", err)
		}
		if got := search(t, st, "ns", "t", state.TextQuery{Words: []string{"lost"}}); len(got) != 0 {
			t.Fatalf("after a failed write = %v", got)
		}
	})

	t.Run("namespaces and tenants are apart", func(t *testing.T) {
		st := open(t)
		must(t, st.Write(ctx, "ns", state.Put("t", "a", []byte("1")).WithText(text(1, "word"))))
		must(t, st.Write(ctx, "other", state.Put("t", "b", []byte("1")).WithText(text(1, "word"))))
		must(t, st.Write(ctx, "ns", state.Put("u", "c", []byte("1")).WithText(text(1, "word"))))
		if got := search(t, st, "ns", "t", state.TextQuery{Words: []string{"word"}}); !slices.Equal(got, []string{"a"}) {
			t.Fatalf("ns t = %v", got)
		}
	})

	t.Run("words are kept as given", func(t *testing.T) {
		st := open(t)
		words := []string{"café", "o'neil", `back\slash`, "a&b", "x:y", "日本語", "42"}
		must(t, st.Write(ctx, "ns", state.Put("t", "a", []byte("1")).WithText(text(1, words...))))
		for _, w := range words {
			if got := search(t, st, "ns", "t", state.TextQuery{Words: []string{w}}); !slices.Equal(got, []string{"a"}) {
				t.Fatalf("%q = %v", w, got)
			}
		}
		// No stemming and no folding: a word is found by itself.
		for _, w := range []string{"cafe", "Café", "o", "neil", "back", "a", "b", "x"} {
			if got := search(t, st, "ns", "t", state.TextQuery{Words: []string{w}}); len(got) != 0 {
				t.Fatalf("%q = %v", w, got)
			}
		}
	})

	t.Run("bounds", func(t *testing.T) {
		st := open(t)
		for _, q := range []state.TextQuery{
			{Limit: 1},
			{Words: []string{"a"}},
			{Words: []string{"a"}, Limit: state.MaxList + 1},
			{Words: []string{""}, Limit: 1},
			{Words: make([]string, state.MaxQueryWords+1), Limit: 1},
		} {
			if _, err := state.SearchText(ctx, st, "ns", "t", q); !errors.Is(err, state.ErrInvalid) {
				t.Fatalf("%+v: err = %v", q, err)
			}
		}
		for _, words := range [][]string{{""}, {strings.Repeat("x", state.MaxWordBytes+1)}, make([]string, state.MaxTextWords+1)} {
			for i := range words {
				if words[i] == "" && len(words) > 1 {
					words[i] = fmt.Sprintf("w%d", i)
				}
			}
			err := st.Write(ctx, "ns", state.Put("t", "a", []byte("1")).WithText(state.Text{At: at(1), Words: words}))
			if !errors.Is(err, state.ErrInvalid) {
				t.Fatalf("%d words: err = %v", len(words), err)
			}
		}
	})
}

func hitKeys(hits []state.TextHit) []string {
	out := make([]string, len(hits))
	for i, h := range hits {
		out[i] = h.Key
	}
	return out
}

func keys(recs []state.Record) []string {
	out := make([]string, len(recs))
	for i, r := range recs {
		out[i] = r.Key
	}
	return out
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
