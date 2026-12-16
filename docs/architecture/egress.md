# Egress guard

How a client's writes to Slack and GitHub are kept from repeating a write the
surface refuses. The code is `pkg/egressguard`, the provider rules are
`pkg/integrations/github/refusal.go` and `pkg/integrations/slack/refusal.go`,
and the wiring is `internal/platform/egress_guard.go`.

## The defect it contains

A run owns one message on its surface: a GitHub comment, a reaction, a check,
a Slack message. The Humagen SDK's connector commits each event of the run to that
message's delivery state, marks it pending, and writes it. When the write
fails the message stays pending, and the connector's `Flush` writes every
pending message again. The platform calls `Flush` for every client once a
second. It used to do so on every replica; the delivery state is shared, so
the leader alone does it now.

So a write the surface refuses for good was sent again every second for as
long as its row was pending. The row is in the database (`orchestration_sink_state`,
`pending = true`), so a restart continued it. A message that was never created
has no handle, and the connector creates a message without a handle on every
event, so each event of the run tried the same create too, four times each
through egress's own retries. On GitHub that volume reaches the secondary rate
limit for content creation, which also answers 403, so the writes kept failing
after the missing permission was granted.

The connector cannot tell a refusal from an outage: it sees an error. The
guard is where that is decided.

## What the guard does

Every call a client's connector makes goes through the guard's HTTP
transport, and the connector keeps its messages in a delivery state the guard
wraps. The provider's classifier says what each answer means.

| Answer | Meaning | What follows |
|--------|---------|--------------|
| GitHub 401, 403 that is not a rate limit, 404, 410, 422 and other 3xx and 4xx on a write. Slack `ok:false` with a code such as `not_in_channel`, `missing_scope`, `token_revoked` | Permanent | Delivery of that message stops. It is recorded, taken off the pending list, logged once and raised in the inbox once per run and client. Later events for it are dropped and it is never written again, by any replica, after any restart |
| GitHub 403 or 429 with `retry-after`, or with `x-ratelimit-remaining: 0` and `x-ratelimit-reset`, or naming a rate limit. Slack 429 or `ratelimited` | Rate limited | Every write of the client is paused until the time given. With no time given the pause is one minute, doubling for each rate limit in a row, up to an hour. Messages stay pending and are written when the pause ends |
| A GitHub primary rate limit (`x-ratelimit-remaining: 0`, no `retry-after`, not a secondary limit) whose `x-ratelimit-resource` is `search`, `code_search` or `graphql`, on a call that counts against that resource | Rate limited, one resource | Only the calls that count against that resource are paused, reads too, until the time given. Comments, reviews and every other write go on, and the client's health stays as it was. The pause is kept in the process that was refused: another replica is refused once and pauses itself. A secondary limit applies to the whole integration, even when its headers name `search` or `graphql`, so it pauses every write of the client as in the row above |
| 5xx, 408, 409, a network error, a Slack code the list does not know, any refused read | Transient | The message waits 2s, 4s, 8s and so on up to 5 minutes, with jitter, and is stopped after 20 failures in a row. The client's writes also wait, from a second up to a minute |
| A permanent refusal of a message that is not the reply: a reaction or a GitHub check run | Partly refused | Delivery of that message stops and is recorded, as above. The circuit does not count it, and the reply is still written. A refused check run is raised in the inbox once per run and client, apart from the reply. A refused reaction is raised nowhere. The client's connection health is unhealthy and names the refused write and, for GitHub, the permission to add, until a write of the same kind is accepted again |
| Five refused writes in a row | Circuit open | Every write of the client is paused for a minute. Then one write probes: accepted, the circuit closes; refused, it stays open for twice as long, up to 15 minutes |

While a client's writes are held, its `Flush` is not called, the wrapped
store lists nothing pending and the transport sends no write. Reads are not
held, except a read that counts against a resource whose own limit is
paused, such as a GitHub search. The numbers are `egressguard.Policy`; `platform.Config.EgressPolicy`
overrides them.

