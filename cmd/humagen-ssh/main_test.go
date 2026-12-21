package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coder/websocket"
	"github.com/urmzd/humagen-sdk/orchestration/isolation"
	"github.com/urmzd/humagen/internal/computer"
)

func TestEndpoint(t *testing.T) {
	for _, base := range []string{"http://remote.test", "https://user@host", "https://host/?auth=a", "file:///host"} {
		if _, _, err := endpoint(base, "session", "machine"); err == nil {
			t.Fatalf("accepted %s", base)
		}
	}
	if _, _, err := endpoint("https://host", "../bad", "machine"); err == nil {
		t.Fatal("accepted malformed session")
	}
	route, origin, err := endpoint("https://host:8443/app/", "s_1", "c_1")
	if err != nil || origin != "https://host:8443" || route != "wss://host:8443/app/api/v1/sessions/s_1/computers/c_1/connect?kind=ssh&tab=ssh" {
		t.Fatalf("endpoint=%q origin=%q err=%v", route, origin, err)
	}
}

func TestCredentials(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cookie")
	if err := os.WriteFile(path, []byte("session=fixture\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HUMAGEN_COOKIE_FILE", path)
	t.Setenv("HUMAGEN_TOKEN", "")
	h, err := credentials("https://example.org")
	if err != nil || h.Get("Cookie") != "session=fixture" || h.Get("Origin") != "https://example.org" {
		t.Fatal("missing cookie or origin")
	}
	t.Setenv("HUMAGEN_TOKEN", "fixture")
	if _, err := credentials(""); err == nil {
		t.Fatal("accepted ambiguous credentials")
	}
	t.Setenv("HUMAGEN_TOKEN", "")
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := credentials(""); err == nil {
		t.Fatal("accepted public cookie file")
	}
}

type guest struct {
	isolation.Instance
	called chan isolation.Command
}

func (g guest) Exec(_ context.Context, c isolation.Command, s isolation.Stdio) (isolation.ExitStatus, error) {
	var payload [5]byte
	if _, err := io.ReadFull(s.Stdin, payload[:]); err != nil || string(payload[:]) != "\x00\x03pwd" {
		return isolation.ExitStatus{Code: 1}, nil
	}
	g.called <- c
	return isolation.ExitStatus{}, nil
}

func TestSSHClientRoundTrip(t *testing.T) {
	g := guest{called: make(chan isolation.Command, 1)}
	term := computer.NewTerminals(t.Context(), g)
	life := t.Context()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Origin") != "http://"+r.Host || r.Header.Get("Authorization") != "Bearer fixture" || r.URL.Path != "/api/v1/sessions/s_1/computers/c_1/connect" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		_ = term.SSH(life, websocket.NetConn(life, ws, websocket.MessageBinary))
	}))
	defer srv.Close()
	t.Setenv("HUMAGEN_URL", srv.URL)
	t.Setenv("HUMAGEN_TOKEN", "fixture")
	t.Setenv("HUMAGEN_COOKIE_FILE", "")
	args := []string{"s_1", "c_1", strings.Fields(computer.NewTerminals(t.Context(), g).HostKey())[1], "pwd"}
	if run(args) == nil {
		t.Fatal("wrong host key accepted")
	}
	args[2] = strings.Fields(term.HostKey())[1]
	if err := run(args); err != nil {
		t.Fatal(err)
	}
	got := <-g.called
	if strings.Contains(strings.Join(got.Argv, " "), "pwd") || got.In != isolation.Workload {
		t.Fatal("command was not sent to the workload")
	}
}

func TestSSHRejectsRedirect(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("followed redirect") }))
	defer target.Close()
	srv := httptest.NewServer(http.RedirectHandler(target.URL, http.StatusFound))
	defer srv.Close()
	t.Setenv("HUMAGEN_URL", srv.URL)
	t.Setenv("HUMAGEN_TOKEN", "fixture")
	t.Setenv("HUMAGEN_COOKIE_FILE", "")
	if run([]string{"s_1", "c_1", strings.Fields(computer.NewTerminals(t.Context(), nil).HostKey())[1]}) == nil {
		t.Fatal("connected via redirect")
	}
}
