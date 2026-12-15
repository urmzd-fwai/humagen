package leader

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/urmzd/humagen/pkg/state/statetest"
)

const tick = 100 * time.Millisecond

// candidate is one process campaigning: whether it leads now, and how many
// terms it has begun.
type candidate struct {
	leading atomic.Bool
	terms   atomic.Int32
	stop    context.CancelFunc
	done    chan struct{}
}

func campaign(t *testing.T, e Elector, together *atomic.Int32, most *atomic.Int32) *candidate {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	c := &candidate{stop: cancel, done: make(chan struct{})}
	go func() {
		defer close(c.done)
		_ = e.Campaign(ctx, func(ctx context.Context) {
			c.terms.Add(1)
			c.leading.Store(true)
			if n := together.Add(1); n > most.Load() {
				most.Store(n)
			}
			<-ctx.Done()
			together.Add(-1)
			c.leading.Store(false)
		})
	}()
	t.Cleanup(func() { cancel(); <-c.done })
	return c
}

func elector(t *testing.T, pool *pgxpool.Pool) *Postgres {
	t.Helper()
	e, err := NewPostgres(pool.Config().ConnConfig, WithInterval(tick))
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestAlwaysLeadsAtOnce(t *testing.T) {
	var together, most atomic.Int32
	c := campaign(t, Always{}, &together, &most)
	eventually(t, "the only process to lead", c.leading.Load)
	c.stop()
	<-c.done
	if c.leading.Load() {
		t.Fatal("still leading after the campaign ended")
	}
}

// Two processes on one database: exactly one leads, never both.
func TestOneLeaderOnOneDatabase(t *testing.T) {
	pool := statetest.Pool(t)
	var together, most atomic.Int32
	a := campaign(t, elector(t, pool), &together, &most)
	b := campaign(t, elector(t, pool), &together, &most)
	eventually(t, "a leader", func() bool { return a.leading.Load() || b.leading.Load() })
	time.Sleep(10 * tick)
	if a.leading.Load() == b.leading.Load() {
		t.Fatalf("leading: a=%v b=%v, want exactly one", a.leading.Load(), b.leading.Load())
	}
	if most.Load() != 1 {
		t.Fatalf("%d processes led at once", most.Load())
	}
}

// Another schema is another deployment, with its own leader.
func TestASchemaElectsItsOwnLeader(t *testing.T) {
	var together, most atomic.Int32
	a := campaign(t, elector(t, statetest.Pool(t)), &together, &most)
	b := campaign(t, elector(t, statetest.Pool(t)), &together, &most)
	eventually(t, "both deployments to lead", func() bool { return a.leading.Load() && b.leading.Load() })
}

// The leader stops cleanly: it lets the lock go, and the other takes over.
func TestALeaderThatStopsHandsOver(t *testing.T) {
	pool := statetest.Pool(t)
	var together, most atomic.Int32
	a := campaign(t, elector(t, pool), &together, &most)
	eventually(t, "a to lead", a.leading.Load)
	b := campaign(t, elector(t, pool), &together, &most)
	a.stop()
	<-a.done
	eventually(t, "b to take over", b.leading.Load)
	if most.Load() != 1 {
		t.Fatalf("%d processes led at once", most.Load())
	}
}

// The leader's connection is killed under it: its term ends, and a new term
// begins on whichever process wins the lock next, never beside the old one.
func TestFailoverWhenTheLeadersConnectionCloses(t *testing.T) {
	pool := statetest.Pool(t)
	var together, most atomic.Int32
	a := campaign(t, elector(t, pool), &together, &most)
	eventually(t, "a to lead", a.leading.Load)
	b := campaign(t, elector(t, pool), &together, &most)
	time.Sleep(5 * tick)
	if b.leading.Load() {
		t.Fatal("b leads while a holds the lock")
	}

	var killed int
	if err := pool.QueryRow(t.Context(), `
		SELECT count(pg_terminate_backend(pid)) FROM pg_locks
		WHERE locktype = 'advisory' AND classid = $1::oid AND objid = hashtext(current_schema())::oid AND granted`,
		int64(LockClass)).Scan(&killed); err != nil || killed != 1 {
		t.Fatalf("terminate the leader's session: killed %d, %v", killed, err)
	}
	eventually(t, "a's term to end", func() bool { return !a.leading.Load() || a.terms.Load() > 1 })
	// Either may win the free lock, a campaigning again or b; what holds is
	// that a new term begins and never beside another.
	eventually(t, "a new term", func() bool { return a.terms.Load()+b.terms.Load() >= 2 && (a.leading.Load() || b.leading.Load()) })
	if most.Load() != 1 {
		t.Fatalf("%d processes led at once", most.Load())
	}
}

// A term that returns gives leadership up, and the campaign goes on.
func TestATermThatReturnsCampaignsAgain(t *testing.T) {
	pool := statetest.Pool(t)
	e := elector(t, pool)
	var mu sync.Mutex
	terms := 0
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = e.Campaign(ctx, func(context.Context) {
			mu.Lock()
			terms++
			mu.Unlock()
		})
	}()
	eventually(t, "a second term", func() bool { mu.Lock(); defer mu.Unlock(); return terms >= 2 })
	cancel()
	<-done
}

