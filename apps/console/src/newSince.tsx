import { defaultCopy } from "@humagen/components";
import { useEffect, useState } from "react";
import type { ThreadTurn } from "./api.ts";
import { answeredAt } from "./format.ts";

/*
 * Where a returning reader's new part of a session starts: the first thing
 * someone else said after they last read it (pkg/marks keeps when). The
 * thread opens at the boundary. A mark is not proof of what was on screen.
 */

/** When a turn was said: a message when it was posted, an answer when it ended, or began while it runs. */
function saidAt(t: ThreadTurn): string | undefined {
  if (t.message) return t.message.at;
  if (t.run) return answeredAt(t.run);
  return t.announcement?.at;
}

/**
 * The first turn someone other than the reader said after `seen`, by its id
 * (`turnKey`). None before the reader's first look, when nothing is new, and
 * when the first turn loaded is new already: there is nothing above to set
 * the new part apart from.
 */
export function firstNewSince(
  turns: readonly ThreadTurn[],
  seen: string | undefined,
  mine: (by: string) => boolean,
): string | undefined {
  const since = seen ? Date.parse(seen) : Number.NaN;
  if (Number.isNaN(since)) return undefined;
  const index = turns.findIndex((t) => {
    if (t.message && mine(t.message.by)) return false;
    const at = saidAt(t);
    return at !== undefined && Date.parse(at) > since;
  });
  if (index <= 0) return undefined;
  const t = turns[index] as ThreadTurn;
  return t.announcement?.id ?? t.message?.id ?? t.run?.id;
}

/**
 * ThreadRoom is keyed by session. Freeze its opening turns even when the
 * marks request finishes after streaming or a history fetch has started.
 * Live changes while scrolled up are handled by Jump to latest.
 */
export function useNewSince(
  id: string,
  turns: readonly ThreadTurn[],
  seen: string | undefined,
  mine: (by: string) => boolean,
): string | undefined {
  const [openingTurns] = useState(turns);
  const [placed, setPlaced] = useState<{ id: string; turn?: string }>();
  useEffect(() => {
    if (seen === undefined || placed?.id === id) return;
    setPlaced({ id, turn: firstNewSince(openingTurns, seen, mine) });
  }, [id, openingTurns, seen, mine, placed]);
  return placed?.id === id ? placed.turn : undefined;
}

/** A named, non-interactive boundary. Streaming must not announce it repeatedly. */
export function NewSinceRule() {
  const words = defaultCopy.supervision.newSince;
  return (
    <div
      data-new-since=""
      className="flex items-center gap-3 font-medium text-[var(--humagen-unread)] text-aui-xs"
    >
      <span aria-hidden className="h-px min-w-6 flex-1 bg-[var(--humagen-unread)] opacity-60" />
      <hr aria-label={words} className="sr-only" />
      <span aria-hidden>{words}</span>
      <span aria-hidden className="h-px min-w-6 flex-1 bg-[var(--humagen-unread)] opacity-60" />
    </div>
  );
}
