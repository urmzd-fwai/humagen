package platform

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/projects"
	"github.com/urmzd/humagen/pkg/runs"
	"github.com/urmzd/humagen/pkg/state"
	"github.com/urmzd/humagen/pkg/state/statetest"
	"github.com/urmzd/humagen/pkg/threads"
)

// refThreadPage is a page of conversations as it was read before paging by
// activity: every record and every conversation of the run index, merged,
// sorted, then cut. The pages read by activity must be these, row for row.
func refThreadPage(p *Platform, tenant string, q runs.ThreadQuery, seer *Seer) ([]ThreadSummary, string, error) {
	var keep func(ThreadSummary) bool
	limit := q.Limit
	if limit <= 0 {
		limit = runs.DefaultThreadPage
	}
	limit = min(limit, runs.MaxThreadPage)
	var afterAt int64
	var afterID string
	if q.Before != "" {
		var err error
		if afterAt, afterID, err = decodeThreadCursor(q.Before); err != nil {
			return nil, "", err
		}
	}
	// A record says where its conversation is, so only the records the
	// query keeps are copied, and a conversation whose record is elsewhere
	// is left out.
	var in map[string]bool
	if q.Projects != nil {
		in = make(map[string]bool, len(q.Projects))
		for _, name := range q.Projects {
			in[name] = true
		}
	}
	recs, elsewhere, err := p.Threads.Summaries(tenant, func(th threads.Thread) bool {
		// An archived conversation leaves every list until it comes back.
		return th.Archive == nil && (in == nil || in[th.Project]) && (q.Channel == "" || th.Channel == q.Channel)
	})
	if err != nil {
		return nil, "", err
	}
	listed, err := p.Runs.ListThreads(tenant, 0)
	if err != nil {
		return nil, "", err
	}
	byID := map[string]*ThreadSummary{}
	var order []*ThreadSummary
	for _, s := range listed {
		if elsewhere[s.ID] || s.Origin == OriginEval {
			continue
		}
		sum := &ThreadSummary{ThreadSummary: s, Visibility: threads.Shared}
		byID[s.ID] = sum
		order = append(order, sum)
	}
	for _, rec := range recs {
		if seer != nil {
			seer.Hold(rec.Thread)
		}
		sum, ok := byID[rec.ID]
		if !ok {
			sum = &ThreadSummary{ThreadSummary: recordOnlySummary(rec)}
			byID[rec.ID] = sum
			order = append(order, sum)
		}
		sum.Project, sum.Channel, sum.Visibility, sum.Messages = rec.Project, rec.Channel, rec.Visibility, rec.Messages
		sum.Source = threadSource(rec.Thread)
		if rec.Title != "" {
			sum.Title, sum.Named, sum.TitleSource = rec.Title, true, rec.TitleSource
		}
		if rec.UpdatedAt.After(sum.UpdatedAt) {
			sum.UpdatedAt = rec.UpdatedAt
		}
		for _, who := range rec.Participants {
			if who.Kind == threads.Person && !slices.Contains(sum.People, who.Name) {
				sum.People = append(sum.People, who.Name)
			}
		}
	}
	order = slices.DeleteFunc(order, func(s *ThreadSummary) bool {
		if q.Before != "" {
			at := s.UpdatedAt.UnixNano()
			if at > afterAt || (at == afterAt && s.ID <= afterID) {
				return true
			}
		}
		return in != nil && !in[s.Project] ||
			q.Origin != "" && s.Origin != q.Origin ||
			q.Agent != "" && !slices.Contains(s.Agents, q.Agent) ||
			q.Standing == runs.StandingRunning && s.Active == 0 ||
			q.Standing == runs.StandingFailed && s.Failed == 0 ||
			q.Channel != "" && s.Channel != q.Channel ||
			keep != nil && !keep(*s)
	})
	slices.SortFunc(order, func(a, b *ThreadSummary) int {
		return cmp.Or(b.UpdatedAt.Compare(a.UpdatedAt), strings.Compare(a.ID, b.ID))
	})
	page := []ThreadSummary{}
	// Only the first run can identify an evaluation or place a housekeeping
	// conversation. Read candidates together, stopping when the page is full.
	for batch := range slices.Chunk(order, limit+1) {
		ids := make([]string, len(batch))
		for i, s := range batch {
			ids[i] = s.ID
		}
		firsts, err := p.Runs.Many(tenant, ids)
		if err != nil {
			return nil, "", err
		}
		if seer != nil {
			seer.Read(ids...)
		}
		for _, s := range batch {
			first, ok := firsts[s.ID]
			if ok && IsEvaluation(first) {
				continue
			}
			if seer != nil && !seer.Place(conversationPlace(s.ID, s.Project, first)) {
				continue
			}
			if len(page) == limit {
				return page, encodeThreadCursor(page[len(page)-1]), nil
			}
			page = append(page, *s)
		}
	}
	return page, "", nil
}

