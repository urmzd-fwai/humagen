/**
 * Everything this app asks of Slack: Web API calls, and a Socket Mode
 * connection that delivers events without a public URL.
 *
 * The Web API client follows the one in humagen's Slack sandbox: JSON bodies,
 * typed errors, and waiting out a 429 for as long as Slack says.
 */

import http from "node:http";
import https from "node:https";
import WebSocket from "ws";

export class SlackError extends Error {
  constructor(
    readonly method: string,
    readonly code: string,
    readonly detail?: unknown,
  ) {
    super(`${method}: ${code}${detail ? ` ${JSON.stringify(detail)}` : ""}`);
  }
}

export interface SlackApi {
  call<T = Record<string, unknown>>(
    method: string,
    args?: Record<string, unknown>,
    signal?: AbortSignal,
  ): Promise<T>;
  /** Answer a slash command or a shortcut through the address Slack gave for it. */
  respond(url: string, body: Record<string, unknown>): Promise<void>;
}

const wait = (ms: number) => new Promise((r) => setTimeout(r, ms));

/** Only Slack's own hooks are ever posted to, whatever a payload says. */
function slackHook(url: string): boolean {
  try {
    const u = new URL(url);
    return u.protocol === "https:" && u.hostname === "hooks.slack.com";
  } catch {
    return false;
  }
}

/** Read methods that take a form, not JSON. */
const FORM = new Set(["conversations.info", "conversations.replies", "users.info"]);

function formOf(args: Record<string, unknown>): URLSearchParams {
  const form = new URLSearchParams();
  for (const [k, v] of Object.entries(args)) {
    if (v !== undefined) form.set(k, typeof v === "string" ? v : JSON.stringify(v));
  }
  return form;
}

/**
 * What Slack says about a call it took only in part, such as task cards
 * past a message's 50 or blocks past a chunk's 50, which it drops and names
 * in `warning` and `response_metadata.warnings`. Empty when it said nothing.
 */
export function warningsOf(body: Record<string, unknown>): string[] {
  const meta = body.response_metadata as { warnings?: unknown } | undefined;
  const listed = Array.isArray(meta?.warnings) ? meta.warnings.map(String) : [];
  const one = typeof body.warning === "string" ? body.warning.split(",") : [];
  return [...new Set([...one, ...listed].map((w) => w.trim()).filter(Boolean))];
}

// Kubernetes atomically replaces the projected file. Check the bot identity
// before sending any workspace data with a replacement credential.
export function rotatingBot(read: () => Promise<string>, team: string, request = fetch) {
  let verified = "";
  let user = "";
  return async () => {
    const token = (await read()).trim();
    if (!token || /\s/.test(token)) throw new Error("Invalid Slack bot token file");
    if (token !== verified) {
      const who = await slackClient(token, { fetch: request, retries: 0 }).call<{
        team_id: string;
        user_id: string;
        bot_id: string;
      }>("auth.test");
      if (!who.bot_id || !who.user_id || who.team_id !== team || (user && user !== who.user_id)) {
        throw new Error("Unexpected Slack bot identity");
      }
      user = who.user_id;
      verified = token;
    }
    return token;
  };
}

export function slackClient(
  token: string | (() => Promise<string>),
  opts: { fetch?: typeof fetch; retries?: number; log?: (line: string) => void } = {},
): SlackApi {
  const call = opts.fetch ?? fetch;
  return {
    async call(method, args = {}, signal) {
      for (let attempt = 0; ; attempt++) {
        const authorization = `Bearer ${typeof token === "string" ? token : await token()}`;
        const res = await call(
          `https://slack.com/api/${method}`,
          FORM.has(method)
            ? { method: "POST", headers: { authorization }, body: formOf(args), signal }
            : {
                method: "POST",
                signal,
                headers: { "content-type": "application/json; charset=utf-8", authorization },
                body: JSON.stringify(args),
              },
        );
        if (!signal && res.status === 429 && attempt < (opts.retries ?? 3)) {
          await wait(Number(res.headers.get("retry-after") ?? "1") * 1000);
          continue;
        }
        const body = (await res.json()) as { ok: boolean; error?: string } & Record<
          string,
          unknown
        >;
        if (!body.ok) {
          throw new SlackError(
            method,
            body.error ?? `http_${res.status}`,
            body.response_metadata ?? body.errors,
          );
        }
        // A call Slack took with a warning dropped part of what it was sent.
        const warnings = warningsOf(body);
        if (warnings.length > 0) opts.log?.(`${method}: Slack warned ${warnings.join(", ")}`);
        return body as never;
      }
    },
    async respond(url, body) {
      if (!slackHook(url)) return;
      await call(url, {
        method: "POST",
        headers: { "content-type": "application/json" },
        body: JSON.stringify(body),
      });
    },
  };
}

