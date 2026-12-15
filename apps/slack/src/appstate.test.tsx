import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { test } from "node:test";
import { App } from "./app.tsx";
import {
  followed,
  goingOn,
  keptOnServer,
  memoryFollows,
  openRecovery,
  type Recovery,
  readStream,
} from "./appstate.ts";
import {
  BOT,
  CHANNEL,
  DM,
  direct,
  FakeAppState,
  FakeHumagen,
  FakeSlack,
  PEOPLE,
  SUBJECT,
  settle,
  TEAM,
} from "./harness.ts";
import { words } from "./host.ts";
import { journaled, memoryJournal, recoverStreams, sessionKey } from "./journal.ts";
import { memoryPlanStore, PlanCanvas } from "./plancanvas.ts";

const TS = "1700000000.000100";

/** Nothing kept on this machine: a test that reaches for it fails. */
const noLocal = () => {
  throw new Error("the recovery state went to this machine, not the server");
};

/** One process of the app: its own Slack client and its own humagen client, on a server's app state. */
async function processOn(store: FakeAppState) {
  const slack = new FakeSlack();
  const humagen = new FakeHumagen();
  humagen.appStore = store;
  humagen.clients.set("app", {
    id: "app",
    surface: "slack",
    enabled: true,
    agents: ["*"],
    identity: { team: TEAM },
    slack: { machine: SUBJECT, people: PEOPLE },
  });
  const recovery = await openRecovery(humagen.appState, TEAM, noLocal);
  return { slack, humagen, recovery };
}

function appOf(p: { slack: FakeSlack; humagen: FakeHumagen; recovery: Recovery }) {
  return new App(journaled(p.slack, p.recovery.journal), p.humagen, {
    team: TEAM,
    botUser: BOT,
    subject: SUBJECT,
    tenant: "acme",
    clientId: "app",
    defaultAgent: "lead",
    flushMs: 0,
    pollMs: 10,
    slowPollMs: 20,
    plans: p.recovery.plans,
    follows: p.recovery.follows,
  });
}

/** Wait until a condition holds, or fail. */
async function until(what: string, holds: () => boolean, ms = 3_000) {
  const deadline = Date.now() + ms;
  while (!holds()) {
    if (Date.now() > deadline) assert.fail(`never: ${what}`);
    await new Promise((r) => setTimeout(r, 5));
  }
}

const kinds = (store: FakeAppState) => [...store.records.keys()].map((k) => k.split("/")[1]).sort();

test("app state: a lease move loses neither the open stream, the run it answers nor the plan canvas", async () => {
  const server = new FakeAppState();

  // Process A, on the server that held the lease, starts a turn that streams.
  const a = await processOn(server);
  assert.equal(a.recovery.where, "server");
  const appA = appOf(a);
  await appA.handle(direct("ping", TS));
  await settle();
  const run = a.humagen.last.id;
  a.humagen.emit(run, "run.accepted.v1");
  a.humagen.emit(run, "run.delta.text.v1", { text: "po" });
  await settle();
  a.recovery.plans.set(CHANNEL, { canvas: "F0PLAN", seen: ["c1"] });
  await a.recovery.settled();
  // The stream, its working session, the run and the plan canvas are on the server.
  assert.deepEqual(kinds(server), ["plans", "runs", "streams", "streams"]);
  // A's server stops here, mid-answer: nothing more of A reaches Slack or the server.

  // Process B, on the server the lease moved to, shares nothing with A but the server.
  const b = await processOn(server);
  for (const [id, r] of a.humagen.runs) b.humagen.runs.set(id, { ...r });
  const found = await followed((id) => b.humagen.getRun(id), b.recovery.follows);
  assert.deepEqual(
    found.map((f) => [f.follow.run, f.follow.channel, f.follow.threadTs]),
    [[run, DM, TS]],
  );
  // The stream A left open is closed saying the agent goes on, and the session stays working.
  assert.equal(await recoverStreams(b.slack, b.recovery.journal, () => {}, goingOn(found)), 1);
  const stopped = b.slack.of("chat.stopStream");
  assert.equal(stopped.length, 1);
  assert.equal(stopped[0]?.channel, DM);
  assert.deepEqual(stopped[0]?.chunks, [{ type: "markdown_text", text: words.resumed }]);
  assert.equal(stopped[0]?.session_status, "processing");
  assert.deepEqual(b.slack.of("agents.sessions.setStatus"), []);
  assert.deepEqual(
    b.recovery.journal.list().map((s) => s.ts),
    [sessionKey(TS)],
    "the working session is kept for the process that follows the run on",
  );

  // B keeps the plan canvas A made: a new plan is written into it, not into a second one.
  const canvas = new PlanCanvas(b.slack, b.recovery.plans, { botUser: BOT });
  assert.equal(await canvas.publish(CHANNEL, "# Plan\n"), "updated");
  assert.equal(b.slack.of("canvases.create").length, 0);
  assert.equal(b.slack.of("agents.conversations.setCanvasContent")[0]?.canvas_id, "F0PLAN");

  // B follows the run on, and posts its end in its thread when it comes.
  const appB = appOf(b);
  await appB.resume(found);
  b.humagen.emit(run, "run.delta.text.v1", { text: "po" });
  b.humagen.emit(run, "run.completed.v1", { text: "pong" });
  await until("B posts the run's end", () => b.slack.of("chat.postMessage").length > 0);
  const end = b.slack.of("chat.postMessage")[0];
  assert.equal(end?.channel, DM);
  assert.equal(end?.thread_ts, TS);
  assert.match(JSON.stringify(end), /pong/);
  await until("B settles the session", () => b.slack.sessionOf(DM, TS) === "active");
  await appB.idle();
  await b.recovery.settled();
  // Nothing is left to recover: the run and the session are gone from the server, the plan stays.
  assert.deepEqual(kinds(server), ["plans"]);

  // A third start finds nothing to close and nothing to follow.
  const c = await processOn(server);
  assert.equal(await recoverStreams(c.slack, c.recovery.journal), 0);
  assert.deepEqual(await followed((id) => c.humagen.getRun(id), c.recovery.follows), []);

  appB.close();
  // A's turn is let finish, so the test ends; its writes no longer matter.
  a.humagen.emit(run, "run.completed.v1", { text: "pong" });
  appA.close();
  await appA.idle();
});

