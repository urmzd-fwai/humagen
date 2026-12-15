package platform

import (
	"context"
	"errors"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/urmzd/humagen/pkg/audit"
	"github.com/urmzd/humagen/pkg/locks"
	"github.com/urmzd/humagen/pkg/runs"
	"github.com/urmzd/humagen/pkg/spec"
	"github.com/urmzd/humagen/pkg/threads"
)

// Retention passes, on the leader, every retainEvery. Each workspace's pass
// is bounded: it reads its sessions historyPage at a time, and puts away, or
// removes the runs of, at most historyActions sessions; the next pass goes
// on from there. The run ledger drops ledgerBatch runs a statement, at most
// ledgerBatches statements a pass.
const (
	historyPage    = 200
	historyActions = 200
	ledgerBatch    = 500
	ledgerBatches  = 40
	// historyRescan is how often a workspace's session retention reads its
	// sessions from the longest unchanged again, so a session skipped while
	// its runs were recent is found once they are not.
	historyRescan = 24 * time.Hour
)

// retentionActor is who an audit record of retention names: the platform,
// acting on the workspace's own retention.
const retentionActor = "system:retention"

// The actions an audit record of retention names, on the resource
// "session". Archive and delete are workspace.retention.sessions.action;
// forget_runs is workspace.retention.runs.
const (
	auditRetainArchive = "archive"
	auditRetainDelete  = "delete"
	auditForgetRuns    = "forget_runs"
)

// historyCursors is where each workspace's session retention read up to in
// its activity index, so a pass goes on from the last, and when it started
// from the longest unchanged. It is the leader's own: a new leader starts
// from the longest unchanged.
type historyCursors struct {
	mu sync.Mutex
	at map[string]historyCursor
}

type historyCursor struct {
	after string
	since time.Time
}

// cursor is where tenant's next read starts, from the longest unchanged once
// a rescan is due.
func (h *historyCursors) cursor(tenant string, now time.Time) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	c, ok := h.at[tenant]
	if !ok || now.Sub(c.since) >= historyRescan {
		if h.at == nil {
			h.at = map[string]historyCursor{}
		}
		h.at[tenant] = historyCursor{since: now}
		return ""
	}
	return c.after
}

func (h *historyCursors) move(tenant, after string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	c := h.at[tenant]
	c.after = after
	h.at[tenant] = c
}

// runHistoryRetention runs a retention pass at once and every retainEvery
// while this process leads.
func (p *Platform) runHistoryRetention(ctx context.Context) error {
	tick := time.NewTicker(retainEvery)
	defer tick.Stop()
	for {
		p.retainHistory(ctx)
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
	}
}

// retainHistory applies each workspace's workspace.retention
// (Config.Retention): it puts away the sessions nobody touched for longer
// than sessions.after, and removes from the run index the runs of each
// session whose last run is older than runs. A workspace that sets neither
// is not read. Each session it changes gets an audit record, written before
// the change: when the record cannot be written, nothing changes.
func (p *Platform) retainHistory(ctx context.Context) {
	now := p.now()
	for _, tenant := range slices.Sorted(maps.Keys(p.cfg.Retention)) {
		if ctx.Err() != nil {
			return
		}
		r := p.cfg.Retention[tenant]
		if age, on := r.SessionAge(); on {
			p.retainSessions(ctx, tenant, *r.Sessions, now.Add(-age))
		}
		if age, on := r.RunAge(); on {
			p.retainRuns(ctx, tenant, r.Runs, now.Add(-age))
		}
	}
}

