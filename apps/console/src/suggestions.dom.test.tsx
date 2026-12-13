import assert from "node:assert/strict";
import { afterEach, test } from "node:test";
import { defaultCopy } from "@humagen/components";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { AgentDetail } from "./AgentDetail.tsx";
import { AlertsPage } from "./AlertsPage.tsx";
import type { EvalCandidate, Revision } from "./api.ts";
import { stubFetch } from "./dom.ts";
import type { Route } from "./route.ts";
import { type Alert, alertActionLabel } from "./sessionCenter.ts";

/*
 * RFC 0019 slice 1 in the console: a suggestion's row in Alerts, and Draft
 * a Fix on Agent > Evals, which posts the person's brief in the agent's
 * manage session.
 */

let net: ReturnType<typeof stubFetch> | undefined;
afterEach(() => {
  cleanup();
  net?.restore();
  net = undefined;
});

const now = new Date().toISOString();
const day = 24 * 60 * 60 * 1000;

/** What workspace maintenance raises for an agent's manager: Low, with no session. */
const flagged: Alert = {
  id: "sg1",
  kind: "suggestion",
  rule: "suggestion/agent.flagged/humagen-writer",
  priority: "low",
  severity: "warning",
  state: "open",
  agent: "humagen-writer",
  title: "Humagen Writer: 2 flagged answers",
  body: "Incomplete 1, Wrong 1",
  action: "/agents/humagen-writer/evals",
  who: ["ada"],
  at: now,
  // Triage skips suggestions. Were one written, the row would still show none.
  triage: {
    source: "rules",
    cause: "Two answers were rated down.",
    severity: "warning",
    next_step: "Read the feedback.",
    at: now,
  },
};

/** The suggestion's row in the Alerts list, found by its title. */
async function suggestionRow(): Promise<HTMLElement> {
  const title = await screen.findByText(flagged.title);
  return title.closest("li") as HTMLElement;
}

test("a suggestion's row says Low and Suggestion, offers its kind's button and Dismiss, and has no triage", async () => {
  const sent: unknown[] = [];
  net = stubFetch({
    "GET /api/v1/alerts": () => ({ alerts: [flagged] }),
    "PATCH /api/v1/alerts/sg1": (body) => {
      sent.push(body);
      return { ...flagged, ...(body as object) };
    },
  });
  const went: Route[] = [];
  render(
    <AlertsPage
      route={{ page: "alerts" }}
      go={(route) => went.push(route)}
      canWrite
      onChanged={() => {}}
      tick={0}
    />,
  );
  const row = within(await suggestionRow());
  assert.ok(row.getByText(defaultCopy.supervision.alertSources.suggestion as string));
  assert.ok(row.getByText("Low"));
  // The title opens the page that does the job, and so does the button named by its kind.
  assert.equal(
    row.getByRole("link", { name: flagged.title }).getAttribute("href"),
    "/agents/humagen-writer/evals",
  );
  fireEvent.click(row.getByRole("button", { name: "Review Feedback" }));
  assert.deepEqual(went, [{ page: "agent", name: "humagen-writer", tab: "evals" }]);

  // The check mark is Dismiss, written beside it where nothing hovers (a phone) as well.
  const dismiss = row.getByRole("button", { name: "Dismiss" });
  assert.match(dismiss.textContent ?? "", /Dismiss/);
  assert.equal(row.queryByRole("button", { name: defaultCopy.attention.markDone }), null);

  // No triage line, and nothing of the triage on the row.
  assert.equal(row.queryByRole("button", { name: /suggested triage/i }), null);
  assert.equal(row.queryByText("Two answers were rated down."), null);

  // Its ⋯ snoozes it a week, and offers no hour.
  fireEvent.click(row.getByRole("button", { name: defaultCopy.attention.more }));
  assert.equal(screen.queryByRole("menuitem", { name: defaultCopy.attention.snooze }), null);
  const pressed = Date.now();
  fireEvent.click(screen.getByRole("menuitem", { name: "Snooze a Week" }));
  await waitFor(() => assert.equal(sent.length, 1));
  const snooze = sent[0] as { state: string; snoozed_until: string };
  assert.equal(snooze.state, "snoozed");
  const until = Date.parse(snooze.snoozed_until) - pressed;
  assert.ok(until > 7 * day - 60_000 && until < 7 * day + 60_000, `snoozed for ${until} ms`);
  // Nothing was asked of an agent.
  assert.equal(
    net.seen.some((r) => r.path.includes("/review")),
    false,
  );
});

