import assert from "node:assert/strict";
import { afterEach, test } from "node:test";
import { defaultCopy } from "@humagen/components";
import { humanActivity, splitHumanActivity, type Turn } from "@humagen/core";
import { GitHubIcon, SlackIcon, WebSurface } from "@humagen/renderweb";
import { AgentMessage, StoppableMark } from "@humagen/web";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { type ComponentProps, useState } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import {
  api,
  type Revision,
  runStateTypes,
  subscribe,
  type ThreadPage,
  type ThreadTurn,
} from "./api.ts";
import { liveEventSource, stubEventSource, stubFetch, stubOnView } from "./dom.ts";
import { PlusMenu, SelectionChips } from "./Plus.tsx";
import { globex, tree } from "./projects.fixtures.ts";
import { ChannelPage, ChannelsTab, postedLine, ThreadRoom } from "./Room.tsx";
import { useRunStop } from "./RunStop.tsx";
import type { ConversationView } from "./route.ts";
import { HEADER_FOLD_PX } from "./SessionViews.tsx";
import { ShareDialog } from "./Share.tsx";
import { useThreadSelection } from "./selection.ts";

/** The session's menu: its title, a button in the header's heading. */
function sessionMenu(): HTMLElement {
  const el = document.querySelector<HTMLElement>('h1 button[aria-haspopup="menu"]');
  if (!el) throw new Error("no session menu in the header");
  return el;
}
const findSessionMenu = () => waitFor(sessionMenu);

const words = defaultCopy.threads;
const at = "2026-10-01T09:00:00Z";
const helper = {
  spec: {
    name: "helper",
    description: "Renewals and billing",
    model: "offline",
    provider: "offline",
    system_prompt: "Help.",
  },
  rev: 1,
} as unknown as Revision;

// Declared before the first test: node:test may start a test as soon as it is registered.
let net: ReturnType<typeof stubFetch> | undefined;

test("a channel's Plus picker offers explicit Company-home agents and excludes unavailable scoped homes", async () => {
  net = stubFetch({
    "GET /api/v1/projects/Globex/channels": () => ({
      channels: [
        { project: "Globex", name: "renewals", version: 1, created_at: at, updated_at: at },
      ],
    }),
    "GET /api/v1/sessions?view=thread": () => ({ threads: [], next: null }),
    "GET /api/v1/projects/Globex/agents": () => ({
      version: 1,
      available: { all: true, names: [] },
      homes: [],
      default_resolved: null,
    }),
  });
  const scoped = { ...helper, spec: { ...helper.spec, name: "scoped" } };
  render(
    <ChannelPage
      project="Globex"
      channel="renewals"
      tick={0}
      agents={[helper, scoped]}
      homes={{ helper: "~", scoped: "Vault" }}
      projects={tree}
      root={null}
      workspaceName="Acme"
      canRun
      onOpenProject={() => {}}
      onOpenProjects={() => {}}
      onOpenThread={() => {}}
    />,
  );
  await waitFor(() =>
    assert.ok(net?.seen.some((request) => request.path === "/api/v1/projects/Globex/agents")),
  );
  fireEvent.click(await screen.findByRole("button", { name: defaultCopy.chat.plus }));
  const menu = await screen.findByRole("dialog", { name: defaultCopy.chat.menu });
  fireEvent.click(within(menu).getByRole("button", { name: /^Agents\b/ }));
  const option = await within(menu).findByRole("checkbox", { name: /^helper/ });
  fireEvent.click(option);
  await waitFor(() => assert.equal(option.getAttribute("aria-checked"), "true"));
  assert.equal(within(menu).queryByRole("checkbox", { name: /^scoped/ }), null);
});

const page: ThreadPage = {
  thread: {
    id: "th-0123456789abcdef",
    project: "Globex",
    channel: "renewals",
    visibility: "shared",
    participants: [
      { kind: "person", name: "ana", owner: true, at },
      { kind: "agent", name: "helper", at },
    ],
    version: 1,
    created_by: "ana",
    created_at: at,
    updated_at: at,
  },
  turns: [
    {
      kind: "message",
      message: {
        id: "m-1",
        thread: "th-0123456789abcdef",
        by: "ana",
        name: "Ana",
        text: "@helper when does Globex renew?",
        mentions: [{ kind: "agent", name: "helper", run: "r1" }],
        via: "console",
        at,
      },
    },
    {
      kind: "run",
      run: {
        id: "r1",
        agent: "helper",
        status: "completed",
        answer: "It renews on May 3.",
        text: "@helper when does Globex renew?",
        message: "m-1",
        prev: "m-1",
        thread: "th-0123456789abcdef",
        created_at: at,
        updated_at: at,
      } as never,
    },
  ],
  next: null,
  answers: { agent: "helper", from: "channel" },
};

// Hooks at the top level run after every DOM file's tests, so this one
// restores only a fetch it stubbed.
test("workbench activity is private by default and only reviewed items go with a message", async () => {
  const id = "th-0123456789abcdef";
  humanActivity.clear(id);
  humanActivity.add(id, {
    source: "terminal",
    summary: "Ran pnpm test, exit 1",
    detail: "FAIL src/a.test.ts @helper",
  });
  humanActivity.add(id, { source: "changes", summary: "Discarded the change to route.ts" });
  let refuse = true;
  room({
    [`POST /api/v1/sessions/${id}/messages?view=thread`]: (body) => {
      if (refuse)
        return new Response(JSON.stringify({ error: "The server is busy." }), { status: 503 });
      return {
        thread: page.thread,
        message: {
          id: "m-9",
          thread: id,
          by: "ana",
          name: "Ana",
          text: (body as { text: string }).text,
          mentions: [],
          via: "console",
          at,
        },
        runs: [],
        notified: [],
        refused: [],
        rule: "default",
      };
    },
  });
  const by = defaultCopy.workbench.byHand;
  const box = (await screen.findByPlaceholderText(words.message)) as HTMLTextAreaElement;
  // Nothing was sent when it was recorded: it waits above the composer.
  assert.equal(screen.getByTestId("human-activity").getAttribute("aria-label"), by.pending(2));
  assert.equal(net?.seen.filter((s) => s.method === "POST").length, 0);

  // An ordinary message never attaches an item without review.
  fireEvent.change(box, { target: { value: "Why did it fail?" } });
  fireEvent.keyDown(box, { key: "Enter" });
  await waitFor(() => assert.equal(net?.seen.filter((s) => s.method === "POST").length, 1));
  await waitFor(() => assert.equal(humanActivity.list(id).length, 2));
  assert.ok(screen.getByTestId("human-activity"));
  assert.equal(
    (net?.seen.find((s) => s.method === "POST")?.body as { text: string }).text,
    "Why did it fail?",
  );

  refuse = false;
  humanActivity.remove(id, humanActivity.list(id)[1]?.id as string);
  cleanup();
  net?.restore();
  room({
    [`POST /api/v1/sessions/${id}/messages?view=thread`]: (body) => ({
      thread: page.thread,
      message: {
        id: "m-9",
        thread: id,
        by: "ana",
        name: "Ana",
        text: (body as { text: string }).text,
        mentions: [],
        via: "console",
        at,
      },
      runs: [],
      notified: [],
      refused: [],
      rule: "default",
    }),
  });
  const again = (await screen.findByPlaceholderText(words.message)) as HTMLTextAreaElement;
  const list = screen.getByTestId("human-activity");
  const disclosure = list.querySelector("details") as HTMLDetailsElement;
  disclosure.open = true;
  const check = screen.getByRole("checkbox", { name: by.select("Ran pnpm test, exit 1") });
  fireEvent.click(check);
  assert.ok((check as HTMLInputElement).checked);
  fireEvent.change(again, { target: { value: "Why did it fail?" } });
  fireEvent.keyDown(again, { key: "Enter" });
  await waitFor(() => assert.ok(net?.seen.some((s) => s.method === "POST")));
  const sent = net?.seen.find((s) => s.method === "POST")?.body as { text: string };
  // One message: the person's words, then what they did, in a block no tag is read from.
  const read = splitHumanActivity(sent.text);
  assert.equal(read.text, "Why did it fail?");
  assert.deepEqual(
    read.activity?.entries.map((e) => [e.source, e.summary, e.detail]),
    [["terminal", "Ran pnpm test, exit 1", "FAIL src/a.test.ts @helper"]],
  );
  // The list is cleared, and the posted message shows its words with the rest closed under them.
  await waitFor(() => assert.equal(screen.queryByTestId("human-activity"), null));
  assert.deepEqual(humanActivity.list(id), []);
  assert.ok(await screen.findByText("Why did it fail?"));
  const note = (await screen.findByTestId("human-activity-note")) as HTMLDetailsElement;
  assert.equal(note.open, false);
  assert.equal(note.querySelector("summary")?.textContent, by.did(1, true));
});

afterEach(() => {
  cleanup();
  net?.restore();
  net = undefined;
  view?.restore();
  view = undefined;
});

// What says an answer is on view, for a test that reads what an answer reads only then.
let view: ReturnType<typeof stubOnView> | undefined;

function room(
  routes: Record<string, (body: unknown) => unknown> = {},
  initial: ThreadPage = page,
  props: Partial<ComponentProps<typeof ThreadRoom>> = {},
) {
  net = stubFetch({
    "GET /api/v1/sessions/th-0123456789abcdef?view=thread": () => initial,
    "GET /api/v1/projects/Globex/agents": () => ({
      version: 1,
      available: { all: true, names: [] },
      homes: [],
      default_resolved: null,
    }),
    "GET /api/v1/people": () => ({
      people: [
        { subject: "00u-dana", name: "Dana Scully", handle: "dana", roles: [], picture: null },
      ],
      next: null,
    }),
    "GET /api/v1/runs/r1/events": () => ({ events: [] }),
    ...routes,
  });
  const opened: string[] = [];
  render(
    <ThreadRoom
      id="th-0123456789abcdef"
      me="ana"
      initial={initial}
      tick={0}
      agents={[helper]}
      projects={tree}
      root={null}
      workspaceName="Acme"
      canRun
      onOpenChannel={(p, c) => opened.push(`${p}/${c}`)}
      onChanged={() => {}}
      {...props}
    />,
  );
  return { opened };
}

test("a legacy browser bookmark opens only the owner's computer list", async () => {
  const path = `/api/v1/sessions/${page.thread.id}/computers`;
  room(
    { [`GET ${path}`]: () => ({ computers: [], classes: [] }) },
    { ...page, thread: { ...page.thread, session: { agent: "helper", parent: "" } } },
    { view: { panel: "details", bench: "browser" }, onView: () => {} },
  );
  await screen.findByText(defaultCopy.computers.empty);
  assert.ok(net?.seen.some((r) => r.path === path));
  assert.equal(
    net?.seen.some((r) => r.path.endsWith("/browser") || r.path.includes("/connect?")),
    false,
  );
});

/** Draws the window this wide and, given a width, the session header that wide inside its padding. */
function sized(width: number, header?: number) {
  Object.defineProperty(globalThis.window, "innerWidth", {
    value: width,
    configurable: true,
    writable: true,
  });
  const real = Object.getOwnPropertyDescriptor(HTMLElement.prototype, "clientWidth");
  Object.defineProperty(HTMLElement.prototype, "clientWidth", {
    configurable: true,
    get(this: HTMLElement) {
      return header !== undefined && this.classList.contains("humagen-conversation-header")
        ? header
        : real?.get?.call(this);
    },
  });
  return () => {
    if (real) Object.defineProperty(HTMLElement.prototype, "clientWidth", real);
    Object.defineProperty(globalThis.window, "innerWidth", {
      value: 1024,
      configurable: true,
      writable: true,
    });
  };
}

test("More Views holds the Workspace's Artifacts as the room opens them: folded, wide, and in the session's menu on a phone", async () => {
  const panel = defaultCopy.sessionPanel;
  const workspace = (tabs: string[], active: string): ConversationView => ({
    panel: "workspace",
    tabs,
    active,
  });
  const onArtifacts = workspace(["files", "artifacts"], "artifacts");
  const shown: ConversationView[] = [];
  const routes = { "GET /api/v1/marks": () => ({ archived: [], read: {}, tips: [] }) };
  const views = () => screen.getByRole("group", { name: panel.views });
  // 1024 wide with the sidebar open beside the pane: the header is narrower than it folds at.
  let restore = sized(1024, HEADER_FOLD_PX - 40);
  try {
    for (const [view, held] of [
      [onArtifacts, "artifacts"],
      // One artifact opened from the list is still the Artifacts.
      [workspace(["artifact:a1"], "artifact:a1"), "artifacts"],
      // Any other tab of the Workspace is its Files.
      [workspace(["artifacts", "files"], "files"), "files"],
      [workspace(["scratchpads"], "scratchpads"), "files"],
    ] as const) {
      room(routes, page, { view, onView: (next) => shown.push(next) });
      await waitFor(() => assert.equal(views().getAttribute("data-session-switcher"), "folded"));
      const more = within(views()).getByRole("button", {
        name: `${panel.more}: ${panel.view[held]}`,
      });
      fireEvent.click(more);
      const menu = await screen.findByRole("menu", { name: panel.more });
      const marked = within(menu)
        .getAllByRole("menuitem")
        .filter((row) => row.getAttribute("aria-current") === "true")
        .map((row) => row.getAttribute("data-session-view"));
      assert.deepEqual(marked, [held], String(view.active));
      cleanup();
      net?.restore();
    }
    restore();
    // Wide, Files has a control of its own: not pressed on the Artifacts, which More Views
    // holds, and pressing it turns the Workspace to its files.
    restore = sized(1024);
    room(routes, page, { view: onArtifacts, onView: (next) => shown.push(next) });
    await waitFor(() => assert.equal(views().getAttribute("data-session-switcher"), "wide"));
    const files = within(views()).getByRole("button", { name: panel.view.files });
    assert.equal(files.getAttribute("aria-pressed"), "false");
    assert.ok(
      within(views()).getByRole("button", { name: `${panel.more}: ${panel.view.artifacts}` }),
    );
    shown.length = 0;
    fireEvent.click(files);
    assert.equal(shown.at(-1)?.panel, "workspace");
    assert.equal(shown.at(-1)?.active, "files");
    cleanup();
    net?.restore();
    restore();
    // On a phone the views are rows of the session's menu, and the Artifacts' row is marked.
    restore = sized(390);
    room(routes, page, { view: onArtifacts, onView: (next) => shown.push(next) });
    fireEvent.click(await screen.findByRole("button", { name: panel.actions.label }));
    const menu = await screen.findByRole("menu", { name: panel.actions.label });
    const artifacts = within(menu).getByRole("menuitem", { name: panel.view.artifacts });
    assert.equal(artifacts.getAttribute("aria-current"), "true");
    assert.equal(
      within(menu).getByRole("menuitem", { name: panel.view.files }).getAttribute("aria-current"),
      null,
    );
  } finally {
    restore();
  }
});

test("a shared thread shows people by name and agents by theirs and where it is shared, with no line saying who answers and no Share", async () => {
  const { opened } = room();
  // The reader's own message is on the right, without their name.
  const own = await screen.findByRole("article", { name: "Message from Ana" });
  assert.equal(own.getAttribute("data-side"), "mine");
  // The thread is untitled, so its first message is its title as well.
  // The message once in the thread; the title is derived from it, without the tag.
  assert.equal(screen.getAllByText("@helper when does Globex renew?").length, 1);
  assert.ok(screen.getByRole("heading", { name: "When does Globex renew?" }));
  assert.ok(screen.getByText("It renews on May 3."));
  const where = screen.getByRole("button", {
    name: words.sharedIn(globex.title ?? "Globex", "renewals"),
  });
  // Nobody answers untagged messages in the console, so nothing says who does.
  assert.ok(!screen.queryByText(words.answers("helper")));
  assert.ok(!screen.queryByText(words.nobody));
  // A shared conversation is shared already.
  assert.ok(!screen.queryByRole("button", { name: words.share }));
  fireEvent.click(where);
  assert.deepEqual(opened, ["Globex/renewals"]);
});

test("a conversation's floating composer keeps usage in the footer and approval in the plus menu", async () => {
  room({
    "GET /api/v1/sessions/th-0123456789abcdef/usage": () => ({
      runs: 0,
      usage: {},
      agents: [],
      working: 0,
      truncated: false,
    }),
    "GET /api/v1/usage": () => ({ scopes: [] }),
  });
  await screen.findByRole("article", { name: "Message from Ana" });
  const footer = screen.getByRole("group", { name: defaultCopy.dock.footer });
  assert.ok(
    footer.closest('[data-layer="composer-dock"]'),
    "the footer rides in the floating dock",
  );
  const left = footer.querySelector<HTMLElement>('[data-layer="composer-footer-start"]');
  assert.ok(left);
  assert.equal(screen.queryByRole("button", { name: /^Approvals Manual/ }), null);
  fireEvent.click(screen.getByRole("button", { name: defaultCopy.chat.plus }));
  fireEvent.click(await screen.findByRole("button", { name: /^Approvals Manual/ }));
  assert.equal(
    screen.getByRole("menuitemradio", { name: /^Manual/ }).getAttribute("aria-checked"),
    "true",
  );
  const ring = within(footer).getByRole("button", { name: /Open usage$/ });
  assert.ok(!left.contains(ring), "the ring is on the right");
});

test("reopening the plus menu keeps pending and saved approval modes", async () => {
  const requested: string[] = [];
  let releaseAuto = () => {};
  const autoReply = new Promise<void>((resolve) => {
    releaseAuto = resolve;
  });
  room({
    "PUT /api/v1/sessions/th-0123456789abcdef/approval": async (body) => {
      const mode = (body as { mode: string }).mode;
      requested.push(mode);
      if (mode === "auto") await autoReply;
      return {
        ...page.thread,
        approval: mode === "auto" ? { mode: "auto", by: "ana", at } : undefined,
      };
    },
  });
  const plus = screen.getByRole("button", { name: defaultCopy.chat.plus });
  const openApproval = async () => {
    fireEvent.click(plus);
    fireEvent.click(await screen.findByRole("button", { name: /^Approvals (Manual|Auto)/ }));
    return screen.findByRole("menuitemradio", { name: /^Auto/ });
  };

  let auto = await openApproval();
  fireEvent.click(auto);
  await waitFor(() => assert.deepEqual(requested, ["auto"]));
  fireEvent.click(screen.getByRole("button", { name: "Done" }));
  assert.equal(
    document.activeElement,
    within(screen.getByRole("form", { name: "Message" })).getByRole("textbox"),
  );
  auto = await openApproval();
  assert.equal(auto.getAttribute("aria-checked"), "true");
  assert.equal(auto.getAttribute("aria-disabled"), "true");
  fireEvent.click(auto);
  assert.deepEqual(requested, ["auto"]);
  releaseAuto();
  await waitFor(() => assert.equal(auto.getAttribute("aria-disabled"), null));
  fireEvent.click(screen.getByRole("menuitemradio", { name: /^Manual/ }));
  await waitFor(() => assert.equal(auto.getAttribute("aria-checked"), "false"));
  assert.deepEqual(requested, ["auto", "ask"]);
});

test("Talk Live radios toggle the composer control without changing workspace voice", async () => {
  room({ "GET /api/v1/voice": () => ({ live: true, max_bytes: 16000 }) });
  const label = defaultCopy.liveVoice.open;
  await screen.findByRole("button", { name: label });
  fireEvent.click(screen.getByRole("button", { name: defaultCopy.chat.plus }));
  const options = within(await screen.findByRole("radiogroup", { name: label }));
  const on = options.getByRole<HTMLInputElement>("radio", { name: "On" });
  const off = options.getByRole<HTMLInputElement>("radio", { name: "Off" });
  assert.equal(on.checked, true);
  fireEvent.click(off);
  assert.equal(off.checked, true);
  assert.equal(screen.queryByRole("button", { name: label }), null);
  fireEvent.click(on);
  assert.ok(screen.getByRole("button", { name: label }));
  assert.ok(!net?.seen.some((request) => request.method === "PUT"));
});

