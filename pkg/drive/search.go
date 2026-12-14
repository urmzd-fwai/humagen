package drive

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/urmzd/humagen/internal/textindex"
)

// maxIndexed is the largest file search reads. Larger files are installed and
// read whole, but not found by search.
const maxIndexed = 64 << 10

// DefaultSearchCache is how many bytes of searched content a store keeps in
// memory when WithSearchCache does not say.
const DefaultSearchCache = 128 << 20

// WithSearchCache sets how many bytes of searched content the store keeps in
// memory: each file's words and text, by the hash of its content. The least
// recently searched content goes first. Zero or less keeps
// DefaultSearchCache.
func WithSearchCache(bytes int64) Option {
	return func(s *Store) {
		if bytes > 0 {
			s.searched = newLRU(bytes)
		}
	}
}

// Hit is one file a search found.
type Hit struct {
	Tree    Tree   `json:"tree"`
	Path    string `json:"path"`
	Version int64  `json:"version"`
	// Score is how many of the query's words the file holds.
	Score   int    `json:"score"`
	Snippet string `json:"snippet"`
}

// indexed is what search keeps of one content, by its hash: its words,
// sorted, and its text, for snippets. Content search does not read (larger
// than maxIndexed, or not UTF-8) is kept as skip, so it is not read again.
// Content never changes under its hash, so an indexed content is right for as
// long as it is kept, in every tree and every version that holds it: a new
// version of a tree reads only the files it changed.
//
// The words are kept back to back in one string, with where each ends, so a
// word costs its bytes and four more, not a string header of sixteen.
type indexed struct {
	words string
	ends  []uint32
	text  string
	skip  bool
}

// newIndexed keeps text and its words, as words gives them.
func newIndexed(text string, ws []string) *indexed {
	var b strings.Builder
	ends := make([]uint32, len(ws))
	for i, w := range ws {
		b.WriteString(w)
		ends[i] = uint32(b.Len())
	}
	return &indexed{words: b.String(), ends: ends, text: text}
}

// word is the ith word.
func (x *indexed) word(i int) string {
	start := uint32(0)
	if i > 0 {
		start = x.ends[i-1]
	}
	return x.words[start:x.ends[i]]
}

// has reports whether the content holds a word.
func (x *indexed) has(term string) bool {
	_, ok := sort.Find(len(x.ends), func(i int) int { return strings.Compare(term, x.word(i)) })
	return ok
}

// indexedOverhead is an estimate of what one cached content costs beyond its
// words and text: the cache's element, map entry and key, and the headers.
const indexedOverhead = 256

// size is an estimate of the bytes an indexed content keeps alive.
func (x *indexed) size(key string) int64 {
	return int64(indexedOverhead + len(key) + len(x.text) + len(x.words) + 4*len(x.ends))
}

func words(text string) []string {
	out := strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) })
	slices.Sort(out)
	return slices.Compact(out)
}

// indexedContent returns what search keeps of one content: from the cache,
// or read from the blob store once however many searches ask for it at the
// same time, and cached. The read does not fill the content cache, which
// keeps what installs read.
func (s *Store) indexedContent(ctx context.Context, tenant, hash string) (*indexed, error) {
	k := "s\x00" + tenant + "\x00" + hash
	if x, ok := s.searched.get(k); ok {
		return x.(*indexed), nil
	}
	got, err, _ := s.indexing.Do(k, func() (any, error) {
		if x, ok := s.searched.get(k); ok {
			return x, nil
		}
		b, err := s.read(ctx, tenant, hash, maxIndexed, false)
		x := &indexed{skip: true}
		switch {
		case errors.Is(err, ErrTooLarge):
		case err != nil:
			return nil, err
		case utf8.Valid(b):
			text := string(b)
			x = newIndexed(text, words(text))
		}
		s.searched.put(k, x, x.size(k))
		return x, nil
	})
	if err != nil {
		return nil, err
	}
	return got.(*indexed), nil
}

// found is a hit before its snippet, with the content it is cut from. It
// keeps the hash, not the text, so a search holds the text of at most the
// hits it answers.
type found struct {
	Hit
	hash string
}

// Search finds the files in trees that hold the query's words, ranked by how
// many they hold. Trees the actor may not read are left out, not refused.
// It answers at most limit hits, and at most MaxPage.
//
// It reads each tree's head and its version, then each file's content once
// per process, while it stays among the most recently searched within the
// search cache (WithSearchCache): a tree changed since the last search reads
// only the files that changed.
func (s *Store) Search(ctx context.Context, tenant string, who Actor, trees []Tree, query string, limit int) ([]Hit, error) {
	if len(query) > maxQuery || len(trees) > MaxSearchTrees {
		return nil, fmt.Errorf("%w: a search reads at most %d trees with a query of at most %d bytes", ErrInvalid, MaxSearchTrees, maxQuery)
	}
	terms := words(query)
	if len(terms) == 0 || len(terms) > 16 {
		return []Hit{}, nil
	}
	if limit <= 0 || limit > MaxPage {
		limit = MaxPage
	}
	hits := []found{}
	for _, tree := range trees {
		if tree.Valid() != nil || !who.grant(tree).Read {
			continue
		}
		h, _, err := s.head(ctx, tenant, tree)
		if err != nil {
			return nil, err
		}
		v, err := s.version(ctx, tenant, h, h.Version)
		if err != nil {
			return nil, err
		}
		for _, e := range v.Entries {
			if e.Size > maxIndexed {
				continue
			}
			x, err := s.indexedContent(ctx, tenant, e.Hash)
			if err != nil {
				return nil, err
			}
			if x.skip {
				continue
			}
			var inPath []string
			score := 0
			for _, term := range terms {
				ok := x.has(term)
				if !ok {
					if inPath == nil {
						inPath = words(e.Path)
					}
					_, ok = slices.BinarySearch(inPath, term)
				}
				if ok {
					score++
				}
			}
			if score > 0 {
				hits = append(hits, found{Hit: Hit{Tree: tree, Path: e.Path, Version: v.N, Score: score}, hash: e.Hash})
			}
		}
	}
	slices.SortFunc(hits, func(a, b found) int {
		if a.Score != b.Score {
			return b.Score - a.Score
		}
		if c := strings.Compare(a.Tree.Key(), b.Tree.Key()); c != 0 {
			return c
		}
		return strings.Compare(a.Path, b.Path)
	})
	out := make([]Hit, 0, min(len(hits), limit))
	for _, f := range hits[:min(len(hits), limit)] {
		// From the cache, unless later files pushed it out.
		x, err := s.indexedContent(ctx, tenant, f.hash)
		if err != nil {
			return nil, err
		}
		f.Snippet = textindex.Snippet(x.text, query)
		out = append(out, f.Hit)
	}
	return out, nil
}
