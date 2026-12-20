import assert from "node:assert/strict";
import { test } from "node:test";
import type { UnknownEvent } from "@humagen/client/types";
import { defaultCopy } from "@humagen/components/copy";
import { type FailureCause, type FailureKind, isRetryable } from "@humagen/core";
import { follow } from "./fold.ts";
import {
  adapter,
  failureCause,
  failureLine,
  failureOf,
  type RunEvent,
  RUN_TRIES,
  tryOf,
} from "./run.ts";

function ev(type: string, data: unknown = {}, seq = 1): RunEvent {
  return {
    id: `e${seq}`,
    source: "humagen:acme",
    type,
    channel: "humagen://acme",
    time: "2026-10-09T00:00:00Z",
    hops: 0,
    tenant: "acme",
    run: "r1",
    seq,
    agent: "lead",
    version: "1.0.0",
    data,
  } as RunEvent;
}

test("an event of a type this build does not know says nothing to the turn", () => {
  const to = adapter();
  const unknown: UnknownEvent = { ...ev("run.accepted.v1"), type: "run.delta.audio.v1", data: { bytes: 3 } };
  assert.deepEqual(to(unknown as RunEvent), []);
  // Opt-in families are known and say nothing either.
  assert.deepEqual(to(ev("run.usage.v1", { accounting_id: "a1" })), []);
  // Nor does a known name at a version this build does not know.
  assert.deepEqual(to(ev("run.completed.v2", { text: "Done" })), []);
});

test("a streamed answer is not repeated on completion", () => {
  const to = adapter();
  const out = [
    ev("run.accepted.v1"),
    ev("run.delta.text.v1", { text: "Hello" }),
    ev("run.completed.v1", { text: "Hello" }),
  ].flatMap(to);
  assert.deepEqual(
    out.map((e) => e.type),
    ["turn.started", "activity", "text.delta", "turn.completed"],
  );
});

test("an answer that never streamed arrives with completion", () => {
  const to = adapter();
  const out = [ev("run.accepted.v1"), ev("run.completed.v1", { text: "Done" })].flatMap(to);
  assert.deepEqual(out.slice(1), [{ type: "text.delta", text: "Done" }, { type: "turn.completed", durationMs: 0 }]);
});

test("completion says how long the run worked, from its acceptance", () => {
  const to = adapter();
  const done = { ...ev("run.completed.v1", { text: "Done" }, 2), time: "2026-10-09T00:00:32Z" };
  const out = [ev("run.accepted.v1"), done].flatMap(to);
  assert.deepEqual(out.at(-1), { type: "turn.completed", durationMs: 32_000 });
  // Without its acceptance, a completion cannot say.
  assert.deepEqual(adapter()(done).at(-1), { type: "turn.completed" });
});

test("an answer forced at the agent's step limit completes with a notice that says so", () => {
  const to = adapter();
  const out = [
    ev("run.accepted.v1"),
    ev("run.completed.v1", { text: "Read 16 files.", forced: true, forced_reason: "agent: max iterations reached" }),
  ].flatMap(to);
  assert.deepEqual(
    out.slice(1).map((e) => e.type),
    ["text.delta", "notice", "turn.completed"],
  );
  const notice = out.find((e) => e.type === "notice");
  assert.deepEqual(notice, {
    type: "notice",
    notice: { id: "step-limit", tone: "warn", title: defaultCopy.stepLimit.title, body: defaultCopy.stepLimit.body },
  });
  // An answer the agent finished on its own has none.
  const plain = [ev("run.accepted.v1"), ev("run.completed.v1", { text: "Done" })].flatMap(adapter());
  assert.equal(plain.some((e) => e.type === "notice"), false);
});

test("a stopped run ends the turn as stopped, keeping its partial answer", () => {
  const to = adapter();
  const out = [ev("run.accepted.v1"), ev("run.stopped.v1", { text: "Half", reason: "Stopped by ada", by: "ada" })].flatMap(to);
  assert.deepEqual(out.slice(1), [{ type: "text.delta", text: "Half" }, { type: "turn.stopped" }, { type: "stop.updated", stop: "confirmed" }]);
  const streamed = adapter();
  const again = [ev("run.delta.text.v1", { text: "Half" }), ev("run.stopped.v1", { text: "Half" })].flatMap(streamed);
  assert.deepEqual(again.map((e) => e.type).slice(-2), ["turn.stopped", "stop.updated"]);
  assert.equal(again.filter((e) => e.type === "text.delta").length, 1);
});

test("a retried attempt is not a failed turn", () => {
  const to = adapter();
  assert.deepEqual(to(ev("run.failed.v1", { error: "timeout", terminal: false })), []);
  const [last] = to(ev("run.failed.v1", { error: "timeout", terminal: true }));
  assert.equal(last?.type, "turn.failed");
});

// One try of the run a session started from Home in a container without a
// sandbox, as its events arrived: the model says a line, calls a tool that
// fails, says another line and calls two more, and the try fails. Every try
// after the first is resumed, says the same and calls with the same ids.
function attempt(n: number): RunEvent[] {
  const at = n * 100;
  const call = (seq: number, id: string, name: string, phase: string) =>
    ev("run.delta.tool.call.v1", { id, name, phase }, at + seq);
  const done = (seq: number, id: string, name: string) =>
    ev("run.delta.tool.done.v1", { id, name, error: `tool not found: ${name}` }, at + seq);
  return [
    n === 1 ? ev("run.started.v1", { attempt: 1 }, at) : ev("run.resumed.v1", { attempt: n }, at),
    ev("run.delta.text.v1", { text: "I'll draft the plan in the scratchpad first." }, at + 1),
    call(2, "multi-0-0", "file_write", "requested"),
    call(3, "multi-0-0", "file_write", "executing"),
    done(4, "multi-0-0", "file_write"),
    ev("run.delta.text.v1", { text: "\n\nThe draft is there. Reading it back with everything else in the folder." }, at + 5),
    call(6, "multi-1-0", "file_read", "requested"),
    call(7, "multi-1-1", "file_list", "requested"),
    call(8, "multi-1-1", "file_list", "executing"),
    done(9, "multi-1-1", "file_list"),
    call(10, "multi-1-0", "file_read", "executing"),
    done(11, "multi-1-0", "file_read"),
    ev("run.failed.v1", { attempt: n, error: "runtime: too many consecutive failed tool turns: 2 turns" }, at + 12),
  ];
}

const answer = "I'll draft the plan in the scratchpad first.\n\nThe draft is there. Reading it back with everything else in the folder.";

test("each try after a failed one writes the answer afresh, and the failed try keeps its words and steps", () => {
  const f = follow({ id: "r1", agent: "lead" });
  f.apply(ev("run.accepted.v1", {}, 0));
  for (const e of [...attempt(1), ...attempt(2)]) f.apply(e);
  // The second try is under way, said once: not appended to the first.
  let turn = f.apply(ev("run.resumed.v1", { attempt: 3 }, 300));
  assert.equal(turn.status, "working");
  assert.equal(turn.text, "");
  assert.deepEqual(turn.tasks, []);
  assert.deepEqual(turn.tries?.map((t) => [t.attempt, t.text, t.tasks?.map((s) => `${s.title}:${s.status}`)]), [
    [1, answer, ["File write:error", "File read:error", "File list:error"]],
    [2, answer, ["File write:error", "File read:error", "File list:error"]],
  ]);
  // A step the next try calls with the failed try's id starts again, not failed.
  turn = f.apply(ev("run.delta.text.v1", { text: "I'll draft the plan in the scratchpad first." }, 301));
  turn = f.apply(ev("run.delta.tool.call.v1", { id: "multi-0-0", name: "file_write", phase: "requested" }, 302));
  assert.equal(turn.text, "I'll draft the plan in the scratchpad first.");
  assert.deepEqual(turn.tasks.map((t) => [t.id, t.status]), [["multi-0-0", "in_progress"]]);
});

