package runs

import (
	"context"
	"slices"
	"testing"

	"github.com/urmzd/humagen-sdk/orchestration/event"

	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/state"
)

// OpenRuns names the runs Unfinished returns, in every tenant, and none that
// ended. A run whose in-flight key an earlier release wrote without its id
// is named from its record.
func TestOpenRunsNamesTheRunsThatHaveNotEnded(t *testing.T) {
	st := state.NewMemory()
	x, err := Open(st)
	if err != nil {
		t.Fatal(err)
	}
	record(t, x, "acme", "a1", "lead", OriginAPI, 0, nil)
	record(t, x, "acme", "a2", "lead", OriginAPI, 1, nil)
	record(t, x, "acme", "a3", "lead", OriginAPI, 2, nil)
	record(t, x, "beta", "b1", "lead", OriginAPI, 3, nil)
	end(t, x, "acme", "a2", 4, event.TypeCompleted, wire.Lifecycle{})

	// a3's key as a release before the id was kept wrote it.
	seq, err := x.seq("acme", "a3")
	if err != nil || seq == 0 {
		t.Fatalf("a3's number: %d, %v", seq, err)
	}
	if err := st.Write(context.Background(), namespace, state.Put("acme", activeKey(seq), []byte(`""`))); err != nil {
		t.Fatal(err)
	}

	open, err := x.OpenRuns()
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range open {
		got = append(got, r.Tenant+"/"+r.ID)
	}
	slices.Sort(got)
	want := []string{"acme/a1", "acme/a3", "beta/b1"}
	if !slices.Equal(got, want) {
		t.Fatalf("open runs = %v, want %v", got, want)
	}
	var unfinished []string
	for _, r := range x.Unfinished() {
		unfinished = append(unfinished, r.Tenant+"/"+r.ID)
	}
	slices.Sort(unfinished)
	if !slices.Equal(unfinished, want) {
		t.Fatalf("Unfinished = %v, OpenRuns = %v", unfinished, want)
	}
}
