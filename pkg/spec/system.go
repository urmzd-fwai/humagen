package spec

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/urmzd/humagen/internal/deploynames"
	"net"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/urmzd/humagen-sdk/orchestration/bus"
	"github.com/urmzd/humagen/internal/dataguard"
	"github.com/urmzd/humagen/internal/legacy"
	"github.com/urmzd/humagen/pkg/audit"
	"github.com/urmzd/humagen/pkg/checkouts"
	"github.com/urmzd/humagen/pkg/credentials"
	"github.com/urmzd/humagen/pkg/drive"
	"github.com/urmzd/humagen/pkg/readaudit"
	"github.com/urmzd/humagen/pkg/rooms"
	"github.com/urmzd/humagen/pkg/speech"
)

// Slot names, for a binary registering a kind.
const (
	SlotAuth       = "auth"
	SlotStores     = "stores"
	SlotBus        = "bus"
	SlotBlobs      = "blobs"
	SlotEmbedder   = "embedder"
	SlotExtensions = "extensions"
	SlotDeploy     = "deploy"
	SlotSandbox    = "sandbox"
	SlotEgress     = "egress"
	SlotModels     = "models"
	SlotTools      = "tools"
	SlotConnectors = "connectors"
	SlotSpeech     = "speech"
	SlotRealtime   = "realtime"
)

// Builtin is the kinds each slot has with no extension. internal/app builds
// every one of them.
var Builtin = map[string][]string{
	SlotAuth:       {"dev", "tailscale", "iap", "oidc", "mock"},
	SlotStores:     {"memory", "postgres"},
	SlotBus:        {"memory", "postgres"},
	SlotBlobs:      {"disk", "gcs", "memory", "s3"},
	SlotEmbedder:   {"none", "hashing", "openai", "vertex"},
	SlotExtensions: {},
	SlotDeploy:     {"local", "compose", "kubernetes"},
	SlotSandbox:    {"docker", "kubernetes", "local", "unisolated"},
	SlotEgress:     {"none", "gate"},
	SlotModels:     {"anthropic", "openai", "google", "groq", "fireworks"},
	SlotTools:      {"mcp"},
	SlotConnectors: {"bigquery", "snowflake", "gcs", "s3"},
	SlotSpeech:     {"none", "groq", "openai"},
	SlotRealtime:   {"none", "openai"},
}

// System is how and where humagen runs.
type System struct {
	Metadata Metadata   `json:"metadata"`
	Spec     SystemSpec `json:"spec"`
}

// SystemSpec is a System document's spec.
type SystemSpec struct {
	Connections *ConnectionAuthorization `json:"connections,omitempty"`
	A2APeers    map[string]A2APeer       `json:"a2a_peers,omitempty"`
	// Branding is the deployment's look and name in the console.
	Branding      Branding             `json:"branding,omitzero"`
	Notifications NotificationSettings `json:"notifications,omitzero"`
	Server        Server               `json:"server,omitzero"`
	Telemetry     Telemetry            `json:"telemetry,omitzero"`
	Auth          Auth                 `json:"auth,omitzero"`
	Stores        Slot                 `json:"stores,omitzero"`
	Bus           Slot                 `json:"bus,omitzero"`
	Blobs         Slot                 `json:"blobs,omitzero"`
	Audit         AuditLimits          `json:"audit,omitzero"`
	// Knowledge is how knowledge sources are searched (RFC 0005).
	Knowledge Knowledge `json:"knowledge,omitzero"`
	// Memory is how memory and files are searched on each server.
	Memory Memory `json:"memory,omitzero"`
	// Speech turns voice notes into text before a run starts: none (the
	// default, audio stays an attachment no agent hears) or groq.
	Speech Slot `json:"speech,omitzero"`
	// Realtime is live voice in a console session: none (the default, voice
	// stays one message at a time) or openai. The provider hears the person
	// as they speak and reads the agent's answer aloud; it never answers.
	Realtime  Slot      `json:"realtime,omitzero"`
	Execution Execution `json:"execution,omitzero"`
	// Sandbox is where a run's tools execute: the file tools, the shell
	// and stdio MCP servers, in an instance of the run's own. docker (the
	// default, with the runsc runtime) isolates them; local and
	// unisolated run them on this host and are for development only.
	Sandbox Slot `json:"sandbox,omitzero"`
	// Egress is how a sandbox instance reaches the network: none (the
	// default, no network at all) or gate, sandbox's egress proxy,
	// through which a run reaches only the hosts its egress ceiling
	// allows.
	Egress    Slot                `json:"egress,omitzero"`
	SecretEnv map[string][]string `json:"secret_env,omitempty"`
	// Rooms is how a conversation with many readers is read, and how fast
	// runs start in it (RFC 0004).
	Rooms Rooms `json:"rooms,omitzero"`
	// Checkouts bound a session's repositories in its runs' sandboxes
	// (docs/reference/sessions.md, "Repositories in the sandbox").
	Checkouts Checkouts `json:"checkouts,omitzero"`
	// DataGuard is how this server's processes reach the model data guard
	// (docs/guides/model-data-guard.md). Where the guard is comes from
	// $HUMAGEN_DATA_GUARD_URL and $HUMAGEN_DATA_GUARD_TLS.
	DataGuard DataGuard `json:"data_guard,omitzero"`
	// Maintenance is how the leader's pass of workspace maintenance runs.
	Maintenance Maintenance `json:"maintenance,omitzero"`
	// PersonRefs is where each workspace's people may keep their own tool
	// credentials, by tenant: how the references they give may start, each
	// naming the person whose references it holds with {subject}
	// (op://People/{subject}/, keychain:humagen-people-{subject}/,
	// env:HUMAGEN_PERSON_{subject}_). The server reads a reference with its
	// own access, so a person may give only their own: one under a start
	// with their subject in it. No two starts may share a place, within a
	// workspace or across two. A tenant not listed may reference nothing.
	PersonRefs map[string][]string `json:"person_refs,omitempty"`
	Extensions []Slot              `json:"extensions,omitempty"`
	// Deploy is where `humagenctl deploy` runs this: local, compose or
	// kubernetes. It is read by humagenctl deploy, not by the server.
	Deploy Slot `json:"deploy,omitzero"`
}

// Compose is the compose deploy kind's block: the platform as a Docker
// Compose project on this machine.
type Compose struct {
	// Dir is where the project is written. Empty is deploy/compose under
	// the spec's directory.
	Dir string `json:"dir,omitempty"`
	// Image is the humagen image. Empty builds one from Build.
	Image string `json:"image,omitempty"`
	// Build is a humagen checkout to build the image from. Empty is the
	// working directory when Image is empty.
	Build string `json:"build,omitempty"`
	// Port is the host port. Empty is the port of server.addr.
	Port int `json:"port,omitempty"`
	// Postgres runs a Postgres beside humagen and points the stores at it.
	Postgres bool `json:"postgres,omitempty"`
}

// Kubernetes is the kubernetes deploy kind's block: the platform as a Helm
// release of the chart humagen carries.
type Kubernetes struct {
	Context   string `json:"context,omitempty"`
	Namespace string `json:"namespace,omitempty"`
	// Release is the Helm release name. Empty is metadata.name.
	Release string `json:"release,omitempty"`
	Image   struct {
		Repository string `json:"repository,omitempty"`
		Tag        string `json:"tag,omitempty"`
	} `json:"image,omitzero"`
	// Host is the ingress host. Empty means no ingress.
	Host         string `json:"host,omitempty"`
	IngressClass string `json:"ingress_class,omitempty"`
	TLSSecret    string `json:"tls_secret,omitempty"`
	// Values are further chart values, merged over what humagen derives.
	Values map[string]any `json:"values,omitempty"`
}

// Server is the listeners and the console.
type Server struct {
	Addr        string `json:"addr,omitempty"`
	PublicURL   string `json:"public_url,omitempty"`
	WebhookAddr string `json:"webhook_addr,omitempty"`
	A2A         A2A    `json:"a2a,omitzero"`
	// MetricsAddr is a second listener that serves only this process's
	// metrics, at /metrics, with no sign-in. Left out, none is served.
	MetricsAddr string  `json:"metrics_addr,omitempty"`
	Console     Console `json:"console,omitzero"`
	// DrainGrace is how long, after SIGTERM, runs in flight may finish
	// before what is left is handed back for another process to resume, a
	// Go duration. Left out, 25s.
	DrainGrace string `json:"drain_grace,omitempty"`
	// ShutdownTimeout is how long open requests, event streams among them,
	// may take to end once the drain is over, a Go duration. Left out, 10s.
	ShutdownTimeout string `json:"shutdown_timeout,omitempty"`
	// Role is which parts of the platform this process runs: all (the
	// default), api (the API and the listeners, executing no turns) or
	// worker (the turns on the run queue, serving nothing). api and worker
	// share the run queue, so they need stores on Postgres.
	Role string `json:"role,omitempty"`
	// Replicas is how many processes the deployment runs on these stores
	// and this bus: its server replicas and its workers together. Left out,
	// 1. More than one needs everything they keep to be shared: stores and
	// the bus on Postgres, blobs in a bucket, and a session's files kept as
	// versioned files (CheckReplicas). Anything else is refused.
	Replicas int `json:"replicas,omitempty"`
	// GitHubLinks is whether what Humagen posts on GitHub links to the
	// console: auto (the default) links only to a console that people
	// outside this machine and its tailnet sign in to, always links, and
	// never links nothing (GitHubLinksPublished).
	GitHubLinks string `json:"github_links,omitempty"`
	// HostWorkdirs is whether a session may name a directory on this host
	// for its agents to work in, as the humagen CLI's local server does
	// (docs/reference/sessions.md). Only a server on a loopback addr may.
	// Left out, true on a loopback addr and false on any other; true on
	// any other is refused at start.
	HostWorkdirs *bool `json:"host_workdirs,omitempty"`
}