A stopped message is one failure, shown where a failed run is shown: an inbox
message of kind `failure` on the run, whose text is the refusal. The run itself
is unchanged, and its answer is in its session. A held client is reported in
its connection health (`ConnectionHealth`, unhealthy with the reason and the
time writes resume) and in the log.

A run's reply is its comment, its review or its Slack message. A reaction
only acknowledges the run (`egressguard.Acknowledgement`). A check run shows
its status (`egressguard.Status`), and a required check that is never created
blocks a merge, so its refusal is still raised. `deliveryRole` in
`internal/platform/egress_guard.go` gives each message its role through the
guard's `Config.Role`. The refused kinds are kept with the client's health in
the state store, so a restarted process, or another one, clears a kind when a
write of it is accepted. A GitHub App without the **Issues** write permission is refused every
reaction on an issue or a pull request ("Resource not accessible by
integration"), while its comments on a pull request may still go through
**Pull requests** write. GitHub's
[permissions list](https://docs.github.com/en/rest/authentication/permissions-required-for-github-apps)
places `POST /repos/{owner}/{repo}/issues/{issue_number}/reactions` and the
issue comment reactions under Issues, and review comment reactions under Pull
requests. The GitHub classifier puts the permission to add in the refusal's
`hint`, and the connection health shows it.

Log lines, each with `connector`, `tenant` and `client`:

- `egress: write refused, delivery of this message has stopped` (error; a
  warning with `optional=true` for a reaction or a check run)
- `egress: rate limited, every write of this client is paused` (warn)
- `egress: rate limited, calls to this rate-limit resource are paused` (warn,
  with `ratelimit_resource`)
- `egress: calls to a rate-limit resource resumed` (info, with `resource`)
- `egress: circuit open, every write of this client is paused` (error)
- `egress: write failed, backing off` (warn)
- `egress: writes resumed` (info)

## What a refusal says

A refusal keeps the status, GitHub's `message` and `documentation_url` (read
from a JSON body, capped at 300 and 200 bytes, the URL only on a GitHub
documentation host), `x-github-request-id`, `retry-after` and the
`x-ratelimit-*` headers. For Slack it keeps the error code. Nothing else of a
response is read into a log, an error or a record: a body that is not a JSON
object contributes nothing, and anything shaped like a credential is cut out
of the message. The response body handed back to the connector is rebuilt
from those fields, so the connector's own errors carry them and nothing more.

## Feedback polls and status reactions

The platform reads the reactions on each delivered GitHub answer, one answer
per client every 15 seconds across every replica, for feedback
(`pollSurfaceFeedback`). The poll is claimed: a replica that finds the
client's cursor due moves the cursor's time on at the version it read, and
only the replica whose write lands reads GitHub. The read runs under a guard
attempt, so the platform learns GitHub's status:

- A failed read waits out a backoff on the answer's own poll row: 30 seconds,
  doubling up to 15 minutes. The cursor moves on, so one answer never holds
  the client's other answers.
- Three reads in a row that GitHub answers 404 or 410 for the answer's own
  reactions mean the answer, or the issue it was on, was deleted. The poll
  row is removed, one `info` line says so, and nothing reads it again, on any
  replica or after a restart. A 404 for anything else the poll reads, such as
  a file that a later commit renamed, is a failed read like any other.

A message whose delivery state cannot be updated for a reason no provider
call explains (a store that failed, a state that does not decode) is held
alone by the guard: 2 seconds, doubling up to 5 minutes. The wrapped store
leaves it off the pending list until then, so the client's other messages
are flushed on every tick.

A run's status reactions (eyes, rocket, confused, -1) are its own. GitHub
keeps one reaction per account, content and subject, so all runs of one App
on one comment share the App's reactions. `pkg/integrations/github` records
which delivery owns each of them, by the id GitHub returned to that
delivery's own create call (`github_reactions` in the state store, or in
memory with no store). Inside a status delivery it lists only the reactions
the delivery owns, and removes one from GitHub only when no other delivery
owns it. A delivery that takes a reaction while another removes it gets it
back, created again.

