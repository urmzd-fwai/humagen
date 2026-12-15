package platform

import (
	"context"
	"maps"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/urmzd/humagen-sdk/orchestration/connectors/cron"
	"github.com/urmzd/humagen-sdk/orchestration/event"

	"github.com/urmzd/humagen/pkg/prefs"
	"github.com/urmzd/humagen/pkg/state"
	"github.com/urmzd/humagen/pkg/state/statetest"
)

// clockRig is the schedule clock on a time the test moves, driven one tick
// at a time, with what it published.
type clockRig struct {
	t         *testing.T
	run       *clockRun
	ctx       context.Context
	stop      func()
	mu        sync.Mutex
	now       time.Time
	published chan event.Envelope
}

func newClockRig(t *testing.T, store *Schedules, at time.Time) *clockRig {
	t.Helper()
	return newClockTerm(t, store, at, 0)
}

// newClockTerm is one term of leadership: the clock as a new leader starts
// it, catching up as far back as catchUp.
func newClockTerm(t *testing.T, store *Schedules, at time.Time, catchUp time.Duration) *clockRig {
	t.Helper()
	tc := &clockRig{t: t, now: at, published: make(chan event.Envelope, 64)}
	clock := newScheduleClock(store, nil, catchUp)
	clock.now = func() time.Time {
		tc.mu.Lock()
		defer tc.mu.Unlock()
		return tc.now
	}
	ctx, cancel := context.WithCancel(t.Context())
	tc.ctx = ctx
	tc.run = clock.begin(ctx, func(_ context.Context, e event.Envelope) error {
		tc.published <- e
		return nil
	})
	var once sync.Once
	tc.stop = func() {
		once.Do(func() {
			cancel()
			tc.run.end()
		})
	}
	t.Cleanup(tc.stop)
	return tc
}

// end ends the term, as a leader that stops leading does.
func (tc *clockRig) end() { tc.stop() }

// fired moves the clock to a time and ticks, and answers every occurrence
// published, by schedule, in the order published.
func (tc *clockRig) fired(now time.Time) map[string][]time.Time {
	tc.t.Helper()
	tc.mu.Lock()
	tc.now = now
	tc.mu.Unlock()
	tc.tick()
	out := map[string][]time.Time{}
	for {
		select {
		case e := <-tc.published:
			tick, ok := e.Data.(event.CronTick)
			if !ok {
				tc.t.Fatalf("the clock published %T", e.Data)
			}
			if e.ID != cron.OccurrenceID(tick.Schedule, tick.Occurrence) {
				tc.t.Fatalf("the tick of %s at %s is %q", tick.Schedule, tick.Occurrence, e.ID)
			}
			out[tick.Schedule] = append(out[tick.Schedule], tick.Occurrence)
		default:
			return out
		}
	}
}

// settle ticks until every zone the schedules name has a connector that
// ingests, then once more, which notes where each new schedule starts.
func (tc *clockRig) settle() {
	tc.t.Helper()
	tc.tick()
	for start := time.Now(); ; time.Sleep(time.Millisecond) {
		ready := true
		for _, z := range tc.run.zones {
			ready = ready && z.conn.Ingesting()
		}
		if ready {
			break
		}
		if time.Since(start) > 10*time.Second {
			tc.t.Fatal("a zone's connector never began ingesting")
		}
	}
	tc.tick()
}

func (tc *clockRig) tick() {
	tc.t.Helper()
	if err := tc.run.tick(tc.ctx); err != nil {
		tc.t.Fatal(err)
	}
}

// at moves the clock to a time and ticks, and answers each schedule's
// occurrence published, by schedule.
func (tc *clockRig) at(now time.Time) map[string]time.Time {
	tc.t.Helper()
	tc.mu.Lock()
	tc.now = now
	tc.mu.Unlock()
	tc.tick()
	out := map[string]time.Time{}
	for {
		select {
		case e := <-tc.published:
			tick, ok := e.Data.(event.CronTick)
			if !ok {
				tc.t.Fatalf("the clock published %T", e.Data)
			}
			if _, twice := out[tick.Schedule]; twice {
				tc.t.Fatalf("%s fired twice by %s", tick.Schedule, now)
			}
			out[tick.Schedule] = tick.Occurrence
		default:
			return out
		}
	}
}

