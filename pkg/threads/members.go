package threads

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/urmzd/humagen/pkg/state"
)

// The membership index lists, for one member, the threads whose records name
// it, so a list of a person's sessions, or of one session's children, reads
// those threads and not every record a tenant has. Keys, in the thread's
// tenant:
//
//   - "o:<member>:<thread>" that the record of thread names member: the
//     person who started it, a person taking part, or the session (or other
//     place) it was opened under. The member is hashed, since a subject may
//     hold a ":".
//   - "o!built" that every record written before the index was kept has
//     its entries.
//
// An entry is written in the write that changes what its record names, so
// it is never behind a record that a process of this release wrote. A
// record an earlier release changed while the index was being built may
// have an entry it no longer names: a reader checks each record it reads,
// so such an entry costs a read and shows nothing.
const (
	keyMember       = "o:"
	keyMembersBuilt = "o!built"
)

// Member names what the membership index lists threads under.
type Member string

// PersonMember lists the threads a person started or takes part in.
func PersonMember(subject string) Member { return Member("person\x00" + subject) }

// ParentMember lists the sessions opened under a parent: a session's id, or
// the place a root session was opened from.
func ParentMember(parent string) Member { return Member("parent\x00" + parent) }

func memberPrefix(m Member) string {
	sum := sha256.Sum256([]byte(m))
	return keyMember + hex.EncodeToString(sum[:16]) + ":"
}

func memberKey(m Member, id string) string { return memberPrefix(m) + id }

// membersOf is what the index lists a record under.
func membersOf(t Thread) []Member {
	var out []Member
	add := func(m Member) {
		if !slices.Contains(out, m) {
			out = append(out, m)
		}
	}
	if t.CreatedBy != "" {
		add(PersonMember(t.CreatedBy))
	}
	for _, p := range t.Participants {
		if p.Kind == Person && p.Name != "" {
			add(PersonMember(p.Name))
		}
	}
	if t.Session != nil && t.Session.Parent != "" {
		add(ParentMember(t.Session.Parent))
	}
	return out
}

// listed writes the membership entries of a record that changed from was to
// now: an entry for each member it names now and did not, and the removal
// of each it no longer names.
func (w *write) listed(tenantName string, was *head, now head) {
	var before []Member
	if was != nil {
		before = membersOf(was.Thread)
	}
	after := membersOf(now.Thread)
	for _, m := range before {
		if !slices.Contains(after, m) {
			w.del(tenantName, memberKey(m, now.ID))
		}
	}
	for _, m := range after {
		if !slices.Contains(before, m) {
			w.put(tenantName, memberKey(m, now.ID), struct{}{})
		}
	}
}

// Members returns the ids of the threads whose records name m, in no order,
// at most as many as the tenant holds (bound): one statement for every
// state.MaxList of them. The
// first read of a tenant whose index is not yet built builds it from every
// record once. A record named here may no longer name m; the caller checks
// each record it reads.
func (s *Store) Members(tenantName string, m Member) ([]string, error) {
	if err := s.buildMembers(tenantName); err != nil {
		return nil, err
	}
	most, raised := s.limits(tenantName).Threads, false
	prefix := memberPrefix(m)
	var out []string
	for after := ""; ; {
		done, upTo, again, err := s.past(tenantName, len(out), most, raised)
		if err != nil {
			return nil, err
		}
		if most, raised = upTo, again; done {
			break
		}
		items, next, err := s.kept.List(tenantName, state.Query{Prefix: prefix, After: after, Limit: state.MaxList})
		if err != nil {
			return nil, readErr(err)
		}
		for _, it := range items {
			out = append(out, strings.TrimPrefix(it.Key, prefix))
		}
		if next == "" {
			break
		}
		after = next
	}
	if len(out) > most && !raised {
		// The last page met more than the limit: the tenant may hold more.
		var err error
		if most, err = s.bound(tenantName); err != nil {
			return nil, err
		}
	}
	return out[:min(len(out), most)], nil
}

// buildMembers writes the index entries of every record a tenant has, once,
// then marks the index built. Every process that builds at once writes the
// same entries, and the mark is created once.
func (s *Store) buildMembers(tenantName string) error {
	if _, ok := s.built.Load(tenantName); ok {
		return nil
	}
	if _, err := s.kept.Lookup(tenantName, keyMembersBuilt); err == nil {
		s.built.Store(tenantName, true)
		return nil
	} else if !errors.Is(err, state.ErrNotFound) {
		return readErr(err)
	}
	var ops []func(w *write)
	err := s.heads(tenantName, func(h head) {
		for _, m := range membersOf(h.Thread) {
			key := memberKey(m, h.ID)
			ops = append(ops, func(w *write) { w.put(tenantName, key, struct{}{}) })
		}
	})
	if err != nil {
		return err
	}
	for chunk := range slices.Chunk(ops, state.MaxList) {
		w := s.write()
		for _, op := range chunk {
			op(w)
		}
		if err := w.commit(s); err != nil {
			return fmt.Errorf("threads: build the membership index: %w", err)
		}
	}
	w := s.write()
	w.at(tenantName, keyMembersBuilt, builtMark{At: time.Now().UTC()}, 0)
	if err := w.commit(s); err != nil && !errors.Is(err, state.ErrConflict) {
		return fmt.Errorf("threads: mark the membership index built: %w", err)
	}
	s.built.Store(tenantName, true)
	return nil
}

// builtMark is what marks a tenant's index built: when it was.
type builtMark struct {
	At time.Time `json:"at"`
}

// Active is a thread's place in a tenant's activity index: when its record
// last changed, and where it is filed.
type Active struct {
	ID      string
	At      time.Time
	Project string
	Channel string
}

// ActivityAfter is the place in the activity index just after a thread
// whose record last changed at.
func ActivityAfter(at time.Time, id string) string { return activityKey(stamp(at), id) }

// Activity reads one page of a tenant's activity index, the most recently
// changed record first and the id breaking ties, from just after the place
// after names ("" for the top), at most limit entries and at most
// state.MaxList. next is where the page after it starts, "" at the end.
func (s *Store) Activity(tenantName, after string, limit int) (page []Active, next string, err error) {
	items, next, err := s.kept.List(tenantName, state.Query{Prefix: keyActivity, After: after, Limit: max(1, min(limit, state.MaxList))})
	if err != nil {
		return nil, "", readErr(err)
	}
	page = make([]Active, 0, len(items))
	for _, it := range items {
		var a activity
		if err := json.Unmarshal(it.Value, &a); err != nil {
			return nil, "", readErr(fmt.Errorf("%q: %w", it.Key, err))
		}
		nanos, id, ok := fromActivity(it.Key)
		if !ok {
			continue
		}
		page = append(page, Active{ID: id, At: time.Unix(0, nanos).UTC(), Project: a.Project, Channel: a.Channel})
	}
	return page, next, nil
}