// retainSessions archives or deletes tenant's sessions whose record last
// changed before before, and whose runs, if the run index holds any, last
// changed before it too and have all ended. One already put away that way
// is passed over.
func (p *Platform) retainSessions(ctx context.Context, tenant string, rule spec.SessionRetention, before time.Time) {
	after := p.history.cursor(tenant, p.now())
	acted := 0
	defer func() {
		if acted > 0 {
			p.log.Info("platform: session retention put sessions away", "tenant", tenant, "action", rule.Action, "sessions", acted)
		}
	}()
	for acted < historyActions && ctx.Err() == nil {
		page, next, err := p.Threads.Idle(tenant, before, after, historyPage)
		if err != nil {
			p.log.Warn("platform: session retention could not read; the next pass tries again", "tenant", tenant, "error", err)
			return
		}
		ids := make([]string, len(page))
		for i, a := range page {
			ids[i] = a.ID
		}
		records, err := p.Threads.Many(tenant, ids)
		if err != nil {
			p.log.Warn("platform: session retention could not read; the next pass tries again", "tenant", tenant, "error", err)
			return
		}
		held := make(map[string]threads.Thread, len(records))
		for _, th := range records {
			held[th.ID] = th
		}
		summaries, err := p.Runs.ConversationSummaries(tenant, ids)
		if err != nil {
			p.log.Warn("platform: session retention could not read; the next pass tries again", "tenant", tenant, "error", err)
			return
		}
		for _, a := range page {
			if acted == historyActions || ctx.Err() != nil {
				return
			}
			th, ok := held[a.ID]
			if ok && retires(th, summaries[a.ID], rule.Action, before) {
				done, err := p.retireSession(ctx, tenant, a.ID, rule, before)
				if errors.Is(err, audit.ErrCapacity) {
					p.log.Warn("platform: session retention could not record what it does, so it stopped; the next pass tries again", "tenant", tenant, "error", err)
					return
				}
				if err != nil {
					p.log.Warn("platform: session retention could not put a session away; the next rescan tries again", "tenant", tenant, "session", a.ID, "error", err)
				}
				if done {
					acted++
				}
			}
			p.history.move(tenant, threads.ActivityAfter(a.At, a.ID))
		}
		after = next
		if len(page) < historyPage {
			break
		}
	}
}

// retires says whether retention puts th away: it is not deleted, not
// already archived when the action archives, and its runs, when the run
// index holds any, have all ended and last changed before before.
func retires(th threads.Thread, sum runs.ThreadSummary, action string, before time.Time) bool {
	switch {
	case !th.UpdatedAt.Before(before):
		return false
	case th.Archive != nil && th.Archive.Deleted != nil:
		return false
	case action == spec.RetainArchive && th.Archive != nil:
		return false
	case sum.ID != "" && (sum.Active > 0 || !sum.UpdatedAt.Before(before)):
		return false
	}
	return true
}

// retireSession archives or deletes one session, under its move lock, after
// reading it again and recording the attempt in the audit log. It reports
// whether it changed the session.
func (p *Platform) retireSession(ctx context.Context, tenant, id string, rule spec.SessionRetention, before time.Time) (bool, error) {
	_, unlockThread, err := p.lockThreadFor(ctx, tenant, id, locks.Exclusive)
	if err != nil {
		return false, err
	}
	defer unlockThread()
	th, err := p.Threads.Get(tenant, id)
	if err != nil {
		return false, err
	}
	sum, err := p.Runs.ConversationSummary(tenant, id)
	if err != nil {
		return false, err
	}
	if !retires(th, sum, rule.Action, before) {
		return false, nil
	}
	now := p.now()
	action := auditRetainArchive
	if rule.Action == spec.RetainDelete {
		action = auditRetainDelete
	}
	attempt, err := p.Audit.Begin(tenant, retentionActor, audit.Change{
		Rule: "workspace.retention.sessions", Action: action, Resource: "session", ID: id, Project: th.Project, Thread: id,
		After: map[string]string{"after": rule.After, "unchanged_since": th.UpdatedAt.UTC().Format(time.RFC3339)},
	}, now)
	if err != nil {
		return false, err
	}
	done, err := p.putAway(tenant, th, rule.Action, before, now)
	if !done && err == nil {
		err = errNotIdle
	}
	if ferr := p.Audit.Finish(tenant, attempt.ID, err, p.now()); ferr != nil {
		p.LogAuditCompletionFailure(ferr)
	}
	if errors.Is(err, errNotIdle) {
		return false, nil
	}
	return done, err
}

// errNotIdle is the outcome an audit record of retention is finished with
// when the session changed between the read and the write, so nothing was
// put away.
var errNotIdle = errors.New("platform: the session changed since it was read; retention left it")

// putAway archives th for retention, only while it is still unchanged since
// before, and deletes it too when action says delete, as an admin's approval
// of its deletion would. It reports whether it changed th.
func (p *Platform) putAway(tenant string, th threads.Thread, action string, before, now time.Time) (bool, error) {
	if th.Archive == nil {
		a := &threads.Archive{By: retentionActor, At: now, DeleteAfter: now.Add(threads.DeletionDelay), Requested: action == spec.RetainDelete}
		_, done, err := p.Threads.ArchiveIdle(tenant, th.ID, a, before)
		if err != nil || !done {
			return false, err
		}
	}
	if action != spec.RetainDelete {
		return true, nil
	}
	return true, p.deleteArchived(tenant, th.ID, retentionActor)
}

