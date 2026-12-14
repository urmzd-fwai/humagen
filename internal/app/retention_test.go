package app

import (
	"maps"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/urmzd/humagen/internal/platform"
	"github.com/urmzd/humagen/pkg/spec"
)

// A start hands the platform each workspace's retention and session limits
// as its Platform document sets them, nothing for a workspace that leaves
// them out, which keeps everything at the defaults, and the run ledger's
// retention: 90 days when the System document leaves it out, none for off.
func TestAStartHandsOnRetentionAndSessionLimits(t *testing.T) {
	path := filepath.Join(t.TempDir(), "humagen.yaml")
	write := func(ledger string) {
		t.Helper()
		body := "api_version: humagen/v1\nkind: System\nspec:\n  auth: {kind: dev, tenant: {claim: tenant}}\n" + ledger + "---\n" +
			"api_version: humagen/v1\nkind: Platform\nmetadata: {name: default}\nspec:\n  workspace: {limits: {sessions: 20000}, retention: {sessions: {after: 365d, action: archive}, runs: 400d}}\n---\n" +
			"api_version: humagen/v1\nkind: Platform\nmetadata: {name: globex}\n"
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var (
		retention map[string]spec.Retention
		limits    map[string]spec.Limits
		ledger    time.Duration
	)
	o := Options{Platform: func(cfg *platform.Config) error {
		retention, limits, ledger = maps.Clone(cfg.Retention), maps.Clone(cfg.WorkspaceLimits), cfg.LedgerRetention
		return nil
	}}
	write("")
	_, stop := serveUntil(t, o, "-f", path, "-addr", "127.0.0.1:0")
	stop()
	if r, ok := retention["default"]; len(retention) != 1 || !ok || r.Sessions == nil || r.Sessions.Action != spec.RetainArchive || r.Runs != "400d" {
		t.Fatalf("retention = %+v", retention)
	}
	if want := map[string]spec.Limits{"default": {Sessions: 20000}}; !maps.Equal(limits, want) {
		t.Fatalf("limits = %v, want %v", limits, want)
	}
	if ledger != 90*24*time.Hour {
		t.Fatalf("ledger retention left out = %v, want 90 days", ledger)
	}
	write("  execution: {ledger_retention: \"off\"}\n")
	_, stop = serveUntil(t, o, "-f", path, "-addr", "127.0.0.1:0")
	stop()
	if ledger != 0 {
		t.Fatalf("ledger retention off = %v, want none", ledger)
	}
}
