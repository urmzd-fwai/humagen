# Projects grow the organization's skills

Status: accepted with its defaults (2026-12-10). Phase 1, Share a skill, is built in #822; "As built" under each part of decision 3 says where the build differs from what was proposed. The other phases are not built.

## Goal

Every project leaves the workspace better than it found it.

As work goes through a project, the project keeps a list of it. Each row says what was asked, who did it, where it stands, and where the result is. It also keeps what it learned: skills, decisions, facts, eval cases, and failures with their fixes.

A skill that proves itself in one project becomes a workspace skill after a person reviews it. Nothing from the project crosses that line unreviewed. People see what each project gave back, in the places they already look.

A new project starts from what earlier projects learned. Project templates, skills, agents and connections are added from one place.

The owner's words: "all projects should have an internal task tracker for each as it goes through; skills that were produced/extracted and other useful information. The goal is for all projects to meaningfully contribute to the org skills over time."

```mermaid
flowchart LR
  S[Sessions in a project] --> W[Work list]
  S --> L[Learned]
  L -->|owner proposes| R[Workspace review]
  R -->|test, publish| K[Workspace skill]
  K --> O[Other projects use it]
  O -->|use counts| M[Contribution signals]
  P[A mature project] -->|Save as Template| T[Template in Add-ons]
  T --> N[A new project]
  N --> S
```

## Context

### What exists

Checked in code on `origin/main` (v0.277.0) on 2026-12-10.

| Part | Where | What it does today |
| --- | --- | --- |
| Project tree | `pkg/projects/projects.go:185`, caps at `:162` | A project has a parent, kind, instructions, members, agents, knowledge and skills. The tree is at most 4 levels deep. |
| Project page | `apps/console/src/Projects.tsx:1669`, `Setup` at `:725` | A chat landing page with no tabs (DES-082). Setup rows open sheets. Action items sit above Recents (`:2225`). |
| Project templates | `pkg/projects/templates.json`, `GET /api/project-templates` (`internal/httpapi/server.go:195`), `Config.ProjectTemplates` (`internal/platform/platform.go:148`) | Three built-in templates hold instructions, channels and skills. New Project offers them (DES-162). Memory, credentials, agents and integrations are never included. |
| Skill library | `pkg/library/skills.go:38` (`Scope`), `:106` (`Revision`) | Immutable revisions in three scopes: workspace, project, personal. A revision keeps `OriginRun` and `From`. At most 256 skills a scope and 32 revisions a skill. |
| Legacy project skills | `pkg/projects/skills.go:42`, `PUT /api/projects/{name}/skills` | Up to 32 skills on the project record, inherited down the tree. Still resolved beside the library. |
| Skill resolution | `internal/platform/skill_library.go:484` | A named skill resolves to the person's own, then each project on the chain, then the workspace. The nearest wins. |
| Test and publish | `internal/platform/skill_library.go:195` | Publishing needs a passing test of that exact revision. |
| Promote | `POST /api/library/skills/{id}/versions/{version}/promote` (`internal/httpapi/server.go:287`, `library_skills.go:190`) | Copies a published revision into another scope as a draft with `From`. The caller needs write rights in the destination. There is no review step, no evidence and no content check. |
| Skill from a run | `POST /api/runs/{id}/skill-draft` (`internal/httpapi/outcome_learning.go:16`, `internal/platform/outcome_learning.go:167`) | A person drafts a skill from a finished run's outcome. A project draft needs a project owner (`:84`). The draft grants no tools (`:190`). |
| Decision from a run | `POST /api/runs/{id}/decision-memory` (`internal/httpapi/outcome_learning.go:17`) | A person keeps a reviewed decision as a project note. |
| Skill suggestions | `internal/platform/skill_suggestions.go:62` | While a person types, offers up to three published skills that match. It routes to skills that exist. It extracts nothing. |
| Skill bindings | `internal/platform/skill_usage.go:22` | Lists agents whose defaults pin a skill. It does not count use. |
| Memory notes | `pkg/memory/memory.go:104` (kinds), `:122` (`Uses`), `:402` (`clean`) | Notes of kind fact, risk, decision, preference or person, pending or approved, with use counts. `clean` refuses personal data through the SDK's memory policy (`ErrSensitive`, `:50`). |
| After-turn memory run | `internal/platform/hooks.go:239`, `:342` | Runs only when an admin names a memory agent. Proposes up to 3 notes. Skips turns that carried private context. |
| Memory promotion | `internal/platform/memory_promotion.go:24` | Copies an approved note to a project as pending, for its owners to review. |
| Run outcome | `pkg/runs/detail.go:14` | A run records a kind, a summary, decisions, one next action and up to 8 more. |
| Action items | `internal/platform/project_action_items.go:26`, routes at `internal/httpapi/projects.go:40-41` | Lists next actions that runs recorded, and Start turns one into an assignment. Nobody can dismiss, close or date one (gap `project-no-work-list`). |
| Assignments and handoffs | `pkg/operations/operations.go:98` (`WorkState`), `:111` (`Assignment`), `:239` (`Handoff`) | Durable work with an agent, an owner, a goal, done checks and eight states. Each carries a project. No route lists them by project. |
| Open work | `internal/platform/project_open_work.go:11` | Open assignments and unstarted next actions, as a section of the `project_changes` tool. The Weekly Update reads it. |
| GitHub sessions | `internal/platform/github_sessions.go:17`, `pkg/sourcelinks/links.go:41` | Each issue or pull request has one session, filed in the project a link rule names. |
| Deliverables | `pkg/artifacts/artifacts.go:82`, `internal/httpapi/artifacts.go:23-24` | An artifact records its run, thread and project. It can be promoted to memory or knowledge. |
| Evals | `pkg/evals/evals.go:62`, `pkg/evals/online.go:73`, `internal/platform/online_evals.go:68`, `internal/platform/builder_changes.go:205` | Suites target an agent, knowledge or a corpus, never a skill. A rating down with a reason becomes a candidate that carries its project. `record_eval` turns a real session into a case. |
| Suggestions | RFC 0019, `internal/platform/workspace_maintenance.go` | A model-free pass raises Low alerts of kind `suggestion` for the person who can act. |
| Store | `internal/platform/agent_store.go:37-51`, `:81`, routes at `internal/httpapi/store.go:13-15` | Three built-in agent packages: Core, Review and Code. Install creates their agents (`agents:write`). There is no kind field. Draft #817 adds an Agent and Team filter, worked out in the console from the number of agents. |
| Agent templates | `internal/platform/agent_templates.go:168`, `GET /api/agent-templates` | Starting points for New Agent. |
| Plugins | `/settings/plugins`, `apps/console/src/Connections.tsx:69`, `:366` | A person's own place: tool servers reached with their own key, their skills, and their GitHub and Slack accounts. |
| Apps | `/settings/apps`, `apps/console/src/route.ts:363` | Slack and GitHub apps an admin installs once for everyone (`pkg/clients`). |
| Integrations | `/operations/integrations`, `apps/console/src/Integrations.tsx` | Clients, sources and link rules: resources, links, access, events and actions. |
| Tool servers | `pkg/toolprovider/toolprovider.go:120-125`, `internal/platform/extensions.go:426`, `PUT /api/me/credentials/{provider}` (`internal/httpapi/server.go:179`) | A tool server is reached with a shared credential or with each person's own. Its tools are accepted from the spec file. A person gives their own credential on Plugins. |
| Data guard | `docs/guides/model-data-guard.md` | Checks text bound for a model provider against the project's categories and blocks private text. |