// retainRuns removes from tenant's run index the runs of each session whose
// latest run changed before before and that has no run in flight.
func (p *Platform) retainRuns(ctx context.Context, tenant, rule string, before time.Time) {
	after, acted := "", 0
	defer func() {
		if acted > 0 {
			p.log.Info("platform: run retention removed sessions' runs from the run index", "tenant", tenant, "sessions", acted)
		}
	}()
	for acted < historyActions && ctx.Err() == nil {
		page, next, err := p.Runs.IdleThreads(tenant, before, after, historyPage)
		if err != nil {
			p.log.Warn("platform: run retention could not read; the next pass tries again", "tenant", tenant, "error", err)
			return
		}
		for _, s := range page {
			if acted == historyActions || ctx.Err() != nil {
				return
			}
			if s.Active > 0 {
				continue
			}
			err := p.forgetRuns(tenant, s, rule)
			switch {
			case errors.Is(err, audit.ErrCapacity):
				p.log.Warn("platform: run retention could not record what it does, so it stopped; the next pass tries again", "tenant", tenant, "error", err)
				return
			case errors.Is(err, runs.ErrInFlight):
			case err != nil:
				p.log.Warn("platform: run retention could not remove a session's runs; the next pass tries again", "tenant", tenant, "session", s.ID, "error", err)
			default:
				acted++
			}
		}
		after = next
		if len(page) < historyPage {
			break
		}
	}
}

// forgetRuns removes one session's runs from the run index, after recording
// the attempt in the audit log.
func (p *Platform) forgetRuns(tenant string, s runs.ThreadSummary, rule string) error {
	attempt, err := p.Audit.Begin(tenant, retentionActor, audit.Change{
		Rule: "workspace.retention.runs", Action: auditForgetRuns, Resource: "session", ID: s.ID, Project: s.Project, Thread: s.ID,
		After: map[string]string{"runs": rule, "last_run": s.UpdatedAt.UTC().Format(time.RFC3339)},
	}, p.now())
	if err != nil {
		return err
	}
	_, err = p.Runs.Forget(tenant, s.ID)
	if ferr := p.Audit.Finish(tenant, attempt.ID, err, p.now()); ferr != nil {
		p.LogAuditCompletionFailure(ferr)
	}
	return err
}

// ledgerRetainer is a run ledger that drops the runs that ended before a
// time (runschema.Ledger, on Postgres). The memory ledger keeps nothing past
// its process and is not one.
type ledgerRetainer interface {
	RetainEnded(ctx context.Context, before time.Time, limit int) (int, error)
}

// ledgerDropped says whether the run ledger may have dropped run for its
// age: the run index says it ended, and it ended longer ago than
// execution.ledger_retention. A run the ledger holds no row of is over then,
// not waiting to be accepted.
func (p *Platform) ledgerDropped(run runs.Run) bool {
	keep := p.cfg.LedgerRetention
	return keep > 0 && run.Status.Terminal() && run.UpdatedAt.Before(p.now().Add(-keep))
}

// runLedgerRetention runs a ledger retention pass at once and every
// retainEvery while this process leads.
func (p *Platform) runLedgerRetention(ctx context.Context) error {
	if _, ok := p.ledger.(ledgerRetainer); !ok || p.cfg.LedgerRetention <= 0 {
		return nil
	}
	tick := time.NewTicker(retainEvery)
	defer tick.Stop()
	for {
		p.retainLedger(ctx)
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
	}
}

// retainLedger drops from the run ledger the runs that ended longer ago than
// execution.ledger_retention (Config.LedgerRetention), with their records
// and their queue rows, ledgerBatch at a time. What the ledger still needs
// stays: see runschema.Ledger.RetainEnded.
func (p *Platform) retainLedger(ctx context.Context) {
	r, ok := p.ledger.(ledgerRetainer)
	if !ok || p.cfg.LedgerRetention <= 0 {
		return
	}
	before := p.now().Add(-p.cfg.LedgerRetention)
	total := 0
	for range ledgerBatches {
		if ctx.Err() != nil {
			break
		}
		n, err := r.RetainEnded(ctx, before, ledgerBatch)
		total += n
		if err != nil {
			p.log.Warn("platform: ledger retention could not drop runs; the next pass tries again", "error", err)
			break
		}
		if n < ledgerBatch {
			break
		}
	}
	if total > 0 {
		p.log.Info("platform: ledger retention dropped runs that ended", "runs", total, "before", before)
	}
}
