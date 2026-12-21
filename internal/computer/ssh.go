package computer

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"strings"
	"time"

	"github.com/urmzd/humagen-sdk/orchestration/isolation"
	"golang.org/x/crypto/ssh"
)

// HostKey is unique to this lease. It never enters the workload filesystem.
func (t *Terminals) HostKey() string {
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(t.key.PublicKey())))
}

// SSH accepts one shell on an already authenticated, owner-only WebSocket.
// There is no SSH listener. Session authorization and expiry are enforced
// by the same transport as Terminal. No forwarding, subsystems or env.
func (t *Terminals) SSH(ctx context.Context, conn net.Conn) error {
	defer func() { _ = conn.Close() }()
	select {
	case t.sshSlots <- struct{}{}:
		defer func() { <-t.sshSlots }()
	default:
		return errors.New("too many SSH connections")
	}
	if t.life.Err() != nil || ctx.Err() != nil || t.inst == nil {
		return errors.New("computer unavailable")
	}
	closeConn := func() { _ = conn.Close() }
	stopLife := context.AfterFunc(t.life, closeConn)
	defer stopLife()
	stopCtx := context.AfterFunc(ctx, closeConn)
	defer stopCtx()
	cfg := &ssh.ServerConfig{NoClientAuth: true, NoClientAuthCallback: func(c ssh.ConnMetadata) (*ssh.Permissions, error) {
		if c.User() != "humagen" {
			return nil, errors.New("unknown user")
		}
		return &ssh.Permissions{}, nil
	}}
	cfg.AddHostKey(t.key)
	if err := conn.SetDeadline(time.Now().Add(15 * time.Second)); err != nil {
		return err
	}
	server, channels, requests, err := ssh.NewServerConn(conn, cfg)
	if err != nil {
		return err
	}
	defer func() { _ = server.Close() }()
	if err := conn.SetDeadline(time.Time{}); err != nil {
		return err
	}
	go ssh.DiscardRequests(requests)
	for incoming := range channels {
		if incoming.ChannelType() != "session" {
			_ = incoming.Reject(ssh.Prohibited, "only an interactive session is allowed")
			continue
		}
		ch, req, err := incoming.Accept()
		if err != nil {
			return err
		}
		defer func() { _ = ch.Close() }()
		go func() {
			for extra := range channels {
				_ = extra.Reject(ssh.ResourceShortage, "one channel per connection")
			}
		}()
		return t.sshSession(ch, req)
	}
	return nil
}

type sshWindow struct{ Cols, Rows, Width, Height uint32 }

func (t *Terminals) sshSession(ch ssh.Channel, requests <-chan *ssh.Request) error {
	var cols, rows int
	for request := range requests {
		switch request.Type {
		case "pty-req":
			var input struct {
				Term                      string
				Cols, Rows, Width, Height uint32
				Modes                     string
			}
			if cols == 0 && ssh.Unmarshal(request.Payload, &input) == nil && size(int(input.Cols), int(input.Rows)) {
				cols, rows = int(input.Cols), int(input.Rows)
				if err := request.Reply(true, nil); err != nil {
					return err
				}
				continue
			}
		case "shell":
			if len(request.Payload) == 0 && cols > 0 {
				return t.runSSH(ch, requests, request, ptyCommand(cols, rows), "")
			}
		case "exec":
			var input struct{ Command string }
			if cols == 0 && ssh.Unmarshal(request.Payload, &input) == nil && len(input.Command) > 0 && len(input.Command) <= inputSize && !strings.ContainsRune(input.Command, 0) {
				return t.runSSH(ch, requests, request, ptyCommand(0, 0), input.Command)
			}
		}
		if err := request.Reply(false, nil); err != nil {
			return err
		}
	}
	return nil
}

func (t *Terminals) runSSH(ch ssh.Channel, requests <-chan *ssh.Request, start *ssh.Request, cmd isolation.Command, command string) error {
	pty := command == ""
	r, w, err := os.Pipe()
	if err != nil {
		return err
	}
	defer r.Close()
	defer w.Close()
	if err := start.Reply(true, nil); err != nil {
		return err
	}
	go func() {
		// Keep the SSH command out of the Docker CLI command line and logs.
		if !pty && frame(w, []byte(command), 0, 0) != nil {
			_ = w.Close()
			return
		}
		b := make([]byte, inputSize)
		for {
			n, err := ch.Read(b)
			if n > 0 && frame(w, b[:n], 0, 0) != nil {
				_ = w.Close()
				return
			}
			if err != nil {
				// SSH half-close ends stdin, not the command. Only a closed
				// channel (below) or a lost transport stops the guest job.
				if !pty && errors.Is(err, io.EOF) {
					_, _ = w.Write(make([]byte, 6))
				} else {
					_ = w.Close()
				}
				return
			}
		}
	}()
	go func() {
		for req := range requests {
			var win sshWindow
			ok := pty && req.Type == "window-change" && ssh.Unmarshal(req.Payload, &win) == nil && frame(w, nil, int(win.Cols), int(win.Rows)) == nil
			_ = req.Reply(ok, nil)
		}
		_ = w.Close()
	}()
	// Closing stdin on disconnect lets the PTY exit without cancelling
	// the Docker Exec, which would restart the entire workload.
	status, err := t.inst.Exec(t.life, cmd, isolation.Stdio{Stdin: r, Stdout: ch, Stderr: ch.Stderr()})
	if err != nil {
		status.Code = 255
	}
	_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{uint32(status.Code)}))
	return err
}
