import { mkdirSync, readFileSync, renameSync, writeFileSync } from "node:fs";
import { homedir } from "node:os";
import { dirname, join } from "node:path";
import { words } from "./host.ts";
import { type SlackApi, SlackError } from "./slack.ts";

/**
 * Streams this process opened in Slack and has not closed yet, kept so the
 * next process can close them. A stream left open after a crash, a kill, a
 * lost machine or a lease that moved shows as still typing in its thread
 * until Slack gives up on it.
 *
 * The journal holds only Slack coordinates: a channel, a message and its
 * thread. Humagen keeps it for the app (`appstate.ts`), so the next process
 * finds it on whichever server it starts. A server that keeps none leaves
 * it in a small file beside the app (`fileJournal`), rewritten whole on
 * every change, through a rename, so a crash mid-write leaves the previous
 * version. One file serves one process.
 */

export interface OpenStream {
  channel: string;
  /** The streamed message, or `session:<thread>` for a session left working. */
  ts: string;
  /** The thread it answers in, so the session can be settled. */
  threadTs?: string;
  /** When it was opened, for the log. */
  at: string;
  /**
   * A session set to processing and not yet moved on, kept whether or not a
   * stream is open in it: a turn opens its stream only when it has something
   * to show, so a session can be working with no stream to close.
   */
  session?: true;
}

/** The journal's key for a session: its thread, or the whole channel in a code channel. */
export const sessionKey = (threadTs?: string) => `session:${threadTs ?? ""}`;

export interface Journal {
  open(stream: OpenStream): void;
  close(channel: string, ts: string): void;
  list(): OpenStream[];
}

/** Where an entry is kept: its channel and message. */
export const keyOf = (channel: string, ts: string) => `${channel}/${ts}`;

/** Where the journal lives by default: the user's state directory, one file per team. */
export function defaultJournalPath(team: string, env = process.env): string {
  const base = env.XDG_STATE_HOME?.trim() || join(homedir(), ".local", "state");
  return join(base, "humagen-slack", `streams-${team}.json`);
}

/** A journal in memory, for tests and for when no file may be written. */
export function memoryJournal(): Journal {
  const open = new Map<string, OpenStream>();
  return {
    open: (s) => void open.set(keyOf(s.channel, s.ts), s),
    close: (channel, ts) => void open.delete(keyOf(channel, ts)),
    list: () => [...open.values()],
  };
}

/**
 * A journal kept in a file. An unreadable or malformed file is reported
 * and treated as empty: the worst it costs is a stream left to Slack's own
 * timeout, which is what happens without a journal at all.
 */
export function fileJournal(path: string, log: (line: string) => void = () => {}): Journal {
  const open = new Map<string, OpenStream>();
  try {
    const raw = JSON.parse(readFileSync(path, "utf8")) as { streams?: OpenStream[] };
    for (const s of raw.streams ?? []) {
      if (typeof s?.channel === "string" && typeof s?.ts === "string") {
        open.set(keyOf(s.channel, s.ts), s);
      }
    }
  } catch (e) {
    if ((e as NodeJS.ErrnoException).code !== "ENOENT") {
      log(`stream journal ${path} could not be read, starting empty: ${(e as Error).message}`);
    }
  }
  const save = () => {
    try {
      mkdirSync(dirname(path), { recursive: true });
      const tmp = `${path}.${process.pid}.tmp`;
      writeFileSync(tmp, JSON.stringify({ streams: [...open.values()] }), { mode: 0o600 });
      renameSync(tmp, path);
    } catch (e) {
      // A journal that cannot be written never costs a turn.
      log(`stream journal ${path} could not be written: ${(e as Error).message}`);
    }
  };
  return {
    open(s) {
      open.set(keyOf(s.channel, s.ts), s);
      save();
    },
    close(channel, ts) {
      if (open.delete(keyOf(channel, ts))) save();
    },
    list: () => [...open.values()],
  };
}

/**
 * Slack, with every stream it opens recorded and every stream it closes
 * forgotten. A stop or an append Slack refuses because the stream is
 * already gone (its time ran out, or a person pressed Stop) also forgets it.
 * Any other failed stop leaves it for the next start. A session set to
 * processing is recorded too, and forgotten when a status call or a stream's
 * close moves it on.
 */
