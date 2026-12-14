package drive

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"testing"

	"github.com/urmzd/humagen/pkg/blob"
	"github.com/urmzd/humagen/pkg/state"
)

// text is n bytes of words no other file holds, and the word "shared".
func text(tree, file, n int) string {
	var b strings.Builder
	b.WriteString("shared ")
	for i := 0; b.Len() < n; i++ {
		fmt.Fprintf(&b, "t%df%dw%d ", tree, file, i)
	}
	return b.String()[:n]
}

// fill writes trees of files each of size bytes, and returns them.
func fill(t *testing.T, s *Store, trees, files, size int) []Tree {
	t.Helper()
	var out []Tree
	for i := range trees {
		tree := Project(fmt.Sprintf("p%d", i))
		var changes []Change
		for j := range files {
			changes = append(changes, Change{Path: fmt.Sprintf("f%d.md", j), Data: []byte(text(i, j, size))})
		}
		if _, err := s.Commit(context.Background(), "acme", System, tree, CommitInput{Base: Head, Changes: changes}); err != nil {
			t.Fatal(err)
		}
		out = append(out, tree)
	}
	return out
}

// The search cache holds no more than its bytes however much a search reads,
// and what it counts is at least what it keeps.
func TestTheSearchCacheStaysWithinItsBytes(t *testing.T) {
	ctx := context.Background()
	const budget = 256 << 10
	s, err := Open(state.NewMemory(), blob.NewMemory(), WithSearchCache(budget))
	if err != nil {
		t.Fatal(err)
	}
	trees := fill(t, s, 20, 20, 4<<10) // 1.6 MB of text
	hits, err := s.Search(ctx, "acme", System, trees, "shared", MaxPage)
	if err != nil || len(hits) != MaxPage {
		t.Fatalf("%d hits, %v", len(hits), err)
	}
	if hits, err := s.Search(ctx, "acme", System, trees, "t7f3w5", MaxPage); err != nil || len(hits) != 1 || hits[0].Path != "f3.md" || hits[0].Tree != trees[7] {
		t.Fatalf("a file's own word = %+v, %v", hits, err)
	}
	s.searched.mu.Lock()
	defer s.searched.mu.Unlock()
	if s.searched.size > budget || s.searched.size == 0 {
		t.Fatalf("the cache holds %d bytes of %d", s.searched.size, budget)
	}
	for el := s.searched.order.Front(); el != nil; el = el.Next() {
		it := el.Value.(*item)
		x := it.val.(*indexed)
		kept := len(x.text)
		for _, w := range x.words {
			kept += len(w)
		}
		if int64(kept) > it.size {
			t.Fatalf("%q keeps %d bytes and counts %d", it.key, kept, it.size)
		}
	}
}

// What the process holds after searching many trees is bounded by the
// search cache, not by the size of the trees searched.
func TestSearchingManyTreesHoldsOnlyTheCache(t *testing.T) {
	if testing.Short() {
		t.Skip("reads 32 MB of text")
	}
	ctx := context.Background()
	s, err := Open(state.NewMemory(), blob.NewMemory(), WithSearchCache(1<<20))
	if err != nil {
		t.Fatal(err)
	}
	trees := fill(t, s, 40, 25, 32<<10) // 32 MB of text
	heap := func() uint64 {
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return m.HeapAlloc
	}
	before := heap()
	if hits, err := s.Search(ctx, "acme", System, trees, "shared", MaxPage); err != nil || len(hits) != MaxPage {
		t.Fatalf("%d hits, %v", len(hits), err)
	}
	after := heap()
	runtime.KeepAlive(s)
	// Before the cache was bounded by bytes, the process kept every
	// tree's text and words: more than 64 MB here.
	if after > before && after-before > 8<<20 {
		t.Fatalf("searching 32 MB of text grew the heap by %d MB", (after-before)>>20)
	}
}
