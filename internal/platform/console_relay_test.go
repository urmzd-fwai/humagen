package platform

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/urmzd/humagen/pkg/accounts"
	"github.com/urmzd/humagen/pkg/connectionauth"
	"github.com/urmzd/humagen/pkg/state"

	"github.com/urmzd/humagen-sdk/orchestration/session"
	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/clients"
	"github.com/urmzd/humagen/pkg/projects"
	"github.com/urmzd/humagen/pkg/threads"
)

type relayRecorder struct {
	target, text string
	calls        int
	fail         bool
}

func (r *relayRecorder) RoundTrip(req *http.Request) (*http.Response, error) {
	status := 200
	var content string
	switch req.URL.Path {
	case "/api/auth.revoke":
		content = `{"ok":true,"revoked":true}`
	case "/applications/client/token":
		status = http.StatusNoContent
	case "/login/oauth/access_token":
		content = `{"access_token":"personal","token_type":"bearer"}`
	case "/user":
		content = `{"id":42,"type":"User","login":"ana"}`
	case "/api/oauth.v2.access":
		content = `{"ok":true,"access_token":"installation","team":{"id":"T0TEAM"},"authed_user":{"id":"U123","scope":"chat:write","access_token":"personal","token_type":"user"}}`
	default:
		r.calls++
		if r.fail || req.Header.Get("Authorization") != "Bearer personal" {
			return nil, io.ErrUnexpectedEOF
		}
		var b struct {
			Channel, Text, Body string
			TS                  string `json:"thread_ts"`
			Metadata            struct {
				Type    string `json:"event_type"`
				Payload struct {
					Origin string `json:"origin"`
				} `json:"event_payload"`
			}
		}
		if err := json.NewDecoder(req.Body).Decode(&b); err != nil {
			return nil, err
		}
		if req.URL.Path == "/api/chat.postMessage" && b.Metadata.Type == "humagen_console_reply" && b.Metadata.Payload.Origin == "console" {
			r.target = "T0TEAM/" + b.Channel + "/" + b.TS
			r.text = b.Text
			content = `{"ok":true,"channel":"C0123","ts":"1700000001.000100"}`
		} else if req.URL.Path == "/repos/acme/widgets/issues/42/comments" {
			status = 201
			r.target = "acme/widgets/42"
			r.text = b.Body
			content = `{"id":123}`
		} else {
			return nil, io.ErrUnexpectedEOF
		}
	}
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(content))}, nil
}

