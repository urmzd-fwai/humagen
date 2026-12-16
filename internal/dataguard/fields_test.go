package dataguard

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/urmzd/humagen-sdk/durable/run"

	"github.com/urmzd/humagen/internal/egressscope"
)

// token reads as the ciphertext the guard accepts for a provider token.
const token = "UvImZaYMEtKJGF2VDuiBNgkWb2sRPReNbA/TkB/yOaGglfIPk5VlDPk4C47bIkpr"

// fieldDocs are chat requests in each format the guard reads, with what
// its count turns on: a public model and output_config it does not count,
// provider tokens it does not count, an object in a tool's arguments that
// only looks like one, a key and strings that hold JSON documents, a key
// repeated in one of them, numbers, booleans and nulls. want is the
// guard's own count of each (TestChatFieldsMatchTheGuardsOwnCount).
var fieldDocs = []struct {
	name, path, doc string
	want            int
}{
	{"anthropic", "/v1/messages", `{"model":"claude-sonnet-5-5","max_tokens":1024,"output_config":{"effort":"high"},"stream":true,
	 "system":[{"type":"text","text":"You check."}],
	 "messages":[
	 {"role":"user","content":[{"type":"text","text":"Review it."}]},
	 {"role":"assistant","content":[{"type":"thinking","thinking":"Read first.","signature":"` + token + `"},
	   {"type":"tool_use","id":"t1","name":"read","input":{"path":"a.go","lines":[1,2],"since":null,"meta":{"type":"thinking","signature":"plain words"},"{\"k\":1}":"v"}}]},
	 {"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","is_error":false,"content":"{\"ok\":true,\"n\":3}"},
	   {"type":"text","text":"{\"a\":1,\"a\":2}"}]}],
	 "tools":[{"name":"read","description":"Read a file.","input_schema":{"type":"object","properties":{"path":{"type":"string"}}}}]}`,
		71},
	{"openai-chat", "/v1/chat/completions", `{"model":"gpt-4o-mini","stream":true,"messages":[
	 {"role":"system","content":"You check."},
	 {"role":"user","content":"Review it."},
	 {"role":"assistant","content":null,"tool_calls":[{"id":"c1","type":"function","function":{"name":"read","arguments":"{\"path\":\"a.go\"}"}}]},
	 {"role":"tool","tool_call_id":"c1","content":"[1,2,{\"ok\":true}]"}]}`,
		30},
	{"openai-responses", "/v1/responses", `{"model":"gpt-6.2-sol","store":false,"input":[
	 {"role":"user","content":"Review it."},
	 {"type":"reasoning","summary":[{"type":"summary_text","text":"Read first."}],"encrypted_content":"` + token + `"},
	 {"type":"function_call","call_id":"c1","name":"read","arguments":"{\"path\":\"a.go\"}"},
	 {"type":"function_call_output","call_id":"c1","output":"{\"ok\":true}"}]}`,
		33},
	// One text the guard reads as a fragment of the conversation: it adds
	// nothing for fragments.
	{"one fragment", "/v1/responses", `{"model":"gpt-6.2-sol","input":"Review it.","store":false}`,
		5},
	{"gemini", "/v1beta/models/gemini-2.5-flash:streamGenerateContent", `{"contents":[
	 {"role":"user","parts":[{"text":"Review it."}]},
	 {"role":"model","parts":[{"functionCall":{"name":"read","args":{"path":"a.go","n":2}}}]},
	 {"role":"user","parts":[{"functionResponse":{"name":"read","response":{"result":"{\"ok\":true}"}}}]}],
	 "systemInstruction":{"parts":[{"text":"You check."}]}}`,
		27},
}

func TestChatFieldsCountsAsTheGuardDoes(t *testing.T) {
	for _, tc := range fieldDocs {
		if got := chatFields(tc.path, []byte(tc.doc)); got != tc.want {
			t.Errorf("%s: chatFields = %d, want %d", tc.name, got, tc.want)
		}
	}
}

