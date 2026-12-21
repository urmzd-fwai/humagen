import assert from "node:assert/strict";
import { test } from "node:test";
import { emptyTurn, reduce, type Turn } from "@humagen/core";
import { doneTurn, streamingTurn, waitingTurn } from "@humagen/core/fixtures";
import { STREAM_MESSAGE_CHARS } from "@humagen/renderslack";
import { CHANNEL, FakeSlack, TEAM, USER } from "./harness.ts";
import { Presenter, STREAM_OPEN_MS } from "./present.tsx";

const THREAD = "1700000000.000100";
const target = {
  channel: CHANNEL,
  threadTs: THREAD,
  triggerTs: THREAD,
  recipientUser: USER,
  recipientTeam: TEAM,
};

/** A turn still working on one task with this title. */
const doing = (title: string): Turn => ({
  ...streamingTurn,
  tasks: [{ id: `t-${title}`, title, status: "in_progress" }],
});

/** A turn that has begun and has nothing to show yet. */
const begun: Turn = { ...streamingTurn, text: "", tasks: [], planTitle: undefined };

/** The same turn with more words. */
const saying = (text: string): Turn => ({ ...streamingTurn, text });

/** A presenter on a clock the test moves. */
function presenter(slack: FakeSlack, opts: ConstructorParameters<typeof Presenter>[2] = {}) {
  const clock = { at: 0 };
  // Slack's streams age on the same clock: 10 minutes after they open, they end.
  slack.now ??= () => clock.at;
  const p = new Presenter(slack, target, { now: () => clock.at, ...opts });
  return { p, clock };
}

const stopsOf = (slack: FakeSlack) => slack.of("chat.stopStream");

test("no message opens before there is something to show: the session says the run has begun", async () => {
  const slack = new FakeSlack();
  const { p } = presenter(slack);
  await p.update(begun);
  assert.deepEqual(slack.of("chat.startStream"), [], "no empty message");
  assert.deepEqual(slack.statuses, ["processing"]);
  await p.update(doing("Checking recent deploys"));
  assert.equal(slack.of("chat.startStream").length, 1, "the first step opens the message");
  await p.finish(doneTurn);
  assert.deepEqual(slack.statuses, ["processing", "active"]);
});

test("one writer: every close says the session's status, and no status line is set", async () => {
  const slack = new FakeSlack();
  const { p } = presenter(slack);
  await p.update(doing("Checking recent deploys"));
  await p.finish(doneTurn);
  assert.deepEqual(
    stopsOf(slack).map((a) => a.session_status),
    ["active"],
  );
  assert.deepEqual(slack.of("assistant.threads.setStatus"), []);
  assert.equal(slack.sessionOf(CHANNEL, THREAD), "active");
});

test("a long answer goes on in a new message without the session leaving processing", async () => {
  const slack = new FakeSlack();
  const { p } = presenter(slack);
  const words = "The deploy changed the pool size of the payments service. ".repeat(400);
  await p.update(saying(words));
  assert.ok(slack.of("chat.startStream").length > 1, "the answer took more than one message");
  assert.ok(
    stopsOf(slack).every((a) => a.session_status === "processing"),
    "a page break keeps the session processing",
  );
  assert.deepEqual(slack.statuses, ["processing"], "Stop never went away mid-answer");
  await p.finish({ ...doneTurn, text: words });
  assert.deepEqual(slack.statuses, ["processing", "active"]);
});

test("a question suspends the session, and the close of its stream says so", async () => {
  const slack = new FakeSlack();
  const { p } = presenter(slack);
  await p.update(doing("Checking recent deploys"));
  await p.pause(waitingTurn);
  assert.equal(stopsOf(slack).at(-1)?.session_status, "suspended");
  assert.equal(slack.sessionOf(CHANNEL, THREAD), "suspended", "not left active by the close");
  assert.deepEqual(slack.statuses, ["processing", "suspended"]);
});

