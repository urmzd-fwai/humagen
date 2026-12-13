# API conventions and `/api/v1`

Status: rules 1 to 6, 27 and 28 are built by the versioning pull request, with the rename map and its 8 method changes. The other rules are proposed.

Checked in code on `origin/main` (v0.290.0, `3ebe1f0a5`) on 2026-12-12. Every count in "Current state" comes from the route registrations in `internal/httpapi/*.go` and from `api/openapi.yaml` at that commit, before `/api/v1`. The rename map is [`0022-rename-map.tsv`](0022-rename-map.tsv), beside this file, and `internal/httpapi/legacy_routes.go` is made from it.

## Summary

The Humagen HTTP API has 463 registered routes. 448 are under `/api`, on 348 paths, with 68 top-level segments. The contract lists 460 of them, and a test keeps the contract and the server in step. The paths are clean kebab-case, and JSON is almost all snake_case.

The API breaks current practice in five places that matter most:

1. **One conversation has three APIs.** `/api/threads` (38 routes), `/api/sessions` (26) and `/api/messages` (10) all act on one record with one id.
2. **The polled notifications read writes.** `GET /api/me/notifications` reconciles deliveries on every call. The console calls it every 5 s, and it takes 2 to 4.7 s in production.
3. **Nothing is conditional.** No route reads `If-Match` or `If-None-Match`. Writes carry a version in the body under 5 different names, and every `/api` answer is `no-store`.
4. **Lists do not page.** 51 of 76 list operations have no page parameter and no cursor in the answer.
5. **Status codes say the wrong thing.** 48 operations answer 201, and none sends `Location`. 401 has no `WWW-Authenticate`. 13 error mappings send 429 for count, capacity or concurrency limits, and 1 site sends `Retry-After` with a 429.

This RFC sets 29 rules, each from a named source. It puts the cleaned API under `/api/v1`. It keeps `/api/*` as a deprecated alias that sends `Deprecation`, `Sunset` and a successor `Link`. Five outside-caller routes and the routes outside `/api` keep their URLs. The rename map moves 49 routes to a new path and changes the method of 8.

```mermaid
flowchart LR
  L["/api/* (legacy alias)"] -->|Deprecation, Sunset, Link successor-version| V["/api/v1/* (canonical)"]
  S["Stable: /api/a2a, /api/mcp, /api/discovery, /api/health, /api/connections/{provider}/callback, /auth/*"] --- V
  V --> C["api/openapi.yaml lists v1 only"]
  C --> G["packages/client regenerated"]
```

## Rules

Each rule is MUST or SHOULD in the sense of RFC 2119. A source in the last column was read for this RFC on 2026-12-12.

### Naming and paths

| # | Rule | Level | Source |
|---|------|-------|--------|
| 1 | Paths use lowercase kebab-case segments. | MUST | Zalando #129; Azure guidelines, URLs |
| 2 | A collection segment is a plural noun. A singleton sub-resource is a singular noun. | MUST | AIP-122; Zalando #134 |
| 3 | One resource has one canonical path. A second path to the same resource is a deprecated alias, never a peer. | MUST | AIP-122 (names are unique); AIP-121 |
| 4 | Nest at most 3 collection levels. A path has at most 6 segments after `/api/v1`, plus one trailing custom-method or representation segment (`content`, `raw`, `stream`). | SHOULD (levels), MUST (segments) | Zalando #147 ("<= 3 sub-resource levels") |
| 5 | A custom method is `POST /{collection}/{id}/{verb}`, or `GET` when it only reads. Use one only when no standard method fits. | MUST | AIP-136; Azure guidelines, Performing an Action |
| 6 | No verb is a top-level segment. A custom method hangs off a resource or a collection. | MUST | Zalando #141; AIP-136 |

### Methods

| # | Rule | Level | Source |
|---|------|-------|--------|
| 7 | GET and HEAD are safe. They change no state and spend nothing. Audit logging of the read is allowed. | MUST | RFC 9110 §9.2.1 |
| 8 | PUT replaces the whole target. An absent field is cleared or set to its default, never kept. A write-only secret is the one exception. | MUST | RFC 9110 §9.3.4; Azure guidelines, Resource Schema & Field Mutability |
| 9 | A partial update is PATCH. Its body SHOULD be JSON Merge Patch (`application/merge-patch+json`): absent keeps, `null` clears. | MUST (PATCH), SHOULD (merge patch) | RFC 5789 §2; RFC 7396 §2; AIP-134; Zalando #148 |
| 10 | DELETE takes no body. It answers 204, or 200 with the resource that remains. | MUST | RFC 9110 §9.3.5, §15.3.5; AIP-135 |

### Status codes and errors

| # | Rule | Level | Source |
|---|------|-------|--------|
| 11 | A create answers 201 with `Location` set to the new resource. | MUST | RFC 9110 §15.3.2; Zalando #150 |
| 12 | Work that goes on after the answer is 202, with `Location` set to its status resource and `Retry-After` while it is not done. For agent work the status resource is the run. | MUST | RFC 9110 §15.3.3, §10.2.3; AIP-151; Azure guidelines, Long-Running Operations |
| 13 | 400 for content the route refuses. 409 for a conflict with current state, including a count or capacity limit. 412 when a precondition is false. 428 when a required precondition is missing. 422 only for valid content that cannot be processed. | MUST | RFC 9110 §15.5.1, §15.5.10, §15.5.13, §15.5.21; RFC 6585 §3 |
| 14 | 401 sends `WWW-Authenticate`. 403 means the caller lacks a permission, and nothing else. Another tenant's object stays 404. | MUST | RFC 9110 §15.5.2, §11.6.1, §15.5.4 |
| 15 | 429 is only for too many requests in a time window. Every 429 sends `Retry-After`. | MUST | RFC 6585 §4; RFC 9110 §10.2.3; Zalando #153 |
| 16 | An error is a problem details object (`application/problem+json`) with a stable `code` extension member. | MUST | RFC 9457 §3, §3.1, §3.2; Zalando #176 |

