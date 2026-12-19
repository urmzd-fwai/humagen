import type { AgentSession } from "../../../packages/client/src/generated/types.ts";
import type { RunEvent } from "./adapter.ts";
import { isEnded } from "./format.ts";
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

/**
 * The most events kept for one run, across the runs kept, and the most runs
 * kept track of. Only a run still going is kept: an ended run's answer reads
 * its journal, never this.
 */
const BACKLOG_EVENTS = 4000;
const BACKLOG_TOTAL = 10_000;
const BACKLOG_RUNS = 50;

/**
 * The run events a source brought, by run, since it opened, and how many in
 * all. A run let go before it ended (it brought more than fit, or older runs
 * filled the rest) is marked lost (`null`): handed only in part, it would be
 * read as a run that began partway.
 */
type Backlog = { runs: Map<string, RunEvent[] | null>; size: number };

function lose(backlog: Backlog, id: string) {
  backlog.size -= backlog.runs.get(id)?.length ?? 0;
  backlog.runs.set(id, null);
}

function keep(backlog: Backlog, event: RunEvent) {
  const id = event.run;
  if (!id) return;
  const { runs } = backlog;
  const kept = runs.get(id);
  if (kept === null) return;
  if (kept && kept.length >= BACKLOG_EVENTS) return lose(backlog, id);
  if (kept) kept.push(event);
  else {
    if (runs.size >= BACKLOG_RUNS) {
      // A run already let go is forgotten first, else the oldest.
      let oldest = runs.keys().next().value ?? id;
      for (const [other, events] of runs)
        if (!events) {
          oldest = other;
          break;
        }
      backlog.size -= runs.get(oldest)?.length ?? 0;
      runs.delete(oldest);
    }
    runs.set(id, [event]);
  }
  backlog.size++;
  // Past the total, the oldest runs are let go: the newest is the one an
  // answer is likeliest still to be drawn for.
  for (const [other, events] of runs) {
    if (backlog.size <= BACKLOG_TOTAL) break;
    if (events) lose(backlog, other);
  }
}

/** The runs a session lists as ended are let go: their answers read their journals. */
function release(backlog: Backlog, session: AgentSession) {
  for (const message of session.messages ?? [])
    if (message.run && backlog.runs.get(message.run.id) && isEnded(message.run))
      lose(backlog, message.run.id);
}

function clear(backlog: Backlog) {
  backlog.runs.clear();
  backlog.size = 0;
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
    const backlog: Backlog = { runs: new Map(), size: 0 };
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
        clear(backlog);
        source.addEventListener("session", (event) => {
          try {
            const session = JSON.parse((event as MessageEvent).data) as AgentSession;
            release(backlog, session);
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
            clear(backlog);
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
    for (const event of entry.backlog.runs.get(listener.backlog) ?? []) listener.run(event);
  return () => {
    entry.listeners.delete(listener);
    if (!entry.listeners.size) {
      entry.stop();
      streams.delete(id);
    }
  };
}
