import assert from "node:assert/strict";
import { test } from "node:test";
import { swap, swapped } from "./transition.ts";
import { collector, type Measured } from "./vitals.ts";

const entry = (entryType: string, more: Partial<Measured> = {}): Measured => ({
  entryType,
  startTime: 0,
  duration: 0,
  ...more,
});

test("a page that measured nothing reports nothing", () => {
  assert.equal(collector("sessions").take(), null);
});

test("a load is reported once, for the page the tab opened on", () => {
  const held = collector("sessions");
  held.entry(entry("navigation", { responseStart: 41.26 }));
  held.entry(entry("largest-contentful-paint", { startTime: 300 }));
  // A later paint replaces an earlier one: the largest is the last told of.
  held.entry(entry("largest-contentful-paint", { startTime: 812.04 }));
  held.entry(entry("layout-shift", { value: 0.02 }));
  held.entry(entry("layout-shift", { value: 0.5, hadRecentInput: true }));
  assert.deepEqual(held.take(), { page: "sessions", ttfb_ms: 41.3, lcp_ms: 812, cls: 0.02 });
  assert.equal(held.take(), null, "nothing is reported twice");
});

test("a press is as slow as its slowest event, and only the slowest presses are told", () => {
  const held = collector("message");
  held.entry(entry("event", { interactionId: 7, duration: 48 }));
  held.entry(entry("event", { interactionId: 7, duration: 120 }));
  held.entry(entry("event", { interactionId: 8, duration: 64 }));
  // An event that is no press (a pointer moving) has no interaction.
  held.entry(entry("event", { interactionId: 0, duration: 900 }));
  held.interactions(9);
  assert.deepEqual(held.take(), {
    page: "message",
    interactions: 9,
    slow_interactions_ms: [120, 64],
  });
  for (let id = 1; id <= 80; id++)
    held.entry(entry("event", { interactionId: id, duration: 40 + id }));
  const report = held.take();
  assert.equal(report?.slow_interactions_ms?.length, 50);
  assert.equal(report?.slow_interactions_ms?.[0], 120);
  // A browser that does not count presses still has the slow ones.
  assert.equal(report?.interactions, 80);
});

test("an API read counts to its first byte, with the server's part apart", () => {
  const held = collector("home");
  const read = (name: string, more: Partial<Measured>) =>
    held.entry(entry("resource", { name, ...more }));
  read("https://console.test/api/v1/sessions?limit=30", {
    startTime: 100,
    responseStart: 400,
    serverTiming: [{ name: "app", duration: 60 }],
  });
  // A stream stays open for minutes: its opening is what counts.
  read("https://console.test/api/v1/events", {
    startTime: 0,
    responseStart: 250,
    duration: 600_000,
  });
  // Not the API, the report itself, and a read that never answered.
  read("https://console.test/assets/ui.js", { startTime: 0, responseStart: 30 });
  read("https://console.test/api/v1/vitals", { startTime: 0, responseStart: 30 });
  read("https://console.test/api/v1/me", { startTime: 0, responseStart: 0 });
  held.entry(entry("longtask", { duration: 80 }));
  held.entry(entry("longtask", { duration: 55.5 }));
  assert.deepEqual(held.take(), {
    page: "home",
    long_tasks: 2,
    long_task_ms: 135.5,
    api_requests: 2,
    api_ms: 550,
    api_server_ms: 60,
  });
});

test("a change of screen is told with the page arrived at", () => {
  const held = collector("sessions");
  held.entry(entry("longtask", { duration: 70 }));
  // The page left reports what it measured; the next one starts with how long it took to show.
  assert.deepEqual(held.take(), { page: "sessions", long_tasks: 1, long_task_ms: 70 });
  held.arrived("message", 342.18);
  assert.deepEqual(held.take(), { page: "message", screen_change_ms: 342.2 });
});

test("swap tells how long a change of screen took to show", () => {
  const took: number[] = [];
  let left = 0;
  swapped.leave = () => left++;
  swapped.report = (ms) => {
    assert.equal(left, 1, "the page left is told of before the next one shows");
    took.push(ms);
  };
  const was = globalThis.document;
  globalThis.document = { visibilityState: "visible" } as Document;
  try {
    let applied = false;
    // Without view transitions the next screen is drawn at once.
    swap(() => (applied = true));
    assert.equal(applied, true);
    assert.equal(took.length, 1);
    assert.ok((took[0] ?? -1) >= 0 && (took[0] ?? 1e9) < 1000);
  } finally {
    swapped.leave = swapped.report = undefined;
    globalThis.document = was;
  }
});
