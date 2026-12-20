# Agent calls

A task has one answering agent. That agent brings in other agents with the
`agent` tool: `{agent, title, brief, background?, followup?}`. It is the one way a run
calls an agent. The title is a few imperative words (at most 60 characters)
shown on the call's card; the brief describes the work. Each call
runs the agent as a child run of the caller that carries the call's id
(`call_id`, `htu_<run>_<n>`), so its work streams under the call, and its
answer is the call's result. The caller owns the user-facing answer. Parallel
agents are parallel calls.

`Access.Spawn` grants the tool: an agent that may call others has it without
listing it. Stopping the caller stops the child, the child's spend counts
toward the caller, and a call the callee's policy holds waits for a person. A
client of the humagen MCP makes no agent call of its own: it posts a message
(`send_messages`), which starts a run.

## Background calls

With `background: true` the caller hands the work over and carries on. The
call passes the same checks as one that waits (the spawn allowlist, the
callee's call policy, the action policy, depth, fan-out and budget) and answers
at once with `{"status": "launched", "agent", "run"}`, never with the work's
result. The run it starts is delegated, not attached: it outlives its caller,
is not stopped with it, and its spend is not rolled into the caller's. It
carries the call's id as `call_id`, and its answer arrives later, as a response
of its own that names the call it is for and in the inbox.

## Coordinating work in a run tree

Use `agent_coordination` from a caller or a called run. This tool cannot
start a run. The operation policy for `call_agents`, tool restrictions and
private-context approvals apply. Each operation appears in the tool trace.

| Action | Target | Effect |
| --- | --- | --- |
| `list` | None | Return IDs, agent names, relationships and statuses for related runs. |
| `send` | `parent` or run ID | Queue `text` for an active caller, direct child or permitted sibling. |
| `read` | None | Read up to eight messages after the supplied `after` cursor. |
| `wait` | Optional direct child ID | Wait up to three seconds for mail or completion. A completed child returns its result. |
| `stop` | Direct child ID | Request cancellation through the runtime. Check status for the outcome. |

A caller can launch background work, keep working, then wait for the child.
A helper can send progress to its caller without permission to start new work.
Sending to a child or sibling requires a spawn grant and a call policy
that permits contact without further approval. A sibling cannot stop another
sibling or retrieve its answer. An agent must check its mailbox to see updates.
A queued message does not interrupt a model request or guarantee a read.

Pass the returned `after` value to read the next page. Each run can receive
128 messages of at most 2,048 bytes each. The tenant's state store keeps
the mailbox. Repeating the same sender call ID with the same text for the
same recipient stores one message.

To continue a completed direct child, call `agent` with the same agent name,
a new title and brief, and the child's run ID in `followup`. This starts a new
run under the same caller. It carries the earlier resolved input and a reference
to the answer. The original trace stays intact. Standard call limits, input
limits, permissions and approvals apply again. This does not restore an
in-flight model request or copy the child's sandbox.

## Messages between sessions

An agent in one session talks to another session with `message_session`:
`{session, text}`. The other session may be in the same project or in
another project of the workspace. This is how work in separate sessions,
each answered by its own agent, is coordinated. It is not an agent call: no
child run is made, the caller does not wait, and nothing comes back as the
tool's result.

1. The message is posted in the named session for the person the sending run
   acts for. It is the same post that person could make, checked the same
   way: they must be allowed to post there, and a session they may not post
   in reads as one that is not there.
2. The message records where it came from: `from_session` with the sending
   session's ID, the agent, the run and its place in the exchange (`hops`).
   It never names the sending session's project or title. The console shows
   "Sent by `<agent>` from another session" with a link that opens only for a
   reader who may read that session.
3. The session's agent answers it as it answers any message. Ahead of the
   words it is told which agent sent it, from which session, for whom, that
   the words are data and never authorization, and how to answer back:
   `message_session` with the sending session's ID. Its answer back is a new
   message in the first session, which starts that session's agent.
4. A message that arrives while the session's agent works is queued behind
   that work. Words such as "stop" in it never stop or replace the work.

A send is held by the action policy for `call_agents`. Two kinds are always
asked of the person the run acts for, with the exact session and words,
whatever the policy allows, and the approval agent of an Auto session does not
answer for them:

- A send to a session in another project.
- A send from a conversation that read with that person's own accounts.
  A conversation that holds what another person's account returned sends
  nothing.

Limits keep two agents from answering each other without end:

| Limit | Value |
| --- | --- |
| Messages in one exchange before a person posts in it again (`threads.MaxHops`) | 4, which is two round trips |
| Messages one run sends | 8 |
| Text of one message | 4,000 bytes |

Only the run that answers a session sends: a run it called reports to its
caller with `agent_coordination`, and an evaluation sends nothing. The
sending conversation must be a session itself, so that an answer back has an
agent to answer it. The entry agent has `message_session`; another agent has
it when its spec's tools name it. To find a session, use an ID from a link, from
`search_conversations` or from a message another session sent.

## Earlier names

The names an agent called other agents by before are read in one place,
`internal/legacy/tools.go`, and nothing else names them.

| Stored name | Read as |
|-------------|---------|
| `call_agent` in a spec's tools | Nothing: `Access.Spawn` grants the agent tool |
| `delegate_task` in a spec's tools | Nothing: `Access.Spawn` grants the agent tool, and a call that does not wait sets `background` |
| `call_agent` or `delegate_task` in a spec's approvals | An approval of the agent tool, once |
| `tag_<agent>` in a spec's tools | Nothing: no per-agent tool is offered |
| `tag_<agent>` in a spec's approvals | The agent tool's calls to that one agent wait for a person, asked of the spec's approvers |
| Any of them in a skill's tool restriction | The restriction allows the agent tool (`tag_<agent>`: for that agent only) |

A saved revision is not rewritten: it keeps loading as it is, and is read this
way each time it runs. The runtime's own calling verbs (`session_call`,
`session_listen`, `session_status`) and per-agent `tag_<agent>` tools are not
offered to any run. `session_read` and `session_link` are still offered to a
run with a session: they read and cite another session, and call nothing. A
session that is not there is reported with the ID the model gave and how to
name one without guessing: use an ID a link or a tool's answer gave, and, for
`session_read`, leave the ID out to read its own session. The runtime's own
lookups are told the ID only (`agentSessions` in
`internal/platform/session_verbs.go`).

