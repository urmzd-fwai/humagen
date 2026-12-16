package dataguard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/urmzd/humagen-sdk/agent/provider/wrapper"
	sdktypes "github.com/urmzd/humagen-sdk/agent/types"
)

// Fit returns p sending each request in a form the guard can inspect, and
// within its limit (MaxBytes), instead of failing the run on a refusal no
// model could pass:
//
//   - Media the guard cannot inspect (images, audio, video, documents,
//     files and data URLs) is replaced by a short note, wherever it is: a
//     tool's result, such as a browser screenshot, a person's attachment,
//     or a model's own output.
//   - A request that would be over the limit is cut before it is sent, the
//     way a compaction would shorten it, but without a model call. Tool
//     output goes first and a person's words last: older tool results,
//     then the model's own text and the arguments of its tool calls, then
//     the newest tool results, then the person's other messages, each
//     oldest first. The system prompt, the tools, the person's first and
//     newest messages and the model's reasoning are never cut. Each cut
//     leaves a note for the model, and report is told, so the person can
//     be too.
//   - The request is measured as the Humagen SDK holds it, with an
//     allowance for each block's markup, so a margin is left. When the
//     transport still measures it over the limit, it is cut further by as
//     much as it was over and sent again, at most fitAttempts times in all,
//     and never twice the same.
//   - A request still over the limit fails with an error the fallback chain
//     does not pass on: every model meets the same limit.
//
// Nothing here weakens the guard: every request is still inspected whole.
// The cuts are a pure function of the request, so a replayed turn sends
// the same bytes.
//
// report, when not nil, is told about each request Fit changed and sent,
// with the request's context. It may be called from any goroutine.
func Fit(p sdktypes.Provider, report func(context.Context, Cut)) sdktypes.Provider {
	f := &fitted{report: report}
	f.Base = wrapper.NewBase(p, func(next sdktypes.Provider) sdktypes.Provider { return Fit(next, report) })
	return f
}

type fitted struct {
	wrapper.Base
	report func(context.Context, Cut)
}

const (
	// fitMargin is the room left for what a provider's wire form adds to
	// the measured request beyond its blocks: the model and its settings.
	fitMargin = 6 << 10
	// fitSlack is how much further under the limit a request is cut after
	// the transport measured it over.
	fitSlack = 1 << 10
	// fitAttempts is how many times one request is fitted and sent.
	fitAttempts = 3
)

// Cut is what Fit changed in a request it sent: never its content, only
// counts and sizes.
type Cut struct {
	// Media is how many media parts and data URLs became a note.
	Media int
	// Removed is how many parts were replaced whole by a note.
	Removed int
	// Shortened is how many parts were cut, keeping their start.
	Shortened int
	// Before and After are the request's measured size, in bytes, before
	// and after the cuts.
	Before, After int
}

// Changed reports whether anything was changed.
func (c Cut) Changed() bool { return c.Media+c.Removed+c.Shortened > 0 }

// Summary says what was changed, in words a person reads.
func (c Cut) Summary() string {
	var b strings.Builder
	if c.Removed+c.Shortened > 0 {
		fmt.Fprintf(&b, "To keep the request under %s, Humagen", guardLimit)
		if c.Removed > 0 {
			fmt.Fprintf(&b, " removed %s", count(c.Removed, "earlier part", "earlier parts"))
		}
		if c.Removed > 0 && c.Shortened > 0 {
			b.WriteString(" and")
		}
		if c.Shortened > 0 {
			fmt.Fprintf(&b, " shortened %s", count(c.Shortened, "part", "parts"))
		}
		b.WriteString(" of the conversation. The model saw a note at each cut.")
	}
	if c.Media > 0 {
		if b.Len() > 0 {
			b.WriteString(" ")
		}
		fmt.Fprintf(&b, "Humagen left out %s the data guard cannot inspect, and the model saw a note in place of each.", count(c.Media, "image, file or data URL", "images, files or data URLs"))
	}
	return b.String()
}