An eyes of the App that no delivery owns is stale, because no run ends on
eyes. A lost answer to a create, a process that stopped between a create and
its record, and runs that were working at a deploy leave one. The next
delivery on the subject takes it: it keeps it while it works and removes it
when it ends. The App's reactions are told apart by the App's user id (from
a reaction it owns, or `GET /users/{login}`) and its login, never by content
alone. A final status that no delivery owns is left alone, because it may be
the only record of how an earlier run ended. Reactions of people, other Apps,
other runs and other clients are never taken for a delivery's own.

## Limits

- The guard is per client and per process, and shares what the provider
  asked for. A rate-limit pause is kept in the state store (`egress_pauses`,
  one record per client, the later end kept), and each replica's guard reads
  it at most every 5 seconds, so a pause GitHub or Slack asked of one replica
  holds every replica's writes of the client within 5 seconds. A pause a
  replica adopts adds no strike there and is not reported to the connection
  health again. A store that cannot be read holds nothing. The circuit is
  still each replica's own: it opens from that replica's refused writes. A
  stopped message is shared: it is in the state store.
- Two replicas that hold the same pending message at the same moment may each
  send it once before either records the refusal.
- A stopped message stays stopped. Granting the permission delivers the next
  run, not the stopped one.
- The guard sees HTTP. A client whose API the embedding program supplies
  (`Config.SlackAPI`, `Config.GitHubAPI`) or a `Connection` it built is not
  guarded.
- The pending list is read 256 messages at a time, oldest first. Messages that
  are backing off are skipped after they are read, so a page of them delays
  newer ones until they are delivered or stopped.

## What the runtime should do

The guard exists because the connector's delivery engine
(`humagen-sdk/orchestration/connectors/internal/sink`) has one policy for every error:
stay pending, retry on the next event and the next flush. These are the
changes that belong there, in the Humagen SDK. Each one retires a part of the guard.

1. Let a surface say what an error means. `Surface.Create` and `Update` return
   a plain error; the engine should accept a typed one (permanent, retry
   after a time, transient) and the HTTP client (`internal/httpjson`) should
   produce it from the status and headers, which it has and discards.
2. Stop a message on a permanent error: clear `pending`, keep the reason in
   its saved state, return an error egress treats as permanent, and expose
   the reason to the host. Today `write` leaves `dirty` set for every error
   (`sink.go`, `write`).
3. Keep a next-attempt time and an attempt count in the saved state, and have
   `Pending` return only messages that are due. Today `Flush` writes every
   pending message on every call (`sink.go`, `Flush`), and `due` returns true
   for every event of a message with no handle.
4. Give `Flush` a per-connector pause the surface can set from a rate limit,
   so nothing is read or locked while it lasts.
5. Bound a pending message's life: a message that has been pending longer
   than a host-set age is stopped, as egress already drops events older than
   its maximum age.
6. Do not copy a provider's response body into an error. Keep named fields.
7. Let a caller read a failed call's status. `PollFeedback` returns the
   `httpjson.Error` of a read, which no package outside the connectors can
   inspect. Export the status (or a sentinel such as `ErrGone` for 404 and
   410), and have `PollFeedback` treat a deleted answer as finished itself.
8. Key status reactions by delivery. `reactionSurface.set` matches the App's
   reactions by login alone and removes any of its lifecycle contents, so one
   run's end removes another run's reaction on the same comment. Keep the
   reaction ids a delivery created in its own state, match the App's user id
   as well as its login, and remove a reaction only when no other delivery
   on the subject wants it.

`TestTheRuntimeConnectorAloneRetriesARefusedWriteOnEveryFlush` in
`pkg/integrations/github` pins the engine's present behavior and fails when it
changes.
