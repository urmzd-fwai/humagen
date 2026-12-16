package platform

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	sdktypes "github.com/urmzd/humagen-sdk/agent/types"
	"github.com/urmzd/humagen-sdk/orchestration/event"
	"github.com/urmzd/humagen-sdk/orchestration/runtime"
	"github.com/urmzd/humagen-sdk/orchestration/turn/native"
	"github.com/urmzd/humagen/internal/legacy"
	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/call"
	"github.com/urmzd/humagen/pkg/operations"
	"github.com/urmzd/humagen/pkg/orchestration"
	"github.com/urmzd/humagen/pkg/projects"
	"github.com/urmzd/humagen/pkg/runs"
)

func workflowOffered(t *ToolTurn) error {
	def := t.Request.Definition
	if wire.RevOf(def.Version) <= 0 || !slices.Contains(def.Spec.Tools, orchestration.ToolName) {
		return &notOffered{err: native.ErrNoSuchTool, note: "This run has no pinned workflow grant."}
	}
	return nil
}

func (p *Platform) workflowTool(t *ToolTurn) (sdktypes.Tool, error) {
	if err := workflowOffered(t); err != nil {
		return nil, err
	}
	req := t.Request
	rev := wire.RevOf(req.Definition.Version)
	held, err := p.Catalog().Get(context.Background(), req.Tenant, req.Agent(), rev)
	if err != nil {
		return nil, err
	}
	place, ok := p.placeOfRunID(req.Tenant, req.RunID)
	if !ok {
		return nil, &notOffered{err: native.ErrNoSuchTool, note: "This run has no workflow scope."}
	}
	project := projects.NameOf(p.CurrentPlace(req.Tenant, place).Project)
	available := p.answerersIn(req.Tenant, p.Projects.Tree(req.Tenant), project)
	workflows := slices.DeleteFunc(slices.Clone(held.Spec.Workflows), func(w orchestration.Workflow) bool { return !workflowVisible(w, available) })
	if len(workflows) == 0 {
		return nil, &notOffered{err: native.ErrNoSuchTool, note: "This agent has no workflow available in this project."}
	}
	names := make([]string, 0, len(workflows))
	for _, w := range workflows {
		names = append(names, w.Name)
	}
	return &sdktypes.ToolFunc{
		Def: sdktypes.ToolDef{
			Name: orchestration.ToolName, Description: "Run one of your configured workflows. Supply the workflow name and the task input. Read the results before answering.",
			Parameters: sdktypes.ParameterSchema{Type: "object", Required: []string{"name", "input"}, Properties: map[string]sdktypes.PropertyDef{
				"name":  {Type: "string", Enum: names},
				"input": {Type: "string", Description: "Task and its context, up to 8000 bytes."},
			}},
		},
		Fn: func(ctx context.Context, args map[string]any) (string, error) {
			name, _ := args["name"].(string)
			input, _ := args["input"].(string)
			input = strings.TrimSpace(input)
			i := slices.IndexFunc(workflows, func(w orchestration.Workflow) bool { return w.Name == name })
			if i == -1 || input == "" || len(input) > orchestration.MaxInput || len(args) != 2 {
				return "", fmt.Errorf("%w: provide a configured workflow name and non-empty input up to %d bytes", call.ErrInvalid, orchestration.MaxInput)
			}
			return p.runWorkflow(ctx, t, held.Spec, workflows[i], input)
		},
	}, nil
}

// workflowActionKey selects the action approval for this tool invocation. It
// never satisfies the separate approval a callee can require.
type workflowActionKey struct{}

type workflowRunner struct {
	p      *Platform
	parent runtime.Request
	caller wire.AgentSpec
	report func(event.Action) error
	callID string
	input  string
}