### Concurrency and caching

| # | Rule | Level | Source |
|---|------|-------|--------|
| 17 | A mutable resource answers a strong `ETag`. PUT, PATCH and DELETE take `If-Match`. A mismatch is 412. A route that holds a version today requires `If-Match` or the body version, and 428 answers neither. | MUST | RFC 9110 §8.8.3, §13.1.1, §13.2.2; RFC 6585 §3; AIP-154; Zalando #182 |
| 18 | A read that clients poll answers `ETag` and `Cache-Control: private, no-cache`, and answers 304 when `If-None-Match` matches. | SHOULD | RFC 9110 §13.1.2, §15.4.5; RFC 9111 §5.2.2.4, §5.2.2.7 |

### Collections

| # | Rule | Level | Source |
|---|------|-------|--------|
| 19 | Every list pages from its first release. It takes `limit` and an opaque `cursor`, and answers `next`, `null` at the end. The item array is named after the collection. | MUST | AIP-158; AIP-132; Zalando #160 |
| 20 | One query name per filter concept across routes: `q` for text, `project`, `agent`, `state` for a lifecycle, `since` and `until` for a time range, `order_by` for a sort. | SHOULD | AIP-132; AIP-160 |

### Data

| # | Rule | Level | Source |
|---|------|-------|--------|
| 21 | JSON property names are snake_case. A protocol body (AG-UI, MCP, A2A) keeps its protocol's names. | MUST | Zalando #118 |
| 22 | A timestamp is an RFC 3339 `date-time` string in UTC with `Z`. Its name ends in `_at`. | MUST | RFC 3339 §5.6; Zalando #169 |
| 23 | An id is an opaque string. A new kind of id uses `<kind>_<random>`. Old ids stay valid. | SHOULD | AIP-122 |

### Retries, limits and streams

| # | Rule | Level | Source |
|---|------|-------|--------|
| 24 | A POST that starts agent work or creates a resource takes `Idempotency-Key` (an sf-string). The key is scoped to the caller and to the body's fingerprint. Reuse with another body is 422. A retry while the first request runs is 409. The retention is published. | MUST | draft-ietf-httpapi-idempotency-key-header-09 §2.1 to §2.7; Zalando #229, #230; AIP-155 |
| 25 | A rate-limited route sends `RateLimit` and `RateLimit-Policy`. | SHOULD | draft-ietf-httpapi-ratelimit-headers-12 §2, §3, §5 |
| 26 | An event stream names every event with `event:`, sends `id:` on every event, and resumes from `Last-Event-ID`. | MUST | WHATWG HTML §9.2.1, §9.2.4, §9.2.6 |

### Versioning and the contract

| # | Rule | Level | Source |
|---|------|-------|--------|
| 27 | The major version is the first path segment after `/api`: `/api/v1`. Within a major version, a change only adds. A breaking change needs `/api/v2`. | MUST | AIP-185; AIP-180 |
| 28 | A deprecated route sends `Deprecation` (a structured Date, `@<epoch>`), `Sunset` (an HTTP-date, never earlier than the Deprecation date) and `Link` with `rel="successor-version"` and `rel="deprecation"`. | MUST | RFC 9745 §2.1, §3, §4; RFC 8594 §3; RFC 5829 §3.6; Zalando #189 |
| 29 | The contract lists every route, each with a unique operationId, a tag, a summary and an example for each body. | MUST | OpenAPI 3.1.1 §4.8.10.1 (operationId unique; the same rule in 3.2) |

## Current state

How the counts were made: a script read every `mux.HandleFunc` pattern in `internal/httpapi` (463 routes) and every operation in `api/openapi.yaml` (460). Handlers were read by hand where a count needs judgment. Redocly CLI 2.63.0, the version `make spec-lint` pins, ran the proposed rules against today's spec.

