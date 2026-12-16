import assert from "node:assert/strict";
import { afterEach, test } from "node:test";
import { answerOfAction } from "@humagen/adapter/question";
import { failureOf } from "@humagen/adapter/run";
import { ApprovalCard, FailureAlert } from "@humagen/components";
import type { Approval, UiAction } from "@humagen/core";
import { ActionsExtraContext, WebSurface } from "@humagen/renderweb";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { useEffect } from "react";
import { AlertsPage } from "./AlertsPage.tsx";
import type { Me, Revision, ThreadPage, ThreadSummary, ThreadTurn } from "./api.ts";
import { stubEventSource, stubFetch } from "./dom.ts";
import { forgetFailureFixes, useFailureFix } from "./FailureFix.tsx";
import { useMarks, useSeenBefore } from "./marks.ts";
import { firstNewSince, useNewSince } from "./newSince.tsx";
import { unreadPrefs } from "./preferences.ts";
import { tree } from "./projects.fixtures.ts";
import { ThreadRoom } from "./Room.tsx";
import { SessionsPage } from "./SessionsPage.tsx";
import { Sidebar } from "./Sidebar.tsx";
import type { AgentSessionSummary, Alert } from "./sessionCenter.ts";

// Supervising work from where it is listed (gap register, Supervision): what
// a session waits on, Stop on its row, its title menu and a selection, read
// from the listing the run ledger decides; a failure's next action; the note
// a Decline carries; Alerts in plain words; and where new messages start.

let net: ReturnType<typeof stubFetch> | undefined;
afterEach(() => {
  cleanup();
  net?.restore();
  net = undefined;
});

const now = new Date().toISOString();
function conversation(id: string, over: Partial<ThreadSummary> = {}): ThreadSummary {
  return {
    id,
    title: `Work ${id}`,
    named: true,
    origin: "api",
    project: "Personal",
    channel: "general",
    agents: ["reviewer"],
    people: ["ada"],
    visibility: "private",
    messages: 1,
    turns: 1,
    branches: 0,
    waiting_on_you: false,
    active: 0,
    waiting: 0,
    failed: 0,
    created_at: now,
    updated_at: now,
    ...over,
  };
}
function session(
  id: string,
  status: AgentSessionSummary["status"],
  over: Partial<ThreadSummary> = {},
): AgentSessionSummary {
  return {
    id,
    parent: "console:ada",
    agent: "reviewer",
    project: "Personal",
    title: `Work ${id}`,
    status,
    updated_at: now,
    // As the listing sends it: every count and waiting_on_you are present.
    conversation: conversation(id, over) as AgentSessionSummary["conversation"],
  };
}

const mine = session("s_mine", "waiting", {
  active: 1,
  waiting: 1,
  waiting_on_you: true,
  waiting_for: "plan.md",
  waiting_kind: "approval",
});
const theirs = session("s_theirs", "waiting", {
  active: 1,
  waiting: 1,
  waiting_on_you: false,
  waiting_for: "deploy",
  waiting_kind: "approval",
});
const going = session("s_going", "working", { active: 1 });
const done = session("s_done", "done");

const row = (name: string) => {
  const link = screen.getByRole("link", { name: new RegExp(`^${name}`) });
  const tr = link.closest("tr");
  assert.ok(tr, `${name} is a row`);
  return tr as HTMLElement;
};

test("Sessions says what waits on the reader, as a Needs you Pill with what for, and who else is waited on", async () => {
  net = stubFetch({
    "GET /api/v1/sessions": () => ({ sessions: [mine, theirs, going, done], next: "" }),
  });
  render(<SessionsPage route={{ page: "sessions" }} go={() => {}} tick={0} />);
  await screen.findByRole("link", { name: /^Work s_mine/ });
  const needs = row("Work s_mine").querySelector('[data-status="needs-you"]');
  assert.ok(needs, "the row waiting on the reader says so");
  assert.equal(within(needs as HTMLElement).getByText("Needs you").textContent, "Needs you");
  assert.ok(within(needs as HTMLElement).getByText("approve plan.md"));
  const other = row("Work s_theirs").querySelector('[data-status="waiting"]');
  assert.equal(other?.textContent, "Waiting for approval: deploy");
  assert.equal(row("Work s_theirs").querySelector('[data-status="needs-you"]'), null);
  assert.match(row("Work s_going").textContent ?? "", /Working/);
  assert.match(row("Work s_done").textContent ?? "", /Done/);
});

