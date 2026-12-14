package spec

import (
	"strings"
	"testing"
	"time"

	"github.com/urmzd/humagen/pkg/threads"
)

// Each session limit's default is the bound the threads store keeps when no
// limit is given, so a workspace that sets none holds what it held before
// the limits were settings.
func TestSessionLimitDefaultsAreTheStores(t *testing.T) {
	d := DefaultLimits()
	if d.Sessions != threads.MaxThreads || d.ProjectSessions != threads.MaxProjectThreads {
		t.Fatalf("defaults = %+v, the store's %d and %d", d, threads.MaxThreads, threads.MaxProjectThreads)
	}
}

// workspace.limits.sessions and project_sessions load, and a limit below
// its default, above MaxLimit, or a project's above the workspace's fails
// the check with its path.
func TestSessionLimitsAreChecked(t *testing.T) {
	plat := "api_version: humagen/v1\nkind: Platform\nmetadata: {name: default}\nspec:\n"
	cfg, err := loadBody(t, plat+"  workspace: {limits: {sessions: 200000}}\n")
	if err != nil {
		t.Fatal(err)
	}
	if l := cfg.Platforms[0].Spec.Workspace.Limit(); l.Sessions != 200000 || l.ProjectSessions != DefaultProjectSessions {
		t.Fatalf("limits = %+v", l)
	}
	if got := (Workspace{}).Limit(); got != DefaultLimits() {
		t.Fatalf("no limits = %+v", got)
	}
	for name, tc := range map[string]struct{ body, want string }{
		"below the default":    {"{limits: {sessions: 100}}", "workspace.limits.sessions: 100 is below the default, 10000"},
		"past the most":        {"{limits: {project_sessions: 2000000}}", "workspace.limits.project_sessions: 2000000 is above 1000000"},
		"more in a project":    {"{limits: {project_sessions: 20000}}", "workspace.limits.project_sessions: 20000 is above sessions, 10000"},
		"a limit there is not": {"{limits: {threads: 20000}}", `unknown field "threads"`},
	} {
		_, err := loadBody(t, plat+"  workspace: "+tc.body+"\n")
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want %q", name, err, tc.want)
		}
	}
}

// workspace.retention keeps everything when it is left out, and each part
// it sets is read; a part it cannot read, too short, or a sessions part
// without its action fails the check with its path.
func TestRetentionIsExplicitAndChecked(t *testing.T) {
	plat := "api_version: humagen/v1\nkind: Platform\nmetadata: {name: default}\nspec:\n"
	cfg, err := loadBody(t, plat+"  workspace: {}\n")
	if err != nil {
		t.Fatal(err)
	}
	r := cfg.Platforms[0].Spec.Workspace.RetentionPolicy
	if _, on := r.SessionAge(); on {
		t.Fatal("sessions are put away with no retention set")
	}
	if _, on := r.RunAge(); on {
		t.Fatal("runs leave the index with no retention set")
	}
	cfg, err = loadBody(t, plat+"  workspace: {retention: {sessions: {after: 365d, action: archive}, runs: 400d}}\n")
	if err != nil {
		t.Fatal(err)
	}
	r = cfg.Platforms[0].Spec.Workspace.RetentionPolicy
	if d, on := r.SessionAge(); !on || d != 365*24*time.Hour || r.Sessions.Action != RetainArchive {
		t.Fatalf("sessions = %v %v %+v", d, on, r.Sessions)
	}
	if d, on := r.RunAge(); !on || d != 400*24*time.Hour {
		t.Fatalf("runs = %v %v", d, on)
	}
	for name, tc := range map[string]struct{ body, want string }{
		"no action":         {"{retention: {sessions: {after: 365d}}}", "workspace.retention.sessions.action: required"},
		"another action":    {"{retention: {sessions: {after: 365d, action: purge}}}", `workspace.retention.sessions.action: "purge" is archive or delete`},
		"no age":            {"{retention: {sessions: {action: delete}}}", "workspace.retention.sessions.after: required"},
		"sessions too soon": {"{retention: {sessions: {after: 7d, action: delete}}}", `workspace.retention.sessions.after: "7d" is less than the least retention, 30d`},
		"runs too soon":     {"{retention: {runs: 240h}}", `workspace.retention.runs: "240h" is less than the least retention, 30d`},
		"runs unreadable":   {"{retention: {runs: soon}}", `workspace.retention.runs: "soon" is whole days`},
	} {
		_, err := loadBody(t, plat+"  workspace: "+tc.body+"\n")
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want %q", name, err, tc.want)
		}
	}
}

// execution.ledger_retention is 90 days when left out, "off" keeps every
// run, and less than 7 days fails the check.
func TestLedgerRetentionDefaultsToNinetyDays(t *testing.T) {
	if d, on := (Execution{}).LedgerKeep(); !on || d != 90*24*time.Hour {
		t.Fatalf("left out = %v %v", d, on)
	}
	if _, on := (Execution{LedgerRetention: "off"}).LedgerKeep(); on {
		t.Fatal(`"off" drops runs`)
	}
	if d, on := (Execution{LedgerRetention: "30d"}).LedgerKeep(); !on || d != 30*24*time.Hour {
		t.Fatalf("30d = %v %v", d, on)
	}
	sys := "api_version: humagen/v1\nkind: System\nspec:\n  auth: {kind: dev, tenant: {claim: tenant}}\n"
	if _, err := loadBody(t, sys+"  execution: {ledger_retention: 1d}\n"); err == nil || !strings.Contains(err.Error(), "execution.ledger_retention") {
		t.Fatalf("1d = %v", err)
	}
	if _, err := loadBody(t, sys+"  execution: {ledger_retention: off}\n"); err != nil {
		t.Fatalf("off = %v", err)
	}
}