| # | State | Count | Examples |
|---|-------|-------|----------|
| 1 | Compliant | 0 violations in 348 `/api` paths | `paths-kebab-case` passes |
| 2 | 1 violation | `/api/agent-controls` is a singleton in the plural | `internal/httpapi/server.go:140` |
| 3 | Violated | 74 conversation routes over one resource; 2 same-handler duplicates | See "One conversation, three APIs"; `GET /api/agent-hues` and `GET /api/project-agent-hues` (`server.go:189`, `:198`); `GET /api/project-forks/{name}` beside `POST /api/projects/{name}/fork` (`server.go:196`, `:197`) |
| 4 | 1 violation | Deepest path has 9 segments after `/api` | `POST /api/clients/{id}/repositories/{owner}/{repo}/context/skills/{name}/import` (`github_repos.go:25`) |
| 5 | Mostly compliant | 86 routes end in a verb: 82 POST, 3 GET, 1 DELETE. 2 are creates in disguise | `POST /api/threads/{id}/fork` (`threads.go:27`); `POST /api/messages/{id}` posts to an item (`messages.go:20`) |
| 6 | 2 violations | Top-level verbs | `GET /api/find-help` (`projects.go:34`); `GET /api/join` (`server.go:286`); also `GET /api/access/explain` (`server.go:174`) |
| 7 | 3 violations | GETs that write or spend | `GET /api/me/notifications` writes deliveries (`internal/platform/notifications.go:127`, `pkg/notifications/notifications.go:287`); `GET /api/join` asks each agent's model (`server.go:1173` to `:1178`); `GET /api/me` records a waiting person (`internal/platform/readiness.go:296`) |
| 8 | Violated | Of 20 PUT handlers read: 8 partial or delta, 1 action, 11 whole | See "PUT sample" |
| 9 | Violated | 6 PATCH operations; 0 take merge patch | `PATCH /api/corpora/{name}`; `PATCH /api/model-providers/{name}` |
| 10 | Compliant | 44 DELETE: 37 answer 204, 7 answer 200 with what remains; 0 take a body | `DELETE /api/threads/{id}/archive` answers the thread |
| 11 | Violated | 48 operations answer 201; 0 send `Location`. 5 creates answer 200 | `POST /api/agent-setups` (`agent_setup.go:12`); `POST /api/source-link-rules` (`source_rules.go:13`); `POST /api/sessions/{id}/people` (`sessions.go:36`) |
| 12 | Violated | 8 operations answer 202; 0 send `Location` or `Retry-After` | `POST /api/runs` (`server.go:1109`); `POST /api/evals/{name}/run`; `POST /api/projects/{name}/fork` |
| 13 | Violated | 409 on 145 operations; 412: 0; 428: 0; 422: 3 | Version mismatches answer 409 (`server.go:1552`); count limits answer 429 (rule 15) |
| 14 | Violated | 401 documented on 451 operations; `WWW-Authenticate`: 0 | `server.go:409`; call depth, fan-out, budget and busy answer 403 (`server.go:1737`) |
| 15 | Violated | 429 documented on 30 operations; 13 mappings use it for counts, capacity or concurrency; `Retry-After` on 429 at 1 site | `server.go:1588` to `:1702` (11 lines), `threads.go:414`, `voice_live.go:121`; only the room rate sends it (`billing.go:311`); the post rate does not (`threads.go:416`) |
| 16 | Violated | 358 `fail()` calls answer `{"error": ...}`; `code` on 2 errors; problem details: 0 | `server.go:1848`, `:1855`, `:1861`. A parallel PR moves errors to RFC 9457 |
| 17 | Violated | 51 write operations carry a version in the body or query, under 5 names; `If-Match`: 0; 412: 0 | See "Concurrency tokens"; `ETag` is set on 6 file downloads (`artifacts.go:126`), documented on 3, and never compared |
| 18 | Violated | Every `/api` answer is `Cache-Control: no-store`; 304: 0 | `server.go:376`; see "The notifications poll" |
| 19 | Violated | 76 list operations: 51 have no page parameter and no `next` | `GET /api/agents` (`server.go:211`); `GET /api/knowledge/{name}/documents` (`observe.go:65`); `GET /api/runs` stops at 200 rows with no signal (`server.go:976`) |
| 20 | Violated | 0 routes take a sort; `state` on 4 routes and `status` on 2; `from`/`to` on 2 and `since`/`until` on 1 | `GET /api/inbox?state=`, `GET /api/sessions?status=`; `GET /api/audit?from=`, `GET /api/analytics?since=` |
| 21 | 4 violations | 1,200 of 1,207 property names comply; 7 are camelCase, 3 of them AG-UI protocol names | `pkg/images/store.go:102` to `:104`; `internal/platform/session_options.go:26` |
| 22 | Mostly compliant | 204 timestamp properties, all `format: date-time`; names: `_at` 121, `at` 55, other 28 | `warn_at` is an integer percent (`PolicyInput`, `ProjectLimitInput`) |
| 23 | Mixed | 7 id styles | sessions `s_`, threads `th-` (`pkg/threads/threads.go:268`), notes `m_`, images `img_`, API runs `api-r-` (`server.go:1090`), messages `session:message` |
| 24 | Violated | 1 of 151 POST routes takes `Idempotency-Key`, with no fingerprint and no expiry | `server.go:1091`; none on `POST /api/sessions/{id}/messages`, `POST /api/messages`, `POST /api/runs/{id}/retry`, `POST /api/schedules/{name}/run` |
| 25 | Violated | `RateLimit` headers: 0 | |
| 26 | Partly | 3 Humagen streams; 1 has no `id:` and resumes by a query parameter | Compliant: `GET /api/sessions/{id}/stream` (`sessions.go:300`, `:330`). Not: `GET /api/events` sends run events with no `event:` and no `id:`, and resumes by `from` (`server.go:1335` to `:1361`) |
| 27 | Violated | No version prefix | `docs/api/index.md`: "the path has no version prefix" |
| 28 | Violated | 1 route deprecates with `Deprecation: true` and `Warning: 299` | `PUT /api/projects/{name}/experts` (`threads.go:197`, `:198`). RFC 9745 §2.1 needs a Date, and RFC 9111 §5.5 obsoletes `Warning` |
| 29 | Mostly compliant | 460 operations match the server exactly; examples: 0 of 639 bodies | `TestSpecListsExactlyTheRegisteredRoutes` (`openapi_test.go:411`); `info.version` is `0.1.0` while the server is v0.290.0 |

### One conversation, three APIs

| Family | Routes | Same method and path as under `/api/sessions` |
|--------|--------|-----------------------------------------------|
| `/api/threads` | 38 | `GET ""`, `POST ""`, `GET /{id}`, `POST /{id}/messages`, `GET /{id}/memory` |
| `/api/sessions` | 26 | (the reference) |
| `/api/messages` | 10 | `GET ""`, `POST ""`, `GET /{id}`, `GET /{id}/stream`, `POST /{id}/stop` |

The evidence says this is one resource:

1. `docs/architecture/vocabulary.md:12` and `:13`: a session "is the only conversation". A thread is "the storage record of a session", "a session's ID is its thread's ID", and "people never see a thread apart from its session".
2. `Platform.SessionRecord` returns `p.Threads.Get` (`internal/platform/sessions.go:172`). One store holds both, and a conversation from before sessions keeps its `th-` id as a session (`pkg/threads/threads.go:268` to `:277`).
3. `GET /api/messages/{id}` takes "a session id, or a message id (session:message)" and answers the same `AgentSession` as `GET /api/sessions/{id}`.
4. The console picks `POST /api/threads` or `POST /api/sessions` for the same composer (`apps/console/src/api.ts:2791`, `:2792`). It lists from `/api/threads` and reads from `/api/sessions` (`api.ts:2753`, `:2763`).

**Decision:** v1 has one collection, `sessions`. Thread routes move under `/api/v1/sessions/{id}`. The two `memory` routes are different things: the session's notes keep `memory`, and the memory the conversation draws on becomes `memory-use`. `POST /api/v1/messages` stays the one ingress for surfaces, as its tag says. "Session" wins over "thread" because the vocabulary, the docs and the newest routes use it, and "thread" already names side threads.

