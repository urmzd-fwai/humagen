package app

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/urmzd/humagen-sdk/sandbox/isolate"
	"github.com/urmzd/humagen-sdk/sandbox/isolate/docker"
	"github.com/urmzd/humagen-sdk/sandbox/isolate/kubernetes"
	"github.com/urmzd/humagen-sdk/sandbox/isolate/local"

	"github.com/urmzd/humagen-sdk/orchestration/isolation"
	poolleaser "github.com/urmzd/humagen-sdk/orchestration/isolation/isolate"
	"github.com/urmzd/humagen/internal/platform"
	"github.com/urmzd/humagen/pkg/spec"
)

// sandboxFlags say where a run's tools execute (docs/reference/spec.md,
// sandbox).
type sandboxFlags struct {
	kind, runtime, image, connectorsImage, workRoot, host, tlsDir *string
	imageRegistries                                               *string
	insecure                                                      *bool
}

func addSandboxFlags(fs *flag.FlagSet, runtime string, insecure bool) sandboxFlags {
	if runtime == "" {
		runtime = spec.RuntimeGVisor
	}
	return sandboxFlags{
		kind:            fs.String("sandbox", "docker", `where a run's tools execute: "docker", an isolated instance per run; "kubernetes", a pod per run, set in the spec's sandbox block; "local" or "unisolated", on this host, for development only`),
		runtime:         fs.String("sandbox-runtime", runtime, `with -sandbox=docker, the OCI runtime: "runsc" (gVisor) or "runc", which shares the host's kernel and is refused without -sandbox-insecure-development-runtime`),
		insecure:        fs.Bool("sandbox-insecure-development-runtime", insecure, `with -sandbox=docker, accept a runtime that shares the host's kernel, such as runc. For development machines without gVisor, running your own code`),
		image:           fs.String("sandbox-image", spec.DefaultSandboxImage, "with -sandbox=docker or kubernetes, the image a run's shell and files are in"),
		connectorsImage: fs.String("sandbox-connectors-image", "", "with -sandbox=docker, the image stdio MCP servers run in. Empty means -sandbox-image"),
		host:            fs.String("sandbox-host", "", `with -sandbox=docker, a Docker daemon on a sandbox host ("tcp://sandbox:2376", "ssh://user@sandbox" or "unix:///path"), so this server holds no Docker socket. Empty is the local daemon`),
		tlsDir:          fs.String("sandbox-tls-dir", "", "with -sandbox-host, the directory with ca.pem, cert.pem and key.pem; a tcp:// host requires it"),
		imageRegistries: fs.String("sandbox-image-registries", "", `with -sandbox=docker, the registries a workspace may add images of its own from, comma-separated ("ghcr.io,registry.acme.dev"). Empty allows none: every session runs -sandbox-image`),
		workRoot:        fs.String("sandbox-work-root", "", "with -sandbox=docker, the host directory runs' work directories are made in; the Docker daemon must be able to mount it. With -sandbox=local, where instances are made. Empty means the system temporary directory"),
	}
}

// contained reports whether the sandbox the flags name keeps a command away
// from this host: the docker sandbox, on any runtime, or the kubernetes
// sandbox's pods. The local sandbox's instances are host processes, and a
// kind a downstream program adds has made no such promise, so neither lets
// a person run a command of their own.
func (f sandboxFlags) contained() bool {
	kind := strings.TrimSpace(*f.kind)
	return kind == "" || kind == "docker" || kind == "kubernetes"
}

// onHost reports whether the sandbox the flags name runs tools as
// processes of this host, as the local and unisolated sandboxes do: only
// then can a session's agents work in a directory of it (platform
// workdir.go).
func (f sandboxFlags) onHost() bool {
	kind := strings.TrimSpace(*f.kind)
	return kind == "local" || kind == "unisolated"
}

// images is what the flags let workspaces run of their own: with the
// docker sandbox and some registry allowed, images pulled through the same
// Docker daemon the sandbox starts instances on.
func (f sandboxFlags) images() *platform.ImageConfig {
	image := strings.TrimSpace(*f.image)
	if image == "" {
		image = spec.DefaultSandboxImage
	}
	c := &platform.ImageConfig{Default: image, Registries: []string{}}
	// Workspace images are pulled and pinned through a Docker daemon, so
	// only the docker sandbox takes them.
	if kind := strings.TrimSpace(*f.kind); kind != "" && kind != "docker" {
		return c
	}
	for _, r := range strings.Split(*f.imageRegistries, ",") {
		if r = strings.ToLower(strings.TrimSpace(r)); r != "" && !slices.Contains(c.Registries, r) {
			c.Registries = append(c.Registries, r)
		}
	}
	if len(c.Registries) > 0 {
		c.Puller = dockerPuller{host: strings.TrimSpace(*f.host), tlsDir: strings.TrimSpace(*f.tlsDir)}
	}
	return c
}

