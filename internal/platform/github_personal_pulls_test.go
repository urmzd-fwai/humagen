package platform

import (
	"context"
	"github.com/urmzd/humagen-sdk/orchestration/runtime"
	"github.com/urmzd/humagen-sdk/orchestration/turn/native"
	"github.com/urmzd/humagen/pkg/accounts"
	"github.com/urmzd/humagen/pkg/clients"
	"github.com/urmzd/humagen/pkg/integrations/github"
	"github.com/urmzd/humagen/pkg/threads"
	"strings"
	"testing"
	"time"
)

type personalPullFixture struct {
	*github.Fake
	calls     int
	filter    github.PullFilter
	includeCI bool
}

func (f *personalPullFixture) PersonalPulls(_ context.Context, r github.Ref, id int64, _ time.Time, ci bool, page int) (github.PersonalPulls, bool, error) {
	f.calls++
	if id != 42 || !ci || page != 1 {
		return github.PersonalPulls{}, false, nil
	}
	return github.PersonalPulls{Open: []github.PersonalPull{{Repository: r.Owner + "/" + r.Repo, Number: 7, Title: "linked reader only"}}}, true, nil
}
func (f *personalPullFixture) ListPullRequests(_ context.Context, r github.Ref, id int64, _ time.Time, ci bool, page int, filter github.PullFilter) (github.PersonalPulls, bool, error) {
	f.filter, f.includeCI = filter, ci
	if id != 42 || page != 1 {
		return github.PersonalPulls{}, false, nil
	}
	return github.PersonalPulls{Open: []github.PersonalPull{{Repository: r.Owner + "/" + r.Repo, Number: 7}}}, true, nil
}

func TestPersonalPullsFromLinkedSlackDM(t *testing.T) {
	const tenant = "acme"
	p := registryPlatform(t)
	t.Cleanup(func() { _ = p.Close() })
	fixture := &personalPullFixture{Fake: github.NewFake()}
	for _, c := range []clients.Client{
		{ID: "slack", Name: "Slack", Surface: clients.Slack, Enabled: true, Identity: clients.Identity{Team: "T01"}},
		{ID: "github", Name: "GitHub", Surface: clients.GitHub, Enabled: true, DefaultAgent: BuiltinEntry, Identity: clients.Identity{Owners: []string{"acme"}}, GitHub: &clients.GitHubOptions{ReadRepositories: []string{"acme/one", "acme/two"}}, Capabilities: &clients.Capabilities{Events: []string{}, Actions: []string{"github_read_context", "github_workflow_status"}}},
	} {
		current, err := p.Clients.Create(tenant, c, clients.DefaultCaps(), p.now())
		if err != nil {
			t.Fatal(err)
		}
		if c.Surface == clients.GitHub {
			p.surfaces[github.Name].seats = []*seat{{client: current, commenter: fixture}}
		}
	}
	if _, err := p.Accounts.Link(tenant, accounts.Account{Surface: accounts.GitHub, ID: "42", Login: "ana", Subject: "ana"}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, channel string
		args          map[string]any
	}{
		{ToolGitHubPersonalPulls, "D01", nil},
		{ToolGitHubPersonalPulls, "C01", nil},
		{ToolGitHubListPulls, "D02", nil},
		{ToolGitHubListPulls, "C02", nil},
		{ToolGitHubListPulls, "D03", map[string]any{"repository": "acme/two", "author": "ben", "include_ci": true}},
		{ToolGitHubListPulls, "D04", map[string]any{}},
	} {
		channel := tc.channel
		th := threads.Thread{Visibility: threads.Private, Participants: participantsNamed("ana"), Surface: &threads.Surface{Client: "slack", Channel: channel, TS: "1700000000.000100"}}
		req := runtime.Request{Tenant: tenant, RunID: recordRunIn(t, p, tenant, BuiltinEntry, "ana", th), Definition: native.Revision{Spec: native.Spec{Name: BuiltinEntry}}}
		decl, ok := p.runTool(tc.name)
		if !ok || !decl.ActsForPerson {
			t.Fatal("PR reads must retain the person-scoped gate")
		}
		tool := p.githubPersonalPullsTool(req)
		if tc.name == ToolGitHubListPulls {
			tool = p.githubListPullsTool(req)
			if tc.args == nil {
				tc.args = map[string]any{}
				for name, prop := range tool.Definition().Parameters.Properties {
					if !prop.Nullable {
						t.Fatalf("%s must accept null", name)
					}
					tc.args[name] = nil
				}
			}
		}
		got, err := p.operationTool(req, tool, decl).Execute(t.Context(), tc.args)
		if strings.HasPrefix(channel, "C") {
			if err == nil || got != "" {
				t.Fatal("shared PR search returned data")
			}
			continue
		}
		if err != nil || !strings.Contains(got, "acme/two") {
			t.Fatal(got, err)
		}
		if channel == "D03" {
			if strings.Contains(got, "acme/one") || fixture.filter.Author != "ben" || !fixture.includeCI {
				t.Fatal(got, fixture.filter)
			}
		} else if !strings.Contains(got, "acme/one") || (tc.name == ToolGitHubListPulls && (fixture.filter.Author != "@me" || fixture.filter.State != "open" || fixture.includeCI)) {
			t.Fatal(got, fixture.filter)
		}
		run, err := p.Runs.Get(tenant, req.RunID)
		if err != nil || !run.UsesPrivateContext() || !p.threadMarked(tenant, run.Thread) {
			t.Fatalf("returned personal GitHub content without durable private context: %v", err)
		}
	}
}
