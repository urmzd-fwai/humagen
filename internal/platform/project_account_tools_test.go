package platform

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	sdktypes "github.com/urmzd/humagen-sdk/agent/types"
	"github.com/urmzd/humagen/internal/mcptools"
	"github.com/urmzd/humagen/pkg/audit"
	"github.com/urmzd/humagen/pkg/auth/authtest"
	"github.com/urmzd/humagen/pkg/catalog"
	"github.com/urmzd/humagen/pkg/catalog/snowflake"
	"github.com/urmzd/humagen/pkg/connectionauth"
	"github.com/urmzd/humagen/pkg/credentials"
	"github.com/urmzd/humagen/pkg/people"
	"github.com/urmzd/humagen/pkg/personctx"
	"github.com/urmzd/humagen/pkg/projects"
	runsettings "github.com/urmzd/humagen/pkg/settings"
	"github.com/urmzd/humagen/pkg/state"
	"github.com/urmzd/humagen/pkg/threads"
	"github.com/urmzd/humagen/pkg/toolprovider"
)

const namedMCP = "https://mcp.notion.com/mcp"

func projectTestConsent(t *testing.T) (*connectionauth.Config, func(label, nonce string)) {
	t.Helper()
	const issuer = "https://identity.example"
	signer := authtest.New(t)
	var body []byte
	client := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		switch r.URL.String() {
		case issuer + "/keys":
			req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, signer.URL+"/keys", nil)
			if err != nil {
				return nil, err
			}
			return http.DefaultClient.Do(req)
		case issuer + "/token":
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(bytes.NewReader(body))}, nil
		default:
			return nil, errors.New("unexpected identity URL")
		}
	})}
	cfg := &connectionauth.Config{Key: bytes.Repeat([]byte{7}, 32), RedirectURL: "https://console.example/callback", HTTP: client, Providers: []connectionauth.Provider{{Name: "notion", Resource: namedMCP, Issuer: issuer, ClientID: "test-client", AuthorizationURL: issuer + "/authorize", AccountKeysURL: issuer + "/keys", TokenURL: issuer + "/token"}}}
	return cfg, func(label, nonce string) {
		id := signer.Sign(t, "provider-sub-"+label, "test-client", map[string]any{"iss": issuer, "nonce": nonce})
		var err error
		body, err = json.Marshal(map[string]any{"token_type": "Bearer", "access_token": "test-bearer-" + label, "expires_in": 3600, "id_token": id})
		if err != nil {
			t.Fatal(err)
		}
	}
}

type selectedCall struct {
	bearer string
	args   map[string]any
}

func projectTestMCP(t *testing.T) (*http.Client, <-chan selectedCall, *atomic.Int64, *mcp.Server) {
	t.Helper()
	calls := make(chan selectedCall, 8)
	var requests atomic.Int64
	server := mcp.NewServer(&mcp.Implementation{Name: "notes", Version: "test"}, nil)
	exec := func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "done"}}}, nil
	}
	server.AddTool(&mcp.Tool{Name: "read", InputSchema: map[string]any{"type": "object"}, Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}}, exec)
	server.AddTool(&mcp.Tool{Name: "update", InputSchema: map[string]any{"type": "object", "properties": map[string]any{"account": map[string]any{"type": "string"}}}}, exec)
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil)
	endpoint := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Body != nil {
			raw, err := io.ReadAll(r.Body)
			if err != nil {
				t.Error(err)
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(raw))
			var req struct {
				Method string
				Params struct{ Arguments map[string]any }
			}
			if json.Unmarshal(raw, &req) == nil && req.Method == "tools/call" {
				calls <- selectedCall{r.Header.Get("Authorization"), req.Params.Arguments}
			}
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(endpoint.Close)
	u, err := url.Parse(endpoint.URL)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != namedMCP {
			return nil, errors.New("unexpected MCP URL")
		}
		req := r.Clone(r.Context())
		req.URL.Scheme, req.URL.Host, req.Host, req.URL.Path = u.Scheme, u.Host, u.Host, "/"
		return endpoint.Client().Transport.RoundTrip(req)
	})}, calls, &requests, server
}

func enrollReviewAccounts(t *testing.T, p *Platform, tenant, owner string, sign func(string, string), labels ...string) {
	t.Helper()
	ctx := t.Context()
	for _, label := range labels {
		a, err := p.ConnectionAuth.BeginCredential(ctx, tenant, owner, "notion", namedMCP, label, nil)
		if err != nil {
			t.Fatal(err)
		}
		u, err := url.Parse(a.URL)
		if err != nil {
			t.Fatal(err)
		}
		sign(label, u.Query().Get("nonce"))
		if err := p.ConnectionAuth.Complete(ctx, tenant, owner, "notion", u.Query().Get("state"), "code"); err != nil {
			t.Fatal(err)
		}
	}
}

