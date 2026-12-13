# Events

An agent's work arrives as events: one per step, from the moment a run is
accepted to the moment it ends. Read them on `GET /api/v1/events`, a stream of
server-sent events, or through the [TypeScript client](client.md).

```sh
curl -sN "http://127.0.0.1:8080/api/v1/events?run=RUN_ID"
```

Every event is one envelope (`EventEnvelope`: `id`, `source`, `type`,
`subject`, `channel`, `time`, `hops`, and on run events `tenant`, `run`,
`seq`, `agent`, `version`, `digest`) with `data`, the body for its `type`,
as inline JSON. `type` is the only discriminator and carries the version,
such as `run.completed.v1`. `RunEvent` is the union, one variant per type in
the catalog. A type not in its mapping is an `UnknownEvent`: a reader passes
over it and never guesses its shape. The API sends run events only (`run.*`).

| `type` | `data` | Was |
|--------|--------|-----|
| `run.accepted.v1`, `run.started.v1`, `run.resumed.v1` | `RunAcceptedEvent`, `RunStartedEvent`, `RunResumedEvent` | `lifecycle.accepted`, `.started`, `.resumed` |
| `run.parked.v1`, `run.child.parked.v1` | the question (`question`, and `questions` with every one when a batch of tool calls parked the run on several; `run.resumed.v1` then carries `answers`), the child's question | `lifecycle.parked`, `lifecycle.child.parked` |
| `run.delta.tool.marker.v1` | `ToolMarkerEvent`: a tool call that waits for a decision, such as an approval. The question a person answers is on `run.parked.v1` | none |
| `run.completed.v1`, `run.failed.v1`, `run.stopped.v1` | the answer and usage, the error and `terminal`, the reason and partial answer | `lifecycle.completed`, `.failed`, `.stopped` |
| `run.delta.text.v1`, `run.delta.thinking.v1`, `run.delta.tool.call.v1`, `run.delta.tool.done.v1`, `run.delta.citation.v1` | one fragment each | `delta.*` |
| `run.action.taken.v1` | the action and its summary | `action.taken` |
| `run.usage.v1`, `run.usage.child.v1` (opt-in) | one model call, a child's total | `usage.call`, `usage.child` |
| `run.context.compacted.v1` (opt-in) | the compaction | `context.compacted` |
| `run.context.loaded.v1` (opt-in) | the repository guidance the run read, as metadata: no instruction text or skill contents | none |
| `run.message.v1`, `run.message.delta.v1` | a conversation message or the run's own record, and one fragment of a streamed one | none |
| `run.feedback.v1` | feedback recorded on the run | none |

The schema names are in `RunEvent`'s mapping in `api/openapi.yaml`.
`UnknownEvent` is any other `type`, with `data` left as the server sent it:
a newer server can add a type without breaking an older client.

`GET /api/v1/events` takes `channel` (a channel prefix), `type` (type prefixes,
repeated) and `run`, and `from` to resume. With none it sends every run event
the caller may read, `run.usage` and `run.context` included. The workspace is
always the caller's. The old `topic` is deprecated. It still works and
cannot be combined with the others: `agent:<name>:<run>` is read as `run=<run>`
(`internal/legacy.Topic`). `inbox=true` sends inbox and thread notices alone,
with no run event, and takes no other filter. `GET /api/v1/journal` filters by
`type`, repeated for more than one; the old `kind` is still read when no
`type` is given.

## Older clients

**Breaking change.** This replaced `kind` and a base64 `payload` on every
event. A client generated before it reads neither `type` nor `data`:
regenerate it (`make client`) and switch on `type`. Each old kind maps to one
type in the table above; `lifecycle.*` became one type per ending, and
`control.created`, `control.revised` and `control.deleted` are gone.

## Observe a run with AG-UI

`GET /api/v1/runs/{id}/ag-ui` returns an [AG-UI](https://docs.ag-ui.com/) SSE
stream for an existing run. Use normal Humagen authentication with
`runs:read`. The run must be visible to the caller, and the server checks
access again as it observes changes.

The stream emits `RUN_STARTED`, then `CUSTOM` events named
`humagen.run.status` with a `value.status` such as `running` or `parked`.
These are snapshots of the run's current state. A completed run emits its
visible answer through `TEXT_MESSAGE_START`, `TEXT_MESSAGE_CONTENT`, and
`TEXT_MESSAGE_END`, followed by `RUN_FINISHED`. A failed or stopped run
emits `RUN_ERROR`, with visible partial text first for a stopped run.
Tool payloads, model reasoning, and approval details stay in the native
run surfaces. Use `GET /api/v1/events?run={id}` for live native deltas.

The stream also works after a run has ended. An observer that is still
waiting after two minutes receives `observation_timeout` and can open a new
stream to get a fresh snapshot. Closing the stream leaves the run alone.
