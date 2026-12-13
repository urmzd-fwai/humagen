import assert from "node:assert/strict";
import { afterEach, test } from "node:test";
import { defaultCopy } from "@humagen/components";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { Approvals } from "./Approvals.tsx";
import type { QueuedApproval } from "./api.ts";
import { stubFetch } from "./dom.ts";

// Every DOM file's afterEach runs after every DOM test, so this one leaves
// alone what it did not stub.
let net: ReturnType<typeof stubFetch> | undefined;
afterEach(() => {
  cleanup();
  net?.restore();
  net = undefined;
});

type Question = NonNullable<QueuedApproval["parts"][number]["question"]>;

const waiting = (question: Partial<Question>): QueuedApproval => ({
  id: "m1",
  subject: "boss wants to run wiki__search",
  state: "open",
  source: { run: "run-1", agent: "boss" },
  parts: [
    { id: "p1", question: { run: "run-1", id: "q1", prompt: "Search the wiki?", ...question } },
  ],
});

function open(message: QueuedApproval, viewer: string) {
  net = stubFetch({
    "GET /api/v1/inbox": () => ({ messages: [message], next: null }),
    "POST /api/v1/runs/run-1/questions/q1/answer": () => ({}),
  });
  render(<Approvals agents={["boss"]} state="waiting" viewer={viewer} onFilter={() => {}} />);
}

/** Denies the one approval on screen and returns what was sent. */
async function deny(): Promise<unknown> {
  fireEvent.click(screen.getByRole("button", { name: "Deny" }));
  const posted = () => (net?.seen ?? []).find((s) => s.method === "POST");
  await waitFor(() => assert.ok(posted()));
  return posted()?.body;
}

test("on a run that takes words only from its person, anyone else is offered no note", async () => {
  open(waiting({ steered_for: "ana", steered_for_name: "Ana" }), "ben");
  await screen.findByText("Search the wiki?");
  assert.ok(!screen.queryByLabelText("Note with the answer"));
  assert.ok(screen.getByText(/Only Ana may add a note/));
  assert.deepEqual(await deny(), { action: "deny" });
});

test("the person whose credentials the run uses is named by what they are called, never by subject", async () => {
  open(waiting({ steered_for: "tailscale:pat@example.com", steered_for_name: "pat" }), "ben");
  await screen.findByText(/Only pat may add a note/);
  assert.ok(!screen.queryByText(/example\.com/));
  cleanup();
  net?.restore();
  // A server that sends no name still names nobody by subject.
  open(waiting({ steered_for: "tailscale:pat@example.com" }), "ben");
  await screen.findByText(/Only the person it acts for may add a note/);
  assert.ok(!screen.queryByText(/example\.com/));
});

test("that person, and anyone on any other run, may add one", async () => {
  for (const [message, viewer] of [
    [waiting({ steered_for: "ana" }), "ana"],
    [waiting({}), "ben"],
  ] as const) {
    open(message, viewer);
    const note = await screen.findByLabelText("Note with the answer");
    assert.ok(!screen.queryByText(/may add a note/));
    fireEvent.change(note, { target: { value: "Not today" } });
    assert.deepEqual(await deny(), { action: "deny", note: "Not today" });
    cleanup();
    net?.restore();
    net = undefined;
  }
});

test("a call that acts as the person says so", async () => {
  open(
    waiting({ steered_for: "ana", tool: { name: "issues__search", acts_for_person: true } }),
    "ben",
  );
  await screen.findByText(defaultCopy.actsForPerson);
});

test("the approval agent's view shows with the workspace's own fields, and nothing shows without one", async () => {
  open(
    waiting({
      judgement: {
        decision: "ask",
        reason: "Nobody in the session asked to search the wiki.",
        references: ["Policy: searches need a person"],
        fields: [
          { name: "risk", label: "Risk", value: "high" },
          { name: "conditions", label: "Conditions", value: "only on main" },
          { name: "expires_in", label: "Expires in", value: "3600" },
        ],
      },
    }),
    "ben",
  );
  await screen.findByText("Search the wiki?");
  assert.ok(screen.getByText(/Asked a person: "Nobody in the session asked to search the wiki\."/));
  for (const [label, value] of [
    ["Risk", "high"],
    ["Conditions", "only on main"],
    ["Expires in", "3600"],
  ] as const) {
    const shown = screen.getByText(`${label}:`).parentElement?.textContent;
    assert.equal(shown, `${label}: ${value}`);
  }
  assert.ok(screen.getByText("Based on: Policy: searches need a person"));
  cleanup();
  net?.restore();

  open(waiting({}), "ben");
  await screen.findByText("Search the wiki?");
  assert.ok(!screen.queryByText(/Approval agent/));
  assert.ok(!screen.queryByText(/Risk/));
});

