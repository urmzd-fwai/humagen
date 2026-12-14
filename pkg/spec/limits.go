package spec

import "fmt"

// Limits is workspace.limits: how much one workspace holds. Each limit left
// out, or zero, is its default, which is what the workspace held before the
// limit was a setting. A limit is raised, never lowered below its default.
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
}

// The default of each limit: what a workspace held before it was a setting.
// Each equals the bound in its store (TestLimitDefaultsAreTheStores).
const (
	DefaultSessions        = 10_000
	DefaultProjectSessions = 2_000
)

// MaxLimit is the most any limit may be set to.
const MaxLimit = 1_000_000

// DefaultLimits is every limit at its default.
func DefaultLimits() Limits {
	return Limits{Sessions: DefaultSessions, ProjectSessions: DefaultProjectSessions}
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
		{"sessions", &l.Sessions}, {"project_sessions", &l.ProjectSessions},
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
// project's limit above the workspace's. Its error starts with the field.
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
	if r := l.Resolved(); r.ProjectSessions > r.Sessions {
		return fmt.Errorf("project_sessions: %d is above sessions, %d", r.ProjectSessions, r.Sessions)
	}
	return nil
}
