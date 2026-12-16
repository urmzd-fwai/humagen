package app

import (
	"bytes"
	"context"
	"fmt"
	"testing"

	"github.com/urmzd/humagen-sdk/orchestration/event"
	"github.com/urmzd/humagen/internal/wire"

	"github.com/urmzd/humagen/internal/platform"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/connectionauth"
	"github.com/urmzd/humagen/pkg/runs"
	"github.com/urmzd/humagen/pkg/settings"
	"github.com/urmzd/humagen/pkg/spec"
)

// The file's run settings reach a run filed in a project: the workspace's
// and the project's, the strictest ceiling and the nearest preference.
func TestTheFilesRunSettingsReachARun(t *testing.T) {
	p := newProjectsPlatform(t)
	const tenant = "acme"
	two, one := 2, 1
	w := spec.Workspace{
		Agents: &spec.Agents{Enable: []string{spec.EveryAgent}},
		Run:    &spec.WorkspaceRun{Layer: settings.Layer{Ceilings: settings.Ceilings{CallDepth: &two}, Preferences: settings.Preferences{Model: "offline/a"}}},
		Projects: []spec.Project{{Name: "Field", Run: &settings.Layer{
			Ceilings:    settings.Ceilings{CallDepth: &one},
			Preferences: settings.Preferences{Model: "offline/b"},
		}}},
	}
	if err := applyRunSettings(p, tenant, w); err != nil {
		t.Fatal(err)
	}
	if err := applyProjects(p, tenant, w); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Agents.Create(context.Background(), tenant, wire.AgentSpec{Name: "lead", Model: "offline", Provider: "offline", SystemPrompt: "Lead."}, "test"); err != nil {
		t.Fatal(err)
	}
	run, err := p.Invoke(context.Background(), wire.NewEvent(wire.Raise{ID: "r-1", Tenant: tenant, Agent: "lead", Origin: "api", Text: "hi",
		Actor: event.Actor{ID: "ada", User: "ada"}, Context: map[string]string{runs.MetaProject: "Field"}}))
	if err != nil {
		t.Fatal(err)
	}
	c, ok, err := p.RunContext(tenant, run.ID)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	if c.Settings.Ceilings.Depth(5) != 1 || c.Settings.Preferences.Model != "offline/b" {
		t.Fatalf("the run's context = %+v", c.Settings)
	}
}

// workspace.run.personal_accounts reaches the platform: with primary
// sign-in, a run its owner files in their Personal project is granted the
// accounts they connected (here none, so an empty list), where without it
// the project grants nothing at all.
func TestTheFilesPersonalAccountsReachAPersonalProject(t *testing.T) {
	p, err := platform.New(platform.Config{Workspace: t.TempDir(), RequirePrimaryPerson: true,
		ConnectionAuth: &connectionauth.Config{Key: bytes.Repeat([]byte{7}, 32), RedirectURL: "https://console.example/callback"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	ctx := context.Background()
	const tenant = "acme"
	owner, err := p.People.SignIn(ctx, tenant, "https://primary.example", "ada")
	if err != nil {
		t.Fatal(err)
	}
	personal, err := p.PersonalProject(auth.Principal{Tenant: tenant, Subject: owner, Kind: auth.User})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Agents.Create(ctx, tenant, wire.AgentSpec{Name: "lead", Model: "offline", Provider: "offline", SystemPrompt: "Lead."}, "test"); err != nil {
		t.Fatal(err)
	}
	for i, on := range []bool{false, true} {
		w := spec.Workspace{Agents: &spec.Agents{Enable: []string{spec.EveryAgent}}, Run: &spec.WorkspaceRun{PersonalAccounts: on}}
		if err := applyRunSettings(p, tenant, w); err != nil {
			t.Fatal(err)
		}
		if err := applyProjects(p, tenant, w); err != nil {
			t.Fatal(err)
		}
		run, err := p.Invoke(ctx, wire.NewEvent(wire.Raise{ID: fmt.Sprintf("r-%d", i), Tenant: tenant, Agent: "lead", Origin: "api", Text: "hi",
			Actor: event.Actor{ID: owner, User: owner}, Context: map[string]string{runs.MetaProject: personal.Name}}))
		if err != nil {
			t.Fatal(err)
		}
		c, ok, err := p.RunContext(tenant, run.ID)
		if err != nil || !ok {
			t.Fatal(ok, err)
		}
		if got := c.Settings.Ceilings.Credentials; (got != nil) != on || len(got) != 0 {
			t.Fatalf("personal_accounts %v: the run's credentials = %#v", on, got)
		}
	}
}
