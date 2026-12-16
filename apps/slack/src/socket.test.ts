import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { once } from "node:events";
import { createServer } from "node:http";
import { type AddressInfo, connect as dial } from "node:net";
import { test } from "node:test";
import { fileURLToPath } from "node:url";
import { WebSocketServer } from "ws";
import { readConfig } from "./config.ts";
import {
  type Envelope,
  type SlackApi,
  SocketGaveUp,
  type SocketLike,
  socketMode,
} from "./slack.ts";

/** A socket the test speaks for Slack through. */
class FakeSocket implements SocketLike {
  onopen: ((ev: unknown) => void) | null = null;
  onmessage: ((ev: { data: unknown }) => void) | null = null;
  onclose: ((ev: unknown) => void) | null = null;
  onerror: ((ev: unknown) => void) | null = null;
  onalive: (() => void) | null = null;
  readonly sent: string[] = [];
  closed = false;
  /** Pings sent, and whether Slack answers them with a pong. */
  pings = 0;
  answers = true;
  constructor(readonly url: string) {}
  send(data: string) {
    this.sent.push(data);
  }
  ping() {
    this.pings += 1;
    if (this.answers) queueMicrotask(() => this.onalive?.());
  }
  close() {
    if (this.closed) return;
    this.closed = true;
    queueMicrotask(() => this.onclose?.({}));
  }
  deliver(envelope: Record<string, unknown>) {
    this.onmessage?.({ data: JSON.stringify(envelope) });
  }
  /** The network went away under it: no close, no frames. */
  die() {
    this.onmessage = null;
    this.onclose = null;
    this.onalive = null;
  }
}

const wait = (ms: number) => new Promise((r) => setTimeout(r, ms));

async function until(check: () => boolean, ms = 2_000) {
  const end = Date.now() + ms;
  while (!check()) {
    if (Date.now() > end) throw new Error("timed out");
    await wait(2);
  }
}

function slackWith(opts: { fail?: number | "always"; hello?: boolean } = {}) {
  const sockets: FakeSocket[] = [];
  let opens = 0;
  const app: SlackApi = {
    async call<T>(method: string): Promise<T> {
      assert.equal(method, "apps.connections.open");
      opens += 1;
      if (opts.fail === "always" || (typeof opts.fail === "number" && opens <= opts.fail)) {
        throw new Error("fetch failed");
      }
      return { url: `wss://slack.test/${opens}` } as T;
    },
    async respond() {},
  };
  const socket = (url: string) => {
    const ws = new FakeSocket(url);
    sockets.push(ws);
    // Slack says hello as soon as a connection is up.
    if (opts.hello !== false) queueMicrotask(() => ws.deliver({ type: "hello" }));
    return ws;
  };
  return { app, socket, sockets, opens: () => opens };
}

const fast = { tickMs: 10, helloMs: 100, backoffMs: 1, maxBackoffMs: 5 };

test("socket: a delivery is acknowledged before it is handled", async () => {
  const s = slackWith();
  const stop = new AbortController();
  const got: Envelope[] = [];
  const done = socketMode(s.app, async (e) => void got.push(e), {
    ...fast,
    socket: s.socket,
    signal: stop.signal,
  });
  await until(() => s.sockets.length === 1);
  await wait(5);
  s.sockets[0]?.deliver({ type: "events_api", envelope_id: "e1", payload: {} });
  assert.deepEqual(s.sockets[0]?.sent, [JSON.stringify({ envelope_id: "e1" })]);
  assert.equal(got.at(-1)?.envelope_id, "e1");
  stop.abort();
  await done;
  assert.ok(s.sockets[0]?.closed, "shutdown closes the socket");
});

test("socket: a click whose work is slow, such as a batch of answers, is acknowledged at once", async () => {
  const s = slackWith();
  const stop = new AbortController();
  let release = () => {};
  const slow = new Promise<void>((r) => {
    release = r;
  });
  const done = socketMode(s.app, () => slow, { ...fast, socket: s.socket, signal: stop.signal });
  await until(() => s.sockets.length === 1);
  await wait(5);
  s.sockets[0]?.deliver({
    type: "interactive",
    envelope_id: "e-batch",
    payload: { type: "block_actions" },
  });
  // Slack wants the acknowledgement within 3 seconds; it goes before the work starts.
  assert.deepEqual(s.sockets[0]?.sent, [JSON.stringify({ envelope_id: "e-batch" })]);
  release();
  stop.abort();
  await done;
});

