# Session alerts

Every new alert belongs to a canonical session. Open alerts raise that session
in the list: Urgent first, Normal next, Low last, then sessions without open
attention. Recency is preserved within each priority. Snoozed and resolved
alerts do not raise a session, and another person's private attention is never
used to sort the reader's list.

`GET /api/v1/alerts` accepts `state`, `priority`, `session`, `mine` and `source`.
The source value matches the alert's `kind`, such as `session`, `approval`,
`clarification`, `connection` or a standing rule's kind. Reads remain confined
to the current tenant and session audience. `POST /api/v1/sessions/{id}/alerts`
creates attention; `PATCH /api/v1/alerts/{id}` resolves, snoozes or reopens it.

Agents need an explicit `alert_create` or `alert_resolve` tool grant and the
initiating person's standing alert-write permission. Creation accepts the
current session ID, priority, title, optional body, action, `resolve_when` and
at most 20 recipients. Recipients must already read the session. Naming someone
never shares a private session. Titles are limited to 500 bytes, details to
10,000 bytes and resolution guidance to 500 bytes. A free-form resolution
condition is guidance, not an executable condition or a grant.

Question and approval alerts resolve only after their authoritative answer is
recorded. A canceled, expired or failed run does not count as an answer, and
reading a session never resolves its alerts. Manually raised alerts require an
explicit resolution, even when the run that raised them completes.

Personal `notifications` settings accept `urgent`, `normal` and `low`, each
with `immediate`, `digest` or `off`. Suggested settings are Immediate, Digest
and Off respectively. Unset settings stay Off; email still requires separate
opt-in and a configured authorized recipient. Quiet hours and current access
are rechecked before delivery. Canonical priority settings replace the legacy
kind setting for session alerts. Older non-session transport rows keep their
kind setting during migration. Internal inbox rows provide compatibility
transport only; reading one does not change canonical attention. Interrupted
transport projection is repaired from the durable alert on a later poll.

Confirmed connection authentication failures create one open reconnect alert
per person and provider, in that person's private Builder session. The notice
contains a fixed service label and reconnect action, never a provider error,
endpoint, token or signing reference. Concurrent processes reuse the alert;
a provider-confirmed reauthorization resolves the matching alert, and a later
failure can raise new attention. A missing
connection or transient network failure does not create reconnect attention.

Every alert carries a suggested triage once it opens: a probable cause, a
severity, a next step and related alerts. The rules write it by default, and
a workspace may choose a triage agent to write it instead. It never resolves
or changes an alert. The Alerts page shows it on the row, and opens it under
the row at `/alerts?alert=<id>`. See
[alert triage](../reference/spec.md#alert-triage). A suggestion gets no
triage.

## Suggestions

A suggestion tells the person who can act what could be better in the
workspace. Workspace maintenance raises it with no model call. It is an
alert of kind `suggestion`: Low, with no session, and with an `action` that
names the console page that does the job. Nothing applies itself. The
person opens the page and acts there with that page's own control and
permission.

The first kind is `agent.flagged`. An agent's answers were rated down with
a reason, or answers on its current revision failed their online checks in
the last 7 days. It is for the agent's manager in Agent controls, when that
person may approve agent changes and sees the agent. Otherwise it is for
`role:admin`. Its title names the agent and the number of flagged answers,
such as "Humagen Writer: 2 flagged answers", and its body gives counts by
reason, such as "Incomplete 1, Wrong 1". It never quotes a message. A count
holds only the runs its reader may read in their own right.

1. A rating with a reason, a failed check, or a decision on Agent > Evals
   starts a pass for that agent in the background. The leader also runs a
   pass every 15 minutes.
2. The pass raises one suggestion for each key. It caps 3 open for each
   recipient and 20 in a workspace, the most evidence first. Another waits
   until one closes.
3. When the cause is gone, the pass resolves the suggestion as Humagen.
4. A suggestion open for 28 days expires. Its key stays quiet as for a
   dismissal.

Only the people in its `who` see a suggestion, with `mine` or without, and
only they change or acknowledge it. Anyone else gets 404. It never counts in
`GET /api/v1/alerts/count`, and it sends no notification. Resolving a
suggestion dismisses it: its key stays quiet, and an `agent.flagged` key
returns only for evidence newer than the dismissal. `state: open` (Undo)
opens it again and forgets the dismissal. A role recipient shares one row,
so one admin's dismissal closes it for every admin. `workspace.suggestions`
turns kinds off; see [suggestions](../reference/spec.md#suggestions).

In the console, a suggestion is a row in Alerts, and
`/alerts?source=suggestion` lists only suggestions. Its button is named by
its kind: Review Feedback opens Agent > Evals. Its check mark reads Dismiss,
its ⋯ holds Snooze a Week, and Undo in the notice opens it again. On Agent >
Evals, a person with `agents:write` may press Draft a Fix beside From
feedback. It posts their brief in the agent's manage session, where the
entry agent reads the feedback, writes checks, previews one change and
applies it only after approval. The entry agent, the analyst and the
approval agent offer no Draft a Fix, because the builder's tools may not
change them.

Two more kinds watch the workspace's own agents. `agent.unused` is an agent
the workspace made 30 days ago or more that has not run in 30 days, for its
manager, else `role:admin`. `agent.no_manager` is an agent that ran 5 times
in 30 days with no manager, while 2 or more people may change agents, for
`role:admin`. Setting the manager in Agent controls resolves it at once.

`project.weekly_update` watches a busy project with no schedule. A project
had 5 sessions from 2 people in the last 14 days, and no schedule is filed
in it. Its title names the project, such as "Field has no weekly update",
and its body counts sessions and people, never a session in a private
conversation or a restricted channel. It is for the project's owners, else
`role:admin`. Add Weekly Update opens the project's Scheduled sheet
(`/projects/<name>?sheet=scheduled`). Filing any schedule in the project
resolves it at once.

`skill.proposed` is a project's skill an owner of the project proposed to
the workspace. Its title names the project and the skill, such as "Field
proposes launch-plan", and its body the skill's uses when it was proposed.
It is for the owners of the root project who may write the workspace
library, else `role:admin`. Review Proposal opens the proposal on the Skills
page (`/library/skills?scope=workspace&proposal=<id>`). Approving or
declining it resolves it at once.

## Workspace alerts

Broken machinery is not a suggestion. Workspace maintenance raises a Normal
alert of kind `workspace` for it, which sits in its recipient's alert
session, counts in the badge and resolves itself once its cause is gone:

1. A schedule's last 3 runs failed. It is for whoever wrote what the
   schedule runs, else `role:admin`.
2. A housekeeping job's last 3 runs failed: session naming, memory notes,
   history summaries, approval decisions or alert triage.
3. The day's housekeeping limit was reached: until the UTC day ends or the
   limit is raised, sessions keep their first titles, no notes or summaries
   are written, and Auto approvals wait for a person. It is raised once each
   time the limit holds the day, and resolves as the day ends or once the
   limit is changed and the day is under it. A run that was let through
   and then could not start gives its place back without resolving it.
   Raise the limit with
   `workspace.housekeeping` in the spec file.
4. Automatic review paused on a pull request in the last week.
5. Automatic review is on while the agent that reviews is not installed.

All but the first are for `role:admin`. One a person resolves while its cause
stays returns after a day. See
[workspace alerts](../reference/spec.md#workspace-alerts).
