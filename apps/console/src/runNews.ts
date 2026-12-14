import type { Run, RunEvent } from "./adapter.ts";
import { reflects } from "./runsRead.ts";

/**
 * How the console keeps its lists current from the workspace's run stream
 * without reading them whole on every event.
 *
 * An event names a run. The console reads again only the runs, sessions and
 * projects the events named (`GET /api/v1/runs?id=`, `GET /api/v1/sessions?id=`,
 * one project), and applies each to the list that holds it. A list is read
 * whole only when it may have missed events: on a reconnect, or when more
 * records changed at once than one read by id names.
 */

/** The most records one read by id names, as the server allows (platform.MaxByID). */
export const MAX_BY_ID = 50;

/** The most projects read one by one after an event; past it, the tree is read once. */
export const MAX_PROJECTS = 4;

/** How many runs and conversations the console holds, as the lists it reads hold. */
export const HELD = 200;

/** The run types after which a run's project counts it differently: it started or ended. */
const counting = new Set([
  "run.accepted.v1",
  "run.completed.v1",
  "run.failed.v1",
  "run.stopped.v1",
]);

/** What changed since the lists were last brought up to date. */
export interface Work {
  /** Runs to read again, by id. */
  runs: string[];
  /** Conversations to read again, by id, besides those of the runs. */
  threads: string[];
  /** The runs that started or ended, whose projects' counts changed. */
  counted: Set<string>;
  /** Read the lists whole: a run read by id would not do. */
  whole: boolean;
}

/** The events that arrived since the lists were last brought up to date. */
export class Pending {
  private runs = new Map<string, RunEvent>();
  private threads = new Set<string>();
  private counted = new Set<string>();
  private whole = false;

  /**
   * Note a run event. One the lists already reflect is old news: the stream
   * replays what the bus holds on each connect. Reports whether it is news.
   */
  run(e: RunEvent, held: readonly Run[] | null): boolean {
    if (!e.run || reflects(held, e)) return false;
    // The latest event of each run is kept: seq orders one run's events.
    const was = this.runs.get(e.run);
    if (!was || (e.seq ?? 0) >= (was.seq ?? 0)) this.runs.set(e.run, e);
    if (counting.has(e.type)) this.counted.add(e.run);
    return true;
  }

  /** Note that a conversation changed: a message was posted in it, or its record changed. */
  thread(id: string) {
    if (id) this.threads.add(id);
  }

  /** Read the lists whole next: something may have been missed. */
  all() {
    this.whole = true;
  }

  /** Whether anything waits to be read. */
  get waiting(): boolean {
    return this.whole || this.runs.size > 0 || this.threads.size > 0;
  }

  /**
   * Forget the runs whose latest event the runs now held reflect: a read
   * made while they arrived returned them as they left the run.
   */
  prune(held: readonly Run[] | null) {
    for (const [id, e] of this.runs) if (reflects(held, e)) this.runs.delete(id);
  }

  /** What to read, and start again with nothing waiting. */
  take(): Work {
    const runs = [...this.runs.keys()];
    const threads = [...this.threads];
    const work: Work = {
      runs,
      threads,
      counted: this.counted,
      whole: this.whole || runs.length > MAX_BY_ID || threads.length > MAX_BY_ID,
    };
    this.runs = new Map();
    this.threads = new Set();
    this.counted = new Set();
    this.whole = false;
    return work;
  }
}

/**
 * A list after some of its records were read again by id. A record read is
 * put in place of the one held, or ahead of the rest when none was held; one
 * asked for and not sent is no longer in the list (it ended up elsewhere,
 * was archived, or the reader may no longer read it). The rest are kept as
 * they are.
 */
export function applyNamed<T extends { id: string }>(
  held: readonly T[],
  asked: readonly string[],
  found: readonly T[],
): T[] {
  const named = new Set(asked);
  const fresh = new Map(found.filter((f) => named.has(f.id)).map((f) => [f.id, f]));
  const kept = held.flatMap((h) => {
    if (!named.has(h.id)) return [h];
    const f = fresh.get(h.id);
    return f ? [f] : [];
  });
  const have = new Set(held.map((h) => h.id));
  return [...[...fresh.values()].filter((f) => !have.has(f.id)), ...kept];
}

/** Later first, by an RFC 3339 time, then by id. */
const later = (a: string, b: string, x: string, y: string) =>
  b.localeCompare(a) || x.localeCompare(y);

/**
 * The runs held after some were read again: newest first, as the list of
 * runs is, and no more than it holds.
 */
export function mergeRuns(held: readonly Run[], asked: readonly string[], found: readonly Run[]) {
  return applyNamed(held, asked, found)
    .sort((a, b) => later(a.created_at, b.created_at, a.id, b.id))
    .slice(0, HELD);
}

/**
 * The conversations held after some were read again: the latest active
 * first, as the list of conversations is, and no more than it holds.
 */
export function mergeThreads<T extends { id: string; updated_at: string }>(
  held: readonly T[],
  asked: readonly string[],
  found: readonly T[],
): T[] {
  return applyNamed(held, asked, found)
    .sort((a, b) => later(a.updated_at, b.updated_at, a.id, b.id))
    .slice(0, HELD);
}

/** The conversations the runs read again belong to, with those named on their own, each once. */
export function threadsOf(
  runs: readonly Pick<Run, "thread">[],
  named: readonly string[],
): string[] {
  return [...new Set([...named, ...runs.map((r) => r.thread).filter(Boolean)])];
}

/**
 * The projects whose counts the runs read again changed, by name: "" is the
 * workspace's own. A run that started or ended changes how many runs its
 * project has in flight, and a new one may be its first conversation there.
 * A run that only parked or resumed changes neither, so its project is not
 * read again.
 */
export function countedProjects(runs: readonly Run[], counted: ReadonlySet<string>): string[] {
  return [...new Set(runs.filter((r) => counted.has(r.id)).map((r) => r.project ?? ""))];
}

/**
 * The news a list of sessions is given: which sessions changed, to be read
 * again by id, or that it may have missed some and reads its first page
 * again. `seq` grows with each, so a list acts on each once.
 */
export interface SessionNews {
  seq: number;
  sessions: readonly string[];
  whole: boolean;
}
