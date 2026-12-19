import assert from "node:assert/strict";
import { test } from "node:test";
import { followSession } from "./sessionStream.ts";

test("session messages and details share one resumable source and release it after the last listener", () => {
  const original = globalThis.EventSource;
  const sources: {
    url: string;
    listeners: Map<string, (event: { data: string }) => void>;
    closed: boolean;
  }[] = [];
  class Source {
    listeners = new Map<string, (event: { data: string }) => void>();
    closed = false;
    url: string;
    constructor(url: string) {
      this.url = url;
      sources.push(this);
    }
    addEventListener(type: string, callback: (event: { data: string }) => void) {
      this.listeners.set(type, callback);
    }
    close() {
      this.closed = true;
    }
  }
  globalThis.EventSource = Source as unknown as typeof EventSource;
  try {
    const snapshots: string[] = [];
    const runs: string[] = [];
    const resets: string[] = [];
    const closeDetails = followSession("s_stream", {
      session: (session) => snapshots.push(session.id),
    });
    const closeMessage = followSession("s_stream", {
      run: (event) => runs.push(event.run ?? ""),
      reset: (session) => resets.push(session.id),
    });
    assert.equal(sources.length, 1);
    assert.equal(sources[0]?.url, "/api/v1/sessions/s_stream/stream");
    sources[0]?.listeners.get("session")?.({ data: JSON.stringify({ id: "s_stream" }) });
    sources[0]?.listeners.get("run")?.({ data: JSON.stringify({ run: "run-one" }) });
    assert.deepEqual(snapshots, ["s_stream"]);
    assert.deepEqual(runs, ["run-one"]);
    sources[0]?.listeners.get("session-reset")?.({ data: JSON.stringify({ id: "s_stream" }) });
    assert.deepEqual(resets, ["s_stream"]);
    assert.deepEqual(
      snapshots,
      ["s_stream", "s_stream"],
      "reset refreshes ordinary snapshot consumers too",
    );
    closeDetails();
    assert.equal(sources[0]?.closed, false);
    closeMessage();
    assert.equal(sources[0]?.closed, true);
  } finally {
    globalThis.EventSource = original;
  }
});

test("a run's events the stream brought before its answer listened are handed to that answer first", () => {
  const original = globalThis.EventSource;
  const sources: { listeners: Map<string, (event: { data: string }) => void> }[] = [];
  class Source {
    listeners = new Map<string, (event: { data: string }) => void>();
    constructor() {
      sources.push(this);
    }
    addEventListener(type: string, callback: (event: { data: string }) => void) {
      this.listeners.set(type, callback);
    }
    close() {}
  }
  globalThis.EventSource = Source as unknown as typeof EventSource;
  const send = (type: string, data: unknown) =>
    sources.at(-1)?.listeners.get(type)?.({ data: JSON.stringify(data) });
  try {
    // The room follows the session; a person's Retry starts a run whose
    // first try fails before its answer is drawn.
    const closeRoom = followSession("s_backlog", { session: () => {} });
    send("run", { run: "r-2", type: "run.accepted.v1", seq: 1 });
    send("run", { run: "r-2", type: "run.failed.v1", seq: 2, data: { attempt: 1 } });
    send("run", { run: "r-other", type: "run.accepted.v1", seq: 1 });
    const got: string[] = [];
    const other: string[] = [];
    const closeAnswer = followSession("s_backlog", {
      backlog: "r-2",
      run: (event) => got.push(`${event.run}:${event.seq}`),
    });
    const closeOther = followSession("s_backlog", {
      run: (event) => other.push(`${event.run}:${event.seq}`),
    });
    assert.deepEqual(got, ["r-2:1", "r-2:2"], "its own run, in order");
    assert.deepEqual(other, [], "a listener that asks for no backlog hears only what comes next");
    send("run", { run: "r-2", type: "run.resumed.v1", seq: 3 });
    assert.deepEqual(got, ["r-2:1", "r-2:2", "r-2:3"], "what comes next follows, once");
    // A reset replaces what came before it with the session as it stands.
    send("session-reset", { id: "s_backlog" });
    const late: string[] = [];
    const closeLate = followSession("s_backlog", {
      backlog: "r-2",
      run: (event) => late.push(`${event.run}:${event.seq}`),
    });
    assert.deepEqual(late, []);
    closeLate();
    closeOther();
    closeAnswer();
    closeRoom();
  } finally {
    globalThis.EventSource = original;
  }
});

test("a run that brought more events than are kept is handed none, rather than a part", () => {
  const original = globalThis.EventSource;
  let listen: ((event: { data: string }) => void) | undefined;
  class Source {
    addEventListener(type: string, callback: (event: { data: string }) => void) {
      if (type === "run") listen = callback;
    }
    close() {}
  }
  globalThis.EventSource = Source as unknown as typeof EventSource;
  try {
    const closeRoom = followSession("s_long", { session: () => {} });
    for (let seq = 1; seq <= 4001; seq++)
      listen?.({ data: JSON.stringify({ run: "r-long", type: "run.delta.text.v1", seq }) });
    let handed = 0;
    const closeAnswer = followSession("s_long", { backlog: "r-long", run: () => handed++ });
    assert.equal(handed, 0);
    closeAnswer();
    closeRoom();
  } finally {
    globalThis.EventSource = original;
  }
});

test("a run's backlog is let go once the session lists it ended, and runs share one bound", () => {
  const original = globalThis.EventSource;
  const listeners = new Map<string, (event: { data: string }) => void>();
  class Source {
    addEventListener(type: string, callback: (event: { data: string }) => void) {
      listeners.set(type, callback);
    }
    close() {}
  }
  globalThis.EventSource = Source as unknown as typeof EventSource;
  const send = (type: string, data: unknown) =>
    listeners.get(type)?.({ data: JSON.stringify(data) });
  const handed = (run: string) => {
    let n = 0;
    followSession("s_bound", { backlog: run, run: () => n++ })();
    return n;
  };
  try {
    const closeRoom = followSession("s_bound", { session: () => {} });
    send("run", { run: "r-done", type: "run.accepted.v1", seq: 1 });
    send("run", { run: "r-going", type: "run.accepted.v1", seq: 1 });
    // The session lists one run ended: its answer reads its journal, so what
    // the stream brought of it is let go, and nothing it brings later is kept.
    send("session", {
      id: "s_bound",
      messages: [
        { run: { id: "r-done", status: "completed" } },
        { run: { id: "r-going", status: "running" } },
      ],
    });
    send("run", { run: "r-done", type: "run.completed.v1", seq: 2 });
    assert.equal(handed("r-done"), 0);
    assert.equal(handed("r-going"), 1);
    // Runs still going share one bound: past it, the oldest are let go whole,
    // and the newest is kept whole.
    for (const run of ["r-a", "r-b", "r-c", "r-d"])
      for (let seq = 1; seq <= 3000; seq++) send("run", { run, type: "run.delta.text.v1", seq });
    assert.equal(handed("r-going"), 0);
    assert.equal(handed("r-a"), 0);
    assert.equal(handed("r-b"), 3000);
    assert.equal(handed("r-d"), 3000);
    closeRoom();
  } finally {
    globalThis.EventSource = original;
  }
});