Other overlaps under rule 3: feedback has 3 forms (`PUT /api/runs/{id}/feedback`, `PUT /api/sessions/{id}/messages/{mid}/feedback`, `POST /api/messages/{id}/feedback`). Stop has 3 (`runs`, `sessions`, `messages`). "Handoff" names two things: work items at `/api/handoffs` and a change of answering agent at `POST /api/sessions/{id}/handoff`. This RFC renames none of these. The consolidation PR decides them.

### The notifications poll

```mermaid
sequenceDiagram
  participant C as Console (every 5 s)
  participant S as GET /api/me/notifications
  participant I as Inbox store
  participant N as Notification store
  C->>S: GET, no validator
  S->>I: up to 5 pages of 100 rows, one lookup per row
  S->>N: Reconcile: write deliveries and cursor
  S-->>C: 200, Cache-Control: no-store
```

The poller is `apps/console/src/notificationDelivery.ts:53`. The read pages the inbox and writes (`internal/platform/notifications.go:90` to `:127`). It breaks rule 7, so rule 18 cannot apply until the write moves off the read path. Draft PR #849 moves the console to inbox events. It does not change the route.

### PUT sample

| Kind | Count | Routes |
|------|-------|--------|
| Partial or delta | 8 | `/api/preferences` (absent `pinned`, `muted`, `personal` kept, `preferences.go:37`); `/api/threads/{id}` (absent `agents`, `project`, `channel` kept, `internal/platform/threads.go:132`); `/api/projects/{name}` (4 fields replaced, 4 kept, `projects.go:469`); `/api/schedules/{name}` (`timezone` kept, `schedules.go:190`); `/api/threads/{id}/participants` (`add` and `remove`, `internal/platform/threads.go:151`); `/api/projects/{name}/channels/{channel}` (`members` is a change, `internal/platform/channels.go:38`); `/api/knowledge/{name}/documents/{id}` (sets `excluded`, `observe.go:773`); `/api/model-providers/{name}` (`native_tools` kept, `server.go:1937`) |
| Action | 1 | `/api/graph/nodes/{id}/owner` (body names an `action`, `internal/platform/graph.go:535`) |
| Whole | 11 | `/api/settings`, `/api/threads/{id}/approval`, `/api/threads/{id}/who-answers`, `/api/threads/{id}/files/content`, `/api/handoffs/{id}`, `/api/projects/{name}/skills`, `/api/projects/{name}/agents`, `/api/agents/{name}/home`, `/api/files/raw`, `/api/clients/{id}` (keeps a home the caller cannot see), `/api/knowledge/{name}/imports/{id}` |

The API has 65 PUT routes and 6 PATCH routes. The other 45 PUT handlers were not read.

### Concurrency tokens

| Name | Write operations | Example |
|------|------------------|---------|
| `version` | 42 | `PUT /api/projects/{name}` |
| `base_version` | 4 | `PUT /api/memory/files/content` |
| `revision` | 3 | `PUT /api/threads/{id}/files/content` |
| `expected_rev` | 2 | `PUT /api/agents/{name}` |
| `agent_revision` | 1 | `PUT /api/agents/{name}/skills` |

A mismatch answers 409 with words that say "reload and try again".

### Paging today

| Shape | List operations |
|-------|-----------------|
| No page parameter, no `next` | 51 |
| `before` and `limit`, answers `next` | 6 |
| `limit` only, no `next` | 6 |
| `after` and `limit`, answers `next` | 3 |
| Other mixes (`before`, `after`, `page`, `more`, `truncated`) | 10 |

Query names in use: `before` (14 operations), `after` (5), `page` (2), `cursor` (0). Answer names: `next` (16), `truncated` (7), `more` (6).

### OpenAPI completeness

The spec and the server match exactly, normalized or not: 460 operations on 360 paths. `TestSpecListsExactlyTheRegisteredRoutes` fails on any difference. The 3 signed webhook routes (`POST /connectors/github`, `POST /connectors/slack`, `POST /connectors/slack/commands`) are left out on purpose. Spec only: none. Server only: none. Every operation has an operationId (unique, camelCase), a tag, a summary and `x-permission`. 280 have a description. 3 are marked deprecated. No body has an example. The file is OpenAPI 3.2.0. The newest published version is 3.2.1.

## Decisions where sources disagree

| Topic | What the sources say | Humagen rule | Reason |
|-------|----------------------|--------------|--------|
| Path casing | Zalando #129: kebab-case. AIP-122: camelCase collection ids. Azure: kebab-case preferred. | kebab-case (rule 1) | All 348 paths comply today. |
| JSON casing | Zalando #118: snake_case. Azure: camelCase. AIP-140: snake_case in proto, JSON mapping left to the API. | snake_case (rule 21) | 1,200 of 1,207 names comply, and the Go tags are snake_case. |
| Custom methods | AIP-136: `/{id}:verb`. Azure: `/{id}:action`. Zalando #141: no verbs, nouns only. | `POST /{id}/{verb}` (rule 5) | Go's ServeMux needs a wildcard to be a full segment, so `{id}:verb` cannot be registered or read by the contract test. Nouns only would force invented names such as "cancellations". |
| Versioning | AIP-185: major version in the path. Azure: `api-version` query parameter. Zalando #114, #115: media type, never the URL. | `/api/v1` (rule 27) | Every client, log and proxy sees the path. The legacy alias is a prefix rule. |
| Update | AIP-134: PATCH, PUT discouraged. Azure: PUT create or replace, PATCH merge patch. Zalando #148: PATCH merge patch preferred. | PUT for whole replacement, PATCH for partial (rules 8, 9) | Singletons and sets (`approval`, `skills`, `members`) are whole replacements today. |
| Paging | AIP-158: `page_token`, `next_page_token`. Azure: `nextLink` with `value`. Zalando #160: cursor. | `limit`, `cursor`, `next` (rule 19) | `next` is already the most common answer field. |
| Stale write | RFC 9110 and Zalando #182: 412. AIP-154: ABORTED. | 412 with `If-Match`; 409 stays for the body version until it goes (rule 17) | HTTP caches and clients know 412. |
| Retry key | Zalando #230: `Idempotency-Key`. AIP-155: `request_id` in the body. Azure: `Repeatability-Request-ID`. | `Idempotency-Key` header (rule 24) | `POST /api/runs` uses it already. Bodies refuse unknown fields, so a header keeps them closed. |
| Errors | Azure: `{"error": {"code", "message"}}`. RFC 9457 and Zalando #176: problem details. | RFC 9457 (rule 16) | A standard media type. The parallel PR keeps `error` as a member. |
| Rate headers | Zalando #153: `Retry-After` or `X-RateLimit-*`. IETF draft-12: `RateLimit`, `RateLimit-Policy`. | IETF draft-12 plus `Retry-After` (rules 15, 25) | The draft is the one on the standards track. |
| Validation status | RFC 9110: 400 for a bad request, 422 for valid content that cannot be processed. Zalando: no rule. | 400 (rule 13) | 270 operations document 400 today. |
| Time names | AIP-142: `_time`. Zalando: no rule. | `_at` (rule 22) | 121 names use `_at` today. |

