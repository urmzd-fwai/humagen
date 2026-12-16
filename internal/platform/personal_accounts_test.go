package platform

import (
	"errors"
	"slices"
	"strings"
	"testing"

	sdktypes "github.com/urmzd/humagen-sdk/agent/types"
	"github.com/urmzd/humagen/pkg/personctx"
	"github.com/urmzd/humagen/pkg/projects"
	runsettings "github.com/urmzd/humagen/pkg/settings"
	"github.com/urmzd/humagen/pkg/state"
	"github.com/urmzd/humagen/pkg/threads"
)

// With workspace.run.personal_accounts on, a person's own Personal project
// grants the accounts that person connected, as if it listed their IDs in
// run.ceilings.credentials. Only theirs, only there, and only to a run that
// acts for them: another person's account, a shared project, a run acting
// for someone else and a workspace that has not opted in get none. The
// workspace and the person still narrow the grant, and turning it off stops
// a run that already has the tools.
func TestAPersonalProjectGrantsOnlyItsOwnersAccounts(t *testing.T) {
	cfg, sign := projectTestConsent(t)
	client, calls, requests, _ := projectTestMCP(t)
	p, err := New(Config{Workspace: t.TempDir(), RequirePrimaryPerson: true, Backends: Backends{Shared: state.NewMemory()}, ConnectionAuth: cfg, PersonalHTTP: client})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	ctx := t.Context()
	const tenant = "acme"
	alice, err := p.People.SignIn(ctx, tenant, "https://primary.example", "alice")
	if err != nil {
		t.Fatal(err)
	}
	bob, err := p.People.SignIn(ctx, tenant, "https://primary.example", "bob")
	if err != nil {
		t.Fatal(err)
	}
	enrollReviewAccounts(t, p, tenant, alice, sign, "work")
	enrollReviewAccounts(t, p, tenant, bob, sign, "bobs")
	idOf := func(who string) string {
		t.Helper()
		creds, err := p.ConnectionAuth.Credentials(ctx, tenant, who)
		if err != nil || len(creds) != 1 {
			t.Fatalf("credentials of %s: %v, %v", who, creds, err)
		}
		return creds[0].ID
	}
	aliceID, bobID := idOf(alice), idOf(bob)
	workspace := runsettings.Layer{Ceilings: runsettings.Ceilings{ToolServers: []string{"mcp.notion.com"}}}
	if err := p.SetRunSettings(tenant, workspace, nil); err != nil {
		t.Fatal(err)
	}
	who := person(tenant, alice)
	host := personctx.ToolServer{Name: "notes", OAuth: "notion", URL: namedMCP}
	if host.Tools, err = p.ReviewPersonTools(ctx, who, host, aliceID); err != nil {
		t.Fatal(err)
	}
	if _, err := p.SetPersonContext(ctx, who, personctx.Input{ToolServers: []personctx.ToolServer{host}}); err != nil {
		t.Fatal(err)
	}
	personal, err := p.PersonalProject(who)
	if err != nil {
		t.Fatal(err)
	}
	bobsPersonal, err := p.PersonalProject(person(tenant, bob))
	if err != nil {
		t.Fatal(err)
	}
	const shared = "Launch"
	if _, err := p.CreateProject(ctx, tenant, projects.Writer{By: alice}, ProjectInput{Name: shared}); err != nil {
		t.Fatal(err)
	}

	// toolsIn admits a run for Alice filed in project, in her own private
	// conversation, pinned as Invoke pins it, and offers its turn her tools.
	toolsIn := func(project string) ([]sdktypes.Tool, error) {
		t.Helper()
		pinned, err := p.newRunContext(ctx, tenant, project, nil, alice)
		if err != nil {
			t.Fatal(err)
		}
		req := requestWith(t, pinned)
		req.Definition.Spec.Tools = []string{personToolsGrant}
		req.Tenant = tenant
		req.RunID = recordRunWith(t, p, tenant, "lead", alice, threads.Thread{Project: project, Visibility: threads.Private, Participants: participantsNamed(alice)}, &pinned)
		group, err := p.personalToolGroup(ctx, req, PersonActor(alice), false)
		return group.Tools, err
	}
	noGrant := func(why string, tools []sdktypes.Tool, err error) {
		t.Helper()
		var note interface{ ModelNote() string }
		if len(tools) != 0 || !errors.As(err, &note) || !strings.Contains(note.ModelNote(), "project credential grant") {
			t.Fatalf("%s: %d tools, %v; want none, for the missing grant", why, len(tools), err)
		}
	}
	credentialsOf := func(project, actor string) []string {
		t.Helper()
		resolved, err := p.resolveRunSettings(ctx, tenant, project, nil, actor)
		if err != nil {
			t.Fatal(err)
		}
		return resolved.Ceilings.Credentials
	}

	// Off, as before: her Personal project lists nothing, so it grants nothing.
	tools, err := toolsIn(personal.Name)
	noGrant("off", tools, err)
	if got := credentialsOf(personal.Name, alice); got != nil {
		t.Fatalf("off: her Personal project grants %v", got)
	}

	// On: her run there offers her account, and only hers.
	p.SetPersonalAccounts(tenant, true)
	tools, err = toolsIn(personal.Name)
	if err != nil || len(tools) != len(host.Tools) {
		t.Fatalf("on: %d tools, %v; want her %d", len(tools), err, len(host.Tools))
	}
	work := "work/" + aliceID
	var read sdktypes.Tool
	for _, tool := range tools {
		d := tool.Definition()
		if !slices.Equal(d.Parameters.Properties["account"].Enum, []string{work}) {
			t.Fatalf("on: %s offers %v; want only her account", d.Name, d.Parameters.Properties["account"].Enum)
		}
		if strings.HasSuffix(d.Name, "read") {
			read = tool
		}
	}
	if _, err := read.Execute(ctx, map[string]any{"account": work}); err != nil {
		t.Fatal(err)
	}
	if got := <-calls; got.bearer != "Bearer test-bearer-work" {
		t.Fatalf("on: the call carried %q; want her account's token", got.bearer)
	}

	// Bob's account is never hers to use: not offered, not callable, and
	// not in her grant.
	before := requests.Load()
	for _, selector := range []string{"bobs/" + bobID, bobID} {
		if _, err := read.Execute(ctx, map[string]any{"account": selector}); !errors.Is(err, ErrForbidden) {
			t.Fatalf("Bob's account %q: %v; want forbidden", selector, err)
		}
	}
	if requests.Load() != before {
		t.Fatal("a call naming Bob's account reached the server")
	}
	if got := credentialsOf(personal.Name, alice); !slices.Equal(got, []string{aliceID}) {
		t.Fatalf("her grant = %v; want only her account", got)
	}
	// A run acting for someone else gets no grant in a Personal project:
	// Bob in hers, Alice in his.
	if got := credentialsOf(personal.Name, bob); got != nil {
		t.Fatalf("Bob in her Personal project is granted %v", got)
	}
	if got := credentialsOf(bobsPersonal.Name, alice); got != nil {
		t.Fatalf("Alice in Bob's Personal project is granted %v", got)
	}

	// A shared project grants nothing.
	tools, err = toolsIn(shared)
	noGrant("a shared project", tools, err)

	// The workspace's list narrows the grant, and so does her own.
	narrowed := workspace
	narrowed.Ceilings.Credentials = []string{bobID}
	if err := p.SetRunSettings(tenant, narrowed, nil); err != nil {
		t.Fatal(err)
	}
	tools, err = toolsIn(personal.Name)
	noGrant("narrowed by the workspace", tools, err)
	if err := p.SetRunSettings(tenant, workspace, nil); err != nil {
		t.Fatal(err)
	}
	own, err := p.PersonContext(who)
	if err != nil {
		t.Fatal(err)
	}
	own, err = p.SetPersonContext(ctx, who, personctx.Input{ToolServers: own.ToolServers, Run: runsettings.Layer{Ceilings: runsettings.Ceilings{Credentials: []string{bobID}}}, Version: own.Version})
	if err != nil {
		t.Fatal(err)
	}
	if got := credentialsOf(personal.Name, alice); got == nil || len(got) != 0 {
		t.Fatalf("narrowed by her own list: granted %v; want none", got)
	}
	if _, err := p.SetPersonContext(ctx, who, personctx.Input{ToolServers: own.ToolServers, Version: own.Version}); err != nil {
		t.Fatal(err)
	}

	// Off again: the run that has the tools can no longer call them.
	p.SetPersonalAccounts(tenant, false)
	before = requests.Load()
	if _, err := read.Execute(ctx, map[string]any{"account": work}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("turned off: %v; want forbidden", err)
	}
	if requests.Load() != before {
		t.Fatal("a call after the grant was turned off reached the server")
	}
}
