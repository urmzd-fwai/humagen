package checkouts

import (
	"fmt"
	"time"
)

// Limits bound the repositories a server checks out for its runs: the
// commits one host keeps and how many it downloads at once, how large one
// repository and one run's repositories may be, and how long they may take.
// A zero field is its default (WithDefaults). The deployment sets them in
// the System document's checkouts block.
type Limits struct {
	// CacheBytes bounds the commits kept on one host, as the cache charges
	// them (blocks and inodes).
	CacheBytes int64
	// TenantBytes is one workspace's share of CacheBytes.
	TenantBytes int64
	// Fills is how many commits one host downloads at once.
	Fills int
	// RepoBytes and RepoFiles bound one repository's files.
	RepoBytes int64
	RepoFiles int
	// RunBytes bounds all of one run's repositories together.
	RunBytes int64
	// RepoTimeout bounds one repository's download, and RunTimeout all of
	// a run's checkouts, so a run waits at most that long for its
	// repositories before its first tool runs.
	RepoTimeout time.Duration
	RunTimeout  time.Duration
}

// The defaults of Limits.
const (
	DefaultCacheBytes  = 8 << 30
	DefaultTenantBytes = 2 << 30
	DefaultFills       = DefaultMaxFills
	DefaultRepoBytes   = 256 << 20
	DefaultRepoFiles   = 20_000
	DefaultRunBytes    = 1 << 30
	DefaultRepoTimeout = 2 * time.Minute
	DefaultRunTimeout  = 4 * time.Minute
)

// Bounds on what a deployment may set.
const (
	MaxCacheBytes   = 16 << 40
	MaxFills        = 64
	MinRepoBytes    = 1 << 20
	MaxRepoBytes    = 32 << 30
	MaxRepoFiles    = 1_000_000
	MinCheckoutTime = 10 * time.Second
	MaxCheckoutTime = 30 * time.Minute
)

// WithDefaults fills every zero field with its default.
func (l Limits) WithDefaults() Limits {
	if l.CacheBytes == 0 {
		l.CacheBytes = DefaultCacheBytes
	}
	if l.TenantBytes == 0 {
		l.TenantBytes = min(DefaultTenantBytes, l.CacheBytes)
	}
	if l.Fills == 0 {
		l.Fills = DefaultFills
	}
	if l.RepoBytes == 0 {
		l.RepoBytes = DefaultRepoBytes
	}
	if l.RepoFiles == 0 {
		l.RepoFiles = DefaultRepoFiles
	}
	if l.RunBytes == 0 {
		l.RunBytes = max(DefaultRunBytes, l.RepoBytes)
	}
	if l.RepoTimeout == 0 {
		l.RepoTimeout = DefaultRepoTimeout
	}
	if l.RunTimeout == 0 {
		l.RunTimeout = max(DefaultRunTimeout, l.RepoTimeout)
	}
	return l
}

// Entries is the most files and directories one repository holds.
func (l Limits) Entries() int { return 2 * l.RepoFiles }

// Reserve is what a download in flight is charged: the most one
// repository's checkout can take on disk.
func (l Limits) Reserve() int64 {
	return l.RepoBytes + int64(l.RepoFiles)*BlockBytes + int64(l.Entries())*EntryBytes
}

// Options are the cache's options for these limits.
func (l Limits) Options() Options {
	return Options{MaxBytes: l.CacheBytes, TenantBytes: l.TenantBytes, Reserve: l.Reserve(), MaxFills: l.Fills}
}

// Check refuses limits outside their bounds, and ones a checkout could
// never fit in: a workspace's share must hold one download in flight, and a
// run's repositories at least one repository. Zero fields are their
// defaults, so they are checked as such.
func (l Limits) Check() error {
	for _, f := range []struct {
		name string
		v    int64
	}{{"cache_bytes", l.CacheBytes}, {"workspace_bytes", l.TenantBytes}, {"fills", int64(l.Fills)}, {"repo_bytes", l.RepoBytes},
		{"repo_files", int64(l.RepoFiles)}, {"run_bytes", l.RunBytes}, {"repo_timeout", int64(l.RepoTimeout)}, {"run_timeout", int64(l.RunTimeout)}} {
		if f.v < 0 {
			return fmt.Errorf("checkouts: %s must not be negative", f.name)
		}
	}
	d := l.WithDefaults()
	switch {
	case d.CacheBytes > MaxCacheBytes:
		return fmt.Errorf("checkouts: cache_bytes is at most %d", int64(MaxCacheBytes))
	case d.Fills > MaxFills:
		return fmt.Errorf("checkouts: fills is 1 to %d", MaxFills)
	case d.RepoBytes < MinRepoBytes || d.RepoBytes > MaxRepoBytes:
		return fmt.Errorf("checkouts: repo_bytes is %d to %d", int64(MinRepoBytes), int64(MaxRepoBytes))
	case d.RepoFiles > MaxRepoFiles:
		return fmt.Errorf("checkouts: repo_files is 1 to %d", MaxRepoFiles)
	case d.RepoTimeout < MinCheckoutTime || d.RepoTimeout > MaxCheckoutTime:
		return fmt.Errorf("checkouts: repo_timeout is %s to %s", MinCheckoutTime, MaxCheckoutTime)
	case d.RunTimeout < d.RepoTimeout || d.RunTimeout > MaxCheckoutTime:
		return fmt.Errorf("checkouts: run_timeout is repo_timeout (%s) to %s", d.RepoTimeout, MaxCheckoutTime)
	case d.TenantBytes > d.CacheBytes:
		return fmt.Errorf("checkouts: workspace_bytes %d is more than cache_bytes %d", d.TenantBytes, d.CacheBytes)
	case d.TenantBytes < d.Reserve():
		return fmt.Errorf("checkouts: workspace_bytes %d cannot hold one repository's download in flight, %d with repo_bytes and repo_files", d.TenantBytes, d.Reserve())
	case d.RunBytes < d.RepoBytes:
		return fmt.Errorf("checkouts: run_bytes %d is less than repo_bytes %d", d.RunBytes, d.RepoBytes)
	}
	return nil
}
