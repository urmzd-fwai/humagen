import { ActionId, FEEDBACK_CLEAR, type UiAction } from "./actions";
import type {
  Attachment,
  Citation,
  Failure,
  Interrupt,
  Notice,
  Rating,
  Task,
  Try,
  TryMark,
  Turn,
} from "./types";

/**
 * Stream events an agent runtime emits. Any producer (the Humagen SDK, opentag, an HTTP
 * SSE feed) maps onto these; `reduce` folds them into a Turn.
 */
export type TurnEvent =
  | {
      type: "turn.started";
      turnId: string;
      agent: Turn["agent"];
      /** Known before the first token, so the link can lead a message that is still arriving. */
      sessionUrl?: string;
      source?: Turn["source"];
      disclaimer?: string;
    }
  | { type: "outcome.updated"; outcome: NonNullable<Turn["outcome"]> }
  | { type: "text.delta"; text: string }
  | { type: "reasoning.delta"; text: string }
  | { type: "plan.updated"; title: string }
  | { type: "task.upserted"; task: Task }
  | { type: "citation.added"; citation: Citation }
  | { type: "repository.guidance"; guidance: Turn["repositoryGuidance"] }
  | { type: "interrupt.raised"; interrupt: Interrupt }
  | { type: "interrupt.resolved"; interrupt: Interrupt }
  | { type: "notice"; notice: Notice }
  /** `rating: null` takes the rating back. A comment or reason attaches to the rating it names. */
  | { type: "feedback"; rating: Rating | null; comment?: string; reason?: string }
  /** `durationMs` is the run's wall time, from accepted to done, when the host knows it. */
  | { type: "turn.completed"; durationMs?: number }
  | { type: "attachment.upserted"; attachment: Attachment }
  | { type: "turn.failed"; failure: Failure }
  /**
   * A try began: the first, or a later one after a park or a failed try. What
   * the turn holds when it begins is not this try's to take back if it fails.
   */
  | { type: "try.started" }
  /**
   * One try failed and the runtime tries again, or, with the turn's own
   * failure, the last. What the try said and did goes with it, and the
   * answer is back where the try began, for the next try to write.
   */
  | { type: "try.failed"; try: Try }
  /**
   * The try under way did again what an earlier try had done without saying
   * any of it again: the runtime replays work it had recorded, and a try that
   * failed after that work had finished is taken up without it being redone.
   * That try's words and steps are the answer's again.
   */
  | { type: "try.replayed" }
  | { type: "turn.stopped" }
  | { type: "stop.updated"; stop: Turn["stop"] }
  | { type: "activity"; activity: NonNullable<Turn["activity"]> }
  | { type: "usage"; usage: NonNullable<Turn["usage"]> }
  | { type: "handoff"; handoff: NonNullable<Turn["handoff"]> };

/**
 * The event a feedback click means, or null for any other action. The rating
 * is its own event, sent on the click; the comment is a second one that only
 * adds to it, so closing the prompt can never lose the rating.
 */
export function feedbackEvent(action: UiAction): TurnEvent | null {
  const { target, text, option } = action.payload;
  if (action.id === ActionId.feedback) {
    if (target === FEEDBACK_CLEAR) return { type: "feedback", rating: null };
    if (target !== "up" && target !== "down") return null;
    // Older web builds sent the comment as `option` on the rating action itself.
    return { type: "feedback", rating: target, ...(option ? { comment: option } : {}) };
  }
  if (action.id === ActionId.feedbackComment && (target === "up" || target === "down")) {
    return {
      type: "feedback",
      rating: target,
      ...(text?.trim() ? { comment: text.trim() } : {}),
      ...(option ? { reason: option } : {}),
    };
  }
  return null;
}

export function emptyTurn(id: string, agent: Turn["agent"]): Turn {
  return {
    id,
    agent,
    status: "queued",
    text: "",
    tasks: [],
    citations: [],
    interrupts: [],
    notices: [],
  };
}

function upsert<T extends { id: string }>(items: T[], item: T): T[] {
  const i = items.findIndex((x) => x.id === item.id);
  if (i === -1) return [...items, item];
  const next = items.slice();
  next[i] = item;
  return next;
}

function hasPendingInterrupt(interrupts: Interrupt[]): boolean {
  return interrupts.some((x) =>
    x.type === "approval" ? x.decision.kind === "pending" : x.answer.kind === "pending",
  );
}

