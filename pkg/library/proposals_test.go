package library

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/urmzd/humagen/pkg/projects"
	"github.com/urmzd/humagen/pkg/state"
	"github.com/urmzd/humagen/pkg/state/statetest"
)

var useAt = time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

func TestUseIsCountedOncePerRun(t *testing.T) {
	statetest.Each(t, func(t *testing.T, open func(*testing.T) state.Store) {
		s, err := Open(open(t))
		if err != nil {
			t.Fatal(err)
		}
		skill := ID(Scope{Kind: "project", Project: "field"}, "launch-plan")
		for _, u := range []Use{
			{Run: "r1", Project: "field", Person: "ada", At: useAt},
			{Run: "r1", Project: "field", Person: "ada", At: useAt.Add(time.Minute)},
			{Run: "r2", Project: "field", Person: "bob", At: useAt.Add(time.Hour)},
			{Run: "r3", Project: "platform", Person: "ada", At: useAt.Add(2 * time.Hour)},
		} {
			if err := s.Used("acme", skill, u); err != nil {
				t.Fatal(err)
			}
		}
		got, err := s.Usage("acme", skill, useAt.Add(3*time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		if got.Runs != 3 || got.People != 2 || len(got.Projects) != 2 || got.MorePeople || got.MoreProjects {
			t.Fatalf("usage = %+v, want 3 runs by 2 people in 2 projects", got)
		}
		if got.Projects[0].Project != "field" || got.Projects[0].Runs != 2 {
			t.Fatalf("projects = %+v, want field first with 2 runs", got.Projects)
		}
		if len(got.Recent) != 3 || got.Recent[0].Run != "r3" {
			t.Fatalf("recent = %+v, want the 3 runs newest first", got.Recent)
		}
		// Another tenant's skill of the same id has no uses.
		if other, err := s.Usage("globex", skill, useAt); err != nil || other.Runs != 0 {
			t.Fatalf("another tenant reads %+v, %v", other, err)
		}
	})
}

func TestUseRecordIsBounded(t *testing.T) {
	s, err := Open(nil)
	if err != nil {
		t.Fatal(err)
	}
	skill := ID(Scope{Kind: "workspace"}, "brief")
	// 50 runs 20 weeks ago, then 600 in the last 50 days, from 300 people
	// in 30 projects.
	for i := range 650 {
		at := useAt.Add(-time.Duration(649-i) * 2 * time.Hour)
		if i < 50 {
			at = useAt.Add(-20 * week).Add(time.Duration(i) * time.Minute)
		}
		u := Use{Run: fmt.Sprintf("r%03d", i), Project: fmt.Sprintf("p%02d", i%30), Person: fmt.Sprintf("person-%03d", i%300), At: at}
		if err := s.Used("acme", skill, u); err != nil {
			t.Fatal(err)
		}
	}
	var r useRecord
	if _, err := s.kv.st.Lookup(context.Background(), usesNamespace, "acme", skill); err != nil {
		t.Fatal(err)
	}
	if _, err := (kv{st: s.kv.st, namespace: usesNamespace}).lookup("acme", skill, &r); err != nil {
		t.Fatal(err)
	}
	if len(r.Weeks) > UseWeeks || len(r.Projects) > MaxUseProjects || len(r.People) > MaxUsePeople || len(r.Runs) > MaxUseRuns {
		t.Fatalf("record holds %d weeks, %d projects, %d people, %d runs", len(r.Weeks), len(r.Projects), len(r.People), len(r.Runs))
	}
	got, err := s.Usage("acme", skill, useAt)
	if err != nil {
		t.Fatal(err)
	}
	if !got.MorePeople || !got.MoreProjects || got.People > MaxUsePeople || len(got.Projects) > MaxUseProjects || len(got.Recent) != MaxUseRuns {
		t.Fatalf("usage = %d people (more %v), %d projects (more %v), %d recent", got.People, got.MorePeople, len(got.Projects), got.MoreProjects, len(got.Recent))
	}
	// Only the 13 weeks that end now are counted.
	if got.Runs != 600 {
		t.Fatalf("runs in the window = %d, want 600", got.Runs)
	}
	if got.Recent[0].Run != "r649" {
		t.Fatalf("newest run = %s", got.Recent[0].Run)
	}
	// A record past its bounds is never trusted: it is read as nothing.
	big := useRecord{Runs: make([]runUse, MaxUseRuns+1)}
	o := &ops{}
	o.set("acme", "sk-big", big)
	if err := o.commit(kv{st: s.kv.st, namespace: usesNamespace}); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Usage("acme", "sk-big", useAt); err != nil || got.Runs != 0 || len(got.Recent) != 0 {
		t.Fatalf("a record past its bounds read as %+v, %v", got, err)
	}
}

func TestPrivateRunsAreNotCounted(t *testing.T) {
	s, err := Open(nil)
	if err != nil {
		t.Fatal(err)
	}
	skill := ID(Scope{Kind: "project", Project: "field"}, "launch-plan")
	if err := s.Used("acme", skill, Use{Run: "private", Project: "field", Person: "ada", At: useAt, Private: true}); err != nil {
		t.Fatal(err)
	}
	got, err := s.Usage("acme", skill, useAt)
	if err != nil || got.Runs != 0 || got.People != 0 || len(got.Recent) != 0 {
		t.Fatalf("a private run counted: %+v, %v", got, err)
	}
	// Nor is a person kept as they are called.
	if err := s.Used("acme", skill, Use{Run: "open", Project: "field", Person: "ada@example.com", At: useAt}); err != nil {
		t.Fatal(err)
	}
	raw, err := s.kv.st.Lookup(context.Background(), usesNamespace, "acme", skill)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw.Value), "ada") {
		t.Fatalf("the record names the person: %s", raw.Value)
	}
}

