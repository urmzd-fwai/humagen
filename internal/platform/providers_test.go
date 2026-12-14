package platform

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/urmzd/humagen-sdk/agent/agenttest"
	"github.com/urmzd/humagen-sdk/agent/provider/anthropic"
	"github.com/urmzd/humagen-sdk/agent/provider/workload/workloadtest"
	sdktypes "github.com/urmzd/humagen-sdk/agent/types"

	"github.com/urmzd/humagen-sdk/orchestration/turn/native"

	"github.com/urmzd/humagen/pkg/credref"
	"github.com/urmzd/humagen/pkg/spec"
)

func TestEveryModelKindBuildsWithItsKey(t *testing.T) {
	keys := credref.Resolver{LookupEnv: func(string) (string, bool) { return "k", true }}
	for _, kind := range []string{"anthropic", "openai", "google", "groq", "fireworks"} {
		b := spec.ModelBlock{Key: &spec.Ref{Ref: "env:K"}}
		p, err := modelProvider(kind, kind, b, keys)(native.Spec{Name: "a", Model: "m"})
		if err != nil || p == nil {
			t.Errorf("%s: %v", kind, err)
		}
	}
	// A local server that speaks the OpenAI API needs no key.
	if p, err := modelProvider("openai", "local", spec.ModelBlock{BaseURL: "http://127.0.0.1:8000/v1"}, keys)(native.Spec{Name: "a", Model: "m"}); err != nil || p == nil {
		t.Errorf("a local openai server: %v", err)
	}
	if _, err := modelProvider("anthropic", "a", spec.ModelBlock{Key: &spec.Ref{Ref: "env:K"}}, credref.Resolver{LookupEnv: func(string) (string, bool) { return "", false }})(native.Spec{Name: "a", Model: "m"}); err == nil {
		t.Error("an unset key built a provider")
	}
}

func TestModelProviderPreservesConfigurationErrors(t *testing.T) {
	keys := credref.Resolver{LookupEnv: func(string) (string, bool) { return "k", true }}
	limit := 128
	b := spec.ModelBlock{Key: &spec.Ref{Ref: "env:K"}, MaxOutputTokens: &limit}
	build := modelProvider("google", "google", b, keys)
	p, err := build(native.Spec{Name: "agent", Model: "gemini-embedding-001"})
	if p != nil || !errors.Is(err, native.ErrInvalid) || !errors.Is(err, sdktypes.ErrInvalidModelConfig) {
		t.Fatalf("provider = %v, error = %v, want a classified model configuration error", p, err)
	}

	rev := native.Revision{
		Name:    "agent",
		Version: "1.0.0",
		Spec: native.Spec{
			Name:     "agent",
			Provider: "google",
			Model:    "gemini-embedding-001",
			Fallbacks: []native.ModelRef{
				{Provider: native.ProviderOffline, Model: "scripted"},
			},
		},
	}
	runner, err := native.New(rev, native.WithProvider("google", build), native.WithScript(agenttest.TextResponse("backup")))
	if err != nil {
		t.Fatal(err)
	}
	result, err := runner.Run(t.Context(), native.Turn{Text: "hello"}, nil)
	if err != nil || result.Text != "backup" {
		t.Fatalf("fallback response = %q, error = %v, want the backup to answer", result.Text, err)
	}
}

