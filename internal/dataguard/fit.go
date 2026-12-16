package dataguard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/urmzd/humagen-sdk/agent"
	"github.com/urmzd/humagen-sdk/agent/provider/wrapper"
	sdktypes "github.com/urmzd/humagen-sdk/agent/types"
)

// Fit returns p sending each request in a form the guard can inspect, and
// within its limits (MaxBytes, MaxFields), instead of failing the run on a
// refusal no model could pass:
//
//   - Media the guard cannot inspect (images, audio, video, documents,
//     files and data URLs) is replaced by a short note, wherever it is: a
//     tool's result, such as a browser screenshot, a person's attachment,
//     or a model's own output.
//   - A request the guard refuses for having more text fields than it
//     reads is folded and sent again: the oldest completed tool steps,
//     each a call and its result, become one short pair of notes for every
//     foldStep steps, so the calls and their results stay paired and the
//     roles keep their order. A step whose reasoning carries a provider's
//     signature, the newest tool results and every message the person
//     wrote are never folded. The guard applies that limit only to a
//     project it inspects with its model, so Fit folds only once the guard
//     has refused, and from then on folds each request of the turn before
//     it is sent.
//   - A request that would be over the size limit is cut before it is
//     sent, the way a compaction would shorten it, but without a model
//     call. Tool output goes first and a person's words last: older tool
//     results, then the model's own text and the arguments of its tool
//     calls, then the newest tool results, then the person's other
//     messages, each oldest first. The system prompt, the tools, the
//     person's first and newest messages and the model's reasoning are
//     never cut. Each cut leaves a note for the model.
//   - The request is measured as the Humagen SDK holds it, with an
//     allowance for each block's markup, so a margin is left. When the
//     transport still measures it over a limit, it is cut or folded
//     further by as much as it was over and sent again, at most
//     fitAttempts times in all, and never twice the same.
//   - A request still over a limit fails with an error the fallback chain
//     does not pass on: every model meets the same limit.
//
// Nothing here weakens the guard: every request is still inspected whole.
// The cuts are a pure function of the request, so a replayed turn sends
// the same bytes.
//
// watch, when not nil, names the person's words in the turn a request is
// for and is told what Fit changed in each request it sent.
func Fit(p sdktypes.Provider, watch Watcher) sdktypes.Provider {
	f := &fitted{watch: watch}
	f.Base = wrapper.NewBase(p, func(next sdktypes.Provider) sdktypes.Provider { return Fit(next, watch) })
	return f
}

// Watcher is the turn a request is for, as Fit sees it. Its methods may be
// called from any goroutine.
type Watcher interface {
	// Asked is what the person asked in the turn the request ctx carries
	// is for, or empty when that is not known. The newest message that
	// holds it is the person's ask, and is never cut: a message the Humagen
	// SDK adds, such as its step-limit prompt, is not.
	Asked(ctx context.Context) string
	// Report is told what Fit changed in a request it sent.
	Report(ctx context.Context, c Cut)
	// Wrote reports whether text is a message the host writes into a turn
	// itself, such as its prompt at the step limit: not the person's.
	Wrote(text string) bool
}

// wrote reports whether the host or the Humagen SDK wrote text, not the
// person.
func (f *fitted) wrote(text string) bool {
	return sdkAuthored(text) || (f.watch != nil && f.watch.Wrote(strings.TrimSpace(text)))
}

type fitted struct {
	wrapper.Base
	watch Watcher
	// share is what the guard's last refusal of this turn for its count
	// of text fields measured (fieldShare): once set, the limit applies
	// here, and each later request is folded before it is sent.
	mu    sync.Mutex
	share *fieldShare
}

// fieldShare is how a guard's count of a request's text fields splits:
// fixed is what the request takes outside its conversation's messages (the
// model's settings, the tool definitions and, in some formats, the
// instructions), which no fold changes; the messages took counted of the
// guard's fields where the fitter measured measured.
type fieldShare struct{ fixed, counted, measured int }

