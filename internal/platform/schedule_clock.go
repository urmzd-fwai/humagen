package platform

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/urmzd/humagen-sdk/orchestration/connector"
	"github.com/urmzd/humagen-sdk/orchestration/connectors/cron"
)

// scheduleClock is the trigger that fires schedules, each in its own time
// zone. The SDK's cron connector reads every expression in one zone, so the
// clock keeps one connector for each zone its schedules name and drives them
// all from one read of the store a tick (Schedules.due). It composes the
// connector rather than doing its arithmetic again: an occurrence's id, the
// catch-up bound per tick and the order of firing are the connector's own.
//
// It is registered under the connector's name, so it runs where the
// connector ran: once a deployment, on the leader. A zone's connector is made
// when a schedule first names the zone and dropped once none does, and one
// Ingest's connectors end with it. So a schedule that moves to another zone
// is seen there for the first time and starts from now, as an edited one
// does.
//
// A new term of leadership starts each schedule where the last term left it
// (scheduleCursor), so the occurrences that fell due while no process led,
// during a handover or a restart, fire once each, from no further back than
// catchUp. The connector starts a schedule it reads for the first time at
// the instant it reads, so a schedule owed an occurrence is first shown to a
// connector of its zone whose first read is where the schedule starts: a
// catch-up lane, which the schedule stays in for the term. After each tick
// the clock keeps each cursor that moved. A tick's publish returns once the
// platform accepted the tick, so a cursor is kept only past occurrences that
// started their runs, and one fired again joins the run it started.
type scheduleClock struct {
	store    *Schedules
	log      *slog.Logger
	interval time.Duration
	// catchUp is how far back a term fires the occurrences a schedule
	// missed before it began (Config.ScheduleCatchUp). Zero fires none.
	catchUp time.Duration
	// now is the time the connectors read, the test's own in a test.
	now func() time.Time

	mu        sync.Mutex
	ingesting bool
}

var _ connector.Trigger = (*scheduleClock)(nil)

func newScheduleClock(store *Schedules, log *slog.Logger, catchUp time.Duration) *scheduleClock {
	if log == nil {
		log = slog.Default()
	}
	return &scheduleClock{store: store, log: log, interval: cron.DefaultInterval, catchUp: max(catchUp, 0), now: time.Now}
}

// Name is the cron connector's: the clock is the trigger of cron://.
func (c *scheduleClock) Name() string { return cron.Name }

// Ingest fires schedules until ctx ends, and then answers ctx's error, as the
// connector's own Ingest does. One Ingest runs at a time.
func (c *scheduleClock) Ingest(ctx context.Context, publish connector.Publish) error {
	if publish == nil {
		return errors.New("platform: schedule clock: Ingest needs a publish function")
	}
	c.mu.Lock()
	if c.ingesting {
		c.mu.Unlock()
		return errors.New("platform: schedule clock: already ingesting")
	}
	c.ingesting = true
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		c.ingesting = false
		c.mu.Unlock()
	}()

	run := c.begin(ctx, publish)
	defer run.end()
	tick := time.NewTicker(c.interval)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
			// A broken schedule or a store that cannot be read now must not
			// stop the others, and the next tick is a second away.
			if err := run.tick(ctx); err != nil && ctx.Err() == nil {
				c.log.Error("platform: schedule clock: tick failed", "error", err)
			}
		}
	}
}

// clockRun is one Ingest's connectors, one for each lane: a zone's own, and
// a catch-up lane for each zone and start a schedule was owed from.
type clockRun struct {
	clock   *scheduleClock
	ctx     context.Context
	publish connector.Publish
	// zones is each lane's connector, by lane: the zone's name, or for a
	// catch-up lane the zone and the start its connector first reads.
	zones map[string]*clockZone
	// lanes is the lane each schedule shown is in, by schedule name.
	lanes map[string]string
	// seen is the cursor each schedule shown was last seen at, and kept.
	seen map[string]scheduleCursor
	wg   sync.WaitGroup
}

