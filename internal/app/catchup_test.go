package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/urmzd/humagen/pkg/credref"
)

// How far back a new leader catches schedules up reaches the server as a
// flag, an hour when the file leaves it out, and a flag outside 0 to 24h is
// refused before anything starts.
func TestTheSpecSetsScheduleCatchUp(t *testing.T) {
	path := filepath.Join(t.TempDir(), "humagen.yaml")
	for body, want := range map[string]string{
		"  execution: {schedule_catch_up: 15m}\n": "-schedule-catch-up=15m",
		"  execution: {schedule_catch_up: 0s}\n":  "-schedule-catch-up=0s",
		"  execution: {max_depth: 4}\n":           "-schedule-catch-up=1h0m0s",
	} {
		if err := os.WriteFile(path, []byte("api_version: humagen/v1\nkind: System\nmetadata: {name: humagen}\nspec:\n"+body), 0o600); err != nil {
			t.Fatal(err)
		}
		l, err := loadFiles(t.Context(), Options{}, []string{path}, credref.Resolver{})
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(l.args, want) {
			t.Errorf("%s: args %v lack %s", strings.TrimSpace(body), l.args, want)
		}
	}
	for _, bad := range []string{"-schedule-catch-up=-1m", "-schedule-catch-up=25h"} {
		err := serve(Options{}, []string{"-auth=dev", "-addr=127.0.0.1:0", bad}, serveDefaults{})
		if err == nil || !strings.Contains(err.Error(), "-schedule-catch-up") {
			t.Errorf("%s: %v", bad, err)
		}
	}
}
