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
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/urmzd/humagen-sdk/orchestration/bus"
	"github.com/urmzd/humagen-sdk/orchestration/event"
	"github.com/urmzd/humagen-sdk/orchestration/isolation"
	"github.com/urmzd/humagen-sdk/orchestration/runtime"
	"github.com/urmzd/humagen-sdk/orchestration/turn/native"
	"github.com/urmzd/humagen/pkg/toolprovider"

	"github.com/urmzd/humagen/internal/legacy"
	"github.com/urmzd/humagen/internal/platform"
	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/blob"
	"github.com/urmzd/humagen/pkg/clients"
	"github.com/urmzd/humagen/pkg/credref"
	"github.com/urmzd/humagen/pkg/projects"
	"github.com/urmzd/humagen/pkg/settings"
	"github.com/urmzd/humagen/pkg/spec"
	"github.com/urmzd/humagen/pkg/state"
)

// Factory builds a registered kind from its block. What it returns depends on
// the slot: a blob.Store for blobs, a bus.Bus for bus, an
// native.ProviderFunc for models, a runtime.Catalog for tools, and an
// Extension for extensions.
type Factory func(ctx context.Context, block json.RawMessage) (any, error)

// Extension is a process-wide part a binary registered, run beside the
// server until ctx ends.
type Extension interface {
	Run(ctx context.Context) error
}

// kinds is the registered kinds as the spec checks them.
func (o Options) kinds() spec.Kinds {
	k := spec.Kinds{}
	for slot, byName := range o.Kinds {
		k[slot] = slices.Sorted(maps.Keys(byName))
	}
	return k
}

// build makes a registered kind and checks it is what its slot takes.
func build[T any](ctx context.Context, o Options, slot string, s spec.Slot) (T, error) {
	var zero T
	f := o.Kinds[slot][s.Kind]
	if f == nil {
		return zero, fmt.Errorf("%s: kind %q is not registered", slot, s.Kind)
	}
	v, err := f(ctx, s.Block)
	if err != nil {
		return zero, fmt.Errorf("%s %s: %w", slot, s.Kind, err)
	}
	t, ok := v.(T)
	if !ok {
		return zero, fmt.Errorf("%s %s: the factory returned %T, which a %s slot does not take", slot, s.Kind, v, slot)
	}
	return t, nil
}

// files is a repeatable -f.
type files []string

func (f *files) String() string     { return strings.Join(*f, ",") }
func (f *files) Set(v string) error { *f = append(*f, v); return nil }

// scanFiles finds the -f values in args before they are parsed, since what
// the files say becomes the other flags' defaults.
func scanFiles(args []string) []string {
	var out []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			break
		}
		name, val, hasVal := strings.Cut(strings.TrimLeft(a, "-"), "=")
		if !strings.HasPrefix(a, "-") || name != "f" {
			continue
		}
		if hasVal {
			out = append(out, val)
		} else if i+1 < len(args) {
			out = append(out, args[i+1])
			i++
		}
	}
	return out
}

// loaded is what the files said, resolved for serve.
type loaded struct {
	cfg spec.Config
	// args are the System's flags, put ahead of the command line's so a flag
	// typed wins.
	args []string
	// env are values the server reads from its environment, here from the
	// file's references, resolved at start.
	env map[string]string
	// roles maps more identity provider groups to roles than the flags can.
	roles map[string]auth.Role
	// any reports whether any document was read.
	any bool
}