// clockZone is one lane's connector and the schedules it is shown this tick.
// It is the connector's store: the connector reads it inside Tick, on the
// goroutine that ticks it.
type clockZone struct {
	conn   *cron.Connector
	zone   string
	shown  []cron.Schedule
	cancel context.CancelFunc
	// start, until the connector's first tick, is the instant the connector
	// reads in place of the clock's: where a catch-up lane's schedules
	// start. Zero for a zone's own lane.
	start time.Time
}

func (z *clockZone) Schedules(context.Context) ([]cron.Schedule, error) { return z.shown, nil }

func (c *scheduleClock) begin(ctx context.Context, publish connector.Publish) *clockRun {
	return &clockRun{clock: c, ctx: ctx, publish: publish, zones: map[string]*clockZone{}, lanes: map[string]string{}, seen: map[string]scheduleCursor{}}
}

// end stops every lane's connector and waits for it.
func (r *clockRun) end() {
	for lane, z := range r.zones {
		z.cancel()
		delete(r.zones, lane)
	}
	r.wg.Wait()
}

// tick reads the store once and ticks each lane's connector with that
// lane's schedules, then keeps the cursors that moved. A lane whose
// connector is not ingesting yet is ticked from the next tick on: the first
// tick that shows it a schedule only notes where the schedule starts.
func (r *clockRun) tick(ctx context.Context) error {
	due, err := r.clock.store.due()
	if err != nil {
		return fmt.Errorf("platform: schedule clock: read schedules: %w", err)
	}
	now := r.clock.now()
	byLane := map[string][]dueSchedule{}
	for _, d := range due {
		lane, ok := r.lanes[d.Name]
		if z := r.zones[lane]; !ok || z == nil || z.zone != d.Zone {
			lane = r.laneOf(d, now)
		}
		byLane[lane] = append(byLane[lane], d)
	}
	// A schedule not shown is forgotten, as its connector forgets it: shown
	// again, it is read for the first time.
	lanes := make(map[string]string, len(due))
	for lane, shown := range byLane {
		for _, d := range shown {
			lanes[d.Name] = lane
		}
	}
	r.lanes = lanes
	for name := range r.seen {
		if _, ok := lanes[name]; !ok {
			delete(r.seen, name)
		}
	}
	for lane, z := range r.zones {
		if _, named := byLane[lane]; !named {
			z.cancel()
			delete(r.zones, lane)
		}
	}
	var errs []error
	for lane, shown := range byLane {
		z := r.zones[lane]
		if z == nil {
			if z, err = r.open(lane, shown); err != nil {
				errs = append(errs, err)
				continue
			}
		}
		z.shown = make([]cron.Schedule, len(shown))
		for i, d := range shown {
			z.shown[i] = d.Schedule
		}
		if !z.conn.Ingesting() {
			continue
		}
		err := z.conn.Tick(ctx)
		z.start = time.Time{}
		if err != nil {
			errs = append(errs, err)
		}
		r.keep(z, shown)
	}
	return errors.Join(errs...)
}

// laneOf is the lane of a schedule the clock is not showing yet: a catch-up
// lane when the schedule is owed an occurrence (catchUpFrom), else its
// zone's own.
func (r *clockRun) laneOf(d dueSchedule, now time.Time) string {
	start, owed := r.catchUpFrom(d, now)
	if !owed {
		return d.Zone
	}
	return d.Zone + "@" + strconv.FormatInt(start.Unix(), 10)
}

