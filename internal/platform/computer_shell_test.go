package platform_test

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/urmzd/humagen-sdk/agent/agenttest"
	"github.com/urmzd/humagen-sdk/agent/types"
	"github.com/urmzd/humagen-sdk/orchestration/event"
	"github.com/urmzd/humagen-sdk/orchestration/isolation"
	poolleaser "github.com/urmzd/humagen-sdk/orchestration/isolation/isolate"
	"github.com/urmzd/humagen-sdk/orchestration/runtime"
	"github.com/urmzd/humagen-sdk/orchestration/turn/native"
	"github.com/urmzd/humagen-sdk/sandbox/isolate/docker"
	"github.com/urmzd/humagen/pkg/runs"

	"github.com/urmzd/humagen/internal/platform"
	"github.com/urmzd/humagen/pkg/operations"
)

func TestComputerAgentRequiresExactOwnerApprovalInSideThread(t *testing.T) {
	cfg, _ := computerConfig(t)
	c := &cast{
		gates: map[string]chan struct{}{"helper": make(chan struct{})},
		says:  map[string][][]types.Delta{"lead": {say("Shared plan.")}, "helper": {say("Checked.")}},
		tools: map[string][]string{"helper": {platform.ToolShell}},
	}
	p := stage(t, c, cfg)
	ctx := t.Context()
	root := sharedSession(t, p)
	side, err := p.OpenSideThread(ctx, operator, root.ID, platform.SideInput{Agent: "helper", Text: "Check the private fixture"})
	if err != nil {
		t.Fatal(err)
	}
	if len(side.Messages) == 0 || side.Messages[len(side.Messages)-1].Run == nil {
		t.Fatal("missing side thread run")
	}
	run := await(t, p, side.Messages[len(side.Messages)-1].Run.ID, runs.Running)
	pc, err := p.StartComputer(ctx, operator, side.ID, platform.ComputerInput{Agent: true})
	if err != nil {
		t.Fatal(err)
	}
	manual, err := p.StartComputer(ctx, operator, side.ID, platform.ComputerInput{})
	if err != nil {
		t.Fatal(err)
	}
	req := runtime.Request{Tenant: tenant, RunID: run.ID, Park: true, Definition: native.Revision{Spec: native.Spec{Name: run.Agent, Tools: []string{platform.ToolShell}}}}
	tools, err := p.SystemTools()
	if err != nil {
		t.Fatal(err)
	}
	n := slices.IndexFunc(tools, func(d platform.SystemTool) bool { return d.Name == platform.ToolShell })
	if n < 0 || tools[n].Approval.PerCall == nil {
		t.Fatal("no computer approval policy")
	}
	input := map[string]any{"computer": pc.ID, "command": "echo private > proof; cat proof"}
	approve := func() {
		q, ok := tools[n].Approval.PerCall(platform.ApprovalCall{Request: req, Call: types.ToolCallPart{Arguments: input}})
		if !ok || !slices.Equal(q.Approvers, []string{operator.Subject}) {
			t.Fatalf("owner approval = %+v, %t", q, ok)
		}
		prompt := q.Prompt(platform.ApprovalCall{})
		if !strings.Contains(prompt, input["computer"].(string)) || !strings.Contains(prompt, "echo private") {
			t.Fatal(prompt)
		}
		req.Resume = &native.Parked{CallID: "op", Question: event.Question{ID: "approval", Kind: event.QuestionApproval, Prompt: prompt, Approvers: q.Approvers, Tool: &event.QuestionTool{Name: platform.ToolShell, CallID: "op"}}, Answers: map[string]event.Answer{"op": {QuestionID: "approval", Decision: event.DecisionApprove, By: operator.Subject}}}
	}
	ctx, claim := p.Claim(ctx, req)
	defer func() { _ = claim.Release(ctx) }()
	ctx = types.WithToolCallInfo(ctx, types.ToolCallInfo{ID: "op", Name: platform.ToolShell})
	denied := func() {
		t.Helper()
		if out, err := useIn(t, ctx, p, req, platform.ToolShell, input); !errors.Is(err, operations.ErrDenied) {
			t.Fatalf("executed without permission: %s, %v", out, err)
		}
	}
	denied()
	approve()
	input["command"] = "echo private, changed"
	denied()
	input["command"] = "echo private > proof; cat proof"
	input["computer"] = manual.ID
	denied()
	approve()
	denied()
	input["computer"] = pc.ID
	approve()
	req.Resume.Answers["op"] = event.Answer{QuestionID: "approval", Decision: event.DecisionApprove, By: admin.Subject}
	denied()
	approve()
	out, err := useIn(t, ctx, p, req, platform.ToolShell, input)
	if err != nil || out != "exit 0\nprivate\n" {
		t.Fatalf("run on computer: %q %v", out, err)
	}
	record, err := p.Runs.Get(tenant, run.ID)
	if err != nil || !record.UsesPrivateContext() {
		t.Fatal("command did not mark the run private")
	}
	inst, _, err := p.ComputerInstance(ctx, operator, side.ID, pc.ID)
	if err != nil {
		t.Fatal(err)
	}
	file, err := inst.Files().Read(ctx, "proof")
	if err != nil {
		t.Fatalf("command missed live computer: %v", err)
	}
	_ = file.Close()
	if err := p.StopComputer(ctx, operator, side.ID, pc.ID); err != nil {
		t.Fatal(err)
	}
	denied()
}