// The values of server.github_links.
const (
	GitHubLinksAuto   = "auto"
	GitHubLinksAlways = "always"
	GitHubLinksNever  = "never"
)

// CheckGitHubLinks refuses a server.github_links that is not one of its
// values. Empty is auto.
func CheckGitHubLinks(v string) error {
	switch v {
	case "", GitHubLinksAuto, GitHubLinksAlways, GitHubLinksNever:
		return nil
	}
	return fmt.Errorf("server: github_links %q is not auto, always or never", v)
}

// GitHubLinksPublished reports whether posts on GitHub may link to the
// console, from server.github_links, the sign-in kind and the console's
// public URL. auto links only under oidc (or its alias okta) or iap at a public
// address (publicHost): under tailscale the console is on the owner's
// tailnet, dev and mock answer on loopback, and a private address cannot
// be opened from the internet either, so a reader on GitHub could not open
// the link, and it would only publish the console's address. Any other
// kind, one a program built on humagen added among them, links nothing
// under auto. An unknown setting links nothing.
func GitHubLinksPublished(setting, authKind, publicURL string) bool {
	switch setting {
	case GitHubLinksAlways:
		return true
	case GitHubLinksAuto, "":
	default:
		return false
	}
	if authKind != "oidc" && authKind != "okta" && authKind != "iap" {
		return false
	}
	u, err := url.Parse(publicURL)
	return err == nil && publicHost(u.Hostname())
}

// privateSuffixes are the names reached only on a tailnet or a local
// network: Tailscale's MagicDNS, mDNS, the names reserved for private and
// loopback use and for home networks (home.arpa), and the common .lan.
var privateSuffixes = []string{".ts.net", ".local", ".internal", ".localhost", ".home.arpa", ".lan"}

// cgnat is the shared address space (RFC 6598), where Tailscale gives its
// nodes their addresses.
var cgnat = net.IPNet{IP: net.IPv4(100, 64, 0, 0), Mask: net.CIDRMask(10, 32)}

// publicHost reports a host a reader on the internet may reach: not an IP
// address that is loopback, private, shared (CGNAT), link-local or
// unspecified, and not a name of one label or under privateSuffixes.
func publicHost(host string) bool {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if host == "" {
		return false
	}
	if ip := net.ParseIP(host); ip != nil {
		private := ip.IsLoopback() || ip.IsPrivate() || cgnat.Contains(ip) || ip.IsLinkLocalUnicast() ||
			ip.IsLinkLocalMulticast() || ip.IsUnspecified()
		return !private
	}
	if !strings.Contains(host, ".") || host == "localhost" {
		return false
	}
	for _, suffix := range privateSuffixes {
		if strings.HasSuffix(host, suffix) {
			return false
		}
	}
	return true
}

// Defaults for Server's durations.
const (
	DefaultDrainGrace      = 25 * time.Second
	DefaultShutdownTimeout = 10 * time.Second
)

// check refuses a duration that is not one, or is negative, and a
// github_links that is not one of its values.
func (s Server) check() error {
	for _, f := range []struct{ name, v string }{{"drain_grace", s.DrainGrace}, {"shutdown_timeout", s.ShutdownTimeout}} {
		if f.v == "" {
			continue
		}
		if d, err := time.ParseDuration(f.v); err != nil || d < 0 {
			return fmt.Errorf("server: %s %q is not a duration, such as 25s", f.name, f.v)
		}
	}
	if s.Replicas < 0 {
		return fmt.Errorf("server: replicas %d is negative; give the number of server processes, 1 or more, or leave it out for 1", s.Replicas)
	}
	return CheckGitHubLinks(s.GitHubLinks)
}

// MemoryBusReplicas refuses more than one replica on the in-memory bus.
// Each process has its own in-memory bus, so with two replicas a run's
// events reach only the process that ran it: streams, delivery and the
// run index on the other replica miss them, with no error anywhere.
func MemoryBusReplicas(replicas int) error {
	if replicas <= 1 {
		return nil
	}
	return fmt.Errorf("bus: the in-memory bus reaches one process only, so %d replicas would each miss the other's events; set stores.kind: postgres and bus.kind: postgres (or leave bus out), or set server.replicas: 1", replicas)
}

// Shared says which of what a deployment keeps every one of its processes
// reads: each is false when it stays in one process.
type Shared struct {
	// Bus is false on the in-memory bus.
	Bus bool
	// Stores is false on memory stores.
	Stores bool
	// Blobs is false when published files are on a process's own disk or in
	// its memory, and is the blobs kind then ("disk" or "memory").
	Blobs     bool
	BlobsKind string
	// Files is false when an isolated sandbox keeps a session's working
	// files in the instance of the process that ran its turn: true with an
	// unisolated sandbox, or with execution.isolated_working_files.
	Files bool
}

// CheckReplicas refuses more than one process on anything that stays in one
// process: the in-memory bus (MemoryBusReplicas), memory stores, blobs on a
// process's own disk or in its memory, and session files an isolated
// sandbox keeps in one process's instance. Each would be seen by the
// process that wrote it alone, with no error anywhere. The message names
// the fix.
func CheckReplicas(replicas int, s Shared) error {
	if replicas <= 1 {
		return nil
	}
	if !s.Bus {
		return MemoryBusReplicas(replicas)
	}
	if !s.Stores {
		return fmt.Errorf("stores: memory stores keep each process's records to itself, so %d replicas would each see only their own; set stores.kind: postgres, or set server.replicas: 1", replicas)
	}
	if !s.Blobs {
		kind := s.BlobsKind
		if kind == "" {
			kind = "disk"
		}
		return fmt.Errorf("blobs: %s blobs keep each process's published files to itself, so %d replicas would each miss the other's; set blobs.kind: s3 or gcs, or set server.replicas: 1", kind, replicas)
	}
	if !s.Files {
		return fmt.Errorf("execution: an isolated sandbox keeps a session's working files with the process that ran its turn, so %d replicas would each miss the other's; set execution.isolated_working_files: true, or sandbox.kind: unisolated, or set server.replicas: 1", replicas)
	}
	return nil
}

// shared is what the file declares shared, its kinds as written: a bus left
// out follows the stores, as Defaults fills it, blobs left out are on disk,
// and a sandbox left out is docker. Every sandbox but unisolated runs a
// turn's tools in an instance of its own, a kind a program added among them.
func (sp SystemSpec) shared() Shared {
	blobs := sp.Blobs.Kind
	return Shared{
		Bus:       sp.Bus.Kind != "memory" && (sp.Bus.Kind != "" || sp.Stores.Kind == "postgres"),
		Stores:    sp.Stores.Kind != "" && sp.Stores.Kind != "memory",
		Blobs:     blobs != "" && blobs != "disk" && blobs != "memory",
		BlobsKind: blobs,
		Files:     sp.Sandbox.Kind == "unisolated" || sp.Execution.IsolatedWorkingFiles,
	}
}

// Roles are the values server.role takes.
var Roles = []string{"all", "api", "worker"}

// Console is the web console the server serves.
type Console struct {
	// Enabled nil means on.
	Enabled *bool `json:"enabled,omitempty"`
	// Dir is a built console. Empty or "auto" finds one.
	Dir string `json:"dir,omitempty"`
}

// On reports whether the console is served.
func (c Console) On() bool { return c.Enabled == nil || *c.Enabled }

// Auth is who may call, as a slot (dev, tailscale, oidc, mock) with the
// fields every kind shares.
type Auth struct {
	Slot
	AuthShared
}

// AuthShared is what every sign-in kind shares.
type AuthShared struct {
	Tenant     Tenancy `json:"tenant,omitzero"`
	Groups     Groups  `json:"groups,omitzero"`
	PolicyFile string  `json:"policy_file,omitempty"`
}

