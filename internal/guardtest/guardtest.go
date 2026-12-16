// Package guardtest is a fake data guard and a fake Anthropic API, for tests
// that send model requests through the real guarded chat transport
// (dataguard.Client.ChatHTTPClient). The guard approves every request it is
// asked about and records it; the API answers each request in turn.
package guardtest

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/urmzd/humagen/internal/dataguard"
	"github.com/urmzd/humagen/internal/egressscope"
	"github.com/urmzd/humagen/pkg/credref"
	"github.com/urmzd/humagen/pkg/spec"
)

// Decision is one request the guard was asked to decide.
type Decision struct {
	Scope       egressscope.Scope
	Destination string
	Bytes       int
	Model       string
	// Document is the request the provider would be sent. String leaves
	// it out.
	Document string
}

func (d Decision) String() string {
	return fmt.Sprintf("{Scope:%+v Destination:%s Bytes:%d Model:%s}", d.Scope, d.Destination, d.Bytes, d.Model)
}

// Models is a guard and an Anthropic API, and what each was sent.
type Models struct {
	// Guard is a client of the fake guard, over mutual TLS.
	Guard *dataguard.Client

	mu        sync.Mutex
	api       string
	scopes    []egressscope.Scope
	decisions []Decision
	sent      []int
	bodies    []string
	script    []string
	// counted is true when the guard refuses a request with more text
	// fields than it reads, as it does for a project it inspects with its
	// model, and refused counts the requests it refused so.
	counted bool
	refused int
}

// CountFields has the guard refuse a request with more than
// dataguard.MaxFields text fields, as the guard does for a project it inspects with its model.
// Without it the guard reads any count, as for a project inspected for
// secrets alone.
func (m *Models) CountFields() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.counted = true
}

// Refused is how many requests the guard refused for their text fields.
func (m *Models) Refused() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.refused
}

// Start starts the guard and the API for the length of the test, and points
// http.DefaultTransport, which the chat transport sends through, at the API.
func Start(t testing.TB) *Models {
	t.Helper()
	m := &Models{}
	guard := httptest.NewUnstartedServer(http.HandlerFunc(m.decide))
	guard.TLS = &tls.Config{MinVersion: tls.VersionTLS13}
	guard.StartTLS()
	t.Cleanup(guard.Close)
	api := httptest.NewTLSServer(http.HandlerFunc(m.answer))
	t.Cleanup(api.Close)
	m.api = api.URL
	orig := http.DefaultTransport
	http.DefaultTransport = api.Client().Transport
	t.Cleanup(func() { http.DefaultTransport = orig })
	client, err := dataguard.NewClient(guard.URL, identity(t, guard))
	if err != nil {
		t.Fatal(err)
	}
	m.Guard = client
	return m
}

// Anthropic is a model declaration on the fake API, and the key resolver
// its declaration reads.
func (m *Models) Anthropic() (spec.ModelBlock, credref.Resolver) {
	return spec.ModelBlock{BaseURL: m.api, Key: &spec.Ref{Ref: "env:TEST"}}, credref.Resolver{LookupEnv: func(string) (string, bool) { return "dummy", true }}
}

// Scope records every scope resolve gives the chat transport.
func (m *Models) Scope(resolve func(context.Context) egressscope.Scope) func(context.Context) egressscope.Scope {
	return func(ctx context.Context) egressscope.Scope {
		s := resolve(ctx)
		m.mu.Lock()
		m.scopes = append(m.scopes, s)
		m.mu.Unlock()
		return s
	}
}

// Script is what the API answers first, one streamed message per request.
// Once it is used up, every request is answered with text.
func (m *Models) Script(answers ...string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.script = append(m.script, answers...)
}

// Snapshot is every scope given, every decision asked, and the size of
// every request the API received, in order.
func (m *Models) Snapshot() ([]egressscope.Scope, []Decision, []int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]egressscope.Scope(nil), m.scopes...), append([]Decision(nil), m.decisions...), append([]int(nil), m.sent...)
}

// Sent is every request the API received, in order, whether or not a
// guard was asked about it.
func (m *Models) Sent() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.bodies...)
}

func (m *Models) decide(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Scope       egressscope.Scope `json:"scope"`
		Destination string            `json:"destination"`
		Document    string            `json:"document"`
	}
	if r.URL.Path != "/v3/chat" || json.NewDecoder(r.Body).Decode(&in) != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	var doc struct {
		Model string `json:"model"`
	}
	_ = json.Unmarshal([]byte(in.Document), &doc)
	m.mu.Lock()
	if m.counted && TextFields(in.Destination, in.Document) > dataguard.MaxFields {
		m.refused++
		m.mu.Unlock()
		// The guard refuses it unread, with no reason, as chat_document does.
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	m.decisions = append(m.decisions, Decision{in.Scope, in.Destination, len(in.Document), doc.Model, in.Document})
	m.mu.Unlock()
	w.Header().Set("Humagen-Guard-Decision", "chat-allow-v3")
	w.WriteHeader(http.StatusNoContent)
}

func (m *Models) answer(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	m.mu.Lock()
	m.sent = append(m.sent, len(body))
	m.bodies = append(m.bodies, string(body))
	answer := Text("Done")
	if len(m.script) > 0 {
		answer, m.script = m.script[0], m.script[1:]
	}
	m.mu.Unlock()
	w.Header().Set("Content-Type", "text/event-stream")
	_, _ = io.WriteString(w, answer)
}

