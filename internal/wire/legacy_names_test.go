package wire

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	sdef "github.com/urmzd/humagen-sdk/agent/definition"
	"github.com/urmzd/humagen-sdk/orchestration/definition"
)

// Every agent definition written before the Humagen rename starts with
// apiVersion: saige/v1, and runs pin those versions by digest, so they are
// never rewritten. Such a version still resolves, verifies against its pin,
// and reads as a revision, with its stored bytes as they were.
func TestADefinitionWrittenBeforeTheRenameStillLoads(t *testing.T) {
	ctx := context.Background()
	reg := NewMemoryAgents(KnownProviders()...)
	src := reg.Source()
	content := "---\napiVersion: saige/v1\nname: reviewer\nversion: 1.0.0\nmodel:\n  use: anthropic/claude-sonnet-5-5\n---\nReview the change.\n"
	if _, err := src.Import(ctx, []definition.Record{{
		Tenant: "acme", Name: "reviewer", Version: "1.0.0", Content: content,
		CreatedAt: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), CreatedBy: "ada",
	}}); err != nil {
		t.Fatal(err)
	}

	res := reg.Resolver()
	pin, err := res.Resolve(ctx, "acme", "reviewer")
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := res.Verify(ctx, "acme", pin)
	if err != nil {
		t.Fatal(err)
	}
	if got := loaded.Agent.Definition.APIVersion; got != sdef.APIVersion {
		t.Fatalf("the stored definition reads as apiVersion %q, want %q", got, sdef.APIVersion)
	}

	rev, err := reg.Get(ctx, "acme", "reviewer", 0)
	if err != nil {
		t.Fatal(err)
	}
	if rev.Rev != 1 || rev.Spec.SystemPrompt != "Review the change." || rev.Spec.Provider != "anthropic" {
		t.Fatalf("the stored definition reads as %+v", rev)
	}

	held, err := src.Get(ctx, "acme", "reviewer", "1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	if held.Content != content {
		t.Fatalf("the stored definition was rewritten:\n%s", held.Content)
	}
}

// A definition Humagen saves now carries the apiVersion the SDK writes
// (definition.WriteAPIVersion), never a literal of Humagen's own, and reads
// back as the current apiVersion.
func TestANewDefinitionCarriesTheSDKsAPIVersion(t *testing.T) {
	ctx := context.Background()
	reg := NewMemoryAgents(KnownProviders()...)
	if _, err := reg.Create(ctx, "acme", AgentSpec{Name: "docs-bot", Provider: "anthropic", Model: "claude-sonnet-4-5", SystemPrompt: "Answer."}, "ada"); err != nil {
		t.Fatal(err)
	}
	rec, err := reg.Source().Latest(ctx, "acme", "docs-bot")
	if err != nil {
		t.Fatal(err)
	}
	first, _, _ := strings.Cut(strings.TrimPrefix(rec.Content, "---\n"), "\n")
	written, ok := strings.CutPrefix(first, "apiVersion: ")
	if v, err := strconv.Unquote(written); err == nil {
		written = v
	}
	if !ok || written != sdef.WriteAPIVersion {
		t.Fatalf("a new definition starts %q, want apiVersion %s", first, sdef.WriteAPIVersion)
	}
	d, err := sdef.Parse([]byte(rec.Content), "")
	if err != nil {
		t.Fatal(err)
	}
	if d.APIVersion != sdef.APIVersion {
		t.Fatalf("a new definition reads as apiVersion %q, want %q", d.APIVersion, sdef.APIVersion)
	}
}