// UnmarshalJSON reads the slot and the shared fields.
func (a *Auth) UnmarshalJSON(b []byte) error { return unmarshalSlot(b, &a.Slot, &a.AuthShared) }

// MarshalJSON writes them back.
func (a Auth) MarshalJSON() ([]byte, error) { return marshalSlot(a.Slot, a.AuthShared) }

// Tenancy is which workspace a caller is in: one fixed for every caller, or
// read from a token claim.
type Tenancy struct {
	Fixed string `json:"fixed,omitempty"`
	Claim string `json:"claim,omitempty"`
}

// Groups maps a token's groups claim to roles.
type Groups struct {
	Claim string              `json:"claim,omitempty"`
	Roles map[string][]string `json:"roles,omitempty"`
}

// OIDC is the oidc kind's block.
type OIDC struct {
	Issuer       string `json:"issuer"`
	ClientID     string `json:"client_id"`
	ClientSecret *Ref   `json:"client_secret,omitempty"`
	Audience     string `json:"audience"`
}

// IAP is the iap kind's block: Google Cloud Identity-Aware Proxy in front of
// a proxy in the same pod, which forwards to humagen on loopback.
type IAP struct {
	// Audience is the aud IAP signs for:
	// /projects/<number>/global/backendServices/<id>.
	Audience string `json:"audience"`
	// Domain, when set, is the only Google Workspace or Cloud Identity
	// domain (the hd claim) let in.
	Domain string `json:"domain,omitempty"`
}

// iapAudience is the aud IAP writes for a global backend service.
var iapAudience = regexp.MustCompile(`^/projects/[0-9]+/global/backendServices/[0-9]+$`)

// CheckIAPAudience refuses an audience that is not the aud IAP writes for a
// global backend service: /projects/<number>/global/backendServices/<id>.
// The server checks -iap-audience (or $HUMAGEN_IAP_AUDIENCE) with it at
// start, and config check the iap block's.
func CheckIAPAudience(aud string) error {
	if !iapAudience.MatchString(aud) {
		return fmt.Errorf("an IAP audience is /projects/<number>/global/backendServices/<id>, not %q", aud)
	}
	return nil
}

// ProxiedSignIn reports whether, under the sign-in kind auth, a proxy on this
// host signs people in and the server makes the credential of each process it
// starts itself: tailscale and iap.
func ProxiedSignIn(auth string) bool { return auth == "tailscale" || auth == "iap" }

// Mock is the mock kind's block: a loopback development identity provider.
type Mock struct {
	Addr     string `json:"addr,omitempty"`
	Personas string `json:"personas,omitempty"`
}

// URLBlock is the postgres store's block: the database, at a URL kept as a
// secret, and the size of each process's pool of connections to it.
//
// The URL must reach Postgres in session mode, directly or through a pooler
// in session mode: the leader and leases hold session advisory locks, and
// the bus and change notices LISTEN. A pooler in transaction mode breaks
// both.
type URLBlock struct {
	URL *Ref `json:"url"`
	// MaxConns is the most connections one process's pool holds. Each
	// process also uses up to max(4, MaxConns) lock connections, the bus's
	// LISTEN, the change notices' LISTEN, and the one its leader election
	// and every lease share. Left out, pool_max_conns in the URL, or else
	// the larger of 4 and the process's CPUs.
	MaxConns int `json:"max_conns,omitempty"`
	// MinConns is how many connections the pool keeps open while idle.
	// Left out, pool_min_conns in the URL, or else none.
	MinConns int `json:"min_conns,omitempty"`
}

// MaxPostgresConns bounds stores.postgres.max_conns and min_conns.
const MaxPostgresConns = 10_000

// EgressGate is the gate egress kind's block: an HTTP forward proxy this
// server runs, and every sandbox instance's only way out. A run reaches
// the hosts its egress ceiling allows (workspace.run.ceilings.egress, then
// its projects and person), and no other; every decision is audited.
type EgressGate struct {
	// Listen is where the gate listens, host:port. Empty is
	// DefaultEgressListen, which only a sandbox on this host (local) can
	// reach.
	Listen string `json:"listen,omitempty"`
	// Address is the gate as an instance reaches it, host:port. Under
	// docker it is an address on Network; give an IP address, since
	// gVisor cannot always resolve names there. Empty is Listen.
	Address string `json:"address,omitempty"`
	// Network is the Docker network docker instances join: created with
	// --internal, so it has no route out but to the gate. The docker
	// sandbox refuses egress without it.
	Network string `json:"network,omitempty"`
	// AllowNonPublic lets the gate dial loopback, private and link-local
	// addresses an allowed host resolves to. Off, they are refused, so a
	// host name cannot lead a run into the private network.
	AllowNonPublic bool `json:"allow_non_public,omitempty"`
}

// DefaultEgressListen is where the gate listens when the spec says nothing.
const DefaultEgressListen = "127.0.0.1:3128"

// Disk is the disk blob kind's block.
type Disk struct {
	Dir string `json:"dir,omitempty"`
}

// GCS is the gcs blob kind's block: a Google Cloud Storage bucket, reached
// with Application Default Credentials (Workload Identity on GKE,
// GOOGLE_APPLICATION_CREDENTIALS, or gcloud's application default login).
type GCS struct {
	Bucket string `json:"bucket"`
	Prefix string `json:"prefix,omitempty"`
	// Endpoint is an emulator's base URL, such as http://127.0.0.1:4443.
	// Empty means Google Cloud Storage itself.
	Endpoint string `json:"endpoint,omitempty"`
}

// ComputerClass is one operator-approved workload size. It applies only to
// interactive computers. DiskMiB sizes the /tmp mount.
type ComputerClass struct {
	Name      string `json:"name"`
	CPUMillis int64  `json:"cpu_millis"`
	MemoryMiB int64  `json:"memory_mib"`
	DiskMiB   int64  `json:"disk_mib"`
	PIDs      int64  `json:"pids"`
}

// DockerSandbox is the docker sandbox kind's block. Each run's tools
// execute in containers of their own: no network, a read-only root, no
// capabilities, a non-root user, and CPU, memory, process and disk limits.
type DockerSandbox struct {
	// Runtime is the OCI runtime: runsc (gVisor, the default) or runc,
	// which shares the host's kernel and is for trusted tools.
	Runtime string `json:"runtime,omitempty"`
	// InsecureDevelopmentRuntime accepts a runtime that shares the host's
	// kernel, such as runc. Without it such a runtime is refused and every
	// tool that needs an instance says why. Set it only for development
	// machines without gVisor, where the code that runs is your own.
	InsecureDevelopmentRuntime bool `json:"insecure_development_runtime,omitempty"`
	// Image is the workload's image: it must have sh and sleep. Empty is
	// DefaultSandboxImage.
	Image string `json:"image,omitempty"`
	// ConnectorsImage is where stdio MCP servers run, which must have
	// their commands. Empty is Image.
	ConnectorsImage string `json:"connectors_image,omitempty"`
	// ImageRegistries are the registries a workspace may add images of
	// its own from ("ghcr.io"), each pulled through this daemon, pinned by
	// digest and checked before a session may run it. Empty allows none:
	// every session runs Image.
	ImageRegistries []string `json:"image_registries,omitempty"`
	// ComputerClasses offers additional named sizes. Omission keeps only
	// the SDK default. A person may select a name, never supply limits.
	ComputerClasses []ComputerClass `json:"computer_classes,omitempty"`
	// WorkRoot is the host directory the runs' work directories are made
	// in, which the Docker daemon must be able to mount. Empty is
	// humagen/sandbox in the user cache directory.
	WorkRoot string `json:"work_root,omitempty"`
	// Host is a Docker daemon on another machine, a sandbox host, as
	// tcp://, ssh:// or unix://. Humagen then holds no Docker socket on
	// its own machine, and work_root is unused: a run's work directory is
	// a volume on the sandbox host. Empty is the local daemon.
	Host string `json:"host,omitempty"`
	// TLSDir holds ca.pem, cert.pem and key.pem for host: the daemon's
	// certificate authority and Humagen's client certificate. A tcp://
	// host requires it.
	TLSDir string `json:"tls_dir,omitempty"`
	// Warm is accepted from older deployments. Docker sandboxes start on demand.
	Warm int `json:"warm,omitempty"`
	// Max bounds starting and running sandboxes on this process. Zero uses the default.
	Max int `json:"max,omitempty"`
}

