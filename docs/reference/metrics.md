# Metrics

A Humagen process counts what it does and how long each thing takes, and
each console tab tells it what the browser measured. This page names every
metric, says how to read them, and gives the queries that answer "why is the
console slow".

## Three places to read

| Where | What it shows | Needs |
|-------|---------------|-------|
| The `Server-Timing` response header | The server's time for one request, in milliseconds (`app;dur=12.3`) | Nothing. Open the browser's network panel |
| The server log | One `slow request` line for each request of one second or longer, with its route, status, milliseconds and bytes | Nothing |
| `GET /metrics` | Every metric below, in the Prometheus text format | `server.metrics_addr` and a scraper |

The header separates the server from the network. A request that takes
600 ms in the browser with `app;dur=20` is slow on the way, not in Humagen.

## Turn the listener on

Set `server.metrics_addr` in the spec, or pass `-metrics-addr`:

```sh
humagenctl serve -metrics-addr=127.0.0.1:9090
curl -s http://127.0.0.1:9090/metrics
```

The listener serves `/metrics` and nothing else. It asks for no sign-in, so
give it an address only the scraper reaches: loopback, or a pod port that a
network policy opens to the collector alone. The API listener never serves
metrics. A worker (`-role=worker`) serves them too: its statements and its
connection pool.

On Kubernetes with the chart, pass the flag through `extraArgs`:

```yaml
extraArgs: ["-metrics-addr=0.0.0.0:9090"]
```

On GKE, managed collection scrapes the port once a `PodMonitoring` names it:

```yaml
apiVersion: monitoring.googleapis.com/v1
kind: PodMonitoring
metadata: {name: humagen}
spec:
  selector: {matchLabels: {app.kubernetes.io/name: humagen}}
  endpoints: [{port: 9090, interval: 30s}]
```

## Requests

A request is named by the pattern that routed it, such as
`GET /api/v1/runs/{id}`. The path is never a label, so an id never is. A request
no pattern matched is `unmatched`.