test("the Needs you filter asks for waiting sessions and keeps the reader's, and Stopped asks for stopped ones", async () => {
  const asked: (string | null)[] = [];
  net = stubFetch({
    "GET /api/v1/sessions": (_body, query) => {
      asked.push(query.get("status"));
      return { sessions: query.get("status") === "waiting" ? [mine, theirs] : [], next: "" };
    },
  });
  const went: unknown[] = [];
  const { rerender } = render(
    <SessionsPage route={{ page: "sessions" }} go={(r) => went.push(r)} tick={0} />,
  );
  const state = screen.getByRole("group", { name: "Session state" });
  fireEvent.click(within(state).getByRole("button", { name: "Needs you" }));
  assert.deepEqual(went.at(-1), { page: "sessions", status: "needs" });
  rerender(<SessionsPage route={{ page: "sessions", status: "needs" }} go={() => {}} tick={0} />);
  await screen.findByRole("link", { name: /^Work s_mine/ });
  assert.equal(asked.at(-1), "waiting");
  assert.equal(screen.queryByRole("link", { name: /^Work s_theirs/ }), null);
  fireEvent.click(within(state).getByRole("button", { name: "Stopped" }));
  rerender(<SessionsPage route={{ page: "sessions", status: "stopped" }} go={() => {}} tick={0} />);
  await waitFor(() => assert.equal(asked.at(-1), "stopped"));
});

test("a session row with work going has Stop in its ⋯, which reads Stopping until the listing has nothing live", async () => {
  let live = true;
  net = stubFetch({
    "GET /api/v1/sessions": () => ({
      sessions: [live ? mine : session("s_mine", "stopped"), done],
      next: "",
    }),
    "POST /api/v1/sessions/s_mine/stop": () => {
      live = false;
      return undefined;
    },
  });
  const { rerender } = render(
    <SessionsPage route={{ page: "sessions" }} go={() => {}} tick={0} canWrite />,
  );
  await screen.findByRole("link", { name: /^Work s_mine/ });
  // A session with nothing going has nothing to stop.
  assert.equal(screen.queryByRole("button", { name: "More for Work s_done" }), null);
  fireEvent.click(screen.getByRole("button", { name: "More for Work s_mine" }));
  fireEvent.click(await screen.findByRole("menuitem", { name: "Stop" }));
  await waitFor(() =>
    assert.ok(
      net?.seen.some(
        (r) =>
          r.method === "POST" &&
          r.path === "/api/v1/sessions/s_mine/stop" &&
          (r.body as { children?: boolean }).children === true,
      ),
    ),
  );
  // Asked, not ended: the listing has not said so yet.
  await waitFor(() => assert.match(row("Work s_mine").textContent ?? "", /Stopping/));
  fireEvent.click(screen.getByRole("button", { name: "More for Work s_mine" }));
  const again = await screen.findByRole("menuitem", { name: "Stopping" });
  assert.equal((again as HTMLButtonElement).disabled, true);
  // The run ledger records the end, and the next read says it.
  rerender(<SessionsPage route={{ page: "sessions" }} go={() => {}} tick={1} canWrite />);
  await waitFor(() => assert.match(row("Work s_mine").textContent ?? "", /Stopped/));
  assert.equal(screen.queryByRole("button", { name: "More for Work s_mine" }), null);
});

test("without runs:write no row offers Stop", async () => {
  net = stubFetch({ "GET /api/v1/sessions": () => ({ sessions: [going], next: "" }) });
  render(<SessionsPage route={{ page: "sessions" }} go={() => {}} tick={0} />);
  await screen.findByRole("link", { name: /^Work s_going/ });
  assert.equal(screen.queryByRole("button", { name: "More for Work s_going" }), null);
});

