package sessionstate_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/urmzd/humagen-sdk/orchestration/session"
	"github.com/urmzd/humagen/internal/wire/sessionstate"
	"github.com/urmzd/humagen/pkg/state"
	"github.com/urmzd/humagen/pkg/state/statetest"
)

// rowHash is the store's hash of a parent or an agent in its index keys,
// computed here apart from the store's own code.
func rowHash(v string) string { h := sha256.Sum256([]byte(v)); return hex.EncodeToString(h[:16]) }

// putLegacy writes the rows a release before 2026-12-04 wrote for a
// session of key k under id: its record and its parent and agent indexes.
// alias, when set, is the key ID an adoption wrote its alias to id under:
// the key's LegacyID before that date, its ID since.
func putLegacy(t *testing.T, st state.Store, k session.Key, id, alias string) session.Record {
	t.Helper()
	k = k.Normalize()
	r := session.Record{ID: id, Key: k, Channel: "session://" + k.Tenant + "/" + id, CreatedAt: time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)}
	raw, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	ops := []state.Op{
		state.Create(k.Tenant, "s:"+id, raw),
		state.Create(k.Tenant, "p:"+rowHash(k.Parent)+":"+id, raw),
		state.Create(k.Tenant, "a:"+rowHash(k.Agent)+":"+id, raw),
	}
	if alias != "" {
		target, _ := json.Marshal(id)
		ops = append(ops, state.Create(k.Tenant, "k:"+alias, target))
	}
	if err := st.Write(context.Background(), "agent-sessions", ops...); err != nil {
		t.Fatal(err)
	}
	return r
}

var legacyKey = session.Key{Tenant: "acme", Parent: "github://acme/repo/pull/5", Agent: "reviewer", Label: "home:acme"}

// A session opened before the session ID's domain changed is stored under
// its key's LegacyID. Opening the key finds it and continues it: nothing is
// written under the key's ID, runs bind to it, and children open under it.
func TestOpenContinuesASessionStoredUnderItsLegacyID(t *testing.T) {
	statetest.Each(t, func(t *testing.T, open func(*testing.T) state.Store) {
		ctx := t.Context()
		st := open(t)
		s := sessionstate.New(st)
		k := legacyKey.Normalize()
		old := putLegacy(t, st, k, k.LegacyID(), "")

		for range 2 {
			got, err := s.Open(ctx, "acme", session.Open{Parent: k.Parent, Agent: " Reviewer ", Label: k.Label})
			if err != nil {
				t.Fatal(err)
			}
			if got.ID != old.ID || got.Key != k || !got.CreatedAt.Equal(old.CreatedAt) || got.Channel != old.Channel {
				t.Fatalf("opened %+v, want the legacy session %+v", got, old)
			}
		}
		if _, err := s.Get(ctx, "acme", k.ID()); !errors.Is(err, session.ErrNotFound) {
			t.Fatalf("a session was written under the key's ID: %v", err)
		}
		if list, err := s.List(ctx, "acme", session.Filter{Parent: k.Parent}); err != nil || len(list) != 1 || list[0].ID != old.ID {
			t.Fatalf("sessions of the place = %+v, %v; want only the legacy one", list, err)
		}
		if err := s.BindRun(ctx, "acme", old.ID, "run-1"); err != nil {
			t.Fatal(err)
		}
		if runs, err := s.Runs(ctx, "acme", old.ID, 10); err != nil || len(runs) != 1 || runs[0] != "run-1" {
			t.Fatalf("runs = %v, %v", runs, err)
		}
		child, err := s.Open(ctx, "acme", session.Open{Parent: old.ID, Agent: "security"})
		if err != nil {
			t.Fatal(err)
		}
		if child.Depth != 1 || child.ID != child.Key.ID() || child.Key.Parent != old.ID {
			t.Fatalf("child = %+v, want depth 1 under the legacy session, at its new ID", child)
		}
	})
}

