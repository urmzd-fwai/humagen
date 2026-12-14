package platform_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/urmzd/humagen-sdk/durable/run"
	"github.com/urmzd/humagen-sdk/orchestration/runtime"

	"github.com/urmzd/humagen/internal/platform"
	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/audit"
	"github.com/urmzd/humagen/pkg/runs"
	"github.com/urmzd/humagen/pkg/spec"
	"github.com/urmzd/humagen/pkg/threads"
)

// Retention is off unless a workspace's Platform document says otherwise:
// a workspace with none keeps every session and run however old. One that
// archives puts away the sessions nobody touched, passing over one with a
// run in flight; one that deletes removes their messages too, and its run
// retention removes an idle session's runs from the run index. Each session
// it changes has an audit record by system:retention. On memory and on
// Postgres.
func TestRetentionPutsAwayOnlyWhatAWorkspaceSays(t *testing.T) {
	eachBackend(t, func(t *testing.T, first platform.Backends, _ func() platform.Backends) {
		t0 := time.Date(2026, 1, 5, 9, 0, 0, 0, time.UTC)
		var clock atomic.Int64
		clock.Store(t0.UnixNano())
		p, err := platform.New(platform.Config{
			Backends: first, Workspace: t.TempDir(), Now: func() time.Time { return time.Unix(0, clock.Load()).UTC() },
			Retention: map[string]spec.Retention{
				"acme":   {Sessions: &spec.SessionRetention{After: "30d", Action: spec.RetainArchive}},
				"globex": {Sessions: &spec.SessionRetention{After: "30d", Action: spec.RetainDelete}, Runs: "60d"},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = p.Close() })
		start := func(tenant, text string, at time.Time) threads.Thread {
			t.Helper()
			th, _, err := p.Threads.Start(tenant, threads.Thread{Channel: "general", Visibility: threads.Shared}, threads.Message{By: "dana", Name: "Dana", Text: text}, at)
			if err != nil {
				t.Fatal(err)
			}
			return th
		}
		turn := func(tenant, id, thread string, at time.Time, ended bool) string {
			t.Helper()
			tag := wire.NewEvent(wire.Raise{ID: id, Tenant: tenant, Agent: "lead", Origin: runs.OriginAPI, Text: "go", At: at, Context: map[string]string{runs.MetaThread: thread}})
			runID := runtime.RunID(tenant, tag.ID)
			if err := p.Runs.Record(runID, tag, 1); err != nil {
				t.Fatal(err)
			}
			if ended {
				if _, ok := p.Runs.End(tenant, runID, runs.Completed, "done", "", at.Add(time.Minute)); !ok {
					t.Fatalf("%s did not end", id)
				}
			}
			return runID
		}

		acmeOld := start("acme", "old", t0)
		acmeBusy := start("acme", "busy", t0)
		turn("acme", "busy-1", acmeBusy.ID, t0, false)
		globexOld := start("globex", "old and private", t0)
		globexRun := turn("globex", "old-1", globexOld.ID, t0, true)
		initechOld := start("initech", "kept", t0)

		clock.Store(t0.Add(20 * 24 * time.Hour).UnixNano())
		acmeRecent := start("acme", "recent", t0.Add(20*24*time.Hour))
		p.RetainHistory()
		for _, c := range []struct{ tenant, id string }{{"acme", acmeOld.ID}, {"globex", globexOld.ID}} {
			if th, err := p.Threads.Get(c.tenant, c.id); err != nil || th.Archive != nil {
				t.Fatalf("%s/%s was put away before its time: %+v, %v", c.tenant, c.id, th.Archive, err)
			}
		}

		clock.Store(t0.Add(40 * 24 * time.Hour).UnixNano())
		p.RetainHistory()
		th, err := p.Threads.Get("acme", acmeOld.ID)
		if err != nil || th.Archive == nil || th.Archive.Deleted != nil || th.Archive.By != "system:retention" {
			t.Fatalf("acme's idle session = %+v, %v, want it archived by retention", th.Archive, err)
		}
		if msgs, _, err := p.Threads.Messages("acme", acmeOld.ID, "", 0); err != nil || len(msgs) != 1 {
			t.Fatalf("an archived session's messages = %d, %v", len(msgs), err)
		}
		for _, id := range []string{acmeBusy.ID, acmeRecent.ID} {
			if th, err := p.Threads.Get("acme", id); err != nil || th.Archive != nil {
				t.Fatalf("acme's %s = %+v, %v, want it kept", id, th.Archive, err)
			}
		}
		th, err = p.Threads.Get("globex", globexOld.ID)
		if err != nil || th.Archive == nil || th.Archive.Deleted == nil || th.Archive.DeletedBy != "system:retention" {
			t.Fatalf("globex's idle session = %+v, %v, want it deleted by retention", th.Archive, err)
		}
		if msgs, _, err := p.Threads.Messages("globex", globexOld.ID, "", 0); err != nil || len(msgs) != 0 {
			t.Fatalf("a deleted session's messages = %d, %v", len(msgs), err)
		}
		if th, err := p.Threads.Get("initech", initechOld.ID); err != nil || th.Archive != nil {
			t.Fatalf("a workspace with no retention lost its session: %+v, %v", th.Archive, err)
		}
		// Its runs are younger than 60 days: they stay.
		if _, err := p.Runs.Get("globex", globexRun); err != nil {
			t.Fatalf("globex's run before its time = %v", err)
		}
		// A second pass changes nothing more.
		p.RetainHistory()

		clock.Store(t0.Add(70 * 24 * time.Hour).UnixNano())
		p.RetainHistory()
		if _, err := p.Runs.Get("globex", globexRun); !errors.Is(err, runs.ErrNotFound) {
			t.Fatalf("globex's idle session's run = %v, want it gone from the run index", err)
		}
		if sum, err := p.Runs.ConversationSummary("globex", globexOld.ID); err != nil || sum.ID != "" {
			t.Fatalf("globex's idle session's summary = %+v, %v", sum, err)
		}

		recorded := func(tenant string) map[string]string {
			t.Helper()
			now := time.Unix(0, clock.Load()).UTC()
			recs, err := p.Audit.List(tenant, audit.Query{Actor: "system:retention", From: now.Add(-audit.MaxWindow + time.Hour), To: now.Add(time.Hour)}, nil)
			if err != nil {
				t.Fatal(err)
			}
			out := map[string]string{}
			for _, r := range recs {
				if r.Outcome != audit.Succeeded || r.Resource != "session" {
					t.Fatalf("a retention record = %+v", r)
				}
				out[r.Change.ID] += r.Action + " "
			}
			return out
		}
		// By now the recent session went untouched for 50 days too.
		if got := recorded("acme"); len(got) != 2 || got[acmeOld.ID] != "archive " || got[acmeRecent.ID] != "archive " {
			t.Fatalf("acme's audit = %v", got)
		}
		if got := recorded("globex"); len(got) != 1 || got[globexOld.ID] != "forget_runs delete " {
			t.Fatalf("globex's audit = %v", got)
		}
		if got := recorded("initech"); len(got) != 0 {
			t.Fatalf("initech's audit = %v", got)
		}
	})
}

// The run ledger drops a run that ended longer ago than its retention on
// Postgres, keeps a pending run, and keeps everything when the retention is
// off. The memory ledger keeps its runs: they end with its process.
func TestTheLedgerDropsRunsThatEndedLongAgo(t *testing.T) {
	eachBackend(t, func(t *testing.T, first platform.Backends, _ func() platform.Backends) {
		ctx := context.Background()
		now := time.Now().UTC()
		var clock atomic.Int64
		clock.Store(now.UnixNano())
		open := func(keep time.Duration) *platform.Platform {
			p, err := platform.New(platform.Config{Backends: first, Workspace: t.TempDir(), LedgerRetention: keep, Now: func() time.Time { return time.Unix(0, clock.Load()).UTC() }})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = p.Close() })
			return p
		}
		if err := first.Ledger.Accept(ctx, run.Run{ID: "ended", Name: "turn", Status: run.StatusPending, Input: []byte(`{}`), CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
		if err := first.Ledger.Complete(ctx, "ended", 1, run.Result{Status: run.StatusSucceeded}); err != nil {
			t.Fatal(err)
		}
		if err := first.Ledger.Accept(ctx, run.Run{ID: "parked", Name: "turn", Status: run.StatusPending, Input: []byte(`{}`), CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
		getter := first.Ledger.(interface {
			GetRun(context.Context, string) (run.Run, error)
		})

		clock.Store(now.Add(100 * 24 * time.Hour).UnixNano())
		open(0).RetainLedger()
		if _, err := getter.GetRun(ctx, "ended"); err != nil {
			t.Fatalf("retention off dropped a run: %v", err)
		}
		open(90 * 24 * time.Hour).RetainLedger()
		_, err := getter.GetRun(ctx, "ended")
		if postgres := first.Outbox != nil; postgres && !errors.Is(err, run.ErrNotFound) {
			t.Fatalf("a run that ended 100 days ago on Postgres = %v, want it dropped", err)
		} else if !postgres && err != nil {
			t.Fatalf("the memory ledger dropped a run: %v", err)
		}
		if _, err := getter.GetRun(ctx, "parked"); err != nil {
			t.Fatalf("a pending run was dropped: %v", err)
		}
	})
}