// A schedule fires at its own zone's hour, and a schedule kept before zones
// still fires at 09:00 UTC. One moved to another zone is read there from the
// edit on. Each zone's 09:00 is read from the zone database the server has,
// so the test holds whatever a government decides about its clocks.
func TestTheClockFiresEachScheduleInItsOwnZone(t *testing.T) {
	store, err := OpenSchedules(nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, zone := range map[string]string{"brief-utc": "", "brief-vancouver": "America/Vancouver"} {
		sc := cron.Schedule{Name: name, Expression: "0 9 * * *", Agent: "lead", Text: "Brief", Tenant: "acme"}
		if err := store.Add(sc, About{Timezone: zone}); err != nil {
			t.Fatal(err)
		}
	}
	nineIn := func(zone string, d int) time.Time {
		loc, err := time.LoadLocation(zone)
		if err != nil {
			t.Fatal(err)
		}
		return time.Date(2026, 12, d, 9, 0, 0, 0, loc).UTC()
	}
	utc, vancouver := nineIn("UTC", 14), nineIn("America/Vancouver", 14)
	tc := newClockRig(t, store, utc.Add(-time.Hour))
	tc.settle()
	if got := len(tc.run.zones); got != 2 {
		t.Fatalf("the clock runs %d zones, want UTC and Vancouver", got)
	}

	if got := tc.at(utc.Add(30 * time.Minute)); len(got) != 1 || !got["brief-utc"].Equal(utc) {
		t.Fatalf("at 09:30 UTC the clock fired %v, want brief-utc at 09:00 UTC alone", got)
	}
	if got := tc.at(vancouver.Add(30 * time.Minute)); len(got) != 1 || !got["brief-vancouver"].Equal(vancouver) {
		t.Fatalf("at 09:30 in Vancouver the clock fired %v, want brief-vancouver at %s", got, vancouver)
	}

	sc, err := store.Entry("acme", "brief-vancouver")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Replace(sc.Schedule, About{UpdatedBy: "ada", UpdatedAt: vancouver, Timezone: "Asia/Tokyo"}); err != nil {
		t.Fatal(err)
	}
	// The edit is left out of one read, which drops Vancouver, and then
	// read in Tokyo, whose 09:00 on the 15th falls before 09:00 UTC.
	tc.tick()
	tc.settle()
	if _, ok := tc.run.zones["America/Vancouver"]; ok {
		t.Fatal("a zone no schedule names still has a connector")
	}
	tokyo := nineIn("Asia/Tokyo", 15)
	if got := tc.at(tokyo.Add(30 * time.Minute)); len(got) != 1 || !got["brief-vancouver"].Equal(tokyo) {
		t.Fatalf("at 09:30 in Tokyo the clock fired %v, want the moved schedule at %s", got, tokyo)
	}
	if got := tc.at(nineIn("America/Vancouver", 15).Add(30 * time.Minute)); len(got) != 1 || !got["brief-utc"].Equal(nineIn("UTC", 15)) {
		t.Fatalf("on the 15th the clock fired %v, want brief-utc alone: the moved schedule is no longer read in Vancouver", got)
	}
}

// A paused schedule's zone is dropped with it, and a zone the store cannot
// name is refused before anything is kept.
func TestAScheduleZoneIsAnIANAName(t *testing.T) {
	store, err := OpenSchedules(nil)
	if err != nil {
		t.Fatal(err)
	}
	sc := cron.Schedule{Name: "brief", Expression: "0 9 * * *", Agent: "lead", Text: "Brief", Tenant: "acme"}
	for _, zone := range []string{"Mars/Olympus", "Local", " UTC", string(make([]byte, maxScheduleZone+1))} {
		if err := store.Add(sc, About{Timezone: zone}); err == nil {
			t.Fatalf("the zone %q was kept", zone)
		}
	}
	if err := store.Add(sc, About{Timezone: "Europe/Paris"}); err != nil {
		t.Fatal(err)
	}
	tc := newClockRig(t, store, time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC))
	tc.settle()
	if _, ok := tc.run.zones["Europe/Paris"]; !ok {
		t.Fatalf("the clock runs %v, want Europe/Paris", tc.run.zones)
	}
	if err := store.SetPaused("acme", "brief", true); err != nil {
		t.Fatal(err)
	}
	tc.tick()
	if len(tc.run.zones) != 0 {
		t.Fatalf("a paused schedule's zone still runs: %v", tc.run.zones)
	}
	// The next fires are read in the zone and said in UTC.
	paris, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Fatal(err)
	}
	if got := UpcomingIn("0 9 * * *", "Europe/Paris", time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC), 2); len(got) != 2 ||
		!got[0].Equal(time.Date(2026, 12, 14, 9, 0, 0, 0, paris)) || got[0].Location() != time.UTC {
		t.Fatalf("the next fires in Paris = %v", got)
	}
}

