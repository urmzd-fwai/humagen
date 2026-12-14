package platform

import (
	"fmt"
	"slices"
	"testing"

	"github.com/urmzd/humagen/pkg/library"
	"github.com/urmzd/humagen/pkg/projects"
)

// Every workspace starts with the shipped skills, published, so
// the chat bar's / menu has commands before anyone writes a skill. It follows the shipped
// text until a person revises it, and a platform that ships nothing adds none.
func TestBuiltinSkillsShipOnceAndYieldToAPersonsRevision(t *testing.T) {
	p, _ := configured(t, Config{ShipBuiltins: true})
	ctx := t.Context()
	scope := library.Scope{Kind: "workspace"}
	for range 2 {
		if err := p.EnsureBuiltins(ctx, "acme"); err != nil {
			t.Fatal(err)
		}
	}
	history, err := p.SkillLibrary.History("acme", scope, "skill-creator")
	if err != nil || len(history) != 1 {
		t.Fatalf("history = %d revisions, %v; want one, written once", len(history), err)
	}
	got := history[0]
	if got.By != builtinSkillOwner || got.PublishedAt.IsZero() || got.Instructions == "" {
		t.Fatalf("revision = by %q, published %v; want the platform's, published", got.By, got.PublishedAt)
	}
	published, _, err := p.SkillLibrary.ListPublished("acme", scope)
	var names []string
	for _, d := range published {
		names = append(names, d.Name)
	}
	slices.Sort(names)
	if want := []string{"agent-creator", "assess-agent", "check-access", "check-release", "compare-sources", "diagnose-failure", "draft-plan", "plan-meeting", "reconcile-receipts", "recover-context", "skill-creator", "triage-prs", "verify-work", "write-handoff"}; err != nil || !slices.Equal(names, want) {
		t.Fatalf("published = %v, %v; want %v", names, err, want)
	}

	// A person's revision is theirs: the next start leaves it as they wrote it.
	mine := got.Definition
	mine.Instructions = "Ask what the task is, then write the skill."
	if _, err := p.SkillLibrary.Draft("acme", "ana", scope, mine, got.Version, nil, p.now()); err != nil {
		t.Fatal(err)
	}
	if err := p.EnsureBuiltins(ctx, "acme"); err != nil {
		t.Fatal(err)
	}
	history, err = p.SkillLibrary.History("acme", scope, "skill-creator")
	if err != nil || len(history) != 2 || history[1].By != "ana" {
		t.Fatalf("after a person's revision: %d revisions, %v; want theirs last and nothing added", len(history), err)
	}

	bare, _ := configured(t, Config{})
	if err := bare.EnsureBuiltins(ctx, "acme"); err != nil {
		t.Fatal(err)
	}
	if history, err := bare.SkillLibrary.History("acme", scope, "skill-creator"); err != nil || len(history) != 0 {
		t.Fatalf("a platform that ships nothing has %d revisions, %v; want none", len(history), err)
	}
}

func TestBuiltinSkillsKeepAFullWorkspaceUsable(t *testing.T) {
	p, _ := configured(t, Config{ShipBuiltins: true})
	scope := library.Scope{Kind: "workspace"}
	for i := range library.MaxSkills {
		skill := library.Definition{Skill: projects.Skill{
			Name:         fmt.Sprintf("workspace-skill-%d", i),
			Description:  "A skill from before the upgrade.",
			Instructions: "Read the attached files.",
		}}
		if _, err := p.SkillLibrary.Draft("acme", "ana", scope, skill, 0, nil, p.now()); err != nil {
			t.Fatal(err)
		}
	}
	if err := p.EnsureBuiltins(t.Context(), "acme"); err != nil {
		t.Fatal(err)
	}
	got, _, err := p.SkillLibrary.List("acme", scope)
	if err != nil || len(got) != library.MaxSkills {
		t.Fatalf("library has %d skills, %v; want %d", len(got), err, library.MaxSkills)
	}
	for _, skill := range got {
		if skill.By != "ana" {
			t.Fatalf("skill %s was replaced by %s", skill.Name, skill.By)
		}
	}
}

func TestBuiltinSkillsKeepASkillAtItsRevisionLimit(t *testing.T) {
	p, _ := configured(t, Config{ShipBuiltins: true})
	const tenant = "acme"
	scope := library.Scope{Kind: "workspace"}
	previous := library.Definition{Skill: projects.Skill{
		Name:         "verify-work",
		Description:  "Check the saved work.",
		Instructions: "Read the saved file and check the result.",
	}}
	for i := range library.MaxVersions {
		r, err := p.SkillLibrary.Draft(tenant, builtinSkillOwner, scope, previous, i, nil, p.now())
		if err != nil {
			t.Fatal(err)
		}
		if err := p.publishBuiltinSkill(tenant, scope, r.Name, r.Version); err != nil {
			t.Fatal(err)
		}
	}
	if err := p.EnsureBuiltins(t.Context(), tenant); err != nil {
		t.Fatal(err)
	}
	got, ok, err := p.SkillLibrary.Published(tenant, scope, previous.Name)
	if err != nil || !ok || got.Version != library.MaxVersions || got.Instructions != previous.Instructions {
		t.Fatalf("published at capacity: version=%d, instructions=%q, found=%v, err=%v", got.Version, got.Instructions, ok, err)
	}
	if _, ok, err := p.SkillLibrary.Published(tenant, scope, "write-handoff"); err != nil || !ok {
		t.Fatalf("later skill was not seeded: found=%v, err=%v", ok, err)
	}
}

func TestTeamSkillsPinOnlyReadTools(t *testing.T) {
	p, _ := configured(t, Config{ShipBuiltins: true})
	if err := p.EnsureBuiltins(t.Context(), "acme"); err != nil {
		t.Fatal(err)
	}
	for _, def := range builtinSkills() {
		switch def.Name {
		case "agent-creator", "skill-creator", "verify-work", "recover-context":
			continue
		}
		for _, person := range []string{"ada", "ben"} {
			skill, ok := p.librarySkill("acme", "", person, def.Name)
			if !ok || skill.Tools == nil || len(*skill.Tools) == 0 {
				t.Fatalf("%s has no limit for %s", def.Name, person)
			}
			for _, name := range *skill.Tools {
				tool, ok := p.runTool(name)
				if !ok || !tool.ReadOnly {
					t.Errorf("%s allows %s", def.Name, name)
				}
			}
		}
	}
}

func TestBuiltinSkillUpgradeAppliesOnlyToolLimitChange(t *testing.T) {
	p, _ := configured(t, Config{ShipBuiltins: true})
	scope := library.Scope{Kind: "workspace"}
	for _, def := range builtinSkills() {
		if def.Name != "write-handoff" {
			continue
		}
		def.Tools = nil
		if _, err := p.SkillLibrary.Draft("acme", builtinSkillOwner, scope, def, 0, nil, p.now()); err != nil {
			t.Fatal(err)
		}
		if err := p.publishBuiltinSkill("acme", scope, def.Name, 1); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if err := p.EnsureBuiltins(t.Context(), "acme"); err != nil {
			t.Fatal(err)
		}
	}
	r, ok, err := p.SkillLibrary.Published("acme", scope, "write-handoff")
	if err != nil || !ok || r.Version != 2 || !slices.Equal(r.Tools, []string{ToolProjectChanges, ToolGetContext}) {
		t.Fatalf("handoff revision %d tools %v: %v", r.Version, r.Tools, err)
	}
}
