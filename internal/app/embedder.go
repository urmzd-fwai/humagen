package app

import (
	"context"
	"fmt"
	"slices"

	"github.com/urmzd/humagen/internal/dataguard"
	dense "github.com/urmzd/humagen/pkg/dense"
	"github.com/urmzd/humagen/pkg/knowledge"
	"github.com/urmzd/humagen/pkg/spec"
)

// embedderKeyEnv carries an openai embedder's key from the spec's reference
// to the embedder builder, the way the other secrets in a spec travel.
const embedderKeyEnv = "HUMAGEN_EMBEDDER_KEY"

// Protected deployments construct only targets whose transport belongs to Humagen.
func openProtectedEmbedder(ctx context.Context, l loaded, getenv func(string) string, opts ...dataguard.ClientOption) (*dataguard.Embedding, error) {
	target, err := builtinEmbedder(ctx, l.cfg.System.Spec.Knowledge.Embedder, getenv)
	if err != nil || target == nil {
		return nil, err
	}
	return dataguard.ProtectEmbedding(target, getenv("HUMAGEN_DATA_GUARD_URL"), getenv("HUMAGEN_DATA_GUARD_TLS"), opts...)
}

func openUnprotectedEmbedder(ctx context.Context, o Options, l loaded, getenv func(string) string) (knowledge.Embedder, error) {
	slot := l.cfg.System.Spec.Knowledge.Embedder
	if slot.Kind == "" || slices.Contains(spec.Builtin[spec.SlotEmbedder], slot.Kind) {
		return builtinEmbedder(ctx, slot, getenv)
	}
	e, err := build[knowledge.Embedder](ctx, o, spec.SlotEmbedder, slot)
	if err != nil {
		return nil, fmt.Errorf("knowledge.embedder: %w", err)
	}
	return e, nil
}

func builtinEmbedder(ctx context.Context, slot spec.Slot, getenv func(string) string) (dataguard.EmbeddingTarget, error) {
	switch slot.Kind {
	case "", "none":
		return nil, nil
	case "hashing":
		b, err := spec.Block[spec.HashingEmbedder](slot)
		if err != nil {
			return nil, err
		}
		return dense.NewHashing(b.Dimensions), nil
	case "openai":
		b, err := spec.Block[spec.OpenAIEmbedder](slot)
		if err != nil {
			return nil, err
		}
		return dense.NewHTTP(dense.HTTPConfig{BaseURL: b.BaseURL, Model: b.Model, Dimensions: b.Dimensions, APIKey: getenv(embedderKeyEnv)})
	case "vertex":
		b, err := spec.Block[spec.VertexEmbedder](slot)
		if err != nil {
			return nil, err
		}
		return dense.NewVertex(ctx, dense.VertexConfig{Project: b.Project, Location: b.Location, Model: b.Model, Dimensions: b.Dimensions})
	default:
		return nil, fmt.Errorf("knowledge.embedder: custom kind %q lacks a guarded transport", slot.Kind)
	}
}