// KubernetesSandbox is the kubernetes sandbox kind's block. Each run's
// tools execute in a pod of their own, which this server creates through
// the Kubernetes API with its own service account, in a namespace kept for
// sandboxes. Capacity grows with the cluster's nodes; the namespace's
// ResourceQuota is the one limit, for every server and worker pod at once.
type KubernetesSandbox struct {
	// Namespace is where sandbox pods run. Empty is
	// DefaultSandboxNamespace, which the chart creates.
	Namespace string `json:"namespace,omitempty"`
	// Image is the workload's image: it must have sh, env, sleep and the
	// file utilities. Empty is DefaultSandboxImage.
	Image string `json:"image,omitempty"`
	// RuntimeClass is the pods' RuntimeClass. Empty is gvisor, GKE
	// Sandbox's.
	RuntimeClass string `json:"runtime_class,omitempty"`
	// InsecureDevelopmentRuntime starts pods with no RuntimeClass, on the
	// node's kernel. Set it only for a development cluster, such as kind,
	// where the code that runs is your own. runtime_class must be empty.
	InsecureDevelopmentRuntime bool `json:"insecure_development_runtime,omitempty"`
	// ServiceAccount is the pods' own service account, in Namespace. Its
	// token is never mounted. Empty is "sandbox", which the chart creates.
	ServiceAccount string `json:"service_account,omitempty"`
	// SeccompProfile is RuntimeDefault (empty) or localhost/PATH.
	SeccompProfile string `json:"seccomp_profile,omitempty"`
	// NodeSelector places the pods, for example on a node pool kept for
	// sandboxes.
	NodeSelector map[string]string `json:"node_selector,omitempty"`
	// PodPIDsLimit is the nodes' per-pod PIDs limit (the kubelet's
	// podPidsLimit). Kubernetes has no per-pod field, so a pod starts
	// only when this is at most the instance's PIDs limit, or with
	// UnenforcedPIDs.
	PodPIDsLimit int64 `json:"pod_pids_limit,omitempty"`
	// UnenforcedPIDs starts pods whose PIDs limit nothing enforces: the
	// pod's memory limit is then the only bound on its processes. GKE
	// Autopilot has no setting for podPidsLimit.
	UnenforcedPIDs bool `json:"unenforced_pids,omitempty"`
	// Resources bound each instance. Left out, each is the Humagen SDK's
	// small default (1 CPU, 512 MiB). GKE Autopilot raises memory to at
	// least 1 GiB per CPU, which the driver refuses as a change to the
	// limits, so give at least that there.
	Resources SandboxResources `json:"resources,omitzero"`
	// StartTimeout bounds a start, waiting for quota and for a node
	// included. Empty is 5m.
	StartTimeout string `json:"start_timeout,omitempty"`
	// MaxLifetime ends a pod this long after it starts, whatever holds it.
	// Empty is 24h.
	MaxLifetime string `json:"max_lifetime,omitempty"`
	// Max bounds starting and running sandboxes on this process, a guard
	// for one process. The deployment's limit is the namespace's
	// ResourceQuota. Zero is DefaultKubernetesSandboxMax.
	Max int `json:"max,omitempty"`
}

// SandboxResources bound an instance. A zero field is the Humagen SDK's
// default for it.
type SandboxResources struct {
	CPUMillis   int64 `json:"cpu_millis,omitempty"`
	MemoryBytes int64 `json:"memory_bytes,omitempty"`
	PIDs        int64 `json:"pids,omitempty"`
	DiskBytes   int64 `json:"disk_bytes,omitempty"`
	WorkBytes   int64 `json:"work_bytes,omitempty"`
	PersonBytes int64 `json:"person_bytes,omitempty"`
}

// Defaults of the kubernetes sandbox kind.
const (
	DefaultSandboxNamespace     = "humagen-sandbox"
	DefaultKubernetesSandboxMax = 64
)

// Durations reads start_timeout and max_lifetime, zero for each left out.
func (b KubernetesSandbox) Durations() (start, lifetime time.Duration, err error) {
	if b.StartTimeout != "" {
		if start, err = time.ParseDuration(b.StartTimeout); err != nil || start < 10*time.Second || start > time.Hour {
			return 0, 0, fmt.Errorf("start_timeout %q is 10s to 1h", b.StartTimeout)
		}
	}
	if b.MaxLifetime != "" {
		if lifetime, err = time.ParseDuration(b.MaxLifetime); err != nil || lifetime < time.Minute || lifetime > 7*24*time.Hour {
			return 0, 0, fmt.Errorf("max_lifetime %q is 1m to 168h", b.MaxLifetime)
		}
	}
	return start, lifetime, nil
}

// LocalSandbox is the local sandbox kind's block. Its instances are NOT
// isolated: a run's tools execute as host processes with the server's
// privileges, in a directory laid out like an instance. It gives the shell
// on a machine without Docker, and is for development only.
type LocalSandbox struct {
	// Dir is where instance directories are made. Empty is
	// humagen/sandbox in the user cache directory.
	Dir string `json:"dir,omitempty"`
}

var runtimeName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)

// DefaultSandboxImage is the docker sandbox's image when the spec names
// none: a shell, the busybox tools and python3.
const DefaultSandboxImage = "python:3.13-alpine"

// Sandbox runtimes the docker kind knows by name.
const (
	RuntimeGVisor = "runsc"
	RuntimeRunc   = "runc"
)

// Knowledge is how knowledge sources are searched.
type Knowledge struct {
	// Embedder gives passages vectors, and search then fuses vector and
	// lexical rankings: none (the default, lexical only), hashing, openai or
	// vertex.
	Embedder Slot `json:"embedder,omitzero"`
}

// Memory is how memory and files are searched on each server.
type Memory struct {
	// SearchCacheBytes is how many bytes of searched files each server
	// process keeps in memory: each file's words and text, by its content,
	// least recently searched dropped first. A tree changed since the last
	// search reads only the files that changed. Left out, 128 MiB.
	SearchCacheBytes int64 `json:"search_cache_bytes,omitempty"`
}

func (m Memory) check() error {
	if m.SearchCacheBytes < 0 {
		return fmt.Errorf("memory: search_cache_bytes %d is negative; give a number of bytes, or leave it out for %d", m.SearchCacheBytes, int64(drive.DefaultSearchCache))
	}
	return nil
}

// GroqSpeech is the block of the groq and openai speech kinds: an
// OpenAI-compatible audio API, Groq's or OpenAI's. Every field has a
// default, so `kind: groq` alone is enough with GROQ_API_KEY set, and
// `kind: openai` with OPENAI_API_KEY.
type GroqSpeech struct {
	// BaseURL is where the API is. Empty is the kind's own.
	BaseURL string `json:"base_url,omitempty"`
	// Key is the API key's reference. Left out: env:GROQ_API_KEY, or
	// env:OPENAI_API_KEY for openai.
	Key *Ref `json:"key,omitempty"`
	// Model transcribes. Empty is whisper-large-v3-turbo, or whisper-1.
	Model string `json:"model,omitempty"`
	// SpeechModel and Voice speak. Empty are canopylabs/orpheus-v1-english
	// and autumn, or tts-1 and alloy.
	SpeechModel string `json:"speech_model,omitempty"`
	Voice       string `json:"voice,omitempty"`
	// MaxBytes caps one voice note. Empty is 25 MiB, each provider's cap.
	MaxBytes int64 `json:"max_bytes,omitempty"`
	// Timeout bounds one request. Empty is 60s.
	Timeout string `json:"timeout,omitempty"`
}

// Groq's defaults, for the groq model and speech kinds.
const (
	GroqBaseURL = speech.GroqBaseURL
	GroqKey     = "env:GROQ_API_KEY"
	// OpenAISpeechKey is the openai speech kind's key when left out.
	OpenAISpeechKey = "env:OPENAI_API_KEY"
	// MaxSpeechBytes bounds max_bytes.
	MaxSpeechBytes int64 = 100 << 20
	// MaxSpeechTimeout bounds timeout.
	MaxSpeechTimeout = 10 * time.Minute
)

// TimeoutOr is the block's timeout, or def when it is left out.
func (g GroqSpeech) TimeoutOr(def time.Duration) time.Duration {
	if d, err := time.ParseDuration(g.Timeout); err == nil && d > 0 {
		return d
	}
	return def
}

// KeyRef is the block's key reference, or env:GROQ_API_KEY.
func (g GroqSpeech) KeyRef() string { return g.KeyRefFor("groq") }

// KeyRefFor is the block's key reference, or the kind's default.
func (g GroqSpeech) KeyRefFor(kind string) string {
	switch {
	case g.Key.Set():
		return g.Key.Ref
	case kind == "openai":
		return OpenAISpeechKey
	}
	return GroqKey
}

// checkSpeech refuses a speech kind that could not be built at start.
func checkSpeech(s Slot) error {
	if s.Kind != "groq" && s.Kind != "openai" {
		return nil
	}
	b, err := Block[GroqSpeech](s)
	if err != nil {
		return fmt.Errorf("system: speech: %s: %w", s.Kind, err)
	}
	if err := checkBaseURL(b.BaseURL); err != nil {
		return fmt.Errorf("system: speech: %s: %w", s.Kind, err)
	}
	if b.MaxBytes < 0 || b.MaxBytes > MaxSpeechBytes {
		return fmt.Errorf("system: speech: %s: max_bytes is at most %d", s.Kind, MaxSpeechBytes)
	}
	if b.Timeout != "" {
		if d, err := time.ParseDuration(b.Timeout); err != nil || d <= 0 || d > MaxSpeechTimeout {
			return fmt.Errorf("system: speech: %s: timeout is a duration up to %s, such as 60s", s.Kind, MaxSpeechTimeout)
		}
	}
	return nil
}

