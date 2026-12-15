package platform_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/urmzd/humagen/internal/platform"
	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/projects"
)

func TestBuiltinNamesAndReviewGrants(t *testing.T) {
	want := []string{"humagen-writer", "humagen-analyst", "code-reviewer", "security-reviewer", "architect-reviewer", "qa-reviewer", "skill-runner", "approver", "housekeeper", "humagen-coder"}
	if !slices.Equal(platform.Builtins(), want) {
		t.Fatalf("builtins = %v, want %v", platform.Builtins(), want)
	}
	p, err := platform.New(platform.Config{Workspace: t.TempDir(), TestBuiltinProvider: "offline", TestBuiltinModel: "offline"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	if err := p.EnsureBuiltins(context.Background(), "acme"); err != nil {
		t.Fatal(err)
	}
	install(t, p, "acme", "humagen/core", "humagen/review", "humagen/code")
	revs, _, err := p.AgentDirectory(context.Background(), "acme", wire.Page{Size: 100})
	if err != nil {
		t.Fatal(err)
	}
	// The entry agent is held to its own rules in entry_test.go.
	revs = slices.DeleteFunc(revs, func(r wire.Revision) bool { return r.Spec.Name == platform.BuiltinEntry })
	if len(revs) != len(want) {
		t.Fatalf("directory contains %d agents, want %d", len(revs), len(want))
	}
	for _, r := range revs {
		if !slices.Contains(want, r.Spec.Name) {
			t.Fatalf("directory contains %s", r.Spec.Name)
		}
		if !platform.IsBuiltin(r.Spec.Name) || r.CreatedBy != "platform" {
			t.Fatalf("agent is not platform-owned: %+v", r)
		}
		if err := r.Spec.Validate(); err != nil {
			t.Fatalf("invalid builtin %s: %v", r.Spec.Name, err)
		}
		if r.Spec.Name == platform.BuiltinCodeReviewer {
			got := slices.Clone(r.Spec.Access.Spawn)
			wantSpawn := []string{"security-reviewer", "architect-reviewer", "qa-reviewer"}
			slices.Sort(got)
			slices.Sort(wantSpawn)
			if !slices.Equal(got, wantSpawn) {
				t.Fatalf("code-reviewer spawn = %v, want %v", got, wantSpawn)
			}
		} else if len(r.Spec.Access.Spawn) != 0 {
			t.Fatalf("%s may spawn %v", r.Spec.Name, r.Spec.Access.Spawn)
		}
		// The approval agent decides calls; it takes no messages and calls nothing.
		if r.Spec.Name == platform.BuiltinApprover && (len(r.Spec.Tools) != 0 || !r.Spec.TaggedOnly || r.Spec.Package == nil || r.Spec.Package.Name != "humagen/system") {
			t.Fatalf("approver = %+v", r.Spec)
		}
		// The housekeeper answers the housekeeping it is assigned, with no
		// tools, beside the approval agent.
		if r.Spec.Name == platform.BuiltinHousekeeper && (len(r.Spec.Tools) != 0 || !r.Spec.TaggedOnly || r.Spec.Effort != "low" || r.Spec.Package == nil || r.Spec.Package.Name != "humagen/system") {
			t.Fatalf("housekeeper = %+v", r.Spec)
		}
		if r.Spec.Name == platform.BuiltinCoder {
			tools := []string{platform.ToolFileList, platform.ToolFileRead, platform.ToolFileWrite, platform.ToolGitHubDraft, platform.ToolGitHubPushPR, "github_workflow_status", platform.ToolPublish, platform.ToolShell}
			if r.Spec.Package == nil || r.Spec.Package.Name != "humagen/code" || !slices.Equal(r.Spec.Tools, tools) {
				t.Fatalf("coding package has unexpected permissions: %+v", r.Spec)
			}
		}
		if slices.Contains(want[2:7], r.Spec.Name) {
			tools := []string{platform.ToolFileRead, platform.ToolFileList, "github_read_context", "github_read_file"}
			if r.Spec.Name == platform.BuiltinCodeReviewer {
				// The lead reviewer may also turn a reply into a review,
				// which changes nothing in the repository, and load a
				// skill, which runs read-only as skill-runner.
				// It submits its review with submit_review, which the host
				// posts under the agent's review policy.
				// It looks up public facts, such as a model name or a
				// version, with the web tools.
				tools = append(append(tools, platform.WebTools()...), platform.ToolStartReview, platform.ToolSubmitReview, platform.ToolUseSkill)
			}
			slices.Sort(tools)
			got := slices.Clone(r.Spec.Tools)
			slices.Sort(got)
			if !slices.Equal(got, tools) {
				t.Fatalf("%s tools = %v, want %v", r.Spec.Name, got, tools)
			}
			if r.Spec.Name != platform.BuiltinCodeReviewer {
				pol, err := p.CallPolicy(context.Background(), "acme", r.Spec.Name)
				if err != nil || !pol.Admits(platform.BuiltinCodeReviewer) || pol.NeedsApproval(platform.BuiltinCodeReviewer) {
					t.Fatalf("specialist policy = %+v, %v", pol, err)
				}
			}
		}
	}
}

// Platform-owned review grants are restored, while unchanged specs stay pinned.
func TestBuiltinReviewGrantsFollowThePlatform(t *testing.T) {
	ctx := context.Background()
	p, err := platform.New(platform.Config{Workspace: t.TempDir(), TestBuiltinProvider: "offline", TestBuiltinModel: "offline"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	if err := p.EnsureBuiltins(ctx, "acme"); err != nil {
		t.Fatal(err)
	}
	install(t, p, "acme", "humagen/core", "humagen/review", "humagen/code")
	for _, name := range platform.Builtins()[3:] {
		r, err := p.Agents.Get(ctx, "acme", name, 0)
		if err != nil {
			t.Fatal(err)
		}
		if name == platform.BuiltinCodeReviewer {
			r.Spec.Access.Spawn = nil
		} else {
			r.Spec.Access.Spawn = []string{platform.BuiltinCodeReviewer}
		}
		r.Spec.Access.WorkspaceAreas = []string{"unexpected"}
		if _, err := p.Agents.Revise(ctx, "acme", r.Spec, r.Rev, "platform"); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if err := p.EnsureBuiltins(ctx, "acme"); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range platform.Builtins()[3:] {
		r, err := p.Agents.Get(ctx, "acme", name, 0)
		if err != nil {
			t.Fatal(err)
		}
		if r.Rev != 3 || len(r.Spec.Access.WorkspaceAreas) != 0 {
			t.Fatalf("reviewer grants were not restored idempotently: %+v", r)
		}
		want := []string(nil)
		if name == platform.BuiltinCodeReviewer {
			want = []string{platform.BuiltinSecurityReviewer, platform.BuiltinArchitectReviewer, platform.BuiltinQAReviewer}
		}
		slices.Sort(want)
		if !slices.Equal(r.Spec.Access.Spawn, want) {
			t.Fatalf("%s spawn = %v, want %v", name, r.Spec.Access.Spawn, want)
		}
	}
}

// The new directory must not invalidate a saved revision or the old handles
// used by schedules, project lists, client grants and historical runs.
func TestBuiltinCompatibilitySurvivesRestart(t *testing.T) {
	eachBackend(t, func(t *testing.T, first platform.Backends, again func() platform.Backends) {
		ctx := context.Background()
		original, err := first.Agents.Create(ctx, "acme", wire.AgentSpec{Name: "humagen-analyst", Provider: "offline", Model: "offline", SystemPrompt: "Old instructions"}, "platform")
		if err != nil {
			t.Fatal(err)
		}
		p, err := platform.New(platform.Config{Backends: first, Workspace: t.TempDir(), TestBuiltinProvider: "offline", TestBuiltinModel: "offline"})
		if err != nil {
			t.Fatal(err)
		}
		if err := p.EnsureBuiltins(ctx, "acme"); err != nil {
			t.Fatal(err)
		}
		// A workspace from before the store has every package.
		install(t, p, "acme", "humagen/core", "humagen/review", "humagen/code")
		pinned, err := p.Agents.Get(ctx, "acme", "humagen-analyst", original.Rev)
		if err != nil || pinned.Hash != original.Hash || pinned.Spec.SystemPrompt != original.Spec.SystemPrompt {
			t.Fatalf("saved revision changed: %+v, %v", pinned, err)
		}
		if err := p.Close(); err != nil {
			t.Fatal(err)
		}
		p, err = platform.New(platform.Config{Backends: again(), Workspace: t.TempDir(), TestBuiltinProvider: "offline", TestBuiltinModel: "offline"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = p.Close() })
		if err := p.EnsureBuiltins(ctx, "acme"); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"humagen-analyst", "humagen-writer", "humagen-builder"} {
			rev, err := p.Agents.Get(ctx, "acme", name, 0)
			if err != nil || rev.Spec.Name != name || !platform.IsBuiltin(name) {
				t.Fatalf("compatibility handle %s: %+v, %v", name, rev, err)
			}
		}
		pinned, err = p.Agents.Get(ctx, "acme", "humagen-analyst", original.Rev)
		if err != nil || pinned.Hash != original.Hash {
			t.Fatalf("pinned revision after restart: %+v, %v", pinned, err)
		}
		rows, _, err := p.AgentDirectory(ctx, "acme", wire.Page{Size: 100})
		if err != nil || len(rows) != len(platform.Builtins())+1 { // and the entry agent
			t.Fatalf("directory after restart = %v, %v", rows, err)
		}
	})
}

func TestBuiltinRenameNeverOverwritesACustomAgent(t *testing.T) {
	ctx := context.Background()
	store := wire.NewMemoryAgents()
	old, err := store.Create(ctx, "acme", wire.AgentSpec{Name: "humagen-analyst", Provider: "offline", Model: "offline", SystemPrompt: "My custom work"}, "ada")
	if err != nil {
		t.Fatal(err)
	}
	p, err := platform.New(platform.Config{Backends: platform.Backends{Agents: store}, Workspace: t.TempDir(), TestBuiltinProvider: "offline", TestBuiltinModel: "offline"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	// A store agent's name is the workspace's until it installs the
	// package, which is refused while one of its own agents holds it.
	if err := p.EnsureBuiltins(ctx, "acme"); err != nil {
		t.Fatal(err)
	}
	if _, err := p.InstallPackage(ctx, installer, "humagen/core"); !errors.Is(err, platform.ErrStoreConflict) {
		t.Fatalf("install over a custom agent = %v", err)
	}
	got, err := store.Get(ctx, "acme", old.Spec.Name, 0)
	if err != nil || got.Hash != old.Hash || got.Rev != old.Rev {
		t.Fatalf("custom agent changed: %+v, %v", got, err)
	}
	// An agent every workspace has is never written over either.
	mine, err := store.Create(ctx, "globex", wire.AgentSpec{Name: platform.BuiltinApprover, Provider: "offline", Model: "offline", SystemPrompt: "Mine"}, "ada")
	if err != nil {
		t.Fatal(err)
	}
	if err := p.EnsureBuiltins(ctx, "globex"); err == nil {
		t.Fatal("custom approver overwritten")
	}
	if got, err := store.Get(ctx, "globex", mine.Spec.Name, 0); err != nil || got.Hash != mine.Hash {
		t.Fatalf("custom approver changed: %+v, %v", got, err)
	}
}

func TestBuiltinRoutingUsesTheProjectGrant(t *testing.T) {
	ctx := context.Background()
	p, err := platform.New(platform.Config{Workspace: t.TempDir(), TestBuiltinProvider: "offline", TestBuiltinModel: "offline"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	install(t, p, "acme", "humagen/core")
	_, err = p.SetProjectAgents(ctx, "acme", "~", projects.Writer{By: "ada", Govern: true}, platform.AgentsInput{Enable: []string{"humagen-analyst"}, Allow: []string{"humagen-analyst"}})
	if err != nil {
		t.Fatal(err)
	}
	ds, err := p.Route(ctx, "acme", "", "runs failures alerts")
	if err != nil || len(ds) != 1 || ds[0].Agent != "humagen-analyst" {
		t.Fatalf("routing grant = %+v, %v", ds, err)
	}
	if err := p.Available("acme", "", "humagen-writer"); err == nil {
		t.Fatal("the project grant allowed another agent")
	}
}
