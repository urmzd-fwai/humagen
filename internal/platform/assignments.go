package platform

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"

	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/urmzd/humagen-sdk/orchestration/connectors/cron"
	"github.com/urmzd/humagen-sdk/orchestration/event"
	"github.com/urmzd/humagen-sdk/orchestration/runtime"
	"github.com/urmzd/humagen/pkg/audit"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/operations"
	"github.com/urmzd/humagen/pkg/projects"

	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/runs"
)

const metaAssignment = operations.MetaAssignment

func assignmentSchedule(tenant, id string) string {
	sum := sha256.Sum256([]byte(tenant + "\x00" + id))
	return "assignment-" + hex.EncodeToString(sum[:12])
}
func (p *Platform) SeesAssignment(who auth.Principal, a operations.Assignment) bool {
	seer := p.Seer(who)
	return seer.Project(a.Project) && seer.Place(Place{Project: a.Project, Thread: a.Thread}) && seer.Agent(a.Agent)
}
func (p *Platform) Assignments(who auth.Principal, limit int, agentFilter ...string) ([]operations.Assignment, error) {
	seer := p.Seer(who)
	agent := ""
	if len(agentFilter) > 0 {
		agent = agentFilter[0]
	}
	out, err := p.Operations.Assignments(who.Tenant, limit, func(a operations.Assignment) bool {
		return (agent == "" || a.Agent == agent) && seer.Project(a.Project) && seer.Place(Place{Project: a.Project, Thread: a.Thread}) && seer.Agent(a.Agent)
	})
	if err != nil {
		return nil, err
	}
	for i, a := range out {
		out[i] = p.shownAssignment(who, a)
	}
	return out, nil
}
func (p *Platform) Assignment(who auth.Principal, id string) (operations.Assignment, error) {
	a, ok, err := p.Operations.Assignment(who.Tenant, id)
	if err != nil {
		return operations.Assignment{}, err
	}
	if !ok || !p.SeesAssignment(who, a) {
		return operations.Assignment{}, operations.ErrNotFound
	}
	return p.shownAssignment(who, a), nil
}
func (p *Platform) SetAssignment(ctx context.Context, who auth.Principal, a operations.Assignment, version int) (result operations.Assignment, resultErr error) {
	p.admission.Lock()
	defer p.admission.Unlock()
	if !p.SeesAssignment(who, a) {
		return operations.Assignment{}, operations.ErrNotFound
	}
	if a.Cron != "" && a.Thread != "" {
		return operations.Assignment{}, fmt.Errorf("%w: standing assignments cannot target an existing conversation; create project-scoped work instead", operations.ErrInvalid)
	}
	if a.Cron != "" && !p.standingOwner(who.Tenant, a.Project, a.Owner) {
		return operations.Assignment{}, fmt.Errorf("%w: standing work needs an owner with current project membership", operations.ErrDenied)
	}
	if _, err := p.Catalog().Get(ctx, who.Tenant, a.Agent, 0); err != nil {
		return operations.Assignment{}, err
	}
	if err := p.MayPost(who, Place{Project: a.Project, Thread: a.Thread}); err != nil {
		return operations.Assignment{}, err
	}
	if a.Owner != who.Subject && !who.Can(auth.ProjectsGovern) {
		return operations.Assignment{}, ErrForbidden
	}
	if a.Thread != "" {
		th, err := p.Threads.Get(who.Tenant, a.Thread)
		if err != nil || th.Project != a.Project {
			return operations.Assignment{}, operations.ErrNotFound
		}
	}
	if err := p.Available(who.Tenant, a.Project, a.Agent); err != nil {
		return operations.Assignment{}, err
	}
	old, exists, err := p.Operations.Assignment(who.Tenant, a.ID)
	if err != nil {
		return operations.Assignment{}, err
	}
	if err := p.prepareSourceAssignment(ctx, who, &a, old, exists); err != nil {
		return operations.Assignment{}, err
	}
	if exists {
		if old.Version != version {
			return operations.Assignment{}, operations.ErrConflict
		}
		if !p.SeesAssignment(who, old) {
			return operations.Assignment{}, operations.ErrNotFound
		}
		if old.Owner != who.Subject && !who.Can(auth.ProjectsGovern) {
			return operations.Assignment{}, ErrForbidden
		}
		// A change that names no checks, as one from a client that does not
		// know them, keeps the ones the assignment has.
		if a.DoneChecks == nil && a.MaxContinue == 0 {
			a.DoneChecks, a.MaxContinue = old.DoneChecks, old.MaxContinue
		}
		if old.Trigger != a.Trigger || old.Source != a.Source || old.Cron != a.Cron || old.Agent != a.Agent || old.Project != a.Project || old.Thread != a.Thread || old.Goal != a.Goal || old.DoneWhen != a.DoneWhen || !slices.Equal(old.DoneChecks, a.DoneChecks) || old.MaxContinue != a.MaxContinue {
			return operations.Assignment{}, fmt.Errorf("%w: create a new assignment to change its execution contract", operations.ErrInvalid)
		}
	}
	if exists && old.DeadlineMissed && !a.DueAt.Equal(old.DueAt) && (a.DueAt.IsZero() || a.DueAt.After(p.now())) && old.RunID != "" {
		if run, err := p.Runs.Get(who.Tenant, old.RunID); err == nil {
			switch {
			case !run.Status.Terminal():
				a.State = operations.InProgress
			case run.Status == runs.Completed:
				a.State = operations.Result
			default:
				a.State = operations.Blocked
				a.Blocker = "The recorded run did not complete successfully."
			}
		}
	}
	if a.State == operations.InProgress {
		if !exists || old.RunID == "" {
			return operations.Assignment{}, operations.ErrConflict
		}
		run, err := p.Runs.Get(who.Tenant, old.RunID)
		if err != nil || run.Status.Terminal() {
			return operations.Assignment{}, operations.ErrConflict
		}
	}
	if a.State == operations.Watching && a.Trigger != operations.CronTrigger && a.Trigger != operations.SourceTrigger {
		return operations.Assignment{}, operations.ErrInvalid
	}
	if (a.State == operations.Watching || a.State == operations.InProgress) && !a.DueAt.IsZero() && !a.DueAt.After(p.now()) {
		return operations.Assignment{}, fmt.Errorf("%w: review the expired assignment deadline before continuing", operations.ErrInvalid)
	}
	if a.State == operations.Result {
		if !exists || old.RunID == "" {
			return operations.Assignment{}, operations.ErrConflict
		}
		run, err := p.Runs.Get(who.Tenant, old.RunID)
		if err != nil || run.Status != runs.Completed {
			return operations.Assignment{}, operations.ErrConflict
		}
	}
	attempt, err := p.BeginAudit(who, audit.Change{Action: "assignment.save", Resource: "assignment", ID: a.ID, Scope: "project", Project: a.Project, Thread: a.Thread, Agent: a.Agent, Before: map[string]string{"state": string(old.State), "due_at": old.DueAt.Format(time.RFC3339Nano)}, After: map[string]string{"state": string(a.State), "standing": strconv.FormatBool(a.Cron != ""), "due_at": a.DueAt.Format(time.RFC3339Nano)}})
	if err != nil {
		return operations.Assignment{}, err
	}
	defer func() { p.finishOperationsAudit(attempt, resultErr) }()
	if a.Cron != "" {
		a.Schedule = assignmentSchedule(who.Tenant, a.ID)
		sc := cron.Schedule{Name: a.Schedule, Tenant: who.Tenant, Agent: a.Agent, Expression: a.Cron, Text: a.Goal + "\nDone when: " + a.DoneWhen, Context: map[string]string{metaAssignment: a.ID, runs.MetaProject: a.Project, "created_by": who.Subject}}
		if err := sc.Validate(); err != nil {
			return operations.Assignment{}, err
		}
		if !exists {
			if err := p.Schedules.AddPaused(sc, About{CreatedAt: p.now(), WrittenBy: who.Subject}); err != nil {
				return operations.Assignment{}, err
			}
		}
		// Pause first, then save. A failed record write leaves no active orphan.
		if err := p.Schedules.SetPaused(who.Tenant, a.Schedule, true); err != nil {
			return operations.Assignment{}, err
		}
	}
	out, err := p.Operations.SetAssignment(who.Tenant, a, version, who.Subject, p.now())
	if err != nil {
		return out, err
	}
	if out.Schedule != "" && (out.State == operations.Watching || out.State == operations.Accepted) {
		if err := p.Schedules.SetPaused(who.Tenant, out.Schedule, false); err != nil {
			return out, err
		}
	}
	return p.shownAssignment(who, out), nil
}

