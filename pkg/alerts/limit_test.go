package alerts

import (
	"errors"
	"testing"

	"github.com/urmzd/humagen/pkg/state"
)

// A tenant given an alert limit of its own keeps that many, past one page of
// the store, and lists them all newest first; at the limit with every alert
// unresolved, a new one is refused.
func TestATenantsAlertLimitIsItsOwn(t *testing.T) {
	most := state.MaxList + 50
	e, err := Open(nil, WithLimit(func(tenant string) int {
		if tenant == "big" {
			return most
		}
		return 0
	}))
	if err != nil {
		t.Fatal(err)
	}
	for i := range most {
		if _, err := e.CreateSession("big", Alert{Session: "s", Title: "Open", Priority: Normal, At: t0}); err != nil {
			t.Fatalf("alert %d: %v", i, err)
		}
	}
	got, err := e.Alerts("big")
	if err != nil || len(got) != most || got[0].ID != "al-1050" || got[len(got)-1].ID != "al-1" {
		t.Fatalf("listed %d, %v", len(got), err)
	}
	if _, err := e.CreateSession("big", Alert{Session: "s", Title: "Open", Priority: Normal, At: t0}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("one past %d unresolved = %v, want ErrInvalid", most, err)
	}
	for i := range MaxAlerts {
		if _, err := e.CreateSession("small", Alert{Session: "s", Title: "Open", Priority: Normal, At: t0}); err != nil {
			t.Fatalf("small: alert %d: %v", i, err)
		}
	}
	if _, err := e.CreateSession("small", Alert{Session: "s", Title: "Open", Priority: Normal, At: t0}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("small: one past %d unresolved = %v, want ErrInvalid", MaxAlerts, err)
	}
}
