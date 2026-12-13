import { parse } from "./route.ts";
import { swapped } from "./transition.ts";

/*
 * What the browser measured, told to the server (docs/reference/metrics.md).
 *
 * One report covers one page a tab showed: how it loaded, how long the
 * change of screen that led to it held the screen before, how long presses
 * and keys took to their next frame, the tasks that held the main thread,
 * and what its API reads cost with the server's part apart from the
 * network's. A report leaves when a change of screen begins, when the tab is
 * hidden, and once a minute while a page stays on view. It is sent as a
 * beacon, outside the reads a change of screen waits on.
 */

/** One page's measurements, as `POST /api/v1/vitals` takes them. Times are milliseconds. */
export type Vitals = {
  page: string;
  ttfb_ms?: number;
  lcp_ms?: number;
  cls?: number;
  screen_change_ms?: number;
  interactions?: number;
  slow_interactions_ms?: number[];
  long_tasks?: number;
  long_task_ms?: number;
  api_requests?: number;
  api_ms?: number;
  api_server_ms?: number;
};

/** The parts of a performance entry this reads. */
export type Measured = {
  entryType: string;
  name?: string;
  startTime: number;
  duration: number;
  value?: number;
  hadRecentInput?: boolean;
  interactionId?: number;
  responseStart?: number;
  serverTiming?: readonly { name: string; duration: number }[];
};

/** A press, click or key this slow is told to the server. */
export const SLOW_MS = 40;
const MOST_SLOW = 50;

const round = (n: number) => Math.round(n * 10) / 10;

/** Holds what one page measured until it is taken. */
export function collector(page: string) {
  let load: Pick<Vitals, "ttfb_ms" | "lcp_ms"> = {};
  let cls: number | undefined;
  let change: number | undefined;
  let taps = 0;
  let slow = new Map<number, number>();
  let tasks = 0;
  let taskMs = 0;
  let api = 0;
  let apiMs = 0;
  let serverMs = 0;
  return {
    entry(e: Measured) {
      switch (e.entryType) {
        case "navigation":
          if (e.responseStart) load.ttfb_ms = round(e.responseStart);
          break;
        case "largest-contentful-paint":
          load.lcp_ms = round(e.startTime);
          break;
        case "layout-shift":
          if (!e.hadRecentInput) cls = (cls ?? 0) + (e.value ?? 0);
          break;
        case "longtask":
          tasks++;
          taskMs += e.duration;
          break;
        case "event":
          // One press is several events: it took as long as its slowest.
          if (e.interactionId)
            slow.set(e.interactionId, Math.max(slow.get(e.interactionId) ?? 0, e.duration));
          break;
        case "resource": {
          // To the first byte, so an event stream counts as its opening does.
          const path = e.name ? new URL(e.name, "http://x").pathname : "";
          if (!path.startsWith("/api/") || path === "/api/v1/vitals" || !e.responseStart) break;
          api++;
          apiMs += e.responseStart - e.startTime;
          serverMs += e.serverTiming?.find((t) => t.name === "app")?.duration ?? 0;
          break;
        }
      }
    },
    /** Count the presses the page took, where the browser counts them. */
    interactions(n: number) {
      taps += n;
    },
    /** The page was arrived at by a change of screen that took `ms`. */
    arrived(next: string, ms: number) {
      page = next;
      change = round(ms);
    },
    /** What was measured since the last take, or null when nothing was. */
    take(): Vitals | null {
      const slowest = [...slow.values()].sort((a, b) => b - a).slice(0, MOST_SLOW);
      const out: Vitals = { page, ...load };
      if (cls !== undefined) out.cls = Math.round(cls * 10000) / 10000;
      if (change !== undefined) out.screen_change_ms = change;
      if (taps || slow.size) out.interactions = Math.max(taps, slow.size);
      if (slowest.length) out.slow_interactions_ms = slowest.map(round);
      if (tasks) {
        out.long_tasks = tasks;
        out.long_task_ms = round(taskMs);
      }
      if (api) {
        out.api_requests = api;
        out.api_ms = round(apiMs);
        out.api_server_ms = round(serverMs);
      }
      load = {};
      cls = change = undefined;
      taps = tasks = taskMs = api = apiMs = serverMs = 0;
      slow = new Map();
      return Object.keys(out).length > 1 ? out : null;
    },
  };
}

const pageOf = (win: Window) => parse(win.location.pathname, win.location.search).page;

/** Measure this tab and report to the server. A browser that cannot measure reports what it can. */
export function startVitals(win: Window = window): void {
  const held = collector(pageOf(win));
  const perf = win.performance as Performance & { interactionCount?: number };
  let counted = perf.interactionCount ?? 0;
  const send = () => {
    const now = perf.interactionCount ?? 0;
    held.interactions(now - counted);
    counted = now;
    const report = held.take();
    if (report)
      win.navigator.sendBeacon?.(
        "/api/v1/vitals",
        new Blob([JSON.stringify(report)], { type: "application/json" }),
      );
  };
  const watch = (type: string, more: object = {}) => {
    try {
      new PerformanceObserver((list) => {
        for (const e of list.getEntries()) held.entry(e as unknown as Measured);
      }).observe({ type, buffered: true, ...more });
    } catch {
      // This browser does not measure that.
    }
  };
  for (const type of [
    "navigation",
    "largest-contentful-paint",
    "layout-shift",
    "longtask",
    "resource",
  ])
    watch(type);
  watch("event", { durationThreshold: SLOW_MS });
  // The page left is told of as the change begins, so what the next screen
  // costs while the screen is held counts for the page arrived at.
  swapped.leave = send;
  swapped.report = (ms) => held.arrived(pageOf(win), ms);
  win.document.addEventListener("visibilitychange", () => {
    if (win.document.visibilityState === "hidden") send();
  });
  win.addEventListener("pagehide", send);
  win.setInterval(() => {
    if (win.document.visibilityState === "visible") send();
  }, 60_000);
}
