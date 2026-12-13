package httpapi

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/urmzd/humagen-sdk/orchestration/event"
	"github.com/urmzd/humagen/internal/branding"
	"github.com/urmzd/humagen/internal/platform"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/auth/authtest"
	"github.com/urmzd/humagen/pkg/call"
	"github.com/urmzd/humagen/pkg/join"
	"github.com/urmzd/humagen/pkg/spec"
)

const (
	clientID = "web-client"
	audience = "api://humagen"
)

type fixture struct {
	srv *httptest.Server
	iss *authtest.Issuer
	p   *platform.Platform
	// authn is the sign-in the server was built with, for a test that
	// builds a second server on the same platform.
	authn *Authn
}

// newFixture runs a platform behind real OIDC verification against an
// in-process issuer. Two tenants exist, selected by the "org" claim.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	return newFixtureWith(t, platform.Config{})
}

// newFixtureWith is newFixture over a platform a test has configured further.
func newFixtureWith(t *testing.T, cfg platform.Config) *fixture {
	t.Helper()
	return newFixtureGranting(t, cfg, "")
}

// newFixtureGranting is newFixtureWith whose policy also holds grants, such
// as `grant operator to subject "ana"`: what a person a surface acts for
// holds, since a surface's request carries none of their groups.
func newFixtureGranting(t *testing.T, cfg platform.Config, grants string) *fixture {
	t.Helper()
	var pol *auth.Policy
	if grants != "" {
		var err error
		if pol, err = auth.ParsePolicy("test", fixtureRoles+grants); err != nil {
			t.Fatal(err)
		}
	}
	cfg.Workspace, cfg.Limits = t.TempDir(), call.Limits{MaxDepth: 2, MaxFanOut: 4}
	if cfg.Router == nil && !cfg.RequirePrimaryPerson && cfg.ProtectedChat == nil {
		cfg.Router = func(string) join.Asker { return join.Words }
	}
	p, err := platform.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- p.Run(ctx) }()
	f := serveFixture(t, p, pol)
	t.Cleanup(func() {
		f.srv.Close()
		cancel()
		if err := <-done; err != nil {
			t.Errorf("platform shutdown: %v", err)
		}
	})
	return f
}

// serveFixture serves a platform behind real OIDC verification against an
// in-process issuer. Running the platform, and closing the server, are the
// caller's.
func serveFixture(t *testing.T, p *platform.Platform, pol *auth.Policy) *fixture {
	t.Helper()
	iss := authtest.New(t)
	v, err := auth.NewVerifier(context.Background(), auth.OIDCConfig{
		Issuer: iss.URL, ClientID: clientID, Audience: audience, TenantClaim: "org", Policy: pol,
		GroupRoles: map[string]auth.Role{"humagen-admins": auth.Admin, "humagen-operators": auth.Operator, "humagen-viewers": auth.Viewer},
	})
	if err != nil {
		t.Fatal(err)
	}

	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	authn, err := NewAuthn(v, clientID, "secret", srv.URL, []string{"openid", "groups"})
	if err != nil {
		t.Fatal(err)
	}
	mux.Handle("/", (&Server{P: p, Authn: authn, Log: slog.New(slog.DiscardHandler), Branding: fixtureBranding(t)}).Handler())
	return &fixture{srv: srv, iss: iss, p: p, authn: authn}
}

// fixtureRoles are the built-in policy's roles, which newFixtureGranting's
// grants name.
const fixtureRoles = `
role viewer { allow read on * }
role operator extends viewer { allow write on runs, schedules, alerts, evals, artifacts, projects, speech }
role manager extends operator {
  allow write on agents, knowledge
  allow import on knowledge
}
role admin { allow * on * }
`

func (f *fixture) machine(t *testing.T, org string, scopes ...string) string {
	t.Helper()
	return f.iss.Sign(t, "svc-"+org, audience, map[string]any{"org": org, "scp": scopes})
}