test("a question asked before anything was shown opens a message of its own, closed with its card", async () => {
  const slack = new FakeSlack();
  const { p } = presenter(slack);
  await p.update(begun);
  await p.pause({ ...waitingTurn, text: "", tasks: [], planTitle: undefined });
  assert.equal(slack.of("chat.startStream").length, 1);
  const closed = stopsOf(slack);
  assert.equal(closed.length, 1, "closed at once: no message stays empty");
  assert.match(JSON.stringify(closed[0]?.blocks), /"actions"/);
  assert.equal(slack.sessionOf(CHANNEL, THREAD), "suspended");
});

test("an answer that arrives whole still streams, and closes at once", async () => {
  const slack = new FakeSlack();
  const { p } = presenter(slack);
  await p.update(begun);
  await p.finish(doneTurn);
  assert.equal(slack.of("chat.startStream").length, 1);
  assert.match(slack.streamed, /14:52/);
  assert.deepEqual(slack.of("chat.postMessage"), []);
  assert.deepEqual(slack.statuses, ["processing", "active"]);
});

test("a turn that ended with steps under way settles their cards on the message it streams, before that message closes", async () => {
  const tasks: Turn["tasks"] = [
    {
      id: "w",
      title: "File write",
      tool: "file_write",
      status: "in_progress",
      input: JSON.stringify({ path: "plan.md", content: "a\n" }),
    },
    {
      id: "c",
      title: "Check the budget",
      tool: "agent",
      status: "in_progress",
      subagent: { name: "scout", runId: "r-c" },
    },
  ];
  const working: Turn = { ...streamingTurn, text: "Looking.", planTitle: undefined, tasks };
  for (const status of ["failed", "stopped"] as const) {
    const slack = new FakeSlack();
    const { p } = presenter(slack);
    await p.update(working);
    await p.finish({ ...working, status, failure: undefined });
    const chunks = slack
      .of("chat.appendStream")
      .flatMap((a) => a.chunks as { type: string; id?: string; status?: string; output?: string }[])
      .filter((c) => c.type === "task_update");
    // The last word on each card says it ended with no result, before the message closed.
    const last = (id: string) => chunks.filter((c) => c.id === id).at(-1);
    for (const id of ["w", "c"]) {
      assert.equal(last(id)?.status, "error", `${status}: ${id}`);
      assert.equal(last(id)?.output, "No result", `${status}: ${id}`);
    }
    assert.equal(stopsOf(slack).length, 1, status);
  }
});

/** Each task_update streamed, by message, as "id:status:output". */
const cardsByMessage = (slack: FakeSlack) => {
  const out = new Map<string, string[]>();
  for (const a of slack.of("chat.appendStream")) {
    const cards = (a.chunks as { type: string; id?: string; status?: string; output?: string }[])
      .filter((c) => c.type === "task_update")
      .map((c) => `${c.id}:${c.status}:${c.output ?? ""}`);
    out.set(String(a.ts), [...(out.get(String(a.ts)) ?? []), ...cards]);
  }
  return out;
};

test("a run that ends while it waits on its question, with a step under way, opens no message to settle that step's card", async () => {
  const tasks: Turn["tasks"] = [
    {
      id: "w",
      title: "File write",
      tool: "file_write",
      status: "in_progress",
      input: JSON.stringify({ path: "plan.md", content: "a\n" }),
    },
  ];
  const working: Turn = { ...streamingTurn, text: "Looking.", planTitle: undefined, tasks };
  const parked: Turn = { ...waitingTurn, text: "Looking.", planTitle: undefined, tasks };
  for (const status of ["stopped", "failed", "done"] as const) {
    const slack = new FakeSlack();
    const { p } = presenter(slack);
    await p.update(working);
    await p.pause(parked);
    const question = stopsOf(slack)[0]?.ts;
    const ended = await p.finish({ ...parked, status, failure: undefined });
    // Its card is on the question's message, which Slack closed: a new message would only
    // hold a second card for the same step.
    assert.equal(slack.of("chat.startStream").length, 1, status);
    assert.equal(stopsOf(slack).length, 1, status);
    assert.deepEqual([...cardsByMessage(slack).values()].flat(), ["w:in_progress:"], status);
    assert.equal(ended.ts, question, `${status}: the question's message is where the turn stands`);
  }
});

