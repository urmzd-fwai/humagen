import assert from "node:assert/strict";
import { afterEach, test } from "node:test";
import { defaultCopy } from "@humagen/components";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { useState } from "react";
import type { AgentSession } from "../../../packages/client/src/generated/types.ts";
import { keepCrew } from "./agentJobs.ts";
import type { Revision, ThreadPage } from "./api.ts";
import { stubEventSource, stubFetch } from "./dom.ts";
import { tree } from "./projects.fixtures.ts";
import { ThreadRoom } from "./Room.tsx";
import { sessionPage } from "./sessionAdapter.ts";
import {
  HandoffEvent,
  handoffOptions,
  SessionHandoff,
  unansweredLine,
  WhoAnswersEvent,
} from "./WhoAnswers.tsx";

let net: ReturnType<typeof stubFetch> | undefined;
let restoreEvents: (() => void) | undefined;
afterEach(() => {
  cleanup();
  net?.restore();
  net = undefined;
  restoreEvents?.();
  restoreEvents = undefined;
  keepCrew({ jobs: {}, builtin: [] });
});

const words = defaultCopy.whoAnswers;
const coordination = defaultCopy.workbench.coordination;

/** A workspace as a current server lists it: the platform roles are `specialist`, as its reviewers are. */
const agents = [
  { name: "lead", description: "Leads the work." },
  { name: "helper" },
  { name: "screens-writer", description: "Writes the screens." },
  { name: "architect-reviewer", description: "Checks boundaries and contracts." },
  { name: "approver" },
  { name: "housekeeper" },
  { name: "skill-runner" },
];
const builtin = ["approver", "housekeeper", "skill-runner", "architect-reviewer"];
const current = () =>
  keepCrew({
    builtin,
    jobs: {
      lead: "custom",
      helper: "custom",
      "screens-writer": "custom",
      "architect-reviewer": "specialist",
      approver: "specialist",
      housekeeper: "specialist",
      "skill-runner": "specialist",
    },
  });

/**
 * The session as the server answers it, coordinated by `agent`, handed `from`
 * one agent when it was: the handoff in its transcript, and the agent it came
 * from on its coordinator, read from the whole transcript.
 */
const session = (agent: string, from?: string) => ({
  id: "s_1",
  agent,
  parent: "console://x",
  project: "",
  title: "t",
  status: "done",
  updated_at: "2026-12-01T00:00:00Z",
  conversation: {},
  thread: { id: "s_1", project: "", channel: "general", visibility: "private", participants: [] },
  messages: from
    ? [
        {
          message: {
            id: "m-9",
            thread: "s_1",
            by: "ada",
            name: "Ada",
            text: "",
            mentions: [],
            via: "console",
            at: "2026-12-01T00:00:00Z",
            handoff: { from, to: agent },
          },
        },
      ]
    : [],
  children: [],
  links: [],
  people: [],
  cursor: "",
  who_answers: { mode: "agent", chosen: false, default: "agent", router: true },
  coordinator: { agent, from: "thread", ...(from ? { previous: from } : {}) },
});

/** A handoff message in a transcript, from one agent to another. */
const handoffTurn = (id: string, from: string, to: string) => ({
  message: {
    id,
    thread: "s_1",
    by: "ada",
    name: "Ada",
    text: "",
    mentions: [],
    via: "console",
    at: "2026-12-01T00:00:00Z",
    handoff: { from, to },
  },
});

const refusal = (status: number, detail: string) =>
  new Response(JSON.stringify({ detail }), {
    status,
    headers: { "content-type": "application/problem+json" },
  });

/** A request the test answers when it says. */
function held() {
  let answer: (out: unknown) => void = () => {};
  const promise = new Promise<unknown>((resolve) => {
    answer = resolve;
  });
  return { promise, answer: (out: unknown) => answer(out) };
}

/** The pane as Room draws it: the coordinator is the one the last page from the server names. */
function Pane({
  pages,
  ...props
}: Partial<Parameters<typeof SessionHandoff>[0]> & { pages: ThreadPage[] }) {
  const [coordinator, setCoordinator] = useState(props.coordinator ?? "lead");
  return (
    <SessionHandoff
      thread="s_1"
      agents={agents}
      {...props}
      coordinator={coordinator}
      onHandedOff={(next) => {
        pages.push(next);
        setCoordinator(next.coordinator?.agent ?? next.answers.agent);
      }}
    />
  );
}

function draw(props: Partial<Parameters<typeof SessionHandoff>[0]> = {}) {
  const pages: ThreadPage[] = [];
  const view = render(<Pane pages={pages} {...props} />);
  return { pages, view };
}

