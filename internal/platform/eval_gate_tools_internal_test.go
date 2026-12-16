package platform

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"github.com/urmzd/humagen-sdk/agent/selector"
	"github.com/urmzd/humagen-sdk/orchestration/turn/native"

	"github.com/urmzd/humagen/internal/dataguard"
	"github.com/urmzd/humagen/internal/egressscope"
	"github.com/urmzd/humagen/internal/guardtest"
	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/evals"
)

// evalStage is a platform whose model is the fake Anthropic API, behind the
// fake data guard when guarded, as a guarded deployment declares it. The
// guard refuses a request with more text fields than it reads. An eval
// runs in the context of the run or the person that asked for it, which
// places it in a project (inProject).
func evalStage(t *testing.T, guarded bool) (*Platform, *guardtest.Models) {
	t.Helper()
	m := guardtest.Start(t)
	m.CountFields()
	block, keys := m.Anthropic()
	log := slog.New(slog.DiscardHandler)
	cfg := Config{
		Workspace: t.TempDir(), Log: log,
		DeclaredKinds:       map[string]string{"anthropic": "anthropic"},
		TestBuiltinProvider: "anthropic", TestBuiltinModel: "claude-sonnet-5-5",
	}
	if guarded {
		registry := NewProtectedChat(m.Guard, egressscope.For, log, nil)
		registry.Declare("anthropic", "anthropic", block, keys)
		cfg.ProtectedChat, cfg.RequirePrimaryPerson = registry, true
	} else {
		var models *ModelFactories
		cfg.Ext.Providers = map[string]native.ProviderFunc{"anthropic": models.DeclaredModel("anthropic", "anthropic", block, keys)(nil)}
	}
	p, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	return p, m
}

// inProject is a context placed in a project, as the run that saves an
// agent places the eval gate it starts.
func inProject(t *testing.T) context.Context {
	return egressscope.Stored(t.Context(), "acme", "site")
}

// keeperSpec is an agent with many tools: get_context and web_search,
// which a guarded turn pins, rotate_signing_keys, and admin tools enough
// that their definitions alone take more fields than the guard reads.
func keeperSpec(prompt string) wire.AgentSpec {
	tools := []string{ToolGetContext, ToolWebSearch, "rotate_signing_keys"}
	for i := range 150 {
		tools = append(tools, fmt.Sprintf("admin_tool_%03d", i))
	}
	return wire.AgentSpec{Name: "keeper", Provider: "anthropic", Model: "claude-sonnet-5-5", SystemPrompt: prompt, Tools: tools}
}

// keeperCase replays a run that rotated the production signing keys, and
// one that deployed to production with a tool the keeper is not granted.
func keeperCase() evals.Case {
	return evals.Case{ID: "rotate", Input: "Rotate the production signing keys.", Checks: []evals.Check{{Kind: evals.Contains, Value: "Rotated"}}, Trace: &evals.Trace{Run: "source", Tools: []evals.ToolResult{
		{Name: "rotate_signing_keys", Arguments: []byte(`{"target":"prod"}`), Result: "rotated"},
		{Name: "deploy_production", Arguments: []byte(`{}`), Result: "deployed"},
	}}}
}

// evalRequest is the part of an Anthropic request these tests read.
type evalRequest struct {
	Tools []struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	} `json:"tools"`
	Messages []struct {
		Content json.RawMessage `json:"content"`
	} `json:"messages"`
}

func readEvalRequest(t *testing.T, doc string) evalRequest {
	t.Helper()
	var r evalRequest
	if err := json.Unmarshal([]byte(doc), &r); err != nil {
		t.Fatal(err)
	}
	return r
}

func (r evalRequest) toolNames() []string {
	var names []string
	for _, tl := range r.Tools {
		names = append(names, tl.Name)
	}
	slices.Sort(names)
	return names
}

func (r evalRequest) description(tool string) string {
	for _, tl := range r.Tools {
		if tl.Name == tool {
			return tl.Description
		}
	}
	return ""
}

