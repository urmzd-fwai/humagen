import { replay as fold, settled } from "@humagen/adapter";
import { emptyTurn, reduce, type Turn } from "@humagen/core";
import { type RefObject, useEffect, useReducer, useRef, useState } from "react";
import { adapter, type Run, type RunEvent, turnOf } from "./adapter.ts";
import { api, subscribe } from "./api.ts";
import { rebuildTurn, rebuiltTurn } from "./runTurns.ts";
import { followSession } from "./sessionStream.ts";
import { hueOf, isEnded } from "./ui.tsx";

type Action =
  | { type: "seed"; turn: Turn; initial?: Run }
  | { type: "open" }
  | { type: "event"; event: RunEvent };

/** An adapter that colors a call to another agent as that agent. */
const make = (initial?: Run) => adapter({ hue: hueOf, writing: true, initial });

/** A finished run's turn, rebuilt from the events the journal still holds. Undefined when it holds none. */
export function replay(run: Run, events: RunEvent[]): Turn | undefined {
  return fold(run, events, { hue: hueOf });
}

/**
 * Whether an element has been on view: once it is, it stays so. Where the
 * browser cannot say, it is taken to be, so nothing waits for ever.
 */
export function useOnView<T extends Element>(): { at: RefObject<T | null>; seen: boolean } {
  const at = useRef<T>(null);
  const [seen, setSeen] = useState(typeof IntersectionObserver === "undefined");
  useEffect(() => {
    if (seen || !at.current) return;
    const watch = new IntersectionObserver((entries) => {
      if (entries.some((e) => e.isIntersecting)) {
        setSeen(true);
        watch.disconnect();
      }
    });
    watch.observe(at.current);
    return () => watch.disconnect();
  }, [seen]);
  return { at, seen };
}

/**
 * One run's live turn. It starts from the run record, then the stream takes
 * over: every connect replays the run from its first event, so the turn is
 * rebuilt from empty on each open rather than appended to. `seen` says
 * the answer is on view (useOnView): an answer that had already ended when
 * it was drawn reads its journal only then, so opening a long conversation
 * reads the journals of the answers on screen, not of every answer in it.
 */
export function useRunTurn(run: Run | undefined, seen = true): Turn | undefined {
  const [state, dispatch] = useReducer(
    (s: { turn?: Turn; to: ReturnType<typeof adapter>; fresh: boolean }, a: Action) => {
      switch (a.type) {
        case "seed":
          return { turn: a.turn, to: make(a.initial), fresh: false };
        case "open":
          return { ...s, to: make(), fresh: true };
        case "event": {
          const base = s.fresh
            ? emptyTurn(a.event.run ?? "", { name: a.event.agent ?? "" })
            : s.turn;
          if (!base) return s;
          return { ...s, fresh: false, turn: s.to(a.event).reduce(reduce, base) };
        }
      }
    },
    run,
    // An answer whose journal was read already, as a conversation's last
    // answers are before it shows (runTurns.ts), is drawn whole at once.
    (run): { turn?: Turn; to: ReturnType<typeof adapter>; fresh: boolean } => {
      const kept = run ? rebuiltTurn(run) : undefined;
      return kept ? { turn: kept, to: make(), fresh: false } : { to: make(), fresh: true };
    },
  );

  const latest = useRef(run);
  latest.current = run;
  const id = run?.id;
  const agent = run?.agent;
  // Only an answer that had ended when it was first drawn waits to be seen.
  // One that ends while it is followed keeps what its stream brought.
  const first = useRef<{ id?: string; ended: boolean }>({ ended: false });
  if (first.current.id !== id) first.current = { id, ended: !!run && isEnded(run) };
  const ready = seen || !first.current.ended;
  // biome-ignore lint/correctness/useExhaustiveDependencies: reseed only when the selected run changes or comes on view, not on every poll of its record
  useEffect(() => {
    if (!run || !id || !agent) return;
    dispatch({ type: "seed", turn: turnOf(run), initial: run });
    // A run that has ended is read from the journal, which still has its reasoning
    // and tool calls after the stream has let them go, in a session as anywhere
    // else: without them a reloaded answer loses its steps and runs what it said
    // before each one into its first line. Its record stands in until then, and
    // stays if the journal no longer holds the run whole.
    if (isEnded(run)) {
      const kept = rebuiltTurn(run);
      if (kept) return dispatch({ type: "seed", turn: kept });
      if (!ready) return;
      let on = true;
      rebuildTurn(run)
        .then((turn) => {
          if (turn && on) dispatch({ type: "seed", turn });
        })
        .catch(() => {});
      return () => {
        on = false;
      };
    }
    if (run.thread?.startsWith("s_"))
      return followSession(run.thread, {
        // What the session's stream brought of this run before its answer was drawn comes first.
        backlog: id,
        run: (event) => {
          if (event.run === id) dispatch({ type: "event", event });
        },
        reset: (session) => {
          const authoritative =
            session.messages.find((message) => message.run?.id === id)?.run ?? latest.current;
          if (authoritative)
            dispatch({ type: "seed", turn: turnOf(authoritative), initial: authoritative });
        },
      });
    return subscribe(
      { run: id },
      {
        onOpen: () => dispatch({ type: "open" }),
        onEvent: (event) => dispatch({ type: "event", event }),
      },
    );
  }, [id, agent, ready]);

  if (!run || !state.turn) return undefined;
  const recorded = turnOf(run);
  const turn = settled(state.turn, run).reduce(reduce, state.turn);
  const citations = new Map(turn.citations.map((citation) => [citation.id, citation]));
  for (const citation of recorded.citations) citations.set(citation.id, citation);
  return {
    ...turn,
    // A replay starts with an empty turn; the runtime limit comes from its record adapter.
    triesAllowed: recorded.triesAllowed,
    citations: [...citations.values()],
    ...(recorded.outcome ? { outcome: recorded.outcome } : {}),
    // The record, not the stream, says which connection the run needed.
    ...(recorded.needsConnection ? { needsConnection: recorded.needsConnection } : {}),
  };
}

type Show = "all" | "live" | "failed" | "done";