test("a selection's ⋯ stops the picked sessions that have work going, and only those", async () => {
  net = stubFetch({
    "GET /api/v1/sessions": () => ({ sessions: [going, done], next: "" }),
    "POST /api/v1/sessions/s_going/stop": () => undefined,
  });
  render(<SessionsPage route={{ page: "sessions" }} go={() => {}} tick={0} canWrite />);
  await screen.findByRole("link", { name: /^Work s_going/ });
  fireEvent.click(screen.getByRole("checkbox", { name: "Select All Loaded" }));
  const bar = await screen.findByRole("toolbar", { name: "Session selection" });
  fireEvent.click(within(bar).getByRole("button", { name: "More selection actions" }));
  fireEvent.click(await within(bar).findByRole("menuitem", { name: "Stop 1" }));
  await screen.findByText("Asked 1 to stop.");
  const stops = net.seen.filter((r) => r.method === "POST");
  assert.deepEqual(
    stops.map((r) => r.path),
    ["/api/v1/sessions/s_going/stop"],
  );
});

const me: Me = {
  principal: { subject: "ada", tenant: "acme", kind: "user", name: "Ada", roles: ["member"] },
  permissions: ["runs:read", "runs:write", "projects:read"],
};

function Bar({ changes, can = me.permissions }: { changes: number; can?: string[] }) {
  const noop = () => {};
  return (
    <Sidebar
      open
      onToggle={noop}
      route={{ page: "new" }}
      go={noop}
      me={me}
      prefs={{ ...unreadPrefs, display_name: "Ada", pinned: [] }}
      can={(p) => can.includes(p)}
      threads={[]}
      changes={changes}
      projects={[]}
      pinned={[]}
      onPin={async () => {}}
      inboxCount={0}
      live
      onSignOut={noop}
    />
  );
}

test("a sidebar row with work going has Stop in its menu, Stopping until the list has none", async () => {
  let active = 1;
  net = stubFetch({
    "GET /api/v1/marks": () => ({ archived: [], read: {}, tips: [] }),
    "GET /api/v1/sessions?view=thread": () => ({
      threads: [conversation("t1", { title: "Deploy the docs", active })],
      next: null,
    }),
    "POST /api/v1/sessions/t1/stop": () => {
      active = 0;
      return undefined;
    },
  });
  const { rerender } = render(<Bar changes={0} />);
  fireEvent.click(await screen.findByRole("button", { name: "Manage Deploy the docs" }));
  fireEvent.click(await screen.findByRole("menuitem", { name: "Stop" }));
  await waitFor(() =>
    assert.ok(net?.seen.some((r) => r.method === "POST" && r.path === "/api/v1/sessions/t1/stop")),
  );
  await screen.findByRole("link", { name: /^Deploy the docs/, description: "Stopping" });
  fireEvent.click(screen.getByRole("button", { name: "Manage Deploy the docs" }));
  const again = await screen.findByRole("menuitem", { name: "Stopping" });
  assert.equal((again as HTMLButtonElement).disabled, true);
  // The list reads again once the ledger records the end: nothing is left to stop.
  rerender(<Bar changes={1} />);
  await waitFor(() =>
    assert.equal(
      screen.queryByRole("link", { name: /^Deploy the docs/, description: "Stopping" }),
      null,
    ),
  );
  fireEvent.click(screen.getByRole("button", { name: "Manage Deploy the docs" }));
  await screen.findByRole("menuitem", { name: "Rename" });
  assert.equal(screen.queryByRole("menuitem", { name: /^Stop/ }), null);
});

test("a sidebar row offers no Stop to a reader who may not write runs, or when nothing goes", async () => {
  net = stubFetch({
    "GET /api/v1/marks": () => ({ archived: [], read: {}, tips: [] }),
    "GET /api/v1/sessions?view=thread": () => ({
      threads: [
        conversation("t1", { title: "Running", active: 1 }),
        conversation("t2", { title: "Quiet" }),
      ],
      next: null,
    }),
  });
  render(<Bar changes={0} can={["runs:read"]} />);
  fireEvent.click(await screen.findByRole("button", { name: "Manage Running" }));
  await screen.findByRole("menuitem", { name: "Pin" });
  assert.equal(screen.queryByRole("menuitem", { name: /^Stop/ }), null);
});

