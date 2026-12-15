import assert from "node:assert/strict";
import { test } from "node:test";
import type { Run, RunEvent } from "./adapter.ts";
import {
  applyNamed,
  countedProjects,
  HELD,
  MAX_BY_ID,
  mergeRuns,
  mergeThreads,
  Pending,
  threadsOf,
} from "./runNews.ts";

const run = (id: string, over: Partial<Run> = {}): Run =>
  ({
    id,
    thread: `s_${id}`,
    project: "",
    status: "running",
    created_at: "2026-10-01T09:00:00Z",
    updated_at: "2026-10-01T09:00:00Z",
    ...over,
  }) as Run;

const event = (run: string, type: string, time: string, seq = 1): RunEvent =>
  ({ id: `${run}:${type}`, type, run, time, seq, source: "", channel: "", hops: 0 }) as RunEvent;

test("an event the runs held already show is old news, and any other names its run", () => {
  const pending = new Pending();
  const held = [run("r1", { updated_at: "2026-10-01T09:00:05Z" })];
  assert.equal(pending.run(event("r1", "run.started.v1", "2026-10-01T09:00:05Z"), held), false);
  assert.equal(pending.waiting, false);
  assert.equal(pending.run(event("r1", "run.completed.v1", "2026-10-01T09:00:09Z"), held), true);
  assert.equal(pending.run(event("r2", "run.accepted.v1", "2026-10-01T09:00:01Z"), held), true);
  const work = pending.take();
  assert.deepEqual(work.runs, ["r1", "r2"]);
  assert.equal(work.whole, false);
  // A run that started or ended changes its project's counts.
  assert.deepEqual([...work.counted].sort(), ["r1", "r2"]);
  assert.equal(pending.waiting, false, "taking the work leaves nothing waiting");
});

test("a run that only parked or resumed does not change its project's counts", () => {
  const pending = new Pending();
  pending.run(event("r1", "run.parked.v1", "2026-10-01T09:00:01Z"), null);
  pending.run(event("r2", "run.resumed.v1", "2026-10-01T09:00:01Z"), null);
  const work = pending.take();
  assert.deepEqual(work.runs, ["r1", "r2"]);
  assert.equal(work.counted.size, 0);
});

test("a run whose latest event a read made meanwhile returned is not read again", () => {
  const pending = new Pending();
  pending.run(event("r1", "run.started.v1", "2026-10-01T09:00:02Z", 2), null);
  pending.run(event("r1", "run.accepted.v1", "2026-10-01T09:00:01Z", 1), null);
  pending.run(event("r2", "run.started.v1", "2026-10-01T09:00:09Z", 2), null);
  // The read returned r1 as its started event left it, and r2 from before.
  pending.prune([
    run("r1", { updated_at: "2026-10-01T09:00:02Z" }),
    run("r2", { updated_at: "2026-10-01T09:00:03Z" }),
  ]);
  assert.deepEqual(pending.take().runs, ["r2"]);
});

test("more runs than one read names, or a notice that names none, reads the lists whole", () => {
  const pending = new Pending();
  for (let i = 0; i <= MAX_BY_ID; i++)
    pending.run(event(`r${i}`, "run.started.v1", "2026-10-01T09:00:01Z"), null);
  assert.equal(pending.take().whole, true);
  pending.thread("s_1");
  assert.equal(pending.take().whole, false);
  pending.all();
  assert.equal(pending.waiting, true);
  assert.equal(pending.take().whole, true);
});

test("a record read again takes the place of the one held, and one not sent leaves the list", () => {
  const held = [
    { id: "a", v: 1 },
    { id: "b", v: 1 },
    { id: "c", v: 1 },
  ];
  const out = applyNamed(
    held,
    ["b", "c", "d"],
    [
      { id: "b", v: 2 },
      { id: "d", v: 2 },
      // Sent but not asked for: not taken.
      { id: "e", v: 2 },
    ],
  );
  assert.deepEqual(out, [
    { id: "d", v: 2 },
    { id: "a", v: 1 },
    { id: "b", v: 2 },
  ]);
});

test("the runs held stay newest first, and no more than the list holds", () => {
  const held = Array.from({ length: HELD }, (_, i) =>
    run(`r${i}`, { created_at: `2026-10-01T08:${String(59 - (i % 60)).padStart(2, "0")}:00Z` }),
  );
  const fresh = run("new", { created_at: "2026-10-01T10:00:00Z" });
  const out = mergeRuns(held, ["new", "r0"], [fresh, run("r0", { status: "completed" })]);
  assert.equal(out.length, HELD);
  assert.equal(out[0]?.id, "new");
  assert.equal(out.find((r) => r.id === "r0")?.status, "completed");
});

test("the conversations held stay latest active first", () => {
  const held = [
    { id: "a", updated_at: "2026-10-01T09:00:03Z" },
    { id: "b", updated_at: "2026-10-01T09:00:02Z" },
  ];
  const out = mergeThreads(held, ["b"], [{ id: "b", updated_at: "2026-10-01T09:00:09Z" }]);
  assert.deepEqual(
    out.map((t) => t.id),
    ["b", "a"],
  );
});

test("the conversations of the runs read again are read again, each once", () => {
  assert.deepEqual(
    threadsOf([run("r1"), run("r2", { thread: "s_r1" }), run("r3", { thread: "" })], ["s_x"]),
    ["s_x", "s_r1"],
  );
});

test("only the projects of runs that started or ended are read again", () => {
  const runs = [
    run("r1", { project: "Field" }),
    run("r2", { project: "Field" }),
    run("r3", { project: undefined }),
    run("r4", { project: "Vault" }),
  ];
  assert.deepEqual(countedProjects(runs, new Set(["r1", "r2", "r3"])), ["Field", ""]);
});
