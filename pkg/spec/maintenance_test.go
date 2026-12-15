package spec

import (
	"strings"
	"testing"
)

// maintenance.workers defaults to DefaultMaintenanceWorkers, keeps what a
// file says within its bounds, and refuses a count outside them.
func TestMaintenanceWorkers(t *testing.T) {
	read := func(workers string) (System, error) {
		doc := "api_version: humagen/v1\nkind: System\nspec: {}\n"
		if workers != "" {
			doc = "api_version: humagen/v1\nkind: System\nspec:\n  maintenance:\n    workers: " + workers + "\n"
		}
		docs, err := Parse([]byte(doc))
		if err != nil {
			return System{}, err
		}
		if err := docs.check(); err != nil {
			return System{}, err
		}
		s := docs.System
		s.Defaults()
		return s, nil
	}
	if s, err := read(""); err != nil || s.Spec.Maintenance.Workers != DefaultMaintenanceWorkers {
		t.Fatalf("left out: %d, %v; want %d", s.Spec.Maintenance.Workers, err, DefaultMaintenanceWorkers)
	}
	if s, err := read("16"); err != nil || s.Spec.Maintenance.Workers != 16 {
		t.Fatalf("16: %d, %v", s.Spec.Maintenance.Workers, err)
	}
	for _, bad := range []string{"-1", "65"} {
		if _, err := read(bad); err == nil || !strings.Contains(err.Error(), "maintenance: workers") {
			t.Fatalf("%s: %v, want it refused", bad, err)
		}
	}
}