/** A failed answer as a session draws it: its failure row, with the fix the console adds. */
function Failed({ error, agent = "writer" }: { error: string; agent?: string }) {
  const failure = failureOf(error, "r1");
  const fix = useFailureFix(failure, agent);
  return (
    <WebSurface>
      <ActionsExtraContext.Provider value={(block) => (block === "failure:r1" ? fix : null)}>
        <FailureAlert turnId="r1" failure={failure} agent="Writer" />
      </ActionsExtraContext.Provider>
    </WebSurface>
  );
}
const signedIn = (permissions: string[]): Me => ({
  principal: { subject: "ada", tenant: "acme", kind: "user", name: "Ada", roles: [] },
  permissions,
});

test("a failure that names its fix offers the page that does it to a reader who may", async () => {
  const cases: [string, string, string, string][] = [
    [
      "agent writer needs a model provider: none is enabled",
      "clients:write",
      "Open Model Providers",
      "/settings/providers",
    ],
    [
      "run budget exceeded: spend limit reached",
      "billing:write",
      "Open Limits",
      "/settings/limits",
    ],
    [
      "tool call failed: permission denied",
      "agents:write",
      "Open Agent Access",
      "/agents/writer/access",
    ],
    ["post failed: undeliverable", "clients:write", "Open Apps", "/settings/apps"],
  ];
  for (const [error, permission, label, path] of cases) {
    forgetFailureFixes();
    net = stubFetch({ "GET /api/v1/me": () => signedIn([permission]) });
    render(<Failed error={error} />);
    const link = await screen.findByRole("link", { name: label });
    assert.equal(new URL((link as HTMLAnchorElement).href).pathname, path, label);
    // It sits in the failure's own row, beside whatever else the row offers.
    assert.ok(link.closest('[data-aui-block-id="failure:r1"]'), `${label} is in the failure row`);
    cleanup();
    net.restore();
    net = undefined;
  }
});

test("a reader who may not fix a model provider may tell the admins, once, and no one is offered a page they cannot use", async () => {
  forgetFailureFixes();
  let told = 0;
  net = stubFetch({
    "GET /api/v1/me": () => signedIn(["runs:read", "runs:write"]),
    "POST /api/v1/me/tell-admin": () => {
      told++;
      return { cause: "no_provider", at: now };
    },
  });
  render(<Failed error="agent writer needs a model provider: none is enabled" />);
  await screen.findByText(/An admin can turn it on/);
  const tell = await screen.findByRole("button", { name: "Tell an Admin" });
  assert.equal(screen.queryByRole("link", { name: "Open Model Providers" }), null);
  // Nobody is offered Retry where it cannot succeed until an admin acts.
  assert.equal(screen.queryByRole("button", { name: /Retry/ }), null);
  fireEvent.click(tell);
  await screen.findByText("The admins were told.");
  assert.equal(told, 1);
  assert.equal(screen.queryByRole("button", { name: "Tell an Admin" }), null);
  cleanup();
  net.restore();

  // Agents can answer by the time they ask: there is nothing to tell.
  forgetFailureFixes();
  net = stubFetch({
    "GET /api/v1/me": () => signedIn(["runs:read"]),
    "POST /api/v1/me/tell-admin": () =>
      new Response(JSON.stringify({ error: "agents can answer" }), { status: 409 }),
  });
  render(<Failed error="agent writer needs a model provider: none is enabled" />);
  fireEvent.click(await screen.findByRole("button", { name: "Tell an Admin" }));
  await screen.findByText("Agents can answer now. Try again.");
  cleanup();
  net.restore();

  // A spending limit is billing's to raise: no page, and no one else to tell from here.
  forgetFailureFixes();
  net = stubFetch({ "GET /api/v1/me": () => signedIn(["runs:read", "runs:write"]) });
  render(<Failed error="run budget exceeded: spend limit reached" />);
  await screen.findByText(/An admin can raise the limit/);
  await waitFor(() => assert.ok(net?.seen.some((r) => r.path === "/api/v1/me")));
  await new Promise((done) => setTimeout(done, 20));
  assert.equal(screen.queryByRole("link", { name: "Open Limits" }), null);
  assert.equal(screen.queryByRole("button", { name: "Tell an Admin" }), null);
});

