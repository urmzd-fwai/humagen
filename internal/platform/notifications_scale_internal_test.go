package platform

import (
	"context"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/alerts"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/inbox"
	"github.com/urmzd/humagen/pkg/notifications"
	"github.com/urmzd/humagen/pkg/prefs"
	"github.com/urmzd/humagen/pkg/state"
	"github.com/urmzd/humagen/pkg/state/statetest"
	"github.com/urmzd/humagen/pkg/threads"
)

// countedState counts the statements a store is asked to run: a lookup, a
// batched lookup and a list are each one statement on Postgres.
type countedState struct {
	state.Store
	reads, writes atomic.Int64
	mu            sync.Mutex
	by            map[string]int
}

func (c *countedState) read(kind, namespace string) {
	c.reads.Add(1)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.by == nil {
		c.by = map[string]int{}
	}
	c.by[kind+" "+namespace]++
}

// quiet waits until the store has been asked nothing for 300ms, at most
// 20 seconds.
func (c *countedState) quiet() {
	deadline := time.Now().Add(20 * time.Second)
	last := c.reads.Load() + c.writes.Load()
	for time.Now().Before(deadline) {
		time.Sleep(300 * time.Millisecond)
		n := c.reads.Load() + c.writes.Load()
		if n == last {
			return
		}
		last = n
	}
}

// readsBy is the count of each kind of read in each namespace so far.
func (c *countedState) readsBy() map[string]int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return maps.Clone(c.by)
}

func (c *countedState) Get(ctx context.Context, namespace, tenant, key string) ([]byte, error) {
	c.read("lookup", namespace)
	return c.Store.Get(ctx, namespace, tenant, key)
}

func (c *countedState) Lookup(ctx context.Context, namespace, tenant, key string) (state.Record, error) {
	c.read("lookup", namespace)
	return c.Store.Lookup(ctx, namespace, tenant, key)
}

func (c *countedState) LookupMany(ctx context.Context, namespace, tenant string, keys []string) ([]state.Record, error) {
	c.read("many", namespace)
	return state.LookupMany(ctx, c.Store, namespace, tenant, keys)
}

func (c *countedState) List(ctx context.Context, namespace, tenant string, q state.Query) ([]state.Record, string, error) {
	c.read("list", namespace)
	return c.Store.List(ctx, namespace, tenant, q)
}

func (c *countedState) Write(ctx context.Context, namespace string, ops ...state.Op) error {
	c.writes.Add(1)
	return c.Store.Write(ctx, namespace, ops...)
}

