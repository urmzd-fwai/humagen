import assert from "node:assert/strict";
import { afterEach, test } from "node:test";
import { defaultCopy } from "@humagen/components";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import type { Run } from "../../../packages/client/src/generated/types.ts";
import type { Revision, ThreadMessage, ThreadPage } from "./api.ts";
import { stubEventSource, stubFetch } from "./dom.ts";
import { ThreadRoom } from "./Room.tsx";
import type { Alert } from "./sessionCenter.ts";

// A session's alerts sit in its transcript where they happened: right after
// the answer they are about, or at their own time. Each is one line, the
// same alert raised again on one answer is one line with a count, and a
// settled one stays in the history, muted.

let net: ReturnType<typeof stubFetch> | undefined;
let restoreEvents: (() => void) | undefined;
afterEach(() => {
  cleanup();
  restoreEvents?.();
  restoreEvents = undefined;
  net?.restore();
  net = undefined;
});

const SID = "s_alerts";

const reviewer = (name: string): Revision => ({
  rev: 1,
  spec: { name, description: "", provider: "offline", model: "offline", system_prompt: "." },
  created_at: "2026-11-22T09:00:00Z",
  created_by: "ada",
  hash: name,
});

const message = (id: string, text: string, at: string): ThreadMessage =>
  ({
    id,
    thread: SID,
    by: "ada",
    name: "Ada",
    text,
    mentions: [],
    via: "console",
    at,
  }) as ThreadMessage;

const run = (id: string, agent: string, at: string): Run =>
  ({
    id,
    tag_id: id,
    tenant: "default",
    agent,
    rev: 1,
    origin: "api",
    text: "Review it",
    root: id,
    depth: 0,
    thread: SID,
    lease: 0,
    granted: 0,
    spent: 0,
    calls: 0,
    status: "completed",
    answer: "Looks fine.",
    citations: [],
    created_at: at,
    updated_at: at,
  }) as unknown as Run;

const page = {
  thread: {
    id: SID,
    project: "",
    channel: "general",
    visibility: "private",
    participants: [],
    version: 1,
    created_by: "ada",
    created_at: "2026-11-22T09:00:00Z",
    updated_at: "2026-11-22T09:00:00Z",
    session: {},
  },
  turns: [
    { kind: "message", message: message("m-1", "Review pull request 412", "2026-11-22T09:00:00Z") },
    // A server time with an offset and a fraction, as Go writes it.
    { kind: "run", run: run("r-1", "github-reviewer", "2026-11-22T04:00:01.123456-05:00") },
    { kind: "message", message: message("m-2", "Check the format too", "2026-11-22T09:05:00Z") },
    { kind: "run", run: run("r-2", "code-reviewer", "2026-11-22T09:05:01Z") },
  ],
  next: null,
  answers: { agent: "github-reviewer", from: "session" },
} as unknown as ThreadPage;

const base = { session: SID, rule: "", severity: "warning", priority: "normal" } as const;
const eval_ = (id: string, agent: string, on: string, at: string): Alert => ({
  ...base,
  id,
  kind: "eval",
  agent,
  message: on,
  run_id: on,
  action: "review",
  title: `${agent} needs review: format`,
  state: "open",
  at,
});

function room(
  alerts: Alert[],
  routes: Record<string, (body: unknown) => unknown> = {},
  onOpenThread?: (id: string) => void,
  initial: ThreadPage = page,
) {
  restoreEvents = stubEventSource();
  net = stubFetch({
    [`GET /api/v1/sessions/${SID}`]: () => ({ id: SID, messages: [], children: [], links: [] }),
    [`GET /api/v1/sessions/${SID}?view=thread`]: () => initial,
    "GET /api/v1/sessions/options": () => ({ images: [], imageRegistries: [], repos: [] }),
    "GET /api/v1/people": () => ({ people: [], next: null }),
    "GET /api/v1/alerts": () => ({ alerts }),
    ...routes,
  });
  render(
    <ThreadRoom
      id={SID}
      me="ada"
      initial={initial}
      tick={0}
      agents={[reviewer("github-reviewer"), reviewer("code-reviewer")]}
      projects={[]}
      root={null}
      workspaceName="Acme"
      canRun
      alertAccess={{ write: true }}
      onOpenThread={onOpenThread}
      onOpenChannel={() => {}}
      onChanged={() => {}}
    />,
  );
}

