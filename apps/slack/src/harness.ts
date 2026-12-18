/**
 * Test doubles for both sides of the app: a Slack that records every call and
 * a humagen whose runs the test drives one event at a time. Every id here is
 * made up.
 */
import {
  type AnswerRequest,
  type BatchAnswerRequest,
  type Http,
  mailTransport,
  type Run,
  type RunEvent,
} from "@humagen/adapter";
import { App, type AppOptions } from "./app.tsx";
import {
  type ActAs,
  type Agent,
  type AppRecord,
  type AppStateApi,
  type Binding,
  type ClientRecord,
  type Humagen,
  HumagenError,
  type InboxNotice,
  type LinkedAccount,
  type Receipt,
  type RunRequest,
  type StreamItem,
  THREAD_BEFORE_SESSIONS,
  type ThreadPosted,
  type ThreadPostRequest,
  type WireMessage,
  type WireProject,
} from "./humagen.ts";
import { runId, tagId } from "./keys.ts";

/** A run asked for: the body and the key, as `createRun` takes them. */
export interface Asked extends RunRequest {
  idempotencyKey: string;
}

import { type Envelope, type SlackApi, SlackError } from "./slack.ts";

export const TEAM = "T01ABCDEF";
export const OTHER_TEAM = "T09ZZZZZZ";
export const CHANNEL = "C01ABCDEF";

/** Whether Slack ts a was posted before b: seconds, a dot, then microseconds. */
function olderTs(a: string, b: string): boolean {
  const key = (ts: string) => {
    const [secs = "0", micros = ""] = ts.split(".");
    return BigInt(secs) * 1_000_000n + BigInt(`${micros}000000`.slice(0, 6));
  };
  return key(a) < key(b);
}
export const DM = "D01ABCDEF";
export const USER = "U01ABCDEF";
export const OTHER_USER = "U02ABCDEF";
export const BOT = "U00BOTBOT";
export const SUBJECT = "svc-slack";

export interface Call {
  method: string;
  args: Record<string, unknown>;
}

/** One change of an agent session's status, and the call that made it. */
export interface SessionChange {
  /** The session: `channel/thread`, or `channel/` for a whole code channel. */
  session: string;
  status: string;
  by: string;
}

/**
 * A Slack that answers every call and remembers it. It keeps what Slack
 * keeps about agent sessions and streams (docs.slack.dev/ai/agent-sessions):
 *
 * - Three calls set a session's status: `agents.sessions.setStatus`,
 *   `chat.startStream` (processing) and `chat.stopStream` (its
 *   `session_status`, active when left out). `assistant.threads.setStatus`
 *   reaches it through Slack's bridge: words set processing, "" sets active.
 * - A stream Slack closed refuses appends and stops with
 *   `message_not_in_streaming_state`: one whose time ran out (`expire`, or
 *   10 minutes on `now` when a test gives the fake a clock, which also sets
 *   the session active) or one a person stopped (`pressStop`).
 * - A code channel (`codeChannels`) is one session: its status takes no
 *   thread, and every stream in it belongs to that one session.
 * - An append or a stop that names no message is refused.
 */
export class FakeSlack implements SlackApi {
  readonly channels = new Map<string, Record<string, unknown>>();
  readonly calls: Call[] = [];
  readonly responses: { url: string; body: Record<string, unknown> }[] = [];
  /** Methods that fail, by error code. A function decides per call. */
  failing: Record<string, string | ((args: Record<string, unknown>) => string | undefined)> = {};
  /** What `conversations.replies` reads of each thread, by `channel/ts`. */
  readonly replies = new Map<string, { ts: string; user?: string; text?: string }[]>();
  /** Who `users.info` says each Slack person is, by display name. */
  readonly users = new Map<string, string>();
  /** Each change of a session's status, in order, whichever call made it. */
  readonly sessionChanges: SessionChange[] = [];
  /** Channels that are code channels: the whole channel is one session. */
  readonly codeChannels = new Set<string>();
  /** The clock streams age by. Without one, a stream's time never runs out on its own. */
  now?: () => number;
  private readonly sessions = new Map<string, string>();
  /** Every stream opened, by its message, and whether Slack still takes appends to it. */
  private readonly streams = new Map<
    string,
    { session: string; open: boolean; openedAt: number }
  >();

  /** A session's key: its thread, or the whole channel in a code channel. */
  private where(channel: unknown, thread: unknown): string {
    const c = String(channel);
    if (this.codeChannels.has(c)) return `${c}/`;
    return `${c}/${typeof thread === "string" ? thread : ""}`;
  }
  private clock = 1_800_000_000;

  private setSession(session: string, status: string, by: string) {
    if (this.sessions.get(session) === status) return;
    this.sessions.set(session, status);
    this.sessionChanges.push({ session, status, by });
  }

  /** A session's status now, or undefined before anything set it. */
  sessionOf(channel: string, threadTs?: string): string | undefined {
    return this.sessions.get(this.where(channel, threadTs));
  }

  /** The streamed messages Slack still takes appends to. */
  get openStreams(): string[] {
    return [...this.streams].filter(([, s]) => s.open).map(([ts]) => ts);
  }

  /** A stream's time ran out: Slack keeps what it shows, refuses the rest, and sets the session active. */
  expire(ts: string) {
    const s = this.streams.get(ts);
    if (!s?.open) return;
    s.open = false;
    this.setSession(s.session, "active", "timeout");
  }

  /**
   * A person pressed Stop in a thread: Slack closes the app's open streams
   * there and leaves the session's status to the app. The messages it
   * closed are what `agent_session_stopped` names in `streaming_message_ts`.
   */
  pressStop(channel: string, threadTs?: string): string[] {
    // A code channel's press names no thread: it covers every stream in the channel.
    const at = (session: string) =>
      threadTs === undefined
        ? session.startsWith(`${channel}/`)
        : session === this.where(channel, threadTs);
    const closed: string[] = [];
    for (const [ts, s] of this.streams) {
      if (!s.open || !at(s.session)) continue;
      s.open = false;
      closed.push(ts);
    }
    return closed;
  }

  /** What Slack does to sessions and streams on a call it takes. */
  private keep(method: string, args: Record<string, unknown>) {
    if (method === "agents.sessions.setStatus") {
      if (this.codeChannels.has(String(args.channel_id)) && args.thread_ts) {
        throw new SlackError(method, "thread_ts_not_allowed");
      }
      this.setSession(this.where(args.channel_id, args.thread_ts), String(args.status), method);
    } else if (method === "assistant.threads.setStatus") {
      this.setSession(
        this.where(args.channel_id, args.thread_ts),
        args.status ? "processing" : "active",
        method,
      );
    } else if (method === "chat.appendStream" || method === "chat.stopStream") {
      if (!args.ts) throw new SlackError(method, "invalid_arguments");
      const s = this.streams.get(String(args.ts));
      // Slack ends a stream 10 minutes after it opened, however busy it was.
      if (s?.open && this.now && this.now() - s.openedAt >= 10 * 60_000)
        this.expire(String(args.ts));
      if (s && !s.open) throw new SlackError(method, "message_not_in_streaming_state");
      if (s && method === "chat.stopStream") {
        s.open = false;
        this.setSession(s.session, String(args.session_status ?? "active"), method);
      }
    }
  }

