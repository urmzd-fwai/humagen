package computer

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"image/jpeg"
	"io"
	"os"
	"time"

	"github.com/coder/websocket"
	"github.com/urmzd/humagen-sdk/orchestration/isolation"
)

// Desktop connects an already authorized, owner-only socket to one display
// inside the workload. A browser tab selects a Chromium window on this same
// display. It must never be authorized independently from the full display.
func Desktop(ctx, lifetime context.Context, conn *websocket.Conn, inst isolation.Instance, kind, tab string) error {
	if (kind != "desktop" && kind != "browser") || !tabID.MatchString(tab) {
		return errDisplay
	}
	input, send, err := os.Pipe()
	if err != nil {
		return err
	}
	defer input.Close()
	defer send.Close()
	frames, output, err := os.Pipe()
	if err != nil {
		return err
	}
	defer frames.Close()
	defer output.Close()

	// Cancelling an SDK command can restart every process in a Docker
	// workload. On disconnect send EOF first so other tabs keep running.
	execCtx, kill := context.WithCancel(lifetime)
	defer kill()
	stream, stop := context.WithCancel(ctx)
	defer stop()
	finished := make(chan error, 1)
	go func() {
		exit, err := inst.Exec(execCtx, isolation.Command{
			Argv:    []string{"/usr/local/bin/computer-desktop", kind, tab},
			Timeout: 24 * time.Hour,
		}, isolation.Stdio{Stdin: input, Stdout: output})
		_ = output.Close()
		if err != nil || exit.Code != 0 {
			err = errDisplay
		}
		finished <- err
	}()
	events := make(chan error, 2)
	go func() { events <- desktopInputs(stream, conn, send) }()
	go func() { events <- desktopFrames(stream, conn, frames) }()
	var result error
	select {
	case result = <-events:
	case <-ctx.Done():
		result = ctx.Err()
	case <-lifetime.Done():
		result = lifetime.Err()
	}
	stop()
	_ = send.Close()
	_ = frames.Close()
	select {
	case err := <-finished:
		if err != nil {
			return err
		}
	case <-time.After(10 * time.Second):
		return errDisplay
	}
	if errors.Is(result, io.EOF) {
		return nil
	}
	return result
}

var errDisplay = errors.New("computer display unavailable")

// The workload owns its pixels, so neither the frame length nor the JPEG
// header is trusted. Limit the stream even for an image replacing the helper.
func desktopFrames(ctx context.Context, conn *websocket.Conn, frames io.Reader) error {
	tick := time.NewTicker(time.Second / 12)
	defer tick.Stop()
	reader := bufio.NewReader(frames)
	var size [4]byte
	var buf []byte
	for {
		if _, err := io.ReadFull(reader, size[:]); err != nil {
			return err
		}
		n := binary.BigEndian.Uint32(size[:])
		if n < 4 || n > 2<<20 {
			return errDisplay
		}
		if cap(buf) < int(n) {
			buf = make([]byte, n)
		}
		frame := buf[:n]
		if _, err := io.ReadFull(reader, frame); err != nil {
			return err
		}
		cfg, err := jpeg.DecodeConfig(bytes.NewReader(frame))
		if err != nil || cfg.Width != 1280 || cfg.Height != 800 || !bytes.HasSuffix(frame, []byte{0xff, 0xd9}) {
			return errDisplay
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
		write, cancel := context.WithTimeout(ctx, 5*time.Second)
		err = conn.Write(write, websocket.MessageBinary, frame)
		cancel()
		if err != nil {
			return err
		}
	}
}

type displayInput struct {
	Type   string  `json:"type"`
	X      int     `json:"x,omitempty"`
	Y      int     `json:"y,omitempty"`
	Button int     `json:"button,omitempty"`
	Key    string  `json:"key,omitempty"`
	DeltaY float64 `json:"deltaY,omitempty"`
}

func (e displayInput) valid() bool {
	switch e.Type {
	case "down", "up", "move":
		return e.X >= 0 && e.X < 1280 && e.Y >= 0 && e.Y < 800 && e.Button >= 0 && e.Button <= 2
	case "keydown", "keyup":
		return e.Key != "" && len(e.Key) <= 32
	case "wheel":
		return e.DeltaY != 0
	case "close":
		return true
	default:
		return false
	}
}

func desktopInputs(ctx context.Context, conn *websocket.Conn, input io.Writer) error {
	conn.SetReadLimit(512)
	encode := json.NewEncoder(input)
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for {
		kind, data, err := conn.Read(ctx)
		if err != nil {
			return err
		}
		var event displayInput
		if kind != websocket.MessageText || json.Unmarshal(data, &event) != nil || !event.valid() {
			return errDisplay
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
		if err := encode.Encode(event); err != nil {
			return err
		}
	}
}