// loadFiles reads paths and turns the System document into serve's terms.
func loadFiles(ctx context.Context, o Options, paths []string, keys credref.Resolver) (loaded, error) {
	l := loaded{env: map[string]string{}, roles: map[string]auth.Role{}}
	if len(paths) == 0 {
		return l, nil
	}
	cfg, err := loadSpec(o, paths...)
	if err != nil {
		return l, err
	}
	if err := cfg.Check(o.kinds()); err != nil {
		return l, err
	}
	l.cfg, l.any = cfg, true
	// The stores' default comes from $HUMAGEN_POSTGRES_URL, so the file sets
	// -state only when it says. The bus follows the stores (openBus), so
	// the file sets -bus only when it says too: a default of memory here
	// would leave replicas on $HUMAGEN_POSTGRES_URL each on a bus of its
	// own, and a run's events would reach only the process that ran it.
	declaredStores := cfg.System.Spec.Stores.Kind
	declaredBus := cfg.System.Spec.Bus.Kind
	// The same for -public-url, whose default comes from $HUMAGEN_PUBLIC_URL:
	// the file's own default would hide the variable behind localhost.
	declaredPublicURL := cfg.System.Spec.Server.PublicURL
	sys := cfg.System
	sys.Defaults()
	sp := sys.Spec
	set := func(name, v string) {
		if v != "" {
			l.args = append(l.args, "-"+name+"="+v)
		}
	}
	secret := func(env string, r *spec.Ref) error {
		if !r.Set() {
			return nil
		}
		v, err := keys.Resolve(ctx, r.Ref)
		if err != nil {
			return fmt.Errorf("%s: %w", env, err)
		}
		l.env[env] = v
		return nil
	}
	set("addr", sp.Server.Addr)
	set("public-url", declaredPublicURL)
	set("webhook-addr", sp.Server.WebhookAddr)
	set("metrics-addr", sp.Server.MetricsAddr)
	set("drain-grace", sp.Server.DrainGrace)
	set("shutdown-timeout", sp.Server.ShutdownTimeout)
	set("role", sp.Server.Role)
	set("replicas", strconv.Itoa(sp.Server.Replicas))
	set("github-links", sp.Server.GitHubLinks)
	if w := sp.Server.HostWorkdirs; w != nil {
		set("host-workdirs", strconv.FormatBool(*w))
	}
	if !sp.Server.Console.On() {
		l.args = append(l.args, "-web=")
	} else if d := sp.Server.Console.Dir; d != "" && d != "auto" {
		set("web", d)
	}

	// A System document sets sign-in, dev when it names none, as it sets
	// every field. Platform documents alone leave the command's own: dev for
	// start, oidc for serve.
	if !reflect.DeepEqual(cfg.System, spec.System{}) {
		set("auth", sp.Auth.Kind)
	}
	switch sp.Auth.Kind {
	case "oidc":
		b, _ := spec.Block[spec.OIDC](sp.Auth.Slot)
		l.env["HUMAGEN_OIDC_ISSUER"], l.env["HUMAGEN_OIDC_CLIENT_ID"], l.env["HUMAGEN_OIDC_AUDIENCE"] = b.Issuer, b.ClientID, b.Audience
		if err := secret("HUMAGEN_OIDC_CLIENT_SECRET", b.ClientSecret); err != nil {
			return l, err
		}
	case "iap":
		b, _ := spec.Block[spec.IAP](sp.Auth.Slot)
		set("iap-audience", b.Audience)
		set("iap-domain", b.Domain)
	case "mock":
		b, _ := spec.Block[spec.Mock](sp.Auth.Slot)
		set("mock-idp-addr", b.Addr)
		set("mock-personas", b.Personas)
	}
	if t := sp.Auth.Tenant; t.Claim != "" {
		set("tenant-claim", t.Claim)
	} else {
		set("tenant", t.Fixed)
	}
	set("groups-claim", sp.Auth.Groups.Claim)
	for role, groups := range sp.Auth.Groups.Roles {
		r := auth.Role(role)
		if !slices.Contains([]auth.Role{auth.Admin, auth.Manager, auth.Operator, auth.Viewer}, r) {
			return l, fmt.Errorf("system: auth.groups.roles: %q is not a role (admin, manager, operator, viewer)", role)
		}
		for _, g := range groups {
			l.roles[g] = r
		}
	}
	if sp.Auth.PolicyFile != "" {
		l.env[policyEnv] = sp.Auth.PolicyFile
	}

	switch sp.Blobs.Kind {
	case "disk":
		b, _ := spec.Block[spec.Disk](sp.Blobs)
		set("storage", "disk")
		set("storage-dir", b.Dir)
	case "memory":
		set("storage", "memory")
	case "s3":
		b, _ := spec.Block[spec.S3](sp.Blobs)
		set("storage", "s3")
		set("s3-bucket", b.Bucket)
		set("s3-region", b.Region)
		set("s3-endpoint", b.Endpoint)
		set("s3-prefix", b.Prefix)
		if b.PathStyle {
			set("s3-path-style", "true")
		}
		if err := secret(s3AccessEnv, b.AccessKey); err != nil {
			return l, err
		}
		if err := secret(s3SecretEnv, b.SecretKey); err != nil {
			return l, err
		}
	case "gcs":
		b, _ := spec.Block[spec.GCS](sp.Blobs)
		set("storage", "gcs")
		set("gcs-bucket", b.Bucket)
		set("gcs-prefix", b.Prefix)
		set("gcs-endpoint", b.Endpoint)
	}
	if e := sp.Knowledge.Embedder; e.Kind == "openai" {
		b, _ := spec.Block[spec.OpenAIEmbedder](e)
		if err := secret(embedderKeyEnv, b.Key); err != nil {
			return l, err
		}
	}
	if declaredStores != "" {
		set("state", declaredStores)
	}
	if sp.Stores.Kind == "postgres" {
		b, _ := spec.Block[spec.URLBlock](sp.Stores)
		if err := secret(envPostgres, b.URL); err != nil {
			return l, err
		}
		if b.MaxConns > 0 {
			set("postgres-max-conns", strconv.Itoa(b.MaxConns))
		}
		if b.MinConns > 0 {
			set("postgres-min-conns", strconv.Itoa(b.MinConns))
		}
	}
	set("bus", declaredBus)

	switch sp.Sandbox.Kind {
	case "docker":
		b, _ := spec.Block[spec.DockerSandbox](sp.Sandbox)
		set("sandbox", "docker")
		set("sandbox-runtime", b.Runtime)
		if b.InsecureDevelopmentRuntime {
			set("sandbox-insecure-development-runtime", "true")
		}
		set("sandbox-image", b.Image)
		set("sandbox-connectors-image", b.ConnectorsImage)
		set("sandbox-image-registries", strings.Join(b.ImageRegistries, ","))
		set("sandbox-work-root", b.WorkRoot)
		set("sandbox-host", b.Host)
		set("sandbox-tls-dir", b.TLSDir)
	case "kubernetes":
		b, _ := spec.Block[spec.KubernetesSandbox](sp.Sandbox)
		set("sandbox", "kubernetes")
		set("sandbox-image", b.Image)
	case "local":
		b, _ := spec.Block[spec.LocalSandbox](sp.Sandbox)
		set("sandbox", "local")
		set("sandbox-work-root", b.Dir)
	default:
		set("sandbox", sp.Sandbox.Kind)
	}

	set("workspace", sp.Execution.Workspace)
	set("concurrency", strconv.Itoa(sp.Execution.Concurrency))
	set("max-depth", strconv.Itoa(sp.Execution.MaxDepth))
	set("max-fan-out", strconv.Itoa(sp.Execution.MaxFanOut))
	set("schedule-catch-up", sp.Execution.ScheduleCatchUp)
	set("entry-agent", sp.Branding.EntryAgent)
	set("room-coalesce-above", strconv.Itoa(sp.Rooms.CoalesceAbove))
	set("room-tail-interval", sp.Rooms.TailInterval)
	set("room-max-runs-per-minute", strconv.Itoa(sp.Rooms.MaxRunsPerMinute))
	set("room-max-runs-per-person", strconv.Itoa(sp.Rooms.MaxRunsPerPerson))
	set("room-max-messages-per-person", strconv.Itoa(sp.Rooms.MaxMessagesPerPerson))
	set("room-max-messages-per-project", strconv.Itoa(sp.Rooms.MaxMessagesPerProject))
	set("data-guard-max-conns", strconv.Itoa(sp.DataGuard.MaxConns))
	if len(sp.SecretEnv) > 0 {
		var parts []string
		for _, t := range slices.Sorted(maps.Keys(sp.SecretEnv)) {
			parts = append(parts, t+"="+strings.Join(sp.SecretEnv[t], ","))
		}
		set("secret-refs", strings.Join(parts, ";"))
	}
	if len(sp.PersonRefs) > 0 {
		var parts []string
		for _, t := range slices.Sorted(maps.Keys(sp.PersonRefs)) {
			parts = append(parts, t+"="+strings.Join(sp.PersonRefs[t], ","))
		}
		set("person-refs", strings.Join(parts, ";"))
	}
	return l, nil
}

