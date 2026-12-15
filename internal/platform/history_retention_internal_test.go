package platform

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/urmzd/humagen-sdk/orchestration/runtime"

	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/runs"
)

// A run the ledger holds no row of, that the run index says ended longer ago
// than the ledger keeps a run, was dropped for its age: a session's files
// are not busy for it. One that ended since, or with the ledger keeping
// every run, still is, as a run not yet accepted would be.
func TestARunTheLedgerDroppedLeavesItsSessionIdle(t *testing.T) {
	now := time.Now().UTC()
	clock := now
	for name, tc := range map[string]struct {
		keep time.Duration
		at   time.Duration
		busy bool
	}{
		"ended past the retention":   {keep: 90 * 24 * time.Hour, at: 100 * 24 * time.Hour},
		"ended within the retention": {keep: 90 * 24 * time.Hour, at: 30 * 24 * time.Hour, busy: true},
		"the ledger keeps every run": {keep: 0, at: 100 * 24 * time.Hour, busy: true},
	} {
		t.Run(name, func(t *testing.T) {
			p, err := New(Config{Workspace: t.TempDir(), LedgerRetention: tc.keep, Now: func() time.Time { return clock }})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = p.Close() })
			clock = now
			tag := wire.NewEvent(wire.Raise{ID: "old", Tenant: "acme", Agent: "lead", Origin: runs.OriginAPI, Text: "go", At: now, Context: map[string]string{runs.MetaThread: "th-0123456789abcdef"}})
			id := runtime.RunID("acme", tag.ID)
			if err := p.Runs.Record(id, tag, 1); err != nil {
				t.Fatal(err)
			}
			if _, ok := p.Runs.End("acme", id, runs.Completed, "done", "", now); !ok {
				t.Fatal("the run did not end")
			}
			clock = now.Add(tc.at)
			err = p.workspaceIdle(context.Background(), "acme", "th-0123456789abcdef")
			if busy := errors.Is(err, ErrWorkspaceBusy); busy != tc.busy || err != nil && !busy {
				t.Fatalf("idle = %v, want busy %v", err, tc.busy)
			}
		})
	}
}
