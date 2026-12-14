package agents

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/urmzd/humagen-sdk/orchestration/definition"
	"github.com/urmzd/humagen-sdk/orchestration/definition/definitiontest"
	"github.com/urmzd/humagen/pkg/state"
	"github.com/urmzd/humagen/pkg/state/statetest"
)

// fiberHash is a policy's hash as a release before humagen-sdk #230 stored
// it, computed here apart from the store's own code.
func fiberHash(p definition.Policy) string {
	raw, err := json.Marshal(p.Normalize())
	if err != nil {
		panic(err)
	}
	sum := sha256.Sum256(append([]byte("fiber/policy/v1\x00"), raw...))
	return "sha256:" + hex.EncodeToString(sum[:])
}

type logBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logBuf) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func capture() (*slog.Logger, *logBuf) {
	buf := &logBuf{}
	return slog.New(slog.NewTextHandler(buf, nil)), buf
}

func quiet() *slog.Logger { return slog.New(slog.DiscardHandler) }

var policies = map[string]definition.Policy{
	"docs-bot@1.0.0": {TaggedOnly: true, WorkspaceAreas: []string{"b/", "a/"}},
	"docs-bot@2.0.0": {Answerers: []string{"grace", "ada"}, OpenChildren: 2},
	"reviewer@1.0.0": {},
}

// seed writes docs-bot 1.0.0 and 2.0.0 and reviewer 1.0.0 through s, and
// returns what Put stored, by name@version.
func seed(t *testing.T, s *Store) map[string]definition.Record {
	t.Helper()
	out := map[string]definition.Record{}
	for id, p := range policies {
		name, version, _ := strings.Cut(id, "@")
		rec := definitiontest.Record("acme", name, version, "Answer "+id+".")
		rec.Policy = p
		put, err := s.Put(context.Background(), rec)
		if err != nil {
			t.Fatal(err)
		}
		out[id] = put
	}
	return out
}

// restamp sets the stored policy hash of each version, and each head's
// latest version, that pick chooses, as an older release would have stored
// it.
func restamp(t *testing.T, st state.Store, pick func(key string, rec definition.Record) (string, bool)) {
	t.Helper()
	ctx := context.Background()
	recs, err := st.Load(ctx, VersionsNamespace)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range recs {
		if r.Tenant == "" {
			continue
		}
		var raw []byte
		if strings.HasPrefix(r.Key, headPrefix) {
			var h head
			if err := json.Unmarshal(r.Value, &h); err != nil {
				t.Fatal(err)
			}
			hash, ok := pick(r.Key, h.Latest)
			if !ok {
				continue
			}
			h.Latest.PolicyHash = hash
			raw, err = json.Marshal(h)
		} else {
			var rec definition.Record
			if err := json.Unmarshal(r.Value, &rec); err != nil {
				t.Fatal(err)
			}
			hash, ok := pick(r.Key, rec)
			if !ok {
				continue
			}
			rec.PolicyHash = hash
			raw, err = json.Marshal(rec)
		}
		if err != nil {
			t.Fatal(err)
		}
		if err := st.Write(ctx, VersionsNamespace, state.PutAt(r.Tenant, r.Key, raw, r.Version)); err != nil {
			t.Fatal(err)
		}
	}
}

func legacy(_ string, rec definition.Record) (string, bool) { return fiberHash(rec.Policy), true }

