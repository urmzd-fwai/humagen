import { type Interrupt, reduce, type Turn } from "@humagen/core";
import { useSyncExternalStore } from "react";

/**
 * What the inbox recorded for a run's calls, and what the person is told of
 * it when every call ended as they asked. A run parked on several calls tells
 * its stream of every answer only when the last one is in, so until then each
 * card is drawn from here: it shows who answered, as a single answer's card
 * does once its run resumes.
 */
export interface Answered {
  recorded: readonly Interrupt[];
  /** A quiet line under the run, such as "Approved 1 of 2. ... was already approved by Ana." */
  note?: string;
}

let answered = new Map<string, Answered>();
const listeners = new Set<() => void>();
const none: Answered = { recorded: [] };

/** Keep what the inbox recorded for a run's calls, and the note to show, if any. */
export function noteAnswered(run: string, interrupts: readonly Interrupt[], note?: string): void {
  const ids = new Set(interrupts.map((i) => i.id));
  const before = answered.get(run) ?? none;
  answered = new Map(answered);
  answered.set(run, {
    recorded: [...before.recorded.filter((i) => !ids.has(i.id)), ...interrupts],
    ...(note ? { note } : {}),
  });
  for (const l of listeners) l();
}

/** What the inbox recorded for a run, read once. */
export const answeredIn = (run: string): Answered => answered.get(run) ?? none;

const subscribe = (l: () => void) => {
  listeners.add(l);
  return () => listeners.delete(l);
};

/** Active runs read the same decisions as the cards they link to. */
export function useRunAnswers(): ReadonlyMap<string, Answered> {
  return useSyncExternalStore(subscribe, () => answered);
}

/** What the inbox recorded for a run, kept up to date. */
export function useAnswered(run: string | undefined): Answered {
  return useSyncExternalStore(subscribe, () => (run ? answeredIn(run) : none));
}

/** A turn with the calls the inbox recorded drawn as recorded, where its stream still shows them waiting. */
export function withAnswered(turn: Turn, recorded: readonly Interrupt[]): Turn {
  if (turn.status === "done" || turn.status === "failed" || turn.status === "stopped") return turn;
  let out = turn;
  for (const r of recorded) {
    const shown = out.interrupts.find((i) => i.id === r.id);
    const waiting =
      shown?.type === "approval" &&
      (shown.decision.kind === "pending" || shown.decision.kind === "asked");
    if (waiting) out = reduce(out, { type: "interrupt.resolved", interrupt: r });
  }
  return out;
}
