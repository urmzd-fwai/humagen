package platform

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"os"
	"slices"
	"strings"

	"cloud.google.com/go/auth/credentials"
	anthropicoption "github.com/anthropics/anthropic-sdk-go/option"
	openaioption "github.com/openai/openai-go/v3/option"
	"github.com/urmzd/humagen-sdk/agent/provider/anthropic"
	"github.com/urmzd/humagen-sdk/agent/provider/catalog"
	"github.com/urmzd/humagen-sdk/agent/provider/google"
	"github.com/urmzd/humagen-sdk/agent/provider/openai"
	"github.com/urmzd/humagen-sdk/agent/provider/retry"
	"github.com/urmzd/humagen-sdk/agent/provider/workload"
	sdktypes "github.com/urmzd/humagen-sdk/agent/types"
	"github.com/urmzd/humagen-sdk/orchestration/turn/native"
	"github.com/urmzd/humagen/internal/dataguard"
	"github.com/urmzd/humagen/pkg/credref"
	"github.com/urmzd/humagen/pkg/spec"
)

// The model kinds are built on the Humagen SDK's adapters, as the SDK's
// built-in providers are, so a workspace model named like a built-in behaves
// like it: Anthropic sends prompt cache breakpoints (the short lifetime the
// SDK uses by default) and Google reaches Gemini or Vertex AI. A local server
// that speaks the OpenAI API is openai, and so is groq, whose block arrives
// with Groq's base URL and key filled in (spec.ModelDefaults). When the SDK
// exposes its provider construction (an Endpoint with a key function), this
// file becomes a call to it.

// modelProvider builds a built-in model kind. The key is read when an agent
// is built, which is every turn, and is held only by the adapter that turn
// uses.
func modelProvider(kind, name string, b spec.ModelBlock, keys credref.Resolver) native.ProviderFunc {
	return (*ModelFactories)(nil).modelProvider(kind, name, b, keys)
}

// modelProvider is the package's modelProvider with each failed call
// reported by w.
func (w *ModelFactories) modelProvider(kind, name string, b spec.ModelBlock, keys credref.Resolver) native.ProviderFunc {
	return w.DeclaredModel(kind, name, b, keys)(nil)
}

// DeclaredModel builds a declared model block's provider for a turn that
// sends tools as native tools, none for a nil list. The block's workload
// identity is built once, so the provider with and without native tools
// shares one access token. Each failed call is reported by w.
func (w *ModelFactories) DeclaredModel(kind, name string, b spec.ModelBlock, keys credref.Resolver) func(tools []sdktypes.ServerTool) native.ProviderFunc {
	id, err := workloadIdentity(kind, b, "")
	if id != nil && w != nil && w.protection != nil {
		if exchange := dataguard.NewWorkloadExchange(kind, id); exchange != nil {
			id.Source = exchange
		}
	}
	return func(tools []sdktypes.ServerTool) native.ProviderFunc {
		if err != nil {
			return func(s native.Spec) (sdktypes.Provider, error) {
				return nil, fmt.Errorf("%w: agent %q asks for the %s provider: %v", native.ErrInvalid, s.Name, name, err)
			}
		}
		return modelProviderKey(kind, name, b, refKey(b, keys), id, w, tools)
	}
}

// nativeModel is a declared model block as its native tools need it: what
// it allows, and build, which makes the provider with tools sent as native
// tools.
func DeclaredNativeModel(b spec.ModelBlock, build func(tools []sdktypes.ServerTool) native.ProviderFunc) NativeModel {
	return NativeModel{Allowed: slices.Clone(b.NativeTools), Build: build}
}

// workloadIdentity is the SDK identity a model block's workload_identity
// asks for, or nil for a block that has none. It is built once per declared
// model, so every turn's adapter shares one access token. metadataURL is the
// Google metadata server, empty for its own address; a test passes a fake.
func workloadIdentity(kind string, b spec.ModelBlock, metadataURL string) (*workload.Identity, error) {
	w := b.WorkloadIdentity
	if w == nil {
		return nil, nil
	}
	id := &workload.Identity{
		FederationRule:   w.FederationRule,
		Organization:     w.Organization,
		ServiceAccount:   w.ServiceAccount,
		Workspace:        w.Workspace,
		IdentityProvider: w.IdentityProvider,
	}
	switch w.Source {
	case spec.WorkloadSourceGCP:
		src, err := workload.NewGCP(workload.GCPConfig{Audience: w.AudienceFor(kind), MetadataURL: metadataURL})
		if err != nil {
			return nil, err
		}
		id.Source = src
	case spec.WorkloadSourceFile:
		id.Source = workload.File(w.TokenFile)
	default:
		return nil, fmt.Errorf("workload_identity: source is gcp or file")
	}
	return id, nil
}

