package app

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/urmzd/humagen-sdk/sandbox/isolate/docker"
	"github.com/urmzd/humagen-sdk/sandbox/isolate/kubernetes"

	"github.com/urmzd/humagen-sdk/orchestration/isolation"
	"github.com/urmzd/humagen/pkg/credref"
	"github.com/urmzd/humagen/pkg/spec"
)

func openSandboxWith(t *testing.T, l loaded, runtimeDefault string, args ...string) (isolation.Sandbox, error) {
	t.Helper()
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	f := addSandboxFlags(fs, runtimeDefault, runtimeDefault == "runc")
	if err := fs.Parse(args); err != nil {
		t.Fatal(err)
	}
	s, closeIt, err := openSandbox(t.Context(), Options{}, l, f, slog.New(slog.DiscardHandler), nil)
	if err == nil {
		t.Cleanup(closeIt)
	}
	return s, err
}

// The default is docker on gVisor; the host is only ever chosen by name.
func TestTheSandboxDefaultsToDockerOnGVisor(t *testing.T) {
	s, err := openSandboxWith(t, loaded{}, "")
	if err != nil {
		t.Fatal(err)
	}
	if !s.Isolated() || s.String() != "docker/runsc" {
		t.Fatalf("default sandbox = %s, isolated %v", s, s.Isolated())
	}
	if s, _ := openSandboxWith(t, loaded{}, "runc"); s.String() != "docker/runc" {
		t.Fatalf("start's default = %s", s)
	}
	if s, err := openSandboxWith(t, loaded{}, "", "-sandbox=unisolated"); err != nil || s.Isolated() {
		t.Fatalf("-sandbox=unisolated = %s, %v", s, err)
	}
	if s, err := openSandboxWith(t, loaded{}, "", "-sandbox=local", "-sandbox-work-root="+t.TempDir()); err != nil || !s.Isolated() || !strings.Contains(s.String(), "not isolated") {
		t.Fatalf("-sandbox=local = %s, %v", s, err)
	}
	if _, err := openSandboxWith(t, loaded{}, "", "-sandbox=chroot"); err == nil {
		t.Fatal("an unknown sandbox was accepted")
	}
}

