package platform

import (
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

// threadLimits is a tenant's limits in the threads store: its sessions, and
// its sessions in one project.
func (p *Platform) threadLimits(tenant string) threads.Limits {
	l := p.WorkspaceLimits(tenant)
	return threads.Limits{Threads: l.Sessions, ProjectThreads: l.ProjectSessions}
}
