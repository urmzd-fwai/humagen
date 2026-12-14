package alerts

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/urmzd/humagen/pkg/state"
)

// The open session alerts whose message a person's notification poll may
// have to raise again are filed by whom they are for, so the poll reads a
// person's own, not every alert of the workspace:
//
//	to/<recipient>/<n>   an open session alert without a projection, under each recipient
//
// A recipient is an entry of the alert's Who (its Notify when Who is
// empty): a subject or "role:<name>", hashed, since a subject may hold a
// "/". An alert for nobody in particular is for everyone who may read
// alerts, and is filed under "*". An alert is filed in the write that
// raises it or gives it a session, refiled in the write that changes whom
// it is for, and taken off in the write that resolves it.
//
// Alerts a release before this kept are filed the first time any process
// opens the engine, and convertedRecipients, in the tenant "", marks that
// they were.
const (
	recipientsPrefix    = "to/"
	recipientAll        = "*"
	convertedRecipients = "converted:recipients"
)

func recipientPrefix(who string) string { return recipientsPrefix + hash(who) + "/" }
func recipientKey(who, id string) string {
	return recipientPrefix(who) + state.Seq(alertNumber(id))
}

// recipients is whom an alert is filed for: none unless it is an open
// session alert that no inbox message projects.
func recipients(a *storedAlert) []string {
	if a == nil || a.Session == "" || a.Projection != "" || !a.Open() {
		return nil
	}
	who := a.Who
	if len(who) == 0 {
		who = a.Notify
	}
	if len(who) == 0 {
		return []string{recipientAll}
	}
	out := make([]string, 0, len(who))
	for _, w := range who {
		if !slices.Contains(out, w) {
			out = append(out, w)
		}
	}
	return out
}

// refile writes in b what moves an alert from where it was filed before a
// change to where it is filed after it. A nil before is an alert raised in
// b, and a nil after one dropped in it.
func refile(b *state.Batch[stored], tenant string, before, after *storedAlert) {
	was, now := recipients(before), recipients(after)
	for _, who := range was {
		if !slices.Contains(now, who) {
			b.Delete(tenant, recipientKey(who, before.ID))
		}
	}
	for _, who := range now {
		if !slices.Contains(was, who) {
			b.Put(tenant, recipientKey(who, after.ID), stored{For: after.ID})
		}
	}
}

// SessionAlertsFor returns the open session alerts without a projection
// filed for a person: for their subject, for one of their roles, or for
// everyone, newest first. Whether they may see each is the caller's to
// decide. It reads one list for each of those and the alerts in one more
// statement, however many alerts the workspace holds.
func (e *Engine) SessionAlertsFor(tenant, subject string, roles []string) ([]Alert, error) {
	who := []string{}
	if subject != "" {
		who = append(who, subject)
	}
	for _, r := range roles {
		if r != "" && !slices.Contains(who, RolePrefix+r) {
			who = append(who, RolePrefix+r)
		}
	}
	who = append(who, recipientAll)
	keys := []string{}
	seen := map[string]bool{}
	for _, w := range who {
		items, _, err := e.kept.List(tenant, state.Query{Prefix: recipientPrefix(w), Desc: true, Limit: maxAlerts})
		if err != nil {
			return nil, fmt.Errorf("alerts: read: %w", err)
		}
		for _, it := range items {
			key := alertPrefix + it.Key[strings.LastIndexByte(it.Key, '/')+1:]
			if !seen[key] {
				seen[key] = true
				keys = append(keys, key)
			}
		}
	}
	items, err := e.kept.LookupMany(tenant, keys)
	if err != nil {
		return nil, fmt.Errorf("alerts: read: %w", err)
	}
	out := make([]Alert, 0, len(items))
	for _, it := range items {
		if len(recipients(it.Value.Alert)) > 0 {
			out = append(out, it.Value.Alert.alert())
		}
	}
	slices.SortFunc(out, func(a, b Alert) int { return int(alertNumber(b.ID) - alertNumber(a.ID)) })
	return out, nil
}

