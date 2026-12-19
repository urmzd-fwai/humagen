import { describe, expect, it } from "vitest";
import { ActionId, decodeAction, encodeAction, FEEDBACK_CLEAR, type UiAction } from "./actions";
import { allTasks, emptyTurn, feedbackEvent, heldTry, reduce, replay } from "./events";
import { pendingApproval } from "./fixtures";

describe("reduce", () => {
  it("folds a stream into a turn", () => {
    const turn = replay([
      { type: "turn.started", turnId: "t", agent: { name: "A" } },
      { type: "task.upserted", task: { id: "x", title: "Search", status: "in_progress" } },
      { type: "text.delta", text: "Hello " },
      { type: "text.delta", text: "world" },
      { type: "task.upserted", task: { id: "x", title: "Search", status: "complete" } },
      { type: "turn.completed" },
    ]);
    expect(turn.text).toBe("Hello world");
    // The step keeps the place it started: before any of the answer.
    expect(turn.tasks).toEqual([{ id: "x", title: "Search", status: "complete", at: 0 }]);
    expect(turn.status).toBe("done");
  });

  it("keeps how long a finished turn worked", () => {
    const turn = replay([
      { type: "turn.started", turnId: "t", agent: { name: "A" } },
      { type: "turn.completed", durationMs: 32_000 },
    ]);
    expect(turn.durationMs).toBe(32_000);
    expect(replay([{ type: "turn.completed" }]).durationMs).toBeUndefined();
  });

  it("places each step where it happened in the answer", () => {
    const turn = replay([
      { type: "turn.started", turnId: "t", agent: { name: "A" } },
      { type: "text.delta", text: "Looking. " },
      { type: "task.upserted", task: { id: "a", title: "Read", status: "in_progress" } },
      { type: "text.delta", text: "Found it." },
      { type: "task.upserted", task: { id: "a", title: "Read", status: "complete" } },
      { type: "task.upserted", task: { id: "b", title: "Write", status: "complete" } },
    ]);
    expect(turn.tasks.map((t) => [t.id, t.at])).toEqual([
      ["a", 9],
      ["b", 18],
    ]);
  });

  it("waits while an interrupt is pending and resumes once resolved", () => {
    const started = { type: "turn.started", turnId: "t", agent: { name: "A" } } as const;
    const waiting = replay([started, { type: "interrupt.raised", interrupt: pendingApproval }]);
    expect(waiting.status).toBe("waiting");

    const resumed = replay([
      started,
      { type: "interrupt.raised", interrupt: pendingApproval },
      {
        type: "interrupt.resolved",
        interrupt: { ...pendingApproval, decision: { kind: "approved", by: "D", at: "now" } },
      },
    ]);
    expect(resumed.status).toBe("working");
    expect(resumed.interrupts).toHaveLength(1);
  });
});

