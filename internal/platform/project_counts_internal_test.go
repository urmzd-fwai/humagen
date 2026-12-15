package platform

import (
	"context"
	"fmt"
	"maps"
	"sync/atomic"
	"testing"
	"time"

	"github.com/urmzd/humagen-sdk/orchestration/runtime"

	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/projects"
	"github.com/urmzd/humagen/pkg/runs"
	"github.com/urmzd/humagen/pkg/state"
	"github.com/urmzd/humagen/pkg/state/statetest"
	"github.com/urmzd/humagen/pkg/threads"
)

// refProjectCounts is ProjectCounts as it was read before it was decided a
// page at a time: every thread record, every housekeeping conversation, then
// every conversation of the run index.
func refProjectCounts(p *Platform, who auth.Principal) map[string]runs.ProjectCount {
	seer := p.Seer(who).Snapshot()
	mark := p.Runs.Opened(who.Tenant)
	hidden := map[string]bool{}
	recs, err := p.Threads.Records(who.Tenant, func(threads.Thread) bool { return true })
	if err != nil {
		return map[string]runs.ProjectCount{}
	}
	seer.Hold(recs...)
	for _, th := range recs {
		if !seer.Place(Place{Project: th.Project, Thread: th.ID}) {
			hidden[th.ID] = true
		}
	}
	for _, id := range p.Runs.SystemThreads(who.Tenant) {
		if !seer.Conversation(id, "") {
			hidden[id] = true
		}
	}
	var keep func(string) bool
	if len(hidden) > 0 {
		keep = func(thread string) bool { return !hidden[thread] }
	}
	return p.Runs.ProjectCountsPlaced(who.Tenant, mark, keep, func(thread, original string) string {
		return seer.current(Place{Project: original, Thread: thread}).Project
	})
}

// countingReads counts the statements made on the threads and runs
// namespaces.
type countingReads struct {
	state.Store
	statements atomic.Int64
}

func (c *countingReads) count(namespace string) {
	if namespace == "threads" || namespace == "runs.v2" {
		c.statements.Add(1)
	}
}

func (c *countingReads) Lookup(ctx context.Context, namespace, tenant, key string) (state.Record, error) {
	c.count(namespace)
	return c.Store.Lookup(ctx, namespace, tenant, key)
}

func (c *countingReads) List(ctx context.Context, namespace, tenant string, q state.Query) ([]state.Record, string, error) {
	c.count(namespace)
	return c.Store.List(ctx, namespace, tenant, q)
}

func (c *countingReads) LookupMany(ctx context.Context, namespace, tenant string, keys []string) ([]state.Record, error) {
	c.count(namespace)
	return state.LookupMany(ctx, c.Store, namespace, tenant, keys)
}

func (c *countingReads) SearchText(ctx context.Context, namespace, tenant string, q state.TextQuery) ([]state.TextHit, error) {
	c.count(namespace)
	return state.SearchText(ctx, c.Store, namespace, tenant, q)
}