  async call<T>(method: string, args: Record<string, unknown> = {}): Promise<T> {
    this.calls.push({ method, args });
    const fail = this.failing[method];
    const code = typeof fail === "function" ? fail(args) : fail;
    if (code) throw new SlackError(method, code);
    this.keep(method, args);
    if (method === "reactions.get")
      return {
        channel: args.channel,
        message: this.replies.get(String(args.channel))?.find((m) => m.ts === args.timestamp),
      } as T;
    if (method === "conversations.history")
      return { ok: true, messages: this.replies.get(String(args.channel)) ?? [] } as T;
    if (method === "conversations.info")
      return { ok: true, channel: this.channels.get(String(args.channel)) } as T;
    if (method === "conversations.replies") {
      return { ok: true, messages: this.replies.get(`${args.channel}/${args.ts}`) ?? [] } as T;
    }
    if (method === "views.open") return { ok: true, view: { id: "V01" } } as T;
    if (method === "canvases.create") return { ok: true, canvas_id: "F01" } as T;
    if (method === "users.info") {
      const name = this.users.get(String(args.user));
      return { ok: true, ...(name ? { user: { profile: { display_name: name } } } : {}) } as T;
    }
    if (method === "chat.startStream" || method === "chat.postMessage") {
      this.clock += 1;
      const channel = String(args.channel).startsWith("U") ? DM : args.channel;
      const ts = `${this.clock}.000100`;
      if (method === "chat.startStream") {
        const session = this.where(args.channel, args.thread_ts);
        this.streams.set(ts, { session, open: true, openedAt: this.now?.() ?? 0 });
        this.setSession(session, "processing", method);
      }
      return { ok: true, ts, channel } as T;
    }
    return { ok: true } as T;
  }

  async respond(url: string, body: Record<string, unknown>) {
    this.responses.push({ url, body });
  }

  /** The names of the calls made, in order. */
  get methods(): string[] {
    return this.calls.map((c) => c.method);
  }

  of(method: string): Record<string, unknown>[] {
    return this.calls.filter((c) => c.method === method).map((c) => c.args);
  }

  /**
   * Session statuses as a person sees them change, in order, whichever call
   * changed them: each change once.
   */
  get statuses(): string[] {
    return this.sessionChanges.map((c) => c.status);
  }

  /** Everything streamed as answer text, joined. */
  get streamed(): string {
    return this.of("chat.appendStream")
      .flatMap((a) => a.chunks as { type: string; text?: string }[])
      .filter((c) => c.type === "markdown_text")
      .map((c) => c.text ?? "")
      .join("");
  }
}

/** A queue a test can push into and an async reader can drain. */
class Feed<T> {
  private readonly items: T[] = [];
  private waiters: (() => void)[] = [];
  push(item: T) {
    this.items.push(item);
    for (const w of this.waiters.splice(0)) w();
  }
  async *read(signal: AbortSignal): AsyncGenerator<T> {
    for (;;) {
      while (this.items.length > 0) yield this.items.shift() as T;
      if (signal.aborted) return;
      await new Promise<void>((resolve) => {
        this.waiters.push(resolve);
        signal.addEventListener("abort", () => resolve(), { once: true });
      });
      if (signal.aborted && this.items.length === 0) return;
    }
  }
}

const terminalStatus = (s: Run["status"]) => s === "completed" || s === "failed" || s === "stopped";

/** A humagen that keeps runs, conversations and an inbox in memory, shaped like the real API. */
/**
 * The server's app state, as `/api/v1/me/app-state` keeps it: one app's
 * records by scope, kind and key. Two FakeHumagens given one are two
 * processes of the app on one server, before and after a lease moves.
 */
export class FakeAppState {
  readonly records = new Map<string, AppRecord>();
  /** Set to answer as a server older than the routes: 404. */
  missing = false;
  /** Set to refuse every write, as a database that cannot be reached would. */
  failWrites = false;
  /** Every write, in order: "PUT scope/kind/key" or "DELETE scope/kind/key". */
  readonly writes: string[] = [];

  api(): AppStateApi {
    const at = (scope: string, kind: string) => `${scope}/${kind}/`;
    const gone = () => new HumagenError(404, "no such route", undefined, "no_such_route");
    return {
      list: async (scope, kind) => {
        if (this.missing) throw gone();
        return [...this.records]
          .filter(([k]) => k.startsWith(at(scope, kind)))
          .map(([, r]) => structuredClone(r));
      },
      put: async (scope, kind, key, value) => {
        if (this.missing) throw gone();
        this.writes.push(`PUT ${at(scope, kind)}${key}`);
        if (this.failWrites) throw new HumagenError(500, "app state could not be read or kept");
        this.records.set(`${at(scope, kind)}${key}`, {
          key,
          value: structuredClone(value),
          updated_at: new Date().toISOString(),
        });
      },
      remove: async (scope, kind, key) => {
        if (this.missing) throw gone();
        this.writes.push(`DELETE ${at(scope, kind)}${key}`);
        if (this.failWrites) throw new HumagenError(500, "app state could not be read or kept");
        this.records.delete(`${at(scope, kind)}${key}`);
      },
    };
  }
}

export class FakeHumagen implements Humagen {
  /** The server's app state. Give two of them one to share it. */
  appStore = new FakeAppState();
  get appState(): AppStateApi {
    return this.appStore.api();
  }
  async getRunFor(id: string, _as: ActAs) {
    return this.runs.get(id) ?? null;
  }
  connectionCalls: { provider: string; ref?: string; as: ActAs }[] = [];
  async connections(_as: ActAs) {
    return { providers: [{ provider: "github", connected: false }], references: [], values: false };
  }
  async connect(provider: string, ref: string, as: ActAs) {
    this.connectionCalls.push({ provider, ref, as });
  }
  async disconnect(provider: string, as: ActAs) {
    this.connectionCalls.push({ provider, as });
  }
  readonly feedback: { run: string; body: import("./humagen.ts").FeedbackInput }[] = [];
  async saveFeedback(run: string, body: import("./humagen.ts").FeedbackInput) {
    this.feedback.push({ run, body });
  }
  readonly runs = new Map<string, Run>();
  /** Every turn asked for, including ones that joined an existing run. */
  readonly asked: Asked[] = [];
  /** Turns that started a run. */
  readonly started: Asked[] = [];
  readonly stops: string[] = [];
  readonly resolved: { id: string; path: string; body: unknown }[] = [];
  agentList: Agent[] = [
    { name: "lead", description: "Takes a request and may call the helper." },
    { name: "helper", description: "Does one piece of work for the lead." },
  ];
  clients = new Map<string, ClientRecord>();
  /** Inbox messages as the platform sends them. */
  readonly mailbox = new Map<string, Record<string, unknown>>();
  /** Set to refuse the next turn, as a limit would. */
  refuse: HumagenError | null = null;
  /** Set to make stop fail. */
  stopFails = false;
  /** Every answer asked for, and for whom. */
  readonly answered: { answer: AnswerRequest; as: ActAs }[] = [];
  /** Every batch of answers asked for, and for whom. */
  readonly batches: { batch: BatchAnswerRequest; as: ActAs }[] = [];
  /**
   * What a batch says of a question, by its id, instead of answering it: a
   * refusal and its reason, or what was recorded before (`by`).
   */
  readonly batchSays = new Map<string, { status: string; reason?: string; by?: string }>();
  /** Set to make the next batch fail as a whole. */
  refuseBatch: HumagenError | null = null;
  /** Every message posted from a Slack thread, in order. */
  readonly posts: ThreadPostRequest[] = [];
  /** Slack threads that began with a message addressed to the app, as the platform records them. */
  readonly addressed = new Set<string>();
  /**
   * Who each addressed Slack thread listens to, as the platform records it:
   * the person whose mention a run there answered most recently (completed
   * with words in its answer), and that mention's ts. A refused mention, a
   * failed run, or one still quiet or parked answered nothing, an answer to
   * an older mention than the listener's own changes nothing, and a heard
   * reply that tags no agent never moves it.
   */
  readonly listening = new Map<string, { user: string; ts: string }>();
  /** Each run started from a Slack message: its thread, who asked and the message's ts. */
  private readonly askedIn = new Map<string, { where: string; user: string; ts: string }>();
  /** Whether the agent says a message that addressed nobody calls for it. Tests set it. */
  callsFor: (text: string) => boolean = () => true;
  /** The humagen thread each Slack thread is, by client, channel and ts. */
  private readonly surfaces = new Map<string, string>();
  /** Each message posted, by its ts: what it did. */
  private readonly postedOnce = new Map<string, ThreadPosted>();
  /** Set to make an untagged message start nothing, as a project with no default does. */
  noDefault = false;
  /** The Slack channels each client is bound to. */
  readonly bound = new Map<string, Binding[]>();
  /** The announcement each humagen thread was started from, by thread. */
  readonly seeded = new Map<string, string>();
  /** Where the app recorded it posted each inbox message. */
  readonly deliveries: { message: string; client: string; channel: string; ts: string }[] = [];
  /** Each mapped person's own inbox, by subject, as act_as reads it. */
  readonly personal = new Map<string, Record<string, unknown>[]>();
  /** Every inbox read made for someone, and for whom. */
  readonly readFor: ActAs[] = [];
  /** Each inbox page asked for, in order. */
  readonly inboxQueries: {
    state?: string;
    kind?: string;
    needs?: boolean;
    news?: boolean;
    limit?: number;
  }[] = [];
  /** Each mapped person's projects, by subject: every one they see, `mine` on those that name them. */
  readonly projects = new Map<string, WireProject[]>();
  /** Every projects read made for someone, and for whom. */
  readonly projectsReadFor: ActAs[] = [];
  /** Set to refuse the next answer, as humagen does someone who may not answer. */
  refuseAnswer: HumagenError | null = null;
  /**
   * Set to the question's inbox message, settled, to answer as the real route
   * does once a question is no longer waiting: 200 with what was recorded.
   */
  recorded: Record<string, unknown> | null = null;
  /**
   * Set when the app's own credential is a person, as under dev sign-in: what
   * it asks as itself then acts for that person, as humagen's ActorOf records it.
   */
  person = false;
  private readonly feeds = new Map<string, Feed<StreamItem>>();
  private readonly notes = new Feed<InboxNotice>();
  private seq = new Map<string, number>();
  /**
   * humagen's clock, which the app's is too (world()). It starts after every
   * fixture's own times, so what the fake records, such as a receipt, comes
   * after the messages it is about, as it does in humagen.
   */
  private clock = Date.parse("2026-10-09T01:00:00Z");