// A person's zone that an older release saved as "Local" is read as UTC by
// a schedule, by a schedule call's question and by quiet hours alike.
func TestAnOlderLocalZoneIsReadAsUTCEverywhere(t *testing.T) {
	st := state.NewMemory()
	old := []byte(`{"timezone_set":true,"personal":{"notifications":{},"timezone":"Local"}}`)
	if err := st.Write(t.Context(), "prefs", state.Create("acme", "ada", old)); err != nil {
		t.Fatal(err)
	}
	p, err := New(Config{Workspace: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	if p.Prefs, err = prefs.Open(st); err != nil {
		t.Fatal(err)
	}
	zone, err := p.ScheduleZone("acme", "ada", "")
	if err != nil || zone != "UTC" {
		t.Fatalf("a schedule reads %q, %v", zone, err)
	}
	if asked := p.personTimezone("acme", "ada"); asked != zone {
		t.Fatalf("a schedule call's question says %q, the schedule reads %q", asked, zone)
	}
	if quiet := mustRead(p.Prefs.Get("acme", "ada")).Personal.Timezone; quiet != zone {
		t.Fatalf("quiet hours read %q, the schedule reads %q", quiet, zone)
	}
}

// minutesOf says occurrences as hours and minutes, for a failure message.
func minutesOf(ts []time.Time) []string {
	out := make([]string, len(ts))
	for i, t := range ts {
		out[i] = t.UTC().Format("15:04")
	}
	return out
}

func sameTimes(got []time.Time, want ...time.Time) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if !got[i].Equal(want[i]) {
			return false
		}
	}
	return true
}

// A schedule's occurrences that fall due while no process leads are fired by
// the next leader, another process on the same stores, each once: not the
// one the last leader fired, and not again after. The cursor kept moves
// with each.
func TestANewTermFiresWhatTheHandoverMissedOnce(t *testing.T) {
	statetest.Processes(t, func(t *testing.T, a, b state.Store) {
		testANewTermFiresWhatTheHandoverMissedOnce(t, a, b)
	})
}

func testANewTermFiresWhatTheHandoverMissedOnce(t *testing.T, a, b state.Store) {
	store, err := OpenSchedules(a)
	if err != nil {
		t.Fatal(err)
	}
	sc := cron.Schedule{Name: "every-ten", Expression: "*/10 * * * *", Agent: "lead", Text: "Look", Tenant: "acme"}
	if err := store.Add(sc, About{}); err != nil {
		t.Fatal(err)
	}
	at := func(h, m, s int) time.Time { return time.Date(2026, 12, 14, h, m, s, 0, time.UTC) }

	first := newClockTerm(t, store, at(8, 55, 0), time.Hour)
	first.settle()
	if got := first.fired(at(9, 0, 30)); !sameTimes(got["every-ten"], at(9, 0, 0)) || len(got) != 1 {
		t.Fatalf("the first term fired %v, want 09:00", got)
	}
	first.end()

	// No process leads from 09:00:30 to 09:25: 09:10 and 09:20 fall due.
	// The other process leads next.
	store, err = OpenSchedules(b)
	if err != nil {
		t.Fatal(err)
	}
	second := newClockTerm(t, store, at(9, 25, 0), time.Hour)
	second.settle()
	if got := second.fired(at(9, 25, 1)); !sameTimes(got["every-ten"], at(9, 10, 0), at(9, 20, 0)) || len(got) != 1 {
		t.Fatalf("the next term fired %v, want 09:10 and 09:20 once each", minutesOf(got["every-ten"]))
	}
	if got := second.fired(at(9, 26, 0)); len(got) != 0 {
		t.Fatalf("the next term fired %v again", got)
	}
	if got := second.fired(at(9, 30, 30)); !sameTimes(got["every-ten"], at(9, 30, 0)) {
		t.Fatalf("at 09:30:30 the next term fired %v, want 09:30", minutesOf(got["every-ten"]))
	}
	_, cursors, err := store.scan("acme")
	if err != nil {
		t.Fatal(err)
	}
	if c := cursors["every-ten"]; !c.At.Equal(at(9, 30, 0)) || c.Version != 1 {
		t.Fatalf("the cursor kept = %+v, want 09:30 at the schedule's version 1", c)
	}
}

