package platform_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/urmzd/humagen/internal/platform"
	"github.com/urmzd/humagen/pkg/audit"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/state"
	"github.com/urmzd/humagen/pkg/state/statetest"
)

// Pages of the audit follow each other: every record of the window is on
// exactly one page, newest first, including records at one instant that a
// page boundary falls between; the last page has no cursor.
func TestAuditPagesFollowEachOtherWithoutGapsOrRepeats(t *testing.T) {
	statetest.Each(t, func(t *testing.T, open func(*testing.T) state.Store) {
		p := startWith(t, platform.Config{Backends: platform.Backends{State: open(t)}})
		now := time.Now().UTC().Truncate(time.Second)
		// Seven records: three at one instant, so a page of two splits them.
		ats := []time.Duration{0, time.Minute, time.Minute, time.Minute, 2 * time.Minute, 3 * time.Minute, 4 * time.Minute}
		for i, ago := range ats {
			if err := p.Audit.Record(tenant, "admin", audit.Change{Action: "workspace.update", Resource: "workspace", ID: fmt.Sprintf("change-%d", i), Scope: "workspace"}, now.Add(-ago)); err != nil {
				t.Fatal(err)
			}
		}
		who := auth.Principal{Kind: auth.User, Tenant: tenant, Subject: "admin", Roles: []auth.Role{auth.Admin}}
		q := audit.Query{Resource: "workspace", From: now.Add(-time.Hour), To: now.Add(time.Hour), Limit: 2}
		whole, err := p.AuditRecords(who, audit.Query{Resource: q.Resource, From: q.From, To: q.To, Limit: 50})
		if err != nil || len(whole) != len(ats) {
			t.Fatal("whole window", len(whole), err)
		}
		var paged []audit.Record
		var before *platform.AuditCursor
		for range len(ats) {
			rows, next, err := p.AuditPage(who, q, before)
			if err != nil {
				t.Fatal(err)
			}
			paged = append(paged, rows...)
			if next == nil {
				break
			}
			// The cursor goes to a client and back.
			next.WindowEnd = q.To
			again, err := platform.ParseAuditCursor(next.String())
			if err != nil || !again.WindowEnd.Equal(q.To) || !again.At.Equal(next.At) || again.ID != next.ID {
				t.Fatalf("cursor %q read back as %+v: %v", next.String(), again, err)
			}
			before = &again
		}
		if len(paged) != len(whole) {
			t.Fatalf("pages held %d records, the window %d", len(paged), len(whole))
		}
		for i := range whole {
			if paged[i].ID != whole[i].ID {
				t.Fatalf("record %d: paged %s, whole %s", i, paged[i].ID, whole[i].ID)
			}
		}

		// A page that ends the window exactly says so: no cursor.
		rows, next, err := p.AuditPage(who, audit.Query{Resource: q.Resource, From: q.From, To: q.To, Limit: len(ats)}, nil)
		if err != nil || len(rows) != len(ats) || next != nil {
			t.Fatal("a full last page was given a cursor", len(rows), next, err)
		}
		// A cursor older than the window reads nothing.
		rows, next, err = p.AuditPage(who, q, &platform.AuditCursor{At: q.From.Add(-time.Minute), ID: "a_0"})
		if err != nil || len(rows) != 0 || next != nil {
			t.Fatal("a cursor before the window read", rows, next, err)
		}
	})
}

func TestAuditCursorRefusesWhatItDidNotWrite(t *testing.T) {
	for _, raw := range []string{"", "not base64!", "MTIz", "YWJjOmlk", "MTIzOg"} {
		if _, err := platform.ParseAuditCursor(raw); err == nil {
			t.Errorf("cursor %q accepted", raw)
		}
	}
}
