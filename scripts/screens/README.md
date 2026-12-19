# Console visual evidence

`make screens` builds a fresh local server and console, preserves development
sign-in and the deterministic local model, and captures the canonical session
interface. No live OAuth connection or model provider is used.

The `Console screens (light)` and `Console screens (dark)` CI jobs each capture
focused states at 390, 480, 768, 1024 and 1280 pixels wide: the ten navigation
entries, Home's strip of recent artifacts (answered in the browser, since nothing
publishes one offline), the Audit page over generated records (changes and break-glass
reads, answered in the browser, since nothing seeds a read), coordinator recommendations
on Home, scoped skill discovery on Home, approval for one reply, the composer with attachments, retained uploads in a reloaded
session, composer and session menus, feedback, all four Details sections, a session's Memory in Details (`session-details-memory`), the session's pane walked from Details through each view the header opens, checking from 1024px that neither the pane nor the conversation moves and the header keeps its view buttons (`session-pane-tabs`), an
actual parked approval, a review v2 answer, a session's handoff asking about its previous
coordinator (`session-handoff`) and one whose send failed (`session-handoff-failed`), and an answer given at the agent's
step limit (`session-step-limit`) a run that failed there (`session-step-limit-failed`), and Usage with that
run as its own series (`usage-step-limit`). `sidebar-sources` dresses the
sidebar, in the browser only, with sessions from Slack, GitHub, a schedule and the
console, two pinned, one selected and one hovered, beside the keyboard-focused
conversation; `sidebar-selection` selects a range in Recents, and `sessions-selection` selects the loaded Sessions table rows. `sidebar-resized` drags the sidebar's edge wider; `session-log-focus` is that
focus alone. A child session, alert and
scratchpad files are created through the real session APIs. `session-shared` is a
session shared in Launch, whose header offers Side Thread; `side-thread-sheet` opens
that sheet over it, and `side-thread` is a side thread opened from it through
`POST /api/sessions/{id}/side`. A server without side threads captures `session-shared` alone. `share-restricted-channel`
opens Share on a private conversation with `#pricing` chosen, a channel restricted to
the reader; a server without restricted channels creates it open. Details assertions
check modal behavior below 1024 and composer reflow beside the desktop pane.
The inline-code session replays the confirmed clipped message and a long path;
every rendered code fragment must stay inside its paragraph's text column.

`notifications-muted` lists two muted suggestion kinds with Turn On, and
`project-action-items` shows Launch's Action items with one the agent proposed;
both are dressed in the browser only, since the fixture dismisses no suggestions
and the local model proposes no next actions. `alerts-triage` checks Not Right in
the open triage, and `home-next-actions` checks the step's ⋯ (RFC 0019 slice 6).

`artifacts-storage` shows storage totals with personal and named project rows.
`sessions-agent-alignment` shows known and legacy agent names in the Sessions table.

The canonical artifact state is `artifacts` at `/files?tab=deliverables`.
Connections is Apps and MCPs with no tabs, so
`connections-mcps` replaces `connections-knowledge` (data sources moved into a corpus). The
`connections` state then shows GitHub, in the browser only, as installed from the page, so one
app's row has its More menu, which must share the Manage button's line at every width. Session
rows must remain native links so modified clicks and opening another tab work.
`settings-accounts`, `settings-accounts-needs-grant` and
`settings-accounts-linked-needs-grant` dress Connected accounts in the browser
only, since nothing links an account offline: GitHub ready to link, then the
GitHub row's warning to a person whose subject may not start runs, before and
after linking.

The session suite builds `fixture-host`, which runs the normal Humagen serve and
development-auth path with the existing in-memory GitHub API. One client grants
only `github_read_context` for the fixture repository. The reviewer reads that
context through the actual runtime before returning v2 with its pinned commit;
seeding refuses a host-rejected review or a missing recorded evidence step.
The fake is confined to this executable and never changes production provenance.

Artifacts are named `console-screens-light` and `console-screens-dark`. Each
contains its theme directory with:

- `index.html`: labeled side-by-side images, including full-height captures.
- `report.json`: screen, path, viewport, image and structural layout problems.
- `metadata.json`: tested source SHA, PR head SHA, expected states and sizes,
  captured count, completion and pass flags.
- `<WIDTH>x<HEIGHT>/<state>.png`, plus optional `.full.png`.
- A `.failure.png` and `.failure.json` when a scripted interaction fails.

Relative `SCREENS_OUT` paths resolve from the repository root, matching the CI
upload location even when `pnpm --filter` runs the script from this package.

Reports update after every state. A partial artifact is diagnostic evidence;
acceptance requires `complete: true`, `passed: true`, the expected count for all
five widths in both themes, and visual inspection of the final tested commit.
The checks measure overflow, text overlap, drawer overlap, targets, gutters and field text size.
They do not replace visual review or live-provider validation.

The runner accepts `SCREENS_VIEWPORTS`, `SCREENS_COLOR_SCHEME`, `SCREENS_OUT` and
`SCREENS_ONLY`. Set `SCREENS_SAFE_AREA=59,34` to simulate phone status and home indicator insets. Filtered captures record their smaller expected set, so they
must not be described as full acceptance. `SCREENS_SUITE=legacy` retains the
historical screen and showcase fixtures; it is not final session-UI evidence.

Offline script validation, without launching a browser:

```sh
pnpm --filter @humagen/screens typecheck
pnpm --filter @humagen/screens test
go test ./scripts/screens/fixture-host
```
