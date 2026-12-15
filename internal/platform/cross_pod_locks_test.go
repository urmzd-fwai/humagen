package platform_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/urmzd/humagen-sdk/orchestration/event"
	"github.com/urmzd/humagen/internal/platform"
	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/call"
	"github.com/urmzd/humagen/pkg/join"
	"github.com/urmzd/humagen/pkg/runs"
	"github.com/urmzd/humagen/pkg/state/statetest"
	"github.com/urmzd/humagen/pkg/threads"
)

// replicaPair runs two platforms on one Postgres, each with its own pool and
// its own locks, as two replicas of one deployment do, with the agents start
// gives a test and a worker helper may call.
func replicaPair(t *testing.T, cfg platform.Config) (a, b *platform.Platform) {
	t.Helper()
	var ps [2]*platform.Platform
	for i, pool := range statetest.Pools(t, 2) {
		backends, release, err := platform.OpenPostgres(t.Context(), pool)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = release() })
		c := cfg
		c.Backends, c.Bus = backends, backends.Bus
		if c.Router == nil {
			c.Router = func(string) join.Asker { return join.Words }
		}
		ps[i], _ = runningWith(t, c)
	}
	for _, spec := range []wire.AgentSpec{
		{Name: "lead", Model: "offline", Provider: "offline", SystemPrompt: "Lead.", Access: wire.Access{Spawn: []string{"helper", "worker"}}},
		{Name: "helper", Model: "offline", Provider: "offline", SystemPrompt: "Help.", Access: wire.Access{Spawn: []string{"worker"}}},
		{Name: "worker", Model: "offline", Provider: "offline", SystemPrompt: "Work."},
	} {
		if _, err := ps[0].Agents.Create(t.Context(), tenant, spec, "test"); err != nil {
			t.Fatal(err)
		}
	}
	return ps[0], ps[1]
}

// A conversation moved through one replica while a message posted through
// the other is starting its run: the move waits for the run to be filed and
// then finds it, so no run is filed in the project the conversation left.
func TestAMoveOnOneReplicaWaitsForARunFiledOnTheOther(t *testing.T) {
	for _, move := range []struct {
		name string
		do   func(ctx context.Context, p *platform.Platform, th threads.Thread) error
	}{
		{"share", func(ctx context.Context, p *platform.Platform, th threads.Thread) error {
			_, err := p.ShareThread(ctx, operator, th.ID, platform.ThreadShare{Project: "Field"})
			return err
		}},
		{"update", func(ctx context.Context, p *platform.Platform, th threads.Thread) error {
			_, err := p.UpdateThread(ctx, operator, th.ID, platform.ThreadUpdate{Version: th.Version, Project: "Field", Agents: th.Agents, Mode: th.Mode})
			return err
		}},
	} {
		t.Run(move.name, func(t *testing.T) {
			a, b := replicaPair(t, platform.Config{})
			ctx := t.Context()
			field(t, a)
			workIn(t, a, "Initech", operator)
			workIn(t, a, "Field", operator)
			seePeople(t, a, operator)
			got, err := a.StartThread(ctx, operator, platform.ThreadInput{Project: "Initech", Text: "notes", Visibility: threads.Private})
			if err != nil {
				t.Fatal(err)
			}
			id := got.Thread.ID

			// The run on b is accepted and then slow to be recorded.
			accepted := make(chan struct{})
			var once sync.Once
			b.AfterAccept(func(event.Envelope) {
				once.Do(func() {
					close(accepted)
					time.Sleep(700 * time.Millisecond)
				})
			})
			type result struct {
				posted platform.Posted
				err    error
			}
			done := make(chan result, 1)
			go func() {
				posted, err := b.PostMessage(ctx, operator, id, platform.MessageInput{Text: "@helper go"})
				done <- result{posted, err}
			}()
			select {
			case <-accepted:
			case <-time.After(30 * time.Second):
				t.Fatal("the run on the other replica was never accepted")
			}
			// The thread as a person sees it now: the message is posted,
			// its run not yet filed.
			th, err := a.ThreadRecord(tenant, id)
			if err != nil {
				t.Fatal(err)
			}
			moveErr := move.do(ctx, a, th)
			res := <-done
			if res.err != nil {
				t.Fatal(res.err)
			}
			if len(res.posted.Runs) != 1 {
				t.Fatalf("the message started %d runs", len(res.posted.Runs))
			}
			run, err := a.Runs.Get(tenant, res.posted.Runs[0].ID)
			if err != nil {
				t.Fatal(err)
			}
			after, err := a.ThreadRecord(tenant, id)
			if err != nil {
				t.Fatal(err)
			}
			if run.Project != after.Project {
				t.Fatalf("a run was filed in %s while its conversation is in %s (the move: %v)", run.Project, after.Project, moveErr)
			}
			if moveErr == nil {
				t.Fatalf("the conversation moved to %s without its run being reviewed", after.Project)
			}
		})
	}
}

