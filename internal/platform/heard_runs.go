package platform

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/urmzd/humagen/pkg/runs"
)

// A run heard of before its record.
//
// Invoke accepts a run, which publishes its first event, and then writes its
// record. Until the record is written only the process admitting the run
// knows it (admitting). Another process can hear of the run first: a worker
// claims its turn, or the consumer that delivers its events to a surface
// (egress) or keeps them (observe) runs there. Such a process waits a short
// while for the record, as the event stream does (httpapi's runGate), rather
// than treat the run as one with no client, no origin or no record. It waits
// only for a run the run ledger has accepted, and for each run once: one
// whose record does not appear within recordWaitHeard is not waited for
// again.

// recordWaitHeard bounds how long a process waits for the record of a run it
// heard of before the run was recorded.
const recordWaitHeard = 2 * time.Second

// maxUnrecorded bounds the runs remembered as waited for in vain.
const maxUnrecorded = 1024

// unrecorded are the runs this process waited for and never saw recorded,
// oldest first.
type unrecorded struct {
	mu    sync.Mutex
	seen  map[string]bool
	order []string
}

func (u *unrecorded) has(tenant, run string) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.seen[tenant+"\x00"+run]
}

func (u *unrecorded) add(tenant, run string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	k := tenant + "\x00" + run
	if u.seen[k] {
		return
	}
	if u.seen == nil {
		u.seen = map[string]bool{}
	}
	if len(u.order) >= maxUnrecorded {
		delete(u.seen, u.order[0])
		u.order = u.order[1:]
	}
	u.seen[k] = true
	u.order = append(u.order, k)
}

// recordHeard is a run's record, read as Runs.Get reads it, and waited for
// when the run ledger has accepted the run and its record is not written yet.
// The caller has checked admitting: a run this process is admitting is
// recorded under its admission, not here.
func (p *Platform) recordHeard(tenant, runID string) (runs.Run, error) {
	run, err := p.Runs.Get(tenant, runID)
	if !errors.Is(err, runs.ErrNotFound) || tenant == "" || runID == "" || p.ledger == nil || p.heard.has(tenant, runID) {
		return run, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), recordWaitHeard)
	defer cancel()
	if _, lerr := p.ledger.GetRun(ctx, runID); lerr != nil {
		// Not a run the runtime accepted, or one that cannot be told:
		// there is no record to wait for.
		return run, err
	}
	tick := time.NewTicker(runRecordPoll)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			if run, err = p.Runs.Get(tenant, runID); errors.Is(err, runs.ErrNotFound) {
				p.heard.add(tenant, runID)
				p.logger().Warn("platform: a run the runtime accepted has no record yet; it is not waited for again", "tenant", tenant, "run", runID)
			}
			return run, err
		case <-tick.C:
			if run, err = p.Runs.Get(tenant, runID); !errors.Is(err, runs.ErrNotFound) {
				return run, err
			}
		}
	}
}

// logger is the platform's log, or one that discards for a platform built
// without one, as some tests build it.
func (p *Platform) logger() *slog.Logger {
	if p.log == nil {
		return slog.New(slog.DiscardHandler)
	}
	return p.log
}