// A session stored under another key's LegacyID is not that key's.
func TestOpenChecksTheKeyOfALegacySession(t *testing.T) {
	statetest.Each(t, func(t *testing.T, open func(*testing.T) state.Store) {
		ctx := t.Context()
		st := open(t)
		s := sessionstate.New(st)
		k := legacyKey.Normalize()
		other := k
		other.Agent = "security"
		putLegacy(t, st, other, k.LegacyID(), "")
		got, err := s.Open(ctx, "acme", session.Open{Parent: k.Parent, Agent: k.Agent, Label: k.Label})
		if err != nil || got.ID != k.ID() || got.Key != k {
			t.Fatalf("opened %+v, %v; want a new session at %s", got, err, k.ID())
		}
	})
}

// A key that has a session under its ID and another under its LegacyID
// keeps the one under its ID.
func TestOpenKeepsTheSessionUnderTheKeysID(t *testing.T) {
	statetest.Each(t, func(t *testing.T, open func(*testing.T) state.Store) {
		ctx := t.Context()
		st := open(t)
		s := sessionstate.New(st)
		k := legacyKey.Normalize()
		putLegacy(t, st, k, k.ID(), "")
		putLegacy(t, st, k, k.LegacyID(), "")
		got, err := s.Open(ctx, "acme", session.Open{Parent: k.Parent, Agent: k.Agent, Label: k.Label})
		if err != nil || got.ID != k.ID() {
			t.Fatalf("opened %+v, %v; want the session at %s", got, err, k.ID())
		}
	})
}

// A key with no session, under either ID, opens one under its ID.
func TestOpenCreatesANewKeyUnderItsID(t *testing.T) {
	statetest.Each(t, func(t *testing.T, open func(*testing.T) state.Store) {
		ctx := t.Context()
		s := sessionstate.New(open(t))
		k := legacyKey.Normalize()
		got, err := s.Open(ctx, "acme", session.Open{Parent: k.Parent, Agent: k.Agent, Label: k.Label})
		if err != nil || got.ID != k.ID() || got.Key != k {
			t.Fatalf("opened %+v, %v; want %s", got, err, k.ID())
		}
		if _, err := s.Get(ctx, "acme", k.LegacyID()); !errors.Is(err, session.ErrNotFound) {
			t.Fatalf("a session was written under the key's LegacyID: %v", err)
		}
		if list, err := s.List(ctx, "acme", session.Filter{Parent: k.Parent}); err != nil || len(list) != 1 {
			t.Fatalf("sessions of the place = %+v, %v; want one", list, err)
		}
	})
}

// Opens of one key at once, from two processes, make one session: under
// the key's ID when it has none, and the legacy one when it has one.
func TestConcurrentOpensOfAKeyMakeOneSession(t *testing.T) {
	statetest.Processes(t, func(t *testing.T, a, b state.Store) {
		ctx := t.Context()
		stores := []*sessionstate.Store{sessionstate.New(a), sessionstate.New(b)}
		fresh := legacyKey.Normalize()
		fresh.Parent = "github://acme/repo/pull/6"
		held := legacyKey.Normalize()
		putLegacy(t, a, held, held.LegacyID(), "")
		for _, tc := range []struct {
			key  session.Key
			want string
		}{{fresh, fresh.ID()}, {held, held.LegacyID()}} {
			const n = 16
			ids := make([]string, n)
			errs := make([]error, n)
			var wg sync.WaitGroup
			for i := range n {
				wg.Go(func() {
					r, err := stores[i%2].Open(ctx, "acme", session.Open{Parent: tc.key.Parent, Agent: tc.key.Agent, Label: tc.key.Label})
					ids[i], errs[i] = r.ID, err
				})
			}
			wg.Wait()
			for i := range n {
				if errs[i] != nil || ids[i] != tc.want {
					t.Fatalf("open %d of %s = %s, %v; want %s", i, tc.key.Parent, ids[i], errs[i], tc.want)
				}
			}
			list, err := stores[0].List(ctx, "acme", session.Filter{Parent: tc.key.Parent})
			if err != nil || len(list) != 1 || list[0].ID != tc.want {
				t.Fatalf("sessions of %s = %+v, %v; want one, %s", tc.key.Parent, list, err, tc.want)
			}
		}
	})
}

