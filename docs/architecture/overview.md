# Architecture

This is the plan of record. The [status table](#status) says what exists.

## What this repo is

Humagen is the composition. It owns the pieces that only exist once
the parts are put together: the call tree, governance, routing work to people,
and the stores behind them. It does not reimplement what it composes.

| Part | Owns | Repo |
|------|------|------|
| Event union, bus, egress, connectors, durable runtime, definition pinning | Transport and surfaces | [SDK orchestration](https://github.com/urmzd/humagen-sdk/tree/main/orchestration) (`github.com/urmzd/humagen-sdk/orchestration/...`) |
| Agent loop, tools, MCP client, RAG, evals, OTel | Runtime | [Humagen SDK](https://github.com/urmzd/humagen-sdk) |
| Sandboxed execution nodes, NGAC | Confinement | [SDK sandbox](https://github.com/urmzd/humagen-sdk/tree/main/sandbox) |
| Durable runs and replay | Crash survival | [SDK durable storage](https://github.com/urmzd/humagen-sdk/tree/main/durable) |
| Components and helpers for web, Slack and GitHub | Presentation | This repository: `packages/`, `internal/presentation/github` |

## The presentation boundary

The `packages/` UI libraries and `internal/presentation/github` are components and helpers only. They take data in as props and events and emit actions out.

The test for where something goes: if it needs a network call, a database or an
identity, it belongs in the platform or a surface host. The platform owns the wire. It reads orchestration's
`event.Envelope` into Humagen's run model and raises Humagen's actions as
events. `internal/wire` is the only place the two meet.

## The event flow

Every event is one `event.Envelope` with a typed body, and `type` is its only
discriminator, such as `message.posted.v1` or `run.completed.v1`
([orchestration's design](https://github.com/urmzd/humagen-sdk/blob/main/docs/architecture/orchestration-events.md)). A run goes:

```text
surface (console, Slack, GitHub, cron)
  -> ingress: a typed event on its channel (message.posted.v1, github.*.v1, cron.tick.v1)
  -> Platform.Invoke: the agent named, or each that joins (pkg/join); limits and policy (pkg/call)
  -> runtime.Accept: the definition pinned (name, version, digest, sub-agents, policy hash)
  -> durable: orchestration.turn.v2 activities; each turn is a turn.Runtime in a sandbox
  -> run.* events on the bus, on the trigger's channel, under the run's tenant
  -> egress: the sink of the channel's scheme (Slack, GitHub); the API's event stream; the journal
```

- **One bus, by channel and type prefix.** A subscription names a tenant,
  channel prefixes and type prefixes. An empty one receives nothing, control
  channels only reach a subscription that names them, and `run.usage` and
  `run.context` only one that names them. The tenant is the principal's.
- **Hops.** Each event carries `hops`; orchestration drops one over `DefaultMaxHops`,
  and an agent's own output never wakes it.
- **At least once.** orchestration keys a run by the event and its agent, so a
  redelivered trigger joins the run it started. Humagen keeps its own run
  ids (`runtime.AcceptOwn`), and a call key joins its run.
- **The model reads the catalog.** The trigger reaches the model as its
  catalog rendering, byte stable across replay. A sensitive body (human text,
  private host data) reaches the model but not egress logs or webhooks unless
  a subscriber opts in.
- **Who answers.** Humagen picks agents itself: by name, through the entry
  agent that owns each root session naming nobody (`internal/platform/entry.go`),
  or through the dynamic router (`pkg/join`). The Humagen SDK's channel membership
  (`humagen-sdk/orchestration/membership`) is not used, by decision: see
  [Who takes part, and the Humagen SDK's membership](projects.md#who-takes-part-and-the-humagen-sdks-membership).

## One primitive: the call

An agent is defined by a spec and runs in a sandbox. When one agent needs
another, it makes a call: a new run of the other agent, in its own sandbox,
raised as a tag on the bus and linked to its caller by an edge.

A subagent, a handoff and a delegation are the same call with a different mode.

| Mode | Context passed | Caller after the call | Answer goes to |
|------|----------------|-----------------------|----------------|
| Subagent | Explicit ordered messages | Waits, then resumes | The caller |
| Handoff, low-level API only | Explicit input | No automatic termination; ownership transfer is not exposed as an agent tool | The inherited surface |
| Delegate | Explicit ordered messages | Keeps working | The inbox, later |

### One origin, two lifetimes

Every run belongs to one origin: the run a person, a schedule or a trigger
started. Runs nest under it as deep as the limits allow, and each records its
origin, its caller and how it was called.

| Lifetime | How it is started | If the caller fails or is stopped | When the caller answers first |
|----------|-------------------|-----------------------------------|-------------------------------|
| Attached | An `agent` call, which waits | It is stopped, and so is all that is attached to it | The caller is held open until it ends |
| Delegated | An `agent` call with `background: true`, or a low-level delegate or handoff call | Nothing. It carries on | Nothing. The caller is done |

What a delegated run attaches dies with it, not with whoever delegated to it.
A run stopped this way is `stopped`, not `failed`, and says why.

### Stopping a run

A stop is the runtime's, not the platform's. `POST /api/v1/runs/{id}/stop` and a
Slack stop button both call orchestration's `runtime.Stop` with a reason and who
asked. The runtime records the request on the run in the the durable ledger
(`runtime.WithStopLedger`), so a run still in the queue or between attempts
honours it whenever it starts, and publishes it on the bus to the attempt
executing the run, which cancels the model call in flight and any running
tools, and ends the run with `lifecycle.stopped` carrying what the agent had
said. "Stopped" means cut short: the agent loop judges it, and a turn that had
finished its answer before the request took effect ends `completed`.

| State | Status | `stopping` | What it means |
|-------|--------|------------|---------------|
| Asked | unchanged (`accepted`, `running`, `parked`) | `true` | The request is published. The run can start no further calls from this moment. |
| Stopped | `stopped` | absent | The runtime confirmed it. `answer` is the partial answer people saw, `cause` is the reason. |
| Finished first | `completed` or `failed` | absent | The turn ended before the request reached it. It is reported as it ended, never as stopped. |

The route answers 202 with `stopping` while the run has not ended and does not
wait for it. A run that has ended is answered 200 as it is, so asking twice is
safe. The runtime gives a turn `StopGrace` (ten seconds by default) to wrap up
before it cancels it, and the run still ends stopped. A run in the queue stops
before its first model call when a worker picks it up.

After asking, the platform reads the ledger (`runtime.StopRequested`). A run
the ledger holds no request for had already ended there, so it is settled from
the ledger at once and the route answers 200 with how it ended. When the runtime cancels a
delegation because the caller was stopped (`runtime.ErrStopped` as the
context's cause), the run Humagen started for it is asked to stop too.

A run parked on a person is stopped the same way: the runtime resolves its
question as stopped and ends it without calling a model, and its inbox message
settles as stopped, with the cause.

A run that has answered and is only held open by what it attached has no turn
left to interrupt, and was not cut short. What is attached to it is stopped
through the runtime, and once they have ended it completes with its answer.

If the runtime cannot carry a stop (`runtime.ErrStopUnavailable`, a bus that
cannot be subscribed to), the request fails closed: the run is still marked
`stopping`, so it starts nothing more, the route answers 503, and the run ends
as its own events say. It is never reported stopped while it is still working.

A stopped turn is kept in its conversation. The next turn is sent its partial
answer followed by orchestration's `StopMarker` line. Who stopped it and why is not
sent to a model. Housekeeping (titles, memory) does not run after a stopped
turn, an eval case that was stopped is a failed case, and a stopped run counts
as `stopped` in the statistics, not as active.

### Detached branches

The child is a durable run of its own, with its own journal, context window and
topic (`agent:<name>:<runID>`). The caller holds a reference and a result, never
the child's work. Each branch compacts alone, and a tree can spread across
nodes.

Humagen exposes one `agent` tool for allowed targets: `{agent, title, brief,
background?}`. The calls endpoint takes ordered messages, examples and
references, with a discriminated return contract.
The harness resolves and freezes inputs, injects the return instruction, and
validates results. See [Agent calls](agent-calls.md) for the contract and lifecycle.

## Governance rides the edge

| Concern | Rule |
|---------|------|
| Cost | A child leases budget from its caller and settles when it completes: the lease is released and what the child spent, priced by the runtime, becomes the caller's. Limits apply to the whole tree: every run counts against its root's project and client. See [Usage and spend](#usage-and-spend). |
| Access | A child gets the intersection of its spec's access and its caller's grant. It is never wider. |
| Consent | Both sides agree to a call. The caller's spec names the callee in its spawn allowlist, and the callee's call policy (`pkg/callpolicy`) admits the caller: `anyone`, only the agents it `listed`, or `none`. The policy also says which admitted calls wait for a person (`never`, `always`, or callers not `trusted` when `unlisted`), who approves them, and how long they wait. A refusal names the side that refused. The `agent` tool offers only the agents both sides agree to. |
| Shape | Depth and fan-out are capped. The zero limits allow no calls. |
| Tracking | Root, parent, depth and trace context travel with the tag, so telemetry shows one tree. |
| Stopping | Stopping a run stops everything attached beneath it, through the runtime. What it delegated carries on. |

## Usage and spend

The runtime reports what every model call used (orchestration's `usage` family,
v0.10.0 and later): tokens, cost from the Humagen SDK's price catalog in integer micros
of a currency, and the model's context window. Humagen counts it, holds it
against limits, and stops what goes over.

### Counted once

| Source | When | Key | What it adds |
|--------|------|-----|--------------|
| `run.usage.v1` on a run's stream | As each call completes | The runtime's `accounting_id` | The call, to the usage ledger, under the run's place |
| The run's total (`run.completed.v1` or `run.stopped.v1`, else the ledger's output, else `runtime.RecordedUsage` for a failed run) | When the run ends | `run:<id>` | Only what the calls already counted for the run do not cover: a call whose event was missed |

The platform's observer sees every event (a subscription with no kind filter
receives the usage family). A redelivered call, a redelivered terminal event
and a reconciler pass all find their key already counted and add nothing. A
run is counted as the larger, field by field, of the calls seen for it and its
settled total, and both are kept after it settles: a call whose event arrives
after the settlement (the call a stop cut short is reported late, while the
settlement runs from the reconciler or the stop) adds only what goes beyond
the settled total, in either order. Once a run has settled its `spent` no
longer moves, since it has settled into its caller. A run's settled total is
its own calls (`RunUsage.Own`), never the runs it called, which settle their
own: each model call in a tree is counted once, in the run that made it.

Every ledger entry is stamped with the server's clock when it is appended
(the call's own time is kept as `event_at`), and counts in the period its
stamp falls in, whatever order entries arrive in. Counts are kept per scope
and UTC day as entries are applied, so judging a call reads at most 62 days
of totals.

### Roll-up

An attached run (tagged, the caller waits) is rolled up into its caller: once
it has ended and the ledger records it, the Delegator calls
`runtime.ReportChildUsage`, and the caller's `usage.children` and `usage.total`
include it, once. A run the platform ends from the ledger, before it has
observed the run's final event, is ended with the usage the runtime recorded
in the same write, so a caller that reads it as ended reads all it used and
does not leave it out. A delegated run (a background `agent` call) is not rolled up: the turn
that handed it over has moved on, so there is no turn to report it to. Its
spend is the same request's work, so it counts against the same budgets: every
run in a tree counts against its root's project and client, its own agent, and
the workspace. The run manifest's `usage.total` sums every run's own calls in
the tree, attached and delegated alike.

### Enforced

| When | What is judged | What happens |
|------|----------------|--------------|
| A run asks to start | Spend and tokens in the period, with runs and concurrency, under one lock | A scope that has reached its spend limit, to the micro-dollar, or its token limit refuses: 402 for spend, 429 for tokens, with the limit, the policy and its version, and `resets_at` |
| A call is counted | Spend and tokens of every scope the run is in (`policy.Exceeded`), each limit raised for this run by what people granted it there this period | At the warning threshold, one budget alert and one inbox message per scope and limit while it is open. At the limit, the run is stopped through `runtime.Stop`, with a reason naming the limit, the scope and the policy version, a `halted` notice, and one alert. Every other run in the scope is stopped at its own next call. Where the policy's action is `approve`, the run is held for a person instead (see [Approving a run at a limit](#approving-a-run-at-a-limit)); a limit that blocks outranks one that approves |
| A run with a lease spends | Its `spent` plus what it has handed to calls still working (`granted`), against its `lease` | Stopped through the runtime once the two reach the lease |
| A called run ends | Its lease and its spend | The caller's `granted` releases the lease and its `spent` gains what the child spent. If the caller has already settled, the spend climbs on to the nearest ancestor still open, or the root |

An agent's own calls, waited on or in the background, lease from a metered caller
without naming an amount: each is granted half of what the caller has left.
What is left is read from the calls already counted, and the model call that
asked may not be counted yet, so the other half holds room for it; everything
is trued up when the call settles. A caller with nothing left is refused. A
stop at a limit that could not be requested is asked again at the run's next
counted call. Housekeeping runs are never refused or stopped once started,
and what they spend is still counted. A housekeeping job is held before it
starts at a spend or token limit, or at the workspace's daily housekeeping
ceiling (`workspace.housekeeping`), and does without its model.

### Approving a run at a limit

A policy whose `action` is `approve` names what one approval grants:
`max_grant` (micro-USD) with a spend limit, `max_grant_tokens` with a token
limit. A run in flight that reaches that limit is not stopped. The platform
asks the runtime to hold it (`runtime.Hold`, topic `budget`), and the run
parks at its next batch of tool calls, before any of it runs: one model call
after the one that reached the limit, since that call's usage is reported as
it ends. A `held` notice is written to the usage ledger.

The question is a `budget` question: an approval in the inbox (kind
`approval`, part kind `budget` with the scope, limit, usage and grant), on the
run and in Slack, from Limits. Anyone who reads the run sees it; only
`billing:write` is offered its actions or may answer it.

| Answer | What happens |
|---|---|
| Grant (`approve`) | The run may use the policy's grant more in that scope, in the policy's period. The amount is read from the policy when the grant is made, never more than the question offered; a policy no longer `approve` grants nothing and the answer is refused. The grant is a `granted` entry in the usage ledger with the run, scope, limit, policy version and who granted it, and the run carries on. Reaching the limit plus what was granted holds it again |
| Stop (`deny`) | The run is stopped, with the note as its cause, and the batch it held never runs |
| Nobody answers in time | The same as stop: a hold defaults to a denial |

A run is held once per scope, limit and grant. A hold the runtime cannot
record stops the run as before, so a limit is never left unenforced. A run
asking to start at an `approve` limit is refused as at a `block` one: there is
no run yet to hold. Grants are read from this process's usage ledger (written
to the store and replayed at start), not from the shared counters.

### Unpriced calls and other currencies

A limit is in US dollars. A call the Humagen SDK could not price (a model with no rate
card) and money in any other currency are never counted as zero dollars and
never compared with a dollar limit. They are counted apart: `unpriced_calls`
and `other_costs` on the run, on `GET /api/v1/usage`, and in Analytics, where the
spend is shown as a lower bound. The first such call in a scope with a spend
limit raises one alert, open until settled, saying its spend is a lower bound.
Tokens are counted for every call, priced or not, so `max_tokens` on a policy
is the bound that holds whatever the price.

### Where it shows

| Surface | What |
|---------|------|
| `GET /api/v1/runs/{id}` | `usage` (own, children, total, context), `spent`, `granted` |
| The event stream and `listRunEvents` | `run.usage.v1` and `run.usage.child.v1` |
| `GET /api/v1/usage` | `spend` (used, limit, `unpriced_calls`, `other_costs`) and `tokens` per scope |
| `GET /api/v1/analytics` | `usage` per group: calls, tokens, spend, unpriced calls |
| Console | The run's Activity page (calls, tokens, cost, context), the session gauge's context edge, Analytics, Limits |
| Slack app | Nothing on a turn. Usage is not shown on a turn in the console either, so the shared adapter carries none (see [clients](../reference/clients.md#usage-on-a-turn)). A finished answer ends with the arrow to its conversation in the console, and offers no Run Details button. A click on the button older answers carry still shows the run's `usage` and elapsed time to that person alone, read as them (see [Slack](../reference/slack.md#steps-command-output-and-run-details)) |

## People in the loop

A run that needs a person parks on a question. orchestration (v0.11.0) owns the
waiting: the question is recorded on the run in the ledger, the run holds no
worker while it waits, and the first answer recorded is the answer. Humagen
owns who is asked and where.

A batch of tool calls that each wait (several approvals, several `ask_person`
questions, several calls to other agents in one model message) parks the run
once on all of them. `run.parked.v1` carries `question`, the first, and
`questions`, all of them, when there is more than one; `run.resumed.v1` carries
`answer` and `answers`. Each question is still answered on its own, and the run
resumes when every one is answered. Calls to other agents in one batch start
side by side. A person may approve or deny several approvals of one run in one
request (`POST /api/v1/runs/{id}/answers`, `Platform.AnswerQuestions`): it answers
exactly the questions it names, at most 20, each with the checks of a single
answer, and says of each whether it was answered, settled before, refused and
why, or no longer waiting. The batch card in the console and in Slack sends the
calls it listed or the ones ticked, never every call that waits.

| Question | Raised by | Answered with |
|---|---|---|
| Budget | The platform, when a run reaches a limit whose policy asks for approval (`runtime.Hold`, see [Approving a run at a limit](#approving-a-run-at-a-limit)) | `approve`, which grants the policy's amount and resumes the run, or `deny`, which stops it. Answered by `billing:write` only |
| Approval | A call to a tool the agent's spec lists in `approvals` | `approve` (optionally with edited `arguments`, checked against the tool's schema, and for a call that acts as a person, `tool.acts_for_person` on the run and in the inbox, only by that person, so every approval card says so and none offers an edit of it) or `deny` (with a note the model is shown). In a run whose answers may reach a person's own credentials, only that person edits any of its calls or adds a note, and the question names them (`steered_for`), so an agent's approval queue offers nobody else a note |
| Choice | The agent calls `ask_person` with `options` | `choose` one option |
| Reply | The agent calls `ask_person` without options | `reply` in words |

### The approval agent

A session's approval mode is the person's choice, stored on the session:
`ask` (Ask, the default) or `auto` (Auto). A session stored as `decide`, Run
and Answer before it became part of Auto, reads as `auto`, and the API still
takes `decide` as `auto` (`threads.ApprovalModeOf`). In Auto, the built-in
approval agent (`approver`, `internal/platform/approval_agent.go`) decides an
approval of a tool call the action policy leaves to a person, in a metered
run of its own with structured output (`pkg/approve`), and answers as the
person who chose Auto, with the roles they held then, less any they no
longer hold. Auto also hands it a choice or a reply an agent asks
with `ask_person` (`internal/platform/approval_questions.go`): it answers only
what the session already settles, through the path a person's answer takes,
and never a question asked of anyone else, in work someone else asked for, or
that the person could not answer themselves; those are handed over without
asking it. A write with a person's own plugins (`person_tools`) is never
handed to it: it waits for that person, and so does every question in a
conversation that has read with a person's own account. `ask`, a denial of a question, an answer that is not one of the
options, a failed run and an unreadable answer all leave the question for a
person. Each decision and hand-off is audited as `approval.judged` and kept on
the question's card (DES-057, DES-079).

### Who is asked

Who may answer is decided from the run's pinned revision, so revising an agent
does not change who may answer a question a run already asked:

| Question | Who may answer |
|---|---|
| Approval | `approvers` when the spec names them, else anyone in the workspace. Never the person whose request raised the run, nor the person who started the tree it is in, by any name they go by (a Slack user is also every principal a Slack client of the run's team maps them to, pinned when the run starts), unless the spec sets `self_approval`. orchestration's `AnswerRequest` takes no requester alias, so Humagen checks this before it asks the runtime. A GitHub actor is mapped to no principal, so self-approval there is not detected |
| Choice, reply | `answerers` when the spec names them, else anyone in the workspace. A run whose answer may reach the credentials of the person it acts for (it, or a run that called it, acts for a person and is answered by a revision granted a person-scoped tool provider, or granted `person_tools` and either having used a person's account or answering where that person alone reads with a server of theirs pinned) is answered by that person alone, since an answer steers what its tools, and its callers', are asked next: the question is addressed to them, and anyone else's answer is refused (`maySteer`, `steeredFor`). When `answerers`, a called agent's own for what it asks, leaves that person out, nobody may answer: the run waits until the question expires and takes its default, or until it is stopped |

The console chooses directory people by `@handle`. Agent revisions, call
policies and alert rules keep their sign-in subjects on the server and show
handles to their editors. For an unavailable private subject the editor gets
a reference that preserves that recipient when it saves the same record.
Saving a reference checks its original record during the write. Restore
reads references from the selected historical revision and checks the
current revision before replacing it.
`approvers` and `answerers` name principals by subject and this workspace's
roles as `role:<name>`. The runtime asks Humagen for a person's roles
(`runtime.WithRoles`): the roles they signed in with, or for a person a surface
answers for, what the authorization policy grants their subject. Anyone else
holds no role, so a role admits nobody it was not asked about.

Each question becomes one inbox message (kind `approval` or `clarification`,
with an `approval`, `choice` or `reply` part), addressed to exactly those
people: a reader sees it only when the spec names them or a role they hold,
and the requester never sees an approval of their own call. The agent's
`asked_of` hint narrows that to whom it asked, when that is one of them; it
admits nobody. A question whose rules cannot be read is addressed to nobody.
Answering needs `runs:write` as well (for a person a surface answers for,
their own grant must include it, not only the surface's credential's), and the
runtime checks who may answer again before it records anything.

Addressing routes a question to its inbox; it is not confidential. The
question and an approval's arguments are also on the run, its event stream
and its manifest, for anyone with `runs:read`. See
[security](security.md#the-inbox).

### Answering

From the inbox (`resolveInboxPart`), on the run (`answerQuestion`), or in Slack,
an answer is one call: `runtime.Answer`, with the person as `By` and the
credential's own subject as `Via`. A refusal is 403 and changes nothing. A
second answer, or one after the question expired or its run was stopped, is
answered with the message showing what was recorded. The decision is recorded
in the inbox's record of changes, with who answered and, for a surface, which
surface user.

The message settles in place when the run resumes (`approved by olu`,
`chose eu-west`), when nobody answered in time (`expired`, with the default
the run carried on with: a denial for an approval), when the run is stopped
while it waits (`stopped`, with the cause), and when the run ends without an
answer (`closed`). A run is woken through the queue as soon as it is answered
or stopped (`runtime.WithWaker`), and at its question's deadline, so a default
applies when it is due. Questions wait a day by default (`QuestionTTL`).

### Called runs

An attached run (tagged) that parks shows its question on its caller's stream
as `lifecycle.child.parked` (`runtime.WatchChildQuestions`), and its message is
addressed by the called agent's own spec. The caller keeps waiting in the
Delegator, holding its place, while the called run holds none. orchestration's
`WithChildRuns`, which frees the caller too, is not used: it starts the child
inside the runtime, so the call would bypass Humagen's call path (the spawn
allowlist, depth and fan-out, the lease, admission and spend, the call tree,
and the conversation and sandbox the child shares), and it has no hook for a
host to make or refuse that call. Usage is rolled up as before, by the
Delegator's `ReportChildUsage`, once per child. Since one place is always kept
for work that waits on nobody, parents waiting on parked children can refuse
new attached calls (`ErrBusy`), never hang.

### Calls held for a person

A call the callee's policy holds for a person is decided by `callApproval` in
`internal/platform/call_policy.go`. The `agent` tool declares it as its
per-call approval, the wrapper every run tool passes through is a
`native.Approving` tool (`humagen-sdk/orchestration/turn/native`), and orchestration's
host call tool wrapper forwards `Approving`, so the runtime parks the caller on
an approval addressed to the policy's approvers (`role:manager` and
`role:admin` when it names nobody, so a held call is never open to the whole
workspace). The call goes through only when a person approved that very tool
call; otherwise the callee refuses it. The question waits the policy's
`expires_seconds` (`ApprovalRequest.ExpiresIn`, capped by the runtime), then
is denied.

## Decentralized

A peer node is a connector. One node addresses an agent on another the same way
it addresses a Slack thread, so a cross-node call is a tag with a route.

This depends on execution nodes that publish to the bus themselves. Today
orchestration streams out of the sandbox through an in-process channel, so every
agent runs inside the serving process.

## Storage

Target the Postgres wire protocol. AlloyDB is one deployment of it, not a
requirement.

Every store has one choice, memory or Postgres, made in one place:
`platform.Config.Backends`, which `humagenctl serve -state=postgres` fills from
`HUMAGEN_POSTGRES_URL` through `platform.OpenPostgres`. Agent definitions are
kept by `pkg/agents` on `pkg/state`, and orchestration's `pkg/durable` keeps anchor's
run ledger and queue. Humagen's own stores do not each get a SQL copy of
their rules. They keep their records in `pkg/state`: a namespaced,
tenant-scoped document store with a Memory and a Postgres backend, one table,
held to one conformance suite. Every store reads and writes it per request
(RFC 0004, horizontal data): it holds no copy of its records in memory,
replays nothing at start, writes before it reports a change, and writes
nothing behind. A cache in front of a store is kept only where dropping it
changes no answer: a record that never changes, or one checked by version.

Memory is files. `pkg/drive` keeps versioned file trees, one per person, per
project and per agent, with each version's manifest (path, content hash,
size) and the trees' heads and open proposals on `pkg/state`, and the content
once per tenant, by hash, in the configured blob store. A deployment whose
blob store is in memory keeps memory's content beside its manifests instead,
so a restart that keeps a note's place keeps its text. Versions and content
are read when asked for and held in a bounded cache. `pkg/memory` is the
notes' view of those trees: a note is the file `notes/<id>.md`, approved at
the head and pending as a proposal. The notes kept in its old namespace move
into files once, at start ([RFC 0004](../rfcs/0004-isolated-runs-and-person-context.md#memory)).

`Lookup` reads one record with its version, `List` reads one page of one
tenant's keys by prefix, at most `state.MaxList` (1,000) records, with a
cursor, and an op may name the version it read (`state.PutAt`,
`state.DeleteAt`) or require no record (`state.Create`): a write whose record
moved fails whole with `state.ErrConflict`, and the store reads again and
retries (`state.Retry`, `Table.Update`). Every record's version is 1 when it
is written and one more on every write after; rows from before versions read
as 1. The rules for a store:

- **The tenant is the shard key.** A request reads one tenant, never a scan
  across tenants. A background loop that walks tenants pages a namespace's
  tenant directory (`state.Tenants`).
- **A key starts with what a request pages by**, so a page is a prefix: a
  run's call tree under `t:<root>:`, a conversation's messages under
  `m:<conversation>:`, ordered by `state.Seq`. A list ordered by activity
  keeps an index key moved in the same write as the record.
- **A write changes one tenant**, all its records and index keys at once. A
  link to another tenant's record is its id, and work across tenants is a run
  that retries, not one transaction.
- **Every read is bounded**: a page, a row cap (`state.Table.All` fails past
  its cap), and caps on what a tenant may hold, enforced on write by a count
  kept in the same write.
- **An event folded twice changes nothing.** Until delivery is split between
  replicas, every replica folds every event, and a takeover may fold a few
  again: the run index folds a lifecycle event only past the run's last
  sequence and a usage report once by its accounting id (or `run#seq`), the
  journal keeps an event once by run and sequence, and the usage ledger
  counts an entry once by its key.
- **The database is the truth.**

`state.OpenPostgres` migrates the table and takes no lock, so any number of
processes may open one database. Records an older release kept in another
layout are moved once, by whichever process opens a store first, behind a
marker in the tenant `""`; each move is a conditional write, so processes
opening together move each record once. `Load`, which reads a namespace
across tenants, is used only for those moves. Stop every process of an older
release before a newer one starts: an older release keeps its stores in
memory.

The run index (`pkg/runs`, `runs.v2`) is the busiest: a run under `o:<seq>`
with its number under `i:<run>`, runs in flight under `a:`, call trees, a
conversation's turns, a conversation at a glance (`s:`) and its place in the
activity order (`u:`), and project counts, all moved in the run's write. A
caller's count of attached runs still working moves in the same write as the
attached run's ending, so a stop asked through any replica, and a caller
settling on one while its call ends on another, agree. Threads, the inbox,
the journal (100,000 events per tenant), memory and drive, artifacts,
knowledge and the catalog, projects, people and the rest follow the same
rules; each package's doc gives its layout.

The usage ledger's counts are the exception: on Postgres they are kept in the
database, not in memory (`usage.Counters`, tables `humagen_usage_*`). Every
change to the counts is one transaction that moves them and writes the ledger
entry that moved them (`state.WriteTx`), with the entry's key from a database
sequence. A call's spend is counted once by its key whichever process saw it,
under the tenant's advisory lock, since it reads and rewrites its run's row.
Entries, notices, grants and a run's spend are read from the database, paged
and capped, so a grant approved through one replica is judged by every
other.

The counts an admission moves, runs started and runs in flight, are striped:
`usage.Stripes` (8) rows per scope (`humagen_usage_admits`,
`humagen_usage_slots`, locked through `humagen_usage_stripes`). A policy's run
and concurrency limits are quotas (`usage.Quota`) that `usage.Ledger.Admit`
takes in the transaction that counts the run. A limit is split into a share per
stripe; an admission locks one stripe at random in each scope it has a quota in
and goes ahead when that stripe has room, counting every other stripe at its
share or its count, whichever is more, since no other stripe can pass that
while this one is held. When it has no room, the admission locks every stripe
of those scopes, in order, and goes ahead on any stripe if the total has room.
So the limit is exact, an admission is refused only when the total has reached
it, and admissions far from a limit do not wait on each other; one with no
quota takes no lock. The judge decides the rest (spend, tokens, a lease's size)
and warns, on the counts as they are. Counts a release before stripes wrote
are read as stripe 0. The first start on a database fills the counters from the
ledger's entries. On memory the counts stay in the process.

A check and the write it allows that span records are one step in every
process through `pkg/locks`: a lock on one key (a namespace, a tenant and a
record), taken Exclusive or Shared. On Postgres (`locks.Postgres`,
`Backends.Locks`, set by `OpenPostgres`) a lock is an advisory lock on a hash
of the schema and the key, held in a transaction on a pool of its own (as
large as the stores' pool, connections opened when used and closed after a
minute idle), so a crash or a lost connection frees it. A holder takes the
key in its process first, so holders in one process wait for each other
without a connection each, and a lock taken while its context carries another
is taken in that lock's transaction, so holders that nest never wait for a
second connection. In memory the locks are the process's. The platform holds
them on one record each, never on a workspace (`internal/platform/locks.go`,
in the order they are taken): an alert's review, a project fork's
destination, a run's calls and its stop, a thread's place (a move or a share
holds it Exclusive, a run filed there Shared), a run's admission by tag, a
run's answers, and a tenant's storage. Admission's own lock is the
process's, taken after all of them; the run fold takes it only for an event
that can end its run. A conversation's scratch directory is on its host's
disk, so its lock is the process's, per directory, and is never held while
files are copied to or from a sandbox instance or storage.

The event bus is on the same database: orchestration's `bus.Postgres` keeps events in
`orchestration_events` (with `orchestration_event_runs` and `orchestration_event_tenants`) and wakes
readers with LISTEN/NOTIFY on one connection per process, whose payload is the
tenant published to, so only that tenant's readers query. It is the default
whenever the stores are on Postgres, and there is no Redis bus. Each tenant's
events have a position of their own (`tseq`), taken under an advisory lock per
tenant, so publishes to one tenant are serialized and publishes to different
tenants do not wait on each other. Egress, the observer and orchestration's dispatch
read through consumer groups (RFC 0006): a cursor and a lease per group and
tenant in `orchestration_consumers`, so one replica at a time handles a tenant's
events for each, another takes over when its lease expires (15 seconds by
default), and it resumes from the last cursor committed. The observer's two
groups may be split into parts by run (`execution.event_partitions`,
`internal/platform/event_partitions.go`): part `fnv32a(run) mod n` of each is
a consumer group of its own, so one run's events stay in order on one
replica while a busy tenant's runs fold on several. Each process folding
events writes a record in the shared store every 5 seconds
(`event_members`), and joins only the parts it owns by rendezvous hashing
over the live records, so a start or a stop moves only its share; a process
that starts watching a tenant tells the others through `bus.Notices`. Until
the bus can read one part in its query, each part's member reads the
tenant's whole run stream and passes over the other parts' events. The run
fold hands a run that ended to a pool of 32 workers in its process
(`internal/platform/endings.go`), so its completion actions never hold the
events behind it. A process stops watching a tenant whose newest position
on the bus has not moved for 10 minutes and that has no run unfinished
(`internal/platform/idle_tenants.go`): its observer parts, egress and system
event groups stop and release their leases, and the tenant's next run,
system event, watch notice or unfinished-run scan watches it again, its
groups reading on from their cursors. The durable Postgres
queue still has no delta log; the bus carries every event, so streaming does
not need it.

The in-memory bus reaches one process only: two replicas on it would each
miss the other's events, with no error. So more than one replica on it is
refused (RFC 0006, change 8). A deployment declares its replica count as
`server.replicas` (or `-replicas`, 1 when left out); `humagenctl config check`
refuses a file that declares more than one with a memory bus (a bus left out
is memory unless the file says `stores.kind: postgres`), the start
refuses it on the bus it opened, and the Helm chart refuses `replicaCount`
or `autoscaling.maxReplicas` above 1 with memory stores or
`system.spec.bus.kind=memory`. The message names the fix: stores and the bus
on Postgres, or one replica.

The inbox's and the threads' change notices (`Watch`, which feeds the event
stream and a conversation's live updates) reach every replica through
`bus.Notices`: Postgres NOTIFY on the channel `orchestration_notices`, with no table,
scoped to the schema and carrying the tenant, and one LISTEN connection per
process. `pkg/notice` keeps each process's watchers, tells them at once, and
queues the notice for the others (at most 256 waiting, 2 seconds a send, 2 KB
a notice); a process does not hear its own notice twice. A notice is lossy: a
watcher not keeping up, a full queue or a dropped connection loses one, and
the watcher fetches again on the next. On memory a notice stays in the
process.

A worker stopping mid-claim on Postgres no longer leases a run to nobody:
since anchor v0.5.1 the queue waits out a claim it has already sent, for up
to 5 seconds after the stop, and the worker hands back unexecuted a run a
claim returns after it stopped. Before, the database could carry out a claim
the worker had given up on, and the next process could not resume that run
until its lease ran out, 30 seconds later.

A run delivered again to the process still executing it, because its lease
lapsed under the attempt at work, is handed back to the queue uncharged and
offered again every second until that attempt lets go
(`TestARunDeliveredAgainWhileItsFirstAttemptWorksCompletes`); a lease that
lapses still costs the run one failure. The wait is bounded: 5 seconds after
the attempt's heartbeat is told its lease is gone, or one lease (30 seconds)
after the run first came back if that heartbeat says nothing, the next
delivery is taken whether or not the attempt let go
(`TestTheGateStopsWaitingForAnAttemptToldItsLeaseIsGone`,
`TestTheGateStopsWaitingForAnAttemptWithNoHeartbeat`).

## Limits at scale

Admission and spend are counted in the shared store on Postgres (see [Storage](#storage)): two processes on one database cannot both admit the last run a limit allows, and each sees the other's spend at its next read. Admission is striped, so it no longer waits on one lock per tenant: 32 racers admitting into one tenant from two processes went from about 350 to about 3,500 admissions a second with no limit, and from about 310 to about 2,000 under a run limit (Postgres 17 in Docker on a laptop; `BenchmarkSharedAdmission`). Spend is still counted under one lock per tenant. The stores read and write per request and `pkg/state` takes no lock, so the chart allows more than one replica; delivery, the observer and the loops that must run once are shared between replicas by consumer groups and process roles, which land separately.

| Limit today | What it needs |
|-------------|---------------|
| Client secret values are kept in the database as written | A secret manager behind `clients.Secrets`, or encryption at rest |
| Lists that span a tenant (a page of conversations, a summary, a search) read at most 20,000 records from the newest, and a search matches words over that window or a stored token index rather than a search engine. | A search outside the record store |
| A client changed through one replica is seated on the others within 2 seconds, polled from one change count; a webhook in that window is looked up at once only if no other unclaimed request read the count in the last 250ms. A connector's stream state (the message a run is editing) is in its replica's memory, so a reseat or a lease takeover starts a new message | A change notice pushed to every replica, and stream state kept with the run |
| A download reads the whole file into memory, which the 2 MB cap makes safe | Streaming, before the cap is raised |
| A conversation's room (`pkg/rooms`) counts its readers per server, so `rooms.coalesce_above` is per replica, and each room reads the tenant's whole run stream once and keeps its conversation's events. The workspace-wide stream the console's lists follow is not coalesced: every reader with it open is still sent every run state change and thread notice they may read | The bus sharded by conversation (RFC 0004), and the lists' stream moved onto rooms |
| The journal keeps 100,000 events per tenant, each twice (by time and by run), and a query looks at most at 10,000 | A retained event store |
| Run admission is one step, per process, with the writes to what it reads besides a thread's place and the run's tag: an agent's setup, skill defaults and pause, an assignment, a handoff record, a private-context mark. A GitHub run's session is chosen inside admission, so it holds no thread lock. Across replicas such a write and an admission can interleave, and an admission may see for a moment the place of a run another replica has just ended | A lock per agent, assignment and run, taken by the write and by admission, as a thread's place is (`internal/platform/locks.go`) |

## Status

- A completed turn claims its pending summary extract and publishes `session.summary_due.v1` in the same Postgres transaction. Each session alert has a dedicated inbox notice consumer, with notification repair as a backstop. Event handlers can take ordinary work through the same grants as other agents.

- A failed turn is one callout, retried in place and reported as a bug.
  The callout says what failed in plain words from the run's real error
  (`failureLine` in `packages/adapter`: the data guard, a model provider's
  error or timeout, a limit, the sandbox, a checkout, a refused tool, a
  missing connection; "It failed on every try" only when nothing more is
  known), its tries and the alert it opened, and each try behind Show
  Details. `POST /api/v1/runs/{id}/retry` (`runs:write`) asks it again in its
  conversation by the inbox's rule; `POST /api/v1/runs/{id}/report`
  (`runs:read`) keeps a report on the run's record (`runs.Report`, one per
  run, bounded), and the project's action items list it as kind `bug` to
  whoever may read its conversation. Mark Done moves the bug to completed action items and preserves the original report. Every run is given `runs.MaxTries`
  tries. `StatusCallout` in `packages/web` is the shared callout, in red,
  amber and blue. Tested in `pkg/runs`, `internal/httpapi`, the adapter and
  the console's DOM tests.
- A local session works in a directory on the person's machine
  (`workdir` on `POST /api/v1/sessions`, `internal/platform/workdir.go`,
  [Local workdir](../reference/sessions.md#local-workdir)). Only a server on
  a loopback address with `server.host_workdirs` takes one, and only with
  the local or unisolated sandbox. The path is resolved and refused when it
  is relative, missing, a file, the root or the home directory itself. It is
  kept with the session; child sessions and resumed runs use it. The file
  tools read and write it and the shell starts in it. Tested in
  `internal/platform/workdir_test.go` (refusals, a resumed run, the local
  sandbox's shell), `internal/app` (the flag) and the client contract test.
  Not built: the docker sandbox, which needs a bind mount on the Humagen
  SDK's `isolate.Spec`.
- The server's API client is `pkg/client`, moved here from the SDK's
  `platformclient`, since the client of this API is this repository's
  concern. It keeps readiness, local start and stop of `humagenctl`,
  settings and suites, and adds sessions: `Me`, `Agents`, `AgentMarks`,
  `SessionOptions`, `Sessions`, `CreateSession`, `Session`, `Send`, `Watch`
  (the session stream, resumed with `Last-Event-ID`), `Stop`, `Handoff`,
  `Answer` and `SetApproval`. It imports nothing under `internal/`, so the
  humagen CLI builds on it without the server. Tested with `httptest` in
  `pkg/client`, and against the real routes in
  `internal/httpapi/client_contract_test.go`, which also fails when a
  session type's JSON and the client's mirror of it differ.
- Memory is asked in words (DES-169). `POST /api/v1/agents/{name}/memory/ask`
  (`agents:write`) and `POST /api/v1/me/memory/ask` (`runs:write`) send the
  notes and the request to the workspace's memory agent as a housekeeping
  run of the memory job with no tools, read where the notes are (the
  agent's project, or the person's personal project), and wait up to two
  minutes. The answer names the notes it used; what it asks to change is
  filed by `memory.Store.Propose` as proposals for a person to keep: an
  edit takes the note's place under its id, a forget removes it. An
  agent's memory can be turned off (`/memory/settings`): its notes are
  kept, not sent or mounted, and nothing is proposed for it. Delete All is
  `DELETE` on either memory. A person's `remember_from_tools`, off by
  default, lets a turn that used outside tools teach their memory. Tested
  in `pkg/memory`, `internal/platform`, `internal/httpapi` and the
  console's `memory-ask.dom.test.tsx`.
- Workspace maintenance raises suggestions: Low alerts of kind `suggestion`,
  with no session, for the people who can act (RFC 0019, slice 1). Its one
  kind, `agent.flagged`, counts an agent's rated-down answers and the
  answers on its current revision that failed their online checks in 7
  days, of the runs the recipient may read. It is for the agent's manager,
  else `role:admin`, and opens Agent > Evals. A pass runs in the background
  after a rating with a reason, a failed check and a decided candidate, and
  on the leader every 15 minutes. It caps 3 open for each recipient and 20
  in a workspace, expires after 28 days, and resolves what has no cause.
  Dismissals are kept per key in `pkg/alerts`, at most 500 a workspace for
  90 days. Only recipients list, change and acknowledge a suggestion, and it
  never counts in the badge. `workspace.suggestions` turns kinds off. The
  entry agent's hints name a missing Store package for a message that
  strongly matches it. Tested in `pkg/alerts`, `internal/platform` and
  `internal/httpapi`. [Suggestions](../reference/spec.md#suggestions)
- Day one tells the truth, backend (RFC 0019, slice 2). `GET /api/v1/me` says
  whether the workspace's agents can answer before anyone sends a message
  (`ready: {ok, cause}`, any signed-in caller): `no_provider` when the entry
  agent's model chain runs on no provider that is set up and on,
  `key_unreadable` when no provider it would run on has a key that can be
  read (a workspace's own key, or `Extensions.Keys` for a declared one), and
  `sandbox_down` when the sandbox's `Check` fails (a Docker CLI that could
  not be found, or a daemon that does not answer). Key and sandbox checks
  run a program at most every 30 seconds and call no provider
  (`internal/platform/readiness.go`). `POST /api/v1/me/tell-admin`
  (`runs:read`) raises one Normal alert of kind `workspace` to `role:admin`,
  at most once a day for each person, and resolves it once agents can
  answer. Health gains a Sandbox row, and a store or bus in memory reads
  Degraded, Lost on restart. `humagenctl start` on loopback takes
  `ANTHROPIC_API_KEY`, `OPENAI_API_KEY` and `GOOGLE_API_KEY` as references
  the workspace's model providers may name (`key_refs` on
  `GET /api/v1/model-providers`), declares each one set when no file
  declares a model, and seeds every first run with the one alert rule and
  no project; `humagenctl setup` says first whether Docker answers and which
  keys are set, and on a first run with `dev` sign-in adds a model
  provider for each key set (`TestSetupAddsAProviderForEveryModelKeyOnAFirstRun`
  in `start_test.go`). Tested in `internal/platform` (`readiness_test.go`),
  `internal/httpapi` (`readiness_test.go`, and the contract) and
  `internal/app` (`first_run_test.go`). The console says it on Home and
  lists what is left in Workspace settings > Set up (DES-154).
- Reach the person, backend (RFC 0019, slice 3). A new person starts on
  Urgent Immediately, Normal Digest and Low Off, with approvals and
  questions Immediately (`prefs.DefaultPersonal`); preferences saved before
  keep what they say. `PATCH /api/v1/preferences` takes `browser_timezone`,
  saved once while the person has set no zone (`timezone_set`). A person
  signed in with no role is kept waiting outside the directory, at most 50
  a workspace for 30 days (`pkg/people`, `people.waiting`), and
  `GET /api/v1/people?view=waiting` (`people:read`) lists them with the groups
  the policy grants each role. Under primary sign-in no group grants a
  role, so setup does not ask for an admin group: a grant names the person
  ID the list shows. Tested in `pkg/prefs`, `pkg/people`,
  `internal/platform` and `internal/httpapi`. The console reads deliveries
  on every page and shows them as browser notifications when a person turns
  those on, saves the browser's zone at first sign-in, and adds Alerts >
  Updates and People's Waiting tab (DES-155).
- Crew hygiene, backend (RFC 0019, slice 4). The approval agent, the skill
  runner and the housekeeper are platform roles (`platform_roles.go`):
  `GET /api/v1/agents` marks each agent's `jobs` (`coordinator`, `approval`,
  `housekeeper`, `skill_runner`, `specialist`, `custom`), and a schedule, a
  session handoff, an agent call, a client's default agent, a GitHub rule
  and a repository's agent refuse one with 400 and a plain reason. The
  housekeeper ships in `humagen/system` beside the approval agent, on
  `claude-haiku-5-5`, then `gpt-5-mini`, then `gemini-flash-latest`, at low
  effort, with no tools and assigned to nothing; the entry agent's package
  hash is unchanged, which a test pins. Every housekeeping run is offered
  no tools. Session naming is counted in the usage ledger, and every
  housekeeping job's runs and spend are kept by UTC day
  (`housekeeping.go`). `workspace.housekeeping` (2,000 runs and $5 a day by
  default) and the workspace's spend and token limits hold naming, notes,
  summaries and approval decisions, each falling back without its model.
  `GET /api/v1/usage` gains `housekeeping` by job for 7 days, and a session's
  view gains `coordinator`, the agent that answers it and where that is
  set. Workspace maintenance gains `agent.unused` and `agent.no_manager`,
  and raises Normal workspace alerts that resolve themselves: a schedule
  whose last 3 runs failed, a housekeeping job that keeps failing, a day
  whose housekeeping ceiling held a job (once that UTC day), automatic
  review paused, and automatic review on while its reviewer is
  not installed. Tested in `pkg/spec`, `internal/platform`,
  `internal/httpapi` and `internal/app`. Not built: setting the ceiling in
  Workspace settings > Limits (`billing:write`), and the console's Agents
  table, job tags, Who coordinates and Agent assignments' job lines, which
  are the console's step.
- The project week, backend (RFC 0019, slice 5, part A). Workspace
  maintenance gains `project.weekly_update`: a project 2 people had 5
  sessions in over 14 days, with no schedule filed in it, is suggested to
  its owners (the nearest project on its chain that names owners who may
  read alerts and write schedules, else `role:admin`). Only sessions a
  person asked for in the project itself count, none in a private
  conversation or a restricted channel, read from the pass's one read of
  the runs; the root and Personal projects are never suggested. Its action
  is `/projects/<name>?sheet=scheduled`, and filing a schedule in the
  project starts a pass that resolves it. `GET /api/v1/schedules` gains
  `presets`, each a whole schedule of the entry agent that
  `POST /api/v1/schedules` takes as it is (`schedule_presets.go`): with
  `project`, that project's Weekly Update (Mondays at a minute past 08:00
  its name decides, the prompt in the server asking `project_changes` for a
  headline, what changed, what is open and what needs a decision, or NONE,
  `deliver: project`); without, the caller's Weekly Brief (`runs_summary`
  and `list_alerts`, `deliver: inbox`, so it lands in their Updates). A
  preset is left out once made, and for anyone who may not make it. A
  schedule gains `agent_posts: review`, which holds what it posts in its
  project as a draft for the owners whatever the project says; run now
  carries it, and an edit that leaves it out keeps it. Tested in
  `internal/platform` (`workspace_maintenance_weekly_test.go`,
  `schedule_presets_test.go`, `schedule_presets_internal_test.go`) and
  `internal/httpapi` (`schedule_presets_test.go`, and the contract). The
  console offers each with one press, Weekly Update in a project's
  Scheduled sheet and Start a Weekly Brief on an empty Automations, made
  only on Create Schedule, and opens `?sheet=scheduled` as that sheet
  (DES-157).
- The project week and projects, backend (RFC 0019, slice 5, part B). A
  schedule takes `timezone`, an IANA name, and its cron is read in that
  zone. A new schedule that names none takes its creator's saved zone, else
  UTC. An edit that names none keeps the schedule's zone. The clock runs one
  SDK cron connector for each zone, all driven from one read of the store
  each second (`internal/platform/schedule_clock.go`). A view's `next` is
  read in the zone and given in UTC. The schedule tools say the cron in the
  schedule's zone and take `timezone`. `project_changes` opens with Open
  work: assignments not yet settled and next actions nobody has started, in
  the subtree, at most 50 rows. It leaves out private conversations and
  restricted channels. `POST /api/v1/projects` takes `visibility: private`,
  which makes the creator its one owner. A project made from a template
  gets the template's instructions, channels and skills, as before. A new
  member entry may name a person by `@handle`, email address or name, and
  is kept by subject. A name two people go by is 400. The members answer
  adds `owners`. Tested in `internal/platform`
  (`schedule_clock_internal_test.go`, `project_open_work_test.go`,
  `projects_members_test.go`) and `internal/httpapi`
  (`schedule_zones_test.go`, `project_people_test.go`, and the contract).
  Not built: zones for the platform file's schedules and for assignments,
  which stay UTC. The console's schedule form shows the zone, the person's
  saved zone at first, and the runs a day, with Weekdays at 9:00 first among
  its quick picks and Every minute last (DES-157). Start From, Private in
  the composer's New Project and the name picker are built in the console
  (DES-162).
- Learning, backend and console (RFC 0019, slice 6). Three dismissals of one
  suggestion kind by one person in 90 days mute that kind for them
  (`muted_suggestions` in their preferences, at most 16). A muted kind is
  neither raised for nor listed to that person, and turning it on again
  counts only dismissals after that (`unmute_suggestions` names only the
  kinds turned on, so a kind muted meanwhile stays muted). The Undo notice
  says once that the kind is muted, and only for a kind that dismissal
  muted, and Your settings > Notifications lists muted kinds with Turn On. A next step on Home is dismissed from its ⋯, kept in the
  person's marks by the run that proposed it (`POST /api/v1/marks/steps`, at
  most 50). `record_outcome` takes up to 8 `next_actions`, one line each,
  which a project's Action items lists as Proposed and starts one at a time.
  The triage under an alert's row offers Use This Priority and Not Right
  (`POST /api/v1/alerts/{id}/triage`, `alerts:write`); Not Right on an agent's
  triage records feedback for that agent. Tested in `pkg/alerts`,
  `pkg/prefs`, `pkg/marks`, `pkg/runs`, `internal/platform`
  (`workspace_maintenance_test.go`, `project_open_work_test.go`),
  `internal/httpapi` (and the contract), and the
  console (`suggestions`, `reach`, `home`, `project-action-items` and
  `alert-triage` DOM tests). Not built: muting for roles, and a console
  list of a person's dismissed next steps.
- Share a skill, backend and console (RFC 0020, phase 1). A run admitted
  with a workspace or project library skill pinned (`/name`, an agent's
  defaults, or `use_skill`) adds to that skill's use record
  (`pkg/library`, `library.skill_uses`): runs in 13 weekly buckets, 20
  projects, 200 people kept hashed, the last use and the last 50 runs, one
  use per tree. Tests, evals, the platform's own runs, private
  conversations, restricted channels and runs with a person's own context
  or credential are not counted, and a failed write never fails the run.
  `GET /api/v1/library/skills/{id}` gains `usage`, naming only the projects the
  reader reads in their own right. An owner of a project proposes one of its
  published skills (`POST /api/v1/library/skills/{id}/versions/{version}/propose`,
  `projects:write`, with `preview` for the check alone). The content check
  (`library.Check`) reads every text of the skill for personal data and
  secrets, with the detector memory notes pass, which refuses the proposal,
  and for the project's words (name, title, customer, channels but
  `general` and template channels, members, linked repositories), which
  wait for a reviewer to allow each. A proposal in the skill library keeps
  the evidence (test, uses, ratings of the last 50 runs, sessions) and the
  findings; a project holds 3 open, a workspace 50, a skill one, and a
  decided one is kept 90 days. `GET /api/v1/library/proposals` and
  `GET /api/v1/library/proposals/{id}` (`projects:read`) show reviewers every
  proposal and anyone else their own. Approve
  (`POST /api/v1/library/proposals/{id}/approve`, `projects:write`, `allow`
  audited as `skill.proposal.allow`) checks again, starts the approval and
  promotion audits, then commits the decision and workspace draft in one
  conditional write. The draft records its project revision and proposal in
  `from`. Decline keeps a reason of at most 300
  characters and tells the proposer in their inbox; publishing the approved
  draft tells them too. An open proposal is the Low suggestion
  `skill.proposed` for the root's owners who may write the workspace
  library, else `role:admin`, opening the proposal on the Skills page.
  Tested in `pkg/library`, `internal/platform`
  (`skill_proposals_test.go`), `internal/httpapi`
  (`skill_proposals_test.go`, and the contract) and the console
  (`share-skill` DOM tests). The Skills page shows the usage line, Propose
  to Workspace with the evidence and findings, and Review Proposal with
  Approve and Decline. Not built: the Work list, Learned, the contribution
  signals and Add-ons (later phases).
- Project files for project runs: not built. Files keeps a project's own
  files (`scope=project-files`) and the project page lists them (DES-162),
  but a run filed in the project cannot read them: `saved_file_context`
  reads the asking person's My Files only.

Private coding sessions can open draft GitHub pull requests from a selected
checkout. The platform checks the linked requester and repository grant. The
existing approval card binds the destination and the published manifest. The
SDK creates the new branch, commits its contents and recovers retry receipts.

A run asked on a GitHub pull request can push a tested fix to that pull
request's own branch (`github_push_pr_branch`). The run's sandbox checks out
the pull request's head. The push is one commit on top of that head, for the
person whose comment started the turn while GitHub says they can write. It
refuses a default or protected branch, a fork closed to maintainer edits and a
moved head, and gives a patch instead. It is off until a connection sets
`github.push_pull_requests`. Tested in `pkg/integrations/github` and
`internal/platform`. [Push a fix to a pull request's branch](../reference/github.md#push-a-fix-to-a-pull-requests-branch)

- With primary sign-in, the embedded Slack app can start a private Personal-project run from a verified linked Slack DM. Workers recheck the link before each attempt. [Slack authorization](../reference/slack.md#who-can-start-a-run)

- Connection enrollment with Google primary sign-in requests the authentication time and verifies a fresh sign-in in the original browser session. [Connection authorization](../reference/connections.md#google-primary-sign-in)

- The offline ownership transfer binds one verified legacy identity to a tenant-specific person ID. It moves authorization records and encrypted connections in a single PostgreSQL transaction. [Upgrade procedure](../guides/upgrading.md#transfer-a-verified-identity)

- A workspace can restrict Humagen session reads to their creators and named administrators. Exceptional access requires a recorded audit.
  [Workspace configuration](../reference/spec.md#platform)

- Workspace Settings groups platform agent profiles and automation
  assignments. Workbench shows the workspace coordinator and links to its
  specialist threads. Each specialist continues its own conversation.
  The composer keeps approval mode and Post Only in its + menu. The shared glass surface covers feedback and
  settings sheets. [Design requirements](../reference/design-requirements.md)
  record the browser captures.

- The device vault supports recovery with two distinct verified passkeys or a printed recovery key. [Creator device vault](../guides/model-data-guard.md#creator-device-vault)

- The model data guard checks project destinations on each chat and embedding attempt. Anthropic and OpenAI workload identity exchanges are restricted to fixed token endpoints and source-provided assertions.
  Protected chat accepts model descriptions. Its registry builds each SDK provider with the guard transport.
  The protected embedding slot requires a concrete guard wrapper at compile time.
  Tenant name lists and the privacy detector block detected personal data.
  The SDK fallback test verifies delivery to the permitted endpoint. [Model data guard](../guides/model-data-guard.md)

- Built-in skills include `/recover-context`, `/verify-work` and
  `/write-handoff`. The entry agent carries decisions and scope forward.
  The handoff skill can read the current context and project recap.
  The following skills also limit runs to selected read tools.
  Each tool still requires the running agent's own grant.

  | Request | Skill | Evidence |
  |---|---|---|
  | Compare proposals | `/compare-sources` | Files and public sources |
  | Turn decisions into a plan | `/draft-plan` | Project recap, origin and files |
  | Find blocked pull requests | `/triage-prs` | Linked PRs, origin and workflow status |
  | Investigate a failure | `/diagnose-failure` | Run summaries, alerts, files, origin and workflow status |
  | Verify a deployment | `/check-release` | Readable web endpoints, origin and workflow status |
  | Compare agent revisions | `/assess-agent` | Agent definitions and existing evaluations |
  | Investigate denied access | `/check-access` | Connections and agent definitions |
  | Match receipts to a ledger | `/reconcile-receipts` | Supplied records and authorized files |
  | Propose meeting times | `/plan-meeting` | Supplied availability and authorized files |

  Missing evidence stays unknown. Meeting proposals require supplied
  availability. These skills cannot send invitations or publish a handoff.
  To reuse a process, review the draft from `/skill-creator`, test it and
  publish it through the skill library. Editing a built-in skill keeps
  that workspace's revision in place on upgrade.

  Writer, analyst and reviewer instructions require evidence before reporting
  completion. [Personal work profiles](../rfcs/0018-personal-work-profiles.md)
  proposes scoped preference import and approved environment setup.

Credential offboarding blocks local access immediately and retries supported provider revocations across restarts.
The optional Google Directory job disables sign-ins through one PostgreSQL function scoped to its assigned tenant.
The chart can mount a database CA only in that job for direct TLS connections.
Personal MCP reviews check the selected credential before each request and before returning tool definitions. [Offboarding procedures](security.md)

- Agent workflows run configured dependency graphs and bounded swarms through
  the existing attached call path. The definition is pinned to the caller's
  revision. Native run tests exercise parallel branches, conditional routing,
  swarm step limits, and callee approval refusal.

Docker isolation verifies the daemon's resource controls and gVisor's runtime
arguments before starting an instance. The workload verifies bind mounts
before a lease can use them, and a proxy-enabled instance joins the verified
internal Docker network by ID. The Humagen SDK's CI runs the development Docker path
with Colima on macOS and the gVisor path on Linux. See
[sandbox setup](../guides/install.md#sandbox-tools-on-macos-and-linux).

AG-UI run observation is built at `GET /api/v1/runs/{id}/ag-ui`. It takes
`runs:read`, rechecks the caller's access during observation, and maps the
authoritative run status and the reader's projected answer to AG-UI SSE.
See [Observe a run with AG-UI](../api/events.md#observe-a-run-with-ag-ui).

The New page centers the workspace logo and prompt. Optional starters open inside +. [Design evidence](../reference/design-requirements.md#des-075-a-calm-home-and-states-that-say-whose-move-it-is).

`humagenctl import sessions` keeps in each session's document what its export
holds: every turn's time and original id, tool calls linked to their results
(ChatGPT's too), attachments by name, type and size, and each branch in a
section naming the turn it forks after, in the order the export's parent links
give. A document that would now read differently, one an earlier version
wrote included, is replaced in place under the same id by one conditional
call (`PUT /api/v1/knowledge/{name}/documents/{id}/text`, taken only from the
digest of title and text last read), and keeps whether it is left out of
search. An import the server refuses never writes over the winner: it reports
the session as a conflict. With `--project NAME` the sessions of a ChatGPT or
claude.ai export, which carry no directory, go in the source `--by-project`
names for `NAME`, never the one that holds a directory's sessions, and that
source is attached to the project of that name; a
session an earlier run put in another source is left there and reported, not
moved and not updated. A source named for a directory or a project is added
to and attached only when its description says it is that one's; the monthly
sources are not checked this way. It is tested
with synthetic exports and read back from a local server; it is not checked
against real exports of each tool, and file bytes are not imported
([import](../reference/cli.md#import-sessions-skills-and-agents)).

Each imported session's document is kept with the session's structure,
written through its own routes in the same write as the document
(`pkg/knowledge/imported.go`, `internal/httpapi/import_documents.go`), with a digest of the structure
itself, recorded on the document as `structure_digest`, so a
continuation pins source, document, document digest and structure digest
together; a structure kept for a revision is never
replaced in place (409). Each
route checks `knowledge:import`, and the platform also requires
`knowledge:write`, since the text is written too; the built-in `manager` and
`admin` roles hold both. The structure is the tool, the conversation's id,
its start and end, the main path's turns with speaker, time and text, every
branch not on it counted, and exact counts of what was left out or cut, at
most 200 turns and 128 KiB a structure and 8 MiB a source, tool results
dropped before turns and the oldest first. It is the importer's assertion,
kept with who sent it and when; the server cannot verify the session. The
ordinary document routes refuse a structure, and an ordinary edit leaves it
untrusted for good, until an import writes it again; it goes with the
document or its source. `ImportedOrigin` in `internal/platform` reads it as
the reader, with its importer, or says why it is unknown (`not_kept`,
`changed`, `malformed`). The CLI falls back to the ordinary routes, without
structures, against a server that has no import routes or a token that may
not import, says so with how many documents remain without one, and a later
run that may import restores them (`restored`), writing the structure alone:
no new embedding, no new content version. A restore refused for lack of
room among a source's structures leaves the document present and counted
(`structures_full`), and a token without `knowledge:write` fails the run
with that reason instead of falling back. Tested: the store on memory
and Postgres, the four formats' generated records included
(`pkg/knowledge`); the routes, the read function and the CLI against a real
server and a stub older server on memory only (`internal/httpapi`,
`internal/platform`, `internal/app`).

Continuing an imported conversation is built in the platform
(`ContinueImport` in `internal/platform/import_continue.go`) and has a route,
`POST /api/v1/knowledge/{name}/documents/{id}/continue`
(`internal/httpapi/import_continue.go`). The route checks `runs:write`, as a
fork does; reading the source also takes `knowledge:read`, and a source the
caller cannot see, or another workspace's, is not found (404). Its body names
the document digest the caller read, the structure digest when a structure is
kept, and the project the caller saw the source filed in (`~` for the
workspace itself), which is required so that a source detached since is
refused (409) rather than continued elsewhere. It answers the new thread
(201), whose `import` says how many turns were sent of how many the import
kept, the branches not continued, the turns whose files were not imported and
the pinned digest. No agent is started: the caller posts the first message.
A client takes both digests from the document listing. A write that keeps a
structure records its digest on the document as `structure_digest` beside
`structure_bytes`, and an ordinary edit removes both; they are given only to a
reader who sees the source. Listing never reads a structure, so a document
whose structure an earlier release kept is listed with `structure_bytes` and
no digest until it is imported again: a client continues it naming no
structure digest, and the conversation pins the digest of the trusted
structure it reads. Once a document records a digest, a continuation must
name it, so a structure written after the person read the document refuses
it. The console offers this as Continue Conversation in the menu of an
imported session's document on its source's page (`apps/console/src/Knowledge.tsx`):
it sends both digests from the listing and the project the source is filed in,
and opens the new conversation, which names its source and document, says what
was sent and what was left out, when the conversation ran in its tool, and
whether the document has changed since (`ImportContext` in
`apps/console/src/ForkConversation.tsx`, the counts in `packages/adapter/src/imported.ts`).
It starts a private plain thread of the caller's, in the source's project
(the one it is scoped to, else the one it is attached to, else the workspace
itself), holding the conversation's origin (`Thread.import`, read only in the
contract): the source and its id, the document, the document digest and the
structure digest the caller read, pinned together; who imported the
structure and when; who continued it and when; the conversation's start and
end; the branches not continued; what the import itself left out; and the
passive turns its agent is sent. Those are the newest turns of the main path
that fit, when the conversation is started, half the workspace's history
limit, counted as that limit is (each line with its label, its mark and its
line break), and a fork's bounds (200 turns, 128 KiB), tool results left out
first and every turn left out counted; nothing is summarized. So the first
turn sends them whole, even at the smallest limit (1,000 characters). That
half is not reserved: each turn is sent the newest lines that fit the whole
limit, so as the thread's own turns grow, the oldest lines, imported ones
included, are left out and counted as omitted. Each line is labelled from
fixed lists, such as `imported from chatgpt, the assistant there`, and what
it says starts `(imported, not said here)`, on one line, so it cannot open
or close the transcript or pose as a speaker.

A document no import kept a structure with is continued as one block whose
speakers are not known; one whose structure was edited or is malformed, or
that is not an imported session's, is refused. So is one whose document or
structure digest changed since it was read, whose source was detached from
the project it was seen in, excluded, deleted or hidden, or where the caller
may not start a run (`runs:write`) or post. The source and the document are
read twice, to check who may continue it and again just before the thread is
written; the record is built from the second read, and any difference
between the two (another source of that name, another importer or import
time, another project) refuses it. Knowledge and threads are separate
stores, so a source deleted or made again after the second read and before
the write is not seen then; the thread pins the source's id, so no one sees
it. It is audited (`conversation.continue_import`, with the source's id).

A workspace whose history setting is `none` sends agents no earlier
conversation, so it starts no continuation. When the setting becomes `none`
later, nothing is posted, run, followed up or forked in an existing
continuation; its runs are refused as they start, with the settings that
would decide what they are sent, and it works again once history is sent.

A reader must still see the origin source to read the thread, as a fork's
reader must see its source, on every read path; a fork of it keeps its origin
and that rule, and neither is published raw. Each source has an id, set when
it is created and never given to another, so a source deleted and made again
under the same name is another source: a continuation of the first stays
hidden from everyone. A continuation always pins an id: a source kept before
sources had ids is given one, in a write guarded by its record's version,
when a conversation imported into it is continued, and an empty id matches
nothing. A server on an earlier release rewrites a source without its id, so
during a rolling upgrade that source's continuations become hidden from
everyone for good (fails closed), and a source it deletes and makes again
revives none ([upgrade note](../guides/deploy.md#upgrading-knowledge-source-ids)).
Removing or excluding
the origin document after it was continued does not hide the continuation or
change what its agent is sent: it holds the turns read when it was started.

A continuation is a plain thread: its first turn carries the imported lines
in the transcript, and there is no earlier session for it to select, since a
turn's conversation is found by its thread, never by what its history says.
Tested: the thread record and the source's id on memory and Postgres
(`pkg/threads`, `pkg/knowledge`), and so is a continuation of a source with
no id and an earlier release's rewrite of one (`internal/platform`); the
platform's other continuation tests, its seed, its refusals and who sees it,
on memory only (`internal/platform`); the contract's
fields against the Go types, and the route on memory and Postgres
(`internal/httpapi`): who may call it, each refusal, the audit record, the
listing, a second continuation of the same document, the seed's bound, and a
scripted model that answers a fact from the imported lines on the first turn
and is sent only that conversation's turns on the second. A client that takes the
digests only from the listing continues the document, one an earlier release
imported included, an untrusted structure of such a document is refused, and
a reader who cannot see the source is given neither digest; the store
records the digest with every write, and a listing reads no structure (the
reads are counted), on memory and Postgres (`pkg/knowledge`). The console's
Continue Conversation: which documents offer it, the request it sends, how
a refusal is shown by its status, and the conversation's origin and counts, in
`apps/console/src/continue-import.dom.test.tsx` and
`packages/adapter/src/imported.test.ts` (DES-076).

`humagenctl import agents` carries an agent file's `name`, `description` and
text, and nothing else: the agent runs on `--provider` and `--model`, with no
tools. Every other frontmatter field is named per file as not carried, in
text and under `reduced` with `--json`, on every run, a dry run and a second
import included. Hooks and permission rules (`hooks`, `permissions`,
`permissionMode`, `disallowedTools`) are named again under `not_enforced`,
with only the known names under each field and the rest counted, and one note
at the end of the run says what is true: Humagen does not run a file's hook
commands or apply its rules; a check before a tool call is the agent's
approvals and the action policies' Ask and Never, which the import does not
set; nothing stands in for a hook after a call or when a turn stops. Two files
of one agent name are reported apart, the second as skipped. The frontmatter
closes only at a line that is `---` alone, a second YAML document or a
repeated key fails with its own reason, and every name from a file is
printed quoted when it is not plain text, cut at 64 characters and 40 names
a line (the skills and sessions imports' lines are escaped the same way).
Tested with generated files against a stub server (`internal/app`) and run
against a local in-memory server; not checked with real agent files
([import](../reference/cli.md#import-sessions-skills-and-agents)).

A library skill's supporting file may be up to 1 MiB and its package 256
files and 2 MiB, while `SKILL.md`, whose body is what a model is asked, stays
at 128 KiB. So `humagenctl import skills` drafts a skill that ships a large
schema or source file, or a tree of many schema files, instead of naming it
under `failed`. A turn's text lists at most 63 of a skill's supporting files,
those its instructions name first, and says how many more there are;
`skill_file_read` reads any of them.
A skill's revisions hold at most 16 MiB of file bytes together, as 32
revisions of the earlier 512 KiB package did; with paths and text, a stored
record or history answer is at most about 41.8 MiB (about 32.9 MiB before), and
a skill with large files holds fewer than 32 revisions. A full skill takes no
more and cannot be emptied: the import names it under `failed` and says to go
on under another name or scope. A model is told a file is over the 128 KiB
`skill_file_read` returns, and the read is refused. A record this release cannot read fails only
itself: its scope is listed without it and names it under `unreadable`.
Checked by test on memory and Postgres with generated files, and by an
import of a real skill library; not checked in a live run
([managed library](managed-library.md#skills-are-immutable-packages)).

This is forward-only once a package past the earlier bounds (64 files,
128 KiB a file, 512 KiB in all) is drafted: a release before it cannot read
that skill's record, and its listing of that skill's whole scope fails with
400 `library: invalid`, so the console's Library page for that scope and
`humagenctl import skills` into it fail. Other skills of the scope still resolve
by name in runs; the large one cannot be read or used. See
[upgrading](../guides/deploy.md#upgrading-library-skills-past-the-earlier-bounds).

The console shows a skill of up to 256 files as the API gives it, but its own
checks are the earlier ones: Add File refuses at 64 files with "A
skill can contain up to 64 files.", its folder upload stops at 64 files,
128 KiB a file and 512 KiB in all, and its editor takes no typing in a file
over 131072 characters. It does not read `unreadable`, so a skill this server
cannot read is missing from its Library page without a word. Read from code,
not opened in a browser.

The example profiles run on native agents since the `claude-code` and `codex`
model kinds were removed (#383). Each starts and passes `humagenctl config check`
(`TestEveryExampleProfilePassesConfigCheck` holds every YAML under `examples/`
to that check, `TestExampleAgentsGrantOnlyToolsThatExist` to tool names the
platform has, and `TestDocsNameOnlyExampleFilesThatExist` to example files
that exist). None of the ported profiles below has been run with a live model
since the port; the live checks quoted in their guides ran on the removed
programs unless a guide says otherwise.

Mail and calendar have a [native profile](../guides/mail-calendar.md) on the
person's own Gmail and Google Calendar connections (the Google Workspace
presets, `person_tools`), each write approved in Humagen. Signing in to a real
account through those presets has not been exercised. Contacts have no preset.

Cloud documents have a [native profile](../guides/cloud-documents.md) on the
person's own Google Docs and Drive connections. Revision history and a
revision-guarded write depend on what Google's servers offer, which has not
been exercised; the agent reports either as missing rather than substitute.
OneDrive is not covered.

Account exports have a [native profile](../guides/finance-exports.md): the
exports and `reconcile.py` go into the conversation through the files API, and
the agent runs the script with the shell in a Docker instance with no network.
The script ran unchanged in that image and its regression suite passes. The
removed program's allow rules (only the script, writes only under `out/`) have
no native equivalent: they are instructions now.

Travel refunds have a [native profile](../guides/travel-refund.md): one agent
reads the booking records in a conversation and current policy pages and has
no tool that writes, and a second writes the request a person approves. Sending
anything is not covered.

Records research has a [native profile](../guides/records-research.md): an
agent builds a chronology from the records in a conversation, quoting each
dated event, and opens current official pages. Scans and PDFs go in as
attachments, not through the text-only files API.

Public-source research has a [native profile](../guides/public-web.md) on
`web_search` and `web_fetch`. The tools were checked against the live web on
their own; the profile has not been run with a live model.

Removed with #383, with no native replacement and no example: raster image
generation (Codex's image tool), reading and organizing a folder on the host
in place (no confined way does that now; only the `local` sandbox kind's shell
could, unconfined and with the server's privileges), and editing an existing `.docx` or auditing `.xlsx` formulas (an
uploaded Office file reaches a model only as a note, and the native Office
writer builds new files from a revision model). Their guides are gone.

Native Mac control has a pinned stdio connection in
[the desktop guide](../guides/desktop.md). Exact-window targeting is requested
by the prompt; the granted tools can also address other windows or global input.
Native image capture, producer-bound references and actions remain unverified.
The connector's real discovery and permission checks run through Humagen.
The opt-in native fixture test requires an unlocked GUI session; permissions
alone do not establish capture or action success.

The response's Worked/tools control has a 44px minimum touch target on coarse
pointers. The canonical `session` browser check measures the visible control
and opens/closes Details before its capture.

Browser automation has a pinned external-worker path in
[the browser guide](../guides/browser.md): explicit MCP grants, inline page
snapshots, interactions, selected downloads, and image results. The local
connector acceptance uses a real isolated browser. The worker also comes as
an image, `deploy/browser`, which the Helm chart runs as one pod with
`browser.enabled` and Compose with the `browser` profile: one browser every
Humagen process shares, kept open for as long as its container runs, reached
only by the release's own pods and kept off private addresses by a network
policy. A tool server that is not up when Humagen starts is asked again until
it answers. CI runs the acceptance against the image, a check that two
clients share the sign-ins and the page, and a check that the page outlives
every client. Each connection keeps its own current tab. The chart's pod and
policy are rendered and checked, and not yet run on a cluster. The connected acceptance
helper exercises an independently launched, signed-in local fixture through an
explicit CDP endpoint: model screenshot interpretation, the same retained tab,
a selected action and an exact-byte download, at both widths and themes, with
wire receipts that verify inline PNG blocks, not just saved paths. It passed
on the Claude Code profile before #383; it now builds from the native profile
and has not been rerun. The native agent cannot read the download folder, so
the helper checks the bytes itself, and the agent reading what it downloaded
is no longer shown. Third-party portal login, SSO/MFA and
extension handoff remain unverified. Prompts are not tab authorization boundaries; existing
browser downloads follow Chrome settings and need explicit shared file access.

Markdown inline-code fragments retain their own padding and rounded background
when they wrap, including long unbroken paths. The `session-inline-code` browser
fixture checks each fragment against its text column at responsive widths.

### Multimodal message and MCP content

The [browser screenshot workflow](../guides/browser.md#compare-an-uploaded-screenshot-with-a-changed-page)
has an opt-in real acceptance check: a PNG is uploaded and analyzed without
tools, then the same conversation captures and compares an actually changed
page. All four desktop/phone and light/dark cases passed on a generated local
fixture, with real PNG response blocks before and after the action. This does
not establish a third-party portal, every-pixel comparison or the same workflow
through the console.

Mixed evidence has a [native profile](../guides/media-evidence.md) on
attachments. Its agent runs on Gemini with no fallback to a model that cannot
hear, since a fallback chain takes only the media every member takes; its
chain takes PDF, images, MP3, WAV and MP4 and not M4A (`audio/mp4`), which
`TestMediaEvidenceAgentHearsAudio` checks. The profile has not been run with
a live model. In the live re-run of the acceptance matrix after #383, an
agent of its own on a Gemini model (not this profile) read PDF pages and
images given as uploads, heard WAV and MP3, did not receive an M4A as audio,
and gave unreliable times for speech. Local Whisper transcription and frame or page extraction
went with the Claude Code program: `file_read` and the shell return text only.
The transcription left is a cloud speech provider (the `speech` slot or a
workspace voice provider), which keeps words without timestamps; it was not
part of that check. Video, long recordings and a console media timeline are
not covered.

People can supply up to five inline uploads, 25 MiB decoded in total, with a
session or thread message. The platform sniffs the bytes, stores them through
the Humagen SDK's existing attachment intake under the principal's tenant, and retains
immutable references in the transcript and run trigger. Existing attachment
resolution sends a supported modality to the model and reports unsupported
forms explicitly. Console queues retain uploaded bytes through waiting, editing
and retry. Text file selection retains its existing 200 KiB picker cap.
Posted human messages render retained upload names as shared file references,
including after a reload and when another participant reads them. References
without names fall back to alternative text or media type; they do not expose
storage digests or offer an unimplemented download.

Reviewed workspace and personal MCP tools now return the Humagen SDK's `RichTool` output:
ordered text, image, audio and embedded document/file parts, with cumulative
bounds and credential-redacted text. Grant, schema, personal consent and
revocation checks apply on the rich path. Text-only callers receive a media
summary. Media bytes are not included in debug logs. Native continuation codecs
retain inline media; user uploads use the deployment's existing file-blob store.
Workers must share that store's directory for cross-host attachment reads.

Evidence: `TestAcceptedMCPMediaReachesTheNextModelCall`, personal-tool revocation
regression, `TestUploadedImageReachesModelAndLaterHistory`, message batch
validation, API schema tests and `attachments.test.ts`. These are content-path
checks, not a claim that OCR, video transcription, a signed-in browser, a
hardware connector or an external provider has been configured.

Session persistence now has a shared-state adapter for stable identities, read
grants, child admission, usage receipts and an append-only transcript. Thread
records carry a session identity that never changes, the agent it started with
among it; who answers the session changes only by a handoff its transcript
records. Runtime and console integration are delivered by subsequent layers.

The platform and presentation sources now share this repository. UI packages use the `@humagen/*` scope and one pnpm workspace; GitHub presentation belongs to the main Go module. No sibling UI checkout is required.

Releases run the reusable CI workflow before publishing a versioned Go module
and GitHub release from `main`, using the main-only `release` environment.

| Piece | State |
|-------|-------|
| BigQuery connection preset | Built: dedicated Google read-only consent, persisted private setup, scoped ADC/reference fallback, actual metadata verification with count/time, explicit consent renewal and separate publish/withdraw. Managed names and definitions are reserved atomically and survive restart. OAuth metadata only; existing authorized ADC/reference connectors retain bounded SQL. Local race and pure/DOM tests pass; live BigQuery and browser layout remain unverified. See [BigQuery connection guide](../guides/bigquery-connection.md). |
| Console design review, issues 1 to 7 | Implemented: shared agent metric headers, consistent hub page titles, Home toolbar and starter proximity, thread jump clearance, per-agent sandbox links and context percentage deduplication. See design requirements, November 7 review. |
| Approval for one reply | The composer can require human approval for the runs started by its next message. The server carries the override with the request, ahead of run admission. Existing workspace policy and the saved session approval mode still apply. |
| Active runs beside the composer | Implemented for console conversations. Open replies and called agents show their tasks and states. Approval and question rows focus the existing transcript controls. See [DES-097](../reference/design-requirements.md). |
| Home session setup and skills | The dock opens the project's existing environment, repository and project pickers. The Skills picker uses the same scoped completion list as slash commands and adds a command to the draft. See [design requirements](../reference/design-requirements.md#focused-home-composer-and-approval-for-one-reply). |
| Conversation decisions | Console approval and question cards share one web panel. Decisions focus from Active runs. Yes and No submit on click, other choices have a Send Answer button, and failed written answers keep their drafts. The platform still authorizes and records each answer. [Live comparison and evidence](../plans/humagen-side-by-side/README.md#conversation-decisions). |
| Model and effort per message | Implemented (DES-067): an agent spec's `choices` lists the models and reasoning efforts a person may pick; `model` and `effort` on a posted message are pinned to its runs under private meta keys and applied per turn where the agent offers them, within the run's ceilings. Effort reaches the provider through the Humagen SDK's `turn.Spec.Effort`. Of the built-in model kinds, `anthropic` sends it, as `output_config.effort`; an `openai`, `groq` or `google` model runs at its default. The console's composer picks them; the agent editor does not edit `choices` yet |
| Workload identity for models | Built on SDK v0.65.0: a Platform document's `anthropic` or `openai` model takes `workload_identity` in place of `key` ([spec](../reference/spec.md#workload-identity)). The identity token comes from the Google metadata server (`source: gcp`, a GKE pod with Workload Identity) or a file (`source: file`, a projected Kubernetes token), and the Humagen SDK's adapters pass it to the official SDKs, which exchange it for a short-lived access token and refresh it. Each declared model builds its identity once, so its turns share one token. A block with both, neither, a `base_url`, a `vertex`, another provider's IDs, an audience that is not an https URL, or an organization that is not a UUID is refused when the file is checked. A model a workspace sets up in the console cannot use it. Health has no check for it, as for Vertex; instead every failed call of a declared model is logged at Warn (`model call failed`) and counted in `humagen_model_call_failures_total`, so a turn that falls back to its next model is seen ([metrics](../reference/metrics.md#model-calls)). The issuer and rules are registered in the Claude Console and the OpenAI dashboard. Tested against a fake metadata server and fake token endpoints (`internal/app`, `pkg/spec`, the Humagen SDK `agent/provider/workload`). Not verified: no live exchange with Anthropic or OpenAI has run |
| Console code loading | Implemented: Home loads the shell, the sidebar, the composer and its session line; every other page, both conversation views and the composer's light are read when opened or ahead of use (`apps/console/src/pages.ts`, `lazy.tsx`), each with a loading state and a failure with Retry; search and the fork sheet say so in a notice and read again on the next press. The service worker precaches the shell alone and keeps a page's code when it is first opened, and nothing is read ahead for a person saving data. `entry-graph.test.ts` holds Home to that list and to a source budget. Not covered: Markdown rendering, the agent marks, React and the shared `packages/web` components still load with Home. |
| Conversation overview and work controls | Implemented: `/conversations/{id}/overview` composes sandbox, trace, event and GitHub reads in the existing inspector. Overview, Workspace, Context and Activity have visible header controls above the conversation's 3xl breakpoint. Delegated calls share one collapsed transcript disclosure. Route and DOM regressions cover DES-069; live browser verification was unavailable. |
| Customize and personal tool servers | Existing agents, skills, connections and personal server pages are grouped under Customize. Personal MCP clients execute in trusted workers with explicit person_tools grants, reviewed snapshots, change invalidation and write approvals (DES-062). The entry agent ships with the grant, so a person reaches their plugins through it; they are offered and called only where that person alone reads the conversation (`TestPersonToolsWorkOnlyWhereThePersonAloneReads`), such a run is answered by that person alone and never taught to shared memory (`TestARunThatMayReachAPersonsPluginsIsSteeredForThem`, `TestATurnThatUsedPrivateContextIsNotTaughtToSharedMemory`), a write never goes to the approval agent (`TestAutoApprovableIsOnlyAPolicyAskAboutATool`), and once a conversation used them, a call to another agent and every outbound tool in it and in the runs it calls waits for that person (`TestWhatAPersonsPluginReadDoesNotLeaveThroughACalledAgent`, `TestWhatLeavesAPrivateTreeIsKnown`, `TestAGroupsToolsLeaveTheRunUnlessThePersonsOwnRead`, `TestALaterTurnOfAConversationThatReadPrivateContextIsPrivate`); in a shared conversation another person's later turn is sent a note in place of that answer, and a session turn whose transcript holds it sends nothing out, and that turn's answer is a note for every later request, its asker's too (`TestAnAnswerThatUsedAPersonsAccountIsNotSentToAnotherPersonsTurn`, `TestAnAnswerDrawnFromAnotherPersonsTranscriptIsNotSentOnAsTheAskers`, `TestASessionTurnCarryingAnotherPersonsPrivateAnswerSendsNothingOut`, `TestGetContextAndApprovalsDoNotHandAnotherPersonsPrivateAnswerOut`, `TestASessionAgentWhoseTranscriptHoldsNothingPrivateMaySendOut`, `TestAnOlderSessionWhosePrivateTurnsWereNeverRecordedIsScanned`); a run another agent called gets none (`TestOnlyAPersonsOwnRunUsesTheirTools`, `TestTheEntryAgentUsesThePersonsPluginsAndEachWriteWaitsForThem`). Screenshot review remains in CI. |
| Personal briefing and notes in shared conversations | Implemented: a person's briefing, and the personal notes they let into a project, go with a turn only where that person alone reads the answer (`personalReaches`, on `aloneIn`, the test their own tools pass); a session whose agent's transcript holds them is answered from the room, as one handed off is, once anyone else reads it, and an older session is read once for such a turn (`personalTranscriptShared`). They are sent for that turn only, as the Humagen SDK's `event.Request.Ephemeral` (the Humagen SDK #206), so a session's transcript never keeps them and the next person's turn carries on in it. Tested: the reviewer's probe (`TestAnotherPersonsTurnInASessionIsNotSentTheFirstPersonsBriefingOrNotes`), a one-person session on a stable prefix (`TestAOnePersonSessionGetsTheBriefingEveryTurnOnAStablePrefix`), opted-in notes (`TestOptedInNotesReachOnlyWhereThePersonAloneReads`), and a held transcript (`TestASessionWhoseTranscriptHoldsPersonalLayersIsAnsweredFromTheRoomOnceShared`). |
| Automations | `/automations` reuses schedule editing and lists GitHub label triggers; bounded installation rules match signed issue, pull request, push and check-run webhooks. Rules reuse client grants, event capabilities and run deduplication. Bot commits are ignored; missing commit author evidence fails closed. Tests and screen definitions cover the builder; CI screens pending. |
| Save as Artifact and diffs | Implemented: `POST /api/v1/sessions/{id}/artifacts` saves an answer, a message (a structured review as its JSON) or a scratchpad through the publication path; retries of the same source, title and content return the existing artifact across processes and restarts, while changed scratchpad content makes a new version; artifact version comparison and file changes share `ChangeReview`, side by side on a desktop, with line pins for review findings. See [conversation-workspace.md](conversation-workspace.md#save-as-artifact-and-diffs). |
| Artifact tools and publish targets | Implemented: `artifact_list` and `artifact_read` give an agent the published files of its conversation, and of shared conversations in its project that the person it acts for reads; `publish_artifact` takes `to` (`artifact:<id>` for the next version, refused unless that id is the latest; `person:<name>` to address the inbox notice) and `edits`. No target widens who reads a file, and a project is not a target. The agent setup page does not list the read tools. See [conversation-workspace.md](conversation-workspace.md#artifact-tools-and-publish-targets). |
| Native GitHub feedback and fix provenance | Implemented: durable reaction IDs confine removals to their original assessments; exact suggestion commits produce reserved system evidence without human ratings or evaluation candidates. Fix PR backlinks use validated session/source-alert identity and the configured public URL. Focused race tests cover replay, ambiguous commits and revoked access; live GitHub writes remain unverified. See [GitHub integration](../reference/github.md). |
| GitHub review tabs | Implemented: Workspace pull, issue and review tabs read bounded GitHub evidence through tenant-authorized clients, display exact-head workflow status and changed-file findings, and preserve their tab references in the address. The repositories a client reads, and a session may choose, are the ones its GitHub App installation covers (`GET /installation/repositories`, kept 5 minutes, at most 1,000), plus any `read_repositories` names; writes are unchanged. Tested with a fake API (`TestSessionOptionsOfferTheRepositoriesTheInstallationCovers`, `TestGitHubSourceReadsARepositoryTheInstallationCovers`, `TestCrossSourceReadsReachARepositoryTheInstallationCovers`); not run against GitHub. |
| GitHub repository settings | Implemented: each repository a GitHub client covers has settings kept in the workspace (`pkg/reposettings`, one versioned record per client and repository, at most 1,000 per client): automatic review and on which events, the agent that answers a mention naming none, instructions pinned as the last instruction layer, reads made before a run starts (the pull request diff, linked issues), and whether runs elsewhere may read it. The client's settings, and so the environment, are the defaults; automatic review is off unless a client or repository turns it on. Set in the console at `/settings/apps/github/<client>/repositories`. Go store, platform and contract tests with `-race` and console DOM tests; checked in a browser against a token client, whose installation is not listed; not run against GitHub. |
| Repository guidance policy | RFC 0014 settings implemented. App defaults and repository overrides are versioned, default off, and cover reading instructions, offering skills, and the format allowlist. The settings form saves overrides and can restore only the app guidance. Store, OpenAPI, DOM, and before/after desktop and phone captures cover the settings phase. Runs read the covered repository's GitHub tree at an immutable default-branch commit under a bounded deadline. Before acceptance, they store the manifest in tenant-scoped storage and pin its digest and blob checksum. Attempts and child runs use the pin, and a session reuses it for the same policy and subject commit. Repository text is an untrusted context message, and the run event records file metadata. Opted-in agents can load a pinned repository skill through the existing skill runner. The caller's tools bound the load. A person can invoke a pinned repository command explicitly. The runtime reads its prompt as untrusted guidance and keeps the caller's tool limits. |
| Repository guidance preview | Implemented for GitHub repository settings. Readers can inspect the saved policy at the default-branch SHA. The bounded preview returns file metadata and skip reasons. It leaves out repository text and hides repositories restricted to their own runs. The API contract and both console themes at phone and desktop widths were checked against the local GitHub fixture. |
| Repository skill import | Implemented. Repository settings can draft a skill in a writable project library from its previewed default-branch commit and package hash. The draft keeps the original package and records its repository path and commit. Existing names and advanced branch heads are refused. The normal library review still governs publication. |
| GitHub answers and place context | Implemented: an ordinary answer on an issue or pull request is the answer alone with an arrow at its end to its console session, posted only where `server.github_links` allows (by default, an `oidc` console at a public address), by an opaque link (`/go/session/<token>`, `pkg/sessionlinks`) that opens only for someone who may read the session; tool calls, helper starts and delegation waits stay in the session (`internal/presentation/github/answer.go`). `get_context` reads the issue or pull request a session started on (title, description, latest comments, files and patches), bounded and in a nonce-delimited data block, through the raising client while it serves the repository's owner, and any other read under the workspace's grants (`internal/platform/github_context.go`), the latest comments through that client's connector (the Humagen SDK's `Connector.ReadComments`, under the same read grants). Briefs from such a run name the place. Go tests with `-race` against fake GitHub APIs; not run against GitHub. See [GitHub](../reference/github.md#the-answer-comment). |
||||||| 488c7d763
| GitHub answers and place context | Implemented: an ordinary answer on an issue or pull request is the answer alone with an arrow at its end to its console session, posted only where `server.github_links` allows (by default, an `oidc` console at a public address); tool calls, helper starts and delegation waits stay in the session (`internal/presentation/github/answer.go`). `get_context` reads the issue or pull request a session started on (title, description, latest comments, files and patches), bounded and in a nonce-delimited data block, through the raising client while it serves the repository's owner, and any other read under the workspace's grants (`internal/platform/github_context.go`), the latest comments through that client's connector (the Humagen SDK's `Connector.ReadComments`, under the same read grants). Briefs from such a run name the place. Go tests with `-race` against fake GitHub APIs; not run against GitHub. See [GitHub](../reference/github.md#the-answer-comment). |
| GitHub reply or review | Implemented: the host chooses what a GitHub run answers with when it starts and saves it on the run's tag (`answer_shape`: `review` on a pull request for an automatic review, a requested review, a rule whose shape is `review`, the bare command `@humagen review` or `/review`; `reply` for anything else). A reply run a person started on a pull request becomes a review once, when its agent calls `start_review` (`internal/platform/start_review.go`; the built-in `code-reviewer` has it); the switch is saved once on the run's record in the run index (`runs.Index.StartReview`, a versioned write, so it holds across processes and restarts) and is refused on an issue, a second time, and for a run an agent or a rule started. The host pins the reviewed commit; the model never writes it. Only a review run is offered `submit_review`, must call it, and posts a native review. Reviews render as prose: the verdict in words, the summary, findings by severity with a small label, a collapsed table from eight findings, collapsed evidence and a hidden marker (`internal/presentation/github/review.go`, `internal/platform/github_shape.go`). Golden files and voice checks in `internal/presentation/github/golden_test.go`; the phrasings that start a review and the refusals in `internal/platform/github_shape_test.go`, the once-only switch across two processes in `pkg/runs/review_test.go` (the Postgres half runs in CI); Go tests with `-race` against a fake GitHub API; not run against GitHub, and no model was run, so whether `code-reviewer` calls `start_review` when it should is not measured. See [GitHub](../reference/github.md#reply-or-review). |
| GitHub reviews as a tool call | Implemented, draft ([#676](https://github.com/urmzd/humagen/pull/676)): a run reviews with one `submit_review` call (verdict, summary, findings) on the existing tool-call and tool-result events; no answer format, no new event type. Every call claims the run's one review on its record first (`runs.Index.ClaimReview`, versioned, with a stale-claim lease); concurrent identical calls wait for the first and return its review, different ones are refused, and a failed or refused post releases the claim. The claimer posts through the Humagen SDK's `SubmitReview` (humagen-sdk#218, pinned at its branch's pseudo-version until it is released), the one place a submitted review is posted, with inline comments and a marker of the run and head. The guard is decided when the review posts: an approve with a blocking finding is refused with the reason; one the policy or the checks do not allow posts as a comment and the run records the event posted. A moved head is refused with a message to review the new head. A review run that ends without a posted review fails (`reviewedTurn`), and one stopped at its step limit also gets a host-written comment saying so; the online check passes only for exactly one accepted call (`checkSubmittedReview`). Lookups read the run index's `Run.review` (`RunReview` in the API): reviewed pull requests, review pins, finding feedback, saving as an artifact. Stored answers in `humagen.review.v2`, `humagen.github.review.v1` and the id before the rename are read only through `internal/legacy` (`ReviewAnswer`, `TestStoredReviewAnswersStayReadable`). End to end with a scripted model and the Humagen SDK's fake GitHub in `internal/platform/submit_review_e2e_test.go`; Go tests with `-race`; not run against GitHub or a real model. See [GitHub](../reference/github.md#submitting-a-review). |
| GitHub review policy | Implemented: an agent's spec says how its reviews decide, `review: {approve: never\|when_clean, block_on: error\|warning\|info}`, default `approve: never` and `block_on: error` (`internal/wire/agentspec.go`); a repository's settings may say `approve: never`, which only makes it stricter (`pkg/reposettings`). The host chooses the event with `ReviewEvent` (`internal/presentation/github/review_v2.go`), never from model output: approve only when the policy is `when_clean` in both the run's and the current revision, the verdict approves, no finding is at or above `block_on`, the Humagen SDK's `ChecksAllow` accepts the reviewed commit's checks (the app's own, by app ID, slug or status creator, left out; none pending or failed; one success; a read at the Humagen SDK's bound fails), the pull request is open, not a draft, on the reviewed commit and not the app's, its author's user ID as GitHub gives it agrees, the app has not approved the commit already and every change request it has outstanding is one the host recorded for this agent (by the sink's `ReviewMarker`), the client authenticates as a GitHub App whose bot account, as GitHub names it (`GET /app`), is its login (a token client never approves), and the run, raised by the client's own connector, was an automatic review, or asked by a comment or review request or resumed by a mapped person known by GitHub user ID who authored, committed or co-authored none of the pull request's commits, every author and committer linked to an account (web-flow's commits read by author) and every co-author an address the client maps or a GitHub no-reply address (`internal/platform/review_policy.go`, `pkg/integrations/github/approve.go`); one approval per commit through the Humagen SDK's `AppReviews` and a create-only claim in the shared state store; a new review dismisses the same agent's stale approval of another head, and once it has posted as a comment or an approval the agent's earlier change requests, while a push dismisses approvals of earlier heads, through the Humagen SDK's host-only `DismissReview`, and a failed dismissal is logged and never blocks the review; request changes on a `request_changes` verdict or a blocking finding; else comment. The Humagen SDK's `MayApprove` hook decides again before an approval posts, and refuses by default (`pkg/integrations/github/approve.go`). Guard table in `review_event_test.go`, the agent mark and model text in `review_mark_test.go`, the hook in `approve_test.go` and `approve_rules_test.go`, the connector the platform dials, for App and token clients, in `review_policy_dial_test.go`, commits and co-authors in `approve_internal_test.go`, recovery in `recovery_test.go`, and the platform cases (green checks approve, a failing or pending check, none, a draft or the app's own pull request comments, a must-fix finding requests changes, `never` and text asking for approval change nothing) in `internal/platform/review_policy_test.go`; Go tests with `-race` against the Humagen SDK's fake GitHub API; not run against GitHub. Built on SDK v0.53.0. The console sets `approve` and `block_on` under Reviews in the agent's settings, saved with its next revision (`apps/console/src/AgentReviewSettings.tsx`, `agent-review-settings.dom.test.tsx`). See [GitHub](../reference/github.md#native-reviews-and-feedback). |
| One trigger, `@humagen` | Implemented: on GitHub only `@humagen` (or the app's login), outside code and quoted replies, starts a run from a comment, review or new issue or pull request (code, HTML comments and quoted replies do not count); the agent named right after it (`ask name`, `name:` or `@name`) answers, else the repository's agent, the client's default, the workspace default, then the entry agent; an agent's name alone asks nobody (`pkg/trigger`, `pkg/integrations/github/trigger.go`). A review requested from the `humagen` account is the default's. On Slack the agent named right after an opening `@Humagen` answers, in the connector and the Slack app. Go tests with `-race` and Slack app tests; not run against GitHub or Slack. See [GitHub](../reference/github.md#who-a-comment-asks). |
| Session workbench | Implemented: the Details pane is a tabbed workbench (`workbench.ts`, `Workbench.tsx`) addressed as `?panel=details&bench=` with a tab's selection in `?benchRef=`. Five tabs are built: Details, Browser, Terminal, Changes and Search (the Side Chat was removed on 2026-11-21). A tab with nothing to show is left out of the strip, and the open tab is brought into view after a reload. What a person does by hand in a tab is recorded per conversation, listed above the composer and folded into their next message as text (`packages/core/src/human-activity.ts`); no API field carries it, and the list is kept in page memory, so a reload before sending loses it. Browser, Terminal and Changes record; Search records nothing. See [workbench.md](workbench.md). Browser: the agent's browser steps from its tool calls, a card under each answer that used the browser, and a person's own look, address, click and typing on the same browser through `POST /api/v1/sessions/{id}/browser` (`internal/platform/browser_view.go`). Not built: the agent's own screenshots are not kept, and there is no live video ([browser guide](../guides/browser.md#look-at-the-browser-and-act-on-it-from-the-console)). Terminal (`WorkbenchTerminal.tsx`): the commands the session's agents ran, live, and on a docker sandbox a person's own command in an instance of its own (`POST /api/v1/sessions/{id}/sandboxes/commands`, `internal/platform/person_command.go`). A composer message that starts with `!` runs a command the same way, from the conversation (`command: true` on a session post or on `POST /api/v1/sessions`, `internal/platform/session_command.go`): it is posted as the person's message with how it came out (`ThreadMessage.command`), so it survives a reload, starts no run, and is sent to the agent that answers the next message, ahead of its words or in the room's transcript, its output quoted (`pkg/threads/commands.go`, `TestABangCommandIsPostedWithItsOutputAndTheNextMessageCarriesIt`). On Home a `!` first message starts the session with its image and repositories and runs the command. The composer shows a hint while the draft starts with `!` and says why where no command may run (`BangCommand.tsx`). Not built: a shell that persists between commands, Stop, and streamed output of a person's command; `local` and `unisolated` sandboxes get no command line. Seen together in a running console (docker sandbox, the pinned browser worker, a stand-in model) at 1280x800 and 390x844, light and dark: the tabs keep their addresses across a reload, the browser card opens the Browser tab, Search opens Terminal and Browser on the call, and five things done by hand in four tabs went to the agent in one message, after which the list cleared. |
| Workspace pane | Implemented: the Workspace is a tabbed pane beside the conversation (`pane.ts`: tabs, active, Expand and split in the address; at most 12 tabs), opened from Conversation Settings and from artifacts in the conversation; a full-screen sheet on a phone. See [conversation-workspace.md](conversation-workspace.md#the-workspace-panel). |
| Memories by scope | Project-chain regression verified: the run's project mounts writable, ancestors mount read-only, and `Run.memory` plus per-run scope paths agree (`TestMemoryMountsKeepOwnProjectWritableAndAncestorsReadOnly`). Implemented: `Run.memory` recorded at memory install and finish on lease and release, `GET /api/v1/sessions/{id}/memory-use`, and the Workspace's read-only Memories section by conversation, session and message. See [conversation-workspace.md](conversation-workspace.md#memories-by-scope). |
| Conversation scratchpads | Implemented: `pkg/scratchpads` on `pkg/state` per request (50 per conversation, 80-character names, 256 KiB, versioned), `/api/v1/sessions/{id}/scratchpads`, the Workspace's Scratchpads section, and `file_read scratch:<name>` for the conversation's agents. See [conversation-workspace.md](conversation-workspace.md#scratchpads). |
| Conversation Workspace panel | Implemented: the visible Workspace header control opens Sandboxes (session sandbox and a nested sandbox per run, from `GET /api/v1/sessions/{id}/sandboxes` and the bounded `Run.sandbox` record), Files and Artifacts. Below the conversation's 3xl breakpoint, panel controls move into Conversation Settings. See [conversation-workspace.md](conversation-workspace.md#the-workspace-panel). |
| Conversation files, scratchpads and change review | Implemented: shared agent/human scratch files with conditional saves, native text editing, Markdown/static HTML previews, unified patch review, contextual composer feedback, immutable publication and editable artifact copies. Verified: 739 console tests, full platform/HTTP/artifact/thread race suites, 21 client transport tests, package typechecks, a production build, zero Go lint issues and 27 responsive browser captures. Imported PR patches support contextual review; comments prepare a message without posting an external review. See [conversation-workspace.md](conversation-workspace.md#files-scratchpads-and-change-review). |
| Durable conversation files | Shared-state deployments with shared blobs use versioned files and import old local scratch once. Isolated deployments also require `execution.isolated_working_files`. Each turn segment pins its base and publishes only after the runtime records the winning attempt. Isolated file writes and shell calls checkpoint bounded copies of the work directory. A replacement instance in the same attempt loads the latest checkpoint or pinned base. A new attempt starts from the pinned base. The isolated file transport requires a POSIX shell, Linux procfs, `find -print0`, `head -c`, `stat -L -c`, `readlink`, `mktemp`, `mv -T`, and standard file commands. Drain old workers before cutover. Background writes outside a tool call can race with a snapshot, and connector processes are bound to their original instance. The leader drops file trees after seven days untouched when no run holds a base pin. Administrators can reclaim unreferenced blobs during [offline maintenance](../guides/deploy.md#reclaim-unreferenced-working-file-blobs). |
| Process roles and leader election (RFC 0004, change 7): `server.role` / `-role` (`all`, `api`, `worker`), `humagenctl worker`, and one leader per database for the singleton loops | Built. `all` is the default and unchanged. `api` runs no anchor worker; `worker` (`humagenctl worker`) runs the turns with no listener and no sign-in; both need Postgres stores, refused otherwise. `pkg/leader` elects with `pg_try_advisory_lock` on a dedicated connection per schema, checked every 2s and campaigned for again when lost; a winner waits three intervals before it leads so the old term has ended; memory always leads. The reconciler, the cron trigger, inbox retention, email notices, source refresh and catalog crawls run on the leader only; connector flush, the sandbox sweep, the observer and egress stay per process. `Platform.Process()` reports the role and leadership for a readiness probe; both are logged. Tested: one leader of two electors and of two platforms on one Postgres, failover when the leader's backend is terminated, a schema per deployment, an api platform leaving a run to a worker on a shared queue, a worker that listens on nothing, and `serve` all-in-one by default. Separate processes still wait on the stores' lock ([Limits at scale](#limits-at-scale)) |
| Large rooms (RFC 0004, change 8): a conversation's stream, coalesced reads, per-room rate and per-person runs in flight | Built. `GET /api/v1/events?thread=<id>` follows one conversation through a room per server (`pkg/rooms.Hub`), which reads its events once for every reader. At most `rooms.coalesce_above` readers (200) it is sent as the workspace's stream sends it; above, a reader is sent at once what involves them (their messages and mentions, runs they asked for, questions put to them) and the rest as one `event: page` (`RoomPage`) every `rooms.tail_interval` (3s), and the console's conversation reads its newest turns on a page. A room's event stream is answered only after the room's source has subscribed to the conversation, so nothing posted after the answer is missed, and a source that fails before that answers 500. Admission judges `rooms.max_runs_per_minute` (600 per conversation) and `rooms.max_runs_per_person` (25 in flight) inside the usage ledger's admission step, counted in memory or, on Postgres, in `humagen_room_rate` and `humagen_room_holds` under an advisory lock per key, shared by replicas; refused with 429 `Refusal` (`room_rate`, `person_runs`). Tested: hub delivery and bounds (`pkg/rooms`), the gate on memory and Postgres with racers in two pools holding both limits exactly, the stream end to end and against the spec (`internal/httpapi/rooms_test.go`), and the console's page refresh. Load, in process: 100,000 readers at 2,000 events a second deliver 21 frames an event (4,762 times fewer than a broadcast), p99 under 0.1 ms for what involves a reader. See the limits at scale |
| Project work presentation | The console's `ProjectWork` has explicit loaded-row filters, recoverable reads and paging errors. The newer consolidated navigation hubs and shared renderer font entry remain authoritative. The Storybook previews were removed on October 30, 2026; `make screens` checks the console itself. See DES-019 and DES-020 in `docs/reference/design-requirements.md`. |
| Hierarchical composer context choices | The plus menu groups Agents, Projects and Skills in named subpanes. Personal chats keep their internal General default out of the root menu; actual channel choices stay within the selected project. Skills reuse the project-scoped resolver and normal tags, preserving drafts and files until explicit Send. Scoped-loading, keyboard and native phone/desktop regressions cover the flow. |
| Console agent experience: calls as messages, Stop on the mark, Activity, checkpoints, inline thinking and steps with how long a turn worked, initials and mention profiles | Built. DES-024 to DES-036. Agents call agents by default: `execution.concurrency` is 4, so a caller waits in one place while its callee runs in another. Checked live with real providers |
| Memory as files (RFC 0004, change 6): `pkg/drive` versioned trees per person, project and agent, with manifests on `pkg/state`, content by hash in the blob store, restore, proposals, bounded history and search, and an in-memory cache; `pkg/memory` notes as `notes/<id>.md` in those trees; `memory_search`; `/api/v1/memory/files`, `/content` (read, `PUT` to write or create one file and `DELETE` to remove one, each against the version it was read at), `/history` (of the tree, or with `file` of one file), `/restore`, `/proposals/{id}` and `/api/v1/memory/search`; install into and diff from a run's files (`drive.Target`, `Platform.InstallMemory`, `Platform.FinishMemory`) | Built, tested: versions, restore and restart on memory and Postgres (`TestVersionsRestoreAndSurviveARestart`), one blob per content per tenant (`TestContentIsStoredOncePerTenant`), a person's tree theirs alone and other tenants' unreachable, proposals and approval, a file write only by whoever may change the tree's notes, with a stale base a conflict (`TestWritingAMemoryFileTakesTheRightToChangeTheTree`), a file created and deleted by the same right and the same conflict rule, the delete audited (`TestCreatingAndDeletingAMemoryFile`), one file's history as the versions that changed it (`TestAFilesHistoryIsTheVersionsThatChangedIt`), the one-time export of old notes and its repeat after a crash (`TestNotesAreExportedToFilesOnce`), install, diff and a run's end (`TestARunsMemoryIsInstalledAndItsChangesKept`), and the composed turn byte for byte unchanged (`TestTheComposedTurnMatchesItsGolden`). Wired into an isolated run's lifecycle (`runMemory`, `internal/platform/memory_lease.go`): installed into the instance's own `/project` and `/me` when the run leases it, and kept when it is released, before the instance is destroyed: committed to the requester's tree on the installed version, so a file changed meanwhile is a conflict and never overwritten (`TestAnIsolatedRunsMemoryIsInstalledOnLeaseAndKeptOnRelease`). `/project` is read only in an instance, so a run there proposes to project or agent memory only through the API. No per-host content cache yet: content comes through the drive's cache in this process. An unisolated run gets no memory files. `pkg/memory` is still the notes' API for every caller; it reads and writes the files |
| Health: `GET /api/health` and the Health tab, each model provider and dependency with recent checks and uptime | Built (DES-037). No provider configured reads as down. Anthropic, OpenAI and Gemini are the default providers; a local model server is reached as OpenAI-compatible |
| Shared web foundation and managed resource browsers | Standard shadcn Radix controls share a semantic theme, self-hosted IBM Plex Sans/Mono fonts, scope drawers and file navigation. Red/yellow/green presets are real settings; default red preserves legacy accent choices and agent hues. Glass is limited to chrome (the sidebar on the app frame, sticky tabs, the search modal and the Inspector); content and popovers remain opaque. A change of screen holds the current screen until the next one's reads land, then cross-fades the content area with the View Transitions API; loading states are delayed, layout-stable skeletons (DES-039). The current console has seven navigation entries; Sessions and Alerts replace the former activity and notification hubs, with Watching for alert rules. Skills and Memory use native immutable/scoped resources. Shared settings rows, the Audit calendar and serialized optimistic pin operations are implemented. Automated delivery checks pass; final browser/CI verification remains pending. See DES-015 through DES-018 and [managed-library.md](managed-library.md). |
| Consistent action icons and readable inbox recovery | Message actions share semantic inline icons, consistent footer sizing and coarse-pointer targets. Inbox alert diagnostics accompanying a failure are disclosed on demand; recovery callout, actions and reference stay grouped, and metadata and related-object labels wrap. Render regressions and native phone/desktop recovery captures cover the reported layout. |
| Notification views and a reader's own marks | Built. Each reader keeps their own marks on any message: read, hidden and deleted, with Unhide and Restore. Views (`inbox`, `unread`, `hidden`, `done`) are drawn from them on `GET /api/v1/inbox`; `POST /api/v1/inbox/marks` marks 1 to 200 messages and `POST /api/v1/inbox/read-all` the newest 600 unread in a view. Counters kept in the same write as each mark give the Inbox and Hidden counts without reading settled messages; Hidden stops at 1000. A shared message is never removed for others. Tested: per-reader and tenant isolation, bounds, replay, retention and the randomized count-against-a-scan check. An announcement hidden before this change is counted in the Inbox total until it is unhidden or settled |
| The console on a phone and as an installed app | Built. 44px touch targets and 16px fields on a touch screen, checked by `make screens`; a modal phone drawer (focus, Escape, swipe, inert page); the composer above the on-screen keyboard (`viewport.ts`); safe areas; one session settings control for routing and approval on phones; the Inspector as a bottom sheet. A service worker (`apps/console/src/sw.ts`) precaches the shell and serves an offline screen, never caches `/api` or `/auth`, never serves an old page, and waits for the person to accept a new version. Safari's keyboard and iOS install need a real device. See DES-040 in `docs/reference/design-requirements.md`. |
| Composer actions | New and existing conversations share one + menu for files and agents. New also offers project, repositories and image in that menu. The current approval mode is a separate text button. See DES-036. |
| Session bulk selection | The Sessions list and sidebar Recents support Shift-click across a range, selection of all loaded rows, and counted bulk actions. A failed action keeps its rows selected. |
| Independent sidebar and content scrolling | The console is bounded to the dynamic viewport; the sidebar navigation and sessions scroll together, independently of page content. Sidebar header and account controls remain visible, including in the phone drawer. The `sidebar-scroll` Chromium screen fixture exercises wheel input and scroll boundaries with long content on phone and desktop. See DES-006 in `docs/reference/design-requirements.md`. |
| Project conversation workspace and native deliverables | Built in the web console. One left-aligned page title, a draft-preserving project picker with wrapping starters, Share placement, docked Context and People drawers, Activity under More, and conversations grouped by project with the agents that took part. Completed tool work is grouped; technical inputs and outputs remain inspectable, and clarification choices require a separate submit. Saved artifacts open in the conversation with immutable-version selection, DOCX and Markdown text, PPTX slides and notes, CSV and first-sheet XLSX previews, presentation mode, original downloads and version-specific revision prompts. Context shows recorded document origins and import times. See [conversation-workspace.md](conversation-workspace.md) for supported formats, limits and the separate backend work for completed conversation moves and live ingestion. |
| Indexed workspace search | Built. The centered native search modal uses bounded `GET /api/discovery?content=true` results across destinations, saved messages and answers, current file text and authored local knowledge passages. Retained external source passages are withheld. Read permissions and current placement apply before excerpts are returned. Derived indexes rebuild from saved records. Message/run window is one year; candidates are capped at 1000 per kind, file text at 65536 characters and source buckets at 50. Historical conversation text is not retroactively erased by a source-access check. See DES-012 in [design requirements](../reference/design-requirements.md) and [sources.md](sources.md). |
| Company agents, personal projects, movable conversations, announcement banner and project/agent finder | Company root homes and durable human personal-project provisioning are implemented in the project store and `GET /api/v1/me`, with owner confinement ahead of inherited ownership and memory/Postgres replay and race tests. Company homes preserve existing enable/allow behavior. Backend publication previews now bind explicit confirmation to current contents and destination versions; completed work moves with immutable accounting, scoped audit attempts and atomic placement history. Active, waiting and externally delivered work stays put. Operational run/artifact/inbox/count/stream projections follow current placement and remove former private provenance. Raw private-source and retained operational-contract publication requires a reviewed summary copy, which creates only explicit human text in a new shared conversation. The original stays private. Company welcome is a retained idempotent announcement; Home banner and the read-confined discovery API are implemented. Agent/project discovery lives inside the new-conversation composer picker, preserving drafts and attachments; existing conversations keep their fixed project. New expert tags/completions and prompt injection are retired, with actionable config diagnostics and retained human-question compatibility. Project history IDs/cursors are opaque and project-scoped; see [company-workspace.md](company-workspace.md). |
| Reviewed agent setup | Backend implemented: bounded owner-confined durable setup records, inactive registry creation, resumable configuration, exact owner/revision test capability through the real runtime, native tool approval and completed-test activation. Public agent creation shares the name reservation boundary. Memory/Postgres restart, partial-failure, concurrent-creation and native OpenAI adapter approval regressions pass. The mounted create wizard uses real provider/model choices, explicit grants, recorded native approvals, resumable inactive drafts and completed-model-test activation. Exact published default skills and final screenshot acceptance are the remaining upper integration work. |
| Initiatives, bounded discovery and safe project forks | File-defined atomic project templates and coordination-only initiative scope are implemented. Initiative Overview shows read-confined descendant activity, reader needs, approved unexpired typed decisions/risks and 30-day run counts. Project forks stage all copied resources behind a central deny gate, publish atomically, retain private resumable plans and optionally capture passive read-only archives. Source-link rules are copied disabled; original source access remains required. Bounded global discovery finds readable projects, agents and conversations. Shared host wiring and final screenshot verification are completed in the upper UI stack. Project-fork operations use a bounded lock pool separate from conversation archive locks; deterministic colliding-ID regressions cover memory and Postgres. Cross-project execution remains denied pending its explicit design question. |
| `internal/wire`: the one seam onto orchestration's run model | Built. Only `internal/wire` reads or writes a trigger's request (text, actor, context) and the connector meta keys, decodes event bodies, and reaches orchestration's definitions; `pkg/call` builds a child through `wire.NewEvent`, and the platform reads definitions through `Platform.Catalog()`. `TestSeam` fails on a new read elsewhere, of `humagen-sdk/orchestration/definition` outside `pkg/agents` and `internal/legacy`, and of `humagen-sdk/orchestration/event/legacy` outside `internal/legacy` |
| Humagen SDK: orchestration, durable storage and sandbox as one dependency | Built. Humagen depends on `github.com/urmzd/humagen-sdk` and has no `orchestration/` directory: The module contains `orchestration`, `durable`, and `sandbox`. The run ledger and queue are opened only through `runschema.Open`, which maps durable's Postgres adapters onto the `orchestration_runs`, `orchestration_run_records` and `orchestration_run_queue` tables, so no table is renamed. Its errors start `durable:`, `sandbox:` and `flow:`. Its own test variable is `HUMAGEN_RUNS_POSTGRES_TEST_URL` |
| orchestration folded in: Humagen on orchestration's event union | Built. The SDK provides orchestration through `github.com/urmzd/humagen-sdk/orchestration`. One `event.Envelope` replaces the tag and the run event: a trigger is `message.posted.v1` (or a connector's own type), Humagen sets its `Agent`, and its meta is the request's context. The bus is subscribed per tenant (`Platform.RunSubscription`), `egress` delivers a run's events to the sink of its channel's scheme, and `runtime.AcceptOwn` keeps run ids as before. Old shapes are read only in `internal/legacy`: a run row's tag (`TestARunRowWrittenBeforeTheUnionIsReadAsItsEvent`), a schedule's `Meta`, and an old reader's SSE `topic` and journal `kind` (`legacy.Topic`, `legacy.KindSelector`). The composed turn is pinned byte for byte, and matched the version before (`TestTheComposedTurnMatchesItsGolden`); a call key joins its run however often it is made (`TestTheSameCallKeyJoinsTheSameRun`). A Slack message names an agent by a bot mention, or by a plain `@name` the client may route to. Not run against Postgres here |
| The API on the event union: `api/openapi.yaml`, `@humagen/client`, `packages/adapter`, the console and the Slack app | Built. The event stream, `listRunEvents` and the run manifest send the envelope with `data` as inline JSON (`platform.APIEvent`), never base64. `RunEvent` is a `oneOf` told apart by `type`, one variant per type in orchestration's catalog, and `UnknownEvent` is the documented fallback; `TestSpecSchemasHaveTheFieldsTheGoTypesMarshal` derives the mapping from `event.Types()` and checks each body against its Go type, and `TestEventUnionParityCatchesAMissingVariant` proves a missing variant fails. `GET /api/v1/events` takes `channel`, `type` and `run`, defaults to the run family, refuses any other family or a control channel, and reads the old `topic` through `internal/legacy` (`TestLegacyTopicParam`, `TestSSEDefaultDenyAcrossTenants`). The journal filters by `type`. The adapter takes the generated `RunEvent`, so a contract change fails its typecheck; a type it does not know gives nothing. The console and the Slack app are on the union: the console's list follows the run state types (`runStateTypes`) and reads agents again through the agents API on every (re)connect, a run's page follows it by `run`, and Analytics asks the journal by type prefix (`type` is repeatable); the Slack app reads frames as `RunEvent` and `InboxNotice`, hands each run's events on once by `seq`, follows a run by `run`, and reads its inbox with `inbox=true`, which sends notices alone (`TestSSEInboxOnly`) |
| `pkg/agents`: each tenant's SDK agent definitions on `pkg/state`, and the one-time move from orchestration's registry | Built and wired in: the platform's agents are `pkg/agents`, resolved by orchestration's `definition.Resolver`, and `platform.OpenPostgres` runs the move at start. `pkg/agents` is a `definition.Source` held to `definitiontest` on memory and Postgres. `legacy.ConvertAgents` moves `orchestration_agents` and `orchestration_agent_revisions` through `definition.FromAgentSpec` once, behind a state marker, in revision order, keeping who wrote each and when; an agent that cannot be moved is disabled and kept in the report (`legacy.AgentConversionOf`), and a platform agent that cannot be moved fails the move. `wire.DefinitionCatalog` reads the store as an `AgentCatalog` |
| Event union (`humagen-sdk/orchestration/event`): one envelope, a sealed body per type, `Unknown` for a type this build does not know, and one catalog of decoder, renderer, sensitivity and opt-in per type | Built. `TestCatalogComplete` fails on a type with no renderer, `TestUnknownKeepsBytes` and `TestDecodeRejectsMalformedKnown` hold the decode rules, and `TestSpecSchemasHaveTheFieldsTheGoTypesMarshal` holds `api/openapi.yaml` to the catalog |
| Channel bus (`humagen-sdk/orchestration/bus`): one bus by tenant, channel and type prefix, with hops and at-least-once delivery | Built: memory and Postgres, held to `bustest` (`TestEmptySubscriptionMatchesNothing`, `TestRootDoesNotSeeControl`). Humagen subscribes per tenant (`Platform.RunSubscription`) and refuses a control channel on the API. orchestration's membership and dispatch (`TestSelfOutputNeverWakesSelf`, `TestHopLimitDrops`, `TestRedeliveryJoinsRun`) are built and not wired in: Humagen chooses agents with `pkg/join`. New bus tables; old rows age out in 24 hours. Postgres runs are CI's integration job, not run here |
| Definitions: the Humagen SDK `.agent.md` plus a policy, pinned per run | Built. A run pins name, version, digest, sub-agent versions and policy hash, and fails terminally when any moved (`TestAPinnedRevisionWhoseHashMovedFailsTerminally`, `TestVerifyFailsClosedOnEmptyDigest`). A spec's agent may be an `.agent.md` file with a `policy` (`TestAnAgentMdFileLandsWithItsPolicy`). Runs under the v1 activity names fail terminally |
| Runtime seam (`humagen-sdk/orchestration/turn`): one turn of a pinned definition for an input event, streaming catalog bodies. `turn/native` wraps the Humagen SDK, `turn/sandbox` puts any Runtime in sandbox | Built and held to `runtimetest`. `humagen.WithRuntime` (`platform.Config.Runtime`) replaces the native turn inside the same sandbox (`TestAConfiguredRuntimeRunsTheTurn`) |
| Durable agent operations | Built: durable versioned assignments and handoff contracts, effective workspace/agent/setup pause at admission, tighten-only action policy with safe inherited provenance, native durable approvals and bounded read-confined network APIs. Reviewed deadline corrections retain the same ledger run; bounded native inbox reminders survive restart without repeating or resuming work. An assignment may carry done checks (contains, does not contain, is exactly, matches): an answer that fails one is held, and the same conversation is continued up to a cap, across a restart. Console controls, policy editor, assignments and network components use the real APIs; an assignment's card lists its checks and how often it was continued, and its recorded run opens the run that answered, with the answer. Global navigation, source-health integration and screenshot states are completed by the corresponding stack layers. See [agent-operations.md](agent-operations.md) for semantics and verification. |

The pieces below are listed, not tabled: their names hold test names and
routes too long for a table column. Each is followed by its state.

- Agentic workspace and control plane: standing assignments, per-action autonomy, pause, agent network, context health and access modes, skills and memory library, initiatives, forking, integration auto-linking
  - Prepared design in [assets/control-plane](https://github.com/urmzd/humagen/blob/main/docs/assets/control-plane/README.md) (the clickable boards were removed on October 30, 2026), with a [gap analysis](../reference/control-plane-gap-analysis.md) against this code. Not implemented beyond what the gap analysis marks as built.
- Slack feedback, uploads, skills, canvases and connection controls
  - Built: like and dislike open the shared feedback modal; run references, ratings, reasons and comments write through the state backend; prompt, answer and conversation context are retrieved from the existing run and thread records and can be collected through a run-scoped paginated API (`GET /api/v1/runs/{id}/feedback`), which names each rater by handle and by name, marks the reader's own rating, never shows a subject, and pages by a number in the order ratings were first given (those kept before come first, in the order last rated), never by a subject (`TestFeedbackNamesRatersAndNeverShowsAnAddress`, `TestFeedbackPagesByANumberThatSurvivesARestart`). Mapped people's uploads are read from the actual Slack message and resolved through orchestration's attachment pipeline. `/skill` lists and invokes the client's configured commands, also registered dynamically in code channels. In a code channel a turn also keeps the context bar to its run's project, agent and console conversation, and names the session once from the conversation's title (`apps/slack/src/codechannel.ts`, fake Slack only: not run in a real code channel, and Slack may ask for a scope the manifest does not request, in which case both are skipped); closing a code channel with a shared summary is written and tested but nothing calls it, because no event says a session is over. `/agent canvas RUN_ID` publishes a finished answer only from its own channel, after reading it as the mapped person. `/agent connections` shows private status and connects or disconnects their own allowed credential references. Tested with fake Slack, the HTTP contract and tenant/person confinement tests. Live Slack validation is checked separately by CI.
- Slack work summary, command output and run details
  - Built in the Slack app: a turn that was posted, not streamed, counts its work by kind once it ends (`workSummary`); a `shell` command that exited non-zero and was not run again with success is shown with its exit code and the end of its output, read from the call's result (`commandResult`), on streamed turns too; an answer offers no Run Details button (the arrow at its end opens its conversation), and the button on older answers still answers a mapped person alone with the run's usage, read as them. Component, renderer, adapter and Slack app tests pass, and `pnpm validate:slack` accepts the blocks. Not yet seen in a Slack client: the captures are the repository's Block Kit preview. A natively streamed turn still shows Slack's own task card per call. See [Slack](../reference/slack.md#steps-command-output-and-run-details)
- GitHub and Slack integrations: signed webhook ingress, tenant-bound tools and delivery through `Invoke`
  - Built, tested with simulated APIs. Durable versioned event/action controls tighten actual installations at execution. Slack bridges support passive inbound, outcomes-only and two-way directions, with server checks withholding private context and native-host checks excluding Activity/source metadata. A private session a Slack thread's tree holds is delivered only back to that Slack thread, and none of its sessions is a person's own private conversation for personal tools (`TestASlackThreadsOwnSessionIsDeliveredWhereItWasAsked`, `TestOnlyTheSlackThreadsOwnPrivateSessionAnswersThere`, `TestASlackSessionTreeIsNoOnesOwnPrivateConversation`, `TestCatalogSearchInASlackSessionTreeShowsNoOwnersEntries`). The app logs a refused delivery once per run. Memory/Postgres replay, contract, policy and native-host regressions cover these boundaries. Live external delivery remains unverified.
- `pkg/clients`: a workspace's Slack apps and GitHub installations as records, each with an identity, an allow-list of agents, options and an enabled flag. Several per surface per workspace, and several workspaces per process. See [clients](../reference/clients.md)
  - Built behind `clients.Store`, in memory or kept with `-state=postgres`, where a restart starts every enabled client again. A client the environment configures is not kept: it is made again at every start. A client saved through the API names only agents that exist and that the writer may read, besides those its record already holds (`TestAClientNamesAgentsThatExist`). Tested with two clients in one workspace and two workspaces in one team
- Routing a webhook to a client: offered to the clients whose identity it states, taken by the first whose own secret verifies the bytes. 404 for unknown or disabled, 401 for a signature no offered client accepts
  - Built. One surface per address scheme sits in orchestration's registry and fans in and out to the clients behind it
- Client secrets: written as a value or an `env:HUMAGEN_*` reference, never returned or logged
  - Built behind `clients.Secrets`. In memory, or kept with `-state=postgres`, where a value is stored as written: guard the database as you would the secrets. A reference keeps no value
- Secret references are default deny per tenant: read only for a variable the operator listed for that tenant with `-secret-refs`, checked where the secret is read, refused the same way whatever the reason
  - Built, tested across tenants and against a record written straight into the store
- Client limits: `max_clients` and `max_clients_per_surface` on the tenant's policy, and a `client` policy scope for runs, concurrency, spend and tokens
  - Built on `pkg/policy` and admission (`usage.Ledger.Admit`). Storage per client is not
- A default client per surface from the `HUMAGEN_SLACK_*` and `HUMAGEN_GITHUB_*` variables
  - Built. Managed by the environment and read-only in the API
- Client API: `/api/v1/clients` create, read, replace, delete, behind `clients:read` and `clients:write`
  - Built, tested across tenants
- Console for clients: Settings, Connections lists them, and an admin can create, disable or remove one
  - Built. The Slack and GitHub connection form writes through the existing clients API, accepts write-only credentials or allowed environment references, and grants no agent reach by default. Creation, refusal, permission and credential-clearing behavior is covered by console DOM tests. Phone and desktop screen checks cover the forms, pending requests and refusal. Limits remain API calls. External delivery still needs a live trial. See [design requirements](../reference/design-requirements.md#des-001-working-integrations).
- Replay with an agent
  - Completed turns offer an agent picker with AgentMark. The existing Fork and message APIs preserve passive history through the selected turn and resend its prompt to the chosen agent. Unit and DOM regressions cover routing, saved branch points and refusal; `conversation-replay-agent` is registered for CI screen checks (DES-058).
- Conversation message metadata and exact timestamps
  - Human messages and announcements expose their recorded local date, time and timezone on hover, focus and tap, with Escape dismissal. Touched conversation and source metadata use spacing instead of separator dots. Console DOM tests cover timestamp access and mixed pointer/focus behavior; phone and desktop captures check that the tooltip stays inside the viewport. Native conversation fork storage, bounded read-only history, immutable lineage, source-chain read checks, source selection and explicit passive bring-back are tested on memory and Postgres. Fork and People inspectors and bounded project switching have DOM and route tests; shared message action wiring is tracked in [design requirements](../reference/design-requirements.md).
- Project configuration forks
  - Bounded durable private plans copy visible project structure, agent configurations with reserved homes, detached channels, skills and explicitly selected confirmed memory/sources. Pending resources are absent from normal reads and denied execution, including governance reads; one project-store transaction publishes the prepared subtree. Memory/Postgres failure, restart, source revocation and concurrent-reader tests cover the gate. Disabled integration rules replay from the captured plan, and optional conversation archives retain passive text only, remain source-confined, and cannot accept messages or runs. Rollups remain tracked in the implementation matrix. File-defined templates atomically create channel and skill configuration; the Initiative template provides an optional coordination parent whose agents cannot execute directly in descendants. Template and initiative scope tests cover memory and Postgres.
- Minting GitHub installation tokens, Slack OAuth installation
  - GitHub: built. A client whose token is a GitHub App private key PEM, with `identity.app_id` and `identity.installation`, signs an RS256 App JWT and exchanges it for an installation token, cached until two minutes before it expires (`pkg/integrations/github/app_token.go`, on the Humagen SDK's `HTTPAPI`); a key without its app or installation is refused when the client is created. Tested against a fake GitHub (`TestAppTokenSourceMintsAndRefreshesInstallationTokens`) and through `CreateClient`. Not live-validated. Slack OAuth installation creates disabled, empty-grant managed clients after verified team/app consent; per-team encrypted tokens refresh before API/file requests. Offline native installation tests pass; live Slack OAuth remains unverified
- GitHub auto-label and per-commit reviews, PR guides, explicit writer-authorized fix commits and workflow reruns
  - Built in `pkg/integrations/github`, on orchestration API capabilities. Rendering in `internal/presentation/github`
- Structured reviews in the console and Slack, with cited code in place
  - Built. A `submit_review` call is a review card in the console, chosen by tool name (`packages/web/src/ToolViews.tsx`), and on Slack; a stored answer in the old review format still is one, read through the legacy path. Earlier: a `humagen.github.review.v1` answer is a review card on both surfaces (`ReviewCard`, the `Review` primitive); evidence pinned to a commit opens its lines through `GET /api/v1/github/source`, read by the workspace's GitHub client. See DES-046
- Slack agent-session status and code-channel command policy
  - Built in `pkg/integrations/slack`. Signed command decoding and optional `AgentAPI` in orchestration. Not live-validated
- Slack stop button: `agent_session_stopped` asks the runtime to stop the runs answering in that session, confirms in the thread and settles the status. The run's message keeps its partial answer, marked stopped
  - Built, tested end to end against the fake with a scripted model whose call is shown to be cancelled. The session-to-run map is in memory and per client: one app's button cannot stop a run another app raised. Not live-validated
- Slack webhook connector: who can start and stop a run
  - Built in `pkg/integrations/slack/sender.go` and `internal/platform` (`slackSender`, `mayRaise`, `slackMayStop`). A mention, direct message, thread reply or slash command starts or continues a run only for a person the client's team maps, writing from the client's team; the stop button and a raised-hand reaction stop a run for a mapped person or the Slack user who asked for it, and a stop is confirmed only for a run that was asked to stop. A start notes each Slack client whose team maps nobody (`noteSlackPeople`). Connector and platform tests with `-race` against the fake (`sender_test.go`, `slack_senders_test.go`, `slack_stop_test.go`). Not live-validated. See [Slack](../reference/slack.md#who-can-start-and-stop-a-run-on-the-webhook-connector)
- Slack requests enter through one shared app per workspace. The `/agent`
  form carries the originating channel to submission and checks its current
  policy before starting a thread. The platform uses that conversation's
  project and routing rules. The workspace entry agent delegates through
  the existing agent call tool. See [Slack](../guides/slack.md).
- Slack app: a conversation continues in a code channel of its own (`surfaces.slack.code_channels`, off by default)
  - Built in `apps/slack/src/codechannel-open.ts`. A person presses Continue in a Code Channel on an answer; the app calls `agents.conversations.create` with a session id made from the thread, says where it went, and keys a mention in the channel by that thread, so it is one conversation. The manifest gains the feature and its scopes only when the spec turns it on. Tested against a fake Slack, refusals included. Not live-validated: the calls and the channel's `origin_link` follow Slack's sample app and were never made against Slack
- Slack app (`apps/slack`): Socket Mode, a client of the HTTP API as a machine. DMs, mentions, `/agent`, shortcuts, Home, live answers in DMs, final answers in shared threads, session status, stop, inbox items in the run's thread. Approvals, questions and inbox alerts are Slack's own card, carousel and container blocks in a message, sent again as sections and then as text when Slack refuses them (docs/reference/slack.md#questions-a-run-waits-on). A thread's conversation is derived from the thread, so a restart loses neither it nor deduplication. Name, tagline, disclaimer and suggested prompts come from a checked branding file (`SLACK_BRANDING`). Streams a crashed process left open are closed at the next start from a file journal. A silent or slept-through socket is replaced, with backoff, and the app exits non-zero after repeated failures. A person the app's client maps posts as themselves into the Humagen thread their Slack thread is (`POST /api/v1/sessions?view=thread` with a surface): the platform reads the tags and files it, the people's messages since the app was last asked there go first as their own messages, posted only, and a message posted before starts nothing again. Anyone else asks through the app, as before, with people's messages folded into the run's text, except in a bound channel: that is a project's channel, so they are told to ask an admin to connect their Slack account and Humagen is not asked (`in a bound channel, someone the client maps to nobody is told to be connected`). The Home tab is the shared Home (`homeView`) for a person the app's client maps, read as them through the client (`act_as` on `GET /api/v1/inbox` and `GET /api/v1/projects`): at most five that need them, newest first, with the rest counted as the inbox's `open` counts them, an agent's draft waiting on them as an owner among them and a posted announcement never; five posted announcements of their projects, unread first; and eight of the projects that name them (`mine` on each project view: they are a member or an owner through an entry for their subject or a `role:<name>` they hold, on the project or as an owner above it, and access only through `*` or only through `projects:govern` does not count), where something happened most recently first and then in tree order, archived ones left out and the rest counted in "N more in Projects", each opening in the console when the app has its address (`HUMAGEN_PUBLIC_URL`). Without it, Review sends what needs them to their messages with the app, where a press is theirs, done for them through the client, with no Snooze or Dismiss since Humagen does those only as the caller, and What's new and Your projects are shown to read. Ask a Question and Build an Agent open a form whose words are posted as them in their messages with the app, Build an Agent tagging `@humagen-builder` where the client reaches it, and Search Context opens the console. It shows no access or connections, which it cannot know. Someone the client maps to nobody keeps the mailbox
  - Built, tested with fakes for Slack and Humagen (`history.test.ts`, `announce.test.tsx`, `dm.test.tsx`, `home.test.tsx`), What's new against the console's Home, and Needs you, its rows and its total, What's new and Your projects the same on both renderers (`parity.test.tsx`), the projects list read for a person against the server on memory and Postgres (`TestAClientsMachineListsAPersonsProjectsAsTheySeeThem`), which of them name the person (`TestNamedIsWhereAnEntryNamesTheReader`, and `TestAPersonsOwnProjectsAreTheOnesThatNameThem` on memory and Postgres), and against a real server with a fake Slack. A run is recorded as the Slack person's when the app's client maps them (`act_as`), and acts for them, so a tool that acts as a person uses theirs; else it is the app's, and acts for nobody. Asking about someone else's message with the shortcut is the app's, for nobody, since those words are the whole request, and in a bound channel it is refused, since only a person's own words are posted there. A message that starts several runs is followed for the first; the others answer in Humagen. Not live-validated
- Whom the Slack app the server starts acts for, from the Platform document (`surfaces.slack.people`, `machine`)
  - Built. At start the server keeps the client record `slack-app-<team>` (`managed: app`) for a surface that maps people, with the machine it made a credential for under `tailscale` or the one the file names under any other sign-in, and starts the app with `HUMAGEN_CLIENT` only once that record is in place. Each start makes the team, the machine and the people what the file says and leaves the rest, which an administrator sets through the API; a file that maps nobody takes them off. The record has no secret and no connector, so files attached in Slack are not read through it. A message that names no agent is answered as with no client (`TestTheSlackAppTheServerStartsActsForThePeopleTheFileMaps`, against a real server with a stand-in for the app's process, `TestTheSlackAppsRecordFollowsTheFileAtEveryStart`, `TestTheSlackAppsRecordFollowsTheFileAndKeepsWhatAnAdministratorChose`). Not live-validated, and not run with the real Slack app or against Postgres
- Questions in Slack: a run's question shows in its thread with Humagen's approval and choice cards and live buttons, answered through Humagen as the Slack person the app's client maps (`slack.machine`, `slack.people`), refused for anyone unmapped without asking, and settled in place
  - Built, tested with fakes for Slack and Humagen. A reply to a question in the inbox, and to a mention in a person's direct messages, is typed in the reply modal (`replyModal`), sent as the person through the client; a mention's reply goes through their inbox, so it posts in the thread as a human message and starts no run, whatever the thread's default, and a viewer who was tagged replies too (`TestASlackReplyToAMentionStartsNoRun`); Something Else on a run's own card opens the same modal, and a press on a card whose question is no longer waiting shows what was recorded in place of its buttons (`questions.test.tsx`). Ask a Question on an approval opens a form, says the question in the thread and asks it of the agent that made the call, as the person, beside the waiting run, whose card keeps its buttons. An approval's menu lets the approval agent decide the thread, set as the person through `PUT /api/v1/sessions/{id}/approval` with `act_as` (`TestASurfaceSetsApprovalModeOnlyAsTheMappedPerson`) and said in the thread with a button back; a card the approval agent decided shows what it decided and why, and what it said of a call it handed to a person reaches the card from the inbox while the app follows the run (`questions.test.tsx`, `question-cards.test.tsx`, adapter `question.test.ts`). Not live-validated, and not run against a real server: no model that asks is wired into `test:server`
- Batch approvals: a batch card's Approve All, Approve Selected, Decline and Cancel All, on the console and in Slack, answer exactly the calls they carry in one request (`POST /api/v1/runs/{id}/answers`)
  - Built. Each call is checked as a single answer is (who may answer, never the asker, the first answer standing), at most 20 a request; the person is told which calls did not go through and why, and the console draws each answered call as recorded while its run still waits on others. In Slack, Approve All and Cancel All read the listed calls from the message the click came from, and a menu value too long for Slack carries none. Tested in Go (`questions_answers_test.go`, `answers_test.go`, the OpenAPI contract), in the adapter, components, renderslack, the Slack app and the console (`batch-answers.dom.test.tsx`).
- Slack and GitHub coworking in projects
  - Built. A project's owners bind a channel to a Slack channel of a Slack client (`slack {client, channel}` on the channel, in the API or the Platform document; one Slack channel bound once, archiving unbinds it; `GET /api/v1/clients/{id}/bindings`); binding one or moving a binding also takes `clients:write`, so no owner captures a Slack channel the client's admins did not give the project (`TestBindingASlackChannelTakesTheClientsAdmin`). A client's `home` is a project and one of its channels, shown only to those who may read that project: a change that names no home keeps one the caller is not shown (`TestAClientsHomeIsShownOnlyWhereTheCallerMayReadIt`). The client's machine posts a mapped person's Slack message with its surface: one Slack thread is one Humagen thread, found by its surface or started and filed from the binding, shared in a bound channel and otherwise in the home, private for a direct message or the assistant pane; the text is read in the one grammar, each message ts is posted once, the client's default answers outside a bound channel, and its allow-list holds, the agents asked for a default of `*` included, there and on every message its machine posts for a person in any other thread (`TestAClientsListHoldsWhereverItPostsForAPerson`). The machine reads its own surface's threads wherever they are filed. An in-process connector's run is filed by the same binding (`stamp`), and `runs.ProjectOf` believes it for `slack` and `github`; it acts for the person the team maps the Slack user to only if they may start it there, as `act_as` asks (the policy grants their subject `runs:write`, and they are a member of the project), and is not started otherwise, nor for someone mapped to nobody, in any Slack channel (`TestAConnectorsRunIsHeldToThePersonItActsFor`); a Slack mention that names no agent is answered as one in a thread there would be, by the bound channel's chain in a bound channel and by the client's default first in its home (`TestAConnectorsRunIsFiledByItsBinding`). Announcements of a project whose general channel is bound are posted there top-level once, with a delivery receipt, the record of the post; drafts never reach a channel, and a withdrawn one's post says only that it was withdrawn. The event stream does not replay, so each time it opens, at the start and after every reconnect, the app catches up: it reads each bound project's newest 50 announcements in the project's inbox, where a client's machine is shown its own receipts and nobody else any (`TestAProjectsInboxShowsOnlyTheReadersOwnReceipts`), edits a post whose announcement changed since its receipt and records the same post again, which moves the receipt's `at` on only after a change (`TestARereportedPostMovesItsReceiptOnOnlyAfterAChange`, on memory and Postgres), and posts, oldest first, an open one with no receipt from the last 24 hours and announced no earlier than the Slack channel was bound (`bound_at` on the channel and on `GET /api/v1/clients/{id}/bindings`, kept while the binding holds, `TestABindingSaysWhenItWasMade`). So an edit, a withdrawal, a restart or a reconnect updates that post, release notes posted at a start after the binding reach a bound workspace general, and a notice during a catch-up posts nothing twice, as each announcement is looked at one look at a time and read afresh, receipt and all; a look asked for during one that fails still runs. The app does this only when its client names its credential as the machine, the only one shown the receipts, and a catch-up that could not read Humagen is tried again with backoff until one finishes, skipping a project the machine may not read; an announcement a notice names is posted only as a catch-up would post it, and the app reads it once more after each receipt, so a change between an edit and its receipt is shown too (`announce.test.tsx`, `units.test.ts`, `humagen.server.test.ts`). Not caught up on: a change to an announcement older than a bound project's newest 50 made while the app was away, whose post keeps its words, withdrawn ones included; old posts in a Slack channel no longer bound; and a post whose receipt Humagen did not take is remembered only by the process that made it. A message's history shows a receipt (`delivered`) to its client's machine alone (`TestOnlyAClientsMachineRecordsAndSeesItsDeliveries`). A reply in an announcement's Slack thread, the one that mentions the app since Slack delivers no other in a channel, starts a shared thread in the bound channel, found by the post's surface: the platform finds the announcement by the receipt at that channel and ts (`inbox.ByDelivery`, rebuilt on replay), and the thread names it (`announcement`). Its turns, and the room each run is sent, start with the announcement as it stands, from the person who posted it, the agent a schedule ran, or Humagen itself for release notes (`kind: system`, sent to a run as `humagen (system)`), never from the replier, who posts the reply as their own message, read in the one grammar and answered by the channel's chain; what it says tags nobody, a later reply finds the same thread, and a withdrawn one then says only that. It seeds only a thread the Slack channel's binding files in its own project, so only those who see that project read the thread, and the announcement is then part of the thread and of its runs' input, read with them under `runs:read`, not `projects:read`. In that channel a reply under one withdrawn before anyone replied, or under a draft, starts nothing (410), and the app says so; after the Slack channel is bound to another project, or unbound, a reply under an old post starts a thread where it is now filed, as any other, open or withdrawn, and nobody there is told what became of it (`TestAReplyToAnAnnouncementsSlackPostStartsAThreadSeededWithIt`, `TestAReplyToAWithdrawnAnnouncementOrADraftStartsNothing`, `TestAnAnnouncementSeedsOnlyAThreadInItsOwnProject`, `TestAnAnnouncementsThreadIsFoundByItsPostAfterARestart` with `-state=postgres`, `TestAnAnnouncementsSlackThreadIsReadAsTheSpecSays`, `TestAReplyToReleaseNotesStartsAThreadSeededWithThem`, `TestReleaseNotesSeedAThreadAsTheSpecSays`, `announce.test.tsx`, `room.dom.test.tsx`). The client's machine is told of them wherever it may see the project, as a viewer too, and a members-only project's only where it names the machine among its members (`TestAMachineIsToldOfAnnouncementsWhereItsClientIsBound`, `TestAnAnnouncementWhereTheAppOnlyViewsKeepsItsReceipt`). The event stream tells a client's machine of a mention or a question addressed to a person it maps, by subject or by a role they hold, once for each such person and at most 20, and for whom (`TestAMachineHearsOfAnExpertQuestionForEveryoneItMapsInTheRole`); the app reads it for them (`act_as`), posts it to their direct messages with Open Thread and Reply, unless they are already in the app's own Slack thread it was raised in (they wrote there, or were mentioned there the Slack way, read with `conversations.replies`), and keeps each person's current. A tag by handle, an invitation into a private thread and an expert asked by a run ping nobody in Slack, so they reach the person's direct messages (`dm.test.tsx`). A reply in the thread settles the mention of its poster. Tested in `pkg/projects`, `pkg/threads`, the platform (`surface_threads_test.go`), the contract and the Slack app. GitHub comments follow the same addressing: a comment's `@agent` and `auto_labels` tag, and one that mentions the app's own login (`github.login`) and names no agent reaches `stamp` untagged and is answered as an untagged Slack message outside a bound channel is, by the client's default and then its home channel's chain, under its allow-list, filed in the client's home for nobody, with nothing run or posted when no default answers; it posts no PR guide (`TestAGitHubCommentToTheAppIsTheClientsDefaults`, in memory and with Postgres, `TestAnUntaggedGitHubCommentFallsToTheHomesChain`, `TestAnUntaggedGitHubCommentNobodyMayAnswerStartsNothing`, driven by a fake connector's tag in the shape orchestration's connector raises, and `TestACommentWhoseAgentIsResolvedLaterPostsNoGuide`). orchestration's GitHub connector raises such a comment (`github.Config` with `Login` and `DefaultAgent`), and through it a signed comment that mentions the app and names no agent is answered by the client's default, while one that mentions neither the app nor an agent starts nothing (`TestASignedCommentToTheAppIsAnsweredByTheClientsDefault`)
- `packages/adapter`: the shared platform-to-UI adapter, run events and inbox messages to Humagen's model and Humagen actions back to platform calls, shared by the console and the Slack app
  - Built. A parity test renders one adapted state with both renderers
- Slack app routing: a message that names no agent, with no client or app default, is sent with no agent, so the platform's default chain decides. The app picks nothing itself, and when the platform answers 409 it says "Tag an agent, for example @helper". Where the default is `*`, the platform asks the agents available there whether to join, only those the client may route to, and each that joins answers in the same Slack thread; `@auto` in a message tags nobody
  - Built, tested with fakes. `pnpm validate:slack` was not run for this change: its checks call slack.com, which this environment could not reach
- `pkg/call`: edge, modes, depth, fan-out and lease checks
  - Built, tested
- `pkg/runs`: run index, call tree, statistics, and what each project holds (its conversations, the runs in flight in them and when one last changed), counted as runs are recorded and change rather than scanned
  - Built. Read and written per request (`runs.v2`): every change is written before it is reported, at the version it read, nothing is written behind, and a run's usage tally is kept with the run, so a report folded twice counts once
- `internal/platform`: orchestration composed, `Invoke`, `Call` with the spawn allowlist
  - Built, tested
- Ledger reconciler: ends runs whose retries ran out with no final event
  - Built, tested
- `pkg/auth`: OIDC sign-in, machine tokens, roles and scopes
  - Built, tested against an in-process issuer
- Okta SSO and Tailscale Serve identity
  - Okta uses OIDC without forcing reauthentication. Local development with `-auth=tailscale -development-tailscale-sign-in` trusts Serve on loopback, maps namespaced subjects through the authorization policy, and needs no application sign-in. The Slack app the server starts signs in with a token the server makes for it at start, kept in memory and taken only on loopback
- `pkg/authz`: a policy language mapping claims to roles and roles to permissions, with Explain
  - Built. The built-in policy declares the four roles. `HUMAGEN_AUTHZ_POLICY` loads a file
- `pkg/auth/mockidp`: a loopback-only development identity provider, `-auth=mock`
  - Built. Tokens go through the real verifier
- Pull requests board and list
  - Visible recent agent reviews, URL-backed filters and conversation pull-tab links; endpoint race tests and DOM coverage, screens registered for CI
- HTTP API, sessions, event stream
  - Built, tested
- Managed BigQuery setup and consent renewal
  - Private immutable definitions, explicit dedicated OAuth binding, scoped ADC/reference fallback, per-use authorization and metadata verification implemented. Race/API tests and actual PostgreSQL managed-name/cross-process tests pass. OAuth is metadata-only. See [BigQuery setup](../guides/bigquery-connection.md).
- Encrypted service authorization and managed Slack/GitHub installation
  - Backend and API implemented with tenant/person consent, empty installation grants, persistent health and confined connection detail. Offline native-provider and full HTTP response/spec race tests pass. Live provider consent and the console follow in separate layers. See [connections](../reference/connections.md).
- API contract: `api/openapi.yaml`, OpenAPI 3.2, every route with its permission and a typed event union. Tests check it against the registered routes, the permissions the server enforces, the Go types' JSON fields, and real responses and the event stream. See [API](../reference/api.md)
  - Built. Webhook ingress under `/connectors` is left out on purpose
- `packages/client`: `@humagen/client`, generated by oag from the contract, with a hand-written layer for auth, decoded events and downloads
  - Built, tested against an in-process server and run once against `make dev`. No surface uses it yet: the console still has its own `apps/console/src/api.ts`
- Schedules through orchestration's cron trigger: pause, run now, next fires, history
  - Built. Kept with `-state=postgres`, paused or not. A clock occurrence runs the agent its schedule names, tested through the cron connector's own tick (`TestAClockTickStartsARunOfTheSchedulesAgent`); one that cannot start a run is logged as an error and tells nobody else.
- Each scheduled run is a session in its project (`internal/platform/schedule_sessions.go`): once admitted, a cron occurrence or a run-now opens a session keyed (`schedule://<name>`, its agent, the occurrence), filed in the schedule's project, read by the project's readers and belonging to who wrote what the schedule runs; the same occurrence again finds the same session, a refused one leaves none, and a thread the tag names is never believed. `GET /api/v1/sessions?parent=schedule://<name>` lists a schedule's runs, `?project=~` is the workspace itself, and `GET /api/v1/schedules?project=` lists the schedules filed in one project. A project's view says its `visibility` (private, shared or workspace)
  - Built, tested (`TestEachScheduledRunIsASessionInItsProject`, `TestAScheduledRunNamesNoThreadOfItsOwnAndARefusalLeavesNoSession`, `TestVisibilitySaysHowWidelyAProjectIsRead`, the routes in the contract test). A session that cannot be opened leaves the run its own conversation, as before, and logs why
- Editing a schedule (`PUT /api/v1/schedules/{name}`): expression, agent, text, project, a description and its time zone, keeping its pause state, creator and history. An edit that names no zone keeps the schedule's. The edit is checked in full before it replaces anything, and an edited schedule starts afresh rather than catching up on its new expression
  - Built, tested
- `pkg/journal`: event log, query, run traces
  - Built, 100,000 events per tenant. Read and written per request: an event is kept by time and by run, once by run and sequence, and nothing is written behind
- `pkg/alerts`: rules on run failure, failure rate and duration
  - Built. Kept with `-state=postgres`: rules, alerts, numbering and cooldowns
- Canonical session console and audit follow-on
  - Implemented: seven-entry navigation, session Details, persistent feedback, builder previews and health, source-anchored alerts, explicit continuation, readable context names, priority notification preferences and visible recovery paths. New and Search scroll with recent sessions; unknown paths stay Not found. Automated behavior is covered by console/native suites; responsive screenshots, live providers and measured browser request totals remain unverified. See DES-070 through DES-074.
- Session alert delivery
  - Built. Canonical priority controls native and opt-in email delivery; reads never resolve attention. Authoritative question outcomes settle projected alerts, and session lists prioritize visible open attention. Confirmed credential rejection creates a private owner reconnect session with replica-safe dedupe and transport repair. Native Slack use, MCP and health rejection reports compare the exact consent revision and token; GitHub App mint rejection uses a verified current-owner receipt with disconnect and reconnect fences. Fake-provider race tests cover these boundaries; live consent remains unverified. See [session alerts](../guides/session-alerts.md).
- Background work (`pkg/background`, `internal/platform/background.go`): run tools `notify`, `watch_start`, `goal_start`, `task_start`, `background_list` and `background_stop`, which every agent has on a turn it takes for a person, without its definition naming them (`withBackgroundTools`). Each kind is a loop of runs of the same agent for the same person: a watch checks every interval in its own private session until an answer is not NONE; a goal takes turns in the session that set it until GOAL MET or GOAL BLOCKED; a task is one run in its own private session. A run's end settles it, the leader sweeps every 30s, and the person gets one inbox message when it ends on its own. Bounded per kind, 20 per person and 500 per workspace.
  The owner needs standing `runs:write` in the workspace policy and project access to create background work or start another turn. If the workspace permission is revoked, the next attempt ends the task before a run is admitted.
  - Built, tested on the in-memory store and the offline model (`TestWatchChecksInTheBackgroundAndTellsThePerson`, `TestGoalKeepsTakingTurnsInItsSession`, `TestTaskRunsInItsOwnSessionAndTellsThePerson`, `TestBackgroundStopAndBounds`, `TestNotify`). The console lists and stops a session's own in that session's Details (its Background section), over `GET /api/v1/me/background` and `POST /api/v1/me/background/{id}/stop`. A person a Slack client maps is also told in Slack: a reply in the app's Slack thread that asked, else a direct message (`TestBackgroundWorkAskedInSlackRepliesInTheThread`, `apps/slack/src/dm.test.tsx`). Live providers and a live Slack workspace unverified. See [background work](../guides/background.md#how-it-reaches-people)
- Schedules from a conversation (`internal/platform/schedule_tools.go`): run tools `create_schedule`, `update_schedule`, `pause_schedule`, `resume_schedule` and `run_schedule`, the API's own schedule operations served in-process through their routes as the person the run acts for. A schedule is filed in the conversation's project and owned by that person; only that project's schedules are reached; `post: here` delivers to the conversation's Slack channel. Every call is asked of the person whatever the action policy allows, with a specific card ("Create a schedule: plaud-new, every 15 minutes, posts in this Slack channel (C0PLAUD) only when something fires", "Run plaud-new once now") whose fields (`packages/adapter/src/schedule.ts`) say what it checks, how often, the agent, where it posts and the next run. The tool answers with `next_run` in UTC, and `say` gives it in the schedule's time zone, the person's own unless the call names `timezone`
  - Built, tested on the in-memory store and the offline model, through the real API routes (`TestAnAgentSchedulesWorkForThePersonItWorksFor`, `TestEveryScheduleCallIsAskedOfThePerson`, `TestScheduleToolsRefuseRunsThatActForNoPerson`, `TestHereIsTheConversationsSlackChannel`, `TestCronInWords`; adapter `schedule.test.ts`). Live providers and the Slack card against Slack's validator unverified. See [schedules from a conversation](../guides/schedules-from-a-conversation.md)
- Configurable alert rules: replace (`PUT /api/v1/alert-rules/{name}`), description, pause, project scope beside agent scope, a cooldown, a `spend` kind over a window in micro-USD, and `notify`, which addresses the inbox message to subjects and `role:<name>` entries among the people who may read alerts
  - Built, tested. Notify names people by subject, not by email
- Alert triage (`pkg/alerts/triage.go`, `internal/platform/alert_triage.go`): every alert is labelled as it opens with a probable cause, a suggested severity, a next step and related alerts, as a suggestion that changes nothing else on the alert. The rules label it by default, deterministically; a workspace may choose a triage agent (`workspace.triage_agent`, Settings, off by default) whose answer replaces the rules' when it can be read. The agent's run is housekeeping but is admitted and stopped under spend, token and run limits, at most 10 at once and one every 30 seconds per workspace and server, alerts of one rule and agent raised together asking once; it runs with none of its agent's tools, acts for nobody so the alert tools refuse it, reads only related alerts in the alert's own place, fenced as data, and is never sent the run's question or answer. Shown on the Alerts row and opened under it at `/alerts?alert=<id>`
  - Built, tested with a scripted triage model (`TestTheTriageAgentLabelsAnAlertAsASuggestionOnly`, `TestATriageAgentThatFailsLeavesTheRulesSuggestion`, `TestAnUnreadableTriageAnswerLeavesTheRulesSuggestion`, `TestTheTriageAgentCannotResolveAnAlert`, `TestAnAlertIsLabelledByTheRulesWhenTheWorkspaceChoseNoTriageAgent`, `TestATriageAgentIsAdmittedUnderTheLimits`, `TestAnAlertStormAsksTheTriageAgentAtMostItsBurst`, `TestARelatedAlertIsInTheAlertsPlaceOrNotShown`, `TestAnAlertToolAnswersWithoutTheTriage`; `pkg/alerts` `TestTheRulesLabel*`, `TestRelatedAlertsAreRecentSimilarAndBounded`). A live model as triage agent unverified
- `pkg/knowledge`: sources, documents, BM25 search, per-document exclusion, saved variants
  - Built. Lexical by default; with `knowledge.embedder` (hashing, OpenAI-compatible or Vertex AI) passages also get vectors in the background, kept beside them, and search fuses vector and BM25 rankings over the same permitted passages ([RFC 0005](../rfcs/0005-federated-retrieval-and-catalog.md), change 1). Kept with `-state=postgres`, passages included. Native scoped source creation saves its refresh cadence atomically; bounded selection, last-good copies, frozen versions, freshness stops and current-policy scheduled refresh share the durable lifecycle. External retained text and per-file metadata are withheld pending current-reader file authorization. Explicit unfrozen provider queries use the reader's current reference and selected resources, never cached fallback; external saved variants and frozen-snapshot queries fail closed. Native evidence records source authority before model input; external, unknown and missing-source citation projections are withheld without network calls. Authored manual collections keep native search and curation. Rule previews and observed relationships remain bounded and permission-confined. Source-access and full Go race regressions pass; final browser/CI verification is pending. See [sources.md](sources.md).
- `pkg/catalog`: the catalog of what exists in connected systems (tables, columns, descriptions; never data) ([RFC 0005](../rfcs/0005-federated-retrieval-and-catalog.md), change 2)
  - Store built, tested: connectors per tenant, a crawl replaces a connector's entries in one write (`TestReplaceIsWholeOrNothing`), hybrid search with the same embedder as `pkg/knowledge`, vectors kept across a recrawl when an entry's text is unchanged, the owner sees entries by default and the project's members only while published, with who published or withdrew and when (`TestPublishAndWithdrawAreRecorded`). `pkg/catalog/bigquery`, the first connector kind: a crawl lists a project's datasets and tables with schemas and stats, all or nothing (`TestCrawlFailsWhole`); a query is dry-run first and refused before it runs unless it is a single SELECT, inside the connector's datasets and under its byte cap, then runs with that cap as BigQuery's maximum bytes billed and a row and size bound (`TestQueryIsRefusedBeforeItRuns`). The credential is a reference to a service account key, or Application Default Credentials. Wired: `connectors` in a Platform document declare each tenant's connectors, crawled on their `refresh` cadence or on the owner's `POST /api/v1/catalog/connectors/{name}/crawl`; `GET /api/v1/catalog` browses and searches what the caller sees; publish and withdraw are owner routes, withdraw also open to whoever governs the workspace. `catalog_search` shows a run published entries everyone its answer reaches may see, and the owner's own only in their private conversation (`TestCatalogSearchFollowsTheAudience`); `catalog_query` runs with the connector's credential, so only for its owner in their private conversation (`TestCatalogQueryIsTheOwnersAlone`). Built: Snowflake catalog/live SQL and GCS/S3 metadata catalog and per-reader collected text (changes 3 and 4). Library > Catalog browses and searches entries, expands columns, and exposes owner crawl/publish/withdraw actions (change 5, DES-063). The Sources page also lists the connectors and entries a reader sees, with columns on demand, and offers the owner Crawl, Publish and Withdraw (`CatalogBrowser` in `apps/console/src/SourceCatalog.tsx`, DES-065). DOM, route and connector race tests cover the boundaries. Sample values remain off.
- Voice notes and Groq (docs/guides/voice.md): the System spec's `speech` slot (`none`, the default, or `groq`), `pkg/speech`'s `Transcriber` (and `Synthesizer`, built for groq and used by nothing yet) with an in-memory `Fake`; `kind: groq` under `models`, the OpenAI-compatible adapter on Groq's base URL with `env:GROQ_API_KEY`; the ingress hook `(*Platform).TranscribeVoiceNotes`, called when a Slack message that starts or continues a thread carries files, which puts each audio attachment's transcript after the text, marked `[Voice note, <language>]`, and keeps the recording attached; `GET /api/v1/voice` and `POST /api/v1/voice/transcriptions` (`speech:write`, the body capped at 10 MiB and its type sniffed); the console's microphone records with MediaRecorder and puts the words in the draft
  - Built, tested: the groq client against a fake server (multipart, `verbose_json`, the key, the size cap before anything is sent, the timeout, a provider error without the key in it), the hook (only audio, another tenant's digest unread, at most 4 notes, the text within 8,000 characters, each failure said in the message), the routes in the contract test and their permission, the spec's and the guide's examples, the composer with a fake recorder (recorded, transcribed, too long, refused, failed). Not tested against Groq's live API: its request and answer shapes are from its OpenAI-compatible documentation as read from other sources, and its text-to-speech is not called anywhere. Not tested end to end through a Slack download (the hook and the two lines that call it are). Not built: WhatsApp, iMessage and SMS (the connectors in `urmzd/the Humagen SDK` call the same hook), spoken replies
- Live voice in a console session (docs/guides/voice.md#live-voice): the System spec's `realtime` slot (`none`, the default, or `openai`), `pkg/realtime`'s `Provider` with an OpenAI Realtime client over a WebSocket and an in-memory `Fake`; `GET /api/v1/sessions/{id}/voice/live`, a WebSocket relayed by the server (the key never reaches a browser), which posts each utterance as the person's spoken message through the same path as a typed one, reads the run's answer aloud as it is written (`nextSpoken`), and cancels speech when the person talks over it; asked without an upgrade it says whether it would open; the console's Talk Live button and `LiveVoice` view
  - Built, tested: the OpenAI client against a stand-in WebSocket server (the session set to hear without answering, audio appended, a response outside the conversation from text alone, cancel before and after a response is created, late audio dropped, a refusal without the key); pricing of each kind of token; the spec slot's defaults and refusals; end to end through the HTTP server with the fake provider (heard words posted as a spoken message, the answer spoken and captioned, barge-in by voice and by Stop, the cost bound, the workspace's bound on live conversations, 409 without a provider, 404 for a session the person cannot see, another origin refused); the console's state, PCM conversion and refusal reasons. Not run against OpenAI's live API: no key was used, so latency, voice quality and whether the model reads an answer word for word are not measured
- `pkg/memory`: per-agent notes sent with every turn, written by people or by a memory agent
  - Built. Kept with `-state=postgres`
- Housekeeping runs: a title agent names a conversation, a memory agent writes notes after a turn
  - Built. Off until a workspace picks the agents, and never on the offline provider. The settings keep each agent by its own name, whatever spelling names it. The memory agent is not asked about a conversation that acted for a person with a person-scoped tool. A housekeeping run, and the conversation of its own it makes, is read where the turn it serves is, and a title or memory agent that lives in a project is asked only about the turns there and below, so nobody who reads a turn is shown a run of an agent they may not read. A summary counts the run with the turn, and the directory counts the conversation at the workspace, where it is filed, only for a reader who may read the turn (`TestAHousekeepingAgentThatLivesInAProjectServesOnlyItsTurns`, `TestAPrivateThreadsHousekeepingStaysInIt`, `TestAHousekeepingRunIsCountedWithTheTurnItServes`, `TestSystemThreadsAreTheConversationsSystemRunsOpened`)
- `pkg/corpora`: corpora, named bodies of knowledge that hold knowledge sources and catalog connectors, with an owner, readers and cross-corpus links ([sources.md](sources.md#corpora))
  - Built: the store on memory and Postgres with the 200-corpus bound held across two processes (`TestTwoProcessesAgreeOnCorpora`), `/api/v1/corpora` routes, readers by person, project or workspace, owner-only changes and hand-off, members shown by the source's own rules with hidden ones kept (`TestACorpusIsReadByItsReadersAndChangedByItsOwner`). Not built: corpus search and tools, live warehouse queries as the reader, the console pages, graph, maintenance and sensitivity
- `pkg/evals`: suites of deterministic checks for agents, retrieval metrics for knowledge, scored by the Humagen SDK
  - Built. Kept with `-state=postgres`. A run going when the process stopped is read back as errored
  - Console: an agent's health row shows the checks on its recent runs (pass rate, window, the check that fails most, runs flagged for review) beside each suite's last result, schedule and Run Now. A suite's schedule is set on the Evals tab (Off, Hourly, Every 6 hours, Daily, Weekly or a custom number of hours, one hour to thirty days); `GET /api/v1/evals` says when each schedule next runs (`next_run_at`, from `evals.NextRun`, the rule the schedule loop uses) and who it runs as (`created_by_name`), and agent health counts `flagged` runs. A fresh install seeds no suite (see [prompt evaluations](../reference/prompt-evaluations.md#a-first-suite)). Tested in `pkg/evals` (`schedule_test.go`), `internal/httpapi` (`agent_health_test.go`) and the console's `agent-health.dom.test.tsx` and `evalHealth.test.tsx`
- `pkg/signals`: one run's signals (own spend, model calls, tokens, latency, time parked, tool calls and errors, attempts and retries, ratings), a pure fold of its events and feedback records ([RFC 0008](../rfcs/0008-feedback-run-signals-and-training-export.md), change 1)
  - Built. Online evaluation folds lifecycle, model usage and tool execution from legacy or SDK message journals. Dual publishing counts each observation once. Tested in `pkg/signals`.
- Eval candidate review queue ([RFC 0008](../rfcs/0008-feedback-run-signals-and-training-export.md), the eval case part of change 4)
  - Built: a down rating with a reason opens a candidate, listed newest first by `GET /api/v1/eval-candidates` (`evals:read`) and shown on an agent's Evals tab. A reviewer with `evals:write` accepts it into one of the agent's suites with their own checks (`POST /api/v1/eval-candidates/{id}/accept`) or dismisses it (`DELETE /api/v1/eval-candidates/{id}`); both are audited. Only the question and the checks are copied, never the answer, and a candidate from a run the reader may not read is neither listed nor told apart from one that does not exist. Not built: instruction and memory proposals, drafting into a new suite, and the routes as agent tools. Tested in `internal/httpapi` (`eval_candidates_test.go`, the confinement sweeps) and the console's `eval-candidates.dom.test.tsx`
- Conversations: threads, branches, any agent on any turn, replayed history with a configurable limit. Listed by project (`project=`), by a project and everything below it (`within=`), `~` for the workspace, and by channel (`channel=`). A conversation from before threads reads as a shared thread in `general` of its project, with its people and agents as participants, and gains a record the first time it changes. Its people, and every conversation's in a list, are whom its runs acted for: a connector's run is the person its user is mapped to, never that user, and a run that acted for nobody, such as one for a Slack user no client maps, is neither a participant nor the owner (`TestAConversationsPeopleAreWhomItsRunsActedFor`). `GET /api/v1/sessions/{id}?view=thread` is paged: the thread's record, who answers there, and 200 turns a page, newest page first. A turn through `POST /api/v1/runs` is answered as a message posted in its thread would be: untagged, by the thread's default, the acting client's, the channel's (a new conversation is in `general`), then the project chain's; a follow-up after an answer in a room is sent the room up to it, each earlier follow-up with who asked it, and its own words with who asks them, and is filed in the room's channel, and the next message's agents are sent it (`TestAFollowUpInARoomNamesWhoAskedEachTurn`)
  - Built. Kept with `-state=postgres`, with the run index and the thread store. The console's conversation reads every page (at most 50) to walk the branch from its start, and a room keeps every turn it has read as its newest page moves on; both tested against a stubbed API, with 201 turns. Its chat bar posts a message to the conversation after the turn on screen, which runs only the agents it tags, or with none tagged the agents the conversation has selected; Retry and Regenerate still ask a turn again through `POST /api/v1/runs`. On a phone a conversation's and a room's title has a line of its own
- Channels on the project record (`pkg/projects`): every project has `general`, which cannot be archived; at most 20 a project, archived ones included; a channel's title, purpose (sent to every agent answering there) and default, which must be able to answer in the project; the file's channels changed only by the file; every change in the project's history. Routes `GET`, `POST /api/v1/projects/{name}/channels`, `PUT`, `DELETE` (archives) `/api/v1/projects/{name}/channels/{channel}`, behind `projects:read` and `projects:write`. The Platform document's `channels`, on the workspace and on each project, are merged at every start and changed only by the file
  - Built and tested, kept with `-state=postgres`. A file's channel default is checked for its form at `humagenctl config check`, and whether it can answer only when a message is posted. The console's project page has a Channels tab (`/projects/{name}/channels`) listing each channel with who answers there and New Channel, and each channel is a page (`/projects/{name}/channels/{channel}`) listing its threads, paged on the server, with a composer that starts a shared thread
- Shared threads, tagging and the room (`pkg/threads`, `internal/platform/threads.go`): a thread's record with participants and a default, people's messages that start no run, the tag grammar (`@agent`, `@handle`, `@sme`, `@sme:topic`, Slack `<@U…>` through the posting client's people, nothing inside code), what a message starts (tags first, every tagged agent side by side, however many it tags, bounded by budgets and admission like any run (`TestEveryAgentAConsoleMessageTagsAnswers`, `TestABudgetStillRefusesTagsPastItsLimit`), and a skill named in a console message with no agent tagged goes to the conversation's selected agents, or with none asks the agents available whether to join, each that joins told to use it, while a client's message goes to its default with the skill; tagging only people or experts, an answer, a reply or Post Only starts nothing; a message a person posts in the console, as themselves, runs only the agents it tags or, with none tagged, the agents the conversation has selected (rule `routed`), so with neither it starts nothing (rule `untagged`), whatever default is set (`TestTheConsoleRunsOnlyWhatAMessageTags`); otherwise, for a message a client posts from Slack or GitHub, the default the thread inherits from the thread, the client, the channel and the project's chain, a named agent alone or, for `*`, each agent that joins; one that stopped being available starts nothing and says why (`TestOnASurfaceTheDefaultAnswersAndFailsClosed`)). A thread may select agents (`agents`, at most 5, and `mode`, `join` or `all` (a stored `best_fit` reads as `join`), on `POST /api/v1/sessions?view=thread` and `PATCH /api/v1/sessions/{id}`, which anyone who may post there changes; the PUT also moves a private conversation that has no runs, which takes its starter or an owner of its project, as Share does, `TestAPrivateConversationMovesWhileItHasNoRuns`, `TestOnlyItsStarterMovesAPrivateConversation`): its untagged console messages go to them (Slack and GitHub keep their defaults), each of them that decides to take the message, or each side by side (at most 3), with none taking it waiting for a person (`TestAMessageNoSelectedAgentTakesWaits`), and each such run records how in `routed`, a skill named goes to them, and a tag wins over them (`TestSelectedAgentsAnswerAConversationsUntaggedMessages`, `TestASkillGoesToTheSelectedAgents`, `TestSelectingAHiddenAgentAnswersAsAnUnknownOne`, `TestAHiddenSelectedAgentIsNoOracle`, `TestJoiningInASlackThreadAsksOnlyAgentsTheClientRoutesTo`, `TestRoutingIsKept` on memory and Postgres). A conversation the console starts is private, its starter's alone, until it is shared: `POST /api/v1/sessions/{id}/share` moves it into a channel of a project the sharer is a member of (`general` in another project) and makes it shared there, adding the people it names who can read that project, each told once in their inbox, and saying in `not_added` who was not and why (`TestSharingTellsThePeopleItAddsAndAddsOnlyWhoCanRead`). Only a participant shares, and publishing a private conversation or moving one takes its starter or an owner of its project, so someone tagged into it does not publish it (`TestOnlyItsStarterPublishesAPrivateConversation`); it moves only while no run has been filed in it (409), a share and the start of the thread's runs are serialized so no run is filed in the project it left, a default or selected agent that cannot answer where it goes is dropped in the same write (`TestSharingDropsSelectedAgentsThatCannotAnswerThere`), a message posted just before a move starts nothing for a poster who may not post where it went (`TestAMessageStartsNothingWhereItsConversationMovedOutOfReach`), only a participant moves one (`TestAGovernorWhoTakesNoPartDoesNotMoveAPrivateConversation`), a person counts as posting in the console only with no acting client, whatever a client is called (`TestAClientCalledConsoleKeepsAClientsRules`), a surface's thread stays where and as it was filed, a mention raised in it is read where it is now (`TestAMentionIsReadWhereItsConversationWent`), and it answers the thread as `GET /api/v1/sessions/{id}?view=thread` reads it (`TestSharingAConversationMakesItSharedInAChannel`, `TestAConversationIsPrivateUntilShared`, `TestShareIsKept` on memory and Postgres). Each run is sent the room up to its message, one turn a line after who took it, people by name and handle and agents marked as agents, fenced off from the message, which follows with who posted it, so nobody's words read as the poster's (`TestNoOneInTheRoomPutsWordsInThePostersMouth`); it records the channel and the message it answers. Each run a message starts acts for the person who posted it, never for another participant, so a tool that acts as a person uses the poster's own credential, though the run reads what others said in the room (`TestARunAMessageStartsActsForThePersonWhoPostedIt`). A failed answer is retried from the inbox by the poster alone, as an answer to the same message (`TestARetryOfAThreadsRunAnswersTheSameMessageForThePoster`), and a turn whose room holds an answer that reached a person's own credential is not taught to memory (`TestWhatAPersonsCredentialReachedInARoomIsNotTaughtToMemory`). A person posts only as themselves or as the person a client's credential acts for, and no route names an author. Every thread route names people by handle and calls them by their name or else their handle, so a subject that holds an address is never shown, and people are added to a thread by handle; an answer posted in a thread for that person is checked against them and recorded as theirs, with the credential as the way it came. A message is refused before its tags are looked up when it is empty or over 8,000 characters, and each name it writes is looked up once: agents in one read of the tenant's agents, so a message tags any number of them (`TestFifteenTaggedAgentsAllAnswer`, `TestARosterLetsAMessageTagAnyNumberOfAgents`), and at most 10 people, experts, roles and skills, each a lookup of its own. A workspace holds at most 10,000 threads and a project 2,000 (429); a person posts at most 30 messages a minute and a project takes at most 120 (429), in at most 10,000 windows; one message notifies at most 20 people and roles. A list of threads copies only the records it keeps, with at most 200 characters of a first message. Routes `POST /api/v1/sessions?view=thread`, `PATCH /api/v1/sessions/{id}`, `POST /api/v1/sessions/{id}/messages?view=thread`, `PATCH /api/v1/sessions/{id}/participants`, `POST /api/v1/sessions/{id}/share` behind `runs:write`, and an `event: thread` notice on `/api/v1/events`
  - Built and tested under the race detector, kept with `-state=postgres`. A private thread is read by its participants alone (see Read confinement). In the console a thread people have posted in opens as a room (`/conversations/{id}`, `?message=` to open at one): people's messages by name, agents' answers by AgentMark, where it is shared, an `@` typeahead over the agents available in the project (under `*`, never one that lives in another project), people and expert topics, each kind keeping places in its list of eight and the person writing left out; in the console, one chat bar with no Private (a session's says who answers its untagged messages, below), `/` offering skills as commands and `@kind:` a mention kind's items, and a private conversation's header offering Share (a dialog at `/conversations/{id}/share`: project while no agent has run, channel, people to add; `POST /api/v1/sessions/{id}/share`, a 409 said in words); a thread started in Slack, and each message posted there, says so. A question a run waits on is offered only to the people it is for: a thread's turn says to each reader whether it is theirs (`ask`, checked as answering would check them) and whom it is for otherwise (the person the run acts for by handle, the experts on a topic, the owners of a project, named only to a reader who may see it, the people its agent's rules name), which the room and the conversation say in place of a way to answer (`TestAThreadSaysWhomAQuestionIsForAndOffersItOnlyToThem`). A reply to a question in words is posted in the thread as the person's message and recorded as its answer; a refusal is said under the question and the words typed stay in its box. A settled question sits between the step that asked it and the answer, and a typed answer reads as one. The question's inbox message says whom the agent asked ("asks the billing experts") and ends a long question with an ellipsis, and what a message is about names its conversation by the thread's title, for a reader who may read it, never by an id. A run waiting on a person is shown still. A room offers no Regenerate. A failed answer is one callout (`TurnCallout` in `packages/web`, `FailureCard.tsx` in the console): what failed in plain words from the run's real error, its tries, when, and its alert's state, each try behind Show Details, Retry to whom the inbox offers it (`POST /api/v1/runs/{id}/retry`, which answers the same message again and settles the inbox's message and the alert), and ⋯ with Report Issue, Copy Details, Open Run and Mark Alert Done; anyone else is told who may retry. A retry that fails again grows the same callout, and one that works leaves one quiet line (`retryChains`). Report Issue files the failed run as a bug in its project's action items (`POST /api/v1/runs/{id}/report`, kept on the run's record, `TestAFailedTurnIsReportedOnceAsABugInItsProjectsActionItems`). Tested as DOM interactions (`room.dom.test.tsx`, an agent homed elsewhere under `*` included) and the typeahead's rules (`tags.test.ts`). A mapped person's Slack messages are posted as theirs (see Slack and GitHub coworking); anyone else's are still filed as runs
- Who answers a session's untagged messages, and handing a session off (`pkg/threads` `WhoAnswersOf`, `Decide`'s rules `named` and `open`, `Store.SetWhoAnswers` and `Store.HandOff`; `internal/platform/who_answers.go`; `PUT /api/v1/sessions/{id}/who-answers` and `POST /api/v1/sessions/{id}/handoff`, each behind `runs:write`): a session answers its untagged messages by its agent, by the agents (each the router asks that takes it; without a router, search picks and the poster is told; with no match, the session's agent), or only when an agent is named. Unchosen, every session answers by its agent, and people joining or a share change nothing. Only a person chooses, `decide` takes the session's starter or a project owner, each change is a transcript line, and a message nothing answered because it named no agent says so. GitHub sessions are unaffected, and a thread that is no session refuses it. On Slack, mentioning the app names the session's agent, so only when named leaves only a heard reply unanswered and asks no agent about it. A root session is handed to another agent from then on by whoever started it or an owner of its project, never a child session; the transcript records it, past turns keep their agent, and every agent answering a session once handed off is sent the room. `threads.Decide` stays the one place deciding.
  - Built and tested under the race detector (`TestTheFirstRuleThatAppliesDecides`, `TestASessionIsHandedOffOnlyByHandOffAndTheTranscriptSaysSo`, `TestWhoAnswersIsSetOnItsOwnAndDefaultsByTheRoom`, `TestWhoAnswersASessionsUntaggedMessages`, `TestASessionWithTwoPeopleAnswersOnlyWhenNamed`, `TestAgentsDecideBySearchWithoutARouter`, `TestASessionIsHandedToAnotherAgent`, the contract). The console shows it as quiet text under a session's composer, with a one-message Post Only and the handoff in the same menu, and the handoff as one line in the transcript (`WhoAnswers.tsx`, `who-answers.dom.test.tsx`, DES-093). Not built: changing it from Slack itself (it is changed from the session in the console), and a default router, which another change wires (`platform.Config.Router`).
- Experts on projects: a person or `role:<name>` with up to 8 topics, at most 50 a project, found along the chain nearest first. `GET`, `PUT /api/v1/projects/{name}/experts`. Tagging `@sme:<topic>` notifies them; a question an agent asks with `asked_of: sme:<topic>` (or `sme`) is addressed to them, narrowed to the spec's `answerers` when it names any, and an answer posted in the thread resumes the run. A question in a run that uses the credentials of the person it acts for goes to that person alone, even when it asks the experts, and an expert's answer to it is refused (`TestAnExpertDoesNotAnswerWhatARunAsksWithAnotherPersonsCredential`). Every turn in a project is told which topics have experts. The Platform document's `experts`, on the workspace and on each project, are the file's when set
  - Built and tested. A question with no expert on the chain goes to the owners of the nearest project on the run's chain that names any by its own entries who own the run's project now (an entry for everyone names none, and one a members-only project above makes inert is passed over, `TestAQuestionForExpertsSkipsOwnersWhoCannotReadTheRun`); an owner is judged with the roles they held when last seen, so one let in above by a policy role counts (`TestAQuestionForExpertsReachesAnOwnerLetInByARole`); in a private thread it stays with whoever may answer there (`TestAQuestionForExpertsInAPrivateThreadStaysWithItsParticipants`), though a question to the experts there still goes to experts who do not take part; narrowed to the spec's `answerers` as experts are, and its message says "asks the project's owners"; a thread tells anyone else it is for `owners`, naming the project (`owners_of`) only to a reader who may see it, and the room says "for the owners of Field engineering" or, unnamed, "for the owners who answer for this project" (`room.dom.test.tsx`); only when no project on the chain names an owner does it go to the `answerers`, or anyone (`TestAQuestionForExpertsWithNoExpertGoesToTheNearestOwners`)
- Mentions in the inbox: kind and part `mention`, raised once for each person a message tags (and once for the experts a role names), read with `runs:read` and listed with `GET /api/v1/inbox?kind=mention`; Reply posts a message in the thread as the reader, which the default does not answer (one that tags anyone takes a member of the thread's project, since its tags start agents and tell people as any message's do), Done (`done`, the API's) sets it aside, both with `runs:write`
  - Built and tested, the reads and both actions against the contract. The adapter lays a mention out with its own template (Mention) as a message to reply to, the same in the console and in Slack (`parity.test.tsx`); Done is the header's Dismiss
- Prompt landing, tasks and areas navigation, configuration overview and routing settings
  - Built. Tasks use existing threads and areas use projects; conversation and execution history remain available
- Structured helper calls: ordered messages and references, text/summary/JSON Schema return contracts, frozen inputs, validated outputs and one answering agent
  - Built and tested, on orchestration v0.20.0
- The dynamic router (`pkg/join`), which replaced `@auto` and `pkg/pick`: a message that names no agent where the default it inherits is `*` ("everyone decides") searches the agents available there, at most 64, and asks the best 3 matches one low-effort question at once, "should I be involved?", and each that says yes, at most 5, answers in the same thread, each reply posted and streamed on its own (in Slack, the same Slack thread). With none, a console message goes to the best match search found, then the workspace's named default, then the first agent available; a reply a Slack thread listens to is kept and nobody answers. A named default still answers alone. An agent whose spec says `tagged_only: true` runs only when named and is never asked. The workspace chooses the model that asks in its settings, `router: {enabled, provider, model}` (`internal/platform/router.go`, `workspace.router` in a Platform file, Settings, Workspace, Routing in the console), off by default (and then no agent joins and every follow-up queues), on a provider the deployment declares or the workspace set up and left on, whose key is that provider's credential reference or kept value, never in the settings; it changes through `PUT /api/v1/settings/router` (`clients:write`), and a settings write keeps it. A listened Slack reply asks the thread's own agents (at most 5) or, with none, the best 3 matches, and only once its poster may post; `POST /api/v1/routing-previews` asks only for a caller with `runs:write`. Each question is one call with no tools, low effort where the model takes it, at most 256 output tokens where the provider takes a cap and 8 seconds, counted in the usage ledger as a model call toward the workspace, the project and the agent asked about, and none is asked where a spend or token limit is reached. A program built on Humagen can pass its own asker as `platform.Config.Router`, which comes first. An asker error or an unreadable answer is no. A joined run's `picked` says "Joined on its own: <reason>". `GET /api/v1/join?q=&project=` (`agents:read`) previews each agent's answer, `{decisions: [{agent, join, reason}]}`, leaving out agents the caller may not read. `POST /api/v1/runs` with `agent: "*"` returns the first joined run and starts the others in the same conversation, 409 when none takes it. A client's default may be `*`, and `stamp` asks only the agents the client may route to, where the run is filed. `auto` stays reserved, never an agent's or a person's name; `@auto` tags nobody, and a default stored or written as `auto` reads as `*` (a Platform file gets a load note)
  - Built, tested in `pkg/join` with the model-free `join.Words` asker (`TestEveryAgentIsAskedAndEachYesJoins`, `TestFailingOrMissingAskerJoinsNobody`) and a stub model (`TestModelBoundsAndMetersEachQuestion`, `TestModelGivesUpAtItsTimeout`, `TestModelCleansTheReasonAndBoundsTheAnswer`), the workspace's router end to end on a stub provider (`TestTheWorkspaceRouterAsksAndAYesJoins`, `TestTheRouterAsksNothingAtALimit`, `TestTheRouterAnswersAListenedReply`, `TestTheRouterSettingFailsClosed`, `TestTheWorkspaceRouterClassifiesAFollowup`, `TestTheRouterKeepsAskingAtARunLimit`, `TestARefusedListenedReplyAsksNothing`, `TestAListenedReplyAsksOnlyTheBestFewAgents`; `TestTheRoutingPreviewAsksOnlyForSomeoneWhoMayStartRuns`, `TestTheRouterHasARouteOfItsOwn` in `internal/httpapi`), the platform (`TestOnlyAgentsAvailableWhereAMessageIsPostedAreAskedToJoin`, `TestEveryAgentThatJoinsAnswersAndNoTakersStartsNothing`, `TestATaggedOnlyAgentIsNeverAskedToJoin`, `TestJoiningThroughAClientAsksOnlyItsAgents`, `TestAutoTagsNobody`) and the contract. Not yet tried against a live model
- Projects: a tree under the workspace, which is the root. Conversations filed together, shared memory and instructions sent to every agent in the project and below it, schedules whose runs are filed there
  - Built as a tree with kinds, in its own store: `pkg/projects`, kept with `-state=postgres`. Kinds company, team and account with their rules, and the workspace's own kinds over team or account; a name is the identity, unique ignoring case and never changed; a project moves under another parent under one lock, with no cycle and its height counted, and is archived rather than deleted when it should stay; at most 500 projects, paged, 4 levels, 100 children and 10 company projects. A change and its history entry are one write, and a deleted name leaves a tombstone only `projects:govern` reuses: at most 1,000, one forgotten only when no conversation or file is filed under its name, and a delete refused (429) when none can be. Delete is refused while sub-projects, schedules, alert rules or limits point at a project. The projects a workspace kept in its settings move there at start, once, with every name a schedule, an alert rule or a limit still points at, repaired if a start stops between the two writes. The Platform document declares projects (title, kind, parent, account, instructions, members), `workspace.instructions`, `workspace.members` and `workspace.project_kinds`: `humagenctl config check` refuses a broken tree with the entry's path, and each start merges the file in, parents first. A field the file sets is the file's (409 in the API), a project made in the console survives a start, and one that leaves the file stays, unmanaged. Tested on memory and Postgres, with 40 racers on one name, and across a restart on Postgres
- Project API: `/api/v1/projects` pages the tree in order (`parent=`, `within=`, `q=`, `kind=`, `limit`, `before`), each view with the caller's `access` and `actions` and `mine` on the projects that name them; creates, reads a project with its ancestors, sub-projects and the limits that hold it, replaces its title, description, account, instructions, kind, archiving and who may announce by version, moves it (`/move`), deletes, and pages its history; `/members`, `/limits` and `/memory`. `~` is the workspace. Behind `projects:read` and `projects:write`, then the caller's role on the project, with `projects:govern` for the workspace, company projects, their notes and a deleted name. `Settings.projects` left the wire
  - Built, tested: every route's permission, shapes and documented statuses in the contract tests, another workspace's projects not found, an empty workspace listing `[]`, filing a schedule, an alert rule or a limit racing a delete of its project, where exactly one wins, and the role tests below
- Layered context: a turn is sent its project chain's instructions, the workspace's first, then the project's notes, its ancestors' notes nearest first, the agent's own notes, and the conversation. The first line says which instruction wins
  - Built in one function, for conversations and for scheduled and run-now runs filed in a project, and pinned in the run's tag so every attempt is sent the same text. Instructions share 8,000 characters and ancestors' notes 6,000; what is cut is named in the text. The workspace's own notes are kept under the memory owner `project:`, which no agent's name can be, and the agent memory routes answer 404 for any project's owner. Tested in order and within budget, and that an agent named workspace never reads or writes the workspace's notes
- Console for the project tree: Projects as a tree grouped by kind (Company-wide, headed by the workspace, then Teams, then Accounts, then the workspace's own kinds by their titles), searched by name, title, description or customer (`?q=`, `?kind=`, a workspace kind included). A project page at `/projects/{name}`, `~` for the workspace, with a breadcrumb and back to its parent, opens on its Inbox tab. Overview: its tasks paged on the server (`project=`, or `within=` with its sub-projects), Sub-projects and New Sub-project, shared memory and schedules. Context: its instructions, and read only what each project above sends, the workspace's first. Agents, People (members, and owners from above), Limits (its limit with every limit above it in words, "Field's limit also applies here", and the owner's limit form) and History tabs. Move Project, Archive and Mute in the page's actions, each offered only where the server says the caller may. New Project takes a title, a name marked as fixed, a kind and a parent, and offers a workspace's own kinds where they may sit by the kind they behave as; company-wide is offered only with `projects:govern`, and the workspace and company-wide projects are changed only with it. Settings' projects editor is gone, replaced by links to Projects and the workspace
  - Built. Checked in a browser at desktop width and at 390px, where the tree indents at most one 16px level and deeper rows print their path, with no sideways scroll, before the Inbox, People, Limits and History tabs came; those are not yet looked at in a browser. Tested: every address round trips, the tree's layout at 390px with a workspace kind, the kind rules through `like`, what an update and a move send, and the Inbox, People and Limits tabs against a stubbed API. Archive, Mute, the History tab and the owner's limit form have no console tests
- Composer project selection and creation
  - Built. Select project, explicit Projectless choice, the project tree with each project's kind, customer and path ("Account · in Field › Globex"), searched by name, title, description or customer, and inline creation of a top-level team, offered with `projects:write`, that selects the project and preserves the draft. Console terminology uses Projects throughout. See [UI review](../reference/ui-review.md)
- Project icons and collapsed navigation
  - Built. Shared Humagen folder icons across project surfaces. Collapsed, the sidebar is a rail of icons, Projects among them, each with a hover and keyboard label; there is no flyout of projects. Compose, history and sidebar direction use distinct symbols
- Configurable console titles and labels
  - Not built. Follow-up: allow workspace configuration to override display titles and labels while keeping project identifiers stable
- Workspace settings, `pkg/prefs`: per-person theme, accent and profile picture, and the projects a person mutes
  - Built. Kept with `-state=postgres`, the picture included. `muted` holds at most 100 projects the person can see, never the workspace
- Run context (RFC 0004, change 5): setting kinds (`pkg/settings`), the person store (`pkg/personctx`, `GET`/`PUT /api/v1/me/context`) and the context pinned at admission (`pkg/runctx`)
  - Built. `workspace.run` and a project's `run` set ceilings (`tools`, `models`, `call_depth`, `tool_servers`, `egress`) and preferences (`model`, `compaction_tokens`); a person adds their own level. Resolved once at admission with who the run acts for, pinned to its trigger with a digest, inherited and only narrowed by called runs. Turns apply the preferred model, the model and tool ceilings and the history budget; calls apply the depth ceiling and only reach agents the requester may read. Not yet: person tool servers are pinned but not connected (they wait for the sandbox, changes 2 and 4), the memory volume is an id only, the requester's permissions come from project membership and the workspace policy, not sign-in claims. A runtime passed with `humagen.WithRuntime` is handed the budget as `turn.Input.Compaction`. In the console, You > Connections lists, adds and removes a person's tool servers (`apps/console/src/ToolServers.tsx`), and says they are not connected yet; the other settings have no screen
- Branding (`internal/branding`, `branding` in the spec)
  - Built. The System document brands the deployment: the tab title, page metadata, manifest and icons are written into the console as it is served, and its palette and fonts as a stylesheet. A Platform document brands its workspace over that, read through `GET /api/v1/branding`, its logo and stylesheet beside it. A person's `workspace` accent, the default, is the branded one. The welcome announcement, the empty conversation's suggestions, notification emails and the console's own text by key (`branding.copy`, checked against keys generated from `copy.ts`) come from it too, and so does the Terms link beside the composer's AI notice (`branding.terms_url`; without one the notice has no link). The Slack manifest takes its description, color and command copy from `surfaces.slack`. Files are read and checked at start. Tested in `pkg/spec`, `internal/branding`, `internal/httpapi`, `internal/app` and `apps/console`; not yet checked in a browser, but for the AI notice and its Terms link, which were, on Home and in a session, in both themes, at 1280 and 390 wide
- Development workflow under Tilt (`deploy/tilt/dev`, `dev.Tiltfile`, `make tilt`): a Tilt extension, `humagen_dev`, that a project built on humagen loads with its own command and spec. It builds the binary, checks the spec and lists unset credentials (`doctor`), runs Postgres in Docker on a kept volume, `humagenctl serve` restarted on a new binary or a changed spec and ready on `/healthz`, and the Vite console with hot reload that never restarts the API. Tilt is the only supervisor; `run.sh` refuses a held port and execs
  - Built. The Tiltfiles were run with Tilt stubbed out, and the commands they produce were run: the build, `doctor` on good, unset-key and failing specs, the API and console through `run.sh` with the proxy answering, a held port refused, `SIGTERM` leaving both ports free. `tilt up` and the Docker database have not been run here (docs/guides/develop.md#what-has-been-checked)
- Local Kubernetes with kind (`make kind`, `deploy/kind/values.yaml`)
  - Built, not run here. `make kind` builds the image, loads it into a kind cluster, installs the chart with `deploy/kind/values.yaml` and forwards port 8080. The chart's `development.loopback` puts the listener on the pod's loopback for `kubectl port-forward`, lets dev and mock sign-in through only then, runs the probes inside the pod and refuses an Ingress. `make chart-check` renders those values and the refusals; `make kind` itself has not been run here (no Docker daemon). It replaces the earlier root `Tiltfile`.
- Agents in projects: `agents {enable, allow, default}` on every project, and a home for an agent that lives in one (`pkg/projects`). Available in a project is what its chain offers (an enable list; `*`, every agent with no home; the agents living there) and every allow list on the chain permits. One check, at admission: a run whose agent is not available where it is filed is refused, 403 `globex-helper is not available in Initech`, for every origin (API turns, schedules and run-now, called runs where their root is filed, client tags). Housekeeping is exempt. An eval's cases are filed where the agent lives, so the home's limits count them and the runs they call are checked there. A scheduled run refused this way raises one alert while it stays open. Writing a schedule, a default or an enable list answers the same sooner. `GET`, `PUT /api/v1/projects/{name}/agents`; `PUT /api/v1/agents/{name}/home`, 409 while a default, a list, a schedule or alert rule elsewhere or a client would lose the agent; `GET /api/v1/agents` gains `homes` and `enabled_in`. In the Platform document as `workspace.agents`, `projects[].agents` and `agents[].project`, checked by rule 6
  - Built, tested: the store on memory and Postgres (restart, a faulty write, 40 racers on one home, tenant isolation), admission and homes in the platform, an eval held by its home's limits, the routes in the contract test, the file's lists and homes at start. Call policies are not counted as losing a homed agent: they name callers, not places. A schedule written in the instant before its agent is homed elsewhere is not caught by the home's check, and is refused at each occurrence instead. In the console, a project's Agents tab (`/projects/{name}/agents`) shows what is available there and where each comes from ("from Acme", "Lives here"), the default with what it inherits, the enable and allow lists, and Lives Here, which says how many places would lose an agent; on the workspace the default is the Workspace Default, which replaced the baseline switch on the agent page. An agent's Access tab says where it lives and where it is enabled, and moves it. Tested in happy-dom and static renders, and looked at in headless Chromium at 1280 and 390 pixels wide against `make dev`
- Defaults along the chain: a message a client posts from Slack or GitHub that tags no agent goes to the default its place inherits (in the console an untagged message starts nothing; an agent runs there only when tagged), the project's, each ancestor's nearest first, then the workspace's (the root's `default`, the Workspace Default). With none set nothing runs: `POST /api/v1/runs` answers 409 "tag an agent". A default that has stopped being available is refused, not passed over. The workspace baseline is gone: at the upgrade each workspace's root enables every platform agent and takes the old baseline as its default, or `*` with none, then the settings are written without it; a stop between the two writes is repaired at the next start. A workspace never written reads the same. Setting the workspace default needs `projects:govern`
  - Built, tested with the migration on memory and Postgres, including a stop between its writes. With shared threads, the thread's default, the acting client's and the channel's are nearer than the project's (see the Conversations row); a message from a client outside a bound channel is answered by the client's default and then its home channel's chain (see Slack and GitHub coworking in projects)
- Primary IAP and OIDC sign-in creates a private person ID before role assignment. A roleless account stays outside the public directory. Disabling a person in the shared store blocks later sign-ins and personal credential resolution across processes.
- `pkg/people` and the Directory's people: each person's name, handle, roles and where they were seen. Recorded when a person who holds any permission makes a request (a sign-in; nothing is written while nothing changed, for an hour), when a client maps a Slack person, and from the policy's grants to a subject at start, in the workspace `-tenant` names; with tenants from a claim (`-tenant-claim`, and always under `-auth=mock`) a grant names no tenant, so it records nobody. A handle is unique across people and agents, `auto` and `sme` are reserved (`@auto` tags nobody), an agent cannot take a person's handle (409 "a person goes by @dana"), and no email is asked for or shown: a subject that holds an address, as a Tailscale login does, is kept as the key it is, left out of `GET /api/v1/people` (except for a reader with `agents:write` or `alerts:write`, who names people by subject in approvers, answerers and an alert rule's notify), and subjects are never searched. `GET /api/v1/people` (`people:read`, which every built-in role holds through `read on *`) pages it with the person's own picture, served by `GET /api/v1/people/{handle}/photo` and never fetched from elsewhere. Every other route that names a person by subject keeps the subject, as the key it is, and sends what they are called beside it, the name they chose for themselves, else the one they signed in with, else their handle, never a subject that holds an address (`platform.Names`, as the Directory names them): an inbox message's sender (`from.display`) and whoever decided a part (`outcome.by_name`), a project's members and the owners from above (`name`), its record of changes, notes, limits and their changes, schedules, alert rules and acknowledgements, call policies, agent revisions (`*_name`), and who answered a question on the run's events (`answer.by_name` on `lifecycle.resumed`, handed out by `GET /api/v1/runs/{id}/events` and `/api/v1/events`; the journal keeps the subject). A thread's message is called what its poster is called now. The words the platform writes about a person (a proposed note's subject line, a stop's cause, a refusal naming whose credentials a run uses, who did what in a recap's `project_changes`) use the name too
  - Built, tested: the store on memory and Postgres (restart, a faulty write, 40 racers on one subject, the 5,000 cap, tenant isolation), sign-in, a subject that is an address, grants under a tenant claim, the contract. Machines are not people. Each person lists their own projects (`projects`, in tree order: a member or an owner through an entry naming their subject or a role they held when last seen, or as an owner above; never one reached only through everyone, and not the workspace), only those the reader may see and none without `projects:read`, at most 20 with `projects_more` counting the rest the reader may see (`TestTheDirectoryListsAPersonsProjectsTheReaderMaySee`, `TestADirectoryPersonsProjectsAreBounded`). The console's Directory does not show them yet. The console's Directory (`/directory`, `/directory/agents`, `/directory/projects`, in the sidebar) lists people by name and handle with their own picture and roles, agents by color with where each lives and is enabled, and the tree with what each project holds and the agents living in it; each tab only for those who may read it. Tested in happy-dom, and looked at in headless Chromium against `make dev`. Every page that names a person shows the name the platform sends, and a project above by its title ("Owner from Field engineering"); tested in Go against an address subject (`names_test.go`), in the adapter, and as DOM interactions (`roles.dom.test.tsx`)
- Memory approval: what the memory agent writes waits for a person, following the Humagen SDK's memory policy
  - Built. With `memory_auto_approve` on, an agent's notes are kept as they come; project and workspace notes always wait for explicit human review, even when the proposing turn belongs to an owner
- `pkg/policy`: versioned limits per workspace, project, agent and client on runs, concurrency, spend, tokens and lease; a narrower scope can only tighten. A project's limit holds everything below it: a run falls under its project's policy and every ancestor's, and the strictest refuses
  - Built. Kept with `-state=postgres`, history included. Two pure functions, `Decide` at admission and `Exceeded` mid-run, so a refusal or a stop can be replayed from the policy version it names. The ancestors a run counts toward are pinned at admission (`Run.Within`, `usage.Entry.Within`), and a called run takes its root's. A run filed in a project the tree no longer holds is refused (409), so deleting a child with no limit of its own does not let its conversations out from under its parent's; a file keeps the ancestors it was published under, so the parent's storage still counts it. Tested with 40 racers in two children against a parent's limit of 7, with spend stopped at a parent's limit to the micro-dollar, and with a deleted child's next turns and files
- `pkg/usage`: append-only ledger of admitted, refused, warned, halted and ended runs, and of spend (one entry per model call, keyed by the runtime's `accounting_id`, and one settlement per run), with counters per scope and day and `Rebuild` from its entries
  - Built. Kept with `-state=postgres`: an admission that cannot be written is refused, and every other entry is counted at once and written then or, if that fails, at the next write or flush. Admissions and spend are kept 62 days, whole days, in memory and in the database. On Postgres the counts are shared (`usage.Counters`): an admission takes its quotas (a policy's run and concurrency limits) and is counted in one transaction with its entry, on striped counters with no lock per tenant; spend is counted under the tenant's advisory lock. Tested: a call or a settlement delivered twice counts once, a call after its run settled counts only beyond the settled total, entries out of time order count in their own period, and a rebuild agrees; on Postgres, 40 racers in two ledgers on separate pools admit exactly a limit of 7, a run ended in one frees its place for the other, 60 calls delivered to both count once and a ledger rebuilt from the entries reads the same, and the counters are filled once from a ledger that predates them. Striped (RFC 0004, horizontal data, step 4): limits of 1, 3, 8, 13 and 100 against twice as many racers plus 20 over two processes admit exactly the limit, a run limit and a concurrency limit hold together while runs end through the other process, a limit lowered below what the stripes hold admits only up to it, and counts from before stripes count against a quota. With the stripe locks removed, the limit tests fail (16 of 7, 15 of 1). Admissions a second, 32 racers in one tenant, before and after: 2 processes, no limit, 343 to 398 and 3,569 to 3,611; with a limit, 298 to 329 and 1,925 to 2,116; 8 processes, no limit, 280 to 369 and 3,377 to 3,604; with a limit, 281 to 333 and 1,899 to 2,182. Part of the gain is that an admission no longer holds its ledger's lock while it talks to the database
- Admission: every run is checked under one lock before it is accepted; a refusal answers 429 or 402 with the limit, the policy version and the reset time, and raises a budget alert
  - Built, tested with 40 racers against a limit of 7, and at a spend limit reached to the micro-dollar
- Console for limits: Settings, each project page, and usage against limits in Analytics, with token limits and a lower-bound note on spend
  - Built. Not checked in a browser
- Spend and token limits: enforced at admission and mid-run, with the warning threshold and a stop through the runtime. See [Usage and spend](#usage-and-spend)
  - Built on orchestration v0.10.0's usage reports, tested with scripted priced models under the race detector. Not run against a real provider here: no model key was available. Cost is a list price from the Humagen SDK's catalog, not a provider's invoice. A call in flight when the limit is crossed finishes and is counted, so a scope can end a little over its limit
- Unpriced calls and other currencies: counted apart, never as dollars, one lower-bound alert per scope, bounded by `max_tokens`
  - Built, tested
- Asking a person to approve a run at a limit: a policy's `approve` action with `max_grant` / `max_grant_tokens`, orchestration's `runtime.Hold`, a `budget` question in the inbox, on the run and in Slack, and grants in the usage ledger. See [Approving a run at a limit](#approving-a-run-at-a-limit)
  - Built mid-run, tested with scripted priced models under the race detector (`internal/platform/budget_test.go`: grant, stop, a policy that no longer grants, a blocking limit outranking), in orchestration (`TestAHeldRun*`, `TestADeniedOrExpiredHold*`, `TestAHoldMadeMidTurn*`), and in the adapter, the console mailbox and the Slack renderer. Admission still refuses at an `approve` limit. The console's Limits form does not offer `approve` yet; the API does. Not run against a real provider here
- Limits set by a project's owner
  - Built. An owner of a project above sets a tighten-only limit on it (`PUT /api/v1/projects/{name}/limits`, `authority: owner`), refused where an admin set one and when looser than any limit over it, naming the scope that binds, both decided under the policy store's lock. An admin's limits stay `billing:write`'s, and the console's Limits tab shows the chain ("Field's limit also applies here"). A move that leaves a project holding a limit needs `billing:write`, and so does one that would hand the caller an owner's limit they could not change before (the moved project, or one below it, holds a limit set from a parent they do not own), both decided under the project store's lock, so no move escapes one. Tested in `pkg/policy` and through the routes (`TestAnOwnerLimitsOnlyWhatIsBelowWhatTheyOwn`, `TestAMoveNeverEscapesALimit`, `TestAMoveNeverHandsSomeoneALimitTheyCouldNotChange`)
- Direct entry after sign-in, with optional personal preferences
  - Built. Everyone opens the console directly, including first admins. Profile and Appearance settings hold optional preferences
- Recents: conversations paged by an opaque keyset cursor, 200 a page
  - Built
- Read confinement: members-only projects and private threads, one predicate on every read path
  - Built. One rule, `platform.Seer` over `seesPlace`: a role of at least viewer in the project, and in a private thread taking part, or `projects:govern`. Every read path asks it and answers 404 "not found" for what it hides, exactly as for what does not exist: runs, their events, manifest and trace, threads and their pages, the journal, analytics, alerts and rules, published files and downloads, storage, schedules and the runs each lists as recent (found by its name, so a schedule moved out of a project, or a name used again, shows only those the reader may read), the inbox and its counts, memory, limits, usage and notices, eval suites, and the agents that live in a project. A record that names agents names only those the reader may read: a client's default, list, bots and auto-labels (all but to the machine that hosts it), a project's `enable`, `allow` and `default` and its history, the workspace's title and memory agents, an agent's spec (the agents it may call and the approvals of those calls, hashed as shown) and its call policy's `allow` and `trusted`, a run manifest's definition, a channel's default and its history, and a thread's default, the agents added to it by name who never answered there, and the tags in its turns that started nothing (a tag of such an agent reads as one of nobody), all but to the machine that hosts its surface, leave out one that lives in a project the reader may not read, as if it were not there, and so does what the builder reads of a spec; a spec whose every approval is left out leaves out who may approve too. A run names the agent that ran it, which was available where it ran, even one moved since, and so does what is built only from runs the reader may read: a conversation's agents, the agents that joined a thread by answering there, a tag that started a run, analytics and the analyst's summaries by agent and their slowest runs, a recap's rows of what was done, and a filter of runs by agent, so one page never hides a name another shows. Such a title or memory agent is asked only about the turns there and below, so its runs reach only who may read it. A model policy such an agent runs on is not removed, and the refusal does not name it. A change to any of them keeps what the writer was not shown (in a project's lists, the `allow` names, which let nothing run there while their agents live where they do, since its owners read every project below it; an enable entry or a default never names such an agent; in a spec, the agents it may call, their approvals and, when the writer was shown none of those, who may approve; in a call policy, the callers while its mode still lists them; in a channel or a thread, its default when none is written; in a thread, a participant, whose removal is that of one not there). What the writer was not shown counts toward no limit they are told of (a call policy's 100 callers, past which a list holds only names already stored, and the 50 participants a change that adds to a thread leaves, of at most 100; a spec's kept approvals keep who may approve them, which a writer shown no approvals who adds one reads back), and a spec's is kept against the revision the write expects, a call policy's, a channel's and a thread's under their store's lock, so an entry another writer adds meanwhile is kept too; a client's and the settings' are kept against what was read when the write began, and naming such an agent, in any spelling of its name, answers in the words for one that does not exist, there and wherever else a request names an agent: the agent a run, a call from a run or a schedule asks, a thread's tags, default and participants, a channel's default, a limit's scope, an alert rule's agent and an eval's subject. A thread's, a client's or a channel's default the person a read, a turn or a message is for may not read is passed over for them, as if it were not set: who answers is the next default along, so what they read and what their messages do never tell it from none, and no agent they may not read is asked to join for them. Moving an agent into a project is refused while a channel's default would lose it, as for a project's or a client's; a thread's is kept and left out instead. A refusal that an agent is not available says where it lives only when everyone in the workspace reads that project, and the call tool offers a run only the agents available where its calls are filed (`TestAClientNamesOnlyTheAgentsTheCallerMayRead`, `TestAProjectsListsNameOnlyTheAgentsTheCallerMayRead`, `TestTheSettingsNameOnlyTheAgentsTheCallerMayRead`, `TestAThreadNamesOnlyTheAgentsItsPosterMayRead`, `TestASpecAndItsCallPolicyNameOnlyTheAgentsTheCallerMayRead`, `TestAThreadShowsOnlyTheAgentsItsReaderMayRead`, `TestATurnNamesNoDefaultItsPersonMayNotRead`, `TestARefusalNamesWhereAnAgentLivesOnlyWhereEveryoneReadsIt`, `TestTheCallToolOffersOnlyAgentsAvailableWhereTheRunIs`, `TestTheAnalystNamesWhoRanAndTheBuilderOnlyAgentsEveryoneTheyReachMayRead`, `TestAChannelNamesNoDefaultItsReaderMayNotRead`, `TestASpecWhoseEveryApprovalIsHiddenNamesNoApprovers`, `TestWhatAWriterIsNotShownCountsTowardNoLimit`, `TestPutKeepingKeepsWhatIsStoredWhenItWrites`, `TestABusyThreadsParticipantsStillChange`). The event stream drops a hidden run's events and a hidden thread's or message's notice, and a project's counts in the directory leave out the sub-projects, the private threads and the conversations of housekeeping runs serving a turn the reader is not shown. They are decided as of one moment, so a conversation opened while they are read is counted from the next read and never for a reader who may not read it (`TestAProjectsCountsLeaveOutWhatTheCallerMayNotRead`, `TestCountsNeverTellOfAConversationOpenedWhileTheyAreRead`, `TestProjectCountsAreReadAsOfAMark`). A person a surface reads, posts or answers for is held to where they may read, never where the surface's machine may: the machine reads every thread on its surface wherever it is filed, but a mapped person who may not read a run finds nothing to answer in it, and nothing is recorded (`TestAMappedPersonAnswersOnlyWhatTheyMayRead`). Members-only projects are accepted, and account projects are members only from creation; a private thread is read by its participants, tagging a person invites them, and nothing said there is proposed as a note or titled where others read it. What a deleted project held is read by whom it was read by when it was deleted: its tombstone keeps its parent and members. A recap reads only what everyone it reaches may read, and names as configuration only the agents they may all read; its rows of what was done name the agent that ran, as the runs do (`TestARecapNamesOnlyTheAgentsEveryoneItReachesMayRead`). The sweep reads every GET in the contract and the event stream as another workspace and as a non-member of a members-only project in the same workspace, checking that a hidden object answers as a missing one and that no list, filter or event carries it (`TestAnOutsiderReadsNothingHidden`, `TestAnOutsiderStreamCarriesNothingHidden`). The hidden project's channel is bound to a Slack client the non-member may read, so a client's bindings are swept too and leave the hidden one out, and so is that client with its home in the hidden project and the hidden agent as its default, in its list and behind a bot, beside a project the non-member reads whose allow list names the hidden agent and one of whose channels the platform file gave the hidden agent as its default, an agent they read whose spec may call it and whose call policy admits and trusts it, read with a run of that agent and its manifest, a conversation in the workspace whose default and participant came to live in the hidden project, and the workspace's title agent set to it, which titles a conversation in the hidden project and is not asked about one in a project the non-member reads, and a schedule that ran in the hidden project and was moved to the workspace is swept with its recent runs. It also sends every other operation that names an object against a hidden one, and bodies naming the hidden project or following its run, or naming the hidden agent, as it is spelled and in capitals, in a client, a project's lists, the settings, a run, a schedule, a channel's default, a limit, an alert rule, an eval, a spec's spawn list or approvals, a call policy's lists or a call from a run, checking each answers as for one that does not exist and changes nothing, and that saving the client, the settings, the open agent's spec and its call policy as the non-member reads them keeps the hidden agent (`TestAnOutsiderChangesNothingHidden`). A second sweep hides only a private thread in a project the reader is a member of, with its run, a file it published, the alert a rule raised for the run and that alert's inbox message, and reads, writes and streams as that member while a participant posts there (`TestAPrivateThreadIsItsParticipantsAlone`). With `TestSeesNeedsARoleAndInAPrivateThreadToTakePart`, `TestAPrivateThreadsHousekeepingStaysInIt`, `TestTaggingAPersonInAPrivateThreadInvitesThem` and `TestADeletedProjectIsReadByWhoReadItThen`. The console says "Private" in a thread's meta and its row, offers Private in a channel's composer, says on New Project that accounts are members only, and asks an account's owners whether to make one everyone sees members only, except under a project everyone owns, where it says to name owners above first; nothing is closed for them
- Versioned skills, private memory, personal settings and native console notifications
  - Implemented backend and standalone console workflows: immutable drafts, real forced-approval test runs, tested publication and scoped promotion; exact-owner personal memory with explicit shared-project opt-in; durable native delivery with hourly digests, quiet hours and projection-only dismissal. Agent defaults durably bind up to four exact published skill revisions to the current agent spec revision; home moves cannot widen their scope. Exact-revision Used By lists real readable agent bindings separately from tests; stale bindings surface a review-required readiness state and link to Context. `humagenctl import skills` drafts a folder that changed since it was imported as a new unpublished revision and leaves the published one, reports a skill edited in the library since as a conflict unless `--force`, and loses cleanly to a concurrent import; a revision records `via: import` and answers carry `package_hash` (`TestImportSkillsDraftsAChangedFolderAndLeavesThePublishedRevision`, `TestImportSkillsReportsAConflictWithAnEditMadeInTheLibrary`, `TestTwoSkillImportsAtOnceLeaveOneDraft`, `TestASkillRevisionSaysItWasImportedAndCarriesItsPackageHash`). An imported skill limits a run's tools only as its `SKILL.md` declares (no list: the agent's own tools; an earlier import's stored empty list is read the same way), a run reads its skills' supporting files with `skill_file_read`, confined to the pinned packages, unasked and recorded, whatever its tools, a skill test that called a tool the run did not have or had a read of the skill's own file refused does not pass, other failed calls are warnings, and the verdict is recorded when the test ends and fails closed once unrecorded events are gone (`test_results`); an import refuses a tool list and a `SKILL.md` past 128 tools (`TestAnImportedSkillsSupportingFileReachesTheAnswer`, `TestAnImportedSkillLimitsToolsOnlyAsItsFolderDeclares`, `TestSkillFileReadReachesOnlyThePinnedPackages`, `TestTheTurnTextAndTheTurnsToolsAgree`, `TestASkillTestFailsOnAMissingToolOrARefusedReadAndWarnsOtherwise`, `TestASkillTestVerdictOutlastsItsEvents`, `TestAnImportTakesNoToolList`, `TestImportSkillsNamesAnAllowedToolsPastTheBound`, scripted model on memory and Postgres; not yet checked in a live run). Imports since v0.138.1 change what they limit ([upgrade notes](../guides/deploy.md#upgrading-what-an-imported-skill-limits)). The import's tests run against a server that holds the real skill store in memory; the store's conditional draft runs on memory and Postgres in the store suite (`TestImportDraftsARevisionMarkedAsImported`), and no import was run against a Postgres server. Canonical Library routes preserve resource scope in copied links and reloads; You routes alias Settings. The retained legacy notification components remain for compatibility. The current console routes `/inbox` and `/notifications` to Alerts, uses one open Urgent/Normal count, and keeps delivery preferences by priority separate; DOM and route tests cover canonical behavior; earlier phone/desktop captures do not certify the new session console. Memory corrections retain provenance; scope/search/kind/expiry controls and explicit reviewed project promotion are implemented. Audit date/actor/domain filters, resource links, expanded snapshots and CSV export are implemented.
- Skills loaded as subagents (`use_skill`, `skills.loadable`)
  - Built: an agent whose spec lists `skills.loadable` (names, or `*`; none by default) loads a published workspace or project skill of its run's chain mid-run. The list grants `use_skill`: each turn of such an agent is offered it on the request's copy of the revision (`withUseSkill`, no stored change), before the run's tool ceiling, a pinned skill's tool limit and the action policy for calling agents, which still take it away; the console's Skills list says when one of these turns When needed off (`TestAWhenNeededSkillGrantsUseSkill`, `agent-skills.dom.test.tsx`). Loading skills does not change a turn's native tools: a turn whose models search natively keeps that search and loads no person's own skill (`loadingPerson`, `TestNativeWebSearchReplacesTheWebSearchToolOnlyWhereAllowedAndSupported`, `TestANativeSearchTurnLoadsNoPersonsOwnSkill`). The host checks the name against the caller's pinned spec, resolves the exact revision, and starts `skill-runner` (Review package) through `pkg/call`, so depth, fan-out and lease hold; only the host pins the skill on the child, which narrows its tools, and a root run's skills stay those its person named. The child's place is its caller's, so its reads of the caller's repository are its own, and its findings come back in the review report's shape with `found_by: skill-runner#<skill>`. With `*`, a run a person asked for also loads that person's own published personal skills where they alone read the conversation (`aloneWith`), and marks itself and the child private first; the chain's skill of the same name always wins and a listed name loads only from the chain; a called run acts for nobody and loads none, and no run loads another person's (`TestAPersonsOwnSkillLoadsOnlyWhereTheyAloneRead`, `TestAPersonsOwnSkillCannotShadowAWorkspaceSkill`). A run told a person's own skill or memory is left out of memory, replay, evals and routing as one that read private context is (`privateRun`, `TestARunToldAPersonalSkillIsNotFiledForRouting`). Nothing else starts `skill-runner`. code-reviewer has `use_skill` and loads nothing until a workspace lists skills for it (`TestALoadedSkillRunsAsSkillRunnerWithThatSkillAlone`, `TestOnlyALoadableSkillThePersonMayReadLoads`, `TestALoadIsHeldToTheCallLimitsAndIsTheOnlyWayToSkillRunner`, `TestALoadedSkillReadsItsCallersRepositoryAsItsOwn`, scripted model on memory; not yet checked in a live run). A workspace that installed the Review package before this release installs it again to add `skill-runner`; the console picks the list from the workspace's and the agent's project libraries under Skills and Knowledge in the agent's settings, saved with its next revision (`apps/console/src/AgentReviewSettings.tsx`, `agent-review-settings.dom.test.tsx`)
- `get_context` in a console session: the conversation's own recent turns
  - Built: a session started in the console came from no other place, so `get_context` answers with its newest turns (at most 40, each clipped to 2,000 characters and 12,000 in all, oldest dropped first) as the person the run acts for reads them (`Seer.Turns`, `ShowTurns`), one JSON object a line so a message cannot forge another turn, without the asking run; a run acting for no one (a bot, whatever user it names, or a called run), or for someone who may not read the session, reads nothing. The entry agent, which carries only its own transcript, reads what another agent said in its session this way (`internal/platform/context.go`, `TestAConsoleConversationsContextIsItsOwnRecentTurns`, `TestTheEntryAgentReadsWhatItWasNotSentWithGetContext`, `TestAConsoleTurnCannotForgeAnother`, `TestABotsRunReadsNothingOfAConsoleSession`, scripted model on memory; not yet checked in a live run)
- Skill suggestions from a message's words (`suggest_skills`, a person's opt-in)
  - Built: for a person who turned it on in their Settings, Profile (off by default), the console's chat bar asks, after a pause in typing and only then, for at most three strong matches among the published skills a draft that names none could name, found by `join.Search` (BM25 over name, description and instructions), with the draft in a POST body (`POST /api/v1/skills/suggestions`); the project chain's skills come first, and the person's own are offered only for a new conversation or one they alone read, never in place of a chain skill of the same name. Picking one writes `$<name>` ahead of the draft; nothing is applied otherwise. At the executor seam an agent whose pinned revision has `skills.loadable`, and whose turn is still offered `use_skill`, answering such a person's message that names no skill, is told the same shortlist drawn from what it may load where it runs (`loadablePinned`, so a person's own only where they alone read); nothing is pinned or loaded unless it calls `use_skill` (`internal/platform/skill_suggestions.go`, `TestSkillsAreSuggestedOnlyToAPersonWhoTurnedThemOn`, `TestAnAgentThatLoadsSkillsIsToldWhichMayFit`, `skill-suggestions.dom.test.tsx`, `chat.dom.test.tsx`, `settings.dom.test.tsx`; checked in a local console, not with a live model)
- Cross-domain change audit foundation
  - Built: bounded, credential-redacted attempts and observed outcomes, principal-derived actors, opaque public IDs that reveal no hidden-record count, memory/Postgres replay, and inbox retention. Mutations can persist an attempt before acting and leave an unknown completion pending. Upper library work adds `GET /api/v1/audit` and an Audit view with exact-owner personal confinement, retained break-glass/project history adapters and explicitly labeled current call-policy snapshots. Historical unknown rules are left absent.
- Recorded break-glass reads: a read made only through `projects:govern` (a project or thread the reader sees by no role of their own) kept in an audit record a workspace's admins can list
  - Built. The confinement rule records governance-only reads before granting access, with subject, project, thread, time and server route. Audit failure fails closed. Records use the state backend and inbox retention duration, with a 100,000-record tenant cap. Workspace admins list a bounded time window through `GET /api/v1/read-audit` and Settings.
- Private side threads: one person's own conversation with one agent, opened from a shared session
  - Built and tested under the race detector. `POST /api/v1/sessions/{id}/side` opens, for a person who reads and posts in a session, a private child session with one agent (the session's own unless another is named), seeded with the session's history so far as passive fork context, which the agent's first answer there is sent. The record carries `session.side`, and `pkg/threads` refuses on every write a side thread that is shared, has no starter, or has another person in it (`TestASideThreadStaysItsStartersAlone`). It is read only while its starter reads the session it came from; the session shows nothing of it to its other readers: no message, child, link, fork, usage (its SDK session opens at a place of its own) or notification. Tags of people, experts, roles and other agents there are refused, and Share, invitations, visibility changes and child sessions are refused (`TestASideThreadIsItsStartersAlone`, `TestASideThreadFollowsItsStartersAccessToTheSession`, `TestASideThreadIsOpenedByAPersonWhoPostsInTheSession`). Its seed carries each run as the opener is shown it now (`ShownRun`), keeps the newest turns that fit a fork's bounds and says how many it left out (`fork.cut`), and carries a turn that used private context only into the side thread of the person it acted for, telling anyone else why. Its agent's and project's memory are mounted read-only and take no proposals from it (`TestASideThreadProposesNothingToSharedMemory`). Its starter posts an answer back with `POST /api/v1/sessions/{id}/bring-back`, as their own passive message that names the agent and nothing the others cannot open. The private sweep reads every GET, sends every write and streams as a member who reads the session, while what is hidden lives in a side thread of it (`TestASideThreadIsHiddenFromTheSessionsOtherReaders`, `TestASideThreadsAnswerReachesTheSessionOnlyWhenPostedBack`). The console offers Side Thread in a shared session's menu (`/messages/{id}?side=1`), heads a side thread's seeded context with "Side thread, only you" and Open Conversation, and offers Post to Conversation on its answers (`side-thread.dom.test.tsx`)
- Per-channel membership: a channel read by its own members alone, narrower than its project
  - Built and tested under the race detector ([docs/architecture/projects.md](projects.md#per-channel-membership)). A channel's `members` (subjects and `role:<name>`, at most 100; absent inherits, `[]` closes) narrow every read the seer decides to the project's readers they name, with `projects:govern` as the recorded break-glass read. Hidden channels are left out of channel lists and project history and answer 404 like missing ones; starting, posting, Share, moves, invitations and mentions check the channel; roles are never told there; recaps, notes and titles are not fed from it; Slack bindings, client homes and channels holding surface threads are refused; the Platform document declares `members` (`docs/reference/spec.md`). The confinement sweep reads, writes and streams as a member of the project outside the channel (`TestARestrictedChannelIsItsMembersAlone`). A deleted project's tombstone keeps its restricted channels' members, and members live in their own records an older binary refuses rather than drops (docs/guides/upgrading.md). Not yet: history filtered before its page is cut, and a queued turn rechecked after its asker leaves the channel
- SDK channel membership (`humagen-sdk/orchestration/membership`)
  - Not used, by decision ([projects.md](projects.md#who-takes-part-and-the-humagen-sdks-membership)): it records which agents wake for a bus channel's events, while Humagen's participants and channel members decide who reads, hold people and roles, and are written with their thread or channel record. Revisit if the Humagen SDK ships a dispatcher and agent wake-up moves to bus subscriptions
- Project knowledge in the console: naming a project's knowledge sources, and its Context tab showing which sources ground a turn there
  - Built (#49). The Context tab has a Knowledge section: an owner who reads knowledge picks the workspace's sources the project names, at most 8, and saves them from the version read; everyone who reads knowledge sees what runs there are grounded in and which project each source comes from; a list the platform file sets turns read only once a save is refused; a reader without `knowledge:read` sees no section and the console asks for none. `DELETE /api/v1/knowledge/{name}` answers 409 while a project the caller can see names the source, naming those projects; a hidden one neither holds the delete up nor is named, and keeps a name that grounds nothing
- Project tree rows with the AgentMarks of the project's agents and a still dot for unread updates
  - Built. Project views send the caller's unread open inbox messages and announcements filed directly there, counted from the inbox's per-reader counters with the same confinement rule. Tree and sub-project rows show up to eight read-confined agents that live there and a still unread dot. Tested on memory and Postgres, and in rendered project rows
- A layer-by-layer preview of what a turn in a project is sent (instructions along the chain, the channel's purpose, the experts line, notes, knowledge)
  - Built. The Context tab previews a selected agent and channel through `GET /api/v1/projects/{name}/context`, behind `projects:read`. The agent's current system instructions are shown first; the live turn composer supplies project instructions, channel purpose, experts and notes with their budgets and omissions; knowledge names require `knowledge:read`, and skills are shown as available when named. Hidden layers are omitted. The conversation, retrieval and runtime compaction depend on the turn
- A run stopped before its attempt starts records no pinned sources or skills
  - Built. orchestration (v0.24) keeps tag meta keys that start with `envelope.PrivateMetaPrefix` out of every prompt it writes and so out of what it records, a stopped run's prompt included, while the tag, the ledger and the run's record keep them. Humagen pins its sources (`_humagen.sources`, read under the released `humagen.sources` too), the skills a message named with their instructions (`_humagen.skills`) and how selected agents started a run (`_humagen.routed`) under it (`TestARunStoppedBeforeItStartsJournalsNoPinnedKeys` reads the ledger's record of a stopped, queued run). The other `humagen.*` keys (`humagen.ask`, `humagen.thread`, `humagen.prev`, `humagen.message`, `humagen.channel`, `humagen.project`, `humagen.within`, `humagen.picked`, `humagen.client`, `humagen.keeps_notes`) still show as trigger context there, as in every turn's prompt. That does not matter for confinement: each is what the run's own record says, read by whoever reads the run, and what the model is sent anyway
- Project membership and per-project access
  - Built. Members hold viewer, member or owner, through `*`, `role:<name>` or a subject, read along the chain with `Resolve`: an owner above owns everything below, no role at one level means none below, `projects:govern` owns every project, and a machine matches only `*` and itself. Every project route checks its permission and then the role, which only narrows: a viewer reads, a member creates under a project and proposes notes, which reach its owners' inbox, an owner changes it, its members, notes and who may announce; the workspace's notes and a company project's take `projects:govern` as well, by every route: the project's memory routes, the inbox and the actions a view offers; an owner without it proposes, as a member does. Starting work in a project takes a member: a conversation or a turn in one (`act_as` checks the person it names, who must hold `runs:write` themselves, as for posting and answering for them; a machine's token carries the workspace's policy, which says what that person holds), and filing, changing, pausing, running or deleting a schedule there. In its channels and threads the same holds: an owner adds and changes its channels and names its experts; a member starts a thread, posts, tags and adds people and agents to a thread, and in a private thread only a participant does (a surface's credential is checked as the person it posts for); a viewer posts only an answer to what they were asked, a question a run put to them or a reply to a message that tagged them, that tags no one, which starts nothing and notifies no one, since an answer's tags start agents and tell people as any message's do; an answer is posted only if it is the one the run was given, so an answer to a question already answered, or whose run stopped, is 409 for everyone; and a thread is changed, or someone else removed from it, by whoever started it while a member, or an owner of the project. A conversation from before threads that nobody asked in is owned by the first member who changes it or posts in it; a viewer's change there makes nobody its owner (`TestOnlyAMemberBecomesTheOwnerOfAConversationNobodyAskedIn`). What a thread's runs teach the project is kept unasked only for a poster who could keep it themselves, as for a turn. The console offers a viewer no composer in a channel or a room, and says they answer what they're asked from their inbox (`room.dom.test.tsx`). An agent that lives in a project is its owners' to change: its spec, its call policy and its notes, in the agent's routes and in the inbox. Those routes take an agent's canonical name only, so another spelling of it (another case, spaces around it) is 404 rather than a way around its home's owners. A move never escapes a limit above it (`billing:write`) or widens which agents may run there (owning the ancestor whose allow list it leaves), and never leaves anything below it without an agent it has now (409, naming each): a project's, a channel's or a thread's default, an agent that lives there, or a schedule filed there; an archived channel holds no move back. A project the caller has no role in is 404, and so is everything in it (see Read confinement); too low a role is 403 ("you need to own Globex"). A project without an entry for everyone is members only; a company-wide project keeps everyone as at least a member, no project is more open than its parent, and nobody makes a project members only below one everyone owns. Accounts are members only from creation, and existing projects keep their entries. Migrated records read as everyone owning them. The console's People tab lists members and owners from above, says when a project is members only, and lets an owner remove everyone. Tested in `pkg/projects`, `internal/platform` and `internal/httpapi` (`TestAProjectRoleOnlyNarrowsATenantPermission`, `TestAMembersOnlyProjectIsHiddenFromEveryoneElse`, `TestAProjectMayBeMembersOnlyWhereNobodyOwnsAll`, `TestANewProjectGetsDefaultMembers`, `TestMembersProposeNotesAndOwnersKeepThem`, `TestNotesOnTheWorkspaceAndACompanyProjectNeedGovernToo`, `TestAViewerStartsNothingInAProject`, `TestOwnersDecideAProjectsAgentsAndWhereAnAgentLives`, `TestAHomedAgentIsItsHomesUnderEverySpellingOfItsName`, `TestKeepingAHomedAgentsNotesNeedsItsHome`, `TestRetryingAFailedTurnInAProjectTakesAMember`, `TestAMoveNeverWidensWhichAgentsMayRun`, `TestAProjectsRolesHoldInItsChannelsExpertsAndThreads`, `TestWhatAThreadTeachesAProjectIsKeptUnaskedOnlyForItsOwners`, `TestAViewerAnswersOnceAndTagsNoOne`, `TestTheSlackAppAsksOnlyForPeopleWhoMayStartRuns`, `TestAMoveNeverStrandsAChannelsDefaultOrAHomedAgent`, `TestAMoveNeverLeavesWhatItsProjectsRunWithoutTheirAgent`) and as DOM interactions (`roles.dom.test.tsx`). The person's project role in the `act_as` case of starting work and of posting is not tested through the routes. A person tagged, or named as an expert, is told only when they are at least a viewer of the project, as their directory roles and the policy make them, and a role's holders only in a shared thread; otherwise the poster is told plainly ("they cannot read this project, so they were not told") and nobody is invited (`TestOnlySomeoneWhoCanReadAConversationIsToldOfIt`)
- Web console on humagen: chat, inbox, agent editor with revisions, evals, knowledge, schedules, analytics, alerts, settings
  - Built
- Agent message choices editor
  - Built: Model tab edits `choices.models` and `choices.efforts` through versioned revisions, with default-deny clearing, validation, discard, error preservation and read-only controls. Six DOM regressions, typecheck and focused native browser checks pass. See DES-068.
- Conversation archive and reviewed deletion
  - Conversation owners can archive or request deletion. Archiving hides list rows and waits 30 days; requested deletion is eligible immediately. The admin-only Settings deletion queue returns at most 100 readable records, with due rows first. Approval removes stored messages and search entries and keeps a hidden tombstone; run journal retention is unchanged. Restoration cancels deletion. HTTP, DOM and memory-restart regressions cover the lifecycle. See DES-022 in `docs/reference/design-requirements.md`.
- Console navigation: New, Inbox, Projects, Schedules, Monitor, Context, Agents, Artifacts, then Pinned and Conversations (called Tasks until they were renamed; `/tasks/{id}` still opens one at `/conversations/{id}`). Every page, tab and selection has a path, with back and forward, and old `/alerts` and `/knowledge` links land where those moved. Project shortcuts and conversations pin independently in a person's preferences; conversation rows distinguish agents and people. The list's views are Recents, Projects and Archived; each row shows its project, its age or an unread dot, and whether it needs the reader, runs or failed; archiving is the reader's own (`pkg/marks`, DES-054)
  - Built. Preferences use the shared durable store. Project pins have bounded lists, new-pin read checks, hidden unreadable shortcuts, rollback and ordered saves. Memory restart, HTTP contract and DOM tests cover both pin types; the sidebar browser fixture checks reloads and participant layout at phone and desktop widths with a simulated multi-person roster. See DES-021 in `docs/reference/design-requirements.md`.
- Monitor (`/monitor`, `/monitor/rules`): run statistics and the alert rules, with a count of what fired that sends the reader to the inbox (`/inbox?kind=alert`). An alert's link opens the message it raised
  - Built, tested as rendered markup and by route
- On a phone: no bottom bar. One small button in the top corner opens the sidebar as a drawer, with a dot when the inbox needs you, and the drawer closes on navigation. Also 40px touch targets on coarse pointers, dictation in the composer, and an installable web app manifest that opens on the inbox
  - Built, checked in a mobile browser at 390px. No offline support or push notifications
- Model policies: an agent's primary model, up to four ordered fallbacks and the errors that move a call on (`fallback_on`), on orchestration's agent spec. A workspace keeps named policies that agents follow with the provider `policy`; the policy is read when each call starts, and one in use cannot be removed
  - Built, on orchestration v0.20.0. Policies live with the workspace settings, kept with `-state=postgres`. The refusal to remove one names only the agents on it the writer may read, and says the others are in projects they may not read (`TestAModelPolicyInUseNamesOnlyTheAgentsTheCallerMayRead`)
  - The default policy advances after a local model configuration rejection before output, including when building the adapter. The rejected configuration stays permanent for retries (`TestModelProviderPreservesConfigurationErrors`).
- Call governance: the agent being called decides which agents may call it (anyone its spec allows, only those listed, or none) and when a call waits for a person (never, always, or unless the caller is trusted), who approves (roles such as manager and admin, or named people) and how long a call waits. A caller is only offered agents that take its calls. Each agent has an approval queue; a held call also waits in its task and in the approvers' inboxes
  - Built. Policies are kept with `-state=postgres`. Approval rides orchestration's per-call approval hook
- Agent marks: exact pixel footprints with room for the shared orb's halo and satellite, aligned in compact rows
  - Built on Humagen `AgentOrb` numeric sizes. The console gallery covers every activity at 12, 14, 16, 18, 24 and 32 pixels in clipped rows. Permanent workspace hue reservations (`pkg/agentcolors`) keep names distinct as agents are added and survive replay and restart on memory-backed state and Postgres. The API returns only readable names; a mark waits for its reservation before drawing its orb. See [Stable agent colors](../reference/ui-review.md#stable-agent-colors)
- Agent looks: an agent's display name and the bot it is drawn as, chosen on its Look tab
  - Built: `pkg/agentlooks` keeps each agent's look (display name, shape, face, finish, hat, glasses, headphones, bow tie) apart from its definition, so a look makes no revision and changes nothing a run does; every empty field is the default the console has always drawn, and the default shape still hashes from the handle, so naming an agent never changes its face. `GET`/`PUT /api/v1/agents/{name}/look` read and keep it under the agent's ownership (the platform's own agents included); a display name is unique in the workspace and never another agent's handle, and `agentcolors.Choose` moves an agent to a free hue, never one another agent holds (both 409). Looks ride the batched hue lookups and the agent list, so every `AgentMark` and every shared `AgentInitials` (`configureBotLooks`) draws them, and `agentShown` gives the display name wherever an agent is named. The Look tab (`/agents/{name}/look`, `AgentLookEditor`) previews the bot live with Shuffle and Use Default Look. Tested in Go (`pkg/agentlooks`, `pkg/agentcolors`, `internal/httpapi/agentlooks_test.go`, the OpenAPI contract) and as DOM interactions (`agent-look.dom.test.tsx`). A look also holds a greeting and up to three starters; New Agent asks for a display name, a greeting and a shape and keeps them as the look once the agent is made. When a look is saved the console draws the bot to a PNG and sends it (`PUT /api/v1/agents/{name}/mark`); it is kept under a 128-bit random token and served without a credential at `/agent-marks/{tenant}/{token}.png`, the look's `image_url` where a `public_url` is set, and a replaced picture is no longer served. The Slack app posts each turn as its agent (`chat:write.customize`: the answer, its stream and its status line carry the display name and picture), falls back to the app when Slack refuses, and Home's Meet your agents lists the agents with a greeting or starters. Tested in Go (marks, the public route), in the Slack app (`present.test.tsx`, `meet.test.tsx`) and as DOM interactions. Not checked here: the Block Kit payloads against Slack's own validator, which needs the network
- A Slack thread stays with the agent it was asked for (RFC 0012)
  - Built: the one agent a message on a client's surface tags, once it answers, becomes the thread's selected agent (`keepTagged`), and `threads.Decide` lets a thread's selected agents answer untagged messages on a surface too, ahead of the default; a session keeps its own agent and the console runs only what is tagged. The Slack app keeps the same rule for people its client does not map, in memory for its last 5000 threads. Tested in `pkg/threads`, `internal/platform` (`TestASlackThreadStaysWithTheAgentItTagged`) and `apps/slack`.
  - Built: the Slack app listens in a channel thread whose first message mentioned it. A later reply there that mentions nobody is posted with `listen`; the platform records the thread as `addressed`, and as `listening` once a run there completes with answer text (a refused, failed, quiet or parked first turn starts none), listening to the person whose mention it answered most recently (`listener`, changed only by an answer to a newer mention; an unmentioned follow-up, marked `heard`, never moves it), then asks the agent whether the message calls for it (`join.Route`, through the workspace's router; with the router off nothing asks), and the agent answers or the message is kept and nothing shows. A thread a later mention started is answered once; a reply where nobody listens is refused (409) and not kept. The app subscribes to `message.channels`, `message.groups` and `message.mpim` for this alone and drops every other unmentioned channel message unread, unless the client's subscriptions name channel messages; bound channels are mirrored as before. Tested in `internal/platform` (`TestWhenTheAppListensInASlackThread`, `TestTheMessagesRouteListensInASessionAThreadsFirstMessageStarted`) and `apps/slack`. A direct message and an unbound channel's thread are sessions (`POST /api/v1/sessions`), so the console lists them
  - Built: `/agent` alone opens the ask form with a picker of the agents the app may reach by name, the client's default first, by display name and greeting; the one picked is tagged as anyone would tag it, and none picked leaves the default to answer
  - Built: an agent's own Slack app. `GET /api/v1/agents/{name}/slack-app` builds its manifest from the agent's look on the shared app's scopes and events (`internal/slackmanifest`); `POST` links it from its bot token, asking Slack who the bot is (`auth.test`, `bots.info`), as a client routing to the agent alone with its bot mapped to it and the team's other client's home and people. A Slack bot is read through every enabled Slack client in the team, and a message that names an agent's own app is posted only by the client it reached, its mention a plain word. The Look tab offers Create in Slack and Connect. Tested against a fake Slack (`TestAnAgentsOwnSlackAppIsLinkedFromItsToken`, the OpenAPI contract) and as DOM interactions. Not built: several clients in one `apps/slack` process
- An agent's page opens on its Home tab (RFC 0012)
  - Built: `/agents/{name}` opens on Home (`AgentHomeTab`): the agent's bot, display name and greeting (else its description), Ask (a new conversation with it), its runs over the last day, and its starters, each a new conversation with the agent and the message written; Edit Look for its owners. Its prompt is at `/agents/{name}/prompt`, and a new agent still opens on its prompt. Tested as routes (`route.test.ts`) and DOM interactions (`agent-home.dom.test.tsx`). Not built: the regrouped tabs
- Console landing: a prompt-first Home page using the conversation's chat bar, with optional attachments and project selection before sending, and no agent menu. The former overview is removed. The root opens Home; chat has its own explicit address
  - Built, with the server's tag-only runs, `POST /api/v1/sessions/{id}/share`, `GET /api/v1/skills` and `GET /api/v1/mentions` (claude/chat-threads, claude/chat-skills). Home's chat bar starts a private conversation (`POST /api/v1/sessions?view=thread`, private, in the picked project's general) and opens it at `/conversations/{id}`, where later messages are posted (`POST /api/v1/sessions/{id}/messages?view=thread`). Completion replaces the menu of who answers: `@` people, agents and mention kinds (`@kind:`, then its items), Tab or Enter to pick (`apps/console/src/completion.ts`, `tags.ts`). `/` at the start of the message or after a space opens a command menu over the same skills, fuzzy filtered with the match highlighted, a skill the message already names or one past the limit greyed with the reason, and a pick writes `/name ` as a token in the box (`commands.ts`, DES-047). `/` is the only way the console offers skills: `@` offers no skill and no `@skill:` or other kind over skills, `$` opens nothing, the + menu's Skills write `/name `, and a posted message shows `$name` and `@skill:name`, which the platform still reads as quiet aliases, as `/name` chips (`Mentioned`, `skillRefs`). Nothing under the bar says who answers: an untagged message starts no run, and shows as posted. The + button (or Ctrl+/) opens a menu to attach files, mention agents and pick the project and channel. A picked agent is written into the box as `@name ` at the cursor (the start of an empty draft), as `@` completion writes it, and the agents checked in the menu are the ones the draft mentions (`mentionsIn` in `apps/console/src/tags.ts`), so deleting the words takes the agent off and picking a mentioned agent again takes its mention out. Only the project and channel show under the box. A message is sent as its text alone and its mentions route it by the tag rule, every agent it tags answering (`TestEveryAgentAConsoleMessageTagsAnswers`); an untagged follow-up runs nothing. A thread's `agents` and `mode` stay in the API, and an earlier selection keeps routing that thread's untagged messages, but the console no longer sets them; a move keeps them as they are. An answer's "Routed to" line is read from the run's `routed`, so it stays. Suggestions under the bar, `?agent=` and Find Help's choice mention the agent the same way. A conversation that holds only runs (a schedule's, the analyst's, the API's) has the same + menu, its project fixed. Share and moving a conversation are offered to its starter by handle, as `GET /api/v1/me` names the caller (`handle`), since a subject may hold an address the directory does not show. A conversation of runs from before threads stays at its address; a message posted to it makes it a room. Tested as DOM interactions (`chat.dom.test.tsx`, `room.dom.test.tsx`). Run permissions are enforced
- Console Home under the chat bar: Needs you and What's new as two boxes from the shared Home model. Needs you lists the five newest things waiting on the person (`GET /api/v1/inbox?needs=true`, through the adapter's `notificationsOf`), from whom and when, and in words when it is above normal ("Urgent", as the Slack Home says it too), with the inbox's `open` count in its heading and Open Inbox; What's new lists announcements (`news=true`, `updatesOf`), unread marked in words, with where each was posted and See All to the inbox's announcements, which the inbox also calls What's new. An empty box says so; a person with nothing in either gets one box saying what Home is for. Nothing in them animates
  - Built, tested as rendered markup and as DOM interactions (`home.test.tsx`, `home.dom.test.tsx`), and captured by `make screens`
- Installed phone console
  - Built. The shell owns the navigation bar outside the scroll pane. Home
    docks the composer above the device inset. The composer menu opens in a
    sheet above the keyboard. The screen harness checks drawer overlap
    ([DES-042](../reference/design-requirements.md#des-042-a-phone-closer-to-a-native-app)).
- Repository guidance in Details (RFC 0014)
  - Built. The authorized message trace carries the provenance the runtime
    recorded. Details shows the commit, files and hashes, file status, and
    skill names. The panel evidence covers light and dark at phone and
    desktop widths ([captures](../assets/repository-guidance-panel/)).
- Repository guidance on Slack and GitHub (RFC 0014)
  - Built. A completed Slack answer links to its session from a context line.
    GitHub adds a footnote to the answer or review summary for the same
    repository. Native review recovery keeps the posted footnote. Outcome
    bridges omit the line. Both surfaces use recorded file names and the
    pinned revision.
- Console layout check: `make screens` starts Humagen with the development sign-in, seeded agents and example data through the API, captures every page and tab at 390x844 and 1280x800 with an installed Chromium, and fails on horizontal overflow, anything past the 16px phone gutter, a control under 24px, a page without exactly one h1, or text over text in the main column (`scripts/screens`). CI runs it on pull requests that change the console or packages and uploads the screenshots. It also captures the chat's states, each a page and what a person does on it: `@` completion open, the `/` command menu (`chat-slash`, `chat-slash-picked`), the + menu with two agents checked, the box with their mentions (`chat-mentions`), a private conversation answered, its Share dialog, a shared conversation, and answers routed to the selected agents; a menu or list that opens over the page (`data-layer`) is checked for overlap only against itself
  - Built. The checks are a pure function of the measured page, tested on their own. The agent status-badge case checks dark mode and enlarged text containment. `SCREENS_SHOWCASE=1 make screens` refreshes the eight committed showcase images after the layout checks pass, using the same seed and the existing console gallery for primitives and the approval card
- Console menu: Home, New conversation, Inbox, then Work, Build, Watch and Workspace. An entry is hidden from someone who may not read what it opens
  - Built. Connections, Access and Limits open their Settings sections
- "Why can I do this?": `GET /api/v1/me/access` and the Access panel. A signed-in person carries the grant behind each role; the session keeps the ID token's claims, never the token, and the roles are the policy's grants now
  - Built, tested. Sessions are kept in the shared state store, so a deploy, a restart or another replica signs nobody out; a session ends 8 hours after its last use and 24 hours after its sign-in
- Local accounts with a first-user admin, for running without an identity provider
  - Not built. Without OIDC, use Tailscale Serve identity, loopback dev auth or the loopback mock provider
- Model parameters on an agent (temperature, token and step limits)
  - Not built. orchestration's agent spec has no fields for them
- A stop control in the console conversation
  - Built beside the running turn. Stop Turn calls the existing API and waits for the recorded terminal state, with bounded polling and retryable errors. The queue waits for the actual ending
- Skill consolidation
  - Not built
- Sandbox: each conversation has a scratch directory that agents with the file tools read and write. It is opened as an `os.Root`, bounded in file size, count and total, and removed after 7 days untouched
  - Built, tested against traversal, absolute paths and planted links
- Tools in a run's isolated instance (RFC 0004, layer 4): each turn claims an instance (`humagen-sdk/orchestration/isolation`, a lazy lease per turn, never shared with another run or a called run, released however the turn ends). The file tools work in its work directory, loaded from the conversation's scratch directory and written back when it is released; a `shell` tool runs `sh -c` in its workload compartment; stdio MCP servers run in its connectors compartment with their credential in that command's environment, a session per run, closed with it. The `sandbox` System slot chooses `docker` (default, runtime `runsc`; `runc` only with `insecure_development_runtime`, which `humagenctl start`, `make dev` and Tilt set), `local` or `unisolated`, said at start, over sandbox's `pkg/isolate` pool (`humagen-sdk/orchestration/isolation/isolate`)
  - Built. Tested with a host-process test leaser under the race detector (one lease per run, release on success, failure and cancellation, files round trip, path rules and planted links, the shell refused unisolated, a failed lease failing closed, stdio servers per run in the connectors compartment) and against Docker 27 with runc: the shell cannot read host files beside its work directory, write the root, reach the network or run as root; a link it plants is not followed by the host; the connectors compartment cannot see the work directory, and the workload cannot read a stdio server's credential. Not tested on runsc (gVisor is not installed here). Instances have no network unless the `egress` slot is `gate` (see the egress row). `/project` and `/me` are each instance's own directories (sandbox `Instance.Project()` and `Me()`), filled with the run's memory at the lease and read back at the release. A person's own tool servers pinned in the run context (`runctx.Context.ToolServers`, HTTPS) are not connected yet: reaching them from the connectors compartment needs the egress gate
- `pkg/blob`: put, get, stat, delete, list behind one interface, on disk, in memory, in an S3-compatible bucket (AWS, MinIO, R2) or in Google Cloud Storage, with a conformance suite a new backend must pass
  - Built. The S3 store is chosen with `-storage=s3` and the `-s3-*` flags, credentials from `HUMAGEN_S3_ACCESS_KEY_ID` and `HUMAGEN_S3_SECRET_ACCESS_KEY` or the AWS default chain. It passes the suite against a fake S3 in the unit tests and against a real S3-compatible gateway (versitygw) through `TestS3Live`, which runs when `HUMAGEN_TEST_S3_BUCKET` is set. Not run against AWS, MinIO or R2 themselves. The GCS store is chosen with `-storage=gcs` and the `-gcs-*` flags or `blobs.kind: gcs`, credentials from Application Default Credentials (Workload Identity on GKE, `GOOGLE_APPLICATION_CREDENTIALS`, gcloud). It passes the suite against a fake of the Cloud Storage JSON API in the unit tests; `TestGCSLive` runs it against a real bucket when `HUMAGEN_TEST_GCS_BUCKET` is set, and has not been run
- `pkg/artifacts`: published files with a sniffed type, sha256, and a version per title per conversation
  - Built. The index is kept with `-state=postgres`, the bytes are in the blob store. An id that was published is never issued again, so no blob key is reused. Live records have fixed tenant and project ceilings, empty artifacts consume storage allocation, and deleted cursor records have bounded retention. Unit tested on its own: titles, versions, tenants, paging, usage, and concurrent use under the race detector
- Publishing: the `publish_artifact` tool copies a sandbox file to storage and reports it on the run's stream, where the console shows it as a card
  - Built
- Artifact tools and publish targets: `artifact_list` and `artifact_read` read the published files, and `to` on `publish_artifact` aims a publish at `artifact:<id>` (the next version, refused unless `<id>` is the latest) or `person:<name>` (the inbox notice addressed to one person). See [conversation-workspace.md](conversation-workspace.md#artifact-tools-and-publish-targets)
  - Built. A run reads its own conversation's artifacts, and those of shared conversations in its project that the person it acts for reads by their own roles; private conversations and other projects answer as a missing artifact does. `edits` replaces text in the version a publish follows, all or none. `PublishAfter` checks the latest version in the write, tested with 16 processes under the race detector. Tested with scripted tool calls (`artifact_tools_test.go`). The agent setup page does not list the two read tools; a spec or the API grants them. A project is not a publish target
- Native web search: a model's provider runs `web_search` itself (Anthropic's web search tool) when its model block or workspace provider allows it in `native_tools` ([spec.md](../reference/spec.md#native-tools)), the Humagen SDK's catalog lists it for every model of the turn, and no gate could hold the call (`internal/platform/native_tools.go`)
  - Built, off by default. Scripted turns and request tests cover Anthropic `web_search_20250305` with `max_uses` 5. Google, OpenAI and Groq use Humagen's tool. Gemini 3 needs `includeServerSideToolInvocations` and round trips for `toolCall` and `toolResponse` alongside function tools. `GET /api/v1/model-providers/{name}/native-tools` reports what a model has, allows and runs. Live model testing and citation display are pending.
- Web search and fetch: the `web_search` and `web_fetch` tools read the public web from the server (`pkg/webtools`), with no key. The entry agent holds both, so a new workspace answers from the web on its first message; it sends research that needs many pages to a researcher when the workspace has one (`TestTheEntryAgentSearchesTheWebItself`)
  - Built. Internal addresses are refused when the connection is dialled; unit tested with local servers, and checked once against the real search and a real page (`HUMAGEN_WEB_LIVE=1`). Not yet checked in a live agent run. The search has one backend, DuckDuckGo, which may refuse automated clients: a passing refusal is tried 3 times in 20 seconds, the second time at its lite page, and then fails with an error that tells the agent the service is busy. The retry is tested with local servers; whether the lite page answers while the first page refuses was not seen. PDFs are not read
- Native deliverable production and exact revisions
  - Built. `file_write` native JSON produces editable DOCX/PPTX/XLSX and actual PDF in the existing bounded sandbox; publication retains immutable versions. `file_read` reads an exact artifact version only in the authoritative run's conversation. The workbench exports that immutable native model to PDF through a read-confined route; PDF refuses unsupported Windows-1252 characters and overfull slides. Office outputs independently opened, edited and re-saved; PDF independently parsed in tests
- Authored outcomes and retained evidence
  - Built. Explicit `record_outcome` records bounded recommendation/decision/update, decisions and next action through the action projection, separate from execution and approval records. Citations persist on runs independently of journal retention. Shared primitives render outcomes; Redirect prepares human intent without sending it. Memory/Postgres restart and UI interactions are tested
- Storage limits per workspace, project and agent, as `max_storage` on a policy
  - Built. A project's use is what its whole subtree holds, and a file counts toward every ancestor's limit. A refusal raises a message in the inbox
- Artifacts page (`/artifacts`, one artifact at `/artifacts/{id}`): delete a version, image preview, over the limit, See more
  - Built. Tested through the API (`TestStoragePageFlows`), as rendered markup (`storage.test.tsx`), and by clicking through it in happy-dom (`storage.dom.test.tsx`). Not checked in a real browser
- Downloads: tenant and right checked on every request, always an attachment unless an inert type is asked for inline, never HTML or SVG inline
  - Built, tested
- Built-in agents: `humagen-writer` writes a document and publishes it. Provided by the platform, not editable, present only when the server is given `-builtin-provider` and `-builtin-model`
  - Built, one of seven (the analyst, builder and four review agents are below). The document, analyst and builder handles use `humagen-*`; compatibility definitions preserve old keys and pinned revisions, tested across restart in memory and Postgres. The server refuses a save, and the console's agent page opens it read only with a note saying why; its memory can still be changed, and it can still be the workspace default. Tested in happy-dom (`agents.dom.test.tsx`). Not run against a real model here: no provider key was available
- Called agents are runs: an agent that tags another starts a run with its own id, events and record, in the caller's conversation and sandbox
  - Built, on orchestration's `WithDelegator` hook
- Run ids are the runtime's, derived from the workspace and the tag id together, so two workspaces offering one trigger id get two runs. Every index, route, ledger entry and grant uses the id the runtime returns
  - Built on orchestration v0.7.0 and later, tested with two workspaces reusing one tag id and one Slack event id
- Two lifetimes for a called run. Attached (`call_agent`, subagent mode): ends with its caller, and the caller is not done until it is. Delegated (`call_agent`, delegate mode): independent, and its answer goes to the inbox
  - Built, tested three levels deep under the race detector
- Stopping a run: `POST /api/v1/runs/{id}/stop` asks the runtime to stop it and everything attached to it. The model call in flight is cancelled, the run ends `stopped` with its partial answer and cause, and what it delegated keeps running. See [Stopping a run](#stopping-a-run)
  - Built on orchestration v0.8.0's `runtime.Stop`, recorded in the run ledger, tested with scripted models under the race detector, three levels deep, and against a completion racing the stop
- A place is always kept for work that waits on nobody, so runs waiting on each other cannot fill every place and hang
  - Built. With `Concurrency` 4 by default, three runs may wait at once and a fourth is told no
- Publishing that waits for approval
  - Built: list `publish_artifact` in an agent's `approvals`. Nothing is stored until a person approves, a denial publishes nothing, and an approver who edits the arguments publishes what they approved. Tested with scripted models
- Built-in review agents: type `@code-reviewer review PR #12` in an ordinary conversation, with repository context or a supplied diff. `code-reviewer` checks correctness and delegates through its spawn allowlist and the existing call path to `security-reviewer`, `architect-reviewer` and `qa-reviewer` as needed, then merges findings into one verdict. All four have only file and GitHub read tools, and `code-reviewer` also has `start_review`, which turns its reply on a pull request into a review ([GitHub](../reference/github.md#a-reply-that-becomes-a-review)); specialists cannot spawn. They use the configured builtin provider and model, and platform-owned definitions are revised on drift
  - Built. `TestBuiltinNamesAndReviewGrants` checks all seven names, read-only grants, spawn edges, wire validation and specialist call admission; `TestBuiltinReviewGrantsFollowThePlatform` checks grant restoration and idempotence. Not run against a real model here
- Built-in agents, when the server is given `-builtin-provider` and `-builtin-model`: `humagen-writer` (documents), `humagen-analyst` (`runs_summary`, `list_alerts`, and files for reports) and `humagen-builder` (`list_agents`, `read_agent`, `save_agent`). Every save waits for a manager or an admin; only the builder may save, and it may grant only file tools and `ask_person`. Package agents can be customized and reset like other agent revisions. The console offers them as starters on a new conversation, from Monitor and from Agents
  - Built, tested with the offline provider (`TestBuiltinAnalystAndBuilder`, `TestRunsSummaryTool`, `TestSaveAgentTool`, `TestAgentPackageUpgradeCustomizeReset`, `TestPackageAgentsCanBeCustomizedAndReset`). Not run against a real model here
- Parking a run on a person: approvals of tool calls, choices and replies (`ask_person`), on orchestration v0.11.0 with the run queue as waker, Humagen's roles, and a question deadline. See [People in the loop](#people-in-the-loop)
  - Built. Answer recording and inbox settlement are serialized so resumed or terminal events cannot drop surface attribution. Tested under the race detector with scripted models: each kind, who may answer, a requester refused, two answers at once, expiry, stop while parked, a called run's question, usage counted once, tenant isolation. Not run against a real model here: no model key was available
- Agent editor: may ask a person, approve a tool first, who may approve, self-approval, who may answer
  - Built. Not checked in a browser
- Spoken run answers read SDK assistant messages and text deltas from the journal.
  - Built. The reader keeps older run records readable, including a run that resumes with a newer journal format. It speaks the run's external assistant text and leaves internal records and nested agents out. The platform retains SDK messages and legacy events together. Public event routes use the existing reader-specific projections.
  - The dual journal records the root request as an external user message with typed input parts. Public event routes filter raw message records.
    Drain workers that predate typed ingress before routing new requests to upgraded admission replicas. Those workers can finish a run through the legacy ingress path.
- GitHub repository guidance and the run trace read internal repository context parts from the SDK journal. Both apply the existing repository and reader checks when displaying a record.
- Run manifest: one JSON document of a run, every run under it, each pinned definition, every event with its body, and the tree's usage
  - Built, from the journal. Run history and manifests project top-level SDK assistant text deltas into the public text shape, keeping legacy text IDs and sequences where both records were written. A run older than the journal's ring comes back marked incomplete
- Token counts, context window and cost per run: `usage` on the run (own, rolled-up attached runs, total, context), live while it works and the runtime's record once it ends, recorded once whatever is redelivered
  - Built, tested with redelivered events, a reconciler pass, a stopped run and a three-run tree. A run ended from the ledger carries the usage the runtime recorded in the write that ends it, and is not ended in a pass where that record cannot be read. Context fill is the latest call's prompt against the window the Humagen SDK's catalog declares; a model with no declared window shows tokens only
- Leases on real cost: a called run is held to its lease by what it spends and what it has handed on, and settles with its caller when it ends, climbing past a caller that settled first
  - Built, tested, with a grant made before the caller's own call was counted and a call that ends after its caller. An API caller still names a lease; an agent's own calls lease half of what is left
- Usage in the Slack app
  - Not shown, on purpose: the console shows none on a turn either. A Humagen usage summary would let both show it
- Uploading binary files (PDF, images) to knowledge or a message
  - Not built. Files are read as text in the browser
- Evals against a knowledge variant
  - Not built. Evals search the current view
- Eval history preserves original replay access after suite edits
  - Built. Per-run dependencies survive save, restart and interrupted-run cleanup. HTTP and builder history recheck current source and run access; unknown historical provenance fails closed. Covered by `TestHistoryRetainsExecutionAccessAcrossSaveRestartAndInterruption`, `TestEvalHistoryRetainsOriginalAccessAfterCasesRemovedOrReplaced`, `TestEvalHistoryRechecksOriginalRunAndSourceAccess` and `TestEvalHistoryRoutesDoNotDeclassifyRemovedPrivateReplay`
- Stable instruction snapshots bound text, layer metadata and encoded bytes
  - Built. Unicode character limits and the persisted byte bound are checked before pinning and on read. `TestLayerLabelsAndEncodedSnapshotsAreBounded` and `TestBoundedSnapshotsAlwaysRoundtripIncludingEmptyWorkspaceOrigin` cover malformed labels, JSON expansion and accepted roundtrips
- Summarizing history: an agent that joins a conversation whose turns no longer fit the history limit is sent the newest turns word for word and, in place of the oldest, one marked line: "(the N earlier turns, shortened by Humagen without a model to who spoke and how each turn began)" for an extract, or "(summary of the N earlier turns, written by a model; not anyone's words)". The extract is made at once (`threads.Extract`: each turn's speaker and the start of what it said, newest kept, at most 4,000 characters and a quarter of the limit), kept per branch (`history_summaries`, at most four branches a conversation, so answering two branches in turn reuses each one's), and made again only when the turns after it fill half the limit; with a memory agent, that agent is asked once per summary to write it, and its words take the extract's place unless the rewrite, or the turn it was asked after, carries what may not be repeated in a summary (`RunRequiresReviewedSummary`). A summary is shared by everyone who asks in the conversation, so it is made from the room with every answer that carried something private of a person (their own account, notes or skill, or a private flag) replaced by a note, and it is used only for a view of the room that holds the same turns it was made from. Deleting the conversation removes its summaries
  - Built, tested: `TestASummaryStandsForTheTurnsLeftOut`, `TestASummaryThatDoesNotFitTheRoomIsNotUsed`, `TestAnExtractIsBoundedAndDeterministic`, `TestAJoiningAgentIsSentASummaryOfTheOldestTurns`, `TestEachBranchKeepsItsOwnSummary`, `TestASummaryHoldsNoAnswerThatCarriedAPersonsPrivateContext`, `TestASummaryIsNotUsedForAViewWithTurnsItsMakerDidNotSee`. A session's own agent keeps its SDK transcript, which the Humagen SDK's compaction bounds; the summary is for the agents that are sent the room
- A session's own memory: notes kept for a session and sent to every agent answering in it (`conversation:<thread>`, drive tree `thread/<id>`), proposed by the memory agent from its turns unless a turn acted with a person's own credential or read private context, read by its readers, changed by whoever may post in it, in a Memory section of a session's Details, removed with the session
  - Built, tested: every agent answering is sent them and no other conversation is (`TestAConversationsNotesReachEveryAgentAnsweringInIt`), readers alone read them and the workspace's proposals never list them (`TestAConversationsNotesAreItsReadersAlone`, `TestASessionsMemoryIsItsReadersAlone`), the memory agent proposes a private conversation's notes to it and never to its project (`TestTheMemoryAgentProposesAPrivateConversationsNotesToItAlone`, `TestWhatAPersonsCredentialReachedIsNotTaughtToASessionsNotes`), only sessions keep them (`TestAThreadThatIsNotASessionKeepsNoNotes`), deleting a session removes them (`TestDeletingASessionRemovesItsNotes`), the console's section (`session-memory.dom.test.tsx`). Known gap: a dropped tree's file content stays in the blob store
- An agent's memory in a project: notes an agent keeps in one project (`agent:<project>/<agent>`), sent to its turns filed there ahead of its workspace-wide notes, written where the run is filed (`/project/memory/<agent>` in its files), and reached with `?project=` on the agent's memory routes
  - Built, tested: `TestAnAgentsNotesInAProjectAreTheirOwn`, `TestAnAgentsNotesInAProjectAreSentThereNearestFirst`, `TestARunsAgentMemoryIsWhereTheRunIsFiled`, `TestAnAgentsNotesInAProjectAreReadWhereTheProjectIs`, `TestAnAgentsMemoryInAProjectIsItsOwnRoute`, `TestDeletingAProjectForgetsItsAgentsNotes`, `TestManyAgentTreesDoNotCrowdOutAProjectsSearch`. The console's agent memory page still shows the workspace-wide set only
- Memory bounds: a note holds 1,000 characters and an owner keeps 100; one turn is sent at most 16,000 characters of one owner's notes and 16,000 of all owners' together, nearest first, fenced as remembered data below instructions
  - Built, tested (`TestAPromptIsBoundedAndKeepsTheNewest`, `TestANoteHoldsMaxChars`, `TestANotesLengthIsCountedInCharacters`, `TestATurnsNotesStayWithinOneBudgetAndAreFenced`). The reason is in `pkg/memory` and docs/architecture/projects.md#context-layers
- Resource link rules and project fork snapshots
  - Durable bounded rule matching and ambiguity fallback in `pkg/sourcelinks`. Recorded fork snapshots restore only immutable Off rules, without credentials or live bindings. Configuration and connector wiring remain under implementation
- Agent2Agent ingress
  - Built for an explicitly bound OIDC machine, agent and project. A2A 1.0 JSON-RPC task submission, polling and cancellation use ordinary run admission, policy and the ledger. The public discovery card advertises only the configured interface. Tests cover token and tenant confinement, protocol negotiation, retries and entry through the ordinary run policy. See [Agent2Agent ingress](../reference/spec.md#agent2agent-ingress).
- Agent2Agent peers
  - `send_a2a` sends approved text through a deployment-bound peer and polls the task it receives. The native tool uses the external messages policy and requires the acting person's approval of the exact message and destination. The shared state store prevents another worker from replaying a claimed send. See [Agent2Agent peers](../reference/spec.md#agent2agent-peers).
- Conversation-first collections, browser and protocol expansion
  - Proposed next backend delivery: tenant-scoped Corpus, CorpusRun, stable CorpusFile, immutable FileVersion, RunFile membership and version-bound chunks with derived vector/fact provenance. Verified pull planning separates content, metadata, ACL and deletion changes; bounded resumable attempts stage complete manifests before atomic last-good publication, with independent authorization/cache invalidation. Preserve Source API compatibility and compose SDK SyncSource/retrieval. Browser and A2UI corpus adapters remain planned. The run adapters and their supported operations are listed in [the API reference](../reference/api.md). Native AgentSpec, `pkg/call` and human-reviewed publication remain authoritative. See [the corpus and workspace design](../rfcs/0003-conversation-first-delivery.md#proposed-corpus-model).
- Source lifecycle storage and publication safety
  - Durable bounded refresh attempts, atomic last-good copies, failure causes and stale stop rules are implemented in `pkg/knowledge`. Native Drive/Notion boundaries, per-reader references, lifecycle APIs, selected resources and recorded dependencies use the existing tenant and project checks. Project visibility does not grant upstream file access. Provider collection and private current-reader queries remain separate; retained external source history cannot be published raw. Transport, persistence, HTTP and UI fixtures exist; source-access and full Go race regressions pass; final browser/CI verification is pending. Live provider-account trials remain unverified. See [sources.md](sources.md).
- Knowledge retrieval inside a run: an agent's declared sources ground each turn in its tenant
  - Built for authored local collections through BM25, with trusted evidence bound to model input. External retained collections do not enter automatic grounding; provider access requires the explicit private current-reader source tool. SDK vector/graph composition remains planned, not a hidden fallback. See [sources.md](sources.md) and [the conversation-first design](../rfcs/0003-conversation-first-delivery.md).
- Knowledge sources inherited down the project tree: a project, the workspace included, names at most 8 of the workspace's knowledge sources, and a run filed in it is grounded in them and in those of every project above it, nearest first, each once, at most 16, besides its agent's own. `GET`, `PUT /api/v1/projects/{name}/knowledge`. The Platform document's `knowledge`, on the workspace and on each project, is the file's when set
  - Built and tested. Pinned in the run's tag at admission (`_humagen.sources`, a key orchestration keeps out of the prompt) and added by Humagen's executor seam (`callExecutor.resolve`) to the request's copy of the pinned revision's `Sources` before orchestration's knowledge hook reads them; orchestration's one part is keeping a `_` key out of the prompt (orchestration#43). A run in a sub-project is given its parent's sources and never a sibling's or a child's, and a caller cannot name its own (`TestARunIsGroundedInTheKnowledgeOfItsProjectAndThoseAboveIt`); a called run is given its root's (`TestACalledRunIsGivenItsRootsKnowledge`); a housekeeping run none (`TestAHousekeepingRunIsGivenNoKnowledge`). A run keeps what it was accepted with across a change to its projects and a restart, on memory and on Postgres (`TestARunKeepsItsKnowledgeAcrossAnEditAndARestart`). Naming takes an owner and `knowledge:read`, and only sources the workspace has, and a reader without `knowledge:read` is shown no source's name, in the knowledge route, the project's record or its history (`TestAProjectsKnowledgeIsNamedByOwnersAndShownToWhoReadsKnowledge`, `TestNamingAProjectsKnowledgeTakesKnowledgeRead`); a hidden project's answers as a missing one's (the confinement sweeps). The console shows them on a project's Context tab, in a Knowledge section: an owner with `knowledge:read` picks from the workspace's sources, everyone with it sees what runs there are grounded in and where each comes from, a list the file sets turns read only, and a reader without it sees no section (the `knowledge:` tests in `apps/console/src/projects.test.tsx` and the `the Context tab` knowledge tests in `apps/console/src/projects.dom.test.tsx`). Deleting a source a project names is refused, naming the projects the caller can see; a project hidden from the caller neither holds it up nor is named (`TestASourceAProjectNamesIsNotDeletedFromUnderIt`). The pin is a private key of the tag (`_humagen.sources`), which orchestration keeps out of everything a model is sent (`TestARunIsGroundedInTheKnowledgeOfItsProjectAndThoseAboveIt`)
- Skills and mention kinds: a project, the workspace included, declares at most 32 skills (named instructions: a SKILL.md's name and description, an argument hint, instructions of at most 8,000 characters), and a message posted in it names one with `$<name>` or `@skill:<name>`; it can name its project's and every project's above it, nearest first, never a sibling's or a child's. The runs the message starts are told to use them, and a console message that names a skill and tags no agent asks the agents available whether to join, each that joins told to use it (`startsForSkills`), unless posted only; a client's message is answered by its default with the skill (`TestOnASurfaceASkillIsAnsweredByTheDefault`). A skill nobody on the chain declares refuses a console message with 400 before anything is posted. `@<kind>:<name>` resolves the kinds the Platform document declares (`workspace.mention_kinds`: experts, skills, a role, or people) besides the built-in `sme` and `skill`. `GET`, `PUT /api/v1/projects/{name}/skills`; `GET /api/v1/skills?project=`; `GET /api/v1/mentions?project=[&kind=&q=]`. The Platform document's `skills`, on the workspace and on each project, is the file's when set
  - Built and tested. The grammar reads `$` only before a whole skill's name, so `$5` and `$PATH` stay text, and, in a message posted through the API or the console, `/` at the start or after a space before a whole skill's name that is on the chain, so a path or a slash that names no skill stays text (`TestASlashCommandNamesASkill`, `TestSlashCommandsCostBoundedLookups`, `TestASlashCommandIsPinnedAsItsSkill`); Slack and GitHub keep their client's commands, at most 4 skills a message, each looked up once (`TestSkillsAndMentionKinds`, `TestSkillsAndKindsCostBoundedLookups`). Pinned in the run's tag when the message is accepted (`_humagen.skills`, with the instructions, a private key orchestration keeps out of the prompt and of what a run stopped before it starts records) and put ahead of the turn by Humagen's executor seam (`callExecutor.resolve`), which takes the key out of the request's copy of the meta so orchestration does not write it into the prompt (`TestASkillAMessageNamesIsPinnedAndToldToTheAgent`); admission drops it from every tag but a root run the platform's API raised, so no other origin, caller or calling agent can add instructions (`TestOnlyAPersonsMessagePinsSkills`). A Slack client's command named for a skill uses it, answered by the default as before (`TestASlackCommandNamedForASkillUsesIt`). A role kind notifies the role's holders in one shared mention, and is refused in a private thread they cannot read (`TestAMentionKindResolvesAsItSays`, `TestARoleIsNotToldInAPrivateThread`); in a private thread an expert tag tells only the experts taking part, invites none, and says the others were not told (`TestExpertsAreToldOfAPrivateThreadOnlyWhenTheyTakePart`, on memory and Postgres). A retry keeps a client command's skill (`TestARetryKeepsACommandsSkill`). A run started with `POST /api/v1/runs` is given the skills its message names by the same grammar and lookup, the published revision only, and an unknown or unpublished name answers 400 with nothing started; tags of agents and people in it stay text (`TestARunIsGivenTheSkillsItsMessageNamesAsAThreadMessageIs`, `TestParseSkillsReadsOnlyTheSkillsATextNames`). Completion is by prefix, at most 20, people only with `people:read` (`TestMentionKindsComplete`); a hidden project answers as a missing one on every route (`TestAProjectsSkillsAreDeclaredByOwnersAndListedWhereTheyAreSeen`, the confinement sweeps). Kept on memory and Postgres (`TestSkillsSurviveARestart`). Only the project's own record keeps the instructions; a project's view, list and history carry each skill's name, description and hint (`TestAProjectsViewAndHistoryStaySmallWithLargeSkills`, `TestAChangeRecordsSkillsWithoutTheirInstructions`). An answer or an inbox reply that names a skill starts no run (`TestAReplyThatNamesASkillStartsNothing`). Not built: skills read from SKILL.md packages on disk. The console completes `$` and `@kind:` from these routes (see the console landing row)
- MCP servers as tool providers: declared per workspace in the spec (`tools`, kind `mcp`, over HTTP or stdio), or by a program with `humagen.WithToolProvider`, recorded at start with the tools accepted from each pinned by schema hash, and granted to an agent as `mcp:<name>` or `mcp:<name>:write`. A provider is reached with one shared credential (`credential_scope: shared`, the default), a reference read when a session opens, or with the credential of the person a run acts for (`credential_scope: person`), on orchestration's `mcptools.Grants` with Humagen as its `PersonResolver`. A person-scoped provider names no shared credential, is seeded from each tool's declared form since it is not dialled at start, and a person with no credential gets no tools from it while the agent is told they have not connected one
  - Built on orchestration's `toolprovider` and `mcptools` (per-person credentials since orchestration v0.22.0). The spec's documents are tested, and agents are run against a fake MCP server over streamable HTTP: two people each reach one provider with their own credential, one by reference and one by stored value, on memory and on Postgres 16; a person with none, a run for nobody and a machine's own run reach nothing, including after a provider moved from shared to person, whose old credential is never sent again; each token stays out of answers, run events, model requests and the log (`internal/platform/credentials_test.go`). The records are in memory and made again at each start, unless a program passes `humagen.WithToolProviderStore`. Two people in one thread can be offered different tools. MCP and turn-specific tools follow the stable tools. Anthropic cache markers let the stable tools retain their cache when the offered tools change. Not run against a real MCP server
- Prompt caching: on the native runtime, authorized channel and memory layers form a separate block ahead of personal context, skills and the request. Anthropic marks its end when the selected model supports cache markers. Retrieval and the thread journal omit these per-turn layers. The room's transcript continues to use each reader's filtered view and summary checkpoints.
- Who a run acts for: the actor's `user` on the run's record, set when it is accepted. The signed-in person for the console and the API, and for Run Now when they wrote what the schedule runs (whoever last changed its text, or its creator, unless someone else has since chosen its agent or its project), else nobody; the mapped person for a surface's `act_as`, and for a message the Slack app posts for them into a Humagen thread, as for any message; for a Slack connector's run the one person the team's enabled Slack clients map the Slack user to. A machine as itself, a schedule on its own clock, an eval, housekeeping and a called agent act for nobody, and a trigger's tag cannot name anyone
  - Built, tested: the Slack app's run for a mapped Slack user reaches the tool with that person's credential and its own run with nothing (`TestTheSlackAppsRunsActAsTheMappedPerson`), Run Now acts for the presser only on words they wrote (`TestRunNowActsForThePresserOnlyOnWordsTheyWrote`), a Slack connector's run acts for the mapped person and an ambiguous mapping starts none. A called agent acts for nobody: it gets no tools that act as the person who started the tree, even with `person_tools`, called directly, nested or in the background (`TestOnlyAPersonsOwnRunUsesTheirTools`, `TestACalledRunGetsNoneOfItsCallersPersonTools`, `TestACalledRunWithAnUnreadableRecordGetsNoPersonTools`), so the entry agent holds `person_tools` itself (`TestTheEntryAgentUsesThePersonsPluginsAndEachWriteWaitsForThem`). GitHub runs act for nobody, as no client maps GitHub logins
- A person's own tool credentials (`pkg/credentials`): `GET /api/v1/me/credentials` (`runs:read`), `PUT` and `DELETE /api/v1/me/credentials/{provider}` (`runs:write`), and Your connections in the console (`/connections`). A client's machine lists, connects and disconnects them for a person its people map names, with `act_as_client` and `act_as_user`, the person holding the route's permission themselves (as `/agent connections` in the Slack app does, `TestSlackConnectionControlsActOnlyForTheirMappedPerson`); another machine, or a person the client does not map, is refused. A reference (`env:`, `keychain:`, `op://`) only the person's own under the starts the operator lists for the workspace (`person_refs`, each naming its person with `{subject}`, no two sharing a place), of which only the reference is stored; a value only where the workspace allows it (`workspace.person_credentials.values`), stored in the secrets store client secrets are kept in. At most 64 per person
  - Built, tested: the store against memory and Postgres 16 with a restart and a failed write, a platform restart on both (`TestThePlatformSurvivesARestart`), the routes in the contract test (a stored value never appears in a response), a person refused another's reference (`TestNobodyConnectsAnotherPersonsReference`), and the page's parts as static renders. A value is not encrypted by humagen: with `-state=postgres` it is in the database as written. Nothing is listed in `person_refs` by default. The page was not checked in a browser
- Tools that act as a person through Slack and GitHub themselves
  - Not built. Slack and GitHub credentials are held per client, see above: the surfaces' own actions and deliveries use their client's token, whoever the run acts for
- OAuth to third parties
  - Built: encrypted actor-bound OAuth with PKCE, public discovery, DCR or issuer-bound registered clients, rotating refresh leases and exact API audiences. Native Drive/Slack/BigQuery consent remains separate from MCP. Connections projects actual scopes, visible configured uses and persisted access observations. Confirmed credential rejection requires reconnect and raises owner attention. Offline boundary/race/DOM tests cover these paths; live provider consent remains unverified. See [Connections](../reference/connections.md).
- Schedule delivery: where a scheduled run's answer goes, set as `deliver` on the schedule and pinned on each run it raises
  - Built for `deliver: inbox` and `deliver: project`. Inbox: a completed run's answer is sent to the schedule's creator as a result only they see, from the clock or a person's run now (`TestAScheduledAnswerReachesItsCreator`). Project: see the recaps row. An answer of NONE sends nothing. A run now that acted for the person who pressed it, and whose answer may hold what their own credentials reached, is delivered to them alone, never posted, held for the owners or sent to someone else who created the schedule (`TestAScheduledAnswerThatMayHoldAPersonsCredentialIsTheirsAlone`). Slack, email or another system: not built, needs connections
- Scheduled agents in projects (recaps): a schedule with `deliver: project` posts each answer in its project as an announcement from the agent, the first line its subject and the run linked; `agent_posts` (`publish` or `review`, review by default at the workspace and in company projects) holds it instead as a draft addressed to the project's owners, who publish it (posted from the agent, recording who approved it) or discard it. `project_changes(days, section)` reads the run's own project and the projects below it (the work open now first, then runs by agent and project, threads started and settled, announcements, files published, notes kept, schedules created or changed, the projects' own record changes; 50 rows a section, 32 KB in all), and `runs_summary(project)` counts a subtree; both are granted to `humagen-analyst`. File-managed schedules (`projects[].schedules`, `agent_posts`), the project's Schedules tab and Add Weekly Recap
  Omit the optional `section` for a full recap. Pass `open_work` to read
  only current assignments and outstanding next actions, regardless of age.
  Other sections are `runs`, `threads`, `announcements`, `files`, `notes`,
  `schedules` and `projects`. A section never changes the project scope.

  - Built, tested: a team project's post reaches exactly its members, NONE posts nothing, a draft is shown only to an owner and a member cannot publish it, publishing twice posts once, a post past 20 a day or 20 open drafts goes to the schedule's creator saying why (`TestARecapIsPostedInItsProject`, `TestAReviewedPostWaitsForAnOwner`, `TestARecapPastTheDailyLimitReachesItsCreator`), `project_changes` reads only its subtree and names an agent whose home changed only when everyone the recap reaches may read it (`TestARecapNamesOnlyTheAgentsEveryoneItReachesMayRead`), and names each person by what the platform calls them, never by a subject that holds an address (`TestARecapNamesPeopleAndNeverAnAddress`), a file schedule is the file's (409 on a change or delete through the API, released when it leaves the file, its agent available in its project or the start fails). A schedule in the file cannot deliver to an inbox: it has no creator. A recap at the workspace has no `project_changes`, which needs a project
- Call tool inside the sandbox
  - Not built. Calls are made through the API
- Session repositories in the sandbox: each repository a session chose is checked out read only into its runs' instances at `/project/repos/<owner>/<name>`, at the default branch's head or a pinned branch, tag or commit (`owner/name@ref`), through a token the workspace's GitHub App mints for that one repository with read permissions alone ([reference](../reference/github.md#a-sessions-repositories-in-the-sandbox))
  - Built: the Humagen SDK's `CheckoutAPI` (archive at a full SHA, bounded, links and special files skipped), `github.RepoToken` and `RepoReader`, `pkg/checkouts` (the per-commit cache on the server's disk), `internal/platform/repo_checkout.go`, `repos` on the run's record and in the sandboxes view, and each repository's state on the Environment panel's repository row. Tested: the commit and the pinned ref are in the instance and a repository no client reads is refused with no token minted for it (`TestASessionsRepositoriesAreCheckedOutIntoItsRunsSandbox`); the token is in no file of the instance, the run's record, the shell's description or the log (`TestACheckoutsTokenIsNeverInTheSandboxTheRecordOrTheLog`); a commit is downloaded once, a retried attempt keeps its commit and a new run takes a moved branch's head (`TestACommitIsDownloadedOnceAndARetryKeepsItsCommit`); a failed download and a personal-token client are recorded with a fixed reason while the error stays in the log, and a fork's commit pinned by SHA is refused (`TestAFailedCheckoutDoesNotStopTheRun`); the production client path through the egress guard and a 302 to codeload.github.com (`TestARepositoryReaderChecksOutThroughTheGuardAndCodeload`); the cache charges blocks and inodes, counts fills in flight, caps concurrent fills, keeps each workspace to its share, refills for a waiter whose filler gave up, and holds its directory for one process (`pkg/checkouts`); a pull request's ref is refused (`TestASessionPinsABranchTagOrCommitAndNeverAPullRequest`); a token is asked for one repository with read permissions and refused when wider (`TestARepositoryReaderHoldsATokenForThatRepositoryAlone`, `TestATokenWiderThanAskedIsRefused`). Not tested: a checkout against the real GitHub API, or into a docker instance on a remote daemon, where each file is one `docker exec`. Open: a person's own command in the session's terminal gets no checkout; the file tools read only the working directory, so an agent reads a checkout through the shell
- Workspace images: a workspace's administrators add images from the registries the deployment allows (`sandbox.docker.image_registries`), each checked when added (pulled with the workspace's own credential or none, pinned to its digest, started once), and a session runs the one chosen for it ([spec](../reference/spec.md))
  - Built: `pkg/images`, `internal/platform/images.go`, the pull in `internal/app/image_puller.go` and the docker sandbox's Leaser in `internal/app/image_leaser.go`, Settings, Images and the image picker beside the composer. Tested: the registry allowlist, and that an image from a registry taken out of it is not pulled at start, offered, kept warm or run, shows as failed with the reason, and is back unchecked when the registry is; a pull through the real docker CLI against a daemon that records what it was sent (the machine's Docker logins, credential helpers and `DOCKER_AUTH_CONFIG` never reach it); the pull places (three at once, two of one workspace, a check timed from its place); a check again that keeps a ready image on its last good digest whether it runs, fails or passes; a check a dead process left, or one a server was stopped in the middle of, started again by another, and started once however many processes look (this holds while the servers' clocks agree to within about a minute: a check beats every 20 seconds and is dead after 90 by the reader's clock, so past that a live check is started once more on another server, and the later result is kept); that the sweep and a warm change never read every workspace's images at once (the sweep pages a directory of the workspaces with images, 1,000 at a time and 10,000 at most, with a warning past that, and reads one record of at most 20 images for each; a warm change reads its own workspace's); the reasons a failed check shows and what stays in the log; and, on the Humagen SDK's real pool with its local driver, that only images marked warm (three a workspace) have idle instances and that unmarking or removing one destroys them. Not tested: a pull, a private image or a warm container against a real Docker daemon or registry. Open: the pulls the server makes never use the machine's Docker logins, but an instance started on a sandbox host that lacks its digest (another replica's daemon, pruned images, a failed pull at start) is fetched by `docker run` with the machine's Docker configuration, which can fetch only a digest the workspace's own pull already resolved (follow-up in the Humagen SDK: `--pull=never`, or a configuration of its own, for instance starts); idle warm instances grow with the number of workspaces (three warm images times `warm` times two shapes each) with no deployment-wide cap; server replicas whose sandbox hosts are different Docker daemons each pull a workspace's ready images only when they start, so an image added afterwards is on the host of the replica that checked it until the others restart; a session called from a session in a workspace image runs in the default image, not its caller's
- GitHub sessions: a mention on a pull request or issue opens one session, keyed `github://<owner>/<repo>/pull/<n>` (or `issues/<n>`) and the agent that answered first, and later mentions there continue it whatever the head commit ([GitHub sessions](../reference/github.md#sessions))
  - Built: `internal/platform/github_sessions.go`, called from `Invoke` for every GitHub run the connector raised on an issue or pull request. The session is private to the people the client maps the askers' logins to (`github.people`), filed where the run is filed, on the client's surface so its corpora are a GitHub thread's, and delivery to GitHub is unchanged. The console's Sessions table says GitHub in Where and links to the pull request or issue. Tested in `internal/platform` (`TestAGitHubPullRequestIsOneSessionForThePeopleWhoAsked`, `TestAnUnmappedGitHubLoginAddsNobodyToTheSession`, `TestAGitHubCommentThroughTheConnectorOpensItsSession`) and `apps/console/src/sourceLink.test.ts`. Runs from before this are filed by `humagenctl migrate sessions` (below); automation and automatic-review runs are not filed
- Linked accounts: each person links their own GitHub account (the GitHub App's user authorization) and Slack account (Sign in with Slack) in the console, under Connected accounts, which records who they are on that surface, and a GitHub or Slack user then acts for the person who linked them, with no people map needed ([connections](../reference/connections.md#accounts-a-person-links)). `humagenctl slack manifest -redirect-url` adds the Slack app's redirect URL and the user scopes `openid` and `profile` to its manifest
  - Built: `pkg/accounts` (one record per surface user and one per person, written together at the versions read, tenant-scoped; GitHub by numeric user id, Slack by user and team), `internal/platform/linked_accounts.go` on the connection consent flow (`pkg/connectionauth` `BeginBound` and `CompleteIdentity`: a one-use state for the person, the provider and the browser that began it, which a callback from anywhere else ends, PKCE, GitHub's account choice, one read of `GET /user` or `openid.connect.userInfo`, and no token kept), `GET` and `DELETE /api/v1/clients/{id}/accounts` for administrators, and `ConnectedAccounts` and `LinkedPeople` in `apps/console/src/ConnectedAccounts.tsx`. A link begins, completes and is disconnected only in the person's browser session; a bearer token and a call an agent or the MCP endpoint dispatched are refused. Off unless `connections` and the surface's OAuth client are configured; a client id with no secret stops the server. Tested in `pkg/accounts`, `internal/platform/linked_accounts_test.go` (state mismatch, another person's or workspace's state, a spent state, identity failure, no token kept, one person per user, unlink, a Slack team no enabled client serves, administrator unlink), `internal/httpapi` (`TestAnAccountLinkIsBoundToTheBrowserThatBeganIt`; the admin list and unlink, 403 and 404 for another workspace), `internal/app` (`TestAccountLinkingIsOffUntilAllOfItIsConfigured`) and `apps/console/src/connected-accounts.dom.test.tsx`. Reading links: whom a GitHub or Slack user acts for is the person who linked them, then the client's people map for a user nobody linked, then nobody (`internal/platform/surface_people.go`: `linkedPerson`, `githubPerson`, `slackPerson`, `actsFor`). A link is checked when it is read: its person is still in the workspace's directory, on GitHub the policy grants their subject `runs:write` (a link never widens trust: asking, resuming an automatic review, approval trust), and on Slack an enabled Slack client still serves its team; a link that fails acts for nobody, the map is not read in its place, and no run starts for nobody. Links keep acting when linking is turned off, until removed. A link and a map that disagree act for the link and are logged. Every reader of the map reads links: the GitHub and Slack connectors (`surfacePerson`, `slackSender`, `GitHubAskerLinked`), GitHub session people, review trust and co-author addresses (`mappedAsker`, `reviewPeople`), the Slack app's `act_as` (`answerer`, session audiences, `reportsMember`), Slack mentions (`slackPeopleOf`), surface notices, requester names, `humagenctl migrate sessions`, the start note and the server-started Slack app's record, which is kept with no `people`. `apps/slack` reads one sender's link from `GET /api/v1/clients/{id}/accounts/{account}` and says how to link only while the client's `account_linking` is on, and to its own team; surface notices page through every link in the team. Linking records the person in the directory (`seeLinked`). An unlinked asker is told how to link once per conversation, kept 30 days and swept (`internal/platform/link_prompts.go`): a GitHub reply with no address, a Slack ephemeral message with the console's address to the client's own team only. The identity token is revoked after its one read (`connectionauth.Provider.Revoke`), and a refused revocation is logged without the token. Tested in `internal/platform` (`TestALinkedAccountDecidesWhoASurfaceUserIs`, which replaced `TestALinkedAccountLeavesWhoASurfaceUserIsUnchanged`; `TestALinkedGitHubUserActsForItsPersonWithNoMap`, `TestALinkAndAMapThatDisagreeActForTheLinkAndAreLogged`, `TestALinkForARemovedPersonOrAnotherWorkspaceActsForNobody`, `TestASlackLinkActsInItsTeamWhileItsClientIsEnabled`, `TestLinkingRecordsThePersonInTheDirectory`, `TestAGitHubSessionsPeopleComeFromLinks`, `TestAnUnlinkedGitHubAskerIsToldHowToLinkOnce`, `TestAnUnlinkedSlackSenderIsToldHowToLinkOncePerConversation`, `TestTheIdentityTokenIsRevokedAfterItsRead`, `TestALinkGrantsNothingPastThePersonsRole`, `TestTheLinkNoteNamesTheConsoleOnlyToTheClientsTeam`, `TestLinkNotesExpireAndAreSwept`, `TestARefusedRevocationIsLoggedWithoutTheToken`, `TestTheGitHubRowWarnsWhenTheSubjectMayNotStartRuns`), `apps/console/src/connected-accounts.dom.test.tsx` (the GitHub row's warning, `asking_needs_grant`), `pkg/accounts` (`TestPageWalksEveryLink`), `internal/httpapi` (`TestAnAccountLinkIsBoundToTheBrowserThatBeganIt`: one account by id, `account_linking`), `pkg/clients` (`TestALinkedGitHubUserAsks`), `internal/app` (`TestASlackAppThatMapsNobodyActsForNobodyUntilPeopleLink`) and `apps/slack/src/deny.test.tsx`. Not built: Humagen removes nobody from the directory, so a person who left keeps acting through a link until an administrator removes it. Not tested: a real GitHub or Slack consent, revocation against the real GitHub and Slack APIs
  - Draft PRs requested from Slack or the console check repository write access against the linked GitHub user ID. The GitHub client still needs its repository grant and approval policy. Personal tool setup skips an unavailable server while keeping approved tools from healthy servers. Slack directs the connection alert recipient to Connections. See [GitHub writes](../reference/github.md#separate-fix-pull-requests) and [Slack alerts](../reference/slack.md#questions-a-run-waits-on).
- Filing past work into sessions: `humagenctl migrate sessions` files each GitHub run a mention started before GitHub sessions in its pull request's or issue's session, as a mention files it now, dates each session from its runs (and redates one an earlier run dated when it ran), adopts each conversation from before sessions that names one agent as that agent's session under the id it has, and is a dry run unless `-apply` ([upgrading](../guides/upgrading.md#filing-past-work-into-sessions))
  - Built: `internal/platform/session_backfill.go` (it opens the session through `githubPlace` and `openGitHubSession`, adds the askers the client maps now, binds the owner's runs to the record in the order they were asked (`sessionstate.Store.BindRunsInOrder`), and leaves a place a second client on the repository would hold), `runs.Index.Refile` (`pkg/runs/refile.go`, which moves a conversation's runs, turns and summary into another), and `internal/app/migrate.go`, which builds the clients the server's environment configures with serve's own `seedClients` before it backfills, since they are never stored. Tested in `internal/platform` (`TestBackfillFilesPastGitHubRunsInTheirSessions`, on the in-memory store: a dry run writes nothing, an apply files what the dry run said, a second apply writes nothing, and nobody reads a run they could not read before; `TestBackfillLeavesWhatItCannotFileAndKeepsTheLatestRunLatest`: two clients on one repository, a run in another project, a newer run bound already), `internal/app` (the command refuses the in-memory store and a store with no runs, and its dry run over seeded records writes nothing, names the store and warns of a client with no people map; with `HUMAGEN_GITHUB_PEOPLE` set and no stored client, it attributes the run to the mapped person and warns of nothing) and `pkg/runs` (`TestRefileMovesAConversation`). Conversations from before sessions (a `th-` thread, a Slack thread or direct message among them): `backfillThreads` and `adoptionOf` in the same file, `threads.Store.Adopt` (the record gains its session and its one agent, and keeps its id, project, channel, visibility, participants, surface and times), `sessionstate.Store.Adopt` (a session record under the conversation's id, and an alias from its key's id, which `Open` follows), and `threads.SessionParent`, by which a child of an adopted session finds its parent. A conversation is adopted only when everyone who reads it reads its agent (`Available`, and on a surface a platform agent, since the client's machine reads with no role in a project); a Slack reply in an adopted thread, and a message sent with a ref that names its place, neither change its participants nor keep an audience for it (`StartSurfaceSession`, `rootAt`), and the same holds while an adoption is half done; a conversation that changed while it was read is left and the session record written for it removed (`sessionstate.Store.Unadopt`). Tested in `internal/platform` (`TestBackfillAdoptsConversationsForTheReadersTheyHad`: private, shared, in a channel, a Slack channel thread, a Slack direct message, and each kind that is left, read before and after as an administrator, two members, a person with no role, the client's machine and two people of another workspace, as a conversation, by its runs, as a session and in the list of sessions, with a dry run that writes nothing, a second apply that writes nothing, and another workspace's records unchanged; `TestAnAdoptedConversationIsAnsweredAsASessionUnderItsOwnID`: the old id reads as the session with its old messages and runs, a new message is answered by its agent and bound to the session, a Slack reply reaches it; `TestBackfillFinishesAStoreAnApplyLeftHalfDone`; `TestBackfillLeavesWhatCannotBeASessionWithTheReason`, each kind that is left and an archived one that is not listed; `TestBackfillLeavesAConversationThatChangedForTheNextRun`; `TestAMessageNamingAnAdoptedPlaceChangesNobodyWhoReadsIt`; `TestAChildOfAnAdoptedConversationIsReadByItsParentsReaders`; `TestBackfillReadsOneWorkspaceWithinBounds`), `pkg/threads` (`TestAdoptKeepsEverythingButTheSessionAndItsAgent`) and `internal/wire/sessionstate` (`TestAdoptRecordsASessionUnderAConversationsID`, `TestUnadoptRemovesAnAdoptionThatBindsNoRun`, on both stores). Not built: adopting a conversation that names no agent or several, one whose agent some reader does not read, a fork or a continued import, and a thread on a surface other than Slack; each is listed with its reason and left. An adopted Slack thread keeps the people it had and does not follow its Slack conversation's members, as a session Slack starts now does. Not tested: a run against the production database; the console and the Slack app against an adopted conversation. Open: the console tells a session from a conversation by an id that starts `s_` (`apps/console/src/api.ts`, `Chat.tsx`, `SessionDetails.tsx`, `recents.ts`), so it lists an adopted conversation among sessions and still reads and posts to it through the conversation routes, and `answerLink` gives no link to an answer in one
- Journaling each request as it was asked: `humagenctl migrate journal` rewrites each request the thread journal holds with the passages its turn retrieved to the request as it was asked, as the Humagen SDK's runtime journals it from v0.52.1, which humagen pins, and is a dry run unless `-apply` ([upgrading](../guides/upgrading.md#journaling-each-request-as-it-was-asked))
  - Built: `sessionstate.Journal.MigrateRequests` (`internal/wire/sessionstate/requests.go`: a tenant's `e:` records a page at a time, every record of an entry written together at the versions read, a thread holding a run that has not ended left, and with `-apply` the threads holding one read again just before each entry is written), `wire.RunRequestOf` (`internal/wire/asked.go`, the request as it was asked computed from the run's ledger input with `event.Render` and `event.RequestText`, since the Humagen SDK does not export it), `Platform.StartJournalMigration` and `JournalMigration.Migrate` (`internal/platform/journal_requests.go`: runs read from the ledger; the threads of runs not ended read from `ListPending` once for every tenant and again before each write, each run read once; a run not ended whose input cannot be read leaves the tenant the run index holds it in, or every tenant when it holds it in none) and `internal/app/migrate_journal.go`. Tested in `internal/app` (`TestMigrateJournalRewritesRequestsToTheRequestAsItWasAsked`, on the in-memory stores: a dry run writes nothing, an apply rewrites every record of an entry with passages with and without trigger context, leaves a request already as asked, an unmatched one, the answers, another tenant and a thread with a run not ended, which a later apply rewrites once it has ended, a second apply writes nothing, and the output never holds an entry's text; `TestMigrateJournalReplacesAnUnmatchedRequestWhenAsked`; `TestMigrateJournalRefusesTheMemoryStore`; `TestMigrateJournalChecksAgainBeforeWriting`: a turn started after the runs were read leaves its thread; `TestMigrateJournalLeavesTheTenantOfARunItCannotRead`; `TestMigrateJournalLeavesATenantWhenARunItCannotReadIsFoundBeforeWriting`; `TestMigrateJournalReplacesOnlyARequestThatMayHoldPassages`: with `-unmatched replace`, a request whose run is gone is left when it is the request as asked, read from the run index, or has no blank line), `internal/wire/sessionstate` (`TestMigrateRequestsMatchesARequestOfAttachmentsAlone`, `TestMigrateRequestsChecksAgainBeforeWriting`, `TestMigrateRequestsReplacesOnlyWhatMayHoldPassages`) and `internal/wire` (`TestRunRequestOfReadsTheRequestAsItWasAsked`). Not tested: a run against the production database
- The session panel says where a session is attached: the Slack thread or GitHub conversation it started from, and the Slack posts and issues it made
  - Built: `attachedTo` in `apps/console/src/SessionSections.tsx`, worked out in the browser from the session's origin and the events its reader already receives, so it asks the server nothing more and shows nothing the session itself does not. Tested by `apps/console/src/session-attached.dom.test.tsx`. Open: a Slack or issue address found in any tool result counts as attached, not only one the session made; every Slack origin is called a Slack thread, a direct message included
- A remote sandbox driver: each run's instance started on a sandbox host, without Humagen holding the Docker socket (which is root on its host)
  - Built. `sandbox.docker.host` and `tls_dir` drive a daemon on another machine through sandbox's docker driver (pinned at a pre-release commit until sandbox tags it): the work directory is a volume there and the file tools reach it through `docker exec`. Tested by sandbox's conformance suite against a daemon reached through its endpoint, and here by spec and flag tests. Not tested against a real `tcp://` sandbox host from Humagen. The image now carries the Docker CLI (no socket)
- A Kubernetes sandbox driver: each run's instance as its own pod
  - Not built. The chart and the compose stack set `unisolated` explicitly
- Returning a subagent's answer to its caller
  - Built for a call made by tagging: the answer is the tool's result. A subagent that was stopped returns an error saying so, not its partial answer. A call made through the API is not returned to the caller's model
- Cancel propagation down a tree
  - Built through attached runs: each is asked to stop through the runtime, at the request and again when the runtime cancels the delegation it was waiting on, and keeps its own partial answer. Delegated runs are not touched
- Access intersection across a call
  - Not built
- `pkg/inbox`: one server inbox of messages with typed parts, per-person read state, paging, and a record of changes that rebuilds it
  - Built. Kept with `-state=postgres`: each change is written before it takes effect and replayed at start, and one that cannot be written is undone and not announced. Retention drops what was settled and its records (see the inbox retention row), so the record holds what is kept. A message's history (`GET /api/v1/inbox/{id}`) shows each reader what changed it for everyone and their own marks, never another reader's reads or hides, at most 100 changes, the newest kept (`TestAReadersOwnMarksStayOutOfAnotherReadersHistory`)
- What lands in the inbox: fired alert rules, failed runs no rule caught, proposed memories, reached limits, the answers of delegated runs, and published artifacts
  - Built. An alert and its message are one state: settling either settles both. An artifact's message is there to be read: a new version withdraws the message about the one before, and deleting a version withdraws its message (`TestPublishingTellsTheInbox`)
- Inbox templates: each message is laid out by its template (alert, approval, question, failed run, memory, limit, artifact, result, note), named by the server's kind or read from its parts (`messageTemplate`). The console's list puts what needs a person above updates, filters by kind with chips, and reads a message as an email does: subject, sender, then its parts, with Snooze and Dismiss in the header
  - Built, tested as rendered markup (`ui.test.tsx`) and checked in a browser through the gallery, dark and light, wide and phone width
- Resolving in the inbox: acknowledge, retry a failed turn, keep or discard proposed memories, raise a limit, dismiss, snooze
  - Built. Each needs the right for the thing it does, and a second resolve returns the first outcome. A retry acts for whoever the turn acted for, so a turn that acted for a person is retried only by them, and each person's retry is a run of its own. It asks the agent that answered the turn again, also when the turn tagged no agent, so a default changed since does not change who answers it (`TestARetryOfAnUntaggedTurnAsksTheAgentThatAnsweredForTheSamePerson`). It is filed where the conversation is, a retry of the first turn included, and it is refused when that agent is no longer available there (`TestARetryIsRefusedWhereTheConversationIsFiledOnceItsAgentIsNotAvailableThere`). The Slack app's Retry and Resume follow the same rule, and a console conversation offers Retry and Regenerate only on a turn that acted for the reader, or one they asked under their own name, with words of their own, before Humagen recorded whom a run acts for, and files a retry of its first turn in the conversation's project (`apps/slack/src/app.test.tsx`, `apps/console/src/chat.dom.test.tsx`). Anyone else reading a person's failed turn in the inbox is told only that person can retry it, and is offered no Retry (`ui.test.tsx`). A proposal for a project's notes needs what the project's memory routes need: `projects:write` and owning the project, and `projects:govern` as well for the workspace's and a company project's. Retrying a failed turn filed in a project also takes a member of it, as starting one does, so a viewer is not offered Retry
- Approve, deny, choose and reply parts for a run waiting on a person
  - Built. Raised from `lifecycle.parked`, answered through `runtime.Answer` from the inbox, the run, or Slack, each action needing `runs:write`, and settled in place when the run resumes, expires, stops or ends. A choice or reply in a run that uses the credentials of the person it acts for, or that such a run called, is addressed to and answered by that person alone, also when it asks the project's experts, and anyone else approves or denies its calls only as asked, without an edit or a note (`TestOnlyThePersonARunActsForAnswersWhatItAsksWithTheirCredential`, `TestAnApprovalCarriesNoOneElsesWordsToAPersonsCredential`, `TestAnApprovalCarriesNoOneElsesEditToAPersonsCredential`, `TestACalledRunIsAnsweredByThePersonWhoseCredentialsItsCallerUses`, `TestAnExpertDoesNotAnswerARunCalledByOneWithAnotherPersonsCredential`). When the spec's `answerers`, or a called agent's, leave that person out, nobody may answer, and the run waits until the question expires or the run is stopped (`TestAnswerersThatLeaveOutThePersonLeaveNobodyToAnswer`, `TestACalledAgentsAnswerersThatLeaveOutThePersonLeaveNobodyToAnswer`). This covers what a run is answered, not what a later turn reads: the next turn of the conversation is sent earlier turns and their answers, whoever asked or answered them, in a transcript that does not say who, so someone else's reply to an earlier turn that reached no person's credential reaches the person's tools when they continue. Shown by the shared adapter as Humagen's cards on the run and in the inbox alike, with a parity test per kind
- Messages addressed to one person, one role, a project's members or its owners
  - Built. Questions are addressed to the principals and `role:<name>` entries that may answer, never to the requester of an approval, and a mention to the person a message tags, or the role an expert entry names. An announcement is addressed to `project:<name>`, which reaches the members of the project and of every project below it, and a proposed project note to `owners:<name>`, which reaches whoever owns the project; both are decided from the tree at each read, so a revoked membership hides them at the next one. The event stream carries a notice only to a reader the message is for. Every other kind still goes to everyone who may read it
- Project inboxes and announcements
  - Built. A project's inbox is every message filed in it (`GET /api/v1/projects/{name}/inbox`, with its sub-projects on request), read by everyone who can see it. An announcement is one broadcast message (`POST /api/v1/projects/{name}/announcements`, by the role the project lets announce, owner by default; at most 20 a project and 200 a workspace a UTC day, counted under the inbox lock), which each reader hides ("Hide for Me") or snoozes for themselves and brings back ("Show for Me", `POST /api/v1/inbox/{id}/unhide`, with `hidden` on the message saying the copy is set aside for them alone), rebuilt on replay and kept out of everyone else's history of it, which whoever posted it has read from the start, and which its author or an owner withdraws for everyone from the message, recorded with who, whether or not they hid it first. Whatever a project's inbox shows a reader they may open, mark, snooze and hide through the inbox's own routes, a viewer who is not a member and a member who muted it included, and they are still not sent it. `Platform.Announce` is the one way in, for people, for scheduled agents and for Humagen's release notes. Muted projects (`muted` in preferences) stay out of a person's own inbox and in the project's; the workspace is never muted. `GET /api/v1/inbox/count` adds `updates`, so announcements never grow the badge. `GET /api/v1/inbox?needs=true` pages what `open` counts, posted announcements left out before the page is cut and an agent's draft kept, which the Slack Home's Needs you reads, and `news=true` pages what `updates` counts, the posted announcements alone, which What's new on Home reads in the console and in Slack. The console opens a project on its Inbox tab and shows What's new on Home. A client's machine is shown its own client's delivery receipts in a project's inbox, as wherever it reads a message, and nobody else any. Posting from a scheduled agent and its drafts are in the Scheduled agents in projects row, and Slack delivery to a bound channel in the Slack and GitHub coworking in projects row. Tested in `pkg/inbox`, `internal/platform` and `internal/httpapi` (`TestAnAnnouncementReachesTheMembersOfItsProjectAndBelow`, `TestAnnouncementsNeverGrowTheBadge`, `TestHidingAnAnnouncementHidesOnlyTheReadersCopy`, `TestMutingKeepsAProjectsNewsOutOfOnesOwnInboxOnly`, `TestAProjectsInboxIsReadByEveryoneWhoSeesIt`, `TestWithdrawingAnAnnouncementOneHidWithdrawsItForEveryone`, `TestAReaderBringsBackWhatTheyHid`, `TestThePosterHasReadWhatTheyPosted`, `TestAnAnnouncementIsReadByItsAuthorAndAHiddenOneComesBack`, `TestNeedsLeavesOutBroadcastsBeforeThePageIsCut`, `TestNeedsAndNewsPageWhatOpenAndUpdatesCount`)
- Release notes in the workspace's inbox
  - Built. `workspace.release_notes: true` in the Platform document (off by default) posts the running release's `feat` entries, the Breaking and Features groups of the CHANGELOG.md the binary embeds (the module root package embeds it, `internal/release` reads it), in the workspace's own inbox as an announcement from Humagen (`From{system, humagen}`), keyed `release:<version>` and posted once (`inbox.Store.PostOnce`, checked under the inbox lock, whether or not it was withdrawn since or dropped by retention). The release tool files a breaking `feat` under Breaking alone and does not write an entry's type, so a breaking change of another type is posted too. The release is the version a release build stamps with `-ldflags`, else the module version Go records for Humagen, in Humagen's binary or in a program that imports it; `dev`, a local build and a pseudo-version post nothing, and so does a release of fixes alone. Tested on the release tool's real format in the embedded changelog, where 0.15.0's one entry is a breaking `feat` (`TestTheEmbeddedChangelogReadsAsReleaseNotes`, `TestAReleaseIsItsBreakingChangesAndFeatures`, `TestTheTextFitsItsLimit`), which version a build runs (`TestTheRunningRelease`), posted once across a withdrawal and a restart on memory and on Postgres 16 (`TestPostOnceNeverPostsAKeyTwice`, and `TestReleaseNotesArePostedOnceAcrossRestartsOnPostgres`, which starts Humagen five times on one database: off, on, on again, as a dev build and as a release of fixes), off by default, posted for a release of breaking changes alone, and nothing for a dev build or a release of fixes (`TestReleaseNotesArePostedWhereTurnedOn`), and read by everyone in the workspace, in What's new and the workspace's inbox, hidden by one reader for themselves and withdrawn by an owner (`TestReleaseNotesReachEveryoneWhoReadsTheWorkspace`). The Slack app catches up on a bound project's announcements each time its event stream opens, so release notes, posted before it connects, reach a channel bound to the workspace's general before that start, and a reply under their post starts a thread seeded with them, from Humagen (`TestAReplyToReleaseNotesStartsAThreadSeededWithThem`, `TestReleaseNotesSeedAThreadAsTheSpecSays`, `announce.test.tsx`, `room.dom.test.tsx`)
- Inbox retention and per-reader counts
  - Built. `workspace.inbox_retention` in the Platform document (`90d` by default, at least `7d`, at most 100 years, whole days or a duration) is how long a workspace's inbox keeps what was settled for everyone. At start and every hour, `inbox.Store.Retain` drops each message resolved, dismissed or withdrawn before the cut with no question a run still waits on, and every change about it, from memory and from the state store: a step deletes the records and writes the tenant's cut (the last id issued, and the keys of what was posted once) in one write of at most 5,000 operations including the cut, and the inbox changes only once it is written. A message with more history is named in the cut while later steps clear its remaining records; replay skips those records across an interrupted cleanup. Older broadcast keys are kept conservatively because their records do not distinguish ordinary posts from `PostOnce`. Nothing open or snoozed is dropped, nor an announcement open for anyone. No id is issued again and no `release:<version>` posted again, after a restart too; receipts and keys of what is kept still find it. `Count` (the badge and `updates`) is added up from counters kept as changes apply and rebuilt on replay: the open messages in buckets alike in kind, addressing and what they are about, each asked of the read rule once, less what each reader read or hid, plus the snoozes whose time came; it reads no settled message. Tested against a scan of every message over randomized raises, reads, hides, unhides, snoozes, resolves, withdrawals, receipts, broadcasts to projects a reader is in and not in, mutes, kinds a reader may not see and retention cuts, with a restart halfway and at the end, on memory and on Postgres 16 (`TestCountsAgreeWithAScan`, `TestACountAsksOnceForMessagesAlike`); what is dropped and kept, ids, receipts, keys and release keys across a restart (`TestRetentionDropsOnlyWhatWasSettledBeforeTheCut`); receipt reuse in delivery order across retention and restart (`TestRetentionRebuildsKeptReceiptLookups`); steps, a step that cannot be written, long histories across interrupted cleanup, empty inbox cleanup and legacy keys (`TestRetentionWritesInStepsAndAFailedStepChangesNothing`, `TestRetentionBoundsALongHistoryAcrossRestarts`, `TestRetentionFinishesAnEmptyInbox`, `TestRetentionKeepsLegacyPostOnceKeys`, `TestARecordedReleaseIsPostedOnceAfterRetention`); each workspace's own retention, the default and the least, at start and across a restart (`TestEachInboxKeepsWhatWasSettledForItsRetention`, `TestAStartKeepsEachInboxForItsRetention`, `TestAnInboxRetentionIsDaysOrADuration`). The inbox is still held whole in memory, and once a pass has cut the record, a build from before it cannot read it (docs/architecture/projects.md, Phase 9: retention)
- Alert delivery outside the console
  - Not built
- OTel export
  - Built. The [System spec](../reference/spec.md#opentelemetry) independently enables OTLP/HTTP traces for server requests and agent turn attempts. The native runtime reuses the Humagen SDK's model and tool spans. Tenant filtering, sampling, event markers and run ID correlation are configurable. Export sends only allowlisted trace metadata. The journal keeps the durable record.
- Evals that run on their own, on a schedule or on each revision
  - Built: leader-driven schedules, deterministic checks on ordinary completed runs, and sampled gates for agent/shared-prompt revisions. Recorded replay rechecks current person and source authority before admission and around each case. Builder scorecards require reviewed application and an explicit reason for a measured regression; incomplete checks fail closed. Isolated race tests cover gates, privacy, replay, prompt pinning, setup isolation, and structured review format. No model judge or live provider validation is claimed
- Model-graded evals
  - Not built, on purpose for now: every check is exact
- Email notification delivery
  - Built. Optional operator-configured SMTP with verified TLS, exact tenant/subject recipient mappings, current standing policy and read confinement. Personal opt-in and per-kind settings default off; digest and quiet hours are rechecked before retry. Independent durable email acknowledgments survive replay and use inbox retention. Consent uses a read version and private audited mutation; no mailbox is exposed by the API. See [email notifications](../guides/email-notifications.md). Tested through a real loopback SMTP relay and memory/Postgres delivery, replay, revocation and HTTP cases.
- Email connector and Jira wiring
  - Not built
- Remote execution nodes, peer connector
  - Not built
- `pkg/state`: one record store for Humagen's own stores, by namespace, tenant and key, in memory or in Postgres (one table, migrated by `OpenPostgres`), held to the `statetest` suite, with `Retry`, `Table.Update`, `Table.All` and a tenant directory (`state.Tenants`)
  - Built, tested against both backends on Postgres 16. Any number of processes may open one database: `OpenPostgres` takes no lock (`TestPostgresTakesNoLock`)
- Egress gate in sandboxes (RFC 0004, change 3, wired): the `egress` System slot (`none`, the default, or `gate`) runs sandbox's `isolate/egress` proxy in the server; each run's instance is granted the hosts its pinned `ceilings.egress` allows (default deny, opened only by `workspace.run`, narrowed by projects and the person), both compartments go through it (`humagen-sdk/orchestration/isolation/isolate`, `Config.Egress`), the grant is revoked when the instance is destroyed, and every decision is audited as `sandbox.egress`
  - Built. Tested under the race detector with the `local` driver and a real gate: a lease's commands get the gate's proxy variables over their own, a host it was not granted gets 403, an allowed host is reached, a released lease's token gets 407, a failed grant releases the lease, and decisions reach the audit log with their run (allowed as succeeded, refused as failed). `docker` joins the instances to the `--internal` network `egress.gate.network` and refuses a gate with no network or a loopback address; the path through a real daemon is covered by sandbox's own end-to-end test, not here. Not yet: credential injection (the gate supports it; nothing in Humagen grants injections), a host's ports beyond 80 and 443, per-agent narrowing, and the `unisolated` sandbox, whose host processes keep the host's network
- Consumer groups on the bus (RFC 0006, changes 2 to 6): a position and a publish lock per tenant in `bus.Postgres` (`orchestration_event_tenants`, `tseq`, filled for retained rows on migrate), `Bus.Consume` with a lease and a cursor per (group, tenant) on both backends (`orchestration_consumers` on Postgres), and egress (`egress.Group`), the platform observer (`platform.ObserverGroup`) and orchestration's dispatch (`dispatch.Group`) reading through one each. Dispatch keeps the runs it started per channel in `dispatch.Runs` (`orchestration_dispatch_runs` on Postgres), so a Slack session stop reaches a run another replica started
  - Built. `bustest.Groups` holds memory and Postgres to one delivery per group, takeover from the cursor after a member dies without releasing, resume after a released lease, and a lease per tenant; on Postgres two buses on one pool share a group, a publish to one tenant does not wait on another's lock, and a table from before positions is numbered on migrate. Two egress Engines (one bus, and two buses on one database) post each event once, and one that stops is taken over from its committed cursor; two dispatchers accept each event once, and a session stop reaches a run started before a failover. Delivery stays at-least-once: after a crash the next owner redoes what followed the last commit. Not yet: the observer's fold is not idempotent by `(run, seq)` (the stores side, RFC 0004 change 9), the chart still runs one replica, and egress still skips events older than 15 minutes, since a group seen for the first time starts at the oldest event retained
- Cross-replica watch notices: the inbox's and the threads' `Watch` on `pkg/notice`, relayed between processes by orchestration's `bus.Notices` (Postgres NOTIFY, `Backends.Notices`, set by `OpenPostgres`)
  - Built. `TestAChangeOnOnePlatformWakesAWatcherOnTheOther` runs two platforms on one Postgres: an inbox change and a thread started on one wake a watcher on the other (about 1 ms on a laptop, bound 5 s), and the platform that made the change tells its own watcher once. `bus.Notices` is tested across two pools on one schema, deaf to another schema and another topic, and refuses a notice over 2 KB; `pkg/notice` holds the send queue to its bound and drops rather than block. Lossy by design: nothing is replayed after a reconnect
- Clients on every replica: webhook clients (`pkg/clients`) seated on every process and kept in step through a change count (`clients.Generations`, read every 2s, and at once by a webhook or event no seat matches, at most every 250ms); a Socket Mode Slack app run under a lease per app (`leader.WithKey`, `WithDelay` to spread apps across replicas)
  - Built. `TestAClientChangedOnOneReplicaIsSeatedOnTheOther` runs two platforms on one Postgres: a Slack client created on one answers a signed webhook on the other at once, a rotated signing secret is verified there within the sync interval and the old one refused, and a deleted client is a 404 there. `TestALeaseIsHeldOnceAndTakenOver` and `TestLeasesSpreadAcrossProcesses` hold a key to one process at a time beside the leader, take it over when the holder stops, and give two processes one of two keys each; `TestASlackAppRunsOnOneReplicaAndMovesWhenItStops` runs one app's connection on one of two replicas and moves it. Managed Slack/GitHub message handles, accumulated answers and sequence cursors now survive reseats and takeover through the Humagen SDK's shared delivery state, opened by `platform.OpenPostgres` and scoped per tenant and client. `TestClientDeliverySurvivesReseatingAndReplicaChanges` checks resume, duplicate delivery and tenant/client isolation on memory and Postgres. The external create and database commit remain separate, so a crash between them can still duplicate a new message
- Locks on records across replicas (`pkg/locks`, `Backends.Locks`, `internal/platform/locks.go`): a thread's place (moves, shares and what admission reads of it, against the runs filed in it), a run's calls and its stop, a run's admission by tag, a run's answers, an alert's review, a project fork and a tenant's storage are held in every process on the database, each on one record; the run fold takes the admission lock only for an event that can end its run, and a scratch directory's lock is per directory and held only for that host's disk
  - Built. `pkg/locks` holds memory and Postgres to one contract: exclusive and shared holders, keys kept apart, a holder taking its own lock again, no upgrade, a waiter that gives up holding nothing, and one holder at a time across two lockers. On Postgres a nested lock needs no connection of its own (32 nesting holders on the pool), is held until its transaction ends, a session the server ends frees its locks, and two schemas are apart. `TestAMoveOnOneReplicaWaitsForARunFiledOnTheOther`, `TestCallsThroughTwoReplicasKeepToTheFanOutAndTheBudget` and `TestReviewsOfOneAlertThroughTwoReplicasStartOneRecap` run two platforms on one Postgres
- Stores that read and write per request (RFC 0004, horizontal data, steps 2 and 3): every store, with no replay at start and no write-behind; then `pkg/state` drops its lock and the chart allows more than one replica (`RollingUpdate`, one pod at a time)
  - Built. Each store has two-process tests: two stores on two pools on one schema see each other's writes at once, and writers in both lose nothing (the run index: 8 writers adding spend and 80 turns to one conversation; one ending reported per run when both fold the same events; a caller and its attached call settling across processes over 10 rounds). Each conversion is tested with four processes opening at once. Delivery, the observer and singleton loops are still per process until consumer groups and process roles land
- Lists that read a page, not a workspace: `state.LookupMany` reads at most 1,000 of one tenant's keys in one statement (`key = ANY`, on the primary key), and the lists the console reads on every load use it. A listing takes one snapshot of what its reader sees (`Seer.Snapshot`), which reads each thread's record once and the runs its alerts were raised by together. `GET /api/v1/runs` reads its 200 runs in one page of 200 and their threads in one statement; `GET /api/v1/sessions` orders the sessions by what the run index keeps of them and summarizes only the page it returns; `GET /api/v1/alerts/count` is the number Home's line and the console's badge show, without the alerts. A read of the inbox takes one snapshot too: the store tells it what each batch of messages is about before it asks whether the reader sees them (`inbox.Query.About`), so their runs and their threads are read together, a reader's marks on a page of messages are read together, and the unread count of every project comes from one pass over the inbox (`inbox.Store.CountProjects`) in place of a pass a project. A project's rollup holds every thread record it read and places each run from those. A reader who reads by exception (`projects:govern`) is recorded for what a response shows them: a list of sessions records the sessions it returns that they see only by exception, each with the session above it when that one is also seen only by exception, and nothing for a session that was examined to order, filter or page the list and not returned; the records of one response are written together or not at all, before it is sent, and when they cannot be written none is kept and the response is refused whole (404), a list with no rows and no cursor; a count records each alert it counts that they see only by exception
  - Built. On Postgres 17 in Docker on a laptop on 2026-11-18, with 360 sessions and 4,000 runs in one workspace, read by an administrator, and 60 alerts when the first figures were taken and 90 for the last: `GET /api/v1/runs` went from 5,870 statements and 1.63 s to first byte to about 100 and 32 ms, answering the same bytes, `GET /api/v1/sessions` from 12,619 and 2.75 s to about 80 and 55 ms, and Home shows its count 0.2 to 0.5 s after load where it took 4.5 to 6.5 s. With 1, 10 and 30 more alerts raised by runs, `GET /api/v1/alerts/count` made 18, 19 and 18 statements and answered in 8 to 10 ms. Tested in `internal/httpapi` (`TestListReadsAreBoundedByThePageNotTheWorkspace` and `TestRunLinkedAlertsAreReadTogetherHoweverMany`, which count only a request's own statements, on a platform whose loops never start; `TestSessionPagesAreTheWholeListingInOrder`; `TestASessionPageRecordsExactlyTheExceptionalReadsItShows`, for each paging filter across pages; `TestASessionPageIsRefusedWholeWhenARecordCannotBeWritten`; `TestAHeadIsRecordedAndRefusedAsItsGetIs`; `TestARefusedStreamAnswersAtOnceAndEnds`; `TestASessionShownWithoutItsRunsNamesPeopleAsTheDirectoryDoes`; `TestAlertCountIsWhatTheListHoldsForTheCallerAlone`), `pkg/runs` (`TestSeveralConversationsReadAtOnceAreEachOnesOwn`, `BenchmarkConversations`) and `statetest`. On the same workspace on 2026-12-01, with 60 alerts, each answering the same bytes: `GET /api/v1/inbox` went from 1,997 statements and 0.73 s to 19 and 28 ms, `GET /api/v1/inbox/count` to 12 and 14 ms, `GET /api/v1/projects` and `GET /api/v1/projects/{name}` from about 2,100 and 0.7 s to about 50 reads and 55 ms, and `GET /api/v1/projects/{name}/rollup` from 31,083 and 11 s to about 70 reads and 0.25 s (`TestListReadsAreBoundedByThePageNotTheWorkspace` and `TestRunLinkedAlertsAreReadTogetherHoweverMany` hold them; `TestAReadTellsWhatABatchIsAboutBeforeItAsks` and the count helpers of `pkg/inbox`, which check `CountProjects` against `CountProject` and `Count` in every count a test makes). Not yet bounded the same way: `GET /api/v1/sessions?view=thread` still reads a thread's record for each row it passes over (about 3,090 statements on that workspace), a session listing still reads every thread's record to find the sessions (one statement for each 1,000), a listing filtered by status still reads the turns of every session it could hold, and a reader holding `projects:govern` is still recorded once for each private conversation of others a response shows, now in one write a response (33 records in one transaction for `GET /api/v1/runs` on that workspace, about 35 of its statements)
- Per-request reads and versioned writes in `pkg/state` (RFC 0004, horizontal data, step 1): `Lookup`, `List` (one tenant, a key prefix, a cursor, at most 1,000 records, either order) and conditional ops (`Create`, `PutAt`, `DeleteAt`, `ErrConflict`), also on `state.Table`
  - Built. `statetest` holds both backends to it on Postgres 17: versions, conditional writes all or none, 8 racers incrementing one record by compare-and-set to exactly 80, paging by prefix both ways, and prefix bounds past ASCII. No store uses it yet
- Choosing the backends: `platform.Config.Backends` (Humagen's `state.Store`, the agent store, the durable ledger and queue, the bus), zero for memory; `platform.OpenPostgres` puts all of them on one database, with `pkg/agents` on `pkg/state` for agents and orchestration's `pkg/durable` for the run ledger and queue. `humagenctl serve -state=postgres`, the default when `HUMAGEN_POSTGRES_URL` is set
  - Built. `TestThePlatformSurvivesARestart` runs a platform on each backend, stops it and starts another on the same one. `TestARunClaimedAsThePlatformStopsIsResumedAfterTheRestart` holds a worker's claim on its way to Postgres until the stopping worker has handed its run back, and the next platform resumes the run at once. Run by hand against Postgres 16 with `-auth dev -seed`: settings, an agent, a client, an alert rule, runs, the inbox and artifacts survived a restart. Sessions are still in memory
- The spec and the commands (`pkg/spec`, `internal/app`): System and Platform documents whose backends are kinds in slots ([spec](../reference/spec.md)). `humagenctl start` runs a laptop's defaults (dev sign-in on loopback, example agents when nothing is configured, the first-run questions on a terminal, `humagen.yaml` in the config directory); `humagenctl serve` keeps a server's (OIDC, nothing seeded, only the files `-f` names). Also `humagenctl setup`, `humagenctl config check` (which warns of a Slack app whose `humagen_client` reads runs but not projects, `TestConfigCheckWarnsOfAMachineThatReadsRunsButNotProjects`) and `print`, `humagenctl deploy` (local, compose or kubernetes) and `humagenctl slack manifest`. A downstream program passes `humagen.Main` options and kinds instead of forking, and every option takes types such a program can name: the tool provider record is `pkg/toolprovider`, a credential and its resolver are `pkg/secret`, a connector is `humagen.Peer`, and `TestPublicFaceNamesNoInternalType` fails when an option names a type under `internal/` (step 1 of [RFC 0015](../rfcs/0015-distributions.md)). `examples/distribution` is a template of such a program, a module of its own with an embedder kind and a tools kind, and the `Distribution` job in CI vets, tests, builds and starts it from that module on every change (step 2; [guide](../guides/distribution.md)). The console in each release, sign-in as a slot and extension routes are not built
  - Built, tested: `humagenctl start` runs with nothing configured, a spec file runs the platform, the spec's examples load, mistakes are refused with their place, what `humagenctl setup` writes loads back as the same spec, an unregistered kind stops startup, and a spec on Postgres keeps its agents across a restart. The file's GitHub client follows the file at the next start, with no new version when nothing changed, on memory and Postgres (`TestTheFilesGitHubClientFollowsTheFileAtEveryStart`). `enabled: false` turns it off, so a signed webhook is answered 404, and it stays off across a restart (`TestEnabledFalseTurnsTheFilesGitHubClientOff`). `humagenctl deploy` is tested with docker, helm and kubectl replaced by a recorder; it has not been run against a Docker daemon or a cluster. It refuses `person_refs` starts in this machine's keychain or 1Password for a compose or kubernetes target, and says people's `env:` variables are the target's to set
- In-repo deploy, on [the spec](../reference/spec.md): a container image (`Dockerfile`: the console and a static `humagen`, non-root, `/var/lib/humagen` volume, `serve -f /etc/humagen`), a compose stack (`deploy/compose`: a mounted `humagen.yaml` with System and Platform documents, secrets in `.env` named by references, Postgres and a MinIO profile, a dev override on host networking, `make up`/`make down`), a Helm chart (`deploy/helm/humagen`: `system` and `platforms` values rendered into one `humagen.yaml`, `replicaCount` replicas replaced one at a time (`RollingUpdate`, no surge), `existingSecret`, a workspace PVC only for disk blobs (emptyDir with `s3` or `gcs`), probes on `/healthz` (liveness, startup) and `/readyz` (readiness), drain flags with a termination grace checked to exceed them, a PodDisruptionBudget, an optional HPA held at one server replica, an optional `humagenctl worker` Deployment with a KEDA ScaledObject on `orchestration_run_queue` depth, an optional Tailscale proxy sidecar for `auth.kind: tailscale`; refuses loopback-only sign-in without that proxy) and an example Flux setup (`deploy/flux`). See [deploy](../guides/deploy.md)
  - Written. `make chart-check` lints and renders the chart, runs `kubeconform -strict` on the renders and `humagenctl config check` on each rendered `humagen.yaml` and on both compose specs. The compose files pass `docker compose config`; the dev spec, with memory stores, was started and served the console. The Flux manifests pass `kubeconform` after `kustomize build`. `config check` lists env references the shell has not set; it does not read keychains or named files, so those fail only at start. The root image builds and runs as both command names; a default Postgres release upgrades in place from the last pre-rename chart through Helm and Flux on kind, with the Deployment, PVC contents, Secret data and container name retained . The worker Deployment needs a release with `humagenctl worker`, and neither it, KEDA nor the Tailscale sidecar has run on a cluster. The memory-slot edge in [issue #62](https://github.com/urmzd/humagen/issues/62) remains open. No image is published by releases
- Metrics ([reference](../reference/metrics.md)): `pkg/metrics` counts every request by its route pattern, every SQL statement by verb, table and store namespace, and the connection pool, and serves them in the Prometheus text format on a listener of its own (`server.metrics_addr`, off by default, no sign-in). Every response says how long the server took (`Server-Timing: app;dur=`), and a request of one second or longer is logged by its route. Each console tab reports what the browser measured of every page it showed (`apps/console/src/vitals.ts`, `POST /api/v1/vitals`): the load, layout shift, how long a change of screen held the screen before, slow presses, long tasks, and the API's time with the server's part apart from the network's, kept by page name with no person or tenant
  - Built, tested: `TestARequestIsCountedByItsRouteNotItsPath`, `TestASlowRequestIsCountedAndLoggedByItsRoute`, `TestAnEventStreamIsCountedOpenAndTimedToItsHeaders`, `TestStatementsAreCountedByVerbTableAndNamespace`, `TestLabelsFromDataAreBounded`, `TestTheServerCountsEachRequestByItsRoute`, `TestServeAnswersMetricsOnItsOwnListener`, `TestABrowserReportIsKeptByItsPage`, `TestABrowserReportIsBounded`, `TestABrowserReportsItsMeasurements`, `apps/console/src/vitals.test.ts`. Not built: a chart value for the listener, and a count of statements for each single request, since a store call carries no request context
- Readiness and graceful drain: `GET /readyz` (`internal/ready`: started, the database answers, not draining; `/healthz` stays liveness); on SIGTERM the server leaves rotation, refuses new turns with 503 and `Retry-After` (`platform.ErrDraining`), claims only runs its held runs called, waits up to `server.drain_grace` for runs in flight, gives open requests `server.shutdown_timeout`, then hands back what is left uncharged for another process to resume
  - Built, tested: the claim gate on the durable memory queue (`TestADrainStopsClaims`, `TestADrainStillClaimsWhatHeldWorkCalled`, `TestTheGateCountsWhatIsHeld`), refusal of new turns (`TestADrainingPlatformRefusesNewTurns`), the probe's states (`internal/ready`), and `serve` ready then stopping on SIGTERM (`TestServeIsReadyAndStopsOnSIGTERM`). Across two processes on Postgres by the two-replica end-to-end check below
- Durable run completion
  - Built: each terminal index transition atomically leaves pending completion work. The observer and leader reconciler hand it to the process's pool of ending workers (32 at once, 1,024 waiting; a caller acts on it itself when the pool is full), which claim fenced leases, persist per-action success, and retry failures after restart. Admission release, operation outcomes, usage settlement, alerts, open questions, attached-child stops, scheduled/delegated answers and title/memory housekeeping resume independently. Settlement receipts retain the original cost delta; alert receipts and one-shot inbox/announcement keys make interrupted delivery safe to retry. Pending scans rotate bounded pages across tenants. Tested on memory and Postgres with interrupted transitions, lease takeover, stale owners, storage failures and answer replay. Applies to runs ending after this release; historical completions are not replayed.
- A workspace's events folded across replicas: `execution.event_partitions` (1 to 64, default 1) splits the observer groups into parts by run, each a consumer group with its own lease and cursor, placed on the live processes by rendezvous hashing over records each writes every 5 seconds (`event_members`); a part's first cursor is the unsplit group's, so turning it on does not fold again what that group folded; one run's events are folded in order by one process
  - Built, tested: two processes on one store share a tenant's four parts, each event folded once and each run's in order by the process that owns its part (`TestTwoProcessesFoldOneTenantsPartsOnceAndInOrder`, memory, and Postgres in CI), a part passes over other parts' events and commits past them (`TestAPartReadsOnlyItsRuns`), a joining process takes parts only from no one (`TestPartsMoveOnlyToAProcessThatJoins`), and a held ending holds up no other run's fold or ending (`TestASlowEndingHoldsUpNoOtherRun`). An idle tenant is no longer watched, holding no reader on the bus, and folds what was published meanwhile when watched again (`TestAnIdleTenantIsUnwatchedAndCatchesUpWhenWatchedAgain`); a tenant with an unfinished run stays watched (`TestATenantWithAnUnfinishedRunStaysWatched`); a tenant watched again at once waits for its last delivery to wind down (`TestATenantWatchedAgainRightAwayDeliversAgain`). Not yet: each part's member reads the tenant's whole run stream (the SDK's bus cannot yet read one part in its query), and egress and the system event groups are still one consumer per tenant
- Two replicas end to end (`internal/e2e`, `scripts/two-replica.sh`): two `humagenctl serve` processes on one Postgres with a fake Anthropic model
  - Built, run locally. A run started on one replica streams live to a reader on the other, first event included, with the same events once each; a question asked through one is answered through the other; a replica stopped mid-turn (SIGTERM) leaves rotation, drains and hands the run back, and one killed (SIGKILL) loses it when its lease runs out, and either way the other replica finishes it, folds its events and takes the lead. The running-replica harness accepts `HUMAGEN_E2E_HOST` for public-host authentication through port forwards, with regression coverage for readiness, API calls and streams. Not yet run on GKE (the server's HPA holds one replica)
- Call policies: each agent says which agents may call it (`anyone`, `listed`, `none`) and which calls wait for a person. `GET`/`PUT /api/v1/agents/{name}/call-policy` (`agents:read`/`agents:write`), enforced in the call path beside the caller's spawn allowlist, and the `call_agent` tool offers only callees that admit the caller
  - Built, tested. Kept with `-state=postgres`. Per tenant, at most 1,000 policies and 100 names per list. The console edits one on the agent's page
- Discoverability: `GET /api/v1/agents/{name}/reachable` says, for that agent as a caller, whether each other agent admits it, is in its spawn allowlist, and needs approval, with a reason
  - Built, tested. One page of up to 500 agents, with `truncated`
- Per-call approval held by the callee's policy: `call_agent` implements `native.Approving` (`humagen-sdk/orchestration/turn/native`), the question carries the policy's approvers and self-approval, the inbox addresses it to them, and only a call a person approved goes through
  - Built. orchestration's host call tool wrapper forwards `Approving`, so the caller parks on the approval; `TestACallTheCalleeHoldsWaitsForItsApprovers` covers approve and deny end to end. The question waits the policy's `expires_seconds`
- An agent's approval queue: approval questions about calling an agent carry it as `source.target`, and `GET /api/v1/inbox?kind=approval&agent=X&state=open` lists what was raised by or would call `X`. It offers a note only where the run takes one from the viewer (`steered_for`), and says when a call acts as the person
  - Built, tested, the queue's notes in happy-dom (`governance.dom.test.tsx`)
- Auto answers questions (DES-079): in a session set to Auto (`auto`; a stored `decide`, the old Run and Answer, reads as it), the approval agent also answers an `ask_person` choice or reply the session already settles, as the person who chose it, and hands them the rest (see [The approval agent](#the-approval-agent))
  - Built, tested (`approval_questions_test.go`, `approval-toggle.dom.test.tsx`). Not yet checked in Slack's bench or a running console
- System events on the bus (RFC 0021, phase 5): each system event's job reads the bus through a consumer group of its own (`event:call-held`, `event:alert-opened`, `event:turn-ended`, `event:session-naming`), on the SDK's retrying handler (`bus.Handle`: 1 second doubling to 5 minutes, 5 tries, then a dead event the group moves past). A session's first write and the write that raises an alert publish `session.started.v1` and `alert.opened.v1` through the outbox in the same transaction (`state.WriteJoined`). Each job's dispatch is `hook`, `shadow` (the default: the group records the run it would start) or `bus` in `Settings.events`; both paths name the run `sys-<hook>-<key>`, so it is accepted once. `Settings.events` binds an agent to each event, checked against its contract, and replaces `title_agent`, `memory_agent`, `triage_agent` and the fixed approver, which read into it. Session Naming renames as the topic moves (on by default, never over a person's title) and takes a maximum length (60, at most 200). Every job keeps a housekeeping record, the small model's naming among them, kept 7 days and at most 1,000 a job. `GET /api/v1/settings/events`, `GET /api/v1/housekeeping/events`, `GET /api/v1/housekeeping/runs` and `POST /api/v1/housekeeping/events/{id}/retry`; dead events raise one workspace alert a day, and a group 5 minutes behind raises one. The console has Settings › Workspace › Events, Automations › Housekeeping and the agent page's "Acts on" line; the Agents page and Settings › General no longer assign agents
  - Built, tested (`system_events_test.go`: one run while both paths are on, shadow, redelivery, the outbox, dead events; `system-events.dom.test.tsx`). Summaries ride with the turn-end jobs: the extract is kept while a turn's request is built, before its run exists, so `session.summary_due.v1` is registered and not yet published. Platform roles stay; their removal is a later step
- Built-in `manager` role: everything an operator has, and writing agents (their call policies among them) and knowledge. Granted by `-manager-group` (`humagen-managers`); mock persona `mock-manager`
  - Built, tested

### Platform agent packages

The platform ships its agents as versioned packages. `humagen/entry` (the entry
agent, `humagen`) and `humagen/system` (the approval agent, `approver`) are in
every workspace. The rest wait in the agent store, and a workspace installs
them: `humagen/core` (Core: the writer and the analyst) and `humagen/review`
(Review: `code-reviewer` and its three specialists). A package's version is a
SHA-256 hash of its specifications, including prompts and configured models.
Only a latest revision written by `platform` receives automatic upgrades.
Workspace edits retain the package version they were based on and are never
overwritten by `EnsureBuiltins`, which adds the entry and approval agents and
only keeps the store's installed agents current: it never adds or restores one.
`GET /api/v1/agents`, which every console page reads as it opens, runs it at most
once a minute per workspace (`BuiltinsRecheck`), and again on the next read
after any write to the workspace's agents through the same process. A
built-in removed by another process comes back within that minute.

Whether a package is installed is read from the workspace's agents, never
stored: it is installed while any of its agents is there, not retired.
`GET /api/v1/store/packages` (`agents:read`) lists each package with its version,
its agents, `installed` and the `missing` agents. Each agent says what
installing grants it, read from the spec the package ships and never stored
beside it: its `provider`, `model` and `fallbacks`, its `tools`, the agents
it may call (`access.spawn`), and the `connectors` and `tool_servers` those
tools need. The console shows them on the package's card, above Install.
`POST /api/v1/store/packages/{name}/install` (`agents:write`) adds the missing
agents as platform revisions at the current version, with their old handles; a
retired name is revived, so its versions continue and pinned revisions stay
valid, and installing again restores an agent someone retired. It is refused
with 409, before anything is added, while one of the workspace's own agents
holds a package name. `DELETE /api/v1/store/packages/{name}` (`agents:write`)
retires the package's agents and their old handles; history and pinned
revisions stay readable. An agent changed in the workspace is retired only with
`force=true`, and without it the removal is refused with 409 naming it. Both
are audited (`agent.package.install`, `agent.package.remove`). The three
operations are system tools too (`list_store_packages`,
`install_store_package`, `remove_store_package`), offered over MCP and
declared in the tool registry. A run of a store
agent that is not installed is refused saying which package to install, and so
are a mention of one in a message and a call to one with the `agent` tool; a
schedule's refusal raises an alert; automatic pull request review skips with a
log line naming the Review package. The console lists the store under Agents.

Revision and directory JSON expose `package: {name, version, latest}`,
`customized` and `update_available`. Package provenance is stored in SDK
definition metadata and inherited on every customization, including builder
saves. Pre-package revisions keep their hashes. A customization without recorded
provenance has an empty base version and is shown as having an update available.
A custom agent that predates a reserved name is still protected from adoption.

`POST /api/v1/agents/{name}/reset` with `{"expected_rev": N}` restores the latest
package specification as a new revision written by `platform`, retaining history.
It requires `agents:write`, tenant visibility and the same home ownership as an
edit. An ordinary agent has no package to reset. There is no agent DELETE route.
Package agents retain their Company home because moving one narrows its routing
availability across the workspace; customizing its specification does not change
that scope.

Evidence: `TestAgentPackageUpgradeCustomizeReset`,
`TestPackageAgentsCanBeCustomizedAndReset` and
`TestPackageMetadataKeepsPinnedOldRevisionHash`. No UI changes are included.

### Built-in agent handles

Every workspace's directory offers `humagen` (which took over from
`humagen-builder`) and `approver`; installing Core adds `humagen-writer` and
`humagen-analyst`, and installing Review adds `code-reviewer`,
`security-reviewer`, `architect-reviewer` and `qa-reviewer`.
Compatibility definitions keep old registry keys and pinned revisions usable;
existing schedules, client defaults and allow-lists continue addressing those
keys without new grants. `TestBuiltinCompatibilitySurvivesRestart` covers the
memory and Postgres backends. Slack task cards link to their conversation when
`HUMAGEN_PUBLIC_URL` is configured; the shared follower retains that URL while
streaming and settling the run.

### Library and personal settings

The library implementation adds private human-owned memory, fact/decision/preference/person/risk kinds,
expiry excluded from every context layer, provenance and persisted use counts. A preview does not
count as use. Personal forgetting records an attempt before removing the note and does not retain
the forgotten text in its audit snapshot. Personal briefing, notification delivery policy, quiet
hours and privacy choices survive restart; native console notifications now use a bounded durable authenticated delivery worker with immediate, hourly digest, quiet-hour and Off policies. Email is available only when the operator configures delivery and a permitted recipient, and the person opts in. See [native notifications](native-notifications.md) and [email notifications](../guides/email-notifications.md). Audit, Memory and Personal Preferences are mounted under their canonical routes.
The primary navigation is New, Sessions, Alerts, Agents, Connections, Artifacts
and Settings. Agents groups Skills, Knowledge and Memory at their existing
addresses; Connections groups Agent tools, Data sources and permitted Workspace
apps. Published artifacts have their own destination. The managed resources and
shared web foundation are described in
[managed-library.md](managed-library.md).


Memory corrections preserve original provenance and record the editor and review. New note IDs are
opaque, so public IDs do not expose private note volume. Explicit promotion copies a selected
approved, unexpired note to a destination project as a pending suggestion. Only text, kind and
expiry cross the boundary; the copier replaces private source provenance. The destination owners
must review it before it enters context. An approved note drawn from an artifact is sent to
agents with the address of that artifact's version after its text, so an agent can say where the
note comes from; who wrote or copied a note is not sent. ReadContext Ask and Never, including forced-approval dry
runs, withhold automatic memory grounding; fixed instructions and briefing preferences remain.

Catalog connectors include Snowflake (catalog and live SELECT) and GCS/S3
(metadata catalog and per-reader collected text copies). Each connector uses
an explicit credential reference; object catalog crawling never reads content.

Catalog at `/library/catalog` browses and searches connector metadata, expands table
columns, and exposes crawl, publish and withdraw actions to connector owners.

Session alert state now persists priority, resolution, snooze, and Undo in the
existing alert engine. Lifecycle receipts are idempotent across restart. Retention
prunes resolved history and refuses new alerts when all retained alerts still
need attention. Session API and projection wiring follow in the next layers.

Canonical session routes now start or continue an agent, post messages, read
transcripts and children, invite people, link evidence, and stop a subtree.
Reads and streams recheck ancestor visibility. SSE resumes by per-run cursors
and sends an authoritative reset when the retained cursor window fills.
Native child calls use the existing governed call path and shared session stores.

Evaluation persistence now retains deterministic online checks, version change
scorecards, feedback candidates, and exact tool/retrieval replay receipts. Shared
prompt snapshots enforce content hashes and bounded layers. Public suite reads
hide retained source bytes and recheck the original run and current source access.
Builder change previews apply sampled deterministic eval gates before revision; shared prompt snapshots are pinned at admission. Scheduled recorded replays recheck current source and person access before and after each case. Setup validation remains isolated from ordinary conversations and alerts. Offline policy, privacy, format, and replay tests cover these boundaries.

Session alerts now project authoritative question outcomes, retain private reconnect
attention, and use explicit priority preferences for delivery. Reads never resolve
attention; visible open alerts determine session ordering. See
[session alerts](../guides/session-alerts.md).
