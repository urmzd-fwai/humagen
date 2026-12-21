package app

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/urmzd/humagen-sdk/orchestration/isolation"
	poolleaser "github.com/urmzd/humagen-sdk/orchestration/isolation/isolate"
	"github.com/urmzd/humagen-sdk/sandbox/isolate"
	"github.com/urmzd/humagen/internal/platform"
)

// imageLeaser starts a Docker sandbox only when a run needs one. Default
// and workspace images share the same admission limit. Docker retains image
// layers independently of the sandbox lifetime.
type imageLeaser struct {
	driver  isolate.Driver
	classes []platform.ComputerClass
	cfg     poolleaser.Config
	// check says whether the daemon instances start on answers (Check).
	// Nil checks nothing.
	check  func(context.Context) error
	room   chan struct{}
	closed chan struct{}
	stop   sync.Once
	live   atomic.Int64
	grants sync.Map // lease id to the request that granted its egress
}

var _ isolation.Leaser = (*imageLeaser)(nil)

func newImageLeaser(d isolate.Driver, cfg poolleaser.Config) (*imageLeaser, error) {
	if cfg.ConnectorsImage == "" {
		cfg.ConnectorsImage = cfg.Image
	}
	maximum := cfg.Pool.Max
	if maximum <= 0 {
		maximum = isolate.DefaultPoolMax
	}
	// The Humagen SDK fills a warm slot by default. A pool of one has no space for
	// an extra instance. Close it before returning its only lease so it
	// cannot refill when the run releases the instance.
	cfg.Pool = isolate.PoolConfig{Max: 1, OnError: cfg.Pool.OnError}
	probe, err := poolleaser.New(d, cfg)
	if err != nil {
		return nil, err
	}
	if err := probe.Close(context.Background()); err != nil {
		return nil, err
	}
	return &imageLeaser{driver: d, cfg: cfg, room: make(chan struct{}, maximum), closed: make(chan struct{})}, nil
}

func (l *imageLeaser) Lease(ctx context.Context, req isolation.Request) (isolation.Instance, error) {
	return l.lease(ctx, req, l.cfg)
}

func (l *imageLeaser) ComputerClasses() []platform.ComputerClass {
	return slices.Clone(l.classes)
}

// LeaseComputer changes only the workload bounds for this lease. Every
// computer, image check and ordinary turn competes for the same capacity.
func (l *imageLeaser) LeaseComputer(ctx context.Context, req isolation.Request, c platform.ComputerClass) (isolation.Instance, error) {
	if !slices.Contains(l.classes, c) || req.Connectors {
		return nil, isolate.ErrInvalidSpec
	}
	cfg := l.cfg
	cfg.Resources.CPUMillis = c.CPUMillis
	cfg.Resources.MemoryBytes = c.MemoryMiB << 20
	cfg.Resources.DiskBytes = c.DiskMiB << 20
	cfg.Resources.PIDs = c.PIDs
	return l.lease(ctx, req, cfg)
}

func (l *imageLeaser) lease(ctx context.Context, req isolation.Request, cfg poolleaser.Config) (isolation.Instance, error) {
	select {
	case <-l.closed:
		return nil, isolate.ErrClosed
	case <-ctx.Done():
		return nil, fmt.Errorf("sandbox: waiting for an available instance: %w", ctx.Err())
	case l.room <- struct{}{}:
	}
	select {
	case <-l.closed:
		<-l.room
		return nil, isolate.ErrClosed
	default:
	}
	once, err := poolleaser.New(l.driver, cfg)
	if err != nil {
		<-l.room
		return nil, err
	}
	inst, err := once.Lease(ctx, req)
	_ = once.Close(context.WithoutCancel(ctx))
	if err != nil {
		<-l.room
		return nil, err
	}

	id := inst.ID()
	if granted, ok := once.Granted(id); ok {
		l.grants.Store(id, granted)
	}
	l.live.Add(1)
	return &imageInstance{Instance: inst, done: func() {
		l.grants.Delete(id)
		l.live.Add(-1)
		<-l.room
	}}, nil
}

func (l *imageLeaser) Granted(id string) (isolation.Request, bool) {
	if req, ok := l.grants.Load(id); ok {
		return req.(isolation.Request), true
	}
	return isolation.Request{}, false
}

func (l *imageLeaser) Stats() isolate.PoolStats {
	return isolate.PoolStats{Live: len(l.room), Leased: int(l.live.Load())}
}

// Close refuses new leases. In-flight runs destroy their instance when
// they release their lease.
func (l *imageLeaser) Close(context.Context) error {
	l.stop.Do(func() { close(l.closed) })
	return nil
}

type imageInstance struct {
	isolation.Instance
	done func()
	once sync.Once
}

func (i *imageInstance) Close(ctx context.Context) error {
	err := i.Instance.Close(ctx)
	i.once.Do(i.done)
	return err
}

// Check says why the sandbox cannot start an instance now, or nil:
// readiness and Health ask it (platform/readiness.go). It starts nothing.
func (l *imageLeaser) Check(ctx context.Context) error {
	if l.check == nil {
		return nil
	}
	return l.check(ctx)
}
