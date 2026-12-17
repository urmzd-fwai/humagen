// Package app is the humagen command tree and the process's composition root:
// it turns a command line, files and an environment into a running platform.
// The module root package humagen is its public face, so a program that adds
// providers or stores imports it and passes options instead of forking.
package app

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/urmzd/humagen/internal/branding"
	"github.com/urmzd/humagen/internal/console"
	"github.com/urmzd/humagen/internal/dataguard"
	"github.com/urmzd/humagen/internal/egressscope"
	"github.com/urmzd/humagen/internal/httpapi"
	"github.com/urmzd/humagen/internal/legacy"
	"github.com/urmzd/humagen/internal/platform"
	"github.com/urmzd/humagen/internal/ready"
	"github.com/urmzd/humagen/internal/release"
	"github.com/urmzd/humagen/internal/telemetry"
	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/alerts"
	"github.com/urmzd/humagen/pkg/blob"
	"github.com/urmzd/humagen/pkg/call"
	"github.com/urmzd/humagen/pkg/credref"
	"github.com/urmzd/humagen/pkg/knowledge"
	"github.com/urmzd/humagen/pkg/metrics"
	"github.com/urmzd/humagen/pkg/rooms"
	"github.com/urmzd/humagen/pkg/spec"
)

// Version is the build metadata `humagenctl version` reports.
type Version struct {
	Version, Commit, Date string
}

// Options is what a program built on humagen passes to Execute: its build
// metadata and what it adds to the platform. The humagen package fills it.
type Options struct {
	Version Version
	// Changelog is humagen's CHANGELOG.md, which the humagen package embeds. A
	// workspace that sets workspace.release_notes is posted the running
	// release's breaking changes and features from it.
	Changelog string
	// Ext is added to whatever a providers file declares. A name declared
	// by both is an error rather than an override.
	Ext platform.Extensions
	// Blobs replaces the store -storage selects.
	Blobs blob.Store
	// Connections seats connectors the program built itself.
	Connections []platform.Connection
	// Platform, when set, edits the platform's configuration last, after
	// flags and files. It is the escape hatch for a store or a seam no
	// option names yet.
	Platform func(*platform.Config) error
	// Kinds are the kinds a binary registered, by slot and name, that a
	// spec file selects (docs/reference/spec.md).
	Kinds map[string]map[string]Factory

	// ctx, ready and slackDone are for tests: the parent context, a call
	// with the address once the server listens, and a call when a Slack
	// app's supervisor returns.
	ctx       context.Context
	ready     func(addr string)
	slackDone func(tenant string, err error)
	// signals, for tests, stands for the process's SIGTERM and Ctrl-C.
	signals <-chan os.Signal
	// running, for tests, is called with the platform once it runs, in
	// every role.
	running func(*platform.Platform)

	// notes are said once each at start, about an old name in use.
	notes *legacy.Notes
}

const usage = `usage: humagenctl start [-f PATH] [flags]     run the platform here; no file needs no configuration
       humagenctl serve [-f PATH] [flags]     run it as a server: OIDC sign-in, nothing seeded, no questions
       humagenctl worker [-f PATH] [flags]    run only the turns on the shared run queue, with no API (needs -state=postgres)
       humagenctl deploy [-f PATH] [-o DIR]  run it where the spec's deploy says: local, compose or kubernetes
       humagenctl setup                      answer a few questions and write humagen.yaml
       humagenctl install github|slack       register the GitHub or Slack app in your browser and connect it
       humagenctl create github|slack [flags] connect a surface through the API
       humagenctl store list|install|remove  use the agent store through the API
       humagenctl import sessions|skills|agents  bring sessions, skills and agents from other assistants in, through the API
       humagenctl migrate sessions [-apply]  file past work into sessions; a dry run unless -apply
       humagenctl migrate working-blobs -tenant NAME [storage flags] [-apply]  reclaim unreferenced Drive content offline
       humagenctl migrate journal [-apply]   rewrite each journaled request to the request as it was asked; a dry run unless -apply
       humagenctl migrate ownership-inventory -tenant NAME  count legacy sign-in references in a restored Postgres database
       humagenctl config check|print -f PATH check a spec, or print it with every default
       humagenctl config copy-keys           list the console's text branding.copy may replace
       humagenctl slack manifest [flags]     print the Slack app manifest
       humagenctl authz disable-person -tenant TENANT PERSON_ID
       humagenctl authz sync-google-directory -tenant TENANT -customer CUSTOMER_ID -reader READER_SERVICE_ACCOUNT
       humagenctl authz check FILE | authz explain [flags] PERMISSION
       humagenctl version`

// Execute runs the humagen command tree with args (os.Args[1:]) and returns the
// process exit code.
func Execute(o Options, args []string) int {
	return execute(o, args, sys{Environ: os.Environ, Setenv: os.Setenv, Stderr: os.Stderr, Arg0: os.Args[0]})
}

// sys is what execute reads of the process, so a test can give its own.
type sys struct {
	Environ func() []string
	Setenv  func(k, v string) error
	Stderr  io.Writer
	Arg0    string
}

// execute dispatches a Humagen command.
// one set of names.
func execute(o Options, args []string, s sys) int {
	o.notes = legacy.NewNotes(s.Stderr)
	err := run(o, args)
	// Help asked for is printed by the flag set, and is not a failure.
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	if err != nil {
		fmt.Fprintln(s.Stderr, "humagenctl:", err)
		return 1
	}
	return 0
}

