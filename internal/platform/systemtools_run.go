package platform

import (
	"errors"
	"fmt"
	"slices"
	"sync"

	sdktypes "github.com/urmzd/humagen-sdk/agent/types"
	"github.com/urmzd/humagen-sdk/orchestration/event"
	"github.com/urmzd/humagen-sdk/orchestration/runtime"
	"github.com/urmzd/humagen-sdk/orchestration/turn/native"

	"github.com/urmzd/humagen/pkg/operations"
	"github.com/urmzd/humagen/pkg/orchestration"
)

// The tools an agent's run is offered, as the registry declares them. Each
// is declared once here: its category, what a call does, whether it acts
// with a person's own account, who approves a call, and the constructor
// that builds it for a turn. A turn's tools are built from these
// declarations (registryTools), and the one wrapper every run tool passes
// through reads them (operationTool). A tool's description and arguments
// are its constructor's.
//
// Some names are also operations of the API contract: list_agents,
// list_alerts and run_eval_suite, with their own implementation, and the
// schedule tools (schedule_tools.go), which call their operation as the
// person the run acts for. A run is offered the run tool and an MCP client
// the operation, so each run tool has a registry key of its own
// (runToolKey) and is never listed over MCP.

// runToolKey is the registry key of a run tool whose name an operation of the
// API contract also has.
func runToolKey(name string) string { return "run/" + name }

// connectorActions are the actions of the clients a workspace answers
// through, as the connectors name them, each with what it declares.
func connectorActions() []SystemTool {
	read := SystemTool{Category: operations.ReadContext, ReadOnly: true, Idempotent: true, Parallel: true}
	send := SystemTool{Category: operations.ExternalMessages}
	named := func(t SystemTool, name string) SystemTool {
		t.Name = name
		return t
	}
	// A change to a pull request sends something outside and changes files.
	apply := named(send, "github_apply_changes")
	apply.Also = operations.WriteFiles
	// Opening a fix pull request runs unasked only when both are allowed.
	fix := named(send, "github_create_fix_pr")
	fix.Also, fix.BothAllow = operations.WriteFiles, true
	return []SystemTool{
		named(read, "github_read_context"),
		named(read, "github_fix_base"),
		named(read, "github_read_file"),
		named(read, "github_workflow_status"),
		named(send, "github_comment"),
		named(send, "github_create_review"),
		named(send, "github_request_review"),
		named(send, "github_add_labels"),
		apply,
		fix,
		named(SystemTool{Category: operations.Other}, "github_run_checks"),
		named(send, "slack_post_message"),
		named(send, "slack_add_reaction"),
	}
}

// sessionReadTools are the runtime's session verbs a run is still offered:
// reading another session of its tree, or one shared with it, and linking
// one as context or evidence. The verbs that call an agent or wait on one
// (session_call, session_listen, session_status) are not: the agent tool is
// the one way a run calls an agent.
var sessionReadTools = []string{"session_read", "session_link"}

// upstreamTools are the tools the runtime builds itself and offers a run
// ahead of the platform's catalog: the session verbs that read and
// ask_person. The registry declares them so that each has a category. Their
// calls do not pass the wrapper (operationTool): the runtime resolves them
// before it asks the catalog, which only the runtime can change.
func upstreamTools() []SystemTool {
	out := []SystemTool{}
	for _, name := range append(slices.Clone(sessionReadTools), toolAskPerson) {
		out = append(out, SystemTool{Name: name, Category: operations.Other, Upstream: true})
	}
	return out
}

