import { useEffect, useState } from "react";
import { call, type QueuedApproval } from "./api.ts";

/** At most this many are counted: one bounded read, whatever waits. */
const MOST = 99;

/** The held calls of a page of approvals that the reader may answer. */
export const answerable = (messages: QueuedApproval[]): number =>
  messages.filter((m) => m.parts.some((p) => p.question && (!p.actions || p.actions.length > 0)))
    .length;

/**
 * How many held calls wait for the reader to answer, for the sidebar's
 * Approvals pill: one read of the inbox's open approvals, capped at 99,
 * again whenever `signal` changes (the inbox did). Nothing is read for a
 * reader who may not see them.
 */
export function useWaitingApprovals(enabled: boolean, signal: unknown): number {
  const [count, setCount] = useState(0);
  // biome-ignore lint/correctness/useExhaustiveDependencies: signal is the reason to read again
  useEffect(() => {
    if (!enabled) return setCount(0);
    let live = true;
    call<{ messages: QueuedApproval[] }>(
      "GET",
      `/api/v1/inbox?${new URLSearchParams({ kind: "approval", state: "open", limit: String(MOST) })}`,
    )
      .then((r) => live && setCount(answerable(r.messages)))
      .catch(() => {});
    return () => {
      live = false;
    };
  }, [enabled, signal]);
  return count;
}
