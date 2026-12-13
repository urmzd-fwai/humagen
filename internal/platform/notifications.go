package platform

import (
	"time"

	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/inbox"
	"github.com/urmzd/humagen/pkg/notifications"
	"github.com/urmzd/humagen/pkg/prefs"
)

type NotificationItem struct {
	Inbox   string     `json:"inbox"`
	Kind    inbox.Kind `json:"kind"`
	Subject string     `json:"subject"`
	Project string     `json:"project,omitempty"`
	Thread  string     `json:"thread,omitempty"`
	At      time.Time  `json:"at"`
}
type Notification struct {
	ID    string             `json:"id"`
	Mode  prefs.Delivery     `json:"mode"`
	At    time.Time          `json:"at"`
	Items []NotificationItem `json:"items"`
}

// NativeNotifications is the authenticated native-console delivery worker.
// Each poll discovers a bounded inbox page and reconciles pending delivery with
// the current identity. It is safe after restart because only opaque references
// and durable delivery IDs are retained. It changes no authoritative inbox row.
func (p *Platform) NativeNotifications(who auth.Principal) ([]Notification, error) {
	return p.notificationsFor(who, p.Notifications)
}

func (p *Platform) notificationsFor(who auth.Principal, deliveries *notifications.Store) ([]Notification, error) {
	if who.Kind != auth.User || who.Subject == "" {
		return nil, ErrForbidden
	}
	tree := p.Projects.Tree(who.Tenant)
	// One snapshot answers every access question of this poll: the inbox
	// reads tell it the threads and runs of what they read before it is
	// asked (inbox.Query.About), so it reads each of them once, together, in
	// place of several reads a message each time a message is checked.
	// It holds for the whole poll (about 90 ms), the trade InboxPage makes.
	seer := p.Seer(who).Snapshot()
	reader := p.inboxReader(tree, who)
	// The reader places a message by the snapshot, as the poll's pages do
	// (inboxQueryWith).
	reader.ProjectOf = seer.inboxProject
	now := p.now()
	attention, err := p.sessionAlertDeliveries(who, now)
	if err != nil {
		return nil, err
	}
	cut := now.Add(-p.inboxRetention(who.Tenant))
	cache := map[string]inbox.Message{}
	// absent holds the messages a batched read found do not exist for the
	// reader, as GetAs would not find them.
	absent := map[string]bool{}
	lookup := func(id string) (notifications.Candidate, bool) {
		m, ok := cache[id]
		if !ok {
			if absent[id] {
				return notifications.Candidate{}, false
			}
			var err error
			m, err = p.Inbox.GetAs(who.Tenant, id, reader)
			if err != nil {
				return notifications.Candidate{}, false
			}
			cache[id] = m
		}
		if m.State == inbox.Snoozed && !now.Before(m.SnoozedUntil) {
			m.State, m.Hidden = inbox.Open, false
			cache[id] = m
		}
		kind, visible := p.notificationPolicyWith(seer, who, m, now, attention)
		if !visible {
			return notifications.Candidate{}, false
		}
		stamp := m.UpdatedAt
		if stamp.IsZero() {
			stamp = m.At
		}
		if a, canonical := attention[id]; canonical {
			stamp = a.At
			if !now.Before(a.SnoozedUntil) && a.SnoozedUntil.After(stamp) {
				stamp = a.SnoozedUntil
			}
		}
		if stamp.Before(cut) {
			return notifications.Candidate{}, false
		}
		return notifications.Candidate{Message: id, Kind: kind, Stamp: stamp}, true
	}
	candidates := []notifications.Candidate{}
	seen := map[string]bool{}
	cursor, tracked, err := deliveries.Tracked(who.Tenant, who.Subject)
	if err != nil {
		return nil, err
	}
	nextCursor := cursor
	// The newest page is checked every poll. Four backfill pages advance a
	// durable cursor, so a busy inbox cannot permanently starve older updates.
	before := ""
	for page := 0; page < 5; page++ {
		if page == 1 {
			if cursor == "" {
				before = nextCursor
			} else {
				before = cursor
			}
		}
		if page > 0 && before == "" {
			break
		}
		query := p.inboxQueryWith(seer, tree, who, inbox.Query{Limit: 100, Before: before})
		rows, next, err := p.Inbox.Page(who.Tenant, query)
		if err != nil {
			return nil, err
		}
		for _, m := range rows {
			cache[m.ID] = m
			if seen[m.ID] {
				continue
			}
			seen[m.ID] = true
			if candidate, visible := lookup(m.ID); visible {
				candidates = append(candidates, candidate)
			}
		}
		nextCursor = next
		before = next
		if next == "" {
			break
		}
	}
	// Reconcile checks again every message it tracks for the reader. Those
	// the pages did not hold are read together here, and the threads and
	// runs they are about with them, in place of a read a message from
	// lookup. A read that fails holds nothing, and lookup then reads each as
	// it is asked, as before.
	var missing []string
	for _, id := range tracked {
		if _, held := cache[id]; !held {
			missing = append(missing, id)
		}
	}
	if len(missing) > 0 {
		if found, err := p.Inbox.GetManyAs(who.Tenant, missing, reader, seer.readSources); err == nil {
			for _, id := range missing {
				if m, ok := found[id]; ok {
					cache[id] = m
				} else {
					absent[id] = true
				}
			}
		}
	}
	own, err := p.Prefs.Get(who.Tenant, who.Subject)
	if err != nil {
		return nil, err
	}
	delivered, err := deliveries.Reconcile(who.Tenant, who.Subject, nextCursor, candidates, own.Personal, now, cut, lookup)
	if err != nil {
		return nil, err
	}
	out := []Notification{}
	for _, delivery := range delivered {
		n := Notification{ID: delivery.ID, Mode: delivery.Mode, At: delivery.At, Items: []NotificationItem{}}
		for _, id := range delivery.Messages {
			if _, visible := lookup(id); !visible {
				continue
			}
			m := cache[id]
			// CurrentPlace and RunPlace, from the poll's snapshot.
			place := seer.current(Place{Project: m.Source.Project, Thread: m.Source.Thread})
			if m.Source.Run != "" && attention[id].Session == "" {
				if run, err := seer.run(m.Source.Run); err == nil {
					place = seer.current(placeOfRun(run))
				}
			}
			n.Items = append(n.Items, NotificationItem{Inbox: id, Kind: m.Kind, Subject: m.Subject, Project: place.Project, Thread: place.Thread, At: m.At})
		}
		if len(n.Items) > 0 {
			out = append(out, n)
		}
	}
	return out, nil
}
func (p *Platform) AcknowledgeNotification(who auth.Principal, id string) error {
	if who.Kind != auth.User || who.Subject == "" {
		return notifications.ErrNotFound
	}
	reader := p.inboxReader(p.Projects.Tree(who.Tenant), who)
	seer := p.Seer(who)
	return p.Notifications.Ack(who.Tenant, who.Subject, id, func(message string) bool {
		m, err := p.Inbox.GetAs(who.Tenant, message, reader)
		return err == nil && who.Can(reads(m.Kind)) && seer.Message(m)
	})
}
