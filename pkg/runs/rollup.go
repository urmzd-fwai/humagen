package runs

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/urmzd/humagen/pkg/state"
	"github.com/urmzd/humagen/pkg/usage"
)

// Rollups count what the runs in a scope did, by when each run started, so
// a window over them is summed from a few records instead of read run by
// run (Recent). A scope is what an alert rule names: the whole tenant, one
// agent, one project, or one agent in one project. A run counts once in
// each scope it is in: as one run, as failed while it has failed, and with
// what its own model calls cost, priced in US dollars, as it stands now.
//
// Each scope keeps three levels of records, and each record keeps the level
// below it in slots:
//
//	r:d:<day>:<scope>:<stripe>     a UTC day, by hour
//	r:h:<hour>:<scope>:<stripe>    an hour, by minute
//	r:m:<minute>:<scope>:<stripe>  a minute, by second
//
// A window that starts at any second is the minute, the hour and the day it
// starts in, each read from that slot on, and every day after it: three
// records and one a day, for each stripe, however many runs started in it.
// A run counts in the stripe its number names, so runs that change at the
// same time mostly write different records.
//
// What a run counts is kept beside it (v:<day>:<seq>) and changed in the
// write that changes the run, at the version read, together with the
// records it moves. So two processes that fold one event count it once,
// and a change written by a release before rollups is counted at the run's
// next change, or by the backfill (KeepRollups).
//
// The rollups of a tenant are read only once its runs from before them are
// counted: its mark (rollups) says so. A tenant whose first run is recorded
// with rollups is marked at once. Until then, and for a window older than
// RollupHorizon, a window is read run by run, as before.

// Bounds of the rollups.
const (
	// RollupHorizon is the furthest back a window summed from the rollups
	// may start: past an alert rule's longest window (30 days) and the
	// window AgentWindow reads (31 days). An older window is read run by
	// run, from the newest.
	RollupHorizon = 32 * 24 * time.Hour
	// rollupKeep is how long a rollup record outlives its period: the
	// horizon, the day a window may start in, and a day for clocks that
	// disagree.
	rollupKeep = RollupHorizon + 2*24*time.Hour
	// rollupStripes is how many records one period of one scope is split
	// over.
	rollupStripes = 8
	// rollupPage is how many runs one step of the backfill reads.
	rollupPage = 100
	// rollupPruneEvery is how often one process drops a tenant's rollups
	// past rollupKeep.
	rollupPruneEvery = time.Hour
)

const rollupMarkKey = "rollups"

const rollupRepairPrefix = "v!repair:"

// counts is what some runs count in a scope.
type counts struct {
	Runs   int64 `json:"n,omitempty"`
	Failed int64 `json:"f,omitempty"`
	// Spent is micro-USD.
	Spent int64 `json:"m,omitempty"`
}

func (c counts) plus(d counts) counts {
	return counts{Runs: c.Runs + d.Runs, Failed: c.Failed + d.Failed, Spent: c.Spent + d.Spent}
}

func (c counts) minus(d counts) counts {
	return counts{Runs: c.Runs - d.Runs, Failed: c.Failed - d.Failed, Spent: c.Spent - d.Spent}
}

// countsOf is what a run counts now: as Recent counts it.
func countsOf(r *Run) counts {
	c := counts{Runs: 1}
	if r.Status == Failed {
		c.Failed = 1
	}
	if r.Usage != nil {
		c.Spent = usage.Of(r.Usage.Own).Micros
	}
	return c
}

// rollup is one record of one level of one scope: what the runs that
// started in its period count, by the slot of the period they started in.
type rollup struct {
	Slots map[int64]counts `json:"s,omitempty"`
}

func (r *rollup) add(slot int64, d counts) {
	if r.Slots == nil {
		r.Slots = map[int64]counts{}
	}
	c := r.Slots[slot].plus(d)
	if c == (counts{}) {
		delete(r.Slots, slot)
		return
	}
	r.Slots[slot] = c
}

// from sums the slots at or after first.
func (r rollup) from(first int64) counts {
	var out counts
	for slot, c := range r.Slots {
		if slot >= first {
			out = out.plus(c)
		}
	}
	return out
}

