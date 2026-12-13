import assert from "node:assert/strict";
import { afterEach, test } from "node:test";
import { defaultCopy } from "@humagen/components";
import type { HomeNotification, HomeUpdate } from "@humagen/core";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { stubFetch } from "./dom.ts";
import { FindHelp } from "./FindHelp.tsx";
import { coordinatorSuggestions, HomeBoxes, HomePage } from "./HomePage.tsx";
import { useMarks } from "./marks.ts";

// The loader runs every DOM file in one process, so this cleans up only after its own tests.
let rendered = false;
afterEach(() => {
  if (!rendered) return;
  cleanup();
  rendered = false;
});

const failed: HomeNotification = {
  kind: "inbox",
  id: "m-5",
  from: "any-run-fails",
  summary: "triage failed",
  at: "2026-10-21T11:00:00Z",
};
const posted: HomeUpdate = {
  id: "m-4",
  project: "Launch",
  projectTitle: "Launch",
  subject: "Launch moves to November 4",
  from: { kind: "person", name: "ana" },
  at: "2026-10-21T10:00:00Z",
  unread: true,
};

test("Home's rows open what they name, and each box's text control goes to the rest in the inbox", () => {
  const did: string[] = [];
  rendered = true;
  render(
    <HomeBoxes
      notifications={{ state: "ready", value: { items: [failed], inbox: { total: 3 } } }}
      updates={{ state: "ready", value: [posted] }}
      onOpen={(n) => did.push(`open ${n.id}`)}
      onInbox={() => did.push("inbox")}
      onUpdate={(u) => did.push(`update ${u.id}`)}
      onUpdates={() => did.push("updates")}
    />,
  );
  fireEvent.click(screen.getByRole("button", { name: /triage failed/ }));
  fireEvent.click(screen.getByRole("button", { name: /Launch moves to November 4/ }));
  fireEvent.click(screen.getByRole("button", { name: "Open Notifications" }));
  fireEvent.click(screen.getByRole("button", { name: "See All" }));
  assert.deepEqual(did, ["open m-5", "update m-4", "inbox", "updates"]);
  // Each box is a region named by its heading.
  assert.ok(screen.getByRole("region", { name: /Needs you/ }));
  assert.ok(screen.getByRole("region", { name: "What's new" }));
});

test("announcement actions use the retained inbox callbacks", () => {
  rendered = true;
  const did: string[] = [];
  render(
    <HomePage
      greeting="Hello"
      canRun
      hasAgents
      banner={{
        id: "m-1",
        source: "Company",
        title: "A retained announcement",
        text: "Saved copy",
        unread: true,
        onRead: () => did.push("read"),
        onHide: () => did.push("hide"),
        onOpen: () => did.push("open"),
      }}
    >
      <form aria-label="Message" />
    </HomePage>,
  );
  const hide = screen.getByRole("button", { name: "Hide for Me" });
  assert.ok(hide.querySelector("svg"));
  fireEvent.click(hide);
  fireEvent.click(screen.getByRole("button", { name: "Open" }));
  assert.deepEqual(did, ["hide", "open"]);
  assert.equal(screen.queryByRole("button", { name: "Mark as Read" }), null);
});

test("a pending announcement action prevents hiding again", () => {
  rendered = true;
  let hidden = false;
  render(
    <HomePage
      greeting="Hello"
      canRun
      hasAgents
      banner={{
        id: "m-1",
        source: "Company",
        title: "A retained announcement",
        text: "Saved copy",
        unread: true,
        busy: true,
        onRead: () => {},
        onHide: () => {
          hidden = true;
        },
      }}
    >
      <form aria-label="Message" />
    </HomePage>,
  );
  const hide = screen.getByRole("button", { name: "Hide for Me" }) as HTMLButtonElement;
  assert.equal(hide.disabled, true);
  fireEvent.click(hide);
  assert.equal(hidden, false);
});

test("agent and project discovery searches without starting work and choosing is explicit", async () => {
  rendered = true;
  const c = defaultCopy.home.findHelp;
  const did: string[] = [];
  const result = {
    project: "Field",
    title: "Field engineering",
    agent: "helper",
    reason: "Matches your description",
  };
  render(
    <FindHelp
      onSearch={async (query) => {
        did.push(`search:${query}`);
        return [result];
      }}
      onChoose={(match) => did.push(`choose:${match.project}:${match.agent}`)}
    />,
  );
  assert.equal(
    document.querySelector("form"),
    null,
    "the picker content must not introduce another form",
  );
  fireEvent.change(screen.getByLabelText(c.label), { target: { value: "renewal" } });
  fireEvent.click(screen.getByRole("button", { name: c.search }));
  await screen.findByText("Field engineering");
  assert.deepEqual(did, ["search:renewal"]);
  fireEvent.click(screen.getByRole("button", { name: c.choose }));
  assert.deepEqual(did, ["search:renewal", "choose:Field:helper"]);
});

