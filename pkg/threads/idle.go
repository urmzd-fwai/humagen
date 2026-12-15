package threads

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/urmzd/humagen/pkg/state"
)

// Idle reads one page of a tenant's threads whose records last changed
// before before, the longest unchanged first and the id breaking ties, from
// just after the place after names ("" for the longest unchanged), at most
// limit and at most state.MaxList. next is where the next read starts: the
// place after the last thread read, or after itself when none was. A page
// shorter than limit reached before, or the end. It reads the activity index
// from its far end, so it never reads a thread changed since. An archived or
// deleted thread is listed too: archiving and deleting keep a record's
// place.
func (s *Store) Idle(tenantName string, before time.Time, after string, limit int) (page []Active, next string, err error) {
	limit = max(1, min(limit, state.MaxList))
	from := stamp(before)
	page = []Active{}
	next = after
	for len(page) < limit {
		items, more, err := s.kept.List(tenantName, state.Query{Prefix: keyActivity, After: next, Limit: limit - len(page), Desc: true})
		if err != nil {
			return nil, "", readErr(err)
		}
		for _, it := range items {
			nanos, id, ok := fromActivity(it.Key)
			if ok && nanos >= from {
				return page, next, nil
			}
			next = it.Key
			if !ok {
				continue
			}
			var a activity
			if err := json.Unmarshal(it.Value, &a); err != nil {
				return nil, "", readErr(fmt.Errorf("%q: %w", it.Key, err))
			}
			page = append(page, Active{ID: id, At: time.Unix(0, nanos).UTC(), Project: a.Project, Channel: a.Channel})
		}
		if more == "" {
			break
		}
	}
	return page, next, nil
}
