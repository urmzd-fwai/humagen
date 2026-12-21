// Command humagen-ssh connects an owner's local terminal to a live computer.
package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/urmzd/humagen/pkg/client"
	"golang.org/x/crypto/ssh"
	"golang.org/x/term"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		var exit *ssh.ExitError
		if errors.As(err, &exit) {
			os.Exit(exit.ExitStatus())
		}
		fmt.Fprintln(os.Stderr, "humagen-ssh:", err)
		os.Exit(1)
	}
}

var validID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,128}$`)

func endpoint(base, session, id string) (string, string, error) {
	if !validID.MatchString(session) || !validID.MatchString(id) {
		return "", "", errors.New("invalid session or computer ID")
	}
	c, err := client.New(base, "")
	if err != nil {
		return "", "", err
	}
	addr, err := url.Parse(c.Console(false))
	if err != nil {
		return "", "", err
	}
	origin := addr.Scheme + "://" + addr.Host
	addr.Scheme = "ws" + strings.TrimPrefix(addr.Scheme, "http")
	addr.Path += "api/v1/sessions/" + session + "/computers/" + id + "/connect"
	addr.RawQuery = "kind=ssh&tab=ssh"
	return addr.String(), origin, nil
}

func credentials(origin string) (http.Header, error) {
	headers := make(http.Header)
	headers.Set("Origin", origin)
	token := os.Getenv("HUMAGEN_TOKEN")
	if path := os.Getenv("HUMAGEN_COOKIE_FILE"); path != "" {
		if token != "" {
			return nil, errors.New("choose one of HUMAGEN_TOKEN and HUMAGEN_COOKIE_FILE")
		}
		f, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 16384 {
			return nil, errors.New("cookie file must be a private regular file of at most 16 KiB")
		}
		raw, err := io.ReadAll(io.LimitReader(f, 16385))
		cookie := strings.TrimSpace(string(raw))
		if err != nil || len(raw) > 16384 || cookie == "" || strings.ContainsAny(cookie, "\r\n") {
			return nil, errors.New("invalid cookie file")
		}
		headers.Set("Cookie", cookie)
	} else if token != "" {
		headers.Set("Authorization", "Bearer "+token)
	}
	return headers, nil
}

func run(args []string) error {
	if len(args) < 3 || len(args) > 4 {
		return errors.New("usage: humagen-ssh SESSION COMPUTER HOST_KEY [COMMAND]")
	}
	target, origin, err := endpoint(os.Getenv("HUMAGEN_URL"), args[0], args[1])
	if err != nil {
		return err
	}
	wire, err := base64.StdEncoding.DecodeString(args[2])
	if err != nil {
		return errors.New("invalid host key")
	}
	host, err := ssh.ParsePublicKey(wire)
	if err != nil || host.Type() != ssh.KeyAlgoED25519 {
		return errors.New("expected Ed25519 host key")
	}
	header, err := credentials(origin)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dial, stop := context.WithTimeout(ctx, 15*time.Second)
	ws, resp, err := websocket.Dial(dial, target, &websocket.DialOptions{HTTPHeader: header, HTTPClient: &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}})
	stop()
	if err != nil {
		if resp != nil {
			return fmt.Errorf("computer connection refused (HTTP %d)", resp.StatusCode)
		}
		return errors.New("computer connection failed, check HUMAGEN_URL and TLS")
	}
	conn := websocket.NetConn(ctx, ws, websocket.MessageBinary)
	defer func() { _ = conn.Close() }()
	if err := conn.SetDeadline(time.Now().Add(15 * time.Second)); err != nil {
		return err
	}
	raw, ch, req, err := ssh.NewClientConn(conn, args[1]+":22", &ssh.ClientConfig{
		User: "humagen", HostKeyCallback: ssh.FixedHostKey(host),
	})
	if err != nil {
		return err
	}
	client := ssh.NewClient(raw, ch, req)
	defer func() { _ = client.Close() }()
	if err := conn.SetDeadline(time.Time{}); err != nil {
		return err
	}
	sess, err := client.NewSession()
	if err != nil {
		return err
	}
	defer func() { _ = sess.Close() }()
	sess.Stdin, sess.Stdout, sess.Stderr = os.Stdin, os.Stdout, os.Stderr
	if len(args) == 4 {
		return sess.Run(args[3])
	}
	fd := int(os.Stdin.Fd())
	cols, rows, err := term.GetSize(fd)
	if err != nil {
		return errors.New("interactive shell requires a terminal")
	}
	if err := sess.RequestPty("xterm-256color", rows, cols, ssh.TerminalModes{}); err != nil {
		return err
	}
	state, err := term.MakeRaw(fd)
	if err != nil {
		return err
	}
	defer func() { _ = term.Restore(fd, state) }()
	if err := sess.Shell(); err != nil {
		return err
	}
	go followSize(ctx, sess, fd, cols, rows)
	return sess.Wait()
}

func followSize(ctx context.Context, sess *ssh.Session, fd, cols, rows int) {
	tick := time.NewTicker(300 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			w, h, err := term.GetSize(fd)
			if err == nil && w > 0 && h > 0 && (w != cols || h != rows) {
				if sess.WindowChange(h, w) != nil {
					return
				}
				cols, rows = w, h
			}
		}
	}
}
