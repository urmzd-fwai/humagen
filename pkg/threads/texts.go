package threads

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/urmzd/humagen/internal/textindex"
	"github.com/urmzd/humagen/pkg/state"
)

// Texts. A store that keeps texts (state.Texts) keeps each message's words
// beside it, written with the message, and a search reads the messages whose
// words hold every word of a query, newest first, in place of the word
// index. On Postgres that is a GIN index of the words, so a search reads
// what it finds and not a list of every thread that says a word.
//
// The messages an earlier release wrote have no text. A tenant's texts are
// built once (BuildTexts): every thread's messages are given theirs, a page
// of threads a write, from a cursor any process carries on from. Until the
// tenant is marked built, a search also reads the word index the earlier
// release kept, so nothing it found is lost while the texts are built. Once
// built, the word index is removed. A tenant whose first thread is written
// by this release is built from the start.

type textBuildMark struct {
	At time.Time `json:"at"`
}

// Text build bounds.
const (
	// buildThreads is how many threads one step of a build gives texts.
	buildThreads = 50
	// catchUp is how far back from when a build started the threads active
	// since are given their texts again before the tenant is marked built,
	// for the messages a process of the earlier release posted while it
	// ran beside this one.
	catchUp = 30 * time.Minute
)

// messageText is what a search finds a message by.
func messageText(m Message) state.Text {
	return state.Text{At: m.At, Words: textindex.Words(m.Text)}
}

// textsCursor is how far a tenant's text build has come: the key of the
// last thread whose messages were given texts, and when the build started.
type textsCursor struct {
	After   string    `json:"after,omitempty"`
	Started time.Time `json:"started"`
	// Done says every thread was given texts, and what is left is to catch
	// up and mark the tenant built.
	Done bool `json:"done,omitempty"`
}

// textsReady reports whether every message of a tenant has its text.
func (s *Store) textsReady(tenantName string) (bool, error) {
	if _, ok := s.textsBuilt.Load(tenantName); ok {
		return true, nil
	}
	_, err := s.kept.Lookup(tenantName, keyTexts)
	switch {
	case err == nil:
		s.textsBuilt.Store(tenantName, true)
		return true, nil
	case errors.Is(err, state.ErrNotFound):
		return false, nil
	}
	return false, readErr(err)
}

// buildSoon builds a tenant's texts in the background, once in this process
// at a time. A build any process stops part way is carried on by the next.
func (s *Store) buildSoon(tenantName string) {
	if _, busy := s.textsBuilding.LoadOrStore(tenantName, true); busy {
		return
	}
	go func() {
		defer s.textsBuilding.Delete(tenantName)
		if err := s.BuildTexts(tenantName); err != nil {
			slog.Warn("threads: the texts of a workspace's messages could not be built; the next search tries again", "tenant", tenantName, "error", err)
		}
	}()
}

