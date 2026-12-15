package runs

import (
	"errors"
	"testing"
	"time"

	"github.com/urmzd/humagen-sdk/orchestration/runtime"

	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/call"
	"github.com/urmzd/humagen/pkg/state"
	"github.com/urmzd/humagen/pkg/state/statetest"
)

// A conversation idle since before a time is listed, the longest idle first,
// and forgetting it removes every run in it, its call trees' runs in it
// included, with its summary and its project's count. A conversation with a
// run in flight is refused, and another conversation keeps its runs.
func TestForgettingAnIdleConversationRemovesItsRuns(t *testing.T) {
	statetest.Each(t, func(t *testing.T, open func(*testing.T) state.Store) {
		x, err := Open(open(t))
		if err != nil {
			t.Fatal(err)
		}
		turn := func(id, thread string, at time.Duration) string {
			tag := wire.NewEvent(wire.Raise{ID: id, Tenant: "acme", Agent: "lead", Origin: OriginAPI, Text: "go", At: t0.Add(at), Context: map[string]string{MetaThread: thread}})
			runID := runtime.RunID("acme", tag.ID)
			if err := x.Record(runID, tag, 1); err != nil {
				t.Fatal(err)
			}
			return runID
		}
		old := turn("old-1", "th-old", 0)
		tag := wire.NewEvent(wire.Raise{ID: "old-1", Tenant: "acme", Agent: "lead", Origin: OriginAPI, Text: "go", At: t0, Context: map[string]string{MetaThread: "th-old"}})
		child, err := call.New(tag, call.Request{Key: "k", Agent: "helper", Text: "help", Mode: call.Subagent}, call.State{}, call.Limits{MaxDepth: 2, MaxFanOut: 2}, t0)
		if err != nil {
			t.Fatal(err)
		}
		childID := runtime.RunID("acme", child.ID)
		if err := x.Record(childID, child, 1); err != nil {
			t.Fatal(err)
		}
		second := turn("old-2", "th-old", time.Minute)
		busy := turn("busy-1", "th-busy", 2*time.Minute)
		recent := turn("new-1", "th-new", 48*time.Hour)
		for _, id := range []string{childID, old, second, recent} {
			if _, ended := x.End("acme", id, Completed, "done", "", t0.Add(2*time.Hour)); !ended && id != childID {
				t.Fatalf("%s did not end", id)
			}
		}
		if r, err := x.Get("acme", childID); err != nil || !r.Status.Terminal() {
			t.Fatalf("the child = %+v, %v", r, err)
		}
		var before storedCount
		if _, err := x.lookup("acme", projectKey(""), &before); err != nil || before.Threads != 3 {
			t.Fatalf("the project's count before = %+v, %v", before, err)
		}

		idle, next, err := x.IdleThreads("acme", t0.Add(24*time.Hour), "", 10)
		if err != nil || len(idle) != 2 || idle[0].ID != "th-busy" || idle[1].ID != "th-old" {
			t.Fatalf("idle = %+v, %v", idle, err)
		}
		if again, _, err := x.IdleThreads("acme", t0.Add(24*time.Hour), next, 10); err != nil || len(again) != 0 {
			t.Fatalf("idle after the last = %+v, %v", again, err)
		}
		if _, err := x.Forget("acme", "th-busy"); !errors.Is(err, ErrInFlight) {
			t.Fatalf("forgetting a conversation in flight = %v, want ErrInFlight", err)
		}
		at(x, t0.Add(49*time.Hour))
		beforeWindow, ok := x.window("acme", "", "", t0)
		if !ok || beforeWindow.Total != 5 {
			t.Fatalf("window before retention: %+v, ready %v", beforeWindow, ok)
		}
		n, err := x.Forget("acme", "th-old")
		if got, ok := x.window("acme", "", "", t0); !ok || got.Total != 2 {
			t.Fatalf("window after retention: %+v, ready %v", got, ok)
		}
		if err != nil || n != 3 {
			t.Fatalf("forget = %d, %v, want 3 runs", n, err)
		}
		for _, id := range []string{old, second, childID} {
			if _, err := x.Get("acme", id); !errors.Is(err, ErrNotFound) {
				t.Fatalf("%s after forgetting = %v", id, err)
			}
		}
		if _, err := x.Conversation("acme", "th-old"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("the forgotten conversation's turns = %v", err)
		}
		if got, err := x.ConversationSummaries("acme", []string{"th-old", "th-new", "th-busy"}); err != nil || len(got) != 2 {
			t.Fatalf("summaries = %v, %v", got, err)
		}
		if tree, err := x.Tree("acme", old); !errors.Is(err, ErrNotFound) || len(tree) != 0 {
			t.Fatalf("the forgotten call tree = %+v, %v", tree, err)
		}
		var after storedCount
		if _, err := x.lookup("acme", projectKey(""), &after); err != nil || after.Threads != 2 {
			t.Fatalf("the project's count after = %+v, %v", after, err)
		}
		if _, err := x.Get("acme", recent); err != nil {
			t.Fatalf("another conversation's run = %v", err)
		}
		if _, err := x.Get("acme", busy); err != nil {
			t.Fatalf("the conversation in flight lost its run: %v", err)
		}
		if n, err := x.Forget("acme", "th-old"); err != nil || n != 0 {
			t.Fatalf("forgetting again = %d, %v", n, err)
		}
		// A run's number is not issued again.
		next1 := turn("later", "th-later", 72*time.Hour)
		if r, _, err := x.get("acme", next1); err != nil || r.seq <= 5 {
			t.Fatalf("a run recorded after = %+v, %v", r, err)
		}
	})
}
