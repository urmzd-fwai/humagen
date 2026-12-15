# AGENTS.md

## What this is

A Go module that composes the Humagen SDK into one agent platform and its
web and Slack presentation in one repository. The SDK
(`github.com/urmzd/humagen-sdk`) supplies `agent`, `orchestration`,
`durable` and `sandbox`. See [docs/architecture/overview.md](docs/architecture/overview.md). Each term (session, thread, run, child session, handoff, question, task, memory scope, workspace) has one meaning, in [docs/architecture/vocabulary.md](docs/architecture/vocabulary.md): use it in code, copy and docs. Current console design requirements
and their acceptance criteria are tracked in [docs/reference/design-requirements.md](docs/reference/design-requirements.md). Read it
before changing presentation or integrations, and update its requirement status
and evidence when implementing a requirement.

## Rules

- **Every choice is a file or an interface, never a fork.** A new backend is a kind in a spec slot (`pkg/spec`, `humagen.WithKind`); a new setting is a spec field with a default, documented in docs/reference/spec.md, whose examples are tested.

- **Compose, don't reimplement.** If the SDK (its agent packages, `orchestration`,
  `durable`, `sandbox`) owns a concern, use it or change it upstream in that
  repository. The ledger and queue open only through `internal/runschema`, which keeps the
  stored `orchestration_*` table names.
- **One way to call an agent.** Subagents, handoffs and delegations all go
  through `pkg/call`. Do not add a second path.
- **Default deny.** A zero value grants nothing: no calls, no budget, no access.
- **Fail closed.** A missing or malformed edge on an agent's tag is an error.
- **Every event type has a renderer and an OpenAPI mapping.** A type is
  registered once in the SDK event catalog (`orchestration/event`) with its body, its
  renderer and its sensitivity; `TestCatalogComplete` fails without a
  renderer. A `run.*` type also needs its `RunEvent` variant in
  `api/openapi.yaml`, which `TestSpecSchemasHaveTheFieldsTheGoTypesMarshal`
  checks.
- **Subscriptions are default deny.** An empty subscription receives
  nothing, an agent's own output never wakes it, and the opt-in families
  (`run.usage`, `run.context`) arrive only when named.
- **Keep presentation separate.** Shared UI packages render data and emit actions.
  API calls, persistence and identity belong in the platform and surface hosts.
