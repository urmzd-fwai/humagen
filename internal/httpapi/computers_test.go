package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/urmzd/humagen-sdk/orchestration/isolation"
	"github.com/urmzd/humagen-sdk/orchestration/isolation/isolationtest"
	"github.com/urmzd/humagen/internal/platform"
	"github.com/urmzd/humagen/pkg/auth"
)

const (
	computersRoute = "/api/v1/sessions/{id}/computers"
	computerRoute  = computersRoute + "/{computer}"
	connectRoute   = computerRoute + "/connect"
)

func computerFixture(t *testing.T, c *contract, leaser isolation.Leaser) (*contract, string, string) {
	t.Helper()
	f, owner, path := computerSocketFixture(t, leaser)
	return &contract{t: t, f: f, spec: c.spec, seen: c.seen}, owner, path
}

// The stream tests have a connection deadline. Only the contract test
// needs to compile and validate the entire API schema.
func computerSocketFixture(t *testing.T, leaser isolation.Leaser) (*fixture, string, string) {
	t.Helper()
	f := newFixtureWith(t, platform.Config{Sandbox: isolation.Sandbox{Leaser: leaser, Name: "test"}, SandboxContained: true})
	owner := f.person(t, "acme", "computer-owner", "Lee", "humagen-admins")
	id := liveSession(t, f, owner)
	return f, owner, "/api/v1/sessions/" + id + "/computers"
}

func exerciseComputerContract(t *testing.T, c *contract) {
	t.Helper()
	owner := c.f.person(t, "acme", "computer-owner", "Lee", "humagen-admins")
	path := "/api/v1/sessions/" + liveSession(t, c.f, owner) + "/computers"
	c.call(owner, "GET", computersRoute, path, "", http.StatusConflict)
	c.call(owner, "POST", computersRoute, path, "{}", http.StatusConflict)
	c.call(owner, "DELETE", computerRoute, path+"/gone", "", http.StatusConflict)

	boxes := &isolationtest.Leaser{Dir: t.TempDir()}
	ran, owner, path := computerFixture(t, c, boxes)
	other := ran.f.person(t, "another", "computer-owner", "Lee", "humagen-admins")
	ran.call(owner, "POST", computersRoute, path, `{"class":"unavailable"}`, http.StatusBadRequest)
	ran.call(owner, "POST", computersRoute, path, `{"name":"test","agent":true}`, http.StatusForbidden)
	ran.call(owner, "POST", computersRoute, path, `{"name":"bad\nname"}`, http.StatusBadRequest)
	ran.call(owner, "POST", computersRoute, path, `{"owner":"someone-else"}`, http.StatusBadRequest)
	ran.call(owner, "POST", computersRoute, path, `{"image":"missing"}`, http.StatusConflict)
	ran.call(other, "POST", computersRoute, path, "{}", http.StatusNotFound)
	row := ran.call(owner, "POST", computersRoute, path, `{"name":"Isolated"}`, http.StatusCreated)
	if row.str("name") != "Isolated" || !strings.HasPrefix(row.str("sshHostKey"), "ssh-ed25519 ") {
		t.Fatalf("computer: %s", row.raw)
	}
	rows := ran.call(owner, "GET", computersRoute, path, "", http.StatusOK)
	if list, ok := rows.field("computers").([]any); !ok || len(list) != 1 || obj(list[0])["id"] != row.str("id") {
		t.Fatalf("computers: %s", rows.raw)
	}
	ran.call(other, "GET", computersRoute, path, "", http.StatusNotFound)
	resource := path + "/" + row.str("id")
	for _, bad := range []string{"", "?kind=desktop&tab=./x", "?kind=terminal&tab=t&tab=w", "?kind=shell&tab=t", "?kind=ssh&tab=x&token=secret"} {
		ran.call(owner, "GET", connectRoute, resource+"/connect"+bad, "", http.StatusBadRequest)
	}
	for _, kind := range []string{"terminal", "ssh", "desktop", "browser"} {
		ran.call(owner, "GET", connectRoute, resource+"/connect?kind="+kind+"&tab=abc-3", "", http.StatusNoContent)
	}
	ran.call(other, "GET", connectRoute, resource+"/connect?kind=terminal&tab=abc", "", http.StatusNotFound)
	ran.call(other, "DELETE", computerRoute, resource, "", http.StatusNotFound)
	ran.call(owner, "DELETE", computerRoute, resource, "", http.StatusNoContent)
	ran.call(owner, "DELETE", computerRoute, resource, "", http.StatusNotFound)
	ran.call(owner, "GET", connectRoute, resource+"/connect?kind=ssh&tab=ssh", "", http.StatusNotFound)
	if len(boxes.Open()) != 0 {
		t.Fatal("computer survived stop")
	}

	down := isolation.LeaserFunc(func(context.Context, isolation.Request) (isolation.Instance, error) {
		return nil, errors.New("offline")
	})
	none, owner, path := computerFixture(t, c, down)
	none.call(owner, "POST", computersRoute, path, "{}", http.StatusServiceUnavailable)
}

