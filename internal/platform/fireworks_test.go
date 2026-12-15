package platform

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/urmzd/humagen-sdk/agent/provider/workload"
	sdktypes "github.com/urmzd/humagen-sdk/agent/types"
	"github.com/urmzd/humagen-sdk/orchestration/turn/native"
	"github.com/urmzd/humagen/pkg/credref"
	"github.com/urmzd/humagen/pkg/spec"
)

func TestFireworksWorkloadIdentity(t *testing.T) {
	const binding = "accounts/example/workloadIdentityBindings/inference"
	path := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(path, []byte("assertion"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OPENAI_API_KEY", "unrelated")
	t.Setenv("FIREWORKS_API_KEY", "unrelated")
	old := http.DefaultTransport
	defer func() { http.DefaultTransport = old }()
	exchanges, chats := 0, 0
	http.DefaultTransport = roundTrip(func(r *http.Request) (*http.Response, error) {
		defer r.Body.Close()
		resp := &http.Response{StatusCode: 200, Header: make(http.Header), Request: r}
		switch r.URL.String() {
		case spec.FireworksBaseURL + "/oauth/token":
			exchanges++
			if r.Method != "POST" || r.Header.Get("Authorization") != "" || r.FormValue("identity_provider_id") != binding || r.FormValue("subject_token") != "assertion" || r.FormValue("subject_token_type") != "urn:ietf:params:oauth:token-type:jwt" || r.FormValue("requested_ttl") != "300" {
				t.Error("incorrect exchange")
			}
			resp.Body = io.NopCloser(strings.NewReader(fmt.Sprintf(`{"access_token":"key%d","token_type":"Bearer","expires_in":299}`, exchanges)))
		case spec.FireworksBaseURL + "/chat/completions":
			chats++
			if r.Header.Get("Authorization") != fmt.Sprintf("Bearer key%d", exchanges) {
				t.Error("wrong bearer")
			}
			resp.Header.Set("Content-Type", "text/event-stream")
			resp.Body = io.NopCloser(strings.NewReader("data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"))
		default:
			return nil, fmt.Errorf("unexpected destination")
		}
		return resp, nil
	})
	b := spec.ModelDefaults(KindFireworks, spec.ModelBlock{WorkloadIdentity: &spec.WorkloadIdentity{Source: "file", TokenFile: path, IdentityProvider: binding}})
	if b.Key.Set() || spec.AudienceDefault(KindFireworks) != "https://api.fireworks.ai" {
		t.Fatal("invalid WIF defaults")
	}
	build := (*ModelFactories)(nil).DeclaredModel(KindFireworks, "fw", b, credref.Resolver{})
	for range 2 {
		p, err := build(nil)(native.Spec{Model: "glm-5p3-flash"})
		if err != nil {
			t.Fatal(err)
		}
		if err := askWithAToolErr(t, p); err != nil {
			t.Fatal(err)
		}
	}
	if exchanges != 1 || chats != 2 {
		t.Fatalf("%d exchanges, %d chats", exchanges, chats)
	}
	k := fireworksKeys{id: &workload.Identity{Source: workload.File(path), IdentityProvider: binding}, key: "stale", refresh: time.Now().Add(-time.Second)}
	if v, err := k.token(t.Context()); err != nil || v != "key2" {
		t.Fatalf("refresh failed: %v", err)
	}
}

func TestFireworksRejectsRedirectAndInvalidatesUnauthorizedKey(t *testing.T) {
	keys := &fireworksKeys{key: "cached", refresh: time.Now().Add(time.Minute)}
	calls := 0
	transport := fireworksTransport{keys: keys, next: roundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: http.StatusUnauthorized, Body: http.NoBody}, nil
	})}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "https://example.invalid/chat/completions", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := transport.RoundTrip(req); err == nil || calls != 0 {
		t.Fatal("accepted another host")
	}
	req, err = http.NewRequestWithContext(t.Context(), http.MethodPost, spec.FireworksBaseURL+"/chat/completions", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := transport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if keys.key != "" || calls != 1 {
		t.Fatal("kept a rejected key")
	}
}

func TestFireworksExchangeFailureKind(t *testing.T) {
	path := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(path, []byte("private-assertion"), 0600); err != nil {
		t.Fatal(err)
	}
	old := http.DefaultTransport
	defer func() { http.DefaultTransport = old }()
	for status, want := range map[int]sdktypes.ErrorKind{400: sdktypes.ErrorKindAuth, 429: sdktypes.ErrorKindRateLimit, 503: sdktypes.ErrorKindUnavailable} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			http.DefaultTransport = roundTrip(func(r *http.Request) (*http.Response, error) {
				defer r.Body.Close()
				if r.URL.String() != spec.FireworksBaseURL+"/oauth/token" {
					t.Error("sent chat after failed exchange")
				}
				return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("private-body")), Request: r}, nil
			})
			b := spec.ModelBlock{WorkloadIdentity: &spec.WorkloadIdentity{Source: "file", TokenFile: path, IdentityProvider: "accounts/example/workloadIdentityBindings/inference"}}
			build := (*ModelFactories)(nil).DeclaredModel(KindFireworks, "fw", b, credref.Resolver{})
			p, err := build(nil)(native.Spec{Model: "glm-5p3-flash"})
			if err != nil {
				t.Fatal(err)
			}
			err = askWithAToolErr(t, p)
			if err == nil || sdktypes.KindOf(err) != want || strings.Contains(err.Error(), "private-") {
				t.Fatalf("want %v, got %v (%v)", want, sdktypes.KindOf(err), err)
			}
		})
	}
}