- **Tenant comes from the Principal.** Never read it from a request, and return 404 for another tenant's objects.
- **Every route checks one permission.** Add it in `Server.Handler`, next to the route.
- **The ledger decides whether a run is over.** Events report attempts. Do not infer an ending from silence.
- **Bound every query.** A window, a row cap and a bucket cap, enforced on the server.
- **Evals are deterministic.** A check is a pure function of the output. Do not add a model as a judge without saying so in the suite.
- **A page is headed by its tabs, or else by one title.** Every page uses `Page` from `apps/console/src/ui.tsx`, which does this: a page with tabs (its own, or a hub's) shows the tab row as its header, with no visible title and no lede (the title stays for assistive technology); a page without tabs shows one title. Page actions sit at the right of the header. Do not add explanatory paragraphs to pages; an empty state is a title and one action. Settings opens from the account row as one item: one page whose section list starts with You (what is the person's own: Profile, Notifications, Appearance, Memory, and Plugins at `/settings/plugins`, which `/settings/connections` still opens), then what an admin sets for everyone in four groups: Workspace, Models and tools, Rules and limits, and Records. A group shows only to someone who may see one of its sections. Each section has its own address under `/settings`; on a phone the list is one labelled picker, as an agent's settings are (`SectionNav` in `apps/console/src/SettingsParts.tsx`).
- **Every place has an address.** Pages, tabs and selections are paths in `apps/console/src/route.ts`. A new page or tab adds its route there, with a test.
- **An agent is a small bot in its color.** Use `AgentMark` (or `AgentInitials` in shared packages): the bot's shape comes from the agent's name unless its look (`pkg/agentlooks`, the Look tab) picks another, and it is always one of the bots, never a picture, so no person's mark looks like it; it hops while the agent works, a small idle mark blinks or glances now and then, it finishes its move on open eyes when the pointer leaves, and from 24px a prop at its top right (a microscope, a thought bubble, a wrench, a pencil, two bubbles, an hourglass) shows what it is doing; a mascot never carries the orb (DES-090). Below 16px the mark is the orb alone, and without a canvas it is the agent's initials in a thin ring. The entry agent, which answers when a person names none, is the product itself: its mark is Humagen's own (`HumagenMark`) at every size unless its look picks a character. Humagen's mark is always the theme's own black or white, never an agent's color and never an outcome's; its squares move while the agent thinks or works and are still otherwise, and a mark given no state does not move. The status line and a host avatar's small mark are that mark too. A workspace with a logo of its own shows that logo, still, and keeps the orb where no mascot is drawn. The default agent's own mark at rest makes one small hop about every 7 seconds only where it is the subject: Home's headline (`BrandMark` with a `motion`, which also thinks from Send until the conversation opens) and the agent's own pages (`hop` on `AgentMark`). No other place asks for the hop, and a test names the ones that do (DES-094). The marks are drawn by `bot-avatars` and `thinking-orbs`; the composer's light by `border-beam`, `voice-glow` and `metal-fx`. Controls under the composer are text, not boxes.
- **The public face is recorded.** A program in another module builds on the `humagen` package (docs/guides/distribution.md). Nothing it must write may be a type under `internal/`: `TestPublicFaceNamesNoInternalType` checks. `api/public-face.txt` records what it builds against; write it again with `go test -run TestPublicFaceIsRecorded -update-public-face .`, and a removed line is a breaking change that needs a breaking title and a section in `docs/guides/upgrading.md` (docs/reference/extending.md).
- **The API has one contract.** A route, a handler's answer or a type's JSON
  fields change together with `api/openapi.yaml`, then `make client`. Never edit
  `packages/client/src/generated`.
- **Keep the status table honest.** When a piece lands, update
  `docs/architecture/overview.md#status` in the same change.

## Layout