test("the reader's messages sit on the right, everyone else's on the left under one name per run", async () => {
  const message = (id: string, by: string, name: string, text: string): ThreadTurn => ({
    kind: "message",
    message: { id, thread: page.thread.id, by, name, text, mentions: [], via: "console", at },
  });
  room(
    {},
    {
      ...page,
      turns: [
        message("m-1", "ana", "Ana", "Mine first"),
        message("m-2", "ana", "Ana", "Mine again"),
        message("m-3", "dana", "Dana Scully", "Theirs first"),
        message("m-4", "dana", "Dana Scully", "Theirs again"),
      ],
    },
  );
  const all = await screen.findAllByRole("article", { name: /^Message from/ });
  assert.deepEqual(
    all.map((a) => a.getAttribute("data-side")),
    ["mine", "mine", "theirs", "theirs"],
  );
  // The reader's own carry no name; another person's name shows once for the run.
  assert.equal(within(all[0] as HTMLElement).queryByText("Ana"), null);
  assert.equal(screen.getAllByText("Dana Scully").length, 1);
  assert.ok(within(all[2] as HTMLElement).getByText("Dana Scully"));
  // Both sides keep their actions.
  for (const a of all)
    assert.ok(within(a).getByRole("button", { name: defaultCopy.conversation.copyMessage }));
});

test("a message posted while an agent worked says quietly what it did to that work", async () => {
  const run = "r0123456789abcdef0123456789abcdef";
  const message = (
    id: string,
    text: string,
    followup?: NonNullable<ThreadTurn["message"]>["followup"],
  ): ThreadTurn => ({
    kind: "message",
    message: {
      id,
      thread: page.thread.id,
      by: "dana",
      name: "Dana Scully",
      text,
      mentions: [],
      via: "console",
      at,
      ...(followup ? { followup } : {}),
    },
  });
  room(
    {},
    {
      ...page,
      turns: [
        message("m-1", "Waiting", { outcome: "queue", reason: "Adds a detail.", waiting: [run] }),
        message("m-2", "Ran already", {
          outcome: "queue",
          reason: "Adds a detail.",
          waiting: [run],
          handled: true,
        }),
        message("m-3", "Instead", { outcome: "replace", reason: "A new task.", waiting: [run] }),
        message("m-4", "stop: wrong repository", {
          outcome: "stop",
          reason: "wrong repository",
          waiting: [run],
          handled: true,
        }),
        message("m-5", "stop", { outcome: "stop", reason: "", waiting: [run], handled: true }),
        message("m-6", "Plain"),
      ],
    },
  );
  const all = await screen.findAllByRole("article", { name: /^Message from/ });
  const notes = all.map((a) => a.querySelector("[data-followup]")?.textContent ?? "");
  assert.deepEqual(notes, [
    words.followup.queued,
    "",
    words.followup.replaced,
    words.followup.stopped("wrong repository"),
    words.followup.stopped(""),
    "",
  ]);
  assert.equal(words.followup.stopped("wrong repository"), "Stopped: wrong repository");
});

test("message dates reveal the exact local date, time and timezone on hover, focus and tap", async () => {
  room();
  const message = await screen.findByRole("article", { name: "Message from Ana" });
  const exact = new Date(at).toLocaleString(undefined, { dateStyle: "full", timeStyle: "long" });
  const trigger = within(message).getByRole("button", { name: `Posted ${exact}` });
  assert.equal(trigger.querySelector("time")?.getAttribute("datetime"), at);
  assert.ok(!within(message).queryByRole("tooltip"));

  fireEvent.mouseEnter(trigger.parentElement!);
  assert.equal(within(message).getByRole("tooltip").textContent, exact);
  fireEvent.mouseLeave(trigger.parentElement!);
  assert.ok(!within(message).queryByRole("tooltip"));

  fireEvent.focus(trigger);
  const tooltip = within(message).getByRole("tooltip");
  assert.equal(trigger.getAttribute("aria-describedby"), tooltip.id);
  fireEvent.keyDown(trigger, { key: "Escape" });
  assert.ok(!within(message).queryByRole("tooltip"));

  fireEvent.click(trigger);
  assert.equal(within(message).getByRole("tooltip").textContent, exact);
  fireEvent.blur(trigger);
  assert.ok(!within(message).queryByRole("tooltip"));
});

test("message date details stay visible while focused after the pointer leaves and Escape keeps them dismissed", async () => {
  room();
  const message = await screen.findByRole("article", { name: "Message from Ana" });
  const exact = new Date(at).toLocaleString(undefined, { dateStyle: "full", timeStyle: "long" });
  const trigger = within(message).getByRole("button", { name: `Posted ${exact}` });

  fireEvent.mouseEnter(trigger.parentElement!);
  fireEvent.focus(trigger);
  fireEvent.mouseLeave(trigger.parentElement!);
  assert.equal(within(message).getByRole("tooltip").textContent, exact);

  fireEvent.mouseEnter(trigger.parentElement!);
  fireEvent.keyDown(trigger, { key: "Escape" });
  assert.ok(!within(message).queryByRole("tooltip"));
  fireEvent.mouseLeave(trigger.parentElement!);
  assert.ok(!within(message).queryByRole("tooltip"));
  assert.equal(trigger.getAttribute("aria-describedby"), null);

  fireEvent.blur(trigger);
  fireEvent.focus(trigger);
  assert.equal(within(message).getByRole("tooltip").textContent, exact);
});

test("what a post did names people by handle and experts a role names by the role, never by a subject", () => {
  const posted = {
    ...page,
    message: page.turns[0]?.message,
    runs: [],
    notified: ["ada", "role:finance"],
    refused: [],
    rule: "people",
  } as never;
  assert.equal(postedLine(posted), "Sent to @ada, role:finance.");
});

test("under *, the typeahead never offers an agent that lives in another project, which * does not reach", async () => {
  const initechBot = {
    spec: { ...helper.spec, name: "initech-bot", description: "Initech's own" },
    rev: 1,
  } as unknown as Revision;
  const globexBot = {
    spec: { ...helper.spec, name: "globex-bot", description: "Lives here" },
    rev: 1,
  } as unknown as Revision;
  net = stubFetch({
    "GET /api/v1/sessions/th-0123456789abcdef?view=thread": () => page,
    // The platform lists the project agents on Globex's chain: globex-bot.
    "GET /api/v1/projects/Globex/agents": () => ({
      version: 1,
      available: { all: true, names: ["globex-bot"] },
      homes: ["globex-bot"],
      default_resolved: null,
    }),
    "GET /api/v1/people": () => ({ people: [], next: null }),
    "GET /api/v1/runs/r1/events": () => ({ events: [] }),
  });
  render(
    <ThreadRoom
      id="th-0123456789abcdef"
      me="ana"
      initial={page}
      tick={0}
      agents={[helper, initechBot, globexBot]}
      homes={{ "initech-bot": "Initech", "globex-bot": "Globex" }}
      projects={tree}
      root={null}
      workspaceName="Acme"
      canRun
      onOpenChannel={() => {}}
      onChanged={() => {}}
    />,
  );
  const box = (await screen.findByPlaceholderText(words.message)) as HTMLTextAreaElement;
  await waitFor(() =>
    assert.ok(net?.seen.some((s) => s.path === "/api/v1/projects/Globex/agents")),
  );
  fireEvent.change(box, { target: { value: "ask @" } });
  const list = await screen.findByRole("listbox");
  await waitFor(() => assert.ok(list.textContent?.includes("@globex-bot"), list.textContent ?? ""));
  assert.ok(list.textContent?.includes("@helper"), list.textContent ?? "");
  assert.ok(!list.textContent?.includes("initech-bot"), list.textContent ?? "");
});

test("@ opens completion, Enter picks the highlighted, and an untagged message posts as the person with no Post Only and no run", async () => {
  const noted = {
    id: "m-2",
    thread: "th-0123456789abcdef",
    by: "ana",
    name: "Ana",
    text: "noted for the record",
    mentions: [],
    via: "console",
    at,
  };
  room({
    "POST /api/v1/sessions/th-0123456789abcdef/messages?view=thread": () => ({
      thread: page.thread,
      message: noted,
      runs: [],
      notified: [],
      refused: [],
      rule: "default",
      reason: "Nobody answers untagged messages here.",
    }),
  });
  const box = (await screen.findByPlaceholderText(words.message)) as HTMLTextAreaElement;
  assert.ok(!screen.queryByText(words.postOnly), "there is no Post Only");
  fireEvent.change(box, { target: { value: "ask @he" } });
  const list = await screen.findByRole("listbox");
  assert.ok(list.textContent?.includes("@helper"));
  fireEvent.keyDown(box, { key: "Enter" });
  await waitFor(() => assert.equal(box.value, "ask @helper "));
  fireEvent.change(box, { target: { value: "noted for the record" } });
  fireEvent.keyDown(box, { key: "Enter" });
  await waitFor(() => assert.ok(net?.seen.some((s) => s.method === "POST")));
  const sent = net?.seen.find((s) => s.method === "POST");
  assert.deepEqual(sent?.body, { text: "noted for the record" });
  // It shows as posted at once, and says nothing about who answers.
  assert.ok(await screen.findByText("noted for the record"));
  assert.ok(!screen.queryByText("Nobody answers untagged messages here."));
  assert.equal(screen.queryAllByRole("article", { name: /^Answered by/ }).length, 1);
});

test("a channel lists its threads, and its composer starts a shared thread there", async () => {
  net = stubFetch({
    "GET /api/v1/projects/Globex/channels": () => ({
      channels: [
        {
          project: "Globex",
          name: "renewals",
          purpose: "Renewal work",
          version: 1,
          created_at: at,
          updated_at: at,
          answers: { agent: "", from: "" },
        },
      ],
    }),
    "GET /api/v1/sessions?view=thread": () => ({
      threads: [
        {
          id: "th-0123456789abcdef",
          title: "Globex renewal",
          named: true,
          origin: "api",
          project: "Globex",
          channel: "renewals",
          agents: ["helper"],
          people: ["ana"],
          visibility: "shared",
          messages: 2,
          turns: 1,
          branches: 0,
          active: 0,
          failed: 0,
          created_at: at,
          updated_at: at,
        },
      ],
      next: null,
    }),
    "GET /api/v1/projects/Globex/agents": () => ({
      version: 1,
      available: { all: true, names: [] },
      homes: [],
      default_resolved: null,
    }),
    "POST /api/v1/sessions?view=thread": () => ({
      thread: { ...page.thread, id: "th-00000000000000ff" },
      message: page.turns[0]?.message,
      runs: [],
      notified: [],
      refused: [],
      rule: "people",
    }),
  });
  const opened: string[] = [];
  render(
    <ChannelPage
      project="Globex"
      channel="renewals"
      tick={0}
      agents={[helper]}
      projects={tree}
      root={null}
      workspaceName="Acme"
      canRun
      onOpenProject={() => {}}
      onOpenProjects={() => {}}
      onOpenThread={(id) => opened.push(id)}
    />,
  );
  assert.ok(await screen.findByText("Globex renewal"));
  assert.ok(screen.getByText("Renewal work"));
  assert.ok(!screen.queryByText(words.nobody));
  fireEvent.click(screen.getByText("Globex renewal"));
  const box = screen.getByPlaceholderText(words.startThread);
  fireEvent.change(box, { target: { value: "who knows the PO?" } });
  fireEvent.keyDown(box, { key: "Enter" });
  await waitFor(() => assert.equal(opened.length, 2));
  assert.deepEqual(opened, ["th-0123456789abcdef", "th-00000000000000ff"]);
  const started = net?.seen.find(
    (s) => s.method === "POST" && s.path === "/api/v1/sessions?view=thread",
  );
  assert.deepEqual(started?.body, {
    project: "Globex",
    channel: "renewals",
    text: "who knows the PO?",
    visibility: "shared",
  });
});

test("a viewer of a project reads its channel and its threads, and is offered no composer in either", async () => {
  // Globex, as a viewer sees it: the server refuses their posts (403).
  const viewing = tree.map((p) =>
    p.name === "Globex"
      ? { ...p, access: { role: "viewer" as const, from: "Globex", via: "*" }, actions: [] }
      : p,
  );
  net = stubFetch({
    "GET /api/v1/projects/Globex/channels": () => ({
      channels: [
        {
          project: "Globex",
          name: "renewals",
          purpose: "Renewal work",
          version: 1,
          created_at: at,
          updated_at: at,
          answers: { agent: "", from: "" },
        },
      ],
    }),
    "GET /api/v1/sessions?view=thread": () => ({ threads: [], next: null }),
    "GET /api/v1/sessions/th-0123456789abcdef?view=thread": () => page,
    "GET /api/v1/projects/Globex/agents": () => ({
      version: 1,
      available: { all: true, names: [] },
      homes: [],
      default_resolved: null,
    }),
    "GET /api/v1/people": () => ({ people: [], next: null }),
    "GET /api/v1/runs/r1/events": () => ({ events: [] }),
  });
  render(
    <ChannelPage
      project="Globex"
      channel="renewals"
      tick={0}
      agents={[helper]}
      projects={viewing}
      root={null}
      workspaceName="Acme"
      canRun
      onOpenProject={() => {}}
      onOpenProjects={() => {}}
      onOpenThread={() => {}}
    />,
  );
  assert.ok(await screen.findByText("Renewal work"));
  assert.ok(screen.getByText(words.viewerOnly));
  assert.equal(screen.queryByPlaceholderText(words.startThread), null);
  cleanup();
  render(
    <ThreadRoom
      id="th-0123456789abcdef"
      me="cy"
      initial={page}
      tick={0}
      agents={[helper]}
      projects={viewing}
      root={null}
      workspaceName="Acme"
      canRun
      onOpenChannel={() => {}}
      onChanged={() => {}}
    />,
  );
  assert.ok(await screen.findByText("It renews on May 3."));
  assert.ok(screen.getByText(words.viewerOnly));
  assert.equal(screen.queryByPlaceholderText(words.channel("renewals")), null);
  assert.ok(!net?.seen.some((s) => s.method === "POST"));
});

test("a private thread says so where a shared one says where it is shared", async () => {
  net = stubFetch({
    "GET /api/v1/sessions/th-0123456789abcdef?view=thread": () => ({
      ...page,
      thread: { ...page.thread, visibility: "private" },
    }),
    "GET /api/v1/projects/Globex/agents": () => ({
      version: 1,
      available: { all: true, names: [] },
      homes: [],
      default_resolved: null,
    }),
    "GET /api/v1/people": () => ({ people: [], next: null }),
    "GET /api/v1/runs/r1/events": () => ({ events: [] }),
  });
  render(
    <ThreadRoom
      id="th-0123456789abcdef"
      me="ana"
      initial={{ ...page, thread: { ...page.thread, visibility: "private" } }}
      tick={0}
      agents={[helper]}
      projects={tree}
      root={null}
      workspaceName="Acme"
      canRun
      onOpenChannel={() => {}}
      onChanged={() => {}}
    />,
  );
  // Private needs no word: Share at the top says it is not shared yet.
  await screen.findByRole("heading", { level: 1 });
  assert.ok(!screen.queryByText(words.private), "no Private word");
  assert.ok(
    !screen.queryByRole("button", { name: words.sharedIn(globex.title ?? "Globex", "renewals") }),
  );
  // A thread's own composer starts nothing, so it offers no Private.
  assert.ok(!screen.queryByText(words.startPrivate, { selector: "button" }));
});

test("a channel's chat bar offers no Private and no Post Only, and a private thread's row says it is private", async () => {
  net = stubFetch({
    "GET /api/v1/projects/Globex/channels": () => ({
      channels: [
        {
          project: "Globex",
          name: "renewals",
          version: 1,
          created_at: at,
          updated_at: at,
          answers: { agent: "", from: "" },
        },
      ],
    }),
    "GET /api/v1/sessions?view=thread": () => ({
      threads: [
        {
          id: "th-0123456789abcdef",
          title: "Pricing",
          named: true,
          origin: "api",
          project: "Globex",
          channel: "renewals",
          agents: [],
          people: ["00u-ana"],
          visibility: "private",
          messages: 1,
          turns: 0,
          branches: 0,
          active: 0,
          failed: 0,
          created_at: at,
          updated_at: at,
        },
      ],
      next: null,
    }),
    "GET /api/v1/projects/Globex/agents": () => ({
      version: 1,
      available: { all: true, names: [] },
      homes: [],
      default_resolved: null,
    }),
    "POST /api/v1/sessions?view=thread": () => ({
      thread: { ...page.thread, id: "th-00000000000000ff", visibility: "private" },
      message: page.turns[0]?.message,
      runs: [],
      notified: [],
      refused: [],
      rule: "people",
    }),
  });
  render(
    <ChannelPage
      project="Globex"
      channel="renewals"
      tick={0}
      agents={[helper]}
      projects={tree}
      root={null}
      workspaceName="Acme"
      canRun
      onOpenProject={() => {}}
      onOpenProjects={() => {}}
      onOpenThread={() => {}}
    />,
  );
  // The private thread's row in the channel says so.
  assert.ok(await screen.findByText(words.private));
  assert.ok(screen.getByPlaceholderText(words.startThread));
  assert.ok(!screen.queryByText(words.startPrivate, { selector: "button" }));
  assert.ok(!screen.queryByText(words.postOnly, { selector: "button" }));
});

test("a project's channels open their pages, and a new one is made with a name that cannot change", async () => {
  const made: unknown[] = [];
  net = stubFetch({
    "GET /api/v1/projects/Globex/channels": () => ({
      channels: [
        {
          project: "Globex",
          name: "general",
          version: 0,
          created_at: at,
          updated_at: at,
          answers: { agent: "*", from: "project:~" },
          slack: { client: "slack-acme", channel: "C0123GLOBEX" },
        },
      ],
    }),
    "POST /api/v1/projects/Globex/channels": (body) => {
      made.push(body);
      return {
        project: "Globex",
        name: "renewals",
        version: 1,
        created_at: at,
        updated_at: at,
        answers: { agent: "*", from: "project:~" },
      };
    },
  });
  const opened: string[] = [];
  render(<ChannelsTab project="Globex" canWrite onOpenChannel={(c) => opened.push(c)} />);
  fireEvent.click(await screen.findByText(words.channel("general")));
  assert.deepEqual(opened, ["general"]);
  assert.ok(
    screen.getByText(words.boundTo("slack-acme", "C0123GLOBEX")),
    "a bound channel says where it is in Slack",
  );
  assert.ok(!screen.queryByText(words.archiveChannel));
  fireEvent.click(screen.getByText(words.newChannel));
  assert.ok(screen.getByText(words.channelForm.nameHint));
  fireEvent.change(screen.getByLabelText(words.channelForm.name, { exact: false }), {
    target: { value: "renewals" },
  });
  fireEvent.click(screen.getByText(words.createChannel));
  await waitFor(() => assert.equal(made.length, 1));
  assert.deepEqual(made[0], { name: "renewals" });
});