const trigger = () => screen.getByRole("button", { name: words.handOffLabel });
const open = () => fireEvent.click(trigger());
const optionNames = () =>
  within(screen.getByRole("listbox", { name: words.handOffLabel }))
    .getAllByRole("option")
    .map((o) => o.getAttribute("aria-label"));
const pick = (name: string) =>
  fireEvent.click(
    within(screen.getByRole("listbox")).getByRole("option", { name: new RegExp(`@${name}\\b`) }),
  );
const handOff = () => document.querySelector<HTMLButtonElement>("[data-hand-to]");
const keepIt = () => screen.getByRole("button", { name: defaultCopy.confirm.keep });
const status = () => screen.getByRole("status").textContent ?? "";
/** What the status says to assistive technology: its text, less what is hidden from it. */
const said = () => {
  const region = screen.getByRole("status").cloneNode(true) as HTMLElement;
  for (const hidden of region.querySelectorAll("[aria-hidden=true]")) hidden.remove();
  return region.textContent ?? "";
};
const backButton = () => document.querySelector<HTMLButtonElement>("[data-hand-back]");
const posts = () => net?.seen.filter((r) => r.method === "POST") ?? [];

test("Hand Off is an underlined text action that opens a menu, with no arrow and no count", () => {
  current();
  draw();
  const control = trigger();
  assert.equal(control.textContent, words.handOff);
  assert.equal(control.getAttribute("aria-haspopup"), "listbox");
  assert.ok(control.className.includes("underline"), "it reads as something to press");
  assert.ok(control.className.includes("pointer-coarse:min-h-11"), "44px on a touch screen");
  assert.equal(document.querySelector("details, summary, input[type=radio]"), null);
  open();
  assert.equal(control.getAttribute("aria-expanded"), "true");
});

test("the menu offers the session's own agents first and never a platform role or the coordinator", () => {
  current();
  draw({
    coordinator: "lead",
    previous: "screens-writer",
    specialists: ["architect-reviewer", "screens-writer"],
    defaultAgent: "helper",
    defaultFrom: "project:Field",
  });
  open();
  assert.deepEqual(optionNames(), [
    `Screens Writer, @screens-writer, ${words.previousCoordinator}`,
    `Architect Reviewer, @architect-reviewer, ${words.specialist}`,
    "Helper, @helper",
  ]);
  const list = screen.getByRole("listbox");
  // Each group is labelled, so a screen reader hears where a row sits.
  const groups = within(list).getAllByRole("group");
  assert.deepEqual(
    groups.map(
      (g) => document.getElementById(g.getAttribute("aria-labelledby") ?? "")?.textContent,
    ),
    [words.inSession, coordination.from.project],
  );
  // The previous coordinator is one Enter away.
  assert.equal(
    list.getAttribute("aria-activedescendant"),
    within(list).getAllByRole("option")[0]?.id,
  );
});

test("with one group the list is flat, named by display name with the handle or description under it", () => {
  current();
  draw({ coordinator: "helper" });
  open();
  const list = screen.getByRole("listbox");
  assert.equal(within(list).queryAllByRole("group").length, 0);
  const rows = within(list).getAllByRole("option");
  assert.deepEqual(
    rows.map((r) => r.textContent),
    [
      "Architect ReviewerChecks boundaries and contracts.",
      "LeadLeads the work.",
      "Screens WriterWrites the screens.",
    ],
  );
});

test("an older server's platform roles are known by their jobs, and a workspace's own housekeeper is offered", () => {
  keepCrew({
    jobs: { approver: "approval", housekeeper: "custom", "skill-runner": "skill_runner" },
    builtin,
  });
  const names = handoffOptions({ agents, coordinator: "lead" }).map((o) => o.value);
  assert.ok(!names.includes("approver"));
  assert.ok(!names.includes("skill-runner"));
  assert.ok(
    names.includes("housekeeper"),
    "an agent the workspace made under that name takes work",
  );
  // A built-in that is no role, such as a reviewer, may coordinate.
  assert.ok(names.includes("architect-reviewer"));
});