// Without a docker CLI the server still starts, and every lease says why.
func TestADockerSandboxWithoutDockerFailsClosed(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	s, err := openSandboxWith(t, loaded{}, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Leaser.Lease(context.Background(), isolation.Request{Run: "r"}); err == nil || !strings.Contains(err.Error(), "unavailable") {
		t.Fatalf("a lease with no docker = %v", err)
	}
}

// runc shares the host's kernel: it is refused unless it is named as a
// development runtime, and the refusal reaches every lease. gVisor needs no
// such word.
func TestRuncNeedsTheInsecureDevelopmentRuntime(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	lease := func(args ...string) error {
		t.Helper()
		fs := flag.NewFlagSet("serve", flag.ContinueOnError)
		f := addSandboxFlags(fs, "", false)
		if err := fs.Parse(args); err != nil {
			t.Fatal(err)
		}
		s, closeIt, err := openSandbox(t.Context(), Options{}, loaded{}, f, slog.New(slog.DiscardHandler), nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(closeIt)
		_, err = s.Leaser.Lease(context.Background(), isolation.Request{Run: "r"})
		return err
	}
	if err := lease("-sandbox-runtime=runc"); !errors.Is(err, docker.ErrInsecureRuntime) {
		t.Fatalf("runc without the option = %v", err)
	}
	// With the option, the only thing missing is the docker CLI.
	for _, args := range [][]string{
		{"-sandbox-runtime=runc", "-sandbox-insecure-development-runtime"},
		{"-sandbox-runtime=runsc"},
	} {
		if err := lease(args...); err == nil || errors.Is(err, docker.ErrInsecureRuntime) {
			t.Fatalf("%v = %v", args, err)
		}
	}
}

// A System document's sandbox becomes serve's flags, and a malformed one is
// refused when the file is read.
func TestTheSpecsSandboxBecomesFlags(t *testing.T) {
	dir := t.TempDir()
	write := func(body string) string {
		path := filepath.Join(dir, "humagen.yaml")
		if err := os.WriteFile(path, []byte("api_version: humagen/v1\nkind: System\nmetadata: {name: humagen}\nspec:\n"+body), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	l, err := loadFiles(t.Context(), Options{}, []string{write("  sandbox:\n    kind: docker\n    docker: {runtime: runc, insecure_development_runtime: true, image: alpine:3.20, connectors_image: node:22-alpine, host: \"tcp://sandbox:2376\", tls_dir: /etc/humagen/docker-tls, warm: 2, max: 8}\n")}, credref.Resolver{})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"-sandbox=docker", "-sandbox-runtime=runc", "-sandbox-insecure-development-runtime=true", "-sandbox-image=alpine:3.20", "-sandbox-connectors-image=node:22-alpine", "-sandbox-host=tcp://sandbox:2376", "-sandbox-tls-dir=/etc/humagen/docker-tls"} {
		if !slices.Contains(l.args, want) {
			t.Errorf("args %v lack %s", l.args, want)
		}
	}
	l, err = loadFiles(t.Context(), Options{}, []string{write("  sandbox:\n    kind: kubernetes\n    kubernetes: {namespace: sandboxes, image: alpine:3.20, unenforced_pids: true}\n")}, credref.Resolver{})
	if err != nil || !slices.Contains(l.args, "-sandbox=kubernetes") || !slices.Contains(l.args, "-sandbox-image=alpine:3.20") {
		t.Fatalf("kubernetes: args %v, %v", l.args, err)
	}
	l, err = loadFiles(t.Context(), Options{}, []string{write("  sandbox: {kind: unisolated}\n")}, credref.Resolver{})
	if err != nil || !slices.Contains(l.args, "-sandbox=unisolated") {
		t.Fatalf("unisolated: args %v, %v", l.args, err)
	}
	for name, body := range map[string]string{
		"a bad runtime":                "  sandbox:\n    kind: docker\n    docker: {runtime: \"run c\"}\n",
		"negative max":                 "  sandbox:\n    kind: docker\n    docker: {max: -2}\n",
		"an unknown kind":              "  sandbox: {kind: chroot}\n",
		"an unknown key":               "  sandbox:\n    kind: docker\n    docker: {network: host}\n",
		"plain tcp":                    "  sandbox:\n    kind: docker\n    docker: {host: \"tcp://sandbox:2375\"}\n",
		"tls without host":             "  sandbox:\n    kind: docker\n    docker: {tls_dir: /etc/tls}\n",
		"a bad scheme":                 "  sandbox:\n    kind: docker\n    docker: {host: \"http://sandbox\"}\n",
		"a relative tls":               "  sandbox:\n    kind: docker\n    docker: {host: \"tcp://sandbox:2376\", tls_dir: tls}\n",
		"a bad namespace":              "  sandbox:\n    kind: kubernetes\n    kubernetes: {namespace: Sandboxes}\n",
		"a runtime class and insecure": "  sandbox:\n    kind: kubernetes\n    kubernetes: {runtime_class: gvisor, insecure_development_runtime: true}\n",
		"an unconfined seccomp":        "  sandbox:\n    kind: kubernetes\n    kubernetes: {seccomp_profile: Unconfined}\n",
		"negative resources":           "  sandbox:\n    kind: kubernetes\n    kubernetes: {resources: {memory_bytes: -1}}\n",
		"a start timeout too short":    "  sandbox:\n    kind: kubernetes\n    kubernetes: {start_timeout: 1s}\n",
		"a lifetime that is not one":   "  sandbox:\n    kind: kubernetes\n    kubernetes: {max_lifetime: forever}\n",
		"an unknown kubernetes key":    "  sandbox:\n    kind: kubernetes\n    kubernetes: {privileged: true}\n",
	} {
		if _, err := loadFiles(t.Context(), Options{}, []string{write(body)}, credref.Resolver{}); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// A remote daemon is named at start, and one sandbox refuses (plain TCP)
// fails every lease rather than falling back to the local daemon.
func TestARemoteDockerSandbox(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil { //nolint:gosec // a stand-in CLI
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	s, err := openSandboxWith(t, loaded{}, "", "-sandbox-host=ssh://sandbox")
	if err != nil || s.String() != "docker/runsc on ssh://sandbox" {
		t.Fatalf("remote sandbox = %s, %v", s, err)
	}
	s, err = openSandboxWith(t, loaded{}, "", "-sandbox-host=tcp://sandbox:2375")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Leaser.Lease(context.Background(), isolation.Request{Run: "r"}); err == nil || !strings.Contains(err.Error(), "TLSDir") {
		t.Fatalf("plain tcp lease = %v", err)
	}
}

// Only the docker and kubernetes sandboxes keep a command away from this
// host, so only they let a person run a command of their own. Nothing else
// is assumed to.
func TestOnlyDockerAndKubernetesSandboxesAreContained(t *testing.T) {
	for kind, want := range map[string]bool{"": true, "docker": true, " docker ": true, "kubernetes": true, "local": false, "unisolated": false, "firecracker": false} {
		if got := (sandboxFlags{kind: &kind}).contained(); got != want {
			t.Errorf("-sandbox=%q contained = %v, want %v", kind, got, want)
		}
	}
}

// Outside a cluster the kubernetes sandbox has no service account to act
// as. The server still starts, and every lease says why; nothing falls back
// to the host or to docker.
func TestAKubernetesSandboxWithoutAClusterFailsClosed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "humagen.yaml")
	if err := os.WriteFile(path, []byte("api_version: humagen/v1\nkind: System\nmetadata: {name: humagen}\nspec:\n  sandbox:\n    kind: kubernetes\n    kubernetes: {unenforced_pids: true}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	l, err := loadFiles(t.Context(), Options{}, []string{path}, credref.Resolver{})
	if err != nil {
		t.Fatal(err)
	}
	var args []string
	for _, a := range l.args {
		if strings.HasPrefix(a, "-sandbox") {
			args = append(args, a)
		}
	}
	s, err := openSandboxWith(t, l, "", args...)
	if err != nil {
		t.Fatal(err)
	}
	if !s.Isolated() || s.String() != "kubernetes/"+spec.DefaultSandboxNamespace {
		t.Fatalf("sandbox = %s, isolated %v", s, s.Isolated())
	}
	if _, err := s.Leaser.Lease(context.Background(), isolation.Request{Run: "r"}); err == nil || !strings.Contains(err.Error(), "unavailable") {
		t.Fatalf("a lease outside a cluster = %v", err)
	}
}

// The spec's block becomes a configuration the driver accepts, with this
// pod's name as the owner.
func TestTheKubernetesBlockBecomesTheDriversConfig(t *testing.T) {
	b := spec.KubernetesSandbox{
		Namespace: "sandboxes", RuntimeClass: "gvisor", ServiceAccount: "runner", SeccompProfile: "localhost/sandbox.json",
		NodeSelector: map[string]string{"pool": "sandbox"}, PodPIDsLimit: 256, StartTimeout: "3m", MaxLifetime: "2h",
	}
	cfg, err := kubernetesConfig(b, func() (string, error) { return "Humagen-7d9f-x2k", nil })
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Namespace != "sandboxes" || cfg.Owner != "humagen-7d9f-x2k" || cfg.RuntimeClass != "gvisor" || cfg.ServiceAccount != "runner" ||
		cfg.SeccompProfile != "localhost/sandbox.json" || cfg.NodeSelector["pool"] != "sandbox" || cfg.PodPIDsLimit != 256 ||
		cfg.StartTimeout != 3*time.Minute || cfg.MaxLifetime != 2*time.Hour {
		t.Fatalf("config = %+v", cfg)
	}
	cfg.HTTPClient = &http.Client{} // in place of the pod's CA file
	if _, err := kubernetes.New(cfg); err != nil {
		t.Fatalf("the driver refuses the block's config: %v", err)
	}
	if cfg, err := kubernetesConfig(spec.KubernetesSandbox{}, os.Hostname); err != nil || cfg.Namespace != spec.DefaultSandboxNamespace {
		t.Fatalf("defaults: %+v, %v", cfg, err)
	}
	if _, err := kubernetesConfig(b, func() (string, error) { return "", errors.New("no name") }); err == nil {
		t.Fatal("a process without a name was given an owner")
	}
}

// Workspace images are pulled and pinned through a Docker daemon, so the
// kubernetes sandbox takes none: every session runs its image.
func TestAKubernetesSandboxTakesNoWorkspaceImages(t *testing.T) {
	kind, image, registries := "kubernetes", "alpine:3.20", "ghcr.io"
	c := (sandboxFlags{kind: &kind, image: &image, imageRegistries: &registries}).images()
	if c.Default != image || len(c.Registries) != 0 || c.Puller != nil {
		t.Fatalf("images = %+v", c)
	}
}
