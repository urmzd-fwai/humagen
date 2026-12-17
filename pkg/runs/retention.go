package runs

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/urmzd/humagen/pkg/state"
)

// ErrInFlight refuses to forget a conversation that has a run in flight.
var ErrInFlight = errors.New("runs: a run in the conversation has not ended")

// IdleThreads reads one page of a tenant's conversations whose latest run
// changed before before, the longest idle first and the id breaking ties,
// from just after the place after names ("" for the longest idle), at most
// limit and at most state.MaxList. next is where the next read starts: the
// place after the last conversation read, or after itself when none was. A
// page shorter than limit reached before, or the end. It reads the index of
// conversations by activity from its far end, so it never reads one active
// since.
func (x *Index) IdleThreads(tenant string, before time.Time, after string, limit int) (page []ThreadSummary, next string, err error) {
	limit = max(1, min(limit, state.MaxList))
	page = []ThreadSummary{}
	next = after
	for len(page) < limit {
		recs, more, err := x.page(tenant, state.Query{Prefix: "u:", After: next, Limit: limit - len(page), Desc: true})
		if err != nil {
			return nil, "", err
		}
		for _, rec := range recs {
			var s storedThread
			if err := json.Unmarshal(rec.Value, &s); err != nil {
				return nil, "", fmt.Errorf("runs: %q: %w", rec.Key, err)
			}
			if !s.UpdatedAt.Before(before) {
				return page, next, nil
			}
			page = append(page, s.summary())
			next = rec.Key
		}
		if more == "" {
			break
		}
	}
	return page, next, nil
}

// Forget removes a conversation's runs from the index, and the conversation
// with them: each run's record, its number, its place in its call tree and
// in the conversation's turns, and a completion it still waited on; then the
// conversation's summary, its place in the order by activity, and its count
// in its project. It returns how many runs it removed. A conversation with a
// run in flight is refused (ErrInFlight), and one the index holds no run of
// changes nothing.
//
// It finds the runs as Refile does: each turn of the conversation and the
// runs in its call tree that are in the conversation. A conversation that
// gains a run while it is read is read again, and refused when that run is
// in flight. The head's counters are kept: a run's number is never issued
// twice.
func (x *Index) Forget(tenant, thread string) (int, error) {
	if tenant == "" || thread == "" {
		return 0, fmt.Errorf("runs: forget names a tenant and a conversation")
	}
	var gone []string
	err := x.do(tenant, func(t *txn) error {
		gone = gone[:0]
		s, err := t.thread(thread)
		if err != nil {
			return err
		}
		version := t.threads[thread].version
		if version == 0 || s.Runs == 0 {
			return errSkip
		}
		if s.Active > 0 {
			return ErrInFlight
		}
		turns, err := x.keys(tenant, turnPrefix(thread), MaxTree)
		if err != nil {
			return err
		}
		roots, seen := map[string]bool{}, map[string]bool{}
		var members []*Run
		for _, k := range turns {
			r, _, err := x.at(tenant, seqOf(k))
			if err != nil {
				return err
			}
			// A turn whose record is gone leaves its key behind: remove it.
			t.del(k)
			if r == nil || roots[r.Root] {
				continue
			}
			roots[r.Root] = true
			tree, err := x.under(tenant, treePrefix(r.Root), MaxTree)
			if err != nil {
				return err
			}
			for _, c := range tree {
				if c.Thread == thread && !seen[c.ID] {
					seen[c.ID] = true
					members = append(members, c)
				}
			}
		}
		for _, r := range members {
			if !r.Status.Terminal() {
				return ErrInFlight
			}
			t.del(agentKey(r.Agent, r.seq))
			if r.Schedule != "" {
				t.del(scheduleKey(r.Schedule, r.seq))
			}
			t.del(ptrKey(r.ID))
			t.del(recKey(r.seq))
			t.del(treeKey(r.Root, r.seq))
			t.del(turnKey(thread, r.seq))
			t.del(activeKey(r.seq))
			t.del(completionKey(r.seq))
			t.del(rollupRepairKey(r.seq))
			gone = append(gone, r.ID)
		}
		// Remove contributions from the same buckets used by alert windows.
		ops, err := x.recount(tenant, members, nil, true)
		if err != nil {
			return err
		}
		t.ops = append(t.ops, ops...)
		if s.Origin == OriginSystem && s.Opened > 0 {
			t.del(systemKey(s.Opened, thread))
		}
		// The conversation goes at the version read: a run recorded in it
		// meanwhile makes the write conflict, and the read is made again.
		t.threads[thread].changed = false
		t.ops = append(t.ops, state.DeleteAt(tenant, threadKey(thread), version), state.Delete(tenant, activityKey(s.UpdatedAt, thread)))
		n, err := t.project(s.Project)
		if err != nil {
			return err
		}
		n.Threads = max(0, n.Threads-1)
		t.projectChanged(s.Project)
		return nil
	})
	if err != nil {
		return 0, err
	}
	for _, id := range gone {
		x.seqs.Delete(tenant + "\x00" + id)
	}
	return len(gone), nil
}
