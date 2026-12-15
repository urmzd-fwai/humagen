package alerts

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/urmzd/humagen/pkg/state"
	"github.com/urmzd/humagen/pkg/state/statetest"
)

// counted counts the statements a store is asked to run.
type counted struct {
	state.Store
	lists, lookups atomic.Int64
}

func (c *counted) Lookup(ctx context.Context, namespace, tenant, key string) (state.Record, error) {
	c.lookups.Add(1)
	return c.Store.Lookup(ctx, namespace, tenant, key)
}

func (c *counted) LookupMany(ctx context.Context, namespace, tenant string, keys []string) ([]state.Record, error) {
	c.lookups.Add(1)
	return state.LookupMany(ctx, c.Store, namespace, tenant, keys)
}

func (c *counted) List(ctx context.Context, namespace, tenant string, q state.Query) ([]state.Record, string, error) {
	c.lists.Add(1)
	return c.Store.List(ctx, namespace, tenant, q)
}

func ids(as []Alert) []string {
	out := []string{}
	for _, a := range as {
		out = append(out, a.ID+":"+a.Title)
	}
	return out
}

// A person's open session alerts are read by whom they are for: their own,
// their roles' and everyone's, newest first, never another person's, nor a
// resolved one, nor one an inbox message projects, nor one with no session.
// Restating whom an alert is for, giving it a session, snoozing, resolving
// and reopening it each refile it in their own write.
func TestSessionAlertsForReadsAPersonsOwn(t *testing.T) {
	statetest.Each(t, func(t *testing.T, open func(*testing.T) state.Store) {
		e, err := Open(open(t))
		if err != nil {
			t.Fatal(err)
		}
		at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
		create := func(title string, a Alert) Alert {
			t.Helper()
			a.Title, a.Priority, a.At = title, Normal, at
			if a.Session == "" {
				a.Session = "s-" + title
			}
			out, err := e.CreateSession("acme", a)
			if err != nil {
				t.Fatal(err)
			}
			return out
		}
		create("ada", Alert{Who: []string{"ada"}})
		create("bo", Alert{Who: []string{"bo"}})
		create("admins", Alert{Who: []string{"role:admin"}})
		create("everyone", Alert{})
		resolved := create("resolved", Alert{Who: []string{"ada"}})
		snoozed := create("snoozed", Alert{Who: []string{"ada", "role:admin"}})
		moved := create("moved", Alert{Who: []string{"bo"}})
		if _, err := e.Ack("acme", resolved.ID, "ada", at); err != nil {
			t.Fatal(err)
		}
		if _, err := e.ChangeState("acme", snoozed.ID, "ada", Snoozed, at.Add(time.Hour), at); err != nil {
			t.Fatal(err)
		}
		if _, err := e.Restate("acme", moved.ID, "moved", "", []string{"ada"}); err != nil {
			t.Fatal(err)
		}
		if _, err := e.ProjectSession("acme", "question:r-1:q", Alert{Projection: "m-9", Session: "s-q", Title: "projected", Who: []string{"ada"}, At: at}); err != nil {
			t.Fatal(err)
		}
		rule, _, err := e.Raise("acme", "limit", Alert{Title: "rule", Severity: Warning, At: at, Notify: []string{"ada"}})
		if err != nil {
			t.Fatal(err)
		}
		got, err := e.SessionAlertsFor("acme", "ada", []string{"admin"})
		if err != nil {
			t.Fatal(err)
		}
		want := []string{moved.ID + ":moved", snoozed.ID + ":snoozed", "al-4:everyone", "al-3:admins", "al-1:ada"}
		if !slices.Equal(ids(got), want) {
			t.Fatalf("ada's alerts %v, want %v", ids(got), want)
		}
		// A rule alert is filed once it has a session.
		if _, err := e.AttachSession("acme", rule.ID, "s-rule", "retry"); err != nil {
			t.Fatal(err)
		}
		got, _ = e.SessionAlertsFor("acme", "ada", nil)
		if !slices.Contains(ids(got), rule.ID+":rule") || slices.Contains(ids(got), "al-3:admins") {
			t.Fatalf("ada without roles %v", ids(got))
		}
		bo, _ := e.SessionAlertsFor("acme", "bo", nil)
		if want := []string{"al-4:everyone", "al-2:bo"}; !slices.Equal(ids(bo), want) {
			t.Fatalf("bo's alerts %v, want %v", ids(bo), want)
		}
		// Resolving takes it off, and reopening files it again.
		if _, err := e.ChangeState("acme", snoozed.ID, "ada", Resolved, time.Time{}, at); err != nil {
			t.Fatal(err)
		}
		got, _ = e.SessionAlertsFor("acme", "ada", nil)
		if slices.Contains(ids(got), snoozed.ID+":snoozed") {
			t.Fatalf("a resolved alert is still filed: %v", ids(got))
		}
		if _, err := e.ChangeState("acme", resolved.ID, "ada", OpenState, time.Time{}, at); err != nil {
			t.Fatal(err)
		}
		got, _ = e.SessionAlertsFor("acme", "ada", nil)
		if !slices.Contains(ids(got), resolved.ID+":resolved") {
			t.Fatalf("a reopened alert is not filed: %v", ids(got))
		}
	})
}

