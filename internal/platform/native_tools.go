package platform

import (
	"fmt"
	"slices"
	"strings"

	"github.com/urmzd/humagen-sdk/agent/provider/catalog"
	sdktypes "github.com/urmzd/humagen-sdk/agent/types"
	"github.com/urmzd/humagen-sdk/orchestration/runtime"
	"github.com/urmzd/humagen-sdk/orchestration/turn/native"

	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/operations"
	"github.com/urmzd/humagen/pkg/spec"
)

// Native tools are tools a model's provider runs itself, inside its own
// model call. Native web search uses Anthropic's web search tool.
// Their names are the Humagen SDK's server tool kinds (sdktypes.ServerToolKind),
// the same for every provider, and a model has
// one when the Humagen SDK's model catalog lists it for that model and the provider's
// adapter can send it (availableNativeTools).
//
// A native tool is off until it is allowed: a declared model block lists it
// in native_tools (spec.ModelBlock), and a workspace's provider in its own
// native_tools (ModelProvider). A turn uses one only for an agent granted the
// Humagen tool of the same name, and only when every model the turn may call
// has it and allows it (withNativeTools). The Humagen tool then leaves the
// turn, so the model is offered one search, not two. In every other case the
// turn keeps Humagen's tool, which is the fallback.
//
// The runtime builds a provider from its name alone, so a turn that uses
// native tools names each of its providers by a nativeRef, which carries the
// tools, and resolveProvider builds it with them.

// nativeWebSearchMaxUses caps the searches one model call may make, on a
// provider that takes a cap. Each search is billed.
const nativeWebSearchMaxUses = 5

// nativePrefix starts the name a turn's runtime knows a provider with native
// tools by. A provider's own name is lowercase letters, digits and dashes,
// so no provider is named with it.
const nativePrefix = "native+"

// nativeRef is the name a turn's runtime knows the provider base by when it
// runs with tools: "native+web_search+gemini".
func nativeRef(tools []string, base string) string {
	return nativePrefix + strings.Join(tools, ",") + "+" + base
}

// parseNativeRef reads a nativeRef back.
func parseNativeRef(ref string) (tools []string, base string, ok bool) {
	rest, ok := strings.CutPrefix(ref, nativePrefix)
	if !ok {
		return nil, "", false
	}
	list, base, ok := strings.Cut(rest, "+")
	if !ok || list == "" || base == "" {
		return nil, "", false
	}
	tools = strings.Split(list, ",")
	for _, t := range tools {
		if !slices.Contains(spec.NativeToolNames(), t) {
			return nil, "", false
		}
	}
	return tools, base, true
}

// NativeModel is a provider the deployment declares, as its native tools
// need it: the tools its block allows, and how to build it with some.
type NativeModel struct {
	Allowed []string
	Build   func(tools []sdktypes.ServerTool) native.ProviderFunc
}

// serverTools are the server tools the Humagen SDK sends for native tools.
func serverTools(names []string) []sdktypes.ServerTool {
	out := make([]sdktypes.ServerTool, 0, len(names))
	for _, name := range names {
		if name == spec.NativeWebSearch {
			out = append(out, sdktypes.WebSearchTool(nativeWebSearchMaxUses))
		}
	}
	return out
}

