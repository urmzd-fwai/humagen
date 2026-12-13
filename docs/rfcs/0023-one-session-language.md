# One session language for every client

Humagen v0.291.0 shipped [delivery by destination](https://github.com/urmzd/humagen/pull/855).
The shared session API and richer message formats below are proposals.

## Goal

Every client reads one session model, and the request says how much it wants. Each destination then shows a turn the way a person would.

- **One language.** The server folds a session's events into the turn model in `packages/core` once. The console, the Slack app, the GitHub writer, the TUI and AG-UI all read that model.
- **Each client requests the fields and turns it needs.** The same read serves the console's full trace and a shared thread's one answer.
- **Delivery fits the destination.** Slack direct messages stream. Shared Slack app threads and GitHub show status, ask a person at once, and post one final answer (#855).
- **The console keeps the authorized trace.** The session holds every run. Every answer links to it.
- **A feature and its permissions ship together.** A manifest asks for a scope or event in the same change that uses it.

```mermaid
flowchart TD
  E[Run events] --> F[One fold on the server]
  F --> S[(Session: turns, each with its runs)]
  S --> V["Session read and stream<br/>detail, limit, cursor, since, run"]
  V -->|"full, streamed"| C[Console]
  V -->|"steps, streamed"| T[TUI]
  V -->|"full, streamed as AG-UI"| A[AG-UI clients]
  V -->|"steps, streamed"| DM[Slack direct message]
  V -->|"reply: status, questions, final answer"| SL[Shared Slack app thread]
  V -->|"reply: status, questions, final answer"| GH[GitHub comment and check]
  V -->|"run, steps"| WO[Slack Work Object side panel]
```

## Context

### What exists

Checked in code on `origin/main` (v0.291.0) on 2026-12-12. `humagen-sdk:` is the Humagen SDK repository.

| Part | Where | What it does today |
| --- | --- | --- |
| Turn model | `packages/core/src/types.ts:531-599`, reducer `packages/core/src/events.ts:104-197` | One turn: answer, outcome, reasoning, tasks, plan, approvals, questions, citations, files, notices, failure, usage, feedback, agent, handoff |
| Console and Slack app fold | `packages/adapter`, fed by `GET /api/events?run=` as server-sent events (`apps/slack/src/humagen.ts:522`) | Each client folds raw events into turns itself |
| Slack app delivery | `apps/slack/src/present.tsx`, `docs/reference/slack.md:206-209` | Direct messages stream. Shared threads show status and Stop, ask questions at once, and post the final answer. Tool progress stays out of shared replies (#855) |
| GitHub delivery | `pkg/integrations/github/github.go`, `docs/reference/github.md:5-6` | One Markdown answer when the run ends. Reactions and enabled checks show progress. A question is posted at once and updated with the result (#855) |
| GitHub answer content | `humagen-sdk:orchestration/connectors/internal/sink/layout.go:100-188`, through `internal/presentation/github` (`answer.go:21`) | Answer, citations and status. No tool calls, plan, files or usage |
| Webhook Slack connector | `humagen-sdk:orchestration/connectors/slack/slack.go:84-86` | One plain message edited with `chat.update`, clamped to 4,000 characters. Unchanged by #855 |
| AG-UI | `internal/httpapi/agui.go:100` | Run status as `CUSTOM` events, then the final answer text only (`docs/api/events.md:62-69`) |
| Session read | `GET /api/sessions/{id}`, `GET /api/sessions/{id}/stream`; `/api/v1` and `view` in #856 | Snapshots and run events, resumed by event id. No depth or turn-window parameter |
| Renderer contract | `packages/primitives/src/contract.ts:480` | `SurfaceKind` is `"web"` or `"slack"`. Components branch on the surface name, for example `packages/components/src/components.tsx:316`, `:1214`, `:1431` |

### What is still missing after #855

**Four folds, four languages.** The same run reads differently on each surface:

| Run part | Console | Slack app | GitHub answer | Webhook Slack |
| --- | --- | --- | --- | --- |
| Tool calls | Steps with input and output | Task cards in a DM; kept out of shared threads (#855) | Not shown | Bullets, 160 characters |
| Reasoning | Folded | Not shown | Not shown | Shown until the answer starts |
| Approvals and questions | Controls | Cards and buttons | Text only | Text only |
| Citations | Title, origin, snippet | Title and link | Title and link, at most 20 | Title and link, at most 20 |
| Files | Preview and download | Card with console links | Not shown | Not shown |

**Producer gaps.** The adapter never sets `planTitle`, `usage` or `handoff`. As a result, the Slack `plan` block and the Plan canvas cannot appear for live runs (`apps/slack/src/plancanvas.ts:70-71`).

**The trace has no home outside the console.** A shared thread and a GitHub answer now hold only the final answer. A reader who wants the steps must open the console.

**Unused native features.**

- **Slack:** Work Objects, `data_table`, `data_visualization`, the `image` block, and Activity-feed metadata (`notification` with category `task_complete`, and `slack_approval`).
- **GitHub:** alerts (`> [!NOTE]`), task lists, check run `text`, annotations, and issue artifacts (GA on 2026-12-10).

## Decisions

### 1. One language: the server folds once

The server folds events into the turn model once, in Go, and stores the result with the session. The turn types already reach clients through the OpenAPI schema and `packages/client/src/generated`. Clients stop folding raw run events.

- During the change, a fixture suite runs the same events through the Go fold and `packages/core/src/events.ts`. The two must agree until the TypeScript fold is retired.
- A session holds turns. A turn holds the runs that answered it: the entry agent's, delegated agents', retries. A client asks about turns. It asks about one run only when it wants that run's trace.

### 2. Session reads and streams

The proposed session read follows the [v1 API conventions](https://github.com/urmzd/humagen/pull/856).
The `view` parameter selects a representation. The `detail` parameter controls how much information it includes.
The server applies the reader’s access rules before selecting fields. A request can only narrow that access.

| Parameter | Values | Default | Convention |
| --- | --- | --- | --- |
| `detail` | `reply`, `steps`, `full` | `full` | New. One name for the concept (rule 20) |
| `limit`, `cursor` | a count, an opaque cursor | the route's page | Rule 19. "Tail" is `limit` over turns, newest last |
| `since` | a time | none | Rule 20. Only turns that changed after it |
| `run` | a run id | none | One run's trace, for a side panel |

| `detail` | Holds |
| --- | --- |
| `reply` | Outcome, the answer as written, questions waiting on a person, ready files, citations (title and link), one line of work done, failure in words, the session link |
| `steps` | `reply`, plus each step's title, status and duration, the plan, delegations, and the tail of failed commands |
| `full` | `steps`, plus reasoning, step inputs and outputs, usage and cost, tries, notice details |

How a client asks:

- **Wait for the settled turn:** a plain read, polled with `ETag` and `If-None-Match` (rule 18).
- **Status, questions and the final answer:** the stream with `detail=reply`.
- **Every change:** the stream with `detail=full`.

The stream names every event and resumes from `Last-Event-ID` (rule 26).

| Client | Asks for |
| --- | --- |
| Console | Stream, `detail=full` |
| TUI | Stream, `detail=steps`, `limit=20` |
| Slack direct message | Stream, `detail=steps` |
| Shared Slack app thread | Stream, `detail=reply`, `limit=1` |
| Slack Work Object side panel | Read, `run=<id>`, `detail=steps` |
| GitHub answer and check | Stream, `detail=reply`, `limit=1`. Check run `text` reads `detail=steps` |
| AG-UI | Stream, `detail=full`, written as AG-UI events: steps as `TOOL_CALL_*`, the plan as `STATE_SNAPSHOT` and `STATE_DELTA`, questions as `CUSTOM` |
| Inbox and email | Read, `detail=reply` |

The server applies the reader's access to every read. It already rechecks access while a run is observed.

### 3. Delivery by destination

| Destination | While working | A person must answer | When the turn settles | State |
| --- | --- | --- | --- | --- |
| Slack direct message | Streams: text and task cards | Card in the stream | The streamed answer stays | Unchanged |
| Shared Slack app thread | Status and Stop. No answer text, no tool progress | Posted at once | One final answer | Shipped, #855 |
| GitHub | Reactions, and the check run when checks are on | Posted at once, then updated with the result | One Markdown answer | Shipped, #855 |
| Console, TUI, AG-UI | Every change | Controls | The full turn | Unchanged |
| Webhook Slack connector | One message edited as the run goes | Text | The same message | Unchanged |

**Wording.** The final answer is the agent's own text, unchanged. Humagen adds no model call. It adds only deterministic structure from `detail=reply`: the line of work done, citations, links, and, on GitHub, alerts and folds.

**Proposed additions to the final answer.**

| Destination | Addition | Needs |
| --- | --- | --- |
| Shared Slack app thread | The turn as a Work Object (`slack#/entities/task`: title, status, agent, duration, session link). Opening it sends `entity_details_requested`, and the app answers with `entity.presentDetails` from `run=<id>&detail=steps` | Manifest entries in decision 5, posted together with this code |
| Shared Slack app thread | `notification` metadata (`task_complete`) on the final answer, and `slack_approval` on a question, so both reach the person's Activity feed | No new scope to send |
| GitHub | `> [!IMPORTANT]` on a question, naming who must answer. `> [!WARNING]` or `> [!CAUTION]` for a step limit or failure. `<details>` "How I got here" with `detail=steps` | Nothing new |
| GitHub check run | A short summary, `text` with `detail=steps`, and annotations for located findings | Nothing new |

A Work Object's fields hold only what everyone in the channel may read. The side panel is where the reader's own access applies.

### 4. Render by capability, not by surface name

Each renderer declares a capability profile: streaming, entities, plan, interactive controls, embeds, Markdown style, and size limits. Components ask for a capability instead of checking `surface === "slack"`. The intersection contract stays as the minimum that every destination draws. Native primitives, starting with **Entity**, are optional.

| Profile | Draws Entity as |
| --- | --- |
| `web` | A card that opens the run |
| `slack-message` | A Work Object |
| `slack-modal`, `slack-home` | A `card` block |
| `github-markdown` | A link with status, built from the same components |
| `ag-ui` | `STATE_SNAPSHOT` |
| `plain` (email) | One line with a link |

### 5. A feature and its permissions ship together

| Feature | Manifest entries | Availability |
| --- | --- | --- |
| A push keeps account linking, and stops without a valid HTTPS redirect URL | `-require-redirect-url -redirect-url "$SLACK_REDIRECT_URL"` in the `deploy/slack` hook, `make slack-push` and `make slack-diff` | OAuth preservation ([#852](https://github.com/urmzd/humagen/pull/852)) |
| The final answer as a Work Object, with the side panel | `features.rich_previews` (`is_active`, `entity_types: ["slack#/entities/task"]`), event `entity_details_requested` | Proposed |
| Session links unfurl as Work Objects | `links:read`, `links:write`, `features.unfurl_domains` (the public host), event `link_shared` | Proposed |
| Activity-feed questions and results | Message `metadata`. Sending needs no new scope | Proposed |
| GitHub events that automations already offer | `check_run`, `push`, `pull_request_review_thread` in `internal/app/install.go:245`, matching `pkg/clients/options.go:22` | Proposed |
| Slack's own Connect button for account linking | `features.user_connections` (`is_enabled`, `auth_hosts`), events `user_connection`, `user_connection_status_requested` | Proposed |

Enable Work Object previews only when the app can serve the declared entity types.

### 6. No emoji grants authority

A reaction shows status or records a rating. It never approves, denies, stops a run, answers a question, or grants access. Those take a button, a form or a command from a person the client maps, checked by the server.

| Where | Today | Under this rule |
| --- | --- | --- |
| Slack app | Reactions show status only (`packages/renderslack/src/lifecycle.ts:14-57`) | Unchanged |
| GitHub | Reactions show status and are read as feedback (`docs/reference/github.md`, feedback) | Unchanged |
| Webhook Slack connector | A `raised_hand` reaction stops the run (`humagen-sdk:orchestration/connectors/slack/feedback.go:31`, `:48`; `internal/platform/connectors_feedback.go:174`) | The existing connector checks stop permissions separately. This proposal adds no reaction scopes |

## Risks

| Risk | Answer |
| --- | --- |
| People in a shared thread feel nothing is happening | Status, the Stop button and reactions stay (#855). `processing` times out after an hour, so a long turn refreshes it |
| The Go fold and the TypeScript fold disagree during the change | Run shared fixtures through both implementations before retiring the TypeScript fold |
| A Work Object shows something private to the whole channel | Entity fields come from `detail=reply` filtered for the channel |
| Some Slack AI features need a paid plan | Fall back to the plain final answer and the session link when Slack refuses an entity |
| A GitHub reader needs more context | Link to the access-controlled session. Only summarize steps visible to everyone who can read the repository |
