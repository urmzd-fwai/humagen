package platform

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/urmzd/humagen-sdk/orchestration/event"

	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/audit"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/join"
	"github.com/urmzd/humagen/pkg/projects"
	"github.com/urmzd/humagen/pkg/runs"
	"github.com/urmzd/humagen/pkg/threads"
)

// WhoAnswers is who answers a session's messages that tag no agent, as its
// readers are shown it: the mode (threads.WhoAnswersOf), whether a person
// chose it, the mode the session would take unchosen, and whether a router
// asks the agents when they decide. Without one, search picks for them.
type WhoAnswers struct {
	Mode    string `json:"mode"`
	Chosen  bool   `json:"chosen"`
	Default string `json:"default"`
	Router  bool   `json:"router"`
}

// whoAnswersChosen reports whether a person may choose who answers th: a
// session, other than a GitHub one, where a comment that mentions the app is
// what asks and the client's rules decide.
func whoAnswersChosen(th threads.Thread) bool {
	return th.Session != nil && !strings.HasPrefix(th.Session.Parent, "github://")
}

// WhoAnswersIn is who answers th's untagged messages, or nil where nobody
// chooses it (whoAnswersChosen).
func (p *Platform) WhoAnswersIn(tenant string, th threads.Thread) *WhoAnswers {
	if !whoAnswersChosen(th) {
		return nil
	}
	mode, chosen := threads.WhoAnswersOf(th)
	unchosen := th
	unchosen.WhoAnswers = ""
	def, _ := threads.WhoAnswersOf(unchosen)
	return &WhoAnswers{Mode: mode, Chosen: chosen, Default: def, Router: p.asker(tenant, th.Project) != nil}
}

// whoAnswersFor is who answers a message that tags no agent, posted in th
// through via (a client's id, or "" for the console), for threads.Decide. A
// thread that is no session, with nothing chosen, keeps its own rules (""). On
// a surface a message reaches the platform by mentioning the app, which names
// the conversation's agent, so only where nobody is named does only-when-named
// leave it unanswered: a reply heard in a listened thread (heard).
func whoAnswersFor(th threads.Thread, via string, heard bool) string {
	if th.Session == nil && th.WhoAnswers == "" {
		return ""
	}
	mode, _ := threads.WhoAnswersOf(th)
	if mode == threads.AnswersNamed && via != "" && th.Surface != nil && !heard {
		return threads.AnswersAgent
	}
	return mode
}

// mayChangeSession is mayChangeThread for a session's agent and spending: a
// session nobody started, from before sessions, is changed only by an owner
// of its project, never by whoever comes first.
func (p *Platform) mayChangeSession(who auth.Principal, th threads.Thread) error {
	if th.CreatedBy != "" {
		return p.mayChangeThread(who, th)
	}
	if err := p.changesThread(who, th); err != nil {
		return err
	}
	_, _, err := p.ProjectRole(who, th.Project, projects.Owner)
	return err
}

// SetWhoAnswers sets who answers a session's messages that tag no agent:
// threads.AnswersAgent, AnswersDecide or AnswersNamed, or "" for the default
// the session derives. Only a person chooses, in a session where it is chosen
// (whoAnswersChosen). Whoever may post may choose its agent or only when
// named, as whoever may post selects a thread's agents; letting the agents
// decide, which may start several runs a message, takes what changing the
// session takes (mayChangeSession). The change is audited and said in the
// session's transcript, by the person who made it.
func (p *Platform) SetWhoAnswers(who auth.Principal, id, mode string) (threads.Thread, error) {
	th, err := p.ThreadRecord(who.Tenant, id)
	if err != nil {
		return threads.Thread{}, err
	}
	if mode != "" && !slices.Contains(threads.WhoAnswersModes, mode) {
		return threads.Thread{}, fmt.Errorf("%w: who answers is %s", threads.ErrInvalid, strings.Join(threads.WhoAnswersModes, ", "))
	}
	if !whoAnswersChosen(th) {
		return threads.Thread{}, fmt.Errorf("%w: who answers is chosen in a session, other than a GitHub one", threads.ErrInvalid)
	}
	if err := p.changesThread(who, th); err != nil {
		return threads.Thread{}, err
	}
	if who.Kind != auth.User {
		return threads.Thread{}, fmt.Errorf("%w: only a person chooses who answers", ErrForbidden)
	}
	if err := p.MayPost(who, Place{Project: th.Project, Thread: th.ID}); err != nil {
		return threads.Thread{}, err
	}
	if mode == threads.AnswersDecide {
		if err := p.mayChangeSession(who, th); err != nil {
			return threads.Thread{}, err
		}
	}
	by, name, via, _, err := p.author(who, nil)
	if err != nil {
		return threads.Thread{}, err
	}
	before, _ := threads.WhoAnswersOf(th)
	after := th
	after.WhoAnswers = mode
	to, _ := threads.WhoAnswersOf(after)
	attempt, err := p.BeginAudit(who, audit.Change{
		Action: "conversation.who_answers", Resource: "conversation", ID: id, Project: th.Project, Thread: id,
		Before: map[string]string{"mode": before}, After: map[string]string{"mode": to, "chosen": fmt.Sprint(mode != "")},
	})
	if err != nil {
		return threads.Thread{}, err
	}
	got, _, err := p.Threads.SetWhoAnswers(who.Tenant, id, mode, threads.Message{By: by, Name: name, Via: via}, p.now())
	if ferr := attempt.Finish(err); ferr != nil {
		p.LogAuditCompletionFailure(ferr)
	}
	return got, err
}

