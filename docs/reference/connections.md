# Connection authorization backend

The connection API supports personal MCP OAuth, explicit workspace MCP consent,
Drive and OneDrive source binding, native Slack installation and verified GitHub App
installation. Connecting does not grant tools, agent routing or write access.
Current host ceilings, reviewed tool lists, project visibility and permissions
continue to apply.

Enable encrypted consent in a System document:

```yaml
spec:
  connections:
    encryption_key: {ref: env:HUMAGEN_CONNECTION_KEY}
    redirect_url: https://humagen.example.com/connections/callback
```

The referenced key is a base64-encoded 32-byte value. Keep it outside the state
database and retain it across restarts. Missing configuration leaves OAuth
unavailable. Optional `clients` entries configure registered MCP, Google
Workspace, Drive, OneDrive, BigQuery or Slack applications; optional `github` configures the App ID, slug, OAuth
client and deployment credential references. Provider callbacks must match the
configured redirect URL. `redirect_url` may be left out: it is then
`server.public_url` followed by `/connections/callback`, held to the same
rule: HTTPS, or plain HTTP only on a loopback address.

## Sending from a linked conversation

Under **Settings → Connected accounts**, link your account. Choose
**Allow posting as** to authorize future sends. Linking alone keeps
your messages in Humagen. Disconnecting removes the local grant.
You can also revoke access at the provider.

With permission, **Send** copies your text in the background to the
Slack thread, GitHub issue or pull request in the session header.
Everyone who can read that conversation can read your text. The provider
identifies you as the author. Agent messages keep their existing identity.
Uploads, appended terminal activity and `!` commands stay out of the copy.

Humagen checks membership, outbound access and the client's action grants.
The channel must appear in `action_channels` or the repository in
`action_repositories`. Slack needs a separate user `chat:write` grant.
The identity flow still requests only `openid` and `profile`. Check that
the Slack app allows the additional user permission before rollout.
GitHub uses the app's user authorization and needs comment permission.

Humagen encrypts the posting credential separately from tool connections.
A failed permission check leaves the message in Humagen. Use **Retry delivery**
after fixing access. The retry sends only the saved text and starts no run.
If delivery is uncertain, check the original thread. A restart can interrupt
an in-flight post, including after the provider accepted it but before Humagen
saved the receipt. A pending receipt eventually reads as unconfirmed. Neither
an unconfirmed nor a missing receipt proves the post failed, so Humagen does
not automatically replay it or offer a delivery retry. Resubmitting the same
message key does not start another run.

Reconciliation would need positive evidence of the specific post, bound to
its saved destination, original linked identity and a unique correlation
value recorded before the send. Slack's console metadata and GitHub's
matching app attribution let the connectors ignore their own echoes when the
provider supplies them, but neither alone identifies a particular receipt. The current relay does not retain the
provider's message or comment ID. Text matches and absence from a bounded
history read are not proof of delivery or non-delivery. Until verified
provider correlation is available, leave ambiguous receipts unconfirmed.

## Accounts a person links

A person links their own GitHub account and Slack account in the console,
under Connected accounts in their settings (`/settings/connections`). A link
records who they are on that surface: the surface's own user id beside their
subject, in their workspace. It holds no credential.