test("a run whose every try failed ends from its record showing the last try, with each try's error", () => {
  const f = follow({ id: "r1", agent: "lead" });
  f.apply(ev("run.accepted.v1", {}, 0));
  for (let n = 1; n <= RUN_TRIES; n++) for (const e of attempt(n)) f.apply(e);
  // The engine's last failure is not terminal: the ledger ends the run.
  let turn = f.turn;
  assert.equal(turn.status, "working");
  assert.equal(turn.tries?.length, RUN_TRIES);
  turn = f.settle({
    id: "r1",
    tenant: "acme",
    agent: "lead",
    rev: 1,
    origin: "api",
    text: "Write a plan",
    root: "r1",
    depth: 0,
    thread: "s_1",
    lease: 0,
    granted: 0,
    calls: 0,
    status: "failed",
    error: "durable: max attempts exhausted: runtime: too many consecutive failed tool turns: 2 turns",
    created_at: "2026-10-09T00:00:00Z",
    updated_at: "2026-10-09T00:00:05Z",
  });
  assert.equal(turn.status, "failed");
  // The answer is the last try's, once; the earlier tries keep theirs.
  assert.equal(turn.text, answer);
  assert.equal(turn.tasks.length, 3);
  assert.equal(turn.tries?.length, RUN_TRIES);
  assert.equal(turn.tries?.at(-1)?.text, undefined);
  assert.ok(turn.tries?.slice(0, -1).every((t) => t.text === answer && t.tasks?.length === 3));
  assert.ok(turn.tries?.every((t) => t.error === "runtime: too many consecutive failed tool turns: 2 turns"));
});

test("a terminal failure leaves the failed try's words as the answer", () => {
  const f = follow({ id: "r1", agent: "lead" });
  f.apply(ev("run.accepted.v1", {}, 0));
  for (const e of attempt(1).slice(0, -1)) f.apply(e);
  const turn = f.apply(ev("run.failed.v1", { attempt: 1, terminal: true, error: "non-retryable" }, 50));
  assert.equal(turn.status, "failed");
  assert.equal(turn.text, answer);
  assert.deepEqual(turn.tries, [{ attempt: 1, at: "2026-10-09T00:00:00Z", error: "non-retryable" }]);
});

test("a try that fails closes what it was writing and publishing, and starts the next try's answer over", () => {
  const to = adapter({ writing: true });
  to(ev("run.delta.text.v1", { text: "Half" }, 1));
  to(ev("run.delta.tool.call.v1", { id: "t1", name: "file_write", phase: "requested", arguments_bytes: 2048 }, 2));
  to(ev("run.delta.tool.call.v1", { id: "p1", name: "publish_artifact", phase: "requested" }, 3));
  const out = to(ev("run.failed.v1", { attempt: 1, error: "timeout" }, 4));
  assert.deepEqual(out.map((e) => e.type), ["task.upserted", "attachment.upserted", "try.failed"]);
  const sized = out[0];
  assert.ok(sized?.type === "task.upserted" && sized.task.writtenBytes === undefined);
  const card = out[1];
  assert.ok(card?.type === "attachment.upserted" && card.attachment.type === "artifact" && card.attachment.phase === "failed");
  // The next try's first words are the start of its answer again.
  assert.deepEqual(to(ev("run.resumed.v1", { attempt: 2 }, 5)).map((e) => e.type), ["try.started", "activity"]);
  assert.deepEqual(to(ev("run.delta.text.v1", { text: "Half" }, 6)).map((e) => e.type), ["activity", "text.delta"]);
  // A try that says something of its own is told its completion as it
  // streamed it: the completion does not repeat it.
  const again = adapter();
  again(ev("run.delta.text.v1", { text: "Half" }, 1));
  again(ev("run.failed.v1", { attempt: 1, error: "timeout" }, 2));
  again(ev("run.delta.text.v1", { text: "Whole" }, 3));
  assert.deepEqual(again(ev("run.completed.v1", { text: "Whole" }, 4)).map((e) => e.type), ["turn.completed"]);
});

test("a try that replays a failed one's finished work brings back what that try said and did", () => {
  // The agent finished and the try failed after it (committing its outcome):
  // the next try replays the agent without publishing anything again.
  const f = follow({ id: "r1", agent: "lead" }, { writing: true });
  f.apply(ev("run.accepted.v1", {}, 0));
  f.apply(ev("run.started.v1", { attempt: 1 }, 1));
  f.apply(ev("run.delta.text.v1", { text: "Opened the pull request." }, 2));
  f.apply(ev("run.delta.tool.call.v1", { id: "c1", name: "github_create_pull_request", phase: "executing" }, 3));
  f.apply(ev("run.delta.tool.done.v1", { id: "c1", name: "github_create_pull_request", result: "https://github.com/acme/app/pull/7" }, 4));
  f.apply(ev("run.failed.v1", { attempt: 1, error: "state: commit outcome: connection reset" }, 5));
  let turn = f.apply(ev("run.resumed.v1", { attempt: 2 }, 6));
  assert.equal(turn.text, "");
  turn = f.apply(ev("run.completed.v1", { text: "Opened the pull request." }, 7));
  assert.equal(turn.status, "done");
  // Its words once, and its step where it was taken.
  assert.equal(turn.text, "Opened the pull request.");
  assert.deepEqual(turn.tasks.map((t) => [t.id, t.status]), [["c1", "complete"]]);
  // The failed try keeps its error, and nothing it said is said twice.
  assert.deepEqual(turn.tries, [{ attempt: 1, at: "2026-10-09T00:00:00Z", error: "state: commit outcome: connection reset" }]);
});

test("a replay after a try that replayed and failed again brings back the try that did the work", () => {
  const f = follow({ id: "r1", agent: "lead" });
  f.apply(ev("run.accepted.v1", {}, 0));
  f.apply(ev("run.started.v1", { attempt: 1 }, 1));
  f.apply(ev("run.delta.text.v1", { text: "Done." }, 2));
  f.apply(ev("run.delta.tool.call.v1", { id: "c1", name: "file_write", phase: "executing" }, 3));
  f.apply(ev("run.delta.tool.done.v1", { id: "c1", name: "file_write", result: "ok" }, 4));
  f.apply(ev("run.failed.v1", { attempt: 1, error: "reset" }, 5));
  f.apply(ev("run.resumed.v1", { attempt: 2 }, 6));
  f.apply(ev("run.failed.v1", { attempt: 2, error: "reset again" }, 7));
  f.apply(ev("run.resumed.v1", { attempt: 3 }, 8));
  const turn = f.apply(ev("run.completed.v1", { text: "Done." }, 9));
  assert.equal(turn.text, "Done.");
  assert.deepEqual(turn.tasks.map((t) => [t.id, t.status]), [["c1", "complete"]]);
  assert.deepEqual(turn.tries?.map((t) => [t.attempt, t.text, t.tasks]), [
    [1, undefined, undefined],
    [2, undefined, undefined],
  ]);
});

test("a replayed try whose failed one said no words is told the completion's words", () => {
  const to = adapter();
  to(ev("run.delta.tool.call.v1", { id: "c1", name: "file_write", phase: "executing" }, 1));
  to(ev("run.delta.tool.done.v1", { id: "c1", name: "file_write", result: "ok" }, 2));
  to(ev("run.failed.v1", { attempt: 1, error: "reset" }, 3));
  to(ev("run.resumed.v1", { attempt: 2 }, 4));
  const done = to(ev("run.completed.v1", { text: "Wrote it." }, 5));
  assert.deepEqual(done.map((e) => e.type), ["try.replayed", "text.delta", "turn.completed"]);
  // A try that says anything of its own is not a replay.
  const fresh = adapter();
  fresh(ev("run.delta.text.v1", { text: "Half" }, 1));
  fresh(ev("run.failed.v1", { attempt: 1, error: "timeout" }, 2));
  fresh(ev("run.delta.thinking.v1", { text: "Again." }, 3));
  assert.deepEqual(fresh(ev("run.completed.v1", { text: "Whole" }, 4)).map((e) => e.type), ["text.delta", "turn.completed"]);
});

