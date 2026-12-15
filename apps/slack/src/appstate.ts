import { createHash } from "node:crypto";
import { type AppStateApi, HumagenError } from "./humagen.ts";
import { type Journal, keyOf, type OpenStream } from "./journal.ts";
import type { PlanRecord, PlanStore } from "./plancanvas.ts";

/**
 * What the app needs to recover, kept on the server (`/api/v1/me/app-state`)
 * so it survives the app moving to another server.
 *
 * The app runs on whichever server holds its Socket Mode lease. When the
 * lease moves, the next process starts on a machine that never saw the last
 * one's files, so a journal on disk was lost with it. Here every record is
 * held in memory, as the files were, read from the server once at start and
 * written back in the background: a change never waits on the server, and a
 * write the server refuses is logged and costs no turn. A key changed again
 * before its write went is written once, as it stands.
 *
 * Three kinds are kept, each under the app's Slack team:
 *
 * | Kind | Key | What |
 * |------|-----|------|
 * | `streams` | channel and message | the stream journal (`journal.ts`) |
 * | `runs` | run | the runs being followed, so the next process follows them on |
 * | `plans` | channel | each code channel's plan canvas (`plancanvas.ts`) |
 *
 * A server older than the routes answers 404, and the app keeps its records
 * on this machine as it did before.
 */

/** Records of one kind, held here and kept on the server in the background. */
export interface Kept<T> {
  get(key: string): T | undefined;
  set(key: string, value: T): void;
  delete(key: string): boolean;
  values(): T[];
  /** Resolves once every change made so far has been written or refused. */
  settled(): Promise<void>;
}

/** A key the server takes as it is, else a digest of it. The record carries the key itself. */
function serverKey(key: string): string {
  return /^[A-Za-z0-9._:-]{1,128}$/.test(key)
    ? key
    : `h-${createHash("sha256").update(key).digest("hex").slice(0, 40)}`;
}

/** The server keeps no records for this app: the route is not there, or not for this credential. */
export class NotKept extends Error {}

/**
 * Read a kind's records from the server and keep them there from now on.
 * Throws NotKept when the server keeps none for this app, and any other
 * error when it cannot be reached.
 */
export async function keptOnServer<T>(
  api: AppStateApi,
  scope: string,
  kind: string,
  read: (value: unknown) => T | null,
  log: (line: string) => void = () => {},
): Promise<Kept<T>> {
  let records: Awaited<ReturnType<AppStateApi["list"]>>;
  try {
    records = await api.list(scope, kind);
  } catch (e) {
    if (e instanceof HumagenError && [403, 404, 405].includes(e.status)) {
      throw new NotKept(`the server keeps no ${kind} for this app (${e.status})`);
    }
    throw e;
  }
  const held = new Map<string, T>();
  for (const r of records) {
    const stored = r.value as { key?: unknown; value?: unknown } | null;
    if (typeof stored?.key !== "string") continue;
    const value = read(stored.value);
    if (value !== null) held.set(stored.key, value);
  }
  // The newest state of each key not yet written: a value, or null to remove it.
  const dirty = new Map<string, T | null>();
  let running: Promise<void> | null = null;
  const drain = async () => {
    try {
      for (const [key, value] of dirty) {
        dirty.delete(key);
        try {
          if (value === null) await api.remove(scope, kind, serverKey(key));
          else await api.put(scope, kind, serverKey(key), { key, value });
        } catch (e) {
          // A record that cannot be kept never costs a turn.
          log(`${kind} record ${key} could not be kept on the server: ${(e as Error).message}`);
        }
      }
    } finally {
      running = null;
    }
  };
  const mark = (key: string, value: T | null) => {
    dirty.delete(key);
    dirty.set(key, value);
    running ??= drain();
  };
  return {
    get: (key) => held.get(key),
    set(key, value) {
      held.set(key, value);
      mark(key, value);
    },
    delete(key) {
      if (!held.delete(key)) return false;
      mark(key, null);
      return true;
    },
    values: () => [...held.values()],
    async settled() {
      while (running) await running;
    },
  };
}

/** The stream journal on the server. */
export function journalOn(kept: Kept<OpenStream>): Journal & { settled(): Promise<void> } {
  return {
    open: (s) => kept.set(keyOf(s.channel, s.ts), s),
    close: (channel, ts) => void kept.delete(keyOf(channel, ts)),
    list: () => kept.values(),
    settled: () => kept.settled(),
  };
}

export const readStream = (v: unknown): OpenStream | null => {
  const s = v as OpenStream | null;
  return typeof s?.channel === "string" && typeof s?.ts === "string" ? s : null;
};

/** Each code channel's plan canvas on the server. */
export function plansOn(kept: Kept<PlanRecord & { channel: string }>): PlanStore {
  return {
    get(channel) {
      const r = kept.get(channel);
      return r ? { canvas: r.canvas, seen: r.seen } : undefined;
    },
    set: (channel, record) => kept.set(channel, { channel, ...record }),
    delete: (channel) => void kept.delete(channel),
  };
}

