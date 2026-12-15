package app

import (
	"log/slog"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/urmzd/humagen/internal/platform"
	"github.com/urmzd/humagen/pkg/state/statetest"
	"github.com/urmzd/humagen/pkg/toolprovider"
)

// orchestrationTablesSinceRename are the orchestration_ tables the server
// creates that no release before the rename created under a fiber_ name
// (humagen-sdk v0.74.0 has no fiber_dead_events), so there is nothing to
// rename to them.
var orchestrationTablesSinceRename = []string{"orchestration_dead_events"}

// Every orchestration_ table the server's Postgres backends create, and the
// tool provider store a program built on humagen.Main may keep in Postgres
// (toolprovider.NewPostgres), which a release before the rename created as
// fiber_, is one the migration renames.
// Sessions are not among them: Humagen keeps its sessions in the state
// table (namespace agent-sessions), which the migration renames from
// warp_state, and never opens the SDK's Postgres session store, so neither
// fiber_sessions nor orchestration_sessions holds anything it reads.
func TestLegacyPostgresTablesCoverWhatTheServerReads(t *testing.T) {
	ctx := t.Context()
	pool := statetest.Pool(t)
	_, release, err := platform.OpenPostgresLogged(ctx, pool, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = release() })
	if err := toolprovider.NewPostgres(pool).Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	rows, err := pool.Query(ctx, `SELECT tablename FROM pg_catalog.pg_tables
		WHERE schemaname = current_schema() AND tablename LIKE 'orchestration\_%' ORDER BY tablename`)
	if err != nil {
		t.Fatal(err)
	}
	created, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"orchestration_events", "orchestration_tool_providers", "orchestration_tool_snapshots"} {
		if !slices.Contains(created, want) {
			t.Fatalf("the stores created %v, want %s among them", created, want)
		}
	}
	renamed := map[string]bool{}
	for _, table := range legacyPostgresTables {
		renamed[table.to] = true
	}
	for _, table := range created {
		if table == "orchestration_sessions" {
			t.Errorf("the server creates orchestration_sessions: rename fiber_sessions to it in legacyPostgresTables")
		}
		if !renamed[table] && !slices.Contains(orchestrationTablesSinceRename, table) {
			t.Errorf("the server creates %s: rename its fiber_ table to it in legacyPostgresTables, or list it in orchestrationTablesSinceRename", table)
		}
	}
	for _, table := range orchestrationTablesSinceRename {
		if renamed[table] {
			t.Errorf("%s is renamed and listed as new since the rename", table)
		}
	}
}

func TestLegacyPostgresTablesPreserveRelationsAndRows(t *testing.T) {
	ctx := t.Context()
	pool := statetest.Pool(t)
	oids := make(map[string]uint32, len(legacyPostgresTables))
	for _, table := range legacyPostgresTables {
		old := pgx.Identifier{table.from}.Sanitize()
		if _, err := pool.Exec(ctx, "CREATE TABLE "+old+" (id integer PRIMARY KEY); INSERT INTO "+old+" VALUES (1)"); err != nil {
			t.Fatal(err)
		}
		var oid uint32
		if err := pool.QueryRow(ctx, "SELECT to_regclass($1)::oid", table.from).Scan(&oid); err != nil {
			t.Fatal(err)
		}
		oids[table.from] = oid
	}
	for _, fk := range []string{
		"ALTER TABLE fiber_run_records ADD FOREIGN KEY (id) REFERENCES fiber_runs (id)",
		"ALTER TABLE fiber_tool_snapshots ADD FOREIGN KEY (id) REFERENCES fiber_tool_providers (id)",
	} {
		if _, err := pool.Exec(ctx, fk); err != nil {
			t.Fatal(err)
		}
	}
	preview, err := renameLegacyPostgresTables(ctx, pool, false)
	if err != nil || !slices.Equal(preview, legacyPostgresTables) {
		t.Fatalf("preview = %v, %v", preview, err)
	}
	applied, err := renameLegacyPostgresTables(ctx, pool, true)
	if err != nil || !slices.Equal(applied, preview) {
		t.Fatalf("apply = %v, %v", applied, err)
	}
	for _, table := range applied {
		var oid uint32
		var id int
		query := "SELECT to_regclass($1)::oid, id FROM " + pgx.Identifier{table.to}.Sanitize()
		if err := pool.QueryRow(ctx, query, table.to).Scan(&oid, &id); err != nil {
			t.Fatal(err)
		}
		if id != 1 || oid != oids[table.from] {
			t.Fatalf("%s lost its original relation or row", table.to)
		}
	}
	if _, err := pool.Exec(ctx, "INSERT INTO orchestration_run_records VALUES (2)"); err == nil {
		t.Fatal("rename lost the run record foreign key")
	}
	if _, err := pool.Exec(ctx, "INSERT INTO orchestration_tool_snapshots VALUES (2)"); err == nil {
		t.Fatal("rename lost the tool snapshot foreign key")
	}
	again, err := renameLegacyPostgresTables(ctx, pool, true)
	if err != nil || len(again) != 0 {
		t.Fatalf("repeat apply = %v, %v", again, err)
	}
}

func TestLegacyPostgresTablesRefuseCollisionWithoutRenamingState(t *testing.T) {
	ctx := t.Context()
	pool := statetest.Pool(t)
	if _, err := pool.Exec(ctx, `
		CREATE TABLE warp_state (id integer);
		CREATE TABLE fiber_sink_state (id integer);
		CREATE TABLE orchestration_sink_state (id integer);
	`); err != nil {
		t.Fatal(err)
	}
	if _, err := renameLegacyPostgresTables(ctx, pool, true); err == nil || !strings.Contains(err.Error(), "both fiber_sink_state and orchestration_sink_state exist") {
		t.Fatalf("apply with collision = %v", err)
	}
	var before, after bool
	if err := pool.QueryRow(ctx, "SELECT to_regclass('warp_state') IS NOT NULL, to_regclass('humagen_state') IS NOT NULL").Scan(&before, &after); err != nil {
		t.Fatal(err)
	}
	if !before || after {
		t.Fatal("the failed migration changed the state table")
	}
}