  private at() {
    this.clock += 1000;
    return new Date(this.clock).toISOString();
  }

  /** What time it is for humagen, as the app reads it. */
  now() {
    return this.clock;
  }

  /** Move humagen's clock, and so the app's, on by `ms`. */
  advance(ms: number) {
    this.clock += ms;
  }

  /** A time some way back on humagen's clock, for a message raised then. */
  ago(ms: number) {
    return new Date(this.clock - ms).toISOString();
  }

  private feed(id: string) {
    let f = this.feeds.get(id);
    if (!f) {
      f = new Feed();
      this.feeds.set(id, f);
    }
    return f;
  }

  async getMe() {
    return {
      principal: { subject: SUBJECT, tenant: "acme", kind: "machine" as const },
      permissions: ["runs:read", "runs:write", "agents:read"],
    };
  }
  /** Each agent's look, by handle, as the agent list gives it. */
  looks: Record<string, { display_name?: string }> = {};
  async listAgents() {
    return {
      agents: this.agentList.map((spec) => ({ spec, rev: 1 })),
      builtin: [],
      looks: this.looks,
    };
  }
  async getClient(id: string) {
    return this.clients.get(id) ?? null;
  }
  /** The Slack accounts people linked, by client, as the platform lists them. */
  links = new Map<string, LinkedAccount[]>();
  /** What the next link read answers instead, as a failing platform would. */
  refuseLinks: HumagenError | null = null;
  async linkedAccount(id: string, user: string) {
    if (this.refuseLinks) throw this.refuseLinks;
    return this.links.get(id)?.find((a) => a.id === user) ?? null;
  }
  /** As the platform reads a Slack user: the person who linked them, else the client's map. */
  private personFor(client: string, user: string): string | undefined {
    const linked = this.links.get(client)?.find((a) => a.id === user)?.subject;
    return linked ?? this.clients.get(client)?.slack?.people?.[user];
  }

  async createRun(body: RunRequest, key = "random"): Promise<Run> {
    const t: Asked = { ...body, idempotencyKey: key };
    this.asked.push(t);
    if (this.refuse) {
      const e = this.refuse;
      this.refuse = null;
      throw e;
    }
    // As the real route does: a person the client maps is the run's actor, so
    // it acts for them; anyone else is asked for by the app, for nobody.
    let actor: Run["actor"] = this.person
      ? { id: SUBJECT, display: "Developer", user: SUBJECT }
      : { id: SUBJECT, bot: true };
    if (t.act_as) {
      const person = this.personFor(t.act_as.client, t.act_as.user);
      if (!person) throw new HumagenError(403, "this client does not map that person");
      actor = { id: person, display: person, user: person };
    } else if (t.asked_by) {
      // As the real route does: a run for nobody at a person's asking, who must be mapped.
      if (!this.personFor(t.asked_by.client, t.asked_by.user))
        throw new HumagenError(403, "this client does not map that person");
    } else if ([...this.clients.values()].some((c) => c.slack?.machine === SUBJECT)) {
      // As the real route does: a Slack app's credential starts nothing as itself.
      throw new HumagenError(403, "a Slack app starts work only for a person its client maps");
    }
    const id = runId("acme", SUBJECT, t.idempotencyKey);
    const existing = this.runs.get(id);
    if (existing) return existing;
    const prev = t.after ? this.runs.get(t.after) : undefined;
    if (t.after && !prev) throw new HumagenError(404, "not found");
    // As the platform does: a turn asked again after one that answered
    // nothing, for the same person, answers that turn's message.
    const was = t.after ? this.askedIn.get(t.after) : undefined;
    if (
      was &&
      (prev?.status === "failed" || prev?.status === "stopped") &&
      prev.actor?.user &&
      prev.actor.user === actor.user
    )
      this.askedIn.set(id, was);
    const now = this.at();
    const run: Run = {
      id,
      tag_id: tagId(SUBJECT, t.idempotencyKey),
      tenant: "acme",
      // An empty agent leaves it to the default the platform's projects set, here lead.
      agent: t.agent || "lead",
      rev: 1,
      origin: "api",
      text: t.text,
      actor,
      root: id,
      depth: 0,
      thread: prev?.thread ?? id,
      ...(t.after ? { prev: t.after } : {}),
      lease: 0,
      granted: 0,
      calls: 0,
      status: "accepted",
      created_at: now,
      updated_at: now,
    };
    this.runs.set(id, run);
    this.started.push(t);
    return run;
  }

  async getRun(id: string) {
    return this.runs.get(id) ?? null;
  }

  /**
   * As the platform does for the client's machine: the Slack thread is one
   * humagen thread, each message is posted once by its ts, and a message tags
   * an agent by its name, a person by @handle, or else the default answers.
   */
  /** Which route each post came by, in order: the threads route or the sessions route. */
  readonly routes: ("thread" | "session")[] = [];
  /** How many session posts were refused for a thread from before sessions. */
  refusedSessions = 0;

  /** The Slack threads (`<client>/<channel>/<thread ts>`) that are root sessions. */
  private readonly sessions = new Set<string>();

  /**
   * As the platform does: the same post, kept as a root session. A thread
   * that started as a conversation stays one: it is refused with the code
   * that says so, and nothing is kept.
   */
  async postSession(body: ThreadPostRequest): Promise<ThreadPosted> {
    const s = body.surface;
    const where = `${s.client}/${s.channel}/${s.ts}`;
    if (this.surfaces.has(where) && !this.sessions.has(where)) {
      this.refusedSessions++;
      throw new HumagenError(
        409,
        "this thread started before sessions; post to it as a conversation, or start a new thread",
        undefined,
        THREAD_BEFORE_SESSIONS,
      );
    }
    const posted = await this.postThread(body);
    this.routes[this.routes.length - 1] = "session";
    this.sessions.add(where);
    return posted;
  }

