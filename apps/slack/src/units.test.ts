import assert from "node:assert/strict";
import { test } from "node:test";
import { choose, mayRoute, tagLeading } from "./agents.ts";
import { NEEDED, readConfig, USEFUL } from "./config.ts";
import {
  type ClientRecord,
  clientCredentials,
  frames,
  type HumagenError,
  httpHumagen,
  staticToken,
  THREAD_BEFORE_SESSIONS,
} from "./humagen.ts";
import { eventKey, runId, sessionOf, tagId, threadKey } from "./keys.ts";

const session = { team: "T01ABCDEF", channel: "C01ABCDEF", threadTs: "1700000000.000100" };

test("a thread names its conversation, and the name leads back to the thread", () => {
  const key = threadKey(session);
  assert.equal(key, "slack-T01ABCDEF-C01ABCDEF-1700000000-000100");
  assert.match(key, /^[A-Za-z0-9_-]+$/, "a run id is a bus topic segment");
  assert.deepEqual(sessionOf("svc-slack", tagId("svc-slack", key)), session);
  // The run id is the runtime's: the workspace and the trigger id, hashed as
  // `RunID` in `humagen-sdk/orchestration/runtime` does. These match the Go implementation.
  assert.equal(runId("acme", "svc-slack", key), "rdd6a9402cbeb5e28153f6bf63050792c");
  assert.match(runId("acme", "svc-slack", key), /^r[0-9a-f]{32}$/);
  assert.notEqual(runId("acme", "svc-slack", key), runId("globex", "svc-slack", key));
});

test("a conversation this app did not name is not taken for one of its threads", () => {
  assert.equal(sessionOf("svc-slack", "api-dana-01J8ZK"), null);
  assert.equal(sessionOf("svc-slack", tagId("someone-else", threadKey(session))), null);
  assert.equal(
    sessionOf("svc-slack", "api-9-svc-slack-slack-T01ABCDEF-C01ABCDEF-17-1-extra"),
    null,
  );
  // The subject's length keeps two callers apart even when their ids run together.
  assert.notEqual(tagId("a", "b-c"), tagId("a-b", "c"));
  assert.equal(tagId("svc-slack", "k"), "api-9-svc-slack-k");
});

test("an event's key is its message, or its message and the trigger that asked about it", () => {
  assert.equal(
    eventKey(session, "1700000050.000200"),
    "slack-T01ABCDEF-C01ABCDEF-1700000050-000200",
  );
  assert.equal(
    eventKey(session, session.threadTs),
    threadKey(session),
    "a thread's first message is the thread",
  );
  assert.equal(
    eventKey(session, "1700000050.000200", "12.34.abc"),
    "slack-T01ABCDEF-C01ABCDEF-1700000050-000200-12-34-abc",
  );
});

const agents = [{ name: "lead" }, { name: "helper" }, { name: "docs-bot" }];
const client = (over: Partial<ClientRecord>): ClientRecord => ({
  id: "c1",
  surface: "slack",
  enabled: true,
  ...over,
});

test("choose: a named agent, then the default, then the platform's default", () => {
  assert.deepEqual(choose("@helper look at this", agents, { defaultAgent: "lead" }), {
    agent: "helper",
    text: "look at this",
    how: "named",
  });
  assert.deepEqual(choose("ask @docs-bot, please", agents, {}), {
    agent: "docs-bot",
    text: "ask , please",
    how: "named",
  });
  assert.deepEqual(choose("could @docs-bot look?", agents, {}), {
    agent: "docs-bot",
    text: "could look?",
    how: "named",
  });
  assert.deepEqual(choose("hello", agents, { defaultAgent: "lead" }), {
    agent: "lead",
    text: "hello",
    how: "default",
  });
  assert.deepEqual(choose("hello", agents, {}), { agent: "", text: "hello", how: "inherited" });
  // An address is not a name, and neither is a word that is no agent.
  assert.equal(choose("mail dana@helper.example", agents, {}).how, "inherited");
  assert.equal(choose("@someone hello", agents, {}).text, "@someone hello");
  // Naming an agent and saying nothing else still sends the words.
  assert.equal(choose("@helper", agents, {}).text, "@helper");
});