// envPostgres is the variable the server reads for its database, which a
// System document's reference fills. The stores and the bus share it.
const envPostgres = "HUMAGEN_POSTGRES_URL"

// publicURLEnv names where browsers reach the server when neither
// -public-url nor the file's server.public_url says.
const publicURLEnv = "HUMAGEN_PUBLIC_URL"

// overlay reads vars first, then the process environment.
func overlay(vars map[string]string, next func(string) string) func(string) string {
	return func(k string) string {
		if v, ok := vars[k]; ok {
			return v
		}
		return next(k)
	}
}

// openBus builds the bus the -bus flag (or a registered kind) names. Empty
// means postgres when the stores are on Postgres, and memory otherwise.
func openBus(ctx context.Context, o Options, l loaded, kind string, backends platform.Backends) (bus.Bus, error) {
	switch kind {
	case "":
		return backends.Bus, nil
	case "memory":
		return nil, nil
	case "postgres":
		if backends.Bus == nil {
			return nil, errors.New("bus: -bus=postgres shares the stores' database; set -state=postgres and $" + envPostgres)
		}
		return backends.Bus, nil
	case "redis":
		return nil, errors.New("bus: the redis bus was removed; use postgres, which shares the stores' database, or omit -bus")
	default:
		if l.cfg.System.Spec.Bus.Kind == kind {
			return build[bus.Bus](ctx, o, spec.SlotBus, l.cfg.System.Spec.Bus)
		}
		return nil, fmt.Errorf("bus: -bus=%q is not memory or postgres", kind)
	}
}

// opened is what a start opened that its processes may or may not share.
type opened struct {
	// broker nil is the in-memory bus, to the platform.
	broker bus.Bus
	// state nil is memory stores.
	state state.Store
	// blobs nil is a directory under the workspace, on this process's disk.
	blobs                blob.Store
	sandbox              isolation.Sandbox
	isolatedWorkingFiles bool
}

// shared is what o keeps where every process of the deployment reads it.
func (o opened) shared() spec.Shared {
	s := spec.Shared{Bus: o.broker != nil, Stores: o.state != nil, Blobs: true}
	switch o.blobs.(type) {
	case nil, *blob.Disk:
		s.Blobs, s.BlobsKind = false, "disk"
	case *blob.Memory:
		s.Blobs, s.BlobsKind = false, "memory"
	}
	s.Files = !o.sandbox.Isolated() || o.isolatedWorkingFiles
	return s
}

// checkReplicas refuses a deployment of more than one process on anything
// one process keeps to itself (spec.CheckReplicas): the in-memory bus,
// memory stores, blobs on its disk or in its memory, and a session's files
// in an isolated sandbox without execution.isolated_working_files. It runs at
// start, on what was opened, because the flags and $HUMAGEN_POSTGRES_URL can
// choose what the spec file does not name.
func checkReplicas(replicas int, o opened) error {
	if replicas < 1 {
		return fmt.Errorf("-replicas=%d: give the number of processes the deployment runs, servers and workers together, 1 or more", replicas)
	}
	return spec.CheckReplicas(replicas, o.shared())
}