// A new leader catches up no further back than the setting, and with none
// it fires nothing it missed and keeps no cursor.
func TestCatchUpIsBoundedByTheSetting(t *testing.T) {
	at := func(h, m int) time.Time { return time.Date(2026, 12, 14, h, m, 0, 0, time.UTC) }
	for _, tc := range []struct {
		name    string
		catchUp time.Duration
		want    []time.Time
	}{
		{"an hour", time.Hour, []time.Time{at(8, 10), at(8, 20), at(8, 30), at(8, 40), at(8, 50), at(9, 0)}},
		{"none", 0, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, err := OpenSchedules(nil)
			if err != nil {
				t.Fatal(err)
			}
			if err := store.Add(cron.Schedule{Name: "every-ten", Expression: "*/10 * * * *", Agent: "lead", Text: "Look", Tenant: "acme"}, About{}); err != nil {
				t.Fatal(err)
			}
			// The last leader fired 06:00 and stopped.
			if err := store.keepCursor("acme", "every-ten", scheduleCursor{At: at(6, 0), Version: 1}); err != nil {
				t.Fatal(err)
			}
			term := newClockTerm(t, store, at(9, 5), tc.catchUp)
			term.settle()
			if got := term.fired(at(9, 5).Add(time.Second)); !sameTimes(got["every-ten"], tc.want...) {
				t.Fatalf("the new leader fired %v, want %v", minutesOf(got["every-ten"]), minutesOf(tc.want))
			}
			if got := term.fired(at(9, 10).Add(time.Second)); !sameTimes(got["every-ten"], at(9, 10)) {
				t.Fatalf("at 09:10 the new leader fired %v", minutesOf(got["every-ten"]))
			}
			_, cursors, err := store.scan("acme")
			if err != nil {
				t.Fatal(err)
			}
			if want := map[bool]time.Time{true: at(9, 10), false: at(6, 0)}[tc.catchUp > 0]; !cursors["every-ten"].At.Equal(want) {
				t.Fatalf("the cursor kept = %+v, want %s", cursors["every-ten"], want.Format("15:04"))
			}
		})
	}
}