## Versioning and deprecation plan

**v1.** The cleaned API is `/api/v1/*`. The contract lists v1 and the stable routes only, and says so in its description. The generated client, the console, the Slack app, `humagenctl` and the Go client call v1. `scripts/api-v1-paths.mjs` fails CI on a first-party call to a legacy route.

**Stable routes.** These keep their URL, are not versioned, and send no `Deprecation`. Each one has a caller outside Humagen or a protocol of its own.

| Route | Why it stays |
|-------|--------------|
| `POST /api/connections/{provider}/callback` | Registered with an OAuth provider |
| `POST /api/a2a` | Agent2Agent endpoint; the protocol carries `A2A-Version` |
| `POST /api/mcp` | MCP endpoint; the protocol carries its version |
| `GET /api/discovery` | Read by outside agents |
| `GET /api/health` | Read by monitors |
| `/auth/*` (3 routes) | Registered with the identity provider |
| `/healthz`, `/readyz`, `/.well-known/agent-card.json`, `/go/*`, `/branding/*`, `/agent-marks/*`, `/connectors/*` | Not under `/api`; probes, assets, short links and signed webhooks |

**Legacy alias.** Every other `/api/*` route stays served by the same handler as its v1 successor. One registration helper (`routes`, `internal/httpapi/routes.go`) registers each v1 route and, from the table in `legacy_routes.go`, each legacy route that it succeeds, wrapped to add the headers. Path wildcards keep their names, so a legacy path maps onto its successor as it is; the skill import, whose v1 path has no `{name}`, reads the name from its body on v1 and from its path on the legacy route. A method change applies on v1 only: the legacy route keeps its method.

Where v1 merges routes, each legacy route answers exactly as it did. The four merged `sessions` routes take a `view` until the consolidation picks one shape: no `view` is the session answer, `view=thread` the thread route's, and `view=message` the root message list's. A legacy thread or message route is the successor's handler in its own view. The two hues routes each keep their own permission on the legacy path (`routes.Legacy`); `GET /api/v1/agent-hues` takes either. Every legacy answer carries:

```http
Deprecation: @1797120000
Sunset: Fri, 11 Jun 2027 00:00:00 GMT
Link: </api/v1/sessions/s_abc?view=thread>; rel="successor-version", <https://docs.withhumagen.com/api/#versions-and-deprecation>; rel="deprecation"
```

`Deprecation` is 2026-12-13, the day the versioning PR ships; the constants in `routes.go` move with the merge if it slips. `Sunset` is 180 days later, sent from the start so a client sees it on its first legacy call. RFC 9745 §4 needs Sunset to be no earlier than Deprecation, which this keeps. A Sunset date is a hint: it moves later if the counter below says a caller still needs the alias. Each legacy request is counted in `humagen_http_legacy_requests_total` by route and successor, and logged at INFO at most once a minute per route, with how many calls the line stands for.

**How long the alias lives.** At least 180 days after the deprecation. The Slack app and `humagenctl` ship on their own schedule, and `@humagen/client` users need a release to move. The alias goes only when a counter of legacy calls by route (`humagen_http_legacy_requests_total`) shows no caller other than the console for 30 days. After that, a legacy route answers 410 with a problem body that names its successor for 30 more days, then it is removed.

**v1 is provisional until it freezes.** Between the versioning PR and the consolidation PR, only the merged routes' `view` may change on v1: the consolidation picks one shape and drops `view`. The contract's description says v1 is provisional until then. After the freeze, AIP-180 applies: v1 only adds.

| Day | Legacy `/api/*` | `/api/v1/*` |
|-----|-----------------|-------------|
| T0, versioning PR | Served; `Deprecation`, `Sunset: T0 + 180 days`, successor `Link` | Served, provisional |
| T1, consolidation PR, v1 freezes | Unchanged | Frozen; only additions |
| Sunset, and 30 quiet days | 410 with the successor | Served |
| 30 days later | Removed | Served |

## The rename map for v1

[`0022-rename-map.tsv`](0022-rename-map.tsv) has one row for each of the 463 routes. A route not in the table below only gains the prefix: `/api/X` becomes `/api/v1/X` with the same method.

| Change | Routes |
|--------|--------|
| Prefix only | 388 |
| New path | 49 |
| Same path, new method | 5 |
| Same path, behavior note | 1 |
| Unchanged (stable or outside `/api`) | 20 |
| **Method changes, all rows** | **8** |

Five v1 routes merge 11 legacy routes:

| v1 route | Legacy routes |
|----------|---------------|
| `GET /api/v1/sessions` | `GET /api/sessions`, `GET /api/threads`, `GET /api/messages` |
| `POST /api/v1/sessions` | `POST /api/sessions`, `POST /api/threads` |
| `GET /api/v1/sessions/{id}` | `GET /api/sessions/{id}`, `GET /api/threads/{id}` |
| `POST /api/v1/sessions/{id}/messages` | `POST /api/sessions/{id}/messages`, `POST /api/threads/{id}/messages` |
| `GET /api/v1/agent-hues` | `GET /api/agent-hues`, `GET /api/project-agent-hues` |

