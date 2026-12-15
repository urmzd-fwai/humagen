package projects_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/urmzd/humagen/pkg/projects"
	"github.com/urmzd/humagen/pkg/state"
	"github.com/urmzd/humagen/pkg/state/statetest"
)

func TestPersonalProjectOwnerBoundarySurvivesRestart(t *testing.T) {
	statetest.Each(t, func(t *testing.T, open func(*testing.T) state.Store) {
		st := open(t)
		s, err := projects.Open(st)
		if err != nil {
			t.Fatal(err)
		}
		p, err := s.EnsurePersonal("acme", "ada", t0)
		if err != nil {
			t.Fatal(err)
		}
		again, err := s.EnsurePersonal("acme", "ada", t0)
		if err != nil || again.Name != p.Name {
			t.Fatalf("idempotence: %v %v", again, err)
		}
		s, err = projects.Open(st)
		if err != nil {
			t.Fatal(err)
		}
		tree := s.Tree("acme")
		if tree.Resolve(p.Name, projects.Reader{Subject: "ada"}).Role != projects.Owner {
			t.Fatal("owner lost personal access")
		}
		if tree.Resolve(p.Name, projects.Reader{Subject: "other"}).Role != projects.None {
			t.Fatal("Company ownership leaked personal project")
		}
		if tree.Resolve(p.Name, projects.Reader{Subject: "ada", Machine: true}).Role != projects.None {
			t.Fatal("machine received personal project")
		}
		if a := tree.Resolve(p.Name, projects.Reader{Subject: "admin", Govern: true}); a.Via != projects.ViaGovern {
			t.Fatalf("break glass: %+v", a)
		}
	})
}

func TestPersonalProvisioningRacesKeepOneIdentity(t *testing.T) {
	statetest.Each(t, func(t *testing.T, open func(*testing.T) state.Store) {
		st := open(t)
		s, err := projects.Open(st)
		if err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		ids := make(chan string, 32)
		for range 32 {
			wg.Go(func() {
				p, err := s.EnsurePersonal("acme", "ada", time.Now())
				if err != nil {
					t.Error(err)
					return
				}
				ids <- p.Name
			})
		}
		wg.Wait()
		close(ids)
		first := ""
		for id := range ids {
			if first == "" {
				first = id
			}
			if first != id {
				t.Fatal("racing sign-ins created different identities")
			}
		}
		if len(s.List("acme")) != 1 {
			t.Fatal("more than one personal project")
		}
	})
}

