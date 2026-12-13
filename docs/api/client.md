# TypeScript client

`@humagen/client` is generated from the API contract. It has one typed method
per operation, the event stream as typed items, and a run's events from start
to end with resume.

## Stream a run

Start a run under the caller's own idempotency key, stream its answer, and
stop it if it takes longer than a minute:

```ts
import { createClient, failureOf, StreamEndedError } from "@humagen/client";

const client = createClient({ baseUrl: "http://127.0.0.1:8080", token: process.env.HUMAGEN_TOKEN });
const run = await client.createRun({ agent: "helper", text: "Say hello" }, "slack-event-Ev01");
const giveUp = AbortSignal.timeout(60_000);
try {
  for await (const event of client.runEvents(run, {}, { signal: giveUp })) {
    if (event.type === "run.delta.text.v1") process.stdout.write(event.data.text);
    if (event.type === "run.action.taken.v1") console.log(`\n${event.data.summary ?? ""}`);
  }
} catch (error) {
  if (giveUp.aborted) await client.stopRun(run.id);
  else if (error instanceof StreamEndedError) console.log(`\nended: ${error.reason}`);
  else throw new Error(failureOf(error)?.message ?? String(error));
}
```

`runEvents` returns after the event that completes the run, or fails it for
good, and closes its connection however the loop is left. It also yields
`run.usage.v1`, one per model call, and `run.usage.child.v1`; a reader that
does not count usage passes over them, and `getRun` has the run's total in
`usage`. A type the client does not know (`UnknownEvent`) is passed over the
same way. A dropped stream is
resumed. A run stopped elsewhere ends it with `StreamEndedError` and `reason`
`stopped`. `getRun` is the authority on whether a run is over. A refusal by a
limit throws from `createRun`: `failureOf(error).refusal` names the limit, the
policy and when the count resets.

## The package

`packages/client` is `@humagen/client`: private, ESM, typed, no runtime
dependencies, for Node 22.12 or later and browsers. Consumers in this repository
depend on it with `"@humagen/client": "link:../../packages/client"` and run
`pnpm build` in `packages/client` first, because the package exports its built
`dist/`.

| Path | What it is |
|------|------------|
| `packages/client/oag.yaml` | The generator's configuration. |
| `packages/client/.oag/packs/node-client` | oag's `node-client` template pack, copied unchanged from oag v0.20.6. Without it oag fetches the pack from oag's main branch. |
| `packages/client/src/generated/` | oag's output. Committed, never edited. |
| `packages/client/src/humagen.ts` | The hand-written layer over it. |

The generated output is committed: a change to the
contract shows up as a reviewable diff in the client, consumers need no
generator to build, and CI can prove the two match.

One method per operation, named by its `operationId`. Path parameters come
first, then the body, then query and header parameters in the order the spec
lists them, then `RequestOptions` (`signal`, `headers`, `timeout`, `retry`).
Each also has a `...Raw` form that returns the status and headers.

The layer in `humagen.ts` adds what the generator does not do:

- `createClient({ baseUrl, token, credentials })`: `token` is a string or a
  function that returns one, sent as a bearer. `credentials: "include"` uses a
  browser's session cookie instead. Retries are off unless asked for.
- `events({ channel, type, run, from })`: the event stream as typed items,
  told apart by `item`: `event` carries a `RunEvent`, `inbox` an
  `InboxNotice`. A `RunEvent` is an envelope whose `data` is the inline JSON
  body for its `type`, so a `switch` on `event.type` narrows `event.data`.
  Leaving the loop by `break`, `return` or a throw, or the stream ending,
  closes the connection.
- `runFilter(run, type?)`: the filter for one run's events.
- `endsRun(event)`: whether an event ends its run on the stream:
  `run.completed.v1`, `run.stopped.v1`, or `run.failed.v1` with
  `data.terminal`.
- `runEvents(run)`: one run's events, to the one that completes it, stops it
  or fails it for good. If the stream drops first, it reads the run's record
  and resumes after the last `seq`, with backoff. It never ends quietly before
  the run's last event: it throws `StreamEndedError` with `reason` `stopped`
  (the record says stopped and its `run.stopped.v1` was no longer on the
  stream), `ended` (the record says completed or failed and no ending event
  was found) or `gave-up` (it could not resume). The last read of a run that
  has ended waits at most `resume.drainMs` (2 s by default) for that event.
- `failureOf(error)`: the status, the problem's `detail` as `message`, its
  `code`, and the body, from any error the client throws. It also sets
  `refusal` when a limit refused a run. A server older than problem details
  sends only `error`, and `message` is read from it.
- `getArtifactContent` and `getPreferencesPhoto` return the file's bytes. The
  generated versions read the body as text.