- `internal/legacy`: reads earlier event and review formats. `pkg/call`: the call primitive. `pkg/runs`: the run index and statistics. `pkg/auth`: principals, roles, OIDC. `pkg/authz`: the policy language. `pkg/auth/mockidp`: the loopback development provider.
- `pkg/journal`: the event log, queries and traces. `pkg/alerts`: rules and alerts. `pkg/knowledge`: sources and search. `pkg/corpora`: corpora, the named bodies of knowledge that hold sources and catalog connectors. `pkg/graph`: the workspace knowledge graph, one slice per corpus. `pkg/catalog`: what exists in connected systems, metadata only, searched hybrid (RFC 0005); `pkg/catalog/bigquery` its first connector kind; `internal/platform/catalog.go` crawls, publishing and the `catalog_search` and `catalog_query` tools.
- `pkg/checkouts`: checked-out commits of a session's repositories on the server's disk, filled once per commit and copied into each run's instance by `internal/platform/repo_checkout.go`.
- `pkg/memory`: what an agent carries between conversations, as notes over `pkg/drive`. `pkg/drive`: versioned file trees (manifests on `pkg/state`, content by hash in `pkg/blob`), installed into and diffed from a run's files. `internal/platform/hooks.go`: housekeeping runs. `pkg/skillfiles`: the supporting files of a turn's pinned skills, placed on the host for a model whose program reads files itself (none ships in the binary; a program built on `humagen.Main` may add one) and removed when the turn returns.
- `pkg/clients`: the Slack apps and GitHub installations a workspace answers through. `pkg/sessionlinks`: the opaque tokens a link posted outside the console carries in place of a session's or an alert's id, opened at `/go/session/<token>` and `/go/alert/<token>`. `pkg/trigger`: `@humagen`, the one word that asks on a surface, and the agent named right after it. `internal/platform/connectors.go`: one surface per scheme, fanning in and out to them.
- `pkg/evals`: suites and runs, scored by the SDK. `pkg/signals`: one run's signals, folded from its events and ratings. `pkg/join`: whether each agent takes a message that names none (the dynamic router). `pkg/prefs`: a person's own settings. `pkg/marks`: what a person marked on conversations (archived for them alone, when last read, dismissed tips).
- `pkg/state`: the record store every Humagen store writes through, in memory or in Postgres, with the `statetest` suite. A store keeps its logic in memory and gains `Open(state.Store)`, or reads and writes per request (`Lookup`, `List`, versioned ops) with the tenant as its shard key (docs/architecture/overview.md#storage); `internal/platform/backends.go` chooses the backends. `pkg/notice`: a store's change notices (`Watch`) to its watchers in every process, relayed by flow's `bus.Notices` on Postgres.
- The SDK's `orchestration`, `durable` and `sandbox`, imported as `github.com/urmzd/humagen-sdk/...` (not in this repository):
  - `orchestration/event`: the envelope, the sealed bodies and the catalog. `orchestration/bus`: the bus, by channel and type prefix. `orchestration/egress`: delivery of a run's events to its channel's sink.
  - `orchestration/definition`: SDK definitions plus a policy, and the pin a run carries. `orchestration/turn`: the `Runtime` interface, with `turn/native` (SDK) and `turn/sandbox` (a sandbox around any Runtime).
  - `orchestration/runtime`: durable runs on `durable`; `internal/platform/platform.go` composes it with `runtime.New(durable.New(ledger, queue), resolver, bus, ...)`. `orchestration/membership`: channel membership. `orchestration/connectors`: Slack, GitHub and cron adapters.
  - `durable`: the run ledger, queue, worker and replay. `sandbox`: isolated instances, workspaces, NGAC, the egress gate.
- `internal/runschema`: the `orchestration_*` tables the run ledger and queue are stored in. `pkg/toolprovider`: the record of the MCP servers a tenant may reach and the tools an admin accepted from each, public so a program built on `humagen.Main` can keep it in a store of its own. `pkg/secret`: a resolved credential that prints redacted, and the resolver that reads one. `internal/mcptools`: those accepted tools as callables for a run. `pkg/dense`: the embedders.
- `pkg/agents`: each tenant's agent definitions on `pkg/state`, a `definition.Source`.
- `internal/wire`: the one seam onto flow's run model: a trigger's request and context, connector meta keys, event types and bodies, and agent definitions (`AgentCatalog`). Nothing else touches them; `TestSeam` checks.
- `pkg/metrics`: what a process counts and times (requests by route pattern, SQL statements by table and store namespace, the connection pool), served in the Prometheus text format on `server.metrics_addr`; it also sets `Server-Timing` on every response, logs a request of one second or longer, and keeps what each console tab reports of itself (`apps/console/src/vitals.ts`, `POST /api/vitals`) (docs/reference/metrics.md). A label is a route pattern or a bounded name, never a path or an id.
- `internal/platform`: the composition root. `pkg/leader`: the one process per database that runs the singleton loops (`internal/platform/process_role.go`: process roles and leadership). `pkg/locks`: a lock on one record (a thread, a run, an alert) held in every process on one database, so a check and the write it allows are one step on any replica (`internal/platform/locks.go`: the platform's locks and their order). `internal/httpapi`: routes, sessions, event stream.
- `pkg/spec`: the configuration language, System and Platform documents (docs/reference/spec.md). `internal/app`: the command tree (`start`, `serve`, `worker`, `deploy`, `setup`, `install`, `config`, `slack manifest`, `authz`) and the composition root, which turns a spec and flags into a running platform. The module root package `humagen` (`humagen.go`): its public face, `humagen.Main` and the options a downstream program passes instead of forking. `cmd/humagenctl`: `humagen.Main` with no options. `pkg/credref`: credential references (`env:`, `keychain:`, `op://`), read when used and never stored. `pkg/credentials`: the credential each person gives for a person-scoped tool provider: a reference, or a value kept in the secrets store client secrets are kept in.
- `cmd/humagenctl`: the binary. `apps/console`: the console, built on the shared UI packages. `apps/slack`: the Slack app, a client of the API.
- `pkg/client`: the Go client of the server's API, which the humagen CLI (`urmzd/humagen-cli`) builds on. It imports the standard library, flock and SDK packages, never anything under `internal/`. Its types mirror the API's JSON; `internal/httpapi/client_contract_test.go` fails when they drift.
- `packages/adapter`: the one adapter between the platform's wire shapes and the shared UI model. The console and the Slack app both use it; nothing surface-specific goes in it.
- `api/openapi.yaml`: the API contract, checked by `internal/httpapi/openapi_test.go`. `packages/client`: the TypeScript client generated from it by oag.

## Commands

| Task | Command |
|------|---------|
| Set up | `make init` |
| Format, lint and test | `make check` |
| Test | `make test` |
| Preview | `make dev`, then `make web` |
| Preview with sign-in | `make dev-signin`, then `make web` |
| Develop with API, hot-reloading console and Postgres, under Tilt (optional) | `make tilt` (docs/guides/develop.md) |
| Preview on a local Kubernetes cluster | `make kind` (docs/guides/deploy.md#local-kubernetes-with-kind) |
| Web checks | `cd apps/console && pnpm typecheck && pnpm test` |
| One web test file | `cd apps/console && node scripts/test-guard.mjs node --import ./src/test-assert.ts --test --experimental-strip-types src/<file>.test.ts`: the guard caps memory and time and lets two runs go at once on a machine. Never run a bare `node --test`: one failing assert on a DOM node without the guard grew past 70 GB and stopped the machine |
| Adapter checks | `cd packages/adapter && pnpm typecheck && pnpm test` |
| Slack app checks | `cd apps/slack && pnpm exec biome check && pnpm typecheck && pnpm test` |
| Regenerate the client | `make client` (oag version pinned in the `Makefile`) |
| Client checks | `make client-check` |
| Lint the spec | `make spec-lint` |

## Conventions

- Conventional commits. `sr.yaml` derives versions from them.
- Work in a worktree, never the primary checkout. Each change gets its own branch at `.worktrees/<name>`, started from a fresh `origin/main`: `git fetch origin && git worktree add -b <branch> .worktrees/<name> origin/main`. The primary checkout stays on `main`, clean and fast-forwarded with `git pull --ff-only`. If you find uncommitted changes there, stop and ask; do not build on them.
- Money is an `int64` of micro-USD. No floats.
- Tests run with `-race`.
- No em dashes in docs or comments.

## Console patterns

New console pages use these and never hand-roll them:

- **Things a person compares and opens are a `DataTable`** (`apps/console/src/DataTable.tsx`), built from shadcn's Table: a quiet header, soft rounded rows with space between them, the first column holding the row's link and the whole row opening it, a trailing ⋯ above that link. Sessions and Projects use it, and Alerts uses its row style.
- **Cards are `ItemCard`** (`apps/console/src/cards.tsx`), in the `itemGrid` grid, for things browsed by picture. The whole card is its link; there is no Open button. Slots: a leading mark, the title, one status at the top right (a Pill or a dot, never empty), a one-line description, a facts row, and a ⋯ menu.
- **References are `Reference`** (`apps/console/src/cards.tsx`): an origin, a source an agent pulled in, an item or backlink, a knowledge source, a search hit, a child session. A leading mark, a label, an optional count, and a link when it has a target.
- **Status is a `Pill` or a dot.** Pills are for state only, never for references.
- **Menus use the shared rows**: `MoreMenu`, or `menuRow` and `MenuSeparator` from `apps/console/src/ui.tsx` inside a `Popover`. Plain rows, an optional leading icon, destructive rows last after a separator.
- **The composer is `Composer`** (`apps/console/src/Composer.tsx`).
- **A form or picker opened from a page is a `Drawer`** (`packages/web/src/Drawer.tsx`): it slides in from the right, holds its title and Close in its header, scrolls its body, and ends a form with `DrawerFooter` (Cancel, then the primary action). `Inspector` is only for a panel that docks beside a conversation (DES-164).
- **One part per job**: an empty state is `Empty` (`inline` inside a section), a settings row is `SettingRow` in a `SettingsGroup`, a form's choice from a list is `NativeSelect`, one of a few choices is `Segmented`, and people, roles and agents are picked in a `TokenField` (DES-165 to DES-168). `apps/console/src/consolidation-guard.test.ts` fails when a retired way comes back.
- **A page's header is `Page`** (`apps/console/src/ui.tsx`): one title, or else its tabs, never both and never a line of explanation under either. A list page is titled as the sidebar names it.
- **Tabs are one strip**: `Tabs` for a page's own tabs (passed to `Page` as `tabs`) and `WorkspaceTabs` for a hub's. Both draw `tabStrip` and `tabItem` from `apps/console/src/ui.tsx` at the top of the page's column, on a rule as wide as the column, with the open tab underlined in the accent. A page headed by its tabs puts its actions at the right of the tab row.
- **A page is read when it is opened.** Home loads the shell, the sidebar, the composer and its own lines; every other page, and a view only some content needs, is listed in `apps/console/src/pages.ts` with `lazyPage` (`apps/console/src/lazy.tsx`), which draws the page's loading state while its code is read and a failure with Retry when it cannot be. Import a page only from `pages.ts`: `entry-graph.test.ts` fails when what Home loads imports one directly. A page a link leads to is read ahead when the link is pointed at or focused (`preloadLink`), except for a person saving data. One exception reads ahead for them too: the conversation, once the person turns to Home's composer (`preloadConversation`), because Send opens it and needs its code anyway, so the read is moved earlier, not added. Something opened from a button (search, a sheet) is `frame: "none"` and takes `onUnavailable` to put it away when its code cannot be read: the person is told in a notice and the next press reads again. The service worker precaches the shell only (`shellFiles` in `swPolicy.ts`); a page's code is kept when it is first opened.
- **Loading is `SkeletonRows`** for a list's first read, and `LoadMore` (`apps/console/src/ui.tsx`) for the next page of a list already on view. No bare "Loading" text and no spinners in a page.
- **Relative times come from `apps/console/src/format.ts`**: `age` (short, "1d") and `ago` (words, "yesterday"), which count the same way, and `daysAgo` for a heading such as Yesterday. Do not round a time any other way.
- **Event streams open through `openStream`** (`apps/console/src/stream.ts`), never `new EventSource`: it gives the connection back while the tab is hidden and keeps every tab's streams within a shared limit, so streams cannot use up the browser's connections to the server. The one exception is `liveSource`, a stream that ends with its answer.
- **The way back to the end of a growing list is `LatestButton` with `useLatest`** (`packages/web/src/Latest.tsx`), as the thread and the Activity panel use it.

## Shared presentation

- `packages/core`: UI types, reducers, actions, queue, session, inbox and fixtures. No React.
- `packages/primitives`: the primitive contract implemented by every renderer.
- `packages/components`: shared components built only from primitives. No DOM, Block Kit or effects.
- `packages/renderweb`, `packages/renderslack`: one renderer per surface.
- `packages/web`: web-only components. `packages/slackhost`: the generic Slack host loop.
- `internal/presentation/github`: pure GitHub Markdown rendering, without API calls.
- `apps/slacksandbox`: the real Slack fixture bench.
- Copy lives in `packages/components/src/copy.ts`. Buttons use Title Case; other copy uses sentence case.
- Anything waiting on a person must not animate. Two exceptions, made by the owner: the default agent's own mark at rest, on Home and on its own pages, makes one small hop about every 7 seconds (DES-094), and the no-role and signed-out title cards play the friendly intro once, then stand still (DES-095). Nothing else that waits on a person moves, and reduced motion stops both.
- Every Slack-facing change must pass `pnpm validate:slack`.
- Install once at the root with `pnpm install`; all internal dependencies use `workspace:*`.
