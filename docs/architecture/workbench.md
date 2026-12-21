# The session workbench

The workbench sits beside the session conversation. People can share
conversation context while operating separate computers. The monitor in the session
header opens Computers. Browser, Desktop, Terminal and SSH are connections
on the selected computer. Session Commands runs one-off sandbox commands.
Browser Activity shows recorded connector steps without live controls.

## What exists

| Piece | File | Exports |
| --- | --- | --- |
| Tab registry | `apps/console/src/workbench.ts` | `WORKBENCH_TABS`, `WorkbenchTab`, `WorkbenchTabEntry`, `WorkbenchTabProps`, `WorkbenchSession`, `workbenchTabs`, `activeBench`, `openBench`, `WorkbenchOpen`, `useOpenWorkbench` |
| The pane | `apps/console/src/Workbench.tsx` | `SessionWorkbench` |
| Details, the first tab | `apps/console/src/SessionPanel.tsx` | `DetailsTab`, `useSessionSummary` |
| Tab addresses | `apps/console/src/route.ts` | `WORKBENCH_TAB_IDS`, `WorkbenchTabId`, `MAX_BENCH_REF`, `ConversationView.bench`, `ConversationView.benchRef` |
| What was done by hand, no React | `packages/core/src/human-activity.ts` | `humanActivity`, `createHumanActivityStore`, `HumanActivityStore`, `HumanActivityRecord`, `HumanActivityInput`, `HumanActivitySource`, `foldHumanActivity`, `splitHumanActivity`, `postWithHumanActivity`, `HUMAN_DETAIL_LEFT_OUT`, the `MAX_*` limits |
| The same, on the page | `apps/console/src/humanActivity.tsx` | `useHumanActivity`, `HumanActivityList`, `HumanActivityNote` |
| Words | `packages/components/src/copy.ts` | `workbench`, and one block per tab: `workbenchBrowser`, `workbenchTerminal`, `workbenchChanges`, `computers` |

`SessionWorkbench` is mounted by `ThreadRoom` in `apps/console/src/Room.tsx`
where `SessionDetailsPanel` was. With only Details to show there is no tab
strip and the pane is the Details it always was. The strip is a component of
its own (`BenchStrip`), so that it brings the open tab into view when the
pane draws its tabs after a reload.

## Tabs and their addresses

`WORKBENCH_TAB_IDS` lists the tabs in display order. They are `details`,
`computers`, `changes`, `terminal` and `browser`.

| Address | Opens |
| --- | --- |
| `/messages/{id}?panel=details` | Details |
| `/messages/{id}?panel=details&bench=computers` | the reader's own computers in this session |
| `...&bench=computers&benchRef={computerId}.terminal1` | a terminal on an authorized machine |
| `...&bench=computers&benchRef={computerId}.browser1` | a Chromium window on that machine |
| `...&bench=browser&benchRef={stepId}` | read-only connector history |
| `/messages/{id}?panel=details&bench=terminal` | Session Commands |
| `...&bench=terminal&benchRef=box-2` | that tab with its own selection |
| `...&full=1` | the pane filling the page |

`benchRef` is the tab's own selection: a terminal, a file, a query. It is
one string of at most `MAX_BENCH_REF` (512) characters with no line breaks.
A tab that needs two values packs them into it and unpacks them itself. A
tab that is not built, or an id that does not exist, opens Details.

Files has no tab. A session's files, artifacts, scratchpads and sandboxes
already open in the Workspace pane (`pane.ts`, `?panel=files&tabs=`), which
has its own tabs, split and drafts. Details lists outputs and opens them
there through `openFile`, and its Files row opens the pane's files through
`openWorkspace`, as the header's Files control does (DES-080). A tab that
wants to show a file calls `openFile` with an artifact id, or
`openWorkspace` with a pane tab; it does not draw a second file viewer.

## Adding a tab

A tab's change is one new file and one entry.

1. Write `apps/console/src/Workbench<Name>.tsx` exporting a component that takes
   `WorkbenchTabProps`: `WorkbenchBrowser`, `WorkbenchTerminal`,
   `WorkbenchChanges`, `WorkbenchComputers`.
2. In `workbench.ts`, replace your slot's one line in `entries`. Keep the
   comment line above it. Import `lazyView` from `./lazy.tsx` if no tab has
   yet.

```ts
  // Terminal slot: a terminal in the session's sandbox (WorkbenchTerminal.tsx).
  terminal: {
    view: lazyView(() => import("./WorkbenchTerminal.tsx"), (m) => m.WorkbenchTerminal),
    available: (session) => session.summary?.environment.some((e) => e.kind === "sandbox") ?? false,
    fill: true,
  },
```