// A conversation adopted before 2026-12-04 is aliased from its key's
// LegacyID. Opening the key finds it, another adoption of the key is
// refused, and Unadopt removes that alias.
func TestOpenFindsAConversationAdoptedUnderALegacyKeyID(t *testing.T) {
	statetest.Each(t, func(t *testing.T, open func(*testing.T) state.Store) {
		ctx := t.Context()
		st := open(t)
		s := sessionstate.New(st)
		const id = "th-00112233445566dd"
		k := session.Key{Tenant: "acme", Parent: "slack://T1/C1?thread=1.2", Agent: "lead"}.Normalize()
		putLegacy(t, st, k, id, k.LegacyID())

		got, err := s.Open(ctx, "acme", session.Open{Parent: k.Parent, Agent: k.Agent})
		if err != nil || got.ID != id {
			t.Fatalf("opened %+v, %v; want the adopted conversation %s", got, err, id)
		}
		if _, err := s.Adopt(ctx, "acme", "th-00112233445566ee", session.Open{Parent: k.Parent, Agent: k.Agent}); !errors.Is(err, sessionstate.ErrAdopted) {
			t.Fatalf("a second adoption of the key = %v, want ErrAdopted", err)
		}
		if adopted, err := s.Adoption(ctx, "acme", k.LegacyID()); err != nil || adopted != id {
			t.Fatalf("adoption under the LegacyID = %q, %v", adopted, err)
		}
		// An adoption made since then that missed the legacy alias holds
		// the key under its ID. Unadopting it leaves the legacy alias.
		putLegacy(t, st, k, "th-00112233445566ff", k.ID())
		if err := s.Unadopt(ctx, "acme", "th-00112233445566ff"); err != nil {
			t.Fatal(err)
		}
		if adopted, err := s.Adoption(ctx, "acme", k.LegacyID()); err != nil || adopted != id {
			t.Fatalf("adoption under the LegacyID after another Unadopt = %q, %v", adopted, err)
		}
		if err := s.Unadopt(ctx, "acme", id); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Adoption(ctx, "acme", k.LegacyID()); !errors.Is(err, session.ErrNotFound) {
			t.Fatalf("Unadopt left the legacy alias: %v", err)
		}
		if again, err := s.Open(ctx, "acme", session.Open{Parent: k.Parent, Agent: k.Agent}); err != nil || again.ID != k.ID() {
			t.Fatalf("opened %+v, %v after Unadopt; want a new session at %s", again, err, k.ID())
		}
	})
}

