package knowledge

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/urmzd/humagen/internal/egressscope"
	dense "github.com/urmzd/humagen/pkg/dense"
	"github.com/urmzd/humagen/pkg/state"
)

// counting wraps an embedder and counts the texts it was asked to embed.
type counting struct {
	Embedder
	texts atomic.Int64
	fail  atomic.Bool
}

func (c *counting) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	if c.fail.Load() {
		return nil, errors.New("embedder down")
	}
	c.texts.Add(int64(len(texts)))
	return c.Embedder.Embed(ctx, texts)
}

func hashing(dims int) *counting { return &counting{Embedder: dense.NewHashing(dims)} }

// indexed waits until every passage in the store has a vector from model.
func indexed(t *testing.T, s *Store, model string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		done := true
		err := s.dir.Each(func(tenant string) error {
			srcs, _, err := s.sources(tenant)
			for _, meta := range srcs {
				src, err := s.current(tenant, meta.Name)
				if err != nil {
					return err
				}
				for _, p := range src.passages {
					if p.vec == nil || p.model != model {
						done = false
					}
				}
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		if done {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("passages were not embedded in time")
}

func seedRotation(t *testing.T, s *Store) {
	t.Helper()
	at := time.Unix(0, 0).UTC()
	if _, err := s.Create("acme", "runbooks", "", "ana", at); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Add("acme", "runbooks", "Credentials", "doc://creds", "How to perform key rotation for service credentials.", "ana", at); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Add("acme", "runbooks", "Lunch", "doc://lunch", "The cafeteria serves soup on Fridays.", "ana", at); err != nil {
		t.Fatal(err)
	}
}

// The case hybrid search exists for: no word in common, a shared stem.
func TestHybridFindsWhatLexicalMisses(t *testing.T) {
	s := NewStore()
	seedRotation(t, s)
	if hits, err := s.Search("acme", nil, "rotating keys", 5, ""); err != nil || len(hits) != 0 {
		t.Fatalf("lexical: %v, %v", hits, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e := hashing(256)
	s.UseEmbedder(ctx, e, nil)
	indexed(t, s, e.Model())
	hits, err := s.Search("acme", nil, "rotating keys", 1, "")
	if err != nil || len(hits) != 1 || hits[0].URI != "doc://creds" {
		t.Fatalf("hybrid: %+v, %v", hits, err)
	}
}

func TestHybridKeepsExactMatchesFirst(t *testing.T) {
	s := NewStore()
	seedRotation(t, s)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e := hashing(256)
	s.UseEmbedder(ctx, e, nil)
	indexed(t, s, e.Model())
	hits, err := s.Search("acme", nil, "cafeteria", 2, "")
	if err != nil || len(hits) == 0 || hits[0].URI != "doc://lunch" {
		t.Fatalf("%+v, %v", hits, err)
	}
}

// Vectors are written beside the passages and read back, so a restart does
// not pay for them again; a different model computes them again.
func TestVectorsSurviveARestartAndFollowTheModel(t *testing.T) {
	st := state.NewMemory()
	s, err := Open(st)
	if err != nil {
		t.Fatal(err)
	}
	seedRotation(t, s)
	ctx, cancel := context.WithCancel(context.Background())
	first := hashing(256)
	s.UseEmbedder(ctx, first, nil)
	indexed(t, s, first.Model())
	cancel()

	again, err := Open(st)
	if err != nil {
		t.Fatal(err)
	}
	ctx2, cancel2 := context.WithCancel(context.Background())
	same := hashing(256)
	again.UseEmbedder(ctx2, same, nil)
	indexed(t, again, same.Model())
	if hits, err := again.Search("acme", nil, "rotating keys", 1, ""); err != nil || len(hits) != 1 || hits[0].URI != "doc://creds" {
		t.Fatalf("after restart: %+v, %v", hits, err)
	}
	if n := same.texts.Load(); n != 1 {
		t.Fatalf("restart embedded %d texts; want only the query", n)
	}
	// The restarted process stops before the next starts, as the first did:
	// an indexer left running on the old model would embed again over the
	// new model's vectors.
	cancel2()

	// The restarted store's indexer stops first, or it rewrites the
	// vectors the new model computes with its own.
	cancel2()
	other, err := Open(st)
	if err != nil {
		t.Fatal(err)
	}
	ctx3, cancel3 := context.WithCancel(context.Background())
	defer cancel3()
	wider := hashing(512)
	other.UseEmbedder(ctx3, wider, nil)
	indexed(t, other, wider.Model())
	if wider.texts.Load() < 2 {
		t.Fatalf("a new model embedded %d texts; want every passage again", wider.texts.Load())
	}
}

// A model outage never fails a write or a search: search is lexical.
func TestHybridFallsBackWhenTheEmbedderFails(t *testing.T) {
	s := NewStore()
	e := hashing(256)
	e.fail.Store(true)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.UseEmbedder(ctx, e, nil)
	seedRotation(t, s)
	hits, err := s.Search("acme", nil, "cafeteria", 5, "")
	if err != nil || len(hits) != 1 || hits[0].URI != "doc://lunch" {
		t.Fatalf("%+v, %v", hits, err)
	}
}

// Fusion runs over what the lexical arm may see: an excluded document's
// vectors never surface it.
func TestHybridRespectsExclusion(t *testing.T) {
	s := NewStore()
	seedRotation(t, s)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e := hashing(256)
	s.UseEmbedder(ctx, e, nil)
	indexed(t, s, e.Model())
	docs, _ := s.Documents("acme", "runbooks")
	for _, d := range docs {
		if d.URI == "doc://creds" {
			if _, err := s.SetExcluded("acme", "runbooks", d.ID, true, time.Unix(1, 0)); err != nil {
				t.Fatal(err)
			}
		}
	}
	hits, err := s.Search("acme", nil, "rotating keys", 5, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range hits {
		if h.URI == "doc://creds" {
			t.Fatalf("excluded document returned: %+v", hits)
		}
	}
}

// Removing a document removes its vectors from the state store too.
func TestRemoveDeletesVectors(t *testing.T) {
	st := state.NewMemory()
	s, _ := Open(st)
	seedRotation(t, s)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e := hashing(256)
	s.UseEmbedder(ctx, e, nil)
	indexed(t, s, e.Model())
	docs, _ := s.Documents("acme", "runbooks")
	for _, d := range docs {
		if err := s.Remove("acme", "runbooks", d.ID, time.Unix(2, 0)); err != nil {
			t.Fatal(err)
		}
	}
	vectors := 0
	recs, err := st.Load(context.Background(), "knowledge")
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range recs {
		if strings.HasPrefix(r.Key, "vec/") {
			vectors++
		}
	}
	if vectors != 0 {
		t.Fatalf("%d vector records left", vectors)
	}
}

func TestVectorEncodingRoundTrips(t *testing.T) {
	v := []float32{0.5, -1, 3.25}
	got, ok := decodeVector(encodeVector(v))
	if !ok || len(got) != 3 || got[0] != 0.5 || got[1] != -1 || got[2] != 3.25 {
		t.Fatalf("%v %v", got, ok)
	}
	if _, ok := decodeVector("!!"); ok {
		t.Fatal("accepted bad base64")
	}
}

func TestUpstreamReadAndDeniedSearchSendNoEmbeddingInputs(t *testing.T) {
	s := NewStore()
	const query = "synthetic private search 000-00-0000"
	_, err := s.Create("acme", "remote", "", "ana", now)
	if err != nil {
		t.Fatal(err)
	}
	cfg := SourceConfig{Mode: Indexed, Provider: "drive", Origin: "folder1", Owner: "ana"}
	if _, err := s.Configure("acme", "remote", cfg, now); err != nil {
		t.Fatal(err)
	}
	syncID, err := s.BeginSync("acme", "remote", now)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.CompleteSync("acme", "remote", syncID, []ImportDocument{{ID: "d1", Title: "Canary", Text: "Private passage synthetic@example.invalid"}}, "ana", now)
	if err != nil {
		t.Fatal(err)
	}
	e := hashing(64)
	d := &denseIndex{embedder: e, model: e.Model()}
	s.dense = d
	if err := s.sweep(t.Context(), d); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Search("acme", []string{"remote"}, query, 1, ""); !errors.Is(err, ErrUpstreamRead) {
		t.Fatal(err)
	}
	if _, err := s.SearchForScopes("acme", []string{"remote"}, query, 1, "", nil); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if _, err := s.Search("acme", []string{"absent"}, query, 1, ""); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if hits, err := s.Search("other", nil, query, 1, ""); err != nil || len(hits) != 0 {
		t.Fatalf("empty corpus: %v, %v", hits, err)
	}
	if got := e.texts.Load(); got != 0 {
		t.Fatalf("embedder received %d private texts", got)
	}
}

func TestIndexRequiresCurrentSourceOwnerAuthorAndEditor(t *testing.T) {
	for _, disabled := range []string{"", "source-owner", "author", "editor", "unknown-editor"} {
		t.Run("disabled-"+disabled, func(t *testing.T) {
			s := NewStore()
			if _, err := s.Create("acme", "docs", "", "source-owner", now); err != nil {
				t.Fatal(err)
			}
			doc, err := s.Add("acme", "docs", "Original", "", "Original words", "author", now)
			if err != nil {
				t.Fatal(err)
			}
			editor := "editor"
			if disabled == "unknown-editor" {
				editor = "" // a revision saved before editor attribution
			}
			if _, err := s.ReplaceForScopeBy("acme", "docs", doc.ID, "Revised", "Revised words", doc.Digest, editor, now, nil); err != nil {
				t.Fatal(err)
			}
			ctx := egressscope.WithIndexOwnerCheck(t.Context(), func(_ context.Context, tenant, owner string) error {
				if tenant != "acme" || owner == disabled {
					return errors.New("inactive")
				}
				return nil
			})
			e := hashing(64)
			if err := s.sweep(ctx, &denseIndex{embedder: e, model: e.Model()}); err != nil {
				t.Fatal(err)
			}
			if got := e.texts.Load(); (got == 1) != (disabled == "") || got > 1 {
				t.Fatalf("index sent %d texts", got)
			}
		})
	}
}

// embeddedIn counts a tenant's passages, and those with a vector from model.
func embeddedIn(t *testing.T, s *Store, tenant, model string) (have, total int) {
	t.Helper()
	srcs, _, err := s.sources(tenant)
	if err != nil {
		t.Fatal(err)
	}
	for _, meta := range srcs {
		src, err := s.current(tenant, meta.Name)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range src.passages {
			total++
			if p.vec != nil && p.model == model {
				have++
			}
		}
	}
	return have, total
}

// A store several processes share: a process's indexer embeds only the
// tenants it wrote, and does not sweep every tenant when it starts. Sweeps,
// which one process runs, embeds what is left.
func TestASharedStoreLeavesTheWholeSweepToSweeps(t *testing.T) {
	s, err := Open(state.NewMemory())
	if err != nil {
		t.Fatal(err)
	}
	// Another process wrote acme's runbooks.
	seedRotation(t, s)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e := hashing(256)
	s.ShareSweeps()
	s.UseEmbedder(ctx, e, nil)

	// This one writes globex's.
	at := time.Unix(0, 0).UTC()
	if _, err := s.Create("globex", "notes", "", "bo", at); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Add("globex", "notes", "Badges", "doc://badges", "Visitors collect a badge at the front desk.", "bo", at); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if have, total := embeddedIn(t, s, "globex", e.Model()); total > 0 && have == total {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the tenant this process wrote was not embedded")
		}
	}
	if have, _ := embeddedIn(t, s, "acme", e.Model()); have != 0 {
		t.Fatalf("this process embedded %d of another process's passages", have)
	}

	sweeps, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.Sweeps(sweeps)
	}()
	indexed(t, s, e.Model())
	stop()
	<-done
}
