# How it fits together

The Humagen server is one program, `humagenctl`. Everything else it uses is
either inside that program, started by it, or a service you point it at. This
page says which is which, so you know what to run and what scales.

The `humagen` command is not the server. It is the
[Humagen CLI](https://github.com/urmzd/humagen-cli), a separate program that
talks to a server only through its HTTP API, with the client in `pkg/client`.
It can start a local `humagenctl` for you.

The words this page and the API use (session, run, child session, handoff,
question and the rest) each have one meaning, listed in
[Vocabulary](../architecture/vocabulary.md).

```mermaid
flowchart LR
  people([People]) --> console[Console<br/>static files]
  people --> slack([Slack])
  agents([MCP clients]) -->|/api/mcp| api
  console -->|/api, /auth| api
  github([GitHub]) -->|webhooks| api
  subgraph humagenctl [humagenctl process]
    api[API] --- turns[Turns]
    api -. starts .-> slackapp[Slack app<br/>node main.mjs]
  end
  slackapp <-->|Socket Mode| slack
  slackapp -->|API| api
  turns --> sandbox[Sandboxes<br/>docker or local]
  turns -.-> browser[Browser<br/>optional MCP]
  api --- pg[(Postgres)]
  turns --- pg
  turns --- blobs[(Files<br/>disk or GCS)]
```

## The pieces

| Piece | What it is | How it runs |
|-------|------------|-------------|
| API | Sign-in, the HTTP API, `/api/mcp`, connector webhooks | Inside `humagenctl`; `-webhook-addr` puts webhooks on a listener of their own |
| Turns | The agents' work: each turn of a conversation, a schedule or a call between agents | Inside `humagenctl`, on the same process as the API unless you split them (below) |
| Console | The web app, plain static files | Served by `humagenctl` from the copy inside a release binary or image, `apps/console/dist` in a checkout, or `HUMAGEN_WEB_DIR` |
| Slack app | A Node program, bundled into one file | Started by `humagenctl` as a child process when a workspace turns on `surfaces.slack`; needs Node.js 22.21 or a later 22, or 24.5 or later ([Slack](slack.md)) |
| Sandboxes | Where a run's tools and shell execute | A Docker container per run by default, or `local`; `sandbox.kind` in [the spec](../reference/spec.md) |
| Postgres | Conversations, settings, the run queue, the event bus and leader election | A database you run; without it state is in memory and one process is the limit |
| Files | Conversation files and attachments | Disk, or a bucket (`gcs`) for more than one replica ([Blobs and the volume](deploy.md#blobs-and-the-volume)) |
| Browser | An optional headless browser agents drive over MCP | `deploy/browser`: the chart's `browser.enabled`, the `compose.browser.yaml` Compose overlay ([browser](browser.md)) |

So the console and the Slack app are not services to start: `humagenctl start`
or `humagenctl serve` brings both. The things you may run beside it are
Postgres, a bucket and the browser.

## Running it together

One process does everything, which is what `humagenctl start`, `install.sh`, the
Compose file and a one-replica chart give you:

```sh
humagenctl start                              # your machine: memory state, sign-in as you
humagenctl serve -f humagen.yaml              # a server: OIDC, Postgres from the spec
```

## Running it apart

With Postgres, the same binary runs in roles:

| Command | Runs |
|---------|------|
| `humagenctl serve` (`-role=all`) | The API, the console, Slack apps and turns |
| `humagenctl serve -role=api` | The API, the console and Slack apps; turns go to the queue |
| `humagenctl worker` | Only the turns on the queue; serves nothing and starts no Slack app |

API replicas and workers share the run queue in Postgres, so you scale each
on its own: the chart's worker Deployment, with KEDA reading the queue
([Workers and KEDA](deploy.md#workers-and-keda)). With more than one API
replica, each Slack app is held by one replica at a time through a lease in
Postgres, so a workspace keeps one Socket Mode connection and another replica
takes it over when that one stops.

## While developing

The pieces run from sources instead: `make dev` runs the API from Go,
`make web` runs the console under Vite with hot reload, and the Slack app runs
from `apps/slack/src` with `tsx` when a checkout is found
([Develop](develop.md)).
