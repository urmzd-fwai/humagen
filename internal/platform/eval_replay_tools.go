package platform

import (
	"fmt"
	"slices"

	sdktypes "github.com/urmzd/humagen-sdk/agent/types"
	"github.com/urmzd/humagen-sdk/orchestration/event"
	"github.com/urmzd/humagen-sdk/orchestration/runtime"
	"github.com/urmzd/humagen-sdk/orchestration/turn/native"
)

// Increment this when the guarded replay selection semantics, thresholds,
// pinned names, search window or provider-schema interpretation changes.
// Retained cases fail closed rather than silently use a different policy.
const guardedReplayPolicyVersion = "guarded-replay-v1"

// replayToolDefinitions reads the current schemas of explicitly granted run
// tools, including tools not called in the recording. The replay has no live
// run, so it cannot reproduce run-specific availability (Offered). It must
// neither open a tool group/credential session nor borrow the source run's
// identity to resolve one. Only schema data, never a tool or its approval
// handler, leaves this function.
func (p *Platform) replayToolDefinitions(req runtime.Request) ([]sdktypes.ToolDef, error) {
	names := req.Definition.Spec.Tools
	defs := make([]sdktypes.ToolDef, 0, len(names))
	// Reporting an action during schema construction is a programming error.
	// No action or result from the live catalog is ever delivered to replay.
	report := func(event.Action) error { return fmt.Errorf("eval: no live tool actions during replay") }
	turn := &ToolTurn{Request: req, Action: report}
	for _, name := range slices.Compact(slices.Sorted(slices.Values(names))) {
		var def sdktypes.ToolDef
		switch {
		case native.IsToolGroup(name):
			return nil, fmt.Errorf("eval: replay requires explicit recorded tool names, not group %q", name)
		case name == native.AskPersonToolName:
			def = native.AskPersonTool().Definition()
		case slices.Contains(sessionReadTools, name):
			def, _ = runtime.SessionToolDefinition(name)
		default:
			// Reuse the production registry's constructors for schema data.
			// Offered describes the availability of a *live* tool in a run;
			// it is not a grant, and a replay has no such run. Its outcomes
			// and native spec alone determine what it can execute.
			decl, ok := p.runTool(name)
			if !ok || decl.Run == nil {
				return nil, fmt.Errorf("eval: no production replay schema for granted tool %q", name)
			}
			if turn.connectors == nil && slices.ContainsFunc(connectorActions(), func(t SystemTool) bool { return t.Name == name }) {
				catalog, err := p.connectorTools(req, report)
				if err != nil {
					return nil, fmt.Errorf("eval: resolving connector schemas: %w", err)
				}
				turn.connectors = catalog
			}
			tool, err := decl.Run(turn)
			if err != nil {
				return nil, fmt.Errorf("eval: cannot resolve production schema for granted tool %q: %w", name, err)
			}
			if tool == nil {
				return nil, fmt.Errorf("eval: no production replay schema for granted tool %q", name)
			}
			def = tool.Definition()
		}
		if def.Name != name {
			return nil, fmt.Errorf("eval: granted tool %q resolved to schema %q", name, def.Name)
		}
		defs = append(defs, def)
	}
	return defs, nil
}
