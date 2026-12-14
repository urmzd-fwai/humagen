package platform

import (
	"strings"
	"time"

	"github.com/urmzd/humagen/pkg/alerts"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/inbox"
)

// CreateSessionAlert records attention and its compatibility transport. The
// notification worker repairs an interrupted projection from the durable alert.
func (p *Platform) CreateSessionAlert(tenant string, a alerts.Alert) (alerts.Alert, error) {
	a, err := p.Alerts.CreateSession(tenant, a)
	if err != nil {
		return a, err
	}
	if p.onBusAt(tenant, EventAlertOpened, a.At) {
		return a, nil
	}
	return a, p.inboxAlertCompletion(tenant, a)
}

func sessionAlertFor(a alerts.Alert, who auth.Principal) bool {
	if len(a.Who) == 0 {
		return true
	}
	for _, target := range a.Who {
		if target == who.Subject {
			return true
		}
		for _, role := range who.Roles {
			if target == alerts.RolePrefix+string(role) {
				return true
			}
		}
	}
	return false
}

// attention is what one notification poll read of the session alerts its
// messages stand for, so each alert is read once for the poll, together
// with the others of a page, and never by reading every alert of the
// workspace.
type attention struct {
	// mapped is, by message, the session alert the message is the
	// transport of (raised under the alert's key) or the projection of
	// (ProjectSession recorded it for the message's key), as read. Its
	// time stamps the message's delivery.
	mapped map[string]alerts.Alert
	// byID is every alert read, by id.
	byID map[string]alerts.Alert
	// checked is every message whose alerts were read.
	checked map[string]bool
}

func newAttention() *attention {
	return &attention{mapped: map[string]alerts.Alert{}, byID: map[string]alerts.Alert{}, checked: map[string]bool{}}
}

// attend reads the session alerts of the messages not read before, all of
// them together: the records ProjectSession kept for their keys in one
// statement, and the alerts they name and their sources name in one more.
func (p *Platform) attend(tenant string, msgs []inbox.Message, att *attention) error {
	todo := make([]inbox.Message, 0, len(msgs))
	keys, ids := []string{}, []string{}
	for _, m := range msgs {
		if att.checked[m.ID] {
			continue
		}
		todo = append(todo, m)
		if m.Key != "" {
			keys = append(keys, m.Key)
		}
		if id, ok := strings.CutPrefix(m.Key, alertKey("")); ok && id != "" {
			ids = append(ids, id)
		}
		if m.Source.Alert != "" {
			ids = append(ids, m.Source.Alert)
		}
	}
	if len(todo) == 0 {
		return nil
	}
	projected, err := p.Alerts.Projected(tenant, keys)
	if err != nil {
		return err
	}
	for _, id := range projected {
		ids = append(ids, id)
	}
	found, err := p.Alerts.AlertsByID(tenant, ids)
	if err != nil {
		return err
	}
	for id, a := range found {
		att.byID[id] = a
	}
	for _, m := range todo {
		att.checked[m.ID] = true
		// The transport inboxAlertCompletion raised for a session alert.
		if id, ok := strings.CutPrefix(m.Key, alertKey("")); ok {
			if a, ok := found[id]; ok && a.Session != "" && a.Projection == "" {
				att.mapped[m.ID] = a
				continue
			}
		}
		if id, ok := projected[m.Key]; ok {
			if a, ok := found[id]; ok && a.Session != "" && a.Projection == m.ID {
				att.mapped[m.ID] = a
			}
		}
	}
	return nil
}

// repairSessionAlerts raises the transport of each of a person's open
// session alerts that has none, as an interrupted CreateSessionAlert left
// it. Only a visible recipient repairs one. It reads the person's own open
// session alerts (alerts.Engine.SessionAlertsFor) and their transports
// together, never every alert of the workspace; neither this read nor a
// transport's unread flag changes an alert's state.
func (p *Platform) repairSessionAlerts(seer *Seer, who auth.Principal, at time.Time) error {
	if !who.Can(auth.AlertsRead) {
		return nil
	}
	roles := make([]string, 0, len(who.Roles))
	for _, r := range who.Roles {
		roles = append(roles, string(r))
	}
	open, err := p.Alerts.SessionAlertsFor(who.Tenant, who.Subject, roles)
	if err != nil {
		return err
	}
	due, keys := []alerts.Alert{}, []string{}
	for _, a := range open {
		a = a.View(at)
		if a.State == alerts.OpenState && sessionAlertFor(a, who) {
			due, keys = append(due, a), append(keys, alertKey(a.ID))
		}
	}
	if len(due) == 0 {
		return nil
	}
	kept, err := p.Inbox.ByKeys(who.Tenant, keys)
	if err != nil {
		return err
	}
	for _, a := range due {
		if _, ok := kept[alertKey(a.ID)]; ok || !seer.Alert(a) {
			continue
		}
		if err := p.inboxAlertCompletion(who.Tenant, a); err != nil {
			return err
		}
	}
	return nil
}

// attentionPolicy rechecks canonical state and access immediately before
// dispatch, from the alerts the poll read (attend). Transport reads never
// resolve or suppress canonical attention. seer answers what the reader may
// read; a snapshot seer (Seer.Snapshot) reads each thread and run once for
// the poll.
func (p *Platform) attentionPolicy(seer *Seer, who auth.Principal, m inbox.Message, at time.Time, att *attention) (string, bool) {
	a, canonical := att.mapped[m.ID]
	if !canonical && m.Source.Alert != "" {
		a, canonical = att.byID[m.Source.Alert]
		canonical = canonical && a.Session != ""
	}
	if canonical {
		a = a.View(at)
		return string(a.Priority), a.State == alerts.OpenState && who.Can(auth.AlertsRead) && sessionAlertFor(a, who) && seer.Alert(a)
	}
	return string(m.Kind), who.Can(reads(m.Kind)) && seer.Message(m) && m.Unread && !m.Hidden && m.State == inbox.Open
}

// sessionRanks is how far the seer's reader's open alerts raise each session
// in a listing, by session: 3 for an urgent one, 2 for a normal one, 1 for a
// low one, and nothing for a session with none. Snoozed, resolved,
// inaccessible and another person's alerts never raise a row.
func (p *Platform) sessionRanks(seer *Seer) (map[string]int, error) {
	who := seer.who
	all, err := p.Alerts.Alerts(who.Tenant)
	if err != nil {
		return nil, err
	}
	ranks := map[string]int{}
	open := all[:0]
	var sessions, raised []string
	for _, a := range all {
		a = a.View(p.now())
		// An alert with no session raises no row, so nothing is asked of it.
		if a.Session == "" || a.State != alerts.OpenState || !who.Can(auth.AlertsRead) || !sessionAlertFor(a, who) {
			continue
		}
		open = append(open, a)
		sessions, raised = append(sessions, a.Session), append(raised, a.RunID)
	}
	seer.Read(sessions...)
	seer.ReadRuns(raised...)
	for _, a := range open {
		// What the alert's reader is granted by exception is its session's
		// row's to disclose.
		if !seer.deciding(a.Session, func() bool { return seer.Alert(a) }) {
			continue
		}
		rank := 1
		switch a.Priority {
		case alerts.Urgent:
			rank = 3
		case alerts.Normal:
			rank = 2
		}
		if rank > ranks[a.Session] {
			ranks[a.Session] = rank
		}
	}
	return ranks, nil
}
