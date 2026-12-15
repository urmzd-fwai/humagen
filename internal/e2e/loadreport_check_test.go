package e2e

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestLoadPercentileIsNearestRank(t *testing.T) {
	var all []time.Duration
	for i := 1; i <= 100; i++ {
		all = append(all, time.Duration(i)*time.Millisecond)
	}
	s := summarize(all)
	if s.N != 100 || s.P50 != 50*time.Millisecond || s.P95 != 95*time.Millisecond || s.P99 != 99*time.Millisecond || s.Max != 100*time.Millisecond {
		t.Fatalf("summary of 1..100 ms = %+v", s)
	}
	if one := summarize([]time.Duration{7}); one.P50 != 7 || one.P99 != 7 {
		t.Fatalf("summary of one = %+v", one)
	}
	if none := summarize(nil); none.N != 0 || none.P95 != 0 {
		t.Fatalf("summary of none = %+v", none)
	}
}

func TestLoadReadsThePrometheusTextFormat(t *testing.T) {
	text := `# HELP humagen_db_statements_total Statements sent.
# TYPE humagen_db_statements_total counter
humagen_db_statements_total{op="select",table="humagen_state",namespace="threads"} 120
humagen_db_statements_total{op="insert",table="humagen_state",namespace="a,b \"c\""} 3
humagen_db_pool_connections{state="max"} 10
humagen_db_pool_connections{state="acquired"} 4 1734200000000
humagen_db_statement_duration_seconds_sum{op="select",table="humagen_state"} 1.5e-01
go_goroutines 42
not a metric line
`
	ms := parseMetrics(strings.NewReader(text))
	if got := sumOf(ms, "humagen_db_statements_total", nil); got != 123 {
		t.Errorf("statements = %v, want 123", got)
	}
	if got := sumOf(ms, "humagen_db_statements_total", map[string]string{"namespace": `a,b "c"`}); got != 3 {
		t.Errorf("statements in the quoted namespace = %v, want 3", got)
	}
	if got := sumOf(ms, "humagen_db_pool_connections", map[string]string{"state": "acquired"}); got != 4 {
		t.Errorf("acquired = %v, want 4 (the timestamp is not the value)", got)
	}
	if got := sumOf(ms, "humagen_db_statement_duration_seconds_sum", nil); got != 0.15 {
		t.Errorf("duration sum = %v, want 0.15", got)
	}
	if got := sumOf(ms, "go_goroutines", nil); got != 42 {
		t.Errorf("goroutines = %v, want 42", got)
	}
	if has(ms, "not") {
		t.Error("a line that does not read was kept")
	}
}

func TestLoadTopTablesAreTheWindowsDelta(t *testing.T) {
	before := [][]metric{{{Name: "humagen_db_statements_total", Labels: map[string]string{"op": "select", "table": "humagen_state", "namespace": "threads"}, Value: 100}}}
	after := [][]metric{{
		{Name: "humagen_db_statements_total", Labels: map[string]string{"op": "select", "table": "humagen_state", "namespace": "threads"}, Value: 400},
		{Name: "humagen_db_statements_total", Labels: map[string]string{"op": "insert", "table": "orchestration_runs"}, Value: 50},
	}}
	got := topTables(before, after, 1)
	if len(got) != 1 || got[0].Name != "select humagen_state (threads)" || got[0].N != 300 {
		t.Fatalf("top tables = %+v, want the threads selects at 300", got)
	}
}

