package platform

import (
	"errors"
	"slices"
	"time"

	"github.com/urmzd/humagen/pkg/callpolicy"
	"github.com/urmzd/humagen/pkg/policy"
	"github.com/urmzd/humagen/pkg/state"
)

// What an answer decides before the runtime wakes its run.
//
// The runtime records a person's answer and wakes the run at once. Two things
// the answer decides must be readable by the time the woken run acts: that a
// person approved a held call (approvedCalls), and what a grant at a limit
// lets the run spend until the usage ledger has it (pendingGrants). The run
// can resume on any process, a worker among them, and its spend is judged by
// whichever process folds its events. So both are kept in the store every
// process shares, never in the memory of the process that took the answer.
// Each is one record per run, keyed by the run with the tenant as its shard
// key, written before the runtime is told, bounded in size and in time, and
// deleted when the run ends (the answer_notes step of ended).

// The namespaces the notes are kept in.
const (
	approvedCallsNamespace = "approved_calls"
	pendingGrantsNamespace = "pending_grants"
)

// maxApprovedPerRun bounds the approvals one run holds at once. An approval
// of a tool call is two entries: its callee, and its action. Past the bound
// an approval is still recorded but its call is refused: fail closed.
const maxApprovedPerRun = 256

// approvedCallKeep is how long an approval is kept if its run does not end:
// longer than any question waits (callpolicy.MaxExpiry), so a run parked on
// several questions still finds the first approval when the last one is
// answered.
const approvedCallKeep = callpolicy.MaxExpiry + 24*time.Hour

// maxPendingPerRun bounds the grants one run has being answered at once. A
// run is held once per scope and limit, so a few is the most it has.
const maxPendingPerRun = 64

// pendingGrantKeep bounds how long a grant being answered counts without its
// ledger entry. An answer writes its grant to the ledger, or drops it, within
// the request that made it; only a process that stopped in between leaves
// one behind, and it counts no longer than this.
const pendingGrantKeep = time.Minute

// errTooManyNotes reports a run that holds as many notes as it may.
var errTooManyNotes = errors.New("this run holds as many answers waiting to be used as it may")

// approvedCalls are the tool calls a person approved, by run.
type approvedCalls struct {
	table *state.Table[approvedRun]
	now   func() time.Time
}

func newApprovedCalls(st state.Store, now func() time.Time) approvedCalls {
	return approvedCalls{table: state.NewTable[approvedRun](st, approvedCallsNamespace), now: now}
}

// approvedRun is one run's approved tool calls, by key: a tool call's id for
// the callee it was approved to reach, and the id with ":action" for the
// tool it was approved to use.
type approvedRun struct {
	Calls map[string]approvedEntry `json:"calls"`
}

type approvedEntry struct {
	Callee string    `json:"callee"`
	Until  time.Time `json:"until"`
}

// note keeps approvals for a run: what each key was approved for. It keeps
// all of them or none, and drops the run's approvals that expired.
func (a approvedCalls) note(tenant, run string, calls map[string]string) error {
	_, err := a.table.Update(tenant, run, func(r approvedRun, _ bool) (approvedRun, error) {
		now := a.now()
		next := approvedRun{Calls: make(map[string]approvedEntry, len(r.Calls)+len(calls))}
		for k, c := range r.Calls {
			if c.Until.After(now) {
				next.Calls[k] = c
			}
		}
		for k, callee := range calls {
			next.Calls[k] = approvedEntry{Callee: callee, Until: now.Add(approvedCallKeep)}
		}
		if len(next.Calls) > maxApprovedPerRun {
			return approvedRun{}, errTooManyNotes
		}
		return next, nil
	})
	return err
}

