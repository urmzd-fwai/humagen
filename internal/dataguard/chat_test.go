package dataguard

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	sdktypes "github.com/urmzd/humagen-sdk/agent/types"
	"github.com/urmzd/humagen-sdk/durable/run"

	"github.com/urmzd/humagen/internal/egressscope"
)

func TestChatDispatchUsesOnlyTheApprovedDocument(t *testing.T) {
	const original = `{"input":"a synthetic private record"}`
	const replacement = `{"input":"…"}`
	for _, tc := range []struct {
		name, decision, contentType, response, sent string
		status                                      int
		wantErr                                     error
	}{
		{"public", "chat-allow-v3", "", "", original, 204, nil},
		{"redacted", "chat-redacted-v3", "application/json", replacement, replacement, 200, nil},
		{"legacy", "", "", "", original, 404, nil},
		{"denied", "", "", "", "", 403, errDenied},
		{"wrong-approval", "chat-allow-v3", "application/json", replacement, "", 200, errUnavailable},
		{"wrong-content-type", "chat-redacted-v3", "text/plain", replacement, "", 200, errUnavailable},
		{"invalid-body", "chat-redacted-v3", "application/json", `"scalar"`, "", 200, errUnavailable},
		{"oversize-body", "chat-redacted-v3", "application/json", strings.Repeat(" ", MaxBytes+1), "", 200, errUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			guard := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/v2/chat" {
					if tc.name != "legacy" {
						t.Error("unexpected legacy decision request")
					}
					w.Header().Set("Humagen-Guard-Decision", "chat-allow-v2")
					w.WriteHeader(204)
					return
				}
				w.Header().Set("Humagen-Guard-Decision", tc.decision)
				w.Header().Set("Content-Type", tc.contentType)
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.response)
			}))
			defer guard.Close()
			var sent string
			transport := chatTransport{
				guard: &Client{client: guard.Client(), endpoint: guard.URL},
				scope: func(context.Context) egressscope.Scope { return egressscope.Scope{Tenant: "a", Project: "p"} },
				next: exchangeTransport(func(r *http.Request) (*http.Response, error) {
					body, err := io.ReadAll(r.Body)
					if err != nil || int64(len(body)) != r.ContentLength || r.Header.Get("Content-Length") != "" {
						t.Error("provider request has inconsistent byte length")
					}
					sent = string(body)
					return &http.Response{StatusCode: 200, Body: http.NoBody}, nil
				}),
			}
			req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "https://example.invalid/v1/responses", strings.NewReader(original))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Content-Length", strconv.Itoa(len(original)))
			resp, err := transport.RoundTrip(req)
			if resp != nil {
				resp.Body.Close()
			}
			if !errors.Is(err, tc.wantErr) || sent != tc.sent {
				t.Fatalf("dispatch error=%v, approved document sent=%v", err, sent == tc.sent)
			}
		})
	}
}

func TestChatSizeBoundary(t *testing.T) {
	for _, size := range []int{MaxBytes, MaxBytes + 1} {
		checked, sent := false, false
		transport := chatTransport{
			guard: &Client{endpoint: "https://guard.invalid", client: &http.Client{Transport: exchangeTransport(func(*http.Request) (*http.Response, error) {
				checked = true
				h := http.Header{}
				h.Set("Humagen-Guard-Decision", "chat-allow-v3")
				return &http.Response{StatusCode: http.StatusNoContent, Header: h, Body: http.NoBody}, nil
			})}},
			scope: func(context.Context) egressscope.Scope { return egressscope.Scope{Tenant: "a", Project: "p"} },
			next: exchangeTransport(func(*http.Request) (*http.Response, error) {
				sent = true
				return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
			}),
		}
		const shell = `{"input":""}`
		body := strings.Replace(shell, `""`, `"`+strings.Repeat("x", size-len(shell))+`"`, 1)
		r, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "https://example.invalid/v1/messages", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("Content-Type", "application/json")
		resp, err := transport.RoundTrip(r)
		if resp != nil {
			resp.Body.Close()
		}
		if size == MaxBytes {
			if !checked || !sent || err != nil {
				t.Fatalf("limit: checked=%v sent=%v err=%v", checked, sent, err)
			}
		} else if checked || sent || !run.IsNonRetryable(err) || !errors.Is(err, errDenied) || !strings.Contains(err.Error(), "chat request exceeds 65536 bytes") {
			t.Fatalf("over limit: checked=%v sent=%v err=%v", checked, sent, err)
		}
	}
}

