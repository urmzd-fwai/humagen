# Upgrading

## Agent trace scope renamed

If you export agent traces (`telemetry.agents.endpoint`), the SDK's model
and tool spans now carry the instrumentation scope `humagen/agent`. They
carried `humagen/saige` before. Update any trace query, dashboard or alert
that filters on the old scope name. The `humagen/turn` and `humagen/http`
scopes are unchanged. See
[OpenTelemetry](../reference/spec.md#opentelemetry).

## Local model servers use the OpenAI-compatible settings

Existing configurations keep their `base_url`. For new configurations,
`humagenctl setup` suggests `http://127.0.0.1:8000/v1`. Enter your own
server's API root if it listens elsewhere. See
[OpenAI-compatible servers](../reference/openai-compatible.md) for the
requests it needs to accept.

Two exports have been removed. In Go, replace the local server URL
constant in `pkg/dense` with your configured API root in
`dense.HTTPConfig.BaseURL`. Use `"http://localhost:11434/v1"` to keep
the previous constant's value. Leaving the field empty sends embedding
requests to OpenAI. In a web client, replace the local provider's brand
icon with `ServerIcon` from `@humagen/renderweb`.

## Release archives hold humagenctl alone

From this release each archive (`humagen_<os>_<arch>.tar.gz`) holds
`humagenctl` and no `humagen` link to it. The `humagen` name belongs to the
[Humagen CLI](https://github.com/urmzd/humagen-cli), a separate program that
talks to the server only through its API. The image and the chart do not
change: they run `humagenctl`.

An installer saved from an earlier release copies `humagen` out of the
archive, so it fails on this one. If yours did, or you are unsure:

1. Run `install.sh` again from `main`. It installs `humagenctl` only.
2. Run `humagenctl version` to see the server you now have.
3. Check what `humagen` is: `install.sh` says when the `humagen` in its
   directory is the earlier server. Remove that file.
4. Replace `humagen` with `humagenctl` in scripts and units that run the
   server.
5. Install the CLI from `urmzd/humagen-cli` if you want the `humagen`
   command.

## Suggestions a person keeps dismissing are muted

From this release, when one person dismisses three suggestions of the same
kind within 90 days, that kind is muted for them. It is no longer raised
for them or listed to them, and the Undo notice says so once. To see a
muted kind again, use Turn On in Your settings > Notifications, or Undo on
the dismissal that muted it; only dismissals after that count toward
muting it again. The kinds are saved in
the person's preferences as `muted_suggestions`; `unmute_suggestions` on
`PATCH /api/v1/preferences` turns named kinds on and leaves the others as the
server has them.

## A daily limit on housekeeping

Housekeeping is the model work the platform does on its own: naming
sessions, memory and conversation notes, history summaries and the approval
agent's decisions in Auto sessions. From this release it has a daily limit
of its own, on top of the workspace's spend and token limits. Left unset,
`workspace.housekeeping` is 2,000 runs and $5 a UTC day across those jobs.
Alert triage is counted but not held by it.

At the limit each job does without its model until the UTC day ends or the
limit is raised. A session keeps its first-message title, no note is
written, history keeps only its extract, and approval questions in Auto
sessions wait for a person. The first job held that day raises one
workspace alert to admins, which resolves itself as the day ends, or once
a raised limit is applied and the day is under it.

A busy workspace may reach the defaults. To raise the limit, set it in the
`Platform` document of the spec file and restart the server, which applies
it at start:

```yaml
kind: Platform
spec:
  workspace:
    housekeeping:
      daily_runs: 5000
      daily_spend_micros: 20000000 # $20
```

A field left out takes its default, and zero starts or spends nothing.
Removing the `housekeeping` block returns the workspace to the defaults at
the next start. There is no console control for it yet. `GET /api/v1/usage` reports today's
runs and spend under `housekeeping`.

## Notification defaults for new people

A person with no saved preferences now starts with Urgent alerts,
approvals and questions at once, Normal alerts in a digest, and everything
else off. Before this release every kind was off. A person whose
preferences were saved by an earlier release keeps them as they were
written. Change these in Your settings > Notifications.

## Time zones taken from the browser

The first time a person's preferences are read in the console, it saves the
browser's time zone as theirs, but only while they have not set one. A
zone saved by an earlier release reads as set unless it is UTC, so a person
whose saved zone is UTC gets the browser's zone in its place at their next
sign-in. That includes someone who chose UTC on purpose; they can choose it
again in Your settings > Notifications, and it is not replaced after that.
A zone saved as `Local` by an earlier release, which meant the server's own
zone, reads as UTC and not set: schedules, quiet hours and an agent's
questions about a schedule all read it as UTC, and the browser's zone
replaces it at the next sign-in, as it replaces a saved UTC. Any other zone
is kept, and so is any zone saved after this release. People who never use
the console stay on UTC.

## The housekeeper is a platform role

An agent named `housekeeper` is now a platform role, as the approval agent
and the skill runner are. The API refuses it with 400 as the agent of a
schedule someone adds or changes, a session's handoff or the agent that
answers a session, an app's default agent or one of its GitHub rules, and a
repository's agent. The console's pickers no longer offer it.

A workspace that already has its own agent named `housekeeper` keeps that
agent, and the platform's housekeeper is not added. The rule holds for it
all the same. Schedules, rules and defaults that already name it keep
running, but a change to one must choose another agent. If the agent is
meant to take work, create it under another name and point them at that.

## Server command renamed to humagenctl

The server executable is now `humagenctl`. The `humagen` name belongs to the
workspace client in `urmzd/humagen-cli`. The image runs `humagenctl` as its
entrypoint, so the chart and the compose project need no change. The image
also keeps `/usr/local/bin/humagen` as a link to `humagenctl`, so a Job,
`docker exec` runbook or `--entrypoint` that names the old path still works;
move those to `humagenctl` when you can.

1. Replace `humagen` with `humagenctl` in systemd units, scripts and runbooks
   that run the server, for example `humagenctl serve` and `humagenctl migrate`.
2. Replace `go install github.com/urmzd/humagen/cmd/humagen` with
   `go install github.com/urmzd/humagen/cmd/humagenctl`.
3. Rerun `install.sh`. It installs `humagenctl` and leaves an existing
   `humagen` in place. Remove that file if it is the earlier server.

Release archives keep their names. Archives of the releases that made this
change also held `humagen` as a link to `humagenctl`; later ones do not (see
[Release archives hold humagenctl alone](#release-archives-hold-humagenctl-alone)).

## Humagen SDK import path

Humagen exposes types from `github.com/urmzd/humagen-sdk`. When you upgrade
Humagen, update SDK imports in your program and any dependencies that exchange
SDK types with it. Go treats types from the old Saige import path as separate
types.

## Person IDs for IAP and OIDC

New sign-ins use a tenant-specific `person:` ID. Existing subject grants prevent startup until replaced.
A group mapping, domain grant, or grant to everyone also prevents startup.
Existing runs, credentials, project memberships and account links keep their stored owners.
Transfer each legacy Tailscale identity before enabling primary OIDC or IAP sign-in.

On a private database restore, run `humagenctl migrate ownership-inventory -tenant NAME`
with `HUMAGEN_POSTGRES_URL` set to the restore. It reports candidate Tailscale
references by store, including the legacy and current state and run ledger tables.
The counts can include historical text. Check encoded keys and encrypted records
through their owning stores before planning a transfer.

### Transfer a verified identity

Use a fresh, protected backup and rehearse on a private restore. Verify the
legacy identity and its destination account independently. Use the exact
issuer and immutable subject from the verified identity. Email is insufficient.

1. Stop every server and worker that writes to the database. Rename the legacy
   tables first with the command below.
2. Prepare a private mapping file. Generate a fresh `person:` ID from 16
   cryptographically random bytes encoded as unpadded, uppercase Base32.
   Reserve the same ID for the destination account's explicit policy grants.
3. Provide the existing `HUMAGEN_CONNECTION_KEY` through the environment when
   the tenant has encrypted connections. Never put the key in the mapping file.
4. Run `humagenctl migrate ownership-transfer -mapping FILE` on the restore.
   This executes all writes in a transaction and rolls it back.
5. Run with `-apply` on the restore. Verify a second run reports an already
   transferred mapping. Test access to a private session, a linked account,
   and a project membership with the new identity.
6. Repeat on the backed-up production database with its writers stopped.
   Install the explicit person-ID grants before starting the new workloads.

```json
{
  "tenant": "default",
  "legacy_subject": "tailscale:example@github",
  "person_id": "person:ABCDEFGHIJKLMNOPQRSTUVWXYZ",
  "issuer": "https://accounts.google.com",
  "issuer_subject": "verified-immutable-subject"
}
```

The transfer cannot merge people or replace an existing sign-in binding. Existing
record keys at the destination cause the transaction to roll back. Pending
browser consent for the legacy account must restart. Free text and historical
audit event payloads retain their original content. A run that can still execute
must finish or be stopped before transferring its actor.

Steps an operator runs once, after a release that needs them.

## Legacy PostgreSQL table names

Databases with a `warp_state` table or `fiber_*` orchestration tables need
the in-place table rename before starting this version. Back up the database
and stop every Humagen server and worker that writes to it. Set
`HUMAGEN_POSTGRES_URL` to the existing database.

1. Run `humagenctl migrate legacy-postgres-tables` to preview the changes.
2. Run `humagenctl migrate legacy-postgres-tables -apply` to rename the tables
   in one transaction. If both names exist for a table, the command stops.
3. Start the new version after completing its sign-in and ownership
   prerequisites. For rollback, stop Humagen and restore the pre-upgrade
   database backup before starting the old binary.

## Orchestration imports

Update SDK imports in programs that build on Humagen. Import the connector,
event, and turn types from `github.com/urmzd/humagen-sdk/orchestration/...`.
Use that same package path for bus, runtime, and isolation types.

Rebuild programs that implement `humagen.Peer` or register a bus, model, sandbox,
or tool source. See the [changelog](https://github.com/urmzd/humagen/blob/main/CHANGELOG.md) for the
configuration and storage changes.

## Reviews are a tool call

From this release a run reviews by calling `submit_review`; Humagen no
longer reads a review from an answer. A run asked for a review that ends
without the call fails, with the reason in its error.

- Every run asked for a review is offered `submit_review`, whatever its
  agent lists. The built-in `code-reviewer` is told to call it.
- Rewrite any agent whose instructions ask for an answer in
  `humagen.review.v2` or `humagen.github.review.v1`, or the id from before
  the rename:
  ask it to call `submit_review` once with its verdict, summary and findings
  ([GitHub](../reference/github.md#submitting-a-review)). Until then its
  review runs fail and post nothing.
- Runs stored before this release keep their reviews: the console draws them,
  saves them and takes feedback on them. They are not listed among reviewed
  pull requests, which read the reviews runs submitted.
- A review run in flight when the new binary takes over ends without the
  call, and fails. Ask for the review again.

## A person's briefing and notes stay with that person

From this release a person's briefing, and the personal notes they let into
a project, go with a turn only where that person alone reads the answer:
their own private console conversation, a direct message with the Slack
app, or a run in their own project with no conversation. Nothing needs to
be run.

- A shared conversation, a session someone else was brought into, a
  schedule's session and a run of a shared project (`POST /api/v1/runs`
  without a conversation) no longer get them.
- They are sent for that turn only, ahead of its request. A session's
  transcript and a run's recorded text no longer keep them.
- A session started before this release whose agent was sent someone's
  briefing or notes keeps them in its transcript. Once anyone else reads
  that session, every later turn in it, its starter's too, is answered as a
  handed-off session is: on its own, sent the conversation, and never that
  transcript. The session is read once for this, on its next message.
- Replace every process at once, or stop the old ones before the new ones
  answer. A process still on an earlier release does not mark a session it
  sends a briefing in, so a session it answers after a new process read it
  is not found holding one.

## Restricted channels and rolling back

**Warning: once any channel is restricted, do not run a binary from before
restricted channels against the same database.** A channel's `members` are
kept in their own records (`cm:` keys in the `projects` namespace), apart
from the channel's record, so no write of the channel drops them. A binary
from before restricted channels does not know those records: it refuses to
load a workspace that has one, and that workspace's projects stop answering
until a newer binary runs. It never reads such a channel as open.

- **Rolling deploy:** finish the rollout before anyone restricts a channel.
  An older replica that is still running refuses the workspace from the
  first restriction on.
- **Rollback:** first remove every channel's `members`, with
  `PATCH /api/v1/projects/{name}/channels/{channel}` and `"members": null`, or
  by removing the field from the platform file, and check that no `cm:` or
  `cx:` record is left. A `cx:` record stands for a deleted project whose
  restricted channels its tombstone keeps; it goes only when that name is
  taken again, so rolling back past one needs the snapshot. Otherwise,
  restore a snapshot taken before the first restriction. Removing members
  opens those channels to their projects' readers, so do it only when that
  is acceptable.
- **A reused name:** taking a deleted project's name again removes its `cx:`
  record, so the check above passes, yet an older binary would read that
  project's old restricted threads through the new project's roles. Once a
  deleted project's name has been reused, do not roll back past this release.

## The entry agent uses each person's plugins

From this release the entry agent (`humagen`, or `branding.entry_agent`)
holds `person_tools`. In a workspace whose `run.ceilings.tool_servers` allows
a host, a person who connected a plugin there and approved its tools can ask
the entry agent to use it, with no separate agent. Nothing changes where no
host is allowed, or for a person who connected nothing.

- Plugins work only where the person alone reads the conversation: their own
  private conversation in the console, or a direct message with the Slack
  app. Elsewhere the entry agent says to ask in a direct message.
- Every write waits for that person's approval. The approval agent never
  approves it in Auto.
- Once a conversation has used a plugin, a call to another agent, a web
  fetch or any other tool that sends data out waits for that person's
  approval. A call that also needs someone else's approval is refused there.
  A conversation whose plugins were used before this release is held this way
  from the next time they are used in it.
- An agent you declared only to use plugins, such as a `plugins` agent, is no
  longer needed: the entry agent cannot call it with the person's tools, since
  a called agent acts for nobody. Remove it from the Platform document, then
  retire it in the console.

To keep the entry agent from using plugins, list the tools runs may keep in
`run.ceilings.tools` ([run settings](../reference/spec.md#run-settings)) and
leave `person_tools` out. The list takes away every tool it does not name,
background tools included, so name each tool your agents use. To turn plugins
off for every agent, remove the hosts from `run.ceilings.tool_servers`.

## An agent that loads any skill also loads a person's own

From this release an agent whose `skills.loadable` is `[*]` may also load the
published personal skills of the person it works for, in that person's own
private conversation in the console or a direct message with the app, never
where others read. A workspace or project skill of the same name always
wins, and an agent that lists skills by name loads only those from the
project chain, as before. To keep an agent to the project chain, list its
skills by name instead of `[*]`.

## Reading linked accounts

From this release a GitHub or Slack user acts for the person who linked
their account in the console (Settings, Connected accounts), and the
client's people map is read only for a user nobody linked
([connections](../reference/connections.md#reading-a-link)). Nothing changes
for a deployment that keeps its map, except that a person who links and
whom the map names otherwise now acts as themselves, and the server logs
the disagreement. On GitHub a linked person acts for themselves only while
the policy grants their subject `runs:write`; otherwise their link acts for
nobody, and the map is not read in its place. Someone who asks without a link is told once in each
conversation how to link, while linking is configured.

### Turning on GitHub account linking

1. Set a `connections` block with an `encryption_key`
   ([spec](../reference/spec.md#service-connection-authorization)). Its
   `redirect_url` is `server.public_url` followed by `/connections/callback`
   unless set.
2. In the GitHub App's settings (General):
   1. Set **Callback URL** to that `redirect_url`, for example
      `https://humagen.example.com/connections/callback`.
   2. Generate a **client secret**.
   3. Turn on **Expire user authorization tokens**.
   No user permission is needed: Humagen reads `GET /user` once and
   revokes the token.
3. Give Humagen the app's client: `connections.github` (`client_id`,
   `client_secret`) where the console installs the app, else the
   environment:

   ```sh
   export HUMAGEN_GITHUB_CLIENT_ID=Iv23li...
   export HUMAGEN_GITHUB_CLIENT_SECRET=...
   ```

   A client id with no secret stops the server at start.
4. Restart, and check that Settings, Connected accounts offers GitHub.

Slack's Sign in with Slack is turned on the same way
([connections](../reference/connections.md#turning-it-on)).

### Retiring the people map

The map (`github.people`, `HUMAGEN_GITHUB_PEOPLE`, `slack.people`,
`surfaces.slack.people`) is optional. Retire it once the people it names
have linked:

1. Have each person in the map link their account under Settings,
   Connected accounts. Someone the map names who has not linked is told how
   in the next conversation they ask in.
2. Grant each of them `runs:write` by subject in the workspace's policy
   (`grant operator to subject "..."`). A GitHub or Slack event carries no
   sign-in, so a role held through a group does not count, and on GitHub a
   linked person without it acts for nobody and may not ask.
3. Check who linked: an administrator lists them on the GitHub or Slack
   app's sheet, or with `GET /api/v1/clients/{id}/accounts`.
4. Compare the list with the map. A log line `the link wins` names a user
   whose link and map disagree; the link is the one read.
5. Remove the map: unset `HUMAGEN_GITHUB_PEOPLE`, clear `github.people` or
   `slack.people` on the client, or drop `surfaces.slack.people`. An app the
   server starts under `tailscale` sign-in keeps its client record with no
   `people`; under another sign-in, keep `machine` so it does.
6. Restart. A user nobody linked now acts for nobody, as an unmapped one
   always did.

`humagenctl migrate sessions` reads links too, so run it after people link if
past GitHub runs should be filed for them.

## Mapping people for the Slack webhook connector

The Slack webhook connector (`/connectors/slack`) starts and continues runs
only for a person who linked their Slack account in the client's team, or
whom the team maps
([who can start and stop a run](../reference/slack.md#who-can-start-and-stop-a-run-on-the-webhook-connector)).
After this release a Slack client whose team nobody linked or mapped in
starts no runs, and the server says so at start, once for each such client:

```
humagen: Slack client "default-slack" in workspace "default" maps no people and nobody linked a Slack account in its team, so its webhook connector starts no runs until people link their Slack accounts under Connected accounts or are mapped for its team ...
```

Have the people who should ask link their Slack accounts
([reading linked accounts](#reading-linked-accounts)), or map them, and
grant each one `runs:write`:

1. Map each Slack user id to the person it is, in `slack.people` of an
   enabled Slack client of the same team: on the client itself through
   `PUT /api/v1/clients/{id}` or Settings, Apps, or on the Slack app's
   record with `surfaces.slack.people` in the Platform document
   ([clients](../reference/clients.md#people-a-slack-app-answers-for)). A
   client that maps people names a `slack.machine`.
2. Grant each mapped subject `runs:write` in the workspace's policy by
   subject (`grant operator to subject "..."`): a Slack message carries no
   sign-in, so a role held only through a group does not count.
3. Make each of them a member of any project a bound Slack channel files
   into.

The default client the `HUMAGEN_SLACK_*` variables make has no people of its
own and is not changed through the API. Its team's people come from another
Slack client record of the same team, such as the one
`surfaces.slack.people` keeps; without `HUMAGEN_SLACK_APP` no second client
can be made for its team through the API. A connector an embedding program
passes as a `Connection` has no client record and starts no runs on Slack:
make a client for it instead.

A run is stopped from Slack by a mapped person or by the Slack user who
asked for it. Ratings by reaction are unchanged.

## Filing past work into sessions

A mention on a GitHub pull request or issue opens or continues that place's
session ([GitHub sessions](../reference/github.md#sessions)). A run from
before that release is a conversation of its own, and Recent and Sessions do
not list it. Neither do they list a conversation from before sessions (a
`th-` thread, a Slack thread or direct message among them). `humagenctl migrate
sessions` files that work into sessions once.

```
humagenctl migrate sessions -state postgres [-tenant NAME] [-server-tenant NAME] [-apply]
```

| Flag | Default | Meaning |
|------|---------|---------|
| `-state` | `postgres` when `$HUMAGEN_POSTGRES_URL` is set, else `memory` | The stores to read and write. The command refuses `memory`, and a database that holds no runs: both have nothing to migrate. It writes through the stores, never with SQL |
| `-tenant` | every tenant the run index holds | One tenant only |
| `-apply` | off | Write the changes. Without it the command writes nothing and prints what it would do |
| `-server-tenant` | `default` | The tenant the server's `-tenant` names. The clients the server's environment configures (`HUMAGEN_GITHUB_*`, `HUMAGEN_SLACK_*`) are never stored, so the command builds them in this tenant from its own environment, as `serve` does |
| `-allow-empty-store` | off | For tests only: run against the in-memory store or an empty database |

The output starts with the store, the environment's clients it built, and
the tenants it read, then how many runs of each tenant it read. Check them before you go on.

### What it changes

| Past work | What the command does |
|-----------|-----------------------|
| A GitHub run that a mention on a pull request or issue started | Files it in that place's session, the one a mention there opens now: the same key, `github://<owner>/<repo>/pull/<n>` (or `issues/<n>`) and the agent that answered first. It opens the session when there is none, oldest run first |
| The runs in that run's conversation | Moves them into the session's conversation, so the session lists them as its turns and the old conversation is no longer listed |
| A run of the session's owner | Binds it to the session's record, in the order the runs were asked and ahead of any newer run bound already, so the session's latest run stays its newest. A run the runtime bound when it ran stays bound once |
| The conversation's title in the run index | The pull request's or issue's title, from the run's trigger |
| The person who asked | Adds the person the GitHub client maps the login to now (`github.people`). A login mapped to nobody adds nobody. The session is private to these people, as a new one is, and gets no Slack audience record |
| The session's times | Dates the session from its work: started when its first run was asked, last active when its latest run or message was. Recent and Sessions then list it where that work falls, not at the time the command ran |
| A session the command finds | Dates it from its runs, and changes nothing else, when its record was created after the first run the command files in it had ended. That is a session an earlier run of the command opened, which that release dated at the time it ran, so it sat at the top of Recent. It is also a session a mention opened on a pull request or issue that has older runs: the command files those runs in it, and the session then starts when the oldest of them was asked. An archived session that is not deleted is dated the same way, and stays archived. A session whose first run is the mention that opened it is left as it is, while that run is queued or running and after it ends. A session whose first run is another run that has not ended, such as one that stopped before it reached an ending, is left as it is too, with a `github session not dated` line that names the run. The servers keep running during the command, so a mention may open a session while it reads |
| A session's last activity | The time of its latest run or message. It is never earlier than the latest message in the session when the command writes. A later change that is neither, such as a person added, does not count as activity |

### Conversations from before sessions

| Past work | What the command does |
|-----------|-----------------------|
| A conversation from before sessions (a `th-` thread) that names one agent | Adopts it as that agent's session under the id it has. Its messages, the runs filed in it and every link to it stay under that id, so nothing moves and no link breaks. Its record gains the session and its one agent; the session store gains a record under that id |
| A Slack thread or direct message from before sessions | The same, at the Slack thread's address. Replies on Slack keep reaching it, now as a session's |

The agent a conversation becomes the session of is the one it names as its
default, else the one agent it selects, else the first agent that answered
in it, else, on Slack, the client's default agent.

When it is adopted, a conversation is read by the people who read it
before, and by nobody else:

- It stays in its project and channel, shared or private as it was, with
  the same participants. A shared conversation is read by everyone who reads
  its project. A private one is read by its participants. A Slack
  client's machine reads the threads on its surface.
- A session is also read only by those who read its agent. The command
  adopts a conversation only when everyone who reads it reads that agent
  too. Any other conversation is left, and its line says why.
- Nothing is read across tenants. The command reads and writes one tenant
  at a time.
- A Slack reply in an adopted thread does not change who takes part. A
  session that Slack starts now follows the members of its Slack
  conversation; an adopted one keeps the people it had.

Nobody gains a conversation by its adoption. Afterwards, someone can stop
reading one they read before, in these cases:

- A session is read only by those who read its agent. If the agent later
  moves to a project some readers do not read, such as one kept to its
  members, those readers stop reading the adopted conversation. As a
  conversation, it did not depend on the agent.
- The session has one agent, and that does not change. The conversation's
  default and selected agents are set to it, so a person can no longer
  select another agent there. A message can still tag another agent.
- A private Slack thread that is adopted keeps the people it had. People
  who join its Slack conversation later are not added, and they do not
  read it in the console. This holds for a reply posted by the Slack app
  and for a message sent with a `slack` ref that names the thread.

A person's untagged message in an adopted conversation is answered by its
agent, as in any session. Before, the console ran only the agents a message
tagged.

### What it leaves

| Past work | Why |
|-----------|-----|
| A conversation that names no agent, and that no agent answered | A session belongs to one agent |
| A conversation that selects several agents, or whose default and selected agent differ | A session has one agent |
| A conversation whose agent is gone, or may not answer in its project | Not everyone who reads the conversation reads that agent, or nobody does |
| A Slack thread whose agent lives in a project the Slack client's machine does not read | The machine reads the threads on its surface, and a session is read only by those who read its agent. The machine reads an agent of the workspace, and an agent of a project open to everyone or to the machine itself |
| A Slack thread whose client is not in the store, and a thread on any other surface | Its address cannot be worked out |
| A conversation nobody started, a read-only one, one that answers an announcement, and one that continues another conversation or an import | A session is none of these |
| A conversation from before threads, kept under its first run's id | A session's id is its own |
| A conversation that someone changed, archived or deleted while the command read it | Who reads it may have changed. The command removes the session record it wrote for it, and the next run decides it again. If a run was bound to that record in the meantime, the record is kept, the line says so, and the next run decides the conversation as the agent that record names |
| A second conversation of one Slack thread, one per Slack app of the team, for the same agent | One place is one session. The oldest is adopted, and the others keep reaching their app as conversations |
| An archived conversation | It is not listed and not changed. A session record that a stopped apply wrote for it is removed, and listed as `unfinished adoption removed` |
| A GitHub run that used its asker's private context | Filed with other people who asked there, they would read it |
| A GitHub run whose place's session was deleted | Nothing is filed in a deleted session, and it is not dated |
| A GitHub run that no mention on a pull request or issue started (an automation, the automatic review) | New runs of these kinds are not filed in sessions either |
| A GitHub run filed in another project than its place's session | A run is not moved between projects |
| A GitHub run of a second GitHub client on the same repository, when the first client's session of that place has the same owner | The first client holds that session. A mention there now is left its own conversation too |

The command lists each of these with its reason.

### Running it

There is no undo. Restoring the backup also loses everything the servers
wrote after it: messages, runs and sessions.

The people map comes from the GitHub client. A client the environment
configures (`default-github`, from `HUMAGEN_GITHUB_PEOPLE`) is never stored:
the command builds it from its own environment, so run it where the server's
environment is, such as inside the server's pod. A client made in the
console or by a spec is read from the database. Without the map, the
sessions get no people, and past runs that every member read until now are
read by administrators alone. Do the steps in this order:

1. Deploy the release that has the command, with `HUMAGEN_GITHUB_PEOPLE`
   set to each GitHub login and the person it is, as
   `login=subject,login=subject`.
2. Confirm that the GitHub client has the map: read it with
   `GET /api/v1/clients/<id>` and check that `github.people` lists each login.
3. Back up the database.
4. Run the dry run in the server's environment. It writes nothing:

   ```sh
   HUMAGEN_POSTGRES_URL=... humagenctl migrate sessions -state postgres
   ```

5. Read the output.
   - `store:` and `tenants:` must name the production database and
     workspace, and each tenant must read more than 0 runs.
   - `environment clients:` must name the server's GitHub client in the
     server's tenant, such as `default-github in tenant default`. Set
     `-server-tenant` when the server runs with another `-tenant`.
   - There must be no `WARNING` line. A warning names a GitHub client with
     no people map, or one that is gone or turned off. Fix it and go back to
     step 2.
   - Each line is one change, or one thing left and why. The counts at the
     end of each tenant say how many of each kind, and the last line says how
     many changes an apply would write.
   - Each `conversation adopted` and `slack conversation adopted` line says
     the agent, where the conversation is filed and who reads it. Check a
     few against the console before you apply.
6. Apply it:

   ```sh
   HUMAGEN_POSTGRES_URL=... humagenctl migrate sessions -state postgres -apply
   ```

7. Run the dry run again. It must end with `would write 0 changes`. An
   adopted conversation is now listed as `conversation already a session`.
8. Open the console as a person who asked on one of the pull requests. Find
   the session in Recent and in Sessions. Open an adopted conversation by
   its old link, as one of its participants and as someone who is not.

It is safe to run again. A second apply writes nothing. An apply that
stopped part of the way is finished by the next one: a conversation whose
session record was written and whose own record was not is still a
conversation, and the next apply adopts it as the same agent's.

The servers can keep running. The command writes each record at the version
it read, as a server does, and a second run finds what the first one did.

### Dating sessions an earlier run opened

A release before this fix dated each session the command opened at the
time the command ran. Run the same command again to date those sessions
from their runs. There is no extra flag.

1. Run the dry run. Each session to date has a `github session dated from
   its runs` line with its new times and its old ones.
2. Apply it with `-apply`.
3. Run the dry run again. It must end with `would write 0 changes`.

A session whose runs carry no time has a `github session not dated` line
and is left with the times it has. So does a session whose first run never
reached an ending, such as one that stopped while it ran, unless that run
is the mention that opened the session: its line names the run.

## Journaling each request as it was asked

From this release, which runs SDK v0.52.1, the thread journal records
each turn's request as it was asked: the trigger's context, then the
request's text, with its attachments. Each turn retrieves its own passages
from its knowledge sources for its own request, and they stay on that
turn's record. A turn from before
this release journaled its request together with the passages it retrieved,
and later turns in the same thread are shown that text as the conversation
so far. `humagenctl migrate journal` rewrites each journaled request to the
request as it was asked, once.

Apply it only once every server and worker runs this release. A process
on an earlier release still journals each request with its passages, and
an entry it journals after the command has read its thread stays as it was
written.

```
humagenctl migrate journal -state postgres [-tenant NAME] [-unmatched leave|replace] [-apply]
```

| Flag | Default | Meaning |
|------|---------|---------|
| `-state` | `postgres` when `$HUMAGEN_POSTGRES_URL` is set, else `memory` | The stores to read and write. The command refuses `memory`, and a database that holds no runs. It writes through the stores, never with SQL |
| `-tenant` | every tenant the run index holds | One tenant only |
| `-unmatched` | `leave` | What to do with a request that is not matched to its run: `leave` lists it and leaves it, `replace` sets it to `[the request is not kept]` |
| `-apply` | off | Write the changes. Without it the command writes nothing and prints what it would do |
| `-allow-empty-store` | off | For tests only: run against the in-memory store or an empty database |

### What it changes

| Journal entry | What the command does |
|---------------|-----------------------|
| A request journaled with the passages its turn retrieved | Sets it to the request as it was asked, read from the run's input in the run ledger. Every record of the entry (its place in the thread, its index by run, and its index by surface message when it has one) is written together, each at the version read |
| A request already as it was asked | Leaves it. When the ledger no longer holds its run, or cannot read the run's input, the request as it was asked is read from the trigger the run index holds for the run |
| A request whose run the ledger does not hold, or whose text is neither of these | Lists it as `request not matched` with the reason, and leaves it. With `-unmatched replace` it sets it to `[the request is not kept]`, which keeps the entry's place in the thread and its attachments, when its text may hold passages. A text with no blank line holds none: it is listed with `left: its text cannot hold passages` and left |
| An answer, and a message that no run journaled | Leaves it |
| Every entry in a thread that holds a run the ledger has not ended, such as one that is running or waiting on an answer | Leaves it, and lists the thread once as `thread left: a run has not ended` with that run. With `-apply` the command reads the runs that have not ended again just before it writes each entry, so a thread where a turn started while the command ran is left from that entry on: its line says `found when checked again before writing`, and entries of the thread written before it stay written. Run the command again after the run has ended |
| Every entry of a tenant when a run the ledger has not ended cannot be read, so its thread cannot be told | Leaves the tenant the run index holds that run in, or every tenant when it holds it in none, and lists it as `tenant left: a run cannot be read` with that run. Run the command again once the run has ended |
| An entry that changed while the command read it | Leaves it, and lists it as `entry changed while read`. The next run decides it again |

The output names the store, what is done with an unmatched request and the
tenants it read. For each tenant it says how many requests it read, then one
line for each entry it changes or leaves and each thread it leaves, by
record key and run id, then the counts of each kind. It never prints the
text of an entry. The last line says how many changes it wrote, or would
write.

### Running it

1. Upgrade every server and worker to this release.
2. Back up the database.
3. Run the dry run. It writes nothing:

   ```sh
   HUMAGEN_POSTGRES_URL=... humagenctl migrate journal -state postgres
   ```

4. Read the output. `store:` and `tenants:` must name the production
   database and workspaces. Check the `request not matched` lines and decide
   whether to leave those requests or replace them.
5. Apply it:

   ```sh
   HUMAGEN_POSTGRES_URL=... humagenctl migrate journal -state postgres -apply
   ```

   Add `-unmatched replace` to replace the requests that are not matched.
6. Run the dry run again. It must end with `would write 0 changes`, unless a
   thread or a tenant was left because a run had not ended: run the apply
   again once that run has ended.

It is safe to run again. A second apply writes nothing, and an apply that
stopped part of the way is finished by the next one. The servers can keep
running, once every one runs this release: the command reads one tenant at
a time, a page at a time, and writes each entry at the version it read. It
reads the runs that have not ended once for every tenant, and again just
before it writes each entry, and leaves the rest of a thread once it finds
a turn there. A turn that starts in a thread between a check and its write
can still be shown that thread partly rewritten; to rule it out, apply the
command while no turns start.
