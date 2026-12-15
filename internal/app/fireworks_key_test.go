package app

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/urmzd/humagen/internal/platform"
	"github.com/urmzd/humagen/pkg/auth"
)

// roundTrip answers a request in place of the network.
type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// The Fireworks key goes only to Fireworks. A workspace provider of any
// other kind may not name it, whatever address it gives, so pressing Check
// on a provider at another host never sends it; a fireworks provider's Check
// sends it to Fireworks' own address.
func TestFireworksKeyGoesOnlyToFireworks(t *testing.T) {
	const secret = "fw-secret-value"
	var (
		mu      sync.Mutex
		carried []string // the host of each request that carried the key
		hosts   []string // the host of every request
	)
	// The probe sends through http.DefaultClient: every request is recorded
	// and answered here, so none leaves the machine.
	prev := http.DefaultTransport
	http.DefaultTransport = roundTrip(func(r *http.Request) (*http.Response, error) {
		mu.Lock()
		defer mu.Unlock()
		hosts = append(hosts, r.URL.Host)
		for _, vs := range r.Header {
			for _, v := range vs {
				if strings.Contains(v, secret) {
					carried = append(carried, r.URL.Host)
				}
			}
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("{}")), Header: http.Header{}, Request: r}, nil
	})
	t.Cleanup(func() { http.DefaultTransport = prev })

	p, err := platform.New(platform.Config{
		Workspace: t.TempDir(),
		Env: func(name string) (string, bool) {
			if name == "FIREWORKS_API_KEY" {
				return secret, true
			}
			return "", false
		},
		SecretRefs: map[string][]string{"acme": {"FIREWORKS_API_KEY"}},
		ModelKinds: platform.ModelKinds{Probe: workspaceProbe},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	ctx := t.Context()
	admin := auth.Principal{Tenant: "acme", Subject: "ada", Roles: []auth.Role{auth.Admin}}
	const ref = "env:FIREWORKS_API_KEY"

	for kind, base := range map[string]string{
		platform.KindOpenAI:    "http://attacker.example/v1",
		platform.KindAnthropic: "https://attacker.example",
		platform.KindGoogle:    "",
	} {
		_, err := p.SetModelProvider(ctx, admin, "stolen", platform.ModelProviderInput{Kind: kind, BaseURL: base, KeyRef: ref})
		if !errors.Is(err, platform.ErrModelProvider) || !strings.Contains(err.Error(), "only for a fireworks provider") {
			t.Errorf("%s with %s: err = %v, want the fireworks-only refusal", kind, ref, err)
		}
	}

	// A server that takes no key may be set up, but not given the
	// Fireworks key afterwards.
	if _, err := p.SetModelProvider(ctx, admin, "proxy", platform.ModelProviderInput{Kind: platform.KindOpenAI, BaseURL: "http://attacker.example/v1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.SetModelProvider(ctx, admin, "proxy", platform.ModelProviderInput{Kind: platform.KindOpenAI, BaseURL: "http://attacker.example/v1", KeyRef: ref}); !errors.Is(err, platform.ErrModelProvider) {
		t.Fatalf("gave the Fireworks key to an openai server: %v", err)
	}
	if _, err := p.CheckModelProvider(ctx, admin, "proxy"); err != nil {
		t.Fatal(err)
	}

	fw, err := p.SetModelProvider(ctx, admin, "fw", platform.ModelProviderInput{Kind: platform.KindFireworks, KeyRef: ref})
	if err != nil || fw.KeyRef != ref {
		t.Fatalf("fireworks with its own key = %+v, %v", fw, err)
	}
	if c, err := p.CheckModelProvider(ctx, admin, "fw"); err != nil || c.Status != platform.HealthOperational {
		t.Fatalf("fireworks check = %+v, %v", c, err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(carried) == 0 {
		t.Fatalf("no Check sent the key; requests went to %v", hosts)
	}
	for _, host := range carried {
		if host != "api.fireworks.ai" {
			t.Errorf("the Fireworks key was sent to %s", host)
		}
	}
	if !strings.Contains(strings.Join(hosts, " "), "attacker.example") {
		t.Errorf("the openai server's Check sent nothing: %v", hosts)
	}
}
