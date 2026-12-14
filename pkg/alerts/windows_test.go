package alerts

import (
	"fmt"
	"testing"
	"time"

	"github.com/urmzd/humagen-sdk/orchestration/event"

	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/runs"
)

// Failure rate and spend rules read their windows from the run index's
// rollups, and keep what they did reading run by run: the runs that started
// in the window, in the rule's scope, the open alert that keeps a rule
// quiet, and its cooldown.
func TestRulesReadTheirWindowsFromTheRunIndex(t *testing.T) {
	x := runs.NewIndex()
	now := time.Now().UTC().Truncate(time.Second)
	end := func(id, agent string, ago time.Duration, status runs.Status, micros int64) runs.Run {
		t.Helper()
		start := now.Add(-ago)
		tag := wire.NewEvent(wire.Raise{ID: id, Tenant: "acme", Agent: agent, Origin: runs.OriginAPI, Text: "go", At: start})
		if err := x.Record(id, tag, 1); err != nil {
			t.Fatal(err)
		}
		usage := &event.RunUsage{Own: event.Usage{ModelCalls: 1, Cost: &event.Cost{Micros: micros, Currency: "USD"}}}
		r, ok := x.EndRecorded("acme", id, status, "", "boom", usage, start.Add(time.Second))
		if !ok {
			t.Fatalf("%s did not end", id)
		}
		return r
	}
	// Outside the window: two hours ago, failed.
	end("old", "lead", 2*time.Hour, runs.Failed, 4_000_000)
	for i := range 3 {
		end(fmt.Sprintf("ok-%d", i), "lead", time.Duration(30+i)*time.Minute, runs.Completed, 1_000_000)
	}
	end("other", "helper", 10*time.Minute, runs.Failed, 9_000_000)

	e := NewEngine()
	_ = e.AddRule("acme", Rule{Name: "rate", Kind: FailureRate, Agent: "lead", Threshold: 40, WindowSeconds: 3600, MinRuns: 4, Severity: Critical})
	_ = e.AddRule("acme", Rule{Name: "spend", Kind: Spend, Agent: "lead", ThresholdMicros: 5_000_000, WindowSeconds: 3600, Severity: Warning})

	// Three lead runs completed in the hour, and one failing now: 25%.
	got := must(e.Evaluate(end("f-1", "lead", 0, runs.Failed, 1_000_000), x.Recent))
	if len(got) != 0 {
		t.Fatalf("1 failure in 4 runs raised %+v", got)
	}
	// A second failure: 2 of 5 runs, 40%, and $5.00 spent by lead in the hour.
	got = must(e.Evaluate(end("f-2", "lead", 0, runs.Failed, 1_000_000), x.Recent))
	if len(got) != 2 {
		t.Fatalf("raised %+v, want the rate and the spend", got)
	}
	for _, a := range got {
		switch a.Kind {
		case FailureRate:
			if a.Body != "2 of 5 runs failed in the last 1h0m0s." {
				t.Errorf("rate body = %q", a.Body)
			}
		case Spend:
			if a.Body != "5 runs cost $5.00. The rule fires at $5.00." {
				t.Errorf("spend body = %q", a.Body)
			}
		}
	}
	// While both are open, neither raises again.
	if got := must(e.Evaluate(end("f-3", "lead", 0, runs.Failed, 1_000_000), x.Recent)); len(got) != 0 {
		t.Fatalf("raised again while open: %+v", got)
	}
}
