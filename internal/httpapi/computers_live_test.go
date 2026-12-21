package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"image/jpeg"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/urmzd/humagen-sdk/orchestration/isolation"
	poolleaser "github.com/urmzd/humagen-sdk/orchestration/isolation/isolate"
	"github.com/urmzd/humagen-sdk/orchestration/isolation/isolationtest"
	"github.com/urmzd/humagen-sdk/sandbox/isolate/docker"
	"golang.org/x/crypto/ssh"
)

// TestComputerLive is opt-in. Build deploy/computer first, then set
// HUMAGEN_COMPUTER_IMAGE to the local image tag on a Docker host running
// gVisor. Once requested, an unsupported or unavailable runtime is a failure.
func TestComputerLive(t *testing.T) {
	image := os.Getenv("HUMAGEN_COMPUTER_IMAGE")
	if image == "" {
		t.Skip("set HUMAGEN_COMPUTER_IMAGE to exercise the computer image under gVisor")
	}
	driver, err := docker.New(docker.Config{Host: "unix:///var/run/docker.sock"})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := poolleaser.New(driver, poolleaser.Config{Image: image})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pool.Close(context.Background()) })
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	// Surface preflight errors here. The HTTP handler deliberately hides
	// driver diagnostics from people connecting to their computers.
	probe, err := pool.Lease(ctx, isolation.Request{Run: "computer-preflight"})
	if err != nil {
		t.Fatalf("isolated computer preflight: %v", err)
	}
	if err := probe.Close(ctx); err != nil {
		t.Fatal(err)
	}

	exerciseComputerStreams(t, ctx, pool, true)
}

// Use the same authenticated endpoint and guest terminal program in the
// ordinary suite. Only the opt-in test above checks the real container.
type computerTestInstance struct {
	isolation.Instance
	home string
}

func (i computerTestInstance) Exec(ctx context.Context, cmd isolation.Command, io isolation.Stdio) (isolation.ExitStatus, error) {
	if len(cmd.Argv) > 0 && cmd.Argv[0] == "python3" {
		cmd.Env["HOME"] = i.home
	}
	return i.Instance.Exec(ctx, cmd, io)
}

func TestComputerSocketSSHAndTerminal(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux PTY")
	}
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("the guest needs python3")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	fixture := &isolationtest.Leaser{Dir: t.TempDir()}
	leaser := isolation.LeaserFunc(func(ctx context.Context, req isolation.Request) (isolation.Instance, error) {
		box, err := fixture.Lease(ctx, req)
		if err != nil {
			return nil, err
		}
		return computerTestInstance{Instance: box, home: t.TempDir()}, nil
	})
	exerciseComputerStreams(t, ctx, leaser, false)
}

func exerciseComputerStreams(t *testing.T, ctx context.Context, pool isolation.Leaser, display bool) {
	t.Helper()
	f, owner, path := computerSocketFixture(t, pool)
	start := func() reply { return reply{body: want(t, f, owner, "POST", path, "{}", http.StatusCreated)} }
	a, b := start(), start()
	resource := func(row reply) string { return path + "/" + row.str("id") }
	defer func() {
		for _, row := range []reply{a, b} {
			want(t, f, owner, "DELETE", resource(row), "", http.StatusNoContent)
		}
	}()
	connect := func(row reply, kind, tab string) *websocket.Conn {
		t.Helper()
		addr := "ws" + strings.TrimPrefix(f.srv.URL, "http") + resource(row) + "/connect?kind=" + kind + "&tab=" + tab
		ws, _, err := websocket.Dial(ctx, addr, &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + owner}, "Origin": {f.srv.URL}}})
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		t.Cleanup(func() { _ = ws.CloseNow() })
		return ws
	}
	execute := func(row reply, cmd string) string {
		t.Helper()
		hostKey, _, _, _, err := ssh.ParseAuthorizedKey([]byte(row.str("sshHostKey")))
		if err != nil {
			t.Fatal(err)
		}
		ws := connect(row, "ssh", "ssh")
		link := websocket.NetConn(ctx, ws, websocket.MessageBinary)
		sshConn, channels, requests, err := ssh.NewClientConn(link, row.str("id"), &ssh.ClientConfig{User: "humagen", HostKeyCallback: ssh.FixedHostKey(hostKey)})
		if err != nil {
			t.Fatal(err)
		}
		client := ssh.NewClient(sshConn, channels, requests)
		defer func() { _ = client.Close() }()
		session, err := client.NewSession()
		if err != nil {
			t.Fatal(err)
		}
		out, err := session.CombinedOutput(cmd)
		if err != nil {
			t.Fatalf("SSH command: %v", err)
		}
		return string(out)
	}
	if got := execute(a, "printf 'work-%s' visible > marker; cat marker"); got != "work-visible" {
		t.Fatalf("SSH output %q", got)
	}
	if got := execute(b, "test ! -e marker && printf isolated"); got != "isolated" {
		t.Fatalf("second computer: %q", got)
	}
	terminal := connect(a, "terminal", "terminal1")
	input, err := json.Marshal(map[string]string{"input": "cat marker\r"})
	if err != nil {
		t.Fatal(err)
	}
	if err := terminal.Write(ctx, websocket.MessageText, input); err != nil {
		t.Fatal(err)
	}
	var seen bytes.Buffer
	for !strings.Contains(seen.String(), "work-visible") {
		_, out, err := terminal.Read(ctx)
		if err != nil || seen.Len() > 65536 {
			t.Fatalf("terminal could not see SSH file: %v", err)
		}
		seen.Write(out)
	}
	if !display {
		return
	}
	for _, kind := range []string{"desktop", "browser"} {
		ws := connect(a, kind, kind+"1")
		ws.SetReadLimit(2 << 20)
		format, frame, err := ws.Read(ctx)
		if err != nil || format != websocket.MessageBinary {
			t.Fatalf("%s frame: %v", kind, err)
		}
		if _, err := jpeg.Decode(bytes.NewReader(frame)); err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
	}
}