test("a failure no page fixes asks nothing more of the reader's permissions", async () => {
  forgetFailureFixes();
  net = stubFetch({ "GET /api/v1/me": () => signedIn(["clients:write", "billing:write"]) });
  render(<Failed error="model call failed: rate limit exceeded (429)" />);
  await screen.findByRole("button", { name: /Retry/ });
  assert.equal(document.querySelector("[data-failure-fix]"), null);
  assert.equal(net.seen.filter((r) => r.path === "/api/v1/me").length, 0);
});

const writePlan: Approval = {
  type: "approval",
  id: "q1",
  summary: "Write plan.md",
  tool: "file_write",
  decision: { kind: "pending" },
};

test("Decline asks what the agent should do instead, and sends the note with the denial", () => {
  const seen: UiAction[] = [];
  render(
    <WebSurface onAction={(a) => seen.push(a)}>
      <ApprovalCard turnId="r1" approval={writePlan} />
    </WebSurface>,
  );
  const decline = screen.getByRole("button", { name: "Decline: Write plan.md" });
  fireEvent.click(decline);
  assert.equal(decline.getAttribute("aria-expanded"), "true");
  assert.equal(seen.length, 0, "nothing is sent until the person declines");
  const note = screen.getByRole("textbox", { name: "What should it do instead? (optional)" });
  fireEvent.change(note, { target: { value: "Put it in the launch doc instead" } });
  fireEvent.click(screen.getByRole("button", { name: "Decline" }));
  assert.equal(seen.length, 1);
  assert.deepEqual(answerOfAction(seen[0] as UiAction), {
    run: "r1",
    question: "q1",
    body: { action: "deny", note: "Put it in the launch doc instead" },
  });
});

test("a Decline left without a note declines as before", () => {
  const seen: UiAction[] = [];
  render(
    <WebSurface onAction={(a) => seen.push(a)}>
      <ApprovalCard turnId="r1" approval={writePlan} />
    </WebSurface>,
  );
  fireEvent.click(screen.getByRole("button", { name: "Decline: Write plan.md" }));
  fireEvent.keyDown(
    screen.getByRole("textbox", { name: "What should it do instead? (optional)" }),
    {
      key: "Enter",
    },
  );
  assert.deepEqual(answerOfAction(seen[0] as UiAction), {
    run: "r1",
    question: "q1",
    body: { action: "deny" },
  });
});

test("a call that acts as the person is declined with no note, which only that person may add", () => {
  const seen: UiAction[] = [];
  render(
    <WebSurface onAction={(a) => seen.push(a)}>
      <ApprovalCard turnId="r1" approval={{ ...writePlan, actsForPerson: true }} />
    </WebSurface>,
  );
  fireEvent.click(screen.getByRole("button", { name: "Decline: Write plan.md" }));
  assert.equal(screen.queryByRole("textbox"), null);
  assert.deepEqual(answerOfAction(seen[0] as UiAction), {
    run: "r1",
    question: "q1",
    body: { action: "deny" },
  });
});

