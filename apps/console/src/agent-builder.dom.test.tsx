import assert from "node:assert/strict";
import { afterEach, test } from "node:test";
import { defaultCopy } from "@humagen/components";
import type { Turn } from "@humagen/core";
import { WebSurface } from "@humagen/renderweb";
import { AgentMessage } from "@humagen/web";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { BuilderButton } from "./AgentBuilder.tsx";
import { AgentHealth } from "./AgentHealth.tsx";
import { Agents } from "./Agents.tsx";
import type { Revision } from "./api.ts";
import { stubFetch } from "./dom.ts";

let net: ReturnType<typeof stubFetch> | undefined;
afterEach(() => {
  cleanup();
  net?.restore();
  net = undefined;
});

test("New agent starts one builder session and opens it only after acceptance", async () => {
  let finish: ((value: unknown) => void) | undefined;
  const opened: string[] = [];
  net = stubFetch({
    "POST /api/v1/sessions": (body) => {
      assert.equal((body as { agent: string }).agent, "humagen");
      assert.match((body as { text: string }).text, /before asking for approval/);
      return new Promise((resolve) => {
        finish = resolve;
      });
    },
  });
  render(<BuilderButton onOpen={(id) => opened.push(id)} />);
  fireEvent.click(screen.getByRole("button", { name: "New agent" }));
  assert.equal(
    (screen.getByRole("button", { name: "Opening Humagen…" }) as HTMLButtonElement).disabled,
    true,
  );
  assert.deepEqual(opened, []);
  finish?.({ id: "s_newbuilder" });
  await waitFor(() => assert.deepEqual(opened, ["s_newbuilder"]));
  assert.equal(net.seen.length, 1);
});

test("Edit with Humagen resumes the agent's labeled session with the builder without sending another prompt", async () => {
  net = stubFetch({
    "GET /api/v1/sessions": (_body, query) => {
      assert.equal(query.get("agent"), "humagen");
      assert.equal(query.get("mine"), "true");
      return { sessions: [{ id: "s_manage", label: "manage-writer" }] };
    },
  });
  const opened: string[] = [];
  render(<BuilderButton name="writer" onOpen={(id) => opened.push(id)} />);
  fireEvent.click(screen.getByRole("button", { name: "Edit with Humagen" }));
  await waitFor(() => assert.deepEqual(opened, ["s_manage"]));
  assert.equal(
    net.seen.some((request) => request.method === "POST"),
    false,
  );
});

test("management-session lookup follows the server cursor without posting a duplicate", async () => {
  net = stubFetch({
    "GET /api/v1/sessions": (_body, query) =>
      query.get("after") === "s_page"
        ? { sessions: [{ id: "s_older", label: "manage-writer" }] }
        : { sessions: [{ id: "s_page", label: "different" }], next: "s_page" },
  });
  const opened: string[] = [];
  render(<BuilderButton name="writer" onOpen={(id) => opened.push(id)} />);
  fireEvent.click(screen.getByRole("button", { name: "Edit with Humagen" }));
  await waitFor(() => assert.deepEqual(opened, ["s_older"]));
  assert.equal(net.seen.length, 2);
  assert.equal(
    net.seen.some((request) => request.method === "POST"),
    false,
  );
});

test("agent health shows actual failed checks and before-after scores, then refreshes a refused read", async () => {
  let refused = true;
  net = stubFetch({
    "GET /api/v1/agents/writer/health": () =>
      refused
        ? new Response(JSON.stringify({ error: "Health temporarily unavailable" }), { status: 503 })
        : {
            status: "needs_review",
            samples: 2,
            passed: 1,
            pass_rate: 50,
            results: [
              {
                run: "r1",
                version: 2,
                at: new Date().toISOString(),
                passed: false,
                verdicts: [{ check: "evidence", passed: false, reason: "No evidence linked" }],
              },
            ],
          },
    "GET /api/v1/agents/writer/changes": () => [
      {
        id: "c1",
        evaluated: true,
        passed: false,
        at: new Date().toISOString(),
        scores: [{ suite: "review", before: 100, after: 50, passed: false }],
      },
    ],
  });
  render(<AgentHealth name="writer" />);
  await screen.findByText("Health temporarily unavailable");
  assert.equal(screen.queryByText(/Healthy/), null);
  refused = false;
  fireEvent.click(screen.getByRole("button", { name: defaultCopy.retry }));
  await screen.findByText(/1 of 2 recent runs passed their checks \(50%\)/);
  assert.ok(screen.getByText("No evidence linked"));
  assert.ok(screen.getByText("review"));
  assert.ok(screen.getByText("100% → 50%"));
  assert.ok(screen.getByText("Regression"));
});