/** Pure reducer: (turn, event) -> turn. Unknown turns start from `emptyTurn`. */
export function reduce(turn: Turn, event: TurnEvent): Turn {
  switch (event.type) {
    case "turn.started":
      return {
        ...emptyTurn(event.turnId, event.agent),
        status: "working",
        ...(event.sessionUrl ? { sessionUrl: event.sessionUrl } : {}),
        ...(event.source ? { source: event.source } : {}),
        ...(event.disclaimer ? { disclaimer: event.disclaimer } : {}),
      };
    case "repository.guidance":
      return { ...turn, repositoryGuidance: event.guidance };
    case "text.delta":
      return { ...turn, status: "working", text: turn.text + event.text };
    case "reasoning.delta": {
      // Thinking that goes on with no words or steps since is one piece,
      // within one try: a try that fails takes its own pieces back.
      const thoughts = turn.thoughts ?? [];
      const last = thoughts[thoughts.length - 1];
      const at = turn.text.length;
      const after = turn.tasks.length;
      const next =
        last &&
        last.at === at &&
        last.after === after &&
        thoughts.length > (turn.tryMark?.thoughts ?? 0)
          ? [...thoughts.slice(0, -1), { ...last, text: last.text + event.text }]
          : [...thoughts, { at, after, text: event.text }];
      return { ...turn, reasoning: (turn.reasoning ?? "") + event.text, thoughts: next };
    }
    case "plan.updated":
      return { ...turn, planTitle: event.title };
    case "task.upserted": {
      // A step keeps the place in the answer where it first appeared.
      const was = turn.tasks.find((t) => t.id === event.task.id);
      const at = was?.at ?? event.task.at ?? turn.text.length;
      return { ...turn, tasks: upsert(turn.tasks, { ...event.task, at }) };
    }
    case "citation.added":
      return { ...turn, citations: upsert(turn.citations, event.citation) };
    case "interrupt.raised":
    case "interrupt.resolved": {
      const interrupts = upsert(turn.interrupts, event.interrupt);
      return {
        ...turn,
        interrupts,
        status: hasPendingInterrupt(interrupts) ? "waiting" : "working",
        activity: hasPendingInterrupt(interrupts) ? "waiting" : "thinking",
      };
    }
    case "attachment.upserted":
      return { ...turn, attachments: upsert(turn.attachments ?? [], event.attachment) };
    case "notice":
      return { ...turn, notices: upsert(turn.notices, event.notice) };
    case "feedback": {
      const { feedback: _f, feedbackComment: _c, feedbackReason: _r, ...rest } = turn;
      if (event.rating === null) return rest;
      // A comment arrives after its rating; a different rating starts over without the old words.
      const same = turn.feedback === event.rating;
      const comment = event.comment ?? (same ? turn.feedbackComment : undefined);
      const reason = event.reason ?? (same ? turn.feedbackReason : undefined);
      return {
        ...rest,
        feedback: event.rating,
        ...(comment ? { feedbackComment: comment } : {}),
        ...(reason ? { feedbackReason: reason } : {}),
      };
    }
    case "outcome.updated":
      return { ...turn, outcome: event.outcome };
    case "turn.completed":
      return {
        ...turn,
        status: "done",
        ...(event.durationMs === undefined ? {} : { durationMs: event.durationMs }),
      };
    case "turn.failed":
      return { ...lastTryShown(turn), status: "failed", failure: event.failure };
    case "try.started":
      return { ...turn, tryMark: markOf(turn) };
    case "try.replayed":
      return lastTryShown(turn);
    case "try.failed": {
      // A try is said once, however often its event is read.
      const known = turn.tries?.find((t) => t.attempt === event.try.attempt);
      const tries = (turn.tries ?? []).filter((t) => t.attempt !== event.try.attempt);
      const { kept, text, tasks } = takeBack(turn);
      const said =
        text.trim() || tasks.length
          ? { text, tasks }
          : known
            ? { text: known.text, tasks: known.tasks }
            : {};
      return {
        ...turn,
        ...kept,
        tries: [...tries, { ...event.try, ...said }].sort((a, b) => a.attempt - b.attempt),
      };
    }
    case "turn.stopped":
      return { ...lastTryShown(turn), status: "stopped", activity: "idle" };
    case "stop.updated":
      return { ...turn, stop: event.stop };
    case "activity":
      return { ...turn, activity: event.activity };
    case "usage":
      return { ...turn, usage: { ...turn.usage, ...event.usage } };
    case "handoff":
      return { ...turn, handoff: event.handoff };
  }
}