// scalePlatform is a workspace on st where the people named are admins.
func scalePlatform(t *testing.T, st state.Store, now *time.Time, admins ...string) *Platform {
	t.Helper()
	policy := "role admin { allow * on * }"
	for _, a := range admins {
		policy += fmt.Sprintf(" grant admin to subject %q", a)
	}
	pol, err := auth.ParsePolicy("scale-test", policy)
	if err != nil {
		t.Fatal(err)
	}
	p, err := New(Config{Workspace: t.TempDir(), Backends: Backends{State: st}, Policy: pol, Now: func() time.Time { return *now }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	if _, err := p.Agents.Create(t.Context(), "acme", wire.AgentSpec{Name: "lead", Model: "offline", Provider: "offline", SystemPrompt: "Help"}, "test"); err != nil {
		t.Fatal(err)
	}
	return p
}

// ownSession is a session one person started, which they alone read.
func ownSession(t *testing.T, p *Platform, person string, n int, at time.Time) string {
	t.Helper()
	sid := fmt.Sprintf("s_%032x", n+1)
	if _, err := p.Threads.Create("acme", threads.Thread{ID: sid, Channel: "general", Title: "Session", CreatedBy: person, Visibility: threads.Private, Default: "lead", Agents: []string{"lead"}, Session: &threads.SessionIdentity{Agent: "lead", Parent: "console://" + person}}, at); err != nil {
		t.Fatal(err)
	}
	return sid
}

// The poll that reads a person's session alerts by whom they are for, and
// the alerts its messages stand for with each page of them, answers what the
// poll that read every alert of the workspace answered: an alert for them,
// for their role and for everyone, its transport repaired when it has none,
// and a message an alert projects; never another person's alert, a snoozed
// or resolved one, nor the message of a projection that was resolved.
func TestNotificationPollReadsSessionAlertsAsThePollThatReadEveryAlert(t *testing.T) {
	statetest.Each(t, func(t *testing.T, open func(*testing.T) state.Store) {
		now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
		p := scalePlatform(t, open(t), &now, "ada", "bo")
		who := p.byPolicy("acme", "ada")
		sid := ownSession(t, p, "ada", 0, now)
		policy := prefs.DefaultPersonal()
		for _, k := range []string{"urgent", "normal", "low", "failure", "mention"} {
			policy.Notifications[k] = prefs.Immediate
		}
		if _, err := p.Prefs.SetPersonal("acme", "ada", policy); err != nil {
			t.Fatal(err)
		}
		raise := func(title string, a alerts.Alert) alerts.Alert {
			t.Helper()
			a.Session, a.Title, a.At = sid, title, now
			if a.Priority == "" {
				a.Priority = alerts.Normal
			}
			out, err := p.CreateSessionAlert("acme", a)
			if err != nil {
				t.Fatal(err)
			}
			return out
		}
		raise("mine", alerts.Alert{Who: []string{"ada"}, Priority: alerts.Urgent})
		raise("bos", alerts.Alert{Who: []string{"bo"}})
		raise("admins", alerts.Alert{Who: []string{"role:admin"}})
		raise("everyones", alerts.Alert{Priority: alerts.Low})
		snoozed := raise("snoozed", alerts.Alert{Who: []string{"ada"}})
		resolved := raise("resolved", alerts.Alert{Who: []string{"ada"}})
		if _, err := p.Alerts.ChangeState("acme", snoozed.ID, "ada", alerts.Snoozed, now.Add(time.Hour), now); err != nil {
			t.Fatal(err)
		}
		if _, err := p.Alerts.ChangeState("acme", resolved.ID, "ada", alerts.Resolved, time.Time{}, now); err != nil {
			t.Fatal(err)
		}
		// Kept without its transport, as an interrupted CreateSessionAlert
		// leaves it.
		bare, err := p.Alerts.CreateSession("acme", alerts.Alert{Session: sid, Title: "bare", Priority: alerts.Normal, Who: []string{"ada"}, At: now})
		if err != nil {
			t.Fatal(err)
		}
		// Two messages an alert projects: one stays open, one's alert is
		// resolved while its message stays open.
		for _, key := range []string{"projected", "projected-resolved"} {
			if err := p.completionInbox("acme", key, inbox.Message{Kind: inbox.KindFailure, Subject: key, To: "ada", Source: inbox.Source{Thread: sid}}, now); err != nil {
				t.Fatal(err)
			}
		}
		projected, err := p.Alerts.Projected("acme", []string{"projected-resolved"})
		if err != nil || projected["projected-resolved"] == "" {
			t.Fatalf("no projection: %v %v", projected, err)
		}
		if _, err := p.Alerts.ChangeState("acme", projected["projected-resolved"], "ada", alerts.Resolved, time.Time{}, now); err != nil {
			t.Fatal(err)
		}
		oldStore, _ := notifications.Open(state.NewMemory())
		newStore, _ := notifications.Open(state.NewMemory())
		poll := func(step string, want []string) {
			t.Helper()
			got, err := p.notificationsFor(who, newStore)
			if err != nil {
				t.Fatalf("%s: new: %v", step, err)
			}
			was, err := p.readAMessageNotificationsFor(who, oldStore)
			if err != nil {
				t.Fatalf("%s: old: %v", step, err)
			}
			if a, b := notificationShape(was), notificationShape(got); !reflect.DeepEqual(a, b) {
				t.Fatalf("%s: old and new differ\nold: %v\nnew: %v", step, a, b)
			}
			subjects := []string{}
			for _, n := range got {
				for _, it := range n.Items {
					subjects = append(subjects, it.Subject)
				}
			}
			slices.Sort(subjects)
			if !slices.Equal(subjects, want) {
				t.Fatalf("%s: delivered %v, want %v", step, subjects, want)
			}
		}
		poll("first", []string{"admins", "bare", "everyones", "mine", "projected"})
		if _, ok := p.Inbox.ByKey("acme", alertKey(bare.ID)); !ok {
			t.Fatal("the poll did not repair the bare alert's transport")
		}
		now = now.Add(2 * time.Hour)
		poll("snooze over", []string{"admins", "bare", "everyones", "mine", "projected", "snoozed"})
	})
}

// One person's notification poll asks the store for the same number of
// statements whether the workspace holds 20 people or 200, each with their
// own session alerts and messages: it reads the person's own alerts and
// routes, not the workspace's.
func TestNotificationPollReadsAboutTheSameAsAlertsAndPeopleGrow(t *testing.T) {
	statetest.Each(t, func(t *testing.T, open func(*testing.T) state.Store) {
		reads := map[int]int64{}
		by := map[int]map[string]int{}
		for _, people := range []int{20, 200} {
			now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
			st := &countedState{Store: open(t)}
			p := scalePlatform(t, st, &now, "p-3")
			for i := range people {
				person := fmt.Sprintf("p-%d", i)
				sid := ownSession(t, p, person, i, now)
				for j := range 2 {
					if _, err := p.CreateSessionAlert("acme", alerts.Alert{Session: sid, Title: fmt.Sprintf("%s-%d", person, j), Priority: alerts.Urgent, Who: []string{person}, At: now}); err != nil {
						t.Fatal(err)
					}
				}
				for j := range 3 {
					if _, _, err := p.Inbox.Raise("acme", fmt.Sprintf("mention-%d-%d", i, j), inbox.Message{Kind: inbox.KindMention, Subject: "hi", To: person, Source: inbox.Source{Thread: sid}}, now); err != nil {
						t.Fatal(err)
					}
				}
			}
			who := p.byPolicy("acme", "p-3")
			if _, err := p.notificationsFor(who, p.Notifications); err != nil {
				t.Fatal(err)
			}
			// Work the alerts started runs beside the poll (triage,
			// housekeeping) and adds its own statements now and then: the
			// poll is measured once the store has been quiet a while, and
			// its own cost is the least of three.
			var got []Notification
			for range 3 {
				st.quiet()
				before, was := st.reads.Load(), st.readsBy()
				polled, err := p.notificationsFor(who, p.Notifications)
				if err != nil {
					t.Fatal(err)
				}
				n := st.reads.Load() - before
				if _, seen := reads[people]; seen && n >= reads[people] {
					continue
				}
				got, reads[people], by[people] = polled, n, st.readsBy()
				for k, n := range was {
					if by[people][k] -= n; by[people][k] == 0 {
						delete(by[people], k)
					}
				}
			}
			items := 0
			for _, n := range got {
				items += len(n.Items)
				for _, it := range n.Items {
					if !strings.HasPrefix(it.Subject, "p-3-") {
						t.Fatalf("delivered another person's alert: %+v", it)
					}
				}
			}
			if items != 2 {
				t.Fatalf("delivered %d items to p-3, want their two alerts: %+v", items, got)
			}
		}
		t.Logf("statements of one poll: %d among 20 people %v, %d among 200 %v", reads[20], by[20], reads[200], by[200])
		if reads[200] > reads[20] {
			t.Fatalf("one poll read %d statements among 20 people and %d among 200; want no more among 200", reads[20], reads[200])
		}
	})
}
