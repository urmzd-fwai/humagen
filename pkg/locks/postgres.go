package locks

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgconn/ctxwatch"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Postgres holds locks as Postgres advisory locks, each in a transaction on
// a pool of its own, so every process on one database (and schema) holds
// the same locks. A lock is held while its transaction is open: a crash, a
// lost connection or a shutdown ends the transaction and frees the lock, so
// a process that dies never leaves a lock behind.
//
// A holder takes the key in this process first (Memory), so holders in one
// process wait for each other without a connection each, and only then in
// the database. A lock taken with a context that already carries a lock
// from this Postgres is taken in that lock's transaction: it needs no
// connection of its own, so holders that nest cannot use up the pool
// waiting for a second connection. Postgres cannot give back one lock of a
// transaction early, so a nested lock is held in the database until the
// outermost one is given back; in this process it is given back at once.
//
// The first lock of a transaction waits in the database, which queues
// waiters fairly and fails one of two holders that wait on each other. A
// nested lock is tried and tried again, never waited on, so a caller that
// gives up cannot cancel a statement on a transaction other locks are held
// in.
//
// The pool is apart from the stores' pool, so a holder never waits for a
// connection the code it guards needs. Its limit matches the store pool
// with a minimum of four. It
// opens connections only when they are used, and closes them after a minute
// idle.
type Postgres struct {
	local *Memory
	pool  *pgxpool.Pool
}

// Timing of the nested tries and of giving a lock back.
const (
	firstTry  = 2 * time.Millisecond
	lastTry   = 100 * time.Millisecond
	tryFor    = 10 * time.Second
	releaseIn = 5 * time.Second
	idleFor   = time.Minute
)

// OpenPostgres returns a Postgres whose pool is made from the settings of
// from: the same database and schema (search_path), and as many connections
// at most, with at least four. Close closes the pool; from stays the
// caller's.
func OpenPostgres(ctx context.Context, from *pgxpool.Pool) (*Postgres, error) {
	if from == nil {
		return nil, errors.New("locks: no pool")
	}
	cfg := from.Config()
	cfg.MinConns, cfg.MinIdleConns = 0, 0
	cfg.MaxConns = max(cfg.MaxConns, 4)
	cfg.MaxConnIdleTime = idleFor
	// Separate lock connections from the store pool in pg_stat_activity.
	params := cfg.ConnConfig.RuntimeParams
	params["application_name"] = "locks:" + params["application_name"]
	// A lock's transaction sits idle while the work it guards runs. A
	// server that ends idle transactions would end the lock with it.
	cfg.ConnConfig.RuntimeParams["idle_in_transaction_session_timeout"] = "0"
	// A wait the caller gives up on is cancelled on the server, so the
	// server does not keep a place in the key's queue for nobody.
	cfg.ConnConfig.BuildContextWatcherHandler = func(c *pgconn.PgConn) ctxwatch.Handler {
		return &pgconn.CancelRequestContextWatcherHandler{Conn: c, DeadlineDelay: releaseIn}
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("locks: %w", err)
	}
	return &Postgres{local: NewMemory(), pool: pool}, nil
}

// Close closes the pool, waiting a short while for locks still held to be
// given back. Past that it returns, and what is still held is freed when
// the process ends its connections.
func (p *Postgres) Close() {
	done := make(chan struct{})
	go func() {
		p.pool.Close()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(releaseIn):
	}
}

// Lock implements Locker.
func (p *Postgres) Lock(ctx context.Context, key Key, mode Mode) (context.Context, func(), error) {
	up := heldIn(ctx, p)
	if ok, err := up.covers(key, mode); ok || err != nil {
		return ctx, noop, err
	}
	release, err := p.local.take(ctx, key, mode)
	if err != nil {
		return ctx, nil, err
	}
	t := up.open()
	if t != nil && t.join() {
		err = t.until(ctx, key, mode)
	} else {
		t, err = p.begin(ctx, key, mode)
	}
	if err != nil {
		if t != nil {
			t.leave()
		}
		release()
		if cerr := ctx.Err(); cerr != nil {
			// The server says the wait was cancelled; the caller's reason
			// is the context's.
			err = cerr
		}
		return ctx, nil, fmt.Errorf("locks: %s %s: %w", key.Namespace, mode, err)
	}
	ctx, h := with(ctx, p, up, key, mode, t)
	var once sync.Once
	return ctx, func() {
		once.Do(func() {
			h.gone.Store(true)
			t.leave()
			release()
		})
	}, nil
}

// begin opens a transaction and waits for key in it.
func (p *Postgres) begin(ctx context.Context, key Key, mode Mode) (*txn, error) {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, lockSQL(mode, false), dbKey(key)); err != nil {
		bye, cancel := context.WithTimeout(context.Background(), releaseIn)
		defer cancel()
		_ = tx.Rollback(bye)
		return nil, err
	}
	return &txn{tx: tx, refs: 1}, nil
}

// lockSQL takes a key's lock in mode: waiting for it, or trying once and
// saying whether it was taken. The key is hashed with the schema, so two
// deployments in two schemas of one database hold different locks.
func lockSQL(mode Mode, try bool) string {
	fn := "pg_advisory_xact_lock"
	if try {
		fn = "pg_try_advisory_xact_lock"
	}
	if mode == Shared {
		fn += "_shared"
	}
	return "SELECT " + fn + "(hashtextextended(current_schema() || ':' || $1, 0))"
}

// dbKey is a key as one text value: each part with its length, so no two
// keys make the same text. The namespace keeps these locks apart from
// every other advisory lock on the database.
func dbKey(k Key) string {
	var b strings.Builder
	b.WriteString("humagen.locks")
	for _, part := range []string{k.Namespace, k.Tenant, k.ID} {
		b.WriteByte('/')
		b.WriteString(strconv.Itoa(len(part)))
		b.WriteByte(':')
		b.WriteString(part)
	}
	return b.String()
}

// txn is one transaction that holds locks: the first one taken in it and
// those nested under it. It ends when the last of them is given back.
type txn struct {
	mu   sync.Mutex
	tx   pgx.Tx
	refs int
	done bool
	// broken is set when a statement failed, after which nothing more can
	// be taken in the transaction; what it holds stays held until it ends.
	broken bool
}

// join counts one more lock in t, unless t has ended or cannot take more.
func (t *txn) join() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.done || t.broken {
		return false
	}
	t.refs++
	return true
}

// leave counts one lock out of t, and ends t with the last one.
func (t *txn) leave() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.refs--
	if t.refs > 0 || t.done {
		return
	}
	t.done = true
	bye, cancel := context.WithTimeout(context.Background(), releaseIn)
	defer cancel()
	// A rollback that fails leaves the connection out of the pool, closed,
	// which ends the session and every lock in it.
	_ = t.tx.Rollback(bye)
}

// until tries key in t until it is taken or ctx ends.
func (t *txn) until(ctx context.Context, key Key, mode Mode) error {
	wait := firstTry
	for {
		ok, err := t.try(key, mode)
		if err != nil || ok {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait/2 + rand.N(wait)):
		}
		wait = min(2*wait, lastTry)
	}
}

// try asks for key in t once. The statement runs on its own deadline, not
// the caller's: cancelling it would fail the transaction for every lock in
// it.
func (t *txn) try(key Key, mode Mode) (bool, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.broken {
		return false, errors.New("the transaction failed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), tryFor)
	defer cancel()
	var ok bool
	if err := t.tx.QueryRow(ctx, lockSQL(mode, true), dbKey(key)).Scan(&ok); err != nil {
		t.broken = true
		return false, err
	}
	return ok, nil
}
