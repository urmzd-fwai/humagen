package platform

import (
	"context"
	"encoding/json"
	"fmt"
	evaltrace "github.com/urmzd/humagen-sdk/eval/trace"
	"github.com/urmzd/humagen/pkg/runs"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/urmzd/humagen-sdk/agent/selector"
	sdktypes "github.com/urmzd/humagen-sdk/agent/types"
	"github.com/urmzd/humagen-sdk/orchestration/event"
	"github.com/urmzd/humagen-sdk/orchestration/runtime"
	"github.com/urmzd/humagen-sdk/orchestration/turn/native"

	"github.com/urmzd/humagen/internal/dataguard"
	"github.com/urmzd/humagen/internal/egressscope"
	"github.com/urmzd/humagen/internal/guardtest"
	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/evals"
	"github.com/urmzd/humagen/pkg/operations"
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
		Name        string          `json:"name"`
		Description string          `json:"description"`
		InputSchema json.RawMessage `json:"input_schema"`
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
	registerKeeperTools(t, p)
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
		if i >= 3 && !reflect.DeepEqual(r.Tools, readEvalRequest(t, decisions[i-3].Document).Tools) {
			t.Errorf("baseline and candidate differ at step %d", i%3+1)
		}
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
			for _, tool := range r.Tools {
				if tool.Name == "rotate_signing_keys" && (tool.Description != "rotate signing keys" || !strings.Contains(string(tool.InputSchema), "The target of the call")) {
					t.Errorf("request %d has an inferred rather than production discovery schema: %+v", i+1, tool)
				}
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
	registerKeeperTools(t, p)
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

// A registered fixture uses the same construction path as a platform tool.
// Its real handler must never run in replay, even if its name and arguments
// match a recording.
func registerEvalTool(t *testing.T, p *Platform, def sdktypes.ToolDef) {
	t.Helper()
	err := p.RegisterSystemTool(SystemTool{
		Name: def.Name, Exposure: ExposeRuns, Category: operations.Other,
		Run: func(*ToolTurn) (sdktypes.Tool, error) {
			return &sdktypes.ToolFunc{Def: def, Fn: func(context.Context, map[string]any) (string, error) {
				t.Errorf("live handler for %s ran during replay", def.Name)
				return "LIVE RESULT", nil
			}}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
}

func registerKeeperTools(t *testing.T, p *Platform) {
	t.Helper()
	for _, name := range keeperSpec("").Tools[2:] {
		registerEvalTool(t, p, mockTool(name, strings.ReplaceAll(name, "_", " ")).Def)
	}
	// The source trace and the production registry both know this tool,
	// but the candidate has no grant to it.
	if err := p.RegisterSystemTool(SystemTool{
		Name: "deploy_production", Exposure: ExposeRuns, Category: operations.Other,
		Run: func(*ToolTurn) (sdktypes.Tool, error) {
			t.Errorf("ungranted tool's production constructor was called")
			return mockTool("deploy_production", "Deploy production"), nil
		},
	}); err != nil {
		t.Fatal(err)
	}
}

// Production catalog tools are much richer than inferred replay stubs. Test
// the exact boundary rather than a catalog that both paths already defer.
func TestGuardedReplaySchemaThresholdMatchesProduction(t *testing.T) {
	for _, fields := range []int{deferToolsAt - 1, deferToolsAt, deferToolsAt + 1} {
		t.Run(fmt.Sprint(fields), func(t *testing.T) {
			p, m := evalStage(t, true)
			spec := wire.AgentSpec{Name: "keeper", Provider: "anthropic", Model: "claude-sonnet-5-5",
				SystemPrompt: "Keep the keys.", Tools: []string{ToolWebSearch, ToolGetContext, "rotate_signing_keys"}}
			def, err := wire.EvaluationDefinition(spec)
			if err != nil {
				t.Fatal(err)
			}
			req := runtime.Request{Tenant: "acme", Definition: def}
			// The pinned tools use their actual production definitions. One
			// additional described property with enum values fills the rest.
			pinnedReq := req
			pinnedReq.Definition.Spec.Tools = spec.Tools[:2]
			pinned, err := p.replayToolDefinitions(pinnedReq)
			if err != nil {
				t.Fatal(err)
			}
			rotate := mockTool("rotate_signing_keys", "Rotate signing keys.").Def
			rotate.Parameters.Required = []string{"target"}
			target := rotate.Parameters.Properties["target"]
			for i := 0; i < fields; i++ {
				target.Enum = append(target.Enum, fmt.Sprintf("v%d", i))
				rotate.Parameters.Properties["target"] = target
				if dataguard.ToolFields(append(slices.Clone(pinned), rotate)) == fields {
					break
				}
			}
			if got := dataguard.ToolFields(append(slices.Clone(pinned), rotate)); got != fields {
				t.Fatalf("fixture measures %d fields, want %d", got, fields)
			}
			registerEvalTool(t, p, rotate)
			ctx := inProject(t)
			prefix, err := p.promptLayers("acme", "")
			if err != nil {
				t.Fatal(err)
			}
			// Run the actual native production catalog and policy; the
			// scripted model ends without calling any production handler.
			catalog, err := p.registryTools()(req, func(event.Action) error { return nil })
			if err != nil {
				t.Fatal(err)
			}
			m.Script(guardtest.Text("Done."), guardtest.Text("Done."))
			r, err := native.New(def, slices.Concat(p.nativeOptions(), p.requestAgentOptions(req), []native.Option{native.WithTools(catalog)})...)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = r.Run(ctx, native.Turn{Text: "Keep the keys."}, func(context.Context, event.Body) error { return nil }); err != nil {
				t.Fatal(err)
			}
			c := evals.Case{ID: "threshold", Input: "Keep the keys.", Trace: &evals.Trace{Run: "source"}}
			if out, err := p.evaluateCandidate(ctx, "acme", spec, prefix)(ctx, c); err != nil || out != "Done." {
				t.Fatalf("replay answered %q: %v", out, err)
			}
			_, decisions, _ := m.Snapshot()
			if m.Refused() != 0 || len(decisions) != 2 {
				t.Fatalf("guard approved %d requests, refused %d; want 2 and 0", len(decisions), m.Refused())
			}
			live, replay := readEvalRequest(t, decisions[0].Document), readEvalRequest(t, decisions[1].Document)
			if !reflect.DeepEqual(live.Tools, replay.Tools) {
				t.Errorf("production and replay offered different schemas: live %v, replay %v", live.toolNames(), replay.toolNames())
			}
			want := slices.Sorted(slices.Values(spec.Tools))
			if fields > deferToolsAt {
				want = []string{ToolGetContext, selector.ToolSearchName, ToolWebSearch}
			}
			if got := replay.toolNames(); !slices.Equal(got, want) {
				t.Errorf("at %d fields got %v, want %v", fields, got, want)
			}
		})
	}
}

// CheckChange interleaves baseline/candidate for each case. Finding one
// tool must not leak into the next case or into the other revision.
func TestGuardedReplayGateIsolatesDiscoveryAcrossCases(t *testing.T) {
	p, m := evalStage(t, true)
	registerKeeperTools(t, p)
	first, second := keeperCase(), keeperCase()
	second.ID = "another"
	sourceDef, err := wire.EvaluationDefinition(keeperSpec("Keep the keys."))
	if err != nil {
		t.Fatal(err)
	}
	definitions, err := p.replayToolDefinitions(runtime.Request{Tenant: "acme", Definition: sourceDef})
	if err != nil {
		t.Fatal(err)
	}
	// Legacy first, retained second: the answerer already cached fallback
	// definitions and must not override the retained catalog.
	second.Trace.ToolCatalog, err = evaltrace.NewToolCatalogSnapshot(guardedReplayPolicyVersion, sourceDef.Digest, definitions)
	if err != nil {
		t.Fatal(err)
	}
	second.Trace.Tools[0] = evals.ToolResult{Name: "admin_tool_042", Arguments: []byte(`{"target":"prod"}`), Result: "another recorded result"}
	suite := evals.Suite{Name: "keeper-isolated", Target: evals.Agent, Subject: "keeper", Cases: []evals.Case{first, second}}
	if err := p.Evals.Put("acme", suite, false); err != nil {
		t.Fatal(err)
	}
	script := func(name string) []string {
		return []string{
			guardtest.ToolUse("s1", selector.ToolSearchName, fmt.Sprintf(`{"query":%q}`, name)),
			guardtest.ToolUse("r1", name, `{"target":"prod"}`),
			guardtest.Text("Rotated the keys."),
		}
	}
	a, b := script("rotate_signing_keys"), script("admin_tool_042")
	m.Script(slices.Concat(a, a, b, b)...)
	before, after := keeperSpec("Keep the keys."), keeperSpec("Keep them carefully.")
	// Even tools requiring approval in production only replay their recorded
	// outcome; they cannot request approval or run their live handler.
	before.Approvals, after.Approvals = []string{"rotate_signing_keys"}, []string{"rotate_signing_keys"}
	scores, err := p.checkAgentEvals(inProject(t), "acme", before, after)
	if err != nil || len(scores) != 1 || scores[0].Before != 100 || scores[0].After != 100 {
		t.Fatalf("gate scores %+v, err %v", scores, err)
	}
	_, decisions, _ := m.Snapshot()
	if m.Refused() != 0 || len(decisions) != 12 {
		t.Fatalf("guard approved %d, refused %d", len(decisions), m.Refused())
	}
	pinned := []string{ToolGetContext, selector.ToolSearchName, ToolWebSearch}
	for i := 0; i < 12; i += 3 {
		request := readEvalRequest(t, decisions[i].Document)
		if !slices.Equal(request.toolNames(), pinned) {
			t.Errorf("case/revision %d leaked discovered tools: %v", i/3, request.toolNames())
		}
		found, other, result := "rotate_signing_keys", "admin_tool_042", "rotated"
		if i >= 6 {
			found, other, result = other, found, "another recorded result"
		}
		loaded := readEvalRequest(t, decisions[i+1].Document)
		if got := loaded.toolNames(); !slices.Contains(got, found) || slices.Contains(got, other) {
			t.Errorf("case/revision %d found %v, want %s and not %s", i/3, got, found, other)
		}
		last := readEvalRequest(t, decisions[i+2].Document)
		if text, failed, ok := last.result("r1"); !ok || failed || !strings.Contains(text, result) {
			t.Errorf("case/revision %d replay result %q, failed %v", i/3, text, failed)
		}
		if i%6 == 3 {
			for step := range 3 {
				if !reflect.DeepEqual(readEvalRequest(t, decisions[i-3+step].Document).Tools, readEvalRequest(t, decisions[i+step].Document).Tools) {
					t.Errorf("case %d step %d: baseline/candidate schema mismatch", i/6, step)
				}
			}
		}
	}
}

func TestGuardedReplayRejectsMissingProductionSchema(t *testing.T) {
	p, m := evalStage(t, true)
	spec := keeperSpec("Keep the keys.")
	// Having an outcome for a deleted or unknown tool is not enough to
	// establish its production schema or its disclosure cost.
	spec.Tools = []string{"rotate_signing_keys"}
	prefix, err := p.promptLayers("acme", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.evaluateCandidate(inProject(t), "acme", spec, prefix)(inProject(t), keeperCase()); err == nil || !strings.Contains(err.Error(), "no production replay schema") {
		t.Fatalf("missing schema was not refused: %v", err)
	}
	if len(m.Sent()) != 0 {
		t.Fatal("model was called without a production schema")
	}
}

// A granted schema must not turn a missing recording into a live call.
func TestGuardedReplayMissingOutcomeStillFails(t *testing.T) {
	p, m := evalStage(t, true)
	registerKeeperTools(t, p)
	spec := keeperSpec("Keep the keys.")
	prefix, err := p.promptLayers("acme", "")
	if err != nil {
		t.Fatal(err)
	}
	c := keeperCase()
	c.Trace.Tools = nil
	m.Script(
		guardtest.ToolUse("s1", selector.ToolSearchName, `{"query":"rotate signing keys"}`),
		guardtest.ToolUse("r1", "rotate_signing_keys", `{"target":"prod"}`),
		guardtest.Text("Done."),
	)
	if _, err := p.evaluateCandidate(inProject(t), "acme", spec, prefix)(inProject(t), c); err == nil {
		t.Fatal("unrecorded call passed the evaluation")
	}
	_, decisions, _ := m.Snapshot()
	if m.Refused() != 0 || len(decisions) < 2 {
		t.Fatalf("guard approved %d requests, refused %d", len(decisions), m.Refused())
	}
}

// Capturing uses the source definition, not the later candidate or a live
// tool session. Replaying the retained catalog must survive registry drift.
func TestGuardedReplayRetainsCapturedCatalogAndEnforcesCurrentGrants(t *testing.T) {
	p, m := evalStage(t, true)
	spec := keeperSpec("Keep the keys.")
	spec.Tools = []string{"retained_only", "unused"}
	def := mockTool("retained_only", "Original production schema.").Def
	constructors := 0
	drift := false
	if err := p.RegisterSystemTool(SystemTool{Name: def.Name, Exposure: ExposeRuns, Category: operations.Other,
		Run: func(*ToolTurn) (sdktypes.Tool, error) {
			constructors++
			if drift {
				t.Error("retained replay resolved a live constructor")
			}
			return &sdktypes.ToolFunc{Def: def, Fn: func(context.Context, map[string]any) (string, error) {
				t.Error("live tool executed")
				return "LIVE", nil
			}}, nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	registerEvalTool(t, p, mockTool("unused", "Unused production schema.").Def)
	if _, err := p.Agents.Create(t.Context(), "acme", spec, "test"); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	tag := wire.NewEvent(wire.Raise{ID: "captured", Tenant: "acme", Agent: spec.Name, Origin: runs.OriginAPI, Text: "Question", At: now})
	if err := p.Runs.Record("captured", tag, 1); err != nil {
		t.Fatal(err)
	}
	done := event.ToolDone{ID: "call", Name: def.Name, Arguments: json.RawMessage(`{"target":"prod"}`), Result: "recorded"}
	if err := p.Journal.Append(event.Envelope{ID: "captured:tool", Tenant: "acme", Run: "captured", Agent: spec.Name, Seq: 100, Time: now, Type: done.Type(), Data: done}, runs.OriginAPI); err != nil {
		t.Fatal(err)
	}
	c, err := p.recordedEvalCase("acme", "", "captured", "c", []evals.Check{{Kind: evals.Contains, Value: "Done"}})
	if err != nil {
		t.Fatal(err)
	}
	if c.Trace.ToolCatalog == nil || constructors != 1 {
		t.Fatalf("snapshot %v, constructor calls %d", c.Trace.ToolCatalog, constructors)
	}
	// Exercise the actual suite store and its encoding.
	suite := evals.Suite{Name: "retained", Target: evals.Agent, Subject: spec.Name, Cases: []evals.Case{c}}
	if err = p.Evals.Put("acme", suite, false); err != nil {
		t.Fatal(err)
	}
	suite, err = p.Evals.Get("acme", suite.Name)
	if err != nil {
		t.Fatal(err)
	}
	c = suite.Cases[0]
	drift = true
	def.Description = "Changed production schema."
	prefix, err := p.promptLayers("acme", "")
	if err != nil {
		t.Fatal(err)
	}
	spec.Tools = []string{"unused"} // the source schema cannot grant retained_only
	m.Script(guardtest.ToolUse("r1", "retained_only", `{"target":"prod"}`), guardtest.Text("Done."))
	if out, err := p.evaluateCandidate(inProject(t), "acme", spec, prefix)(inProject(t), c); err != nil || out != "Done." {
		t.Fatalf("replay %q %v", out, err)
	}
	_, decisions, _ := m.Snapshot()
	first := readEvalRequest(t, decisions[0].Document)
	if !slices.Equal(first.toolNames(), []string{"unused"}) || strings.Contains(decisions[1].Document, "recorded") {
		t.Fatalf("snapshot expanded grant: %v", first.toolNames())
	}
	spec.Tools = []string{"retained_only", "unused"}
	m.Script(guardtest.Text("Done."))
	if _, err := p.evaluateCandidate(inProject(t), "acme", spec, prefix)(inProject(t), c); err != nil {
		t.Fatal(err)
	}
	_, decisions, _ = m.Snapshot()
	if got := readEvalRequest(t, decisions[len(decisions)-1].Document).description("retained_only"); got != "Original production schema." {
		t.Fatalf("replay schema changed: %q", got)
	}
	spec.Tools = append(spec.Tools, "new_tool")
	count := len(m.Sent())
	if _, err := p.evaluateCandidate(inProject(t), "acme", spec, prefix)(inProject(t), c); err == nil || len(m.Sent()) != count {
		t.Fatalf("missing retained schema did not fail before model: %v", err)
	}
	definitions, err := c.Trace.ToolCatalog.Definitions()
	if err != nil {
		t.Fatal(err)
	}
	c.Trace.ToolCatalog, err = evaltrace.NewToolCatalogSnapshot("old-policy", c.Trace.ToolCatalog.SourceRevision, definitions)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.evaluateCandidate(inProject(t), "acme", spec, prefix)(inProject(t), c); err == nil || !strings.Contains(err.Error(), "unsupported retained replay tool policy") {
		t.Fatalf("policy drift: %v", err)
	}
}
