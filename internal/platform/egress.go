package platform

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/urmzd/humagen-sdk/sandbox/isolate/egress"

	"github.com/urmzd/humagen-sdk/orchestration/isolation"
	"github.com/urmzd/humagen/pkg/audit"
)

// Egress decisions in the audit log (docs/reference/spec.md, Egress).
const (
	// AuditEgressAction is the action every egress record is written
	// under, on resource AuditEgressResource.
	AuditEgressAction   = "sandbox.egress"
	AuditEgressResource = "egress_host"
	// egressActor is who a decision is recorded as when its run names no
	// agent: the sandbox itself.
	egressActor = "sandbox"
	// egressOtherHosts is the resource ID of a run's requests to
	// destinations past maxEgressDestinations, recorded together.
	egressOtherHosts = "other hosts"
)

// A run's egress is recorded per destination and outcome, not per request:
// one record holds how many requests a run made to one host and port with
// one outcome, the first and the last, between when its instance was leased
// and when it was destroyed, or across one window of a longer run. The
// records a run writes are then bounded by its destinations and its length,
// never by how many requests it makes.
const (
	// egressDeniedWindow is the longest refused requests wait to be
	// recorded, so an administrator sees a refusal within a minute.
	egressDeniedWindow = time.Minute
	// egressAllowedWindow is the longest allowed requests wait.
	egressAllowedWindow = 10 * time.Minute
	// egressFlushEvery is how often this process writes the tallies whose
	// window has passed.
	egressFlushEvery = 10 * time.Second
	// maxEgressTallies bounds the tallies one process holds. At the bound
	// every tally is written before another starts.
	maxEgressTallies = 4096
	// maxEgressDestinations is how many destinations one run's tallies
	// hold apart for each outcome. Requests to any other destination are
	// recorded together, as egressOtherHosts.
	maxEgressDestinations = 32
	// maxEgressDetail is how many distinct methods, reasons, headers and
	// other destinations one record names, and maxEgressValue the bytes of
	// each.
	maxEgressDetail = 4
	maxEgressValue  = 120
	// maxEgressHost is the longest host a record names: a DNS name's.
	maxEgressHost = 253
)

// egressKey is what one tally counts: one run's requests to one
// destination with one outcome. host is empty for the run's other hosts.
type egressKey struct {
	tenant, run, host string
	port              int
	allowed           bool
}

// egressRun is one run's tallies for one outcome.
type egressRun struct {
	tenant, run string
	allowed     bool
}

// egressTally counts one key's requests.
type egressTally struct {
	key      egressKey
	requests int
	first    time.Time
	last     time.Time
	methods  detail
	reasons  detail
	injected detail
	others   detail
}

// detail is a short list of distinct values and whether more were seen.
type detail struct {
	values []string
	more   bool
}

func (d *detail) add(v string) {
	v = clip(v, maxEgressValue)
	if v == "" || slices.Contains(d.values, v) {
		return
	}
	if len(d.values) == maxEgressDetail {
		d.more = true
		return
	}
	d.values = append(d.values, v)
}

func (d detail) join(sep string) string {
	s := strings.Join(d.values, sep)
	if d.more {
		s += sep + "..."
	}
	return s
}

// egressTallies is what this process has counted and not yet written. A
// tally is written when its run's instance is destroyed (EndEgress), when
// its window passes (FlushEgress), or when the process holds
// maxEgressTallies. The zero value is ready.
type egressTallies struct {
	mu   sync.Mutex
	open map[egressKey]*egressTally
	runs map[egressRun]int
}

// add counts d for req at now. When the process holds maxEgressTallies and
// d starts another, it first takes every tally, which the caller writes.
func (e *egressTallies) add(req isolation.Request, d egress.Decision, now time.Time) []*egressTally {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.open == nil {
		e.open, e.runs = map[egressKey]*egressTally{}, map[egressRun]int{}
	}
	dest := egressKey{tenant: req.Tenant, run: req.Run, host: clip(d.Host, maxEgressHost), port: d.Port, allowed: d.Allowed}
	run := egressRun{tenant: req.Tenant, run: req.Run, allowed: d.Allowed}
	// key is the destination's own tally, or the run's other hosts once
	// it holds maxEgressDestinations apart.
	key := func() egressKey {
		if e.open[dest] == nil && e.runs[run] >= maxEgressDestinations {
			return egressKey{tenant: req.Tenant, run: req.Run, allowed: d.Allowed}
		}
		return dest
	}
	var full []*egressTally
	k := key()
	t := e.open[k]
	if t == nil {
		if len(e.open) >= maxEgressTallies {
			full = e.takeLocked(func(*egressTally) bool { return true })
			k = key()
		}
		t = &egressTally{key: k, first: now, last: now}
		e.open[k] = t
		if k.host != "" {
			e.runs[run]++
		}
	}
	t.requests++
	if now.After(t.last) {
		t.last = now
	}
	t.methods.add(d.Method)
	t.reasons.add(d.Reason)
	for _, h := range d.Injected {
		t.injected.add(h)
	}
	if k.host == "" {
		t.others.add(d.Host + ":" + strconv.Itoa(d.Port))
	}
	return full
}

