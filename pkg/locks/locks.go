// Package locks holds a lock on one record, such as a thread, a run or an
// alert, for as long as a check and the write it allows take, in every
// process that shares the lock's backend: Memory holds it in one process,
// Postgres in every process on one database.
//
// A lock is named by a Key: a namespace, a tenant and a record. Keys that
// differ in any part are different locks, so a lock never holds a whole
// workspace, and holders of different records never wait on each other.
//
// A lock is taken in a mode. Exclusive is held by one holder at a time.
// Shared is held by any number of holders while nobody holds it Exclusive.
//
// Lock returns a context that carries the lock. Taking the same key again
// with that context, or one made from it, takes nothing and gives back
// nothing: a holder that calls code which takes the same lock does not wait
// on itself. Taking a key the context holds Shared as Exclusive is refused
// with ErrUpgrade, since two holders upgrading would wait on each other.
//
// A caller that takes several locks takes them in one order everywhere, so
// two holders never wait on each other. The order is the caller's to keep
// and document.
package locks

import (
	"context"
	"errors"
	"sync/atomic"
)

// Mode is how a lock is held.
type Mode uint8

const (
	// Exclusive is held by one holder at a time.
	Exclusive Mode = iota
	// Shared is held by any number of holders while nobody holds the key
	// Exclusive.
	Shared
)

func (m Mode) String() string {
	if m == Shared {
		return "shared"
	}
	return "exclusive"
}

// Key names one lock: what kind of record (Namespace), whose (Tenant) and
// which (ID).
type Key struct {
	Namespace string
	Tenant    string
	ID        string
}

// Locker takes locks.
type Locker interface {
	// Lock waits until key is held in mode, or ctx ends. It returns a
	// context that carries the lock, and the function that gives it back,
	// which may be called more than once. Errors are ctx's, ErrUpgrade, or
	// the backend's.
	Lock(ctx context.Context, key Key, mode Mode) (context.Context, func(), error)
}

// ErrUpgrade reports a lock taken Exclusive by a holder that holds it
// Shared.
var ErrUpgrade = errors.New("locks: a shared lock cannot be taken as exclusive by its holder")

// held is one lock a context carries, and the ones it was taken under.
type held struct {
	key  Key
	mode Mode
	// txn is the Postgres transaction the lock is held in; nil in memory.
	txn *txn
	// gone is set when the lock is given back, so a context that outlives
	// its lock does not claim it.
	gone atomic.Bool
	up   *held
}

// heldKey is the context key of what one locker's holders hold.
type heldKey struct{ locker any }

func heldIn(ctx context.Context, locker any) *held {
	h, _ := ctx.Value(heldKey{locker}).(*held)
	return h
}

// covers reports whether the chain holds key in a mode that serves mode.
func (h *held) covers(key Key, mode Mode) (bool, error) {
	for ; h != nil; h = h.up {
		if h.key != key || h.gone.Load() {
			continue
		}
		if h.mode == Exclusive || mode == Shared {
			return true, nil
		}
		return false, ErrUpgrade
	}
	return false, nil
}

// open is the nearest transaction in the chain that may still be joined.
func (h *held) open() *txn {
	for ; h != nil; h = h.up {
		if h.txn != nil && !h.gone.Load() {
			return h.txn
		}
	}
	return nil
}

// with returns ctx carrying one more lock, and the record of it.
func with(ctx context.Context, locker any, up *held, key Key, mode Mode, t *txn) (context.Context, *held) {
	h := &held{key: key, mode: mode, txn: t, up: up}
	return context.WithValue(ctx, heldKey{locker}, h), h
}

func noop() {}
