package platform

import (
	"testing"

	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/projects"
	"github.com/urmzd/humagen/pkg/threads"
)

// Who coordinates a session is the agent that answers its untagged
// messages, and where that is set: the session's own, else the
// workspace's default, else the entry agent.
func TestWhoCoordinatesIsTheAgentThatAnswers(t *testing.T) {
	ctx := t.Context()
	p, err := New(Config{Workspace: t.TempDir(), TestBuiltinProvider: "offline", TestBuiltinModel: "offline"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	if err := p.EnsureBuiltins(ctx, "acme"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"lead", "helper"} {
		if _, err := p.Agents.Create(ctx, "acme", wire.AgentSpec{Name: name, Provider: "offline", Model: "offline", SystemPrompt: "Help."}, "ada"); err != nil {
			t.Fatal(err)
		}
	}
	ada := auth.Principal{Subject: "ada", Tenant: "acme", Kind: auth.User, Roles: []auth.Role{auth.Admin}}
	seer := p.Seer(ada)
	open := threads.Thread{Channel: projects.General, Session: &threads.SessionIdentity{Agent: BuiltinEntry}}
	if c := p.coordinatorOf(ctx, seer, "acme", open); c == nil || *c != (Coordinator{Agent: BuiltinEntry, From: FromEntry}) {
		t.Fatalf("with no default: %+v", c)
	}
	if _, err := p.SetProjectAgents(ctx, "acme", "~", projects.Writer{By: "ada", Govern: true}, AgentsInput{Enable: []string{"*"}, Default: "lead"}); err != nil {
		t.Fatal(err)
	}
	if c := p.coordinatorOf(ctx, seer, "acme", open); c == nil || *c != (Coordinator{Agent: "lead", From: "project:~"}) {
		t.Fatalf("with the workspace's default: %+v", c)
	}
	handed := open
	handed.Default = "helper"
	if c := p.coordinatorOf(ctx, seer, "acme", handed); c == nil || *c != (Coordinator{Agent: "helper", From: threads.FromThread}) {
		t.Fatalf("with the session's own: %+v", c)
	}

	// Who it was handed from is said only for a handoff to the agent that
	// coordinates now.
	for _, tc := range []struct {
		last *threads.Handoff
		want string
	}{
		{&threads.Handoff{From: "lead", To: "helper"}, "lead"},
		{&threads.Handoff{From: "helper", To: "lead"}, ""},
		{nil, ""},
	} {
		c := p.coordinatorOf(ctx, seer, "acme", handed)
		handedFrom(c, tc.last, seer)
		if c.Previous != tc.want {
			t.Fatalf("handed by %+v: previous %q, want %q", tc.last, c.Previous, tc.want)
		}
	}
	handedFrom(nil, &threads.Handoff{From: "lead", To: "helper"}, seer)
}