// machineAs is a machine of its own subject, for a test that tells callers
// in one workspace apart by who they are.
func (f *fixture) machineAs(t *testing.T, subject, org string, scopes ...string) string {
	t.Helper()
	return f.iss.Sign(t, subject, audience, map[string]any{"org": org, "scp": scopes})
}

func (f *fixture) do(t *testing.T, c *http.Client, method, path, bearer, body string, hdr ...string) (*http.Response, map[string]any) {
	t.Helper()
	req, err := http.NewRequest(method, f.srv.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	if c == nil {
		c = http.DefaultClient
	}
	res, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	var out map[string]any
	_ = json.NewDecoder(res.Body).Decode(&out)
	return res, out
}

const helperSpec = `{"name":"helper","model":"offline","provider":"offline","system_prompt":"Help."}`

func TestUnauthenticatedIsRefused(t *testing.T) {
	f := newFixture(t)
	for _, path := range []string{"/api/me", "/api/agents", "/api/runs", "/api/schedules", "/api/events"} {
		if res, _ := f.do(t, nil, "GET", path, "", ""); res.StatusCode != http.StatusUnauthorized {
			t.Errorf("GET %s = %d, want 401", path, res.StatusCode)
		}
	}
	if res, _ := f.do(t, nil, "GET", "/api/me", "not-a-token", ""); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("garbage bearer = %d, want 401", res.StatusCode)
	}
}

func TestMachineIsHeldToItsScopes(t *testing.T) {
	f := newFixture(t)
	reader := f.machine(t, "acme", "humagen:agents:read", "humagen:runs:read")

	if res, _ := f.do(t, nil, "GET", "/api/agents", reader, ""); res.StatusCode != http.StatusOK {
		t.Fatalf("read = %d", res.StatusCode)
	}
	if res, _ := f.do(t, nil, "POST", "/api/agents", reader, helperSpec); res.StatusCode != http.StatusForbidden {
		t.Fatalf("write with a read scope = %d, want 403", res.StatusCode)
	}
	if res, _ := f.do(t, nil, "POST", "/api/runs", reader, `{"agent":"helper","text":"hi"}`); res.StatusCode != http.StatusForbidden {
		t.Fatalf("run with a read scope = %d, want 403", res.StatusCode)
	}
}

func TestTenantsAreIsolated(t *testing.T) {
	f := newFixture(t)
	all := []string{"humagen:agents:read", "humagen:agents:write", "humagen:runs:read", "humagen:runs:write", "humagen:schedules:read", "humagen:schedules:write"}
	acme, globex := f.machine(t, "acme", all...), f.machine(t, "globex", all...)

	if res, _ := f.do(t, nil, "POST", "/api/agents", acme, helperSpec); res.StatusCode != http.StatusCreated {
		t.Fatalf("create agent = %d", res.StatusCode)
	}
	res, run := f.do(t, nil, "POST", "/api/runs", acme, `{"agent":"helper","text":"hi"}`)
	if res.StatusCode != http.StatusAccepted {
		t.Fatalf("create run = %d %v", res.StatusCode, run)
	}
	if run["tenant"] != "acme" {
		t.Fatalf("run tenant = %v", run["tenant"])
	}
	id := run["id"].(string)
	if res, _ := f.do(t, nil, "POST", "/api/schedules", acme, `{"name":"nightly","expression":"0 2 * * *","agent":"helper","text":"report"}`); res.StatusCode != http.StatusCreated {
		t.Fatalf("create schedule = %d", res.StatusCode)
	}

	// The other tenant sees none of it, and cannot name its way in.
	if _, out := f.do(t, nil, "GET", "/api/agents", globex, ""); len(out["agents"].([]any)) != 0 {
		t.Errorf("other tenant listed agents: %v", out)
	}
	if _, out := f.do(t, nil, "GET", "/api/runs", globex, ""); len(out["runs"].([]any)) != 0 {
		t.Errorf("other tenant listed runs: %v", out)
	}
	if _, out := f.do(t, nil, "GET", "/api/schedules", globex, ""); len(out["schedules"].([]any)) != 0 {
		t.Errorf("other tenant listed schedules: %v", out)
	}
	for _, path := range []string{"/api/runs/" + id, "/api/runs/" + id + "/tree"} {
		if res, _ := f.do(t, nil, "GET", path, globex, ""); res.StatusCode != http.StatusNotFound {
			t.Errorf("other tenant GET %s = %d, want 404", path, res.StatusCode)
		}
	}
	if res, _ := f.do(t, nil, "DELETE", "/api/schedules/nightly", globex, ""); res.StatusCode != http.StatusNotFound {
		t.Errorf("other tenant deleted the schedule: %d", res.StatusCode)
	}
	if res, _ := f.do(t, nil, "POST", "/api/runs", globex, `{"agent":"helper","text":"hi"}`); res.StatusCode != http.StatusNotFound {
		t.Errorf("other tenant ran the agent: %d", res.StatusCode)
	}
	// A body cannot choose a tenant either.
	if res, _ := f.do(t, nil, "POST", "/api/runs", globex, `{"agent":"helper","text":"hi","tenant":"acme"}`); res.StatusCode != http.StatusBadRequest {
		t.Errorf("a tenant field in the body = %d, want 400", res.StatusCode)
	}
}

