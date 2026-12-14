package operations

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/urmzd/humagen/pkg/state"
)

// The indexes the leader reads by, so a pass over a tenant's operations
// reads what is due and not every record. Each is a key that names its
// record (the record's key is its value), written in the same write as the
// record, so a record and its indexes never disagree:
//
//	ix:due:<when>:<key>     a deadline still watched, oldest first (Due)
//	ix:attn:<key>           work that needs a person: blocked, or needing one (Due's notices)
//	ix:<class>:<id>         an assignment in a Class (AssignmentsIn)
//
// A record a release before the indexes wrote, or one an older process
// wrote beside this one during an upgrade, is indexed by Reindex, which the
// leader runs now and then.
const (
	indexPrefix = "ix:"
	duePrefix   = indexPrefix + "due:"
	attnPrefix  = indexPrefix + "attn:"
)

// A Class is a set of assignments the leader works through every pass. Its
// members are kept in an index, so a pass reads them and not every
// assignment (AssignmentsIn).
type Class string

const (
	// Settling holds an assignment waiting on its reserved run: in progress,
	// or past its deadline with a run.
	Settling Class = "settling"
	// Scheduled holds an assignment with a schedule, whose paused state the
	// leader keeps in step.
	Scheduled Class = "scheduled"
	// SourceWatching holds a source-triggered assignment that is watching or
	// accepted, whose source the leader polls.
	SourceWatching Class = "source"
)

// classes are every Class, in the order a record's indexes list them.
var classes = []Class{Settling, Scheduled, SourceWatching}

// Holds reports whether a is in the class.
func (c Class) Holds(a Assignment) bool {
	switch c {
	case Settling:
		return a.State == InProgress || (a.State == NeedsPerson && a.DeadlineMissed && a.RunID != "")
	case Scheduled:
		return a.Schedule != ""
	case SourceWatching:
		return a.Trigger == SourceTrigger && (a.State == Watching || a.State == Accepted)
	}
	return false
}

func classPrefix(c Class) string { return indexPrefix + string(c) + ":" }

func dueKey(when time.Time, k string) string {
	n := max(when.UnixNano(), 0)
	return duePrefix + state.Seq(n) + ":" + k
}

// dueOf is the deadline a due key holds, in nanoseconds, and whether it
// holds one.
func dueOf(key string) (int64, bool) {
	rest, ok := strings.CutPrefix(key, duePrefix)
	if !ok || len(rest) < 20 {
		return 0, false
	}
	n, err := strconv.ParseInt(rest[:20], 10, 64)
	return n, err == nil
}

// watched is the deadline a record's work still has to meet, and whether it
// has one: missDeadline's test without the time.
func watched(r record) (time.Time, bool) {
	if a := r.Assignment; a != nil && !a.DueAt.IsZero() && a.State != Result && a.State != Cancelled && a.State != NeedsPerson {
		return a.DueAt, true
	}
	if h := r.Handoff; h != nil && !h.DueAt.IsZero() && h.State != Result && h.State != Cancelled && h.State != NeedsPerson {
		return h.DueAt, true
	}
	return time.Time{}, false
}

// indexes are the index keys a record at key k is listed under.
func indexes(k string, r record) []string {
	var out []string
	if when, ok := watched(r); ok {
		out = append(out, dueKey(when, k))
	}
	if notice(r).ID != "" {
		out = append(out, attnPrefix+k)
	}
	if a := r.Assignment; a != nil {
		for _, c := range classes {
			if c.Holds(*a) {
				out = append(out, classPrefix(c)+a.ID)
			}
		}
	}
	return out
}

// reindex adds to b the index keys r is listed under, and drops those of had
// it is not. Each of its keys is written, not only the new ones, so a write
// also lists a record an older process wrote without them.
func reindex(t string, b *batch, k string, had []string, r record) {
	is := indexes(k, r)
	for _, key := range had {
		if !slices.Contains(is, key) {
			b.ops = append(b.ops, state.Delete(t, key))
		}
	}
	raw, err := json.Marshal(k)
	if err != nil {
		b.err = errors.Join(b.err, err)
		return
	}
	for _, key := range is {
		b.ops = append(b.ops, state.Put(t, key, raw))
	}
}

// listIndex reads the index keys under prefix after a key, at most limit,
// with the record key each names.
func (s *Store) listIndex(t, prefix, after string, limit int) (keys, records []string, err error) {
	c, cancel := ctx()
	defer cancel()
	recs, _, err := s.st.List(c, namespace, t, state.Query{Prefix: prefix, After: after, Limit: limit})
	if err != nil {
		return nil, nil, err
	}
	for _, rec := range recs {
		var k string
		if err := json.Unmarshal(rec.Value, &k); err != nil {
			return nil, nil, fmt.Errorf("%w: %q: %v", ErrInvalid, rec.Key, err)
		}
		keys, records = append(keys, rec.Key), append(records, k)
	}
	return keys, records, nil
}