test("the page lists every agent's held calls, and its filters narrow the read to one agent or to the answered", async () => {
  const asked: string[] = [];
  net = stubFetch({
    "GET /api/v1/inbox": (_, q) => {
      asked.push(q.toString());
      return { messages: [waiting({})], next: null };
    },
  });
  const filtered: unknown[] = [];
  const view = render(
    <Approvals
      agents={["boss", "helper"]}
      state="waiting"
      viewer="ben"
      onFilter={(next) => filtered.push(next)}
    />,
  );
  await screen.findByText("Search the wiki?");
  const first = new URLSearchParams(asked[0]);
  assert.equal(first.get("kind"), "approval");
  assert.equal(first.get("state"), "open");
  assert.equal(first.has("agent"), false, "every agent's");
  // Waiting is the row's status, as a pill.
  const row = screen.getByRole("listitem");
  assert.ok(within(row).getByText("Waiting"));
  fireEvent.click(screen.getByRole("button", { name: "Answered" }));
  assert.deepEqual(filtered.at(-1), { agent: undefined, state: "answered" });

  view.rerender(
    <Approvals
      agents={["boss", "helper"]}
      agent="helper"
      state="answered"
      viewer="ben"
      onFilter={(next) => filtered.push(next)}
    />,
  );
  await waitFor(() => assert.equal(asked.length, 2));
  const second = new URLSearchParams(asked[1]);
  assert.equal(second.get("agent"), "helper");
  assert.equal(second.get("state"), "resolved");
});

test("an answered call says how it was settled and by whom, never by subject, and offers no answer", async () => {
  net = stubFetch({
    "GET /api/v1/inbox": () => ({
      messages: [
        {
          ...waiting({}),
          state: "resolved",
          parts: [
            {
              id: "p1",
              actions: [],
              outcome: { action: "approve", by: "tailscale:ana@example.com", by_name: "Ana" },
              question: { run: "run-1", id: "q1", prompt: "Search the wiki?" },
            },
          ],
        },
      ],
      next: null,
    }),
  });
  render(<Approvals agents={["boss"]} state="answered" viewer="ben" onFilter={() => {}} />);
  await screen.findByText("Search the wiki?");
  assert.ok(screen.getByText("Approved"));
  assert.ok(screen.getByText(/By Ana/));
  assert.ok(!screen.queryByText(/example\.com/));
  assert.ok(!screen.queryByRole("button", { name: "Approve" }));
});

test("a reader who may not answer a call is shown it without Approve or Deny", async () => {
  net = stubFetch({
    "GET /api/v1/inbox": () => ({
      messages: [
        {
          ...waiting({}),
          parts: [
            {
              id: "p1",
              actions: [],
              question: { run: "run-1", id: "q1", prompt: "Search the wiki?" },
            },
          ],
        },
      ],
      next: null,
    }),
  });
  render(<Approvals agents={["boss"]} state="waiting" viewer="ben" onFilter={() => {}} />);
  await screen.findByText("Search the wiki?");
  assert.ok(!screen.queryByRole("button", { name: "Approve" }));
  assert.ok(!screen.queryByRole("button", { name: "Deny" }));
});

test("a run held at a limit is answered here with plain words, by someone who may change limits", async () => {
  const held = (actions: string[]): QueuedApproval => ({
    ...waiting({}),
    subject: "boss is held at the spend limit",
    parts: [
      {
        id: "p1",
        actions,
        question: {
          run: "run-1",
          id: "q1",
          prompt: "boss reached the daily spend limit. Allow it more?",
          kind: "budget",
        } as Question,
      },
    ],
  });
  open(held(["approve", "deny"]), "ben");
  await screen.findByText(/reached the daily spend limit/);
  assert.ok(screen.getByRole("button", { name: "Allow More" }));
  fireEvent.click(screen.getByRole("button", { name: "Keep Stopped" }));
  const posted = () => (net?.seen ?? []).find((s) => s.method === "POST");
  await waitFor(() => assert.ok(posted()));
  assert.deepEqual(posted()?.body, { action: "deny" });
  cleanup();
  net?.restore();

  // Without billing:write the server offers no answer, and the row says who answers.
  open(held([]), "ben");
  await screen.findByText(/reached the daily spend limit/);
  assert.ok(!screen.queryByRole("button", { name: "Allow More" }));
  assert.ok(screen.getByText("Only someone who can change limits can answer this."));
});