func count(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// Stream implements sdktypes.Provider.
func (f *fitted) Stream(ctx context.Context, req sdktypes.Request) (<-chan sdktypes.Delta, error) {
	budget := MaxBytes - fitMargin
	var last fitResult
	for attempt := 1; ; attempt++ {
		sent, cut := fitRequest(req, budget)
		if attempt > 1 && cut.size >= last.size {
			// The cuts left nothing more to take: sending the same bytes
			// again would meet the same refusal.
			return nil, &sizeStop{err: last.err, cut: last.Removed+last.Shortened > 0}
		}
		out, err := f.Base.Stream(ctx, sent)
		if err == nil {
			var first sdktypes.Delta
			var open bool
			if first, open, err = firstDelta(ctx, out); err != nil {
				return nil, err
			}
			e, failed := first.(sdktypes.ErrorDelta)
			if !failed || !IsSize(e.Error) {
				if f.report != nil && cut.Changed() {
					f.report(ctx, cut.Cut)
				}
				return replay(ctx, first, open, out), nil
			}
			err = e.Error
		}
		if !IsSize(err) {
			return nil, err
		}
		cut.err = err
		var over *Refusal
		if attempt < fitAttempts && !cut.exhausted && errors.As(err, &over) && over.Size > MaxBytes {
			// The wire was over by as much as the measured request must
			// shrink.
			budget = cut.size - (over.Size - MaxBytes) - fitSlack
			if budget > 0 {
				last = cut
				continue
			}
		}
		return nil, &sizeStop{err: err, cut: cut.Removed+cut.Shortened > 0}
	}
}

// firstDelta waits for the stream's first delta. open is false for a
// stream that closed without one.
func firstDelta(ctx context.Context, in <-chan sdktypes.Delta) (d sdktypes.Delta, open bool, err error) {
	select {
	case d, open = <-in:
		return d, open, nil
	case <-ctx.Done():
		go drain(in)
		return nil, false, ctx.Err()
	}
}

// replay is the stream that first came from: first, then the rest of in.
func replay(ctx context.Context, first sdktypes.Delta, open bool, in <-chan sdktypes.Delta) <-chan sdktypes.Delta {
	out := make(chan sdktypes.Delta)
	go func() {
		defer close(out)
		if !open {
			return
		}
		for d := first; ; {
			select {
			case out <- d:
			case <-ctx.Done():
				drain(in)
				return
			}
			var ok bool
			if d, ok = <-in; !ok {
				return
			}
		}
	}()
	return out
}

func drain(in <-chan sdktypes.Delta) {
	for range in {
	}
}

// sizeStop is a request still over the limit after it was cut. Its kind is
// an invalid request, which the Humagen SDK's fallback rule never passes to
// the next model (fallback.DefaultFallbackOn): that model would be refused
// the same. Its text is the refusal's, so the person reads the reason.
type sizeStop struct {
	err error
	cut bool
}

func (e *sizeStop) Error() string {
	if e.cut {
		return e.err.Error() + ", even with older tool results and messages shortened; start a new conversation or ask for less at once"
	}
	return e.err.Error() + "; start a new conversation or ask for less at once"
}

func (e *sizeStop) Unwrap() error { return e.err }

// ErrorKind implements sdktypes.KindReporter.
func (e *sizeStop) ErrorKind() sdktypes.ErrorKind { return sdktypes.ErrorKindInvalidRequest }

// fitResult says what fitRequest did.
type fitResult struct {
	Cut
	// exhausted is true when the request is still over the budget with
	// everything that may be cut removed: a lower budget cuts nothing more.
	exhausted bool
	// size is the request's measured size as fitted.
	size int
	// err is the transport's refusal of the request, once it was sent.
	err error
}

// Spot ranks: the order in which parts of a request are cut. Tool output
// goes before the model's own words, and a person's words go last.
const (
	rankOldResult = iota
	rankModel
	rankNewResult
	rankPerson
)

// spot is one part of the request that may be cut.
type spot struct {
	msg, part int
	rank      int
}

// fitRequest is req with its media replaced by notes and, when it measures
// over budget bytes, cut to fit it (see Fit).
func fitRequest(req sdktypes.Request, budget int) (sdktypes.Request, fitResult) {
	msgs := req.Messages.All()
	var res fitResult
	for i, m := range msgs {
		msgs[i] = withoutMedia(m, &res.Media)
	}
	res.Before = requestSize(msgs, req)
	need := res.Before - budget
	if need > 0 {
		for _, s := range spots(msgs) {
			if need <= 0 {
				break
			}
			saved, whole := shrink(msgs, s, need)
			if saved > 0 {
				need -= saved
				if whole {
					res.Removed++
				} else {
					res.Shortened++
				}
			}
		}
		res.exhausted = need > 0
	}
	res.size = budget + need
	res.After = res.size
	req.Messages = sdktypes.ForModel(msgs)
	return req, res
}

// Allowances for what a provider's encoding adds to each block and each
// message beyond the measured JSON: a type tag, ids and nesting.
const (
	partMarkup    = 32
	messageMarkup = 16
)

// requestSize is how many bytes msgs, req's tools and req's schema take as
// JSON, with an allowance for each block's markup: close to what a
// provider sends for them.
func requestSize(msgs []sdktypes.Message, req sdktypes.Request) int {
	markup := 0
	for _, m := range msgs {
		markup += messageMarkup
		for _, p := range partsOf(m) {
			markup += partMarkup
			if r, ok := p.(sdktypes.ToolResultPart); ok {
				markup += partMarkup * len(r.Parts)
			}
		}
	}
	raw, err := json.Marshal(struct {
		Messages []sdktypes.Message
		Tools    []sdktypes.ToolDef
		Schema   *sdktypes.ParameterSchema
	}{msgs, req.Tools, req.Schema})
	if err == nil {
		return len(raw) + markup
	}
	// Every part the SDK defines encodes. Should one not, count the text.
	n := markup
	for _, m := range msgs {
		for _, p := range partsOf(m) {
			n += partSize(p)
		}
	}
	return n
}

// spots lists what may be cut, in the order it is cut (see the ranks). The
// system prompt, the person's first message (the brief) and newest message
// (the ask), and the model's reasoning are never listed.
func spots(msgs []sdktypes.Message) []spot {
	newestResults, brief, ask := -1, -1, -1
	for i, m := range msgs {
		if slices.ContainsFunc(partsOf(m), isToolResult) {
			newestResults = i
		}
		if u, ok := m.(sdktypes.UserMessage); ok && slices.ContainsFunc(u.Parts, func(p sdktypes.UserPart) bool { _, ok := p.(sdktypes.TextPart); return ok }) {
			if brief < 0 {
				brief = i
			}
			ask = i
		}
	}
	var out []spot
	for i, m := range msgs {
		for j, p := range partsOf(m) {
			switch v := p.(type) {
			case sdktypes.ToolResultPart:
				rank := rankOldResult
				if i == newestResults {
					rank = rankNewResult
				}
				out = append(out, spot{i, j, rank})
			case sdktypes.TextPart:
				switch m.(type) {
				case sdktypes.AssistantMessage:
					out = append(out, spot{i, j, rankModel})
				case sdktypes.UserMessage:
					if i != brief && i != ask {
						out = append(out, spot{i, j, rankPerson})
					}
				}
			case sdktypes.ToolCallPart:
				if len(v.Arguments) > 0 {
					out = append(out, spot{i, j, rankModel})
				}
			}
		}
	}
	slices.SortStableFunc(out, func(a, b spot) int { return a.rank - b.rank })
	return out
}

func isToolResult(p sdktypes.Part) bool { _, ok := p.(sdktypes.ToolResultPart); return ok }

// guardLimit names the limit in the notes a model reads.
var guardLimit = fmt.Sprintf("the data guard's %d KiB limit", MaxBytes>>10)

// minKept is the least of a part worth keeping when it is cut: below it the
// part is removed whole.
const minKept = 512

// shrink cuts the part at s by about need bytes, or removes it whole, and
// returns how many bytes it saved and whether it was removed whole. A tool
// result before the newest is always removed whole.
func shrink(msgs []sdktypes.Message, s spot, need int) (saved int, whole bool) {
	p := partsOf(msgs[s.msg])[s.part]
	size := partSize(p)
	var next sdktypes.Part
	switch v := p.(type) {
	case sdktypes.ToolResultPart:
		text := v.Text()
		note := fmt.Sprintf("[Tool result removed to keep the request under %s: it was %d bytes. Call the tool again if you need it.]", guardLimit, len(text))
		if s.rank == rankNewResult {
			note = fmt.Sprintf("[Tool result removed: at %d bytes it does not fit %s with the rest of the request. Ask the tool for a smaller part.]", len(text), guardLimit)
		}
		kept := note
		if s.rank != rankOldResult {
			kept = cutText(text, size-need, note)
		}
		whole = kept == note
		v.Parts = []sdktypes.ToolOutputPart{sdktypes.Text(kept)}
		next = v
	case sdktypes.TextPart:
		note := "[Earlier message removed to keep the request under " + guardLimit + ".]"
		kept := cutText(v.Text, size-need, note)
		whole = kept == note
		next = sdktypes.Text(kept)
	case sdktypes.ToolCallPart:
		v.Arguments, whole = cutArguments(v.Arguments, need)
		next = v
	default:
		return 0, false
	}
	saved = size - partSize(next)
	if saved <= 0 {
		return 0, false
	}
	setPart(msgs, s.msg, s.part, next)
	return saved, whole
}

// cutText is text kept to about keep bytes as JSON, with a note where it
// was cut, or the removed note when too little of it would be left.
func cutText(text string, keep int, removed string) string {
	quoted := quotedLen(text)
	cut := fmt.Sprintf("\n[%%d bytes cut here to keep the request under %s.]", guardLimit)
	keep -= quotedLen(cut) + 8
	if keep < minKept || quoted == 0 {
		return removed
	}
	// Escapes make JSON longer than the text: keep the same share of both.
	n := len(text) * keep / quoted
	if n >= len(text) {
		return text
	}
	head := strings.ToValidUTF8(text[:n], "")
	return head + fmt.Sprintf(cut, len(text)-len(head))
}

// maxArgDepth bounds how deep cutArguments looks into a call's arguments.
const maxArgDepth = 8

// cutArguments is a copy of args with its longest strings cut, at any depth
// to maxArgDepth, longest first, until about need bytes are saved, so the
// call keeps its shape. When that is not enough, as for a long list of
// numbers, the arguments are replaced whole by a note, and whole is true.
func cutArguments(args map[string]any, need int) (map[string]any, bool) {
	type leaf struct {
		path string
		s    string
		set  func(string)
	}
	var leaves []leaf
	var walk func(v any, path string, depth int) any
	walk = func(v any, path string, depth int) any {
		if depth > maxArgDepth {
			return v
		}
		switch x := v.(type) {
		case map[string]any:
			out := make(map[string]any, len(x))
			for k, item := range x {
				out[k] = walk(item, path+"/"+k, depth+1)
				if s, ok := out[k].(string); ok {
					leaves = append(leaves, leaf{path + "/" + k, s, func(c string) { out[k] = c }})
				}
			}
			return out
		case []any:
			out := make([]any, len(x))
			for i, item := range x {
				out[i] = walk(item, fmt.Sprintf("%s/%d", path, i), depth+1)
				if s, ok := out[i].(string); ok {
					leaves = append(leaves, leaf{fmt.Sprintf("%s/%d", path, i), s, func(c string) { out[i] = c }})
				}
			}
			return out
		}
		return v
	}
	out, _ := walk(args, "", 0).(map[string]any)
	slices.SortFunc(leaves, func(a, b leaf) int {
		if d := len(b.s) - len(a.s); d != 0 {
			return d
		}
		return strings.Compare(a.path, b.path)
	})
	for _, l := range leaves {
		if need <= 0 {
			break
		}
		before := quotedLen(l.s)
		kept := cutText(l.s, before-need, fmt.Sprintf("[%d bytes removed to keep the request under %s.]", len(l.s), guardLimit))
		if after := quotedLen(kept); after < before {
			l.set(kept)
			need -= before - after
		}
	}
	if need > 0 {
		note := map[string]any{"omitted": fmt.Sprintf("[These arguments were removed to keep the request under %s.]", guardLimit)}
		kept, _ := json.Marshal(out)
		if instead, _ := json.Marshal(note); len(kept) > len(instead)+minKept {
			return note, true
		}
	}
	return out, false
}

// partSize is how many bytes a part's content takes as JSON.
func partSize(p sdktypes.Part) int {
	switch v := p.(type) {
	case sdktypes.TextPart:
		return quotedLen(v.Text)
	case sdktypes.JSONPart:
		return quotedLen(string(v.JSON))
	case sdktypes.ToolResultPart:
		n := 0
		for _, o := range v.Parts {
			n += partSize(o)
		}
		return n
	case sdktypes.ToolCallPart:
		raw, _ := json.Marshal(v.Arguments)
		return len(raw)
	default:
		raw, _ := json.Marshal(p)
		return len(raw)
	}
}

func quotedLen(s string) int {
	raw, _ := json.Marshal(s)
	return len(raw)
}

// partsOf is a message's parts.
func partsOf(m sdktypes.Message) []sdktypes.Part {
	var out []sdktypes.Part
	switch v := m.(type) {
	case sdktypes.SystemMessage:
		for _, p := range v.Parts {
			out = append(out, p)
		}
	case sdktypes.UserMessage:
		for _, p := range v.Parts {
			out = append(out, p)
		}
	case sdktypes.AssistantMessage:
		for _, p := range v.Parts {
			out = append(out, p)
		}
	}
	return out
}

// setPart replaces part j of message i, on a copy of its parts.
func setPart(msgs []sdktypes.Message, i, j int, p sdktypes.Part) {
	switch v := msgs[i].(type) {
	case sdktypes.SystemMessage:
		v.Parts = slices.Clone(v.Parts)
		v.Parts[j] = p.(sdktypes.SystemPart)
		msgs[i] = v
	case sdktypes.UserMessage:
		v.Parts = slices.Clone(v.Parts)
		v.Parts[j] = p.(sdktypes.UserPart)
		msgs[i] = v
	case sdktypes.AssistantMessage:
		v.Parts = slices.Clone(v.Parts)
		v.Parts[j] = p.(sdktypes.AssistantPart)
		msgs[i] = v
	}
}

// dataURL is media written inline in text, with its encoded bytes, as the
// guard finds it (DATA_URL in deploy/data-guard/chat.py).
var dataURL = regexp.MustCompile(`(?i)data:[^\s,]{0,128};base64,[A-Za-z0-9+/_=-]*`)

// withoutMedia is m with each media part, and each data URL in text a
// person, a tool or the model wrote, replaced by a note. The guard refuses
// any request that holds one, so sending it would fail the run. The system
// prompt and the model's reasoning are not changed.
func withoutMedia(m sdktypes.Message, n *int) sdktypes.Message {
	switch v := m.(type) {
	case sdktypes.SystemMessage:
		v.Parts = mapParts(v.Parts, func(p sdktypes.SystemPart) sdktypes.SystemPart {
			if r, ok := p.(sdktypes.ToolResultPart); ok {
				return resultWithoutMedia(r, n)
			}
			return p
		})
		return v
	case sdktypes.UserMessage:
		v.Parts = mapParts(v.Parts, func(p sdktypes.UserPart) sdktypes.UserPart {
			switch x := p.(type) {
			case sdktypes.ToolResultPart:
				return resultWithoutMedia(x, n)
			case sdktypes.TextPart:
				return textWithoutMedia(x, n)
			}
			if sdktypes.IsMedia(p) {
				*n++
				return mediaNote(p)
			}
			return p
		})
		return v
	case sdktypes.AssistantMessage:
		v.Parts = mapParts(v.Parts, func(p sdktypes.AssistantPart) sdktypes.AssistantPart {
			if t, ok := p.(sdktypes.TextPart); ok {
				return textWithoutMedia(t, n)
			}
			if sdktypes.IsMedia(p) {
				*n++
				return mediaNote(p)
			}
			return p
		})
		return v
	}
	return m
}

func resultWithoutMedia(r sdktypes.ToolResultPart, n *int) sdktypes.ToolResultPart {
	r.Parts = mapParts(r.Parts, func(p sdktypes.ToolOutputPart) sdktypes.ToolOutputPart {
		switch x := p.(type) {
		case sdktypes.TextPart:
			return textWithoutMedia(x, n)
		case sdktypes.JSONPart:
			// A data URL sits in a JSON string, and the note has no quote
			// or backslash, so the JSON stays valid.
			if found := dataURL.FindAllIndex(x.JSON, -1); len(found) > 0 {
				*n += len(found)
				x.JSON = dataURL.ReplaceAll(x.JSON, []byte(dataURLNote))
			}
			return x
		}
		if sdktypes.IsMedia(p) {
			*n++
			return mediaNote(p)
		}
		return p
	})
	return r
}

const dataURLNote = "[data URL omitted: the data guard cannot inspect embedded media]"

func textWithoutMedia(t sdktypes.TextPart, n *int) sdktypes.TextPart {
	if found := dataURL.FindAllStringIndex(t.Text, -1); len(found) > 0 {
		*n += len(found)
		t.Text = dataURL.ReplaceAllLiteralString(t.Text, dataURLNote)
	}
	return t
}

// mediaNote is the note that stands for a media part.
func mediaNote(p sdktypes.Part) sdktypes.TextPart {
	kind := "file"
	switch p.(type) {
	case sdktypes.ImagePart, sdktypes.ImageOutPart:
		kind = "image"
	case sdktypes.AudioPart, sdktypes.AudioOutPart:
		kind = "audio"
	case sdktypes.VideoPart, sdktypes.VideoOutPart:
		kind = "video"
	case sdktypes.DocumentPart:
		kind = "document"
	}
	plural := kind + "s"
	if kind == "audio" {
		plural = kind
	}
	return sdktypes.Text(fmt.Sprintf("[%s omitted: the data guard cannot inspect %s]", kind, plural))
}

// mapParts is a new slice of parts with f applied to each, so the
// request's own messages are never changed.
func mapParts[P any](parts []P, f func(P) P) []P {
	if parts == nil {
		return nil
	}
	out := make([]P, len(parts))
	for i, p := range parts {
		out[i] = f(p)
	}
	return out
}
