package platform

import (
	"strings"
	"time"

	"github.com/urmzd/humagen/pkg/runs"
	"github.com/urmzd/humagen/pkg/state"
	"github.com/urmzd/humagen/pkg/threads"
)

// A list of conversations or sessions is ordered by when each was last
// active: the later of when its record last changed and when a run in it
// last changed. The thread store keeps its records in that order by the
// first (threads.Store.Activity), and the run index its conversations by
// the second (runs.Index.ThreadsAfter). A listing reads the two orders a
// page at a time and merges them, newest first, so a page costs about the
// pages of the two orders it reaches down to, not the tenant's every
// conversation. Each conversation is met first at the later of its two
// times, which is its place in the list, and passed over when met again.

// placed is a conversation's place in a list: when it was last active, and
// its id, which breaks ties.
type placed struct {
	id string
	at time.Time
}

// before reports whether a comes ahead of b in a list: later active, or at
// the same moment with the smaller id. Times are compared to the nanosecond
// the orders are kept in.
func (a placed) before(b placed) bool {
	if x, y := a.at.UnixNano(), b.at.UnixNano(); x != y {
		return x > y
	}
	return a.id < b.id
}

// order is one of the two orders, read a page at a time.
type order struct {
	buf   []placed
	after string
	done  bool
	read  func(after string, limit int) ([]placed, string, error)
}

func (o *order) peek(limit int) (placed, bool, error) {
	for len(o.buf) == 0 && !o.done {
		page, next, err := o.read(o.after, limit)
		if err != nil {
			return placed{}, false, err
		}
		o.buf, o.after = page, next
		if next == "" {
			o.done = true
		}
	}
	if len(o.buf) == 0 {
		return placed{}, false, nil
	}
	return o.buf[0], true, nil
}

// byActivity is a tenant's conversations, latest active first, from a place.
type byActivity struct {
	orders [2]*order
	seen   map[string]bool
	// read is how many entries of the two orders were read; most bounds it.
	read, most int
	// last is the last place met, where a list cut short by most goes on.
	last placed
	// page is how many entries one read of an order asks for: as many as
	// the largest batch taken so far.
	page int
}

// conversationsFrom is a tenant's conversations by activity, from just
// after a place ("" from the top), each once. It reads at most
// runs.MaxThreadScan entries of the two orders.
func (p *Platform) conversationsFrom(tenant string, from placed) *byActivity {
	start := func(after func(time.Time, string) string) string {
		if from.id == "" {
			return ""
		}
		return after(from.at, from.id)
	}
	recs := &order{after: start(threads.ActivityAfter), read: func(after string, limit int) ([]placed, string, error) {
		page, next, err := p.Threads.Activity(tenant, after, limit)
		out := make([]placed, len(page))
		for i, a := range page {
			out[i] = placed{id: a.ID, at: a.At}
		}
		return out, next, err
	}}
	kept := &order{after: start(runs.ActivityAfter), read: func(after string, limit int) ([]placed, string, error) {
		page, next, err := p.Runs.ThreadsAfter(tenant, after, limit)
		out := make([]placed, len(page))
		for i, s := range page {
			out[i] = placed{id: s.ID, at: s.UpdatedAt}
		}
		return out, next, err
	}}
	return &byActivity{orders: [2]*order{recs, kept}, seen: map[string]bool{}, most: runs.MaxThreadScan, page: 1}
}

// take returns up to n more conversations, in order. Fewer are returned at
// the end, or once most entries were read (cut reports which).
func (a *byActivity) take(n int) (out []placed, cut bool, err error) {
	// A read of an order asks for as many as the batch takes, up to a full
	// page, so a batch costs about one read of each order.
	a.page = min(max(a.page, n), state.MaxList)
	for len(out) < n {
		if a.read >= a.most {
			return out, true, nil
		}
		var best *order
		var head placed
		for _, o := range a.orders {
			at, ok, err := o.peek(a.page)
			if err != nil {
				return nil, false, err
			}
			if ok && (best == nil || at.before(head)) {
				best, head = o, at
			}
		}
		if best == nil {
			return out, false, nil
		}
		best.buf = best.buf[1:]
		a.read++
		a.last = head
		if a.seen[head.id] {
			continue
		}
		a.seen[head.id] = true
		out = append(out, head)
	}
	return out, false, nil
}

// after reports whether a conversation last active at, with id, is strictly
// after a place a cursor names: active earlier, or at the same moment with
// a later id.
func after(at time.Time, id string, cursorAt int64, cursorID string) bool {
	n := at.UnixNano()
	return n < cursorAt || (n == cursorAt && strings.Compare(id, cursorID) > 0)
}