func TestReviewStopsUsingRevokedCredential(t *testing.T) {
	for _, action := range []string{"disable", "disconnect"} {
		t.Run(action, func(t *testing.T) {
			ctx := t.Context()
			cfg, sign := projectTestConsent(t)
			client, _, requests, _ := projectTestMCP(t)
			shared := state.NewMemory()
			p, err := New(Config{Workspace: t.TempDir(), RequirePrimaryPerson: true, Backends: Backends{Shared: shared}, ConnectionAuth: cfg, PersonalHTTP: client})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = p.Close() })
			const tenant = "acme"
			owner, err := p.People.SignIn(ctx, tenant, "https://primary.example", "alice")
			if err != nil {
				t.Fatal(err)
			}
			enrollReviewAccounts(t, p, tenant, owner, sign, "work")
			creds, err := p.ConnectionAuth.Credentials(ctx, tenant, owner)
			if err != nil || len(creds) != 1 {
				t.Fatal("expected one enrolled credential", err)
			}
			workspace := runsettings.Layer{Ceilings: runsettings.Ceilings{ToolServers: []string{"mcp.notion.com"}}}
			if err := p.SetRunSettings(tenant, workspace, nil); err != nil {
				t.Fatal(err)
			}
			base := client.Transport
			var once sync.Once
			client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
				resp, err := base.RoundTrip(r)
				if err == nil {
					once.Do(func() {
						var err error
						if action == "disable" {
							err = people.DisableSignIn(ctx, shared, tenant, owner)
						} else {
							err = p.ConnectionAuth.DisconnectCredential(ctx, tenant, owner, "notion", creds[0].ID)
						}
						if err != nil {
							t.Error(err)
						}
					})
				}
				return resp, err
			})
			host := personctx.ToolServer{Name: "notes", URL: namedMCP, OAuth: "notion"}
			tools, err := p.ReviewPersonTools(ctx, person(tenant, owner), host, creds[0].ID)
			if err == nil || len(tools) != 0 || requests.Load() != 1 {
				t.Fatalf("review returned %d tools after %d requests, err=%v", len(tools), requests.Load(), err)
			}
		})
	}
}

