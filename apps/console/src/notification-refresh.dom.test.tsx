import assert from "node:assert/strict";
import { afterEach, test } from "node:test";
import { act, cleanup, render, renderHook, waitFor } from "@testing-library/react";
import { useRef } from "react";
import type { NativeNotification } from "../../../packages/client/src/generated/types.ts";
import { App } from "./App.tsx";
import { useBrowserNotifications } from "./browserReach.ts";
import { stubFetch } from "./dom.ts";
import {
  NOTIFICATIONS_FALLBACK_MS,
  NOTIFICATIONS_HIDDEN_MS,
  NOTIFICATIONS_RESUME_COVERED_MS,
  NOTIFICATIONS_RETRY_MS,
  notificationNews,
  useNotifications,
} from "./notificationDelivery.ts";
import { HIDDEN_GRACE_MS } from "./stream.ts";

// Deliveries are read when they may have changed: on arrival, when the
// workspace's stream says the inbox changed or it connected again (hidden or
// not), when the tab is shown again, and a minute after the last read while
// the tab is on view, sooner after a failure. A hidden tab reads on a timer
// only when browser notifications are on, and then one hidden tab reads for
// all. The read is slow on the server, so nothing reads it every 5 seconds.

const delivered: NativeNotification = {
  id: "ntf-one",
  mode: "digest",
  at: "2026-10-26T12:00:00Z",
  items: [
    { inbox: "in-one", kind: "mention", subject: "Review the release", at: "2026-10-26T11:00:00Z" },
  ],
};

let net: ReturnType<typeof stubFetch> | undefined;
const undo: (() => void)[] = [];
afterEach(() => {
  cleanup();
  for (const restore of undo.splice(0).reverse()) restore();
  net?.restore();
  net = undefined;
});

const reads = () =>
  (net?.seen ?? []).filter((s) => s.method === "GET" && s.path === "/api/v1/me/notifications")
    .length;

/** A timer the test's clock holds in place of the real one. */
type Held = { at: number; every?: number; run: () => void };

/**
 * Holds every timer of 2 seconds or more, setTimeout's and setInterval's, on
 * a clock the test moves with `advance`, which Date.now reads too. Shorter
 * timers, React's and waitFor's, run as they would.
 */
function longTimers() {
  const g = globalThis;
  const real = {
    setTimeout: g.setTimeout,
    clearTimeout: g.clearTimeout,
    setInterval: g.setInterval,
    clearInterval: g.clearInterval,
  };
  const held = new Map<object, Held>();
  let now = 0;
  const realNow = Date.now;
  const base = realNow();
  Date.now = () => base + now;
  const hold =
    (every: boolean) =>
    (run: (...args: unknown[]) => void, ms = 0, ...args: unknown[]) => {
      if (ms < 2000) return (every ? real.setInterval : real.setTimeout)(run, ms, ...args);
      const handle = {};
      held.set(handle, { at: now + ms, every: every ? ms : undefined, run: () => run(...args) });
      return handle;
    };
  const release = (clear: (id: never) => void) => (id: unknown) => {
    if (id && typeof id === "object" && held.has(id)) held.delete(id);
    else clear(id as never);
  };
  g.setTimeout = hold(false) as unknown as typeof setTimeout;
  g.setInterval = hold(true) as unknown as typeof setInterval;
  g.clearTimeout = release(real.clearTimeout) as typeof clearTimeout;
  g.clearInterval = release(real.clearInterval) as typeof clearInterval;
  undo.push(() => {
    Object.assign(g, real);
    Date.now = realNow;
  });
  return {
    /** How many timers wait on the clock. */
    pending: () => held.size,
    /** Moves the clock on by `ms`, running each held timer that falls due, in order. */
    advance: async (ms: number) => {
      const until = now + ms;
      for (;;) {
        const due = [...held]
          .filter(([, t]) => t.at <= until)
          .sort(([, a], [, b]) => a.at - b.at)[0];
        if (!due) break;
        const [handle, t] = due;
        now = t.at;
        if (t.every) t.at += t.every;
        else held.delete(handle);
        await act(async () => t.run());
      }
      now = until;
    },
  };
}

/** Lets the test hide and show the tab. */
function tabVisibility() {
  let state: DocumentVisibilityState = "visible";
  const own = Object.getOwnPropertyDescriptor(document, "visibilityState");
  Object.defineProperty(document, "visibilityState", { configurable: true, get: () => state });
  undo.push(() => {
    if (own) Object.defineProperty(document, "visibilityState", own);
    else delete (document as { visibilityState?: unknown }).visibilityState;
  });
  return {
    set: (next: DocumentVisibilityState) =>
      act(async () => {
        state = next;
        document.dispatchEvent(new Event("visibilitychange"));
      }),
  };
}

