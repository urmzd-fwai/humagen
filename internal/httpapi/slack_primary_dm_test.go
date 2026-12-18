package httpapi

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/urmzd/humagen/internal/platform"
	"github.com/urmzd/humagen/pkg/accounts"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/credref"
	"github.com/urmzd/humagen/pkg/people"
	"github.com/urmzd/humagen/pkg/spec"
	"github.com/urmzd/humagen/pkg/state"
)

func TestPrimarySlackDMRunCanBeDeliveredWithoutExposingTheSession(t *testing.T) {
	checkPrimarySlackDM(t, loadSpec(t), make(map[string]bool))
}

// Use the real linked DM fixture to exercise the bodyless approval response.
// The general contract fixture can only produce the visible session response.
func checkPrimarySlackDM(t *testing.T, specDoc *apiSpec, seen map[string]bool) {
	const tenant, team, user = "acme", "T0TEAM", "U0ANA"
	const channel, thread = "D0ANA", "1700000000.001100"
	ctx := t.Context()
	st := state.NewMemory()
	dir, err := people.Open(st)
	if err != nil {
		t.Fatal(err)
	}
	owner, err := dir.SignIn(ctx, tenant, "https://issuer.test", "employee")
	if err != nil {
		t.Fatal(err)
	}
	grant := fmt.Sprintf("grant operator to subject %q", owner)
	pol, err := auth.ParsePolicy("test", fixtureRoles+grant)
	if err != nil {
		t.Fatal(err)
	}
	chat := platform.NewProtectedChat(nil, nil, nil, nil)
	chat.Declare("openai", "slack-fixture", spec.ModelBlock{}, credref.Resolver{})
	p, err := platform.New(platform.Config{
		Workspace:            t.TempDir(),
		RequirePrimaryPerson: true, Backends: platform.Backends{Shared: st}, Policy: pol,
		TestBuiltinProvider: "slack-fixture", TestBuiltinModel: "gpt-4o-mini",
		ProtectedChat: chat,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	f := serveFixture(t, p, pol)
	t.Cleanup(f.srv.Close)
	if _, err := f.p.Accounts.Link(tenant, accounts.Account{Surface: accounts.Slack, Team: team, ID: user, Subject: owner, At: time.Now()}); err != nil {
		t.Fatal(err)
	}
	subject := platform.SlackAppMachine(team)
	client, err := f.p.ApplySlackApp(ctx, tenant, "file", platform.SlackApp{Team: team, Machine: subject})
	if err != nil {
		t.Fatal(err)
	}
	machine := f.machineAs(t, subject, tenant, everything...)
	view := want(t, f, machine, "POST", "/api/sessions", fmt.Sprintf(`{
		"text":"status",
		"surface":{"client":%q,"channel":%q,"ts":%q,"message":%q},
		"act_as":{"client":%q,"user":%q}
	}`, client.ID, channel, thread, thread, client.ID, user), http.StatusCreated)
	root := view["id"].(string)
	started := sliceOf(obj(view["posted"])["runs"])
	if len(started) != 1 {
		t.Fatalf("Slack DM did not start one run: %+v", view)
	}
	run := obj(started[0])["id"].(string)
	modePath := "/api/v1/sessions/" + root + "/approval"
	click := func(mode, id, user string) string {
		return fmt.Sprintf(`{"mode":%q,"run":%q,"act_as":{"client":%q,"user":%q}}`, mode, id, client.ID, user)
	}
	for _, body := range []string{click("ask", "", user), click("ask", run, "UOTHER"), click("ask", "unrelated", user)} {
		want(t, f, machine, "PUT", modePath, body, http.StatusNotFound)
	}
	dm := &contract{t: t, f: f, spec: specDoc, seen: seen}
	for _, mode := range []string{"ask", "auto"} {
		dm.call(machine, "PUT", "/api/v1/sessions/{id}/approval", modePath, click(mode, run, user), http.StatusNoContent)
		th, err := p.Threads.Get(tenant, root)
		if err != nil || th.Approval.ModeOf() != mode || (mode == "auto" && th.Approval.By != owner) {
			t.Fatalf("expected %s for owner, got %+v: %v", mode, th.Approval, err)
		}
	}
	delivery := func(channel, ts string) string {
		return fmt.Sprintf("/api/clients/%s/delivery?run=%s&channel=%s&ts=%s", client.ID, run, channel, ts)
	}
	if out := want(t, f, machine, "GET", delivery(channel, thread), "", http.StatusOK); out["allowed"] != true {
		t.Fatalf("delivery to the originating DM thread was denied: %v", out)
	}
	for _, at := range []string{delivery("D0OTHER", thread), delivery("C0PUBLIC", thread), delivery(channel, ""), delivery(channel, "1700000000.001200")} {
		want(t, f, machine, "GET", at, "", http.StatusNotFound)
	}
	want(t, f, f.machine(t, tenant, everything...), "GET", delivery(channel, thread), "", http.StatusNotFound)

	want(t, f, machine, "GET", "/api/runs/"+run, "", http.StatusOK)
	want(t, f, machine, "GET", "/api/runs/"+run+"/trace", "", http.StatusNotFound)
	want(t, f, machine, "GET", "/api/sessions/"+root, "", http.StatusNotFound)
	want(t, f, f.machine(t, tenant, everything...), "GET", "/api/runs/"+run, "", http.StatusNotFound)
	who := auth.Principal{Tenant: tenant, Subject: subject, Kind: auth.Machine}
	gate := newRunGate(ctx, f.p, who)
	if gate.seen(run) {
		t.Fatal("unfiltered stream can see the DM run")
	}
	gate.slackDM = run
	if !gate.seen(run) {
		t.Fatal("explicit filter cannot see the DM run")
	}
	if err := f.p.Accounts.Unlink(tenant, accounts.Slack, owner); err != nil {
		t.Fatal(err)
	}
	want(t, f, machine, "PUT", modePath, click("ask", run, user), http.StatusNotFound)
	if gate.seen(run) {
		t.Fatal("existing stream can still see the DM run after unlinking")
	}
	want(t, f, machine, "GET", "/api/runs/"+run, "", http.StatusNotFound)
	want(t, f, machine, "GET", delivery(channel, thread), "", http.StatusNotFound)
}