test("a terminal failure while a step is being written keeps the try's words and steps as the answer", () => {
  // The console follows a run with what each call has written so far.
  const f = follow({ id: "r1", agent: "lead" }, { writing: true });
  f.apply(ev("run.accepted.v1", {}, 0));
  f.apply(ev("run.started.v1", { attempt: 1 }, 1));
  f.apply(ev("run.delta.text.v1", { text: "Drafting the plan." }, 2));
  f.apply(ev("run.delta.tool.call.v1", { id: "w1", name: "file_write", phase: "requested" }, 3));
  f.apply(ev("run.delta.tool.call.v1", { id: "w1", name: "file_write", phase: "requested", arguments_bytes: 4096 }, 4));
  const turn = f.apply(ev("run.failed.v1", { attempt: 1, terminal: true, error: "output limit" }, 5));
  assert.equal(turn.status, "failed");
  assert.equal(turn.text, "Drafting the plan.");
  assert.deepEqual(turn.tasks.map((t) => [t.id, t.writtenBytes]), [["w1", undefined]]);
  assert.deepEqual(turn.tries, [{ attempt: 1, at: "2026-10-09T00:00:00Z", error: "output limit" }]);
  // On a later try, after one that failed and was tried again, the same.
  const g = follow({ id: "r1", agent: "lead" }, { writing: true });
  g.apply(ev("run.accepted.v1", {}, 0));
  g.apply(ev("run.started.v1", { attempt: 1 }, 1));
  g.apply(ev("run.delta.text.v1", { text: "One." }, 2));
  g.apply(ev("run.failed.v1", { attempt: 1, error: "boom" }, 3));
  g.apply(ev("run.resumed.v1", { attempt: 2 }, 4));
  g.apply(ev("run.delta.text.v1", { text: "Two." }, 5));
  g.apply(ev("run.delta.tool.call.v1", { id: "w1", name: "file_write", phase: "requested", arguments_bytes: 10 }, 6));
  const later = g.apply(ev("run.failed.v1", { attempt: 2, terminal: true, error: "output limit" }, 7));
  assert.equal(later.text, "Two.");
  assert.deepEqual(later.tasks.map((t) => t.id), ["w1"]);
  assert.deepEqual(later.tries?.map((t) => [t.attempt, t.text]), [
    [1, "One."],
    [2, undefined],
  ]);
});

test("a run stopped before the try after a failed one said anything keeps the failed try's words once", () => {
  const f = follow({ id: "r1", agent: "lead" });
  f.apply(ev("run.accepted.v1", {}, 0));
  f.apply(ev("run.started.v1", { attempt: 1 }, 1));
  f.apply(ev("run.delta.text.v1", { text: "Partial words." }, 2));
  f.apply(ev("run.failed.v1", { attempt: 1, error: "boom" }, 3));
  const turn = f.apply(ev("run.stopped.v1", { text: "Partial words." }, 4));
  assert.equal(turn.status, "stopped");
  assert.equal(turn.text, "Partial words.");
  assert.deepEqual(turn.tries, [{ attempt: 1, at: "2026-10-09T00:00:00Z", error: "boom" }]);
});

test("a tool call keeps its name when the done event omits it", () => {
  const to = adapter();
  to(ev("run.delta.tool.call.v1", { id: "t1", name: "github.comment", phase: "requested" }));
  const done = to(ev("run.delta.tool.done.v1", { id: "t1", result: "ok" })).find((e) => e.type === "task.upserted");
  assert.equal(done?.type, "task.upserted");
  if (done?.type === "task.upserted") {
    assert.equal(done.task.title, "GitHub comment");
    assert.equal(done.task.status, "complete");
  }
});

test("a tool's title spells brands and short words their own way", () => {
  const titleOf = (name: string) => {
    const event = adapter()(ev("run.delta.tool.call.v1", { id: "t1", name, phase: "requested" })).find((e) => e.type === "task.upserted");
    return event?.type === "task.upserted" ? event.task.title : undefined;
  };
  assert.equal(titleOf("github_search"), "GitHub search");
  assert.equal(titleOf("github.read-context"), "GitHub read context");
  assert.equal(titleOf("slack_post_message"), "Slack post message");
  assert.equal(titleOf("catalog_query"), "Catalog query");
  assert.equal(titleOf("open_pr"), "Open PR");
  assert.equal(titleOf("file_read"), "File read");
});

test("tool detail keeps bounded arguments and measures execution rather than approval time", () => {
  const to = adapter();
  to(ev("run.delta.tool.call.v1", { id: "t1", name: "search", phase: "requested" }));
  to({ ...ev("run.delta.tool.call.v1", { id: "t1", name: "search", phase: "executing", arguments: { q: "launch" } }), time: "2026-10-09T00:01:00Z" });
  const done = to({ ...ev("run.delta.tool.done.v1", { id: "t1", result: "No conflicts found" }), time: "2026-10-09T00:01:01.500Z" }).find((e) => e.type === "task.upserted");
  assert.equal(done?.type, "task.upserted");
  if (done?.type === "task.upserted") {
    assert.equal(done.task.input, '{\n  "q": "launch"\n}');
    assert.equal(done.task.durationMs, 1500);
    // When it started running, so a surface can count while it runs.
    assert.equal(done.task.startedAt, "2026-10-09T00:01:00.000Z");
  }
  const big = to(ev("run.delta.tool.call.v1", { id: "t2", name: "read", arguments: { text: "a".repeat(50_000) } })).find((e) => e.type === "task.upserted");
  if (big?.type === "task.upserted") assert.equal(big.task.input?.length, 32_000);
});

test("parked means waiting, which must not animate", () => {
  assert.deepEqual(adapter()(ev("run.parked.v1", { reason: "approval" })), [
    { type: "activity", activity: "waiting" },
  ]);
});

test("the orb is told what kind of work a tool call is", () => {
  const activity = (name: string) => {
    const [first] = adapter()(ev("run.delta.tool.call.v1", { id: "t", name, phase: "requested" }));
    return first?.type === "activity" ? first.activity : undefined;
  };
  assert.equal(activity("knowledge.search"), "searching");
  assert.equal(activity("delegate_helper"), "delegating");
  assert.equal(activity("github.comment"), "calling");
});

test("a call to another agent is that agent, not a tool", () => {
  const to = adapter();
  const [doing, started] = to(ev("run.delta.tool.call.v1", { id: "t1", name: "tag_helper", phase: "requested" }));
  assert.deepEqual(doing, { type: "activity", activity: "delegating" });
  assert.equal(started?.type, "task.upserted");
  if (started?.type === "task.upserted") {
    assert.equal(started.task.title, "helper");
    assert.equal(started.task.subagent?.name, "helper");
  }
  const done = to(ev("run.delta.tool.done.v1", { id: "t1", result: "Three tests fail." })).find((e) => e.type === "task.upserted");
  if (done?.type === "task.upserted") {
    assert.equal(done.task.status, "complete");
    assert.deepEqual(done.task.subagent, { name: "helper", runId: undefined, summary: "Result returned to caller", hue: undefined });
  }
  const [, tinted] = adapter({ hue: () => 210 })(ev("run.delta.tool.call.v1", { id: "t3", name: "tag_helper" }));
  if (tinted?.type === "task.upserted") {
    assert.equal(tinted.task.subagent?.hue, 210);
  }
  // An ordinary tool is still a tool.
  const plain = to(ev("run.delta.tool.call.v1", { id: "t2", name: "github.comment" })).find((e) => e.type === "task.upserted");
  assert.equal(plain?.type === "task.upserted" && plain.task.subagent, undefined);
});

test("a published file is one card that goes from generating to ready", () => {
  const to = adapter();
  const opened = to(ev("run.delta.tool.call.v1", { id: "t1", name: "publish_artifact" })).find((e) => e.type === "attachment.upserted");
  assert.equal(opened?.type === "attachment.upserted" && opened.attachment.type === "artifact" && opened.attachment.phase, "generating");
  const [ready] = to(
    ev("run.action.taken.v1", {
      name: "publish_artifact",
      data: { id: "art-7", title: "report.md", kind: "document", mime: "text/markdown", size: 19, version: 2, preview: "# Q3" },
    }),
  );
  assert.deepEqual(ready, {
    type: "attachment.upserted",
    attachment: {
      type: "artifact",
      id: "t1",
      title: "report.md",
      artifactId: "art-7",
      kind: "document",
      phase: "ready",
      mimeType: "text/markdown",
      sizeBytes: 19,
      version: 2,
      url: "/api/v1/artifacts/art-7/content?inline=1",
      downloadUrl: "/api/v1/artifacts/art-7/content",
      description: undefined,
      previewText: "# Q3",
    },
  });
});