// published drafts, tests and publishes a skill in scope.
func published(t *testing.T, s *Store, tenant string, scope Scope, name string) Revision {
	t.Helper()
	d := Definition{Skill: projects.Skill{Name: name, Description: "Plan a launch", Instructions: "List the steps"}, Tools: []string{}}
	_, err := s.Draft(tenant, "ada", scope, d, 0, nil, useAt)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Tested(tenant, scope, name, 1, "test-"+name); err != nil {
		t.Fatal(err)
	}
	r, err := s.Publish(tenant, "ada", scope, name, 1, useAt)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func proposalOf(r Revision) Proposal {
	return Proposal{Source: Provenance{Scope: r.Scope, Name: r.Name, Version: r.Version}, By: "ada", At: useAt, Evidence: Evidence{Tested: true}}
}

func TestCompetingProposalDecisionsKeepExactlyTheApprovedDraft(t *testing.T) {
	statetest.Each(t, func(t *testing.T, open func(*testing.T) state.Store) {
		s, err := Open(open(t))
		if err != nil {
			t.Fatal(err)
		}
		src := published(t, s, "acme", Scope{Kind: "project", Project: "field"}, "launch-plan")
		pr, err := s.Propose("acme", proposalOf(src))
		if err != nil {
			t.Fatal(err)
		}
		start := make(chan struct{})
		done := make(chan error, 2)
		go func() {
			<-start
			_, err := s.ApproveDraft("acme", "root", src, pr.ID, nil, 0, useAt)
			done <- err
		}()
		go func() {
			<-start
			_, err := s.Decline("acme", pr.ID, "root", "Use the project skill", useAt)
			done <- err
		}()
		close(start)
		a, b := <-done, <-done
		if (a == nil) == (b == nil) || !errors.Is(errors.Join(a, b), ErrConflict) {
			t.Fatalf("concurrent decision results: %v, %v", a, b)
		}
		pr, err = s.Proposal("acme", pr.ID)
		if err != nil {
			t.Fatal(err)
		}
		history, err := s.History("acme", Scope{Kind: "workspace"}, src.Name)
		if err != nil {
			t.Fatal(err)
		}
		if pr.State == ProposalDeclined && len(history) == 0 {
			return
		}
		if pr.State != ProposalApproved || len(history) != 1 || pr.Draft == nil || history[0].ID != pr.Draft.ID || history[0].Version != pr.Draft.Version {
			t.Fatalf("decision = %s, draft = %+v, workspace revisions = %d", pr.State, pr.Draft, len(history))
		}
	})
}

func TestADeclinedProposalTakesNoRevision(t *testing.T) {
	statetest.Each(t, func(t *testing.T, open func(*testing.T) state.Store) {
		s, err := Open(open(t))
		if err != nil {
			t.Fatal(err)
		}
		r := published(t, s, "acme", Scope{Kind: "project", Project: "field"}, "launch-plan")
		p, err := s.Propose("acme", proposalOf(r))
		if err != nil {
			t.Fatal(err)
		}
		if p.State != ProposalOpen || !strings.HasPrefix(p.ID, "sp-") {
			t.Fatalf("proposal = %+v", p)
		}
		if _, err := s.Decline("acme", p.ID, "root", strings.Repeat("x", MaxDeclineReason+1), useAt); !errors.Is(err, ErrInvalid) {
			t.Fatalf("a reason past %d characters: %v", MaxDeclineReason, err)
		}
		declined, err := s.Decline("acme", p.ID, "root", "Too specific to one customer", useAt.Add(time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		if declined.State != ProposalDeclined || declined.Reason != "Too specific to one customer" || declined.Draft != nil {
			t.Fatalf("declined = %+v", declined)
		}
		if _, err := s.Approve("acme", p.ID, "root", nil, SkillRef{ID: "sk-x", Version: 1}, useAt); !errors.Is(err, ErrConflict) {
			t.Fatalf("approving a declined proposal: %v", err)
		}
		// The workspace holds no revision of it.
		if rows, _, err := s.List("acme", Scope{Kind: "workspace"}); err != nil || len(rows) != 0 {
			t.Fatalf("workspace skills after a decline: %+v, %v", rows, err)
		}
		if rows, err := s.History("acme", Scope{Kind: "workspace"}, "launch-plan"); err != nil || len(rows) != 0 {
			t.Fatalf("workspace revisions after a decline: %+v, %v", rows, err)
		}
		// It is kept, decided, and a new proposal of the skill may be made.
		list, err := s.Proposals("acme", useAt.Add(2*time.Hour))
		if err != nil || len(list) != 1 || list[0].State != ProposalDeclined {
			t.Fatalf("proposals = %+v, %v", list, err)
		}
		if _, err := s.Propose("acme", proposalOf(r)); err != nil {
			t.Fatal(err)
		}
		// Past ProposalKeep, the declined one is no longer listed.
		later, err := s.Proposals("acme", useAt.Add(ProposalKeep+2*time.Hour))
		if err != nil || len(later) != 1 || later[0].State != ProposalOpen {
			t.Fatalf("proposals after %s = %+v, %v", ProposalKeep, later, err)
		}
	})
}

func TestProposalsAreCappedPerProject(t *testing.T) {
	statetest.Each(t, func(t *testing.T, open func(*testing.T) state.Store) {
		s, err := Open(open(t))
		if err != nil {
			t.Fatal(err)
		}
		field := Scope{Kind: "project", Project: "field"}
		var made []Proposal
		for i := range MaxProjectProposals {
			p, err := s.Propose("acme", proposalOf(published(t, s, "acme", field, fmt.Sprintf("skill-%d", i))))
			if err != nil {
				t.Fatal(err)
			}
			made = append(made, p)
		}
		if _, err := s.Propose("acme", proposalOf(published(t, s, "acme", field, "one-more"))); !errors.Is(err, ErrLimit) {
			t.Fatalf("a fourth open proposal in one project: %v", err)
		}
		// One skill has one proposal open.
		if _, err := s.Propose("acme", proposalOf(published(t, s, "acme", Scope{Kind: "project", Project: "ops"}, "skill-0"))); err != nil {
			t.Fatalf("the same name in another project: %v", err)
		}
		again := proposalOf(made[0].sourceRevision())
		if _, err := s.Propose("acme", again); errors.Is(err, ErrLimit) || !errors.Is(err, ErrConflict) {
			t.Fatalf("a skill proposed twice: %v", err)
		}
		// Deciding one makes room in the project.
		if _, err := s.Approve("acme", made[0].ID, "root", []string{"field"}, SkillRef{ID: ID(Scope{Kind: "workspace"}, "skill-0"), Version: 1}, useAt); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Propose("acme", proposalOf(published(t, s, "acme", field, "after"))); err != nil {
			t.Fatalf("a proposal after one was decided: %v", err)
		}
	})
}

// sourceRevision is the revision a proposal names, as proposalOf reads it.
func (p Proposal) sourceRevision() Revision {
	return Revision{Definition: Definition{Skill: projects.Skill{Name: p.Source.Name}}, Scope: p.Source.Scope, Version: p.Source.Version}
}

func TestAnotherTenantsProposalIsNotFound(t *testing.T) {
	statetest.Each(t, func(t *testing.T, open func(*testing.T) state.Store) {
		s, err := Open(open(t))
		if err != nil {
			t.Fatal(err)
		}
		p, err := s.Propose("acme", proposalOf(published(t, s, "acme", Scope{Kind: "project", Project: "field"}, "launch-plan")))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.Proposal("globex", p.ID); !errors.Is(err, ErrNotFound) {
			t.Fatalf("another tenant reads the proposal: %v", err)
		}
		if list, err := s.Proposals("globex", useAt); err != nil || len(list) != 0 {
			t.Fatalf("another tenant lists %+v, %v", list, err)
		}
		if _, err := s.Decline("globex", p.ID, "root", "no", useAt); !errors.Is(err, ErrNotFound) {
			t.Fatalf("another tenant declines it: %v", err)
		}
		if got, err := s.Proposal("acme", p.ID); err != nil || got.State != ProposalOpen {
			t.Fatalf("own tenant reads %+v, %v", got, err)
		}
	})
}

func TestTheCheckFindsPersonalDataAndWholeProjectWords(t *testing.T) {
	d := Definition{Skill: projects.Skill{
		Name:        "launch-plan",
		Description: "Plan a launch for Globex",
		Instructions: "Write the plan.\nAsk pm@example.com before you send it.\n" +
			"Fieldwork is not the field team.\nPost it in launch-room.",
	}}
	got, err := Check(context.Background(), d, []Term{
		{Word: "Globex", Label: TermCustomer}, {Word: "Field", Label: TermProject}, {Word: "launch room", Label: TermChannel},
		{Word: "x", Label: TermMember}, {Word: "globex", Label: TermProject},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []Finding{
		{Kind: FindingPersonal, Label: "EMAIL", File: "instructions", Line: 2},
		{Kind: FindingTerm, Label: TermCustomer, Word: "Globex", File: "description", Line: 1},
		{Kind: FindingTerm, Label: TermProject, Word: "Field", File: "instructions", Line: 3},
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("findings = %+v\nwant %+v", got, want)
	}
	if !got[0].Blocks([]string{"globex"}) || got[1].Blocks([]string{"globex"}) || !got[2].Blocks(nil) {
		t.Fatal("a personal finding is allowed, or an allowed term still blocks")
	}
	// A package is read file by file.
	pkg := Definition{Skill: projects.Skill{Name: "brief", Description: "Brief"}, Files: []File{
		{Path: "SKILL.md", Data: []byte("---\nname: brief\ndescription: Brief\n---\nKeep it short.")},
		{Path: "references/people.md", Data: []byte("Call +1 415 555 0100.\nAsk Globex.")},
		{Path: "logo.png", Data: []byte{0x89, 'P', 'N', 'G', 0}},
	}}
	got, err = Check(context.Background(), pkg, []Term{{Word: "Globex", Label: TermCustomer}})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].File != "references/people.md" || got[0].Label != "PHONE" || got[1].Word != "Globex" || got[1].Line != 2 {
		t.Fatalf("package findings = %+v", got)
	}
}

func TestRepeatedTermsCannotHideALaterFinding(t *testing.T) {
	d := Definition{Skill: projects.Skill{Name: "brief", Description: "A summary"}}
	for i := range MaxFindings + 10 {
		d.Files = append(d.Files, File{Path: fmt.Sprintf("references/%03d.md", i), Data: []byte("Field")})
	}
	d.Files = append(d.Files, File{Path: "references/last.md", Data: []byte("Globex")})
	findings, err := Check(t.Context(), d, []Term{{Word: "Field", Label: TermProject}, {Word: "Globex", Label: TermCustomer}})
	if err != nil {
		t.Fatal(err)
	}
	if len(findings) != 2 || findings[0].Word != "Field" || findings[1].Word != "Globex" || findings[1].File != "references/last.md" {
		t.Fatalf("findings = %+v", findings)
	}
	if findings[0].Blocks([]string{"field"}) || !findings[1].Blocks([]string{"field"}) {
		t.Fatal("allowing the repeated term must not allow the later term")
	}
}

func TestTooManyDistinctTermsFailClosed(t *testing.T) {
	d := Definition{Skill: projects.Skill{Name: "brief", Description: "A summary"}}
	terms := []Term{}
	for i := range MaxFindings + 1 {
		word := fmt.Sprintf("project-word-%03d", i)
		terms = append(terms, Term{Word: word, Label: TermRepository})
		d.Instructions += word + "\n"
	}
	if got, err := Check(t.Context(), d, terms[:MaxFindings]); len(got) != MaxFindings || err != nil {
		t.Fatalf("at the cap got %d findings, %v", len(got), err)
	}
	// The last word was not a term in the exact-cap case above.
	// Adding that term now must refuse incomplete review.
	if _, err := Check(t.Context(), d, terms); !errors.Is(err, ErrConflict) {
		t.Fatalf("truncated authorization should fail closed: %v", err)
	}
}
