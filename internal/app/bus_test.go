package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/urmzd/humagen-sdk/orchestration/bus"
	"github.com/urmzd/humagen-sdk/orchestration/isolation"

	"github.com/urmzd/humagen/internal/platform"
	"github.com/urmzd/humagen/pkg/blob"
	"github.com/urmzd/humagen/pkg/credref"
	"github.com/urmzd/humagen/pkg/state"
)

func TestOpenBusIsPostgresFirst(t *testing.T) {
	ctx := t.Context()
	pg := platform.Backends{Bus: bus.NewMemory()} // stands in for the stores' Postgres bus

	if b, err := openBus(ctx, Options{}, loaded{}, "", pg); err != nil || b != pg.Bus {
		t.Fatalf("empty with postgres stores: %v, %v; want the stores' bus", b, err)
	}
	if b, err := openBus(ctx, Options{}, loaded{}, "", platform.Backends{}); err != nil || b != nil {
		t.Fatalf("empty with memory stores: %v, %v; want memory", b, err)
	}
	if b, err := openBus(ctx, Options{}, loaded{}, "memory", pg); err != nil || b != nil {
		t.Fatalf("memory: %v, %v; want memory", b, err)
	}
	if b, err := openBus(ctx, Options{}, loaded{}, "postgres", pg); err != nil || b != pg.Bus {
		t.Fatalf("postgres: %v, %v", b, err)
	}
	for kind, want := range map[string]string{
		"postgres": "-state=postgres",
		"redis":    "redis bus was removed",
		"kafka":    "not memory or postgres",
	} {
		if _, err := openBus(ctx, Options{}, loaded{}, kind, platform.Backends{}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v, want %q", kind, err, want)
		}
	}
}

// The start refuses more than one replica on the in-memory bus (a nil bus),
// whichever of the file, the flags and the environment chose it, and says
// what to set. One replica on memory and any number on the stores' bus start.
func TestTheStartRefusesReplicasOnTheMemoryBus(t *testing.T) {
	pg := bus.NewMemory() // stands in for the stores' Postgres bus
	err := checkReplicas(2, opened{})
	if err == nil {
		t.Fatal("2 replicas on the memory bus started")
	}
	for _, want := range []string{"the in-memory bus reaches one process only", "2 replicas", "bus.kind: postgres", "server.replicas: 1"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want it to say %q", err, want)
		}
	}
	if err := checkReplicas(1, opened{}); err != nil {
		t.Errorf("1 replica on the memory bus: %v", err)
	}
	if err := checkReplicas(3, sharedAll(pg)); err != nil {
		t.Errorf("3 replicas on the stores' bus: %v", err)
	}
	if err := checkReplicas(0, sharedAll(pg)); err == nil || !strings.Contains(err.Error(), "1 or more") {
		t.Errorf("0 replicas: err = %v", err)
	}
}

// sharedAll is what a deployment of several processes opens: the stores and
// the bus on Postgres, blobs in a bucket, and an unisolated sandbox.
func sharedAll(broker bus.Bus) opened {
	return opened{broker: broker, state: state.NewMemory(), blobs: blob.NewState(state.NewMemory()), sandbox: isolation.Sandbox{Name: "unisolated"}}
}

// More than one process is refused on anything one process keeps to itself,
// whatever chose it, and the refusal names what to set. One process keeps
// what it likes.
func TestTheStartRefusesReplicasOnWhatOneProcessKeeps(t *testing.T) {
	disk, err := blob.NewDisk(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	isolated := isolation.Sandbox{Leaser: isolation.LeaserFunc(func(context.Context, isolation.Request) (isolation.Instance, error) {
		return nil, errors.New("unused")
	}), Name: "docker"}
	with := func(change func(*opened)) opened {
		o := sharedAll(bus.NewMemory())
		change(&o)
		return o
	}
	for name, c := range map[string]struct {
		o    opened
		want string
	}{
		"memory stores":      {with(func(o *opened) { o.state = nil }), "stores.kind: postgres"},
		"blobs on this disk": {with(func(o *opened) { o.blobs = disk }), "disk blobs keep each process's published files to itself"},
		"blobs by default":   {with(func(o *opened) { o.blobs = nil }), "disk blobs"},
		"memory blobs":       {with(func(o *opened) { o.blobs = blob.NewMemory() }), "memory blobs"},
		"isolated files":     {with(func(o *opened) { o.sandbox = isolated }), "execution.isolated_working_files: true"},
	} {
		err := checkReplicas(2, c.o)
		if err == nil || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), "server.replicas: 1") {
			t.Errorf("%s: err = %v, want it to say %q and server.replicas: 1", name, err, c.want)
		}
		if err := checkReplicas(1, c.o); err != nil {
			t.Errorf("%s, one process: %v", name, err)
		}
	}
	if err := checkReplicas(4, with(func(o *opened) { o.sandbox, o.isolatedWorkingFiles = isolated, true })); err != nil {
		t.Errorf("an isolated sandbox with isolated working files: %v", err)
	}
}