test("socket: a silent connection is replaced, the new one first, and nothing more is read from the old", async () => {
  const s = slackWith();
  const stop = new AbortController();
  const logs: string[] = [];
  const done = socketMode(s.app, async () => {}, {
    ...fast,
    idleMs: 60,
    socket: s.socket,
    signal: stop.signal,
    log: (l) => logs.push(l),
  });
  await until(() => s.sockets.length === 1);
  s.sockets[0]?.die();
  await until(() => s.sockets.length === 2 && Boolean(s.sockets[0]?.closed));
  assert.match(logs.join("\n"), /nothing from Slack for 60ms/);
  assert.match(logs.join("\n"), /reconnected to Slack/);
  stop.abort();
  await done;
});

test("socket: an idle connection that answers pings is kept", async () => {
  const s = slackWith();
  const stop = new AbortController();
  const logs: string[] = [];
  const done = socketMode(s.app, async () => {}, {
    ...fast,
    idleMs: 200,
    socket: s.socket,
    signal: stop.signal,
    log: (l) => logs.push(l),
  });
  try {
    await until(() => s.sockets.length === 1);
    // Slack sends an idle workspace no event for three idle periods and more.
    await wait(700);
    assert.equal(s.sockets.length, 1, logs.join("\n"));
    assert.ok((s.sockets[0]?.pings ?? 0) >= 3, "the watchdog pings the connection in use");
    assert.doesNotMatch(logs.join("\n"), /replacing the connection/);
  } finally {
    stop.abort();
    await done;
  }
});

test("socket: a connection that stops answering pings is replaced", async () => {
  const s = slackWith();
  const stop = new AbortController();
  const logs: string[] = [];
  const done = socketMode(s.app, async () => {}, {
    ...fast,
    idleMs: 200,
    socket: s.socket,
    signal: stop.signal,
    log: (l) => logs.push(l),
  });
  try {
    await until(() => s.sockets.length === 1);
    await wait(300);
    assert.equal(s.sockets.length, 1, `kept while it answers:\n${logs.join("\n")}`);
    const first = s.sockets[0] as FakeSocket;
    first.answers = false;
    await until(() => s.sockets.length === 2 && first.closed);
    assert.match(logs.join("\n"), /nothing from Slack for 200ms/);
  } finally {
    stop.abort();
    await done;
  }
});

/** A Socket Mode server on this host that says hello and then sends nothing. */
async function quietSlack(autoPong: boolean) {
  const server = new WebSocketServer({ host: "127.0.0.1", port: 0, autoPong });
  await once(server, "listening");
  let connections = 0;
  let pings = 0;
  server.on("connection", (ws) => {
    connections += 1;
    ws.on("ping", () => {
      pings += 1;
    });
    ws.send(JSON.stringify({ type: "hello" }));
  });
  const { port } = server.address() as AddressInfo;
  const url = `ws://127.0.0.1:${port}/link`;
  const app: SlackApi = {
    async call<T>(): Promise<T> {
      return { url } as T;
    },
    async respond() {},
  };
  const close = async () => {
    for (const ws of server.clients) ws.terminate();
    await new Promise((r) => server.close(r));
  };
  return { app, url, close, connections: () => connections, pings: () => pings };
}

/**
 * A forward proxy on this host, as an egress proxy is. It passes a WebSocket
 * upgrade on to the address in its request line and records each one.
 */
async function egressProxy() {
  const seen: string[] = [];
  const server = createServer((req, res) => {
    seen.push(`${req.method} ${req.url}`);
    res.writeHead(502).end();
  });
  server.on("upgrade", (req, client, head) => {
    seen.push(`UPGRADE ${req.url}`);
    const target = new URL(String(req.url));
    const upstream = dial(Number(target.port), target.hostname, () => {
      let request = `${req.method} ${target.pathname}${target.search} HTTP/1.1\r\n`;
      for (let i = 0; i < req.rawHeaders.length; i += 2) {
        request += `${req.rawHeaders[i]}: ${req.rawHeaders[i + 1]}\r\n`;
      }
      upstream.write(`${request}\r\n`);
      upstream.write(head);
      upstream.pipe(client);
      client.pipe(upstream);
    });
    upstream.on("error", () => client.destroy());
    client.on("error", () => upstream.destroy());
  });
  server.listen(0, "127.0.0.1");
  await once(server, "listening");
  const { port } = server.address() as AddressInfo;
  const close = async () => {
    server.closeAllConnections();
    await new Promise((r) => server.close(r));
  };
  return { url: `http://127.0.0.1:${port}`, seen, close };
}

