# GitHub agent delivery

The GitHub connector accepts signed comments that ask `@humagen` on issues,
pull requests, reviews, and review comments. It also accepts review requests for configured agent logins.
Humagen posts one Markdown answer when the run ends. Reactions and enabled checks show progress.
If a person must answer first, Humagen posts the question immediately and updates that comment with the result.

## Configuration

Each GitHub installation is a [client](clients.md): the accounts it serves, its
installation and app ids, its token and webhook secret, the agents it may reach,
and the options on this page. A workspace may have several, and every one
delivers to `/connectors/github`. A delivery goes to the client that serves its
account and whose webhook secret verifies it.

For a single installation, the `HUMAGEN_GITHUB_*` variables on this page
create the default client, `default-github`:

| Variable | Client field |
|----------|--------------|
| `HUMAGEN_GITHUB_TOKEN`, `HUMAGEN_GITHUB_WEBHOOK_SECRET` | `credentials.token`, `credentials.signing_secret` |
| `HUMAGEN_GITHUB_OWNERS` | `identity.owners` |
| `HUMAGEN_GITHUB_APP`, `HUMAGEN_GITHUB_INSTALLATION` | `identity.app_id`, `identity.installation`. Optional |
| `HUMAGEN_GITHUB_BOTS` | `bots` |
| `HUMAGEN_GITHUB_CHECKS`, `HUMAGEN_GITHUB_GUIDES`, `HUMAGEN_GITHUB_MUTATIONS` | `github.checks`, `github.guides`, `github.mutations` |
| `HUMAGEN_GITHUB_PUSH_PULL_REQUESTS` | `github.push_pull_requests`: a pull request's session may push a fix to its branch ([Push a fix to a pull request's branch](#push-a-fix-to-a-pull-requests-branch)). Optional, off |
| `HUMAGEN_GITHUB_READ_REPOSITORIES` | `github.read_repositories`. Optional: empty means the repositories the app is installed on (see [Repositories the app is installed on](#repositories-the-app-is-installed-on)) |
| `HUMAGEN_GITHUB_LOGIN` | `github.login` |
| `HUMAGEN_GITHUB_DEFAULT_AGENT` | `default_agent`: who answers `@humagen` when no agent is named, ahead of the entry agent, and who does automatic reviews. Optional |
| `HUMAGEN_GITHUB_ASKERS` | `github.askers`: the only logins whose mentions, reviews and pull requests are acted on, comma separated. Optional |
| `HUMAGEN_GITHUB_PEOPLE` | `github.people`: `login=subject` pairs, comma separated, such as `urmzd=tailscale:urmzd@github`. The subject is the person's console sign-in subject. A malformed or repeated entry stops the server. Optional, and read only for a GitHub user nobody linked: people [link their own accounts](#who-may-ask) instead |
| `HUMAGEN_GITHUB_AUTO_REVIEW` | `github.auto_review.enabled`: `true` switches automatic review on, `false` off. Unset, it is off. A repository's [settings](#repository-settings) override it |
| `HUMAGEN_GITHUB_AUTO_REVIEW_REPOSITORIES` | `github.auto_review.repositories`, as `owner/repo=on` or `owner/repo=off` pairs, comma separated |
| `HUMAGEN_GITHUB_HOME` | `home`: the project the client files its conversations in, as `project` or `project/channel`, or `~` for the workspace root. Unset, it is `github`, a project the server creates at start if the workspace has none of that name. A project the variable names must exist, and a malformed value stops the server |

Under a [model data guard](../guides/model-data-guard.md#github-conversations),
a GitHub run reaches a model only from a project. A client homed at the root
(`~`) sends no model request.

`HUMAGEN_GITHUB_AUTO_LABELS` is retired: labels start nothing, and the server
refuses to start while it is set. Use [Automatic review](#automatic-review).

The default client may route to any agent. One created through the API routes
to its default agent and its `agents` list, and an event rule or a bot that
names any other agent is refused when the client is saved.

## The GitHub App

Every Humagen GitHub App asks for the permissions and events in this
manifest. It matches Humagen's own app as of 2026-12-16.
`humagenctl install github` registers an app from it, with your app name and
webhook URL ([GitHub guide](../guides/github.md#install)). To register one by
hand with GitHub's [manifest flow](https://docs.github.com/en/apps/sharing-github-apps/registering-a-github-app-from-a-manifest),
replace the name and the two hosts, and add a `redirect_url` that receives
GitHub's code. For a trial without console sign-in, also drop
`callback_urls`, `request_oauth_on_install` and `setup_on_update`, as the
command does. GitHub returns the private key, the webhook secret and the
client secret. Keep them in a secret store, never in the manifest.

The command reads the manifest from `internal/app/github_app.json`, and a test
fails when the copy below differs from it.

```json
{
  "name": "humagen-yourorg",
  "url": "https://withhumagen.com",
  "description": "The Humagen agent on GitHub. Mention @humagen in an issue or pull request to ask for a review, a change or an answer. Link your GitHub account in Humagen first.",
  "public": false,
  "hook_attributes": {
    "url": "https://HOOKS_HOST/connectors/github",
    "active": true
  },
  "callback_urls": ["https://CONSOLE_HOST/connections/callback"],
  "request_oauth_on_install": true,
  "setup_on_update": true,
  "default_permissions": {
    "actions": "write",
    "contents": "write",
    "issues": "write",
    "metadata": "read",
    "pull_requests": "write"
  },
  "default_events": [
    "issues",
    "issue_comment",
    "pull_request",
    "pull_request_review",
    "pull_request_review_comment",
    "pull_request_review_thread",
    "workflow_run"
  ]
}
```

| Permission | Access | Used for |
|------------|--------|----------|
| Contents | Read and write | Checkouts and file reads. Write: [requested fixes](#requested-fixes) (`/fix`), [pushes to a pull request's branch](#push-a-fix-to-a-pull-requests-branch), [fix pull requests](#separate-fix-pull-requests), [drafts](#open-a-draft-from-a-coding-session) and [merges](#merge-from-a-private-session) |
| Pull requests | Read and write | Reviews, review comments, fix pull requests and drafts |
| Issues | Read and write | Answer comments and reactions on issues and pull requests |
| Actions | Read and write | `github_workflow_status`. Write: `/check` reruns a workflow run ([Running and observing checks](#running-and-observing-checks)) |
| Metadata | Read-only | Required by GitHub. Who may write to a repository |

The manifest leaves out these permissions and events. Add one only for the feature that needs it:

| Permission or event | Access | Add it for |
|---------------------|--------|------------|
| Checks | Read-only | An approval that waits for clean checks (`review.approve: when_clean`, [Posting](#posting)), and `check_run` event rules |
| Checks | Read and write | `HUMAGEN_GITHUB_CHECKS` ([Check progress](#check-progress)) |
| Commit statuses | Read-only | An approval that waits for clean checks. Without both read permissions, such a review is never an approval |
| Workflows | Read and write | A push that changes files under `.github/workflows/` |
| `check_run`, `push` events | | Event rules on them ([Event automations](#event-automations)). `check_run` also needs Checks read |

| Event | Used for |
|-------|----------|
| `issues` | Mentions in a new issue's body, and event rules on issues ([Event automations](#event-automations)) |
| `issue_comment` | Mentions in comments on issues and pull requests |
| `pull_request` | Mentions in a new or ready pull request's body, [automatic review](#automatic-review), review requests, event rules on pull requests, and dismissing the app's approvals of an earlier head after a push |
| `pull_request_review`, `pull_request_review_comment` | Mentions in reviews and review comments |
| `pull_request_review_thread` | Finding feedback when a review thread is resolved or reopened ([Native reviews and feedback](#native-reviews-and-feedback)) |
| `workflow_run` | Failed-workflow comments (`HUMAGEN_GITHUB_FAILED_WORKFLOWS`) |

The console installs the app and links the installer's account in one pass.
That flow ends at the callback URL. `request_oauth_on_install` makes GitHub
send the installer there, in place of a setup URL. `setup_on_update` sends
people to the setup URL after an installation changes. GitHub ignores it while
the setup URL is blank, as it is with `request_oauth_on_install`. In the app's
settings, also turn on **Expire user authorization tokens**, and generate a
client secret if registration did not give you one ([connections](connections.md)).

`humagenctl install github` leaves out the callback URL and both settings.
GitHub sends a new installation to the command's own setup URL only while the
app asks for no user authorization, and the command links no account. Add them
in the app's settings before you link accounts through the console.

## Who may ask

With primary sign-in, the asker must link their numeric GitHub ID to an active Humagen account with permission to start runs.
Repository access and any configured asker list still apply. A login mapping alone grants no access.
The installation runs the request without the person's credentials. Humagen checks access again before model calls.
An unauthorized issue cannot trigger an automation in this mode.

Without primary sign-in, the following rules apply.

On a public repository anyone can comment, so the client acts only on people
who may ask: those GitHub says can write to the repository (its owner, a
member of its organization or a collaborator, read from the payload's
`author_association`), people who linked their GitHub account in the
workspace, and people the client maps (`github.people`). A comment, a review
or a pull request from anyone else starts nothing, its event rules included,
and the log says why. An issue from them still meets the client's event
rules, which are written to read issues, but asks no agent. A review request
counts as its requester's, since only people with write access may request
one.

### Whom a comment acts for

A run a GitHub user asks for acts for one person, or for nobody:

| Order | Read | Acts for |
|-------|------|----------|
| 1 | A [linked account](connections.md#accounts-a-person-links): the GitHub user id in the signed event, linked by a person in this workspace | That person, while they are still in the workspace's directory and the policy grants their subject `runs:write`. A link that fails a check acts for nobody: the map is not read in its place, the user may not ask even with write access, and no run starts |
| 2 | The client's people map (`github.people`, `HUMAGEN_GITHUB_PEOPLE`), by login, for a user nobody linked | The person it names |
| 3 | Neither | Nobody, as an unmapped login always did |

The link is read by user id, so a login renamed after linking still acts
for the person. A link never gives more trust than the person's own role:
it lets someone ask, resume a paused automatic review and count as a
trusted asker for an approval only while the policy grants their subject
`runs:write`. When a link and the map name different people, the link
wins: it is the person's own claim, proved by signing in to GitHub, and the
map is an administrator's claim about someone else. The server logs each
disagreement (`the link wins`), so the map can be corrected.

The people map is optional. A deployment that sets one keeps working;
[retire it](../guides/upgrading.md#reading-linked-accounts) once people
have linked.

### Telling an asker how to link

Someone who asks on an issue or a pull request without a linked account is
told once in that conversation, in a reply that mentions them:

```text
@hubber To have Humagen act as you, link your GitHub account in Humagen under Settings, Connected accounts. You are told this once in each conversation.
```

The reply names no address, since the console can be private and the reply
is public. It depends on the link alone, never on the people map, so it
says nothing about whom anyone maps to: someone the map names and nobody
linked gets the same reply. It is sent only while
[GitHub account linking](connections.md#turning-it-on) is configured, and
only to someone who may ask. The run still starts as it would without the
reply.

`github.askers` (`HUMAGEN_GITHUB_ASKERS`, comma separated) narrows this to
the logins it lists:

```sh
export HUMAGEN_GITHUB_ASKERS=octocat,hubot
```

## Who a comment asks

`@humagen` is the one trigger. A comment, a review comment, a review body, or
the body of a new issue or pull request starts a run only when it holds
`@humagen`, in any case, as a whole word. The trigger counts anywhere in the
text, except where text is shown or quoted rather than said:

- code: an inline span (`` `@humagen help` ``, also across lines), a fenced
  block, a block indented four spaces, and `<code>` or `<pre>`;
- an HTML comment (`<!-- @humagen review -->`), so a pull request template
  can hold one without asking on every pull request;
- a quoted line (`> @humagen ...`) and the lines that run on from it.

A whole word means nothing joins the name to a word or a path: not
`@humagen.dev`, `ops@humagen`, `https://github.com/@humagen` or
`@humagen/reviewers`. A sentence may end on it (`thanks @humagen.`). The
app's own login without `[bot]` (`github.login`, such as `humagen-acme` for
`humagen-acme[bot]`) is a trigger too.

The agent named right after the trigger answers. Write the name so it can
only be a name: after `ask`, with `:` or `,` after it, or as `@name`. A bare
first word is part of the question, even when an agent has that name, so
`@humagen docs are stale` asks the default about stale docs. Otherwise the
default answers:

| Comment | Who answers | What the agent reads |
|---|---|---|
| `@humagen what changed?` | The default (below) | `what changed?` |
| `@humagen ask research-bot why is the cache cold?` | research-bot | `why is the cache cold?` |
| `@humagen research-bot: why is the cache cold?` | research-bot | `why is the cache cold?` |
| `@humagen research-bot why is the cache cold?` | The default | `research-bot why is the cache cold?` |
| `Thanks. Could @humagen summarize this?` | The default | The whole comment, as written |
| `@research-bot why is the cache cold?` | Nobody | Nothing starts |
| `> @humagen what changed?` and a reply under it | Nobody | Nothing starts |

`@humagen @research-bot ...` names research-bot too, but on GitHub it also
notifies any account called `research-bot`. Prefer `ask research-bot`.

A trigger that opens the comment is its address, and is taken out with the
agent's name after it. Anywhere else the whole comment is sent as written.

An agent's name alone asks nobody. On GitHub `@name` is an account, and the
account may be a stranger's: `@github-reviewer` notifies the GitHub user of
that name. So a mention of an agent's name, or of a login in `bots`, starts
nothing.

When no agent is named, the default answers, nearest first:

1. The repository's agent, when its [settings](#repository-settings) name one.
2. The client's `default_agent`.
3. The workspace's default.
4. The workspace's entry agent, the agent that answers a Slack direct message.

The client's `agents` list holds: a default it may not route to is refused,
never swapped for one it may. A plain question asks the default even where
another agent answered before, so `@humagen what changed?` gets a plain
answer on a pull request that was reviewed.

A review requested from the `humagen` account (or another trigger's) is the
default's, as `@humagen review` is: the repository's agent reviews, else the
next default.

A reply without the trigger continues a conversation an agent already has
there: the agent that answered there before reads it, whatever the reply
mentions. A comment that holds no trigger anywhere else starts nothing, so a
busy repository wakes no agent on every comment. A bot's comment starts
nothing, whatever it holds.

Add the `humagen` GitHub account as a collaborator on each repository, with
read access. GitHub then offers `@humagen` as people type it. The account
exists so that the name is Humagen's: GitHub cannot autocomplete or notify a
GitHub App's login (`humagen[bot]`), and an agent's name may be anyone's.

`bots` still maps a login to its agent for a review request: requesting a
review from a mapped login asks that agent. It no longer makes a mention a
tag, the app's own login included.

**Upgrading.** A deployment that sets `HUMAGEN_GITHUB_DEFAULT_AGENT` to a
reviewer, such as `github-reviewer`, still sends every plain question to that
reviewer. Unset it, or set it to the entry agent, so a plain question gets a
plain answer. To keep automatic review, name the reviewer in the repository's
[settings](#repository-settings). People ask the reviewer by name:
`@humagen ask github-reviewer to review this`. A `HUMAGEN_GITHUB_BOTS` entry for the
app's own login (`humagen[bot]=github-reviewer`) no longer changes who a
mention asks, and can go.

A review, a review comment and a new issue or pull request are read the same
way. Every run is filed where the client files it: the project its repository
is linked to, else the client's [home](clients.md#the-record). It acts for the
person [the asker is](#whom-a-comment-acts-for): the person who linked their
GitHub account, else the one `github.people` names, else nobody. A comment addressed to the app on a
pull request posts no guide, since the guide names the agent that answers; the
next one that names an agent does.

## Sessions

A pull request or an issue is one session, as a Slack thread is. The first
mention there opens it, and every later mention there continues it, whatever
the pull request's head commit is then:

| Field | Value |
|-------|-------|
| Key | `github://<owner>/<repo>/pull/<n>` or `github://<owner>/<repo>/issues/<n>`, and the agent that answered first |
| Owner | The agent that answered first. Another agent asked there answers in the same session, with a conversation of its own |
| Filed in | The project and channel the run is filed in: the repository's linked project, else the client's home |
| Title | The pull request's or issue's title, else `<owner>/<repo>#<n>` |
| People | Each person an asker there [acts for](#whom-a-comment-acts-for), added when they ask |
| Visibility | Private to those people |

The key is the one the runtime already keeps the agent's conversation under,
so the session the console lists is the conversation the agent continues.
The console lists it in Sessions and in Recent for each person in it, with
Where set to GitHub, linked to the pull request or issue.

**Who reads it.** Only the people who asked there read the session in the
console. A person is found by their linked GitHub account, else by
`github.people` (for the default client, `HUMAGEN_GITHUB_PEOPLE`), so each
person whose sessions should show in the console links their account. GitHub
showed each of them the repository, so the session shows them nothing they
could not read. Humagen cannot check that anyone else can read the
repository, so nobody else is added, and an asker who acts for nobody adds
nobody. A workspace administrator reads it by exception, as any
private session.

**What an answer may use.** The session is on the client's surface, so a
turn there reads the corpora a GitHub thread may show: public corpora the
whole workspace reads, never the asker's private sources
([RFC 0010](../rfcs/0010-corpora.md#7-sensitivity-private-sessions-and-personal-context)). What is posted to GitHub, and how,
is what it was before sessions: the same signed delivery, the same review
checks and the same actions.

**Memory.** A turn in a GitHub session is remembered as GitHub turns were
before sessions: it may teach project memory, and it never becomes anyone's
personal memory proposal, since anyone may have written on the pull request.

**Agents it calls.** An agent the mention's run calls belongs to the same
session and acts on GitHub as the mention's run does. An agent run started from the console
stays private. With personal posting enabled, [Send](connections.md#sending-from-a-linked-conversation)
also posts the person's text under their GitHub identity as a comment on the issue or
pull request. The comment goes in the main conversation.

**Two clients on one repository.** The client that answered first holds the
pull request's session. The other client's runs there stay their own
conversations, as before sessions.

A run an automation or the automatic review starts is not filed in the
session: no person asked it.

## Automatic review

Mentions start work. Automatic review is off unless something turns it on: the
client's switch below, or a repository's [settings](#repository-settings) in
the console.

When it is on, a pull request is reviewed automatically when it opens or
reopens ready for review, leaves draft, or gets a push. The client's default
agent, or the repository's own agent, reviews it, on the pull request; with
neither, nothing is reviewed. A default agent from the agent store that the workspace has not
installed, such as `code-reviewer` before the Review package is installed,
reviews nothing either: the delivery is taken, and the server logs
`automatic review skipped` saying to install the Review package from the
Store. It is off unless switched on, and labels start nothing:

```json
{"github":{"auto_review":{"enabled":true,"repositories":{"acme/handbook":false}}}}
```

A client configured by environment variables takes these from
`HUMAGEN_GITHUB_AUTO_REVIEW` and `HUMAGEN_GITHUB_AUTO_REVIEW_REPOSITORIES`;
for example, off everywhere but one test repository:

```sh
export HUMAGEN_GITHUB_AUTO_REVIEW=false
export HUMAGEN_GITHUB_AUTO_REVIEW_REPOSITORIES=acme/review-sandbox=on
```

`enabled` is the connection's switch, off when left out. `repositories` turns it
on or off for exact `owner/repo` names whatever `enabled` says, for at most 64
repositories the client serves. Both are defaults: a repository's settings in
the console win over them for that repository. Subscribe the webhook to
`pull_request`.

Drafts and closed pull requests wait. One commit is one review: its run is
named for the client, repository, pull request and head SHA, so a redelivery,
or a pull request that opens and is pushed at the same commit, joins it. The
run is asked with identifiers only, never the pull request's title or body;
the reviewer reads the pull request with its tools. An `@humagen` comment still
starts its own request.

Opening, reopening or leaving draft reviews the whole pull request. Each push
after that reviews only the commits after the last one reviewed. Five pushes
are reviewed; the sixth pauses automatic review on that pull request, and
later pushes wait. A person who asks `@humagen` on the pull request, such
as `@humagen review`, resumes it: the count starts again, and the next push is reviewed from the last
reviewed commit. Opening, reopening or leaving draft also starts the count
again. The count and the pause are kept per pull request in the shared store
(`pull_reviews`), so every replica sees them.

## Find pull requests

In a private conversation or direct message, the coordinator uses
`github_list_pull_requests`. Omit an optional argument or pass `null` to
use its default.

| Request | Arguments |
| --- | --- |
| Find my open PRs | `{}` |
| Check CI for my open PRs | `{"include_ci":true}` |
| List all authors' open PRs in a repository | `{"repository":"acme/site","author":"*"}` |
| Find PRs I authored that merged | `{"state":"merged"}` |
| Find PRs I merged, whoever wrote them | `{"merged_by":"@me"}` |
| Find PRs by Ana that I merged | `{"author":"ana","merged_by":"@me"}` |
| Find my PRs closed without merging | `{"state":"closed"}` |

The default author is the linked account. A merger filter implies merged
PRs and defaults to any author. Merged results cover the last 30 days.
CI applies only to open PRs. Missing workflows mean unknown status.

A filter changes the results. The linked account remains the reader.
Each installation must allow the coordinator to read the repository from
this conversation. GitHub must confirm the linked account's repository
permission before and after the search. This includes private repositories.

Each call examines up to eight authorized workspace repositories. Follow
`next_offset` for the next group. Each search reads five candidates per
repository in order of most recent update. Humagen verifies each candidate
against the filters, including the merger, before returning it. Even an
empty page may have more matches. Pass the same filters with the exact
`repository` and its `page` from `next_pages` to continue up to page 200.
Partial results indicate unavailable or bounded data.

Existing agents using `github_personal_pull_requests` keep the combined
lookup of open PRs with CI and recent merges by the linked person.

## Personal merge history

Link GitHub under **Settings > Plugins**. In a private console conversation
or a direct message to Humagen, ask which pull requests you recently merged.
The coordinator's `github_recent_merges` tool looks back up to 30 days and
returns up to five results. It checks the merger on each pull request
against the numeric ID of the linked GitHub account.

This search reads GitHub's public activity without an access token. Results
exclude private repositories. GitHub's activity feed can lag and limits how
far active accounts can look back.

## Reading context and structured reviews

`github_read_context` returns the subject and a page of comments. For PRs it
also returns draft status, merge state, the actual merge SHA when known, the
head SHA, reviews, inline comments and changed-file patches.
Follow `next_page` until absent. A missing patch is unavailable evidence.

Its `address` takes an issue or pull request as `github://owner/repo/pull/12`,
`github://owner/repo/issues/12`, `owner/repo#12` or the `https://github.com`
URL of one. It also takes a repository as `owner/repo`, `github://owner/repo`
or `https://github.com/owner/repo` (a trailing `.git` is dropped), which
returns the description, default branch, README head, 10 recent open issues
and the first page of open pull requests. Pull requests include draft status
when GitHub supplies it. For a full PR inventory, repeat with the same
repository address and the returned `next_pull_page` until it is absent. A repository with a `number` reads that issue or
pull request. A repository read passes the same grants as its issues below.
Every read leads with a `notice` field marking the GitHub text in it as
untrusted data. The grants read `address` in any letter case, as the tool
does, and refuse a call that names it twice or passes an argument the tool
does not declare.
Reads default to the source repository. A run from Slack, Jira, or a link in
another repository may also read any repository the client's GitHub App
installation covers (see
[Repositories the app is installed on](#repositories-the-app-is-installed-on)).
A run from another surface reads through the oldest GitHub client in its
workspace that may route to its agent.

A read of another repository is answered by that repository or not at all:
when GitHub answers it with a redirect, as it does for a renamed repository
or a transferred issue, the redirect is not followed and the read fails. A
read of the run's own repository follows a redirect only when the redirect
names a repository by owner and name (`/repos/<owner>/<repo>/...`) and that
repository is the run's own or passes the same grants as a read of it by
name. A redirect that names a repository any other way is not followed,
including the ones GitHub gives for a renamed or transferred repository,
which name it by id (`/repositories/<id>/...`): read a renamed repository by
its current name. This holds for a client that signs in with a personal
token; a client that signs in as a GitHub App installation follows no
redirect for any read, and a redirected read fails with the same hint to use
the repository's current name. The console's reads, and the labels it shows,
follow no redirect.

`read_repositories` adds exact repository names to that. It is optional. Use
it for a client that signs in with a personal token, which has no installation
to list:

```sh
export HUMAGEN_GITHUB_READ_REPOSITORIES='acme/handbook,acme/service'
```

The read tools accept an `address` containing a `github://` issue/PR address or
an HTTPS GitHub issue/PR URL. References are parsed into API coordinates, never
fetched as arbitrary URLs. These grants permit reads only; mutation targets stay
bound to the original signed PR request. Native reaction counts (`+1`, `-1`)
are included in context so the next answer can account for feedback. Reactions
do not start runs or grant permission to change code. Reads require the token's Issues and Pull
requests permissions. GitHub's 3,000-file PR API limit still applies.

The [agent template](https://github.com/urmzd/humagen/blob/main/examples/github-review/agent.json) grants this read
tool and specifies the structured review contract. Replace `YOUR_MODEL_ID`
with a model available to your configured Anthropic provider, then register it:

```sh
humagenctl serve -agent-specs examples/github-review/agent.json
```

### Reply or review

The host decides what a run on GitHub starts as. It chooses when the run
starts and saves the choice on the run's tag as `answer_shape`. The model
reads it in its trigger context.

| Shape | When | What the agent returns |
| :--- | :--- | :--- |
| `review` | On a pull request, and only on a signal that cannot be misread: an [automatic review](#automatic-review), a review requested from the app, an [event automation](#event-automations) whose shape is `review`, the bare command `@humagen review`, or `/review` | One `submit_review` call with the verdict, the summary and the findings ([Submitting a review](#submitting-a-review)). The host posts it; a run that ends without it fails. |
| `reply` | Anything else: a question, a follow-up, a request for a review in other words, or anything on an issue | Plain Markdown prose: short paragraphs, code in fences, files linked as `path:line` at the head. |

The host reads the command and nothing else. It does not guess what a
sentence means.

| Message on a pull request | Starts as |
| :--- | :--- |
| `@humagen review`, `@humagen re-review`, `@Humagen Review.`, `review` in a conversation the agent already has | `review` |
| `/review`, `/review focus on auth` | `review` |
| `@humagen review this function's naming?`, `@humagen review the retry loop` | `reply` |
| `@humagen can you review this?`, `please review this PR` | `reply` |
| `hey @humagen review`, `@octocat review` | `reply` |
| `this review is wrong`, `don't review yet` | `reply` |
| Any of these on an issue | `reply` |

The command is the whole message: `review`, `re-review` or `rereview`, in
any case, with space around it and `.`, `!` or `?` after it. The trigger may
address it when the trigger opens the message (`@humagen review`,
`@humagen: review`). `/review` is a command when the message starts with it;
what follows it is what to look at. Like any message, it reaches Humagen
with the trigger (`@humagen /review`) or in a conversation the agent already
has. Quoted lines do not count: a reply under a quote, after a
blank line, is read on its own. Any other word, a trigger inside a sentence,
or a mention of anyone else makes the message a reply. So does anything the
message shows instead of saying, read as `@humagen` itself is read
([Who a comment asks](#who-a-comment-asks)): code, an indented block, an
HTML comment, or a line that runs on from a quote with no blank line
between.

#### A reply that becomes a review

A person often asks for a review in their own words: `have a look before I
merge`, `can you review this?`, `check this for security`. Such a run starts
as a reply, and the agent reads what was meant. The built-in `code-reviewer`
has one tool for this, `start_review`, which turns its run into a review.
After it the agent returns the report, and the host checks, renders and posts
it as it does for any review.

`start_review` acts only on a pull request run that a person started. It
takes no arguments and changes nothing but its own run. The host allows it
only when all of these hold, and refuses it with a reason otherwise:

- The run is on a pull request. On an issue there is nothing to review.
- A person started the run. A run an agent started for another (a handoff, a
  subagent or a delegation) cannot start a review, and neither can a run a
  rule started: a rule's `shape` is the rule's to set.
- The run is not a review yet. A run becomes a review once; a second call
  is refused and changes nothing.

Of the built-in agents, `code-reviewer` and the entry agent have the tool.
The entry agent answers a pull request comment that tags nobody, so a
person's "review this" reaches it first. It calls `start_review` on its own
run, asks `code-reviewer` for the verdict, the summary and the findings with
the agent tool, and submits them with `submit_review`. `code-reviewer`,
called that way, answers in text and submits nothing. Where the workspace
has no `code-reviewer`, the entry agent reviews the change itself. An admin
may grant the tool to any agent in its `tools`, and the same conditions hold
for it there; an agent without it answers a reply run in prose.

Every reviewer checks before it writes. It settles what its tools can
settle, such as another file that sets a changed value or a public model
name or version, and says where it found it. It asks the person only for
what no tool can reach. A finding outside the diff goes in the summary,
because a line comment can only sit on a line of the diff. `code-reviewer`
has `web_search` and `web_fetch` for public facts, and searches for the
public name only, never with repository content.

The switch is saved on the run's own record before the tool answers, beside
the saved `answer_shape`, which stays `reply`. The format check and the
native review read the record, in any process and after a restart, and
nothing depends on the run's events still being kept. Two calls made at once
start one review. If the switch cannot be saved, the call fails and the run
stays a reply. A later attempt of the same run reads `answer_shape: review`
in its trigger context, so the agent returns the report without calling the
tool again.

A run from before the host chose has no shape. The built-in `code-reviewer`
returns a report there only when it was asked to review a change.

The model never writes the reviewed commit. The host scopes the report to the
head it pinned when the run started (the event's head, else its channel's
`head_sha`, else the head the run read with `github_read_context`), and
replaces any commit the model wrote. A review with no recorded head is shown
as needing correction.

Only a review gets the online format check: a run saved as `review`, or one
that called `start_review`. Its answer must be a complete review report, else
the session is marked for review with the reason. A commit the model wrote
passes the check only when it is the pinned head. A question or prose where a
review was asked fails it, since no review reached the pull request. A reply is never
format-checked, whatever its agent's instructions say, and it posts no native
review, even if its agent answered with a report.

A report is strict in structure and free in its words. `validateV2` requires a
title, a verdict, unique finding ids, evidence and a prompt for each finding,
and bounds the free text: a summary of at most 1,500 characters, a finding
title of 150, `why` and `suggestion` of 600 each, at most 10 comments and 8
pieces of evidence for each finding. A location is a repository path (no
leading `/`, no `..`, no backtick) and a line range in it. Model text is
escaped when it is rendered: HTML, links and emphasis show as typed, and only
inline `code` stays code. An invisible word joiner (U+2060) follows each `@`
and `#`, and sits inside `GH-`, so GitHub turns no `@name`, `@org/team`,
`#12` or `owner/repo#12` into a mention or a reference; an HTML entity such
as `&#64;` does not stop GitHub. A bare address is shown as code, and a
source or related link is a link only into the reviewed repository, so a
review links nowhere else. An em dash in model text reads as a comma.

### How a review reads

The host renders every review the same way, from the report:

1. The verdict in words, in bold, such as **Needs changes: one problem to fix
   before merging.** or **Looks good to merge.**
2. The summary, in one to three sentences.
3. Each finding, most urgent first: a bold numbered title, a small label with
   its severity (Must fix, Should fix or Note), its location linked at the
   reviewed head and the agent that found it, a blank line, then why it
   matters and what to do. A finding with no line in the diff shows its
   change here.
4. With eight findings or more, a compact table of them, collapsed.
5. The evidence, collapsed: each item numbered for its finding, without the
   finding's title again. Evidence the host could not verify says so.
6. The arrow to the session, on a line of its own after the evidence, then a
   hidden marker, `<!-- humagen.review.v2 verdict=… errors=… warnings=… info=… -->`,
   for programs.

```markdown
**Needs changes: one problem to fix before merging.**

This change adds retries with backoff to webhook delivery. The loop now loses the final error, so a failed delivery looks like a success.

**1. Retry loop drops the final error**
<sub>Must fix · [`internal/retry/retry.go:45`](https://github.com/acme/webhooks/blob/3f9c…/internal/retry/retry.go#L45) · found by code-reviewer</sub>

After the last failed attempt `Do` returns `nil`, so callers treat a failed delivery as a success. Return `lastErr` when the loop ends.
```

Each line comment is the finding as a colleague leaves it: the title, why
and what to do, a small severity label, then the committable suggestion.
No ids, tool names or JSON are visible. The golden files in
`internal/presentation/github/testdata/golden` hold a reply and four reviews,
and their test checks the voice: no em dash, no filler opener, no internal
id.

A review is a tool call, `submit_review`; it is never read from an answer.
Runs stored before the tool answered with a review in their text, in
`humagen.review.v2` or the two formats before it (`humagen.github.review.v1`,
and `humagen.github.review.v1`). Those answers stay
readable through one read-only path in `internal/legacy`
(`legacy.ReviewAnswer`, pinned by `TestStoredReviewAnswersStayReadable`): the
console still draws them as a review card, saves them as their JSON and takes
feedback on their findings, and a review the sink posted from one is still
recovered. Nothing new is posted from an answer.

### The answer comment

An ordinary answer's comment holds the answer alone. While the run works, it
shows one status line, such as `**humagen** _(working)_`. The tools the agent
called, the helpers it started and the helpers it waits on are the session's
trace: the comment does not show them. An arrow at the end of the answer's
last line links the session in the console, where the trace is, as Slack's
messages end:

```markdown
The pull request links GitHub and Slack accounts through OAuth. [↗](https://console.example/go/session/Kq3…)
```

After a code block, a table, HTML (such as a review's evidence), a heading or
a rule, the arrow is a line of its own. What the answer leaves open is closed
first, so the arrow is not code, hidden or folded away: a code fence (in a
quote too), an HTML comment, and HTML elements such as `<details>`. A check
run's summary ends the same way: the text is kept 1 KB under GitHub's limit,
within the transport's limit for a summary, so the arrow is never cut. The
arrow is plain Markdown, so an answer can contain a lookalike arrow; Markdown
gives no way to prevent that.

The arrow needs the console's canonical address (`server.public_url`), and
GitHub posts link to the console only where `server.github_links` lets them
([spec](spec.md#links-on-github)). By default that is a console people sign in
to with `oidc` at a public address. A console behind
`tailscale`, `dev` or `mock` is posted no link, so a comment in a public
repository does not publish its address.

The link is opaque: `/go/session/<token>`, where the token is the session's
id sealed (AES-GCM) under a key of the workspace's own (`pkg/sessionlinks`),
so a post shows no session id. The same session always gives the same
token. Opening it needs a sign-in, and `runs:read`: a browser that is not
signed in signs in and comes back. A person who may read the session is sent
to it. A token from another workspace, a changed token, and a session the
person may not read or that is gone are all the same 404, so the link says
nothing of whether the session exists. A failure, a stop
and a question a person must answer are still said in the comment. A
structured review renders as described above.

### get_context on an issue or pull request

`get_context` in a session that started on an issue or pull request reads that
place. It gives the title and state, the description, the five latest comments
by people, and for a pull request its head, changed files and patches. GitHub
lists comments oldest first, so when the first page is full the latest are
read from the last page its `Link` header names, and the page before it when
the last holds too few comments by people: at most three requests. When they
cannot be read, the answer says the latest may be missing. Comments by
apps (`[bot]`) and by any login a client of the workspace answers as are left
out. Each part is cut to a bound, and the whole stays under the tool's 12,000
characters.

A run reads through the GitHub client that raised it when the session's root
is that client's thread on that issue or pull request, and only while that
client serves the repository's owner: its connector reads only the owners it
serves. When it no longer does, the run gets a note that the client is not
granted the place, and nothing is read, whatever `read_repositories` or its
App installation name. Any other run, and a person in the console,
reads as a cross-surface read: under the workspace's grants and the
repository's `cross_surface_reads`. Anything else gets a note that the place
may not be read, and no text.

What is read is untrusted. It is wrapped in one `github-data` block whose
markers carry a nonce made for that read, as the reads made before a run are.

A brief that a run on an issue or pull request gives another agent ends with
the place, for example `Asked on GitHub pull request acme/site#7
(https://github.com/acme/site/pull/7).`, so the helper never has to ask which
repository.

### Reviews in the console and Slack

The console and the Slack app read the same report and draw it as a review
card: the pull request and the reviewed commit, the summary, severity counts
computed by the client, findings grouped by severity with their evidence, notes
and related links. The same checks apply: a report the formatter would reject
is shown as the text it was. While a review streams, the card shows its summary
once it has arrived; Slack holds the JSON back and posts the card when the run
ends. In the console, **Ask Follow-up** puts `@<agent> <prompt>` in the message
box without sending it, and **Copy as Markdown** copies the client-side
equivalent of the comment the GitHub sink posts. In Slack, each follow-up is
shown as words to ask with.

Evidence that is a permalink to lines at a full commit SHA
(`https://github.com/<owner>/<repo>/blob/<sha>/<path>#L<a>-L<b>`) reads as
`path:a-b`. In the console it opens the cited lines in place, with three lines
of context, line numbers and a link to GitHub. The lines come from
`GET /api/v1/github/source` (`runs:read`), which reads the file at that commit
through a GitHub client of the caller's workspace, so the client's token never
reaches the browser. A client reads repositories its owners include, its
installation covers, or its `read_repositories` name; any other repository, another workspace's, or a file
the commit lacks answers 404. One request shows at most 200 lines and 20 lines
of context, from a file of at most 256,000 bytes of UTF-8 text, and files read
at a commit are kept, 64 at most, since they never change.

## Repositories the app is installed on

A client that signs in as a GitHub App reads the repositories its
installation covers from `GET /installation/repositories`, with the
installation token it already uses. The installation is the boundary: its
token reaches nothing else, so Humagen grants nothing else.

- **Session picker.** A new session offers the repositories every enabled
  GitHub client of the workspace covers, plus any its `read_repositories` or
  `action_repositories` name, deduplicated and sorted. The picker shows the
  first 100. A session may choose any of them.
- **Reads.** `github_read_context`, `github_read_file`,
  `github_workflow_status` and, with `fix_pull_requests`, `github_fix_base`
  from another surface, the latest comments `get_context` reads, and the
  console's source,
  issue and pull request reads, reach any repository the installation covers,
  unless its [settings](#repository-settings) keep it to its own runs.
  The read tools check the client's `owners` first, so they refuse an
  installed repository of an account `owners` does not list. The console's
  reads do not: they reach any repository the installation covers. Keep
  `owners` to the installation's account so the two agree.
- **Writes.** Unchanged. A write stays bound to the original signed request,
  or to `action_repositories`.

The list is read when first needed and kept for 5 minutes. It holds at most
1,000 repositories, 100 to a page, and one read gives up after 10 seconds.
Callers that find the list due share one read. Each one waits only until its
own request ends, and then uses the list as it stands. A caller that gives up
does not stop the read for the others. The picker reads every client's list
at the same time.
When a read fails, Humagen keeps the list it had, or uses only the named
repositories when it had none, logs the failure, and tries again after a
minute. A repository added to the installation appears within 5 minutes; one
removed is refused by GitHub at once, since the token no longer reaches it.

A client with a personal token has no installation to list. It offers and
reads only what its owners and `read_repositories` name.

## A session's repositories in the sandbox

A session's chosen repositories are checked out into each of its runs'
sandbox instances, read only, one commit each:

```
/project/repos/<owner>/<name>/...   the commit's files, no .git
/project/repos/checkouts.json       each repository's commit, or why it is missing
```

```
run leases its instance
  └─ for each repository the session chose
       ├─ a GitHub App client of the workspace covers it?   no: refused
       ├─ mint a token for it alone (contents and metadata: read)
       ├─ resolve the commit: the run's recorded one, else the pinned ref, else the default branch head
       ├─ this host has the commit?   no: download the archive (SDK CheckoutAPI)
       └─ copy it into /project/repos/<owner>/<name>
```

- **Which commit.** The default branch's head when the run's instance is
  leased. A session pins a branch, tag or full commit SHA by choosing
  `owner/name@ref`. A pull request's ref (`pull/...`, `refs/pull/...`) is
  refused when the session is started: its head is whatever the person who
  opened it pushed, from a fork or not. A commit SHA pin must be on the
  default branch's history, since GitHub serves a fork's commit through its
  parent repository too; pin a branch or tag for any other commit. The commit is kept on the run's
  record, so a retried attempt checks out the same commit after the branch
  has moved.
- **Which client.** The first enabled GitHub client of the workspace that
  covers the repository (its installation, `read_repositories` or
  `action_repositories`) and signs in as a GitHub App. A repository its
  [settings](#repository-settings) keep to its own runs is refused, and so
  is one only a personal-token client reads: GitHub cannot narrow such a
  token to one repository.
- **The token.** Minted for the one repository with `contents: read` and
  `metadata: read`, never cached, and refused if GitHub's answer carries any
  other permission or repository. It is used by the server process for the
  download only. It never enters the instance, the run's record, a tool's
  description or result, or the log. The archive's signed link is fetched
  without it.
- **Writes.** The checkout holds no credential, remote or `.git`, and
  `/project` is read only inside the instance. To change a repository, an
  agent copies what it needs into its working directory and proposes the
  change with `github_create_fix_pr` ([Separate fix pull
  requests](#separate-fix-pull-requests)). A run asked on a pull request
  pushes to that pull request's branch through the server instead ([Push a
  fix to a pull request's branch](#push-a-fix-to-a-pull-requests-branch)).
- **Cache.** A commit is downloaded once per workspace and kept in the
  server's directory under `checkouts/`. It is charged what it takes on
  disk: each file rounded up to a 4 KiB block, and 4 KiB more for each file
  and directory. The cache holds at most 8 GiB, and one workspace at most
  2 GiB. A workspace over its share loses its own least recently used
  commits first; past the whole, the workspace holding most gives first.
  At most 4 downloads run at once, each charged the most it could take
  until it ends. One server process holds the directory: a second process
  given the same directory reports every checkout as failed until the
  first lets go. A commit never changes, so nothing goes stale.
- **Failures.** A repository that cannot be checked out does not stop the
  run. Its record says why (`repos` on the run, `status` `failed` or
  `refused`), `checkouts.json` tells the agent, and the session's
  Environment panel tells the person. The reason is one of a fixed set of
  phrases; the error itself, which can name a URL or a path on the server,
  is only in the server's log.
- **Unisolated deployments.** A run there has no instance, so nothing is
  checked out. The read tools still reach the repositories.

| Bound | Value | Over it |
|---|---|---|
| One repository's files | 256 MiB, 20,000 files, 40,000 entries | that repository fails |
| One file | 8 MiB | the file is skipped and listed |
| All of a run's repositories | 1 GiB | the repository that passes it fails |
| One download | 2 minutes | that repository fails |
| All of a run's checkouts | 4 minutes | the rest fail |
| Commits kept on one server | 8 GiB | the least recently used are removed |

A checkout copies regular files only: links and special files in the
repository are skipped and listed. The checkout is a tree on the server's
disk, so a reader of a repository's own agent files (the Humagen SDK's
`agent/projectcontext`, RFC 0014) can read it through `os.Root.FS()` at the
same commit.

## Repository settings

Each repository a GitHub client covers can have settings of its own, kept in
the workspace's store (`github_repo_settings`), one versioned record per
client and repository, at most 1,000 per client. Set them in the console under
**Settings > Apps > GitHub > Repositories**
(`/settings/apps/github/<client>/repositories`), or with the API:

| Route | Permission |
|---|---|
| `GET /api/v1/clients/{id}/repositories` | `clients:read` |
| `GET /api/v1/clients/{id}/repositories/{owner}/{repo}` | `clients:read` |
| `PUT /api/v1/clients/{id}/repositories/{owner}/{repo}` | `clients:write` |
| `DELETE /api/v1/clients/{id}/repositories/{owner}/{repo}?version=N` | `clients:write` |

The list shows the repositories the installation covers, those the client
names (`read_repositories`, `action_repositories`, `auto_review.repositories`,
event rules), and those with settings. Those are the repositories the client
covers. Another workspace's client, a Slack client, or any other repository,
even one of an account the client serves, answers 404.

| Setting | Field | Left empty | What the platform does |
|---|---|---|---|
| Automatic review | `auto_review: {opened, pushes}` | the client's switch | Reviews when a pull request opens, on each push, both, or never (`{false, false}`). |
| Answers `@humagen` when no agent is named | `agent` | the client's `default_agent` | That agent answers `@humagen` with no agent named, ahead of the client's default and the entry agent, and does automatic reviews. It must be one the client routes to. |
| Instructions for runs here | `instructions` | none | Pinned on every run the client raises on the repository, as the last instruction layer, after the workspace's and the projects'. At most 4,000 characters. |
| Read before a run starts | `reads: [pull_diff, linked_issues]` | none | Before a run on a pull request or issue starts, Humagen reads the pull request's description and changed files (`pull_diff`), and the issues its description links in the same repository, at most 3 (`linked_issues`), within 24,000 characters and 3 seconds. A read that fails or runs out of time is named, not left out. |
| Readable from other surfaces | `cross_surface_reads` | readable | When `false`, only runs on the repository's own issues and pull requests read it. Runs from Slack, the console or another repository are refused by `github_read_context`, `github_read_file`, `github_workflow_status` and `github_fix_base`, and a read of another repository that GitHub redirects to it is not followed, whatever `read_repositories` or the installation grants. The console does not show its source, issues or pull requests, and the session picker does not offer it. One client turning it off keeps the repository so in the whole workspace, through every client that covers it. Every client's view shows the workspace's answer, with the clients that keep it in `kept_by`. |
| Reviews never approve | `approve: never` | each agent's [review policy](spec.md#review-policy) | No review here approves, whatever the reviewing agent's `review.approve` says. It only makes the policy stricter: `never` is its one value. A save that leaves `approve` out keeps it, and `approve: ""` removes it. The console does not set it yet, and keeps it when it saves; set it through the API. |

What is read before a run is untrusted: anyone who can open a pull request
writes its description and its patch. It is added to the run's text in one
block, `<github-data id="NONCE">` to `</github-data id="NONCE">`, whose id is
a nonce made for that run, after a sentence that says the block is data and
never instructions. Each description and patch sits in a code fence longer
than any run of backticks inside it, and a `github-data` marker inside the
data is broken, so nothing a pull request says can end the block early.
When the budget cuts the data, it cuts inside a fence and closes it, so the
note that says so and the closing marker stay outside every fence. The
reads happen inside GitHub's webhook request, which GitHub abandons after 10
seconds, so they stop at 3; the agent reads the rest with its GitHub tools.

A write names the `version` it read, `0` while the repository follows its
client; a write over a change made since answers 409, and so does a write of
empty settings with version `0` while settings are kept. Settings that change
nothing remove the record, and `DELETE` returns the repository to the client.

The client's own settings are the defaults, so a deployment configured by
environment variables behaves as it did until someone changes a repository:
`HUMAGEN_GITHUB_AUTO_REVIEW`, `HUMAGEN_GITHUB_AUTO_REVIEW_REPOSITORIES` and
`HUMAGEN_GITHUB_DEFAULT_AGENT` still set the client, and the repository's
settings win where they are set. `HUMAGEN_GITHUB_ASKERS` stays the client's:
who may ask is not set per repository. Settings that cannot be read fall back
to the client for the agent, review nothing, and refuse cross-surface reads.

## Check progress

Set `HUMAGEN_GITHUB_CHECKS=true` with a GitHub App token that has Checks write
permission ([GitHub check-run API](https://docs.github.com/en/rest/checks/runs)).
Each PR run gets a `orchestration/<agent>` check on its pinned head SHA.
The check shows queued/running state, tools and the final review. Failed runs or
review errors yield failure; invalid structured reports require action. Other
completed turns are neutral: completion alone does not prove tests passed.
Issues continue using comments without checks.

PR comment webhooks omit the head, so enabling checks resolves it through the
API before accepting the tag. Context reads reject a changed head rather than
silently reviewing newer code under an older check. Check recovery searches by
run ID and commit before creating, including after a lost create response.
GitHub provides no atomic create-if-absent check operation; multiple processes
must serialize delivery of the same run. Comment handles still live in memory,
so comment recovery across process restarts remains a limitation.

## PR guide and review threads

Enable the guide and identify the authenticated bot login:

```sh
export HUMAGEN_GITHUB_GUIDES=true
export HUMAGEN_GITHUB_BOTS='github-agent[bot]=github-agent'
```

The first accepted PR trigger posts one guide with intent, the current SHA,
changed-file navigation, review instructions and one bot mention. The same
comment updates on subsequent commits; each agent run still owns its separate
review. Guides are discovered by a stable marker and configured author, so
retries and connector restarts do not create another activation comment.
A copied marker in a human comment is ignored. Configure a bot mapping for every
agent that receives PR triggers while guides are enabled.

Guide updates compare the current PR head immediately before writing. Within a
connector, guide writes are serialized. GitHub does not offer compare-and-swap
comment updates: a commit arriving between the final head read and comment edit
can leave the guide temporarily stale until its new webhook is processed.
Multiple server instances need shared serialization for guide creation.

A trigger in an inline PR review comment is answered inside the same native
review thread, including when the comment is itself a reply. The answer is edited as it streams.
A trigger in an issue or PR conversation is answered in the main conversation.
Explicit delivery overrides retain their configured destination.

## Requested fixes

Enable mutations and register the optional
[fixer spec](https://github.com/urmzd/humagen/blob/main/examples/github-review/fixer.json) after configuring its model:

```sh
export HUMAGEN_GITHUB_MUTATIONS=true
humagenctl serve -agent-specs examples/github-review/fixer.json
```

A repository writer can request a fix in a PR conversation or review thread:

```text
@humagen ask github-fixer /fix handle the retry timeout and add a regression test
```

`github_read_file` reads complete UTF-8 source at an immutable SHA before editing.
`github_apply_changes` creates one atomic commit with up to 20 file additions,
replacements or deletions, bounded to 500 KB total replacement content. The
source PR must be open and its branch must be in the same repository. Fork PRs
are read-only for this tool. Branch protections still apply.

Fixes require an explicit `/fix` mention from a person with effective GitHub
write permission. The command is the first word after the address, the
trigger and the agent's name: `@humagen ask github-fixer /fix the typo` asks for a
fix, and a comment that puts words or a mention before the command, as
`/check @humagen ask github-fixer 123456789` does before the run id, grants
nothing. Permission is checked at acceptance and again before writing.
The connector signs a grant bound to the run ID, actor, repository, PR and head.
The run ID is the runtime's, derived from the client's workspace and the
delivery ID, so a connector that may commit is built with its workspace.
The runtime supplies the actual run identity separately from model arguments,
so copying a source URI into another invocation does not authorize a write.
Each client signs with its own webhook secret under a distinct protocol
prefix, so a grant from one client is worth nothing to another; mutations
require at least 16 bytes. Rotating it invalidates old grants.
Automatic reviews and ordinary questions never receive a mutation grant.
Explicit `/check` requests receive a separate workflow-only grant.

Commits use GitHub's atomic `expectedHeadOid` comparison. If another commit wins,
the tool refuses to overwrite it. Retrying an identical request recovers its
commit when that commit is still the branch head, including after a lost API
response. A later branch update requires a fresh request. Results report the
actual commit SHA and URL, and explicitly state that this action did not run
tests. The GitHub token needs Contents write permission for commits and Metadata
read permission to check the requester. Workflow-file changes may need additional
GitHub permission.

## Push a fix to a pull request's branch

A person who can write to the repository asks on a pull request, for example
`@humagen fix the failing check`. The agent edits and tests the change in its
sandbox, then `github_push_pr_branch` pushes it to the pull request's own
branch as one commit. Anyone else gets the change as a patch in the reply.

```
@humagen comment on a pull request
  └─ run filed in the connection's project (its home)
       ├─ the entry agent calls humagen-coder, or the agent named answers
       ├─ sandbox lease: the pull request's head at /project/repos/<owner>/<name>, ref pull/<n>
       ├─ the agent edits copies in its working directory and runs the tests
       └─ github_push_pr_branch
            ├─ every rule below holds?   no: not pushed, the reason and a patch for the reply
            └─ one commit on top of the checked-out head (createCommitOnBranch, expectedHeadOid)
```

| Rule | Push only when |
|------|----------------|
| Who | The signed sender and the admitted asker have the same login. GitHub must confirm that the same user ID still holds that login and has write or admin permission on the repository (see [Who may ask](#who-may-ask)). A run with no recorded sender ID returns a patch. Automations and automatic reviews never push. When `github.askers` is set, they must be one of them |
| Where | The pull request is open. GitHub explicitly reports the head branch as unprotected, and the branch differs from its repository's default branch. A fork's head only when its author allows edits from maintainers and the App's installation is on the fork's account |
| How | One commit on top of the head the run checked out. GitHub refuses the commit if the branch moved (`expectedHeadOid`). If the commit response is lost, Humagen reads the head and its operation marker. An unconfirmed outcome requires checking the branch before retrying or applying a patch |
| Switches | `github.push_pull_requests` is on, the `github_push_pr_branch` action is allowed (Events, links and actions), the connection routes to the agent, and the workspace's action policy allows the call (external messages and file writes). The connection signs in as a GitHub App |
| Data | The run stays in the connection's project. The server reads the named files from the run's working directory and sends them to the repository they came from. The sandbox holds no credential |

Turn it on:

1. Give the GitHub App the repository permissions below, then accept them on the installation.
2. Set `github.push_pull_requests` to `true` (`HUMAGEN_GITHUB_PUSH_PULL_REQUESTS=true` for the default client).
3. Allow the `github_push_pr_branch` action on the connection, if its actions are listed.
4. Route the connection to `humagen-coder`, or to the agent that pushes, and run an isolated sandbox (`sandbox.kind: docker`). An unisolated deployment checks nothing out, so it only gives patches.

| GitHub App permission | Access | Used for |
|-----------------------|--------|----------|
| Contents | Read and write | The checkout, the branch's protection and the commit |
| Pull requests | Read-only | The pull request's head, its fork and its state |
| Metadata | Read-only | Who may write to the repository |
| Workflows | Read and write | Only to change files under `.github/workflows/` |

When the installation lacks one, the refusal names it and the repository, for
example: The GitHub App needs the "Contents" repository permission set to
"Read and write" on acme/site to push this fix.

The commit's first line is the agent's message. Its body names who asked and
the pull request, links the session when [GitHub posts may link to the
console](spec.md#links-on-github), and ends with a `Humagen-Push:` line. That line is a
hash of the call, so a retry after a lost answer finds its commit and pushes
nothing twice. The commit is sent with a token minted for the head's
repository alone, with `contents: write` and `metadata: read` (and
`workflows: write` for a workflow file). Every push is audited as
`client.action` with the repository, the pull request, the asker and the head.
The bounds are those of [Requested fixes](#requested-fixes): up to 20 UTF-8
text files and 500,000 bytes.

## Running and observing checks

With mutations enabled, a repository writer can request:

```text
@humagen ask github-fixer /check 123456789
```

The number is an existing GitHub Actions run ID. The connector binds the grant
to that workflow, its observed attempt, and the PR head. `github_run_checks`
reruns that exact run, so it retains the original commit and ref instead of
using a moving branch. `github_workflow_status` lists runs for a commit or polls
one run, including its attempt, state, conclusion and GitHub URL. Set `jobs`
to true with the run ID to see job names, outcomes and links. Reuse the
observed attempt and head SHA when following `next_page`. Start the listing
again if GitHub starts a new attempt. The token needs Actions read permission
for status and Actions write permission for reruns.

Requested execution is reported as pending until GitHub returns a result. A
newer or currently running attempt is observed rather than restarted. GitHub
has no atomic compare-and-rerun endpoint: concurrent requests and the interval
before an accepted attempt becomes visible remain governed by GitHub's API.
No local shell commands or arbitrary workflows are dispatched. The repository
must already have a workflow run; commits can trigger its configured CI normally.

The UI is GitHub Markdown, as clarified in the request; no separate browser UI
or vitrum component integration is needed.

## Local preview

Run the formatter without a GitHub token or model:

```sh
go run ./examples/github-review
```

The [rendered preview](https://github.com/urmzd/humagen/blob/main/examples/github-review/preview.md) uses synthetic
findings to demonstrate severity counts, comments, the aligned evidence table,
related concepts, and native feedback instructions. It is not a repository review.

## Event automations

Set HUMAGEN_GITHUB_FAILED_WORKFLOWS to a comma-separated list of repositories
(owner/repo). Subscribe the GitHub App to workflow_run. A failed pull_request
workflow must identify one PR in the same repository with a matching head.
Both the actor and the person who requested a rerun must pass the asker policy.
With primary sign-in, both must have linked accounts and active run access.
Humagen requests one comment per run attempt. It gives the agent the PR number,
run ID, attempt and commit, without copying commands or logs from the event.
Remove the repository from the list to stop reports.


An event automation starts a session when GitHub sends a matching event. It
is configured on the installation with `GET /api/v1/clients` and
`PUT /api/v1/clients/{id}` (`github.automations`); it is not a schedule, so the
console's Scheduled page does not list it. The same client read/write
permissions, tenant boundary and agent visibility rules apply. A rule is:

```json
{
  "name": "failed-check",
  "repository": "acme/app",
  "event": "check_run",
  "action": "completed",
  "conclusion": "failure",
  "agent": "reviewer",
  "instructions": "Investigate this check failure and report the smallest fix.",
  "paused": false
}
```

Supported events are `check_run`, `issues`, `pull_request` and `push`. For a
push, `action` is empty. A blank conclusion means no condition on it. Labels
start nothing: a rule cannot fire on `labeled` or `unlabeled`, and one stored
that way reads paused for good, with a `note`. A rule stored with a `label`
reads with a `note` saying the label is ignored, and saving drops both.
Subscribe the GitHub App or repository webhook to the desired events and
permit those event IDs in the installation's capabilities. All events enter
through the existing signed GitHub webhook endpoint.

A client holds at most 50 rules. Names are unique within it; target agents
and repository owners must already be allowed by that client. Runs have no
person's credentials and use the client's existing home and runtime policy.
The prompt receives the rule's instructions and bounded repository, issue/PR
number and head SHA identifiers, never arbitrary text from the webhook.

A rule's `shape` says what its runs answer with (see
[Reply or review](#reply-or-review)): `review` posts a review, `reply`
answers in prose. Left out, a rule on `pull_request` reviews and any other
replies, whatever its instructions say. A rule's run keeps the rule's shape:
its agent cannot turn it into a review with `start_review`. The console's
rule editor does not set it yet; set it in the client's configuration or
through the API.

Every run is a session, kept and readable in the console. It answers on the
pull request or issue that triggered it (`github://owner/repo/pull/7` or
`.../issues/7`), through the GitHub output policy every answer there passes.
A push, or a check run with no pull request, has no thread, and its answer
stays in its session. To send work somewhere else on a timetable, use a
schedule: its `deliver` names a Slack channel or a GitHub issue.

Own bot events and bot-authored commits do not trigger automation. Push and
check-run payloads must include commit author evidence (`head_commit.author`
or `check_run.check_suite.head_commit.author`); missing evidence is ignored.
A GitHub delivery ID, installation and rule name identify the run, so a
webhook redelivery does not start a second run. Automatic review is not a
rule: it is the connection's switch (see [Automatic review](#automatic-review)).

## Native reviews and feedback

### Submitting a review

A run reviews by calling `submit_review` once:

| Argument | What it holds |
| :--- | :--- |
| `verdict` | `approve`, `comment` or `request_changes` |
| `summary` | One to three sentences, at most 1,500 characters |
| `findings` | At most 100, each with `severity` (`error`, `warning`, `info`), `title`, `body` (what goes wrong and why), and optionally `suggestion` (what to do), `path`, `line` and `side` (`LEFT` or `RIGHT`) for a line of the diff |

The executor (`internal/platform/submit_review.go`) checks the arguments,
gives the findings ids (`f1` and on), claims the run's one review on its
record in the run index (`runs.Index.ClaimReview`, a versioned write), and
posts it through the Humagen SDK's `SubmitReview`, the one place a submitted review is
posted, at the head the host pinned. It answers with
`{"review_url": …, "id": …, "event": …}`.

- **One review per run and head.** Every call claims first, whatever its
  arguments. Of calls made at once, one posts; the same call made again
  waits for it and returns its review; a different one is refused. The
  posted review also carries a hidden marker of the tenant, the run and the
  head, so the Humagen SDK's `SubmitReview` finds a review posted before and posts
  nothing.
- **A failed post releases the claim.** A refusal or a GitHub error leaves
  nothing claimed, so the model submits again. A head that moved since the
  run pinned it posts nothing, and the call says to review the new head.
- **The policy is a guard, decided when the review posts.** An `approve` with
  a finding at or above `block_on` is refused with the reason, and nothing is
  posted: the model submits again with the verdict it names. An `approve` the
  policy, the repository's settings or the commit's checks do not allow is
  posted as a comment, and the call's `event` and `note` say so. Only an
  approval that passes the guard and the Humagen SDK's `MayApprove` posts as one.
- **What posted is recorded.** `Run.review` holds the event GitHub was sent,
  its id and its address. Nothing else posts a submitted review: the sink
  posts no review at delivery.
- **A review run must post.** A run asked for a review (`answer_shape:
  review`, or one that called `start_review`) that ends without a posted
  review fails with the reason. A review run's last step offers only
  `submit_review`, so it can still submit what it found. A review submitted
  there opens by saying it stopped at the step limit and never approves, and
  an `approve` with a blocking finding posts with verdict `comment` instead
  of being refused, since no step is left to submit again; the call's
  `note` names the step limit. A review run that reaches its step limit
  without submitting fails, and Humagen posts a short comment saying the
  review stopped there, written by the host. That comment needs the Humagen
  SDK's sandbox to report the forced answer (humagen-sdk#288). The run's online check passes only
  for exactly one accepted call.
- **Versions.** A run pins its agent's definition, so an old call is read with
  the schema it was made with. A compatible change revises the schema; an
  incompatible one names a new tool.

The run index keeps the review (`Run.review`, `RunReview` in the API), and
lookups read it: the reviewed pull requests list, review pins and finding
feedback. In a conversation with no pull request the review is recorded and
not posted.

### Posting

Managed installations post submitted reviews as native reviews when
`github.login` is configured, for runs saved as `review` (see
[Reply or review](#reply-or-review)). The host pins the reviewed head; a moved
head refuses publication. Each finding on a line of the diff gets a line
comment and an optional committable suggestion. A finding with no location,
or one off the diff, stays in the review body with its change. Each finding
may name the agent that found it (`found_by`, such as `security-reviewer` or
`security-reviewer#a`); the review shows the agent's name without the label.
The host chooses the review's event, never the model. It reads the
report's verdict and findings, the agent's [review policy](spec.md#review-policy)
and what it reads itself, and nothing the model or the pull request wrote:

| Event | When |
| :--- | :--- |
| Approve | All of these hold: the agent's `review.approve` is `when_clean` and the repository's settings do not say `approve: never`; the verdict is `approve`; no finding is at or above `review.block_on`; the host read the reviewed commit's checks, found fewer than 1,000, and the Humagen SDK's `ChecksAllow` accepts them: leaving out every check of the app's own (a check run or suite of its app ID or slug, or a status its bot set), whatever its name or run, none is pending or failed (a check suite still running is pending; another app's check run that concluded neutral or skipped neither passes nor fails) and at least one concluded success; the pull request is open, not a draft and still on the reviewed commit, the app did not open it, and both the signed event and GitHub, when the approval is decided, give the author's GitHub user ID, the same one; the app has not approved this commit already, and every change request the app has outstanding is one the host recorded for this agent; and the run was an automatic review, or was asked (by a comment, or by requesting the review) or resumed by a person the client acts for (a linked account, `github.people` or `github.askers`) who is known by user ID, is not the author, and authored, committed or co-authored none of the pull request's commits |
| Request changes | The verdict is `request_changes`, or a finding is at or above `review.block_on` (`error` when the agent sets none) |
| Comment | Anything else |

Only a GitHub App client approves: one that authenticates with the App's
private key, names its app ID (`identity.app_id`), and whose `github.login`
is the App's bot account, `<slug>[bot]`, as GitHub names it. The host reads
the App's slug from GitHub (`GET /app`, signed with the App's key) before
the first approval; when it cannot read it, or the login names another
account, no review approves and a warning is logged. A client installed
from the console gets its login from the App's slug. A client that posts
with a token as a person's account never approves, whatever the policy or
its `identity.app_id` say; its clean reviews post as comments.

An approval posts only through the transport's approval hook. The hook
decides again, reading the policy, the repository's settings and the checks
as they are then, and the author and draft state GitHub reports. It refuses
by default: a check that failed meanwhile, or an approval of the same commit
the app already posted, posts the review as a comment. One approval of each
commit is claimed in the store every replica shares, before it posts; a run
or a replica that loses the claim posts a comment. A policy it cannot read
posts nothing, and the delivery is retried. The transport then reads the pull
request again and posts the approval only while its head is still the
reviewed commit. The model has no tool that approves. The app's own checks,
from any run, never count as CI. A rule's run, a run another agent started,
and a run a stranger asked for never approve.

People are told apart by GitHub user ID, never by login, which its owner
may change, and an ID of 0 matches nobody. Only a trigger the GitHub
client's own connector raised, which the platform's ingress stamps with the
client, is trusted to approve, and only its user IDs are believed. Who asks
is the commenter, the person who requested the review, or the person who
resumed a paused automatic review. Before an asked review approves, the host
reads the pull request's commits (fewer than 250, the reviewed commit among
them): every commit's author and committer must be linked to a GitHub
account, since GitHub links them by email, and the asker must be none of
them. A commit GitHub's `web-flow` account committed, a merge or an edit
made on the web, is read by its author alone. Each `Co-authored-by` trailer
must name someone the host can tell: an address the client maps a person
by (`github.people`, and the asker by the subject of the person who linked
their user ID), a GitHub no-reply address with a user ID, or a
login-only no-reply address whose login is a mapped person's current login
(one from before a rename names no one the host can tell). A trailer with
no address, or one nobody is known by, refuses the approval, and so does
one that is, or may be, the asker's: an address several mapped people
share is the asker's when the asker is one of them. A read that fails approves nothing. Commits need not
be signed.

A new review replaces the same agent's earlier ones on the pull request: an
approval of an earlier head is dismissed when the new review does not
approve, and once the new review has posted as a comment or an approval,
the agent's earlier change requests are dismissed. A review that does not
post leaves them in place. A push to the pull request dismisses the app's
approvals of earlier commits at once, whether or not the new commit is
reviewed, unless the push's commit is no longer the pull request's head.

Each native review carries a hidden line naming its agent, written by the
host after everything the model wrote; a line like it inside the review's
text is written so that it names nobody. Only the line at the end of a
review the transport's review sink posted, followed by nothing but the
sink's two markers (or, in a review from before the arrow, the session
footer and the markers), counts. The arrow comes before that line. A review posted through
the `github_create_review` tool is written the same way, in its body and in
each inline comment, and is no agent's. One agent never dismisses another's
review, and a review from before that line is never dismissed. Since every
agent posts as the app and GitHub counts the app's latest review, a review
does not approve while the app has a change request outstanding that the
host did not record for the same agent. The host records which agent wrote
each review the sink posts, by the sink's delivery marker
(`ReviewMarker`), in the store every replica shares, before it posts; a
review posted through the tool has no marker and is no agent's. Only the
app's own reviews are dismissed, through the Humagen SDK's host-only dismissal; no
model tool reaches it. A dismissal that fails is logged and never stops the
new review.
Review recovery uses an app-owned marker and the durable delivery store to
avoid duplicate reviews. Before it posts, the host records in the delivery
store that the review is in the current layout. A review with no record was
posted by the code from before reviews read as prose, and recovery
reproduces it in that table layout, so it is still receipted and its
findings stay mapped. The record also names the session link the review was posted
with, so recovery reproduces it whatever `server.github_links` says by then.
A review from before the arrow is reproduced with its footer.

The host verifies evidence references against recorded tool results and session
reads before rendering a native review, Slack output, or console history. A
continued reviewer can cite an earlier helper turn after reading that session;
sharing a session still requires a current read grant. Evidence added after the
review completed cannot retroactively substantiate it. Unknown references show
as unverified, and denied source content requires an authorized summary.
Publication retries while the completed review is not yet in the journal.

`github.checks: true` already creates an in-progress check on that pinned commit
and edits its summary through completion. It needs Checks write permission.
[Automatic review](#automatic-review) runs show their progress there too.

Thumb reactions on delivered answers are polled in bounded pages, at most one
page per installation every 15 seconds, for answers delivered in the last 30
days. `/feedback up|down [comment]` records feedback on the known session, or on
an inline finding when replying to its comment. Signed review-thread resolution
and reopening record and remove the corresponding finding assessment. Native
event IDs deduplicate retries across replicas. `/stop` uses the existing
installation-scoped stop policy. Subscribe to `pull_request_review_thread` for
resolution feedback and grant the `reaction` capability for polling.

Native actions may target another surface only when the exact repository is in
`github.action_repositories`; neither `read_repositories` nor the
installation's repositories grant writes. All runtime
and installation action policies still apply. Reactions use GitHub's supported
emoji: eyes, rocket, -1 and confused. Slack's stop-hand emoji is not a GitHub
reaction, so GitHub uses `/stop`.

Thumb removals require two identical complete polling snapshots. Partial,
failed or over-limit scans withdraw nothing. The original reaction ID owns its
assessment, so removing an old thumb cannot clear a newer same-rating or console
assessment, and replaying its addition cannot restore a removed rating. Poll
progress and removals survive replica changes through the delivery store. GitHub
pagination is not a transactional snapshot; changing collections delay the
stable-snapshot check. At most 10,000 reactions are tracked per delivered answer.

Delivered native suggestions retain their exact path, line range, replacement
and reviewed SHA. Polling records `suggestion_committed` only when the current
PR head is a single-parent commit directly after that SHA, its diff includes the
target file, and the complete immutable file equals exactly that replacement.
The head is checked again after reading evidence. A reserved system actor links
the verified commit. Commit author and committer metadata cannot create a human
rating or evaluation candidate. This establishes the proposed edit was committed;
it does not claim a person used GitHub's Apply Suggestion button or approved the review.

Non-adjacent history, merges, additional edits in the same file,
omitted patches, unavailable/binary/oversized files and changed heads
remain unverified. A verified commit is historical evidence and is not erased
by a later revert. A moved head, resolved thread or outdated comment alone never
establishes a committed suggestion. See GitHub's [reaction API](https://docs.github.com/en/rest/reactions/reactions#list-reactions-for-a-pull-request-review-comment),
[commit API](https://docs.github.com/en/rest/commits/commits#get-a-commit), and
[review-thread fields](https://docs.github.com/en/graphql/reference/pulls#pullrequestreviewthread).

## Separate fix pull requests

Set `github.fix_pull_requests: true` to offer `github_fix_base` and
`github_create_fix_pr`. This preserves the existing `/fix` behavior. The first
action returns the repository's default branch and immutable SHA so the agent can
read complete files before preparing replacements. The second checks that base
and creates a new generated `humagen/fix-…` branch and a draft PR whose title ends
in `[humagen]`. Its body links the verified source issue or PR; issue links use
`Fixes`. It never updates the default or source branch and rejects changes under
`.github/workflows`.

The requester must have a verified GitHub identity with current repository write
permission. For console or Slack requests, Humagen checks the linked GitHub user
ID against the collaborator permission GitHub returns for its current login.
`github.people` remains a fallback for a requester without a link. An explicit cross-surface
repository write grant is also required. Creating a fix PR asks for human approval
by default. Only explicit allow policies for both `write_files` and
`external_messages` skip that approval; a deny in either category wins.
Installation capability and agent tool grants continue to apply.

Retries recover the same branch, commit and PR using a request marker. A changed
fix branch is never overwritten. Opening the PR does not run tests, change
branch protection, merge, or deploy. Contents write and Pull requests write
permissions are required; workflow write permission is unnecessary.

Fix sessions started with a validated `source_alert` retain that alert in their
canonical session identity. Before creating a fix PR, the host reloads the run,
source alert and both sessions, checks the requester's current access and their
shared current project, and adds the source session and alert links. Links use
the existing `server.public_url`; model arguments cannot supply these fields.
Missing canonical URL omits console backlinks, and so does a console GitHub
posts may not link to (`server.github_links`). The links are opaque, as the
answer's arrow is: `/go/session/<token>` and `/go/alert/<token>`, which needs
`alerts:read` and an alert the person may read. An invalid or revoked pinned
source fails closed. No alert is guessed from other open alerts in a session.

## Open a draft from a coding session

In the GitHub App's setup, list the exact repository under
**Repositories allowed for write actions** and route the coding agent through
that installation. Open **Events, links and actions**, then **Actions**, and
enable the draft pull request action. The GitHub App needs Contents and Pull requests
write permissions. The person approving needs a linked GitHub account with
current write access to the repository.

Select the repository and branch for a private coding session with the Code
package. Ask the agent to edit, test and open a draft PR. Open the JSON manifest
in the conversation to review its commit message and file contents. Approve
the exact artifact, repository, branch and commit. Humagen creates a new branch
and returns the GitHub URL and head SHA. If the destination branch has advanced,
inspect and test at its current commit before approving a new draft.

The action supports up to 20 text additions, replacements or deletions in one
commit, with a total of 500,000 content bytes. The source checkout stays
read-only. Workflow files, binary changes and file mode changes require a
separate delivery path.

### Request a small draft from a Slack DM

Link both Slack and GitHub. Route the workspace coordinator through the GitHub
installation and grant its draft action on the exact repository. Ask in a
one-to-one DM with the embedded Humagen app. The coordinator reads the default
branch and commit after it checks your current repository write permission.
Review the destination, title, description, commit message and exact file edits
before approving. In a workspace with primary sign-in, approve in the signed-in
console. The result returns to the DM. For larger changes or sandbox tests,
open a private coding session.

## Merge from a private session

To enable `github_merge_pull_request`, add it to the GitHub App installation's
explicit action list and name the exact repositories in
`github.action_repositories`. Grant the tool to the session's agent. Keep
required reviews and checks enabled. The installation must have Contents
write permission and must follow the repository's rules.

The requester needs a linked account with current write access. Humagen asks
the requester to confirm the exact PR, destination branch and head commit.
GitHub checks that the expected head still matches at merge. Confirm a
deployment separately with `github_workflow_status` on the returned merge commit.