// A key that holds a session under each ID is logged once per process, as a
// warning naming both sessions and the key, and Pairs lists it.
func TestAKeyWithTwoSessionsIsLoggedOnceAndListed(t *testing.T) {
	statetest.Each(t, func(t *testing.T, open func(*testing.T) state.Store) {
		ctx := t.Context()
		st := open(t)
		var buf syncBuffer
		s := sessionstate.New(st, sessionstate.WithLogger(slog.New(slog.NewTextHandler(&buf, nil))))
		k := legacyKey.Normalize()
		putLegacy(t, st, k, k.ID(), "")
		putLegacy(t, st, k, k.LegacyID(), "")
		lone := session.Key{Tenant: "acme", Parent: "github://acme/repo/pull/9", Agent: "reviewer"}.Normalize()
		putLegacy(t, st, lone, lone.LegacyID(), "")
		for range 3 {
			if got, err := s.Open(ctx, "acme", session.Open{Parent: k.Parent, Agent: k.Agent, Label: k.Label}); err != nil || got.ID != k.ID() {
				t.Fatalf("opened %s, %v; want %s", got.ID, err, k.ID())
			}
		}
		out := buf.String()
		if n := strings.Count(out, "level=WARN"); n != 1 {
			t.Fatalf("logged %d warnings, want 1:\n%s", n, out)
		}
		for _, want := range []string{"session=" + k.ID(), "legacy_session=" + k.LegacyID(), "parent=" + k.Parent, "agent=" + k.Agent, "label=" + k.Label} {
			if !strings.Contains(out, want) {
				t.Errorf("the warning does not name %s:\n%s", want, out)
			}
		}
		pairs, err := s.Pairs(ctx, "acme")
		if err != nil {
			t.Fatal(err)
		}
		if len(pairs) != 1 || pairs[0] != (sessionstate.Pair{Key: k, Session: k.ID(), Legacy: k.LegacyID()}) {
			t.Fatalf("pairs = %+v, want only %s with %s", pairs, k.ID(), k.LegacyID())
		}
	})
}

// A legacy alias whose conversation's record is gone, as an Unadopt
// between 2026-12-04 and this fix left it, is ignored: the key opens a new
// session, and the key can be adopted.
func TestADanglingLegacyAliasIsIgnored(t *testing.T) {
	statetest.Each(t, func(t *testing.T, open func(*testing.T) state.Store) {
		ctx := t.Context()
		st := open(t)
		s := sessionstate.New(st)
		k := session.Key{Tenant: "acme", Parent: "slack://T1/C1?thread=3.4", Agent: "lead"}.Normalize()
		target, _ := json.Marshal("th-00112233445566dd")
		if err := st.Write(ctx, "agent-sessions", state.Create("acme", "k:"+k.LegacyID(), target)); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Adopt(ctx, "acme", "th-00112233445566ee", session.Open{Parent: k.Parent, Agent: k.Agent}); err != nil {
			t.Fatalf("adopt past a dangling legacy alias: %v", err)
		}
		if err := s.Unadopt(ctx, "acme", "th-00112233445566ee"); err != nil {
			t.Fatal(err)
		}
		got, err := s.Open(ctx, "acme", session.Open{Parent: k.Parent, Agent: k.Agent})
		if err != nil || got.ID != k.ID() {
			t.Fatalf("opened %+v, %v; want a new session at %s", got, err, k.ID())
		}
		if again, err := s.Open(ctx, "acme", session.Open{Parent: k.Parent, Agent: k.Agent}); err != nil || again.ID != k.ID() {
			t.Fatalf("reopened %+v, %v; want %s", again, err, k.ID())
		}
	})
}

// Only a legacy alias whose conversation is gone is ignored. One that does
// not decode fails the open, and nothing is created.
func TestAMalformedLegacyAliasFailsTheOpen(t *testing.T) {
	statetest.Each(t, func(t *testing.T, open func(*testing.T) state.Store) {
		ctx := t.Context()
		st := open(t)
		s := sessionstate.New(st)
		k := session.Key{Tenant: "acme", Parent: "slack://T1/C1?thread=5.6", Agent: "lead"}.Normalize()
		if err := st.Write(ctx, "agent-sessions", state.Create("acme", "k:"+k.LegacyID(), []byte(`{"not":"an id"}`))); err != nil {
			t.Fatal(err)
		}
		if got, err := s.Open(ctx, "acme", session.Open{Parent: k.Parent, Agent: k.Agent}); err == nil {
			t.Fatalf("opened %+v past a malformed legacy alias, want an error", got)
		}
		if _, err := s.Get(ctx, "acme", k.ID()); !errors.Is(err, session.ErrNotFound) {
			t.Fatalf("a session was created past a malformed legacy alias: %v", err)
		}
	})
}

// syncBuffer is a bytes.Buffer safe for a logger's concurrent writes.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}
