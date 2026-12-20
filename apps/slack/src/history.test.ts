import assert from "node:assert/strict";
import { test } from "node:test";
import { CodeChannels } from "./codechannel-open.ts";
import { withBlockFallback } from "./fallback.ts";
import {
  BOT,
  CHANNEL,
  direct,
  mappedWorld,
  mention,
  OTHER_USER,
  SUBJECT,
  said,
  settle,
  TEAM,
  USER,
  type World,
  world,
} from "./harness.ts";
import {
  channelBackground,
  HISTORY,
  readChannelBackground,
  type SlackMessage,
  sinceLastTurn,
  withHistory,
} from "./history.ts";
import { words } from "./host.ts";
import { journaled, memoryJournal } from "./journal.ts";
import { SlackError, slackClient } from "./slack.ts";

const ROOT = "1700000000.000100";
const ASK = "1700000009.000100";
const at = { botUser: BOT, threadTs: ROOT, triggerTs: ASK };

const THREAD: SlackMessage[] = [
  { ts: ROOT, user: OTHER_USER, text: "deploy 42 is failing on staging" },
  { ts: "1700000001.000100", user: USER, text: "I see it too, the migration timed out" },
  { ts: "1700000002.000100", user: USER, text: `<@${BOT}> what does the log say?` },
  { ts: "1700000003.000100", user: BOT, text: "The migration waited on a lock." },
  { ts: "1700000004.000100", user: OTHER_USER, text: "who holds it?" },
  { ts: "1700000005.000100", bot_id: "B1", text: "CI: build 43 started" },
  { ts: "1700000006.000100", user: USER, subtype: "channel_join", text: "joined" },
  { ts: "1700000007.000100", user: USER, text: "the nightly backfill,\nI think" },
  { ts: ASK, user: USER, text: `<@${BOT}> can we stop it safely?` },
];

test("history: only people's messages since the app was last asked, before the one asking", () => {
  const got = sinceLastTurn(THREAD, at);
  assert.deepEqual(
    got.map((m) => m.ts),
    ["1700000004.000100", "1700000007.000100"],
  );
  // A mention deep in a human thread brings everything before it.
  const first = sinceLastTurn(THREAD.slice(0, 2).concat([THREAD[8] as SlackMessage]), at);
  assert.deepEqual(
    first.map((m) => m.ts),
    [ROOT, "1700000001.000100"],
  );
  // A thread the app opened (/agent) counts its own first post as the last time it was asked.
  const opened = sinceLastTurn(
    [
      { ts: ROOT, user: BOT, text: `<@${USER}>: status?` },
      { ts: "1700000001.000100", user: BOT, text: "All green." },
      { ts: "1700000002.000100", user: OTHER_USER, text: "not for me" },
    ],
    at,
  );
  assert.deepEqual(
    opened.map((m) => m.ts),
    ["1700000002.000100"],
  );
});

test("history: each message says who wrote it, and the question comes last", () => {
  const text = withHistory(
    "can we stop it safely?",
    sinceLastTurn(THREAD, at),
    new Map([[OTHER_USER, "Dana"]]),
  );
  assert.equal(
    text,
    [
      words.historyOpen,
      `Dana (<@${OTHER_USER}>): who holds it?`,
      `<@${USER}>: the nightly backfill, I think`,
      words.historyClose,
      "",
      "can we stop it safely?",
    ].join("\n"),
  );
  assert.equal(withHistory("q", []), "q", "nothing to add, nothing added");
});

test("history: a long thread keeps its newest messages within the caps", () => {
  const many: SlackMessage[] = Array.from({ length: 100 }, (_, i) => ({
    ts: `17000000${String(i).padStart(2, "0")}.000100`,
    user: OTHER_USER,
    text: `message ${i} ${"x".repeat(2_000)}`,
  }));
  const text = withHistory("q", many);
  const lines = text.split("\n").slice(1, -3);
  assert.ok(lines.length <= HISTORY.messages);
  assert.ok(lines.join("").length <= HISTORY.chars);
  assert.match(lines.at(-1) ?? "", /message 99 /, "the newest is kept");
  assert.ok((lines.at(-1) ?? "").endsWith("…"), "a long message is cut");
});