// Anthropic takes an output cap on every request. A request carries the most
// its model accepts, not the adapter's 4096, which cut a document written in
// one tool call off and ended the run with nothing.
func TestAnAnthropicRequestCarriesTheModelsOutputLimit(t *testing.T) {
	const model = "claude-sonnet-5-5"
	known, err := anthropic.New(anthropic.Config{APIKey: "k", Model: model})
	if err != nil {
		t.Fatal(err)
	}
	limit := known.Capabilities().MaxOutputTokens
	if limit <= 4096 {
		t.Fatalf("the catalog gives %s an output limit of %d", model, limit)
	}
	sent := make(chan int, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			MaxTokens int `json:"max_tokens"`
		}
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		sent <- body.MaxTokens
		http.Error(w, `{"type":"error","error":{"type":"invalid_request_error","message":"stop"}}`, http.StatusBadRequest)
	}))
	defer srv.Close()
	keys := credref.Resolver{LookupEnv: func(string) (string, bool) { return "k", true }}
	b := spec.ModelBlock{Key: &spec.Ref{Ref: "env:K"}, BaseURL: srv.URL}
	p, err := modelProvider("anthropic", "anthropic", b, keys)(native.Spec{Name: "a", Model: model})
	if err != nil {
		t.Fatal(err)
	}
	out, err := p.Stream(t.Context(), sdktypes.Request{Messages: sdktypes.ForModel([]sdktypes.Message{sdktypes.UserMsg(sdktypes.TextPart{Text: "hi"})})})
	if err == nil {
		for range out {
		}
	}
	select {
	case got := <-sent:
		if got != limit {
			t.Fatalf("max_tokens = %d, want the model's %d", got, limit)
		}
	default:
		t.Fatal("no request reached the provider")
	}
}

// toolsSent answers every request with a refusal and reports what the one
// tool of each request carried as eager_input_streaming.
func toolsSent(t *testing.T) (*httptest.Server, chan any) {
	t.Helper()
	seen := make(chan any, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Tools []map[string]any `json:"tools"`
		}
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		if len(body.Tools) == 1 {
			seen <- body.Tools[0]["eager_input_streaming"]
		}
		http.Error(w, `{"type":"error","error":{"type":"invalid_request_error","message":"stop"}}`, http.StatusBadRequest)
	}))
	t.Cleanup(srv.Close)
	return srv, seen
}

func askWithATool(t *testing.T, p sdktypes.Provider) {
	t.Helper()
	out, err := p.Stream(t.Context(), sdktypes.Request{
		Messages: sdktypes.ForModel([]sdktypes.Message{sdktypes.UserMsg(sdktypes.TextPart{Text: "hi"})}),
		Tools:    []sdktypes.ToolDef{{Name: "write", Parameters: sdktypes.ParameterSchema{Type: "object"}}},
	})
	if err == nil {
		for range out {
		}
	}
}

// A tool's input is asked for as it is written from Anthropic itself, and not
// from a gateway, which may not know the field: one the model block names, or
// one the environment names for the SDK.
func TestToolInputIsStreamedAsWrittenFromAnthropicAndNotFromAGateway(t *testing.T) {
	const model = "claude-sonnet-5-5"
	keys := credref.Resolver{LookupEnv: func(string) (string, bool) { return "k", true }}

	// Anthropic's own address: the request carries the field. The test's
	// server stands in for it without making the block a gateway.
	srv, seen := toolsSent(t)
	own, err := anthropicAdapter(anthropic.Config{APIKey: "k", Model: model}, spec.ModelBlock{}, "", "", anthropic.WithBaseURL(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	askWithATool(t, own)
	select {
	case got := <-seen:
		if got != true {
			t.Fatalf("Anthropic's own address was sent eager_input_streaming = %v, want true", got)
		}
	default:
		t.Fatal("no request with the tool was sent")
	}

	// A gateway the block names.
	srv, seen = toolsSent(t)
	p, err := modelProvider("anthropic", "anthropic", spec.ModelBlock{Key: &spec.Ref{Ref: "env:K"}, BaseURL: srv.URL}, keys)(native.Spec{Name: "a", Model: model})
	if err != nil {
		t.Fatal(err)
	}
	askWithATool(t, p)
	select {
	case got := <-seen:
		if got != nil {
			t.Fatalf("a gateway the block names was sent eager_input_streaming = %v", got)
		}
	default:
		t.Fatal("no request with the tool reached the gateway")
	}

	// A gateway the environment names, with no base_url on the block.
	srv, seen = toolsSent(t)
	t.Setenv("ANTHROPIC_BASE_URL", srv.URL)
	p, err = modelProvider("anthropic", "anthropic", spec.ModelBlock{Key: &spec.Ref{Ref: "env:K"}}, keys)(native.Spec{Name: "a", Model: model})
	if err != nil {
		t.Fatal(err)
	}
	askWithATool(t, p)
	select {
	case got := <-seen:
		if got != nil {
			t.Fatalf("a gateway the environment names was sent eager_input_streaming = %v", got)
		}
	default:
		t.Fatal("no request with the tool reached the gateway the environment names")
	}
}

// bodiesSent answers every request with a refusal and reports each request's
// body.
func bodiesSent(t *testing.T) (*httptest.Server, chan map[string]any) {
	t.Helper()
	seen := make(chan map[string]any, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		seen <- body
		http.Error(w, `{"type":"error","error":{"type":"invalid_request_error","message":"stop"}}`, http.StatusBadRequest)
	}))
	t.Cleanup(srv.Close)
	return srv, seen
}

