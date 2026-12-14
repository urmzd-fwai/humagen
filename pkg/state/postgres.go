package state

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// table holds every namespace's records. Its name is the one every release
// has used, so an older binary on the same schema reads the same rows.
const table = "humagen_state"

// TableName is the table every namespace's records are kept in. A statement
// on it takes the namespace as its first argument.
const TableName = table

// schema is the one table every namespace shares. Values are bytes, not
// jsonb: a store writes JSON, but jsonb refuses a NUL in a string, and an
// event's text is whatever a model or a person wrote.
//
// The names are COLLATE "C" so that Load orders keys as bytes, as Memory does,
// and a store that pads a sequence number into its keys reads them back in
// the order it wrote them. The primary key is also the index a List pages:
// one namespace, one tenant, a range of keys.
//
// version was added after the table: a row an older release wrote is at
// version 1. An older release does not move it, so an older release must not
// run beside this one: stop it before starting this one.
const schema = `
CREATE TABLE IF NOT EXISTS ` + table + ` (
	namespace  text        COLLATE "C" NOT NULL,
	tenant     text        COLLATE "C" NOT NULL,
	key        text        COLLATE "C" NOT NULL,
	value      bytea       NOT NULL,
	updated_at timestamptz NOT NULL DEFAULT now(),
	PRIMARY KEY (namespace, tenant, key)
);
ALTER TABLE ` + table + ` ADD COLUMN IF NOT EXISTS version bigint NOT NULL DEFAULT 1;
` + textSchema

// textTable keeps the texts records keep beside them (Op.Text).
const textTable = "humagen_state_text"

// textSchema is the texts' table. Its key is the record's, and a write
// removes a text with its record. words is a tsvector of the words as the
// caller broke them out, made with array_to_tsvector, which keeps each as it
// is given: Postgres's parser and dictionaries never see the text, so a
// search finds what the caller's own rule finds. The GIN index answers
// which texts hold every word of a search; the second index pages one
// tenant's texts newest first, which a search of a common word may walk
// instead.
const textSchema = `
CREATE TABLE IF NOT EXISTS ` + textTable + ` (
	namespace text        COLLATE "C" NOT NULL,
	tenant    text        COLLATE "C" NOT NULL,
	key       text        COLLATE "C" NOT NULL,
	at        timestamptz NOT NULL,
	words     tsvector    NOT NULL,
	PRIMARY KEY (namespace, tenant, key)
);
CREATE INDEX IF NOT EXISTS ` + textTable + `_words ON ` + textTable + ` USING gin (words);
CREATE INDEX IF NOT EXISTS ` + textTable + `_at ON ` + textTable + ` (namespace, tenant, at DESC, key);
`

// lockClass is the first half of the advisory lock a migration takes, so two
// processes starting at once create the table once. It is the value every
// release has used, for the lock older releases also held for as long as
// they ran.
const lockClass = 0x68756d67

// Postgres is a Store in a Postgres database. It does not own the pool: the
// caller opened it and closes it.
type Postgres struct {
	db postgresStoreConn
}

