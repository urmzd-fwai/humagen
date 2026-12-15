package notifications

import (
	"slices"
	"testing"
	"time"

	"github.com/urmzd/humagen/pkg/prefs"
	"github.com/urmzd/humagen/pkg/state"
	"github.com/urmzd/humagen/pkg/state/statetest"
)

// The due index names who has email work and when: a wake makes a person
// due at once unless they were due earlier, Due reads only those due by
// now, a claim keeps a person to one owner until it expires, and a release
// sets the next due time from the person's rows: a digest at its hour, a
// delivery a relay refused a minute on, and nothing once all is sent.
// Retention leaves the index alone.
func TestEmailDueIndexNamesWhoHasEmailWork(t *testing.T) {
	statetest.Each(t, func(t *testing.T, open func(*testing.T) state.Store) {
		s, err := OpenEmail(open(t))
		if err != nil {
			t.Fatal(err)
		}
		now := time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC)
		if err := s.Wake("acme", []string{"ada", "bo", "ada"}, now); err != nil {
			t.Fatal(err)
		}
		if err := s.Wake("acme", []string{"cy"}, now.Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		due, err := s.Due("acme", now)
		if err != nil || !slices.Equal(due, []string{"ada", "bo"}) {
			t.Fatalf("due %v, %v; want ada and bo", due, err)
		}
		if other, _ := s.Due("other", now); len(other) != 0 {
			t.Fatalf("another workspace's due: %v", other)
		}
		// A claim holds one owner off until it expires.
		if ok, err := s.Claim("acme", "ada", "one", now, time.Minute); err != nil || !ok {
			t.Fatalf("first claim %v %v", ok, err)
		}
		if ok, _ := s.Claim("acme", "ada", "two", now, time.Minute); ok {
			t.Fatal("a held claim was taken")
		}
		if ok, _ := s.Claim("acme", "ada", "two", now.Add(2*time.Minute), time.Minute); !ok {
			t.Fatal("an expired claim was not taken")
		}
		// A digest row makes the person due at its hour.
		p := prefs.DefaultPersonal()
		p.Notifications["mention"] = prefs.Digest
		lookup := func(id string) (Candidate, bool) { return Candidate{Message: id, Kind: "mention", Stamp: now}, true }
		if _, err := s.Reconcile("acme", "ada", "", []Candidate{{Message: "m-1", Kind: "mention", Stamp: now}}, p, now, now.Add(-time.Hour), lookup); err != nil {
			t.Fatal(err)
		}
		if err := s.Release("acme", "ada", "two", now, false); err != nil {
			t.Fatal(err)
		}
		if due, _ := s.Due("acme", now); slices.Contains(due, "ada") {
			t.Fatalf("ada is due before her digest: %v", due)
		}
		hour := now.Truncate(time.Hour).Add(time.Hour)
		if due, _ := s.Due("acme", hour); !slices.Contains(due, "ada") {
			t.Fatalf("ada is not due at her digest: %v", due)
		}
		if ok, _ := s.Claim("acme", "ada", "three", now, time.Minute); !ok {
			t.Fatal("a released claim was not taken")
		}
		// A delivery formed and not acknowledged is due a minute on.
		delivered, err := s.Reconcile("acme", "ada", "", nil, p, hour, now.Add(-time.Hour), lookup)
		if err != nil || len(delivered) != 1 {
			t.Fatalf("digest %v %v", delivered, err)
		}
		if err := s.Release("acme", "ada", "three", hour, false); err != nil {
			t.Fatal(err)
		}
		if due, _ := s.Due("acme", hour); slices.Contains(due, "ada") {
			t.Fatal("a refused delivery is retried at once")
		}
		if due, _ := s.Due("acme", hour.Add(RetryEvery)); !slices.Contains(due, "ada") {
			t.Fatal("a refused delivery is not retried")
		}
		if err := s.Ack("acme", "ada", delivered[0].ID, func(string) bool { return true }); err != nil {
			t.Fatal(err)
		}
		if err := s.Retain("acme", hour.Add(48*time.Hour)); err != nil {
			t.Fatal(err)
		}
		if due, _ := s.Due("acme", hour.Add(time.Hour)); !slices.Contains(due, "ada") || !slices.Contains(due, "cy") {
			t.Fatalf("retention dropped the due index: %v", due)
		}
		if err := s.Release("acme", "ada", "nobody", hour, false); err != nil {
			t.Fatal(err)
		}
		if due, _ := s.Due("acme", hour.Add(time.Hour)); slices.Contains(due, "ada") {
			t.Fatalf("ada is due with everything sent: %v", due)
		}
		// Forget takes a person off whatever their rows hold.
		if err := s.Release("acme", "bo", "nobody", now, true); err != nil {
			t.Fatal(err)
		}
		if due, _ := s.Due("acme", hour.Add(time.Hour)); !slices.Equal(due, []string{"cy"}) {
			t.Fatalf("due %v; want cy alone", due)
		}
		if _, err := Open(state.NewMemory()); err != nil {
			t.Fatal(err)
		}
		native, _ := Open(state.NewMemory())
		if err := native.Wake("acme", []string{"ada"}, now); err == nil {
			t.Fatal("the console store took a wake")
		}
	})
}
