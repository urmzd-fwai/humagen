package projects_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/urmzd/humagen/pkg/projects"
	"github.com/urmzd/humagen/pkg/state"
)

// Each tenant may have caps of its own over the store's: a tenant whose caps
// are raised holds more projects, personal projects, agents in projects,
// members and channel members, and another tenant keeps the store's.
func TestATenantsOwnCapsAreHeldToIt(t *testing.T) {
	big := projects.Caps{Projects: 3, Personal: 3, Homes: 3, Members: 4, ChannelMembers: 3}
	st := state.NewMemory()
	open := func() *projects.Store {
		s, err := projects.Open(st,
			projects.WithCaps(projects.Caps{Projects: 2, Personal: 2, Homes: 2, Members: 3, ChannelMembers: 2}),
			projects.WithTenantCaps(func(tenant string) projects.Caps {
				if tenant == "big" {
					return big
				}
				return projects.Caps{}
			}))
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := open()
	for tenant, most := range map[string]projects.Caps{"big": big, "small": {Projects: 2, Personal: 2, Homes: 2, Members: 3, ChannelMembers: 2}} {
		for i := range most.Projects {
			mustCreate(t, s, tenant, team(fmt.Sprintf("Team%d", i), ""), ada)
		}
		if _, err := s.Create(tenant, team("Over", ""), ada, t0); !errors.Is(err, projects.ErrLimit) {
			t.Errorf("%s: a project past %d = %v, want ErrLimit", tenant, most.Projects, err)
		}
		for i := range most.Personal {
			if _, err := s.EnsurePersonal(tenant, fmt.Sprintf("person-%d", i), t0); err != nil {
				t.Fatalf("%s: personal project %d: %v", tenant, i, err)
			}
		}
		if _, err := s.EnsurePersonal(tenant, "one-more", t0); !errors.Is(err, projects.ErrLimit) {
			t.Errorf("%s: a personal project past %d = %v, want ErrLimit", tenant, most.Personal, err)
		}
		for i := range most.Homes {
			if err := s.SetHome(tenant, fmt.Sprintf("agent-%d", i), "Team0", ada, t0, nil); err != nil {
				t.Fatalf("%s: home %d: %v", tenant, i, err)
			}
		}
		if err := s.SetHome(tenant, "one-more", "Team0", ada, t0, nil); !errors.Is(err, projects.ErrLimit) {
			t.Errorf("%s: an agent in a project past %d = %v, want ErrLimit", tenant, most.Homes, err)
		}
		ms := members("ada=owner")
		for i := range most.Members - 1 {
			ms = append(ms, projects.Entry{Who: fmt.Sprintf("member-%d", i), Role: projects.Member})
		}
		cur, err := s.Get(tenant, "Team1")
		if err != nil {
			t.Fatal(err)
		}
		cur, err = s.Update(tenant, "Team1", cur.Version, ada, t0, func(p *projects.Project) error { p.Members = ms; return nil })
		if err != nil {
			t.Fatalf("%s: %d members: %v", tenant, most.Members, err)
		}
		if _, err := s.Update(tenant, "Team1", cur.Version, ada, t0, func(p *projects.Project) error {
			p.Members = append(ms, projects.Entry{Who: "one-more", Role: projects.Member})
			return nil
		}); !errors.Is(err, projects.ErrInvalid) {
			t.Errorf("%s: members past %d = %v, want ErrInvalid", tenant, most.Members, err)
		}
		readers := []string{}
		for i := range most.ChannelMembers {
			readers = append(readers, fmt.Sprintf("reader-%d", i))
		}
		c := channel("Team0", "inner")
		c.Members = &readers
		if _, err := s.CreateChannel(tenant, c, ada, t0); err != nil {
			t.Fatalf("%s: a channel with %d members: %v", tenant, most.ChannelMembers, err)
		}
		over := append(append([]string{}, readers...), "one-more")
		c = channel("Team0", "over")
		c.Members = &over
		if _, err := s.CreateChannel(tenant, c, ada, t0); !errors.Is(err, projects.ErrInvalid) {
			t.Errorf("%s: a channel past %d members = %v, want ErrInvalid", tenant, most.ChannelMembers, err)
		}
	}
	// A tenant read whole, as another process reads it, holds every record
	// its raised caps let it write.
	again := open()
	for tenant, n := range map[string]int{"big": 6, "small": 4} {
		tree, err := again.Read(tenant)
		if err != nil || tree.Len() != n {
			t.Fatalf("%s after a restart: %v, %d projects, want %d", tenant, err, tree.Len(), n)
		}
	}
}

// Members are held to the cap when they are written, not when a tenant is
// read: a tree written under a higher cap reads under a lower one.
func TestATreeWrittenUnderAHigherMemberCapStillReads(t *testing.T) {
	st := state.NewMemory()
	high, err := projects.Open(st, projects.WithCaps(projects.Caps{Members: 5}))
	if err != nil {
		t.Fatal(err)
	}
	mustCreate(t, high, "acme", with(team("Field", ""), members("ada=owner", "a=member", "b=member", "c=member", "d=member")), ada)
	low, err := projects.Open(st, projects.WithCaps(projects.Caps{Members: 2}))
	if err != nil {
		t.Fatal(err)
	}
	if p, err := low.Get("acme", "Field"); err != nil || len(p.Members) != 5 {
		t.Fatalf("read under a lower cap = %+v, %v", p, err)
	}
}