// ask sends one message and reads the answer to its end.
func ask(t *testing.T, p sdktypes.Provider) {
	t.Helper()
	out, err := p.Stream(t.Context(), sdktypes.Request{Messages: sdktypes.ForModel([]sdktypes.Message{sdktypes.UserMsg(sdktypes.TextPart{Text: "hi"})})})
	if err == nil {
		for range out {
		}
	}
}

// An agent's reasoning effort reaches Anthropic for a model that takes it, as
// output_config.effort with adaptive thinking and never a thinking budget,
// which the newest models refuse. A model that takes no effort, and an agent
// that sets none, are sent neither field.
func TestAnAgentsEffortReachesAnAnthropicRequest(t *testing.T) {
	keys := credref.Resolver{LookupEnv: func(string) (string, bool) { return "k", true }}
	for _, c := range []struct {
		model, effort, want string
	}{
		{"claude-sonnet-5-5", "high", "high"},
		{"claude-sonnet-5-5", "medium", "medium"},
		{"claude-opus-5-5", "high", "high"},
		{"claude-opus-5-5", "medium", "medium"},
		{"claude-sonnet-5-5", "", ""},
		{"claude-opus-5-5", "", ""},
		// Haiku 4.5 takes no effort: the run goes on at the model's default.
		{"claude-haiku-4-5", "high", ""},
		{"claude-haiku-4-5", "", ""},
		// An effort the model does not list is not sent either.
		{"claude-sonnet-5-5", "minimal", ""},
	} {
		t.Run(c.model+"/"+cmp.Or(c.effort, "none"), func(t *testing.T) {
			srv, seen := bodiesSent(t)
			b := spec.ModelBlock{Key: &spec.Ref{Ref: "env:K"}, BaseURL: srv.URL}
			p, err := modelProvider("anthropic", "anthropic", b, keys)(native.Spec{Name: "a", Model: c.model, Effort: c.effort})
			if err != nil {
				t.Fatal(err)
			}
			ask(t, p)
			var body map[string]any
			select {
			case body = <-seen:
			default:
				t.Fatal("no request reached the provider")
			}
			out, _ := body["output_config"].(map[string]any)
			thinking, _ := body["thinking"].(map[string]any)
			t.Logf("output_config = %v, thinking = %v, max_tokens = %v", body["output_config"], body["thinking"], body["max_tokens"])
			if got, _ := out["effort"].(string); got != c.want {
				t.Fatalf("output_config.effort = %q, want %q", got, c.want)
			}
			if _, budget := thinking["budget_tokens"]; budget {
				t.Fatalf("thinking carries a budget: %v", thinking)
			}
			if c.want != "" && thinking["type"] != "adaptive" {
				t.Fatalf("thinking = %v, want adaptive with an effort", thinking)
			}
			if c.want == "" && body["thinking"] != nil {
				t.Fatalf("thinking = %v with no effort sent", body["thinking"])
			}
		})
	}
}