// many reads records by key in one statement, leaving out a key with none.
func (s *Store) many(t string, keys []string) (map[string]record, error) {
	out := make(map[string]record, len(keys))
	if len(keys) == 0 {
		return out, nil
	}
	c, cancel := ctx()
	defer cancel()
	recs, err := state.LookupMany(c, s.st, namespace, t, keys)
	if err != nil {
		return nil, err
	}
	for _, rec := range recs {
		r, err := decode(t, rec)
		if err != nil {
			return nil, err
		}
		out[rec.Key] = r
	}
	return out, nil
}

// AssignmentsIn returns up to limit assignments of a class, in ID order,
// after an ID ("" for the first), and the ID the next page starts after, ""
// at the end. It reads one page of the class's index and the assignments it
// names, in two statements, however many assignments the tenant holds.
func (s *Store) AssignmentsIn(t string, c Class, after string, limit int) ([]Assignment, string, error) {
	if limit < 1 || limit > MaxResults {
		limit = MaxResults
	}
	prefix := classPrefix(c)
	from := ""
	if after != "" {
		from = prefix + after
	}
	keys, records, err := s.listIndex(t, prefix, from, limit)
	if err != nil {
		return nil, "", err
	}
	got, err := s.many(t, records)
	if err != nil {
		return nil, "", err
	}
	out := []Assignment{}
	for _, k := range records {
		// The index is written with the record; a record an older process
		// changed is checked here and indexed again by Reindex.
		if r, ok := got[k]; ok && r.Assignment != nil && c.Holds(*r.Assignment) {
			out = append(out, *r.Assignment)
		}
	}
	next := ""
	if len(keys) == limit {
		next = strings.TrimPrefix(keys[len(keys)-1], prefix)
	}
	return out, next, nil
}

// Reindex makes a tenant's indexes what its records say, and returns how
// many records it indexed again. A record whose index keys differ from what
// it should be listed under is written again with them, at the version it
// was read, so a write beside this one is never undone; an index key that
// names no record is dropped. In a tenant whose indexes are right it reads
// every index key and every record once and writes nothing.
func (s *Store) Reindex(t string) (int, error) {
	// The index keys are read before the records: a record written after
	// this read is read below with its keys, and compared again at its
	// version before anything is written.
	had := map[string][]string{}
	after := ""
	for {
		keys, records, err := s.listIndex(t, indexPrefix, after, state.MaxList)
		if err != nil {
			return 0, err
		}
		for i, key := range keys {
			had[records[i]] = append(had[records[i]], key)
		}
		if len(keys) < state.MaxList {
			break
		}
		after = keys[len(keys)-1]
	}
	var stale []string
	seen := map[string]bool{}
	for _, prefix := range []string{"assignment:", "handoff:"} {
		for after := ""; ; {
			c, cancel := ctx()
			page, next, err := s.st.List(c, namespace, t, state.Query{Prefix: prefix, After: after, Limit: pageSize})
			cancel()
			if err != nil {
				return 0, err
			}
			for _, rec := range page {
				seen[rec.Key] = true
				r, err := decode(t, rec)
				if err != nil {
					// A malformed record is refused when it is read, and
					// listed nowhere.
					r = record{}
				}
				if !sameKeys(had[rec.Key], indexes(rec.Key, r)) {
					stale = append(stale, rec.Key)
				}
			}
			if next == "" {
				break
			}
			after = next
		}
	}
	n := 0
	for _, k := range stale {
		changed, err := s.indexAgain(t, k, had[k])
		if err != nil {
			return n, err
		}
		if changed {
			n++
		}
	}
	// What names no record: records are never deleted, so only a key whose
	// record is gone, by hand or by a bug, is dropped here.
	b := &batch{}
	for k, keys := range had {
		if seen[k] {
			continue
		}
		for _, key := range keys {
			b.ops = append(b.ops, state.Delete(t, key))
		}
	}
	return n, b.commit(s.st)
}

// indexAgain writes the record at k again with the index keys it should be
// listed under, in place of had, at the version it reads. It reports
// whether it wrote.
func (s *Store) indexAgain(t, k string, had []string) (bool, error) {
	wrote := false
	err := state.Retry(func() error {
		r, v, ok, err := s.get(t, k)
		if errors.Is(err, ErrInvalid) {
			// A malformed record is listed nowhere: its keys are dropped and
			// the record is left as it is.
			b := &batch{}
			for _, key := range had {
				b.ops = append(b.ops, state.Delete(t, key))
			}
			wrote = len(b.ops) > 0
			return b.commit(s.st)
		}
		if err != nil || !ok {
			return err
		}
		if sameKeys(had, indexes(k, r)) {
			return nil
		}
		b := &batch{}
		b.put(t, k, r, v)
		reindex(t, b, k, had, r)
		if err := b.commit(s.st); err != nil {
			return err
		}
		wrote = true
		return nil
	})
	return wrote, err
}

func sameKeys(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for _, k := range a {
		if !slices.Contains(b, k) {
			return false
		}
	}
	return true
}