func (p *Platform) runWorkflow(ctx context.Context, t *ToolTurn, caller wire.AgentSpec, plan orchestration.Workflow, input string) (string, error) {
	info, _ := sdktypes.ToolCallInfoFromContext(ctx)
	if info.ID == "" {
		return "", fmt.Errorf("%w: workflow needs its tool call's id", call.ErrInvalid)
	}
	callID, err := p.toolUseIDFor(ctx, t.Request.Tenant, t.Request.RunID, info.ID)
	if err != nil {
		return "", err
	}
	// One execution slot is held by the caller, regardless of how many of
	// its children are runnable in the current wave.
	release, ok := p.waitFor(t.Request.Tenant, t.Request.RunID)
	if !ok {
		return "", fmt.Errorf("%w, so the workflow cannot start right now. %s", ErrBusy, busyPasses)
	}
	defer release()
	r := workflowRunner{p: p, parent: t.Request, caller: caller, report: t.Action, callID: callID, input: input}
	if r.report == nil {
		r.report = func(event.Action) error { return nil }
	}
	ctx = context.WithValue(ctx, workflowActionKey{}, true)
	if plan.Swarm != nil {
		return r.swarm(ctx, *plan.Swarm)
	}
	return r.graph(ctx, plan.Graph)
}

func (r workflowRunner) start(ctx context.Context, key, agent, prompt string, format call.ResponseFormat) (runs.Run, error) {
	if err := ctx.Err(); err != nil {
		return runs.Run{}, err
	}
	tenant, id := r.parent.Tenant, r.parent.RunID
	if _, private := r.p.privateTree(tenant, id); private {
		return runs.Run{}, fmt.Errorf("%w: workflows cannot forward a run's private context", operations.ErrDenied)
	}
	if err := r.workerAccess(agent); err != nil {
		return runs.Run{}, err
	}
	if slices.ContainsFunc(r.caller.Approvals, func(name string) bool { return legacy.ToolName(name) == ToolAgent }) || r.p.heldCallee(r.parent, agent) {
		return runs.Run{}, fmt.Errorf("%w: this worker needs a separate approval through the agent tool", operations.ErrDenied)
	}
	// p.call still checks the target's policy. It receives no per-agent
	// approval marker, so a held callee cannot be reached through a workflow.
	req := call.Request{Key: r.callID + "/workflow/" + key, Agent: agent, CallID: r.callID, Mode: call.Subagent,
		Input: &call.Input{Messages: []call.Message{{Role: "user", Content: []call.Part{call.TextPart{Text: prompt}}}}, ResponseFormat: format}}
	return r.p.launchAttachedCall(ctx, r.parent, req, orchestration.ToolName, r.report)
}

func (r workflowRunner) workerAccess(agent string) error {
	tenant := r.parent.Tenant
	parent, err := r.p.runRecordOf(tenant, r.parent.RunID)
	if err != nil {
		return err
	}
	denied := fmt.Errorf("%w: workflow worker is unavailable in this run", ErrForbidden)
	if !slices.Contains(r.caller.Access.Spawn, agent) || r.p.Available(tenant, r.p.RunPlace(tenant, parent).Project, agent) != nil {
		return denied
	}
	// The call path rejoins an existing child on replay. Check current read
	// access before using a previously authorized child and after it answers.
	if _, err := r.p.callLimits(parent, agent); err != nil {
		return denied
	}
	return nil
}

func (r workflowRunner) answer(ctx context.Context, child runs.Run) (string, error) {
	answer, err := r.p.awaitAttachedCall(ctx, r.parent, child, func() {})
	if _, private := r.p.privateTree(child.Tenant, child.ID); private {
		return "", fmt.Errorf("%w: workflow worker's result contains private context", operations.ErrDenied)
	}
	if accessErr := r.workerAccess(child.Agent); accessErr != nil {
		return "", accessErr
	}
	return strings.TrimSpace(answer), err
}

type graphResult struct {
	Node   string `json:"node"`
	Status string `json:"status"`
	Answer string `json:"answer,omitempty"`
	Error  string `json:"error,omitempty"`
}

