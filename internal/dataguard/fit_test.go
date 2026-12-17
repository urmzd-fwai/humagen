package dataguard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/urmzd/humagen-sdk/agent"
	"github.com/urmzd/humagen-sdk/agent/provider/fallback"
	sdktypes "github.com/urmzd/humagen-sdk/agent/types"
	"github.com/urmzd/humagen-sdk/durable/run"
)

// wireModel is a provider that measures each request as a provider would
// send it: as requestSize does, plus overhead bytes of wire markup. Like
// the guarded transport under an SDK adapter, it refuses a request over
// MaxBytes in its stream, before any output.
type wireModel struct {
	name     string
	overhead int
	// fieldOverhead is the fields the wire form has beyond the measure;
	// messageScale and fixedScale, when set, are the share of the measure
	// its format takes for the messages and for the rest (the tools).
	fieldOverhead            int
	messageScale, fixedScale float64
	mu                       sync.Mutex
	sent                     []sdktypes.Request
	sizes                    []int
}

func (m *wireModel) Name() string { return m.name }

func (m *wireModel) Stream(_ context.Context, req sdktypes.Request) (<-chan sdktypes.Delta, error) {
	size := requestSize(req.Messages.All(), req) + m.overhead
	messages := messagesFields(req.Messages.All())
	fixed := requestFields(req.Messages.All(), req) - messages
	if m.messageScale > 0 {
		messages = int(float64(messages) * m.messageScale)
	}
	if m.fixedScale > 0 {
		fixed = int(float64(fixed) * m.fixedScale)
	}
	fields := messages + fixed + m.fieldOverhead
	m.mu.Lock()
	m.sent = append(m.sent, req)
	m.sizes = append(m.sizes, size)
	m.mu.Unlock()
	out := make(chan sdktypes.Delta, 2)
	if fields > MaxFields {
		err := run.NonRetryable(&Refusal{Reason: ReasonFields, Fields: fields, MessageFields: messages, Destination: "api.example.invalid"})
		out <- sdktypes.ErrorDelta{Error: &sdktypes.ProviderError{Provider: m.name, Model: "m", Kind: sdktypes.ErrorKindPermanent, Err: err}}
	} else if size > MaxBytes {
		err := run.NonRetryable(&Refusal{Reason: ReasonSize, Size: size, Destination: "api.example.invalid"})
		out <- sdktypes.ErrorDelta{Error: &sdktypes.ProviderError{Provider: m.name, Model: "m", Kind: sdktypes.ErrorKindPermanent, Err: err}}
	} else {
		out <- sdktypes.DoneDelta{}
	}
	close(out)
	return out, nil
}

func (m *wireModel) calls() ([]sdktypes.Request, []int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]sdktypes.Request(nil), m.sent...), append([]int(nil), m.sizes...)
}

// streamErr is what p's stream for req ends in: its first error, or nil.
func streamErr(t *testing.T, p sdktypes.Provider, req sdktypes.Request) error {
	t.Helper()
	out, err := p.Stream(t.Context(), req)
	if err != nil {
		return err
	}
	var failed error
	for d := range out {
		if e, ok := d.(sdktypes.ErrorDelta); ok && failed == nil {
			failed = e.Error
		}
	}
	return failed
}

func code(n int) string {
	const line = "func handler() { return \"ok\" }\n"
	return strings.Repeat(line, n/len(line)+1)[:n]
}

// review is a long pull request review: instructions, the ask, and a tool
// call per file, each read with a large result.
func review(results int, size int) sdktypes.Request {
	msgs := []sdktypes.Message{
		sdktypes.SystemMsg(sdktypes.Text("You review pull requests. " + strings.Repeat("Be precise. ", 300))),
		sdktypes.UserMsg(sdktypes.Text("Review pull request 73.")),
	}
	for i := range results {
		id := "call_" + string(rune('a'+i))
		msgs = append(msgs,
			sdktypes.AssistantMsg(sdktypes.ToolCallPart{ID: id, Name: "read_file", Arguments: map[string]any{"path": "file" + id + ".go"}}),
			sdktypes.ToolResults(sdktypes.ToolOK(id, sdktypes.Text(code(size)))))
	}
	return sdktypes.Request{
		Messages: sdktypes.ForModel(msgs),
		Tools:    []sdktypes.ToolDef{{Name: "read_file", Description: "Read one file.", Parameters: sdktypes.ParameterSchema{Type: "object", Properties: map[string]sdktypes.PropertyDef{"path": {Type: "string"}}}}},
	}
}