// openSandbox builds the sandbox the flags name, and what to close on
// shutdown. A docker sandbox that cannot reach its CLI does not stop the
// server: every run's tools fail closed with the reason instead, and the
// reason is logged now.
//
// With the egress slot set to gate, the sandbox's instances go out through
// an egress gate this function starts, and its decisions go to decisions
// (nil drops them).
func openSandbox(ctx context.Context, o Options, l loaded, f sandboxFlags, log *slog.Logger, decisions *egressLog) (isolation.Sandbox, func(), error) {
	none := func() {}
	gateCfg, gated := egressGateOf(l)
	switch kind := strings.TrimSpace(*f.kind); kind {
	case "unisolated":
		if gated {
			log.Warn("egress: the gate is not started: an unisolated sandbox runs tools on this host, with its network")
		}
		return isolation.Sandbox{Name: "unisolated"}, none, nil
	case "local":
		cfg := poolleaser.Config{Image: "local"}
		stop := none
		if gated {
			g, err := startEgress(ctx, gateCfg, decisions, log)
			if err != nil {
				return isolation.Sandbox{}, none, fmt.Errorf("sandbox: local: %w", err)
			}
			cfg.Egress, stop = g.egress, g.stop
		}
		leaser, err := poolleaser.New(local.Driver{Dir: sandboxWorkRoot(*f.workRoot), Log: io.Discard}, cfg)
		if err != nil {
			stop()
			return isolation.Sandbox{}, none, fmt.Errorf("sandbox: local: %w", err)
		}
		log.Warn("sandbox: local: a run's tools execute as host processes with this server's privileges. Use it for development only")
		if gated {
			decisions.from(leaser)
			log.Warn("egress: local: only the proxy variables send a tool to the gate; nothing stops a host process going around it")
			return isolation.Sandbox{Leaser: leaser, Name: "local (not isolated)", Egress: true}, both(closer(leaser), stop), nil
		}
		return isolation.Sandbox{Leaser: leaser, Name: "local (not isolated)"}, closer(leaser), nil
	case "", "docker":
		runtime := strings.TrimSpace(*f.runtime)
		if runtime == "" {
			runtime = spec.RuntimeGVisor
		}
		name := "docker/" + runtime
		host := strings.TrimSpace(*f.host)
		if host != "" {
			name += " on " + host
		}
		var cfg poolleaser.Config
		var classes []platform.ComputerClass
		if l.cfg.System.Spec.Sandbox.Kind == "docker" {
			b, _ := spec.Block[spec.DockerSandbox](l.cfg.System.Spec.Sandbox)
			cfg.Pool = isolate.PoolConfig{Max: b.Max}
			for _, class := range b.ComputerClasses {
				classes = append(classes, platform.ComputerClass(class))
			}
		}
		cfg.Image = *f.image
		if cfg.Image == "" {
			cfg.Image = spec.DefaultSandboxImage
		}
		cfg.ConnectorsImage = *f.connectorsImage
		cfg.Labels = map[string]string{"humagen.deployment": l.cfg.System.Metadata.Name}
		if cfg.Labels["humagen.deployment"] == "" {
			delete(cfg.Labels, "humagen.deployment")
		}
		cfg.Pool.OnError = func(err error) { log.Warn("sandbox: background work failed", "sandbox", name, "error", err) }
		dcfg := docker.Config{
			Runtime:                    runtime,
			InsecureDevelopmentRuntime: *f.insecure,
			Log:                        warnWriter{log: log, sandbox: name},
			WorkRoot:                   sandboxWorkRoot(*f.workRoot),
			Host:                       host,
			TLSDir:                     strings.TrimSpace(*f.tlsDir),
		}
		stop := none
		if gated {
			if err := dockerEgress(gateCfg); err != nil {
				return isolation.Sandbox{}, none, fmt.Errorf("sandbox: docker: %w", err)
			}
			g, err := startEgress(ctx, gateCfg, decisions, log)
			if err != nil {
				return isolation.Sandbox{}, none, fmt.Errorf("sandbox: docker: %w", err)
			}
			// Keep the egress policy on the lease so the Docker driver can refuse proxy networking.
			cfg.Egress, stop = g.egress, g.stop
		}
		d, err := docker.New(dcfg)
		if err != nil {
			// Fail closed, not at start: the server answers, and every
			// tool that needs an instance says why it has none.
			log.Error("sandbox: docker is unavailable: tools that need a sandbox will refuse until it is", "error", err)
			stop()
			return isolation.Sandbox{Leaser: unavailable{err: fmt.Errorf("sandbox %s is unavailable: %w", name, err)}, Name: name}, none, nil
		}
		// Every Docker sandbox starts on demand and has a shared admission limit.
		leaser, err := newImageLeaser(d, cfg)
		if err != nil {
			stop()
			return isolation.Sandbox{}, none, fmt.Errorf("sandbox: docker: %w", err)
		}
		leaser.classes = classes
		leaser.check = dockerDaemon(host, dcfg.TLSDir)
		decisions.from(leaser)
		return isolation.Sandbox{Leaser: leaser, Name: name, Egress: gated}, both(closer(leaser), stop), nil
	case "kubernetes":
		if gated {
			log.Warn("egress: the gate is not started: the kubernetes sandbox gives its pods no route, and none to a gate")
		}
		return openKubernetesSandbox(ctx, l, f, log)
	default:
		if gated {
			log.Warn("egress: the gate is not started: sandbox kind " + kind + " does not take one")
		}
		if l.cfg.System.Spec.Sandbox.Kind == kind {
			leaser, err := build[isolation.Leaser](ctx, o, spec.SlotSandbox, l.cfg.System.Spec.Sandbox)
			if err != nil {
				return isolation.Sandbox{}, none, err
			}
			return isolation.Sandbox{Leaser: leaser, Name: kind}, none, nil
		}
		return isolation.Sandbox{}, none, fmt.Errorf("sandbox: -sandbox=%q is not docker, kubernetes, local or unisolated", kind)
	}
}