func run(o Options, args []string) error {
	if len(args) == 0 {
		return errors.New(usage)
	}
	switch args[0] {
	case "version":
		v := o.Version
		if v.Version == "" {
			v = Version{Version: "dev", Commit: "none", Date: "unknown"}
		}
		fmt.Printf("%s (%s, %s)\n", v.Version, v.Commit, v.Date)
		return nil
	case "authz":
		return runAuthz(args[1:], os.Stdout, os.Getenv)
	case "start":
		return start(o, args[1:], os.Stdin, os.Stdout)
	case "serve":
		// The server: what a container, a chart or a unit file runs. It
		// reads only the files -f names and never asks.
		return serve(o, args[1:], serveDefaults{})
	case "worker":
		// The worker role: the turns on the run queue, beside api
		// processes on the same database.
		return serve(o, args[1:], serveDefaults{role: platform.RoleWorker})
	case "deploy":
		return deployCmd(o, args[1:], os.Stdin, os.Stdout)
	case "setup":
		return setupCmd(o, args[1:], os.Stdin, os.Stdout)
	case "install":
		return installCmd(o, args[1:], os.Stdin, os.Stdout)
	case "create":
		return createCmd(args[1:], os.Stdout)
	case "store":
		return storeCmd(args[1:], os.Stdout)
	case "import":
		return importCmd(args[1:], os.Stdout)
	case "slack":
		return slackCmd(args[1:], os.Stdout)
	case "config":
		return configCmd(o, args[1:], os.Stdout)
	case "migrate":
		return migrateCmd(args[1:], os.Stdout)
	case "help", "-h", "-help", "--help":
		fmt.Println(usage)
		return nil
	default:
		return errors.New(usage)
	}
}

// serveDefaults are what a command changes of serve's own defaults, which
// are a server's: OIDC sign-in, nothing seeded, no file but -f. start signs
// in as the developer, seeds a first run, reads the spec in the config
// directory and takes a model key from its environment. A System document
// sets sign-in over either, and a flag wins over all of them.
type serveDefaults struct {
	// auth is -auth's default. Empty is oidc.
	auth string
	seed bool
	web  string
	// files are read when the command line names none.
	files []string
	// prepare, when set, runs once the command line is known to parse and
	// before any file is read: start's first-run questions. Help, or a flag
	// serve does not know, never reaches it. It runs before serve handles
	// Ctrl-C, so Ctrl-C at a question ends the process.
	prepare func() error
	// notes, when set, is where serve tells the person at a terminal what
	// it chose for them: that it found no console to serve.
	notes io.Writer
	// sandboxRuntime is -sandbox-runtime's default. Empty is runsc.
	sandboxRuntime string
	// sandboxInsecure is -sandbox-insecure-development-runtime's default:
	// whether a runtime that shares the host's kernel, such as runc, is
	// accepted.
	sandboxInsecure bool
	// role, when set, is the only role the command runs as: humagenctl worker
	// is the worker role. A spec's server.role does not change it, and a
	// different -role on the command line is refused.
	role platform.ProcessRole
	// envModels, start's, reads the model key variables
	// (platform.ModelKeyEnv) on a server that listens on loopback: each one
	// set becomes a secret reference the workspace's model providers may
	// name, and when no file declares a model each one set is declared
	// (envModel). Only names are kept, never a key.
	envModels bool
}