// refKey reads a declared model's key reference with keys; a model with no
// reference has no key.
func refKey(b spec.ModelBlock, keys credref.Resolver) KeyFunc {
	return func(ctx context.Context) (string, error) {
		if !b.Key.Set() {
			return "", nil
		}
		return keys.Resolve(ctx, b.Key.Ref)
	}
}

// WorkspaceModel builds a provider a workspace's administrators set up
// (ModelKinds.Build), with its key read by the platform and each
// failed call reported by w.
func (w *ModelFactories) WorkspaceModel(kind, name string, b spec.ModelBlock, key KeyFunc) native.ProviderFunc {
	return modelProviderKey(kind, name, spec.ModelDefaults(kind, b), key, nil, w, nil)
}

// WorkspaceNativeModel is WorkspaceModel with tools sent as native tools
// (ModelKinds.BuildNative).
func (w *ModelFactories) WorkspaceNativeModel(kind, name string, b spec.ModelBlock, key KeyFunc, tools []sdktypes.ServerTool) native.ProviderFunc {
	return modelProviderKey(kind, name, spec.ModelDefaults(kind, b), key, nil, w, tools)
}

// anthropicAdapter builds the adapter an Anthropic model block asks for.
// effort is the agent's reasoning effort, empty for the model's default.
// envBaseURL is the address the SDK reads from ANTHROPIC_BASE_URL when the
// block names none. more is added last, for a test that points the adapter at
// its own server.
func anthropicAdapter(cfg anthropic.Config, b spec.ModelBlock, effort, envBaseURL string, more ...anthropic.Option) (*anthropic.Adapter, error) {
	var opts []anthropic.Option
	if b.BaseURL != "" {
		opts = append(opts, anthropic.WithBaseURL(b.BaseURL))
	}
	if eagerToolInput(b, envBaseURL) {
		opts = append(opts, anthropic.WithEagerToolInput())
	}
	opts = append(opts, more...)
	a, err := anthropic.New(cfg, opts...)
	if err != nil {
		return nil, err
	}
	// What the model allows decides the rest, so the adapter is built once
	// to read it and once more with what it adds.
	caps, n := a.Capabilities(), len(opts)
	// Anthropic takes an output cap on every request, and the adapter sends
	// 4096 tokens when it is given none: a document written in one tool call,
	// or the thinking before it, is cut off there and the run ends with
	// nothing. The cap is the block's max_output_tokens, or else the most the
	// model accepts, as it is for a provider that takes none. A budget is
	// settled after each call, so one call may pass it by up to this much
	// output. With neither, a model the catalog gives no limit for keeps the
	// adapter's 4096.
	limit := caps.MaxOutputTokens
	if n, set := outputCap(b, limit); set {
		limit = n
	}
	if limit > 0 {
		opts = append(opts, anthropic.WithMaxTokens(int64(limit)))
	}
	// The agent's effort is sent as output_config.effort with adaptive
	// thinking, to a model that lists it. The platform keeps an effort only
	// for such a model (resolveModel), and the adapter refuses every request
	// that carries one its model does not take, so any other runs at the
	// model's default here too.
	if effort != "" && caps.Supports(sdktypes.CapReasoningEffort) && slices.Contains(caps.ReasoningEfforts, effort) {
		opts = append(opts, anthropic.WithReasoningEffort(effort))
	}
	if caps.Supports(sdktypes.CapPromptCacheMarkers) {
		opts = append(opts, anthropic.WithPromptCachePolicy(anthropic.DefaultPromptCachePolicy(native.PromptCacheShort)))
	}
	if len(opts) > n {
		return anthropic.New(cfg, opts...)
	}
	return a, nil
}

