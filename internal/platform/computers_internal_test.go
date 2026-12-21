package platform

import (
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/urmzd/humagen/pkg/state"
	"github.com/urmzd/humagen/pkg/threads"
)

// A reservation made during a slow start counts on another replica. Revoking
// it while its original lease is still starting cannot bring it back.
func TestComputerDirectoryReservesAndRevokesAcrossReplicas(t *testing.T) {
	st := state.NewMemory()
	cfg := Config{Backends: Backends{Shared: st}}
	first := &Platform{cfg: cfg, now: time.Now}
	next := &Platform{cfg: cfg, now: time.Now}
	record := computerRecord{
		Computer: Computer{ExpiresAt: time.Now().Add(time.Hour)},
		Owner:    "sam", Session: "one",
	}
	for i := range maxOwnerComputers {
		record.ID = strconv.Itoa(i)
		if err := first.reserveComputer("acme", record); err != nil {
			t.Fatal(err)
		}
	}
	extra := record
	extra.ID = "extra"
	extra.Session = "two"
	if err := next.reserveComputer("acme", extra); !errors.Is(err, ErrWorkspaceBusy) {
		t.Fatalf("changed session and replica evaded the quota: %v", err)
	}
	if err := next.reserveComputer("other", extra); err != nil {
		t.Fatal(err)
	}
	for _, denied := range []struct{ tenant, owner, session string }{
		{"other", "sam", "one"},
		{"acme", "lee", "one"},
		{"acme", "sam", "two"},
	} {
		if err := next.changeComputer(denied.tenant, denied.owner, denied.session, record.ID, nil); !errors.Is(err, threads.ErrNotFound) {
			t.Fatalf("unexpected revoke: %+v %v", denied, err)
		}
	}
	if err := next.changeComputer("acme", "sam", "one", record.ID, nil); err != nil {
		t.Fatal(err)
	}
	if err := first.changeComputer("acme", "sam", "one", record.ID, &record.Computer); !errors.Is(err, threads.ErrNotFound) {
		t.Fatalf("late start restored a revoked computer: %v", err)
	}
	if err := next.reserveComputer("acme", extra); err != nil {
		t.Fatalf("stop did not restore a slot: %v", err)
	}
}