// level is one level of the rollups: a period, kept in slots.
type level struct {
	name         string
	period, slot int64 // seconds
}

var (
	dayLevel    = level{"d", 24 * 60 * 60, 60 * 60}
	hourLevel   = level{"h", 60 * 60, 60}
	minuteLevel = level{"m", 60, 1}
	levels      = []level{dayLevel, hourLevel, minuteLevel}
)

// at is the start of the period a second is in, and its slot.
func (l level) at(second int64) (bucket, slot int64) {
	return second - second%l.period, second % l.period / l.slot
}

// secondOf is a time in whole seconds since the epoch. A time before it,
// such as a run's missing start, is the epoch.
func secondOf(t time.Time) int64 { return max(t.Unix(), 0) }

func scopeOf(agent, project string) string { return hash(agent + "\x00" + project) }

func rollupKey(l level, bucket int64, scope string, stripe int64) string {
	return "r:" + l.name + ":" + state.Seq(bucket) + ":" + scope + ":" + strconv.FormatInt(stripe, 10)
}

// countedKey is where what a run counts is kept, by the day it started in,
// so it is dropped with the rollups of that day.
func countedKey(r *Run) string {
	day, _ := dayLevel.at(secondOf(r.CreatedAt))
	return "v:" + state.Seq(day) + ":" + state.Seq(r.seq)
}

func rollupRepairKey(seq int64) string { return rollupRepairPrefix + state.Seq(seq) }

// The runs of one agent, and of one schedule, by number, so a read of them
// reads none of anyone else's.
func agentPrefix(agent string) string           { return "g:" + hash(agent) + ":" }
func agentKey(agent string, seq int64) string   { return agentPrefix(agent) + state.Seq(seq) }
func schedulePrefix(name string) string         { return "k:" + hash(name) + ":" }
func scheduleKey(name string, seq int64) string { return schedulePrefix(name) + state.Seq(seq) }

// scopesOf is every scope a run counts in.
func scopesOf(r *Run) []string {
	out := []string{scopeOf("", ""), scopeOf(r.Agent, "")}
	if r.Project != "" {
		out = append(out, scopeOf("", r.Project), scopeOf(r.Agent, r.Project))
	}
	return slices.Compact(out)
}

// slot is one place a run counts: a record, and the slot in it.
type slot struct {
	key  string
	slot int64
}

// slotsOf is every place a run counts.
func slotsOf(r *Run) []slot {
	second, stripe := secondOf(r.CreatedAt), r.seq%rollupStripes
	var out []slot
	for _, scope := range scopesOf(r) {
		for _, l := range levels {
			bucket, at := l.at(second)
			out = append(out, slot{rollupKey(l, bucket, scope, stripe), at})
		}
	}
	return out
}

// recount returns the ops that move a tenant's rollups by what each of runs
// counts now beyond what it counted before, and keep what each counts now,
// each at the version read, so they conflict with any other write of what
// they read. A run in fresh was just recorded and has counted nothing.
func (x *Index) recount(tenant string, runs []*Run, fresh map[*Run]bool, remove bool) ([]state.Op, error) {
	if len(runs) == 0 {
		return nil, nil
	}
	var keys []string
	for _, r := range runs {
		if !fresh[r] {
			keys = append(keys, countedKey(r))
		}
		for _, s := range slotsOf(r) {
			keys = append(keys, s.key)
		}
	}
	held, err := x.records(tenant, keys)
	if err != nil {
		return nil, err
	}
	type kept struct {
		version int64
		r       rollup
		changed bool
	}
	rollups := map[string]*kept{}
	var ops []state.Op
	for _, r := range runs {
		now := countsOf(r)
		var was counts
		version := int64(0)
		if rec, ok := held[countedKey(r)]; ok && !fresh[r] {
			if err := json.Unmarshal(rec.Value, &was); err != nil {
				return nil, fmt.Errorf("runs: %q: %w", rec.Key, err)
			}
			version = rec.Version
		}
		if remove {
			if version == 0 {
				continue
			}
			now = counts{}
		}
		d := now.minus(was)
		if d == (counts{}) {
			continue
		}
		op := state.DeleteAt(tenant, countedKey(r), version)
		if !remove {
			op, err = versioned(tenant, countedKey(r), now, version)
			if err != nil {
				return nil, err
			}
		}
		ops = append(ops, op)
		for _, s := range slotsOf(r) {
			k := rollups[s.key]
			if k == nil {
				k = &kept{}
				if rec, ok := held[s.key]; ok {
					if err := json.Unmarshal(rec.Value, &k.r); err != nil {
						return nil, fmt.Errorf("runs: %q: %w", rec.Key, err)
					}
					k.version = rec.Version
				}
				rollups[s.key] = k
			}
			k.r.add(s.slot, d)
			k.changed = true
		}
	}
	for key, k := range rollups {
		if !k.changed {
			continue
		}
		op, err := versioned(tenant, key, k.r, k.version)
		if err != nil {
			return nil, err
		}
		ops = append(ops, op)
	}
	return ops, nil
}