// config check refuses the combination a file declares, and the file's
// replica count reaches the start as -replicas.
func TestConfigCheckRefusesReplicasOnTheMemoryBus(t *testing.T) {
	dir := t.TempDir()
	write := func(body string) string {
		path := filepath.Join(dir, "humagen.yaml")
		if err := os.WriteFile(path, []byte("api_version: humagen/v1\nkind: System\nmetadata: {name: humagen}\nspec:\n"+body), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	var out strings.Builder
	err := configCmd(Options{}, []string{"check", "-f", write("  server: {replicas: 2}\n  bus: {kind: memory}\n")}, &out)
	if err == nil || !strings.Contains(err.Error(), "the in-memory bus reaches one process only") {
		t.Fatalf("config check: err = %v, out %q", err, out.String())
	}
	if err := configCmd(Options{}, []string{"check", "-f", write("  server: {replicas: 1}\n  bus: {kind: memory}\n")}, &out); err != nil {
		t.Fatalf("config check, one replica: %v", err)
	}
	t.Setenv("HUMAGEN_POSTGRES_URL", "postgres://unused") // named, never dialed: loadFiles only reads it
	l, err := loadFiles(t.Context(), Options{}, []string{write("  server: {replicas: 3}\n  stores: {kind: postgres, postgres: {url: {ref: env:HUMAGEN_POSTGRES_URL}}}\n" +
		"  blobs: {kind: gcs, gcs: {bucket: humagen}}\n  execution: {isolated_working_files: true}\n")}, credref.Resolver{})
	if err != nil || !slices.Contains(l.args, "-replicas=3") {
		t.Fatalf("a declared replica count: args %v, %v", l.args, err)
	}
}

// A file that names no stores and no bus leaves -bus unset, so a server on
// $HUMAGEN_POSTGRES_URL puts its bus on Postgres beside the stores (openBus)
// and replicas share one stream. A bus the file names is still passed on.
func TestTheSpecSetsTheBusOnlyWhenItSays(t *testing.T) {
	dir := t.TempDir()
	write := func(body string) string {
		path := filepath.Join(dir, "humagen.yaml")
		if err := os.WriteFile(path, []byte("api_version: humagen/v1\nkind: System\nmetadata: {name: humagen}\nspec:\n"+body), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	l, err := loadFiles(t.Context(), Options{}, []string{write("  server: {addr: \"127.0.0.1:9\"}\n")}, credref.Resolver{})
	if err != nil {
		t.Fatal(err)
	}
	for _, arg := range l.args {
		if strings.HasPrefix(arg, "-bus=") || strings.HasPrefix(arg, "-state=") {
			t.Errorf("a file naming no stores or bus set %s (args %v)", arg, l.args)
		}
	}
	l, err = loadFiles(t.Context(), Options{}, []string{write("  bus: {kind: memory}\n")}, credref.Resolver{})
	if err != nil || !slices.Contains(l.args, "-bus=memory") {
		t.Fatalf("a declared bus: args %v, %v", l.args, err)
	}
}

// The file sets -public-url only when it says, so $HUMAGEN_PUBLIC_URL is
// the address when neither the file nor a flag gives one.
func TestPublicURLComesFromTheEnvironmentWhenTheFileIsSilent(t *testing.T) {
	write := func(body string) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), "humagen.yaml")
		if err := os.WriteFile(path, []byte("api_version: humagen/v1\nkind: System\nmetadata: {name: humagen}\nspec:\n"+body), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	l, err := loadFiles(t.Context(), Options{}, []string{write("  server: {addr: \"127.0.0.1:9\"}\n")}, credref.Resolver{})
	if err != nil {
		t.Fatal(err)
	}
	for _, arg := range l.args {
		if strings.HasPrefix(arg, "-public-url=") {
			t.Fatalf("a file that names no public_url set %s, which would hide $%s", arg, publicURLEnv)
		}
	}
	l, err = loadFiles(t.Context(), Options{}, []string{write("  server: {public_url: \"https://humagen.example.test\"}\n")}, credref.Resolver{})
	if err != nil || !slices.Contains(l.args, "-public-url=https://humagen.example.test") {
		t.Fatalf("a declared public_url was not passed on: %v, %v", l.args, err)
	}
}
