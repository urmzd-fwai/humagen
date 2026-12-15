package platform

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	openaiapi "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/urmzd/humagen-sdk/agent/provider/catalog"
	"github.com/urmzd/humagen-sdk/agent/provider/openai"
	"github.com/urmzd/humagen-sdk/agent/provider/workload"
	sdktypes "github.com/urmzd/humagen-sdk/agent/types"
	"github.com/urmzd/humagen/pkg/spec"
)

// fireworksModel uses short IDs for catalog lookup and full resource names
// on the wire. Custom deployment IDs pass through unchanged.
func fireworksModel(id sdktypes.ModelID, effort string) (sdktypes.ModelID, []openai.Option) {
	opts := []openai.Option{
		openai.WithProviderName(KindFireworks),
		openai.WithBaseURL(spec.FireworksBaseURL),
		openai.WithRequestOptions(option.WithHeaderDel("OpenAI-Organization"), option.WithHeaderDel("OpenAI-Project")),
	}
	const prefix = "accounts/fireworks/models/"
	model := string(id)
	if len(model) >= len(prefix) && strings.EqualFold(model[:len(prefix)], prefix) {
		model = model[len(prefix):]
	}
	if model != "" && !strings.ContainsAny(model, "/#") {
		model = strings.ToLower(model)
		id = sdktypes.ModelID(model)
		opts = append(opts, openai.WithRequestOptions(option.WithJSONSet("model", prefix+model)))
	}
	if caps, ok := catalog.Lookup(KindFireworks, string(id)); ok && effort != "" &&
		caps.Supports(sdktypes.CapReasoningEffort) && slices.Contains(caps.ReasoningEfforts, effort) {
		opts = append(opts, openai.WithReasoningEffort(effort))
	}
	return id, opts
}

// One cache per declared identity, shared by all turns. Only the fixed
// exchange below receives the assertion. Chat still uses the guarded transport.
type fireworksKeys struct {
	id      *workload.Identity
	mu      sync.Mutex
	key     string
	refresh time.Time
}

type fireworksTransport struct {
	keys *fireworksKeys
	next http.RoundTripper
}

func fireworksClient(id *workload.Identity, guarded *http.Client) *http.Client {
	keys := id.Shared(KindFireworks, func() any { return &fireworksKeys{id: id} }).(*fireworksKeys)
	next := http.DefaultTransport
	if guarded != nil {
		next = guarded.Transport
	}
	return &http.Client{Transport: fireworksTransport{keys, next}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func (t fireworksTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method != http.MethodPost || r.URL.String() != spec.FireworksBaseURL+"/chat/completions" || (r.Host != "" && r.Host != r.URL.Host) {
		if r.Body != nil {
			_ = r.Body.Close()
		}
		return nil, errors.New("fireworks: unexpected inference destination")
	}
	key, err := t.keys.token(r.Context())
	if err != nil {
		if r.Body != nil {
			_ = r.Body.Close()
		}
		if r.Context().Err() != nil {
			return nil, r.Context().Err()
		}
		// The chat adapter classifies HTTP errors by status. Its native
		// federation path is OpenAI-only. Never attach the assertion,
		// exchange request or response body to an inference error.
		var status int
		switch sdktypes.KindOf(err) {
		case sdktypes.ErrorKindAuth:
			status = http.StatusUnauthorized
		case sdktypes.ErrorKindRateLimit:
			status = http.StatusTooManyRequests
		case sdktypes.ErrorKindUnavailable:
			status = http.StatusServiceUnavailable
		default:
			return nil, errors.New("fireworks: workload identity failed")
		}
		return nil, &openaiapi.Error{StatusCode: status, Message: "Fireworks workload identity failed"}
	}
	req := r.Clone(r.Context())
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := t.next.RoundTrip(req)
	if resp != nil && resp.StatusCode == http.StatusUnauthorized {
		t.keys.mu.Lock()
		if t.keys.key == key {
			t.keys.key = ""
		}
		t.keys.mu.Unlock()
	}
	return resp, err
}

func (k *fireworksKeys) token(ctx context.Context) (string, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	now := time.Now()
	if k.key != "" && now.Before(k.refresh) {
		return k.key, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	assertion, err := k.id.Source.Token(ctx)
	if err != nil {
		return "", err
	}
	if assertion == "" || len(assertion) > 16384 {
		return "", errors.New("fireworks: invalid workload token")
	}
	form := url.Values{
		"grant_type":           {"urn:ietf:params:oauth:grant-type:token-exchange"},
		"subject_token_type":   {"urn:ietf:params:oauth:token-type:jwt"},
		"subject_token":        {assertion},
		"identity_provider_id": {k.id.IdentityProvider},
		"requested_ttl":        {"300"},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, spec.FireworksBaseURL+"/oauth/token", strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	// RoundTrip never follows redirects. No caller headers or body are forwarded.
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		return "", &workload.Error{Kind: sdktypes.ErrorKindUnavailable, Err: errors.New("fireworks: token exchange unavailable")}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", &workload.Error{Kind: workload.StatusKind(resp.StatusCode, true), Status: resp.StatusCode, Err: errors.New("fireworks: token exchange failed")}
	}
	var result struct {
		Token string `json:"access_token"`
		TTL   int    `json:"expires_in"`
		Type  string `json:"token_type"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 16384)).Decode(&result) != nil || result.Token == "" || !strings.EqualFold(result.Type, "Bearer") || result.TTL <= 0 || result.TTL > 300 {
		return "", errors.New("fireworks: invalid token exchange response")
	}
	k.key = result.Token
	k.refresh = now.Add(time.Duration(result.TTL) * time.Second / 2)
	return k.key, nil
}
