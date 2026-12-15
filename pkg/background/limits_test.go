package background_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/urmzd/humagen/pkg/background"
	"github.com/urmzd/humagen/pkg/state"
)

// A tenant given task limits of its own holds that many running, past one
// page of the store, and reads them all; one person runs up to their own
// limit; another tenant keeps the defaults.
func TestATenantsTaskLimitsAreItsOwn(t *testing.T) {
	big := background.Limits{Active: state.MaxList + 20, PerPerson: background.MaxPerPerson + 5}
	s, err := background.Open(nil, background.WithLimits(func(tenant string) background.Limits {
		if tenant == "big" {
			return big
		}
		return background.Limits{}
	}))
	if err != nil {
		t.Fatal(err)
	}
	owner := func(i int) string { return fmt.Sprintf("okta|%04d", i/big.PerPerson) }
	for i := range big.Active {
		sp := task()
		sp.Owner = owner(i)
		if _, err := s.Create("big", sp, t0); err != nil {
			t.Fatalf("task %d: %v", i, err)
		}
	}
	if all, err := s.Active("big"); err != nil || len(all) != big.Active {
		t.Fatalf("read %d running, %v; want %d", len(all), err, big.Active)
	}
	sp := task()
	sp.Owner = "okta|new"
	if _, err := s.Create("big", sp, t0); !errors.Is(err, background.ErrLimit) {
		t.Fatalf("one past %d running = %v, want ErrLimit", big.Active, err)
	}
	for i := range background.MaxPerPerson {
		if _, err := s.Create("small", task(), t0); err != nil {
			t.Fatalf("small: task %d: %v", i, err)
		}
	}
	if _, err := s.Create("small", task(), t0); !errors.Is(err, background.ErrLimit) {
		t.Fatalf("small: one past %d for a person = %v, want ErrLimit", background.MaxPerPerson, err)
	}
}