// A model block's max_output_tokens is the output cap of every call its
// models take, on every built-in kind. A model whose own limit is lower is
// sent that limit, since the adapter refuses a cap past it. A block that sets
// none is as before: Anthropic is sent the model's limit, or the adapter's
// 4096 for a model the catalog gives none, and the other kinds are sent no
// cap.
func TestAModelBlocksOutputCapIsSentToEveryKind(t *testing.T) {
	keys := credref.Resolver{LookupEnv: func(string) (string, bool) { return "k", true }}
	tokens := func(n int) *int { return &n }
	// absent is a request that carries no cap.
	const absent = -1
	for _, c := range []struct {
		kind, model string
		set         *int
		field       []string
		want        int
	}{
		{"anthropic", "claude-sonnet-5-5", nil, []string{"max_tokens"}, 128000},
		{"anthropic", "claude-sonnet-5-5", tokens(32000), []string{"max_tokens"}, 32000},
		{"anthropic", "claude-sonnet-5-5", tokens(500000), []string{"max_tokens"}, 128000},
		{"anthropic", "claude-opus-5-5", tokens(1), []string{"max_tokens"}, 1},
		{"anthropic", "claude-haiku-4-5", tokens(100000), []string{"max_tokens"}, 64000},
		{"anthropic", "a-model-the-catalog-does-not-know", nil, []string{"max_tokens"}, 4096},
		{"anthropic", "a-model-the-catalog-does-not-know", tokens(9000), []string{"max_tokens"}, 9000},
		{"openai", "gpt-4o", nil, []string{"max_completion_tokens"}, absent},
		{"openai", "gpt-4o", tokens(2000), []string{"max_completion_tokens"}, 2000},
		{"openai", "gpt-4o", tokens(99999), []string{"max_completion_tokens"}, 16384},
		{"openai", "a-local-model", tokens(50000), []string{"max_completion_tokens"}, 50000},
		{"groq", "llama-3.3-70b-versatile", nil, []string{"max_completion_tokens"}, absent},
		{"groq", "llama-3.3-70b-versatile", tokens(2000), []string{"max_completion_tokens"}, 2000},
		{"google", "gemini-2.5-pro", nil, []string{"generationConfig", "maxOutputTokens"}, absent},
		{"google", "gemini-2.5-pro", tokens(2000), []string{"generationConfig", "maxOutputTokens"}, 2000},
		{"google", "gemini-2.5-pro", tokens(99999), []string{"generationConfig", "maxOutputTokens"}, 65536},
		{"google", "a-model-the-catalog-does-not-know", tokens(1 << 40), []string{"generationConfig", "maxOutputTokens"}, math.MaxInt32},
	} {
		name := c.kind + "/" + c.model + "/unset"
		if c.set != nil {
			name = fmt.Sprintf("%s/%s/%d", c.kind, c.model, *c.set)
		}
		t.Run(name, func(t *testing.T) {
			srv, seen := bodiesSent(t)
			b := spec.ModelBlock{Key: &spec.Ref{Ref: "env:K"}, BaseURL: srv.URL, MaxOutputTokens: c.set}
			if c.kind == "google" {
				// The google kind takes no base_url: the SDK reads its address
				// from the environment.
				b.BaseURL = ""
				t.Setenv("GOOGLE_GEMINI_BASE_URL", srv.URL)
			}
			p, err := modelProvider(c.kind, c.kind, spec.ModelDefaults(c.kind, b), keys)(native.Spec{Name: "a", Model: c.model})
			if err != nil {
				t.Fatal(err)
			}
			ask(t, p)
			var at any
			select {
			case body := <-seen:
				at = body
			default:
				t.Fatal("no request reached the provider")
			}
			for _, k := range c.field {
				m, _ := at.(map[string]any)
				at = m[k]
			}
			got := absent
			if n, ok := at.(float64); ok {
				got = int(n)
			} else if at != nil {
				t.Fatalf("%s = %v", strings.Join(c.field, "."), at)
			}
			if got != c.want {
				t.Fatalf("%s = %d, want %d (-1 is no cap sent)", strings.Join(c.field, "."), got, c.want)
			}
		})
	}
}

