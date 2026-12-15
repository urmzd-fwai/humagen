# Sessions

A session is the conversation people have with agents
([Vocabulary](../architecture/vocabulary.md)). `POST /api/v1/sessions` starts
one; [Conversations](../api/conversations.md) lists the routes. This page
says how a session is found by its key, and where a session's agents work:
in the conversation's own working directory, with the session's
repositories beside it, or in a directory on the person's machine.

## Session keys and IDs

A session that a place or a parent opens has a key: the place or parent
session, the agent, and a label. The session's ID comes from its key. The
Humagen SDK changed how it makes that ID on 2026-12-04, so a session opened
before then keeps its earlier ID, the key's legacy ID
(`session.Key.LegacyID`).

One rule decides which session a key names. Opening the key, and every
lookup by key, use it (`sessionstate.Store.Holder`):

1. The session under the key's ID: a conversation adopted under that ID,
   else the session opened under it.
2. If there is none, the session under the key's legacy ID: a conversation
   adopted under it, else the session opened under it. A legacy adoption
   whose conversation was removed is ignored.
3. If there is neither, opening the key starts a session under its ID.

A session found under the legacy ID is used as it is. Nothing is copied
or renamed, so its history and its runs stay where they are.

Between 2026-12-04 and this rule, opening a key could miss its legacy
session and start another one under the new ID. Such a key holds two
sessions. The session under the key's ID is used, because the conversation
continued there. The legacy session keeps its history, but the key no
longer opens it. The server logs one warning for each such key, with both
session IDs and the key. `humagenctl migrate sessions` lists them as
`key holds a legacy session too`, and changes nothing.

## Repositories in the sandbox

A session can choose repositories (`repos`, "owner/name" or
"owner/name@ref") from `GET /api/v1/sessions/options`. When a run of the
session leases its sandbox instance, each one is checked out, read only, at
one commit:

| Path in the instance | Holds |
|----------------------|-------|
| `/project/repos/<owner>/<name>` | The repository's files at its commit, with no `.git` and no credential |
| `/project/repos/checkouts.json` | Each repository's commit, or why it is missing |

The commit is the default branch's head when the run starts, or the ref the
session pinned. A retried attempt checks out the same commit. The shell's
description tells the agent where the repositories are. A change to one goes
through a fix pull request, never a push from the instance.

## Local workdir

A person who runs the server on their own machine can start a session in a
directory of it, as a coding agent in a terminal works in its current
directory. The humagen CLI sends its directory when the local server
advertises support.

```http
POST /api/v1/sessions
{"agent": "coder", "text": "Fix the failing test", "workdir": "/home/ana/code/app"}
```

| Field | Where | Meaning |
|-------|-------|---------|
| `workdir` | `SessionInput` | An absolute path on the server's host |
| `workdir` | `SessionSummary` (so every `SessionView`) | The directory the session's agents work in |
| `session.workdir` | `SessionView.thread` | The same, as the session's stored identity |

**Who takes one.** Only a local server: it listens on a loopback address,
such as `127.0.0.1:8080`, and `server.host_workdirs` (or `-host-workdirs`)
allows it ([spec](spec.md#local-workdirs)). Left out, that is true on a
loopback address and false on any other. The server also needs a sandbox that
runs tools on its own host: `-sandbox=local` or `-sandbox=unisolated`.
When both conditions hold, `GET /readyz` returns `Humagen-Host-Workdirs: 1`.
A client can omit `workdir` if that header is absent.

**What is refused.** Each refusal is `400` with these words:

| Request | Error |
|---------|-------|
| A server that is not local | `this server does not run agents in your directory; it is not a local server` |
| A server on the `docker` sandbox | `this server's sandbox (docker/runsc) cannot reach your directory; start the local server with -sandbox=local to run agents in it` |
| A relative path | `workdir "code/app" is not an absolute path` |
| A path that does not exist | `workdir "/home/ana/nope" does not exist` |
| A file | `workdir "/home/ana/notes.md" is not a directory` |
| `/` | `workdir cannot be the root directory; choose a project directory` |
| The home directory itself | `workdir cannot be your home directory itself; choose a directory inside it` |
| A surface's session | `a workdir is taken only for a session started on this machine` |
| A different directory for a session continued under its label | `this session already works in another directory` |

The server resolves links before it checks the path, and keeps the resolved
path.

**What the agents do there.** The workdir is kept with the session, so every
run of it uses the directory, and so does a run of the session resumed later.
A child session works in its parent's directory: one started with
`parent` keeps it as its own `workdir`, and any other child finds it on its
parent.

1. The file tools (`file_read`, `file_write` and `file_list`) read and
   write the directory. Paths stay relative to it. The bounds on what a
   conversation holds do not apply, because the files are the person's own.
   One file is still at most the file tools' limit. A listing leaves out
   `.git`, `.hg`, `.svn`, `node_modules`, `.venv` and `__pycache__`, and
   stops after the conversation's file limit.
2. The shell starts in the directory. Its description tells the agent the
   path, as it tells it where the session's repositories are.
3. Writes still go through the agent's tool approvals. An agent whose spec
   lists `file_write` or `shell` under `approvals` waits for a person each
   time.
4. Repository checkouts still work alongside it, under `/project/repos`.

If the server later stops being local, its sandbox changes, or the
directory is gone, the session's file tools and shell refuse with the
reason. They never work in another directory instead.

**Not built yet.** The `docker` sandbox mounts nothing of the host, so a
server on it refuses a workdir. A bind mount needs the Humagen SDK's
`isolate.Spec` to carry mounts. Then the docker driver can bind the
directory into the instance, and the local driver can start commands in it.
