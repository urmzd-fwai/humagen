package platform

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/urmzd/humagen-sdk/orchestration/bus"
	"github.com/urmzd/humagen-sdk/orchestration/event"

	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/runs"
	"github.com/urmzd/humagen/pkg/state"
	"github.com/urmzd/humagen/pkg/state/statetest"
)

// runUntilCleanup runs p's loops until the test ends.
func runUntilCleanup(t *testing.T, p *Platform) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- p.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("platform stopped with %v", err)
		}
	})
}

// shortBeats makes the members' records quick for one test.
func shortBeats(t *testing.T) {
	t.Helper()
	beat, ttl := memberBeat, memberTTL
	memberBeat, memberTTL = 100*time.Millisecond, 300*time.Millisecond
	t.Cleanup(func() { memberBeat, memberTTL = beat, ttl })
}

// foldPair is two processes on one database: on memory, one store and one
// bus shared; on Postgres, a pool and backends each, on one schema.
func foldPair(t *testing.T, backend string, parts int) [2]*Platform {
	t.Helper()
	var cfgs [2]Config
	switch backend {
	case "memory":
		st, b := state.NewMemory(), bus.NewMemory()
		for i := range cfgs {
			cfgs[i] = Config{Backends: Backends{State: st}, Bus: b}
		}
	case "postgres":
		for i, pool := range statetest.Pools(t, 2) {
			backends, release, err := OpenPostgres(t.Context(), pool)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = release() })
			cfgs[i] = Config{Backends: backends, Bus: backends.Bus}
		}
	}
	var out [2]*Platform
	for i, cfg := range cfgs {
		cfg.Workspace, cfg.EventPartitions = t.TempDir(), parts
		p, err := New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		// Two names whose parts both own some of, so the test shows
		// the parts spread (placed is a pure function of the names).
		p.observers.id = []string{"pod-a", "pod-b"}[i]
		out[i] = p
	}
	return out
}

// partsRead is the parts of tenant p reads now, by group and part.
func partsRead(p *Platform, tenant string) map[observerPart]bool {
	p.observers.mu.Lock()
	defer p.observers.mu.Unlock()
	out := map[observerPart]bool{}
	for k := range p.observers.running {
		if k.tenant == tenant {
			out[k] = true
		}
	}
	return out
}

// awaitPlaced waits until each part of tenant is read by exactly one of ps,
// as each one's view of both members places it.
func awaitPlaced(t *testing.T, ps [2]*Platform, tenant string, parts int) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		a, b := partsRead(ps[0], tenant), partsRead(ps[1], tenant)
		ok := len(a)+len(b) == len(observerGroups)*parts
		for k := range a {
			ok = ok && !b[k]
		}
		for _, p := range ps {
			p.observers.mu.Lock()
			m := p.observers.members
			p.observers.mu.Unlock()
			if m == nil {
				ok = false
				continue
			}
			m.mu.Lock()
			ok = ok && len(m.live) == 2
			m.mu.Unlock()
		}
		if ok {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the parts were never placed: %v and %v", a, b)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// Two processes on one database share a tenant's parts: each part is read
// by one of them, each event is folded once, and a run's events are folded
// in order by the one process that reads its part.
func TestTwoProcessesFoldOneTenantsPartsOnceAndInOrder(t *testing.T) {
	for _, backend := range []string{"memory", "postgres"} {
		t.Run(backend, func(t *testing.T) {
			shortBeats(t)
			const tenant, parts, runCount, seqs = "split", 4, 24, 6
			ps := foldPair(t, backend, parts)
			type folded struct {
				by  string
				seq uint64
			}
			var mu sync.Mutex
			got := map[string][]folded{}
			for i, p := range ps {
				name := []string{"pod-a", "pod-b"}[i]
				p.afterFold = func(e event.Envelope) {
					if e.Tenant != tenant {
						return
					}
					mu.Lock()
					defer mu.Unlock()
					got[e.Run] = append(got[e.Run], folded{name, e.Seq})
				}
				runUntilCleanup(t, p)
			}
			for _, p := range ps {
				p.watch(tenant)
			}
			awaitPlaced(t, ps, tenant, parts)

			// Each run's events, its runs interleaved, as runs running
			// side by side publish them.
			ctx := t.Context()
			ids := make([]string, runCount)
			for i := range ids {
				ids[i] = fmt.Sprintf("run-%02d", i)
			}
			for seq := uint64(1); seq <= seqs; seq++ {
				for _, id := range ids {
					e := event.Envelope{
						ID: fmt.Sprintf("%s-%d", id, seq), Tenant: tenant, Run: id, Seq: seq,
						Channel: wire.ChannelScheme + "://api/" + id, Source: wire.SourceOf("api", tenant),
						Type: event.TypeText, Data: event.Text{Text: "word"}, Time: time.Now(),
					}
					if err := ps[0].broker.Publish(ctx, e); err != nil {
						t.Fatal(err)
					}
				}
			}
			total := func() int {
				mu.Lock()
				defer mu.Unlock()
				n := 0
				for _, fs := range got {
					n += len(fs)
				}
				return n
			}
			for deadline := time.Now().Add(30 * time.Second); total() < runCount*seqs; time.Sleep(20 * time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatalf("folded %d of %d events", total(), runCount*seqs)
				}
			}
			// Anything folded twice would come in now.
			time.Sleep(500 * time.Millisecond)

			mu.Lock()
			defer mu.Unlock()
			by := map[string]int{}
			for _, id := range ids {
				fs := got[id]
				want := placed([]string{"pod-a", "pod-b"}, tenant, ObserverGroup, partitionOf(id, parts))
				var order []uint64
				for _, f := range fs {
					if f.by != want {
						t.Errorf("%s (part %d) was folded on %s; %s owns its part", id, partitionOf(id, parts), f.by, want)
					}
					order = append(order, f.seq)
				}
				if !slices.Equal(order, []uint64{1, 2, 3, 4, 5, 6}) {
					t.Errorf("%s was folded in the order %v", id, order)
				}
				by[want]++
			}
			if by["pod-a"] == 0 || by["pod-b"] == 0 {
				t.Fatalf("one process folded every run: %v", by)
			}
		})
	}
}