// A person's read costs a few statements whether the workspace holds 20
// people's alerts or 400 people's.
func TestSessionAlertsForReadsAFewStatementsAsPeopleGrow(t *testing.T) {
	statetest.Each(t, func(t *testing.T, open func(*testing.T) state.Store) {
		reads := map[int]int64{}
		for _, people := range []int{20, 400} {
			c := &counted{Store: open(t)}
			e, err := Open(c)
			if err != nil {
				t.Fatal(err)
			}
			at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
			for i := range min(people*2, MaxAlerts-10) {
				if _, err := e.CreateSession("acme", Alert{Session: "s", Title: fmt.Sprint(i), Priority: Normal, At: at, Who: []string{fmt.Sprintf("p-%d", i%people)}}); err != nil {
					t.Fatal(err)
				}
			}
			before := c.lists.Load() + c.lookups.Load()
			got, err := e.SessionAlertsFor("acme", "p-3", []string{"admin"})
			if err != nil || len(got) != 2 {
				t.Fatalf("p-3's alerts %v, %v", ids(got), err)
			}
			reads[people] = c.lists.Load() + c.lookups.Load() - before
		}
		if reads[400] > reads[20] || reads[400] > 4 {
			t.Fatalf("statements among 20 people %d, among 400 %d; want a few, no more among 400", reads[20], reads[400])
		}
	})
}

// Open session alerts kept before recipients are filed the first time a
// process opens the engine; resolved and projected ones are not.
func TestOpenFilesAlertsKeptBeforeRecipients(t *testing.T) {
	statetest.Each(t, func(t *testing.T, open func(*testing.T) state.Store) {
		st := open(t)
		e, err := Open(st)
		if err != nil {
			t.Fatal(err)
		}
		at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
		a, _ := e.CreateSession("acme", Alert{Session: "s", Title: "kept", Priority: Normal, At: at, Who: []string{"ada"}})
		r, _ := e.CreateSession("acme", Alert{Session: "s", Title: "done", Priority: Normal, At: at, Who: []string{"ada"}})
		if _, err := e.Ack("acme", r.ID, "ada", at); err != nil {
			t.Fatal(err)
		}
		// What a release before recipients left: no recipient records and
		// no mark.
		ctx := context.Background()
		recs, err := st.Load(ctx, namespace)
		if err != nil {
			t.Fatal(err)
		}
		ops := []state.Op{}
		for _, rec := range recs {
			if strings.HasPrefix(rec.Key, recipientsPrefix) || rec.Key == convertedRecipients {
				ops = append(ops, state.Delete(rec.Tenant, rec.Key))
			}
		}
		if len(ops) < 2 {
			t.Fatalf("expected recipient records and the mark, found %d", len(ops))
		}
		if err := st.Write(ctx, namespace, ops...); err != nil {
			t.Fatal(err)
		}
		if got, _ := e.SessionAlertsFor("acme", "ada", nil); len(got) != 0 {
			t.Fatalf("records remain: %v", ids(got))
		}
		again, err := Open(st)
		if err != nil {
			t.Fatal(err)
		}
		got, err := again.SessionAlertsFor("acme", "ada", nil)
		if err != nil || !slices.Equal(ids(got), []string{a.ID + ":kept"}) {
			t.Fatalf("after Open: %v, %v", ids(got), err)
		}
		mark, err := st.Lookup(ctx, namespace, "", convertedRecipients)
		if err != nil {
			t.Fatal(err)
		}
		var s stored
		if json.Unmarshal(mark.Value, &s) != nil {
			t.Fatal("the mark does not read")
		}
	})
}

func TestSessionAlertsAcrossStoragePages(t *testing.T) {
	const count = state.MaxList + 1
	e, err := Open(nil, WithLimit(func(string) int { return count }))
	if err != nil {
		t.Fatal(err)
	}
	for i := range count {
		_, err := e.CreateSession("acme", Alert{Title: fmt.Sprint(i), Session: fmt.Sprintf("s-%d", i), Who: []string{"ada"}, Priority: Normal, At: time.Unix(int64(i+1), 0)})
		if err != nil {
			t.Fatal(err)
		}
	}
	got, err := e.SessionAlertsFor("acme", "ada", nil)
	if err != nil || len(got) != count || got[count-1].Title != "0" {
		t.Fatalf("got %d alerts, want %d, error %v", len(got), count, err)
	}
}