export function journaled(slack: SlackApi, journal: Journal): SlackApi {
  /** Forget the working session a stream's close moved on: its thread's, or its code channel's. */
  const settled = (channel: string, threadTs?: string) => {
    journal.close(channel, sessionKey(threadTs));
    journal.close(channel, sessionKey());
  };
  return {
    respond: (url, body) => slack.respond(url, body),
    async call<T>(
      method: string,
      args: Record<string, unknown> = {},
      signal?: AbortSignal,
    ): Promise<T> {
      if (method === "chat.stopStream" || method === "chat.appendStream") {
        const channel = String(args.channel);
        const ts = String(args.ts);
        const threadTs = journal.list().find((s) => s.channel === channel && s.ts === ts)?.threadTs;
        try {
          const done = await slack.call<T>(method, args, signal);
          if (method === "chat.stopStream") {
            journal.close(channel, ts);
            if ((args.session_status ?? "active") !== "processing") settled(channel, threadTs);
          }
          return done;
        } catch (e) {
          if (gone(e)) journal.close(channel, ts);
          throw e;
        }
      }
      const done = await slack.call<T>(method, args, signal);
      if (method === "agents.sessions.setStatus") {
        const channel = String(args.channel_id);
        const threadTs = typeof args.thread_ts === "string" ? args.thread_ts : undefined;
        if (args.status === "processing") {
          journal.open({
            channel,
            ts: sessionKey(threadTs),
            ...(threadTs ? { threadTs } : {}),
            at: new Date().toISOString(),
            session: true,
          });
        } else {
          journal.close(channel, sessionKey(threadTs));
        }
      }
      if (method === "chat.startStream") {
        const ts = (done as { ts?: string }).ts;
        if (ts) {
          journal.open({
            channel: String(args.channel),
            ts,
            ...(typeof args.thread_ts === "string" ? { threadTs: args.thread_ts } : {}),
            at: new Date().toISOString(),
          });
        }
      }
      return done;
    },
  };
}

/** Slack says the stream cannot be stopped because there is nothing left to stop. */
const GONE =
  /^(message_not_found|message_not_in_streaming_state|not_in_streaming_state|stream_not_found|cant_update_message|channel_not_found|is_archived|not_in_channel)$/;

function gone(e: unknown): boolean {
  return e instanceof SlackError && GONE.test(e.code);
}

/**
 * Close every stream a previous process left open, with a short note that
 * the answer was cut off; the close settles its session. A stream whose
 * close fails for want of the network is kept for the next start; one Slack
 * refuses outright is let go, since asking again would fail the same way,
 * and its session is left as it is: Slack closed it, and whoever did set the
 * session after. A session left working with no stream is set active.
 *
 * A thread whose run is still going (`working`) is followed on by the new
 * process, which posts the run's end there when it comes: its stream is
 * closed with a note that says so, and its session stays working, so Stop
 * stays available, until the end is posted.
 */
export async function recoverStreams(
  slack: SlackApi,
  journal: Journal,
  log: (line: string) => void = () => {},
  working: (channel: string, threadTs?: string) => boolean = () => false,
): Promise<number> {
  let closed = 0;
  const entries = journal.list();
  // Streams first: closing one settles its session, which then needs nothing more.
  for (const s of entries.filter((e) => !e.session)) {
    const at = { channel: s.channel, ts: s.ts };
    const goingOn = working(s.channel, s.threadTs);
    const note = goingOn ? words.resumed : words.interrupted;
    try {
      try {
        await slack.call("chat.stopStream", {
          ...at,
          chunks: [{ type: "markdown_text", text: note }],
          session_status: goingOn ? "processing" : "active",
        });
      } catch (e) {
        if (gone(e)) throw e;
        if (!(e instanceof SlackError)) throw e;
        // The workspace would not take the note on the stream: stop it bare, and say so beside it.
        await slack.call("chat.stopStream", {
          ...at,
          session_status: goingOn ? "processing" : "active",
        });
        if (s.threadTs) {
          await slack
            .call("chat.postMessage", {
              channel: s.channel,
              thread_ts: s.threadTs,
              text: note,
            })
            .catch(() => {});
        }
      }
      closed += 1;
      log(`closed a stream left open in ${s.channel} at ${s.ts} (opened ${s.at})`);
      // A session still working is kept: the process that follows its run on settles it.
      if (!goingOn) {
        journal.close(s.channel, sessionKey(s.threadTs));
        journal.close(s.channel, sessionKey());
      }
    } catch (e) {
      if (!(e instanceof SlackError)) {
        log(
          `a stream left open in ${s.channel} at ${s.ts} could not be closed yet: ${(e as Error).message}`,
        );
        continue;
      }
      log(`a stream left open in ${s.channel} at ${s.ts} is gone: ${e.code}`);
    }
    journal.close(s.channel, s.ts);
  }
  for (const s of journal.list().filter((e) => e.session && !working(e.channel, e.threadTs))) {
    const args = { channel_id: s.channel, status: "active" };
    try {
      try {
        await slack.call(
          "agents.sessions.setStatus",
          s.threadTs ? { ...args, thread_ts: s.threadTs } : args,
        );
      } catch (e) {
        // A code channel's session is the channel: it takes no thread.
        if (!(e instanceof SlackError) || e.code !== "thread_ts_not_allowed") throw e;
        await slack.call("agents.sessions.setStatus", args);
      }
      log(`settled a session left working in ${s.channel} (since ${s.at})`);
    } catch (e) {
      if (!(e instanceof SlackError)) {
        log(
          `a session left working in ${s.channel} could not be settled yet: ${(e as Error).message}`,
        );
        continue;
      }
      log(`session status skipped: ${e.message}`);
    }
    journal.close(s.channel, s.ts);
  }
  return closed;
}
