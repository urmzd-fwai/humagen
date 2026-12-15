package platform

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/inbox"
	"github.com/urmzd/humagen/pkg/notifications"
	"github.com/urmzd/humagen/pkg/prefs"
	"github.com/urmzd/humagen/pkg/state"
	"github.com/urmzd/humagen/pkg/state/statetest"
	"github.com/urmzd/humagen/pkg/threads"
)

// countingRelay accepts every message, counting them by mailbox and how
// many it was sending at once at most.
type countingRelay struct {
	mu      sync.Mutex
	to      map[string]int
	ids     map[string]bool
	sending int
	most    int
}

func (r *countingRelay) Send(_ context.Context, m notifications.EmailMessage) error {
	r.mu.Lock()
	r.sending++
	r.most = max(r.most, r.sending)
	r.mu.Unlock()
	time.Sleep(2 * time.Millisecond)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sending--
	r.to[m.To]++
	r.ids[m.ID] = true
	return nil
}

// waitWake waits until the inbox's notice of a message reached the email
// worker's collection.
func waitWake(t *testing.T, p *Platform, id string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		p.emailWakes.mu.Lock()
		held := p.emailWakes.ids["acme"][id]
		p.emailWakes.mu.Unlock()
		if held {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("the notice of %s did not reach the email worker", id)
}

// Email reaches 200 people with something pending in one pass, a few at a
// time as the workers setting says, each once: not five people a minute.
// A later pass sends nothing again. A message to one person makes that
// person due, and the next pass sends to them alone, reading the due index
// in place of every mapped person's inbox.
func TestEmailReaches200PeopleInOnePass(t *testing.T) {
	statetest.Each(t, func(t *testing.T, open func(*testing.T) state.Store) {
		const people = 200
		now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
		policy := "role reader { allow read on * }"
		mailboxes := map[string]string{}
		for i := range people {
			subject := fmt.Sprintf("p-%d", i)
			policy += fmt.Sprintf(" grant reader to subject %q", subject)
			mailboxes[subject] = subject + "@example.test"
		}
		pol, err := auth.ParsePolicy("email-scale", policy)
		if err != nil {
			t.Fatal(err)
		}
		relay := &countingRelay{to: map[string]int{}, ids: map[string]bool{}}
		st := &countedState{Store: open(t)}
		p, err := New(Config{Workspace: t.TempDir(), Backends: Backends{State: st}, Policy: pol, Now: func() time.Time { return now },
			Email: &EmailConfig{Sender: relay, PublicURL: "https://humagen.example.test", Recipients: map[string]map[string]string{"acme": mailboxes}, Workers: 6}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = p.Close() })
		pref := prefs.DefaultPersonal()
		pref.Email = true
		pref.Notifications["mention"] = prefs.Immediate
		for i := range people {
			subject := fmt.Sprintf("p-%d", i)
			if _, err := p.Prefs.SetPersonal("acme", subject, pref); err != nil {
				t.Fatal(err)
			}
			if _, _, err := p.Inbox.Raise("acme", "mention-"+subject, inbox.Message{Kind: inbox.KindMention, Subject: "hi", To: subject}, now); err != nil {
				t.Fatal(err)
			}
		}
		sent, err := p.DeliverEmailNotifications(t.Context())
		if err != nil || sent != people {
			t.Fatalf("one pass sent %d, %v; want all %d", sent, err, people)
		}
		if len(relay.to) != people || len(relay.ids) != people {
			t.Fatalf("mailboxes %d, message ids %d; want %d each", len(relay.to), len(relay.ids), people)
		}
		for to, n := range relay.to {
			if n != 1 {
				t.Fatalf("%s was sent %d emails", to, n)
			}
		}
		if relay.most < 2 || relay.most > 6 {
			t.Fatalf("sent %d at once at most; want between 2 and the 6 workers", relay.most)
		}
		now = now.Add(emailEvery)
		if sent, err := p.DeliverEmailNotifications(t.Context()); err != nil || sent != 0 {
			t.Fatalf("a second pass sent %d, %v", sent, err)
		}
		// One new message: its person is woken by the inbox's notice.
		m, _, err := p.Inbox.Raise("acme", "mention-again", inbox.Message{Kind: inbox.KindMention, Subject: "again", To: "p-7"}, now)
		if err != nil {
			t.Fatal(err)
		}
		waitWake(t, p, m.ID)
		now = now.Add(emailEvery)
		before := st.reads.Load()
		sent, err = p.DeliverEmailNotifications(t.Context())
		reads := st.reads.Load() - before
		if err != nil || sent != 1 || relay.to["p-7@example.test"] != 2 {
			t.Fatalf("after one message the pass sent %d, %v, p-7 has %d", sent, err, relay.to["p-7@example.test"])
		}
		t.Logf("the pass after one message read %d statements", reads)
		if reads > 400 {
			t.Fatalf("the pass after one message read %d statements; want the due people's, not all %d people's", reads, people)
		}
		// A message to nobody in particular in p-9's private session wakes
		// the people in that session, not everyone mapped.
		th, err := p.Threads.Create("acme", threads.Thread{ID: "s_00000000000000000000000000000009", Channel: "general", Title: "Private", CreatedBy: "p-9", Visibility: threads.Private}, now)
		if err != nil {
			t.Fatal(err)
		}
		private, _, err := p.Inbox.Raise("acme", "private", inbox.Message{Kind: inbox.KindMention, Subject: "private", Source: inbox.Source{Thread: th.ID}}, now)
		if err != nil {
			t.Fatal(err)
		}
		waitWake(t, p, private.ID)
		now = now.Add(emailEvery)
		if sent, err := p.DeliverEmailNotifications(t.Context()); err != nil || sent != 1 || relay.to["p-9@example.test"] != 2 {
			t.Fatalf("after a private message the pass sent %d, %v, p-9 has %d", sent, err, relay.to["p-9@example.test"])
		}
		if p.emailAllPending["acme"] || !p.emailAllAt["acme"].IsZero() {
			t.Fatal("a private session's message checked everyone")
		}
		due, err := p.EmailNotifications.Due("acme", now.Add(time.Hour))
		if err != nil || len(due) != 0 {
			t.Fatalf("still due with everything sent: %v %v", due, err)
		}
	})
}