// versioned is an op that writes v at the version read: created when the
// version is 0.
func versioned(tenant, key string, v any, version int64) (state.Op, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return state.Op{}, err
	}
	if version == 0 {
		return state.Create(tenant, key, raw), nil
	}
	return state.PutAt(tenant, key, raw, version), nil
}

// records reads a tenant's records under keys, by key: one statement for
// every state.MaxList of them.
func (x *Index) records(tenant string, keys []string) (map[string]state.Record, error) {
	slices.Sort(keys)
	keys = slices.Compact(keys)
	out := make(map[string]state.Record, len(keys))
	for chunk := range slices.Chunk(keys, state.MaxList) {
		c, cancel := ctx()
		recs, err := state.LookupMany(c, x.st, namespace, tenant, chunk)
		cancel()
		if err != nil {
			return nil, err
		}
		for _, rec := range recs {
			out[rec.Key] = rec
		}
	}
	return out, nil
}

// countRollups adds to the txn what the runs it changed move the rollups
// by: a run just recorded, and a run whose count changed.
func (t *txn) countRollups() error {
	var runs []*Run
	fresh := map[*Run]bool{}
	for _, h := range t.order {
		if !h.changed {
			continue
		}
		if h.run.Status.Terminal() {
			t.del(rollupRepairKey(h.run.seq))
		} else {
			t.put(rollupRepairKey(h.run.seq), "", always)
		}
		if !h.created && countsOf(h.run) == countsOf(&h.before) {
			continue
		}
		runs = append(runs, h.run)
		if h.created {
			fresh[h.run] = true
		}
	}
	ops, err := t.x.recount(t.tenant, runs, fresh, false)
	t.ops = append(t.ops, ops...)
	return err
}

// rollupMark is how far a tenant's runs from before rollups are counted.
type rollupMark struct {
	// Top is the tenant's last run when the backfill began. The backfill
	// counts runs down from it, then the runs after it, through Through,
	// which a release before rollups may have recorded while it ran.
	Top     int64 `json:"top"`
	Next    int64 `json:"next"`
	After   bool  `json:"after,omitempty"`
	Through int64 `json:"through,omitempty"`
	// Oldest is the earliest start the backfill counts: a run that started
	// before it is only listed under its agent and its schedule.
	Oldest time.Time `json:"oldest,omitzero"`
	// Repair is the last compatibility-repair key read in the current
	// bounded pass. It is empty between passes.
	Repair string `json:"repair,omitempty"`
	// Done says every run the tenant had before rollups is counted, so its
	// rollups are read.
	Done bool `json:"done,omitempty"`
}

// rolledUp reports whether a tenant's rollups count every run it has.
func (x *Index) rolledUp(tenant string) bool {
	if _, ok := x.rolled.Load(tenant); ok {
		return true
	}
	var m rollupMark
	v, err := x.lookup(tenant, rollupMarkKey, &m)
	if err != nil || v == 0 || !m.Done {
		return false
	}
	x.rolled.Store(tenant, true)
	return true
}