// openStream opens /api/events with a query as tok, and answers the
// response and a reader of its run events.
func openStream(t *testing.T, f *fixture, tok, query string, wait time.Duration) (*http.Response, func() (map[string]any, bool)) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	t.Cleanup(cancel)
	req, _ := http.NewRequestWithContext(ctx, "GET", f.srv.URL+"/api/events"+query, nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = res.Body.Close() })
	sc := bufio.NewScanner(res.Body)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	named := false
	next := func() (map[string]any, bool) {
		for sc.Scan() {
			line := sc.Text()
			if strings.HasPrefix(line, "event: ") {
				named = true
				continue
			}
			if line == "" {
				named = false
				continue
			}
			data, ok := strings.CutPrefix(line, "data: ")
			if !ok || named {
				continue
			}
			var e map[string]any
			if err := json.Unmarshal([]byte(data), &e); err != nil {
				t.Fatalf("bad event %q: %v", data, err)
			}
			return e, true
		}
		return nil, false
	}
	return res, next
}

func TestEventsStreamARun(t *testing.T) {
	f := newFixture(t)
	tok := f.machine(t, "acme", "humagen:agents:write", "humagen:runs:read", "humagen:runs:write")
	f.do(t, nil, "POST", "/api/agents", tok, helperSpec)

	res, next := openStream(t, f, tok, "", 10*time.Second)
	if ct := res.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("content type = %q", ct)
	}

	f.do(t, nil, "POST", "/api/runs", tok, `{"agent":"helper","text":"hi"}`)

	var types []string
	for e, ok := next(); ok; e, ok = next() {
		if e["tenant"] != "acme" {
			t.Fatalf("stream carried tenant %v", e["tenant"])
		}
		if _, isObject := e["data"].(map[string]any); !isObject {
			t.Fatalf("an event's data is not inline JSON: %v", e)
		}
		types = append(types, e["type"].(string))
		if e["type"] == event.TypeCompleted {
			break
		}
	}
	if len(types) == 0 || types[len(types)-1] != event.TypeCompleted {
		t.Fatalf("stream did not reach completion: %v", types)
	}
}