// RunAssignment reserves a deterministic run before entering the same turn path
// used by console messages. Repeated requests join the reserved run.
func (p *Platform) RunAssignment(ctx context.Context, who auth.Principal, id string) (result runs.Run, resultErr error) {
	a, err := p.Assignment(who, id)
	if err != nil {
		return runs.Run{}, err
	}
	raw, _, err := p.Operations.Assignment(who.Tenant, id)
	if err != nil {
		return runs.Run{}, err
	}
	a = raw
	if a.Owner != who.Subject && !who.Can(auth.ProjectsGovern) {
		return runs.Run{}, ErrForbidden
	}
	if err = p.MayPost(who, Place{Project: a.Project, Thread: a.Thread}); err != nil {
		return runs.Run{}, err
	}
	if err = p.operationAdmission(who.Tenant, a.Agent); err != nil {
		return runs.Run{}, err
	}
	if a.RunID != "" {
		if active, err := p.Runs.Get(who.Tenant, a.RunID); err == nil && !active.Status.Terminal() {
			if !p.Seer(who).Run(active) {
				return runs.Run{}, operations.ErrNotFound
			}
			return active, nil
		}
	}
	if !a.DueAt.IsZero() && !a.DueAt.After(p.now()) {
		return runs.Run{}, fmt.Errorf("%w: review the expired assignment deadline before starting new work", operations.ErrInvalid)
	}

	attempt, auditErr := p.BeginAudit(who, audit.Change{Action: "assignment.run", Resource: "assignment", ID: a.ID, Scope: "project", Project: a.Project, Thread: a.Thread, Agent: a.Agent, Before: map[string]string{"state": string(a.State)}, After: map[string]string{"action": "request_run"}})
	if auditErr != nil {
		return runs.Run{}, auditErr
	}
	defer func() { p.finishOperationsAudit(attempt, resultErr) }()
	tagID := "assignment-" + assignmentSchedule(who.Tenant, id) + "-" + strconv.Itoa(a.Version)
	if a.State == operations.InProgress {
		if run, err := p.Runs.Get(who.Tenant, a.RunID); err == nil {
			return run, nil
		}
		if a.Trigger == operations.SourceTrigger && a.TagID != "" && a.RunID == runtime.RunID(who.Tenant, a.TagID) {
			// The source cursor and exact trigger identity were committed together.
			// Retry that invocation, never reinterpret it as a new console turn.
			return p.Invoke(ctx, wire.NewEvent(wire.Raise{ID: a.TagID, Tenant: who.Tenant, Agent: a.Agent, Origin: runs.OriginAssignment, Context: map[string]string{metaAssignment: a.ID, metaAssignmentSource: strconv.FormatUint(a.SourceVersion, 10), runs.MetaProject: a.Project}, Text: a.Goal + "\nDone when: " + a.DoneWhen}))
		}
		manualTagID := "assignment-" + assignmentSchedule(who.Tenant, id) + "-" + strconv.Itoa(a.Version-1)
		if a.Cron != "" && a.RunID != runtime.RunID(who.Tenant, manualTagID) {
			invocation, ok, err := p.Operations.Invocation(who.Tenant, a.ID)
			if err != nil {
				return runs.Run{}, err
			}
			if !ok {
				if err := p.Operations.BlockAssignment(who.Tenant, a.ID, "This older clock reservation has no exact invocation record. Its owner must review it before starting new work.", p.now()); err != nil {
					return runs.Run{}, err
				}
				return runs.Run{}, operations.ErrConflict
			}
			return p.Invoke(ctx, invocation)
		}
		// The stored reservation is authoritative after a crash between reserve
		// and admission. Recover the tag identity from its deterministic run ID.
		tagID = "assignment-" + assignmentSchedule(who.Tenant, id) + "-" + strconv.Itoa(a.Version-1)
	}
	after := ""
	if a.Thread != "" {
		th, err := p.Threads.Get(who.Tenant, a.Thread)
		if err != nil || th.Project != a.Project {
			return runs.Run{}, operations.ErrConflict
		}
		turns, err := p.Runs.Conversation(who.Tenant, a.Thread)
		if err != nil || len(turns) == 0 {
			return runs.Run{}, fmt.Errorf("%w: the assigned conversation has no recorded turn", operations.ErrInvalid)
		}
		after = turns[len(turns)-1].ID
	}
	runID := runtime.RunID(who.Tenant, tagID)
	a, err = p.Operations.Reserve(who.Tenant, id, runID, a.Version, p.now())
	if err != nil {
		return runs.Run{}, err
	}
	run, err := p.Converse(ctx, who.Tenant, Turn{ID: tagID, Agent: a.Agent, Text: a.Goal + "\nDone when: " + a.DoneWhen, Project: a.Project, After: after, Actor: ActorOf(who), AssignmentID: a.ID, Sees: p.Seer(who).Agent})
	if err != nil {
		// An acceptance could have succeeded before a transport error. Never
		// infer terminal state from the error: retain the reservation for retry.
		return runs.Run{}, err
	}
	return run, nil
}
func (p *Platform) admitAssignment(tag event.Envelope) error {
	id := wire.Meta(tag)[metaAssignment]
	if id == "" {
		return nil
	}
	a, ok, err := p.Operations.Assignment(tag.Tenant, id)
	if err != nil {
		return err
	}
	if !ok {
		return operations.ErrNotFound
	}
	if a.Cron != "" && (a.Thread != "" || !p.standingOwner(tag.Tenant, a.Project, a.Owner)) {
		if a.Schedule != "" {
			if err := p.Schedules.SetPaused(tag.Tenant, a.Schedule, true); err != nil {
				return err
			}
		}
		if err := p.Operations.BlockAssignment(tag.Tenant, a.ID, "The assignment owner or conversation no longer has the access this standing contract requires.", p.now()); err != nil {
			return err
		}
		return operations.ErrDenied
	}
	if a.Agent != tag.Agent || a.Project != runs.ProjectOf(tag) {
		return operations.ErrDenied
	}
	if wire.Origin(tag) == runs.OriginAssignment {
		if a.Trigger != operations.SourceTrigger || a.Thread != "" || !p.standingOwner(tag.Tenant, a.Project, a.Owner) || !p.assignmentSourceGrant(context.Background(), tag.Tenant, a.Project, a.Agent, a.Source) {
			return operations.ErrDenied
		}
		version, err := strconv.ParseUint(wire.Meta(tag)[metaAssignmentSource], 10, 64)
		if err != nil {
			return operations.ErrInvalid
		}
		current, fresh := p.assignmentSourceVersion(tag.Tenant, a.Source)
		if !fresh || version != current {
			return operations.ErrDenied
		}
		_, err = p.Operations.ReserveSource(tag.Tenant, id, runtime.RunID(tag.Tenant, tag.ID), tag.ID, a.Version, version, p.now())
		return err
	}
	if wire.Origin(tag) == "cron" {
		if a.State != operations.Watching && a.State != operations.Accepted && (a.State != operations.InProgress || a.RunID != runtime.RunID(tag.Tenant, tag.ID)) {
			return operations.ErrConflict
		}
		// Admission receives the composed request. Keep the original ask so a
		// retry passes through the same composer exactly once.
		invocation := tag
		wire.SetText(&invocation, wire.Meta(tag)[runs.MetaAsk])
		_, err := p.Operations.ReserveInvocation(tag.Tenant, id, invocation, a.Version, p.now())
		return err
	}
	if a.State != operations.InProgress || a.RunID != runtime.RunID(tag.Tenant, tag.ID) {
		return operations.ErrConflict
	}
	return nil
}
func (p *Platform) settleOperations(ctx context.Context) {
	// Reservations survive a crash; only a ledger-backed terminal run changes
	// them. The bounded store caps this recovery scan.
	err := p.Operations.EachTenant(func(tenant string) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		p.settleTenantOperations(ctx, tenant)
		return nil
	})
	if err != nil && ctx.Err() == nil {
		p.log.Error("platform: operation tenants could not be read", "error", err)
	}
}