// registerRunTools declares the tools only a run is offered.
func (p *Platform) registerRunTools() error {
	// of builds a tool from the turn's request, and acting from the
	// request and the way to report on the run's stream.
	of := func(build func(runtime.Request) sdktypes.Tool) func(*ToolTurn) (sdktypes.Tool, error) {
		return func(t *ToolTurn) (sdktypes.Tool, error) { return build(t.Request), nil }
	}
	acting := func(build func(runtime.Request, func(event.Action) error) sdktypes.Tool) func(*ToolTurn) (sdktypes.Tool, error) {
		return func(t *ToolTurn) (sdktypes.Tool, error) { return build(t.Request, t.Action), nil }
	}
	file := func(name string) func(*ToolTurn) (sdktypes.Tool, error) {
		return func(t *ToolTurn) (sdktypes.Tool, error) { return p.fileTool(name, t.Request, t.Action), nil }
	}
	builtin := func(name string) func(*ToolTurn) (sdktypes.Tool, error) {
		return func(t *ToolTurn) (sdktypes.Tool, error) { return p.builtinTool(name, t.Request), nil }
	}
	const (
		read    = operations.ReadContext
		write   = operations.WriteFiles
		publish = operations.PublishArtifacts
		other   = operations.Other
	)
	// reads marks a tool that only reads: safe to repeat and to run side
	// by side.
	reads := func(t SystemTool) SystemTool {
		t.ReadOnly, t.Idempotent, t.Parallel = true, true, true
		return t
	}
	tools := []SystemTool{
		{Name: coordinationTool, Category: operations.CallAgents, Run: of(p.coordination)},
		// Files and the sandbox.
		reads(SystemTool{Name: ToolFileRead, Category: read, Run: file(ToolFileRead)}),
		reads(SystemTool{Name: ToolFileList, Category: read, Run: file(ToolFileList)}),
		{Name: ToolFileWrite, Category: write, Idempotent: true, Run: file(ToolFileWrite)},
		{Name: ToolPublish, Category: publish, Run: file(ToolPublish)},
		// The published files beyond the working directory (artifact_tools.go).
		reads(SystemTool{Name: ToolArtifactRead, Category: read, Run: of(p.artifactReadTool)}),
		reads(SystemTool{Name: ToolArtifactList, Category: read, Run: of(p.artifactListTool)}),
		{Name: ToolOutcome, Category: other, Run: file(ToolOutcome)},
		reads(SystemTool{Name: ToolListMessageReacts, Category: read, Run: of(p.listMessageReactionsTool)}),
		{Name: ToolReactToMessage, Category: other, Idempotent: true, Run: of(p.reactToMessageTool)},
		// A GitHub run that started as a reply becomes a review
		// (start_review.go).
		{Name: ToolStartReview, Category: other, Run: acting(p.startReviewTool)},
		// A review, submitted once and posted by the host
		// (submit_review.go).
		{Name: ToolSubmitReview, Category: other, Run: of(p.submitReviewTool)},
		{Name: ToolShell, Category: write, Destructive: true, Approval: ToolApproval{PerCall: p.computerApproval}, Run: acting(p.shellTool)},
		// A library skill run as a subagent (use_skill.go): an agent call
		// the host makes, to skill-runner.
		{Name: ToolUseSkill, Category: operations.CallAgents, Parallel: true, Run: acting(p.useSkillTool)},
		{Name: orchestration.ToolName, Category: operations.CallAgents, Offered: workflowOffered, Run: p.workflowTool},

		// The public web, read from the server (pkg/webtools).
		reads(SystemTool{Name: ToolWebSearch, Category: read, Run: func(t *ToolTurn) (sdktypes.Tool, error) { return p.webSearchTool(&t.webBudget), nil }}),
		reads(SystemTool{Name: ToolWebFetch, Category: read, Run: func(t *ToolTurn) (sdktypes.Tool, error) { return p.webFetchTool(&t.webBudget), nil }}),
		{Name: ToolSearchConversations, Category: read, ReadOnly: true, Idempotent: true, Run: of(p.conversationSearchTool)},
		{Name: ToolSavedFileContext, Category: read, ReadOnly: true, Idempotent: true, Run: of(p.savedFileContextTool)},
		{Name: toolSendA2A, Category: operations.ExternalMessages, Destructive: true, Approval: p.a2aApproval(), Offered: p.a2aOffered, Run: of(p.a2aTool)},
		// A message to another session of the workspace, as the person the
		// run acts for, which that session's agent answers there
		// (message_session.go).
		{Name: ToolMessageSession, Category: operations.CallAgents, Approval: p.messageSessionApproval(), Run: of(p.messageSessionTool)},
		{Name: ToolGitHubMerge, Category: operations.ExternalMessages, Also: write, Destructive: true, Approval: p.githubMergeApproval(), Offered: p.githubMergeOffered, Run: of(p.githubMergeTool)},
		{Name: ToolGitHubDraft, Category: operations.ExternalMessages, Also: write, Destructive: true, Approval: p.githubDraftApproval(), Offered: p.githubDraftOffered, Run: of(p.githubDraftTool)},
		// A fix pushed to the pull request a run was asked on
		// (github_push_tool.go).
		{Name: ToolGitHubPushPR, Category: operations.ExternalMessages, Also: write, Destructive: true, Offered: p.githubPushOffered, Run: acting(p.githubPushTool)},
		reads(SystemTool{Name: ToolGitHubDraftBase, Category: read, ActsForPerson: true, Offered: p.slackDraftOffered, Run: of(p.slackDraftBaseTool)}),
		reads(SystemTool{Name: ToolGitHubListPulls, Category: read, ActsForPerson: true, Offered: p.githubHistoryOffered, Run: of(p.githubListPullsTool)}),
		reads(SystemTool{Name: ToolGitHubPersonalPulls, Category: read, ActsForPerson: true, Offered: p.githubHistoryOffered, Run: of(p.githubPersonalPullsTool)}),
		reads(SystemTool{Name: ToolGitHubRecentMerges, Category: read, ActsForPerson: true, Offered: p.githubHistoryOffered, Run: of(p.githubHistoryTool)}),

		// The analyst's.
		reads(SystemTool{Name: ToolRunsSummary, Category: read, Run: builtin(ToolRunsSummary)}),
		reads(SystemTool{Name: ToolListAlerts, Key: runToolKey(ToolListAlerts), Category: read, Run: builtin(ToolListAlerts)}),
		reads(SystemTool{Name: ToolProjectChanges, Category: other, Run: of(p.projectChangesTool)}),

		// The builder's. The ones that change an agent, its evals or the
		// shared instructions carry their own approvers.
		reads(SystemTool{Name: ToolListAgents, Key: runToolKey(ToolListAgents), Category: read, Run: builtin(ToolListAgents)}),
		reads(SystemTool{Name: ToolReadAgent, Category: read, Run: builtin(ToolReadAgent)}),
		{Name: ToolSaveAgent, Category: write, Run: builtin(ToolSaveAgent)},
		{Name: ToolPauseAgent, Category: other, Approval: builderApproval(), Run: of(func(r runtime.Request) sdktypes.Tool { return p.builderLifecycleTool(r, false) })},
		{Name: ToolRetireAgent, Category: other, Approval: builderApproval(), Run: of(func(r runtime.Request) sdktypes.Tool { return p.builderLifecycleTool(r, true) })},
		{Name: ToolWriteEval, Category: other, Approval: builderApproval(), Run: of(p.builderWriteEvalTool)},
		{Name: ToolRunEval, Key: runToolKey(ToolRunEval), Category: other, Run: of(p.builderRunEvalTool)},
		reads(SystemTool{Name: ToolReadEvals, Category: other, Run: of(p.builderReadEvalsTool)}),
		{Name: ToolPreviewChange, Category: other, Run: of(p.builderPreviewChangeTool)},
		{Name: ToolApplyChange, Category: other, Approval: withPrompt(builderApproval(), p.applyChangePrompt), Run: of(p.builderApplyChangeTool)},
		{Name: ToolRecordEval, Category: other, Approval: builderApproval(), Run: of(p.builderRecordEvalTool)},
		reads(SystemTool{Name: ToolConnections, Category: other, Offered: p.connectionsOffered, Run: of(func(r runtime.Request) sdktypes.Tool { return p.builderConnectionsTool(r, false) })}),
		{Name: ToolConnect, Category: other, Offered: p.connectionsOffered, Run: of(func(r runtime.Request) sdktypes.Tool { return p.builderConnectionsTool(r, true) })},
		{Name: ToolWorkspacePrompt, Category: other, Approval: sharedPromptApproval(workspacePromptPrompt), Run: of(p.builderWorkspacePromptTool)},
		{Name: ToolPreviewWorkspacePrompt, Category: other, Run: of(p.builderPreviewWorkspacePromptTool)},
		{Name: ToolApplyWorkspacePrompt, Category: other, Approval: sharedPromptApproval(p.applyWorkspacePromptPrompt), Run: of(p.builderApplyWorkspacePromptTool)},

		// Alerts on the run's session, and what the run remembers.
		{Name: ToolAlertCreate, Category: other, Run: of(p.sessionAlertCreateTool)},
		{Name: ToolAlertResolve, Category: other, Idempotent: true, Run: of(p.sessionAlertResolveTool)},
		reads(SystemTool{Name: ToolMemorySearch, Category: other, Run: of(p.memorySearchTool)}),

		// Telling the person the run acts for something now, and work that
		// goes on without them (background.go).
		{Name: ToolNotify, Category: other, Run: of(p.notifyTool)},
		{Name: ToolWatchStart, Category: other, Run: of(p.watchStartTool)},
		{Name: ToolGoalStart, Category: other, Run: of(p.goalStartTool)},
		{Name: ToolTaskStart, Category: other, Run: of(p.taskStartTool)},
		reads(SystemTool{Name: ToolBackgroundList, Category: other, Run: of(p.backgroundListTool)}),
		{Name: ToolBackgroundStop, Category: other, Idempotent: true, Run: of(p.backgroundStopTool)},

		// Schedules from a conversation (schedule_tools.go): the API's own
		// operations, as the person the run acts for, each call asked of
		// that person whatever the policy allows.
		{Name: ToolCreateSchedule, Key: runToolKey(ToolCreateSchedule), Category: other, Approval: p.scheduleApproval(p.createSchedulePrompt), Run: of(p.createScheduleTool)},
		{Name: ToolUpdateSchedule, Key: runToolKey(ToolUpdateSchedule), Category: other, Idempotent: true, Approval: p.scheduleApproval(p.updateSchedulePrompt), Run: of(p.updateScheduleTool)},
		{Name: ToolPauseSchedule, Key: runToolKey(ToolPauseSchedule), Category: other, Approval: p.scheduleApproval(pauseSchedulePrompt), Run: of(func(r runtime.Request) sdktypes.Tool { return p.pauseScheduleTool(r, true) })},
		{Name: ToolResumeSchedule, Key: runToolKey(ToolResumeSchedule), Category: other, Approval: p.scheduleApproval(resumeSchedulePrompt), Run: of(func(r runtime.Request) sdktypes.Tool { return p.pauseScheduleTool(r, false) })},
		{Name: ToolRunSchedule, Key: runToolKey(ToolRunSchedule), Category: other, Approval: p.scheduleApproval(runSchedulePrompt), Run: of(p.runScheduleTool)},

		// Knowledge. The ones that use the reader's own access act for
		// that person.
		reads(SystemTool{Name: ToolSourceSearch, Category: read, ActsForPerson: true, Run: of(p.sourceSearchTool)}),
		reads(SystemTool{Name: ToolCatalogSearch, Category: read, Run: of(p.catalogSearchTool)}),
		reads(SystemTool{Name: ToolCatalogQuery, Category: read, ActsForPerson: true, Run: of(p.catalogQueryTool)}),
		reads(SystemTool{Name: ToolCorpusQuery, Category: read, ActsForPerson: true, Run: of(p.corpusQueryTool)}),
		reads(SystemTool{Name: ToolCorpusSearch, Category: read, Run: of(p.corpusSearchTool)}),
		reads(SystemTool{Name: ToolCorpusGraph, Category: read, Run: of(p.corpusGraphTool)}),
	}
	// The actions of the clients the turn answers through: the connector
	// defines each, and the turn has it when its client allows it.
	for _, action := range connectorActions() {
		name := action.Name
		action.Run = func(t *ToolTurn) (sdktypes.Tool, error) { return t.connector(name) }
		tools = append(tools, action)
	}
	tools = append(tools, upstreamTools()...)
	for _, t := range tools {
		t.Exposure = ExposeRuns
		if err := p.RegisterSystemTool(t); err != nil {
			return err
		}
	}
	return nil
}