| Metric | Type | Labels | Meaning |
|--------|------|--------|---------|
| `humagen_http_requests_total` | counter | `route`, `code` | Requests answered |
| `humagen_http_request_duration_seconds` | histogram | `route` | Arrival to the end of the handler. For an event stream, arrival to its response headers |
| `humagen_http_response_bytes_total` | counter | `route` | Body bytes written, before a proxy compresses them |
| `humagen_http_slow_requests_total` | counter | `route` | Requests of one second or longer. Event streams are left out |
| `humagen_http_legacy_requests_total` | counter | `route`, `successor` | Requests to a deprecated legacy `/api` route, by its pattern and its `/api/v1` successor ([Versions and deprecation](../api/index.md#versions-and-deprecation)). Each route is also logged once a minute at most |
| `humagen_http_requests_in_flight` | gauge | | Requests being handled now |
| `humagen_http_event_streams_open` | gauge | | Event streams open now |

## The database

With `-state=postgres`, the stores, the run queue and the bus share one
connection pool, so these count every statement the process sends.

| Metric | Type | Labels | Meaning |
|--------|------|--------|---------|
| `humagen_db_statements_total` | counter | `op`, `table`, `namespace` | Statements sent. `op` is the verb. `namespace` is the store, for the state table only |
| `humagen_db_statement_duration_seconds` | histogram | `op`, `table` | Sending a statement to reading its last row. A batch is one observation with `op="batch"` |
| `humagen_db_statement_errors_total` | counter | `op`, `table` | Statements that failed. Finding no row is not a failure |
| `humagen_db_pool_connections` | gauge | `state` | `acquired`, `idle` and `max` |
| `humagen_db_pool_acquires_total` | counter | | Connections handed out |
| `humagen_db_pool_waits_total` | counter | | Times a caller waited because every connection was in use |
| `humagen_db_pool_acquire_seconds_total` | counter | | Time callers spent getting a connection |

A label whose value comes from data (a namespace, a table read from a
statement) takes at most 256 values. Later ones are counted under `other`.

The process also reports the Go runtime (`go_*`) and itself (`process_*`):
goroutines, heap, garbage collection pauses, CPU seconds and open files.

## Model calls

Each model the spec declares, or a workspace sets up, reports a call that
failed after its retries. A turn with a fallback model then moves on to the
next one, so this is where a broken credential shows: a model with a
workload identity has no Health check.

| Metric | Type | Labels | Meaning |
|--------|------|--------|---------|
| `humagen_model_call_failures_total` | counter | `provider`, `kind` | Model calls that failed after their retries |

`provider` is the model's declared name, at most 256 values. `kind` is
the Humagen SDK's error kind, such as `auth`, `rate_limit`, `unavailable` or
`permanent`. A call the caller stopped is not counted.

A refused workload identity exchange reports the cause: `auth` when the
provider refuses the identity (400 `invalid_grant`, 401, 403), `rate_limit`
for 429, and `unavailable` for a timeout, a 408, a 5xx, an OpenAI
`temporarily_unavailable` or `server_error`, or an unreachable metadata
server. A metadata server 400, and other statuses, stay `permanent`. Fix
`auth` in the issuer and federation rule, not in Humagen.

Each failure is also logged at Warn:

```text
level=WARN msg="model call failed; a turn with a fallback model moves on to it" provider=claude model=claude-sonnet-5-5 kind=permanent
```

The line names the provider, the model and the kind. It never carries the
error's text, which can quote the provider's answer.

## The browser

The console measures itself in each tab and tells the server
(`POST /api/v1/vitals`). One report covers one page a tab showed. It leaves
when a change of screen begins, when the tab is hidden, and once a minute while a
page stays on view. It is a beacon, so it never holds a screen up.

`page` is the name of the console page's route (`new` for Home, `sessions`,
`conversation`),
never its address. No person and no tenant is in these metrics.

| Metric | Type | Labels | Meaning |
|--------|------|--------|---------|
| `humagen_web_load_seconds` | histogram | `page`, `mark` | A load of the console. `mark` is `ttfb` (the document's first byte) or `lcp` (largest contentful paint) |
| `humagen_web_layout_shift` | histogram | `page` | Cumulative layout shift while the page was on view. No unit |
| `humagen_web_screen_change_seconds` | histogram | `page` | A press that changes the screen, to the first frame of the next screen. `page` is the one arrived at |
| `humagen_web_interactions_total` | counter | `page` | Presses, clicks and keys |
| `humagen_web_slow_interaction_seconds` | histogram | `page` | A press, click or key to its next frame, for those of 40 ms or more |
| `humagen_web_long_tasks_total` | counter | `page` | Tasks that held the main thread for 50 ms or more |
| `humagen_web_long_task_seconds_total` | counter | `page` | Their time |
| `humagen_web_api_requests_total` | counter | | API requests as browsers counted them |
| `humagen_web_api_seconds_total` | counter | | Their time to the first byte as browsers saw it |
| `humagen_web_api_server_seconds_total` | counter | | The server's part of that, from `Server-Timing` |
| `humagen_web_reports_total` | counter | | Reports taken |

A browser is not trusted. A report that names no page is refused, a value
past its bound is cut to the bound, and a report holds at most 50 slow
interactions.

## Queries

How long a change of screen holds the screen, by the page arrived at:

```promql
histogram_quantile(0.75,
  sum by (page, le) (rate(humagen_web_screen_change_seconds_bucket[30m])))
```

The share of presses that took 200 ms or more to show:

```promql
1 - (sum(rate(humagen_web_slow_interaction_seconds_bucket{le="0.2"}[30m]))
  + sum(rate(humagen_web_interactions_total[30m])) - sum(rate(humagen_web_slow_interaction_seconds_count[30m])))
  / sum(rate(humagen_web_interactions_total[30m]))
```

The network's share of the time browsers wait on the API. Near 1, the
server is fast and the way to it is slow:

```promql
1 - rate(humagen_web_api_server_seconds_total[30m]) / rate(humagen_web_api_seconds_total[30m])
```

API requests for each page shown. A page should need a handful:

```promql
rate(humagen_web_api_requests_total[30m]) / rate(humagen_web_reports_total[30m])
```

The slowest routes, by 95th percentile over five minutes:

```promql
topk(10, histogram_quantile(0.95,
  sum by (route, le) (rate(humagen_http_request_duration_seconds_bucket[5m]))))
```

Statements per request, for the whole server. A read should cost tens, not
thousands:

```promql
sum(rate(humagen_db_statements_total[5m])) / sum(rate(humagen_http_requests_total[5m]))
```

Which store the statements go to:

```promql
topk(10, sum by (namespace, op) (rate(humagen_db_statements_total{namespace!=""}[5m])))
```

What an idle server sends. With nobody signed in, this is the cost of the
background loops:

```promql
sum by (op, table) (rate(humagen_db_statements_total[5m]))
```

Callers waiting for a connection. Above zero for long, the pool is too small
or statements are too many:

```promql
rate(humagen_db_pool_waits_total[5m])
```

## Time one read against a seeded database

To time a read path with a realistic volume, seed a throwaway database and
start a server on it:

```sh
HUMAGEN_PERF_SEED_URL='postgres://...' go test ./internal/httpapi -run 'TestSeedPerfDatabase$' -count=1 -timeout 30m
HUMAGEN_POSTGRES_URL='postgres://...' humagenctl serve -auth=dev -state=postgres -metrics-addr=127.0.0.1:9090
```

Ask for one path, then read `humagen_db_statements_total` and the path's
`Server-Timing` header. `internal/httpapi/perf_read_test.go` pins the
statement counts of the reads that have a budget.