func TestFitKeepsALongRunUnderTheLimit(t *testing.T) {
	req := review(8, 20_000)
	if size := requestSize(req.Messages.All(), req); size <= MaxBytes {
		t.Fatalf("fixture is %d bytes, want it over the limit", size)
	}
	model := &wireModel{name: "anthropic", overhead: 2_000}
	if err := streamErr(t, Fit(model, nil), req); err != nil {
		t.Fatalf("a long run failed instead of being cut: %v", err)
	}
	sent, sizes := model.calls()
	if len(sent) != 1 || sizes[0] > MaxBytes {
		t.Fatalf("sent %d requests of %v bytes, want one within %d", len(sent), sizes, MaxBytes)
	}
	msgs := sent[0].Messages.All()
	if len(msgs) != req.Messages.Len() {
		t.Fatalf("messages = %d, want %d: a cut removes content, never a message", len(msgs), req.Messages.Len())
	}
	if got := msgs[0].(sdktypes.SystemMessage).Parts[0]; got != req.Messages.All()[0].(sdktypes.SystemMessage).Parts[0] {
		t.Fatal("the system prompt was changed")
	}
	if got := msgs[1].(sdktypes.UserMessage).Parts[0].(sdktypes.TextPart).Text; got != "Review pull request 73." {
		t.Fatalf("the ask was changed to %q", got)
	}
	// The oldest result goes first, and the newest is kept whole.
	first := msgs[3].(sdktypes.SystemMessage).Parts[0].(sdktypes.ToolResultPart).Text()
	if !strings.HasPrefix(first, "[Tool result removed to keep the request under the data guard's 64 KiB limit") {
		t.Fatalf("oldest result = %.80q, want it removed with a note", first)
	}
	last := msgs[len(msgs)-1].(sdktypes.SystemMessage).Parts[0].(sdktypes.ToolResultPart)
	if last.CallID != "call_h" || last.Text() != code(20_000) {
		t.Fatalf("newest result was cut (%d bytes), want it whole", len(last.Text()))
	}
	// The request the agent loop holds is not changed.
	if req.Messages.All()[3].(sdktypes.SystemMessage).Parts[0].(sdktypes.ToolResultPart).Text() != code(20_000) {
		t.Fatal("fitting changed the caller's messages")
	}
}

func TestFitCutsFurtherWhenTheWireIsLarger(t *testing.T) {
	// The measured request fits the first budget, and the wire form,
	// heavier than the margin allows for, does not: the transport's
	// measurement decides, and the second try fits.
	req := review(3, 16_000)
	model := &wireModel{name: "anthropic", overhead: fitMargin + 4_000}
	if size := requestSize(req.Messages.All(), req); size > MaxBytes-fitMargin || size+model.overhead <= MaxBytes {
		t.Fatalf("fixture is %d bytes, want it within the first budget and over the limit on the wire", size)
	}
	if err := streamErr(t, Fit(model, nil), req); err != nil {
		t.Fatal(err)
	}
	_, sizes := model.calls()
	if len(sizes) != 2 || sizes[0] <= MaxBytes || sizes[1] > MaxBytes {
		t.Fatalf("request sizes = %v, want one over the limit and then one within it", sizes)
	}
}

func TestFitCutsTheNewestResultLast(t *testing.T) {
	// One result larger than the limit on its own: it is cut, not
	// removed, and says where.
	req := review(1, 90_000)
	model := &wireModel{name: "anthropic", overhead: 2_000}
	if err := streamErr(t, Fit(model, nil), req); err != nil {
		t.Fatal(err)
	}
	sent, sizes := model.calls()
	text := sent[len(sent)-1].Messages.All()[3].(sdktypes.SystemMessage).Parts[0].(sdktypes.ToolResultPart).Text()
	if sizes[len(sizes)-1] > MaxBytes || !strings.HasPrefix(text, code(1_000)) || !strings.Contains(text, "bytes cut here to keep the request under the data guard's 64 KiB limit") {
		t.Fatalf("newest result = %d bytes ending %.120q; request sizes %v", len(text), text[max(0, len(text)-120):], sizes)
	}
}

func TestFitCutsTheContentOfAnEarlierWrite(t *testing.T) {
	// A coding run wrote a large file in one call: the call's content is
	// cut, its path and shape kept, and the run goes on.
	req := sdktypes.Request{Messages: sdktypes.ForModel([]sdktypes.Message{
		sdktypes.UserMsg(sdktypes.Text("Add the handlers.")),
		sdktypes.AssistantMsg(sdktypes.ToolCallPart{ID: "w1", Name: "write_file", Arguments: map[string]any{"path": "handlers.go", "content": code(80_000)}}),
		sdktypes.ToolResults(sdktypes.ToolOK("w1", sdktypes.Text("Wrote handlers.go."))),
	})}
	model := &wireModel{name: "anthropic", overhead: 2_000}
	if err := streamErr(t, Fit(model, nil), req); err != nil {
		t.Fatal(err)
	}
	sent, sizes := model.calls()
	call := sent[len(sent)-1].Messages.All()[1].(sdktypes.AssistantMessage).Parts[0].(sdktypes.ToolCallPart)
	content, _ := call.Arguments["content"].(string)
	if sizes[len(sizes)-1] > MaxBytes || call.Arguments["path"] != "handlers.go" || !strings.HasPrefix(content, code(1_000)) || !strings.Contains(content, "bytes cut here") {
		t.Fatalf("call became path %v, content of %d bytes; request sizes %v", call.Arguments["path"], len(content), sizes)
	}
}

