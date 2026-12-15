// Package leader elects one process to run the work a deployment must do
// once, however many replicas it runs: housekeeping on a ticker, schedules,
// reminders. Work that each replica does for its own share, such as a
// tenant's delivery, is not elected here.
//
// An elector made WithKey is a lease on one thing rather than on the
// deployment: one process at a time holds each key, different keys may be
// held by different processes, and WithDelay lets a process that already
// holds many leave the next to another.
//
// The Postgres electors of one process campaign on one Session: one
// connection holds the deployment's leadership and every lease the process
// holds, and a follower asks for its lock on that connection rather than
// on a new one each time.
//
// An Elector calls a term function each time this process becomes the
// leader, with a context that ends when it stops being one. A term may be
// cut short at any moment, by a lost connection or a shutdown, so the work
// in it must be safe to stop and to repeat on another process.
package leader

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
)

// Term is the work done while this process leads. It returns when ctx ends;
// returning early gives up leadership.
type Term func(ctx context.Context)

// Elector campaigns for leadership.
type Elector interface {
	// Campaign blocks until ctx is done. Each time this process wins it
	// calls term, and it campaigns again once the term ends.
	Campaign(ctx context.Context, term Term) error
}

// Always is the elector of a deployment of one process: it leads at once
// and for as long as it runs.
type Always struct{}

// Campaign implements Elector.
func (Always) Campaign(ctx context.Context, term Term) error {
	term(ctx)
	<-ctx.Done()
	return nil
}

// LockClass is the first half of the advisory lock a Postgres elector
// holds. The second half is the schema's hash, so two deployments in two
// schemas of one database each elect their own leader.
const LockClass = 0x6c656164 // "lead"

// KeyClass is the first half of the advisory lock a keyed elector (WithKey)
// holds. The second half is the hash of the schema and the key.
const KeyClass = 0x6b657973 // "keys"

// DefaultInterval is how often a follower asks for the lock and the leader
// checks the connection that holds it.
const DefaultInterval = 2 * time.Second

// A leader's check of its connection may take up to pingFor intervals, and
// a process that wins the lock waits graceFor intervals before its term
// starts. The lock is free the moment the old leader's session ends, but the
// old leader learns it only at its next failed check; the grace outlasts
// that check, so the old term has ended before the new one begins.
const (
	pingFor  = 2
	graceFor = pingFor + 1
)

// Postgres elects a leader with a session advisory lock held on a
// connection apart from any pool: its Session's. The process whose
// connection holds the lock leads; when that connection ends, for any
// reason, Postgres releases the lock and another process takes it at its
// next try. The electors of one process share one Session, and so one
// connection, however many keys they campaign for.
type Postgres struct {
	session *Session
	// owns is set for an elector NewPostgres made with a session of its
	// own, which it hangs up when its campaign ends.
	owns     bool
	interval time.Duration
	log      *slog.Logger
	// class and key name the lock: LockClass and no key for the
	// deployment's leader, KeyClass and a key for a lease.
	class int32
	key   string
	delay func() time.Duration
}

var discard = slog.New(slog.DiscardHandler)

// Option configures a Postgres elector.
type Option func(*Postgres)

// WithInterval sets how often a follower asks for the lock and the leader
// checks its connection. A lost leader stops within about three intervals,
// and a new one starts about three intervals after it wins the lock.
func WithInterval(d time.Duration) Option {
	return func(e *Postgres) {
		if d > 0 {
			e.interval = d
		}
	}
}

// WithLogger sets where elections are logged.
func WithLogger(l *slog.Logger) Option {
	return func(e *Postgres) {
		if l != nil {
			e.log = l
		}
	}
}

// WithKey makes the elector a lease on key instead of the deployment's
// leadership: it holds an advisory lock of KeyClass on the schema and key,
// so one process at a time holds each key, and the deployment's leader is
// elected apart from it.
func WithKey(key string) Option {
	return func(e *Postgres) {
		if key != "" {
			e.class, e.key = KeyClass, key
		}
	}
}

// WithDelay waits what fn says before each time this process asks for the
// lock, the first included. A process that holds several leases can
// wait longer, so a process that holds fewer takes the next one.
func WithDelay(fn func() time.Duration) Option {
	return func(e *Postgres) { e.delay = fn }
}

// NewPostgres returns an elector on a session of its own, opened from cfg:
// one process's elector, apart from every other. A process that campaigns
// for more than one lock makes one Session and an Elector of it for each,
// so they share one connection.
func NewPostgres(cfg *pgx.ConnConfig, opts ...Option) (*Postgres, error) {
	s, err := NewSession(cfg)
	if err != nil {
		return nil, err
	}
	e := s.Elector(opts...)
	e.owns = true
	return e, nil
}

// Campaign implements Elector.
func (e *Postgres) Campaign(ctx context.Context, term Term) error {
	if e.owns {
		defer e.session.hangUp()
	}
	for {
		if e.delay != nil {
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(max(e.delay(), 0)):
			}
		}
		// A statement on the shared connection may take as long as a
		// leader's check of it before the connection counts as lost.
		h, err := e.session.try(lock{e.class, e.suffix()}, pingFor*e.interval)
		switch {
		case errors.Is(err, errClosed):
			// The process is stopping: it asks for nothing more.
		case err != nil && ctx.Err() == nil:
			e.log.Warn("leader: could not ask for the lock", "error", err)
		case h != nil:
			e.lead(ctx, h, term)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(e.interval):
		}
	}
}

// lockSQL and unlockSQL take and give back this elector's lock: the
// schema's hash for the leader, and the hash of the schema and the key for
// a lease.
const (
	lockSQL   = `SELECT pg_try_advisory_lock($1, hashtext(current_schema() || $2))`
	unlockSQL = `SELECT pg_advisory_unlock($1, hashtext(current_schema() || $2))`
)

// suffix is what the schema is hashed with: nothing for the leader, so its
// lock stays the one earlier releases took.
func (e *Postgres) suffix() string {
	if e.key == "" {
		return ""
	}
	return "/" + e.key
}

// grace waits out the old leader's last check, and reports whether the
// connection that holds the lock still answers after it.
func (e *Postgres) grace(ctx context.Context, h *hold) bool {
	select {
	case <-ctx.Done():
		return false
	case <-h.lost:
		return false
	case <-time.After(graceFor * e.interval):
	}
	return h.alive(pingFor*e.interval) == nil
}

// lead runs one term on h, a lock this process holds, and ends it when ctx
// ends, the term returns, or the connection that holds the lock stops
// answering. The term has returned by the time lead does, so two terms
// never overlap in one process.
func (e *Postgres) lead(ctx context.Context, h *hold, term Term) {
	if !e.grace(ctx, h) {
		h.release(e.interval)
		return
	}
	tctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		term(tctx)
	}()
	tick := time.NewTicker(e.interval)
	defer tick.Stop()
	end := func() {
		cancel()
		<-done
		// Nothing to give back when the connection is gone: its locks went
		// with it.
		h.release(e.interval)
	}
	for {
		select {
		case <-ctx.Done():
			end()
			return
		case <-done:
			end()
			return
		case <-h.lost:
			// Another elector of this process found the connection gone.
			if ctx.Err() == nil {
				e.log.Warn("leader: lost the connection that holds the lock")
			}
			end()
			return
		case <-tick.C:
			// While the session is alive it holds the lock: a session lock
			// is released only by its owner or when the session ends.
			if err := h.alive(pingFor * e.interval); err != nil && ctx.Err() == nil {
				e.log.Warn("leader: lost the connection that holds the lock", "error", err)
				end()
				return
			}
		}
	}
}
