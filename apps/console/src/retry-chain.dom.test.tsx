import assert from "node:assert/strict";
import { afterEach, test } from "node:test";
import { defaultCopy } from "@humagen/components";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import type { AgentSession } from "../../../packages/client/src/generated/types.ts";
import type { RunEvent } from "./adapter.ts";
import { stubFetch, stubOnView } from "./dom.ts";
import { ThreadRoom } from "./Room.tsx";
import { sessionPage } from "./sessionAdapter.ts";

// A person's Retry starts a run that asks a failed one again. Its tries are
// counted after the failed run's, the same while it runs as once it is read
// again, and the turn and its Active runs row say the same try. What a
// failed try did stays the answer's: a browser it opened is still reachable.

const words = defaultCopy.turnCallout;
const SID = "s_retry";
const at = "2026-12-04T09:00:00Z";

let net: ReturnType<typeof stubFetch> | undefined;
let restoreEvents: (() => void) | undefined;
let onView: ReturnType<typeof stubOnView> | undefined;
afterEach(() => {
  cleanup();
  onView?.restore();
  onView = undefined;
  net?.restore();
  net = undefined;
  restoreEvents?.();
  restoreEvents = undefined;
});

/** An event source whose frames a test sends by hand. */
function sessionEvents() {
  const g = globalThis as { EventSource?: unknown };
  const real = g.EventSource;
  const open: { url: string; named: Map<string, (m: { data: string }) => void> }[] = [];
  g.EventSource = class {
    onopen: (() => void) | null = null;
    onerror: (() => void) | null = null;
    onmessage: ((m: { data: string }) => void) | null = null;
    me: (typeof open)[number];
    constructor(url: string) {
      this.me = { url, named: new Map() };
      open.push(this.me);
    }
    addEventListener(name: string, fn: (m: { data: string }) => void) {
      this.me.named.set(name, fn);
    }
    close() {}
  };
  return { open, restore: () => (g.EventSource = real) };
}

const record = (id: string, status: string, more: Record<string, unknown> = {}) => ({
  id,
  tag_id: id,
  tenant: "default",
  agent: "lead",
  rev: 1,
  origin: "api",
  text: "Write a plan",
  root: id,
  depth: 0,
  thread: SID,
  lease: 0,
  granted: 0,
  spent: 0,
  calls: 0,
  status,
  answer: "",
  citations: [],
  created_at: at,
  updated_at: at,
  ...more,
});

/** Five tries of one run, each saying a line and failing: the runtime reports each as a try. */
function fiveFailedTries(run: string, minute: number): RunEvent[] {
  const time = (s: number) => `2026-12-04T09:0${minute}:0${s}Z`;
  const out: RunEvent[] = [
    { run, agent: "lead", type: "run.accepted.v1", seq: 1, time: time(0) } as RunEvent,
  ];
  const add = (type: string, attempt: number, data: Record<string, unknown>) =>
    out.push({
      run,
      agent: "lead",
      type,
      seq: out.length + 1,
      time: time(attempt),
      data,
    } as unknown as RunEvent);
  for (let attempt = 1; attempt <= 5; attempt++) {
    add(attempt === 1 ? "run.started.v1" : "run.resumed.v1", attempt, { attempt });
    add("run.delta.text.v1", attempt, { text: `Draft ${minute}.${attempt}.` });
    add("run.failed.v1", attempt, {
      attempt,
      error: `sandbox: no runtime (try ${minute}.${attempt})`,
    });
  }
  return out;
}

/** The events of one try of five: where it begins, what it says, and its failure. */
const tryEvents = (events: RunEvent[], attempt: number) =>
  events.slice(3 * attempt - 2, 3 * attempt + 1);

function session(runs: ReturnType<typeof record>[]): AgentSession {
  return {
    id: SID,
    agent: "lead",
    parent: "",
    project: "",
    title: "Plan",
    status: "done",
    updated_at: at,
    thread: {
      id: SID,
      project: "",
      channel: "general",
      visibility: "private",
      participants: [{ kind: "person", name: "ada", owner: true, at }],
      version: 1,
      created_by: "ada",
      created_at: at,
      updated_at: at,
    },
    messages: runs.map((run) => ({
      id: run.id,
      session: SID,
      author: { kind: "agent", name: "lead" },
      status: run.status,
      parts: [],
      at,
      run,
    })),
    children: [],
    links: [],
    people: [],
    cursor: "c",
  } as unknown as AgentSession;
}

function open(read: () => AgentSession, journals: Record<string, RunEvent[]>) {
  // Every answer is on view, so an ended one reads its journal.
  onView ??= stubOnView();
  net = stubFetch({
    [`GET /api/v1/sessions/${SID}`]: () => read(),
    ...Object.fromEntries(
      Object.entries(journals).map(([id, events]) => [
        `GET /api/v1/runs/${id}/events`,
        () => ({ events, complete: true }),
      ]),
    ),
  });
  render(
    <ThreadRoom
      id={SID}
      me="ada"
      initial={sessionPage(read())}
      tick={0}
      agents={[]}
      projects={[]}
      root={null}
      workspaceName="Acme"
      canRun
      onOpenChannel={() => {}}
      onOpenThread={() => {}}
      onChanged={() => {}}
    />,
  );
}