func keyed(t *testing.T, pool *pgxpool.Pool, key string, opts ...Option) *Postgres {
	t.Helper()
	e, err := NewPostgres(pool.Config().ConnConfig, append([]Option{WithInterval(tick), WithKey(key)}, opts...)...)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// A lease on a key is held by one process at a time, is taken over when
// its holder stops, and is apart from the deployment's leader.
func TestALeaseIsHeldOnceAndTakenOver(t *testing.T) {
	pool := statetest.Pool(t)
	var together, most, lt, lm atomic.Int32
	lead := campaign(t, elector(t, pool), &lt, &lm)
	a := campaign(t, keyed(t, pool, "slack-app:acme"), &together, &most)
	b := campaign(t, keyed(t, pool, "slack-app:acme"), &together, &most)
	eventually(t, "a holder", func() bool { return a.leading.Load() || b.leading.Load() })
	eventually(t, "the leader beside the lease", lead.leading.Load)
	time.Sleep(10 * tick)
	if most.Load() != 1 {
		t.Fatalf("%d processes held one lease at once", most.Load())
	}
	holder, other := a, b
	if b.leading.Load() {
		holder, other = b, a
	}
	holder.stop()
	<-holder.done
	eventually(t, "the other process to take the lease over", other.leading.Load)
	if most.Load() != 1 {
		t.Fatalf("%d processes held one lease at once", most.Load())
	}
}

// Two processes and two keys: a process that holds a lease waits longer
// for the next, so each process ends up holding one.
func TestLeasesSpreadAcrossProcesses(t *testing.T) {
	pool := statetest.Pool(t)
	type process struct{ held atomic.Int32 }
	var procs [2]process
	var cands [2][2]*candidate
	for i := range procs {
		delay := WithDelay(func() time.Duration { return time.Duration(procs[i].held.Load()) * 5 * tick })
		for k, key := range []string{"slack-app:acme", "slack-app:globex"} {
			// The first process starts first, so it would take both keys
			// without the delay.
			if i == 0 && k == 1 {
				eventually(t, "the first process to hold its first lease", func() bool { return procs[0].held.Load() >= 1 })
			}
			e := keyed(t, pool, key, delay)
			ctx, cancel := context.WithCancel(t.Context())
			c := &candidate{stop: cancel, done: make(chan struct{})}
			go func() {
				defer close(c.done)
				_ = e.Campaign(ctx, func(ctx context.Context) {
					procs[i].held.Add(1)
					c.leading.Store(true)
					<-ctx.Done()
					c.leading.Store(false)
					procs[i].held.Add(-1)
				})
			}()
			t.Cleanup(func() { cancel(); <-c.done })
			cands[i][k] = c
		}
	}
	eventually(t, "both keys held", func() bool {
		return (cands[0][0].leading.Load() || cands[1][0].leading.Load()) && (cands[0][1].leading.Load() || cands[1][1].leading.Load())
	})
	if procs[0].held.Load() != 1 || procs[1].held.Load() != 1 {
		t.Fatalf("held: %d and %d, want one each", procs[0].held.Load(), procs[1].held.Load())
	}
}

// session is one process's Session on the pool's database, with the number
// of connections it has opened.
func session(t *testing.T, pool *pgxpool.Pool) (*Session, *atomic.Int32) {
	t.Helper()
	s, err := NewSession(pool.Config().ConnConfig)
	if err != nil {
		t.Fatal(err)
	}
	var opened atomic.Int32
	connect := s.connect
	s.connect = func(ctx context.Context) (*pgx.Conn, error) {
		opened.Add(1)
		return connect(ctx)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, &opened
}

// holders are the backends that hold an elector's lock in the pool's
// schema: the leader's or a lease's.
func holders(t *testing.T, pool *pgxpool.Pool) []int32 {
	t.Helper()
	rows, err := pool.Query(t.Context(), `
		SELECT DISTINCT pid FROM pg_locks
		WHERE locktype = 'advisory' AND granted AND classid IN ($1::oid, $2::oid)
		  AND database = (SELECT oid FROM pg_database WHERE datname = current_database())`,
		int64(LockClass), int64(KeyClass))
	if err != nil {
		t.Fatal(err)
	}
	pids, err := pgx.CollectRows(rows, pgx.RowTo[int32])
	if err != nil {
		t.Fatal(err)
	}
	return pids
}

// One process holds the leadership and its leases on one connection.
func TestOneSessionHoldsTheLeaderAndEveryLease(t *testing.T) {
	pool := statetest.Pool(t)
	s, opened := session(t, pool)
	var lt, lm, at, am, bt, bm atomic.Int32
	lead := campaign(t, s.Elector(WithInterval(tick)), &lt, &lm)
	a := campaign(t, s.Elector(WithInterval(tick), WithKey("slack-app:acme")), &at, &am)
	b := campaign(t, s.Elector(WithInterval(tick), WithKey("slack-app:globex")), &bt, &bm)
	eventually(t, "the leadership and both leases", func() bool {
		return lead.leading.Load() && a.leading.Load() && b.leading.Load()
	})
	if pids := holders(t, pool); len(pids) != 1 {
		t.Fatalf("the locks are held by %d backends, want 1: %v", len(pids), pids)
	}
	if n := opened.Load(); n != 1 {
		t.Fatalf("the process opened %d connections, want 1", n)
	}
}

// A follower asks for the lock every interval on the one connection its
// process keeps, rather than on a new one each time.
func TestAFollowerAsksOnOneConnection(t *testing.T) {
	pool := statetest.Pool(t)
	var together, most atomic.Int32
	a := campaign(t, elector(t, pool), &together, &most)
	eventually(t, "a to lead", a.leading.Load)
	s, opened := session(t, pool)
	b := campaign(t, s.Elector(WithInterval(tick)), &together, &most)
	var kt, km atomic.Int32
	campaign(t, s.Elector(WithInterval(tick), WithKey("slack-app:acme")), &kt, &km)
	time.Sleep(15 * tick)
	if b.leading.Load() {
		t.Fatal("b leads while a holds the lock")
	}
	if n := opened.Load(); n != 1 {
		t.Fatalf("the follower opened %d connections in 15 intervals, want 1", n)
	}
}

// Two electors of one process on one key: a session lock is granted again
// on the connection that holds it, so the session refuses the second.
func TestOneProcessHoldsAKeyOnce(t *testing.T) {
	pool := statetest.Pool(t)
	s, _ := session(t, pool)
	var together, most atomic.Int32
	a := campaign(t, s.Elector(WithInterval(tick), WithKey("slack-app:acme")), &together, &most)
	b := campaign(t, s.Elector(WithInterval(tick), WithKey("slack-app:acme")), &together, &most)
	eventually(t, "a holder", func() bool { return a.leading.Load() || b.leading.Load() })
	time.Sleep(10 * tick)
	if most.Load() != 1 {
		t.Fatalf("%d electors of one process held one key at once", most.Load())
	}
	holder, other := a, b
	if b.leading.Load() {
		holder, other = b, a
	}
	holder.stop()
	<-holder.done
	eventually(t, "the other elector to take the key over", other.leading.Load)
	if most.Load() != 1 {
		t.Fatalf("%d electors of one process held one key at once", most.Load())
	}
}

// The session's connection is killed: every term on it ends, the session
// opens a new connection, and each lock is held again, never twice at once.
func TestLosingTheSessionEndsEveryTermOnIt(t *testing.T) {
	pool := statetest.Pool(t)
	s, opened := session(t, pool)
	var lt, lm, kt, km atomic.Int32
	lead := campaign(t, s.Elector(WithInterval(tick)), &lt, &lm)
	lease := campaign(t, s.Elector(WithInterval(tick), WithKey("slack-app:acme")), &kt, &km)
	eventually(t, "both to lead", func() bool { return lead.leading.Load() && lease.leading.Load() })
	pids := holders(t, pool)
	if len(pids) != 1 {
		t.Fatalf("the locks are held by %d backends, want 1", len(pids))
	}
	if _, err := pool.Exec(t.Context(), `SELECT pg_terminate_backend($1)`, pids[0]); err != nil {
		t.Fatal(err)
	}
	eventually(t, "both terms to end and start again", func() bool {
		return lead.terms.Load() >= 2 && lease.terms.Load() >= 2 && lead.leading.Load() && lease.leading.Load()
	})
	if lm.Load() != 1 || km.Load() != 1 {
		t.Fatalf("a lock was led twice at once: leader %d, lease %d", lm.Load(), km.Load())
	}
	if n := opened.Load(); n != 2 {
		t.Fatalf("the process opened %d connections, want 2", n)
	}
	if pids := holders(t, pool); len(pids) != 1 {
		t.Fatalf("after the loss the locks are held by %d backends, want 1", len(pids))
	}
}

// A closed session ends its terms, holds no connection and asks for
// nothing more; another process takes over.
func TestAClosedSessionEndsItsTerms(t *testing.T) {
	pool := statetest.Pool(t)
	s, _ := session(t, pool)
	var together, most atomic.Int32
	a := campaign(t, s.Elector(WithInterval(tick)), &together, &most)
	eventually(t, "a to lead", a.leading.Load)
	b := campaign(t, elector(t, pool), &together, &most)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	eventually(t, "a's term to end", func() bool { return !a.leading.Load() })
	eventually(t, "b to take over", b.leading.Load)
	time.Sleep(5 * tick)
	if s.connected() {
		t.Fatal("a closed session opened a connection")
	}
	if most.Load() != 1 {
		t.Fatalf("%d processes led at once", most.Load())
	}
}
