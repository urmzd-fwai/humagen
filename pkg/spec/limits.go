package spec

import (
	"fmt"

	"github.com/urmzd/humagen/pkg/state"
)

// Limits is workspace.limits: how much one workspace holds. Each limit left
// out, or zero, is its default, which is what the workspace held before the
// limit was a setting. A limit is raised, never lowered below its default:
// several stores read what they hold up to their limit in one bounded read,
// so a limit below what is already kept would stop that read.
//
// Raising a limit costs more than storage where a store reads everything it
// holds to answer one request: the comment on each field says when. Those
// limits exist to bound that read, and raising one makes every such request
// read more.
type Limits struct {
	// Sessions is the most sessions the workspace keeps a record of, a
	// deleted session's record included. The session lists that are not
	// paged from an index yet (the deletion queue, search, the project
	// rollup and some admin views) read every record, so each of them reads
	// up to this many.
	Sessions int `json:"sessions,omitempty"`
	// ProjectSessions is the most sessions one project keeps a record of,
	// the workspace's root included. A session moved into a project at the
	// limit is refused too.
	ProjectSessions int `json:"project_sessions,omitempty"`
	// People is the most people the directory records. A person's personal
	// project counts toward it, not toward Projects. A directory search
	// reads up to this many people for each search.
	People int `json:"people,omitempty"`
	// Waiting is the most people kept waiting: signed in holding no role. At
	// the limit a new one takes the place of one not seen in 30 days, else
	// of whoever signed in longest ago. Each new person waiting, and each
	// read of the list, reads every one kept.
	Waiting int `json:"waiting,omitempty"`
	// Projects is the most projects, personal projects aside. The project
	// tree is read whole whenever it changed, so it grows every read of it.
	Projects int `json:"projects,omitempty"`
	// ProjectMembers is the most entries one project lists in its members.
	ProjectMembers int `json:"project_members,omitempty"`
	// ChannelMembers is the most entries one restricted channel lists.
	ChannelMembers int `json:"channel_members,omitempty"`
	// ProjectAgents is the most agents that live in projects. They are part
	// of the project tree, read whole whenever it changed.
	ProjectAgents int `json:"project_agents,omitempty"`
	// Corpora is the most corpora. Listing them reads every one.
	Corpora int `json:"corpora,omitempty"`
	// KnowledgeSources is the most knowledge sources. Adding one, and each
	// refresh pass, reads every one.
	KnowledgeSources int `json:"knowledge_sources,omitempty"`
	// Alerts is the most alerts kept. At the limit the oldest resolved one
	// makes room, and a new alert is refused only when every one kept is
	// unresolved. Listing alerts, and the session list and notifications
	// built from them, read every one kept.
	Alerts int `json:"alerts,omitempty"`
	// BackgroundTasks is the most background tasks running at once. The
	// background loop reads every one each pass, and starting one reads
	// every one.
	BackgroundTasks int `json:"background_tasks,omitempty"`
	// BackgroundTasksPerPerson is the most background tasks one person runs
	// at once.
	BackgroundTasksPerPerson int `json:"background_tasks_per_person,omitempty"`
}

// The default of each limit: what a workspace held before it was a setting.
// Each equals the bound in its store (TestLimitDefaultsAreTheStores).
const (
	DefaultSessions        = 10000
	DefaultProjectSessions = 2000

	DefaultPeople                   = 5000
	DefaultWaiting                  = 50
	DefaultProjects                 = maxProjects
	DefaultProjectMembers           = maxMembers
	DefaultChannelMembers           = maxChannelMembers
	DefaultProjectAgents            = 2000
	DefaultCorpora                  = 200
	DefaultKnowledgeSources         = 200
	DefaultAlerts                   = 1000
	DefaultBackgroundTasks          = 500
	DefaultBackgroundTasksPerPerson = 20
)

// MaxLimit is the most any limit may be set to.
const MaxLimit = state.MaxConfiguredLimit

// DefaultLimits is every limit at its default.
func DefaultLimits() Limits {
	return Limits{
		Sessions: DefaultSessions, ProjectSessions: DefaultProjectSessions, People: DefaultPeople, Waiting: DefaultWaiting, Projects: DefaultProjects,
		ProjectMembers: DefaultProjectMembers, ChannelMembers: DefaultChannelMembers,
		ProjectAgents: DefaultProjectAgents, Corpora: DefaultCorpora,
		KnowledgeSources: DefaultKnowledgeSources, Alerts: DefaultAlerts,
		BackgroundTasks: DefaultBackgroundTasks, BackgroundTasksPerPerson: DefaultBackgroundTasksPerPerson,
	}
}

// Resolved is l with every limit left out at its default.
func (l Limits) Resolved() Limits {
	d := DefaultLimits()
	for _, f := range l.fields() {
		if *f.v == 0 {
			*f.v = *d.field(f.name)
		}
	}
	return l
}

// limitField is one limit, by its name in the file.
type limitField struct {
	name string
	v    *int
}

func (l *Limits) fields() []limitField {
	return []limitField{
		{"sessions", &l.Sessions}, {"project_sessions", &l.ProjectSessions}, {"people", &l.People}, {"waiting", &l.Waiting}, {"projects", &l.Projects},
		{"project_members", &l.ProjectMembers}, {"channel_members", &l.ChannelMembers},
		{"project_agents", &l.ProjectAgents}, {"corpora", &l.Corpora},
		{"knowledge_sources", &l.KnowledgeSources}, {"alerts", &l.Alerts},
		{"background_tasks", &l.BackgroundTasks}, {"background_tasks_per_person", &l.BackgroundTasksPerPerson},
	}
}

func (l *Limits) field(name string) *int {
	for _, f := range l.fields() {
		if f.name == name {
			return f.v
		}
	}
	return nil
}

// check refuses a limit below its default or above MaxLimit, and a
// per-person limit above the workspace's. Its error starts with the field.
func (l Limits) check() error {
	d := DefaultLimits()
	for _, f := range l.fields() {
		v, least := *f.v, *d.field(f.name)
		switch {
		case v == 0:
		case v < least:
			return fmt.Errorf("%s: %d is below the default, %d; a limit is raised, never lowered", f.name, v, least)
		case v > MaxLimit:
			return fmt.Errorf("%s: %d is above %d", f.name, v, MaxLimit)
		}
	}
	if r := l.Resolved(); r.BackgroundTasksPerPerson > r.BackgroundTasks {
		return fmt.Errorf("background_tasks_per_person: %d is above background_tasks, %d", r.BackgroundTasksPerPerson, r.BackgroundTasks)
	}
	if r := l.Resolved(); r.ProjectSessions > r.Sessions {
		return fmt.Errorf("project_sessions: %d is above sessions, %d", r.ProjectSessions, r.Sessions)
	}
	return nil
}
