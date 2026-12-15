package locks_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/urmzd/humagen/pkg/locks"
	"github.com/urmzd/humagen/pkg/state/statetest"
)

// processes runs fn once per backend with two lockers that stand for two
// processes: on Memory, one locker twice; on Postgres, two lockers, each on
// its own pool, on one schema.
func processes(t *testing.T, fn func(t *testing.T, a, b locks.Locker)) {
	t.Helper()
	t.Run("memory", func(t *testing.T) {
		m := locks.NewMemory()
		fn(t, m, m)
	})
	t.Run("postgres", func(t *testing.T) {
		var ls [2]locks.Locker
		for i, pool := range statetest.Pools(t, 2) {
			l, err := locks.OpenPostgres(t.Context(), pool)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(l.Close)
			ls[i] = l
		}
		fn(t, ls[0], ls[1])
	})
}

var thread = locks.Key{Namespace: "thread", Tenant: "acme", ID: "t1"}

// waits reports whether taking key in mode waits past a short while: it
// gives up after it, and gives the lock back if it got it.
func waits(t *testing.T, l locks.Locker, key locks.Key, mode locks.Mode) bool {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 150*time.Millisecond)
	defer cancel()
	_, unlock, err := l.Lock(ctx, key, mode)
	if err == nil {
		unlock()
		return false
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("lock %v: %v, want it held or a deadline", key, err)
	}
	return true
}

func lock(t *testing.T, ctx context.Context, l locks.Locker, key locks.Key, mode locks.Mode) (context.Context, func()) {
	t.Helper()
	ctx, unlock, err := l.Lock(ctx, key, mode)
	if err != nil {
		t.Fatal(err)
	}
	return ctx, unlock
}

func TestExclusiveHoldsOutEveryOtherHolder(t *testing.T) {
	processes(t, func(t *testing.T, a, b locks.Locker) {
		_, unlock := lock(t, t.Context(), a, thread, locks.Exclusive)
		defer unlock()
		if !waits(t, b, thread, locks.Exclusive) {
			t.Fatal("a second exclusive holder got the lock")
		}
		if !waits(t, b, thread, locks.Shared) {
			t.Fatal("a shared holder got a lock held exclusive")
		}
		unlock()
		unlock() // twice is once
		if waits(t, b, thread, locks.Exclusive) {
			t.Fatal("the lock was not given back")
		}
	})
}

func TestSharedHoldersShareAndHoldOutExclusive(t *testing.T) {
	processes(t, func(t *testing.T, a, b locks.Locker) {
		_, one := lock(t, t.Context(), a, thread, locks.Shared)
		defer one()
		_, two := lock(t, t.Context(), b, thread, locks.Shared)
		defer two()
		if !waits(t, b, thread, locks.Exclusive) {
			t.Fatal("an exclusive holder got a lock held shared")
		}
		one()
		if !waits(t, a, thread, locks.Exclusive) {
			t.Fatal("an exclusive holder got a lock one shared holder still holds")
		}
		two()
		if waits(t, a, thread, locks.Exclusive) {
			t.Fatal("the shared holders did not give the lock back")
		}
	})
}

func TestKeysAreApart(t *testing.T) {
	processes(t, func(t *testing.T, a, b locks.Locker) {
		_, unlock := lock(t, t.Context(), a, thread, locks.Exclusive)
		defer unlock()
		for _, other := range []locks.Key{
			{Namespace: "thread", Tenant: "acme", ID: "t2"},
			{Namespace: "thread", Tenant: "globex", ID: "t1"},
			{Namespace: "run", Tenant: "acme", ID: "t1"},
			// The parts are kept apart, not joined: "acme"+"t1" is not
			// "acmet"+"1".
			{Namespace: "thread", Tenant: "acmet", ID: "1"},
		} {
			if waits(t, b, other, locks.Exclusive) {
				t.Fatalf("%+v waited on %+v", other, thread)
			}
		}
	})
}

// A holder that takes its own lock again does not wait on itself, and the
// inner give-back leaves the lock held.
func TestAHolderTakesItsOwnLockAgain(t *testing.T) {
	processes(t, func(t *testing.T, a, b locks.Locker) {
		ctx, unlock := lock(t, t.Context(), a, thread, locks.Exclusive)
		defer unlock()
		for _, mode := range []locks.Mode{locks.Exclusive, locks.Shared} {
			done := make(chan error, 1)
			go func() {
				_, inner, err := a.Lock(ctx, thread, mode)
				if err == nil {
					inner()
				}
				done <- err
			}()
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(5 * time.Second):
				t.Fatalf("a holder waited on its own %s lock", mode)
			}
		}
		if !waits(t, b, thread, locks.Exclusive) {
			t.Fatal("giving back the inner lock gave back the outer one")
		}
		unlock()
		// The context outlives its lock: it no longer claims it.
		_, again := lock(t, ctx, a, thread, locks.Exclusive)
		defer again()
		if !waits(t, b, thread, locks.Exclusive) {
			t.Fatal("a context whose lock was given back took nothing")
		}
		again()
	})
}

func TestASharedHolderCannotUpgrade(t *testing.T) {
	processes(t, func(t *testing.T, a, _ locks.Locker) {
		ctx, unlock := lock(t, t.Context(), a, thread, locks.Shared)
		defer unlock()
		if _, _, err := a.Lock(ctx, thread, locks.Exclusive); !errors.Is(err, locks.ErrUpgrade) {
			t.Fatalf("upgrade: %v, want ErrUpgrade", err)
		}
	})
}