// take removes and returns the tallies keep selects.
func (e *egressTallies) take(keep func(*egressTally) bool) []*egressTally {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.takeLocked(keep)
}

func (e *egressTallies) takeLocked(keep func(*egressTally) bool) []*egressTally {
	var out []*egressTally
	for key, t := range e.open {
		if !keep(t) {
			continue
		}
		out = append(out, t)
		delete(e.open, key)
		if key.host != "" {
			run := egressRun{tenant: key.tenant, run: key.run, allowed: key.allowed}
			if e.runs[run]--; e.runs[run] <= 0 {
				delete(e.runs, run)
			}
		}
	}
	return out
}

// AuditEgress counts one decision of the egress gate for the instance
// leased with req. The count reaches the audit log as one record per run,
// destination and outcome (EndEgress, FlushEgress). It counts nothing for a
// request no tenant is known for.
func (p *Platform) AuditEgress(req isolation.Request, d egress.Decision) error {
	if req.Tenant == "" || p.Audit == nil {
		return nil
	}
	return p.writeEgress(p.egress.add(req, d, p.now()))
}

// EndEgress writes the egress records of the run req was leased for: its
// instance is destroyed, so it makes no more requests.
func (p *Platform) EndEgress(req isolation.Request) error {
	if req.Tenant == "" || p.Audit == nil {
		return nil
	}
	return p.writeEgress(p.egress.take(func(t *egressTally) bool {
		return t.key.tenant == req.Tenant && t.key.run == req.Run
	}))
}

// FlushEgress writes the egress records whose window has passed, or all of
// them.
func (p *Platform) FlushEgress(all bool) error {
	if p.Audit == nil {
		return nil
	}
	if all {
		return p.writeEgress(p.egress.take(func(*egressTally) bool { return true }))
	}
	now := p.now()
	return p.writeEgress(p.egress.take(func(t *egressTally) bool {
		window := egressDeniedWindow
		if t.key.allowed {
			window = egressAllowedWindow
		}
		return !now.Before(t.first.Add(window))
	}))
}

// flushEgress is FlushEgress for the platform's own loop, which logs what
// it could not write: those requests are not recorded.
func (p *Platform) flushEgress(all bool) {
	if err := p.FlushEgress(all); err != nil {
		p.log.Warn("platform: egress requests were not audited", "error", err)
	}
}

// writeEgress writes one record per tally: allowed as succeeded, refused as
// failed, attempted at the first request and finished at the last. The
// run's agent and conversation are added when the run is known.
func (p *Platform) writeEgress(tallies []*egressTally) error {
	var errs []error
	for _, t := range tallies {
		actor, change := p.egressChange(t)
		var result error
		if !t.key.allowed {
			result = errors.New("egress refused")
		}
		if err := p.Audit.Observed(t.key.tenant, actor, change, t.first, t.last, result); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (p *Platform) egressChange(t *egressTally) (string, audit.Change) {
	actor := egressActor
	id := t.key.host + ":" + strconv.Itoa(t.key.port)
	if t.key.host == "" {
		id = egressOtherHosts
	}
	change := audit.Change{
		Action:   AuditEgressAction,
		Resource: AuditEgressResource,
		ID:       id,
		Rule:     "run egress ceiling",
		After: map[string]string{
			"allowed":  strconv.FormatBool(t.key.allowed),
			"run":      t.key.run,
			"requests": strconv.Itoa(t.requests),
			"method":   t.methods.join(","),
		},
	}
	if t.key.host != "" {
		change.After["host"], change.After["port"] = t.key.host, strconv.Itoa(t.key.port)
	} else {
		change.After["hosts"] = t.others.join(",")
	}
	if len(t.injected.values) > 0 {
		change.After["injected"] = t.injected.join(",")
	}
	if len(t.reasons.values) > 0 {
		change.After["reason"] = t.reasons.join("; ")
	}
	if p.Runs != nil && t.key.run != "" {
		if r, err := p.Runs.Get(t.key.tenant, t.key.run); err == nil {
			change.Agent, change.Thread, change.Project = r.Agent, r.Thread, r.Project
			if r.Agent != "" {
				actor = "agent:" + r.Agent
			}
		}
	}
	return actor, change
}
