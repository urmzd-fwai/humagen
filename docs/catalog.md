# Documentation index

| Document | Kind | Purpose |
|----------|------|---------|
| [Architecture](architecture/overview.md) | Architecture | Plan of record: what Humagen composes and the status table of what exists |
| [Vocabulary](architecture/vocabulary.md) | Architecture | One meaning for each term: session, thread, run, child session, handoff, question, task, memory scope, workspace |
| [The ecosystem](architecture/ecosystem.md) | Architecture | The layers (Humagen and the Humagen SDK: its agent, flow, sandbox, durable) and the rules each keeps |
| [One model, two surfaces](architecture/surfaces.md) | Architecture | How each agent concept reaches the web and Slack, and the open gaps |
| [Projects](architecture/projects.md) | Architecture | Design of record for nested projects, policies, agents, inboxes and shared threads |
| [Company, personal work and finding help](architecture/company-workspace.md) | Architecture | The Company root project, personal projects, publishing work and Find Help |
| [Conversation workspace](architecture/conversation-workspace.md) | Architecture | The conversation page, activity and deliverables in the console |
| [Session workbench](architecture/workbench.md) | Architecture | The tabbed pane beside a session, how to add a tab, and how what a person did by hand reaches the agent |
| [Agent calls](architecture/agent-calls.md) | Architecture | How an answering agent calls other agents with the `agent` tool |
| [Agent operations](architecture/agent-operations.md) | Architecture | Agent controls, action policies, assignments and handoff contracts |
| [Security](architecture/security.md) | Architecture | Callers, roles, rules the code holds, credentials, inbox and break-glass reads |
| [Sources](architecture/sources.md) | Architecture | Library sources from Google Drive, OneDrive and Notion, credentials and access |
| [Library and personal settings](architecture/library-personal.md) | Architecture | Skills, Memory, Audit, Profile, Notifications, Privacy and Personal Agents |
| [Managed Library and web foundation](architecture/managed-library.md) | Architecture | The console's shadcn foundation, theme, fonts and Library folder browsers |
| [Native console notifications](architecture/native-notifications.md) | Architecture | The Notifications page, badge and delivery preferences |
| [Usage and Activity](architecture/usage-and-activity.md) | Architecture | How Usage intervals and Activity classifications are computed |
| [Egress guard](architecture/egress.md) | Architecture | How a refused write to Slack or GitHub is stopped, paused or backed off instead of repeated |
| [Typed learning dependencies](architecture/learning-dependencies.md) | Architecture | How skills and reviewed memory link back to the runs that produced them |
| [Develop](guides/develop.md) | Guide | The API and the console with hot reload from `make dev` and `make web`; optionally all of it under Tilt, reusable by projects built on Humagen |
| [Deploy](guides/deploy.md) | Guide | Run Humagen locally, with Compose, Helm, Flux or `humagenctl deploy` |
| [Private Google Cloud VM](guides/deploy-gcp-vm.md) | Guide | Run Humagen on one private VM with Tailscale and Vertex AI |
| [Build a distribution](guides/distribution.md) | Guide | A program of your own that runs Humagen with parts you add, started from `examples/distribution` |
| [CI and release](guides/ci-and-release.md) | Guide | The sharded Go tests, when Release skips a second CI run, and the image each release pushes |
| [GitHub and Slack trial](guides/integrations.md) | Guide | Set up a local trial with a GitHub installation and a Slack app |
| [Work out a refund path](guides/travel-refund.md) | Guide | Two native agents on one conversation's booking records: one reads them and current policy pages and cannot write, one writes the approved request |
| [Build a sourced chronology from records](guides/records-research.md) | Guide | A native agent reads the records in a conversation, cites and quotes each dated event, lists unknowns, and opens current official pages |
| [Reconcile account exports](guides/finance-exports.md) | Guide | A native agent runs a shipped script over authorized exports in a sandbox, reports what does not reconcile, and drafts a plan whose amounts are all sourced |
| [Research current public sources](guides/public-web.md) | Guide | A native agent with `web_search` and `web_fetch` cites the pages it opened |
| [Background work](guides/background.md) | Guide | Watches, goals and tasks an agent keeps at while you do other things, and `notify`; you are told in your inbox when each ends |
| [Schedules from a conversation](guides/schedules-from-a-conversation.md) | Guide | An agent proposes recurring work in a conversation or Slack thread, you approve it on a card, it confirms the next run, and running it once now tries it |
| [Connect a Mac desktop](guides/desktop.md) | Guide | Pinned native MCP tools, permissions, targeting instructions, and an opt-in fixture check |
| [Connect a browser](guides/browser.md) | Guide | Pinned Playwright MCP configuration, existing-tab connection, and real browser acceptance |
| [Read selected mail and approve a calendar change](guides/mail-calendar.md) | Guide | A native agent on the person's own Gmail and Google Calendar connections, with each write approved in Humagen |
| [Read mixed evidence](guides/media-evidence.md) | Guide | What a native agent reads of attached PDFs, images and audio, and the transcription path left after #383 |
| [Read a cloud document and approve an edit](guides/cloud-documents.md) | Guide | A native agent on the person's own Google Docs and Drive connections, and what revision history depends on |
| [Email notifications](guides/email-notifications.md) | Guide | Configure the outbound email notification relay |
| [Upgrading](guides/upgrading.md) | Guide | Steps an operator runs once after a release, such as filing past work into sessions |
| [Guides](guides/index.md) | Guide | Every task guide, grouped by what you want to do |
| [Use Humagen with AI tools](ai/index.md) | AI | The Humagen MCP, agent skills, Agent2Agent and AG-UI, and which direction each one works in |
| [The Humagen MCP](ai/mcp.md) | AI | `POST /api/mcp`: add it to Claude Code or another MCP client, its tools and their hints |
| [Agent skills](ai/skills.md) | AI | The skills a coding agent loads to install, upgrade and diagnose Humagen |
| [Agent2Agent](ai/a2a.md) | AI | Receive tasks from another agent, and send approved tasks to one |
| [Use the API](api/index.md) | API | Base URL, sign-in and tokens, a first call, errors, paging and limits |
| [Problem types](api/problems.md) | API | Every error code, its status and what it means, written from the server's list |
| [API reference](api/reference/) | API | Every route with its permission, request, response and samples, rendered from `api/openapi.yaml` |
| [Events](api/events.md) | API | The event envelope, every run event type, and observing a run with AG-UI |
| [Conversations](api/conversations.md) | API | Agent sessions, and messages posted while an agent works |
| [TypeScript client](api/client.md) | API | `@humagen/client`: streaming a run, and what the hand-written layer adds |
| [Sessions](reference/sessions.md) | Reference | Where a session's agents work: repositories in the sandbox and a local session's workdir |
| [The Humagen spec](reference/spec.md) | Reference | The System and Platform configuration documents |
| [API contract](reference/api.md) | Reference | For contributors: how `api/openapi.yaml` stays true to the server, the rendered reference, and the commands |
| [Authorization](reference/authorization.md) | Reference | The policy language: grammar, roles and grants |
| [The public face](reference/extending.md) | Reference | What a program built on the `humagen` package can depend on, the record of it, and how a breaking change is caught |
| [Metrics](reference/metrics.md) | Reference | Request, database and pool metrics, the Server-Timing header and the queries that find a slow read |
| [Clients](reference/clients.md) | Reference | The client record for Slack apps and GitHub installations |
| [Slack agent delivery](reference/slack.md) | Reference | The Slack webhook connector and Slack app: configuration and behavior |
| [GitHub agent delivery](reference/github.md) | Reference | The GitHub connector: mentions, labels, reviews and checks |
| [Design requirements](reference/design-requirements.md) | Reference | Console design requirements (DES-NNN) and their implementation evidence |
| [Workspace design principles](reference/workspace-principles.md) | Reference | Principles for the console, with the reference each one applies |
| [Design reference research](reference/design-reference-research.md) | Reference | Products and people chosen as references for the working interface |
| [Board design rules](reference/board-design-rules.md) | Reference | Format, tokens, identity and navigation rules for the design boards |
| [Control plane gap analysis](reference/control-plane-gap-analysis.md) | Reference | RFC 0001 checked against the code: built, partial, not built, diverges |
| [Console UI review](reference/ui-review.md) | Reference | Console UI review findings, patterns and how to check a UI change |
| [RFC 0001: Agentic workspace and control plane](rfcs/0001-agentic-workspace-control-plane.md) | RFC, Mostly built | Product and design spec for delegated agent work; design notes in [assets/control-plane](https://github.com/urmzd/humagen/blob/main/docs/assets/control-plane/README.md) |
| [RFC 0002: Cross-project handoffs](rfcs/0002-cross-project-handoffs.md) | RFC, Proposed | A staged design for handoffs that cross project boundaries |
| [RFC 0003: Conversation-first delivery](rfcs/0003-conversation-first-delivery.md) | RFC, Partly built | Conversation-first delivery and collections for follow-on work |
| [RFC 0004: Isolated runs and person context](rfcs/0004-isolated-runs-and-person-context.md) | RFC, Mostly built | One agent for many people in parallel: pinned person context, isolated sandboxes, and the path to a million people in one room |
| [RFC 0005: Federated retrieval and the catalog](rfcs/0005-federated-retrieval-and-catalog.md) | RFC, Mostly built | Live search in external systems, a metadata catalog, and hybrid search for what Humagen owns |
| [RFC 0006: Multiple replicas, orchestration folded in, and a durable event bus](rfcs/0006-replicas-and-durable-bus.md) | RFC, Partly built | orchestration's fold completed, the standalone repository deprecated, and the Postgres bus with an outbox and consumer groups for many replicas |
| [RFC 0007: Team packages and credits](rfcs/0007-team-packages-and-credits.md) | RFC, Proposed | Teams publish their own agents to the workspace agent store, with credits as team spend limits and a spend report per package |
| [RFC 0008: Feedback, run signals and training export](rfcs/0008-feedback-run-signals-and-training-export.md) | RFC, Partly built | Asking for ratings at the right moment, per-run signals and reward analytics, and consented, redacted KTO and DPO export |
| [RFC 0009: One entry point](rfcs/0009-one-entry-point.md) | RFC, Proposed | One agent, named for the platform, routes each ask to the specialists and answers once |
| [RFC 0010: Corpora and the workspace graph](rfcs/0010-corpora.md) | RFC, Proposed | Managed knowledge, search, tools and ownership; supersedes the corpus model of RFC 0003 |
| [RFC 0011: Handoffs and threads](rfcs/0011-handoffs-and-threads.md) | RFC, Proposed | Who answers, how agents reach each other by tool call, and where their work shows |
| [RFC 0014: Repository instructions and skills](rfcs/0014-repository-instructions-and-skills.md) | RFC, Decided | A repository's AGENTS.md, CLAUDE.md, Copilot and Cursor rules and skills, read from the default branch as untrusted guidance, off unless an admin turns it on |
| [RFC 0015: Distributions](rfcs/0015-distributions.md) | RFC, Partly built | Adapt Humagen from your own repository without a fork: public option types, a template, the console in each release, sign-in as a slot, extension routes |
| [RFC 0016: Lanes in shared sessions, and prompt caching](rfcs/0016-lanes-and-prompt-caching.md) | RFC, Proposed | One private lane for each person in a shared session and one coordinator; prompt cache hit rate measured, and the layer order that keeps lanes affordable |
| [Roadmap](plans/roadmap.md) | Plan | Product direction by area and the next delivery boundary |
| [Task queue](plans/2026-10-ui-task-queue.md) | Plan | Current UI delivery and follow-on platform work, in order |
| [Workspace implementation plan](plans/2026-10-workspace-implementation.md) | Plan | Tasks and requirement traceability for the workspace and control plane |
| [Implementation constraints](plans/2026-10-workspace-implementation-research.md) | Plan | Constraints resolved before implementing the workspace plan |
| [Prototype control audit](plans/2026-10-workspace-control-audit.md) | Plan | Acceptance status of every interactive control in the prototypes |
| [Final native acceptance](plans/2026-10-workspace-final-acceptance.md) | Plan | Recorded checks for the implemented workspace and control plane |
| [Local browser validation](plans/2026-10-workspace-local-browser-validation.md) | Plan | Incremental browser evidence from the persistent local preview |
| [Application validation](plans/2026-10-workspace-application-validation.md) | Plan | Local validation of the workspace prototype's application work |

Design assets: [assets/control-plane](https://github.com/urmzd/humagen/blob/main/docs/assets/control-plane/README.md) (design notes; the clickable boards were removed) and [assets/workspace-prototype](https://github.com/urmzd/humagen/blob/main/docs/assets/workspace-prototype/README.md) (interactive prototype and sample files). Requirement and audit records for the implementation plan are in `assets/workspace-implementation/`.
