package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/urmzd/humagen/internal/runschema"
	"github.com/urmzd/humagen/pkg/state"
)

type legacyPostgresRename struct {
	from string
	to   string
}

var legacyPostgresTables = []legacyPostgresRename{
	{"warp_state", state.TableName},
	{"fiber_runs", runschema.RunsTable},
	{"fiber_run_records", runschema.RecordsTable},
	{"fiber_run_queue", runschema.QueueTable},
	{"fiber_event_runs", "orchestration_event_runs"},
	{"fiber_event_tenants", "orchestration_event_tenants"},
	{"fiber_events", "orchestration_events"},
	{"fiber_consumers", "orchestration_consumers"},
	{"fiber_sink_state", "orchestration_sink_state"},
	// toolprovider.NewPostgres, which a program built on humagen.Main may
	// use (humagen.WithToolProviderStore), named its tables fiber_tool_*
	// before #757.
	{"fiber_tool_providers", "orchestration_tool_providers"},
	{"fiber_tool_snapshots", "orchestration_tool_snapshots"},
}

func migrateLegacyPostgresTables(ctx context.Context, args []string, out io.Writer, getenv func(string) string) error {
	fs := flag.NewFlagSet("migrate legacy-postgres-tables", flag.ContinueOnError)
	fs.SetOutput(out)
	apply := fs.Bool("apply", false, "rename the tables in one transaction")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("legacy-postgres-tables takes no positional arguments")
	}
	dsn := strings.TrimSpace(getenv(postgresURLEnv))
	if dsn == "" {
		return fmt.Errorf("legacy-postgres-tables requires $%s", postgresURLEnv)
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return fmt.Errorf("legacy-postgres-tables: invalid $%s", postgresURLEnv)
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return err
	}
	defer pool.Close()
	changes, err := renameLegacyPostgresTables(ctx, pool, *apply)
	if err != nil {
		return fmt.Errorf("legacy-postgres-tables: %w", err)
	}
	if len(changes) == 0 {
		_, err = fmt.Fprintln(out, "No legacy tables to rename.")
		return err
	}
	verb := "Would rename"
	if *apply {
		verb = "Renamed"
	}
	for _, table := range changes {
		if _, err := fmt.Fprintf(out, "%s %s to %s\n", verb, table.from, table.to); err != nil {
			return err
		}
	}
	return nil
}

func renameLegacyPostgresTables(ctx context.Context, pool *pgxpool.Pool, apply bool) ([]legacyPostgresRename, error) {
	var changes []legacyPostgresRename
	options := pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}
	if apply {
		options = pgx.TxOptions{AccessMode: pgx.ReadWrite}
	}
	err := pgx.BeginTxFunc(ctx, pool, options, func(tx pgx.Tx) error {
		var schema string
		if err := tx.QueryRow(ctx, "SELECT current_schema()").Scan(&schema); err != nil {
			return err
		}
		if apply {
			if _, err := tx.Exec(ctx, "SET LOCAL lock_timeout = '5s'"); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('humagen:legacy-tables:' || $1, 0))", schema); err != nil {
				return err
			}
		}
		for _, table := range legacyPostgresTables {
			from := pgx.Identifier{schema, table.from}.Sanitize()
			to := pgx.Identifier{schema, table.to}.Sanitize()
			var oldOID, newOID uint32
			var oldTable, newTable bool
			if err := tx.QueryRow(ctx, `SELECT
				COALESCE(to_regclass($1)::oid, 0), COALESCE(to_regclass($2)::oid, 0),
				EXISTS (SELECT FROM pg_catalog.pg_class WHERE oid = to_regclass($1) AND relkind = 'r'),
				EXISTS (SELECT FROM pg_catalog.pg_class WHERE oid = to_regclass($2) AND relkind = 'r')`,
				from, to).Scan(&oldOID, &newOID, &oldTable, &newTable); err != nil {
				return err
			}
			switch {
			case oldOID != 0 && newOID != 0:
				return fmt.Errorf("both %s and %s exist", table.from, table.to)
			case oldOID != 0 && !oldTable:
				return fmt.Errorf("%s is not an ordinary table", table.from)
			case newOID != 0 && !newTable:
				return fmt.Errorf("%s is not an ordinary table", table.to)
			case table.from == "warp_state" && oldOID == 0 && newOID == 0:
				return errors.New("no Humagen state table in the selected schema")
			case oldOID != 0:
				changes = append(changes, table)
			}
		}
		if !apply {
			return nil
		}
		for _, table := range changes {
			from := pgx.Identifier{schema, table.from}.Sanitize()
			to := pgx.Identifier{table.to}.Sanitize()
			if _, err := tx.Exec(ctx, "ALTER TABLE "+from+" RENAME TO "+to); err != nil {
				return err
			}
		}
		return nil
	})
	return changes, err
}
