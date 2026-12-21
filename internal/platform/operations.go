package platform

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/urmzd/humagen-sdk/orchestration/event"
	"github.com/urmzd/humagen-sdk/orchestration/turn/native"

	sdktypes "github.com/urmzd/humagen-sdk/agent/types"
	"github.com/urmzd/humagen-sdk/orchestration/runtime"
	"github.com/urmzd/humagen/internal/legacy"
	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/audit"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/call"
	"github.com/urmzd/humagen/pkg/operations"
	"github.com/urmzd/humagen/pkg/projects"
	"github.com/urmzd/humagen/pkg/runs"
)

// ActionDecision tightens existing grants. An unspecified rule grants nothing.
func (p *Platform) ActionDecision(tenant, project, agent, person string, c operations.Category) operations.Level {
	return p.actionDecision(tenant, project, []string{agent}, person, c)
}

// actionDecision is ActionDecision held to the rules of every agent named:
// a run a skill was loaded for is held to its own agent's and its caller's
// (actingAgents), so the stricter of the two decides.
func (p *Platform) actionDecision(tenant, project string, agents []string, person string, c operations.Category) operations.Level {
	scopes := []operations.Scope{{Kind: "workspace"}}
	for _, pr := range p.Projects.Tree(tenant).Chain(project) {
		scopes = append(scopes, operations.Scope{Kind: "project", Name: pr.Name})
	}
	for _, agent := range agents {
		scopes = append(scopes, operations.Scope{Kind: "agent", Name: legacy.BuiltinAgent(agent)})
	}
	if person != "" {
		scopes = append(scopes, operations.Scope{Kind: "personal", Name: person})
	}
	level, err := p.Operations.Decision(tenant, scopes, c)
	if err != nil {
		// A policy that cannot be read denies: it may hold a restriction.
		p.log.Error("platform: action policy could not be read; the action is denied", "error", err)
		return operations.Never
	}
	return level
}

