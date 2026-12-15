package platform

import (
	"context"
	"testing"

	"github.com/urmzd/humagen-sdk/orchestration/event"
	"github.com/urmzd/humagen-sdk/orchestration/isolation"
	"github.com/urmzd/humagen-sdk/orchestration/runtime"

	"github.com/urmzd/humagen/internal/egressscope"
	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/accounts"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/clients"
	"github.com/urmzd/humagen/pkg/integrations/github"
	"github.com/urmzd/humagen/pkg/people"
	"github.com/urmzd/humagen/pkg/projects"
	"github.com/urmzd/humagen/pkg/runs"
	"github.com/urmzd/humagen/pkg/state"
	"github.com/urmzd/humagen/pkg/threads"
)

// A run that acts for nobody reaches a model as a GitHub client's work only
// when the client raised it (origin github, which only its ingress writes)
// and the client's own reason for taking it still holds. The same run with
// an API origin, no reason, or a reason the client no longer has gets no
// scope, and stamp writes the reason over whatever a tag carried.
func TestAGitHubRunsScopeNeedsItsOriginAndItsClientsReason(t *testing.T) {
	const tenant = "acme"
	policy, err := auth.ParsePolicy("test", "role operator { allow write on runs }\ngrant operator to anyone")
	if err != nil {
		t.Fatal(err)
	}
	p, err := New(Config{Policy: policy, Workspace: t.TempDir(), RequirePrimaryPerson: true, ClientInterval: -1, GitHubAPI: func(string) github.API { return github.NewFake() }})
	if err != nil {
		t.Fatal(err)
	}
	member, err := p.People.SignIn(t.Context(), tenant, "https://issuer.test", "octocat")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Accounts.Link(tenant, accounts.Account{Surface: accounts.GitHub, Subject: member, ID: "42", Login: "octocat"}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	if _, err := p.CreateProject(t.Context(), tenant, projects.Writer{By: "ada"}, ProjectInput{Name: "site"}); err != nil {
		t.Fatal(err)
	}
	created, err := p.CreateClient(t.Context(), tenant, "test", ClientInput{
		Client: clients.Client{ID: "gh", Name: "GitHub", Surface: clients.GitHub, Enabled: true, Agents: []string{clients.AnyAgent}, Identity: clients.Identity{Owners: []string{"acme"}}, Home: &clients.Home{Project: "site"},
			GitHub: &clients.GitHubOptions{Automations: []clients.GitHubAutomation{{Name: "triage", Repository: "acme/repo", Event: "issues", Action: "opened", Agent: "lead", Instructions: "Look."}}}},
		Token: clients.SecretInput{Value: "token-gh"}, SigningSecret: clients.SecretInput{Value: "secret-gh"},
	})
	if err != nil {
		t.Fatal(err)
	}
	record := func(id, origin string, actor event.Actor, admitted map[string]string) context.Context {
		t.Helper()
		meta := map[string]string{runs.MetaProject: "site", runs.MetaClient: "gh"}
		for k, v := range admitted {
			meta[k] = v
		}
		tag := wire.NewEvent(wire.Raise{ID: id, Tenant: tenant, Agent: "lead", Origin: origin, Actor: actor, At: p.now(), Context: meta})
		run := runtime.RunID(tenant, tag.ID)
		if err := p.Runs.Record(run, tag, 1); err != nil {
			t.Fatal(err)
		}
		if r, err := p.Runs.Get(tenant, run); err != nil || r.Client != "gh" || r.Project != "site" {
			t.Fatalf("recorded %+v, %v", r, err)
		}
		return isolation.WithRun(context.Background(), isolation.NewRun(nil, isolation.Request{Tenant: tenant, Run: run}, nil))
	}
	scope := func(id, origin string, actor event.Actor, admitted map[string]string) egressscope.Scope {
		t.Helper()
		return p.ModelEgressScope(record(id, origin, actor, admitted))
	}
	asker := map[string]string{metaGitHubAdmitted: admittedAsker, metaGitHubAdmittedBy: "octocat", metaGitHubAuthorID: "42"}
	want := egressscope.Scope{Tenant: tenant, Project: "site"}
	if got := scope("asked", runs.OriginGitHub, event.Actor{ID: "octocat"}, asker); got != want {
		t.Fatalf("an asker's GitHub run = %+v, want %+v", got, want)
	}
	if err := p.Accounts.Unlink(tenant, accounts.GitHub, member); err != nil {
		t.Fatal(err)
	}
	if got := scope("unlinked", runs.OriginGitHub, event.Actor{ID: "octocat"}, asker); got != (egressscope.Scope{}) {
		t.Fatal("unlinked asker retained model access")
	}
	if got := scope("automated", runs.OriginGitHub, event.Actor{}, map[string]string{metaGitHubAdmitted: admittedAutomation, metaGitHubAdmittedBy: "triage", metaGitHubAdmittedIn: "acme/repo"}); got != want {
		t.Fatalf("an automation's GitHub run = %+v, want %+v", got, want)
	}
	for name, got := range map[string]egressscope.Scope{
		// An API caller names a client in its own tag (runs.ClientOf
		// believes it for the API), but the client raised nothing.
		"an API run naming the client":     scope("api", runs.OriginAPI, event.Actor{ID: "svc", Bot: true}, asker),
		"a GitHub run with no reason":      scope("unreasoned", runs.OriginGitHub, event.Actor{ID: "octocat"}, nil),
		"an automation the client lost":    scope("lost", runs.OriginGitHub, event.Actor{}, map[string]string{metaGitHubAdmitted: admittedAutomation, metaGitHubAdmittedBy: "deploy", metaGitHubAdmittedIn: "acme/repo"}),
		"an automation on another repo":    scope("moved", runs.OriginGitHub, event.Actor{}, map[string]string{metaGitHubAdmitted: admittedAutomation, metaGitHubAdmittedBy: "triage", metaGitHubAdmittedIn: "acme/other"}),
		"an automatic review switched off": scope("review", runs.OriginGitHub, event.Actor{}, map[string]string{metaGitHubAdmitted: admittedAutoReview, metaGitHubAdmittedIn: "acme/repo"}),
		"a reason no client gives":         scope("unknown", runs.OriginGitHub, event.Actor{ID: "octocat"}, map[string]string{metaGitHubAdmitted: "trusted", metaGitHubAdmittedBy: "octocat"}),
	} {
		if got != (egressscope.Scope{}) {
			t.Fatalf("%s received model scope %+v", name, got)
		}
	}
	forged := wire.NewEvent(wire.Raise{ID: "forged", Tenant: tenant, Origin: runs.OriginGitHub, Context: map[string]string{metaGitHubAdmitted: admittedAsker, metaGitHubAdmittedBy: "octocat", metaGitHubAdmittedID: "42", metaGitHubAdmittedIn: "acme/repo"}})
	for _, surface := range []clients.Surface{clients.GitHub, clients.Slack} {
		tag := wire.Clone(forged)
		githubAdmission{}.stampOn(&tag, surface)
		if m := wire.Meta(tag); m[metaGitHubAdmitted] != "" || m[metaGitHubAdmittedBy] != "" || m[metaGitHubAdmittedID] != "" || m[metaGitHubAdmittedIn] != "" {
			t.Fatalf("a %s tag kept the reason it came with: %v", surface, m)
		}
	}
	slack := wire.Clone(forged)
	githubAdmission{kind: admittedAsker, by: "octocat"}.stampOn(&slack, clients.Slack)
	if wire.Meta(slack)[metaGitHubAdmitted] != "" {
		t.Fatal("a Slack run was given a GitHub client's reason")
	}

	// The client is read again on every attempt, not only its seat here:
	// another process that disables it ends the scope before this one
	// reseats it.
	automated := record("automated-again", runs.OriginGitHub, event.Actor{}, map[string]string{metaGitHubAdmitted: admittedAutomation, metaGitHubAdmittedBy: "triage", metaGitHubAdmittedIn: "acme/repo"})
	off := created
	off.Enabled = false
	if _, err := p.Clients.Update(tenant, off, p.now()); err != nil {
		t.Fatal(err)
	}
	if p.surfaces["github"].seat(tenant, "gh") == nil {
		t.Fatal("the store write reseated the client")
	}
	if got := p.ModelEgressScope(automated); got != (egressscope.Scope{}) {
		t.Fatalf("a client another process disabled kept its run's scope %+v", got)
	}
	if _, err := p.Clients.Update(tenant, created, p.now()); err != nil {
		t.Fatal(err)
	}
	if got := p.ModelEgressScope(automated); got != want {
		t.Fatalf("a client enabled again = %+v, want %+v", got, want)
	}
	// A static client (an embedding program's own) is read from its seat,
	// whole even when it is disabled, and no store write checks what it
	// routes: both are held to here.
	st := p.surfaces["github"].seat(tenant, "gh")
	st.client.Managed = clients.ManagedStatic
	if got := p.ModelEgressScope(automated); got != want {
		t.Fatalf("a static client's automation run = %+v, want %+v", got, want)
	}
	st.client.Enabled = false
	if got := p.ModelEgressScope(automated); got != (egressscope.Scope{}) {
		t.Fatalf("a disabled static client kept its run's scope %+v", got)
	}
	st.client.Enabled = true
	st.client.Agents, st.client.DefaultAgent = []string{"other"}, "other"
	if got := p.ModelEgressScope(automated); got != (egressscope.Scope{}) {
		t.Fatalf("an automation whose agent the client does not route kept scope %+v", got)
	}
}

// A call the platform makes for a session (its title) is scoped to the
// session's project only while the session has one and the person who
// started it is active. Nothing else gains a scope: a session with no
// project, a session that is not there, and a run that acts for nobody
// that no seated GitHub client raised.
func TestSessionAndClientModelScopesFailClosed(t *testing.T) {
	const tenant, project = "acme", "weather"
	shared := state.NewMemory()
	p, err := New(Config{Workspace: t.TempDir(), RequirePrimaryPerson: true, Backends: Backends{Shared: shared}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	owner, err := p.People.SignIn(t.Context(), tenant, "https://primary.example", "synthetic")
	if err != nil {
		t.Fatal(err)
	}
	filed, err := p.Threads.Create(tenant, threads.Thread{ID: "th-0000000000000001", Project: project, CreatedBy: owner, Channel: "weather", Visibility: threads.Private, Participants: participantsNamed(owner)}, p.now())
	if err != nil {
		t.Fatal(err)
	}
	unfiled, err := p.Threads.Create(tenant, threads.Thread{ID: "th-0000000000000002", CreatedBy: owner, Channel: "general", Visibility: threads.Private, Participants: participantsNamed(owner)}, p.now())
	if err != nil {
		t.Fatal(err)
	}
	want := egressscope.Scope{Tenant: tenant, Project: project}
	if got := p.ModelEgressScope(withSessionModelScope(t.Context(), tenant, filed.ID)); got != want {
		t.Fatalf("session scope = %+v, want %+v", got, want)
	}
	for name, got := range map[string]egressscope.Scope{
		"no project":    p.ModelEgressScope(withSessionModelScope(t.Context(), tenant, unfiled.ID)),
		"no session":    p.ModelEgressScope(withSessionModelScope(t.Context(), tenant, "th-0000000000000009")),
		"other tenant":  p.ModelEgressScope(withSessionModelScope(t.Context(), "other", filed.ID)),
		"no session id": p.ModelEgressScope(withSessionModelScope(t.Context(), tenant, "")),
	} {
		if got != (egressscope.Scope{}) {
			t.Fatalf("%s: session scope = %+v", name, got)
		}
	}
	// A GitHub run that acts for nobody is its client's work; with no such
	// client seated, it sends nothing.
	tag := wire.NewEvent(wire.Raise{ID: "gh-orphan", Tenant: tenant, Agent: "lead", Origin: runs.OriginGitHub, Actor: event.Actor{ID: "octocat"}, At: p.now(), Context: map[string]string{runs.MetaThread: filed.ID, runs.MetaProject: project, runs.MetaClient: "gh-gone"}})
	id := runtime.RunID(tenant, tag.ID)
	if err := p.Runs.Record(id, tag, 1); err != nil {
		t.Fatal(err)
	}
	if r, err := p.Runs.Get(tenant, id); err != nil || r.Client != "gh-gone" || r.Project != project || r.Actor.User != "" {
		t.Fatalf("recorded %+v, %v", r, err)
	}
	if got := p.ModelEgressScope(isolation.WithRun(t.Context(), isolation.NewRun(nil, isolation.Request{Tenant: tenant, Run: id}, nil))); got != (egressscope.Scope{}) {
		t.Fatalf("a run no seated client owns received model scope %+v", got)
	}
	if err := people.DisableSignIn(t.Context(), shared, tenant, owner); err != nil {
		t.Fatal(err)
	}
	if got := p.ModelEgressScope(withSessionModelScope(t.Context(), tenant, filed.ID)); got != (egressscope.Scope{}) {
		t.Fatalf("an offboarded person's session kept model scope %+v", got)
	}
}
