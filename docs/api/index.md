# Use the API

The console and the Slack app work through one HTTP API. A script, a service
or another agent can do everything they do. The
[API reference](reference/) lists every route with its permission, request,
response and a request sample.

| To | Read |
|----|------|
| Call a route from a script or a service | This page, then the [API reference](reference/) |
| Follow what an agent does while it works | [Events](events.md) |
| Start and continue conversations | [Conversations](conversations.md) |
| Call the API from TypeScript | [TypeScript client](client.md) |
| Manage the workspace from an AI tool | [The Humagen MCP](../ai/mcp.md) |
| Let an agent outside Humagen send tasks | [Agent2Agent](../ai/a2a.md) |

## Base URL

A local server answers at `http://127.0.0.1:8080`. A deployment answers at its
`server.public_url`. Every route is under `/api/v1`, apart from the stable
routes in [Versions and deprecation](#versions-and-deprecation). The contract is
[`api/openapi.yaml`](https://github.com/urmzd/humagen/blob/main/api/openapi.yaml)
(OpenAPI 3.2). Download it from [`/api/openapi.yaml`](openapi.yaml) on this
site to generate a client in another language.

## Versions and deprecation

The major version is the first segment after `/api`: `/api/v1`
([RFC 0022](https://github.com/urmzd/humagen/blob/main/docs/rfcs/0022-api-conventions.md)).
Within v1 a change only adds. A breaking change needs `/api/v2`. v1 is
provisional until the consolidation that RFC 0022 plans: until then, four
`sessions` routes take a `view` that answers as the thread or message route
they merged.

These routes keep their URL, have no version and are never deprecated. A
caller outside Humagen holds each one.

| Route | Why it stays |
|-------|--------------|
| `POST /api/connections/{provider}/callback` | Registered with an OAuth provider |
| `POST /api/a2a` | The Agent2Agent endpoint |
| `POST /api/mcp` | The MCP endpoint |
| `GET /api/discovery` | Read by outside agents |
| `GET /api/health` | Read by monitors |
| `/auth/*`, `/healthz`, `/readyz`, `/.well-known/agent-card.json` | Sign-in, probes and discovery, outside `/api` |

Every route the server answered under `/api` before `/api/v1` still answers,
as a deprecated alias of its successor. The contract does not list the
aliases. Each answer from one carries three headers:

```http
Deprecation: @1797120000
Sunset: Fri, 11 Jun 2027 00:00:00 GMT
Link: </api/v1/sessions/s_abc?view=thread>; rel="successor-version", <https://docs.withhumagen.com/api/#versions-and-deprecation>; rel="deprecation"
```

1. `Deprecation` is the day the alias was deprecated, 2026-12-13
   ([RFC 9745](https://www.rfc-editor.org/rfc/rfc9745)).
2. `Sunset` is the earliest day it may stop answering, 180 days later
   ([RFC 8594](https://www.rfc-editor.org/rfc/rfc8594)).
3. `Link` names the v1 route to call instead.

Most aliases only lose the `/v1`. The renamed ones are listed in
[`legacy_routes.go`](https://github.com/urmzd/humagen/blob/main/internal/httpapi/legacy_routes.go)
and RFC 0022. Move to the successor before the Sunset date. The server counts
the calls to each alias in `humagen_http_legacy_requests_total`.

## Authenticate

| Caller | Credential |
|--------|------------|
| A local server with development sign-in (`make dev`, `-auth=dev`) | None. Every request is the same admin. The server refuses this mode off loopback. |
| A browser | The `humagen_session` cookie that sign-in at `/auth/login` sets. |
| A person on the command line | An OIDC access token from your identity provider: `Authorization: Bearer <token>`. With primary sign-in, roles come from grants to the verified person ID. |
| A machine | An OIDC client-credentials access token. It may do exactly what its `humagen:<permission>` scopes allow. |

Humagen issues no API keys of its own. Get the access token from the identity
provider that `auth.oidc` names. Its audience must be `auth.oidc.audience`.
An ID token is refused. The `humagenctl` command line reads its token from
`HUMAGEN_TOKEN`.

To try sign-in on your machine, run `make dev-signin`. It starts a loopback
identity provider with test people. See
[Sign in locally](../reference/authorization.md#sign-in-locally).

### Authenticate a machine

A machine sends an OIDC access token issued for the API audience by
client credentials: `Authorization: Bearer <token>`. It has no role. It may do
exactly what the `humagen:<permission>` scopes on its token allow, and its
workspace comes from the token's tenant claim. Each operation's `x-permission`
in the [API reference](reference/) names the scope it needs.

A Slack surface needs at least `humagen:agents:read`, `humagen:runs:read`,
`humagen:runs:write` and `humagen:billing:read`, plus the write scope for each
inbox action it offers. The Slack app's Home lists a mapped person's projects,
which takes `humagen:projects:read` too. An app run as a client
(`HUMAGEN_CLIENT`) reads its client and its bindings, which takes
`humagen:clients:read`. It also catches up on each bound project's
announcements in the project's inbox, which takes `humagen:projects:read`.
Without it, release notes and announcements made while the app was away never
reach Slack. See [security](../architecture/security.md) to set up the
identity provider.

## Make a first call

Start a local server with `make dev`, then ask who you are:

```sh
curl -s http://127.0.0.1:8080/api/v1/me
```

Against a deployment, send your token:

```sh
curl -s -H "Authorization: Bearer $HUMAGEN_TOKEN" https://humagen.example.com/api/v1/me
```

Start a run. The server answers `202 Accepted` with the run, and its `id`:

```sh
curl -s -X POST http://127.0.0.1:8080/api/v1/runs \
  -H 'Content-Type: application/json' \
  -d '{"agent": "humagen", "text": "What can you help me do?"}'
```

Follow the run's events as they happen. Each event is one `data:` line of
server-sent events:

```sh
curl -sN "http://127.0.0.1:8080/api/v1/events?run=RUN_ID"
```

The agent needs a model. Without one the run fails with
`@humagen needs a model provider`. Enable a provider in **Settings › Model
providers**, or with the `set_model_provider` tool of the
[Humagen MCP](../ai/mcp.md).

Send `Idempotency-Key` with `POST /api/v1/runs` to make a retry safe. A second
request with the same key from the same caller joins the run the first one
started.

## Errors

An error is [RFC 9457](https://www.rfc-editor.org/rfc/rfc9457) problem
details, sent as `application/problem+json`:

```json
{
  "type": "https://docs.withhumagen.com/api/problems/#invalid_json",
  "title": "Bad Request",
  "status": 400,
  "detail": "request body is not the expected JSON",
  "code": "invalid_json",
  "error": "request body is not the expected JSON"
}
```

- `code` says which failure it is. Act on it, not on the words.
- A code always comes with the same status, and it does not change.
- `detail` is the words to show a person. They can change.
- `type` is the code's entry on the [problem types](problems.md) page, which
  says what each code means.
- `error` is the same as `detail`. It stays for older clients. New code
  reads `detail`.

A failure with no kind of its own has the code of its status:

| Status | Code | Means |
|--------|------|-------|
| `400` | `invalid_request` | The request is not valid. `detail` says why |
| `401` | `unauthorized` | No credential, or one that is not valid |
| `403` | `forbidden` | A rule refuses the action |
| `404` | `not_found` | No such object, or one the caller may not see |
| `409` | `conflict` | The request conflicts with the current state |
| `413` | `request_too_large` | The body is larger than the route accepts |
| `429` | `too_many_requests` | A cap on how many, or how fast, was reached |
| `500` | `internal_error` | A failure on the server. It is logged |
| `503` | `unavailable` | The server cannot do it now. Try again |

Other codes name the kind. Some you may act on are below. The
[problem types](problems.md) page lists them all.

| Code | Status | Means |
|------|--------|-------|
| `invalid_json` | `400` | The body is not JSON, or it has a field the route does not know |
| `permission_required` | `403` | The caller lacks the route's permission. `detail` names it |
| `version_conflict` | `409` | It changed since you read it. Read it again and retry |
| `already_exists` | `409` | An object with that name exists |
| `policy_limit`, `room_limit` | `429` | A limit refused a run |
| `spend_limit` | `402` | A money limit refused a run |
| `no_such_route` | `404` | No route serves that path |

Another workspace's object answers `404`, never `403`. A run that a limit
refused is a `Refusal`. It adds the `limit`, what is `remaining`, the
`policy` and when it `resets_at`.

A browser that sends a state-changing request from another origin gets a
`403` with code `cross_origin_refused`. The request does not reach a
handler. Bearer callers are not browsers and are not affected.

## Lists and paging

Each list route has its own `limit`, with a default and a cap that the
[API reference](reference/) gives. A list that pages answers with `next`, an
opaque cursor or `null`. Send it back as `before` to read the next page.
A few routes take `after` or `page` instead. The reference names the
parameters of each route.

## Limits

- A request body is at most 1 MiB, except on routes that take uploads, which say their own limit.
- A person posts at most 30 thread messages a minute, and a project takes at
  most 120, unless the deployment sets other limits in `rooms`
  ([configuration](../reference/spec.md#rooms)). A post over that answers `429`.
- A conversation starts at most 600 runs a minute, and a person has at most 25
  runs in flight. The deployment sets both in `rooms`
  ([configuration](../reference/spec.md)). Both answer `429`, and the
  conversation's rate sends `Retry-After`.
- Spend and run limits are policies. A run they refuse answers `402` or `429`
  with a `Refusal`. See [Permissions](../reference/authorization.md).

## Clients

[`@humagen/client`](client.md) is the TypeScript client, generated from the
contract. For another language, generate a client from
[`openapi.yaml`](openapi.yaml), or call the routes directly as above.