func TestPersonalProjectCannotBeOpenedOrReparented(t *testing.T) {
	s := projects.NewStore()
	p, err := s.EnsurePersonal("acme", "ada", t0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Update("acme", p.Name, p.Version, projects.Writer{By: "root", Govern: true}, t0, func(p *projects.Project) error {
		p.Members = []projects.Entry{{Who: "*", Role: projects.Owner}}
		return nil
	}); err == nil {
		t.Fatal("personal project audience widened")
	}
	if _, err := s.Upsert("acme", projects.Project{Name: p.Name}, []string{projects.FieldMembers}, "root", t0); err == nil {
		t.Fatal("file adopted personal project")
	}
	if err := s.Delete("acme", p.Name, projects.Writer{By: "root", Govern: true}, t0, nil); err == nil {
		t.Fatal("durable personal project deleted")
	}
	if _, err := s.Create("acme", projects.Project{Name: "child", Parent: p.Name}, ada, t0); err == nil {
		t.Fatal("subproject bypassed personal boundary")
	}
}

// Personal projects are one per person, so they count toward their own cap
// and toward neither the project cap nor the root's sub-projects: a workspace
// keeps taking people after it holds as many personal projects as either.
func TestPersonalProjectsCountTowardTheirOwnCapAlone(t *testing.T) {
	s := projects.NewStore(projects.WithCaps(projects.Caps{Projects: 2, Children: 2, Personal: 5}))
	mustCreate(t, s, "acme", team("Field", ""), ada)
	for i := range 5 {
		if _, err := s.EnsurePersonal("acme", fmt.Sprintf("person-%d", i), t0); err != nil {
			t.Fatalf("person %d past the project and children caps: %v", i, err)
		}
	}
	// The projects people make still have their caps, counted without the
	// personal projects.
	mustCreate(t, s, "acme", team("Ops", ""), ada)
	if _, err := s.Create("acme", team("Third", ""), ada, t0); !errors.Is(err, projects.ErrLimit) {
		t.Fatalf("a third shared project = %v, want ErrLimit", err)
	}
	if tree := s.Tree("acme"); tree.Shared() != 2 || tree.Personal() != 5 || tree.Len() != 7 {
		t.Fatalf("shared %d, personal %d, all %d", tree.Shared(), tree.Personal(), tree.Len())
	}
	// Past its own cap a new person is refused, and a person who has one
	// still finds it.
	if _, err := s.EnsurePersonal("acme", "person-5", t0); !errors.Is(err, projects.ErrLimit) {
		t.Fatalf("a personal project past its cap = %v, want ErrLimit", err)
	}
	if _, err := s.EnsurePersonal("acme", "person-0", t0); err != nil {
		t.Fatalf("a person with a project, at the cap: %v", err)
	}
}

// With the default caps a workspace gives a personal project to more people
// than it holds projects or root sub-projects, and reads them again after a
// restart.
func TestPersonalProjectsPassTheDefaultProjectCap(t *testing.T) {
	st := state.NewMemory()
	s, err := projects.Open(st)
	if err != nil {
		t.Fatal(err)
	}
	people := projects.DefaultCaps().Projects + 100
	for i := range people {
		if _, err := s.EnsurePersonal("acme", fmt.Sprintf("person-%d", i), t0); err != nil {
			t.Fatalf("person %d: %v", i, err)
		}
	}
	mustCreate(t, s, "acme", team("Field", ""), ada)
	again, err := projects.Open(st)
	if err != nil {
		t.Fatal(err)
	}
	tree, err := again.Read("acme")
	if err != nil || tree.Personal() != people || tree.Shared() != 1 {
		t.Fatalf("after a restart: %v, %d personal, %d shared", err, tree.Personal(), tree.Shared())
	}
}

// lists counts the pages a store reads, by namespace.
type lists struct {
	state.Store
	mu    sync.Mutex
	pages map[string]int
}

func (l *lists) List(ctx context.Context, namespace, tenant string, q state.Query) ([]state.Record, string, error) {
	l.mu.Lock()
	l.pages[namespace]++
	l.mu.Unlock()
	return l.Store.List(ctx, namespace, tenant, q)
}

func (l *lists) read(namespace string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.pages[namespace]
}

// A person who has a personal project is found by the owner index, without
// reading the tenant's tree; one whose project an older release made, with
// no index, is found once by reading the tree and indexed then.
func TestPersonalProjectIsFoundByTheOwnerIndex(t *testing.T) {
	statetest.Each(t, func(t *testing.T, open func(*testing.T) state.Store) {
		st := open(t)
		first, err := projects.Open(st)
		if err != nil {
			t.Fatal(err)
		}
		p, err := first.EnsurePersonal("acme", "ada", t0)
		if err != nil {
			t.Fatal(err)
		}
		counted := &lists{Store: st, pages: map[string]int{}}
		fresh, err := projects.Open(counted)
		if err != nil {
			t.Fatal(err)
		}
		got, err := fresh.EnsurePersonal("acme", "ada", t0)
		if err != nil || got.Name != p.Name || got.PersonalOwner != "ada" {
			t.Fatalf("found %+v, %v", got, err)
		}
		if n := counted.read("projects"); n != 0 {
			t.Fatalf("finding an indexed personal project read %d pages of the tree", n)
		}

		// Drop the index, as a project made before it has none.
		if err := st.Write(t.Context(), "projects.personal", state.Delete("acme", "ada")); err != nil {
			t.Fatal(err)
		}
		got, err = fresh.EnsurePersonal("acme", "ada", t0)
		if err != nil || got.Name != p.Name {
			t.Fatalf("an unindexed personal project = %+v, %v; want %s", got, err, p.Name)
		}
		if _, err := st.Lookup(t.Context(), "projects.personal", "acme", "ada"); err != nil {
			t.Fatalf("the index was not written again: %v", err)
		}
		before := counted.read("projects")
		if _, err := fresh.EnsurePersonal("acme", "ada", t0); err != nil {
			t.Fatal(err)
		}
		if counted.read("projects") != before {
			t.Fatal("the indexed project was looked for in the tree again")
		}

		// An index naming no project of this person's moves to the one the
		// tree holds.
		if err := st.Write(t.Context(), "projects.personal", state.Put("acme", "ada", []byte(`{"project":"personal-gone","subject":"ada"}`))); err != nil {
			t.Fatal(err)
		}
		got, err = fresh.EnsurePersonal("acme", "ada", t0)
		if err != nil || got.Name != p.Name {
			t.Fatalf("with a stale index = %+v, %v; want %s", got, err, p.Name)
		}
		if n := len(fresh.List("acme")); n != 1 {
			t.Fatalf("%d projects, want the one personal project", n)
		}
	})
}

// Two processes on one database provisioning one person's project at once
// make one project, which both then find.
func TestTwoProcessesProvisionOnePersonalProject(t *testing.T) {
	statetest.Processes(t, func(t *testing.T, a, b state.Store) {
		one, other := two(t, a, b)
		for round := range 4 {
			subject := fmt.Sprintf("person-%d", round)
			names := make([]string, 16)
			var fns []func()
			for i := range names {
				s := []*projects.Store{one, other}[i%2]
				fns = append(fns, func() {
					p, err := s.EnsurePersonal("acme", subject, time.Now())
					if err != nil {
						t.Error(err)
						return
					}
					names[i] = p.Name
				})
			}
			together(fns...)
			for _, name := range names {
				if name != names[0] {
					t.Fatalf("round %d: racing processes made %q and %q", round, names[0], name)
				}
			}
		}
		for _, s := range []*projects.Store{one, other} {
			if tree := s.Tree("acme"); tree.Personal() != 4 || tree.Len() != 4 {
				t.Fatalf("%d personal projects of %d, want 4 of 4", tree.Personal(), tree.Len())
			}
		}
	})
}