// The console reads its lists again only for an event the runs it holds do
// not already show (apps/console/src/runsRead.ts); the driver must judge the
// same way, or it would send traffic the console does not.
func TestLoadReflectsJudgesEventsAsTheConsoleDoes(t *testing.T) {
	held := []runRef{{ID: "r1", UpdatedAt: "2026-12-14T10:00:00.123456789Z"}}
	for _, tc := range []struct {
		name string
		held []runRef
		e    streamEvent
		want bool
	}{
		{"nothing held", nil, streamEvent{Run: "r1", Time: "2026-12-14T10:00:00Z"}, false},
		{"a run not held", held, streamEvent{Run: "r2", Time: "2026-12-14T09:00:00Z"}, false},
		{"an older event", held, streamEvent{Run: "r1", Time: "2026-12-14T10:00:00.1Z"}, true},
		{"the same instant", held, streamEvent{Run: "r1", Time: "2026-12-14T10:00:00.123456789Z"}, true},
		{"a nanosecond later", held, streamEvent{Run: "r1", Time: "2026-12-14T10:00:00.12345679Z"}, false},
		{"no run", held, streamEvent{Time: "2026-12-14T09:00:00Z"}, false},
		{"a time that does not read", held, streamEvent{Run: "r1", Time: "soon"}, false},
	} {
		if got := reflects(tc.held, tc.e); got != tc.want {
			t.Errorf("%s: reflects = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestLoadCountsRefusedWork(t *testing.T) {
	for _, tc := range []struct {
		rt     route
		status int
		code   string
		want   bool
	}{
		{rStart, 429, "post_rate_limit", true},
		{rStart, 429, "", true},
		{rPost, 503, "draining", true},
		{rPost, 0, "no answer", true},
		{rPost, 400, "invalid", false},
		{rMe, 429, "project_limit", true},
		{rRuns, 500, "internal", false},
		{rRuns, 507, "audit_capacity", true},
	} {
		if got := refusal(tc.rt, tc.status, tc.code); got != tc.want {
			t.Errorf("refusal(%s, %d, %q) = %v, want %v", tc.rt.Name, tc.status, tc.code, got, tc.want)
		}
	}
	rec := newRecorder([]route{rStart})
	rec.add(rStart, time.Millisecond, 201, "")
	rec.add(rStart, time.Millisecond, 429, "thread_limit")
	s := rec.summary(rStart)
	if s.Requests != 2 || s.Errors != 1 || s.Refus != 1 {
		t.Fatalf("summary = %+v, want 2 requests, 1 error, 1 refused", s)
	}
	if c := rec.codes(); len(c) != 1 || c[0].Code != "429 thread_limit" {
		t.Fatalf("codes = %+v", c)
	}
}

func TestLoadVerdictsHoldListAndPollRoutesToTheP95(t *testing.T) {
	limits := loadLimits{P95: 500 * time.Millisecond, MaxRefused: 0, MaxErrorRate: 0.001}
	fast := latencySummary{N: 1000, P95: 100 * time.Millisecond}
	slow := latencySummary{N: 1000, P95: 900 * time.Millisecond}
	routes := []routeSummary{
		{Route: "list", Class: "list", Requests: 1000, latencySummary: fast},
		{Route: "poll", Class: "poll", Requests: 1000, latencySummary: fast},
		{Route: "write", Class: "write", Requests: 1000, latencySummary: slow},
	}
	for _, v := range verdicts(limits, routes, 10, 10) {
		if !v.Pass {
			t.Errorf("%s failed with fast lists and a slow write: %s", v.Name, v.Measured)
		}
	}
	routes[1].latencySummary = slow
	routes[2].Errors, routes[2].Refus = 4, 1
	got := map[string]bool{}
	for _, v := range verdicts(limits, routes, 10, 10) {
		got[v.Name] = v.Pass
	}
	if got["p95 of every list and poll route"] || got["Refused writes"] || got["Error rate"] || !got["People signed in"] {
		t.Fatalf("verdicts = %v, want three failed (slow poll, one refused, 4 of 3000 failed) and everyone signed in", got)
	}
	for _, v := range verdicts(limits, routes[:1], 200, 100) {
		if v.Name == "People signed in" && v.Pass {
			t.Error("100 of 200 people signed in, and the run passed")
		}
	}
}

func TestLoadConfigReadsItsVariables(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	if _, run, err := loadConfigFrom(env(nil)); run || err != nil {
		t.Fatalf("no people: run=%v err=%v, want a skip", run, err)
	}
	cfg, run, err := loadConfigFrom(env(map[string]string{envPeople: "200"}))
	if !run || err != nil {
		t.Fatalf("200 people: run=%v err=%v", run, err)
	}
	if cfg.People != 200 || cfg.Replicas != 2 || cfg.Duration != 2*time.Minute || cfg.Ramp != 30*time.Second || cfg.Shared != 0.2 ||
		cfg.Limits.P95 != 500*time.Millisecond || cfg.Limits.MaxRefused != 0 || cfg.Limits.MaxErrorRate != 0.001 {
		t.Fatalf("defaults = %+v", cfg)
	}
	cfg, _, err = loadConfigFrom(env(map[string]string{envPeople: "20", envReplicas: "3", envDuration: "40s", envP95: "250ms", envMaxErrorRate: "0.01", envSeed: "7"}))
	if err != nil || cfg.Replicas != 3 || cfg.Ramp != 10*time.Second || cfg.Limits.P95 != 250*time.Millisecond || cfg.Limits.MaxErrorRate != 0.01 || cfg.Seed != 7 {
		t.Fatalf("set = %+v, %v", cfg, err)
	}
	for name, bad := range map[string]map[string]string{
		"no people":        {envPeople: "0"},
		"no duration":      {envPeople: "1", envDuration: "0s"},
		"a ramp too long":  {envPeople: "1", envDuration: "10s", envRamp: "10s"},
		"a share past one": {envPeople: "1", envMaxErrorRate: "2"},
		"a shared share":   {envPeople: "1", envShared: "-0.5"},
		"words":            {envPeople: "1", envReplicas: "two"},
	} {
		if _, _, err := loadConfigFrom(env(bad)); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestLoadReportSaysWhatFailed(t *testing.T) {
	start := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	cfg, _, _ := loadConfigFrom(func(k string) string { return map[string]string{envPeople: "20"}[k] })
	routes := []routeSummary{{Route: rRuns.Name, Class: "list", Requests: 10, latencySummary: latencySummary{N: 10, P50: time.Second, P95: 2 * time.Second, P99: 2 * time.Second, Max: 2 * time.Second}}}
	var buf bytes.Buffer
	writeLoadReport(&buf, loadResult{
		cfg: cfg, started: start, ended: start.Add(2 * time.Minute), state: "Postgres 17", people: 20, signedIn: 20,
		routes:   routes,
		replicas: []replicaSummary{{Name: "r0", Requests: 100, Statements: 1000, PoolMax: 10, HasDB: true, Window: 2 * time.Minute}},
		verdicts: verdicts(cfg.Limits, routes, 20, 20),
	})
	out := buf.String()
	for _, want := range []string{"**Result: FAIL (1 of 4 thresholds).**", "| `GET /api/v1/runs` | list | 10 | 0 | 0 | 1000 ms | **2000 ms** |", "| r0 | 100 | 0.8 | 1000 | 10.0 |"} {
		if !strings.Contains(out, want) {
			t.Errorf("the report lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "\u2014") {
		t.Error("the report has an em dash")
	}
}

func TestLoadNeedsACompletedTurn(t *testing.T) {
	if completionVerdict(0).Pass || !completionVerdict(1).Pass {
		t.Fatal("a messaging workload must observe at least one successful turn")
	}
}