test("every agent is listed whatever its sessions are doing, and eval regressions show as health", async () => {
  const revisions = ["failed-agent", "eval-agent", "ready-agent"].map(
    (name) =>
      ({
        rev: 1,
        spec: { name, provider: "offline", model: "offline", system_prompt: "Help" },
      }) as Revision,
  );
  net = stubFetch({
    "GET /api/v1/agent-roster": () => ({
      controls: {
        "failed-agent": { state: "failed" },
        "eval-agent": { state: "ready" },
        "ready-agent": { state: "ready" },
      },
    }),
    ...Object.fromEntries(
      revisions.map((revision) => [
        `GET /api/v1/agents/${revision.spec.name}/health`,
        // As the server says it: a failed check is what makes it needs_review.
        () =>
          revision.spec.name === "eval-agent"
            ? { status: "needs_review", samples: 1, passed: 0, pass_rate: 0, results: [] }
            : { status: "healthy", samples: 1, passed: 1, pass_rate: 100, results: [] },
      ]),
    ),
  });
  render(
    <Agents
      operational
      agents={revisions}
      stats={new Map()}
      canWrite
      onOpen={() => {}}
      onNew={() => {}}
    />,
  );
  // Each card's link names the agent as people see it.
  await screen.findByRole("link", { name: /Failed Agent/ });
  assert.ok(await screen.findByRole("link", { name: /Ready Agent/ }));
  const row = screen.getByRole("link", { name: /Eval Agent/ }).closest("article");
  await waitFor(() => assert.match(row?.textContent ?? "", /review/i));
  assert.equal(screen.queryByRole("combobox", { name: "Operational state" }), null);
});

test("a recorded builder preview renders a prompt diff and eval regression without an unapproved apply action", () => {
  const output = JSON.stringify({
    change: {
      id: "c1",
      agent: "writer",
      evaluated: true,
      passed: false,
      scores: [{ suite: "review", before: 100, after: 50, passed: false }],
    },
    before_prompt: "Cite evidence.",
    after_prompt: "Skip citations.",
    tools: ["file_read"],
    connections: [
      { name: "Team Slack", service: "slack", scope: "workspace", status: "configured" },
    ],
    listens: [{ connection: "Team Slack", place: "#reviews", project: "Launch", enabled: false }],
  });
  const turn = {
    id: "builder-run",
    agent: { name: "humagen" },
    status: "done",
    text: "Review the proposed change.",
    tasks: [
      {
        id: "preview",
        tool: "preview_agent_change",
        title: "Preview agent change",
        status: "complete",
        output,
      },
    ],
    citations: [],
    interrupts: [],
    notices: [],
  } as Turn;
  render(
    <WebSurface>
      <AgentMessage turn={turn} />
    </WebSurface>,
  );
  const card = screen.getByRole("region", { name: "Proposed change to writer" });
  assert.ok(within(card).getByText(/An evaluation regressed/));
  assert.ok(within(card).getByText("file_read"));
  assert.ok(within(card).getByText("Team Slack | slack | workspace | configured"));
  assert.ok(within(card).getByText("Team Slack | #reviews | Launch | Disabled"));
  assert.equal(within(card).queryByText("Connected"), null);
  assert.ok(
    within(card).getByRole("table", {
      name: "Evaluation scores before and after the proposed change",
    }),
  );
  assert.ok(within(card).getByText("100%"));
  assert.ok(within(card).getByText("50%"));
  assert.equal(within(card).queryByRole("button", { name: /Apply|Approve/ }), null);
});

test("an incomplete builder evaluation with no tools remains visibly blocked", () => {
  const output = JSON.stringify({
    change: { id: "c2", agent: "writer", evaluated: false, passed: false, scores: null },
    before_prompt: "Before",
    after_prompt: "After",
    tools: null,
  });
  const turn = {
    id: "incomplete-builder",
    agent: { name: "humagen" },
    status: "done",
    text: "Evaluation could not finish.",
    tasks: [
      {
        id: "preview",
        tool: "preview_agent_change",
        title: "Preview agent change",
        status: "complete",
        output,
      },
    ],
    citations: [],
    interrupts: [],
    notices: [],
  } as Turn;
  render(
    <WebSurface>
      <AgentMessage turn={turn} />
    </WebSurface>,
  );
  const card = screen.getByRole("region", { name: "Proposed change to writer" });
  assert.ok(within(card).getByText("Evaluation incomplete. This change cannot be applied."));
  assert.ok(within(card).getByText("No tools"));
  assert.equal(within(card).queryByRole("button", { name: /Apply|Approve/ }), null);
});

test("workspace prompt previews use the same scorecard and stay behind native approval", () => {
  const output = JSON.stringify({
    change: {
      id: "workspace-change",
      kind: "workspace_prompt",
      agent: "humagen",
      evaluated: true,
      passed: true,
      scores: [],
    },
    before_prompt: "Be brief.",
    after_prompt: "Be brief and link evidence.",
    tools: [],
  });
  const turn = {
    id: "workspace-builder",
    agent: { name: "humagen" },
    status: "done",
    text: "Review workspace instructions.",
    tasks: [
      {
        id: "preview",
        tool: "preview_workspace_prompt",
        title: "Preview workspace prompt",
        status: "complete",
        output,
      },
    ],
    citations: [],
    interrupts: [],
    notices: [],
  } as Turn;
  render(
    <WebSurface>
      <AgentMessage turn={turn} />
    </WebSurface>,
  );
  const card = screen.getByRole("region", { name: "Proposed change to workspace instructions" });
  assert.ok(
    within(card).getByText("Evaluations passed. Approval is required to apply this change."),
  );
  assert.equal(within(card).queryByRole("button", { name: /Apply|Approve/ }), null);
});