test("Undo after Dismiss opens the suggestion again with state open", async () => {
  let state: Alert["state"] = "open";
  const sent: unknown[] = [];
  net = stubFetch({
    "GET /api/v1/alerts": (_body, query) => ({
      alerts: query.get("state") === state ? [{ ...flagged, state }] : [],
    }),
    "PATCH /api/v1/alerts/sg1": (body) => {
      sent.push(body);
      state = (body as { state: Alert["state"] }).state;
      return { ...flagged, state };
    },
  });
  render(
    <AlertsPage route={{ page: "alerts" }} go={() => {}} canWrite onChanged={() => {}} tick={0} />,
  );
  fireEvent.click(within(await suggestionRow()).getByRole("button", { name: "Dismiss" }));
  // Dismissed, it leaves the list of what waits.
  await waitFor(() => assert.equal(screen.queryByText(flagged.title), null));
  fireEvent.click(await screen.findByRole("button", { name: "Undo" }));
  await waitFor(() => assert.deepEqual(sent, [{ state: "resolved" }, { state: "open" }]));
  // Open again, it is back in the list.
  assert.ok(await suggestionRow());
});

test("the dismissal that mutes a kind says so once beside Undo, and Undo turns the kind on again", async () => {
  let state: Alert["state"] = "open";
  // Another kind is muted already; this dismissal, the third, mutes flagged answers.
  let muted = ["agent.unused"];
  const saved: unknown[] = [];
  const prefs = () => ({
    display_name: "Ada",
    theme: "system",
    accent: "blue",
    has_photo: false,
    photo_version: 0,
    pinned: [],
    muted: [],
    muted_suggestions: muted,
  });
  net = stubFetch({
    "GET /api/v1/alerts": (_body, query) => ({
      alerts: query.get("state") === state ? [{ ...flagged, state }] : [],
    }),
    "PATCH /api/v1/alerts/sg1": (body) => {
      state = (body as { state: Alert["state"] }).state;
      if (state === "resolved") muted = [...muted, "agent.flagged"];
      return { ...flagged, state };
    },
    "GET /api/v1/preferences": prefs,
    "PATCH /api/v1/preferences": (body) => {
      saved.push(body);
      const on = (body as { unmute_suggestions: string[] }).unmute_suggestions;
      muted = muted.filter((kind) => !on.includes(kind));
      return prefs();
    },
  });
  render(
    <AlertsPage route={{ page: "alerts" }} go={() => {}} canWrite onChanged={() => {}} tick={0} />,
  );
  fireEvent.click(within(await suggestionRow()).getByRole("button", { name: "Dismiss" }));
  const notice = await screen.findByText(/flagged answers are muted/);
  assert.match(notice.textContent ?? "", /Turn them on again in Notifications/);
  fireEvent.click(screen.getByRole("button", { name: "Undo" }));
  // Only the kind turned on is named, so any other stays as the server has it.
  await waitFor(() =>
    assert.deepEqual(saved, [
      {
        display_name: "Ada",
        theme: "system",
        accent: "blue",
        unmute_suggestions: ["agent.flagged"],
      },
    ]),
  );
  assert.deepEqual(muted, ["agent.unused"]);
  assert.ok(await suggestionRow());
  assert.equal(screen.queryByText(/are muted/), null);
});

test("dismissing a kind muted already says nothing of muting, and Undo leaves it muted", async () => {
  let state: Alert["state"] = "open";
  const saved: unknown[] = [];
  net = stubFetch({
    "GET /api/v1/alerts": (_body, query) => ({
      alerts: query.get("state") === state ? [{ ...flagged, state }] : [],
    }),
    "PATCH /api/v1/alerts/sg1": (body) => {
      state = (body as { state: Alert["state"] }).state;
      return { ...flagged, state };
    },
    "GET /api/v1/preferences": () => ({
      display_name: "Ada",
      theme: "system",
      accent: "blue",
      has_photo: false,
      photo_version: 0,
      pinned: [],
      muted: [],
      muted_suggestions: ["agent.flagged"],
    }),
    "PATCH /api/v1/preferences": (body) => {
      saved.push(body);
      return {};
    },
  });
  render(
    <AlertsPage route={{ page: "alerts" }} go={() => {}} canWrite onChanged={() => {}} tick={0} />,
  );
  fireEvent.click(within(await suggestionRow()).getByRole("button", { name: "Dismiss" }));
  fireEvent.click(await screen.findByRole("button", { name: "Undo" }));
  assert.ok(await suggestionRow());
  assert.equal(screen.queryByText(/are muted/), null);
  assert.deepEqual(saved, []);
});