// openKubernetesSandbox builds the kubernetes sandbox from the spec's
// block: a pod per run, in the block's namespace, created with this pod's
// service account. Its driver renews this process's owner Lease and sweeps
// orphaned pods until the returned stop runs. A driver that cannot be built
// does not stop the server: every tool that needs an instance refuses with
// the reason, as with docker.
func openKubernetesSandbox(ctx context.Context, l loaded, f sandboxFlags, log *slog.Logger) (isolation.Sandbox, func(), error) {
	none := func() {}
	var b spec.KubernetesSandbox
	if l.cfg.System.Spec.Sandbox.Kind == "kubernetes" {
		b, _ = spec.Block[spec.KubernetesSandbox](l.cfg.System.Spec.Sandbox)
	}
	dcfg, err := kubernetesConfig(b, os.Hostname)
	if err != nil {
		return isolation.Sandbox{}, none, fmt.Errorf("sandbox: kubernetes: %w", err)
	}
	name := "kubernetes/" + dcfg.Namespace
	dcfg.Log = warnWriter{log: log, sandbox: name}
	d, err := kubernetes.New(dcfg)
	if err != nil {
		log.Error("sandbox: kubernetes is unavailable: tools that need a sandbox will refuse until it is", "error", err)
		return isolation.Sandbox{Leaser: unavailable{err: fmt.Errorf("sandbox %s is unavailable: %w", name, err)}, Name: name}, none, nil
	}
	cfg := poolleaser.Config{Image: strings.TrimSpace(*f.image), Resources: isolate.Resources{
		CPUMillis: b.Resources.CPUMillis, MemoryBytes: b.Resources.MemoryBytes, PIDs: b.Resources.PIDs,
		DiskBytes: b.Resources.DiskBytes, WorkBytes: b.Resources.WorkBytes, PersonBytes: b.Resources.PersonBytes,
	}}
	if cfg.Image == "" {
		cfg.Image = spec.DefaultSandboxImage
	}
	cfg.Labels = map[string]string{"humagen.deployment": l.cfg.System.Metadata.Name}
	if cfg.Labels["humagen.deployment"] == "" {
		delete(cfg.Labels, "humagen.deployment")
	}
	cfg.Pool = isolate.PoolConfig{Max: b.Max}
	if cfg.Pool.Max == 0 {
		cfg.Pool.Max = spec.DefaultKubernetesSandboxMax
	}
	cfg.Pool.OnError = func(err error) { log.Warn("sandbox: background work failed", "sandbox", name, "error", err) }
	leaser, err := newImageLeaser(d, cfg)
	if err != nil {
		return isolation.Sandbox{}, none, fmt.Errorf("sandbox: kubernetes: %w", err)
	}
	leaser.check = d.Check
	runCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = d.Run(runCtx, func(err error) {
			log.Warn("sandbox: kubernetes: owner lease or sweep failed", "sandbox", name, "error", err)
		})
	}()
	stop := func() { cancel(); <-done }
	return isolation.Sandbox{Leaser: leaser, Name: name}, both(closer(leaser), stop), nil
}