func serve(o Options, args []string, d serveDefaults) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	addr := fs.String("addr", "127.0.0.1:8080", "listen address")
	hostWorkdirs := fs.Bool("host-workdirs", true, "let a session name a directory on this host for its agents to work in, as a local server does for the humagen CLI (docs/reference/sessions.md). Only a server on a loopback -addr may: true there unless set false, and false on any other address")
	webhookAddr := fs.String("webhook-addr", "", "optional separate listener exposing only signed connector webhooks")
	metricsAddr := fs.String("metrics-addr", "", "optional separate listener serving this process's metrics at /metrics in the Prometheus text format, with no sign-in (docs/reference/metrics.md). Give it an address only a scraper reaches. Empty serves none")
	roleFlag := fs.String("role", string(platform.RoleAll), `which parts of the platform this process runs: "all", the API and the turns; "api", the API, executing no turns; or "worker", the turns on the run queue, serving nothing. api and worker share the queue, so they need -state=postgres`)
	replicas := fs.Int("replicas", 1, "how many processes the deployment runs on these stores and this bus, servers and workers together (server.replicas). More than one is refused on anything one process keeps to itself: the in-memory bus, memory stores, disk or memory blobs, and an isolated sandbox without execution.isolated_working_files")
	githubLinks := fs.String("github-links", spec.GitHubLinksAuto, `whether GitHub posts link to the console (server.github_links): "auto", only under -auth=oidc at a -public-url with a public address; "always"; or "never"`)
	authDefault := d.auth
	if authDefault == "" {
		authDefault = "oidc"
	}
	requireChatGuard := fs.Bool("require-chat-guard", false, "require a verified data guard decision for every chat request")
	requireEmbeddingGuard := fs.Bool("require-embedding-guard", false, "require a verified data guard decision for every configured embedding provider")
	guardConns := fs.Int("data-guard-max-conns", dataguard.DefaultMaxConns, "the most connections this process holds to the data guard at once, for chat and for embeddings each (data_guard.max_conns); a request past it waits")
	localTailscale := fs.Bool("development-tailscale-sign-in", false, "allow local development sign-in through Tailscale Serve on loopback")
	authMode := fs.String("auth", authDefault, `who may call: "oidc" (or "okta") for SSO; "tailscale" behind local Tailscale Serve; "iap" behind Google Cloud Identity-Aware Proxy; "mock" for the loopback development identity provider; "dev" for a loopback preview with no sign-in`)
	tenant := fs.String("tenant", "default", "tenant every caller is confined to, unless -tenant-claim is set")
	tenantClaim := fs.String("tenant-claim", "", "token claim that carries the caller's tenant")
	groupsClaim := fs.String("groups-claim", "groups", "token claim that lists a person's groups")
	groups := addGroupFlags(fs)
	storage := addStorageFlags(fs)
	sandboxing := addSandboxFlags(fs, d.sandboxRuntime, d.sandboxInsecure)
	stateKind := addStateFlags(fs, os.Getenv)
	// What this process does is counted whether or not anything reads it:
	// the count is what a slow request is logged from.
	counted := metrics.New()
	stateKind.metrics = counted
	mockAddr := fs.String("mock-idp-addr", "127.0.0.1:8081", "with -auth=mock, the loopback address the development identity provider listens on")
	iapAudience := fs.String("iap-audience", "", "with -auth=iap, the aud IAP signs for: /projects/<number>/global/backendServices/<id>. Empty reads HUMAGEN_IAP_AUDIENCE")
	iapDomain := fs.String("iap-domain", "", "with -auth=iap, the only Google Workspace or Cloud Identity domain (the hd claim) let in. Empty lets in whoever IAP lets through")
	mockPersonas := fs.String("mock-personas", "", `with -auth=mock, a JSON file of {"people": [...], "machines": [...]} to sign in as. Empty means the built-in set`)
	publicURL := fs.String("public-url", or(strings.TrimSpace(os.Getenv(publicURLEnv)), "http://localhost:8080"), "where browsers reach this server. The default is $"+publicURLEnv+" when that is set")
	webDir := fs.String("web", d.web, "directory of a built web console to serve")
	entryAgent := fs.String("entry-agent", "humagen", "the workspace's entry agent, which owns each root session that names nobody")
	maxDepth := fs.Int("max-depth", 4, "deepest an agent-to-agent call may land")
	maxFanOut := fs.Int("max-fan-out", 16, "most calls one run may make")
	seed := fs.Bool("seed", d.seed, "create the alert rule a new workspace starts with, on any run that fails")
	personRefsFlag := fs.String("person-refs", "", `how the references each tenant's people may give for their own tool credentials start, with {subject} where each person's subject goes, as "tenant=op://People/{subject}/,keychain:humagen-people-{subject}/;tenant=env:HUMAGEN_PERSON_{subject}_". The server reads them with its own access, so a person may give only their own. A tenant not listed may reference nothing`)
	secretRefsFlag := fs.String("secret-refs", "", `environment variables each tenant's clients may reference as secrets, as "tenant=NAME,NAME;tenant=NAME". A tenant not listed may reference none`)
	agentSpecs := fs.String("agent-specs", "", "comma-separated agent JSON files to register on startup")
	var specFiles files
	fs.Var(&specFiles, "f", "a spec file or directory of System and Platform documents (docs/reference/spec.md); repeatable. Flags win over it")
	workspaceDir := fs.String("workspace", "", "directory agents write their files under. Empty means the user cache directory")
	concurrency := fs.Int("concurrency", 4, "how many runs execute at once; a run that calls another agent needs a second")
	scheduleCatchUp := fs.Duration("schedule-catch-up", spec.DefaultScheduleCatchUp, "how far back a process that becomes the leader fires the schedule occurrences that fell due while no process led, each once; 0 fires none, at most 24h")
	roomCoalesce := fs.Int("room-coalesce-above", rooms.DefaultCoalesceAbove, "readers of one conversation on this server above which each is sent at once only what involves them, and the rest as a page")
	roomTail := fs.Duration("room-tail-interval", rooms.DefaultTailInterval, "how often a large conversation's page is sent")
	roomRate := fs.Int("room-max-runs-per-minute", rooms.DefaultRoomRunsPerMinute, "most runs one conversation starts in any minute")
	personRuns := fs.Int("room-max-runs-per-person", rooms.DefaultPersonRuns, "most runs one person has in flight at once")
	personPosts := fs.Int("room-max-messages-per-person", rooms.DefaultPersonPostsPerMinute, "most messages one person posts in a workspace's threads in any minute; shared by every replica on Postgres stores")
	projectPosts := fs.Int("room-max-messages-per-project", rooms.DefaultProjectPostsPerMinute, "most messages one project, its root included, takes in any minute; shared by every replica on Postgres stores")
	drainGrace := fs.Duration("drain-grace", spec.DefaultDrainGrace, "after SIGTERM, how long runs in flight may finish before what is left is handed back for another process to resume")
	shutdownTimeout := fs.Duration("shutdown-timeout", spec.DefaultShutdownTimeout, "once the drain is over, how long open requests and event streams may take to end")
	busKind := fs.String("bus", "", `the event bus: "memory", for one process, or "postgres", on the stores' database. Empty means postgres with -state=postgres, and memory otherwise`)
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	parent := o.ctx
	if parent == nil {
		parent = context.Background()
	}

	// The command line is checked before anything is asked, read or
	// written, so -h, or a flag misspelled, does only what parsing does.
	if probe(fs, args) != nil {
		return fs.Parse(args)
	}
	// The spec's System document becomes the flags' defaults, so a flag
	// typed on the command line wins over the file.
	paths := scanFiles(args)
	if len(paths) == 0 {
		paths = d.files
		// Asked before serve takes Ctrl-C for itself: a person who presses
		// it at a question has stopped humagen, and nothing is written.
		if d.prepare != nil {
			if err := d.prepare(); err != nil {
				return err
			}
		}
	}
	// The first signal stops a server that is still starting, and drains
	// one that is serving; a second stops it at once.
	ctx, stop := context.WithCancel(parent)
	defer stop()
	sigs := o.signals
	if sigs == nil {
		c := make(chan os.Signal, 2)
		signal.Notify(c, os.Interrupt, syscall.SIGTERM)
		defer signal.Stop(c)
		sigs = c
	}
	var serving atomic.Bool
	drainc := make(chan struct{})
	go func() {
		select {
		case <-sigs:
		case <-ctx.Done():
			return
		}
		if !serving.Load() {
			stop()
			return
		}
		close(drainc)
		select {
		case <-sigs:
			log.Warn("stopping now: runs still in flight are handed back")
			stop()
		case <-ctx.Done():
		}
	}()
	keys := credref.Default
	file, err := loadFiles(ctx, o, paths, keys)
	if err != nil {
		return err
	}
	if err := fs.Parse(append(file.args, args...)); err != nil {
		return err
	}
	workdirs, err := hostWorkdirsOf(*addr, *hostWorkdirs, given(fs, "host-workdirs"))
	if err != nil {
		return err
	}
	if *authMode == "tailscale" && !*localTailscale {
		return errors.New("-auth=tailscale requires -development-tailscale-sign-in for local development; configure IAP or OIDC for deployment sign-in")
	}
	role, err := processRole(*roleFlag, args, d.role)
	if err != nil {
		return err
	}
	if err := spec.CheckGitHubLinks(*githubLinks); err != nil {
		return err
	}
	if *scheduleCatchUp < 0 || *scheduleCatchUp > spec.MaxScheduleCatchUp {
		return fmt.Errorf("-schedule-catch-up %s is outside 0 to %s", *scheduleCatchUp, spec.MaxScheduleCatchUp)
	}
	a2a := file.cfg.System.Spec.Server.A2A
	if err := a2a.Check(*publicURL, *authMode); err != nil {
		return err
	}
	serves := role.Serves()
	// A split role hands turns to other processes through the run queue,
	// which only a shared database holds.
	if role != platform.RoleAll && strings.TrimSpace(*stateKind.kind) != "postgres" {
		return fmt.Errorf("the %s role shares the run queue with other processes; set -state=postgres (or stores.kind: postgres) and $%s", role, postgresURLEnv)
	}
	// Branding's files are read now, so one that is missing fails the start
	// rather than a page.
	brand, err := branding.Load(file.cfg)
	if err != nil {
		return err
	}
	// A release binary carries the console: serve it when neither -web nor
	// the file names one, so a binary on a host needs no other files.
	if serves && *webDir == "" && !given(fs, "web") && console.Embedded() {
		*webDir = embeddedWebDir()
	}
	// Said once every flag is known: a console -web or the file names is
	// served, and one turned off was turned off on purpose.
	if d.notes != nil && serves && *webDir == "" && !given(fs, "web") {
		fmt.Fprintln(d.notes, "humagen: no built console found (run pnpm --filter @humagen/console build, or set HUMAGEN_WEB_DIR); serving the API only")
	}
	getenv := overlay(file.env, os.Getenv)
	// A Slack app calls this server's API, so it needs a credential for the
	// sign-in a flag may have chosen over the file's.
	// A worker serves no API, so it starts no Slack app.
	var slack []*slackApp
	if serves {
		slack = slackApps(file.cfg, keys, getenv)
	}
	for _, app := range slack {
		if err := app.choice.CheckSignIn(*authMode); err != nil {
			return fmt.Errorf("platform %q: surfaces.slack: %w", app.tenant, err)
		}
	}

	// Credentials come from the environment, never from flags: a flag ends up
	// in shell history and in ps output.
	pol, groupRoles, err := loadPolicy(fs, groups, getenv)
	if err != nil {
		return err
	}
	maps.Copy(groupRoles, file.roles)
	primarySignIn := *authMode == "iap" || *authMode == "oidc" || *authMode == "okta"
	if primarySignIn {
		explicit := len(file.roles) > 0
		fs.Visit(func(f *flag.Flag) { explicit = explicit || strings.HasSuffix(f.Name, "-group") })
		if err := checkPersonPolicy(pol, explicit); err != nil {
			return err
		}
		groupRoles = nil
	}
	ac := authConfig{
		mode: *authMode, addr: *addr, publicURL: *publicURL,
		tenant: *tenant, tenantClaim: *tenantClaim, groups: *groupsClaim,
		policy: pol, groupRoles: groupRoles,
		mockAddr: *mockAddr, mockPersonas: *mockPersonas,
		iapAudience: *iapAudience, iapDomain: *iapDomain,
		getenv: getenv, log: log,
	}
	// Sign-in is for callers of the API, which a worker does not serve.
	var authn *httpapi.Authn
	if serves {
		var stopAuthn func()
		if authn, stopAuthn, err = newAuthn(ctx, ac); err != nil {
			return err
		}
		defer stopAuthn()
		// Mint credentials for the Slack apps configured to use the loopback listener.
		if err := mintSlackCredentials(*authMode, authn, slack); err != nil {
			return err
		}
	}

	refs, err := secretRefs(*secretRefsFlag, *tenant, getenv)
	if err != nil {
		return err
	}
	// On this machine alone, start takes model keys from its environment:
	// the workspace may name each one set, and with no model declared each
	// one set is declared, so its agents answer.
	var keyed []string
	if d.envModels && loopback(*addr) {
		keyed = modelKeysSet(getenv)
		for _, name := range keyed {
			if !slices.Contains(refs[*tenant], name) {
				refs[*tenant] = append(refs[*tenant], name)
			}
		}
	}
	models := file.cfg
	if len(keyed) > 0 && !declaresModels(file.cfg) {
		declared := make([]spec.Model, 0, len(keyed))
		for _, v := range keyed {
			declared = append(declared, envModel(v))
		}
		models = withModels(file.cfg, *tenant, declared)
		if d.notes != nil {
			// The keys are read in the built-in chain's order, so agents
			// answer on the first and fall back to the rest.
			fmt.Fprintf(d.notes, "humagen: agents answer on %s, its key read from $%s when used\n", declared[0].Name, keyed[0])
			for i, m := range declared[1:] {
				fmt.Fprintf(d.notes, "humagen: %s is declared too, its key read from $%s when used\n", m.Name, keyed[i+1])
			}
		}
	}
	people, err := personRefs(*personRefsFlag)
	if err != nil {
		return err
	}
	blobs := o.Blobs
	if blobs == nil {
		if blobs, err = openBlobs(ctx, o, file, storage, getenv); err != nil {
			return err
		}
	}
	// Where each run's tools execute, and the egress gate's decisions,
	// audited once the platform is up.
	egressDecisions := newEgressLog(log)
	sbx, closeSandbox, err := openSandbox(ctx, o, file, sandboxing, log, egressDecisions)
	if err != nil {
		return err
	}
	defer closeSandbox()
	guardURL := getenv("HUMAGEN_DATA_GUARD_URL")
	guardedEmbedding := *requireEmbeddingGuard || primarySignIn || guardURL != ""
	var embedder *dataguard.Embedding
	var unprotectedEmbedder knowledge.Embedder
	if *guardConns < 1 || *guardConns > dataguard.MaxConns {
		return fmt.Errorf("-data-guard-max-conns=%d is outside 1 to %d", *guardConns, dataguard.MaxConns)
	}
	if guardedEmbedding {
		embedder, err = openProtectedEmbedder(ctx, file, getenv, dataguard.WithMaxConns(*guardConns))
	} else {
		unprotectedEmbedder, err = openUnprotectedEmbedder(ctx, o, file, getenv)
	}
	if err != nil {
		return err
	}
	guardedChat := *requireChatGuard || guardURL != "" || primarySignIn
	blockVoice := guardedChat || *requireEmbeddingGuard
	transcriber, live, err := openVoice(ctx, o, file, keys, blockVoice)
	if err != nil {
		return err
	}
	connectors, err := openConnectors(ctx, o, file.cfg)
	if err != nil {
		return err
	}
	// Model and tool providers: the spec's Platform documents for the common
	// cases, options for the rest. Keys are references, read when used.
	// Every failed model call is logged and counted, so a turn that falls
	// back to its next model is seen (modelWatch).
	var scopePlatform atomic.Pointer[platform.Platform]
	var watch *platform.ModelFactories
	var protectedChat *platform.ProtectedChat
	modelKinds := platform.ModelKinds{Probe: workspaceProbe}
	if guardedChat {
		var client *dataguard.Client
		if guardURL != "" {
			client, err = dataguard.NewClient(guardURL, getenv("HUMAGEN_DATA_GUARD_TLS"), dataguard.WithMaxConns(*guardConns))
			if err != nil {
				return err
			}
		}
		protectedChat = platform.NewProtectedChat(client, func(ctx context.Context) egressscope.Scope { return scopePlatform.Load().ModelEgressScope(ctx) }, log, counted)
	} else {
		watch = platform.NewUnprotectedModels(log, counted)
		modelKinds.Build, modelKinds.BuildNative = watch.WorkspaceModel, watch.WorkspaceNativeModel
	}
	if guardedChat && (len(o.Ext.Providers) != 0 || len(o.Ext.Native) != 0) {
		return fmt.Errorf("model: custom providers lack a guarded transport")
	}
	fromFile, err := fileExtensions(ctx, o, models, keys, watch, protectedChat)
	if err != nil {
		return err
	}
	ext, err := fromFile.Merge(o.Ext)
	if err != nil {
		return err
	}
	if ext.Resolver == nil {
		ext.Resolver = keys.MCP()
	}
	// Every store, the agent registry and the run ledger: memory, or the one
	// Postgres the spec or $HUMAGEN_POSTGRES_URL names.
	backends, releaseState, checks, err := openState(ctx, stateKind, getenv, log, ext.ProviderNames()...)
	if err != nil {
		return err
	}
	defer releaseState()
	broker, err := openBus(ctx, o, file, *busKind, backends)
	if err != nil {
		return err
	}
	if err := checkReplicas(*replicas, opened{
		broker: broker, state: backends.State, blobs: blobs, sandbox: sbx,
		isolatedWorkingFiles: file.cfg.System.Spec.Execution.IsolatedWorkingFiles,
	}); err != nil {
		return err
	}
	// A bus that can say whether it is connected is asked too.
	if b, ok := broker.(interface{ Ping(context.Context) error }); ok {
		checks = append(checks, ready.Check{Name: "bus", Probe: b.Ping})
	}
	// Under IAP sign-in nobody can sign in without a fresh key set from
	// Google, so readiness waits for one; liveness does not.
	if authn != nil && *authMode == "iap" {
		checks = append(checks, ready.Check{Name: "iap-keys", Probe: authn.SignInReady})
	}
	gate := ready.New(log, checks...)
	// One connection holds this process's elections: the leadership and
	// every Slack app's lease.
	elections, err := openSession(stateKind, getenv)
	if err != nil {
		return err
	}
	defer func() { _ = elections.Close() }()
	elector := openLeader(elections, log)
	connectionAuth, err := connectionAuthorization(ctx, file.cfg.System, keys, getenv, log)
	if err != nil {
		return err
	}
	githubInstall, err := githubInstallation(ctx, file.cfg.System, keys)
	if err != nil {
		return err
	}
	tracePipelines, err := telemetry.Open(ctx, file.cfg.System.Spec.Telemetry, keys, serves, role.Executes())
	if err != nil {
		return err
	}
	defer func() {
		if err := tracePipelines.Close(); err != nil {
			log.Warn("telemetry could not finish exporting", "error", err)
		}
	}()
	checkoutLimits, err := file.cfg.System.Spec.Checkouts.Limits()
	if err != nil {
		return err
	}
	sessionAccess := make(map[string]*spec.SessionAccess)
	for _, workspace := range file.cfg.Platforms {
		if access := workspace.Spec.Workspace.SessionAccess; access != nil {
			sessionAccess[workspace.Metadata.Name] = access
		}
	}
	cfg := platform.Config{
		Checkouts:            checkoutLimits,
		SessionAccess:        sessionAccess,
		RequirePrimaryPerson: primarySignIn,
		A2APeers:             file.cfg.System.Spec.A2APeers,
		A2ACredentials:       keys,
		AgentTracing:         tracePipelines.Agents,
		PublicURL:            *publicURL,
		GitHubLinks:          spec.GitHubLinksPublished(*githubLinks, *authMode, *publicURL),
		ConnectionAuth:       connectionAuth,
		GitHubInstall:        githubInstall,
		Email:                emailConfiguration(file.cfg.System, *publicURL, keys),
		Wording:              brand.Wording,
		Backends:             backends,
		// A client may keep its secrets in this process's environment, under
		// the names the operator gave its tenant.
		Env:        os.LookupEnv,
		SecretRefs: refs,
		// People's own tool credentials: references from where the
		// operator allows, values where the workspace keeps them.
		CredentialRefs:   people,
		CredentialValues: personValues(file.cfg),
		EntryAgent:       *entryAgent,
		Limits:           call.Limits{MaxDepth: *maxDepth, MaxFanOut: *maxFanOut},
		Log:              log,
		// Agents run only on a provider someone set up: the ones this
		// spec declares, and each workspace's own, which its
		// administrators add in the console.
		ConfiguredModelsOnly: true,
		ShipBuiltins:         true,
		ModelKinds:           modelKinds,
		DeclaredKinds:        declaredKinds(models),
		Blobs:                blobs,
		Embedder:             embedder,
		UnprotectedEmbedder:  unprotectedEmbedder,
		Speech:               transcriber,
		Live:                 live,
		Connectors:           connectors,
		Bus:                  broker,
		Workspace:            *workspaceDir,
		Sandbox:              sbx,
		IsolatedWorkingFiles: file.cfg.System.Spec.Execution.IsolatedWorkingFiles,
		EventPartitions:      file.cfg.System.Spec.Execution.EventPartitions,
		MemorySearchCache:    file.cfg.System.Spec.Memory.SearchCacheBytes,
		SandboxContained:     sandboxing.contained(),
		HostWorkdirs:         workdirs,
		SandboxOnHost:        sandboxing.onHost(),
		SandboxImages:        sandboxing.images(),
		Concurrency:          *concurrency,
		ScheduleCatchUp:      *scheduleCatchUp,
		MaintenanceWorkers:   file.cfg.System.Spec.Maintenance.Workers,
		Role:                 role,
		Leader:               elector,
		// How a conversation with many readers is read and admitted.
		Rooms: rooms.Config{CoalesceAbove: *roomCoalesce, TailInterval: *roomTail, RoomRunsPerMinute: *roomRate, PersonRuns: *personRuns,
			PersonPostsPerMinute: *personPosts, ProjectPostsPerMinute: *projectPosts},
		Ext: ext,
		// What a person a client's own connector maps holds: the roles
		// the policy grants their subject, as for every other caller.
		Policy: pol,
		// How long each workspace's inbox keeps what was settled.
		InboxRetention: inboxRetention(file.cfg),
		// How many records each workspace's audit logs keep.
		AuditRecords:     file.cfg.System.Spec.Audit.MaxRecords,
		ReadAuditRecords: file.cfg.System.Spec.Audit.MaxReadRecords,
		ShardAuditCounts: file.cfg.System.Spec.Audit.ShardCounts,
		// When each workspace archives or deletes sessions nobody touched,
		// and how long runs stay in its run index; and how long the run
		// ledger keeps a run after it ended.
		Retention:       historyRetention(file.cfg),
		LedgerRetention: ledgerRetention(file.cfg.System),
		// The mention kinds each workspace declares.
		MentionKinds: mentionKinds(file.cfg),
		// How much each workspace holds.
		WorkspaceLimits: workspaceLimits(file.cfg),
	}
	if len(o.Connections) > 0 {
		conns := o.Connections
		cfg.Connections = func(wire.AgentStore) ([]platform.Connection, error) { return conns, nil }
	}
	if o.Platform != nil {
		if err := o.Platform(&cfg); err != nil {
			return err
		}
	}
	// A protected embedder is the concrete wrapper constructed above. Extensions
	// may turn it off, but cannot replace it with a different transport.
	if guardedEmbedding && cfg.Embedder != nil && cfg.Embedder != embedder {
		return fmt.Errorf("knowledge.embedder: custom platform embedder lacks the deployment guard")
	}
	if guardedChat && (len(cfg.AgentOptions) != 0 || cfg.Runtime != nil) {
		return fmt.Errorf("model: custom turn execution lacks a guarded transport")
	}
	if protectedChat != nil {
		cfg.ProtectedChat = protectedChat
	}
	cfg.RequireEmbeddingGuard = cfg.RequireEmbeddingGuard || guardedEmbedding
	cfg.RequirePrimaryPerson = cfg.RequirePrimaryPerson || primarySignIn
	cfg.BlockVoiceEgress = cfg.BlockVoiceEgress || blockVoice
	p, err := platform.New(cfg)
	if err != nil {
		return err
	}
	scopePlatform.Store(p)
	defer func() { _ = p.Close() }()
	go egressDecisions.run(ctx, p)
	for _, path := range list(*agentSpecs) {
		raw, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("agent spec %s: %w", path, err)
		}
		var spec wire.AgentSpec
		if err := json.Unmarshal(raw, &spec); err != nil {
			return fmt.Errorf("agent spec %s: %w", path, err)
		}
		if spec.Model == "YOUR_MODEL_ID" {
			spec.Model = os.Getenv("HUMAGEN_AGENT_MODEL")
		}
		if spec.Model == "" {
			return fmt.Errorf("agent spec %s needs a model or HUMAGEN_AGENT_MODEL", path)
		}
		if err := checkNewAgentName(ctx, p, *tenant, spec.Name); err != nil {
			return fmt.Errorf("agent spec %s: %w", path, err)
		}
		if err := registerFlagSpec(ctx, p, *tenant, spec, log); err != nil {
			return fmt.Errorf("agent spec %s: %w", path, err)
		}
	}
	if err := seedClients(ctx, p, *tenant, getenv, true); err != nil {
		return err
	}
	if *seed {
		if err := seedWorkspace(ctx, p, *tenant); err != nil {
			return err
		}
	}
	if err := applyPlatforms(ctx, p, file.cfg, log); err != nil {
		return err
	}
	// A Slack app is told which client it is only once the record that
	// makes it act for the people the file maps is in place.
	slackClients, err := applySlackClients(ctx, p, file.cfg, *authMode, log)
	if err != nil {
		return err
	}
	for _, app := range slack {
		app.client = slackClients[app.tenant]
		p.BindSlackRelay(app.tenant, app.choice.Team, app.client, func(ctx context.Context) (string, error) { return app.keys.Resolve(ctx, app.choice.BotToken.Ref) })
	}
	noteSlackPeople(p, o.notes)
	postReleaseNotes(p, file.cfg, release.Running(o.Version.Version), o.Changelog, log)
	// After the agents, so an agent the file or the seed names keeps its
	// name and a person whose handle would be it gets a suffix.
	if primarySignIn && authn != nil {
		authn.UsePrimarySignIn(p.People)
	}
	// A browser's sign-in is kept where every server process reads it, so
	// a deploy, a restart or another replica does not sign anyone out.
	if authn != nil {
		authn.KeepSignInsIn(p.SharedState())
	}
	seeGranted(p, *tenant, ac.claimed(), pol, log)
	extensions, err := fileRunners(ctx, o, file.cfg)
	if err != nil {
		return err
	}

	log.Info("process", "role", role, "serves_api", serves, "executes_turns", role.Executes())
	errc := make(chan error, 8)
	ran := make(chan struct{})
	go func() { defer close(ran); errc <- p.Run(ctx) }()
	if o.running != nil {
		o.running(p)
	}
	// The listeners, sign-in's clients and the seed are the API's. A worker
	// runs the platform's loops, the turns among them, and the extensions,
	// and listens on nothing; it stops through the same path as a server.
	var srv, ingress, scrape, machines *http.Server
	// The API's sockets are bound before anything listens, the metrics too,
	// so a failure leaves nothing open.
	var ln, mln net.Listener
	if serves {
		if ln, mln, err = bindListeners(*addr, slices.ContainsFunc(slack, func(app *slackApp) bool { return app.token != "" }), net.Listen); err != nil {
			return err
		}
	}
	// A worker has metrics too: its statements and its pool.
	if *metricsAddr != "" {
		mux := http.NewServeMux()
		mux.Handle("GET /metrics", counted.Handler())
		scrape = &http.Server{Addr: *metricsAddr, Handler: mux, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 1 << 16}
		go func() {
			log.Info("metrics listening", "addr", *metricsAddr)
			if err := scrape.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
				errc <- err
			}
		}()
	}
	if serves {
		public, machine := (&httpapi.Server{P: p, Authn: authn, Log: log, WebDir: *webDir, Branding: brand, Ready: gate, StateBackend: stateKind.backend(), Metrics: counted, A2A: a2a, A2APublicURL: *publicURL}).Handlers()
		srv = &http.Server{
			Addr:              *addr,
			Handler:           tracePipelines.HTTP(public),
			ReadHeaderTimeout: 5 * time.Second,
			ReadTimeout:       15 * time.Second,
			WriteTimeout:      30 * time.Second,
			IdleTimeout:       2 * time.Minute,
			MaxHeaderBytes:    1 << 16,
		}

		if *webhookAddr != "" {
			ingress = &http.Server{Addr: *webhookAddr, Handler: tracePipelines.HTTP(p.IngressHandler()), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 1 << 16}
			go func() {
				log.Info("webhook ingress listening", "addr", *webhookAddr)
				if err := ingress.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
					errc <- err
				}
			}()
		}
		go func() {
			log.Info("listening", "addr", ln.Addr().String(), "auth", *authMode, "tenant", *tenant)
			if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
				errc <- err
			}
		}()
		if mln != nil {
			machines = &http.Server{
				Handler:           tracePipelines.HTTP(machine),
				ReadHeaderTimeout: 5 * time.Second,
				ReadTimeout:       15 * time.Second,
				WriteTimeout:      30 * time.Second,
				IdleTimeout:       2 * time.Minute,
				MaxHeaderBytes:    1 << 16,
			}
			go func() {
				log.Info("machine listener", "addr", mln.Addr().String())
				if err := machines.Serve(mln); !errors.Is(err, http.ErrServerClosed) {
					errc <- err
				}
			}()
		}
		if o.ready != nil {
			o.ready(ln.Addr().String())
		}
		// Each Slack app is a client of this server, started once it listens.
		// One that cannot start is logged and left off: the server, the console
		// and every other surface keep running without it. A Slack app holds
		// one Socket Mode connection per deployment, so it runs on the
		// replica that holds its lease, and moves when that replica stops.
		var slackHeld atomic.Int32
		for _, app := range slack {
			go func() {
				appURL := "http://" + ln.Addr().String()
				if app.token != "" {
					appURL = "http://" + mln.Addr().String()
				}
				key := app.leaseKey()
				lease := openLease(elections, log, key, func() time.Duration {
					return time.Duration(slackHeld.Load()) * slackLeaseDelay
				})
				err := runLeased(ctx, lease, &slackHeld, log, key, func(ctx context.Context) error {
					return app.run(ctx, appURL, *publicURL, log)
				})
				if err != nil {
					log.Error("slack app is off", "tenant", app.tenant, "error", err)
				}
				if o.slackDone != nil {
					o.slackDone(app.tenant, err)
				}
			}()
		}
	}
	runExtensions(ctx, extensions, errc)

	serving.Store(true)
	gate.Started()

	select {
	case err = <-errc:
	case <-ctx.Done():
	case <-drainc:
		drainPlatform(ctx, p, gate, *drainGrace, log)
	}
	shutdown, cancel := context.WithTimeout(context.Background(), *shutdownTimeout)
	defer cancel()
	if srv != nil {
		_ = srv.Shutdown(shutdown)
	}
	if ingress != nil {
		_ = ingress.Shutdown(shutdown)
	}
	if machines != nil {
		_ = machines.Shutdown(shutdown)
	}
	if scrape != nil {
		_ = scrape.Shutdown(shutdown)
	}
	// The platform writes what it has not written yet as it stops, so the
	// state it keeps is let go only after.
	stop()
	<-ran
	return err
}