/** Turns browser notifications on, as a person who allowed them has. Returns what was shown. */
function browserNotificationsOn(): { title: string; body?: string; tag?: string }[] {
  const g = globalThis as { Notification?: unknown };
  const real = g.Notification;
  const shown: { title: string; body?: string; tag?: string }[] = [];
  g.Notification = class {
    static permission = "granted";
    onclick: (() => void) | null = null;
    constructor(title: string, options: { body?: string; tag?: string } = {}) {
      shown.push({ title, ...options });
    }
    close() {}
  };
  localStorage.setItem("humagen:browser-notifications", "on");
  undo.push(() => {
    g.Notification = real;
    localStorage.removeItem("humagen:browser-notifications");
  });
  return shown;
}

/**
 * Web Locks shared by the tabs of one test, as one origin's are: a request
 * waits until the lock is free, or until it is withdrawn.
 */
function sharedLocks(): { held: () => boolean } {
  let held = false;
  const queue: { grant: () => void; signal: AbortSignal }[] = [];
  const next = () => {
    while (!held && queue.length) {
      const waiter = queue.shift();
      if (waiter && !waiter.signal.aborted) waiter.grant();
    }
  };
  const locks = {
    request: (_name: string, { signal }: { signal: AbortSignal }, take: () => Promise<void>) =>
      new Promise<void>((resolve, reject) => {
        const waiter = {
          signal,
          grant: () => {
            held = true;
            void take().then(() => {
              held = false;
              resolve();
              next();
            });
          },
        };
        signal.addEventListener("abort", () => {
          const at = queue.indexOf(waiter);
          if (at < 0) return;
          queue.splice(at, 1);
          reject(new DOMException("withdrawn", "AbortError"));
        });
        queue.push(waiter);
        next();
      }),
  };
  const own = Object.getOwnPropertyDescriptor(navigator, "locks");
  Object.defineProperty(navigator, "locks", { configurable: true, value: locks });
  undo.push(() => {
    if (own) Object.defineProperty(navigator, "locks", own);
    else delete (navigator as { locks?: unknown }).locks;
  });
  return { held: () => held };
}

/** Lets a read that has answered run what follows it. */
const settle = () => act(async () => {});

type Source = {
  url: string;
  onopen: (() => void) | null;
  /** Delivers a named event, such as `inbox`, as the platform's stream does. */
  emit: (name: string) => void;
};

/** An EventSource the test opens and delivers named events to by hand. */
function handSources(): Source[] {
  const g = globalThis as { EventSource?: unknown };
  const real = g.EventSource;
  const open: Source[] = [];
  g.EventSource = class {
    url: string;
    onopen: (() => void) | null = null;
    onerror: (() => void) | null = null;
    onmessage: ((m: { data: string }) => void) | null = null;
    listeners = new Map<string, ((m: { data: string }) => void)[]>();
    constructor(url: string) {
      this.url = url;
      open.push(this);
    }
    addEventListener(name: string, listener: (m: { data: string }) => void) {
      this.listeners.set(name, [...(this.listeners.get(name) ?? []), listener]);
    }
    emit(name: string) {
      for (const listener of this.listeners.get(name) ?? []) listener({ data: "{}" });
    }
    close() {
      const at = open.indexOf(this);
      if (at >= 0) open.splice(at, 1);
    }
  };
  undo.push(() => {
    g.EventSource = real;
  });
  return open;
}

test("deliveries are not read every 5 seconds, but a minute after the last read", async () => {
  const clock = longTimers();
  const sources = handSources();
  net = stubFetch({ "GET /api/v1/me/notifications": () => ({ notifications: [delivered] }) });
  const { result } = renderHook(() => useNotifications(true, "ada"));
  await waitFor(() => assert.equal(result.current.rows.length, 1));
  assert.equal(reads(), 1);
  for (let second = 5; second < 60; second += 5) {
    await clock.advance(5000);
    assert.equal(reads(), 1, `no read at ${second} s`);
  }
  await clock.advance(5000);
  await waitFor(() => assert.equal(reads(), 2));
  await waitFor(() => assert.equal(clock.pending(), 1));
  await clock.advance(NOTIFICATIONS_FALLBACK_MS);
  await waitFor(() => assert.equal(reads(), 3));
  assert.equal(sources.length, 0, "the hook opens no event stream of its own");
});

