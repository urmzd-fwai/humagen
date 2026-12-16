// Package dataguard obtains a local deployment's decision before model egress.
package dataguard

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/urmzd/humagen/internal/egressscope"
	"github.com/urmzd/humagen/pkg/dense"
)

type EmbeddingTarget interface {
	dense.Embedder
	Destination() string
	EmbedChecked(ctx context.Context, texts []string, check func() error) ([][]float32, error)
}

// Embedding binds a target to the deployment guard for every outbound batch.
type Embedding struct {
	target EmbeddingTarget
	guard  *Client
}

// Client authenticates the deployment guard and requires an explicit decision.
type Client struct {
	client   *http.Client
	chat     *http.Client
	endpoint string
}

var errDenied = errors.New("data guard: request withheld by policy")
var errUnavailable = errors.New("data guard: no verified decision")

// DefaultMaxConns is how many connections one Client holds to the guard at
// once when the deployment sets no other (data_guard.max_conns).
const DefaultMaxConns = 4

// MaxConns bounds what a deployment may set.
const MaxConns = 1024

// ClientOption configures a Client.
type ClientOption func(*clientConfig)

type clientConfig struct{ maxConns int }

// WithMaxConns sets how many connections the Client holds to the guard at
// once; a request past it waits for one. Zero is DefaultMaxConns.
func WithMaxConns(n int) ClientOption {
	return func(c *clientConfig) {
		if n > 0 {
			c.maxConns = min(n, MaxConns)
		}
	}
}

// ProtectEmbedding trusts only the guard CA in the workload's dedicated TLS
// secret. The guard authenticates the workload certificate in return.
func ProtectEmbedding(target EmbeddingTarget, endpoint, certificateDir string, opts ...ClientOption) (*Embedding, error) {
	destination := target.Destination()
	if destination != "local:hashing" {
		dest, err := url.Parse(destination)
		if err != nil || dest.Scheme != "https" || dest.Host == "" || dest.User != nil || dest.Fragment != "" || dest.RawQuery != "" || dest.ForceQuery {
			return nil, errors.New("data guard: embedding requires a fixed HTTPS destination")
		}
	}
	client, err := NewClient(endpoint, certificateDir, opts...)
	if err != nil {
		return nil, err
	}
	return &Embedding{target, client}, nil
}

// NewClient returns a client of the guard at endpoint, authenticated with
// the workload identity in certificateDir.
func NewClient(endpoint, certificateDir string, opts ...ClientOption) (*Client, error) {
	cc := clientConfig{maxConns: DefaultMaxConns}
	for _, o := range opts {
		o(&cc)
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || (u.Path != "" && u.Path != "/") || certificateDir == "" {
		return nil, errors.New("data guard: configure an HTTPS origin and client TLS directory")
	}
	cert, err := tls.LoadX509KeyPair(certificateDir+"/tls.crt", certificateDir+"/tls.key")
	if err != nil {
		return nil, errors.New("data guard: invalid client identity")
	}
	ca, err := os.ReadFile(certificateDir + "/ca.crt")
	roots := x509.NewCertPool()
	if err != nil || !roots.AppendCertsFromPEM(ca) {
		return nil, errors.New("data guard: invalid trust root")
	}
	// Idle connections are kept up to the limit, so a client raised past
	// the default does not open and close a TLS session per request.
	tr := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: roots, Certificates: []tls.Certificate{cert}},
		MaxConnsPerHost: cc.maxConns, MaxIdleConnsPerHost: cc.maxConns, IdleConnTimeout: time.Minute}
	client := &http.Client{Transport: tr, Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	chat := *client
	chat.Timeout = 90 * time.Second
	return &Client{client: client, chat: &chat, endpoint: strings.TrimSuffix(u.String(), "/")}, nil
}

// Configured reports whether the guard has an authenticated transport and endpoint.
func (c *Client) Configured() bool { return c != nil && c.client != nil && c.endpoint != "" }

// Configured reports whether construction established a target and a guard.
func (e *Embedding) Configured() bool { return e != nil && e.target != nil && e.guard.Configured() }

func (e *Embedding) Model() string   { return "guard-v2/" + e.target.Model() }
func (e *Embedding) Dimensions() int { return e.target.Dimensions() }
func (e *Embedding) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	if len(texts) == 0 {
		return nil, ctx.Err()
	}
	if len(texts) > 64 {
		return nil, dense.ErrWithheld
	}
	batch := slices.Clone(texts)
	bytesLeft := MaxBytes
	for _, text := range batch {
		if len(text) > bytesLeft || !utf8.ValidString(text) {
			return nil, dense.ErrWithheld
		}
		bytesLeft -= len(text)
	}
	scope := egressscope.For(ctx)
	if scope.Tenant == "" {
		return nil, dense.ErrWithheld
	}
	raw, err := json.Marshal(struct {
		Scope       egressscope.Scope `json:"scope"`
		Destination string            `json:"destination"`
		Texts       []string          `json:"texts"`
	}{scope, e.target.Destination(), batch})
	if err != nil {
		return nil, errUnavailable
	}
	// Recheck the whole input before each wire batch. A rule can depend on
	// texts split between requests, and the policy can change between them.
	return e.target.EmbedChecked(ctx, batch, func() error {
		if egressscope.For(ctx) != scope {
			return dense.ErrWithheld
		}
		if err := e.guard.decide(ctx, "/v2/check", "allow-v2", raw); err != nil {
			if errors.Is(err, errDenied) {
				return dense.ErrWithheld
			}
			return err
		}
		if egressscope.For(ctx) != scope {
			return dense.ErrWithheld
		}
		return nil
	})
}

func (e *Client) decide(ctx context.Context, path, decision string, raw []byte) error {
	resp, err := e.decisionResponse(ctx, path, raw)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent || resp.Header.Get("Humagen-Guard-Decision") != decision {
		return unverified(resp.StatusCode)
	}
	return nil
}

// unverified is the error for a guard answer that is not a decision: a
// failure while it inspected (a 5xx), or an answer this client does not
// accept.
func unverified(status int) error {
	r := refused(ReasonUnavailable)
	r.detail = "the guard's answer could not be verified"
	if status >= 500 {
		r.detail = "the guard failed while inspecting the request"
	}
	return r
}

func (e *Client) decisionResponse(ctx context.Context, path string, raw []byte) (*http.Response, error) {
	client := e.client
	if (path == "/v2/chat" || path == "/v3/chat") && e.chat != nil {
		client = e.chat
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.endpoint+path, bytes.NewReader(raw))
	if err != nil {
		return nil, refused(ReasonUnavailable)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		// The cause is not kept: a transport error can quote the address
		// and the request, and the guard's answer is all that matters.
		var timeout net.Error
		if errors.As(err, &timeout) && timeout.Timeout() {
			return nil, &Refusal{Reason: ReasonTimeout, Wait: client.Timeout}
		}
		return nil, refused(ReasonUnavailable)
	}
	// The guard gives no reason with a refusal, so its status is the reason:
	// 403 is its policy, 400 a request it cannot read, 413 one too large.
	var reason Reason
	switch resp.StatusCode {
	case http.StatusForbidden:
		reason = ReasonPolicy
	case http.StatusBadRequest:
		reason = ReasonUnreadable
	case http.StatusRequestEntityTooLarge:
		reason = ReasonSize
	default:
		return resp, nil
	}
	_ = resp.Body.Close()
	return nil, refused(reason)
}