// A waiter that gives up holds nothing, and waiters behind it go ahead.
func TestAWaiterThatGivesUpHoldsNothing(t *testing.T) {
	processes(t, func(t *testing.T, a, b locks.Locker) {
		_, unlock := lock(t, t.Context(), a, thread, locks.Shared)
		defer unlock()
		if !waits(t, b, thread, locks.Exclusive) {
			t.Fatal("exclusive got a shared lock")
		}
		// The exclusive waiter is gone, so a shared holder is not held
		// behind it.
		if waits(t, b, thread, locks.Shared) {
			t.Fatal("a shared holder waited behind a waiter that gave up")
		}
		unlock()
		if waits(t, b, thread, locks.Exclusive) {
			t.Fatal("the lock was held after everyone gave it back")
		}
	})
}

// Of many holders across two processes, one at a time is inside.
func TestOneHolderAtATime(t *testing.T) {
	processes(t, func(t *testing.T, a, b locks.Locker) {
		var inside, most atomic.Int32
		var wg sync.WaitGroup
		for i := range 16 {
			l := a
			if i%2 == 1 {
				l = b
			}
			wg.Go(func() {
				for range 5 {
					_, unlock, err := l.Lock(t.Context(), thread, locks.Exclusive)
					if err != nil {
						t.Error(err)
						return
					}
					n := inside.Add(1)
					for {
						m := most.Load()
						if n <= m || most.CompareAndSwap(m, n) {
							break
						}
					}
					time.Sleep(time.Millisecond)
					inside.Add(-1)
					unlock()
				}
			})
		}
		wg.Wait()
		if most.Load() != 1 {
			t.Fatalf("%d holders were inside at once", most.Load())
		}
	})
}

// A lock nested under another needs no connection of its own: holders that
// nest do not use up the pool, however many there are.
func TestNestedLocksNeedNoConnectionOfTheirOwn(t *testing.T) {
	l, err := locks.OpenPostgres(t.Context(), statetest.Pool(t))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	// More holders than the pool has connections (at least four, and the
	// test pool's eight), each nesting a second lock under its first.
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range 32 {
		wg.Go(func() {
			<-start
			outer := locks.Key{Namespace: "thread", Tenant: "acme", ID: string(rune('a' + i))}
			inner := locks.Key{Namespace: "run", Tenant: "acme", ID: string(rune('a' + i))}
			octx, unlockOuter, err := l.Lock(ctx, outer, locks.Shared)
			if err != nil {
				t.Error(err)
				return
			}
			defer unlockOuter()
			time.Sleep(20 * time.Millisecond)
			_, unlockInner, err := l.Lock(octx, inner, locks.Exclusive)
			if err != nil {
				t.Error(err)
				return
			}
			unlockInner()
		})
	}
	close(start)
	wg.Wait()
}

// A nested lock is held in the database until the outermost lock of its
// transaction is given back, and in this process only until its own.
func TestNestedLockHeldUntilItsTransactionEnds(t *testing.T) {
	var ls [2]*locks.Postgres
	for i, pool := range statetest.Pools(t, 2) {
		l, err := locks.OpenPostgres(t.Context(), pool)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(l.Close)
		ls[i] = l
	}
	a, b := ls[0], ls[1]
	run := locks.Key{Namespace: "run", Tenant: "acme", ID: "r1"}
	ctx, unlockOuter := lock(t, t.Context(), a, thread, locks.Shared)
	defer unlockOuter()
	_, unlockInner := lock(t, ctx, a, run, locks.Exclusive)
	unlockInner()
	// Outside the outer lock's context, this process waits on the
	// transaction as another process does.
	if !waits(t, a, run, locks.Exclusive) {
		t.Fatal("a holder outside the transaction took its nested key")
	}
	if !waits(t, b, run, locks.Exclusive) {
		t.Fatal("another process took a key whose transaction is still open")
	}
	unlockOuter()
	if waits(t, b, run, locks.Exclusive) {
		t.Fatal("the nested key was not given back with its transaction")
	}
}

// A process that dies frees its locks: the server ends its sessions, and
// with them the transactions that held them.
func TestAProcessThatDiesFreesItsLocks(t *testing.T) {
	pools := statetest.Pools(t, 2)
	var ls [2]*locks.Postgres
	for i, pool := range pools {
		l, err := locks.OpenPostgres(t.Context(), pool)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(l.Close)
		ls[i] = l
	}
	a, b := ls[0], ls[1]
	_, unlock := lock(t, t.Context(), a, thread, locks.Exclusive)
	defer unlock()
	if !waits(t, b, thread, locks.Exclusive) {
		t.Fatal("the lock was not held")
	}
	// The sessions holding the key end, as they do when their process dies
	// and its connections close.
	var ended int
	if err := pools[1].QueryRow(t.Context(), `SELECT count(pg_terminate_backend(l.pid)) FROM pg_locks l
		WHERE l.locktype = 'advisory' AND l.objsubid = 1 AND l.granted
		AND ((l.classid::bigint << 32) | l.objid::bigint) = hashtextextended(current_schema() || ':' || $1, 0)`,
		locks.DBKey(thread)).Scan(&ended); err != nil {
		t.Fatal(err)
	}
	if ended != 1 {
		t.Fatalf("%d sessions held the key, want 1", ended)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	_, again, err := b.Lock(ctx, thread, locks.Exclusive)
	if err != nil {
		t.Fatalf("the lock of a process that died: %v", err)
	}
	again()
}

// Two deployments in two schemas of one database hold different locks.
func TestSchemasAreApart(t *testing.T) {
	var ls [2]*locks.Postgres
	for i := range ls {
		l, err := locks.OpenPostgres(t.Context(), statetest.Pool(t))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(l.Close)
		ls[i] = l
	}
	_, unlock := lock(t, t.Context(), ls[0], thread, locks.Exclusive)
	defer unlock()
	if waits(t, ls[1], thread, locks.Exclusive) {
		t.Fatal("a deployment in another schema waited on this one's lock")
	}
}
