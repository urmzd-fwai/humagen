package platform_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/urmzd/humagen/internal/platform"
	"github.com/urmzd/humagen/pkg/alerts"
	"github.com/urmzd/humagen/pkg/audit"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/call"
	"github.com/urmzd/humagen/pkg/library"
	"github.com/urmzd/humagen/pkg/projects"
	"github.com/urmzd/humagen/pkg/runs"
	"github.com/urmzd/humagen/pkg/threads"
)

// Share a skill (RFC 0020, phase 1): ada owns Field, bob is a member, and
// root, who holds projects:govern, reviews for the workspace.
var (
	shareRoot = auth.Principal{Kind: auth.User, Tenant: tenant, Subject: "root", Roles: []auth.Role{auth.Admin}}
	shareAda  = auth.Principal{Kind: auth.User, Tenant: tenant, Subject: "ada", Roles: []auth.Role{auth.Operator}}
	shareBob  = auth.Principal{Kind: auth.User, Tenant: tenant, Subject: "bob", Roles: []auth.Role{auth.Operator}}
)

// shareField makes the project Field, owned by ada with bob a member and
// everyone a viewer. A customer makes it an account.
func shareField(t *testing.T, p *platform.Platform, customer string) {
	t.Helper()
	in := platform.ProjectInput{Name: "Field", Members: []projects.Entry{{Who: projects.Everyone, Role: projects.Viewer}, {Who: "ada", Role: projects.Owner}, {Who: "bob", Role: projects.Member}}}
	if customer != "" {
		in.Kind, in.Account = projects.Account, &projects.AccountInfo{Customer: customer}
	}
	if _, err := p.CreateProject(t.Context(), tenant, govern, in); err != nil {
		t.Fatal(err)
	}
}

