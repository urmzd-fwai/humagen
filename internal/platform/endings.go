package platform

import (
	"context"
	"sync"

	"github.com/urmzd/humagen/pkg/runs"
)

// What a run's ending does after the fold.
//
// Folding a terminal event marks the run ended in the run index, and the
// same write keeps the run's completion record (pkg/runs/completion.go).
// The completion actions (delivering the answer, speaking on the surface,
// alerts, housekeeping and the rest, in hooks.go) are slow: each may call a
// surface or start a run. They do not run in the fold, which reads one
// part of a workspace's events in order: a slow ending would hold every
// event behind it. The fold hands the run to this process's endings, a
// bounded pool of workers, and goes on.
//
// The work is durable without the pool: the completion record stays until
// every action has succeeded, a worker holds it under a fenced lease while
// it acts (Runs.ClaimCompletion), and the reconciler on the leader claims
// any record no worker holds (reconcile). So a run handed to the pool of a
// process that stops is ended by another.
//
// When the pool is full, the caller runs the ending itself, as before the
// pool: memory stays bounded and nothing waits on a queue that cannot move.

// Bounds on a process's endings.
const (
	// endingWorkers is how many endings run at once in one process. They
	// mostly wait on a surface or a store, so many run side by side.
	endingWorkers = 32
	// endingQueue is how many runs wait for a worker before a caller runs
	// an ending itself.
	endingQueue = 1024
)

// endings is a process's pool of ending workers.
type endings struct {
	mu sync.Mutex
	// queue is nil until start and after the pool stopped: an ending is
	// then run by its caller.
	queue chan runs.Run
	// pending is the runs queued or ending in this process, by tenant and
	// id, so one reported twice is ended once here.
	pending map[endingKey]bool
}

type endingKey struct{ tenant, run string }

// start runs workers on ctx until it ends. complete is the ending itself.
// It returns a function that waits for the workers to stop.
func (e *endings) start(ctx context.Context, workers int, complete func(context.Context, runs.Run)) (wait func()) {
	queue := make(chan runs.Run, endingQueue)
	e.mu.Lock()
	e.queue, e.pending = queue, map[endingKey]bool{}
	e.mu.Unlock()
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for {
				select {
				case <-ctx.Done():
					return
				case run := <-queue:
					complete(ctx, run)
					e.done(run)
				}
			}
		})
	}
	go func() {
		<-ctx.Done()
		e.mu.Lock()
		e.queue, e.pending = nil, nil
		e.mu.Unlock()
	}()
	return wg.Wait
}

// add hands run to a worker. It reports false when the pool is not
// running or is full, and the caller then ends the run itself. A run
// already queued or ending in this process is not queued again, and add
// reports true for it.
func (e *endings) add(run runs.Run) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.queue == nil {
		return false
	}
	k := endingKey{run.Tenant, run.ID}
	if e.pending[k] {
		return true
	}
	select {
	case e.queue <- run:
		e.pending[k] = true
		return true
	default:
		return false
	}
}

// done forgets a run a worker finished with.
func (e *endings) done(run runs.Run) {
	e.mu.Lock()
	defer e.mu.Unlock()
	delete(e.pending, endingKey{run.Tenant, run.ID})
}
