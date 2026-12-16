package platform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	sdktypes "github.com/urmzd/humagen-sdk/agent/types"
	"github.com/urmzd/humagen-sdk/durable"
	"github.com/urmzd/humagen-sdk/orchestration/event"
	"github.com/urmzd/humagen-sdk/orchestration/runtime"
	"github.com/urmzd/humagen-sdk/orchestration/turn"
	"github.com/urmzd/humagen-sdk/orchestration/turn/native"
	"github.com/urmzd/humagen/internal/dataguard"
	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/call"
	"github.com/urmzd/humagen/pkg/prompts"
	"github.com/urmzd/humagen/pkg/runs"
)

// prepareCall resolves references once, before accepting the child. The tag
// stores the resolved bytes as well as their provenance, so retries never read
// newer conversation turns, changed artifacts, or a different result.
func (p *Platform) prepareCall(ctx context.Context, tenant string, input call.Input) (call.Prepared, error) {
	if err := input.Validate(); err != nil {
		return call.Prepared{}, err
	}
	out := call.Prepared{Input: input}
	size := 0
	for _, m := range input.Messages {
		var parts []string
		for _, part := range m.Content {
			text, err := p.resolveCallPart(ctx, tenant, part)
			if err != nil {
				return call.Prepared{}, err
			}
			size += len(text) + 2
			if size > call.MaxInputBytes {
				return call.Prepared{}, fmt.Errorf("%w: resolved input exceeds %d bytes", call.ErrInvalid, call.MaxInputBytes)
			}
			parts = append(parts, text)
		}
		out.Messages = append(out.Messages, call.ResolvedMessage{Role: m.Role, Text: strings.Join(parts, "\n\n")})
	}
	return out, out.Validate()
}
func (p *Platform) resolveCallPart(ctx context.Context, tenant string, part call.Part) (string, error) {
	switch v := part.(type) {
	case call.TextPart:
		return v.Text, nil
	case call.RunResultPart:
		r, err := p.Runs.Get(tenant, v.Run)
		if err != nil {
			return "", err
		}
		if r.Status != runs.Completed {
			return "", fmt.Errorf("%w: referenced result is not completed", call.ErrInvalid)
		}
		return calledAnswer(r), nil
	case call.ConversationRange:
		var selected []runs.Run
		id := v.Through
		for len(selected) < call.MaxReferenceTurns {
			r, err := p.Runs.Get(tenant, id)
			if err != nil {
				return "", err
			}
			if r.Thread != v.Thread || r.Parent != "" {
				return "", fmt.Errorf("%w: range is outside the named conversation branch", call.ErrInvalid)
			}
			if !r.Status.Terminal() {
				return "", fmt.Errorf("%w: referenced conversation turn has not ended", call.ErrInvalid)
			}
			selected = append(selected, r)
			if id == v.From {
				slices.Reverse(selected)
				var b strings.Builder
				for _, turn := range selected {
					fmt.Fprintf(&b, "User: %s\nAssistant (%s, %s): %s\n", turn.Text, turn.Agent, turn.Status, turn.Answer)
					if b.Len() > call.MaxInputBytes {
						return "", fmt.Errorf("%w: conversation range is too large", call.ErrInvalid)
					}
				}
				return b.String(), nil
			}
			id = r.Prev
			if id == "" {
				break
			}
		}
		return "", fmt.Errorf("%w: range endpoints must share a branch of at most %d turns", call.ErrInvalid, call.MaxReferenceTurns)
	case call.ArtifactPart:
		a, err := p.Artifacts.Get(tenant, v.ID)
		if err != nil {
			return "", err
		}
		if a.Version != v.Version {
			return "", fmt.Errorf("%w: artifact version does not match", call.ErrInvalid)
		}
		if a.Size > call.MaxInputBytes {
			return "", fmt.Errorf("%w: artifact is too large", call.ErrInvalid)
		}
		r, _, err := p.Blobs.Get(ctx, tenant, a.Key)
		if err != nil {
			return "", err
		}
		defer r.Close()
		b, err := io.ReadAll(io.LimitReader(r, call.MaxInputBytes+1))
		if err != nil {
			return "", err
		}
		if len(b) > call.MaxInputBytes || !utf8.Valid(b) || strings.ContainsRune(string(b), 0) {
			return "", fmt.Errorf("%w: artifact must be bounded UTF-8 text", call.ErrInvalid)
		}
		return string(b), nil
	default:
		return "", fmt.Errorf("%w: unsupported input part", call.ErrInvalid)
	}
}

