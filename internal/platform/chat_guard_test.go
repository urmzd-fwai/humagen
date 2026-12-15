package platform

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/urmzd/humagen-sdk/agent/provider/fallback"
	sdktypes "github.com/urmzd/humagen-sdk/agent/types"
	"github.com/urmzd/humagen-sdk/orchestration/runtime"
	"github.com/urmzd/humagen-sdk/orchestration/turn/native"
	"github.com/urmzd/humagen/internal/dataguard"
	"github.com/urmzd/humagen/internal/egressscope"
	"github.com/urmzd/humagen/pkg/credref"
	"github.com/urmzd/humagen/pkg/integrations/github"
	"github.com/urmzd/humagen/pkg/join"
	"github.com/urmzd/humagen/pkg/spec"
)

func TestGuardedFactoriesRequireGuardBeforeReadingKeys(t *testing.T) {
	cfg := Config{}
	if err := (&ProtectedChat{}).configure(&cfg); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"openai", "anthropic", "google", "groq", "fireworks"} {
		build := cfg.ModelKinds.Build(kind, kind, spec.ModelBlock{}, func(context.Context) (string, error) {
			t.Fatal("read a key before guard configuration")
			return "", nil
		})
		if p, err := build(native.Spec{Model: "m"}); err == nil || p != nil {
			t.Fatalf("%s built an unguarded provider", kind)
		}
	}
}