test("Undo after dismissing a snoozed suggestion opens it, so its dismissal is forgotten", async () => {
  const snoozed: Alert = {
    ...flagged,
    state: "snoozed",
    snoozed_until: new Date(Date.now() + 3 * day).toISOString(),
  };
  const sent: unknown[] = [];
  net = stubFetch({
    "GET /api/v1/alerts": () => ({ alerts: sent.length ? [] : [snoozed] }),
    "PATCH /api/v1/alerts/sg1": (body) => {
      sent.push(body);
      return { ...snoozed, ...(body as object) };
    },
  });
  render(
    <AlertsPage
      route={{ page: "alerts", state: "snoozed" }}
      go={() => {}}
      canWrite
      onChanged={() => {}}
      tick={0}
    />,
  );
  fireEvent.click(within(await suggestionRow()).getByRole("button", { name: "Dismiss" }));
  fireEvent.click(await screen.findByRole("button", { name: "Undo" }));
  // Put back as snoozed, it would keep its dismissal, and the next pass would close it again.
  await waitFor(() => assert.deepEqual(sent, [{ state: "resolved" }, { state: "open" }]));
});

test("a suggestion's button is named by its kind, and an unknown kind's reads Open", () => {
  const kinds: Record<string, string> = {
    "agent.flagged": "Review Feedback",
    "agent.unused": "Review Agent",
    "agent.no_manager": "Assign Manager",
    "project.weekly_update": "Add Weekly Update",
    "agent.renamed": "Open",
  };
  for (const [kind, label] of Object.entries(kinds))
    assert.equal(alertActionLabel({ ...flagged, rule: `suggestion/${kind}/target` }), label, kind);
  // A rule that is not a suggestion's key names no kind.
  assert.equal(alertActionLabel({ ...flagged, rule: "flagged" }), "Open");
});

const writer: Revision = {
  rev: 2,
  spec: {
    name: "humagen-writer",
    description: "Writes a document.",
    provider: "offline",
    model: "offline",
    system_prompt: "Write it.",
    access: { spawn: [] },
  },
  created_at: now,
  created_by: "humagen",
  hash: "h2",
};
const candidate: EvalCandidate = {
  id: "c1",
  run: "r-c1",
  agent: "humagen-writer",
  project: "",
  input: "Write a one-page launch plan as a document",
  reason: "incomplete",
  comment: "Include the owner and the next review date.",
  at: now,
};

/** Agent > Evals for the writer, with one rated answer waiting in From feedback. */
function evalsTab(
  routes: Record<string, (body: unknown, query: URLSearchParams) => unknown>,
  props: {
    canWrite: boolean;
    builderProtected?: boolean;
    onBuilderSession?: (id: string) => void;
  },
) {
  net = stubFetch({
    "GET /api/v1/eval-candidates": () => ({ candidates: [candidate], next: "" }),
    "GET /api/v1/agents/humagen-writer/history": () => ({ revisions: [writer] }),
    "GET /api/v1/agents/humagen-writer/memory": () => ({ notes: [] }),
    "GET /api/v1/agents/humagen-writer/health": () => ({
      status: "needs_review",
      samples: 1,
      passed: 0,
      pass_rate: 0,
      results: [],
    }),
    "GET /api/v1/agents/humagen-writer/changes": () => [],
    ...routes,
  });
  const noop = () => {};
  render(
    <AgentDetail
      revision={writer}
      tab="evals"
      agents={[writer]}
      sources={[]}
      suites={[]}
      rules={[]}
      alerts={[]}
      stats={undefined}
      canWrite={props.canWrite}
      builderProtected={props.builderProtected}
      canEval={false}
      canAlert={false}
      onBack={noop}
      onChanged={noop}
      onRulesChanged={noop}
      onSuitesChanged={noop}
      onOpenRun={noop}
      onBuilderSession={props.onBuilderSession}
    />,
  );
}
const feedback = async () =>
  within(await screen.findByRole("region", { name: defaultCopy.evalCandidates.title }));