test("choose: the agent named first after the app's opening mention", () => {
  const addressed = { addressed: true };
  assert.deepEqual(
    choose("docs-bot: summarize this", agents, { defaultAgent: "lead" }, addressed),
    {
      agent: "docs-bot",
      text: "summarize this",
      how: "named",
    },
  );
  assert.deepEqual(choose("ask Helper why did CI fail?", agents, {}, addressed), {
    agent: "helper",
    text: "why did CI fail?",
    how: "named",
  });
  // A bare first word is part of the question, even when an agent has that name.
  assert.equal(
    choose("helper broke it", agents, { defaultAgent: "lead" }, addressed).agent,
    "lead",
  );
  // "ask" alone, or a first word that is no agent, names nobody.
  assert.equal(
    choose("ask what changed", agents, { defaultAgent: "lead" }, addressed).agent,
    "lead",
  );
  assert.equal(
    choose("helpers: welcome", agents, { defaultAgent: "lead" }, addressed).agent,
    "lead",
  );
  // An agent this surface may not route to is no name.
  const narrow = { client: client({ default_agent: "lead", agents: ["lead"] }) };
  assert.equal(choose("helper: look", agents, narrow, addressed).agent, "lead");
});

test("choose: a thread reply or a direct message reads its first word as words", () => {
  // Not addressed: no opening mention of the app.
  assert.equal(choose("helper: broke it", agents, { defaultAgent: "lead" }).agent, "lead");
  assert.equal(choose("ask helper why", agents, { defaultAgent: "lead" }).agent, "lead");
  // An @name anywhere still tags, as before.
  assert.equal(choose("@helper look", agents, { defaultAgent: "lead" }).agent, "helper");
});

test("tagLeading writes the agent named first as the tag the platform reads", () => {
  assert.equal(tagLeading("ask docs-bot summarize", agents), "@docs-bot summarize");
  assert.equal(tagLeading("docs-bot: summarize", agents), "@docs-bot summarize");
  assert.equal(tagLeading("docs-bot summarize", agents), "docs-bot summarize");
  assert.equal(tagLeading("what changed?", agents), "what changed?");
});

test("choose: @auto names nobody, and * as the default lets agents decide where the surface may route to any agent", () => {
  assert.deepEqual(choose("@auto who knows billing?", agents, {}), {
    agent: "",
    text: "@auto who knows billing?",
    how: "inherited",
  });
  assert.equal(
    choose("hi", agents, { client: client({ default_agent: "*", agents: ["*"] }) }).agent,
    "*",
  );
  // A client that lists its agents keeps its list.
  assert.equal(
    choose("@auto hi", agents, {
      client: client({ default_agent: "docs-bot", agents: ["helper"] }),
    }).agent,
    "docs-bot",
  );
});

test("choose: a client that lists its agents never sends *, which the platform would ask past its list", () => {
  const listed = { client: client({ default_agent: "*", agents: ["helper"] }) };
  for (const text of ["@auto who knows billing?", "who knows billing?", "@auto @lead hi"]) {
    const picked = choose(text, agents, listed);
    assert.notEqual(picked.agent, "*", text);
    assert.ok(picked.agent === null || mayRoute(listed, picked.agent), text);
  }
  assert.equal(choose("@auto @helper hi", agents, listed).agent, "helper");
  assert.equal(mayRoute(listed, "*"), false);
  assert.equal(mayRoute({ client: client({ enabled: false, agents: ["*"] }) }, "*"), false);
  assert.equal(mayRoute({}, "*"), true);
});

test("choose: a client's list is default deny", () => {
  const listed = { client: client({ default_agent: "docs-bot", agents: ["helper"] }) };
  assert.equal(choose("@helper hi", agents, listed).agent, "helper");
  assert.equal(
    choose("@lead hi", agents, listed).agent,
    "docs-bot",
    "a name outside the list is not an agent",
  );
  assert.equal(
    choose("hi", agents, { client: client({}) }).agent,
    null,
    "no default and no list routes to nothing",
  );
  assert.equal(
    choose("hi", agents, { client: client({ agents: ["helper"] }) }).agent,
    null,
    "the platform's default could be outside the list",
  );
  assert.equal(choose("hi", agents, { client: client({ agents: ["*"] }) }).how, "inherited");
  assert.equal(
    choose("@helper hi", agents, { client: client({ enabled: false, agents: ["*"] }) }).agent,
    null,
  );
  assert.equal(mayRoute({ client: client({ agents: ["*"] }) }, "anything"), true);
  assert.equal(mayRoute({}, "anything"), true);
});

