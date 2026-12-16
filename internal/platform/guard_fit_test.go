package platform

import (
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"testing"

	sdktypes "github.com/urmzd/humagen-sdk/agent/types"
	"github.com/urmzd/humagen-sdk/orchestration/turn/native"
	"github.com/urmzd/humagen/internal/dataguard"
	"github.com/urmzd/humagen/internal/egressscope"
	"github.com/urmzd/humagen/internal/guardtest"
)

// A long guarded run, such as a pull request review whose file reads end in
// a browser screenshot, goes out through the real Anthropic adapter and
// guarded transport within the guard's limit and without media, instead of
// failing on a refusal.
func TestGuardedModelFitsALongRunWithAScreenshot(t *testing.T) {
	m := guardtest.Start(t)
	registry := NewProtectedChat(m.Guard, egressscope.For, nil, nil)
	block, keys := m.Anthropic()
	registry.Declare("anthropic", "anthropic", block, keys)
	cfg := Config{}
	if err := registry.configure(&cfg); err != nil {
		t.Fatal(err)
	}
	provider, err := cfg.Ext.Providers["anthropic"](native.Spec{Name: "reviewer", Model: "claude-sonnet-5-5"})
	if err != nil {
		t.Fatal(err)
	}
	screenshot := []byte("\x89PNG\r\n\x1a\n" + strings.Repeat("synthetic pixels ", 64))
	file := strings.Repeat("func handler() { return nil }\n", 700)
	msgs := []sdktypes.Message{
		sdktypes.SystemMsg(sdktypes.Text("You review pull requests.")),
		sdktypes.UserMsg(sdktypes.Text("Review pull request 73 and check the preview.")),
	}
	for _, id := range []string{"toolu_a", "toolu_b", "toolu_c", "toolu_d"} {
		msgs = append(msgs,
			sdktypes.AssistantMsg(sdktypes.ToolCallPart{ID: id, Name: "read_file", Arguments: map[string]any{"path": id + ".go"}}),
			sdktypes.ToolResults(sdktypes.ToolOK(id, sdktypes.Text(file))))
	}
	msgs = append(msgs,
		sdktypes.AssistantMsg(sdktypes.ToolCallPart{ID: "toolu_e", Name: "browser_take_screenshot", Arguments: map[string]any{}}),
		sdktypes.ToolResults(sdktypes.ToolOK("toolu_e", sdktypes.Text("The preview."), sdktypes.Image(sdktypes.Bytes("image/png", screenshot)))))
	tools := []sdktypes.ToolDef{
		{Name: "read_file", Description: "Read a file.", Parameters: sdktypes.ParameterSchema{Type: "object", Properties: map[string]sdktypes.PropertyDef{"path": {Type: "string"}}}},
		{Name: "browser_take_screenshot", Description: "Screenshot the page.", Parameters: sdktypes.ParameterSchema{Type: "object"}},
	}
	out, err := provider.Stream(egressscope.Stored(t.Context(), "acme", "site"), sdktypes.Request{Messages: sdktypes.ForModel(msgs), Tools: tools})
	if err == nil {
		for d := range out {
			if e, ok := d.(sdktypes.ErrorDelta); ok && err == nil {
				err = e.Error
			}
		}
	}
	if err != nil {
		t.Fatalf("the run failed: %v", err)
	}
	_, decisions, sent := m.Snapshot()
	if len(decisions) != 1 || len(sent) != 1 {
		t.Fatalf("guard asked %d times, provider sent %d requests; want one each", len(decisions), len(sent))
	}
	doc := decisions[0].Document
	if decisions[0].Bytes > dataguard.MaxBytes || sent[0] > dataguard.MaxBytes {
		t.Fatalf("request was %d bytes (%d sent), over the guard's %d", decisions[0].Bytes, sent[0], dataguard.MaxBytes)
	}
	if !strings.Contains(doc, "Tool result removed to keep the request under the data guard's 64 KiB limit") {
		t.Fatal("no older tool result was removed")
	}
	if !strings.Contains(doc, "[image omitted: the data guard cannot inspect images]") || strings.Contains(doc, `"type":"image"`) ||
		strings.Contains(doc, base64.StdEncoding.EncodeToString(screenshot)[:32]) {
		t.Fatal("the screenshot was sent")
	}
	if !strings.Contains(doc, "Review pull request 73 and check the preview.") || !strings.Contains(doc, "You review pull requests.") {
		t.Fatal("the ask or the instructions were cut")
	}
}