// AgentControl reads an agent's control ("" is the workspace's).
func (p *Platform) AgentControl(tenant, agent string) (operations.Control, error) {
	return p.Operations.Control(tenant, legacy.BuiltinAgent(agent))
}
func (p *Platform) SetAgentControl(who auth.Principal, agent string, c operations.Control, version int) (result operations.Control, resultErr error) {
	if agent != "" {
		if _, err := p.Catalog().Get(context.Background(), who.Tenant, agent, 0); err != nil {
			return operations.Control{}, err
		}
		if !p.Seer(who).Agent(agent) {
			return operations.Control{}, operations.ErrNotFound
		}
		if err := p.OwnsHome(who, agent); err != nil {
			return operations.Control{}, err
		}
	}
	if c.Manager != "" {
		manager, err := p.operationPersonSubject(who.Tenant, c.Manager)
		if err != nil {
			return operations.Control{}, fmt.Errorf("%w: manager does not exist", operations.ErrInvalid)
		}
		c.Manager = manager
	}
	scope := "workspace"
	id := "workspace"
	if agent != "" {
		scope = "agent"
		id = agent
	}
	before, err := p.AgentControl(who.Tenant, agent)
	if err != nil {
		return operations.Control{}, err
	}
	if c.ReminderAfterSeconds == nil {
		c.ReminderAfterSeconds = before.ReminderAfterSeconds
	}
	if c.BlockedReminderAfterSeconds == nil {
		c.BlockedReminderAfterSeconds = before.BlockedReminderAfterSeconds
	}
	attempt, err := p.BeginAudit(who, audit.Change{Action: "agent.control", Resource: "agent_control", ID: id, Scope: scope, Agent: agent, Before: map[string]string{"paused": strconv.FormatBool(before.Paused), "reminder_after_seconds": reminderSetting(before.ReminderAfterSeconds), "blocked_reminder_after_seconds": reminderSetting(before.BlockedReminderAfterSeconds)}, After: map[string]string{"paused": strconv.FormatBool(c.Paused), "reminder_after_seconds": reminderSetting(c.ReminderAfterSeconds), "blocked_reminder_after_seconds": reminderSetting(c.BlockedReminderAfterSeconds), "manager_changed": strconv.FormatBool(c.Manager != before.Manager), "stop_rules_changed": strconv.FormatBool(c.StopRules != before.StopRules)}})
	if err != nil {
		return operations.Control{}, err
	}
	defer func() { p.finishOperationsAudit(attempt, resultErr) }()
	p.admission.Lock()
	defer p.admission.Unlock()
	out, err := p.Operations.SetControl(who.Tenant, legacy.BuiltinAgent(agent), c, version, who.Subject, p.now())
	if err == nil && agent != "" && c.Manager != before.Manager {
		// Who a suggestion about the agent is for, and whether it needs a
		// manager, changed (workspace_maintenance_hygiene.go).
		p.maintainAgentSoon(who.Tenant, agent)
	}
	return out, err
}
func (p *Platform) operationAdmission(tenant, agent string) error {
	if paused, err := p.Operations.Paused(tenant, legacy.BuiltinAgent(agent)); err != nil {
		return err
	} else if paused || !p.agentReady(tenant, agent) {
		return operations.ErrPaused
	}
	return nil
}
func (p *Platform) operationPlace(req runtime.Request) (project, person string) {
	if run, err := p.Runs.Get(req.Tenant, req.RunID); err == nil {

		return p.RunPlace(req.Tenant, run).Project, p.operationPerson(run)
	}
	if v, ok := p.admitting.Load(req.RunID); ok && v.(admitted).tenant == req.Tenant {
		a := v.(admitted)
		return p.CurrentPlace(req.Tenant, a.place).Project, a.person
	}
	return "", ""
}
func (p *Platform) operationDecision(req runtime.Request, c operations.Category) operations.Level {
	project, person := p.operationPlace(req)
	level := p.actionDecision(req.Tenant, project, p.actingAgents(req.Tenant, req.RunID, req.Agent()), person, c)
	force := p.operationForced(req)
	if force && level != operations.Never {
		return operations.Ask
	}
	return level
}
func (p *Platform) resolveOperations(req runtime.Request) (runtime.Request, error) {
	if err := p.operationAdmissionRequest(req); err != nil {
		return req, err
	}
	req = withAgentTool(req)
	spec := &req.Definition.Spec
	if slices.ContainsFunc(spec.Tools, native.IsToolGroup) {
		spec.Tools = slices.DeleteFunc(slices.Clone(spec.Tools), func(name string) bool {
			return p.sharedBrowserDenied(context.Background(), req, name)
		})
	}
	if (len(spec.Access.Spawn) > 0 || req.Origin == call.Origin) && !slices.Contains(spec.Tools, coordinationTool) {
		spec.Tools = append(slices.Clone(spec.Tools), coordinationTool)
	}
	allowed, restricted, err := p.operationTools(req)
	if err != nil {
		return req, err
	}
	if restricted {
		req.Definition.Spec.Tools = slices.DeleteFunc(slices.Clone(req.Definition.Spec.Tools), func(name string) bool { return !native.IsToolGroup(name) && !slices.Contains(allowed, name) })
		req.Definition.Spec.Access.Spawn = slices.DeleteFunc(slices.Clone(req.Definition.Spec.Access.Spawn), func(agent string) bool {
			return !legacy.AgentToolNamed(allowed, agent)
		})
	}
	// A run a skill was loaded for waits for a person wherever its caller
	// would, and its caller's approvers answer it.
	caller, loaded, err := p.callerRevision(context.Background(), req.Tenant, req.RunID)
	if err != nil {
		return req, err
	}
	if loaded {
		spec := &req.Definition.Spec
		spec.Approvals, spec.Approvers, spec.Answerers, spec.SelfApproval = heldAsCaller(spec.Approvals, caller.Spec, spec.Tools)
	}
	control, err := p.AgentControl(req.Tenant, req.Agent())
	if err != nil {
		return req, err
	}
	if control.StopRules != "" {
		req.Instructions += "\nAgent stop rules and reminders: " + control.StopRules
	}
	// Spec copies retain their original grants. Every offered tool is wrapped
	// at the catalog boundary, and calls also check the call admission path.
	return req, nil
}

// categoryOf is the category of the tool a run knows as name: the one the
// tool declares in the registry.
func (p *Platform) categoryOf(name string) operations.Category {
	return p.toolDeclaration(name).Category
}

// toolDeclaration is what the tool a run knows as name declares: its
// registry entry. An earlier name of the agent tool, as a stored question
// or approval may still hold it, reads as the agent tool (legacy), and the
// name of the tool that called one agent is a call to an agent. A tool the
// registry does not hold, one of an extension catalog or of a tool provider,
// declares nothing (undeclaredCategory).
func (p *Platform) toolDeclaration(name string) SystemTool {
	if t, ok := p.runTool(legacy.ToolName(name)); ok {
		return t
	}
	if _, tag := legacy.TagTarget(name); tag {
		return SystemTool{Name: name, Category: operations.CallAgents}
	}
	return SystemTool{Name: name, Category: undeclaredCategory(name)}
}

// undeclaredCategory is the category of a tool that is not in the registry
// and so cannot declare one: a tool of an extension catalog, or one of a
// tool provider where only its name is known. Its name is all there is to
// go by, so one that says it sends a message is held as an external message
// and any other as other. No registry tool reaches this.
func undeclaredCategory(name string) operations.Category {
	if strings.Contains(name, "send") || strings.Contains(name, "reply") || strings.Contains(name, "post_message") {
		return operations.ExternalMessages
	}
	return operations.Other
}

type operationRequestKey struct{}
type operationsCatalog struct {
	p      *Platform
	req    runtime.Request
	inner  native.Tools
	groups runtime.ToolGroupSource
}

