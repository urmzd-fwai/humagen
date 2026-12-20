import assert from "node:assert/strict";
import { afterEach, test } from "node:test";
import { defaultCopy } from "@humagen/components";
import {
  allTools,
  answerOf,
  emptyTurn,
  foldAll,
  type ResponseEvent,
  type ResponseTool,
  type Turn,
} from "@humagen/core";
import { responseStreams } from "@humagen/core/fixtures/responses";
import { WebSurface } from "@humagen/renderweb";
import { AgentMessage, CallThreadContext, InlineCallContext } from "@humagen/web";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import type { Run } from "./adapter.ts";
import galleryEvents from "./agentsTrial.jsonl?raw";
import type { MessageTrace, Thread, TraceNode, TraceQuestion } from "./api.ts";
import { publishesOf } from "./callFiles.ts";
import { turnOfCall } from "./callTurn.ts";
import { stubFetch } from "./dom.ts";
import { type FocusLoader, MessageFocus } from "./MessageFocus.tsx";
import { AnswerRefs, callThreadsOf, inlineCallsOf, SessionReferences } from "./MessageRefs.tsx";
import { AgentCallLane, ResponseActivityPanel } from "./ResponseActivity.tsx";
import {
  type ResponseSource,
  replaySource,
  type TraceLoader,
  traceEvents,
} from "./responseSource.ts";
import { OriginButton, SessionPlace, usePlace } from "./SessionPlace.tsx";
import { placeOf, referenceOf } from "./trace.ts";
import { galleryResponse } from "./transcript.fixtures.ts";

const words = defaultCopy.trace;
let restore: (() => void) | undefined;
afterEach(() => {
  cleanup();
  restore?.();
  restore = undefined;
});

const at = (s: number) => new Date(Date.UTC(2026, 10, 7, 12, 0, s)).toISOString();
const hex = (c: string) => `r${c.repeat(32)}`;
const R1 = hex("1");
const R2 = hex("2");
const R3 = hex("3");
const run = (id: string, extra: Partial<Run> = {}): Run => ({
  id,
  tag_id: id,
  tenant: "acme",
  agent: "lead",
  rev: 1,
  origin: "slack",
  text: "why did the deploy fail",
  root: R1,
  depth: 0,
  thread: "s_root",
  lease: 0,
  granted: 0,
  spent: 12000,
  calls: 1,
  status: "completed",
  answer: "The token expired; ops rotated it.",
  created_at: at(0),
  updated_at: at(14),
  citations: [{ id: "c1", title: "Deploy runbook", url: "https://docs.example/runbook" }],
  ...extra,
});
const root = run(R1);
const ops = run(R2, {
  agent: "ops",
  parent: R1,
  depth: 1,
  spent: 0,
  citations: [],
  text: "Find why the nightly deploy failed",
  answer: "The deploy token expired.",
  created_at: at(2),
  updated_at: at(9),
});
const analyst = run(R3, {
  agent: "analyst",
  parent: R2,
  depth: 2,
  citations: [],
  text: "How long did it run?",
  answer: "41s.",
  created_at: at(3),
  updated_at: at(5),
});
const node = (r: Run, extra: Partial<TraceNode> = {}): TraceNode => ({
  run: r.id,
  agent: r.agent,
  status: r.status as TraceNode["status"],
  started_at: r.created_at,
  ended_at: r.updated_at,
  ms: Date.parse(r.updated_at) - Date.parse(r.created_at),
  answer: r.answer,
  tools: [],
  context: [],
  sources: (r.citations ?? []).map((c) => ({ title: c.title, url: c.url })),
  approvals: [],
  children: [],
  ...extra,
});
const htu = (r: string, n: number) => `htu_${r}_${n}`;
const analystNode = node(analyst);
const opsNode = node(ops, {
  tools: [
    {
      id: htu(R2, 1),
      name: "deploy_logs",
      at: at(4),
      ms: 2000,
      input: { job: "nightly" },
      error: "403",
      withheld: false,
    },
    {
      id: htu(R2, 2),
      name: "retry_deploy",
      at: at(7),
      ms: 1000,
      input: {},
      output: "ok",
      withheld: false,
    },
  ],
  approvals: [
    { id: "q", tool: htu(R2, 2), action: "retry_deploy", decision: "allow", by: "Ana", at: at(8) },
  ],
  children: [analystNode],
});
const rootNode = node(root, {
  cost: 12000,
  model: "anthropic/claude-sonnet",
  context: [
    {
      id: htu(R1, 1),
      at: at(1),
      ms: 300,
      request: "the thread",
      reference: "slack://T1/C1/1.2",
      summary: "Ana: it failed",
      sources: [{ title: "Ana in #deploys", url: "https://acme.slack.com/archives/C1/p12" }],
      truncated: false,
      withheld: false,
    },
  ],
  tools: [
    {
      id: htu(R1, 2),
      name: "call_agent",
      at: at(2),
      ms: 7000,
      // As the platform records a delegation: the brief is its first message.
      input: {
        agent: "ops",
        messages: [
          { role: "user", content: [{ type: "text", text: "Find why the nightly deploy failed" }] },
        ],
      },
      output: "done",
      withheld: false,
    },
  ],
  children: [opsNode],
});
const traceOf = (nodes: TraceNode[], hidden = 0): MessageTrace => ({
  message: "s_root",
  nodes,
  hidden,
  truncated: false,
});
const byRun: Record<string, TraceNode> = { [R1]: rootNode, [R2]: opsNode, [R3]: analystNode };
const loader: TraceLoader = {
  trace: async (id) => {
    assert.match(id, /^s_root:r/, "an answer is read at session:run");
    const n = byRun[id.split(":")[1] ?? ""];
    return traceOf(n ? [n] : []);
  },
};

test("an answer's trace reads as one response: agent calls nested, tools, approvals, answer, cost and model", () => {
  const state = foldAll(traceEvents(traceOf([rootNode])));
  assert.equal(state.status, "done");
  assert.equal(answerOf(state).text, "The token expired; ops rotated it.");
  const call = state.content.find((b) => b.type === "tool" && b.kind === "agent");
  assert.ok(call && call.type === "tool");
  assert.equal(call.agent, "ops");
  assert.equal(call.title, "Find why the nightly deploy failed");
  assert.equal(call.status, "done");
  assert.equal(call.result?.text, "The deploy token expired.");
  const opsTools = call.content.flatMap((b) =>
    b.type === "tool" ? [[b.name, b.status, b.decidedBy]] : [],
  );
  // In the order they started: analyst was called before the logs were read.
  assert.deepEqual(opsTools, [
    ["agent", "done", undefined],
    ["deploy_logs", "error", undefined],
    ["retry_deploy", "done", "Ana"],
  ]);
  assert.equal(
    state.tools[Object.keys(state.tools).find((k) => state.tools[k]?.agent === "analyst") ?? ""]
      ?.depth,
    2,
  );
  // The old delegation tool is the agent call itself, not a second row.
  assert.equal(
    Object.values(state.tools).some((t) => t.name === "call_agent"),
    false,
  );
  assert.equal(state.costUsd, 0.012);
  assert.deepEqual(Object.keys(state.byModel ?? {}), ["anthropic/claude-sonnet"]);
  // Ids are the platform's: the agent call takes its delegation's.
  assert.equal(call.id, htu(R1, 2));
  // A context read is its request and what it drew on.
  const read = state.content.find((b) => b.type === "tool" && b.kind === "context");
  assert.ok(read && read.type === "tool");
  assert.equal(read.input.request, "the thread");
  assert.deepEqual(read.result?.sources, [
    { title: "Ana in #deploys", url: "https://acme.slack.com/archives/C1/p12" },
  ]);
});