// openaiAdapter builds the adapter an OpenAI model block asks for. A server
// that speaks the OpenAI API uses OpenAI's catalog unless it is Fireworks.
// A model the catalog says calls tools only through the Responses API,
// such as gpt-6.2-sol, is served there for every request: Chat Completions
// refuses its tools before the request is sent, and every built-in agent has
// tools. Any other model stays on Chat Completions. This is the choice the Humagen SDK's
// provider.Build makes, which Humagen cannot call: it takes no workload
// identity. Both adapters take the same Config and options, so the identity,
// address, environment headers and output cap reach either. effort is the
// agent's reasoning effort, sent only to Fireworks. more is added last, for a
// test that points the adapter at its own server.
func openaiAdapter(kind string, cfg openai.Config, b spec.ModelBlock, effort string, more ...openai.Option) (sdktypes.Provider, error) {
	var opts []openai.Option
	vendor := sdktypes.ProviderName(KindOpenAI)
	if kind == KindFireworks {
		vendor = KindFireworks
		opts = append(opts, openai.WithBaseURL(spec.FireworksBaseURL))
		if (cfg.APIKey == "" && b.WorkloadIdentity == nil) || cfg.Identity != nil {
			return nil, errors.New("fireworks requires its own API key")
		}
		const prefix = "accounts/fireworks/models/"
		// Look up the short catalog ID, but send the full serverless resource
		// name. Serverless IDs are lowercase, so GLM-5P3-FLASH is glm-5p3-flash.
		// A custom ID, such as accounts/me/deployments/abc, is sent as given.
		model := string(cfg.Model)
		if len(model) >= len(prefix) && strings.EqualFold(model[:len(prefix)], prefix) {
			model = model[len(prefix):]
		}
		if model != "" && !strings.ContainsAny(model, "/#") {
			model = strings.ToLower(model)
			cfg.Model = sdktypes.ModelID(model)
			opts = append(opts, openai.WithRequestOptions(openaioption.WithJSONSet("model", prefix+model)))
		}
		// The agent's effort is sent as reasoning_effort to a model the
		// catalog lists it for. Any other model runs at its default.
		if caps, ok := catalog.Lookup(KindFireworks, string(cfg.Model)); ok && effort != "" &&
			caps.Supports(sdktypes.CapReasoningEffort) && slices.Contains(caps.ReasoningEfforts, effort) {
			opts = append(opts, openai.WithReasoningEffort(effort))
		}
		opts = append(opts, openai.WithProviderName(kind), openai.WithRequestOptions(openaioption.WithHeaderDel("OpenAI-Organization"), openaioption.WithHeaderDel("OpenAI-Project")))
	} else {
		opts = append(opts, openai.WithBaseURL(cmp.Or(b.BaseURL, native.DefaultOpenAIBaseURL)))
	}
	// Sent as max_completion_tokens, or max_output_tokens to the Responses
	// API.
	if n, set := outputCap(b, outputLimit(vendor, string(cfg.Model))); set {
		opts = append(opts, openai.WithMaxTokens(int64(n)))
	}
	opts = append(opts, more...)
	a, err := openai.New(cfg, opts...)
	if err != nil {
		return nil, err
	}
	if a.Capabilities().ChatCompletionsTools == sdktypes.ChatToolsResponsesOnly {
		return openai.NewResponses(cfg, opts...)
	}
	return a, nil
}

// outputCap is the output cap a model block sets (max_output_tokens) for a
// model whose own limit is limit, which is zero for a model the catalog gives
// none. A block serves many models, and an adapter refuses a cap past its
// model's limit before any request is sent, so the cap is held to that limit.
// It reports false for a block that sets no cap.
func outputCap(b spec.ModelBlock, limit int) (int, bool) {
	if b.MaxOutputTokens == nil {
		return 0, false
	}
	n := *b.MaxOutputTokens
	if limit > 0 && n > limit {
		n = limit
	}
	return n, true
}

// outputLimit is the most output tokens the catalog says model takes behind
// a provider of kind, as the adapter of that kind reads it. Zero is a model
// it gives no limit for.
func outputLimit(kind sdktypes.ProviderName, model string) int {
	return catalog.MustLookup(kind, model).MaxOutputTokens
}

// eagerToolInput reports whether an Anthropic model is asked to send a tool's
// input as it writes it. Without it Anthropic holds each tool-input parameter
// back until it is whole, so a document written in one call arrives all at
// once and a person sees a step that says nothing until then. It is asked of
// Anthropic's own address only: a gateway may not know the field and refuse
// the request, whether the block names it (base_url) or the environment does
// (ANTHROPIC_BASE_URL, which the SDK reads when the block names none).
func eagerToolInput(b spec.ModelBlock, envBaseURL string) bool {
	return b.BaseURL == "" && envBaseURL == ""
}

