package platform

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"time"

	sdktypes "github.com/urmzd/humagen-sdk/agent/types"

	"github.com/urmzd/humagen-sdk/orchestration/event"
	"github.com/urmzd/humagen-sdk/orchestration/runtime"
	"github.com/urmzd/humagen-sdk/orchestration/turn/native"
	"github.com/urmzd/humagen/internal/mcptools"
	"github.com/urmzd/humagen/pkg/knowledge"
	"github.com/urmzd/humagen/pkg/toolprovider"
)

// Extensions is what a program built on humagen adds to the platform without
// forking it: model providers, tool sources and MCP tool providers. The zero
// value adds nothing. The humagen package fills it from options and a spec file.
type Extensions struct {
	SourceProviders map[string]knowledge.Provider
	// Providers are model providers by name. A spec whose provider is the
	// name runs on what the function builds, and a built-in of the same name
	// is replaced.
	Providers map[string]native.ProviderFunc
	// Probes check a provider of the same name for Health, without a
	// completion. A provider with none is listed, unchecked.
	Probes map[string]Probe
	// Keys check that a provider of the same name has a key that can be
	// read, without calling the provider: readiness asks them (readiness.go).
	// A provider with none needs no key, or reads it where nothing can see.
	Keys map[string]Probe
	// Native are the providers of Providers that can run native tools, by
	// name: what each allows and how to build it with some
	// (native_tools.go). A provider not here runs none.
	Native map[string]NativeModel
	// Catalogs resolve tool names no connector or built-in tool does, in order.
	Catalogs []runtime.Catalog
	// ToolProviders are MCP servers recorded at startup, each with the tools
	// the deployment accepts from it, pinned by schema hash.
	ToolProviders []ToolProviderSeed
	// ToolStore keeps tool provider records and accepted snapshots. Nil means
	// in memory.
	ToolStore toolprovider.Store
	// Resolver turns a tool provider's credential reference into its value
	// when a session opens. Nil means "env:NAME" references only.
	Resolver mcptools.Resolver
}

// ToolProviderSeed is one MCP tool provider a deployment declares, and the
// tools it accepts from it.
type ToolProviderSeed struct {
	Provider toolprovider.Provider
	Accept   []toolprovider.Tool
}

// ProviderNames lists the extension providers' names, sorted.
func (e Extensions) ProviderNames() []string { return slices.Sorted(maps.Keys(e.Providers)) }

// Merge combines two sets of extensions. A name declared by both is an error
// rather than an override, so a file cannot silently replace an option.
func (e Extensions) Merge(o Extensions) (Extensions, error) {
	out := Extensions{
		Providers:       maps.Clone(e.Providers),
		Probes:          maps.Clone(e.Probes),
		Keys:            maps.Clone(e.Keys),
		Native:          maps.Clone(e.Native),
		SourceProviders: maps.Clone(e.SourceProviders),
		Catalogs:        slices.Concat(e.Catalogs, o.Catalogs),
		ToolStore:       e.ToolStore, Resolver: e.Resolver,
	}
	if out.Providers == nil {
		out.Providers = map[string]native.ProviderFunc{}
	}
	for name, fn := range o.Providers {
		if _, dup := out.Providers[name]; dup {
			return Extensions{}, fmt.Errorf("platform: model provider %q is declared twice", name)
		}
		out.Providers[name] = fn
	}
	if len(o.Native) > 0 && out.Native == nil {
		out.Native = make(map[string]NativeModel, len(o.Native))
	}
	for name, model := range o.Native {
		if _, dup := out.Native[name]; dup {
			return Extensions{}, fmt.Errorf("platform: native model provider %q is declared twice", name)
		}
		out.Native[name] = model
	}
	if out.Probes == nil {
		out.Probes = map[string]Probe{}
	}
	maps.Copy(out.Probes, o.Probes)
	if len(o.Keys) > 0 && out.Keys == nil {
		out.Keys = make(map[string]Probe, len(o.Keys))
	}
	maps.Copy(out.Keys, o.Keys)
	if out.SourceProviders == nil {
		out.SourceProviders = map[string]knowledge.Provider{}
	}
	for name, provider := range o.SourceProviders {
		if _, dup := out.SourceProviders[name]; dup {
			return Extensions{}, fmt.Errorf("platform: source provider %q is declared twice", name)
		}
		out.SourceProviders[name] = provider
	}

	seen := map[string]bool{}
	for _, s := range slices.Concat(e.ToolProviders, o.ToolProviders) {
		key := s.Provider.Tenant + "/" + s.Provider.Name
		if seen[key] {
			return Extensions{}, fmt.Errorf("platform: tool provider %q is declared twice", s.Provider.Name)
		}
		seen[key] = true
		out.ToolProviders = append(out.ToolProviders, s)
	}
	if o.ToolStore != nil {
		if out.ToolStore != nil {
			return Extensions{}, errors.New("platform: two tool provider stores")
		}
		out.ToolStore = o.ToolStore
	}
	if o.Resolver != nil {
		if out.Resolver != nil {
			return Extensions{}, errors.New("platform: two credential resolvers")
		}
		out.Resolver = o.Resolver
	}
	return out, nil
}