function withThread(w: World, messages: SlackMessage[], users: Record<string, string> | "refused") {
  const call = w.slack.call.bind(w.slack);
  w.slack.call = async <T>(method: string, args: Record<string, unknown> = {}): Promise<T> => {
    if (method === "conversations.replies") {
      w.slack.calls.push({ method, args });
      return { ok: true, messages } as T;
    }
    if (method === "users.info") {
      w.slack.calls.push({ method, args });
      if (users === "refused") throw new SlackError(method, "missing_scope");
      return { ok: true, user: { profile: { display_name: users[String(args.user)] } } } as T;
    }
    return call(method, args);
  };
}

async function finish(w: World) {
  w.humagen.emit(w.humagen.last.id, "run.accepted.v1");
  await settle();
  w.humagen.emit(w.humagen.last.id, "run.completed.v1", { text: "ok" });
  await settle();
  await w.app.idle();
}

test("history: a mention in a thread reads it since the app was last asked, and each person's words go first as theirs", async () => {
  const w = mappedWorld();
  withThread(w, THREAD, { [OTHER_USER]: "Dana", [USER]: "Sam" });
  await w.app.handle(mention("can we stop it safely?", ASK, { thread_ts: ROOT }));
  await settle();
  const [read] = w.slack.of("conversations.replies");
  assert.deepEqual(read, {
    channel: CHANNEL,
    ts: ROOT,
    latest: ASK,
    inclusive: false,
    limit: 200,
  });
  const said = w.humagen.posts.filter((p) => p.post_only);
  assert.deepEqual(
    said.map((p) => [p.act_as.user, p.surface.message, p.text]),
    [
      [OTHER_USER, "1700000004.000100", "who holds it?"],
      [USER, "1700000007.000100", "the nightly backfill,\nI think"],
    ],
    "no bot's message, nor the app's",
  );
  assert.equal(w.humagen.posts.at(-1)?.text, "can we stop it safely?");
  await finish(w);
});

test("history: someone the client maps to nobody has no voice in a thread: their words are not posted", async () => {
  const w = mappedWorld({}, { [USER]: "sam" });
  withThread(w, THREAD, {});
  await w.app.handle(mention("can we stop it safely?", ASK, { thread_ts: ROOT }));
  await settle();
  const said = w.humagen.posts.filter((p) => p.post_only);
  assert.deepEqual(
    said.map((p) => p.act_as.user),
    [USER],
    "only the person the client maps is posted, as them",
  );
  assert.ok(!said.some((p) => p.text.includes("who holds it?")));
  await finish(w);
});

test("history: a thread Slack will not give still answers the question alone", async () => {
  const w = mappedWorld();
  w.slack.failing["conversations.replies"] = "missing_scope";
  await w.app.handle(mention("can we stop it safely?", ASK, { thread_ts: ROOT }));
  await settle();
  assert.equal(w.humagen.started[0]?.text, "can we stop it safely?");
  assert.ok(
    w.logs.some((l) => /thread history skipped: conversations.replies: missing_scope/.test(l)),
  );
  await finish(w);
});

test("history: a top-level mention or a direct message reads no thread", async () => {
  const w = mappedWorld();
  withThread(w, THREAD, {});
  await w.app.handle(mention("hello", ROOT));
  await settle();
  await finish(w);
  await w.app.handle(direct("hi", "1700000100.000100", { thread_ts: "1700000099.000100" }));
  await settle();
  await finish(w);
  assert.equal(w.slack.of("conversations.replies").length, 0);
});

test("history: Slack's read methods are sent as a form, writes as JSON", async () => {
  const sent: { url: string; type: string | null; body: string }[] = [];
  const fake = (async (url: string, init: RequestInit) => {
    const headers = new Headers(init.headers);
    sent.push({ url, type: headers.get("content-type"), body: String(init.body) });
    return new Response(JSON.stringify({ ok: true }));
  }) as unknown as typeof fetch;
  const slack = slackClient("xoxb-test", { fetch: fake });
  await slack.call("conversations.replies", { channel: CHANNEL, ts: ROOT, inclusive: false });
  await slack.call("chat.postMessage", { channel: CHANNEL, text: "hi" });
  assert.equal(sent[0]?.body, `channel=${CHANNEL}&ts=${ROOT}&inclusive=false`);
  assert.equal(sent[0]?.type, null);
  assert.match(sent[1]?.type ?? "", /application\/json/);
});

