package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/urmzd/humagen/internal/platform"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/inbox"
	"github.com/urmzd/humagen/pkg/prefs"
	"github.com/urmzd/humagen/pkg/state"
	"github.com/urmzd/humagen/pkg/state/statetest"
)

// slowStore makes each statement wait as a round trip to a database over a
// network does, so a test can time a read as production pays for it.
type slowStore struct {
	state.Store
	trip atomic.Int64
}

func (s *slowStore) wait() { time.Sleep(time.Duration(s.trip.Load())) }

func (s *slowStore) Get(ctx context.Context, namespace, tenant, key string) ([]byte, error) {
	s.wait()
	return s.Store.Get(ctx, namespace, tenant, key)
}

func (s *slowStore) Lookup(ctx context.Context, namespace, tenant, key string) (state.Record, error) {
	s.wait()
	return s.Store.Lookup(ctx, namespace, tenant, key)
}

func (s *slowStore) LookupMany(ctx context.Context, namespace, tenant string, keys []string) ([]state.Record, error) {
	s.wait()
	return s.Store.(state.Many).LookupMany(ctx, namespace, tenant, keys)
}

func (s *slowStore) List(ctx context.Context, namespace, tenant string, q state.Query) ([]state.Record, string, error) {
	s.wait()
	return s.Store.List(ctx, namespace, tenant, q)
}

func (s *slowStore) Write(ctx context.Context, namespace string, ops ...state.Op) error {
	s.wait()
	return s.Store.Write(ctx, namespace, ops...)
}

// seedNotifications raises n inbox messages for the reader about the
// sessions and runs seedVolume wrote: mentions, results and failures, one in
// ten unread, as an inbox a person has mostly read looks.
func seedNotifications(t testing.TB, p *platform.Platform, reader auth.Principal, n int) {
	t.Helper()
	ctx := context.Background()
	sessions, _, err := p.SessionsPage(ctx, reader, platform.SessionQuery{Mine: true, Roots: true}, 200, "")
	if err != nil || len(sessions) == 0 {
		t.Fatalf("the reader's sessions = %d, %v", len(sessions), err)
	}
	type about struct{ project, thread, run string }
	places := []about{}
	for _, s := range sessions {
		turns, err := p.Runs.Conversation(reader.Tenant, s.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range turns {
			places = append(places, about{s.Project, s.ID, r.ID})
		}
	}
	policy := prefs.DefaultPersonal()
	for _, kind := range []string{"mention", "result", "failure"} {
		policy.Notifications[kind] = prefs.Immediate
	}
	if _, err := p.Prefs.SetPersonal(reader.Tenant, reader.Subject, policy); err != nil {
		t.Fatal(err)
	}
	kinds := []inbox.Kind{inbox.KindMention, inbox.KindResult, inbox.KindFailure}
	for i := range n {
		at := places[i%len(places)]
		m, _, err := p.Inbox.Raise(reader.Tenant, fmt.Sprintf("seed-notification-%d", i), inbox.Message{
			Kind: kinds[i%len(kinds)], To: reader.Subject, Subject: fmt.Sprintf("Generated notification %d", i),
			Source: inbox.Source{Project: at.project, Thread: at.thread, Run: at.run, Agent: "helper"},
		}, time.Now().UTC())
		if err != nil {
			t.Fatal(err)
		}
		if i%10 != 0 {
			if _, err := p.Inbox.Read(reader.Tenant, m.ID, reader.Subject, true, time.Now().UTC()); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// The native notification poll, which every open console tab makes every
// five seconds, costs a bounded number of statements however many messages
// the reader's inbox holds: it reads its pages of the inbox, the threads and
// runs those are about together, and nothing a message.
func TestNotificationPollReadsAreBoundedByItsPagesNotTheInbox(t *testing.T) {
	statetest.Each(t, func(t *testing.T, open func(*testing.T) state.Store) {
		cost := map[int]reads{}
		for _, n := range []int{100, 500} {
			reader := auth.Principal{Subject: "ana", Tenant: "acme", Kind: auth.User, Name: "Ana", Roles: []auth.Role{auth.Operator}}
			f, store := quietFixture(t, open(t), func(p *platform.Platform) {
				seedVolume(t, p, reader, volume{Sessions: 10, Runs: 30, Alerts: 6, Parallel: 4})
				seedNotifications(t, p, reader, n)
			})
			tok := f.person(t, "acme", "ana", "Ana", "humagen-operators")
			// The first poll delivers what is due; the next ones are what a
			// tab pays every five seconds.
			res, body := f.do(t, nil, "GET", "/api/me/notifications", tok, "")
			if res.StatusCode != http.StatusOK {
				t.Fatalf("GET /api/me/notifications = %d %v", res.StatusCode, body)
			}
			if got := len(body["notifications"].([]any)); got == 0 {
				t.Fatalf("%d messages: the first poll delivered nothing", n)
			}
			store.idle(t)
			cost[n] = store.during(func() {
				if res, body := f.do(t, nil, "GET", "/api/me/notifications", tok, ""); res.StatusCode != http.StatusOK {
					t.Fatalf("GET /api/me/notifications = %d %v", res.StatusCode, body)
				}
			})
			t.Logf("%d messages: %d statements: %d lookups, %d batched reads, %d lists, %d writes %v", n, cost[n].total(), cost[n].lookups, cost[n].many, cost[n].lists, cost[n].writes, cost[n].by)
		}
		small, large := cost[100], cost[500]
		// The messages a poll tracks past its pages are read together, a
		// few statements more; a read a message would cost hundreds.
		if large.total() > small.total()+16 || large.lookups > small.lookups+8 {
			t.Errorf("a poll made %d statements (%d single reads) with 100 messages and %d (%d) with 500; want it bounded by its pages: %v", small.total(), small.lookups, large.total(), large.lookups, large.by)
		}
	})
}

// TestNotificationPollTiming times the poll over an inbox of 500 messages
// with each statement paying a round trip of $HUMAGEN_PERF_TRIP (for
// example 1ms), as a database behind a proxy does. It is skipped without
// the variable.
func TestNotificationPollTiming(t *testing.T) {
	trip, err := time.ParseDuration(os.Getenv("HUMAGEN_PERF_TRIP"))
	if err != nil {
		t.Skip("set HUMAGEN_PERF_TRIP to time the notification poll")
	}
	reader := auth.Principal{Subject: "ana", Tenant: "acme", Kind: auth.User, Name: "Ana", Roles: []auth.Role{auth.Operator}}
	slow := &slowStore{Store: state.NewMemory()}
	f, counting := quietFixture(t, slow, func(p *platform.Platform) {
		seedVolume(t, p, reader, volume{Sessions: 10, Runs: 30, Alerts: 6, Parallel: 4})
		seedNotifications(t, p, reader, 500)
	})
	tok := f.person(t, "acme", "ana", "Ana", "humagen-operators")
	f.do(t, nil, "GET", "/api/me/notifications", tok, "")
	slow.trip.Store(int64(trip))
	const polls = 5
	var spent time.Duration
	var statements int64
	for range polls {
		started := time.Now()
		got := counting.during(func() {
			if res, body := f.do(t, nil, "GET", "/api/me/notifications", tok, ""); res.StatusCode != http.StatusOK {
				t.Fatalf("GET /api/me/notifications = %d %v", res.StatusCode, body)
			}
		})
		spent += time.Since(started)
		statements += got.total()
	}
	t.Logf("500 messages, %s a statement: %s and %d statements a poll", trip, (spent / polls).Round(time.Millisecond), statements/polls)
}