test("past eight agents the menu filters by name or @handle, as a combobox over the list", () => {
  current();
  const many = Array.from({ length: 10 }, (_, i) => ({ name: `agent-${i}` }));
  draw({ agents: [...many, { name: "lead" }] });
  open();
  const filter = screen.getByRole("combobox", { name: words.handOffFilter });
  assert.equal(document.activeElement, filter, "a mouse opens it on the filter");
  assert.equal(filter.getAttribute("aria-controls"), screen.getByRole("listbox").id);
  assert.equal(filter.getAttribute("aria-expanded"), "true");
  assert.ok(filter.getAttribute("aria-activedescendant"));
  fireEvent.change(filter, { target: { value: "@agent-7" } });
  assert.deepEqual(optionNames(), ["Agent 7, @agent-7"]);
  // Escape clears the filter and goes no further: on a phone the pane is a sheet it would close.
  assert.equal(fireEvent.keyDown(filter, { key: "Escape" }), false);
  assert.equal((filter as HTMLInputElement).value, "");
  assert.ok(screen.getByRole("listbox"), "the menu is still open");
});

test("a pick sends nothing: it asks the question, with Hand Off focused", () => {
  current();
  net = stubFetch({});
  draw({ previous: "screens-writer" });
  open();
  pick("screens-writer");
  assert.equal(posts().length, 0);
  const group = screen.getByRole("group", { name: words.handOffAsk("Screens Writer") });
  assert.ok(within(group).getByText(words.handOffWhat));
  const send = handOff();
  assert.equal(document.activeElement, send);
  assert.equal(send?.getAttribute("aria-label"), words.handOffTo("Screens Writer"));
  assert.equal(send?.textContent?.startsWith(words.handOff), true);
  assert.ok(send?.className.includes("bg-primary"), "the console's own primary button");
  assert.equal(screen.queryByRole("button", { name: words.handOffLabel }), null);
});

test("Keep It and Escape put the question away and focus Hand Off again", () => {
  current();
  draw();
  open();
  pick("helper");
  fireEvent.click(keepIt());
  assert.equal(document.activeElement, trigger());
  open();
  pick("helper");
  assert.equal(fireEvent.keyDown(handOff() as HTMLElement, { key: "Escape" }), false);
  assert.equal(handOff(), null);
  assert.equal(document.activeElement, trigger());
});

test("a key that picked does not also send: a held Enter and a Space coming up are ignored", () => {
  current();
  draw();
  open();
  pick("helper");
  const send = handOff() as HTMLElement;
  assert.equal(fireEvent.keyDown(send, { key: "Enter", repeat: true }), false);
  assert.equal(fireEvent.keyUp(send, { key: " " }), false);
  // A Space pressed on the button itself still presses it.
  fireEvent.keyDown(send, { key: " " });
  assert.equal(fireEvent.keyUp(send, { key: " " }), true);
});

test("while it is sent, it says so, both buttons are aria-disabled and focus stays", async () => {
  current();
  const answer = held();
  net = stubFetch({ "POST /api/v1/sessions/s_1/handoff": () => answer.promise });
  const { pages } = draw();
  open();
  pick("helper");
  const send = handOff() as HTMLButtonElement;
  fireEvent.click(send);
  await waitFor(() => assert.equal(send.getAttribute("aria-disabled"), "true"));
  assert.equal(send.disabled, false, "a disabled button would drop focus to the page");
  assert.equal(document.activeElement, send);
  assert.equal(keepIt().getAttribute("aria-disabled"), "true");
  assert.equal(send.getAttribute("aria-label"), words.handingOffTo("Helper"));
  assert.ok(send.textContent?.startsWith(words.handingOff));
  assert.equal(status(), words.handingOffTo("Helper"));
  // Pressing again sends nothing more, and Keep It does nothing.
  fireEvent.click(send);
  fireEvent.click(keepIt());
  assert.equal(posts().length, 1);
  assert.equal(pages.length, 0, "nothing looks done before the server answers");
  answer.answer(session("helper", "lead"));
  await waitFor(() => assert.equal(pages.length, 1));
});

test("a handoff that went through says so, focuses Hand Off, and offers Hand Back to the agent it came from", async () => {
  current();
  net = stubFetch({
    "POST /api/v1/sessions/s_1/handoff": (body) => {
      const to = (body as { agent: string }).agent;
      return session(to, to === "helper" ? "lead" : "helper");
    },
  });
  const { pages } = draw();
  open();
  pick("helper");
  fireEvent.click(handOff() as HTMLElement);
  await waitFor(() => assert.equal(pages.length, 1));
  assert.deepEqual(posts()[0]?.body, { agent: "helper" });
  // The pane draws the coordinator from the page the server gave back.
  assert.equal(pages[0]?.coordinator?.agent, "helper");
  assert.equal(status(), words.handedTo("Helper"));
  assert.equal(document.activeElement, trigger());
  const back = screen.getByRole("button", { name: words.handBackTo("Lead") });
  assert.equal(back.textContent?.startsWith(words.handBack), true);
  // Hand Back is no part of what the status says.
  assert.equal(screen.getByRole("status").contains(back), false);
  fireEvent.click(back);
  await waitFor(() => assert.equal(pages.length, 2));
  assert.deepEqual(posts()[1]?.body, { agent: "lead" });
});

