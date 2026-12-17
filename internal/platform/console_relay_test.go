package platform

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	gh "github.com/urmzd/humagen-sdk/orchestration/connectors/github"
	chat "github.com/urmzd/humagen-sdk/orchestration/connectors/slack"
	"github.com/urmzd/humagen-sdk/orchestration/session"
	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/clients"
	"github.com/urmzd/humagen/pkg/projects"
	"github.com/urmzd/humagen/pkg/threads"
)

type relayRecorder struct {
	chat.API
	target, text string
	calls        int
	fail         bool
}

func (r *relayRecorder) PostMessage(_ context.Context, m chat.Message) (string, error) {
	r.calls++
	if r.fail {
		return "", io.ErrUnexpectedEOF
	}
	r.text = m.Text
	r.target = m.Workspace + "/" + m.Channel + "/" + m.ThreadTS
	return "1700000001.000100", nil
}
func (r *relayRecorder) CreateComment(_ context.Context, ref gh.Ref, body string) (int64, error) {
	r.calls++
	if r.fail {
		return 0, io.ErrUnexpectedEOF
	}
	r.text = body
	if ref.Number == 42 {
		r.target = ref.Owner + "/" + ref.Repo + "/42"
	}
	return 123, nil
}

func TestConsoleRelay(t *testing.T) {
	for _, dest := range []string{"pull/42", "issues/42", rootTS} {
		t.Run(dest, func(t *testing.T) {
			p, err := New(Config{Workspace: t.TempDir()})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = p.Close() })
			who := person("acme", "ana")
			if _, err := p.Agents.Create(t.Context(), who.Tenant, wire.AgentSpec{Name: "lead", Provider: "offline", Model: "offline", SystemPrompt: "Check the shift"}, "test"); err != nil {
				t.Fatal(err)
			}
			c := clients.Client{ID: "app", Name: "App", Surface: clients.GitHub, Identity: clients.Identity{Owners: []string{"acme"}, Installation: "101"}, Enabled: true, Agents: []string{"lead"}, GitHub: &clients.GitHubOptions{ActionRepositories: []string{"acme/widgets"}}}
			sf := threads.Surface{Client: c.ID, Channel: "acme/widgets", TS: dest}
			parent := "github://acme/widgets/" + dest
			want := "acme/widgets/42"
			if dest == rootTS {
				c.Surface = clients.Slack
				c.Identity = clients.Identity{AppID: "A01", Team: "T0TEAM"}
				c.GitHub = nil
				c.Slack = &clients.SlackOptions{ActionChannels: []string{"C0123"}}
				sf.Channel = "C0123"
				parent = surfacePlace(c.Identity.Team, sf.Channel, dest)
				want = "T0TEAM/C0123/" + rootTS
			}
			at := time.Now()
			c, err = p.Clients.Create(who.Tenant, c, clients.DefaultCaps(), at)
			if err != nil {
				t.Fatal(err)
			}
			recorder := &relayRecorder{}
			p.surfaces[string(c.Surface)].put(&seat{client: c, peer: &githubActionPeer{}, commenter: recorder, slackPoster: recorder})
			rec, err := p.Sessions.Open(t.Context(), who.Tenant, session.Open{Parent: parent, Agent: "lead", Channel: wire.Channel(who.Tenant)})
			if err != nil {
				t.Fatal(err)
			}
			th := threads.Thread{ID: rec.ID, Project: projects.Root, Channel: projects.General, Default: "lead", Agents: []string{"lead"}, Visibility: threads.Private, Participants: []threads.Participant{{Kind: threads.Person, Name: "ana", Owner: true, At: at}}, CreatedBy: "ana", Surface: &sf, Session: &threads.SessionIdentity{Agent: "lead", Parent: parent}}
			if _, err := p.Threads.Create(who.Tenant, th, at); err != nil {
				t.Fatal(err)
			}
			relay := ConsoleRelay{Destination: sf, Text: "I can cover the morning shift.", Key: "q1"}
			in := MessageInput{Text: relay.Text + "\n\n[Done by hand since my last message: 1]\nprivate terminal activity", PostOnly: true}
			send := func(r *ConsoleRelay) string {
				t.Helper()
				v, err := p.PostSession(t.Context(), who, th.ID, in, SessionMessageOptions{Relay: r})
				if err != nil {
					t.Fatal(err)
				}
				if v.Posted == nil {
					t.Fatal("no receipt")
				}
				return v.Posted.OriginDelivery
			}
			if send(nil) != "" || recorder.calls != 0 {
				t.Fatal("ordinary API client published")
			}
			if got := send(&relay); got != "sent" || recorder.calls != 1 || recorder.target != want || recorder.text != "Humagen on behalf of ana\n\n"+relay.Text {
				t.Fatalf("got %s, %#v", got, recorder)
			}
			if send(&relay) == "sent" || recorder.calls != 1 {
				t.Fatal("retry posted twice")
			}
			relay.Key = "q2"
			relay.Destination.Channel = "other"
			if send(&relay) != "blocked" || recorder.calls != 1 {
				t.Fatal("changed destination")
			}
			relay.Destination = sf
			relay.Key = "failure"
			recorder.fail = true
			if send(&relay) != "unconfirmed" || recorder.calls != 2 {
				t.Fatal("unexpected first failure")
			}
			if send(&relay) != "unconfirmed" || recorder.calls != 2 {
				t.Fatal("uncertain delivery retried or reported success")
			}
			granted := c
			if c.Slack != nil {
				c.Slack = &clients.SlackOptions{}
			} else {
				c.GitHub = &clients.GitHubOptions{}
			}
			if _, err = p.Clients.Update(who.Tenant, c, time.Now()); err != nil {
				t.Fatal(err)
			}
			relay.Key = "no-grant"
			if send(&relay) != "blocked" || recorder.calls != 2 {
				t.Fatal("missing grant")
			}
			c = granted
			relay.Key = "q3"
			c.Enabled = false
			if _, err = p.Clients.Update(who.Tenant, c, time.Now()); err != nil {
				t.Fatal(err)
			}
			if send(&relay) != "blocked" || recorder.calls != 2 {
				t.Fatal("disabled client")
			}
			for _, bad := range []MessageInput{{Command: true, Text: relay.Text}, {Text: "different"}, {ActAs: &ActAs{}, Text: relay.Text}, {Surface: &SurfaceRef{}, Text: relay.Text}, {Text: strings.Repeat("x", 8), Spoken: true}} {
				if relay.prepare(who, &bad) == nil {
					t.Fatal("accepted non-console input")
				}
			}
		})
	}
}

