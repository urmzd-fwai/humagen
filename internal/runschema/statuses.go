package runschema

import (
	"context"
	"fmt"
	"slices"

	"github.com/urmzd/humagen-sdk/durable/run"
)

// MaxStatuses is the most runs one statement of RunStatuses asks about.
const MaxStatuses = 1000

// RunStatuses returns the status of each of ids that the ledger holds, in
// one statement for every MaxStatuses ids. A run the ledger does not hold is
// left out. It reads no envelope: whoever wants a run's result reads that
// run alone.
func (l *Ledger) RunStatuses(ctx context.Context, ids []string) (map[string]run.RunStatus, error) {
	if l == nil || l.pool == nil {
		return nil, ErrNoPool
	}
	out := make(map[string]run.RunStatus, len(ids))
	for chunk := range slices.Chunk(ids, MaxStatuses) {
		rows, err := l.pool.Query(ctx, `SELECT run_id, status FROM `+RunsTable+` WHERE run_id = ANY($1::text[])`, chunk)
		if err != nil {
			return nil, fmt.Errorf("runschema: run statuses: %w", err)
		}
		for rows.Next() {
			var id, status string
			if err := rows.Scan(&id, &status); err != nil {
				rows.Close()
				return nil, fmt.Errorf("runschema: run statuses: %w", err)
			}
			out[id] = run.RunStatus(status)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, fmt.Errorf("runschema: run statuses: %w", err)
		}
	}
	return out, nil
}