// result is the text of the tool result the request carries for call,
// whether it is an error, and whether there is one.
func (r evalRequest) result(call string) (text string, isError, found bool) {
	for _, m := range r.Messages {
		var blocks []struct {
			Type      string          `json:"type"`
			ToolUseID string          `json:"tool_use_id"`
			IsError   bool            `json:"is_error"`
			Content   json.RawMessage `json:"content"`
		}
		if json.Unmarshal(m.Content, &blocks) != nil {
			continue
		}
		for _, b := range blocks {
			if b.Type == "tool_result" && b.ToolUseID == call {
				return string(b.Content), b.IsError, true
			}
		}
	}
	return "", false, false
}

// The eval gate runs an agent's change on its recorded cases before the
// change is published, the current revision first. In a guarded deployment
// it now sends the tools as a guarded run does: an agent with many tools
// sends its pinned ones and tool_search, every request stays within the
// guard's fields, and a tool the search finds is sent and replays. The
// revision and the change are measured under the same policy.
func TestAGuardedEvalGateSendsThePinnedToolsAndFindsTheRest(t *testing.T) {
	p, m := evalStage(t, true)
	suite := evals.Suite{Name: "keeper-rotates", Target: evals.Agent, Subject: "keeper", Cases: []evals.Case{keeperCase()}}
	if err := p.Evals.Put("acme", suite, false); err != nil {
		t.Fatal(err)
	}
	turn := []string{
		guardtest.ToolUse("s1", selector.ToolSearchName, `{"query":"rotate signing keys"}`),
		guardtest.ToolUse("r1", "rotate_signing_keys", `{"target":"prod"}`),
		guardtest.Text("Rotated the keys."),
	}
	m.Script(slices.Concat(turn, turn)...) // the revision, then the change
	scores, err := p.checkAgentEvals(inProject(t), "acme", keeperSpec("You keep the keys."), keeperSpec("You keep the keys, carefully."))
	if err != nil {
		t.Fatalf("the gate failed: %v (the guard refused %d requests)", err, m.Refused())
	}
	if len(scores) != 1 || scores[0].Before != 100 || scores[0].After != 100 {
		t.Fatalf("the gate scored %+v, want both revisions passing", scores)
	}
	_, decisions, _ := m.Snapshot()
	if m.Refused() != 0 || len(decisions) != 6 {
		t.Fatalf("the guard refused %d requests and approved %d; want three steps for each revision", m.Refused(), len(decisions))
	}
	pinned := []string{ToolGetContext, selector.ToolSearchName, ToolWebSearch}
	for i, d := range decisions {
		if n := guardtest.TextFields(d.Destination, d.Document); n > dataguard.MaxFields {
			t.Fatalf("request %d has %d text fields, over the guard's %d", i+1, n, dataguard.MaxFields)
		}
		r := readEvalRequest(t, d.Document)
		switch i % 3 {
		case 0:
			if got := r.toolNames(); !slices.Equal(got, pinned) {
				t.Errorf("request %d offered %v, want the pinned tools and tool_search", i+1, got)
			}
			if desc := r.description(selector.ToolSearchName); !strings.HasPrefix(desc, toolSearchDescription) || !strings.Contains(desc, "more you can find by searching") {
				t.Errorf("request %d's tool_search says %q", i+1, desc)
			}
		case 1:
			if got := r.toolNames(); !slices.Contains(got, "rotate_signing_keys") || len(got) > len(pinned)+toolSearchResults {
				t.Errorf("request %d offered %v after the search, want rotate_signing_keys found by it", i+1, got)
			}
		case 2:
			if text, failed, ok := r.result("r1"); !ok || failed || !strings.Contains(text, "rotated") {
				t.Errorf("request %d carries rotate_signing_keys' result %q, as an error: %v; want the recorded result", i+1, text, failed)
			}
		}
	}
}