// approved reports whether key of run was approved for callee, and has not
// expired.
func (a approvedCalls) approved(tenant, run, key, callee string) (bool, error) {
	it, err := a.table.Lookup(tenant, run)
	if errors.Is(err, state.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	c, ok := it.Value.Calls[key]
	return ok && c.Callee == callee && c.Until.After(a.now()), nil
}

// drop removes keys from a run's approvals.
func (a approvedCalls) drop(tenant, run string, keys ...string) error {
	return pruneRecord(a.table, tenant, run, func(r approvedRun) (approvedRun, bool) {
		next := approvedRun{Calls: make(map[string]approvedEntry, len(r.Calls))}
		for k, c := range r.Calls {
			if !slices.Contains(keys, k) {
				next.Calls[k] = c
			}
		}
		return next, len(next.Calls) > 0
	})
}

// forget removes a run's approvals.
func (a approvedCalls) forget(tenant, run string) error { return a.table.Delete(tenant, run) }

// pendingGrants are the grants at a limit being answered, by run, until the
// usage ledger has them.
type pendingGrants struct {
	table *state.Table[runGrants]
	now   func() time.Time
}

func newPendingGrants(st state.Store, now func() time.Time) pendingGrants {
	return pendingGrants{table: state.NewTable[runGrants](st, pendingGrantsNamespace), now: now}
}

// runGrants is one run's grants being answered, by question.
type runGrants struct {
	Grants map[string]pendingGrant `json:"grants"`
}

type pendingGrant struct {
	Scope policy.Scope `json:"scope"`
	Grant policy.Grant `json:"grant"`
	Until time.Time    `json:"until"`
}

// add notes a grant being answered: what answering question grants run in
// scope.
func (g pendingGrants) add(tenant, run, question string, scope policy.Scope, grant policy.Grant) error {
	_, err := g.table.Update(tenant, run, func(r runGrants, _ bool) (runGrants, error) {
		now := g.now()
		next := runGrants{Grants: make(map[string]pendingGrant, len(r.Grants)+1)}
		for q, p := range r.Grants {
			if p.Until.After(now) {
				next.Grants[q] = p
			}
		}
		next.Grants[question] = pendingGrant{Scope: scope, Grant: grant, Until: now.Add(pendingGrantKeep)}
		if len(next.Grants) > maxPendingPerRun {
			return runGrants{}, errTooManyNotes
		}
		return next, nil
	})
	return err
}

// of is a run's grants being answered that have not expired, by question.
func (g pendingGrants) of(tenant, run string) (map[string]pendingGrant, error) {
	it, err := g.table.Lookup(tenant, run)
	if errors.Is(err, state.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	now := g.now()
	out := make(map[string]pendingGrant, len(it.Value.Grants))
	for q, p := range it.Value.Grants {
		if p.Until.After(now) {
			out[q] = p
		}
	}
	return out, nil
}

// drop removes the grant answering question from a run's.
func (g pendingGrants) drop(tenant, run, question string) error {
	return pruneRecord(g.table, tenant, run, func(r runGrants) (runGrants, bool) {
		next := runGrants{Grants: make(map[string]pendingGrant, len(r.Grants))}
		for q, p := range r.Grants {
			if q != question {
				next.Grants[q] = p
			}
		}
		return next, len(next.Grants) > 0
	})
}

// forget removes a run's grants being answered.
func (g pendingGrants) forget(tenant, run string) error { return g.table.Delete(tenant, run) }

// pruneRecord changes one record by fn at the version it read, and deletes
// it when fn says nothing is left. A record that is not there is left as it
// is.
func pruneRecord[T any](t *state.Table[T], tenant, key string, fn func(T) (T, bool)) error {
	return state.Retry(func() error {
		cur, err := t.Lookup(tenant, key)
		if errors.Is(err, state.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		next, keep := fn(cur.Value)
		b := t.Batch()
		if keep {
			b.PutAt(tenant, key, next, cur.Version)
		} else {
			b.DeleteAt(tenant, key, cur.Version)
		}
		return b.Commit()
	})
}

// forgetAnswerNotes removes what answers noted for a run that has ended: its
// approvals and its grants being answered.
func (p *Platform) forgetAnswerNotes(tenant, run string) error {
	return errors.Join(p.approved.forget(tenant, run), p.grants.forget(tenant, run))
}
