package platform

import (
	"context"
	"errors"
	"fmt"

	"github.com/urmzd/humagen-sdk/orchestration/session"

	"github.com/urmzd/humagen/internal/wire/sessionstate"
)

// agentSessions is the session store as the runtime reads it, and with it
// the session verbs a run is offered (sessionReadTools). A session that is
// not there is reported with the ID that was asked for and where a real one
// comes from. The bare "session: not found" gave a model nothing to go on,
// so it guessed another ID, up to 15 times in one run, until the run hit its
// step limit. Everything else is the store's own, its optional interfaces
// (usage, budgets, admissions, access) included.
type agentSessions struct{ *sessionstate.Store }

// Get is the store's Get, with a missing session named (sessionNotFound).
func (s agentSessions) Get(ctx context.Context, tenant, id string) (session.Record, error) {
	r, err := s.Store.Get(ctx, tenant, id)
	if errors.Is(err, session.ErrNotFound) {
		return r, sessionNotFound(id)
	}
	return r, err
}

// sessionNotFound is session.ErrNotFound for id, worded for the model that
// asked: which ID failed, and how to read a session without guessing one.
func sessionNotFound(id string) error {
	return fmt.Errorf("%w: no session has the ID %q. Use only an ID that a link or a tool's answer gave you, "+
		"or leave the ID out to read your own session. Do not guess an ID", session.ErrNotFound, clipText(id, 80))
}

// runtimeSessions is the store the runtime is given: agentSessions over the
// platform's own store, or the store as it is when it is another kind.
func (p *Platform) runtimeSessions() session.Store {
	if s, ok := p.Sessions.(*sessionstate.Store); ok {
		return agentSessions{s}
	}
	return p.Sessions
}
