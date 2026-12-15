package platform

import (
	"context"
	"errors"
	"time"
)

// ScheduleTerm is one term of the schedule clock as the leader runs it, on a
// time the test sets: each Tick reads the store and fires what is due
// through the platform, as the leader's clock does.
type ScheduleTerm struct {
	run    *clockRun
	ctx    context.Context
	cancel context.CancelFunc
}

// BeginScheduleTerm starts a term of the clock, catching up as far back as
// catchUp.
func (p *Platform) BeginScheduleTerm(now func() time.Time, catchUp time.Duration) *ScheduleTerm {
	clock := newScheduleClock(p.Schedules, p.log, catchUp)
	clock.now = now
	ctx, cancel := context.WithCancel(context.Background())
	return &ScheduleTerm{run: clock.begin(ctx, p.admitTick), ctx: ctx, cancel: cancel}
}

// Tick ticks the clock once, then waits until every lane's connector
// ingests, so the next Tick reaches each.
func (s *ScheduleTerm) Tick() error {
	if err := s.run.tick(s.ctx); err != nil {
		return err
	}
	for start := time.Now(); ; time.Sleep(time.Millisecond) {
		ready := true
		for _, z := range s.run.zones {
			ready = ready && z.conn.Ingesting()
		}
		if ready {
			return nil
		}
		if time.Since(start) > 10*time.Second {
			return errors.New("a lane's connector never began ingesting")
		}
	}
}

// End ends the term, as a leader that stops leading does.
func (s *ScheduleTerm) End() {
	s.cancel()
	s.run.end()
}

// KeepScheduleCursor sets where the clock is in a schedule, at the version
// the schedule's record is at.
func (p *Platform) KeepScheduleCursor(tenant, name string, at time.Time) error {
	_, version, err := p.Schedules.lookup(tenant, name)
	if err != nil {
		return err
	}
	return p.Schedules.keepCursor(tenant, name, scheduleCursor{At: at, Version: version})
}
