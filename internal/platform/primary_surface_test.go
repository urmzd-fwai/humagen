package platform

import (
	"errors"
	"testing"
	"time"

	"github.com/urmzd/humagen-sdk/orchestration/event"
	"github.com/urmzd/humagen-sdk/orchestration/runtime"
	"github.com/urmzd/humagen-sdk/orchestration/turn"
	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/accounts"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/clients"
	"github.com/urmzd/humagen/pkg/people"
	"github.com/urmzd/humagen/pkg/runctx"
	"github.com/urmzd/humagen/pkg/runs"
	"github.com/urmzd/humagen/pkg/state"
)

func TestPrimaryPersonCannotBeSelectedByAConnector(t *testing.T) {
	st := state.NewMemory()
	directory, err := people.Open(st)
	if err != nil {
		t.Fatal(err)
	}
	id, err := directory.SignIn(t.Context(), "t", "https://issuer.test", "employee")
	if err != nil {
		t.Fatal(err)
	}
	pol, err := auth.ParsePolicy("test", "role operator { allow write on runs }\ngrant operator to subject \""+id+"\"\n")
	if err != nil {
		t.Fatal(err)
	}
	p, _ := linkFixture(t, func(c *Config) { c.RequirePrimaryPerson = true; c.Backends.Shared = st; c.Policy = pol })
	if !p.byPolicy("t", id).Can(auth.RunsWrite) {
		t.Fatal("active primary person lacks the positive-control grant")
	}
	sl, err := p.Clients.Create("t", clients.Client{ID: "slack", Name: "Slack", Surface: clients.Slack, Enabled: true, Identity: clients.Identity{Team: "T0TEAM"}, Slack: &clients.SlackOptions{Machine: "m", People: map[string]string{"U0MAPPED": id}}}, clients.DefaultCaps(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	gh := clients.Client{ID: "github", Tenant: "t", Surface: clients.GitHub, Enabled: true, GitHub: &clients.GitHubOptions{People: map[string]string{"mapped": id}}}
	owner := person("t", id)
	for _, name := range []string{GitHubAccount, SlackAccount} {
		if err := p.CompleteAccount(t.Context(), owner, name, beginLink(t, p, owner, name), "code", browser(owner)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := p.Accounts.Of("t", accounts.GitHub, id); err != nil {
		t.Fatal("provider-attested account missing", err)
	}
	for _, user := range []string{"U0ANA", "U0MAPPED"} {
		if got := p.slackPerson(sl, user); got != "" {
			t.Fatalf("Slack selected %s", got)
		}
		if _, ok := p.actsFor(sl, "m", user); ok {
			t.Fatal("machine selected a person")
		}
	}
	for _, tc := range []struct {
		login string
		id    int64
	}{{"octocat", 42}, {"mapped", 43}, {"mapped", 0}} {
		if got := p.surfacePerson(gh, githubTag(tc.login, tc.id)); got != "" {
			t.Fatalf("GitHub selected %s", got)
		}
		if p.mappedAsker(gh, tc.login, tc.id) {
			t.Fatal("account or map conferred review authority")
		}
	}
	body := []byte(`{"action":"created","comment":{"user":{"login":"mapped","id":43},"author_association":"NONE"}}`)
	if _, ok, _ := p.githubAsker(gh, "issue_comment", body); ok {
		t.Fatal("mapping admitted an external webhook")
	}
	member := []byte(`{"action":"created","comment":{"user":{"login":"member","id":99},"author_association":"MEMBER"}}`)
	if _, ok, _ := p.githubAsker(gh, "issue_comment", member); ok {
		t.Fatal("repository membership bypassed Humagen access")
	}
	linked := []byte(`{"action":"created","comment":{"user":{"login":"octocat","id":42},"author_association":"MEMBER"}}`)
	if _, ok, _ := p.githubAsker(gh, "issue_comment", linked); !ok {
		t.Fatal("linked member denied")
	}
	if err := people.DisableSignIn(t.Context(), st, "t", id); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := p.githubAsker(gh, "issue_comment", linked); ok {
		t.Fatal("disabled member admitted")
	}
	if reply, ok := p.slackNotLinked(sl, "T0TEAM", "U0NEW", "C0", "thread"); ok || reply != "" {
		t.Fatal("connector solicited links for authority")
	}

}

func TestPrimaryWorkerChecksRunAuthority(t *testing.T) {
	st := state.NewMemory()
	dir, err := people.Open(st)
	if err != nil {
		t.Fatal(err)
	}
	id, err := dir.SignIn(t.Context(), "t", "https://issuer.test", "employee")
	if err != nil {
		t.Fatal(err)
	}
	p := &Platform{cfg: Config{RequirePrimaryPerson: true}, People: dir, Runs: runs.NewIndex()}
	meta := map[string]string{}
	if err := runctx.Pin(meta, runctx.Context{Person: id}); err != nil {
		t.Fatal(err)
	}
	req := runtime.Request{Tenant: "t", Origin: runs.OriginAPI, Meta: meta}
	if err := p.checkTurnPerson(t.Context(), req, event.Envelope{}); err != nil {
		t.Fatalf("primary turn: %v", err)
	}
	for _, origin := range []string{runs.OriginGitHub, runs.OriginSlack, runs.OriginAPI} {
		req.Origin = origin
		if origin == runs.OriginAPI {
			req.Meta[runs.MetaClient] = "slack"
		}
		if err := p.checkTurnPerson(t.Context(), req, event.Envelope{}); !errors.Is(err, ErrForbidden) {
			t.Fatalf("persisted %s personal turn: %v", origin, err)
		}
	}
	req.Meta = nil
	tag := wire.NewEvent(wire.Raise{Origin: runs.OriginGitHub, Actor: event.Actor{User: id}})
	req.Origin = runs.OriginGitHub
	if err := p.checkTurnPerson(t.Context(), req, tag); !errors.Is(err, ErrForbidden) {
		t.Fatal("legacy trigger without pinned context", err)
	}
	if err := p.checkTurnPerson(t.Context(), req, event.Envelope{}); err != nil {
		t.Fatal("machine-only turn refused", err)
	}
	// A child created before cutover can lack its own actor and context.
	root := wire.NewEvent(wire.Raise{ID: "old", Tenant: "t", Agent: "helper", Origin: runs.OriginAPI, Context: map[string]string{runs.MetaClient: "slack"}, Actor: event.Actor{ID: id, User: id}})
	rootID := runtime.RunID("t", "old")
	if err := p.Runs.Record(rootID, root, 1); err != nil {
		t.Fatal(err)
	}
	req.Origin = "agent"
	req.Lineage = runtime.Lineage{Root: rootID, ParentRun: rootID}
	if err := p.checkTurnPerson(t.Context(), req, event.Envelope{}); !errors.Is(err, ErrForbidden) {
		t.Fatal("child inherited the previous connector authority", err)
	}

	executor := callExecutor{checkPerson: p.checkTurnPerson, resolve: func(req runtime.Request) (runtime.Request, error) {
		t.Fatal("unauthorized request reached model resolution")
		return req, nil
	}}
	if _, err := executor.Turn(runtime.WithRequest(t.Context(), req), turn.Pinned{}, turn.Input{}, nil); !errors.Is(err, ErrForbidden) {
		t.Fatal("worker accepted a legacy delegated child", err)
	}
	verified := wire.NewEvent(wire.Raise{ID: "verified", Tenant: "t", Agent: "helper", Origin: runs.OriginAPI, Actor: event.Actor{ID: id, User: id}})
	trustedID := runtime.RunID("t", "verified")
	if err := p.Runs.Record(trustedID, verified, 1); err != nil {
		t.Fatal(err)
	}
	req.Lineage = runtime.Lineage{Root: trustedID, ParentRun: trustedID}
	if err := p.checkTurnPerson(t.Context(), req, event.Envelope{}); err != nil {
		t.Fatal("verified child", err)
	}
	if err := people.DisableSignIn(t.Context(), st, "t", id); err != nil {
		t.Fatal(err)
	}
	if _, err := executor.Turn(runtime.WithRequest(t.Context(), req), turn.Pinned{}, turn.Input{}, nil); !errors.Is(err, people.ErrDisabled) {
		t.Fatal("offboarded person's queued child", err)
	}

}
