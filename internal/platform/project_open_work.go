package platform

import (
	"strings"

	"github.com/urmzd/humagen/pkg/operations"
	"github.com/urmzd/humagen/pkg/runs"
	"github.com/urmzd/humagen/pkg/threads"
)

// Open work is project_changes' section of what is open in the subtree now,
// whatever the days it was asked for: the assignments not yet settled, and
// the next actions runs recorded (Action items) that nobody has started. It
// is what a weekly update reports beside the changes, and what the
// coordinator files next. As every section, it is read for everyone the
// recap reaches: nothing of a private conversation or a restricted channel,
// and an agent named only when they all may read it.

// maxOpenWorkThreads bounds the conversations whose next actions Open work
// reads: the subtree's most recently active.
const maxOpenWorkThreads = 50

// openState reports an assignment still open: neither its result nor
// cancelled.
func openState(s operations.WorkState) bool {
	return s != operations.Result && s != operations.Cancelled
}

// stateWords is an open assignment's state as a person reads it.
func stateWords(s operations.WorkState) string {
	switch s {
	case operations.InProgress:
		return "in progress"
	case operations.NeedsPerson:
		return "waiting on a person"
	}
	return strings.ReplaceAll(string(s), "_", " ")
}

// openWorkChanges is the Open work section's rows, each at when it last
// moved, so the newest comes first.
func (p *Platform) openWorkChanges(scope changesScope) []changeRow {
	in := make(map[string]bool, len(scope.projects))
	for _, name := range scope.projects {
		in[name] = true
	}
	where := func(project string) string {
		if project == "" {
			return "the workspace"
		}
		return project
	}
	var out []changeRow
	assigned, _, err := p.Operations.AssignmentPage(scope.tenant, "", operations.MaxResults, func(a operations.Assignment) bool {
		if !in[a.Project] || !openState(a.State) {
			return false
		}
		if a.Thread == "" {
			return true
		}
		// A missing or moved source cannot establish the audience of the goal.
		th, err := p.Threads.Get(scope.tenant, a.Thread)
		return err == nil && th.Project == a.Project && !p.confined(scope.tenant, th)
	})
	if err != nil {
		p.log.Warn("platform: assignments could not be read for the open work", "tenant", scope.tenant, "error", err)
	}
	for _, a := range assigned {
		agent := a.Agent
		if !scope.shown(agent) {
			agent = "an agent"
		}
		text := row("%s: %q, assignment %s, %s, owned by %s", where(a.Project), a.Goal, stateWords(a.State), agent, scope.person(a.Owner))
		if !a.DueAt.IsZero() {
			text = row("%s, due %s", text, day(a.DueAt))
		}
		if a.DeadlineMissed {
			text = row("%s, past its deadline", text)
		}
		if a.State == operations.Blocked && a.Blocker != "" {
			text = row("%s, blocked on %s", text, a.Blocker)
		}
		out = append(out, changeRow{a.UpdatedAt, text})
	}
	return append(out, p.openActions(scope, where)...)
}

// openActions is the next actions recorded in the subtree's most recently
// active conversations that no assignment holds: one that is assigned is
// listed as its assignment while open, and is done once settled.
func (p *Platform) openActions(scope changesScope, where func(string) string) []changeRow {
	page, _, err := p.ThreadPage(scope.tenant, runs.ThreadQuery{Projects: scope.projects, Limit: maxOpenWorkThreads})
	if err != nil {
		p.log.Warn("platform: conversations could not be read for the open work", "tenant", scope.tenant, "error", err)
		return nil
	}
	shown := make(map[string]ThreadSummary, len(page))
	ids := make([]string, 0, len(page))
	for _, t := range page {
		if t.Visibility == threads.Private || p.restrictedChannel(scope.tenant, t.Project, t.Channel) {
			continue
		}
		shown[t.ID] = t
		ids = append(ids, t.ID)
	}
	turns, err := p.Runs.Conversations(scope.tenant, ids)
	if err != nil {
		p.log.Warn("platform: next actions could not be read for the open work", "tenant", scope.tenant, "error", err)
		return nil
	}
	var out []changeRow
	seen := map[string]bool{}
	for _, id := range ids {
		t, list := shown[id], turns[id]
		for i := len(list) - 1; i >= 0; i-- {
			for _, item := range actionsOf(p.ShownRun(scope.tenant, list[i])) {
				if seen[item.ID] {
					continue
				}
				seen[item.ID] = true
				if _, held, err := p.Operations.Assignment(scope.tenant, item.ID); err != nil || held {
					continue
				}
				what := "the next action"
				if item.Proposed {
					what = "a proposed next action"
				}
				text := row("%s #%s: %q, %s in %q, not started", where(t.Project), t.Channel, item.Text, what, t.Title)
				out = append(out, changeRow{list[i].UpdatedAt, text})
			}
		}
	}
	return out
}
