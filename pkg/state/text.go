package state

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// # Texts
//
// A record may keep a text beside it: the words a search finds it by, and
// when it was said. The store keeps the words with the record, in the same
// write, and removes them when the record is removed, so a search never
// finds words a record no longer has. A search (SearchText) names a
// namespace, a tenant and every word a text must hold, and pages the texts
// that hold them, newest first. It does not read a record: the caller reads
// the records of the keys it is given and checks each in full, so the words
// only decide which records are read.
//
// On Postgres the words are a tsvector in humagen_state_text with a GIN
// index, so a search reads the texts that hold every word, not a scan of the
// namespace. Memory keeps a posting list a word.

// Text bounds.
const (
	// MaxTextWords is the most words one text keeps.
	MaxTextWords = 8192
	// MaxTextBytes is the most bytes the words of one text hold together.
	MaxTextBytes = 256 << 10
	// MaxWordBytes is the most bytes one word holds. Postgres keeps a
	// lexeme of at most 2046 bytes.
	MaxWordBytes = 1024
	// MaxQueryWords is the most words one search names.
	MaxQueryWords = 16
)

// ErrNoTexts reports a Store that keeps no texts (Texts).
var ErrNoTexts = errors.New("state: this store keeps no texts")

// Text is what a search finds a record by: its words, as the caller breaks
// them out (each once, in any order), and when it was said. A text with no
// words removes the record's text.
type Text struct {
	At    time.Time
	Words []string
}

// WithText returns the put op with a text kept beside its record. A put
// without one leaves whatever text the record has.
func (op Op) WithText(t Text) Op {
	op.Text = &t
	return op
}

// PutText returns an op that sets the text of a record that is there, and
// leaves the record as it is. When the key has no record the op does
// nothing: a text is never kept without its record.
func PutText(tenant, key string, t Text) Op {
	return Op{Tenant: tenant, Key: key, Value: []byte{}, Text: &t, textOnly: true}
}

// TextQuery asks for the texts of one tenant in a namespace that hold every
// word of Words, at or after Since, newest first and the key breaking ties.
type TextQuery struct {
	// Words are the words every text found holds: 1 to MaxQueryWords, each
	// as a Text keeps it.
	Words []string
	// Since keeps the texts said at or after it. Zero keeps every text.
	Since time.Time
	// After pages on from a hit an earlier page ended with. Nil starts at
	// the newest.
	After *TextHit
	// Limit is how many hits the page holds at most, from 1 to MaxList.
	Limit int
}

// TextHit is a record whose text a search found: its key, and when its
// text says it was said, to the microsecond.
type TextHit struct {
	Key string
	At  time.Time
}

// Texts is a Store that keeps texts beside its records and searches them.
// Memory and Postgres are both.
type Texts interface {
	SearchText(ctx context.Context, namespace, tenant string, q TextQuery) ([]TextHit, error)
}

// KeepsTexts reports whether st keeps the texts a write gives it, so a
// search finds them.
func KeepsTexts(st Store) bool {
	_, ok := st.(Texts)
	return ok
}

// SearchText searches st's texts (Texts), or returns ErrNoTexts.
func SearchText(ctx context.Context, st Store, namespace, tenant string, q TextQuery) ([]TextHit, error) {
	ts, ok := st.(Texts)
	if !ok {
		return nil, ErrNoTexts
	}
	return ts.SearchText(ctx, namespace, tenant, q)
}

// textAt is a text's time as both backends keep it: to the microsecond, in
// UTC.
func textAt(at time.Time) time.Time { return at.UTC().Truncate(time.Microsecond) }

// checkText checks a text an op carries.
func checkText(op Op) error {
	if op.Text == nil {
		if op.textOnly {
			return errors.Join(ErrInvalid, errors.New("state: a text op carries a text"))
		}
		return nil
	}
	if op.Value == nil {
		return errors.Join(ErrInvalid, errors.New("state: a delete carries no text"))
	}
	if len(op.Text.Words) > MaxTextWords {
		return errors.Join(ErrInvalid, fmt.Errorf("state: a text keeps at most %d words", MaxTextWords))
	}
	size := 0
	for _, w := range op.Text.Words {
		if err := checkWord(w); err != nil {
			return err
		}
		size += len(w)
	}
	if size > MaxTextBytes {
		return errors.Join(ErrInvalid, fmt.Errorf("state: the words of a text hold at most %d bytes", MaxTextBytes))
	}
	return nil
}

func checkWord(w string) error {
	switch {
	case w == "":
		return errors.Join(ErrInvalid, errors.New("state: a word is not empty"))
	case len(w) > MaxWordBytes:
		return errors.Join(ErrInvalid, fmt.Errorf("state: a word holds at most %d bytes", MaxWordBytes))
	case !utf8.ValidString(w) || strings.ContainsRune(w, 0):
		return errors.Join(ErrInvalid, errors.New("state: a word is UTF-8 without a NUL"))
	}
	return nil
}

// checkTextQuery checks a search and returns its words, each once, sorted.
func checkTextQuery(namespace string, q TextQuery) ([]string, error) {
	if err := checkNames(namespace, nil); err != nil {
		return nil, err
	}
	if q.Limit <= 0 || q.Limit > MaxList {
		return nil, errors.Join(ErrInvalid, fmt.Errorf("state: a search names a limit from 1 to %d", MaxList))
	}
	words := slices.Clone(q.Words)
	slices.Sort(words)
	words = slices.Compact(words)
	if len(words) == 0 || len(words) > MaxQueryWords {
		return nil, errors.Join(ErrInvalid, fmt.Errorf("state: a search names 1 to %d words", MaxQueryWords))
	}
	for _, w := range words {
		if err := checkWord(w); err != nil {
			return nil, err
		}
	}
	return words, nil
}

// distinctWords is a text's words, each once, sorted.
func distinctWords(words []string) []string {
	out := slices.Clone(words)
	slices.Sort(out)
	return slices.Compact(out)
}

// hitBefore orders hits newest first, the key breaking ties.
func hitBefore(a, b TextHit) int {
	if c := b.At.Compare(a.At); c != 0 {
		return c
	}
	return strings.Compare(a.Key, b.Key)
}
