package runs

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/urmzd/humagen/pkg/state"
)

// ActivityAfter is the place in the index's order of conversations by
// activity just after a conversation last active at.
func ActivityAfter(at time.Time, thread string) string { return activityKey(at, thread) }

// ThreadsAfter reads one page of a tenant's conversations, most recently
// active first and the id breaking ties, from just after the place after
// names ("" for the top), at most limit and at most state.MaxList. next is
// where the page after it starts, "" at the end. A conversation no run is
// in yet is not in the order.
func (x *Index) ThreadsAfter(tenant, after string, limit int) (page []ThreadSummary, next string, err error) {
	recs, next, err := x.page(tenant, state.Query{Prefix: "u:", After: after, Limit: max(1, min(limit, state.MaxList))})
	if err != nil {
		return nil, "", err
	}
	page = make([]ThreadSummary, 0, len(recs))
	for _, rec := range recs {
		var s storedThread
		if err := json.Unmarshal(rec.Value, &s); err != nil {
			return nil, "", fmt.Errorf("runs: %q: %w", rec.Key, err)
		}
		page = append(page, s.summary())
	}
	return page, next, nil
}

// Newest reads a tenant's runs from the newest, a page of at most page runs
// a statement, and gives each page to keep, which returns the runs of it to
// keep. It stops once limit are kept or most runs were read, and returns
// them in order, newest first. keep may read what it needs for a whole page
// at once.
func (x *Index) Newest(tenant string, limit, page, most int, keep func([]Run) []Run) ([]Run, error) {
	page = min(max(page, 1), state.MaxList)
	most = min(max(most, 1), MaxScan)
	var out []Run
	after, seen := "", 0
	for seen < most && len(out) < limit {
		recs, next, err := x.page(tenant, state.Query{Prefix: "o:", After: after, Limit: min(page, most-seen), Desc: true})
		if err != nil {
			return nil, err
		}
		batch := make([]Run, 0, len(recs))
		for _, rec := range recs {
			seen++
			var s storedRun
			if err := json.Unmarshal(rec.Value, &s); err != nil {
				return nil, fmt.Errorf("runs: %q: %w", rec.Key, err)
			}
			r, err := s.run()
			if err != nil {
				return nil, err
			}
			batch = append(batch, citationSnapshot(r))
		}
		for _, r := range keep(batch) {
			if len(out) == limit {
				break
			}
			out = append(out, r)
		}
		if next == "" {
			break
		}
		after = next
	}
	return out, nil
}