### What is close

- **Action items** are the start of a task tracker. They lack dismiss, done, handoffs and GitHub.
- **Promote** copies a skill between scopes. It lacks a proposer who is not a writer there, a reviewer, evidence and a content check.
- **Skill from a run** extracts a skill, but only when a person presses and writes it.
- **The memory run** proposes notes after turns. Nothing proposes skills.
- **Project templates** exist but hold only instructions, channels and inline skills. Nothing turns a project into one.
- **The Store** installs agents. Nothing else has an install path through it.

### What is missing

1. A project cannot see its work in one list, with who did each item and where it stands.
2. Nothing counts skill use. A reviewer cannot tell a skill used 40 times in 4 projects from one never used.
3. A project owner cannot offer a skill to the workspace. Only root owners can write there.
4. No check looks for personal data or project names in a skill before it leaves its project.
5. What a project learned is spread over Skills, the Memory sheet and Agent > Evals.
6. No signal says what a project gave back.
7. Skills, templates and connections are added in four places with four verbs.

## How this design was chosen

| Design | Verdict |
| --- | --- |
| A new learning store that copies skills, notes and cases into one ledger | Rejected. It duplicates four stores and their read rules. |
| Views over the stores that exist, plus one small proposal store | **Chosen.** Each item keeps its store, its permission and its read rule. |
| A knowledge graph of learnings, linked by model | Rejected for now. Links would be a model's guess, and evals must stay deterministic. |

## Decisions

### 1. The Work list: a task tracker in every project

**Action items become the project's Work list.** It is the same section on the project page, renamed Work. No new store holds work. Each row is one of the records below.

