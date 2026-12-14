package drive_test

import (
	"context"
	"fmt"
	"io"
	"math/rand/v2"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/urmzd/humagen/pkg/blob"
	"github.com/urmzd/humagen/pkg/drive"
	"github.com/urmzd/humagen/pkg/state"
	"github.com/urmzd/humagen/pkg/state/statetest"
)

// readCounting counts the contents read from the blob store.
type readCounting struct {
	blob.Store
	gets atomic.Int64
}

func (r *readCounting) Get(ctx context.Context, tenant, key string) (io.ReadCloser, blob.Info, error) {
	r.gets.Add(1)
	return r.Store.Get(ctx, tenant, key)
}

// reads is how many contents fn read from the blob store.
func (r *readCounting) reads(fn func()) int64 {
	before := r.gets.Load()
	fn()
	return r.gets.Load() - before
}

// A search reads each content once: a tree another process changed since
// the last search reads only the files that changed, and content another
// file or another tree already holds is not read again.
func TestASearchReadsOnlyTheFilesThatChanged(t *testing.T) {
	ctx := context.Background()
	st, blobs := state.NewMemory(), &readCounting{Store: blob.NewMemory()}
	d, err := drive.Open(st, blobs)
	if err != nil {
		t.Fatal(err)
	}
	// The writer is another process, so its content is not in d's cache.
	w, err := drive.Open(st, blobs)
	if err != nil {
		t.Fatal(err)
	}
	tree := drive.Project("Field")
	var changes []drive.Change
	for i := range 100 {
		changes = append(changes, put(fmt.Sprintf("notes/%d.md", i), fmt.Sprintf("renewal note %d", i)))
	}
	if _, err := w.Commit(ctx, "acme", drive.System, tree, drive.CommitInput{Base: drive.Head, Changes: changes}); err != nil {
		t.Fatal(err)
	}
	search := func(q string) []drive.Hit {
		t.Helper()
		hits, err := d.Search(ctx, "acme", drive.System, []drive.Tree{tree, drive.Project("Copy")}, q, drive.MaxPage)
		if err != nil {
			t.Fatal(err)
		}
		return hits
	}
	commit := func(tree drive.Tree, changes ...drive.Change) {
		t.Helper()
		if _, err := w.Commit(ctx, "acme", drive.System, tree, drive.CommitInput{Base: drive.Head, Changes: changes}); err != nil {
			t.Fatal(err)
		}
	}
	if n := blobs.reads(func() { search("renewal") }); n != 100 {
		t.Fatalf("a cold search read %d contents, want 100", n)
	}
	if n := blobs.reads(func() { search("note") }); n != 0 {
		t.Fatalf("a warm search read %d contents", n)
	}
	commit(tree, put("notes/7.md", "renewal moved to April"))
	var hits []drive.Hit
	if n := blobs.reads(func() { hits = search("april") }); n != 1 {
		t.Fatalf("a search after one file changed read %d contents, want 1", n)
	}
	if len(hits) != 1 || hits[0].Path != "notes/7.md" || hits[0].Version != 2 || !strings.Contains(hits[0].Snippet, "April") {
		t.Fatalf("hits = %+v", hits)
	}
	commit(tree, put("moved/7.md", "renewal moved to April"), drive.Change{Path: "notes/7.md", Delete: true})
	commit(drive.Project("Copy"), put("copy.md", "renewal note 3"))
	if n := blobs.reads(func() { hits = search("april") }); n != 0 {
		t.Fatalf("a moved file and a copy read %d contents", n)
	}
	if len(hits) != 1 || hits[0].Path != "moved/7.md" {
		t.Fatalf("hits after a move = %+v", hits)
	}
	if hits := search("copy"); len(hits) != 1 || hits[0].Tree != drive.Project("Copy") {
		t.Fatalf("a path's words = %+v", hits)
	}
}

