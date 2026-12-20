package platform_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/urmzd/humagen/internal/platform"
	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/call"
	"github.com/urmzd/humagen/pkg/join"
	"github.com/urmzd/humagen/pkg/projects"
	"github.com/urmzd/humagen/pkg/runs"
	"github.com/urmzd/humagen/pkg/threads"
)

// posted posts text in a session as who, and waits for whatever it started
// to end, so the next message is no follow-up.
func postedIn(t *testing.T, p *platform.Platform, id, text string, postOnly bool) platform.Posted {
	t.Helper()
	got, err := p.PostMessage(t.Context(), admin, id, platform.MessageInput{Text: text, PostOnly: postOnly})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range got.Runs {
		await(t, p, r.ID, runs.Completed)
	}
	return got
}

// Who answers a session's untagged messages is the session's to choose: its
// agent, the agents, or only an agent a message names; a tag always wins.
func TestWhoAnswersASessionsUntaggedMessages(t *testing.T) {
	p := start(t, call.Limits{})
	field(t, p)
	ctx := t.Context()
	root, err := p.StartSession(ctx, admin, platform.SessionInput{Project: "Field", Agent: "lead", Text: "Begin"})
	if err != nil {
		t.Fatal(err)
	}
	await(t, p, sessionRun(t, root).ID, runs.Completed)
	if root.WhoAnswers == nil || root.WhoAnswers.Mode != threads.AnswersAgent || root.WhoAnswers.Chosen || !root.WhoAnswers.Router || root.WhoAnswers.Default != threads.AnswersAgent {
		t.Fatalf("a one-to-one session's default = %+v", root.WhoAnswers)
	}
	if got := postedIn(t, p, root.ID, "what next", false); got.Rule != threads.RuleRouted || len(got.Runs) != 1 || got.Runs[0].Agent != "lead" {
		t.Fatalf("its agent answers: %+v", got)
	}
	if got := postedIn(t, p, root.ID, "just a note", true); got.Rule != threads.RulePostOnly || len(got.Runs) != 0 {
		t.Fatalf("posted only: %+v", got)
	}

	th, err := p.SetWhoAnswers(admin, root.ID, threads.AnswersNamed)
	if err != nil || th.WhoAnswers != threads.AnswersNamed {
		t.Fatalf("SetWhoAnswers = %+v, %v", th, err)
	}
	if got := postedIn(t, p, root.ID, "talking among ourselves", false); got.Rule != threads.RuleNamed || len(got.Runs) != 0 || got.Reason == "" {
		t.Fatalf("only when named, untagged: %+v", got)
	}
	if got := postedIn(t, p, root.ID, "@helper look at this", false); got.Rule != threads.RuleTagged || len(got.Runs) != 1 || got.Runs[0].Agent != "helper" {
		t.Fatalf("only when named, a tag: %+v", got)
	}
	if got := postedIn(t, p, root.ID, "@lead and you", false); len(got.Runs) != 1 || got.Runs[0].Agent != "lead" {
		t.Fatalf("only when named, the session's own agent tagged: %+v", got)
	}

	if _, err := p.SetWhoAnswers(admin, root.ID, threads.AnswersDecide); err != nil {
		t.Fatal(err)
	}
	// The router (join.Words in tests) asks the agents: helper takes "help".
	if got := postedIn(t, p, root.ID, "help with the field report", false); got.Rule != threads.RuleOpen || len(got.Runs) != 1 || got.Runs[0].Agent != "helper" {
		t.Fatalf("agents decide: %+v", got)
	}
	// None takes it: the session's agent answers, and the poster is told.
	if got := postedIn(t, p, root.ID, "zzz qqq", false); got.Rule != threads.RuleOpen || len(got.Runs) != 1 || got.Runs[0].Agent != "lead" || !strings.Contains(got.Reason, "No agent took it") {
		t.Fatalf("agents decide, none takes it: %+v", got)
	}

	if _, err := p.SetWhoAnswers(admin, root.ID, "everyone"); !errors.Is(err, threads.ErrInvalid) {
		t.Fatalf("an unknown mode = %v", err)
	}
	if _, err := p.SetWhoAnswers(viewer, root.ID, threads.AnswersAgent); err == nil {
		t.Fatal("someone who cannot post changed who answers")
	}
	view, err := p.ReadSession(ctx, admin, root.ID, "", "", false)
	if err != nil || view.WhoAnswers.Mode != threads.AnswersDecide || !view.WhoAnswers.Chosen {
		t.Fatalf("the view says = %+v, %v", view.WhoAnswers, err)
	}
}

