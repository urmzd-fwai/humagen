package leader

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
)

// Session is the one connection a process campaigns on. The deployment's
// leadership and every lease (WithKey) the process asks for share it, so a
// process holds one connection for its elections however many keys it
// campaigns for, and a follower asks for a lock on that connection every
// interval instead of opening a new one each time.
//
// Each lock is a session advisory lock, so it lives exactly as long as the
// connection: when the connection ends, for any reason, Postgres releases
// every lock it held, every term this process leads on it ends, and the
// session opens a new connection at its next try.
//
// The connection is opened apart from any pool, so the URL must reach
// Postgres in session mode: a pooler in transaction mode would hand the
// connection, and its locks, to another client between statements.
type Session struct {
	connect func(context.Context) (*pgx.Conn, error)

	mu     sync.Mutex
	conn   *pgx.Conn
	lost   chan struct{} // closed when conn ends
	held   map[lock]struct{}
	closed bool
}

// lock is one advisory lock: its class, and what the schema is hashed with
// for its second half.
type lock struct {
	class  int32
	suffix string
}

// errClosed is a try on a session that was closed.
var errClosed = errors.New("leader: the session is closed")

// NewSession returns a session that opens its connection from cfg when it
// first asks for a lock. cfg's search_path decides the schema, and so the
// deployment, it elects in.
func NewSession(cfg *pgx.ConnConfig) (*Session, error) {
	if cfg == nil {
		return nil, errors.New("leader: no connection config")
	}
	cfg = cfg.Copy()
	return &Session{connect: func(ctx context.Context) (*pgx.Conn, error) { return pgx.ConnectConfig(ctx, cfg) }}, nil
}

// Elector returns an elector that campaigns on this session's connection.
func (s *Session) Elector(opts ...Option) *Postgres {
	e := &Postgres{
		session:  s,
		interval: DefaultInterval,
		log:      discard,
		class:    LockClass,
	}
	for _, o := range opts {
		o(e)
	}
	return e
}

// Close ends the session: its connection closes, every lock it held goes
// with it, and it opens no other. Every term on it ends.
func (s *Session) Close() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	s.dropLocked()
	return nil
}

// hangUp closes the connection, as a lost one is closed, and leaves the
// session open: the next try opens another.
func (s *Session) hangUp() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dropLocked()
}

// within is a context for one statement on the shared connection. It is not
// derived from a caller's context: a caller that stops while its statement
// is in flight would break the connection under every other lock it holds.
func within(wait time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), wait)
}

// try asks for l on the session's connection, opening one first when it has
// none. It returns a hold when this process now holds l, and nil when
// another process, or another elector of this one, holds it. wait bounds
// the connect and the statement.
func (s *Session) try(l lock, wait time.Duration) (*hold, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, errClosed
	}
	if s.conn != nil && s.conn.IsClosed() {
		s.dropLocked()
	}
	if s.conn == nil {
		ctx, cancel := within(wait)
		conn, err := s.connect(ctx)
		cancel()
		if err != nil {
			return nil, err
		}
		s.conn, s.lost, s.held = conn, make(chan struct{}), map[lock]struct{}{}
	}
	// A session lock is reentrant: asked again on the same connection, it
	// is granted again. So a lock this process holds is refused here.
	if _, ok := s.held[l]; ok {
		return nil, nil
	}
	ctx, cancel := within(wait)
	defer cancel()
	var got bool
	if err := s.conn.QueryRow(ctx, lockSQL, l.class, l.suffix).Scan(&got); err != nil {
		s.dropLocked()
		return nil, fmt.Errorf("leader: lock: %w", err)
	}
	if !got {
		return nil, nil
	}
	s.held[l] = struct{}{}
	return &hold{s: s, l: l, conn: s.conn, lost: s.lost}, nil
}

// dropLocked closes the connection. Every lock on it is gone, and every
// hold on it learns so from its lost channel. s.mu is held.
func (s *Session) dropLocked() {
	if s.conn == nil {
		return
	}
	close(s.lost)
	bye, cancel := within(time.Second)
	_ = s.conn.Close(bye)
	cancel()
	s.conn, s.lost, s.held = nil, nil, nil
}

// connected reports whether the session has a connection open now, for
// tests.
func (s *Session) connected() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.conn != nil
}

// hold is a lock this process holds on the session's connection.
type hold struct {
	s    *Session
	l    lock
	conn *pgx.Conn
	// lost is closed when the connection that holds the lock ends.
	lost <-chan struct{}
}

// alive checks that the connection that holds the lock still answers
// within wait. A connection that does not is closed, and every lock on it
// with it.
func (h *hold) alive(wait time.Duration) error {
	s := h.s
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn != h.conn {
		return errors.New("leader: the connection that held the lock ended")
	}
	ctx, cancel := within(wait)
	defer cancel()
	if err := s.conn.Ping(ctx); err != nil {
		s.dropLocked()
		return err
	}
	return nil
}

// release gives the lock back, if the connection that took it still holds
// it. A lock that cannot be given back closes the connection, so Postgres
// frees it.
func (h *hold) release(wait time.Duration) {
	s := h.s
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn != h.conn {
		return
	}
	delete(s.held, h.l)
	ctx, cancel := within(wait)
	defer cancel()
	if _, err := s.conn.Exec(ctx, unlockSQL, h.l.class, h.l.suffix); err != nil {
		s.dropLocked()
	}
}