describe("tries", () => {
  const start = { type: "turn.started", turnId: "t", agent: { name: "A" } } as const;
  const said = (text: string) => ({ type: "text.delta", text }) as const;
  const step = (id: string, status: "in_progress" | "error" | "complete") =>
    ({ type: "task.upserted", task: { id, title: id, status } }) as const;
  const failed = (attempt: number) =>
    ({ type: "try.failed", try: { attempt, error: "boom" } }) as const;

  it("starts each try after a failed one from where the failed try began", () => {
    const turn = replay([
      start,
      { type: "try.started" },
      { type: "reasoning.delta", text: "plan" },
      said("I'll draft the plan."),
      step("write", "error"),
      failed(1),
      { type: "try.started" },
      said("I'll draft the plan."),
      step("write", "in_progress"),
    ]);
    // The answer is the try under way's, once.
    expect(turn.text).toBe("I'll draft the plan.");
    expect(turn.tasks.map((t) => [t.id, t.status, t.at])).toEqual([["write", "in_progress", 20]]);
    expect(turn.thoughts).toEqual([]);
    // The failed try keeps what it said and did.
    expect(turn.tries).toEqual([
      {
        attempt: 1,
        error: "boom",
        text: "I'll draft the plan.",
        tasks: [{ id: "write", title: "write", status: "error", at: 20 }],
      },
    ]);
  });

  it("takes back only what the failed try added, after a park it resumed from", () => {
    const turn = replay([
      start,
      { type: "try.started" },
      said("Before the question. "),
      step("ask", "complete"),
      // The run parked and a later attempt resumed it.
      { type: "try.started" },
      said("After the answer."),
      step("write", "error"),
      failed(2),
    ]);
    expect(turn.text).toBe("Before the question. ");
    expect(turn.tasks.map((t) => t.id)).toEqual(["ask"]);
    expect(turn.tries?.[0]).toMatchObject({ attempt: 2, text: "After the answer." });
  });

  it("shows the last try's words when the turn ends with nothing said since", () => {
    const events = [
      start,
      { type: "try.started" },
      said("Partial."),
      step("write", "error"),
      failed(1),
    ] as const;
    const failedTurn = replay([
      ...events,
      { type: "turn.failed", failure: { kind: "internal", message: "x" } },
    ]);
    expect(failedTurn.status).toBe("failed");
    expect(failedTurn.text).toBe("Partial.");
    expect(failedTurn.tasks.map((t) => t.id)).toEqual(["write"]);
    expect(failedTurn.tries).toEqual([{ attempt: 1, error: "boom" }]);
    const stopped = replay([...events, { type: "turn.stopped" }]);
    expect(stopped.text).toBe("Partial.");
    // A try that said something since keeps the answer its own.
    const later = replay([
      ...events,
      { type: "try.started" },
      said("Again."),
      { type: "turn.stopped" },
    ]);
    expect(later.text).toBe("Again.");
    expect(later.tries?.[0]?.text).toBe("Partial.");
  });

  it("keeps a try's words when its failure is read twice", () => {
    const turn = replay([start, { type: "try.started" }, said("Once."), failed(1), failed(1)]);
    expect(turn.text).toBe("");
    expect(turn.tries).toEqual([{ attempt: 1, error: "boom", text: "Once.", tasks: [] }]);
  });

  it("brings back the try a later one replayed, past tries that said nothing", () => {
    const turn = replay([
      start,
      { type: "try.started" },
      said("Opened it."),
      step("pr", "complete"),
      failed(1),
      { type: "try.started" },
      failed(2),
      { type: "try.started" },
      { type: "try.replayed" },
      { type: "turn.completed" },
    ]);
    expect(turn.status).toBe("done");
    expect(turn.text).toBe("Opened it.");
    expect(turn.tasks.map((t) => [t.id, t.status])).toEqual([["pr", "complete"]]);
    expect(turn.tries).toEqual([
      { attempt: 1, error: "boom" },
      { attempt: 2, error: "boom" },
    ]);
    // The last try that said anything is the answer of a turn that fails too.
    const failedTurn = replay([
      start,
      { type: "try.started" },
      said("Partial."),
      failed(1),
      { type: "try.started" },
      failed(2),
      { type: "turn.failed", failure: { kind: "internal", message: "x" } },
    ]);
    expect(failedTurn.text).toBe("Partial.");
    expect(failedTurn.tries?.map((t) => t.text)).toEqual([undefined, undefined]);
  });

  it("leaves the answer its own when the replaying try has said something", () => {
    const turn = replay([
      start,
      { type: "try.started" },
      said("First."),
      failed(1),
      { type: "try.started" },
      said("Second."),
      { type: "try.replayed" },
    ]);
    expect(turn.text).toBe("Second.");
    expect(turn.tries?.[0]?.text).toBe("First.");
  });

  it("counts every step a turn took, its failed tries' too, once each", () => {
    const turn = replay([
      start,
      { type: "try.started" },
      step("pr", "complete"),
      step("write", "error"),
      failed(1),
      { type: "try.started" },
      step("write", "complete"),
    ]);
    expect(turn.tasks.map((t) => t.id)).toEqual(["write"]);
    expect(allTasks(turn).map((t) => [t.id, t.status])).toEqual([
      ["pr", "complete"],
      ["write", "complete"],
    ]);
    // A turn that never failed is its own steps.
    const plain = replay([start, step("a", "complete")]);
    expect(allTasks(plain)).toBe(plain.tasks);
  });

  it("holds the last failed try that said anything until the try under way speaks", () => {
    const base = [
      start,
      { type: "try.started" },
      said("Draft one."),
      step("write", "error"),
      failed(1),
      { type: "try.started" },
    ] as const;
    // Between tries: the failed try's words and steps, where they were, as try 1's.
    const between = replay([...base]);
    expect(between.text).toBe("");
    const held = heldTry(between);
    expect(held?.place).toBe(1);
    expect(held?.turn.text).toBe("Draft one.");
    expect(held?.turn.tasks.map((t) => [t.id, t.status])).toEqual([["write", "error"]]);
    // A try that failed saying nothing leaves the last words held.
    const silent = replay([...base, failed(2), { type: "try.started" }]);
    expect(heldTry(silent)?.place).toBe(1);
    // The try under way speaks, thinks or steps: its own answer, nothing held.
    expect(heldTry(replay([...base, said("Draft two.")]))).toBeUndefined();
    expect(heldTry(replay([...base, step("list", "in_progress")]))).toBeUndefined();
    expect(heldTry(replay([...base, { type: "reasoning.delta", text: "hm" }]))).toBeUndefined();
    // An ended turn shows its last try as its answer; a first try holds nothing.
    const ended = replay([
      ...base,
      { type: "turn.failed", failure: { kind: "internal", message: "x" } },
    ]);
    expect(heldTry(ended)).toBeUndefined();
    expect(heldTry(replay([start, { type: "try.started" }]))).toBeUndefined();
    // Words kept from before a park stay the answer: the failed try is not held over them.
    const parked = replay([
      start,
      { type: "try.started" },
      said("Before the question. "),
      { type: "try.started" },
      said("After."),
      failed(2),
      { type: "try.started" },
    ]);
    expect(heldTry(parked)).toBeUndefined();
  });
});

