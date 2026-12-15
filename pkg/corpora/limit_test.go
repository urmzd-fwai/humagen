package corpora

import (
	"errors"
	"fmt"
	"testing"
)

// A tenant given a corpus limit of its own holds that many and lists them
// all; another tenant keeps MaxCorpora.
func TestATenantsCorpusLimitIsItsOwn(t *testing.T) {
	most := MaxCorpora + 5
	s, err := Open(nil, WithLimit(func(tenant string) int {
		if tenant == "big" {
			return most
		}
		return 0
	}))
	if err != nil {
		t.Fatal(err)
	}
	for tenant, n := range map[string]int{"big": most, "small": MaxCorpora} {
		for i := range n {
			if _, err := s.Create(tenant, Corpus{Name: fmt.Sprintf("c-%03d", i), Owner: "o"}, at); err != nil {
				t.Fatalf("%s: corpus %d: %v", tenant, i, err)
			}
		}
		if _, err := s.Create(tenant, Corpus{Name: "one-more", Owner: "o"}, at); !errors.Is(err, ErrLimit) {
			t.Fatalf("%s: one past %d = %v, want ErrLimit", tenant, n, err)
		}
		if all, err := s.List(tenant); err != nil || len(all) != n {
			t.Fatalf("%s: listed %d, %v; want %d", tenant, len(all), err, n)
		}
	}
}
