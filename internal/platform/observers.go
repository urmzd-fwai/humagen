package platform

import (
	"cmp"
	"context"
	"sync"
	"time"

	"github.com/urmzd/humagen-sdk/orchestration/bus"

	"github.com/urmzd/humagen/pkg/spec"
)

// observers runs, for each tenant this process watches, the parts of the
// observer groups it owns (event_partitions.go, event_members.go).
type observers struct {
	p        *Platform
	parts    int
	consumer partitionConsumer
	members  *members
	// id names this process among the members. Empty is a random name;
	// only tests set it.
	id string

	mu sync.Mutex
	// ctx and spawn are Run's: what a part runs on and how it is started.
	// Nil before begin.
	ctx   context.Context
	spawn func(name string, fn func() error)
	// tenants are the tenants watched here.
	tenants map[string]bool
	// running is the parts read here, each stopped by its function.
	running map[observerPart]context.CancelFunc
}

// observerPart is one part of one observer group on one tenant.
type observerPart struct {
	tenant, group string
	part          int
}

// watchTopic is the notice a process sends when it starts watching a
// tenant, so every process watches it and the owner of each of its parts
// reads it at once.
const watchTopic = "humagen.watch"

// begin starts the observers on ctx, starting each part with spawn. With
// more than one part it reads the members before it returns, so the first
// tenants are placed, and keeps them read until ctx ends.
func (o *observers) begin(ctx context.Context, p *Platform, spawn func(name string, fn func() error)) {
	parts := min(max(p.cfg.EventPartitions, 1), spec.MaxEventPartitions)
	shared := cmp.Or(p.cfg.Backends.Shared, p.cfg.Backends.State)
	o.mu.Lock()
	o.p, o.parts, o.consumer = p, parts, filteredParts{p.broker}
	o.members = newMembers(shared, o.id, p.now)
	o.ctx, o.spawn = ctx, spawn
	o.tenants, o.running = map[string]bool{}, map[observerPart]context.CancelFunc{}
	o.mu.Unlock()
	if parts == 1 {
		return
	}
	first, cancel := context.WithTimeout(ctx, memberBeat)
	if err := o.members.beat(first); err != nil {
		p.log.Warn("platform: the processes that fold events could not be read; this one reads every part until they can", "error", err)
	}
	cancel()
	if r := p.cfg.Backends.Notices; r != nil {
		stop := r.Listen(watchTopic, func(tenant string, _ []byte) { p.watchHere(tenant) })
		context.AfterFunc(ctx, stop)
	}
	spawn("observer placement", func() error { return o.place(ctx) })
}

// watch starts the parts of tenant this process owns.
func (o *observers) watch(tenant string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.ctx == nil {
		return
	}
	o.tenants[tenant] = true
	o.placeLocked(tenant)
}

// unwatch stops the parts of tenant read here, and places it no more.
func (o *observers) unwatch(tenant string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	delete(o.tenants, tenant)
	for k, stop := range o.running {
		if k.tenant == tenant {
			stop()
			delete(o.running, k)
		}
	}
}

// announce tells the other processes this one started watching tenant.
// With one part every process that watches a tenant reads it, so there is
// nothing to tell.
func (o *observers) announce(tenant string) {
	o.mu.Lock()
	ctx, parts, p := o.ctx, o.parts, o.p
	o.mu.Unlock()
	if ctx == nil || parts <= 1 || p.cfg.Backends.Notices == nil {
		return
	}
	r := p.cfg.Backends.Notices
	go func() {
		send, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if err := r.Send(send, watchTopic, tenant, []byte("{}")); err != nil && ctx.Err() == nil {
			p.log.Warn("platform: the other processes were not told of a tenant to watch; they find it on their next scan", "tenant", tenant, "error", err)
		}
	}()
}

// place keeps the members read and the parts placed until ctx ends, then
// removes this process's record so the others take its parts at once.
func (o *observers) place(ctx context.Context) error {
	defer func() {
		bye, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		o.members.leave(bye)
	}()
	tick := time.NewTicker(memberBeat)
	defer tick.Stop()
	failing := false
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
		err := o.members.beat(ctx)
		switch {
		case ctx.Err() != nil:
			return nil
		case err != nil && !failing:
			o.p.log.Warn("platform: the processes that fold events could not be read; parts stay where they are", "error", err)
		case err == nil && failing:
			o.p.log.Info("platform: the processes that fold events can be read again")
		}
		failing = err != nil
		o.mu.Lock()
		for tenant := range o.tenants {
			o.placeLocked(tenant)
		}
		o.mu.Unlock()
	}
}

// placeLocked starts the parts of tenant this process owns and is not
// reading, and stops those it reads and no longer owns. The caller holds
// o.mu.
func (o *observers) placeLocked(tenant string) {
	for _, group := range observerGroups {
		for part := range o.parts {
			k := observerPart{tenant, group, part}
			owns := o.parts == 1 || o.members.owns(tenant, group, part)
			stop, running := o.running[k]
			switch {
			case owns && !running:
				o.start(k)
			case !owns && running:
				stop()
				delete(o.running, k)
			}
		}
	}
}

// start reads one part until it is stopped or Run ends. The caller holds
// o.mu.
func (o *observers) start(k observerPart) {
	ctx, stop := context.WithCancel(o.ctx)
	o.running[k] = stop
	p, parts := o.p, o.parts
	sub := p.observerSubscription(k.group, k.tenant)
	join := func(ctx context.Context) (bus.GroupStream, error) {
		return o.consumer.consumePart(ctx, k.group, sub, k.part, parts)
	}
	name := partitionGroup(k.group, k.part, parts) + " " + k.tenant
	o.spawn(name, func() error {
		observed, err := join(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		return p.observeTenant(ctx, k.group, k.tenant, observed, join)
	})
}