// A guarded run of 120 tool steps, as a review or coding run grows, goes
// out through the real Anthropic adapter and guarded transport within the
// guard's limit of text fields: its oldest steps folded into notes, its
// ask and newest result whole, its calls still paired with their results.
func TestGuardedModelFoldsA120StepRun(t *testing.T) {
	m := guardtest.Start(t)
	m.CountFields()
	registry := NewProtectedChat(m.Guard, egressscope.For, nil, nil)
	block, keys := m.Anthropic()
	registry.Declare("anthropic", "anthropic", block, keys)
	cfg := Config{}
	if err := registry.configure(&cfg); err != nil {
		t.Fatal(err)
	}
	provider, err := cfg.Ext.Providers["anthropic"](native.Spec{Name: "checker", Model: "claude-sonnet-5-5"})
	if err != nil {
		t.Fatal(err)
	}
	msgs := []sdktypes.Message{
		sdktypes.SystemMsg(sdktypes.Text("You check repositories.")),
		sdktypes.UserMsg(sdktypes.Text("Check every package for a missing license header.")),
	}
	for i := range 120 {
		id := fmt.Sprintf("toolu_%03d", i)
		msgs = append(msgs,
			sdktypes.AssistantMsg(sdktypes.ToolCallPart{ID: id, Name: "read_file", Arguments: map[string]any{"path": fmt.Sprintf("pkg/p%03d/doc.go", i)}}),
			sdktypes.ToolResults(sdktypes.ToolOK(id, sdktypes.Text(fmt.Sprintf("package p%03d // no header", i)))))
	}
	tools := []sdktypes.ToolDef{{Name: "read_file", Description: "Read a file.", Parameters: sdktypes.ParameterSchema{Type: "object", Properties: map[string]sdktypes.PropertyDef{"path": {Type: "string"}}}}}
	out, err := provider.Stream(egressscope.Stored(t.Context(), "acme", "site"), sdktypes.Request{Messages: sdktypes.ForModel(msgs), Tools: tools})
	if err == nil {
		for d := range out {
			if e, ok := d.(sdktypes.ErrorDelta); ok && err == nil {
				err = e.Error
			}
		}
	}
	if err != nil {
		t.Fatalf("the run failed: %v", err)
	}
	_, decisions, sent := m.Snapshot()
	if len(decisions) != 1 || len(sent) != 1 || m.Refused() != 1 {
		t.Fatalf("guard refused %d, approved %d, provider sent %d requests; want one refusal, then one approved and sent", m.Refused(), len(decisions), len(sent))
	}
	doc := decisions[0].Document
	if n := guardtest.TextFields(decisions[0].Destination, doc); n > dataguard.MaxFields {
		t.Fatalf("the guard was asked about %d text fields, over its %d", n, dataguard.MaxFields)
	}
	for _, want := range []string{
		"Check every package for a missing license header.",
		"earlier tool steps were folded here to keep the request within the 1024 text fields the data guard reads",
		`"tool_use_id":"toolu_119"`, "package p119 // no header",
	} {
		if !strings.Contains(doc, want) {
			t.Fatalf("the request lacks %q", want)
		}
	}
	if strings.Contains(doc, `"toolu_000"`) {
		t.Fatal("the oldest step was not folded")
	}
}

