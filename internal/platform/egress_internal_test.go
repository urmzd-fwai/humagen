package platform

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	sdktypes "github.com/urmzd/humagen-sdk/agent/types"
	"github.com/urmzd/humagen-sdk/sandbox/isolate/egress"

	"github.com/urmzd/humagen-sdk/orchestration/isolation"
	"github.com/urmzd/humagen/pkg/audit"
	"github.com/urmzd/humagen/pkg/personctx"
	"github.com/urmzd/humagen/pkg/runctx"
	runsettings "github.com/urmzd/humagen/pkg/settings"
)

// A run's instance is granted the hosts its pinned egress ceiling allows,
// and nothing when no level opened egress or the context cannot be read.
func TestARunsInstanceIsGrantedItsEgressCeiling(t *testing.T) {
	ws := runsettings.Layer{Ceilings: runsettings.Ceilings{Egress: []string{"api.github.com", "*.pypi.org"}}}
	project := runsettings.Layer{Ceilings: runsettings.Ceilings{Egress: []string{"files.pypi.org", "api.github.com"}}}
	req := requestWith(t, runctx.New("ada", runsettings.Resolve(ws, project), personctx.Context{}))
	if got := egressHosts(req); !slices.Equal(got, []string{"api.github.com", "files.pypi.org"}) {
		t.Fatalf("hosts = %q", got)
	}
	p := &Platform{}
	if got := p.runInstances(t.Context(), req).Request().Egress; !slices.Equal(got, []string{"api.github.com", "files.pypi.org"}) {
		t.Fatalf("the run's request = %q", got)
	}
	if got := egressHosts(requestWith(t, runctx.New("ada", runsettings.Resolve(runsettings.Layer{}), personctx.Context{}))); len(got) != 0 {
		t.Fatalf("no level opened egress, hosts = %q", got)
	}
	bad := requestWith(t, runctx.Context{})
	for k := range bad.Meta {
		bad.Meta[k] = "{"
	}
	if got := egressHosts(bad); got == nil || len(got) != 0 {
		t.Fatalf("an unreadable context = %q", got)
	}
}

// The shell tells the model which hosts it may reach only when the sandbox
// has a gate and the run has hosts; otherwise it says there is no network.
func TestTheShellSaysWhatItCanReach(t *testing.T) {
	ws := runsettings.Layer{Ceilings: runsettings.Ceilings{Egress: []string{"api.github.com"}}}
	req := requestWith(t, runctx.New("ada", runsettings.Resolve(ws), personctx.Context{}))
	describe := func(p *Platform) string { return p.shellTool(req, nil).(*sdktypes.ToolFunc).Def.Description }
	with := describe(&Platform{cfg: Config{Sandbox: isolation.Sandbox{Egress: true}}})
	if !strings.Contains(with, "api.github.com") || strings.Contains(with, "no network") {
		t.Fatalf("with a gate: %s", with)
	}
	without := describe(&Platform{})
	if !strings.Contains(without, "The sandbox has no network and is destroyed when the run ends; files") {
		t.Fatalf("without a gate: %s", without)
	}
}

// A run's decisions reach the audit log for its tenant when its instance is
// destroyed: one record per destination and outcome, allowed as succeeded,
// refused as failed with its reason. A decision with no tenant is not.
func TestEgressDecisionsAreAudited(t *testing.T) {
	store, err := audit.Open(nil)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 10, 30, 9, 0, 0, 0, time.UTC)
	p := &Platform{Audit: store, now: func() time.Time { return at }}
	req := isolation.Request{Tenant: "acme", Run: "r1"}
	if err := p.AuditEgress(req, egress.Decision{Grant: "i1", Method: "CONNECT", Host: "api.github.com", Port: 443, Allowed: true}); err != nil {
		t.Fatal(err)
	}
	if err := p.AuditEgress(req, egress.Decision{Grant: "i1", Method: "GET", Host: "evil.example", Port: 80, Reason: "no rule allows evil.example:80"}); err != nil {
		t.Fatal(err)
	}
	if err := p.AuditEgress(isolation.Request{}, egress.Decision{Host: "x", Port: 80}); err != nil {
		t.Fatal(err)
	}
	window := audit.Query{Resource: AuditEgressResource, From: at.Add(-time.Hour), To: at.Add(time.Hour), Limit: 10}
	if rows, _ := store.List("acme", window, nil); len(rows) != 0 {
		t.Fatalf("written before the run ended: %+v", rows)
	}
	if err := p.EndEgress(req); err != nil {
		t.Fatal(err)
	}
	rows, err := store.List("acme", window, func(audit.Record) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("rows = %+v", rows)
	}
	byHost := map[string]audit.Record{}
	for _, r := range rows {
		byHost[r.After["host"]] = r
	}
	ok, denied := byHost["api.github.com"], byHost["evil.example"]
	if ok.Outcome != audit.Succeeded || ok.Action != AuditEgressAction || ok.Change.ID != "api.github.com:443" || ok.After["run"] != "r1" || ok.After["requests"] != "1" || ok.After["method"] != "CONNECT" || ok.Actor != egressActor {
		t.Fatalf("allowed = %+v", ok)
	}
	if denied.Outcome != audit.Failed || denied.After["reason"] != "no rule allows evil.example:80" || denied.After["allowed"] != "false" {
		t.Fatalf("denied = %+v", denied)
	}
}

