package knowledge

import (
	"fmt"
	"testing"
)

// A tenant given a source limit of its own holds that many and lists them
// all; another tenant keeps MaxSources.
func TestATenantsSourceLimitIsItsOwn(t *testing.T) {
	most := MaxSources + 5
	s, err := Open(nil, WithLimit(func(tenant string) int {
		if tenant == "big" {
			return most
		}
		return 0
	}))
	if err != nil {
		t.Fatal(err)
	}
	for tenant, n := range map[string]int{"big": most, "small": MaxSources} {
		for i := range n {
			if _, err := s.Create(tenant, fmt.Sprintf("s%03d", i), "", "ada", now); err != nil {
				t.Fatalf("%s: source %d: %v", tenant, i, err)
			}
		}
		if _, err := s.Create(tenant, "one-more", "", "ada", now); err == nil {
			t.Fatalf("%s: one past %d was created", tenant, n)
		}
		if all, err := s.List(tenant); err != nil || len(all) != n {
			t.Fatalf("%s: listed %d, %v; want %d", tenant, len(all), err, n)
		}
	}
}