/** The transcript in reading order: each turn by its id, each alert line by its name. */
const reading = () =>
  [...document.querySelectorAll<HTMLElement>("[data-turn-id], section[data-alert-line]")]
    .map((el) =>
      el.hasAttribute("data-alert-line")
        ? `alert:${el.getAttribute("aria-label")?.replace(/^Alert: /, "")}`
        : `turn:${el.getAttribute("data-turn-id")}`,
    )
    // An answer marks its turn on more than one element.
    .filter((entry, i, all) => entry !== all[i - 1]);

test("alerts sit in the transcript where they happened: after their answer, its caller, or at their own time", async () => {
  room(
    [
      // Raised in the wrong order on purpose: placement is by time, not by arrival.
      eval_("a-dup-2", "code-reviewer", "r-2", "2026-11-22T09:07:00Z"),
      eval_("a-1", "github-reviewer", "r-1", "2026-11-22T09:01:00Z"),
      eval_("a-dup-1", "code-reviewer", "r-2", "2026-11-22T09:06:00Z"),
      // A specialist r-1 called: after r-1, though it was raised after the next question.
      {
        ...base,
        id: "a-child",
        kind: "run_failed",
        agent: "security-reviewer",
        run_id: "r-child",
        title: "security-reviewer failed",
        state: "open",
        priority: "urgent",
        at: "2026-11-22T09:06:30Z",
      },
      // No message and no run: at its own time, between the two exchanges.
      {
        ...base,
        id: "a-plain",
        kind: "session",
        title: "Confirm the owner",
        state: "open",
        at: "2026-11-22T09:03:00Z",
      },
      // Older than every turn, and settled: first, muted.
      {
        ...base,
        id: "a-old",
        kind: "session",
        title: "Pick a reviewer",
        state: "resolved",
        at: "2026-11-22T08:00:00Z",
      },
    ],
    {
      "GET /api/v1/runs/r-child": () => ({
        ...run("r-child", "security-reviewer", ""),
        root: "r-1",
      }),
    },
    () => {},
  );
  await waitFor(() =>
    assert.deepEqual(reading(), [
      "alert:Pick a reviewer",
      "turn:m-1",
      "turn:r-1",
      "alert:GitHub Reviewer Needs review: format",
      "alert:Confirm the owner",
      "alert:Security Reviewer Failed",
      "turn:m-2",
      "turn:r-2",
      "alert:Code Reviewer Needs review: format",
    ]),
  );

  // One quiet line: a status, the agent by its shown name, the reason, one action.
  // Its name is what it shows.
  const line = screen.getByRole("region", { name: "Alert: GitHub Reviewer Needs review: format" });
  assert.ok(within(line).getByRole("img", { name: "Waiting" }));
  assert.ok(within(line).getByText("GitHub Reviewer"));
  assert.ok(within(line).getByText("Needs review: format"));
  assert.equal(within(line).queryByText(/@github-reviewer/), null);
  // Beside its own answer, a link back to that answer goes nowhere new.
  assert.equal(within(line).queryByRole("link"), null);
  assert.deepEqual(
    within(line)
      .getAllByRole("button")
      .map((b) => b.getAttribute("aria-label") ?? b.textContent),
    ["Review", "Mark Done", "More alert actions"],
  );

  // The same alert raised twice on one answer is one line with a count.
  const repeated = screen.getAllByRole("region", {
    name: "Alert: Code Reviewer Needs review: format",
  });
  assert.equal(repeated.length, 1);
  assert.ok(within(repeated[0]!).getByText("Raised 2 times"));

  // A specialist's answer that is not on view opens at its own address.
  const child = screen.getByRole("region", { name: "Alert: Security Reviewer Failed" });
  assert.equal(
    within(child).getByRole("link", { name: "View" }).getAttribute("href"),
    "/messages/r-child",
  );

  // Settled, it stays where it happened, muted: the status keeps its slot, the state reads at the right.
  const old = screen.getByRole("region", { name: "Alert: Pick a reviewer" });
  assert.equal(old.getAttribute("data-alert-state"), "resolved");
  assert.ok(within(old).getByRole("img", { name: "Done" }));
  assert.ok(within(old).getByText("Done"));
  assert.equal(within(old).queryByRole("button", { name: "Mark Done" }), null);

  // The header counts the lines drawn and goes to the first one still waiting.
  const jump = screen.getByRole("button", { name: "Go to the first of 4 open alerts" });
  fireEvent.click(jump);
  assert.equal(document.activeElement, line);
});

