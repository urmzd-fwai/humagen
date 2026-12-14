package runschema

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/urmzd/humagen-sdk/durable/adapters/postgres/pgledger"
)

// Ledger is durable's Postgres ledger on the tables Open migrates, with the
// one thing durable leaves to whoever owns the tables: dropping runs that
// ended long ago (RetainEnded). Every method of pgledger.Ledger is its own.
type Ledger struct {
	*pgledger.Ledger
	pool *pgxpool.Pool
}

// retainSQL drops at most $2 runs that ended before $1, oldest first, with
// their records (the foreign key cascades) and their queue rows, in one
// statement. A run is dropped only when all of these hold:
//
//   - The ledger says it ended (succeeded or failed). durable never runs an
//     ended run again: a claim of one loads it, sees it ended and settles,
//     and Complete is first-terminal-wins. So nothing that held a claim of
//     it can act on it, and its queue row's attempt, the fence, guards
//     nothing any more.
//   - It was accepted before $1 and, when the ledger recorded when it ended,
//     ended before $1 too: a run parked for months that ended yesterday is
//     kept for the whole retention after its end.
//   - The queue holds it as settled, or not at all. A row still ready or
//     leased is work a worker will claim, load, and settle: it stays until
//     the worker settles it, and a later pass drops it.
//   - No pending run names it as its parent, and it names no pending run as
//     its parent. A parked parent that resumes reads its children's ledger
//     rows to roll their usage up, and a child that resumes writes its
//     answer into its parent's records. Both stay while either is pending.
//
// SKIP LOCKED leaves a row another transaction holds (an Accept, a Complete,
// a Record) to a later pass rather than wait on it.
const retainSQL = `
WITH pending AS (
	SELECT run_id, envelope->>'ParentRunID' AS parent
	FROM ` + RunsTable + `
	WHERE status = 'pending'
), doomed AS (
	SELECT r.run_id
	FROM ` + RunsTable + ` r
	WHERE r.status IN ('succeeded', 'failed')
		AND r.created_at < $1
		AND COALESCE(NULLIF(r.envelope->>'CompletedAt', '0001-01-01T00:00:00Z')::timestamptz, r.created_at) < $1
		AND NOT EXISTS (
			SELECT 1 FROM ` + QueueTable + ` q
			WHERE q.run_id = r.run_id AND (q.ready_at IS NOT NULL OR q.lease_until IS NOT NULL))
		AND NOT EXISTS (SELECT 1 FROM pending p WHERE p.parent = r.run_id)
		AND NOT EXISTS (SELECT 1 FROM pending p WHERE p.run_id = r.envelope->>'ParentRunID')
	ORDER BY r.status, r.created_at, r.run_id
	LIMIT $2
	FOR UPDATE OF r SKIP LOCKED
), queue AS (
	DELETE FROM ` + QueueTable + ` q USING doomed d
	WHERE q.run_id = d.run_id AND q.ready_at IS NULL AND q.lease_until IS NULL
)
DELETE FROM ` + RunsTable + ` r USING doomed d WHERE r.run_id = d.run_id`

// RetainEnded drops at most limit runs that ended before before, with their
// records and queue rows, and returns how many it dropped. A run it keeps
// whatever its age is one the ledger or the queue still needs (retainSQL):
// a pending run, a run the queue still holds as ready or leased, and a run
// a pending run is the parent or a child of.
//
// A run's id is its submit idempotency key, so a run accepted again with the
// id of one dropped here runs again: a trigger redelivered after the
// retention, such as a dead event an admin replays, starts a new run where
// it once joined the old one.
func (l *Ledger) RetainEnded(ctx context.Context, before time.Time, limit int) (int, error) {
	if l == nil || l.pool == nil {
		return 0, ErrNoPool
	}
	if limit <= 0 {
		return 0, nil
	}
	tag, err := l.pool.Exec(ctx, retainSQL, before.UTC(), limit)
	if err != nil {
		return 0, fmt.Errorf("runschema: drop runs that ended before %s: %w", before.UTC().Format(time.RFC3339), err)
	}
	return int(tag.RowsAffected()), nil
}