test("app state: a run that ended while no process followed it has its end posted once at the next start", async () => {
  const server = new FakeAppState();
  const a = await processOn(server);
  const appA = appOf(a);
  await appA.handle(direct("ping", TS));
  await settle();
  const run = a.humagen.last.id;
  await a.recovery.settled();
  assert.deepEqual(kinds(server), ["runs", "streams"]);

  // The run finishes after A's server stopped and before B starts.
  const b = await processOn(server);
  for (const [id, r] of a.humagen.runs)
    b.humagen.runs.set(id, { ...r, status: "completed", answer: "pong" });
  const found = await followed((id) => b.humagen.getRun(id), b.recovery.follows);
  // Its working session is settled with the others: nothing goes on there.
  await recoverStreams(b.slack, b.recovery.journal, () => {}, goingOn(found));
  const appB = appOf(b);
  await appB.resume(found);
  await appB.idle();
  assert.equal(b.slack.of("chat.postMessage").length, 1);
  assert.match(JSON.stringify(b.slack.of("chat.postMessage")[0]), /pong/);
  assert.equal(b.slack.sessionOf(DM, TS), "active");
  await b.recovery.settled();
  assert.deepEqual(kinds(server), []);

  appB.close();
  a.humagen.emit(run, "run.completed.v1", { text: "pong" });
  appA.close();
  await appA.idle();
});

test("app state: a run humagen no longer has is let go", async () => {
  const follows = memoryFollows();
  follows.add({ run: "r-gone", channel: DM, threadTs: TS, at: "then" });
  const humagen = new FakeHumagen();
  const found = await followed((id) => humagen.getRun(id), follows);
  assert.deepEqual(found, [{ follow: follows.list()[0], run: null }]);
  const app = new App(new FakeSlack(), humagen, {
    team: TEAM,
    botUser: BOT,
    subject: SUBJECT,
    tenant: "acme",
    follows,
  });
  await app.resume(found);
  assert.deepEqual(follows.list(), []);
});

test("app state: a server older than the routes leaves the state on this machine", async () => {
  const server = new FakeAppState();
  server.missing = true;
  const humagen = new FakeHumagen();
  humagen.appStore = server;
  const journal = memoryJournal();
  const lines: string[] = [];
  const recovery = await openRecovery(
    humagen.appState,
    TEAM,
    () => ({ journal, plans: memoryPlanStore() }),
    (line) => lines.push(line),
  );
  assert.equal(recovery.where, "this machine");
  assert.equal(recovery.journal, journal);
  assert.match(lines.join("\n"), /keeps no streams for this app \(404\)/);
});

test("app state: a write the server refuses is logged and costs nothing, and a key changed twice is written as it stands", async () => {
  const server = new FakeAppState();
  const lines: string[] = [];
  const kept = await keptOnServer(server.api(), TEAM, "streams", readStream, (l) => lines.push(l));
  const s = { channel: CHANNEL, ts: "1.1", at: "now" };
  kept.set("C/1.1", s);
  kept.delete("C/1.1");
  kept.set("C/1.2", { ...s, ts: "1.2" });
  await kept.settled();
  // The first write went before the others were made; the delete followed it, in order.
  assert.deepEqual(server.writes, [
    `PUT ${TEAM}/streams/h-${hash("C/1.1")}`,
    `DELETE ${TEAM}/streams/h-${hash("C/1.1")}`,
    `PUT ${TEAM}/streams/h-${hash("C/1.2")}`,
  ]);
  assert.equal(server.records.size, 1);

  server.failWrites = true;
  kept.set("C/1.3", { ...s, ts: "1.3" });
  assert.equal(kept.get("C/1.3")?.ts, "1.3", "the process still holds what it could not keep");
  await kept.settled();
  assert.match(lines.join("\n"), /could not be kept on the server/);
});

function hash(key: string): string {
  return createHash("sha256").update(key).digest("hex").slice(0, 40);
}

test("app state: a thread is working while a run followed there goes on, and a code channel while any run in it does", () => {
  const at = (run: string, channel: string, threadTs: string, status: string | null) => ({
    follow: { run, channel, threadTs, at: "then" },
    run: status ? { status } : null,
  });
  const working = goingOn([
    at("r1", CHANNEL, "1.1", "running"),
    at("r2", CHANNEL, "2.2", "completed"),
    at("r3", DM, "3.3", null),
  ]);
  assert.equal(working(CHANNEL, "1.1"), true);
  assert.equal(working(CHANNEL, "2.2"), false, "an ended run leaves its thread");
  assert.equal(working(DM, "3.3"), false, "a run humagen no longer has leaves its thread");
  assert.equal(working(CHANNEL, undefined), true, "a code channel's session is the whole channel");
  assert.equal(working(DM, undefined), false);
});