// window sums a scope's runs that started since a time from its rollups,
// and false when they cannot say: the tenant's runs from before them are
// not all counted yet, or the window starts before RollupHorizon.
func (x *Index) window(tenant, agent, project string, since time.Time) (Window, bool) {
	now := x.clock()
	if since.Before(now.Add(-RollupHorizon)) || !x.rolledUp(tenant) {
		return Window{}, false
	}
	second, scope := secondOf(since), scopeOf(agent, project)
	// A run whose start is a little ahead of this process's clock counts
	// too, as it does read run by run.
	last, _ := dayLevel.at(secondOf(now.Add(24 * time.Hour)))
	first := map[string]int64{}
	for stripe := range int64(rollupStripes) {
		for _, l := range levels {
			bucket, at := l.at(second)
			// A day and an hour count from the slot after the one the
			// window starts in: the level below holds that one.
			if l != minuteLevel {
				at++
			}
			first[rollupKey(l, bucket, scope, stripe)] = at
		}
		day, _ := dayLevel.at(second)
		for d := day + dayLevel.period; d <= last; d += dayLevel.period {
			first[rollupKey(dayLevel, d, scope, stripe)] = 0
		}
	}
	keys := make([]string, 0, len(first))
	for k := range first {
		keys = append(keys, k)
	}
	recs, err := x.records(tenant, keys)
	if err != nil {
		x.log.Error("runs: could not read rollups", "tenant", tenant, "error", err)
		return Window{}, false
	}
	var sum counts
	for key, rec := range recs {
		var r rollup
		if err := json.Unmarshal(rec.Value, &r); err != nil {
			x.log.Error("runs: could not read a rollup", "tenant", tenant, "key", key, "error", err)
			return Window{}, false
		}
		sum = sum.plus(r.from(first[key]))
	}
	return Window{Total: int(sum.Runs), Failed: int(sum.Failed), Spent: sum.Spent}, true
}

// KeepRollups does at most steps steps of the rollups' housekeeping, tenant
// by tenant: it counts the runs a tenant had before rollups, a page of runs
// a step, repairs a bounded page of nonterminal runs an old release may have
// changed, and drops rollups past their horizon, a page of records a step.
// It reports whether housekeeping has steps left. Writes are conditional on
// what they read, so two processes keeping the rollups at the same time count
// each run once; the platform runs it on its leader.
func (x *Index) KeepRollups(steps int) (more bool, err error) {
	err = x.tenants.Each(func(tenant string) error {
		if steps <= 0 {
			more = true
			return nil
		}
		left, err := x.backfill(tenant, &steps)
		if err != nil {
			return fmt.Errorf("runs: backfill %s: %w", tenant, err)
		}
		more = more || left
		left, err = x.repairRollups(tenant, &steps)
		if err != nil {
			return fmt.Errorf("runs: repair rollups %s: %w", tenant, err)
		}
		more = more || left
		if err := x.prune(tenant, &steps); err != nil {
			return fmt.Errorf("runs: prune %s: %w", tenant, err)
		}
		return nil
	})
	return more, err
}

// backfill counts a tenant's runs from before rollups, at most steps pages
// of them, and reports whether any are left.
func (x *Index) backfill(tenant string, steps *int) (bool, error) {
	// A rollback writer can append runs without updating the rollup mark.
	// Check the durable sequence even if this process cached completion.
	if x.rolledUp(tenant) {
		var h head
		if _, err := x.lookup(tenant, headKey, &h); err != nil {
			return false, err
		}
		var m rollupMark
		if _, err := x.lookup(tenant, rollupMarkKey, &m); err != nil {
			return false, err
		}
		if m.Done && h.Seq <= m.Through {
			return false, nil
		}
		x.rolled.Delete(tenant)
	}
	for *steps > 0 {
		*steps--
		done, err := x.backfillPage(tenant)
		if err != nil || done {
			return false, err
		}
	}
	return true, nil
}