// BuildTexts gives every message of a tenant its text, if the store keeps
// texts and they are not built yet: the threads in key order, a step of
// buildThreads threads a write with the cursor that says how far it came,
// so processes building at once share the work and one that stops is
// carried on from where it left off. It then gives the threads active
// since shortly before the build started their texts again, marks the
// tenant built, and removes the word index an earlier release kept.
func (s *Store) BuildTexts(tenantName string) error {
	if !s.texts {
		return nil
	}
	ready, err := s.textsReady(tenantName)
	if err != nil || ready {
		return err
	}
	var cur textsCursor
	for {
		var version int64
		cur, version, err = s.readTextsCursor(tenantName)
		if err != nil {
			return err
		}
		if version == 0 {
			// The cursor is gone once another process marked the tenant
			// built: there is nothing left to build.
			if _, err := s.kept.Lookup(tenantName, keyTexts); err == nil {
				s.textsBuilt.Store(tenantName, true)
				return nil
			} else if !errors.Is(err, state.ErrNotFound) {
				return readErr(err)
			}
		}
		if cur.Done {
			break
		}
		if cur.Started.IsZero() {
			cur.Started = time.Now().UTC()
		}
		items, next, err := s.kept.List(tenantName, state.Query{Prefix: keyThread, After: cur.After, Limit: buildThreads})
		if err != nil {
			return readErr(err)
		}
		w := s.write()
		for _, it := range items {
			if err := s.textsOf(tenantName, strings.TrimPrefix(it.Key, keyThread), time.Time{}, w); err != nil {
				return err
			}
			// A step's texts are written a page of them a write, and the
			// cursor with the last: a text written twice is the same text.
			if len(w.ops) >= state.MaxList {
				if err := w.commit(s); err != nil {
					return fmt.Errorf("threads: build texts: %w", err)
				}
				w = s.write()
			}
		}
		step := cur
		if len(items) > 0 {
			step.After = items[len(items)-1].Key
		}
		step.Done = next == ""
		w.at(tenantName, keyTextsFrom, step, version)
		if err := w.commit(s); err != nil && !errors.Is(err, state.ErrConflict) {
			return fmt.Errorf("threads: build texts: %w", err)
		}
		// On a conflict another process took the step: carry on from its.
	}
	if err := s.catchUpTexts(tenantName, cur.Started.Add(-catchUp)); err != nil {
		return err
	}
	w := s.write()
	w.put(tenantName, keyTexts, textBuildMark{At: time.Now().UTC()})
	w.del(tenantName, keyTextsFrom)
	if err := w.commit(s); err != nil {
		return fmt.Errorf("threads: mark texts built: %w", err)
	}
	s.textsBuilt.Store(tenantName, true)
	return s.retireWords(tenantName)
}

func (s *Store) readTextsCursor(tenantName string) (textsCursor, int64, error) {
	it, err := s.kept.Lookup(tenantName, keyTextsFrom)
	if errors.Is(err, state.ErrNotFound) {
		return textsCursor{}, 0, nil
	}
	if err != nil {
		return textsCursor{}, 0, readErr(err)
	}
	var c textsCursor
	if err := json.Unmarshal(it.Value, &c); err != nil {
		return textsCursor{}, 0, readErr(fmt.Errorf("%q: %w", it.Key, err))
	}
	return c, it.Version, nil
}

// textsOf adds to w the texts of one thread's messages posted at or after
// since, newest first. Each is set only beside a message that is there.
func (s *Store) textsOf(tenantName, id string, since time.Time, w *write) error {
	before := ""
	for {
		items, next, err := s.kept.List(tenantName, state.Query{Prefix: messagePrefix(id), After: before, Limit: state.MaxList, Desc: true})
		if err != nil {
			return readErr(err)
		}
		for _, it := range items {
			var m Message
			if err := json.Unmarshal(it.Value, &m); err != nil {
				return readErr(fmt.Errorf("%q: %w", it.Key, err))
			}
			if m.At.Before(since) {
				return nil
			}
			if t := messageText(m); len(t.Words) > 0 {
				key := it.Key
				w.ops = append(w.ops, func(b *state.Batch[json.RawMessage]) { b.Text(tenantName, key, t) })
			}
		}
		if next == "" {
			return nil
		}
		before = next
	}
}

// catchUpTexts gives the messages posted since a moment, in the threads
// active since then, their texts: the activity index from the most recent,
// a thread a write.
func (s *Store) catchUpTexts(tenantName string, since time.Time) error {
	from := stamp(since)
	after := ""
	for read := 0; read < MaxThreads; {
		items, next, err := s.kept.List(tenantName, state.Query{Prefix: keyActivity, After: after, Limit: state.MaxList})
		if err != nil {
			return readErr(err)
		}
		read += len(items)
		for _, it := range items {
			at, id, ok := fromActivity(it.Key)
			if !ok {
				continue
			}
			if at < from {
				return nil
			}
			w := s.write()
			if err := s.textsOf(tenantName, id, since, w); err != nil {
				return err
			}
			for chunk := range slices.Chunk(w.ops, state.MaxList) {
				part := s.write()
				part.ops = chunk
				if err := part.commit(s); err != nil {
					return fmt.Errorf("threads: build texts: %w", err)
				}
			}
		}
		if next == "" {
			return nil
		}
		after = next
	}
	return nil
}

