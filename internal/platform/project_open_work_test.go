package platform_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/urmzd/humagen-sdk/orchestration/event"

	"github.com/urmzd/humagen/internal/platform"
	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/call"
	"github.com/urmzd/humagen/pkg/operations"
	"github.com/urmzd/humagen/pkg/runs"
	"github.com/urmzd/humagen/pkg/threads"
)

// nextAction records a completed run in a new conversation of a project
// whose outcome names a next action, as record_outcome does, and returns
// the conversation.
func nextAction(t *testing.T, p *platform.Platform, project, id string, visibility threads.Visibility, text string, proposed ...string) string {
	t.Helper()
	at := time.Now()
	th, _, err := p.Threads.Start(tenant, threads.Thread{Project: project, Channel: "general", Title: id, Visibility: visibility},
		threads.Message{By: "ada", Text: id}, at)
	if err != nil {
		t.Fatal(err)
	}
	tag := wire.NewEvent(wire.Raise{
		ID: id, Tenant: tenant, Agent: "helper", Origin: runs.OriginAPI, At: at,
		Text: id, Context: map[string]string{runs.MetaThread: th.ID, runs.MetaProject: project},
	})
	if err := p.Runs.Record(id, tag, 1); err != nil {
		t.Fatal(err)
	}
	outcome, _ := json.Marshal(runs.Outcome{Kind: "update", Summary: "Reviewed.", NextAction: text, NextActions: proposed})
	p.Runs.Observe(event.Envelope{Tenant: tenant, Run: id, Type: event.TypeAction, Time: at, Data: event.Action{Name: platform.ToolOutcome, Data: outcome}})
	p.Runs.End(tenant, id, runs.Completed, "Reviewed.", "", at.Add(time.Second))
	return th.ID
}

// assignment files work in a project and moves it through states, as the
// assignment routes would.
func assignment(t *testing.T, p *platform.Platform, id, project, goal string, states ...operations.WorkState) {
	t.Helper()
	a := operations.Assignment{ID: id, Agent: "helper", Project: project, Owner: "ada", Goal: goal, DoneWhen: "It is done.", State: operations.Requested}
	for version, state := range append([]operations.WorkState{operations.Requested}, states...) {
		a.State = state
		if state == operations.Blocked {
			a.Blocker = "the venue has not answered"
		}
		var err error
		if a, err = p.Operations.SetAssignment(tenant, a, version, "ada", time.Now()); err != nil {
			t.Fatalf("%s to %s: %v", id, state, err)
		}
	}
}

// project_changes opens with the work open in the project's subtree now:
// the assignments not settled, and the next actions nobody has started, one
// row each, and nothing of a private conversation or another project.
func TestProjectChangesOpensWithTheOpenWork(t *testing.T) {
	p := start(t, call.Limits{})
	project(t, p, "Field")
	project(t, p, "Other")
	nextAction(t, p, "Field", "venue", threads.Shared, "Book the venue for the launch.")
	nextAction(t, p, "Field", "bonus", threads.Private, "Ask about the bonus.")
	nextAction(t, p, "Other", "lease", threads.Shared, "Renew the lease.")
	nextAction(t, p, "Field", "press", threads.Shared, "Send the press kit.")

	// The press kit is started: its assignment holds it, so it is listed
	// once, as that assignment.
	items, err := p.ProjectActions(admin, "Field", "")
	if err != nil {
		t.Fatal(err)
	}
	press := ""
	for _, item := range items.Items {
		if item.Text == "Send the press kit." {
			press = item.ID
		}
	}
	if press == "" {
		t.Fatalf("the press kit is no action item: %+v", items)
	}
	assignment(t, p, press, "Field", "Send the press kit.", operations.Accepted)
	assignment(t, p, "plan", "Field", "Draft the launch plan.")
	assignment(t, p, "caterer", "Field", "Confirm the caterer.", operations.Accepted, operations.Blocked)
	assignment(t, p, "shipped", "Field", "Ship the invitations.", operations.Accepted, operations.Result)
	assignment(t, p, "dropped", "Field", "Print the posters.", operations.Cancelled)
	assignment(t, p, "renewal", "Other", "Renew the contract.")

	asking, _ := turn(t, p, "api-f1", "Field")
	out, err := use(t, p, as(asking, platform.BuiltinAnalyst), platform.ToolProjectChanges, map[string]any{"days": "1"})
	if err != nil {
		t.Fatal(err)
	}
	open, runsAt := strings.Index(out, "\nOpen work:\n"), strings.Index(out, "\nRuns:\n")
	if open < 0 || runsAt < open {
		t.Fatalf("the changes do not open with the open work:\n%s", out)
	}
	section := out[open:runsAt]
	for _, want := range []string{
		"Field: \"Draft the launch plan.\", assignment requested, helper, owned by ada\n",
		"Field: \"Send the press kit.\", assignment accepted, helper, owned by ada\n",
		"Field: \"Confirm the caterer.\", assignment blocked, helper, owned by ada, blocked on the venue has not answered\n",
		"Field #general: \"Book the venue for the launch.\", the next action in \"venue\", not started\n",
	} {
		if !strings.Contains(section, want) {
			t.Errorf("the open work leaves out %q:\n%s", want, section)
		}
	}
	if n := strings.Count(section, "press kit"); n != 1 {
		t.Errorf("the started next action is listed %d times:\n%s", n, section)
	}
	for _, never := range []string{"bonus", "lease", "Renew", "invitations", "posters"} {
		if strings.Contains(section, never) {
			t.Errorf("the open work carries %q:\n%s", never, section)
		}
	}
}

