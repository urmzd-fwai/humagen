package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/urmzd/humagen/pkg/credref"
)

// The postgres store's pool size and the message limits reach the server
// as flags, so a flag typed on the command line still wins.
func TestTheSpecSizesThePoolAndTheMessageLimits(t *testing.T) {
	path := filepath.Join(t.TempDir(), "humagen.yaml")
	body := "api_version: humagen/v1\nkind: System\nmetadata: {name: humagen}\nspec:\n" +
		"  stores: {kind: postgres, postgres: {url: {ref: env:HUMAGEN_POSTGRES_URL}, max_conns: 40, min_conns: 4}}\n" +
		"  rooms: {max_messages_per_person: 90, max_messages_per_project: 900}\n" +
		"  data_guard: {max_conns: 16}\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HUMAGEN_POSTGRES_URL", "postgres://unused") // named, never dialed
	l, err := loadFiles(t.Context(), Options{}, []string{path}, credref.Resolver{})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"-postgres-max-conns=40", "-postgres-min-conns=4", "-room-max-messages-per-person=90", "-room-max-messages-per-project=900", "-data-guard-max-conns=16"} {
		if !slices.Contains(l.args, want) {
			t.Errorf("args %v lack %s", l.args, want)
		}
	}
	// Left out, the pool takes the URL's size: no flag is set.
	if err := os.WriteFile(path, []byte("api_version: humagen/v1\nkind: System\nmetadata: {name: humagen}\nspec:\n  stores: {kind: postgres, postgres: {url: {ref: env:HUMAGEN_POSTGRES_URL}}}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if l, err = loadFiles(t.Context(), Options{}, []string{path}, credref.Resolver{}); err != nil {
		t.Fatal(err)
	}
	for _, arg := range l.args {
		if strings.HasPrefix(arg, "-postgres-") {
			t.Errorf("a pool left out set %s", arg)
		}
	}
}

// The flags size the pool over the URL's pool_max_conns and pool_min_conns;
// zero leaves the URL's, and a minimum above the maximum is refused.
func TestThePoolIsSizedByTheFlagsOverTheURL(t *testing.T) {
	parse := func(url string) *pgxpool.Config {
		t.Helper()
		cfg, err := pgxpool.ParseConfig(url)
		if err != nil {
			t.Fatal(err)
		}
		return cfg
	}
	cfg := parse("postgres://u@h/db?pool_max_conns=7&pool_min_conns=1")
	if err := sizePool(cfg, 0, 0); err != nil || cfg.MaxConns != 7 || cfg.MinConns != 1 {
		t.Fatalf("left to the URL: %d and %d, %v", cfg.MaxConns, cfg.MinConns, err)
	}
	cfg = parse("postgres://u@h/db?pool_max_conns=7&pool_min_conns=1")
	if err := sizePool(cfg, 30, 3); err != nil || cfg.MaxConns != 30 || cfg.MinConns != 3 {
		t.Fatalf("the flags over the URL: %d and %d, %v", cfg.MaxConns, cfg.MinConns, err)
	}
	if err := sizePool(parse("postgres://u@h/db?pool_max_conns=4"), 0, 5); err == nil || !strings.Contains(err.Error(), "-postgres-min-conns") {
		t.Fatalf("a minimum above the URL's maximum: %v", err)
	}
	if err := sizePool(parse("postgres://u@h/db"), -1, 0); err == nil {
		t.Fatal("a negative maximum was accepted")
	}
}

// On memory stores there is no election connection: the leader always
// leads and a lease is always held.
func TestMemoryStoresHoldNoElectionConnection(t *testing.T) {
	kind := "memory"
	s, err := openSession(stateFlags{kind: &kind}, func(string) string { return "" })
	if err != nil || s != nil {
		t.Fatalf("memory: session %v, %v", s, err)
	}
	if e := openLeader(s, nil); e != nil {
		t.Fatalf("memory: leader %T, want none (always leads)", e)
	}
	if e := openLease(s, nil, "slack-app:acme", nil); e == nil {
		t.Fatal("memory: no lease")
	}
	kind = "postgres"
	s, err = openSession(stateFlags{kind: &kind}, func(string) string { return "postgres://u@127.0.0.1:1/db" })
	if err != nil || s == nil {
		t.Fatalf("postgres: session %v, %v", s, err)
	}
	_ = s.Close()
}