| Row source | Fed by | Who did it | State |
| --- | --- | --- | --- |
| A next action a run recorded | `record_outcome` at the end of a turn (exists) | The agent that proposed it | Proposed |
| An assignment filed in the project | Start on a row, a schedule, the API (exists) | The assignment's agent, started by its owner | Its `WorkState` |
| A handoff into the project | `pkg/call` handoffs (exists) | The receiving agent, from the calling agent | Its `WorkState` |
| A GitHub issue or pull request session filed in the project | A source link rule (exists) | The agents that answered in it | Working while open, Done when closed or merged |

```mermaid
flowchart LR
  T[A turn ends] -->|next actions| P[Proposed]
  H[A handoff arrives] --> A[Assignment]
  G[A GitHub issue or PR session] --> I[GitHub row]
  P -->|Start| A
  P -->|Dismiss or Mark Done| D[Closed]
  A -->|WorkState| X[Working, Needs you, Done, Dropped]
```

Nobody fills a form. A turn, a handoff, a schedule or GitHub adds each row. A person only acts on rows: Start, Dismiss, Mark Done, Reopen.

**One set of states, shown as a Pill:**

| Pill | Means |
| --- | --- |
| Proposed | A run proposed it. Nobody started it. |
| Working | `requested`, `accepted`, `in_progress` or `watching` |
| Needs you | `needs_person` or `blocked` |
| Done | `result`, a closed GitHub item, or a person marked it done |
| Dropped | `cancelled`, or a person dismissed it |

**A row shows:** its title, the agent's mark and the person who started it, the state Pill, its age, and two `Reference`s. One is the session the row came from. The other is each deliverable that session's runs published (artifacts carry their run, so no new link is stored).

**Marks on proposed rows.** Dismiss and Mark Done on a proposed row are kept by the row's existing stable id (`project-action-<hash>`). A project keeps at most 2,000 marks. A mark is dropped 90 days after its row closes.

**Bounds.** The list reads at most 50 open rows and 20 closed ones, newest first. A proposed row with no activity for 28 days folds into Older. Older rows are counted, not listed.

**Read rules do not change.** A row from a private thread shows only to that thread's people, as Action items already do. One rule is new: a run that used a person's own credential adds no row.

**GitHub state is new.** No code records today whether an issue or pull request closed. Phase 2 records it on the session from the webhook the GitHub connector already receives.

### 2. Learned: what a project produces besides deliverables

**The project's Memory row becomes Learned.** It is one Setup row that opens one sheet. It is not a tab, so the project page keeps DES-082. The sheet replaces the Memory sheet. It does not repeat it.