// HashingEmbedder is the hashing embedder kind's block: deterministic, no
// model and no network. It matches shared words and word stems, not meaning.
type HashingEmbedder struct {
	Dimensions int `json:"dimensions,omitempty"`
}

// OpenAIEmbedder is the openai embedder kind's block: any server with an
// OpenAI-compatible /embeddings endpoint.
type OpenAIEmbedder struct {
	BaseURL    string `json:"base_url,omitempty"`
	Model      string `json:"model"`
	Dimensions int    `json:"dimensions"`
	Key        *Ref   `json:"key,omitempty"`
}

// VertexEmbedder is the vertex embedder kind's block: Vertex AI with
// Application Default Credentials. Model and dimensions default to
// gemini-embedding-001 at 768.
type VertexEmbedder struct {
	Project    string `json:"project"`
	Location   string `json:"location,omitempty"`
	Model      string `json:"model,omitempty"`
	Dimensions int    `json:"dimensions,omitempty"`
}

// S3 is the s3 blob kind's block.
type S3 struct {
	Bucket    string `json:"bucket"`
	Region    string `json:"region,omitempty"`
	Endpoint  string `json:"endpoint,omitempty"`
	Prefix    string `json:"prefix,omitempty"`
	PathStyle bool   `json:"path_style,omitempty"`
	AccessKey *Ref   `json:"access_key,omitempty"`
	SecretKey *Ref   `json:"secret_key,omitempty"`
}

// Execution bounds what runs.
type Execution struct {
	Workspace   string `json:"workspace,omitempty"`
	Concurrency int    `json:"concurrency,omitempty"`
	MaxDepth    int    `json:"max_depth,omitempty"`
	MaxFanOut   int    `json:"max_fan_out,omitempty"`
	// LedgerRetention is how long the run ledger keeps a run after it ended
	// (ledger_retention.go): whole days, such as "90d", or a Go duration, at
	// least 7 days; "off" keeps every run. Left out, 90 days.
	LedgerRetention string `json:"ledger_retention,omitempty"`
	// IsolatedWorkingFiles enables durable file checkpoints in compatible
	// isolated images when the platform has shared state and blobs.
	IsolatedWorkingFiles bool `json:"isolated_working_files,omitempty"`
	// ScheduleCatchUp is how far back a process that becomes the leader
	// fires the schedule occurrences that fell due while no process led,
	// such as during a handover, each once: a Go duration from 0 to 24h. 0
	// fires none of them. Left out, 1h.
	ScheduleCatchUp string `json:"schedule_catch_up,omitempty"`
	// EventPartitions is how many parts each workspace's run events are
	// split into, by run, for the servers to fold: each part is read by
	// one server at a time, and the parts spread across the servers, so
	// more servers fold one busy workspace faster. Every server of a
	// deployment must have the same value. Left out, 1: one server folds a
	// workspace's events at a time. At most MaxEventPartitions.
	EventPartitions int `json:"event_partitions,omitempty"`
	// RetiredBuiltin is what execution.builtin held: the model the
	// platform's agents once ran on. It is no longer read. A config that
	// still has it loads with a note (Parse), and it is never written.
	RetiredBuiltin json.RawMessage `json:"builtin,omitempty"`
}

// Bounds of execution.schedule_catch_up.
const (
	DefaultScheduleCatchUp = time.Hour
	MaxScheduleCatchUp     = 24 * time.Hour
)

// CatchUp is how far back a new leader fires missed schedule occurrences
// (ScheduleCatchUp): DefaultScheduleCatchUp when left out, 0 for none.
func (e Execution) CatchUp() (time.Duration, error) {
	if e.ScheduleCatchUp == "" {
		return DefaultScheduleCatchUp, nil
	}
	d, err := time.ParseDuration(e.ScheduleCatchUp)
	if err != nil || d < 0 || d > MaxScheduleCatchUp {
		return 0, fmt.Errorf("execution: schedule_catch_up %q is not a duration from 0 to %s, such as 1h", e.ScheduleCatchUp, MaxScheduleCatchUp)
	}
	return d, nil
}

// MaxEventPartitions is the most parts execution.event_partitions may split
// a workspace's run events into. Each part holds a consumer lease and a
// reader on the bus while its workspace is active.
const MaxEventPartitions = 64

// Maintenance is how the leader's pass of workspace maintenance runs: every
// workspace every 15 minutes, raising and resolving suggestions (RFC 0019).
type Maintenance struct {
	// Workers is how many workspaces one pass maintains at once, each on its
	// own. Left out, DefaultMaintenanceWorkers; at most
	// MaxMaintenanceWorkers.
	Workers int `json:"workers,omitempty"`
}

// The bounds of Maintenance.Workers.
const (
	DefaultMaintenanceWorkers = 4
	MaxMaintenanceWorkers     = 64
)

// check refuses a worker count outside 1 to MaxMaintenanceWorkers. Zero is
// the default.
func (m Maintenance) check() error {
	if m.Workers < 0 || m.Workers > MaxMaintenanceWorkers {
		return fmt.Errorf("maintenance: workers: %d is outside 1 to %d", m.Workers, MaxMaintenanceWorkers)
	}
	return nil
}

// AuditLimits is how many records each workspace's audit logs keep
// (docs/reference/spec.md, Audit log capacity). A log at its cap first
// removes records older than the workspace's retention
// (workspace.inbox_retention), and refuses what it cannot record only when
// every record it holds is younger: an audited change, or a read by
// exception, is then refused, never made unrecorded.
type AuditLimits struct {
	ShardCounts bool `json:"shard_counts,omitempty"`
	// MaxRecords is how many records of changes, a run's egress among
	// them, one workspace's audit log keeps. Left out, 100000.
	MaxRecords int `json:"max_records,omitempty"`
	// MaxReadRecords is how many reads by exception (projects:govern) one
	// workspace's read audit keeps. Left out, 100000.
	MaxReadRecords int `json:"max_read_records,omitempty"`
}

// The bounds of an audit log's cap.
const (
	MinAuditRecords = 1000
	MaxAuditRecords = 100_000_000
)

func (a AuditLimits) check() error {
	for _, f := range []struct {
		name string
		n    int
	}{{"max_records", a.MaxRecords}, {"max_read_records", a.MaxReadRecords}} {
		if f.n != 0 && (f.n < MinAuditRecords || f.n > MaxAuditRecords) {
			return fmt.Errorf("audit: %s: %d is outside %d to %d", f.name, f.n, MinAuditRecords, MaxAuditRecords)
		}
	}
	return nil
}

// Rooms is how a conversation with many readers is read, and how fast runs
// start in it (pkg/rooms). Each default is far above what an ordinary
// conversation reaches, so leaving it out changes nothing for one.
type Rooms struct {
	// CoalesceAbove is how many readers a conversation has on one server
	// before each is sent at once only what involves them, and the rest as
	// a page every TailInterval. Left out, 200.
	CoalesceAbove int `json:"coalesce_above,omitempty"`
	// TailInterval is how often a large conversation's page is sent, a Go
	// duration from 500ms to 1m. Left out, 3s.
	TailInterval string `json:"tail_interval,omitempty"`
	// MaxRunsPerMinute is how many runs one conversation starts in any
	// minute. Left out, 600.
	MaxRunsPerMinute int `json:"max_runs_per_minute,omitempty"`
	// MaxRunsPerPerson is how many runs one person has in flight at once.
	// Left out, 25.
	MaxRunsPerPerson int `json:"max_runs_per_person,omitempty"`
	// MaxMessagesPerPerson is how many messages one person posts in a
	// workspace's threads in any minute. Left out, 30.
	MaxMessagesPerPerson int `json:"max_messages_per_person,omitempty"`
	// MaxMessagesPerProject is how many messages one project, its root
	// included, takes in any minute. Left out, 120.
	MaxMessagesPerProject int `json:"max_messages_per_project,omitempty"`
}

