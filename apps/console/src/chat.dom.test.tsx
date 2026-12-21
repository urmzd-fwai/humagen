import assert from "node:assert/strict";
import { afterEach, test } from "node:test";
import { defaultCopy } from "@humagen/components";
import { emptyTurn, sha256Hex } from "@humagen/core";
import {
  legacyReviewStreamingTurn,
  legacyReviewTurn,
  reviewToolPendingTurn,
  reviewToolRefusedTurn,
  reviewToolTurn,
} from "@humagen/core/fixtures";
import { SourceContext, WebSurface } from "@humagen/renderweb";
import { AgentMessage, InlineCallContext } from "@humagen/web";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { forgetApprover } from "./ApprovalToggle.tsx";
import type { Run } from "./adapter.ts";
import { api, type ProjectAgentsView, type Revision, type ThreadPage } from "./api.ts";
import { servedBranding } from "./branding.ts";
import { Chat } from "./Chat.tsx";
import { RunsConversation } from "./ChatConversation.tsx";
import { takeDeparture } from "./dockArrival.ts";
import { liveEventSource, stubEventSource, stubFetch } from "./dom.ts";
import { forgetConfiguredProviders } from "./ModelChain.tsx";
import { globex } from "./projects.fixtures.ts";

const at = "2026-10-01T09:00:00Z";
const agent = (name: string, description = ""): Revision => ({
  rev: 1,
  spec: { name, description, provider: "offline", model: "offline", system_prompt: `${name}.` },
  created_at: at,
  created_by: "ada",
  hash: name,
});
// globex-helper lives in Globex, so it is not available at the workspace.
const agents = [
  agent("lead", "Coordinates work."),
  agent("helper"),
  agent("globex-helper", "Knows the Globex account."),
];
const homes = { "globex-helper": "Globex" };

const workspace = (defaultResolved?: string): ProjectAgentsView => ({
  version: 2,
  enable: ["*"],
  ...(defaultResolved ? { default: defaultResolved } : {}),
  available: { all: true, names: [] },
  offers: [{ agent: "*", from: "~" }],
  homes: [],
  default_resolved: defaultResolved ? { agent: defaultResolved, from: "project:~" } : null,
});

// The loader imports every DOM file into one process, where a top-level hook
// runs after other files' tests too, so it acts only on what this file set up.
let net: ReturnType<typeof stubFetch> | undefined;
let restoreEvents: (() => void) | undefined;
afterEach(() => {
  restoreEvents?.();
  restoreEvents = undefined;
  if (!net) return;
  cleanup();
  net.restore();
  net = undefined;
});

