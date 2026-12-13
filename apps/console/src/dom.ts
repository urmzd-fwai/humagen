/**
 * Helpers for the .dom.test.tsx files (see dom.test.ts for the setup).
 * Nothing here is used by the app.
 */

import { forgetReads } from "./api.ts";
import { forgetCompletions } from "./completion.ts";

/** A request a stubbed fetch saw. */
export interface Seen {
  method: string;
  path: string;
  body?: unknown;
}

/**
 * Replaces fetch with routes answered in memory: "GET /api/v1/agents/x/history"
 * maps to the JSON returned for it, or to a promise of it, to answer later.
 * A route is matched by its path alone, and is handed the request's query to
 * read, and may answer with a Response of its own, such as a 403. A merged
 * sessions route may be stubbed by its view as well (`?view=thread`). A route
 * left out answers 404, so a test sees a request it did not expect. Returns
 * what was requested, and a way to put the real fetch back.
 */
export function stubFetch(
  routes: Record<string, (body: unknown, query: URLSearchParams) => unknown>,
): { seen: Seen[]; restore: () => void } {
  const real = globalThis.fetch;
  const seen: Seen[] = [];
  // A new server: nothing read from the last one stands for it.
  forgetCompletions();
  forgetReads();
  globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new URL(
      typeof input === "string" ? input : input instanceof URL ? input.href : input.url,
      "http://localhost/",
    );
    const method = (init?.method ?? "GET").toUpperCase();
    const body = typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
    seen.push({ method, path: url.pathname + url.search, body });
    // A merged sessions route is stubbed by its view, "GET /api/v1/sessions?view=thread",
    // or by its path alone.
    const view = url.searchParams.get("view");
    const route =
      (view === null ? undefined : routes[`${method} ${url.pathname}?view=${view}`]) ??
      routes[`${method} ${url.pathname}`];
    if (!route) return new Response(JSON.stringify({ error: "not stubbed" }), { status: 404 });
    const out = await route(body, url.searchParams);
    // A route may answer with a whole Response, such as a refusal.
    if (out instanceof Response) return out;
    return out === undefined
      ? new Response(null, { status: 204 })
      : new Response(JSON.stringify(out), { status: 200 });
  }) as typeof fetch;
  return { seen, restore: () => (globalThis.fetch = real) };
}

/**
 * The paragraphs a page draws directly under its title. A page is headed by
 * its title alone, so this is empty unless the line says why the reader
 * cannot act on the page.
 */
export function underTitle(): string[] {
  const title = document.querySelector("h1");
  return [...(title?.parentElement?.children ?? [])]
    .filter((el) => el.tagName === "P")
    .map((el) => el.textContent ?? "");
}

/**
 * Installs an IntersectionObserver a test controls. happy-dom's own never
 * says anything is on view, so what waits to be seen never is. With `all`,
 * each element is on view as soon as it is watched; without, it is on view
 * when the test calls `show`, for one element or for every one watched.
 * Returns `show` and a way to put back whatever was there.
 */
export function stubOnView(all = true): { show: (el?: Element) => void; restore: () => void } {
  const g = globalThis as { IntersectionObserver?: unknown };
  const real = g.IntersectionObserver;
  type Told = (entries: { isIntersecting: boolean; target: Element }[]) => void;
  const watched = new Map<Element, Told>();
  const show = (el?: Element) => {
    for (const [target, tell] of [...watched])
      if (!el || el === target) tell([{ isIntersecting: true, target }]);
  };
  g.IntersectionObserver = class {
    tell: Told;
    constructor(tell: Told) {
      this.tell = tell;
    }
    observe(el: Element) {
      watched.set(el, this.tell);
      if (all) queueMicrotask(() => watched.get(el)?.([{ isIntersecting: true, target: el }]));
    }
    unobserve(el: Element) {
      watched.delete(el);
    }
    disconnect() {
      for (const [el, tell] of [...watched]) if (tell === this.tell) watched.delete(el);
    }
  };
  return {
    show,
    restore: () => {
      g.IntersectionObserver = real;
    },
  };
}

/**
 * Installs an EventSource that never delivers anything, for a page that
 * follows a run's events while a test looks at it. Returns a way to put back
 * whatever was there.
 */
export function stubEventSource(): () => void {
  const g = globalThis as { EventSource?: unknown };
  const real = g.EventSource;
  g.EventSource = class {
    onopen: (() => void) | null = null;
    onerror: (() => void) | null = null;
    onmessage: ((m: { data: string }) => void) | null = null;
    addEventListener() {}
    close() {}
  };
  return () => {
    g.EventSource = real;
  };
}

/**
 * Installs an EventSource a test delivers to: send(event) hands a run's
 * event to every source open on that run, or on every run, and on a type
 * prefix that selects it, as the platform's stream would. Returns send and a way to put back whatever was
 * there.
 */
export function liveEventSource(): {
  send: (event: {
    run: string;
    agent: string;
    type: string;
    data?: unknown;
    time?: string;
  }) => void;
  restore: () => void;
} {
  const g = globalThis as { EventSource?: unknown };
  const real = g.EventSource;
  const open = new Set<{
    run: string;
    types: string[];
    onmessage: ((m: { data: string }) => void) | null;
  }>();
  // A prefix selects a type at a dot boundary: run.delta selects run.delta.text.v1.
  const selects = (types: string[], type: string) =>
    types.length === 0 || types.some((p) => type === p || type.startsWith(`${p}.`));
  g.EventSource = class {
    onopen: (() => void) | null = null;
    onerror: (() => void) | null = null;
    onmessage: ((m: { data: string }) => void) | null = null;
    run: string;
    types: string[];
    constructor(url: string) {
      const query = new URL(url, "http://localhost/").searchParams;
      this.run = query.get("run") ?? "";
      this.types = query.getAll("type");
      open.add(this);
    }
    addEventListener() {}
    close() {
      open.delete(this);
    }
  };
  let seq = 0;
  const send = (e: { run: string; agent: string; type: string; data?: unknown; time?: string }) => {
    seq++;
    const data = JSON.stringify({
      id: `e${seq}`,
      source: "humagen:t",
      type: e.type,
      channel: "humagen://t",
      time: e.time ?? "2026-10-01T09:00:00Z",
      hops: 0,
      tenant: "t",
      run: e.run,
      seq,
      agent: e.agent,
      version: "1.0.0",
      data: e.data ?? {},
    });
    for (const s of open)
      if ((s.run === "" || s.run === e.run) && selects(s.types, e.type)) s.onmessage?.({ data });
  };
  return {
    send,
    restore: () => {
      g.EventSource = real;
    },
  };
}