test("Hand Back goes to the agent the server records, whatever turns the answer holds", async () => {
  current();
  // An answer whose turns hold an older handoff to helper, from screens-writer,
  // and not the newest: the server records that helper came from lead.
  const older = {
    ...session("helper"),
    messages: [handoffTurn("m-1", "screens-writer", "helper")],
    coordinator: { agent: "helper", from: "thread", previous: "lead" },
  };
  net = stubFetch({ "POST /api/v1/sessions/s_1/handoff": () => older });
  const { pages } = draw();
  open();
  pick("helper");
  fireEvent.click(handOff() as HTMLElement);
  await waitFor(() => assert.equal(pages.length, 1));
  assert.ok(screen.getByRole("button", { name: words.handBackTo("Lead") }));
  assert.equal(backButton()?.getAttribute("data-hand-back"), "lead");
});

test("with no agent recorded as handed from, there is no Hand Back, even with a handoff in the turns", async () => {
  current();
  // A long session's page that holds an older handoff to helper: the server
  // records none, as when the reader may not read the agent it came from.
  const unrecorded = {
    ...session("helper"),
    messages: [handoffTurn("m-1", "screens-writer", "helper")],
  };
  net = stubFetch({ "POST /api/v1/sessions/s_1/handoff": () => unrecorded });
  const { pages } = draw();
  open();
  pick("helper");
  fireEvent.click(handOff() as HTMLElement);
  await waitFor(() => assert.equal(pages.length, 1));
  assert.equal(status(), words.handedTo("Helper"));
  assert.equal(backButton(), null, "no Hand Back to an agent the server does not name");
});

test("Hand Back says it is sending and keeps focus while it waits", async () => {
  current();
  const answer = held();
  let calls = 0;
  net = stubFetch({
    "POST /api/v1/sessions/s_1/handoff": () =>
      ++calls === 1 ? session("helper", "lead") : answer.promise,
  });
  const { pages } = draw();
  open();
  pick("helper");
  fireEvent.click(handOff() as HTMLElement);
  await waitFor(() => assert.equal(pages.length, 1));
  const back = screen.getByRole("button", { name: words.handBackTo("Lead") });
  back.focus();
  fireEvent.click(back);
  await waitFor(() => assert.equal(back.getAttribute("aria-disabled"), "true"));
  assert.equal(back.getAttribute("aria-label"), words.handingBackTo("Lead"));
  assert.ok(back.textContent?.startsWith(words.handingBack));
  assert.equal(document.activeElement, back);
  // What went through before stays in sight, so nothing moves, but the status says only the request.
  assert.ok(status().includes(words.handedTo("Helper")));
  assert.equal(said(), words.handingBackTo("Lead"));
  answer.answer(session("lead", "helper"));
  await waitFor(() => assert.equal(pages.length, 2));
  // A Hand Back is not offered to undo itself: the next way on is Hand Off.
  assert.equal(said(), words.handedTo("Lead"));
  assert.equal(backButton(), null);
  assert.equal(document.activeElement, trigger());
});

test("a Hand Back that failed says so, keeps focus on Hand Back, and tries again from there", async () => {
  current();
  let calls = 0;
  net = stubFetch({
    "POST /api/v1/sessions/s_1/handoff": () =>
      ++calls === 1
        ? session("helper", "lead")
        : calls === 2
          ? refusal(500, "boom")
          : session("lead", "helper"),
    "GET /api/v1/sessions/s_1": () => session("helper", "lead"),
  });
  const { pages } = draw();
  open();
  pick("helper");
  fireEvent.click(handOff() as HTMLElement);
  await waitFor(() => assert.equal(pages.length, 1));
  const back = backButton() as HTMLButtonElement;
  back.focus();
  fireEvent.click(back);
  const alert = await screen.findByRole("alert");
  assert.equal(alert.textContent, words.handOffFailed.replace("{agent}", "Helper"));
  assert.equal(document.activeElement, back, "focus stays on Hand Back, which is the retry");
  assert.equal(back.hasAttribute("aria-disabled"), false);
  assert.ok(back.getAttribute("aria-describedby")?.split(" ").includes(alert.id));
  fireEvent.click(back);
  await waitFor(() => assert.equal(pages.at(-1)?.coordinator?.agent, "lead"));
  assert.deepEqual(posts()[2]?.body, { agent: "lead" });
  assert.equal(screen.queryByRole("alert"), null);
});

