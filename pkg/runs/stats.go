package runs

import (
	"cmp"
	"slices"
	"time"

	"github.com/urmzd/humagen-sdk/orchestration/event"

	"github.com/urmzd/humagen/pkg/state"
	"github.com/urmzd/humagen/pkg/usage"
)

// Bucket is the runs that started in one interval, by how they ended.
type Bucket struct {
	Start     time.Time `json:"start"`
	Completed int       `json:"completed"`
	Failed    int       `json:"failed"`
	// Stopped is runs that were stopped, by a person or with the run they
	// were attached to. They are neither completed nor failed.
	Stopped int `json:"stopped"`
	// Active is runs that have not ended: queued, running or parked.
	Active           int `json:"active"`
	CompletedAlone   int `json:"completed_alone"`
	NeededPerson     int `json:"needed_person"`
	HumanHelpUnknown int `json:"human_help_unknown"`

	// StepLimited is completed runs whose answer was given at the agent's
	// step limit, with its tools withheld (Run.Forced). They count in
	// Completed and never in CompletedAlone.
	StepLimited int `json:"step_limited"`
}

// Group is one slice of the runs: an agent, an origin or a schedule.
type Group struct {
	Name             string    `json:"name"`
	Runs             int       `json:"runs"`
	Completed        int       `json:"completed"`
	Failed           int       `json:"failed"`
	Stopped          int       `json:"stopped"`
	Active           int       `json:"active"`
	CompletedAlone   int       `json:"completed_alone"`
	NeededPerson     int       `json:"needed_person"`
	HumanHelpUnknown int       `json:"human_help_unknown"`
	Average          int64     `json:"avg_ms"`
	HandoffsOut      int       `json:"handoffs_out"`
	LastFailureRun   string    `json:"last_failure_run,omitempty"`
	LastFailureAt    time.Time `json:"last_failure_at,omitzero"`
	// P50 and P95 are durations of ended runs, in milliseconds.
	P50 int64 `json:"p50_ms"`
	P95 int64 `json:"p95_ms"`
	// Usage is what the runs' own model calls used. Each run counts only
	// its own calls, so a tree of runs is not counted twice.
	Usage GroupUsage `json:"usage"`

	// StepLimited is as Bucket.StepLimited.
	StepLimited int `json:"step_limited"`
}

// GroupUsage is what some runs' own model calls used.
type GroupUsage struct {
	ModelCalls int   `json:"model_calls"`
	Tokens     int64 `json:"tokens"`
	// Spend is what was priced in US dollars, in micro-USD. It is a lower
	// bound when UnpricedCalls or OtherCurrency is not zero.
	Spend int64 `json:"spend"`
	// UnpricedCalls had no price. Runs with costs in another currency are
	// counted in OtherCurrency, and their money is not added to Spend.
	UnpricedCalls int `json:"unpriced_calls"`
	OtherCurrency int `json:"other_currency_runs"`
}

func (g *GroupUsage) add(u *event.RunUsage) {
	if u == nil {
		return
	}
	s := usage.Of(u.Own)
	g.ModelCalls += s.ModelCalls
	g.Tokens += s.Tokens
	g.UnpricedCalls += s.Unpriced
	g.Spend += s.Micros
	if len(s.Other) > 0 {
		g.OtherCurrency++
	}
}

// Summary is what happened in a window.
type Summary struct {
	Since  time.Time     `json:"since"`
	Until  time.Time     `json:"until"`
	Bucket time.Duration `json:"bucket_ns"`

	Total     Group    `json:"total"`
	Buckets   []Bucket `json:"buckets"`
	ByAgent   []Group  `json:"by_agent"`
	ByOrigin  []Group  `json:"by_origin"`
	Slowest   []Run    `json:"slowest"`
	Delegated int      `json:"delegated"`
}

// MaxBuckets bounds a summary, so a narrow bucket over a wide window cannot
// ask for an unbounded result.
const MaxBuckets = 240

// Summarize aggregates a tenant's runs that started in [since, until). bucket
// is widened if the window would need more than MaxBuckets of them.
func (x *Index) Summarize(tenant string, since, until time.Time, bucket time.Duration) Summary {
	return x.summarize(tenant, since, until, bucket, nil)
}