func TestConsoleRelayManagedSlack(t *testing.T) {
	calls := 0
	transport := publicIssueTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if r.URL.Path != "/api/chat.postMessage" || body["channel"] != "C0123" || body["thread_ts"] != rootTS || body["text"] != "Hi &lt;!here&gt;" {
			t.Fatalf("wrong outbound request: %s %#v", r.URL.Path, body)
		}
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"ok":true,"ts":"1700000001.000100"}`))}, nil
	})
	p, err := New(Config{Workspace: t.TempDir(), ClientHTTP: &http.Client{Transport: transport}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	c := clients.Client{Tenant: "acme", ID: SlackAppClient("T0TEAM"), Surface: clients.Slack, Managed: clients.ManagedApp, Identity: clients.Identity{Team: "T0TEAM"}, Slack: &clients.SlackOptions{Machine: "bot"}}
	sf := threads.Surface{Client: c.ID, Channel: "C0123", TS: rootTS}
	resolver := func(context.Context) (string, error) { return "fixture", nil }
	p.BindSlackRelay("other", c.Identity.Team, c.ID, resolver)
	if p.relaySlack(t.Context(), c, sf, "Hi <!here>") == nil || calls != 0 {
		t.Fatal("used another tenant's app")
	}
	p.BindSlackRelay(c.Tenant, c.Identity.Team, c.ID, resolver)
	if err := p.relaySlack(t.Context(), c, sf, "Hi <!here>"); err != nil || calls != 1 {
		t.Fatalf("managed Slack delivery: %v, %d calls", err, calls)
	}
}