// bindListeners binds the listener at addr and, when machines is set, the
// machine listener on a loopback port the system picks. Both are bound before
// either serves; if the second cannot be, the first is closed.
func bindListeners(addr string, machines bool, listen func(network, addr string) (net.Listener, error)) (ln, mln net.Listener, err error) {
	if ln, err = listen("tcp", addr); err != nil {
		return nil, nil, err
	}
	if !machines {
		return ln, nil, nil
	}
	if mln, err = listen("tcp", "127.0.0.1:0"); err != nil {
		_ = ln.Close()
		return nil, nil, fmt.Errorf("machine listener: %w", err)
	}
	return ln, mln, nil
}

// drainPlatform takes the process out of rotation and stops it taking new
// work, then waits up to grace, or until ctx ends, for the runs it holds to
// finish. What is still held when it returns is released as the platform
// stops, uncharged, for another process to resume.
func drainPlatform(ctx context.Context, p *platform.Platform, gate *ready.Gate, grace time.Duration, log *slog.Logger) {
	gate.Drain()
	p.Drain()
	log.Info("draining: no new turns; waiting for runs in flight (signal again to stop now)", "in_flight", p.InFlight(), "grace", grace)
	wait, cancel := context.WithTimeout(ctx, grace)
	defer cancel()
	if err := p.WaitIdle(wait); err != nil {
		log.Warn("drain grace is over: handing back runs still in flight", "in_flight", p.InFlight())
		return
	}
	log.Info("drained: no runs in flight")
}