// An old reader's topic still narrows the stream: agent:<name>:<run> is
// read as run=<run>. It does not mix with the new filters.
func TestLegacyTopicParam(t *testing.T) {
	f := newFixture(t)
	tok := f.machine(t, "acme", "humagen:agents:write", "humagen:runs:read", "humagen:runs:write")
	f.do(t, nil, "POST", "/api/agents", tok, helperSpec)
	_, first := f.do(t, nil, "POST", "/api/runs", tok, `{"agent":"helper","text":"first"}`)
	_, second := f.do(t, nil, "POST", "/api/runs", tok, `{"agent":"helper","text":"second"}`)
	id := second["id"].(string)

	_, next := openStream(t, f, tok, "?topic="+url.QueryEscape("agent:helper:"+id), 10*time.Second)
	sawEnd := false
	for e, ok := next(); ok && !sawEnd; e, ok = next() {
		if e["run"] != id {
			t.Fatalf("a topic naming run %s carried run %v (the other is %v)", id, e["run"], first["id"])
		}
		sawEnd = e["type"] == event.TypeCompleted
	}
	if !sawEnd {
		t.Fatal("the run's stream did not reach completion")
	}
	for _, query := range []string{
		"?topic=agent:helper:" + id + "&run=" + id,
		"?topic=agent:helper&type=run.delta",
		"?topic=nope",
	} {
		if res, _ := f.do(t, nil, "GET", "/api/events"+query, tok, ""); res.StatusCode != http.StatusBadRequest {
			t.Errorf("GET /api/events%s = %d, want 400", query, res.StatusCode)
		}
	}
}

// inbox=true streams notices alone: a run's events never reach it, and it
// takes no run filter.
func TestSSEInboxOnly(t *testing.T) {
	f := newFixture(t)
	tok := f.machine(t, "acme", "humagen:agents:write", "humagen:runs:read", "humagen:runs:write")
	f.do(t, nil, "POST", "/api/agents", tok, helperSpec)

	res, next := openStream(t, f, tok, "?inbox=true", 2*time.Second)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/events?inbox=true = %d, want 200", res.StatusCode)
	}
	f.do(t, nil, "POST", "/api/runs", tok, `{"agent":"helper","text":"hello"}`)
	if e, ok := next(); ok {
		t.Fatalf("an inbox-only stream carried a run event: %v", e)
	}
	for _, query := range []string{"?inbox=maybe", "?inbox=true&run=r1", "?inbox=true&type=run.delta", "?inbox=true&from=3"} {
		if res, _ := f.do(t, nil, "GET", "/api/events"+query, tok, ""); res.StatusCode != http.StatusBadRequest {
			t.Errorf("GET /api/events%s = %d, want 400", query, res.StatusCode)
		}
	}
}

// A reader hears only their own workspace's run events: the tenant is the
// principal's, whatever the request names, and nothing outside the run
// family is streamed.
func TestSSEDefaultDenyAcrossTenants(t *testing.T) {
	f := newFixture(t)
	acme := f.machine(t, "acme", "humagen:agents:write", "humagen:runs:read", "humagen:runs:write")
	globex := f.machine(t, "globex", "humagen:agents:write", "humagen:runs:read", "humagen:runs:write")
	f.do(t, nil, "POST", "/api/agents", acme, helperSpec)
	f.do(t, nil, "POST", "/api/agents", globex, helperSpec)

	_, theirs := openStream(t, f, globex, "?channel=humagen://acme&tenant=acme", 3*time.Second)
	_, run := f.do(t, nil, "POST", "/api/runs", acme, `{"agent":"helper","text":"hi"}`)
	if e, ok := theirs(); ok {
		t.Fatalf("globex was streamed %v from acme's run %v", e, run["id"])
	}
	for _, query := range []string{"?type=message", "?type=control.stop", "?channel=" + url.QueryEscape("control://acme/stop/x")} {
		if res, _ := f.do(t, nil, "GET", "/api/events"+query, acme, ""); res.StatusCode != http.StatusBadRequest {
			t.Errorf("GET /api/events%s = %d, want 400", query, res.StatusCode)
		}
	}
}

