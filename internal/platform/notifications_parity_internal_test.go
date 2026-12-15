package platform

// The notification poll reads a poll's threads, runs and messages in
// batches. readAMessageNotificationsFor is the poll as it was before that
// change, frozen here, so a test can run both over one inbox and hold the
// new one to every answer the old one gave.

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/urmzd/humagen/pkg/alerts"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/inbox"
	"github.com/urmzd/humagen/pkg/notifications"
	"github.com/urmzd/humagen/pkg/prefs"
	"github.com/urmzd/humagen/pkg/projects"
	"github.com/urmzd/humagen/pkg/state"
	"github.com/urmzd/humagen/pkg/state/statetest"
	"github.com/urmzd/humagen/pkg/threads"
)

// readAMessageNotificationsFor is notificationsFor before its reads were
// batched: a fresh Seer for every check and a GetAs for every message its
// pages did not hold. Do not change it; it is what the poll is held to.
func (p *Platform) readAMessageNotificationsFor(who auth.Principal, deliveries *notifications.Store) ([]Notification, error) {
	if who.Kind != auth.User || who.Subject == "" {
		return nil, ErrForbidden
	}
	tree := p.Projects.Tree(who.Tenant)
	reader := p.inboxReader(tree, who)
	now := p.now()
	attention, err := p.sessionAlertDeliveries(who, now)
	if err != nil {
		return nil, err
	}
	cut := now.Add(-p.inboxRetention(who.Tenant))
	cache := map[string]inbox.Message{}
	lookup := func(id string) (notifications.Candidate, bool) {
		m, ok := cache[id]
		if !ok {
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
		kind, visible := p.notificationPolicy(who, m, now, attention)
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
	cursor, err := deliveries.Cursor(who.Tenant, who.Subject)
	if err != nil {
		return nil, err
	}
	nextCursor := cursor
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
		query := p.inboxQuery(tree, who, inbox.Query{Limit: 100, Before: before})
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
			place := p.CurrentPlace(who.Tenant, Place{Project: m.Source.Project, Thread: m.Source.Thread})
			if m.Source.Run != "" && attention[id].Session == "" {
				if run, err := p.Runs.Get(who.Tenant, m.Source.Run); err == nil {
					place = p.RunPlace(who.Tenant, run)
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

// sessionAlertDeliveries is how the poll read session alerts before it read
// them with its pages: every alert of the workspace, and a ByKey for each
// session alert. Do not change it; it is what the poll is held to.
func (p *Platform) sessionAlertDeliveries(who auth.Principal, at time.Time) (map[string]alerts.Alert, error) {
	all, err := p.Alerts.Alerts(who.Tenant)
	if err != nil {
		return nil, err
	}
	out := map[string]alerts.Alert{}
	seer := p.Seer(who)
	for _, a := range all {
		if a.Session == "" {
			continue
		}
		stored := a
		a = a.View(at)
		if a.Projection != "" {
			out[a.Projection] = stored
			continue
		}
		m, ok := p.Inbox.ByKey(who.Tenant, alertKey(a.ID))
		if !ok && a.State == alerts.OpenState && who.Can(auth.AlertsRead) && sessionAlertFor(a, who) && seer.Alert(a) {
			if err := p.inboxAlertCompletion(who.Tenant, a); err != nil {
				return nil, err
			}
			m, ok = p.Inbox.ByKey(who.Tenant, alertKey(a.ID))
		}
		if ok {
			out[m.ID] = stored
		}
	}
	return out, nil
}

// notificationPolicy is the poll's policy before it read session alerts
// with its pages: an alert read again for each message. Do not change it.
func (p *Platform) notificationPolicy(who auth.Principal, m inbox.Message, at time.Time, attention map[string]alerts.Alert) (string, bool) {
	seer := p.Seer(who)
	a, canonical := attention[m.ID]
	if !canonical && m.Source.Alert != "" {
		var err error
		a, err = p.Alerts.Alert(who.Tenant, m.Source.Alert)
		canonical = err == nil && a.Session != ""
	}
	if canonical {
		current, err := p.Alerts.Alert(who.Tenant, a.ID)
		if err != nil {
			return "", false
		}
		a = current.View(at)
		return string(a.Priority), a.State == alerts.OpenState && who.Can(auth.AlertsRead) && sessionAlertFor(a, who) && seer.Alert(a)
	}
	return string(m.Kind), who.Can(reads(m.Kind)) && seer.Message(m) && m.Unread && !m.Hidden && m.State == inbox.Open
}

// notificationShape is a poll's answer without the random delivery ids.
func notificationShape(ns []Notification) []string {
	out := []string{}
	for _, n := range ns {
		items := []string{}
		for _, it := range n.Items {
			items = append(items, fmt.Sprintf("%s|%s|%s|%s|%s|%s", it.Inbox, it.Kind, it.Subject, it.Project, it.Thread, it.At.UTC().Format(time.RFC3339Nano)))
		}
		slices.Sort(items)
		out = append(out, fmt.Sprintf("%s@%s:%s", n.Mode, n.At.UTC().Format(time.RFC3339Nano), strings.Join(items, ",")))
	}
	slices.Sort(out)
	return out
}

// The batched poll answers what the poll that read a message at a time
// answered, at every step, over one inbox: what it shows, what it tracks and
// its cursor. The inbox holds what is visible, hidden, snoozed short and
// long, read, sent to another person, in a private thread without the
// reader, in a project they cannot see, past retention, and another
// tenant's messages under the same ids. Between polls a membership is
// revoked, a thread is made private, another is moved, a delivered message
// is hidden, and 600 newer messages push what was delivered off the poll's
// pages, so the next polls read it in a batch (GetManyAs).
func TestNotificationPollAnswersAsAPollThatReadAMessageAtATime(t *testing.T) {
	statetest.Each(t, func(t *testing.T, open func(*testing.T) state.Store) {
		st := open(t)
		now := time.Date(2026, 11, 7, 12, 0, 0, 0, time.UTC)
		p, err := New(Config{Workspace: t.TempDir(), Backends: Backends{State: st}, Now: func() time.Time { return now }})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = p.Close() })
		root := projects.Writer{By: "root", Govern: true}
		const acme = "acme"
		who := auth.Principal{Kind: auth.User, Tenant: acme, Subject: "ada", Roles: []auth.Role{auth.Operator}}
		other := auth.Principal{Kind: auth.User, Tenant: "other", Subject: "ada", Roles: []auth.Role{auth.Operator}}
		for _, in := range []ProjectInput{
			{Name: "Launch", Members: []projects.Entry{{Who: "ada", Role: projects.Viewer}, {Who: "bo", Role: projects.Owner}}},
			{Name: "Secret", Members: []projects.Entry{{Who: "ada", Role: projects.Viewer}, {Who: "bo", Role: projects.Owner}}},
			{Name: "Vault", Members: []projects.Entry{{Who: "bo", Role: projects.Owner}}},
		} {
			if _, err := p.CreateProject(t.Context(), acme, root, in); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := p.CreateProject(t.Context(), "other", root, ProjectInput{Name: "Launch", Members: []projects.Entry{{Who: "ada", Role: projects.Viewer}}}); err != nil {
			t.Fatal(err)
		}
		thread := func(id, project, by string, vis threads.Visibility, people ...string) threads.Thread {
			t.Helper()
			parts := []threads.Participant{}
			for _, n := range people {
				parts = append(parts, threads.Participant{Kind: threads.Person, Name: n})
			}
			th, err := p.Threads.Create(acme, threads.Thread{ID: id, Project: project, Channel: "general", CreatedBy: by, Visibility: vis, Participants: parts}, now)
			if err != nil {
				t.Fatal(err)
			}
			return th
		}
		shared := thread("th-000000000000aaa1", "Launch", "ada", threads.Shared, "ada")
		privBo := thread("th-000000000000aaa2", "Launch", "bo", threads.Private, "bo")
		later := thread("th-000000000000aaa3", "Launch", "bo", threads.Shared, "bo")
		moving := thread("th-000000000000aaa4", "Launch", "bo", threads.Private, "bo", "ada")
		for _, kind := range []string{"mention"} {
			pol := prefs.DefaultPersonal()
			pol.Notifications[kind] = prefs.Immediate
			if _, err := p.Prefs.SetPersonal(acme, "ada", pol); err != nil {
				t.Fatal(err)
			}
			if _, err := p.Prefs.SetPersonal("other", "ada", pol); err != nil {
				t.Fatal(err)
			}
		}
		ids := map[string]string{}
		raise := func(tenant, name string, m inbox.Message, at time.Time) string {
			t.Helper()
			if m.Kind == "" {
				m.Kind = inbox.KindMention
			}
			m.Subject = name
			got, _, err := p.Inbox.Raise(tenant, tenant+"-"+name, m, at)
			if err != nil {
				t.Fatal(err)
			}
			if tenant == acme {
				ids[name] = got.ID
			}
			return got.ID
		}
		// The other tenant first, so its ids are the ones acme uses too.
		for i := range 30 {
			raise("other", fmt.Sprintf("other-tenant-%d", i), inbox.Message{To: "ada", Source: inbox.Source{Project: "Launch"}}, now.Add(-time.Hour))
		}
		at := now.Add(-time.Minute)
		raise(acme, "visible", inbox.Message{To: "ada", Source: inbox.Source{Project: "Launch", Thread: shared.ID}}, at)
		raise(acme, "hidden", inbox.Message{To: "ada", Source: inbox.Source{Project: "Launch", Thread: shared.ID}}, at)
		raise(acme, "snooze-long", inbox.Message{To: "ada", Source: inbox.Source{Project: "Launch", Thread: shared.ID}}, at)
		raise(acme, "snooze-short", inbox.Message{To: "ada", Source: inbox.Source{Project: "Launch", Thread: shared.ID}}, at)
		raise(acme, "read", inbox.Message{To: "ada", Source: inbox.Source{Project: "Launch", Thread: shared.ID}}, at)
		raise(acme, "to-bo", inbox.Message{To: "bo", Source: inbox.Source{Project: "Launch", Thread: shared.ID}}, at)
		raise(acme, "private-not-mine", inbox.Message{To: "ada", Source: inbox.Source{Project: "Launch", Thread: privBo.ID}}, at)
		raise(acme, "vault", inbox.Message{To: "ada", Source: inbox.Source{Project: "Vault"}}, at)
		raise(acme, "revoked", inbox.Message{To: "ada", Source: inbox.Source{Project: "Secret"}}, at)
		raise(acme, "made-private", inbox.Message{To: "ada", Source: inbox.Source{Project: "Launch", Thread: later.ID}}, at)
		raise(acme, "moved", inbox.Message{To: "ada", Source: inbox.Source{Project: "Launch", Thread: moving.ID}}, at)
		raise(acme, "audience", inbox.Message{Audience: []string{inbox.ProjectAudience("Launch")}, Source: inbox.Source{Project: "Launch", Thread: shared.ID}}, at)
		raise(acme, "audience-secret", inbox.Message{Audience: []string{inbox.ProjectAudience("Secret")}, Source: inbox.Source{Project: "Secret"}}, at)
		raise(acme, "hide-after", inbox.Message{To: "ada", Source: inbox.Source{Project: "Launch", Thread: shared.ID}}, at)
		raise(acme, "too-old", inbox.Message{To: "ada", Source: inbox.Source{Project: "Launch", Thread: shared.ID}}, now.Add(-p.inboxRetention(acme)-24*time.Hour))
		if _, _, err := p.Inbox.Hide(acme, ids["hidden"], "ada", now); err != nil {
			t.Fatal(err)
		}
		if _, _, err := p.Inbox.Snooze(acme, ids["snooze-long"], "ada", now.Add(3*time.Hour), now); err != nil {
			t.Fatal(err)
		}
		if _, _, err := p.Inbox.Snooze(acme, ids["snooze-short"], "ada", now.Add(time.Minute), now); err != nil {
			t.Fatal(err)
		}
		if _, err := p.Inbox.Read(acme, ids["read"], "ada", true, now); err != nil {
			t.Fatal(err)
		}
		never := []string{"hidden", "read", "to-bo", "private-not-mine", "vault", "too-old", "other-tenant"}

		oldStore, err := notifications.Open(state.NewMemory())
		if err != nil {
			t.Fatal(err)
		}
		newStore, err := notifications.Open(state.NewMemory())
		if err != nil {
			t.Fatal(err)
		}
		poll := func(step string, wantIn, wantOut []string) {
			t.Helper()
			was, err := p.readAMessageNotificationsFor(who, oldStore)
			if err != nil {
				t.Fatalf("%s: old: %v", step, err)
			}
			got, err := p.notificationsFor(who, newStore)
			if err != nil {
				t.Fatalf("%s: new: %v", step, err)
			}
			if a, b := notificationShape(was), notificationShape(got); !reflect.DeepEqual(a, b) {
				t.Fatalf("%s: old and new differ\nold: %v\nnew: %v", step, a, b)
			}
			oc, ot, err1 := oldStore.Tracked(acme, "ada")
			nc, nt, err2 := newStore.Tracked(acme, "ada")
			if err1 != nil || err2 != nil || oc != nc || !slices.Equal(ot, nt) {
				t.Fatalf("%s: stores differ: old %q %v %v, new %q %v %v", step, oc, ot, err1, nc, nt, err2)
			}
			all := strings.Join(notificationShape(got), "\n")
			for _, name := range append(slices.Clone(never), wantOut...) {
				if strings.Contains(all, "|"+name) {
					t.Fatalf("%s: %q shown: %s", step, name, all)
				}
			}
			for _, name := range wantIn {
				if !strings.Contains(all, "|"+name+"|") {
					t.Fatalf("%s: %q not shown: %s", step, name, all)
				}
			}
			// The other tenant's poll never shows acme's messages.
			theirs, err := p.notificationsFor(other, newStore)
			if err != nil {
				t.Fatal(err)
			}
			for _, line := range notificationShape(theirs) {
				if !strings.Contains(line, "|other-tenant-") || strings.Contains(line, "|visible|") {
					t.Fatalf("%s: other tenant shown acme's: %s", step, line)
				}
			}
			t.Logf("%s: %d deliveries, %d tracked", step, len(got), len(nt))
		}
		poll("first", []string{"visible", "revoked", "made-private", "moved", "hide-after"}, []string{"snooze-long", "snooze-short"})

		// Newer read messages push everything delivered off the poll's pages,
		// so the next polls read the tracked ones with GetManyAs.
		for i := range 600 {
			id := raise(acme, fmt.Sprintf("filler-%d", i), inbox.Message{To: "ada", Source: inbox.Source{Project: "Launch", Thread: shared.ID}}, now)
			if _, err := p.Inbox.Read(acme, id, "ada", true, now); err != nil {
				t.Fatal(err)
			}
		}
		now = now.Add(2 * time.Minute)
		// Revoke Secret, make a thread private, move another away, hide one.
		cur, _ := p.Projects.Tree(acme).Get("Secret")
		if _, err := p.Projects.Update(acme, "Secret", cur.Version, root, now, func(pr *projects.Project) error {
			pr.Members = []projects.Entry{{Who: "bo", Role: projects.Owner}}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		th, _ := p.Threads.Get(acme, later.ID)
		if _, err := p.Threads.Update(acme, later.ID, th.Version, now, func(x *threads.Thread) error { x.Visibility = threads.Private; return nil }); err != nil {
			t.Fatal(err)
		}
		th, _ = p.Threads.Get(acme, moving.ID)
		if _, err := p.Threads.UpdateMoving(acme, moving.ID, th.Version, now, func(x *threads.Thread) error { x.Project = "Vault"; return nil }); err != nil {
			t.Fatal(err)
		}
		if _, _, err := p.Inbox.Hide(acme, ids["hide-after"], "ada", now); err != nil {
			t.Fatal(err)
		}
		poll("after revoke", []string{"visible"}, []string{"revoked", "made-private", "moved", "audience-secret", "hide-after", "snooze-long"})

		now = now.Add(4 * time.Hour)
		poll("snooze over", []string{"visible"}, []string{"revoked", "made-private", "moved", "audience-secret", "hide-after"})

		// GetManyAs over every acme id answers what GetAs does, with the
		// poll's snapshot placing messages.
		seer := p.Seer(who).Snapshot()
		reader := p.inboxReader(p.Projects.Tree(acme), who)
		reader.ProjectOf = seer.inboxProject
		all := []string{"m-0", "nope", ""}
		for i := 1; i <= 700; i++ {
			all = append(all, fmt.Sprintf("m-%d", i))
		}
		many, err := p.Inbox.GetManyAs(acme, all, reader, seer.readSources)
		if err != nil {
			t.Fatal(err)
		}
		fresh := p.inboxReader(p.Projects.Tree(acme), who)
		for _, id := range all {
			one, err := p.Inbox.GetAs(acme, id, fresh)
			m, ok := many[id]
			if (err == nil) != ok || ok && !reflect.DeepEqual(one, m) {
				t.Fatalf("%s: GetAs %v %v, GetManyAs %v %v", id, one.Subject, err, m.Subject, ok)
			}
		}
	})
}
