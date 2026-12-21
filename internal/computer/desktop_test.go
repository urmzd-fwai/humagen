package computer

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/urmzd/humagen-sdk/orchestration/isolation"
)

type desktopFixture struct {
	isolation.Instance
	frame   []byte
	content string
	command isolation.Command
}

func (f *desktopFixture) Exec(_ context.Context, command isolation.Command, stdio isolation.Stdio) (isolation.ExitStatus, error) {
	f.command = command
	if _, err := stdio.Stdout.Write(f.frame); err != nil {
		return isolation.ExitStatus{}, err
	}
	b, err := io.ReadAll(stdio.Stdin)
	f.content = string(b)
	return isolation.ExitStatus{}, err
}

func framedJPEG(t *testing.T, x, y int) []byte {
	t.Helper()
	var b bytes.Buffer
	b.Write(make([]byte, 4))
	if err := jpeg.Encode(&b, image.NewGray(image.Rect(0, 0, x, y)), nil); err != nil {
		t.Fatal(err)
	}
	binary.BigEndian.PutUint32(b.Bytes(), uint32(b.Len()-4))
	return b.Bytes()
}

func TestDesktopStreamsOnePrivateTab(t *testing.T) {
	ctx, done := context.WithTimeout(t.Context(), 5*time.Second)
	defer done()
	exited := make(chan error, 1)
	f := &desktopFixture{frame: framedJPEG(t, 1280, 800)}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err == nil {
			err = Desktop(ctx, ctx, conn, f, "browser", "work_1")
			_ = conn.CloseNow()
		}
		exited <- err
	}))
	defer srv.Close()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.CloseNow() }()
	kind, frame, err := conn.Read(ctx)
	if err != nil || kind != websocket.MessageBinary || !bytes.Equal(frame, f.frame[4:]) {
		t.Fatalf("frame: kind %v, size %d, err %v", kind, len(frame), err)
	}
	// The browser cannot supply arbitrary commands or extra helper parameters.
	for _, msg := range []string{`{"type":"keydown","key":"a","cmd":"ignored"}`, `{"type":"down","x":1280}`} {
		if err = conn.Write(ctx, websocket.MessageText, []byte(msg)); err != nil {
			t.Fatal(err)
		}
	}
	if err = <-exited; !errors.Is(err, errDisplay) {
		t.Fatal(err)
	}
	if f.content != "{\"type\":\"keydown\",\"key\":\"a\"}\n" || strings.Join(f.command.Argv, " ") != "/usr/local/bin/computer-desktop browser work_1" {
		t.Fatalf("wrong input or target: %q, %v", f.content, f.command.Argv)
	}
}

func TestDesktopRejectsMalformedWorkloadOutput(t *testing.T) {
	for _, data := range [][]byte{{255, 255, 255, 255}, {0, 0, 0, 4, 0xff, 0xd8, 0xff, 0xd9}, framedJPEG(t, 8, 8)} {
		if err := desktopFrames(t.Context(), nil, bytes.NewReader(data)); !errors.Is(err, errDisplay) {
			t.Fatalf("frame not rejected: %v", err)
		}
	}
	if err := Desktop(t.Context(), t.Context(), nil, nil, "browser", "../other"); !errors.Is(err, errDisplay) {
		t.Fatal("invalid target accepted")
	}
}