test("config: every missing name is reported at once, and no value is echoed", () => {
  assert.throws(
    () => readConfig({ SLACK_BOT_TOKEN: "not-a-real-token" }),
    (e: Error) =>
      /SLACK_APP_TOKEN, SLACK_TEAM_ID, HUMAGEN_TENANT/.test(e.message) &&
      !e.message.includes("not-a-real-token"),
  );
  const cfg = readConfig({
    SLACK_BOT_TOKEN: "b",
    SLACK_APP_TOKEN: "a",
    SLACK_TEAM_ID: "T01ABCDEF",
    SLACK_OPERATORS: "U01ABCDEF, U02ABCDEF",
    HUMAGEN_TENANT: "acme",
    HUMAGEN_PUBLIC_URL: "https://humagen.example.com/",
  });
  assert.equal(cfg.humagen.url, "http://127.0.0.1:8080");
  assert.equal(cfg.humagen.publicUrl, "https://humagen.example.com");
  assert.deepEqual(cfg.slack.operators, ["U01ABCDEF", "U02ABCDEF"]);
});

test("a console address on this machine is never linked from Slack", () => {
  const base = {
    SLACK_BOT_TOKEN: "b",
    SLACK_APP_TOKEN: "a",
    SLACK_TEAM_ID: "T01ABCDEF",
    HUMAGEN_TENANT: "acme",
  };
  for (const address of [
    "http://127.0.0.1:8095",
    "http://localhost:8080/",
    "http://console.localhost:8080",
    "http://[::1]:8080",
    "http://0.0.0.0:8080",
  ]) {
    const cfg = readConfig({ ...base, HUMAGEN_PUBLIC_URL: address });
    assert.equal(cfg.humagen.publicUrl, undefined, address);
    assert.equal(cfg.notes.filter((n) => n.includes("HUMAGEN_PUBLIC_URL")).length, 1, address);
  }
  const cfg = readConfig({ ...base, HUMAGEN_PUBLIC_URL: "https://localhost.example.com" });
  assert.equal(cfg.humagen.publicUrl, "https://localhost.example.com");
  assert.deepEqual(cfg.notes, []);
});

const stream = (...chunks: string[]) =>
  new ReadableStream<Uint8Array>({
    start(c) {
      for (const chunk of chunks) c.enqueue(new TextEncoder().encode(chunk));
      c.close();
    },
  });

test("frames: split anywhere, named events, comments and multi-line data", async () => {
  const out = [];
  const body = stream(
    ": keep-alive\n\nda",
    'ta: {"seq":1}\n\nevent: inbox\ndata: {"id":"m1"}\n',
    "\ndata: a\ndata: b\r\n\r\n",
    "data: lost",
  );
  for await (const f of frames(body)) out.push(f);
  assert.deepEqual(out, [
    { event: "message", data: '{"seq":1}' },
    { event: "inbox", data: '{"id":"m1"}' },
    { event: "message", data: "a\nb" },
  ]);
});

/** A fetch that answers from a list and remembers what it was asked. */
function fakeFetch(answers: (Response | (() => Response))[]) {
  const asked: { url: string; init: RequestInit }[] = [];
  const fn = (async (url: string | URL | Request, init: RequestInit = {}) => {
    asked.push({ url: String(url), init });
    const next = answers.shift();
    if (!next) throw new Error(`unexpected request to ${url}`);
    return typeof next === "function" ? next() : next;
  }) as typeof fetch;
  return { fn, asked };
}
const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { "content-type": "application/json" } });