for (const code of [400, 403]) {
  test(`a Hand Back refused with a ${code} shows the server's words, takes Hand Back away and focuses Hand Off`, async () => {
    current();
    let calls = 0;
    net = stubFetch({
      "POST /api/v1/sessions/s_1/handoff": () =>
        ++calls === 1
          ? session("helper", "lead")
          : refusal(code, "You may not change this session."),
    });
    const { pages } = draw();
    open();
    pick("helper");
    fireEvent.click(handOff() as HTMLElement);
    await waitFor(() => assert.equal(pages.length, 1));
    const back = backButton() as HTMLButtonElement;
    back.focus();
    fireEvent.click(back);
    assert.equal(
      (await screen.findByRole("alert")).textContent,
      "You may not change this session.",
    );
    assert.equal(backButton(), null, "trying again cannot help");
    assert.equal(document.activeElement, trigger());
    assert.equal(said(), words.handedTo("Helper"), "what went through still stands");
    assert.equal(
      net?.seen.some((r) => r.method === "GET"),
      false,
    );
  });
}

test("a failure keeps the question, says who still coordinates once the session is read again, and retries", async () => {
  current();
  let fails = true;
  net = stubFetch({
    "POST /api/v1/sessions/s_1/handoff": () =>
      fails ? refusal(500, "boom") : session("helper", "lead"),
    "GET /api/v1/sessions/s_1": () => session("lead"),
  });
  const { pages } = draw();
  open();
  pick("helper");
  const send = handOff() as HTMLButtonElement;
  fireEvent.click(send);
  const alert = await screen.findByRole("alert");
  assert.equal(alert.textContent, words.handOffFailed.replace("{agent}", "Lead"));
  assert.equal(document.activeElement, send, "focus stays on Hand Off, which is the retry");
  assert.equal(send.hasAttribute("aria-disabled"), false);
  assert.ok(send.getAttribute("aria-describedby")?.includes(alert.id));
  assert.ok(screen.getByRole("group", { name: words.handOffAsk("Helper") }));
  fails = false;
  fireEvent.click(send);
  await waitFor(() => assert.equal(pages.at(-1)?.coordinator?.agent, "helper"));
  assert.equal(posts().length, 2);
});

test("a failure after someone else handed the session on names who coordinates now, without 'still'", async () => {
  current();
  net = stubFetch({
    "POST /api/v1/sessions/s_1/handoff": () => refusal(500, "boom"),
    "GET /api/v1/sessions/s_1": () => session("screens-writer", "lead"),
  });
  const { pages } = draw();
  open();
  pick("helper");
  fireEvent.click(handOff() as HTMLElement);
  const alert = await screen.findByRole("alert");
  assert.equal(alert.textContent, words.handOffFailedMoved("Screens Writer"));
  assert.doesNotMatch(alert.textContent ?? "", /still/);
  assert.equal(pages.at(-1)?.coordinator?.agent, "screens-writer");
  assert.ok(handOff(), "Hand Off stays, to try again");
});

test("a handoff the server answers with another agent coordinating says who coordinates now", async () => {
  current();
  // Someone else's handoff landed after this one.
  net = stubFetch({
    "POST /api/v1/sessions/s_1/handoff": () => session("screens-writer", "helper"),
  });
  const { pages } = draw();
  open();
  pick("helper");
  fireEvent.click(handOff() as HTMLElement);
  await waitFor(() => assert.equal(pages.length, 1));
  assert.equal(said(), words.coordinatesNow("Screens Writer"));
  assert.doesNotMatch(status(), new RegExp(words.handedTo("Helper")));
  assert.equal(backButton(), null, "no way back from a handoff this one did not make");
  assert.equal(handOff(), null);
  assert.equal(document.activeElement, trigger());
});

test("a failure answered after the handoff was made is a handoff that went through", async () => {
  current();
  net = stubFetch({
    "POST /api/v1/sessions/s_1/handoff": () => refusal(502, "lost"),
    "GET /api/v1/sessions/s_1": () => session("helper", "lead"),
  });
  const { pages } = draw();
  open();
  pick("helper");
  fireEvent.click(handOff() as HTMLElement);
  await waitFor(() => assert.equal(status(), words.handedTo("Helper")));
  assert.equal(pages.at(-1)?.coordinator?.agent, "helper");
  assert.equal(screen.queryByRole("alert"), null);
});