test("an Alerts row names the agent as people see it, its source in plain words, and one Pill", async () => {
  const health: Alert = {
    id: "a1",
    rule: "",
    kind: "eval",
    severity: "warning",
    priority: "normal",
    state: "open",
    session: "s_root",
    agent: "screens-reader",
    title: "screens-reader needs review: step_limit",
    at: now,
    triage: {
      source: "rules",
      cause: "The answer hit its step limit.",
      severity: "critical",
      next_step: "Ask for less at once.",
      at: now,
    },
  };
  const failed: Alert = {
    ...health,
    id: "a2",
    kind: "run_failed",
    agent: "lead",
    title: "lead failed",
    triage: undefined,
  };
  // A handle that only begins a longer word is not the agent.
  const other: Alert = { ...failed, id: "a3", agent: "lead", title: "leader board is stale" };
  net = stubFetch({ "GET /api/v1/alerts": () => ({ alerts: [health, failed, other] }) });
  render(
    <AlertsPage route={{ page: "alerts" }} go={() => {}} canWrite onChanged={() => {}} tick={0} />,
  );
  const list = within(await screen.findByRole("list", { name: "Alerts" }));
  const first = list
    .getByText("Screens Reader needs review: step_limit")
    .closest("li") as HTMLElement;
  assert.ok(first, "the title names the agent by its shown name");
  assert.ok(within(first).getByText("Answer checks"), "the source is said in plain words");
  assert.ok(list.getByText("Lead failed"));
  assert.ok(
    within(list.getByText("Lead failed").closest("li") as HTMLElement).getByText("Failed run"),
  );
  assert.ok(list.getByText("leader board is stale"));
  // One Pill on the row, its priority: the triage's severity is in its panel.
  const line = within(first).getByRole("button", {
    name: /Show suggested triage for Screens Reader/,
  });
  assert.doesNotMatch(line.textContent ?? "", /Critical/);
  assert.ok(within(first).getByText("Normal"));
  // The source filter offers the same words.
  fireEvent.click(screen.getByRole("combobox", { name: "Alert source" }));
  assert.ok(await screen.findByRole("option", { name: "Answer checks" }));
  assert.ok(screen.getByRole("option", { name: "Failed run" }));
});

const room = "th-0123456789abcdef";
const helper = {
  spec: {
    name: "helper",
    description: "Renewals",
    model: "offline",
    provider: "offline",
    system_prompt: "Help.",
  },
  rev: 1,
} as unknown as Revision;
const said = (id: string, by: string, text: string, at: string): ThreadTurn => ({
  kind: "message",
  message: { id, thread: room, by, name: by, text, mentions: [], via: "console", at },
});
const answered = (id: string, answer: string, at: string): ThreadTurn => ({
  kind: "run",
  run: {
    id,
    agent: "helper",
    status: "completed",
    answer,
    text: answer,
    thread: room,
    created_at: at,
    updated_at: at,
  } as never,
});
const history: ThreadPage = {
  thread: {
    id: room,
    project: "Globex",
    channel: "renewals",
    visibility: "shared",
    participants: [
      { kind: "person", name: "ana", owner: true, at: "2026-10-01T09:00:00Z" },
      { kind: "agent", name: "helper", at: "2026-10-01T09:00:00Z" },
    ],
    version: 1,
    created_by: "ana",
    created_at: "2026-10-01T09:00:00Z",
    updated_at: "2026-10-01T10:01:00Z",
  },
  turns: [
    said("m-1", "ana", "When does Globex renew?", "2026-10-01T09:00:00Z"),
    answered("r1", "It renews on May 3.", "2026-10-01T09:01:00Z"),
    said("m-2", "dana", "Can we move it to June?", "2026-10-01T10:00:00Z"),
    answered("r2", "June 1 works.", "2026-10-01T10:01:00Z"),
  ],
  next: null,
  answers: { agent: "helper", from: "channel" },
} as unknown as ThreadPage;

/** Opens the session as the sidebar does: marking it read, after keeping what the reader had read up to. */
function Opened() {
  const { read } = useMarks(true);
  useEffect(() => read(room, true), [read]);
  return null;
}

function openRoom(
  lastRead: string | undefined,
  page: ThreadPage = history,
  more: Record<string, (body: unknown) => unknown> = {},
) {
  net = stubFetch({
    [`GET /api/v1/sessions/${room}?view=thread`]: () => page,
    "GET /api/v1/projects/Globex/agents": () => ({
      version: 1,
      available: { all: true, names: [] },
      homes: [],
      default_resolved: null,
    }),
    "GET /api/v1/people": () => ({ people: [], next: null }),
    "GET /api/v1/runs/r1/events": () => ({ events: [] }),
    "GET /api/v1/runs/r2/events": () => ({ events: [] }),
    "GET /api/v1/marks": () => ({
      archived: [],
      read: lastRead ? { [room]: lastRead } : {},
      tips: [],
      ...(lastRead ? { since: "2026-09-01T00:00:00Z" } : {}),
    }),
    [`PATCH /api/v1/sessions/${room}/marks`]: () => ({
      archived: [],
      read: { [room]: new Date().toISOString() },
      tips: [],
      since: "2026-09-01T00:00:00Z",
    }),
    ...more,
  });
  render(
    <>
      <Opened />
      <ThreadRoom
        id={room}
        me="ana"
        initial={page}
        tick={0}
        agents={[helper]}
        projects={tree}
        root={null}
        workspaceName="Acme"
        canRun
        onOpenChannel={() => {}}
        onChanged={() => {}}
      />
    </>,
  );
}