test("createRun sends only the body the route accepts, with the key as a header", async () => {
  const { fn, asked } = fakeFetch([json({ id: "api-svc-k1", agent: "lead" }, 202)]);
  const c = httpHumagen({
    baseUrl: "http://humagen.test/",
    token: staticToken("t0k"),
    fetch: fn,
  });
  await c.createRun({ agent: "lead", text: "hello", after: "api-svc-k0" }, "k1");
  assert.equal(asked[0]?.url, "http://humagen.test/api/v1/runs");
  const headers = asked[0]?.init.headers as Record<string, string>;
  assert.equal(headers["Idempotency-Key"], "k1");
  assert.equal(headers.authorization, "Bearer t0k");
  // The route rejects fields it does not know, so nothing else may be in the body.
  assert.deepEqual(JSON.parse(String(asked[0]?.init.body)), {
    agent: "lead",
    text: "hello",
    after: "api-svc-k0",
  });
});

test("a person's projects are read for them through the client, every page", async () => {
  const project = (name: string) => ({
    name,
    kind: "team",
    path: [{ name }],
    active: 0,
    mine: true,
  });
  const { fn, asked } = fakeFetch([
    json({ projects: [project("Field")], next: "c1" }),
    json({ projects: [project("Launch")], next: null }),
  ]);
  const c = httpHumagen({ baseUrl: "http://humagen.test", token: staticToken(), fetch: fn });
  const got = await c.projectsFor({ client: "app", user: "U0ANA" });
  assert.deepEqual(
    got.map((p) => p.name),
    ["Field", "Launch"],
  );
  assert.deepEqual(
    asked.map((a) => a.url),
    [
      "http://humagen.test/api/v1/projects?act_as_client=app&act_as_user=U0ANA&limit=200",
      "http://humagen.test/api/v1/projects?act_as_client=app&act_as_user=U0ANA&limit=200&before=c1",
    ],
  );
});

test("a failure humagen gives a code for carries it, and one without has none", async () => {
  const { fn } = fakeFetch([
    json({ error: "this thread started before sessions", code: "thread_before_sessions" }, 409),
    json({ error: "nobody is listening in this thread" }, 409),
  ]);
  const c = httpHumagen({ baseUrl: "http://humagen.test", token: staticToken(), fetch: fn });
  const body = {
    text: "and the invoice?",
    act_as: { client: "app", user: "U0ANA" },
    surface: { client: "app", channel: "C01", ts: "1.1", message: "1.2", app_user: "U0APP" },
  };
  await assert.rejects(
    c.postSession(body),
    (e: HumagenError) => e.status === 409 && e.code === THREAD_BEFORE_SESSIONS,
  );
  await assert.rejects(
    c.postSession(body),
    (e: HumagenError) => e.status === 409 && e.code === undefined,
  );
});

test("a refusal carries the limit, a missing object is null, and an error keeps its status", async () => {
  const { fn } = fakeFetch([
    json(
      {
        error: "the workspace reached 200 runs today",
        limit: "runs",
        remaining: 0,
        resets_at: "2026-10-10T00:00:00Z",
        policy: { version: 3 },
      },
      429,
    ),
    json({ error: "not found" }, 404),
    json({ error: "not found" }, 404),
    json({ error: "you need runs:write" }, 403),
  ]);
  const c = httpHumagen({ baseUrl: "http://humagen.test", token: staticToken(), fetch: fn });
  await assert.rejects(
    c.createRun({ agent: "", text: "x" }, "k"),
    (e: HumagenError) =>
      e.status === 429 && e.refusal?.limit === "runs" && e.refusal.policy?.version === 3,
  );
  assert.equal(await c.getRun("nope"), null);
  assert.equal(await c.getThread("nope"), null);
  await assert.rejects(
    c.stopRun("r1"),
    (e: HumagenError) => e.status === 403 && e.refusal === undefined,
  );
});

