package dataguard

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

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
		{"oversize-body", "chat-redacted-v3", "application/json", strings.Repeat(" ", chatBodyLimit+1), "", 200, errUnavailable},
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
	for _, size := range []int{chatBodyLimit, chatBodyLimit + 1} {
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
		if size == chatBodyLimit {
			if !checked || !sent || err != nil {
				t.Fatalf("limit: checked=%v sent=%v err=%v", checked, sent, err)
			}
		} else if checked || sent || !run.IsNonRetryable(err) || !errors.Is(err, errDenied) || !strings.Contains(err.Error(), "chat request exceeds 65536 bytes") {
			t.Fatalf("over limit: checked=%v sent=%v err=%v", checked, sent, err)
		}
	}
}