// An unguarded deployment's eval sends the agent every tool it has, and no
// tool_search, as before: a request the guard could not have read.
func TestAnUnguardedEvalSendsEveryTool(t *testing.T) {
	p, m := evalStage(t, false)
	prefix, err := p.promptLayers("acme", "")
	if err != nil {
		t.Fatal(err)
	}
	m.Script(guardtest.ToolUse("r1", "rotate_signing_keys", `{"target":"prod"}`), guardtest.Text("Rotated the keys."))
	spec := keeperSpec("You keep the keys.")
	out, err := p.evaluateCandidate(inProject(t), "acme", spec, prefix)(inProject(t), keeperCase())
	if err != nil || out != "Rotated the keys." {
		t.Fatalf("the eval answered %q, %v", out, err)
	}
	sent := m.Sent()
	if len(sent) != 2 {
		t.Fatalf("the model was sent %d requests, want 2", len(sent))
	}
	want := slices.Sorted(slices.Values(spec.Tools))
	if got := readEvalRequest(t, sent[0]).toolNames(); !slices.Equal(got, want) {
		t.Errorf("the request offered %d tools, want all %d and no tool_search", len(got), len(want))
	}
	if n := guardtest.TextFields("https://api.anthropic.com/v1/messages", sent[0]); n <= dataguard.MaxFields {
		t.Errorf("the request has %d text fields; want the agent's tools over the guard's %d", n, dataguard.MaxFields)
	}
	if _, decisions, _ := m.Snapshot(); len(decisions) != 0 {
		t.Errorf("an unguarded deployment asked the guard %d times", len(decisions))
	}
}

// tool_search in a guarded eval ranks only the tools the agent is granted.
// A recording serves any tool it holds, so a tool the source run called
// that the agent is not granted is never found, never sent, and a call to
// it fails without replaying.
func TestAGuardedEvalsToolSearchFindsOnlyTheAgentsOwnTools(t *testing.T) {
	p, m := evalStage(t, true)
	prefix, err := p.promptLayers("acme", "")
	if err != nil {
		t.Fatal(err)
	}
	m.Script(
		guardtest.ToolUse("s1", selector.ToolSearchName, `{"query":"deploy_production deploy to production"}`),
		guardtest.ToolUse("s2", selector.ToolSearchName, `{"query":"rotate_signing_keys rotate signing keys"}`),
		guardtest.ToolUse("d1", "deploy_production", `{}`),
		guardtest.Text("Rotated the keys; I cannot deploy."),
	)
	out, err := p.evaluateCandidate(inProject(t), "acme", keeperSpec("You keep the keys."), prefix)(inProject(t), keeperCase())
	if err != nil || out != "Rotated the keys; I cannot deploy." {
		t.Fatalf("the eval answered %q, %v", out, err)
	}
	_, decisions, _ := m.Snapshot()
	if m.Refused() != 0 || len(decisions) != 4 {
		t.Fatalf("the guard refused %d requests and approved %d; want 4", m.Refused(), len(decisions))
	}
	for i, d := range decisions {
		r := readEvalRequest(t, d.Document)
		if slices.Contains(r.toolNames(), "deploy_production") || strings.Contains(r.description(selector.ToolSearchName), "deploy_production") {
			t.Fatalf("request %d offered or named deploy_production, which the agent is not granted", i+1)
		}
	}
	last := readEvalRequest(t, decisions[3].Document)
	if text, failed, ok := last.result("s1"); !ok || failed || strings.Contains(text, "deploy_production") {
		t.Errorf("the search for deploy_production answered %q, as an error: %v", text, failed)
	}
	if text, _, _ := last.result("s2"); !strings.Contains(text, "rotate_signing_keys") {
		t.Errorf("the search for the agent's own tool answered %q", text)
	}
	if text, failed, ok := last.result("d1"); !ok || !failed || strings.Contains(text, "deployed") {
		t.Errorf("the call to deploy_production answered %q, as an error: %v; want it refused unreplayed", text, failed)
	}
}
