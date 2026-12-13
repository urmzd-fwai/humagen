import assert from "node:assert/strict";
import { mkdtempSync, readFileSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";
import { App } from "./app.tsx";
import {
  BOT,
  CHANNEL,
  DM,
  direct,
  FakeHumagen,
  FakeSlack,
  PEOPLE,
  SUBJECT,
  settle,
  TEAM,
} from "./harness.ts";
import { words } from "./host.ts";
import {
  defaultJournalPath,
  fileJournal,
  journaled,
  memoryJournal,
  recoverStreams,
  sessionKey,
} from "./journal.ts";

const TS = "1700000000.000100";

const path = () => join(mkdtempSync(join(tmpdir(), "journal-")), "streams.json");

function appOver(slack: FakeSlack, journalPath: string, humagen = new FakeHumagen()) {
  const journal = fileJournal(journalPath);
  // The client maps the person who asks: nobody else starts anything.
  humagen.clients.set("app", {
    id: "app",
    surface: "slack",
    enabled: true,
    agents: ["*"],
    identity: { team: TEAM },
    slack: { machine: SUBJECT, people: PEOPLE },
  });
  const app = new App(journaled(slack, journal), humagen, {
    team: TEAM,
    botUser: BOT,
    subject: SUBJECT,
    tenant: "acme",
    clientId: "app",
    defaultAgent: "lead",
    flushMs: 0,
    pollMs: 20,
  });
  return { app, humagen, journal };
}

test("journal: a stream is recorded while it is open and forgotten once it is stopped", async () => {
  const slack = new FakeSlack();
  const file = path();
  const { app, humagen, journal } = appOver(slack, file);
  await app.handle(direct("ping", TS));
  await settle();
  // No stream opens before there is something to show, but the working session is kept.
  assert.deepEqual(
    journal.list().map((s) => [s.ts, s.session]),
    [[sessionKey(TS), true]],
  );
  humagen.emit(humagen.last.id, "run.accepted.v1");
  humagen.emit(humagen.last.id, "run.delta.text.v1", { text: "po" });
  await settle();
  const open = journal.list().find((s) => !s.session);
  assert.equal(open?.channel, DM);
  assert.equal(open?.threadTs, TS);
  assert.ok(open?.ts, "the streamed message is named");
  assert.equal(JSON.parse(readFileSync(file, "utf8")).streams.length, 2, "both are on disk");

  humagen.emit(humagen.last.id, "run.completed.v1", { text: "pong" });
  await settle();
  await app.idle();
  assert.equal(journal.list().length, 0);
  assert.deepEqual(JSON.parse(readFileSync(file, "utf8")).streams, []);
});

test("journal: the next start closes what a crashed process left open, with a note, and settles the session", async () => {
  const file = path();
  await journaled(new FakeSlack(), fileJournal(file)).call("chat.startStream", {
    channel: CHANNEL,
    thread_ts: TS,
  });
  // The process dies here: nothing stops the stream.

  const after = new FakeSlack();
  const journal = fileJournal(file);
  assert.equal(journal.list().length, 1, "the new process reads what the old one left");
  const left = journal.list()[0];
  assert.equal(await recoverStreams(after, journal), 1);
  // The close settles the session: session_status says so, and no second call is needed.
  assert.deepEqual(after.of("chat.stopStream"), [
    {
      channel: CHANNEL,
      ts: left?.ts,
      chunks: [{ type: "markdown_text", text: words.interrupted }],
      session_status: "active",
    },
  ]);
  assert.deepEqual(after.of("agents.sessions.setStatus"), []);
  assert.equal(fileJournal(file).list().length, 0, "it is closed once");
  await recoverStreams(after, fileJournal(file));
  assert.equal(after.of("chat.stopStream").length, 1);
});

test("journal: a workspace that refuses the note gets a bare stop and the note in the thread", async () => {
  const slack = new FakeSlack();
  slack.failing["chat.stopStream"] = (args) => (args.chunks ? "invalid_chunks" : undefined);
  const journal = memoryJournal();
  journal.open({ channel: CHANNEL, ts: "1.1", threadTs: TS, at: "then" });
  assert.equal(await recoverStreams(slack, journal), 1);
  assert.equal(slack.of("chat.stopStream").length, 2);
  assert.equal(slack.of("chat.stopStream")[1]?.chunks, undefined);
  assert.deepEqual(slack.of("chat.postMessage")[0], {
    channel: CHANNEL,
    thread_ts: TS,
    text: words.interrupted,
  });
  assert.equal(journal.list().length, 0);
});

test("journal: a stream Slack no longer has is let go; one the network kept from closing is kept", async () => {
  const gone = new FakeSlack();
  gone.failing["chat.stopStream"] = "message_not_found";
  const j1 = memoryJournal();
  j1.open({ channel: CHANNEL, ts: "1.1", at: "then" });
  assert.equal(await recoverStreams(gone, j1), 0);
  assert.equal(j1.list().length, 0);

  const offline = new FakeSlack();
  offline.call = async () => {
    throw new TypeError("fetch failed");
  };
  const j2 = memoryJournal();
  j2.open({ channel: CHANNEL, ts: "1.2", at: "then" });
  const logs: string[] = [];
  assert.equal(await recoverStreams(offline, j2, (l) => logs.push(l)), 0);
  assert.equal(j2.list().length, 1, "it is tried again at the next start");
  assert.match(logs.join("\n"), /could not be closed yet/);
});

test("journal: a stop that fails for a reason other than a gone stream keeps the record", async () => {
  const slack = new FakeSlack();
  const journal = memoryJournal();
  const s = journaled(slack, journal);
  await s.call("chat.startStream", { channel: CHANNEL, thread_ts: TS });
  slack.failing["chat.stopStream"] = "ratelimited";
  await assert.rejects(s.call("chat.stopStream", { channel: CHANNEL, ts: journal.list()[0]?.ts }));
  assert.equal(journal.list().length, 1);
  slack.failing["chat.stopStream"] = "message_not_in_streaming_state";
  await assert.rejects(s.call("chat.stopStream", { channel: CHANNEL, ts: journal.list()[0]?.ts }));
  assert.equal(journal.list().length, 0);
});

test("journal: a malformed file is reported and read as empty; the default path is per team", () => {
  const file = path();
  writeFileSync(file, "{ not json");
  const logs: string[] = [];
  assert.equal(fileJournal(file, (l) => logs.push(l)).list().length, 0);
  assert.match(logs[0] ?? "", /could not be read/);
  assert.equal(
    defaultJournalPath(TEAM, { XDG_STATE_HOME: "/state" }),
    `/state/humagen-slack/streams-${TEAM}.json`,
  );
});

test("journal: a session left working with no stream open is settled at the next start", async () => {
  const file = path();
  // A turn showed it was working and had nothing to show yet when the process died.
  await journaled(new FakeSlack(), fileJournal(file)).call("agents.sessions.setStatus", {
    channel_id: CHANNEL,
    thread_ts: TS,
    status: "processing",
  });
  const after = new FakeSlack();
  assert.equal(await recoverStreams(after, fileJournal(file)), 0, "no stream to close");
  assert.deepEqual(after.of("agents.sessions.setStatus"), [
    { channel_id: CHANNEL, thread_ts: TS, status: "active" },
  ]);
  assert.equal(fileJournal(file).list().length, 0);
});

test("journal: a session that moved on is forgotten, by its status or by its stream's close", async () => {
  const journal = memoryJournal();
  const slack = journaled(new FakeSlack(), journal);
  const at = { channel_id: CHANNEL, thread_ts: TS };
  await slack.call("agents.sessions.setStatus", { ...at, status: "processing" });
  await slack.call("agents.sessions.setStatus", { ...at, status: "suspended" });
  assert.deepEqual(journal.list(), []);
  await slack.call("agents.sessions.setStatus", { ...at, status: "processing" });
  const first = await slack.call<{ ts: string }>("chat.startStream", {
    channel: CHANNEL,
    thread_ts: TS,
  });
  // A page break keeps the session working.
  await slack.call("chat.stopStream", {
    channel: CHANNEL,
    ts: first.ts,
    session_status: "processing",
  });
  assert.deepEqual(
    journal.list().map((s) => s.ts),
    [sessionKey(TS)],
  );
  const next = await slack.call<{ ts: string }>("chat.startStream", {
    channel: CHANNEL,
    thread_ts: TS,
  });
  await slack.call("chat.stopStream", { channel: CHANNEL, ts: next.ts, session_status: "active" });
  assert.deepEqual(journal.list(), []);
});

test("journal: a stream Slack already closed is let go, and its session is left as it is", async () => {
  const slack = new FakeSlack();
  slack.failing["chat.stopStream"] = "message_not_in_streaming_state";
  const journal = memoryJournal();
  journal.open({ channel: CHANNEL, ts: "1.1", threadTs: TS, at: "then" });
  assert.equal(await recoverStreams(slack, journal), 0);
  // Slack closed it (Stop, or its time ran out) and the session was set after: a later
  // question's suspended must not be overwritten.
  assert.deepEqual(slack.of("agents.sessions.setStatus"), []);
  assert.equal(journal.list().length, 0);
});
