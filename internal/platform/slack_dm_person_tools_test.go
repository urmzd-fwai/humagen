package platform

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/urmzd/humagen-sdk/orchestration/runtime"
	"github.com/urmzd/humagen/internal/egressscope"
	"github.com/urmzd/humagen/internal/guardtest"
	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/accounts"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/people"
	"github.com/urmzd/humagen/pkg/personctx"
	"github.com/urmzd/humagen/pkg/runs"
	runsettings "github.com/urmzd/humagen/pkg/settings"
	"github.com/urmzd/humagen/pkg/state"
)

// With primary sign-in, as in production, a direct message between a linked
// person and the embedded Humagen app is a conversation that person alone
// reads: the run it starts passes the audience check their own plugins
// need, as their private console conversation does. What it reaches then
// depends only on what reaches any run of theirs: an account they connected,
// tools they approved, and the run's project listing that account in
// run.ceilings.credentials. A DM files in their Personal project, so
// workspace.run.personal_accounts grants it their accounts too.
//
// Nothing else on Slack starts a run that acts for them: a group DM, a
// private channel and a public channel get the shared reply, which has no
// tools; a Slack Connect member asking in a shared channel, a DM from a
// Slack user nobody linked or linked only in another team, and a DM the app
// reports as anything but a direct message are refused.
func TestASlackDirectMessageIsWhereAPersonUsesTheirOwnPlugins(t *testing.T) {
	ctx := t.Context()
	st := state.NewMemory()
	dir, err := people.Open(st)
	if err != nil {
		t.Fatal(err)
	}
	const tenant, user, team = "t", "U0ANA", "T0TEAM"
	owner, err := dir.SignIn(ctx, tenant, "https://issuer.test", "employee")
	if err != nil {
		t.Fatal(err)
	}
	pol, err := auth.ParsePolicy("test", "role viewer { allow read on * }\nrole operator extends viewer { allow write on runs }\ngrant operator to subject \""+owner+"\"\n")
	if err != nil {
		t.Fatal(err)
	}
	consent, sign := projectTestConsent(t)
	mcpClient, _, _, _ := projectTestMCP(t)
	models := guardtest.Start(t)
	var host *Platform
	registry := NewProtectedChat(models.Guard, models.Scope(func(ctx context.Context) egressscope.Scope { return host.ModelEgressScope(ctx) }), slog.New(slog.DiscardHandler), nil)
	block, keys := models.Anthropic()
	registry.Declare(KindAnthropic, KindAnthropic, block, keys)
	p, err := New(Config{
		Workspace: t.TempDir(), RequirePrimaryPerson: true, Backends: Backends{Shared: st}, Policy: pol,
		ConnectionAuth: consent, PersonalHTTP: mcpClient, ProtectedChat: registry,
		TestBuiltinProvider: KindAnthropic, TestBuiltinModel: "claude-sonnet-5-5",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	host = p
	machine := SlackAppMachine(team)
	c, err := p.ApplySlackApp(ctx, tenant, "file", SlackApp{Team: team, Machine: machine})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Accounts.Link(tenant, accounts.Account{Surface: accounts.Slack, Team: team, ID: user, Subject: owner, At: p.now()}); err != nil {
		t.Fatal(err)
	}
	// Someone linked in another team, as a Slack Connect user would be.
	if _, err := p.Accounts.Link(tenant, accounts.Account{Surface: accounts.Slack, Team: "T0OTHER", ID: "U0EXT", Subject: owner, At: p.now()}); err != nil {
		t.Fatal(err)
	}

	// She connects one account and approves its tools, on a host the
	// workspace allows. No project lists the account yet.
	enrollReviewAccounts(t, p, tenant, owner, sign, "work")
	creds, err := p.ConnectionAuth.Credentials(ctx, tenant, owner)
	if err != nil || len(creds) != 1 {
		t.Fatalf("credentials = %v, %v", creds, err)
	}
	workspace := runsettings.Layer{Ceilings: runsettings.Ceilings{ToolServers: []string{"mcp.notion.com"}}}
	if err := p.SetRunSettings(tenant, workspace, nil); err != nil {
		t.Fatal(err)
	}
	who := person(tenant, owner)
	server := personctx.ToolServer{Name: "notes", OAuth: "notion", URL: namedMCP}
	if server.Tools, err = p.ReviewPersonTools(ctx, who, server, creds[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := p.SetPersonContext(ctx, who, personctx.Input{ToolServers: []personctx.ToolServer{server}}); err != nil {
		t.Fatal(err)
	}

	app := auth.Principal{Tenant: tenant, Subject: machine, Kind: auth.Machine}.WithPolicy(pol)
	ask := func(slackUser, channel, ts, public string, audience *SurfaceAudience) (SessionView, error) {
		view, _, err := p.StartSurfaceSession(ctx, app, SessionInput{
			Text:    "What is on my calendar today?",
			ActAs:   &ActAs{Client: c.ID, User: slackUser},
			Surface: &SurfaceRef{Client: c.ID, Channel: channel, TS: ts, AppUser: "UBOT", PublicContext: public, Audience: audience},
		})
		return view, err
	}
	toolsFor := func(view SessionView) (int, error) {
		t.Helper()
		if view.Posted == nil || len(view.Posted.Runs) != 1 {
			t.Fatalf("a direct message started no run: %+v", view.Posted)
		}
		run, err := p.Runs.Get(tenant, view.Posted.Runs[0].ID)
		if err != nil {
			t.Fatal(err)
		}
		req := runtime.Request{Tenant: tenant, RunID: run.ID, Origin: runs.OriginAPI, Meta: wire.Meta(run.Tag())}
		req.Definition.Spec.Tools = []string{personToolsGrant}
		if err := p.aloneWith(req, owner); err != nil {
			t.Fatalf("her direct message is not hers alone: %v", err)
		}
		group, err := p.personalToolGroup(ctx, req, PersonActor(owner), false)
		return len(group.Tools), err
	}

	// Her DM passes the audience check. Without a grant on her Personal
	// project the account is held back for that reason, not for the place.
	first, err := ask(user, "D0ANA", "1700000000.000100", "", &SurfaceAudience{Type: ChannelDM})
	if err != nil {
		t.Fatal(err)
	}
	n, err := toolsFor(first)
	var noted interface{ ModelNote() string }
	if n != 0 || errors.Is(err, errNotAlone) || !errors.Is(err, errNoPersonTools) || !errors.As(err, &noted) || !strings.Contains(noted.ModelNote(), "project credential grant") {
		t.Fatalf("without a project grant: %d tools, %v; want none, for the missing grant", n, err)
	}

	// The workspace opts into personal accounts: her next DM, filed in her
	// Personal project, has her tools though the project lists nothing.
	// Turned off again, the DM after it has none.
	p.SetPersonalAccounts(tenant, true)
	optedIn, err := ask(user, "D0ANA", "1700000000.000150", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := toolsFor(optedIn); err != nil || n != len(server.Tools) || n == 0 {
		t.Fatalf("with personal accounts: %d tools, %v; want her %d", n, err, len(server.Tools))
	}
	p.SetPersonalAccounts(tenant, false)
	optedOut, err := ask(user, "D0ANA", "1700000000.000160", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := toolsFor(optedOut); n != 0 || !errors.As(err, &noted) || !strings.Contains(noted.ModelNote(), "project credential grant") {
		t.Fatalf("with personal accounts off again: %d tools, %v; want none, for the missing grant", n, err)
	}

	// Her Personal project lists the account: her next DM has her tools.
	personal := first.Posted.Runs[0].Project
	if err := p.SetRunSettings(tenant, workspace, map[string]runsettings.Layer{personal: {Ceilings: runsettings.Ceilings{Credentials: []string{creds[0].ID}}}}); err != nil {
		t.Fatal(err)
	}
	second, err := ask(user, "D0ANA", "1700000000.000200", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := toolsFor(second); err != nil || n != len(server.Tools) || n == 0 {
		t.Fatalf("with a project grant: %d tools, %v; want her %d", n, err, len(server.Tools))
	}

	// Nowhere else on Slack does a run act for her. The server cannot tell
	// a Slack Connect channel from a private one by its id: what it can see
	// is a sender linked only in another team, who is refused below.
	for _, c := range []struct {
		name, channel, public string
	}{
		{name: "a group DM", channel: "G0GROUP"},
		{name: "a private channel", channel: "C0PRIVATE"},
		{name: "a public channel", channel: "C0PUBLIC", public: "Channel topic: Releases"},
	} {
		t.Run(c.name, func(t *testing.T) {
			view, err := ask(user, c.channel, "1700000000.000300", c.public, nil)
			if err != nil || view.Posted == nil || view.Posted.PublicReply == "" || len(view.Posted.Runs) != 0 || view.Thread.ID != "" {
				t.Fatalf("got %+v, %v; want the shared reply, with no run", view.Posted, err)
			}
		})
	}
	for _, c := range []struct {
		name, user, channel, ts string
		audience                *SurfaceAudience
	}{
		{name: "a Slack Connect member in a shared channel", user: "U0EXT", channel: "C0SHARED", ts: "1700000000.000400"},
		{name: "a DM from a Slack user nobody linked", user: "U0NOBODY", channel: "D0NOBODY", ts: "1700000000.000500"},
		{name: "a DM from a user linked in another team", user: "U0EXT", channel: "D0EXT", ts: "1700000000.000600"},
		{name: "a DM reported as a group DM", user: user, channel: "D0ANA", ts: "1700000000.000700", audience: &SurfaceAudience{Type: ChannelGroupDM}},
		{name: "a DM reported as a private channel", user: user, channel: "D0ANA", ts: "1700000000.000800", audience: &SurfaceAudience{Type: ChannelPrivate}},
	} {
		t.Run(c.name, func(t *testing.T) {
			view, err := ask(c.user, c.channel, c.ts, "", c.audience)
			if !errors.Is(err, ErrForbidden) {
				t.Fatalf("got %+v, %v; want refused", view.Posted, err)
			}
		})
	}
}