// fileExtensions are the Platform documents' models and tools, as the
// platform takes them.
func fileExtensions(ctx context.Context, o Options, cfg spec.Config, keys credref.Resolver, watch *platform.ModelFactories, protected *platform.ProtectedChat) (platform.Extensions, error) {
	ext := platform.Extensions{Providers: map[string]native.ProviderFunc{}, Probes: map[string]platform.Probe{}, Keys: map[string]platform.Probe{}}
	for _, p := range cfg.Platforms {
		tenant := p.Metadata.Name
		for _, m := range p.Spec.Models {
			if _, done := ext.Probes[m.Name]; done || ext.Providers[m.Name] != nil {
				continue // the same model, declared by another workspace
			}
			switch m.Kind {
			case "anthropic", "openai", "google", "groq", "fireworks":
				b, err := spec.Block[spec.ModelBlock](m.Slot)
				if err != nil {
					return ext, err
				}
				b = spec.ModelDefaults(m.Kind, b)
				if protected != nil {
					protected.Declare(m.Kind, m.Name, b, keys)
				} else {
					build := watch.DeclaredModel(m.Kind, m.Name, b, keys)
					ext.Providers[m.Name] = build(nil)
					if len(b.NativeTools) > 0 {
						if ext.Native == nil {
							ext.Native = map[string]platform.NativeModel{}
						}
						ext.Native[m.Name] = platform.DeclaredNativeModel(b, build)
					}
				}
				ext.Probes[m.Name] = modelProbe(m.Kind, b, keys)
				if check := modelKeyCheck(b, keys); check != nil {
					ext.Keys[m.Name] = check
				}
			default:
				if protected != nil {
					return ext, fmt.Errorf("model %q: custom providers lack a guarded transport", m.Name)
				}
				fn, err := build[native.ProviderFunc](ctx, o, spec.SlotModels, m.Slot)
				if err != nil {
					return ext, err
				}
				ext.Providers[m.Name] = fn
			}
		}
		for _, t := range p.Spec.Tools {
			if t.Kind == "mcp" {
				b, err := spec.Block[spec.MCP](t.Slot)
				if err != nil {
					return ext, err
				}
				seed := platform.ToolProviderSeed{Provider: toolprovider.Provider{
					Tenant: tenant, Name: t.Name, Transport: toolprovider.Transport(b.Transport), Endpoint: b.Endpoint,
					Args: b.Args, CredentialEnv: b.CredentialAs, CredentialScope: toolprovider.CredentialScope(b.CredentialScope),
				}}
				if b.Credential.Set() {
					seed.Provider.CredentialRef = b.Credential.Ref
				}
				if err := seed.Provider.Validate(); err != nil {
					return ext, fmt.Errorf("platform %q: tools %q: %w", tenant, t.Name, err)
				}
				for _, a := range b.Accept {
					seed.Accept = append(seed.Accept, toolprovider.Tool{
						Name: a.Name, SchemaHash: a.SchemaHash, Class: toolprovider.Class(a.Class),
						Description: a.Description, InputSchema: a.InputSchema,
					})
				}
				ext.ToolProviders = append(ext.ToolProviders, seed)
				continue
			}
			cat, err := build[runtime.Catalog](ctx, o, spec.SlotTools, t.Slot)
			if err != nil {
				return ext, err
			}
			ext.Catalogs = append(ext.Catalogs, tenantOnly(tenant, cat))
		}
	}
	return ext, nil
}

// tenantOnly answers for one workspace's turns, so a tool one workspace
// declared is not another's.
func tenantOnly(tenant string, c runtime.Catalog) runtime.Catalog {
	return func(req runtime.Request, action func(event.Action) error) (native.Tools, error) {
		if req.Tenant != tenant {
			return nil, nil
		}
		return c(req, action)
	}
}

// checkNewAgentName refuses, for an agent the workspace does not have yet, a
// reserved word or a person's handle, as the API does: a tag must name one of
// them. An agent the workspace already has keeps its name.
func checkNewAgentName(ctx context.Context, p *platform.Platform, tenant, name string) error {
	if _, err := p.Agents.Get(ctx, tenant, name, 0); !errors.Is(err, wire.ErrNotFound) {
		return nil
	}
	return p.CheckAgentName(tenant, name)
}

// retiredNameSkipped says, loudly, that the file names an agent that was
// retired, at where in the file, and that the start went on without it. A
// retired name stays taken so nothing it left (memory, schedules, policies,
// its project) passes to a new agent, and the file does not lift that: the
// agent stays retired until the file names another. Failing the start
// instead would let anyone who may retire an agent stop every workspace.
func retiredNameSkipped(log *slog.Logger, tenant, name, where string) {
	if log == nil {
		log = slog.Default()
	}
	log.Error("the platform file names an agent that was retired; it stays retired and this start goes on without it, so give it another name in the file",
		"platform", tenant, "agent", wire.NormalizeName(name), "at", where)
}