/**
 * Run Socket Mode against `url` for `ms` in a new Node process given only
 * `env`, since Node reads its proxy settings when it starts. Returns what
 * the connection logged.
 */
async function socketModeIn(env: Record<string, string>, url: string, ms: number) {
  const script = `
    import { socketMode } from ${JSON.stringify(new URL("./slack.ts", import.meta.url).href)};
    const stop = new AbortController();
    const logs = [];
    const app = { async call() { return { url: ${JSON.stringify(url)} }; }, async respond() {} };
    setTimeout(() => stop.abort(), ${ms});
    await socketMode(app, async () => {}, {
      idleMs: 300, tickMs: 20, helloMs: 2000, maxAttempts: 1, signal: stop.signal, log: (l) => logs.push(l),
    }).catch((e) => logs.push(e.message));
    console.log(JSON.stringify(logs));
  `;
  const keep = Object.fromEntries(
    ["PATH", "HOME", "TMPDIR"].flatMap((k) => (process.env[k] ? [[k, process.env[k]]] : [])),
  );
  const child = spawn(process.execPath, ["--import", "tsx", "--input-type=module", "-e", script], {
    cwd: fileURLToPath(new URL("..", import.meta.url)),
    env: { ...keep, ...env },
    stdio: ["ignore", "pipe", "pipe"],
  });
  let out = "";
  let err = "";
  child.stdout.on("data", (d) => {
    out += d;
  });
  child.stderr.on("data", (d) => {
    err += d;
  });
  const [code] = await once(child, "exit");
  assert.equal(code, 0, err);
  return JSON.parse(out.trim().split("\n").at(-1) ?? "[]") as string[];
}

test("socket: the connection takes the proxy the environment names, and its pings keep it", async () => {
  const slack = await quietSlack(true);
  const proxy = await egressProxy();
  try {
    const logs = await socketModeIn(
      { NODE_USE_ENV_PROXY: "1", HTTP_PROXY: proxy.url, HTTPS_PROXY: proxy.url },
      slack.url,
      1_000,
    );
    // The upgrade is an HTTP request, so the proxy is asked for the http:// address.
    assert.deepEqual(
      proxy.seen,
      [`UPGRADE ${slack.url.replace(/^ws:/, "http:")}`],
      logs.join("\n"),
    );
    assert.ok(logs.includes("connected to Slack"), logs.join("\n"));
    assert.doesNotMatch(logs.join("\n"), /replacing the connection/);
    assert.equal(slack.connections(), 1);
    assert.ok(slack.pings() >= 3, `Slack was pinged ${slack.pings()} times through the proxy`);
  } finally {
    await proxy.close();
    await slack.close();
  }
});

test("socket: a host NO_PROXY names is reached directly, and its pings keep it", async () => {
  const slack = await quietSlack(true);
  const proxy = await egressProxy();
  try {
    const logs = await socketModeIn(
      {
        NODE_USE_ENV_PROXY: "1",
        HTTP_PROXY: proxy.url,
        HTTPS_PROXY: proxy.url,
        NO_PROXY: "127.0.0.1",
      },
      slack.url,
      1_000,
    );
    assert.deepEqual(proxy.seen, [], logs.join("\n"));
    assert.ok(logs.includes("connected to Slack"), logs.join("\n"));
    assert.doesNotMatch(logs.join("\n"), /replacing the connection/);
    assert.equal(slack.connections(), 1);
    assert.ok(slack.pings() >= 3, `Slack was pinged ${slack.pings()} times`);
  } finally {
    await proxy.close();
    await slack.close();
  }
});

test("socket: by default a real WebSocket pings, and Slack's pongs keep an idle connection", async () => {
  const slack = await quietSlack(true);
  const stop = new AbortController();
  const logs: string[] = [];
  const done = socketMode(slack.app, async () => {}, {
    ...fast,
    idleMs: 300,
    tickMs: 20,
    signal: stop.signal,
    log: (l) => logs.push(l),
  });
  try {
    await until(() => slack.connections() === 1 && logs.includes("connected to Slack"));
    await wait(1_000);
    assert.equal(slack.connections(), 1, logs.join("\n"));
    assert.ok(slack.pings() >= 3, `Slack was pinged ${slack.pings()} times`);
    assert.doesNotMatch(logs.join("\n"), /replacing the connection/);
  } finally {
    stop.abort();
    await done;
    await slack.close();
  }
});

