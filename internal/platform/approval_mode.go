package platform

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/urmzd/humagen-sdk/orchestration/event"

	"github.com/urmzd/humagen/internal/legacy"
	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/audit"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/inbox"
	"github.com/urmzd/humagen/pkg/operations"
	"github.com/urmzd/humagen/pkg/runs"
	"github.com/urmzd/humagen/pkg/threads"
)

// SetApprovalMode sets how a conversation's gated tool actions are approved:
// threads.ApprovalAuto lets the approval agent approve for who what they may
// approve themselves, within policy, and answer for them a question the
// session already settles (approval_questions.go); threads.ApprovalAsk asks
// a person again. decide, Run and Answer's old name, is taken as Auto. It
// takes a person who may post in the conversation, and it is audited.
func (p *Platform) SetApprovalMode(who auth.Principal, id, mode string) (threads.Thread, error) {
	mode = threads.ApprovalModeOf(mode)
	th, err := p.ThreadRecord(who.Tenant, id)
	if err != nil {
		return threads.Thread{}, err
	}
	if !slices.Contains(threads.ApprovalModes, mode) {
		return threads.Thread{}, fmt.Errorf("%w: an approval mode is %s", threads.ErrInvalid, strings.Join(threads.ApprovalModes, ", "))
	}
	if err := p.changesThread(who, th); err != nil {
		return threads.Thread{}, err
	}
	if who.Kind != auth.User {
		return threads.Thread{}, fmt.Errorf("%w: only a person chooses to approve for themselves", ErrForbidden)
	}
	if err := p.MayPost(who, Place{Project: th.Project, Thread: th.ID}); err != nil {
		return threads.Thread{}, err
	}
	if _, err := p.Threads.Get(who.Tenant, id); errors.Is(err, threads.ErrNotFound) {
		// A conversation from before threads has no record to keep it in.
		if _, err := p.Threads.Create(who.Tenant, th, p.now()); err != nil && !errors.Is(err, threads.ErrExists) {
			return threads.Thread{}, err
		}
	}
	before := th.Approval.ModeOf()
	attempt, err := p.BeginAudit(who, audit.Change{
		Action: "conversation.approval_mode", Resource: "conversation", ID: id, Project: th.Project, Thread: id,
		Before: map[string]string{"mode": before}, After: map[string]string{"mode": mode},
	})
	if err != nil {
		return threads.Thread{}, err
	}
	roles := make([]string, 0, len(who.Roles))
	for _, r := range who.Roles {
		roles = append(roles, string(r))
	}
	got, err := p.Threads.SetApproval(who.Tenant, id, mode, who.Subject, roles, p.now())
	if ferr := attempt.Finish(err); ferr != nil {
		p.LogAuditCompletionFailure(ferr)
	}
	return got, err
}

// autoApprovable reports whether a question a run parked on may be answered
// by its conversation's approval mode, and if not, why. Only an approval of
// a tool action the policy asks about qualifies: not a budget request or
// any other question, not a tool that acts with a person's own account
// (their plugins: that person decides), not an action the agent itself
// always asks about (its spec's Approvals), not a run forced to ask, and not
// one the policy would refuse.
func autoApprovable(q event.Question, alwaysAsk []string, forced bool, level operations.Level) (bool, string) {
	switch {
	case q.Kind != event.QuestionApproval:
		return false, "not an approval"
	case q.Hold != nil:
		return false, "a budget request"
	case q.Tool == nil || q.Tool.Name == "":
		return false, "names no tool"
	case q.Tool.Name == toolSendA2A:
		return false, "sending to an A2A peer needs the person who asked for the run"
	case q.Tool.Name == ToolGitHubMerge:
		return false, "merging a pull request needs the person who asked for the run"
	case q.Tool.Name == ToolShell && strings.HasPrefix(q.Prompt, computerAsk):
		return false, "only the owner may allow a private computer command"
	case q.Tool.Name == ToolGitHubDraft:
		return false, "opening a draft pull request needs the person who asked for the run"
	case q.Tool.Name == ToolMessageSession && strings.Contains(q.Prompt, messageSessionAsk):
		return false, "sending a message to another project, or out of a conversation that read their own accounts, needs the person who asked for the run"
	case q.Tool.ActsForPerson:
		return false, "it acts with a person's own account, so it waits for them"
	case slices.Contains(alwaysAsk, q.Tool.Name):
		return false, "the agent always asks about " + q.Tool.Name
	case forced:
		return false, "the run asks about every action"
	case level != operations.Ask:
		return false, "the policy does not ask about " + q.Tool.Name
	}
	return true, ""
}

