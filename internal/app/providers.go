package app

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/urmzd/humagen-sdk/orchestration/turn/native"
	"github.com/urmzd/humagen/internal/platform"
	"github.com/urmzd/humagen/pkg/credref"
	"github.com/urmzd/humagen/pkg/spec"
)

// workspaceProbe checks a provider a workspace set up, spending no tokens
// (platform.ModelKinds.Probe).
func workspaceProbe(kind string, b spec.ModelBlock, key platform.KeyFunc) platform.Probe {
	return modelProbeKey(kind, spec.ModelDefaults(kind, b), key)
}

// modelProbe checks a declared model for Health by listing the provider's
// models with its key: it proves the address answers and the key is
// accepted, and spends no tokens. Vertex and workload identity have no
// check, since their credentials are the environment's, not a key.
func modelProbe(kind string, b spec.ModelBlock, keys credref.Resolver) platform.Probe {
	if b.WorkloadIdentity != nil {
		return nil
	}
	return modelProbeKey(kind, b, func(ctx context.Context) (string, error) {
		if !b.Key.Set() {
			return "", nil
		}
		v, err := keys.Resolve(ctx, b.Key.Ref)
		if err != nil || v == "" {
			return "", fmt.Errorf("key %s is not set", b.Key.Ref)
		}
		return v, nil
	})
}

// modelKeyCheck reads a declared model's key and keeps nothing, for
// readiness: an error says the reference cannot be read. A model with no key,
// or on the environment's credentials (workload identity, Vertex), has none.
func modelKeyCheck(b spec.ModelBlock, keys credref.Resolver) platform.Probe {
	if b.WorkloadIdentity != nil || b.Vertex != nil || !b.Key.Set() {
		return nil
	}
	return func(ctx context.Context) error {
		if v, err := keys.Resolve(ctx, b.Key.Ref); err != nil || v == "" {
			return fmt.Errorf("key %s is not set", b.Key.Ref)
		}
		return nil
	}
}

// modelProbeKey is modelProbe with its key read by keyOf.
func modelProbeKey(kind string, b spec.ModelBlock, keyOf platform.KeyFunc) platform.Probe {
	if b.Vertex != nil {
		return nil
	}
	return func(ctx context.Context) error {
		key, err := keyOf(ctx)
		if err != nil {
			return err
		}
		var (
			url    string
			header = http.Header{}
		)
		switch kind {
		case "anthropic":
			url = strings.TrimSuffix(cmp.Or(b.BaseURL, "https://api.anthropic.com"), "/") + "/v1/models?limit=1"
			header.Set("x-api-key", key)
			header.Set("anthropic-version", "2023-06-01")
		case "google":
			url = "https://generativelanguage.googleapis.com/v1beta/models?pageSize=1"
			header.Set("x-goog-api-key", key)
		default:
			url = strings.TrimSuffix(cmp.Or(b.BaseURL, native.DefaultOpenAIBaseURL), "/") + "/models"
			if key != "" {
				header.Set("Authorization", "Bearer "+key)
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return err
		}
		req.Header = header
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			return fmt.Errorf("unreachable: %v", err)
		}
		_ = res.Body.Close()
		switch {
		case res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden:
			return fmt.Errorf("the key was refused (%d)", res.StatusCode)
		case res.StatusCode >= 400:
			return fmt.Errorf("answered %d", res.StatusCode)
		}
		return nil
	}
}

// declaredKinds is the kind of each model the spec's Platform documents
// declare, by name, so the console can show its logo. A kind that speaks the
// OpenAI API, such as groq, is openai.
func declaredKinds(cfg spec.Config) map[string]string {
	out := map[string]string{}
	for _, p := range cfg.Platforms {
		for _, m := range p.Spec.Models {
			switch m.Kind {
			case "anthropic", "fireworks", "google", "openai":
				out[m.Name] = m.Kind
			case "groq":
				out[m.Name] = "openai"
			}
		}
	}
	return out
}
