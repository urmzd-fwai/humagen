package platform

import (
	"errors"
	"strings"
	"testing"
)

// A place is a run's: the calls one run waits on share its place, another
// run needs one of its own, and the last slot is never a waiter's. The
// place comes back when the run's last call gives it back, once however
// often each release is called.
func TestWaitPlacesAreHeldByRunsNotCalls(t *testing.T) {
	var w waitPlaces
	const slots = 2
	first, ok := w.take("acme\x00lead", slots)
	if !ok {
		t.Fatal("the first waiter was refused")
	}
	second, ok := w.take("acme\x00lead", slots)
	if !ok {
		t.Fatal("a second call of the same run was refused")
	}
	if _, ok := w.take("acme\x00other", slots); ok {
		t.Fatal("another run took the last slot")
	}
	if _, ok := w.take("", slots); ok {
		t.Fatal("a call with no run took the last slot")
	}
	first()
	first()
	if _, ok := w.take("acme\x00other", slots); ok {
		t.Fatal("the place came back while the run still waited on a call")
	}
	second()
	other, ok := w.take("acme\x00other", slots)
	if !ok {
		t.Fatal("the place did not come back when the run stopped waiting")
	}
	other()
	if w.total != 0 || len(w.held) != 0 {
		t.Fatalf("places left held: total %d, %v", w.total, w.held)
	}
}

// A refused call says the refusal passes and what to do meanwhile, and
// still reads as ErrBusy.
func TestABusyCallSaysItPasses(t *testing.T) {
	err := busy("architect-reviewer")
	if !errors.Is(err, ErrBusy) {
		t.Fatalf("%v is not ErrBusy", err)
	}
	for _, want := range []string{"architect-reviewer cannot be asked right now", "passes as other runs finish", "try again shortly", "go on without that answer"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("%q does not say %q", err, want)
		}
	}
}
