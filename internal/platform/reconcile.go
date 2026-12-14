package platform

import (
	"context"
	"slices"

	drun "github.com/urmzd/humagen-sdk/durable/run"
)

// runStatuses is a ledger's optional read of many runs' status at once, found
// by type assertion as durable finds a ledger's RunGetter. The reconciler
// asks it about every run the index holds open, so a pass costs one read for
// every reconcileBatch runs, not one read a run. runschema.Ledger offers it
// on Postgres; a ledger without it is asked about each run alone.
type runStatuses interface {
	// RunStatuses returns the status of each of ids the ledger holds, and
	// leaves out a run it does not hold.
	RunStatuses(ctx context.Context, ids []string) (map[string]drun.RunStatus, error)
}

// reconcileBatch is the most open runs one ledger read asks about.
const reconcileBatch = 1000

// settleOpenRuns ends the open runs the ledger says are over, the
// reconciler's fallback for a run whose own final event never came.
//
// A run's final event is the usual way it ends: its terminal status settles
// it from the ledger on whichever process observes it (observeJournalStatus).
// What is left for this pass is a run that ended in the ledger without one,
// such as a run that used up its retries, and a run whose final event came
// before the ledger held its result. So the pass asks the ledger only which
// open runs are over, a batch at a time, and reads in full, with what each
// used, only the runs it names: the few due to be settled. A run still
// working or parked on a question costs one row of one read, however long it
// waits.
func (p *Platform) settleOpenRuns(ctx context.Context) {
	open, err := p.Runs.OpenRuns()
	if err != nil {
		p.log.Error("platform: the runs that have not ended could not all be read", "error", err)
	}
	statuses, batched := p.ledger.(runStatuses)
	for chunk := range slices.Chunk(open, reconcileBatch) {
		if ctx.Err() != nil {
			return
		}
		if !batched {
			for _, r := range chunk {
				p.settleFromLedger(ctx, r.Tenant, r.ID)
			}
			continue
		}
		ids := make([]string, len(chunk))
		for i, r := range chunk {
			ids[i] = r.ID
		}
		got, err := statuses.RunStatuses(ctx, ids)
		if err != nil {
			// As a point read that fails: nothing is settled, and the next
			// pass reads again.
			p.log.Warn("platform: the ledger could not say which open runs are over; the next pass reads again", "runs", len(ids), "error", err)
			continue
		}
		for _, r := range chunk {
			if ledgerOver(got[r.ID]) {
				p.settleFromLedger(ctx, r.Tenant, r.ID)
			}
		}
	}
}

// ledgerOver reports whether a ledger status is one settleFromLedger ends a
// run with. A run the ledger does not hold, or holds as pending, is not over.
func ledgerOver(s drun.RunStatus) bool {
	return s == drun.StatusSucceeded || s == drun.StatusFailed
}
