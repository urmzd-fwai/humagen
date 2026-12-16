# Develop

Two terminals are enough: the API and the console with hot reload.

```sh
make dev        # humagenctl serve on 127.0.0.1:8080: dev sign-in, an example project
make web        # the console on http://127.0.0.1:5173, proxying /api and /auth to :8080
```

`make dev-live` uses real models (Anthropic, OpenAI, then Gemini, from the
keys in your shell) and `make dev-signin` signs in as a persona from a
development identity provider. State is in memory. To keep conversations
across restarts, run Postgres in a container and point the API at it:

```sh
docker run -d --name humagen-postgres -p 127.0.0.1:5432:5432 \
  -e POSTGRES_USER=humagen -e POSTGRES_PASSWORD=humagen -e POSTGRES_DB=humagen postgres:17-alpine
HUMAGEN_POSTGRES_URL='postgres://humagen:humagen@127.0.0.1:5432/humagen?sslmode=disable' make dev
```

Restart `make dev` after a Go change; Vite reloads the console by itself.

How the pieces fit together, and which run as separate processes, is in
[How it fits together](how-it-works.md).

## With Tilt (optional)

[Tilt](https://docs.tilt.dev/) runs the same three for you and restarts each
only when its own sources change. It is a Tilt extension,
[`deploy/tilt/dev/Tiltfile`](https://github.com/urmzd/humagen/blob/main/deploy/tilt/dev/Tiltfile), so a project
built on humagen uses the same workflow with its own command and spec, rather
than keeping a launcher of its own.

```sh
make tilt                                   # tilt up -f dev.Tiltfile; open http://127.0.0.1:5173
tilt up -f dev.Tiltfile -- --memory         # no Docker; nothing is kept
tilt up -f dev.Tiltfile -- --mock           # sign in as a persona instead of as admin
tilt up -f dev.Tiltfile -- --spec examples/dev/humagen.yaml   # real models
tilt down -f dev.Tiltfile                   # stop everything; the database is kept
```

It needs Tilt, Go, Node.js and pnpm, and Docker for the database (not with
`--memory`). To run humagen on a local Kubernetes cluster through its Helm
chart instead, see [`make kind`](deploy.md#local-kubernetes-with-kind).

### What runs

| Resource | What it is | Runs again when |
|----------|------------|-----------------|
| `binary` | `go build` of the command into `.humagen-dev/bin` | a watched Go file changes |
| `doctor` | Versions, addresses, where state is kept, `humagenctl config check` on the spec, credentials not set | a spec file or the env file changes; the API waits for it at start |
| `postgres` | Postgres 17 in Docker on `127.0.0.1:5434`, volume `NAME-dev_postgres-data` | never; `tilt down` stops it and keeps the volume |
| `api` | `humagenctl serve` on `127.0.0.1:8080`; ready when `/healthz` answers | the binary or a spec file (branding, agents) changes |
| `console-deps` | `pnpm install --frozen-lockfile` | the lockfile changes |
| `console` | The Vite dev server on `127.0.0.1:5173`, proxying `/api` and `/auth` to the API | never: Vite reloads the page itself, and the API keeps running |

Tilt is the only supervisor: it starts, restarts and stops each process.
[`run.sh`](https://github.com/urmzd/humagen/blob/main/deploy/tilt/dev/run.sh) checks the process's port first, so a
port another process holds stops the start with that process named instead of
a bind error, waits for the database, then becomes the process (`exec`), so the
signal Tilt sends reaches it and nothing is left holding the port. Agents'
files and published files go to `.humagen-dev/workspace`, so they are kept too.

A changed spec restarts the API and reruns `doctor` together. A spec that does
not check fails both, with the same error, and the API starts again once the
file is fixed. Branding is read at start, so a branding change shows after the
restart and a reload of the page.

### In a project built on humagen

A project that calls `humagen.Main` with its own options, and has its own spec,
loads the extension pinned to the release its `go.mod` requires.
[`examples/tilt/Tiltfile`](https://github.com/urmzd/humagen/blob/main/examples/tilt/Tiltfile) is a copy to start from:

```python
v1alpha1.extension_repo(name = 'humagen', url = 'https://github.com/urmzd/humagen', ref = 'vX.Y.Z')
v1alpha1.extension(name = 'humagen-dev', repo_name = 'humagen', repo_path = 'deploy/tilt/dev')
load('ext://humagen-dev', 'humagen_dev')

humagen_dev(
    name = 'ignite',               # its own database volume
    go_package = './cmd/ignite',   # its own command
    specs = ['config'],            # its branding and agents, watched
    env_file = '.env.dev',         # model keys, from a file git ignores
    credentials = ['ANTHROPIC_API_KEY'],
)
```

`ref` is a humagen release that has `deploy/tilt/dev`. The binary is built
from the project's `go.mod`; the console runs from the extension's checkout, so
`doctor` warns when the two versions differ. While changing humagen beside the
project, load from a local checkout instead and the console follows it:
`load('../humagen/deploy/tilt/dev/Tiltfile', 'humagen_dev')`. Add
`.humagen-dev/` and the env file to the project's `.gitignore`.

### Options

Relative paths are from the Tiltfile that calls `humagen_dev`.

| Option | Default | Meaning |
|--------|---------|---------|
| `name` | `humagen` | Names the database's Docker project and volume |
| `specs` | none | Spec files or directories passed as `-f`, watched |
| `agent_specs` | none | Agent JSON files passed as `-agent-specs`, watched |
| `go_dir` | the calling Tiltfile's directory | The Go module the binary is built in |
| `go_package` | `./cmd/humagenctl` | The main package |
| `go_watch` | humagen's Go sources, else `go_dir` | What rebuilds the binary |
| `humagen_dir` | the checkout the extension is in | Where the console runs from |
| `port`, `console_port` | `8080`, `5173` | Loopback ports |
| `console` | `True` | `False` runs the API alone |
| `auth` | `dev` | `-auth`: `dev` signs everyone in as admin; `mock` offers personas from a provider on `127.0.0.1:8081` |
| `seed` | on with no spec | One alert rule (`-seed`), and the platform's own agents on the offline model |
| `state` | `postgres` | `postgres` keeps conversations; `memory` does not; `None` leaves it to the spec |
| `postgres_url` | none | A database of your own instead of the one in Docker |
| `postgres_port` | `5434` | The Docker database's loopback port |
| `data_dir` | `.humagen-dev` | The binary, and agents' and published files |
| `env_file`, `env` | none | Variables for every process; `env` wins |
| `credentials` | none | Variables the project needs; `doctor` lists those not set |
| `strict_credentials` | `False` | `True` holds the API back while one is missing |
| `extra_args` | none | More `humagenctl serve` flags; they win over the spec |

## Load test

The load test checks that more people need only more resources. It starts
`REPLICAS` `humagenctl serve` processes on one Postgres in Docker, with the
fake model from the two-replica check, so no model is called. Then `PEOPLE`
people sign in and each keeps one console open for `DURATION`:

```sh
make load                                   # 20 people, 2 replicas, 2 minutes
make load PEOPLE=200 REPLICAS=2 DURATION=5m
HUMAGEN_E2E_POSTGRES_URL=postgres://... make load   # your own Postgres
make load STATE=memory REPLICAS=1           # no Docker: one process, stores in memory
```

Each person sends the console's own requests at its own intervals
(`apps/console/src`): the workspace run stream and the reads each run
event causes 150 ms later, the sidebar's sessions, the alerts every 30 s,
the notifications every 60 s, the projects, a message about once a minute,
and a search about every five minutes. Most conversations start in the
person's own project, as Home starts them; one in five is a shared thread
in the workspace. Each person signs in as their own Tailscale login
(`-auth=tailscale` on loopback), so each has a personal project. The random seed is fixed, so two runs send the same traffic.

The test writes `bin/load-report.md`, with each replica's log beside it. The
report gives each route's p50, p95 and p99, its errors and its refused
writes. It also gives each replica's SQL statements per request and its
connection pool use, read from its `/metrics` ([Metrics](../reference/metrics.md)).
After the load, it sends ten requests of each route on their own and counts
the statements each one took. The test fails when a person cannot sign in
or a threshold is passed. When messaging is enabled, at least one person's stream must show a completed turn. A failed or stopped turn does not count. These variables set the thresholds and the traffic:

| Variable | Default | Meaning |
|----------|---------|---------|
| `HUMAGEN_LOAD_P95` | `500ms` | Each list and poll route's p95 must be under this |
| `HUMAGEN_LOAD_MAX_REFUSED` | `0` | Most writes that may be refused: 429, 5xx, or a limit or capacity code |
| `HUMAGEN_LOAD_MAX_ERROR_RATE` | `0.001` | Largest share of requests that may fail |
| `HUMAGEN_LOAD_MESSAGE_EVERY` | `1m` | Mean gap between one person's messages; `0` sends none |
| `HUMAGEN_LOAD_SEARCH_EVERY` | `5m` | Mean gap between one person's searches; `0` sends none |
| `HUMAGEN_LOAD_SHARED` | `0.2` | Share of new conversations started as a shared thread in the workspace's general channel; every console sees its runs |
| `HUMAGEN_LOAD_MODEL_DELAY` | `1s` | How long the fake model takes to answer |
| `HUMAGEN_LOAD_RAMP` | `30s`, or a quarter of the duration | People arrive spread over this |
| `HUMAGEN_LOAD_POOL_MAX_CONNS` | the pgx default | Each replica's connection pool size (`pool_max_conns`) |
| `HUMAGEN_LOAD_SEED` | `1` | The random seed |
| `REPORT` | `bin/load-report.md` | Where the report is written |

The driver, the replicas and Postgres share one machine, so read the
numbers as a comparison between runs on the same machine. The load test
runs only by hand: CI does not run it.

## Preview the documentation

The documentation workflow checks the guide on pull requests and publishes changes from `main` to [docs.withhumagen.com](https://docs.withhumagen.com/).

Build the documentation from the repository root with [uv](https://docs.astral.sh/uv/). The static site is written to `site/`. The preview command prints the local address.

```sh
uvx --from zensical==0.1.2 zensical build
uvx --from zensical==0.1.2 zensical serve
```

The guide's logo, fonts and colors live in `docs/brand/`, copied from the shared theme in [urmzd.com](https://github.com/urmzd/urmzd.com/tree/main/docs-site/public/brand), so a local preview shows the same theme as the published guide.

The build also copies `api/openapi.yaml` through the `docs/api/openapi.yaml`
link, and `docs/api/reference/index.html` renders it as the
[API reference](../api/reference/). See [API contract](../reference/api.md#the-rendered-reference).

## Record the README and site captures

Start `make dev-live` with a model provider and run `make web`. Use the
[examples](https://github.com/urmzd/humagen/tree/main/examples) to run a request, a parallel task, a task that pauses
for approval, and a task with a saved result. Use public or example input
files so the captures can be published. Leave the approval waiting.

Pass the four resulting conversation IDs to the capture host:

```sh
SHOWCASE_SESSIONS='{"request":"s_…","parallel":"s_…","approval":"th-…","record":"th-…"}' make showcase-frames
```

With the host still running, run `anyshot run` with anyshot 0.25 or later.
It writes the two themes and sizes for each chapter and the current Agents,
Usage and Policies screens in `apps/site/src/assets/demo/`. The site and
README share those images. Set `CHROMIUM` if the capture host should run an
installed Chromium in place of Chrome.
