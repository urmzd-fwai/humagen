package wire

import (
	"strings"
	"testing"

	sdef "github.com/urmzd/humagen-sdk/agent/definition"
)

// A revision's hash is the digest the store recorded for it, and a later
// revision never changes it. A revision written now carries apiVersion
// humagen/v1 (sdef.WriteAPIVersion), so its digest differs from the one the
// same spec had under the legacy API version (TestPackageMetadataKeepsStoredLegacyRevisionHash).
func TestPackageMetadataKeepsPinnedOldRevisionHash(t *testing.T) {
	store := NewMemoryAgents()
	spec := AgentSpec{Name: "pinned", Provider: "offline", Model: "offline", SystemPrompt: "Keep this prompt."}
	old, err := store.Create(t.Context(), "acme", spec, "platform")
	if err != nil {
		t.Fatal(err)
	}
	const pinned = "sha256:dc08eefa9c0fa71c3454ff10b610ae204ebf08ce460e9ce8ca142cf0d6314fa8"
	if old.Hash != pinned {
		t.Fatalf("old revision hash = %q", old.Hash)
	}
	spec.Package = &PackageBase{Name: "humagen/core", Version: "v1"}
	next, err := store.Revise(t.Context(), "acme", spec, old.Rev, "platform")
	if err != nil {
		t.Fatal(err)
	}
	if next.Spec.Package == nil || *next.Spec.Package != *spec.Package || next.Hash == old.Hash {
		t.Fatalf("package metadata did not round trip: %+v", next)
	}
	oldAgain, err := store.Get(t.Context(), "acme", "pinned", 1)
	if err != nil || oldAgain.Hash != pinned || oldAgain.Spec.Package != nil {
		t.Fatalf("pinned revision changed: %+v %v", oldAgain, err)
	}
}

// A revision stored under the legacy API version keeps its pinned digest.
// Its pin still verifies after a new revision is written as humagen/v1.
func TestPackageMetadataKeepsStoredLegacyRevisionHash(t *testing.T) {
	ctx := t.Context()
	store := NewMemoryAgents()
	spec := AgentSpec{Name: "pinned", Provider: "offline", Model: "offline", SystemPrompt: "Keep this prompt."}.Normalize()
	rec, err := RecordOf(spec, 1)
	if err != nil {
		t.Fatal(err)
	}
	// The bytes the earlier release wrote: the same file under the legacy
	// apiVersion.
	written := "apiVersion: \"" + sdef.WriteAPIVersion + "\"\n"
	if !strings.Contains(rec.Content, written) {
		t.Fatalf("a new definition does not carry %q:\n%s", written, rec.Content)
	}
	rec.Content = strings.Replace(rec.Content, written, "apiVersion: \""+sdef.LegacyAPIVersion+"\"\n", 1)
	rec.Tenant, rec.CreatedBy = "acme", "platform"
	stored, err := store.Source().Put(ctx, rec)
	if err != nil {
		t.Fatal(err)
	}
	// The digest a legacy revision of this spec was stored with.
	const pinned = "sha256:5a7f2d06a95e55da93ed7fcc9e983ad256101656f53f79810ffe93a65f85c898"
	if stored.Digest != pinned {
		t.Fatalf("stored legacy digest = %q, want %q", stored.Digest, pinned)
	}
	res := store.Resolver()
	pin, err := res.ResolveAt(ctx, "acme", "pinned", VersionOf(1))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := res.Verify(ctx, "acme", pin); err != nil {
		t.Fatalf("verify the legacy revision's pin: %v", err)
	}

	spec.SystemPrompt = "Keep this prompt, and this one."
	next, err := store.Revise(ctx, "acme", spec, 1, "platform")
	if err != nil {
		t.Fatal(err)
	}
	if next.Rev != 2 || next.Hash == pinned {
		t.Fatalf("revised to %+v", next)
	}
	if latest, err := store.Source().Latest(ctx, "acme", "pinned"); err != nil || !strings.Contains(latest.Content, written) {
		t.Fatalf("the new revision is not written as %s: %v\n%s", sdef.WriteAPIVersion, err, latest.Content)
	}
	held, err := store.Get(ctx, "acme", "pinned", 1)
	if err != nil || held.Hash != pinned {
		t.Fatalf("the legacy revision reads as %+v, %v; want hash %s", held, err, pinned)
	}
	if _, err := res.Verify(ctx, "acme", pin); err != nil {
		t.Fatalf("verify the legacy revision's pin after a new revision: %v", err)
	}
}