test("marking a repeated alert done settles every copy, keeps focus on the line, and Undo opens them again", async () => {
  const states: Record<string, string> = { "a-dup-1": "open", "a-dup-2": "open" };
  const writes: { id: string; state: string }[] = [];
  const alerts = () => [
    {
      ...eval_("a-dup-1", "code-reviewer", "r-2", "2026-11-22T09:06:00Z"),
      state: states["a-dup-1"],
    },
    {
      ...eval_("a-dup-2", "code-reviewer", "r-2", "2026-11-22T09:07:00Z"),
      state: states["a-dup-2"],
    },
  ];
  const patch = (id: string) => (body: unknown) => {
    const state = (body as { state: string }).state;
    states[id] = state;
    writes.push({ id, state });
    return { ...eval_(id, "code-reviewer", "r-2", "2026-11-22T09:06:00Z"), state };
  };
  room([], {
    "GET /api/v1/alerts": () => ({ alerts: alerts() }),
    "PATCH /api/v1/alerts/a-dup-1": patch("a-dup-1"),
    "PATCH /api/v1/alerts/a-dup-2": patch("a-dup-2"),
  });
  const name = { name: "Alert: Code Reviewer Needs review: format" };
  const line = await screen.findByRole("region", name);
  // The live region is there before anything changes, so its words are announced.
  const status = document.querySelector('p[role="status"][data-alert-undo]');
  assert.ok(status);
  assert.equal(status.textContent, "");
  fireEvent.click(within(line).getByRole("button", { name: "Mark Done" }));
  await waitFor(() =>
    assert.equal(screen.getByRole("region", name).getAttribute("data-alert-state"), "resolved"),
  );
  // The same line, settled, holds focus: it was not drawn again, and focus did not fall to the page.
  assert.equal(screen.getByRole("region", name), line);
  await waitFor(() => assert.equal(document.activeElement, line));
  assert.deepEqual(
    writes.map((w) => w.state),
    ["resolved", "resolved"],
  );
  assert.deepEqual(writes.map((w) => w.id).sort(), ["a-dup-1", "a-dup-2"]);
  assert.match(status.textContent ?? "", /Alert updated/);
  // Nothing waits now: the header has no way to an open alert.
  assert.equal(screen.queryByRole("button", { name: /open alert/ }), null);
  fireEvent.click(screen.getByRole("button", { name: "Undo" }));
  await waitFor(() =>
    assert.equal(screen.getByRole("region", name).getAttribute("data-alert-state"), "open"),
  );
  assert.deepEqual(
    writes.slice(2).map((w) => w.state),
    ["open", "open"],
  );
  assert.equal(status.textContent, "");
  assert.ok(screen.getByRole("button", { name: "Go to the open alert" }));
  // Undo is brief; a settled line's menu can always open it again.
  fireEvent.click(
    within(screen.getByRole("region", name)).getByRole("button", { name: "Mark Done" }),
  );
  await waitFor(() =>
    assert.equal(screen.getByRole("region", name).getAttribute("data-alert-state"), "resolved"),
  );
  const settled = screen.getByRole("region", name);
  fireEvent.click(within(settled).getByRole("button", { name: "More alert actions" }));
  fireEvent.click(within(settled).getByRole("menuitem", { name: "Reopen" }));
  await waitFor(() =>
    assert.equal(screen.getByRole("region", name).getAttribute("data-alert-state"), "open"),
  );
  assert.deepEqual(
    writes.slice(4).map((w) => w.state),
    ["resolved", "resolved", "open", "open"],
  );
});

test("Review asks the agent about the newest copy, and Snooze waits in the menu", async () => {
  const reviewed: string[] = [];
  const snoozed: unknown[] = [];
  let opened = "";
  room(
    [eval_("a-1", "github-reviewer", "r-1", "2026-11-22T09:01:00Z")],
    {
      "POST /api/v1/alerts/a-1/review": () => {
        reviewed.push("a-1");
        return { id: "s_review" };
      },
      "PATCH /api/v1/alerts/a-1": (body) => {
        snoozed.push(body);
        return {
          ...eval_("a-1", "github-reviewer", "r-1", "2026-11-22T09:01:00Z"),
          state: "snoozed",
        };
      },
    },
    (id) => {
      opened = id;
    },
  );
  const line = await screen.findByRole("region", {
    name: "Alert: GitHub Reviewer Needs review: format",
  });
  fireEvent.click(within(line).getByRole("button", { name: "Review" }));
  await waitFor(() => assert.equal(opened, "s_review"));
  assert.deepEqual(reviewed, ["a-1"]);
  assert.equal(within(line).queryByRole("button", { name: "Snooze 1h" }), null);
  fireEvent.click(within(line).getByRole("button", { name: "More alert actions" }));
  fireEvent.click(within(line).getByRole("menuitem", { name: "Snooze 1h" }));
  await waitFor(() => assert.equal(snoozed.length, 1));
  assert.equal((snoozed[0] as { state: string }).state, "snoozed");
});