// room is the measured message fields a request may take for the guard to
// count no more than limit in all. The message fields of a format are
// counted in about the same share of the measure, step for step; the fixed
// part is not scaled. It is zero or less when the fixed part alone leaves
// no room.
func (s fieldShare) room(limit int) int {
	if s.counted <= 0 {
		return limit - s.fixed
	}
	return (limit - s.fixed) * s.measured / s.counted
}

func (f *fitted) learned() *fieldShare {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.share
}

func (f *fitted) learn(s fieldShare) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.share = &s
}

const (
	// fitMargin is the room left for what a provider's wire form adds to
	// the measured request beyond its blocks: the model and its settings.
	fitMargin = 6 << 10
	// fitSlack is how much further under the limit a request is cut after
	// the transport measured it over.
	fitSlack = 1 << 10
	// fieldMargin is the room left under MaxFields for what the measure of
	// fields cannot see, and fieldSlack how much further under it a
	// request is folded after the transport counted it over.
	fieldMargin = 64
	fieldSlack  = 16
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
	// Folded is how many older tool steps were folded into notes.
	Folded int
	// Before and After are the request's measured size, in bytes, before
	// and after the cuts.
	Before, After int
}

// Changed reports whether anything was changed.
func (c Cut) Changed() bool { return c.Media+c.Removed+c.Shortened+c.Folded > 0 }

// shortened reports whether the conversation was cut or folded.
func (c Cut) shortened() bool { return c.Removed+c.Shortened+c.Folded > 0 }

