package dataguard

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/urmzd/humagen-sdk/durable/run"

	"github.com/urmzd/humagen/internal/egressscope"
)

// ChatHTTPClient checks the final SDK request on each attempt. Redirects must
// never forward either the request or its provider credentials to another host.
func (c *Client) ChatHTTPClient(scope func(context.Context) egressscope.Scope, exchange *WorkloadExchange) *http.Client {
	return &http.Client{
		Transport:     chatTransport{guard: c, next: http.DefaultTransport, scope: scope, workload: exchange},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

type chatTransport struct {
	guard    *Client
	next     http.RoundTripper
	scope    func(context.Context) egressscope.Scope
	workload *WorkloadExchange
}

// unreadable is the error for a request in a form the guard cannot check,
// found here before it is asked.
func unreadable(detail string) *Refusal {
	r := refused(ReasonUnreadable)
	r.detail = detail
	return r
}

var (
	errNotChat  = unreadable("it is not a JSON model request sent over HTTPS")
	errNotJSON  = unreadable("it is not valid UTF-8 JSON")
	errNoScope  = &Refusal{Reason: ReasonScope}
	errNewScope = &Refusal{Reason: ReasonScope, detail: "the run's project changed while the guard was deciding"}
)

func (t chatTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if t.scope == nil || r.Body == nil {
		return nil, errNotChat
	}
	defer r.Body.Close()
	u := r.URL
	content, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || content != "application/json" || r.Header.Get("Content-Encoding") != "" || r.Method != http.MethodPost || u.Scheme != "https" || u.Host == "" || (r.Host != "" && r.Host != u.Host) || u.User != nil || u.Fragment != "" || u.Opaque != "" || u.RawPath != "" || u.ForceQuery {
		return nil, errNotChat
	}
	streamQuery := u.RawQuery == "alt=sse" && strings.HasSuffix(u.Path, ":streamGenerateContent")
	if u.RawQuery != "" && !streamQuery {
		return nil, errNotChat
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, MaxBytes+1))
	if len(body) > MaxBytes {
		// Keep the refusal fail-closed but distinguish size from a policy
		// match. The whole size is read only to say it: counting cannot
		// send anything.
		rest, _ := io.Copy(io.Discard, r.Body)
		return nil, run.NonRetryable(&Refusal{Reason: ReasonSize, Size: len(body) + int(rest), Destination: u.Host})
	}
	if err != nil || !validChatBody(body) {
		return nil, errNotJSON
	}
	if tokenExchangePath(u) {
		return t.workload.exchange(r, body, t.next)
	}
	// Keep the wire document as a string: the guard detects duplicate fields
	// and parses exactly the bytes the vendor will receive, including escapes.
	scope := t.scope(r.Context())
	if scope.Tenant == "" || scope.Project == "" {
		return nil, errNoScope
	}
	raw, err := json.Marshal(struct {
		Scope       egressscope.Scope `json:"scope"`
		Destination string            `json:"destination"`
		Document    string            `json:"document"`
	}{scope, u.Scheme + "://" + u.Host + u.Path, string(body)})
	if err != nil {
		return nil, refused(ReasonUnavailable)
	}
	original := body
	body, err = t.guard.approveChat(r.Context(), raw, body)
	if err != nil {
		return nil, fieldsRefusal(withDestination(err, u.Host), u.Path, original)
	}
	if t.scope(r.Context()) != scope {
		return nil, errNewScope
	}
	send := r.Clone(r.Context())
	send.Body = io.NopCloser(bytes.NewReader(body))
	send.GetBody = nil
	send.ContentLength = int64(len(body))
	send.Header.Del("Content-Length")
	return t.next.RoundTrip(send)
}

func validChatBody(body []byte) bool {
	return len(body) <= MaxBytes && bytes.HasPrefix(bytes.TrimSpace(body), []byte("{")) && utf8.Valid(body) && json.Valid(body)
}

func (c *Client) approveChat(ctx context.Context, raw, original []byte) ([]byte, error) {
	resp, err := c.decisionResponse(ctx, "/v3/chat", raw)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	decision := resp.Header.Get("Humagen-Guard-Decision")
	switch {
	case resp.StatusCode == http.StatusNotFound && decision == "":
		// An older guard can approve the unmodified bytes with its original policy.
		_ = resp.Body.Close()
		if err := c.decide(ctx, "/v2/chat", "chat-allow-v2", raw); err != nil {
			return nil, err
		}
		return original, nil
	case resp.StatusCode == http.StatusNoContent && decision == "chat-allow-v3":
		return original, nil
	case resp.StatusCode == http.StatusOK && decision == "chat-redacted-v3":
		if resp.Header.Get("Content-Type") != "application/json" || resp.ContentLength > MaxBytes {
			return nil, unverified(0)
		}
		replacement, err := io.ReadAll(io.LimitReader(resp.Body, MaxBytes+1))
		if err != nil || !validChatBody(replacement) {
			return nil, unverified(0)
		}
		return replacement, nil
	default:
		return nil, unverified(resp.StatusCode)
	}
}

// fieldsRefusal is err said as a refusal for too many text fields, when the
// guard could not read a request that has more than it reads (MaxFields).
// The guard gives no reason, and applies the limit only where it runs its
// model: a project that inspects secrets alone is read at any count, so the
// count decides only once the guard has refused.
func fieldsRefusal(err error, path string, body []byte) error {
	var r *Refusal
	if !errors.As(err, &r) || r.Reason != ReasonUnreadable {
		return err
	}
	if n, messages := chatFieldParts(path, body); n > MaxFields {
		return run.NonRetryable(&Refusal{Reason: ReasonFields, Fields: n, MessageFields: messages, Destination: r.Destination})
	}
	return err
}
