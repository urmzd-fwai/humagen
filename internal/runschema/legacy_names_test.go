package runschema_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/urmzd/humagen-sdk/durable/run"
	"github.com/urmzd/humagen-sdk/orchestration/runtime"

	"github.com/urmzd/humagen/internal/runschema"
)

// A run recorded before the Humagen rename carries the old runtime's
// activity names: its workflow name, its records' keys and its error. The
// ledger reads such a run as it reads any other, by GetRun and by Load, with
// every name as stored. It is ended and is not a turn by today's name, so
// the platform's turn readers skip it rather than decode its input.
func TestARunRecordedBeforeTheRenameStillReads(t *testing.T) {
	ctx := context.Background()
	lgr, _, err := runschema.Open(ctx, newPool(t))
	if err != nil {
		t.Fatal(err)
	}
	const (
		id       = "r-legacy-1"
		workflow = "fiber.turn.v2"
		key      = "fiber.turn.agent.v2#0"
		failure  = "durable: fiber.turn.agent.v2 r-legacy-1: github.com/urmzd/fiber/runtime: model unavailable"
	)
	if err := lgr.Accept(ctx, run.Run{ID: id, Name: workflow, Input: []byte(`{}`), Status: run.StatusPending, CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if _, err := lgr.Record(ctx, run.Record{RunID: id, Key: key, Kind: run.KindActivity, Name: "fiber.turn.agent.v2", Status: run.RecordFailed, Error: failure}); err != nil {
		t.Fatal(err)
	}
	if err := lgr.Complete(ctx, id, 1, run.Result{Status: run.StatusFailed, Error: failure}); err != nil {
		t.Fatal(err)
	}

	got, err := lgr.GetRun(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != workflow || got.Status != run.StatusFailed || got.Error != failure {
		t.Fatalf("run = %+v", got)
	}
	if !got.Status.Terminal() || got.Name == runtime.ActivityTurn {
		t.Fatalf("run %+v would be read as a turn", got)
	}

	_, recs, err := lgr.Load(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 1 || recs[0].Key != key || recs[0].Status != run.RecordFailed || !strings.Contains(recs[0].Error, "fiber.turn.agent.v2") {
		t.Fatalf("records = %+v", recs)
	}
}