3. Put your words in your own block of `copy.ts` (`workbenchTerminal: {}`
   becomes an object). The tab's label and icon are already declared.
4. Add `apps/console/src/workbench-<name>.dom.test.tsx` and list it in
   `apps/console/src/dom.test.ts` next to `workbench.dom.test.tsx`.

`WorkbenchTabEntry`:

| Field | Meaning |
| --- | --- |
| `view` | The component. Read on first use through `lazyView`; the pane draws `SkeletonRows` while it is read and a failure with Retry when it cannot be. |
| `available` | Optional. Whether the session has anything for the tab. A tab that says no is left out of the strip. It is asked on every draw with what the pane already holds, so it must not fetch. `responses` and `summary` are undefined while they are read; return false for unknown. |
| `fill` | Optional. The view lays out its own height and scrolling (a terminal, a browser). Without it the pane pads the view by 20px and scrolls it. |

A tab named by the address is drawn even when `available` says no, since a
link or a card may open it first. It then shows its own empty state: a
title and one action, no paragraph of explanation.

`WorkbenchTabProps`:

| Prop | Meaning |
| --- | --- |
| `thread` | The conversation id. A session's starts with `s_`. |
| `runs` | Every run the page has read, oldest first. |
| `responses`, `summary` | Each answer's activity and the session's summary (`sessionSummary.ts`). Undefined while read. |
| `canPost` | Whether the reader may post here. Acting for them needs it. |
| `origin` | Where the session started, if anywhere. |
| `selection`, `onSelection(ref?)` | The tab's `benchRef`, and the way to set or clear it. |
| `openTab(id, ref?)` | Opens another tab. |
| `openFile(artifactId)` | Opens a saved file in the Workspace pane. |
| `record(input)` | Records something the reader did by hand. See below. |
| `ask(text)` | Puts words in the composer for the reader to send. Absent when they may not post. |
| `expanded` | The pane fills the page. |

Docked, every tab, Details included, has the pane's one width, which the
Workspace pane shares, so switching tabs moves nothing. The conversation takes
three fifths of the room the sidebar leaves, at least 36rem so the session's
header does not fold and, past 40rem, no more until the pane has 44rem; the
pane takes the rest, from 20rem to 44rem (`--session-pane` in `styles.css`).
The header's Expand control fills the page. The pane is not resized by
dragging. Under 1024px it is the Inspector's sheet with the same tabs, 24rem
for Details and 44rem for any other tab; a `fill` tab gets the sheet's full
height.

### A card in the thread opens a tab

```tsx
import { useOpenWorkbench } from "./workbench.ts";

function BrowserCard({ step }: { step: string }) {
  const open = useOpenWorkbench("browser");
  // Undefined outside a session's page, and while the tab is not built.
  if (!open) return <Plain />;
  return <button type="button" onClick={() => open(step)}>...</button>;
}
```

`ThreadRoom` provides `WorkbenchOpen` around the whole page. Shared packages
(`packages/web`, `packages/components`) cannot import it: pass an `onOpen`
prop down from a console file instead.

### Private work and sharing a result

A computer belongs to a person in one session. Each computer has its own
environment. Desktop, browser, terminal and SSH on that computer can see
the same machine state. Sharing a conversation or a tab address grants
nobody else access to it. Use separate machines for separate trust domains.

From Computers in a session with a turn, a poster can start a private side
thread. `Room.tsx` exposes the existing side thread action through
`privateWork.tsx`. The thread receives permitted conversation history.
It has its own computer list and inherits no machine or connection. To
work with an agent, create a computer there and opt into agent access.
The agent also needs the appropriate tool grant and the owner's approval.
Treat a browser signed in on that machine as accessible to the tools
you authorize. The workspace browser provider is unavailable there.

Only the side thread owner can bring a result back. Write a summary in
the empty field and check it for sensitive details before sending. The
server checks access to the source and permission to post in the parent.
It requires explicit text and rejects an unedited private-context answer.
The parent gets a human post naming the agent with the supplied text.
It receives no machine reference, run link, attachment or automatic tool
output. The summary is visible to the parent audience and may inform
subsequent turns. The server does not scan summaries for secrets.

## Coordination

The Details tab shows the workspace coordinator and links to the sessions it
opens for specialists. For untagged work that uses the workspace default, the
coordinator gathers context, chooses specialists and returns one answer.
A specialist called again continues its own conversation. The agent call
keeps its own run and trace under the supervisor's call. Other specialists
do not receive that conversation.

The platform admits one active turn per specialist thread. It preserves
this order across workers through the session store. This keeps the
specialist's prior context available to the next turn.

## What a person did by hand

