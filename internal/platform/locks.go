package platform

import (
	"context"
	"fmt"

	"github.com/urmzd/humagen/pkg/locks"
)

// The platform's locks (p.locks), by namespace, in the order they are
// taken: a holder of one takes only those listed after it, and the
// admission lock (p.admission, this process's) comes after all of them.
// Each is held on one record, never on a workspace, and on Postgres in
// every process on the database, so a check and the write it allows are
// one step whichever replica makes them.
const (
	// lockReview is an alert's review: its session is opened and started
	// once (ReviewAlert).
	lockReview = "review"
	// lockProjectFork is a project fork's destination: it is planned and
	// copied once (ForkProject).
	lockProjectFork = "project-fork"
	// lockCall is a run's calls and its stop: a call is judged on the
	// run's fan-out and budget as its earlier calls left them, and a stop
	// either finds a call's run or the call finds the stop (call,
	// requestStop).
	lockCall = "call"
	// lockThread is a thread's place. Moving it, sharing it, and changing
	// what admission reads of it hold it Exclusive; filing a run in it and
	// reading what a move would publish hold it Shared, so no run is filed
	// where a thread has just left (carryOut, invoke, share).
	lockThread = "thread"
	// lockRun is one run's admission: of two calls with one tag, one
	// starts the run and the other joins it (invoke).
	lockRun = "run"
	// lockAnswer is a run's answers: an answer and the surface it came
	// through are recorded before the run's resumed event settles its
	// question (answer, observeQuestion).
	lockAnswer = "answer"
	// lockPublish is a tenant's storage: a publication's limits are judged
	// with every publication before it counted (publishFrom).
	lockPublish = "publish"
)

// lock takes the platform lock on (namespace, tenant, id) in mode. The
// context it returns carries the lock, so code called with it takes the
// same lock again without waiting.
func (p *Platform) lock(ctx context.Context, namespace, tenant, id string, mode locks.Mode) (context.Context, func(), error) {
	ctx, unlock, err := p.locks.Lock(ctx, locks.Key{Namespace: namespace, Tenant: tenant, ID: id}, mode)
	if err != nil {
		return ctx, nil, fmt.Errorf("platform: %w", err)
	}
	return ctx, unlock, nil
}

// lockThreadFor holds a thread's place in mode (lockThread).
func (p *Platform) lockThreadFor(ctx context.Context, tenant, thread string, mode locks.Mode) (context.Context, func(), error) {
	return p.lock(ctx, lockThread, tenant, thread, mode)
}

// workspaceLock serializes a conversation's scratch directory on this
// host. Only reads and writes of that directory are made under it, never a
// copy to or from a sandbox instance or storage, so one conversation's slow
// copy holds up no other conversation and no other copy of its own.
func (p *Platform) workspaceLock(tenant, thread string) func() {
	return p.dirLock(p.sandboxDir(tenant, thread))
}

// dirLock serializes one directory on this host: a conversation's scratch
// directory (workspaceLock) or a session's own directory (openWorkdir).
// The directory is this host's, so the lock is this process's.
func (p *Platform) dirLock(dir string) func() {
	_, unlock, _ := p.workspaces.Lock(context.Background(), locks.Key{Namespace: "dir", ID: dir}, locks.Exclusive)
	return unlock
}