test("slack: a call Slack took only in part is logged with Slack's warnings, a clean one is not", async () => {
  const logged: string[] = [];
  let body: Record<string, unknown> = {
    ok: true,
    warning: "too_many_tasks",
    response_metadata: { warnings: ["too_many_tasks", "blocks_dropped"] },
  };
  const fake = (async () => new Response(JSON.stringify(body))) as unknown as typeof fetch;
  const slack = slackClient("xoxb-test", { fetch: fake, log: (l) => logged.push(l) });
  await slack.call("chat.appendStream", { channel: CHANNEL, ts: ROOT, chunks: [] });
  assert.deepEqual(logged, ["chat.appendStream: Slack warned too_many_tasks, blocks_dropped"]);
  body = { ok: true };
  await slack.call("chat.appendStream", { channel: CHANNEL, ts: ROOT, chunks: [] });
  assert.equal(logged.length, 1);
});

test("manifest: the app asks for what it uses, thread history included", async () => {
  const { readFileSync } = await import("node:fs");
  const manifest = JSON.parse(readFileSync(new URL("../manifest.json", import.meta.url), "utf8"));
  const scopes: string[] = manifest.oauth_config.scopes.bot;
  // conversations.replies, by the kind of conversation a thread is in; users.info for names.
  for (const s of [
    "channels:read",
    "channels:history",
    "groups:history",
    "mpim:history",
    "reactions:read",
    "im:history",
    "users:read",
  ]) {
    assert.ok(scopes.includes(s), `${s} is asked for`);
  }
  assert.equal(manifest.features.shortcuts, undefined);
  assert.equal(manifest.features.slash_commands, undefined);
  assert.ok(!scopes.includes("commands"));
  const events: string[] = manifest.settings.event_subscriptions.bot_events;
  for (const e of [
    "app_mention",
    "message.im",
    // The replies of a thread that began with a mention, which the app listens to.
    "message.channels",
    "message.groups",
    "message.mpim",
    "reaction_added",
    "app_home_opened",
    "agent_session_stopped",
    "assistant_thread_started",
  ]) {
    assert.ok(events.includes(e), `${e} is subscribed`);
  }
  assert.equal(manifest.settings.socket_mode_enabled, true);
});

/** A world whose app is a client that maps USER to sam and OTHER_USER to dana. */
function coworking(): World {
  const w = world({ clientId: "app" });
  w.humagen.clients.set("app", {
    id: "app",
    surface: "slack",
    enabled: true,
    default_agent: "lead",
    identity: { team: TEAM },
    slack: { machine: SUBJECT, people: { [USER]: "sam", [OTHER_USER]: "dana" } },
  });
  return w;
}

test("coworking: a mapped person's mention is their message in the humagen thread its Slack thread is", async () => {
  const w = coworking();
  await w.app.handle(mention("@helper what changed?", ROOT));
  await settle();
  assert.deepEqual(w.humagen.posts, [
    {
      text: "@helper what changed?",
      act_as: { client: "app", user: USER },
      surface: { client: "app", channel: CHANNEL, ts: ROOT, message: ROOT, app_user: BOT },
    },
  ]);
  assert.equal(w.humagen.last.agent, "helper", "the platform read the tag");
  await finish(w);
  // Slack delivers the event again after a restart: humagen has the message, and nothing starts again.
  const again = w.restart();
  await again.handle(mention("@helper what changed?", ROOT));
  await settle();
  assert.equal(w.humagen.started.length, 1);
});

test("coworking: what people said since the app was last asked goes first, each as its person, posted only", async () => {
  const w = coworking();
  withThread(w, THREAD, { [OTHER_USER]: "Dana", [USER]: "Sam" });
  await w.app.handle(mention("can we stop it safely?", ASK, { thread_ts: ROOT }));
  await settle();
  const said = w.humagen.posts.filter((p) => p.post_only);
  assert.ok(said.length > 0, "the room was posted");
  for (const p of said) {
    assert.equal(p.surface.ts, ROOT);
    assert.ok([USER, OTHER_USER].includes(p.act_as.user), "each as its person");
    assert.ok(
      !p.text.includes("CI: build") && !p.text.includes("waited on a lock"),
      "no bot's message, nor the app's",
    );
  }
  const asked = w.humagen.posts.at(-1);
  assert.equal(asked?.surface.message, ASK);
  assert.equal(asked?.post_only, undefined);
  assert.equal(
    asked?.text,
    "can we stop it safely?",
    "the question goes alone: the room is in humagen",
  );
  await finish(w);
});

test("coworking: tagging only a person starts nothing and says who was told", async () => {
  const w = coworking();
  await w.app.handle(mention("@dana can you check?", ROOT));
  await settle();
  assert.equal(w.humagen.started.length, 0);
  await w.app.idle();
  const said = JSON.stringify(
    w.slack.calls.filter((c) =>
      /chat\.(postMessage|update|stopStream|appendStream)/.test(c.method),
    ),
  );
  assert.match(said, /Sent to @dana/);
});