// summarize is Summarize over the runs keep accepts, or every run when keep
// is nil. keep is called under the index's read lock.
func (x *Index) summarize(tenant string, since, until time.Time, bucket time.Duration, keep func(*Run) bool) Summary {
	if bucket <= 0 {
		bucket = time.Minute
	}
	if span := until.Sub(since); span > 0 && bucket <= span/(MaxBuckets-1) {
		bucket = span/(MaxBuckets-1) + time.Nanosecond
	}
	start := since.Truncate(bucket)

	s := Summary{Since: since, Until: until, Bucket: bucket, Total: Group{Name: "all"}}
	for t := start; t.Before(until); t = t.Add(bucket) {
		s.Buckets = append(s.Buckets, Bucket{Start: t})
	}

	type acc struct {
		g             Group
		durations     []int64
		durationTotal int64
	}
	total := &acc{g: s.Total}
	agents, origins := map[string]*acc{}, map[string]*acc{}
	at := func(m map[string]*acc, name string) *acc {
		a, ok := m[name]
		if !ok {
			a = &acc{g: Group{Name: name}}
			m[name] = a
		}
		return a
	}

	// The window's runs, read from the newest back to since, at most
	// MaxScan of them, and counted oldest first.
	var window []*Run
	byID := map[string]*Run{}
	err := x.scan(tenant, func(r *Run) bool {
		if r.CreatedAt.Before(since.Add(-scanSlack)) {
			return false
		}
		byID[r.ID] = r
		if !r.CreatedAt.Before(since) && r.CreatedAt.Before(until) {
			window = append(window, r)
		}
		return true
	})
	if err != nil {
		x.log.Error("runs: could not read runs to summarize", "tenant", tenant, "error", err)
	}
	slices.Reverse(window)
	parentOf := func(id string) *Run {
		if p, ok := byID[id]; ok {
			return p
		}
		p, _, _ := x.get(tenant, id)
		byID[id] = p
		return p
	}
	for _, r := range window {
		if keep != nil && !keep(r) {
			continue
		}
		var b *Bucket
		if i := int(r.CreatedAt.Sub(start) / bucket); i >= 0 && i < len(s.Buckets) {
			b = &s.Buckets[i]
		}
		if r.Parent != "" {
			s.Delegated++
			if parent := parentOf(r.Parent); parent != nil &&
				(r.Mode == "handoff" || r.Mode == "delegate") && (keep == nil || keep(parent)) {
				total.g.HandoffsOut++
				at(agents, parent.Agent).g.HandoffsOut++
				at(origins, parent.Origin).g.HandoffsOut++
			}
		}
		for _, a := range []*acc{total, at(agents, r.Agent), at(origins, r.Origin)} {
			a.g.Runs++
			a.g.Usage.add(r.Usage)
			switch r.Assistance {
			case "needed":
				a.g.NeededPerson++
			case "none":
				if r.Status == Completed && !r.Forced {
					a.g.CompletedAlone++
				}
			default:
				a.g.HumanHelpUnknown++
			}
			if r.Status == Completed && r.Forced {
				a.g.StepLimited++
			}
			switch r.Status {
			case Completed:
				a.g.Completed++
			case Failed:
				a.g.Failed++
				if a.g.LastFailureRun == "" || r.UpdatedAt.After(a.g.LastFailureAt) {
					a.g.LastFailureRun, a.g.LastFailureAt = r.ID, r.UpdatedAt
				}
			case Stopped:
				a.g.Stopped++
			default:
				a.g.Active++
			}
			if r.Status.Terminal() {
				a.durations = append(a.durations, r.UpdatedAt.Sub(r.CreatedAt).Milliseconds())
				a.durationTotal += max(r.UpdatedAt.Sub(r.CreatedAt).Milliseconds(), 0)
			}
		}
		if b != nil {
			switch r.Assistance {
			case "needed":
				b.NeededPerson++
			case "none":
				if r.Status == Completed && !r.Forced {
					b.CompletedAlone++
				}
			default:
				b.HumanHelpUnknown++
			}
			if r.Status == Completed && r.Forced {
				b.StepLimited++
			}
			switch r.Status {
			case Completed:
				b.Completed++
			case Failed:
				b.Failed++
			case Stopped:
				b.Stopped++
			default:
				b.Active++
			}
		}
		if r.Status.Terminal() {
			s.Slowest = append(s.Slowest, citationSnapshot(r))
		}
	}

	finish := func(a *acc) Group {
		slices.Sort(a.durations)
		a.g.P50, a.g.P95 = percentile(a.durations, 50), percentile(a.durations, 95)
		if len(a.durations) > 0 {
			a.g.Average = a.durationTotal / int64(len(a.durations))
		}
		return a.g
	}
	groups := func(m map[string]*acc) []Group {
		out := make([]Group, 0, len(m))
		for _, a := range m {
			out = append(out, finish(a))
		}
		slices.SortFunc(out, func(a, b Group) int {
			return cmp.Or(cmp.Compare(b.Runs, a.Runs), cmp.Compare(a.Name, b.Name))
		})
		return out
	}
	s.Total = finish(total)
	s.ByAgent, s.ByOrigin = groups(agents), groups(origins)

	slices.SortFunc(s.Slowest, func(a, b Run) int {
		return cmp.Compare(b.UpdatedAt.Sub(b.CreatedAt), a.UpdatedAt.Sub(a.CreatedAt))
	})
	if len(s.Slowest) > 5 {
		s.Slowest = s.Slowest[:5]
	}
	return s
}

// percentile returns the nearest-rank percentile of sorted values, or 0 for none.
func percentile(sorted []int64, p int) int64 {
	if len(sorted) == 0 {
		return 0
	}
	rank := (p*len(sorted) + 99) / 100
	return sorted[max(rank, 1)-1]
}

// ForSchedule returns a tenant's runs raised by one schedule, newest first.
// A schedule's runs are found by its name, so they are those of every
// schedule that has had the name, wherever each run was filed. keep, when
// set, is asked about each, and the runs it refuses are left out and do not
// count toward limit: those a reader may not see. It is given a copy, under
// the index's read lock, so it must not call the index.
//
// It reads the schedule's own runs, at most MaxScan of them, once the
// tenant's runs from before they were listed by schedule are listed
// (KeepRollups), and at most MaxScan of the tenant's runs until then.
func (x *Index) ForSchedule(tenant, schedule string, limit int, keep func(Run) bool) []Run {
	each := x.scan
	if x.rolledUp(tenant) {
		each = func(tenant string, fn func(r *Run) bool) error {
			return x.scanIndex(tenant, schedulePrefix(schedule), cmp.Or(max(limit, 0), state.MaxList), fn)
		}
	}
	var out []Run
	err := each(tenant, func(r *Run) bool {
		if r.Schedule == schedule && (keep == nil || keep(*r)) {
			out = append(out, citationSnapshot(r))
		}
		return limit <= 0 || len(out) < limit
	})
	if err != nil {
		x.log.Error("runs: could not read a schedule's runs", "tenant", tenant, "schedule", schedule, "error", err)
	}
	return out
}
