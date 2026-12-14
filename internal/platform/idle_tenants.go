package platform

import (
	"context"
	"errors"
	"time"

	"github.com/urmzd/humagen-sdk/orchestration/bus"
	"github.com/urmzd/humagen-sdk/orchestration/egress"
)

// Idle tenants.
//
// A process watches a tenant from its first run, and a watched tenant holds
// the observer's parts, egress and the system event groups: a reader, or a
// member waiting for a lease, on the bus for each, in every process that
// watches it. A workspace nobody has used for a while would hold them for
// nothing, for as long as the process lives. So each process stops watching
// a tenant whose events have not moved for idleAfter and that has no run
// unfinished.
//
// Nothing is missed: each group keeps its cursor on the bus, and the tenant
// is watched again by its next run, by a system event published for it
// (publishWith), by another process's watch notice (observers.announce) or
// by the unfinished-run scan. Its groups then read on from their cursors,
// within what the bus keeps (a day on Postgres).

// Timing of the idle check. Tests shorten them.
var (
	// idleScan is how often a process looks for idle tenants.
	idleScan = time.Minute
	// idleAfter is how long a tenant's events stay still before it is
	// idle.
	idleAfter = 10 * time.Minute
)

// unwatchIdle stops watching idle tenants until ctx ends. A tenant's
// events have moved when its newest position on the bus has, which every
// process reads alike, so the processes agree on what is idle.
func (p *Platform) unwatchIdle(ctx context.Context) error {
	g, ok := p.broker.(bus.Groups)
	if !ok {
		return nil
	}
	type still struct {
		top   uint64
		since time.Time
	}
	tops := map[string]still{}
	tick := time.NewTicker(idleScan)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
		busy := map[string]bool{}
		for _, run := range p.Runs.Unfinished() {
			busy[run.Tenant] = true
		}
		now := p.now()
		watched := map[string]bool{}
		for _, tenant := range p.watched() {
			watched[tenant] = true
			// A subscription that names no type reads only the positions.
			lag, err := g.Lag(ctx, ObserverGroup, bus.Subscription{Tenant: tenant})
			if err != nil {
				if ctx.Err() != nil {
					return nil
				}
				p.log.Warn("platform: whether a tenant is idle could not be read", "tenant", tenant, "error", err)
				continue
			}
			s, seen := tops[tenant]
			if !seen || s.top != lag.Top || busy[tenant] {
				tops[tenant] = still{lag.Top, now}
				continue
			}
			if now.Sub(s.since) >= idleAfter {
				p.unwatch(tenant)
				delete(tops, tenant)
				p.log.Info("platform: stopped watching an idle tenant", "tenant", tenant, "still_for", now.Sub(s.since).Round(time.Second))
			}
		}
		for tenant := range tops {
			if !watched[tenant] {
				delete(tops, tenant)
			}
		}
	}
}

// deliverTenant runs egress for tenant until ctx ends. A tenant watched
// again soon after it went idle may find its last delivery still winding
// down, which egress refuses to run beside; it waits for it.
func (p *Platform) deliverTenant(ctx context.Context, tenant string) error {
	for {
		err := p.deliver.Run(ctx, tenant)
		if !errors.Is(err, egress.ErrRunning) {
			return err
		}
		t := time.NewTimer(50 * time.Millisecond)
		select {
		case <-ctx.Done():
			t.Stop()
			return nil
		case <-t.C:
		}
	}
}