test("the event stream hands each event on once across a reconnect, and ends on abort", async () => {
  const frame = (seq: number, kind: string) =>
    `data: ${JSON.stringify({ id: `e${seq}`, type: kind, seq, run: "r1", agent: "lead", data: {} })}\n\n`;
  const sse =
    (...parts: string[]) =>
    () =>
      new Response(stream(...parts), { status: 200 });
  const { fn, asked } = fakeFetch([
    sse(
      frame(1, "run.accepted.v1"),
      'event: inbox\ndata: {"id":"m1","kind":"memory"}\n\n',
      'event: thread\ndata: {"id":"th1"}\n\n',
      "data: not json\n\n",
      // A frame with no run or sequence number cannot be told from a replay.
      `data: ${JSON.stringify({ id: "x", type: "run.delta.text.v1", data: { text: "?" } })}\n\n`,
    ),
    // The server replays what the bus holds on every open.
    sse(frame(1, "run.accepted.v1"), frame(2, "run.completed.v1")),
  ]);
  const c = httpHumagen({
    baseUrl: "http://humagen.test",
    token: staticToken(),
    fetch: fn,
    reconnectMs: 0,
  });
  const stop = new AbortController();
  const got: string[] = [];
  for await (const item of c.runEvents({ id: "r1", agent: "lead" }, { signal: stop.signal })) {
    got.push(item.type === "event" ? item.event.type : `inbox:${item.notice.id}`);
    if (item.type === "event" && item.event.type === "run.completed.v1") stop.abort();
  }
  assert.deepEqual(got, ["run.accepted.v1", "inbox:m1", "run.completed.v1"]);
  assert.equal(asked[0]?.url, "http://humagen.test/api/v1/events?run=r1");
});

test("the inbox stream says each time it opens, first and after every reconnect, before what it carries", async () => {
  const sse =
    (...parts: string[]) =>
    () =>
      new Response(stream(...parts), { status: 200 });
  const notice = (id: string) =>
    `event: inbox\ndata: ${JSON.stringify({ id, kind: "announcement", state: "open" })}\n\n`;
  const { fn, asked } = fakeFetch([
    sse(notice("m1")),
    () => new Response("unavailable", { status: 503 }),
    sse(notice("m2")),
  ]);
  const c = httpHumagen({
    baseUrl: "http://humagen.test",
    token: staticToken(),
    fetch: fn,
    reconnectMs: 0,
  });
  const stop = new AbortController();
  const seen: string[] = [];
  for await (const n of c.notices({ signal: stop.signal, opened: () => seen.push("opened") })) {
    seen.push(n.id);
    if (n.id === "m2") stop.abort();
  }
  // A stream that answered 503 never opened, so it says nothing.
  assert.deepEqual(seen, ["opened", "m1", "opened", "m2"]);
  assert.equal(asked.length, 3);
  // The inbox is asked for by the contract's flag, with no run.
  assert.equal(asked[0]?.url, "http://humagen.test/api/v1/events?inbox=true");
});

test("a project's announcements are read newest first from its inbox, withdrawn ones too, the workspace's as ~", async () => {
  const { fn, asked } = fakeFetch([
    json({ messages: [{ id: "m2", kind: "announcement" }], next: null }),
    json({ messages: [], next: null }),
  ]);
  const c = httpHumagen({ baseUrl: "http://humagen.test", token: staticToken(), fetch: fn });
  assert.deepEqual(
    (await c.announcements("Field", 50)).map((m) => m.id),
    ["m2"],
  );
  assert.deepEqual(await c.announcements("", 50), []);
  assert.equal(
    asked[0]?.url,
    "http://humagen.test/api/v1/projects/Field/inbox?kind=announcement&state=all&limit=50",
  );
  assert.equal(
    asked[1]?.url,
    "http://humagen.test/api/v1/projects/~/inbox?kind=announcement&state=all&limit=50",
  );
});

test("an event stream the caller may not read is an error, not a retry loop", async () => {
  const { fn } = fakeFetch([json({ error: "you need runs:read" }, 403)]);
  const c = httpHumagen({
    baseUrl: "http://humagen.test",
    token: staticToken(),
    fetch: fn,
    reconnectMs: 0,
  });
  await assert.rejects(async () => {
    for await (const _ of c.runEvents(
      { id: "r1", agent: "lead" },
      { signal: new AbortController().signal },
    )) {
      // nothing arrives
    }
  }, /403/);
});

