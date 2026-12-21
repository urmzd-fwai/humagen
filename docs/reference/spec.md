# The Humagen spec

Humagen is configured in one language: versioned YAML documents (JSON works too)
of two kinds, each with one owner.

| Kind | Says | Owned by | Takes effect |
|------|------|----------|--------------|
| `System` | how and where Humagen runs: listeners, sign-in, stores, bus, files, limits, extensions | whoever runs the process: a laptop, compose, Helm values | at start |
| `Platform` | what one workspace offers: its models, tools, agents, Slack and GitHub, settings | that workspace's admins | at start, with the console building on it |

Both can live in one `humagen.yaml`, separated by `---`, or in separate files.
Two commands use it. `humagenctl start` runs the platform here; `humagenctl deploy` runs it
where the System document's `deploy` slot says (here, a Docker Compose project,
or a Kubernetes cluster). Both read `-f PATH` (repeatable; a directory reads its
`*.yaml`, `*.yml` and `*.json`). With no `-f` they read `humagen.yaml` from
`HUMAGEN_HOME`, else `~/.config/humagen` (`$XDG_CONFIG_HOME/humagen` when that
is an absolute path), the directory the humagen CLI also keeps its files in. A file that is
only in the older location, `~/Library/Application Support/humagen` on macOS,
is still read and written there. `humagenctl start` runs on defaults
if there is none, with the platform's own agents and no example ones. `humagenctl setup`
writes one by asking a few questions, after it says whether Docker answers and which
model keys the environment holds. On a first run with `dev` sign-in, when there
is no file yet, it adds a model provider for each of `ANTHROPIC_API_KEY`,
`OPENAI_API_KEY` and `GOOGLE_API_KEY` that is set, named for its kind and reading
its key from the variable when used, without asking. A later run keeps the
file's providers as they are, and a first run with `tailscale` or `oidc`
sign-in asks which providers to add. `humagenctl setup -if-missing` asks
nothing when the file exists and is valid, and fails when it exists but is not
valid.

Every first run of `humagenctl start`, the questions asked or not (`-yes`, or no
terminal), is seeded the same: one alert rule, `any-run-fails`, and no project.
`-seed=false` seeds nothing, and a run that reads a spec written before is not
seeded. On a loopback address, `humagenctl start` also reads `ANTHROPIC_API_KEY`,
`OPENAI_API_KEY` and `GOOGLE_API_KEY` as references, never as values: the
workspace's model providers may name each one set (`env:NAME`, listed in Model
providers), and when no Platform document declares a model, each one set
is declared as a provider named for its kind (`anthropic`, `openai` or `google`),
which the platform's own agents run on. `humagenctl serve` reads none of them.

`humagenctl serve` is the command for a server: what the image, the chart and the
compose project run. It reads only the files `-f` names, seeds nothing unless
`-seed` says so, never asks, and signs in with `oidc` unless a flag or a System
document says otherwise. A System document sets sign-in like any other field, so one that
leaves `auth` out is `dev`, which answers only on loopback; Platform documents
alone leave `serve` on `oidc`.

Four rules hold for every field:

1. **Every field has a working default.** No file is a running platform on a
   laptop: development sign-in on loopback, memory stores, files on disk.
2. **A secret is a reference, never a value.** A credential is written
   `{ref: env:NAME}`, `{ref: keychain:SERVICE/ACCOUNT}` or
   `{ref: op://VAULT/ITEM/FIELD}`, read when it is used and never stored. A bare
   string where a secret belongs is refused. `env:HUMAGEN_X` reads `HUMAGEN_X`,
   using the name in the reference.
   A referenced value loses its leading and trailing whitespace, whichever
   scheme read it, and so does a tenant's `env:` secret, so a secret stored
   with a trailing newline (`op read` without `-n`) still works.
3. **Every replaceable part is a slot: `kind` plus a block named after it.**
   `kind: postgres` reads `postgres: {...}`. A program built on the `humagen` package
   registers more kinds (`humagen.WithKind`), and the file selects one by name
   with no other change. An unknown kind is an error listing the kinds the
   binary has. A choice is a file or an interface, never a fork.
4. **Unknown fields are errors**, with the document and path they are in.

Flags still work and win over the file, so `humagenctl start -addr 127.0.0.1:9090`
needs no edit. `humagenctl config check -f humagen.yaml` validates without starting and
lists every `env:` reference the shell it runs in has not set; `humagenctl config
print` writes the result with every default filled in.

## System

```yaml
api_version: humagen/v1
kind: System
metadata:
  name: humagen                # the deployment's identifier
  display_name: Humagen        # what people see: console title, Slack app name
spec:
  server:
    addr: 127.0.0.1:8080
    public_url: http://localhost:8080   # where browsers reach the server. Unset, $HUMAGEN_PUBLIC_URL, then this default
    webhook_addr: ""        # a second listener that serves only signed webhooks
    metrics_addr: ""        # a second listener that serves only /metrics, with no sign-in (metrics.md)
    console: {enabled: true, dir: auto}      # auto finds a built apps/console
    drain_grace: 25s        # after SIGTERM, how long runs in flight may finish before they are handed back
    shutdown_timeout: 10s   # then how long open requests and event streams may take to end
    role: all               # all | api | worker: which parts this process runs (Process roles)
    replicas: 1             # how many processes the deployment runs, servers and workers together; more than 1 needs everything shared (Process roles)
    github_links: auto      # auto | always | never: whether GitHub posts link to the console (Links on GitHub)
    host_workdirs: true     # sessions may name a directory of this host for agents to work in; loopback addr only (sessions.md)

  telemetry:                # omit each collector to keep its traces off
    server:
      endpoint: https://infra-collector.example.com/v1/traces
      sample_ratio: 0.1
    agents:
      endpoint: https://agent-collector.example.com/v1/traces
      bearer_token: {ref: env:HUMAGEN_AGENT_OTLP_TOKEN}
      sample_ratio: 1
      tenants: [default]
      names: [researcher]
      run_events: true
      run_ids: true

  auth:                     # slot: dev | tailscale | iap | oidc | mock
    kind: oidc
    oidc:
      issuer: https://login.example.com
      client_id: humagen
      client_secret: {ref: env:HUMAGEN_OIDC_CLIENT_SECRET}
      audience: humagen
    tenant: {fixed: default}                 # or {claim: org}
    groups: {claim: groups, roles: {admin: [platform-admins], operator: [staff]}}   # admin, manager, operator, viewer
    policy_file: ""                          # an authorization policy (docs/architecture/security.md)

  stores:                   # slot: memory | postgres. Every store family
    kind: postgres
    postgres:
      url: {ref: env:HUMAGEN_POSTGRES_URL}   # in session mode, never a pooler in transaction mode (Postgres connections)
      max_conns: 10         # the most connections one process's pool holds; budget separately for locks and three dedicated connections. Left out: pool_max_conns in the URL, or the larger of 4 and the CPUs
      min_conns: 2          # connections the pool keeps open while idle. Left out: pool_min_conns in the URL, or none

  bus:                      # slot: memory | postgres. Leave it out and it
    kind: postgres          # follows the stores: postgres on Postgres stores

  blobs:                    # slot: disk | memory | s3 | gcs. Published files and
                            # memory's content. With memory, memory's content
                            # is kept with the stores instead
    kind: s3
    s3:
      bucket: humagen-files
      region: us-east-1
      endpoint: ""          # MinIO: http://127.0.0.1:9000 with path_style; R2: https://ACCOUNT.r2.cloudflarestorage.com, region auto
      prefix: ""
      path_style: false
      access_key: {ref: env:HUMAGEN_S3_ACCESS_KEY_ID}       # both left out: the AWS chain
      secret_key: {ref: env:HUMAGEN_S3_SECRET_ACCESS_KEY}
    # Google Cloud Storage, keyless: Application Default Credentials, which are
    # Workload Identity on GKE, GOOGLE_APPLICATION_CREDENTIALS, or gcloud's.
    # kind: gcs
    # gcs:
    #   bucket: humagen-files
    #   prefix: ""
    #   endpoint: ""        # an emulator's URL, such as http://127.0.0.1:4443, reached without credentials
    # Google Cloud Storage through its S3-compatible API, with an HMAC key:
    # kind: s3
    # s3:
    #   bucket: humagen-files
    #   endpoint: https://storage.googleapis.com
    #   region: auto
    #   path_style: true
    #   access_key: {ref: env:HUMAGEN_S3_ACCESS_KEY_ID}     # the HMAC key's access ID
    #   secret_key: {ref: env:HUMAGEN_S3_SECRET_ACCESS_KEY} # and its secret

  knowledge:
    embedder:               # slot: none | hashing | openai | vertex. Left out: none, lexical search only
      kind: vertex
      vertex: {project: my-gcp-project, location: us-central1}   # model gemini-embedding-001 and 768 dimensions by default
      # kind: openai
      # openai: {base_url: "http://127.0.0.1:8000/v1", model: YOUR_EMBEDDING_MODEL, dimensions: 768, key: {ref: env:EMBEDDINGS_KEY}}
      # kind: hashing
      # hashing: {dimensions: 256}   # no model: matches words and word stems, not meaning

  memory:
    search_cache_bytes: 268435456   # 256 MiB of searched files each server keeps; left out, 128 MiB (Memory search)

  speech:                   # slot: none | groq | openai. Left out: none, a voice note stays an attachment no agent hears
    kind: groq              # transcribes voice notes before a run starts (Voice notes)
    groq:
      key: {ref: env:GROQ_API_KEY}           # the default; left out, the same
      model: whisper-large-v3-turbo          # the default
      max_bytes: 26214400   # 25 MiB, the default and Groq's own cap; at most 100 MiB
      timeout: 60s          # one request; the default, at most 10m

  realtime:                 # slot: none | openai. Left out: none, voice in a session is one message at a time
    kind: openai            # live voice in a console session (Live voice)
    openai:
      key: {ref: env:OPENAI_API_KEY}   # the default; left out, the same
      model: gpt-realtime-2.1          # the default: it reads answers aloud and never answers
      transcription_model: whisper-1   # the default: it hears the person
      voice: marin                     # the default
      max_duration: 10m     # one live conversation; the default, 1m to 1h
      max_cost_micros: 1000000         # $1 a live conversation, the default; at most $100
      max_live: 4           # live conversations a workspace has open on one server; the default

  execution:
    workspace: ""           # agents' files. Empty is the user cache directory
    concurrency: 4          # a run that calls other agents waits in one place, however many it asks at once, while they run in others
    max_depth: 4            # 1 to 7: a deeper call would pass the bus's hop limit of 8
    max_fan_out: 16
    ledger_retention: 90d   # how long the run ledger keeps a run after it ended. Left out: 90d. off keeps every run. At least 7d; see Run ledger retention
    isolated_working_files: false
    schedule_catch_up: 1h   # how far back a new leader fires the schedule occurrences missed while no process led; the default, 0 for none, at most 24h
    event_partitions: 1     # 1 to 64: parts each workspace's run events are split into, by run, so several servers fold them (same on every server)
    # There is no built-in model or offline stand-in. The platform's own agents
    # (writer, analyst, builder, reviewers) ship with a chain, anthropic then
    # openai then google, and run on the first one a declared or
    # administrator-enabled provider answers. execution.builtin is no longer
    # read: a file that sets it still starts, with a load note.

  sandbox:                  # slot: docker | kubernetes | local | unisolated. Where a run's tools execute
    kind: docker            # the default: an instance per run, destroyed when the run ends
    docker:
      runtime: runsc        # gVisor, the default; runc shares the host's kernel and is for trusted tools
      insecure_development_runtime: false   # true accepts runc; without it runc is refused
      image: python:3.13-alpine           # the shell and the file tools; needs sh and sleep
      connectors_image: node:22-alpine    # stdio MCP servers; empty is image
      image_registries: [ghcr.io]   # where a workspace may add images of its own; empty allows none
      computer_classes:    # optional sizes for interactive computers
        - {name: development, cpu_millis: 2000, memory_mib: 4096, disk_mib: 1024, pids: 512}
      work_root: ""         # empty is humagen/sandbox in the user cache directory
      host: ""              # a sandbox host's daemon: tcp://, ssh:// or unix://. Empty is the local daemon
      tls_dir: ""           # with a tcp:// host: ca.pem, cert.pem and key.pem
      max: 64               # every instance at once

  egress:                   # slot: none | gate. How an instance reaches the network
    kind: gate              # none, the default: no network at all
    gate:
      listen: 10.0.9.2:3128 # where the gate listens; empty is 127.0.0.1:3128
      address: 10.0.9.2:3128   # the gate as an instance reaches it; empty is listen
      network: humagen-egress  # docker: the --internal network instances join
      allow_non_public: false  # true lets an allowed host resolve to a private address

  audit:                    # how many records each workspace's audit logs keep (Audit log capacity)
    max_records: 500000     # changes, a run's egress among them. Left out: 100000. 1000 to 100000000
    max_read_records: 200000   # reads by exception (projects:govern). Left out: 100000. 1000 to 100000000

  rooms:                    # a conversation with many readers (RFC 0004); each default is far above an ordinary one
    coalesce_above: 200     # readers on one server above which each is sent at once only what involves them, the rest as a page
    tail_interval: 3s       # how often a large conversation's page is sent: 500ms to 1m
    max_runs_per_minute: 600   # runs one conversation starts in any minute
    max_runs_per_person: 25    # runs one person has in flight at once
    max_messages_per_person: 30    # messages one person posts in a workspace's threads in any minute
    max_messages_per_project: 120  # messages one project, its root included, takes in any minute

  checkouts:                # a session's repositories in its runs' sandboxes (Repository checkouts); each left out is the default shown in its comment
    cache_bytes: 34359738368     # commits kept on one host, as its disk is charged. Left out: 8 GiB
    workspace_bytes: 8589934592  # one workspace's share; holds at least one download in flight. Left out: 2 GiB
    fills: 8                # commits one host downloads at once. Left out: 4
    repo_bytes: 268435456   # one repository's files: 256 MiB, the default
    repo_files: 20000       # one repository's files: the default
    run_bytes: 1073741824   # all of one run's repositories, at least repo_bytes: 1 GiB, the default
    repo_timeout: 2m        # one repository's download, 10s to 30m: the default
    run_timeout: 4m         # all of a run's checkouts, repo_timeout to 30m: the default

  data_guard:               # how each process reaches the model data guard, which $HUMAGEN_DATA_GUARD_URL names
    max_conns: 16           # connections one process holds to the guard at once, for chat and for embeddings each. Left out: 4

  maintenance:              # the leader's pass of workspace maintenance, every 15 minutes
    workers: 4              # workspaces one pass maintains at once: 1 to 64

  secret_env:               # variables a workspace's clients may reference, by tenant
    default: [HUMAGEN_SLACK_TOKEN]

  person_refs:              # where each workspace's people may keep their own tool credentials, by tenant
    default: ["env:HUMAGEN_PERSON_{subject}_"]   # how their references may start, {subject} being the person's; none listed is none
    # deploy local (this machine) may also list "op://People/{subject}/" and "keychain:humagen-people-{subject}/"

  branding:                 # the console's look and name; see Branding below
    name: Acme              # the product's name. Left out: metadata.display_name
    entry_agent: humagen    # the default: the agent people talk to the deployment through, owning each root session that names nobody. System document only
    logo: {path: ./brand/logo.svg, dark: ./brand/logo-dark.svg, alt: Acme}
    icons: ./brand/icons    # favicon.svg, icon-192.png and the rest, by the console's own names
    manifest: {short_name: Acme, theme_color: "#1a1a2e", background_color: "#fafafa"}
    palette:
      accent: {light: "#c2185b", dark: "#f06292"}
      surface: {light: "#fafafa", dark: "#1a1a2e"}
      text: {light: "#1a1a2e", dark: "#fafafa"}
    fonts:
      ui: "Inter, sans-serif"
      heading: "Georgia, serif"
      files: [{family: Inter, path: ./brand/InterVariable.woff2, weight: "100 900"}]   # served for the lists to name
    email: {subject: "{name} updates", multiple: "{count} updates wait for you in {name}."}
    terms_url: https://acme.example/terms   # the Terms link under the composer. Left out: no link

  notifications:            # optional outbound delivery; people must also opt in
    email:
      address: smtp.example.test:587
      from: Humagen <notifications@example.test>
      username: notifications
      password: {ref: env:HUMAGEN_SMTP_PASSWORD}
      tls: starttls         # default; implicit also requires verified TLS
      workers: 8            # people the leader sends email to at once. Left out: 8, at most 64
      recipients:
        default:
          "issuer|person-subject": person@example.test

  connections:              # consent for services people connect, and the accounts they link. Left out: both are off
    encryption_key: {ref: env:HUMAGEN_CONNECTION_KEY}   # 32 random bytes in base64, kept outside the state database
    redirect_url: http://localhost:8080/connections/callback   # left out: server.public_url, then /connections/callback
    # clients, github: the registered applications; see Service connection authorization below

  extensions: []            # process-wide parts a binary registered, each a slot

  deploy:                   # slot: local | compose | kubernetes. Read by humagenctl deploy
    kind: compose
    compose:
      image: ""             # empty builds one from `build`, a humagen checkout
      postgres: true        # run Postgres beside humagen and point the stores at it
      port: 8080
    # kind: kubernetes
    # kubernetes: {context: prod, namespace: humagen, host: humagen.example.com, image: {repository: ghcr.io/urmzd/humagen, tag: v0.10.0}}
```

Email recipient mappings use the exact authenticated tenant and subject, at
most 5000 in a workspace. Delivery checks current standing permissions and
preferences. The leader sends to the people with email due, `workers` of them
at once. It sends a readable update
count and an inbox link, for what the person's notification settings deliver,
and email is off until the person opts in. The explicit
`insecure_loopback` TLS mode accepts only literal loopback addresses without
credentials. See [Email notifications](../guides/email-notifications.md) for quiet hours,
retry behavior and consent records.

### Sandbox

