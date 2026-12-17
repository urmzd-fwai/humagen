package platform

import (
	"context"
	"errors"
	"testing"

	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/state/statetest"
)

// Whether a session may be handed to an agent with a platform role's name
// fails closed: a revision that cannot be read is an error, never a
// workspace's own agent that takes the handoff.
func TestPlatformRoleFailsClosedOnARevisionItCannotRead(t *testing.T) {
	p, err := New(Config{Workspace: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	own := wire.AgentSpec{Name: BuiltinApprover, Model: "offline", Provider: "offline", SystemPrompt: "Approve."}
	if _, err := p.Agents.Create(ctx, "acme", own, "ada"); err != nil {
		t.Fatal(err)
	}
	if role, err := p.platformRole(ctx, "acme", BuiltinApprover); err != nil || role {
		t.Fatalf("the workspace's own approver = %v, %v", role, err)
	}
	store := p.Agents
	for _, rev := range []int{0, 1} {
		p.Agents = &revisionFailure{AgentStore: store, rev: rev}
		role, err := p.platformRole(ctx, "acme", BuiltinApprover)
		if !errors.Is(err, statetest.ErrInjected) || role {
			t.Fatalf("revision %d unreadable = %v, %v", rev, role, err)
		}
	}
	p.Agents = store
	if role, err := p.platformRole(ctx, "acme", "lead"); err != nil || role {
		t.Fatalf("an agent with no role's name = %v, %v", role, err)
	}
}

// revisionFailure fails one revision's read, as a storage error would.
type revisionFailure struct {
	wire.AgentStore
	rev int
}

func (f *revisionFailure) Get(ctx context.Context, tenant, name string, rev int) (wire.Revision, error) {
	if rev == f.rev {
		return wire.Revision{}, statetest.ErrInjected
	}
	return f.AgentStore.Get(ctx, tenant, name, rev)
}
