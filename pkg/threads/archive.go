package threads

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/urmzd/humagen/pkg/state"
)

// DeletionDelay is how long an archived conversation waits before it joins
// the deletion queue. Nothing is deleted until an admin approves it.
const DeletionDelay = 30 * 24 * time.Hour

// Archive is a conversation put away by a person. It is hidden from lists
// and joins the deletion queue at DeleteAfter, or at once when Requested.
// Deleted marks a deletion an admin approved: the messages are gone and the
// record stays as a tombstone so the conversation never shows again.
type Archive struct {
	By          string     `json:"by"`
	At          time.Time  `json:"at"`
	DeleteAfter time.Time  `json:"delete_after"`
	Requested   bool       `json:"requested,omitempty"`
	Deleted     *time.Time `json:"deleted,omitempty"`
	DeletedBy   string     `json:"deleted_by,omitempty"`
}

func (a *Archive) clone() *Archive {
	if a == nil {
		return nil
	}
	c := *a
	if a.Deleted != nil {
		at := *a.Deleted
		c.Deleted = &at
	}
	return &c
}

// Due reports whether an archived conversation waits on an admin.
func (a *Archive) Due(now time.Time) bool {
	return a != nil && a.Deleted == nil && (a.Requested || !now.Before(a.DeleteAfter))
}

func sameArchive(a, b *Archive) bool {
	switch {
	case a == nil || b == nil:
		return a == b
	case (a.Deleted == nil) != (b.Deleted == nil):
		return false
	case a.Deleted != nil && !a.Deleted.Equal(*b.Deleted):
		return false
	}
	return a.By == b.By && a.At.Equal(b.At) && a.DeleteAfter.Equal(b.DeleteAfter) && a.Requested == b.Requested && a.DeletedBy == b.DeletedBy
}

// SetArchive archives a conversation, or brings it back with a nil a. A
// deleted conversation cannot change. Neither its version nor when it was
// last active changes, so it keeps its place when it comes back.
func (s *Store) SetArchive(tenantName, id string, a *Archive) (Thread, error) {
	h, err := s.edit(tenantName, id, func(next *head, _ *write) error {
		next.Archive = a.clone()
		return nil
	})
	if err != nil {
		return Thread{}, err
	}
	s.tell(tenantName, Notice{ID: id, At: a.atOr(h.UpdatedAt)})
	return h.Thread, nil
}

// ArchiveIdle archives a conversation, as SetArchive does, only while its
// record last changed before before and it is not archived yet: the write
// reads the record it changes, so a message posted since keeps it out. It
// reports whether it archived it.
func (s *Store) ArchiveIdle(tenantName, id string, a *Archive, before time.Time) (Thread, bool, error) {
	if a == nil {
		return Thread{}, false, fmt.Errorf("%w: an archive is required", ErrInvalid)
	}
	done := false
	h, err := s.edit(tenantName, id, func(next *head, _ *write) error {
		done = false
		if next.Archive != nil || !next.UpdatedAt.Before(before) {
			return state.ErrUnchanged
		}
		next.Archive, done = a.clone(), true
		return nil
	})
	if err != nil {
		return Thread{}, false, err
	}
	if done {
		s.tell(tenantName, Notice{ID: id, At: a.At})
	}
	return h.Thread, done, nil
}

func (a *Archive) atOr(t time.Time) time.Time {
	if a == nil {
		return t
	}
	return a.At
}

