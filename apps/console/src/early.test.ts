import assert from "node:assert/strict";
import { test } from "node:test";
import {
  forgetEarly,
  journalPath,
  lastEnded,
  readAhead,
  sessionAt,
  sessionPath,
  takeEarly,
  tracePath,
} from "./early.ts";

test("a session's plain address is read ahead; one at a message, a run or another page is not", () => {
  assert.equal(sessionAt("/messages/s_abc123"), "s_abc123");
  assert.equal(sessionAt("/sessions/s_abc123/"), "s_abc123");
  assert.equal(sessionAt("/messages/s_abc123", "?message=m-2"), null);
  assert.equal(sessionAt("/messages/r0123456789abcdef0123456789abcdef"), null);
  assert.equal(sessionAt("/messages/s_abc123/files"), null);
  assert.equal(sessionAt("/messages/%E0%A4%A"), null);
  assert.equal(sessionAt("/projects"), null);
});

test("reading ahead uses the addresses the console reads at", () => {
  assert.equal(sessionPath("s_a"), "/api/v1/sessions/s_a");
  assert.equal(journalPath("r1"), "/api/v1/runs/r1/events");
  assert.equal(tracePath({ id: "r1", thread: "s_a" }), "/api/v1/messages/s_a%3Ar1/trace");
  assert.equal(tracePath({ id: "r1" }), "/api/v1/messages/r1/trace");
});

test("the last finished answers are read ahead, newest last, and a working one is not", () => {
  const run = (id: string, status: string) => ({ run: { id, status, thread: "s_a" } });
  assert.deepEqual(
    lastEnded([
      run("r1", "completed"),
      { run: undefined },
      run("r2", "failed"),
      run("r3", "stopped"),
      run("r4", "completed"),
      run("r5", "running"),
    ]).map((r) => r.id),
    ["r2", "r3", "r4"],
  );
});

test("a read started ahead is taken once, then the network is read again; leaving forgets the rest", async () => {
  const real = globalThis.fetch;
  const asked: string[] = [];
  globalThis.fetch = (async (input: RequestInfo | URL) => {
    const path = String(input);
    asked.push(path);
    if (path === "/api/v1/sessions/s_a")
      return new Response(
        JSON.stringify({ messages: [{ run: { id: "r1", status: "completed", thread: "s_a" } }] }),
      );
    return new Response("{}");
  }) as typeof fetch;
  try {
    readAhead({ pathname: "/messages/s_a", search: "" });
    const session = takeEarly("/api/v1/sessions/s_a");
    assert.ok(session);
    assert.equal((await (await session).json()).messages.length, 1);
    assert.equal(takeEarly("/api/v1/sessions/s_a"), undefined);
    // The session named its last answer, whose journal and trace were started.
    await new Promise((done) => setTimeout(done, 0));
    assert.deepEqual(asked, [
      "/api/v1/me",
      "/api/v1/sessions/s_a",
      "/api/v1/runs/r1/events",
      "/api/v1/messages/s_a%3Ar1/trace",
    ]);
    assert.ok(takeEarly("/api/v1/runs/r1/events"));
    forgetEarly();
    assert.equal(takeEarly("/api/v1/me"), undefined);
    assert.equal(takeEarly("/api/v1/messages/s_a%3Ar1/trace"), undefined);
  } finally {
    globalThis.fetch = real;
  }
});