type postgresStoreConn interface {
	Begin(context.Context) (pgx.Tx, error)
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

var (
	_ Store = (*Postgres)(nil)
	_ Many  = (*Postgres)(nil)
	_ Texts = (*Postgres)(nil)
)

// OpenPostgres creates the table if it is not there. It takes no lock: any
// number of processes may open one database, since every store reads and
// writes it per request (see the package doc).
func OpenPostgres(ctx context.Context, pool *pgxpool.Pool) (*Postgres, error) {
	if pool == nil {
		return nil, fmt.Errorf("%w: no pool", ErrInvalid)
	}
	if err := migrate(ctx, pool); err != nil {
		return nil, err
	}
	return &Postgres{db: pool}, nil
}

// OpenExistingPostgres opens a store on an already migrated database. It
// makes no schema changes. A missing table fails the first read.
func OpenExistingPostgres(pool *pgxpool.Pool) (*Postgres, error) {
	if pool == nil {
		return nil, fmt.Errorf("%w: no pool", ErrInvalid)
	}
	return &Postgres{db: pool}, nil
}

// InPostgresTransaction opens a state store that shares the caller's
// transaction. Writes use savepoints and the caller commits the transaction.
// Use this only with stores that do not access the database concurrently.
func InPostgresTransaction(tx pgx.Tx) *Postgres {
	return &Postgres{db: tx}
}

// OpenPostgresShared is OpenPostgres. It was the open that took no lock while
// OpenPostgres took one.
func OpenPostgresShared(ctx context.Context, pool *pgxpool.Pool) (*Postgres, error) {
	return OpenPostgres(ctx, pool)
}

func migrate(ctx context.Context, pool *pgxpool.Pool) error {
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1, 0)`, int32(lockClass)); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, schema)
		return err
	})
	if err != nil {
		return fmt.Errorf("state: migrate: %w", err)
	}
	return nil
}

// Close does nothing; the caller closes the pool. It is kept for callers
// written when the store held a lock.
func (p *Postgres) Close() error { return nil }

// Get implements Store.
func (p *Postgres) Get(ctx context.Context, namespace, tenant, key string) ([]byte, error) {
	r, err := p.Lookup(ctx, namespace, tenant, key)
	return r.Value, err
}

// Lookup implements Store.
func (p *Postgres) Lookup(ctx context.Context, namespace, tenant, key string) (Record, error) {
	r := Record{Tenant: tenant, Key: key}
	err := p.db.QueryRow(ctx, `SELECT value, version FROM `+table+` WHERE namespace = $1 AND tenant = $2 AND key = $3`, namespace, tenant, key).Scan(&r.Value, &r.Version)
	if errors.Is(err, pgx.ErrNoRows) {
		return Record{}, ErrNotFound
	}
	if err != nil {
		return Record{}, fmt.Errorf("state: get: %w", err)
	}
	return r, nil
}

// LookupMany implements Many: one statement, which probes the primary key
// once a key.
func (p *Postgres) LookupMany(ctx context.Context, namespace, tenant string, keys []string) ([]Record, error) {
	rows, err := p.db.Query(ctx, `SELECT key, value, version FROM `+table+` WHERE namespace = $1 AND tenant = $2 AND key = ANY($3::text[])`, namespace, tenant, keys)
	if err != nil {
		return nil, fmt.Errorf("state: lookup many: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Record, error) {
		r := Record{Tenant: tenant}
		err := row.Scan(&r.Key, &r.Value, &r.Version)
		return r, err
	})
	if err != nil {
		return nil, fmt.Errorf("state: lookup many: %w", err)
	}
	return out, nil
}

// List implements Store.
func (p *Postgres) List(ctx context.Context, namespace, tenant string, q Query) ([]Record, string, error) {
	limit, err := checkQuery(namespace, q)
	if err != nil {
		return nil, "", err
	}
	sql := `SELECT key, value, version FROM ` + table + ` WHERE namespace = $1 AND tenant = $2`
	args := []any{namespace, tenant}
	arg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	if q.Prefix != "" {
		sql += ` AND key >= ` + arg(q.Prefix)
		if end, ok := prefixEnd(q.Prefix); ok {
			sql += ` AND key < ` + arg(end)
		}
	}
	order := ` ORDER BY key`
	if q.After != "" {
		if q.Desc {
			sql += ` AND key < ` + arg(q.After)
		} else {
			sql += ` AND key > ` + arg(q.After)
		}
	}
	if q.Desc {
		order += ` DESC`
	}
	sql += order + ` LIMIT ` + arg(limit+1)
	rows, err := p.db.Query(ctx, sql, args...)
	if err != nil {
		return nil, "", fmt.Errorf("state: list: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Record, error) {
		r := Record{Tenant: tenant}
		err := row.Scan(&r.Key, &r.Value, &r.Version)
		return r, err
	})
	if err != nil {
		return nil, "", fmt.Errorf("state: list: %w", err)
	}
	next := ""
	if len(out) > limit {
		out = out[:limit]
		next = out[limit-1].Key
	}
	return out, next, nil
}

// Load implements Store.
func (p *Postgres) Load(ctx context.Context, namespace string) ([]Record, error) {
	rows, err := p.db.Query(ctx, `SELECT tenant, key, value, version FROM `+table+` WHERE namespace = $1 ORDER BY tenant, key`, namespace)
	if err != nil {
		return nil, fmt.Errorf("state: load: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Record, error) {
		var r Record
		err := row.Scan(&r.Tenant, &r.Key, &r.Value, &r.Version)
		return r, err
	})
	if err != nil {
		return nil, fmt.Errorf("state: load: %w", err)
	}
	return out, nil
}

// Write implements Store.
func (p *Postgres) Write(ctx context.Context, namespace string, ops ...Op) error {
	if err := checkNames(namespace, ops); err != nil {
		return err
	}
	if len(ops) == 0 {
		return nil
	}
	err := pgx.BeginFunc(ctx, p.db, func(tx pgx.Tx) error {
		return WriteTx(ctx, tx, namespace, ops...)
	})
	if errors.Is(err, ErrConflict) {
		return ErrConflict
	}
	if err != nil {
		return fmt.Errorf("state: write: %w", err)
	}
	return nil
}

// WriteTx applies ops in a transaction the caller holds, as Write does in one
// of its own. It lets another table's change commit with the records it
// depends on: the usage ledger's shared counters commit with the entry that
// moved them. A conditional op that fails returns ErrConflict, and the caller
// must roll the transaction back.
//
// The ops reach the database ordered by tenant and key, ops on one key in the
// order given, which leaves the outcome as it was: ops on different keys do
// not depend on each other. Every write then locks its rows in one order.
// The whole batch is sent at once, so a write that has already lost a
// condition still runs its later ops, and it keeps the lock on a row it
// waited for though it did not change it. In the caller's order such a write
// could hold a row a second writer needed while waiting on a row that writer
// held, and Postgres ended the circle by failing either one with a deadlock,
// which is not a conflict and is not retried. A caller that makes several
// calls in one transaction orders its own calls.
func WriteTx(ctx context.Context, tx pgx.Tx, namespace string, ops ...Op) error {
	if err := checkNames(namespace, ops); err != nil {
		return err
	}
	if len(ops) == 0 {
		return nil
	}
	if len(ops) > 1 {
		ops = slices.Clone(ops)
		slices.SortStableFunc(ops, func(a, b Op) int {
			return cmp.Or(strings.Compare(a.Tenant, b.Tenant), strings.Compare(a.Key, b.Key))
		})
	}
	b := &pgx.Batch{}
	// checked is, for each statement queued, the op whose condition its
	// count decides, or nil for a statement on the texts.
	checked := make([]*Op, 0, len(ops))
	for i := range ops {
		op := ops[i]
		if op.textOnly {
			queueText(b, namespace, op)
			checked = append(checked, nil)
			continue
		}
		checked = append(checked, &ops[i])
		switch {
		case op.Value == nil && op.If == 0:
			b.Queue(`DELETE FROM `+table+` WHERE namespace = $1 AND tenant = $2 AND key = $3`, namespace, op.Tenant, op.Key)
		case op.Value == nil:
			b.Queue(`DELETE FROM `+table+` WHERE namespace = $1 AND tenant = $2 AND key = $3 AND version = $4`, namespace, op.Tenant, op.Key, op.If)
		case op.If == Missing:
			b.Queue(`INSERT INTO `+table+` (namespace, tenant, key, value) VALUES ($1, $2, $3, $4) ON CONFLICT (namespace, tenant, key) DO NOTHING`,
				namespace, op.Tenant, op.Key, op.Value)
		case op.If > 0:
			b.Queue(`UPDATE `+table+` SET value = $4, version = version + 1, updated_at = now()
				WHERE namespace = $1 AND tenant = $2 AND key = $3 AND version = $5`, namespace, op.Tenant, op.Key, op.Value, op.If)
		default:
			b.Queue(`INSERT INTO `+table+` (namespace, tenant, key, value) VALUES ($1, $2, $3, $4)
				ON CONFLICT (namespace, tenant, key) DO UPDATE SET value = EXCLUDED.value, version = `+table+`.version + 1, updated_at = now()`,
				namespace, op.Tenant, op.Key, op.Value)
		}
		switch {
		case op.Value == nil:
			b.Queue(`DELETE FROM `+textTable+` WHERE namespace = $1 AND tenant = $2 AND key = $3`, namespace, op.Tenant, op.Key)
			checked = append(checked, nil)
		case op.Text != nil:
			queueText(b, namespace, op)
			checked = append(checked, nil)
		}
	}
	br := tx.SendBatch(ctx, b)
	for _, op := range checked {
		tag, err := br.Exec()
		if err != nil {
			_ = br.Close()
			return err
		}
		if op != nil && op.If != 0 && tag.RowsAffected() == 0 {
			_ = br.Close()
			return ErrConflict
		}
	}
	return br.Close()
}

// queueText queues the statement that keeps an op's text: written only
// beside a record that is there, and not written again when it holds the
// same words at the same time, so a record put many times with one text
// leaves one row. A text with no words removes the record's.
func queueText(b *pgx.Batch, namespace string, op Op) {
	if len(op.Text.Words) == 0 {
		b.Queue(`DELETE FROM `+textTable+` WHERE namespace = $1 AND tenant = $2 AND key = $3`, namespace, op.Tenant, op.Key)
		return
	}
	b.Queue(`INSERT INTO `+textTable+` (namespace, tenant, key, at, words)
		SELECT $1, $2, $3, $4, array_to_tsvector($5::text[])
		WHERE EXISTS (SELECT 1 FROM `+table+` WHERE namespace = $1 AND tenant = $2 AND key = $3)
		ON CONFLICT (namespace, tenant, key) DO UPDATE SET at = EXCLUDED.at, words = EXCLUDED.words
		WHERE `+textTable+`.at IS DISTINCT FROM EXCLUDED.at OR `+textTable+`.words IS DISTINCT FROM EXCLUDED.words`,
		namespace, op.Tenant, op.Key, textAt(op.Text.At), distinctWords(op.Text.Words))
}

// SearchText implements Texts: one statement, which the GIN index on the
// words answers, or the index of a tenant's texts by time when the planner
// finds the words common.
func (p *Postgres) SearchText(ctx context.Context, namespace, tenant string, q TextQuery) ([]TextHit, error) {
	words, err := checkTextQuery(namespace, q)
	if err != nil {
		return nil, err
	}
	sql := `SELECT key, at FROM ` + textTable + ` WHERE namespace = $1 AND tenant = $2 AND words @@ $3::tsquery`
	args := []any{namespace, tenant, tsquery(words)}
	arg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	if !q.Since.IsZero() {
		sql += ` AND at >= ` + arg(textAt(q.Since))
	}
	if q.After != nil {
		at := arg(textAt(q.After.At))
		sql += ` AND (at < ` + at + ` OR at = ` + at + ` AND key > ` + arg(q.After.Key) + `)`
	}
	sql += ` ORDER BY at DESC, key LIMIT ` + arg(q.Limit)
	rows, err := p.db.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("state: search text: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (TextHit, error) {
		var h TextHit
		err := row.Scan(&h.Key, &h.At)
		h.At = h.At.UTC()
		return h, err
	})
	if err != nil {
		return nil, fmt.Errorf("state: search text: %w", err)
	}
	return out, nil
}

// tsquery is a query that every word holds, each a quoted lexeme taken as
// it is.
func tsquery(words []string) string {
	quoted := make([]string, len(words))
	for i, w := range words {
		w = strings.ReplaceAll(w, `\`, `\\`)
		quoted[i] = "'" + strings.ReplaceAll(w, "'", "''") + "'"
	}
	return strings.Join(quoted, " & ")
}
