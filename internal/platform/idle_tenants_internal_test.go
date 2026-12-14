package platform

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/urmzd/humagen-sdk/orchestration/egress"
	"github.com/urmzd/humagen-sdk/orchestration/event"

	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/runs"
)

// shortIdle makes tenants go idle quickly for one test.
func shortIdle(t *testing.T) {
	t.Helper()
	scan, after := idleScan, idleAfter
	idleScan, idleAfter = 20*time.Millisecond, 200*time.Millisecond
	t.Cleanup(func() { idleScan, idleAfter = scan, after })
}

// isWatched reports whether p watches tenant, and how many observer parts
// it reads for it.
func isWatched(p *Platform, tenant string) (bool, int) {
	p.watching.mu.Lock()
	_, started := p.watching.stops[tenant]
	p.watching.mu.Unlock()
	return started, len(partsRead(p, tenant))
}

func awaitWatched(t *testing.T, p *Platform, tenant string, want bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		watched, parts := isWatched(p, tenant)
		if watched == want && (parts > 0) == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("tenant %s watched %v with %d parts read, want watched %v", tenant, watched, parts, want)
		}
	}
}

// A tenant whose events stay still is no longer watched, and holds no
// reader on the bus. Watched again, its observer reads on from its cursor,
// so what was published while it was idle is folded.
func TestAnIdleTenantIsUnwatchedAndCatchesUpWhenWatchedAgain(t *testing.T) {
	shortIdle(t)
	p, err := New(Config{Workspace: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	const tenant = "quiet"
	var mu sync.Mutex
	var folded []string
	p.afterFold = func(e event.Envelope) {
		if e.Tenant == tenant {
			mu.Lock()
			folded = append(folded, e.ID)
			mu.Unlock()
		}
	}
	runUntilCleanup(t, p)
	publish := func(id string) {
		t.Helper()
		e := event.Envelope{ID: id, Tenant: tenant, Run: id, Seq: 1, Channel: wire.ChannelScheme + "://api/" + id,
			Source: wire.SourceOf("api", tenant), Type: event.TypeText, Data: event.Text{Text: "w"}, Time: time.Now()}
		if err := p.broker.Publish(t.Context(), e); err != nil {
			t.Fatal(err)
		}
	}
	foldedIDs := func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), folded...)
	}

	p.watch(tenant)
	publish("before")
	for deadline := time.Now().Add(10 * time.Second); len(foldedIDs()) < 1; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the first event was never folded")
		}
	}
	awaitWatched(t, p, tenant, false)

	// Published while nobody watches: it waits on the bus.
	publish("while-idle")
	time.Sleep(100 * time.Millisecond)
	if got := foldedIDs(); len(got) != 1 {
		t.Fatalf("folded %v while the tenant was not watched", got)
	}

	p.watch(tenant)
	awaitWatched(t, p, tenant, true)
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		got := foldedIDs()
		if len(got) == 2 && got[1] == "while-idle" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("watched again, the tenant folded %v", got)
		}
	}
}

// A tenant with a run not yet ended is not idle, however still its events.
func TestATenantWithAnUnfinishedRunStaysWatched(t *testing.T) {
	shortIdle(t)
	p, err := New(Config{Workspace: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	runUntilCleanup(t, p)
	const tenant = "waiting"
	if err := p.Runs.Record("r-waiting", wire.NewEvent(wire.Raise{ID: "r-waiting", Tenant: tenant, Agent: "lead", Origin: runs.OriginAPI, Text: "hi", At: time.Now()}), 1); err != nil {
		t.Fatal(err)
	}
	p.watch(tenant)
	awaitWatched(t, p, tenant, true)
	time.Sleep(5 * idleAfter)
	if watched, parts := isWatched(p, tenant); !watched || parts == 0 {
		t.Fatalf("a tenant with an unfinished run: watched %v, %d parts read", watched, parts)
	}
}

// A tenant watched again just after it went idle starts its delivery once
// the last one has wound down, and the platform goes on.
func TestATenantWatchedAgainRightAwayDeliversAgain(t *testing.T) {
	p, err := New(Config{Workspace: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- p.Run(ctx) }()
	const tenant = "flicker"
	for range 20 {
		p.watch(tenant)
		p.unwatch(tenant)
	}
	p.watch(tenant)
	awaitWatched(t, p, tenant, true)
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("platform stopped with %v", err)
	}
}

// A tenant's delivery started while its last one still runs waits for it,
// in place of failing, and runs once it ends.
func TestADeliveryWaitsForTheLastOneOfItsTenant(t *testing.T) {
	p, err := New(Config{Workspace: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	const tenant = "acme"
	last, endLast := context.WithCancel(t.Context())
	lastDone := make(chan error, 1)
	// Started as the next one is, since the probes below may hold the
	// tenant for a moment themselves.
	go func() { lastDone <- p.deliverTenant(last, tenant) }()
	// The last delivery holds the tenant once a second one is refused.
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		probe, cancel := context.WithCancel(t.Context())
		cancel()
		if err := p.deliver.Run(probe, tenant); errors.Is(err, egress.ErrRunning) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the last delivery never started")
		}
	}
	next, endNext := context.WithCancel(t.Context())
	nextDone := make(chan error, 1)
	go func() { nextDone <- p.deliverTenant(next, tenant) }()
	select {
	case err := <-nextDone:
		t.Fatalf("the next delivery returned %v while the last one ran", err)
	case <-time.After(200 * time.Millisecond):
	}
	endLast()
	if err := <-lastDone; err != nil {
		t.Fatal(err)
	}
	// Now it runs: a third is refused while it does.
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		probe, cancel := context.WithCancel(t.Context())
		cancel()
		if err := p.deliver.Run(probe, tenant); errors.Is(err, egress.ErrRunning) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the next delivery never ran")
		}
	}
	endNext()
	if err := <-nextDone; err != nil {
		t.Fatalf("the next delivery stopped with %v", err)
	}
}