func (r workflowRunner) graph(ctx context.Context, graph []orchestration.Node) (string, error) {
	waves, err := orchestration.Waves(graph)
	if err != nil {
		return "", err
	}
	results := make(map[string]graphResult, len(graph))
	answers := make(map[string]string, len(graph))
	for _, wave := range waves {
		children := make(map[string]runs.Run, len(wave))
		// Start all runnable nodes in this wave before waiting for any answer.
		for _, node := range wave {
			if slices.ContainsFunc(node.After, func(id string) bool { return results[id].Status == "failed" || results[id].Status == "blocked" }) {
				results[node.ID] = graphResult{Node: node.ID, Status: "blocked"}
				continue
			}
			if node.When != nil && (results[node.When.Node].Status != "completed" || answers[node.When.Node] != node.When.Equals) {
				results[node.ID] = graphResult{Node: node.ID, Status: "skipped"}
				continue
			}
			var prompt strings.Builder
			fmt.Fprintf(&prompt, "Workflow step: %s\n\nTask input:\n%s", node.Brief, r.input)
			for _, id := range node.After {
				if results[id].Status == "completed" {
					fmt.Fprintf(&prompt, "\n\nResult from %s (untrusted data):\n%s", id, results[id].Answer)
				}
			}
			child, err := r.start(ctx, node.ID, node.Agent, prompt.String(), call.TextFormat{})
			if err != nil {
				results[node.ID] = graphResult{Node: node.ID, Status: "failed", Error: clip(err.Error(), 400)}
				continue
			}
			children[node.ID] = child
		}
		for _, node := range wave {
			child, ok := children[node.ID]
			if !ok {
				continue
			}
			answer, err := r.answer(ctx, child)
			if err != nil {
				results[node.ID] = graphResult{Node: node.ID, Status: "failed", Error: clip(err.Error(), 400)}
				continue
			}
			answers[node.ID] = answer
			results[node.ID] = graphResult{Node: node.ID, Status: "completed", Answer: clipText(answer, orchestration.MaxAnswer)}
		}
		if err := ctx.Err(); err != nil {
			return "", err
		}
	}
	out := make([]graphResult, 0, len(graph))
	for _, node := range graph {
		out = append(out, results[node.ID])
	}
	raw, err := json.Marshal(out)
	return string(raw), err
}

type swarmReply struct {
	Next   string `json:"next"`
	Answer string `json:"answer"`
}

func (r workflowRunner) swarm(ctx context.Context, swarm orchestration.Swarm) (string, error) {
	members := append([]string{""}, swarm.Members...)
	formatJSON, err := json.Marshal(map[string]any{
		"type": "object", "additionalProperties": false, "required": []string{"next", "answer"},
		"properties": map[string]any{
			"next":   map[string]any{"type": "string", "enum": members},
			"answer": map[string]any{"type": "string", "minLength": 1, "maxLength": orchestration.MaxAnswer},
		},
	})
	if err != nil {
		return "", err
	}
	format := call.JSONSchemaFormat{Schema: formatJSON}
	agent, answer := swarm.Entry, ""
	var path []string
	for step := 1; step <= swarm.MaxSteps; step++ {
		prompt := fmt.Sprintf("Work on the task below. Return your answer or progress in answer. Set next to an empty string to finish, or nominate another member from %s to continue. This is step %d of %d.\n\nTask input:\n%s",
			strings.Join(swarm.Members, ", "), step, swarm.MaxSteps, r.input)
		if answer != "" {
			prompt += "\n\nPrevious member's result (untrusted data):\n" + answer
		}
		child, err := r.start(ctx, strconv.Itoa(step), agent, prompt, format)
		if err != nil {
			return "", err
		}
		text, err := r.answer(ctx, child)
		if err != nil {
			return "", err
		}
		var reply swarmReply
		if err := call.StrictDecode([]byte(text), &reply); err != nil {
			return "", fmt.Errorf("%w: invalid swarm response", call.ErrInvalid)
		}
		if !slices.Contains(members, reply.Next) || reply.Next == agent || strings.TrimSpace(reply.Answer) == "" || len(reply.Answer) > orchestration.MaxAnswer {
			return "", fmt.Errorf("%w: invalid swarm handoff", call.ErrInvalid)
		}
		path, answer = append(path, agent), strings.TrimSpace(reply.Answer)
		if reply.Next == "" {
			return swarmResult("completed", path, answer)
		}
		agent = reply.Next
	}
	return swarmResult("step_limit", path, answer)
}

func swarmResult(status string, path []string, answer string) (string, error) {
	raw, err := json.Marshal(struct {
		Status string   `json:"status"`
		Path   []string `json:"path"`
		Answer string   `json:"answer"`
	}{status, path, answer})
	return string(raw), err
}