// Summary says what was changed, in words a person reads.
func (c Cut) Summary() string {
	var b strings.Builder
	if c.Folded > 0 {
		fmt.Fprintf(&b, "To keep the request within the %d text fields the data guard reads, Humagen folded %s into notes. The model saw which tools they called, not their results.", MaxFields, count(c.Folded, "earlier tool step", "earlier tool steps"))
	}
	if c.Removed+c.Shortened > 0 {
		if b.Len() > 0 {
			b.WriteString(" ")
		}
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
	budget := limits{bytes: MaxBytes - fitMargin, fields: math.MaxInt}
	if share := f.learned(); share != nil {
		budget.fields = max(share.room(MaxFields-fieldMargin), 1)
	}
	asked := ""
	if f.watch != nil {
		asked = f.watch.Asked(ctx)
	}
	var last fitResult
	// Each limit has its own refits: one that folds for fields says
	// nothing about how far the size is over, nor the other way round.
	refits := map[Reason]int{}
	for sends := 0; ; sends++ {
		sent, cut := fitRequest(req, budget, asked, f.wrote)
		if sends > 0 && cut.size >= last.size && cut.fields >= last.fields {
			// The cuts left nothing more to take: sending the same bytes
			// again would meet the same refusal.
			return nil, &fitStop{err: last.err, cut: last.shortened()}
		}
		out, err := f.Base.Stream(ctx, sent)
		if err == nil {
			var first sdktypes.Delta
			var open bool
			if first, open, err = firstDelta(ctx, out); err != nil {
				return nil, err
			}
			e, failed := first.(sdktypes.ErrorDelta)
			if !failed || !tooLarge(e.Error) {
				if f.watch != nil && cut.Changed() {
					f.watch.Report(ctx, cut.Cut)
				}
				return replay(ctx, first, open, out), nil
			}
			err = e.Error
		}
		if !tooLarge(err) {
			return nil, err
		}
		cut.err = err
		var over *Refusal
		if errors.As(err, &over) && refits[over.Reason] < fitAttempts-1 {
			next := budget
			switch {
			case over.Reason == ReasonSize && over.Size > MaxBytes && !cut.exhausted:
				// The wire was over by as much as the measured request
				// must shrink.
				next.bytes = cut.size - (over.Size - MaxBytes) - fitSlack
			case over.Reason == ReasonFields && over.Fields > MaxFields:
				share := fieldShare{fixed: over.Fields - over.MessageFields, counted: over.MessageFields, measured: cut.fields}
				f.learn(share)
				room := share.room(MaxFields - fieldSlack)
				// The instructions and tool definitions are why only when
				// they alone leave the conversation no room, or when the
				// conversation, folded as far as it goes, would fit by
				// itself. Otherwise the conversation is too large.
				if room <= 0 || (cut.foldedAll && share.counted <= MaxFields-fieldSlack) {
					return nil, &fitStop{err: err, cut: cut.shortened(), fixed: share.fixed}
				}
				if !cut.foldedAll {
					next.fields = room
				}
			}
			if next != budget && next.bytes > 0 && next.fields > 0 {
				refits[over.Reason]++
				budget, last = next, cut
				continue
			}
		}
		return nil, &fitStop{err: err, cut: cut.shortened()}
	}
}

// limits are the measured size and fields a request is fitted to.
type limits struct{ bytes, fields int }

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

// fitStop is a request still over a limit after it was cut. Its kind is an
// invalid request, which the Humagen SDK's fallback rule never passes to
// the next model (fallback.DefaultFallbackOn): that model would be refused
// the same. Its text is the refusal's, so the person reads the reason.
type fitStop struct {
	err error
	cut bool
	// fixed, when set, is the text fields the request's instructions and
	// tool definitions take alone, too many for the guard to read with any
	// conversation.
	fixed int
}

func (e *fitStop) Error() string {
	if e.fixed > 0 {
		return fmt.Sprintf("%s; the agent's instructions and tool definitions alone take %d of them, too many for a project the guard inspects with its model: give the agent fewer tools", e.err, e.fixed)
	}
	if e.cut {
		return e.err.Error() + ", even with the conversation shortened; start a new conversation or ask for less at once"
	}
	return e.err.Error() + "; start a new conversation or ask for less at once"
}

func (e *fitStop) Unwrap() error { return e.err }

// ErrorKind implements sdktypes.KindReporter.
func (e *fitStop) ErrorKind() sdktypes.ErrorKind { return sdktypes.ErrorKindInvalidRequest }

// fitResult says what fitRequest did.
type fitResult struct {
	Cut
	// exhausted is true when the request is still over the size budget
	// with everything that may be cut removed, and foldedAll when it is
	// still over the field budget with every step that may be folded
	// folded: a lower budget changes nothing more.
	exhausted, foldedAll bool
	// size is the request's measured size as fitted, and fields the
	// measured fields of its messages.
	size, fields int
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

// fitRequest is req with its media replaced by notes, folded when it
// counts over the field budget, and cut when it measures over the size
// budget (see Fit). asked is the person's words in the turn, if known.
func fitRequest(req sdktypes.Request, budget limits, asked string, wrote func(string) bool) (sdktypes.Request, fitResult) {
	msgs := req.Messages.All()
	var res fitResult
	for i, m := range msgs {
		msgs[i] = withoutMedia(m, &res.Media)
	}
	person := persons(msgs, asked, wrote)
	fields := messagesFields(msgs)
	if fields > budget.fields {
		var notes map[int]bool
		msgs, person, notes, res.Folded, fields = fold(msgs, person, fields, budget.fields)
		res.foldedAll = fields > budget.fields
		// A note is the fitter's own, not the person's.
		for i := range notes {
			person[i] = false
		}
	}
	res.fields = fields
	res.Before = requestSize(msgs, req)
	need := res.Before - budget.bytes
	if need > 0 {
		for _, s := range spots(msgs, person) {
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
		res.fields = messagesFields(msgs)
	}
	res.size = budget.bytes + need
	res.After = res.size
	req.Messages = sdktypes.ForModel(msgs)
	return req, res
}

// foldStep is how many older tool steps one pair of notes stands for. A
// fixed span keeps a folded start of the conversation the same from one
// request to the next, so a provider's prompt cache still reads it.
const foldStep = 8

// fold folds the oldest completed tool steps of msgs, foldStep at a time,
// into a pair of notes until the request counts no more than budget of its
// fields fields. A step is an assistant message of tool calls and the
// messages of all their results. A step whose reasoning carries a
// provider's signature, the step of the newest results, and any message
// the person wrote are never folded. Each span becomes an assistant note
// naming its calls and a user note saying their results are left out, so
// the roles keep their order and no call is left without its result.
//
// It returns the messages, the person's messages and the notes by their
// new index, how many steps were folded, and the fields left.
func fold(msgs []sdktypes.Message, person map[int]bool, fields, budget int) ([]sdktypes.Message, map[int]bool, map[int]bool, int, int) {
	newestResults := -1
	for i, m := range msgs {
		if slices.ContainsFunc(partsOf(m), isToolResult) {
			newestResults = i
		}
	}
	type step struct{ from, to int }
	var steps []step
	for i := 0; i < len(msgs); i++ {
		if end, ok := foldable(msgs, person, i); ok && end < newestResults {
			steps = append(steps, step{i, end})
			i = end
		}
	}
	// Spans of up to foldStep steps that follow one another, oldest first.
	var spans [][]step
	for _, st := range steps {
		if n := len(spans); n > 0 {
			last := spans[n-1]
			if len(last) < foldStep && last[len(last)-1].to+1 == st.from {
				spans[n-1] = append(last, st)
				continue
			}
		}
		spans = append(spans, []step{st})
	}
	replace := map[int][]sdktypes.Message{}
	skip := map[int]bool{}
	folded := 0
	for _, span := range spans {
		if fields <= budget {
			break
		}
		from, to := span[0].from, span[len(span)-1].to
		calls, removed := make([]string, 0, len(span)), 0
		for i := from; i <= to; i++ {
			removed += messageFields(msgs[i])
			if a, ok := msgs[i].(sdktypes.AssistantMessage); ok {
				for _, p := range a.Parts {
					if c, ok := p.(sdktypes.ToolCallPart); ok {
						calls = append(calls, callGist(c))
					}
				}
			}
			skip[i] = true
		}
		notes := []sdktypes.Message{
			sdktypes.AssistantMsg(sdktypes.Text(fmt.Sprintf("[%s folded here to keep the request within the %d text fields the data guard reads. They called: %s.]", count(len(span), "earlier tool step was", "earlier tool steps were"), MaxFields, strings.Join(calls, "; ")))),
			sdktypes.UserMsg(sdktypes.Text("[The results of those steps are left out. Call a tool again if you need one.]")),
		}
		replace[from] = notes
		fields -= removed - messageFields(notes[0]) - messageFields(notes[1])
		folded += len(span)
	}
	if folded == 0 {
		return msgs, person, nil, 0, fields
	}
	out := make([]sdktypes.Message, 0, len(msgs))
	outPerson, notes := map[int]bool{}, map[int]bool{}
	for i, m := range msgs {
		if r, ok := replace[i]; ok {
			for _, n := range r {
				notes[len(out)] = true
				out = append(out, n)
			}
		}
		if skip[i] {
			continue
		}
		if person[i] {
			outPerson[len(out)] = true
		}
		out = append(out, m)
	}
	return out, outPerson, notes, folded, fields
}

// foldable reports whether msgs[i] starts a completed tool step that may be
// folded, and the index of its last message: an assistant message of tool
// calls without a signed reasoning, then messages holding only the results
// of all those calls, none of them the person's.
func foldable(msgs []sdktypes.Message, person map[int]bool, i int) (int, bool) {
	a, ok := msgs[i].(sdktypes.AssistantMessage)
	if !ok {
		return 0, false
	}
	open := map[string]bool{}
	for _, p := range a.Parts {
		switch v := p.(type) {
		case sdktypes.ToolCallPart:
			open[v.ID] = true
		case sdktypes.ThinkingPart:
			if v.Signature != "" || v.Redacted {
				return 0, false
			}
		}
	}
	if len(open) == 0 {
		return 0, false
	}
	for j := i + 1; j < len(msgs) && len(open) > 0; j++ {
		parts := partsOf(msgs[j])
		if person[j] || len(parts) == 0 || !slices.ContainsFunc(parts, isToolResult) {
			return 0, false
		}
		for _, p := range parts {
			r, ok := p.(sdktypes.ToolResultPart)
			if !ok || !open[r.CallID] {
				return 0, false
			}
			delete(open, r.CallID)
		}
		if len(open) == 0 {
			return j, true
		}
	}
	return 0, false
}

// callGist names a folded call for the model: its tool and the start of its
// arguments, short enough that no gist reads as encoded data.
func callGist(c sdktypes.ToolCallPart) string {
	args, _ := json.Marshal(c.Arguments)
	gist := strings.ToValidUTF8(string(args), "")
	if len(gist) > 60 {
		gist = strings.ToValidUTF8(gist[:60], "") + "…"
	}
	return c.Name + " " + gist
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

// spots lists what may be cut, in the order it is cut (see the ranks).
// person marks the messages the person wrote (persons). The system
// prompt, the person's first message (the brief) and newest message (the
// ask), and the model's reasoning are never listed.
func spots(msgs []sdktypes.Message, person map[int]bool) []spot {
	newestResults, brief, ask := -1, -1, -1
	for i, m := range msgs {
		if slices.ContainsFunc(partsOf(m), isToolResult) {
			newestResults = i
		}
		if person[i] {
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

// persons marks the messages the person wrote: by provenance, not by
// role. When the turn's ask is known, the newest message that holds it is
// the person's newest, and nothing after it is theirs. A user message the
// host or the Humagen SDK wrote (wrote) is never theirs: such as a step
// limit's prompt, an answer-format retry or a stopped turn's note.
func persons(msgs []sdktypes.Message, asked string, wrote func(string) bool) map[int]bool {
	out := map[int]bool{}
	asked = strings.TrimSpace(asked)
	last := len(msgs) - 1
	if asked != "" {
		for i := len(msgs) - 1; i >= 0; i-- {
			if strings.Contains(userText(msgs[i]), asked) {
				last = i
				break
			}
		}
	}
	for i, m := range msgs[:last+1] {
		if t := userText(m); t != "" && !wrote(t) {
			out[i] = true
		}
	}
	return out
}

// userText is the text a user message holds, empty for any other message.
func userText(m sdktypes.Message) string {
	u, ok := m.(sdktypes.UserMessage)
	if !ok {
		return ""
	}
	var b strings.Builder
	for _, p := range u.Parts {
		if t, ok := p.(sdktypes.TextPart); ok {
			b.WriteString(t.Text)
		}
	}
	return b.String()
}

// sdkAuthored reports whether text is a user message the Humagen SDK writes
// itself: agent.DefaultForceFinalPrompt, its retry of an answer in the
// wrong format (structured.go) and its note of a stopped turn (stop.go).
func sdkAuthored(text string) bool {
	text = strings.TrimSpace(text)
	return text == agent.DefaultForceFinalPrompt ||
		strings.HasPrefix(text, "Your previous answer was not accepted:") ||
		strings.HasPrefix(text, "<turn_stopped>")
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

// cutText is text kept to at most keep bytes as JSON, with a note where it
// was cut, or the removed note when too little of it would be left.
func cutText(text string, keep int, removed string) string {
	cut := fmt.Sprintf("\n[%%d bytes cut here to keep the request under %s.]", guardLimit)
	keep -= quotedLen(fmt.Sprintf(cut, len(text))) - 2
	if keep < minKept || quotedLen(text) <= keep {
		if quotedLen(text) <= keep {
			return text
		}
		return removed
	}
	n := jsonPrefix(text, keep-2)
	return text[:n] + fmt.Sprintf(cut, len(text)-n)
}

// jsonPrefix is the length of the longest start of s, cut on a whole
// character, that takes at most budget bytes inside a JSON string, each
// character counted as encoding/json escapes it.
func jsonPrefix(s string, budget int) int {
	used := 0
	for i, r := range s {
		w := jsonRuneLen(s[i:], r)
		if used+w > budget {
			return i
		}
		used += w
	}
	return len(s)
}

// jsonRuneLen is how many bytes encoding/json writes for the character r
// at the start of s.
func jsonRuneLen(s string, r rune) int {
	switch {
	case r == '"' || r == '\\' || r == '\n' || r == '\r' || r == '\t' || r == '\b' || r == '\f':
		return 2
	case r < 0x20 || r == '<' || r == '>' || r == '&' || r == '\u2028' || r == '\u2029':
		return 6
	case r == utf8.RuneError:
		if _, size := utf8.DecodeRuneInString(s); size == 1 {
			return 6
		}
	}
	return utf8.RuneLen(r)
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
	// Strings cut exactly come within a few bytes; only arguments whose
	// bulk is not strings, such as a long list of numbers, are left over by
	// more than a part worth keeping, and are replaced whole.
	if need > minKept {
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