// The further follow-ups an outcome proposes are action items too, after its
// next action and marked proposed, each once; one is started by its id, and
// the run's next action stays the one started without an id.
func TestProposedNextActionsAreActionItems(t *testing.T) {
	p := start(t, call.Limits{})
	project(t, p, "Field")
	nextAction(t, p, "Field", "venue", threads.Shared, "Book the venue.", "Send the invitations.", "Book the venue.", "Order the badges.")
	items, err := p.ProjectActions(admin, "Field", "")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	badges := ""
	for _, item := range items.Items {
		got = append(got, fmt.Sprintf("%s %v", item.Text, item.Proposed))
		if item.Text == "Order the badges." {
			badges = item.ID
		}
	}
	if strings.Join(got, "; ") != "Book the venue. false; Send the invitations. true; Order the badges. true" {
		t.Fatalf("the action items = %v", got)
	}
	started, err := p.StartProjectAction(t.Context(), admin, "Field", "venue", badges, "helper")
	if err != nil || started.ID != badges || started.Text != "Order the badges." {
		t.Fatalf("starting the badges = %+v, %v", started, err)
	}
	if _, err := p.StartProjectAction(t.Context(), admin, "Field", "venue", "project-action-nope", "helper"); err == nil {
		t.Fatal("an item the run never recorded was started")
	}
}

func TestProjectChangesSectionRespectsAssignmentAudience(t *testing.T) {
	p := start(t, call.Limits{})
	project(t, p, "Field")
	project(t, p, "Other")
	for _, tc := range []struct {
		name, project string
		visibility    threads.Visibility
	}{
		{"visible", "Field", threads.Shared}, {"private", "Field", threads.Private}, {"elsewhere", "Other", threads.Shared}, {"missing", "", threads.Shared},
	} {
		id := "missing-thread"
		if tc.project != "" {
			id = nextAction(t, p, tc.project, tc.name, tc.visibility, "action "+tc.name)
		}
		a := operations.Assignment{ID: tc.name, Project: "Field", Thread: id, Agent: "helper", Owner: "ada", Goal: "goal " + tc.name, DoneWhen: "Done", State: operations.Requested}
		if _, err := p.Operations.SetAssignment(tenant, a, 0, "ada", time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	asking, _ := turn(t, p, "api-filter", "Field")
	read := func(section any) (string, error) {
		return use(t, p, as(asking, platform.BuiltinAnalyst), platform.ToolProjectChanges, map[string]any{"section": section})
	}
	out, err := read("open_work")
	if err != nil || !strings.Contains(out, "goal visible") || !strings.Contains(out, "action visible") {
		t.Fatalf("open work: %v %s", err, out)
	}
	for _, excluded := range []string{"goal private", "goal missing", "goal elsewhere", "action private", "action elsewhere", "\nRuns:", "\nNotes kept:"} {
		if strings.Contains(out, excluded) {
			t.Errorf("unexpected %q in %s", excluded, out)
		}
	}
	if out, err := read("runs"); err != nil || !strings.Contains(out, "\nRuns:") || strings.Contains(out, "goal visible") {
		t.Fatalf("runs: %v %s", err, out)
	}
	for _, bad := range []any{"other", 42, ""} {
		if _, err := read(bad); err == nil {
			t.Errorf("accepted section %v", bad)
		}
	}
}