// agentOptions are the extension providers as agent options. They come after
// the built-ins, so one named like a built-in replaces it.
func (e Extensions) agentOptions() []native.Option {
	var out []native.Option
	for _, name := range e.ProviderNames() {
		out = append(out, native.WithProvider(name, e.Providers[name]))
	}
	return out
}

// extensionCatalog resolves a tool name against base, then each extension
// catalog in order.
func (e Extensions) catalog(base runtime.Catalog) runtime.Catalog {
	if len(e.Catalogs) == 0 {
		return base
	}
	all := slices.Concat([]runtime.Catalog{base}, e.Catalogs)
	return func(req runtime.Request, action func(event.Action) error) (native.Tools, error) {
		var chain []native.Tools
		for _, c := range all {
			if c == nil {
				continue
			}
			t, err := c(req, action)
			if err != nil {
				return nil, err
			}
			if t != nil {
				chain = append(chain, t)
			}
		}
		return native.ToolsFunc(func(name string) (sdktypes.Tool, error) {
			for _, t := range chain {
				tool, err := t.Lookup(name)
				if err == nil {
					return tool, nil
				}
				if !errors.Is(err, native.ErrNoSuchTool) {
					return nil, err
				}
			}
			return nil, fmt.Errorf("%w: %q", native.ErrNoSuchTool, name)
		}), nil
	}
}

// toolGroups opens the tool provider store and the grants that expand an
// "mcp:<provider>[:write]" grant into that provider's accepted tools, and
// records the declared providers. It returns what to close on shutdown.
func (p *Platform) toolGroups(ctx context.Context) (runtime.ToolGroupSource, func() error, error) {
	e := p.cfg.Ext
	store := e.ToolStore
	if store == nil {
		store = toolprovider.NewMemory()
	}
	p.ToolProviders = store
	resolver := e.Resolver
	if resolver == nil {
		resolver = mcptools.EnvResolver()
	}
	opts := []mcptools.Option{mcptools.WithResolver(resolver), mcptools.WithLogger(p.log)}
	if p.cfg.Sandbox.Isolated() {
		// A stdio server dialled outside a run, to review or seed a
		// provider, runs in an instance of its own; one dialled for an
		// isolated run runs in the run's.
		opts = append(opts, mcptools.WithLeaser(p.cfg.Sandbox.Leaser))
	}
	dial := mcptools.Dialer(opts...)
	// A person-scoped provider is reached with the credential of the person
	// the run acts for, and the person sessions are bounded by orchestration.
	grants := mcptools.NewGrants(store, dial, mcptools.WithPersonResolver(mcptools.PersonResolverFunc(p.personCredential)))
	pending, err := seedToolProviders(ctx, store, e.ToolProviders, dial, p.log)
	if err != nil {
		_ = grants.Close()
		return nil, nil, err
	}
	p.toolGrants = grants
	// A server not up yet, such as a browser pod still pulling its image
	// while this process starts, is asked again until it answers.
	stop := retryToolSeeds(store, pending, dial, p.log)
	return grants, func() error {
		stop()
		return grants.Close()
	}, nil
}

// seedToolProviders records each declared provider and accepts the tools it
// pins. A record that already matches is left alone, so a restart mints no
// version. A server that cannot be reached is logged and returned as
// pending: its grants are unavailable to runs, as an unreachable server is
// at run time, until retryToolSeeds reaches it.
func seedToolProviders(ctx context.Context, store toolprovider.Store, seeds []ToolProviderSeed, dial mcptools.Dial, log *slog.Logger) (pending []pendingSeed, err error) {
	for _, s := range seeds {
		rec, err := putProvider(ctx, store, s.Provider)
		if err != nil {
			return nil, fmt.Errorf("platform: tool provider %q: %w", s.Provider.Name, err)
		}
		if len(s.Accept) == 0 {
			continue
		}
		seed := pendingSeed{provider: rec, accept: s.Accept}
		if err := seed.reach(ctx, store, dial, log); err != nil {
			log.Warn("tool provider did not answer at startup; its tools stay pending until it does", "provider", rec.Name, "error", err)
			pending = append(pending, seed)
		}
	}
	return pending, nil
}

