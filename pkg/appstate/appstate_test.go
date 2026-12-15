package appstate_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/urmzd/humagen/pkg/appstate"
	"github.com/urmzd/humagen/pkg/state"
	"github.com/urmzd/humagen/pkg/state/statetest"
)

// What one process keeps, another process on the same store reads, and a
// key put again replaces its value.
func TestARecordIsReadByTheNextProcess(t *testing.T) {
	statetest.Processes(t, func(t *testing.T, first, second state.Store) {
		g := appstate.Group{Tenant: "acme", Owner: "machine:slack-app:T0TEAM", Scope: "T0TEAM", Kind: "streams"}
		a, b := appstate.Open(first), appstate.Open(second)
		at := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
		if _, err := a.Put(t.Context(), g, "C1:1700000000.000100", json.RawMessage(`{"channel":"C1"}`), at); err != nil {
			t.Fatal(err)
		}
		if _, err := a.Put(t.Context(), g, "C1:1700000000.000100", json.RawMessage(`{"channel":"C1","thread":"1"}`), at.Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
		got, err := b.List(t.Context(), g)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || got[0].Key != "C1:1700000000.000100" || string(got[0].Value) != `{"channel":"C1","thread":"1"}` || !got[0].UpdatedAt.Equal(at.Add(time.Minute)) {
			t.Fatalf("the next process reads %+v", got)
		}
		if err := b.Delete(t.Context(), g, "C1:1700000000.000100"); err != nil {
			t.Fatal(err)
		}
		if err := b.Delete(t.Context(), g, "C1:1700000000.000100"); err != nil {
			t.Fatalf("removing a key with no record: %v", err)
		}
		if got, err := a.List(t.Context(), g); err != nil || len(got) != 0 {
			t.Fatalf("after the delete: %+v, %v", got, err)
		}
	})
}

// A record is its owner's alone: another subject in the tenant, the same
// subject in another tenant, and another scope or kind read none of it.
func TestARecordIsItsOwnersAlone(t *testing.T) {
	st := state.NewMemory()
	s := appstate.Open(st)
	g := appstate.Group{Tenant: "acme", Owner: "machine:slack-app:T0TEAM", Scope: "T0TEAM", Kind: "plans"}
	if _, err := s.Put(t.Context(), g, "C1", json.RawMessage(`{"canvas":"F1"}`), time.Now()); err != nil {
		t.Fatal(err)
	}
	others := []appstate.Group{
		{Tenant: "acme", Owner: "machine:other", Scope: g.Scope, Kind: g.Kind},
		{Tenant: "globex", Owner: g.Owner, Scope: g.Scope, Kind: g.Kind},
		{Tenant: "acme", Owner: g.Owner, Scope: "T0OTHER", Kind: g.Kind},
		{Tenant: "acme", Owner: g.Owner, Scope: g.Scope, Kind: "streams"},
	}
	for _, o := range others {
		if got, err := s.List(t.Context(), o); err != nil || len(got) != 0 {
			t.Errorf("%+v reads %+v, %v", o, got, err)
		}
		// A delete there removes nothing here.
		if err := s.Delete(t.Context(), o, "C1"); err != nil {
			t.Fatal(err)
		}
	}
	if got, _ := s.List(t.Context(), g); len(got) != 1 {
		t.Fatalf("the owner's record is gone: %+v", got)
	}
}

// Names and values are bounded, and a group holds at most MaxPerKind
// records however many processes add at once; a key already held is
// replaced even when the group is full, and a delete makes room.
func TestAGroupIsBounded(t *testing.T) {
	s := appstate.Open(state.NewMemory())
	g := appstate.Group{Tenant: "acme", Owner: "machine:a", Scope: "T0TEAM", Kind: "runs"}
	bad := []struct {
		g     appstate.Group
		key   string
		value string
	}{
		{appstate.Group{Tenant: "acme", Owner: "", Scope: "T", Kind: "runs"}, "k", `1`},
		{appstate.Group{Tenant: "acme", Owner: "m", Scope: "T/1", Kind: "runs"}, "k", `1`},
		{appstate.Group{Tenant: "acme", Owner: "m", Scope: "T", Kind: "Runs"}, "k", `1`},
		{g, "a/b", `1`},
		{g, "", `1`},
		{g, "k", `{"open":`},
		{g, "k", `"` + string(make([]byte, appstate.MaxValue)) + `"`},
	}
	for _, c := range bad {
		if _, err := s.Put(t.Context(), c.g, c.key, json.RawMessage(c.value), time.Now()); !errors.Is(err, appstate.ErrInvalid) {
			t.Errorf("Put(%+v, %q) = %v, want ErrInvalid", c.g, c.key, err)
		}
	}

	var wg sync.WaitGroup
	for i := range appstate.MaxPerKind + 20 {
		wg.Go(func() {
			_, err := s.Put(t.Context(), g, fmt.Sprintf("run-%04d", i), json.RawMessage(`{}`), time.Now())
			if err != nil && !errors.Is(err, appstate.ErrFull) && !errors.Is(err, state.ErrConflict) {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	got, err := s.List(t.Context(), g)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) > appstate.MaxPerKind {
		t.Fatalf("the group holds %d records, more than %d", len(got), appstate.MaxPerKind)
	}
	// Fill whatever conflicts left, then one more is refused.
	for i := 0; len(got) < appstate.MaxPerKind; i++ {
		if _, err := s.Put(t.Context(), g, fmt.Sprintf("fill-%04d", i), json.RawMessage(`{}`), time.Now()); err != nil {
			t.Fatal(err)
		}
		if got, err = s.List(t.Context(), g); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Put(t.Context(), g, "one-more", json.RawMessage(`{}`), time.Now()); !errors.Is(err, appstate.ErrFull) {
		t.Fatalf("a record past the cap: %v", err)
	}
	if _, err := s.Put(t.Context(), g, got[0].Key, json.RawMessage(`{"again":true}`), time.Now()); err != nil {
		t.Fatalf("a held key put again in a full group: %v", err)
	}
	if err := s.Delete(t.Context(), g, got[1].Key); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Put(t.Context(), g, "one-more", json.RawMessage(`{}`), time.Now()); err != nil {
		t.Fatalf("a delete made no room: %v", err)
	}
}
