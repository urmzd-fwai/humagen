package platform

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"

	"github.com/urmzd/humagen-sdk/orchestration/isolation"
	"github.com/urmzd/humagen-sdk/orchestration/turn/native"
	"github.com/urmzd/humagen/internal/dataguard"
	"github.com/urmzd/humagen/internal/egressscope"
	"github.com/urmzd/humagen/pkg/credref"
	"github.com/urmzd/humagen/pkg/metrics"
	"github.com/urmzd/humagen/pkg/spec"
)

// ProtectedChat holds model descriptions. Only the platform builds their SDK providers.
type ProtectedChat struct {
	guard    *dataguard.Client
	scope    func(context.Context) egressscope.Scope
	log      *slog.Logger
	metrics  *metrics.Set
	declared map[string]chatDeclaration
	// turns are the guarded turns going, by run: what each one's person
	// asked, and who to tell what the data guard's fitting changed in what
	// its model read (watchTurn).
	turns sync.Map
}

// turnWatch is one guarded turn as dataguard.Fit sees it.
type turnWatch struct {
	asked  string
	report func(dataguard.Cut)
}

// watchTurn has dataguard.Fit read asked as the person's words in the model
// requests of tenant's run, and tell report what it changed in them, until
// the returned func is called. A model call finds its run by the claim the
// runtime carries on its context, as ModelEgressScope does.
func (c *ProtectedChat) watchTurn(tenant, run, asked string, report func(dataguard.Cut)) func() {
	if c == nil {
		return func() {}
	}
	// A pointer, so a later turn of the same run that took the key over is
	// not removed by this one's release.
	key, w := tenant+"\x00"+run, &turnWatch{asked: asked, report: report}
	c.turns.Store(key, w)
	return func() { c.turns.CompareAndDelete(key, w) }
}

// turn is the guarded turn the request ctx carries is for, if one is
// watched.
func (c *ProtectedChat) turn(ctx context.Context) (*turnWatch, bool) {
	claim, ok := isolation.RunFrom(ctx)
	if c == nil || !ok {
		return nil, false
	}
	req := claim.Request()
	w, ok := c.turns.Load(req.Tenant + "\x00" + req.Run)
	if !ok {
		return nil, false
	}
	return w.(*turnWatch), true
}

// fitWatch is the ProtectedChat as dataguard.Fit's Watcher.
type fitWatch struct{ c *ProtectedChat }

// Asked implements dataguard.Watcher.
func (f fitWatch) Asked(ctx context.Context) string {
	if w, ok := f.c.turn(ctx); ok {
		return w.asked
	}
	return ""
}

// Wrote implements dataguard.Watcher: text is a prompt the platform writes
// into a turn itself (hostPrompts).
func (fitWatch) Wrote(text string) bool { return slices.Contains(hostPrompts, text) }

// Report implements dataguard.Watcher.
func (f fitWatch) Report(ctx context.Context, cut dataguard.Cut) {
	if w, ok := f.c.turn(ctx); ok && w.report != nil {
		w.report(cut)
	}
}

type chatDeclaration struct {
	kind  string
	block spec.ModelBlock
	keys  credref.Resolver
}

func NewProtectedChat(guard *dataguard.Client, scope func(context.Context) egressscope.Scope, log *slog.Logger, m *metrics.Set) *ProtectedChat {
	return &ProtectedChat{guard: guard, scope: scope, log: log, metrics: m}
}

// Declare records the block and key resolver. No provider callback is accepted.
func (c *ProtectedChat) Declare(kind, name string, block spec.ModelBlock, keys credref.Resolver) {
	if c.declared == nil {
		c.declared = make(map[string]chatDeclaration)
	}
	c.declared[name] = chatDeclaration{kind, block, keys}
}

func (c *ProtectedChat) configure(cfg *Config) error {
	if len(cfg.Ext.Providers) != 0 || len(cfg.Ext.Native) != 0 || cfg.ModelKinds.Build != nil || cfg.ModelKinds.BuildNative != nil {
		return errors.New("model: custom providers lack a guarded transport")
	}
	if cfg.Router != nil {
		return errors.New("model: custom router lacks a guarded transport")
	}
	if len(cfg.AgentOptions) != 0 || cfg.Runtime != nil {
		return errors.New("model: custom turn execution lacks a guarded transport")
	}
	cfg.ConfiguredModelsOnly = true
	if c == nil {
		return nil
	}
	watch := &ModelFactories{protection: c, log: c.log, metrics: c.metrics}
	cfg.ModelKinds.Build, cfg.ModelKinds.BuildNative = watch.WorkspaceModel, watch.WorkspaceNativeModel
	cfg.Ext.Providers = make(map[string]native.ProviderFunc, len(c.declared))
	cfg.Ext.Native = make(map[string]NativeModel)
	for name, d := range c.declared {
		switch d.kind {
		case "openai", "anthropic", "google", "groq", "fireworks":
		default:
			return errors.New("model: custom providers lack a guarded transport")
		}
		build := watch.DeclaredModel(d.kind, name, d.block, d.keys)
		cfg.Ext.Providers[name] = build(nil)
		if len(d.block.NativeTools) != 0 {
			cfg.Ext.Native[name] = DeclaredNativeModel(d.block, build)
		}
	}
	return nil
}