export const readPlan = (v: unknown): (PlanRecord & { channel: string }) | null => {
  const r = v as Partial<PlanRecord & { channel: string }> | null;
  if (typeof r?.channel !== "string" || typeof r.canvas !== "string") return null;
  const seen = Array.isArray(r.seen) ? r.seen.filter((k) => typeof k === "string") : [];
  return { channel: r.channel, canvas: r.canvas, seen };
};

/**
 * A run this app is following, and where it answers. It is kept from the
 * run's start until its end is shown in Slack, so a process that starts
 * after this one stopped follows it on and posts its end.
 */
export interface RunFollow {
  run: string;
  channel: string;
  threadTs: string;
  /** When it was first followed, for the log. */
  at: string;
}

/** The runs this app follows. */
export interface Follows {
  add(f: RunFollow): void;
  remove(run: string): void;
  list(): RunFollow[];
}

/** Follows in memory, for tests and for a server that keeps none. */
export function memoryFollows(): Follows {
  const runs = new Map<string, RunFollow>();
  return {
    add: (f) => void runs.set(f.run, f),
    remove: (run) => void runs.delete(run),
    list: () => [...runs.values()],
  };
}

/** The runs this app follows, on the server. */
export function followsOn(kept: Kept<RunFollow>): Follows {
  return {
    add: (f) => kept.set(f.run, f),
    remove: (run) => void kept.delete(run),
    list: () => kept.values(),
  };
}

export const readFollow = (v: unknown): RunFollow | null => {
  const f = v as Partial<RunFollow> | null;
  return typeof f?.run === "string" &&
    typeof f.channel === "string" &&
    typeof f.threadTs === "string"
    ? { run: f.run, channel: f.channel, threadTs: f.threadTs, at: String(f.at ?? "") }
    : null;
};

/** What the app recovers from, wherever it is kept. */
export interface Recovery {
  journal: Journal;
  plans: PlanStore;
  follows: Follows;
  /** Where it is kept, for the log. */
  where: "server" | "this machine";
  /** Resolves once every change made so far has been written. Tests and shutdown wait on it. */
  settled(): Promise<void>;
}

/**
 * The app's recovery state on the server, or, when the server keeps none
 * for it, what `local` builds on this machine.
 */
export async function openRecovery(
  api: AppStateApi,
  team: string,
  local: () => Pick<Recovery, "journal" | "plans">,
  log: (line: string) => void = () => {},
): Promise<Recovery> {
  try {
    const [streams, runs, plans] = await Promise.all([
      keptOnServer(api, team, "streams", readStream, log),
      keptOnServer(api, team, "runs", readFollow, log),
      keptOnServer(api, team, "plans", readPlan, log),
    ]);
    return {
      journal: journalOn(streams),
      plans: plansOn(plans),
      follows: followsOn(runs),
      where: "server",
      settled: async () => {
        await Promise.all([streams.settled(), runs.settled(), plans.settled()]);
      },
    };
  } catch (e) {
    if (!(e instanceof NotKept)) throw e;
    log(`${e.message}; recovery state stays on this machine`);
    return { ...local(), follows: memoryFollows(), where: "this machine", settled: async () => {} };
  }
}

/**
 * The runs a process before this one followed, each with its record as
 * humagen has it now: null when humagen no longer has the run. A record
 * that cannot be read now is left out and kept for the next start.
 */
export async function followed<R extends { status: string }>(
  getRun: (id: string) => Promise<R | null>,
  follows: Follows,
  log: (line: string) => void = () => {},
): Promise<{ follow: RunFollow; run: R | null }[]> {
  const out: { follow: RunFollow; run: R | null }[] = [];
  for (const f of follows.list()) {
    try {
      out.push({ follow: f, run: await getRun(f.run) });
    } catch (e) {
      log(
        `run ${f.run}, which the last process followed, could not be read: ${(e as Error).message}`,
      );
    }
  }
  return out;
}

const ENDED = new Set(["completed", "failed", "stopped"]);

/**
 * Whether a thread has a run still going among those found, for
 * `recoverStreams`. A code channel's session is the whole channel, named by
 * no thread: it is working while any run in the channel is.
 */
export function goingOn(
  found: { follow: RunFollow; run: { status: string } | null }[],
): (channel: string, threadTs?: string) => boolean {
  const going = found.filter((f) => f.run && !ENDED.has(f.run.status)).map((f) => f.follow);
  const threads = new Set(going.map((f) => `${f.channel}/${f.threadTs}`));
  const channels = new Set(going.map((f) => f.channel));
  return (channel, threadTs) =>
    threadTs === undefined ? channels.has(channel) : threads.has(`${channel}/${threadTs}`);
}
