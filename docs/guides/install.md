# Install

The server executable is `humagenctl`. It serves the API, runs the agents and
serves the web console, so there is nothing else to start. Pick where it runs:

| Where | For | How |
|-------|-----|-----|
| [Your machine](#on-your-machine) | Trying it, one person | `install.sh`, then `humagenctl start` |
| [One server](#one-server-docker-compose) | A small team on a VM | Docker Compose with the published image |
| [Kubernetes](#kubernetes) | A shared workspace, more than one replica | The Helm chart from `oci://ghcr.io/urmzd/charts` |
| [Google Cloud](#google-cloud) | Kubernetes on GKE with Cloud SQL and GCS | The same chart, with GCP values |

Every release publishes the same version to each place:

| Artifact | Where |
|----------|-------|
| Binaries for Linux and macOS, amd64 and arm64, with the console and the Slack app inside | [GitHub releases](https://github.com/urmzd/humagen/releases), with `SHA256SUMS` |
| Container image, linux/amd64 and linux/arm64 | `ghcr.io/urmzd/humagen:X.Y.Z` (also `vX.Y.Z` and `latest`) |
| Helm chart | `oci://ghcr.io/urmzd/charts/humagen`, version `X.Y.Z` |
| Agent skills | [`.agents/skills`](https://github.com/urmzd/humagen/tree/main/.agents/skills), see [Agent skills](#agent-skills) |

How they are built is in [CI and release](ci-and-release.md).

## On your machine

```sh
curl -fsSL https://raw.githubusercontent.com/urmzd/humagen/main/install.sh | sh
humagenctl start
```

Open <http://127.0.0.1:8080>. The script picks the binary for your system,
checks it against the release's `SHA256SUMS` and puts it in `~/.local/bin`.
`HUMAGEN_VERSION=v0.250.0` pins a release and `HUMAGEN_INSTALL=/usr/local/bin`
picks the directory. The separate `humagen` CLI uses this executable for automatic local startup. On Windows, use the image or WSL.

`humagenctl start` signs you in as the only user on loopback, keeps state in
memory and asks a few questions the first time (name, sign-in, model
providers, MCP tools, Slack). Set `HUMAGEN_POSTGRES_URL` to keep state across restarts. The console
comes from inside the binary: it is written once to your cache directory and
served from there. A built console in a checkout (`apps/console/dist`) or
`HUMAGEN_WEB_DIR` wins over it.

To build from source instead, see the
[README](https://github.com/urmzd/humagen#installation). A plain
`go install` or `make build` binary carries neither the console nor the Slack
app; `make release-build` builds one that carries both.

The Slack app is in the binary too, bundled into one JavaScript file. When a
workspace turns on `surfaces.slack`, the server writes it to your cache
directory and runs it, so the only other thing it needs is Node.js on `PATH`:
22.21 or a later 22, or 24.5 or later. Earlier versions do not send its Slack
connection through a proxy that `NODE_USE_ENV_PROXY` names.

### Sandbox tools on macOS and Linux

On macOS, start Docker Desktop or Colima (`colima start --runtime docker`)
before using file tools, shell commands or stdio MCP servers. On Linux, use
a Docker daemon with cgroup support for CPU, processes, memory and swap. In
both cases `docker info` should reach the intended Linux daemon. A locally
mounted workspace must be shared with that daemon. On macOS, keep the default
`~/Library/Caches/humagen/sandbox` or share the directory you choose with
`-sandbox-work-root` and give the VM write access.

`humagenctl start` uses `runc` for trusted local development. For untrusted
code, use a dedicated Linux daemon or VM with gVisor. Register `runsc` with
`sudo runsc install -- --oci-seccomp --host-uds=all` on that Linux host and
restart Docker. Use a gVisor release dated 20261116 or later and leave cgroup
enforcement enabled. A macOS Humagen server can use that same daemon with
`sandbox.docker.host` and its supported authentication. See the
[sandbox reference](../reference/spec.md#sandbox) for remote configuration.

### Agents need a model

Enable a provider in the console under Settings, Model providers: an
Anthropic, OpenAI or Google key, Vertex AI, or an
[OpenAI-compatible server](../reference/openai-compatible.md) for a fully
local setup.

## One server: Docker Compose

For a VM or a single host with Docker. Humagen and Postgres run as two
containers; sign-in is your identity provider (OIDC).

```sh
git clone --depth 1 https://github.com/urmzd/humagen.git && cd humagen/deploy/compose
cp .env.example .env                       # secrets the spec names
$EDITOR config/humagen.yaml                   # identity provider, public URL
HUMAGEN_IMAGE=ghcr.io/urmzd/humagen:latest docker compose up -d
```

Pin `HUMAGEN_IMAGE` to a version in production. Put TLS in front, and see
[Deploy: Docker Compose](deploy.md#docker-compose) for buckets, the browser
service and running without an identity provider.

A binary from `install.sh` on the VM is the other way: `humagenctl serve -f
humagen.yaml` with a System document for OIDC and Postgres
([the spec](../reference/spec.md)). It serves the console it carries.

## Kubernetes

```sh
kubectl create namespace humagen
kubectl -n humagen create secret generic humagen-env \
  --from-literal=HUMAGEN_OIDC_CLIENT_SECRET=... \
  --from-literal=HUMAGEN_POSTGRES_URL='postgres://humagen:...@db:5432/humagen'

helm install humagen oci://ghcr.io/urmzd/charts/humagen --version X.Y.Z -n humagen \
  --set system.spec.server.public_url=https://humagen.example.com \
  --set system.spec.auth.oidc.issuer=https://login.example.com \
  --set system.spec.auth.oidc.client_id=humagen \
  --set system.spec.auth.oidc.audience=humagen \
  --set existingSecret=humagen-env
```

The chart's image defaults to `ghcr.io/urmzd/humagen` at the chart's own
version, so the two always match. `helm show values
oci://ghcr.io/urmzd/charts/humagen --version X.Y.Z` prints every value.
Replicas, workers, probes, ingress and Tailscale sign-in are in
[Deploy: Kubernetes with Helm](deploy.md#kubernetes-with-helm).

From Git with Flux, point a `HelmRelease` at the same OCI chart, or start from
[`deploy/flux`](https://github.com/urmzd/humagen/tree/main/deploy/flux) ([Deploy: Flux](deploy.md#flux)).

`humagenctl deploy` does the same from a spec file: its `deploy` slot picks
`local`, `compose` or `kubernetes`, and `-o DIR` writes what it would apply
([the spec](../reference/spec.md#deploying-it)).

## Google Cloud

GKE runs the chart above. What changes on Google Cloud:

| Piece | Use |
|-------|-----|
| Cluster | GKE (Autopilot or Standard) |
| Database | Cloud SQL for PostgreSQL with `pgvector`, reached through the Cloud SQL Auth Proxy or private IP; `HUMAGEN_POSTGRES_URL` in the Secret |
| Files | `blobs: {kind: gcs, bucket, prefix}`, with no keys: Workload Identity, by annotating the chart's ServiceAccount with `iam.gke.io/gcp-service-account` ([Blobs and the volume](deploy.md#blobs-and-the-volume)) |
| Models | Gemini through Vertex AI, with the same Workload Identity |
| Sign-in | OIDC with Google as the issuer, or Identity-Aware Proxy ([security](../architecture/security.md#identity-aware-proxy-google-signs-people-in)) |
| Image | `ghcr.io/urmzd/humagen`, or a copy in your own Artifact Registry |
| Scaling | Workers with KEDA reading the Postgres queue ([Workers and KEDA](deploy.md#workers-and-keda)) |

More than one replica needs Postgres and GCS, and the chart refuses otherwise.

Humagen's own deployment works this way: its Terraform and deploy workflow
live in a private infrastructure repository and pull the release image from
Artifact Registry. Nothing in this repository deploys to a cloud on its own.

## Agent skills

The repository carries skills that coding agents load to install, upgrade and
diagnose Humagen. Add them with `npx skills add urmzd/humagen`. See
[Agent skills](../ai/skills.md), and the [Humagen MCP](../ai/mcp.md) to manage
a running workspace from an agent.