test("a step whose message was closed at Slack's limit is not drawn again when the turn ends", async () => {
  const tasks: Turn["tasks"] = [
    {
      id: "w",
      title: "File write",
      tool: "file_write",
      status: "in_progress",
      input: JSON.stringify({ path: "plan.md", content: "a\n" }),
    },
  ];
  const working: Turn = { ...streamingTurn, text: "Looking.", planTitle: undefined, tasks };
  const more: Turn = { ...working, text: "Looking. Still looking." };
  for (const status of ["failed", "stopped"] as const) {
    const slack = new FakeSlack();
    const { p, clock } = presenter(slack);
    await p.update(working);
    clock.at = STREAM_OPEN_MS;
    await p.update(more);
    await p.finish({ ...more, status, failure: undefined });
    const [first, second] = stopsOf(slack).map((a) => a.ts);
    const cards = cardsByMessage(slack);
    // Settled at the page turn, as any running step is, and never opened again in the next.
    assert.deepEqual(cards.get(String(first)), ["w:in_progress:", "w:complete:"], status);
    assert.deepEqual(cards.get(String(second)) ?? [], [], status);
    assert.equal(stopsOf(slack).length, 2, status);
  }
});

test("a step approved just before the run ended, while its question's message was the last, opens no message for its card", async () => {
  const asked: Turn["tasks"][number] = {
    id: "g",
    title: "Github comment",
    tool: "github_comment",
    status: "waiting",
    at: 8,
  };
  const working: Turn = { ...streamingTurn, planTitle: undefined, text: "Looking.", tasks: [] };
  const parked: Turn = { ...waitingTurn, planTitle: undefined, text: "Looking.", tasks: [asked] };
  for (const status of ["failed", "stopped", "done"] as const) {
    const slack = new FakeSlack();
    const { p } = presenter(slack);
    await p.update(working);
    await p.pause(parked);
    const question = stopsOf(slack)[0]?.ts;
    // The approval resumed the step, and the run ended before anything more was shown.
    const ended = await p.finish({
      ...parked,
      status,
      interrupts: [],
      failure: undefined,
      tasks: [{ ...asked, status: "in_progress" }],
    });
    assert.equal(slack.of("chat.startStream").length, 1, status);
    assert.equal(stopsOf(slack).length, 1, status);
    assert.deepEqual([...cardsByMessage(slack).values()].flat(), ["g:in_progress:"], status);
    assert.equal(ended.ts, question, status);
  }
});

test("a step whose message was closed at Slack's limit is not drawn again when the ending changes it", async () => {
  const call: Turn["tasks"][number] = {
    id: "c",
    title: "agent",
    tool: "agent",
    status: "in_progress",
    input: JSON.stringify({ agent: "scout", brief: "Look" }),
  };
  const working: Turn = { ...streamingTurn, planTitle: undefined, text: "Looking.", tasks: [call] };
  const more: Turn = { ...working, text: "Looking. More." };
  for (const status of ["failed", "stopped", "done"] as const) {
    const slack = new FakeSlack();
    const { p, clock } = presenter(slack);
    await p.update(working);
    clock.at = STREAM_OPEN_MS;
    await p.update(more);
    // The ending names the step's run: its card would change.
    await p.finish({
      ...more,
      status,
      failure: undefined,
      tasks: [{ ...call, details: "Started scout" }],
    });
    const [first, second] = stopsOf(slack).map((a) => a.ts);
    const cards = cardsByMessage(slack);
    assert.deepEqual(cards.get(String(first)), ["c:in_progress:", "c:complete:"], status);
    assert.deepEqual(cards.get(String(second)) ?? [], [], status);
    assert.equal(slack.of("chat.startStream").length, 2, status);
  }
});

test("a step's card on a message near Slack's limit is settled on that message, and none opens for it", async () => {
  const text = "x".repeat(STREAM_MESSAGE_CHARS - 135);
  const working: Turn = {
    ...streamingTurn,
    planTitle: undefined,
    text,
    tasks: [
      {
        id: "w",
        title: "File write",
        tool: "file_write",
        status: "in_progress",
        input: JSON.stringify({ path: "plan.md", content: "a\n" }),
        at: text.length,
      },
    ],
  };
  const slack = new FakeSlack();
  const { p } = presenter(slack);
  await p.update(working);
  await p.finish({ ...working, status: "failed", failure: undefined });
  assert.equal(slack.of("chat.startStream").length, 1);
  assert.deepEqual([...cardsByMessage(slack).values()], [["w:in_progress:", "w:error:No result"]]);
});