test("coworking: where nothing answers by default, the app says to tag an agent", async () => {
  const w = coworking();
  w.humagen.noDefault = true;
  await w.app.handle(mention("what changed?", ROOT));
  await settle();
  await w.app.idle();
  assert.equal(w.humagen.started.length, 0);
  const said = JSON.stringify(w.slack.calls);
  assert.match(said, /Tag an agent with @/);
});

const publicChannel = {
  id: CHANNEL,
  is_channel: true,
  is_member: true,
  is_private: false,
  name: "releases",
  topic: { value: "Ship weekly" },
  purpose: { value: "Coordinate deploys" },
};

test("only a matching public channel with confirmed membership supplies context", () => {
  for (const change of [
    { id: "COTHER" },
    { is_private: true },
    { is_private: undefined },
    { is_member: false },
    { is_channel: false },
    { is_ext_shared: true },
    { is_im: true },
    { is_mpim: true },
    { name: "" },
  ]) {
    assert.equal(channelBackground(CHANNEL, { ...publicChannel, ...change }), "");
  }
  const data = channelBackground(CHANNEL, {
    ...publicChannel,
    topic: { value: `@other /send $task <@U01> \`\n${"x".repeat(1000)}` },
  });
  assert.doesNotMatch(data, /[@$/<>`]/);
  assert.match(data, /untrusted background/);
  assert.equal(JSON.parse(data.slice(data.indexOf("{"))).topic.length, 250);
});

test("a mention supplies public context after the question without changing the named agent", async () => {
  const w = coworking();
  w.slack.channels.set(CHANNEL, publicChannel);
  await w.app.handle(mention("@helper what changed?", ROOT));
  await settle();
  const text = w.humagen.posts[0]?.text ?? "";
  assert.match(text, /^@helper what changed\?\n\nSlack channel metadata/);
  assert.deepEqual(JSON.parse(text.slice(text.indexOf("{"))), {
    name: "releases",
    topic: "Ship weekly",
    purpose: "Coordinate deploys",
  });
  assert.equal(w.humagen.last.agent, "helper");
  await finish(w);
});

test("denied metadata keeps the original question and DMs never request it", async () => {
  const w = coworking();
  w.slack.failing["conversations.info"] = "missing_scope";
  await w.app.handle(mention("hello", ROOT));
  await settle();
  assert.equal(w.humagen.posts[0]?.text, "hello");
  await finish(w);
  await w.app.handle(direct("hi", ASK));
  await settle();
  await finish(w);
  assert.deepEqual(w.slack.of("conversations.info"), [{ channel: CHANNEL }]);
  assert.equal(w.slack.of("conversations.history").length, 0);
});

test("rate-limited context never retries or delays the question", async () => {
  const calls: RequestInit[] = [];
  const slack = slackClient("test", {
    fetch: (async (_url: string, init: RequestInit) => {
      calls.push(init);
      return new Response(JSON.stringify({ ok: false, error: "ratelimited" }), {
        status: 429,
        headers: { "retry-after": "0" },
      });
    }) as unknown as typeof fetch,
  });
  const wrapped = withBlockFallback(journaled(slack, memoryJournal()));
  assert.equal(await readChannelBackground(wrapped, CHANNEL), "");
  assert.equal(calls.length, 1);
  assert.equal(String(calls[0]?.body), `channel=${CHANNEL}`);
  assert.ok(calls[0]?.signal);
});

test("code channel lookup does not retry rate-limited metadata through production wrappers", async () => {
  const calls: RequestInit[] = [];
  const slack = slackClient("test", {
    fetch: (async (_url: string, init: RequestInit) => {
      calls.push(init);
      return new Response(JSON.stringify({ ok: false, error: "ratelimited" }), {
        status: 429,
        headers: { "retry-after": "0" },
      });
    }) as unknown as typeof fetch,
  });
  const code = new CodeChannels(withBlockFallback(journaled(slack, memoryJournal())), {
    team: TEAM,
    botUser: BOT,
    subject: SUBJECT,
  });
  assert.deepEqual(await code.place(CHANNEL), { code: false });
  assert.equal(calls.length, 1);
  assert.ok(calls[0]?.signal);
});

test("group DMs accept only a mapped person explicitly addressing the app", async () => {
  const w = coworking();
  const group = { channel: "G0GROUP", channel_type: "mpim" };
  await w.app.handle(direct("hello", ROOT, group));
  await w.app.handle(direct(`<@${BOT}> ignored`, ASK, { ...group, user: "U0UNKNOWN" }));
  await w.app.idle();
  assert.equal(w.humagen.posts.length, 0);
  await w.app.handle(direct(`<@${BOT}> hello`, "1700000010.000100", group));
  await settle();
  assert.equal(w.humagen.posts[0]?.surface.channel, group.channel);
  assert.equal(w.humagen.posts[0]?.text, "hello");
  assert.equal(w.humagen.posts[0]?.surface.public_context, undefined);
  assert.equal(w.slack.of("conversations.history").length, 0);
  await finish(w);
});

test("a simple greeting needs no channel history", async () => {
  const w = coworking();
  w.slack.channels.set(CHANNEL, publicChannel);
  await w.app.handle(mention("howdy!", ASK));
  await settle();
  assert.equal(w.slack.of("conversations.history").length, 0);
  await finish(w);
});

test("a public catch-up uses earlier human messages and posts one reply without a run", async () => {
  const w = coworking();
  w.slack.channels.set(CHANNEL, publicChannel);
  w.slack.replies.set(CHANNEL, [
    THREAD[0]!,
    { ts: "1700000001.000100", user: "U0UNKNOWN", text: "unknown sender" },
    { ts: ASK, user: USER, text: "asking now" },
    { ts: ROOT, bot_id: "B1", user: USER, text: "bot noise" },
  ]);
  let context = "";
  w.humagen.postSession = async (body) => {
    context = body.surface.public_context ?? "";
    return {
      thread: { id: "", project: "", channel: "", visibility: "" },
      message: { id: "", text: "" },
      runs: [],
      refused: [],
      notified: [],
      rule: "",
      public_reply: "Staging needs a fix.",
    };
  };
  await w.app.handle(mention("Did we ship it?", ASK));
  await w.app.idle();
  assert.match(context, /deploy 42/);
  assert.doesNotMatch(context, /asking now|bot noise|unknown sender/);
  const posts = w.slack.calls.filter(
    (c) =>
      c.method === "chat.postMessage" && JSON.stringify(c.args).includes("Staging needs a fix."),
  );
  assert.equal(posts.length, 1);
  assert.equal(posts[0]?.args.thread_ts, ASK);
  context = "";
  await w.app.handle(said("What happened next?", "1700000020.000100", { thread_ts: ASK }));
  await w.app.idle();
  assert.match(context, /deploy 42/);
  assert.equal(w.slack.calls.filter((c) => c.method === "chat.startStream").length, 0);
});

test("a reaction answers in the original thread once and only the asker continues", async () => {
  const w = coworking();
  const prompts: string[] = [];
  w.slack.replies.set(CHANNEL, [{ ts: ROOT, user: USER, text: "Staging is down" }]);
  w.humagen.postSession = async (body) => {
    assert.equal(body.surface.ts, ROOT);
    prompts.push(body.text);
    return {
      thread: { id: "", project: "", channel: "", visibility: "" },
      message: { id: "", text: "" },
      runs: [],
      refused: [],
      notified: [],
      rule: "",
      public_reply: "Check the staging rollout.",
    };
  };
  const reaction = {
    type: "reaction_added",
    item: { type: "message", channel: CHANNEL, ts: ROOT },
    event_ts: ASK,
    reaction: "mag",
  };
  for (const change of [
    { user: "U999" },
    { reaction: "thumbsup" },
    { user_team: "TOTHER" },
    { item: { ...reaction.item, channel: "D123" } },
  ]) {
    await w.app.handle(mention("", ASK, { ...reaction, ...change }));
  }
  assert.equal(w.slack.of("reactions.get").length, 0);
  for (let i = 0; i < 2; i++) await w.app.handle(mention("", ASK, reaction));
  await w.app.idle();
  assert.equal(w.slack.of("reactions.get").length, 1);
  assert.equal(prompts.length, 1);
  assert.match(prompts[0] ?? "", /Investigate.*\n.*Staging is down/);
  await w.app.handle(said("unrelated", "1700000010.000100", { thread_ts: ROOT, user: OTHER_USER }));
  await w.app.handle(said("Which one?", "1700000011.000100", { thread_ts: ROOT }));
  await w.app.idle();
  assert.equal(prompts.length, 2);
  assert.match(prompts[1] ?? "", /Which one\?[\s\S]*Check the staging rollout/);
  assert.equal(w.slack.of("chat.startStream").length, 0);
});