// HandOff hands a session to another agent from now on: its untagged
// messages go to that agent, which is sent the conversation as an agent
// joining it is, and the conversation records the handoff where everyone
// reading it sees it. The turns already taken keep the agent that took them.
// It takes what changing the session's default takes (mayChangeThread), and
// the agent must be one the caller reads, available where the session is
// filed, readable by everyone who reads the session, one the session's
// surface may route to, and no platform role (platformRole), which takes no
// messages of its own.
func (p *Platform) HandOff(ctx context.Context, who auth.Principal, id, agent string) (SessionView, error) {
	th, err := p.SessionRecord(ctx, who, id)
	if err != nil {
		return SessionView{}, err
	}
	agent = strings.TrimPrefix(strings.TrimSpace(agent), "@")
	from := th.Answering()
	switch {
	case agent == "" || agent == threads.OpenName || agent == threads.AutoName:
		return SessionView{}, fmt.Errorf("%w: a session is handed to one agent, by its name", threads.ErrInvalid)
	case agent == from:
		return SessionView{}, fmt.Errorf("%w: @%s already answers this session", threads.ErrInvalid, agent)
	case th.ReadOnly:
		return SessionView{}, fmt.Errorf("%w: this conversation is a read-only archive", ErrForbidden)
	case threads.SessionParent(th.Session.Parent):
		return SessionView{}, fmt.Errorf("%w: a child session keeps the agent it was opened for; open another for that agent", threads.ErrInvalid)
	}
	if err := p.mayChangeSession(who, th); err != nil {
		return SessionView{}, err
	}
	switch role, err := p.platformRole(ctx, who.Tenant, agent); {
	case err != nil:
		return SessionView{}, err
	case role:
		return SessionView{}, fmt.Errorf("%w: @%s is a platform role and takes no messages of its own", threads.ErrInvalid, agent)
	}
	by, name, via, _, err := p.author(who, nil)
	if err != nil {
		return SessionView{}, err
	}
	if err := p.checkDefault(ctx, who.Tenant, th.Project, agent, p.Seer(who).Agent); err != nil {
		return SessionView{}, err
	}
	if why := p.mentionRefusal(who.Tenant, p.Projects.Tree(who.Tenant), th.Project, agent); why != "" {
		return SessionView{}, fmt.Errorf("%w: @%s %s", threads.ErrInvalid, agent, why)
	}
	if err := p.mayRoute(who.Tenant, th, "", agent); err != nil {
		return SessionView{}, err
	}
	attempt, err := p.BeginAudit(who, audit.Change{
		Action: "session.handoff", Resource: "session", ID: id, Project: th.Project, Thread: id,
		Before: map[string]string{"agent": from}, After: map[string]string{"agent": agent},
	})
	if err != nil {
		return SessionView{}, err
	}
	m := threads.Message{By: by, Name: name, Via: via, Text: threads.HandoffText(from, agent), Handoff: &threads.Handoff{From: from, To: agent}}
	_, _, err = p.Threads.HandOff(who.Tenant, id, th.Version, m, p.now())
	if ferr := attempt.Finish(err); ferr != nil {
		p.LogAuditCompletionFailure(ferr)
	}
	if err != nil {
		return SessionView{}, err
	}
	return p.ReadSession(ctx, who, id, "", "", false)
}