func (p *Platform) operationsCatalog(base runtime.Catalog, groups runtime.ToolGroupSource) runtime.Catalog {
	return func(req runtime.Request, action func(event.Action) error) (native.Tools, error) {
		inner, err := base(req, action)
		if err != nil {
			return nil, err
		}
		return &operationsCatalog{p: p, req: req, inner: inner, groups: groups}, nil
	}
}
func (c *operationsCatalog) Lookup(name string) (sdktypes.Tool, error) {
	if name == ToolSkillFileRead {
		// Not a grant, and not held by a skill's tool list or the action
		// policy: it reads only the run's pinned skill packages.
		return c.p.skillFileTool(c.req), nil
	}
	t, err := c.inner.Lookup(name)
	if err != nil {
		return nil, err
	}
	return c.p.operationTool(c.req, t, c.p.toolDeclaration(name)), nil
}
func (c *operationsCatalog) ToolGroup(name string) (native.ToolGroup, error) {
	if c.groups != nil {
		// The sandbox's execution context is rebuilt inside sandbox. Derive
		// identity only from this run's durable tag (or its admission record),
		// never from a process context or another person's active turn.
		var actor event.Actor
		var called bool
		if run, err := c.p.Runs.Get(c.req.Tenant, c.req.RunID); err == nil {
			actor, called = run.Actor, run.Parent != ""
		} else if v, ok := c.p.admitting.Load(c.req.RunID); ok && v.(admitted).tenant == c.req.Tenant {
			actor, called = v.(admitted).actor, v.(admitted).origin == call.Origin
		} else {
			return native.ToolGroup{}, operations.ErrDenied
		}
		execution, exists := c.p.operationContexts.Load(operationExecutionKey{c.req.Tenant, c.req.RunID, c.req.Attempt})
		if !exists {
			return native.ToolGroup{}, operations.ErrDenied
		}
		// The turn's claim on its instance, so a stdio server the group
		// starts runs in the run's instance, under the run's egress.
		ctx := c.p.claimOf(event.WithActor(execution.(context.Context), actor), c.req)
		if name == personToolsGrant {
			group, err := c.p.personalToolGroup(ctx, c.req, actor, called)
			if err != nil {
				return group, err
			}
			return c.p.wrapOperationGroup(c.req, name, group.Tools)
		}
		if c.p.sharedBrowserDenied(ctx, c.req, name) {
			return native.ToolGroup{}, operations.ErrDenied
		}
		ts, ok, err := c.groups.Expand(ctx, c.req.Tenant, name)
		if err != nil {
			c.p.noteConnectionNeed(c.req.Tenant, c.req.RunID, name, err)
			return native.ToolGroup{}, err
		}
		if ok {
			return c.p.wrapOperationGroup(c.req, name, ts)
		}
	}
	if g, ok := c.inner.(native.ToolGroups); ok {
		group, err := g.ToolGroup(name)
		if err != nil {
			return group, err
		}
		return c.p.wrapOperationGroup(c.req, name, group.Tools)
	}
	return native.ToolGroup{}, native.ErrNoSuchToolGroup
}

// operationTool is the one wrapper every tool a run is offered passes
// through. It reads what the tool declares (decl: its category, whether it
// acts for a person, who approves a call) and the action policy, and holds
// a call to both: the tool's own approvers are asked first, then the policy
// for its category allows, asks or refuses.
type operationTool struct {
	sdktypes.Tool
	p    *Platform
	req  runtime.Request
	decl SystemTool
}

// operationTool wraps t for req with what it declares.
func (p *Platform) operationTool(req runtime.Request, t sdktypes.Tool, decl SystemTool) sdktypes.Tool {
	return &operationTool{Tool: t, p: p, req: req, decl: decl}
}
func (t *operationTool) ActsForPerson() bool {
	if t.decl.ActsForPerson {
		return true
	}
	// A tool from outside the registry may say so itself.
	v, ok := t.Tool.(native.PersonScoped)
	return ok && v.ActsForPerson()
}

// allowPrompt asks whether an agent may use a tool.
func allowPrompt(q ApprovalCall) string {
	return fmt.Sprintf("Allow %s to use %s?", q.Request.Agent(), q.Tool)
}

// declaredApproval is the approval decl declares for a call of req, when it
// declares one: every call of a tool with approvers of its own, or the calls
// its PerCall holds.
func declaredApproval(req runtime.Request, decl SystemTool, c sdktypes.ToolCallPart) (native.ApprovalRequest, bool) {
	q := ApprovalCall{Request: req, Tool: decl.Name, Call: c}
	a := decl.Approval
	if a.PerCall != nil {
		each, needed := a.PerCall(q)
		if !needed {
			return native.ApprovalRequest{}, false
		}
		a = each
	} else if a.Mode != ApprovalAlways {
		return native.ApprovalRequest{}, false
	}
	prompt := "Approve " + strings.ReplaceAll(decl.Name, "_", " ") + "?"
	if a.Prompt != nil {
		prompt = a.Prompt(q)
	}
	return native.ApprovalRequest{Prompt: prompt, Approvers: slices.Clone(a.Approvers), SelfApproval: a.SelfApproval, ExpiresIn: a.Expires}, true
}
func (t *operationTool) Approval(c sdktypes.ToolCallPart) (native.ApprovalRequest, bool) {
	q, needed := t.ownApproval(c)
	if t.leavesTheRun() {
		if person, private := t.privateFor(); private {
			if person == nobody {
				// No one may let it out: check refuses the call.
				return native.ApprovalRequest{}, false
			}
			if needed && slices.Equal(q.Approvers, []string{person}) {
				// The tool's own approval is the person's already (their
				// plugin's write).
				return q, true
			}
			if needed {
				// Asking anyone else would show them what was read
				// with the person's account: check refuses the call.
				return native.ApprovalRequest{}, false
			}
			return native.ApprovalRequest{Prompt: privatePrompt(t.req, t.Definition().Name, c), Approvers: []string{person}, SelfApproval: true, ExpiresIn: policyApprovalWait}, true
		}
	}
	return q, needed
}

