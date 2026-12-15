package platform

import (
	"context"
	"errors"
	"log/slog"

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