Session Commands can record commands and output in memory. Each entry starts unchecked.
Open the entry, read its contents and check it to include it in the next
message. Unchecked entries stay local to the console. Remove or clear a
record to discard it. The list shows the newest four entries and can
expand to show earlier ones.

This review controls what goes into the message. The underlying sandbox
command has already happened. The `!` shortcut runs
in the session sandbox and posts the command and output directly in chat.
Private computer connections do not record anything in this list.

```tsx
export function WorkbenchTerminal({ record }: WorkbenchTabProps) {
  const ran = (command: string, exit: number, output: string) =>
    record({
      source: "terminal",
      summary: `Ran ${command}, exit ${exit}`,
      detail: output,
    });
  // ...
}
```

Outside a tab's own component, use the hook with the conversation id:

```tsx
const { record, records, remove, clear } = useHumanActivity(thread);
```

`HumanActivityInput`:

| Field | Meaning |
| --- | --- |
| `source` | `terminal`, `browser`, `files`, `changes` or `other`. |
| `summary` | One line: what was done and how it came out. Line breaks become spaces; at most 200 characters. |
| `detail` | Optional. What the agent should read: output, a diff, an address. At most 600 characters; the rest is cut with an ellipsis, never through the middle of a character, so send the part that matters (the end of a failing command's output). |
| `at` | Optional ISO time. Defaults to now. |
| `key` | Optional. A later record with the same source and key replaces the earlier one, for something done over and over (saving one file). |

Record an outcome, not a keystroke: one record when a command finishes, when
a change is kept or discarded, when a file is saved. Record only what the
person did. What the agent did is already in its trace.

### How it is carried

`SessionPostInput` has no field for it and this change adds none, so it
rides in the message's text, after the person's words:

````text
Why did the test fail?

[Done by hand since my last message: 2]
```
1. Terminal 2026-11-19T14:02Z: Ran pnpm test, exit 1
    FAIL src/route.test.ts
2. Changes 2026-11-19T14:02Z: Discarded the change to route.ts
```
[End of done by hand]
````

The entries sit in a code block because the platform reads a message's text
for tags (`@agent`, `/skill`, `$skill`) and never reads a code block
(`pkg/threads/tags.go`). A record is kept as plain text: escape sequences
and control characters are dropped, since a post refuses them, and a
backtick becomes an apostrophe so nothing closes the block.
`TestWhatWasDoneByHandTagsNobody` pins this on the Go side.

`RoomComposer` posts through `postWithHumanActivity`, and `MessageView`
reads the section back with `splitHumanActivity` and draws it closed under
the person's words ("You did 2 things by hand"). Other surfaces (Slack, an
export) show the text as it is.

### Limits

| Limit | Value | At the limit |
| --- | --- | --- |
| Records per conversation | 50 | The oldest is dropped. It goes with no message, and the list says how many were dropped (`store.dropped`) until it is cleared or a message is posted. |
| Summary | 200 characters | Cut, with an ellipsis. |
| Detail | 600 characters | Cut, with an ellipsis. |
| The section | 4000 characters, or what the person's words leave of the API's 8000 | Write selected records oldest first. Replace a detail that cannot fit with `(detail left out: no room in this message)`. Stop when the next record cannot fit. The list shows counts for omitted records and details before sending. Omitted records stay available for later review. |

The queue captures the selected IDs that fit on submission and which
details are omitted. Dispatch and retry can include only those records
still present. A shorter edit cannot restore an omitted detail. Later
actions and replacements require new review. A failed post keeps the
records available.
A successful post removes the entries sent. The list survives navigation
within the page and is lost on reload.

## Rules for a tab's change

- Touch your one file, your one entry in `workbench.ts`, your block in
  `copy.ts`, your test and its line in `dom.test.ts`. Anything the tab needs
  from the server goes through `api/openapi.yaml`, then `make client`, with
  one permission per route.
- Do not edit `Workbench.tsx`, `humanActivity.tsx`,
  `packages/core/src/human-activity.ts`, `Room.tsx`, `SessionPanel.tsx`,
  `packages/web/src/Inspector.tsx`, `route.ts` or the `workbench` block of
  `copy.ts`. If the contract is missing something, say so in your report
  instead of changing it in a tab's branch.
- Do not post, call an agent or write to the session from `record`. It only
  records.
- No fake data. A tab with no backend for something leaves it out.
- Text a person reads is `text-aui-base` (14px) or larger. Secondary text is
  `text-aui-muted`, which is above 7:1 on the pane in light and dark. Do not
  use `text-aui-xs`, `text-aui-2xs` or `text-aui-sm` in a tab.
- Use the console's own pieces: `Reference`, `ItemCard`, `Pill`,
  `SkeletonRows`, `LoadMore`, `menuRow`, and `openStream` for any event
  stream. Icons come from `@humagen/renderweb`.