func TestChatRefusalsSayWhy(t *testing.T) {
	const private = `{"input":"a synthetic private record"}`
	slow := make(chan struct{})
	t.Cleanup(func() { close(slow) })
	// Each case is a project, which the guard reads from the request.
	guard := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Scope egressscope.Scope `json:"scope"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		switch in.Scope.Project {
		case "policy":
			w.WriteHeader(http.StatusForbidden)
		case "unreadable":
			w.WriteHeader(http.StatusBadRequest)
		case "too-large":
			w.WriteHeader(http.StatusRequestEntityTooLarge)
		case "failed":
			w.WriteHeader(http.StatusServiceUnavailable)
		case "unverified":
			w.Header().Set("Humagen-Guard-Decision", "allow-v2")
			w.WriteHeader(http.StatusNoContent)
		case "slow":
			select {
			case <-slow:
			case <-r.Context().Done():
			}
		}
	}))
	defer guard.Close()
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	for _, tc := range []struct {
		name, project, endpoint string
		want                    error
		why                     string
	}{
		{"policy", "policy", guard.URL, errDenied, "data guard: request withheld by policy: the guard's policy refused the request to example.invalid: the project's policy does not list this model, or the request holds a secret"},
		{"unreadable", "unreadable", guard.URL, errDenied, "data guard: request withheld by policy: the guard could not read the request to example.invalid: it refuses images, documents, audio and files, encoded data such as long base64 text, more than 1024 separate text fields"},
		{"too-large", "too-large", guard.URL, errDenied, "data guard: request withheld by policy: the guard refused the request to example.invalid as larger than it inspects at once"},
		{"no-project", "", guard.URL, errDenied, "data guard: request withheld by policy: the run has no project for the guard to check its request against"},
		{"failed", "failed", guard.URL, errUnavailable, "data guard: no verified decision: the guard failed while inspecting the request"},
		{"unverified", "unverified", guard.URL, errUnavailable, "data guard: no verified decision: the guard's answer could not be verified"},
		{"slow", "slow", guard.URL, errUnavailable, "data guard: no verified decision: the guard did not answer within 50ms; a large request takes longer to inspect"},
		{"unreachable", "p", closed.URL, errUnavailable, "data guard: no verified decision: the guard could not be reached"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := guard.Client()
			chat := *client
			chat.Timeout = 50 * time.Millisecond
			transport := chatTransport{
				guard: &Client{client: client, chat: &chat, endpoint: tc.endpoint},
				scope: func(context.Context) egressscope.Scope { return egressscope.Scope{Tenant: "a", Project: tc.project} },
				next: exchangeTransport(func(*http.Request) (*http.Response, error) {
					t.Error("a refused request reached the provider")
					return nil, errors.New("sent")
				}),
			}
			req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "https://example.invalid/v1/messages", strings.NewReader(private))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Content-Type", "application/json")
			_, err = transport.RoundTrip(req)
			if !errors.Is(err, tc.want) || err == nil || !strings.HasPrefix(err.Error(), tc.why) {
				t.Fatalf("err = %v\nwant it to start %q", err, tc.why)
			}
			if strings.Contains(err.Error(), "synthetic private record") {
				t.Fatal("the refusal quotes the request")
			}
			// The SDK must not read the reason as a full context window or
			// a provider's filter, nor as a network fault worth a retry.
			if kind, ok := sdktypes.ClassifyErrorMessage(err.Error()); ok {
				t.Fatalf("the SDK reads %q as %s", err, kind)
			}
			if _, ok := sdktypes.ClassifyTransportError(err); ok {
				t.Fatalf("the SDK reads %q as a transient network fault", err)
			}
		})
	}
}