// A run whose ending is slow holds up no other run: the fold goes on, and
// other runs end, while it waits.
func TestASlowEndingHoldsUpNoOtherRun(t *testing.T) {
	p, err := New(Config{Workspace: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	const tenant = "acme"
	if _, err := p.Agents.Create(t.Context(), tenant, wire.AgentSpec{Name: "lead", Model: "offline", Provider: "offline", SystemPrompt: "Lead."}, "test"); err != nil {
		t.Fatal(err)
	}
	slow := make(chan string, 1)
	release := make(chan struct{})
	// The first ending waits; sync.Once would hold every later one too.
	var held atomic.Bool
	p.beforeEnding = func(run runs.Run) {
		if held.CompareAndSwap(false, true) {
			slow <- run.ID
			<-release
		}
	}
	// What the fold itself reached, apart from the reconciler, which also
	// ends runs from the ledger.
	var mu sync.Mutex
	folded := map[string]bool{}
	p.afterFold = func(e event.Envelope) {
		if _, ok := e.Data.(event.Completed); ok {
			mu.Lock()
			folded[e.Run] = true
			mu.Unlock()
		}
	}
	runUntilCleanup(t, p)
	t.Cleanup(func() { close(release) })

	invoke := func(id string) runs.Run {
		t.Helper()
		r, err := p.Invoke(t.Context(), wire.NewEvent(wire.Raise{ID: id, Tenant: tenant, Agent: "lead", Origin: runs.OriginAPI, Text: "hello"}))
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	first := invoke("first")
	select {
	case id := <-slow:
		if id != first.ID {
			t.Fatalf("the slow ending is %s's, want %s's", id, first.ID)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the first run never ended")
	}

	// While the first run's ending waits, the fold reads later runs to
	// their ends, and their endings finish.
	later := []runs.Run{invoke("second"), invoke("third")}
	for _, r := range later {
		for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(10 * time.Millisecond) {
			mu.Lock()
			seen := folded[r.ID]
			mu.Unlock()
			if seen && !pendingCompletion(t, p, r.ID) {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("run %s: its completed event folded %v, its ending pending %v, while another run's ending waits", r.ID, seen, pendingCompletion(t, p, r.ID))
			}
		}
	}
	// Reported again by the reconciler, the held ending is not started a
	// second time in this process.
	if !pendingCompletion(t, p, first.ID) {
		t.Fatal("the slow run's ending finished while it was held")
	}
}

// pendingCompletion reports whether a run's completion actions are not all
// done yet.
func pendingCompletion(t *testing.T, p *Platform, id string) bool {
	t.Helper()
	pending, err := p.Runs.PendingCompletions()
	if err != nil {
		t.Fatal(err)
	}
	return slices.ContainsFunc(pending, func(r runs.Run) bool { return r.ID == id })
}

// A part reads only its own runs' events, passes over the rest and those at
// or below its floor, and commits what it passed over, so a part with no
// event of its own still moves its cursor.
func TestAPartReadsOnlyItsRuns(t *testing.T) {
	ctx := t.Context()
	b := bus.NewMemory()
	const tenant, parts = "acme", 3
	sub := bus.Subscription{Tenant: tenant, Channels: []string{wire.ChannelScheme + "://"}, Types: []string{"run"}}
	var mine, others []string
	for i := 0; len(mine) < 3 || len(others) < 3; i++ {
		id := fmt.Sprintf("r%d", i)
		if partitionOf(id, parts) == 1 {
			mine = append(mine, id)
		} else {
			others = append(others, id)
		}
	}
	publish := func(id string) {
		t.Helper()
		e := event.Envelope{ID: id, Tenant: tenant, Run: id, Seq: 1, Channel: wire.ChannelScheme + "://api/" + id,
			Source: wire.SourceOf("api", tenant), Type: event.TypeText, Data: event.Text{Text: "w"}, Time: time.Now()}
		if err := b.Publish(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	// The group before the split folded up to here.
	publish(mine[0])
	whole, err := b.Consume(ctx, ObserverGroup, sub)
	if err != nil {
		t.Fatal(err)
	}
	d, err := whole.Recv(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := whole.Commit(ctx, d.Pos); err != nil {
		t.Fatal(err)
	}
	_ = whole.Close()
	floor := d.Pos
	for _, id := range []string{others[0], mine[1], others[1], others[2], mine[2]} {
		publish(id)
	}

	s, err := filteredParts{b}.consumePart(ctx, ObserverGroup, sub, 1, parts)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	var read []string
	for range 2 {
		d, err := s.Recv(ctx)
		if err != nil {
			t.Fatal(err)
		}
		read = append(read, d.Event.Run)
	}
	if !slices.Equal(read, mine[1:]) {
		t.Fatalf("the part read %v, want %v (floor %d)", read, mine[1:], floor)
	}
	// Only other parts' events follow: the part passes over them and
	// commits past them while it waits for one of its own.
	for range 3 {
		publish(fmt.Sprintf("x-%d", time.Now().UnixNano()))
	}
	lag := func() bus.Lag {
		l, err := b.Lag(ctx, partitionGroup(ObserverGroup, 1, parts), bus.Subscription{Tenant: tenant})
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	wait, cancel := context.WithTimeout(ctx, 2*observeCommitEvery)
	defer cancel()
	for {
		d, err := s.Recv(wait)
		if err != nil {
			break
		}
		if partitionOf(d.Event.Run, parts) != 1 {
			t.Fatalf("the part read %s, another part's", d.Event.Run)
		}
	}
	if l := lag(); l.Cursor == 0 || l.Cursor < floor {
		t.Fatalf("the part's cursor is %d, short of what it passed over (top %d)", l.Cursor, l.Top)
	}
}

// A process that joins takes parts only from no one: no part moves between
// the processes that were there, so a start or a stop moves only its share.
func TestPartsMoveOnlyToAProcessThatJoins(t *testing.T) {
	two := []string{"pod-a", "pod-b"}
	three := []string{"pod-a", "pod-b", "pod-c"}
	moved, total := 0, 0
	for i := range 50 {
		tenant := fmt.Sprintf("t%d", i)
		for part := range 8 {
			before, after := placed(two, tenant, ObserverGroup, part), placed(three, tenant, ObserverGroup, part)
			total++
			if before != after {
				moved++
				if after != "pod-c" {
					t.Fatalf("%s part %d moved from %s to %s", tenant, part, before, after)
				}
			}
		}
	}
	// About a third should move.
	if moved < total/5 || moved > total/2 {
		t.Fatalf("%d of %d parts moved to the new process", moved, total)
	}
}