const turnOf = (id: string) => document.querySelector<HTMLElement>(`[data-turn-id="${id}"]`);
/** What the turn's callout leads with. */
const turnLabel = (id: string) =>
  turnOf(id)?.querySelector("[data-callout-lead]")?.textContent?.trim() ?? "";
const activeRuns = () =>
  screen.queryByRole("list", { name: defaultCopy.conversation.activeRuns.label });
/** What the retried run's Active runs row says of it. */
const rowLabel = () => {
  const list = activeRuns();
  const rows = list ? within(list).getAllByRole("button") : [];
  const row = rows.find((b) => b.getAttribute("aria-label")?.includes("Write a plan"));
  return row?.getAttribute("aria-label") ?? "";
};

/** The answer's words, without its callout. */
const answerOf = (id: string) =>
  [...(turnOf(id)?.querySelectorAll(".aui-stack > :not([data-aui='status-callout'])") ?? [])]
    .map((el) => el.textContent ?? "")
    .join("");

/** Opens each try's error and returns its lines: Try n and its time. */
async function triesShown(id: string): Promise<string[]> {
  const turn = within(turnOf(id) as HTMLElement);
  fireEvent.click(await turn.findByRole("button", { name: words.showDetails }));
  const list = await turn.findByTestId("tries");
  return [...list.querySelectorAll("li > span:first-child")].map((s) => s.textContent ?? "");
}

test("a retry whose every try fails is counted the same live and read again, and its turn and Active runs say the same try", async () => {
  const first = fiveFailedTries("r-retry-1", 0);
  const again = fiveFailedTries("r-retry-2", 1);
  const failed = record("r-retry-1", "failed", { error: "sandbox: no runtime (try 0.5)" });
  // Another answer at work, so Active runs lists the retry beside it.
  const busy = record("r-busy", "running", { text: "Check the budget" });
  let now = session([busy, failed]);
  const events = sessionEvents();
  restoreEvents = events.restore;
  const journals = { "r-busy": [], "r-retry-1": first, "r-retry-2": again };
  open(() => now, journals);
  await waitFor(() =>
    assert.match(turnOf("r-retry-1")?.textContent ?? "", new RegExp(words.tries(5))),
  );
  const stream = await waitFor(() => {
    const found = events.open.find((s) => s.url === `/api/v1/sessions/${SID}/stream`);
    assert.ok(found);
    return found;
  });
  const send = (e: RunEvent) => stream.named.get("run")?.({ data: JSON.stringify(e) });
  // The retry's first try fails before the session lists its run: its
  // answer is drawn after the stream brought that try.
  for (const e of [again[0] as RunEvent, ...tryEvents(again, 1)]) send(e);
  const running = record("r-retry-2", "running", {
    retry_of: "r-retry-1",
    created_at: "2026-12-04T09:01:00Z",
  });
  now = session([busy, failed, running]);
  stream.named.get("session")?.({ data: JSON.stringify(now) });
  // The person's Retry gave the turn five more tries: the sixth failed, the seventh is under way.
  await waitFor(() => assert.equal(turnLabel("r-retry-2"), words.retrying(7, 10)));
  assert.equal(turnOf("r-retry-1"), null, "the failed run is drawn as the run that asks it again");
  assert.match(rowLabel(), new RegExp(`${turnLabel("r-retry-2")}$`));
  for (let attempt = 2; attempt <= 5; attempt++) {
    const [begins, says, fails] = tryEvents(again, attempt) as [RunEvent, RunEvent, RunEvent];
    send(begins);
    send(says);
    // Each try writes the answer afresh: its own words, none of a try before it.
    await waitFor(() => assert.match(answerOf("r-retry-2"), new RegExp(`Draft 1\\.${attempt}\\.`)));
    assert.doesNotMatch(answerOf("r-retry-2"), /Draft 0\.|Draft 1\.[1-5]\.Draft/);
    send(fails);
    const label = attempt === 5 ? words.allTriesFailed(10) : words.retrying(6 + attempt, 10);
    await waitFor(() => assert.equal(turnLabel("r-retry-2"), label));
    // The row reads the turn's own label, before the page is painted.
    assert.match(rowLabel(), new RegExp(`${turnLabel("r-retry-2")}$`));
  }
  now = session([
    busy,
    failed,
    record("r-retry-2", "failed", {
      retry_of: "r-retry-1",
      error: "sandbox: no runtime (try 1.5)",
    }),
  ]);
  stream.named.get("session")?.({ data: JSON.stringify(now) });
  await waitFor(() =>
    assert.match(
      turnOf("r-retry-2")?.querySelector("[data-callout-facts]")?.textContent ?? "",
      new RegExp(words.tries(10)),
    ),
  );
  const live = await triesShown("r-retry-2");
  assert.equal(live.length, 10);
  // Every failed try keeps its words behind Show Details, the failed run's
  // last one included; the answer is the last try's.
  const details = turnOf("r-retry-2")?.querySelector('[data-testid="tries"]')?.textContent ?? "";
  for (const said of ["Draft 0.1.", "Draft 0.5.", "Draft 1.1.", "Draft 1.4."])
    assert.ok(details.includes(said), said);
  assert.match(answerOf("r-retry-2"), /Draft 1\.5\./);
  assert.match(live[5] ?? "", /^Try 6/, "the retry's first try is the sixth");

  // Read again, from the record and the journal: the same tries.
  cleanup();
  net?.restore();
  open(() => now, journals);
  await waitFor(() =>
    assert.match(
      turnOf("r-retry-2")?.querySelector("[data-callout-facts]")?.textContent ?? "",
      new RegExp(words.tries(10)),
    ),
  );
  assert.deepEqual(await triesShown("r-retry-2"), live);
});