  async postThread(body: ThreadPostRequest): Promise<ThreadPosted> {
    this.routes.push("thread");
    const client = this.clients.get(body.surface.client);
    if (!client || client.slack?.machine !== SUBJECT) throw new HumagenError(404, "not found");
    if (!this.personFor(client.id, body.act_as.user)) {
      throw new HumagenError(403, "that person is not mapped to anyone in this workspace");
    }
    this.posts.push(body);
    const s = body.surface;
    const once = `${s.client}/${s.channel}/${s.ts}/${s.message ?? s.ts}`;
    const before = this.postedOnce.get(once);
    if (before) return { ...before, repeated: true };
    const where = `${s.client}/${s.channel}/${s.ts}`;
    const bound = (this.bound.get(s.client) ?? []).find((b) => b.slack_channel === s.channel);
    let thread = this.surfaces.get(where);
    // As the platform does: a message that addressed nobody is taken only in
    // a thread that began with one addressed to the app, and starts none.
    if (body.listen && (!thread || this.listening.get(where)?.user !== body.act_as?.user)) {
      this.posts.pop();
      this.routes.pop();
      throw new HumagenError(409, "nobody is listening in this thread: mention the app to ask it");
    }
    if (!thread) {
      // As the platform does: a Slack thread under a post this app recorded
      // is that announcement's while the Slack channel is bound to its
      // project, and there one withdrawn starts nothing.
      const receipt = this.deliveries.find(
        (d) => d.client === s.client && d.channel === s.channel && d.ts === s.ts,
      );
      const found = receipt && this.mailbox.get(receipt.message);
      const source = found?.source as { project?: string } | undefined;
      const seed = bound && source?.project === bound.project ? found : undefined;
      if (seed && seed.state !== "open") {
        throw new HumagenError(
          410,
          "a reply to this announcement starts nothing: it was withdrawn",
        );
      }
      thread = `th-${String(this.surfaces.size + 1).padStart(16, "0")}`;
      this.surfaces.set(where, thread);
      if (!body.post_only && !s.channel.startsWith("D") && (s.message ?? s.ts) === s.ts)
        this.addressed.add(where);
      if (receipt && seed) this.seeded.set(thread, receipt.message);
    }
    const n = [...this.postedOnce.keys()].filter((k) => k.startsWith(`${where}/`)).length + 1;
    const message = { id: `m-${n}`, text: body.text.replaceAll(`<@${s.app_user}>`, "").trim() };
    const posted: ThreadPosted = {
      thread: {
        id: thread,
        project: bound?.project ?? "",
        channel: bound?.channel ?? "general",
        visibility: s.channel.startsWith("D") ? "private" : "shared",
      },
      message,
      runs: [],
      notified: [],
      refused: [],
      rule: "default",
    };
    const tagged = this.agentList.find((a) =>
      new RegExp(`(^|\\s)@${a.name}\\b`).test(message.text),
    );
    const person = /(^|\s)@([a-z][a-z0-9-]*)/.exec(message.text)?.[2];
    if (body.post_only || (body.listen && !this.callsFor(message.text))) posted.rule = "post_only";
    else if (tagged) posted.rule = "tagged";
    else if (person) {
      posted.rule = "people";
      posted.notified = [person];
    } else if (this.noDefault) {
      posted.rule = "none";
      posted.reason = "Nobody answers untagged messages here. Tag an agent with @.";
    }
    if (posted.rule === "tagged" || posted.rule === "default") {
      const agent = tagged?.name ?? client.default_agent ?? "lead";
      const run = await this.createRun(
        { agent, text: message.text, act_as: body.act_as },
        `thread-${thread}-${message.id}-${agent}`,
      );
      // Only a mention (or a message that tags an agent) asks: a heard reply's
      // answer does not move whom the thread listens to.
      if (!body.listen || tagged)
        this.askedIn.set(run.id, { where, user: body.act_as?.user ?? "", ts: s.message ?? s.ts });
      this.set(run.id, { thread, message: message.id });
      posted.runs = [this.runs.get(run.id) as Run];
    }
    this.postedOnce.set(once, posted);
    return posted;
  }

  /** Every approval mode set, in order, and for whom. */
  readonly modes: { thread: string; mode: "ask" | "auto"; run: string; as: ActAs }[] = [];
  /** What the platform says to the next mode set, as a refusal would: a status and its words. */
  refuseMode: { status: number; message: string } | null = null;
  /** As the platform does: only for a person the client maps, as them. */
  async setApprovalMode(thread: string, mode: "ask" | "auto", as: ActAs, run: string) {
    const client = this.clients.get(as.client);
    if (!client || !this.personFor(as.client, as.user))
      throw new HumagenError(403, "that person is not mapped to anyone in this workspace");
    if (this.refuseMode) throw new HumagenError(this.refuseMode.status, this.refuseMode.message);
    this.modes.push({ thread, mode, as, run });
    return {
      id: thread,
      ...(mode === "auto" ? { approval: { mode, by: this.personFor(as.client, as.user) } } : {}),
    };
  }

  /** How many reads of one message fail next, as when humagen is restarting. */
  failReads = 0;

  async getInboxMessage(id: string) {
    if (this.failReads > 0) {
      this.failReads--;
      throw new HumagenError(503, "humagen is restarting");
    }
    // A copy, as a read over HTTP is: a later change does not reach it.
    const m = this.mailbox.get(id) as WireMessage | undefined;
    return m ? structuredClone(m) : null;
  }

  /** The title each conversation was given, by thread. */
  readonly titles = new Map<string, string>();
  async threadTitle(id: string) {
    return this.titles.get(id) ?? null;
  }

  /** The surface of each humagen thread the fake started from one. */
  async threadSurface(id: string) {
    for (const [where, thread] of this.surfaces) {
      if (thread !== id) continue;
      const [client = "", channel = "", ts = ""] = where.split("/");
      return { client, channel, ts };
    }
    return null;
  }

  async inboxMessageFor(id: string, actAs: ActAs) {
    this.readFor.push(actAs);
    const subject = this.personFor(actAs.client, actAs.user);
    const m = subject ? (this.personal.get(subject) ?? []).find((x) => x.id === id) : undefined;
    return (m as WireMessage | undefined) ?? null;
  }

  /** Every action taken for someone on their own messages. */
  readonly resolvedFor: { id: string; part: string; body: Record<string, unknown>; as: ActAs }[] =
    [];

  async resolveFor(id: string, part: string, body: Record<string, unknown>, actAs: ActAs) {
    this.resolvedFor.push({ id, part, body, as: actAs });
    const subject = this.personFor(actAs.client, actAs.user) ?? "";
    const m = (this.personal.get(subject) ?? []).find((x) => x.id === id);
    if (!m) throw new HumagenError(404, "not found");
    m.state = "resolved";
    m.parts = (m.parts as Record<string, unknown>[]).map((p) =>
      p.id === part
        ? {
            ...p,
            state: "resolved",
            actions: [],
            outcome: { action: body.action, by: subject, at: this.at() },
          }
        : p,
    );
    return m as WireMessage;
  }

  async deliveryAllowed(_client: string, _channel: string, _run: string, _ts?: string) {
    return true;
  }
  async bindings(client: string) {
    if (!this.clients.has(client)) throw new HumagenError(404, "not found");
    return this.bound.get(client) ?? [];
  }

  /** Set to make the next receipt fail, as when humagen goes away after a post. */
  refuseDelivery: HumagenError | null = null;