// catchUpFrom is where a schedule starts when it was owed an occurrence
// before this term read it: its cursor, when the cursor names the
// schedule's record as it is now, or catchUp ago when that is later. It is
// owed when an occurrence falls after that start and by now.
func (r *clockRun) catchUpFrom(d dueSchedule, now time.Time) (time.Time, bool) {
	c := d.Cursor
	if r.clock.catchUp <= 0 || c == nil || c.Version != d.Version {
		return time.Time{}, false
	}
	start := c.At
	if floor := now.Add(-r.clock.catchUp); start.Before(floor) {
		start = floor
	}
	// An occurrence is a whole minute and the first one after a start is
	// the first after its minute, so schedules owed from one minute share a
	// lane.
	start = start.Truncate(time.Minute)
	spec, err := cron.Parse(d.Expression)
	if err != nil {
		return time.Time{}, false
	}
	next, ok := spec.Next(start.In(scheduleLocation(d.Zone)))
	if !ok || next.After(now) {
		return time.Time{}, false
	}
	return start, true
}

// keep writes each cursor of the lane's connector that moved since it was
// last seen, so a new term starts each schedule from it. A schedule seen for
// the first time this term at the version its kept cursor names keeps that
// cursor, so a handover does not write every schedule again: it fired
// nothing yet, and an occurrence it missed since that cursor put it in a
// catch-up lane. A cursor that cannot be written is tried again next tick.
// Without catch-up nothing is kept: no term reads it. A cursor kept before
// catch-up was turned off is older than every occurrence fired since, and
// one fired again joins the run it started.
func (r *clockRun) keep(z *clockZone, shown []dueSchedule) {
	if r.clock.catchUp <= 0 {
		return
	}
	for _, d := range shown {
		at, ok := z.conn.Cursor(d.Name)
		if !ok {
			continue
		}
		next := scheduleCursor{At: at.UTC(), Version: d.Version}
		last, seen := r.seen[d.Name]
		switch {
		case seen && last.Version == next.Version && last.At.Equal(next.At):
			continue
		case !seen && d.Cursor != nil && d.Cursor.Version == d.Version:
			r.seen[d.Name] = next
			continue
		}
		if err := r.clock.store.keepCursor(d.Tenant, d.Name, next); err != nil {
			r.clock.log.Warn("platform: schedule clock: where the clock is in a schedule was not kept; a new leader may start it from when it reads it", "schedule", d.Name, "error", err)
			continue
		}
		r.seen[d.Name] = next
	}
}

// open starts a lane's connector. A zone this server cannot read, which a
// check on another server let through, is read as UTC and said so.
func (r *clockRun) open(lane string, shown []dueSchedule) (*clockZone, error) {
	zone := shown[0].Zone
	loc, err := time.LoadLocation(zone)
	if err != nil {
		r.clock.log.Error("platform: schedule clock: this server cannot read a time zone, so its schedules run in UTC", "zone", zone, "error", err)
		loc = time.UTC
	}
	z := &clockZone{zone: zone}
	if _, at, caught := strings.Cut(lane, "@"); caught {
		unix, err := strconv.ParseInt(at, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("platform: schedule clock: lane %q: %w", lane, err)
		}
		z.start = time.Unix(unix, 0).UTC()
		r.clock.log.Info("platform: schedule clock: firing what schedules missed while no process led", "zone", zone, "from", z.start.Format(time.RFC3339), "schedules", len(shown))
	}
	now := func() time.Time {
		if !z.start.IsZero() {
			return z.start
		}
		return r.clock.now()
	}
	conn, err := cron.New(cron.Config{Store: z, Interval: -1, Location: loc, Now: now, Log: r.clock.log})
	if err != nil {
		return nil, fmt.Errorf("platform: schedule clock: %s: %w", zone, err)
	}
	ctx, cancel := context.WithCancel(r.ctx)
	z.conn, z.cancel = conn, cancel
	r.wg.Go(func() {
		// Ingest ends with its context's error when the lane is dropped or
		// the clock stops; with no interval it only holds the channel the
		// ticks it is driven through are sent on.
		_ = conn.Ingest(ctx, r.publish)
	})
	r.zones[lane] = z
	return z, nil
}
