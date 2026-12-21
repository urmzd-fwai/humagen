// Package computer provides private, lease-scoped interactive connections.
package computer

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	_ "embed"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/urmzd/humagen-sdk/orchestration/isolation"
	"golang.org/x/crypto/ssh"
)

//go:embed terminal.py
var ptyProgram string

var tabID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

const (
	historySize = 64 << 10
	inputSize   = 32 << 10
)

// Terminals is per computer, never per conversation, tenant, or process.
// Only the authenticated connection handler may attach a client. Nothing
// here publishes output into session activity, logs, files, or model input.
type Terminals struct {
	life     context.Context
	inst     isolation.Instance
	key      ssh.Signer
	sshSlots chan struct{}
	mu       sync.Mutex
	tabs     map[string]*terminal
}

func NewTerminals(lifetime context.Context, inst isolation.Instance) *Terminals {
	_, secret, _ := ed25519.GenerateKey(rand.Reader)
	signer, _ := ssh.NewSignerFromKey(secret)
	return &Terminals{life: lifetime, inst: inst, key: signer, sshSlots: make(chan struct{}, 4), tabs: make(map[string]*terminal)}
}

type terminal struct {
	stdin  *os.File
	notify chan struct{}
	done   chan struct{}

	mu       sync.Mutex
	history  [historySize]byte
	end      int64
	attached context.CancelFunc
}

// Write keeps only the last historySize bytes and never waits on a slow
// connection. A reconnect receives this bounded tail followed by live data.
func (p *terminal) Write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	length := len(b)
	p.end += int64(length)
	if len(b) > historySize {
		b = b[len(b)-historySize:]
	}
	start := (p.end - int64(len(b))) % historySize
	n := copy(p.history[start:], b)
	copy(p.history[:], b[n:])
	select {
	case p.notify <- struct{}{}:
	default:
	}
	return length, nil
}

func (p *terminal) read(pos int64) ([]byte, int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	pos = max(pos, p.end-historySize)
	out := make([]byte, p.end-pos)
	n := copy(out, p.history[pos%historySize:])
	copy(out[n:], p.history[:])
	return out, p.end
}

func (t *Terminals) open(id string) (*terminal, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !tabID.MatchString(id) || t.life.Err() != nil || t.inst == nil {
		return nil, errors.New("terminal unavailable")
	}
	if p := t.tabs[id]; p != nil {
		return p, nil
	}
	if len(t.tabs) >= 8 {
		return nil, errors.New("too many terminals")
	}
	r, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	p := &terminal{stdin: w, notify: make(chan struct{}, 1), done: make(chan struct{})}
	t.tabs[id] = p
	go func() {
		defer r.Close()
		defer w.Close()
		onEnd := context.AfterFunc(t.life, func() { _ = w.Close() })
		defer onEnd()
		status, err := t.inst.Exec(t.life, ptyCommand(80, 24), isolation.Stdio{Stdin: r, Stdout: p})
		if err != nil || status.Code != 0 {
			fmt.Fprintln(p, "\r\nTerminal unavailable. Check that this image provides Python 3 and /bin/sh.")
		}
		t.mu.Lock()
		delete(t.tabs, id)
		close(p.done)
		t.mu.Unlock()
	}()
	return p, nil
}

func ptyCommand(cols, rows int) isolation.Command {
	return isolation.Command{
		Argv:    []string{"python3", "-I", "-u", "-c", ptyProgram, strconv.Itoa(cols), strconv.Itoa(rows)},
		Env:     map[string]string{"TERM": "xterm-256color", "HOME": "/tmp/home", "DISPLAY": ":99", "LANG": "C.UTF-8"},
		Timeout: 24 * time.Hour,
	}
}

func size(cols, rows int) bool {
	return cols > 0 && cols <= 1000 && rows > 0 && rows <= 1000
}

func frame(w *os.File, b []byte, cols, rows int) error {
	var data []byte
	switch {
	case len(b) > 0 && len(b) <= inputSize && cols == 0 && rows == 0:
		data = binary.BigEndian.AppendUint16(nil, uint16(len(b)))
		data = append(data, b...)
	case len(b) == 0 && size(cols, rows):
		data = binary.BigEndian.AppendUint16(nil, 0)
		data = binary.BigEndian.AppendUint16(data, uint16(cols))
		data = binary.BigEndian.AppendUint16(data, uint16(rows))
	default:
		return errors.New("invalid terminal input")
	}
	// An image can ignore its input. Bound the time a connection may
	// spend writing into the guest, including during revocation.
	if err := w.SetWriteDeadline(time.Now().Add(5 * time.Second)); err != nil {
		return err
	}
	_, err := w.Write(data)
	return err
}

func (p *terminal) receive(ctx context.Context, ws *websocket.Conn) error {
	ws.SetReadLimit(inputSize + 1024)
	for {
		kind, msg, err := ws.Read(ctx)
		if err != nil {
			return err
		}
		var req struct {
			Input string `json:"input"`
			Cols  int    `json:"cols"`
			Rows  int    `json:"rows"`
			Close bool   `json:"close"`
		}
		if kind != websocket.MessageText || json.Unmarshal(msg, &req) != nil {
			return errors.New("invalid terminal message")
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if req.Close {
			return p.stdin.Close()
		}
		if err := frame(p.stdin, []byte(req.Input), req.Cols, req.Rows); err != nil {
			return err
		}
	}
}

// Serve attaches an owner's web terminal. A transport disconnect only detaches.
// An explicit close ends the guest shell. Replacing a transport cancels the old one.
func (t *Terminals) Serve(ctx context.Context, id string, ws *websocket.Conn) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	p, err := t.open(id)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(t.life, cancel)
	defer stop()
	p.mu.Lock()
	if p.attached != nil {
		p.attached()
	}
	p.attached = cancel
	p.mu.Unlock()
	errch := make(chan error, 1)
	go func() { errch <- p.receive(ctx, ws) }()
	var pos int64
	for {
		buf, next := p.read(pos)
		if len(buf) > 0 {
			send, stop := context.WithTimeout(ctx, 10*time.Second)
			err := ws.Write(send, websocket.MessageBinary, buf)
			stop()
			if err != nil {
				return err
			}
			pos = next
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-errch:
			return err
		case <-p.notify:
		case <-p.done:
			buf, _ := p.read(pos)
			if len(buf) > 0 {
				return ws.Write(ctx, websocket.MessageBinary, buf)
			}
			return nil
		}
	}
}