Every row whose v1 path or method differs from the prefix rule:

| Legacy | v1 | Reason |
|--------|----|--------|
| `GET /api/access/explain` | `GET /api/v1/me/access` | Verb: the explanation is only ever about the caller, so it is a read under `me` |
| `GET /api/agent-controls` | `GET /api/v1/agent-control` | Singleton named in the plural |
| `PUT /api/agent-controls` | `PUT /api/v1/agent-control` | Singleton named in the plural |
| `POST /api/clients/{id}/repositories/{owner}/{repo}/context/skills/{name}/import` | `POST /api/v1/clients/{id}/repositories/{owner}/{repo}/skill-imports` | Depth: 9 segments. The skill name moves to the body |
| `GET /api/find-help` | `GET /api/v1/help-suggestions` | Top-level verb: the answer is a list of suggestions |
| `PUT /api/graph/nodes/{id}/owner` | `POST /api/v1/graph/nodes/{id}/owner` | Method: the body names an action |
| `GET /api/join` | `POST /api/v1/routing-previews` | Top-level verb; method: it asks each agent, which spends (`server.go:1173`) |
| `PUT /api/knowledge/{name}/documents/{id}` | `PATCH /api/v1/knowledge/{name}/documents/{id}` | Method: the body sets one field, `excluded` |
| `GET /api/messages` | `GET /api/v1/sessions` | Consolidate: lists root sessions; `view=message` until the consolidation |
| `GET /api/messages/{id}` | `GET /api/v1/messages/{id}` | Behavior, later: v1 takes a message id only. A session id reads `GET /api/v1/sessions/{id}`. The versioning PR keeps today's behavior |
| `POST /api/messages/{id}` | `POST /api/v1/messages/{id}/children` | POST to an item: follow-ups are created in the message's children |
| `PUT /api/preferences` | `PATCH /api/v1/preferences` | Method: absent `pinned`, `muted` and `personal` are kept |
| `GET /api/project-agent-hues` | `GET /api/v1/agent-hues` | Duplicate: same handler and parameters (`agentcolors.go:12`); only the permission differs |
| `GET /api/project-forks/{name}` | `GET /api/v1/projects/{name}/fork` | One path: the caller's fork of the project, started by `POST /api/v1/projects/{name}/fork` |
| `PUT /api/projects/{name}` | `PATCH /api/v1/projects/{name}` | Method: 4 fields are kept when absent. v1 clears a field only on `null` |
| `PUT /api/projects/{name}/channels/{channel}` | `PATCH /api/v1/projects/{name}/channels/{channel}` | Method: `members` is a change, not a list |
| `POST /api/sessions/{id}/people` | `POST /api/v1/sessions/{id}/participants` | Duplicate: adds one participant, as the participants route does |
| `GET /api/threads` | `GET /api/v1/sessions` | Consolidate: the filters `origin`, `standing`, `channel` and `within` join the session list; `view=thread` until the consolidation |
| `POST /api/threads` | `POST /api/v1/sessions` | Consolidate: `channel`, `visibility`, `title`, `default`, `agents` and `mode` join `SessionInput`. A surface posts to `POST /api/v1/messages`; `view=thread` until the consolidation |
| `GET /api/threads/{id}` | `GET /api/v1/sessions/{id}` | Consolidate: the turn page (`before`, `limit`) joins the session view; `view=thread` until the consolidation |
| `PUT /api/threads/{id}` | `PATCH /api/v1/sessions/{id}` | Consolidate; method: absent `agents`, `project` and `channel` are kept |
| `PUT /api/threads/{id}/approval` | `PUT /api/v1/sessions/{id}/approval` | Consolidate |
| `DELETE /api/threads/{id}/archive` | `DELETE /api/v1/sessions/{id}/archive` | Consolidate |
| `POST /api/threads/{id}/archive` | `POST /api/v1/sessions/{id}/archive` | Consolidate |
| `POST /api/threads/{id}/artifacts` | `POST /api/v1/sessions/{id}/artifacts` | Consolidate |
| `POST /api/threads/{id}/bring-back` | `POST /api/v1/sessions/{id}/bring-back` | Consolidate |
| `GET /api/threads/{id}/files` | `GET /api/v1/sessions/{id}/files` | Consolidate |
| `GET /api/threads/{id}/files/conflict` | `GET /api/v1/sessions/{id}/files/conflict` | Consolidate |
| `DELETE /api/threads/{id}/files/content` | `DELETE /api/v1/sessions/{id}/files/content` | Consolidate |
| `GET /api/threads/{id}/files/content` | `GET /api/v1/sessions/{id}/files/content` | Consolidate |
| `PUT /api/threads/{id}/files/content` | `PUT /api/v1/sessions/{id}/files/content` | Consolidate |
| `GET /api/threads/{id}/files/history` | `GET /api/v1/sessions/{id}/files/history` | Consolidate |
| `POST /api/threads/{id}/files/publish` | `POST /api/v1/sessions/{id}/files/publish` | Consolidate |
| `GET /api/threads/{id}/files/raw` | `GET /api/v1/sessions/{id}/files/raw` | Consolidate |
| `POST /api/threads/{id}/files/restore` | `POST /api/v1/sessions/{id}/files/restore` | Consolidate |
| `POST /api/threads/{id}/fork` | `POST /api/v1/sessions/{id}/forks` | Consolidate; verb: a fork is created in the collection that GET lists |
| `GET /api/threads/{id}/forks` | `GET /api/v1/sessions/{id}/forks` | Consolidate |
| `PATCH /api/threads/{id}/marks` | `PATCH /api/v1/sessions/{id}/marks` | Consolidate |
| `GET /api/threads/{id}/memory` | `GET /api/v1/sessions/{id}/memory-use` | Consolidate; name clash: `memory` is the session's notes |
| `POST /api/threads/{id}/messages` | `POST /api/v1/sessions/{id}/messages` | Consolidate: the same operation as the session route; `view=thread` until the consolidation |
| `PUT /api/threads/{id}/participants` | `PATCH /api/v1/sessions/{id}/participants` | Consolidate; method: the body adds and removes |
| `GET /api/threads/{id}/placement` | `GET /api/v1/sessions/{id}/placement` | Consolidate |
| `POST /api/threads/{id}/publication` | `POST /api/v1/sessions/{id}/publication` | Consolidate |
| `GET /api/threads/{id}/reactions` | `GET /api/v1/sessions/{id}/reactions` | Consolidate |
| `PUT /api/threads/{id}/reactions` | `PUT /api/v1/sessions/{id}/reactions` | Consolidate |
| `GET /api/threads/{id}/sandboxes` | `GET /api/v1/sessions/{id}/sandboxes` | Consolidate |
| `POST /api/threads/{id}/sandboxes/commands` | `POST /api/v1/sessions/{id}/sandboxes/commands` | Consolidate |
| `GET /api/threads/{id}/scratchpads` | `GET /api/v1/sessions/{id}/scratchpads` | Consolidate |
| `POST /api/threads/{id}/scratchpads` | `POST /api/v1/sessions/{id}/scratchpads` | Consolidate |
| `DELETE /api/threads/{id}/scratchpads/{pad}` | `DELETE /api/v1/sessions/{id}/scratchpads/{pad}` | Consolidate |
| `GET /api/threads/{id}/scratchpads/{pad}` | `GET /api/v1/sessions/{id}/scratchpads/{pad}` | Consolidate |
| `PUT /api/threads/{id}/scratchpads/{pad}` | `PUT /api/v1/sessions/{id}/scratchpads/{pad}` | Consolidate |
| `POST /api/threads/{id}/share` | `POST /api/v1/sessions/{id}/share` | Consolidate |
| `GET /api/threads/{id}/usage` | `GET /api/v1/sessions/{id}/usage` | Consolidate |
| `PUT /api/threads/{id}/who-answers` | `PUT /api/v1/sessions/{id}/who-answers` | Consolidate |