// callExecutor adapts explicit helper messages to the turn's history and
// request. It composes the sandbox; it never owns an agent loop.
type callExecutor struct {
	protectedChat bool
	// watchTurn has the data guard's fitting read the person's words in a
	// turn's model requests while it runs, and tell the turn what it
	// changed in them (ProtectedChat.watchTurn). Nil without a guard.
	watchTurn   func(tenant, run, asked string, report func(dataguard.Cut)) func()
	checkPerson func(context.Context, runtime.Request, event.Envelope) error
	bind        func(context.Context, runtime.Request) func()
	inner       turn.Runtime
	// resolve puts in place what the platform decides about the pinned
	// definition before the turn reads it: a workspace's model policy for
	// the one an agent names, the knowledge sources the run's project chain
	// was pinned with, and the skills the run was told to use
	// (resolveRevision). Nil leaves the definition as it is.
	resolve    func(runtime.Request) (runtime.Request, error)
	repository func(context.Context, string, string, string) (*turn.RepositoryContext, error)
	release    func(runtime.Request)
	// hear puts the words of a voice note that arrived with the turn's
	// event, from a surface that posts it as a run (a Slack clip), in its
	// text (voice_turn.go). Nil hears nothing.
	hear hearFunc
	// mentioned makes the agent calls a run's message asked for by mention
	// before the turn's first model step (callMentioned). Nil makes none.
	mentioned func(context.Context, runtime.Request, map[string]event.Answer, func(context.Context, event.Body) error) (told string, stopped *turn.Stop, park *native.Parked, err error)
	// entry reports whether a request is a turn of the platform's entry
	// agent, which makes every call with the agent tool and is offered no
	// session tools. Nil reports none.
	entry func(context.Context, runtime.Request) bool
	// calledFailed reports whether every one of a run's tool calls it is
	// given, by the provider's call id, called an agent whose run failed
	// and was not retried (calledFailedForGood). Nil reports none.
	calledFailed func(context.Context, runtime.Request, []string) bool
	// reviewed checks the end of a run asked for a review: it fails, and
	// is not retried, when the run did not submit one (submit_review.go).
	reviewed func(context.Context, runtime.Request, bool) error
}

// maxFailedCalls bounds the failed agent calls a turn keeps to ask about.
const maxFailedCalls = 32

// failedCalls keeps the tool calls of a turn's own agent that failed since
// one last succeeded. They are the calls behind a turn that ends at the
// tool error limit, which counts steps in a row in which every call failed.
type failedCalls struct {
	mu sync.Mutex
	// agent is the provider's call id of each failed agent call.
	agent []string
	// other says a call of another tool failed among them, or more agent
	// calls failed than are kept.
	other bool
}

// observe folds one event of the turn in. A call made inside another call
// (one with a Parent) is not the turn's own, and is not counted.
func (f *failedCalls) observe(b event.Body) {
	var done event.ToolDone
	switch d := b.(type) {
	case event.ToolDone:
		done = d
	case *event.ToolDone:
		done = *d
	default:
		return
	}
	if len(done.Parent) > 0 {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case done.Error == "":
		f.agent, f.other = nil, false
	case done.Name != ToolAgent || len(f.agent) >= maxFailedCalls:
		f.other = true
	default:
		f.agent = append(f.agent, done.ID)
	}
}

// onlyAgentCalls returns the failed agent calls when every call that failed
// since one last succeeded was an agent call, and at least one was.
func (f *failedCalls) onlyAgentCalls() ([]string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.agent), !f.other && len(f.agent) > 0
}

var _ turn.Runtime = callExecutor{}