// Searches that read one cold tree at the same time read each content once.
func TestSearchesAtOnceReadEachContentOnce(t *testing.T) {
	ctx := context.Background()
	st, blobs := state.NewMemory(), &readCounting{Store: blob.NewMemory()}
	d, _ := drive.Open(st, blobs)
	w, _ := drive.Open(st, blobs)
	tree := drive.Project("Field")
	var changes []drive.Change
	for i := range 50 {
		changes = append(changes, put(fmt.Sprintf("%d.md", i), fmt.Sprintf("renewal %d", i)))
	}
	if _, err := w.Commit(ctx, "acme", drive.System, tree, drive.CommitInput{Base: drive.Head, Changes: changes}); err != nil {
		t.Fatal(err)
	}
	n := blobs.reads(func() {
		var wg sync.WaitGroup
		for range 8 {
			wg.Go(func() {
				if hits, err := d.Search(ctx, "acme", drive.System, []drive.Tree{tree}, "renewal", 5); err != nil || len(hits) != 5 {
					t.Errorf("%d hits, %v", len(hits), err)
				}
			})
		}
		wg.Wait()
	})
	if n != 50 {
		t.Fatalf("8 searches at once read %d contents, want 50", n)
	}
}

// A store that keeps its search cache across edits, small enough to drop
// content as it goes, answers every search as a store that never searched
// before: changed, added, moved and deleted files, files search does not
// read, and a tree dropped and written again.
func TestSearchAfterEditsMatchesAFreshStore(t *testing.T) {
	statetest.Each(t, func(t *testing.T, open func(*testing.T) state.Store) {
		ctx := context.Background()
		st := open(t)
		blobs := blob.NewState(st)
		kept, err := drive.Open(st, blobs, drive.WithSearchCache(4<<10))
		if err != nil {
			t.Fatal(err)
		}
		vocabulary := []string{"renewal", "march", "april", "pricing", "acme", "globex", "contract", "owner"}
		trees := []drive.Tree{drive.Project("Field"), drive.Project("Sales"), drive.Agent("Field", "lead")}
		rng := rand.New(rand.NewPCG(1, 2))
		content := func() []byte {
			switch rng.IntN(12) {
			case 0:
				return []byte{0xff, 0xfe, 'r', 'e', 'n', 'e', 'w', 'a', 'l'} // not UTF-8
			case 1:
				return []byte(strings.Repeat("renewal ", 9000)) // larger than search reads
			}
			var words []string
			for range 1 + rng.IntN(6) {
				words = append(words, vocabulary[rng.IntN(len(vocabulary))])
			}
			return []byte(strings.Join(words, " "))
		}
		for round := range 60 {
			tree := trees[rng.IntN(len(trees))]
			head, err := kept.Head(ctx, "acme", drive.System, tree)
			if err != nil {
				t.Fatal(err)
			}
			var changes []drive.Change
			switch op := rng.IntN(10); {
			case op == 0 && round > 0:
				if err := kept.Drop(ctx, "acme", tree, "test"); err != nil {
					t.Fatal(err)
				}
			case op < 3 && len(head.Entries) > 0:
				e := head.Entries[rng.IntN(len(head.Entries))]
				changes = append(changes, drive.Change{Path: e.Path, Delete: true})
				if op == 2 {
					// Moved: the same content at another path.
					data, _, err := kept.ReadFile(ctx, "acme", drive.System, tree, 0, e.Path)
					if err != nil {
						t.Fatal(err)
					}
					changes = append(changes, drive.Change{Path: fmt.Sprintf("moved/%d.md", round), Data: data})
				}
			default:
				paths := map[string]bool{}
				for range 1 + rng.IntN(3) {
					p := fmt.Sprintf("%s/%d.md", vocabulary[rng.IntN(len(vocabulary))], rng.IntN(6))
					if !paths[p] {
						paths[p] = true
						changes = append(changes, drive.Change{Path: p, Data: content()})
					}
				}
			}
			if len(changes) > 0 {
				if _, err := kept.Commit(ctx, "acme", drive.System, tree, drive.CommitInput{Base: drive.Head, Changes: changes}); err != nil {
					t.Fatal(err)
				}
			}
			fresh, err := drive.Open(st, blobs)
			if err != nil {
				t.Fatal(err)
			}
			for _, q := range []string{"renewal", "march april", "owner", vocabulary[rng.IntN(len(vocabulary))]} {
				got, err := kept.Search(ctx, "acme", drive.System, trees, q, drive.MaxPage)
				if err != nil {
					t.Fatal(err)
				}
				want, err := fresh.Search(ctx, "acme", drive.System, trees, q, drive.MaxPage)
				if err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("round %d, %q:\n kept  %+v\n fresh %+v", round, q, got, want)
				}
			}
		}
	})
}