test("socket: by default a real WebSocket whose pings go unanswered is replaced", async () => {
  const slack = await quietSlack(false);
  const stop = new AbortController();
  const logs: string[] = [];
  const done = socketMode(slack.app, async () => {}, {
    ...fast,
    idleMs: 300,
    tickMs: 20,
    signal: stop.signal,
    log: (l) => logs.push(l),
  });
  try {
    await until(() => slack.connections() >= 2 && logs.includes("reconnected to Slack"), 3_000);
    assert.equal(slack.pings() > 0, true, "the dead connection was pinged first");
    assert.match(logs.join("\n"), /nothing from Slack for 300ms/);
  } finally {
    stop.abort();
    await done;
    await slack.close();
  }
});

test("socket: waking from sleep replaces the connection", async () => {
  const s = slackWith();
  const stop = new AbortController();
  const logs: string[] = [];
  const done = socketMode(s.app, async () => {}, {
    ...fast,
    sleepMs: 50,
    socket: s.socket,
    signal: stop.signal,
    log: (l) => logs.push(l),
  });
  await until(() => s.sockets.length === 1);
  await wait(15);
  // The process is frozen, as a laptop lid closing would freeze it.
  const frozen = Date.now() + 150;
  while (Date.now() < frozen) {}
  await until(() => s.sockets.length === 2);
  assert.match(logs.join("\n"), /asleep/);
  stop.abort();
  await done;
});

test("socket: a close or a disconnect opens the next connection", async () => {
  const s = slackWith();
  const stop = new AbortController();
  const done = socketMode(s.app, async () => {}, {
    ...fast,
    socket: s.socket,
    signal: stop.signal,
  });
  await until(() => s.sockets.length === 1);
  await wait(5);
  s.sockets[0]?.close();
  await until(() => s.sockets.length === 2);
  await wait(5);
  s.sockets[1]?.deliver({ type: "disconnect", reason: "refresh_requested" });
  await until(() => s.sockets.length === 3 && Boolean(s.sockets[1]?.closed));
  stop.abort();
  await done;
});

test("socket: failures back off and recover; too many in a row give up so a supervisor restarts", async () => {
  const flaky = slackWith({ fail: 3 });
  const stop = new AbortController();
  const done = socketMode(flaky.app, async () => {}, {
    ...fast,
    maxAttempts: 5,
    socket: flaky.socket,
    signal: stop.signal,
  });
  await until(() => flaky.sockets.length === 1);
  assert.equal(flaky.opens(), 4);
  stop.abort();
  await done;

  const down = slackWith({ fail: "always" });
  await assert.rejects(
    socketMode(down.app, async () => {}, { ...fast, maxAttempts: 4, socket: down.socket }),
    (e: Error) => e instanceof SocketGaveUp && /4 failed attempts/.test(e.message),
  );
  assert.equal(down.opens(), 4);

  const mute = slackWith({ hello: false });
  await assert.rejects(
    socketMode(mute.app, async () => {}, {
      ...fast,
      helloMs: 10,
      maxAttempts: 2,
      socket: mute.socket,
    }),
    /no hello within 10ms/,
  );
  assert.equal(mute.sockets.length, 2);
  assert.ok(mute.sockets.every((ws) => ws.closed));
});

test("socket: liveness settings are read from the environment and checked", () => {
  const env = {
    SLACK_BOT_TOKEN: "b",
    SLACK_APP_TOKEN: "a",
    SLACK_TEAM_ID: "T1",
    HUMAGEN_TENANT: "t",
  };
  assert.deepEqual(readConfig(env).slack.socket, {});
  assert.deepEqual(
    readConfig({ ...env, SLACK_SOCKET_IDLE_MS: "60000", SLACK_SOCKET_MAX_ATTEMPTS: "3" }).slack
      .socket,
    { idleMs: 60_000, maxAttempts: 3 },
  );
  assert.throws(
    () => readConfig({ ...env, SLACK_SOCKET_IDLE_MS: "5", SLACK_SOCKET_MAX_ATTEMPTS: "x" }),
    /SLACK_SOCKET_IDLE_MS must be .*; SLACK_SOCKET_MAX_ATTEMPTS must be/,
  );
});