test("a returning reader sees where the new part of a session starts", async () => {
  openRoom("2026-10-01T09:30:00Z");
  const rule = await waitFor(() => {
    const el = document.querySelector("[data-new-since]");
    assert.ok(el, "the rule is drawn");
    return el as HTMLElement;
  });
  assert.equal(rule.textContent, "New messages");
  assert.ok(within(rule).getByRole("separator", { name: "New messages" }));
  // It sits right above the first thing someone else said after the last read.
  const next = rule.nextElementSibling as HTMLElement | null;
  assert.equal(next?.getAttribute("data-turn-id"), "m-2");
  assert.equal(document.querySelectorAll("[data-new-since]").length, 1);
  // The session opens there, not at its end: the way back to the latest shows.
  assert.ok(await screen.findByRole("button", { name: "Jump to latest" }));
  // The read is marked only after what the reader had read up to was kept.
  assert.ok(
    net?.seen.some((r) => r.method === "PATCH" && r.path === `/api/v1/sessions/${room}/marks`),
  );
});

test("a workspace baseline alone never implies a previous visit to this session", async () => {
  openRoom(undefined, history, {
    "GET /api/v1/marks": () => ({
      archived: [],
      read: { elsewhere: "2026-10-01T09:01:00Z" },
      tips: [],
      since: "2026-09-01T00:00:00Z",
    }),
  });
  await waitFor(() => assert.ok(net?.seen.some((r) => r.method === "PATCH")));
  assert.equal(screen.queryByRole("separator", { name: "New messages" }), null);
  assert.equal(document.querySelector("[data-new-since]"), null);
});

test("the boundary uses strict timestamps and needs earlier content", () => {
  const mine = (by: string) => by === "ana";
  assert.equal(firstNewSince(history.turns, "bad date", mine), undefined);
  assert.equal(firstNewSince(history.turns, "2026-10-01T10:00:00Z", mine), "r2");
  assert.equal(firstNewSince(history.turns.slice(2), "2026-10-01T09:30:00Z", mine), undefined);
});

test("a delayed mark uses the opening turns, even if a reply streams before it arrives", () => {
  function Probe({ turns, seen }: { turns: ThreadTurn[]; seen?: string }) {
    const id = useNewSince(room, turns, seen, (by) => by === "ana");
    return <div data-testid="boundary">{id ?? "none"}</div>;
  }
  const seen = "2026-10-01T09:30:00Z";
  const v = render(<Probe turns={history.turns.slice(0, 2)} />);
  v.rerender(<Probe turns={history.turns} seen={seen} />);
  assert.equal(screen.getByTestId("boundary").textContent, "none");
  v.unmount();
  const visit = render(<Probe turns={history.turns} seen={seen} />);
  const next = [...history.turns, answered("r3", "More", "2026-10-01T11:00:00Z")];
  visit.rerender(<Probe turns={next} seen="2026-10-01T10:30:00Z" />);
  assert.equal(screen.getByTestId("boundary").textContent, "m-2");
});

test("nothing new, the reader's own words, and a first look draw no rule", async () => {
  // Read after everything in it.
  openRoom("2026-10-01T11:00:00Z");
  await waitFor(() => assert.ok(net?.seen.some((r) => r.method === "PATCH")));
  await new Promise((done) => setTimeout(done, 20));
  assert.equal(document.querySelector("[data-new-since]"), null);
  // With nothing new it opens at the end, as before.
  assert.equal(screen.queryByRole("button", { name: "Jump to latest" }), null);
  cleanup();
  net?.restore();
  // Only the reader spoke since: what they said is not new to them.
  const own: ThreadPage = {
    ...history,
    turns: [...history.turns.slice(0, 2), said("m-3", "ana", "Thanks", "2026-10-01T10:00:00Z")],
  };
  openRoom("2026-10-01T09:30:00Z", own);
  await waitFor(() => assert.ok(net?.seen.some((r) => r.method === "PATCH")));
  await new Promise((done) => setTimeout(done, 20));
  assert.equal(document.querySelector("[data-new-since]"), null);
  cleanup();
  net?.restore();
  // Never marked anything: there is no last look to measure from.
  openRoom(undefined);
  await waitFor(() => assert.ok(net?.seen.some((r) => r.method === "PATCH")));
  await new Promise((done) => setTimeout(done, 20));
  assert.equal(document.querySelector("[data-new-since]"), null);
});