test("a failed answer's own alert is a fact in its callout, marked done from its menu, even with no Retry", async () => {
  const failed = {
    ...page,
    turns: [
      page.turns[0],
      {
        kind: "run",
        // Not retryable: the card offers no button of its own.
        run: {
          ...run("r-1", "github-reviewer", "2026-11-22T09:00:01Z"),
          status: "failed",
          answer: "",
          error: "permission denied",
        },
      },
    ],
  } as unknown as ThreadPage;
  const writes: unknown[] = [];
  let state = "open";
  const alert: Alert = {
    ...base,
    id: "a-failed",
    kind: "run_failed",
    agent: "github-reviewer",
    run_id: "r-1",
    action: "retry",
    title: "github-reviewer failed",
    state: "open",
    priority: "urgent",
    at: "2026-11-22T09:00:05Z",
  };
  room(
    [],
    {
      "GET /api/v1/alerts": () => ({ alerts: [{ ...alert, state }] }),
      "PATCH /api/v1/alerts/a-failed": (body) => {
        writes.push(body);
        state = (body as { state: string }).state;
        return { ...alert, state };
      },
    },
    () => {},
    failed,
  );
  // No line of its own: the alert is a fact in the failure's callout, and its menu marks it done.
  const status = await screen.findByRole("link", { name: "Alert open" });
  assert.equal(document.querySelector("section[data-alert-line]"), null);
  const callout = status.closest<HTMLElement>('[data-aui="status-callout"]');
  assert.ok(callout?.closest('[data-turn-id="r-1"]'));
  assert.equal(status.getAttribute("href"), "/alerts?alert=a-failed");
  // Not retryable: no Retry, and no bare check mark beside the menu.
  assert.equal(within(callout as HTMLElement).queryByRole("button", { name: "Retry" }), null);
  assert.equal(screen.queryByRole("button", { name: "Mark Done" }), null);
  assert.ok(screen.getByRole("button", { name: "Go to the open alert" }));
  const more = () =>
    within(callout as HTMLElement).getByRole("button", { name: "More actions for this failure" });
  fireEvent.click(more());
  assert.deepEqual(
    within(callout as HTMLElement)
      .getAllByRole("menuitem")
      .map((m) => m.textContent),
    ["Report Issue", "Copy Details", "Open Run", "Mark Alert Done"],
  );
  fireEvent.click(
    within(callout as HTMLElement).getByRole("menuitem", { name: "Mark Alert Done" }),
  );
  await waitFor(() => assert.deepEqual(writes, [{ state: "resolved" }]));
  // Done, the callout says so where it said open, and its menu opens it again.
  const done = await screen.findByRole("link", { name: "Alert done" });
  assert.equal(done.getAttribute("data-alert-state"), "resolved");
  assert.equal(screen.queryByRole("button", { name: /open alert/ }), null);
  fireEvent.click(more());
  fireEvent.click(within(callout as HTMLElement).getByRole("menuitem", { name: "Reopen Alert" }));
  await waitFor(() => assert.deepEqual(writes, [{ state: "resolved" }, { state: "open" }]));
  await screen.findByRole("link", { name: "Alert open" });
});

test("an alert about a turn not loaded yet is listed as earlier, not placed among other turns", async () => {
  room(
    [
      eval_("a-early", "code-reviewer", "r-old", "2026-11-22T09:30:00Z"),
      {
        ...eval_("a-early-done", "github-reviewer", "r-old", "2026-11-22T09:31:00Z"),
        state: "resolved",
      },
    ],
    // r-old is a turn of its own on a page not read yet.
    { "GET /api/v1/runs/r-old": () => ({ ...run("r-old", "code-reviewer", ""), root: "r-old" }) },
    undefined,
    { ...page, next: "older" } as ThreadPage,
  );
  const line = await screen.findByRole("region", {
    name: "Alert: Code Reviewer Needs review: format",
  });
  assert.ok(screen.getByText("Earlier in this session"));
  // It reads before the loaded turns, and its View opens its own turn.
  assert.deepEqual(reading().slice(0, 2), ["alert:Code Reviewer Needs review: format", "turn:m-1"]);
  assert.equal(
    within(line).getByRole("link", { name: "View" }).getAttribute("href"),
    `/messages/${SID}?message=r-old`,
  );
  // A settled one waits for its turn to load.
  assert.equal(
    screen.queryByRole("region", { name: "Alert: GitHub Reviewer Needs review: format" }),
    null,
  );
});

