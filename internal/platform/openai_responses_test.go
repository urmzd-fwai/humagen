package platform

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/urmzd/humagen-sdk/agent/provider/catalog"
	"github.com/urmzd/humagen-sdk/agent/provider/openai"
	"github.com/urmzd/humagen-sdk/agent/provider/workload"
	sdktypes "github.com/urmzd/humagen-sdk/agent/types"
	"github.com/urmzd/humagen-sdk/orchestration/turn/native"

	"github.com/urmzd/humagen/pkg/credref"
	"github.com/urmzd/humagen/pkg/spec"
)

// openaiCall is one request a fake OpenAI server was sent.
type openaiCall struct {
	path, auth, org string
	body            map[string]any
}

// fakeOpenAI answers OpenAI's token exchange with an access token and
// refuses every other request, which it records.
type fakeOpenAI struct {
	*httptest.Server
	mu        sync.Mutex
	exchanges int
	calls     []openaiCall
}

func newFakeOpenAI(t *testing.T) *fakeOpenAI {
	t.Helper()
	f := &fakeOpenAI{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if r.URL.Path == "/oauth/token" {
			f.exchanges++
			_, _ = io.WriteString(w, `{"access_token":"oai-access-test","issued_token_type":"urn:ietf:params:oauth:token-type:access_token","token_type":"Bearer","expires_in":3600}`)
			return
		}
		var body map[string]any
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		f.calls = append(f.calls, openaiCall{path: r.URL.Path, auth: r.Header.Get("Authorization"), org: r.Header.Get("OpenAI-Organization"), body: body})
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"error":{"message":"stop","type":"invalid_request_error"}}`)
	}))
	t.Cleanup(f.Close)
	return f
}

// only is the one request f was sent.
func (f *fakeOpenAI) only(t *testing.T) openaiCall {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.calls) != 1 {
		t.Fatalf("the server was sent %d requests, want 1: %+v", len(f.calls), f.calls)
	}
	return f.calls[0]
}

// toFake sends every request, whatever its host, to the fake server, so
// OpenAI's own addresses (the API and the token exchange) reach it.
type toFake struct{ target *url.URL }

func (t toFake) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.URL.Scheme, r.URL.Host, r.Host = t.target.Scheme, t.target.Host, t.target.Host
	return http.DefaultTransport.RoundTrip(r)
}

func (f *fakeOpenAI) client(t *testing.T) *http.Client {
	t.Helper()
	u, err := url.Parse(f.URL)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Client{Transport: toFake{u}}
}

func TestFireworksRequiresOneCredential(t *testing.T) {
	for _, cfg := range []openai.Config{
		{Model: "glm-5p3-flash"},
		{Model: "glm-5p3-flash", APIKey: "key", Identity: &workload.Identity{}},
	} {
		if _, err := openaiAdapter(KindFireworks, cfg, spec.ModelBlock{WorkloadIdentity: &spec.WorkloadIdentity{}}, "", nil); err == nil {
			t.Fatal("accepted missing or conflicting Fireworks credentials")
		}
	}
}

// askWithAToolErr sends one message offering one tool and returns the error
// the call ended with.
func askWithAToolErr(t *testing.T, p sdktypes.Provider) error {
	t.Helper()
	out, err := p.Stream(t.Context(), sdktypes.Request{
		Messages: sdktypes.ForModel([]sdktypes.Message{sdktypes.UserMsg(sdktypes.TextPart{Text: "hi"})}),
		Tools:    []sdktypes.ToolDef{{Name: "write", Parameters: sdktypes.ParameterSchema{Type: "object"}}},
	})
	if err != nil {
		return err
	}
	for d := range out {
		if e, ok := d.(sdktypes.ErrorDelta); ok {
			err = e.Error
		}
	}
	return err
}

// A model that calls tools only through the Responses API, such as
// gpt-6.2-sol, is served there: a turn with tools is sent to /responses with
// the key, the environment's headers and the block's output cap, and its
// failure is counted. Chat Completions would refuse its tools before sending
// anything. A model Chat Completions serves with tools stays there.
func TestAResponsesOnlyOpenAIModelIsServedByTheResponsesAPI(t *testing.T) {
	if got := catalog.MustLookup("openai", "gpt-6.2-sol").ChatCompletionsTools; got != sdktypes.ChatToolsResponsesOnly {
		t.Fatalf("the catalog gives gpt-6.2-sol the tool rule %q; this test needs a Responses-only model", got)
	}
	if got := catalog.MustLookup("openai", "gpt-5.1").ChatCompletionsTools; got == sdktypes.ChatToolsResponsesOnly {
		t.Fatalf("the catalog gives gpt-5.1 the tool rule %q; this test needs a Chat Completions model", got)
	}
	t.Setenv("OPENAI_ORG_ID", "org-from-env")
	keys := credref.Resolver{LookupEnv: func(string) (string, bool) { return "sk-test", true }}
	capped := 2000
	for _, c := range []struct {
		model, path, capField string
	}{
		{"gpt-6.2-sol", "/responses", "max_output_tokens"},
		{"gpt-5.1", "/chat/completions", "max_completion_tokens"},
		{"local-uncatalogued", "/chat/completions", "max_completion_tokens"},
	} {
		t.Run(c.model, func(t *testing.T) {
			f := newFakeOpenAI(t)
			w, _ := newTestWatch()
			b := spec.ModelBlock{Key: &spec.Ref{Ref: "env:K"}, BaseURL: f.URL, MaxOutputTokens: &capped}
			p, err := w.modelProvider("openai", "openai", b, keys)(native.Spec{Name: "a", Model: c.model})
			if err != nil {
				t.Fatal(err)
			}
			if err := askWithAToolErr(t, p); errors.Is(err, sdktypes.ErrInvalidModelConfig) {
				t.Fatalf("refused before sending: %v", err)
			}
			got := f.only(t)
			if got.path != c.path || got.auth != "Bearer sk-test" || got.org != "org-from-env" {
				t.Fatalf("sent to %s with authorization %q and organization %q, want %s with the key and the environment's organization", got.path, got.auth, got.org, c.path)
			}
			if tools, _ := got.body["tools"].([]any); len(tools) != 1 {
				t.Fatalf("tools = %v", got.body["tools"])
			}
			if n, _ := got.body[c.capField].(float64); int(n) != capped {
				t.Fatalf("%s = %v, want %d", c.capField, got.body[c.capField], capped)
			}
			if n := failures(t, w)["openai/invalid_request"]; n != 1 {
				t.Fatalf("failures = %v, want one invalid_request for openai", failures(t, w))
			}
		})
	}
}

// A Responses-only model with a workload identity is served by the Responses
// API at OpenAI's own address with the exchanged token, and with no
// organization header from the environment, which belongs to a key.
func TestAWorkloadIdentityResponsesModelSendsTheExchangedToken(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "sk-env-must-not-be-used")
	t.Setenv("OPENAI_ORG_ID", "org-from-env")
	tokenFile := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(tokenFile, []byte("projected.token.value\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	wi := &spec.WorkloadIdentity{Source: spec.WorkloadSourceFile, TokenFile: tokenFile, IdentityProvider: "idp_x", ServiceAccount: "sa_x"}
	b := spec.ModelBlock{WorkloadIdentity: wi}
	id, err := workloadIdentity("openai", b, "")
	if err != nil {
		t.Fatal(err)
	}
	f := newFakeOpenAI(t)
	p, err := openaiAdapter(KindOpenAI, openai.Config{Identity: id, Model: "gpt-6.2-sol"}, b, "", f.client(t))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := p.(*openai.ResponsesAdapter); !ok {
		t.Fatalf("built %T, want the Responses adapter", p)
	}
	if err := askWithAToolErr(t, p); errors.Is(err, sdktypes.ErrInvalidModelConfig) {
		t.Fatalf("refused before sending: %v", err)
	}
	got := f.only(t)
	if f.exchanges != 1 || got.path != "/v1/responses" || got.auth != "Bearer oai-access-test" || got.org != "" {
		t.Fatalf("exchanges = %d; sent to %s with authorization %q and organization %q", f.exchanges, got.path, got.auth, got.org)
	}
}

// Every model of the built-in chain is built the way a turn builds it and
// takes a request with tools: each built-in agent has tools, so a model whose
// adapter refuses them before sending is a dead hop in every chain.
func TestEveryBuiltinChainModelTakesARequestWithTools(t *testing.T) {
	keys := credref.Resolver{LookupEnv: func(string) (string, bool) { return "k", true }}
	for _, ref := range BuiltinChain {
		t.Run(ref.Provider+"/"+ref.Model, func(t *testing.T) {
			srv, seen := bodiesSent(t)
			b := spec.ModelBlock{Key: &spec.Ref{Ref: "env:K"}, BaseURL: srv.URL}
			if ref.Provider == "google" {
				// The google kind takes no base_url: the SDK reads its address
				// from the environment.
				b.BaseURL = ""
				t.Setenv("GOOGLE_GEMINI_BASE_URL", srv.URL)
			}
			w, _ := newTestWatch()
			p, err := w.modelProvider(ref.Provider, ref.Provider, spec.ModelDefaults(ref.Provider, b), keys)(native.Spec{Name: "a", Model: ref.Model, Effort: "medium"})
			if err != nil {
				t.Fatal(err)
			}
			if err := askWithAToolErr(t, p); errors.Is(err, sdktypes.ErrInvalidModelConfig) {
				t.Fatalf("refused a request with tools before sending it: %v", err)
			}
			select {
			case body := <-seen:
				if _, ok := body["tools"]; !ok {
					t.Fatalf("the request carried no tools: %v", body)
				}
			default:
				t.Fatal("no request reached the provider")
			}
		})
	}
}

func TestFireworksUsesOwnCatalog(t *testing.T) {
	b := spec.ModelDefaults(KindFireworks, spec.ModelBlock{})
	if b.BaseURL != "https://api.fireworks.ai/inference/v1" || b.Key.Ref != "env:FIREWORKS_API_KEY" {
		t.Fatalf("defaults: %+v", b)
	}
	t.Setenv("OPENAI_ORG_ID", "other")
	for _, model := range []sdktypes.ModelID{"glm-5p3-flash", "GLM-5P3-FLASH", "accounts/fireworks/models/glm-5p3-flash", "accounts/fireworks/models/GLM-5P3-FLASH", "accounts/custom/deployments/private"} {
		fake := newFakeOpenAI(t)
		p, err := openaiAdapter(KindFireworks, openai.Config{APIKey: "test", Model: model}, b, "", fake.client(t))
		if err != nil {
			t.Fatal(err)
		}
		caps := p.(sdktypes.CapabilityReporter).Capabilities()
		want := "accounts/fireworks/models/glm-5p3-flash"
		if model == "accounts/custom/deployments/private" {
			want = string(model)
		} else if !caps.Known || caps.Provider != KindFireworks {
			t.Fatalf("catalog: %+v", caps)
		}
		_ = askWithAToolErr(t, p)
		call := fake.only(t)
		if call.body["model"] != want || call.auth != "Bearer test" || call.org != "" || call.path != "/inference/v1/chat/completions" {
			t.Fatalf("unexpected Fireworks request: %+v", call)
		}
		if _, sent := call.body["reasoning_effort"]; sent {
			t.Fatalf("%s: sent an effort no agent asked for: %+v", model, call.body)
		}
	}
	if checkProviderShape(ModelProvider{Kind: KindFireworks}) == nil {
		t.Fatal("accepted missing workspace key")
	}
	if err := checkProviderShape(ModelProvider{Kind: KindFireworks, KeyStored: true}); err != nil {
		t.Fatal(err)
	}
}

// An agent's reasoning effort reaches Fireworks as reasoning_effort when the
// catalog lists it for the model, and is dropped otherwise: for an effort the
// model does not take, a custom deployment the catalog does not know, and any
// kind but fireworks.
func TestFireworksSendsTheEffortTheCatalogLists(t *testing.T) {
	b := spec.ModelDefaults(KindFireworks, spec.ModelBlock{})
	for _, c := range []struct {
		kind   string
		model  sdktypes.ModelID
		effort string
		want   any
	}{
		{KindFireworks, "glm-5p3-flash", "high", "high"},
		{KindFireworks, "GLM-5P3-FLASH", "low", "low"},
		{KindFireworks, "glm-5p3-flash", "none", nil},
		{KindFireworks, "glm-5p3-flash", "", nil},
		{KindFireworks, "accounts/custom/deployments/private", "high", nil},
		{KindOpenAI, "gpt-5-mini", "high", nil},
	} {
		fake := newFakeOpenAI(t)
		p, err := openaiAdapter(c.kind, openai.Config{APIKey: "test", Model: c.model}, b, c.effort, fake.client(t))
		if err != nil {
			t.Fatalf("%s %s %q: %v", c.kind, c.model, c.effort, err)
		}
		_ = askWithAToolErr(t, p)
		if got := fake.only(t).body["reasoning_effort"]; got != c.want {
			t.Errorf("%s %s %q: reasoning_effort = %v, want %v", c.kind, c.model, c.effort, got, c.want)
		}
	}
}