// Exercise the native turn path, parking and resuming a real shell tool call.
// Only the model and the contained driver are fixtures.
func TestComputerNativeTurnKeepsOutputInTheOwnersSideThread(t *testing.T) {
	cfg, _ := computerConfig(t)
	checkPrivateTurn(t, cfg, "cat value", "private-machine-proof-923", func(inst isolation.Instance, canary string) error {
		return inst.Files().Write(t.Context(), "value", strings.NewReader(canary))
	})
}

// Prepare an authenticated page on the owner's display. The scripted model
// must see it only through an approved shell call to this particular guest.
func TestComputerLiveBrowserTurn(t *testing.T) {
	image := os.Getenv("HUMAGEN_COMPUTER_IMAGE")
	if image == "" {
		t.Skip("set HUMAGEN_COMPUTER_IMAGE on a Docker host with gVisor")
	}
	driver, err := docker.New(docker.Config{Host: "unix:///var/run/docker.sock"})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := poolleaser.New(driver, poolleaser.Config{Image: image})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pool.Close(context.Background()) })
	cfg := platform.Config{Sandbox: isolation.Sandbox{Leaser: pool, Name: "docker"}, SandboxContained: true}
	checkPrivateTurn(t, cfg, "browser snapshot", "Fixture ready", func(inst isolation.Instance, _ string) error {
		smoke, err := os.Open("../../deploy/computer/smoke.py")
		if err != nil {
			return err
		}
		defer smoke.Close()
		st, err := inst.Exec(t.Context(), isolation.Command{In: isolation.Workload, Argv: []string{"python3", "-"}, Timeout: 90 * time.Second}, isolation.Stdio{Stdin: smoke, Stdout: os.Stdout, Stderr: os.Stderr})
		if err == nil && st.Code != 0 {
			t.Fatalf("computer guest smoke exited %d", st.Code)
		}
		return err
	})
}

func checkPrivateTurn(t *testing.T, cfg platform.Config, command, canary string, setup func(isolation.Instance, string) error) {
	t.Helper()
	c := &cast{continues: true, says: map[string][][]types.Delta{
		"lead":   {say("Shared plan."), say("No private input.")},
		"helper": {say("Ready.")},
	}, tools: map[string][]string{"helper": {platform.ToolShell}}}
	p := stage(t, c, cfg)
	ctx := t.Context()
	root := sharedSession(t, p)
	side, err := p.OpenSideThread(ctx, operator, root.ID, platform.SideInput{Agent: "helper", Text: "Check on my computer."})
	if err != nil {
		t.Fatal(err)
	}
	sessionAnswers(t, p, operator, side.ID)
	pc, err := p.StartComputer(ctx, operator, side.ID, platform.ComputerInput{Agent: true})
	if err != nil {
		t.Fatal(err)
	}
	inst, _, err := p.ComputerInstance(ctx, operator, side.ID, pc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := setup(inst, canary); err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	c.scripts["helper"].Responses = append(c.scripts["helper"].Responses, agenttest.ToolCallResponse("read", platform.ToolShell, map[string]any{"computer": pc.ID, "command": command}), say("Checked."))
	c.mu.Unlock()
	msg := post(t, p, operator, side.ID, platform.MessageInput{Text: "Read the value."})
	if len(msg.Runs) != 1 {
		t.Fatalf("got %d runs", len(msg.Runs))
	}
	r := await(t, p, msg.Runs[0].ID, runs.Parked)
	q := r.Question
	if q == nil || q.Tool == nil || q.Tool.Name != platform.ToolShell || !strings.Contains(q.Prompt, pc.ID) || !slices.Equal(q.Approvers, []string{operator.Subject}) {
		t.Fatalf("unexpected approval: %+v", q)
	}
	if _, err := p.AnswerQuestion(ctx, operator, r.ID, q.ID, platform.QuestionAnswer{Action: platform.ActApprove}); err != nil {
		t.Fatal(err)
	}
	done := await(t, p, r.ID, runs.Completed)
	if !done.UsesPrivateContext() || !strings.Contains(strings.Join(c.requests("helper"), "\n"), canary) {
		t.Fatal("the approved command did not reach the private model turn")
	}
	if _, err := p.BringBackResult(ctx, operator, side.ID, platform.BringBackInput{Run: done.ID, Text: done.Answer}); !errors.Is(err, platform.ErrForbidden) {
		t.Fatalf("released the raw private answer: %v", err)
	}
	following := post(t, p, admin, root.ID, platform.MessageInput{Text: "Any changes?"})
	if len(following.Runs) != 1 {
		t.Fatalf("got %d room runs", len(following.Runs))
	}
	await(t, p, following.Runs[0].ID, runs.Completed)
	if sent := strings.Join(c.requests("lead"), "\n"); strings.Contains(sent, canary) || strings.Contains(sent, pc.ID) || strings.Contains(sent, "Checked.") {
		t.Fatal("the room received private activity")
	}
	if _, err := p.BringBackResult(ctx, operator, side.ID, platform.BringBackInput{Run: done.ID, Text: "Owner reviewed the result."}); err != nil {
		t.Fatalf("reviewed summary: %v", err)
	}
}