func (p *Platform) settleTenantOperations(ctx context.Context, tenant string) {
	p.indexOperations(tenant)
	p.reconcileOperationAttention(tenant)
	p.pollSourceAssignments(ctx, tenant)
	if notices, err := p.Operations.Due(tenant, p.now()); err != nil {
		p.log.Error("platform: operation deadlines could not be kept", "error", err)
	} else {
		for _, n := range notices {
			if n.Kind == "assignment" {
				a, ok, err := p.Operations.Assignment(tenant, n.ID)
				if err != nil {
					p.log.Error("platform: assignment could not be read", "error", err)
				}
				if ok && a.Schedule != "" {
					if err := p.Schedules.SetPaused(tenant, a.Schedule, true); err != nil {
						p.log.Error("platform: assignment attention schedule pause could not be kept", "error", err)
					}
				}
			}
			p.operationEscalation(tenant, n.Kind, n.ID, n.Project, n.Thread, n.Run, n.Agent, n.Owner, n.Reason)
		}
	}
	after := ""
	if v, ok := p.assignmentSettlementCursor.Load(tenant); ok {
		after = v.(string)
	}
	pending, next, err := p.Operations.AssignmentsIn(tenant, operations.Settling, after, operations.MaxResults)
	if err != nil {
		p.log.Error("platform: assignments could not be read", "error", err)
		return
	}
	p.assignmentSettlementCursor.Store(tenant, next)
	// Their runs are read together, in one read of the runs index.
	ids := make([]string, 0, len(pending))
	for _, a := range pending {
		ids = append(ids, a.RunID)
	}
	held, err := p.Runs.Many(tenant, ids)
	if err != nil {
		p.log.Error("platform: the runs of assignments could not be read", "error", err)
		return
	}
	for _, a := range pending {
		run, ok := held[a.RunID]
		if !ok {
			if !p.recoverContinuation(ctx, tenant, a) {
				p.recoverAssignmentInvocation(ctx, tenant, a)
			}
			continue
		}
		if run.Status == runs.Completed && p.continueAssignment(ctx, tenant, a, run) {
			continue
		}
		if run.Status.Terminal() {
			if err := p.Operations.Settle(tenant, run.ID, run.Status == runs.Completed, p.now()); err != nil {
				p.log.Error("platform: assignment recovery failed", "error", err)
			}
		}
	}
}