// Turn runs one turn of the runtime's request through the sandbox. The
// request travels on ctx (runtime.RequestFrom); what this changes is handed
// on with runtime.WithRequest, and mirrored on in for a runtime that reads
// only its arguments.
func (e callExecutor) Turn(ctx context.Context, def turn.Pinned, in turn.Input, emit func(context.Context, event.Body) error) (turn.Result, error) {
	req, ok := runtime.RequestFrom(ctx)
	if !ok {
		req = runtime.Request{Definition: def, Tenant: in.Tenant, RunID: in.Trigger.Run, Text: wire.TextOf(in.Trigger), Ephemeral: wire.EphemeralOf(in.Trigger), Shared: wire.SharedOf(in.Trigger), Meta: wire.Meta(in.Trigger), Origin: wire.Origin(in.Trigger)}
	}
	defer func() {
		if e.release != nil {
			e.release(req)
		}
	}()
	if e.checkPerson != nil {
		if err := e.checkPerson(ctx, req, in.Trigger); err != nil {
			return turn.Result{}, err
		}
	}
	if raw := wire.Meta(in.Trigger)[wire.MetaRepositoryGuidance]; e.repository != nil && raw != "" {
		repository, err := e.repository(ctx, req.Tenant, def.Name, raw)
		if err != nil {
			return turn.Result{}, err
		}
		in.Repository, req.Repository = repository, repository
		in.Trigger = wire.Clone(in.Trigger)
		wire.DeleteMeta(&in.Trigger, wire.MetaRepositoryGuidance)
		req.Meta = maps.Clone(req.Meta)
		delete(req.Meta, wire.MetaRepositoryGuidance)
	}
	asked := req.Text
	if e.resolve != nil {
		var err error
		if req, err = e.resolve(req); err != nil {
			return turn.Result{}, err
		}
	}
	resolved := req.Text
	in.Repository = req.Repository
	if e.bind != nil {
		done := e.bind(ctx, req)
		defer done()
	}
	if e.hear != nil && req.Origin != call.Origin {
		if text, heard := e.hear(ctx, req.Tenant, req.RunID, req.Text, wire.AttachmentsOf(in.Trigger)); heard {
			req.Text = text
			in.Trigger = wire.Clone(in.Trigger)
			wire.SetText(&in.Trigger, text)
		}
	}
	var format call.ResponseFormat
	// handoff says the call answers on its caller's channel, which may be a
	// Slack thread or a pull request.
	handoff := false
	if req.Origin == call.Origin {
		raw := req.Meta[call.MetaInput]
		if raw != "" {
			var prepared call.Prepared
			if err := call.StrictDecode([]byte(raw), &prepared); err != nil {
				return turn.Result{}, err
			}
			if err := prepared.Validate(); err != nil {
				return turn.Result{}, err
			}
			edge, err := call.EdgeOf(in.Trigger)
			if err != nil {
				return turn.Result{}, err
			}
			format = prepared.Input.ResponseFormat
			handoff = edge.Mode == call.Handoff
			req.Instructions = format.Instruction()
			if edge.Mode != call.Handoff {
				req.Instructions += "\nYou are a helper. Return your result to the calling agent, which owns the user-facing answer. Do not present a second user-facing answer unless asked to draft text. Background results are recorded for later inspection."
			}
			// A specialist session keeps its own pinned history. A detached
			// helper's input remains exactly the prepared brief.
			if req.Meta[wire.MetaSession] == "" {
				req.History = nil
			}
			for _, m := range prepared.Messages[:len(prepared.Messages)-1] {
				req.History = append(req.History, native.Message{Role: native.Role(m.Role), Text: m.Text})
			}
			req.Text = prepared.Messages[len(prepared.Messages)-1].Text
			// The skills the host pinned on a call (a loaded skill,
			// use_skill.go) lead its text, as withSkills put them ahead
			// of any run's.
			if _, pinned := wire.Meta(in.Trigger)[runs.MetaSkills]; pinned && resolved != asked && strings.HasSuffix(resolved, asked) {
				req.Text = resolved[:len(resolved)-len(asked)] + req.Text
			}
			// A call is told when its tree was asked (prompts.MetaRequestedAt),
			// the one trigger context it keeps: it is rendered into the text
			// the journal records, so a replay sends the same bytes.
			if at := wire.Meta(in.Trigger)[prompts.MetaRequestedAt]; at != "" && !e.protectedChat {
				req.Text = native.RequestText(req.Text, map[string]string{prompts.MetaRequestedAt: at})
			}
			// Provenance belongs in the journal, not in the model's prompt.
			req.Meta = nil
			in.Trigger = wire.Clone(in.Trigger)
			wire.SetText(&in.Trigger, req.Text)
			wire.SetContext(&in.Trigger, nil)
			in.History = req.History
		}
	}
	if len(req.Definition.Spec.Access.Spawn) > 0 {
		req.Instructions += "\nYou own the answer to your caller. Use the agent tool for bounded helper work: give the agent a short imperative title and a brief with the context it needs and what done looks like. Incorporate useful results into one answer; do not narrate and repeat each helper's full answer."
	}
	in.Instructions = req.Instructions
	// The run's history budget (compaction_tokens) was resolved onto req;
	// a configured runtime reads only in.
	in.Compaction = native.CompactionTo(req.Compaction)
	// A called agent's words are published as it writes them, as any run's
	// are, so a person watches it work. Its answer is checked against its
	// contract when the turn ends: one that fails ends the run failed, with
	// no completed answer and an error for its caller, so text that was
	// streamed never stands as an accepted result. The stream is bounded as
	// it goes, because the check on the whole answer comes too late to stop
	// a helper that never stops writing.
	//
	// A handoff is the exception. It answers on its caller's channel, where
	// a surface outside Humagen shows what is published and cannot take it
	// back, so its words are held until its answer has passed.
	var waiting []event.Body
	send := emit
	if format != nil {
		size := 0
		send = func(ctx context.Context, b event.Body) error {
			if t, ok := b.(event.Text); ok {
				size += len(t.Text)
				if size > call.MaxOutputChars*6 {
					// The same input writes the same flood: a retry would publish it again.
					return durable.NonRetryable(fmt.Errorf("%w: helper output exceeds stream limit", call.ErrInvalid))
				}
				if handoff {
					waiting = append(waiting, b)
					return nil
				}
			}
			if emit != nil {
				return emit(ctx, b)
			}
			return nil
		}
	}
	if e.entry != nil && e.entry(ctx, req) {
		// The runtime offers its session tools to a turn with a session.
		req.Session = nil
	}
	// A turn the mention calls parked, on the approval of one of them, comes
	// back here with its answers: it has no model state to continue, so the
	// turn below starts as a first turn does.
	var held map[string]event.Answer
	ours := false
	if req.Resume != nil && isMentionCall(req.Resume.CallID) {
		held, ours = req.Resume.Answers, true
	}
	if e.mentioned != nil && (req.Resume == nil || ours) && req.Origin != call.Origin {
		told, stopped, park, err := e.mentioned(ctx, req, held, emit)
		if err != nil {
			return turn.Result{}, err
		}
		if stopped != nil {
			return turn.Result{Stopped: stopped}, nil
		}
		if park != nil {
			parked, err := native.ParkedTo(*park)
			if err != nil {
				return turn.Result{}, err
			}
			return turn.Result{Prompt: park.Prompt, Parked: &parked}, nil
		}
		if told != "" {
			req.Text = told + "\n\n" + req.Text
			in.Trigger = wire.Clone(in.Trigger)
			wire.SetText(&in.Trigger, req.Text)
		}
	}
	if ours {
		req.Resume, in.Resume = nil, nil
	}
	ctx = context.WithValue(ctx, operationRequestKey{}, req)
	if e.protectedChat {
		modelRequest := req
		modelRequest.Meta = chatRequestContext(req.Meta)
		in.Trigger = wire.Clone(in.Trigger)
		wire.SetContext(&in.Trigger, chatRequestContext(wire.ContextOf(in.Trigger)))
		ctx = runtime.WithRequest(ctx, modelRequest)
	} else {
		ctx = runtime.WithRequest(ctx, req)
	}
	var failed failedCalls
	watched := send
	send = func(ctx context.Context, b event.Body) error {
		failed.observe(b)
		if watched != nil {
			return watched(ctx, b)
		}
		return nil
	}
	var cuts *guardCuts
	if e.watchTurn != nil {
		cuts = &guardCuts{}
		defer e.watchTurn(req.Tenant, req.RunID, req.Text, cuts.add)()
	}
	out, err := e.inner.Turn(ctx, req.Definition, in, send)
	// Said once the turn is over, from here: a model call is no place to
	// write to the run's stream.
	cuts.report(ctx, send)
	if err != nil {
		// A turn that ends at the tool error limit is retried, because a
		// tool's fault may be a passing one. When every call that failed
		// was a call to an agent whose own run failed and was not retried
		// (failedForGood), another attempt calls those agents at least
		// twice more for what the turn already asked twice, so the run
		// fails now. The decision is the outermost on the error, and so
		// stands over one the error crossed a sandbox with.
		if e.calledFailed != nil && errors.Is(err, sdktypes.ErrToolErrorLimit) {
			if calls, only := failed.onlyAgentCalls(); only && e.calledFailed(ctx, req, calls) {
				err = turn.WithRepeats(err, true)
			}
		}
		return out, err
	}
	if e.reviewed != nil && out.Stopped == nil && out.Parked == nil {
		if err := e.reviewed(ctx, req, out.Forced); err != nil {
			return turn.Result{}, durable.NonRetryable(err)
		}
	}
	if format != nil {
		if utf8.RuneCountInString(out.Text) > call.MaxOutputChars {
			return turn.Result{}, durable.NonRetryable(fmt.Errorf("%w: helper output exceeds limit", call.ErrInvalid))
		}
		if err := format.ValidateOutput(out.Text); err != nil {
			return turn.Result{}, durable.NonRetryable(err)
		}
		for _, b := range waiting {
			if emit != nil {
				if err := emit(ctx, b); err != nil {
					return turn.Result{}, err
				}
			}
		}
	}
	return out, nil
}