// A long guarded run folds under the guard's field limit in every format
// the guard reads, through each real adapter. A format can take fewer
// fields a step than the fitter's measure (OpenAI Responses and Gemini),
// so the fold scales by what the guard counted.
func TestGuardedModelsFoldLongRunsInEveryFormat(t *testing.T) {
	type format struct{ name, kind, model string }
	type run struct {
		format
		steps, tools int
	}
	var runs []run
	for _, f := range []format{
		{"anthropic", "anthropic", "claude-sonnet-5-5"},
		{"openai-chat", "openai", "gpt-4o-mini"},
		{"openai-responses", "openai", "gpt-6.2-sol"},
		{"gemini", "google", "gemini-2.5-flash"},
	} {
		for _, tools := range []int{1, 20, 40} {
			for _, steps := range []int{120, 200} {
				runs = append(runs, run{f, steps, tools})
			}
		}
	}
	for _, tc := range runs {
		t.Run(fmt.Sprintf("%s/%d-tools/%d-steps", tc.name, tc.tools, tc.steps), func(t *testing.T) {
			m := guardtest.Start(t)
			m.CountFields()
			registry := NewProtectedChat(m.Guard, egressscope.For, nil, nil)
			block, keys := m.Anthropic()
			api := block.BaseURL
			switch tc.kind {
			case "openai":
				block.BaseURL = api + "/v1"
			case "google":
				block.BaseURL = ""
				t.Setenv("GOOGLE_GEMINI_BASE_URL", api)
			}
			registry.Declare(tc.kind, tc.name, block, keys)
			cfg := Config{}
			if err := registry.configure(&cfg); err != nil {
				t.Fatal(err)
			}
			provider, err := cfg.Ext.Providers[tc.name](native.Spec{Name: "checker", Model: tc.model})
			if err != nil {
				t.Fatal(err)
			}
			msgs := []sdktypes.Message{
				sdktypes.SystemMsg(sdktypes.Text("You check repositories.")),
				sdktypes.UserMsg(sdktypes.Text("Check every package for a missing license header.")),
			}
			for i := range tc.steps {
				id := fmt.Sprintf("call_%03d", i)
				msgs = append(msgs,
					sdktypes.AssistantMsg(sdktypes.ToolCallPart{ID: id, Name: "read_file", Arguments: map[string]any{"path": fmt.Sprintf("pkg/p%03d/doc.go", i)}}),
					sdktypes.ToolResults(sdktypes.ToolOK(id, sdktypes.Text(fmt.Sprintf("package p%03d // no header", i)))))
			}
			tools := make([]sdktypes.ToolDef, tc.tools)
			for i := range tools {
				tools[i] = sdktypes.ToolDef{Name: fmt.Sprintf("tool_%02d", i), Description: "Read a file in the repository.", Parameters: sdktypes.ParameterSchema{
					Type: "object", Required: []string{"path"}, Properties: map[string]sdktypes.PropertyDef{"path": {Type: "string", Description: "The path."}}}}
			}
			out, err := provider.Stream(egressscope.Stored(t.Context(), "acme", "site"), sdktypes.Request{Messages: sdktypes.ForModel(msgs), Tools: tools})
			if err == nil {
				for d := range out {
					if e, ok := d.(sdktypes.ErrorDelta); ok && err == nil {
						err = e.Error
					}
				}
			}
			// The fake API answers in Anthropic's format, which another
			// adapter cannot read: what counts is that the guard approved.
			var refusal *dataguard.Refusal
			if errors.As(err, &refusal) {
				t.Fatalf("the guard still held the run back: %v", err)
			}
			// An adapter that cannot read the answer tries again by
			// itself, so the approved request can be sent more than once.
			_, decisions, sent := m.Snapshot()
			if len(decisions) == 0 || len(sent) != len(decisions) {
				t.Fatalf("guard refused %d and approved %d, provider sent %d: want the folded request approved and sent", m.Refused(), len(decisions), len(sent))
			}
			for _, d := range decisions {
				if n := guardtest.TextFields(d.Destination, d.Document); n > dataguard.MaxFields {
					t.Fatalf("the approved request has %d text fields", n)
				}
			}
			if m.Refused() != 1 {
				t.Fatalf("the guard refused %d requests: want one, then a fold that fits the format", m.Refused())
			}
		})
	}
}