test("a step says how much of its call the model has written, until the call runs", () => {
  const stepOf = (events: ReturnType<ReturnType<typeof adapter>>) => {
    const upsert = events.find((e) => e.type === "task.upserted");
    return upsert?.type === "task.upserted" ? upsert.task : undefined;
  };
  const to = adapter({ writing: true });
  assert.equal(stepOf(to(ev("run.delta.tool.call.v1", { id: "t1", name: "file_write", phase: "requested" }, 1)))?.writtenBytes, undefined);
  assert.equal(stepOf(to(ev("run.delta.tool.call.v1", { id: "t1", name: "file_write", phase: "requested", arguments_bytes: 1024 }, 2)))?.writtenBytes, 1024);
  assert.equal(stepOf(to(ev("run.delta.tool.call.v1", { id: "t1", name: "file_write", phase: "requested", arguments_bytes: 3072 }, 3)))?.writtenBytes, 3072);
  // The call runs: its arguments are whole, and their size is no longer progress.
  const running = stepOf(to(ev("run.delta.tool.call.v1", { id: "t1", name: "file_write", phase: "executing", arguments_bytes: 9000 }, 4)));
  assert.equal(running?.writtenBytes, undefined);
  assert.equal(stepOf(to(ev("run.delta.tool.done.v1", { id: "t1", name: "file_write", result: "ok" }, 5)))?.writtenBytes, undefined);
  // A surface that did not ask for it, such as a Slack message, is told the
  // call once and nothing as it grows: a step sent again unchanged is an edit.
  const quiet = adapter();
  assert.equal(quiet(ev("run.delta.tool.call.v1", { id: "t1", name: "file_write", phase: "requested" }, 1)).length, 2);
  assert.deepEqual(quiet(ev("run.delta.tool.call.v1", { id: "t1", name: "file_write", phase: "requested", arguments_bytes: 2048 }, 2)), []);
  assert.equal(stepOf(quiet(ev("run.delta.tool.call.v1", { id: "t1", name: "file_write", phase: "executing", arguments: { path: "a.md" } }, 3)))?.writtenBytes, undefined);
});

test("a run accepted again starts with no call being written: its end adds no step back", () => {
  const to = adapter({ writing: true });
  to(ev("run.delta.tool.call.v1", { id: "t1", name: "file_write", phase: "requested" }, 1));
  to(ev("run.delta.tool.call.v1", { id: "t1", name: "file_write", phase: "requested", arguments_bytes: 2048 }, 2));
  to(ev("run.accepted.v1", {}, 3));
  assert.equal(to(ev("run.completed.v1", { text: "done" }, 4)).some((e) => e.type === "task.upserted"), false);
});

test("a run that ends while a call is still being written takes the size off its step", () => {
  for (const [type, data] of [
    ["run.stopped.v1", {}],
    ["run.failed.v1", { terminal: true, error: "boom" }],
    ["run.completed.v1", { text: "done" }],
  ] as const) {
    const to = adapter({ writing: true });
    to(ev("run.delta.tool.call.v1", { id: "t1", name: "file_write", phase: "requested" }, 1));
    to(ev("run.delta.tool.call.v1", { id: "t1", name: "file_write", phase: "requested", arguments_bytes: 3072 }, 2));
    const cleared = to(ev(type, data, 3)).find((e) => e.type === "task.upserted");
    assert.ok(cleared?.type === "task.upserted", type);
    assert.equal(cleared.task.id, "t1");
    assert.equal(cleared.task.writtenBytes, undefined, type);
  }
});

test("each publish in a run keeps its own card, however many times its call is reported", () => {
  const to = adapter();
  const cards = new Map<string, { title: string; phase: string }>();
  const feed = (type: string, data: unknown, seq: number) => {
    for (const e of to(ev(type, data, seq)))
      if (e.type === "attachment.upserted" && e.attachment.type === "artifact")
        cards.set(e.attachment.id, { title: e.attachment.title, phase: e.attachment.phase });
  };
  const file = (id: string, title: string) => ({ id, title, kind: "document", mime: "text/markdown", size: 9, version: 1 });
  // A call is reported when the model starts it and again when it runs.
  feed("run.delta.tool.call.v1", { id: "t1", name: "publish_artifact", phase: "requested" }, 1);
  feed("run.delta.tool.call.v1", { id: "t1", name: "publish_artifact", phase: "executing" }, 2);
  feed("run.action.taken.v1", { name: "publish_artifact", data: file("art-1", "first.md") }, 3);
  feed("run.delta.tool.call.v1", { id: "t2", name: "publish_artifact", phase: "requested" }, 4);
  feed("run.delta.tool.call.v1", { id: "t2", name: "publish_artifact", phase: "executing" }, 5);
  feed("run.action.taken.v1", { name: "publish_artifact", summary: "second.md", error: "platform: refused" }, 6);
  assert.deepEqual([...cards], [
    ["t1", { title: "first.md", phase: "ready" }],
    ["t2", { title: "second.md", phase: "failed" }],
  ]);
});

test("a publish that is refused shows a failed file with the reason", () => {
  const to = adapter();
  to(ev("run.delta.tool.call.v1", { id: "t1", name: "publish_artifact" }));
  const [failed] = to(ev("run.action.taken.v1", { name: "publish_artifact", summary: "report.md", error: "platform: storage limit reached: the workspace is full" }));
  assert.equal(failed?.type, "attachment.upserted");
  if (failed?.type === "attachment.upserted" && failed.attachment.type === "artifact") {
    assert.equal(failed.attachment.id, "t1");
    assert.equal(failed.attachment.phase, "failed");
    assert.match(failed.attachment.error ?? "", /storage limit/);
  }
  // Another connector's action is not a file.
  assert.deepEqual(to(ev("run.action.taken.v1", { name: "jira_transition" })), []);
});

test("a call to another agent learns which run it started", () => {
  const to = adapter();
  to(ev("run.delta.tool.call.v1", { id: "t1", name: "tag_helper" }));
  const [named] = to(ev("run.action.taken.v1", { name: "tag_helper", data: { run: "run-9", agent: "helper", lifecycle: "attached" } }));
  assert.equal(named?.type, "task.upserted");
  if (named?.type === "task.upserted") {
    assert.equal(named.task.id, "t1");
    assert.equal(named.task.subagent?.runId, "run-9");
    // As the platform started it: this run ends with its caller.
    assert.equal(named.task.subagent?.lifecycle, "attached");
    assert.equal(named.task.status, "in_progress");
  }
  // The run is still known when the answer comes back.
  const done = to(ev("run.delta.tool.done.v1", { id: "t1", result: "Three tests fail." })).find((e) => e.type === "task.upserted");
  if (done?.type === "task.upserted") {
    assert.equal(done.task.status, "complete");
    assert.equal(done.task.subagent?.runId, "run-9");
    assert.equal(done.task.subagent?.summary, "Result returned to caller");
  }
});

test("work handed on without waiting is drawn as the agent it went to", () => {
  // A background agent call, and delegate_task on a run recorded before it.
  for (const name of ["agent", "delegate_task"]) {
    const to = adapter();
    const first = to(ev("run.delta.tool.call.v1", { id: "t1", name })).find((e) => e.type === "task.upserted");
    assert.equal(first?.type === "task.upserted" && first.task.subagent, undefined);
    const [named] = to(ev("run.action.taken.v1", { name, data: { run: "run-4", agent: "worker", tool_call_id: "t1", lifecycle: "delegated" } }));
    if (named?.type === "task.upserted") {
      assert.equal(named.task.title, "worker");
      // Delegated, as the platform said: its run works on whatever becomes of its caller.
      assert.deepEqual(named.task.subagent, { name: "worker", runId: "run-4", lifecycle: "delegated", summary: "Background work. Open Activity.", hue: undefined });
    } else {
      assert.fail("no task for the run that was started");
    }
  }
});