// backfillPage counts one page of a tenant's runs from before rollups, and
// reports whether none are left.
func (x *Index) backfillPage(tenant string) (bool, error) {
	done := false
	err := state.Retry(func() error {
		var m rollupMark
		version, err := x.lookup(tenant, rollupMarkKey, &m)
		if err != nil {
			return err
		}
		if version == 0 {
			var h head
			if _, err := x.lookup(tenant, headKey, &h); err != nil {
				return err
			}
			m = rollupMark{Top: h.Seq, Next: h.Seq, Oldest: x.clock().Add(-RollupHorizon - 24*time.Hour), Done: h.Seq == 0}
		}
		if version != 0 && m.Done {
			var h head
			if _, err := x.lookup(tenant, headKey, &h); err != nil {
				return err
			}
			if h.Seq > m.Through {
				m.Next, m.Through, m.After, m.Done = m.Through+1, h.Seq, true, false
				m.Oldest = x.clock().Add(-RollupHorizon - 24*time.Hour)
			}
		}
		if done = m.Done; done {
			if version == 0 {
				return x.write(tenant, rollupMarkKey, m, 0)
			}
			return nil
		}
		from, to := max(m.Next-rollupPage+1, 1), m.Next
		if m.After {
			from, to = m.Next, min(m.Next+rollupPage-1, m.Through)
		}
		seqs := make([]int64, 0, to-from+1)
		for n := from; n <= to; n++ {
			seqs = append(seqs, n)
		}
		page, err := x.all(tenant, seqs)
		if err != nil {
			return err
		}
		var ops []state.Op
		var count []*Run
		older := true
		for _, r := range page {
			ops = append(ops, state.Put(tenant, agentKey(r.Agent, r.seq), []byte(`""`)))
			if r.Schedule != "" {
				ops = append(ops, state.Put(tenant, scheduleKey(r.Schedule, r.seq), []byte(`""`)))
			}
			if !r.CreatedAt.Before(m.Oldest) {
				count = append(count, r)
				if !r.Status.Terminal() {
					ops = append(ops, state.Put(tenant, rollupRepairKey(r.seq), []byte(`""`)))
				}
			}
			older = older && r.CreatedAt.Before(m.Oldest.Add(-scanSlack))
		}
		counted, err := x.recount(tenant, count, nil, false)
		if err != nil {
			return err
		}
		ops = append(ops, counted...)
		// Runs are numbered as they are recorded, which is when they start
		// to within scanSlack: past a page that all started before Oldest,
		// and past MaxScan runs, so an agent's and a schedule's runs list
		// at least what a read from the newest does, every older run did
		// too.
		switch {
		case !m.After && (from <= 1 || older && m.Top-from+1 >= MaxScan):
			var h head
			if _, err := x.lookup(tenant, headKey, &h); err != nil {
				return err
			}
			m.After, m.Next, m.Through = true, m.Top+1, h.Seq
			m.Done = m.Next > m.Through
		case !m.After:
			m.Next = from - 1
		default:
			m.Next = to + 1
			m.Done = m.Next > m.Through
		}
		done = m.Done
		mark, err := versioned(tenant, rollupMarkKey, m, version)
		if err != nil {
			return err
		}
		c, cancel := ctx()
		defer cancel()
		return x.st.Write(c, namespace, append(ops, mark)...)
	})
	if err != nil {
		return false, err
	}
	if done {
		x.rolled.Store(tenant, true)
	}
	return done, nil
}

// repairRollups rereads runs that may still be changed by a release without
// rollups. A tracker remains while a run is nonterminal, so an old writer's
// usage or terminal update is reconciled even though it does not move the
// tenant head. Each step reads one bounded page; a cursor lets every tracked
// run make progress without keeping a busy loop between complete passes.
func (x *Index) repairRollups(tenant string, steps *int) (bool, error) {
	for *steps > 0 {
		more, read, err := x.repairRollupPage(tenant)
		if err != nil {
			return false, err
		}
		if !read {
			return false, nil
		}
		*steps--
		if !more {
			return false, nil
		}
	}
	return true, nil
}