// modelProviderKey is modelProvider with its key read by key, when a turn
// builds the provider. id is the block's workload identity, nil for a key;
// a block that has one has no key. w reports each call that fails after its
// retries; nil reports none. tools are sent as the provider's own server
// tools: Anthropic's and Google's adapters send them, and the OpenAI adapter
// refuses any, as the platform never asks it for one.
func modelProviderKey(kind, name string, b spec.ModelBlock, keyOf KeyFunc, id *workload.Identity, w *ModelFactories, tools []sdktypes.ServerTool) native.ProviderFunc {
	return func(s native.Spec) (sdktypes.Provider, error) {
		if s.Model == "" {
			return nil, fmt.Errorf("%w: agent %q asks for the %s provider with no model", native.ErrInvalid, s.Name, name)
		}
		var guarded *http.Client
		if w != nil && w.protection != nil {
			if !w.protection.guard.Configured() || w.protection.scope == nil {
				return nil, errors.New("model: data guard is not configured")
			}
			if len(tools) != 0 {
				return nil, errors.New("model: hosted tools lack a guarded destination")
			}
			var exchange *dataguard.WorkloadExchange
			if id != nil {
				exchange, _ = id.Source.(*dataguard.WorkloadExchange)
			}
			guarded = w.protection.guard.ChatHTTPClient(w.protection.scope, exchange)
		}
		key, err := keyOf(context.Background())
		if err != nil {
			return nil, fmt.Errorf("%w: agent %q asks for the %s provider: %v", native.ErrInvalid, s.Name, name, err)
		}
		var p sdktypes.Provider
		switch kind {
		case "anthropic":
			var more []anthropic.Option
			if guarded != nil {
				more = append(more, anthropic.WithRequestOptions(anthropicoption.WithHTTPClient(guarded)))
			}
			if len(tools) > 0 {
				more = append(more, anthropic.WithServerTools(tools...))
			}
			// With a workload identity the SDK reads no address from the
			// environment, so ANTHROPIC_BASE_URL is not a gateway here.
			env := os.Getenv("ANTHROPIC_BASE_URL")
			if id != nil {
				env = ""
			}
			var a *anthropic.Adapter
			a, err = anthropicAdapter(anthropic.Config{APIKey: key, Identity: id, Model: sdktypes.ModelID(s.Model)}, b, s.Effort, env, more...)
			p = a
		case "google":
			var opts []google.Option
			if guarded != nil {
				opts = append(opts, google.WithHTTPClient(guarded))
				if b.Vertex != nil {
					creds, err := credentials.DetectDefault(&credentials.DetectOptions{Scopes: []string{"https://www.googleapis.com/auth/cloud-platform"}})
					if err != nil {
						return nil, errors.New("model: Vertex requires application default credentials")
					}
					opts = append(opts, google.WithCredentials(creds))
				}
			}
			if b.Vertex != nil {
				opts = append(opts, google.WithVertex(b.Vertex.Project, b.Vertex.Location))
			}
			// Sent as generationConfig.maxOutputTokens, which is 32 bits wide.
			if n, set := outputCap(b, outputLimit("google", s.Model)); set {
				opts = append(opts, google.WithGenerationConfig(google.GenerationConfig{
					MaxOutputTokens: int32(min(n, math.MaxInt32)), //nolint:gosec // G115: held to 32 bits here
				}))
			}
			if len(tools) > 0 {
				opts = append(opts, google.WithServerTools(tools...))
			}
			p, err = google.New(context.Background(), google.Config{APIKey: key, Model: sdktypes.ModelID(s.Model)}, opts...)
		default:
			if len(tools) > 0 {
				return nil, fmt.Errorf("%w: agent %q: the %s provider cannot send native tools", native.ErrInvalid, s.Name, name)
			}
			var opts []openai.Option
			if kind == KindFireworks && id != nil {
				if key != "" {
					return nil, errors.New("fireworks cannot combine a key with workload identity")
				}
				guarded = fireworksClient(id, guarded)
			}
			if guarded != nil {
				opts = append(opts, openai.WithRequestOptions(openaioption.WithHTTPClient(guarded)))
			}
			cfg := openai.Config{APIKey: key, Identity: id, Model: sdktypes.ModelID(s.Model)}
			if kind == KindFireworks {
				cfg.Identity = nil
			}
			p, err = openaiAdapter(kind, cfg, b, s.Effort, opts...)
		}
		if err != nil {
			return nil, fmt.Errorf("%w: agent %q: %w", native.ErrInvalid, s.Name, err)
		}
		r, err := retry.New(p, retry.DefaultConfig())
		if err != nil {
			return nil, err
		}
		return w.wrap(name, r), nil
	}
}