test("on a phone the line's action waits in its menu, so the line stays one row", async () => {
  const wide = window.matchMedia;
  window.matchMedia = ((query: string) => ({
    matches: false,
    media: query,
    addEventListener() {},
    removeEventListener() {},
  })) as unknown as typeof window.matchMedia;
  try {
    room([eval_("a-1", "github-reviewer", "r-1", "2026-11-22T09:01:00Z")], {}, () => {});
    const line = await screen.findByRole("region", {
      name: "Alert: GitHub Reviewer Needs review: format",
    });
    assert.equal(within(line).queryByRole("button", { name: "Review" }), null);
    fireEvent.click(within(line).getByRole("button", { name: "More alert actions" }));
    assert.ok(within(line).getByRole("menuitem", { name: "Review" }));
  } finally {
    window.matchMedia = wide;
  }
});

test("Report Issue files the failure as a bug in the project's action items, with the details and a note", async () => {
  const failed = {
    ...page,
    turns: [
      page.turns[0],
      {
        kind: "run",
        run: {
          ...run("r-1", "github-reviewer", "2026-11-22T09:00:01Z"),
          project: "Launch",
          status: "failed",
          answer: "",
          error:
            "durable: max attempts exhausted: provider anthropic (model claude-nope, status 404): not found",
        },
      },
    ],
  } as unknown as ThreadPage;
  const reports: unknown[] = [];
  room(
    [],
    {
      "POST /api/v1/runs/r-1/report": (body) => {
        reports.push(body);
        return {
          id: "project-bug-1",
          kind: "bug",
          source_run: "r-1",
          thread: SID,
          title: "t",
          text: "x",
          can_start: false,
        };
      },
    },
    () => {},
    failed,
  );
  const lead = "Anthropic has no model named claude-nope.";
  await screen.findByText(lead);
  fireEvent.click(screen.getByRole("button", { name: "More actions for this failure" }));
  fireEvent.click(screen.getByRole("menuitem", { name: "Report Issue" }));
  const form = await screen.findByTestId("report-issue");
  // The details are shown before they are sent, and they never leave the workspace.
  assert.match(form.textContent ?? "", /Run: r-1/);
  assert.equal(form.querySelector('a[href*="github.com"]'), null);
  fireEvent.change(within(form).getByRole("textbox", { name: "Note" }), {
    target: { value: "Every review fails like this." },
  });
  fireEvent.click(within(form).getByRole("button", { name: "Report Issue" }));
  await waitFor(() => assert.equal(reports.length, 1));
  const sent = reports[0] as { summary: string; note: string; details: string };
  assert.equal(sent.summary, lead);
  assert.equal(sent.note, "Every review fails like this.");
  assert.match(sent.details, /Session: .*s_alerts/);
  assert.match(sent.details, /Run: r-1/);
  const open = await within(form).findByRole("link", { name: "Open Action Items" });
  assert.match(open.getAttribute("href") ?? "", /#action-items$/);
  assert.ok(form.textContent?.includes("Launch's action items"));
});

test("a failed answer asked again is one callout: it counts the earlier tries, and once it works it is one quiet line", async () => {
  const failedRun = {
    ...run("r-1", "github-reviewer", "2026-11-22T09:00:01Z"),
    status: "failed",
    answer: "",
    error: "durable: max attempts exhausted: provider anthropic (model m, status 404): not found",
  };
  const retry = (status: string, answer = "") =>
    ({
      ...run("r-2", "github-reviewer", "2026-11-22T09:01:00Z"),
      retry_of: "r-1",
      status,
      answer,
      ...(status === "failed" ? { error: failedRun.error } : {}),
    }) as unknown as Run;
  for (const [status, answer, says] of [
    ["failed", "", "Anthropic has no model named m."],
    ["completed", "Looks fine.", defaultCopy.turnCallout.retried(1)],
  ] as const) {
    const shown = {
      ...page,
      turns: [
        page.turns[0],
        { kind: "run", run: failedRun },
        { kind: "run", run: retry(status, answer) },
      ],
    } as unknown as ThreadPage;
    room([], {}, () => {}, shown);
    await screen.findByText(says, { exact: false });
    // The failed run is drawn as the run that asks it again: one callout, never two.
    assert.equal(document.querySelector('[data-turn-id="r-1"]'), null);
    assert.ok(document.querySelector('[data-turn-id="r-2"]'));
    assert.ok(document.querySelectorAll('[data-aui="status-callout"]').length <= 1);
    if (status === "failed")
      await waitFor(() =>
        assert.ok(screen.getByText(defaultCopy.turnCallout.tries(2), { exact: false })),
      );
    else assert.ok(screen.getByText("Looks fine."));
    cleanup();
    net?.restore();
    restoreEvents?.();
  }
});

test("Active runs uses the transcript's cumulative count when a failed run is asked again", async () => {
  const failedRun = {
    ...run("r-1", "github-reviewer", "2026-11-22T09:00:01Z"),
    status: "failed",
    error: "provider unavailable",
  };
  const next = {
    ...run("r-2", "github-reviewer", "2026-11-22T09:01:00Z"),
    status: "accepted",
    retry_of: "r-1",
    answer: "",
  };
  // Another answer at work, so the list is there.
  const busy = {
    ...run("r-busy", "scout", "2026-11-22T08:59:00Z"),
    status: "running",
    text: "Check the budget",
    answer: "",
  };
  const shown = {
    ...page,
    turns: [
      page.turns[0],
      { kind: "run", run: busy },
      { kind: "run", run: failedRun },
      { kind: "run", run: next },
    ],
  } as unknown as ThreadPage;
  room([], {}, () => {}, shown);
  // The failed run's journal is gone: its record stands as one try, and how
  // many it made is not known, so no budget is said rather than a guessed one.
  const label = defaultCopy.turnCallout.retrying(2);
  const transcript = within(document.querySelector<HTMLElement>('[data-turn-id="r-2"]')!);
  await transcript.findByText(label);
  assert.equal(transcript.queryByText(/Retrying · \d+ of \d+/), null);
  const list = within(screen.getByRole("list", { name: "Active runs" }));
  assert.ok(list.getByRole("button", { name: new RegExp(`Review it ${label}`) }));
  // The failed run and its retry are one row.
  assert.equal(list.getAllByRole("listitem").length, 2);
});

test("a retry's run names the run it asks again, and only the inbox's people may retry here", async () => {
  const { reportText, retryChains, retryRight } = await import("./FailureCard.tsx");
  for (const limit of [300, 2000, 8000]) {
    const prefix = "x".repeat(limit - 4);
    assert.equal(reportText(`${prefix}😀é`, limit), `${prefix}😀`);
    assert.equal(reportText(`${prefix}é😀`, limit), `${prefix}é`);
  }
  const failed = (id: string, retry_of?: string) =>
    ({
      ...run(id, "helper", "2026-11-22T09:00:01Z"),
      retry_of,
      status: "failed",
    }) as unknown as Run;
  const chain = retryChains([
    failed("r-1"),
    failed("r-2", "r-1"),
    { ...failed("r-3", "r-2"), status: "completed" } as unknown as Run,
    failed("r-9"),
  ]);
  assert.deepEqual([...chain.hidden].sort(), ["r-1", "r-2"]);
  assert.deepEqual(
    chain.earlier.get("r-3")?.map((r) => r.id),
    ["r-1", "r-2"],
  );
  assert.equal(chain.earlier.has("r-9"), false);

  const ana = { id: "ana", display: "Ana", user: "ana" };
  const asked = { ...failed("r-1"), actor: ana } as unknown as Run;
  assert.deepEqual(retryRight(asked, "ana", true), { allowed: true });
  assert.deepEqual(retryRight(asked, "ben", true), {
    allowed: false,
    line: "Only Ana can retry this.",
  });
  const nobody = { ...failed("r-1"), actor: { id: "svc", bot: true } } as unknown as Run;
  assert.deepEqual(retryRight(nobody, "ben", true), { allowed: true });
  assert.deepEqual(retryRight(nobody, "ben", false), {
    allowed: false,
    line: defaultCopy.turnCallout.onlyRunners,
  });
  // Only a turn a person asked through the API, at the top of its tree, is asked again.
  assert.deepEqual(retryRight({ ...asked, origin: "slack" } as Run, "ana", true), {
    allowed: false,
  });
  assert.deepEqual(retryRight({ ...asked, parent: "r-0" } as Run, "ana", true), { allowed: false });
});