test("a run waiting on a person, such as an expert's answer, is shown still", async () => {
  const restore = stubEventSource();
  try {
    const run = (status: string) =>
      ({
        ...page.turns[1]?.run,
        status,
        answer: "",
        question: {
          id: "q1",
          kind: "reply",
          question: "What is the PO number?",
          asked_of: "sme:billing",
        },
      }) as never;
    for (const [status, bars] of [
      ["parked", 0],
      ["running", 1],
    ] as const) {
      const waiting: ThreadPage = {
        ...page,
        turns: [page.turns[0] as ThreadTurn, { kind: "run", run: run(status) }],
      };
      net = stubFetch({
        "GET /api/v1/sessions/th-0123456789abcdef?view=thread": () => waiting,
        "GET /api/v1/projects/Globex/agents": () => ({
          version: 1,
          available: { all: true, names: [] },
          homes: [],
          default_resolved: null,
        }),
        "GET /api/v1/runs/r1/events": () => ({ events: [] }),
      });
      render(
        <ThreadRoom
          id="th-0123456789abcdef"
          me="ana"
          initial={waiting}
          tick={0}
          agents={[helper]}
          projects={tree}
          root={null}
          workspaceName="Acme"
          canRun
          onOpenChannel={() => {}}
          onChanged={() => {}}
        />,
      );
      await screen.findByRole("article", { name: "Message from Ana" });
      assert.equal(document.querySelectorAll(".aui-busy-bar").length, bars, `a ${status} run`);
      cleanup();
      net.restore();
      net = undefined;
    }
  } finally {
    restore();
  }
});

test("Active runs matches each transcript's live retry count, yields to approval, and is not drawn for one answer at work alone", async () => {
  const live = liveEventSource();
  const first = { ...page.turns[1]!.run!, status: "running" as const, answer: "" };
  const second = { ...first, id: "r2", agent: "scout", text: "Check a separate request" };
  let shown: ThreadPage = {
    ...page,
    turns: [page.turns[0]!, { kind: "run", run: first }, { kind: "run", run: second }],
  };
  const question = {
    id: "approve-retry",
    kind: "approval" as const,
    prompt: "Allow helper to use file_write?",
    tool: { name: "file_write", arguments: { path: "plan.md" } },
  };
  const update = (run: typeof first | ThreadTurn["run"]) => {
    shown = {
      ...shown,
      turns: shown.turns.map((t) => (t.run?.id === run?.id ? { ...t, run } : t)),
    };
  };
  const list = () => within(screen.getByRole("list", { name: "Active runs" }));
  const transcript = (id: string) =>
    within(document.querySelector<HTMLElement>(`[data-turn-id="${id}"]`)!);
  const retry = (run: typeof first, attempt: number, terminal = false) =>
    live.send({
      run: run.id,
      agent: run.agent,
      type: "run.failed.v1",
      data: { attempt, terminal, error: "provider unavailable" },
    });
  try {
    room({ "GET /api/v1/sessions/th-0123456789abcdef?view=thread": () => shown }, shown);
    await list().findByRole("button", { name: /Helper .* Working/ });
    assert.ok(list().getByRole("button", { name: /Scout .* Working/ }));
    act(() => {
      for (const run of [first, second])
        live.send({ run: run.id, agent: run.agent, type: "run.accepted.v1" });
      retry(first, 1);
    });
    const secondTry = defaultCopy.turnCallout.retrying(2, 5);
    await transcript(first.id).findByText(secondTry);
    assert.ok(list().getByRole("button", { name: new RegExp(`Helper .* ${secondTry}`) }));
    assert.ok(list().getByRole("button", { name: /Scout .* Working/ }));
    act(() => {
      retry(first, 2);
      retry(second, 1);
      retry(first, 2); // Duplicate delivery is not an extra attempt.
    });
    const thirdTry = defaultCopy.turnCallout.retrying(3, 5);
    await transcript(first.id).findByText(thirdTry);
    assert.ok(list().getByRole("button", { name: new RegExp(`Helper .* ${thirdTry}`) }));
    assert.ok(list().getByRole("button", { name: new RegExp(`Scout .* ${secondTry}`) }));

    update({ ...first, status: "parked", question });
    act(() =>
      live.send({
        run: first.id,
        agent: first.agent,
        type: "run.parked.v1",
        data: { question },
      }),
    );
    const approval = await list().findByRole("button", { name: /Helper .* Needs approval/ });
    assert.ok(list().getAllByRole("button")[0] === approval);
    assert.ok(!list().queryByRole("button", { name: new RegExp(`Helper .* ${thirdTry}`) }));
    fireEvent.click(approval);
    assert.ok(document.activeElement?.closest('[data-turn-id="r1"]'));

    update(first);
    act(() =>
      live.send({
        run: first.id,
        agent: first.agent,
        type: "run.resumed.v1",
        data: { answer: { question_id: question.id, action: "approve", by: "ana", at } },
      }),
    );
    await list().findByRole("button", { name: new RegExp(`Helper .* ${thirdTry}`) });
    update({ ...first, status: "completed", answer: "Done" });
    act(() =>
      live.send({
        run: first.id,
        agent: first.agent,
        type: "run.completed.v1",
        data: { text: "Done" },
      }),
    );
    // Scout works alone now: its turn says which try, and Active runs does not again.
    await waitFor(() => assert.ok(!screen.queryByRole("list", { name: "Active runs" })));
    assert.ok(transcript(second.id).getByText(secondTry));
    update({ ...second, status: "failed", error: "provider unavailable" });
    act(() => retry(second, 5, true));
    await waitFor(() => assert.ok(!screen.queryByRole("list", { name: "Active runs" })));
  } finally {
    cleanup();
    live.restore();
  }
});

test("a room offers Retry only to whom the inbox would, and says who may to anyone else", async () => {
  const restore = stubEventSource();
  try {
    const ana = { id: "ana", display: "Ana", user: "ana" };
    const failed = {
      ...page.turns[1]?.run,
      origin: "api",
      status: "failed",
      answer: "",
      error: "provider: 529 overloaded",
      actor: ana,
    } as never;
    const done = { ...page.turns[1]?.run, origin: "api", actor: ana } as never;
    const said = "It stopped on an error: provider: 529 overloaded.";
    for (const [me, run, says, retry] of [
      ["ana", failed, said, true],
      ["ben", failed, defaultCopy.turnCallout.onlyPerson("Ana"), false],
      ["ana", done, "It renews on May 3.", false],
    ] as const) {
      const shown: ThreadPage = {
        ...page,
        turns: [page.turns[0] as ThreadTurn, { kind: "run", run }],
      };
      net = stubFetch({
        "GET /api/v1/sessions/th-0123456789abcdef?view=thread": () => shown,
        "GET /api/v1/projects/Globex/agents": () => ({
          version: 1,
          available: { all: true, names: [] },
          homes: [],
          default_resolved: null,
        }),
        "GET /api/v1/runs/r1/events": () => ({ events: [] }),
        "POST /api/v1/runs/r1/retry": () => ({
          ...(failed as object),
          id: "r2",
          status: "accepted",
        }),
      });
      render(
        <ThreadRoom
          id="th-0123456789abcdef"
          me={me}
          initial={shown}
          tick={0}
          agents={[helper]}
          projects={tree}
          root={null}
          workspaceName="Acme"
          canRun
          onOpenChannel={() => {}}
          onChanged={() => {}}
        />,
      );
      await screen.findByText(says);
      const button = screen.queryByRole("button", { name: "Retry" });
      assert.equal(Boolean(button), retry, `Retry for ${me}`);
      assert.ok(!screen.queryByRole("button", { name: "Regenerate" }), `Regenerate for ${me}`);
      if (button) {
        // Retry asks the same turn again here, through the inbox's rule, and waits while it starts.
        fireEvent.click(button);
        await waitFor(() =>
          assert.ok(
            net?.seen.some((r) => r.method === "POST" && r.path === "/api/v1/runs/r1/retry"),
          ),
        );
        assert.ok(!net?.seen.some((r) => r.method === "POST" && r.path.includes("/messages")));
      }
      cleanup();
      net.restore();
      net = undefined;
    }
  } finally {
    restore();
  }
});

test("a Retry that cannot start keeps the keyboard on Retry, says why, and leaves the tries' details below it", async () => {
  const restore = stubEventSource();
  try {
    const ana = { id: "ana", display: "Ana", user: "ana" };
    const failed = {
      ...page.turns[1]?.run,
      origin: "api",
      status: "failed",
      answer: "",
      error: "provider: 529 overloaded",
      actor: ana,
    } as never;
    const shown: ThreadPage = {
      ...page,
      turns: [page.turns[0] as ThreadTurn, { kind: "run", run: failed }],
    };
    net = stubFetch({
      "GET /api/v1/sessions/th-0123456789abcdef?view=thread": () => shown,
      "GET /api/v1/projects/Globex/agents": () => ({
        version: 1,
        available: { all: true, names: [] },
        homes: [],
        default_resolved: null,
      }),
      "GET /api/v1/runs/r1/events": () => ({ events: [] }),
      "POST /api/v1/runs/r1/retry": () =>
        new Response(JSON.stringify({ error: "the run is already being retried" }), {
          status: 409,
        }),
    });
    render(
      <ThreadRoom
        id="th-0123456789abcdef"
        me="ana"
        initial={shown}
        tick={0}
        agents={[helper]}
        projects={tree}
        root={null}
        workspaceName="Acme"
        canRun
        onOpenChannel={() => {}}
        onChanged={() => {}}
      />,
    );
    const retry = await screen.findByRole("button", { name: "Retry" });
    // Opening the tries puts them under the actions: Retry stays where it was.
    const details = screen.getByRole("button", { name: defaultCopy.turnCallout.showDetails });
    fireEvent.click(details);
    const tries = screen.getByTestId("tries");
    assert.match(tries.className, /order-last/);
    retry.focus();
    fireEvent.click(retry);
    assert.equal(retry.getAttribute("aria-disabled"), "true", "busy while it starts");
    assert.equal(document.activeElement, retry, "a busy Retry keeps the keyboard");
    await screen.findByText(/already being retried/);
    assert.equal(document.activeElement, retry, "a refused Retry keeps the keyboard");
    assert.equal(retry.getAttribute("aria-disabled"), null);
  } finally {
    restore();
  }
});

test("a failed turn that acted for nobody is retried here by anyone who may start runs, and nobody else", async () => {
  const restore = stubEventSource();
  try {
    // A turn from before threads, which a room still shows: a machine's, and the Slack app's own.
    const before = {
      ...page.turns[1]?.run,
      origin: "api",
      message: undefined,
      prev: undefined,
      status: "failed",
      answer: "",
      error: "provider: 529 overloaded",
    };
    for (const actor of [
      { id: "svc-ci", bot: true },
      { id: "svc-slack", display: "Slack app", bot: true, user: "ana" },
      { id: "U0STRANGER", display: "Stranger" },
    ]) {
      for (const [me, canRun] of [
        ["ana", true],
        ["ben", true],
        ["ben", false],
      ] as const) {
        const shown: ThreadPage = {
          ...page,
          turns: [{ kind: "run", run: { ...before, actor } as never }],
        };
        net = stubFetch({
          "GET /api/v1/sessions/th-0123456789abcdef?view=thread": () => shown,
          "GET /api/v1/projects/Globex/agents": () => ({
            version: 1,
            available: { all: true, names: [] },
            homes: [],
            default_resolved: null,
          }),
          "GET /api/v1/runs/r1/events": () => ({ events: [] }),
        });
        render(
          <ThreadRoom
            id="th-0123456789abcdef"
            me={me}
            initial={shown}
            tick={0}
            agents={[helper]}
            projects={tree}
            root={null}
            workspaceName="Acme"
            canRun={canRun}
            onOpenChannel={() => {}}
            onChanged={() => {}}
          />,
        );
        await screen.findByText("It stopped on an error: provider: 529 overloaded.");
        assert.equal(
          Boolean(screen.queryByRole("button", { name: "Retry" })),
          canRun,
          `Retry for ${me} on a turn of ${actor.id}`,
        );
        assert.equal(Boolean(screen.queryByText(defaultCopy.turnCallout.onlyRunners)), !canRun);
        // The line that sent people to the inbox is gone.
        assert.ok(!document.body.textContent?.includes("from the inbox"));
        cleanup();
        net.restore();
        net = undefined;
      }
    }
  } finally {
    restore();
  }
});

test("turns read earlier stay when the newest page moves on", async () => {
  const message = (n: number): ThreadTurn => ({
    kind: "message",
    message: {
      id: `m-${n}`,
      thread: "th-0123456789abcdef",
      by: "ana",
      name: "Ana",
      text: `turn ${n}`,
      mentions: [],
      via: "console",
      at,
    },
  });
  const newest: ThreadPage = { ...page, turns: [message(2), message(3)], next: "c2" };
  const moved: ThreadPage = { ...page, turns: [message(3), message(4)], next: "c3" };
  let reads = 0;
  net = stubFetch({
    "GET /api/v1/sessions/th-0123456789abcdef?view=thread": (_, q) => {
      if (q.get("before") === "c2") return { ...page, turns: [message(1)], next: null };
      return reads++ === 0 ? newest : moved;
    },
    "GET /api/v1/projects/Globex/agents": () => ({
      version: 1,
      available: { all: true, names: [] },
      homes: [],
      default_resolved: null,
    }),
  });
  const props = {
    id: "th-0123456789abcdef",
    me: "ana",
    initial: newest,
    agents: [helper],
    projects: tree,
    root: null,
    workspaceName: "Acme",
    canRun: true,
    onOpenChannel: () => {},
    onChanged: () => {},
  };
  const { rerender } = render(<ThreadRoom {...props} tick={0} />);
  await waitFor(() => assert.equal(reads, 1));
  fireEvent.click(await screen.findByText(words.olderTurns));
  assert.ok(await screen.findByText("turn 1", { selector: "p" }));
  rerender(<ThreadRoom {...props} tick={1} />);
  assert.ok(await screen.findByText("turn 4", { selector: "p" }));
  for (const n of [1, 2, 3, 4])
    assert.equal(
      screen.getAllByText(`turn ${n}`, { selector: "p" }).length,
      1,
      `turn ${n} is shown once`,
    );
  assert.equal(screen.queryByText(words.olderTurns), null);
});

/** A thread a Slack reply to an announcement started, with the announcement as it stands. */
function seeded(announcement: NonNullable<ThreadTurn["announcement"]>): ThreadPage {
  const reply: ThreadTurn = {
    kind: "message",
    message: {
      id: "m-1",
      thread: "th-0123456789abcdef",
      by: "ana",
      name: "Ana",
      text: "what does it mean for renewals?",
      mentions: [],
      via: "app",
      at,
    },
  };
  return {
    ...page,
    thread: { ...page.thread, channel: "general", announcement: announcement.id },
    turns: [{ kind: "announcement", announcement }, reply],
  };
}

function seededRoom(p: ThreadPage) {
  net = stubFetch({
    "GET /api/v1/sessions/th-0123456789abcdef?view=thread": () => p,
    "GET /api/v1/projects/Globex/agents": () => ({
      version: 1,
      available: { all: true, names: [] },
      homes: [],
      default_resolved: null,
    }),
    "GET /api/v1/people": () => ({ people: [], next: null }),
  });
  render(
    <ThreadRoom
      id="th-0123456789abcdef"
      me="ana"
      initial={p}
      tick={0}
      agents={[helper]}
      projects={tree}
      root={null}
      workspaceName="Acme"
      canRun
      onOpenChannel={() => {}}
      onChanged={() => {}}
    />,
  );
}

test("a thread a reply to an announcement started opens with the announcement, from whoever posted it", async () => {
  seededRoom(
    seeded({
      id: "m-7",
      kind: "person",
      by: "dana",
      name: "Dana Scully",
      subject: "Globex renews in May",
      text: "Three more years.",
      at,
    }),
  );
  const first = await screen.findByRole("article", {
    name: `${defaultCopy.template.announcement} from Dana Scully`,
  });
  assert.ok(first.textContent?.includes("Three more years."));
  // Untitled, the thread is called by what was announced, not by the reply.
  assert.ok(screen.getByRole("heading", { name: "Globex renews in May" }));
  const articles = screen.getAllByRole("article");
  assert.equal(articles[0], first, "the announcement comes first");
  assert.equal(articles[1]?.getAttribute("aria-label"), "Message from Ana");
});

test("a recap's announcement is the agent's, and a withdrawn one says only that", async () => {
  seededRoom(
    seeded({
      id: "m-8",
      kind: "agent",
      by: "helper",
      subject: "Weekly recap",
      text: "Two renewals closed.",
      at,
    }),
  );
  assert.ok(
    await screen.findByRole("article", {
      name: `${defaultCopy.template.announcement} from helper`,
    }),
  );
  cleanup();
  net?.restore();
  seededRoom(
    seeded({ id: "m-9", kind: "person", by: "dana", name: "Dana Scully", withdrawn: true, at }),
  );
  const gone = await screen.findByRole("article", {
    name: `${defaultCopy.template.announcement} from Dana Scully`,
  });
  assert.ok(gone.textContent?.includes(defaultCopy.announcements.seedWithdrawn));
  assert.ok(
    screen.getByRole("heading", { name: "What does it mean for renewals?" }),
    "a withdrawn subject is not the title",
  );
});

test("release notes seed a thread from humagen itself, with no person's or agent's mark", async () => {
  seededRoom(
    seeded({
      id: "m-10",
      kind: "system",
      by: "humagen",
      subject: "What's new in Humagen 0.16.0",
      text: "- Slack catch-up",
      at,
    }),
  );
  const notes = await screen.findByRole("article", {
    name: `${defaultCopy.template.announcement} from Humagen`,
  });
  assert.ok(notes.textContent?.includes("Slack catch-up"));
  assert.equal(
    notes.querySelector("[aria-hidden]")?.textContent,
    "",
    "no letter in a circle reads as a person called H",
  );
  assert.ok(screen.getByRole("heading", { name: "What's new in Humagen 0.16.0" }));
});

test("release notes posted before the rename, by humagen, are from Humagen too", async () => {
  seededRoom(
    seeded({
      id: "m-11",
      kind: "system",
      by: "humagen",
      subject: "What's new in humagen 0.15.0",
      text: "- Inbox",
      at,
    }),
  );
  assert.ok(
    await screen.findByRole("article", {
      name: `${defaultCopy.template.announcement} from Humagen`,
    }),
  );
});

/** The room with ledger parked on a question for the billing experts, as the platform says it to `ask`. */
function questionRoom(
  ask: ThreadTurn["ask"],
  me = "priya",
  routes: Record<string, (body: unknown) => unknown> = {},
) {
  const parked = {
    ...page.turns[1]?.run,
    agent: "ledger",
    status: "parked",
    answer: "",
    question: {
      id: "q1",
      kind: "reply",
      prompt: "Should the credit note cover only the duplicated line?",
      asked_of: "sme:billing",
    },
  } as never;
  const waiting: ThreadPage = {
    ...page,
    turns: [page.turns[0] as ThreadTurn, { kind: "run", run: parked, ask }],
  };
  net = stubFetch({
    "GET /api/v1/sessions/th-0123456789abcdef?view=thread": () => waiting,
    "GET /api/v1/projects/Globex/agents": () => ({
      version: 1,
      available: { all: true, names: [] },
      homes: [],
      default_resolved: null,
    }),
    "GET /api/v1/runs/r1/events": () => ({ events: [] }),
    ...routes,
  });
  render(
    <ThreadRoom
      id="th-0123456789abcdef"
      me={me}
      initial={waiting}
      tick={0}
      agents={[helper]}
      projects={tree}
      root={null}
      workspaceName="Acme"
      canRun
      onOpenChannel={() => {}}
      onChanged={() => {}}
    />,
  );
}