func TestFitCutsAPersonsWordsLast(t *testing.T) {
	// A person's brief, a later note of theirs, the model's long notes
	// and tool output: tool output and the model's words are cut first,
	// the later note only after the newest result, and the brief and the
	// newest ask never.
	brief := "Brief: " + code(14_000)
	later := "Also: " + code(6_000)
	msgs := []sdktypes.Message{
		sdktypes.SystemMsg(sdktypes.Text("You review pull requests.")),
		sdktypes.UserMsg(sdktypes.Text(brief)),
		sdktypes.AssistantMsg(sdktypes.Text("Plan: "+code(9_000)), sdktypes.ToolCallPart{ID: "a", Name: "read_file", Arguments: map[string]any{"path": "a.go"}}),
		sdktypes.ToolResults(sdktypes.ToolOK("a", sdktypes.Text(code(15_000)))),
		sdktypes.UserMsg(sdktypes.Text(later)),
		sdktypes.AssistantMsg(sdktypes.ToolCallPart{ID: "b", Name: "read_file", Arguments: map[string]any{"path": "b.go"}}),
		sdktypes.ToolResults(sdktypes.ToolOK("b", sdktypes.Text(code(30_000)))),
		sdktypes.UserMsg(sdktypes.Text("Now sum it up.")),
	}
	req := sdktypes.Request{Messages: sdktypes.ForModel(msgs)}
	model := &wireModel{name: "anthropic", overhead: 2_000}
	if err := streamErr(t, Fit(model, nil), req); err != nil {
		t.Fatal(err)
	}
	sent, sizes := model.calls()
	got := sent[len(sent)-1].Messages.All()
	text := func(i int) string {
		switch m := got[i].(type) {
		case sdktypes.UserMessage:
			return m.Parts[0].(sdktypes.TextPart).Text
		case sdktypes.AssistantMessage:
			return m.Parts[0].(sdktypes.TextPart).Text
		default:
			return m.(sdktypes.SystemMessage).Parts[0].(sdktypes.ToolResultPart).Text()
		}
	}
	if sizes[len(sizes)-1] > MaxBytes {
		t.Fatalf("request sizes %v", sizes)
	}
	if text(1) != brief || text(7) != "Now sum it up." {
		t.Fatal("the person's brief or newest ask was cut")
	}
	if text(4) != later {
		t.Fatalf("the person's later note was cut (%d bytes left) while tool output was still there", len(text(4)))
	}
	if !strings.HasPrefix(text(3), "[Tool result removed") || len(text(2)) >= 9_006 {
		t.Fatal("the older tool result and the model's notes were not cut first")
	}
}

func TestFitCutsNestedArguments(t *testing.T) {
	// An earlier edit whose content sits inside a list: the nested text is
	// cut, the call's shape and its paths are kept.
	req := sdktypes.Request{Messages: sdktypes.ForModel([]sdktypes.Message{
		sdktypes.UserMsg(sdktypes.Text("Rewrite the handlers.")),
		sdktypes.AssistantMsg(sdktypes.ToolCallPart{ID: "e1", Name: "edit_files", Arguments: map[string]any{
			"edits": []any{map[string]any{"path": "handlers.go", "old": "x", "new": code(80_000)}},
		}}),
		sdktypes.ToolResults(sdktypes.ToolOK("e1", sdktypes.Text("Edited handlers.go."))),
		sdktypes.UserMsg(sdktypes.Text("Thanks. Now add tests.")),
	})}
	model := &wireModel{name: "anthropic", overhead: 2_000}
	if err := streamErr(t, Fit(model, nil), req); err != nil {
		t.Fatalf("a run with a large nested edit failed: %v", err)
	}
	sent, sizes := model.calls()
	call := sent[len(sent)-1].Messages.All()[1].(sdktypes.AssistantMessage).Parts[0].(sdktypes.ToolCallPart)
	edit := call.Arguments["edits"].([]any)[0].(map[string]any)
	content, _ := edit["new"].(string)
	if sizes[len(sizes)-1] > MaxBytes || edit["path"] != "handlers.go" || !strings.HasPrefix(content, code(1_000)) || !strings.Contains(content, "bytes cut here") {
		t.Fatalf("edit became path %v, new of %d bytes; request sizes %v", edit["path"], len(content), sizes)
	}
	// The caller's arguments are not changed.
	if orig := req.Messages.All()[1].(sdktypes.AssistantMessage).Parts[0].(sdktypes.ToolCallPart).Arguments["edits"].([]any)[0].(map[string]any)["new"]; orig != code(80_000) {
		t.Fatal("fitting changed the caller's arguments")
	}
}

