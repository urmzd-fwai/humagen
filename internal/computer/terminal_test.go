package computer

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/urmzd/humagen-sdk/orchestration/isolation"
	"golang.org/x/crypto/ssh"
)

// Run the actual PTY program with fixed test input and a disposable HOME.
// This fixture does not test the isolation driver's containment.
type testGuest struct {
	isolation.Instance
	home string
}

func (g testGuest) Exec(ctx context.Context, c isolation.Command, s isolation.Stdio) (isolation.ExitStatus, error) {
	cmd := exec.CommandContext(ctx, c.Argv[0], c.Argv[1:]...)
	cmd.Dir = g.home
	c.Env["HOME"] = g.home
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	for k, v := range c.Env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = s.Stdin, s.Stdout, s.Stderr
	err := cmd.Run()
	if ex, ok := err.(*exec.ExitError); ok {
		return isolation.ExitStatus{Code: ex.ExitCode()}, nil
	}
	return isolation.ExitStatus{}, err
}

func testConnect(t *testing.T) (*Terminals, context.CancelFunc, func(string) *websocket.Conn) {
	t.Helper()
	ctx, stop := context.WithTimeout(t.Context(), 15*time.Second)
	term := NewTerminals(ctx, testGuest{home: t.TempDir()})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = ws.CloseNow() }()
		if r.URL.Path == "/ssh" {
			_ = term.SSH(ctx, websocket.NetConn(ctx, ws, websocket.MessageBinary))
			return
		}
		_ = term.Serve(ctx, strings.TrimPrefix(r.URL.Path, "/"), ws)
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(stop)
	return term, stop, func(tab string) *websocket.Conn {
		ws, _, err := websocket.Dial(ctx, srv.URL+"/"+tab, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = ws.CloseNow() })
		return ws
	}
}

func TestTerminalReattachesAndResizesInGuest(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("guest PTY fixture requires python3")
	}
	term, stop, dial := testConnect(t)
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	read := func(ws *websocket.Conn, want string) string {
		t.Helper()
		var seen strings.Builder
		for !strings.Contains(seen.String(), want) {
			typ, b, err := ws.Read(ctx)
			if err != nil || typ != websocket.MessageBinary {
				t.Fatalf("waiting for %q got %q: %v", want, seen.String(), err)
			}
			seen.Write(b)
		}
		return seen.String()
	}
	write := func(ws *websocket.Conn, msg string) {
		t.Helper()
		if err := ws.Write(ctx, websocket.MessageText, []byte(msg)); err != nil {
			t.Fatal(err)
		}
	}
	a := dial("one")
	write(a, `{"input":"export CHECK=alpha; echo first-$CHECK\n"}`)
	read(a, "first-alpha")
	_ = a.CloseNow()
	b := dial("two")
	write(b, `{"input":"echo second-${CHECK:-empty}\n"}`)
	if got := read(b, "second-empty"); strings.Contains(got, "first-alpha") {
		t.Fatal("terminal output crossed tabs")
	}
	c := dial("one")
	read(c, "first-alpha")
	write(c, `{"cols":96,"rows":42}`)
	write(c, `{"input":"echo still-$CHECK; stty size\n"}`)
	if got := read(c, "42 96"); !strings.Contains(got, "still-alpha") {
		t.Fatal(got)
	}
	term.mu.Lock()
	first := term.tabs["one"]
	term.mu.Unlock()
	write(c, `{"input":"exec sleep 30\n"}`)
	write(c, `{"close":true}`)
	select {
	case <-first.done:
	case <-time.After(4 * time.Second):
		t.Fatal("explicit tab close did not stop foreground job")
	}
	stop()
	if _, err := term.open("three"); err == nil {
		t.Fatal("opened a terminated computer")
	}
}

func TestTerminalOutputBound(t *testing.T) {
	p := &terminal{}
	data := bytes.Repeat([]byte("abcdef"), 30000)
	_, _ = p.Write(data)
	_, _ = p.Write([]byte("last"))
	b, pos := p.read(0)
	all := append(data, "last"...)
	if pos != int64(len(all)) || !bytes.Equal(b, all[len(all)-historySize:]) {
		t.Fatal("incorrect retained output")
	}
	if err := frame(nil, nil, 0, 0); err == nil {
		t.Fatal("invalid size allowed")
	}
	if err := frame(nil, make([]byte, inputSize+1), 0, 0); err == nil {
		t.Fatal("oversized input allowed")
	}
}

func TestSSHPinsComputerAndDeniesForwarding(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("guest SSH fixture requires python3")
	}
	term, stop, dial := testConnect(t)
	key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(term.HostKey()))
	if err != nil {
		t.Fatal(err)
	}
	other := NewTerminals(t.Context(), nil)
	if key.Type() != ssh.KeyAlgoED25519 || other.HostKey() == term.HostKey() {
		t.Fatal("unexpected lease host key")
	}
	connect := func(username string) (*ssh.Client, error) {
		conn := websocket.NetConn(t.Context(), dial("ssh"), websocket.MessageBinary)
		raw, chs, req, err := ssh.NewClientConn(conn, "computer:22", &ssh.ClientConfig{User: username, HostKeyCallback: ssh.FixedHostKey(key)})
		if err != nil {
			return nil, err
		}
		return ssh.NewClient(raw, chs, req), nil
	}
	if _, err := connect("root"); err == nil {
		t.Fatal("arbitrary user accepted")
	}
	client, err := connect("humagen")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = client.Close() }()
	if _, _, err := client.OpenChannel("direct-tcpip", nil); err == nil {
		t.Fatal("forwarding allowed")
	}
	sess, err := client.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	if sess.Setenv("DISPLAY", "elsewhere") == nil {
		t.Fatal("env accepted")
	}
	sess.Stdin = strings.NewReader("fixture")
	result, err := sess.Output(`printf "%s" "$DISPLAY"; cat`)
	if err != nil || string(result) != ":99fixture" {
		t.Fatalf("output=%q err=%v", result, err)
	}
	running, err := connect("humagen")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = running.Close() }()
	job, err := running.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	out, err := job.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := job.Start("printf ready; exec sleep 30"); err != nil {
		t.Fatal(err)
	}
	var buffer [5]byte
	if _, err := io.ReadFull(out, buffer[:]); err != nil || string(buffer[:]) != "ready" {
		t.Fatal("guest command did not start")
	}
	_ = running.Close()
	deadline := time.Now().Add(4 * time.Second)
	for len(term.sshSlots) > 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if len(term.sshSlots) > 0 {
		t.Fatal("SSH command continued after client disconnected")
	}
	client2, err := connect("humagen")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = client2.Close() }()
	stop()
	closed := make(chan struct{})
	go func() {
		_ = client2.Wait() // Expiry can close the connection with EOF or a transport error.
		close(closed)
	}()
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatal("expired SSH left open")
	}
}

func TestTerminalsCap(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("guest PTY fixture requires python3")
	}
	term, stop, _ := testConnect(t)
	var tabs []*terminal
	for i := range 8 {
		p, err := term.open(strconv.Itoa(i))
		if err != nil {
			t.Fatal(err)
		}
		tabs = append(tabs, p)
	}
	if _, err := term.open("extra"); err == nil {
		t.Fatal("unbounded terminal count")
	}
	stop()
	for _, tab := range tabs {
		select {
		case <-tab.done:
		case <-time.After(2 * time.Second):
			t.Fatal("terminal did not end")
		}
	}
}