// platformRoles are the platform's agents that do one job for it and take
// no messages of their own: the approval agent, the housekeeper and
// skill-runner. The platform's reviewers and writers are no roles: they
// answer like any agent.
var platformRoles = []string{BuiltinApprover, BuiltinHousekeeper, BuiltinSkillRunner}

// platformRole reports whether agent is one of the platformRoles in tenant,
// as the platform wrote it. A workspace's own agent that held one of those
// names first (housekeeperTaken) is not one: it answers like any agent. Only
// a first revision someone else wrote says so; a revision that cannot be
// read is an error, so a handoff never goes ahead on a failed read.
func (p *Platform) platformRole(ctx context.Context, tenant, agent string) (bool, error) {
	if !slices.Contains(platformRoles, agent) {
		return false, nil
	}
	rev, err := p.Catalog().Get(ctx, tenant, agent, 0)
	if errors.Is(err, wire.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("platform: whether @%s is a platform role: %w", agent, err)
	}
	if rev.CreatedBy == "platform" {
		return true, nil
	}
	first, err := p.Catalog().Get(ctx, tenant, agent, 1)
	if err != nil {
		return false, fmt.Errorf("platform: whether @%s is a platform role: %w", agent, err)
	}
	return first.CreatedBy == "platform", nil
}

type handedOffKey struct{}

// withHandedOff tells Invoke whether the run it admits answers in a session
// once handed off (wire.MetaHandedOff), as read from the same copy of the
// session its body was built from.
func withHandedOff(ctx context.Context, on bool) context.Context {
	return context.WithValue(ctx, handedOffKey{}, on)
}

// handedOffAt is whether admission marks tag as answering in a session once
// handed off: as its starter read it, when it says (withHandedOff), else
// from the stored session, so a run admitted again without that context, as
// a recovery does, keeps out of the first agent's transcript too. A
// caller's own mark is never read.
func (p *Platform) handedOffAt(ctx context.Context, tag event.Envelope) bool {
	if on, told := ctx.Value(handedOffKey{}).(bool); told {
		return on
	}
	th, err := p.Threads.Get(tag.Tenant, wire.Meta(tag)[runs.MetaThread])
	return err == nil && th.Session != nil && (th.Handoffs > 0 || p.personalTranscriptShared(tag.Tenant, th, personOf(wire.ActorOf(tag))))
}

type decidingKey struct{}

// withDeciding has an open answer (Open) decided by the agents (decideAmong)
// rather than landed, falling back to the conversation's agent.
func withDeciding(ctx context.Context, fallback string) context.Context {
	return context.WithValue(ctx, decidingKey{}, fallback)
}

func decidingOf(ctx context.Context) (string, bool) {
	s, ok := ctx.Value(decidingKey{}).(string)
	return s, ok
}

// Why an agent answers where the agents decide.
const (
	pickedNoRouter = "No router asks the agents here, so search picked it: matched "
	pickedNoTaker  = "No agent took it, so the conversation's agent answered."
)

// decideAmong is who answers a message where the agents decide
// (threads.AnswersDecide): each agent the router asks that takes it, at most
// maxJoined, among the best matches search finds. Where no router asks them,
// the best match answers, and the pick says so. With no match, or none
// taking it, the conversation's agent (fallback) answers, so a message never
// waits on a person because no agent took it. keep is who may answer.
func (p *Platform) decideAmong(ctx context.Context, tenant, project, message string, keep func(string) bool, fallback string) ([]Answerer, error) {
	project = projects.NameOf(project)
	cs, err := p.candidates(ctx, tenant, p.Projects.Tree(tenant), project, keep)
	if err != nil {
		return nil, err
	}
	found := join.Search(cs, message, join.Shortlist)
	if asker := p.asker(tenant, project); asker != nil {
		if joined := join.Joined(join.Route(ctx, asker, join.Candidates(found), message)); len(joined) > 0 {
			out := make([]Answerer, 0, min(len(joined), maxJoined))
			for _, d := range joined[:min(len(joined), maxJoined)] {
				out = append(out, Answerer{Agent: d.Agent, Picked: joinedReason(d)})
			}
			return out, nil
		}
	} else if len(found) > 0 {
		return []Answerer{{Agent: found[0].Name, Picked: pickedNoRouter + strings.Join(found[0].Terms, ", ") + "."}}, nil
	}
	if fallback != "" && (keep == nil || keep(fallback)) {
		return []Answerer{{Agent: fallback, Picked: pickedNoTaker}}, nil
	}
	return nil, fmt.Errorf("%w: no agent took it in %s", ErrNoDefault, p.whereOf(tenant, p.Projects.Tree(tenant), project))
}
