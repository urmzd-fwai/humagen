package platform

import (
	"slices"
	"testing"

	"github.com/urmzd/humagen/internal/wire"
)

// The housekeeper ships beside the approval agent, in humagen/system, on
// the small models sessions are named with, at low effort, with no tools,
// and takes no messages of its own.
func TestTheHousekeeperShipsBesideTheApprovalAgent(t *testing.T) {
	p, err := New(Config{Workspace: t.TempDir(), ShipBuiltins: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	specs := p.builtinSpecs()
	i := slices.IndexFunc(specs, func(s wire.AgentSpec) bool { return s.Name == BuiltinHousekeeper })
	j := slices.IndexFunc(specs, func(s wire.AgentSpec) bool { return s.Name == BuiltinApprover })
	if i < 0 || j < 0 {
		t.Fatalf("housekeeper at %d, approver at %d", i, j)
	}
	h, a := specs[i], specs[j]
	if h.Package == nil || a.Package == nil || h.Package.Name != "humagen/system" || *h.Package != *a.Package {
		t.Fatalf("housekeeper's package %+v, approver's %+v", h.Package, a.Package)
	}
	chain := append([]wire.ModelRef{{Provider: h.Provider, Model: h.Model}}, h.Fallbacks...)
	want := []wire.ModelRef{{Provider: KindAnthropic, Model: "claude-haiku-5-5"}, {Provider: KindOpenAI, Model: "gpt-5-mini"}, {Provider: KindGoogle, Model: "gemini-flash-latest"}}
	if !slices.Equal(chain, want) {
		t.Fatalf("housekeeper's models = %v, want %v", chain, want)
	}
	if len(h.Tools) != 0 || len(h.Access.Spawn) != 0 || !h.TaggedOnly || h.Effort != "low" || h.SystemPrompt == "" {
		t.Fatalf("housekeeper = %+v", h)
	}
	if optional(h) {
		t.Fatal("the housekeeper is offered in the store; every workspace has it")
	}
}

// Adding the housekeeper leaves the entry agent's package as it was: its
// version is its own spec's hash, so no workspace's entry agent is revised
// for it. A deliberate change to the entry agent's spec changes these.
func TestTheEntryAgentsPackageIsUnchanged(t *testing.T) {
	for _, c := range []struct {
		cfg  Config
		want string
	}{
		{Config{Workspace: t.TempDir(), ShipBuiltins: true}, "sha256:26608341608b8aeb05884d2c5974284d69b403627cf2c9247e0cebf50baf4698"},
		{Config{Workspace: t.TempDir(), TestBuiltinProvider: "offline", TestBuiltinModel: "offline"}, "sha256:9607e6b7c1e4e4630ff7cf26cc9584c061b91054a4608c207d709c8c7fb98831"},
	} {
		p, err := New(c.cfg)
		if err != nil {
			t.Fatal(err)
		}
		specs := p.builtinSpecs()
		_ = p.Close()
		entry := specs[len(specs)-1]
		if entry.Name != BuiltinEntry || entry.Package == nil || entry.Package.Name != "humagen/entry" || entry.Package.Version != c.want {
			t.Fatalf("the entry agent's package = %+v, want version %s", entry.Package, c.want)
		}
	}
}

// A workspace whose own agent held the housekeeper's name keeps it: the
// built-ins are still made sure of, and the workspace goes without the
// platform's housekeeper.
func TestAWorkspacesOwnHousekeeperKeepsItsName(t *testing.T) {
	ctx := t.Context()
	store := wire.NewMemoryAgents()
	mine, err := store.Create(ctx, "acme", wire.AgentSpec{Name: BuiltinHousekeeper, Provider: "offline", Model: "offline", SystemPrompt: "Mine"}, "ada")
	if err != nil {
		t.Fatal(err)
	}
	p, err := New(Config{Backends: Backends{Agents: store}, Workspace: t.TempDir(), TestBuiltinProvider: "offline", TestBuiltinModel: "offline"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	for range 2 {
		if err := p.EnsureBuiltins(ctx, "acme"); err != nil {
			t.Fatalf("the built-ins over a workspace's own housekeeper: %v", err)
		}
	}
	got, err := store.Get(ctx, "acme", BuiltinHousekeeper, 0)
	if err != nil || got.Hash != mine.Hash || got.Rev != mine.Rev || got.CreatedBy != "ada" {
		t.Fatalf("the workspace's own housekeeper changed: %+v, %v", got, err)
	}
	if _, err := store.Get(ctx, "acme", BuiltinApprover, 0); err != nil {
		t.Fatalf("the approval agent was not made: %v", err)
	}
}