// withPrompt is a with its question worded by prompt.
func withPrompt(a ToolApproval, prompt func(ApprovalCall) string) ToolApproval {
	a.Prompt = prompt
	return a
}

// connector is the turn's connector action named name.
func (t *ToolTurn) connector(name string) (sdktypes.Tool, error) {
	if t.connectors == nil {
		return nil, fmt.Errorf("%w: %q", native.ErrNoSuchTool, name)
	}
	return t.connectors.Lookup(name)
}

// registryTools is the catalog of one turn's tools, built from the
// registry: a name resolves to the tool the registry offers runs under it,
// built for this turn by its constructor, once. An agent has a tool only if
// its spec names it; this decides what the tool is, not who has it. An
// action of a connector the registry does not declare still resolves
// through the turn's connectors, and is held as an undeclared tool.
func (p *Platform) registryTools() runtime.Catalog {
	return func(req runtime.Request, action func(event.Action) error) (native.Tools, error) {
		connectors, err := p.connectorTools(req, action)
		if err != nil {
			return nil, err
		}
		turn := &ToolTurn{Request: req, Action: action, connectors: connectors}
		var mu sync.Mutex
		built := map[string]sdktypes.Tool{}
		return native.ToolsFunc(func(name string) (sdktypes.Tool, error) {
			mu.Lock()
			defer mu.Unlock()
			if t, ok := built[name]; ok {
				return t, nil
			}
			def, ok := p.runTool(name)
			if !ok || def.Run == nil {
				return turn.connector(name)
			}
			if def.Offered != nil {
				if err := def.Offered(turn); err != nil {
					return nil, err
				}
			}
			t, err := def.Run(turn)
			if err != nil {
				return nil, err
			}
			if t == nil {
				return nil, errors.New("platform: the tool " + name + " could not be built")
			}
			built[name] = t
			return t, nil
		}), nil
	}
}
