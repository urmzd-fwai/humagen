package spec

import (
	"fmt"
	"time"
)

// Retention is workspace.retention: how long the workspace keeps its
// sessions and its run index. Left out, or with a part left out, that part
// is kept for good, as before retention was a setting. Removing a person's
// sessions is the workspace admin's choice, so nothing here has a default
// that removes anything: each part is written out, and a session is deleted
// only where action says delete.
type Retention struct {
	// Sessions puts away the sessions nobody touched for a time. Left out,
	// no session is archived or deleted for its age.
	Sessions *SessionRetention `json:"sessions,omitempty"`
	// Runs is how long a session's runs stay in the run index after its last
	// run: whole days, such as "400d", or a Go duration. At least 30 days.
	// Then the session's runs, with their details, statistics and spend, leave
	// the index together, and its messages stay. Left out, they stay.
	Runs string `json:"runs,omitempty"`
}

// SessionRetention is workspace.retention.sessions: when a session nobody
// touched is put away, and how.
type SessionRetention struct {
	// After is how long a session goes without a message or a change before
	// it is put away: whole days, such as "365d", or a Go duration. At least
	// 30 days. Required.
	After string `json:"after"`
	// Action is what becomes of such a session: "archive" hides it from
	// every list and adds it to the deletion queue, where an admin approves
	// or rejects deleting it, as when a person archives it; "delete" removes
	// its messages and notes at once, as an approved deletion does, and keeps
	// its record so it never shows again. Required: there is no default.
	Action string `json:"action"`
}

// The actions workspace.retention.sessions.action names.
const (
	RetainArchive = "archive"
	RetainDelete  = "delete"
)

// MinHistoryRetention is the least workspace.retention takes, for sessions
// and for runs.
const MinHistoryRetention = 30 * 24 * time.Hour

// SessionAge is how long a session goes untouched before it is put away,
// and false when sessions are kept whatever their age. A document that
// passed its check never sets one it cannot read.
func (r *Retention) SessionAge() (time.Duration, bool) {
	if r == nil || r.Sessions == nil || r.Sessions.After == "" {
		return 0, false
	}
	d, err := parseHistoryRetention(r.Sessions.After)
	return d, err == nil
}

// RunAge is how long a session's runs stay in the run index after its last
// run, and false when they stay for good.
func (r *Retention) RunAge() (time.Duration, bool) {
	if r == nil || r.Runs == "" {
		return 0, false
	}
	d, err := parseHistoryRetention(r.Runs)
	return d, err == nil
}

// check refuses a part that cannot be read, shorter than
// MinHistoryRetention, or sessions without an action. Its error starts with
// the field.
func (r Retention) check() error {
	if s := r.Sessions; s != nil {
		if s.After == "" {
			return fmt.Errorf("sessions.after: required: how long a session goes untouched, such as 365d")
		}
		if _, err := parseHistoryRetention(s.After); err != nil {
			return fmt.Errorf("sessions.after: %w", err)
		}
		switch s.Action {
		case RetainArchive, RetainDelete:
		case "":
			return fmt.Errorf("sessions.action: required: archive or delete")
		default:
			return fmt.Errorf("sessions.action: %q is archive or delete", s.Action)
		}
	}
	if r.Runs != "" {
		if _, err := parseHistoryRetention(r.Runs); err != nil {
			return fmt.Errorf("runs: %w", err)
		}
	}
	return nil
}

// parseHistoryRetention reads a retention as ParseRetention does, and
// refuses less than MinHistoryRetention.
func parseHistoryRetention(s string) (time.Duration, error) {
	d, err := ParseRetention(s)
	if err != nil {
		return 0, err
	}
	if d < MinHistoryRetention {
		return 0, fmt.Errorf("%q is less than the least retention, 30d", s)
	}
	return d, nil
}