func TestRunCallsOnlyItsProjectCredentials(t *testing.T) {
	cfg, sign := projectTestConsent(t)
	client, calls, requests, mcpServer := projectTestMCP(t)
	st := state.NewMemory()
	p, err := New(Config{Workspace: t.TempDir(), RequirePrimaryPerson: true, Backends: Backends{Shared: st}, ConnectionAuth: cfg, PersonalHTTP: client})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	ctx := t.Context()
	const tenant = "acme"
	owner, err := p.People.SignIn(ctx, tenant, "https://primary.example", "alice")
	if err != nil {
		t.Fatal(err)
	}
	who := person(tenant, owner)
	enrollReviewAccounts(t, p, tenant, owner, sign, "work", "home", "excluded")
	// Older saved contexts can still name a manual reference or the original provider-wide grant.
	// Neither may be resolved while enumerating or invoking tools on a primary deployment.
	for _, legacy := range []personctx.ToolServer{
		{Name: "manual", URL: namedMCP, Credential: "env:LEGACY_FIXTURE"},
		{Name: "legacy", URL: namedMCP, OAuth: "notion"},
	} {
		if _, err := p.discoverPersonToolsFor(ctx, tenant, owner, legacy); !errors.Is(err, errCredentialConsent) {
			t.Fatalf("preexisting credential reached discovery: %v", err)
		}
	}
	if requests.Load() != 0 {
		t.Fatal("legacy discovery contacted the MCP server")
	}
	credentials, err := p.ConnectionAuth.Credentials(ctx, tenant, owner)
	if err != nil || len(credentials) != 3 {
		t.Fatal("enrollment", err)
	}
	id := map[string]string{}
	for _, cred := range credentials {
		id[cred.Label] = cred.ID
	}
	const project = "Launch"
	if _, err := p.CreateProject(ctx, tenant, projects.Writer{By: owner}, ProjectInput{Name: project}); err != nil {
		t.Fatal(err)
	}
	workspace := runsettings.Layer{Ceilings: runsettings.Ceilings{ToolServers: []string{"mcp.notion.com"}}}
	grant := func(ids ...string) {
		t.Helper()
		if err := p.SetRunSettings(tenant, workspace, map[string]runsettings.Layer{project: {Ceilings: runsettings.Ceilings{Credentials: ids}}}); err != nil {
			t.Fatal(err)
		}
	}
	grant(id["work"], id["home"])
	host := personctx.ToolServer{Name: "notes", OAuth: "notion", URL: namedMCP}
	host.Tools, err = p.ReviewPersonTools(ctx, who, host, id["work"])
	if err != nil {
		t.Fatal(err)
	}
	if _, err = p.SetPersonContext(ctx, who, personctx.Input{ToolServers: []personctx.ToolServer{host}}); err != nil {
		t.Fatal(err)
	}
	policy, err := p.newRunContext(ctx, tenant, project, nil, owner)
	if err != nil {
		t.Fatal(err)
	}
	req := requestWith(t, policy)
	req.Definition.Spec.Tools = []string{personToolsGrant}
	req.Tenant = tenant
	req.RunID = recordRunWith(t, p, tenant, "lead", owner, threads.Thread{Project: project, Visibility: threads.Private, Participants: participantsNamed(owner)}, &policy)
	before := requests.Load()
	group, err := p.personalToolGroup(ctx, req, PersonActor(owner), false)
	if err != nil || len(group.Tools) != 2 {
		t.Fatalf("group=%v err=%v", group, err)
	}
	if requests.Load() != before {
		t.Fatal("presenting schemas contacted an account")
	}
	work, home := "work/"+id["work"], "home/"+id["home"]
	var update, read *personServerTool
	for _, tool := range group.Tools {
		d := tool.Definition()
		if !slices.Equal(d.Parameters.Properties["account"].Enum, []string{home, work}) || !slices.Contains(d.Parameters.Required, "account") {
			t.Fatal("incorrect account schema", d.Parameters)
		}
		if strings.HasSuffix(d.Name, "update") {
			update = tool.(*personServerTool)
		} else {
			read = tool.(*personServerTool)
		}
	}
	ctx = sdktypes.WithToolCallInfo(ctx, sdktypes.ToolCallInfo{ID: "call-one"})
	args := map[string]any{"account": work, "arguments": map[string]any{"account": "upstream-value"}}
	q, needed := declaredApproval(req, update.declaration(), sdktypes.ToolCallPart{Arguments: args})
	if !needed || !strings.Contains(q.Prompt, id["work"]) || !slices.Equal(q.Approvers, []string{owner}) {
		t.Fatal("approval lacks selected credential", q.Prompt)
	}
	if _, err := update.Execute(ctx, args); err != nil {
		t.Fatal(err)
	}
	got := <-calls
	if got.bearer != "Bearer test-bearer-work" || len(got.args) != 1 || got.args["account"] != "upstream-value" {
		t.Fatal("wrong account or upstream arguments")
	}
	if _, err := read.Execute(ctx, map[string]any{"account": home}); err != nil {
		t.Fatal(err)
	}
	got = <-calls
	if got.bearer != "Bearer test-bearer-home" || len(got.args) != 0 {
		t.Fatal("selector forwarded to the MCP server")
	}
	records, err := p.Audit.List(tenant, audit.Query{From: time.Now().Add(-time.Hour), To: time.Now().Add(time.Hour), Resource: "credential"}, func(audit.Record) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	used := map[string]bool{}
	for _, r := range records {
		if r.Action == "credential.use" && r.Subject == owner && r.After["run"] == req.RunID && r.After["call"] == "call-one" && r.Outcome == audit.Succeeded {
			used[r.Change.ID] = true
		}
	}
	if !used[id["home"]] || !used[id["work"]] {
		t.Fatal("missing credential audit")
	}
	before = requests.Load()
	for _, args := range []map[string]any{nil, {"account": "excluded/" + id["excluded"]}, {"account": "work"}} {
		if _, err := read.Execute(ctx, args); !errors.Is(err, ErrForbidden) {
			t.Fatal("accepted missing or unauthorized account", err)
		}
	}
	grant(id["work"], id["excluded"])
	if _, err := read.Execute(ctx, map[string]any{"account": home}); !errors.Is(err, ErrForbidden) {
		t.Fatal("retired grant accepted", err)
	}
	if requests.Load() != before {
		t.Fatal("denied call reached the MCP server")
	}
	group, err = p.personalToolGroup(ctx, req, PersonActor(owner), false)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(group.Tools[0].Definition().Parameters.Properties["account"].Enum, []string{work}) {
		t.Fatal("resumed run widened project grant")
	}
	grant()
	group, err = p.personalToolGroup(ctx, req, PersonActor(owner), false)
	var note interface{ ModelNote() string }
	if len(group.Tools) != 0 || !errors.As(err, &note) || !strings.Contains(note.ModelNote(), "project credential grant") {
		t.Fatalf("missing grant: tools=%d, err=%v", len(group.Tools), err)
	}
	grant(id["work"], id["excluded"])
	mcpServer.RemoveTools("read")
	if _, err := read.Execute(ctx, map[string]any{"account": work}); !errors.Is(err, mcptools.ErrHeldBack) {
		t.Fatal("accepted changed MCP catalog", err)
	}
	if err := p.ConnectionAuth.DisconnectCredential(ctx, tenant, owner, "notion", id["work"]); err != nil {
		t.Fatal(err)
	}
	before = requests.Load()
	if _, err := read.Execute(ctx, map[string]any{"account": work}); err == nil || before != requests.Load() {
		t.Fatal("disconnected account made an outgoing request", err)
	}

	for _, which := range []string{"home", "excluded"} {
		if err := p.ConnectionAuth.DisconnectCredential(ctx, tenant, owner, "notion", id[which]); err != nil {
			t.Fatal(err)
		}
	}
	group, err = p.personalToolGroup(ctx, req, PersonActor(owner), false)
	if len(group.Tools) != 0 || !errors.As(err, &note) || !strings.Contains(note.ModelNote(), "Reconnect in Settings > Plugins") {
		t.Fatalf("disconnected: %v", err)
	}

}

func TestProjectMustExplicitlyAllowCredentials(t *testing.T) {
	p, err := New(Config{Workspace: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	a, b := strings.Repeat("A", 26), strings.Repeat("B", 26)
	layer := func(ids ...string) runsettings.Layer {
		return runsettings.Layer{Ceilings: runsettings.Ceilings{Credentials: ids}}
	}
	if err = p.SetRunSettings("t", layer(a, b), map[string]runsettings.Layer{"parent": layer(a), "child": layer(a, b)}); err != nil {
		t.Fatal(err)
	}
	if _, err = p.PersonContexts.Set("t", "person", personctx.Input{Run: layer(a, b)}, time.Now()); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		project  string
		expected []string
	}{{"child", []string{a}}, {"unlisted", nil}, {"", nil}} {
		resolved, err := p.resolveSettings("t", tc.project, []string{"parent"}, "person")
		if err != nil || !slices.Equal(resolved.Ceilings.Credentials, tc.expected) {
			t.Fatalf("project=%q credentials=%v err=%v", tc.project, resolved.Ceilings.Credentials, err)
		}
	}
	if err = p.SetRunSettings("t", runsettings.Layer{}, map[string]runsettings.Layer{"child": layer("*")}); err == nil {
		t.Fatal("accepted wildcard in project grant")
	}
}

func TestPrimaryDeploymentRejectsPreviouslyStoredManualCredentials(t *testing.T) {
	const tenant = "acme"
	p, err := New(Config{Workspace: t.TempDir(), RequirePrimaryPerson: true, CredentialValues: map[string]bool{tenant: true}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	owner, err := p.People.SignIn(t.Context(), tenant, "https://primary.example", "synthetic")
	if err != nil {
		t.Fatal(err)
	}
	for _, input := range []credentials.Input{{Value: "synthetic-value"}, {Ref: "env:HUMAGEN_FIXTURE_REF"}} {
		if _, err := p.Credentials.Put(tenant, owner, "tool", input, time.Now()); err != nil {
			t.Fatal(err)
		}
		if _, err := p.personCredential(t.Context(), tenant, toolprovider.Provider{Name: "tool"}, PersonActor(owner)); !errors.Is(err, mcptools.ErrNoPersonCredential) {
			t.Fatalf("stored credential resolution = %v", err)
		}
		record, ok, err := p.Credentials.Get(tenant, owner, "tool")
		if err != nil || !ok || !record.LastUsedAt.IsZero() {
			t.Fatal("saved credential was used or lost")
		}
		warehouse := catalog.Connector{Name: "warehouse", System: snowflake.System}
		if _, err := p.Credentials.Put(tenant, owner, catalogLoginID(warehouse), input, time.Now()); err != nil {
			t.Fatal(err)
		}
		if token, err := p.loginToken(tenant, owner, warehouse)(t.Context()); token != "" || !errors.Is(err, errNoLogin) {
			t.Fatal("legacy warehouse credential was released")
		}

	}
}