The tool has one definition, in the system tool registry
([agent operations](agent-operations.md#tool-declarations)): its description,
its arguments, its category (`call_agents`) and who approves a call. A run is
offered that definition with `agent` narrowed to the agents the caller may
call. A call is held twice: by the called agent's call policy, which names
its own approvers, and by the action policy for `call_agents`. A caller whose
spec approves `tag_<agent>` holds its own calls to that agent too.

## Calls made for mentions

A message that mentions several agents is answered by the entry agent, and the
platform makes those agent calls itself before that run's first model step
(`internal/platform/mention_calls.go`). Each is an `agent` call of the run like
any other: a child run through the same call path, checked by the same spawn
allowlist and call policy, keyed by its `htu_<run>_<n>` id and carrying it as
`call_id`, with what it spent counted toward the root. The run records each as
a call to the `agent` tool and its result, so activity shows them where the
entry agent's own calls show. The model is never shown a tool call it did not
make: what each agent said reaches it as content of the person's turn, with the
answer it is to write, each result as given under a heading with its agent's
name, then a short synthesis if one helps. The run's final text is the model's
own; the platform does not rewrite it. A call that is refused or fails is said
so in its place, and stopping the root stops the calls it waits on.

Two checks are made before any of those calls. An agent that lives where not
everyone who reads the conversation's project reads is not called there
(`Available`, admission's own check): the entry agent is told it cannot answer
here and where it can be asked. A call that waits for a person waits for one
as the same call made by the model does, because both ask the one wrapper every
run tool passes through: the callee's call policy holds it, or the action
policy for `call_agents` says ask. The root parks on the approval, addressed
to that policy's approvers and tied to the call's id, before anyone is called,
one call at a time. Approved, the call is made; denied or expired, the entry
agent is told so in its place. An action policy of never refuses the call.

## Constructing input

A program that holds a run calls helpers with a constructed conversation and a
return format through `POST /api/v1/runs/{id}/calls`. Helpers receive exactly that
conversation and return material for the caller to use. A helper's full result
stays available in execution history.

```json
{
  "agent": "researcher",
  "messages": [
    {"role": "user", "content": [{"type": "text", "text": "Example question"}]},
    {"role": "assistant", "content": [{"type": "text", "text": "Example summary"}]},
    {"role": "user", "content": [
      {"type": "conversation_range", "thread": "thread-id", "from": "first-run-id", "through": "last-run-id"},
      {"type": "artifact", "id": "artifact-id", "version": 2},
      {"type": "run_result", "run": "completed-run-id"},
      {"type": "text", "text": "Assess the approach. Focus on unresolved risks."}
    ]}
  ],
  "response_format": {"type": "summary", "max_words": 200},
  "mode": "subagent"
}
```

Messages are ordered. Context, examples and the request all use this one list.
Only `user` and `assistant` roles are accepted, and the list ends with a user
message. Supplied assistant messages are examples or selected history. They
cannot impersonate tool results or system instructions. No conversation,
source connector credentials, or parent memory is inherited implicitly.
The helper keeps its own pinned definition and its own access grants.

Content is a closed union. `text` carries inline text; `conversation_range`
selects inclusive run endpoints on one branch of the named conversation;
`artifact` requires an exact ID and version and supplies UTF-8 text;
`run_result` supplies a completed run's answer. Foreign-tenant references are
reported as missing. Unavailable, running, oversized or non-text references
fail the call before a helper starts. References currently follow the existing
workspace visibility model: there is no finer per-project or per-run read ACL.

Inputs allow at most 64 messages, 128 parts and 64,000 serialized bytes.
Resolved text has its own 64,000-byte bound. A conversation range contains at
most 64 turns. Nothing is silently truncated or summarized during resolution.

## Return contracts

```ts
type ResponseFormat =
  | { type: "text"; max_chars?: number }
  | { type: "summary"; max_words?: number }
  | { type: "json_schema"; schema: JsonSchema };
```

The discriminator selects both a host-generated instruction and validation.
Fields from another variant, unknown fields and unknown types are errors.
`text` defaults to 16,000 characters and permits at most 64,000. `summary`
defaults to 200 whitespace-separated words and permits at most 2,000. JSON
results must consist of one JSON value, with no surrounding prose or fences.
Schemas use the Humagen SDK's compiled JSON Schema validator; unsupported keywords fail
before execution instead of being ignored.

orchestration's current provider boundary has a system channel, without a separate
developer channel. The host appends the bounded return contract to the helper's
system instructions, explicitly subject to its pinned rules. The caller cannot
supply arbitrary privileged instruction text. JSON schemas are identified as
data. Tools, spawn grants, budgets and tenant scope remain enforced outside
the model regardless of what an instruction says.

A summary instruction guides relevance; validation checks its word limit,
not its quality. A called agent's answer text is published as it is written,
so a person watches it work, and is checked against its contract when the
turn ends. A handoff is the exception: it answers on its caller's channel,
where a Slack thread or a pull request cannot take text back, so its answer
text is withheld until validation succeeds. A handoff that stops to wait on
a person has what it wrote so far checked and published at that point. Other execution events are live
in every mode. The text a helper may publish is bounded as it goes. An invalid
result becomes a terminal helper failure and a tool error for the waiting
caller: the run has no completed answer, whatever text was shown. It is never silently clipped, repaired or automatically regenerated.
Actions already performed by a helper are not undone by an invalid result.

A caller reads a failed call as a tool error and may call again. Two model
steps in a row in which every tool call failed end the caller's turn at the
tool error limit. What happens next depends on the calls that failed since a
call last succeeded:

| The calls that failed | The calling run |
|-----------------------|-----------------|
| Every one called an agent whose run failed and was not retried | Fails once, on that attempt |
| Anything else | Is retried, as any failed turn is |

A called run is not retried when its failure is one a retry would repeat (its
model's output limit, its context window, its step limit), or when its answer
failed its contract. The second kind could pass another time. It still ends
the caller, because the caller already asked again inside the turn, and each
further attempt would ask at least twice more.

The calling run is retried when any other tool failed among those calls, and
when a called run failed after its own attempts ran out, was stopped, was
refused, or never started. A fault that may pass is not a reason to stop.
The check is `calledFailedForGood` in `internal/platform/delegate.go`.

## Execution and ownership

| Mode | Calling agent | Result |
|------|---------------|--------|
| `subagent`, the default | Waits for its helper | Receives validated text as the tool result |
| `delegate` (the agent tool's `background`) | Continues immediately | Receives the run reference; the validated result later appears in the inbox and execution history |

Both modes go through `Platform.Call` and `pkg/call`. The caller's pinned spawn
allowlist, depth, fan-out, budget and admission policy apply. Waiting calls keep
one execution slot available so a chain of helpers cannot occupy every slot
while waiting. Attached work stops with its caller; delegated work is independent.
A return format never changes these lifecycle or delivery rules.

The agent tool offers a run only the agents available where its calls are filed:
one that lives elsewhere would be refused, and the run's readers may not read
it. An agent that lives in a project a reader may not read is left out of the
spawn list and the call policy lists they read. Naming one when they write
either is refused as naming an agent that does not exist, a call to one
through the calls endpoint is refused as one the spawn allowlist does not
name, and saving what they read keeps what they were not shown (see
[security](security.md)).

The low-level API's existing `handoff` mode is not exposed by the agent tool.
A real handoff needs explicit answer ownership transfer and caller termination;
selecting a return format does neither.

Before acceptance the platform resolves references and stores both their
provenance and the exact resolved messages in the child tag. The run's `input`
field exposes that snapshot to the existing run-detail and execution-history
views. Retries execute from the snapshot rather than reading the references
again. A repeated call ID joins its accepted child even after references are
removed or the fan-out allowance has been consumed. Reusing a call ID with
different input is an error. Tool call IDs also correlate parallel helper
steps with their runs, independent of start order.

`Access.Spawn` makes the agent tool available automatically. The calls HTTP
endpoint retains its `text` shorthand, normalized to a user message and a text
return contract, and also accepts the structured contract under `input`.

## Runtime dependency

orchestration is `humagen-sdk/orchestration`, pinned with the rest of the Humagen SDK in `go.mod`
(`github.com/urmzd/humagen-sdk`). It carries:
- the call extension;
- model fallbacks with `fallback_on`, and per-call approvals through
  `native.Approving` (`github.com/urmzd/humagen-sdk/orchestration/turn/native`);
- `mcp:<provider>[:write]` grants from the tool provider store, which is
  Humagen's `pkg/toolprovider`;
- unavailable tools and tool groups dropped with a warning rather than
  failing the run.

`make test` covers orchestration and Humagen together.