func TestFitReportsWhatItChanged(t *testing.T) {
	png := sdktypes.Bytes("image/png", []byte("\x89PNG synthetic"))
	req := review(6, 20_000)
	msgs := append(req.Messages.All(), sdktypes.UserMsg(sdktypes.Text("And this one?"), sdktypes.Image(png)))
	req.Messages = sdktypes.ForModel(msgs)
	var mu sync.Mutex
	var cuts []Cut
	report := func(_ context.Context, c Cut) { mu.Lock(); cuts = append(cuts, c); mu.Unlock() }
	ctx := t.Context()
	out, err := Fit(&wireModel{name: "anthropic", overhead: 2_000}, watcher{report: report}).Stream(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	drain(out)
	mu.Lock()
	defer mu.Unlock()
	if len(cuts) != 1 || cuts[0].Media != 1 || cuts[0].Removed == 0 || cuts[0].Before <= MaxBytes || cuts[0].After > MaxBytes-fitMargin {
		t.Fatalf("reported %+v, want one report of the image and the removed results", cuts)
	}
	want := "To keep the request under the data guard's 64 KiB limit, Humagen removed "
	if s := cuts[0].Summary(); !strings.HasPrefix(s, want) || !strings.Contains(s, "left out 1 image, file or data URL the data guard cannot inspect") || strings.Contains(s, "func handler") {
		t.Fatalf("summary = %q", s)
	}
	// A request that needed no change is not reported.
	cuts = nil
	out, err = Fit(&wireModel{name: "anthropic"}, watcher{report: report}).Stream(ctx, review(1, 100))
	if err != nil {
		t.Fatal(err)
	}
	drain(out)
	if len(cuts) != 0 {
		t.Fatalf("reported %+v for a request that was sent as it was", cuts)
	}
}

func TestFitNeverSendsTheSameRequestTwice(t *testing.T) {
	// Small steps with signed reasoning, which are never folded: their
	// markup puts the wire over the limit and no part is worth cutting.
	// The request is sent once, and the error does not say anything was
	// shortened.
	req := steps(30, true)
	size := requestSize(req.Messages.All(), req)
	if size > MaxBytes-fitMargin {
		t.Fatalf("fixture is %d bytes, want it within the first budget", size)
	}
	// The markup the measure leaves out puts the wire over the limit.
	model := &wireModel{name: "anthropic", overhead: MaxBytes - size + 4_000}
	err := streamErr(t, Fit(model, nil), req)
	if sent, _ := model.calls(); len(sent) != 1 {
		t.Fatalf("sent %d times, want once: a second try could only send the same bytes", len(sent))
	}
	if !IsSize(err) || strings.Contains(err.Error(), "shortened") {
		t.Fatalf("err = %v, want a size refusal that does not claim a cut", err)
	}
}

func TestFitSizeRefusalIsNotRetriedOnAnotherModel(t *testing.T) {
	// The ask alone is over the limit: nothing may be cut, so the run
	// fails with the reason, once, and the fallback model is not tried.
	req := sdktypes.Request{Messages: sdktypes.ForModel([]sdktypes.Message{sdktypes.UserMsg(sdktypes.Text(code(80_000)))})}
	primary, secondary := &wireModel{name: "anthropic"}, &wireModel{name: "openai"}
	chain, err := fallback.Of(Fit(primary, nil), Fit(secondary, nil))
	if err != nil {
		t.Fatal(err)
	}
	err = streamErr(t, chain, req)
	if err == nil {
		t.Fatal("an ask over the limit was sent")
	}
	if sent, _ := primary.calls(); len(sent) != 1 {
		t.Fatalf("primary tried %d times, want 1: nothing could be cut", len(sent))
	}
	if sent, _ := secondary.calls(); len(sent) != 0 {
		t.Fatalf("the fallback model was sent the same refused request %d times", len(sent))
	}
	if !errors.Is(err, errDenied) || !IsSize(err) || !run.IsNonRetryable(err) || sdktypes.KindOf(err) != sdktypes.ErrorKindInvalidRequest {
		t.Fatalf("err = %v (kind %s), want a non-retryable size refusal of an invalid request", err, sdktypes.KindOf(err))
	}
	want := "data guard: request withheld by policy: chat request exceeds 65536 bytes"
	if msg := err.Error(); !strings.Contains(msg, want) || !strings.Contains(msg, "start a new conversation or ask for less at once") || strings.Contains(msg, "func handler") {
		t.Fatalf("err = %q, want the limit and what to do, without the request", msg)
	}
	if strings.Contains(err.Error(), "all 2 providers failed") {
		t.Fatalf("err = %q names a fallback that never ran", err)
	}
}

func TestFitReplacesMediaTheGuardCannotInspect(t *testing.T) {
	png := sdktypes.Bytes("image/png", []byte("\x89PNG\r\n\x1a\nsynthetic screenshot"))
	pdf := sdktypes.Bytes("application/pdf", []byte("%PDF-1.7 synthetic"))
	inline := "Logo: data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg== end"
	jsonResult, err := sdktypes.JSON(map[string]string{"src": "data:image/gif;base64,R0lGODlhAQABAAAAACw="})
	if err != nil {
		t.Fatal(err)
	}
	req := sdktypes.Request{Messages: sdktypes.ForModel([]sdktypes.Message{
		sdktypes.UserMsg(sdktypes.Text("What does the page show?"), sdktypes.Image(png), sdktypes.Document(pdf)),
		sdktypes.AssistantMsg(sdktypes.ToolCallPart{ID: "c1", Name: "browser_take_screenshot", Arguments: map[string]any{}}),
		sdktypes.ToolResults(sdktypes.ToolOK("c1", sdktypes.Text("Took a screenshot."), sdktypes.Image(png), sdktypes.Text(inline), jsonResult)),
	})}
	model := &wireModel{name: "anthropic"}
	if err := streamErr(t, Fit(model, nil), req); err != nil {
		t.Fatal(err)
	}
	sent, _ := model.calls()
	msgs := sent[0].Messages.All()
	for _, m := range msgs {
		for _, p := range partsOf(m) {
			if sdktypes.IsMedia(p) {
				t.Fatalf("sent a %s part", p.Kind())
			}
			if r, ok := p.(sdktypes.ToolResultPart); ok && r.HasMedia() {
				t.Fatal("sent a tool result with media")
			}
		}
	}
	ask := msgs[0].(sdktypes.UserMessage).Parts
	if len(ask) != 3 || ask[1] != sdktypes.Text("[image omitted: the data guard cannot inspect images]") || ask[2] != sdktypes.Text("[document omitted: the data guard cannot inspect documents]") {
		t.Fatalf("attachments became %+v", ask)
	}
	result := msgs[2].(sdktypes.SystemMessage).Parts[0].(sdktypes.ToolResultPart)
	text := result.Text()
	if result.CallID != "c1" || !strings.Contains(text, "Took a screenshot.\n[image omitted: the data guard cannot inspect images]") ||
		!strings.Contains(text, "Logo: [data URL omitted: the data guard cannot inspect embedded media] end") || strings.Contains(text, "base64") {
		t.Fatalf("tool result became %q", text)
	}
	if !json.Valid(result.Parts[3].(sdktypes.JSONPart).JSON) {
		t.Fatal("a data URL note broke the JSON result")
	}
	// The caller's messages keep their media.
	if !req.Messages.All()[2].(sdktypes.SystemMessage).Parts[0].(sdktypes.ToolResultPart).HasMedia() {
		t.Fatal("fitting changed the caller's messages")
	}
}

func TestFitPassesOtherRefusalsOn(t *testing.T) {
	// A policy refusal is for one destination: another model may be
	// allowed, so the fallback chain still decides.
	policy := &Refusal{Reason: ReasonPolicy, Destination: "api.example.invalid"}
	inner := providerFunc(func(context.Context, sdktypes.Request) (<-chan sdktypes.Delta, error) { return nil, policy })
	_, err := Fit(inner, nil).Stream(t.Context(), review(1, 10))
	if !errors.Is(err, policy) || sdktypes.KindOf(err) == sdktypes.ErrorKindInvalidRequest {
		t.Fatalf("err = %v, want the policy refusal as it was", err)
	}
}

// watcher is a Watcher of a test's turn.
type watcher struct {
	asked  string
	report func(context.Context, Cut)
	// prompts are what the host writes into a turn itself.
	prompts []string
}

func (w watcher) Asked(context.Context) string { return w.asked }

func (w watcher) Wrote(text string) bool { return slices.Contains(w.prompts, text) }

func (w watcher) Report(ctx context.Context, c Cut) {
	if w.report != nil {
		w.report(ctx, c)
	}
}

type providerFunc func(context.Context, sdktypes.Request) (<-chan sdktypes.Delta, error)

func (f providerFunc) Stream(ctx context.Context, req sdktypes.Request) (<-chan sdktypes.Delta, error) {
	return f(ctx, req)
}

// steps is a run of n small tool steps after an ask, each thinking signed
// when signed is true.
func steps(n int, signed bool) sdktypes.Request {
	msgs := []sdktypes.Message{
		sdktypes.SystemMsg(sdktypes.Text("You check repositories.")),
		sdktypes.UserMsg(sdktypes.Text("Check every package for a missing license header.")),
	}
	for i := range n {
		id := fmt.Sprintf("call_%03d", i)
		var parts []sdktypes.AssistantPart
		if signed {
			parts = append(parts, sdktypes.ThinkingPart{Text: "Next package.", Signature: "c2lnbmVkIHRoaW5raW5n"})
		}
		parts = append(parts, sdktypes.ToolCallPart{ID: id, Name: "read_file", Arguments: map[string]any{"path": fmt.Sprintf("pkg/p%03d/doc.go", i)}})
		msgs = append(msgs, sdktypes.AssistantMsg(parts...), sdktypes.ToolResults(sdktypes.ToolOK(id, sdktypes.Text("package p // no header"))))
	}
	return sdktypes.Request{Messages: sdktypes.ForModel(msgs), Tools: review(0, 0).Tools}
}

// paired reports whether every tool call in msgs is answered later and
// every result answers an earlier call.
func paired(msgs []sdktypes.Message) bool {
	open := map[string]bool{}
	for _, m := range msgs {
		for _, p := range partsOf(m) {
			switch v := p.(type) {
			case sdktypes.ToolCallPart:
				open[v.ID] = true
			case sdktypes.ToolResultPart:
				if !open[v.CallID] {
					return false
				}
				delete(open, v.CallID)
			}
		}
	}
	return len(open) == 0
}

func TestFitFoldsOldStepsUnderTheFieldLimit(t *testing.T) {
	req := steps(120, false)
	if n := requestFields(req.Messages.All(), req); n <= MaxFields {
		t.Fatalf("fixture has %d fields, want it over %d", n, MaxFields)
	}
	model := &wireModel{name: "anthropic"}
	var cuts []Cut
	if err := streamErr(t, Fit(model, watcher{report: func(_ context.Context, c Cut) { cuts = append(cuts, c) }}), req); err != nil {
		t.Fatalf("a 120-step run failed: %v", err)
	}
	sent, _ := model.calls()
	got := sent[len(sent)-1].Messages.All()
	if n := requestFields(got, req); n > MaxFields {
		t.Fatalf("sent %d fields", n)
	}
	if !paired(got) {
		t.Fatal("a folded request split a call from its result")
	}
	if userText(got[1]) != "Check every package for a missing license header." {
		t.Fatal("the ask was folded")
	}
	all := req.Messages.All()
	if last, want := got[len(got)-1].(sdktypes.SystemMessage).Parts[0].(sdktypes.ToolResultPart), all[len(all)-1].(sdktypes.SystemMessage).Parts[0].(sdktypes.ToolResultPart); last.CallID != want.CallID || last.Text() != want.Text() {
		t.Fatal("the newest result was folded")
	}
	// Roles keep their order: an assistant message is never next to one.
	for i := 1; i < len(got); i++ {
		_, a := got[i-1].(sdktypes.AssistantMessage)
		_, b := got[i].(sdktypes.AssistantMessage)
		if a && b {
			t.Fatalf("messages %d and %d are both the assistant's", i-1, i)
		}
	}
	note := got[2].(sdktypes.AssistantMessage).Parts[0].(sdktypes.TextPart).Text
	if !strings.HasPrefix(note, "[8 earlier tool steps were folded here to keep the request within the 1024 text fields the data guard reads. They called: read_file {\"path\":\"pkg/p000/doc.go\"}") {
		t.Fatalf("first note = %.200q", note)
	}
	if len(cuts) != 1 || cuts[0].Folded == 0 || cuts[0].Folded%foldStep != 0 || !strings.Contains(cuts[0].Summary(), "folded") {
		t.Fatalf("reported %+v", cuts)
	}
}

func TestFitNeverFoldsSignedReasoning(t *testing.T) {
	req := steps(120, true)
	model := &wireModel{name: "anthropic"}
	err := streamErr(t, Fit(model, nil), req)
	var refusal *Refusal
	if !errors.As(err, &refusal) || refusal.Reason != ReasonFields || sdktypes.KindOf(err) != sdktypes.ErrorKindInvalidRequest {
		t.Fatalf("err = %v, want a refusal for fields the fallback chain does not repeat", err)
	}
	sent, _ := model.calls()
	for _, r := range sent {
		if r.Messages.Len() != req.Messages.Len() {
			t.Fatalf("a step with signed reasoning was folded: %d messages of %d", r.Messages.Len(), req.Messages.Len())
		}
	}
	if len(sent) != 1 {
		t.Fatalf("sent %d times, want once: nothing could be folded", len(sent))
	}
}

func TestFitCutsArgumentsWithoutDroppingThem(t *testing.T) {
	// The start of the content is dense with escaped characters and the
	// rest is plain: a cut must count the escapes where it cuts, or it
	// falls short and drops the whole call's arguments.
	content := strings.Repeat("\"\n", 6_000) + strings.Repeat("a", 60_000)
	req := sdktypes.Request{Messages: sdktypes.ForModel([]sdktypes.Message{
		sdktypes.UserMsg(sdktypes.Text("Write the fixture.")),
		sdktypes.AssistantMsg(sdktypes.ToolCallPart{ID: "w1", Name: "write_file", Arguments: map[string]any{"path": "fixture.txt", "content": content}}),
		sdktypes.ToolResults(sdktypes.ToolOK("w1", sdktypes.Text("Wrote fixture.txt."))),
		sdktypes.UserMsg(sdktypes.Text("Now check it.")),
	})}
	model := &wireModel{name: "anthropic", overhead: 1_000}
	if err := streamErr(t, Fit(model, nil), req); err != nil {
		t.Fatal(err)
	}
	sent, sizes := model.calls()
	call := sent[len(sent)-1].Messages.All()[1].(sdktypes.AssistantMessage).Parts[0].(sdktypes.ToolCallPart)
	kept, _ := call.Arguments["content"].(string)
	if call.Arguments["path"] != "fixture.txt" || !strings.HasPrefix(kept, strings.Repeat("\"\n", 6_000)) || sizes[len(sizes)-1] > MaxBytes {
		t.Fatalf("arguments became %d keys, content of %d bytes; request sizes %v", len(call.Arguments), len(kept), sizes)
	}
}

func TestFitKeepsTheAskFromTheStepLimitPrompt(t *testing.T) {
	ask := "Please review: " + code(60_000)
	for _, tc := range []struct {
		name  string
		last  string
		watch Watcher
	}{
		// The SDK's own step-limit prompt is not the person's.
		{"step limit", agent.DefaultForceFinalPrompt, nil},
		// A message the SDK adds that Fit does not know by its words: the
		// turn's ask, as the platform names it, decides.
		{"named ask", "Continue from the handoff above.", watcher{asked: ask}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := sdktypes.Request{Messages: sdktypes.ForModel([]sdktypes.Message{
				sdktypes.SystemMsg(sdktypes.Text("You review pull requests.")),
				sdktypes.UserMsg(sdktypes.Text("Hello.")),
				sdktypes.AssistantMsg(sdktypes.Text("Hi.")),
				sdktypes.UserMsg(sdktypes.Text(ask)),
				sdktypes.AssistantMsg(sdktypes.ToolCallPart{ID: "c1", Name: "read_file", Arguments: map[string]any{"path": "a.go"}}),
				sdktypes.ToolResults(sdktypes.ToolOK("c1", sdktypes.Text("package a"))),
				sdktypes.UserMsg(sdktypes.Text(tc.last)),
			})}
			model := &wireModel{name: "anthropic"}
			_ = streamErr(t, Fit(model, tc.watch), req)
			sent, _ := model.calls()
			for _, r := range sent {
				if userText(r.Messages.All()[3]) != ask {
					t.Fatal("the person's newest ask was cut")
				}
			}
		})
	}
}