Not renamed on purpose: `PUT /api/schedules/{name}` and `PUT /api/model-providers/{name}` keep PUT; the method PR makes them whole replacements. The 3 feedback and 3 stop routes keep their paths until the consolidation PR decides them.

## Lint rules

Redocly CLI 2.63.0 ran this configuration against the spec before `/api/v1`. The last column is what it found then. The versioning PR adds `rule/version-prefix` and counts `rule/path-depth` after `/api/v1`, both passing, and drops the two top-level verb exceptions. The other rules land with their migration steps, each as `warn` until the step makes it pass, then `error`.

```yaml
extends:
  - recommended
rules:
  paths-kebab-case: error                          # rule 1: 0 today
  path-segment-plural:                             # rule 2: 19 today, all singletons or fixed prefixes (auth, go, vault)
    severity: warn
    ignoreLastPathSegment: true
    exceptions: [api, v1, me, memory, catalog, library, voice, knowledge, settings, graph, inbox, branding, store, github, housekeeping, context, provider, usage, storage, audit, analytics, journal, corpora]
  no-identical-paths: error                        # rule 3
  response-contains-header:                        # rules 11, 12, 14, 15: 537 today (201: 48, 202: 8, 429: 30, 401: 451)
    severity: error
    names:
      '201': [Location]
      '202': [Location]
      '401': [WWW-Authenticate]
      '429': [Retry-After]
  operation-4xx-problem-details-rfc7807: error     # rule 16: 33 today
  rule/problem-json:                               # rule 16: 44 today
    subject: { type: MediaTypesMap }
    where:
      - subject:
          type: Response
          filterInParentKeys: ['400','401','403','404','409','412','413','415','422','428','429','500','502','503']
        assertions: { defined: true }
    assertions: { enum: [application/problem+json] }
    message: An error is application/problem+json (rule 16).
  rule/path-depth:                                 # rule 4: 1 today
    subject: { type: Paths }
    assertions: { notPattern: '^/api(/v1)?(/[^/]+){8,}$' }
    message: At most 6 segments after /api/v1, plus one trailing segment (rule 4).
  rule/path-no-top-level-verb:                     # rule 6: 2 today
    subject: { type: Paths }
    assertions: { notPattern: '^/api/(v1/)?(find-help|join)$' }
    message: No verb as a top-level segment (rule 6).
  rule/version-prefix:                             # rule 27: 343 of 360 paths today
    subject: { type: Paths }
    assertions:
      pattern: '^/(api/v1/|api/(a2a|mcp|discovery|health)$|api/connections/\{provider\}/callback$|auth/|healthz$|readyz$|\.well-known/|go/|branding/|agent-marks/)'
    message: Every route is under /api/v1, or is a listed stable route (rule 27).
  rule/patch-merge-patch:                          # rule 9: 6 today
    subject: { type: MediaTypesMap }
    where:
      - subject: { type: Operation, filterInParentKeys: [patch] }
        assertions: { defined: true }
      - subject: { type: RequestBody }
        assertions: { defined: true }
    assertions: { enum: [application/merge-patch+json] }
    message: PATCH takes application/merge-patch+json (rule 9).
  rule/json-snake-case:                            # rule 21: 7 today; AGUIRunEvent goes in the ignore file
    subject: { type: SchemaProperties }
    assertions: { casing: snake_case }
    message: JSON property names are snake_case (rule 21).
  rule/delete-no-body:                             # rule 10: 0 today
    subject: { type: Operation, filterInParentKeys: [delete] }
    assertions: { disallowed: [requestBody] }
    message: DELETE takes no body (rule 10).
  rule/body-example:                               # rule 29: 639 today
    subject: { type: MediaType }
    assertions: { requireAny: [example, examples] }
    message: Every body has an example (rule 29).
```

`no-http-verbs-in-paths` is left out: it flags `trace` and `options` in `/api/runs/{id}/trace` and `/api/sessions/options`, where they are nouns.