// ownApproval is the approval a call needs whatever the run read: the
// tool's own approvers, then the action policy's ask.
func (t *operationTool) ownApproval(c sdktypes.ToolCallPart) (native.ApprovalRequest, bool) {
	if q, needed := declaredApproval(t.req, t.decl, c); needed {
		return q, true
	}
	// A tool from outside the registry may hold its own calls.
	if a, ok := t.Tool.(native.Approving); ok {
		if q, needed := a.Approval(c); needed {
			return q, true
		}
	}
	if t.decision() != operations.Ask {
		return native.ApprovalRequest{}, false
	}
	q := ApprovalCall{Request: t.req, Tool: t.Definition().Name, Call: c}
	if personal, ok := t.Tool.(*personServerTool); ok {
		if _, named := personal.Tool.(*projectAccountTool); named {
			return native.ApprovalRequest{Prompt: personal.approvalPrompt(q), Approvers: []string{personal.person}, SelfApproval: true, ExpiresIn: policyApprovalWait}, true
		}
	}
	return native.ApprovalRequest{Prompt: allowPrompt(q), Approvers: t.p.agentApprovers(t.req), SelfApproval: t.req.Definition.Spec.SelfApproval, ExpiresIn: policyApprovalWait}, true
}

// policyApprovalWait is how long a call the action policy, or the caller's
// own spec, holds waits for a person before it is denied.
const policyApprovalWait = 24 * time.Hour

// agentApprovers are who approves a call an agent's own side holds: the
// approvers its spec names, or the fallback approvers and its manager.
func (p *Platform) agentApprovers(req runtime.Request) []string {
	approvers := slices.Clone(req.Definition.Spec.Approvers)
	if len(approvers) == 0 {
		// Without the control, the fallback approvers still answer. A run
		// a skill was loaded for is its caller's to manage.
		agent := req.Agent()
		if caller, ok := p.loadedCaller(req.Tenant, req.RunID); ok {
			agent = caller
		}
		control, _ := p.AgentControl(req.Tenant, agent)
		approvers = slices.Clone(fallbackApprovers)
		if control.Manager != "" {
			approvers = append(approvers, control.Manager)
		}
	}
	return approvers
}
func (t *operationTool) check(ctx context.Context) error {
	if allowed, restricted, err := t.p.operationTools(t.req); err != nil {
		return err
	} else if restricted && !slices.Contains(allowed, t.Definition().Name) && (t.decl.Name != ToolAgent || !legacy.NamesAgentTool(allowed)) {
		// A restriction that names the agent tool by an earlier name still
		// allows it. One that names single agents is held to them when the
		// call is made (checkOperationCall).
		return operations.ErrDenied
	}
	if err := t.p.operationAdmissionRequest(t.req); err != nil {
		return err
	}
	switch t.decision() {
	case operations.Never:
		return operations.ErrDenied
	case operations.Ask:
		info, _ := sdktypes.ToolCallInfoFromContext(ctx)
		approved := t.p.approvedCallTo(t.req.Tenant, t.req.RunID, info.ID+":action", "tool:"+t.Definition().Name)
		if t.req.Resume != nil {
			if a, ok := t.req.Resume.Answers[info.ID]; ok && a.Decision == event.DecisionApprove {
				approved = true
			}
		}
		if !approved {
			return fmt.Errorf("%w: a person must approve this action", operations.ErrDenied)
		}
	}
	if t.leavesTheRun() {
		if person, private := t.privateFor(); private {
			info, _ := sdktypes.ToolCallInfoFromContext(ctx)
			approved := false
			if t.req.Resume != nil {
				if a, ok := t.req.Resume.Answers[info.ID]; ok && a.Decision == event.DecisionApprove {
					approved = true
				}
			}
			if !approved {
				name := person
				if person != nobody {
					name = t.p.NameOf(t.req.Tenant, person)
				}
				return fmt.Errorf("%w: %s", operations.ErrDenied, privateRefusal(name))
			}
		}
	}
	if t.ActsForPerson() {
		return t.p.MarkPrivateContext(t.req.Tenant, t.req.RunID)
	}
	return nil
}
func (t *operationTool) Execute(ctx context.Context, args map[string]any) (string, error) {
	if err := t.check(ctx); err != nil {
		return "", err
	}
	return t.Tool.Execute(context.WithValue(ctx, operationRequestKey{}, t.req), args)
}
func (t *operationTool) ExecuteRich(ctx context.Context, args map[string]any) (sdktypes.ToolResult, error) {
	if err := t.check(ctx); err != nil {
		return sdktypes.ToolResult{}, err
	}
	if rich, ok := t.Tool.(sdktypes.RichTool); ok {
		return rich.ExecuteRich(context.WithValue(ctx, operationRequestKey{}, t.req), args)
	}
	out, err := t.Tool.Execute(context.WithValue(ctx, operationRequestKey{}, t.req), args)
	return sdktypes.TextResult(out), err
}