// publishInField drafts, tests and publishes a skill in Field as ada.
func publishInField(t *testing.T, p *platform.Platform, name, instructions string) library.Revision {
	t.Helper()
	scope := library.Scope{Kind: "project", Project: "Field"}
	d := library.Definition{Skill: projects.Skill{Name: name, Description: "Plan a product launch", Instructions: instructions}, Tools: []string{}}
	history, err := p.SkillLibrary.History(tenant, scope, name)
	if err != nil {
		t.Fatal(err)
	}
	r, err := p.DraftSkill(shareAda, scope, d, len(history), nil)
	if err != nil {
		t.Fatal(err)
	}
	test, err := p.TestSkill(t.Context(), shareAda, r.ID, r.Version, "lead", "Field", "Plan the launch")
	if err != nil {
		t.Fatal(err)
	}
	await(t, p, test.ID, runs.Completed)
	if r, err = p.PublishSkill(shareAda, r.ID, r.Version); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestOnlyAProjectOwnerProposes(t *testing.T) {
	p := start(t, call.Limits{})
	shareField(t, p, "")
	r := publishInField(t, p, "launch-plan", "List the launch steps in order.")
	if _, err := p.ProposeSkill(t.Context(), shareBob, r.ID, r.Version); !errors.Is(err, projects.ErrForbidden) {
		t.Fatalf("a member proposed: %v", err)
	}
	if _, err := p.CheckProposal(t.Context(), shareBob, r.ID, r.Version); !errors.Is(err, projects.ErrForbidden) {
		t.Fatalf("a member checked a proposal: %v", err)
	}
	// An unpublished revision is not proposed.
	d := r.Definition
	d.Instructions = "A changed draft."
	draft, err := p.DraftSkill(shareAda, r.Scope, d, r.Version, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.ProposeSkill(t.Context(), shareAda, draft.ID, draft.Version); !errors.Is(err, library.ErrConflict) {
		t.Fatalf("an unpublished revision proposed: %v", err)
	}
	// Nor is a workspace skill.
	ws, err := p.DraftSkill(shareRoot, library.Scope{Kind: "workspace"}, d, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.ProposeSkill(t.Context(), shareRoot, ws.ID, 1); !errors.Is(err, library.ErrInvalid) {
		t.Fatalf("a workspace skill proposed: %v", err)
	}
	proposal, err := p.ProposeSkill(t.Context(), shareAda, r.ID, r.Version)
	if err != nil {
		t.Fatal(err)
	}
	if proposal.State != library.ProposalOpen || proposal.By != "ada" || proposal.ProjectTitle != "Field" || !proposal.Evidence.Tested {
		t.Fatalf("proposal = %+v", proposal)
	}
	// bob reads none: it is ada's, and he does not review.
	if list, mayReview, err := p.SkillProposals(shareBob); err != nil || mayReview || len(list) != 0 {
		t.Fatalf("bob lists %d proposals (may review %v): %v", len(list), mayReview, err)
	}
	if _, err := p.SkillProposal(shareBob, proposal.ID); !errors.Is(err, library.ErrNotFound) {
		t.Fatalf("bob read ada's proposal: %v", err)
	}
	// The reviewers are told, with a Low suggestion that opens it.
	p.WaitMaintenance()
	s := openSuggestion(t, p, "suggestion/skill.proposed/"+proposal.ID)
	if s.Title != "Field proposes launch-plan" || s.Priority != alerts.Low || s.Action != "/library/skills?scope=workspace&proposal="+proposal.ID || !slices.Contains(s.Who, "role:admin") {
		t.Fatalf("suggestion = %+v", s)
	}
}

// openSuggestion is the open suggestion with a key, or fails.
func openSuggestion(t *testing.T, p *platform.Platform, key string) alerts.Alert {
	t.Helper()
	all, err := p.Alerts.Alerts(tenant)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range all {
		if a.Rule == key && a.Open() {
			return a
		}
	}
	t.Fatalf("no open suggestion %s among %d alerts", key, len(all))
	return alerts.Alert{}
}

func TestPersonalDataBlocksAProposal(t *testing.T) {
	p := start(t, call.Limits{})
	shareField(t, p, "")
	r := publishInField(t, p, "launch-plan", "List the steps.\nSend the plan to pm@example.com.")
	check, err := p.CheckProposal(t.Context(), shareAda, r.ID, r.Version)
	if err != nil {
		t.Fatal(err)
	}
	if !check.Blocked || len(check.Findings) != 1 || check.Findings[0].Kind != library.FindingPersonal || check.Findings[0].Label != "EMAIL" || check.Findings[0].Line != 2 {
		t.Fatalf("check = %+v", check)
	}
	if strings.Contains(check.Findings[0].Word, "pm@") {
		t.Fatal("a finding repeats the address it found")
	}
	if _, err := p.ProposeSkill(t.Context(), shareAda, r.ID, r.Version); !errors.Is(err, library.ErrConflict) || !strings.Contains(err.Error(), "EMAIL") {
		t.Fatalf("personal data proposed: %v", err)
	}
	if list, _, err := p.SkillProposals(shareRoot); err != nil || len(list) != 0 {
		t.Fatalf("proposals after a refusal: %+v, %v", list, err)
	}
	// An edit, published, clears it.
	clean := publishInField(t, p, "launch-plan", "List the steps.\nSend the plan to the launch owner.")
	if _, err := p.ProposeSkill(t.Context(), shareAda, clean.ID, clean.Version); err != nil {
		t.Fatal(err)
	}
}

func TestAProjectTermBlocksUntilAllowed(t *testing.T) {
	p := start(t, call.Limits{})
	shareField(t, p, "Globex")
	r := publishInField(t, p, "launch-plan", "Plan the Globex launch in five steps.")
	check, err := p.CheckProposal(t.Context(), shareAda, r.ID, r.Version)
	if err != nil {
		t.Fatal(err)
	}
	if check.Blocked || len(check.Findings) != 1 || check.Findings[0].Word != "Globex" || check.Findings[0].Label != library.TermCustomer {
		t.Fatalf("check = %+v", check)
	}
	proposal, err := p.ProposeSkill(t.Context(), shareAda, r.ID, r.Version)
	if err != nil {
		t.Fatal(err)
	}
	if len(proposal.Findings) != 1 {
		t.Fatalf("the proposal keeps %+v", proposal.Findings)
	}
	if _, err := p.ApproveProposal(t.Context(), shareRoot, proposal.ID, nil); !errors.Is(err, library.ErrConflict) || !strings.Contains(err.Error(), "Globex") {
		t.Fatalf("approved with a project term not allowed: %v", err)
	}
	// The proposer is not a reviewer.
	if _, err := p.ApproveProposal(t.Context(), shareAda, proposal.ID, []string{"Globex"}); !errors.Is(err, projects.ErrForbidden) {
		t.Fatalf("the proposer approved: %v", err)
	}
	approved, err := p.ApproveProposal(t.Context(), shareRoot, proposal.ID, []string{" GLOBEX "})
	if err != nil {
		t.Fatal(err)
	}
	if approved.State != library.ProposalApproved || !slices.Equal(approved.Allowed, []string{"globex"}) || approved.Draft == nil {
		t.Fatalf("approved = %+v", approved)
	}
	rows, err := p.Audit.List(tenant, audit.Query{Resource: "skill_proposal", From: time.Now().Add(-time.Hour), To: time.Now().Add(time.Hour), Limit: 50}, nil)
	if err != nil {
		t.Fatal(err)
	}
	allowed := slices.IndexFunc(rows, func(r audit.Record) bool {
		return r.Action == "skill.proposal.allow" && r.After["word"] == "globex" && r.Actor == "root"
	})
	if allowed < 0 {
		t.Fatalf("the allowance was not audited: %+v", rows)
	}
}

func TestARepeatedTermCannotHideTheCustomersNameInAProposal(t *testing.T) {
	p := start(t, call.Limits{})
	shareField(t, p, "Globex")
	d := library.Definition{Skill: projects.Skill{Name: "launch-plan"}, Tools: []string{}, Files: []library.File{
		{Path: "SKILL.md", Data: []byte("---\nname: launch-plan\ndescription: Plan a product launch\n---\nList the launch steps.")},
	}}
	for i := range library.MaxFindings + 10 {
		d.Files = append(d.Files, library.File{Path: fmt.Sprintf("references/%03d.md", i), Data: []byte("Field")})
	}
	d.Files = append(d.Files, library.File{Path: "references/last.md", Data: []byte("Globex")})
	r, err := p.DraftSkill(shareAda, library.Scope{Kind: "project", Project: "Field"}, d, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	test, err := p.TestSkill(t.Context(), shareAda, r.ID, r.Version, "lead", "Field", "Plan the launch")
	if err != nil {
		t.Fatal(err)
	}
	await(t, p, test.ID, runs.Completed)
	if r, err = p.PublishSkill(shareAda, r.ID, r.Version); err != nil {
		t.Fatal(err)
	}
	proposal, err := p.ProposeSkill(t.Context(), shareAda, r.ID, r.Version)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(proposal.Findings, func(f library.Finding) bool { return f.Word == "Globex" && f.File == "references/last.md" }) {
		t.Fatalf("missing last term: %+v", proposal.Findings)
	}
	if _, err := p.ApproveProposal(t.Context(), shareRoot, proposal.ID, []string{"Field"}); !errors.Is(err, library.ErrConflict) || !strings.Contains(err.Error(), "Globex") {
		t.Fatalf("approval with only the repeated term: %v", err)
	}
	if history, err := p.SkillLibrary.History(tenant, library.Scope{Kind: "workspace"}, d.Name); err != nil || len(history) != 0 {
		t.Fatalf("refused approval created a workspace draft: %+v, %v", history, err)
	}
	approved, err := p.ApproveProposal(t.Context(), shareRoot, proposal.ID, []string{"Field", "Globex"})
	if err != nil || approved.Draft == nil {
		t.Fatalf("explicitly reviewed terms did not approve: %+v, %v", approved, err)
	}
}

func TestApproveChecksAgain(t *testing.T) {
	p := start(t, call.Limits{})
	shareField(t, p, "Globex")
	r := publishInField(t, p, "launch-plan", "Plan the Initech launch in five steps.")
	proposal, err := p.ProposeSkill(t.Context(), shareAda, r.ID, r.Version)
	if err != nil {
		t.Fatal(err)
	}
	if len(proposal.Findings) != 0 {
		t.Fatalf("findings before the customer changed: %+v", proposal.Findings)
	}
	// The account's customer is now the one the skill names.
	field, _ := p.ProjectTree(tenant).Get("Field")
	if _, err := p.UpdateProject(t.Context(), tenant, "Field", govern, platform.ProjectUpdate{Version: field.Version, Account: &projects.AccountInfo{Customer: "Initech"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.ApproveProposal(t.Context(), shareRoot, proposal.ID, nil); !errors.Is(err, library.ErrConflict) || !strings.Contains(err.Error(), "Initech") {
		t.Fatalf("approve did not check again: %v", err)
	}
	if _, err := p.ApproveProposal(t.Context(), shareRoot, proposal.ID, []string{"initech"}); err != nil {
		t.Fatal(err)
	}
}

func TestApproveDraftsAndNeverPublishes(t *testing.T) {
	p := start(t, call.Limits{})
	shareField(t, p, "")
	if _, err := p.CreateProject(t.Context(), tenant, govern, platform.ProjectInput{Name: "Platform"}); err != nil {
		t.Fatal(err)
	}
	r := publishInField(t, p, "launch-plan", "List the launch steps in order.")
	proposal, err := p.ProposeSkill(t.Context(), shareAda, r.ID, r.Version)
	if err != nil {
		t.Fatal(err)
	}
	approved, err := p.ApproveProposal(t.Context(), shareRoot, proposal.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	ws := library.Scope{Kind: "workspace"}
	history, err := p.SkillLibrary.History(tenant, ws, "launch-plan")
	if err != nil || len(history) != 1 {
		t.Fatalf("workspace revisions = %+v, %v", history, err)
	}
	draft := history[0]
	if !draft.PublishedAt.IsZero() || approved.Draft == nil || approved.Draft.ID != draft.ID || approved.Draft.Version != 1 {
		t.Fatalf("approve published, or the draft is not the one it names: %+v %+v", draft, approved.Draft)
	}
	want := library.Provenance{Scope: r.Scope, Name: r.Name, Version: r.Version, Proposal: proposal.ID}
	if draft.From == nil || *draft.From != want || draft.Instructions != r.Instructions {
		t.Fatalf("draft from %+v with %q", draft.From, draft.Instructions)
	}
	// Approving again is refused: it is decided.
	if _, err := p.ApproveProposal(t.Context(), shareRoot, proposal.ID, nil); !errors.Is(err, library.ErrConflict) {
		t.Fatalf("approved twice: %v", err)
	}
	// Until the reviewer tests and publishes it, no other project has it.
	if slices.ContainsFunc(p.AvailableSkills(tenant, "Platform", ""), func(s projects.SkillRef) bool { return s.Name == "launch-plan" }) {
		t.Fatal("an approved draft resolves before it is published")
	}
	test, err := p.TestSkill(t.Context(), shareRoot, draft.ID, 1, "lead", "Platform", "Plan the launch")
	if err != nil {
		t.Fatal(err)
	}
	await(t, p, test.ID, runs.Completed)
	if _, err := p.PublishSkill(shareRoot, draft.ID, 1); err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(p.AvailableSkills(tenant, "Platform", ""), func(s projects.SkillRef) bool { return s.Name == "launch-plan" && s.From == "" }) {
		t.Fatal("the published workspace skill does not resolve in Platform")
	}
	if m, ok := p.Inbox.ByKey(tenant, "skill.proposal:"+proposal.ID+":published"); !ok || m.To != "ada" || !strings.Contains(m.Subject, "launch-plan is now a workspace skill") {
		t.Fatalf("the proposer was not told it was published: %+v", m)
	}
	// Its suggestion is done.
	p.WaitMaintenance()
	all, err := p.Alerts.Alerts(tenant)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range all {
		if a.Rule == "suggestion/skill.proposed/"+proposal.ID && a.Open() {
			t.Fatalf("the suggestion is open after approval: %+v", a)
		}
	}
}

func TestOriginRunNeverCrosses(t *testing.T) {
	p := start(t, call.Limits{})
	shareField(t, p, "")
	// A skill drafted from a run's outcome keeps the run it came from.
	scope := library.Scope{Kind: "project", Project: "Field"}
	d := library.Definition{Skill: projects.Skill{Name: "launch-plan", Description: "Plan a launch", Instructions: "List the steps."}, Tools: []string{}}
	if _, err := p.SkillLibrary.Draft(tenant, "ada", scope, d, 0, nil, time.Now(), "run-origin"); err != nil {
		t.Fatal(err)
	}
	if err := p.SkillLibrary.Tested(tenant, scope, "launch-plan", 1, "run-test"); err != nil {
		t.Fatal(err)
	}
	r, err := p.SkillLibrary.Publish(tenant, "ada", scope, "launch-plan", 1, time.Now())
	if err != nil || r.OriginRun != "run-origin" {
		t.Fatalf("source = %+v, %v", r, err)
	}
	proposal, err := p.ProposeSkill(t.Context(), shareAda, r.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.ApproveProposal(t.Context(), shareRoot, proposal.ID, nil); err != nil {
		t.Fatal(err)
	}
	draft, err := p.SkillLibrary.Get(tenant, library.Scope{Kind: "workspace"}, "launch-plan", 1)
	if err != nil {
		t.Fatal(err)
	}
	if draft.OriginRun != "" {
		t.Fatalf("the workspace draft carries the project's run %q", draft.OriginRun)
	}
}

func TestTheReviewerSeesOnlyTheSessionsTheyMayRead(t *testing.T) {
	p := start(t, call.Limits{})
	shareField(t, p, "")
	r := publishInField(t, p, "launch-plan", "List the launch steps in order.")
	// ada's private conversation, which the skill is said to come from.
	private, err := p.StartThread(t.Context(), shareAda, platform.ThreadInput{Project: "Field", Visibility: threads.Private, Agents: []string{"lead"}, Text: "Draft a launch plan"})
	if err != nil || len(private.Runs) != 1 {
		t.Fatalf("private thread: %+v, %v", private, err)
	}
	await(t, p, private.Runs[0].ID, runs.Completed)
	// bob uses the skill in a shared one: that run counts.
	shared, err := p.StartThread(t.Context(), shareBob, platform.ThreadInput{Project: "Field", Visibility: threads.Shared, Agents: []string{"lead"}, Text: "$launch-plan for the spring release"})
	if err != nil || len(shared.Runs) != 1 {
		t.Fatalf("shared thread: %+v, %v", shared, err)
	}
	await(t, p, shared.Runs[0].ID, runs.Completed)
	usage, err := p.SkillUsage(shareAda, r.ID)
	if err != nil || usage.Runs != 1 || usage.People != 1 || usage.Projects != 1 {
		t.Fatalf("usage = %+v, %v", usage, err)
	}
	// The source names the private run as its origin.
	source, err := p.SkillLibrary.Draft(tenant, "ada", r.Scope, r.Definition, r.Version, nil, time.Now(), private.Runs[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.SkillLibrary.Tested(tenant, r.Scope, r.Name, source.Version, "run-test"); err != nil {
		t.Fatal(err)
	}
	if _, err := p.SkillLibrary.Publish(tenant, "ada", r.Scope, r.Name, source.Version, time.Now()); err != nil {
		t.Fatal(err)
	}
	proposal, err := p.ProposeSkill(t.Context(), shareAda, r.ID, source.Version)
	if err != nil {
		t.Fatal(err)
	}
	mine, err := p.SkillProposal(shareAda, proposal.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(mine.Evidence.Sessions) != 2 || mine.Evidence.HiddenSessions != 0 || mine.Evidence.Sessions[0].Run != private.Runs[0].ID {
		t.Fatalf("the proposer sees %+v, %d hidden", mine.Evidence.Sessions, mine.Evidence.HiddenSessions)
	}
	theirs, err := p.SkillProposal(shareRoot, proposal.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(theirs.Evidence.Sessions) != 1 || theirs.Evidence.HiddenSessions != 1 || theirs.Evidence.Sessions[0].Run != shared.Runs[0].ID || theirs.Evidence.Sessions[0].Thread != shared.Thread.ID {
		t.Fatalf("the reviewer sees %+v, %d hidden", theirs.Evidence.Sessions, theirs.Evidence.HiddenSessions)
	}
	if theirs.Skill == nil || theirs.Skill.Instructions != r.Instructions || !theirs.MayReview {
		t.Fatalf("the reviewer is not shown the skill: %+v", theirs.Skill)
	}
}

func TestARunInAPrivateConversationIsNotCounted(t *testing.T) {
	p := start(t, call.Limits{})
	shareField(t, p, "")
	r := publishInField(t, p, "launch-plan", "List the launch steps in order.")
	private, err := p.StartThread(t.Context(), shareAda, platform.ThreadInput{Project: "Field", Visibility: threads.Private, Agents: []string{"lead"}, Text: "$launch-plan for the spring release"})
	if err != nil || len(private.Runs) != 1 {
		t.Fatalf("private thread: %+v, %v", private, err)
	}
	await(t, p, private.Runs[0].ID, runs.Completed)
	usage, err := p.SkillUsage(shareAda, r.ID)
	if err != nil || usage.Runs != 0 {
		t.Fatalf("a private run counted: %+v, %v", usage, err)
	}
	// Nor is the skill's own test, which every revision here ran.
	shared, err := p.StartThread(t.Context(), shareAda, platform.ThreadInput{Project: "Field", Visibility: threads.Shared, Agents: []string{"lead"}, Text: "$launch-plan for the summer release"})
	if err != nil {
		t.Fatal(err)
	}
	await(t, p, shared.Runs[0].ID, runs.Completed)
	if usage, err = p.SkillUsage(shareAda, r.ID); err != nil || usage.Runs != 1 || usage.People != 1 || len(usage.Named) != 1 || usage.Named[0].Title != "Field" {
		t.Fatalf("usage = %+v, %v", usage, err)
	}
}
