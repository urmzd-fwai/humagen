<p align="center">
  <h1 align="center">Humagen</h1>
  <p align="center">
    A shared workspace where people and agents work together on projects.
  </p>
</p>

<table align="center">
  <tr>
    <td align="center" width="33%"><a href="https://docs.withhumagen.com/"><b>Start</b></a><br><sub>Install and run a first session</sub></td>
    <td align="center" width="33%"><a href="https://docs.withhumagen.com/guides/"><b>Guides</b></a><br><sub>Slack, GitHub, tools, schedules</sub></td>
    <td align="center" width="33%"><a href="https://docs.withhumagen.com/guides/deploy/"><b>Deploy</b></a><br><sub>Compose, Helm, Google Cloud</sub></td>
  </tr>
  <tr>
    <td align="center" width="33%"><a href="https://docs.withhumagen.com/ai/"><b>Use with AI</b></a><br><sub>MCP server, skills, A2A</sub></td>
    <td align="center" width="33%"><a href="https://docs.withhumagen.com/api/"><b>API</b></a><br><sub>Reference, events, client</sub></td>
    <td align="center" width="33%"><a href="https://github.com/urmzd/humagen/issues"><b>Report a bug</b></a><br><sub>GitHub issues</sub></td>
  </tr>
</table>

<p align="center">
  <a href="https://github.com/urmzd/humagen/actions/workflows/ci.yml"><img src="https://github.com/urmzd/humagen/actions/workflows/ci.yml/badge.svg" alt="CI"></a>
  &nbsp;
  <a href="LICENSE"><img src="https://img.shields.io/github/license/urmzd/humagen" alt="License"></a>
</p>

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="apps/site/src/assets/demo/parallel-dark-wide.png">
    <img src="apps/site/src/assets/demo/parallel-light-wide.png" alt="Two agents working on a release handoff in Humagen" width="80%">
  </picture>
</p>
<p align="center"><em>Two agents work on the same release handoff. See more recorded workflows at <a href="https://withhumagen.com/#request">withhumagen.com</a>.</em></p>

