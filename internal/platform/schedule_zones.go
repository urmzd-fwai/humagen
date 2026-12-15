package platform

import (
	"fmt"
	"strings"
	"time"

	"github.com/urmzd/humagen-sdk/orchestration/connectors/cron"
)

// A schedule's time zone is the IANA name its expression is read in
// (About.Timezone), such as America/Vancouver, so "0 9 * * 1-5" fires at
// 09:00 on weekdays where its people are. Empty is UTC, as every schedule
// kept before zones were reads. A schedule made through the API takes the
// zone it names, else the one its creator saved in their preferences, else
// UTC (ScheduleZone). The clock reads each schedule in its own zone
// (scheduleClock), and so do the next fires a view shows (UpcomingIn).
//
// In a zone with daylight saving an occurrence in the hour skipped forward
// does not happen that day, and one in the hour that repeats happens once:
// the cron connector's own rule.

// maxScheduleZone bounds a zone's name, as a person's own zone is bounded.
const maxScheduleZone = 128

// checkZone refuses a zone that is not an IANA name this server reads. Empty
// is UTC. "Local", the server's own zone, is no zone a person means.
func checkZone(zone string) error {
	switch {
	case zone == "":
		return nil
	case len(zone) > maxScheduleZone || zone == "Local" || strings.TrimSpace(zone) != zone:
		return fmt.Errorf("%w: a time zone is an IANA name of at most %d bytes, such as America/Vancouver", ErrScheduleInvalid, maxScheduleZone)
	}
	if _, err := time.LoadLocation(zone); err != nil {
		return fmt.Errorf("%w: %q is not a time zone: name one such as America/Vancouver", ErrScheduleInvalid, zone)
	}
	return nil
}

// ZoneName is the name of the zone a schedule is read in: its own, or UTC.
func ZoneName(zone string) string {
	if zone == "" {
		return "UTC"
	}
	return zone
}

// scheduleLocation is the zone a schedule is read in. A name this server
// cannot read, which a check on another server let through, is UTC.
func scheduleLocation(zone string) *time.Location {
	if zone == "" || zone == "UTC" {
		return time.UTC
	}
	loc, err := time.LoadLocation(zone)
	if err != nil {
		return time.UTC
	}
	return loc
}

// UpcomingIn returns the next n times an expression fires after a time, read
// in a time zone (an IANA name; empty is UTC), in UTC.
func UpcomingIn(expression, zone string, after time.Time, n int) []time.Time {
	spec, err := cron.Parse(expression)
	if err != nil {
		return nil
	}
	out := make([]time.Time, 0, n)
	t := after.In(scheduleLocation(zone))
	for range n {
		next, ok := spec.Next(t)
		if !ok {
			break
		}
		out = append(out, next.UTC())
		t = next
	}
	return out
}

// dueSchedule is a schedule the clock is shown, the zone it is read in, the
// version of its record, and where the clock last was in it, if kept.
type dueSchedule struct {
	cron.Schedule
	Zone    string
	Version int64
	Cursor  *scheduleCursor
}

// due is every tenant's schedules the clock is shown now, each with the name
// of its zone (ZoneName): Schedules says which are shown, and reads through
// it.
func (s *Schedules) due() ([]dueSchedule, error) {
	now := time.Now()
	s.mu.Lock()
	since := s.read
	s.mu.Unlock()
	var out []dueSchedule
	err := s.tenants.Each(func(tenant string) error {
		all, cursors, err := s.scan(tenant)
		if err != nil {
			return err
		}
		for _, r := range all {
			if !r.Paused && r.EditedAt.Before(since) {
				d := dueSchedule{Schedule: r.Schedule, Zone: ZoneName(r.About.Timezone), Version: r.version}
				if c, ok := cursors[r.Schedule.Name]; ok {
					d.Cursor = &c
				}
				out = append(out, d)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.read = now
	s.mu.Unlock()
	return out, nil
}

// ScheduleZone is the zone a schedule a person makes is read in: zone when
// they name one, else the zone they saved in their preferences, else UTC. A
// zone that is not one is refused (ErrScheduleInvalid).
func (p *Platform) ScheduleZone(tenant, person, zone string) (string, error) {
	if zone != "" {
		return zone, checkZone(zone)
	}
	// A zone saved before it was checked as strictly as a schedule's is
	// read as UTC rather than refusing every schedule. ("Local" already
	// reads as UTC in preferences, so the question and quiet hours agree.)
	saved := p.personTimezone(tenant, person)
	if checkZone(saved) != nil {
		return "", nil
	}
	return saved, nil
}