/** One delivery from Slack over Socket Mode, already acknowledged. */
export interface Envelope {
  type: string;
  envelope_id?: string;
  payload?: Record<string, unknown>;
  retry_attempt?: number;
  retry_reason?: string;
}

/** The part of a WebSocket the connection uses, so a test can stand in for one. */
export interface SocketLike {
  onopen: ((ev: unknown) => void) | null;
  onmessage: ((ev: { data: unknown }) => void) | null;
  onclose: ((ev: unknown) => void) | null;
  onerror: ((ev: unknown) => void) | null;
  /**
   * Called on each WebSocket ping or pong frame. Slack sends an idle
   * workspace no event, so these frames show that a quiet connection is alive.
   */
  onalive?: (() => void) | null;
  /** Send a WebSocket ping. A live connection answers it with a pong. */
  ping?(): void;
  send(data: string): void;
  close(): void;
}

/**
 * Open a WebSocket that can send pings and reports pings and pongs. The
 * global WebSocket can do neither, so the `ws` package carries the connection.
 *
 * It connects through Node's own agent, so it takes the proxy that fetch and
 * the global WebSocket take: the one `HTTPS_PROXY` or `HTTP_PROXY` names when
 * `NODE_USE_ENV_PROXY` or `--use-env-proxy` is set, except for a host
 * `NO_PROXY` names. Without an agent, `ws` would dial Slack directly.
 */
export function wsSocket(url: string): SocketLike {
  const agent = new URL(url).protocol === "wss:" ? https.globalAgent : http.globalAgent;
  const ws = new WebSocket(url, { agent });
  const socket: SocketLike = {
    onopen: null,
    onmessage: null,
    onclose: null,
    onerror: null,
    onalive: null,
    send: (data) => ws.send(data),
    close: () => ws.close(),
    // A ping before the connection opens would throw; one after it closes is dropped.
    ping: () => {
      if (ws.readyState === WebSocket.OPEN) ws.ping();
    },
  };
  ws.on("open", () => socket.onopen?.({}));
  ws.on("message", (data, binary) => socket.onmessage?.({ data: binary ? data : String(data) }));
  ws.on("close", (code, reason) => socket.onclose?.({ code, reason: String(reason) }));
  // Without a listener an error event would throw and stop the process.
  ws.on("error", (error) => socket.onerror?.(error));
  ws.on("ping", () => socket.onalive?.());
  ws.on("pong", () => socket.onalive?.());
  return socket;
}

export interface SocketOptions {
  log?: (line: string) => void;
  signal?: AbortSignal;
  /**
   * No frame for this long, not even a pong, and the connection is replaced,
   * in case it died without closing.
   */
  idleMs?: number;
  /** How often the connection in use is pinged. A quarter of `idleMs` by default. */
  pingMs?: number;
  /** How long a new connection has to say hello before it counts as failed. */
  helloMs?: number;
  /** How often the watchdog looks. */
  tickMs?: number;
  /** A gap this much longer than a tick means the machine slept: the connection is replaced. */
  sleepMs?: number;
  /** Failed attempts in a row before giving up, so a supervisor can restart the app. */
  maxAttempts?: number;
  /** The first wait after a failure. It doubles on each one, up to `maxBackoffMs`. */
  backoffMs?: number;
  maxBackoffMs?: number;
  /** Opens a socket. `wsSocket` by default. */
  socket?: (url: string) => SocketLike;
}

/** The connection could not be brought back. The app should exit non-zero. */
export class SocketGaveUp extends Error {}

/**
 * Hold a Socket Mode connection open and hand every delivery to `handle`.
 * Each is acknowledged before it is handled, because Slack sends again
 * anything not acknowledged within three seconds.
 *
 * A connection can die without closing: after the machine sleeps, or when
 * the network drops under it. So beside reopening on a close or a
 * `disconnect`, a watchdog pings the connection in use every `pingMs` and
 * replaces it when nothing has arrived for `idleMs`, not an event, a ping or
 * a pong, or when its own timer fired far too late, which means the process
 * was asleep. An idle workspace gets no events, so the pongs are what keep a
 * healthy connection; a socket that cannot ping is judged by its events
 * alone. A replacement opens before the old connection closes, so no
 * delivery is missed. Failed attempts back off, and after
 * `maxAttempts` in a row the returned promise rejects with `SocketGaveUp`.
 * It resolves when the signal aborts.
 */
