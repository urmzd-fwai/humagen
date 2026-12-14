package locks

import (
	"context"
	"sync"
)

// Memory holds locks in this process. It is the backend for memory stores,
// which one process holds, and the first half of Postgres, so holders in one
// process wait on each other here and not on the database.
//
// A waiting Exclusive holder stops new Shared holders from joining, so a
// stream of Shared holders cannot keep it waiting for ever.
type Memory struct {
	mu    sync.Mutex
	locks map[Key]*entry
}

// entry is one key's state, kept while anyone holds or waits on it.
type entry struct {
	readers int
	writer  bool
	// writers is how many wait to hold it Exclusive.
	writers int
	// refs is the holders and waiters; at zero the entry is dropped.
	refs int
	// wake is closed and replaced each time the key is given back.
	wake chan struct{}
}

// NewMemory returns a Memory with nothing held.
func NewMemory() *Memory { return &Memory{locks: map[Key]*entry{}} }

// Lock implements Locker.
func (m *Memory) Lock(ctx context.Context, key Key, mode Mode) (context.Context, func(), error) {
	up := heldIn(ctx, m)
	if ok, err := up.covers(key, mode); ok || err != nil {
		return ctx, noop, err
	}
	release, err := m.take(ctx, key, mode)
	if err != nil {
		return ctx, nil, err
	}
	ctx, h := with(ctx, m, up, key, mode, nil)
	var once sync.Once
	return ctx, func() {
		once.Do(func() {
			h.gone.Store(true)
			release()
		})
	}, nil
}

// take waits until key is held in mode in this process, and returns the
// function that gives it back.
func (m *Memory) take(ctx context.Context, key Key, mode Mode) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m.mu.Lock()
	e := m.locks[key]
	if e == nil {
		e = &entry{wake: make(chan struct{})}
		m.locks[key] = e
	}
	e.refs++
	if mode == Exclusive {
		e.writers++
	}
	for {
		if mode == Exclusive && !e.writer && e.readers == 0 {
			e.writers--
			e.writer = true
			break
		}
		if mode == Shared && !e.writer && e.writers == 0 {
			e.readers++
			break
		}
		wake := e.wake
		m.mu.Unlock()
		select {
		case <-wake:
			m.mu.Lock()
		case <-ctx.Done():
			m.mu.Lock()
			if mode == Exclusive {
				e.writers--
			}
			m.drop(key, e)
			m.mu.Unlock()
			return nil, ctx.Err()
		}
	}
	m.mu.Unlock()
	return func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		if mode == Exclusive {
			e.writer = false
		} else {
			e.readers--
		}
		m.drop(key, e)
	}, nil
}

// drop takes one holder or waiter off e, wakes the rest, and forgets e once
// nobody holds or waits on it. m.mu is held.
func (m *Memory) drop(key Key, e *entry) {
	e.refs--
	close(e.wake)
	e.wake = make(chan struct{})
	if e.refs == 0 {
		delete(m.locks, key)
	}
}