test("a step a failed try left running is settled on the message it streams, with no result", async () => {
  const write: Turn["tasks"][number] = {
    id: "w",
    title: "File write",
    tool: "file_write",
    status: "in_progress",
    input: JSON.stringify({ path: "plan.md", content: "a\n" }),
  };
  const slack = new FakeSlack();
  const { p } = presenter(slack);
  let turn = [
    { type: "turn.started" as const, turnId: "t", agent: { name: "lead" } },
    { type: "try.started" as const },
    { type: "text.delta" as const, text: "Looking." },
    { type: "task.upserted" as const, task: write },
  ].reduce(reduce, emptyTurn("", { name: "" }));
  await p.update(turn);
  turn = reduce(turn, { type: "try.failed", try: { attempt: 1, error: "boom" } });
  await p.update(turn);
  turn = reduce(reduce(turn, { type: "try.started" }), { type: "text.delta", text: " Again." });
  await p.update(turn);
  await p.finish(
    reduce(turn, { type: "turn.failed", failure: { kind: "internal", message: "boom" } }),
  );
  assert.equal(slack.of("chat.startStream").length, 1);
  assert.deepEqual([...cardsByMessage(slack).values()], [["w:in_progress:", "w:error:No result"]]);
});

test("a message open nearly 10 minutes is closed before Slack's limit, and the turn goes on in a new one", async () => {
  const slack = new FakeSlack();
  const { p, clock } = presenter(slack);
  await p.update(doing("Checking recent deploys"));
  const [first] = slack.openStreams;
  assert.equal(p.due, false);
  clock.at = STREAM_OPEN_MS;
  assert.equal(p.due, true, "the host is asked to look now");
  await p.update({ ...doing("Checking recent deploys"), text: `${streamingTurn.text} at 14:50.` });
  const closed = stopsOf(slack)[0] ?? {};
  assert.equal(closed.ts, first);
  assert.equal(closed.session_status, "processing");
  const settled = slack
    .of("chat.appendStream")
    .flatMap((a) => a.chunks as { type: string; id?: string; status?: string }[])
    .find(
      (c) =>
        c.type === "task_update" && c.id === "t-Checking recent deploys" && c.status === "complete",
    );
  assert.ok(settled, "a running step is settled before its message closes");
  assert.equal(slack.of("chat.startStream").length, 2, "what is new opens the next message");
  assert.equal(p.due, false);
  await p.finish(doneTurn);
  assert.deepEqual(slack.statuses, ["processing", "active"]);
});

test("a quiet run's message is closed before Slack's limit even when nothing new arrives", async () => {
  const slack = new FakeSlack();
  const { p, clock } = presenter(slack);
  const turn = doing("Checking recent deploys");
  await p.update(turn);
  clock.at = STREAM_OPEN_MS + 1;
  await p.update(turn);
  assert.equal(stopsOf(slack).length, 1);
  assert.deepEqual(slack.openStreams, [], "no empty message waits for the next words");
  assert.equal(slack.sessionOf(CHANNEL, THREAD), "processing", "Stop stays available");
});

test("a message whose 10 minutes ran out keeps what it shows, and the turn goes on without repeating it", async () => {
  const slack = new FakeSlack();
  const { p, clock } = presenter(slack);
  await p.update(saying("The error rate started climbing at 14:52"));
  // No update came between 9 and 10 minutes: Slack ended the stream itself.
  clock.at = 10 * 60_000 + 1;
  await p.update(saying("The error rate started climbing at 14:52, two minutes after a deploy."));
  assert.equal(slack.of("chat.startStream").length, 2, "the turn goes on in a new message");
  assert.match(slack.streamed, /two minutes after a deploy/);
  assert.equal(slack.sessionOf(CHANNEL, THREAD), "processing", "and the new message takes it back");
  await p.finish({
    ...doneTurn,
    text: "The error rate started climbing at 14:52, two minutes after a deploy.",
  });
  assert.deepEqual(slack.of("chat.postMessage"), [], "the answer is not posted again");
  assert.equal(slack.sessionOf(CHANNEL, THREAD), "active");
});