// Checkouts bound a session's repositories in its runs' sandboxes: the
// commits one host keeps and downloads at once, how large one repository
// and one run's repositories may be, and how long they may take. Each field
// left out is pkg/checkouts' default.
type Checkouts struct {
	// CacheBytes bounds the commits kept on one host, as its disk is
	// charged (blocks and inodes). Left out, 8 GiB.
	CacheBytes int64 `json:"cache_bytes,omitempty"`
	// WorkspaceBytes is one workspace's share of them. Left out, 2 GiB. It
	// must hold one repository's download in flight.
	WorkspaceBytes int64 `json:"workspace_bytes,omitempty"`
	// Fills is how many commits one host downloads at once. Left out, 4.
	Fills int `json:"fills,omitempty"`
	// RepoBytes and RepoFiles bound one repository's files. Left out,
	// 256 MiB and 20,000.
	RepoBytes int64 `json:"repo_bytes,omitempty"`
	RepoFiles int   `json:"repo_files,omitempty"`
	// RunBytes bounds all of one run's repositories together, at least
	// RepoBytes. Left out, 1 GiB.
	RunBytes int64 `json:"run_bytes,omitempty"`
	// RepoTimeout bounds one repository's download, and RunTimeout all of
	// a run's, Go durations from 10s to 30m. Left out, 2m and 4m.
	RepoTimeout string `json:"repo_timeout,omitempty"`
	RunTimeout  string `json:"run_timeout,omitempty"`
}

// Limits is the block as pkg/checkouts reads it. Zero fields stay zero, its
// defaults.
func (c Checkouts) Limits() (checkouts.Limits, error) {
	l := checkouts.Limits{CacheBytes: c.CacheBytes, TenantBytes: c.WorkspaceBytes, Fills: c.Fills,
		RepoBytes: c.RepoBytes, RepoFiles: c.RepoFiles, RunBytes: c.RunBytes}
	for _, f := range []struct {
		name, v string
		to      *time.Duration
	}{{"repo_timeout", c.RepoTimeout, &l.RepoTimeout}, {"run_timeout", c.RunTimeout, &l.RunTimeout}} {
		if f.v == "" {
			continue
		}
		d, err := time.ParseDuration(f.v)
		if err != nil || d <= 0 {
			return l, fmt.Errorf("checkouts: %s %q is not a duration, such as 2m", f.name, f.v)
		}
		*f.to = d
	}
	return l, l.Check()
}

// DataGuard is how a process reaches the model data guard.
type DataGuard struct {
	// MaxConns is the most connections one process holds to the guard at
	// once, for chat and for embeddings each; a request past it waits for
	// one. Left out, 4.
	MaxConns int `json:"max_conns,omitempty"`
}

// Bounds on data_guard.max_conns.
const (
	DefaultDataGuardConns = dataguard.DefaultMaxConns
	MaxDataGuardConns     = dataguard.MaxConns
)

func (g DataGuard) check() error {
	if g.MaxConns < 0 || g.MaxConns > MaxDataGuardConns {
		return fmt.Errorf("data_guard: max_conns is 1 to %d, or left out", MaxDataGuardConns)
	}
	return nil
}

// Config is the rooms block as pkg/rooms reads it, its defaults filled.
func (r Rooms) Config() (rooms.Config, error) {
	c := rooms.Config{CoalesceAbove: r.CoalesceAbove, RoomRunsPerMinute: r.MaxRunsPerMinute, PersonRuns: r.MaxRunsPerPerson,
		PersonPostsPerMinute: r.MaxMessagesPerPerson, ProjectPostsPerMinute: r.MaxMessagesPerProject}
	if r.TailInterval != "" {
		d, err := time.ParseDuration(r.TailInterval)
		if err != nil {
			return c, fmt.Errorf("rooms: tail_interval %q is not a duration, such as 3s", r.TailInterval)
		}
		c.TailInterval = d
	}
	if err := c.Check(); err != nil {
		return c, err
	}
	return c.Defaults(), nil
}

var (
	identifier = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)
	envVar     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

// Defaults fills every empty field with what humagen uses for it.
func (s *System) Defaults() {
	if s.Metadata.Name == "" {
		s.Metadata.Name = deploynames.Name
	}
	if s.Metadata.DisplayName == "" {
		s.Metadata.DisplayName = "Humagen"
	}
	sp := &s.Spec
	if sp.Server.Addr == "" {
		sp.Server.Addr = "127.0.0.1:8080"
	}
	if sp.Server.PublicURL == "" {
		sp.Server.PublicURL = DefaultPublicURL
	}
	if sp.Server.Role == "" {
		sp.Server.Role = "all"
	}
	if sp.Server.Replicas == 0 {
		sp.Server.Replicas = 1
	}
	if sp.Server.GitHubLinks == "" {
		sp.Server.GitHubLinks = GitHubLinksAuto
	}
	if sp.Auth.Kind == "" {
		sp.Auth.Kind = "dev"
	}
	if sp.Auth.Tenant == (Tenancy{}) {
		sp.Auth.Tenant.Fixed = "default"
	}
	if sp.Auth.Groups.Claim == "" {
		sp.Auth.Groups.Claim = "groups"
	}
	if sp.Stores.Kind == "" {
		sp.Stores.Kind = "memory"
	}
	// Postgres first: stores on Postgres put the bus there too, so replicas
	// on one database share one stream with nothing else to run.
	if sp.Bus.Kind == "" {
		sp.Bus.Kind = "memory"
		if sp.Stores.Kind == "postgres" {
			sp.Bus.Kind = "postgres"
		}
	}
	if sp.Blobs.Kind == "" {
		sp.Blobs.Kind = "disk"
	}
	if sp.Knowledge.Embedder.Kind == "" {
		sp.Knowledge.Embedder.Kind = "none"
	}
	if sp.Egress.Kind == "" {
		sp.Egress.Kind = "none"
	}
	if sp.Execution.MaxDepth == 0 {
		sp.Execution.MaxDepth = 4
	}
	if sp.Execution.MaxFanOut == 0 {
		sp.Execution.MaxFanOut = 16
	}
	// One run calling another needs two places, and one is always kept for
	// the runs that answer, so four lets calls nest without waiting.
	if sp.Execution.Concurrency == 0 {
		sp.Execution.Concurrency = 4
	}
	if sp.Execution.ScheduleCatchUp == "" {
		sp.Execution.ScheduleCatchUp = DefaultScheduleCatchUp.String()
	}
	if sp.Execution.EventPartitions == 0 {
		sp.Execution.EventPartitions = 1
	}
	if sp.Server.DrainGrace == "" {
		sp.Server.DrainGrace = DefaultDrainGrace.String()
	}
	if sp.Server.ShutdownTimeout == "" {
		sp.Server.ShutdownTimeout = DefaultShutdownTimeout.String()
	}
	if sp.Rooms.CoalesceAbove == 0 {
		sp.Rooms.CoalesceAbove = rooms.DefaultCoalesceAbove
	}
	if sp.Rooms.TailInterval == "" {
		sp.Rooms.TailInterval = rooms.DefaultTailInterval.String()
	}
	if sp.Rooms.MaxRunsPerMinute == 0 {
		sp.Rooms.MaxRunsPerMinute = rooms.DefaultRoomRunsPerMinute
	}
	if sp.Rooms.MaxRunsPerPerson == 0 {
		sp.Rooms.MaxRunsPerPerson = rooms.DefaultPersonRuns
	}
	if sp.Rooms.MaxMessagesPerPerson == 0 {
		sp.Rooms.MaxMessagesPerPerson = rooms.DefaultPersonPostsPerMinute
	}
	if sp.Rooms.MaxMessagesPerProject == 0 {
		sp.Rooms.MaxMessagesPerProject = rooms.DefaultProjectPostsPerMinute
	}
	if sp.DataGuard.MaxConns == 0 {
		sp.DataGuard.MaxConns = DefaultDataGuardConns
	}
	if sp.Maintenance.Workers == 0 {
		sp.Maintenance.Workers = DefaultMaintenanceWorkers
	}
	if sp.Audit.MaxRecords == 0 {
		sp.Audit.MaxRecords = audit.DefaultMaxRecords
	}
	if sp.Audit.MaxReadRecords == 0 {
		sp.Audit.MaxReadRecords = readaudit.DefaultMaxRecords
	}
}

// Tenant is the fixed tenant, or empty when it comes from a claim.
func (s System) Tenant() string { return s.Spec.Auth.Tenant.Fixed }