const forBilling = { question: "q1", yours: true, for: "experts", topic: "billing" } as const;

test("an expert's typed answer is posted in the room as their own message, and recorded as the answer", async () => {
  const restore = stubEventSource();
  try {
    const posted = {
      ...page,
      message: {
        id: "m-2",
        thread: "th-0123456789abcdef",
        by: "priya",
        name: "Priya",
        text: "Only the duplicated line.",
        mentions: [],
        via: "console",
        at,
      },
      runs: [],
      notified: [],
      refused: [],
      rule: "reply",
    };
    questionRoom(forBilling, "priya", {
      "POST /api/v1/sessions/th-0123456789abcdef/messages?view=thread": () => posted,
    });
    const decision = await within(screen.getByRole("log", { name: "Thread" })).findByRole(
      "region",
      { name: "Needs your input" },
    );
    const box = within(decision).getByRole("textbox", {
      name: defaultCopy.conversation.replyPlaceholder,
    }) as HTMLTextAreaElement;
    fireEvent.change(box, { target: { value: "Only the duplicated line." } });
    fireEvent.keyDown(box, { key: "Enter" });
    await waitFor(() => assert.ok(net?.seen.some((r) => r.method === "POST")));
    const sent = net?.seen.filter((r) => r.method === "POST") ?? [];
    assert.deepEqual(
      sent.map((r) => r.path),
      ["/api/v1/sessions/th-0123456789abcdef/messages?view=thread"],
      "the answer is a message in the room, not a click on the run",
    );
    assert.deepEqual(sent[0]?.body, {
      text: "Only the duplicated line.",
      answers: { run: "r1", question: "q1" },
    });
  } finally {
    restore();
  }
});

test("a question for the billing experts is not offered to anyone else, who is told whom it is for", async () => {
  const restore = stubEventSource();
  try {
    questionRoom({ ...forBilling, yours: false }, "sam");
    assert.ok(await screen.findByText(words.questionFor.experts("billing")));
    assert.ok(
      screen.getAllByText(words.waitingOnOthers).length > 0,
      "the run waits on someone else, not on the reader",
    );
    assert.equal(screen.queryByText(defaultCopy.status.waiting), null);
    assert.ok(screen.getByText("Should the credit note cover only the duplicated line?"));
    assert.equal(screen.queryByRole("button", { name: defaultCopy.somethingElse }), null);
    assert.equal(screen.queryByRole("textbox", { name: "Tell me what you need" }), null);
    cleanup();
    net?.restore();
    // One for the person a run acts for names them by handle.
    questionRoom({ question: "q1", yours: false, for: "person", person: "ana" }, "ben");
    assert.ok(await screen.findByText(words.questionFor.person("ana")));
    assert.equal(screen.queryByRole("button", { name: defaultCopy.somethingElse }), null);
    cleanup();
    net?.restore();
    // One for a project's owners names the project when the platform does,
    // and is not offered to anyone else.
    questionRoom(
      { question: "q1", yours: false, for: "owners", owners_of: "Field engineering" },
      "ben",
    );
    assert.ok(await screen.findByText("This question is for the owners of Field engineering."));
    assert.equal(screen.queryByRole("button", { name: defaultCopy.somethingElse }), null);
    cleanup();
    net?.restore();
    // A project the reader may not see is never named.
    questionRoom({ question: "q1", yours: false, for: "owners" }, "ben");
    assert.ok(await screen.findByText(words.questionFor.owners("")));
    assert.equal(screen.queryByText(/question is for the owners of /), null, "no project is named");
  } finally {
    restore();
  }
});

test("an answer the platform refuses says why under the question, and keeps the words typed for it", async () => {
  const restore = stubEventSource();
  try {
    questionRoom(forBilling, "priya", {
      "POST /api/v1/sessions/th-0123456789abcdef/messages?view=thread": () =>
        new Response(JSON.stringify({ error: "forbidden" }), { status: 403 }),
    });
    const box = (await screen.findByRole("textbox", {
      name: defaultCopy.conversation.replyPlaceholder,
    })) as HTMLTextAreaElement;
    fireEvent.change(box, { target: { value: "Waive it in full." } });
    fireEvent.keyDown(box, { key: "Enter" });
    const docked = screen.getByRole("region", { name: "Needs your input" });
    assert.ok(
      await within(docked).findByText(defaultCopy.noPermission),
      "the refusal is said with the question",
    );
    assert.equal(
      (
        screen.getByRole("textbox", {
          name: defaultCopy.conversation.replyPlaceholder,
        }) as HTMLTextAreaElement
      ).value,
      "Waive it in full.",
    );
  } finally {
    restore();
  }
});

const q1 = {
  id: "q1",
  kind: "reply",
  prompt: "Should the credit note cover only the duplicated line?",
  asked_of: "sme:billing",
};
const q2 = {
  id: "q2",
  kind: "reply",
  prompt: "Which date should the credit note carry?",
  asked_of: "sme:billing",
};

/** Type words into the open question's box and send them. */
function typeAnswer(words: string) {
  const box = screen.getByRole("textbox", {
    name: defaultCopy.conversation.replyPlaceholder,
  }) as HTMLTextAreaElement;
  fireEvent.change(box, { target: { value: words } });
  fireEvent.keyDown(box, { key: "Enter" });
}

test("a typed answer answers the question on the card it was typed in, though the room's record of the run still holds the one before", async () => {
  const live = liveEventSource();
  try {
    const posted = {
      ...page,
      message: {
        id: "m-3",
        thread: "th-0123456789abcdef",
        by: "priya",
        name: "Priya",
        text: "The first of April.",
        mentions: [],
        via: "console",
        at,
      },
      runs: [],
      notified: [],
      refused: [],
      rule: "reply",
    };
    questionRoom(forBilling, "priya", {
      "POST /api/v1/sessions/th-0123456789abcdef/messages?view=thread": () => posted,
    });
    await screen.findByRole("textbox", { name: defaultCopy.conversation.replyPlaceholder });
    // q1 is answered and the run parks on q2, on its stream, before the
    // room reads the run again.
    act(() => {
      live.send({ run: "r1", agent: "ledger", type: "run.accepted.v1" });
      live.send({ run: "r1", agent: "ledger", type: "run.parked.v1", data: { question: q1 } });
      live.send({
        run: "r1",
        agent: "ledger",
        type: "run.resumed.v1",
        data: { answer: { question_id: "q1", text: "Only the duplicated line.", by: "priya", at } },
      });
      live.send({ run: "r1", agent: "ledger", type: "run.parked.v1", data: { question: q2 } });
    });
    await screen.findByText(q2.prompt);
    typeAnswer("The first of April.");
    await waitFor(() => assert.ok(net?.seen.some((r) => r.method === "POST")));
    const sent = net?.seen.filter((r) => r.method === "POST") ?? [];
    assert.deepEqual(
      sent.map((r) => r.path),
      ["/api/v1/sessions/th-0123456789abcdef/messages?view=thread"],
      "it is said in the room",
    );
    assert.deepEqual(sent[0]?.body, {
      text: "The first of April.",
      answers: { run: "r1", question: "q2" },
    });
  } finally {
    live.restore();
  }
});

test("a refusal said under a question goes once someone else settles it", async () => {
  const live = liveEventSource();
  try {
    questionRoom(forBilling, "priya", {
      "POST /api/v1/sessions/th-0123456789abcdef/messages?view=thread": () =>
        new Response(JSON.stringify({ error: "forbidden" }), { status: 403 }),
    });
    await screen.findByRole("textbox", { name: defaultCopy.conversation.replyPlaceholder });
    typeAnswer("Waive it in full.");
    const turn = document.getElementById("turn-r1") as HTMLElement;
    assert.ok(
      await within(screen.getByRole("region", { name: "Needs your input" })).findByText(
        defaultCopy.noPermission,
      ),
    );
    // Another billing expert answers, and ledger finishes.
    act(() => {
      live.send({ run: "r1", agent: "ledger", type: "run.accepted.v1" });
      live.send({ run: "r1", agent: "ledger", type: "run.parked.v1", data: { question: q1 } });
      live.send({
        run: "r1",
        agent: "ledger",
        type: "run.resumed.v1",
        data: { answer: { question_id: "q1", text: "Only the duplicated line.", by: "olu", at } },
      });
      live.send({
        run: "r1",
        agent: "ledger",
        type: "run.completed.v1",
        data: { text: "I drafted credit note CN-0187." },
      });
    });
    await within(turn).findByText("I drafted credit note CN-0187.");
    assert.ok(
      !screen.queryByText(defaultCopy.noPermission),
      "the refusal is not left under the settled question",
    );
  } finally {
    live.restore();
  }
});

test("the box for a typed answer grows with its words up to a few lines, then scrolls", async () => {
  const restore = stubEventSource();
  // happy-dom lays nothing out: a line of the box is 20px of its height.
  const proto = HTMLTextAreaElement.prototype;
  Object.defineProperty(proto, "scrollHeight", {
    configurable: true,
    get(this: HTMLTextAreaElement) {
      return 20 * this.value.split("\n").length + 4;
    },
  });
  try {
    questionRoom(forBilling);
    const box = (await screen.findByRole("textbox", {
      name: defaultCopy.conversation.replyPlaceholder,
    })) as HTMLTextAreaElement;
    fireEvent.change(box, { target: { value: "one\ntwo\nthree" } });
    await waitFor(() => assert.equal(box.style.height, "64px"));
    assert.equal(box.style.overflowY, "hidden");
    fireEvent.change(box, {
      target: { value: Array.from({ length: 9 }, (_, i) => `line ${i}`).join("\n") },
    });
    await waitFor(() => assert.equal(box.style.height, "112px"));
    assert.equal(box.style.overflowY, "auto");
  } finally {
    delete (proto as { scrollHeight?: number }).scrollHeight;
    restore();
  }
});

test("a question's buttons are one card with the question: the row carries no utility that would undo the card's own box", async () => {
  const restore = stubEventSource();
  try {
    questionRoom(forBilling);
    await screen.findByRole("textbox", { name: defaultCopy.conversation.replyPlaceholder });
    const row = document.querySelector('fieldset[data-aui-block="clarification"]');
    assert.ok(row, "the question's row of actions");
    // A utility sits in a later layer than the card's rules, and would beat
    // the margin, border and padding that join the row to the question.
    assert.ok(!/(^|\s)(m|mt|p|pt|border|border-t)-0(\s|$)/.test(row.className), row.className);
  } finally {
    restore();
  }
});

test("a settled question precedes its answer, work follows the outcome, and typed answers remain distinct from choices", async () => {
  const turn: Turn = {
    id: "r1",
    agent: { name: "ledger" },
    status: "done",
    text: "I drafted credit note CN-0187.",
    tasks: [{ id: "t1", title: "Ask person", status: "complete", tool: "ask_person" }],
    citations: [],
    notices: [],
    interrupts: [
      {
        type: "clarification",
        id: "q1",
        question: "Should the credit note cover only the duplicated line?",
        options: [],
        allowOther: true,
        answer: {
          kind: "answered",
          by: "priya",
          at,
          optionIds: [],
          other: "Only the duplicated line.",
        },
      },
    ],
  };
  render(
    <WebSurface onAction={() => {}}>
      <AgentMessage turn={turn} />
    </WebSurface>,
  );
  const text = document.body.textContent ?? "";
  const step = text.indexOf("Ask person");
  const question = text.indexOf("Should the credit note cover only the duplicated line?");
  const answer = text.indexOf("I drafted credit note CN-0187.");
  assert.ok(
    question >= 0 && question < answer && answer < step,
    `step ${step}, question ${question}, answer ${answer}`,
  );
  assert.ok(/priya answered "Only the duplicated line\."/.test(text), text);
  assert.ok(!/priya chose/.test(text), text);
});

test("the typeahead never offers the person writing", async () => {
  room({
    "GET /api/v1/people": () => ({
      people: [
        { subject: "ana", name: "Ana", handle: "ana", roles: [], picture: null },
        { subject: "00u-dana", name: "Dana Scully", handle: "dana", roles: [], picture: null },
      ],
      next: null,
    }),
  });
  const box = (await screen.findByPlaceholderText(words.message)) as HTMLTextAreaElement;
  fireEvent.change(box, { target: { value: "@" } });
  const list = await screen.findByRole("listbox");
  await waitFor(() => assert.ok(list.textContent?.includes("@dana"), list.textContent ?? ""));
  assert.ok(!list.textContent?.includes("@ana"), list.textContent ?? "");
});

test("a thread started in Slack says so, and so does each message posted there; the title has a line of its own on a phone", async () => {
  const restore = stubEventSource();
  try {
    const slack: ThreadPage = {
      ...page,
      thread: {
        ...page.thread,
        surface: { client: "slack-acme", channel: "C0123GLOBEX", ts: "1700000000.000100" },
      },
      turns: [
        {
          kind: "message",
          message: {
            ...(page.turns[0]?.message as NonNullable<ThreadTurn["message"]>),
            surface_id: "1700000000.000100",
            via: "slack-acme",
          },
        },
        {
          kind: "message",
          message: {
            id: "m-2",
            thread: "th-0123456789abcdef",
            by: "ben",
            name: "Ben",
            text: "Asked here.",
            mentions: [],
            via: "console",
            at,
          },
        },
      ],
    };
    net = stubFetch({
      "GET /api/v1/sessions/th-0123456789abcdef?view=thread": () => slack,
      "GET /api/v1/projects/Globex/agents": () => ({
        version: 1,
        available: { all: true, names: [] },
        homes: [],
        default_resolved: null,
      }),
    });
    render(
      <ThreadRoom
        id="th-0123456789abcdef"
        me="ana"
        initial={slack}
        tick={0}
        agents={[helper]}
        projects={tree}
        root={null}
        workspaceName="Acme"
        canRun
        onOpenChannel={() => {}}
        onChanged={() => {}}
      />,
    );
    // The header's first icon links back to the Slack thread it started in; its meta line names it.
    const back = await screen.findByRole("link", { name: defaultCopy.trace.place.openIn("Slack") });
    assert.match(back.getAttribute("href") ?? "", /C0123GLOBEX/);
    assert.match(screen.getByTestId("session-place").textContent ?? "", /Slack thread/);
    assert.equal(
      screen.getAllByText(words.fromSlack).length,
      1,
      "only the message posted in Slack says it came from there",
    );
    const fromAna = screen.getByRole("article", { name: "Message from Ana" });
    assert.ok(within(fromAna).getByText(words.fromSlack));
    assert.equal(
      screen.getAllByRole("heading", { level: 1 }).length,
      1,
      "the conversation has one page title",
    );
  } finally {
    restore();
  }
});

test("a message an agent sent from another session says which agent sent it, and links to that session", async () => {
  const restore = stubEventSource();
  try {
    const sent: ThreadPage = {
      ...page,
      turns: [
        page.turns[0] as ThreadTurn,
        {
          kind: "message",
          message: {
            id: "m-2",
            thread: "th-0123456789abcdef",
            by: "ben",
            name: "Ben",
            text: "Version 1.4.2 is live.",
            mentions: [],
            via: "console",
            from_session: {
              session: "s_0123456789abcdef0123456789abcdef",
              agent: "ops",
              run: "r0123456789abcdef0123456789abcdef",
              hops: 2,
            },
            at,
          },
        },
      ],
    };
    net = stubFetch({
      "GET /api/v1/sessions/th-0123456789abcdef?view=thread": () => sent,
      "GET /api/v1/projects/Globex/agents": () => ({
        version: 1,
        available: { all: true, names: [] },
        homes: [],
        default_resolved: null,
      }),
    });
    render(
      <ThreadRoom
        id="th-0123456789abcdef"
        me="ana"
        initial={sent}
        tick={0}
        agents={[helper]}
        projects={tree}
        root={null}
        workspaceName="Acme"
        canRun
        onOpenChannel={() => {}}
        onChanged={() => {}}
      />,
    );
    const fromBen = await screen.findByRole("article", { name: "Message from Ben" });
    const link = within(fromBen).getByRole("link", { name: words.fromSession("ops") });
    assert.match(link.getAttribute("href") ?? "", /s_0123456789abcdef0123456789abcdef$/);
    assert.equal(
      screen.queryAllByText(words.fromSession("ops")).length,
      1,
      "only the message from another session says so",
    );
  } finally {
    restore();
  }
});

/** The brand mark an element draws, by its path: the GitHub mark, the Slack mark, or neither. */
function brandOf(el: Element | null): "github" | "slack" | "" {
  const d = el?.querySelector("svg path")?.getAttribute("d") ?? "";
  const pathOf = (html: string) => /<path d="([^"]+)"/.exec(html)?.[1];
  if (d && d === pathOf(renderToStaticMarkup(<GitHubIcon />))) return "github";
  if (d && d === pathOf(renderToStaticMarkup(<SlackIcon />))) return "slack";
  return "";
}

test("a session from a GitHub pull request or issue says so with GitHub's mark, never Slack's, and links back to it", async () => {
  // A GitHub session is on its client's surface too (internal/platform/github_sessions.go):
  // the repository as its channel and the item as its ts, with the item as its session's parent.
  const cases = [
    {
      parent: "github://urmzd/openlearn/pull/68",
      surface: { client: "github-acme", channel: "urmzd/openlearn", ts: "pull/68" },
      label: "urmzd/openlearn PR #68",
      url: "https://github.com/urmzd/openlearn/pull/68",
    },
    {
      parent: "github://urmzd/openlearn/issues/7",
      surface: { client: "github-acme", channel: "urmzd/openlearn", ts: "issues/7" },
      label: "urmzd/openlearn issue #7",
      url: "https://github.com/urmzd/openlearn/issues/7",
    },
  ];
  const restore = stubEventSource();
  try {
    for (const c of cases) {
      const github: ThreadPage = {
        ...page,
        thread: {
          ...page.thread,
          visibility: "private",
          surface: c.surface,
          session: { agent: "helper", parent: c.parent },
        },
      };
      net = stubFetch({
        "GET /api/v1/sessions/th-0123456789abcdef?view=thread": () => github,
        "GET /api/v1/projects/Globex/agents": () => ({
          version: 1,
          available: { all: true, names: [] },
          homes: [],
          default_resolved: null,
        }),
      });
      render(
        <ThreadRoom
          id="th-0123456789abcdef"
          me="ana"
          initial={github}
          tick={0}
          agents={[helper]}
          projects={tree}
          root={null}
          workspaceName="Acme"
          canRun
          onOpenChannel={() => {}}
          onChanged={() => {}}
        />,
      );
      const back = await screen.findByRole("link", {
        name: defaultCopy.trace.place.openIn("GitHub"),
      });
      assert.equal(back.getAttribute("href"), c.url);
      assert.equal(brandOf(back), "github", "the header's first icon is GitHub's mark");
      assert.equal(
        screen.queryByRole("link", { name: defaultCopy.trace.place.openIn("Slack") }),
        null,
        "a GitHub session offers no way to open it in Slack",
      );
      const place = screen.getByTestId("session-place");
      assert.match(place.textContent ?? "", new RegExp(c.label));
      assert.doesNotMatch(place.textContent ?? "", /Slack/);
      assert.equal(brandOf(place), "github", "the meta line names it by GitHub's mark");
      cleanup();
      net.restore();
      net = undefined;
    }
  } finally {
    restore();
  }
});