// reopen opens st as a process of this release opens a database an older
// release wrote: without the mark a finished pass leaves.
func reopen(t *testing.T, st state.Store, log *slog.Logger) *Store {
	t.Helper()
	if err := st.Write(context.Background(), VersionsNamespace, state.Delete("", rehashed)); err != nil {
		t.Fatal(err)
	}
	s, err := Open(st, WithLogger(log))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func lookup(t *testing.T, st state.Store, key string) state.Record {
	t.Helper()
	r, err := st.Lookup(context.Background(), VersionsNamespace, "acme", key)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// allCurrent fails unless every stored version and head holds its policy's
// current hash.
func allCurrent(t *testing.T, st state.Store) {
	t.Helper()
	recs, err := st.Load(context.Background(), VersionsNamespace)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range recs {
		if r.Tenant == "" {
			continue
		}
		if got, rec, _ := rehashValue(r.Key, r.Value); got != current && got != skipped {
			t.Errorf("%s holds %s, want %s", r.Key, rec.PolicyHash, rec.Policy.Hash())
		}
	}
}

// The store's copy of Policy.Hash matches the SDK's under the current
// domain, so the legacy hash it computes is the hash an older release
// stored.
func TestPolicyHashMatchesTheSDK(t *testing.T) {
	for id, p := range policies {
		if got, want := policyHash(definition.PolicyDomain, p), p.Hash(); got != want {
			t.Errorf("%s: policyHash = %s, Policy.Hash = %s", id, got, want)
		}
		if got, want := policyHash(legacyPolicyDomain, p), fiberHash(p); got != want {
			t.Errorf("%s: legacy policyHash = %s, want %s", id, got, want)
		}
	}
}

// Hashes production holds for the zero policy: github-reviewer's versions
// before and after humagen-sdk #230. They catch a change to the policy's
// encoding, which the checks above cannot, since they encode it the same way.
func TestPolicyHashGolden(t *testing.T) {
	const (
		legacyZero  = "sha256:f6d333cfbf9bee0b82a276d68cdd1d226b4ddc89ac332500e01cfe54bc721160"
		currentZero = "sha256:1b36033d43f750e7416400823a52254c2b51d0b5cda3ea39d086801093cd558d"
	)
	if got := policyHash(legacyPolicyDomain, definition.Policy{}); got != legacyZero {
		t.Errorf("legacy hash of the zero policy = %s, want %s", got, legacyZero)
	}
	if got := (definition.Policy{}).Hash(); got != currentZero {
		t.Errorf("current hash of the zero policy = %s, want %s", got, currentZero)
	}
}

// oldRecords are records as the SDK stored them before humagen-sdk #230
// (built at 356a86c^), byte for byte.
func oldRecords(t *testing.T) []json.RawMessage {
	t.Helper()
	raw, err := os.ReadFile("testdata/legacy_records.json")
	if err != nil {
		t.Fatal(err)
	}
	var recs []json.RawMessage
	if err := json.Unmarshal(raw, &recs); err != nil {
		t.Fatal(err)
	}
	return recs
}

// The legacy hash of every policy the old SDK stored, the zero policy, a
// small one and one that needs normalizing, is the hash it stored.
func TestPolicyHashMatchesTheOldSDK(t *testing.T) {
	for i, raw := range oldRecords(t) {
		var rec definition.Record
		if err := json.Unmarshal(raw, &rec); err != nil {
			t.Fatal(err)
		}
		if got := policyHash(legacyPolicyDomain, rec.Policy); got != rec.PolicyHash {
			t.Errorf("record %d: legacy hash = %s, the old SDK stored %s", i, got, rec.PolicyHash)
		}
	}
}

// Versions the old SDK wrote, and the heads convert builds from them, are
// rewritten when the store opens: their pins hold, and every member but the
// hash keeps the bytes the old SDK wrote.
func TestRehashRewritesOldSDKRecords(t *testing.T) {
	ctx := context.Background()
	statetest.Each(t, func(t *testing.T, open func(*testing.T) state.Store) {
		st := open(t)
		old := map[string]map[string]json.RawMessage{}
		for _, raw := range oldRecords(t)[:2] {
			var rec definition.Record
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(raw, &rec); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(raw, &fields); err != nil {
				t.Fatal(err)
			}
			key := versionKey(rec.Name, rec.Version)
			old[key] = fields
			if err := st.Write(ctx, VersionsNamespace, state.Create(rec.Tenant, key, raw)); err != nil {
				t.Fatal(err)
			}
		}

		log, buf := capture()
		s, err := Open(st, WithLogger(log))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(buf.String(), "versions_rewritten=2 heads_rewritten=2 versions_already_current=0 heads_already_current=0 versions_unexplained=0 heads_unexplained=0") {
			t.Fatalf("log = %q, want 2 versions and 2 heads rewritten", buf.String())
		}
		resolver := definition.NewResolver(s, definition.Checks{})
		for key, fields := range old {
			name, version, _ := strings.Cut(key, "@")
			pin, err := resolver.ResolveAt(ctx, "default", name, version)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := resolver.Verify(ctx, "default", pin); err != nil {
				t.Errorf("verify %s: %v", key, err)
			}
			now, err := st.Lookup(ctx, VersionsNamespace, "default", key)
			if err != nil {
				t.Fatal(err)
			}
			var got map[string]json.RawMessage
			if err := json.Unmarshal(now.Value, &got); err != nil {
				t.Fatal(err)
			}
			if len(got) != len(fields) {
				t.Errorf("%s has %d members, the old SDK wrote %d", key, len(got), len(fields))
			}
			for member, was := range fields {
				if member == "policy_hash" {
					continue
				}
				if !bytes.Equal(got[member], was) {
					t.Errorf("%s %s = %s, the old SDK wrote %s", key, member, got[member], was)
				}
			}
			var hash string
			if err := json.Unmarshal(got["policy_hash"], &hash); err != nil || hash != pin.PolicyHash {
				t.Errorf("%s policy_hash = %s, want %s", key, got["policy_hash"], pin.PolicyHash)
			}
		}
		allCurrent(t, st)
	})
}

// A version stored with the legacy hash verifies against its pin before the
// pass and after it: the resolver hashes the policy again and does not
// trust the stored hash (humagen-sdk #273), which only marks the version
// stale. The pass rewrites the stored hash under the current domain, so the
// mark clears and the runtime stops warning. Nothing but the hash changes.
func TestRehashMakesOldPinsHold(t *testing.T) {
	ctx := context.Background()
	statetest.Each(t, func(t *testing.T, open func(*testing.T) state.Store) {
		st := open(t)
		s, err := Open(st, WithLogger(quiet()))
		if err != nil {
			t.Fatal(err)
		}
		put := seed(t, s)
		restamp(t, st, legacy)

		resolver := definition.NewResolver(s, definition.Checks{})
		pin, err := resolver.ResolveAt(ctx, "acme", "docs-bot", "2.0.0")
		if err != nil {
			t.Fatal(err)
		}
		stale := fiberHash(policies["docs-bot@2.0.0"])
		if loaded, err := resolver.Verify(ctx, "acme", pin); err != nil || !loaded.PolicyHashStale || loaded.StoredPolicyHash != stale {
			t.Fatalf("verify before the pass = stale %t, stored %s, %v; want it to hold, marked stale with %s", loaded.PolicyHashStale, loaded.StoredPolicyHash, err, stale)
		}
		// An import of the same version is the same definition: its policy
		// is compared by hash, not by the stored hash. It writes nothing.
		again := definitiontest.Record("acme", "docs-bot", "2.0.0", "Answer docs-bot@2.0.0.")
		again.Policy, again.CreatedAt = policies["docs-bot@2.0.0"], put["docs-bot@2.0.0"].CreatedAt
		if got, err := s.Import(ctx, []definition.Record{again}); err != nil || len(got) != 1 || got[0].PolicyHash != stale {
			t.Fatalf("import of a stored version before the pass = %+v, %v; want the stored version as it is", got, err)
		}

		log, buf := capture()
		s = reopen(t, st, log)
		if !strings.Contains(buf.String(), "versions_rewritten=3 heads_rewritten=2 versions_already_current=0 heads_already_current=0 versions_unexplained=0 heads_unexplained=0") {
			t.Fatalf("log = %q, want 3 versions and 2 heads rewritten", buf.String())
		}
		resolver = definition.NewResolver(s, definition.Checks{})
		if loaded, err := resolver.Verify(ctx, "acme", pin); err != nil || loaded.PolicyHashStale || loaded.StoredPolicyHash != pin.PolicyHash {
			t.Fatalf("verify after the pass = stale %t, stored %s, %v; want it to hold with %s", loaded.PolicyHashStale, loaded.StoredPolicyHash, err, pin.PolicyHash)
		}
		if got, err := s.Import(ctx, []definition.Record{again}); err != nil || len(got) != 1 || got[0].PolicyHash != pin.PolicyHash {
			t.Fatalf("import of a stored version after the pass = %+v, %v", got, err)
		}
		for id, want := range put {
			name, version, _ := strings.Cut(id, "@")
			got, err := s.Get(ctx, "acme", name, version)
			if err != nil {
				t.Fatal(err)
			}
			if got.PolicyHash != want.PolicyHash || got.Content != want.Content || got.Digest != want.Digest ||
				!got.CreatedAt.Equal(want.CreatedAt) || got.CreatedBy != want.CreatedBy {
				t.Errorf("%s after the pass = %+v, want %+v", id, got, want)
			}
		}
		allCurrent(t, st)
	})
}

// Heads are rehashed too: Latest and List return the latest version from
// the head.
func TestRehashMovesHeads(t *testing.T) {
	ctx := context.Background()
	statetest.Each(t, func(t *testing.T, open func(*testing.T) state.Store) {
		st := open(t)
		s, err := Open(st, WithLogger(quiet()))
		if err != nil {
			t.Fatal(err)
		}
		put := seed(t, s)
		restamp(t, st, func(key string, rec definition.Record) (string, bool) {
			return fiberHash(rec.Policy), strings.HasPrefix(key, headPrefix)
		})
		if got, _ := s.Latest(ctx, "acme", "docs-bot"); got.PolicyHash == put["docs-bot@2.0.0"].PolicyHash {
			t.Fatal("the head was not restamped")
		}

		log, buf := capture()
		s = reopen(t, st, log)
		if !strings.Contains(buf.String(), "versions_rewritten=0 heads_rewritten=2 versions_already_current=3 heads_already_current=0 versions_unexplained=0 heads_unexplained=0") {
			t.Fatalf("log = %q, want the two heads rewritten", buf.String())
		}
		for name, want := range map[string]definition.Record{"docs-bot": put["docs-bot@2.0.0"], "reviewer": put["reviewer@1.0.0"]} {
			got, err := s.Latest(ctx, "acme", name)
			if err != nil || got.PolicyHash != want.PolicyHash || got.Version != want.Version {
				t.Errorf("latest %s = %+v, %v; want hash %s", name, got, err, want.PolicyHash)
			}
		}
		list, _, err := s.List(ctx, "acme", definition.Page{})
		if err != nil || len(list) != 2 {
			t.Fatalf("list = %+v, %v", list, err)
		}
		for _, rec := range list {
			if rec.PolicyHash != rec.Policy.Hash() {
				t.Errorf("list holds %s@%s with %s", rec.Name, rec.Version, rec.PolicyHash)
			}
		}
		allCurrent(t, st)
	})
}

// A pass run again writes nothing, and a store opened after a pass
// finished does not make one.
func TestRehashIsIdempotent(t *testing.T) {
	statetest.Each(t, func(t *testing.T, open func(*testing.T) state.Store) {
		st := open(t)
		s, err := Open(st, WithLogger(quiet()))
		if err != nil {
			t.Fatal(err)
		}
		seed(t, s)
		restamp(t, st, legacy)

		if n, err := s.rehashAll(); err != nil || n != (rehashCounts{versions: tally{rewritten: 3}, heads: tally{rewritten: 2}}) {
			t.Fatalf("first pass = %+v, %v", n, err)
		}
		before, err := st.Load(context.Background(), VersionsNamespace)
		if err != nil {
			t.Fatal(err)
		}
		if n, err := s.rehashAll(); err != nil || n != (rehashCounts{versions: tally{current: 3}, heads: tally{current: 2}}) {
			t.Fatalf("second pass = %+v, %v", n, err)
		}
		after, err := st.Load(context.Background(), VersionsNamespace)
		if err != nil {
			t.Fatal(err)
		}
		if len(after) != len(before) {
			t.Fatalf("%d records after the second pass, %d before", len(after), len(before))
		}
		for i := range before {
			if after[i].Key != before[i].Key || after[i].Version != before[i].Version || !bytes.Equal(after[i].Value, before[i].Value) {
				t.Errorf("the second pass wrote %s", before[i].Key)
			}
		}

		reopen(t, st, quiet())
		log, buf := capture()
		if _, err := Open(st, WithLogger(log)); err != nil {
			t.Fatal(err)
		}
		if buf.String() != "" {
			t.Fatalf("a store opened after a finished pass logged %q", buf.String())
		}
	})
}

// A hash that is neither the current nor the legacy one is left as it is
// and reported by name and version. Its pin still holds, since the resolver
// checks the policy and not the stored hash, and the version stays marked
// stale.
func TestRehashLeavesUnexplainedHashes(t *testing.T) {
	ctx := context.Background()
	tampered := "sha256:" + strings.Repeat("0", 64)
	statetest.Each(t, func(t *testing.T, open func(*testing.T) state.Store) {
		st := open(t)
		s, err := Open(st, WithLogger(quiet()))
		if err != nil {
			t.Fatal(err)
		}
		seed(t, s)
		restamp(t, st, func(key string, rec definition.Record) (string, bool) {
			if key == "docs-bot@1.0.0" {
				return tampered, true
			}
			return fiberHash(rec.Policy), true
		})
		was := lookup(t, st, "docs-bot@1.0.0")

		log, buf := capture()
		s = reopen(t, st, log)
		out := buf.String()
		if !strings.Contains(out, "versions_rewritten=2 heads_rewritten=2 versions_already_current=0 heads_already_current=0 versions_unexplained=1 heads_unexplained=0") {
			t.Fatalf("log = %q, want one unexplained", out)
		}
		if !strings.Contains(out, "level=WARN") || !strings.Contains(out, "agent=docs-bot@1.0.0") {
			t.Fatalf("log = %q, want a warning naming docs-bot@1.0.0", out)
		}
		now := lookup(t, st, "docs-bot@1.0.0")
		if now.Version != was.Version || !bytes.Equal(now.Value, was.Value) {
			t.Fatalf("the pass rewrote an unexplained record: %s", now.Value)
		}
		resolver := definition.NewResolver(s, definition.Checks{})
		pin, err := resolver.ResolveAt(ctx, "acme", "docs-bot", "1.0.0")
		if err != nil {
			t.Fatal(err)
		}
		if loaded, err := resolver.Verify(ctx, "acme", pin); err != nil || !loaded.PolicyHashStale || loaded.StoredPolicyHash != tampered {
			t.Fatalf("verify of an unexplained record = stale %t, stored %s, %v; want it to hold, marked stale with %s", loaded.PolicyHashStale, loaded.StoredPolicyHash, err, tampered)
		}
	})
}

// Two processes that open one database at once each make the pass, and each
// record is rewritten once: the second writer finds it moved, reads it
// again and finds it current.
func TestRehashTwoProcesses(t *testing.T) {
	statetest.Processes(t, func(t *testing.T, a, b state.Store) {
		one, err := Open(a, WithLogger(quiet()))
		if err != nil {
			t.Fatal(err)
		}
		two, err := Open(b, WithLogger(quiet()))
		if err != nil {
			t.Fatal(err)
		}
		for i := range 5 {
			name := seedMany(t, one, 10)
			restamp(t, a, func(key string, rec definition.Record) (string, bool) {
				return fiberHash(rec.Policy), rec.Name == name
			})
			var (
				wg     sync.WaitGroup
				counts [2]rehashCounts
				errs   [2]error
			)
			for i, s := range []*Store{one, two} {
				wg.Go(func() { counts[i], errs[i] = s.rehashAll() })
			}
			wg.Wait()
			if errs[0] != nil || errs[1] != nil {
				t.Fatal(errs)
			}
			// Each agent is 10 versions and one head; only the newest is stale.
			versions := counts[0].versions.rewritten + counts[1].versions.rewritten
			heads := counts[0].heads.rewritten + counts[1].heads.rewritten
			if versions != 10 || heads != 1 {
				t.Fatalf("passes = %+v; rewrote %d versions and %d heads, want 10 and 1", counts, versions, heads)
			}
			for _, n := range counts {
				if n.versions.unexplained+n.heads.unexplained != 0 ||
					n.versions.rewritten+n.versions.current != 10*(i+1) || n.heads.rewritten+n.heads.current != i+1 {
					t.Fatalf("passes = %+v", counts)
				}
			}
			allCurrent(t, a)
		}
	})
}

var seeded int

// seedMany writes n versions of a new agent.
func seedMany(t *testing.T, s *Store, n int) string {
	t.Helper()
	seeded++
	name := fmt.Sprintf("agent-%d", seeded)
	for v := 1; v <= n; v++ {
		rec := definitiontest.Record("acme", name, fmt.Sprintf("%d.0.0", v), "Answer.")
		rec.Policy = definition.Policy{WorkspaceAreas: []string{fmt.Sprintf("v%d/", v)}}
		if _, err := s.Put(context.Background(), rec); err != nil {
			t.Fatal(err)
		}
	}
	return name
}

// A pass that runs while another process writes versions loses none of
// them: every head is rewritten at the version it was read.
func TestRehashKeepsConcurrentWrites(t *testing.T) {
	ctx := context.Background()
	statetest.Processes(t, func(t *testing.T, a, b state.Store) {
		one, err := Open(a, WithLogger(quiet()))
		if err != nil {
			t.Fatal(err)
		}
		two, err := Open(b, WithLogger(quiet()))
		if err != nil {
			t.Fatal(err)
		}
		const old, fresh = 5, 20
		name := seedMany(t, one, old)
		restamp(t, a, legacy)
		var wg sync.WaitGroup
		wg.Go(func() {
			for range 3 {
				if _, err := one.rehashAll(); err != nil {
					t.Error(err)
				}
			}
		})
		wg.Go(func() {
			for v := old + 1; v <= old+fresh; v++ {
				rec := definitiontest.Record("acme", name, fmt.Sprintf("%d.0.0", v), "Answer.")
				if _, err := two.Put(ctx, rec); err != nil {
					t.Error(err)
				}
			}
		})
		wg.Wait()
		if _, err := one.rehashAll(); err != nil {
			t.Fatal(err)
		}
		all, err := one.Versions(ctx, "acme", name)
		if err != nil || len(all) != old+fresh {
			t.Fatalf("%d versions, %v; want %d", len(all), err, old+fresh)
		}
		var h head
		if err := json.Unmarshal(lookup(t, a, headKey(name)).Value, &h); err != nil {
			t.Fatal(err)
		}
		if h.Count != old+fresh || h.Latest.Version != fmt.Sprintf("%d.0.0", old+fresh) {
			t.Fatalf("head = count %d, latest %s", h.Count, h.Latest.Version)
		}
		allCurrent(t, a)
	})
}