// runExtensions runs each extension beside the platform until ctx ends. One
// that fails stops the process through errc.
func runExtensions(ctx context.Context, extensions []Extension, errc chan<- error) {
	for _, x := range extensions {
		go func() {
			if err := x.Run(ctx); err != nil && ctx.Err() == nil {
				errc <- err
			}
		}()
	}
}

// processRole is the role a process runs as: fixed, when the command is one
// role (humagenctl worker), else what -role or the spec says. A -role on the
// command line that contradicts the command is refused rather than ignored.
func processRole(flagValue string, args []string, fixed platform.ProcessRole) (platform.ProcessRole, error) {
	if fixed == "" {
		return platform.ParseProcessRole(flagValue)
	}
	if v, ok := commandLineFlag(args, "role"); ok && v != string(fixed) {
		return "", fmt.Errorf("-role=%s: this command runs the %s role; use humagenctl serve -role=%s", v, fixed, v)
	}
	return fixed, nil
}

// commandLineFlag is the value of -name as typed in args, before any "--".
func commandLineFlag(args []string, name string) (string, bool) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			break
		}
		if !strings.HasPrefix(a, "-") {
			continue
		}
		n, val, hasVal := strings.Cut(strings.TrimLeft(a, "-"), "=")
		if n != name {
			continue
		}
		if hasVal {
			return val, true
		}
		if i+1 < len(args) {
			return args[i+1], true
		}
		return "", true
	}
	return "", false
}