  /**
   * As the real route does: the same post recorded again moves the receipt's
   * time on only when the message changed since, and otherwise changes nothing.
   */
  async recordDelivery(message: string, client: string, at: { channel: string; ts: string }) {
    if (this.refuseDelivery) {
      const e = this.refuseDelivery;
      this.refuseDelivery = null;
      throw e;
    }
    const m = this.mailbox.get(message);
    const have = (m?.deliveries as Record<string, Receipt> | undefined)?.[client];
    if (
      have?.channel === at.channel &&
      have.ts === at.ts &&
      !(Date.parse(String(m?.updated_at)) > Date.parse(have.at ?? ""))
    )
      return;
    this.deliveries.push({ message, client, ...at });
    if (m)
      m.deliveries = { ...((m.deliveries as object) ?? {}), [client]: { ...at, at: this.at() } };
  }

  /** Every read of a project's announcements, by project. */
  readonly newsReads: string[] = [];

  /** How many reads of a project's announcements fail next, as when humagen is restarting. */
  failNews = 0;
  /** Projects whose inbox the app's machine may not read: 404, as for a project it cannot see. */
  readonly unseen = new Set<string>();

  /** As the project's inbox pages them for the app's machine: newest first, withdrawn ones too. */
  async announcements(project: string, limit: number) {
    this.newsReads.push(project);
    if (this.failNews > 0) {
      this.failNews--;
      throw new HumagenError(503, "humagen is restarting");
    }
    if (this.unseen.has(project)) throw new HumagenError(404, "no such project");
    return [...this.mailbox.values()]
      .filter(
        (m) => m.kind === "announcement" && (m.source as { project?: string })?.project === project,
      )
      .sort((a, b) => Date.parse(String(b.at)) - Date.parse(String(a.at)))
      .slice(0, limit) as WireMessage[];
  }

  /**
   * Change a message for everyone, as humagen does, without telling anyone: a
   * notice the stream would have carried while the app was not listening.
   */
  quietly(id: string, change: Record<string, unknown>) {
    const m = this.mailbox.get(id);
    if (m) Object.assign(m, change, { updated_at: this.at() });
  }

  async inboxFor(
    actAs: ActAs,
    query: { state?: string; kind?: string; needs?: boolean; news?: boolean; limit?: number },
  ) {
    this.readFor.push(actAs);
    this.inboxQueries.push(query);
    const subject = this.personFor(actAs.client, actAs.user);
    if (!subject)
      throw new HumagenError(403, "that person is not mapped to anyone in this workspace");
    const all = this.personal.get(subject) ?? [];
    // A posted announcement is news; an agent's draft, which waits on its
    // owners, is not, though it shares the kind.
    const drafted = (m: Record<string, unknown>) =>
      Array.isArray(m.parts) && m.parts.some((p) => (p as { type?: unknown }).type === "draft");
    const posted = (m: Record<string, unknown>) => m.kind === "announcement" && !drafted(m);
    const mine = all.filter(
      (m) =>
        (!query.kind || m.kind === query.kind) &&
        (!query.needs || !posted(m)) &&
        (!query.news || posted(m)) &&
        (query.state === "all" || m.state === (query.state ?? "open")),
    );
    // The counts are the whole inbox's, as humagen's are: posted announcements
    // count only as updates, and an agent's draft counts as open.
    const open = all.filter((m) => m.state === "open");
    const news = open.filter(posted);
    return {
      messages: mine.slice(0, query.limit ?? 50),
      open: open.length - news.length,
      unread: open.filter((m) => !news.includes(m) && m.unread).length,
      updates: news.filter((m) => m.unread).length,
    };
  }

  async projectsFor(actAs: ActAs) {
    this.projectsReadFor.push(actAs);
    const subject = this.personFor(actAs.client, actAs.user);
    if (!subject)
      throw new HumagenError(403, "that person is not mapped to anyone in this workspace");
    const seen = this.projects.get(subject);
    if (!seen) throw new HumagenError(403, "that person cannot read projects");
    return seen;
  }

  async getThread(id: string) {
    const turns = [...this.runs.values()].filter((r) => r.thread === id);
    return turns.length > 0 ? { turns } : null;
  }

  runEvents(run: { id: string }, options: { signal?: AbortSignal }) {
    return this.feed(run.id).read(options.signal ?? new AbortController().signal);
  }

  /** What the app does each time its notices stream opens, for reopen(). */
  private opened: (() => void) | undefined;

  notices(options: { signal?: AbortSignal; opened?: () => void }) {
    this.opened = options.opened;
    const read = this.notes.read(options.signal ?? new AbortController().signal);
    options.opened?.();
    return read;
  }

  /** The notices stream reconnects, having carried nothing while it was closed. */
  reopen() {
    this.opened?.();
  }

  /**
   * As the real route does: a run that has ended is returned as it is (200),
   * and one still going is marked stopping and returned at once (202). The
   * runtime then ends it a moment later with lifecycle.stopped, carrying what
   * it had said, unless `stopsFinishFirst` makes it complete instead.
   */
  async stopRun(id: string): Promise<Run> {
    this.stops.push(id);
    if (this.stopFails) throw new HumagenError(500, "something went wrong on our side");
    const run = this.runs.get(id);
    if (!run) throw new HumagenError(404, "not found");
    if (terminalStatus(run.status)) return run;
    if (!run.stopping) {
      this.set(id, { stopping: true, stop_requested_at: this.at() });
      setTimeout(() => this.confirmStop(id), this.stopDelayMs);
    }
    return this.runs.get(id) as Run;
  }

  /**
   * As the real route does: each named question is answered as the person
   * the client maps, unless `batchSays` says what becomes of it instead.
   */
  async answerQuestions(batch: BatchAnswerRequest, as: ActAs) {
    this.batches.push({ batch, as });
    if (this.refuseBatch) {
      const e = this.refuseBatch;
      this.refuseBatch = null;
      throw e;
    }
    const person = this.personFor(as.client, as.user) ?? as.user;
    const message = (id: string, action: string, by: string) => ({
      parts: [
        {
          id: "p",
          type: "approval",
          question: { id, kind: "approval", prompt: "", tool: { name: "t", arguments: {} } },
          outcome: { action, by, by_name: by, at: this.at() },
        },
      ],
    });
    return {
      answers: batch.body.questions.map((question) => {
        const said = this.batchSays.get(question);
        if (said?.status === "settled")
          return {
            question,
            status: "settled",
            message: message(question, "approve", said.by ?? ""),
          };
        if (said) return { question, ...said };
        return {
          question,
          status: "answered",
          message: message(question, batch.body.action, person),
        };
      }),
    };
  }

  /**
   * As the real route does for someone it admits: the answer is recorded as
   * the person the client maps, and the run resumes with it.
   */
  async answerQuestion(answer: AnswerRequest, as: ActAs): Promise<unknown> {
    this.answered.push({ answer, as });
    if (this.refuseAnswer) {
      const e = this.refuseAnswer;
      this.refuseAnswer = null;
      throw e;
    }
    // Settled before this answer came: nothing changes, and what was recorded is returned.
    if (this.recorded) return this.recorded;
    const by = this.personFor(as.client, as.user) ?? as.user;
    const { action, choice, text } = answer.body;
    this.emit(answer.run, "run.resumed.v1", {
      attempt: 2,
      answer: {
        question_id: answer.question,
        ...(action === "approve" || action === "deny" ? { decision: action } : {}),
        ...(choice ? { choice } : {}),
        ...(text ? { text } : {}),
        by,
        at: this.at(),
      },
    });
    return {};
  }

  /** How long the runtime takes to confirm a stop. */
  stopDelayMs = 30;
  /** Set to make a run asked to stop complete instead, as one whose turn finished first does. */
  stopsFinishFirst = false;

  private confirmStop(id: string) {
    const run = this.runs.get(id);
    if (!run || terminalStatus(run.status)) return;
    const said = this.said.get(id) ?? "";
    if (this.stopsFinishFirst) {
      this.emit(id, "run.completed.v1", { text: said });
      this.set(id, { stopping: undefined, stop_requested_at: undefined });
      return;
    }
    const cause = `Stopped by ${SUBJECT}`;
    this.emit(id, "run.stopped.v1", { text: said, reason: cause, by: SUBJECT });
    this.set(id, {
      status: "stopped",
      answer: said,
      cause,
      stopping: undefined,
      stop_requested_at: undefined,
    });
  }