// The count is the guard's own: its chat_document reads the same requests
// with its limit lifted. It needs only Python's standard library.
func TestChatFieldsMatchTheGuardsOwnCount(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("needs python3 to run deploy/data-guard/chat.py")
	}
	dir := t.TempDir()
	args := []string{"-I", "-c", `import sys
sys.path.insert(0, sys.argv[1])
import chat
chat.MAX_CHAT_TEXTS = 10**9
for i in range(2, len(sys.argv), 2):
    _, texts, fragments = chat.chat_document("https://example.invalid" + sys.argv[i], open(sys.argv[i+1]).read())
    print(len(texts) + (2 if len(fragments) > 1 else 0))`, filepath.Join("..", "..", "deploy", "data-guard")}
	for i, tc := range fieldDocs {
		file := filepath.Join(dir, strconv.Itoa(i)+".json")
		if err := os.WriteFile(file, []byte(tc.doc), 0o600); err != nil {
			t.Fatal(err)
		}
		args = append(args, tc.path, file)
	}
	out, err := exec.CommandContext(t.Context(), python, args...).CombinedOutput()
	if err != nil {
		t.Fatalf("chat.py: %v\n%s", err, out)
	}
	counts := strings.Fields(string(out))
	for i, tc := range fieldDocs {
		if i >= len(counts) || counts[i] != strconv.Itoa(chatFields(tc.path, []byte(tc.doc))) {
			t.Errorf("%s: the guard counts %v, chatFields %d", tc.name, counts, chatFields(tc.path, []byte(tc.doc)))
		}
	}
}

func TestChatTransportDoesNotTakeAnotherRefusalForFields(t *testing.T) {
	// 1,023 fields by the guard's count: a public model's name and
	// output_config are not among them. The guard refused it for another
	// reason, and the refusal says it could not read the request.
	body := `{"model":"claude-sonnet-5-5","max_tokens":1024,"output_config":{"effort":"high"},"messages":[` +
		strings.TrimSuffix(strings.Repeat(`{"role":"user","content":"x"},`, 509), ",") + `]}`
	if n := chatFields("/v1/messages", []byte(body)); n != 1023 {
		t.Fatalf("fixture has %d fields, want 1023", n)
	}
	transport := chatTransport{
		guard: &Client{endpoint: "https://guard.invalid", client: &http.Client{Transport: exchangeTransport(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusBadRequest, Header: http.Header{}, Body: http.NoBody}, nil
		})}},
		scope: func(context.Context) egressscope.Scope { return egressscope.Scope{Tenant: "a", Project: "p"} },
		next: exchangeTransport(func(*http.Request) (*http.Response, error) {
			t.Error("the request reached the provider")
			return nil, errors.New("sent")
		}),
	}
	r, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "https://example.invalid/v1/messages", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Content-Type", "application/json")
	_, err = transport.RoundTrip(r)
	var refusal *Refusal
	if !errors.As(err, &refusal) || refusal.Reason != ReasonUnreadable {
		t.Fatalf("err = %v, want the guard's refusal as one it could not read", err)
	}
}

func TestChatTransportSaysTheGuardRefusedForFields(t *testing.T) {
	body := `{"messages":[` + strings.TrimSuffix(strings.Repeat(`{"role":"user","content":"x"},`, 600), ",") + `]}`
	for _, tc := range []struct {
		name   string
		status int
		sent   bool
	}{
		// A project the guard inspects with its model: it refuses the
		// request unread, and the count says why.
		{"model", http.StatusBadRequest, false},
		// A project that inspects secrets alone: the guard reads any count.
		{"secrets", http.StatusNoContent, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sent := false
			transport := chatTransport{
				guard: &Client{endpoint: "https://guard.invalid", client: &http.Client{Transport: exchangeTransport(func(*http.Request) (*http.Response, error) {
					h := http.Header{}
					if tc.status == http.StatusNoContent {
						h.Set("Humagen-Guard-Decision", "chat-allow-v3")
					}
					return &http.Response{StatusCode: tc.status, Header: h, Body: http.NoBody}, nil
				})}},
				scope: func(context.Context) egressscope.Scope { return egressscope.Scope{Tenant: "a", Project: "p"} },
				next: exchangeTransport(func(*http.Request) (*http.Response, error) {
					sent = true
					return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
				}),
			}
			r, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "https://example.invalid/v1/messages", strings.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			r.Header.Set("Content-Type", "application/json")
			resp, err := transport.RoundTrip(r)
			if resp != nil {
				resp.Body.Close()
			}
			if sent != tc.sent {
				t.Fatalf("sent = %v, want %v", sent, tc.sent)
			}
			if tc.sent {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			var refusal *Refusal
			if !errors.As(err, &refusal) || refusal.Reason != ReasonFields || refusal.Fields != 1203 || !run.IsNonRetryable(err) || !errors.Is(err, errDenied) {
				t.Fatalf("err = %v; want a non-retryable refusal of 1203 fields", err)
			}
			if want := "data guard: request withheld by policy: chat request has 1203 separate text fields, more than the 1024 the guard reads at once"; err.Error() != want {
				t.Fatalf("err = %q, want %q", err, want)
			}
		})
	}
}