// hostWorkdirsOf is whether sessions may name a directory on this host for
// their agents to work in: on a loopback address, unless -host-workdirs
// says false; on any other address never, and asking for it there is an
// error, so a server others reach cannot be pointed at its own files.
func hostWorkdirsOf(addr string, asked, given bool) (bool, error) {
	if !loopback(addr) {
		if given && asked {
			return false, fmt.Errorf("-host-workdirs needs a loopback -addr such as 127.0.0.1:8080; %s is reached from other machines, so its sessions do not run agents in a directory of this host", addr)
		}
		return false, nil
	}
	if given {
		return asked, nil
	}
	return true, nil
}

// loopback reports whether addr can only be reached from this machine.
func loopback(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// seedWorkspace is what every first run of humagenctl start begins with, the
// questions asked or not: one alert rule, so a failure shows up somewhere
// before anyone configures alerts. It creates no project and no agent: the
// workspace's own agents are the platform's, and run once a provider is set
// up.
func seedWorkspace(_ context.Context, p *platform.Platform, tenant string) error {
	err := p.Alerts.AddRule(tenant, alerts.Rule{Name: "any-run-fails", Kind: alerts.RunFailed, Severity: alerts.Critical, CreatedBy: "seed"})
	if err != nil && !errors.Is(err, alerts.ErrExists) {
		return fmt.Errorf("seed alert rule: %w", err)
	}
	return nil
}