  /** What each run has said so far, from its text deltas. */
  private readonly said = new Map<string, string>();

  /** The inbox routes, over the real mapping, so the wire shapes are the ones exercised. */
  private http: Http = async <T>(method: string, path: string, json?: unknown): Promise<T> => {
    const url = new URL(path, "http://humagen.test");
    const [, , , , id, ...rest] = url.pathname.split("/");
    if (method === "GET" && !id) {
      const messages = [...this.mailbox.values()].filter((m) => m.state === "open");
      return { messages, next: null, open: messages.length, unread: 0 } as T;
    }
    const message = id ? this.mailbox.get(decodeURIComponent(id)) : undefined;
    if (!message) throw new HumagenError(404, "not found");
    if (method === "GET") return { message, history: [] } as T;
    this.resolved.push({ id: String(message.id), path: rest.join("/"), body: json });
    if (rest[0] === "parts") {
      const body = json as { action: string; ids?: string[] };
      const outcome = {
        action: body.action,
        by: SUBJECT,
        at: this.at(),
        ...(body.ids ? { note: `Kept ${body.ids.length} of 2` } : {}),
      };
      message.parts = (message.parts as Record<string, unknown>[]).map((p) =>
        p.id === rest[1] ? { ...p, state: "resolved", actions: [], outcome } : p,
      );
      message.state = "resolved";
    }
    if (rest[0] === "dismiss") message.state = "dismissed";
    return message as T;
  };
  inbox = mailTransport(this.http);

  // What a test does to the platform.

  /** Change a run's record, as the ledger would. */
  set(id: string, change: Partial<Run>) {
    const run = this.runs.get(id);
    if (!run) return;
    const next = { ...run, ...change, updated_at: this.at() };
    this.runs.set(id, next);
    // As the platform does: an addressed thread listens to whose message a run
    // there answered, unless it already listens to someone's newer one.
    const asked = this.askedIn.get(id);
    if (next.status === "completed" && next.answer?.trim() && asked?.user) {
      const now = this.listening.get(asked.where);
      if (this.addressed.has(asked.where) && (!now || olderTs(now.ts, asked.ts)))
        this.listening.set(asked.where, { user: asked.user, ts: asked.ts });
    }
  }

  /** Publish one event on a run's stream. */
  emit(id: string, kind: string, payload?: unknown) {
    const run = this.runs.get(id);
    if (!run) throw new Error(`no run ${id}`);
    const seq = (this.seq.get(id) ?? 0) + 1;
    this.seq.set(id, seq);
    const event = {
      id: `${id}-${seq}`,
      source: "humagen:acme",
      type: kind,
      channel: "humagen://acme",
      time: this.at(),
      hops: 0,
      tenant: "acme",
      run: id,
      seq,
      agent: run.agent,
      version: "1.0.0",
      data: payload ?? {},
    } as RunEvent;
    if (kind === "run.started.v1" || kind === "run.resumed.v1") this.set(id, { status: "running" });
    if (kind === "run.parked.v1") this.set(id, { status: "parked" });
    if (kind === "run.delta.text.v1") {
      this.said.set(id, (this.said.get(id) ?? "") + ((payload as { text?: string })?.text ?? ""));
    }
    if (kind === "run.completed.v1") {
      this.set(id, { status: "completed", answer: (payload as { text?: string })?.text });
    }
    if (kind === "run.failed.v1" && (payload as { terminal?: boolean })?.terminal) {
      this.set(id, { status: "failed", error: (payload as { error?: string }).error });
    }
    this.feed(id).push({ type: "event", event });
  }

  /** Put a message in the inbox and announce it. */
  raise(message: Record<string, unknown>) {
    const was = this.mailbox.get(String(message.id));
    // A change is a change for everyone, as humagen's updated_at says.
    if (was && was !== message && was.updated_at === message.updated_at)
      message = { ...message, updated_at: this.at() };
    this.mailbox.set(String(message.id), message);
    this.notes.push({
      id: String(message.id),
      kind: String(message.kind),
      state: String(message.state),
      updated_at: this.at(),
    });
  }

  /**
   * Put a message in a person's own inbox, and tell the app's machine for
   * whom, and for a background result asked in its Slack thread, where.
   */
  tellFor(
    subject: string,
    actAs: ActAs,
    message: Record<string, unknown>,
    replyIn?: InboxNotice["reply_in"],
  ) {
    const mine = this.personal.get(subject) ?? [];
    this.personal.set(subject, [...mine.filter((m) => m.id !== message.id), message]);
    this.notes.push({
      id: String(message.id),
      kind: String(message.kind),
      state: String(message.state),
      updated_at: this.at(),
      for: actAs,
      ...(replyIn ? { reply_in: replyIn } : {}),
    });
  }

  /** The run most recently started. */
  get last(): Run {
    const run = [...this.runs.values()].at(-1);
    if (!run) throw new Error("no run was started");
    return run;
  }
}

/** Let everything already scheduled run: promise chains, zero timers, and the turn pump. */
export async function settle(rounds = 8): Promise<void> {
  for (let i = 0; i < rounds; i++) await new Promise((r) => setTimeout(r, 0));
}

export interface World {
  slack: FakeSlack;
  humagen: FakeHumagen;
  app: App;
  logs: string[];
  /** A second app over the same Slack and humagen, as after a restart. */
  restart(): App;
}

export function world(
  opts: Partial<AppOptions> = {},
  from?: Pick<World, "slack" | "humagen">,
): World {
  const slack = from?.slack ?? new FakeSlack();
  const humagen = from?.humagen ?? new FakeHumagen();
  const logs: string[] = [];
  const make = () => {
    const app = new App(slack, humagen, {
      team: TEAM,
      botUser: BOT,
      subject: SUBJECT,
      tenant: "acme",
      defaultAgent: "lead",
      flushMs: 0,
      pollMs: 20,
      now: () => humagen.now(),
      log: (line) => logs.push(line),
      ...opts,
    });
    // Slack closes the app's streams in the thread before it delivers the press, and names them.
    const handle = app.handle.bind(app);
    app.handle = (e: Envelope) => handle(stopsStreams(slack, e));
    return app;
  };
  return { slack, humagen, app: make(), logs, restart: make };
}

/** Whom the client "app" maps by default: USER is ana, OTHER_USER is olu. */
export const PEOPLE: Record<string, string> = { [USER]: "ana", [OTHER_USER]: "olu" };

/**
 * A world whose app is the client "app", enabled in TEAM, naming the app's
 * credential as its machine and mapping `people`: the only people a Slack
 * app starts anything for.
 */
export function mappedWorld(
  opts: Partial<AppOptions> = {},
  people: Record<string, string> = PEOPLE,
  over: Partial<ClientRecord> = {},
  from?: Pick<World, "slack" | "humagen">,
): World {
  const w = world({ clientId: "app", ...opts }, from);
  w.humagen.clients.set("app", {
    id: "app",
    surface: "slack",
    enabled: true,
    identity: { team: TEAM },
    agents: ["*"],
    ...over,
    slack: { machine: SUBJECT, people, ...over.slack },
  });
  return w;
}

// Slack deliveries, as Socket Mode hands them over.

let envelopes = 0;
const envelope = (type: string, payload: Record<string, unknown>): Envelope => {
  envelopes += 1;
  return { type, envelope_id: `env-${envelopes}`, payload };
};

export const mention = (text: string, ts: string, over: Record<string, unknown> = {}): Envelope =>
  envelope("events_api", {
    team_id: TEAM,
    event_id: `Ev${ts.replace(".", "")}`,
    event: {
      type: "app_mention",
      channel: CHANNEL,
      user: USER,
      text: `<@${BOT}> ${text}`,
      ts,
      ...over,
    },
    ...(over.team_id ? { team_id: over.team_id } : {}),
  });

