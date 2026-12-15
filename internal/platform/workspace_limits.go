package platform

import (
	"github.com/urmzd/humagen/pkg/background"
	"github.com/urmzd/humagen/pkg/people"
	"github.com/urmzd/humagen/pkg/projects"
	"github.com/urmzd/humagen/pkg/spec"
	"github.com/urmzd/humagen/pkg/threads"
)

// WorkspaceLimits is how much a workspace holds: what its Platform document
// sets in workspace.limits (Config.WorkspaceLimits), each limit it leaves
// out at its default. The stores hold each tenant to its own through the
// functions below, which every store calls on a write it bounds, and on a
// read the limit bounds.
func (p *Platform) WorkspaceLimits(tenant string) spec.Limits {
	return p.cfg.WorkspaceLimits[tenant].Resolved()
}

// projectCaps is a tenant's caps in the project store. A personal project is
// one per person, so the people limit is the personal projects' cap.
func (p *Platform) projectCaps(tenant string) projects.Caps {
	l := p.WorkspaceLimits(tenant)
	return projects.Caps{Projects: l.Projects, Personal: l.People, Homes: l.ProjectAgents, Members: l.ProjectMembers, ChannelMembers: l.ChannelMembers}
}

func (p *Platform) peopleLimits(tenant string) people.Limits {
	l := p.WorkspaceLimits(tenant)
	return people.Limits{People: l.People, Waiting: l.Waiting}
}

func (p *Platform) backgroundLimits(tenant string) background.Limits {
	l := p.WorkspaceLimits(tenant)
	return background.Limits{Active: l.BackgroundTasks, PerPerson: l.BackgroundTasksPerPerson}
}

func (p *Platform) alertLimit(tenant string) int  { return p.WorkspaceLimits(tenant).Alerts }
func (p *Platform) corpusLimit(tenant string) int { return p.WorkspaceLimits(tenant).Corpora }
func (p *Platform) sourceLimit(tenant string) int { return p.WorkspaceLimits(tenant).KnowledgeSources }

// threadLimits is a tenant's limits in the threads store: its sessions, and
// its sessions in one project.
func (p *Platform) threadLimits(tenant string) threads.Limits {
	l := p.WorkspaceLimits(tenant)
	return threads.Limits{Threads: l.Sessions, ProjectThreads: l.ProjectSessions}
}