describe("feedback", () => {
  const rate = (target: string): UiAction => ({
    id: ActionId.feedback,
    payload: { turnId: "t", target },
  });
  const comment = (target: string, extra: { text?: string; option?: string }): UiAction => ({
    id: ActionId.feedbackComment,
    payload: { turnId: "t", target, ...extra },
  });
  const apply = (actions: UiAction[]) =>
    actions.reduce(
      (turn, action) => {
        const event = feedbackEvent(action);
        return event ? reduce(turn, event) : turn;
      },
      emptyTurn("t", { name: "A" }),
    );

  it("keeps the rating when the comment prompt is skipped", () => {
    // Skipping sends nothing more: the click alone is the whole record.
    const turn = apply([rate("down")]);
    expect(turn.feedback).toBe("down");
    expect(turn.feedbackComment).toBeUndefined();
  });

  it("attaches a comment and a reason to the rating already sent", () => {
    const turn = apply([
      rate("down"),
      comment("down", { text: " Wrong deploy ", option: "wrong" }),
    ]);
    expect(turn).toMatchObject({
      feedback: "down",
      feedbackComment: "Wrong deploy",
      feedbackReason: "wrong",
    });
  });

  it("starts over when the rating changes, and clears when it is taken back", () => {
    const changed = apply([rate("down"), comment("down", { text: "Too slow" }), rate("up")]);
    expect(changed.feedback).toBe("up");
    expect(changed.feedbackComment).toBeUndefined();
    const cleared = apply([rate("up"), comment("up", { text: "Clear" }), rate(FEEDBACK_CLEAR)]);
    expect(cleared.feedback).toBeUndefined();
    expect(cleared.feedbackComment).toBeUndefined();
  });

  it("ignores actions that aren't feedback", () => {
    expect(
      feedbackEvent({ id: ActionId.retry, payload: { turnId: "t", target: "up" } }),
    ).toBeNull();
    expect(feedbackEvent(rate("sideways"))).toBeNull();
  });
});

describe("actions", () => {
  it("round-trips payloads", () => {
    const payload = { turnId: "t", target: "a1" };
    expect(decodeAction(encodeAction(payload))).toEqual(payload);
  });

  it("rejects content-sized payloads", () => {
    expect(() => encodeAction({ turnId: "t", target: "x".repeat(3000) })).toThrow(RangeError);
  });
});