func TestComputerContract(t *testing.T) {
	c := &contract{t: t, f: newFixture(t), spec: loadSpec(t), seen: map[string]bool{}}
	exerciseComputerContract(t, c)
}

func TestComputerSocketStopsWithLease(t *testing.T) {
	f, owner, path := computerSocketFixture(t, &isolationtest.Leaser{Dir: t.TempDir()})
	resource := path + "/" + want(t, f, owner, "POST", path, "{}", http.StatusCreated)["id"].(string)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	addr := "ws" + strings.TrimPrefix(f.srv.URL, "http") + resource + "/connect?kind=ssh&tab=ssh"
	headers := http.Header{"Authorization": {"Bearer " + owner}, "Origin": {"https://attacker.invalid"}}
	opts := &websocket.DialOptions{HTTPHeader: headers}
	if ws, res, err := websocket.Dial(ctx, addr, opts); err == nil || res == nil || res.StatusCode != http.StatusForbidden {
		if ws != nil {
			_ = ws.CloseNow()
		}
		t.Fatalf("cross-origin upgrade: %v %v", res, err)
	}
	// CLI SSH authenticates by bearer alone and has no browser origin.
	headers.Del("Origin")
	ws, _, err := websocket.Dial(ctx, addr, opts)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ws.CloseNow() }()
	kind, b, err := ws.Read(ctx)
	if err != nil || kind != websocket.MessageBinary || !strings.HasPrefix(string(b), "SSH-2.0-") {
		t.Fatalf("SSH handshake %s %v", b, err)
	}
	want(t, f, owner, "DELETE", resource, "", http.StatusNoContent)
	if _, _, err := ws.Read(ctx); err == nil || ctx.Err() != nil {
		t.Fatalf("SSH still connected after stop: %v", err)
	}
}

func TestComputerOrigin(t *testing.T) {
	for _, origin := range []string{"", "null", "https://127.0.0.1:999", "https://example.org:8443", "https://user@example.org", "http://example.org", "https://example.org/path", "https://example.org:443", "https://example.org"} {
		r := httptest.NewRequest("GET", "http://localhost:8080/", nil)
		r.Header.Set("Cookie", "session=abc")
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		want := origin == "https://example.org" || origin == "https://example.org:443"
		if computerOrigin(r, "https://example.org") != want {
			t.Fatalf("origin %q", origin)
		}
	}
}

func TestComputerStreamLimit(t *testing.T) {
	var slots computerStreams
	for range 12 {
		if !slots.acquire("a") {
			t.Fatal("stream refused early")
		}
	}
	if slots.acquire("a") || !slots.acquire("b") {
		t.Fatal("connection limit must apply independently")
	}
	slots.release("a")
	if !slots.acquire("a") {
		t.Fatal("closing a stream failed to restore capacity")
	}
}

// Revoking the browser session disconnects even a client that has sent no
// further traffic. It does not have to wait for an hour-long computer lease.
func TestComputerSocketStopsOnSignOut(t *testing.T) {
	f, owner, path := computerSocketFixture(t, &isolationtest.Leaser{Dir: t.TempDir()})
	resource := path + "/" + want(t, f, owner, "POST", path, "{}", http.StatusCreated)["id"].(string)
	defer want(t, f, owner, "DELETE", resource, "", http.StatusNoContent)
	a := f.authn
	session, err := a.signIns().start(auth.Kept{Subject: "computer-owner", Claims: map[string]any{
		"iss": f.iss.URL, "aud": clientID, "org": "acme", "groups": []any{"humagen-admins"}, "name": "Lee",
	}}, a.clock())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 11*time.Second)
	defer cancel()
	addr := "ws" + strings.TrimPrefix(f.srv.URL, "http") + resource + "/connect?kind=ssh&tab=host"
	headers := http.Header{"Cookie": {a.cookieName("humagen_session") + "=" + session}, "Origin": {f.srv.URL}}
	ws, _, err := websocket.Dial(ctx, addr, &websocket.DialOptions{HTTPHeader: headers})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ws.CloseNow() }()
	if _, _, err := ws.Read(ctx); err != nil {
		t.Fatalf("before sign-out: %v", err)
	}
	if err := a.signIns().end(session); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ws.Read(ctx); err == nil || ctx.Err() != nil {
		t.Fatalf("SSH still connected after sign-out: %v", err)
	}
}