test("a helper result is kept for inspection without repeating the parent answer", () => {
  const to = adapter();
  to(ev("run.delta.tool.call.v1", { id: "call-1", name: "call_agent" }));
  to(ev("run.action.taken.v1", { name: "call_agent", data: { run: "helper-run", agent: "researcher", lifecycle: "attached" } }));
  const result = "The complete helper result that the parent may incorporate.";
  const done = to(ev("run.delta.tool.done.v1", { id: "call-1", result })).find((e) => e.type === "task.upserted");
  assert.equal(done?.type, "task.upserted");
  if (done?.type === "task.upserted") {
    assert.equal(done.task.output, result);
    assert.equal(done.task.subagent?.runId, "helper-run");
    assert.equal(done.task.subagent?.summary, "Result returned to caller");
    assert.notEqual(done.task.subagent?.summary, result);
  }
});


test("an agent call is shown as the agent it called, as call_agent was", () => {
  const to = adapter();
  to(ev("run.delta.tool.call.v1", { id: "call-1", name: "agent", input: '{"agent":"researcher","title":"Look into it","brief":"Find the cause."}' }));
  to(ev("run.action.taken.v1", { name: "agent", data: { run: "helper-run", agent: "researcher", tool_call_id: "call-1", lifecycle: "attached" } }));
  const done = to(ev("run.delta.tool.done.v1", { id: "call-1", result: "The cause is a stale cache." })).find((e) => e.type === "task.upserted");
  assert.equal(done?.type === "task.upserted" && done.task.subagent?.runId, "helper-run");
});

test("parallel helpers correlate by call ID even when they start out of order", () => {
  const to = adapter();
  for (const id of ["call-a", "call-b"]) {
    to(ev("run.delta.tool.call.v1", { id, name: "call_agent", phase: "requested" }));
    to(ev("run.delta.tool.call.v1", { id, name: "call_agent", phase: "executing" }));
  }
  const [b] = to(ev("run.action.taken.v1", { name: "call_agent", data: { run: "run-b", agent: "second", tool_call_id: "call-b", lifecycle: "attached" } }));
  const [a] = to(ev("run.action.taken.v1", { name: "call_agent", data: { run: "run-a", agent: "first", tool_call_id: "call-a", lifecycle: "attached" } }));
  assert.equal(b?.type === "task.upserted" && b.task.id, "call-b");
  assert.equal(b?.type === "task.upserted" && b.task.subagent?.runId, "run-b");
  assert.equal(a?.type === "task.upserted" && a.task.id, "call-a");
  assert.equal(a?.type === "task.upserted" && a.task.subagent?.runId, "run-a");
});

test("a surface that is not the platform's own origin places file links itself", () => {
  const published = ev("run.action.taken.v1", { name: "publish_artifact", data: { id: "art-7", title: "report.md", kind: "document", mime: "text/markdown", size: 19, version: 1 } });
  const [abs] = adapter({ href: (path) => `https://humagen.example.com${path}` })(published);
  assert.equal(abs?.type === "attachment.upserted" && abs.attachment.type === "artifact" && abs.attachment.downloadUrl, "https://humagen.example.com/api/v1/artifacts/art-7/content");
  const [none] = adapter({ href: () => undefined })(published);
  assert.equal(none?.type === "attachment.upserted" && none.attachment.type === "artifact" && none.attachment.url, undefined);
  assert.equal(none?.type === "attachment.upserted" && none.attachment.type === "artifact" && none.attachment.phase, "ready");
});

test("a stopped event ends the turn as stopped, confirmed", () => {
  const to = adapter();
  assert.deepEqual(to(ev("run.stopped.v1", { cause: "Stopped by dana" })), [
    { type: "turn.stopped" },
    { type: "stop.updated", stop: "confirmed" },
  ]);
});

test("trusted citation mode and retained-copy freshness survive the UI adapter", () => {
  const [event] = adapter()(
    ev("run.delta.citation.v1", {
      label: "[1]",
      index: 1,
      text: "Recorded passage",
      source: { document_title: "Runbook", source_uri: "https://example.com/runbook" },
      mode: "indexed",
      copy_at: "2026-10-20T12:00:00Z",
      refresh_failed: true,
    }),
  );
  assert.equal(event?.type, "citation.added");
  if (event?.type !== "citation.added") return;
  assert.deepEqual(
    {
      mode: event.citation.mode,
      copyAt: event.citation.copyAt,
      refreshFailed: event.citation.refreshFailed,
    },
    { mode: "indexed", copyAt: "2026-10-20T12:00:00Z", refreshFailed: true },
  );
});

test("legacy and malformed citation facts remain explicitly unproven", () => {
  for (const fields of [
    {},
    { mode: "hybrid", copy_at: "2026-10-20T12:00:00Z", refresh_failed: true },
    {
      source: {
        document_title: "Claims a live source",
        mode: "live",
        copy_at: "2026-10-20T12:00:00Z",
      },
    },
  ]) {
    const [event] = adapter()(
      ev("run.delta.citation.v1", {
        label: "[1]",
        index: 1,
        text: "Passage",
        source: { document_title: "Source" },
        ...fields,
      }),
    );
    assert.equal(event?.type, "citation.added");
    if (event?.type !== "citation.added") continue;
    assert.equal(event.citation.mode, undefined);
    assert.equal(event.citation.copyAt, undefined);
    assert.equal(event.citation.refreshFailed, undefined);
  }
  const [event] = adapter()(
    ev("run.delta.citation.v1", {
      label: "[1]",
      index: 1,
      text: "Passage",
      source: { document_title: "Source" },
      mode: "live",
      copy_at: "today",
      refresh_failed: "true",
    }),
  );
  if (event?.type !== "citation.added") return;
  assert.equal(event.citation.mode, "live");
  assert.equal(event.citation.copyAt, undefined);
  assert.equal(event.citation.refreshFailed, undefined);
});


test("provider credential failures preserve safe context without exposing a secret", () => {
  const failure = failureOf(
    "provider anthropic (model claude, status 401): API key sk-private is unauthorized",
    "r1",
  );
  assert.equal(failure.cause, "provider_credential");
  assert.equal(failure.retryable, false);
  assert.doesNotMatch(JSON.stringify(failure), /sk-private/);
  assert.equal(failure.detail, undefined);
  assert.equal(failure.message, defaultCopy.runFailure.because.provider_credential);
});

test("budget exhaustion is not retried blindly and a refused connection keeps its host out of every view", () => {
  const budget = failureOf("workspace spend limit reached", "r2");
  assert.equal(budget.cause, "budget");
  assert.equal(budget.retryable, false);
  const unavailable = failureOf("dial tcp private-host.internal:443: connection refused", "r3");
  assert.equal(unavailable.kind, "unavailable");
  assert.doesNotMatch(JSON.stringify(unavailable), /private-host/);
});

test("the engine's stop after failed steps is said in plain words, with Retry", () => {
  const failure = failureOf("agent run: too many consecutive failed tool turns: 2 turns", "r4");
  assert.equal(failure.kind, "tool_error");
  assert.equal(failure.cause, "failed_steps");
  assert.doesNotMatch(failure.message, /consecutive|tool turns/);
  assert.equal(failure.detail, undefined);
});

const NO_PROVIDER =
  'durable: max attempts exhausted: runtime: run r1: agent "github-reviewer" version 1.0.0: platform: model provider: @github-reviewer needs a model provider its models name (anthropic); an administrator enables one in Settings, under Model providers';

// The platform's error when a run's workspace settings could not be read
// while its model was chosen (internal/platform/models.go, pinned in
// TestARunWhoseSettingsCannotBeReadIsRetried), the last attempt's as the
// ledger wraps it, and one whose read failed with no word for its cause.
const SETTINGS_UNREAD =
  `durable: max attempts exhausted: runtime: run r1: agent "writer" version 1.0.0: platform: @writer: the workspace's settings could not be read to choose a model: platform: read settings: settings store unavailable`;
