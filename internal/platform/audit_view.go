package platform

import (
	"encoding/base64"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/urmzd/humagen/pkg/audit"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/callpolicy"
	"github.com/urmzd/humagen/pkg/projects"
	"github.com/urmzd/humagen/pkg/readaudit"
)

// AuditCursor is where a page of the audit ended: the time and ID of its
// last record. The audit is ordered newest first, then by ID from the
// highest, so the next page holds what sorts after both.
type AuditCursor struct {
	// WindowEnd pins the original default upper bound across requests.
	WindowEnd time.Time
	At        time.Time
	ID        string
}

// String is the cursor as a client passes it back: opaque, URL safe.
func (c AuditCursor) String() string {
	data := strconv.FormatInt(c.At.UnixNano(), 10) + ":" + c.ID
	if !c.WindowEnd.IsZero() {
		data = "v2:" + strconv.FormatInt(c.WindowEnd.UnixNano(), 10) + ":" + data
	}
	return base64.RawURLEncoding.EncodeToString([]byte(data))
}

// ParseAuditCursor reads a cursor String wrote. Anything else is
// audit.ErrInvalid.
func ParseAuditCursor(raw string) (AuditCursor, error) {
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil || len(raw) > 512 {
		return AuditCursor{}, audit.ErrInvalid
	}
	var end time.Time
	data := string(b)
	if rest, ok := strings.CutPrefix(data, "v2:"); ok {
		e, tail, found := strings.Cut(rest, ":")
		ns, err := strconv.ParseInt(e, 10, 64)
		if !found || err != nil {
			return AuditCursor{}, audit.ErrInvalid
		}
		end = time.Unix(0, ns).UTC()
		data = tail
	}
	at, id, found := strings.Cut(data, ":")
	n, err := strconv.ParseInt(at, 10, 64)
	if !found || err != nil || id == "" {
		return AuditCursor{}, audit.ErrInvalid
	}
	return AuditCursor{WindowEnd: end, At: time.Unix(0, n).UTC(), ID: id}, nil
}

// after reports whether a record at at with id sorts after the cursor: the
// page that follows it holds it. No cursor holds everything.
func (c *AuditCursor) after(at time.Time, id string) bool {
	return c == nil || at.Before(c.At) || at.Equal(c.At) && id < c.ID
}

// AuditRecords is the first page of AuditPage.
func (p *Platform) AuditRecords(who auth.Principal, q audit.Query) ([]audit.Record, error) {
	rows, _, err := p.AuditPage(who, q, nil)
	return rows, err
}