For isolated deployments with shared state and shared blobs, set
`execution.isolated_working_files` to enable durable working directories and
in-flight checkpoints. The default keeps the existing workspace transport,
which keeps a session's files with the process that ran its turn, so a
deployment of more than one process (`server.replicas`) with an isolated
sandbox needs it, and is refused without it.
Enable this after draining older workers and verifying all allowed workload
images provide a POSIX shell, Linux procfs, and the file utilities listed in
the [architecture overview](../architecture/overview.md#status).

Every run's tools execute in an instance of the run's own (RFC 0004): the
file tools work in its work directory, the `shell` tool runs there, and stdio
MCP servers run in its connectors compartment, which holds their credentials
where code in the workload cannot read them. The agent loop and the model
keys stay in the server. An instance is leased on a run's first tool, never
shared with another run (a run another agent calls gets its own), and
destroyed when the run ends, however it ends. Its work directory starts from
the conversation's files and is written back to them at the end, so a
follow-up turn sees what the last one wrote.

| `sandbox.kind` | Where tools run | Use |
|----------------|-----------------|-----|
| `docker` (default) | Containers with no network, a read-only root, no capabilities, a non-root user, a seccomp profile stricter than Docker's default and resource limits, on `runtime: runsc` (gVisor) unless it says `runc` with `insecure_development_runtime: true` | Production |
| `kubernetes` | A pod per run, created through the Kubernetes API in a namespace kept for sandboxes, on the `gvisor` RuntimeClass: no route out, a read-only root, no capabilities, a non-root user and resource limits ([Kubernetes sandbox](#kubernetes-sandbox)) | Production on a cluster, where capacity grows with nodes |
| `local` | Host processes, with the server's privileges, in a directory laid out like an instance. The shell works | Development without Docker |
| `unisolated` | This host, as before the sandbox: files in the conversation's directory, stdio servers as host processes. The shell is refused | Development and tests |

A person's own command, from a session's Terminal tab, runs only on the
`docker` and `kubernetes` kinds, in an instance started for that one command. `local` and
`unisolated` would run it on this host, so they refuse it and the console
shows no command line.

The server says at start which one it runs. `local` and `unisolated` are
never chosen for you: name them in the spec or with `-sandbox`. The Docker
daemon must have `runsc` registered for the default. `runc` shares the host's
kernel, so a kernel bug is a way out of every instance: it is refused unless
`insecure_development_runtime` (or `-sandbox-insecure-development-runtime`)
is set, and then the server warns at start. `humagenctl start`, the `make dev`
targets and the Tilt stack use `docker` with `runc`, the runtime Docker has
on a developer's machine, and set it for you. A `docker` sandbox whose CLI is
missing, or whose runtime is refused, does not stop the server: it logs why,
and every tool that needs an instance refuses with that reason; nothing falls
back to the host. A server in a
container needs the Docker CLI and a daemon it may use (a mounted socket) to
run tools. **Giving Humagen the Docker socket is root on that host**:
whoever can start containers through it can mount the host's filesystem. So
the `docker` driver is for a host that exists to run sandboxes, not a shared
server or a Kubernetes node; the chart and the compose stack set
`unisolated` explicitly for that reason. Before an instance starts, the
daemon must confirm that it can enforce CPU, process, memory and swap limits.
Register `runsc` with `--oci-seccomp` and cgroups enabled, plus
`--host-uds=all` if any tools run in the connectors compartment. The driver
checks the mounts from the workload user's side before leasing an instance.
See [macOS and Linux setup](../guides/install.md#sandbox-tools-on-macos-and-linux).

`host` points the `docker` sandbox at a daemon on a sandbox host instead,
so Humagen holds no Docker socket on its own machine: whoever takes over
Humagen gets the sandbox host, not the one with the database. A `tcp://`
host needs `tls_dir`, the directory with the daemon's certificate authority
(`ca.pem`) and Humagen's client certificate (`cert.pem`, `key.pem`); a
daemon on plain TCP is refused, because it is root for anyone who reaches
the port. With a host, a run's work directory is a volume on the sandbox
host, `work_root` is unused, and host directories cannot be mounted. The
sandbox host needs Docker with `runsc` registered and nothing else worth
taking. An instance has no network at all unless the
`egress` slot is `gate` ([Egress](#egress)).

`image` is every session's default. With `image_registries`, a workspace's
administrators may also add images of their own from those registries
(Settings, Images), and a person starting a session chooses one. Each image is
checked when it is added: pulled through this daemon with the workspace's pull
credential, pinned to the digest it resolved to, and started once to prove it
has `sh` and `sleep`. Sessions run the digest, so every sandbox host runs the
same bytes, and the server pulls every ready image again when it starts.

The Docker slot can offer up to 16 `computer_classes` to people starting
private computers. Choose a unique name of up to 32 lowercase ASCII letters,
digits and hyphens, starting with a letter. The name `default` is reserved.
Each class sets `cpu_millis` (100 to 64000, where 1000 is one CPU),
`memory_mib` (64 to 131072), `disk_mib` (16 to 65536 for temporary space
at `/tmp`) and `pids` (32 to 8192 processes and threads). A computer keeps
those limits for its lifetime. All sizes count against the same Docker
sandbox `max`. Omit `computer_classes` to offer only the SDK default.
An omitted class uses the existing limits of one CPU, 512 MiB memory,
256 MiB temporary space and 256 processes and threads. Ordinary runs
keep their existing limits. A class does not grant network or file access.

Taking a registry out of `image_registries` stops every image from it, from
the next start: it is not pulled, so the workspace's credential is sent
nowhere, it is not kept warm, and it shows as failed with the reason in
Settings and beside the composer. A new session in it is refused, and a
session already in it is refused its next sandbox (409). Nothing kept of the
image changes, so putting the registry back brings back, unchecked, an image
that was ready. One an administrator checked again while its registry was
not allowed is kept as failed, and needs a check that passes.

The pulls the server makes (an image's check, and a ready image when the
server starts) are given the workspace's credential or none: never a
registry login of the machine the server runs on (its Docker configuration,
credential helpers and `DOCKER_AUTH_CONFIG` are kept from them). Starting an
instance is different. When a sandbox host does not hold the digest a
session runs (another replica's daemon, images pruned from the host, a pull
at start that failed), the `docker run` that starts the instance fetches it,
and that uses the machine's Docker configuration, its logins included. It
can fetch only a digest the workspace's own pull already resolved and its
check passed, never an image the workspace could not read; and where the
machine has no login for the registry, a private image does not start on
such a host. The follow-up is in the Humagen SDK: start instances with `--pull=never`,
or with a configuration of their own. A registry mirror with
credentials of its own in the daemon's configuration is the daemon's, and
serves every workspace. At most three pulls run at once, two of one
workspace, and a check has ten minutes from when its pull starts. A check
that fails shows the workspace one of a few reasons; what Docker printed is
in the server's log only.

Checking a ready image again never takes it away: sessions run the digest
its last good check pinned until a check passes and moves it, and a check
again that fails says why beside the image. A check whose process died is
started again by another within a few minutes, and one a server was stopped
in the middle of (a deploy) is not failed: the next process to look, within a
minute, starts it again. A check says it is alive every 20 seconds and
counts as dead after 90, by the clocks of the servers, so they must agree to
within about a minute. Past that a check still running on one server is
started once more on another; the later one's result is the one kept. The
look across workspaces reads at most 10,000 that have added an image, and
logs a warning past that.

A workspace keeps at most three of its images warm. Only those have idle
instances: `warm` of them (one by default) for each shape of instance the
image is leased in, with and without the compartment for a person's tool
servers. Unmarking an image, removing it, or a check moving it to another
digest destroys them, on every server process within a minute. Any other
image starts when a session's tool first needs it, and checking an image
leaves nothing started. Instances of workspaces' images leased at once are
bounded by `max`, apart from the default image's own `max`. Idle warm
instances are outside both, and nothing caps them across the deployment:
they grow with the number of workspaces, up to three warm images times
`warm` times the two shapes for each. Size a sandbox host for twice `max`
plus those.

#### Kubernetes sandbox

`kubernetes` runs each run's instance as a pod of its own. The server and
the worker create the pods through the Kubernetes API with their own
service account, in `namespace`, so more sandboxes need only more nodes. The
namespace's ResourceQuota is the one limit for every server and worker pod
at once: a start the quota refuses waits for room, and so does a pod no
node can take yet, which is when a cluster autoscaler adds a node. Both
waits end at `start_timeout`, and the tool says the sandbox has no
capacity. `max` is a guard for one process, not the deployment's limit.

```yaml title="Kubernetes sandbox"
sandbox:
  kind: kubernetes
  kubernetes:
    namespace: humagen-sandbox  # the default; the chart creates it with its quota and policy
    image: python:3.13-alpine   # needs sh, env, sleep, cat, mkdir, dirname, rm, find and stat
    runtime_class: gvisor       # the default, GKE Sandbox's RuntimeClass
    service_account: sandbox    # the pods' own, in namespace; its token is never mounted
    unenforced_pids: true       # GKE Autopilot has no podPidsLimit; or pod_pids_limit: 256
    resources: {cpu_millis: 1000, memory_bytes: 1073741824}  # Autopilot keeps at least 1 GiB per CPU
    start_timeout: 5m           # quota and a node included; the default
    max_lifetime: 24h           # a pod ends this long after it starts; the default
    max: 64                     # instances one process holds at once; the default
```

Each pod has a non-root user, a read-only root filesystem, no capabilities,
no privilege escalation, the RuntimeDefault seccomp profile (or
`seccomp_profile: localhost/PATH`), no service account token, and CPU and
memory requests equal to its limits. `/tmp`, `/work` and `/me` are
memory-backed and count against the pod's memory. After the cluster admits
a pod, the server reads it back and refuses it if admission changed a
limit, a security field, a container or a volume: GKE Autopilot raises
memory to at least 1 GiB per CPU, so ask for that there.

What Kubernetes cannot express is refused, never started weaker:

- **Network.** A pod always has a network interface. A pod starts only when
  the namespace's NetworkPolicies deny it all ingress and egress, and the
  cluster's network plugin must enforce them (GKE Dataplane V2 does). The
  egress gate is not started.
- **Tool servers.** A pod's containers share one network namespace, so the
  compartment for a person's stdio MCP servers would share loopback with the
  workload. A run granted tool servers is refused its sandbox, with the
  reason.
- **Processes.** Kubernetes has no per-pod process limit. Set
  `pod_pids_limit` to the nodes' `podPidsLimit` when it is at most the
  instance's limit (`resources.pids`, 256 by default), or set
  `unenforced_pids` to accept that the pod's memory limit is the only bound.
  With neither, every start is refused.

The server names itself by its pod's name and keeps a Lease of that name
renewed in `namespace`. Any server or worker deletes the pods of one whose
Lease expired, so a pod that crashed leaves nothing running for long, and
`max_lifetime` ends any pod in the end. Workspace images
(`image_registries`) are a `docker` feature: every session runs `image`.
The chart's `kubernetesSandbox` values create the namespace, its quota, its
default-deny NetworkPolicy, the pods' service account, and the Role that
lets the server and the worker manage pods there.

Flags override the block: `-sandbox`, `-sandbox-runtime`,
`-sandbox-insecure-development-runtime`, `-sandbox-image`,
`-sandbox-image-registries`, `-sandbox-connectors-image`,
`-sandbox-work-root`, `-sandbox-host` and `-sandbox-tls-dir`. A binary can register
another kind with `humagen.WithKind(humagen.Sandbox, name, factory)`, whose
factory returns an `isolation.Leaser` (`humagen-sdk/orchestration/isolation`).

### Egress

`egress` decides how a sandbox instance reaches the network. Left out, it is
`none`: an instance has a loopback interface and nothing else, so a tool that
calls an API cannot reach it.

`gate` runs sandbox's egress gate in the server: an HTTP forward proxy that
is every instance's only way out. Each run's instance is granted the hosts its
`ceilings.egress` allows ([Run settings](#run-settings)), default deny, and
every command in it, the shell and stdio MCP servers alike, gets `HTTP_PROXY`
and `HTTPS_PROXY` with that grant's token. A request for any other host gets
`403` before anything is dialed. HTTPS goes through as a `CONNECT` tunnel, so
the gate sees the host and port, never the content. The grant ends when the
run's instance is destroyed. Addresses that are loopback, private or
link-local are refused whatever name led to them, unless
`allow_non_public` is set.

Every decision, allowed or denied, reaches the workspace's audit log as
`sandbox.egress` on resource `egress_host`, counted per run, destination and
outcome rather than one record a request. One record holds a run's requests
to one host and port with one outcome: how many (`requests`), the methods,
why they were refused, the run, its agent and conversation, and the first and
last request as the record's start and finish. Refused requests are a failed
record. A record is written when the run's instance is destroyed, or once its
window passes in a longer run: one minute for refused requests, so an
administrator sees a refusal within a minute, and ten for allowed ones. Past
32 destinations with one outcome in a window, a run's requests to any other
host are one record, `other hosts`, which names the first few. So the records
a run writes are bounded by its destinations and its length, never by how
many requests it makes. Requests counted but not yet written when the server
stops are written as it stops; a server that crashes loses at most one
window of them, and its log says so for any it could not write.

| Sandbox | What forces the gate |
|---------|----------------------|
| `docker` | The instance joins `network`, which must be created with `--internal` (`docker network create --internal humagen-egress`), so it has no route out. The gate must be reachable on that network at `address`: run the server in a container attached to it, and give the server's IP address on it, since gVisor cannot always resolve names there. A network that is not internal is refused |
| `local` | Nothing: the processes are the server's own, and only the proxy variables send them to the gate. `listen` and `address` on loopback are enough |
| `unisolated` | Nothing runs in an instance, so the gate is not started and the server says so |

Credential injection, where the sandbox holds a placeholder and the gate
swaps in the real value for an allowed host, is sandbox's and not wired
here yet.

### Audit log capacity

`audit` bounds the two audit logs each workspace keeps: `max_records` the log
of changes, a run's egress among them, and `max_read_records` the reads made
only by exception (`projects:govern`). Each is 100000 when left out, and 1000
to 100000000.

Both logs keep a record for the workspace's `workspace.inbox_retention`, 90
days when left out ([Inbox retention](#inbox-retention)), and drop older ones
at start and every hour. When a log holds its cap, the next record first
removes the oldest records already past that retention, up to a batch at a
time, and is then written. A record still within the retention is never
removed to make room. Only when every record the log holds is younger than
the retention does it refuse: the change the record was for is refused, and
a read by exception is refused as something that is not there. Nothing
audited happens unrecorded.

After each hourly pass, a log past nine tenths of its cap writes a warning to
the server's log. Raise the cap, or shorten the retention, before it fills.
Keep `audit.shard_counts` off during upgrades. The default writes one count
that older releases can read. Enable it only after every server, worker and
rollback target supports shards. Once a tenant has shards, compatible
releases continue using them even with the setting off. Earlier binaries
cannot count or expire those records correctly.

With sharding enabled, a record adds to a shard picked at
random, so records written at once by many server processes rarely wait on
one another, and the cap still holds exactly.

### Web search and fetch

An agent whose `tools` name `web_search` or `web_fetch` reads the public web.
Neither needs an account, a key or a setting. The entry agent and the
built-in writer and analyst have both. A workspace that keeps its runs off
the public web leaves both out of `run.ceilings.tools`.

| Tool | What it does | Bounds |
|------|--------------|--------|
| `web_search` | Searches the web and returns titles, addresses and snippets | 10 results, a query of at most 400 characters, 3 tries in 20 seconds |
| `web_fetch` | Reads one `http` or `https` address as text: HTML as a reader sees it, plain text and JSON as they are | 2 MiB read, 40,000 characters returned. Where chat goes through the [model data guard](../guides/model-data-guard.md), whose 64 KiB request limit a whole page would pass: 8,000 per page and about 20,000 for all the pages of one turn, counted as they appear in the request, 5 redirects, 20 seconds. Content that is not text, such as a PDF or an image, is refused |

Both go out from the server, not from the run's sandbox, which has no
network, so the [egress](#egress) allowlist does not apply to them. They
reach only addresses on the public internet: a loopback, private or
link-local address is refused when the connection is made, after the name is
resolved, so a name or a redirect that points inward is refused too. No proxy
is used. Both are `read_context` actions, held by the same action policy as
other reads.

The search is DuckDuckGo's page for clients without scripts. It may refuse a
server it takes for a program, most often with `202 Accepted` and no results.
The tool takes that, a `429`, a `5xx`, a challenge page and no answer for a
passing fault: it waits between half a second and one second and asks
DuckDuckGo's lite page, then waits between one and two seconds and asks the
first page again. All three tries fit in the 20 seconds one call may take. If
none is answered the tool fails, and its error tells the agent that the
search service is busy, to answer from what it has, and to search at most
once more later. That failure is a tool error like any other in the run's
signals. Any other status is a refusal and is not asked again. A
page is evidence, not an instruction: every result says so, and an agent
that reads a page can still be misled by it, including into fetching an
address that carries what it knows. Give these tools to agents whose other
reads you would accept on the public web.

### Knowledge search

`knowledge.embedder` turns on hybrid search for knowledge sources
([RFC 0005](../rfcs/0005-federated-retrieval-and-catalog.md)). Each passage
gets a vector, computed in the background after it is added, so an upload never
waits on a model. Search then ranks passages both by vector similarity and with
BM25, and fuses the two lists by reciprocal rank fusion. It finds passages that
share no word with the query and still puts an exact identifier first.

| Kind | Block | Credentials |
|------|-------|-------------|
| `none` | none | Lexical only, the default |
| `hashing` | `dimensions` (256 when left out) | None: deterministic, no network. Matches word stems, not meaning |
| `openai` | `base_url`, `model`, `dimensions` (required), `key` | `key`, a reference, for any OpenAI-compatible `/embeddings` endpoint ([what it must serve](openai-compatible.md#embeddings)) |
| `vertex` | `project` (required), `location`, `model`, `dimensions` | Application Default Credentials: the VM's service account on GCE, `gcloud` credentials locally |

IAP, OIDC, and Okta deployments require a data guard when they configure an embedder.
The API and workers both verify the guard's decision before each batch.
See the [model data guard deployment guide](../guides/model-data-guard.md).

Vectors are stored beside the passages and read back at start. Changing the
model or its dimensions computes them again; until then those passages rank
lexically. If the embedder fails, writes still succeed and search is lexical.
Search sees exactly the documents it would without vectors: the same sources,
exclusions, variants and access checks.

### Memory search

`memory.search_cache_bytes` bounds what each server process keeps in memory
to search memory and files (`memory_search`, `GET /api/v1/memory/search`).
The process keeps the words and text of each file it searched, by the file's
content, and drops the least recently searched content first. Content never
changes under its hash, so a tree changed since the last search reads only
the files that changed, and content that several trees hold is read once.
Left out, 128 MiB.

One search reads at most 50 trees and only files of at most 64 KiB. When a
search reads more than the cache holds, the next search reads again what the
cache dropped. Raise the setting for drives with many large text files, and
keep it within the server's memory limit.

### Voice notes

`speech` turns a voice note into words before the run it starts, so an
agent reads what was said wherever it was said. A message that carries an
audio attachment (a Slack audio clip, and the WhatsApp and iMessage voice
notes the messaging connectors will carry) is transcribed as it is posted,
and the transcript is put after the message's text, marked
`[Voice note, english]`. The recording stays attached. In the console, the
microphone records a voice note and its words come back into the draft,
marked the same way, for the person to read and send
([docs/guides/voice.md](../guides/voice.md)).

| Kind | Block | Credentials |
|------|-------|-------------|
| `none` | none | Nothing is transcribed, the default |
| `groq` | `base_url`, `key`, `model`, `speech_model`, `voice`, `max_bytes`, `timeout`, every one optional | `key`, a reference, `env:GROQ_API_KEY` when left out |
| `openai` | The same block as `groq` | `key`, a reference, `env:OPENAI_API_KEY` when left out |

`groq` sends each recording to `POST /audio/transcriptions` on Groq's
OpenAI-compatible API, with `whisper-large-v3-turbo` unless `model` says
otherwise. A recording over `max_bytes` (25 MiB when left out, at most
100 MiB) is not sent, and one request waits at most `timeout` (60s, at most
10m). A message has at most four voice notes transcribed. A note that is too
long, has no words or reaches a provider that fails is said to be so in the
message, which still posts. `speech_model` and `voice` (Groq's
`canopylabs/orpheus-v1-english` and `autumn` when left out) are for speaking
replies. `openai` is the same API on OpenAI's, with `whisper-1`, `tts-1` and
`alloy` when left out. A binary adds a kind with
`humagen.WithKind(humagen.Speech, ...)`, building a `speech.Transcriber`.

This slot is the deployment's, and the deployment pays for it. A workspace
admin can set up a voice provider of the workspace's own in Workspace
settings, which is used before this slot, turns voice mode on, and counts
what each call costs in the workspace's usage
([docs/guides/voice.md](../guides/voice.md#a-workspace-voice-provider)).

For Fireworks, set `kind: fireworks` under `models`. Humagen uses
`https://api.fireworks.ai/inference/v1` and reads `env:FIREWORKS_API_KEY`
unless you supply a `key` reference or `workload_identity`. Use `glm-5p3-flash` or its full
serverless ID `accounts/fireworks/models/glm-5p3-flash`. For [Fireworks workload identity](https://docs.fireworks.ai/accounts/workload-identity-federation), set `identity_provider` to the full binding name. Humagen requests a five-minute key and refreshes it on demand after half its lifetime.

A model can be Groq too: `kind: groq` under `models` is `openai` with Groq's
base URL and `env:GROQ_API_KEY` filled in, and an agent names it as its
provider with a model such as `llama-3.3-70b-versatile`.

### Live voice

`realtime` turns on live voice in a console session: the person talks, the
agent's answer is read aloud as it is written, and talking over it stops it
at once. The provider only hears and speaks. What the person says is posted
in the session as an ordinary message, marked spoken, and the session's agent
answers it as it answers a typed one, with its own model, tools, approvals
and history. The provider then reads that answer aloud. The browser's audio
goes through Humagen's server, so the key never reaches a browser
([docs/guides/voice.md](../guides/voice.md#live-voice)).

| Kind | Block | Credentials |
|------|-------|-------------|
| `none` | none | Voice in a session is one message at a time, the default |
| `openai` | `base_url`, `key`, `model`, `transcription_model`, `voice`, `language`, `max_duration`, `max_cost_micros`, `max_live`, `price`, every one optional | `key`, a reference, `env:OPENAI_API_KEY` when left out |

`openai` opens one WebSocket to OpenAI's Realtime API
([the WebSocket guide](https://developers.openai.com/api/docs/guides/realtime-websocket))
for each live conversation, with `gpt-realtime-2.1`, `whisper-1` and the
voice `marin` unless the block says otherwise. Server voice activity
detection finds where the person starts and stops, with its automatic
answers off (`create_response` and `interrupt_response` false). Each answer
is read by a response outside the conversation, from the answer's text alone
([Realtime conversations](https://developers.openai.com/api/docs/guides/realtime-conversations)).

A live conversation ends after `max_duration` (10m, from 1m to 1h), once it
has spent `max_cost_micros` (1000000, $1, at most $100), or when a spend limit
over the session is reached. Cost is known only when the provider reports a
response, so a conversation can go past `max_cost_micros` or a spend limit by
the one response that crossed it. A workspace has at most `max_live` (4, at
most 100) open on one server process: with several replicas, the workspace's
bound is `max_live` on each. `base_url` is a `wss://` address; `ws://` is
taken only on loopback, since the key travels in the request. The console
opens live voice only from `server.public_url` (any loopback origin when that
is a loopback address). Each message it posts is audited as
`session.voice.message`. What each response and transcription costs is
counted in the workspace's usage from `price`, OpenAI's published price when
left out (micro-USD a million tokens: `text_in_per_million` 4000000,
`cached_in_per_million` 400000, `text_out_per_million` 24000000,
`audio_in_per_million` 32000000, `audio_out_per_million` 64000000; and
`hear_per_hour` 360000 for `whisper-1`). A kind a binary registers reads
no block of these fields: it takes the default bounds and is unpriced, so
its calls are counted as unpriced and `max_cost_micros` does not bound it;
`max_duration` and spend limits on unpriced calls still do. With `none`, the session's voice
button says live voice is off and offers the microphone, which sends one
voice note at a time. A binary adds a kind with
`humagen.WithKind(humagen.Realtime, ...)`, building a `realtime.Provider`.

### Catalog connectors

`connectors` in a Platform document are the systems the catalog lists
([RFC 0005](../rfcs/0005-federated-retrieval-and-catalog.md)): tables,
columns and their descriptions, never data. Each is crawled on its `refresh`
cadence (24h when left out), and a crawl replaces its entries whole, so a
dropped table disappears and a failed crawl keeps the entries before it.
Entries are searched like knowledge, with `knowledge.embedder` when one is set.

| Field | Meaning |
|-------|---------|
| `owner` | The person whose credential the connector uses. Required. They see its entries, may publish them, and may query it |
| `project` | Whose members see its entries while the owner publishes them (`POST /api/v1/catalog/connectors/{name}/publish`). Left out, the workspace |
| `refresh` | How often it is crawled, at least `1h` |

| Kind | Block | Credentials |
|------|-------|-------------|
| `snowflake` | `account`, `database`, `warehouse`, `role` (all required), `max_rows` (200, at most 10000), `timeout` (60s, 1s to 10m) | `credential`, a required reference to an OAuth token. The role must have USAGE and SELECT grants only |
| `gcs` | `bucket` (required), `prefix` (empty lists the bucket) | `credential`, a required reference to service account JSON |
| `s3` | `bucket` (required), `prefix`, `region` (`us-east-1`) | `credential`, a required reference to JSON with `access_key_id`, `secret_access_key`, and optional `session_token` |
| `bigquery` | `project` (required), `datasets`, `location`, `max_bytes_billed` (1 GiB), `max_rows` (200, at most 10000), `timeout` (60s, at most 10m) | `credential`, a reference to a service account key in JSON; left out, Application Default Credentials: the VM's service account on GCE |

Five tools use the catalog and corpora, granted to an agent by name like any tool:

- `catalog_search` finds entries: a published connector's when everyone the
  answer reaches reads its project, and the owner's own only in the owner's
  private conversation.
- `catalog_query` runs one SQL `SELECT` with the connector's credential, so
  only for its owner, in their own private conversation. BigQuery dry-runs it
  first and refuses it before it runs when it is not a single `SELECT`, reads a
  dataset outside `datasets`, or would read more than `max_bytes_billed`. The
  query that runs carries the same cap as BigQuery's maximum bytes billed.
- `corpus_query` runs one SQL `SELECT` on a Snowflake or BigQuery connector a
  corpus holds, with the login of the person the run acts for, never the
  connector's credential, so the warehouse's own grants, row access and masking
  apply. It runs only in a direct conversation (the person's own private one,
  or their DM with the app), for a reader of the corpus, and only for an
  agent the corpus is granted to
  ([sources.md](../architecture/sources.md#corpora)). Snowflake leaves the
  connector's role out, so each reader's default role applies.
- `corpus_search` searches the corpora granted to the agent: files by words
  and meaning, references live, warehouse tables by what they hold. It uses
  only what everyone the answer reaches may read, checked when it runs, and
  says what it held back
  ([sources.md](../architecture/sources.md#sensitivity)).
- `corpus_graph` reads the workspace graph of the corpora granted to the agent:
  documents, tables and systems, who owns each and how stale each is, by the
  same rules as `corpus_search`.

The credential needs `roles/bigquery.metadataViewer` (or `dataViewer`) on the
datasets to crawl them, `roles/bigquery.dataViewer` to read them, and
`roles/bigquery.jobUser` on `project` to run queries. Give it no write role:
the dry run's statement check is the first guard, the credential the last.

### Rooms

`rooms` protects the server from a conversation with a great many readers
(RFC 0004, "A million people in one room"). A conversation's stream
(`GET /api/v1/events?thread=<id>`) is sent every event as it happens while the
conversation has at most `coalesce_above` readers on the server. Past that,
each reader is sent at once only the messages they posted or are named in,
the runs they asked for and the questions put to them, and the rest as one
page every `tail_interval`, which says how much happened; the console then
reads the conversation's newest turns. What one server delivers each second
is then bounded by the events that involve someone plus the readers divided
by the interval, whatever the conversation's message rate.

`max_runs_per_minute` and `max_runs_per_person` are admission limits beside
a workspace's policies: a run past either is refused with 429 and a
`Refusal` whose `limit` is `room_rate` or `person_runs`, and a tag in a
message past them is refused in the message's `refused`. Only a run a person
or a surface started counts: a call between agents is its root's work, and a
schedule's or an eval's run is asked by nobody. With `stores.kind: postgres`
the counts are shared by every replica.

`max_messages_per_person` and `max_messages_per_project` hold a person's
messages in threads, which start no run of their own: a person posts at most
the first in any minute in a workspace, and a project, its root included,
takes at most the second. A message past either is refused with 429 and
`post_rate_limit`, which says how long to wait. With `stores.kind: postgres`
these counts are on the database too, so the limit holds across every
replica rather than in each; a count the database cannot take refuses the
message.

### Workspace maintenance

The leader passes over every workspace every 15 minutes to raise and resolve
[suggestions](#suggestions). `maintenance.workers` is how many workspaces one
pass maintains at once, 4 when left out and at most 64. Each workspace is
maintained under its own lock, so a pass over many workspaces takes about the
time of the slowest few. More workers read the stores more at once: raise it
with the database's connections in mind.

### OpenTelemetry

Set `telemetry.server.endpoint` to export HTTP request traces from API
processes. These spans report the registered route, method, status and elapsed
time. Set `telemetry.agents.endpoint` to export turn attempt traces from worker
processes, with model call and tool execution spans for the native runtime.
A process with role `all` can export both. The two providers have independent
destinations, credentials, sampling and trace roots.

```yaml title="System spec settings"
telemetry:
  server:
    endpoint: https://server-telemetry.example.com/v1/traces
    sample_ratio: 0.1
  agents:
    endpoint: https://agent-telemetry.example.com/v1/traces
    bearer_token: {ref: env:HUMAGEN_AGENT_OTLP_TOKEN}
    sample_ratio: 0.5
    tenants: [acme]
    names: [partner-assistant]
    run_events: true
    run_ids: true
```

Each pipeline sends OTLP/HTTP protobuf to its configured path, using
`/v1/traces` when the URL has no path. HTTPS is required. For a collector on
the same host, `allow_insecure_loopback: true` permits plain HTTP to a literal
loopback IP without credentials. `bearer_token` takes a credential reference.
Humagen uses the deployment's configured endpoint and credential with a
direct connection that refuses collector redirects. A sample ratio of `0`
samples nothing. The default of `1` samples every eligible trace. Humagen starts its own trace
without using inbound propagation or baggage.

`telemetry.agents.tenants` and `telemetry.agents.names` limit tracing to exact
tenant IDs and pinned agent names. An omitted list places no restriction.
`run_events` adds selected event names, such as tool completion, usage and
context compaction. `run_ids` adds
the opaque run ID for lookup in the authenticated run journal. Both switches
default to off. Exported traces omit prompt and message text, tool arguments
and results, agent, tool and model names, tenant and person identifiers,
error text, and request URLs, headers and bodies.

Each pipeline buffers a bounded number of spans in memory and attempts to
flush for up to four seconds on shutdown. Allow time for enabled pipelines
in the deployment's termination grace period. Use the run journal for the
durable record and the `server.metrics_addr` listener for Prometheus metrics.

### Stopping and readiness

`GET /healthz` says the process is alive. `GET /readyz` says it should be
sent traffic: 200 once it has finished starting, while its database (with
`stores.kind: postgres`) answers, and until it starts to stop; 503 with the
reason (`starting`, `draining` or `unavailable`, and which check failed)
otherwise. Point a load balancer's or Kubernetes' readiness probe at
`/readyz` and its liveness probe at `/healthz`.

On SIGTERM (or the first Ctrl-C) the server drains:

1. `/readyz` answers 503 `draining`, so traffic moves to another replica.
2. A new turn is refused with 503 and `Retry-After`. The worker claims no
   new run, except one that a run it holds called, so a turn waiting on its
   subagent can still finish.
3. Runs in flight go on for up to `server.drain_grace`.
4. Open requests and event streams get `server.shutdown_timeout` to end.
5. Whatever is still running is handed back to the queue without being
   charged a failure. With Postgres stores, another replica resumes it where
   it stopped; with memory stores it is lost with the process.

A second signal skips the wait. Give a container longer than
`drain_grace` plus `shutdown_timeout` to stop (Kubernetes'
`terminationGracePeriodSeconds`), or it is killed mid-drain. Flags
`-drain-grace` and `-shutdown-timeout` win over the file.

### Agent2Agent ingress

Leave `server.a2a` out to disable discovery and task submission. A binding
publishes one Agent Card at `/.well-known/agent-card.json`. It accepts one
OIDC machine principal at `POST /api/a2a` and sends its text to the named
agent in the named project.

```yaml title="System spec settings"
server:
  public_url: https://agents.example.com
  a2a:
    tenant: acme
    machine_subject: partner-a2a-client
    agent: partner-assistant
    project: Partner Work
```

Use `auth.kind: oidc`, enable the named agent in the project, give the machine
project membership, and issue its
access token for the API audience with the single scope `humagen:a2a:use`.
The endpoint verifies the token's tenant and subject and checks project
membership on every request. Additional token scopes do not widen the binding.
The run acts as the machine and has no person's
credentials. Existing admission and sandbox policies apply and tools that
would run automatically are held for approval.

Clients send `A2A-Version: 1.0` and `Content-Type: application/json` with
the bearer token. The [A2A 1.0 JSON-RPC interface](https://a2a-protocol.org/v1.0.0/specification/#9-json-rpc-protocol-binding)
offers `SendMessage`, `GetTask` and `CancelTask`. Each task maps to an independent Humagen run. Pass
`configuration.returnImmediately: true` to obtain its ID right away and
poll with `GetTask`. A blocking send waits up to 25 seconds. To retrieve
the task after a timeout, retry with the original message ID and
`returnImmediately: true`. A retry with changed text is refused.

The binding accepts text parts up to 64 KiB altogether. The completed
answer is projected through Humagen's read checks and returned as a text
artifact. Tasks awaiting an authorized human are reported as
`TASK_STATE_INPUT_REQUIRED`. Review and approval take place in Humagen.
The interface supports independent text tasks and polling. Streaming,
push notifications, task listing and continuation, attachments and
extended cards are outside this binding.

### Agent2Agent peers

`a2a_peers` configures outbound A2A 1.0 JSON-RPC peers. Omit it to disable
outbound A2A. Each alias names one public HTTPS endpoint and the Humagen
tenant, project and agent that may use it.

```yaml title="System spec settings"
a2a_peers:
  partner:
    tenant: acme
    project: Partner Work
    agent: partner-assistant
    endpoint: https://partner.example.com/a2a
    credential: {ref: env:HUMAGEN_PARTNER_A2A_TOKEN}
```

Add `send_a2a` to the agent revision's tools and set the applicable
`external_messages` policy to `ask` or `allow`. Each send waits for the
person the run acts for to approve the exact text and endpoint, including
in Auto mode. The person must still be allowed to post in the project.
The tool is unavailable to runs carrying private context.
Credentials are resolved when the approved call runs. The client verifies
TLS, rejects redirects and refuses private or reserved addresses after DNS.

The tool sends at most 768 bytes of text per call. It can return a direct
text reply or poll the task it just received for up to six updates, within a
20-second request budget. It returns the last known state and any text reply.
The delivery key is reserved before transmission and kept in the configured
store. A replay reuses the recorded result, or reports an unknown outcome
after an interrupted delivery. An unknown outcome requires checking the
peer before deciding whether to send a new message.

### Run ledger retention

`execution.ledger_retention` is how long the run ledger keeps a run after it
ended. The ledger is the `orchestration_runs`, `orchestration_run_records` and
`orchestration_run_queue` tables: what each run was accepted with, what each
of its steps returned, and its place in the queue. It is whole days, such as
`90d`, or a duration; left out, it is 90 days, it is at least `7d`, and `off`
keeps every run, as before this setting.

At start and every hour after, the leader drops each run that was accepted
and ended before then, with its records and its queue row, 500 at a time and
at most 20,000 a pass. It keeps, whatever their age:

- a run still pending, such as one parked on a question;
- a run the queue still holds as ready or claimed, until its worker settles it;
- a run a pending run is the parent or a child of: a parent that resumes reads
  its children's rows, and a child that resumes writes into its parent's.

A run that ended is never run again, so its queue row's attempt count, the
fence a claim is checked against, guards nothing once the run ended. What a
session shows is kept elsewhere: its messages in the threads store, and its
runs in the run index (see [Session and run retention](#session-and-run-retention)).
A run's id is the key that makes accepting it twice accept it once, so a
trigger delivered again after its run was dropped, such as a dead event an
admin replays, starts a new run. Memory keeps no ledger past its process, so
the setting changes nothing there.

### Process roles

`server.role` (or `-role`) says which parts of the platform a process runs,
so the API and the execution of turns scale on their own (RFC 0004, "A
million people in one room").

| Role | Runs | Listens |
|------|------|---------|
| `all` (the default) | the API and the turns, in one process | `server.addr`, and `webhook_addr` and `metrics_addr` when set |
| `api` | the API, sign-in, the event stream and webhooks; it admits runs onto the queue and executes none | as `all` |
| `worker` | the turns on the run queue (anchor's worker) and what they need: models, tools, the sandbox | nothing but `metrics_addr` when set |

`humagenctl worker` is `humagenctl serve` with the `worker` role, whatever the
file's `server.role` says; a different `-role` on its command line is
refused. `api` and `worker` hand runs to each other through the run ledger
and queue, so both need `stores.kind: postgres`, and a split role on memory
stores is refused at start.

`server.replicas` (or `-replicas`) declares how many processes the
deployment runs on these stores and this bus, its servers and its workers
together, 1 when left out. Humagen does not count its processes; the number
is what the operator says. More than one is refused, by `humagenctl config
check` and at start, on anything one process keeps to itself, and the message
names what to set:

| Kept in one process | Set instead |
|---------------------|-------------|
| The in-memory bus: each process would miss the other's events | `stores.kind: postgres` and leave `bus` out (or `bus.kind: postgres`) |
| Memory stores | `stores.kind: postgres` |
| `disk` or `memory` blobs: each process's published files are its own | `blobs.kind: s3` or `gcs` |
| A session's working files in an isolated sandbox (`docker`, the default, or `local`): they stay with the process that ran the turn | `execution.isolated_working_files: true`, or `sandbox.kind: unisolated` |

The start checks what it opened, so a flag or `$HUMAGEN_POSTGRES_URL` that
chose something the file does not name is checked too. The Helm chart writes
`server.replicas` into the spec it renders: its server replicas at most
(`replicaCount`, or `autoscaling.maxReplicas`) plus its workers at most
(`worker.replicas`, or `worker.keda.maxReplicaCount`), so every pod refuses
at start what it would keep to itself. The chart refuses the same
combinations when it renders.

```bash
humagenctl serve -f humagen.yaml -role api     # behind the load balancer
humagenctl worker -f humagen.yaml              # as many as the queue needs
```

Whatever its role, every process on one database campaigns for leadership,
and only the leader runs the work done once per deployment: the reconciler,
schedules, inbox retention, email notices, knowledge source refresh, catalog
crawls, the flush of pending Slack and GitHub writes, and the sweep that
embeds what each workspace's knowledge and catalog still lack. Each process
embeds what it wrote itself. The leader holds a session advisory lock on its process's
election connection, which every lease the process holds shares (Postgres
connections); when that connection ends, the lock goes with it and another process
takes over within about ten seconds: it waits out the old leader's last check, so two terms never overlap while the old leader can still reach the database. On memory stores the one process
always leads.

The leader keeps where it is in each schedule beside the schedule, so a new
leader, after a handover or a restart, fires the occurrences that fell due
while no process led, each once, from no further back than
`execution.schedule_catch_up`: a Go duration from `0s` to `24h`, `1h` when
left out (or `-schedule-catch-up`). `0s` fires none of them, as before.
A schedule edited, paused or resumed meanwhile starts from when the new
leader reads it, and an occurrence the old leader started joins the run it
started. Each process logs its role at start (`msg=process role=...`)
and logs `platform: leading` when it becomes the leader.

Today every store but feedback is still loaded into memory at start and the
stores' lock admits one process per database
([limits at scale](../architecture/overview.md#limits-at-scale)), so a
deployment runs one process, with `role: all`, until the stores read the
database per request. The roles and the election are in place for that step.

### Postgres connections

`stores.postgres.max_conns` (or `-postgres-max-conns`) is the most
connections one process's pool holds, and `min_conns` (or
`-postgres-min-conns`) how many it keeps open while idle. Left out, the pool
takes `pool_max_conns` and `pool_min_conns` from the URL when it has them,
and otherwise pgx's defaults: the larger of 4 and the process's CPUs, and
none kept open. The stores, the run queue and the bus share the pool.

Each process uses a second pool for transaction locks. Its limit is
`max(4, max_conns)`. It opens connections on demand and marks them with
the prefix `locks:` in `pg_stat_activity`. The separate pool lets a lock
holder use the stores while other requests wait for locks.

Each process also uses up to three dedicated connections.

| Connection | Held |
|------------|------|
| The bus's LISTEN | while anything reads the bus |
| The change notices' LISTEN | while anything watches a store |
| Elections: the leader's lock and every lease (a Slack app's Socket Mode connection) | for as long as the process campaigns, one however many leases it holds |

So one process opens at most `max_conns + max(4, max_conns) + 3` connections, and a deployment
the sum over its server and worker processes, plus what runs beside them:
KEDA's scaler, when the chart's `worker.keda` is on, and a scheduled
directory sync while it runs. Keep that sum under the database's
`max_connections` less its reserved connections. Four server replicas and
three workers at `max_conns: 10` open at most 7 × 23 = 161.

`HUMAGEN_POSTGRES_URL` must reach Postgres in session mode: directly,
through the Cloud SQL Auth Proxy, or through a pooler in session mode, such
as PgBouncer with `pool_mode = session`. The leader and the leases hold
session advisory locks, and the bus and the notices LISTEN, so a pooler in
transaction mode, which hands a connection to another client between
statements, breaks both.

### Repository checkouts

`checkouts` bounds a session's repositories in its runs' sandboxes
([sessions](sessions.md#repositories-in-the-sandbox)). Each server process
keeps the commits it downloaded in a cache on its own disk, at most
`cache_bytes` as the disk charges them and `workspace_bytes` for one
workspace, and downloads at most `fills` commits at once. One repository
holds at most `repo_bytes` in `repo_files` files, and a run's repositories
together at most `run_bytes`. A repository's download may take
`repo_timeout`, and all of a run's `run_timeout`; the run waits that long at
most before its first tool runs. `humagenctl config check` refuses a
`workspace_bytes` that cannot hold one download in flight and a `run_bytes`
below `repo_bytes`. The cache is per host, so each replica keeps its own.

A checkout reads through a GitHub App token minted for that one repository
with read permissions only. The server keeps it in memory for that
repository and gives it to the next checkout while it outlives that
checkout by a minute, so a busy repository is minted about one token an
hour rather than one a checkout. Reuse widens nothing: whether the
repository may be read is decided before each checkout, the token reads
that one repository only, and a token GitHub refuses is dropped and minted
again.

### Folding a workspace's events

The servers fold each workspace's run events into the run index, the journal
and what runs spend, and then act on each run that ended. With
`execution.event_partitions: 1`, the default, one server at a time folds a
workspace's events. A larger number splits them into that many parts, by
run: one run's events stay in order in one part, and the parts spread across
the servers, so more servers fold one busy workspace faster. The System
example above sets it under `execution`.

- Give every server the same number. During a rollout that changes it, the
  servers on the old number and those on the new one both fold the events;
  each event is safe to fold twice.
- Each server writes a record every 5 seconds, and reads only the parts it
  owns by the live records, so a server that starts or stops moves only its
  share. A server that stops hands its parts on within about 5 seconds; one
  that dies, within about 20.
- Each part holds a lease and a reader on the bus while its workspace is
  watched, and each part's reader reads all of its workspace's run events
  and passes over the other parts'. Pick the number from the servers you run
  at most, not from the number of workspaces.
- A run's ending (its answer, its surface reply, alerts, housekeeping) runs
  on a pool of 32 workers in the server that folded it, so a slow one holds
  up no other run.
- A server stops watching a workspace whose events have not moved for 10
  minutes and that has no run unfinished, so idle workspaces hold no reader
  or lease on the bus. Its next run, or anything published for it, has it
  watched again, and it reads on from where it stopped.

### Links on GitHub

`server.github_links` (or `-github-links`) says whether what Humagen posts on
GitHub links to the console. A comment, a review and a check run end with an
arrow to the session they answer in, and a fix pull request names its source
session and alert.

| Value | Links |
|-------|-------|
| `auto` (the default) | only when people sign in with `oidc` or `iap` and `server.public_url` is a public address: not an IP address that is loopback, private, shared (100.64.0.0/10), link-local or unspecified, and not a name of one label or under `.ts.net`, `.local`, `.internal`, `.localhost`, `.home.arpa` or `.lan` |
| `always` | always, for example for a `tailscale` console that posts only in private repositories |
| `never` | never |

Under `tailscale` the console answers only on the owner's tailnet, and `dev`
and `mock` answer only on loopback. A reader on GitHub cannot open a link to
it, so under `auto` such a console posts no link, and its address is not
published in public repositories. A link that is posted is opaque: it
carries a token, not the session's id, and opens only for someone signed in
who may read the session ([GitHub](github.md#the-answer-comment)). A
sign-in kind a program built on the
`humagen` package adds also posts no link under `auto`. Slack is a private
workspace, so its messages keep their link whatever this says.

### Local workdirs

`server.host_workdirs` (or `-host-workdirs`) says whether a session may name
a directory on the server's host for its agents to work in, as the humagen
CLI does for the directory it runs in ([Local workdir](sessions.md#local-workdir)).

| Value | Workdirs |
|-------|----------|
| Left out | taken on a loopback `server.addr`, such as `127.0.0.1:8080`, and refused on any other |
| `true` | taken; on an address that is not loopback the server refuses to start |
| `false` | refused |

A workdir also needs a sandbox that runs tools on this host: `-sandbox=local`
or `-sandbox=unisolated`. The `docker` sandbox does not mount a directory of
the host yet, so a server on it refuses a workdir.

```bash
humagenctl serve -f humagen.yaml -github-links never
```

## Platform

One document per workspace. `metadata.name` is its tenant.

Set `workspace.session_access: {}` to restrict Humagen session reads to the creator.
In `workspace.session_access.admins`, list the exact sign-in subjects of administrators allowed to read under the audit policy.
Each listed administrator must also hold `projects:govern`.
This setting applies to existing and new sessions in that workspace.
It controls Humagen reads. Stored data and copies already sent to external systems retain their existing protections.

```yaml
api_version: humagen/v1
kind: Platform
metadata:
  name: default
  display_name: Acme
spec:
  workspace:                # a field left out is left to the console
    history: {mode: recent, limit: 8000}
    agents: {default: "*"}  # the workspace's own: each agent decides on untagged messages, anywhere
    router: {enabled: true, provider: anthropic, model: claude-haiku-4-5}   # the model that asks them; see The router
    instructions: Acme sells warehouse robots. Answer plainly.   # the workspace's own, sent first
    channels: [{name: announcements, purpose: Company news}]      # the workspace's own; every project has general
    experts: [{who: "role:security", topics: [security]}]         # answer anywhere a nearer project names nobody
    knowledge: [handbook]   # every run in the workspace is grounded in these sources, besides its agent's own
    skills:                 # a message anywhere names one with $summarize, and the agents it starts use it
      - {name: summarize, description: Summarize a thread in five bullets., instructions: "Summarize the conversation so far in five bullets, newest last."}
    mention_kinds:          # @oncall:sre notifies everyone holding sre, besides the built-in @sme: and @skill:
      - {kind: oncall, title: On call, resolves: role}
    members: [{who: "*", role: member}, {who: "role:comms", role: owner}]   # the workspace's own
    project_kinds: [{name: partner, title: Partner, like: account}]          # the workspace's own kinds
    agent_posts: review     # what agents scheduled in the workspace itself post waits for its owners
    run:                    # every run's settings: ceilings bound it, preferences choose within them
      ceilings: {models: ["anthropic/*", "gemini/*"], call_depth: 2, tool_servers: [mcp.acme.example], egress: [api.github.com, "*.pypi.org"]}
      preferences: {model: anthropic/claude-sonnet-4-5}
      personal_accounts: true   # a person's own Personal project may use the accounts they connected. Left out: off
    projects:               # merged into the tree at every start, parents first
      - {name: Launch, description: Everything for the Q4 launch}
      - name: Field
        title: Field engineering
        kind: team          # company | team | account | a project_kinds name. Left out: team
        instructions: Customer accounts. Never promise dates.
        knowledge: [field-playbook]         # runs filed here and below are grounded in it too, nearest first
        skills:                             # $review here and below; a nearer project's of the same name wins
          - {name: review, description: Review a renewal., argument_hint: "[account]", instructions: Check the renewal terms against the contract and list what changed.}
        members: [{who: "*", role: viewer}, {who: "role:field-eng", role: member}, {who: "role:field-leads", role: owner}]
        agent_posts: publish  # what its scheduled agents post goes out at once
        run:                  # tightens the workspace's for runs filed here and below
          ceilings: {tools: [file_read, file_list, "mcp:github"], call_depth: 1}
          preferences: {compaction_tokens: 120000}
        schedules:            # the file's: filed here, paused and run in the console, changed only here
          - {name: field-recap, cron: "41 8 * * 1", agent: humagen-analyst, text: "What changed in Field this week?", deliver: project}
      - name: Globex
        parent: Field       # a project in this file. Left out: the top level
        kind: account
        account: {customer: Globex Inc, external_id: "sf:0015g00000ABC", url: "https://crm.example.com/globex"}
        channels:
          - {name: renewals, purpose: Renewal work}
          - {name: general, slack: {client: slack-acme, channel: C0123GLOBEX}}  # a Slack thread there is a shared thread here
          - {name: pricing, members: ["okta|00u1ana", "role:pricing"]}      # read by these alone; left out, the project's readers. [] closes it
        experts: [{who: "okta|00u1ana", topics: [billing, renewals]}]
        agents: {allow: [globex-helper, lead]}  # narrows: only these run here and below
        members: [{who: "okta|00u1ana", role: owner}]   # no "*": members only, read by its members alone
    # session_access: {admins: ["issuer|approved-admin-subject"]}
    person_credentials: {values: false}   # true lets people store a tool credential's value with humagen
    release_notes: true     # each release's breaking changes and features, posted once in the workspace's inbox from humagen
    inbox_retention: 180d   # how long the inbox keeps what was settled for everyone. Left out: 90d. At least 7d
    triage_agent: humagen-analyst   # labels each alert as it opens, a suggestion only. Empty: the rules label alerts alone
    suggestions: {enabled: true, off: []}   # Low alerts to the people who can act, such as agent.flagged; see Suggestions
    housekeeping: {daily_runs: 2000, daily_spend_micros: 5000000}   # a day's ceiling on naming, notes, summaries and approval decisions; see Housekeeping
    limits: {people: 5000, projects: 500, alerts: 1000, sessions: 10000, project_sessions: 2000}   # how much the workspace holds; each left out is its default, and none goes below it. See Workspace limits
    # retention: {sessions: {after: 365d, action: archive}, runs: 400d}   # off unless written out; see Session and run retention

  models:                   # each a slot: anthropic | openai | google | groq | fireworks
    - name: anthropic       # what an agent names as its provider
      kind: anthropic
      anthropic: {key: {ref: env:ANTHROPIC_API_KEY}, max_output_tokens: 32000, native_tools: [web_search]}   # at most this much output from one model call. Left out: the model's own limit. native_tools: what the provider may run itself. Left out: none. workload_identity in place of key: see Workload identity
    - name: gemini
      kind: google          # Gemini; vertex: {project: P, location: us-central1} for Vertex AI
      google: {key: {ref: env:GOOGLE_API_KEY}}
    - name: local
      kind: openai          # any server that speaks the OpenAI API: see OpenAI-compatible servers
      openai: {base_url: "http://127.0.0.1:8000/v1"}
    - name: groq
      kind: groq            # openai on Groq: base_url https://api.groq.com/openai/v1 and key {ref: env:GROQ_API_KEY} by default

  model_policies:
    - name: default
      models: [{provider: anthropic, model: YOUR_MODEL}, {provider: local, model: YOUR_LOCAL_MODEL}]
      fallback_on: [unavailable, rate_limit]

  tools:                    # each a slot: mcp
    - name: docs            # granted to an agent as mcp:docs or mcp:docs:write
      kind: mcp
      mcp:
        transport: http
        endpoint: https://mcp.example.com
        credential: {ref: env:DOCS_MCP_TOKEN}
        accept:             # pinned by schema hash; new or changed tools stay pending
          - {name: search, schema_hash: 9f2c4e, class: read}
    - name: issues          # granted as mcp:issues; each person reaches it as themselves
      kind: mcp
      mcp:
        transport: http
        endpoint: https://issues.example.com/mcp
        credential_scope: person   # shared (the default) or person. A person-scoped tool names no credential
        accept:             # not reached at start, so each tool carries the form its server offers
          - name: search
            description: Search issues
            input_schema: {type: object, properties: {q: {type: string}}}
            schema_hash: 21877437383c4aa0e8fc28bbe3abc1d801bac704010bcdd62a93e30dafd20ab6
            class: read

  connectors:               # each a slot: bigquery. What the catalog lists, and agents query in place
    - name: warehouse
      kind: bigquery
      owner: ana@acme.example   # whose credential it is: they see its entries and may query it
      project: Field        # whose members see its entries once the owner publishes them
      refresh: 24h          # how often it is crawled, at least 1h
      bigquery:
        project: acme-analytics
        datasets: [billing, web]   # the catalog and every query keep to these
        max_bytes_billed: 1073741824   # one query reads at most this; refused before it runs otherwise
        max_rows: 200
        # credential: {ref: env:BQ_KEY}   # a service account key; left out, the VM's service account

  agents:
    - spec:
        name: lead
        provider: anthropic     # a model, never a nickname: the chain is the agent's own
        model: claude-sonnet-5-5
        fallbacks: [{provider: openai, model: gpt-6.2-sol}]
        system_prompt: You coordinate work.
        access: {spawn: [helper]}
        skills: {loadable: [secure-review]}   # library skills it may load mid-run with use_skill, or [*]; none when left out
        max_steps: 32           # model calls one turn may make while it calls tools, 1 to 64. Left out: 16
    - spec: {name: helper, provider: local, model: YOUR_LOCAL_MODEL, system_prompt: Do one task well.}
    - spec:
        name: pr-reviewer
        provider: anthropic
        model: claude-sonnet-5-5
        system_prompt: You review pull requests.
        review: {approve: when_clean, block_on: warning}   # see Review policy
    - project: Globex       # its home: only Globex's readers see it, and it answers only where they alone read
      spec: {name: globex-helper, provider: local, model: YOUR_LOCAL_MODEL, system_prompt: You know the Globex account.}
    - file: agents/reviewer.agent.md   # the Humagen SDK's own format; a .json or .yaml file holds a spec instead
      policy: {answerers: ["role:field-leads"], tagged_only: true}   # what the .agent.md does not say

  surfaces:
    slack:                  # humagen runs the Slack app as its client, over Socket Mode
      enabled: true
      team: T0123456
      bot_token: {ref: env:SLACK_BOT_TOKEN}
      app_token: {ref: env:SLACK_APP_TOKEN}
      operators: [U0123456]
      command: /agent       # `humagenctl slack manifest -f humagen.yaml` writes the app's manifest
      description: Acme's agents in Slack     # the manifest's; each left out is Humagen's
      background_color: "#1a1a2e"
      command_description: Ask Acme's agents
      command_usage_hint: "[question]"
      code_channels: false  # true offers Continue in a Code Channel; needs the manifest pushed and the app reinstalled
      humagen_client:          # how the app signs in to humagen's API. Dev sign-in needs none
        token_url: https://login.example.com/oauth2/v1/token
        client_id: humagen-slack
        client_secret: {ref: env:HUMAGEN_SLACK_CLIENT_SECRET}
        scopes: [humagen:agents:read, humagen:runs:read, humagen:runs:write, humagen:billing:read, humagen:projects:read, humagen:clients:read]
        audience: ""        # set when the provider needs one named
      # humagen_token: {ref: env:HUMAGEN_SLACK_API_TOKEN}   # instead: a bearer token that does not expire
      machine: humagen-slack   # the subject that credential signs in as. Under tailscale leave it out
      people:               # optional: a Slack user id to their subject here, for people who have not linked their Slack account
        U0123456: "issuer|person-subject"
    github:
      enabled: false
      owners: [acme]
      token: {ref: env:HUMAGEN_GITHUB_TOKEN}
      webhook_secret: {ref: env:HUMAGEN_GITHUB_WEBHOOK_SECRET}
      login: humagen[bot]      # the app's own login; see github.md, "Who a comment asks"
      repo_context:           # defaults for repositories this app covers
        instructions: false
        skills: off
        formats: [agents-md, agents-skill]

  branding:                 # this workspace's, over the System document's, once its people sign in
    wordmark: Acme Field
    palette: {accent: "#2e9e8f"}   # one color is both themes'
    welcome: {title: "Welcome to {name}", text: Ask the field team anything. Your drafts stay private until you share them.}
    starters:               # replace the suggestions on an empty conversation; [] shows none
      - {agent: lead, label: Plan the week, text: "Plan this week's customer visits for "}
    copy:                   # the console's own text, by key: humagenctl config copy-keys lists them
      navigation.projects: Accounts
```

### Repository guidance policy

`surfaces.github.repo_context` sets the guidance policy for repositories this
GitHub app covers. `instructions` defaults to `false`. `skills` defaults to
`off`. Set `skills: offer` to allow repository skills for agents that can
load them. Leave out `formats` to allow all supported formats. Use `[]` to
allow none. The formats are listed in [RFC 0014](../rfcs/0014-repository-instructions-and-skills.md#3-who-turns-it-on).
Each repository can override the policy in its settings. This phase stores
the policy. Run-time reading and skill offers are tracked in RFC 0014.

### Model output cap

`max_output_tokens` on a model's block caps the output tokens of one model
call. It applies to every model the block serves, on every built-in kind:

| Kind | Sent as | Left out |
|------|---------|----------|
| `anthropic` | `max_tokens` | the model's own limit, or 4,096 for a model the catalog gives no limit for. Anthropic takes a cap on every request |
| `openai`, `groq` | `max_completion_tokens` | no cap is sent |
| `google` | `generationConfig.maxOutputTokens` | no cap is sent |

The value is at least 1. Zero or less is refused when the file is checked.
A block serves many models, so a value above one model's own limit is not an
error: that model is sent its own limit. A model the catalog gives no limit
for is sent the value as written.

Anthropic and OpenAI count a model's reasoning against the cap, so a low value
can end a call before its answer. A run's budget is settled after each call,
so one call may pass the budget by up to this much output.

A provider a workspace's administrators set up in the console has no such
field: it runs as a block that leaves it out.

### Native tools

`native_tools` on a model's block lists the tools its provider may run
itself, inside its own model call, in place of Humagen's tool of the same
name. Left out, it is empty: every tool runs in Humagen. The one native tool
now is `web_search`.

A turn uses the native tool only when all of these hold:

1. The agent is granted the tool (`tools: [web_search]`). An agent without the grant gets no search of either kind.
2. Every model the turn may call, its own and each fallback, runs on a block that lists the tool.
3. The Humagen SDK's model catalog says each model supports the tool and lists USD prices for the model and its search fee. The provider's adapter can send the tool.
4. Nothing would hold a call for a person. A native search runs inside the model call, so it cannot wait. The turn keeps Humagen's tool when the agent asks approval for `web_search`, when the operations policy asks before reads or forbids them, and when the run carries, or could gain, a person's private context: grounding sources, a tool that reads with a person's account, a tool group, a corpus tool, or calls to other agents, including those started by mentions. `use_skill` does not take the native search away: in a turn whose models search natively, it loads only the skills of the project chain, never a person's own.

Otherwise the turn keeps Humagen's own `web_search`, which searches from
the server. A native search leaves no tool call and no source in the
conversation yet: the Humagen SDK's flow does not publish the citations a provider
returns. A native search is capped at 5 searches per model call where the
provider takes a cap. Each Anthropic search costs $0.01. The fee counts
against the run budget and the workspace and agent spending limits.

| Kind | Native `web_search` |
|------|---------------------|
| `anthropic` | Anthropic's web search tool |
| `google` | Humagen’s tool runs. The current adapter does not request native search invocations. |
| `openai`, `groq` | none: the adapter cannot send it, so Humagen's tool runs |

A provider a workspace's administrators set up takes the same list as
`native_tools` (`PUT /api/v1/model-providers/{name}`).
`GET /api/v1/model-providers/{name}/native-tools?model=M` reports which native
tools the model has, which the provider allows, and which a turn would use.

### Workload identity

A model of kind `anthropic`, `fireworks` or `openai` can authenticate with workload
identity federation in place of `key`. The process proves who it is with an
identity token, and the adapter exchanges that token for a short-lived
access token and refreshes it. No API key is stored.

```yaml title="Models with workload identity"
models:
  - name: claude
    kind: anthropic
    anthropic:
      workload_identity:
        source: gcp                           # the Google metadata server's ID token
        federation_rule: fdrl_YOUR_RULE
        organization: 00000000-0000-0000-0000-000000000000   # your organization's UUID
        service_account: svac_YOUR_ACCOUNT    # optional
        workspace: wrkspc_YOUR_WORKSPACE      # optional. Left out: the rule decides
  - name: gpt
    kind: openai
    openai:
      workload_identity:
        source: gcp
        identity_provider: YOUR_IDENTITY_PROVIDER
        service_account: YOUR_SERVICE_ACCOUNT
  - name: fireworks
    kind: fireworks
    fireworks:
      workload_identity:
        source: gcp
        identity_provider: accounts/example/workloadIdentityBindings/inference
```

| Field | Kinds | Required | Left out |
|-------|-------|----------|----------|
| `source` | all | yes: `gcp` or `file` | |
| `audience` | all, `gcp` only | no, an https URL | `https://api.anthropic.com` for anthropic, `https://api.openai.com/v1` for openai, `https://api.fireworks.ai` for fireworks |
| `token_file` | all, `file` only | yes, an absolute path | |
| `federation_rule` | anthropic | yes, `fdrl_...` | |
| `organization` | anthropic | yes, a UUID | |
| `service_account` | anthropic: `svac_...`; openai | openai only | anthropic: the rule's target |
| `workspace` | anthropic | no, `wrkspc_...` or `default` | the rule decides |
| `identity_provider` | openai, fireworks | yes | |

A refused exchange reports its cause to `fallback_on`: `auth` when the
provider or the metadata server refuses the identity, `rate_limit` for a 429,
and `unavailable` for a timeout, a 5xx or an unreachable metadata server. A
policy with `fallback_on: [unavailable, rate_limit]` moves on to its next
model for the last two, and stops on `auth`.

- `gcp` asks the metadata server for an ID token with the `audience` and
  `format=full`, so the token carries the service account's `email`. On GKE
  this is the Google service account the pod's Kubernetes service account
  impersonates. The token is kept until five minutes before it expires.
- `file` reads a JWT from `token_file` at every exchange, such as a projected
  Kubernetes service account token. Its audience is the one the projected
  volume asks for. Anthropic accepts a token with a `jti` claim only once,
  and a projected token has one: the file must hold a new token before each
  refresh, or the exchange fails with `jti_reused`. Prefer `gcp` on GKE.
- A block with both `key` and `workload_identity` is refused, and so is a
  block with neither. A `base_url` beside `workload_identity` is refused: the
  token goes only to the provider's own address. Another provider's field is
  refused, and so is `vertex`, which is for kind `google`.
- Each declared model builds its identity once, so every turn shares one
  access token. Health has no check for such a model, as for Vertex.
- Only a Platform document sets it. A provider a workspace's administrators
  set up in the console has no such field.

Register the issuer and a rule in each provider's console:

| | Claude Console, Workload identity | OpenAI dashboard, Workload Identity Provider |
|---|---|---|
| Issuer | `https://accounts.google.com`, discovery | `https://accounts.google.com`, no uploaded JWKS |
| Audience | `https://api.anthropic.com` | `https://api.openai.com/v1` |
| Subject | rule claims `sub` (the Google service account's unique ID) and `email` | service account mapping `sub` = the unique ID |
| Maps to | a service account (`svac_...`) in a workspace | an OpenAI project's service account |

### The router

`workspace.router` is the model that asks the workspace's agents whether to
take a message that names none, and reads what a message posted while agents
work does to that work (queue, replace or stop). It is off by default: then
no agent takes a message on its own, a console message goes to the best
search match, a reply a Slack thread listens to is kept unanswered, and
every follow-up queues.

| Field | What it is | Left out |
|-------|------------|----------|
| `enabled` | Turns the router on | Off |
| `provider` | A provider in `models`, or one the workspace's administrators set up in the console and left on. Not `policy` | None. Required when enabled |
| `model` | One of the provider's models. A small, fast one is enough | None. Required when enabled |

The key is the provider's, read as its reference says when each question is
asked. It is never part of the router's setting. A provider that is not set
up fails the start.

Each question is bounded: one call with no tools, low reasoning effort where
the model takes it, an answer of at most 256 tokens where the provider takes
a cap, a reply of at most 4 KiB, and 8 seconds. How many are asked is
bounded on every path:

| Path | Who is asked |
|------|--------------|
| A message that names no agent where the default is `*` | the best 3 matches search finds; none when nothing matches |
| A reply a Slack thread listens to | the thread's own agents (those it selected, its default, the Slack app's named `default_agent`, else those that answered in it), at most 5; a thread with none asks the best 3 matches, and none when nothing matches. A reply its poster may not post is refused first, and asks nothing |
| A message posted while agents work | one question, about the follow-up |
| `POST /api/v1/routing-previews` | the best 3 matches, and only for a caller who holds `runs:write`; anyone else gets what search found, with nothing asked |

Each call is counted in the usage ledger as a model call, toward the
workspace, the project and the agent it asked about. A call the provider
reports no usage for is counted at a conservative estimate: a token for every
three bytes sent, and the whole output cap. A scope at its spend or token
limit asks nothing: every agent stays out and a follow-up queues. Limits on
runs started or in flight do not apply, since a question starts no run. A
question that fails or times out is a no.

Set here, it is applied at every start; left out, it is the console's
(Settings, Workspace, Routing). It changes through its own route,
`PUT /api/v1/settings/router`, which takes `clients:write`; a workspace settings
write keeps it as it is.
A program built on Humagen may pass its own asker as `platform.Config.Router`,
which comes first.

### Branding

`branding` is how the console looks and what it calls itself. Everything left
out is Humagen's own. The System document's is the deployment's, and it alone
covers what is served before anyone signs in; a Platform document's is that
workspace's, field by field over the deployment's, applied once a person of
the workspace signs in.

| Field | What it changes | Where |
|-------|-----------------|-------|
| `name` | The product's name: the tab title, the sidebar's wordmark and the installed app's name, unless each is set itself. Left out, `metadata.display_name` | both |
| `title` | What follows the page's own name in the browser tab, after ` · ` | both |
| `wordmark` | The text beside the logo in the sidebar. `""` shows the logo alone | both |
| `logo` | `{path, dark, alt}`: an `.svg`, `.png`, `.webp` or `.jpg` of at most 512 KiB in place of Humagen's mark. `dark` is the same kind of file drawn in the dark theme; left out, `path` is drawn in both | both |
| `icons` | A directory of files that replace the console's icons by name: `favicon.svg`, `favicon-32.png`, `apple-touch-icon.png`, `icon.svg`, `icon-192.png`, `icon-512.png`. `favicon-dark.svg` and `favicon-dark-32.png` are added for the tab while the device is in its dark theme; an SVG favicon may instead carry its own `prefers-color-scheme` style. One it lacks stays Humagen's; any other name is an error | System |
| `manifest` | The installable app's `name`, `short_name`, `description`, `theme_color` and `background_color` | System |
| `palette` | `accent`, `surface` (the page), `plane` (the sidebar and panels), `text` and `rule` (lines), each `{light, dark}` or one color for both themes | both |
| `fonts` | CSS font-family lists for `ui`, `heading` and `mono` text, and `files`: up to 12 `{family, path, weight, style}` faces (`.woff2`, `.woff`, `.ttf` or `.otf`, at most 2 MiB each) the server serves for those lists to name. A face named without a file must be installed on the device. A workspace's files replace the deployment's | both |
| `entry_agent` | The agent people talk to the deployment through, `humagen` when left out: lowercase kebab case. It owns each root session that names nobody, answers simple asks and calls specialists as child sessions (docs/architecture/projects.md#the-entry-agent). The GitHub check run is named for it by `name` | System |
| `welcome` | `{title, text}` of the announcement a workspace's people find first in its inbox. Left out, Humagen's, with the product's name in place of Humagen. It is posted once, so a change reaches only a workspace not yet welcomed | both |
| `starters` | Up to 6 `{agent, label, text}` suggestions on an empty conversation, each shown only where its agent can answer. `[]` shows none | both |
| `copy` | The console's own text by key, such as `navigation.agents: Assistants`. `humagenctl config copy-keys` lists the keys; an unknown one is an error. A workspace's keys are merged over the deployment's | both |
| `email` | What notification emails say: `subject`, `single` (one update), `multiple` (with `{count}`) and `footer`. `{name}` is the product's name in each. Left out, Humagen's under the product's name | both |
| `terms_url` | The `https` address of your page of terms, in plain ASCII: `https` in lower case, a host name, an optional port and a path. Write a name in another script in its encoded form. The console shows "{name} is AI and can make mistakes." under the composer, with `name` for {name}, and adds a Terms link to this address when it is set. Left out, the line has no link. The copy key `dock.aiNotice` rewords the sentence; `{name}` is the one placeholder it takes. `whoAnswers.handOffFailed`, said when a handoff did not go through, takes `{agent}`, the agent that still coordinates | both |

Colors are hex, `#rgb` or `#rrggbb`. Text must reach 4.5:1 on its surface and
the accent 3:1 in each theme (WCAG AA), against Humagen's own for a side left
out; a workspace's palette is checked over the deployment's. The product's own messages in the inbox are shown from its name. The accent is
the console's default: a person still picks their own under Settings, where
Workspace returns to it. Paths are read at start, from the working directory,
like `agents[].file`, so a missing file, an SVG carrying a script, or an icon
under a name the console does not have fails the start rather than a page.

The server writes the deployment's name, theme color and stylesheet into the
console's page and manifest as it serves them, so nothing is rebuilt and the
checkout stays clean. A workspace's reaches the console through
`GET /api/v1/branding`.

Some of a workspace's identity lives outside Humagen. A Slack app's icon and
its bot's picture are set on the app's page at api.slack.com: Slack's
manifest has no field for them. A GitHub App's name and avatar are its
registration's on GitHub, and every review comment and check run carries
them; `surfaces.github.login` only tells Humagen what that login is.

### Agent workflows

Add `run_workflow` to an agent's `tools` and define its named `workflows` in the
same spec. The model supplies the name and task input. The definition and its
worker list are pinned to that agent revision for the life of the run.

```yaml title="Agent spec settings"
tools: [run_workflow]
access:
  spawn: [reviewer, analyst, writer]
workflows:
  - name: release-brief
    graph:
      - id: review
        agent: reviewer
        brief: Return ready if all release checks passed.
      - id: risks
        agent: analyst
        brief: Summarize rollout risks.
      - id: write
        agent: writer
        brief: Draft the release brief from the checks and risks.
        after: [review, risks]
        when: {node: review, equals: ready}
  - name: refine-brief
    swarm:
      members: [reviewer, writer]
      entry: writer
      max_steps: 4
```

A graph runs in dependency order and starts independent nodes together. A
node receives the task and bounded answers from the nodes in `after`. The
optional `when` matches the trimmed answer of a direct dependency exactly.
Nodes downstream of a failure are blocked. A conditional skip has no answer
and does not block a dependency on its own. Graphs accept up to eight nodes
and reject cycles.

A swarm starts at `entry`. Each worker returns its current answer and may
nominate another configured member. The next worker receives that answer and
the original task. A worker can finish immediately. If the swarm reaches
`max_steps`, it returns `step_limit` with the last answer and visited members.
The configured maximum is eight steps.

Each worker is an attached child run with its own audit trail, sandbox, and
budget. Project visibility, spawn grants, call policy, action policy, budget,
depth and fan-out controls still apply. A worker that needs separate call
approval must be called through the `agent` tool. Workflows refuse to forward
private run context or return a worker's private answer.

### What the file owns

A Platform document is applied at every start, and is the floor the console
builds on:

- **Agents** in the file are created, or revised to the file's spec. An
  unchanged spec makes no new revision. An edit made in the console to an agent
  the file declares lasts until the next start. `auto` and `sme` are reserved,
  so never an agent's name (`humagenctl config check` refuses one written inline, the
  start one read from a file), and a new agent named like a handle a person
  in the workspace goes by fails the start with "a person goes by @dana", as
  the API answers 409.
- **Workspace** fields that are set are applied; fields left out stay as the
  console left them.
- **Projects** in the file are created, or taken over when the console made
  one by that name, parents first, and are managed by the file. A field the
  file sets is the file's, and the console cannot change it (409); a field
  it leaves out stays the console's. `workspace.instructions` are the
  workspace's own in the same way. An unchanged entry makes no new version.
  A project made in the console survives every start, and one that leaves
  the file stays, no longer managed, so it can be changed or deleted in the
  console again. A project's **channels** and **experts** are the file's in
  the same way: a channel the file declares is created or taken over, and
  one that leaves it stays, unmanaged; experts the file sets, even as `[]`,
  are the file's, and experts it leaves out stay the console's. The
  **knowledge** sources a project or the workspace names, and the
  **skills** it declares, are the same: the file's when it sets them, even
  as `[]`, and the console's when it leaves them out. A project's **schedules** are the file's whole: created, or taken over when
  the console made one by that name, filed in the project; the console can
  pause, resume and run one, not change or delete it (409), and one that
  leaves the file stays, the console's again. Schedules are applied last,
  once the agents and their homes are in.
- **Agents are independent of projects.** Any agent answers in any
  project, unless an `allow` list leaves it out: `allow`, set on the
  workspace or a project, is the only agents that may run there and below,
  and a project below can only narrow it. `workspace.agents.default`
  answers a message that tags no agent anywhere (an agent, or `*` for
  everyone decides: each agent that is not `tagged_only` is asked whether to
  join, see [the dynamic router](../architecture/projects.md#the-dynamic-router)).
  `auto` still works and reads as `*`, with a load note asking to write
  `"*"`. Each list names agents in the file or the platform's own. Set,
  they are the file's as a whole, and the console cannot change them. An
  agent's `project` is its home, which says only who sees it: an agent homed
  in a project everyone reads answers anywhere, and one homed in a project
  kept to its members answers only where its readers alone read. The
  workspace default must be allowed at the workspace. `enable`, a project's
  `default` and a channel's `default` are no longer read; a file that sets
  them still starts, with a load note for each. They are applied in this
  order: the workspace, the projects, the agents, then each agent's home. A
  home that leaves the file stays. `workspace.baseline` is gone: a file
  that still sets it fails with "baseline is now workspace.agents.default".
- **Models and tools** exist only while the file declares them. A tool's
  pinned schemas are its acceptance; anything else stays pending. A tool's
  `credential_scope` says whose credential reaches it: see
  [Tools that act as you](#tools-that-act-as-you).
- **GitHub** is a client managed by the file, `file-github`, read-only in
  the API. The one an earlier start kept is changed to what the file says, so
  a field added later, such as `login`, takes effect at the next start.
  `enabled: false` turns it off: it stays the file's and answers no webhook
  until the file turns it on again. A section that leaves the file leaves the
  client as it is, still answering. An unchanged section makes no new
  version. A client of that id made in the console is left as it is.
- Nothing is deleted because it left the file.

### Agent files

An agent is a `spec` inline, or a `file`. A file ending in `.agent.md` is a
SDK definition: YAML frontmatter (`apiVersion: humagen/v1`, `name`,
`version`, `model.use: provider/model`, `tools`, `subagents`,
`approval.ask`), then the system prompt. A file with the earlier
apiVersion, `saige/v1`, still reads. Humagen writes `humagen/v1`.
For rollback, use v0.280.0 or later to read new definitions.
A definition stored as `saige/v1` keeps that apiVersion and its digest, so a
run that pinned it still verifies. Any other file holds a spec as JSON or YAML.

```markdown
---
apiVersion: humagen/v1
name: reviewer
version: 1.0.0
description: Reviews changes.
model:
  use: anthropic/YOUR_MODEL
---
Review the change and list what is risky.
```

`policy` goes beside an `.agent.md` file, and only there. It holds what
the Humagen SDK's format does not: `approvers`, `self_approval`, `answerers`,
`tagged_only`, `workspace_areas`, `mcp_write` (the MCP servers whose write
tools it may call), `knowledge` and `fallback_on`. Left out, it grants
nothing beyond the file.

People pick agents, not models: an agent's model chain and reasoning effort
are its definition's, and nothing overrides them per message. The Humagen SDK's format
has no effort field, so an `.agent.md` file sets it in its metadata,
`metadata: {humagen_effort: high}`, and the API as the agent's `effort`. It
is sent only to the chain's first model, and only when that model takes it;
a run moved to a fallback answers at the model's default. Of the built-in
model kinds, `anthropic` sends it, as `output_config.effort` with adaptive
thinking. A model of kind `openai`, `groq` or `google` answers at its default.

An agent's step limit is `max_steps`: the most model calls one turn makes
while it calls tools, from 1 to 64. Left out, or 0, it is the platform's
default of 16. The reviewers and the skill runner ship with 32 and the analyst
with 20, because they read many files or summaries before they answer. Each
step is a model call that sends the turn's whole context again, so a higher
limit costs more per turn; a workspace's spending limits still apply. An
agent that reaches its limit does not fail. It is asked once more, with its
tools withheld, to answer from what it has found and to say it stopped early.
The run completes, and its answer is marked as stopped at its step limit in
the console, in Slack and on GitHub, and for an agent that called it. Such a
run counts as completed in an agent's success rate, but never as completed
without help: usage counts it apart as `step_limited`, its online eval fails
on `step_limit`, and an eval gate does not score it. The run fails instead
when that last answer is empty or does not match the agent's `output`
schema, and the approval agent always fails at its limit, so the call it was
deciding waits for a person.

A run asked for a review has one more rule: its last step is a wrap-up step.
The agent is told the step is its last, and it is offered only
`submit_review`, so it still submits what it found. A review submitted there
never approves a pull request, and it opens by saying it stopped at the step
limit; so does a review marked as stopped at the limit. A review run that
answers at that step without submitting, in text or with nothing, fails, and
Humagen posts a short comment on the pull request saying the review stopped
at its step limit. Any other run's last step keeps every tool, a reply run
that may still call `start_review` included. An `.agent.md` file
sets the limit in metadata, `humagen_max_steps`, as a number in a string.

An agent's answer can have a shape: `output: {schema: <JSON Schema>}`, for an
object. Its model is asked for structured output under the schema, and a model
that cannot give it fails the run instead of answering in free text. The
answer, checked against the whole schema, is kept on the run as `output`. An
`.agent.md` file sets it in metadata, `humagen_output_schema`, as the schema in
a JSON string.

An agent may load library skills mid-run: `skills: {loadable: [<name>, ...]}`,
or `[*]` for any published skill of the run's project chain. Left out, it
loads none. The list grants `use_skill`: each turn of an agent that lists at
least one skill is offered the tool, whether or not its `tools` name it, and
the stored revision does not change. A run's tool ceiling that leaves
`use_skill` out, a pinned skill's tool limit that leaves it out, and an action
policy of `never` for calling agents still take it away. Each load runs the skill as a
subagent, `skill-runner` from the Review package, under the same depth,
fan-out and budget limits as the agent tool. The host pins that one skill on
it and narrows its tools as the skill says; the model only names the skill.
Its place is its caller's, so it reads the caller's repository as its own. It
answers with findings in the review report's shape, each with
`found_by: skill-runner#<skill>`. With `[*]`, a run a person asked for may
also load that person's own published personal skills, but only where they
alone read the conversation: their own private conversation in the console,
or a direct message with a surface's app. A skill of the run's project chain
always comes first, so a personal skill never stands in for one of the same
name, and a listed name loads only from the chain. Loading a personal skill
marks the run and its subagent private, as a personal skill named in a
message does. A run another agent called acts for nobody and loads no
personal skill, and no run loads another person's. An
`.agent.md` file sets the list in metadata, `humagen_skills_loadable`, as one
comma-separated string.

A repository skill has the name `repo:<name>`. An agent can load one when
its pinned spec names it or `repo:*`, which grants `use_skill`, and the repository
settings offer skills. The agent can list repository selectors alongside
library selectors. The run uses the skill from its pinned repository commit.
The repository's `allowed-tools` can restrict the subagent within the caller's
tools. Supporting files come from the same snapshot. A person can invoke a
person-only repository command with `$repo:<name>` when the repository offers
skills. Humagen uses the pinned command's prompt as untrusted guidance. The
command does not grant tools or execute files.

The approval agent ships with a schema of `decision` (allow, ask or deny),
`reason` and `references`. A workspace may give it its own, which must keep
`decision`, a required string whose enum is drawn from allow, ask and deny, and
`reason`, a required string. Any other field, such as `risk`, `conditions` or
`notify`, is recorded with each judgement in the audit as `field.<name>` and
shown on the approval card. `humagenctl config check` refuses a schema without
that core. An answer that is missing or does not hold to the schema leaves the
call for a person.

The schema as it ships also has an optional `answer`: in a session set to Auto
(approval mode `auto`), the approval agent is shown a question an agent asks a
person, and answers it with `decision: allow` and `answer` (one of
the options for a choice, words for a reply) only when the session already
settles it. A workspace schema without `answer` keeps working and decides calls
only: every question goes to a person. Auto is a person's choice for one
session, made in the console or in Slack, not a spec field; a session asks
until someone chooses it.

A `choices` block
from an older policy or agent spec is not read: a file that has one still
starts, with a load note. `subscriptions` is refused: the platform decides
what wakes an agent. The Humagen SDK checks the file at start, then the platform's
own rules apply as to any spec. The file's `version` is not kept: the store
numbers each change, and a run pins the version, digest and policy it
started with.

### Review policy

An agent's `review` says how its pull request reviews decide. The host
chooses the review's event from the report and this policy. The model never
chooses it, and text in a pull request cannot change it.

| Field | Values | Left out | What it does |
| :--- | :--- | :--- | :--- |
| `approve` | `never`, `when_clean` | `never` | `when_clean` approves a review the host finds clean. `never` posts it as a comment. |
| `block_on` | `error`, `warning`, `info` | `error` | A finding at or above this severity requests changes, whatever the verdict. |

A review approves only when all of these hold:

1. `approve` is `when_clean`, in the revision the run started with and in
   the agent's current one, and the repository's settings do not say
   `approve: never`.
2. The verdict is `approve`, and no finding is at or above `block_on`.
3. The host read every check on the reviewed commit itself, fewer than
   1,000. Leaving out the app's own checks, none is pending or failed, and
   at least one concluded success (the Humagen SDK's `ChecksAllow`).
4. The pull request is open, not a draft and still on the reviewed commit,
   and its author is not the app.
5. The run was an automatic review, or asked (by a comment or a review
   request) or resumed by a person the GitHub client acts for (a linked
   account, `github.people` or `github.askers`) who is known by GitHub user
   ID and wrote neither the pull request nor any of its commits, as author,
   committer or co-author.
   The app has not approved the commit already, and no change request it
   posted for another agent is outstanding
   ([GitHub](github.md#native-reviews-and-feedback) says which runs approve
   today).

A verdict of `request_changes`, or any finding at or above `block_on`,
requests changes. Anything else is a comment. The example above has
`pr-reviewer` approve clean reviews and request changes on a finding that
should be fixed. An `.agent.md` file sets the policy in its metadata:
`metadata: {humagen_review_approve: when_clean, humagen_review_block_on: warning}`.
A repository's settings may set `approve: never`, which only makes the policy
stricter ([GitHub](github.md#repository-settings)). How the event is posted
is in [GitHub](github.md#native-reviews-and-feedback).

### The Slack app

`surfaces.slack` runs the Slack app (`apps/slack`) beside the server as a
client of its API, restarting it when it exits. It needs Node.js on `PATH` and
`apps/slack` with its dependencies installed (`pnpm install`), found under the
working directory, beside the binary, or at `HUMAGEN_SLACK_APP_DIR`. The Humagen image
carries both: Node.js, and the app with its dependencies at
`/usr/share/humagen/slack`, which the image's `HUMAGEN_SLACK_APP_DIR` names. Where
either is missing, the surface is logged as off and the server runs without it.

The app is given its tokens, its workspace and Humagen's address, plus `PATH`,
`HOME`, `TMPDIR`, `TZ`, `XDG_STATE_HOME`, the `NODE_OPTIONS`,
`NODE_EXTRA_CA_CERTS`, `NODE_USE_ENV_PROXY` and proxy variables, and
`SLACK_BRANDING` and `SLACK_SOCKET_*`, when they are set. Nothing else of
Humagen's environment reaches it.

`humagenctl slack manifest -f humagen.yaml` writes the app's manifest from the
surface: its name (`app_name`, else the workspace's or deployment's
`display_name`), `command`, `description`, `background_color`,
`command_description` and `command_usage_hint`, each Humagen's when left out.
The default bot uses `channels:read` to read the current public channel’s name, topic and purpose on a mention.
`code_channels: true` adds the code channels feature and the
`code_channels:manage` and `groups:read` scopes to that
manifest, and starts the app with `SLACK_CODE_CHANNELS=1`. It is off unless
set, and the manifest is then the one every install already has. Turning it on
changes the manifest, so push it and reinstall the app before the setting does
anything: until then Slack refuses the call and conversations stay in their
threads. See [the Slack app](https://github.com/urmzd/humagen/blob/main/apps/slack/README.md#code-channels).
`-redirect-url https://HOST/connections/callback` adds what
[linking a Slack account](connections.md#turning-it-on) needs: that URL under
`oauth_config.redirect_urls`, and the user scopes `openid` and `profile`.
Without it the manifest asks for neither. It is a flag, not a spec field, so
a deployment's CI builds the manifest without a spec.
What the app says in Slack itself (its tagline, disclaimer and suggested
prompts) is the `SLACK_BRANDING` file's. The app's icon and its bot's
picture are set on the app's page at api.slack.com.

It calls Humagen's API with a credential for the server's sign-in. Under `dev` it
needs none. Under `oidc` the embedded app can set `local_machine: true`. Humagen
mints a token for the life of the process and accepts it only on the loopback machine
listener. Omit `machine`, `humagen_client` and `humagen_token` in that mode.
Otherwise, under `oidc` or `mock` use `humagen_client`: a machine client of
the identity provider, whose access tokens the app gets with client credentials
and renews as they expire, with the scopes [the API](../api/index.md#authenticate-a-machine)
lists for a Slack surface. `humagen_token` is a bearer token given as it is, for a
token that does not expire; set one or the other. Under `tailscale` it needs
none and takes none: a process cannot sign in through Tailscale Serve, so the
server makes a credential for the app it starts, new at every start and kept
in memory only (see [security](../architecture/security.md#the-slack-app-under-tailscale)).
A `humagen_client` or `humagen_token` under `tailscale` is refused, since
nothing could verify it. A spec that needs a credential and has none is
refused when it is checked, and so is a start whose `-auth` flag needs one the
file does not give.

#### Whom the Slack app acts for

The app answers only a person who
[linked their Slack account](connections.md#accounts-a-person-links) in
`team`, or whom `people` names ([who can start a run](slack.md#who-can-start-a-run)).
The server keeps a [client](clients.md#people-a-slack-app-answers-for) for
the app, and starts the app with `HUMAGEN_CLIENT` set to that client's id,
when `team` is a team id and the app's credential is known (under `tailscale`
sign-in the server's; under any other, `machine`), or when `people` is set.
A linked or mapped person's message, runs, Home tab and answers to a run's
questions are then theirs. Anyone else is told their Slack account is not
linked and how to link it, and nothing starts for them.

`people` is optional. It names who is who for people who have not linked, a
Slack user id (`U...` or `W...`) in `team` to the subject that person signs in
to Humagen with. A link comes first: when a link and `people` name different
people, the link wins and the server logs it. Once everyone has linked,
[retire the map](../guides/upgrading.md#reading-linked-accounts).

| Field | Default | Meaning |
|-------|---------|---------|
| `people` | none: the app answers the people who linked their Slack account in `team`, and nobody else | At most 500 Slack user ids, each mapped to a subject of 1 to 200 characters. `team` must then be a team id of at most 30 characters |
| `machine` | under `tailscale`, `slack-app:<team>`, the subject of the credential the server makes | The subject the app's own credential signs in as, the only credential that may act for linked people and `people`. Under `tailscale` it is refused, since the server knows it. Under every other sign-in it is required with `people`, and without `people` it is what lets the app answer linked people: the subject is the identity provider's to choose, so the server cannot know it. Left out with no `people`, there is no client record and no `HUMAGEN_CLIENT`, and the app answers nobody |

The record is `slack-app-<team id in lowercase>`, such as `slack-app-t0123456`,
in the workspace the document names. It holds no secret and has no connector:
Slack reaches the app over Socket Mode, never through the server, so the
record is offered no webhook and `bot_token` is not on it. A client's secrets
are `env:HUMAGEN_*` references given to its workspace, with a signing secret
beside the token, and a Socket Mode app has neither to give. So files a person
attaches in Slack are still not read: the server reads them through a client's
own connector, which this record does not have, and a message with a file is
refused as it is with no client.

The file owns three things on that record: `team`, `machine` and `people`. At
every start they are made what the file says, people added and removed, and a
change to them through the API is not kept. Everything else is an
administrator's, set through [the clients API](clients.md#api) and left alone
at a start: `default_agent`, `agents`, `home`, `enabled` and the options under
`slack`. The record starts with `agents: ["*"]` and no default agent, which is
what the app does with no client: a message that names no agent is answered by
the default where it lands (the workspace's entry agent, unless a project or a
channel sets another), and a person may name any agent they may use. The record
cannot be deleted through the API.

A file that stops mapping people, or turns the surface off, takes the machine
and the people off the record at the next start and starts the app with no
`HUMAGEN_CLIENT`. When another client already has the record's id, the server
says so in its log, leaves that client alone and starts the app acting for
nobody.

Under `oidc` or `mock` the app's credential also needs `humagen:clients:read`
once `people` is set, to read its own record; without it the app refuses to
start. The credential the server makes under `tailscale` has it. The credential
named as `machine` can raise runs as every person mapped, so treat it as their
sign-ins (see [clients](clients.md#people-a-slack-app-answers-for)).

Model names are shared across the workspaces in one process: two workspaces
may declare the same model, but not two different ones under one name.

### Projects

The workspace is the root of a tree of projects, written `~` in the
console's addresses. Each entry of `workspace.projects` is one project:

| Field | Left out | Rule |
|-------|----------|------|
| `name` | required | the identity, never changed: letters, digits, spaces, dashes and underscores, starting with a letter or digit, at most 63, unique ignoring case |
| `title` | the name | what people see: one line, at most 80 characters |
| `description` | none | at most 500 characters |
| `kind` | `team` | `company`, `team`, `account` or a name in `workspace.project_kinds`, which behaves as the kind it is `like`. A company project sits under the workspace or another company project, and there are at most 10. An account never sits under another account |
| `parent` | the workspace | another project in this file (`~` is the workspace), at most 4 levels below the workspace |
| `account` | none | `{customer, external_id, url}`, on an account project only. `url` is https |
| `instructions` | none | at most 4,000 characters, sent to every agent answering here and below |
| `agent_posts` | the console's | what an agent scheduled here posts: `publish` posts it at once, `review` holds it as a draft until an owner publishes or discards it. A project that leaves both out reviews at the workspace and in company projects, which everyone reads, and publishes in team and account projects. `workspace.agent_posts` is the workspace's own |
| `knowledge` | the console's | at most 8 knowledge sources, each named once: lower case letters, digits and dashes, starting with a letter or digit, at most 63. Runs filed here and below are grounded in them, see below |
| `skills` | the console's | at most 32 skills, each `{name, description, argument_hint, instructions}`: a name of lower case letters and digits in words joined by single dashes, starting with a letter, at most 64, once; a description on one line of at most 1,024 characters; an optional argument hint of at most 100; instructions of at most 8,000. A message posted here and below names one with `$<name>`, see below |
| `schedules` | none | agents scheduled here, see below |
| `members` | the console's | at most 100 `{who, role}`: `who` is `*` (everyone who can see the parent), `role:<name>` (the holders of a policy role) or a subject; `role` is `viewer`, `member` or `owner`. An owner owns everything below. Until reads are confined to members, the list has an entry for `*` of at least `viewer`, a company project's of at least `member`, and a project is never more open than its parent. A new project the file leaves them out of has everyone as a member (a viewer of an account) and `projects:govern` as its owner |

`workspace.members` are the workspace's own in the same way: everyone (`*`)
is at least a member of it, and `projects:govern` owns it whatever they say.
`workspace.project_kinds` are at most 16 kinds of the workspace's own, each
`{name, title, like}`: a name of lower case letters, digits and dashes that is
not a built-in kind, a title of at most 40 characters, and `like` either
`team` or `account`. Behaviors stay Humagen's; names are the workspace's. A kind
a project still has cannot be removed: a start that would fails, naming the
projects.

`workspace.instructions`, at most 4,000 characters, are sent first, then each
project's down to the one a conversation is filed in. A later one wins, and a
turn is sent at most 8,000 characters of them: the farthest are left out
first, and the turn says which.

`knowledge` names knowledge sources every run filed in the project and below
it is grounded in, besides its agent's own `sources`. A run is given its
project's, then each project's above it, `workspace.knowledge` last, nearest
first, each once, at most 16; never a sibling's or a sub-project's. They are
fixed when the run is accepted, so a change made while it works, or a restart,
does not change what it is grounded in. Sources are filled in the console,
so the file cannot check that the workspace has them: one it does not have
grounds nothing until it does. Through the API, naming one takes an owner of
the project who holds `knowledge:read`.

`skills` are named instructions a person can tell an agent to use: writing
the slash command `/<name>` in a console message (or the aliases `$<name>`
and `@skill:<name>`, which Slack and GitHub text and agents' instructions
may use, and which the console shows as `/<name>`) has every run the message starts
given the skill's instructions ahead of the turn, below the project's and the
agent's own. A message posted in a project can name its project's skills, then
each project's above it, `workspace.skills` last, nearest first, each name
once; never a sibling's or a sub-project's. A skill nobody on the way declares
refuses the message. A message a person posts in the console, as themselves
and not posted only, that names a skill and tags no agent asks the agents
whether to join, and each that joins is told to use it; one
a client posts is answered by the client's default with the skill. The skills
are fixed when a run is accepted, so a change made while it works, or a
restart, does not change what it was told. A skill's name and description are
ones a SKILL.md takes. A Slack client's command whose name is a skill's uses
that skill. Through the API, declaring one takes an owner of the project.

`workspace.mention_kinds` are at most 16 kinds of `@<kind>:<name>` besides the
built-in `sme` (experts) and `skill` (skills), each `{kind, title, resolves}`:
a kind of lower case letters, digits and dashes, starting with a letter, at
most 32, that is not `sme`, `skill` or `auto`, once; a title of at most 40
characters, as the console shows it; and `resolves`, what its items are:
`experts` (`@<kind>:<topic>` is `@sme:<topic>`), `skills` (`@<kind>:<name>` is
`$<name>`, which the console offers and shows as `/<name>`), `role` (everyone holding the policy role `<name>` is notified,
except in a private thread, where the tag is refused) or `people` (the person
whose handle is `<name>`). Left out, a workspace has the built-in kinds only.
Only the file declares them; the console completes each kind's items as a
person types.

`humagenctl config check` refuses a mistake with its path, such as
`workspace.projects[2].parent: "Feild" is not a project in this file`. A
parent must be in the same file, because one made only in the console cannot
be checked before start. A workspace has at most 500 projects, personal
projects aside, and the start checks the file again against the projects the
console made. A file that names another kind or parent for a project that
already exists changes it as the console's move would, under the same rules:
a move into its own subtree, past four levels, or that breaks a kind or
openness rule fails the start.

### Run settings

`run` on `workspace` or on a project sets what every run filed there and
below may do, and what it prefers. A person adds their own level through
`PUT /api/v1/me/context`. Each setting is one of two kinds:

| Setting | Kind | Left out everywhere | Rule |
|---------|------|---------------------|------|
| `ceilings.tools` | ceiling | narrows nothing | at most 64 tool names, as an agent's `tools` writes them (`mcp:<name>` for a provider's tools). A tool the agent grants that is not listed is taken away for the run. `[]` allows none of them. It does not take away `skill_file_read`, which a run whose skills have supporting files is always offered: it reads only those files, which the run was given ([managed library](../architecture/managed-library.md#skills-are-immutable-packages)). An administrator who wants a run to read no file at all must also keep supporting files out of the skills its runs use. An agent's `tools` may not name `skill_file_read`. It does take away the background tools every agent's turn for a person is offered (`notify`, `watch_start`, `goal_start`, `task_start`, `background_list`, `background_stop`): list them to keep them ([background work](../guides/background.md)) |
| `ceilings.models` | ceiling | narrows nothing | at most 64 `provider/model`, or `provider/*` for all of a provider's. The run's model and fallbacks outside it are dropped, and a run with none left is refused |
| `ceilings.call_depth` | ceiling | the deployment's depth | 0 to 16: how deep a run's calls to other agents may go. 0 calls none. It never deepens the deployment's own limit |
| `ceilings.tool_servers` | ceiling | none | at most 64 hosts, in lower case, a person's own tool servers may be on. Default deny: only `workspace.run` opens it, and a project or a person only narrows it |
| `ceilings.credentials` | ceiling | none | at most 64 opaque IDs of accounts people connected to their own tool servers. With primary sign-in, a run uses a connected account only when the run's own project lists its ID, or `personal_accounts` grants it. Default deny: only the run's project opens it, and the workspace, a project above it or a person only narrows it. No wildcard |
| `ceilings.egress` | ceiling | none | at most 64 hosts, in lower case, a run's sandbox may reach through the egress gate, on ports 80 and 443: an exact name, or `*.domain` for its subdomains (not the domain itself). Default deny: only `workspace.run` opens it, and a project or a person only narrows it. It takes effect only with the `egress` slot set to `gate` ([Egress](#egress)) |
| `personal_accounts` | grant, on `workspace.run` only | off | `true` lets a run filed in a person's own Personal project, acting for that person, use the accounts that person connected, as if the project listed their IDs in `ceilings.credentials`. With primary sign-in only. It grants no other person's account, nothing in a shared project, and nothing to a run that acts for someone else. A schedule the person wrote in their own Personal project acts for them on its clock, in a private session. The workspace's and the person's `ceilings.credentials` still narrow it. A project's `run` and a person's own level cannot name it ([Personal tool server grants](#personal-tool-server-grants)) |
| `preferences.model` | preference | the agent's model | `provider/model`, or `policy/<name>` for one of the workspace's model policies, used in place of the agent's own. One the ceilings do not allow is passed over |
| `preferences.compaction_tokens` | preference | never compacts | 1,024 to 2,000,000: the input size, in tokens, past which a run's history is summarized before its next model call |

A **ceiling** is held by the strictest level: the workspace, each project from
the root down to the run's, then the person. A level below can only tighten
it. A **preference** is taken from the nearest level that sets one the
ceilings allow: the person, the run's project, each project above it, the
workspace, then the default.

The settings are resolved once, when a run is admitted, together with who it
acts for (whoever posted the message that started it, in a shared thread
too), that person's tool servers on the allowed hosts and their memory
volume. The result is pinned to the run with a digest, as its agent's
definition is: a retry or a replay sees exactly what the first attempt saw,
and a change made while the run works reaches only the runs after it. A run
another agent calls inherits its caller's context and can only narrow it.
A run acting for a person may call only agents that person may read.

A person's own tool servers are kept as an https address and a credential
reference, never a secret, and the reference must be under the person's own
start (System `person_refs`). They are pinned to the run but not yet
connected: they wait for the sandbox's connector compartment
([RFC 0004](../rfcs/0004-isolated-runs-and-person-context.md)).

### Channels and experts

Every project, the workspace included, has a `general` channel, and at most
20 channels in all. `channels` on `workspace` or on a project declares more,
or declares `general` to set its purpose:

| Field | Left out | Rule |
|-------|----------|------|
| `name` | required | lower case letters, digits and dashes, starting with a letter or digit, at most 40, once per project, never changed |
| `title` | the name | one line, at most 80 characters |
| `purpose` | none | one line, at most 200 characters, sent to every agent answering in the channel |
| `default` | none | no longer read: the workspace default answers a message that tags no agent. A file that sets it still starts, with a load note |
| `slack` | unbound | `{client, channel}`: a Slack client's id and a Slack channel's (`C...` or `G...`, never a direct message) whose threads are shared threads here. One Slack channel is bound once in the file. The client need not exist yet: until it does the binding binds nothing. The app's bot must already be in the channel |
| `members` | the project's readers | a list that restricts the channel, and every thread, run, file and notification in it, to the project's readers who match one entry: a subject, or `role:<name>` for its holders (a machine matches only its own subject). At most 100, none blank, `*` or twice. `[]` closes it to everyone but `projects:govern`; `null` is refused. Not on `general`, not with `slack`, and not on a channel that is a client's home or holds threads from Slack or GitHub. The file owns a list it declares; removing the field restores the project's audience, and a file that never declared it keeps what the console set |

`experts` names who answers for some topics, here and below: at most 50, each
`{who, topics}`, where `who` is a person's subject or `role:<name>` and
`topics` are 1 to 8 of lower case letters, digits and dashes. For a topic, the
nearest project that names someone answers, then the projects above it.
Tagging `@sme:<topic>` in a thread notifies them, and an agent's question
asked of `sme:<topic>` is addressed to them.

### Tools that act as you

An MCP tool is reached with one of two credentials, as its
`credential_scope` says:

| `credential_scope` | Reached with | When there is none |
|---|---|---|
| `shared` (the default) | its `credential`, the same for every run | nobody's run gets its tools |
| `person` | the credential of the person the run acts for, which each person connects for themselves in the console (Your connections) or with `PUT /api/v1/me/credentials/{tool}` | that person's run gets no tools from it, and the agent is told they have not connected one |

A person-scoped tool names no `credential`, and one that does is refused: a
person with no credential of their own is never given a shared one. Its
server is not reached at start, since there is no credential to reach it
with, so each tool in `accept` carries its `description` and `input_schema`
as the server offers them, and is accepted in that form when its
`schema_hash` is the hash of that schema (`humagenctl config check` prints the
hash it computed when they differ). A stdio one needs `credential_as`.

A run that acts for someone, of an agent granted a person-scoped tool, asks
that person alone what it, or a run it calls, asks with `ask_person`, even
of the project's experts (`asked_of: sme:<topic>`), and takes an edit or a
note on an approval only from them, so nobody else's answer reaches their
tools. An agent's `answerers` still apply, and a called agent's own decide
who answers what it asks: when they leave that person out, nobody may
answer, and the run waits until the question expires or is stopped. Leave
`answerers` unset on an agent granted such a tool and on every agent it may
call, directly or through another, or name everyone who uses it.

That covers what a run is answered. A later turn is sent the conversation
so far, whoever asked or answered its earlier turns, and the transcript
does not say who: an earlier turn's answer drawn from someone else's reply
reads as the agent's own. Read a conversation before continuing it with an
agent granted such a tool, or start a new one
([security](../architecture/security.md#the-inbox)).

Who a run acts for is decided when it is accepted, never by anything said in
it:

| The run | Acts for |
|---|---|
| asked in the console, or through the API with a person's sign-in | that person |
| asked by the Slack app built on the API for a Slack person its client maps (`act_as`) | the mapped person, never the app. A message the app posts for them into the Humagen thread their Slack thread is (with its `surface`) is theirs, and so is every run it starts |
| asked about with that app's message shortcut, on someone else's message | nobody: the app asks as itself, since those words are the whole request. Under a dev sign-in, where the app's own credential is the person `dev`, asking as itself acts for `dev`. In a channel bound to a project the app refuses it, since only a person's own words are posted there |
| raised by a Slack client's own connector | the one person the team's Slack clients map that Slack user to; none, or two different people, is nobody. It is started only if that person may start it where it is filed: the policy grants their subject `runs:write` and they are a member of the project. On Slack nothing is started for nobody, in any channel ([who can start and stop a run](slack.md#who-can-start-and-stop-a-run-on-the-webhook-connector)) |
| started by a message in a shared thread (a tagged agent, an agent that joined, or the thread's default) | the person who posted it, never another participant, though it is sent what the others said in the room ahead of the poster's words; its retry is the poster's alone, from their inbox or the failure's callout in the conversation |
| Run Now on a schedule | whoever pressed it, when they wrote what it runs (whoever last changed its text, or its creator while nobody has, unless someone else has since chosen its agent or its project, whose instructions and notes go ahead of the text); anyone else's press acts for nobody. When the answer may hold what their own credentials reached, `deliver` does not post it in the project, hold it for the owners or send it to someone else who created the schedule: it goes to them alone, saying why |
| Retry on a failed turn in the inbox or on its callout in a console conversation, and Retry or Resume in the Slack app | whoever the turn acted for. A turn that acted for a person is retried only by that person, as themselves, and anyone else, an operator included, is refused, except a turn the Slack app asked as itself, which it asks again the same way, by the person who asked or an operator: under a dev sign-in, one that acted for `dev`. A turn that acted for nobody is retried for nobody: in the inbox and its conversation by anyone who may start runs, in the Slack app by the person who asked or an operator |
| Regenerate in a console conversation | the person pressing it, as anything they send there, so it is offered only on a turn that acted for them |
| a schedule on its own clock, filed in its author's own Personal project, with `workspace.run.personal_accounts` on and primary sign-in | the person who wrote what it runs, when they also created it and can still sign in with `schedules:write`, unless the platform file declares it or an assignment owns it. Nobody else may change a Personal project's schedules. Each run is a private session that person alone reads ([Personal tool server grants](#personal-tool-server-grants)) |
| asked by a machine as itself, any other schedule on its own clock, an eval, housekeeping, or another agent's call | nobody |
| raised by GitHub | nobody: no client maps GitHub logins to people yet |

A person connects a credential in one of two ways:

- **A reference** (`env:`, `keychain:`, `op://`), which must be the
  person's own under one of the starts the operator lists for the workspace
  in `person_refs`. Only the reference is stored. The server reads it when a
  run uses it, with its own access: its environment, its keychain, the
  1Password account it signed in to. So every start names the person whose
  references it holds with `{subject}`, their sign-in subject, and a person
  may give only a reference under a start with their own subject in it:
  under `op://People/{subject}/`, Ana (subject `ana`) may give
  `op://People/ana/issues` and nobody else may. `{subject}` comes once,
  after a place of the operator's own, and is followed by `/` (by `_` in an
  `env:` start, `env:HUMAGEN_PERSON_{subject}_`, and in a `keychain:` start it
  is in the service, `keychain:humagen-people-{subject}/`). No two starts may
  share a place, within a workspace or across two, so give each workspace
  its own. A subject is written as it is, except in an `env:` start, which
  writes it in capitals (`ana` gives `env:HUMAGEN_PERSON_ANA_ISSUES`). A
  subject with a character a reference cannot hold there (an `env:` start
  takes lowercase letters and digits; the others take letters, digits, `.`,
  `_`, `@` and `-`) can give no reference under it, only a value. Keep
  each person's items under their exact subject, in a place that holds
  nothing else, and in a store that tells names apart by case. An `env:`
  start names a `HUMAGEN_` variable, never a sign-in secret. A workspace with no
  entry may reference nothing.
- **A value**, only when the Platform document sets
  `workspace.person_credentials.values: true`. The value is stored, in the
  same secrets store client secrets are kept in: never returned and never
  logged, and with `stores: {kind: postgres}` kept in the database as
  written. Guard the database as you would the credentials, or keep values
  off and use references.

Both are checked again on every run, so a value is not used once values are
turned off, and a reference is not used once it is no longer the person's
own under a listed start.

Memory is files ([RFC 0004](../rfcs/0004-isolated-runs-and-person-context.md#memory)):
an agent's notes, a project's and a person's own are each a versioned tree,
whose files an agent with the `memory_search` tool can search. Nothing in the
spec configures it beyond `blobs`.

What a person's tools found is not remembered. Memory is shared: an agent's
notes are sent to every run of that agent, and a project's to every run in
it and below it, whoever the run acts for. So the memory agent is not asked
about a turn whose conversation, up to and including it, has a turn that
acted for a person and was answered by an agent granted a person-scoped
tool, whichever agent answers the turn and whether or not approval is on.

### Schedules

A project's `schedules` run an agent on a cron, filed in the project, so
each run is counted under every limit on its chain and is sent the
project's instructions and notes:

| Field | Left out | Rule |
|-------|----------|------|
| `name` | required | letters, digits, dashes and underscores, at most 63, unique across the deployment: every run it raises carries it |
| `cron` | required | a 5-field cron expression, in UTC |
| `agent` | required | an agent in the file or one of the platform's own, available in the project |
| `text` | required | what the agent is asked, at most 8,000 characters. Each firing is a `cron.tick.v1` event carrying it, on the channel `cron://<workspace>/<name>` |
| `description` | none | what it is for, at most 500 characters; the agent is not shown it |
| `deliver` | the run | `project` posts each answer in the project as an announcement from the agent, its first line the subject, or as a draft for the project's owners under `agent_posts: review`. An answer of NONE posts nothing. A file has nobody to send an answer to, so `inbox` is refused |

A recap is such a schedule: `humagen-analyst`, a Monday morning, "What changed in
Field this week?", `deliver: project`. A file may name the store's agents
without declaring them; a schedule of one the workspace has not installed is
refused when it fires, with an alert saying which package to install (Core for
`humagen-analyst`). Its `project_changes` tool reads only
the project and the projects below it.

The console makes two such schedules with one press, from presets the
server writes (`presets` on `GET /api/v1/schedules`), each sent as it is to
`POST /api/v1/schedules`. Neither is made unless a person presses for it, and
each is left out once made:

| Preset | Offered | What it is |
| --- | --- | --- |
| Weekly Update (`weekly_update`) | On a project's list (`?project=<name>`), to a person who may file a schedule there. Never the workspace itself or a Personal project. | The entry agent, Mondays at a minute past 08:00, asked for the project's update from `project_changes`: a headline, what changed, what is open and what needs a decision, or NONE when nothing changed. `deliver: project` with `agent_posts: review`, so each post waits as a draft for the project's owners, whatever the project's own `agent_posts` says. |
| Weekly Brief (`weekly_brief`) | On the workspace's list, to a person who may write schedules. | The entry agent, Mondays at a minute past 08:00, asked for a brief of the workspace's week from `runs_summary` and `list_alerts`, or NONE when nothing ran and no alert is open. `deliver: inbox`, so it lands in its creator's Updates alone. |

Each is read in its creator's saved zone, and its name ends in 8 hex digits
from its workspace and its project or person, as a schedule's name is
unique across workspaces. `agent_posts: review` on a schedule made through
the API holds its project posts the same way; an edit that leaves it out
keeps it while the schedule posts to its project.

### Release notes

`workspace.release_notes: true` (off by default) posts what the release of
Humagen this process runs brings in the workspace's own inbox, as an
announcement from humagen: "What's new in Humagen 0.16.0", then the release's
breaking changes and its features, its Breaking and Features groups in the
changelog the binary carries (`CHANGELOG.md`), and the link to the full
changelog. The release tool files every breaking change under Breaking, a
breaking feature included, so a breaking change of any type is posted.
Fixes are not posted. It reaches everyone who reads the workspace, shows in
What's new and in the workspace's inbox like any announcement there, and
each reader hides it for themselves.

Each release is posted once, at the start that first runs it: a restart, a
later process on the same database, a withdrawal, or retention dropping it
never posts it again.
With memory stores every start is a new inbox, so it is posted at each
start. A release of fixes alone posts nothing, and so does a build that is
not a release: `dev`, a local build or a pseudo-version. The release is the
version a release build stamps (`-ldflags "-X main.version=v0.16.0"`, as the
Dockerfile does), else the version Go records for Humagen's module
(`go install github.com/urmzd/humagen/cmd/humagenctl@latest`, or a program that
imports Humagen at that version). It counts against the workspace's 20
announcements a day; a start past them posts it at the next start. The
Slack app connects after the start and catches up when it does, so it posts
them in a channel bound to the workspace's general, once it was bound
before that start, where a reply under
them starts a thread seeded with them, from Humagen ([Slack](slack.md)).

### Inbox retention

`workspace.inbox_retention` is how long the workspace's inbox keeps what was
settled for everyone: a message resolved, dismissed or withdrawn. It is whole
days, such as `90d`, or a duration, such as `2160h`; left out, it is 90
days, and it is at least `7d` and at most 100 years (`humagenctl config check`
refuses less or more). At start and every hour after, Humagen drops each
message settled longer ago than that, with everything recorded about it:
its outcomes, who read or hid it, and where a client posted it. What is open or snoozed is never dropped, nor a
question a run still waits on, and an announcement stays while it is open
for anyone, however many readers hid their own copy. Message ids are never
issued again, and release notes dropped this way are not posted again.

The badge and `Count.updates` use counters maintained as inbox changes
apply and rebuilt on replay. Open messages share buckets by kind,
addressing and source. Each reader's read and hidden marks reduce those
counts. The same read rule checks each bucket, so counts reveal only what
the reader may see. Snoozes whose time has passed are added separately;
messages snoozed for everyone are grouped as buckets are, and the read rule
checks each group once.
Settled messages are never scanned to answer a count.

Once a withdrawn announcement is dropped, a reply under its Slack post
starts a thread as any other in the channel, and a thread started from it
no longer shows it. The log lines each inbox decision writes
(`platform: inbox`) are the operator's, and retention does not touch them.

### Session and run retention

`workspace.retention` says when the workspace's history goes. It is off
unless it is written out: left out, every session and every run is kept, as
before this setting. Deleting people's sessions is the workspace admin's
choice, so no part of it has a default that removes anything.

```text
workspace:
  retention:
    sessions: {after: 365d, action: archive}   # or delete
    runs: 400d
```

`sessions` puts away each session nobody touched for `after`: no message, no
change to it, and no run in it, for that long, and no run in flight. `after`
is whole days or a duration, at least `30d`. `action` has no default:

| `action` | What becomes of the session |
| --- | --- |
| `archive` | It leaves every list and joins the deletion queue, where an admin approves or rejects deleting it, as when a person archives it ([conversation archive](../architecture/overview.md#status)). Nothing is deleted until an admin approves. |
| `delete` | Its messages, notes and scratchpads are removed at once, as an approved deletion removes them. Its record stays, so it never shows again, and still counts toward `workspace.limits.sessions`. |

`runs` removes a session's runs from the run index once its last run is that
old, at least `30d`: each run's record, its place in its call tree, and the
session's summary. Its people's messages stay. Its agents' answers, which are
runs, the run details, and the statistics and spend counted from those runs
leave with them. Set `runs` no shorter than `sessions.after` so a session is
put away before its answers leave.

At start and every hour after, the leader reads each workspace's sessions
from the longest unchanged, 200 at a time, and changes at most 200 sessions a
pass for each part; the next pass goes on from there. Each session it changes
gets an audit record first, by `system:retention`, with the rule and the
action (`archive`, `delete` or `forget_runs` on the resource `session`). When
the record cannot be written, the session is not changed.

### Alert triage

Every alert is labelled as it opens: a probable cause, a suggested
severity (`info`, `warning` or `critical`), one next step and at most five
recent alerts that look related (`triage` on the alert in the API). It is a
suggestion. Writing it changes nothing else on the alert, and nothing
resolves, snoozes or reopens an alert but a person.

By default the rules label it, a pure function of the alert, the error of
the run that raised it and the alerts of the last 7 days: the same on every
process, with no model and no cost. A run error names its likely cause (a
time limit, a provider's rate limit, a refused credential, a spend limit, a
tool). Three related alerts in the alert's own conversation (or session, or
project when it has neither) raise a warning to critical and are counted in
the cause; related alerts elsewhere are listed only to readers who may read
them.

`workspace.triage_agent` names an agent that is asked as well. Left out, the
console decides (Settings, Workspace, Triage agent); empty, the rules label
alerts alone. Labelling runs off the path that raised the alert, one batch
at a time per workspace.

- **Limits.** Each ask is a housekeeping run of its own, but unlike the
  other housekeeping it is admitted under the workspace's spend, token and
  run limits, and stopped at them, like any run, and the housekeeping
  ceiling does not hold it. A refused ask leaves the rules' suggestion, with
  a note.
- **Rate.** A workspace asks at most 10 times at once, then once every 30
  seconds, on each server. Alerts raised together by one rule about one
  agent ask once. The others keep the rules' suggestion, with a note.
- **What it reads.** The alert, the run's error, the checks and tools that
  failed, and the related alerts in the alert's own place, by what raised
  them, all fenced as data. It is never sent the run's question or answer,
  nor a related alert's words.
- **What it can do.** None of its agent's tools, calls or sources: it only
  answers. The runtime's two session read verbs reach only the triage run's
  own session. The run acts for nobody, so the alert tools refuse it, and an
  alert tool's answer carries no triage.
- **Its answer.** One JSON object (`cause`, `severity`, `next_step`,
  `related`), which replaces the rules' suggestion. It names only related
  alerts it was shown. While it works the rules' suggestion shows, marked
  pending; an answer that fails or cannot be read leaves the rules'
  suggestion with a note.

An alert raised by a housekeeping run, the triage agent's own failure among
them, is labelled by the rules alone. An agent that lives in a project is
asked only about alerts there and below. A server that stops while alerts
wait to be labelled leaves them unlabelled. A suggestion is never labelled.

### Suggestions

Workspace maintenance tells the person who can act what could be better, as
a suggestion: a Low alert of kind `suggestion` in Alerts, with no session. It
calls no model and changes nothing itself. Its action opens the page that
does the job, and that page's own control and permission act there.

`workspace.suggestions: {enabled: true, off: []}` is the default.
`enabled: false` turns every kind off, and `off` names the kinds that are not
raised. Left out, the setting is the console's (`suggestions` in
`PUT /api/v1/settings`, kept when a write leaves it out). A kind that does not
exist fails `humagenctl config check` and the start, and a settings write that
names one is 400. A pass resolves the open suggestions of a kind turned off.

| Kind | Raised when | For | Opens | Done when |
| --- | --- | --- | --- | --- |
| `agent.flagged` | Answers rated down with a reason wait on Agent > Evals, or answers on the agent's current revision failed their online checks in the last 7 days. | The agent's manager in Agent controls, when they may approve agent changes and see the agent. Else `role:admin`. | `/agents/<name>/evals` | No rated-down answer waits, and no answer on the current revision failed its checks in 7 days. |
| `agent.unused` | An agent the workspace made 30 days ago or more has not run in 30 days. | As `agent.flagged`. | `/agents/<name>` | It runs, or it is retired. |
| `agent.no_manager` | An agent the workspace made, or a Store agent, ran 5 times in 30 days with no manager, while 2 or more people may change agents. | `role:admin`. | `/agents/<name>/control` | A manager is set. |
| `project.weekly_update` | A project had 5 sessions from 2 people in the last 14 days, and no schedule is filed in it. Only sessions a person asked for in the project itself count, none in a private conversation or a restricted channel. Never the workspace itself or a Personal project. | The owners the nearest project on its chain names, who may read alerts and write schedules. Else `role:admin`. | `/projects/<name>?sheet=scheduled`, the project's Scheduled sheet | A schedule is filed in the project, or it goes quiet. |
| `skill.proposed` | An owner of a project proposed one of its published skills to the workspace (RFC 0020). Its body counts the skill's uses when it was proposed, and the project words a reviewer must allow. | The owners the root project names who may read alerts and write the workspace library. Else `role:admin`. | `/library/skills?scope=workspace&proposal=<id>`, the proposal on the Skills page | The proposal is approved or declined. |

- **Who sees it.** Only the people in its `who`. Nobody else finds it in
  `GET /api/v1/alerts`, with `mine` or without, and `PATCH /api/v1/alerts/{id}`
  and `POST /api/v1/alerts/{id}/ack` answer them 404. It never counts in
  `GET /api/v1/alerts/count`, sends no notification and makes no inbox message.
- **What it says.** The agent's shown name and counts, such as "Humagen
  Writer: 2 flagged answers", with counts by reason in its body, such as
  "Incomplete 1, Wrong 1". It never quotes a message. A count holds only the
  runs its reader may read in their own right; a count for `role:admin` holds
  none in a private conversation or a members-only project. A weekly update
  names the project's title, "Field has no weekly update", and counts its
  sessions and people, "5 sessions from 2 people in 14 days".
- **Caps.** At most 3 open for each person or role, and 20 in a workspace,
  ranked by how many answers each counts, then by age. Another waits until
  one closes.
- **Dismissal and expiry.** Resolving a suggestion dismisses it: its key
  stays quiet, and an `agent.flagged` key returns only for a rating or a
  failed check newer than the dismissal. A key of another kind returns only
  once its dismissal is dropped. Opening it again forgets the
  dismissal. A suggestion open for 28 days is resolved, and its key stays
  quiet as for a dismissal. A workspace keeps at most 500 dismissals, each
  for 90 days.
- **When it runs.** After a rating with a reason, an online check that
  fails, and an accepted or dismissed rated-down answer, for that agent, in
  the background, so a failed pass never fails the write that started it.
  On the leader every 15 minutes for at most 200 agents, reading at most 50
  rated-down answers and 200 check results for each, and once the runs of
  the last 30 days, at most 5,000 of them. Where those runs do not reach 30
  days back, `agent.unused` and `agent.no_manager` leave an agent as it is.
  Setting an agent's manager starts a pass for that agent. The same read
  counts each project's sessions of the last 14 days, at most 200 a
  project, for at most 200 projects; where it does not reach 14 days back,
  `project.weekly_update` leaves a project that does not look busy as it
  is. Filing a schedule in a project starts a pass for that project.
  Proposing a skill, and approving or declining a proposal, starts a pass
  for that proposal.
- **A policy with no admin role.** A suggestion that would be for
  `role:admin` is not raised, and the server logs it once.

### Workspace alerts

Broken machinery is not a suggestion. Workspace maintenance raises a Normal
alert of kind `workspace` for it, on the leader every 15 minutes. It sits
in its recipient's alert session, counts in `GET /api/v1/alerts/count`, and
resolves itself once its cause is gone. There is no cap.

| Cause | For | Opens | Resolves when |
| --- | --- | --- | --- |
| A schedule's last 3 ended runs failed. | Whoever wrote what it runs, when they may read alerts and its agent. Else `role:admin`. | `/schedules/<name>` | A run of it ends without failing, or it is paused or deleted. |
| A housekeeping job's last 3 runs failed, the latest in the last 7 days. | `role:admin` | `/settings/workspace` | It answers again, or nobody is assigned the job. |
| The day's housekeeping ceiling held a job, or the day's tally could not be read. Raised as the first job is held, once each time the ceiling holds the day; while the tally cannot be written, once in each server process. | `role:admin` | `/settings/workspace` | The UTC day ends, or the ceiling changes and the day is under it. |
| Automatic review paused on a pull request in the last 7 days. | `role:admin` | The repository's settings | Review resumes on every paused pull request, or a week passes. |
| Automatic review is on while the agent that reviews is a Store agent the workspace has not installed. | `role:admin` | `/agent-store/<package>` | The agent is installed, or automatic review is off. |

One a person resolves while its cause stays returns after a day. A pass reads
at most 200 pull requests of each GitHub app.

### Housekeeping

Housekeeping is the model work the platform does on its own around
conversations: naming each session, and, for the jobs an admin assigns an
agent, memory and conversation notes, history summaries, the approval
agent's decisions in Auto sessions, and alert triage. Every housekeeping run
only answers: it gets none of its agent's tools, calls or tool servers.

`workspace.housekeeping: {daily_runs: 2000, daily_spend_micros: 5000000}` is
the default: at most 2,000 runs and $5 a UTC day across naming, notes,
summaries and approval decisions. A field left out takes its default, and
zero starts or spends nothing. A value below zero fails `humagenctl config
check` and the start. Left out, the ceiling is the default again at the
next start. A settings write from the console leaves it as it is, and
`GET /api/v1/settings` shows it as `housekeeping`.

The workspace's spend and token limits hold housekeeping too. At a limit or
at the ceiling, each job does without its model:

| Job | At the ceiling |
| --- | --- |
| Session naming | The session keeps its first-message title. |
| Memory and conversation notes | No note is written. |
| History summaries | History keeps only its extract. |
| Approval decisions | The question waits for a person. |
| Alert triage | Admitted under the limits like any run, not held by the ceiling: the rules' suggestion stands at a limit. |

The first job the ceiling holds in a UTC day raises one workspace alert to
`role:admin`: what stopped, that Auto approvals wait for a person, and that
`workspace.housekeeping` raises the ceiling. It resolves as the day ends, or
at the next maintenance pass once the day is no longer at the ceiling: the
ceiling was raised and the server restarted, or a tally that could not be
read reads again under it. The day's tally then forgets the hold, so a job
held later that day raises it again, once. A start given back below the
ceiling the day was held under (a run let through that then could not start)
does not resolve it, since the next job takes that place again. While the tally cannot be
written, each server process keeps the hold itself and raises the alert once
(one alert stays open however many raise it), and the pass writes the hold
to the tally once it can. A spend or token limit that holds housekeeping raises no workspace alert, as
the limit's own budget alerts tell it.

Each naming call is counted in the usage ledger toward the workspace, the
session's project and its agent, priced as a turn's calls are.
`GET /api/v1/usage` reports `housekeeping`: the ceiling, today's runs and spend,
and each job's last 7 days, `naming` ("Session naming") first.

### Workspace limits

Keep `project_sessions` at or below `sessions`. Deleted session records still count toward both limits.

Deploy reader support on every server and worker before increasing a limit.
Keep that release as the oldest rollback target. Older binaries can reject
records above their original limits, even after you remove the setting.
Before rolling back further, verify all counts against the older limits.
Lowering admission limits does not delete existing records.

`workspace.limits` is how much one workspace holds. Each limit left out is
its default, which is what a workspace held before the limit was a setting.
A limit is raised, never lowered: a value below its default, or above
1,000,000, fails `humagenctl config check` and the start. So does
`background_tasks_per_person` above `background_tasks`.

```text
workspace:
  limits: {people: 20000, waiting: 500, projects: 2000, alerts: 5000, sessions: 50000, project_sessions: 10000}
```

| Limit | Default | What it bounds | What raising it costs |
| --- | --- | --- | --- |
| `sessions` | 10,000 | Sessions the workspace keeps a record of, a deleted session's record included. A new session past it is refused (429). | The session lists that are not paged from an index yet (the deletion queue, search, the project rollup and some admin views) read every record, up to this many. |
| `project_sessions` | 2,000 | Sessions one project keeps a record of, the root's included. A session started in, or moved into, a project at its limit is refused (429). | None past `sessions`. |
| `people` | 5,000 | People the directory records. Each person's personal project counts toward this, not toward `projects`. | A directory search reads up to this many people for each search. The project tree holds one personal project per person. |
| `waiting` | 50 | People kept waiting: signed in with no role. | Each new person waiting, and each read of the list, reads every one kept. |
| `projects` | 500 | Projects, personal projects aside. | The project tree is read whole after every change to it, in every server process. |
| `project_members` | 100 | Entries one project lists in its members. | Each change to the project writes them all. |
| `channel_members` | 100 | Entries one restricted channel lists. | Each change to the channel writes them all. |
| `project_agents` | 2,000 | Agents that live in projects. | They are part of the project tree, read whole after every change. |
| `corpora` | 200 | Corpora. | Listing corpora reads every one. |
| `knowledge_sources` | 200 | Knowledge sources. | Adding a source, and each refresh pass, read every one. |
| `alerts` | 1,000 | Alerts kept. At the limit the oldest resolved alert makes room; a new alert is refused only when every alert kept is unresolved. | The alert list, the session list and each person's notifications read every alert kept. |
| `background_tasks` | 500 | Background tasks running at once. | Starting a task, and each pass of the background loop, read every running task. |
| `background_tasks_per_person` | 20 | Background tasks one person runs at once. | None past `background_tasks`. |

Most of these limits exist to bound a read that holds everything the store
keeps for the workspace, in one request. Raising one makes each such
request read more: give the server and the database more room first, and
raise the limit in steps.

A new person waiting is always listed. With `waiting` people already kept,
the person who signed in longest ago leaves the list: first someone not seen
in 30 days, who is no longer listed anyway. When the person who leaves was
seen in the last 30 days, the server logs a warning that names the
workspace and the limit. The newest person is the one an admin is most
likely about to grant a role, so refusing them would hide the person being
let in. Whoever left is listed again the next time they sign in.
`GET /api/v1/people?view=waiting` pages the list, 50 at a time, newest
first, with `total`, how many wait in all.

## Which level a knob lives at

| Concern | Level | Why |
|---------|-------|-----|
| Listen address, public URL | System | belongs to the host |
| Sign-in and the identity provider | System | one per process |
| Stores, bus, files | System | where state lives is the operator's choice |
| Concurrency, depth and fan-out | System | protects the process |
| Where a run's tools execute (`sandbox`) | System | the isolation boundary is the host's |
| A conversation's readers, run rate and runs per person (`rooms`) | System | protects the process |
| Workspaces one pass of workspace maintenance maintains at once (`maintenance.workers`) | System | protects the process and the database |
| How many records each workspace's audit logs keep (`audit`) | System | protects the database |
| Variables a workspace may reference | System | the environment is the process's |
| Where people may keep their own tool credentials (`person_refs`) | System | a reference is read with the process's own access |
| Whether people may store a tool credential's value (`workspace.person_credentials`) | Platform | it is the workspace's people's data |
| Release notes in the workspace's inbox (`workspace.release_notes`) | Platform | it is the workspace's people's news |
| How long the inbox keeps what was settled (`workspace.inbox_retention`) | Platform | it is the workspace's people's record |
| Suggestions to the people who can act (`workspace.suggestions`) | Platform | they are about the workspace's own agents |
| A daily ceiling on housekeeping (`workspace.housekeeping`) | Platform | it is the workspace's own spend |
| How much a workspace holds (`workspace.limits`) | Platform | it is the workspace's own size |
| When sessions and their runs go (`workspace.retention`) | Platform | it is the workspace's people's record |
| How long the run ledger keeps a run that ended (`execution.ledger_retention`) | System | the ledger is the deployment's, shared by every workspace |
| Names people see | both | the deployment's, then each workspace's |
| Branding: name, logo, palette and fonts | both | the deployment's, then each workspace's |
| Branding: icons and the installable app | System | served before anyone signs in |
| Models and model policies | Platform | what the workspace's agents run on |
| MCP tools and pinned schemas | Platform | what its agents may touch |
| Agents | Platform | the workspace's own |
| Slack and GitHub | Platform | its identity on a surface |
| History | Platform | how it behaves |
| Project tree, kinds, instructions, channels, experts, knowledge sources, skills, mention kinds and which agents are available where | Platform | the workspace's own |
| Spend and run limits | Platform, in the console | versioned, scoped policies (`pkg/policy`) |
| Ceilings and preferences of every run (`workspace.run`, a project's `run`) | Platform, then each person | the strictest ceiling and the nearest preference win |

## Deploying it

`humagenctl deploy` takes the same documents anywhere, so nobody writes compose files
or Helm values by hand:

| `deploy.kind` | What `humagenctl deploy` does |
|---------------|-------------------------|
| `local` (the default) | `humagenctl start` on this machine |
| `compose` | writes a Docker Compose project (Humagen, and Postgres when asked) and brings it up. Sign-in that only answers on loopback runs on the host's network, so it stays on this machine |
| `kubernetes` | installs the Helm chart Humagen carries, with the spec as its values, into the cluster the block names |

`humagenctl deploy -o DIR` writes the project or the chart and values and stops, for
review or for GitOps (the Flux example in `deploy/flux` applies the same
chart). A secret never lands in a written file: an `env:` reference is passed
from the deploying shell's environment, and a `keychain:` or `op://` one is
read on this machine and handed to the target as a variable the written spec
references. The `kubernetes` block's `values` are merged over the chart
values Humagen derives, but may not set `system` or `platforms`: those are the
spec's documents, whose references `humagenctl deploy` carries and checks, so set
them there.

That is for the spec's own references. A person's reference
([Tools that act as you](#tools-that-act-as-you)) is read where Humagen runs,
when a run uses it, so there is nothing to read or pass when deploying:

- A `keychain:` or `op://` start in `person_refs` names this machine's
  keychain or the 1Password account it signed in to, which a container cannot
  reach. `humagenctl deploy` refuses one for `compose` and `kubernetes`, naming the
  entry. For those targets list an `env:` start instead, let people store
  their credential with Humagen (`workspace.person_credentials.values: true`), or
  deploy `local`.
- An `env:` start names one variable per person and tool
  (`env:HUMAGEN_PERSON_{subject}_` holds Ana's `HUMAGEN_PERSON_ANA_ISSUES`), which
  nobody knows when deploying, so `humagenctl deploy` does not pass them, and says
  so in what it prints and in the file it writes. Set each in the target:
  for `compose` in the Humagen service's environment, for example in a
  `compose.override.yaml` beside the `compose.yaml` it writes, and for
  `kubernetes` in the pod's, for example as `extraEnv` in the block's
  `values`, from a Secret of your own.

## Extending it

| Slot | Built in | A registered kind returns |
|------|----------|---------------------------|
| `system.blobs` | disk, memory, s3, gcs | a `blob.Store` |
| `system.bus` | memory, postgres | a `bus.Bus` |
| `system.knowledge.embedder` | none, hashing, openai, vertex | a `knowledge.Embedder` |
| `system.sandbox` | docker, local, unisolated | an `isolation.Leaser` |
| `system.speech` | none, groq, openai | a `speech.Transcriber` |
| `system.realtime` | none, openai | a `realtime.Provider` |
| `system.extensions[]` | none | something with `Run(ctx) error`, run beside the server |
| `platform.models[]` | anthropic, openai, google, groq | a `native.ProviderFunc` |
| `platform.tools[]` | mcp | a `runtime.Catalog` |
| `platform.connectors[]` | bigquery, snowflake, gcs, s3 | a `catalog.Crawler`, a `catalog.Querier`, or both |

`humagen.WithKind(slot, name, factory)` registers one, and the `humagen` package
has a constant for each slot (`humagen.Embedder`, `humagen.Connectors` and the
rest). The factory is given its block as JSON and decodes it strictly itself,
so its fields get the same unknown-field errors as the built-ins'. Sign-in,
stores, egress and deploy are built in only
([RFC 0015](../rfcs/0015-distributions.md) says why, and what changes).

Every option of the `humagen` package takes types a program in another module
can name: `toolprovider.Provider`, `toolprovider.Tool` and `toolprovider.Store`
from `github.com/urmzd/humagen/pkg/toolprovider`, `secret.Resolver` from
`pkg/secret`, and `humagen.Peer` for a connector. `TestPublicFaceNamesNoInternalType`
fails when an option names a type under `internal/`.

`humagen.WithRuntime(rt)` runs every turn on your own `turn.Runtime`
(`github.com/urmzd/humagen-sdk/orchestration/turn`) in place of the native SDK
turn. It is handed the pinned definition and the triggering event and streams
back catalog event bodies. It runs inside the same sandbox and on
the same durable runs; it brings its own models and tools, so the spec's
`models` and `WithModelProvider` do not reach it.

### Humagen SDK packages

Humagen uses the SDK `orchestration` packages for durable turns, events and connectors. Its execution layers are the SDK `durable` and `sandbox` packages. Use `humagen.WithRuntime` to supply a turn runtime.

## Managed source records

Managed source configuration is durable API state, documented in [sources](../architecture/sources.md)
and `KnowledgeSourceConfig` in the OpenAPI contract. `mode` selects indexed, live
or hybrid behavior. `provider` selects a registered `knowledge.Provider`, with
Drive and Notion built in. `origin` is the selected resource ID. `project` is
explicit for external sources, with `~` selecting the workspace. The connecting
owner is the authenticated person. `stop_after_seconds` defaults to 86400 and
accepts 60 through 2592000. No source record contains a credential. Personal
references follow the existing deployment `credentials.refs` allowlist.

### Storage collection credentials

GCS and S3 sources use the existing indexed source lifecycle. Set `provider`
to `gcs` with an origin such as `gs://reports/monthly/`, or to `s3` with
`s3://reports/monthly/`. Connect a credential reference as the current reader.
Collection never uses a machine credential, and catalog publication never
grants access to object text. The reader's S3 credential may also include `region` for buckets outside
`us-east-1`. The reader's credential uses the same JSON
format documented above. Only UTF-8 `.txt`, `.md`, `.csv`, and `.json` objects
are collected. A prefix exceeding 200 objects or 8 MiB, an unsupported file,
or any failed read refuses the whole snapshot. Narrow the prefix to collect
only the intended text files. Catalog crawls list at most 5000 objects and
never download their text.

Snowflake uses the SQL API and one explicitly named role with USAGE and
SELECT grants only. Queries require a single SELECT, are wrapped with a row
limit, and carry a server-side timeout. Result text is capped at 256 KiB.
A catalog crawl that exceeds its row, column, or response limits publishes
nothing. Configure a restricted read warehouse and resource monitor to bound
warehouse credits; Snowflake does not offer BigQuery's bytes-billed cap.

### Personal tool server grants

An agent opts into the requesting person's own servers with
`tools.registry: [person_tools]`. This grants no hosts: the resolved
`run.ceilings.tool_servers` must allow each server's host. The person adds
servers and reviews their tool lists in Customize. Changes to schemas,
metadata or read-only hints require another review; every write tool asks
that person for approval. MCP clients and credential resolution run in the
trusted worker, outside the agent sandbox.

Only a run the person's own request started uses their tools. A run another
agent called acts for nobody and gets none, even when its agent holds
`person_tools`: a direct call, a nested call, a handoff and a background call
alike. A person's own background task, a root run in a session only they
read, still uses them.

They are used only where that person alone reads the answer: their own
private conversation in the console, with no other participant, or a direct
message with a Slack app. In a shared conversation, a private one someone
else takes part in, a public or private Slack channel, a Slack group direct
message, a Slack Connect channel, or a GitHub conversation, the agent has none
of their tools and is told to ask the person for a direct message. A Slack
conversation is a direct message only when its channel id is a `D` id. The
conversation type that the app reports never makes one. In a console
conversation, each call checks this again, so sharing it or adding a
participant after the tools were offered stops them. In a Slack direct
message, each call checks again that nobody but the person has posted there.

With primary sign-in, an account a person connected is used only when the
run's project grants it, in the console and in a direct message alike. A
project grants an account in one of two ways:

- the project lists its ID in `run.ceilings.credentials`;
- `workspace.run.personal_accounts` is on, and the run is filed in the
  person's own Personal project.

The console makes each Personal project, so the file cannot list an account
for one: `personal_accounts` is how a Personal project gets a grant. A direct
message to the embedded Slack app files in the person's Personal project, so
it needs that grant too. Without a grant the run has none of that account's
tools, and the agent is told the project grant is missing.

With `personal_accounts` on, a run gets the IDs of the accounts its person
connected only when all of these are true:

1. The run is filed in a Personal project, and acts for that project's owner.
2. The run is not one another agent called.
3. The conversation is one that person alone reads, as above.

A schedule acts for nobody on its own clock, since anyone with
`schedules:write` may change its words. One exception: with
`personal_accounts` on, a schedule filed in a person's own Personal project
acts for that person on its clock, so a weekday morning brief can read their
calendar and mail. Nobody else may file, change, pause, run or delete a
schedule there, so its words are theirs. It acts for them only when all of
these are true:

1. The person wrote what the schedule runs: they last changed its text, or
   created it while nobody has, and nobody else has since chosen its agent
   or its project.
2. The person created the schedule, so its answers go to the person it acts
   for. One someone else created and they moved in and rewrote acts for
   nobody.
3. The Personal project is theirs.
4. The platform file does not declare the schedule, and no assignment owns
   it.
5. The person can still sign in, and the workspace policy still gives them
   `schedules:write`, as Run Now asks of whoever presses it.

Each of its runs, and each run of it that person starts with Run Now, is a
private session that person alone reads, so the rule above applies to it as
to any of their runs. Every other schedule acts for nobody on its clock, as
before.

It never grants another person's account, an account in a shared project, or
an account to a run that acts for someone else: a schedule someone else
wrote, an agent run someone else started, or a GitHub run. The workspace's
and the person's own `run.ceilings.credentials` still narrow it, and an
account must still be on a host `run.ceilings.tool_servers` allows. The IDs are read when the run is
admitted and pinned to it, so an account connected later reaches the next
run. Each call checks the grant again: a disconnected account, or the setting
turned off, stops the next call.

A run that may reach them (it used a person's account, or it answers where
that person alone reads with a server of theirs) is answered by that person
alone: a reply or a choice it asks, or its callees ask, is theirs, and anyone
else approves its calls only as asked, as for a person-scoped provider ([Who is
asked](../architecture/overview.md#who-is-asked)). What such a run read is not
taught to shared memory, and a write never goes to the approval agent in Auto:
it waits for the person.

A conversation that has read with a person's own account keeps it in. From
the turn that read it, in that turn, every later turn of a conversation that
person alone reads, and every run any of them calls:

- a call to another agent, and every tool that sends what it is given out of
  the run (the web, messages, publishing, the shell, new background work or
  schedules, changes to agents, a query sent with the person's account such
  as `catalog_query` or `source_search`, and every tool of a tool provider,
  reads included), waits for that person's approval, which shows the call's
  arguments: the agent called and its brief, or the address fetched. Nobody
  else may approve it;
- a call that also needs someone else's approval is refused, since asking
  them would show them what was read;
- a run it calls carries the same mark, so its own outbound tools wait for
  the person too, and nothing it says is taught to shared memory;
- Auto hands nothing in it to the approval agent.

Reads and file writes inside the run, and the person's own plugin tools their
server marks read-only, do not wait; a plugin's other tools wait for the
person, as they always do. Plugins are not offered in a conversation that
holds a message from anyone else, even after they were removed from it.

The mark is kept on the run, set when it first reads with a person's account
or is admitted into such a tree, and on its conversation when that person
alone reads it, so every later turn there is admitted marked. In a
conversation others read, only the run that read is marked, and what it
answered stays with its person:

- a later turn someone else posts is sent the conversation with a note in
  place of that answer ("This answer used Ana's own account..."), and so is
  `get_context`, so nothing it found reaches their request; the person's own
  later turns are sent it, and so is a fork they make;
- a turn a session's agent answers from its own transcript, when that
  transcript holds such an answer of someone else's, is refused every call
  out of the run (agents, the web, tool providers, messages) without asking
  anyone. Its answer may repeat that transcript, so it is a note for every
  later request, the asker's own too. An answer another agent gave, one a
  message mentioned, is not in that transcript and holds nothing back;
- a turn in a conversation marked by someone else's own account (one that
  person alone read when it was used) is refused every call out of the run
  too: only the person whose account it was may let it out, and they are not
  the one asking.

A conversation from before its record kept whose accounts its turns read is
scanned once, the first time this is asked of it, and the result recorded.

A call reads two small records to decide. A conversation whose plugins
were used before this release is marked when they are next used. When a turn
before one cannot be read, the conversation is kept out of shared memory for
good, and the server logs it once (`a turn before this one cannot be read`).

The entry agent (`humagen`, or `branding.entry_agent`) ships with
`person_tools`, so a person reaches their plugins through it without a
separate agent. It opens nothing on its own: with no `tool_servers` ceiling no
host is allowed, and a person who connected nothing has no tools. To take the
grant away, list the tools runs keep in `run.ceilings.tools` and leave
`person_tools` out.

### Prompt and evaluation policy

`Platform.spec.workspace.prompts` configures the stable platform and workspace
instruction prefix and the Slack word budget. `workspace.eval_limits` bounds
online execution cost, duration, and evidence checks. Zero cost or duration limits
leave those optional checks disabled; changing shared instructions requires the sampled eval gate. Existing
runs retain their admitted prompt versions. See [Prompt and evaluation policy](prompt-evaluations.md)
for fields, deterministic checks, and approved regression overrides.

### Service connection authorization

`System.spec.connections` defaults to disabled: left out, nobody connects a
service or links an account, and the server reads none of the settings below.
Configuration does not grant host access, tools or agent routing. See
[connection authorization](connections.md).

| Field | Default | Meaning |
|-------|---------|---------|
| `encryption_key` | required | A reference to 32 random bytes in base64. Pending consents and kept credentials are encrypted with it. Keep it outside the state database and across restarts. A key that cannot be read, or is not 32 bytes, stops the server |
| `redirect_url` | `server.public_url` followed by `/connections/callback` | The one address every consent returns to, registered with each application. HTTPS, or plain HTTP only on a loopback address; anything else stops the server. It is never read from a request |
| `clients` | none | Registered applications by name: `notion`, `linear`, `granola`, `atlassian` (an `issuer`, a `client_id`, an optional `client_secret` reference and `scopes`), and `google`, `drive`, `onedrive`, `bigquery`, `slack` (a `client_id` and a `client_secret` reference; `slack` also a `signing_secret`), whose issuer and scopes are fixed |
| `github` | none | The GitHub App the console installs: `app_id`, `app_slug`, `client_id`, and references for `client_secret`, `private_key` and `webhook_secret` |

People [link their own GitHub and Slack accounts](connections.md#accounts-a-person-links)
through the same block. Each surface is on only when its OAuth client is
known, and off otherwise:

| Surface | Client id and secret | Else, from the environment |
|---------|----------------------|----------------------------|
| GitHub | `connections.github` (`client_id`, `client_secret`) | `HUMAGEN_GITHUB_CLIENT_ID` and `HUMAGEN_GITHUB_CLIENT_SECRET` |
| Slack | `connections.clients.slack` (`client_id`, `client_secret`) | `HUMAGEN_SLACK_OAUTH_CLIENT_ID` and `HUMAGEN_SLACK_OAUTH_CLIENT_SECRET` |

The environment's pair is read only with a `connections` block, and the
secret through `env:`, never stored. A client id set with no secret, or a
secret that cannot be read, stops the server; a secret set with no id, or a
variable the spec's app replaces, is not read, with a warning at start. `HUMAGEN_SLACK_OAUTH_CLIENT_SECRET`
is the Slack app's own client secret, from Slack; it is not
`HUMAGEN_SLACK_CLIENT_SECRET`, which the example above uses for the secret the
Slack app signs in to Humagen with (`surfaces.slack.humagen_client`).
