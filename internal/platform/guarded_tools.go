package platform

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/urmzd/humagen-sdk/agent/selector"
	sdktypes "github.com/urmzd/humagen-sdk/agent/types"
	"github.com/urmzd/humagen-sdk/orchestration/runtime"
	"github.com/urmzd/humagen-sdk/orchestration/turn/native"

	"github.com/urmzd/humagen/internal/dataguard"
)

// A guarded turn with many tools sends its model a few of them and lets it
// find the rest when it needs them.
//
// The data guard reads at most dataguard.MaxFields text fields of a chat
// request it inspects with its model, and a turn sends its tool definitions
// whole with every request. The entry agent's tools alone took nearly all
// of them, so the guard refused its second request before the conversation
// had grown, and folding older tool steps could not help. A guarded turn
// whose tool definitions take more than deferToolsAt fields therefore sends
// only its pinned tools and tool_search (the SDK's selector.DeferredTools),
// and the tools a search finds are sent in a bounded discovery window.
//
// Finding a tool is disclosure, not permission. tool_search ranks only the
// tools the turn was granted and resolved, which hold none of another
// agent's or another person's, and a found tool still passes its approvals
// and the action policy. Each turn gets its own policy, so what one turn
// found is never another's to search.

// deferToolsAt is the most text fields a guarded turn's tool definitions
// may take before they are deferred, and the maximum for a discovery
// window. Leave half of both limits for the conversation, system prompt,
// response schema and provider-specific overhead.
const (
	deferToolsAt     = dataguard.MaxFields / 2
	deferToolBytesAt = dataguard.MaxBytes / 2
)

// toolSearchResults bounds a single search. The window bounds the total
// definitions across searches, including parallel searches in one step.
const toolSearchResults = 3

// pinnedTools are the tools a deferred turn always sends, when it has them:
//
//   - get_context: reading the conversation where it was asked is most
//     runs' first step.
//   - agent: the entry agent's work is calling specialists.
//   - web_search and web_fetch: the entry agent's prompt answers from the
//     web with them.
//   - search_conversations: the entry agent's prompt starts a progress
//     question in a private conversation there.
//   - start_review and submit_review: a review starts and ends with them,
//     and a review's wrap-up step offers submit_review alone, which it can
//     do only when submit_review is sent.
//   - ask_person: a question to the person.
//
// The person's own plugin tools are pinned too when they fit (pinnedOf).
var pinnedTools = []string{
	ToolGetContext, ToolAgent, ToolWebSearch, ToolWebFetch, ToolSearchConversations,
	ToolStartReview, ToolSubmitReview, toolAskPerson,
}

// toolSearchDescription is what tool_search tells the model, before the
// names of the tools it can load (toolSearchListed). A prompt may name a
// tool the turn holds back, such as the entry agent's create_schedule "when
// available" and github_recent_merges "if offered", and that prompt says to
// report a missing tool, so the model is told the tools exist and to search
// for one by name before it decides the tool is unavailable.
const toolSearchDescription = "Load a tool you have but were not sent, then call it from your next step. " +
	"Search by the tool's name or by what it does; the answer names the matches and their definitions appear in the next request. " +
	"A later successful search may unload previously loaded tools; search again to reload one. " +
	"Your instructions may name a tool to use when it is available or offered: search for it by name before you decide it is unavailable."

// toolSearchListed is the most tool names tool_search's description lists.
// The list is one text field however long, and it grows the request by at
// most 66 bytes a name (listableTool).
const toolSearchListed = 50

// listableTool matches a tool name tool_search's description may list. A
// person's plugin server names its own tools, and the description is part
// of the model's instructions, so a name with anything else in it (a line
// break, an instruction, thousands of characters) is never written there:
// it is counted, and the model can still find the tool by searching.
var listableTool = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// requestAgentOptions are the native options a run's turn adds to the
// platform's own, the one function runtime.WithRequestAgentOptions takes
// (a second would replace it): a review run's wrap-up step
// (reviewWrapUpOptions), and a guarded turn's tool policy. A guarded
// review run gets both; submit_review is pinned, so its wrap-up step still
// offers it. An unguarded turn gets no tool policy and sends every tool.
func (p *Platform) requestAgentOptions(req runtime.Request) []native.Option {
	return append(reviewWrapUpOptions(req), p.toolPolicyOptions()...)
}

// toolPolicyOptions are a turn's tool policy: guardedToolOptions in a
// guarded deployment, and none otherwise. Every turn the platform runs
// takes it from here, a run's (requestAgentOptions) and an eval's
// candidate's (evaluateCandidate), so an eval measures an agent with the
// tools its runs send. Call it once for each turn.
func (p *Platform) toolPolicyOptions() []native.Option {
	if p.cfg.ProtectedChat == nil {
		return nil
	}
	return guardedToolOptions()
}

// guardedToolOptions are a guarded turn's tool policy and its tool_search,
// new for each turn.
func guardedToolOptions() []native.Option {
	g := &guardedTools{deferred: &selector.DeferredTools{
		DefaultResults: toolSearchResults, MaxResults: toolSearchResults,
		PinnedFor: func(defs []sdktypes.ToolDef) []string {
			pinned, _ := pinnedOf(defs)
			return toolNames(pinned)
		},
		WindowFits: toolsFit,
	}}
	return []native.Option{native.WithToolPolicy(g, toolSearch{Tool: g.deferred.Tool(), policy: g})}
}