// refSessionsPage is a page of sessions as it was read before the
// membership index and paging by activity: every record the query selects,
// sorted, then cut.
func refSessionsPage(p *Platform, who auth.Principal, q SessionQuery, limit int, after string) ([]SessionSummary, string, error) {
	if q.Parent != "" && !p.seesParent(who, q.Parent) {
		return nil, "", threads.ErrNotFound
	}
	heads, _, err := p.Threads.Summaries(who.Tenant, func(th threads.Thread) bool { return q.selects(th, who.Subject) })
	if err != nil {
		return nil, "", err
	}
	seer := p.Seer(who).Snapshot().Holding()
	ranks, err := p.sessionRanks(seer)
	if err != nil {
		return nil, "", err
	}
	rows, err := p.rowsOf(who.Tenant, heads, ranks, seer)
	if err != nil {
		return nil, "", err
	}
	sortSessionRows(rows)
	if q.Status != "" {
		rows = slices.DeleteFunc(rows, func(r sessionRow) bool { return !keptStatus(r, q.Status) })
		all, err := p.summarizeSessions(who, seenSessions(seer, rows), true)
		if err != nil {
			return nil, "", err
		}
		return PageSessions(slices.DeleteFunc(all, func(v SessionSummary) bool { return v.Status != q.Status }), limit, after)
	}
	start := 0
	if after != "" {
		rank, at, id, err := decodeSessionListCursor(after)
		if err != nil {
			return nil, "", err
		}
		start = len(rows)
		if i := slices.IndexFunc(rows, func(r sessionRow) bool { return afterSessionPlace(r.rank, r.at, r.head.ID, rank, at, id) }); i >= 0 {
			start = i
		}
	}
	var picked []sessionRow
	more := false
	for _, row := range rows[start:] {
		if !seenSession(seer, row.head.ID) {
			continue
		}
		if len(picked) >= limit {
			more = true
			break
		}
		picked = append(picked, row)
	}
	out, err := p.summarizeSessions(who, picked, true)
	if err != nil {
		return nil, "", err
	}
	next := ""
	if more && len(picked) > 0 {
		last := picked[len(picked)-1]
		next = sessionListCursor(last.rank, last.at, last.head.ID)
	}
	return out, next, nil
}

