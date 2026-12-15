package platform

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"time"

	"github.com/urmzd/humagen-sdk/orchestration/bus"
)

// Folding a workspace's run events across processes.
//
// The observer groups (ObserverGroup and journalMessageObserverGroup) fold
// a tenant's run events into the journal, the run index and what runs
// spend. What must stay in order is one run's events: every record the
// fold writes is a run's own (its index record, by sequence; its journal
// entries, by run and sequence; its usage, by accounting id; its
// questions), and what several runs share (a conversation's and a
// project's counts, the journal's count) is written with versioned writes
// that any number of processes may race on, as the reconciler and a second
// replica already do.
//
// So each group is split into parts by run: a run's events fall in part
// partitionOf(run, n) of n (execution.event_partitions). Each part is a
// consumer group of its own on the bus, with its own cursor and its own
// lease, so each is read by one process at a time and in order, and the
// parts of one tenant spread across processes (event_members.go). With one
// part, the groups keep their names and cursors, and every process joins
// them as before.

// observerGroups are the groups a tenant's run events are folded through.
var observerGroups = []string{ObserverGroup, journalMessageObserverGroup}

// partitionOf is the part of n a run's events fall in: the FNV-1a hash (32
// bits) of the run id, modulo n. A bus that reads one part itself must use
// the same function, so a part keeps its events and its cursor when it does.
func partitionOf(run string, n int) int {
	if n <= 1 {
		return 0
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(run))
	return int(h.Sum32() % uint32(n)) //nolint:gosec // n is between 2 and spec.MaxEventPartitions
}

// partitionGroup is the consumer group of part i of n of group. One part
// is the group itself.
func partitionGroup(group string, i, n int) string {
	if n <= 1 {
		return group
	}
	return fmt.Sprintf("%s/%dof%d", group, i, n)
}

// partitionConsumer joins one part of a consumer group on sub's tenant.
//
// filteredParts does it on any bus: the part's member reads all of its
// tenant's events and passes over the other parts'. A bus that reads one
// part itself, in its query, implements it in place of filteredParts when it
// has the means (see the pull request that brought partitions in).
type partitionConsumer interface {
	consumePart(ctx context.Context, group string, sub bus.Subscription, part, parts int) (bus.GroupStream, error)
}

// filteredParts is a partitionConsumer on any bus.
type filteredParts struct{ b bus.Bus }

// consumePart implements partitionConsumer.
func (f filteredParts) consumePart(ctx context.Context, group string, sub bus.Subscription, part, parts int) (bus.GroupStream, error) {
	name := partitionGroup(group, part, parts)
	s, err := f.b.Consume(ctx, name, sub)
	if err != nil || parts <= 1 {
		return s, err
	}
	return &partStream{GroupStream: s, part: part, parts: parts, floor: f.floor(ctx, group, name, sub.Tenant)}, nil
}

// floor is where a part that has never committed starts: the cursor of the
// group it was split from, so splitting a group does not fold again what
// the group folded. Zero, the oldest event retained, when the bus cannot
// say. Changing the number of parts later starts the new parts from the
// group's own cursor: what lies between is folded again, which the fold
// allows.
func (f filteredParts) floor(ctx context.Context, group, part, tenant string) uint64 {
	g, ok := f.b.(bus.Groups)
	if !ok {
		return 0
	}
	// A subscription that names no type reads only the cursors.
	cursors := bus.Subscription{Tenant: tenant}
	own, err := g.Lag(ctx, part, cursors)
	if err != nil || own.Cursor > 0 {
		return 0
	}
	whole, err := g.Lag(ctx, group, cursors)
	if err != nil {
		return 0
	}
	return whole.Cursor
}

// partStream is one part's view of a group whose member reads every part:
// it passes over the events of the other parts and those at or below its
// floor. A part may go a long time without an event of its own, so it
// commits what it passed over within observeCommitEvery, waiting for an
// event or not: every event before it has been handled, since a group
// stream serves one goroutine that calls Recv again only once it is done
// with the last delivery.
type partStream struct {
	bus.GroupStream
	part, parts int
	floor       uint64
	// passed is the last position passed over, and committed the last
	// committed of them, at last.
	passed, committed uint64
	last              time.Time
}

// Recv implements bus.GroupStream.
func (s *partStream) Recv(ctx context.Context) (bus.Delivery, error) {
	for {
		wait, stop := ctx, context.CancelFunc(func() {})
		if s.passed > s.committed {
			wait, stop = context.WithDeadline(ctx, s.last.Add(observeCommitEvery))
		}
		d, err := s.GroupStream.Recv(wait)
		stop()
		if err != nil {
			if ctx.Err() == nil && wait.Err() != nil {
				// Nothing came while what was passed over waited to be
				// committed.
				if err := s.commitPassed(ctx); err != nil {
					return bus.Delivery{}, err
				}
				continue
			}
			return d, err
		}
		if d.Pos > s.floor && partitionOf(d.Event.Run, s.parts) == s.part {
			return d, nil
		}
		s.passed = d.Pos
		if time.Since(s.last) >= observeCommitEvery {
			if err := s.commitPassed(ctx); err != nil {
				return bus.Delivery{}, err
			}
		}
	}
}

// commitPassed commits the last position passed over. A lost lease ends
// the stream; any other failure is tried again at the next commit.
func (s *partStream) commitPassed(ctx context.Context) error {
	s.last = time.Now()
	err := s.Commit(ctx, s.passed)
	switch {
	case err == nil:
		s.committed = s.passed
	case errors.Is(err, bus.ErrLeaseLost):
		return err
	}
	return nil
}