// guardedTools is the tool policy of one guarded turn.
type guardedTools struct {
	deferred *selector.DeferredTools
	// held are the tools the latest step held back, which tool_search's
	// description names. The agent loop reads the turn's tool definitions
	// again after selecting them, so a step's description names what that
	// step holds back.
	mu   sync.Mutex
	held []string
}

// ParkedOffersReplayOnly keeps the recorded approval batch available for
// replay without accumulating stale definitions in subsequent live requests.
func (g *guardedTools) ParkedOffersReplayOnly() bool {
	return g.deferred.ParkedOffersReplayOnly()
}

// Select implements the SDK's agent.ToolPolicy. A turn whose tool
// definitions fit within deferToolsAt sends them all, as an unguarded turn
// does, and never tool_search.
func (g *guardedTools) Select(ctx context.Context, owner string, defs []sdktypes.ToolDef) ([]string, error) {
	search := slices.IndexFunc(defs, func(d sdktypes.ToolDef) bool { return d.Name == selector.ToolSearchName })
	if search < 0 {
		// A sub-agent of the turn inherits the policy but not tool_search,
		// and a tool it could not find would be no use to it.
		return toolNames(defs), nil
	}
	own := slices.Delete(slices.Clone(defs), search, search+1)
	if toolsFit(own) {
		return toolNames(own), nil
	}
	// The SDK includes the pinned tools and search itself in the window
	// budget, and ranks only the hidden tools in the granted snapshot.
	found, err := g.deferred.Select(ctx, owner, defs)
	if err != nil {
		return nil, err
	}
	var held []string
	for _, d := range own {
		if !slices.Contains(found, d.Name) {
			held = append(held, d.Name)
		}
	}
	g.mu.Lock()
	g.held = held
	g.mu.Unlock()
	return found, nil
}

// loadable is the end of tool_search's description: the tools the latest
// step held back, at most toolSearchListed of them and only those with a
// listable name, and how many others the model can find by searching.
func (g *guardedTools) loadable() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	var names []string
	for _, name := range g.held {
		if len(names) < toolSearchListed && listableTool.MatchString(name) {
			names = append(names, name)
		}
	}
	unlisted := len(g.held) - len(names)
	switch {
	case len(g.held) == 0:
		return ""
	case len(names) == 0:
		return fmt.Sprintf(" You can load %d tools: find them by searching.", unlisted)
	case unlisted > 0:
		return fmt.Sprintf(" Tools you can load: %s, and %d more you can find by searching.", strings.Join(names, ", "), unlisted)
	}
	return " Tools you can load: " + strings.Join(names, ", ") + "."
}

// pinnedOf splits a turn's tools into those it always sends and the rest:
// the pinned tools, and the person's plugin tools when all of them fit
// within deferToolsAt beside the pinned ones. The entry agent's prompt has
// it use them itself, but a person with many plugins would fill the
// request again, so then they are found like any other tool.
func pinnedOf(tools []sdktypes.ToolDef) (pinned, rest []sdktypes.ToolDef) {
	var person []sdktypes.ToolDef
	for _, d := range tools {
		switch {
		case d.Name == selector.ToolSearchName || slices.Contains(pinnedTools, d.Name):
			pinned = append(pinned, d)
		case isPersonTool(d.Name):
			person = append(person, d)
		default:
			rest = append(rest, d)
		}
	}
	// Optional person tools must leave room to discover something else.
	// Required core pins (notably submit_review) always remain offered.
	all := slices.Concat(pinned, person)
	if len(person) > 0 && dataguard.ToolFields(all) <= deferToolsAt*3/4 && toolBytes(all) <= deferToolBytesAt*3/4 {
		return append(pinned, person...), rest
	}
	return pinned, append(rest, person...)
}

// toolsFit measures the whole visible set, not just a search's results.
func toolsFit(defs []sdktypes.ToolDef) bool {
	return dataguard.ToolFields(defs) <= deferToolsAt && toolBytes(defs) <= deferToolBytesAt
}

// toolBytes uses the SDK's JSON definitions plus room for each provider's
// tool wrapper and the dynamic list of held tools. The guard still counts
// and inspects the actual wire request; this is a disclosure budget, not
// an exception to either of its limits.
func toolBytes(defs []sdktypes.ToolDef) int {
	raw, err := json.Marshal(defs)
	if err != nil {
		return dataguard.MaxBytes + 1
	}
	n := len(raw) + len(defs)*128
	if slices.ContainsFunc(defs, func(d sdktypes.ToolDef) bool { return d.Name == selector.ToolSearchName }) {
		n += toolSearchListed*66 + 100
	}
	return n
}

// isPersonTool reports whether a tool is one of the person's own plugin
// tools (personalToolGroup).
func isPersonTool(name string) bool {
	return name == toolPersonalPluginSetup || (strings.HasPrefix(name, personProviderPrefix) && strings.Contains(name, "__"))
}

func toolNames(defs []sdktypes.ToolDef) []string {
	names := make([]string, len(defs))
	for i, d := range defs {
		names[i] = d.Name
	}
	return names
}

// toolSearch is the SDK's tool_search with toolSearchDescription and the
// names of the tools the turn can load.
type toolSearch struct {
	sdktypes.Tool
	policy *guardedTools
}

func (t toolSearch) Definition() sdktypes.ToolDef {
	def := t.Tool.Definition()
	def.Description = toolSearchDescription + t.policy.loadable()
	return def
}