// pendingSeed is a declared provider and the tools it pins.
type pendingSeed struct {
	provider toolprovider.Provider
	accept   []toolprovider.Tool
}

// reach reaches the provider and accepts the tools it pins.
func (s pendingSeed) reach(ctx context.Context, store toolprovider.Store, dial mcptools.Dial, log *slog.Logger) error {
	var held []heldBack
	var err error
	if s.provider.Scope() == toolprovider.ScopePerson {
		// It has no credential of its own to be dialled with, so the
		// declaration carries every tool's whole form.
		held, err = acceptDeclaredInFull(ctx, store, s.provider, s.accept)
	} else {
		held, err = acceptDeclared(ctx, store, s.provider, s.accept, dial)
	}
	if err != nil {
		return err
	}
	for _, h := range held {
		log.Info("tool held back", "provider", s.provider.Name, "tool", h.tool.Name, "schema_hash", h.tool.SchemaHash, "reason", h.reason)
	}
	return nil
}

// How long a provider that was unreachable at start waits before it is
// asked again: toolSeedRetry at first, twice as long after each failure,
// never more than toolSeedRetryMax. One attempt is bounded by
// toolSeedAttempt, so a server that accepts and then hangs holds up no
// other.
var (
	toolSeedRetry    = 2 * time.Second
	toolSeedRetryMax = time.Minute
	toolSeedAttempt  = 30 * time.Second
)