test("the session's title menu stops work that waits on a person, Stopping until its runs end", async () => {
  const waiting: ThreadPage = {
    ...history,
    turns: [
      ...history.turns.slice(0, 2),
      {
        kind: "run",
        run: {
          ...(answered("r3", "", "2026-10-01T10:00:00Z").run as object),
          status: "parked",
        } as never,
      },
    ],
  };
  const restoreEvents = stubEventSource();
  try {
    openRoom("2026-10-01T11:00:00Z", waiting, {
      [`POST /api/v1/sessions/${room}/stop`]: () => undefined,
      "GET /api/v1/runs/r3/events": () => ({ events: [] }),
    });
    const title = await waitFor(() => {
      const el = document.querySelector<HTMLElement>('h1 button[aria-haspopup="menu"]');
      assert.ok(el, "the title is the session's menu");
      return el;
    });
    fireEvent.click(title);
    fireEvent.click(await screen.findByRole("menuitem", { name: "Stop" }));
    await waitFor(() =>
      assert.ok(
        net?.seen.some((r) => r.method === "POST" && r.path === `/api/v1/sessions/${room}/stop`),
      ),
    );
    // Asked, not ended: the menu says so until the session's runs end.
    fireEvent.click(title);
    const again = await screen.findByRole("menuitem", { name: "Stopping" });
    assert.equal((again as HTMLButtonElement).disabled, true);
  } finally {
    cleanup();
    restoreEvents();
  }
});

test("a session with nothing going has no Stop in its title menu", async () => {
  openRoom("2026-10-01T11:00:00Z");
  const title = await waitFor(() => {
    const el = document.querySelector<HTMLElement>('h1 button[aria-haspopup="menu"]');
    assert.ok(el);
    return el;
  });
  fireEvent.click(title);
  await screen.findAllByRole("menuitem");
  assert.equal(screen.queryByRole("menuitem", { name: /^Stop/ }), null);
});

test("empty sessions offer a first task or clear the active filters", async () => {
  net = stubFetch({ "GET /api/v1/sessions": () => ({ sessions: [], next: "" }) });
  const went: unknown[] = [];
  const go = (route: unknown) => went.push(route);
  const { rerender } = render(
    <SessionsPage route={{ page: "sessions" }} go={go} tick={0} canWrite />,
  );
  fireEvent.click(await screen.findByRole("button", { name: /new session/i }));
  assert.deepEqual(went.at(-1), { page: "new" });
  rerender(
    <SessionsPage route={{ page: "sessions", status: "failed" }} go={go} tick={0} canWrite />,
  );
  fireEvent.click(await screen.findByRole("button", { name: "Clear Filters" }));
  assert.deepEqual(went.at(-1), { page: "sessions" });
});

test("a direct link opens in a child before the parent loads saved marks", async () => {
  const saved = "2026-10-01T09:30:00Z";
  net = stubFetch({
    "GET /api/v1/marks": () => ({ archived: [], tips: [], read: { [room]: saved } }),
    [`PATCH /api/v1/sessions/${room}/marks`]: () => ({
      archived: [],
      tips: [],
      read: { [room]: now },
    }),
  });
  function Link({ read }: Pick<ReturnType<typeof useMarks>, "read">) {
    const before = useSeenBefore(room);
    useEffect(() => read(room, true), [read]);
    return <span>{before}</span>;
  }
  function App() {
    return <Link read={useMarks(true).read} />;
  }
  render(<App />);
  await screen.findByText(saved);
});