test("Draft a Fix sits at the right of From feedback for a person with agents:write, and hides for a protected agent", async () => {
  evalsTab({}, { canWrite: true, onBuilderSession: () => {} });
  const draft = (await feedback()).getByRole("button", { name: "Draft a Fix" });
  assert.equal(
    draft.parentElement?.querySelector("h3")?.textContent,
    defaultCopy.evalCandidates.title,
    "it is in the heading's row",
  );
  cleanup();
  net?.restore();

  // The builder's tools may not change the entry agent, the analyst or the approval agent.
  evalsTab({}, { canWrite: true, builderProtected: true, onBuilderSession: () => {} });
  assert.ok((await feedback()).getByText(candidate.input));
  assert.equal(screen.queryByRole("button", { name: "Draft a Fix" }), null);
  cleanup();
  net?.restore();

  // A person who may not change agents is offered none.
  evalsTab({}, { canWrite: false, onBuilderSession: () => {} });
  assert.ok((await feedback()).getByText(candidate.input));
  assert.equal(screen.queryByRole("button", { name: "Draft a Fix" }), null);
});

test("Draft a Fix posts the person's brief in the agent's existing manage session, and opens it", async () => {
  const posted: unknown[] = [];
  const opened: string[] = [];
  evalsTab(
    {
      "GET /api/v1/sessions": (_body, query) => {
        assert.equal(query.get("agent"), "humagen");
        assert.equal(query.get("mine"), "true");
        return { sessions: [{ id: "s_manage", label: "manage-humagen-writer" }] };
      },
      "POST /api/v1/sessions/s_manage/messages": (body) => {
        posted.push(body);
        return { id: "s_manage" };
      },
    },
    { canWrite: true, onBuilderSession: (id) => opened.push(id) },
  );
  fireEvent.click((await feedback()).getByRole("button", { name: "Draft a Fix" }));
  await waitFor(() => assert.deepEqual(opened, ["s_manage"]));
  const brief = defaultCopy.evalCandidates.brief("humagen-writer");
  // The person's own message: the brief alone, posted as them, to no other agent.
  assert.deepEqual(posted, [{ text: brief }]);
  assert.equal(
    net?.seen.some((r) => r.method === "POST" && r.path === "/api/v1/sessions"),
    false,
    "no second manage session is started",
  );
  // It asks for the four steps, and names the agent without an @, which would hand it the message.
  for (const step of [
    /^1\. Read the feedback with `read_agent_evals`/m,
    /^2\. If the agent has no suite, write cases with explicit checks with `write_eval_suite`/m,
    /^3\. Preview one change with `preview_agent_change`, and show the change card/m,
    /^4\. Apply it only after approval/m,
  ])
    assert.match(brief, step);
  assert.match(brief, /`humagen-writer`/);
  assert.doesNotMatch(brief, /@/);
});

test("Draft a Fix starts the agent's manage session with the brief when there is none", async () => {
  const started: unknown[] = [];
  const opened: string[] = [];
  evalsTab(
    {
      "GET /api/v1/sessions": () => ({ sessions: [], next: "" }),
      "POST /api/v1/sessions": (body) => {
        started.push(body);
        return { id: "s_new" };
      },
    },
    { canWrite: true, onBuilderSession: (id) => opened.push(id) },
  );
  fireEvent.click((await feedback()).getByRole("button", { name: "Draft a Fix" }));
  await waitFor(() => assert.deepEqual(opened, ["s_new"]));
  assert.deepEqual(started, [
    {
      agent: "humagen",
      label: "manage-humagen-writer",
      text: defaultCopy.evalCandidates.brief("humagen-writer"),
    },
  ]);
});

test("a Draft a Fix that cannot be posted says so, and opens nothing", async () => {
  const opened: string[] = [];
  evalsTab(
    {
      "GET /api/v1/sessions": () => ({
        sessions: [{ id: "s_manage", label: "manage-humagen-writer" }],
      }),
      "POST /api/v1/sessions/s_manage/messages": () =>
        new Response(JSON.stringify({ error: "The session is busy." }), { status: 409 }),
    },
    { canWrite: true, onBuilderSession: (id) => opened.push(id) },
  );
  const region = await feedback();
  fireEvent.click(region.getByRole("button", { name: "Draft a Fix" }));
  assert.ok(await region.findByText("The session is busy."));
  assert.deepEqual(opened, []);
  assert.equal(
    (region.getByRole("button", { name: "Draft a Fix" }) as HTMLButtonElement).disabled,
    false,
    "it may be pressed again",
  );
});