// marshalled is what a reader is sent of v.
func marshalled(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// walk reads every page of a listing, of limit rows each, and returns each
// page as it is sent, with its cursor.
func walk[T any](t *testing.T, read func(after string) ([]T, string, error)) []string {
	t.Helper()
	var out []string
	after := ""
	for range 200 {
		page, next, err := read(after)
		if err != nil {
			// A listing refused is refused alike.
			return append(out, "refused: "+err.Error())
		}
		out = append(out, marshalled(t, page)+" next="+next)
		if next == "" {
			return out
		}
		after = next
	}
	t.Fatal("a listing never ended")
	return nil
}

// A listing stopped by its scan bound continues only from a row it returned.
// Filtered and unauthorized placements are not safe cursor material because
// cursors encode their conversation identity and activity time.
func TestScanLimitCursorsNameOnlyReturnedRows(t *testing.T) {
	at := time.Date(2026, 12, 17, 6, 18, 38, 0, time.UTC)
	threadPage := []ThreadSummary{{ThreadSummary: runs.ThreadSummary{ID: "visible-thread", UpdatedAt: at}}}
	threadAt, threadID, err := decodeThreadCursor(threadPageCursor(threadPage))
	if err != nil || threadID != "visible-thread" || threadAt != at.UnixNano() {
		t.Fatalf("thread cursor = %q at %d, %v", threadID, threadAt, err)
	}
	if cursor := threadPageCursor(nil); cursor != "" {
		t.Fatalf("empty thread page disclosed cursor %q", cursor)
	}

	sessionPage := []sessionRow{{
		head: threads.Summary{Thread: threads.Thread{ID: "visible-session"}},
		at:   at,
		rank: 2,
	}}
	rank, sessionAt, sessionID, err := decodeSessionListCursor(sessionPageCursor(sessionPage))
	if err != nil || sessionID != "visible-session" || sessionAt != at.UnixNano() || rank != 2 {
		t.Fatalf("session cursor = rank %d, %q at %d, %v", rank, sessionID, sessionAt, err)
	}
	if cursor := sessionPageCursor(nil); cursor != "" {
		t.Fatalf("empty session page disclosed cursor %q", cursor)
	}
}

// A listing paged by activity, or read from the membership index, is the
// listing that read every record: the same rows on the same pages, with the
// same cursors, for each reader, filter and page size, on every backend.
func TestListingsPagedByActivityAreTheListingsThatReadEverything(t *testing.T) {
	statetest.Each(t, func(t *testing.T, open func(*testing.T) state.Store) {
		p, err := New(Config{Workspace: t.TempDir(), Backends: Backends{State: open(t)}})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = p.Close() }()
		ctx := t.Context()
		const tenant = "acme"
		ada := auth.Principal{Subject: "ada", Tenant: tenant, Kind: auth.User, Roles: []auth.Role{auth.Admin}}
		opal := auth.Principal{Subject: "opal", Tenant: tenant, Kind: auth.User, Roles: []auth.Role{auth.Operator}}
		olu := auth.Principal{Subject: "olu", Tenant: tenant, Kind: auth.User, Roles: []auth.Role{auth.Operator}}
		for _, name := range []string{"lead", "helper"} {
			if _, err := p.Agents.Create(ctx, tenant, wire.AgentSpec{Name: name, Model: "offline", Provider: "offline", SystemPrompt: "x"}, "test"); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := p.SetProjectAgents(ctx, tenant, projects.RootAddress, projects.Writer{By: "root", Govern: true}, AgentsInput{Enable: []string{projects.Everyone}}); err != nil {
			t.Fatal(err)
		}
		if _, err := p.CreateProject(ctx, tenant, projects.Writer{By: "ada"}, ProjectInput{Name: "Field"}); err != nil {
			t.Fatal(err)
		}
		// Vault is an account, which only its members read.
		if _, err := p.CreateProject(ctx, tenant, projects.Writer{By: "ada"}, ProjectInput{Name: "Vault", Kind: projects.Account}); err != nil {
			t.Fatal(err)
		}
		people := []auth.Principal{ada, opal, olu}
		places := []string{"~", "Field", "Vault"}
		var started []SessionView
		for i := range 9 {
			who, place := people[i%3], places[i%3]
			if who.Subject != "ada" && place == "Vault" {
				place = "Field"
			}
			v, err := p.StartSession(ctx, who, SessionInput{Project: place, Agent: "lead", Text: fmt.Sprintf("Work %d", i)})
			if err != nil {
				t.Fatalf("session %d: %v", i, err)
			}
			started = append(started, v)
		}
		// A child session, a person joining another's, an archived one,
		// shared and private threads, and a conversation with no record.
		if _, err := p.StartSession(ctx, ada, SessionInput{Parent: started[0].ID, Agent: "helper", Text: "One part"}); err != nil {
			t.Fatal(err)
		}
		if _, err := p.Threads.Join(tenant, started[1].ID, []threads.Participant{{Kind: threads.Person, Name: "olu", At: time.Now()}}, time.Now()); err != nil {
			t.Fatal(err)
		}
		if _, err := p.ArchiveThread(ada, started[3].ID, false); err != nil {
			t.Fatal(err)
		}
		for i, who := range []auth.Principal{opal, ada} {
			vis := []threads.Visibility{threads.Shared, threads.Private}[i]
			if _, err := p.StartThread(ctx, who, ThreadInput{Project: "Field", Visibility: vis, Text: fmt.Sprintf("@lead thread %d", i)}); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := p.Converse(ctx, tenant, Turn{ID: "api-legacy", Agent: "lead", Text: "From before threads"}); err != nil {
			t.Fatal(err)
		}
		// Runs end in an order of their own, so the run index places some
		// conversations above where their records do.
		for i, r := range p.Runs.List(tenant, 100) {
			switch i % 3 {
			case 0:
				p.Runs.End(tenant, r.ID, runs.Completed, "Done.", "", time.Now().Add(time.Duration(i)*time.Millisecond))
			case 1:
				p.Runs.End(tenant, r.ID, runs.Failed, "", "it broke", time.Now().Add(time.Duration(i)*time.Millisecond))
			}
		}
		for _, who := range people {
			for _, q := range []runs.ThreadQuery{{}, {Projects: []string{"Field"}}, {Standing: runs.StandingRunning}, {Agent: "helper"}} {
				for _, limit := range []int{1, 3, 200} {
					q.Limit = limit
					name := fmt.Sprintf("%s threads %+v", who.Subject, q)
					want := walk(t, func(after string) ([]ThreadSummary, string, error) {
						q := q
						q.Before = after
						return refThreadPage(p, tenant, q, p.Seer(who).Snapshot())
					})
					got := walk(t, func(after string) ([]ThreadSummary, string, error) {
						q := q
						q.Before = after
						return p.ThreadPageAs(who, q)
					})
					if !slices.Equal(got, want) {
						t.Fatalf("%s:\n got %s\nwant %s", name, strings.Join(got, "\n     "), strings.Join(want, "\n     "))
					}
				}
			}
			for _, q := range []SessionQuery{{}, {Roots: true, Mine: true}, {Mine: true, Status: "done"}, {Status: "failed"}, {Agent: "helper"}, {Parent: started[0].ID}, {Project: "Field"}} {
				for _, limit := range []int{1, 2, 50} {
					name := fmt.Sprintf("%s sessions %+v by %d", who.Subject, q, limit)
					want := walk(t, func(after string) ([]SessionSummary, string, error) {
						return refSessionsPage(p, who, q, limit, after)
					})
					got := walk(t, func(after string) ([]SessionSummary, string, error) {
						return p.SessionsPage(ctx, who, q, limit, after)
					})
					if !slices.Equal(got, want) {
						t.Fatalf("%s:\n got %s\nwant %s", name, strings.Join(got, "\n     "), strings.Join(want, "\n     "))
					}
				}
			}
		}
	})
}

func TestRecentRootsKeepOtherPeoplePrivate(t *testing.T) {
	q := SessionQuery{Roots: true, Mine: true, IncludeShared: true}
	th := threads.Thread{CreatedBy: "someone", Visibility: threads.Private, Session: &threads.SessionIdentity{Parent: "github://sample/library/pull/24"}}
	check := func(name string, want bool) {
		t.Helper()
		if q.selects(th, "reader") != want {
			t.Errorf("%s: want selected=%t", name, want)
		}
	}
	check("another person's private session", false)
	th.Visibility = threads.Shared
	check("shared", true)
	th.Visibility = threads.Private
	th.CreatedBy = ""
	check("unmapped author", false)
	th.Session.Automated = true
	check("verified automation", true)
	th.Participants = []threads.Participant{{Kind: threads.Person, Name: "someone"}}
	check("a person has since joined", false)
	th.Participants[0].Name = "reader"
	check("joined", true)
	th.Session.Parent = "s_parent"
	check("child", false)
}
