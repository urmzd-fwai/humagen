package runschema_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/urmzd/humagen-sdk/durable/run"

	"github.com/urmzd/humagen/internal/runschema"
)

// RunStatuses says the status of every run asked that the ledger holds, the
// same status a point read of each says, across more than one statement's
// worth of ids, and leaves out a run it does not hold.
func TestRunStatusesReadsManyRunsAtOnce(t *testing.T) {
	ctx := context.Background()
	pool := newPool(t)
	lgr, _, err := runschema.Open(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	n := runschema.MaxStatuses + 3
	ids := make([]string, 0, n+1)
	for i := range n {
		id := fmt.Sprintf("r%04d", i)
		ids = append(ids, id)
		if err := lgr.Accept(ctx, run.Run{ID: id, Name: "w", Input: []byte(`{}`), Status: run.StatusPending, CreatedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	if err := lgr.Complete(ctx, "r0001", 1, run.Result{Status: run.StatusSucceeded, Output: []byte(`{}`)}); err != nil {
		t.Fatal(err)
	}
	last := ids[n-1]
	if err := lgr.Complete(ctx, last, 1, run.Result{Status: run.StatusFailed, Error: "gave up"}); err != nil {
		t.Fatal(err)
	}
	ids = append(ids, "missing")

	got, err := runschema.WithStatuses(lgr, pool).RunStatuses(ctx, ids)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != n {
		t.Fatalf("read %d statuses of %d runs held", len(got), n)
	}
	if _, ok := got["missing"]; ok {
		t.Fatal("a run the ledger does not hold has a status")
	}
	for _, id := range []string{"r0000", "r0001", last} {
		one, err := lgr.GetRun(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if got[id] != one.Status {
			t.Errorf("%s: status %q, a point read says %q", id, got[id], one.Status)
		}
	}
	if got["r0001"] != run.StatusSucceeded || got[last] != run.StatusFailed || got["r0000"] != run.StatusPending {
		t.Fatalf("statuses = %q, %q, %q", got["r0000"], got["r0001"], got[last])
	}
}