// Humagen's own prompt at the step limit, the last user message of a turn,
// is not the person's: when the turn's ask is not known, the person's
// newest message is still never cut.
func TestGuardedModelKeepsTheAskFromTheStepLimitPrompt(t *testing.T) {
	m := guardtest.Start(t)
	registry := NewProtectedChat(m.Guard, egressscope.For, nil, nil)
	block, keys := m.Anthropic()
	registry.Declare("anthropic", "anthropic", block, keys)
	cfg := Config{}
	if err := registry.configure(&cfg); err != nil {
		t.Fatal(err)
	}
	provider, err := cfg.Ext.Providers["anthropic"](native.Spec{Name: "reviewer", Model: "claude-sonnet-5-5"})
	if err != nil {
		t.Fatal(err)
	}
	ask := "Please review this: " + strings.Repeat("func handler() { return nil }\n", 2_100)
	msgs := []sdktypes.Message{
		sdktypes.SystemMsg(sdktypes.Text("You review pull requests.")),
		sdktypes.UserMsg(sdktypes.Text("Hello.")),
		sdktypes.AssistantMsg(sdktypes.Text("Hi.")),
		sdktypes.UserMsg(sdktypes.Text(ask)),
		sdktypes.AssistantMsg(sdktypes.ToolCallPart{ID: "toolu_a", Name: "read_file", Arguments: map[string]any{"path": "a.go"}}),
		sdktypes.ToolResults(sdktypes.ToolOK("toolu_a", sdktypes.Text("package a"))),
		sdktypes.UserMsg(sdktypes.Text(stepLimitPrompt)),
	}
	out, err := provider.Stream(egressscope.Stored(t.Context(), "acme", "site"), sdktypes.Request{Messages: sdktypes.ForModel(msgs)})
	if err == nil {
		for range out {
		}
	}
	_, decisions, _ := m.Snapshot()
	tail := ask[len(ask)-200:]
	for _, d := range decisions {
		if !strings.Contains(d.Document, tail) {
			t.Fatal("the person's newest ask was cut")
		}
	}
}

// With 40 tool definitions, which take more than half the guard's fields,
// and a newest tool result of about 1,000 fields, the conversation is what
// is too large: the refusal says so, and does not tell an admin to remove
// tools that are not the cause.
func TestGuardedModelBlamesTheConversationNotTheTools(t *testing.T) {
	m := guardtest.Start(t)
	m.CountFields()
	registry := NewProtectedChat(m.Guard, egressscope.For, nil, nil)
	block, keys := m.Anthropic()
	registry.Declare("anthropic", "anthropic", block, keys)
	cfg := Config{}
	if err := registry.configure(&cfg); err != nil {
		t.Fatal(err)
	}
	provider, err := cfg.Ext.Providers["anthropic"](native.Spec{Name: "checker", Model: "claude-sonnet-5-5"})
	if err != nil {
		t.Fatal(err)
	}
	msgs := []sdktypes.Message{
		sdktypes.SystemMsg(sdktypes.Text("You check repositories.")),
		sdktypes.UserMsg(sdktypes.Text("Check every package for a missing license header.")),
	}
	for i := range 10 {
		id := fmt.Sprintf("toolu_%03d", i)
		msgs = append(msgs,
			sdktypes.AssistantMsg(sdktypes.ToolCallPart{ID: id, Name: "tool_01", Arguments: map[string]any{"path": fmt.Sprintf("pkg/p%03d/doc.go", i)}}),
			sdktypes.ToolResults(sdktypes.ToolOK(id, sdktypes.Text(fmt.Sprintf("package p%03d // no header", i)))))
	}
	entries := make([]string, 500)
	for i := range entries {
		entries[i] = fmt.Sprintf(`"k%03d":"v"`, i)
	}
	msgs = append(msgs,
		sdktypes.AssistantMsg(sdktypes.ToolCallPart{ID: "toolu_big", Name: "tool_01", Arguments: map[string]any{"path": "big.json"}}),
		sdktypes.ToolResults(sdktypes.ToolOK("toolu_big", sdktypes.Text("{"+strings.Join(entries, ",")+"}"))))
	tools := make([]sdktypes.ToolDef, 40)
	for i := range tools {
		tools[i] = sdktypes.ToolDef{Name: fmt.Sprintf("tool_%02d", i), Description: "Read a file in the repository.", Parameters: sdktypes.ParameterSchema{
			Type: "object", Required: []string{"path"}, Properties: map[string]sdktypes.PropertyDef{"path": {Type: "string", Description: "The path."}}}}
	}
	out, err := provider.Stream(egressscope.Stored(t.Context(), "acme", "site"), sdktypes.Request{Messages: sdktypes.ForModel(msgs), Tools: tools})
	if err == nil {
		for d := range out {
			if e, ok := d.(sdktypes.ErrorDelta); ok && err == nil {
				err = e.Error
			}
		}
	}
	var refusal *dataguard.Refusal
	if !errors.As(err, &refusal) || refusal.Reason != dataguard.ReasonFields {
		t.Fatalf("err = %v, want a refusal for the request's fields", err)
	}
	if strings.Contains(err.Error(), "tool definitions alone") {
		t.Fatalf("err = %v blames the tools, though the conversation alone is over the limit", err)
	}
}
