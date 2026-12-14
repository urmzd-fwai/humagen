package journal

import (
	"encoding/json"
	"testing"

	"github.com/urmzd/humagen-sdk/orchestration/event"
)

// A run that failed before the Humagen rename left journal rows whose error
// names the old runtime: its durable activity, fiber.turn.agent.v2, and its
// Go package path. The rows are never rewritten. They still read by run, by
// query and as a trace, and the failure renders as it did: the error's last
// line as the entry's detail, the whole error on the run's span.
func TestAFailureFromBeforeTheRenameStillReads(t *testing.T) {
	const cause = "durable: fiber.turn.agent.v2 r-legacy-1: github.com/urmzd/fiber/runtime: model unavailable"
	const failure = "orchestration/runtime: run r-legacy-1\n" + cause
	j := New(0)
	for _, raw := range []string{
		`{"id":"e1","source":"github:acme","type":"run.started.v1","channel":"github://urmzd/humagen","time":"2026-11-01T00:00:00Z","hops":0,"tenant":"acme","run":"r-legacy-1","seq":1,"agent":"reviewer","version":"3.0.0","data":{"attempt":1}}`,
		`{"id":"e2","source":"github:acme","type":"run.failed.v1","channel":"github://urmzd/humagen","time":"2026-11-01T00:00:05Z","hops":0,"tenant":"acme","run":"r-legacy-1","seq":2,"agent":"reviewer","version":"3.0.0","data":{"attempt":1,"error":` + quote(t, failure) + `,"terminal":true}}`,
	} {
		var e event.Envelope
		if err := json.Unmarshal([]byte(raw), &e); err != nil {
			t.Fatal(err)
		}
		byTime, byRun := keys(e, []byte(raw))
		if err := j.append("acme", byTime, byRun, stored{Event: []byte(raw), Origin: "github"}); err != nil {
			t.Fatal(err)
		}
	}

	got := events(t, j, "acme", "r-legacy-1")
	if len(got) != 2 {
		t.Fatalf("events = %+v", got)
	}
	if f, ok := got[1].Data.(event.Failed); !ok || f.Error != failure || !f.Terminal {
		t.Fatalf("the failure reads as %#v", got[1].Data)
	}

	entries := query(t, j, Query{Tenant: "acme", Type: event.TypeFailed})
	if len(entries) != 1 || entries[0].Detail != cause || entries[0].Origin != "github" || entries[0].Rev != 3 {
		t.Fatalf("query = %+v", entries)
	}

	var run *Span
	for _, s := range traced(t, j, "acme", "r-legacy-1") {
		if s.Kind == SpanRun {
			run = &s
		}
	}
	if run == nil || run.Error != failure || run.End.IsZero() {
		t.Fatalf("run span = %+v", run)
	}
}

func quote(t *testing.T, s string) string {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
