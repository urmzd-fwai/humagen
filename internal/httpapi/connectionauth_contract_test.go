package httpapi

import (
	"encoding/json"
	"errors"
	"github.com/urmzd/humagen/internal/platform"
	"github.com/urmzd/humagen/pkg/auth/authtest"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/urmzd/humagen/pkg/connectionauth"
	"github.com/urmzd/humagen/pkg/settings"
	"github.com/urmzd/humagen/pkg/state"
)

type connectionContractTransport func(*http.Request) (*http.Response, error)

func (f connectionContractTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// All provider calls terminate at this offline boundary. This checks the public
// HTTP contract, not a live provider installation or consent grant.
func exerciseConnectionContract(t *testing.T, c *contract) {
	t.Helper()
	failToken := false
	client := &http.Client{Transport: connectionContractTransport(func(r *http.Request) (*http.Response, error) {
		var body string
		switch r.URL.Path {
		case "/.well-known/oauth-protected-resource/mcp":
			body = `{"resource":"https://mcp.notion.com/mcp","authorization_servers":["https://oauth.example.com"]}`
		case "/.well-known/oauth-authorization-server":
			body = `{"issuer":"https://oauth.example.com","authorization_endpoint":"https://oauth.example.com/authorize","token_endpoint":"https://oauth.example.com/token","registration_endpoint":"https://oauth.example.com/register","code_challenge_methods_supported":["S256"]}`
		case "/register":
			body = `{"client_id":"contract-client","token_endpoint_auth_method":"none"}`
		case "/token":
			if failToken {
				return &http.Response{StatusCode: 400, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"error":"invalid_grant"}`))}, nil
			}
			if err := r.ParseForm(); err != nil {
				t.Fatal(err)
			}
			if r.Form.Get("code_verifier") == "" || r.Form.Get("resource") != "https://mcp.notion.com/mcp" {
				t.Fatal("token exchange omitted PKCE or audience")
			}
			body = `{"access_token":"contract-access","refresh_token":"contract-refresh","token_type":"Bearer","expires_in":3600}`
		default:
			t.Fatalf("unexpected provider request %s", r.URL)
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	manager, err := connectionauth.New(state.NewMemory(), connectionauth.Config{Key: []byte(strings.Repeat("c", 32)), RedirectURL: "https://humagen.example.com/connections/callback", Providers: []connectionauth.Provider{{Name: "notion", Resource: "https://mcp.notion.com/mcp"}}, HTTP: client})
	if err != nil {
		t.Fatal(err)
	}
	previous := c.f.p.ConnectionAuth
	c.f.p.ConnectionAuth = manager
	defer func() { c.f.p.ConnectionAuth = previous }()
	tenant := "connection-contract"
	if err = c.f.p.SetRunSettings(tenant, settings.Layer{Ceilings: settings.Ceilings{ToolServers: []string{"mcp.notion.com"}}}, nil); err != nil {
		t.Fatal(err)
	}
	token := c.f.person(t, tenant, "alice", "Alice", "humagen-admins")
	c.call(token, "GET", "/api/v1/connections/presets", "/api/v1/connections/presets", "", 200)
	auth := c.call(token, "POST", "/api/v1/connections/{provider}/authorize", "/api/v1/connections/notion/authorize", "", 200)
	target, err := url.Parse(auth.str("url"))
	if err != nil {
		t.Fatal(err)
	}
	if target.Query().Get("code_challenge_method") != "S256" {
		t.Fatal("authorization omitted PKCE")
	}
	callback := func(nonce string) string {
		b, _ := json.Marshal(ConnectionCallback{State: nonce, Code: "contract-code"})
		return string(b)
	}
	c.call(token, "POST", "/api/connections/{provider}/callback", "/api/connections/notion/callback", callback("wrong-state"), 400)
	c.call(token, "POST", "/api/connections/{provider}/callback", "/api/connections/notion/callback", callback(target.Query().Get("state")), 204)
	c.call(token, "GET", "/api/v1/connections/{provider}", "/api/v1/connections/notion", "", 200)
	c.call(token, "POST", "/api/connections/{provider}/callback", "/api/connections/notion/callback", callback(target.Query().Get("state")), 400)
	c.call(token, "DELETE", "/api/v1/connections/{provider}", "/api/v1/connections/notion", "", 204)
	c.call(token, "GET", "/api/v1/connections/{provider}", "/api/v1/connections/notion", "", 200)
	c.call(token, "GET", "/api/v1/connections/{provider}", "/api/v1/connections/unknown", "", 404)
	c.call(token, "POST", "/api/v1/connections/{provider}/authorize", "/api/v1/connections/unknown/authorize", "", 404)
	c.call(token, "DELETE", "/api/v1/connections/{provider}", "/api/v1/connections/unknown", "", 404)

	c.call(token, "POST", "/api/v1/connections/{provider}/authorize", "/api/v1/connections/other-unknown/authorize", "", 409)
	refused := c.call(token, "POST", "/api/v1/connections/{provider}/authorize", "/api/v1/connections/notion/authorize", "", 200)
	refusedURL, _ := url.Parse(refused.str("url"))
	failToken = true
	c.call(token, "POST", "/api/connections/{provider}/callback", "/api/connections/notion/callback", callback(refusedURL.Query().Get("state")), 409)
	failToken = false
	c.f.p.ConnectionAuth = nil
	c.call(token, "POST", "/api/v1/connections/{provider}/authorize", "/api/v1/connections/notion/authorize", "", 503)
	c.call(token, "POST", "/api/connections/{provider}/callback", "/api/connections/notion/callback", callback("unavailable"), 503)
	c.call(token, "DELETE", "/api/v1/connections/{provider}", "/api/v1/connections/notion", "", 503)
	c.call("", "GET", "/api/v1/connections/presets", "/api/v1/connections/presets", "", 401)
}

func TestConnectionHTTPContract(t *testing.T) {
	f := newFixture(t)
	c := &contract{t: t, f: f, spec: loadSpec(t), seen: map[string]bool{}}
	exerciseConnectionContract(t, c)
}

// The MCP server checks the actual Authorization header. The account identity
// comes from a signed consent response generated by a separate test issuer.
func exerciseNamedCredentialContract(t *testing.T, parent *contract, notes *httptest.Server) {
	t.Helper()
	const tenant = "named-contract"
	const resource = "https://mcp.notion.com/mcp"
	cfg, enroll := namedCredentialFixture(t)
	local, err := url.Parse(notes.URL)
	if err != nil {
		t.Fatal(err)
	}
	mcpClient := &http.Client{Transport: connectionContractTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != resource || r.Header.Get("Authorization") != "Bearer only-this-account" {
			return nil, errors.New("incorrect account or endpoint")
		}
		req := r.Clone(r.Context())
		req.URL.Scheme, req.URL.Host, req.URL.Path = local.Scheme, local.Host, "/"
		req.Host = local.Host
		return notes.Client().Transport.RoundTrip(req)
	})}
	fixture := newFixtureWith(t, platform.Config{PersonalHTTP: mcpClient, ConnectionAuth: cfg})
	c := &contract{t: t, f: fixture, spec: parent.spec, seen: parent.seen}
	if err = fixture.p.SetRunSettings(tenant, settings.Layer{Ceilings: settings.Ceilings{ToolServers: []string{"mcp.notion.com"}}}, nil); err != nil {
		t.Fatal(err)
	}
	id := enroll(fixture.p.ConnectionAuth, tenant, "alice")
	signed := fixture.person(t, tenant, "alice", "Alice", "humagen-admins")
	const review = "/api/v1/me/tool-servers/review/{credential_id}"
	const remove = "/api/v1/connections/{provider}/credentials/{credential_id}"
	const body = `{"name":"notion","url":"https://mcp.notion.com/mcp","oauth":"notion"}`
	for _, other := range []string{fixture.person(t, tenant, "bob", "Bob", "humagen-admins"), fixture.person(t, "another-tenant", "alice", "Alice", "humagen-admins")} {
		for _, probe := range []struct{ method, prefix, input string }{{"POST", "/api/v1/me/tool-servers/review/", body}, {"DELETE", "/api/v1/connections/notion/credentials/", ""}} {
			code, out := send(t, fixture, other, probe.method, probe.prefix+id, probe.input)
			missing, absent := send(t, fixture, other, probe.method, probe.prefix+ghost(id), probe.input)
			if code < 400 || code != missing || out != absent {
				t.Fatalf("another person could distinguish a credential using %s: %d vs %d", probe.method, code, missing)
			}
		}
	}
	path := "/api/v1/me/tool-servers/review/" + id
	if got := c.call(signed, "POST", review, path, body, 200); !strings.Contains(string(got.raw), `"lookup"`) {
		t.Fatal("missing MCP schema")
	}
	c.call(signed, "DELETE", remove, "/api/v1/connections/notion/credentials/"+id, "", 204)
	c.call(signed, "POST", review, path, body, 409)
}

func namedCredentialFixture(t *testing.T) (*connectionauth.Config, func(*connectionauth.Manager, string, string) string) {
	t.Helper()
	const issuer = "https://identity.example.test"
	const resource = "https://mcp.notion.com/mcp"
	signer := authtest.New(t)
	var nonce string
	authClient := &http.Client{Transport: connectionContractTransport(func(r *http.Request) (*http.Response, error) {
		switch r.URL.String() {
		case issuer + "/keys":
			req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, signer.URL+"/keys", nil)
			if err != nil {
				return nil, err
			}
			return http.DefaultClient.Do(req)
		case issuer + "/token":
			body, err := json.Marshal(map[string]any{"token_type": "Bearer", "access_token": "only-this-account", "expires_in": 3600, "id_token": signer.Sign(t, "provider-sub", "client", map[string]any{"nonce": nonce, "iss": issuer})})
			if err != nil {
				return nil, err
			}
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(string(body)))}, nil
		default:
			return nil, errors.New("unexpected identity endpoint")
		}
	})}
	cfg := &connectionauth.Config{HTTP: authClient, Key: []byte(strings.Repeat("k", 32)), RedirectURL: "https://humagen.example.test/callback", Providers: []connectionauth.Provider{{Name: "notion", Resource: resource, Issuer: issuer, ClientID: "client", AuthorizationURL: issuer + "/authorize", TokenURL: issuer + "/token", AccountKeysURL: issuer + "/keys"}}}
	return cfg, func(manager *connectionauth.Manager, tenant, owner string) string {
		t.Helper()
		start, err := manager.BeginCredential(t.Context(), tenant, owner, "notion", resource, "work", nil)
		if err != nil {
			t.Fatal(err)
		}
		u, err := url.Parse(start.URL)
		if err != nil {
			t.Fatal(err)
		}
		nonce = u.Query().Get("nonce")
		if err = manager.Complete(t.Context(), tenant, owner, "notion", u.Query().Get("state"), "code"); err != nil {
			t.Fatal(err)
		}
		creds, err := manager.Credentials(t.Context(), tenant, owner)
		if err != nil || len(creds) != 1 {
			t.Fatalf("saved accounts=%d error=%v", len(creds), err)
		}
		return creds[0].ID
	}
}