| Group | Lives in | Comes from | A person reviews it with |
| --- | --- | --- | --- |
| Skills | `pkg/library`, project scope | Skill from a run, a repository import, and from phase 3 a proposal after turns | Test, Publish, Discard, and Propose to Workspace once published |
| Decisions and risks | `pkg/memory`, `project:` owner, kinds decision and risk | Decision from a run, the memory run, memory promotion | Keep, Discard, Edit |
| Facts | `pkg/memory`, kind fact | The memory run, artifact promotion | Keep, Discard, Edit |
| Eval cases | `pkg/evals` candidates whose project is this one | A rating down with a reason, `record_eval` | Add to Suite, Dismiss (each agent's existing controls) |
| Failures and fixes | Rated-down and failed runs in the project in 30 days | The run index and candidates | Read only. Each failure shows Open, Case Added, or Fixed with a link to the change |

- **A runbook is a skill.** A skill is named steps an agent follows. No second kind is added.
- **A document stays in Context.** A deliverable promoted to knowledge already shows in the Context sheet.
- **A fix links to its failures.** From phase 3, Draft a Fix records the candidate ids it read on the change card. Approving the change marks those failures Fixed.
- **The row says what waits.** The Learned row reads "4 to review", or "Up to date" when nothing waits.

**Skills proposed after turns (phase 3).** When an admin assigns the Housekeeper the new job `skills`, it may propose one project skill after a turn. Three conditions must hold:

1. The turn recorded an outcome, and a person rated it up or said to do it this way again.
2. No earlier skill in the chain has a name or description that matches strongly (the BM25 match in `skill_suggestions.go`).
3. The turn carried no private context and no person's credential (`conversationNotesMayLearn`).

The proposal is a draft in the project's library with `via: proposal` and an `OriginRun`. It grants no tools. A project keeps at most 5 open proposals and receives at most 1 a day. It counts toward the housekeeping cap. It waits in Learned until an owner tests and publishes it, or discards it.

### 3. The path from a project skill to a workspace skill

```mermaid
sequenceDiagram
  participant O as Project owner
  participant H as Humagen
  participant R as Workspace reviewer
  O->>H: Propose to Workspace (published project skill)
  H->>H: Content check, evidence snapshot
  H-->>O: Findings, or Sent
  H->>R: Suggestion: Field proposes launch-plan
  R->>H: Approve
  H->>H: Check again, write workspace draft with From
  R->>H: Test, then Publish (existing routes)
  H-->>O: Inbox: launch-plan is now a workspace skill
  O->>H: Follow Workspace (optional)
```

**Who proposes.** An owner of the source project. The skill must be a published revision in that project's scope. A member who wants to share a skill asks an owner. A person's own skill reaches the workspace only through a project, so there is one review path.

**Who reviews.** The people who may write the workspace library today: owners of the root project. They are the suggestion's recipients. An open question asks whether a named group should do this instead.

**A proposal is a record, not a revision.** `pkg/library` gains proposals. Each holds the source revision, the proposer, the time, a state, a reason, the evidence and the findings. The state is open, approved or declined. A declined proposal never takes one of the workspace skill's 32 revisions. A project keeps at most 3 open proposals and a workspace keeps at most 50. A declined proposal is kept for 90 days.

As built: a skill has at most one open proposal, so a later revision waits until the open one is decided. A decided proposal of either state is kept 90 days, and a workspace keeps at most 100 proposals in all: the oldest decided one makes room.

**Evidence the reviewer sees:**

| Evidence | Source | Required to approve |
| --- | --- | --- |
| A passing test of the source revision | `library.Revision.Tests` (exists) | Yes |
| Uses in 90 days: runs, people, projects | The skill use record (new, below) | No. Shown. |
| Ratings of the runs that used it | `pkg/feedback`, read for the last 50 runs that used it | No. Shown as up and down counts. |
| Eval pass rate on the source revision | A suite with target `skill` (phase 6) | No until phase 6. Shown when a suite exists. |
| The sessions it came from and was used in | `OriginRun` and the use record's run ids | No. Each is a link only for a reviewer who may read it in their own right: a reviewer's `projects:govern` is break-glass, recorded when used, so it does not count. Others are a count: "3 sessions you cannot read". |
| A clean content check | Below | Yes |

**The skill use record (new).** `pkg/library` keeps one bounded record for each skill. A run adds to it when it is admitted with the skill pinned (`pinSkills`) or when it loads the skill (`use_skill`). The record holds:

- runs in 13 weekly buckets,
- the 20 projects with the most uses, plus a count of the rest,
- up to 200 hashed person ids, then "200 or more",
- the last use time,
- the last 50 run ids.

Test runs, eval runs, system runs, private-thread runs and runs that used a person's credential are not recorded. The write runs after admission. A failed write never fails the run.

As built: a use is kept by the root run of its tree, so a turn that names a skill and loads it with `use_skill` counts once. A run in a restricted channel, and a run that carries a person's own notes or skills, is private too. "In 90 days" is the 13 weekly buckets, up to 91 days. A project's count is its runs since the record first named it. A project or a person not seen in the 13 weeks makes room for a new one; a full list with no such room is counted as "more" instead. A run that starts using a person's credential after admission is not known at admission, so it is counted when its tree was not private before.

**The content check.** It runs when a person proposes and again when a reviewer approves. It reads the instructions, the description and every text file of the package.

| Check | How | On a finding |
| --- | --- | --- |
| Personal data and secrets | the SDK's memory policy detector, the one every memory note passes (`clean`) | Blocks. The proposer edits the project skill, publishes a new revision and proposes again. |
| Project terms | Exact, case-folded words: the project's name and title, an account's customer and external id, channel names, member names and handles, and linked repository names | Blocks, unless the reviewer allows that word for this proposal. The allowance is audited. |

As built: personal data or a secret keeps Send off, so a proposal never holds one. A project term does not keep Send off: the sheet says a reviewer must allow it, the proposal carries it, and Approve is refused until the reviewer allows each word or declines. Otherwise a reviewer could never allow a word, and a common word that names a project, such as a channel called `planning`, would stop every proposal. The channel `general`, which every project has, and the channels a project template gives every project made from it, name no project, so they are not terms. A finding of personal data says what and where (`EMAIL`, `SKILL.md`, line 3), never the value.

The check is deterministic. It uses no model as a judge.

**What crosses the boundary.** Only the skill package crosses: `SKILL.md`, its supporting files, and its tool list. `OriginRun` does not cross (`outcomeOrigin` already drops it). Project memory, sessions and files never cross. The workspace revision records `From` (the project, the skill and its version) and the proposal id. Everyone who reads the workspace skill sees which project it came from.

As built: `From` is answered as promotion's always was (`LibraryView`): to a reader who may read the source project. A members-only project's name is not shown to the rest.

**Approve and publish.** Approve writes a workspace draft through the existing `draftSkill` path with `From`. The reviewer then tests and publishes it with the existing routes. Approve never publishes.

**Versioning.**

- A name the workspace does not have becomes a new workspace skill, version 1.
- A name it has becomes the next draft of that skill. The reviewer sees a diff against the published revision.
- Later project revisions are proposed the same way, as Propose Update.
- After publication, the source project is offered Follow Workspace. It retires the project copy, so the name resolves to the workspace skill. It is never automatic. While both exist, the project copy shows "A workspace version exists".

**Decline.** The reviewer gives a reason of at most 300 characters. The proposer gets one inbox message with it. The proposal stays in History for 90 days.

**The suggestions.** Two new kinds use the RFC 0019 path: Low, in Alerts only, never in the badge.

| Kind | Raised when | For | Button | Done when |
| --- | --- | --- | --- | --- |
| `skill.proposed` | A proposal is open | Root owners | Review Proposal | It is approved or declined |

As built: `skill.proposed` is a suggestion kind (`spec.SuggestionKinds`, the console's suggestion button and kind copy, and the `SuggestionKind` enum in `api/openapi.yaml`). It is not a bus event, so the SDK event catalog and `TestCatalogComplete` are unchanged. Its recipients are the owners the root project names who may read alerts and write the workspace library (`projects:write` and `projects:govern`), else `role:admin`. It takes the RFC 0019 caps: 3 open for each recipient, so a fourth open proposal waits in Alerts while the Skills page lists it. Decline tells the proposer in their inbox, and so does publishing the approved draft ("launch-plan is now a workspace skill"); approving alone does not.
| `skill.ready_to_share` (phase 4) | A published project skill is 14 days old, ran 10 times for 3 people in 90 days, and has a passing test | The project's owners | Propose to Workspace | A proposal exists, or the skill changes |

### 4. Measuring contribution

Plain counts, shown where people already look. No score and no ranking of projects.

**For a project:**

| Signal | Definition | Shown in |
| --- | --- | --- |
| Skills shared | Published workspace revisions whose `From` is a skill of this project | The project's standing line (DES-162), as one field: "3 skills shared" |
| Reuse | Runs in other projects in 90 days that used a skill this project shared | The Learned sheet's Skills group |
| To review | Items in Learned waiting for a person | The Learned row |
| What it learned this week | Skills published or shared, decisions kept | A Learned section in the Weekly Update (`project_changes`) |

**For the workspace:**

| Signal | Definition | Shown in |
| --- | --- | --- |
| Where a skill came from, and its reach | `From`, and projects that used it in 90 days | Each skill's facts on the Skills page: "From Field. Used in 4 projects." |
| Shared this week | Proposals approved, by project | The Weekly Brief (RFC 0019 slice 5) |
| Reach | Share of project runs in 30 days that used at least one workspace skill | The Skills page header, one fact |
| Idle skills | Workspace skills with no use in 90 days | A suggestion `skill.unused` to root owners, Review Skill |

A count shows names only to a reader who may read them. Other projects add to totals with no name, as RFC 0007 does for spend.

### 5. Add-ons: one place for everything a workspace adds from outside

#### The kinds

Today the Store holds agents, and three other places hold the rest. One place lists them all. Each kind keeps its own install route and permission.

| Kind | Plain name | Installing creates | Who may install | Permission | Priority |
| --- | --- | --- | --- | --- | --- |
| Agent package | **Agent** | The agent at the package version. Its tools need the grants it shows before install. | Admin or agent manager | `agents:write` (exists) | Exists |
| Package of 2 or more agents | **Team** | The agents. Team is a tag on an Agent item, not its own segment. | Admin or agent manager | `agents:write` (exists) | Exists |
| Skill package | **Skill** | A draft in the chosen scope. It is tested and published before any run uses it. | Root owner for the workspace, project owner for a project, a person for themself | `projects:write`, plus write rights in the scope | 2 |
| Project template | **Template** | A template offered in New Project. Nothing runs. | Admin | `projects:govern` | 1 |
| Tool server | **Connector** | A tool server record. Its tools grant nothing until an admin accepts them and an agent's spec names them. | Admin. Each person then connects their own login when it is person-scoped. | `clients:write` | 3 |
| Slack or GitHub app | **Integration** | A client, through the provider's own approval. Its setup page opens. | Admin | `clients:write` (exists) | Exists, moves here |

**Not kinds of their own:**

- **Eval suites** ride inside the package they test. An Agent or Skill package may carry its suite, as RFC 0007 already asks of team packages. A suite alone, with no target, does nothing.
- **Automation examples** ride inside Templates as schedule offers. The Scheduled sheet's presets stay where they are.
- **Agent templates** stay in New Agent, where a person makes an agent. An installed Agent already tracks its base and can be changed.
- **Knowledge sources** stay inside a corpus in Knowledge, as today. Add-ons links there.

**What a Template holds:**

```
template
├── instructions, channels        exists
├── skills                        exists inline; new: library skills by name and version
├── agents                        new: names only; a missing one links to its Add-ons item
├── knowledge slots               new: named slots, for example "Customer docs", that an owner fills
├── schedule offers               new: for example Weekly Update; off until a person presses Add
├── starting work                 new: rows that open the Work list as Proposed
└── never                         memory, credentials, people, live integrations, files
```

**Save as Template** (phase 5) builds a template from a project: its instructions, channels, published skills, agent names, schedule offers and knowledge slot names. It runs the same content check as a skill proposal. A person with `projects:govern` publishes it to the workspace's templates, stored on `pkg/state` beside the built-in file. This is how a finished project gives its whole setup back.

#### Connections, Integrations and the Store

**Recommendation: merge the lists into one place, and keep each item's setup page where it is.**

- Add-ons lists every item, installed or not, with one install action each.
- An installed item opens the page that sets it up: an agent's page, a skill's page, a Slack app's settings, a repository's settings, or a connector's sheet.
- The Store page, Settings > Apps and the catalog half of Settings > Plugins are removed. Their addresses open Add-ons with a filter.
- Operations > Integrations keeps sources and link rules: resources, links, access, events and actions. It loses its list of clients, which Add-ons now holds.
- Your settings keeps **Connections**: the person's own logins and credentials, with Disconnect. It is the one place a person removes what acts as them.

Runner-up: keep the four places and link them to each other. It keeps four verbs and four lists, so it is not chosen.

#### The name and the place

**Name it Add-ons.** Nothing is sold, so Store does not fit (RFC 0007). Plugins already names a person's own page. Catalog names `pkg/catalog`. Extensions names a spec slot.

**Place it in the sidebar after Skills and Knowledge**, where draft #817 puts Store. Every signed-in person sees it. A person who may install nothing can still connect their own logins and add skills for themself.

```
Add-ons                                      [Search] [Add ▸ From Humagen | By URL | Upload]
[All] [Agents] [Skills] [Templates] [Connectors] [Integrations]
Installed
  ItemCard: mark, title, status Pill, one line, facts: kind · publisher · For everyone | Your login | Project
Available
  ItemCard ...
```

- **Installed first, then Available.** Installed means installed for the workspace, or connected by you.
- **Publisher on every card.** "Humagen" with the first-party mark for what ships in the release. A project's title for what a project published: a template, or a team package once RFC 0007 stage 1 lands. "Imported" with its source address for By URL and Upload. No other mark exists, because a self-hosted workspace has no registry that verifies.
- **Add from outside is untrusted.** By URL and Upload take a skill folder, a package file (RFC 0007 stage 3) or a tool server address. A skill lands as a draft. A package shows its grants before install. A connector's tools are held until accepted.
- **One list route.** `GET /api/addons` (`runs:read`) returns at most 200 items. Each has its kind, publisher and scope, the reader's status, and whether the reader may install it. Each kind keeps its own install route and its one permission.

#### A person's connector beside a workspace connector

| | Workspace connector | Person connector, for example a personal Gmail |
| --- | --- | --- |
| Scope tag on the card | For everyone | Your login |
| Who adds it | An admin, once | An admin offers it (`credential_scope: person`). Each person connects their own. |
| Credential | Shared (`credential_ref`) | The person's own (`PUT /api/me/credentials/{provider}`) |
| Status a reader sees | Installed, or Needs setup | Connected, or Connect: your own state only. Never who else connected, and no count. |
| Who it acts for | Agents whose spec names its tools, for anyone they serve | Only a run acting for that person, with a `person_tools` grant, in a turn only that person reads |
| What it teaches | Runs feed Learned as usual | Nothing. Runs that used it are private: no notes, no skill proposals, no Work rows, no use counts. |
| Removing it | The admin removes it for everyone | The person disconnects in Connections. The admin can withdraw the offer. |

The data guard checks every model call in both cases. Default deny holds: a connector grants nothing until an admin accepts its tools and an agent's spec names them.

### 6. Backend contract

Phase 1 adds these. Each route checks one permission in `Server.Handler`, and the platform checks the project role after it.

| Change | Route or file | Permission | Notes |
| --- | --- | --- | --- |
| Skill use record | `pkg/library` usage records | None | Written after admission. Bounded as above. |
| Usage on a skill | `GET /api/library/skills/{id}` gains `usage` | `projects:read` (as today) | Names only for projects the reader may read |
| Propose | `POST /api/library/skills/{id}/versions/{version}/propose` | `projects:write` | The caller owns the source project. The revision is published and in project scope. As built, `{"preview": true}` answers the evidence and the findings and writes nothing: the sheet shows them before Send. |
| List proposals | `GET /api/library/proposals` | `projects:read` | Root owners see all. A proposer sees their own. At most 50. |
| Read a proposal (as built) | `GET /api/library/proposals/{id}` | `projects:read` | The same readers. It adds the proposed revision's text, which the list leaves out to stay small. |
| Approve | `POST /api/library/proposals/{id}/approve` | `projects:write` | The caller may write the workspace library. Checks again, then drafts. |
| Decline | `POST /api/library/proposals/{id}/decline` | `projects:write` | The same caller rule. A reason of at most 300 characters. |
| Allow a word | `approve` body gains `allow: [word]` | As approve | Audited as `skill.proposal.allow` |
| Alert kind | `skill.proposed` | None | No route raises it. |

Every change updates `api/openapi.yaml`, then `make client`. A store that holds a proposal or a use record returns 404 for another tenant's.

## Phasing

| Phase | Name | It builds | Gaps it closes |
| --- | --- | --- | --- |
| 1 | Share a skill | The skill use record, proposals, the content check, `skill.proposed`, usage on the Skills page, Propose to Workspace and the review sheet | Missing 2, 3, 4 |
| 2 | The Work list | Work replaces Action items: assignments, handoffs and GitHub rows, the five Pills, marks, deliverable links, `GET /api/projects/{name}/work` (`runs:read`) | Missing 1, `project-no-work-list` |
| 3 | Learned | The Learned row and sheet, fix links on change cards, the Housekeeper's `skills` job | Missing 5 |
| 4 | Contribution signals | The standing line field, skill facts, the Weekly Update section, the Weekly Brief line, `skill.ready_to_share` and `skill.unused` | Missing 6 |
| 5 | Add-ons | `GET /api/addons`, the page, the redirects, Templates as a kind, stored templates, Save as Template | Missing 7, part 1 |
| 6 | From outside | By URL and Upload, Skill packages, Connector install, a suite target `skill`, eval pass rates as evidence | Missing 7, part 2 |

### The first phase

One branch from a fresh `origin/main`. It proves that a project can give a skill to the workspace, with evidence, on real models.

1. Use counts: every run that pins or loads a skill adds to its record.
2. Propose to Workspace on a published project skill, for its owners. The sheet shows the evidence and the check's findings before Send.
3. Root owners get one Low alert. Review Proposal opens the proposal beside the skill, with Approve and Decline.

What it leaves out: the Work list, Learned, the signals and Add-ons.

**Tests:**

| Package | Tests |
| --- | --- |
| `pkg/library` | `TestUseIsCountedOncePerRun`, `TestUseRecordIsBounded`, `TestPrivateRunsAreNotCounted`, `TestADeclinedProposalTakesNoRevision`, `TestProposalsAreCappedPerProject`, `TestAnotherTenantsProposalIsNotFound` |
| `internal/platform` | `TestOnlyAProjectOwnerProposes`, `TestPersonalDataBlocksAProposal`, `TestAProjectTermBlocksUntilAllowed`, `TestApproveChecksAgain`, `TestApproveDraftsAndNeverPublishes`, `TestOriginRunNeverCrosses`, `TestTheReviewerSeesOnlyTheSessionsTheyMayRead` |
| `internal/httpapi` | `TestProposeNeedsProjectsWrite`, `TestOnlyWorkspaceWritersApprove`, `TestDeclineTellsTheProposer` |
| Console DOM | Propose shows the findings and keeps Send off while one blocks. The alert's button opens the proposal. The usage line reads "Used 12 times in 2 projects by 4 people". |

**Demo on real models:**

1. Export `ANTHROPIC_API_KEY`. Run `make start` and take the Anthropic preset. Install Core.
2. Make the project Field from the Customer Account template, with the customer Globex. In it, ask the writer for a launch plan for Globex. (As built: the check finds Globex only where the project names it. The Delivery template has no customer, so a Field made from it does not.)
3. Open the answer's outcome and draft a skill, `launch-plan`. Test it and publish it in Field.
4. Use `/launch-plan` in three sessions as two people. The skill shows "Used 3 times in 1 project by 2 people".
5. Propose to Workspace. The check finds "Globex" in the instructions. (As built: Send stays on, and the sheet says a reviewer must allow the word; Send stays off only for personal data or a secret.) Edit the skill, publish it again, and propose again: no findings. Send it.
6. As a root owner, open Alerts. One Low row reads "Field proposes launch-plan". Review Proposal shows the evidence. Approve, then test and publish.
7. In the project Platform, `/launch-plan` resolves to the workspace skill. Its facts read "From Field. Used in 2 projects." (As built in phase 1: the workspace skill's provenance shows on its Versions tab, and its usage line counts its own uses. Field keeps resolving its own copy until Follow Workspace, which phase 1 does not build, so the workspace skill reads "Used once in 1 project by 1 person" after one use in Platform.)
8. Stop. Run `make start` again with the OpenAI preset and `OPENAI_API_KEY`. Repeat steps 2 to 7.

Capture Skills and the proposal before and after, at 1280x800 and 390x844, in light and dark. Write the results as text in the draft pull request, and keep the screenshots in the local library.

## Risks

1. **Leaks.** A reviewer could approve a skill that still describes one customer's process. The check catches names, not meaning. The proposal shows `From` to every reader, and Decline is one press.
2. **Noise.** Proposed rows and Housekeeper proposals pile up. Caps, the 28-day fold and opt-in proposals limit it. Measure dismissals before raising a cap.
3. **Counting the wrong thing.** Counting shared skills invites thin proposals. The signals show reuse, the caps limit open proposals, and nothing ranks projects.
4. **Hot path.** The use record writes once per admitted run that names a skill. It runs after admission and never fails the run.
5. **Shadowing.** A project copy hides the workspace skill of the same name. Follow Workspace and the "A workspace version exists" line make it visible.
6. **Revision cap.** A workspace skill fed by many projects reaches 32 revisions. Declined proposals take none, and a full skill is saved under a new name, as today.
7. **Housekeeping spend.** The `skills` job spends on turns. It is off until assigned, capped at 1 a project a day, and held by the housekeeping cap.
8. **Untrusted add-ons.** An uploaded package can name tools and agents. It grants nothing until install, and its grants show first.
9. **Moving pages.** Removing Store, Apps and the Plugins catalog changes where people look. Old addresses open Add-ons with a filter.

## How this honors the owner's decisions

| Decision | How this RFC keeps it |
| --- | --- |
| Projects have no tabs (#272, DES-082). | Work is the existing Action items section. Learned is one Setup row that replaces Memory. |
| Agents are independent of projects (#251). | A template names agents. It never owns one. No project agent is added. |
| Alerts is the one attention center (DES-071). | Proposals and nudges are Low suggestions in Alerts. |
| A suggestion never applies itself (RFC 0019). | Approve drafts. A person tests and publishes. Follow Workspace is offered, never automatic. |
| Weekly runs are never made silently (RFC 0019). | Template schedules are offers, off until pressed. |
| One control per job, no duplicate pages (2026-11-20 and 21). | Learned replaces the Memory sheet. Add-ons replaces three lists. Setup pages stay single. |
| Default deny. | A connector grants nothing until accepted and named. A skill draft runs nothing until published. |
| Every route checks one permission. | Each kind keeps its own install route. |
| Evals are deterministic. | The content check is a detector and a word list. No model judges. |
| Optional packages are installed by choice. | Add-ons installs nothing on its own. |
| Production is live and denies by default. | Nothing is shared, granted or published without a person's press. |
| Reference products give principles, not copies. | The layout takes installed-first, a kind filter and one Add. The name and look are Humagen's own. |

## Open questions for the owner

Each has a default, listed first.

1. **Who reviews workspace skills?** Root owners, as today. Alternative: a group named in the spec, `workspace.skill_reviewers`.
2. **May a person add a Work row by hand?** No. Work comes from turns, handoffs, schedules and GitHub. Alternative: one Add row that takes a title.
3. **Does a project term block a proposal?** Yes, unless the reviewer allows the word. Alternative: show it as a warning only.
4. **Does Add-ons replace Settings > Apps and the Plugins catalog?** Yes, with redirects. Alternative: keep them and link to Add-ons.
5. **Is the place named Add-ons?** Yes. Alternative: keep Store.
6. **Does the Projects table get a Skills shared column?** No. The standing line carries it. Alternative: a column hidden at narrow widths.