// Purge deletes a conversation's messages and keeps its record as a
// tombstone, its title cleared, marked deleted by who at at. The messages go
// in the write that marks the record; the word index entries of what they
// said follow, a page at a time, and one left behind finds nothing, as a
// search reads the record and the messages it names.
func (s *Store) Purge(tenantName, id, by string, at time.Time) error {
	var said []string
	// Once a tenant's texts are built there is no word index to clear: a
	// message's text goes with it.
	built, err := s.textsReady(tenantName)
	if err != nil {
		return err
	}
	words := words
	if s.texts && built {
		words = func(string) []string { return nil }
	}
	_, err = s.edit(tenantName, id, func(next *head, w *write) error {
		if next.Archive == nil {
			return fmt.Errorf("%w: only an archived conversation is deleted", ErrInvalid)
		}
		seen := map[string]bool{}
		said = said[:0]
		for after := 0; after < next.Head; {
			page, more, err := s.page(tenantName, id, after, state.MaxList)
			if err != nil {
				return err
			}
			for _, m := range page {
				if m.SurfaceID != "" {
					w.del(tenantName, postedKey(id, m.SurfaceID))
				}
				if m.Followup.Pending() {
					w.del(tenantName, followupKey(id, seqOf(m.ID, next.Head)))
				}
				for _, word := range words(m.Text) {
					if !seen[word] {
						seen[word] = true
						said = append(said, word)
					}
				}
			}
			if !more || len(page) == 0 {
				break
			}
			after = seqOf(page[len(page)-1].ID, next.Head)
		}
		for n := 1; n <= next.Head; n++ {
			w.del(tenantName, messageKey(id, n))
		}
		for after := ""; ; {
			page, next, err := s.kept.List(tenantName, state.Query{Prefix: reactionKey(id, ""), After: after, Limit: state.MaxList})
			if err != nil {
				return err
			}
			for _, item := range page {
				w.del(tenantName, item.Key)
			}
			if next == "" {
				break
			}
			after = next
		}
		when := at
		next.Archive = next.Archive.clone()
		next.Archive.Deleted, next.Archive.DeletedBy = &when, by
		next.Title, next.TitleSource, next.Head, next.First = "", "", 0, ""
		return nil
	})
	if err != nil {
		return err
	}
	s.tell(tenantName, Notice{ID: id, At: at})
	for len(said) > 0 {
		n := min(len(said), state.MaxList)
		w := s.write()
		for _, word := range said[:n] {
			w.del(tenantName, wordKey(word, id))
		}
		if err := w.commit(s); err != nil {
			return err
		}
		said = said[n:]
	}
	return nil
}

// Listen records that the app answered person's mention (its surface id)
// in an addressed thread: the thread is listening, to that person
// (Thread.Listener). An answer to a mention older than the listener's own
// changes nothing, so a late answer cannot take the thread back. A thread
// that is not addressed is left as it is. Its version does not change: it is
// the record of what the app has answered, not an edit.
func (s *Store) Listen(tenantName, id, person, message string, at time.Time) (Thread, error) {
	changed := false
	h, err := s.edit(tenantName, id, func(next *head, _ *write) error {
		if !next.Addressed || person == "" {
			return state.ErrUnchanged
		}
		if l := next.Listener; next.Listening && l != nil && !OlderSurfaceID(l.Message, message) {
			return state.ErrUnchanged
		}
		next.Listening, next.Listener, changed = true, &Listener{Person: person, Message: message}, true
		return nil
	})
	if err != nil {
		return Thread{}, err
	}
	if changed {
		s.tell(tenantName, Notice{ID: id, At: at})
	}
	return h.Thread, nil
}

// OlderSurfaceID says whether surface id a came before b: Slack ts are
// seconds, a dot, then microseconds. "" comes before anything.
func OlderSurfaceID(a, b string) bool {
	key := func(ts string) (int64, int64, bool) {
		secs, micros, _ := strings.Cut(ts, ".")
		s, err := strconv.ParseInt(secs, 10, 64)
		if err != nil {
			return 0, 0, false
		}
		micros = (micros + "000000")[:6]
		u, err := strconv.ParseInt(micros, 10, 64)
		return s, u, err == nil
	}
	if a == "" || b == "" {
		return a == "" && b != ""
	}
	as, au, aok := key(a)
	bs, bu, bok := key(b)
	if !aok || !bok {
		return a < b
	}
	return as < bs || as == bs && au < bu
}