// signIn drives the whole browser flow against the fake issuer and returns a
// client holding the session cookie.
func (f *fixture) signIn(t *testing.T, groups ...string) *http.Client {
	t.Helper()
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

	res, err := c.Get(f.srv.URL + "/auth/login?return_to=/runs")
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	to, err := url.Parse(res.Header.Get("Location"))
	if err != nil || !strings.HasPrefix(to.String(), f.iss.URL+"/authorize") {
		t.Fatalf("login redirected to %q", res.Header.Get("Location"))
	}
	q := to.Query()
	if q.Get("prompt") != "" || q.Get("max_age") != "" {
		t.Fatalf("SSO must allow the provider's existing session: %v", q)
	}
	if q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" || q.Get("nonce") == "" || q.Get("state") == "" {
		t.Fatalf("authorization request is missing PKCE, nonce or state: %v", q)
	}

	f.iss.OnToken = func(form map[string]string) map[string]any {
		if form["code"] != "the-code" || form["code_verifier"] == "" {
			return map[string]any{"error": "invalid_grant"}
		}
		return map[string]any{
			"access_token": "opaque", "token_type": "Bearer",
			"id_token": f.iss.Sign(t, "00u-ada", clientID, map[string]any{
				"nonce": q.Get("nonce"), "name": "Ada", "org": "acme", "groups": groups,
			}),
		}
	}
	res, err = c.Get(f.srv.URL + "/auth/callback?code=the-code&state=" + url.QueryEscape(q.Get("state")))
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusFound || res.Header.Get("Location") != "/runs" {
		t.Fatalf("callback = %d to %q", res.StatusCode, res.Header.Get("Location"))
	}
	return c
}

func TestBrowserSignIn(t *testing.T) {
	f := newFixture(t)
	c := f.signIn(t, "humagen-viewers")

	res, me := f.do(t, c, "GET", "/api/me", "", "")
	if res.StatusCode != http.StatusOK {
		t.Fatalf("me = %d", res.StatusCode)
	}
	who := me["principal"].(map[string]any)
	if who["subject"] != "00u-ada" || who["tenant"] != "acme" || who["kind"] != "user" {
		t.Fatalf("principal = %v", who)
	}
	// A viewer reads and cannot write.
	if res, _ := f.do(t, c, "POST", "/api/agents", "", helperSpec); res.StatusCode != http.StatusForbidden {
		t.Fatalf("viewer created an agent: %d", res.StatusCode)
	}

	u, _ := url.Parse(f.srv.URL)
	for _, ck := range c.Jar.Cookies(u) {
		if ck.Name == "humagen_session" && len(ck.Value) < 40 {
			t.Fatalf("session id is too short to be unguessable: %d chars", len(ck.Value))
		}
	}

	if res, _ := f.do(t, c, "POST", "/auth/logout", "", ""); res.StatusCode != http.StatusNoContent {
		t.Fatalf("logout = %d", res.StatusCode)
	}
	if res, _ := f.do(t, c, "GET", "/api/me", "", ""); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("session survived logout: %d", res.StatusCode)
	}
}

func TestSessionCookieIsHTTPOnly(t *testing.T) {
	f := newFixture(t)
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := c.Get(f.srv.URL + "/auth/login")
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	for _, ck := range res.Cookies() {
		if !ck.HttpOnly || ck.SameSite != http.SameSiteLaxMode || ck.Path != "/" {
			t.Errorf("cookie %s: HttpOnly=%v SameSite=%v Path=%q", ck.Name, ck.HttpOnly, ck.SameSite, ck.Path)
		}
	}
}

func TestCallbackRejectsAForeignState(t *testing.T) {
	f := newFixture(t)
	// A callback with no matching login cookie is a login started elsewhere.
	res, err := http.Get(f.srv.URL + "/auth/callback?code=x&state=attacker")
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("got %d, want 400", res.StatusCode)
	}
}

func TestCrossOriginWritesAreRefused(t *testing.T) {
	f := newFixture(t)
	c := f.signIn(t, "humagen-admins")

	res, refused := f.do(t, c, "POST", "/api/agents", "", helperSpec, "Sec-Fetch-Site", "cross-site", "Origin", "https://evil.test")
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-site write = %d, want 403", res.StatusCode)
	}
	if res.Header.Get("Content-Type") != problemMediaType || refused["code"] != "cross_origin_refused" {
		t.Errorf("cross-site write answered %q %v, want problem details", res.Header.Get("Content-Type"), refused)
	}
	res, _ = f.do(t, c, "POST", "/api/agents", "", helperSpec, "Sec-Fetch-Site", "same-origin")
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("same-origin write = %d, want 201", res.StatusCode)
	}
}