// kubernetesConfig is the driver's configuration for the spec's block.
// The owner is this process's host name, which Kubernetes sets to the
// pod's name: unique among live pods, and the same after a container
// restart, so the driver removes what the previous container left.
func kubernetesConfig(b spec.KubernetesSandbox, hostname func() (string, error)) (kubernetes.Config, error) {
	owner, err := hostname()
	if err != nil {
		return kubernetes.Config{}, fmt.Errorf("owner: %w", err)
	}
	start, lifetime, err := b.Durations()
	if err != nil {
		return kubernetes.Config{}, err
	}
	namespace := b.Namespace
	if namespace == "" {
		namespace = spec.DefaultSandboxNamespace
	}
	return kubernetes.Config{
		Namespace:                  namespace,
		Owner:                      strings.ToLower(owner),
		RuntimeClass:               b.RuntimeClass,
		InsecureDevelopmentRuntime: b.InsecureDevelopmentRuntime,
		ServiceAccount:             b.ServiceAccount,
		SeccompProfile:             b.SeccompProfile,
		NodeSelector:               b.NodeSelector,
		PodPIDsLimit:               b.PodPIDsLimit,
		UnenforcedPIDs:             b.UnenforcedPIDs,
		StartTimeout:               start,
		MaxLifetime:                lifetime,
	}, nil
}

// sandboxWorkRoot is where runs' work directories are made: dir, or one
// under the user cache directory, which Docker Desktop and Colima share with
// their VM (the system temporary directory on macOS they do not).
func sandboxWorkRoot(dir string) string {
	if dir != "" {
		return dir
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	dir = filepath.Join(cache, "humagen", "sandbox")
	if os.MkdirAll(dir, 0o700) != nil {
		return ""
	}
	return dir
}

// both runs a, then b.
func both(a, b func()) func() {
	return func() { a(); b() }
}

func closer(l interface{ Close(context.Context) error }) func() {
	return func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_ = l.Close(ctx)
	}
}

// warnWriter logs what sandbox writes, such as its warning that a
// runtime shares the host's kernel, as a warning.
type warnWriter struct {
	log     *slog.Logger
	sandbox string
}

func (w warnWriter) Write(p []byte) (int, error) {
	w.log.Warn("sandbox: "+strings.TrimSpace(string(p)), "sandbox", w.sandbox)
	return len(p), nil
}

// unavailable is a sandbox whose driver could not be built: every lease
// fails with why.
type unavailable struct{ err error }

func (u unavailable) Lease(context.Context, isolation.Request) (isolation.Instance, error) {
	return nil, u.err
}

// Check says why the sandbox cannot start an instance: readiness and Health
// ask it (platform/readiness.go).
func (u unavailable) Check(context.Context) error { return u.err }

// dockerDaemon checks that the Docker daemon a sandbox starts instances on
// answers: the sandbox host, else the one the docker CLI's own configuration
// names. It starts nothing.
func dockerDaemon(host, tlsDir string) func(context.Context) error {
	return func(ctx context.Context) error {
		cmd := exec.CommandContext(ctx, "docker", "info", "--format", "{{.ServerVersion}}")
		cmd.Env = os.Environ()
		if host != "" {
			cmd.Env = append(cmd.Env, "DOCKER_HOST="+host)
		}
		if tlsDir != "" {
			cmd.Env = append(cmd.Env, "DOCKER_TLS_VERIFY=1", "DOCKER_CERT_PATH="+tlsDir)
		}
		var stderr strings.Builder
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			why := strings.TrimSpace(stderr.String())
			if i := strings.LastIndex(why, "\n"); i >= 0 {
				why = strings.TrimSpace(why[i+1:])
			}
			if why == "" {
				why = err.Error()
			}
			return fmt.Errorf("the Docker daemon does not answer: %s", why)
		}
		return nil
	}
}
