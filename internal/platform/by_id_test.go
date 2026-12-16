package platform_test

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/urmzd/humagen/internal/platform"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/call"
	"github.com/urmzd/humagen/pkg/projects"
	"github.com/urmzd/humagen/pkg/runs"
)

// byIDRun is the run a session's first message started.
func byIDRun(t *testing.T, v platform.SessionView) string {
	t.Helper()
	for _, m := range v.Messages {
		if m.Run != nil {
			return m.Run.ID
		}
	}
	t.Fatalf("session %s started no run", v.ID)
	return ""
}

// same reports whether two values marshal alike, which is what a reader is
// sent.
func same(t *testing.T, a, b any) bool {
	t.Helper()
	x, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	y, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	return string(x) == string(y)
}

// A console told that sessions changed reads those again by id. What it is
// sent is what its listing would show of them, row for row: only what the
// query keeps and the reader may read, in the order it asked, each once.
func TestARecordReadByIDIsTheRowItsListingShows(t *testing.T) {
	p := start(t, call.Limits{})
	field(t, p)
	ctx := t.Context()
	// Vault is an account, which only its members read.
	if _, err := p.CreateProject(ctx, tenant, projects.Writer{By: admin.Subject}, platform.ProjectInput{Name: "Vault", Kind: projects.Account}); err != nil {
		t.Fatal(err)
	}
	open, err := p.StartSession(ctx, admin, platform.SessionInput{Project: "Field", Agent: "lead", Text: "Plan the launch"})
	if err != nil {
		t.Fatal(err)
	}
	vault, err := p.StartSession(ctx, admin, platform.SessionInput{Project: "Vault", Agent: "lead", Text: "Plan the vault"})
	if err != nil {
		t.Fatal(err)
	}
	await(t, p, byIDRun(t, open), runs.Completed)
	await(t, p, byIDRun(t, vault), runs.Completed)
	child, err := p.StartSession(ctx, admin, platform.SessionInput{Parent: open.ID, Agent: "helper", Text: "Check one part"})
	if err != nil {
		t.Fatal(err)
	}
	await(t, p, byIDRun(t, child), runs.Completed)
	asked := []string{vault.ID, open.ID, child.ID, "s_missing", open.ID, ""}

	listed := func(who auth.Principal, q platform.SessionQuery) map[string]platform.SessionSummary {
		page, _, err := p.SessionsPage(ctx, who, q, 200, "")
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]platform.SessionSummary{}
		for _, row := range page {
			out[row.ID] = row
		}
		return out
	}
	for _, c := range []struct {
		name string
		who  auth.Principal
		q    platform.SessionQuery
		want []string
	}{
		{"every session the reader reads", admin, platform.SessionQuery{}, []string{vault.ID, open.ID, child.ID}},
		{"another administrator does not passively list private sessions", auth.Principal{Tenant: tenant, Subject: "other-admin", Kind: auth.User, Roles: []auth.Role{auth.Admin}}, platform.SessionQuery{Roots: true, Mine: true, IncludeShared: true}, nil},
		{"their own roots", admin, platform.SessionQuery{Roots: true, Mine: true}, []string{vault.ID, open.ID}},
		{"one project", admin, platform.SessionQuery{Project: "Vault"}, []string{vault.ID}},
		{"one status", admin, platform.SessionQuery{Roots: true, Status: "done"}, []string{vault.ID, open.ID}},
		{"one agent", admin, platform.SessionQuery{Agent: "helper"}, []string{child.ID}},
		{"a parent's children", admin, platform.SessionQuery{Parent: open.ID}, []string{child.ID}},
		{"none of them the reader's own", operator, platform.SessionQuery{Mine: true}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := p.SessionsByID(ctx, c.who, c.q, asked)
			if err != nil {
				t.Fatal(err)
			}
			ids := make([]string, len(got))
			for i, row := range got {
				ids[i] = row.ID
			}
			if !slices.Equal(ids, c.want) {
				t.Fatalf("read by id = %v, want %v", ids, c.want)
			}
			rows := listed(c.who, c.q)
			for _, row := range got {
				if !same(t, row, rows[row.ID]) {
					t.Fatalf("read by id %+v, listed %+v", row, rows[row.ID])
				}
			}
		})
	}

	// The vault is its members' alone: a reader outside it is not sent it,
	// whether as a session or as a conversation, and is sent the rest as
	// their own listing shows it.
	if got, err := p.SessionsByID(ctx, operator, platform.SessionQuery{}, asked); err != nil || slices.ContainsFunc(got, func(s platform.SessionSummary) bool { return s.ID == vault.ID }) {
		t.Fatalf("an outsider read the vault's session by id: %+v, %v", got, err)
	}
	threadRows := func(who auth.Principal) map[string]platform.ThreadSummary {
		page, _, err := p.ThreadPageAs(who, runs.ThreadQuery{Limit: runs.MaxThreadPage})
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]platform.ThreadSummary{}
		for _, row := range page {
			out[row.ID] = row
		}
		return out
	}
	for _, who := range []auth.Principal{admin, operator} {
		got, err := p.ThreadSummariesAs(who, asked)
		if err != nil {
			t.Fatal(err)
		}
		rows := threadRows(who)
		var want []string
		for _, id := range []string{vault.ID, open.ID, child.ID} {
			if _, ok := rows[id]; ok {
				want = append(want, id)
			}
		}
		ids := make([]string, len(got))
		for i, row := range got {
			ids[i] = row.ID
			if !same(t, row, rows[row.ID]) {
				t.Fatalf("%s read by id %+v, listed %+v", who.Subject, row, rows[row.ID])
			}
		}
		if !slices.Equal(ids, want) {
			t.Fatalf("%s read conversations %v by id, listed %v", who.Subject, ids, want)
		}
		if who.Subject == operator.Subject && slices.Contains(ids, vault.ID) {
			t.Fatal("an outsider read the vault's conversation by id")
		}
	}

	// An archived session leaves every listing, and every read by id.
	if _, err := p.ArchiveThread(admin, open.ID, false); err != nil {
		t.Fatal(err)
	}
	if got, err := p.SessionsByID(ctx, admin, platform.SessionQuery{}, []string{open.ID}); err != nil || len(got) != 0 {
		t.Fatalf("an archived session was read by id: %+v, %v", got, err)
	}
	if got, err := p.ThreadSummariesAs(admin, []string{open.ID}); err != nil || len(got) != 0 {
		t.Fatalf("an archived conversation was read by id: %+v, %v", got, err)
	}

	// At most MaxByID are read, however many are named.
	many := make([]string, 0, platform.MaxByID+5)
	for range platform.MaxByID + 4 {
		many = append(many, "s_absent"+string(rune('a'+len(many)%26))+string(rune('a'+len(many)/26)))
	}
	many = append(many, vault.ID)
	if got, err := p.SessionsByID(ctx, admin, platform.SessionQuery{}, many); err != nil || len(got) != 0 {
		t.Fatalf("a session past the first %d named was read: %+v, %v", platform.MaxByID, got, err)
	}
}
