package platform

import (
	"encoding/base64"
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