// An assignment with done checks is not settled by its run completing. The
// answer is held to the checks, which are text rules and ask no model. One
// that fails is not a result: the platform reserves the next run under a
// deterministic identity and asks the same agent, in the same conversation,
// to go on, saying which checks failed. That is repeated at most
// Assignment.Continues times, after which the assignment is blocked for its
// owner with the checks that never passed. Every step is a write to the
// operations store before the run is admitted, so a restart finds the
// reservation and admits the same run again (recoverContinuation).

// settleRunOperations ends what a terminal run was recorded for, as its
// completion does. A completed run whose assignment's checks its answer
// fails is continued instead.
func (p *Platform) settleRunOperations(ctx context.Context, run runs.Run) error {
	if run.Status == runs.Completed {
		a, ok, err := p.Operations.AssignmentOfRun(run.Tenant, run.ID)
		if err != nil {
			return err
		}
		if ok && p.continueAssignment(ctx, run.Tenant, a, run) {
			return nil
		}
	}
	return p.Operations.Settle(run.Tenant, run.ID, run.Status == runs.Completed, p.now())
}

// continuationTag is the trigger identity of an assignment's nth
// continuation. version is the assignment's after its work was reserved.
func continuationTag(tenant, id string, version, n int) string {
	base := "assignment-" + assignmentSchedule(tenant, id) + "-" + strconv.Itoa(version-1)
	if n == 0 {
		return base
	}
	return base + "-c" + strconv.Itoa(n)
}