var _ native.Approving = (*operationTool)(nil)
var _ native.PersonScoped = (*operationTool)(nil)
var _ sdktypes.RichTool = (*operationTool)(nil)

func (p *Platform) SetActionPolicy(who auth.Principal, scope operations.Scope, rules map[operations.Category]operations.Level, version int) (result operations.Policy, resultErr error) {
	switch scope.Kind {
	case "agent":
		if _, err := p.Catalog().Get(context.Background(), who.Tenant, scope.Name, 0); err != nil {
			return operations.Policy{}, err
		}
		if !p.Seer(who).Agent(scope.Name) {
			return operations.Policy{}, operations.ErrNotFound
		}
		if err := p.OwnsHome(who, scope.Name); err != nil {
			return operations.Policy{}, err
		}
		scope.Name = legacy.BuiltinAgent(scope.Name)
	case "project":
		if _, _, err := p.projectRole(p.Projects.Tree(who.Tenant), who, scope.Name, projects.Owner); err != nil {
			return operations.Policy{}, err
		}
	case "personal":
		scope.Name = who.Subject
	case "workspace":
	default:
		return operations.Policy{}, operations.ErrInvalid
	}
	current, err := p.Operations.Policy(who.Tenant, scope)
	if err != nil {
		return operations.Policy{}, err
	}
	change := audit.Change{Action: "policy.action", Resource: "action_policy", ID: scope.Kind + ":" + scope.Name, Scope: scope.Kind, Before: operationPolicyFields(current.Rules), After: operationPolicyFields(rules)}
	switch scope.Kind {
	case "agent":
		change.Agent = scope.Name
	case "project":
		change.Project = scope.Name
	case "personal":
		change.Subject = who.Subject
	}
	attempt, err := p.BeginAudit(who, change)
	if err != nil {
		return operations.Policy{}, err
	}
	defer func() { p.finishOperationsAudit(attempt, resultErr) }()
	return p.Operations.SetPolicy(who.Tenant, operations.Policy{Scope: scope, Rules: rules}, version, who.Subject, p.now())
}
func (p *Platform) seesHandoff(seer *Seer, h operations.Handoff) bool {
	return seer.Project(h.Project) && seer.Place(Place{Project: h.Project, Thread: h.Thread}) && seer.Agent(h.From) && seer.Agent(h.To)
}
func (p *Platform) shownHandoff(who auth.Principal, h operations.Handoff) operations.Handoff {
	seer := p.Seer(who)
	h.Chain = slices.DeleteFunc(slices.Clone(h.Chain), func(name string) bool { return !seer.Agent(name) })
	inputs := []operations.Input{}
	for _, in := range h.Inputs {
		allowed := false
		switch in.Type {
		case "text":
			allowed = true
		case "run":
			allowed = seer.RunID(in.Reference)
		case "thread":
			if th, err := p.Threads.Get(who.Tenant, in.Reference); err == nil {
				allowed = seer.Place(Place{Project: th.Project, Thread: th.ID})
			}
		case "artifact":
			id, version, _ := strings.Cut(in.Reference, "@")
			if versions, err := p.Artifacts.Versions(who.Tenant, id); err == nil {
				for _, artifact := range versions {
					if strconv.Itoa(artifact.Version) == version && seer.Artifact(artifact) {
						allowed = true
						in.Reference = artifact.ID + "@" + version
						break
					}
				}
			}
		}
		if allowed {
			inputs = append(inputs, in)
		}
	}
	h.Inputs = inputs
	return h
}
func (p *Platform) Handoffs(who auth.Principal, limit int) ([]operations.Handoff, error) {
	seer := p.Seer(who)
	out, err := p.Operations.Handoffs(who.Tenant, limit, func(h operations.Handoff) bool { return p.seesHandoff(seer, h) })
	if err != nil {
		return nil, err
	}
	for i, h := range out {
		out[i] = p.shownHandoff(who, h)
	}
	return out, nil
}
func (p *Platform) Handoff(who auth.Principal, id string) (operations.Handoff, error) {
	h, ok, err := p.Operations.Handoff(who.Tenant, id)
	if err != nil {
		return operations.Handoff{}, err
	}
	if !ok || !p.seesHandoff(p.Seer(who), h) {
		return operations.Handoff{}, operations.ErrNotFound
	}
	return p.shownHandoff(who, h), nil
}