// A declared model block that allows native web search builds a provider
// that sends the provider's own search tool when the platform asks for it:
// Anthropic's web search tool with its use cap, and Gemini's grounding with
// Google Search. The OpenAI adapter cannot send one, so asking it is an
// error, and the platform never asks it (platform's
// TestNativeWebSearchReplacesTheWebSearchToolOnlyWhereAllowedAndSupported).
func TestANativeWebSearchReachesEachProvidersRequest(t *testing.T) {
	keys := credref.Resolver{LookupEnv: func(string) (string, bool) { return "k", true }}
	tools := []sdktypes.ServerTool{sdktypes.WebSearchTool(5)}
	for _, c := range []struct{ kind, model string }{
		{"anthropic", "claude-sonnet-5-5"},
		{"google", "gemini-3-flash-preview"},
	} {
		t.Run(c.kind, func(t *testing.T) {
			srv, seen := bodiesSent(t)
			b := spec.ModelBlock{Key: &spec.Ref{Ref: "env:K"}, BaseURL: srv.URL, NativeTools: []string{spec.NativeWebSearch}}
			if c.kind == "google" {
				b.BaseURL = ""
				t.Setenv("GOOGLE_GEMINI_BASE_URL", srv.URL)
			}
			n := DeclaredNativeModel(b, (*ModelFactories)(nil).DeclaredModel(c.kind, c.kind, b, keys))
			if !slices.Equal(n.Allowed, []string{spec.NativeWebSearch}) {
				t.Fatalf("allowed = %v", n.Allowed)
			}
			p, err := n.Build(tools)(native.Spec{Name: "a", Model: c.model})
			if err != nil {
				t.Fatal(err)
			}
			ask(t, p)
			var body map[string]any
			select {
			case body = <-seen:
			default:
				t.Fatal("no request reached the provider")
			}
			raw, _ := json.Marshal(body["tools"])
			t.Logf("%s tools = %s", c.kind, raw)
			list, _ := body["tools"].([]any)
			found := false
			for _, tool := range list {
				m, _ := tool.(map[string]any)
				switch c.kind {
				case "anthropic":
					if typ, _ := m["type"].(string); strings.HasPrefix(typ, "web_search") {
						found = m["max_uses"] == float64(5)
					}
				case "google":
					if _, ok := m["googleSearch"]; ok {
						found = true
					}
				}
			}
			if !found {
				t.Fatalf("the %s request carries no native web search: %s", c.kind, raw)
			}
			// The same block built for a turn without native tools sends none.
			srv2, seen2 := bodiesSent(t)
			if c.kind == "google" {
				t.Setenv("GOOGLE_GEMINI_BASE_URL", srv2.URL)
			} else {
				b.BaseURL = srv2.URL
			}
			plain, err := modelProvider(c.kind, c.kind, b, keys)(native.Spec{Name: "a", Model: c.model})
			if err != nil {
				t.Fatal(err)
			}
			ask(t, plain)
			if body := <-seen2; body["tools"] != nil {
				raw, _ := json.Marshal(body["tools"])
				t.Fatalf("a turn without native tools sent %s", raw)
			}
		})
	}
	t.Run("openai", func(t *testing.T) {
		b := spec.ModelBlock{Key: &spec.Ref{Ref: "env:K"}, NativeTools: []string{spec.NativeWebSearch}}
		if _, err := (*ModelFactories)(nil).DeclaredModel("openai", "openai", b, keys)(tools)(native.Spec{Name: "a", Model: "gpt-5"}); err == nil || !strings.Contains(err.Error(), "cannot send native tools") {
			t.Fatalf("the openai provider built with a native tool: %v", err)
		}
	})
}