// applyPlatforms makes the platform what the Platform documents declare: the
// workspace's instructions and its projects merged into the tree, agents
// created or revised, declared settings applied, a GitHub client managed by
// the file. Nothing the file does not mention is touched. The tree comes
// first, the root and then projects, so what follows can be filed in it.
func applyPlatforms(ctx context.Context, p *platform.Platform, cfg spec.Config, log *slog.Logger) error {
	for _, warning := range expertDeprecations(cfg) {
		log.Warn(warning)
	}
	for _, doc := range cfg.Platforms {
		tenant := doc.Metadata.Name
		if err := applyRunSettings(p, tenant, doc.Spec.Workspace); err != nil {
			return err
		}
		if err := applyProjects(p, tenant, doc.Spec.Workspace); err != nil {
			return err
		}
		for i, a := range doc.Spec.Agents {
			s := a.Spec
			if a.File != "" {
				raw, err := os.ReadFile(a.File)
				if err != nil {
					return fmt.Errorf("platform %q: agents[%d]: %w", tenant, i, err)
				}
				var fromFile wire.AgentSpec
				if strings.HasSuffix(a.File, wire.AgentFileSuffix) {
					var policy wire.DefinitionPolicy
					if a.Policy != nil {
						policy = *a.Policy
					}
					if fromFile, err = wire.SpecOfAgentFile(string(raw), policy); err != nil {
						return fmt.Errorf("platform %q: agents[%d] %s: %w", tenant, i, a.File, err)
					}
				} else {
					// A field the spec no longer reads is dropped, with a note.
					kept, notes, err := wire.DropRetiredAgentFields(raw)
					if err != nil {
						return fmt.Errorf("platform %q: agents[%d] %s: %w", tenant, i, a.File, err)
					}
					for _, n := range notes {
						if log != nil {
							log.Warn("an agent file holds a field that is no longer read", "platform", tenant, "file", a.File, "note", n)
						}
					}
					if err := decodeStrict(kept, &fromFile); err != nil {
						return fmt.Errorf("platform %q: agents[%d] %s: %w", tenant, i, a.File, err)
					}
				}
				s = &fromFile
			}
			if err := p.CheckAgentModel(tenant, *s); err != nil && !errors.Is(err, platform.ErrModelPolicy) {
				return fmt.Errorf("platform %q: agent %q: %w", tenant, s.Name, err)
			}
			if err := checkNewAgentName(ctx, p, tenant, s.Name); err != nil {
				return fmt.Errorf("platform %q: agents[%d] %q: %w", tenant, i, s.Name, err)
			}
			// The file owns what it declares: nobody retires it while it does.
			p.DeclareFileAgent(tenant, s.Name)
			_, err := p.Agents.Create(ctx, tenant, *s, "file")
			if errors.Is(err, wire.ErrExists) {
				_, err = p.Agents.Revise(ctx, tenant, *s, 0, "file")
			}
			if errors.Is(err, wire.ErrRetired) {
				retiredNameSkipped(log, tenant, s.Name, fmt.Sprintf("agents[%d]", i))
				continue
			}
			if err != nil {
				return fmt.Errorf("platform %q: agent %q: %w", tenant, s.Name, err)
			}
		}
		if err := applyHomes(ctx, p, doc, log); err != nil {
			return err
		}
		if err := applySchedules(p, tenant, doc.Spec.Workspace, log); err != nil {
			return err
		}
		if err := applyWorkspace(ctx, p, doc); err != nil {
			return err
		}
		if g := doc.Spec.Surfaces.GitHub; g != nil {
			if err := applyGitHub(ctx, p, tenant, *g, log); err != nil {
				return err
			}
		}
	}
	return nil
}

func applyWorkspace(ctx context.Context, p *platform.Platform, doc spec.Platform) error {
	w, tenant := doc.Spec.Workspace, doc.Metadata.Name
	s := p.Settings(tenant)
	if w.EvalLimits != nil {
		s.EvalLimits = *w.EvalLimits
	}
	if w.Prompts != nil {
		s.Prompts = *w.Prompts
	}
	if doc.Metadata.DisplayName != "" {
		s.WorkspaceName = doc.Metadata.DisplayName
	}
	if len(doc.Spec.ModelPolicies) > 0 {
		s.ModelPolicies = nil
		for _, m := range doc.Spec.ModelPolicies {
			s.ModelPolicies = append(s.ModelPolicies, platform.ModelPolicy{Name: m.Name, Description: m.Description, Models: m.Models, FallbackOn: m.FallbackOn})
		}
	}
	if w.TitleAgent != nil {
		s.TitleAgent = *w.TitleAgent
	}
	if w.MemoryAgent != nil {
		s.MemoryAgent = *w.MemoryAgent
	}
	if w.TriageAgent != nil {
		s.TriageAgent = *w.TriageAgent
	}
	if sg := w.Suggestions; sg != nil {
		s.Suggestions = &platform.Suggestions{Enabled: sg.On(), Off: append([]string{}, sg.Off...)}
	}
	if r := w.Router; r != nil {
		s.Router = platform.Router{Enabled: r.Enabled, Provider: r.Provider, Model: r.Model}
	}
	if h := w.History; h != nil {
		if h.Mode != "" {
			s.History = platform.History(h.Mode)
		}
		if h.Limit != 0 {
			s.HistoryLimit = h.Limit
		}
	}
	if err := p.SetSettings(ctx, tenant, s); err != nil {
		return fmt.Errorf("platform %q: workspace: %w", tenant, err)
	}
	// The housekeeping ceiling is the file's alone: a settings write
	// leaves it as it is, and a file that leaves it out has the defaults.
	var h spec.Housekeeping
	if w.Housekeeping != nil {
		h = *w.Housekeeping
	}
	if err := p.SetHousekeeping(tenant, platform.Housekeeping{DailyRuns: h.Runs(), DailySpendMicros: h.Spend()}); err != nil {
		return fmt.Errorf("platform %q: workspace.housekeeping: %w", tenant, err)
	}
	return nil
}

// applyRunSettings hands the platform the file's run settings: the
// workspace's and each project's, and whether Personal projects use their
// owners' accounts. They are the file's alone, so a project the file leaves
// out, or one only the console made, sets none.
func applyRunSettings(p *platform.Platform, tenant string, w spec.Workspace) error {
	var workspace settings.Layer
	personal := false
	if w.Run != nil {
		workspace, personal = w.Run.Layer, w.Run.PersonalAccounts
	}
	byProject := map[string]settings.Layer{}
	for _, pr := range w.Projects {
		if pr.Run != nil {
			byProject[pr.Name] = *pr.Run
		}
	}
	if err := p.SetRunSettings(tenant, workspace, byProject); err != nil {
		return fmt.Errorf("platform %q: %w", tenant, err)
	}
	p.SetPersonalAccounts(tenant, personal)
	return nil
}

// fileWriter is who the file's changes to projects are recorded as.
const fileWriter = "file"