// Calls from one run made through two replicas at once are judged one at a
// time: no more pass than its fan-out allows, and no more lease is granted
// than it has.
func TestCallsThroughTwoReplicasKeepToTheFanOutAndTheBudget(t *testing.T) {
	// Neither replica executes turns: the runs stay in flight, so every
	// call is judged on its caller's counts alone.
	a, b := replicaPair(t, platform.Config{Role: platform.RoleAPI, Limits: call.Limits{MaxDepth: 3, MaxFanOut: 2}})
	ctx := t.Context()
	// race makes the calls at once, half through each replica, and returns
	// their errors.
	race := func(n int, req func(i int) (string, call.Request)) []error {
		errs := make([]error, n)
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i := range n {
			p := a
			if i%2 == 1 {
				p = b
			}
			wg.Go(func() {
				<-start
				parent, r := req(i)
				_, errs[i] = p.Call(ctx, tenant, parent, r)
			})
		}
		close(start)
		wg.Wait()
		return errs
	}
	count := func(errs []error, refusal error) (passed, refused int) {
		for _, err := range errs {
			switch {
			case err == nil:
				passed++
			case errors.Is(err, refusal):
				refused++
			default:
				t.Fatalf("a call failed for another reason: %v", err)
			}
		}
		return passed, refused
	}

	for round := range 4 {
		parent, err := a.Invoke(ctx, tag(fmt.Sprintf("fan-%d", round), "lead"))
		if err != nil {
			t.Fatal(err)
		}
		errs := race(4, func(i int) (string, call.Request) {
			return parent.ID, call.Request{Key: fmt.Sprintf("k%d", i), Agent: "helper", Text: "go", Mode: call.Delegate}
		})
		if passed, refused := count(errs, call.ErrFanOut); passed != 2 || refused != 2 {
			t.Fatalf("round %d: %d calls passed a fan-out of 2, %d were refused", round, passed, refused)
		}
		if got, _ := a.Runs.Get(tenant, parent.ID); got.Calls != 2 {
			t.Fatalf("round %d: the caller counts %d calls", round, got.Calls)
		}
	}

	for round := range 4 {
		parent, err := a.Invoke(ctx, tag(fmt.Sprintf("budget-%d", round), "lead"))
		if err != nil {
			t.Fatal(err)
		}
		metered, err := a.Call(ctx, tenant, parent.ID, call.Request{Key: "metered", Agent: "helper", Text: "go", Mode: call.Delegate, Lease: 1000})
		if err != nil {
			t.Fatal(err)
		}
		errs := race(2, func(i int) (string, call.Request) {
			return metered.ID, call.Request{Key: fmt.Sprintf("k%d", i), Agent: "worker", Text: "go", Mode: call.Delegate, Lease: 600}
		})
		if passed, refused := count(errs, call.ErrBudget); passed != 1 || refused != 1 {
			t.Fatalf("round %d: %d calls of 600 passed a lease of 1,000, %d were refused", round, passed, refused)
		}
		if got, _ := a.Runs.Get(tenant, metered.ID); got.Granted != 600 {
			t.Fatalf("round %d: the caller granted %d of its 1,000", round, got.Granted)
		}
	}
}

// Review clicks on one alert through two replicas at once open one session
// and start one recap.
func TestReviewsOfOneAlertThroughTwoReplicasStartOneRecap(t *testing.T) {
	a, b := replicaPair(t, platform.Config{TestBuiltinProvider: "offline", TestBuiltinModel: "offline"})
	field(t, a)
	a.SeePerson(admin)
	b.SeePerson(admin)
	root, err := a.StartSession(t.Context(), admin, platform.SessionInput{Project: "Field", Agent: "lead", Text: "Find the quarterly report"})
	if err != nil {
		t.Fatal(err)
	}
	alert := failedTools(t, a, firstRun(t, a, root))
	const clicks = 6
	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		ids     = map[string]bool{}
		started int
	)
	start := make(chan struct{})
	for i := range clicks {
		p := a
		if i%2 == 1 {
			p = b
		}
		wg.Go(func() {
			<-start
			v, ok, err := p.ReviewAlert(t.Context(), admin, alert.ID)
			if err != nil {
				t.Error(err)
				return
			}
			mu.Lock()
			defer mu.Unlock()
			ids[v.ID] = true
			if ok {
				started++
			}
		})
	}
	close(start)
	wg.Wait()
	if len(ids) != 1 || started != 1 {
		t.Fatalf("%d clicks through two replicas opened %d sessions and started %d recaps", clicks, len(ids), started)
	}
	for id := range ids {
		v, err := a.ReadSession(t.Context(), admin, id, "", "", false)
		if err != nil {
			t.Fatal(err)
		}
		asks := 0
		for _, m := range v.Messages {
			if m.Run != nil {
				await(t, a, m.Run.ID, runs.Completed)
				asks++
			}
		}
		if asks != 1 {
			t.Fatalf("the review session holds %d asks", asks)
		}
	}
}