test("a machine token is asked for once, kept, and asked for again when refused", async () => {
  let clock = 0;
  const issued = fakeFetch([
    json({ access_token: "first", expires_in: 3600 }),
    json({ access_token: "second", expires_in: 3600 }),
  ]);
  const token = clientCredentials({
    tokenUrl: "https://idp.example.com/oauth2/token",
    clientId: "slack-app",
    clientSecret: "not-a-real-secret",
    scopes: ["humagen:runs:read", "humagen:runs:write"],
    fetch: issued.fn,
    now: () => clock,
  });
  const api = fakeFetch([
    json({ error: "sign in to continue" }, 401),
    json({ principal: { subject: "slack-app", tenant: "acme", kind: "machine" }, permissions: [] }),
  ]);
  const c = httpHumagen({ baseUrl: "http://humagen.test", token, fetch: api.fn });
  assert.equal((await c.getMe()).principal.subject, "slack-app");
  assert.equal(issued.asked.length, 2, "the refusal asks the provider again");
  assert.equal(
    (api.asked[1]?.init.headers as Record<string, string>).authorization,
    "Bearer second",
  );
  const form = new URLSearchParams(String(issued.asked[0]?.init.body));
  assert.equal(form.get("grant_type"), "client_credentials");
  assert.equal(form.get("scope"), "humagen:runs:read humagen:runs:write");
  assert.ok(
    !String(issued.asked[0]?.init.body).includes("not-a-real-secret"),
    "the secret travels in the header only",
  );

  clock = 1000;
  assert.equal(await token(), "second", "a held token is reused");
  clock = 3_600_000;
  await assert.rejects(token(), /did not issue a token|unexpected request/);
});

test("the README's least privilege and the app's own lists cover every route it calls as its machine", async () => {
  const { readFileSync } = await import("node:fs");
  const read = (path: string) => readFileSync(new URL(path, import.meta.url), "utf8");
  // What each operation needs, from the spec.
  const need = new Map<string, string>();
  let path = "";
  let method = "";
  for (const line of read("../../../api/openapi.yaml").split("\n")) {
    const p = /^ {2}(\/api\/\S*):$/.exec(line);
    if (p) path = p[1] ?? "";
    const m = /^ {4}(get|post|put|patch|delete):$/.exec(line);
    if (m) method = (m[1] ?? "").toUpperCase();
    const x = /^ {6}x-permission: (\S+)$/.exec(line);
    // The spec writes a permission bare or quoted: both name the same one.
    if (x && path && method) need.set(`${method} ${path}`, (x[1] ?? "").replace(/^"|"$/g, ""));
  }
  // The routes the app calls, as httpHumagen's table says.
  const routes = [
    ...read("./humagen.ts").matchAll(/`(GET|POST|PUT|PATCH|DELETE) (\/api\/[^\s`?]*)/g),
  ];
  assert.ok(routes.length > 10, "the table was read");
  const scopes = new Set(
    [...read("../README.md").matchAll(/^\| `(humagen:[a-z]+:[a-z]+)` \|/gm)].map((m) => m[1]),
  );
  const shape = (route: string) => route.replace(/\{[^}]+\}/g, "{}");
  const byShape = new Map([...need].map(([route, permission]) => [shape(route), permission]));
  for (const [, verb, route] of routes) {
    const permission = byShape.get(shape(`${verb} ${route}`));
    assert.ok(permission, `${verb} ${route} is not in the spec`);
    if (permission === "authenticated") continue;
    assert.ok(scopes.has(`humagen:${permission}`), `${verb} ${route} needs humagen:${permission}`);
    // At startup the app warns about any permission it does not list as one it uses.
    assert.ok(USEFUL.includes(permission), `${verb} ${route} needs ${permission}, not in USEFUL`);
  }
  for (const scope of scopes) {
    const permission = (scope ?? "").replace(/^humagen:/, "");
    assert.ok(USEFUL.includes(permission), `the README asks for ${scope}, not in USEFUL`);
  }
  for (const permission of NEEDED) {
    assert.ok(scopes.has(`humagen:${permission}`), `${permission} is needed, not in the README`);
  }
});

test("a built-in mention needs a grant for that agent", () => {
  const known = [{ name: "humagen-analyst" }];
  const routing = { client: client({ agents: ["humagen-analyst"] }) };
  assert.deepEqual(choose("@humagen-analyst report", known, routing), {
    agent: "humagen-analyst",
    text: "report",
    how: "named",
  });
  assert.equal(choose("@humagen-writer report", known, routing).how, "none");
  assert.equal(choose("@humagen-analyst report", [], routing).how, "none");
});