export function socketMode(
  app: SlackApi,
  handle: (envelope: Envelope) => Promise<void>,
  opts: SocketOptions = {},
): Promise<void> {
  const log = opts.log ?? (() => {});
  const idleMs = opts.idleMs ?? 120_000;
  const pingMs = opts.pingMs ?? Math.max(1, Math.floor(idleMs / 4));
  const helloMs = opts.helloMs ?? 15_000;
  const tickMs = opts.tickMs ?? 5_000;
  const sleepMs = opts.sleepMs ?? 30_000;
  const maxAttempts = opts.maxAttempts ?? 10;
  const backoffMs = opts.backoffMs ?? 1_000;
  const maxBackoffMs = opts.maxBackoffMs ?? 60_000;
  const open = opts.socket ?? wsSocket;

  return new Promise<void>((resolve, reject) => {
    /** The connection deliveries are expected on: the last one that said hello. */
    let current: SocketLike | null = null;
    /** Every socket opened and not yet closed, so shutdown closes them all. */
    const sockets = new Set<SocketLike>();
    let connecting = false;
    let failures = 0;
    let lastFrame = Date.now();
    let lastPing = 0;
    let lastTick = Date.now();
    let retry: ReturnType<typeof setTimeout> | undefined;
    let over = false;

    const end = (error?: Error) => {
      if (over) return;
      over = true;
      clearInterval(watchdog);
      clearTimeout(retry);
      for (const ws of sockets) ws.close();
      sockets.clear();
      if (error) reject(error);
      else resolve();
    };

    const failed = (why: string) => {
      connecting = false;
      if (over || opts.signal?.aborted) return;
      failures += 1;
      if (failures >= maxAttempts) {
        log(`could not reach Slack after ${failures} attempts (${why}), giving up`);
        end(new SocketGaveUp(`Socket Mode: ${failures} failed attempts in a row, last: ${why}`));
        return;
      }
      // Jitter keeps a fleet of restarted apps from reconnecting in step.
      const wait = Math.min(backoffMs * 2 ** (failures - 1), maxBackoffMs);
      const jittered = Math.round(wait * (0.8 + Math.random() * 0.4));
      log(
        `connecting to Slack failed (${why}), attempt ${failures} of ${maxAttempts}, next in ${jittered}ms`,
      );
      clearTimeout(retry);
      retry = setTimeout(connect, jittered);
    };

    /** Open a new connection. The one in use keeps serving until the new one says hello. */
    const connect = () => {
      if (over || connecting || opts.signal?.aborted) return;
      connecting = true;
      app.call<{ url: string }>("apps.connections.open").then(
        ({ url }) => {
          if (over || opts.signal?.aborted) {
            connecting = false;
            return;
          }
          let ws: SocketLike;
          try {
            ws = open(url);
          } catch (e) {
            return failed((e as Error).message);
          }
          sockets.add(ws);
          let hello = false;
          let abandoned = false;
          const helloTimer = setTimeout(() => {
            if (hello) return;
            abandoned = true;
            ws.close();
            sockets.delete(ws);
            failed(`no hello within ${helloMs}ms`);
          }, helloMs);
          ws.onmessage = (message) => {
            lastFrame = Date.now();
            let envelope: Envelope;
            try {
              envelope = JSON.parse(String(message.data)) as Envelope;
            } catch {
              return;
            }
            if (envelope.envelope_id)
              ws.send(JSON.stringify({ envelope_id: envelope.envelope_id }));
            if (envelope.type === "hello") {
              hello = true;
              clearTimeout(helloTimer);
              connecting = false;
              failures = 0;
              const old = current;
              current = ws;
              log(old ? "reconnected to Slack" : "connected to Slack");
              if (old) {
                sockets.delete(old);
                old.close();
              }
            }
            if (envelope.type === "disconnect") {
              // Slack is about to close this one: open the next now.
              if (ws === current) connect();
              return;
            }
            handle(envelope).catch((e: Error) => log(`handler failed: ${e.message}`));
          };
          ws.onerror = () => {};
          // A ping or a pong is a frame too. Only the connection in use is judged.
          ws.onalive = () => {
            if (ws === current) lastFrame = Date.now();
          };
          ws.onclose = () => {
            sockets.delete(ws);
            if (over || opts.signal?.aborted || abandoned) return;
            if (!hello) {
              clearTimeout(helloTimer);
              return failed("closed before hello");
            }
            if (ws !== current) return;
            current = null;
            log("socket closed, reconnecting");
            connect();
          };
        },
        (e: Error) => failed(e.message),
      );
    };

    const watchdog = setInterval(() => {
      const now = Date.now();
      const late = now - lastTick - tickMs;
      lastTick = now;
      if (late > sleepMs) {
        log(
          `the process was asleep for about ${Math.round(late / 1000)}s, replacing the connection`,
        );
        lastFrame = now;
        return connect();
      }
      if (current && now - lastFrame > idleMs) {
        log(`nothing from Slack for ${idleMs}ms, not even a pong, replacing the connection`);
        lastFrame = now;
        connect();
        return;
      }
      if (current?.ping && now - lastPing >= pingMs) {
        lastPing = now;
        try {
          current.ping();
        } catch (e) {
          log(`could not ping Slack: ${(e as Error).message}`);
        }
      }
    }, tickMs);

    opts.signal?.addEventListener("abort", () => end(), { once: true });
    if (opts.signal?.aborted) return end();
    connect();
  });
}