// openModel is a wireModel that, like the guard of a project inspected for
// secrets alone, reads a request of any count of text fields.
func openModel() *wireModel { return &wireModel{name: "anthropic", fieldOverhead: -1 << 30} }

func TestFitFoldsOnlyWhereTheGuardCounts(t *testing.T) {
	req := steps(120, false)
	model := openModel()
	if err := streamErr(t, Fit(model, nil), req); err != nil {
		t.Fatal(err)
	}
	if sent, _ := model.calls(); len(sent) != 1 || sent[0].Messages.Len() != req.Messages.Len() {
		t.Fatal("a request the guard reads at any count was folded")
	}
}

func TestFitFoldsTheRestOfTheTurnOnceTheGuardCounted(t *testing.T) {
	model := &wireModel{name: "anthropic"}
	fit := Fit(model, nil)
	if err := streamErr(t, fit, steps(120, false)); err != nil {
		t.Fatal(err)
	}
	if sent, _ := model.calls(); len(sent) != 2 {
		t.Fatalf("first request sent %d times, want twice: as it was, then folded", len(sent))
	}
	// The turn's next request is folded before it is sent.
	if err := streamErr(t, fit, steps(121, false)); err != nil {
		t.Fatal(err)
	}
	if sent, _ := model.calls(); len(sent) != 3 {
		t.Fatalf("%d requests in all, want the next one sent once, folded", len(sent))
	}
}