type HandoffUpdate struct {
	Version int                  `json:"version"`
	State   operations.WorkState `json:"state"`
	Owner   string               `json:"owner"`
	Blocker string               `json:"blocker"`
	DueAt   time.Time            `json:"due_at"`
}

func (p *Platform) UpdateHandoff(who auth.Principal, id string, in HandoffUpdate) (result operations.Handoff, resultErr error) {
	visible, err := p.Handoff(who, id)
	if err != nil {
		return operations.Handoff{}, err
	}
	if visible.Owner != who.Subject {
		if _, _, err := p.ProjectRole(who, visible.Project, projects.Owner); err != nil {
			return operations.Handoff{}, err
		}
	}
	if in.Owner != "" && in.Owner != who.Subject {
		owner, err := p.operationPersonSubject(who.Tenant, in.Owner)
		if err != nil {
			return operations.Handoff{}, operations.ErrInvalid
		}
		in.Owner = owner
	}
	if !slices.Contains([]operations.WorkState{operations.Accepted, operations.Blocked, operations.NeedsPerson, operations.Result}, in.State) || in.DueAt.IsZero() {
		return operations.Handoff{}, operations.ErrInvalid
	}
	h, _, err := p.Operations.Handoff(who.Tenant, id)
	if err != nil {
		return operations.Handoff{}, err
	}
	if in.State == operations.Result {
		run, err := p.Runs.Get(who.Tenant, h.RunID)
		if err != nil || run.Status != runs.Completed {
			return operations.Handoff{}, operations.ErrConflict
		}
	}
	attempt, err := p.BeginAudit(who, audit.Change{Action: "handoff.update", Resource: "handoff", ID: id, Scope: "project", Project: h.Project, Thread: h.Thread, Agent: h.From, Before: map[string]string{"state": string(h.State)}, After: map[string]string{"state": string(in.State)}})
	if err != nil {
		return operations.Handoff{}, err
	}
	defer func() { p.finishOperationsAudit(attempt, resultErr) }()
	h.State, h.Owner, h.Blocker, h.DueAt = in.State, in.Owner, in.Blocker, in.DueAt
	out, err := p.Operations.SetHandoff(who.Tenant, h, in.Version, p.now())
	if err != nil {
		return operations.Handoff{}, err
	}
	return p.shownHandoff(who, out), nil
}

type NetworkEdge struct {
	From           string `json:"from"`
	To             string `json:"to"`
	Handoffs       int    `json:"handoffs"`
	Blocked        int    `json:"blocked"`
	Waiting        int    `json:"waiting"`
	Working        int    `json:"working"`
	WaitingSeconds int64  `json:"waiting_seconds"`
}
type AgentNetwork struct {
	Edges     []NetworkEdge `json:"edges"`
	Truncated bool          `json:"truncated"`
}

func (p *Platform) AgentNetwork(who auth.Principal) (AgentNetwork, error) {
	hs, err := p.Handoffs(who, operations.MaxResults)
	if err != nil {
		return AgentNetwork{}, err
	}
	out := AgentNetwork{Edges: []NetworkEdge{}, Truncated: len(hs) == operations.MaxResults}
	idx := map[[2]string]int{}
	for _, h := range hs {
		key := [2]string{h.From, h.To}
		i, ok := idx[key]
		if !ok {
			i = len(out.Edges)
			idx[key] = i
			out.Edges = append(out.Edges, NetworkEdge{From: h.From, To: h.To})
		}
		e := &out.Edges[i]
		e.Handoffs++
		if h.State == operations.Blocked || h.State == operations.NeedsPerson {
			e.Blocked++
		}
		if h.State == operations.InProgress {
			e.Working++
		}
		if h.State == operations.Requested || h.State == operations.Accepted || h.State == operations.NeedsPerson {
			e.Waiting++
			wait := p.now().Sub(h.UpdatedAt)
			if wait < 0 {
				wait = 0
			}
			if wait > 31*24*time.Hour {
				wait = 31 * 24 * time.Hour
			}
			e.WaitingSeconds += int64(wait / time.Second)
		}
	}
	return out, nil
}

func (p *Platform) operationTools(req runtime.Request) ([]string, bool, error) {
	raw, ok := req.Meta[operations.MetaTools]
	if run, err := p.Runs.Get(req.Tenant, req.RunID); err == nil {
		if v, pinned := wire.Meta(run.Tag())[operations.MetaTools]; pinned {
			raw, ok = v, true
		}
	}
	if !ok {
		if v, exists := p.admitting.Load(req.RunID); exists && v.(admitted).tenant == req.Tenant {
			raw, ok = v.(admitted).operationMeta[operations.MetaTools]
		}
	}
	if !ok {
		return nil, false, nil
	}
	var tools []string
	if len(raw) > 32768 || json.Unmarshal([]byte(raw), &tools) != nil || tools == nil || len(tools) > 256 {
		return nil, true, fmt.Errorf("%w: malformed pinned skill tool restriction", operations.ErrDenied)
	}
	for _, name := range tools {
		if name == "" || len(name) > 256 {
			return nil, true, operations.ErrDenied
		}
	}
	return tools, true, nil
}