func (s System) check(kinds Kinds) error {
	sp := s.Spec
	if err := sp.Connections.check(sp.Server.PublicURL); err != nil {
		return err
	}
	if err := sp.Notifications.check(); err != nil {
		return err
	}
	if s.Metadata.Name != "" && !identifier.MatchString(s.Metadata.Name) {
		return fmt.Errorf("system: metadata.name %q: lowercase letters, digits and dashes", s.Metadata.Name)
	}
	if strings.ContainsAny(s.Metadata.DisplayName, "\r\n\t<>") || len(s.Metadata.DisplayName) > 80 {
		return fmt.Errorf("system: metadata.display_name is plain text on one line, at most 80 characters")
	}
	if err := sp.Branding.check(true); err != nil {
		return fmt.Errorf("system: %w", err)
	}
	if t := sp.Auth.Tenant; t.Fixed != "" && t.Claim != "" {
		return fmt.Errorf("system: auth.tenant: fixed or claim, not both")
	}
	for name, vars := range sp.SecretEnv {
		for _, v := range vars {
			if !envVar.MatchString(v) || legacy.SignInSecret(v) {
				return fmt.Errorf("system: secret_env.%s: %q cannot be referenced by a client", name, v)
			}
		}
	}
	for name, starts := range sp.PersonRefs {
		for _, start := range starts {
			if err := credentials.CheckStart(start); err != nil {
				return fmt.Errorf("system: person_refs.%s: %w", name, err)
			}
		}
	}
	if err := credentials.CheckStarts(sp.PersonRefs); err != nil {
		return fmt.Errorf("system: person_refs: %w", err)
	}
	slots := []struct {
		name string
		slot Slot
	}{{SlotAuth, sp.Auth.Slot}, {SlotStores, sp.Stores}, {SlotBus, sp.Bus}, {SlotBlobs, sp.Blobs}, {SlotEmbedder, sp.Knowledge.Embedder}, {SlotSpeech, sp.Speech}, {SlotRealtime, sp.Realtime}, {SlotDeploy, sp.Deploy}, {SlotSandbox, sp.Sandbox}, {SlotEgress, sp.Egress}}
	for _, e := range sp.Extensions {
		slots = append(slots, struct {
			name string
			slot Slot
		}{SlotExtensions, e})
	}
	// A child at depth d triggers with d hops and its run events carry one
	// more, so the deepest child must stay within the bus's hop limit.
	if d := sp.Execution.MaxDepth; d < 0 || d > bus.DefaultMaxHops-1 {
		return fmt.Errorf("system: execution.max_depth: %d is outside 1 to %d, the bus's hop limit less one", d, bus.DefaultMaxHops-1)
	}
	if n := sp.Execution.EventPartitions; n < 0 || n > MaxEventPartitions {
		return fmt.Errorf("system: execution.event_partitions: %d is outside 1 to %d", n, MaxEventPartitions)
	}
	if _, _, err := ParseLedgerRetention(sp.Execution.LedgerRetention); err != nil {
		return fmt.Errorf("system: execution.ledger_retention: %w", err)
	}
	if _, err := sp.Rooms.Config(); err != nil {
		return fmt.Errorf("system: %w", err)
	}
	if err := sp.DataGuard.check(); err != nil {
		return fmt.Errorf("system: %w", err)
	}
	if _, err := sp.Checkouts.Limits(); err != nil {
		return fmt.Errorf("system: %w", err)
	}
	if _, err := sp.Execution.CatchUp(); err != nil {
		return fmt.Errorf("system: %w", err)
	}
	if err := sp.Maintenance.check(); err != nil {
		return fmt.Errorf("system: %w", err)
	}
	if err := sp.Memory.check(); err != nil {
		return fmt.Errorf("system: %w", err)
	}
	if err := sp.Audit.check(); err != nil {
		return fmt.Errorf("system: %w", err)
	}
	if err := sp.Server.check(); err != nil {
		return fmt.Errorf("system: %w", err)
	}
	if err := sp.Telemetry.Check(); err != nil {
		return fmt.Errorf("system: %w", err)
	}
	if err := sp.Server.A2A.Check(sp.Server.PublicURL, sp.Auth.Kind); err != nil {
		return fmt.Errorf("system: %w", err)
	}
	if err := CheckA2APeers(sp.A2APeers); err != nil {
		return fmt.Errorf("system: %w", err)
	}
	if sp.Bus.Kind == "redis" {
		return errors.New("system: bus: the redis bus was removed; use kind: postgres, which shares the stores' database, or leave bus out")
	}
	if r := sp.Server.Role; r != "" && !slices.Contains(Roles, r) {
		return fmt.Errorf("system: server.role: %q is not all, api or worker", r)
	}
	if r := sp.Server.Role; (r == "api" || r == "worker") && sp.Stores.Kind != "postgres" {
		return fmt.Errorf("system: server.role: %s shares the run queue with other processes; set stores.kind: postgres", r)
	}
	if sp.Bus.Kind == "postgres" && sp.Stores.Kind != "postgres" {
		return errors.New("system: bus: kind postgres shares the stores' database; set stores.kind: postgres")
	}
	// A bus left out follows the stores the file declares, as server.role
	// does: a file with more than one replica says stores.kind: postgres,
	// and keeps blobs and a session's files where every process reads them.
	// The start checks again, on what it opens.
	if err := CheckReplicas(sp.Server.Replicas, sp.shared()); err != nil {
		return fmt.Errorf("system: %w", err)
	}
	for _, x := range slots {
		if err := kinds.check(x.name, x.slot); err != nil {
			return fmt.Errorf("system: %s: %w", x.name, err)
		}
	}
	if err := checkSpeech(sp.Speech); err != nil {
		return err
	}
	if err := checkRealtime(sp.Realtime); err != nil {
		return err
	}
	return checkEmbedder(sp.Knowledge.Embedder)
}

// checkEmbedder refuses an embedder that could not be built at start.
func checkEmbedder(e Slot) error {
	switch e.Kind {
	case "hashing":
		if b, err := Block[HashingEmbedder](e); err != nil || b.Dimensions < 0 {
			return errors.New("system: knowledge.embedder: hashing dimensions must not be negative")
		}
	case "openai":
		if b, err := Block[OpenAIEmbedder](e); err != nil || b.Model == "" || b.Dimensions <= 0 {
			return errors.New("system: knowledge.embedder: openai needs model and dimensions")
		}
	case "vertex":
		if b, err := Block[VertexEmbedder](e); err != nil || b.Project == "" || b.Dimensions < 0 {
			return errors.New("system: knowledge.embedder: vertex needs project")
		}
	}
	return nil
}

// builtinBlock is the block type of each built-in kind, so a built-in is
// checked when the file is read.
func builtinBlock(slot, kind string) (any, bool) {
	switch slot + "." + kind {
	case "auth.dev", "auth.tailscale", "stores.memory", "bus.memory", "blobs.memory", "deploy.local", "sandbox.unisolated", "embedder.none", "egress.none", "speech.none", "realtime.none":
		return &struct{}{}, true
	case "deploy.compose":
		return &Compose{}, true
	case "deploy.kubernetes":
		return &Kubernetes{}, true
	case "auth.oidc":
		return &OIDC{}, true
	case "auth.iap":
		return &IAP{}, true
	case "auth.mock":
		return &Mock{}, true
	case "bus.postgres":
		// The bus shares the stores' database, so it has nothing of its own.
		return &struct{}{}, true
	case "stores.postgres":
		return &URLBlock{}, true
	case "blobs.disk":
		return &Disk{}, true
	case "blobs.s3":
		return &S3{}, true
	case "blobs.gcs":
		return &GCS{}, true
	case "embedder.hashing":
		return &HashingEmbedder{}, true
	case "embedder.openai":
		return &OpenAIEmbedder{}, true
	case "embedder.vertex":
		return &VertexEmbedder{}, true
	case "models.anthropic", "models.openai", "models.google", "models.groq", "models.fireworks":
		return &ModelBlock{}, true
	case "speech.groq", "speech.openai":
		return &GroqSpeech{}, true
	case "realtime.openai":
		return &RealtimeVoice{}, true
	case "connectors.snowflake":
		return &SnowflakeConnector{}, true
	case "connectors.gcs", "connectors.s3":
		return &StorageConnector{}, true
	case "connectors.bigquery":
		return &BigQueryConnector{}, true
	case "tools.mcp":
		return &MCP{}, true
	case "sandbox.docker":
		return &DockerSandbox{}, true
	case "sandbox.kubernetes":
		return &KubernetesSandbox{}, true
	case "sandbox.local":
		return &LocalSandbox{}, true
	case "egress.gate":
		return &EgressGate{}, true
	}
	return nil, false
}

// Kinds is which kinds a binary has beyond the built-ins, by slot.
type Kinds map[string][]string

func (k Kinds) check(slot string, s Slot) error {
	if s.Kind == "" {
		return nil
	}
	if blk, ok := builtinBlock(slot, s.Kind); ok {
		if err := s.Decode(blk); err != nil {
			return fmt.Errorf("%s: %w", s.Kind, err)
		}
		return checkBlock(slot+"."+s.Kind, blk)
	}
	if k == nil {
		return nil
	}
	for _, name := range k[slot] {
		if name == s.Kind {
			// A registered kind decodes its own block when it is built.
			return nil
		}
	}
	return fmt.Errorf("kind %q is not one this binary has (%s)", s.Kind, strings.Join(append(append([]string{}, Builtin[slot]...), k[slot]...), ", "))
}