test("retained uploads remain visible on the author's and another reader's message", async () => {
  const restore = stubEventSource();
  try {
    const message = page.turns[0]?.message;
    assert.ok(message);
    const uploaded: ThreadPage = {
      ...page,
      turns: [
        {
          kind: "message",
          message: {
            ...message,
            text: "Inspect these files.",
            attachments: [
              { name: "capture.png", media_type: "image/png" },
              { name: "capture.png", media_type: "image/png" },
              {
                alt: "Meeting recording",
                media_type: "audio/wav",
                unread: "Audio is not supported by this model",
              },
              { media_type: "application/pdf" },
            ],
          },
        },
      ],
    };
    for (const me of ["ana", "ben"]) {
      net = stubFetch({
        "GET /api/v1/sessions/th-0123456789abcdef?view=thread": () => uploaded,
      });
      const view = render(
        <ThreadRoom
          id="th-0123456789abcdef"
          me={me}
          initial={uploaded}
          tick={0}
          agents={[helper]}
          projects={tree}
          root={null}
          workspaceName="Acme"
          canRun={false}
          onOpenChannel={() => {}}
          onChanged={() => {}}
        />,
      );
      const message = await screen.findByRole("article", { name: "Message from Ana" });
      assert.equal(message.dataset.side, me === "ana" ? "mine" : "theirs");
      const uploads = within(message).getByRole("list", { name: defaultCopy.details.used.uploads });
      assert.equal(within(uploads).getAllByRole("listitem").length, 4);
      assert.equal(within(uploads).getAllByText("capture.png").length, 2);
      assert.ok(within(uploads).getByText("Meeting recording"));
      assert.ok(within(uploads).getByText("application/pdf"));
      assert.equal(within(uploads).queryByRole("link"), null, "no download route is invented");
      assert.ok(within(uploads).getByTitle("Audio is not supported by this model"));
      view.unmount();
    }
  } finally {
    restore();
  }
});

test("a run a message in the room answered is read from its journal, so its question shows though turns came after it", async () => {
  const restore = stubEventSource();
  view = stubOnView();
  try {
    const answeredBy: ThreadTurn = {
      kind: "message",
      message: {
        id: "m-2",
        thread: "th-0123456789abcdef",
        by: "priya",
        name: "Priya",
        text: "Only the duplicated line.",
        mentions: [],
        via: "console",
        answers: { run: "r1", question: "q1" },
        at,
      },
    };
    const later: ThreadPage = { ...page, turns: [...page.turns, answeredBy] };
    net = stubFetch({
      "GET /api/v1/sessions/th-0123456789abcdef?view=thread": () => later,
      "GET /api/v1/projects/Globex/agents": () => ({
        version: 1,
        available: { all: true, names: [] },
        homes: [],
        default_resolved: null,
      }),
      "GET /api/v1/runs/r1/events": () => ({ events: [] }),
    });
    render(
      <ThreadRoom
        id="th-0123456789abcdef"
        me="ana"
        initial={later}
        tick={0}
        agents={[helper]}
        projects={tree}
        root={null}
        workspaceName="Acme"
        canRun
        onOpenChannel={() => {}}
        onChanged={() => {}}
      />,
    );
    await screen.findByText("Only the duplicated line.");
    await waitFor(() =>
      assert.ok(
        net?.seen.some((r) => r.path === "/api/v1/runs/r1/events"),
        "the answered run's journal is read",
      ),
    );
  } finally {
    restore();
  }
});

test("a channel of a project the reader may not see reads as the project's own page does: no channel, no threads, no composer", async () => {
  // Initech is members only and the reader is not one: every read of it
  // answers 404, which stubFetch gives a route it was not told.
  net = stubFetch({ "GET /api/v1/people": () => ({ people: [], next: null }) });
  let back = 0;
  render(
    <ChannelPage
      project="Initech"
      channel="general"
      tick={0}
      agents={[helper]}
      projects={tree}
      root={null}
      workspaceName="Acme"
      canRun
      onOpenProject={() => {}}
      onOpenProjects={() => back++}
      onOpenThread={() => {}}
    />,
  );
  assert.ok(
    await screen.findByRole("heading", { level: 1, name: defaultCopy.projects.missing("Initech") }),
  );
  assert.ok(screen.getByText(defaultCopy.projects.missingHint));
  assert.ok(!screen.queryByText("not found"));
  assert.ok(!screen.queryByText(words.channel("general")));
  assert.ok(!screen.queryByPlaceholderText(words.startThread));
  assert.ok(!screen.queryByText(words.startPrivate));
  assert.ok(!screen.queryByText(words.nobody));
  fireEvent.click(screen.getByRole("button", { name: defaultCopy.projects.allProjects }));
  assert.equal(back, 1);
});

test("a channel its project does not hold says so, and offers no composer", async () => {
  net = stubFetch({
    "GET /api/v1/projects/Globex/channels": () => ({
      channels: [
        {
          project: "Globex",
          name: "general",
          version: 1,
          created_at: at,
          updated_at: at,
          answers: { agent: "", from: "" },
        },
      ],
    }),
    "GET /api/v1/sessions?view=thread": () => ({ threads: [], next: null }),
    "GET /api/v1/projects/Globex/agents": () => ({
      version: 1,
      available: { all: true, names: [] },
      homes: [],
      default_resolved: null,
    }),
    "GET /api/v1/people": () => ({ people: [], next: null }),
  });
  let back = 0;
  render(
    <ChannelPage
      project="Globex"
      channel="renewals"
      tick={0}
      agents={[helper]}
      projects={tree}
      root={null}
      workspaceName="Acme"
      canRun
      onOpenProject={() => back++}
      onOpenProjects={() => {}}
      onOpenThread={() => {}}
    />,
  );
  assert.ok(await screen.findByRole("heading", { level: 1, name: words.missingChannel }));
  assert.ok(
    screen.getByText(
      "This project has no channel named #renewals. Its Channels tab lists the ones it has.",
    ),
  );
  assert.ok(!screen.queryByPlaceholderText(words.startThread));
  fireEvent.click(screen.getByRole("button", { name: "Globex" }));
  assert.equal(back, 1);
});

/** A private conversation of one untagged message: Ana's, in Globex, with no run yet. */
const mine: ThreadPage = {
  thread: {
    ...page.thread,
    id: "th-00000000000000aa",
    channel: "general",
    visibility: "private",
    participants: [{ kind: "person", name: "ana", owner: true, at }],
  },
  turns: [
    {
      kind: "message",
      message: {
        id: "m-1",
        thread: "th-00000000000000aa",
        by: "ana",
        name: "Ana",
        text: "thinking out loud about the renewal",
        mentions: [],
        via: "console",
        at,
      },
    },
  ],
  next: null,
  answers: { agent: "", from: "" },
};

/** A private conversation whose Share dialog opens and closes at its address, as App keeps it. */
function Sharing({
  initial,
  onShared,
}: {
  initial: ThreadPage;
  onShared?: (open: boolean) => void;
}) {
  const [open, setOpen] = useState(false);
  return (
    <ThreadRoom
      id={initial.thread.id}
      me="ana"
      initial={initial}
      tick={0}
      agents={[helper]}
      projects={tree}
      root={null}
      workspaceName="Acme"
      canRun
      sharing={open}
      onSharing={(next) => {
        setOpen(next);
        onShared?.(next);
      }}
      onOpenChannel={() => {}}
      onChanged={() => {}}
    />
  );
}

const people = {
  people: [
    { subject: "00u-dana", name: "Dana Scully", handle: "dana", picture: null },
    { subject: "ana", name: "Ana", handle: "ana", picture: null },
  ],
};

test("/ offers the project's skills as commands, $ opens nothing, and @kind: completes a role kind's items but never @skill:; Tab picks and Escape closes", async () => {
  net = stubFetch({
    "GET /api/v1/sessions/th-00000000000000aa?view=thread": () => mine,
    "GET /api/v1/projects/Globex/agents": () => ({
      version: 1,
      available: { all: true, names: [] },
      homes: [],
      default_resolved: null,
    }),
    "GET /api/v1/people": () => ({ people: [], next: null }),
    "GET /api/v1/skills": () => ({
      skills: [
        { name: "review", description: "Reviews a change", argument_hint: "<pr>", from: "" },
        { name: "triage", description: "Sorts issues", argument_hint: "", from: "Globex" },
      ],
    }),
    "GET /api/v1/mentions": (_, q) =>
      q.get("kind") === "team"
        ? {
            items: [{ name: "sre" }, { name: "support", description: "Support team" }].filter((i) =>
              i.name.startsWith(q.get("q") ?? ""),
            ),
          }
        : {
            kinds: [
              { kind: "sme", title: "Experts", resolves: "experts" },
              { kind: "skill", title: "Skills", resolves: "skills" },
              { kind: "team", title: "Teams", resolves: "role" },
            ],
          },
  });
  render(<Sharing initial={mine} />);
  const box = (await screen.findByPlaceholderText(words.message)) as HTMLTextAreaElement;
  await waitFor(() =>
    assert.ok(net?.seen.some((s) => s.path.startsWith("/api/v1/skills?project=Globex"))),
  );
  await waitFor(() =>
    assert.ok(net?.seen.some((s) => s.path.startsWith("/api/v1/mentions?project=Globex"))),
  );

  // / offers skills alone, as commands.
  fireEvent.change(box, { target: { value: "@helper /" } });
  let list = await screen.findByRole("listbox", { name: defaultCopy.threads.commands });
  await waitFor(() =>
    assert.ok(
      list.textContent?.includes("/review") && list.textContent.includes("/triage"),
      list.textContent ?? "",
    ),
  );
  assert.ok(!list.textContent?.includes("@helper"), list.textContent ?? "");
  fireEvent.change(box, { target: { value: "@helper /tr" } });
  fireEvent.keyDown(box, { key: "Tab" });
  await waitFor(() => assert.equal(box.value, "@helper /triage "));
  assert.equal(screen.queryByRole("listbox"), null);

  // $ is no trigger.
  fireEvent.change(box, { target: { value: "@helper $" } });
  assert.equal(screen.queryByRole("listbox"), null);

  // @ never offers skills or @skill:, but a role kind completes its items.
  fireEvent.change(box, { target: { value: "@" } });
  list = await screen.findByRole("listbox");
  await waitFor(() => assert.ok(list.textContent?.includes("@team:"), list.textContent ?? ""));
  assert.ok(!list.textContent?.includes("skill"), list.textContent ?? "");
  assert.ok(!list.textContent?.includes("review"), list.textContent ?? "");
  fireEvent.change(box, { target: { value: "@te" } });
  fireEvent.keyDown(box, { key: "Tab" });
  await waitFor(() => assert.equal(box.value, "@team:"));
  await waitFor(() =>
    assert.ok(
      net?.seen.some((s) => s.path.includes("kind=team")),
      JSON.stringify(net?.seen.map((s) => s.path)),
    ),
  );
  list = await screen.findByRole("listbox");
  await waitFor(() =>
    assert.ok(list.textContent?.includes("@team:support"), list.textContent ?? ""),
  );
  fireEvent.keyDown(box, { key: "ArrowDown" });
  fireEvent.keyDown(box, { key: "Tab" });
  await waitFor(() => assert.equal(box.value, "@team:support "));

  // Escape closes the list and leaves the words.
  fireEvent.change(box, { target: { value: "@he" } });
  await screen.findByRole("listbox");
  fireEvent.keyDown(box, { key: "Escape" });
  assert.equal(screen.queryByRole("listbox"), null);
  assert.equal(box.value, "@he");
});

test("a message that tags an agent starts its run, shown with the agent's answer, after messages that started nothing", async () => {
  const restore = stubEventSource();
  try {
    const asked = {
      id: "m-2",
      thread: "th-00000000000000aa",
      by: "ana",
      name: "Ana",
      text: "@helper what do you make of it?",
      mentions: [{ kind: "agent" as const, name: "helper", run: "r2" }],
      via: "console",
      at,
    };
    const run = {
      id: "r2",
      agent: "helper",
      status: "running",
      text: asked.text,
      message: "m-2",
      prev: "m-2",
      thread: "th-00000000000000aa",
      calls: 0,
      created_at: at,
      updated_at: at,
    } as never;
    net = stubFetch({
      "GET /api/v1/sessions/th-00000000000000aa?view=thread": () => mine,
      "GET /api/v1/projects/Globex/agents": () => ({
        version: 1,
        available: { all: true, names: [] },
        homes: [],
        default_resolved: null,
      }),
      "POST /api/v1/sessions/th-00000000000000aa/messages?view=thread": () => ({
        thread: mine.thread,
        message: asked,
        runs: [run],
        notified: [],
        refused: [],
        rule: "tagged",
      }),
      "GET /api/v1/runs/r2/events": () => ({ events: [] }),
    });
    render(<Sharing initial={mine} />);
    const box = (await screen.findByPlaceholderText(words.message)) as HTMLTextAreaElement;
    assert.equal(
      screen.queryAllByRole("article", { name: /^Answered by/ }).length,
      0,
      "the untagged message started nothing",
    );
    fireEvent.change(box, { target: { value: asked.text } });
    fireEvent.keyDown(box, { key: "Enter" });
    assert.ok(await screen.findByRole("article", { name: "Answered by Helper" }));
    // Both messages are there: the one that started nothing, then the one that tagged helper.
    assert.equal(screen.getAllByRole("article", { name: "Message from Ana" }).length, 2);
  } finally {
    // Unmounted before the stream goes, so no live run opens one after it.
    cleanup();
    restore();
  }
});

test("Share at the top of a private conversation moves it into a project's channel and adds people, then shows it shared", async () => {
  const opened: boolean[] = [];
  const shared: ThreadPage = {
    ...mine,
    thread: {
      ...mine.thread,
      project: "Initech",
      channel: "general",
      visibility: "shared",
      participants: [...mine.thread.participants, { kind: "person", name: "dana", at }],
    },
  };
  net = stubFetch({
    "GET /api/v1/sessions/th-00000000000000aa?view=thread": () => mine,
    "GET /api/v1/projects/Globex/agents": () => ({
      version: 1,
      available: { all: true, names: [] },
      homes: [],
      default_resolved: null,
    }),
    "GET /api/v1/projects/Initech/agents": () => ({
      version: 1,
      available: { all: true, names: [] },
      homes: [],
      default_resolved: null,
    }),
    "GET /api/v1/projects/Globex/channels": () => ({
      channels: [
        {
          project: "Globex",
          name: "general",
          version: 1,
          created_at: at,
          updated_at: at,
          answers: { agent: "", from: "" },
        },
      ],
    }),
    "GET /api/v1/projects/Initech/channels": () => ({
      channels: ["general", "deals"].map((name) => ({
        project: "Initech",
        name,
        version: 1,
        created_at: at,
        updated_at: at,
        answers: { agent: "", from: "" },
      })),
    }),
    "GET /api/v1/people": () => people,
    "GET /api/v1/sessions/th-00000000000000aa/placement": (_body, query) => ({
      thread: mine.thread.id,
      project: query.get("project"),
      channel: query.get("channel"),
      audience: "Initech members",
      runs: 0,
      workspace_files: 0,
      token: "empty-conversation-token",
      exclusions: [],
    }),
    "POST /api/v1/sessions/th-00000000000000aa/share": () => ({ ...shared, not_added: [] }),
  });
  render(<Sharing initial={mine} onShared={(o) => opened.push(o)} />);
  // Private needs no word: Share at the top says it is not shared yet.
  await screen.findByRole("heading", { level: 1 });
  assert.ok(!screen.queryByText(words.private), "no Private word");
  // Share sits at the top, not under the chat bar.
  const actions = sessionMenu();
  assert.ok(actions.closest("header"), "Session actions are in the header");
  fireEvent.click(actions);
  const share = await screen.findByRole("menuitem", { name: words.share });
  fireEvent.click(share);
  const dialog = await screen.findByRole("dialog", { name: defaultCopy.conversation.people });
  const project = within(dialog).getByLabelText(words.shareProject) as HTMLSelectElement;
  assert.equal(project.value, "Globex");
  assert.equal(project.disabled, false, "no agent has run here, so the project may change");
  fireEvent.change(project, { target: { value: "Initech" } });
  const channel = within(dialog).getByLabelText(words.shareChannel) as HTMLSelectElement;
  await waitFor(() => assert.ok([...channel.options].some((o) => o.value === "deals")));
  assert.equal(channel.value, "general", "general is the default");

  // People are completed as they are typed, never the person sharing.
  const who = within(dialog).getByRole("combobox", { name: words.shareAdd }) as HTMLInputElement;
  fireEvent.change(who, { target: { value: "a" } });
  const found = await within(dialog).findByRole("listbox");
  await waitFor(() => assert.ok(found.textContent?.includes("@dana"), found.textContent ?? ""));
  assert.ok(!found.textContent?.includes("@ana"), found.textContent ?? "");
  fireEvent.keyDown(who, { key: "Tab" });
  assert.ok(await within(dialog).findByRole("button", { name: words.shareRemove("dana") }));

  fireEvent.click(within(dialog).getByRole("button", { name: words.share }));
  await waitFor(() => assert.ok(net?.seen.some((s) => s.method === "POST")));
  const sent = net?.seen.find((s) => s.method === "POST");
  assert.equal(sent?.path, "/api/v1/sessions/th-00000000000000aa/share");
  assert.deepEqual(sent?.body, {
    project: "Initech",
    channel: "general",
    add: ["dana"],
    placement_token: "empty-conversation-token",
  });
  // Shared, it says where, and offers no Share.
  assert.ok(await screen.findByRole("button", { name: words.sharedIn("Initech", "general") }));
  assert.equal(screen.queryByRole("dialog"), null);
  assert.equal(screen.queryByRole("button", { name: words.share }), null);
  assert.deepEqual(opened, [true, false]);
  assert.ok(screen.getByText(words.sharedTold(["dana"])));
});