// toolset is n tool definitions of one small schema each.
func toolset(n int) []sdktypes.ToolDef {
	tools := make([]sdktypes.ToolDef, n)
	for i := range tools {
		tools[i] = sdktypes.ToolDef{Name: fmt.Sprintf("tool_%02d", i), Description: "Read a file in the repository.", Parameters: sdktypes.ParameterSchema{
			Type: "object", Required: []string{"path"}, Properties: map[string]sdktypes.PropertyDef{"path": {Type: "string", Description: "The path."}}}}
	}
	return tools
}

func TestFitFoldsByEachFormatsShareOfTheFields(t *testing.T) {
	// Each format's share of the measure, for the messages and for the tool
	// definitions apart, as the real adapters write them: an OpenAI
	// Responses tool step takes 16 fields where the measure has 20, and a
	// tool definition 18 where it has 15. The guard's count of the messages
	// alone decides how far to fold, in one fold.
	for _, format := range []struct {
		name            string
		messages, fixed float64
	}{
		{"anthropic", 1.05, 1.0},
		{"openai-chat", 0.9, 1.2},
		{"openai-responses", 0.8, 1.2},
		{"gemini", 0.7, 1.0},
	} {
		for _, n := range []int{20, 40} {
			for _, length := range []int{120, 200} {
				t.Run(fmt.Sprintf("%s/%d-tools/%d-steps", format.name, n, length), func(t *testing.T) {
					req := steps(length, false)
					req.Tools = toolset(n)
					model := &wireModel{name: format.name, messageScale: format.messages, fixedScale: format.fixed}
					if err := streamErr(t, Fit(model, nil), req); err != nil {
						t.Fatalf("the run failed: %v", err)
					}
					if sent, _ := model.calls(); len(sent) != 2 {
						t.Fatalf("sent %d times, want twice: as it was, then folded once", len(sent))
					}
				})
			}
		}
	}
}

