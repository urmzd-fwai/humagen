import type { AgentSession } from "../../../packages/client/src/generated/types.ts";
import type { RunEvent } from "./adapter.ts";
import { openStream } from "./stream.ts";

type Listener = {
  session?: (session: AgentSession) => void;
  reset?: (session: AgentSession) => void;
  run?: (event: RunEvent) => void;
  /**
   * A run whose events this source has already brought are handed to `run`
   * first: an answer drawn after its run began, as a person's Retry is, would
   * otherwise miss its first tries.
   */
  backlog?: string;
};

/** The most events kept for one run, and the most runs kept, before the oldest is let go. */
const BACKLOG_EVENTS = 4000;
const BACKLOG_RUNS = 50;

/**
 * The run events a source brought, by run, since it opened. A run that
 * brought more than fit is marked lost (`null`): handed only in part, it
 * would be read as a run that began partway.
 */
type Backlog = Map<string, RunEvent[] | null>;

function keep(backlog: Backlog, event: RunEvent) {
  const id = event.run;
  if (!id) return;
  const kept = backlog.get(id);
  if (kept === null) return;
  if (!kept) {
    if (backlog.size >= BACKLOG_RUNS) backlog.delete(backlog.keys().next().value ?? id);
    backlog.set(id, [event]);
  } else if (kept.length >= BACKLOG_EVENTS) backlog.set(id, null);
  else kept.push(event);
}

const streams = new Map<string, { stop: () => void; listeners: Set<Listener>; backlog: Backlog }>();
/**
 * One resumable event stream per visible session, shared by its messages and
 * panels. It is closed while the tab is hidden, and waits while the browser
 * has no connection to spare (stream.ts). The stream opens with the session
 * as it stands, so the first frame after either is handed on as a reset as
 * well, and every listener starts again from the record.
 */
export function followSession(id: string, listener: Listener): () => void {
  let entry = streams.get(id);
  if (!entry) {
    const listeners = new Set<Listener>();
    const backlog: Backlog = new Map();
    // With no connection to spare, the session is read as it stands instead.
    const poll = () => {
      fetch(`/api/v1/sessions/${encodeURIComponent(id)}`, { credentials: "same-origin" })
        .then((res) => (res.ok ? (res.json() as Promise<AgentSession>) : undefined))
        .then((session) => {
          if (!session) return;
          for (const current of listeners) {
            current.reset?.(session);
            current.session?.(session);
          }
        })
        .catch(() => {});
    };
    const path = `/api/v1/sessions/${encodeURIComponent(id)}/stream`;
    const stop = openStream(
      path,
      (source, resumed) => {
        let reset = resumed;
        // A new source starts every run again from what the server sends it.
        backlog.clear();
        source.addEventListener("session", (event) => {
          try {
            const session = JSON.parse((event as MessageEvent).data) as AgentSession;
            const first = reset;
            reset = false;
            for (const current of listeners) {
              if (first) current.reset?.(session);
              current.session?.(session);
            }
          } catch {
            /* A malformed frame cannot replace a saved view. */
          }
        });
        source.addEventListener("session-reset", (event) => {
          try {
            const session = JSON.parse((event as MessageEvent).data) as AgentSession;
            // What came before the reset is replaced by the session as it stands.
            backlog.clear();
            for (const current of listeners) {
              current.reset?.(session);
              current.session?.(session);
            }
          } catch {
            /* Keep the previous view if a reset frame cannot be decoded. */
          }
        });
        source.addEventListener("run", (event) => {
          try {
            const run = JSON.parse((event as MessageEvent).data) as RunEvent;
            keep(backlog, run);
            for (const current of listeners) current.run?.(run);
          } catch {
            /* The next recorded snapshot restores state. */
          }
        });
      },
      { poll },
    );
    entry = { stop, listeners, backlog };
    streams.set(id, entry);
  }
  entry.listeners.add(listener);
  if (listener.backlog && listener.run)
    for (const event of entry.backlog.get(listener.backlog) ?? []) listener.run(event);
  return () => {
    entry.listeners.delete(listener);
    if (!entry.listeners.size) {
      entry.stop();
      streams.delete(id);
    }
  };
}