test("completed work requires destination review, and an unseen run refresh invalidates the old review", async () => {
  const ran: ThreadPage = { ...mine, turns: [...mine.turns, page.turns[1] as ThreadTurn] };
  net = stubFetch({
    "GET /api/v1/sessions/th-00000000000000aa?view=thread": () => ran,
    "GET /api/v1/projects/Globex/agents": () => ({
      version: 1,
      available: { all: true, names: [] },
      homes: [],
      default_resolved: null,
    }),
    "GET /api/v1/projects/Globex/channels": () => ({ channels: [] }),
    "GET /api/v1/projects/Initech/channels": () => ({ channels: [] }),
    "GET /api/v1/runs/r1/events": () => ({ events: [] }),
    "GET /api/v1/sessions/th-00000000000000aa/placement": () => ({
      thread: mine.thread.id,
      project: "Globex",
      channel: "renewals",
      audience: "Globex members",
      runs: 1,
      token: "review-token",
      exclusions: [],
    }),
    "POST /api/v1/sessions/th-00000000000000aa/share": () => ({
      ...ran,
      thread: { ...ran.thread, visibility: "shared" },
      not_added: [],
    }),
  });
  render(<Sharing initial={ran} />);
  fireEvent.click(await findSessionMenu());
  fireEvent.click(await screen.findByRole("menuitem", { name: words.share }));
  let dialog = await screen.findByRole("dialog", { name: defaultCopy.conversation.people });
  const fixed = within(dialog).getByLabelText(
    new RegExp(`^${words.shareProject}`),
  ) as HTMLSelectElement;
  assert.equal(fixed.disabled, false);
  const publish = within(dialog).getByRole("button", { name: words.share }) as HTMLButtonElement;
  assert.equal(publish.disabled, true);
  fireEvent.click(await within(dialog).findByRole("checkbox", { name: words.placementReview }));
  assert.equal(publish.disabled, false);
  fireEvent.click(publish);
  await waitFor(() => assert.ok(net?.seen.some((request) => request.method === "POST")));
  assert.equal(
    (net?.seen.find((request) => request.method === "POST")?.body as { placement_token: string })
      .placement_token,
    "review-token",
  );
  cleanup();
  net?.restore();

  // A run the page has not read yet invalidates the snapshot and needs a fresh review.
  let placementReads = 0;
  let shares = 0;
  net = stubFetch({
    "GET /api/v1/sessions/th-00000000000000aa?view=thread": () => mine,
    "GET /api/v1/projects/Globex/agents": () => ({
      version: 1,
      available: { all: true, names: [] },
      homes: [],
      default_resolved: null,
    }),
    "GET /api/v1/projects/Globex/channels": () => ({ channels: [] }),
    "GET /api/v1/projects/Initech/channels": () => ({ channels: [] }),
    "GET /api/v1/sessions/th-00000000000000aa/placement": (_body, query) => ({
      thread: mine.thread.id,
      project: query.get("project"),
      channel: query.get("channel"),
      audience: "Initech members",
      runs: shares > 0 ? 1 : 0,
      workspace_files: 0,
      token: `unseen-run-${++placementReads}`,
      exclusions: [],
    }),
    "POST /api/v1/sessions/th-00000000000000aa/share": () => {
      shares++;
      return new Response(JSON.stringify({ error: "placement changed" }), {
        status: 409,
      });
    },
  });
  render(<Sharing initial={mine} />);
  fireEvent.click(await findSessionMenu());
  fireEvent.click(await screen.findByRole("menuitem", { name: words.share }));
  dialog = await screen.findByRole("dialog", { name: defaultCopy.conversation.people });
  fireEvent.change(within(dialog).getByLabelText(words.shareProject), {
    target: { value: "Initech" },
  });
  const save = within(dialog).getByRole("button", { name: words.share }) as HTMLButtonElement;
  await waitFor(() => assert.equal(save.disabled, false));
  const readsBeforeShare = placementReads;
  fireEvent.click(save);
  assert.ok(await within(dialog).findByText(words.placementChanged));
  await waitFor(() => assert.ok(placementReads > readsBeforeShare));
  const review = await within(dialog).findByRole("checkbox", { name: words.placementReview });
  assert.equal((review as HTMLInputElement).checked, false);
  assert.equal(save.disabled, true);
  assert.equal(shares, 1);
  // The selected destination remains editable for a new review.
  const moved = within(dialog).getByLabelText(
    new RegExp(`^${words.shareProject}`),
  ) as HTMLSelectElement;
  assert.equal(moved.value, "Initech");
  assert.equal(moved.disabled, false);
  // Still not shared: the dialog stays open for an explicit new decision.
  assert.ok(dialog.isConnected, "the dialog stays open");
});

test("scratch-only sharing waits for the file audience preview, sends its token, and requires fresh consent after files change", async () => {
  let resolvePreview: ((value: unknown) => void) | undefined;
  let previewReads = 0;
  const publications: unknown[] = [];
  const shared: ThreadPage = { ...mine, thread: { ...mine.thread, visibility: "shared" } };
  const preview = (files: number, token: string) => ({
    thread: mine.thread.id,
    project: "Globex",
    channel: "general",
    audience: "Globex members",
    runs: 0,
    workspace_files: files,
    token,
    exclusions: [],
  });
  net = stubFetch({
    "GET /api/v1/projects/Globex/channels": () => ({ channels: [] }),
    "GET /api/v1/sessions/th-00000000000000aa/placement": () => {
      previewReads++;
      return previewReads === 1
        ? new Promise((resolve) => {
            resolvePreview = resolve;
          })
        : preview(3, "scratch-three-files");
    },
    "POST /api/v1/sessions/th-00000000000000aa/share": (body) => {
      publications.push(body);
      return publications.length === 1
        ? Response.json({ error: "placement changed" }, { status: 409 })
        : { ...shared, not_added: [] };
    },
  });
  const accepted: ThreadPage[] = [];
  render(
    <ShareDialog
      thread={mine.thread}
      hasRuns={false}
      projects={tree}
      workspaceName="Acme"
      me="ana"
      onShared={(next) => accepted.push(next)}
      onClose={() => {}}
    />,
  );
  const dialog = await screen.findByRole("dialog", { name: defaultCopy.conversation.people });
  const publish = within(dialog).getByRole("button", { name: words.share }) as HTMLButtonElement;
  assert.equal(publish.disabled, true, "Unread scratch files cannot be shared before the preview");
  await waitFor(() => assert.ok(resolvePreview));
  fireEvent.click(publish);
  assert.deepEqual(publications, []);
  resolvePreview?.(preview(2, "scratch-two-files"));
  assert.ok(await within(dialog).findByText(defaultCopy.workspaceFiles.sharingFiles(2)));
  const review = within(dialog).getByRole("checkbox", {
    name: words.placementReview,
  }) as HTMLInputElement;
  assert.equal(review.checked, false);
  assert.equal(publish.disabled, true);
  fireEvent.click(review);
  assert.equal(publish.disabled, false);
  fireEvent.click(publish);
  assert.ok(await within(dialog).findByText(words.placementChanged));
  assert.ok(await within(dialog).findByText(defaultCopy.workspaceFiles.sharingFiles(3)));
  const freshReview = within(dialog).getByRole("checkbox", {
    name: words.placementReview,
  }) as HTMLInputElement;
  assert.equal(freshReview.checked, false, "A changed file snapshot invalidates earlier consent");
  assert.equal(publish.disabled, true);
  assert.deepEqual(accepted, []);
  assert.deepEqual(publications, [{ channel: "general", placement_token: "scratch-two-files" }]);
  fireEvent.click(freshReview);
  fireEvent.click(publish);
  await waitFor(() => assert.equal(accepted.length, 1));
  assert.deepEqual(publications, [
    { channel: "general", placement_token: "scratch-two-files" },
    { channel: "general", placement_token: "scratch-three-files" },
  ]);
  assert.equal(previewReads, 2);
});

test("an agent picked in a conversation's + menu is @mentioned in the box, never saved on the thread, and an answer an earlier selection routed says nothing of routing", async () => {
  const restore = stubEventSource();
  try {
    const routedRun = {
      id: "r3",
      agent: "helper",
      status: "completed",
      answer: "Renewal is on track.",
      text: "how is it going?",
      message: "m-1",
      prev: "m-1",
      thread: "th-00000000000000aa",
      calls: 0,
      routed: "all",
      created_at: at,
      updated_at: at,
    } as never;
    const saved = { ...mine.thread, agents: ["helper", "lead"], mode: "all" as const, version: 2 };
    const lead = {
      spec: { ...helper.spec, name: "lead", description: "Coordinates" },
      rev: 1,
    } as unknown as Revision;
    let current = mine;
    net = stubFetch({
      "GET /api/v1/sessions/th-00000000000000aa?view=thread": () => current,
      "GET /api/v1/projects/Globex/agents": () => ({
        version: 1,
        available: { all: true, names: [] },
        homes: [],
        default_resolved: null,
      }),
      "GET /api/v1/projects/Globex/channels": () => ({ channels: [] }),
      "PATCH /api/v1/sessions/th-00000000000000aa": () => saved,
      "GET /api/v1/runs/r3/events": () => ({ events: [] }),
    });
    render(
      <ThreadRoom
        id={mine.thread.id}
        me="ana"
        initial={mine}
        tick={0}
        agents={[helper, lead]}
        projects={tree}
        root={null}
        workspaceName="Acme"
        canRun
        onOpenChannel={() => {}}
        onChanged={() => {}}
      />,
    );
    fireEvent.click(await screen.findByRole("button", { name: defaultCopy.chat.plus }));
    const menu = await screen.findByRole("dialog", { name: defaultCopy.chat.menu });
    fireEvent.click(within(menu).getByRole("button", { name: /^Agents\b/ }));
    fireEvent.click(await within(menu).findByRole("checkbox", { name: /^helper/ }));
    const box = document.getElementById("composer-input") as HTMLTextAreaElement;
    assert.equal(box.value, "@helper ");
    assert.equal(
      within(menu)
        .getByRole("checkbox", { name: /^helper/ })
        .getAttribute("aria-checked"),
      "true",
    );
    // Deleting the words takes the agent off.
    fireEvent.change(box, { target: { value: "" } });
    assert.equal(
      within(menu)
        .getByRole("checkbox", { name: /^helper/ })
        .getAttribute("aria-checked"),
      "false",
    );
    assert.ok(!net?.seen.some((s) => s.method === "PUT"), "nothing is saved on the thread");
    cleanup();

    // Read back, the selection is the thread's, for everyone in it; a run its message did not tag was routed.
    const leadRun = {
      ...(routedRun as object),
      id: "r3b",
      agent: "lead",
      answer: "On track.",
    } as never;
    const routed: ThreadPage = {
      ...mine,
      thread: saved,
      turns: [...mine.turns, { kind: "run", run: routedRun }, { kind: "run", run: leadRun }],
    };
    current = routed;
    render(
      <ThreadRoom
        id={mine.thread.id}
        me="ana"
        initial={routed}
        tick={0}
        agents={[helper, lead]}
        projects={tree}
        root={null}
        workspaceName="Acme"
        canRun
        onOpenChannel={() => {}}
        onChanged={() => {}}
      />,
    );
    // The answer names its agent: no line says where the message was routed.
    await screen.findAllByRole("article", { name: /helper/i });
    assert.equal(screen.queryByText(/^Routed to /), null);
    // The composer picks no project: a session moves from its menu.
    assert.equal(screen.queryByRole("list", { name: defaultCopy.chat.selected }), null);
    cleanup();
  } finally {
    restore();
  }
});

test("someone added to a private conversation is not offered Share: its starter, or an owner of its project, publishes it", async () => {
  const added: ThreadPage = { ...mine, thread: { ...mine.thread, created_by: "ben" } };
  const member = tree.map((p) =>
    p.name === "Globex"
      ? { ...p, access: { role: "member" as const, from: "Globex", via: "*" } }
      : p,
  );
  net = stubFetch({
    "GET /api/v1/sessions/th-00000000000000aa?view=thread": () => added,
    "GET /api/v1/projects/Globex/agents": () => ({
      version: 1,
      available: { all: true, names: [] },
      homes: [],
      default_resolved: null,
    }),
  });
  render(
    <ThreadRoom
      id={added.thread.id}
      me="ana"
      initial={added}
      tick={0}
      agents={[helper]}
      projects={member}
      root={null}
      workspaceName="Acme"
      canRun
      sharing={false}
      onSharing={() => {}}
      onOpenChannel={() => {}}
      onChanged={() => {}}
    />,
  );
  // Private needs no word: Share at the top says it is not shared yet.
  await screen.findByRole("heading", { level: 1 });
  assert.ok(!screen.queryByText(words.private), "no Private word");
  assert.equal(screen.queryByRole("button", { name: words.share }), null);
  cleanup();
  // An owner of the project may.
  render(
    <ThreadRoom
      id={added.thread.id}
      me="ana"
      initial={added}
      tick={0}
      agents={[helper]}
      projects={tree}
      root={null}
      workspaceName="Acme"
      canRun
      sharing={false}
      onSharing={() => {}}
      onOpenChannel={() => {}}
      onChanged={() => {}}
    />,
  );
  fireEvent.click(await findSessionMenu());
  assert.ok(await screen.findByRole("menuitem", { name: words.share }));
});

/** A conversation's + selection, changed by two buttons, as the room's + menu changes it. */
function Mover({ th }: { th: ThreadPage["thread"] }) {
  const [problem, setProblem] = useState<string | null>(null);
  const { selection, select } = useThreadSelection(th.id, th, {
    saved: () => {},
    reread: () => {},
    problem: setProblem,
  });
  return (
    <>
      <p>{problem}</p>
      <button type="button" onClick={() => select({ ...selection, channel: "deals" })}>
        Deals
      </button>
      <button type="button" onClick={() => select({ ...selection, channel: "ops" })}>
        Ops
      </button>
    </>
  );
}

test("two quick moves of a conversation are saved one after the other, the second from the version the first answered, keeping the agents it selected before", async () => {
  let release: (() => void) | undefined;
  const puts: unknown[] = [];
  const th = { ...mine.thread, agents: ["helper"], mode: "all" as const };
  net = stubFetch({
    "PATCH /api/v1/sessions/th-00000000000000aa": (body) => {
      puts.push(body);
      const b = body as { version: number; channel: string };
      const answer = { ...th, channel: b.channel, version: b.version + 1 };
      // The first save is slow, so the second change is made while it is in flight.
      return puts.length === 1
        ? new Promise((resolve) => (release = () => resolve(answer)))
        : answer;
    },
  });
  render(<Mover th={th} />);
  fireEvent.click(screen.getByRole("button", { name: "Deals" }));
  fireEvent.click(screen.getByRole("button", { name: "Ops" }));
  await waitFor(() => assert.equal(puts.length, 1));
  release?.();
  await waitFor(() => assert.equal(puts.length, 2));
  assert.deepEqual(
    puts.map((p) => {
      const b = p as { version: number; channel: string; agents: string[]; mode?: string };
      return [b.version, b.channel, b.agents, b.mode];
    }),
    [
      [1, "deals", ["helper"], "all"],
      [2, "ops", ["helper"], "all"],
    ],
  );
});

test("the + menu checks the agents a draft mentions and mentions any number of them", async () => {
  const names = ["a1", "a2", "a3", "a4", "a5", "a6"];
  const picks: [string, boolean][] = [];
  const { rerender } = render(
    <PlusMenu
      agents={names.map((name) => ({ name }))}
      mentioned={["a1", "a2", "a3", "a4", "a5"]}
      onMention={(name) => picks.push([name, true])}
      onAttach={() => {}}
      onClose={() => {}}
    />,
  );
  fireEvent.click(screen.getByRole("button", { name: /^Agents\b/ }));
  const sixth = screen.getByRole("checkbox", { name: /^a6/ });
  assert.equal(sixth.getAttribute("aria-disabled"), null, "a sixth is offered");
  fireEvent.click(sixth);
  assert.deepEqual(picks, [["a6", true]]);
  rerender(
    <PlusMenu
      agents={names.map((name) => ({ name }))}
      mentioned={names}
      onMention={() => {}}
      onAttach={() => {}}
      onClose={() => {}}
    />,
  );
  assert.equal(
    screen.getAllByRole("checkbox").filter((c) => c.getAttribute("aria-checked") === "true").length,
    6,
  );
  cleanup();
  render(
    <SelectionChips selection={{ project: "Globex", channel: "general" }} onChange={() => {}} />,
  );
  assert.equal(screen.queryByRole("button", { name: /Each Decides|All of Them/ }), null);
});

test("someone added to a private conversation may change its agents, and the composer offers no project", async () => {
  const added: ThreadPage = { ...mine, thread: { ...mine.thread, created_by: "ben" } };
  const member = tree.map((p) =>
    p.name === "Globex"
      ? { ...p, access: { role: "member" as const, from: "Globex", via: "*" } }
      : p,
  );
  net = stubFetch({
    "GET /api/v1/sessions/th-00000000000000aa?view=thread": () => added,
    "GET /api/v1/projects/Globex/agents": () => ({
      version: 1,
      available: { all: true, names: [] },
      homes: [],
      default_resolved: null,
    }),
    "GET /api/v1/projects/Globex/channels": () => ({ channels: [] }),
  });
  render(
    <ThreadRoom
      id={added.thread.id}
      me="ana"
      initial={added}
      tick={0}
      agents={[helper]}
      projects={member}
      root={null}
      workspaceName="Acme"
      canRun
      onOpenChannel={() => {}}
      onChanged={() => {}}
    />,
  );
  fireEvent.click(await screen.findByRole("button", { name: defaultCopy.chat.plus }));
  const menu = await screen.findByRole("dialog", { name: defaultCopy.chat.menu });
  assert.equal(within(menu).queryByRole("button", { name: /project/i }), null);
  assert.equal(screen.queryByRole("button", { name: /^Select project:/ }), null);
  fireEvent.click(within(menu).getByRole("button", { name: /^Agents\b/ }));
  assert.equal(
    ((await within(menu).findByRole("checkbox", { name: /^helper/ })) as HTMLButtonElement)
      .disabled,
    false,
  );
});

test("an answer says why its agent joined, and never where a message was routed: the answer names its agent", async () => {
  const restore = stubEventSource();
  try {
    const run = (id: string, agent: string, extra: object) =>
      ({
        id,
        agent,
        status: "completed",
        answer: `${agent} answered.`,
        text: "q",
        message: "m-1",
        prev: "m-1",
        thread: "th-00000000000000aa",
        calls: 0,
        created_at: at,
        updated_at: at,
        ...extra,
      }) as never;
    // Nothing is selected now; one run was routed as one that joined, one as one of all, and one was tagged.
    const read: ThreadPage = {
      ...mine,
      turns: [
        ...mine.turns,
        {
          kind: "run",
          run: run("r4", "helper", {
            routed: "join",
            picked: "Joined on its own: matched renewals.",
          }),
        },
        { kind: "run", run: run("r5", "lead", { routed: "all" }) },
        { kind: "run", run: run("r6", "helper", {}) },
      ],
    };
    net = stubFetch({
      "GET /api/v1/sessions/th-00000000000000aa?view=thread": () => read,
      "GET /api/v1/projects/Globex/agents": () => ({
        version: 1,
        available: { all: true, names: [] },
        homes: [],
        default_resolved: null,
      }),
    });
    render(
      <ThreadRoom
        id={read.thread.id}
        me="ana"
        initial={read}
        tick={0}
        agents={[helper]}
        projects={tree}
        root={null}
        workspaceName="Acme"
        canRun
        onOpenChannel={() => {}}
        onChanged={() => {}}
      />,
    );
    assert.ok(await screen.findByText("Joined on its own: matched renewals."));
    assert.equal(screen.queryByText(/Routed to /), null, "no answer says where it was routed");
    cleanup();
  } finally {
    restore();
  }
});

test("what a post did names a refused tag as written, with its kind, and says why the selected agents did not all answer", () => {
  const message = {
    id: "m-9",
    thread: "t",
    by: "ana",
    name: "Ana",
    text: "@team:finance and $triage, please",
    mentions: [],
    via: "console",
    at,
  };
  const posted = (over: object) =>
    ({
      thread: mine.thread,
      message,
      runs: [],
      notified: [],
      refused: [],
      rule: "tagged",
      ...over,
    }) as never;
  assert.equal(
    postedLine(
      posted({ refused: [{ kind: "role", name: "finance", refused: "nobody holds it" }] }),
    ),
    "@team:finance: nobody holds it",
  );
  assert.equal(
    postedLine(
      posted({
        refused: [{ kind: "skill", name: "triage", refused: "there is no skill called triage" }],
      }),
    ),
    "$triage: there is no skill called triage",
  );
  assert.equal(
    postedLine(
      posted({
        rule: "routed",
        reason: "No selected agent could answer: lead is not available here.",
      }),
    ),
    "No selected agent could answer: lead is not available here.",
  );
  // An untagged message where nothing is selected says nothing.
  assert.equal(
    postedLine(posted({ rule: "untagged", reason: "Nothing runs until you tag an agent." })),
    "",
  );
});