func TestConsoleRelay(t *testing.T) {
	for _, dest := range []string{"pull/42", "issues/42", rootTS} {
		t.Run(dest, func(t *testing.T) {
			recorder := &relayRecorder{}
			client := &http.Client{Transport: recorder}
			p, err := New(Config{Workspace: t.TempDir(), ClientHTTP: client})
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
			provider := GitHubAccount
			a := accounts.Account{Surface: accounts.GitHub, Subject: who.Subject, Login: "ana", ID: "42", At: at}
			if dest == rootTS {
				provider = SlackAccount
				a.Surface = accounts.Slack
				a.ID = "U123"
				a.Team = c.Identity.Team
			}
			cfg := accountProvider(provider)
			cfg.ClientID = "client"
			cfg.ClientSecret = "fixture"
			p.ConnectionAuth, err = connectionauth.New(state.NewMemory(), connectionauth.Config{HTTP: client, Key: []byte(strings.Repeat("k", 32)), RedirectURL: "https://humagen.test/connections/callback", Providers: []connectionauth.Provider{cfg}})
			if err != nil {
				t.Fatal(err)
			}
			if _, err = p.Accounts.Link(who.Tenant, a); err != nil {
				t.Fatal(err)
			}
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
			var mid string
			send := func(r *ConsoleRelay) string {
				t.Helper()
				v, err := p.PostSession(t.Context(), who, th.ID, in, SessionMessageOptions{Relay: r})
				if err != nil {
					t.Fatal(err)
				}
				p.relayWork.Wait()
				if r != nil && r.Retry != "" {
					return p.RelayStatus(who, th.ID, r.Retry)
				}
				if v.Posted == nil {
					t.Fatal("no receipt")
				}
				if r == nil {
					return v.Posted.OriginDelivery
				}
				if v.Posted.Repeated {
					return "duplicate"
				}
				mid = v.Posted.Message.ID
				if v.Posted.OriginDelivery != "pending" {
					t.Fatalf("expected background delivery, got %s", v.Posted.OriginDelivery)
				}
				return p.RelayStatus(who, th.ID, mid)
			}
			if send(nil) != "" || recorder.calls != 0 {
				t.Fatal("ordinary API client published")
			}
			if got := send(&relay); got != "connect" || recorder.calls != 0 {
				t.Fatalf("missing consent: %s", got)
			}
			auth, err := p.AuthorizeAccount(t.Context(), who, provider, ConnectionAuthorizationInput{Posting: true}, "binding")
			if err != nil {
				t.Fatal(err)
			}
			u, err := url.Parse(auth.URL)
			if err != nil {
				t.Fatal(err)
			}
			if dest == rootTS && (u.Query().Get("user_scope") != "chat:write" || u.Query().Get("scope") != "") {
				t.Fatal("wrong Slack scope")
			}
			complete := func() error {
				return p.CompleteAccount(context.Background(), who, provider, u.Query().Get("state"), "code", "binding")
			}
			if err = complete(); err != nil {
				t.Fatal(err)
			}
			if complete() == nil {
				t.Fatal("reused consent")
			}
			if _, err = p.ConnectionAuth.Token(t.Context(), who.Tenant, who.Subject, provider); err == nil {
				t.Fatal("generic token access")
			}
			if connections, err := p.ConnectionAuth.Connections(who.Tenant, who.Subject); err != nil || len(connections) != 0 {
				t.Fatal("posting grant changed tool connections", err)
			}
			relay.Retry = mid
			if got := send(&relay); got != "sent" || recorder.calls != 1 || recorder.target != want || recorder.text != relay.Text {
				t.Fatalf("got %s, %#v", got, recorder)
			}
			relay.Retry = ""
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
			relay.Retry = mid
			if send(&relay) != "unconfirmed" || recorder.calls != 2 {
				t.Fatal("uncertain delivery retried or reported success")
			}
			relay.Retry = ""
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
			if err := p.ConnectionAuth.Disconnect(who.Tenant, who.Subject, provider); err != nil || p.ConnectionAuth.PostingEnabled(who.Tenant, who.Subject, provider, postingID(a)) {
				t.Fatal("disconnected grant survived", err)
			}
			for _, bad := range []MessageInput{{Command: true, Text: relay.Text}, {Text: "different"}, {ActAs: &ActAs{}, Text: relay.Text}, {Surface: &SurfaceRef{}, Text: relay.Text}, {Text: strings.Repeat("x", 8), Spoken: true}} {
				if relay.prepare(who, &bad) == nil {
					t.Fatal("accepted non-console input")
				}
			}
		})
	}
}

func TestConsoleRelayRejectsWrongIdentity(t *testing.T) {
	for _, name := range []string{SlackAccount, GitHubAccount} {
		t.Run(name, func(t *testing.T) {
			cfg := accountProvider(name)
			cfg.ClientID = "client"
			cfg.ClientSecret = "fixture"
			m, err := connectionauth.New(state.NewMemory(), connectionauth.Config{HTTP: &http.Client{Transport: &relayRecorder{}}, Key: []byte(strings.Repeat("k", 32)), RedirectURL: "https://humagen.test/connections/callback", Providers: []connectionauth.Provider{cfg}})
			if err != nil {
				t.Fatal(err)
			}
			id := connectionauth.PostingIdentity{User: "77", Linked: "first"}
			if name == SlackAccount {
				id.User = "U999"
				id.Team = "T0TEAM"
			}
			start, err := m.BeginPosting(t.Context(), "acme", "ana", name, "browser", id)
			if err != nil {
				t.Fatal(err)
			}
			u, err := url.Parse(start.URL)
			if err != nil {
				t.Fatal(err)
			}
			handled, err := m.CompletePosting(t.Context(), "acme", "ana", name, u.Query().Get("state"), "code", "browser", func(current connectionauth.PostingIdentity) bool { return current == id })
			if !handled || err == nil || m.PostingEnabled("acme", "ana", name, id) {
				t.Fatal("wrong identity could post")
			}
		})
	}
}