test("a failed read is tried again after 10 seconds, then 20, and a good one returns to the minute", async () => {
  const clock = longTimers();
  let read = 0;
  net = stubFetch({
    "GET /api/v1/me/notifications": () =>
      ++read <= 2 ? new Response(null, { status: 503 }) : { notifications: [delivered] },
  });
  const { result } = renderHook(() => useNotifications(true, "ada"));
  await waitFor(() => assert.equal(result.current.failed, true));
  await waitFor(() => assert.equal(clock.pending(), 1));
  await clock.advance(NOTIFICATIONS_RETRY_MS - 1);
  assert.equal(reads(), 1);
  await clock.advance(1);
  await waitFor(() => assert.equal(reads(), 2));
  await waitFor(() => assert.equal(clock.pending(), 1));
  await clock.advance(NOTIFICATIONS_RETRY_MS * 2 - 1);
  assert.equal(reads(), 2, "the second wait is twice the first");
  await clock.advance(1);
  await waitFor(() => assert.equal(result.current.rows.length, 1));
  assert.equal(result.current.failed, false);
  await waitFor(() => assert.equal(clock.pending(), 1));
  await clock.advance(NOTIFICATIONS_FALLBACK_MS - 1);
  assert.equal(reads(), 3, "after a good read the wait is the minute again");
  await clock.advance(1);
  await waitFor(() => assert.equal(reads(), 4));
});

test("a hidden tab makes no timed reads, still reads on an inbox change, and reads once when shown", async () => {
  const clock = longTimers();
  const tab = tabVisibility();
  const news = notificationNews();
  net = stubFetch({ "GET /api/v1/me/notifications": () => ({ notifications: [] }) });
  const { result } = renderHook(() => useNotifications(true, "ada", news));
  await waitFor(() => assert.equal(result.current.loading, false));
  assert.equal(clock.pending(), 1);
  await tab.set("hidden");
  assert.equal(clock.pending(), 0, "hiding the tab stops the timer");
  await clock.advance(NOTIFICATIONS_FALLBACK_MS * 5);
  assert.equal(reads(), 1);
  // The stream's word is heard whether the tab is on view or not.
  await act(async () => news.tell("inbox"));
  await waitFor(() => assert.equal(reads(), 2));
  await settle();
  assert.equal(clock.pending(), 0, "a read while hidden starts no timer");
  await tab.set("visible");
  await waitFor(() => assert.equal(reads(), 3));
  await waitFor(() => assert.equal(clock.pending(), 1));
  await clock.advance(NOTIFICATIONS_FALLBACK_MS - 1);
  assert.equal(reads(), 3, "the timer starts over from the read made on showing");
  await clock.advance(1);
  await waitFor(() => assert.equal(reads(), 4));
});

test("showing a tab reads once, though the stream reconnects just after a quick read", async () => {
  const tab = tabVisibility();
  const news = notificationNews();
  // The server answers at once, so the read on showing is over before the stream is back.
  net = stubFetch({ "GET /api/v1/me/notifications": () => ({ notifications: [] }) });
  const { result } = renderHook(() => useNotifications(true, "ada", news));
  await waitFor(() => assert.equal(result.current.loading, false));
  await tab.set("hidden");
  await tab.set("visible");
  await waitFor(() => assert.equal(reads(), 2));
  await settle();
  await act(async () => news.tell("resumed"));
  await settle();
  assert.equal(reads(), 2, "the read made on showing covers the reconnect");
});

test("with browser notifications on, a hidden tab shows a delivery an inbox change brings", async () => {
  const shown = browserNotificationsOn();
  const tab = tabVisibility();
  const news = notificationNews();
  let read = 0;
  net = stubFetch({
    "GET /api/v1/me/notifications": () => ({ notifications: ++read === 1 ? [] : [delivered] }),
  });
  const { result } = renderHook(() => {
    const delivery = useNotifications(true, "ada", news);
    useBrowserNotifications(delivery.rows, delivery.loading, "Humagen", () => {});
    return delivery;
  });
  await waitFor(() => assert.equal(result.current.loading, false));
  await tab.set("hidden");
  await act(async () => news.tell("inbox"));
  await waitFor(() => assert.equal(result.current.rows.length, 1));
  assert.equal(reads(), 2, "one read for the one change");
  assert.deepEqual(shown, [{ title: "Humagen", body: "Review the release", tag: "ntf-one" }]);
});