test("a failure the session cannot be read after says only that it could not be confirmed", async () => {
  current();
  net = stubFetch({
    "POST /api/v1/sessions/s_1/handoff": () => refusal(503, "down"),
    "GET /api/v1/sessions/s_1": () => refusal(503, "down"),
  });
  draw();
  open();
  pick("helper");
  fireEvent.click(handOff() as HTMLElement);
  assert.equal((await screen.findByRole("alert")).textContent, words.handOffUnconfirmed);
  assert.ok(handOff(), "Hand Off stays, to try again");
});

for (const status of [400, 403]) {
  test(`a ${status} shows the server's own words and no retry`, async () => {
    current();
    net = stubFetch({
      "POST /api/v1/sessions/s_1/handoff": () => refusal(status, "@helper is not available here."),
    });
    draw();
    open();
    pick("helper");
    fireEvent.click(handOff() as HTMLElement);
    assert.equal((await screen.findByRole("alert")).textContent, "@helper is not available here.");
    assert.equal(handOff(), null, "trying again cannot help");
    assert.equal(document.activeElement, keepIt());
    assert.equal(
      net?.seen.some((r) => r.method === "GET"),
      false,
    );
  });
}

test("with no other agent it says so in place of Hand Off", () => {
  current();
  draw({ agents: [{ name: "lead" }, { name: "approver" }] });
  assert.equal(screen.getByText(words.handOffNone).hasAttribute("data-empty"), true);
  assert.equal(screen.queryByRole("button", { name: words.handOffLabel }), null);
});

test("while the agents load Hand Off waits, and when they cannot be read it offers Retry", () => {
  current();
  const { view } = draw({ agents: null });
  assert.equal(trigger().getAttribute("aria-disabled"), "true");
  fireEvent.click(trigger());
  assert.equal(screen.queryByRole("listbox"), null, "it opens on nothing while it waits");
  let retried = 0;
  view.rerender(<Pane pages={[]} agents={null} failed onRetry={() => retried++} />);
  assert.ok(screen.getByText(words.handOffUnread).closest("[data-empty]"));
  fireEvent.click(screen.getByRole("button", { name: defaultCopy.retry }));
  assert.equal(retried, 1);
});

test("Retry keeps focus: on Hand Off while the agents are read again, and on Retry if they fail again", () => {
  current();
  const { view } = draw({ agents: null, failed: true, onRetry: () => {} });
  const retry = () => screen.getByRole("button", { name: defaultCopy.retry });
  retry().focus();
  fireEvent.click(retry());
  // The read starts again: Retry goes, and Hand Off, waiting, takes focus.
  view.rerender(<Pane pages={[]} agents={null} onRetry={() => {}} />);
  assert.equal(document.activeElement, trigger());
  assert.equal(trigger().getAttribute("aria-disabled"), "true");
  // They cannot be read again: Retry is back, with focus.
  view.rerender(<Pane pages={[]} agents={null} failed onRetry={() => {}} />);
  assert.equal(document.activeElement, retry());
  fireEvent.click(retry());
  view.rerender(<Pane pages={[]} agents={null} onRetry={() => {}} />);
  assert.equal(document.activeElement, trigger());
  // Read: Hand Off keeps focus, ready.
  view.rerender(<Pane pages={[]} agents={agents} onRetry={() => {}} />);
  assert.equal(document.activeElement, trigger());
  assert.equal(trigger().hasAttribute("aria-disabled"), false);
});

test("a question about an agent that now coordinates goes away when the session changes elsewhere", () => {
  current();
  const view = render(
    <SessionHandoff thread="s_1" coordinator="lead" agents={agents} onHandedOff={() => {}} />,
  );
  open();
  pick("helper");
  view.rerender(
    <SessionHandoff thread="s_1" coordinator="helper" agents={agents} onHandedOff={() => {}} />,
  );
  assert.equal(handOff(), null);
  assert.equal(document.activeElement, trigger());
});

/** The session as Ana, who started it, reads it in its room: a root, or a child of `parent`. */
function roomSession({ parent = "", readOnly = false } = {}): AgentSession {
  const at = "2026-12-01T00:00:00Z";
  return {
    ...session("lead"),
    thread: {
      id: "s_1",
      project: "",
      channel: "general",
      visibility: "private",
      participants: [{ kind: "person", name: "ana", owner: true, at }],
      session: { agent: "lead", parent },
      ...(readOnly ? { read_only: true } : {}),
      version: 1,
      created_by: "ana",
      created_at: at,
      updated_at: at,
    },
  } as unknown as AgentSession;
}

const revisions: Revision[] = agents.map(({ name, description }) => ({
  rev: 1,
  spec: {
    name,
    description: description ?? "",
    provider: "offline",
    model: "offline",
    system_prompt: "Do it.",
    access: { spawn: [] },
  },
  created_at: "2026-12-01T00:00:00Z",
  created_by: "ana",
  hash: name,
}));