| I want to | Start here |
| --- | --- |
| Try a workflow without credentials | [Render the review example](#render-a-review). |
| Run a workspace locally | [Start Humagen](#quick-start). |
| Use it with my team | [Connect GitHub or Slack](docs/guides/integrations.md) or [deploy Humagen](docs/guides/deploy.md). |

## Render a review

Run this command from a checkout to see how Humagen formats a GitHub review.

```sh
go run ./examples/github-review
```

<img src="docs/brand/github-review.png" alt="A fixture review returns Needs changes and lists three findings by severity" width="551">

The example uses fixture findings and needs no credentials. [Read the full report](examples/github-review/preview.md).

## Features

- **Agents that work together**: tag an `@agent`, or let every available agent decide whether to join. Agents call each other as subagents, handoffs or delegations, and wait for a person when they need an approval or an answer.
- **Any model, per agent**: Anthropic, OpenAI, Google Gemini directly or through Vertex AI, or any [OpenAI-compatible server](docs/reference/openai-compatible.md). Each agent names its own model and its fallbacks.
- **Where people already work**: the web console, a Slack app in channels and threads, and GitHub comments, all showing the same events.
- **Works with your AI tools**: manage the workspace from Claude Code or any MCP client, load agent skills for deployment, and exchange tasks with other agents over A2A.
- **Rules you set**: tenant permissions, per-project limits, action policies and admission checks. Nothing is allowed until it is granted, and spend is counted per run.
- **A record of every run**: traces, the journal, alerts, usage and spend show who asked, which agent answered, what it called and what it cost. Runs are durable and replay after a crash.
- **Answers from your knowledge**: projects hold knowledge sources searched by vectors and keywords, and search returns only what the person asking may read.
- **Tools that act as you**: MCP tools run in a sandbox with each person's own credential, never a shared one.
- **Self-hosted**: one process and Postgres, on a laptop, a VM or Kubernetes. Your data stays on machines you own.

What is built, and its current limits, is in the [status table](docs/architecture/overview.md#status).

## Installation

```sh
curl -fsSL https://raw.githubusercontent.com/urmzd/humagen/main/install.sh | sh
```

One binary for Linux or macOS, with the web console and the Slack app inside. For a server, the image is `ghcr.io/urmzd/humagen` and the Helm chart is `oci://ghcr.io/urmzd/charts/humagen`. See [Install](https://docs.withhumagen.com/guides/install/) for Docker Compose, Kubernetes and Google Cloud.

### From source

| Requirement | Version |
|-------------|---------|
| Go | from [`go.mod`](go.mod) |
| Node.js | 22.21+ or 24.5+ for the Slack app; 22.12+ or 24+ for the rest |
| pnpm | from [`package.json`](package.json) |

```sh
git clone https://github.com/urmzd/humagen.git
cd humagen
pnpm install
pnpm --filter @humagen/console build
go run ./cmd/humagenctl start
```

See [Develop](docs/guides/develop.md) for hot reload and Postgres.

## Quick Start

```sh
humagenctl start
```

1. Answer the first-start questions in the terminal (name, sign-in, model providers, MCP tools, Slack). They write `humagen.yaml` to `~/.config/humagen`.
2. Open <http://127.0.0.1:8080>. In **Settings → Model providers**, enable Anthropic, OpenAI, Google, Vertex AI or an OpenAI-compatible server.
3. Start a session and send `@humagen What can you help me do in this workspace?`

`humagenctl start` runs everything in one process: loopback sign-in, in-memory state, an example project and the console. A new workspace has the entry agent, `humagen`, and the approval agent. Install the writer, the analyst and the code reviewers from the Store on the Agents page. Set `HUMAGEN_POSTGRES_URL` to keep work across restarts.

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="apps/site/src/assets/demo/agents-dark.png">
    <img src="apps/site/src/assets/demo/agents-light.png" alt="The Agents page: each agent with its health, runs, success rate and median time over 24 hours" width="30%">
  </picture> &nbsp;
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="apps/site/src/assets/demo/usage-dark.png">
    <img src="apps/site/src/assets/demo/usage-light.png" alt="The Usage page: runs, how many finished without help, failures, spend and tokens" width="30%">
  </picture> &nbsp;
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="apps/site/src/assets/demo/policies-dark.png">
    <img src="apps/site/src/assets/demo/policies-light.png" alt="The action policy: whether agents may read context, write files, publish, send messages or call other agents" width="30%">
  </picture>
</p>
<p align="center"><em>Agents &middot; Usage &middot; Policies</em></p>

## Use with AI

| To | Do this |
|----|---------|
| Manage agents, schedules, alerts and settings from Claude Code or any MCP client | Add the [Humagen MCP](https://docs.withhumagen.com/ai/mcp/) at `/api/mcp` |
| Have a coding agent install, upgrade or diagnose a deployment | `npx skills add urmzd/humagen` ([Agent skills](https://docs.withhumagen.com/ai/skills/)) |
| Let another agent send tasks to yours, or yours to it | [Agent2Agent](https://docs.withhumagen.com/ai/a2a/) |

```sh
claude mcp add --transport http humagen https://YOUR_HOST/api/mcp --header "Authorization: Bearer $HUMAGEN_TOKEN"
```

A local server with development sign-in needs no token. Each tool is an API operation, and a call runs as you with your permissions.

## Work where your team works

| Surface | Set it up |
|---------|-----------|
| Slack | `humagenctl install slack`, then the [Slack guide](https://docs.withhumagen.com/guides/slack/) |
| GitHub | `humagenctl install github`, then the [GitHub guide](https://docs.withhumagen.com/guides/github/) |
| Browser, Mac desktop, mail, calendar, cloud documents | The [guides](https://docs.withhumagen.com/guides/) |

## API

Everything the console does goes through one HTTP API. Start a run and follow its events:

```sh
curl -s -X POST http://127.0.0.1:8080/api/v1/runs \
  -H 'Content-Type: application/json' \
  -d '{"agent": "humagen", "text": "What can you help me do?"}'
curl -sN "http://127.0.0.1:8080/api/v1/events?run=RUN_ID"
```

| Read | For |
|------|-----|
| [Use the API](https://docs.withhumagen.com/api/) | Sign-in and tokens, errors, paging and limits |
| [API reference](https://docs.withhumagen.com/api/reference/) | Every route with its permission, request, response and samples |
| [Events](https://docs.withhumagen.com/api/events/) | The event stream and AG-UI |
| [TypeScript client](https://docs.withhumagen.com/api/client/) | `@humagen/client`, generated from [`api/openapi.yaml`](api/openapi.yaml) |

## Deploy

| Target | Guide |
|--------|-------|
| One host with Docker Compose | [Docker Compose](https://docs.withhumagen.com/guides/deploy/#docker-compose) |
| Kubernetes with Helm | [Helm](https://docs.withhumagen.com/guides/deploy/#kubernetes-with-helm) |
| Kubernetes from Git | [Flux](https://docs.withhumagen.com/guides/deploy/#flux) |
| One private VM on Google Cloud | [Private Google Cloud VM](https://docs.withhumagen.com/guides/deploy-gcp-vm/) |
| Your own program on Humagen | [Build a distribution](https://docs.withhumagen.com/guides/distribution/) |

Point `stores` at Postgres, `blobs` at S3 or GCS and `auth` at your identity provider. See [security](docs/architecture/security.md) for sign-in, roles and machine tokens.

## Configuration

One file, two documents:

| Document | Controls |
|----------|----------|
| `System` | Sign-in, stores, bus, files, voice notes, limits |
| `Platform` | Models, tools, agents, Slack, GitHub, workspace settings (one per workspace) |

Name where each secret lives (`env:NAME`, `keychain:SERVICE`, `op://VAULT/ITEM/FIELD`). Humagen reads it when used and never stores it. Flags override the file (`humagenctl start -addr 127.0.0.1:9090`). See [Configuration](https://docs.withhumagen.com/reference/spec/).

## Examples

| Example | Description |
|---------|-------------|
| [`github-review`](examples/github-review/) | Review agent, fixer agent and GitHub App manifest. `go run ./examples/github-review` renders a preview with no model or token |
| [`slack`](examples/slack/) | Slack app manifest |
| [`ui/basic`](examples/ui/basic/) | Render shared UI components |

See [`examples/`](examples/) for the agents behind each guide.

## Development

Run the backend and the console with hot reload in two terminals, then open <http://127.0.0.1:5173>:

```sh
make dev
make web
```

| Task | Command |
|------|---------|
| Set up hooks and modules | `make init` |
| Format, lint and test | `make check` |
| Regenerate the TypeScript client | `make client` |
| Lint the API spec | `make spec-lint` |

See [Develop](docs/guides/develop.md) for Postgres, Tilt, the console, Slack app and client checks, the documentation preview and the README captures.

## Documentation

The guide is published at [docs.withhumagen.com](https://docs.withhumagen.com/) from `docs/`.

- [Architecture and status](docs/architecture/overview.md)
- [How agents call each other](docs/architecture/agent-calls.md)
- [Permissions](docs/reference/authorization.md)
- [Roadmap](docs/plans/roadmap.md)

## License

[Apache-2.0](LICENSE)