// identity writes the TLS directory a workload's guard client reads: the
// guard's CA and a client certificate.
func identity(t testing.TB, guard *httptest.Server) string {
	t.Helper()
	dir := t.TempDir()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "workload"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	pkcs8, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	for name, block := range map[string]*pem.Block{
		"ca.crt":  {Type: "CERTIFICATE", Bytes: guard.Certificate().Raw},
		"tls.crt": {Type: "CERTIFICATE", Bytes: der},
		"tls.key": {Type: "PRIVATE KEY", Bytes: pkcs8},
	} {
		if err := os.WriteFile(filepath.Join(dir, name), pem.EncodeToMemory(block), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// Text is a streamed Anthropic message that says text.
func Text(text string) string {
	quoted, _ := json.Marshal(text)
	return stream(`{"type":"text","text":""}`, `{"type":"text_delta","text":`+string(quoted)+`}`, "end_turn")
}

// ToolUse is a streamed Anthropic message that calls one tool with input,
// a JSON object.
func ToolUse(id, name, input string) string {
	quoted, _ := json.Marshal(input)
	return stream(`{"type":"tool_use","id":"`+id+`","name":"`+name+`","input":{}}`, `{"type":"input_json_delta","partial_json":`+string(quoted)+`}`, "tool_use")
}

func stream(block, delta, stop string) string {
	events := []string{
		`{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"claude-sonnet-5-5","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":1,"output_tokens":1}}}`,
		`{"type":"content_block_start","index":0,"content_block":` + block + `}`,
		`{"type":"content_block_delta","index":0,"delta":` + delta + `}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"message_delta","delta":{"stop_reason":"` + stop + `","stop_sequence":null},"usage":{"output_tokens":1}}`,
		`{"type":"message_stop"}`,
	}
	var b strings.Builder
	for _, e := range events {
		var kind struct {
			Type string `json:"type"`
		}
		_ = json.Unmarshal([]byte(e), &kind)
		b.WriteString("event: " + kind.Type + "\ndata: " + e + "\n\n")
	}
	return b.String()
}

// TextFields counts the text fields of a chat request sent to destination
// as the guard's chat_document does (deploy/data-guard/chat.py), written
// apart from the client's own count so a test checks one against the
// other: every key, string and number, and those of a key or string that
// holds a JSON document, but not a fixed role, a boolean or a null, not
// the provider tokens of assistant thinking and Responses reasoning, and
// not a public Anthropic model's name or output_config; two more for
// fragments. Zero for a document that is not JSON.
func TextFields(destination, doc string) int {
	var root map[string]any
	dec := json.NewDecoder(strings.NewReader(doc))
	dec.UseNumber()
	if dec.Decode(&root) != nil {
		return 0
	}
	roles := map[string]bool{"user": true, "assistant": true, "system": true, "developer": true, "tool": true, "model": true}
	skip := map[string]bool{}
	tokens := map[any]bool{}
	if strings.HasSuffix(destination, "/messages") {
		if m, _ := root["model"].(string); m == "claude-sonnet-4-6" || m == "claude-sonnet-5-5" {
			skip["model"] = true
		}
		skip["output_config"] = true
		msgs, _ := root["messages"].([]any)
		for _, m := range msgs {
			msg, _ := m.(map[string]any)
			content, _ := msg["content"].([]any)
			for _, b := range content {
				block, _ := b.(map[string]any)
				if msg["role"] == "assistant" && (block["type"] == "thinking" || block["type"] == "redacted_thinking") {
					for _, k := range []string{"signature", "data"} {
						if v, ok := block[k].(string); ok && (k == "signature") == (block["type"] == "thinking") {
							tokens[v] = true
						}
					}
				}
			}
		}
	}
	if strings.HasSuffix(destination, "/responses") {
		items, _ := root["input"].([]any)
		for _, item := range items {
			if it, _ := item.(map[string]any); it["type"] == "reasoning" {
				if v, ok := it["encrypted_content"].(string); ok {
					tokens[v] = true
				}
			}
		}
	}
	var count func(v any) int
	count = func(v any) int {
		switch x := v.(type) {
		case map[string]any:
			n := 0
			for k, item := range x {
				if s, ok := item.(string); ok && k == "role" && roles[s] {
					continue
				}
				n += count(k)
				if s, ok := item.(string); ok && tokens[s] {
					continue
				}
				n += count(item)
			}
			return n
		case []any:
			n := 0
			for _, item := range x {
				n += count(item)
			}
			return n
		case string:
			n := 1
			if s := strings.TrimLeft(x, " \t\r\n"); strings.HasPrefix(s, "{") || strings.HasPrefix(s, "[") {
				d := json.NewDecoder(strings.NewReader(x))
				d.UseNumber()
				var inner any
				if d.Decode(&inner) == nil && !d.More() {
					n += count(inner)
				}
			}
			return n
		case json.Number:
			return 1
		}
		return 0
	}
	n := 0
	for k, v := range root {
		if !skip[k] {
			n += count(k) + count(v)
		}
	}
	return n + 2
}