// Where no router asks the agents, they decide by search, and the poster is
// told so.
func TestAgentsDecideBySearchWithoutARouter(t *testing.T) {
	p := startWith(t, platform.Config{Router: func(string) join.Asker { return nil }})
	field(t, p)
	ctx := t.Context()
	root, err := p.StartSession(ctx, admin, platform.SessionInput{Project: "Field", Agent: "lead", Text: "Begin"})
	if err != nil {
		t.Fatal(err)
	}
	await(t, p, sessionRun(t, root).ID, runs.Completed)
	th, err := p.SetWhoAnswers(admin, root.ID, threads.AnswersDecide)
	if err != nil {
		t.Fatal(err)
	}
	if w := p.WhoAnswersIn(tenant, th); w.Router {
		t.Fatalf("no router, yet %+v", w)
	}
	got := postedIn(t, p, root.ID, "help please", false)
	if got.Rule != threads.RuleOpen || len(got.Runs) != 1 || got.Runs[0].Agent != "helper" || !strings.Contains(got.Reason, "search picked @helper") {
		t.Fatalf("decided by search: %+v", got)
	}
}

// A session is handed to another agent from then on: the handoff is in its
// transcript, past turns keep their agent, the new agent is sent the room,
// and only whoever may change the session hands it off.
func TestASessionIsHandedToAnotherAgent(t *testing.T) {
	p := start(t, call.Limits{})
	field(t, p)
	ctx := t.Context()
	root, err := p.StartSession(ctx, admin, platform.SessionInput{Project: "Field", Agent: "lead", Text: "Begin the inspection"})
	if err != nil {
		t.Fatal(err)
	}
	first := sessionRun(t, root)
	await(t, p, first.ID, runs.Completed)

	for _, bad := range []string{"", "lead", "*", "nobody-here"} {
		if _, err := p.HandOff(ctx, admin, root.ID, bad); !errors.Is(err, threads.ErrInvalid) && !errors.Is(err, projects.ErrInvalid) {
			t.Fatalf("handing off to %q = %v", bad, err)
		}
	}
	if _, err := p.Threads.Join(tenant, root.ID, []threads.Participant{{Kind: threads.Person, Name: grace.Subject}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := p.HandOff(ctx, grace, root.ID, "helper"); !errors.Is(err, projects.ErrForbidden) {
		t.Fatalf("handed off by someone who did not start it = %v", err)
	}

	view, err := p.HandOff(ctx, admin, root.ID, "@helper")
	if err != nil {
		t.Fatal(err)
	}
	if view.Agent != "helper" || view.Thread.Session.Agent != "lead" || view.Thread.Handoffs != 1 {
		t.Fatalf("handed off: agent %q, thread %+v", view.Agent, view.Thread)
	}
	var handoff *threads.Message
	for _, m := range view.Messages {
		if m.Message != nil && m.Message.Handoff != nil {
			handoff = m.Message
		}
	}
	if handoff == nil || handoff.Handoff.From != "lead" || handoff.Handoff.To != "helper" || handoff.By != admin.Subject {
		t.Fatalf("the transcript's handoff = %+v", handoff)
	}
	if c := view.Coordinator; c == nil || c.Agent != "helper" || c.Previous != "lead" {
		t.Fatalf("the coordinator after the handoff = %+v", c)
	}

	// Its agent answers still, the new one, sent the conversation.
	got := postedIn(t, p, root.ID, "carry on", false)
	if len(got.Runs) != 1 || got.Runs[0].Agent != "helper" {
		t.Fatalf("after the handoff: %+v", got)
	}
	answer, err := p.Runs.Get(tenant, got.Runs[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if bound, err := p.Sessions.Runs(ctx, tenant, root.ID, 50); err != nil || slicesContain(bound, answer.ID) {
		t.Fatalf("the new agent's run took the first agent's transcript: %v, %v", bound, err)
	}
	past, err := p.Runs.Get(tenant, first.ID)
	if err != nil || past.Agent != "lead" {
		t.Fatalf("a past turn changed agent: %+v, %v", past, err)
	}
	if _, err := p.Threads.Update(tenant, root.ID, view.Thread.Version, time.Now(), func(th *threads.Thread) error {
		th.Default, th.Agents = "lead", []string{"lead"}
		return nil
	}); !errors.Is(err, threads.ErrInvalid) {
		t.Fatalf("a session's agent changed without a handoff = %v", err)
	}
}

// Who a session was handed from is the server's to say, from the whole
// transcript: a page of it that does not reach back to the newest handoff, or
// an older part of it read around a linked message whose handoff is not the
// newest, says the same agent Hand Back returns it to.
func TestASessionsPreviousCoordinatorHoldsOnEveryPage(t *testing.T) {
	p := start(t, call.Limits{})
	field(t, p)
	ctx := t.Context()
	root, err := p.StartSession(ctx, admin, platform.SessionInput{Project: "Field", Agent: "lead", Text: "Begin the inspection"})
	if err != nil {
		t.Fatal(err)
	}
	await(t, p, sessionRun(t, root).ID, runs.Completed)
	if root.Coordinator == nil || root.Coordinator.Previous != "" {
		t.Fatalf("a session never handed off names who it came from: %+v", root.Coordinator)
	}
	first, err := p.HandOff(ctx, admin, root.ID, "helper")
	if err != nil {
		t.Fatal(err)
	}
	var older string
	for _, m := range first.Messages {
		if m.Message != nil && m.Message.Handoff != nil {
			older = m.ID
		}
	}
	if older == "" {
		t.Fatal("the first handoff is not in the transcript")
	}
	if _, err := p.HandOff(ctx, admin, root.ID, "lead"); err != nil {
		t.Fatal(err)
	}
	// Handed back to lead from helper, then a page's worth of notes after it.
	for i := range platform.MaxTurnPage + 1 {
		if _, _, err := p.Threads.Post(tenant, root.ID, threads.Message{By: admin.Subject, Name: "Ada", Text: fmt.Sprintf("note %d", i)}, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	newest, err := p.ReadSession(ctx, admin, root.ID, "", "", false)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range newest.Messages {
		if m.Message != nil && m.Message.Handoff != nil {
			t.Fatalf("the newest page reaches back to a handoff: %+v", m.Message.Handoff)
		}
	}
	if c := newest.Coordinator; c == nil || c.Agent != "lead" || c.Previous != "helper" {
		t.Fatalf("the newest page's coordinator = %+v", c)
	}
	around, err := p.ReadSession(ctx, admin, root.ID, "", "", false, older)
	if err != nil {
		t.Fatal(err)
	}
	var shown []threads.Handoff
	for _, m := range around.Messages {
		if m.Message != nil && m.Message.Handoff != nil {
			shown = append(shown, *m.Message.Handoff)
		}
	}
	if len(shown) == 0 || shown[0].From != "lead" || shown[0].To != "helper" {
		t.Fatalf("the page around the first handoff holds %+v", shown)
	}
	if c := around.Coordinator; c == nil || c.Agent != "lead" || c.Previous != "helper" {
		t.Fatalf("the coordinator on a page around an older handoff = %+v", c)
	}
	// A page before the newest says the same.
	before, err := p.ReadSession(ctx, admin, root.ID, "", newest.Next, false)
	if err != nil {
		t.Fatal(err)
	}
	if c := before.Coordinator; c == nil || c.Previous != "helper" {
		t.Fatalf("an earlier page's coordinator = %+v", c)
	}
}

// A session is never handed to a platform role, which takes no messages of
// its own: not the approval agent, the housekeeper or skill-runner. The
// platform's reviewers are no roles, and a workspace's own agent that held a
// role's name first is not one either.
func TestASessionIsNeverHandedToAPlatformRole(t *testing.T) {
	p := startWith(t, platform.Config{TestBuiltinProvider: "offline", TestBuiltinModel: "offline"})
	field(t, p)
	ctx := t.Context()
	if err := p.EnsureBuiltins(ctx, tenant); err != nil {
		t.Fatal(err)
	}
	if _, err := p.InstallPackage(ctx, installer, "humagen/review"); err != nil {
		t.Fatal(err)
	}
	root, err := p.StartSession(ctx, admin, platform.SessionInput{Project: "Field", Agent: "lead", Text: "Begin"})
	if err != nil {
		t.Fatal(err)
	}
	await(t, p, sessionRun(t, root).ID, runs.Completed)
	for _, role := range []string{platform.BuiltinApprover, platform.BuiltinHousekeeper, platform.BuiltinSkillRunner} {
		_, err := p.HandOff(ctx, admin, root.ID, "@"+role)
		if !errors.Is(err, threads.ErrInvalid) || !strings.Contains(err.Error(), "platform role") {
			t.Fatalf("handing off to @%s = %v", role, err)
		}
	}
	view, err := p.ReadSession(ctx, admin, root.ID, "", "", false)
	if err != nil || view.Agent != "lead" || view.Thread.Handoffs != 0 {
		t.Fatalf("a refused handoff changed the session: %+v, %v", view.Thread, err)
	}
	if view, err := p.HandOff(ctx, admin, root.ID, platform.BuiltinArchitectReviewer); err != nil || view.Agent != platform.BuiltinArchitectReviewer {
		t.Fatalf("handing off to a reviewer = %+v, %v", view.Agent, err)
	}
}

// A workspace that named its own agent housekeeper before the platform had
// one keeps it, and may hand a session to it as to any agent.
func TestAWorkspacesOwnHousekeeperTakesAHandoff(t *testing.T) {
	p := startWith(t, platform.Config{TestBuiltinProvider: "offline", TestBuiltinModel: "offline"})
	field(t, p)
	ctx := t.Context()
	own := wire.AgentSpec{Name: platform.BuiltinHousekeeper, Model: "offline", Provider: "offline", SystemPrompt: "Keep the house."}
	if _, err := p.Agents.Create(ctx, tenant, own, "test"); err != nil {
		t.Fatal(err)
	}
	if err := p.EnsureBuiltins(ctx, tenant); err != nil {
		t.Fatal(err)
	}
	root, err := p.StartSession(ctx, admin, platform.SessionInput{Project: "Field", Agent: "lead", Text: "Begin"})
	if err != nil {
		t.Fatal(err)
	}
	await(t, p, sessionRun(t, root).ID, runs.Completed)
	if view, err := p.HandOff(ctx, admin, root.ID, platform.BuiltinHousekeeper); err != nil || view.Agent != platform.BuiltinHousekeeper {
		t.Fatalf("handing off to the workspace's own housekeeper = %+v, %v", view.Agent, err)
	}
}

func slicesContain(ids []string, id string) bool {
	for _, x := range ids {
		if x == id {
			return true
		}
	}
	return false
}

// A message nothing answers because only a named agent answers says so on
// itself, and a second person joining keeps the agent answering.
func TestAnUnnamedMessageSaysNothingAnsweredIt(t *testing.T) {
	p := start(t, call.Limits{})
	field(t, p)
	ctx := t.Context()
	root, err := p.StartSession(ctx, admin, platform.SessionInput{Project: "Field", Agent: "lead", Text: "Begin"})
	if err != nil {
		t.Fatal(err)
	}
	await(t, p, sessionRun(t, root).ID, runs.Completed)
	if _, err := p.Threads.Join(tenant, root.ID, []threads.Participant{{Kind: threads.Person, Name: grace.Subject}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if got := postedIn(t, p, root.ID, "still the agent", false); len(got.Runs) != 1 || got.Message.Unanswered != "" {
		t.Fatalf("a second person joining turned the agent off: %+v", got)
	}
	if _, err := p.SetWhoAnswers(admin, root.ID, threads.AnswersNamed); err != nil {
		t.Fatal(err)
	}
	got := postedIn(t, p, root.ID, "between us", false)
	kept, err := p.Threads.Message(tenant, root.ID, got.Message.ID)
	if err != nil || kept.Unanswered != threads.RuleNamed || len(got.Runs) != 0 {
		t.Fatalf("an unnamed message: %+v, %+v, %v", got, kept, err)
	}
	if got := postedIn(t, p, root.ID, "@helper you, though", false); got.Message.Unanswered != "" {
		t.Fatalf("a tagged message marked: %+v", got.Message)
	}
}

// Who may change who answers: a person, never a credential; anyone who posts
// for only when named; whoever may change the session for the agents
// deciding, which spends on every message. Each change is in the transcript.
func TestWhoMayChangeWhoAnswersAndItIsRecorded(t *testing.T) {
	p := start(t, call.Limits{})
	field(t, p)
	ctx := t.Context()
	root, err := p.StartSession(ctx, admin, platform.SessionInput{Project: "Field", Agent: "lead", Text: "Begin"})
	if err != nil {
		t.Fatal(err)
	}
	await(t, p, sessionRun(t, root).ID, runs.Completed)
	if _, err := p.Threads.Join(tenant, root.ID, []threads.Participant{{Kind: threads.Person, Name: grace.Subject}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	machine := admin
	machine.Kind = auth.Machine
	if _, err := p.SetWhoAnswers(machine, root.ID, threads.AnswersNamed); err == nil {
		t.Fatal("a credential changed who answers")
	}
	if _, err := p.SetWhoAnswers(grace, root.ID, threads.AnswersDecide); !errors.Is(err, projects.ErrForbidden) {
		t.Fatalf("a participant who did not start it let the agents decide: %v", err)
	}
	if _, err := p.SetWhoAnswers(grace, root.ID, threads.AnswersNamed); err != nil {
		t.Fatalf("a participant chose only when named: %v", err)
	}
	view, err := p.ReadSession(ctx, admin, root.ID, "", "", false)
	if err != nil {
		t.Fatal(err)
	}
	var line *threads.Message
	for _, m := range view.Messages {
		if m.Message != nil && m.Message.WhoAnswers != nil {
			line = m.Message
		}
	}
	if line == nil || line.By != grace.Subject || line.WhoAnswers.To != threads.AnswersNamed {
		t.Fatalf("the transcript's line: %+v", line)
	}
}

// Only a session's who answers is chosen, and not a GitHub session's; a
// child session is not handed off, and a session nobody started is handed
// off only by an owner of its project.
func TestWhereWhoAnswersAndHandoffsApply(t *testing.T) {
	p := start(t, call.Limits{})
	field(t, p)
	ctx := t.Context()
	thread, err := p.StartThread(ctx, admin, platform.ThreadInput{Project: "Field", Visibility: threads.Private, Text: "@lead hello"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.SetWhoAnswers(admin, thread.Thread.ID, threads.AnswersNamed); !errors.Is(err, threads.ErrInvalid) {
		t.Fatalf("a thread that is no session: %v", err)
	}
	const gh = "s_0000000000000000000000000000abcd"
	if _, err := p.Threads.Create(tenant, threads.Thread{ID: gh, Project: "Field", Channel: "general", Visibility: threads.Shared, CreatedBy: admin.Subject, Default: "lead", Agents: []string{"lead"}, Session: &threads.SessionIdentity{Agent: "lead", Parent: "github://acme/site/pull/1"}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := p.SetWhoAnswers(admin, gh, threads.AnswersNamed); !errors.Is(err, threads.ErrInvalid) {
		t.Fatalf("a GitHub session: %v", err)
	}
	ghTh, _ := p.Threads.Get(tenant, gh)
	if p.WhoAnswersIn(tenant, ghTh) != nil {
		t.Fatal("a GitHub session offers who answers")
	}

	root, err := p.StartSession(ctx, admin, platform.SessionInput{Project: "Field", Agent: "lead", Text: "Begin"})
	if err != nil {
		t.Fatal(err)
	}
	await(t, p, sessionRun(t, root).ID, runs.Completed)
	child, err := p.StartSession(ctx, admin, platform.SessionInput{Parent: root.ID, Agent: "lead", Text: "A part"})
	if err != nil {
		t.Fatal(err)
	}
	await(t, p, sessionRun(t, child).ID, runs.Completed)
	if _, err := p.HandOff(ctx, admin, child.ID, "helper"); !errors.Is(err, threads.ErrInvalid) {
		t.Fatalf("a child session handed off: %v", err)
	}

	const nobody = "s_0000000000000000000000000000abce"
	if _, err := p.Threads.Create(tenant, threads.Thread{ID: nobody, Project: "Field", Channel: "general", Visibility: threads.Shared, Default: "lead", Agents: []string{"lead"}, Session: &threads.SessionIdentity{Agent: "lead", Parent: threads.ConsolePlace + "nobody"}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := p.HandOff(ctx, grace, nobody, "helper"); err == nil {
		t.Fatal("someone who owns nothing handed off a session nobody started")
	}
}

// Whether a session was handed off is the platform's to say: a caller that
// writes the mark into a run's context is ignored, and the run keeps the
// session's transcript.
func TestACallerCannotMarkARunHandedOff(t *testing.T) {
	p := start(t, call.Limits{})
	field(t, p)
	ctx := t.Context()
	root, err := p.StartSession(ctx, admin, platform.SessionInput{Project: "Field", Agent: "lead", Text: "Begin"})
	if err != nil {
		t.Fatal(err)
	}
	await(t, p, sessionRun(t, root).ID, runs.Completed)
	run, err := p.Invoke(ctx, wire.NewEvent(wire.Raise{ID: "marked-1", Tenant: tenant, Agent: "lead", Origin: "api", Text: "go on",
		Context: map[string]string{runs.MetaThread: root.ID, runs.MetaProject: "Field", wire.MetaHandedOff: "true"}}))
	if err != nil {
		t.Fatal(err)
	}
	await(t, p, run.ID, runs.Completed)
	bound, err := p.Sessions.Runs(ctx, tenant, root.ID, 50)
	if err != nil || !slicesContain(bound, run.ID) {
		t.Fatalf("a caller's mark kept the run out of the session's transcript: %v, %v", bound, err)
	}
}

// A run admitted again without the context it was first started with, as a
// recovery does, still keeps out of the first agent's transcript once the
// session was handed off: admission reads the stored session.
func TestARunReadmittedAfterAHandoffKeepsOutOfTheTranscript(t *testing.T) {
	p := start(t, call.Limits{})
	field(t, p)
	ctx := t.Context()
	root, err := p.StartSession(ctx, admin, platform.SessionInput{Project: "Field", Agent: "lead", Text: "Begin"})
	if err != nil {
		t.Fatal(err)
	}
	await(t, p, sessionRun(t, root).ID, runs.Completed)
	if _, err := p.HandOff(ctx, admin, root.ID, "helper"); err != nil {
		t.Fatal(err)
	}
	run, err := p.Invoke(ctx, wire.NewEvent(wire.Raise{ID: "readmitted-1", Tenant: tenant, Agent: "lead", Origin: "api", Text: "again",
		Context: map[string]string{runs.MetaThread: root.ID, runs.MetaProject: "Field"}}))
	if err != nil {
		t.Fatal(err)
	}
	await(t, p, run.ID, runs.Completed)
	bound, err := p.Sessions.Runs(ctx, tenant, root.ID, 50)
	if err != nil || slicesContain(bound, run.ID) {
		t.Fatalf("a run admitted without its context took the first agent's transcript: %v, %v", bound, err)
	}
}