const SETTINGS_UNREAD_PLAIN =
  `durable: max attempts exhausted: runtime: run r1: agent "writer" version 1.0.0: platform: @writer: the workspace's settings could not be read to choose a model: platform: read settings: pq: relation is locked`;

test("settings that could not be read while a model was chosen are not said as a provider to enable, and offer Retry", () => {
  const unavailable = failureOf(SETTINGS_UNREAD, "r");
  assert.equal(unavailable.cause, "unavailable");
  assert.equal(unavailable.kind, "unavailable");
  assert.equal(isRetryable(unavailable), true);
  const plain = failureOf(SETTINGS_UNREAD_PLAIN, "r");
  assert.equal(plain.cause, "max_attempts");
  assert.equal(plain.kind, "internal");
  assert.equal(isRetryable(plain), true);
  for (const failure of [unavailable, plain])
    assert.notEqual(failure.message, defaultCopy.runFailure.because.no_model_provider);
});

test("a stream that only ended early is not read as the output limit, and keeps Retry", () => {
  const dropped = "native: agent \"writer\" version 1.0.0: response truncated: stream ended with open tool calls [c1]";
  assert.equal(failureCause(dropped), "unknown");
  assert.equal(isRetryable(failureOf(dropped, "r1")), true);
});

test("a run its model's output limit cut short does not offer Retry: the same request meets the same limit", () => {
  const cut = failureOf('native: agent "writer" version 1.0.0: response truncated (finish reason max_tokens)', "r1");
  assert.equal(isRetryable(cut), false);
  assert.equal(cut.message, defaultCopy.runFailure.because.output_limit);
});

test("each runtime error is read as its cause, the specific cause before the retry wrapper", () => {
  const cases: [string, FailureCause][] = [
    [NO_PROVIDER, "no_model_provider"],
    ["durable: max attempts exhausted: agent: max iterations reached", "max_iterations"],
    ["durable: max attempts exhausted", "max_attempts"],
    ['native: agent "humagen-writer" version 1.0.0: response truncated (finish reason max_tokens)', "output_limit"],
    ["response truncated (finish reason max_tokens): the output limit was reached before any answer was produced, after 4096 output tokens", "output_limit"],
    ["durable: max attempts exhausted: weird thing", "max_attempts"],
    ["session: access denied", "permission_denied"],
    ['sandbox: access denied by policy: user "a", op read, key "k"', "permission_denied"],
    ["mcptools: denied by grant", "permission_denied"],
    ["budget exceeded: spent $1.00 of $1.00 after 3 requests", "budget"],
    ["session: budget exceeded or not granted", "budget"],
    ["llm call exceeded timeout 30s: context deadline exceeded", "timeout"],
    ["connector: undeliverable: channel_not_found", "undeliverable"],
    ["provider: 429 too many requests", "rate_limited"],
    ["agent: step 2\nprovider: 529 overloaded", "unknown"],
  ];
  for (const [error, cause] of cases) {
    assert.equal(failureCause(error), cause, error);
    const failure = failureOf(error, "r");
    assert.equal(failure.cause, cause, error);
    assert.equal(failure.message, failureLine(error, cause), error);
  }
  assert.equal(failureCause(undefined), "unknown");
  assert.equal(failureOf(undefined, "r").detail, undefined);
});

test("a refusal by a tool or by the app the answer goes to is not said as the model provider's", () => {
  const cases: [string, FailureCause][] = [
    ["tool github_search: GET https://api.github.com/search: status 401: Bad credentials", "credential"],
    ["tool google_search: status 429: rate limit exceeded", "rate_limited"],
    ["connector: undeliverable: slack chat.postMessage: http 401 unauthorized", "undeliverable"],
    ["connector: undeliverable: slack: rate limited", "undeliverable"],
    ["status 401: unauthorized", "credential"],
    ["too many requests", "rate_limited"],
    // Named in passing, not in the runtime's form for a provider's error: said neutrally.
    ["Anthropic API key is unauthorized", "credential"],
    ["openai: status 429: rate limit exceeded", "rate_limited"],
    ["provider anthropic (model claude-sonnet, status 401): invalid x-api-key", "provider_credential"],
    ["provider openai (model gpt, status 429): rate limit exceeded", "provider_rate_limited"],
    ["provider gemini (model g): too many requests", "provider_rate_limited"],
    // The agent's handle and a tool's or server's name do not make it the model provider's.
    ['runtime: run r1: agent "openai-evals" version 1.0.0: mcp: linear: unauthorized', "credential"],
    ["mcp: google-drive: unauthorized", "credential"],
    ["mcp: google-calendar: status 429 too many requests", "rate_limited"],
    [
      'runtime: run r1: agent "connector-bot" version 1.0.0: provider anthropic: status 401: invalid x-api-key',
      "provider_credential",
    ],
    ["tool ask_model: provider openai: status 401: unauthorized", "credential"],
  ];
  for (const [error, cause] of cases) assert.equal(failureCause(error), cause, error);
  const words = defaultCopy.runFailure.because;
  for (const neutral of [words.credential, words.rate_limited])
    assert.doesNotMatch(neutral, /model provider/i);
});

test("a failure offers what it offered before it was said in plain words, but for a run with no model provider", () => {
  // Each error with the kind and retryability it had before causes were read.
  const before: [string, FailureKind, boolean][] = [
    ["sandbox: exec: egress: denied", "internal", true],
    ['sandbox: access denied by policy: user "a", op read, key "k"', "internal", true],
    ["session: access denied", "internal", true],
    ["tool deploy is denied by policy", "internal", true],
    ["bigquery: Access Denied: Table x", "internal", true],
    ["mcptools: denied by grant", "internal", true],
    ["agent: max iterations reached", "internal", true],
    ["durable: max attempts exhausted: agent: max iterations reached", "internal", true],
    ["connector: undeliverable: channel_not_found", "internal", true],
    ["connector: undeliverable: slack chat.postMessage: http 401 unauthorized", "forbidden", false],
    ["connector: undeliverable: slack: rate limited", "rate_limited", true],
    ["tool github_search: GET https://api.github.com/search: status 401: Bad credentials", "forbidden", false],
    ["Anthropic API key sk-private is unauthorized", "forbidden", false],
    ["anthropic: status 429: rate limit exceeded", "rate_limited", true],
    ["provider: 429 too many requests", "rate_limited", true],
    ["workspace spend limit reached", "forbidden", false],
    ["budget exceeded: spent $1.00 of $1.00 after 3 requests", "forbidden", false],
    ["session: budget exceeded or not granted", "forbidden", false],
    ["llm call exceeded timeout 30s: context deadline exceeded", "timeout", true],
    ["tool fetch: permission denied", "forbidden", false],
    ["github: status 403: forbidden", "forbidden", false],
    ["dial tcp private-host.internal:443: connection refused", "unavailable", true],
    ["upstream: status 503: service unavailable", "unavailable", true],
    ["agent run: too many consecutive failed tool turns: 2 turns", "tool_error", true],
    ["durable: max attempts exhausted", "internal", true],
    ["durable: max attempts exhausted: weird thing", "internal", true],
    ["agent: step 2\nprovider: 529 overloaded", "internal", true],
    ["", "internal", true],
  ];
  for (const [error, kind, retryable] of before) {
    const failure = failureOf(error, "r");
    assert.equal(failure.kind, kind, error);
    assert.equal(isRetryable(failure), retryable, error);
  }
  // The one change: nothing a person in the session does helps until an admin enables a provider.
  const none = failureOf(NO_PROVIDER, "r");
  assert.equal(none.kind, "forbidden");
  assert.equal(isRetryable(none), false);
});