test("Share preserves the selected channel and invalidates consent after a stale placement", async () => {
  const ran: ThreadPage = {
    ...mine,
    thread: { ...mine.thread, channel: "deals" },
    turns: [...mine.turns, page.turns[1] as ThreadTurn],
  };
  net = stubFetch({
    "GET /api/v1/sessions/th-00000000000000aa?view=thread": () => ran,
    "GET /api/v1/projects/Globex/agents": () => ({
      version: 1,
      available: { all: true, names: [] },
      homes: [],
      default_resolved: null,
    }),
    "GET /api/v1/projects/Globex/channels": () => ({
      channels: ["general", "deals"].map((name) => ({
        project: "Globex",
        name,
        version: 1,
        created_at: at,
        updated_at: at,
        answers: { agent: "", from: "" },
      })),
    }),
    "GET /api/v1/runs/r1/events": () => ({ events: [] }),
    "GET /api/v1/sessions/th-00000000000000aa/placement": () => ({
      thread: mine.thread.id,
      project: "Globex",
      channel: "deals",
      audience: "Globex members",
      runs: 1,
      token: "channel-token",
      exclusions: [],
    }),
    "POST /api/v1/sessions/th-00000000000000aa/share": () =>
      new Response(JSON.stringify({ error: "a conversation that has runs stays in its channel" }), {
        status: 409,
      }),
  });
  render(<Sharing initial={ran} />);
  fireEvent.click(await findSessionMenu());
  fireEvent.click(await screen.findByRole("menuitem", { name: words.share }));
  const dialog = await screen.findByRole("dialog", { name: defaultCopy.conversation.people });
  const channel = within(dialog).getByLabelText(words.shareChannel) as HTMLSelectElement;
  await waitFor(() => assert.equal(channel.value, "deals"));
  assert.equal(channel.disabled, false);
  fireEvent.click(await within(dialog).findByRole("checkbox", { name: words.placementReview }));
  fireEvent.click(within(dialog).getByRole("button", { name: words.share }));
  await waitFor(() => assert.ok(net?.seen.some((s) => s.method === "POST")));
  assert.deepEqual(net?.seen.find((s) => s.method === "POST")?.body, {
    channel: "deals",
    placement_token: "channel-token",
  });
  assert.ok(await within(dialog).findByText(words.placementChanged));
  assert.ok(!within(dialog).queryByText(/stays in its channel$/));
});

test("a move someone else beat says so in words and reads the conversation again", async () => {
  let reads = 0;
  net = stubFetch({
    "GET /api/v1/sessions/th-00000000000000aa?view=thread": () => {
      reads++;
      return { ...mine, thread: { ...mine.thread, version: 3 } };
    },
    "PATCH /api/v1/sessions/th-00000000000000aa": () =>
      new Response(
        JSON.stringify({
          error:
            'changed since it was read: "th-00000000000000aa" is at version 3, not 1; reload and try again',
        }),
        { status: 409 },
      ),
  });
  render(<Mover th={mine.thread} />);
  fireEvent.click(screen.getByRole("button", { name: "Deals" }));
  assert.ok(await screen.findByText(words.changedMeanwhile));
  assert.ok(!screen.queryByText(/version 3/));
  await waitFor(() => assert.ok(reads >= 1, "the conversation is read again"));
});

test("an answer routed to the one agent a message went to has no routing line", async () => {
  const restore = stubEventSource();
  try {
    const lone: ThreadPage = {
      ...mine,
      turns: [
        ...mine.turns,
        {
          kind: "run",
          run: {
            id: "r7",
            agent: "helper",
            status: "completed",
            answer: "Done.",
            text: "q",
            message: "m-1",
            prev: "m-1",
            thread: "th-00000000000000aa",
            calls: 0,
            routed: "all",
            created_at: at,
            updated_at: at,
          } as never,
        },
      ],
    };
    net = stubFetch({
      "GET /api/v1/sessions/th-00000000000000aa?view=thread": () => lone,
      "GET /api/v1/projects/Globex/agents": () => ({
        version: 1,
        available: { all: true, names: [] },
        homes: [],
        default_resolved: null,
      }),
    });
    render(
      <ThreadRoom
        id={lone.thread.id}
        me="ana"
        initial={lone}
        tick={0}
        agents={[helper]}
        projects={tree}
        root={null}
        workspaceName="Acme"
        canRun
        onOpenChannel={() => {}}
        onChanged={() => {}}
      />,
    );
    await screen.findAllByRole("article", { name: /helper/i });
    assert.equal(screen.queryByText(/Routed to /), null);
    cleanup();
  } finally {
    restore();
  }
});

test("the + menu returns focus to Agents when leaving its pane, and has no Skills", async () => {
  net = stubFetch({
    "GET /api/v1/projects/Globex/channels": () => ({ channels: [] }),
  });
  render(
    <PlusMenu
      agents={[{ name: "helper" }, { name: "lead" }]}
      onAttach={() => {}}
      onClose={() => {}}
    />,
  );
  const menu = screen.getByRole("dialog", { name: defaultCopy.chat.menu });
  assert.equal(within(menu).queryByRole("button", { name: /^Skills\b/ }), null);
  const agents = within(menu).getByRole("button", { name: /^Agents\b/ });
  fireEvent.click(agents);
  const search = within(menu).getByRole("searchbox", { name: defaultCopy.chat.findAgent });
  search.focus();
  fireEvent.keyDown(search, { key: "ArrowDown" });
  assert.equal(document.activeElement?.textContent, "helper");
  fireEvent.keyDown(document.activeElement as Element, { key: "Escape" });
  await waitFor(() =>
    assert.equal(document.activeElement?.textContent?.startsWith("Agents"), true),
  );
  assert.ok(
    screen.getByRole("dialog", { name: defaultCopy.chat.menu }),
    "the root menu remains open",
  );
});

test("a mention kind that resolves to people never offers the person typing", async () => {
  net = stubFetch({
    "GET /api/v1/sessions/th-00000000000000aa?view=thread": () => mine,
    "GET /api/v1/projects/Globex/agents": () => ({
      version: 1,
      available: { all: true, names: [] },
      homes: [],
      default_resolved: null,
    }),
    "GET /api/v1/mentions": (_, q) =>
      q.get("kind") === "who"
        ? {
            items: [
              { name: "ana-s", description: "Ana" },
              { name: "dana", description: "Dana Scully" },
            ],
          }
        : { kinds: [{ kind: "who", title: "People", resolves: "people" }] },
    "GET /api/v1/people": () => ({
      people: [{ subject: "ana", name: "Ana", handle: "ana-s", picture: null }],
    }),
  });
  render(
    <ThreadRoom
      id={mine.thread.id}
      me="ana"
      initial={mine}
      tick={0}
      agents={[helper]}
      projects={tree}
      root={null}
      workspaceName="Acme"
      canRun
      onOpenChannel={() => {}}
      onChanged={() => {}}
    />,
  );
  const box = (await screen.findByPlaceholderText(words.message)) as HTMLTextAreaElement;
  await waitFor(() =>
    assert.ok(net?.seen.some((s) => s.path.startsWith("/api/v1/mentions?project="))),
  );
  fireEvent.change(box, { target: { value: "@who:" } });
  const list = await screen.findByRole("listbox");
  await waitFor(() => assert.ok(list.textContent?.includes("@who:dana"), list.textContent ?? ""));
  assert.ok(!list.textContent?.includes("@who:ana-s"), list.textContent ?? "");
});

test("a starter whose subject holds an address is known by their handle: Share and the move are theirs, and completion leaves them out", async () => {
  const pats: ThreadPage = {
    ...mine,
    thread: {
      ...mine.thread,
      created_by: "pat",
      participants: [{ kind: "person", name: "pat", owner: true, at }],
    },
  };
  const member = tree.map((p) =>
    p.name === "Globex"
      ? { ...p, access: { role: "member" as const, from: "Globex", via: "*" } }
      : p,
  );
  net = stubFetch({
    "GET /api/v1/sessions/th-00000000000000aa?view=thread": () => pats,
    "GET /api/v1/projects/Globex/agents": () => ({
      version: 1,
      available: { all: true, names: [] },
      homes: [],
      default_resolved: null,
    }),
    "GET /api/v1/projects/Globex/channels": () => ({ channels: [] }),
    // The directory leaves out a subject that holds an address.
    "GET /api/v1/people": () => ({
      people: [
        { handle: "pat", name: "Pat", picture: null },
        { subject: "00u-dana", handle: "dana", name: "Dana", picture: null },
      ],
    }),
  });
  render(
    <ThreadRoom
      id={pats.thread.id}
      me="tailscale:pat@example.com"
      handle="pat"
      initial={pats}
      tick={0}
      agents={[helper]}
      projects={member}
      root={null}
      workspaceName="Acme"
      canRun
      sharing={false}
      onSharing={() => {}}
      onOpenChannel={() => {}}
      onChanged={() => {}}
    />,
  );
  fireEvent.click(await findSessionMenu());
  assert.ok(await screen.findByRole("menuitem", { name: words.share }), "the starter may share it");
  fireEvent.click(screen.getByRole("button", { name: defaultCopy.chat.plus }));
  const menu = await screen.findByRole("dialog", { name: defaultCopy.chat.menu });
  fireEvent.click(within(menu).getByRole("button", { name: /^Agents\b/ }));
  assert.ok(!within(menu).queryByText(defaultCopy.chat.projectStarter), "the starter may move it");
  fireEvent.keyDown(menu, { key: "Escape" });
  const box = screen.getByPlaceholderText(words.message) as HTMLTextAreaElement;
  fireEvent.change(box, { target: { value: "@" } });
  const list = await screen.findByRole("listbox");
  await waitFor(() => assert.ok(list.textContent?.includes("@dana"), list.textContent ?? ""));
  assert.ok(!list.textContent?.includes("@pat"), list.textContent ?? "");
});

test("Share says who the platform did not add, and why, beside who was told", async () => {
  const people2 = {
    people: [
      { subject: "00u-dana", name: "Dana Scully", handle: "dana", picture: null },
      { subject: "00u-eve", name: "Eve", handle: "eve", picture: null },
    ],
  };
  const shared: ThreadPage = { ...mine, thread: { ...mine.thread, visibility: "shared" } };
  net = stubFetch({
    "GET /api/v1/sessions/th-00000000000000aa?view=thread": () => mine,
    "GET /api/v1/projects/Globex/agents": () => ({
      version: 1,
      available: { all: true, names: [] },
      homes: [],
      default_resolved: null,
    }),
    "GET /api/v1/projects/Globex/channels": () => ({ channels: [] }),
    "GET /api/v1/people": () => people2,
    "GET /api/v1/sessions/th-00000000000000aa/placement": () => ({
      thread: mine.thread.id,
      project: "Globex",
      channel: "general",
      audience: "Globex members",
      runs: 0,
      workspace_files: 0,
      token: "add-people-token",
      exclusions: [],
    }),
    "POST /api/v1/sessions/th-00000000000000aa/share": () => ({
      ...shared,
      not_added: [
        { handle: "eve", reason: "they cannot read this project, so they were not added" },
      ],
    }),
  });
  render(<Sharing initial={mine} />);
  fireEvent.click(await findSessionMenu());
  fireEvent.click(await screen.findByRole("menuitem", { name: words.share }));
  const dialog = await screen.findByRole("dialog", { name: defaultCopy.conversation.people });
  assert.ok(within(dialog).getByText(words.shareLede));
  const who = within(dialog).getByRole("combobox", { name: words.shareAdd }) as HTMLInputElement;
  for (const h of ["dana", "eve"]) {
    fireEvent.change(who, { target: { value: h } });
    const found = await within(dialog).findByRole("listbox");
    await waitFor(() => assert.ok(found.textContent?.includes(`@${h}`), found.textContent ?? ""));
    fireEvent.keyDown(who, { key: "Enter" });
    await within(dialog).findByRole("button", { name: words.shareRemove(h) });
  }
  fireEvent.click(within(dialog).getByRole("button", { name: words.share }));
  const note = await screen.findByText(
    `${words.sharedTold(["dana"])} ${words.notAdded(["eve"], [])}`,
  );
  assert.equal(
    note.textContent,
    "Shared. @dana was told in their inbox. @eve can't see this project, so wasn't added.",
  );
  assert.ok(!screen.queryByText(/they were not added/), "the server's words are not shown");
});

test("human and agent replies keep Copy in the same footer, and no Reply", async () => {
  room();
  for (const label of ["Message from Ana", "Helper message"]) {
    const message = await screen.findByRole("article", { name: label });
    const toolbar = within(message).getByRole("toolbar", { name: "Message actions" });
    assert.ok(within(toolbar).getByRole("button", { name: /Copy (message|answer)/ }));
    assert.equal(within(toolbar).queryByRole("button", { name: "Reply" }), null);
    assert.equal(message.querySelectorAll('[role="toolbar"]').length, 1);
  }
});

test("agent replies expose their recorded instant with the same accessible timestamp", async () => {
  room();
  const message = await screen.findByRole("article", { name: "Helper message" });
  const exact = new Date(at).toLocaleString(undefined, { dateStyle: "full", timeStyle: "long" });
  const time = within(message).getByRole("button", { name: words.posted(exact) });
  assert.equal(time.querySelector("time")?.dateTime, at);
  fireEvent.focus(time);
  assert.equal(within(message).getByRole("tooltip").textContent, exact);
  fireEvent.keyDown(time, { key: "Escape" });
  assert.equal(within(message).queryByRole("tooltip"), null);
});

function StopFixture() {
  const run = { ...page.turns[1]?.run, status: "running" } as NonNullable<ThreadTurn["run"]>;
  const stopped = useRunStop(run, true);
  return (
    <div>
      <output aria-label="Recorded status">{stopped.run.status}</output>
      <StoppableMark agent={run.agent} state="thinking" stop={stopped.stop}>
        <span>mark</span>
      </StoppableMark>
    </div>
  );
}

test("Stop on the agent's mark waits for the ledger, rather than inventing a stopped turn", async () => {
  let terminal = false;
  net = stubFetch({
    "POST /api/v1/runs/r1/stop": () => ({ ...page.turns[1]?.run, status: "running" }),
    "GET /api/v1/runs/r1": () => ({
      ...page.turns[1]?.run,
      status: terminal ? "stopped" : "running",
    }),
  });
  render(<StopFixture />);
  const agent = page.turns[1]?.run?.agent ?? "";
  fireEvent.click(screen.getByRole("button", { name: `Stop ${agent}` }));
  const stopping = await screen.findByRole("button", { name: `Stopping ${agent}` });
  assert.ok((stopping as HTMLButtonElement).disabled);
  assert.equal(screen.getByLabelText("Recorded status").textContent, "running");
  terminal = true;
  await waitFor(
    () => assert.equal(screen.getByLabelText("Recorded status").textContent, "stopped"),
    { timeout: 2000 },
  );
  assert.equal(screen.queryByRole("button", { name: /Stop/ }), null);
});

test("recorded outcomes lead with recommendations and Redirect prepares human intent without executing it", async () => {
  const initial: ThreadPage = {
    ...page,
    turns: page.turns.map((turn) =>
      turn.run
        ? {
            ...turn,
            run: {
              ...turn.run,
              outcome: {
                kind: "recommendation",
                summary: "Renew the agreement.",
                decisions: ["Keep the current term"],
                next_action: "Confirm the owner",
              },
              citations: [
                {
                  id: "[1]",
                  title: "Agreement",
                  url: "https://example.test/agreement",
                  snippet: "The source passage",
                },
              ],
            },
          }
        : turn,
    ),
  };
  room({}, initial);
  const message = await screen.findByRole("article", { name: "Helper message" });
  assert.ok(within(message).getByText("Recommendation"));
  assert.ok(within(message).getByText("Keep the current term"));
  assert.ok(within(message).getByText("Confirm the owner"));
  // One less frequent action sits in the row, with no menu.
  assert.equal(within(message).queryByRole("button", { name: "More actions" }), null);
  fireEvent.click(within(message).getByRole("button", { name: "Redirect" }));
  const composer = screen.getByLabelText("Message", {
    selector: "textarea",
  }) as HTMLTextAreaElement;
  assert.ok(composer.value.includes("@helper redirecting [this outcome]"));
  assert.ok(composer.value.endsWith("Please change direction: "));
  assert.equal(net?.seen.filter((call) => call.method === "POST").length, 0);
});

test("copying an answer puts its Markdown on the clipboard in one click, with no menu", async () => {
  const copied: string[] = [];
  const clipboard = Object.getOwnPropertyDescriptor(navigator, "clipboard");
  Object.defineProperty(navigator, "clipboard", {
    configurable: true,
    value: { writeText: async (text: string) => void copied.push(text) },
  });
  try {
    room();
    const answer = await screen.findByRole("article", { name: "Helper message" });
    const copy = within(answer).getByRole("button", { name: "Copy answer" });
    assert.equal(copy.getAttribute("aria-haspopup"), null);
    fireEvent.click(copy);
    assert.ok(await within(answer).findByText("Copied"));
    assert.equal(copied.length, 1);
    assert.ok((copied[0] ?? "").length > 0);
    assert.equal(screen.queryByRole("listbox"), null);
  } finally {
    if (clipboard) Object.defineProperty(navigator, "clipboard", clipboard);
    else delete (navigator as { clipboard?: unknown }).clipboard;
  }
});

test("private source history publishes only a reviewed summary and stale consent preserves the draft", async () => {
  let previews = 0;
  let published = "";
  let posts = 0;
  net = stubFetch({
    "GET /api/v1/projects/Globex/channels": () => ({ channels: [] }),
    "GET /api/v1/sessions/th-00000000000000aa/placement": () => ({
      thread: mine.thread.id,
      project: "Globex",
      channel: "general",
      audience: "Globex members",
      runs: 1,
      token: `review-${++previews}`,
      exclusions: ["Private source history stays private"],
      summary_required: true,
    }),
    "POST /api/v1/sessions/th-00000000000000aa/publication": () =>
      ++posts === 1
        ? new Response(JSON.stringify({ error: "placement changed" }), { status: 409 })
        : { ...mine.thread, id: "published-summary", visibility: "shared" },
  });
  render(
    <ShareDialog
      thread={mine.thread}
      hasRuns
      projects={tree}
      workspaceName="Acme"
      me="ana"
      onClose={() => {}}
      onShared={() => assert.fail("raw history must not publish")}
      onPublished={(thread) => {
        published = thread.id;
      }}
    />,
  );
  const dialog = screen.getByRole("dialog");
  const input = await within(dialog).findByLabelText(new RegExp(`^${words.publicationSummary}`));
  fireEvent.change(input, { target: { value: "Only the approved delivery date." } });
  fireEvent.click(within(dialog).getByRole("checkbox", { name: words.placementReview }));
  fireEvent.click(within(dialog).getByRole("button", { name: words.publishSummary }));
  assert.ok(await within(dialog).findByText(words.placementChanged));
  assert.equal((input as HTMLTextAreaElement).value, "Only the approved delivery date.");
  await waitFor(() => assert.ok(previews >= 2));
  assert.equal(
    (within(dialog).getByRole("button", { name: words.publishSummary }) as HTMLButtonElement)
      .disabled,
    true,
  );
  assert.equal(published, "");
  assert.equal(
    net.seen.some((request) => request.path.endsWith("/share")),
    false,
  );
  assert.deepEqual(net.seen.find((request) => request.method === "POST")?.body, {
    project: "Globex",
    channel: "general",
    summary: "Only the approved delivery date.",
    placement_token: "review-1",
  });
  fireEvent.click(await within(dialog).findByRole("checkbox", { name: words.placementReview }));
  fireEvent.click(within(dialog).getByRole("button", { name: words.publishSummary }));
  await waitFor(() => assert.equal(published, "published-summary"));
  assert.equal(net.seen.filter((request) => request.method === "POST").length, 2);
});