func (x *Index) repairRollupPage(tenant string) (more, read bool, err error) {
	cutoff := x.clock().Add(-RollupHorizon)
	err = state.Retry(func() error {
		more, read = false, false
		var m rollupMark
		version, err := x.lookup(tenant, rollupMarkKey, &m)
		if err != nil || version == 0 || !m.Done {
			return err
		}
		recs, next, err := x.page(tenant, state.Query{Prefix: rollupRepairPrefix, After: m.Repair, Limit: rollupPage})
		if err != nil {
			return err
		}
		if len(recs) == 0 && m.Repair == "" {
			return nil
		}
		read, more = true, next != ""
		seqs := make([]int64, len(recs))
		for i, rec := range recs {
			seqs[i] = seqOf(rec.Key)
		}
		runs, err := x.all(tenant, seqs)
		if err != nil {
			return err
		}
		bySeq := make(map[int64]*Run, len(runs))
		for _, r := range runs {
			bySeq[r.seq] = r
		}
		var count []*Run
		var ops []state.Op
		for i, rec := range recs {
			r := bySeq[seqs[i]]
			if r == nil || r.Status.Terminal() || r.CreatedAt.Before(cutoff) {
				ops = append(ops, state.Delete(tenant, rec.Key))
			}
			if r != nil && !r.CreatedAt.Before(cutoff) {
				count = append(count, r)
			}
		}
		counted, err := x.recount(tenant, count, nil, false)
		if err != nil {
			return err
		}
		ops = append(ops, counted...)
		if m.Repair != next {
			m.Repair = next
			mark, err := versioned(tenant, rollupMarkKey, m, version)
			if err != nil {
				return err
			}
			ops = append(ops, mark)
		}
		if len(ops) == 0 {
			return nil
		}
		c, cancel := ctx()
		err = x.st.Write(c, namespace, ops...)
		cancel()
		return err
	})
	return more, read, err
}

// write puts one record at the version read.
func (x *Index) write(tenant, key string, v any, version int64) error {
	op, err := versioned(tenant, key, v, version)
	if err != nil {
		return err
	}
	c, cancel := ctx()
	defer cancel()
	return x.st.Write(c, namespace, op)
}

// prune drops a tenant's rollups whose period ended more than rollupKeep
// ago, at most steps pages of them, once an hour per process.
func (x *Index) prune(tenant string, steps *int) error {
	now := x.clock()
	if last, ok := x.pruned.Load(tenant); ok && now.Sub(last.(time.Time)) < rollupPruneEvery {
		return nil
	}
	cutoff := secondOf(now.Add(-rollupKeep))
	for _, prefix := range []string{"r:d:", "r:h:", "r:m:", "v:"} {
		for *steps > 0 {
			recs, _, err := x.page(tenant, state.Query{Prefix: prefix, Limit: state.MaxList})
			if err != nil {
				return err
			}
			var ops []state.Op
			for _, rec := range recs {
				rest := strings.TrimPrefix(rec.Key, prefix)
				bucket, err := strconv.ParseInt(rest[:max(strings.IndexByte(rest, ':'), 0)], 10, 64)
				if err != nil || bucket >= cutoff {
					break
				}
				ops = append(ops, state.Delete(tenant, rec.Key))
			}
			if len(ops) == 0 {
				break
			}
			*steps--
			c, cancel := ctx()
			err = x.st.Write(c, namespace, ops...)
			cancel()
			if err != nil {
				return err
			}
			if len(ops) < len(recs) {
				break
			}
		}
		if *steps <= 0 {
			return nil
		}
	}
	x.pruned.Store(tenant, now)
	return nil
}

// scanIndex calls fn for the runs an index lists under a prefix, newest
// first, until fn returns false or MaxScan runs have been read. It reads
// page runs first and twice as many each time after, so a read that wants
// a few reads a few.
func (x *Index) scanIndex(tenant, prefix string, page int, fn func(r *Run) bool) error {
	page = min(max(page, 1), state.MaxList)
	after, seen := "", 0
	for seen < MaxScan {
		recs, next, err := x.page(tenant, state.Query{Prefix: prefix, After: after, Limit: min(page, MaxScan-seen), Desc: true})
		if err != nil {
			return err
		}
		seen += len(recs)
		seqs := make([]int64, len(recs))
		for i, rec := range recs {
			seqs[i] = seqOf(rec.Key)
		}
		runs, err := x.all(tenant, seqs)
		if err != nil {
			return err
		}
		for _, r := range runs {
			if !fn(r) {
				return nil
			}
		}
		if next == "" {
			return nil
		}
		after, page = next, min(page*2, state.MaxList)
	}
	return nil
}
