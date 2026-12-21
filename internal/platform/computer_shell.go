package platform

import (
	"context"
	"fmt"
	"slices"
	"strings"

	sdktypes "github.com/urmzd/humagen-sdk/agent/types"
	"github.com/urmzd/humagen-sdk/orchestration/event"
	"github.com/urmzd/humagen-sdk/orchestration/isolation"
	"github.com/urmzd/humagen-sdk/orchestration/runtime"
	"github.com/urmzd/humagen-sdk/orchestration/turn/native"
	"github.com/urmzd/humagen/pkg/operations"
	"github.com/urmzd/humagen/pkg/runs"
	"github.com/urmzd/humagen/pkg/threads"
)

const computerAsk = "Run this command on your private computer "

// A computer ID names a target, never a capability. Resolve the owner from
// the recorded turn on both sides of the approval wait. Never substitute the
// turn sandbox if a requested computer is gone.
type computerCommand struct {
	owner, thread, id, command, prompt string
}

func (p *Platform) computerCommand(req runtime.Request, args map[string]any) (computerCommand, bool) {
	id, command := arg(args, "computer"), arg(args, "command")
	if !req.Park || len(args) != 2 || id == "" || len(id) > 128 || strings.TrimSpace(command) == "" || len(command) > MaxPersonCommand || !slices.Contains(req.Definition.Spec.Tools, ToolShell) {
		return computerCommand{}, false
	}
	run, owner, err := p.ownPrivateConversation(req)
	if err != nil || run.Parent != "" || run.Client != "" || run.Schedule != "" || run.Agent != req.Agent() || IsEvaluation(run) || runs.AskedBy(run) != owner || p.foreign(req.Tenant, req.RunID) || p.aloneWith(req, owner) != nil {
		return computerCommand{}, false
	}
	th, err := p.Threads.Get(req.Tenant, run.Thread)
	if err != nil || !threads.Side(th) || th.CreatedBy != owner || th.Session.Agent != run.Agent {
		return computerCommand{}, false
	}
	prompt := fmt.Sprintf("%s%q? The agent can access its files and signed-in browser. Output goes to this private side thread.\n\n%q", computerAsk, id, command)
	if len(prompt) > native.MaxQuestionText {
		return computerCommand{}, false
	}
	return computerCommand{owner: owner, thread: run.Thread, id: id, command: command, prompt: prompt}, true
}

func (p *Platform) computerApproval(call ApprovalCall) (ToolApproval, bool) {
	if _, ok := call.Call.Arguments["computer"]; !ok {
		return ToolApproval{}, false
	}
	target, ok := p.computerCommand(call.Request, call.Call.Arguments)
	if !ok {
		return ToolApproval{}, false
	}
	return ToolApproval{Mode: ApprovalAlways, Approvers: []string{target.owner}, SelfApproval: true, Expires: policyApprovalWait, Prompt: func(ApprovalCall) string { return target.prompt }}, true
}

func (p *Platform) runComputerCommand(ctx context.Context, req runtime.Request, args map[string]any, action func(event.Action) error) (string, error) {
	target, ok := p.computerCommand(req, args)
	if !ok {
		return "", fmt.Errorf("%w: use only command and computer in your own private side thread with a shell-enabled agent", operations.ErrDenied)
	}
	info, _ := sdktypes.ToolCallInfoFromContext(ctx)
	if !approvedExactToolCall(req, info.ID, ToolShell, target.owner, target.prompt) {
		return "", fmt.Errorf("%w: the computer owner must approve this exact command", operations.ErrDenied)
	}
	inst, lifetime, err := p.agentComputer(ctx, req.Tenant, target.owner, target.thread, target.id)
	if err != nil {
		return "", fmt.Errorf("%w: no authorized computer here", operations.ErrDenied)
	}
	if err := p.MarkPrivateContext(req.Tenant, req.RunID); err != nil {
		return "", err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(lifetime, cancel)
	defer stop()
	if err := lifetime.Err(); err != nil {
		return "", err
	}
	// Use only the computer's workload. Do not mount the conversation, run
	// memory, connector credentials or the agent's ordinary working directory.
	out := &tail{max: MaxShellOutput}
	st, err := inst.Exec(ctx, isolation.Command{In: isolation.Workload, Argv: []string{"sh", "-c", target.command}, Env: map[string]string{"HOME": "/tmp/home", "DISPLAY": ":99"}, Timeout: ShellTimeout}, isolation.Stdio{Stdout: out, Stderr: out})
	if err != nil || lifetime.Err() != nil {
		return "", fmt.Errorf("%w: computer command interrupted", ErrSandbox)
	}
	if action != nil {
		_ = action(event.Action{Name: ToolShell, Summary: fmt.Sprintf("Ran a private computer command (exit %d)", st.Code)})
	}
	return fmt.Sprintf("exit %d\n%s", st.Code, out.String()), nil
}