test("human and completed-agent messages offer Fork directly in their action rows", async () => {
  const points: string[] = [];
  net = stubFetch({
    [`GET /api/v1/sessions/${page.thread.id}?view=thread`]: () => page,
    "GET /api/v1/runs/r1/events": () => ({ events: [] }),
    "GET /api/v1/projects/Globex/agents": () => ({
      version: 1,
      available: { all: true, names: [] },
      homes: [],
      default_resolved: null,
    }),
  });
  render(
    <ThreadRoom
      id={page.thread.id}
      me="ana"
      initial={page}
      tick={0}
      agents={[helper]}
      projects={tree}
      root={null}
      workspaceName="Acme"
      canRun
      forkActions={{ onFork: (point) => points.push(point) }}
      onOpenChannel={() => {}}
      onChanged={() => {}}
    />,
  );
  const human = screen.getByRole("article", { name: "Message from Ana" });
  const actions = within(human).getByRole("toolbar", {
    name: defaultCopy.conversation.messageActions,
  });
  assert.ok(within(actions).getByRole("button", { name: defaultCopy.conversation.copyMessage }));
  assert.equal(within(actions).queryByRole("button", { name: "More message actions" }), null);
  fireEvent.click(within(actions).getByRole("button", { name: defaultCopy.forking.fromHere }));
  const agent = screen.getByRole("article", { name: "Answered by Helper" });
  assert.equal(within(agent).queryByRole("button", { name: "More message actions" }), null);
  fireEvent.click(within(agent).getByRole("button", { name: defaultCopy.forking.fromHere }));
  assert.deepEqual(points, ["m-1", "r1"]);
});

test("a read-only conversation archive presents saved context and exposes no composer or run action", async () => {
  const archive: ThreadPage = {
    ...page,
    thread: {
      ...page.thread,
      read_only: true,
      fork: {
        source_thread: "source-thread",
        through: "source-last",
        by: "ana",
        at,
        context: [{ kind: "person", by: "ana", name: "Ana", text: "Retained source decision", at }],
      },
    },
    turns: [],
  };
  net = stubFetch({
    [`GET /api/v1/sessions/${archive.thread.id}?view=thread`]: () => archive,
    "GET /api/v1/projects/Globex/agents": () => ({
      version: 1,
      available: { all: true, names: [] },
      homes: [],
      default_resolved: null,
    }),
  });
  render(
    <ThreadRoom
      id={archive.thread.id}
      me="ana"
      initial={archive}
      tick={0}
      agents={[helper]}
      projects={tree}
      root={null}
      workspaceName="Acme"
      canRun
      forkActions={{ onFork: () => assert.fail("archive cannot fork") }}
      onOpenChannel={() => {}}
      onChanged={() => {}}
    />,
  );
  assert.ok(await screen.findByText(defaultCopy.forking.archive));
  assert.ok(screen.getByText("Retained source decision"));
  assert.ok(!screen.queryByRole("textbox"));
  assert.ok(!screen.queryByRole("button", { name: defaultCopy.forking.fromHere }));
  assert.ok(!screen.queryByRole("button", { name: words.share }));
  assert.equal(
    net.seen.some((request) => request.method !== "GET"),
    false,
  );
});

test("multiple replies by the same agent each retain one accessible Copy footer", async () => {
  const followup = {
    kind: "message",
    message: { ...page.turns[0]!.message!, id: "m-2", text: "Who owns the next step?" },
  } as ThreadTurn;
  const secondRun = {
    kind: "run",
    run: {
      ...page.turns[1]!.run!,
      id: "r2",
      message: "m-2",
      prev: "m-2",
      answer: "Ana owns the next step.",
    },
  } as ThreadTurn;
  room(
    { "GET /api/v1/runs/r2/events": () => ({ events: [] }) },
    { ...page, turns: [...page.turns, followup, secondRun] },
  );
  const agents = await screen.findAllByRole("article", { name: "Helper message" });
  assert.equal(agents.length, 2);
  const humans = screen.getAllByRole("article", { name: "Message from Ana" });
  assert.equal(humans.length, 2);
  for (const message of [...humans, ...agents]) {
    const actions = within(message).getAllByRole("toolbar", {
      name: defaultCopy.conversation.messageActions,
    });
    assert.equal(actions.length, 1);
    assert.equal(
      within(actions[0]!).getAllByRole("button", { name: /^Copy (message|answer)/ }).length,
      1,
    );
    assert.equal(within(actions[0]!).queryByRole("button", { name: "Reply" }), null);
  }
});

for (const kind of ["conversation", "channel"] as const) {
  test(`the ${kind} composer writes a project skill typed with / without submitting the draft`, async () => {
    net = stubFetch({
      "GET /api/v1/sessions/th-00000000000000aa?view=thread": () => mine,
      "GET /api/v1/sessions?view=thread": () => ({ threads: [], next: null }),
      "GET /api/v1/projects/Globex/agents": () => ({
        version: 1,
        available: { all: true, names: [] },
        homes: [],
        default_resolved: null,
      }),
      "GET /api/v1/projects/Globex/channels": () => ({
        channels: [
          { name: "renewals", project: "Globex", version: 1, created_at: at, updated_at: at },
        ],
      }),
      "GET /api/v1/skills": () => ({
        skills: [
          { name: "review", description: "Review the change", argument_hint: "", from: "Globex" },
        ],
      }),
      "GET /api/v1/mentions": () => ({ kinds: [] }),
      "POST /api/v1/sessions/th-00000000000000aa/messages?view=thread": () => ({
        thread: mine.thread,
        message: {
          id: "skill-message",
          thread: mine.thread.id,
          by: "ana",
          text: "/review Keep this request.",
          mentions: [],
          via: "console",
          at,
        },
        runs: [],
        notified: [],
        refused: [],
        rule: "people",
      }),
      "POST /api/v1/sessions?view=thread": () => ({
        thread: { ...mine.thread, id: "skill-thread" },
        message: {
          id: "skill-message",
          thread: "skill-thread",
          by: "ana",
          text: "/review Keep this request.",
          mentions: [],
          via: "console",
          at,
        },
        runs: [],
        notified: [],
        refused: [],
        rule: "people",
      }),
    });
    if (kind === "conversation")
      render(
        <ThreadRoom
          id={mine.thread.id}
          me="ana"
          initial={mine}
          tick={0}
          agents={[helper]}
          projects={tree}
          root={null}
          workspaceName="Acme"
          canRun
          onOpenChannel={() => {}}
          onChanged={() => {}}
        />,
      );
    else
      render(
        <ChannelPage
          project="Globex"
          channel="renewals"
          tick={0}
          agents={[helper]}
          projects={tree}
          root={null}
          workspaceName="Acme"
          canRun
          onOpenProject={() => {}}
          onOpenProjects={() => {}}
          onOpenThread={() => {}}
        />,
      );
    const box = (await screen.findByPlaceholderText(
      kind === "conversation" ? words.message : words.startThread,
    )) as HTMLTextAreaElement;
    // A skill is typed: / opens its completion, and a pick writes it without sending.
    fireEvent.change(box, { target: { value: "/rev" } });
    await screen.findByRole("listbox", { name: defaultCopy.threads.commands });
    fireEvent.keyDown(box, { key: "Enter" });
    await waitFor(() => assert.equal(box.value, "/review "));
    assert.equal(net.seen.filter((request) => request.method === "POST").length, 0);
    fireEvent.change(box, { target: { value: "/review Keep this request." } });
    fireEvent.keyDown(box, { key: "Enter" });
    await waitFor(() =>
      assert.equal(net?.seen.filter((request) => request.method === "POST").length, 1),
    );
    const posted = net.seen.find((request) => request.method === "POST");
    assert.equal(
      posted?.path,
      kind === "conversation"
        ? `/api/v1/sessions/${mine.thread.id}/messages?view=thread`
        : "/api/v1/sessions?view=thread",
    );
    assert.equal((posted?.body as { text: string }).text, "/review Keep this request.");
  });
}

test("a stream of run state changes hears a run start and end, and none of its text", () => {
  const live = liveEventSource();
  try {
    const heard: string[] = [];
    const close = subscribe({ type: runStateTypes }, { onEvent: (e) => heard.push(e.type) });
    live.send({ run: "r9", agent: "helper", type: "run.started.v1" });
    live.send({ run: "r9", agent: "helper", type: "run.delta.text.v1", data: { text: "Hello" } });
    live.send({ run: "r9", agent: "helper", type: "run.completed.v1", data: { text: "Hello" } });
    close();
    assert.deepEqual(heard, ["run.started.v1", "run.completed.v1"]);
  } finally {
    live.restore();
  }
});

test("the journal is asked for each type prefix once", async () => {
  net = stubFetch({ "GET /api/v1/journal": () => ({ entries: [] }) });
  await api.journal({ window: "1h", type: ["run.completed.v1", "run.failed.v1"] });
  assert.equal(
    net.seen[0]?.path,
    "/api/v1/journal?window=1h&type=run.completed.v1&type=run.failed.v1",
  );
});

/**
 * An EventSource that keeps every source opened and its named listeners, so
 * a test can hand a conversation's stream a page.
 */
function roomEventSource() {
  const g = globalThis as { EventSource?: unknown };
  const real = g.EventSource;
  const open: {
    url: string;
    named: Map<string, (m: { data: string }) => void>;
    closed: boolean;
  }[] = [];
  g.EventSource = class {
    onopen: (() => void) | null = null;
    onerror: (() => void) | null = null;
    onmessage: ((m: { data: string }) => void) | null = null;
    me: (typeof open)[number];
    constructor(url: string) {
      this.me = { url, named: new Map(), closed: false };
      open.push(this.me);
    }
    addEventListener(name: string, fn: (m: { data: string }) => void) {
      this.me.named.set(name, fn);
    }
    close() {
      this.me.closed = true;
    }
  };
  return { open, restore: () => (g.EventSource = real) };
}

test("a conversation follows its own room, and a page reads its newest turns again", async () => {
  const es = roomEventSource();
  try {
    const newer: ThreadPage = {
      ...page,
      turns: [
        ...page.turns,
        {
          kind: "message",
          message: {
            id: "m-2",
            thread: "th-0123456789abcdef",
            by: "bo",
            name: "Bo",
            text: "Someone else in a large room said this.",
            mentions: [],
            via: "console",
            at,
          },
        },
      ],
    };
    let reads = 0;
    room({
      "GET /api/v1/sessions/th-0123456789abcdef?view=thread": () => (++reads > 1 ? newer : page),
    });
    await waitFor(() => assert.equal(reads, 1));
    const stream = es.open.find((s) => s.url.includes("thread="));
    assert.ok(stream, "the conversation opened its own stream");
    const query = new URL(stream.url, "http://localhost/").searchParams;
    assert.equal(query.get("thread"), "th-0123456789abcdef");
    assert.deepEqual(query.getAll("type"), [...runStateTypes]);
    // A page says how much happened, not what: the room reads its turns.
    act(() =>
      stream.named.get("page")?.({
        data: JSON.stringify({
          thread: "th-0123456789abcdef",
          seq: 1,
          messages: 1,
          events: 0,
          viewers: 900,
          from: at,
          through: at,
        }),
      }),
    );
    assert.ok(await screen.findByText("Someone else in a large room said this."));
    assert.equal(reads, 2);
    cleanup();
    assert.equal(stream.closed, true, "leaving the conversation closes its stream");
  } finally {
    es.restore();
  }
});

// A failed call to another agent in an answer, as the run's events record it.
function failedCall(runId: string, agent: string, brief: string) {
  const ev = (type: string, data: unknown, seq: number, time = at) => ({
    id: `${runId}-e${seq}`,
    source: "humagen:acme",
    type,
    channel: "humagen://acme",
    time,
    hops: 0,
    tenant: "acme",
    run: runId,
    seq,
    agent: "helper",
    version: "1.0.0",
    data,
  });
  return {
    events: [
      ev(
        "run.delta.tool.call.v1",
        { id: "t1", name: "call_agent", phase: "executing", arguments: { agent, brief } },
        1,
      ),
      ev(
        "run.delta.tool.done.v1",
        { id: "t1", name: "call_agent", error: "deploy failed: no access" },
        2,
      ),
    ],
    complete: true,
  };
}

const owned = (id: string, user: string, more: Record<string, unknown> = {}): ThreadTurn => ({
  kind: "run",
  run: {
    ...(page.turns[1] as unknown as { run: Record<string, unknown> }).run,
    id,
    actor: { id: user, user },
    ...more,
  } as never,
});

test("Retry on a failed call asks its own agent alone, for the person the run acted for, and Connect shows only to them", async () => {
  view = stubOnView();
  const brief = "Check CI, then ask @releaser to ship it.";
  const initial: ThreadPage = {
    ...page,
    turns: [
      page.turns[0] as ThreadTurn,
      owned("r1", "ana", { needs_connection: [{ provider: "github", name: "GitHub" }] }),
      owned("r2", "bo", { needs_connection: [{ provider: "github", name: "GitHub" }] }),
    ],
  };
  room(
    {
      "GET /api/v1/runs/r1/events": () => failedCall("r1", "deployer", brief),
      "GET /api/v1/runs/r2/events": () => failedCall("r2", "deployer", brief),
      "POST /api/v1/sessions/th-0123456789abcdef/messages?view=thread": () => ({
        thread: page.thread,
        message: { ...(page.turns[0] as unknown as { message: object }).message, id: "m-2" },
        runs: [],
        notified: [],
        refused: [],
        rule: "default",
      }),
    },
    initial,
  );
  const retryName = `${defaultCopy.conversation.callFailure.retry} Deployer`;
  // Ana's answer offers Retry and Connect; Bo's, read by Ana, offers neither.
  await waitFor(() => assert.equal(screen.getAllByTestId("call-failure").length, 2));
  assert.equal(screen.getAllByRole("button", { name: retryName }).length, 1);
  assert.equal(screen.getAllByTestId("connect-card").length, 1);
  fireEvent.click(screen.getByRole("button", { name: retryName }));
  await waitFor(() =>
    assert.ok(net?.seen.some((s) => s.method === "POST" && s.path.includes("/messages"))),
  );
  const posted = net?.seen.filter((s) => s.method === "POST" && s.path.includes("/messages"));
  assert.deepEqual(
    posted?.map((s) => [s.path, (s.body as { text: string }).text]),
    [
      [
        "/api/v1/sessions/th-0123456789abcdef/messages?view=thread",
        "@deployer Check CI, then ask releaser to ship it.",
      ],
    ],
  );
  net?.restore();
  net = undefined;
});

test("Share marks a channel restricted to its members, and says who reads it once chosen", async () => {
  net = stubFetch({
    "GET /api/v1/projects/Globex/channels": () => ({
      channels: [
        { project: "Globex", name: "general", version: 0, created_at: at, updated_at: at },
        {
          project: "Globex",
          name: "pricing",
          members: ["ana"],
          version: 1,
          created_at: at,
          updated_at: at,
        },
        { project: "Globex", name: "renewals", version: 1, created_at: at, updated_at: at },
      ],
    }),
    "GET /api/v1/sessions/th-00000000000000aa/placement": () => ({
      thread: mine.thread.id,
      project: "Globex",
      channel: "pricing",
      audience: "Only the destination channel's members",
      runs: 0,
      workspace_files: 0,
      token: "t",
      exclusions: [],
    }),
  });
  render(
    <ShareDialog
      thread={mine.thread}
      hasRuns={false}
      projects={tree}
      workspaceName="Acme"
      me="ana"
      onShared={() => {}}
      onClose={() => {}}
    />,
  );
  const dialog = await screen.findByRole("dialog", { name: defaultCopy.conversation.people });
  const option = await within(dialog).findByRole("option", {
    name: words.membersOnly(words.channel("pricing")),
  });
  assert.ok(within(dialog).getByRole("option", { name: words.channel("renewals") }));
  assert.equal(within(dialog).queryByText(words.shareLedeMembers), null);
  const select = option.closest("select") as HTMLSelectElement;
  fireEvent.change(select, { target: { value: "pricing" } });
  assert.ok(await within(dialog).findByText(words.shareLedeMembers));
  assert.equal(within(dialog).queryByText(words.shareLede), null);
});

test("an answer's journal is read when the answer comes on view, and not again when it is shown a second time", async () => {
  const restore = stubEventSource();
  view = stubOnView(false);
  try {
    const journal = failedCall("r-view", "writer", "Draft the renewal note");
    const withAnswer: ThreadPage = {
      ...page,
      turns: [page.turns[0] as ThreadTurn, owned("r-view", "ana")],
    };
    const reads = () =>
      net?.seen.filter((r) => r.path === "/api/v1/runs/r-view/events").length ?? 0;
    room({ "GET /api/v1/runs/r-view/events": () => journal }, withAnswer);
    const shown = () =>
      waitFor(() => {
        const el = document.getElementById("turn-r-view");
        assert.ok(el, "the answer is drawn");
        return el;
      });
    const answer = await shown();
    await new Promise((r) => setTimeout(r, 80));
    assert.equal(reads(), 0, "an answer that is not on view reads nothing");
    assert.equal(within(answer).queryByText(/Draft the renewal note/), null);
    // It comes on view: its journal is read once, and its steps are drawn.
    view.show(answer);
    await waitFor(() => assert.equal(reads(), 1));
    assert.ok(
      (await within(answer).findAllByText(/writer/i)).length > 0,
      "the call it made is drawn",
    );
    // The room is shown again, as on coming back to the conversation: what was read is kept.
    cleanup();
    net?.restore();
    view.restore();
    view = stubOnView();
    room({ "GET /api/v1/runs/r-view/events": () => journal }, withAnswer);
    await shown();
    await new Promise((r) => setTimeout(r, 80));
    assert.equal(reads(), 0, "an ended run's journal is not read a second time");
  } finally {
    restore();
  }
});

for (const source of ["local", "remote", "retry"]) {
  test(`a parked approval clears on a ${source} decision without refreshing the room`, async () => {
    const live = liveEventSource();
    const question = {
      id: `q-${source}`,
      kind: "approval" as const,
      prompt: "Allow helper to use web_fetch?",
      tool: { name: "web_fetch", arguments: { url: "https://example.org" } },
    };
    const run = { ...page.turns[1]!.run!, status: "parked" as const, answer: "", question };
    const initial: ThreadPage = { ...page, turns: [page.turns[0]!, { kind: "run", run }] };
    let attempts = 0;
    try {
      room(
        {
          [`POST /api/v1/runs/r1/questions/${question.id}/answer`]: () => {
            attempts++;
            if (source === "retry" && attempts === 1) return new Response("{}", { status: 403 });
            return {
              parts: [{ question, outcome: { action: "approve", by: "ana", by_name: "Ana", at } }],
            };
          },
        },
        initial,
      );
      const approve = await screen.findByRole("button", { name: /^Approve(?::|$)/ });
      if (source !== "remote") {
        fireEvent.click(approve);
        if (source === "retry") {
          await screen.findByText(defaultCopy.noPermission);
          fireEvent.click(screen.getByRole("button", { name: /^Approve(?::|$)/ }));
        }
      } else {
        act(() =>
          live.send({
            run: run.id,
            agent: run.agent,
            type: "run.resumed.v1",
            data: { answer: { question_id: question.id, decision: "deny", by: "bo", at } },
          }),
        );
      }
      await waitFor(() => assert.ok(!screen.queryByRole("button", { name: /^Approve(?::|$)/ })));
      assert.ok(!screen.queryByRole("button", { name: /^Decline(?::|$)/ }));
      if (source !== "remote") {
        assert.equal(attempts, source === "retry" ? 2 : 1);
        assert.ok(!screen.queryByRole("button", { name: /Helper .* Needs approval/ }));
      }
    } finally {
      live.restore();
    }
  });
}