// A model with a workload identity sends no key. Its turns share one access
// token: the SDK exchanges the metadata server's ID token once, and every
// turn's request carries the bearer token it got back.
func TestAWorkloadIdentityModelSendsTheExchangedToken(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "sk-ant-env-must-not-be-used")
	md := workloadtest.NewMetadata(t)
	var (
		mu        sync.Mutex
		exchanges []map[string]any
		auth      []string
		keys      []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.URL.Path == "/v1/oauth/token" {
			var body map[string]any
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &body)
			exchanges = append(exchanges, body)
			_, _ = fmt.Fprintf(w, `{"access_token":"sk-ant-oat01-test-%d","token_type":"Bearer","expires_in":3600}`, len(exchanges))
			return
		}
		auth = append(auth, r.Header.Get("Authorization"))
		keys = append(keys, r.Header.Get("X-Api-Key"))
		http.Error(w, `{"type":"error","error":{"type":"invalid_request_error","message":"stop"}}`, http.StatusBadRequest)
	}))
	defer srv.Close()

	w := &spec.WorkloadIdentity{Source: spec.WorkloadSourceGCP, FederationRule: "fdrl_placeholder", Organization: "00000000-0000-0000-0000-000000000000", Workspace: "wrkspc_placeholder"}
	id, err := workloadIdentity("anthropic", spec.ModelBlock{WorkloadIdentity: w}, md.URL)
	if err != nil {
		t.Fatal(err)
	}
	// The spec refuses base_url beside workload_identity; the test's server
	// stands in for Anthropic's own address.
	b := spec.ModelBlock{BaseURL: srv.URL, WorkloadIdentity: w}
	noKey := func(context.Context) (string, error) { return "", nil }
	build := modelProviderKey("anthropic", "anthropic", b, noKey, id, nil, nil)
	for range 2 {
		p, err := build(native.Spec{Name: "a", Model: "claude-sonnet-5-5"})
		if err != nil {
			t.Fatal(err)
		}
		out, err := p.Stream(t.Context(), sdktypes.Request{Messages: sdktypes.ForModel([]sdktypes.Message{sdktypes.UserMsg(sdktypes.TextPart{Text: "hi"})})})
		if err == nil {
			for range out {
			}
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(exchanges) != 1 || len(auth) == 0 {
		t.Fatalf("exchanges = %d, requests = %d", len(exchanges), len(auth))
	}
	for i := range auth {
		if auth[i] != "Bearer sk-ant-oat01-test-1" || keys[i] != "" {
			t.Fatalf("request %d: authorization %q, key %q", i, auth[i], keys[i])
		}
	}
	ex := exchanges[0]
	if ex["assertion"] != md.Tokens()[0] || ex["federation_rule_id"] != "fdrl_placeholder" || ex["workspace_id"] != "wrkspc_placeholder" {
		t.Fatalf("exchange = %v", ex)
	}
	if got := md.Audiences(); got[0] != spec.AnthropicAudience {
		t.Fatalf("audience = %v, want Anthropic's own address by default", got)
	}
}

// Both kinds build from a workload identity block with no key, from the
// metadata server or a token file, and Health has no key to check.
func TestEveryWorkloadIdentityKindBuilds(t *testing.T) {
	none := credref.Resolver{LookupEnv: func(string) (string, bool) { return "", false }}
	for name, c := range map[string]struct {
		kind string
		w    spec.WorkloadIdentity
	}{
		"anthropic on gcp":  {"anthropic", spec.WorkloadIdentity{Source: "gcp", FederationRule: "fdrl_x", Organization: "o"}},
		"anthropic, a file": {"anthropic", spec.WorkloadIdentity{Source: "file", TokenFile: "/var/run/secrets/tokens/anthropic", FederationRule: "fdrl_x", Organization: "o"}},
		"openai on gcp":     {"openai", spec.WorkloadIdentity{Source: "gcp", IdentityProvider: "idp_x", ServiceAccount: "sa_x"}},
		"openai, a file":    {"openai", spec.WorkloadIdentity{Source: "file", TokenFile: "/var/run/secrets/tokens/openai", IdentityProvider: "idp_x", ServiceAccount: "sa_x"}},
	} {
		b := spec.ModelBlock{WorkloadIdentity: &c.w}
		if p, err := modelProvider(c.kind, c.kind, b, none)(native.Spec{Name: "a", Model: "m"}); err != nil || p == nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A block the spec would refuse fails when a turn asks for it.
	bad := spec.ModelBlock{WorkloadIdentity: &spec.WorkloadIdentity{Source: "gcp", Organization: "o"}}
	if _, err := modelProvider("anthropic", "a", bad, none)(native.Spec{Name: "a", Model: "m"}); err == nil {
		t.Error("a workload identity with no federation rule built a provider")
	}
}
