package platform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	sdktypes "github.com/urmzd/humagen-sdk/agent/types"
	"github.com/urmzd/humagen-sdk/orchestration/event"
	"github.com/urmzd/humagen-sdk/orchestration/runtime"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/call"
)

// The agent tool, as a run calls it: one tool call brings in another agent
// for part of the work. The registry declares it (systemtools_agent.go): its
// description, its arguments and who approves a call. Here a run's tool set
// offers that one definition, held to the agents the caller may call,
// and runAgentCall runs each call as a child run of the caller that carries
// the call's id (runs.Run.CallID), so the child's activity nests under the
// call and its answer is the call's result. Stopping the caller stops the
// child, and a call the callee's policy holds waits for a person. A call
// made with background set starts the child and does not wait: it passes the
// same checks, answers that the work was launched, and the child, which no
// longer ends with its caller, answers later.

// agentTool is the agent tool for one run.
func (p *Platform) agentTool(parent runtime.Request, report func(event.Action) error) sdktypes.Tool {
	targets := p.callTargets(parent.Tenant, parent.RunID, parent.Definition.Spec.Name, parent.Definition.Spec.Access.Spawn)
	def, _ := p.SystemTool(ToolAgent)
	description := def.Description
	if len(targets) == 0 {
		description += " No agent accepts calls from you right now, so any call will be refused."
	} else {
		description += " Agents you may call: " + strings.Join(targets, ", ") + "."
	}
	caller := parent.Definition.Spec.Name
	parameters := parametersOf(def.Input)
	parameters.Properties["agent"] = agentProperty(targets)
	return &sdktypes.ToolFunc{
		Def: sdktypes.ToolDef{Name: ToolAgent, Description: description, Parameters: parameters},
		Fn: func(ctx context.Context, args map[string]any) (string, error) {
			raw, err := json.Marshal(args)
			if err != nil {
				return "", err
			}
			info, _ := sdktypes.ToolCallInfoFromContext(ctx)
			if info.ID == "" {
				return "", fmt.Errorf("%w: an agent call needs its tool call's id", call.ErrInvalid)
			}
			id, err := p.toolUseIDFor(ctx, parent.Tenant, parent.RunID, info.ID)
			if err != nil {
				return "", err
			}
			run, err := p.runRecordOf(parent.Tenant, parent.RunID)
			if err != nil {
				return "", err
			}
			message := run.Thread
			if run.Message != "" {
				message = run.Thread + ":" + run.Message
			}
			if callee, _ := args["agent"].(string); callee != "" {
				// A call the callee's policy holds runs only when a person
				// approved this very tool call (agentCallApproval).
				if needed, _, _, _ := p.callApproval(parent.Tenant, caller, callee); needed && p.approvedCallTo(parent.Tenant, parent.RunID, info.ID, callee) {
					ctx = withApprovedCall(ctx, callee)
				}
			}
			def, ok := p.SystemTool(ToolAgent)
			if !ok {
				return "", errors.New("agent calls are not available here")
			}
			ctx = context.WithValue(ctx, agentCallReportKey{}, report)
			ctx = context.WithValue(ctx, specialistCallKey{}, true)
			out, err := def.Call(ctx, SystemCall{Who: p.runPrincipal(run.Tenant, run.Actor), Message: message, Run: parent.RunID, ToolUseID: id}, raw)
			if err != nil {
				return "", err
			}
			if out.IsError {
				return "", errors.New(out.Text)
			}
			return out.Text, nil
		},
	}
}

type agentCallReportKey struct{}

// runAgentCall is the AgentCaller: the agent call c makes, run as a child of
// the run that called, keyed by the call's id so a retried turn joins the
// child it already started, waited on, and answered with the child's answer.
// A refusal (the agent is not one the caller may call, the callee's policy
// says no, the tree is out of depth or budget) is the call's error result,
// for the caller to read. Only a run makes agent calls. A background call
// (AgentCall.Background) is the same call with the child delegated instead
// of attached: nothing waits on it.
func (p *Platform) runAgentCall(ctx context.Context, c SystemCall, a AgentCall) (SystemResult, error) {
	if c.Run == "" || c.ToolUseID == "" {
		return SystemResult{IsError: true, Text: "agent calls are made by a run; to start one, use send_messages"}, nil
	}
	report, _ := ctx.Value(agentCallReportKey{}).(func(event.Action) error)
	if report == nil {
		report = func(event.Action) error { return nil }
	}
	req := call.Request{Key: c.ToolUseID, Agent: a.Agent, Text: a.Brief, Mode: call.Subagent, CallID: c.ToolUseID}
	if a.Followup != "" {
		input, err := p.followupInput(c.Who.Tenant, c.Run, a)
		if err != nil {
			return SystemResult{IsError: true, Text: "followup requires a completed direct child of the named agent"}, nil
		}
		req.Text, req.Input = "", input
	}
	if a.Background {
		// The same call, not waited on: the run it starts outlives this one,
		// and carries the call's id so its answer, which comes after this
		// turn has moved on, says which call it is for.
		req.Mode = call.Delegate
		child, err := p.call(ctx, c.Who.Tenant, c.Run, req, true, nil)
		if err != nil {
			return SystemResult{IsError: true, Text: err.Error()}, nil
		}
		tell(ctx, report, ToolAgent, child, a.Brief)
		out, err := json.Marshal(AgentLaunched{Status: "launched", Agent: a.Agent, Run: child.ID})
		return SystemResult{Text: string(out)}, err
	}
	answer, err := p.waitForCall(ctx, runtime.Request{Tenant: c.Who.Tenant, RunID: c.Run}, req, ToolAgent, report)
	if err != nil {
		return SystemResult{IsError: true, Text: err.Error()}, nil
	}
	return SystemResult{Text: answer}, nil
}

// toolUseIDFor is the API's id for the call the provider named callID in a
// run. The runtime records a call before it runs it, and the journal keeps
// what it records a moment later, so this waits briefly for it.
func (p *Platform) toolUseIDFor(ctx context.Context, tenant, run, callID string) (string, error) {
	deadline := time.Now().Add(toolUseIDWait)
	for {
		if held, err := p.Journal.Events(tenant, []string{run}); err == nil {
			if n, ok := callSeqs(held)[callID]; ok {
				return toolUseID(run, n), nil
			}
		}
		if time.Now().After(deadline) {
			return "", fmt.Errorf("the call %q was not recorded on its run", callID)
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// toolUseIDWait bounds how long a call waits for its run to record it.
const toolUseIDWait = 5 * time.Second

// runPrincipal is who a run acts as when it calls a system tool: the person
// it acts for, with what the workspace's policy grants them, or the agent
// that started it, with nothing granted.
func (p *Platform) runPrincipal(tenant string, actor event.Actor) auth.Principal {
	if actor.User != "" {
		return p.byPolicy(tenant, actor.User)
	}
	return auth.Principal{Tenant: tenant, Subject: actor.ID, Kind: auth.Machine}
}