test("with browser notifications on, a hidden tab reads once its stream's grace is over, then every 10 seconds", async () => {
  browserNotificationsOn();
  const clock = longTimers();
  const tab = tabVisibility();
  net = stubFetch({ "GET /api/v1/me/notifications": () => ({ notifications: [] }) });
  const { result } = renderHook(() => useNotifications(true, "ada"));
  await waitFor(() => assert.equal(result.current.loading, false));
  await tab.set("hidden");
  assert.equal(HIDDEN_GRACE_MS, 15_000);
  assert.equal(NOTIFICATIONS_HIDDEN_MS, 10_000);
  // While the stream is still open, its events are enough.
  await clock.advance(HIDDEN_GRACE_MS - 1);
  assert.equal(reads(), 1);
  await clock.advance(1);
  await waitFor(() => assert.equal(reads(), 2));
  await waitFor(() => assert.equal(clock.pending(), 1));
  await clock.advance(NOTIFICATIONS_HIDDEN_MS - 1);
  assert.equal(reads(), 2);
  await clock.advance(1);
  await waitFor(() => assert.equal(reads(), 3));
  await tab.set("visible");
  await waitFor(() => assert.equal(reads(), 4));
  await waitFor(() => assert.equal(clock.pending(), 1));
  await clock.advance(NOTIFICATIONS_FALLBACK_MS - 1);
  assert.equal(reads(), 4, "on view, the tab keeps the minute fallback");
});

test("of several hidden tabs with browser notifications on, one makes the timed reads", async () => {
  browserNotificationsOn();
  sharedLocks();
  const clock = longTimers();
  const tab = tabVisibility();
  net = stubFetch({ "GET /api/v1/me/notifications": () => ({ notifications: [] }) });
  const first = renderHook(() => useNotifications(true, "ada"));
  const second = renderHook(() => useNotifications(true, "ada"));
  await waitFor(() => assert.equal(first.result.current.loading, false));
  await waitFor(() => assert.equal(second.result.current.loading, false));
  assert.equal(reads(), 2);
  await tab.set("hidden");
  await clock.advance(HIDDEN_GRACE_MS);
  await waitFor(() => assert.equal(reads(), 3));
  await settle();
  await clock.advance(NOTIFICATIONS_HIDDEN_MS);
  await waitFor(() => assert.equal(reads(), 4));
  await settle();
  assert.equal(reads(), 4, "one read each time, not one per tab");
  // The tab that read closes, and the other takes over.
  first.unmount();
  await settle();
  await clock.advance(NOTIFICATIONS_HIDDEN_MS);
  await waitFor(() => assert.equal(reads(), 5));
});

test("a reconnect soon after a failed read reads again", async () => {
  const news = notificationNews();
  let read = 0;
  net = stubFetch({
    "GET /api/v1/me/notifications": () =>
      ++read === 1 ? new Response(null, { status: 503 }) : { notifications: [delivered] },
  });
  const { result } = renderHook(() => useNotifications(true, "ada", news));
  await waitFor(() => assert.equal(result.current.failed, true));
  await settle();
  // Well within 2 s of the failed read: it brought nothing, so it covers nothing.
  await act(async () => news.tell("resumed"));
  await waitFor(() => assert.equal(reads(), 2));
  await waitFor(() => assert.equal(result.current.failed, false));
  assert.equal(result.current.rows.length, 1);
});

test("turned off in another tab, browser notifications stop the hidden reads and free the lock", async () => {
  browserNotificationsOn();
  const locks = sharedLocks();
  const clock = longTimers();
  const tab = tabVisibility();
  net = stubFetch({ "GET /api/v1/me/notifications": () => ({ notifications: [] }) });
  const first = renderHook(() => useNotifications(true, "ada"));
  const second = renderHook(() => useNotifications(true, "ada"));
  await waitFor(() => assert.equal(first.result.current.loading, false));
  await waitFor(() => assert.equal(second.result.current.loading, false));
  await tab.set("hidden");
  await clock.advance(HIDDEN_GRACE_MS);
  await waitFor(() => assert.equal(reads(), 3));
  await settle();
  assert.equal(locks.held(), true);
  localStorage.removeItem("humagen:browser-notifications");
  await clock.advance(NOTIFICATIONS_HIDDEN_MS * 3);
  await settle();
  assert.equal(reads(), 3, "no timed read once they are off");
  assert.equal(
    locks.held(),
    false,
    "the lock is let go, and the tab waiting for it lets it go too",
  );
  assert.equal(clock.pending(), 0);
});

