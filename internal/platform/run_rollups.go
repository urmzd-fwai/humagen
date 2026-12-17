package platform

import (
	"context"
	"time"
)

// The run index's rollups are kept a bounded step at a time: a step reads
// one page of runs, compatibility repairs, or old rollup records and writes
// when that page changes stored state.
const (
	// rollupSteps is how many steps one pass takes, across tenants.
	rollupSteps = 20
	// rollupEvery is how long the leader waits between passes once no
	// backfill has steps left, and rollupBusy between passes while one has.
	rollupEvery = time.Minute
	rollupBusy  = time.Second
)

// keepRunRollups counts, in the run index's rollups, the runs each tenant
// had before them, repairs changes from older releases, and drops rollups
// past their horizon (runs.KeepRollups).
// It runs on the leader. Until a tenant's runs are all counted, its alert
// windows, an agent's latest run and a schedule's runs are read run by run,
// as before.
func (p *Platform) keepRunRollups(ctx context.Context) error {
	for {
		wait := rollupEvery
		more, err := p.Runs.KeepRollups(rollupSteps)
		switch {
		case err != nil && ctx.Err() == nil:
			p.log.Warn("platform: run rollups will retry", "error", err)
		case more:
			wait = rollupBusy
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(wait):
		}
	}
}
