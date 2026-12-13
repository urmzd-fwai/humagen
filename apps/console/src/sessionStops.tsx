import { defaultCopy } from "@humagen/components";
import { useCallback, useEffect, useRef, useState } from "react";
import { api } from "./api.ts";

/*
 * Stopping a session from where it is listed: a row's ⋯ and the selection's
 * ⋯, in the Sessions list and the sidebar. Small, as the sidebar loads it
 * with Home; an answer's and a run's own Stop are in RunStop.tsx.
 */

/** Stop's mark in a menu row: the small square every Stop shows. */
export function StopMark() {
  return (
    <span aria-hidden className="inline-flex size-3.5 shrink-0 items-center justify-center">
      <span className="size-2 rounded-[2px] bg-current" />
    </span>
  );
}

/**
 * Stop for sessions a list shows by row (Sessions, the sidebar). It asks a
 * session and its child sessions to stop (`POST /api/v1/sessions/{id}/stop`).
 * A row reads Stopping until its own listing, which the run ledger decides,
 * has no live run (`live`), never before; a minute later, if it still has
 * one, the list says the stop has not taken yet. A refused request rejects,
 * for the caller to say why.
 */
export function useSessionStops(live: (id: string) => boolean): {
  stop: (id: string) => Promise<void>;
  stopping: (id: string) => boolean;
  problem: string;
} {
  const [asked, setAsked] = useState<ReadonlySet<string>>(() => new Set());
  const [problem, setProblem] = useState("");
  const active = useRef(true);
  const timers = useRef(new Map<string, ReturnType<typeof setTimeout>>());
  const isLive = useRef(live);
  isLive.current = live;
  useEffect(() => {
    active.current = true;
    const pending = timers.current;
    return () => {
      active.current = false;
      for (const t of pending.values()) clearTimeout(t);
      pending.clear();
    };
  }, []);
  const forget = useCallback((id: string) => {
    clearTimeout(timers.current.get(id));
    timers.current.delete(id);
    if (!active.current) return;
    setAsked((all) => {
      if (!all.has(id)) return all;
      const next = new Set(all);
      next.delete(id);
      return next;
    });
  }, []);
  // A row whose listing has nothing live has stopped, as the ledger says.
  const ended = [...asked].filter((id) => !live(id)).join("\n");
  useEffect(() => {
    if (ended) for (const id of ended.split("\n")) forget(id);
  }, [ended, forget]);
  const stop = useCallback(
    async (id: string) => {
      setProblem("");
      await api.stopSession(id);
      if (!active.current) return;
      setAsked((all) => new Set(all).add(id));
      clearTimeout(timers.current.get(id));
      timers.current.set(
        id,
        setTimeout(() => {
          timers.current.delete(id);
          if (!active.current) return;
          if (isLive.current(id)) setProblem(defaultCopy.supervision.stopDelayed);
          forget(id);
        }, 60_000),
      );
    },
    [forget],
  );
  return { stop, stopping: (id) => asked.has(id) && live(id), problem };
}