test("the runtime's words are kept only for a failure no sentence explains", () => {
  assert.equal(
    failureOf("durable: max attempts exhausted: weird thing", "r").detail,
    "durable: max attempts exhausted: weird thing",
  );
  // Of an error on several lines, only the last: the cause, as it was shown before.
  assert.equal(failureOf("agent: step 2\nprovider: 529 overloaded", "r").detail, "provider: 529 overloaded");
  assert.equal(failureOf("boom: sk-abcd\nefgh1234567890 trailing", "r").detail, "efgh1234567890 trailing");
  const pem = [
    "sign: bad key:",
    "-----BEGIN PRIVATE KEY-----",
    "MIIEvQIBADANBgkqhkiG9w0BAQEFAASC",
    "-----END PRIVATE KEY-----",
    "stopped after 2 steps",
  ].join("\n");
  const shown = failureOf(pem, "r").detail ?? "";
  assert.equal(shown, "stopped after 2 steps");
  assert.doesNotMatch(shown, /PRIVATE KEY|MIIEvQ|bad key/);
  for (const error of [
    NO_PROVIDER,
    "session: access denied",
    "connector: undeliverable: channel_not_found",
    "dial tcp private-host.internal:443: connection refused",
    "llm call exceeded timeout 30s: context deadline exceeded",
    "workspace spend limit reached",
    "provider: 429 too many requests",
    "agent: max iterations reached",
    "Anthropic API key sk-private is unauthorized",
    "tool github_search: status 401: Bad credentials",
    // No sentence explains it, but it names where a credential is kept.
    "durable: max attempts exhausted: read secret reference op://vault/item",
  ])
    assert.equal(failureOf(error, "r").detail, undefined, error);
});

test("the runtime's words are shown without an address's sign-in or query, and without keys", () => {
  const shown = (error: string) => failureOf(error, "r").detail ?? "";
  assert.equal(
    shown("fetch https://dana:hunter2@files.example.test/a/b?sig=abc123&x=1 failed"),
    "fetch https://files.example.test/a/b failed",
  );
  assert.equal(
    shown("read https://files.example.test/data/part-0.parquet?X-Sig=abc: status 500"),
    "read https://files.example.test/data/part-0.parquet: status 500",
  );
  assert.equal(
    shown("postgres://svc:pw@db.example.test:5432/app: broken pipe"),
    "postgres://db.example.test:5432/app: broken pipe",
  );
  assert.equal(shown("header Authorization: Bearer abc.DEF-123_x sent"), "header Authorization: Bearer [hidden] sent");
  assert.equal(shown("sent Bearer abc.DEF-123_x and stopped"), "sent Bearer [hidden] and stopped");
  assert.equal(shown("request with token=s3cr3tvalue&x failed"), "request with token=[hidden]&x failed");
  assert.equal(shown('body {"password": "hunter2"} refused'), 'body {"password": [hidden]} refused');
  for (const key of ["sk-live1234567890", "xoxb-1234-abcdefgh", "ghp_abcdefghijklmnop", "eyJhbGciOiJIUzI1NiJ9.e30.abc"])
    assert.doesNotMatch(shown(`step failed with ${key} in the reply`), new RegExp(key.slice(0, 12)), key);
  assert.equal(
    shown("digest 0123456789abcdef0123456789abcdef0123456789abcdef did not match"),
    "digest [hidden] did not match",
  );
  // A run's id and ordinary words stay.
  assert.equal(
    shown("runtime: run r3d7fe6e5c2d3b2698248154ad1592982: weird thing"),
    "runtime: run r3d7fe6e5c2d3b2698248154ad1592982: weird thing",
  );
});

test("a publish that fails before it reports does not stay generating", () => {
  const to = adapter();
  to(ev("run.delta.tool.call.v1", { id: "t1", name: "publish_artifact" }));
  const closed = to(ev("run.delta.tool.done.v1", { id: "t1", name: "publish_artifact", error: "invalid arguments\nno such file: report.md" })).find((e) => e.type === "attachment.upserted");
  assert.ok(closed?.type === "attachment.upserted" && closed.attachment.type === "artifact");
  assert.equal(closed.attachment.id, "t1");
  assert.equal(closed.attachment.phase, "failed");
  assert.equal(closed.attachment.error, "no such file: report.md");
  // Nothing is left open for the run's end to close a second time.
  assert.deepEqual(to(ev("run.failed.v1", { terminal: true, error: "boom" })).map((e) => e.type), ["turn.failed"]);
});

test("a publish still open when the run fails is closed with it", () => {
  const to = adapter();
  to(ev("run.delta.tool.call.v1", { id: "t1", name: "publish_artifact" }));
  const [closed, failed] = to(ev("run.failed.v1", { terminal: true, error: "boom" }));
  assert.ok(closed?.type === "attachment.upserted" && closed.attachment.type === "artifact");
  assert.equal(closed.attachment.phase, "failed");
  assert.equal(failed?.type, "turn.failed");
});

test("what failed is one plain line from the real error, and every try is said only behind it", () => {
  const exhausted = (inner: string) =>
    `durable: max attempts exhausted: runtime: run r1: agent "humagen" version 1.0.0: ${inner}`;
  const lines: [string, FailureCause, string][] = [
    [exhausted("provider call failed: data guard: request withheld by policy: chat request exceeds 65536 bytes"), "data_guard", defaultCopy.runFailure.line.dataGuardSize],
    [exhausted("provider call failed: data guard: request withheld by policy"), "data_guard", defaultCopy.runFailure.because.data_guard],
    [
      exhausted(
        "provider openai: data guard: request withheld by policy\nprovider anthropic: data guard: request withheld by policy",
      ),
      "data_guard",
      "The data guard withheld the request to OpenAI and Anthropic.",
    ],
    [
      exhausted(
        'provider anthropic (model claude-nope, status 404): POST "https://api.anthropic.com/v1/messages": 404 Not Found {"type":"not_found_error","message":"model: claude-nope"}',
      ),
      "provider_error",
      "Anthropic has no model named claude-nope.",
    ],
    [
      exhausted("provider openai (model gpt, status 400): invalid request"),
      "provider_error",
      "OpenAI answered with an error (400).",
    ],
    [
      exhausted("provider google (model g): context deadline exceeded"),
      "provider_timeout",
      "Google did not answer in time.",
    ],
    [exhausted("sandbox: task t1: instance exited 137"), "sandbox", defaultCopy.runFailure.because.sandbox],
    [
      exhausted("checkouts: the commit is larger than a tenant's share of the cache"),
      "checkout",
      defaultCopy.runFailure.because.checkout,
    ],
    [
      exhausted("tool github.create_issue: the call was refused by its server"),
      "refused_tool",
      "The GitHub create issue tool refused its call.",
    ],
    [
      exhausted("github_read_context failed: GitHub is not connected for the person this run acts for"),
      "missing_connection",
      "GitHub is not connected for the person it acts for.",
    ],
    [exhausted("strange: the queue said no"), "max_attempts", "It stopped on an error: strange: the queue said no."],
    ["durable: max attempts exhausted", "max_attempts", "It failed on every try."],
  ];
  for (const [error, cause, line] of lines) {
    assert.equal(failureCause(error), cause, error);
    assert.equal(failureOf(error, "r").message, line, error);
  }
  // A key or a credential path never reaches the line or a try.
  const leaky = exhausted("strange: token=sk-abcdefghijklmnop at op://Vault/item/key");
  assert.doesNotMatch(failureOf(leaky, "r").message, /sk-abc|op:\/\/Vault/);
  assert.doesNotMatch(tryOf(1, undefined, leaky).error, /sk-abc|op:\/\/Vault/);
  // A try keeps the runtime's own words for the cause, without the engine's wrapper.
  assert.equal(
    tryOf(5, "2026-12-11T07:16:02Z", "durable: max attempts exhausted: runtime: x\nprovider anthropic: boom").error,
    "provider anthropic: boom",
  );
});

