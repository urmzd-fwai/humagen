package people_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/urmzd/humagen/pkg/people"
	"github.com/urmzd/humagen/pkg/state"
)

// limited is a store whose workspace "big" has limits of its own.
func limited(big people.Limits) *people.Store {
	return people.NewStore(people.WithLimits(func(tenant string) people.Limits {
		if tenant == "big" {
			return big
		}
		return people.Limits{}
	}))
}

// A workspace given a people limit of its own records up to it, and a
// search reads all of them; another workspace keeps MaxPeople.
func TestAWorkspacesPeopleLimitIsItsOwn(t *testing.T) {
	// Past MaxPeople by more than a page of the store, so a search bounded
	// by MaxPeople would stop before the last person.
	most := people.MaxPeople + state.MaxList + 10
	s := limited(people.Limits{People: most})
	for i := range most {
		if _, err := s.Ensure("big", fmt.Sprintf("okta|%05d", i), people.Slack, t0); err != nil {
			t.Fatalf("person %d: %v", i, err)
		}
	}
	if _, err := s.Seen("big", signIn("okta|late", "Late Comer"), t0); !errors.Is(err, people.ErrLimit) {
		t.Fatalf("one past %d = %v, want ErrLimit", most, err)
	}
	// The last person by handle is found: the search reads past MaxPeople.
	if _, err := s.Seen("big", signIn(fmt.Sprintf("okta|%05d", most-1), "Zed Last"), t0); err != nil {
		t.Fatal(err)
	}
	if found, _, err := s.List("big", people.Query{Q: "zed"}); err != nil || len(found) != 1 {
		t.Fatalf("q=zed past %d people = %+v, %v", people.MaxPeople, found, err)
	}
	if s.Len("big") != most {
		t.Fatalf("recorded %d, want %d", s.Len("big"), most)
	}
}

// A workspace given a waiting limit of its own keeps that many waiting, and
// pages them newest first with opaque cursors that hold no subject.
func TestPeopleWaitingAreKeptToTheLimitAndPaged(t *testing.T) {
	most := 120
	s := limited(people.Limits{Waiting: most})
	for i := range most + 3 {
		subject := fmt.Sprintf("person%03d@example.com", i)
		if err := s.Wait("big", subject, "", t0.Add(time.Duration(i)*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	now := t0.Add(24 * time.Hour)
	var seen []string
	before := ""
	for pages := 0; ; pages++ {
		page, next, total, err := s.WaitingPage("big", now, 50, before)
		if err != nil {
			t.Fatal(err)
		}
		if total != most {
			t.Fatalf("total = %d, want %d", total, most)
		}
		for _, w := range page {
			seen = append(seen, w.Subject)
		}
		if strings.Contains(next, "@") || strings.Contains(next, "person") {
			t.Fatalf("a cursor holds a subject: %q", next)
		}
		if next == "" {
			if pages != 2 {
				t.Fatalf("%d pages, want 3", pages+1)
			}
			break
		}
		before = next
	}
	want := make([]string, most)
	for i := range most {
		// The three who signed in first made room for the last three.
		want[i] = fmt.Sprintf("person%03d@example.com", most+2-i)
	}
	if !slices.Equal(seen, want) {
		t.Fatalf("paged %d people, from %s to %s; want %s to %s", len(seen), seen[0], seen[len(seen)-1], want[0], want[len(want)-1])
	}
	// Another workspace keeps MaxWaiting.
	for i := range people.MaxWaiting + 1 {
		if err := s.Wait("small", fmt.Sprintf("person:%03d", i), "", t0.Add(time.Duration(i)*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, total, err := s.WaitingPage("small", now, 0, ""); err != nil || total != people.MaxWaiting {
		t.Fatalf("another workspace keeps %d waiting, %v; want %d", total, err, people.MaxWaiting)
	}
	if _, _, _, err := s.WaitingPage("big", now, 0, "person:001"); !errors.Is(err, people.ErrInvalid) {
		t.Fatalf("a cursor this list did not give = %v, want ErrInvalid", err)
	}
}

// At the limit, someone not seen within WaitingFor makes room before anyone
// recent does.
func TestSomeoneLongGoneMakesRoomFirst(t *testing.T) {
	s := limited(people.Limits{Waiting: people.MaxWaiting})
	if err := s.Wait("big", "person:gone", "", t0); err != nil {
		t.Fatal(err)
	}
	late := t0.Add(people.WaitingFor + time.Hour)
	for i := range people.MaxWaiting {
		if err := s.Wait("big", fmt.Sprintf("person:%03d", i), "", late.Add(time.Duration(i)*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.Waiting("big", late.Add(time.Hour))
	if err != nil || len(got) != people.MaxWaiting || slices.ContainsFunc(got, func(w people.Waiting) bool { return w.Subject == "person:gone" }) {
		t.Fatalf("waiting = %d, %v; the one long gone made room", len(got), err)
	}
	if got[len(got)-1].Subject != "person:000" {
		t.Fatalf("the oldest recent one left: %s is last", got[len(got)-1].Subject)
	}
}

func TestWaitingCursorUsesOnlyTimeAndPositionAfterLoweringLimit(t *testing.T) {
	limit := 130
	s := people.NewStore(people.WithLimits(func(string) people.Limits { return people.Limits{Waiting: limit} }))
	for i := range limit {
		if err := s.Wait("big", fmt.Sprintf("user%03d@example.org", i), "", t0); err != nil {
			t.Fatal(err)
		}
	}
	limit = people.MaxWaiting
	first, next, total, err := s.WaitingPage("big", t0, 49, "")
	if err != nil || total != 130 || len(first) != 49 || next != fmt.Sprintf("%d.49", t0.UnixNano()) {
		t.Fatalf("waiting page %d %q %d %v", len(first), next, total, err)
	}
	second, _, _, err := s.WaitingPage("big", t0, 49, next)
	if err != nil || len(second) != 49 || first[48].Subject >= second[0].Subject {
		t.Fatal("tied page did not advance")
	}
}
