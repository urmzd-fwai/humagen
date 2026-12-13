/**
 * Reads the first screen needs, started by main.tsx before the console's code
 * has loaded, so they travel beside it instead of after it: who the reader is
 * and, on a session's address, the session and the journals and traces of
 * its last answers. The first call for the same path (api.ts `send`) takes the read in
 * flight instead of starting another; every later call goes to the network.
 *
 * A read not taken while the first screen is on view is dropped (`forgetEarly`),
 * so a person who goes elsewhere and comes back reads afresh.
 *
 * Nothing here imports the console: it is part of the page's entry.
 */

/** How many of a session's last finished answers have their journal read ahead. */
export const EARLY_JOURNALS = 3;

/** How long a read started ahead may wait to be taken, at most. */
const KEEP_MS = 60_000;

const reads = new Map<string, { read: Promise<Response>; at: number }>();

function start(path: string): Promise<Response> {
  const read = fetch(path, { credentials: "same-origin" });
  // A read nobody takes must not report an unhandled rejection.
  read.catch(() => {});
  reads.set(path, { read, at: Date.now() });
  return read;
}

/** The read of `path` started ahead, once; undefined when there is none or it was taken. */
export function takeEarly(path: string): Promise<Response> | undefined {
  const kept = reads.get(path);
  if (!kept) return undefined;
  reads.delete(path);
  return Date.now() - kept.at <= KEEP_MS ? kept.read : undefined;
}

/** Drops every read started ahead: the first screen is gone. */
export function forgetEarly(): void {
  reads.clear();
}

/**
 * The session a page address opens at its newest messages, or null. Only a
 * plain `/messages/<id>` (or the older `/sessions/<id>`) is read ahead: one
 * that opens at a message or a panel reads as the page asks.
 */
export function sessionAt(pathname: string, search = ""): string | null {
  const m = /^\/(?:messages|sessions)\/([^/]+)\/?$/.exec(pathname);
  if (!m?.[1] || new URLSearchParams(search).has("message")) return null;
  let id: string;
  try {
    id = decodeURIComponent(m[1]);
  } catch {
    return null;
  }
  return /^s_[A-Za-z0-9_-]+$/.test(id) ? id : null;
}

/** The address the console reads a session at (api.ts `coworking.thread`). */
export const sessionPath = (id: string) => `/api/v1/sessions/${encodeURIComponent(id)}`;

/** The address the console reads a finished run's journal at (api.ts `api.runEvents`). */
export const journalPath = (run: string) => `/api/v1/runs/${encodeURIComponent(run)}/events`;

/**
 * The address the console reads an answer's trace at (api.ts `api.messageTrace`,
 * by responseSource.ts `messageIdOf`): its session and its run.
 */
export const tracePath = (run: { id: string; thread?: string }) =>
  `/api/v1/messages/${encodeURIComponent(run.thread ? `${run.thread}:${run.id}` : run.id)}/trace`;

/** What a session's message says of its run, as far as reading ahead needs. */
type EarlyRun = { id?: string; status?: string; thread?: string };

const ENDED = new Set(["completed", "failed", "stopped"]);

/** The runs of a session's last finished answers, newest last, at most `count`. */
export function lastEnded(
  messages: readonly { run?: EarlyRun | null }[],
  count = EARLY_JOURNALS,
): { id: string; thread?: string }[] {
  const ended = messages.flatMap((m) =>
    m.run?.id && ENDED.has(m.run.status ?? "") ? [{ id: m.run.id, thread: m.run.thread }] : [],
  );
  return ended.slice(-count);
}

/**
 * Starts the first screen's reads: who the reader is, and on a session's
 * address the session, then the journals and traces of its last finished
 * answers as soon as the session says which they are.
 */
export function readAhead(location: Pick<Location, "pathname" | "search">): void {
  start("/api/v1/me");
  const id = sessionAt(location.pathname, location.search);
  if (!id) return;
  start(sessionPath(id))
    .then((res) => (res.ok ? res.clone().json() : null))
    .then((session: { messages?: { run?: EarlyRun }[] } | null) => {
      for (const run of lastEnded(session?.messages ?? [])) {
        start(journalPath(run.id));
        start(tracePath(run));
      }
    })
    .catch(() => {});
}