func freezeInput(tagMeta map[string]string, prepared call.Prepared) error {
	b, err := json.Marshal(prepared)
	if err != nil {
		return err
	}
	tagMeta[call.MetaInput] = string(b)
	return nil
}

func sameCallInput(existing runs.Run, req call.Request, input call.Input) bool {
	if existing.Agent != req.Agent || existing.Mode != req.Mode || existing.Lease != req.Lease {
		return false
	}
	raw := wire.Meta(existing.Tag())[call.MetaInput]
	if raw == "" {
		return req.Input == nil && existing.Text == req.Text
	}
	var frozen call.Prepared
	if err := call.StrictDecode([]byte(raw), &frozen); err != nil {
		return false
	}
	a, err := json.Marshal(input)
	if err != nil {
		return false
	}
	b, err := json.Marshal(frozen.Input)
	return err == nil && string(a) == string(b)
}

// ActionGuardFit names the action a guarded turn reports when what its
// model was sent was changed for the data guard (dataguard.Fit): media left
// out, or the conversation shortened to the guard's limit.
const ActionGuardFit = "data_guard_fit"

// guardCuts gathers what the data guard's fitting changed in one turn's
// model requests, the most of each kind in any one request, so the turn
// says it once when it is over. Its counts and sizes are the only data it
// carries.
type guardCuts struct {
	mu   sync.Mutex
	seen bool
	most dataguard.Cut
}

// add is dataguard.Fit's report for one request. Model calls may report at
// once.
func (g *guardCuts) add(c dataguard.Cut) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.seen = true
	g.most.Media = max(g.most.Media, c.Media)
	g.most.Removed = max(g.most.Removed, c.Removed)
	g.most.Shortened = max(g.most.Shortened, c.Shortened)
	g.most.Folded = max(g.most.Folded, c.Folded)
	g.most.Before = max(g.most.Before, c.Before)
	g.most.After = max(g.most.After, c.After)
}

// report tells the person, on the run's stream, what was changed, if
// anything was.
func (g *guardCuts) report(ctx context.Context, send func(context.Context, event.Body) error) {
	if g == nil {
		return
	}
	g.mu.Lock()
	seen, c := g.seen, g.most
	g.mu.Unlock()
	if !seen {
		return
	}
	data, _ := json.Marshal(map[string]int{"media": c.Media, "removed": c.Removed, "shortened": c.Shortened, "folded": c.Folded, "before_bytes": c.Before, "after_bytes": c.After})
	_ = send(ctx, event.Action{Name: ActionGuardFit, Summary: c.Summary(), Data: data})
}