test("until the failed run's journal is read, a retry names no try rather than a wrong one", async () => {
  const first = fiveFailedTries("r-pend-1", 0);
  const failed = record("r-pend-1", "failed", { error: "sandbox: no runtime (try 0.5)" });
  const running = record("r-pend-2", "running", { retry_of: "r-pend-1" });
  let read: (events: unknown) => void = () => {};
  const journal = new Promise((done) => {
    read = done;
  });
  const events = sessionEvents();
  restoreEvents = events.restore;
  onView ??= stubOnView();
  net = stubFetch({
    [`GET /api/v1/sessions/${SID}`]: () => session([failed, running]),
    "GET /api/v1/runs/r-pend-1/events": () => journal,
    "GET /api/v1/runs/r-pend-2/events": () => ({ events: [], complete: true }),
  });
  render(
    <ThreadRoom
      id={SID}
      me="ada"
      initial={sessionPage(session([failed, running]))}
      tick={0}
      agents={[]}
      projects={[]}
      root={null}
      workspaceName="Acme"
      canRun
      onOpenChannel={() => {}}
      onOpenThread={() => {}}
      onChanged={() => {}}
    />,
  );
  const stream = await waitFor(() => {
    const found = events.open.find((s) => s.url === `/api/v1/sessions/${SID}/stream`);
    assert.ok(found);
    return found;
  });
  const again = fiveFailedTries("r-pend-2", 1);
  const send = (e: RunEvent | undefined) => stream.named.get("run")?.({ data: JSON.stringify(e) });
  for (const e of again.slice(0, 3)) send(e);
  await waitFor(() => assert.match(answerOf("r-pend-2"), /Draft 1\.1\./));
  // Its first try fails while the failed run's journal is still being read.
  send(again[3]);
  await new Promise((done) => setTimeout(done, 50));
  assert.equal(turnLabel("r-pend-2"), "", "no try is named while the count is not known");
  assert.ok(!document.body.textContent?.includes("attempt"));
  read({ events: first, complete: true });
  await waitFor(() => assert.equal(turnLabel("r-pend-2"), words.retrying(7, 10)));
  // The retry is the one answer at work: its turn says so, and Active runs does not again.
  assert.equal(activeRuns(), null);
});

test("a browser a failed try opened stays reachable from the answer the next try gave", async () => {
  const run = "r-browse-1";
  const time = (s: number) => `2026-12-04T09:02:0${s}Z`;
  const step = (seq: number, type: string, data?: Record<string, unknown>) =>
    ({ run, agent: "lead", type, seq, time: time(seq), data }) as unknown as RunEvent;
  const navigate = { id: "call-1", name: "browser__browser_navigate" };
  const journal = [
    step(1, "run.accepted.v1"),
    step(2, "run.started.v1", { attempt: 1 }),
    step(3, "run.delta.tool.call.v1", {
      ...navigate,
      phase: "executing",
      arguments: { url: "https://example.com" },
    }),
    step(4, "run.delta.tool.done.v1", {
      ...navigate,
      result: "- Page URL: https://example.com/\n- Page Title: Example Domain",
    }),
    // The try fails with a click under way: it never finished.
    step(5, "run.delta.tool.call.v1", {
      id: "call-2",
      name: "browser__browser_click",
      phase: "executing",
      arguments: { element: "More information" },
    }),
    step(6, "run.failed.v1", { attempt: 1, error: "sandbox: no runtime" }),
    step(7, "run.resumed.v1", { attempt: 2 }),
    step(8, "run.delta.text.v1", { text: "The page is Example Domain." }),
    step(9, "run.completed.v1"),
  ];
  const events = sessionEvents();
  restoreEvents = events.restore;
  open(() => session([record(run, "completed")]), { [run]: journal });
  await waitFor(() => assert.match(answerOf(run), /The page is Example Domain\./));
  const card = within(await waitFor(() => screen.getByTestId("browser-card")));
  const browser = defaultCopy.workbenchBrowser.card;
  assert.ok(card.getByText("Example Domain"), "where the failed try left the browser");
  // Both steps are the session's browser work; the unfinished click is not running.
  assert.ok(card.getByText(`${browser.steps(2)} · ${browser.on("browser")}`));
  assert.equal(card.queryByText(new RegExp(browser.working)), null);
});