func TestASignInThatDidNotFinishShowsWhyOnTheConsole(t *testing.T) {
	ask := func(a *Authn, method, accept string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "/auth/callback?return_to=%2Fruns", nil)
		if accept != "" {
			r.Header.Set("Accept", accept)
		}
		w := httptest.NewRecorder()
		a.signInProblem(w, r, "expired", "sign-in expired, start again", http.StatusBadRequest)
		return w
	}
	page := "text/html,application/xhtml+xml,*/*;q=0.8"

	// A browser goes to the console's root, never back to where it came from,
	// and the console says why.
	if w := ask(&Authn{console: true}, http.MethodGet, page); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/?signin=expired" {
		t.Fatalf("browser = %d to %q", w.Code, w.Header().Get("Location"))
	} else {
		assertStaysOnTheConsole(t, "a sign-in that did not finish", w.Header().Get("Location"))
	}
	// A caller that is not a browser, or a server with no console, reads the reason.
	for name, w := range map[string]*httptest.ResponseRecorder{
		"no console":  ask(&Authn{}, http.MethodGet, page),
		"not a page":  ask(&Authn{console: true}, http.MethodGet, "application/json"),
		"no accept":   ask(&Authn{console: true}, http.MethodGet, ""),
		"not a fetch": ask(&Authn{console: true}, http.MethodPost, page),
	} {
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "sign-in expired") {
			t.Errorf("%s = %d %q", name, w.Code, w.Body.String())
		}
	}
}

func TestAProxyRefusalShowsItsReasonOnTheConsole(t *testing.T) {
	for _, reason := range []string{"tailnet", "iap"} {
		a := &Authn{console: true, proxy: &proxyAuth{reason: reason, hint: "open Humagen at its own address"}}
		r := httptest.NewRequest(http.MethodGet, "/auth/login?return_to=%2Fruns", nil)
		r.RemoteAddr = "203.0.113.9:1234"
		r.Header.Set("Accept", "text/html")
		w := httptest.NewRecorder()
		a.proxyLogin(w, r)
		if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/?signin="+reason {
			t.Errorf("%s: browser = %d to %q", reason, w.Code, w.Header().Get("Location"))
		}
		assertStaysOnTheConsole(t, reason+" refusal", w.Header().Get("Location"))
		// A caller that is not a browser reads the proxy's own words, as before.
		r = httptest.NewRequest(http.MethodGet, "/auth/login", nil)
		r.RemoteAddr = "203.0.113.9:1234"
		w = httptest.NewRecorder()
		a.proxyLogin(w, r)
		if w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), "open Humagen at its own address") {
			t.Errorf("%s: script = %d %q", reason, w.Code, w.Body.String())
		}
	}
}