// kubeName is a Kubernetes object's name: a DNS subdomain.
var kubeName = regexp.MustCompile(`^[a-z0-9]([-a-z0-9.]{0,251}[a-z0-9])?$`)

// checkKubernetesSandbox enforces what the kubernetes sandbox needs. The
// Humagen SDK's driver checks the rest when it is built.
func checkKubernetesSandbox(b *KubernetesSandbox) error {
	for name, v := range map[string]string{"namespace": b.Namespace, "runtime_class": b.RuntimeClass, "service_account": b.ServiceAccount} {
		if v != "" && !kubeName.MatchString(v) {
			return fmt.Errorf("%s %q is not a Kubernetes name", name, v)
		}
	}
	if len(b.Namespace) > 63 {
		return fmt.Errorf("namespace %q is longer than 63 characters", b.Namespace)
	}
	if b.InsecureDevelopmentRuntime && b.RuntimeClass != "" {
		return errors.New("insecure_development_runtime runs pods without a RuntimeClass; leave runtime_class out")
	}
	if p := b.SeccompProfile; p != "" && p != "RuntimeDefault" && (!strings.HasPrefix(p, "localhost/") || p == "localhost/" || strings.Contains(p, "..")) {
		return fmt.Errorf("seccomp_profile %q is RuntimeDefault or localhost/PATH", p)
	}
	r := b.Resources
	if b.PodPIDsLimit < 0 || b.Max < 0 || r.CPUMillis < 0 || r.MemoryBytes < 0 || r.PIDs < 0 || r.DiskBytes < 0 || r.WorkBytes < 0 || r.PersonBytes < 0 {
		return errors.New("pod_pids_limit, max and resources are not negative")
	}
	if _, _, err := b.Durations(); err != nil {
		return err
	}
	return nil
}

// checkBlock enforces what a decoded built-in block needs.
func checkBlock(where string, blk any) error {
	switch b := blk.(type) {
	case *OIDC:
		if b.Issuer == "" || b.ClientID == "" || b.Audience == "" {
			return fmt.Errorf("%s: issuer, client_id and audience are required", where)
		}
	case *IAP:
		// Empty is $HUMAGEN_IAP_AUDIENCE, read when the server starts.
		if b.Audience != "" {
			if err := CheckIAPAudience(b.Audience); err != nil {
				return fmt.Errorf("%s: %w", where, err)
			}
		}
	case *URLBlock:
		if !b.URL.Set() {
			return fmt.Errorf("%s: url is required, as {ref: env:NAME}", where)
		}
		if b.MaxConns < 0 || b.MaxConns > MaxPostgresConns {
			return fmt.Errorf("%s: max_conns is 1 to %d, or left out", where, MaxPostgresConns)
		}
		if b.MinConns < 0 || b.MinConns > MaxPostgresConns {
			return fmt.Errorf("%s: min_conns is 0 to %d", where, MaxPostgresConns)
		}
		if b.MaxConns > 0 && b.MinConns > b.MaxConns {
			return fmt.Errorf("%s: min_conns %d is more than max_conns %d", where, b.MinConns, b.MaxConns)
		}
	case *DockerSandbox:
		if b.Runtime != "" && !runtimeName.MatchString(b.Runtime) {
			return fmt.Errorf("%s: runtime %q is not a runtime's name", where, b.Runtime)
		}
		if b.Max < 0 {
			return fmt.Errorf("%s: max must be a non-negative count", where)
		}
		if err := checkComputerClasses(b.ComputerClasses); err != nil {
			return fmt.Errorf("%s: computer_classes: %w", where, err)
		}
		if err := checkSandboxHost(b.Host, b.TLSDir); err != nil {
			return fmt.Errorf("%s: %w", where, err)
		}
	case *KubernetesSandbox:
		if err := checkKubernetesSandbox(b); err != nil {
			return fmt.Errorf("%s: %w", where, err)
		}
	case *EgressGate:
		for name, addr := range map[string]string{"listen": b.Listen, "address": b.Address} {
			if addr == "" {
				continue
			}
			host, port, err := net.SplitHostPort(addr)
			if err == nil {
				_, err = strconv.ParseUint(port, 10, 16)
			}
			if err != nil || strings.ContainsAny(host, " /@") || name == "address" && (host == "" || port == "0") {
				return fmt.Errorf("%s: %s %q is not host:port", where, name, addr)
			}
		}
		if b.Address == "" {
			if host, _, _ := net.SplitHostPort(b.Listen); b.Listen != "" && (host == "" || net.ParseIP(host).IsUnspecified()) {
				return fmt.Errorf("%s: listen %q is every address, so address must say which one instances reach", where, b.Listen)
			}
		}
		if b.Network != "" && !runtimeName.MatchString(b.Network) {
			return fmt.Errorf("%s: network %q is not a Docker network's name", where, b.Network)
		}
	case *SnowflakeConnector:
		if b.Account == "" || b.Database == "" || b.Warehouse == "" || b.Role == "" || !b.Credential.Set() {
			return fmt.Errorf("%s: account, database, warehouse, role and credential are required", where)
		}
		if b.MaxRows < 0 || b.MaxRows > 10000 {
			return fmt.Errorf("%s: max_rows is at most 10000", where)
		}
		if b.Timeout != "" {
			if d, err := time.ParseDuration(b.Timeout); err != nil || d < time.Second || d > 10*time.Minute {
				return fmt.Errorf("%s: timeout is 1s to 10m", where)
			}
		}
	case *StorageConnector:
		if b.Bucket == "" || !b.Credential.Set() {
			return fmt.Errorf("%s: bucket and credential are required", where)
		}
	case *BigQueryConnector:
		if b.Project == "" {
			return fmt.Errorf("%s: project is required", where)
		}
		if b.MaxBytesBilled < 0 || b.MaxRows < 0 {
			return fmt.Errorf("%s: max_bytes_billed and max_rows are not negative", where)
		}
		if b.Timeout != "" {
			if d, err := time.ParseDuration(b.Timeout); err != nil || d <= 0 {
				return fmt.Errorf("%s: timeout is a duration, such as 60s", where)
			}
		}
	case *GCS:
		if b.Bucket == "" {
			return fmt.Errorf("%s: bucket is required", where)
		}
	case *S3:
		if b.Bucket == "" {
			return fmt.Errorf("%s: bucket is required", where)
		}
		if b.AccessKey.Set() != b.SecretKey.Set() {
			return fmt.Errorf("%s: access_key and secret_key go together", where)
		}
	}
	return nil
}

var computerClassName = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

func checkComputerClasses(classes []ComputerClass) error {
	if len(classes) > 16 {
		return errors.New("at most 16 classes")
	}
	seen := make(map[string]bool)
	for _, c := range classes {
		switch {
		case !computerClassName.MatchString(c.Name) || c.Name == "default" || seen[c.Name]:
			return fmt.Errorf("%q must be a distinct name other than default, starting with a lowercase letter and using up to 32 lowercase letters, digits or hyphens", c.Name)
		case c.CPUMillis < 100 || c.CPUMillis > 64000:
			return fmt.Errorf("%s: cpu_millis is 100 to 64000", c.Name)
		case c.MemoryMiB < 64 || c.MemoryMiB > 131072:
			return fmt.Errorf("%s: memory_mib is 64 to 131072", c.Name)
		case c.DiskMiB < 16 || c.DiskMiB > 65536:
			return fmt.Errorf("%s: disk_mib is 16 to 65536", c.Name)
		case c.PIDs < 32 || c.PIDs > 8192:
			return fmt.Errorf("%s: pids is 32 to 8192", c.Name)
		}
		seen[c.Name] = true
	}
	return nil
}

// checkSandboxHost checks a docker sandbox's host and tls_dir. A daemon on
// plain TCP is root on its machine for anyone who reaches it, so tcp://
// needs tls_dir.
func checkSandboxHost(host, tlsDir string) error {
	if host == "" {
		if tlsDir != "" {
			return errors.New("tls_dir needs a host")
		}
		return nil
	}
	scheme, rest, _ := strings.Cut(host, "://")
	switch {
	case rest == "" || strings.ContainsAny(host, " \t\n"):
		return fmt.Errorf("host %q is not a daemon address", host)
	case scheme == "tcp" && tlsDir == "":
		return fmt.Errorf("host %q is tcp://, which needs tls_dir", host)
	case scheme != "tcp" && scheme != "ssh" && scheme != "unix":
		return fmt.Errorf("host %q: want tcp://, ssh:// or unix://", host)
	case tlsDir != "" && !filepath.IsAbs(tlsDir):
		return fmt.Errorf("tls_dir %q is not an absolute path", tlsDir)
	}
	return nil
}

// Block decodes a built-in kind's block. It is for internal/app, after Check.
func Block[T any](s Slot) (T, error) {
	var v T
	err := s.Decode(&v)
	return v, err
}

// MustJSON is json.Marshal for values that cannot fail.
func MustJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}