// applyProjects merges the file's tree into the store, never replacing it.
// workspace.instructions are the root's. Each project is upserted, parents
// first, as managed by the file, and the fields the file sets are the file's:
// the API answers 409 for them, and a field it leaves out stays the
// console's. An unchanged entry makes no new version. A project made in the
// console survives every start, one with a name the file declares is taken
// over, and one that left the file stays, unmanaged. A kind or parent the
// file names for a project that already has another fails the start: both
// are fixed when a project is created.
func applyProjects(p *platform.Platform, tenant string, w spec.Workspace) error {
	now := time.Now()
	root, err := p.Projects.Get(tenant, projects.Root)
	if err != nil {
		return fmt.Errorf("platform %q: workspace: %w", tenant, err)
	}
	declared, owns := fileRoot(w)
	if w.AgentPosts != nil {
		declared.AgentPosts, owns = *w.AgentPosts, append(owns, projects.FieldAgentPosts)
	}
	if w.Agents != nil {
		declared.Agents, owns = fileAgents(*w.Agents), append(owns, projects.FieldAgents)
	}
	switch {
	case len(owns) > 0:
		_, err = p.Projects.Upsert(tenant, declared, owns, fileWriter, now)
	case root.Managed == projects.ManagedFile:
		_, err = p.Projects.Release(tenant, projects.Root, fileWriter, now)
	}
	if err != nil {
		return fmt.Errorf("platform %q: workspace: %w", tenant, err)
	}
	in := map[string]bool{}
	for _, i := range parentsFirst(w.Projects) {
		pr, owns := fileProject(w.Projects[i])
		if _, err := p.Projects.Upsert(tenant, pr, owns, fileWriter, now); err != nil {
			return fmt.Errorf("platform %q: workspace.projects[%d]: %w", tenant, i, err)
		}
		in[pr.Name] = true
	}
	for _, pr := range p.Projects.List(tenant) {
		if pr.Managed != projects.ManagedFile || in[pr.Name] {
			continue
		}
		if _, err := p.Projects.Release(tenant, pr.Name, fileWriter, now); err != nil {
			return fmt.Errorf("platform %q: workspace.projects: let go of %q: %w", tenant, pr.Name, err)
		}
	}
	return applyChannels(p, tenant, w)
}

// fileProject is a project as the file declares it, and the fields the file
// sets, which become the file's.
func fileProject(d spec.Project) (projects.Project, []string) {
	pr := projects.Project{
		Name: d.Name, Title: d.Title, Description: d.Description, Kind: projects.Kind(d.Kind),
		Parent: spec.ParentOf(d), Instructions: d.Instructions, Experts: expertsOf(d.Experts), AgentPosts: d.AgentPosts,
		Knowledge: append([]string(nil), d.Knowledge...), Skills: skillsOf(d.Skills),
	}
	if a := d.Account; a != nil {
		pr.Account = &projects.AccountInfo{Customer: a.Customer, ExternalID: a.ExternalID, URL: a.URL}
	}
	if d.Agents != nil {
		pr.Agents = fileAgents(*d.Agents)
	}
	if d.Members != nil {
		pr.Members = membersOf(d.Members)
	}
	var owns []string
	for field, set := range map[string]bool{
		projects.FieldTitle:        d.Title != "",
		projects.FieldDescription:  d.Description != "",
		projects.FieldKind:         d.Kind != "",
		projects.FieldParent:       d.Parent != "",
		projects.FieldAccount:      d.Account != nil,
		projects.FieldInstructions: d.Instructions != "",
		projects.FieldAgentPosts:   d.AgentPosts != "",
		projects.FieldExperts:      d.Experts != nil,
		projects.FieldKnowledge:    d.Knowledge != nil,
		projects.FieldSkills:       d.Skills != nil,
		projects.FieldAgents:       d.Agents != nil,
		projects.FieldMembers:      d.Members != nil,
	} {
		if set {
			owns = append(owns, field)
		}
	}
	return pr, owns
}

// fileAgents is a project's agents as the file declares them.
func fileAgents(a spec.Agents) projects.Agents {
	return projects.Agents{Enable: a.Enable, Allow: a.Allow, Default: a.Default}
}

// applyHomes makes each agent the file places in a project live there, once
// the file's agents exist, and holds every agent the file's lists name to the
// registry: a name the check could not see, in an agent read from a file, is
// refused here. A home that left the file stays, as a project does. A home
// something outside it still needs fails the start, naming what.
func applyHomes(ctx context.Context, p *platform.Platform, doc spec.Platform, log *slog.Logger) error {
	tenant, w := doc.Metadata.Name, doc.Spec.Workspace
	if err := p.EnsureBuiltins(ctx, tenant); err != nil {
		return fmt.Errorf("platform %q: the platform's own agents: %w", tenant, err)
	}
	lists := []struct {
		path   string
		agents *spec.Agents
	}{{"workspace.agents", w.Agents}}
	for i, pr := range w.Projects {
		lists = append(lists, struct {
			path   string
			agents *spec.Agents
		}{fmt.Sprintf("workspace.projects[%d].agents", i), pr.Agents})
	}
	for _, l := range lists {
		if l.agents == nil {
			continue
		}
		for _, n := range slices.Concat(l.agents.Enable, l.agents.Allow, []string{l.agents.Default}) {
			if n == "" || n == spec.EveryAgent || n == legacy.AutoDefault {
				continue
			}
			if _, err := p.Agents.Get(ctx, tenant, n, 0); err != nil {
				// A retired agent answers nowhere, listed or not; the
				// start already said so, or says so here.
				if p.AgentRetired(tenant, n) {
					retiredNameSkipped(log, tenant, n, l.path)
					continue
				}
				return fmt.Errorf("platform %q: %s: there is no agent called %q", tenant, l.path, n)
			}
		}
	}
	for i, a := range doc.Spec.Agents {
		if a.Spec == nil || a.Project == "" || a.Project == spec.RootParent {
			continue
		}
		if p.AgentRetired(tenant, a.Spec.Name) {
			continue
		}
		if err := p.SetAgentHome(ctx, tenant, wire.NormalizeName(a.Spec.Name), a.Project, projects.Writer{By: fileWriter, Govern: true}); err != nil {
			return fmt.Errorf("platform %q: agents[%d].project: %w", tenant, i, err)
		}
	}
	return nil
}