// decision is what the action policy says of a call: for the tool's
// category, and for the second one it declares (Also), whichever is
// tighter. A tool that needs both to allow (BothAllow) asks unless both do.
func (t *operationTool) decision() operations.Level {
	level := t.p.operationDecision(t.req, t.decl.Category)
	if t.decl.Also == "" {
		return level
	}
	also := t.p.operationDecision(t.req, t.decl.Also)
	if t.decl.BothAllow {
		if level == operations.Never || also == operations.Never {
			return operations.Never
		}
		if level != operations.Allow || also != operations.Allow {
			return operations.Ask
		}
		return operations.Allow
	}
	if also == operations.Never || also == operations.Ask && level != operations.Never {
		level = also
	}
	return level
}

type operationExecutionKey struct {
	tenant, run string
	attempt     int
}

func (p *Platform) bindOperationContext(ctx context.Context, req runtime.Request) func() {
	key := operationExecutionKey{req.Tenant, req.RunID, req.Attempt}
	p.operationContexts.Store(key, ctx)
	return func() { p.operationContexts.Delete(key) }
}

func (p *Platform) wrapOperationGroup(req runtime.Request, name string, ts []sdktypes.Tool) (native.ToolGroup, error) {
	allowed, restricted, err := p.operationTools(req)
	if err != nil {
		return native.ToolGroup{}, err
	}
	category := operations.ReadContext
	if strings.HasSuffix(name, ":write") {
		category = operations.Other
	}
	out := make([]sdktypes.Tool, 0, len(ts))
	for _, t := range ts {
		if restricted && !slices.Contains(allowed, t.Definition().Name) {
			continue
		}
		// A tool of a group is not in the registry: its grant declares it.
		// A read grant reads context, a write grant is held as other and as
		// an external message, and a person's own tool says who approves it.
		decl := SystemTool{Name: t.Definition().Name}
		if personal, ok := t.(*personServerTool); ok {
			decl = personal.declaration()
		}
		decl.Category = category
		decl.Group = name
		readPersonal := name == personToolsGrant && t.Definition().Capability == sdktypes.ToolCapabilityRead
		if readPersonal {
			decl.Category = operations.ReadContext
		}
		if strings.HasSuffix(name, ":write") && !readPersonal {
			decl.Also = operations.ExternalMessages
		}
		out = append(out, p.operationTool(req, t, decl))
	}
	return native.ToolGroup{Name: name, Tools: out}, nil
}

// operationPerson supplies policy identity only. It never supplies a credential.
// A clock has no actor but remains subject to its assignment owner's tightening.
func (p *Platform) operationPerson(run runs.Run) string {
	root := run
	if run.Parent != "" {
		if got, err := p.Runs.Get(run.Tenant, run.Root); err == nil {
			root = got
		}
	}
	if id := wire.Meta(root.Tag())[metaAssignment]; id != "" {
		a, ok, err := p.Operations.Assignment(run.Tenant, id)
		if err != nil {
			p.log.Error("platform: assignment owner could not be read", "error", err)
		}
		if ok {
			return a.Owner
		}
	}
	return runs.AskedBy(root)
}

// ConversationOperationsSettled is deliberately conservative: raw retained
// contract provenance requires a reviewed summary rather than history publication.
func (p *Platform) ConversationOperationsSettled(tenant, thread string) bool {
	found, err := p.Operations.HasConversation(tenant, thread)
	if err != nil {
		p.log.Error("platform: conversation operations could not be read", "error", err)
		return false
	}
	return !found
}

type AgentControlView struct {
	operations.Control
	State                                string      `json:"state"`
	NeedsSkillReview                     bool        `json:"needs_skill_review,omitempty"`
	EffectivePaused                      bool        `json:"effective_paused"`
	PauseReason                          string      `json:"pause_reason,omitempty"`
	EffectiveReminderAfterSeconds        int         `json:"effective_reminder_after_seconds"`
	EffectiveBlockedReminderAfterSeconds int         `json:"effective_blocked_reminder_after_seconds"`
	ManagerName                          string      `json:"manager_name,omitempty"`
	LastRun                              string      `json:"last_run,omitempty"`
	LastRunAt                            time.Time   `json:"last_run_at,omitzero"`
	LastRunStatus                        runs.Status `json:"last_run_status,omitempty"`
}