export const direct = (text: string, ts: string, over: Record<string, unknown> = {}): Envelope =>
  envelope("events_api", {
    team_id: TEAM,
    event: { type: "message", channel_type: "im", channel: DM, user: USER, text, ts, ...over },
  });

/** A message in a channel that does not mention the app, as Slack sends it with `message.channels`. */
export const said = (text: string, ts: string, over: Record<string, unknown> = {}): Envelope =>
  envelope("events_api", {
    team_id: TEAM,
    event_id: `Ev${ts.replace(".", "")}s`,
    event: {
      type: "message",
      channel_type: "channel",
      channel: CHANNEL,
      user: USER,
      text,
      ts,
      ...over,
    },
  });

export const stopPressed = (threadTs: string, channel = CHANNEL): Envelope =>
  envelope("events_api", {
    team_id: TEAM,
    event: { type: "agent_session_stopped", channel, thread_ts: threadTs, user: USER },
  });

/**
 * A stop press as Slack delivers it: the streams it closed in that thread
 * are closed in `slack` and named in `streaming_message_ts`. An envelope that
 * names them already, or is no press, is passed on as it is.
 */
export function stopsStreams(slack: FakeSlack, e: Envelope): Envelope {
  const event = (e.payload as { event?: Record<string, unknown> } | undefined)?.event;
  if (event?.type !== "agent_session_stopped" || "streaming_message_ts" in event) return e;
  const channel = String(event.channel ?? event.channel_id ?? "");
  const thread = typeof event.thread_ts === "string" ? event.thread_ts : undefined;
  return {
    ...e,
    payload: {
      ...e.payload,
      event: { ...event, streaming_message_ts: slack.pressStop(channel, thread) },
    },
  };
}

export const homeOpened = (user = USER): Envelope =>
  envelope("events_api", {
    team_id: TEAM,
    event: { type: "app_home_opened", tab: "home", user },
  });

/** A click on a button the app rendered: the button is found in the blocks and sent back as Slack would. */
type Row = { type: string; elements?: unknown[]; actions?: unknown[]; child_blocks?: Row[] };

/**
 * Every control in a message's blocks, wherever Slack draws it: an actions
 * row, a rating row, a card, each card of a carousel, a container's rows.
 */
export function controls(blocks: unknown[]): { type: string; text?: { text: string } }[] {
  return (blocks as Row[]).flatMap((b) =>
    b.type === "actions" || b.type === "context_actions"
      ? ((b.elements as { type: string }[]) ?? [])
      : b.type === "card"
        ? ((b.actions as { type: string }[]) ?? [])
        : b.type === "carousel"
          ? controls(b.elements ?? [])
          : b.type === "container"
            ? controls(b.child_blocks ?? [])
            : [],
  );
}

/** The labels of the buttons in a message's blocks, wherever they are drawn. */
export const buttonLabels = (blocks: unknown[]) =>
  controls(blocks)
    .filter((e) => e.type === "button")
    .map((e) => e.text?.text);

export function click(
  blocks: unknown[],
  label: string,
  at: { channel?: string; ts: string; threadTs?: string; user?: string; state?: unknown },
): Envelope {
  type Button = { text?: { text: string }; value?: string };
  type Element = Button & {
    type: string;
    action_id?: string;
    positive_button?: Button;
    negative_button?: Button;
  };
  const elements = controls(blocks) as Element[];
  // A rating control is one element with two buttons, each with its own value.
  const buttons = elements.flatMap((e) =>
    e.type === "feedback_buttons"
      ? [e.positive_button, e.negative_button].map((b) => ({
          action_id: e.action_id,
          value: b?.value,
          label: b?.text?.text,
        }))
      : e.type === "button"
        ? [{ action_id: e.action_id, value: e.value, label: e.text?.text }]
        : [],
  );
  // An overflow menu's options are chosen the same way: by what they say.
  type Option = { text?: { text: string }; value: string };
  const options = elements.flatMap((e) =>
    e.type === "overflow"
      ? ((e as unknown as { options: Option[] }).options ?? []).map((o) => ({
          action_id: e.action_id,
          selected_option: { value: o.value },
          label: o.text?.text,
        }))
      : [],
  );
  const button:
    | { action_id?: string; value?: string; selected_option?: { value: string } }
    | undefined = buttons.find((b) => b.label === label) ?? options.find((o) => o.label === label);
  if (!button) {
    throw new Error(
      `no button "${label}" among: ${[...buttons, ...options].map((b) => b.label).join(", ") || "none"}`,
    );
  }
  envelopes += 1;
  return envelope("interactive", {
    type: "block_actions",
    team: { id: TEAM },
    user: { id: at.user ?? USER, team_id: TEAM },
    channel: { id: at.channel ?? CHANNEL },
    container: { type: "message", channel_id: at.channel ?? CHANNEL },
    trigger_id: `trigger-${envelopes}`,
    // Slack sends the message the button is on, blocks included.
    message: { ts: at.ts, thread_ts: at.threadTs, blocks },
    actions: [
      button.selected_option
        ? { action_id: button.action_id, selected_option: button.selected_option }
        : { action_id: button.action_id, value: button.value },
    ],
    ...(at.state ? { state: at.state } : {}),
  });
}

/**
 * A click on the Home tab, as Slack sends it: from a view, with no message
 * and no channel. The button is found in an actions block or beside a row.
 */
export function homeClick(blocks: unknown[], label: string, user = USER): Envelope {
  type Button = { type: string; text?: { text: string }; action_id?: string; value?: string };
  const buttons = (blocks as { type: string; elements?: Button[]; accessory?: Button }[])
    .flatMap((b) => (b.type === "actions" ? (b.elements ?? []) : b.accessory ? [b.accessory] : []))
    .filter((e) => e.type === "button");
  const button = buttons.find((b) => b.text?.text === label);
  if (!button) {
    throw new Error(
      `no button "${label}" among: ${buttons.map((b) => b.text?.text).join(", ") || "none"}`,
    );
  }
  envelopes += 1;
  return envelope("interactive", {
    type: "block_actions",
    team: { id: TEAM },
    user: { id: user, team_id: TEAM },
    container: { type: "view", view_id: "V01HOME" },
    view: { type: "home" },
    trigger_id: `trigger-${envelopes}`,
    actions: [{ action_id: button.action_id, ...(button.value ? { value: button.value } : {}) }],
  });
}

export const command = (text: string, over: Record<string, unknown> = {}): Envelope => {
  envelopes += 1;
  return envelope("slash_commands", {
    command: "/agent",
    text,
    team_id: TEAM,
    user_id: USER,
    channel_id: CHANNEL,
    trigger_id: `trigger-${envelopes}`,
    response_url: "https://hooks.slack.com/commands/T01ABCDEF/1/fake",
    ...over,
  });
};

export const interactive = (payload: Record<string, unknown>): Envelope => {
  envelopes += 1;
  return envelope("interactive", {
    team: { id: TEAM },
    user: { id: USER, team_id: TEAM },
    trigger_id: `trigger-${envelopes}`,
    ...payload,
  });
};

/** Proposed memories about a run, as the platform's inbox sends them. */
export function memoryMail(run: string): Record<string, unknown> {
  return {
    id: "m-memory",
    kind: "memory",
    subject: "2 proposed memories for lead",
    from: { kind: "agent", name: "lead" },
    at: "2026-10-09T00:10:00Z",
    updated_at: "2026-10-09T00:10:00Z",
    severity: "info",
    state: "open",
    unread: true,
    source: { run, agent: "lead" },
    parts: [
      {
        id: "p1",
        type: "memory",
        state: "open",
        actions: ["keep", "discard"],
        memory: {
          owner: "lead",
          agent: "lead",
          notes: [
            { id: "n1", text: "Deploys are frozen on Fridays." },
            { id: "n2", text: "The staging cluster is rebuilt every Monday." },
          ],
        },
      },
    ],
  };
}