// countsReference writes what project counts are checked against: sessions
// of three people in three places, a child session, a session another person
// joined, shared and private threads, a moved thread, a deleted one, a
// conversation with no record, and housekeeping conversations serving a
// shared and a private turn. It returns the platform and its readers.
func countsReference(t *testing.T, st state.Store, housekeeping int) (*Platform, []auth.Principal) {
	t.Helper()
	p, err := New(Config{Workspace: t.TempDir(), Backends: Backends{State: st}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	ctx := t.Context()
	const tenant = "acme"
	ada := auth.Principal{Subject: "ada", Tenant: tenant, Kind: auth.User, Roles: []auth.Role{auth.Admin}}
	opal := auth.Principal{Subject: "opal", Tenant: tenant, Kind: auth.User, Roles: []auth.Role{auth.Operator}}
	olu := auth.Principal{Subject: "olu", Tenant: tenant, Kind: auth.User, Roles: []auth.Role{auth.Operator}}
	for _, name := range []string{"lead", "helper"} {
		if _, err := p.Agents.Create(ctx, tenant, wire.AgentSpec{Name: name, Model: "offline", Provider: "offline", SystemPrompt: "x"}, "test"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := p.SetProjectAgents(ctx, tenant, projects.RootAddress, projects.Writer{By: "root", Govern: true}, AgentsInput{Enable: []string{projects.Everyone}}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.CreateProject(ctx, tenant, projects.Writer{By: "ada"}, ProjectInput{Name: "Field"}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.CreateProject(ctx, tenant, projects.Writer{By: "ada"}, ProjectInput{Name: "Vault", Kind: projects.Account}); err != nil {
		t.Fatal(err)
	}
	people := []auth.Principal{ada, opal, olu}
	places := []string{"~", "Field", "Vault"}
	var started []SessionView
	for i := range 9 {
		who, place := people[i%3], places[i%3]
		if who.Subject != "ada" && place == "Vault" {
			place = "Field"
		}
		v, err := p.StartSession(ctx, who, SessionInput{Project: place, Agent: "lead", Text: fmt.Sprintf("Work %d", i)})
		if err != nil {
			t.Fatalf("session %d: %v", i, err)
		}
		started = append(started, v)
	}
	if _, err := p.StartSession(ctx, ada, SessionInput{Parent: started[0].ID, Agent: "helper", Text: "One part"}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Threads.Join(tenant, started[1].ID, []threads.Participant{{Kind: threads.Person, Name: "olu", At: time.Now()}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	var shared, private string
	for i, who := range []auth.Principal{opal, ada} {
		vis := []threads.Visibility{threads.Shared, threads.Private}[i]
		posted, err := p.StartThread(ctx, who, ThreadInput{Project: "Field", Visibility: vis, Text: fmt.Sprintf("@lead thread %d", i)})
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			shared = posted.Thread.ID
		} else {
			private = posted.Thread.ID
		}
	}
	// A private thread in Vault moves to Field after its first run.
	moved, err := p.StartThread(ctx, ada, ThreadInput{Project: "Vault", Visibility: threads.Private, Text: "@lead moving thread"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Threads.UpdateMoving(tenant, moved.Thread.ID, moved.Thread.Version, time.Now(), func(th *threads.Thread) error {
		th.Project = "Field"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// A deleted thread keeps its runs.
	gone, err := p.StartThread(ctx, ada, ThreadInput{Project: "Field", Visibility: threads.Shared, Text: "@lead deleted thread"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Threads.SetArchive(tenant, gone.Thread.ID, &threads.Archive{By: "ada", At: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := p.Threads.Purge(tenant, gone.Thread.ID, "ada", time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Converse(ctx, tenant, Turn{ID: "api-legacy", Agent: "lead", Text: "From before threads"}); err != nil {
		t.Fatal(err)
	}
	// Housekeeping conversations, each serving a turn of the shared or the
	// private thread.
	for i := range housekeeping {
		served := []string{shared, private}[i%2]
		tag := wire.NewEvent(wire.Raise{ID: fmt.Sprintf("housekeeping-%d", i), Tenant: tenant, Agent: "lead", Origin: runs.OriginSystem, Text: "keep house",
			Context: map[string]string{metaPlaceProject: "Field", metaPlaceThread: served}, At: time.Now()})
		if err := p.Runs.Record(runtime.RunID(tenant, tag.ID), tag, 1); err != nil {
			t.Fatal(err)
		}
	}
	for i, r := range p.Runs.List(tenant, 200) {
		switch i % 3 {
		case 0:
			p.Runs.End(tenant, r.ID, runs.Completed, "Done.", "", time.Now().Add(time.Duration(i)*time.Millisecond))
		case 1:
			p.Runs.End(tenant, r.ID, runs.Failed, "", "it broke", time.Now().Add(time.Duration(i)*time.Millisecond))
		}
	}
	return p, people
}

func TestProjectCountsAreTheCountsThatReadEveryRecord(t *testing.T) {
	statetest.Each(t, func(t *testing.T, open func(*testing.T) state.Store) {
		p, people := countsReference(t, open(t), 4)
		outsider := auth.Principal{Subject: "nobody", Tenant: "acme", Kind: auth.User, Roles: []auth.Role{auth.Operator}}
		for _, who := range append(people, outsider) {
			want, got := refProjectCounts(p, who), p.ProjectCounts(who)
			if !maps.Equal(got, want) {
				t.Fatalf("%s:\n got %+v\nwant %+v", who.Subject, got, want)
			}
		}
		// The reference holds what readers see apart.
		ada, opal := p.ProjectCounts(people[0]), p.ProjectCounts(people[1])
		if ada["Field"].Threads <= opal["Field"].Threads {
			t.Fatalf("ada counts %+v in Field, opal %+v", ada["Field"], opal["Field"])
		}
	})
}

// Counting decides each page of conversations from reads made for the whole
// page: as many statements with ten times the housekeeping conversations.
func TestProjectCountsReadsStayFlatAsConversationsGrow(t *testing.T) {
	measure := func(housekeeping int) int64 {
		c := &countingReads{Store: state.NewMemory()}
		p, people := countsReference(t, c, housekeeping)
		c.statements.Store(0)
		p.ProjectCounts(people[1])
		return c.statements.Load()
	}
	small, large := measure(6), measure(60)
	if small != large {
		t.Fatalf("counting made %d statements with 6 housekeeping conversations and %d with 60", small, large)
	}
}