func TestChatGuardOnSDKRequests(t *testing.T) {
	python, model := os.Getenv("HUMAGEN_TEST_GUARD_PYTHON"), os.Getenv("HUMAGEN_TEST_GUARD_MODEL")
	if python == "" || model == "" {
		t.Skip("requires the pinned offline detector")
	}
	const private = "mira@example.invalid"
	const callID = "toolu_01FvNe4CwCMaAF93Cw5hXtgp"
	const slackQuestion = "What PRs have I recently merged?"
	const slackURL = "https://example.slack.com/archives/D0ABCDEF/p1834215355224039"
	const mergeRef = "Repository: owner/project. Pull request: 73."
	var calls, restrictedCalls, redactedCalls, coordinatorCalls, historyCalls atomic.Int32
	peer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/sts" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"access_token":"fixture-token","issued_token_type":"urn:ietf:params:oauth:token-type:access_token","token_type":"Bearer","expires_in":3600}`)
			return
		}
		calls.Add(1)
		body, err := io.ReadAll(r.Body)
		if err != nil || strings.Contains(string(body), private) || strings.Contains(string(body), "private.example.invalid") ||
			strings.Contains(string(body), slackURL) {
			t.Error("provider received an unreadable or unredacted body")
		}
		if strings.Contains(string(body), callID) {
			t.Errorf("provider at %s received the original tool reference", r.URL.Path)
		}
		if strings.Contains(string(body), slackQuestion) && strings.Contains(string(body), "person_tools") &&
			strings.Contains(string(body), `"name":"`+ToolGitHubRecentMerges+`"`) && !strings.Contains(string(body), "personal_fixture_schema") {
			coordinatorCalls.Add(1)
		}
		if strings.Contains(string(body), mergeRef) {
			historyCalls.Add(1)
		}
		if strings.Contains(string(body), "…") {
			redactedCalls.Add(1)
		}
		if strings.HasPrefix(r.URL.Path, "/restricted/") {
			restrictedCalls.Add(1)
		}
		// No retry; the test observes delivery, not completion quality.
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer peer.Close()
	orig := http.DefaultTransport
	http.DefaultTransport = peer.Client().Transport
	defer func() { http.DefaultTransport = orig }()
	t.Setenv("GOOGLE_GEMINI_BASE_URL", peer.URL)
	t.Setenv("GOOGLE_VERTEX_BASE_URL", peer.URL)
	setChatGuardVertexCredentials(t, peer.URL)
	dir := t.TempDir()
	const geminiModel = "gemini-2.5-flash"
	geminiPath := "/v1beta/models/" + geminiModel + ":streamGenerateContent"
	vertexPath := "/v1beta1/projects/fixture/locations/us-central1/publishers/google/models/" + geminiModel + ":streamGenerateContent"
	cmd := exec.CommandContext(t.Context(), python, filepath.Join("..", "..", "deploy", "data-guard", "test_server.py"), dir, model, peer.URL+"/restricted/v1/chat/completions", peer.URL+"/v1/chat/completions", peer.URL+"/v1/messages", peer.URL+"/v1/responses", peer.URL+geminiPath, peer.URL+vertexPath)
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	var origin string
	if _, err := fmt.Fscanln(pipe, &origin); err != nil {
		t.Fatal(err)
	}
	client, err := dataguard.NewClient(origin, dir)
	if err != nil {
		t.Fatal(err)
	}
	registry := NewProtectedChat(client, egressscope.For, nil, nil)
	keys := credref.Resolver{LookupEnv: func(string) (string, bool) { return "dummy", true }}
	apiKey := &spec.Ref{Ref: "env:TEST"}
	models := []struct {
		name, kind, model string
		block             spec.ModelBlock
	}{
		{"openai-chat", "openai", "gpt-4o-mini", spec.ModelBlock{BaseURL: peer.URL + "/v1", Key: apiKey}},
		{"openai-responses", "openai", "gpt-6.2-sol", spec.ModelBlock{BaseURL: peer.URL + "/v1", Key: apiKey}},
		{"groq", "groq", "llama-3.3-70b-versatile", spec.ModelBlock{BaseURL: peer.URL + "/v1", Key: apiKey}},
		{"anthropic", "anthropic", "claude-sonnet-4-6", spec.ModelBlock{BaseURL: peer.URL, Key: apiKey}},
		{"gemini", "google", geminiModel, spec.ModelBlock{Key: apiKey}},
		{"vertex", "google", geminiModel, spec.ModelBlock{Vertex: &spec.Vertex{Project: "fixture", Location: "us-central1"}}},
	}
	for _, model := range models {
		registry.Declare(model.kind, model.name, model.block, keys)
	}
	host, err := New(Config{Workspace: t.TempDir(), RequirePrimaryPerson: true, ProtectedChat: registry})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = host.Close() }()
	const toolName = "check_weather"
	tool := sdktypes.ToolDef{Name: toolName, Parameters: sdktypes.ParameterSchema{Type: "object", Properties: map[string]sdktypes.PropertyDef{"day": {Type: "string"}}}}
	userMessage := sdktypes.UserMsg(sdktypes.Text("The sky is blue."))
	toolHistory := func(argument string, output sdktypes.ToolOutputPart) sdktypes.ModelMessages {
		return sdktypes.ForModel([]sdktypes.Message{
			userMessage,
			sdktypes.AssistantMsg(sdktypes.ToolCallPart{ID: callID, Name: toolName, Arguments: map[string]any{"day": argument}}),
			sdktypes.ToolResults(sdktypes.ToolOK(callID, output)),
		})
	}
	jsonResult, err := sdktypes.JSON(map[string]string{"forecast": "Clear skies."})
	if err != nil {
		t.Fatal(err)
	}
	privateJSONResult, err := sdktypes.JSON(map[string]string{"contact": private})
	if err != nil {
		t.Fatal(err)
	}
	checks := []struct {
		name    string
		request sdktypes.Request
		redact  bool
	}{
		{"plain_text", sdktypes.Request{Messages: sdktypes.ForModel([]sdktypes.Message{userMessage})}, false},
		{"private_text", sdktypes.Request{Messages: sdktypes.ForModel([]sdktypes.Message{sdktypes.UserMsg(sdktypes.Text(private))})}, true},
		{"text_tool_result", sdktypes.Request{Messages: toolHistory("today", sdktypes.Text("Clear skies.")), Tools: []sdktypes.ToolDef{tool}}, false},
		{"json_tool_result", sdktypes.Request{Messages: toolHistory("today", jsonResult), Tools: []sdktypes.ToolDef{tool}}, false},
		{"private_tool_argument", sdktypes.Request{Messages: toolHistory(private, sdktypes.Text("Clear skies.")), Tools: []sdktypes.ToolDef{tool}}, true},
		{"private_tool_result", sdktypes.Request{Messages: toolHistory("today", sdktypes.Text(private)), Tools: []sdktypes.ToolDef{tool}}, true},
		{"private_json_tool_result", sdktypes.Request{Messages: toolHistory("today", privateJSONResult), Tools: []sdktypes.ToolDef{tool}}, true},
	}
	for _, tc := range models {
		t.Run(tc.name, func(t *testing.T) {
			build := host.cfg.Ext.Providers[tc.name]
			provider, err := build(native.Spec{Name: "test", Model: tc.model})
			if err != nil {
				t.Fatal(err)
			}
			for _, check := range checks {
				t.Run(check.name, func(t *testing.T) {
					before := calls.Load()
					redactedBefore := redactedCalls.Load()
					auditPath := filepath.Join(dir, "audit")
					previousAudit, _ := os.ReadFile(auditPath)
					ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
					defer cancel()
					out, _ := provider.Stream(egressscope.Stored(ctx, "test", "weather"), check.request)
					if out != nil {
						for range out {
						}
					}
					currentAudit, _ := os.ReadFile(auditPath)
					decision := strings.TrimSpace(strings.TrimPrefix(string(currentAudit), string(previousAudit)))
					if got := calls.Load() - before; got != 1 || ctx.Err() != nil {
						t.Fatalf("provider calls=%d want 1; category audit %s", got, decision)
					}
					if check.redact && (!strings.Contains(decision, `"private_email"`) || redactedCalls.Load() != redactedBefore+1) {
						t.Fatalf("expected a redacted provider request; category audit %s", decision)
					}
				})
			}
			if tc.name == "anthropic" || tc.name == "openai-responses" {
				before, redacted := coordinatorCalls.Load(), redactedCalls.Load()
				beforeHistory := historyCalls.Load()
				prompt := entryPrompt + "\n\n" + helperPrompt + "\n\nThe active person is Mira Chen at " + private +
					". Read the private report at https://private.example.invalid/users/mira."
				var tools []sdktypes.ToolDef
				for _, name := range append(append(BuilderTools(), AnalystTools()...), ToolGetContext, ToolOutcome, "person_tools") {
					tools = append(tools, sdktypes.ToolDef{
						Name: name, Description: "Read structured information for " + name + " in a workspace.",
						Parameters: tool.Parameters,
					})
				}
				tools = append(tools, sdktypes.ToolDef{
					Name: "personal_fixture_schema", Description: "Find a sample record.",
					Parameters: sdktypes.ParameterSchema{
						Type:       "object",
						Properties: map[string]sdktypes.PropertyDef{private: {Type: "string"}},
					},
				})
				tools = append(tools, host.githubHistoryTool(runtime.Request{}).Definition())
				messages := []sdktypes.Message{
					sdktypes.SystemMsg(sdktypes.Text(prompt)), sdktypes.UserMsg(sdktypes.Text(slackQuestion)),
				}
				contextResult := contextToolText(ContextResult{
					Origin: "slack",
					Text:   slackQuestion,
					Sources: []ContextSource{
						{Title: "Slack message", URL: slackURL},
					},
				})
				continued := append(messages, sdktypes.AssistantMsg(sdktypes.ToolCallPart{
					ID: callID, Name: ToolGetContext, Arguments: map[string]any{"request": "Find recent PR references."},
				}), sdktypes.ToolResults(sdktypes.ToolOK(callID, sdktypes.Text(contextResult))))
				mergeResult := publicMergeText(github.PublicMergeHistory{Merges: []github.PublicMerge{
					{Repository: "owner/project", Number: 73, Title: "[docs] Update the guide", At: time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)},
				}}, githubHistoryDays)
				withHistory := append(append([]sdktypes.Message(nil), messages...), sdktypes.AssistantMsg(sdktypes.ToolCallPart{
					ID: callID, Name: ToolGitHubRecentMerges, Arguments: map[string]any{},
				}), sdktypes.ToolResults(sdktypes.ToolOK(callID, sdktypes.Text(mergeResult))))
				for round, history := range [][]sdktypes.Message{messages, continued, withHistory} {
					ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
					out, _ := provider.Stream(egressscope.Stored(ctx, "test", "weather"), sdktypes.Request{
						Messages: sdktypes.ForModel(history),
						Tools:    tools,
					})
					if out != nil {
						for range out {
						}
					}
					err := ctx.Err()
					cancel()
					if coordinatorCalls.Load() != before+int32(round)+1 || redactedCalls.Load() != redacted+int32(round)+1 || err != nil {
						t.Fatalf("coordinator request %d did not reach the provider with the question and tools intact", round+1)
					}
				}
				if historyCalls.Load() != beforeHistory+1 {
					t.Fatal("the confirmed merge reference did not reach the provider")
				}
			}
		})
	}
	build := func(base string) sdktypes.Provider {
		p, err := host.cfg.ModelKinds.Build("openai", "openai", spec.ModelBlock{BaseURL: peer.URL + base}, func(context.Context) (string, error) { return "dummy", nil })(native.Spec{Name: "routing", Model: "gpt-4o-mini"})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	chain, err := fallback.Of(build("/v1"), build("/restricted/v1"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		text, project     string
		total, restricted int32
	}{
		{"The cirrus layer is visible.", "weather", 1, 1},
		{"A high tide is expected.", "weather", 1, 0},
		{"The cirrus layer is visible at high tide.", "weather", 0, 0},
		{"The cirrus layer is visible to mira@example.invalid.", "weather", 1, 1},
		{"The cirrus layer is visible.", "different-project", 0, 0},
	} {
		before, restricted := calls.Load(), restrictedCalls.Load()
		ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
		stream, _ := chain.Stream(egressscope.Stored(ctx, "test", tc.project), sdktypes.Request{Messages: sdktypes.ForModel([]sdktypes.Message{sdktypes.UserMsg(sdktypes.TextPart{Text: tc.text})})})
		if stream != nil {
			for range stream {
			}
		}
		cancel()
		if calls.Load()-before != tc.total || restrictedCalls.Load()-restricted != tc.restricted {
			t.Fatalf("fallback reached %d peers (%d restricted), want %d (%d restricted)", calls.Load()-before, restrictedCalls.Load()-restricted, tc.total, tc.restricted)
		}
	}

}

func setChatGuardVertexCredentials(t *testing.T, origin string) {
	t.Helper()
	dir := t.TempDir()
	token := filepath.Join(dir, "subject-token")
	if err := os.WriteFile(token, []byte("fixture-subject-token"), 0o600); err != nil {
		t.Fatal(err)
	}
	config, err := json.Marshal(map[string]any{
		"type":               "external_account",
		"audience":           "//iam.googleapis.com/projects/123/locations/global/workloadIdentityPools/fixture/providers/fixture",
		"subject_token_type": "urn:ietf:params:oauth:token-type:jwt",
		"token_url":          origin + "/sts",
		"credential_source":  map[string]string{"file": token},
	})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "adc.json")
	if err := os.WriteFile(path, config, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", path)
}

var _ *ProtectedChat = Config{}.ProtectedChat

func TestProtectedChatRejectsRawRegistrations(t *testing.T) {
	raw := func(native.Spec) (sdktypes.Provider, error) {
		t.Fatal("unexpected model construction")
		return nil, nil
	}
	for name, cfg := range map[string]Config{
		"declared":         {Ext: Extensions{Providers: map[string]native.ProviderFunc{"raw": raw}}},
		"native":           {Ext: Extensions{Native: map[string]NativeModel{"raw": {}}}},
		"workspace":        {ModelKinds: ModelKinds{Build: (*ModelFactories)(nil).WorkspaceModel}},
		"workspace native": {ModelKinds: ModelKinds{BuildNative: (*ModelFactories)(nil).WorkspaceNativeModel}},
		"router":           {Router: func(string) join.Asker { return join.Words }},
		"turn options":     {AgentOptions: []native.Option{native.WithProvider("raw", raw)}},
	} {
		t.Run(name, func(t *testing.T) {
			cfg.RequirePrimaryPerson = true
			cfg.Workspace = t.TempDir()
			if p, err := New(cfg); err == nil {
				_ = p.Close()
				t.Fatal("accepted custom model execution")
			}
		})
	}
}