func TestFitSaysWhenTheToolsAloneAreTooMany(t *testing.T) {
	// The tool definitions alone are over the guard's limit: no fold makes
	// room, and the refusal says the tools are why.
	req := steps(10, false)
	req.Tools = toolset(80)
	model := &wireModel{name: "anthropic"}
	err := streamErr(t, Fit(model, nil), req)
	if sent, _ := model.calls(); len(sent) != 1 {
		t.Fatalf("sent %d times, want once: no fold can make room", len(sent))
	}
	if err == nil || !strings.Contains(err.Error(), "the agent's instructions and tool definitions alone take ") ||
		!strings.Contains(err.Error(), "too many for a project the guard inspects with its model: give the agent fewer tools") {
		t.Fatalf("err = %v, want it to say the tools alone are too many", err)
	}
}

// bigResult is a tool result holding a JSON document of about n fields.
func bigResult(n int) string {
	entries := make([]string, n/2)
	for i := range entries {
		entries[i] = fmt.Sprintf(`"k%03d":"v"`, i)
	}
	return "{" + strings.Join(entries, ",") + "}"
}

func TestFitBlamesTheConversationWhenItIsTheCause(t *testing.T) {
	// 40 tool definitions take more than half the guard's fields, and the
	// newest tool result alone about 1,000: folding the older steps leaves
	// the newest result over the limit by itself, so the conversation is
	// why, not the tools.
	req := steps(10, false)
	msgs := append(req.Messages.All(),
		sdktypes.AssistantMsg(sdktypes.ToolCallPart{ID: "call_big", Name: "read_file", Arguments: map[string]any{"path": "big.json"}}),
		sdktypes.ToolResults(sdktypes.ToolOK("call_big", sdktypes.Text(bigResult(1_000)))))
	req.Messages = sdktypes.ForModel(msgs)
	req.Tools = toolset(40)
	model := &wireModel{name: "anthropic"}
	err := streamErr(t, Fit(model, nil), req)
	if err == nil || !strings.Contains(err.Error(), "separate text fields, more than the 1024 the guard reads at once") || strings.Contains(err.Error(), "tool definitions alone") {
		t.Fatalf("err = %v, want the conversation's fields as the reason, not the tools", err)
	}
}

