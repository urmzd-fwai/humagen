package platform

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	drun "github.com/urmzd/humagen-sdk/durable/run"
	"github.com/urmzd/humagen-sdk/orchestration/runtime"
	"github.com/urmzd/humagen-sdk/orchestration/session"
	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/internal/wire/sessionstate"
	"github.com/urmzd/humagen/pkg/call"
	"github.com/urmzd/humagen/pkg/runs"
	"github.com/urmzd/humagen/pkg/threads"
)

type sessionCallKey struct{}
type admittedSessionCall struct {
	call   runtime.SessionCall
	parent string
}

// startSessionChild keeps call policy, leases and run accounting on pkg/call.
// Returning after admission lets the Humagen SDK park the caller without a worker.
func (p *Platform) startSessionChild(ctx context.Context, parent runtime.Input, req runtime.SessionCall) (string, error) {
	runID := parent.Run
	if runID == "" {
		runID = runtime.RunID(parent.Trigger.Tenant, parent.Trigger.ID)
	}
	pr, err := p.runRecordOf(parent.Trigger.Tenant, runID)
	if err != nil {
		return "", err
	}
	th, err := p.Threads.Get(pr.Tenant, pr.Thread)
	if err != nil {
		return "", err
	}
	if parent.Session == nil || th.Session == nil || parent.Session.ID != th.ID {
		return "", fmt.Errorf("%w: caller has no session", call.ErrInvalid)
	}
	// A side thread is its starter's alone and opens no sessions of its
	// own, as StartSession refuses one; its agent hands work on otherwise.
	if threads.Side(th) {
		return "", fmt.Errorf("%w: a side thread opens no sessions of its own", call.ErrInvalid)
	}
	if err := p.ensureSessionChild(pr.Tenant, th, req); err != nil {
		return "", err
	}
	ctx = context.WithValue(ctx, sessionCallKey{}, admittedSessionCall{call: req, parent: runID})
	accepted, err := p.call(ctx, pr.Tenant, runID, call.Request{Key: req.ID, Agent: req.Agent, Text: req.Text, Mode: call.Subagent}, true, nil)
	if err != nil {
		return "", err
	}
	return accepted.ID, nil
}

// ensureSessionChild gives the runtime's child session its normal conversation
// record. It keeps the container's visibility and project.
func (p *Platform) ensureSessionChild(tenant string, th threads.Thread, req runtime.SessionCall) error {
	child := threads.Thread{ID: req.Session.ID, Project: th.Project, Channel: th.Channel, Visibility: th.Visibility, CreatedBy: th.CreatedBy, Participants: slices.Clone(th.Participants), Default: req.Agent, Agents: []string{req.Agent}, Title: firstWords(req.Text, threads.MaxTitle), Session: &threads.SessionIdentity{Agent: req.Agent, Parent: th.ID, Label: req.Session.Key.Label, SourceAlert: th.Session.SourceAlert}}
	if _, err := p.Threads.Create(tenant, child, p.now()); err != nil && !errors.Is(err, threads.ErrExists) {
		return err
	}
	return nil
}

type specialistCallKey struct{}

const specialistLabel = "specialist"
const specialistClaimPrefix = specialistLabel + ":"

func isSpecialistReservation(id string) bool { return strings.HasPrefix(id, specialistClaimPrefix) }

// specialistSession opens a stable session per specialist under the workspace
// coordinator's own session, after the normal call checks have passed.
func (p *Platform) specialistSession(ctx context.Context, parent runs.Run, req call.Request, childRun string) (context.Context, func(bool), error) {
	if parent.Thread == "" || wire.Meta(parent.Tag())[wire.MetaSession] != parent.Thread {
		return ctx, nil, nil
	}
	th, err := p.Threads.Get(parent.Tenant, parent.Thread)
	if err != nil {
		return ctx, nil, err
	}
	if !p.entryRoot(ctx, parent.Tenant, th, parent.Agent) {
		return ctx, nil, nil
	}
	store, ok := p.Sessions.(*sessionstate.Store)
	if !ok {
		return ctx, nil, fmt.Errorf("%w: the session store cannot reserve a specialist", call.ErrInvalid)
	}
	rec, err := store.Open(ctx, parent.Tenant, session.Open{Parent: th.ID, Agent: req.Agent, Label: specialistLabel})
	if err != nil {
		return ctx, nil, err
	}
	reservation := specialistClaimPrefix + parent.ID + ":" + childRun
	claims, err := store.Reservations(ctx, parent.Tenant, th.ID)
	if err != nil {
		return ctx, nil, err
	}
	for _, held := range claims {
		if !isSpecialistReservation(held.Call) || held.Call == reservation {
			continue
		}
		record, check := p.ledger.GetRun(ctx, held.Run)
		if errors.Is(check, drun.ErrNotFound) {
			source, _, valid := strings.Cut(strings.TrimPrefix(held.Call, specialistClaimPrefix), ":")
			if valid {
				record, check = p.ledger.GetRun(ctx, source)
			}
		}
		if check != nil && !errors.Is(check, drun.ErrNotFound) {
			return ctx, nil, check
		}
		// A run the ledger dropped for its age ended long ago.
		dropped := false
		if errors.Is(check, drun.ErrNotFound) {
			if r, err := p.Runs.Get(parent.Tenant, held.Run); err == nil && p.ledgerDropped(r) {
				dropped = true
			}
		}
		if dropped || check == nil && record.Status.Terminal() {
			if err := store.Release(ctx, parent.Tenant, th.ID, held.Call); err != nil {
				return ctx, nil, err
			}
		}
	}
	if err := store.ReserveSpecialist(ctx, parent.Tenant, th.ID, reservation, rec.ID, childRun); err != nil {
		return ctx, nil, fmt.Errorf("%w: @%s already has work in this session or the session is at its limit", err, req.Agent)
	}
	finish := func(admitted bool) {
		cleanup := context.WithoutCancel(ctx)
		if !admitted {
			// Invoke can report an error after the runtime has accepted a run.
			if _, err := p.ledger.GetRun(cleanup, childRun); errors.Is(err, drun.ErrNotFound) {
				if err := store.Release(cleanup, parent.Tenant, th.ID, reservation); err != nil {
					p.log.Warn("platform: could not release a refused specialist call", "session", th.ID, "error", err)
				}
			}
		}
	}
	call := runtime.SessionCall{Agent: req.Agent, Text: req.Text, Session: rec}
	if err := p.ensureSessionChild(parent.Tenant, th, call); err != nil {
		finish(false)
		return ctx, nil, err
	}
	return context.WithValue(ctx, sessionCallKey{}, admittedSessionCall{call: call, parent: parent.ID}), finish, nil
}
