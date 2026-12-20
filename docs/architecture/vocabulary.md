# Vocabulary

Each term below has one meaning. Docs, console copy, API fields and new code
use it with that meaning only. Some older code names still differ. The
**In code** column says what to look for, so you can find the term in code.

## Work and conversation

| Term | Meaning | In code |
|------|---------|---------|
| **Workspace** | One organization's tenant and its root project, `~`. Every request acts in the workspace of its principal, never one the request names. | `Principal.Tenant`; the project `~` |
| **Session** | The conversation that people have with agents. People and agents post in it. It is the only conversation: "conversation" is another word for a session, not a separate thing. | `/api/v1/sessions`, `SessionView` |
| **Thread** | The storage record of a session: its project, participants, visibility, approval mode and messages. A session's ID is its thread's ID, so a `/api/v1/sessions/{id}` route takes a session ID. People never see a thread apart from its session. | `threads.Thread`, `SessionView.thread` |
| **Message** | One turn in a session: a person's message, or an agent's. An agent's message is always a run. | `SessionMessage`: its `message` or its `run` |
| **Run** | One agent execution. An agent's message in a session is a run. A call from one agent to another with the `agent` tool is a run too, nested under the run that made it: a child run. | `runs.Run`, `/api/v1/runs` |
| **Try** | One attempt at a run. The runtime gives a run a budget of tries and takes it up again after a failed one until the budget is spent; then the run fails. A person's Retry starts a new run that asks the failed one again, with a budget of its own: the console counts its tries after the failed run's, as tries of one turn. | `runs.MaxTries`, `run.failed.v1` `attempt`, `Run.retry_of` |
| **Child session** | The work of a subagent under a session, kept as a session of its own whose parent is that session. `parent` on `POST /api/v1/sessions` starts one, and so does a message with `fresh`. A session lists its child sessions as `children`. A child run is not a child session. | `SessionView.children`, `SessionSummary.parent` |
| **Handoff** | A change of the agent that answers a session's untagged messages from now on. A handoff changes nothing else: the session, its history and the agent it was started for stay. The `handoff` mode of an agent call is a different thing: a call that ends its caller. | `POST /api/v1/sessions/{id}/handoff`, `threads.Handoff` |
| **Workdir** | A local session's directory on the person's machine: the directory its agents work in, on a local server only ([Local workdir](../reference/sessions.md#local-workdir)). | `SessionInput.workdir`, `SessionIdentity.Workdir` |
| **Message from another session** | A message an agent sent to a session from its own session with `message_session`, posted for the person its run acts for. It records the session, agent and run it came from, and starts a run as any message does. It is not a child session and not a handoff ([Messages between sessions](agent-calls.md#messages-between-sessions)). | `threads.Message.FromSession`, `from_session` on `ThreadMessage` |
| **Handoff contract** | Work that one agent assigns to another, with a goal, a done-when condition and a due date ([Agent operations](agent-operations.md)). A handoff contract is not a handoff. | `operations.Handoff` |

## Waiting on people

A **question** is the one way a run waits on a person. Agents ask three
kinds:

| Kind | The person | Answer action |
|------|------------|---------------|
| `approval` | Approves or denies a tool call, optionally with changed arguments | `approve`, `deny` |
| `choice` | Picks one of the question's options | `choose` |
| `reply` | Writes an answer in words | `reply` |

The runtime defines two more kinds, `delegation` and `hold`, which hosts
raise. A budget hold is answered as an approval is.

The run parks until each question it waits on has an answer. A client
answers with two IDs: the run's ID, and the question's ID.

```
POST /api/v1/runs/{run}/questions/{question}/answer
```

The question's ID is `run.question.id` (or an item of `run.questions`), and
`ask.question` on the session message gives the same ID. The inbox also keeps
a message about each question. That inbox message has an ID of its own, which
only the `/api/v1/inbox` routes take. Do not send an inbox ID to the answer route.

## Background work and tools

| Term | Meaning | In code |
|------|---------|---------|
| **Task** | Background work: work that an agent does for a person while nobody watches. The kinds are a watch, a goal and a one-off piece of work. | `pkg/background`, `/api/v1/me/background` |
| **Tool call** | One call that a run makes to one tool. A tool call is never a "task". | `call_id`, the tool events |

## Memory

**Memory** is what agents carry from one session to the next, as notes. Each
note has one scope:

| Scope | Who is sent the notes | Owner key in code |
|-------|-----------------------|-------------------|
| **Person** | The runs that act for that person, and nobody else | `person:<subject>` |
| **Project** | Every agent that answers in the project or a project below it | `project:<name>` (`project:` for the workspace) |
| **Agent** | That agent, in one project or in the whole workspace | `agent:<project>/<agent>`, or the agent's name for the workspace |
| **Session** | Every agent that answers in the session. Only people who can read the session read the notes. | `conversation:<session ID>` |
