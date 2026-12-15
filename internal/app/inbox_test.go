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

// A start hands the platform each workspace's inbox retention as its
// Platform document sets it, and nothing for a workspace that leaves it out,
// which keeps the default.
func TestAStartKeepsEachInboxForItsRetention(t *testing.T) {
	path := filepath.Join(t.TempDir(), "humagen.yaml")
	body := "api_version: humagen/v1\nkind: System\nspec:\n  auth: {kind: dev, tenant: {claim: tenant}}\n---\n" +
		"api_version: humagen/v1\nkind: Platform\nmetadata: {name: default}\nspec:\n  workspace: {inbox_retention: 30d}\n---\n" +
		"api_version: humagen/v1\nkind: Platform\nmetadata: {name: globex}\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	var got map[string]time.Duration
	o := Options{Platform: func(cfg *platform.Config) error {
		got = maps.Clone(cfg.InboxRetention)
		return nil
	}}
	_, stop := serveUntil(t, o, "-f", path, "-addr", "127.0.0.1:0")
	stop()
	if want := map[string]time.Duration{"default": 30 * 24 * time.Hour}; !maps.Equal(got, want) {
		t.Fatalf("retention = %v, want %v", got, want)
	}
}

// A start hands the platform each workspace's limits as its Platform
// document sets them, and nothing for a workspace that leaves them out,
// which keeps the defaults.
func TestAStartHandsEachWorkspaceItsLimits(t *testing.T) {
	path := filepath.Join(t.TempDir(), "humagen.yaml")
	body := "api_version: humagen/v1\nkind: System\nspec:\n  auth: {kind: dev, tenant: {claim: tenant}}\n---\n" +
		"api_version: humagen/v1\nkind: Platform\nmetadata: {name: default}\nspec:\n  workspace: {limits: {people: 20000, alerts: 5000}}\n---\n" +
		"api_version: humagen/v1\nkind: Platform\nmetadata: {name: globex}\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	var got map[string]spec.Limits
	o := Options{Platform: func(cfg *platform.Config) error {
		got = maps.Clone(cfg.WorkspaceLimits)
		return nil
	}}
	_, stop := serveUntil(t, o, "-f", path, "-addr", "127.0.0.1:0")
	stop()
	if want := map[string]spec.Limits{"default": {People: 20000, Alerts: 5000}}; !maps.Equal(got, want) {
		t.Fatalf("limits = %v, want %v", got, want)
	}
}