// Session requests reuse the same realistic thread/message fixtures. The adapter
// returns the canonical envelope and tests assert the canonical request below.
function stubChatFetch(routes: Parameters<typeof stubFetch>[0]) {
  const start = routes["POST /api/v1/sessions?view=thread"];
  if (!start) return stubFetch(routes);
  const { ["POST /api/v1/sessions?view=thread"]: _, ...rest } = routes;
  return stubFetch({
    ...rest,
    "POST /api/v1/sessions": async (body, query) => {
      const result = (await start(body, query)) as {
        thread: { id: string; project: string };
        message: { id: string; text: string; mentions?: unknown[] };
        runs?: Run[];
      };
      if (result instanceof Response) return result;
      return {
        id: result.thread.id,
        agent: "helper",
        parent: "console://test",
        project: result.thread.project,
        title: result.message.text,
        status: "done",
        updated_at: at,
        thread: result.thread,
        children: [],
        links: [],
        people: [],
        cursor: "cursor",
        messages: [
          {
            id: result.message.id,
            session: result.thread.id,
            author: { kind: "person", name: "Ada" },
            status: "done",
            parts: [{ type: "text", text: result.message.text }],
            at,
            message: { ...result.message, mentions: result.message.mentions ?? [] },
          },
          ...(result.runs ?? []).map((run) => ({
            id: run.id,
            session: result.thread.id,
            author: { kind: "agent", name: run.agent },
            status: "done",
            parts: [],
            at,
            run,
          })),
        ],
      };
    },
  });
}
function openChat(
  view: ProjectAgentsView,
  props: Partial<Parameters<typeof Chat>[0]> = {},
  routes: Parameters<typeof stubFetch>[0] = {},
) {
  const opened: string[] = [];
  net = stubChatFetch({
    ...routes,
    "GET /api/v1/projects/~/agents": () => view,
    ...(props.personalProject
      ? { [`GET /api/v1/projects/${encodeURIComponent(props.personalProject)}/agents`]: () => view }
      : {}),
    "GET /api/v1/projects/Globex/agents": () => ({
      ...view,
      homes: ["globex-helper"],
      available: { all: true, names: ["globex-helper"] },
    }),
    "GET /api/v1/people": () => ({
      people: [
        { subject: "ada", name: "Ada", handle: "ada", picture: null },
        { subject: "00u-ben", name: "Ben Ito", handle: "ben", picture: null },
      ],
    }),
    "GET /api/v1/skills": () => ({
      skills: [{ name: "review", description: "Reviews a change", argument_hint: "", from: "" }],
    }),
    "GET /api/v1/mentions": () => ({
      kinds: [{ kind: "sme", title: "Experts", resolves: "experts" }],
    }),
    "POST /api/v1/sessions?view=thread": (body) => ({
      thread: {
        id: "th-00000000000000ab",
        project: (body as { project: string }).project,
        channel: "general",
        visibility: "private",
        participants: [],
        version: 1,
        created_by: "ada",
        created_at: at,
        updated_at: at,
      },
      message: {
        id: "m-1",
        thread: "th-00000000000000ab",
        by: "ada",
        name: "Ada",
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
  const noop = () => {};
  render(
    <Chat
      threadId={null}
      me="ada"
      summary={undefined}
      tick={0}
      agents={agents}
      homes={homes}
      projects={[]}
      canRun
      canCreateProject={false}
      greeting="Good morning"
      onThread={(id) => opened.push(id)}
      onChanged={noop}
      onProjectCreated={noop}
      {...props}
    />,
  );
  return { opened };
}

const box = () => screen.getByLabelText("Message", { selector: "textarea" }) as HTMLTextAreaElement;
/** Home's settings menu, opened from its control under +. */
const settings = async () => {
  fireEvent.click(screen.getByRole("button", { name: defaultCopy.chat.plus }));
  return await screen.findByRole("dialog", { name: defaultCopy.chat.menu });
};
/** Opens one of the settings menu's rows: "project", "agents", "repos" or "image". */
const pane = (menu: HTMLElement, id: string) =>
  fireEvent.click(menu.querySelector(`[data-pane-row="${id}"]`) as HTMLElement);

async function openPrompts() {
  const menu = await settings();
  fireEvent.click(await within(menu).findByRole("button", { name: chat.suggestions }));
  return within(menu).getByRole("list", { name: chat.suggestions });
}

test("Home's chat bar has no menu of who answers and no line saying who does", async () => {
  openChat(workspace("lead"));
  // The bar says only what it is for; @, / and the + menu find agents and skills.
  assert.ok(await screen.findByPlaceholderText(defaultCopy.chat.placeholder));
  assert.equal(screen.queryByPlaceholderText(/for commands|to mention/), null);
  assert.equal(screen.queryByRole("button", { name: /Choose who answers/ }), null);
  assert.equal(screen.queryByText("@lead answers"), null);
  assert.equal(screen.queryByText(/answers untagged messages/), null);
  assert.equal(screen.queryByText("Nobody answers; tag an agent"), null);
  assert.equal(screen.queryByRole("list", { name: "Agents" }), null);
});

test("@ completes the agents available here and people, never @auto, never the person typing, and Tab picks", async () => {
  openChat(workspace("lead"));
  await waitFor(() => assert.ok(net?.seen.some((s) => s.path === "/api/v1/projects/~/agents")));
  fireEvent.change(box(), { target: { value: "@" } });
  const list = await screen.findByRole("listbox");
  await waitFor(() => assert.ok(list.textContent?.includes("@ben"), list.textContent ?? ""));
  const text = list.textContent ?? "";
  for (const want of ["@lead", "@helper", "@ben"])
    assert.ok(text.includes(want), `${want} in ${text}`);
  assert.ok(!text.includes("@auto"), "nobody goes by @auto, so it is not offered");
  assert.ok(
    !text.includes("@sme"),
    "retired SME routing is not offered, even from cached mention kinds",
  );
  assert.ok(
    !text.includes("globex-helper"),
    "an agent that lives in Globex is not offered at the workspace",
  );
  assert.ok(!text.includes("@ada"), "the person typing is not offered");
  fireEvent.change(box(), { target: { value: "ask @he" } });
  fireEvent.keyDown(box(), { key: "Tab" });
  await waitFor(() => assert.equal(box().value, "ask @helper "));
  // / completes skills, as commands; $ is no trigger.
  fireEvent.change(box(), { target: { value: "ask @helper $r" } });
  assert.equal(screen.queryByRole("listbox"), null);
  fireEvent.change(box(), { target: { value: "ask @helper /r" } });
  const skills = await screen.findByRole("listbox");
  await waitFor(() => assert.ok(skills.textContent?.includes("/review"), skills.textContent ?? ""));
  fireEvent.keyDown(box(), { key: "Enter" });
  await waitFor(() => assert.equal(box().value, "ask @helper /review "));
  assert.ok(!net?.seen.some((s) => s.method === "POST"), "picking with Enter does not send");
});

test("Home's chat bar starts a private conversation in the picked project and opens it; nothing runs from an untagged message", async () => {
  const { opened } = openChat(workspace("lead"), { startIn: "Globex" });
  fireEvent.change(box(), { target: { value: "What changed this week?" } });
  fireEvent.keyDown(box(), { key: "Enter" });
  await waitFor(() => assert.deepEqual(opened, ["th-00000000000000ab"]));
  const started = net?.seen.find((s) => s.method === "POST");
  assert.equal(started?.path, "/api/v1/sessions");
  assert.deepEqual(started?.body, {
    project: "Globex",
    text: "What changed this week?",
    approval_mode: "auto",
  });
  assert.ok(!net?.seen.some((s) => s.path.startsWith("/api/v1/runs")), "no run is asked for");
});

test("pointer opens the plus menu neutrally and the first arrow reaches Attach Files", async () => {
  openChat(workspace("lead"));
  fireEvent.click(screen.getByRole("button", { name: defaultCopy.chat.plus }), { detail: 1 });
  const menu = await screen.findByRole("dialog", { name: defaultCopy.chat.menu });
  assert.equal(document.activeElement, menu);
  fireEvent.keyDown(menu, { key: "ArrowDown" });
  assert.equal(document.activeElement, menu.querySelector('[data-pane-row="attach"]'));
  fireEvent.keyDown(menu, { key: "Escape" });
  assert.equal(document.activeElement, box());
});

test("keyboard opens the plus menu on the first file action", async () => {
  openChat(workspace("lead"));
  fireEvent.keyDown(box(), { key: "/", ctrlKey: true });
  const menu = await screen.findByRole("dialog", { name: defaultCopy.chat.menu });
  assert.equal(document.activeElement, menu.querySelector('[data-pane-row="attach"]'));
  const ids = Array.from(
    menu.querySelectorAll<HTMLElement>("[data-pane-row]"),
    (row) => row.dataset.paneRow,
  );
  assert.deepEqual(ids.slice(0, 4), ["attach", "saved-file", "skills", "agents"]);
});

test("Home starts in Auto and submits the mode with the first message", async () => {
  forgetApprover();
  forgetConfiguredProviders();
  const { opened } = openChat(
    workspace("lead"),
    { personalProject: "Personal" },
    {
      "GET /api/v1/agents": () => ({
        agents: [{ spec: { name: "approver", provider: "anthropic", model: "m" }, version: 1 }],
      }),
      "GET /api/v1/model-providers": () => ({
        providers: [{ name: "anthropic", kind: "anthropic", declared: true }],
      }),
    },
  );
  const bar = screen.getByRole("form", { name: "Message" });
  assert.deepEqual(within(bar).queryAllByRole("button", { name: /project/i }), []);
  assert.ok(within(bar).getByRole("button", { name: defaultCopy.chat.plus }));
  const plusMenu = await settings();
  fireEvent.click(within(plusMenu).getByRole("button", { name: /^Approvals/ }));
  const auto = within(plusMenu).getByRole("menuitemradio", {
    name: /^Auto/,
  });
  assert.equal(auto.getAttribute("aria-checked"), "true");
  fireEvent.click(within(plusMenu).getByRole("button", { name: "Done" }));
  assert.ok(!net?.seen.some((s) => s.method === "PUT"), "nothing is saved before the session");
  fireEvent.change(box(), { target: { value: "Plan the launch" } });
  fireEvent.keyDown(box(), { key: "Enter" });
  await waitFor(() => assert.deepEqual(opened, ["th-00000000000000ab"]));
  await waitFor(() =>
    assert.deepEqual(
      net?.seen.filter((s) => s.method !== "GET").map((s) => [`${s.method} ${s.path}`, s.body]),
      [
        [
          "POST /api/v1/sessions",
          { project: "Personal", text: "Plan the launch", approval_mode: "auto" },
        ],
      ],
    ),
  );
});

test("Manual preference starts a session in Manual without a message override", async () => {
  const { opened } = openChat(workspace("lead"), {
    personalProject: "Personal",
    defaultApproval: "ask",
  });
  const menu = await settings();
  fireEvent.click(within(menu).getByRole("button", { name: /^Approvals/ }));
  assert.equal(within(menu).getAllByRole("menuitemradio").length, 2);
  assert.equal(
    within(menu)
      .getByRole("menuitemradio", { name: /^Manual/ })
      .getAttribute("aria-checked"),
    "true",
  );
  assert.equal(within(menu).queryByText(/Next message only/), null);
  fireEvent.click(within(menu).getByRole("button", { name: "Done" }));
  fireEvent.change(box(), { target: { value: "Check this" } });
  fireEvent.keyDown(box(), { key: "Enter" });
  await waitFor(() => assert.equal(opened.length, 1));
  assert.deepEqual(net?.seen.find((s) => s.method === "POST")?.body, {
    project: "Personal",
    text: "Check this",
    approval_mode: "ask",
  });
});

const chat = defaultCopy.chat;
/** What the bar's row under the box shows, in order: where the conversation is filed, never an agent. */
const chips = () =>
  (screen.queryByRole("list", { name: chat.selected })?.querySelectorAll("li") ?? []).length === 0
    ? []
    : [...screen.getByRole("list", { name: chat.selected }).querySelectorAll("li")]
        .map((li) => (li.textContent === "Select project" ? "" : (li.textContent ?? "")))
        .filter(Boolean);

test("a link or suggestion @mentions the agent without submitting, and suggestions close after filling the draft", async () => {
  openChat(workspace("lead"), { startAgent: "helper", startAsk: "Help with the launch." });
  await waitFor(() => assert.equal(box().value, "@helper Help with the launch."));
  assert.deepEqual(chips(), [], "no agent shows where the project is");
  close();
  const writer = [...agents, agent("humagen-writer", "Writes reports.")];
  openChat(workspace("lead"), { agents: writer });
  const suggestions = await openPrompts();
  fireEvent.click(within(suggestions).getByRole("button", { name: /Write a report/ }));
  await waitFor(() => assert.equal(box().value, "@humagen-writer Write a one-page report on "));
  assert.deepEqual(chips(), []);
  assert.equal(screen.queryByRole("list", { name: chat.suggestions }), null);
  assert.equal(document.activeElement, box());
  assert.equal(
    net?.seen.some((request) => request.method === "POST"),
    false,
  );
  fireEvent.change(box(), { target: { value: "" } });
  assert.ok(await openPrompts());
});

test("the settings menu picks mentions, and a session from Home is filed in the Personal project", async () => {
  const { opened } = openChat(workspace("lead"), { personalProject: "Personal" });
  assert.equal(screen.getAllByRole("button", { name: chat.plus }).length, 1);
  const menu = await settings();
  assert.ok(within(menu).getByRole("button", { name: chat.attach }));
  pane(menu, "agents");
  const lead = await within(menu).findByRole("checkbox", { name: /^lead/ });
  // The arrows move between items; a press checks one and the menu stays open.
  lead.focus();
  fireEvent.keyDown(lead, { key: "ArrowDown" });
  const helperRow = within(menu).getByRole("checkbox", { name: /^helper/ });
  assert.equal(document.activeElement, helperRow);
  fireEvent.click(lead);
  fireEvent.click(helperRow);
  assert.equal(
    box().value,
    "@lead @helper ",
    "each pick is mentioned as the @ completion writes it",
  );
  await waitFor(() => assert.equal(lead.getAttribute("aria-checked"), "true"));
  assert.ok(screen.getByRole("dialog", { name: chat.menu }), "the menu stays open");
  assert.ok(
    !within(menu).queryByRole("checkbox", { name: /globex-helper/ }),
    "an agent homed elsewhere is not offered at the workspace",
  );
  // Search narrows the list.
  fireEvent.change(within(menu).getByRole("searchbox", { name: chat.findAgent }), {
    target: { value: "zzz" },
  });
  assert.ok(within(menu).getByText(chat.noAgentMatch));
  fireEvent.change(within(menu).getByRole("searchbox", { name: chat.findAgent }), {
    target: { value: "" },
  });
  // Escape steps back to the rows, where Agents says who is mentioned, and Escape again closes.
  fireEvent.keyDown(within(menu).getByRole("searchbox", { name: chat.findAgent }), {
    key: "Escape",
  });
  await waitFor(() =>
    assert.match(menu.querySelector('[data-pane-row="agents"]')?.textContent ?? "", /lead, helper/),
  );
  fireEvent.keyDown(document.activeElement as Element, { key: "Escape" });
  assert.equal(screen.queryByRole("dialog", { name: chat.menu }), null);

  // Deleting a mention's words takes the agent off: the menu reads the box.
  fireEvent.change(box(), { target: { value: "@lead " } });
  const again = await settings();
  pane(again, "agents");
  const helperAgain = await within(again).findByRole("checkbox", { name: /^helper/ });
  assert.equal(helperAgain.getAttribute("aria-checked"), "false");
  fireEvent.click(helperAgain);
  // Picking a mentioned agent again takes its mention out.
  fireEvent.click(within(again).getByRole("checkbox", { name: /^lead/ }));
  assert.equal(box().value, "@helper ");
  fireEvent.click(within(again).getByRole("checkbox", { name: /^lead/ }));
  fireEvent.click(screen.getByRole("button", { name: chat.plus }));

  fireEvent.change(box(), { target: { value: `${box().value}Plan the renewal` } });
  fireEvent.keyDown(box(), { key: "Enter" });
  await waitFor(() => assert.deepEqual(opened, ["th-00000000000000ab"]));
  assert.deepEqual(net?.seen.find((s) => s.method === "POST")?.body, {
    project: "Personal",
    text: "@helper @lead Plan the renewal",
    approval_mode: "auto",
  });
});

/** A turn in conversation t1 that failed, raised by actor, asked under tag. */
const failed = (actor: Run["actor"], tag = "api-t1"): Run => ({
  id: "t1",
  tag_id: tag,
  tenant: "acme",
  agent: "lead",
  rev: 1,
  origin: "api",
  text: "file the flaky test",
  actor,
  root: "t1",
  depth: 0,
  thread: "t1",
  lease: 0,
  granted: 0,
  calls: 0,
  status: "failed",
  error: "provider: 529 overloaded",
  created_at: at,
  updated_at: at,
});

/** Takes down what open set up, so the next open starts afresh. */
function close() {
  cleanup();
  net?.restore();
  net = undefined;
}

/** The same turn, answered. */
const answered = (actor: Run["actor"], tag = "api-t1"): Run => {
  const { error: _, ...turn } = failed(actor, tag);
  return { ...turn, status: "completed", answer: "Filed." };
};

/** A retry humagen asked for nobody: it names whoever pressed it, and none of its words were theirs. */
const NOBODY_RETRY = "api-retry-3-ben-t0";

function open(turn: Run, me: string, turns: Run[] = [turn]) {
  // A stream that never says anything: the retried run is followed, and nothing here needs its events.
  restoreEvents ??= stubEventSource();
  net = stubChatFetch({
    "GET /api/v1/sessions/t1?view=thread": () => ({
      thread: {
        id: "t1",
        project: turn.project ?? "",
        channel: "general",
        visibility: "shared",
        participants: [],
        version: 0,
        created_by: me,
        created_at: at,
        updated_at: at,
      },
      turns: turns.map((run) => ({ kind: "run", run })),
      next: null,
    }),
    "GET /api/v1/projects/~/agents": () => workspace("lead"),
    "GET /api/v1/projects/Globex/agents": () => ({ ...workspace(), homes: ["globex-helper"] }),
    "POST /api/v1/runs": (body) => ({
      ...turn,
      id: "t9",
      text: (body as { text: string }).text,
      status: "accepted",
      actor: { id: me, user: me },
    }),
    "POST /api/v1/sessions/t1/messages?view=thread": (body) => ({
      thread: {
        id: "t1",
        project: "",
        channel: "general",
        visibility: "shared",
        participants: [],
        version: 0,
        created_by: me,
        created_at: at,
        updated_at: at,
      },
      message: {
        id: "m-1",
        thread: "t1",
        by: me,
        name: me,
        text: (body as { text: string }).text,
        mentions: [],
        via: "console",
        at,
      },
      runs: [],
      notified: [],
      refused: [],
      rule: "tagged",
    }),
  });
  const noop = () => {};
  render(
    <Chat
      threadId="t1"
      me={me}
      summary={undefined}
      tick={0}
      agents={agents}
      homes={homes}
      projects={[]}
      canRun
      canCreateProject={false}
      greeting=""
      onThread={noop}
      onChanged={noop}
      onProjectCreated={noop}
    />,
  );
}

test("a run-only conversation's Active runs uses its transcript's retry projection", async () => {
  const live = liveEventSource();
  restoreEvents = live.restore;
  const { error: _, ...base } = failed({ id: "ana", user: "ana" });
  const running: Run = { ...base, status: "running" };
  net = stubFetch({});
  render(
    <RunsConversation
      threadId="t1"
      summary={undefined}
      path={[running]}
      turns={[running]}
      room={null}
      projects={[]}
      where=""
      shownView={{}}
      openPanel={() => {}}
      canRun
      canLearn={false}
      me="ana"
      onAction={() => {}}
      tailWorking
      wave={[]}
      asks={{}}
      setChosen={() => {}}
      setSeed={() => {}}
      composer={<div>Compose</div>}
      activity={null}
      activityOpen={false}
    />,
  );
  const list = within(await screen.findByRole("list", { name: "Active runs" }));
  await list.findByRole("button", { name: /Working/ });
  act(() => {
    live.send({ run: running.id, agent: running.agent, type: "run.accepted.v1" });
    live.send({
      run: running.id,
      agent: running.agent,
      type: "run.failed.v1",
      data: { attempt: 2, terminal: false, error: "provider unavailable" },
    });
  });
  // One try has failed, so the second is under way: the runtime's attempt
  // number also counts a park and its resume, and is not the try's place.
  const label = defaultCopy.turnCallout.retrying(2, 5);
  const transcript = within(document.querySelector<HTMLElement>(`[data-turn-id="${running.id}"]`)!);
  await transcript.findByText(label);
  assert.ok(list.getByRole("button", { name: new RegExp(label) }));
});

test("Retry in a conversation asks the turn again only for the person it acted for, as them", async () => {
  open(failed({ id: "ana", display: "Ana", user: "ana" }), "ana");
  const retry = await screen.findByRole("button", { name: "Retry" });
  fireEvent.click(retry);
  await waitFor(() =>
    assert.ok(net?.seen.some((r) => r.method === "POST" && r.path === "/api/v1/runs")),
  );
  const asked = net?.seen.find((r) => r.method === "POST" && r.path === "/api/v1/runs");
  assert.deepEqual(asked?.body, { agent: "lead", text: "file the flaky test" });
});

test("Retry of the first turn of a project's conversation files it in that project again, and a later turn follows the turn before", async () => {
  const ana = { id: "ana", display: "Ana", user: "ana" };
  // globex-helper lives in Globex: asked anywhere else, it is refused as not available.
  const first: Run = { ...failed(ana), agent: "globex-helper", project: "Globex" };
  open(first, "ana");
  fireEvent.click(await screen.findByRole("button", { name: "Retry" }));
  await waitFor(() =>
    assert.ok(net?.seen.some((r) => r.method === "POST" && r.path === "/api/v1/runs")),
  );
  assert.deepEqual(net?.seen.find((r) => r.method === "POST" && r.path === "/api/v1/runs")?.body, {
    agent: "globex-helper",
    text: "file the flaky test",
    project: "Globex",
  });
  close();

  // A later turn joins the conversation after the one before it, which carries the project.
  const done: Run = { ...first, status: "completed", error: undefined };
  const second: Run = {
    ...first,
    id: "t2",
    tag_id: "api-t2",
    text: "and the other one",
    prev: "t1",
  };
  open(second, "ana", [done, second]);
  fireEvent.click(await screen.findByRole("button", { name: "Retry" }));
  await waitFor(() =>
    assert.ok(net?.seen.some((r) => r.method === "POST" && r.path === "/api/v1/runs")),
  );
  assert.deepEqual(net?.seen.find((r) => r.method === "POST" && r.path === "/api/v1/runs")?.body, {
    agent: "globex-helper",
    text: "and the other one",
    after: "t1",
  });
});

test("Retry is not offered on another person's turn, nor on one that acted for nobody, and nothing is asked", async () => {
  for (const [actor, tag, says] of [
    [
      { id: "ana", display: "Ana", user: "ana" },
      "api-t1",
      "This turn acted for Ana, so only they can retry it.",
    ],
    // A turn recorded with no name for its person never names them by subject.
    [
      { id: "tailscale:pat@example.com", user: "tailscale:pat@example.com" },
      "api-t1",
      "This turn acted for someone else, so only they can retry it.",
    ],
    [
      { id: "slack-app", bot: true },
      "api-t1",
      "This turn acted for nobody, so it is not retried here, where it would act for you.",
    ],
    // A person who pressed Retry on a turn that acted for nobody, such as a machine's.
    [
      { id: "ben", display: "Ben" },
      NOBODY_RETRY,
      "This turn acted for nobody, so it is not retried here, where it would act for you.",
    ],
  ] as const) {
    open(failed(actor, tag), "ben");
    await screen.findByText(says);
    assert.ok(!screen.queryByRole("button", { name: "Retry" }));
    // It can be retried, by someone else, so it does not say it cannot.
    assert.ok(!screen.queryByText(/can't be retried/));
    assert.ok(
      !screen.queryByText(/credentials/),
      "a turn's actor does not say whose credentials it used",
    );
    assert.ok(!net?.seen.some((r) => r.method === "POST"));
    close();
  }
});

test("Regenerate is offered only on an answered turn that acted for the reader", async () => {
  for (const [actor, tag] of [
    [{ id: "ana", display: "Ana", user: "ana" }, "api-t1"],
    [{ id: "slack-app", bot: true }, "api-t1"],
    [{ id: "ben", display: "Ben" }, NOBODY_RETRY],
  ] as const) {
    open(answered(actor, tag), "ben");
    await screen.findByText("Filed.");
    assert.ok(!screen.queryByRole("button", { name: "Regenerate" }), JSON.stringify(actor));
    close();
  }
  open(answered({ id: "ben", display: "Ben", user: "ben" }), "ben");
  fireEvent.click(await screen.findByRole("button", { name: "Regenerate" }));
  await waitFor(() =>
    assert.ok(net?.seen.some((r) => r.method === "POST" && r.path === "/api/v1/runs")),
  );
});

test("a reader's own turn from before humagen said whom a run acts for may be asked again", async () => {
  // Recorded before actor.user existed: the person who asked, and no more.
  const before = { id: "ben", display: "Ben" };
  open(failed(before, "api-r-0123456789abcdefghijkl"), "ben");
  fireEvent.click(await screen.findByRole("button", { name: "Retry" }));
  await waitFor(() =>
    assert.ok(net?.seen.some((r) => r.method === "POST" && r.path === "/api/v1/runs")),
  );
  close();
  open(answered(before, "api-3-ben-k1"), "ben");
  fireEvent.click(await screen.findByRole("button", { name: "Regenerate" }));
  await waitFor(() =>
    assert.ok(net?.seen.some((r) => r.method === "POST" && r.path === "/api/v1/runs")),
  );
  close();
  // Someone else's is still not the reader's.
  open(failed(before, "api-r-0123456789abcdefghijkl"), "ana");
  await screen.findByText("This turn acted for Ben, so only they can retry it.");
  assert.ok(!screen.queryByRole("button", { name: "Retry" }));
});

const id = "api-r-conversation";
const helper = agent("helper", "Renewals and billing");

/** The nth turn of one long branch, each following the one before. */
const run = (n: number) =>
  ({
    id: `r${n}`,
    agent: "helper",
    status: "completed",
    text: `question ${n}`,
    answer: `answer ${n}`,
    thread: id,
    prev: n === 0 ? undefined : `r${n - 1}`,
    calls: 0,
    created_at: at,
    updated_at: at,
  }) as unknown as Run;

const record = {
  id,
  project: "",
  channel: "general",
  visibility: "shared",
  participants: [],
  version: 0,
  created_by: "ana",
  created_at: at,
  updated_at: at,
};

test("a conversation longer than one page is read from its start, and the next message continues it", async () => {
  restoreEvents = stubEventSource();
  // 201 turns: the newest page holds 200, and the first turn is on the page before it.
  const all = Array.from({ length: 201 }, (_, n) => run(n));
  const pageOf = (turns: Run[], next: string | null): ThreadPage =>
    ({
      thread: record,
      turns: turns.map((r) => ({ kind: "run", run: r })),
      next,
      answers: { agent: "helper", from: "project:~" },
    }) as unknown as ThreadPage;
  net = stubChatFetch({
    [`GET /api/v1/sessions/${id}?view=thread`]: (_, q) =>
      q.get("before") === "c1" ? pageOf(all.slice(0, 1), null) : pageOf(all.slice(1), "c1"),
    "GET /api/v1/projects/~/agents": () => ({
      version: 1,
      available: { all: true, names: [] },
      homes: [],
      default_resolved: { agent: "helper", from: "project:~" },
    }),
    "GET /api/v1/runs/r200/events": () => ({ events: [] }),
    "POST /api/v1/sessions/api-r-conversation/messages?view=thread": (body) => ({
      thread: record,
      message: {
        id: "m-1",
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
  render(
    <Chat
      threadId={id}
      me="ana"
      summary={undefined}
      tick={0}
      agents={[helper]}
      projects={[]}
      canRun
      canCreateProject={false}
      greeting="Hello"
      onThread={() => {}}
      onChanged={() => {}}
      onProjectCreated={() => {}}
    />,
  );
  assert.ok(await screen.findByText("question 200"));
  assert.ok(screen.getAllByText("question 0").length > 0, "the first turn is shown");
  assert.equal(screen.queryByText("Hello"), null, "the conversation is not taken for a new one");
  const input = screen.getByPlaceholderText(defaultCopy.threads.message) as HTMLTextAreaElement;
  fireEvent.change(input, { target: { value: "and then?" } });
  fireEvent.keyDown(input, { key: "Enter" });
  await waitFor(() => assert.ok(net?.seen.some((s) => s.method === "POST")));
  const sent = net?.seen.find((s) => s.method === "POST");
  // Posted to the conversation after the turn on screen. Untagged, it starts nothing.
  assert.equal(sent?.path, `/api/v1/sessions/${id}/messages?view=thread`);
  assert.deepEqual(sent?.body, { text: "and then?", after: "r200" });
  // Posted, the conversation is a room: the message shows, as posted.
  assert.ok(await screen.findByRole("article", { name: "Message from Ana" }));
});

test("a turn from before humagen said whom a run acts for is not the reader's when its words were someone else's", async () => {
  // Before actor.user, the console's Retry and Regenerate asked an earlier
  // turn's words again at the same point, as an ordinary turn of whoever
  // pressed, and the Slack app asked for a person it maps under its own
  // key, whatever message the words came from.
  const anas: Run = {
    ...answered({ id: "ana", display: "Ana" }, "api-r-aaaaaaaaaaaaaaaaaaaaaa"),
    id: "t0",
    root: "t0",
  };
  const bens = { id: "ben", display: "Ben" };
  for (const turn of [
    answered(bens, "api-r-bbbbbbbbbbbbbbbbbbbbbb"),
    failed(bens, "api-r-bbbbbbbbbbbbbbbbbbbbbb"),
  ]) {
    open(turn, "ben", [anas, turn]);
    await screen.findByText(
      turn.status === "failed"
        ? "This turn acted for nobody, so it is not retried here, where it would act for you."
        : "Filed.",
    );
    assert.ok(
      !screen.queryByRole("button", { name: "Regenerate" }),
      "ben's Regenerate of ana's words is not his",
    );
    assert.ok(
      !screen.queryByRole("button", { name: "Retry" }),
      "ben's Retry of ana's words is not his",
    );
    close();
  }
  for (const turn of [
    answered(bens, "api-9-svc-slack-slack-T1-C1-1700000000-000100"),
    failed(bens, "api-9-svc-slack-slack-T1-C1-1700000000-000100"),
  ]) {
    open(turn, "ben");
    await screen.findByText(
      turn.status === "failed"
        ? "This turn acted for nobody, so it is not retried here, where it would act for you."
        : "Filed.",
    );
    assert.ok(
      !screen.queryByRole("button", { name: "Regenerate" }),
      "a turn the Slack app asked for ben is not his here",
    );
    assert.ok(!screen.queryByRole("button", { name: "Retry" }));
    close();
  }
  // His own words asked again by him are still his.
  const again = failed(bens, "api-r-bbbbbbbbbbbbbbbbbbbbbb");
  open(again, "ben", [{ ...anas, actor: bens, tag_id: "api-r-cccccccccccccccccccccc" }, again]);
  fireEvent.click(await screen.findByRole("button", { name: "Retry" }));
  await waitFor(() =>
    assert.ok(net?.seen.some((r) => r.method === "POST" && r.path === "/api/v1/runs")),
  );
});

test("a follow-up on a run's page is posted to the conversation, and runs only the agent it tags", async () => {
  const ana = { id: "ana", display: "Ana", user: "ana" };
  open({ ...answered(ana), agent: "helper" }, "ana");
  // No menu of who answers, and no line saying who does.
  const input = (await screen.findByPlaceholderText(
    defaultCopy.threads.message,
  )) as HTMLTextAreaElement;
  assert.equal(screen.queryByRole("button", { name: /Choose who answers/ }), null);
  fireEvent.change(input, { target: { value: "@helper and the week before?" } });
  fireEvent.keyDown(input, { key: "Enter" });
  await waitFor(() => assert.ok(net?.seen.some((r) => r.method === "POST")));
  const sent = net?.seen.find((r) => r.method === "POST");
  assert.equal(sent?.path, "/api/v1/sessions/t1/messages?view=thread");
  assert.deepEqual(sent?.body, { text: "@helper and the week before?", after: "t1" });
  assert.ok(!net?.seen.some((r) => r.method === "POST" && r.path === "/api/v1/runs"));
});

test("a task the reader may not read reads as one that does not exist, never as Home with a composer", async () => {
  // The server answers a private thread the reader is not in as it does one
  // that is not there: 404, which stubFetch gives a route it was not told.
  net = stubChatFetch({ "GET /api/v1/projects/~/agents": () => workspace("lead") });
  const noop = () => {};
  render(
    <Chat
      threadId="th-private"
      me="lee"
      summary={undefined}
      tick={0}
      agents={agents}
      homes={homes}
      projects={[]}
      canRun
      canCreateProject={false}
      greeting="Good morning, Lee"
      onThread={noop}
      onChanged={noop}
      onProjectCreated={noop}
    />,
  );
  // While it is read it is not Home either.
  assert.ok(!screen.queryByText("Good morning, Lee"));
  assert.ok(
    await screen.findByRole("heading", { level: 1, name: defaultCopy.threads.missingTask }),
  );
  assert.ok(screen.getByText(defaultCopy.projects.missingHint));
  assert.ok(!screen.queryByText("Good morning, Lee"));
  assert.ok(!screen.queryByRole("textbox"));
  assert.ok(!net?.seen.some((r) => r.method === "POST"));
});

test("completion and the settings menu open toward the side of the chat bar with room, so on a phone neither runs off the screen", async () => {
  const real = HTMLFormElement.prototype.getBoundingClientRect;
  const height = window.innerHeight;
  // A phone's Home: the chat bar near the top of a tall screen.
  Object.defineProperty(window, "innerHeight", { configurable: true, value: 844 });
  HTMLFormElement.prototype.getBoundingClientRect = () =>
    ({
      top: 220,
      bottom: 330,
      left: 16,
      right: 374,
      width: 358,
      height: 110,
      x: 16,
      y: 220,
      toJSON() {},
    }) as DOMRect;
  try {
    openChat(workspace("lead"));
    fireEvent.change(box(), { target: { value: "@" } });
    const list = await screen.findByRole("listbox");
    assert.match(list.className, /(^|\s)top-full(\s|$)/, list.className);
    assert.ok(Number.parseInt(list.style.maxHeight, 10) <= 844 - 330 - 8, list.style.maxHeight);
    fireEvent.keyDown(box(), { key: "Escape" });
    const menu = await settings();
    assert.match(menu.className, /(^|\s)top-full(\s|$)/, menu.className);
    assert.ok(Number.parseInt(menu.style.maxHeight, 10) <= 844 - 330 - 8, menu.style.maxHeight);
  } finally {
    HTMLFormElement.prototype.getBoundingClientRect = real;
    Object.defineProperty(window, "innerHeight", { configurable: true, value: height });
  }
});

test("a link's agent is mentioned where the session starts, never in its home; a mention of one that can't answer there is said in words", async () => {
  // globex-helper is homed in Globex: its link mentions it, and the session stays where it starts.
  openChat(workspace("lead"), { startAgent: "globex-helper" });
  await waitFor(() => assert.equal(box().value, "@globex-helper "));
  assert.ok(!net?.seen.some((s) => s.path === "/api/v1/projects/Globex/agents"));
  openChatClose();
  // Here only lead may answer, so the page says helper can't; the words stay the person's.
  openChat(
    { ...workspace("lead"), available: { all: false, names: ["lead"] } },
    { startAgent: "helper" },
  );
  assert.ok(await screen.findByText(defaultCopy.chat.notHere(["helper"])));
  assert.equal(box().value, "@helper ");
});

function openChatClose() {
  cleanup();
  net?.restore();
  net = undefined;
}

test("the settings control closes the menu it opened, and a press outside closes it too", async () => {
  openChat(workspace("lead"));
  const control = screen.getByRole("button", { name: chat.plus });
  await settings();
  assert.equal(control.getAttribute("aria-expanded"), "true");
  fireEvent.click(control);
  assert.equal(screen.queryByRole("dialog", { name: chat.menu }), null);
  await settings();
  fireEvent.pointerDown(document.body);
  assert.equal(screen.queryByRole("dialog", { name: chat.menu }), null);
});

test("Home shows each available starter as a row in the labelled list", async () => {
  const builtin = [...agents, agent("humagen-analyst"), agent("humagen"), agent("humagen-writer")];
  openChat(workspace("lead"), { agents: builtin });
  const list = await openPrompts();
  // The entry agent's three, then the analyst's and the writer's.
  assert.equal(within(list).getAllByRole("listitem").length, 5);
  assert.equal(within(list).getAllByRole("button").length, 5);
  assert.ok(
    [...list.querySelectorAll("li")].every((row) => !row.className.split(/\s+/).includes("hidden")),
  );
});

// A workspace that has not installed Core or Review from the store is
// offered no way into their agents. Every workspace has the entry agent, so
// the + menu offers its three starters (RFC 0019); Home itself shows none.
test("a new workspace's starters are the entry agent's, and none names a Store agent it lacks", async () => {
  openChat(workspace("lead"), { agents: [...agents, agent("humagen")] });
  await screen.findByRole("textbox", { name: "Message" });
  assert.equal(screen.queryByRole("list", { name: chat.suggestions }), null);
  const s = chat.starters;
  assert.equal(screen.queryByRole("button", { name: s.build.label }), null, "no chip on Home");
  const list = await openPrompts();
  assert.deepEqual(
    within(list)
      .getAllByRole("button")
      .map((b) => b.textContent),
    [s.build.label, s.connect.label, s.explore.label],
  );
  // A starter writes its words for the entry agent.
  fireEvent.click(within(list).getByRole("button", { name: s.explore.label }));
  await waitFor(() => assert.equal(box().value, `@humagen ${s.explore.text}`));
});

test("a suggestion @mentions its agent, and the settings menu mentions as many agents as are picked", async () => {
  const builtin = [
    agent("a1"),
    agent("a2"),
    agent("a3"),
    agent("a4"),
    agent("a5"),
    agent("humagen-writer"),
  ];
  openChat(
    { ...workspace(), available: { all: true, names: [] } },
    { agents: builtin, startAgent: "a1" },
  );
  await waitFor(() => assert.equal(box().value, "@a1 "));
  const menu = await settings();
  pane(menu, "agents");
  for (const n of ["a2", "a3", "a4", "a5", "humagen-writer"])
    fireEvent.click(await within(menu).findByRole("checkbox", { name: new RegExp(`^${n}`) }));
  assert.equal(box().value, "@a1 @a2 @a3 @a4 @a5 @humagen-writer ", "no cap on mentions");
  assert.equal(
    within(menu)
      .getAllByRole("checkbox")
      .filter((c) => c.getAttribute("aria-checked") === "true").length,
    6,
  );
  fireEvent.keyDown(menu, { key: "Escape" });
  fireEvent.keyDown(menu, { key: "Escape" });
  assert.deepEqual(chips(), []);
  // A suggestion fills the box with its words, its agent mentioned first.
  fireEvent.change(box(), { target: { value: "" } });
  fireEvent.click(
    within(await openPrompts()).getByRole("button", {
      name: /Write a report/,
    }),
  );
  await waitFor(() => assert.equal(box().value, "@humagen-writer Write a one-page report on "));
});

test("Home's first message says what it did in the conversation it opens", async () => {
  const { opened } = openChat(workspace("lead"));
  net?.restore();
  net = stubChatFetch({
    "GET /api/v1/projects/~/agents": () => workspace("lead"),
    "POST /api/v1/sessions?view=thread": (body) => ({
      thread: {
        id: "th-00000000000000ad",
        project: "",
        channel: "general",
        visibility: "private",
        participants: [],
        version: 1,
        created_by: "ada",
        created_at: at,
        updated_at: at,
      },
      message: {
        id: "m-1",
        thread: "th-00000000000000ad",
        by: "ada",
        name: "Ada",
        text: (body as { text: string }).text,
        mentions: [],
        via: "console",
        at,
      },
      runs: [],
      notified: [],
      refused: [{ kind: "agent", name: "nobody", refused: "no agent is called nobody" }],
      rule: "tagged",
    }),
  });
  fireEvent.change(box(), { target: { value: "@nobody hello" } });
  fireEvent.keyDown(box(), { key: "Enter" });
  await waitFor(() => assert.deepEqual(opened, ["th-00000000000000ad"]));
});

test("Home's mark hops at rest, thinks from Send until the conversation opens, and rests again when the send fails", async () => {
  const motion = () => document.querySelector("svg.hm-mark")?.getAttribute("data-motion");
  const { opened } = openChat(workspace("lead"), { branding: servedBranding() });
  assert.equal(motion(), "idle", "at rest");
  // Naming an agent in the composer changes nothing about the mark.
  fireEvent.change(box(), { target: { value: "@lead what changed this week?" } });
  assert.equal(motion(), "idle");

  // The send is held open, so the wait between Send and the conversation can be seen.
  let answer: (value: Response) => void = () => {};
  net?.restore();
  net = stubChatFetch({
    "GET /api/v1/projects/~/agents": () => workspace("lead"),
    "POST /api/v1/sessions": () => new Promise<Response>((done) => (answer = done)),
  });
  fireEvent.keyDown(box(), { key: "Enter" });
  await waitFor(() => assert.equal(motion(), "thinking"));
  await waitFor(() => assert.ok(net?.seen.some((r) => r.method === "POST")));
  assert.equal(motion(), "thinking", "it thinks while the send is on its way");
  assert.deepEqual(opened, [], "the conversation is not open yet");

  // The send fails: the mark goes back to rest, and the words go back to the box.
  answer(new Response(JSON.stringify({ error: "no" }), { status: 500 }));
  await waitFor(() => assert.equal(motion(), "idle"));
  assert.deepEqual(opened, []);
  await waitFor(() => assert.equal(box().value, "@lead what changed this week?"));
});

test("a conversation of runs has the + menu: its agents are saved on its thread so a follow-up goes to them, and it picks no project", async () => {
  restoreEvents ??= stubEventSource();
  const ana = { id: "ana", display: "Ana", user: "ana" };
  const turn = { ...answered(ana), agent: "helper" };
  const record = {
    id: "t1",
    project: "",
    channel: "general",
    visibility: "shared",
    participants: [],
    version: 0,
    created_by: "ana",
    created_at: at,
    updated_at: at,
  };
  net = stubChatFetch({
    "GET /api/v1/sessions/t1?view=thread": () => ({
      thread: record,
      turns: [{ kind: "run", run: turn }],
      next: null,
      answers: { agent: "", from: "" },
    }),
    "GET /api/v1/projects/~/agents": () => workspace(),
    "GET /api/v1/projects/~/channels": () => ({ channels: [] }),
    "PATCH /api/v1/sessions/t1": (body) => ({
      ...record,
      version: 1,
      agents: (body as { agents: string[] }).agents,
    }),
  });
  render(
    <Chat
      threadId="t1"
      me="ana"
      summary={undefined}
      tick={0}
      agents={agents}
      homes={homes}
      projects={[]}
      canRun
      canCreateProject={false}
      findHelp={async () => {
        throw new Error("existing conversations never search outside their project");
      }}
      greeting=""
      onThread={() => {}}
      onChanged={() => {}}
      onProjectCreated={() => {}}
    />,
  );
  await screen.findByPlaceholderText(defaultCopy.threads.message);
  fireEvent.click(screen.getByRole("button", { name: chat.plus }));
  const menu = await screen.findByRole("dialog", { name: chat.menu });
  assert.equal(within(menu).queryByRole("button", { name: /project/i }), null);
  assert.equal(
    within(menu).queryByRole("button", { name: defaultCopy.home.findHelp.title }),
    null,
    "an existing conversation cannot offer global discovery",
  );
  fireEvent.click(within(menu).getByRole("button", { name: /^Agents\b/ }));
  fireEvent.click(await within(menu).findByRole("checkbox", { name: /^helper/ }));
  // The pick is a mention in the box; nothing is saved on the thread.
  assert.equal(box().value, "@helper ");
  assert.ok(!net?.seen.some((s) => s.method === "PUT"));
  fireEvent.keyDown(menu, { key: "Escape" });
  fireEvent.keyDown(menu, { key: "Escape" });
  assert.ok(!chips().includes("helper"), JSON.stringify(chips()));
});

test("a late personal-home address never becomes visible while project titles load", async () => {
  const personal = "~personal-opaque-address";
  net = stubChatFetch({
    "GET /api/v1/projects/~/agents": () => workspace(),
    [`GET /api/v1/projects/${encodeURIComponent(personal)}/agents`]: () => workspace(),
    "GET /api/v1/skills": () => ({ skills: [] }),
    "GET /api/v1/mentions": () => ({ kinds: [] }),
    "GET /api/v1/people": () => ({ people: [] }),
    "POST /api/v1/sessions?view=thread": () => ({
      thread: { id: "new-personal", project: personal },
      runs: [],
      notified: [],
      refused: [],
      message: { id: "message", text: "Keep this internal" },
    }),
  });
  const props: Parameters<typeof Chat>[0] = {
    threadId: null,
    me: "ada",
    summary: undefined,
    tick: 0,
    agents,
    homes: {},
    projects: [],
    canRun: true,
    canCreateProject: false,
    greeting: "Good afternoon",
    onThread: () => {},
    onChanged: () => {},
    onProjectCreated: () => {},
  };
  const mounted = render(<Chat {...props} />);
  mounted.rerender(<Chat {...props} personalProject={personal} projects={null} />);
  await waitFor(() =>
    assert.ok(
      net?.seen.some((s) => s.path === `/api/v1/projects/${encodeURIComponent(personal)}/agents`),
    ),
  );
  assert.ok(!document.body.textContent?.includes(personal));
  assert.ok(!screen.queryByRole("button", { name: new RegExp(personal) }));
  mounted.rerender(<Chat {...props} personalProject={personal} projects={[]} />);
  assert.ok(!document.body.textContent?.includes(personal));
  // The late address is still where the session is filed.
  fireEvent.change(box(), { target: { value: "Keep this internal" } });
  fireEvent.keyDown(box(), { key: "Enter" });
  await waitFor(() =>
    assert.deepEqual(
      net?.seen.find((s) => s.method === "POST" && s.path === "/api/v1/sessions")?.body,
      {
        project: personal,
        approval_mode: "auto",
        text: "Keep this internal",
      },
    ),
  );
});

test("the composer opens discovery in its picker and preserves the draft and attachments when choosing a match", async () => {
  const c = defaultCopy.home.findHelp;
  const queries: string[] = [];
  const { opened } = openChat(workspace("lead"), {
    personalProject: "Personal",
    projects: [{ ...globex, access: { role: "owner", from: "", via: "*" } }] as never,
    findHelp: async (query) => {
      queries.push(query);
      return [
        {
          project: "Globex",
          title: "Globex renewal",
          agent: "globex-helper",
          reason: "Matches the renewal work",
        },
      ];
    },
  });
  fireEvent.change(box(), { target: { value: "Keep my detailed request." } });
  const picker = document.querySelector<HTMLInputElement>('input[type="file"]');
  assert.ok(picker);
  fireEvent.change(picker, {
    target: { files: [new File(["Renewal evidence"], "evidence.txt", { type: "text/plain" })] },
  });
  await screen.findByRole("list", { name: "Attached files" });
  assert.equal(
    screen.queryByRole("region", { name: c.title }),
    null,
    "discovery is absent from the resting Home page",
  );
  assert.equal(screen.queryByRole("button", { name: c.title }), null);

  const menu = await settings();
  pane(menu, "agents");
  fireEvent.click(await within(menu).findByRole("button", { name: c.title }));
  const query = await within(menu).findByRole("textbox", { name: c.label });
  assert.equal((query as HTMLInputElement).value, "Keep my detailed request.");
  assert.equal(
    menu.querySelector("form"),
    null,
    "search must not nest a form inside the message form",
  );
  fireEvent.change(query, { target: { value: "renewal" } });
  fireEvent.keyDown(query, { key: "Enter" });
  await within(menu).findByText("Globex renewal");
  assert.deepEqual(queries, ["renewal"]);
  assert.equal(box().value, "Keep my detailed request.");
  assert.ok(
    !net?.seen.some((request) => request.method === "POST"),
    "search never sends the conversation",
  );
  fireEvent.click(within(menu).getByRole("button", { name: c.choose }));
  // The match is mentioned where the cursor was, after the words kept.
  await waitFor(() => assert.equal(box().value, "Keep my detailed request. @globex-helper "));
  assert.equal(screen.queryByRole("dialog", { name: chat.menu }), null);
  assert.ok(within(screen.getByRole("list", { name: "Attached files" })).getByText("evidence.txt"));
  assert.equal(document.activeElement, box());
  assert.ok(
    !net?.seen.some((request) => request.method === "POST"),
    "choosing prepares work without starting it",
  );

  fireEvent.keyDown(box(), { key: "Enter" });
  await waitFor(() => assert.deepEqual(opened, ["th-00000000000000ab"]));
  const started = net?.seen.find(
    (request) => request.method === "POST" && request.path === "/api/v1/sessions",
  )?.body as { project: string; channel: string; agents?: string[]; text: string };
  assert.equal(started.project, "Personal", "the match's project does not move the session");
  assert.equal(started.channel, undefined, "sessions have no channel");
  assert.equal(started.agents, undefined, "the mention routes it, as any tag does");
  assert.equal(started.text, "Keep my detailed request. @globex-helper");
  assert.deepEqual((started as unknown as { uploads: { name: string; data: string }[] }).uploads, [
    { name: "evidence.txt", data: btoa("Renewal evidence") },
  ]);
});

test("discovery seeds an empty composer only after an explicit match choice", async () => {
  const c = defaultCopy.home.findHelp;
  openChat(workspace("lead"), {
    projects: [{ ...globex, access: { role: "owner", from: "", via: "*" } }] as never,
    findHelp: async () => [
      {
        project: "Globex",
        title: "Globex renewal",
        agent: "globex-helper",
        reason: "Matches your work",
      },
    ],
  });
  const menu = await settings();
  pane(menu, "agents");
  fireEvent.click(await within(menu).findByRole("button", { name: c.title }));
  fireEvent.change(await within(menu).findByRole("textbox", { name: c.label }), {
    target: { value: "Plan a customer renewal" },
  });
  fireEvent.click(within(menu).getByRole("button", { name: c.search }));
  await within(menu).findByText("Globex renewal");
  assert.equal(box().value, "", "search alone does not change the draft");
  fireEvent.click(within(menu).getByRole("button", { name: c.choose }));
  await waitFor(() => assert.equal(box().value, "@globex-helper Plan a customer renewal"));
  assert.ok(!chips().includes("globex-helper"), JSON.stringify(chips()));
  assert.ok(!net?.seen.some((request) => request.method === "POST"));
});

test("Escape returns from discovery to its picker trigger before closing the picker", async () => {
  const c = defaultCopy.home.findHelp;
  openChat(workspace("lead"), { findHelp: async () => [] });
  const menu = await settings();
  pane(menu, "agents");
  fireEvent.click(await within(menu).findByRole("button", { name: c.title }));
  const query = await within(menu).findByRole("textbox", { name: c.label });
  await waitFor(() => assert.equal(document.activeElement, query));
  fireEvent.keyDown(query, { key: "Escape" });
  assert.ok(screen.getByRole("dialog", { name: chat.menu }));
  assert.equal(within(menu).queryByRole("textbox", { name: c.label }), null);
  const trigger = within(menu).getByRole("button", { name: c.title });
  await waitFor(() => assert.equal(document.activeElement, trigger));
  fireEvent.keyDown(trigger, { key: "Escape" });
  const agents = menu.querySelector<HTMLElement>('[data-pane-row="agents"]');
  await waitFor(() => assert.equal(document.activeElement, agents));
  fireEvent.keyDown(agents as HTMLElement, { key: "Escape" });
  assert.equal(!!screen.queryByRole("dialog", { name: chat.menu }), false);
  assert.equal(document.activeElement, box(), "focus returns to the draft");
});

test("a starter suggestion keeps the project the session starts in and waits for explicit submission", async () => {
  const builtin = [...agents, agent("humagen-writer")];
  const { opened } = openChat(workspace("lead"), {
    startIn: "Globex",
    projects: [globex] as never,
    agents: builtin,
  });
  const list = await openPrompts();
  fireEvent.click(within(list).getByRole("button", { name: /Write a report/ }));
  await waitFor(() => assert.equal(box().value, "@humagen-writer Write a one-page report on "));
  assert.ok(!net?.seen.some((request) => request.method === "POST"));
  fireEvent.click(screen.getByRole("button", { name: "Send message" }));
  await waitFor(() => assert.deepEqual(opened, ["th-00000000000000ab"]));
  assert.deepEqual(net?.seen.find((request) => request.method === "POST")?.body, {
    project: "Globex",
    approval_mode: "auto",
    text: "@humagen-writer Write a one-page report on",
  });
});

test("a skill typed with / keeps the attached file and waits for explicit Send", async () => {
  const { opened } = openChat(workspace("lead"));
  fireEvent.change(box(), { target: { value: "Review this launch change." } });
  const picker = document.querySelector<HTMLInputElement>('input[type="file"]');
  assert.ok(picker);
  fireEvent.change(picker, {
    target: { files: [new File(["Launch evidence"], "launch.txt", { type: "text/plain" })] },
  });
  await screen.findByRole("list", { name: "Attached files" });
  // A skill is typed: / opens its completion at the start of the words.
  fireEvent.change(box(), { target: { value: "/rev" } });
  await screen.findByRole("listbox", { name: defaultCopy.threads.commands });
  fireEvent.keyDown(box(), { key: "Enter" });
  await waitFor(() => assert.equal(box().value, "/review "));
  fireEvent.change(box(), { target: { value: "/review Review this launch change." } });
  assert.ok(within(screen.getByRole("list", { name: "Attached files" })).getByText("launch.txt"));
  assert.equal(document.activeElement === box(), true);
  assert.equal(
    net?.seen.filter((request) => request.method === "POST").length,
    0,
    "choosing a skill never starts work",
  );
  fireEvent.click(screen.getByRole("button", { name: "Send message" }));
  await waitFor(() => assert.deepEqual(opened, ["th-00000000000000ab"]));
  const started = net?.seen.find(
    (request) => request.method === "POST" && request.path === "/api/v1/sessions",
  )?.body as { text: string };
  assert.equal(started.text, "/review Review this launch change.");
  assert.deepEqual((started as unknown as { uploads: { name: string; data: string }[] }).uploads, [
    { name: "launch.txt", data: btoa("Launch evidence") },
  ]);
});

test("legacy: a stored review answer is a card, and Ask Follow-up puts @agent and its prompt in the box without sending", async () => {
  const ana = { id: "ana", display: "Ana", user: "ana" };
  open({ ...answered(ana), agent: "helper", answer: legacyReviewTurn.text }, "ana");
  const card = await screen.findByRole("region", { name: defaultCopy.reviewReport.title });
  // Never the JSON it came as.
  assert.ok(!screen.queryByText(/"format"/));
  const counts = within(card).getByRole("list", { name: defaultCopy.reviewReport.severity });
  assert.deepEqual(
    within(counts)
      .getAllByRole("listitem")
      .map((li) => li.textContent),
    ["1 error", "1 warning", "1 info"],
  );
  // Grouped by severity, errors first.
  const groups = ["Errors", "Warnings", "Info"].map((name) =>
    within(card).getByRole("region", { name }),
  );
  assert.equal(groups.length, 3);
  const pinned = within(card).getByRole("link", { name: /internal\/app\/slack\.go:298-304/ });
  assert.match(pinned.getAttribute("href") ?? "", /\/blob\/316c56f8.*#L298-L304$/);
  assert.equal(
    within(card).getByRole("link", { name: "Commit 316c56f" }).getAttribute("href"),
    "https://github.com/urmzd/humagen/commit/316c56f81540c3eaca02184173df322a48aebdd9",
  );
  assert.ok(within(card).getByText("go test -race ./internal/platform -run TestClientSync"));
  assert.ok(within(card).getByRole("region", { name: defaultCopy.reviewReport.comments }));
  assert.ok(within(card).getByRole("link", { name: "PostgreSQL advisory locks" }));

  const posts = () => net?.seen.filter((r) => r.method === "POST").length ?? 0;
  const before = posts();
  fireEvent.click(
    within(groups[1] as HTMLElement).getByRole("button", {
      name: defaultCopy.reviewReport.followUpLabel("Refresh gap is fixed at 250ms"),
    }),
  );
  await waitFor(() =>
    assert.equal(
      box().value,
      "@helper How does the 250ms refresh gap behave under a burst of unknown webhooks? ",
    ),
  );
  assert.equal(posts(), before);
});

test("legacy: a stored review answer copies as Markdown from its card", async () => {
  const ana = { id: "ana", display: "Ana", user: "ana" };
  const copied: string[] = [];
  const clipboard = Object.getOwnPropertyDescriptor(navigator, "clipboard");
  Object.defineProperty(navigator, "clipboard", {
    configurable: true,
    value: { writeText: async (t: string) => void copied.push(t) },
  });
  try {
    open({ ...answered(ana), agent: "helper", answer: legacyReviewTurn.text }, "ana");
    const card = await screen.findByRole("region", { name: defaultCopy.reviewReport.title });
    fireEvent.click(
      within(card).getByRole("button", { name: defaultCopy.reviewReport.copyMarkdown }),
    );
    await waitFor(() => assert.equal(copied.length, 1));
    assert.match(copied[0] ?? "", /^🔴 \*\*1 error\*\* 🟡 \*\*1 warning\*\* 🔵 \*\*1 info\*\*/);
    assert.match(copied[0] ?? "", /\| 🔴 Errors \| Lease is released before the socket closes \|/);
    assert.match(copied[0] ?? "", /\[internal\/app\/slack\.go:298-304\]\(https:\/\/github\.com\//);
    assert.ok(!(copied[0] ?? "").includes('"format"'));
    await within(card).findByText(defaultCopy.reviewReport.copied);
  } finally {
    if (clipboard) Object.defineProperty(navigator, "clipboard", clipboard);
    else delete (navigator as { clipboard?: unknown }).clipboard;
  }
});

test("legacy: a review answer still arriving shows its summary on a still card; one that ends unparsed is its text", () => {
  const { rerender } = render(
    <WebSurface>
      <AgentMessage turn={legacyReviewStreamingTurn} onAskAgent={() => {}} />
    </WebSurface>,
  );
  const card = screen.getByRole("region", { name: defaultCopy.reviewReport.title });
  assert.ok(within(card).getByText(defaultCopy.reviewReport.preparing));
  assert.ok(within(card).getByText(/Adds horizontal scaling/));
  assert.ok(!within(card).queryByRole("button"));
  assert.ok(!screen.queryByText(/"summary"/));
  const cut = { ...legacyReviewTurn, text: legacyReviewStreamingTurn.text };
  rerender(
    <WebSurface>
      <AgentMessage turn={cut} onAskAgent={() => {}} />
    </WebSurface>,
  );
  assert.ok(!screen.queryByRole("region", { name: defaultCopy.reviewReport.title }));
  assert.ok(screen.getByText(/"summary"/));
  cleanup();
});

test("legacy: a review answer where nobody may ask the agent shows each follow-up as words, with no button", () => {
  render(
    <WebSurface>
      <AgentMessage turn={legacyReviewTurn} />
    </WebSurface>,
  );
  const card = screen.getByRole("region", { name: defaultCopy.reviewReport.title });
  const details = screen.getByRole("button", { name: /^\d+ findings?$/ });
  assert.equal(details.getAttribute("aria-expanded"), "false");
  fireEvent.click(details);
  assert.equal(details.getAttribute("aria-expanded"), "true");
  assert.ok(!within(card).queryByRole("button", { name: defaultCopy.reviewReport.followUp }));
  assert.ok(
    within(card).getByText(
      "@github-agent Explain why the generation counter cannot skip a change.",
    ),
  );
  cleanup();
});

test("a review's pinned evidence opens the cited lines in place, read through the API", async () => {
  const asked: unknown[] = [];
  const lines = Array.from({ length: 13 }, (_, i) => `\tline(${295 + i}) // note`);
  const load = async (ref: {
    repo: string;
    sha: string;
    path: string;
    start: number;
    end: number;
  }) => {
    asked.push(ref);
    if (ref.path.endsWith("client_sync.go")) throw new Error("not granted");
    return { first: 295, start: 298, end: 304, lines, url: "https://github.com/x#L298-L304" };
  };
  render(
    <SourceContext.Provider value={load}>
      <WebSurface>
        <AgentMessage turn={legacyReviewTurn} onAskAgent={() => {}} />
      </WebSurface>
    </SourceContext.Provider>,
  );
  const details = screen.getByRole("button", { name: /^\d+ findings?$/ });
  assert.equal(details.getAttribute("aria-expanded"), "false");
  fireEvent.click(details);
  assert.equal(details.getAttribute("aria-expanded"), "true");
  const words = defaultCopy.reviewReport.source;
  const chip = screen.getByRole("button", { name: `${words.show} internal/app/slack.go:298-304` });
  assert.equal(chip.getAttribute("aria-expanded"), "false");
  fireEvent.click(chip);
  assert.equal(chip.getAttribute("aria-expanded"), "true");
  assert.deepEqual(asked, [
    {
      repo: "urmzd/humagen",
      sha: "316c56f81540c3eaca02184173df322a48aebdd9",
      path: "internal/app/slack.go",
      start: 298,
      end: 304,
    },
  ]);
  const excerpt = document.getElementById(chip.getAttribute("aria-controls") ?? "") as HTMLElement;
  await waitFor(() => assert.equal(excerpt.querySelectorAll("tr").length, 13));
  const rows = excerpt.querySelectorAll("tr");
  // Highlighted: the comment and the number are their own spans.
  assert.ok(rows[0]?.querySelector("span.italic")?.textContent?.startsWith("// note"));
  assert.equal(excerpt.querySelectorAll("tr[data-cited]").length, 7);
  assert.equal(rows[0]?.querySelector("td")?.textContent, "295");
  assert.equal(rows[3]?.textContent, "298\tline(298) // note");
  assert.equal(
    within(excerpt).getByRole("link", { name: words.open }).getAttribute("href"),
    "https://github.com/x#L298-L304",
  );
  // Closed again, the lines go; opened, a repository the server will not read says so.
  fireEvent.click(chip);
  assert.ok(!document.getElementById(excerpt.id));
  fireEvent.click(
    screen.getByRole("button", { name: `${words.show} internal/platform/client_sync.go:30` }),
  );
  await screen.findByText(words.failed);
  // A command is not a place in a file: it stays text.
  assert.ok(!screen.queryByRole("button", { name: /TestClientSync/ }));
  cleanup();
});

test("the console reads cited lines from the source route", async () => {
  net = stubChatFetch({
    "GET /api/v1/github/source": (_, q) => ({
      repo: q.get("repo"),
      sha: q.get("sha"),
      path: q.get("file"),
      first: 1,
      start: 2,
      end: 2,
      total: 3,
      lines: ["a", "b", "c"],
      url: "https://github.com/o/r/blob/x/a.go#L2-L2",
    }),
  });
  const got = await api.githubSource({
    repo: "o/r",
    sha: "x".repeat(40),
    path: "pkg/a.go",
    start: 2,
    end: 2,
  });
  assert.deepEqual(got.lines, ["a", "b", "c"]);
  assert.equal(
    net.seen[0]?.path,
    `/api/v1/github/source?repo=o%2Fr&sha=${"x".repeat(40)}&file=pkg%2Fa.go&start=2&end=2&context=3`,
  );
});

test("composer only, as a project's page draws it: no greeting, its own words, and what it starts is filed in the project", async () => {
  const { opened } = openChat(workspace("lead"), {
    startIn: "Globex",
    composerOnly: true,
    placeholder: "New session in Globex",
  });
  assert.ok(!screen.queryByRole("heading", { level: 1 }), "no greeting");
  assert.equal(box().getAttribute("placeholder"), "New session in Globex");
  fireEvent.change(box(), { target: { value: "Draft the renewal note" } });
  fireEvent.keyDown(box(), { key: "Enter" });
  await waitFor(() => assert.deepEqual(opened, ["th-00000000000000ab"]));
  const started = net?.seen.find((s) => s.method === "POST");
  assert.deepEqual(started?.body, {
    project: "Globex",
    text: "Draft the renewal note",
    approval_mode: "auto",
  });
});

test("the project picked in the settings menu files the first message there, and the composer keeps its plus control during the transition", async () => {
  const { opened } = openChat(workspace("lead"), {
    projects: [globex],
    personalProject: "Personal",
  });
  const menu = await settings();
  assert.match(menu.querySelector('[data-pane-row="project"]')?.textContent ?? "", /Personal/);
  pane(menu, "project");
  fireEvent.click(await within(menu).findByRole("button", { name: /Globex/, pressed: false }));
  // A project is one pick: the menu closes, and says the project when opened again.
  await waitFor(() => assert.equal(screen.queryByRole("dialog", { name: chat.menu }), null));
  assert.match(
    (await settings()).querySelector('[data-pane-row="project"]')?.textContent ?? "",
    /Globex/,
  );
  fireEvent.keyDown(document.activeElement as Element, { key: "Escape" });
  fireEvent.change(box(), { target: { value: "What changed this week?" } });
  fireEvent.keyDown(box(), { key: "Enter" });
  await waitFor(() => assert.deepEqual(opened, ["th-00000000000000ab"]));
  const started = net?.seen.find((s) => s.method === "POST" && s.path === "/api/v1/sessions");
  assert.equal((started?.body as { project?: string }).project, "Globex");
  // What the conversation's loading screen draws in the bar's place: the bar and its footer together.
  const left_behind = takeDeparture();
  assert.ok(left_behind, "Home remembered its bar as it left");
  assert.match(left_behind.html, /data-plus-button/);
  assert.doesNotMatch(left_behind.html, /data-layer="ai-notice"/);
  assert.match(left_behind.html, /humagen-composer-row/);
});

test("the bar offers skills that may fit a draft, and picking one writes it ahead of the words", async () => {
  const asked: unknown[] = [];
  openChat(
    workspace("lead"),
    { suggestSkills: true },
    {
      "POST /api/v1/skills/suggestions": (body) => {
        asked.push(body);
        return {
          enabled: true,
          skills: [
            { name: "review", description: "Reviews a change", argument_hint: "", from: "" },
          ],
        };
      },
    },
  );
  fireEvent.change(box(), { target: { value: "Look over the login change for leaks" } });
  const pick = await screen.findByRole("button", { name: defaultCopy.threads.pickSkill("review") });
  // Home starts a private conversation, and says so.
  assert.equal((asked[0] as { visibility?: string }).visibility, "private");
  fireEvent.click(pick);
  await waitFor(() => assert.equal(box().value, "$review Look over the login change for leaks"));
});

test("without skill suggestions turned on, the bar never asks for them", async () => {
  openChat(workspace("lead"));
  fireEvent.change(box(), { target: { value: "Look over the login change for leaks" } });
  await new Promise((resolve) => setTimeout(resolve, 700));
  assert.equal(
    net?.seen.some((r) => r.path.startsWith("/api/v1/skills/suggestions")),
    false,
  );
  assert.equal(screen.queryByText(defaultCopy.threads.skillsSuggested), null);
});

test("a submit_review call is drawn as the review card, keyed by its tool name", () => {
  render(
    <WebSurface>
      <AgentMessage turn={reviewToolTurn} onAskAgent={() => {}} />
    </WebSurface>,
  );
  try {
    const card = screen.getByRole("region", { name: defaultCopy.reviewReport.title });
    assert.ok(within(card).getByText(defaultCopy.reviewReport.verdict.request_changes));
    const counts = within(card).getByRole("list", { name: defaultCopy.reviewReport.severity });
    assert.deepEqual(
      within(counts)
        .getAllByRole("listitem")
        .map((li) => li.textContent),
      ["1 error", "1 warning", "1 info"],
    );
    const details = screen.getByRole("button", { name: /^\d+ findings?$/ });
    assert.equal(details.getAttribute("aria-expanded"), "false");
    fireEvent.click(details);
    assert.equal(details.getAttribute("aria-expanded"), "true");
    assert.ok(within(card).getByRole("region", { name: "Errors" }));
    assert.ok(within(card).getByText(/a second replica can take the lease/));
    assert.ok(within(card).getByText(/Make the gap a spec field/));
    // The place opens the line in the pull request's changed files.
    const place = within(card).getByRole("link", { name: /internal\/app\/slack\.go:298/ });
    assert.equal(
      place.getAttribute("href"),
      `https://github.com/urmzd/humagen/pull/212/files#diff-${sha256Hex("internal/app/slack.go")}R298`,
    );
    assert.equal(
      within(card).getByRole("link", { name: "urmzd/humagen#212" }).getAttribute("href"),
      "https://github.com/urmzd/humagen/pull/212#pullrequestreview-4100",
    );
    // The agent's answer is prose, drawn as words beside the card.
    assert.ok(screen.getByText(/requested one fix before it merges/));
    // The other step stays an ordinary step row.
    assert.equal(screen.getAllByTestId("step-group").length, 1);
  } finally {
    cleanup();
  }
});

test("a refused submit_review is an ordinary failed step, and only the accepted call is a card", () => {
  render(
    <WebSurface>
      <AgentMessage turn={reviewToolRefusedTurn} />
    </WebSurface>,
  );
  try {
    assert.equal(screen.getAllByRole("region", { name: defaultCopy.reviewReport.title }).length, 1);
    assert.equal(screen.getAllByTestId("step-group").length, 1);
    assert.ok(!screen.queryByText(defaultCopy.reviewReport.verdict.approve));
    assert.ok(screen.getByText(defaultCopy.reviewReport.verdict.request_changes));
  } finally {
    cleanup();
  }
});

test("a submit_review still running is a still card with what it has", () => {
  render(
    <WebSurface>
      <AgentMessage turn={reviewToolPendingTurn} />
    </WebSurface>,
  );
  try {
    const card = screen.getByRole("region", { name: defaultCopy.reviewReport.title });
    assert.ok(within(card).getByText(defaultCopy.reviewReport.preparing));
    assert.ok(within(card).getByText(/Adds horizontal scaling/));
    assert.ok(!within(card).queryByRole("button"));
    assert.ok(!within(card).queryByText(defaultCopy.reviewReport.verdict.request_changes));
  } finally {
    cleanup();
  }
});

test("a submitted review copies as the Markdown its card shows", async () => {
  const copied: string[] = [];
  const clipboard = Object.getOwnPropertyDescriptor(navigator, "clipboard");
  Object.defineProperty(navigator, "clipboard", {
    configurable: true,
    value: { writeText: async (t: string) => void copied.push(t) },
  });
  render(
    <WebSurface>
      <AgentMessage turn={reviewToolTurn} />
    </WebSurface>,
  );
  try {
    const card = screen.getByRole("region", { name: defaultCopy.reviewReport.title });
    fireEvent.click(
      within(card).getByRole("button", { name: defaultCopy.reviewReport.copyMarkdown }),
    );
    await waitFor(() => assert.equal(copied.length, 1));
    assert.match(copied[0] ?? "", /^\*\*Changes requested\*\* 🔴 \*\*1 error\*\*/);
    assert.match(copied[0] ?? "", /### 🔴 Lease is released before the socket closes/);
  } finally {
    cleanup();
    if (clipboard) Object.defineProperty(navigator, "clipboard", clipboard);
    else delete (navigator as { clipboard?: unknown }).clipboard;
  }
});

test("the coordinator speaks flat, groups adjacent delegations and keeps a direct agent named", () => {
  const turn = emptyTurn("flat", { name: "humagen" });
  turn.text = "I compared both results.";
  turn.status = "done";
  turn.tasks = ["research", "review"].map((name) => ({
    id: name,
    title: name,
    subagent: { name },
    status: "complete",
    at: 0,
  }));
  const draw = (flat: boolean) => (
    <WebSurface onAction={() => {}}>
      <InlineCallContext.Provider value={(task) => <div>{task.title} details</div>}>
        <AgentMessage turn={turn} coordinator={flat} disclaimer={false} onAskAgent={() => {}} />
      </InlineCallContext.Provider>
    </WebSurface>
  );
  const page = render(draw(true));
  assert.equal(page.container.querySelector("header"), null);
  assert.ok(screen.getByText("I compared both results."));
  const group = screen.getByText("2 agents worked").closest("details");
  assert.ok(group);
  assert.equal(group.open, false);
  fireEvent.click(group.querySelector("summary")!);
  assert.equal(group.open, true);
  assert.ok(within(group).getByText("review details"));
  page.rerender(draw(false));
  assert.ok(page.container.querySelector("header"));
});

test("a flat coordinator still exposes a keyboard-accessible stop button", () => {
  const turn = emptyTurn("working", { name: "humagen" });
  turn.status = "working";
  let stopped = false;
  render(
    <WebSurface onAction={() => {}}>
      <AgentMessage
        turn={turn}
        coordinator
        stop={{
          onStop: () => {
            stopped = true;
          },
        }}
      />
    </WebSurface>,
  );
  fireEvent.click(screen.getByRole("button", { name: "Stop humagen" }));
  assert.ok(stopped);
});