/** The room with its Details open, once the project's agents were read. */
async function room(read: AgentSession, canRun = true) {
  current();
  restoreEvents = stubEventSource();
  net = stubFetch({
    "GET /api/v1/sessions/s_1": () => read,
    "GET /api/v1/projects/~/agents": () => ({
      available: { all: true, names: agents.map((a) => a.name) },
      homes: [],
      default_resolved: null,
    }),
  });
  render(
    <ThreadRoom
      id="s_1"
      me="ana"
      initial={sessionPage(read)}
      agents={revisions}
      projects={tree}
      root={null}
      workspaceName="Acme"
      canRun={canRun}
      view={{ panel: "details" }}
      onView={() => {}}
      onOpenChannel={() => {}}
      onOpenThread={() => {}}
      onChanged={() => {}}
      tick={0}
    />,
  );
  const section = await screen.findByRole("region", { name: coordination.title });
  await waitFor(() => assert.ok(net?.seen.some((r) => r.path === "/api/v1/projects/~/agents")));
  await new Promise((r) => setTimeout(r, 50));
  return section;
}

test("the room offers Hand Off under Who coordinates to whoever started a root session", async () => {
  const section = await room(roomSession());
  assert.ok(
    await within(section).findByRole("button", { name: words.handOffLabel }),
    "the room draws Hand Off where a person may hand the session off",
  );
});

test("the room tags the previous coordinator the server records when the turns it read hold no handoff", async () => {
  // A long session: its newest page holds none of the turns before the handoff.
  const read = {
    ...roomSession(),
    coordinator: { agent: "lead", from: "thread", previous: "screens-writer" },
  } as unknown as AgentSession;
  const section = await room(read);
  fireEvent.click(await within(section).findByRole("button", { name: words.handOffLabel }));
  assert.equal(optionNames()[0], `Screens Writer, @screens-writer, ${words.previousCoordinator}`);
});

test("the room tags the previous coordinator the server records, not one from the turns it read", async () => {
  // A long session whose newest page reaches back to no handoff, and an older
  // part of it, read around a linked message, that holds an older handoff to
  // lead from helper: the server records that lead came from screens-writer.
  const read = {
    ...roomSession(),
    messages: [handoffTurn("m-1", "helper", "lead")],
    coordinator: { agent: "lead", from: "thread", previous: "screens-writer" },
  } as unknown as AgentSession;
  const section = await room(read);
  fireEvent.click(await within(section).findByRole("button", { name: words.handOffLabel }));
  const names = optionNames();
  assert.equal(names[0], `Screens Writer, @screens-writer, ${words.previousCoordinator}`);
  assert.ok(
    names.every((n) => !n?.includes(`@helper, ${words.previousCoordinator}`)),
    "the handoff in the turns read is not taken for the newest",
  );
});

for (const [what, read, canRun] of [
  [
    "in a child session, which keeps the agent it was opened for",
    roomSession({ parent: "s_root" }),
    true,
  ],
  ["in a child of a thread", roomSession({ parent: "th-1" }), true],
  ["in a read-only archive", roomSession({ readOnly: true }), true],
  ["to someone who may only read", roomSession(), false],
] as const) {
  test(`the room offers no Hand Off ${what}`, async () => {
    const section = await room(read, canRun);
    assert.equal(within(section).queryByRole("button", { name: words.handOffLabel }), null);
    assert.equal(within(section).queryByText(words.handOffUnread), null);
    assert.equal(section.querySelector("[data-hand-back], [data-handoff-question]"), null);
  });
}