const NOTHING: TryMark = { text: 0, reasoning: 0, thoughts: 0, tasks: 0 };

/** Where a try that begins now begins: the turn's lengths. */
function markOf(turn: Turn): TryMark {
  return {
    text: turn.text.length,
    reasoning: turn.reasoning?.length ?? 0,
    thoughts: turn.thoughts?.length ?? 0,
    tasks: turn.tasks.length,
  };
}

/**
 * A failed try's words and steps, and the turn as it was when the try began.
 * A try adds to the answer and appends its steps, so what it added is
 * whatever lies past its mark.
 */
function takeBack(turn: Turn): { kept: Partial<Turn>; text: string; tasks: Turn["tasks"] } {
  const m = turn.tryMark ?? NOTHING;
  return {
    kept: {
      text: turn.text.slice(0, m.text),
      tasks: turn.tasks.slice(0, m.tasks),
      ...(turn.reasoning === undefined ? {} : { reasoning: turn.reasoning.slice(0, m.reasoning) }),
      ...(turn.thoughts === undefined ? {} : { thoughts: turn.thoughts.slice(0, m.thoughts) }),
    },
    text: turn.text.slice(m.text),
    tasks: turn.tasks.slice(m.tasks),
  };
}

/**
 * A turn that ends, or whose try replays an earlier one, with nothing said
 * since the try under way began shows the last try that said or did
 * anything: the answer is what the run had said, and that try keeps its
 * error. Tries after it said nothing, so none of them is passed over.
 */
function lastTryShown(turn: Turn): Turn {
  const tries = turn.tries ?? [];
  let i = tries.length - 1;
  while (i >= 0 && !tries[i]?.text?.trim() && !tries[i]?.tasks?.length) i--;
  const said = tries[i];
  if (!said) return turn;
  const m = turn.tryMark ?? NOTHING;
  if (turn.text.length > m.text || turn.tasks.length > m.tasks) return turn;
  const { text, tasks, ...bare } = said;
  return {
    ...turn,
    text: turn.text + (text ?? ""),
    tasks: [...turn.tasks, ...(tasks ?? [])],
    tries: [...tries.slice(0, i), bare, ...tries.slice(i + 1)],
  };
}

/**
 * While a turn is tried again and the try under way has said and done
 * nothing yet, the turn as the last failed try that said or did anything
 * left it: that try's words and steps where they were, for a surface to draw
 * marked as that try's until the try under way speaks, so the answer neither
 * empties nor jumps between tries. `place` counts the tries from 1, as Show
 * Details does. A try that began after words kept from before a park is not
 * held: the answer keeps those words, and the failed try's stay with it.
 */
export function heldTry(turn: Turn): { turn: Turn; place: number } | undefined {
  if (turn.status !== "working" && turn.status !== "queued") return undefined;
  const tries = turn.tries ?? [];
  const m = turn.tryMark ?? NOTHING;
  if (m.text > 0 || m.tasks > 0 || turn.text || turn.tasks.length) return undefined;
  if ((turn.thoughts?.length ?? 0) > m.thoughts) return undefined;
  if ((turn.reasoning?.length ?? 0) > m.reasoning) return undefined;
  let i = tries.length - 1;
  while (i >= 0 && !tries[i]?.text?.trim() && !tries[i]?.tasks?.length) i--;
  const said = tries[i];
  if (!said) return undefined;
  return { turn: { ...turn, text: said.text ?? "", tasks: said.tasks ?? [] }, place: i + 1 };
}

/**
 * Every step the turn took, its failed tries' included, for what a turn did
 * rather than what its answer shows: files changed, pull requests opened,
 * agents called. A step a later try took again under the same call id is
 * counted once, as it last stood, where it first appeared.
 */
export function allTasks(turn: Pick<Turn, "tasks" | "tries">): Task[] {
  const tried = turn.tries?.flatMap((t) => t.tasks ?? []) ?? [];
  if (tried.length === 0) return turn.tasks;
  const byId = new Map<string, Task>();
  for (const task of [...tried, ...turn.tasks]) byId.set(task.id, task);
  return [...byId.values()];
}

export function replay(events: TurnEvent[], seed: Turn = emptyTurn("", { name: "" })): Turn {
  return events.reduce(reduce, seed);
}