// continueAssignment holds a completed run's answer to the assignment's
// checks. It reports whether it dealt with the run: false leaves it to be
// settled as any run is.
func (p *Platform) continueAssignment(ctx context.Context, tenant string, a operations.Assignment, run runs.Run) bool {
	if len(a.DoneChecks) == 0 || a.State != operations.InProgress || a.RunID != run.ID {
		return false
	}
	unmet := a.Unmet(run.Answer)
	if len(unmet) == 0 {
		return false
	}
	block := func(reason string) {
		if err := p.Operations.BlockAssignment(tenant, a.ID, reason, p.now()); err != nil {
			p.log.Error("platform: assignment blocker could not be kept", "error", err)
		}
	}
	if a.Continued >= a.Continues() {
		block(fmt.Sprintf("The work was continued %d times and is still not done: %s.", a.Continued, checkList(unmet, "; ")))
		return true
	}
	if !p.standingOwner(tenant, a.Project, a.Owner) {
		block("The work is not done, and its owner no longer has the access to continue it.")
		return true
	}
	tag := continuationTag(tenant, a.ID, a.Version, a.Continued+1)
	next, err := p.Operations.Continue(tenant, a.ID, run.ID, runtime.RunID(tenant, tag), p.now())
	if err != nil {
		p.log.Error("platform: assignment continuation could not be reserved", "error", err)
		return true
	}
	p.admitContinuation(ctx, tenant, next, run.ID, unmet)
	return true
}