// Large fixed tool lists cannot be repaired by folding or cutting messages.
// A bounded discovery window leaves space for Fit to do its usual work,
// even with a long completed tool history.
func TestFitCumulativeToolDefinitionsVersusBoundedWindow(t *testing.T) {
	for _, tc := range []struct {
		name                           string
		count, properties, description int
		reason                         Reason
	}{
		{"fields", 24, 16, 0, ReasonFields},
		{"bytes", 16, 3, 5000, ReasonSize},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := steps(0, false)
			var defs []sdktypes.ToolDef
			for i := range tc.count {
				props := map[string]sdktypes.PropertyDef{}
				for j := range tc.properties {
					props[fmt.Sprintf("arg%d", j)] = sdktypes.PropertyDef{Type: "string", Description: "A described parameter."}
				}
				defs = append(defs, sdktypes.ToolDef{Name: fmt.Sprintf("tool_%d", i), Description: strings.Repeat("Read the workspace. ", tc.description/20), Parameters: sdktypes.ParameterSchema{Type: "object", Properties: props}})
			}
			req.Tools = defs
			err := streamErr(t, Fit(&wireModel{name: "test"}, nil), req)
			var refused *Refusal
			if !errors.As(err, &refused) || refused.Reason != tc.reason {
				t.Fatalf("unbounded fixed tools: got %v; want %v", err, tc.reason)
			}
			req = steps(55, false)
			req.Tools = defs
			if err := streamErr(t, Fit(&wireModel{name: "test"}, nil), req); err == nil {
				t.Fatal("long history unexpectedly fit with unbounded fixed definitions")
			}
			req.Tools = defs[:3]
			model := &wireModel{name: "test"}
			if err := streamErr(t, Fit(model, nil), req); err != nil {
				t.Fatalf("bounded window could not fit long history: %v", err)
			}
			sent, sizes := model.calls()
			if !paired(sent[len(sent)-1].Messages.All()) || sizes[len(sizes)-1] > MaxBytes {
				t.Fatal("fitted history did not retain tool call/result pairs or exceeded size limit")
			}
		})
	}
}