// retireWords removes the word index an earlier release kept, a page a
// write.
func (s *Store) retireWords(tenantName string) error {
	for {
		items, _, err := s.kept.List(tenantName, state.Query{Prefix: keyWord, Limit: state.MaxList})
		if err != nil {
			return readErr(err)
		}
		if len(items) == 0 {
			return nil
		}
		w := s.write()
		for _, it := range items {
			w.del(tenantName, it.Key)
		}
		if err := w.commit(s); err != nil {
			return fmt.Errorf("threads: remove the word index: %w", err)
		}
	}
}

// searchTexts is Search through the messages' texts: the messages whose
// words hold every word of the query, newest first, a page at a time, at
// most searchMessages of them read. Each is read with its thread's record,
// a page of them a statement, and matched in full.
func (s *Store) searchTexts(tenantName, query string, terms []string, since time.Time, limit int, keep func(Thread) bool) ([]Message, error) {
	out := []Message{}
	// kept is, for each thread a hit was in, whether its messages are
	// shown: it has a record, it is not deleted, and keep holds it.
	kept := map[string]bool{}
	var after *state.TextHit
	for read := 0; read < searchMessages && len(out) < limit; {
		page := min(searchMessages-read, max(limit, MaxPage), state.MaxList)
		hits, err := s.kept.SearchText(tenantName, state.TextQuery{Words: terms, Since: since, After: after, Limit: page})
		if err != nil {
			return nil, readErr(err)
		}
		read += len(hits)
		keys := make([]string, 0, len(hits))
		var ids []string
		for _, h := range hits {
			id, _, ok := messageOf(h.Key)
			if !ok {
				continue
			}
			keys = append(keys, h.Key)
			if _, decided := kept[id]; !decided && !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
		if len(ids) > 0 {
			ths, err := s.Many(tenantName, ids)
			if err != nil {
				return nil, err
			}
			for _, id := range ids {
				kept[id] = false
			}
			for _, th := range ths {
				deleted := th.Archive != nil && th.Archive.Deleted != nil
				kept[th.ID] = !deleted && (keep == nil || keep(th))
			}
		}
		items, err := s.kept.LookupMany(tenantName, keys)
		if err != nil {
			return nil, readErr(err)
		}
		msgs := make(map[string]Message, len(items))
		for _, it := range items {
			var m Message
			if err := json.Unmarshal(it.Value, &m); err != nil {
				return nil, readErr(fmt.Errorf("%q: %w", it.Key, err))
			}
			msgs[it.Key] = m
		}
		for _, key := range keys {
			id, _, _ := messageOf(key)
			m, ok := msgs[key]
			if !ok || !kept[id] || m.At.Before(since) || !textindex.Matches(m.Text, query) {
				continue
			}
			out = append(out, m)
		}
		if len(hits) < page {
			break
		}
		after = &hits[len(hits)-1]
	}
	sortMessages(out)
	return out[:min(len(out), limit)], nil
}

// messageOf reads a message's key: its thread and its number.
func messageOf(key string) (id string, n string, ok bool) {
	rest, ok := strings.CutPrefix(key, keyMessage)
	if !ok {
		return "", "", false
	}
	i := strings.LastIndexByte(rest, ':')
	if i <= 0 {
		return "", "", false
	}
	return rest[:i], rest[i+1:], true
}

// sortMessages orders messages newest first, the thread and the message
// breaking ties.
func sortMessages(out []Message) {
	slices.SortFunc(out, func(a, b Message) int {
		return cmp.Or(b.At.Compare(a.At), strings.Compare(a.Thread+":"+a.ID, b.Thread+":"+b.ID))
	})
}