// membersOf is a list of members as the store keeps them.
func membersOf(ms []spec.Member) []projects.Entry {
	out := make([]projects.Entry, 0, len(ms))
	for _, m := range ms {
		out = append(out, projects.Entry{Who: m.Who, Role: projects.Role(m.Role)})
	}
	return out
}

// parentsFirst is the order to apply the file's projects in: by how deep
// each sits in the file's tree, then as written. The spec's check has
// refused a cycle; a walk is bounded anyway, so it cannot loop.
func parentsFirst(ps []spec.Project) []int {
	at := make(map[string]int, len(ps))
	for i, pr := range ps {
		at[pr.Name] = i
	}
	depth := make([]int, len(ps))
	for i := range ps {
		for j, ok := i, true; ok && depth[i] <= len(ps); depth[i]++ {
			j, ok = at[spec.ParentOf(ps[j])]
		}
	}
	order := make([]int, len(ps))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int { return depth[a] - depth[b] })
	return order
}

// applyGitHub seats the file's GitHub installation as a client the API cannot
// change, and makes the one an earlier start kept follow the file. Its secrets
// are env: references, which is all a client's secret may be; the operator
// lists the variables in secret_env. A section with enabled: false turns the
// kept client off and reads nothing else.
func applyGitHub(ctx context.Context, p *platform.Platform, tenant string, g spec.GitHub, log *slog.Logger) error {
	if !g.Enabled {
		err := p.TurnOffClient(ctx, tenant, "file-github", "file")
		if errors.Is(err, clients.ErrExists) {
			log.Warn("github client from the file not turned off: it is not the file's", "tenant", tenant, "error", err)
			return nil
		}
		if err != nil {
			return fmt.Errorf("platform %q: surfaces.github: %w", tenant, err)
		}
		return nil
	}
	for name, r := range map[string]*spec.Ref{"token": g.Token, "webhook_secret": g.WebhookSecret} {
		if !strings.HasPrefix(r.Ref, "env:") {
			return fmt.Errorf("platform %q: surfaces.github.%s: a client's secret is an env: reference", tenant, name)
		}
	}
	in := platform.ClientInput{
		Client: clients.Client{
			ID: "file-github", Name: "GitHub", Surface: clients.GitHub, Enabled: true, Managed: clients.ManagedFile,
			Agents:   []string{clients.AnyAgent},
			Identity: clients.Identity{Owners: g.Owners, AppID: g.App, Installation: g.Installation},
			GitHub:   &clients.GitHubOptions{ReadRepositories: g.ReadRepos, Checks: g.Checks, Guides: g.Guides, Mutations: g.Mutations, Login: g.Login, RepoContext: g.RepoContext},
		},
		Token:         clients.SecretInput{Ref: g.Token.Ref},
		SigningSecret: clients.SecretInput{Ref: g.WebhookSecret.Ref},
	}
	_, err := p.ApplyClient(ctx, tenant, "file", in)
	if errors.Is(err, clients.ErrExists) {
		log.Warn("github client from the file not applied: another client answers for it", "tenant", tenant, "error", err)
		return nil
	}
	if err != nil {
		return fmt.Errorf("platform %q: surfaces.github: %w", tenant, err)
	}
	return nil
}

// slackApps are the Slack apps the Platform documents turn on.
func slackApps(cfg spec.Config, keys credref.Resolver, getenv func(string) string) []*slackApp {
	var out []*slackApp
	for _, doc := range cfg.Platforms {
		s := doc.Spec.Surfaces.Slack
		if s == nil || !s.Enabled {
			continue
		}
		out = append(out, &slackApp{tenant: doc.Metadata.Name, choice: *s, keys: keys, dir: slackDir(getenv)})
	}
	return out
}