test("agents a message mentions read as the entry agent's agent calls, with why as activity", () => {
  // The platform asked each mentioned agent before the entry agent's first
  // model step: two calls to the agent tool on the root, a run beneath each.
  const asked = (n: number, agent: string, output: string) => ({
    id: htu(R1, n),
    name: "agent",
    at: at(1),
    ms: 4000,
    input: { agent, title: "Review the deploy", brief: "Ana mentioned you in the message below." },
    output,
    withheld: false,
  });
  const security = node(
    run("r-security", { agent: "security", parent: R1, depth: 1, answer: "No secrets leaked." }),
  );
  const perf = node(run("r-perf", { agent: "perf", parent: R1, depth: 1, answer: "p95 is flat." }));
  const mentioned = node(root, {
    answer: "## @security\n\nNo secrets leaked.\n\n## @perf\n\np95 is flat.\n\nBoth are clear.",
    pick: {
      decision: "delegate",
      agents: ["security", "perf"],
      reason: "@security, @perf were mentioned, so each was asked first.",
      matched: [],
    },
    tools: [asked(1, "security", "No secrets leaked."), asked(2, "perf", "p95 is flat.")],
    children: [security, perf],
  });
  const state = foldAll(traceEvents(traceOf([mentioned])));
  const calls = state.content.flatMap((b) => (b.type === "tool" && b.kind === "agent" ? [b] : []));
  assert.deepEqual(
    calls.map((c) => [c.id, c.agent, c.title, c.status, c.result?.text]),
    [
      [htu(R1, 1), "security", "Review the deploy", "done", "No secrets leaked."],
      [htu(R1, 2), "perf", "Review the deploy", "done", "p95 is flat."],
    ],
  );
  // Why they were asked is activity, ahead of the calls.
  const why = state.content.find((b) => b.type === "thinking");
  assert.ok(why && why.type === "thinking");
  assert.match(why.text, /were mentioned/);
  // One answer: each result under its heading, then what the entry agent adds.
  assert.match(answerOf(state).text, /^## @security\n\nNo secrets leaked\./);
  assert.match(answerOf(state).text, /Both are clear\.$/);
});

test("what the reader may not see stays private: withheld calls and hidden runs", () => {
  const withheld = node(root, {
    tools: [{ id: htu(R1, 1), name: "read_secret", at: at(1), ms: 5, withheld: true }],
  });
  const state = foldAll(traceEvents(traceOf([withheld], 2)));
  const tool = state.tools[htu(R1, 1)];
  assert.equal(tool?.hidden, true);
  assert.equal(state.content.filter((b) => b.type === "hidden").length, 2);
});

test("under an answer: its chips, and nothing that opens its activity a second time", async () => {
  render(<AnswerRefs run={root} eager loader={loader} />);
  const refs = await screen.findByTestId("answer-refs");
  await within(refs).findByText("Deploy runbook");
  assert.deepEqual(
    [...refs.querySelectorAll("[data-chip]")].map((c) => c.textContent),
    // What get_context pulled, then what the answer cites.
    ["Ana in #deploys", "Deploy runbook"],
  );
  assert.equal(within(refs).queryByText(/\$0\.01/), null, "no cost inline");
  // The answer shows each step and each called agent where it happened.
  assert.equal(within(refs).queryByRole("button"), null);
});

test("two agents in parallel are two lanes; the root's own answer stays beside the panel", async () => {
  render(
    <ResponseActivityPanel
      source={replaySource("p", responseStreams.parallelAgents)}
      onClose={() => {}}
    />,
  );
  const lanes = await screen.findAllByTestId("activity-lane");
  assert.deepEqual(
    lanes.map((l) => l.getAttribute("data-agent")),
    ["humagen", "security-reviewer", "perf-reviewer"],
  );
  // The panel is titled Activity; how it worked stays under the message, so the panel says cost and models only.
  assert.equal(screen.getByTestId("activity-summary").textContent, "$0.02 · claude-sonnet-5-5");
  assert.equal(screen.queryByText(/^## security-reviewer/), null, "the answer is not repeated");
  // Parts that went well are closed; nothing waits or failed here.
  for (const part of screen.getAllByTestId("activity-part"))
    assert.equal(part.querySelector("details")?.open, false);
});

test("a question two agents deep opens where it waits and is answered there", async () => {
  const net = stubFetch({ "POST /api/v1/messages/msg_nested/answer": () => ({}) });
  restore = net.restore;
  render(
    <ResponseActivityPanel
      source={replaySource("n", responseStreams.nestedApproval)}
      messageId="msg_nested"
      onClose={() => {}}
    />,
  );
  const deploy = (await screen.findAllByTestId("activity-part")).find(
    (p) => p.getAttribute("data-tool") === "htu_r_deployer_1",
  );
  assert.ok(deploy);
  assert.equal(deploy.querySelector("details")?.open, true, "awaiting opens by default");
  const failed = screen
    .getAllByTestId("activity-part")
    .find((p) => p.getAttribute("data-status") === "error");
  assert.equal(failed?.querySelector("details")?.open, true, "a failure opens by default");
  // Its error shows; its input stays closed until the reader opens it.
  assert.match(failed?.textContent ?? "", /403: the deploy token expired/);
  const input = [...(failed?.querySelectorAll("details details") ?? [])][0] as HTMLDetailsElement;
  assert.equal(input?.open, false);
  // A lane whose work waits on a person says so in its header, once, without the narration line.
  const deployer = screen
    .getAllByTestId("activity-lane")
    .find((l) => l.getAttribute("data-agent") === "deployer");
  assert.match(deployer?.querySelector("summary")?.textContent ?? "", /Waiting for approval/);
  assert.equal(deployer?.querySelector("details")?.open, true, "a lane that waits is open");
  assert.equal(
    !!within(deployer as HTMLElement).queryByText("Waiting for approval to rotate the token"),
    false,
  );
  fireEvent.click(within(deploy).getByRole("button", { name: "Approve" }));
  await waitFor(() =>
    assert.deepEqual(net.seen.find((r) => r.method === "POST")?.body, {
      tool_use_id: "htu_r_deployer_1",
      answer: { action: "approve" },
    }),
  );
});

test("an approval waiting two levels down is answered by its call, on the message", async () => {
  const waitingOps = {
    ...opsNode,
    status: "parked" as const,
    ended_at: undefined,
    answer: undefined,
    tools: opsNode.tools.map((t) =>
      t.name === "retry_deploy" ? { ...t, ms: undefined, output: undefined } : t,
    ),
    approvals: [{ id: "q", tool: htu(R2, 2), action: "retry_deploy", decision: "ask" as const }],
  };
  const waitingRoot = {
    ...rootNode,
    status: "running" as const,
    ended_at: undefined,
    answer: undefined,
    children: [waitingOps],
  };
  const net = stubFetch({ "POST /api/v1/messages/s_root/answer": () => ({}) });
  restore = net.restore;
  render(
    <ResponseActivityPanel
      source={replaySource("w", traceEvents(traceOf([waitingRoot])))}
      onClose={() => {}}
    />,
  );
  const retry = (await screen.findAllByTestId("activity-part")).find(
    (p) => p.getAttribute("data-status") === "awaiting_approval",
  );
  assert.ok(retry, "the retry waits on a person");
  // Waiting two levels down shows on the agent call above it, so it is never hidden.
  const opsCall = foldAll(traceEvents(traceOf([waitingRoot]))).tools[htu(R1, 2)];
  assert.equal(opsCall?.attention?.status, "awaiting_approval");
  fireEvent.click(within(retry).getByRole("button", { name: "Approve" }));
  await waitFor(() => {
    const post = net.seen.find((r) => r.method === "POST");
    assert.equal(post?.path, "/api/v1/messages/s_root/answer");
    assert.deepEqual(post?.body, { tool_use_id: htu(R2, 2), answer: { action: "approve" } });
  });
});

// A run waiting on a person's answer to ask_person, at its third call.
const asking = (question: Partial<TraceQuestion>) =>
  traceOf([
    node(root, {
      status: "parked",
      ended_at: undefined,
      answer: undefined,
      tools: [
        {
          id: htu(R1, 3),
          name: "ask_person",
          at: at(3),
          input: { question: "?" },
          withheld: false,
        },
      ],
      questions: [
        {
          id: "q9",
          tool: htu(R1, 3),
          kind: "choice",
          prompt: "Which region?",
          options: ["us-east", "eu-west"],
          status: "asked",
          ...question,
        },
      ],
    }),
  ]);

test("a question asked in Activity sends only the option explicitly submitted", async () => {
  const net = stubFetch({ "POST /api/v1/messages/s_root/answer": () => ({}) });
  restore = net.restore;
  render(
    <ResponseActivityPanel
      source={replaySource("c", traceEvents(asking({})))}
      onClose={() => {}}
    />,
  );
  const part = (await screen.findAllByTestId("activity-part")).find(
    (p) => p.getAttribute("data-tool") === htu(R1, 3),
  );
  assert.equal(part?.getAttribute("data-status"), "awaiting_input");
  const ask = within(part as HTMLElement).getByRole("region", { name: "Which region?" });
  const submit = within(ask).getByRole<HTMLButtonElement>("button", {
    name: defaultCopy.conversation.answerChoice,
  });
  assert.ok(submit.disabled);
  fireEvent.click(within(ask).getByRole("radio", { name: "eu-west" }));
  assert.equal(
    net.seen.some((r) => r.method === "POST"),
    false,
  );
  assert.equal(submit.disabled, false);
  fireEvent.click(submit);
  await waitFor(() =>
    assert.deepEqual(net.seen.find((r) => r.method === "POST")?.body, {
      tool_use_id: htu(R1, 3),
      answer: { action: "choose", choice: "eu-west" },
    }),
  );
  assert.ok(await within(ask).findByText(words.answerSent));
  assert.equal(within(ask).queryByRole("radio", { name: "eu-west" }), null, "answered once");
});

test("a Yes or No question in Activity sends the clicked answer immediately", async () => {
  const net = stubFetch({ "POST /api/v1/messages/s_root/answer": () => ({}) });
  restore = net.restore;
  render(
    <ResponseActivityPanel
      source={replaySource(
        "binary",
        traceEvents(asking({ prompt: "Ship today?", options: ["Yes", "No"] })),
      )}
      onClose={() => {}}
    />,
  );
  const ask = await screen.findByRole("region", { name: "Ship today?" });
  assert.deepEqual(
    within(ask)
      .getAllByRole("button")
      .map((button) => button.textContent),
    ["Yes", "No"],
  );
  fireEvent.click(within(ask).getByRole("button", { name: "No" }));
  assert.ok(await within(ask).findByText(words.answerSent));
  assert.deepEqual(
    net.seen.filter((r) => r.method === "POST").map((r) => r.body),
    [{ tool_use_id: htu(R1, 3), answer: { action: "choose", choice: "No" } }],
  );
});

test("a question that takes words is answered with a reply", async () => {
  const net = stubFetch({ "POST /api/v1/messages/s_root/answer": () => ({}) });
  restore = net.restore;
  render(
    <ResponseActivityPanel
      source={replaySource(
        "r",
        traceEvents(asking({ kind: "reply", options: [], prompt: "Why?" })),
      )}
      onClose={() => {}}
    />,
  );
  const ask = await screen.findByRole("region", { name: "Why?" });
  const send = within(ask).getByRole("button", { name: words.send }) as HTMLButtonElement;
  assert.equal(send.disabled, true, "nothing to send yet");
  fireEvent.change(within(ask).getByLabelText(words.yourReply), {
    target: { value: "  The token expired.  " },
  });
  fireEvent.click(send);
  await waitFor(() =>
    assert.deepEqual(net.seen.find((r) => r.method === "POST")?.body, {
      tool_use_id: htu(R1, 3),
      answer: { action: "reply", text: "The token expired." },
    }),
  );
});

test("an answered question shows who answered on its call, with nothing to press", () => {
  const answered = asking({ status: "answered", answer: "eu-west", by: "Ana" });
  const n = answered.nodes[0] as TraceNode;
  n.tools = n.tools.map((t) => ({ ...t, ms: 4000, output: "eu-west" }));
  const state = foldAll(traceEvents(answered));
  const tool = state.tools[htu(R1, 3)];
  assert.equal(tool?.status, "done");
  assert.equal(tool?.decidedBy, "Ana");
  assert.equal(tool?.question, undefined);
});

test("an approval that gates no call shows that it waits, without buttons it could not send", () => {
  const waiting = node(root, {
    status: "parked",
    ended_at: undefined,
    answer: undefined,
    approvals: [{ id: "q2", action: "Spend over the limit?", decision: "ask" }],
  });
  render(
    <ResponseActivityPanel
      source={replaySource("g", traceEvents(traceOf([waiting])))}
      onClose={() => {}}
    />,
  );
  const part = screen
    .getAllByTestId("activity-part")
    .find((p) => p.getAttribute("data-status") === "awaiting_approval");
  assert.ok(part);
  assert.equal(within(part).queryByRole("button", { name: "Approve" }), null);
});

test("a delegation someone approved keeps who decided on its agent call, once", () => {
  const approved = node(root, {
    tools: rootNode.tools,
    approvals: [{ id: "q3", tool: htu(R1, 2), action: "call_agent", decision: "allow", by: "Ana" }],
    children: [opsNode],
  });
  const state = foldAll(traceEvents(traceOf([approved])));
  const calls = allTools(state).filter((t) => t.id === htu(R1, 2));
  assert.equal(calls.length, 1, "no second row under the same id");
  assert.equal(calls[0]?.kind, "agent");
  assert.equal(calls[0]?.decidedBy, "Ana");
});

test("a stopped response says how it ended once, in plain words", async () => {
  const { outcomeOf } = await import("./ResponseActivity.tsx");
  const state = foldAll(responseStreams.stopped);
  assert.equal(outcomeOf(state), words.stoppedAfter("3.0s", 1, 1));
  render(
    <ResponseActivityPanel
      source={replaySource("s", responseStreams.stopped)}
      onClose={() => {}}
    />,
  );
  await screen.findAllByTestId("activity-lane");
  assert.equal(!!screen.queryByText("stopped"), false, "no raw stop reason");
});

test("a live stream says when a call starts waiting, politely, and a replay says nothing", async () => {
  let push: ((e: (typeof responseStreams.nestedApproval)[number]) => void) | undefined;
  const live: ResponseSource = {
    key: "live",
    live: true,
    open: (onEvent) => {
      push = onEvent;
      return () => {};
    },
  };
  render(<ResponseActivityPanel source={live} onClose={() => {}} />);
  const politely = () =>
    screen.getByTestId("response-activity").querySelector('[aria-live="polite"]') as HTMLElement;
  const region = politely();
  assert.equal(region.getAttribute("aria-live"), "polite");
  for (const e of responseStreams.nestedApproval) push?.(e);
  await waitFor(() =>
    assert.match(region.textContent ?? "", /Rotate the deploy token is waiting for you/),
  );
  cleanup();
  render(
    <ResponseActivityPanel
      source={replaySource("r", responseStreams.stopped)}
      onClose={() => {}}
    />,
  );
  await screen.findAllByTestId("activity-lane");
  assert.equal(politely().textContent, "");
});

test("Details collects each answer's references, with how it worked, its cost and model, origin first", async () => {
  render(
    <SessionReferences
      runs={[root, ops]}
      origin={referenceOf("slack://T1/C1/1.2")}
      loader={loader}
    />,
  );
  const rows = await screen.findAllByTestId("reference-row");
  assert.equal(rows.length, 1, "only answers people see, not the runs they called");
  await waitFor(() => assert.match(rows[0]?.textContent ?? "", /claude-sonnet/));
  assert.match(
    rows[0]?.textContent ?? "",
    /Worked 14s · 2 agents · 3 tools · \$0\.01 · claude-sonnet/,
  );
  assert.match(rows[0]?.textContent ?? "", new RegExp(words.delegatedTo("Ops, Analyst")));
  const first = rows[0]?.querySelector("[data-chip]");
  assert.equal(first?.getAttribute("data-chip"), "origin");
});

test("the header points back to where the session started, and says nothing for the web", () => {
  const slack = placeOf(
    { surface: { client: "acme", channel: "C1", ts: "1.2" }, visibility: "shared" },
    "T1",
  );
  render(
    <>
      <OriginButton place={slack} />
      <SessionPlace place={slack} sender="Ana" />
    </>,
  );
  assert.equal(
    screen.getByRole("link", { name: words.place.openIn("Slack") }).getAttribute("href"),
    "https://app.slack.com/client/T1/C1/thread/C1-1.2",
  );
  assert.match(
    screen.getByTestId("session-place").textContent ?? "",
    /Slack thread.*Slack channel.*from Ana/,
  );
  // Said once, with no Item link: the place's own page is reached from its icon.
  assert.equal(screen.getAllByRole("link").length, 1);
  cleanup();
  const web = placeOf({ visibility: "private" });
  render(
    <>
      <OriginButton place={web} />
      <SessionPlace place={web} sender="Ana" />
    </>,
  );
  assert.equal(screen.queryByTestId("origin-button"), null);
  assert.equal(screen.queryByTestId("session-place"), null);
});

test("the header names the audience the place reported: which kind of Slack channel", async () => {
  const net = stubFetch({
    "GET /api/v1/clients": () => ({ clients: [], caps: { max: 1, max_per_surface: 1 } }),
    "GET /api/v1/messages/s_private": () => ({
      id: "s_private",
      session: "s_private",
      role: "user",
      audience: { kind: "private" },
    }),
  });
  restore = net.restore;
  const thread = {
    id: "s_private",
    surface: { client: "acme", channel: "C9", ts: "3.4" },
    visibility: "private" as const,
  };
  function Header() {
    const place = usePlace(thread);
    return place ? <SessionPlace place={place} sender="Ana" /> : null;
  }
  render(<Header />);
  await waitFor(() =>
    assert.match(screen.getByTestId("session-place").textContent ?? "", /Private channel/),
  );
  assert.ok(net.seen.some((r) => r.path === "/api/v1/messages/s_private?depth=0"));
});

test("a nested message opens at its own address under a breadcrumb, with its own activity", async () => {
  const thread = {
    id: "s_root",
    title: "Nightly deploy",
    project: "",
    channel: "general",
    visibility: "shared",
    participants: [],
    version: 1,
    created_by: "ana",
    created_at: at(0),
    updated_at: at(0),
    surface: { client: "acme", channel: "C1", ts: "1.2" },
  } as Thread;
  const focus: FocusLoader = {
    ...loader,
    tree: async () => [root, ops, analyst],
    thread: async () => thread,
  };
  const net = stubFetch({
    "GET /api/v1/clients": () => ({ clients: [], caps: { max: 1, max_per_surface: 1 } }),
  });
  restore = net.restore;
  const went: unknown[] = [];
  render(<MessageFocus id={R2} go={(r) => went.push(r)} loader={focus} />);
  assert.ok(await screen.findByText("The deploy token expired."));
  const crumbs = screen.getByRole("navigation", { name: words.breadcrumb });
  assert.deepEqual(
    within(crumbs)
      .getAllByRole("link")
      .map((a) => [a.textContent, a.getAttribute("href")]),
    [
      ["Nightly deploy", "/messages/s_root"],
      ["lead", `/messages/${R1}`],
    ],
  );
  fireEvent.click(within(crumbs).getByRole("link", { name: "Nightly deploy" }));
  assert.deepEqual(went, [{ page: "conversation", id: "s_root" }]);
  assert.deepEqual(
    screen.getAllByTestId("activity-lane").map((l) => l.getAttribute("data-agent")),
    ["ops", "analyst"],
  );
  await waitFor(() => assert.ok(screen.getByRole("link", { name: words.place.openIn("Slack") })));
});

test("the session menu is a compact list: plain rows, Delete last after a rule", async () => {
  const { SessionActions } = await import("./SessionActions.tsx");
  const net = stubFetch({ "GET /api/v1/marks": () => ({ archived: [], read: {}, tips: [] }) });
  restore = net.restore;
  render(
    <SessionActions
      thread={{
        id: "s_x",
        title: "x",
        version: 1,
        visibility: "private",
        project: "",
        channel: "general",
        participants: [],
        created_by: "ada",
        created_at: "",
        updated_at: "",
      }}
      canManage
      onChanged={() => {}}
      onUpdated={() => {}}
    />,
  );
  fireEvent.click(screen.getByRole("button", { name: "Session actions" }));
  const menu = await screen.findByRole("menu", { name: "Session actions" });
  const kids = [...menu.children].map((el) => (el.tagName === "HR" ? "—" : el.textContent));
  assert.deepEqual(kids, ["Rename", "Archive", "—", "Delete"]);
  for (const item of within(menu).getAllByRole("menuitem"))
    assert.doesNotMatch(item.className, /\bborder\b/, `${item.textContent} has no border`);
  assert.match(within(menu).getByRole("menuitem", { name: "Delete" }).className, /text-aui-bad/);
});

test("a called agent is one closed item once done, and the tree opens on a step down to it with the trail", async () => {
  const state = foldAll(responseStreams.parallelAgents);
  const step = allTools(state).find((t) => t.kind !== "agent" && t.depth > 1 && !t.hidden);
  assert.ok(step, "the fixture has a tool a called agent ran");
  const first = render(
    <ResponseActivityPanel
      source={replaySource("closed", responseStreams.parallelAgents)}
      onClose={() => {}}
    />,
  );
  const lanes = (await screen.findAllByTestId("activity-lane")).filter((l) =>
    l.querySelector(":scope > details"),
  );
  assert.ok(lanes.length > 0);
  for (const lane of lanes) {
    if (lane.querySelector(`[data-tool="${step.id}"]`)) continue;
    const done = !/Working|Waiting|Failed/.test(lane.querySelector("summary")?.textContent ?? "");
    if (done) assert.equal(lane.querySelector("details")?.open, false, "a finished call is closed");
  }
  assert.equal(screen.queryByTestId("activity-trail"), null, "no trail with nothing focused");
  first.unmount();

  render(
    <ResponseActivityPanel
      source={replaySource("focused", responseStreams.parallelAgents)}
      step={step.id}
      onClose={() => {}}
    />,
  );
  const part = (await screen.findAllByTestId("activity-part")).find(
    (p) => p.getAttribute("data-tool") === step.id,
  );
  assert.ok(part);
  assert.equal(part.querySelector("details")?.open, true, "the step asked for is open");
  const holder = part.closest('[data-testid="activity-lane"]');
  assert.equal(holder?.querySelector("details")?.open, true, "and so is the agent that ran it");
  const trail = screen.getByTestId("activity-trail");
  assert.match(
    trail.textContent ?? "",
    new RegExp(holder?.getAttribute("data-agent") ?? "missing"),
  );
});

test("a called agent is a message of its own in the answer: full size, with its stream and its own actions", async () => {
  const state = foldAll(responseStreams.parallelAgents);
  const call = allTools(state).find((t) => t.kind === "agent" && t.runId);
  assert.ok(call);
  const net = stubFetch({
    [`GET /api/v1/runs/${call.runId}/feedback`]: () => ({ feedback: [] }),
  });
  try {
    // The turn's step for that call: its id, and the run it started.
    const task = { id: call.id, subagent: { runId: call.runId } } as Parameters<
      ReturnType<typeof callThreadsOf>
    >[0];
    const { container } = render(<WebSurface>{callThreadsOf(state)(task)}</WebSurface>);
    const lane = within(container).getAllByTestId("activity-lane")[0];
    assert.ok(lane);
    // A message, not a line to open: nothing is folded, and nothing leads away.
    assert.equal(lane.querySelector("details"), null);
    assert.equal(lane.querySelector("summary"), null);
    assert.equal(lane.querySelector("a[title]"), null);
    const name = call.agent ?? call.name;
    const message = within(lane).getByRole("article", { name: `${name} message` });
    // Its header names the agent, as any participant's does. What it was asked is its
    // caller's words above it, and how long the call took is in Details.
    const header = message.querySelector("header");
    assert.ok(header);
    assert.ok((header.textContent ?? "").includes(name));
    if (call.title) assert.ok(!(header.textContent ?? "").includes(call.title));
    assert.equal(header.querySelector(".tabular-nums"), null);
    // It is not set in: one more participant, as wide as its caller.
    assert.ok(!/border-l|pl-3/.test(lane.className));
    // Its words are drawn as an answer's are.
    const turn = turnOfCall(call);
    if (turn.text) assert.ok((message.textContent ?? "").includes(turn.text.slice(0, 24)));
    // Its own actions: its work is copied and rated apart from the answer that called it.
    const actions = within(message).getByRole("toolbar");
    assert.ok(within(actions).getByRole("button", { name: defaultCopy.helpful }));
    assert.ok(within(actions).getByRole("button", { name: defaultCopy.notHelpful }));
    assert.equal(within(actions).queryByRole("button", { name: "Regenerate" }), null);
    await waitFor(() =>
      assert.ok(net.seen.some((s) => s.path === `/api/v1/runs/${call.runId}/feedback`)),
    );
    cleanup();
    // In Details the same call is a lane that folds, lists its blocks and links to its agent's message.
    const detail = render(<AgentCallLane tool={call} />);
    assert.ok(detail.container.querySelector(`a[title="${words.focus(name)}"]`));
    assert.ok(detail.container.querySelector("summary svg"));
    assert.equal(detail.container.querySelector("article"), null);
  } finally {
    net.restore();
  }
});

test("a called agent that has said and done nothing yet is found by its run, so its message is drawn from its first moment", () => {
  // The writer has started: no step, no word, no answer.
  const writing = node(
    run(R2, { agent: "writer", parent: R1, depth: 1, status: "running", answer: "" }),
  );
  const asking = node(run(R1, { status: "running", answer: "" }), { children: [writing] });
  const state = foldAll(traceEvents(traceOf([asking])));
  const call = allTools(state).find((t) => t.kind === "agent");
  assert.equal(call?.runId, R2);
  assert.equal(call?.content.length, 0);
  // The turn's step for that call names its run, which is all the two share.
  const task = { id: "toolu_1", subagent: { runId: R2 } } as Parameters<
    ReturnType<typeof callThreadsOf>
  >[0];
  assert.ok(callThreadsOf(state)(task));
});

test("an agent handed work goes on in its own thread after the answer that handed it ended", async () => {
  // The lead handed a look around to scout without waiting, then its own run
  // ended: done, failed or stopped. Scout's run is its own, and its record
  // has a file list under way, so its thread in the answer draws that step
  // running, with its mark and its Stop, whatever became of its caller.
  const S = hex("5");
  // As the live stream says it: the call is handed off, so its thread is in the answer.
  const live = [
    {
      type: "message_start",
      t_ms: 0,
      message: {
        id: "msg_lead",
        role: "assistant",
        content: [],
        humagen: { root_run: R1, agent: "lead" },
      },
    },
    {
      type: "content_block_start",
      t_ms: 10,
      index: 0,
      content_block: {
        type: "server_tool_use",
        id: htu(R1, 1),
        name: "agent",
        kind: "agent",
        title: "Look around",
        input: { agent: "scout", title: "Look around", background: true },
      },
    },
    { type: "content_block_stop", index: 0 },
    {
      type: "humagen.tool_status",
      t_ms: 13,
      tool_use_id: htu(R1, 1),
      path: [htu(R1, 1)],
      status: "running",
      elapsed_ms: 0,
      agent_run_id: S,
    },
    {
      type: "humagen.nested",
      t_ms: 200,
      parent_tool_use_id: htu(R1, 1),
      agent_run_id: S,
      depth: 1,
      event: {
        type: "content_block_start",
        index: 0,
        content_block: {
          type: "server_tool_use",
          id: htu(S, 1),
          name: "list_files",
          kind: "tool",
          title: "File list",
          input: { path: "." },
        },
      },
    },
    {
      type: "humagen.tool_status",
      t_ms: 201,
      tool_use_id: htu(R1, 1),
      path: [htu(R1, 1), htu(S, 1)],
      status: "running",
      elapsed_ms: 0,
    },
    {
      type: "content_block_start",
      t_ms: 300,
      index: 1,
      content_block: { type: "text", text: "I asked scout to look around." },
    },
    { type: "content_block_stop", t_ms: 301, index: 1 },
    { type: "message_stop", t_ms: 311 },
  ] as unknown as ResponseEvent[];
  // As its record reads once read again: the call is one line that opens its thread.
  const scout = node(
    run(S, {
      agent: "scout",
      parent: R1,
      depth: 1,
      status: "running",
      answer: "",
      citations: [],
      text: "Look around the repository",
      created_at: at(2),
      updated_at: at(3),
    }),
    {
      ended_at: undefined,
      tools: [
        { id: htu(S, 1), name: "list_files", at: at(3), input: { path: "." }, withheld: false },
      ],
    },
  );
  const recorded = (status: TraceNode["status"]) =>
    traceEvents(
      traceOf([
        node(run(R1, { status, answer: "I asked scout to look around." }), {
          tools: [
            {
              id: htu(R1, 1),
              name: "agent",
              at: at(2),
              ms: 40,
              input: { agent: "scout", title: "Look around", background: true },
              output: "Background work",
              withheld: false,
            },
          ],
          children: [scout],
        }),
      ]),
    );
  const stops = {
    of: ({ task }: { task?: { status: string } }) =>
      task?.status === "in_progress" ? { what: "a step", onStop: () => {} } : null,
    words: {
      stop: "Stop",
      stopping: "Stopping",
      stopped: "Stopped",
      stopLabel: (what: string) => `Stop ${what}`,
      stoppingLabel: (what: string) => `Stopping ${what}`,
      stoppedLabel: (what: string) => `Stopped ${what}`,
    },
  };
  const net = stubFetch({ [`GET /api/v1/runs/${S}/feedback`]: () => ({ feedback: [] }) });
  try {
    for (const [status, turnStatus] of [
      ["completed", "done"],
      ["failed", "failed"],
      ["stopped", "stopped"],
    ] as const) {
      for (const [source, events] of [
        ["live", live],
        ["read again", recorded(status)],
      ] as const) {
        const said = `${turnStatus}, ${source}`;
        const state = foldAll(events);
        const turn: Turn = {
          ...emptyTurn(R1, { name: "lead" }),
          status: turnStatus,
          text: "I asked scout to look around.",
          tasks: [
            {
              id: htu(R1, 1),
              title: "scout",
              tool: "agent",
              status: "complete",
              input: JSON.stringify({ agent: "scout", background: true }),
              subagent: { name: "scout", runId: S, summary: "Background work. Open Activity." },
              at: 0,
            },
          ],
        };
        render(
          <WebSurface>
            <CallThreadContext.Provider value={callThreadsOf(state)}>
              <InlineCallContext.Provider value={inlineCallsOf(state)}>
                <AgentMessage turn={turn} disclaimer={false} itemStops={stops} />
              </InlineCallContext.Provider>
            </CallThreadContext.Provider>
          </WebSurface>,
        );
        const line = document.querySelector<HTMLElement>(`[data-call-detail="${htu(R1, 1)}"]`);
        if (line) fireEvent.click(line);
        const lane = (await waitFor(() => {
          const found = document.querySelector('[data-testid="activity-lane"][data-agent="scout"]');
          assert.ok(found, `${said}: scout's thread`);
          return found;
        })) as HTMLElement;
        const step = within(lane).getByTestId("step-group");
        assert.match(step.textContent ?? "", /Running/, said);
        assert.equal(step.querySelectorAll('[data-testid="working-mark"]').length, 1, said);
        assert.equal(
          [...step.querySelectorAll("button")].filter((b) =>
            /^Stop/.test(b.getAttribute("aria-label") ?? ""),
          ).length,
          1,
          said,
        );
        assert.doesNotMatch(lane.textContent ?? "", /no result/i, said);
        cleanup();
      }
    }
  } finally {
    net.restore();
  }
});

test("an agent a called agent handed work to keeps its own status in that agent's thread after it ended", async () => {
  // The lead waited on ops; ops handed a sweep to analyst without waiting and
  // then ended (done, failed or stopped). Analyst's run still works, so its
  // call in ops' thread says so, with its Stop, never "no result": live, where
  // the call's input says it, and read again, from its record.
  const sweep = { agent: "analyst", title: "Sweep", brief: "Sweep the logs", background: true };
  const ended = (status: TraceNode["status"]) => (status === "completed" ? "done" : status);
  const live = (status: TraceNode["status"]) =>
    [
      {
        type: "message_start",
        t_ms: 0,
        message: {
          id: "msg_lead",
          role: "assistant",
          content: [],
          humagen: { root_run: R1, agent: "lead" },
        },
      },
      {
        type: "content_block_start",
        t_ms: 10,
        index: 0,
        content_block: {
          type: "server_tool_use",
          id: htu(R1, 1),
          name: "agent",
          kind: "agent",
          title: "Check",
          input: { agent: "ops", title: "Check" },
        },
      },
      { type: "content_block_stop", index: 0 },
      {
        type: "humagen.tool_status",
        t_ms: 12,
        tool_use_id: htu(R1, 1),
        path: [htu(R1, 1)],
        status: "running",
        elapsed_ms: 0,
        agent_run_id: R2,
      },
      {
        type: "humagen.nested",
        t_ms: 100,
        parent_tool_use_id: htu(R1, 1),
        agent_run_id: R2,
        depth: 1,
        event: {
          type: "content_block_start",
          index: 0,
          content_block: {
            type: "server_tool_use",
            id: htu(R2, 1),
            name: "agent",
            kind: "agent",
            title: "Sweep",
            input: sweep,
          },
        },
      },
      {
        type: "humagen.tool_status",
        t_ms: 101,
        tool_use_id: htu(R1, 1),
        path: [htu(R1, 1), htu(R2, 1)],
        status: "running",
        elapsed_ms: 0,
        agent_run_id: R3,
      },
      {
        type: "humagen.nested",
        t_ms: 200,
        parent_tool_use_id: htu(R1, 1),
        agent_run_id: R2,
        depth: 1,
        event: {
          type: "content_block_start",
          index: 1,
          content_block: { type: "text", text: "Handed it to analyst." },
        },
      },
      {
        type: "content_block_start",
        t_ms: 300,
        index: 1,
        content_block: {
          type: "server_tool_result",
          tool_use_id: htu(R1, 1),
          is_error: status !== "completed",
          content: [{ type: "text", text: "Handed it to analyst." }],
        },
      },
      {
        type: "humagen.tool_status",
        t_ms: 301,
        tool_use_id: htu(R1, 1),
        path: [htu(R1, 1)],
        status: status === "completed" ? "done" : status === "failed" ? "error" : "stopped",
        elapsed_ms: 290,
      },
      {
        type: "content_block_start",
        t_ms: 400,
        index: 2,
        content_block: { type: "text", text: "Ops is on it." },
      },
      { type: "content_block_stop", t_ms: 401, index: 2 },
      { type: "message_stop", t_ms: 410 },
    ] as unknown as ResponseEvent[];
  const recorded = (status: TraceNode["status"]) => {
    const sweeping = node(
      run(R3, {
        agent: "analyst",
        parent: R2,
        depth: 2,
        status: "running",
        answer: "",
        citations: [],
        created_at: at(4),
        updated_at: at(5),
      }),
      { ended_at: undefined },
    );
    const handing = node(
      run(R2, {
        agent: "ops",
        parent: R1,
        depth: 1,
        status,
        answer: "Handed it to analyst.",
        citations: [],
        created_at: at(2),
        updated_at: at(6),
      }),
      {
        tools: [
          { id: htu(R2, 1), name: "agent", at: at(3), ms: 20, input: sweep, withheld: false },
        ],
        children: [sweeping],
      },
    );
    return traceEvents(
      traceOf([
        node(run(R1, { answer: "Ops is on it.", citations: [] }), {
          tools: [
            {
              id: htu(R1, 1),
              name: "agent",
              at: at(2),
              ms: 4000,
              input: { agent: "ops", title: "Check" },
              output: "Handed it to analyst.",
              withheld: false,
            },
          ],
          children: [handing],
        }),
      ]),
    );
  };
  const stops = {
    of: ({ task }: { task?: { status: string } }) =>
      task?.status === "in_progress" ? { what: "a call", onStop: () => {} } : null,
    words: {
      stop: "Stop",
      stopping: "Stopping",
      stopped: "Stopped",
      stopLabel: (what: string) => `Stop ${what}`,
      stoppingLabel: (what: string) => `Stopping ${what}`,
      stoppedLabel: (what: string) => `Stopped ${what}`,
    },
  };
  const net = stubFetch({
    [`GET /api/v1/runs/${R2}/feedback`]: () => ({ feedback: [] }),
    [`GET /api/v1/runs/${R3}/feedback`]: () => ({ feedback: [] }),
  });
  try {
    for (const status of ["completed", "failed", "stopped"] as const) {
      for (const [source, events] of [
        ["live", live(status)],
        ["read again", recorded(status)],
      ] as const) {
        const said = `${ended(status)}, ${source}`;
        const state = foldAll(events);
        const turn: Turn = {
          ...emptyTurn(R1, { name: "lead" }),
          status: "done",
          text: "Ops is on it.",
          tasks: [
            {
              id: htu(R1, 1),
              title: "ops",
              tool: "agent",
              status: status === "completed" ? "complete" : "error",
              input: JSON.stringify({ agent: "ops", title: "Check" }),
              output: "Handed it to analyst.",
              subagent: { name: "ops", runId: R2, lifecycle: "attached" },
              at: 0,
            },
          ],
        };
        render(
          <WebSurface>
            <CallThreadContext.Provider value={callThreadsOf(state)}>
              <InlineCallContext.Provider value={inlineCallsOf(state)}>
                <AgentMessage turn={turn} disclaimer={false} itemStops={stops} />
              </InlineCallContext.Provider>
            </CallThreadContext.Provider>
          </WebSurface>,
        );
        const line = document.querySelector<HTMLElement>(`[data-call-detail="${htu(R1, 1)}"]`);
        if (line) fireEvent.click(line);
        const lane = (await waitFor(() => {
          const found = document.querySelector('[data-testid="activity-lane"][data-agent="ops"]');
          assert.ok(found, `${said}: ops' thread`);
          return found;
        })) as HTMLElement;
        // In ops' thread analyst has a thread of its own, sent off to work on its own, read
        // again as it was live.
        const sent = lane.querySelector<HTMLElement>(
          '[data-testid="activity-lane"][data-agent="analyst"]',
        );
        assert.ok(sent, `${said}: analyst's thread`);
        assert.equal(sent.getAttribute("data-delegated"), "true", said);
        assert.doesNotMatch(lane.textContent ?? "", /no result/i, said);
        cleanup();
        // Where the host holds no thread for it, the call is one line: still its own status.
        const opsCall = allTools(state).find((t) => t.kind === "agent" && t.agent === "ops");
        assert.ok(opsCall, said);
        render(
          <WebSurface>
            <AgentMessage turn={turnOfCall(opsCall)} disclaimer={false} itemStops={stops} />
          </WebSurface>,
        );
        const call = document.querySelector<HTMLElement>('[data-aui="agent-call"]');
        assert.ok(call, `${said}: analyst's call`);
        assert.match(call.textContent ?? "", /analyst/, said);
        assert.doesNotMatch(call.textContent ?? "", /no result/i, said);
        assert.equal(call.getAttribute("data-status"), "in_progress", said);
        assert.equal(
          [...call.querySelectorAll("button")].filter((b) =>
            /^Stop/.test(b.getAttribute("aria-label") ?? ""),
          ).length,
          1,
          `${said}: its Stop`,
        );
        cleanup();
      }
    }
  } finally {
    net.restore();
  }
});

test("a called agent's message shows the file it published, read from its own run's events", async () => {
  const published = hex("9");
  const call = {
    type: "tool",
    id: "c1",
    name: "call_agent",
    kind: "agent",
    agent: "writer",
    runId: published,
    title: "Write the guide",
    input: {},
    depth: 1,
    status: "done",
    content: [
      {
        type: "tool",
        id: "t1",
        name: "publish_artifact",
        kind: "tool",
        input: { path: "intro.docx" },
        depth: 2,
        status: "done",
        result: { text: "Published", sources: [], isError: false },
        content: [],
      },
      { type: "text", text: "I published the guide.", citations: [] },
    ],
  } as ResponseTool;
  const event = (seq: number, type: string, data: unknown = {}) => ({
    id: `e${seq}`,
    source: "humagen:acme",
    type,
    channel: "humagen://acme",
    time: at(seq),
    hops: 0,
    tenant: "acme",
    run: published,
    seq,
    agent: "writer",
    version: "1.0.0",
    data,
  });
  const net = stubFetch({
    [`GET /api/v1/runs/${published}/feedback`]: () => ({ feedback: [] }),
    [`GET /api/v1/runs/${published}/events`]: () => ({
      complete: true,
      events: [
        event(1, "run.accepted.v1"),
        event(2, "run.started.v1"),
        event(3, "run.delta.tool.call.v1", { id: "t1", name: "publish_artifact" }),
        event(4, "run.action.taken.v1", {
          name: "publish_artifact",
          data: {
            id: "art-7",
            title: "Introduction to Chinese.docx",
            kind: "document",
            mime: "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
            size: 2819,
            version: 1,
          },
        }),
        event(5, "run.delta.text.v1", { text: "I published the guide." }),
        event(6, "run.completed.v1", { text: "I published the guide." }),
      ],
    }),
  });
  try {
    const { container } = render(
      <WebSurface>
        <CallThreadContext.Provider value={null}>
          {callThreadsOf({ ...foldAll([]), content: [call] })({
            id: "c1",
            subagent: { runId: published },
          } as Parameters<ReturnType<typeof callThreadsOf>>[0])}
        </CallThreadContext.Provider>
      </WebSurface>,
    );
    const message = within(container).getByRole("article", { name: "writer message" });
    // The card is the file's, with the link that opens it.
    await waitFor(() =>
      assert.ok((message.textContent ?? "").includes("Introduction to Chinese.docx")),
    );
    assert.ok(message.querySelector('a[href*="/api/v1/artifacts/art-7/content"]'));
    assert.ok(net.seen.some((s) => s.path === `/api/v1/runs/${published}/events`));
  } finally {
    net.restore();
  }
});

test("a publish that waits on a person is not counted as ended, so its card is not read and kept too soon", () => {
  const step = (id: string, status: ResponseTool["status"]) => ({
    type: "tool",
    id,
    name: "publish_artifact",
    kind: "tool",
    input: {},
    depth: 2,
    status,
    content: [],
  });
  const call = (statuses: ResponseTool["status"][]) =>
    ({
      type: "tool",
      id: "c1",
      name: "call_agent",
      kind: "agent",
      agent: "writer",
      runId: hex("8"),
      input: {},
      depth: 1,
      status: "running",
      content: statuses.map((status, i) => step(`t${i}`, status)),
    }) as ResponseTool;
  assert.equal(publishesOf(call(["running"])), 0);
  assert.equal(publishesOf(call(["awaiting_approval"])), 0);
  assert.equal(publishesOf(call(["done", "awaiting_approval", "error", "denied"])), 3);
  assert.equal(publishesOf(undefined), 0);
});

test("a called agent's record becomes a turn: thinking, words, steps and its own calls, in the order they came", () => {
  const call = {
    type: "tool",
    id: "c1",
    name: "call_agent",
    kind: "agent",
    agent: "researcher",
    runId: "r2",
    title: "Two facts",
    input: {},
    depth: 1,
    status: "done",
    elapsedMs: 1300,
    content: [
      { type: "thinking", text: "Which sources are primary?" },
      { type: "text", text: "I will check the docs.", citations: [] },
      {
        type: "tool",
        id: "t1",
        name: "search",
        kind: "tool",
        title: "Searched the docs",
        input: { q: "self-host" },
        depth: 2,
        status: "done",
        elapsedMs: 40,
        result: { text: "3 pages", sources: [], isError: false },
        content: [],
      },
      { type: "hidden" },
      { type: "thinking", text: "Two are enough." },
      {
        type: "tool",
        id: "c2",
        name: "call_agent",
        kind: "agent",
        agent: "writer",
        runId: "r3",
        title: "Tidy the facts",
        input: {},
        depth: 2,
        status: "running",
        content: [],
      },
      { type: "text", text: "Here are two facts.", citations: [] },
    ],
  } as unknown as Parameters<typeof turnOfCall>[0];
  const turn = turnOfCall(call);
  assert.equal(turn.id, "r2");
  assert.equal(turn.agent.name, "researcher");
  assert.equal(turn.status, "done");
  assert.equal(turn.text, "I will check the docs.\n\nHere are two facts.");
  // Each thought sits where it happened: before the first words, and after the first step.
  assert.deepEqual(turn.thoughts, [
    { at: 0, after: 0, text: "Which sources are primary?" },
    { at: "I will check the docs.".length, after: 1, text: "Two are enough." },
  ]);
  assert.deepEqual(
    turn.tasks.map((t) => [t.id, t.tool, t.status, t.at, t.subagent?.runId]),
    [
      ["t1", "search", "complete", 22, undefined],
      ["c2", "call_agent", "in_progress", 22, "r3"],
    ],
  );
  assert.equal(turn.tasks[0]?.input, '{"q":"self-host"}');
  assert.equal(turn.tasks[0]?.output, "3 pages");
  // An agent that wrote no words has its result as its words.
  const quiet = turnOfCall({
    ...call,
    content: [],
    result: { text: "Done: two facts.", sources: [], isError: false },
  });
  assert.equal(quiet.text, "Done: two facts.");
  // A step the caller draws itself is left out.
  assert.deepEqual(
    turnOfCall(call, (step) => step.id === "t1").tasks.map((t) => t.id),
    ["c2"],
  );
  // Failed, stopped or denied is said on the thread's line, not again in the stream.
  assert.equal(turnOfCall({ ...call, status: "error" }).status, "done");
  assert.equal(turnOfCall({ ...call, status: "awaiting_approval" }).status, "waiting");
});

test("a turn reads as a conversation: the agent's asks are its words, each agent answers, and the agent is named again after them", () => {
  const call = (id: string, agent: string, brief: string, at: number) =>
    ({
      id,
      title: agent,
      tool: "call_agent",
      status: "complete",
      input: JSON.stringify({ agent, title: brief.slice(0, 12), brief }),
      subagent: { name: agent, runId: `run-${id}` },
      at,
    }) as Turn["tasks"][number];
  const opening = "I will ask both.";
  const turn = {
    id: "r1",
    agent: { name: "lead" },
    status: "done",
    text: `${opening} Here are both.`,
    tasks: [
      call("c1", "researcher", "Find two facts on why teams self-host agents.", opening.length + 1),
      call("c2", "writer", "Write a two-sentence launch note.", opening.length + 1),
    ],
    thoughts: [{ at: 0, after: 0, text: "Two jobs, two agents." }],
    citations: [],
    interrupts: [],
    notices: [],
  } as unknown as Turn;
  const { container } = render(
    <WebSurface>
      <CallThreadContext.Provider
        value={(task) => <div data-testid="reply">{`${task.subagent?.name} answers`}</div>}
      >
        <AgentMessage turn={turn} disclaimer={false} activity={false} />
      </CallThreadContext.Provider>
    </WebSurface>,
  );
  const text = container.textContent ?? "";
  const order = [
    "Two jobs, two agents.",
    opening,
    "@researcher Find two facts on why teams self-host agents.",
    "@writer Write a two-sentence launch note.",
    "researcher answers",
    "writer answers",
    "Here are both.",
  ].map((s) => text.indexOf(s));
  assert.ok(
    order.every((i) => i >= 0),
    `every part is shown: ${order}`,
  );
  assert.deepEqual(
    [...order].sort((a, b) => a - b),
    order,
    "its thinking, its words, both asks, both answers, then its last words",
  );
  // Each ask tags the agent it went to.
  const asks = [...container.querySelectorAll('[data-aui="call-ask"]')];
  assert.equal(asks.length, 2);
  // After the others spoke, the agent is named again before its last words, once.
  const speakers = [...container.querySelectorAll('[data-aui="speaker"]')];
  assert.equal(speakers.length, 1);
  assert.equal(speakers[0]?.querySelector(".font-semibold")?.textContent, "lead");
  const last = screen.getByText("Here are both.");
  assert.ok(
    speakers[0]?.compareDocumentPosition(last) & Node.DOCUMENT_POSITION_FOLLOWING,
    "the name comes before its words",
  );
});

test("compact calls open the native message and never fold an outstanding decision", async () => {
  const state = foldAll(responseStreams.parallelAgents);
  const tool = allTools(state).find((t) => t.kind === "agent");
  assert.ok(tool);
  const task = { id: tool.id, subagent: { runId: tool.runId } } as Parameters<
    ReturnType<typeof inlineCallsOf>
  >[0];
  const renderCall = inlineCallsOf(state);
  const net = stubFetch({});
  restore = net.restore;
  const { container } = render(<WebSurface>{renderCall(task)}</WebSurface>);
  const trigger = container.querySelector("[data-call-detail]");
  assert.ok(trigger);
  assert.equal(screen.queryByTestId("activity-lane"), null);
  fireEvent.click(trigger);
  await screen.findByTestId("activity-lane");
  tool.attention = { status: "error", path: [tool.id] };
  assert.equal(renderCall(task), null);
  tool.attention = undefined;
  const waiting: ResponseTool = {
    ...tool,
    kind: "approval",
    id: "ask",
    status: "awaiting_approval",
    content: [],
  };
  tool.content = [waiting, { ...waiting, id: "sibling", status: "done" }];
  assert.equal(renderCall(task), null, "a sibling finishing cannot hide an approval");
  waiting.status = "done";
  assert.ok(renderCall(task));
  tool.hidden = true;
  assert.equal(renderCall(task), null);
});

test("gallery calls open offline without live feedback or stop controls", async () => {
  const state = galleryResponse(
    galleryEvents
      .trim()
      .split("\n")
      .map((line) => JSON.parse(line)),
  );
  const renderCall = inlineCallsOf(state);
  const net = stubFetch({});
  restore = net.restore;
  const { container } = render(
    <WebSurface>
      {renderCall({ id: "call_scout", title: "Scout", status: "complete" })}
      {renderCall({ id: "call_pulse", title: "Pulse", status: "in_progress" })}
    </WebSurface>,
  );
  assert.equal(container.querySelectorAll("[data-call-detail]").length, 2);
  assert.equal(screen.queryByTestId("lane-stop"), null);
  fireEvent.click(screen.getByRole("button", { name: /Scout/ }));
  await screen.findByTestId("activity-lane");
  assert.deepEqual(net.seen, []);
});