// availableNativeTools are the native tools the Humagen SDK's catalog lists for model
// behind a provider of kind, when the adapter can send them and Humagen
// can meter their fees, sorted.
// It may name tools Humagen does not run yet (spec.NativeToolNames).
func availableNativeTools(kind, model string) []string {
	out := []string{}
	if kind == "" || model == "" || catalog.ExpressibleServerTools(sdktypes.ProviderName(kind)) != nil {
		return out
	}
	caps := catalog.MustLookup(sdktypes.ProviderName(kind), model)
	for _, k := range caps.ServerTools {
		if k == sdktypes.ServerToolWebSearch {
			// Google does not request native tool invocations today. A search
			// and its model tokens also need a USD price so the fee reaches the
			// same spending limits as the rest of the call.
			price := caps.Pricing
			usd := price.Currency == "" || price.Currency == sdktypes.DefaultCurrency
			if kind == KindGoogle || !usd || price.Unpriced(sdktypes.TokenUsage{
				InputTokens: 1, OutputTokens: 1,
				ServerToolUses: map[sdktypes.ServerToolKind]int{k: 1},
			}) {
				continue
			}
		}
		if caps.Supports(sdktypes.ServerTool{Kind: k}.Capability()) {
			out = append(out, string(k))
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// nativeSetup is what a provider a turn names (a declared name or a
// workspaceRef) says of native tools in tenant's workspace: its kind, the
// tools it allows, and how to build it with them. ok is false for a provider
// that cannot run any.
func (p *Platform) nativeSetup(tenant, name string) (kind string, allowed []string, build func([]sdktypes.ServerTool) native.ProviderFunc, ok bool) {
	if owner, own, isRef := parseWorkspaceRef(name); isRef {
		m, found := p.workspaceProvider(owner, own)
		if owner != tenant || !found || m.Disabled || p.cfg.ModelKinds.BuildNative == nil {
			return "", nil, nil, false
		}
		key := p.modelKey(owner, m)
		return m.Kind, m.NativeTools, func(tools []sdktypes.ServerTool) native.ProviderFunc {
			return p.cfg.ModelKinds.BuildNative(m.Kind, m.Name, m.block(), key, tools)
		}, true
	}
	n, found := p.cfg.Ext.Native[name]
	if !found || n.Build == nil {
		return "", nil, nil, false
	}
	return p.cfg.DeclaredKinds[name], n.Allowed, n.Build, true
}

// nativeRuns reports whether the model behind provider runs tool natively in
// tenant's workspace: the provider allows it, the Humagen SDK says the model has it,
// and the provider can be built with it.
func (p *Platform) nativeRuns(tenant string, ref native.ModelRef, tool string) bool {
	kind, allowed, _, ok := p.nativeSetup(tenant, ref.Provider)
	return ok && slices.Contains(allowed, tool) && slices.Contains(availableNativeTools(kind, ref.Model), tool)
}

// withNativeTools moves to the provider the tools every model of the turn
// runs natively, on the request's copy of the spec. A tool moves only when
// the agent is granted it and every model in the chain, its own and each
// fallback, runs it natively: a fallback that cannot would otherwise answer
// with no such tool at all. Each provider is then named by its nativeRef and
// the Humagen tool of that name leaves the turn. It runs last, once the
// providers are named as the runtime knows them (resolveModel).
func (p *Platform) withNativeTools(req runtime.Request) runtime.Request {
	s := req.Definition.Spec
	if !p.nativeSafe(req) {
		return req
	}
	chain := append([]native.ModelRef{{Provider: s.Provider, Model: s.Model}}, s.Fallbacks...)
	var moved []string
	for _, tool := range spec.NativeToolNames() {
		if !slices.Contains(s.Tools, tool) {
			continue
		}
		if !slices.ContainsFunc(chain, func(ref native.ModelRef) bool { return !p.nativeRuns(req.Tenant, ref, tool) }) {
			moved = append(moved, tool)
		}
	}
	if len(moved) == 0 {
		return req
	}
	s.Tools = slices.DeleteFunc(slices.Clone(s.Tools), func(t string) bool { return slices.Contains(moved, t) })
	s.Provider = nativeRef(moved, s.Provider)
	if len(s.Fallbacks) > 0 {
		s.Fallbacks = slices.Clone(s.Fallbacks)
		for i := range s.Fallbacks {
			s.Fallbacks[i].Provider = nativeRef(moved, s.Fallbacks[i].Provider)
		}
	}
	req.Definition.Spec = s
	return req
}

// privateReaders are the tools, beyond those that act with a person's own
// account and tool groups, that may bring a person's private context into a
// run (MarkPrivateContext). use_skill is not one: in a turn whose models run
// a tool of their own it loads no person's own skill (loadingPerson), so the
// skills it may load never take a turn's native tools away.
var privateReaders = []string{ToolCorpusSearch, ToolCorpusQuery, ToolCorpusGraph}

// nativeTurn reports whether a turn's models run a tool of their own: its
// provider, or a fallback's, is a nativeRef (withNativeTools).
func nativeTurn(req runtime.Request) bool {
	if _, _, ok := parseNativeRef(req.Definition.Spec.Provider); ok {
		return true
	}
	return slices.ContainsFunc(req.Definition.Spec.Fallbacks, func(m native.ModelRef) bool {
		_, _, ok := parseNativeRef(m.Provider)
		return ok
	})
}

// nativeSafe reports whether a turn may give its search to the provider. A
// native tool runs inside the model call, so nothing here can hold one call
// for a person or refuse it: the turn keeps Humagen's own tool, which the
// operations policy and private context gate call by call, whenever that
// gate could act. That is a turn whose run already carries a person's
// private context, one that could gain it (a tool that reads with a
// person's account, a tool group, grounding sources or an agent call), one
// whose agent asks approval for web_search, and one whose operations policy
// asks before a read or forbids it.
func (p *Platform) nativeSafe(req runtime.Request) bool {
	s := req.Definition.Spec
	if len(s.Sources) > 0 || slices.Contains(s.Approvals, ToolWebSearch) {
		return false
	}
	if len(s.Access.Spawn) > 0 || len(mentionedIn(req.Meta)) > 0 {
		return false
	}
	if req.Meta[MetaPrivateLibraryContext] == "true" || req.Meta[MetaPersonalMemoryContext] == "true" {
		return false
	}
	for _, name := range s.Tools {
		if name == ToolAgent || name == coordinationTool || native.IsToolGroup(name) || slices.Contains(privateReaders, name) {
			return false
		}
		if def, ok := p.runTool(name); ok && def.ActsForPerson {
			return false
		}
	}
	if level := p.operationDecision(req, operations.ReadContext); level == operations.Ask || level == operations.Never {
		return false
	}
	if req.RunID != "" {
		if p.ContextFlags.Has(req.Tenant, req.RunID) {
			return false
		}
		if _, private := p.privateTree(req.Tenant, req.RunID); private {
			return false
		}
	}
	return true
}

// resolveNative builds the provider a nativeRef names. It checks again that
// the provider allows each tool and that the model has it, so a name no turn
// was given runs nothing the workspace did not allow.
func (p *Platform) resolveNative(ref string) (native.ProviderFunc, bool) {
	tools, base, ok := parseNativeRef(ref)
	if !ok {
		return nil, false
	}
	tenant := ""
	if owner, _, isRef := parseWorkspaceRef(base); isRef {
		tenant = owner
	}
	kind, allowed, build, ok := p.nativeSetup(tenant, base)
	if !ok {
		return nil, false
	}
	for _, t := range tools {
		if !slices.Contains(allowed, t) {
			return nil, false
		}
	}
	inner := build(serverTools(tools))
	return func(s native.Spec) (sdktypes.Provider, error) {
		have := availableNativeTools(kind, s.Model)
		for _, t := range tools {
			if !slices.Contains(have, t) {
				return nil, fmt.Errorf("%w: agent %q: model %q has no native %s", native.ErrInvalid, s.Name, s.Model, t)
			}
		}
		return inner(s)
	}, true
}

// NativeTools is what one model behind one provider has of native tools:
// what the Humagen SDK's catalog lists for it and Humagen can meter (Available), what the provider allows (Allowed), and what a turn on
// it alone would use for an agent granted each (Runs).
type NativeTools struct {
	Provider  string   `json:"provider"`
	Model     string   `json:"model"`
	Kind      string   `json:"kind,omitempty"`
	Available []string `json:"available"`
	Allowed   []string `json:"allowed"`
	Runs      []string `json:"runs"`
}

// ModelNativeTools reports the native tools of model behind the provider an
// agent names in tenant's workspace. A provider the workspace has not got is
// not found.
func (p *Platform) ModelNativeTools(tenant, provider, model string) (NativeTools, error) {
	if !p.hasProvider(tenant, provider) || provider == PolicyProvider {
		return NativeTools{}, wire.ErrNotFound
	}
	model = strings.TrimSpace(model)
	if model == "" || len(model) > 200 {
		return NativeTools{}, fmt.Errorf("%w: a model is 1 to 200 characters", ErrModelProvider)
	}
	out := NativeTools{Provider: provider, Model: model, Kind: p.providerKind(tenant, provider), Allowed: []string{}, Runs: []string{}}
	out.Available = availableNativeTools(out.Kind, model)
	_, allowed, _, ok := p.nativeSetup(tenant, p.runName(tenant, provider))
	if ok {
		out.Allowed = slices.Clone(allowed)
	}
	for _, t := range spec.NativeToolNames() {
		if p.nativeRuns(tenant, native.ModelRef{Provider: p.runName(tenant, provider), Model: model}, t) {
			out.Runs = append(out.Runs, t)
		}
	}
	return out, nil
}

// allowedNativeTools is the list a provider an agent names allows, for the
// provider list: a declared provider's block, a workspace's own setting.
func (p *Platform) allowedNativeTools(tenant, name string) []string {
	if n, ok := p.cfg.Ext.Native[name]; ok {
		return slices.Clone(n.Allowed)
	}
	if m, ok := p.workspaceProvider(tenant, name); ok {
		return slices.Clone(m.NativeTools)
	}
	return nil
}