// A schedule changed while no process leads, paused and resumed or edited,
// starts from when the next leader reads it, as it always has: its cursor
// names the record as it was. One removed and made again has no cursor.
func TestAChangedScheduleIsNotCaughtUp(t *testing.T) {
	at := func(h, m int) time.Time { return time.Date(2026, 12, 14, h, m, 0, 0, time.UTC) }
	sc := cron.Schedule{Name: "every-ten", Expression: "*/10 * * * *", Agent: "lead", Text: "Look", Tenant: "acme"}
	for _, tc := range []struct {
		name   string
		change func(*Schedules) error
	}{
		{"paused and resumed", func(s *Schedules) error {
			if err := s.SetPaused("acme", sc.Name, true); err != nil {
				return err
			}
			return s.SetPaused("acme", sc.Name, false)
		}},
		{"edited", func(s *Schedules) error {
			edited := sc
			edited.Text = "Look again"
			return s.Replace(edited, About{UpdatedBy: "ada"})
		}},
		{"removed and made again", func(s *Schedules) error {
			if err := s.Remove("acme", sc.Name); err != nil {
				return err
			}
			return s.Add(sc, About{})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			statetest.Processes(t, func(t *testing.T, a, b state.Store) {
				changed, err := OpenSchedules(a)
				if err != nil {
					t.Fatal(err)
				}
				if err := changed.Add(sc, About{}); err != nil {
					t.Fatal(err)
				}
				if err := changed.keepCursor("acme", sc.Name, scheduleCursor{At: at(9, 0), Version: 1}); err != nil {
					t.Fatal(err)
				}
				if err := tc.change(changed); err != nil {
					t.Fatal(err)
				}
				// The next leader is the other process.
				store, err := OpenSchedules(b)
				if err != nil {
					t.Fatal(err)
				}
				testAChangedScheduleIsNotCaughtUp(t, store, sc.Name)
			})
		})
	}
}

func testAChangedScheduleIsNotCaughtUp(t *testing.T, store *Schedules, name string) {
	t.Helper()
	at := func(h, m int) time.Time { return time.Date(2026, 12, 14, h, m, 0, 0, time.UTC) }
	// An edit is left out of the first read of a store opened before it, so
	// the next leader may read it on its second tick.
	term := newClockTerm(t, store, at(9, 25), time.Hour)
	term.tick()
	term.settle()
	if got := term.fired(at(9, 25).Add(time.Second)); len(got) != 0 {
		t.Fatalf("the changed schedule caught up %v", minutesOf(got[name]))
	}
	if got := term.fired(at(9, 30).Add(time.Second)); !sameTimes(got[name], at(9, 30)) {
		t.Fatalf("at 09:30 the changed schedule fired %v", minutesOf(got[name]))
	}
}

// Schedules owed from the same minute share a catch-up lane, which ends
// when they leave it, and schedules owed nothing stay in their zone's own.
func TestSchedulesOwedFromOneMinuteShareALane(t *testing.T) {
	at := func(h, m int) time.Time { return time.Date(2026, 12, 14, h, m, 0, 0, time.UTC) }
	store, err := OpenSchedules(nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a", "b", "daily"} {
		expr := "*/10 * * * *"
		if name == "daily" {
			expr = "0 6 * * *"
		}
		if err := store.Add(cron.Schedule{Name: name, Expression: expr, Agent: "lead", Text: "Look", Tenant: "acme"}, About{}); err != nil {
			t.Fatal(err)
		}
		// Each was last read, or fired, in the minute of 09:00.
		if err := store.keepCursor("acme", name, scheduleCursor{At: at(9, 0).Add(time.Duration(len(name)) * time.Second), Version: 1}); err != nil {
			t.Fatal(err)
		}
	}
	term := newClockTerm(t, store, at(9, 15), time.Hour)
	term.settle()
	lane := "UTC@" + strconv.FormatInt(at(9, 0).Unix(), 10)
	if len(term.run.zones) != 2 || term.run.zones[lane] == nil || term.run.zones["UTC"] == nil {
		t.Fatalf("the lanes are %v, want UTC and %s", slices.Sorted(maps.Keys(term.run.zones)), lane)
	}
	if term.run.lanes["a"] != lane || term.run.lanes["b"] != lane || term.run.lanes["daily"] != "UTC" {
		t.Fatalf("the schedules' lanes are %v", term.run.lanes)
	}
	if got := term.fired(at(9, 15).Add(time.Second)); len(got) != 2 || !sameTimes(got["a"], at(9, 10)) || !sameTimes(got["b"], at(9, 10)) {
		t.Fatalf("the new leader fired %v, want a and b at 09:10", got)
	}
	for _, name := range []string{"a", "b"} {
		if err := store.SetPaused("acme", name, true); err != nil {
			t.Fatal(err)
		}
	}
	term.tick()
	if len(term.run.zones) != 1 || term.run.zones[lane] != nil {
		t.Fatalf("a catch-up lane no schedule is in still runs: %v", slices.Sorted(maps.Keys(term.run.zones)))
	}
}