// retryToolSeeds asks each provider that was unreachable at start again
// until it answers, and then accepts the tools its declaration pins, so a
// server that starts after this process, or beside it, needs no restart of
// this one. It returns what stops the asking, which waits for it to end.
func retryToolSeeds(store toolprovider.Store, pending []pendingSeed, dial mcptools.Dial, log *slog.Logger) (stop func()) {
	if len(pending) == 0 {
		return func() {}
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	// Read here, by the caller, and not again.
	wait, most, each := toolSeedRetry, toolSeedRetryMax, toolSeedAttempt
	go func() {
		defer close(done)
		for len(pending) > 0 {
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
			var still []pendingSeed
			for _, s := range pending {
				attempt, end := context.WithTimeout(ctx, each)
				err := s.reach(attempt, store, dial, log)
				end()
				if ctx.Err() != nil {
					return
				}
				if err != nil {
					still = append(still, s)
					// Once the wait is at its longest: a line a minute, with
					// why, for a server that refuses or stays away.
					if wait >= most {
						log.Warn("tool provider still does not answer; its tools stay pending", "provider", s.provider.Name, "error", err)
					}
					continue
				}
				log.Info("tool provider reached; its declared tools are accepted", "provider", s.provider.Name)
			}
			pending = still
			wait = min(wait*2, most)
		}
	}()
	return func() {
		cancel()
		<-done
	}
}

func putProvider(ctx context.Context, store toolprovider.Store, p toolprovider.Provider) (toolprovider.Provider, error) {
	cur, err := store.GetProvider(ctx, p.Tenant, p.Name)
	switch {
	case errors.Is(err, toolprovider.ErrNotFound):
		p.UpdatedBy = "config"
		return store.PutProvider(ctx, p)
	case err != nil:
		return toolprovider.Provider{}, err
	}
	if cur.Transport == p.Transport && cur.Endpoint == p.Endpoint && slices.Equal(cur.Args, p.Args) &&
		cur.Scope() == p.Scope() && cur.CredentialRef == p.CredentialRef && cur.CredentialEnv == p.CredentialEnv {
		return cur, nil
	}
	p.Version, p.UpdatedBy = cur.Version, "config"
	return store.PutProvider(ctx, p)
}

// heldBack is an offered tool the declaration does not accept, and why.
type heldBack struct {
	tool   toolprovider.Tool
	reason string
}

// acceptDeclared accepts what the deployment pinned and nothing else, and
// reports every offered tool it left pending.
//
// An offered tool is accepted only when it is declared and its schema hash
// matches the pin. Its description is taken from the server the first time,
// and after that must match the accepted one: a description is what the
// model is told a tool does, so a reworded one is a change like a new schema.
// A declared tool that drifted keeps its previously accepted form in the
// snapshot, which the toolset then holds back until the server serves that
// form again or the pin is updated. A tool the server offers that is not
// declared is never accepted. The snapshot is written only when what it
// holds would change.
func acceptDeclared(ctx context.Context, store toolprovider.Store, p toolprovider.Provider, declared []toolprovider.Tool, dial mcptools.Dial) ([]heldBack, error) {
	s, err := dial(ctx, p)
	if err != nil {
		return nil, err
	}
	offered, err := s.Offered(ctx)
	_ = s.Close()
	if err != nil {
		return nil, err
	}
	cur, err := store.Snapshot(ctx, p.Tenant, p.Name, 0)
	if err != nil {
		return nil, err
	}
	byName := make(map[string]toolprovider.Tool, len(offered))
	for _, o := range offered {
		byName[o.Name] = o
	}
	var accept []toolprovider.Tool
	var held []heldBack
	for _, d := range declared {
		class := d.Class
		if class == "" {
			class = toolprovider.ClassWrite
		}
		prev, wasAccepted := cur.Tool(d.Name)
		o, ok := byName[d.Name]
		var reason string
		switch {
		case !ok:
			reason = "declared but not offered"
		case o.SchemaHash != d.SchemaHash:
			reason = "schema does not match the declared schema_hash"
		case wasAccepted && prev.SchemaHash == o.SchemaHash && prev.Description != o.Description:
			reason = "description changed since it was accepted"
		}
		if reason == "" {
			o.Class = class
			accept = append(accept, o)
			continue
		}
		if ok {
			held = append(held, heldBack{tool: o, reason: reason})
		} else {
			held = append(held, heldBack{tool: toolprovider.Tool{Name: d.Name, SchemaHash: d.SchemaHash}, reason: reason})
		}
		if wasAccepted && prev.SchemaHash == d.SchemaHash {
			// Keep the form that was accepted; the toolset holds it back
			// while the server offers something else.
			prev.Class = class
			accept = append(accept, prev)
		}
	}
	for _, o := range offered {
		if !slices.ContainsFunc(declared, func(d toolprovider.Tool) bool { return d.Name == o.Name }) {
			held = append(held, heldBack{tool: o, reason: "offered but not declared"})
		}
	}
	if !sameTools(cur.Tools, accept) {
		if _, err := store.Accept(ctx, p.Tenant, p.Name, cur.Version, accept, "config"); err != nil {
			return nil, err
		}
	}
	return held, nil
}

// acceptDeclaredInFull accepts the declared tools of a person-scoped
// provider, which is not dialled at startup: it has no credential of its
// own, and dialling it with nobody's, or with someone's, is what its scope
// rules out. So each declared tool carries its whole form, the description
// and input schema the server offers, and is accepted in that form when its
// schema hash is the hash of that schema. A tool declared without a matching
// form stays pending and is logged. Each person's session then compares what
// the server offers them with what was accepted and holds back anything
// that differs, as every session does.
func acceptDeclaredInFull(ctx context.Context, store toolprovider.Store, p toolprovider.Provider, declared []toolprovider.Tool) ([]heldBack, error) {
	cur, err := store.Snapshot(ctx, p.Tenant, p.Name, 0)
	if err != nil {
		return nil, err
	}
	var accept []toolprovider.Tool
	var held []heldBack
	for _, d := range declared {
		full, err := toolprovider.NewTool(d.Name, d.Description, d.InputSchema)
		switch {
		case err != nil:
			held = append(held, heldBack{tool: d, reason: err.Error()})
			continue
		case full.SchemaHash != d.SchemaHash:
			held = append(held, heldBack{tool: d, reason: "a person-scoped tool is declared with its description and input_schema, and this schema does not match its schema_hash"})
			continue
		}
		full.Class = d.Class
		if full.Class == "" {
			full.Class = toolprovider.ClassWrite
		}
		accept = append(accept, full)
	}
	if !sameTools(cur.Tools, accept) {
		if _, err := store.Accept(ctx, p.Tenant, p.Name, cur.Version, accept, "config"); err != nil {
			return nil, err
		}
	}
	return held, nil
}

func sameTools(a, b []toolprovider.Tool) bool {
	if len(a) != len(b) {
		return false
	}
	for _, t := range b {
		i := slices.IndexFunc(a, func(x toolprovider.Tool) bool { return x.Name == t.Name })
		if i < 0 || a[i].Description != t.Description || a[i].SchemaHash != t.SchemaHash || a[i].Class.Effective() != t.Class.Effective() {
			return false
		}
	}
	return true
}

// Close releases what New opened: MCP sessions, and whatever a backend
// handed it to close. It is safe to call more than once.
func (p *Platform) Close() error {
	p.computers.shutdown()
	// Complete bounded console posts before their audit and receipt stores close.
	p.relayWork.Wait()
	// What the egress gate counted since the last write is recorded
	// before the stores close.
	var errs []error
	if err := p.FlushEgress(true); err != nil {
		errs = append(errs, err)
		if p.log != nil {
			p.log.Warn("platform: egress requests were not audited", "error", err)
		}
	}
	for i := len(p.closers) - 1; i >= 0; i-- {
		errs = append(errs, p.closers[i]())
	}
	p.closers = nil
	return errors.Join(errs...)
}