test("a handoff sent before the person moved to another tab keeps its outcome and Hand Back for their return", async () => {
  current();
  restoreEvents = stubEventSource();
  const read = roomSession();
  const answer = held();
  net = stubFetch({
    "GET /api/v1/sessions/s_1": () => read,
    "GET /api/v1/projects/~/agents": () => ({
      available: { all: true, names: agents.map((a) => a.name) },
      homes: [],
      default_resolved: null,
    }),
    "POST /api/v1/sessions/s_1/handoff": () => answer.promise,
  });
  const at = (view: { panel: "details"; bench?: "changes" }) => (
    <ThreadRoom
      id="s_1"
      me="ana"
      initial={sessionPage(read)}
      agents={revisions}
      projects={tree}
      root={null}
      workspaceName="Acme"
      canRun
      view={view}
      onView={() => {}}
      onOpenChannel={() => {}}
      onOpenThread={() => {}}
      onChanged={() => {}}
      tick={0}
    />
  );
  const shown = render(at({ panel: "details" }));
  const section = () => screen.getByRole("region", { name: coordination.title });
  await waitFor(() =>
    assert.equal(
      within(section())
        .getByRole("button", { name: words.handOffLabel })
        .getAttribute("aria-disabled"),
      null,
    ),
  );
  open();
  pick("helper");
  fireEvent.click(handOff() as HTMLElement);
  await waitFor(() => assert.equal(posts().length, 1));
  // To Changes while it is sent, and back while it still is: it still says so.
  shown.rerender(at({ panel: "details", bench: "changes" }));
  assert.equal(screen.queryByRole("region", { name: coordination.title }), null);
  shown.rerender(at({ panel: "details" }));
  // The section's own status: the room has others.
  const spoken = () => within(section()).getByRole("status").textContent ?? "";
  await waitFor(() => assert.equal(handOff()?.getAttribute("aria-disabled"), "true"));
  assert.equal(spoken(), words.handingOffTo("Helper"));
  // Away again when the server answers: the room hears it, and so does the tab on return.
  shown.rerender(at({ panel: "details", bench: "changes" }));
  answer.answer({ ...session("helper", "lead"), thread: read.thread });
  await new Promise((r) => setTimeout(r, 50));
  shown.rerender(at({ panel: "details" }));
  await waitFor(() => assert.equal(spoken(), words.handedTo("Helper")));
  assert.ok(within(section()).getByRole("button", { name: words.handBackTo("Lead") }));
  assert.equal(handOff(), null, "the question went with the answer");
  assert.equal(posts().length, 1);
  assert.notEqual(
    document.activeElement,
    within(section()).getByRole("button", { name: words.handOffLabel }),
    "a tab opened after the answer does not take focus for it",
  );
});

test("a handoff answered on a tab opened again while it was sent takes focus to Hand Off", async () => {
  current();
  restoreEvents = stubEventSource();
  const read = roomSession();
  const answer = held();
  net = stubFetch({
    "GET /api/v1/sessions/s_1": () => read,
    "GET /api/v1/projects/~/agents": () => ({
      available: { all: true, names: agents.map((a) => a.name) },
      homes: [],
      default_resolved: null,
    }),
    "POST /api/v1/sessions/s_1/handoff": () => answer.promise,
  });
  const at = (view: { panel: "details"; bench?: "changes" }) => (
    <ThreadRoom
      id="s_1"
      me="ana"
      initial={sessionPage(read)}
      agents={revisions}
      projects={tree}
      root={null}
      workspaceName="Acme"
      canRun
      view={view}
      onView={() => {}}
      onOpenChannel={() => {}}
      onOpenThread={() => {}}
      onChanged={() => {}}
      tick={0}
    />
  );
  const shown = render(at({ panel: "details" }));
  const section = () => screen.getByRole("region", { name: coordination.title });
  const trigger = () => within(section()).getByRole("button", { name: words.handOffLabel });
  await waitFor(() => assert.equal(trigger().getAttribute("aria-disabled"), null));
  open();
  pick("helper");
  fireEvent.click(handOff() as HTMLElement);
  await waitFor(() => assert.equal(posts().length, 1));
  shown.rerender(at({ panel: "details", bench: "changes" }));
  shown.rerender(at({ panel: "details" }));
  // Back on Details while it is sent: a keyboard user reaches the aria-disabled Hand Off.
  await waitFor(() => assert.equal(handOff()?.getAttribute("aria-disabled"), "true"));
  (handOff() as HTMLElement).focus();
  answer.answer({ ...session("helper", "lead"), thread: read.thread });
  await waitFor(() => assert.equal(handOff(), null));
  await waitFor(() =>
    assert.equal(document.activeElement, trigger(), "focus goes to Hand Off, not the page"),
  );
});

test("a handoff in the transcript is one quiet line naming who handed it and to whom", () => {
  render(<HandoffEvent id="m-3" who="Ada" from="lead" to="helper" />);
  const note = screen.getByRole("note");
  assert.equal(note.textContent, words.handedOff("Ada", "lead", "helper"));
  assert.equal(note.getAttribute("data-handoff"), "helper");
});

test("a change of who answers is one quiet line in the transcript", () => {
  render(<WhoAnswersEvent id="m-4" who="Grace" from="agent" to="named" />);
  assert.equal(screen.getByRole("note").textContent, words.changed("Grace", "named"));
});

test("a message nothing answered because no agent was named says so", () => {
  assert.equal(unansweredLine({ unanswered: "named" }), words.unanswered);
  assert.equal(unansweredLine({}), "");
});