// AuditPage adapts retained legacy records without inventing missing rules
// or before values. Policy snapshots are explicitly snapshots, not full
// history. It returns the page of q.Limit records that follows before (the
// first page when before is nil), and the cursor of the page after it, or
// nil when no record follows. Each source is read for one record more than
// the page, so a page is followed by a cursor only when a record follows it.
// A source caps what it returns at audit.MaxRows, so a page of MaxRows may
// be followed by an empty one.
func (p *Platform) AuditPage(who auth.Principal, q audit.Query, before *AuditCursor) ([]audit.Record, *AuditCursor, error) {
	limit := min(max(q.Limit, 1), audit.MaxRows)
	if q.Limit == 0 {
		limit = 100
	}
	if before != nil {
		// A page after the cursor holds nothing newer than it. The window
		// ends just after it, so a record at the same instant with a lower
		// ID is still read.
		if end := before.At.Add(time.Nanosecond); end.Before(q.To) {
			q.To = end
		}
		if !q.From.Before(q.To) {
			return []audit.Record{}, nil, nil
		}
	}
	// ref is a legacy record's ID, which only a record at the cursor's
	// instant needs read before it is kept.
	follows := func(at time.Time, domain, event string) bool {
		if before == nil || !at.Equal(before.At) {
			return before.after(at, "")
		}
		id, err := p.AuditReferences.ID(who.Tenant, domain, event)
		return err == nil && before.after(at, id)
	}
	peek := limit + 1
	seer := p.Seer(who)
	visible := func(record audit.Record) bool {
		if !before.after(record.At, record.ID) {
			return false
		}
		if record.Resource == "source" || record.Resource == "source_connection" {
			if !seer.Knowledge() {
				return false
			}
			for _, snapshot := range []map[string]string{record.Before, record.After} {
				if project, recorded := snapshot["project"]; recorded && !seer.Project(project) {
					return false
				}
			}
			if _, err := p.Knowledge.Get(who.Tenant, record.Change.ID); err == nil && !p.SourceVisible(who, record.Change.ID) {
				return false
			}
		}
		if record.Resource == "client" && !who.Can(auth.ClientsRead) {
			return false
		}
		if record.Resource == "source_link_rule" {
			if !who.Can(auth.ClientsRead) || !seer.Knowledge() {
				return false
			}
			for _, snapshot := range []map[string]string{record.Before, record.After} {
				if source := snapshot["source"]; source != "" && !p.SourceVisible(who, source) {
					return false
				}
				if project := snapshot["project"]; project != "" && !seer.Project(project) {
					return false
				}
			}
		}
		if (record.Resource == "source" || record.Resource == "knowledge" || record.Resource == "document") && !seer.Knowledge() {
			return false
		}
		if record.Thread != "" && !who.Can(auth.RunsRead) {
			return false
		}
		if record.Agent != "" && !who.Can(auth.AgentsRead) {
			return false
		}
		if record.Subject != "" && record.Subject != who.Subject {
			return false
		}
		if record.Agent != "" && !seer.Agent(record.Agent) {
			return false
		}
		if record.Scope == "workspace" {
			return true
		}
		return seer.Place(Place{Project: record.Project, Thread: record.Thread})
	}
	stored := q
	stored.Limit = peek
	rows, err := p.Audit.List(who.Tenant, stored, visible)
	if err != nil {
		return nil, nil, err
	}
	// A source that returned its cap may hold more than it said.
	capped := len(rows) == audit.MaxRows
	cut := p.now().Add(-p.inboxRetention(who.Tenant))
	from := q.From
	if from.Before(cut) {
		from = cut
	}
	readEvent := func(r readaudit.Record) string {
		return fmt.Sprintf("%s:%s:%s:%d", r.Subject, r.Project, r.Thread, r.At.UnixNano())
	}
	reads, err := p.ReadAudit.ListVisible(who.Tenant, from, q.To, peek, func(r readaudit.Record) bool {
		return (q.Actor == "" || q.Actor == r.Subject) && (q.Resource == "" || q.Resource == "project") && seer.Place(Place{Project: r.Project, Thread: r.Thread}) && follows(r.At, "read", readEvent(r))
	})
	if err != nil {
		return nil, nil, err
	}
	capped = capped || len(reads) == audit.MaxRows
	for _, r := range reads {
		id, err := p.AuditReferences.ID(who.Tenant, "read", readEvent(r))
		if err != nil {
			return nil, nil, err
		}
		rows = append(rows, audit.Record{ID: id, Actor: r.Subject, At: r.At, FinishedAt: r.At, Outcome: audit.Succeeded, Change: audit.Change{Action: "project.break_glass_read", Resource: "project", ID: r.Project, Scope: "project", Project: r.Project, Thread: r.Thread, Route: r.Route, Rule: "projects:govern"}})
	}
	history, err := p.Projects.RecentHistory(who.Tenant)
	if err != nil {
		return nil, nil, err
	}
	for _, r := range history {
		if q.Actor != "" && r.By != q.Actor || q.Resource != "" && q.Resource != "project" || r.At.Before(from) || !r.At.Before(q.To) || !seer.Project(r.Project) {
			continue
		}
		id, err := p.AuditReferences.ID(who.Tenant, "project", strconv.FormatInt(r.Seq, 10))
		if err != nil {
			return nil, nil, err
		}
		if !before.after(r.At, id) {
			continue
		}
		was := projectAuditSnapshot(seer, r.Before)
		now := projectAuditSnapshot(seer, r.After)
		rows = append(rows, audit.Record{ID: id, Actor: r.By, At: r.At, FinishedAt: r.At, Outcome: audit.Succeeded, Change: audit.Change{Action: "project." + r.What, Resource: "project", ID: r.Project, Project: r.Project, Scope: "project", Before: was, After: now}})
	}
	snapshotEvent := func(pol callpolicy.Policy) string { return fmt.Sprintf("%s:%d", pol.Agent, pol.Version) }
	snapshots, err := p.CallPolicies.Snapshots(who.Tenant, from, q.To, peek, func(pol callpolicy.Policy) bool {
		return (q.Actor == "" || q.Actor == pol.UpdatedBy) && (q.Resource == "" || q.Resource == "call_policy") && seer.Agent(pol.Agent) && follows(pol.UpdatedAt, "call-policy", snapshotEvent(pol))
	})
	if err != nil {
		return nil, nil, err
	}
	capped = capped || len(snapshots) == audit.MaxRows
	for _, r := range snapshots {
		id, err := p.AuditReferences.ID(who.Tenant, "call-policy", snapshotEvent(r))
		if err != nil {
			return nil, nil, err
		}
		rows = append(rows, audit.Record{ID: id, Actor: r.UpdatedBy, At: r.UpdatedAt, FinishedAt: r.UpdatedAt, Outcome: audit.Succeeded, Change: audit.Change{Action: "call_policy.snapshot", Resource: "call_policy", ID: r.Agent, Scope: "agent", Agent: r.Agent, After: map[string]string{"version": strconv.Itoa(r.Version), "callers": string(r.Callers), "approval": string(r.Approval)}}})
	}
	rows = slices.DeleteFunc(rows, func(r audit.Record) bool {
		return q.Actor != "" && r.Actor != q.Actor || q.Resource != "" && r.Resource != q.Resource
	})
	slices.SortFunc(rows, func(a, b audit.Record) int {
		if n := b.At.Compare(a.At); n != 0 {
			return n
		}
		return -stringsCompare(a.ID, b.ID)
	})
	// A record follows the page when more were read than it holds, or when
	// a source stopped at its cap with the page exactly full.
	if more := len(rows) > limit || capped && len(rows) == limit; !more {
		return rows, nil, nil
	}
	rows = rows[:limit]
	last := rows[limit-1]
	return rows, &AuditCursor{At: last.At, ID: last.ID}, nil
}
func stringsCompare(a, b string) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}
func projectAuditSnapshot(seer *Seer, pr *projects.Project) map[string]string {
	if pr == nil {
		return nil
	}
	out := map[string]string{"name": pr.Name, "title": pr.Title, "version": strconv.Itoa(pr.Version)}
	if pr.Agents.Default != "" && seer.Agent(pr.Agents.Default) {
		out["default"] = pr.Agents.Default
	}
	safe, err := audit.RedactedSnapshot(out)
	if err != nil {
		return nil
	}
	return safe
}