// AgentState describes only work this reader can see, never hidden activity.
func (p *Platform) AgentState(who auth.Principal, agent string) (AgentControlView, error) {
	c, err := p.AgentControl(who.Tenant, agent)
	if err != nil {
		return AgentControlView{}, err
	}
	workspace, err := p.AgentControl(who.Tenant, "")
	if err != nil {
		return AgentControlView{}, err
	}
	view := AgentControlView{Control: c, State: "ready", EffectivePaused: workspace.Paused || c.Paused || !p.agentReady(who.Tenant, agent), ManagerName: p.NameOf(who.Tenant, c.Manager)}

	if agent != "" && who.Can(auth.AgentsRead) && p.Seer(who).Agent(agent) {
		binding, berr := p.AgentSkillDefaults.Get(who.Tenant, wire.NormalizeName(legacy.BuiltinAgent(agent)))
		if berr != nil {
			// Defaults that cannot be read are not known to fit.
			view.NeedsSkillReview, view.State = true, "needs_review"
		} else if len(binding.Skills) > 0 {
			revision, err := p.Catalog().Get(context.Background(), who.Tenant, agent, 0)
			home, homed := p.Projects.Tree(who.Tenant).Home(agent)
			view.NeedsSkillReview = err != nil || binding.AgentRevision != revision.Rev || !homed || !p.defaultSkillsFitHome(who.Tenant, agent, home, p.Projects.Tree(who.Tenant))
			if view.NeedsSkillReview {
				view.State = "needs_review"
			}
		}
	}
	view.EffectiveReminderAfterSeconds = int(p.operationReminderDelay(who.Tenant, agent, false).Seconds())
	view.EffectiveBlockedReminderAfterSeconds = int(p.operationReminderDelay(who.Tenant, agent, true).Seconds())
	if view.EffectivePaused {
		view.State = "paused"
		switch {
		case workspace.Paused:
			view.PauseReason = "workspace"
		case !p.agentReady(who.Tenant, agent):
			view.PauseReason = "setup"
		default:
			view.PauseReason = "agent"
		}
	}
	if agent == "" || !who.Can(auth.RunsRead) {
		return view, nil
	}
	now := p.now()
	latest := p.Runs.AgentWindow(who.Tenant, agent, now.Add(-31*24*time.Hour), now, 1, p.Seer(who).Run)
	if len(latest) > 0 {
		r := latest[0]
		view.LastRun, view.LastRunAt, view.LastRunStatus = r.ID, r.CreatedAt, r.Status
		if !view.EffectivePaused {
			switch r.Status {
			case runs.Parked:
				view.State = "waiting_on_people"
			case runs.Running, runs.Accepted:
				view.State = "working"
			case runs.Failed:
				view.State = "failed"
			}
		}
	}
	if view.State == "ready" {
		assignments, err := p.Assignments(who, operations.MaxResults)
		if err != nil {
			return AgentControlView{}, err
		}
		for _, a := range assignments {
			if a.Agent == agent && a.State == operations.Watching {
				view.State = "watching"
				break
			}
		}
	}
	return view, nil
}

func operationMetaOf(meta map[string]string) map[string]string {
	out := map[string]string{}
	for _, key := range []string{operations.MetaForceAsk, operations.MetaTools, metaAssignment, metaAssignmentSource} {
		if value, ok := meta[key]; ok {
			out[key] = value
		}
	}
	return out
}
func (p *Platform) operationForced(req runtime.Request) bool {
	if req.Meta[operations.MetaForceAsk] == "true" {
		return true
	}
	if run, err := p.Runs.Get(req.Tenant, req.RunID); err == nil {
		return wire.Meta(run.Tag())[operations.MetaForceAsk] == "true"
	}
	if v, ok := p.admitting.Load(req.RunID); ok && v.(admitted).tenant == req.Tenant {
		return v.(admitted).operationMeta[operations.MetaForceAsk] == "true"
	}
	return false
}

// withAgentTool reads a revision that names an earlier way to call an agent
// as the agent tool, which Access.Spawn grants (legacy.WithoutAgentTools):
// the earlier names leave its tools, and an approval one of them required
// is required of the agent tool. An approval of the calls to one agent
// ("tag_<agent>") leaves the approvals too, and the agent tool holds the
// calls to that agent (heldCallee).
func withAgentTool(req runtime.Request) runtime.Request {
	spec := &req.Definition.Spec
	spec.Tools, spec.Approvals, _ = legacy.WithoutAgentTools(spec.Tools, spec.Approvals, spec.Access.Spawn)
	return req
}

// agentApprovals are a revision's approvals as they are held now: an
// earlier name of the agent tool read as the agent tool, each once.
func agentApprovals(approvals []string) []string {
	out := make([]string, 0, len(approvals))
	for _, name := range approvals {
		if name = legacy.ToolName(name); !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}

// heldCallee reports whether the pinned spec of the run that calls holds
// its calls to callee for a person: its approvals name "tag_<callee>".
func (p *Platform) heldCallee(req runtime.Request, callee string) bool {
	run, err := p.runRecordOf(req.Tenant, req.RunID)
	if err != nil {
		return false
	}
	rev, err := p.Catalog().Get(context.Background(), req.Tenant, run.Agent, run.Rev)
	if err != nil {
		// The call itself reads the same spec and is refused without it.
		return false
	}
	_, _, held := legacy.WithoutAgentTools(nil, rev.Spec.Approvals, rev.Spec.Access.Spawn)
	return slices.Contains(held, callee)
}