test("the data guard's reason is said, and Retry is offered only where it made no decision", () => {
  const exhausted = (inner: string) =>
    `durable: max attempts exhausted: runtime: run r1: agent "humagen" version 1.0.0: ${inner}`;
  // The errors as internal/dataguard writes them, behind the SDK's provider segment.
  const anthropic = (reason: string) =>
    exhausted(`provider anthropic (model claude-sonnet-5-5): Post "https://api.anthropic.com/v1/messages": ${reason}`);
  const line = defaultCopy.runFailure.line;
  const cases: [string, string, FailureKind, boolean][] = [
    [
      anthropic(
        "data guard: request withheld by policy: chat request exceeds 65536 bytes (it was 81234 bytes), more than the guard inspects at once, even with older tool results and messages shortened; start a new conversation or ask for less at once",
      ),
      line.dataGuardSize,
      "forbidden",
      false,
    ],
    [
      anthropic(
        "data guard: request withheld by policy: the guard's policy refused the request to api.anthropic.com: the project's policy does not list this model, or the request holds a secret, a tenant name, a restricted term or personal data the guard could not redact",
      ),
      line.dataGuardPolicy("Anthropic"),
      "forbidden",
      false,
    ],
    [
      anthropic(
        "data guard: request withheld by policy: the guard could not read the request to api.anthropic.com: it refuses images, documents, audio and files, encoded data such as long base64 text, more than 1024 separate text fields, and formats it does not know",
      ),
      line.dataGuardUnreadable("Anthropic"),
      "forbidden",
      false,
    ],
    [
      anthropic("data guard: request withheld by policy: the run has no project for the guard to check its request against"),
      line.dataGuardScope,
      "forbidden",
      false,
    ],
    [
      anthropic("data guard: no verified decision: the guard did not answer within 1m30s; a large request takes longer to inspect"),
      line.dataGuardTimeout("Anthropic"),
      "timeout",
      true,
    ],
    [
      anthropic("data guard: no verified decision: the guard could not be reached"),
      line.dataGuardUnchecked("Anthropic"),
      "unavailable",
      true,
    ],
    [
      anthropic("data guard: request withheld by policy: the run's project changed while the guard was deciding"),
      line.dataGuardProjectChanged,
      "unavailable",
      true,
    ],
    // An error from a server that gave no reason still reads as before.
    [exhausted("provider call failed: data guard: request withheld by policy"), defaultCopy.runFailure.because.data_guard, "forbidden", false],
  ];
  for (const [error, message, kind, retryable] of cases) {
    const failure = failureOf(error, "r");
    assert.equal(failure.cause, "data_guard", error);
    assert.equal(failure.message, message, error);
    assert.equal(failure.kind, kind, error);
    assert.equal(isRetryable(failure), retryable, error);
  }
  assert.match(line.dataGuardPolicy("Anthropic"), /^The data guard's policy kept the request from Anthropic\./);
});

test("a fallback chain's failure is said per model: a busy model wins over a guard refusal", () => {
  const exhausted = (inner: string) =>
    `durable: max attempts exhausted: runtime: run r1: agent "humagen" version 1.0.0: ${inner}`;
  const refused =
    'provider anthropic (model claude-sonnet-5-5): Post "https://api.anthropic.com/v1/messages": data guard: request withheld by policy: the guard\'s policy refused the request to api.anthropic.com';
  // The guard held Anthropic back and OpenAI was rate limited: a try later
  // can go to OpenAI, so the failure is the rate limit, with Retry.
  const busy = exhausted(`all 2 providers failed: ${refused}\nprovider openai (model gpt-5, status 429): rate limit exceeded`);
  const failure = failureOf(busy, "r");
  assert.equal(failure.cause, "provider_rate_limited");
  assert.equal(failure.kind, "rate_limited");
  assert.equal(isRetryable(failure), true);
  // OpenAI refused the request itself: only Anthropic is said to be held
  // back by the guard, and no Retry is offered.
  const invalid = exhausted(`all 2 providers failed: ${refused}\nprovider openai (model gpt-5, status 400): invalid request`);
  const held = failureOf(invalid, "r");
  assert.equal(held.cause, "data_guard");
  assert.equal(held.message, defaultCopy.runFailure.line.dataGuardPolicy("Anthropic"));
  assert.equal(isRetryable(held), false);
});

test("a fallback chain's timeout names only the model that did not answer", () => {
  const exhausted = (inner: string) =>
    `durable: max attempts exhausted: runtime: run r1: agent "humagen" version 1.0.0: ${inner}`;
  const refused =
    'provider anthropic (model claude-sonnet-5-5): Post "https://api.anthropic.com/v1/messages": data guard: request withheld by policy: the guard\'s policy refused the request to api.anthropic.com';
  const slow = exhausted(`all 2 providers failed: ${refused}\nprovider openai (model gpt-5): context deadline exceeded`);
  const failure = failureOf(slow, "r");
  assert.equal(failure.cause, "provider_timeout");
  assert.equal(failure.message, defaultCopy.runFailure.line.providerTimeout("OpenAI"));
});

test("a request over the guard's limits is said without claiming a cut", () => {
  const exhausted = (inner: string) =>
    `durable: max attempts exhausted: runtime: run r1: agent "humagen" version 1.0.0: ${inner}`;
  const uncut = failureOf(
    exhausted(
      "provider anthropic (model claude-sonnet-5-5): data guard: request withheld by policy: chat request exceeds 65536 bytes (it was 81234 bytes), more than the guard inspects at once; start a new conversation or ask for less at once",
    ),
    "r",
  );
  assert.equal(uncut.cause, "data_guard");
  assert.equal(uncut.message, defaultCopy.runFailure.line.dataGuardSize);
  assert.doesNotMatch(uncut.message, /shorten|cut|fold/i);
  const fields = failureOf(
    exhausted(
      "provider anthropic (model claude-sonnet-5-5): data guard: request withheld by policy: chat request has 1302 separate text fields, more than the 1024 the guard reads at once, even with the conversation shortened; start a new conversation or ask for less at once",
    ),
    "r",
  );
  assert.equal(fields.message, defaultCopy.runFailure.line.dataGuardFields);
  assert.equal(isRetryable(fields), false);
  const tools = failureOf(
    exhausted(
      "provider anthropic (model claude-sonnet-5-5): data guard: request withheld by policy: chat request has 1302 separate text fields, more than the 1024 the guard reads at once; the agent's instructions and tool definitions alone take 1210 of them, too many for a project the guard inspects with its model: give the agent fewer tools",
    ),
    "r",
  );
  assert.equal(tools.message, defaultCopy.runFailure.line.dataGuardTools);
  assert.equal(isRetryable(tools), false);
});

test("a turn whose model input was fitted to the data guard shows it as a step", () => {
  const to = adapter();
  const summary =
    "To keep the request under the data guard's 64 KiB limit, Humagen removed 3 earlier parts of the conversation. The model saw a note at each cut.";
  const out = to(ev("run.action.taken.v1", { name: "data_guard_fit", summary, data: { media: 0, removed: 3, shortened: 0 } }, 7));
  assert.deepEqual(out, [
    {
      type: "task.upserted",
      task: { id: "data_guard_fit-7", title: defaultCopy.guardFit.shortened, status: "complete", tool: "data_guard_fit", output: summary },
    },
  ]);
  const media = to(ev("run.action.taken.v1", { name: "data_guard_fit", summary: "Humagen left out 1 image.", data: { media: 1 } }, 8));
  assert.ok(media[0]?.type === "task.upserted" && media[0].task.title === defaultCopy.guardFit.media);
  const folded = to(ev("run.action.taken.v1", { name: "data_guard_fit", summary: "Humagen folded 40 earlier tool steps.", data: { folded: 40 } }, 9));
  assert.ok(folded[0]?.type === "task.upserted" && folded[0].task.title === defaultCopy.guardFit.shortened);
});

test("each failed try is said, and the turn fails only on the last", () => {
  const to = adapter();
  const failed = (attempt: number, terminal: boolean) =>
    to({
      type: "run.failed.v1",
      run: "r1",
      time: `2026-12-11T07:16:0${attempt}Z`,
      data: { attempt, error: `provider anthropic: boom ${attempt}`, terminal },
    } as RunEvent);
  const first = failed(1, false);
  assert.deepEqual(
    first.map((e) => e.type),
    ["try.failed"],
  );
  const last = failed(2, true);
  assert.deepEqual(
    last.map((e) => e.type),
    ["try.failed", "turn.failed"],
  );
  const tried = last[0];
  assert.ok(tried?.type === "try.failed" && tried.try.attempt === 2 && tried.try.error === "provider anthropic: boom 2");
  assert.equal(RUN_TRIES, 5);
});