func TestSafeReturn(t *testing.T) {
	for in, want := range map[string]string{
		"/runs":             "/runs",
		"/runs?x=1":         "/runs?x=1",
		"/runs x":           "/runs x",
		"/runs%20x":         "/runs%20x",
		"/runs%2Fopen":      "/runs%2Fopen",
		"":                  "/",
		"https://evil.test": "/",
		"https:evil.test":   "/",
		"//evil.test":       "/",
		"///evil.test":      "/",
		"////evil.test":     "/",
		"/\\evil.test":      "/",
		"/\\\\evil.test":    "/",
		"\\\\evil.test":     "/",
		"runs":              "/",
		// A browser drops tabs and newlines, and leading spaces, and reads a
		// backslash as a slash.
		"/\t/evil.test":   "/",
		"/\n/evil.test":   "/",
		"/\r/evil.test":   "/",
		"/\r\n/evil.test": "/",
		"/ \t/evil.test":  "/",
		"/\x00/evil.test": "/",
		"/\x7f/evil.test": "/",
		"/\t\\evil.test":  "/",
		" /evil.test":     "/",
		"  //evil.test":   "/",
		"\t//evil.test":   "/",
		// An encoded slash or backslash that would make a second leading slash.
		"/%2Fevil.test":       "/",
		"/%2fevil.test":       "/",
		"/%5Cevil.test":       "/",
		"/%5cevil.test":       "/",
		"/%2F%2Fevil.test":    "/",
		"/%2Fevil.test x":     "/",
		"/%2F evil.test":      "/",
		"/%2Fevil%2Etest":     "/",
		"/a/../%2F/evil.test": "/",
		"/%zz":                "/",
		// Encoded tabs and newlines, alone and mixed.
		"/%09/evil.test":       "/",
		"/%0A/evil.test":       "/",
		"/%0D/evil.test":       "/",
		"/%09%0A%0D/evil.test": "/",
		"/%0d%0a/evil.test":    "/",
		// Encoded twice: a browser decodes nothing in a path, so this stays here.
		"/%252Fevil.test": "/%252Fevil.test",
		"/%255Cevil.test": "/%255Cevil.test",
		// Slashes that are not ASCII are only characters of a path.
		"/\u2215evil.test": "/\u2215evil.test",
		"/\uff0fevil.test": "/\uff0fevil.test",
		"/\u2044evil.test": "/\u2044evil.test",
		// Userinfo is a host's only after two slashes.
		"/@evil.test":        "/@evil.test",
		"//user@evil.test":   "/",
		"//user@evil.test/x": "/",
	} {
		got := safeReturn(in)
		if got != want {
			t.Errorf("safeReturn(%q) = %q, want %q", in, got, want)
		}
		// Every Location a safe return gives keeps a browser on the console.
		w := httptest.NewRecorder()
		http.Redirect(w, httptest.NewRequest(http.MethodGet, "/auth/login", nil), got, http.StatusFound)
		assertStaysOnTheConsole(t, fmt.Sprintf("safeReturn(%q)", in), w.Header().Get("Location"))
	}
}

func TestErrorsDoNotLeak(t *testing.T) {
	f := newFixture(t)
	tok := f.machine(t, "acme", "humagen:runs:write")
	res, out := f.do(t, nil, "POST", "/api/runs", tok, `{"agent":"ghost","text":"hi"}`)
	if res.StatusCode != http.StatusNotFound || out["error"] != "not found" {
		t.Fatalf("got %d %v", res.StatusCode, out)
	}
	res, _ = f.do(t, nil, "POST", "/api/runs", tok, strings.Repeat("x", maxBody+10))
	if res.StatusCode != http.StatusRequestEntityTooLarge && res.StatusCode != http.StatusBadRequest {
		t.Fatalf("oversized body = %d", res.StatusCode)
	}
	_, _ = io.Copy(io.Discard, res.Body)
}

// fixtureBranding brands workspace acme with a logo and an accent, and leaves
// every other workspace the deployment's, which sets nothing.
func fixtureBranding(t *testing.T) *branding.Set {
	t.Helper()
	dir := t.TempDir()
	logo, font := filepath.Join(dir, "logo.svg"), filepath.Join(dir, "face.woff2")
	dark := filepath.Join(dir, "logo-dark.svg")
	if err := os.WriteFile(dark, []byte(brandingDarkSVG), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(logo, []byte(brandingSVG), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(font, []byte("wOF2 face"), 0o600); err != nil {
		t.Fatal(err)
	}
	var cfg spec.Config
	cfg.Platforms = []spec.Platform{{Metadata: spec.Metadata{Name: "acme"}, Spec: spec.PlatformSpec{Branding: spec.Branding{
		Name: "Acme", Logo: &spec.Logo{Path: logo, Dark: dark}, Palette: &spec.Palette{Accent: &spec.Pair{Light: "#c2185b", Dark: "#f06292"}},
		Fonts: &spec.Fonts{UI: "Face, sans-serif", Files: []spec.FontFile{{Family: "Face", Path: font, Weight: "100 900"}}},
	}}}}
	b, err := branding.Load(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