Redocly cannot express the rules below. Each becomes a check in `internal/httpapi/openapi_test.go`, which already reads every route and every operation:

| Rule | Go check |
|------|----------|
| 5 | A path whose last segment is in the verb list answers POST only, or GET with `x-readonly: true` |
| 7 | A GET handler reaches no store write. The test runs each GET against a recording store and fails on a write |
| 8 | A PUT schema marks every property required, except write-only ones |
| 17 | Every operation that takes a version also documents `If-Match`, 412 and 428 |
| 18 | Every GET answers `ETag`; a second GET with `If-None-Match` answers 304 |
| 19 | Every list operation (operationId `list*`) takes `limit` and `cursor` and answers `next` |
| 20 | A query parameter name is in the shared filter list, or the route is on a listed exception |
| 22 | A `date-time` property ends in `_at`, and a property ending in `_at` is a `date-time` |
| 24 | Every POST that answers 201 or 202 documents `Idempotency-Key` |
| 26 | Every `text/event-stream` operation documents `Last-Event-ID` |
| 28 | Every legacy route answers `Deprecation` and a `successor-version` link that resolves to a registered v1 route |

## Migration order

| Step | PR | What it does | Changes legacy answers? |
|------|----|--------------|-------------------------|
| 1 | **Versioning (built)** | One registration helper registers each route at its v1 path and at its legacy path from one table, made from `0022-rename-map.tsv`. Legacy answers send `Deprecation`, `Sunset` and the successor `Link`. The spec lists v1; the contract test checks each legacy route against its successor. The console, the Slack app, `humagenctl`, the Go client and the generated client move to v1. The path renames and the 8 method changes land on v1; the merged routes take `view`; the skill import reads the skill name from its body. `PUT /api/projects/{name}/experts` sends an RFC 9745 date. | Headers only |
| 2 | Problem details (parallel PR) | RFC 9457 errors with `code`, keeping `error` as a member. | Media type and new members |
| 3 | Consolidation | Gives the merged v1 routes one shape and drops `view`. Gives the PATCH routes merge-patch meaning. Pages the 51 unbounded lists, with a default `limit` no lower than today's cap. Sets 201 with `Location`, 202 with `Location`, 409 for count limits, `WWW-Authenticate` on 401, on v1 only. Adds snake_case twins of the 4 camelCase fields. v1 freezes. | No |
| 4 | ETag and If-Match | Strong ETag on every mutable resource. `If-Match` on PUT, PATCH and DELETE, 412 on mismatch, 428 when neither `If-Match` nor the body version is sent. The body version stays accepted. | No |
| 5 | Conditional GET | Moves the notification reconcile off the read path, onto inbox events. Then ETag, `Cache-Control: private, no-cache` and 304 on polled reads, first `GET /api/v1/me/notifications`, then inbox counts and session lists. | No |
| 6 | Idempotency keys | `Idempotency-Key` on every POST that starts agent work or creates a resource, with fingerprint, 409 and 422, and a published retention. `POST /api/runs` moves to the same store. | No |
| 7 | Rate-limit headers | `RateLimit` and `RateLimit-Policy` on the post rate, the room rate and run limits. `Retry-After` on every 429. | No |
| 8 | Event streams | `GET /api/v1/events` names run events and sends `id:`. `Last-Event-ID` resumes it; `from` stays as a fallback. | No |
| 9 | Sunset | After the Sunset date and 30 quiet days: legacy routes answer 410, then are removed. | Yes, by design |

Steps 4 to 8 only add to v1, so AIP-180 allows them after the freeze. Paging is in step 3 because AIP-158 says a list must page from its first release.

## Non-goals

- No change to the MCP or A2A protocols, or to the signed webhook routes.
- No media-type or query-parameter versioning.
- No API keys and no change to how a caller signs in.
- No change to the rule that another tenant's object answers 404.
- No redesign of event payloads. The `thread` event name stays until the consolidation PR.
- No field renames beyond the 4 camelCase fields and the merged inputs.
- No move to OpenAPI 3.1. The spec stays on 3.2.
- No GraphQL and no batch endpoint.

## Open questions for the owner

1. `GET /api/project-agent-hues` checks `projects:read`, and `GET /api/agent-hues` checks `runs:read`. The merged v1 route checks one. Default: `runs:read`.
2. Is 180 days long enough for the legacy alias? Default: yes.
5. The versioning PR checks either permission on `GET /api/v1/agent-hues`, so no caller loses hues. Should it check `runs:read` alone after the consolidation? Default: either stays.
3. Should `POST /api/v1/messages` stay the surface ingress, or fold into `POST /api/v1/sessions`? Default: it stays.
4. A count or capacity limit moves from 429 to 409. Is 409 right, or 403? Default: 409.

## Sources

| Source | Version read |
|--------|--------------|
| RFC 9110 HTTP Semantics; RFC 9111 HTTP Caching; RFC 6585 | rfc-editor.org |
| RFC 9457 Problem Details; RFC 9745 Deprecation; RFC 8594 Sunset; RFC 5829 Link relations | rfc-editor.org |
| RFC 5789 PATCH; RFC 7396 JSON Merge Patch; RFC 3339 | rfc-editor.org |
| draft-ietf-httpapi-idempotency-key-header | -09, 2026-11-21 |
| draft-ietf-httpapi-ratelimit-headers | -12, 2026-11-20 |
| Google AIP 121, 122, 132 to 136, 140, 142, 151, 154, 155, 158, 160, 180, 185 | google.aip.dev |
| Microsoft Azure REST API Guidelines | `vNext/azure/Guidelines.md` |
| Zalando RESTful API Guidelines | opensource.zalando.com |
| OpenAPI Specification | 3.1.1 (2024-10-24); 3.2.1 is the newest (2026-09-10) |
| WHATWG HTML, Server-sent events | §9.2 |
| Go `net/http` ServeMux pattern rules | Go 1.27.4 source, `net/http/server.go:2570` |
