package platform

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"strings"
	"testing"

	"github.com/urmzd/humagen-sdk/orchestration/runtime"
	"github.com/urmzd/humagen/internal/egressscope"
	"github.com/urmzd/humagen/internal/guardtest"
	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/accounts"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/people"
	"github.com/urmzd/humagen/pkg/runs"
	"github.com/urmzd/humagen/pkg/state"
	"github.com/urmzd/humagen/pkg/threads"
)

func TestPrimarySlackDMUsesOnlyTheLinkedPersonalProject(t *testing.T) {
	ctx := t.Context()
	st := state.NewMemory()
	dir, err := people.Open(st)
	if err != nil {
		t.Fatal(err)
	}
	const tenant = "t"
	owner, err := dir.SignIn(ctx, tenant, "https://issuer.test", "employee")
	if err != nil {
		t.Fatal(err)
	}
	pol, err := auth.ParsePolicy("test", "role viewer { allow read on * }\nrole operator extends viewer { allow write on runs }\ngrant operator to subject \""+owner+"\"\n")
	if err != nil {
		t.Fatal(err)
	}
	// Primary sign-in routes only to configured providers. This test queues
	// a run without starting a worker, so no model request is needed.
	models := guardtest.Start(t)
	var host *Platform
	registry := NewProtectedChat(models.Guard, models.Scope(func(ctx context.Context) egressscope.Scope { return host.ModelEgressScope(ctx) }), slog.New(slog.DiscardHandler), nil)
	block, keys := models.Anthropic()
	registry.Declare(KindAnthropic, KindAnthropic, block, keys)
	p, _ := linkFixture(t, func(c *Config) {
		c.RequirePrimaryPerson, c.Backends.Shared, c.Policy = true, st, pol
		c.ProtectedChat = registry
		c.TestBuiltinProvider, c.TestBuiltinModel = KindAnthropic, "claude-sonnet-5-5"
	})
	host = p
	const user, team = "U0ANA", "T0TEAM"
	machine := SlackAppMachine(team)
	c, err := p.ApplySlackApp(ctx, tenant, "file", SlackApp{Team: team, Machine: machine, People: map[string]string{user: owner}})
	if err != nil {
		t.Fatal(err)
	}
	who := auth.Principal{Tenant: tenant, Subject: machine, Kind: auth.Machine}.WithPolicy(pol)
	as := &ActAs{Client: c.ID, User: user}
	send := func(channel, ts, thread, kind string) (MessageView, error) {
		return p.SendMessages(ctx, who, MessagesInput{
			ActAs:    as,
			Ref:      &ExternalRef{Type: RefSlack, Team: team, Client: c.ID, Channel: channel, TS: ts, ThreadTS: thread, Audience: &SurfaceAudience{Type: kind}},
			Messages: []Message{{Role: "user", Content: Content{{Type: "text", Text: "Return the status."}}}},
		})
	}
	const channel, first = "D0ANA", "1700000000.000100"
	if _, err := send(channel, first, "", ChannelDM); !errors.Is(err, ErrForbidden) {
		t.Fatalf("a configured map conferred authority: %v", err)
	}
	primary := p.byPolicy(tenant, owner)
	if err := p.CompleteAccount(ctx, primary, SlackAccount, beginLink(t, p, primary, SlackAccount), "code", browser(primary)); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Acting(who, *as); !errors.Is(err, ErrForbidden) {
		t.Fatalf("the linked account enabled a general act_as: %v", err)
	}
	if _, err := send("C0TEAM", first, "", ChannelPublic); !errors.Is(err, ErrForbidden) {
		t.Fatalf("a shared channel conferred authority: %v", err)
	}
	public := SessionInput{Text: "What is this channel about?", ActAs: as, Surface: &SurfaceRef{Channel: "C0TEAM", TS: first, AppUser: "UBOT", Client: c.ID, PublicContext: "Channel topic: Releases"}}
	for _, ch := range []string{"D0ANA", "G0PRIVATE"} {
		bad := *public.Surface
		bad.Channel = ch
		test := public
		test.Surface = &bad
		if _, _, err := p.StartSurfaceSession(ctx, who, test); !errors.Is(err, ErrForbidden) {
			t.Fatalf("accepted %s: %v", ch, err)
		}
	}
	reply, created, err := p.StartSurfaceSession(ctx, who, public)
	if err != nil || created || reply.Posted == nil || reply.Posted.PublicReply != "Done" || reply.Posted.Runs == nil || len(reply.Posted.Runs) != 0 || reply.Thread.ID != "" {
		t.Fatalf("public reply: %+v, %v", reply.Posted, err)
	}
	scopes, checks, sent := models.Snapshot()
	if len(sent) != 1 || len(checks) == 0 || len(scopes) == 0 || scopes[0].Tenant != tenant || scopes[0].Project != c.ID {
		t.Fatalf("guard scope: %+v checks %d sent %v", scopes, len(checks), sent)
	}
	if !strings.Contains(checks[0].Document, "Channel topic: Releases") || strings.Contains(checks[0].Document, `"tools":[{`) || strings.Contains(checks[0].Document, owner) {
		t.Fatal("unexpected context on the public request")
	}
	for _, ch := range []string{"G0GROUP", "C0PRIVATE"} {
		shared := *public.Surface
		shared.Channel, shared.PublicContext = ch, ""
		question := public
		question.Surface = &shared
		unknown := question
		unknown.ActAs = &ActAs{Client: c.ID, User: "U0UNKNOWN"}
		_, _, before := models.Snapshot()
		if _, _, err := p.StartSurfaceSession(ctx, who, unknown); !errors.Is(err, ErrForbidden) {
			t.Fatalf("unlinked sender in %s: %v", ch, err)
		}
		result, created, err := p.StartSurfaceSession(ctx, who, question)
		if err != nil || created || result.Posted == nil || result.Posted.PublicReply != "Done" || len(result.Posted.Runs) != 0 {
			t.Fatalf("shared %s: %+v %v", ch, result.Posted, err)
		}
		_, decisions, after := models.Snapshot()
		if len(after) != len(before)+1 || decisions[len(decisions)-1].Scope.Project != c.ID {
			t.Fatal("unexpected shared model access")
		}
	}
	view, err := send(channel, first, "", ChannelDM)
	if err != nil || !view.Created || len(view.Posted.Runs) != 1 {
		t.Fatalf("DM response = %+v, %v", view, err)
	}
	run := view.Posted.Runs[0]
	if run.Actor.User != owner || run.Client != c.ID || run.Project == "" {
		t.Fatalf("unexpected run authority: %+v", run)
	}
	th, err := p.Threads.Get(tenant, view.Root)
	if err != nil || th.Visibility != threads.Private || th.Project != run.Project || th.CreatedBy != owner {
		t.Fatalf("DM thread = %+v, %v", th, err)
	}
	if !th.Approval.Auto() || th.Approval.By != owner {
		t.Fatalf("new personal DM did not start in Auto for its owner: %+v", th.Approval)
	}
	operator := who
	operator.Scopes = []auth.Permission{auth.RunsWrite}
	scoped, err := p.SlackDMAction(operator, run.ID, th.ID, as)
	if err != nil {
		t.Fatal(err)
	}
	actor, err := p.Acting(operator, *scoped)
	if err != nil || actor.Subject != owner {
		t.Fatalf("DM click: %+v %v", actor, err)
	}
	if _, err = p.SetApprovalMode(actor, th.ID, threads.ApprovalAsk); err != nil {
		t.Fatal(err)
	}
	if _, err := p.SlackDMAction(operator, run.ID, "another", as); !errors.Is(err, ErrForbidden) {
		t.Fatal("click accepted on another thread")
	}
	if _, err := p.SlackDMAction(operator, run.ID, th.ID, &ActAs{Client: c.ID, User: "UOTHER"}); !errors.Is(err, ErrForbidden) {
		t.Fatal("click accepted for another user")
	}
	if again, err := send(channel, first, "", ChannelDM); err != nil || again.Root != view.Root || !again.Posted.Repeated {
		t.Fatalf("repeated DM = %+v, %v", again, err)
	}
	if follow, err := send(channel, "1700000000.000200", first, ChannelDM); err != nil || follow.Root != view.Root || follow.ID == view.ID || follow.Posted.Repeated {
		t.Fatalf("DM follow-up = %+v, %v", follow, err)
	}
	if current, err := p.Threads.Get(tenant, th.ID); err != nil || current.Approval.Auto() {
		t.Fatal("follow-up reset Manual")
	}
	pref, err := p.Prefs.Get(tenant, owner)
	if err != nil {
		t.Fatal(err)
	}
	pref.Personal.ManualApprovals = true
	if _, err = p.Prefs.SetPersonal(tenant, owner, pref.Personal); err != nil {
		t.Fatal(err)
	}
	next, err := send(channel, "1700000000.000400", "", ChannelDM)
	if err != nil {
		t.Fatal(err)
	}
	if current, err := p.Threads.Get(tenant, next.Root); err != nil || current.Approval.Auto() {
		t.Fatal("ignored Manual preference")
	}
	req := runtime.Request{Tenant: tenant, RunID: run.ID, Origin: runs.OriginAPI, Meta: wire.Meta(run.Tag())}
	if err := p.checkTurnPerson(ctx, req, run.Tag()); err != nil {
		t.Fatalf("durable worker refused active link: %v", err)
	}
	if p.Seer(who).Run(run) || !p.MayDeliverSlackDM(who, run) {
		t.Fatal("the Slack app must use the delivery-only check for its own DM run")
	}
	if p.MayDeliverSlackDM(auth.Principal{Tenant: tenant, Subject: "another-app", Kind: auth.Machine}, run) {
		t.Fatal("another app can read the DM run")
	}
	testSlackDraftReceipt(t, p, run, owner)
	wrong := req
	wrong.Meta = maps.Clone(req.Meta)
	wrong.Meta[runs.MetaProject] = ""
	if err := p.checkTurnPerson(ctx, wrong, run.Tag()); !errors.Is(err, ErrForbidden) {
		t.Fatalf("the DM link authorized an unfiled run: %v", err)
	}
	if err := p.Accounts.Unlink(tenant, accounts.Slack, owner); err != nil {
		t.Fatal(err)
	}
	if _, _, err := p.StartSurfaceSession(ctx, who, public); !errors.Is(err, ErrForbidden) {
		t.Fatal("unlinked user could ask in a channel")
	}
	if _, err := p.SlackDMAction(operator, run.ID, th.ID, as); !errors.Is(err, ErrForbidden) {
		t.Fatal("unlinked user could act")
	}
	if p.MayDeliverSlackDM(who, run) {
		t.Fatal("the Slack app can still stream a run after unlinking")
	}
	if err := p.checkTurnPerson(ctx, req, run.Tag()); !errors.Is(err, ErrForbidden) {
		t.Fatalf("durable worker accepted a revoked link: %v", err)
	}
	if _, err := send(channel, "1700000000.000300", first, ChannelDM); !errors.Is(err, ErrForbidden) {
		t.Fatalf("another DM accepted the revoked link: %v", err)
	}
}