// autoApprove hands an approval a run parked on to the approval agent, when
// its conversation is set to Auto (approval_agent.go). The agent answers as
// the person who chose Auto, through the path every answer takes, so
// self-approval, the approvers the question names and the runtime's own
// checks all hold. Whatever it may not decide stays in the inbox for a
// person, and every decision is audited. A question for a person goes to
// autoAnswer.
//
// It returns an error only for a start that may succeed when tried again,
// which the bus's approval group does; what is left for a person is nil.
func (p *Platform) autoApprove(ctx context.Context, run runs.Run, q event.Question, m inbox.Message) error {
	if run.Thread == "" || m.ID == "" {
		return nil
	}
	th, err := p.Threads.Get(run.Tenant, run.Thread)
	if err != nil || !th.Approval.Auto() {
		return nil
	}
	// The approval agent would be shown what was read with a person's own
	// account: in such a tree, the person decides (private_tree.go).
	if _, private := p.privateTree(run.Tenant, run.ID); private {
		p.log.Info("platform: a question in a conversation that read a person's own accounts was left for them", "tenant", run.Tenant, "run", run.ID, "question", q.ID)
		return nil
	}
	if isPersonQuestion(q) {
		return p.autoAnswer(ctx, run, q, m, *th.Approval)
	}
	rev, err := p.Catalog().Get(ctx, run.Tenant, run.Agent, 0)
	if err != nil {
		// What the agent always asks about cannot be read: ask.
		return nil
	}
	alwaysAsk := agentApprovals(rev.Spec.Approvals)
	// What the agent that loaded a skill always asks about, its run asks
	// about too.
	if caller, loaded, err := p.callerRevision(ctx, run.Tenant, run.ID); err != nil {
		return nil
	} else if loaded {
		alwaysAsk = append(alwaysAsk, agentApprovals(caller.Spec.Approvals)...)
	}
	if q.Tool != nil && legacy.ToolName(q.Tool.Name) == ToolAgent && slices.Contains(alwaysAsk, tagTool+targetOf(q.Tool.Arguments)) {
		// The agent holds its calls to this one agent itself.
		alwaysAsk = append(alwaysAsk, q.Tool.Name)
	}
	forced := wire.Meta(run.Tag())[operations.MetaForceAsk] == "true"
	level := operations.Never
	if q.Tool != nil {
		level = p.actionDecision(run.Tenant, run.Project, p.actingAgents(run.Tenant, run.ID, run.Agent), runs.AskedBy(run), p.categoryOf(q.Tool.Name))
	}
	if ok, why := autoApprovable(q, alwaysAsk, forced, level); !ok {
		p.log.Info("platform: an approval was left for a person", "tenant", run.Tenant, "run", run.ID, "question", q.ID, "why", why)
		return nil
	}
	return p.startApproval(ctx, run, q, m, rev.Spec, p.approvingFor(run.Tenant, *th.Approval))
}

// approvingFor is the person an approval mode answers as: the roles they
// held when they chose it, less any they no longer hold when last seen, so
// it never approves more than they could themselves now.
func (p *Platform) approvingFor(tenant string, a threads.Approval) auth.Principal {
	held := a.Roles
	if p.People != nil {
		if seen, err := p.People.Get(tenant, a.By); err == nil {
			held = slices.DeleteFunc(slices.Clone(held), func(r string) bool { return !slices.Contains(seen.Roles, r) })
		}
	}
	roles := make([]auth.Role, 0, len(held))
	for _, r := range held {
		roles = append(roles, auth.Role(r))
	}
	pol := p.cfg.Policy
	if pol == nil {
		pol = auth.DefaultPolicy()
	}
	return auth.Principal{Subject: a.By, Name: a.By, Tenant: tenant, Kind: auth.User, Roles: roles}.WithPolicy(pol)
}