/** The humagen thread a run started from a mention is in. */
export const RUN_THREAD = "th-5a1c0ffee0d15ea5";

/**
 * A delegated run's answer, as the platform's inbox sends it: about the run
 * and the thread it is in. An artifact, a recap and a draft carry the same.
 */
export function resultMail(run: string): Record<string, unknown> {
  return {
    id: "m-result",
    kind: "result",
    subject: "lead finished: check the deploy",
    from: { kind: "agent", name: "lead" },
    at: "2026-10-09T00:10:00Z",
    updated_at: "2026-10-09T00:10:00Z",
    severity: "info",
    state: "open",
    unread: true,
    source: { run, thread: RUN_THREAD, agent: "lead", project: "Globex" },
    parts: [{ id: "p1", type: "text", state: "info", text: "The deploy is green." }],
  };
}

/** A failed run no rule caught, as the platform's inbox sends it. */
export function failureMail(run: string): Record<string, unknown> {
  return {
    id: "m-failure",
    kind: "failure",
    subject: "lead failed",
    from: { kind: "agent", name: "lead" },
    at: "2026-10-09T00:10:00Z",
    updated_at: "2026-10-09T00:10:00Z",
    severity: "warning",
    state: "open",
    unread: true,
    // A run is in a thread, as the platform sends one it started for a mention.
    source: { run, thread: RUN_THREAD, agent: "lead" },
    parts: [
      {
        id: "p1",
        type: "failure",
        state: "open",
        actions: ["retry", "acknowledge"],
        failure: { run, agent: "lead", error: "provider: 529 overloaded", retryable: true },
      },
    ],
  };
}

/** A fired alert rule, as the platform's inbox sends it. */
export function alertMail(): Record<string, unknown> {
  return {
    id: "m-alert",
    kind: "alert",
    subject: "oncall is failing more than half its runs",
    from: { kind: "rule", name: "oncall-failure-rate" },
    at: "2026-10-09T00:20:00Z",
    updated_at: "2026-10-09T00:20:00Z",
    severity: "critical",
    state: "open",
    unread: true,
    source: { alert: "al-1", rule: "oncall-failure-rate", agent: "oncall" },
    parts: [
      {
        id: "p1",
        type: "alert",
        state: "open",
        actions: ["acknowledge"],
        alert: {
          id: "al-1",
          rule: "oncall-failure-rate",
          kind: "failure_rate",
          severity: "critical",
          title: "6 of 10 runs failed in the last 15 minutes",
          body: "The provider returned 529 for each failed run.",
        },
      },
    ],
  };
}

/** A reached limit, as the platform's inbox sends it. */
export function budgetMail(): Record<string, unknown> {
  return {
    id: "m-budget",
    kind: "budget",
    subject: "Project Launch reached its daily run limit",
    from: { kind: "system", name: "Limits" },
    at: "2026-10-09T00:30:00Z",
    updated_at: "2026-10-09T00:30:00Z",
    severity: "warning",
    state: "open",
    unread: false,
    source: { project: "Launch" },
    parts: [
      {
        id: "p1",
        type: "budget",
        state: "open",
        actions: ["raise_limit", "acknowledge"],
        budget: {
          scope_kind: "project",
          scope_name: "Launch",
          limit: "runs",
          period: "day",
          version: 2,
          used: 100,
          refused: true,
          current: { max_runs: 100 },
        },
      },
    ],
  };
}

/** A message in a shared thread that tags the reader, as the platform's inbox sends it. */
export function mentionMail(): Record<string, unknown> {
  return {
    id: "m-mention",
    kind: "mention",
    to: "dana",
    subject: "Ana mentioned you in #renewals",
    from: { kind: "person", name: "Ana" },
    at: "2026-10-09T00:40:00Z",
    updated_at: "2026-10-09T00:40:00Z",
    severity: "info",
    state: "open",
    unread: true,
    source: { thread: "th-0123456789abcdef", project: "Globex" },
    parts: [
      {
        id: "p1",
        type: "mention",
        state: "open",
        actions: ["reply", "done"],
        mention: {
          thread: "th-0123456789abcdef",
          message: "m-3",
          project: "Globex",
          channel: "renewals",
          by: "ana",
          excerpt: "@dana can you confirm the renewal date with Globex?",
        },
      },
    ],
  };
}

/** The question a run asks of each kind, as the platform's stream and inbox carry it. */
export const QUESTIONS = {
  approval: {
    id: "q-approve",
    kind: "approval",
    agent: "lead",
    prompt: "Allow lead to call deploy?",
    tool: { name: "deploy", call_id: "call-1", arguments: { service: "web" } },
    expires_at: "2026-10-10T00:00:00Z",
  },
  choice: {
    id: "q-choose",
    kind: "choice",
    agent: "lead",
    prompt: "Which region?",
    options: ["us-east", "eu-west"],
  },
  reply: { id: "q-reply", kind: "reply", agent: "lead", prompt: "What is the ticket number?" },
} as const;

/** A question a run waits on, as the platform's inbox sends it. */
export function questionMail(
  run: string,
  kind: keyof typeof QUESTIONS,
  outcome?: { action: string; by: string; at: string; note?: string },
): Record<string, unknown> {
  return {
    id: `m-${kind}`,
    kind: kind === "approval" ? "approval" : "clarification",
    subject:
      kind === "approval" ? "lead wants to run deploy" : `lead asks: ${QUESTIONS[kind].prompt}`,
    from: { kind: "agent", name: "lead" },
    at: "2026-10-09T00:10:00Z",
    updated_at: "2026-10-09T00:10:00Z",
    severity: kind === "approval" ? "warning" : "info",
    state: outcome ? "resolved" : "open",
    unread: true,
    source: { run, thread: RUN_THREAD, agent: "lead" },
    parts: [
      {
        id: "p1",
        type: kind,
        state: outcome ? "resolved" : "open",
        actions: outcome
          ? []
          : kind === "approval"
            ? ["approve", "deny"]
            : kind === "choice"
              ? ["choose"]
              : ["reply"],
        question: { ...QUESTIONS[kind], run },
        ...(outcome ? { outcome } : {}),
      },
    ],
  };
}

/** An announcement posted in Field, as the platform's inbox sends it. */
export function announcementMail(over: Record<string, unknown> = {}): Record<string, unknown> {
  return {
    id: "m-news",
    kind: "announcement",
    subject: "Field offsite",
    from: { kind: "person", name: "ana" },
    at: "2026-10-09T00:50:00Z",
    updated_at: "2026-10-09T00:50:00Z",
    severity: "info",
    state: "open",
    unread: true,
    source: { project: "Field" },
    parts: [{ id: "p1", type: "text", state: "info", actions: [], text: "Lisbon, in May." }],
    ...over,
  };
}

/** An agent's post held for Field's owners, as the platform's inbox sends it to one. */
export function draftMail(over: Record<string, unknown> = {}): Record<string, unknown> {
  return {
    id: "m-draft",
    kind: "announcement",
    subject: "Field shipped two fixes",
    from: { kind: "agent", name: "humagen-analyst" },
    at: "2026-10-09T00:45:00Z",
    updated_at: "2026-10-09T00:45:00Z",
    severity: "info",
    state: "open",
    unread: true,
    source: { project: "Field", run: "r-recap", agent: "humagen-analyst" },
    parts: [
      {
        id: "p1",
        type: "draft",
        state: "open",
        actions: ["publish", "discard"],
        draft: {
          project: "Field",
          agent: "humagen-analyst",
          run: "r-recap",
          subject: "Field shipped two fixes",
          text: "The export is faster.",
        },
      },
    ],
    ...over,
  };
}