// AlertsByID returns, by id, those of a tenant's alerts that exist, in one
// statement for every state.MaxList ids.
func (e *Engine) AlertsByID(tenant string, ids []string) (map[string]Alert, error) {
	keys := make([]string, 0, len(ids))
	for _, id := range ids {
		if alertNumber(id) > 0 {
			keys = append(keys, alertKey(id))
		}
	}
	items, err := e.kept.LookupMany(tenant, keys)
	if err != nil {
		return nil, fmt.Errorf("alerts: read: %w", err)
	}
	out := make(map[string]Alert, len(items))
	for _, it := range items {
		if a := it.Value.Alert; a != nil && slices.Contains(ids, a.ID) {
			out[a.ID] = a.alert()
		}
	}
	return out, nil
}

// Projected returns, by event key, the alert ProjectSession recorded for
// each key that has one, in one statement for every state.MaxList keys. The
// alert is the one it raised; its Projection names the message it projects.
func (e *Engine) Projected(tenant string, keys []string) (map[string]string, error) {
	records := make([]string, 0, len(keys))
	byRecord := make(map[string]string, len(keys))
	for _, key := range keys {
		if key == "" {
			continue
		}
		r := sessionEventKey(key)
		records = append(records, r)
		byRecord[r] = key
	}
	items, err := e.kept.LookupMany(tenant, records)
	if err != nil {
		return nil, fmt.Errorf("alerts: read: %w", err)
	}
	out := make(map[string]string, len(items))
	for _, it := range items {
		if len(it.Value.Completion) > 0 {
			out[byRecord[it.Key]] = it.Value.Completion[0].ID
		}
	}
	return out, nil
}

func sessionEventKey(key string) string { return "session-event/" + hash(key) }

// updateAlert changes one alert by compare and set and refiles it in the
// same write. fn changes the alert it is given, or returns
// state.ErrUnchanged to leave it.
func (e *Engine) updateAlert(tenant, id string, fn func(a *storedAlert) error) (Alert, error) {
	var out Alert
	err := state.Retry(func() error {
		cur, err := e.kept.Lookup(tenant, alertKey(id))
		if errors.Is(err, state.ErrNotFound) || err == nil && (cur.Value.Alert == nil || cur.Value.Alert.ID != id) {
			return fmt.Errorf("%w: alert %q", ErrNotFound, id)
		}
		if err != nil {
			return err
		}
		before := *cur.Value.Alert
		a := before
		if err := fn(&a); err != nil {
			if errors.Is(err, state.ErrUnchanged) {
				out = before.alert()
				return nil
			}
			return err
		}
		next := cur.Value
		next.Alert = &a
		b := e.kept.Batch()
		b.PutAt(tenant, alertKey(id), next, cur.Version)
		refile(b, tenant, &before, &a)
		if err := b.Commit(); err != nil {
			return err
		}
		out = a.alert()
		return nil
	})
	return out, wrap(err)
}

// convertRecipients files every open session alert a release before this
// kept, unconditionally: filing one twice writes the same record.
func (e *Engine) convertRecipients() error {
	if _, err := e.kept.Lookup("", convertedRecipients); err == nil {
		return nil
	} else if !errors.Is(err, state.ErrNotFound) {
		return err
	}
	type filed struct {
		tenant string
		a      storedAlert
	}
	var open []filed
	err := e.kept.Load(func(tenant, key string, r stored) error {
		if tenant != "" && strings.HasPrefix(key, alertPrefix) && len(recipients(r.Alert)) > 0 {
			open = append(open, filed{tenant, *r.Alert})
		}
		return nil
	})
	if err != nil {
		return err
	}
	for chunk := range slices.Chunk(open, 100) {
		b := e.kept.Batch()
		for _, f := range chunk {
			refile(b, f.tenant, nil, &f.a)
		}
		if err := b.Commit(); err != nil {
			return err
		}
	}
	b := e.kept.Batch()
	b.Create("", convertedRecipients, stored{Next: 1})
	if err := b.Commit(); err != nil && !errors.Is(err, state.ErrConflict) {
		return err
	}
	return nil
}
