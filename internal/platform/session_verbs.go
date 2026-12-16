package platform

import (
	"context"
	"errors"
	"fmt"

	sdktypes "github.com/urmzd/humagen-sdk/agent/types"
	"github.com/urmzd/humagen-sdk/orchestration/session"

	"github.com/urmzd/humagen/internal/wire/sessionstate"
)

// agentSessions is the session store as the runtime reads it. A session
// that is not there is reported with the ID that was asked for. The bare
// "session: not found" gave a model nothing to go on, so it guessed another
// ID, up to 15 times in one run, until the run hit its step limit. Inside a
// call of a session verb a run is offered (sessionReadTools) the error also
// says where a real ID comes from; the runtime's own lookups, binding a run
// to its session say, are told the ID only. Everything else is the store's
// own, its optional interfaces (usage, budgets, admissions, access)
// included.
//
// The verbs look up the session they are given first, and its parents only
// once it is found, so the ID a verb's error names is in practice the one
// the model gave. A parent missing under a session found (one unadopted
// since) is named the same way.
type agentSessions struct{ *sessionstate.Store }

// Get is the store's Get, with a missing session named (sessionNotFound).
func (s agentSessions) Get(ctx context.Context, tenant, id string) (session.Record, error) {
	r, err := s.Store.Get(ctx, tenant, id)
	if errors.Is(err, session.ErrNotFound) {
		info, _ := sdktypes.ToolCallInfoFromContext(ctx)
		return r, sessionNotFound(info.Name, id)
	}
	return r, err
}

// sessionNotFound is session.ErrNotFound for id. For a call of tool, a
// session verb, it says how to name a session without guessing: session_read
// reads the run's own session without an ID, and session_link refuses it.
func sessionNotFound(tool, id string) error {
	msg := fmt.Sprintf("no session has the ID %q", clipText(id, 80))
	switch tool {
	case "session_read":
		msg += ". Use only an ID that a link or a tool's answer gave you, or leave the ID out to read your own session. Do not guess an ID"
	case "session_link":
		msg += ". Use only an ID that a link or a tool's answer gave you. Do not guess an ID"
	}
	return fmt.Errorf("%w: %s", session.ErrNotFound, msg)
}

// runtimeSessions is the store the runtime is given: agentSessions over the
// platform's own store, or the store as it is when it is another kind.
func (p *Platform) runtimeSessions() session.Store {
	if s, ok := p.Sessions.(*sessionstate.Store); ok {
		return agentSessions{s}
	}
	return p.Sessions
}