In a workspace without primary sign-in, a link decides whom that GitHub or Slack user acts for in the workspace
([GitHub](github.md#whom-a-comment-acts-for),
[Slack](slack.md#who-can-start-a-run)). A client's `github.people` and
`slack.people` maps are read only for a user nobody linked, so they are
optional, and a deployment that still sets one keeps working until people
link ([retiring the map](../guides/upgrading.md#reading-linked-accounts)).

With primary sign-in, a verified Slack link lets the embedded Humagen app
start a private run in the person's Personal project when they DM the app.
The link must still match when a worker starts or resumes the run. A GitHub
identity link does not grant personal run authority under primary sign-in.
That run uses the person's plugins only with a grant on their Personal
project: `workspace.run.personal_accounts: true`
([Personal tool server grants](spec.md#personal-tool-server-grants)).

| Preset | Signs in with | Keeps |
|--------|---------------|-------|
| `github-account` | The GitHub App's user authorization | GitHub's numeric user id, with the login and avatar for display. No token |
| `slack-account` | Sign in with Slack (OpenID Connect, scopes `openid profile`) | Slack's user id and team id, with the name and picture for display. No token |

### The flow

```text
console            Humagen                              GitHub / Slack
Connect  ───────▶  state for this person and browser ─▶ authorize
callback ◀───────  code + state                    ◀─── redirect_url
           ───────▶ exchange the code, read who signed in
                    record (surface, user id) beside the person; keep no token
```

| Step | What holds |
|------|------------|
| Start | `POST /api/v1/connections/{provider}/authorize`, from the person's browser session only: a call with a bearer token, and one an agent or the MCP endpoint dispatched, is refused with 403. The answer is the provider's consent address with a `state` of 32 random bytes and a PKCE challenge (S256); GitHub's also asks for the account choice (`prompt=select_account`), and Slack's carries no prompt, since Slack documents none for it. The browser is given an HttpOnly cookie, one per provider, that the consent is bound to. A person has one pending consent per provider, good for 10 minutes; starting again replaces it |
| Return | The provider redirects to `redirect_url`, which is configuration. The console takes `code` and `state` from the address before anything else runs and puts `/connections` there, then posts them to `POST /api/connections/{provider}/callback`. A person signed out on the callback page signs in and comes back to it with none of its query, and starts again. A tab that began no link posts the state alone to `POST /api/v1/connections/consents/end` (`runs:read`), which ends the account link consent it names, whoever began it, and answers the same whether it ended one; the page says the connection was not authorized |
| Finish | The consent is completed only by the person who started it, in the browser that started it, once, before it expires. A callback for it from anywhere else (another person, another browser, no link cookie, a bearer token or a dispatched call) is refused and ends the consent, and is logged and audited under the provider the consent was for; the state then completes nothing, and the person starts again. The code is exchanged with the application's client id and secret and the PKCE verifier |
| Identity | One read with the new token: `GET /user` on GitHub, `openid.connect.userInfo` on Slack, of at most 1 MiB. The token is not written anywhere, logged or returned. After the read it is revoked, best effort: on GitHub as the app (`DELETE /applications/{client_id}/token`), on Slack with `auth.revoke`. A token that cannot be revoked expires on its own, and the server logs the provider and the answer's status, never the token. A GitHub answer that is not a user, and a Slack team that none of the workspace's enabled Slack clients is in, are refused |
| Record | The surface's user id (and on Slack the team id) beside the person's subject, in the person's workspace |

### Google primary sign-in

Humagen asks Google for the signed `auth_time` claim before opening a provider's authorization page.
Enable **Session age claims** in the primary sign-in app in Google Auth Platform settings.
The connection requires a Google authentication during the current attempt.
Google cannot force a new authentication for an app. If Google reuses your existing session,
sign out of Google in that browser. Return to Plugins, choose Connect and sign in to the same Google account.

### The rules

| Rule | Behavior |
|------|----------|
| Key | GitHub's numeric user id; Slack's user id with its team id. A login or display name is kept for display only |
| One person per surface user | In a workspace, a second person's link to the same user is refused with 409 until the first is disconnected |
| One account per person | Linking another GitHub account replaces the first. A person has one Slack account per Slack team |
| Workspace | A link belongs to the person's workspace, which comes from their sign-in. Another workspace may link the same user to its own person |
| Disconnect | `DELETE /api/v1/connections/{provider}`, by the person, in their browser. An administrator removes one on the GitHub or Slack app's sheet: `DELETE /api/v1/clients/{id}/accounts/{account}` (`clients:write`, audited) |
| Who sees links | The person sees their own in `GET /api/v1/connections/presets` (`account`). `GET /api/v1/clients/{id}/accounts` (`clients:read`) lists up to 200 on a client's surface; a Slack client lists its own team's. `GET /api/v1/clients/{id}/accounts/{account}` (`clients:read`) reads one surface user's link, which is how the Slack app resolves a sender. A client's `account_linking` says whether people may link on its surface now. Another workspace's client is not found |
| Machines | A machine credential links nothing |
| Directory | Linking records the person in the workspace's directory as seen on that surface (`sources`: `github` or `slack`) |

### Reading a link

Every time a surface user asks, the link is read again:

| Order | Read | The user acts for |
|-------|------|-------------------|
| 1 | The link for the surface's user id (on Slack, in the client's team), in the client's workspace | The person who linked, while the checks below hold. A link that fails a check acts for nobody, and the map is not read in its place |
| 2 | The client's people map, for a user nobody linked | The person it names |
| 3 | Neither | Nobody (default deny) |

| Check, at read time | Fails when |
|---------------------|------------|
| The person is in the workspace | The workspace's directory holds no record of the subject the link names. Humagen removes nobody from the directory, so an administrator stops someone who left by removing their link (`DELETE /api/v1/clients/{id}/accounts/{account}`) |
| A Slack client serves the team | No enabled Slack client of the workspace is installed in the link's team, for example after the team's only client is turned off |
| The person may start runs, on GitHub | The workspace's policy does not grant the person's subject `runs:write` (`grant ... to subject "..."`; a GitHub event carries no sign-in, so a role held through a group does not count). A link never gives more trust than the person's own role: it does not let them ask, resume an automatic review or count as a trusted asker for an approval. Connected accounts warns on the GitHub row, before and after linking, when the person's subject alone lacks it (`asking_needs_grant` on the preset): a writer who asks today through the repository's access would stop asking once linked. On Slack, the same role is checked when the run starts |
| The link is readable | The store cannot be read: the user acts for nobody, and the server logs it |

A link that is found and fails a check is not read past: the map is not
read in its place, the user may not ask on GitHub even with write access to
the repository, and no run starts for nobody in their name.

When a link and a map name different people, the link wins. The link is the
person's own claim, proved by signing in to the surface; the map is an
administrator's claim about someone else, and a login in it can be renamed
and taken. The server logs each disagreement with `the link wins`, without
either subject. A link from another workspace is never read.

Turning linking off (removing the surface's OAuth client) stops new links
and stops telling people how to link. Links already made keep acting: a
link is a record of who someone is, proved when it was made, and is read
whether or not people may still make one. To stop a link acting, remove it
(`DELETE /api/v1/clients/{id}/accounts/{account}`), or the person disconnects
it.

Someone who asks without a link is told how to link once in each
conversation, and again after 30 days, when the record of the note is
swept: on GitHub in a reply with no address
([GitHub](github.md#telling-an-asker-how-to-link)), and in Slack in a
message only they see, with the console's address
([Slack](slack.md#who-can-start-and-stop-a-run-on-the-webhook-connector)).

### Turning it on

Linking is off until all of this is set. Each surface is on by itself.

1. A `connections` block with an `encryption_key`
   ([spec](spec.md#service-connection-authorization)). `redirect_url` is
   `server.public_url` followed by `/connections/callback` unless set.
2. The application's OAuth client:

   | Surface | In the application's settings | Given to Humagen as |
   |---------|-------------------------------|---------------------|
   | GitHub | The GitHub App's **Callback URL** is `redirect_url`. Generate a **client secret**. **Expire user authorization tokens** on. No user permission is needed: only `GET /user` is read | `connections.github` (`client_id`, `client_secret`) where the console installs the app, else `HUMAGEN_GITHUB_CLIENT_ID` and `HUMAGEN_GITHUB_CLIENT_SECRET` |
   | Slack | Under OAuth & Permissions, add `redirect_url` to **Redirect URLs**, and the **User Token Scopes** `openid` and `profile`. `humagenctl slack manifest -redirect-url <redirect_url>` writes both into the manifest. Leave PKCE off: Humagen sends its client secret | `connections.clients.slack` (`client_id`, `client_secret`) where the console installs the app, else `HUMAGEN_SLACK_OAUTH_CLIENT_ID` and `HUMAGEN_SLACK_OAUTH_CLIENT_SECRET` |

3. For Slack, an enabled Slack client of the workspace whose team is the one
   people sign in from.

The client id and secret are the app's own: on the app's page at
<https://api.slack.com/apps>, **Basic Information** > **App Credentials** >
**Client ID** and **Client Secret**. Humagen sends a PKCE challenge and its
client secret, as a confidential client. Slack's
[`openid.connect.token`](https://docs.slack.dev/reference/methods/openid.connect.token)
takes the verifier whenever the authorize request sent a challenge, so the
app's PKCE setting stays off. Turning that setting on marks the app a public
client, cannot be undone without Slack support, and makes every refresh token
expire in 30 days ([Slack](https://docs.slack.dev/authentication/using-pkce)).

A surface with no client is not offered: its row is not shown. A client id
from the environment with no secret, or a secret that cannot be read, stops
the server at start. A client secret with no client id, a variable the
spec's own app replaces, and any of them with no `connections` block are not
read, and the server says so once at start.

Tested with stand-ins for GitHub and Slack. A real GitHub or Slack consent
has not been exercised.

## Tool servers a person connects

Each of these is a vendor's own MCP server. A person connects it in Settings,
Connections, signs in with the vendor, reviews the tools it offers and
approves the list. An agent then uses them when it is granted `person_tools`
and the workspace's `tool_servers` ceiling allows the server's host. The
entry agent holds the grant, so a person reaches their plugins by asking it.
Plugins work only where the person alone reads the conversation: their own
private conversation in the console, or a direct message with the Slack app.
An agent another agent called acts for nobody and never uses them.

With primary sign-in, each account also needs a grant on the run's project.
A shared project lists the account's ID in `run.ceilings.credentials`. A
person's own Personal project, where their console conversations and Slack
DMs are filed, gets one from the workspace:

```yaml
spec:
  workspace:
    run:
      ceilings: {tool_servers: [gmailmcp.googleapis.com, calendarmcp.googleapis.com]}
      personal_accounts: true
```

With it, a run the owner starts in their Personal project uses every account
they connected, and only theirs. So does a schedule they wrote there, such as
a weekday morning brief, when its clock fires it: each run is a private
session only they read. A shared project, a run acting for someone else, and
a conversation someone else reads still get none
([Personal tool server grants](spec.md#personal-tool-server-grants)).

A person keeps at most 16 servers. Their approved lists, input schemas
included, are at most 512 KiB together. One Google Workspace server's list
is about 48 KiB. A run pins the lists without the input schemas: each tool's
name, description, class and schema hash, at most 192 KiB together. When the
run connects, it takes the schemas from the person's own copy, and only if
that copy still matches what was pinned.

| Preset | Server | Sign-in |
|--------|--------|---------|
| `notion` | `https://mcp.notion.com/mcp` | The server registers Humagen itself |
| `linear` | `https://mcp.linear.app/mcp` | The server registers Humagen itself |
| `granola` | `https://mcp.granola.ai/mcp` | The server registers Humagen itself |
| `atlassian` | `https://mcp.atlassian.com/v2/mcp`: Jira, Confluence, Jira Service Management and the Teamwork Graph | The server registers Humagen itself. An Atlassian administrator may have to allow the deployment's domain in the Rovo MCP server settings |
| `gmail`, `google-calendar`, `google-drive`, `google-docs`, `google-sheets`, `google-slides` | `https://<product>mcp.googleapis.com/mcp/v1`, Google's Workspace servers, in Developer Preview | One Google application of the deployment's, below |
| `google-cloud-run` | `https://run.googleapis.com/mcp`, service inventory and deployment status | The same Google OAuth client, with `run.readonly` |
| `slack-mcp` | `https://mcp.slack.com/mcp`, public channel search, reading and approved posting | An internal or Marketplace Slack app with MCP access |

Google registers no client for a caller, so the Google presets share one
OAuth client you create in a Google Cloud project, of type Web application,
with `redirect_url` as its authorized redirect URI and the Gmail, Calendar,
Drive, Docs, Sheets and Slides MCP APIs enabled:

```yaml
spec:
  connections:
    encryption_key: {ref: env:HUMAGEN_CONNECTION_KEY}
    redirect_url: https://humagen.example.com/connections/callback
    clients:
      google:
        client_id: 1234567890-abc.apps.googleusercontent.com
        client_secret: {ref: env:HUMAGEN_GOOGLE_CLIENT_SECRET}
```

Its issuer and scopes are fixed. Each person consents per product, to that
product's own scope: `gmail.modify`; `calendar.events` and
`calendar.readonly`; `drive`; and for Docs, Sheets and Slides the editor's
scope with `drive.readonly`. Without the `google` client the presets are
listed as unavailable and say so. This `google` client is separate from
`drive` and `bigquery`, which read a knowledge source and a catalog and take
clients of their own.

Enable the Cloud Run MCP service in the Google Cloud project before connecting.
For Slack tools, set `connections.clients.slack-mcp.client_id` and
`client_secret` to a Slack app's OAuth client. It can be the app and client
that link Slack accounts: the connection is its own OAuth flow, at
`https://slack.com/oauth/v2_user/authorize`, with the user scopes
`search:read.public`, `channels:history`, `channels:read` and `chat:write`.
Slack's MCP server serves only internal and Marketplace apps, and only when
**Slack Model Context Protocol (MCP) Server** is on under **Agents** in the
app's settings ([Slack MCP server](https://docs.slack.dev/ai/slack-mcp-server/)).
`humagenctl slack manifest -redirect-url <redirect_url> -slack-mcp` writes
the Connections callback, those user scopes and that switch
(`settings.is_mcp_enabled`) into the manifest. A push without `-slack-mcp`
turns the switch off. Add `mcp.slack.com` to the workspace's `tool_servers`
ceiling. Members consent and review the tools in Settings > Plugins. The
agent's personal tool grant still applies.

The `list_connections` session tool distinguishes consent from tool review.
In your private console conversation, pass a preset ID such as
`{"provider":"slack-mcp"}` to see the saved tool names and read or write
classes for that preset. An unknown ID returns an empty list. If
`truncated` is true, check the full review in Settings > Plugins.
The list omits descriptions and schemas. A review alone grants no access.
Use one of the reviewed tools to verify an actual connection.

The presets were checked against each server's published metadata. Signing
in to a real Atlassian or Google account through them has not been exercised.

`GET /api/v1/connections/presets` reports availability and the current person's
consent. Authorize and callback routes bind one-use state to tenant, person and
provider. Custom MCP registration also binds the issuer and exact resource.
Workspace callbacks require the initiating administrator. Credentials and state
are encrypted; credentials are never returned. Native installs create disabled
clients with empty grants, and their deployment credential references are hidden
from client responses.

`GET /api/v1/connections/{provider}` shows only readable mappings and reported
scopes. Unknown scopes remain unknown. The check routes perform bounded read-only
probes and retain a timestamped, sanitized result tied to the checked consent or
client revision. A successful probe does not establish webhook delivery or
future access. Disconnect removes local consent; provider-side revocation is a
separate action.

Drive and OneDrive authorization must be explicitly bound to the source before use. The
binding covers its provider, origin and project. Source reconfiguration or
renewed consent requires a new binding. Personal tools refresh credentials at
use and recheck the approved resource and tool list.

Offline provider and HTTP contract tests cover consent isolation, replay,
unsafe discovery, managed installation, health, reference redaction and API
shapes. Live provider registration and consent are not part of that evidence.

Native Slack API calls also recognize confirmed authentication errors inside
HTTP 200 responses. A rejection is tied to both the token sent and its consent
revision; a delayed response cannot reject renewed consent or a refreshed token.
GitHub App token-mint HTTP 401 failures use a private, verified installation
receipt to find the current consenting person. Reconnecting replaces that
receipt, and disabling installations invalidates it and pending callbacks.
Legacy installations without this receipt do not guess a recipient from the
client creator. Network errors, HTTP 5xx and ordinary HTTP 403 permission refusals
do not create reconnect alerts. These boundaries are tested with fake providers;
live provider behavior has not been exercised.

Provider error references: [Slack authentication errors](https://docs.slack.dev/reference/methods/auth.test/)
and [GitHub installation access tokens](https://docs.github.com/en/rest/apps/apps#create-an-installation-access-token-for-an-app).
