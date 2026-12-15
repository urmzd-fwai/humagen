package runschema_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/urmzd/humagen-sdk/durable/run"

	"github.com/urmzd/humagen/internal/runschema"
)

// RetainEnded drops a run that ended before the retention, with its records
// and its settled queue row, oldest first and at most the limit a call. It
// keeps what the ledger and the queue still need: a pending run, a run that
// ended since, a run the queue still holds as ready, and a run a pending run
// is the parent or a child of. A run dropped can be accepted again.
func TestRetainEndedDropsOnlyWhatNothingNeeds(t *testing.T) {
	ctx := context.Background()
	pool := newPool(t)
	l, q, err := runschema.Open(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	old := now.Add(-200 * 24 * time.Hour)
	accept := func(id, parent string, at time.Time) {
		t.Helper()
		if err := l.Accept(ctx, run.Run{ID: id, Name: "turn", Status: run.StatusPending, Input: []byte(`{}`), ParentRunID: parent, CreatedAt: at}); err != nil {
			t.Fatal(err)
		}
	}
	complete := func(id string, status run.RunStatus) {
		t.Helper()
		if err := l.Complete(ctx, id, 1, run.Result{Status: status}); err != nil {
			t.Fatal(err)
		}
	}
	ended := func(id, parent string, at time.Time, status run.RunStatus) {
		t.Helper()
		accept(id, parent, at)
		complete(id, status)
	}

	ended("done-a", "", old, run.StatusSucceeded)
	ended("done-b", "", old.Add(time.Minute), run.StatusFailed)
	if _, err := l.Record(ctx, run.Record{RunID: "done-a", Key: "step#0", Kind: run.KindActivity, Name: "step", Status: run.RecordOK, Output: []byte(`1`), RecordedAt: old}); err != nil {
		t.Fatal(err)
	}
	// Claimed, then settled: the row the fence was kept in.
	if err := q.Enqueue(ctx, "done-a", 0); err != nil {
		t.Fatal(err)
	}
	it, _, err := q.Claim(ctx, time.Minute)
	if err != nil || it.RunID != "done-a" {
		t.Fatalf("claim = %+v, %v", it, err)
	}
	if err := q.Settle(ctx, it); err != nil {
		t.Fatal(err)
	}
	accept("pending", "", old)
	ended("young", "", now.Add(time.Hour), run.StatusSucceeded)
	ended("ended-late", "", old, run.StatusSucceeded)
	if _, err := pool.Exec(ctx, `UPDATE `+runschema.RunsTable+` SET envelope = jsonb_set(envelope, '{CompletedAt}', to_jsonb($2::text)) WHERE run_id = $1`,
		"ended-late", now.Add(time.Hour).Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	ended("queued", "", old, run.StatusSucceeded)
	if err := q.Enqueue(ctx, "queued", 0); err != nil {
		t.Fatal(err)
	}
	accept("parked-parent", "", old)
	ended("child-of-parked", "parked-parent", old, run.StatusSucceeded)
	ended("parent-of-parked", "", old, run.StatusSucceeded)
	accept("parked-child", "parent-of-parked", old)

	before := now.Add(30 * time.Minute)
	if n, err := l.RetainEnded(ctx, before, 1); err != nil || n != 1 {
		t.Fatalf("one at a time = %d, %v", n, err)
	}
	if n, err := l.RetainEnded(ctx, before, 100); err != nil || n != 1 {
		t.Fatalf("the rest = %d, %v", n, err)
	}
	if n, err := l.RetainEnded(ctx, before, 100); err != nil || n != 0 {
		t.Fatalf("again = %d, %v", n, err)
	}
	for _, id := range []string{"done-a", "done-b"} {
		if _, err := l.GetRun(ctx, id); !errors.Is(err, run.ErrNotFound) {
			t.Fatalf("%s after retention = %v, want ErrNotFound", id, err)
		}
	}
	for _, id := range []string{"pending", "young", "ended-late", "queued", "parked-parent", "child-of-parked", "parent-of-parked", "parked-child"} {
		if _, err := l.GetRun(ctx, id); err != nil {
			t.Fatalf("%s was dropped: %v", id, err)
		}
	}
	if n := count(t, pool, `SELECT count(*) FROM `+runschema.RecordsTable+` WHERE run_id = 'done-a'`); n != 0 {
		t.Fatalf("a dropped run's records = %d", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM `+runschema.QueueTable+` WHERE run_id = 'done-a'`); n != 0 {
		t.Fatalf("a dropped run's queue row = %d", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM `+runschema.QueueTable+` WHERE run_id = 'queued' AND ready_at IS NOT NULL`); n != 1 {
		t.Fatalf("a queued run's row = %d", n)
	}

	// The queued run is claimed and settled; the next pass drops it.
	it, _, err = q.Claim(ctx, time.Minute)
	if err != nil || it.RunID != "queued" {
		t.Fatalf("claim = %+v, %v", it, err)
	}
	if err := q.Settle(ctx, it); err != nil {
		t.Fatal(err)
	}
	// The parked parent ends: it and its child go with the next pass. The
	// parent of a run still parked stays.
	complete("parked-parent", run.StatusSucceeded)
	if n, err := l.RetainEnded(ctx, before, 100); err != nil || n != 3 {
		t.Fatalf("after the queue settled and the parent ended = %d, %v", n, err)
	}
	for _, id := range []string{"queued", "parked-parent", "child-of-parked"} {
		if _, err := l.GetRun(ctx, id); !errors.Is(err, run.ErrNotFound) {
			t.Fatalf("%s after its pass = %v, want ErrNotFound", id, err)
		}
	}
	if _, err := l.GetRun(ctx, "parent-of-parked"); err != nil {
		t.Fatalf("the parent of a parked run was dropped: %v", err)
	}

	// A dropped run's id is free: accepting it again starts a run.
	accept("done-a", "", now)
	if r, err := l.GetRun(ctx, "done-a"); err != nil || r.Status != run.StatusPending {
		t.Fatalf("accepted again = %+v, %v", r, err)
	}
}

func count(t *testing.T, pool *pgxpool.Pool, sql string) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), sql).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}