// A run that makes many requests writes records bounded by its
// destinations and its length, never by its requests: twenty thousand
// requests over five minutes, to three allowed hosts, one refused host and
// two hundred other refused hosts, are counted whole in a few records.
func TestAnEgressHeavyRunWritesABoundedNumberOfRecords(t *testing.T) {
	store, err := audit.Open(nil)
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	now := t0
	p := &Platform{Audit: store, now: func() time.Time { return now }}
	req := isolation.Request{Tenant: "acme", Run: "r1"}
	const requests = 20000
	const duration = 5 * time.Minute
	allowed := []string{"pypi.org", "files.pythonhosted.org", "api.github.com"}
	for i := range requests {
		now = t0.Add(duration * time.Duration(i) / requests)
		var d egress.Decision
		switch {
		case i%4 != 0:
			d = egress.Decision{Method: "CONNECT", Host: allowed[i%3], Port: 443, Allowed: true}
		case i%8 == 0:
			d = egress.Decision{Method: "CONNECT", Host: "blocked.example", Port: 443, Reason: "host not allowed"}
		default:
			d = egress.Decision{Method: "GET", Host: fmt.Sprintf("h%03d.example", i/4%200), Port: 80, Reason: "host not allowed"}
		}
		if err := p.AuditEgress(req, d); err != nil {
			t.Fatal(err)
		}
		// The platform's loop writes what is due every egressFlushEvery.
		if i%(requests/int(duration/egressFlushEvery)) == 0 {
			if err := p.FlushEgress(false); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := p.EndEgress(req); err != nil {
		t.Fatal(err)
	}
	rows, err := store.List("acme", audit.Query{From: t0.Add(-time.Minute), To: t0.Add(time.Hour), Limit: audit.MaxRows}, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Each window holds at most maxEgressDestinations refused destinations
	// and the run's other hosts; allowed ones fit one window.
	windows := int(duration/egressDeniedWindow) + 1
	bound := len(allowed) + windows*(maxEgressDestinations+1)
	if len(rows) > bound {
		t.Fatalf("%d records for %d requests, want at most %d", len(rows), requests, bound)
	}
	total := 0
	for _, r := range rows {
		n, err := strconv.Atoi(r.After["requests"])
		if err != nil || n < 1 || r.After["run"] != "r1" || r.FinishedAt.Before(r.At) {
			t.Fatalf("record = %+v", r)
		}
		total += n
		if (r.After["allowed"] == "true") != (r.Outcome == audit.Succeeded) {
			t.Fatalf("outcome = %+v", r)
		}
		if r.Change.ID == egressOtherHosts && (r.After["hosts"] == "" || r.After["host"] != "") {
			t.Fatalf("other hosts = %+v", r)
		}
	}
	if total != requests {
		t.Fatalf("the records count %d requests, want %d", total, requests)
	}
	t.Logf("%d requests over %s wrote %d records (at most %d)", requests, duration, len(rows), bound)
}

// What a run counted is written when its window passes, a minute for
// refused requests and ten for allowed ones, or when the run ends, and
// everything left when the platform closes.
func TestEgressWaitsForItsWindowOrItsRunsEnd(t *testing.T) {
	store, err := audit.Open(nil)
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	now := t0
	p := &Platform{Audit: store, now: func() time.Time { return now }}
	held := func() int {
		t.Helper()
		rows, err := store.List("acme", audit.Query{From: t0.Add(-time.Hour), To: t0.Add(time.Hour)}, nil)
		if err != nil {
			t.Fatal(err)
		}
		return len(rows)
	}
	one, two := isolation.Request{Tenant: "acme", Run: "r1"}, isolation.Request{Tenant: "acme", Run: "r2"}
	for _, d := range []egress.Decision{{Host: "a.example", Port: 443, Allowed: true}, {Host: "b.example", Port: 443}} {
		if err := p.AuditEgress(one, d); err != nil {
			t.Fatal(err)
		}
	}
	if err := p.AuditEgress(two, egress.Decision{Host: "c.example", Port: 443, Allowed: true}); err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		at   time.Duration
		want int
	}{{30 * time.Second, 0}, {time.Minute, 1}, {9 * time.Minute, 1}, {10 * time.Minute, 3}} {
		now = t0.Add(step.at)
		if err := p.FlushEgress(false); err != nil {
			t.Fatal(err)
		}
		if got := held(); got != step.want {
			t.Fatalf("at %s: %d records, want %d", step.at, got, step.want)
		}
	}
	if err := p.AuditEgress(two, egress.Decision{Host: "c.example", Port: 443, Allowed: true}); err != nil {
		t.Fatal(err)
	}
	if err := p.AuditEgress(one, egress.Decision{Host: "a.example", Port: 443, Allowed: true}); err != nil {
		t.Fatal(err)
	}
	if err := p.EndEgress(two); err != nil || held() != 4 {
		t.Fatalf("after r2 ended: %d records, %v", held(), err)
	}
	if err := p.Close(); err != nil || held() != 5 {
		t.Fatalf("after closing: %d records, %v", held(), err)
	}
}

// One process holds at most maxEgressTallies: the decision that would start
// one more writes every tally first.
func TestEgressTalliesAreBoundedInAProcess(t *testing.T) {
	store, err := audit.Open(nil)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	p := &Platform{Audit: store, now: func() time.Time { return at }}
	for i := range maxEgressTallies + 1 {
		if err := p.AuditEgress(isolation.Request{Tenant: "acme", Run: fmt.Sprintf("r%04d", i)}, egress.Decision{Host: "a.example", Port: 443, Allowed: true}); err != nil {
			t.Fatal(err)
		}
	}
	p.egress.mu.Lock()
	open := len(p.egress.open)
	p.egress.mu.Unlock()
	if n, _, err := store.Held("acme"); err != nil || n != maxEgressTallies || open != 1 {
		t.Fatalf("%d records written and %d tallies held, %v", n, open, err)
	}
}