// configCmd is `humagenctl config check|print -f PATH`.
func configCmd(o Options, args []string, out io.Writer) error {
	if len(args) == 1 && args[0] == "copy-keys" {
		// The console's own text, by key, for branding.copy.
		for _, k := range spec.CopyKeys() {
			fmt.Fprintln(out, k)
		}
		return nil
	}
	if len(args) == 0 || (args[0] != "check" && args[0] != "print") {
		return errors.New("usage: humagenctl config check|print -f PATH [-f PATH], or humagenctl config copy-keys")
	}
	fs := flag.NewFlagSet("config", flag.ContinueOnError)
	var paths files
	fs.Var(&paths, "f", "a spec file or directory; repeatable")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if len(paths) == 0 {
		def, err := defaultSpec()
		if err != nil {
			return err
		}
		if def != "" {
			paths = append(paths, def)
		}
	}
	var cfg spec.Config
	if len(paths) > 0 {
		var err error
		if cfg, err = loadSpec(o, paths...); err != nil {
			return err
		}
	}
	if err := cfg.Check(o.kinds()); err != nil {
		return err
	}
	if args[0] == "check" {
		c, err := carry(context.Background(), cfg, credref.Resolver{Run: func(context.Context, string, ...string) ([]byte, error) {
			return []byte("unread"), nil // check names references, it does not read keychains
		}})
		if err != nil {
			return err
		}
		var unset []string
		for _, v := range c.env {
			if _, ok := c.values[v]; !ok && os.Getenv(v) == "" {
				unset = append(unset, v)
			}
		}
		if len(unset) > 0 {
			fmt.Fprintf(out, "note: not set in this shell: %s (start and deploy need them)\n", strings.Join(unset, ", "))
		}
		for _, w := range append(machineWarnings(cfg), expertDeprecations(cfg)...) {
			fmt.Fprintf(out, "warning: %s\n", w)
		}
		_, err = fmt.Fprintf(out, "ok: %s\n", strings.Join(paths, ", "))
		return err
	}
	cfg.System.Defaults()
	b, err := spec.Marshal(cfg)
	if err != nil {
		return err
	}
	_, err = out.Write(b)
	return err
}

// machineWarnings is what config check says about the machines a spec
// configures. Projects moved from runs:* to projects:*, so a machine whose
// scopes read runs but not projects lists no projects (docs/architecture/projects.md,
// Migration phase 1); a person is unaffected under the built-in policy.
func machineWarnings(cfg spec.Config) []string {
	var out []string
	for _, p := range cfg.Platforms {
		s := p.Spec.Surfaces.Slack
		if s == nil || !s.Enabled || s.HumagenClient == nil {
			continue
		}
		scopes := s.HumagenClient.Scopes
		has := func(p auth.Permission) bool {
			return slices.Contains(scopes, auth.ScopePrefix+string(p))
		}
		if has(auth.RunsRead) && !has(auth.ProjectsRead) {
			out = append(out, fmt.Sprintf("platform %q: the Slack app's humagen_client has %s%s but not %s%s, so it lists no projects; add %s%s (see docs/reference/authorization.md)",
				p.Metadata.Name, auth.ScopePrefix, auth.RunsRead, auth.ScopePrefix, auth.ProjectsRead, auth.ScopePrefix, auth.ProjectsRead))
		}
	}
	return out
}

// loadSpec reads the spec and reports its configuration notes.
func loadSpec(o Options, paths ...string) (spec.Config, error) {
	cfg, err := spec.Load(paths...)
	for _, n := range cfg.Notes {
		o.notes.Add("%s", n)
	}
	return cfg, err
}

// specPath is the spec start and setup read and write when no file is named:
// humagen.yaml in HUMAGEN_HOME, else in configHome. The humagen CLI keeps its
// own files in the same directory.
func specPath() (string, error) {
	path := specPathIn(os.Getenv, os.UserConfigDir)
	if !specMissing(path) {
		if _, err := os.Stat(path); err != nil {
			return "", err
		}
	}
	return path, nil
}

// specPathIn is specPath with the environment and the operating system's
// config directory given. A file that only the older location holds, the
// operating system's config directory (~/Library/Application Support on
// macOS), is still read and written there, so an upgrade finds it.
func specPathIn(getenv func(string) string, userConfigDir func() (string, error)) string {
	if home := strings.TrimSpace(getenv("HUMAGEN_HOME")); home != "" {
		return filepath.Join(home, "humagen.yaml")
	}
	path := filepath.Join(configHome(getenv), "humagen.yaml")
	if base, err := userConfigDir(); err == nil {
		legacy := filepath.Join(base, "humagen", "humagen.yaml")
		if legacy != path && specMissing(path) && !specMissing(legacy) {
			return legacy
		}
	}
	return path
}

// configHome is ~/.config/humagen on every system, or humagen in
// XDG_CONFIG_HOME when that is an absolute path. Without a home directory it
// is the operating system's config directory, else the working directory.
func configHome(getenv func(string) string) string {
	if xdg := getenv("XDG_CONFIG_HOME"); filepath.IsAbs(xdg) {
		return filepath.Join(xdg, "humagen")
	}
	if home := getenv("HOME"); filepath.IsAbs(home) {
		return filepath.Join(home, ".config", "humagen")
	}
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, ".config", "humagen")
	}
	if base, err := os.UserConfigDir(); err == nil {
		return filepath.Join(base, "humagen")
	}
	return "humagen"
}

// Only a missing entry allows fallback. Keep a blocked path or a dangling
// symlink selected so a lookup error cannot redirect writes to another file.
func specMissing(path string) bool {
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		return false
	}
	// ENOENT also covers a broken link in the directory chain. Only
	// accept a missing suffix below a directory we can actually reach.
	for parent := filepath.Dir(path); parent != path; parent = filepath.Dir(path) {
		if _, err := os.Lstat(parent); !errors.Is(err, os.ErrNotExist) {
			info, err := os.Stat(parent)
			return err == nil && info.IsDir()
		}
		path = parent
	}
	return false
}

// defaultSpec is specPath when the file is there, else "".
func defaultSpec() (string, error) {
	path, err := specPath()
	if err != nil {
		return "", err
	}
	if specMissing(path) {
		return "", nil
	}
	return path, nil
}

// fileRunners builds the System document's extensions.
func fileRunners(ctx context.Context, o Options, cfg spec.Config) ([]Extension, error) {
	var out []Extension
	for _, e := range cfg.System.Spec.Extensions {
		x, err := build[Extension](ctx, o, spec.SlotExtensions, e)
		if err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, nil
}