test("an inbox change heard during a read reads once more after it; a reconnect does not", async () => {
  const clock = longTimers();
  const news = notificationNews();
  const answers: ((value: { notifications: NativeNotification[] }) => void)[] = [];
  net = stubFetch({
    "GET /api/v1/me/notifications": () => new Promise((resolve) => answers.push(resolve)),
  });
  const { result } = renderHook(() => useNotifications(true, "ada", news));
  await waitFor(() => assert.equal(answers.length, 1));
  // A reconnect while a read is in flight: that read covers it.
  await act(async () => news.tell("resumed"));
  await act(async () => answers[0]?.({ notifications: [] }));
  await waitFor(() => assert.equal(result.current.loading, false));
  assert.equal(answers.length, 1);
  // A reconnect well after the last read began reads again.
  await clock.advance(NOTIFICATIONS_RESUME_COVERED_MS);
  await act(async () => news.tell("resumed"));
  await waitFor(() => assert.equal(answers.length, 2));
  // Two inbox changes during that read: the read may predate them, so one more follows.
  await act(async () => {
    news.tell("inbox");
    news.tell("inbox");
  });
  assert.equal(answers.length, 2);
  await act(async () => answers[1]?.({ notifications: [] }));
  await waitFor(() => assert.equal(answers.length, 3));
  await act(async () => answers[2]?.({ notifications: [delivered] }));
  await waitFor(() => assert.equal(result.current.rows.length, 1));
  assert.equal(answers.length, 3);
});

test("a new reader and an inbox change in the same commit make one read for the new reader", async () => {
  const news = notificationNews();
  net = stubFetch({ "GET /api/v1/me/notifications": () => ({ notifications: [] }) });
  const { result, rerender } = renderHook(({ subject }) => useNotifications(true, subject, news), {
    initialProps: { subject: "ada" },
  });
  await waitFor(() => assert.equal(result.current.loading, false));
  assert.equal(reads(), 1);
  act(() => {
    rerender({ subject: "grace" });
    news.tell("inbox");
  });
  await waitFor(() => assert.equal(result.current.loading, false));
  await settle();
  assert.equal(reads(), 2, "the new reader's first read covers the change");
});

test("the stream's word reaches the hook without rendering its host", async () => {
  const news = notificationNews();
  let answer: (value: { notifications: NativeNotification[] }) => void = () => {};
  let read = 0;
  net = stubFetch({
    "GET /api/v1/me/notifications": () =>
      ++read === 1
        ? { notifications: [] }
        : new Promise((resolve) => {
            answer = resolve;
          }),
  });
  const { result } = renderHook(() => {
    const renders = useRef(0);
    renders.current++;
    return { delivery: useNotifications(true, "ada", news), renders: renders.current };
  });
  await waitFor(() => assert.equal(result.current.delivery.loading, false));
  await settle();
  const before = result.current.renders;
  await act(async () => news.tell("inbox"));
  await act(async () => news.tell("resumed"));
  assert.equal(reads(), 2, "the inbox change started a read");
  assert.equal(result.current.renders, before, "nothing rendered until the read answers");
  await act(async () => answer({ notifications: [delivered] }));
  await waitFor(() => assert.equal(result.current.delivery.rows.length, 1));
});

test("the console's workspace stream reads deliveries again on an inbox event and on a reconnect", async () => {
  window.history.replaceState(null, "", "/");
  const sources = handSources();
  net = stubFetch({
    "GET /api/v1/me": () => ({
      principal: { subject: "ada", tenant: "acme", kind: "user", name: "Ada", roles: ["member"] },
      permissions: ["runs:read", "runs:write"],
    }),
    "GET /api/v1/branding": () => ({ name: "Humagen", title: "Humagen" }),
    "GET /api/v1/runs": () => ({ runs: [] }),
    "GET /api/v1/me/notifications": () => ({ notifications: [] }),
  });
  render(<App />);
  const workspace = () =>
    sources.find((s) => s.url.includes("run.accepted.v1") && !s.url.includes("thread="));
  await waitFor(() => assert.equal(reads(), 1));
  await waitFor(() => assert.ok(workspace()));
  const stream = workspace() as Source;
  const streams = sources.length;
  // The first connection follows the read made on arrival and missed nothing.
  await act(async () => stream.onopen?.());
  await act(() => new Promise<void>((done) => setTimeout(done, 100)));
  assert.equal(reads(), 1);
  await act(async () => stream.emit("inbox"));
  await waitFor(() => assert.equal(reads(), 2));
  await act(() => new Promise<void>((done) => setTimeout(done, NOTIFICATIONS_RESUME_COVERED_MS)));
  // The source reconnected by itself: what was sent meanwhile was missed.
  await act(async () => stream.onopen?.());
  await waitFor(() => assert.equal(reads(), 3));
  assert.equal(sources.length, streams, "deliveries open no stream beside the console's");
});