test("agent and project discovery exposes a real failed request as a retryable error", async () => {
  rendered = true;
  const c = defaultCopy.home.findHelp;
  render(
    <FindHelp
      onSearch={async () => {
        throw new Error("failed");
      }}
      onChoose={() => {}}
    />,
  );
  fireEvent.change(screen.getByLabelText(c.label), { target: { value: "renewal" } });
  fireEvent.click(screen.getByRole("button", { name: c.search }));
  assert.match((await screen.findByRole("alert")).textContent ?? "", /Try again/);
});

test("a next step on Home is dismissed from its ⋯, and a dismissed one is left out", async () => {
  const runs = [
    {
      id: "r-2",
      thread: "th-a",
      agent: "humagen",
      actor: { user: "ada" },
      origin: "api",
      status: "completed",
      updated_at: "2026-10-21T11:00:00Z",
      outcome: {
        kind: "recommendation",
        summary: "The plan is ready.",
        next_action: "Send it to Ana",
      },
    },
    {
      id: "r-1",
      thread: "th-a",
      agent: "humagen",
      actor: { user: "ada" },
      origin: "api",
      status: "completed",
      updated_at: "2026-10-20T11:00:00Z",
      outcome: { kind: "recommendation", summary: "Older.", next_action: "Draft the plan" },
    },
  ] as unknown as Parameters<typeof coordinatorSuggestions>[0];
  const steps = coordinatorSuggestions(runs, "humagen", "ada");
  assert.deepEqual(
    steps.map((s) => [s.run, s.action]),
    [["r-2", "Send it to Ana"]],
  );
  // Dismissed, the step is left out, and the older reply in its conversation does not return.
  assert.deepEqual(coordinatorSuggestions(runs, "humagen", "ada", ["r-2"]), []);
  const dismissed: string[] = [];
  rendered = true;
  render(
    <HomePage
      greeting="Hello"
      canRun
      hasAgents
      suggestions={steps}
      onSuggestion={() => {}}
      onDismissSuggestion={async (s) => dismissed.push(s.run)}
    >
      <div />
    </HomePage>,
  );
  fireEvent.click(await screen.findByRole("button", { name: defaultCopy.home.stepMore }));
  fireEvent.click(screen.getByRole("menuitem", { name: defaultCopy.home.dismissStep }));
  assert.deepEqual(dismissed, ["r-2"]);
});

test("each step's controls are described by the step, so one step's ⋯ is told from the next", async () => {
  const steps = [
    { thread: "th-a", run: "r-a", summary: "The plan is ready.", action: "Send it to Ana" },
    { thread: "th-b", run: "r-b", summary: "The room is free.", action: "Book the room" },
  ];
  rendered = true;
  render(
    <HomePage
      greeting="Hello"
      canRun
      hasAgents
      suggestions={steps}
      onSuggestion={() => {}}
      onDismissSuggestion={async () => {}}
    >
      <div />
    </HomePage>,
  );
  const c = defaultCopy.home;
  for (const step of steps) {
    assert.ok(
      await screen.findByRole("button", { name: c.stepMore, description: step.action }),
      step.action,
    );
    assert.ok(screen.getByRole("button", { name: c.draftAction, description: step.action }));
  }
});

test("a step the server refuses to dismiss comes back, and Home says it could not be dismissed", async () => {
  rendered = true;
  const net = stubFetch({
    "GET /api/v1/marks": () => ({ archived: [], read: {}, tips: [], steps: [] }),
    "POST /api/v1/marks/steps": () =>
      new Response(JSON.stringify({ error: "no" }), { status: 500 }),
  });
  const step = {
    thread: "th-a",
    run: "r-a",
    summary: "The plan is ready.",
    action: "Send it to Ana",
  };
  function Steps() {
    const { marks, loaded, dismissStep } = useMarks(true);
    if (!loaded) return null;
    return (
      <HomePage
        greeting="Hello"
        canRun
        hasAgents
        suggestions={(marks.steps ?? []).includes(step.run) ? [] : [step]}
        onSuggestion={() => {}}
        onDismissSuggestion={(s) => dismissStep(s.run)}
      >
        <div />
      </HomePage>
    );
  }
  try {
    render(<Steps />);
    fireEvent.click(await screen.findByRole("button", { name: defaultCopy.home.stepMore }));
    fireEvent.click(screen.getByRole("menuitem", { name: defaultCopy.home.dismissStep }));
    assert.ok(await screen.findByText(defaultCopy.home.dismissStepFailed));
    assert.ok(screen.getByRole("button", { name: defaultCopy.home.stepMore }));
  } finally {
    net.restore();
  }
});