// recoverContinuation admits again a continuation that was reserved and
// whose run does not exist: the process ended between the two. It reports
// whether the assignment's reserved run is a continuation.
func (p *Platform) recoverContinuation(ctx context.Context, tenant string, a operations.Assignment) bool {
	if a.Continued == 0 || a.State != operations.InProgress || a.RunID != runtime.RunID(tenant, continuationTag(tenant, a.ID, a.Version, a.Continued)) {
		return false
	}
	prev, err := p.Runs.Get(tenant, runtime.RunID(tenant, continuationTag(tenant, a.ID, a.Version, a.Continued-1)))
	if err != nil {
		p.blockUnknownAssignment(tenant, a.ID, "The run this work continues from is not recorded. Its owner must review it.")
		return true
	}
	p.admitContinuation(ctx, tenant, a, prev.ID, a.Unmet(prev.Answer))
	return true
}

// admitContinuation asks the assignment's agent to go on after run, as its
// owner, under the identity the store reserved.
func (p *Platform) admitContinuation(ctx context.Context, tenant string, a operations.Assignment, after string, unmet []operations.Check) {
	owner := p.byPolicy(tenant, a.Owner)
	text := "This work is not done yet.\n\nGoal: " + a.Goal + "\nDone when: " + a.DoneWhen +
		"\n\nYour last answer did not pass these checks:\n- " + checkList(unmet, "\n- ") +
		"\n\nContinue the work, then answer again so that every check passes."
	_, err := p.Converse(ctx, tenant, Turn{ID: continuationTag(tenant, a.ID, a.Version, a.Continued), Agent: a.Agent, Text: text, Project: a.Project, After: after, Actor: ActorOf(owner), AssignmentID: a.ID, Sees: p.Seer(owner).Agent})
	switch {
	case err == nil, errors.Is(err, operations.ErrPaused):
		// Paused work stays reserved and is admitted when it is resumed.
	case errors.Is(err, operations.ErrDenied), errors.Is(err, ErrForbidden), errors.Is(err, ErrProjectDeleted), errors.Is(err, ErrNotAvailable):
		p.blockUnknownAssignment(tenant, a.ID, "The work is not done, and continuing it no longer meets its access or dependency requirements. Its owner must review it.")
	default:
		p.log.Error("platform: assignment continuation could not be admitted", "error", err)
	}
}

func checkList(checks []operations.Check, sep string) string {
	out := make([]string, len(checks))
	for i, c := range checks {
		out[i] = c.String()
	}
	return strings.Join(out, sep)
}

// AssignmentSchedule reports schedules whose only mutation surface is their
// versioned assignment. The ordinary schedule routes may not bypass its owner.
func AssignmentSchedule(sc cron.Schedule) bool { return sc.Context[metaAssignment] != "" }

func (p *Platform) standingOwner(tenant, project, owner string) bool {
	// A clock has no current sign-in or bearer scope. Only current explicit
	// policy grants and ordinary project membership may authorize its owner.
	reader := ReaderOf(p.byPolicy(tenant, owner))
	reader.Govern = false
	return p.Projects.Tree(tenant).Resolve(project, reader).Role.AtLeast(projects.Member)
}
