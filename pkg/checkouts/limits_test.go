package checkouts

import (
	"strings"
	"testing"
	"time"
)

// Left out, the limits are what the server always used; raised, they are
// what the deployment says, within bounds a checkout can fit in.
func TestLimitsDefaultsAndBounds(t *testing.T) {
	d := Limits{}.WithDefaults()
	if d != (Limits{CacheBytes: 8 << 30, TenantBytes: 2 << 30, Fills: 4, RepoBytes: 256 << 20, RepoFiles: 20_000, RunBytes: 1 << 30, RepoTimeout: 2 * time.Minute, RunTimeout: 4 * time.Minute}) {
		t.Fatalf("defaults = %+v", d)
	}
	if got, want := d.Reserve(), int64(256<<20+20_000*BlockBytes+40_000*EntryBytes); got != want {
		t.Fatalf("reserve = %d, want %d", got, want)
	}
	if o := d.Options(); o.MaxBytes != d.CacheBytes || o.TenantBytes != d.TenantBytes || o.MaxFills != 4 || o.Reserve != d.Reserve() {
		t.Fatalf("options = %+v", o)
	}
	if err := (Limits{}).Check(); err != nil {
		t.Fatalf("the defaults: %v", err)
	}
	raised := Limits{CacheBytes: 200 << 30, TenantBytes: 50 << 30, Fills: 16, RepoBytes: 2 << 30, RepoFiles: 200_000, RunBytes: 8 << 30, RepoTimeout: 10 * time.Minute, RunTimeout: 20 * time.Minute}
	if err := raised.Check(); err != nil {
		t.Fatalf("raised: %v", err)
	}
	for _, tc := range []struct {
		l    Limits
		want string
	}{
		{Limits{Fills: -1}, "fills"},
		{Limits{Fills: 65}, "fills"},
		{Limits{RepoBytes: 1000}, "repo_bytes"},
		{Limits{RepoFiles: 2_000_000}, "repo_files"},
		{Limits{RepoTimeout: time.Second}, "repo_timeout"},
		{Limits{RepoTimeout: 10 * time.Minute, RunTimeout: 5 * time.Minute}, "run_timeout"},
		{Limits{RunTimeout: time.Hour}, "run_timeout"},
		{Limits{CacheBytes: 1 << 30, TenantBytes: 2 << 30}, "workspace_bytes"},
		{Limits{TenantBytes: 300 << 20}, "cannot hold one repository's download"},
		{Limits{RepoBytes: 2 << 30, RunBytes: 1 << 30, TenantBytes: 4 << 30}, "run_bytes"},
	} {
		if err := tc.l.Check(); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%+v: %v, want an error naming %s", tc.l, err, tc.want)
		}
	}
	// A raised repository with the run's and the workspace's defaults
	// follows them up where it must.
	if d := (Limits{RepoBytes: 2 << 30, TenantBytes: 4 << 30}).WithDefaults(); d.RunBytes != 2<<30 {
		t.Fatalf("run bytes under a raised repository = %d", d.RunBytes)
	}
}
