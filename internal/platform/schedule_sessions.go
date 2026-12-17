package platform

import (
	"context"
	"errors"

	"github.com/urmzd/humagen-sdk/orchestration/connectors/cron"
	"github.com/urmzd/humagen-sdk/orchestration/event"
	"github.com/urmzd/humagen-sdk/orchestration/session"
	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/projects"
	"github.com/urmzd/humagen/pkg/runs"
	"github.com/urmzd/humagen/pkg/threads"
)

// ScheduleParent is the parent of every session a schedule's runs are filed
// in: schedule://<name>. Sessions under it are the schedule's runs, newest
// first, so a schedule lists its runs as any session lists its children.
func ScheduleParent(name string) string { return "schedule://" + name }

// scheduledOrigin reports whether a tag is a schedule's: a cron occurrence or
// a person's run-now. Only those two carry a schedule's name the index
// believes (runs.Record).
func scheduledOrigin(tag event.Envelope) bool {
	o := wire.Origin(tag)
	return (o == cron.Name || o == runs.OriginManual) && wire.SurfaceOf(tag).CronSchedule != ""
}

// personalScheduleOwner is who a schedule's runs act for when its clock
// fires it: the person who wrote what it runs (authorOf), when the schedule
// is filed in that person's own Personal project and the workspace lets
// Personal projects use their owners' connected accounts
// (personalAccountsOn). Anywhere else anyone with schedules:write may change
// a schedule's words, so its clock acts for nobody (credentials.go). Nobody
// but its owner may file, change, pause, run or delete a schedule in a
// Personal project (MayFileIn), so its words are the owner's.
//
// The author must also be the schedule's creator, to whom its answers go
// (metaCreatedBy): an answer drawn from one person's accounts is never sent
// to another. And they must still be able to run it now, as Run Now asks of
// whoever presses it: an active account and a role with schedules:write in
// the workspace policy, read as primary sign-in reads it (byPolicy), and a
// place in the project.
//
// It is "" for every other schedule: one in a shared project or the
// workspace, one the platform file declares, an assignment's, one someone
// else created, one whose author is not the project's owner, is no longer
// active or holds no such role, and every schedule of a workspace that has
// not opted in.
func (p *Platform) personalScheduleOwner(tenant string, e ScheduleEntry) string {
	if !p.personalAccountsOn(tenant) || e.About.Managed != "" || AssignmentSchedule(e.Schedule) {
		return ""
	}
	author := authorOf(e.Schedule, e.About)
	if author == "" || e.Context[metaCreatedBy] != author {
		return ""
	}
	project := e.Context[runs.MetaProject]
	pr, ok := p.Projects.Tree(tenant).Get(project)
	if !ok || pr.Archived || pr.PersonalOwner != author {
		return ""
	}
	who := p.byPolicy(tenant, author)
	if !who.Can(auth.SchedulesWrite) || p.MayFileIn(who, project) != nil {
		return ""
	}
	return author
}

// fileInScheduleSession files a scheduled run in a session of its own, in
// the schedule's project, so each run is a session there: one per
// occurrence, keyed (schedule://<name>, agent, occurrence), so the same
// occurrence delivered again finds the same session. Its readers are the
// project's, as the run's are, and it belongs to who wrote what the schedule
// runs. It is made once the run is admitted, so a refused occurrence leaves
// no empty session. A session that cannot be made leaves the run its own
// conversation, as every scheduled run was before, rather than lose it.
//
// A run that acts for the owner of the schedule's Personal project
// (personalScheduleOwner) is a private session with that person as its one
// participant, as a background task's is: the conversation they alone read,
// where their own accounts may be used.
//
// A thread named in the tag is never believed: the platform names it here.
func (p *Platform) fileInScheduleSession(ctx context.Context, tag event.Envelope, project string) event.Envelope {
	wire.DeleteMeta(&tag, runs.MetaThread)
	name := wire.SurfaceOf(tag).CronSchedule
	agent := wire.AgentOf(tag)
	ch, err := p.Projects.Channel(tag.Tenant, project, projects.General)
	if err != nil || ch.Archived {
		p.log.Warn("platform: a scheduled run stays its own conversation", "schedule", name, "project", project, "error", err)
		return tag
	}
	rec, err := p.Sessions.Open(ctx, tag.Tenant, session.Open{Parent: ScheduleParent(name), Agent: agent, Label: tag.ID, Channel: wire.Channel(tag.Tenant)})
	if err != nil {
		p.log.Warn("platform: a scheduled run stays its own conversation", "schedule", name, "error", err)
		return tag
	}
	// A schedule removed since it fired belongs to nobody.
	var by string
	e, err := p.Schedules.Entry(tag.Tenant, name)
	if err == nil {
		by = authorOf(e.Schedule, e.About)
	}
	title := name
	if ask := wire.Meta(tag)[runs.MetaAsk]; ask != "" {
		title = firstWords(ask, threads.MaxTitle)
	}
	at := p.now()
	th := threads.Thread{
		ID: rec.ID, Project: project, Channel: ch.Name, Title: title, Visibility: threads.Shared,
		CreatedBy: by, Default: agent, Agents: []string{agent},
		Session: &threads.SessionIdentity{Agent: agent, Parent: rec.Key.Parent, Label: rec.Key.Label},
	}
	if owner := personOf(wire.ActorOf(tag)); err == nil && owner != "" && project == e.Context[runs.MetaProject] && owner == p.personalScheduleOwner(tag.Tenant, e) {
		th.Visibility = threads.Private
		th.Participants = []threads.Participant{{Kind: threads.Person, Name: owner, Owner: true, At: at}}
	}
	if _, err := p.Threads.Create(tag.Tenant, th, at); err != nil && !errors.Is(err, threads.ErrExists) {
		p.log.Warn("platform: a scheduled run stays its own conversation", "schedule", name, "error", err)
		return tag
	}
	wire.SetMeta(&tag, runs.MetaThread, rec.ID)
	return tag
}