test("Stop before its event arrives: the turn writes nothing more and opens no new message", async () => {
  const slack = new FakeSlack();
  const { p } = presenter(slack);
  const said = "The error rate on payments-api started climbing at 14:52";
  await p.update(saying(said));
  // Slack closes the stream at the click; the event comes later.
  const closed = slack.pressStop(CHANNEL, THREAD);
  await p.update(saying(`${said}, in the gap`));
  assert.equal(slack.of("chat.startStream").length, 1, "no second message after Stop");
  p.stoppedInSlack(closed);
  await p.finish(reduce(saying(`${said}, in the gap`), { type: "turn.stopped" }));
  assert.equal(slack.of("chat.startStream").length, 1);
  assert.equal(slack.of("chat.postMessage").length, 1, "the end, once");
  assert.equal(slack.sessionOf(CHANNEL, THREAD), "active");
});

test("after Stop, a run that finished anyway still shows its whole answer", async () => {
  const slack = new FakeSlack();
  const { p } = presenter(slack);
  await p.update(saying("The error rate started climbing"));
  p.stoppedInSlack(slack.pressStop(CHANNEL, THREAD));
  // The run completed before the stop reached it: the rest of its answer matters.
  await p.finish({ ...doneTurn, text: "The error rate started climbing. Roll back #4812." });
  const posted = slack.of("chat.postMessage");
  assert.equal(posted.length, 1);
  assert.match(JSON.stringify(posted[0]?.blocks), /Roll back #4812/);
});

test("Stop landing while a message closes sends no call without a message, and opens none after", async () => {
  const slack = new FakeSlack();
  const { p, clock } = presenter(slack);
  await p.update(doing("Checking recent deploys"));
  // The event arrives while the 9-minute close settles the running step.
  slack.failing["chat.appendStream"] = (args) => {
    p.stoppedInSlack(slack.pressStop(CHANNEL, THREAD));
    delete slack.failing["chat.appendStream"];
    return args.ts ? undefined : "invalid_arguments";
  };
  clock.at = STREAM_OPEN_MS;
  await p.update({ ...doing("Checking recent deploys"), text: `${streamingTurn.text} more` });
  for (const c of slack.calls) {
    if (c.method === "chat.appendStream" || c.method === "chat.stopStream") {
      assert.ok(c.args.ts, `${c.method} names its message`);
    }
  }
  assert.equal(slack.of("chat.startStream").length, 1, "no message opens after Stop");
});

test("the Working indicator never keeps an earlier agent's name", async () => {
  const slack = new FakeSlack();
  const looks = (agent: string) => (agent === "barbara" ? { username: "Barbara" } : undefined);
  const first = new Presenter(slack, target, { now: () => 0, authorOf: looks, appName: "Humagen" });
  await first.update({ ...streamingTurn, agent: { name: "barbara" } });
  await first.finish({ ...doneTurn, agent: { name: "barbara" } });
  // The next turn in the session is answered by an agent with no look.
  const second = new Presenter(slack, target, {
    now: () => 0,
    authorOf: looks,
    appName: "Humagen",
  });
  await second.update(begun);
  assert.deepEqual(
    slack.of("agents.sessions.setStatus").map((a) => a.username),
    ["Barbara", "Humagen"],
  );
  // A handoff while it works names the agent working now.
  await second.update({ ...begun, agent: { name: "barbara" } });
  assert.equal(slack.of("agents.sessions.setStatus").at(-1)?.username, "Barbara");
});

test("a run that ends after its question with more to say does not show the question again", async () => {
  const slack = new FakeSlack();
  const { p } = presenter(slack);
  await p.update(doing("Checking recent deploys"));
  await p.pause(waitingTurn);
  await p.finish({ ...waitingTurn, status: "failed", text: `${waitingTurn.text} It timed out.` });
  const cards = slack
    .of("chat.stopStream")
    .filter((a) => JSON.stringify(a.blocks).includes("Roll Back"));
  assert.equal(cards.length, 1, "the card stays in its own message");
  assert.match(slack.streamed, /It timed out/);
});

test("a run answered, closed at 9 minutes, then ended with nothing new still shows its end", async () => {
  const slack = new FakeSlack();
  const { p, clock } = presenter(slack);
  await p.update(doing("Checking recent deploys"));
  await p.pause(waitingTurn);
  const resumed = { ...doing("Rolling back"), text: "Rolling back now." };
  await p.update(resumed);
  clock.at = STREAM_OPEN_MS;
  await p.update(resumed);
  const ends = slack.of("chat.stopStream").length;
  await p.finish({ ...doneTurn, text: "Rolling back now." });
  assert.equal(slack.of("chat.stopStream").length, ends + 1, "the final layout is posted");
  assert.equal(slack.sessionOf(CHANNEL, THREAD), "active");
});

test("a workspace that refuses streaming still shows a question asked before any words", async () => {
  const slack = new FakeSlack();
  slack.failing["chat.startStream"] = "not_allowed_token_type";
  const { p } = presenter(slack);
  await p.update(begun);
  await p.pause({ ...waitingTurn, text: "", tasks: [], planTitle: undefined });
  const posted = slack.of("chat.postMessage");
  assert.equal(posted.length, 1, "the card is posted");
  assert.match(JSON.stringify(posted[0]?.blocks), /Roll Back/);
  assert.equal(p.streaming, false, "the host learns streaming is refused here");
});

test("a quiet run with no message open posts nothing until its end comes", async () => {
  const slack = new FakeSlack();
  const { p, clock } = presenter(slack);
  await p.update(doing("Checking recent deploys"));
  clock.at = STREAM_OPEN_MS;
  await p.update(doing("Checking recent deploys"));
  const calls = slack.calls.length;
  // The host gives up following it closely: still working.
  await p.finish(doing("Checking recent deploys"));
  assert.deepEqual(
    slack.calls
      .slice(calls)
      .filter((c) => c.method !== "reactions.add" && c.method !== "reactions.remove"),
    [],
    "no message holding only a footer",
  );
  assert.equal(slack.sessionOf(CHANNEL, THREAD), "processing");
});

test("after Stop, what was streamed stays as Slack closed it, and only the end follows", async () => {
  const slack = new FakeSlack();
  const { p } = presenter(slack);
  const said = "The error rate on payments-api started climbing at 14:52";
  await p.update(saying(said));
  p.stoppedInSlack(slack.pressStop(CHANNEL, THREAD));
  await p.update(saying(`${said}, two minutes after`));
  assert.equal(slack.of("chat.startStream").length, 1, "no new message opens after Stop");
  const appends = slack.of("chat.appendStream").length;
  const stopped = reduce(saying(`${said}, two minutes after`), { type: "turn.stopped" });
  await p.finish(stopped);
  assert.equal(
    slack.of("chat.appendStream").length,
    appends,
    "nothing is sent to the closed message",
  );
  const posted = slack.of("chat.postMessage");
  assert.equal(posted.length, 1, "the end is one message");
  assert.doesNotMatch(JSON.stringify(posted[0]?.blocks), /14:52/, "the answer is not posted again");
  assert.equal(slack.sessionOf(CHANNEL, THREAD), "active");
});

test("a Stop that closed none of this turn's messages changes nothing here", async () => {
  const slack = new FakeSlack();
  const { p } = presenter(slack);
  await p.update(doing("Checking recent deploys"));
  p.stoppedInSlack(["1111111111.000100"]);
  await p.finish(doneTurn);
  assert.equal(stopsOf(slack).length, 1);
  assert.deepEqual(slack.of("chat.postMessage"), []);
});

test("a bridged outcome sets no session status and opens no stream", async () => {
  const slack = new FakeSlack();
  const p = new Presenter(slack, target, { outcomesOnly: true });
  await p.update(doing("Checking recent deploys"));
  await p.finish(doneTurn);
  assert.deepEqual(slack.statuses, []);
  assert.deepEqual(slack.of("chat.startStream"), []);
});

const barbara = (agent: string) =>
  agent === streamingTurn.agent.name
    ? {
        username: "Barbara",
        icon_url: `https://humagen.example/agent-marks/acme/${"a".repeat(32)}.png`,
      }
    : undefined;

test("an agent with a look answers as itself: its name and picture on the stream and the Working indicator", async () => {
  const slack = new FakeSlack();
  const p = new Presenter(slack, target, { now: () => 0, authorOf: barbara });
  await p.update(doing("Reading the reports"));
  await p.finish(doneTurn);
  const working = slack.of("agents.sessions.setStatus")[0] ?? {};
  assert.equal(working.username, "Barbara", "Stop says whose work it stops");
  assert.match(String(working.icon_url), /agent-marks/);
  const opened = slack.of("chat.startStream")[0] ?? slack.of("chat.postMessage")[0] ?? {};
  assert.equal(opened.username, "Barbara");
  assert.match(String(opened.icon_url), /agent-marks/);
});

test("an agent nobody styled answers as the app", async () => {
  const slack = new FakeSlack();
  const p = new Presenter(slack, target, { now: () => 0, authorOf: () => undefined });
  await p.update(doing("Reading the reports"));
  await p.finish(doneTurn);
  for (const c of slack.calls) assert.equal(c.args.username, undefined, c.method);
});

test("an install without chat:write.customize posts as the app, and the answer still arrives", async () => {
  const slack = new FakeSlack();
  slack.failing["chat.startStream"] = (args) => (args.username ? "missing_scope" : undefined);
  slack.failing["agents.sessions.setStatus"] = (args) =>
    args.username ? "missing_scope" : undefined;
  const logged: string[] = [];
  const p = new Presenter(slack, target, {
    now: () => 0,
    authorOf: barbara,
    log: (l) => logged.push(l),
  });
  await p.update(doing("Reading the reports"));
  await p.finish(doneTurn);
  const streams = slack.of("chat.startStream");
  assert.ok(streams.length > 0 || slack.of("chat.postMessage").length > 0, "the answer was posted");
  assert.ok(logged.some((l) => l.includes("posting as the app")));
  const last = slack.calls.at(-1);
  assert.equal(last?.args.username, undefined, "once refused, the rest are the app's");
});

test("a session that refuses the agent's name shows the app's, and the messages stay the agent's", async () => {
  const slack = new FakeSlack();
  slack.failing["agents.sessions.setStatus"] = (args) =>
    args.username ? "invalid_arguments" : undefined;
  const logged: string[] = [];
  const p = new Presenter(slack, target, {
    now: () => 0,
    authorOf: barbara,
    log: (l) => logged.push(l),
  });
  await p.update(doing("Reading the reports"));
  await p.finish(doneTurn);
  assert.deepEqual(slack.statuses, ["processing", "active"]);
  assert.equal(slack.of("chat.startStream")[0]?.username, "Barbara");
  assert.ok(logged.some((l) => l.includes("showing the session as the app")));
});

test("retracted streamed text during update stops appending and replaces the message on finish", async () => {
  const slack = new FakeSlack();
  const logged: string[] = [];
  const { p } = presenter(slack, { log: (l) => logged.push(l) });
  await p.update(saying("Wrong draft from failed attempt"));
  const appendsAfterFirst = slack.of("chat.appendStream").length;
  await p.update(saying("Fresh answer after retry"));
  await p.update(saying("Fresh answer after retry, finished"));
  assert.equal(
    slack.of("chat.appendStream").length,
    appendsAfterFirst,
    "nothing is appended onto a retracted stream",
  );
  await p.finish({ ...doneTurn, text: "Fresh answer after retry, finished" });
  assert.ok(logged.some((l) => l.includes("the answer was rewritten after it streamed")));
  const stop = stopsOf(slack).at(-1);
  assert.ok(stop, "the open stream was closed with the rewritten turn");
  const rendered = JSON.stringify(stop.blocks ?? []);
  assert.ok(
    rendered.includes("Fresh answer after retry, finished"),
    "the final blocks carry the whole rewritten answer",
  );
  assert.ok(
    !rendered.includes("Wrong draft from failed attempt"),
    "the retracted draft is not kept in the final blocks",
  );
});
