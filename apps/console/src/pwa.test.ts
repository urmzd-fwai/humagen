import assert from "node:assert/strict";
import { test } from "node:test";
import { offlinePage } from "./offlinePage.ts";
import {
  CHECK_EVERY_MS,
  type ContainerLike,
  countWrites,
  type Moment,
  type RegistrationLike,
  startWorker,
  type WorkerLike,
} from "./pwa.ts";
import { syncThemeColor, THEME_COLORS } from "./standalone.ts";
import {
  type BuiltScript,
  CACHE_PREFIX,
  type CacheStore,
  cacheName,
  fromAnyVersion,
  keeps,
  OFFLINE_PATH,
  precacheList,
  precacheMode,
  rememberOpen,
  serverPath,
  shellFiles,
  shellPreloads,
  staleCaches,
  strategyFor,
  tidy,
} from "./swPolicy.ts";
import { installViewport, keyboardInset, standaloneHeight } from "./viewport.ts";

const ORIGIN = "https://console.example";
const precached = new Set(["/assets/App-abc.js", OFFLINE_PATH]);
const get = (path: string, mode = "cors") => ({ url: `${ORIGIN}${path}`, method: "GET", mode });

test("the worker never touches the API, sign-in or any other path the server answers", () => {
  for (const path of [
    "/api/v1/me",
    "/api",
    "/api/v1/events?since=1",
    "/auth/login",
    "/auth/callback?code=x",
    "/branding/font/display.woff2",
    "/connectors/slack/events",
    "/healthz",
    "/go/session/AEkowtjAK2wFMa12",
    "/go/alert/AEkowtjAK2wFMa12",
  ]) {
    assert.equal(strategyFor(get(path), ORIGIN, precached), "network-only", path);
    // Not even a page load: /auth/login is navigated to, and must reach the server.
    assert.equal(strategyFor(get(path, "navigate"), ORIGIN, precached), "network-only", path);
  }
  assert.equal(serverPath("/apiary"), false, "a page whose name only starts like one is the app's");
  assert.equal(serverPath("/authors"), false);
  assert.equal(serverPath("/goals"), false);
});

test("a page always comes from the network, so a deploy is never hidden behind an old copy", () => {
  for (const path of ["/", "/inbox", "/conversations/t-1", "/offline.html"]) {
    assert.equal(strategyFor(get(path, "navigate"), ORIGIN, precached), "page", path);
  }
});

test("built assets come from the cache; anything else, another origin and writes are left alone", () => {
  assert.equal(strategyFor(get("/assets/App-abc.js"), ORIGIN, precached), "cache-first");
  assert.equal(
    strategyFor(get("/assets/plex-latin-400.woff2"), ORIGIN, precached),
    "cache-first",
    "a font is kept the first time it is used",
  );
  assert.equal(strategyFor(get("/manifest.webmanifest"), ORIGIN, precached), "network-only");
  assert.equal(strategyFor(get("/icon-192.png"), ORIGIN, precached), "network-only");
  assert.equal(
    strategyFor(
      { url: "https://cdn.example/x.js", method: "GET", mode: "cors" },
      ORIGIN,
      precached,
    ),
    "network-only",
  );
  assert.equal(
    strategyFor({ ...get("/assets/App-abc.js"), method: "POST" }, ORIGIN, precached),
    "network-only",
  );
  assert.equal(
    strategyFor({ url: "not a url", method: "GET", mode: "cors" }, ORIGIN, precached),
    "network-only",
  );
});

/** A build shaped like the console's: the entry reads the console, which reads its pages on demand. */
const built: BuiltScript[] = [
  {
    fileName: "assets/index-aaa.js",
    isEntry: true,
    imports: [],
    dynamicImports: ["assets/App-bbb.js", "assets/UpdatePrompt-ccc.js"],
    css: ["assets/index-def.css"],
  },
  {
    fileName: "assets/App-bbb.js",
    isEntry: false,
    imports: ["assets/index-aaa.js", "assets/ui-ddd.js"],
    dynamicImports: ["assets/Agents-eee.js", "assets/Settings-fff.js", "assets/Room-ggg.js"],
    css: ["assets/App-abc.css"],
  },
  {
    fileName: "assets/UpdatePrompt-ccc.js",
    isEntry: false,
    imports: ["assets/ui-ddd.js"],
    dynamicImports: [],
  },
  {
    fileName: "assets/ui-ddd.js",
    isEntry: false,
    imports: ["assets/index-aaa.js"],
    dynamicImports: [],
  },
  {
    fileName: "assets/Agents-eee.js",
    isEntry: false,
    imports: ["assets/ui-ddd.js", "assets/sheet-hhh.js"],
    dynamicImports: [],
  },
  {
    fileName: "assets/Settings-fff.js",
    isEntry: false,
    imports: ["assets/ui-ddd.js"],
    dynamicImports: [],
    css: ["assets/Settings-xyz.css"],
  },
  {
    fileName: "assets/Room-ggg.js",
    isEntry: false,
    imports: ["assets/ui-ddd.js"],
    dynamicImports: [],
  },
  { fileName: "assets/sheet-hhh.js", isEntry: false, imports: [], dynamicImports: [] },
  { fileName: "sw.js", isEntry: true, imports: [], dynamicImports: [] },
];

test("the shell is what the first screen loads: the entry, the console it reads, and what those load with themselves", () => {
  assert.deepEqual([...shellFiles(built)].sort(), [
    "assets/App-abc.css",
    "assets/App-bbb.js",
    "assets/UpdatePrompt-ccc.js",
    "assets/index-aaa.js",
    "assets/index-def.css",
    "assets/ui-ddd.js",
  ]);
});

test("the page names the shell's scripts past its entry, so they download beside it", () => {
  assert.deepEqual(shellPreloads(built, shellFiles(built)), {
    scripts: ["/assets/App-bbb.js", "/assets/UpdatePrompt-ccc.js", "/assets/ui-ddd.js"],
    styles: ["/assets/App-abc.css"],
  });
});

test("installing takes a built asset from the HTTP cache, and the offline screen fresh", () => {
  // A hashed name is its content: the copy the page just read is that file.
  assert.equal(precacheMode("/assets/ui-ddd.js"), "default");
  assert.equal(precacheMode("/assets/index-def.css"), "default");
  assert.equal(precacheMode(OFFLINE_PATH), "reload");
});

test("a build precaches its shell and offline screen, never a page read on demand, the page itself or what branding replaces", () => {
  const files = [
    "index.html",
    "sw.js",
    "offline.html",
    "manifest.webmanifest",
    "icon-192.png",
    "assets/App-bbb.js.map",
    "assets/plex-latin-400.woff2",
    ...built.flatMap((script) => [script.fileName, ...(script.css ?? [])]),
  ];
  const precache = precacheList(files, shellFiles(built));
  assert.deepEqual(precache, [
    "/assets/App-abc.css",
    "/assets/App-bbb.js",
    "/assets/UpdatePrompt-ccc.js",
    "/assets/index-aaa.js",
    "/assets/index-def.css",
    "/assets/ui-ddd.js",
    "/offline.html",
  ]);
  // The pages, what only they load, and their styles are kept when first asked for.
  for (const lazy of [
    "Agents-eee.js",
    "Settings-fff.js",
    "Room-ggg.js",
    "sheet-hhh.js",
    "Settings-xyz.css",
  ]) {
    assert.ok(!precache.includes(`/assets/${lazy}`), `${lazy} is precached`);
    assert.equal(
      strategyFor(get(`/assets/${lazy}`), ORIGIN, new Set(precache)),
      "cache-first",
      `${lazy} is not kept when asked for`,
    );
  }
});

/** Cache Storage in memory: named caches of path to body. */
function fakeCaches(): CacheStore & { names(): string[] } {
  const all = new Map<string, Map<string, string>>();
  const open = async (name: string) => {
    if (!all.has(name)) all.set(name, new Map());
    const c = all.get(name) as Map<string, string>;
    return {
      put: async (url: string, res: Response) => {
        c.set(url, await res.text());
      },
      match: async (url: string) => (c.has(url) ? new Response(c.get(url)) : undefined),
    };
  };
  return {
    open,
    keys: async () => [...all.keys()],
    delete: async (name: string) => all.delete(name),
    match: async (url: string) => {
      for (const c of all.values()) if (c.has(url)) return new Response(c.get(url));
      return undefined;
    },
    names: () => [...all.keys()],
  };
}

test("an old page can still load a lazy page after another tab took the new version", async () => {
  const store = fakeCaches();
  // Version 1 kept the Agents page's script when tab B first opened it.
  await (await store.open(cacheName("v1"))).put("/assets/Agents-old.js", new Response("old"));
  const open = new Set(["tab-a", "tab-b"]);
  const pages = {
    matchAll: async () => [...open].map((id) => ({ id })),
    get: async (id: string) => (open.has(id) ? { id } : undefined),
  };
  // Tab A took version 2; tab B still runs version 1.
  await store.open(cacheName("v2"));
  await rememberOpen(store, pages);
  await tidy(store, pages, "v2");
  assert.ok(store.names().includes(cacheName("v1")), "tab B may still read version 1's files");
  assert.equal(await (await fromAnyVersion(store, "/assets/Agents-old.js"))?.text(), "old");

  open.delete("tab-a"); // A reloads onto version 2: a new page.
  open.add("tab-a2");
  await tidy(store, pages, "v2");
  assert.ok(store.names().includes(cacheName("v1")));

  open.delete("tab-b"); // B moves on too.
  await tidy(store, pages, "v2");
  assert.deepEqual(
    store.names().filter((n) => n.startsWith(CACHE_PREFIX)),
    [cacheName("v2")],
    "no page from before the switch is left, so version 1's files go",
  );
  assert.equal(await fromAnyVersion(store, "/assets/Agents-old.js"), undefined);
});

test("a tab left open through many deploys keeps at most the two versions before the current one", async () => {
  const store = fakeCaches();
  const pages = {
    matchAll: async () => [{ id: "old-tab" }],
    get: async (id: string) => (id === "old-tab" ? { id } : undefined),
  };
  // Five deploys while one tab from v1 stays open and holds a draft.
  for (const v of ["v1", "v2", "v3", "v4", "v5"]) {
    await (await store.open(cacheName(v))).put("/offline.html", new Response(v));
    await rememberOpen(store, pages);
    await tidy(store, pages, v);
  }
  assert.deepEqual(
    store.names().filter((n) => n.startsWith(CACHE_PREFIX)),
    [cacheName("v3"), cacheName("v4"), cacheName("v5")],
    "the current version and the two before it",
  );
});

test("a file several versions kept is read from the newest", async () => {
  const store = fakeCaches();
  for (const v of ["v1", "v2"])
    await (await store.open(cacheName(v))).put("/offline.html", new Response(v));
  assert.equal(await (await fromAnyVersion(store, "/offline.html"))?.text(), "v2");
});

test("the page answered for a script that is gone is never kept as the script", () => {
  assert.equal(
    keeps({ ok: true, type: "basic", contentType: "text/javascript; charset=utf-8" }),
    true,
  );
  assert.equal(keeps({ ok: true, type: "basic", contentType: "font/woff2" }), true);
  assert.equal(keeps({ ok: true, type: "basic", contentType: "text/html; charset=utf-8" }), false);
  assert.equal(keeps({ ok: false, type: "basic", contentType: "text/javascript" }), false);
  assert.equal(keeps({ ok: true, type: "opaque", contentType: null }), false);
});

test("an activated version deletes its own older caches and nobody else's", () => {
  assert.equal(cacheName("v2"), `${CACHE_PREFIX}v2`);
  assert.deepEqual(
    staleCaches([cacheName("v1"), cacheName("v2"), "someone-else", cacheName("v0")], "v2"),
    [cacheName("v1"), cacheName("v0")],
  );
});

test("the offline screen is the copy's words, escaped, with no script the content policy would refuse", () => {
  const html = offlinePage({
    offlineTitle: "You are <offline>",
    offlineBody: "Body & more",
    offlineRetry: "Try Again",
  });
  assert.match(html, /<h1>You are &lt;offline&gt;<\/h1>/);
  assert.match(html, /Body &amp; more/);
  assert.match(html, /<a href="">Try Again<\/a>/, "Try Again reloads the address it was opened at");
  assert.doesNotMatch(html, /<script/);
  assert.match(html, /safe-area-inset-bottom/);
});

/** A fake service worker container that records what the page asked of it. */
function fakeBrowser(opts: { controller: boolean; waiting?: boolean }) {
  const listeners: Record<string, (() => void)[]> = {};
  const on = (type: string, fn: () => void) => {
    listeners[type] ??= [];
    listeners[type].push(fn);
  };
  const fire = (type: string) => {
    for (const fn of listeners[type] ?? []) fn();
  };
  const worker = (state: string): WorkerLike & { messages: unknown[]; set(s: string): void } => {
    const own: (() => void)[] = [];
    const w = {
      state,
      messages: [] as unknown[],
      postMessage(m: unknown) {
        w.messages.push(m);
      },
      addEventListener(_t: "statechange", fn: () => void) {
        own.push(fn);
      },
      set(s: string) {
        w.state = s;
        for (const fn of own) fn();
      },
    };
    return w;
  };
  const waiting = opts.waiting ? worker("installed") : null;
  let updates = 0;
  const reg: RegistrationLike & { installing: ReturnType<typeof worker> | null } = {
    waiting,
    installing: null,
    update() {
      updates++;
      return Promise.resolve();
    },
    addEventListener: (t, fn) => on(t, fn),
  };
  const registered: { url: string; options: RegistrationOptions }[] = [];
  const container: ContainerLike = {
    controller: opts.controller ? {} : null,
    register(url, options) {
      registered.push({ url, options });
      return Promise.resolve(reg);
    },
    addEventListener: (t, fn) => on(t, fn),
  };
  return { container, reg, worker, fire, registered, waiting, updates: () => updates };
}

const flush = () => new Promise((resolve) => setTimeout(resolve, 0));

test("the console registers /sw.js for the whole app and bypasses the HTTP cache for it", async () => {
  const b = fakeBrowser({ controller: true });
  startWorker({ container: b.container, reload: () => {} });
  await flush();
  assert.deepEqual(b.registered, [
    { url: "/sw.js", options: { scope: "/", updateViaCache: "none" } },
  ]);
});

test("the worker registers only once the first screen has settled, so installing never shares its link", async () => {
  const b = fakeBrowser({ controller: false });
  let settle = () => {};
  const firstScreen = new Promise<void>((done) => {
    settle = done;
  });
  startWorker({ container: b.container, reload: () => {}, after: firstScreen });
  await flush();
  assert.deepEqual(b.registered, []);
  settle();
  await flush();
  assert.equal(b.registered.length, 1);
});

test("a new version waits for the person: it is offered, and nothing reloads until they accept", async () => {
  const b = fakeBrowser({ controller: true });
  let reloads = 0;
  const updates = startWorker({ container: b.container, reload: () => reloads++ });
  await flush();
  assert.equal(updates.get().waiting, false);
  let told = 0;
  updates.subscribe(() => told++);

  const next = b.worker("installing");
  b.reg.installing = next;
  b.fire("updatefound");
  next.set("installed");
  assert.equal(updates.get().waiting, true);
  assert.equal(told, 1);

  // A controller change the person did not ask for (another tab took the update) does not reload this one.
  b.fire("controllerchange");
  assert.equal(reloads, 0);

  updates.accept();
  assert.deepEqual(next.messages, [{ type: "SKIP_WAITING" }]);
  assert.equal(reloads, 0, "the page reloads only once the new version is in control");
  b.fire("controllerchange");
  assert.equal(reloads, 1);
});

test("Later puts the prompt away and keeps the running version", async () => {
  const b = fakeBrowser({ controller: true, waiting: true });
  let reloads = 0;
  const updates = startWorker({ container: b.container, reload: () => reloads++ });
  await flush();
  assert.equal(updates.get().waiting, true, "a version already waiting is offered on load");
  updates.dismiss();
  assert.equal(updates.get().waiting, false);
  b.fire("controllerchange");
  assert.equal(reloads, 0);
  assert.deepEqual(b.waiting?.messages, []);
});

test("the first install is not an update: with nothing in control, nothing is offered", async () => {
  const b = fakeBrowser({ controller: false });
  const updates = startWorker({ container: b.container, reload: () => {} });
  await flush();
  const first = b.worker("installing");
  b.reg.installing = first;
  b.fire("updatefound");
  first.set("installed");
  assert.equal(updates.get().waiting, false);
  updates.accept();
  assert.deepEqual(first.messages, [], "accept with nothing offered sends nothing");
});

test("an open console asks for a new version hourly and when it is shown again", async () => {
  const b = fakeBrowser({ controller: true });
  let every: { fn: () => void; ms: number } | undefined;
  let shown: (() => void) | undefined;
  startWorker({
    container: b.container,
    reload: () => {},
    every: (fn, ms) => {
      every = { fn, ms };
    },
    onShown: (fn) => {
      shown = fn;
    },
  });
  await flush();
  assert.equal(every?.ms, CHECK_EVERY_MS);
  every?.fn();
  shown?.();
  assert.equal(b.updates(), 2);
});

test("no worker (a private window, an old browser) leaves the console working without one", async () => {
  const container: ContainerLike = {
    controller: null,
    register: () => Promise.reject(new Error("SecurityError")),
    addEventListener() {},
  };
  const updates = startWorker({ container, reload: () => {} });
  await flush();
  assert.equal(updates.get().waiting, false);
});

/** A tab whose new version goes to the rules (onReady) instead of straight to the card. */
async function ruledTab(opts: { controller?: boolean; waiting?: boolean } = {}) {
  const b = fakeBrowser({ controller: opts.controller ?? true, waiting: opts.waiting });
  let reloads = 0;
  const moments: Moment[] = [];
  const updates = startWorker({
    container: b.container,
    reload: () => reloads++,
    onReady: (m) => moments.push(m),
  });
  await flush();
  const install = () => {
    const next = b.worker("installing");
    b.reg.installing = next;
    b.fire("updatefound");
    next.set("installed");
    return next;
  };
  return { b, updates, moments, install, reloads: () => reloads };
}

test("with rules, a new version goes to them once, and the card stays away", async () => {
  const tab = await ruledTab();
  assert.equal(tab.moments.length, 0);
  tab.install();
  assert.equal(tab.moments.length, 1);
  assert.equal(tab.updates.get().waiting, false, "no card until the rules ask for it");
  assert.equal(tab.moments[0]?.pending(), true);
  tab.install();
  assert.equal(tab.moments.length, 1, "a newer version reaches the same rules");
  tab.moments[0]?.ask();
  assert.equal(tab.updates.get().waiting, true);
});

test("taking a version: it takes over first, and the page loads once it is in control", async () => {
  const tab = await ruledTab({ waiting: true });
  const m = tab.moments[0];
  assert.ok(m, "a version already waiting on load goes to the rules");
  m.take(() => true);
  assert.deepEqual(tab.b.waiting?.messages, [{ type: "SKIP_WAITING" }]);
  m.take(() => true);
  assert.equal(tab.b.waiting?.messages.length, 1, "a switch under way is not asked for twice");
  assert.equal(tab.reloads(), 0);
  tab.b.waiting?.set("activating");
  tab.b.fire("controllerchange");
  assert.equal(tab.reloads(), 1);
});

test("a navigation takes the version by loading its own address instead of reloading", async () => {
  const tab = await ruledTab({ waiting: true });
  const opened: string[] = [];
  tab.moments[0]?.take(
    () => true,
    () => opened.push("/agents"),
  );
  tab.b.fire("controllerchange");
  assert.deepEqual(opened, ["/agents"]);
  assert.equal(tab.reloads(), 0);
});

test("something to keep comes up while the version takes over: no reload until the next safe moment", async () => {
  const tab = await ruledTab({ waiting: true });
  const m = tab.moments[0];
  assert.ok(m);
  m.take(() => false);
  tab.b.fire("controllerchange");
  assert.equal(tab.reloads(), 0);
  assert.equal(m.pending(), true, "the new version is in control, so a load is still owed");
  m.take(() => false);
  assert.equal(tab.reloads(), 0);
  m.take(() => true);
  assert.equal(tab.reloads(), 1, "already in control: the page loads at once");
});

test("several tabs: the one that takes the version reloads, another holding a draft does not", async () => {
  // One new version installs in both tabs. Tab A takes it; skipWaiting puts it
  // in control of every tab, so both see controllerchange.
  const a = await ruledTab({ waiting: true });
  const b = await ruledTab({ waiting: true });
  a.moments[0]?.take(() => true);
  a.b.waiting?.set("activating");
  b.b.waiting?.set("activating");
  a.b.fire("controllerchange");
  b.b.fire("controllerchange");
  assert.equal(a.reloads(), 1);
  assert.equal(b.reloads(), 0, "tab B was not asked and keeps its draft");
  assert.equal(b.moments[0]?.pending(), true, "tab B owes a load at its own safe moment");
  assert.deepEqual(b.b.waiting?.messages, []);
  assert.equal(b.updates.get().waiting, false);
});

test("a tab another tab updated, with no rules, shows the card and reloads only on Reload", async () => {
  const b = fakeBrowser({ controller: true });
  let reloads = 0;
  const updates = startWorker({ container: b.container, reload: () => reloads++ });
  await flush();
  b.fire("controllerchange");
  assert.equal(reloads, 0);
  assert.equal(updates.get().waiting, true, "this tab runs an older version than the worker");
  updates.accept();
  assert.equal(reloads, 1);
});

test("the first install taking control is not an update", async () => {
  const tab = await ruledTab({ controller: false });
  const first = tab.install();
  first.set("activated");
  tab.b.fire("controllerchange");
  assert.equal(tab.moments.length, 0);
  assert.equal(tab.reloads(), 0);
});

test("a version that fails to take over leaves the running one, with nothing to take", async () => {
  const tab = await ruledTab({ waiting: true });
  const m = tab.moments[0];
  assert.ok(m);
  m.ask();
  m.take(() => true);
  tab.b.waiting?.set("redundant");
  assert.equal(m.pending(), false);
  assert.equal(tab.updates.get().waiting, false, "the card goes: there is nothing to reload into");
  m.take(() => true);
  assert.equal(tab.reloads(), 0);
});

test("an update that arrives during an automatic reload is taken next", async () => {
  const tab = await ruledTab({ waiting: true });
  const m = tab.moments[0];
  assert.ok(m);
  m.take(() => true);
  // A newer version installs while the first takes over and replaces it.
  const newer = tab.install();
  tab.b.waiting?.set("redundant");
  assert.equal(m.pending(), true);
  m.take(() => true);
  assert.deepEqual(newer.messages, [{ type: "SKIP_WAITING" }]);
  newer.set("activating");
  tab.b.fire("controllerchange");
  assert.equal(tab.reloads(), 1);
});

test("countWrites: a write in flight counts until it settles; reads never do", async () => {
  let finish: (() => void) | undefined;
  const target = {
    fetch: ((_input: RequestInfo | URL, init?: RequestInit) =>
      init?.method === "POST"
        ? new Promise<Response>((resolve) => {
            finish = () => resolve(new Response("{}"));
          })
        : Promise.resolve(new Response("{}"))) as typeof fetch,
  };
  const writing = countWrites(target);
  await target.fetch("/api/v1/me");
  assert.equal(writing(), false);
  const sent = target.fetch("/api/v1/sessions", { method: "POST" });
  assert.equal(writing(), true);
  finish?.();
  await sent;
  assert.equal(writing(), false);
  const offline = { fetch: (() => Promise.reject(new Error("offline"))) as typeof fetch };
  const failed = countWrites(offline);
  await assert.rejects(offline.fetch("/api/v1/sessions", { method: "DELETE" }));
  assert.equal(failed(), false, "a write that failed is no longer in flight");
});

test("keyboardInset: Safari's keyboard is what covers the layout viewport; Chrome's resize leaves none", () => {
  const vv = (height: number, scale = 1) => ({ height, scale, addEventListener() {} });
  // iPhone 13: an 844px layout viewport, a 336px keyboard over it.
  assert.equal(keyboardInset(844, vv(508)), 336);
  // Chrome with interactive-widget=resizes-content: the layout viewport shrank with it.
  assert.equal(keyboardInset(508, vv(508)), 0);
  // The toolbar sliding as the page scrolls is not a keyboard.
  assert.equal(keyboardInset(844, vv(810)), 0);
  // Pinch-zoomed: the visual viewport is smaller for another reason.
  assert.equal(keyboardInset(844, vv(300, 2)), 0);
  assert.equal(keyboardInset(844, null), 0);
});

test("installViewport writes the keyboard's height to the root and undoes Safari's pan", () => {
  const handlers: (() => void)[] = [];
  const vv = {
    height: 844,
    scale: 1,
    addEventListener: (_: string, fn: () => void) => handlers.push(fn),
  };
  const props: Record<string, string> = {};
  const dataset: Record<string, string | undefined> = {};
  const scrolls: number[][] = [];
  installViewport({
    innerHeight: 844,
    visualViewport: vv,
    document: {
      documentElement: { style: { setProperty: (n, v) => (props[n] = v) }, dataset },
    },
    scrollTo: (x, y) => scrolls.push([x, y]),
  });
  assert.equal(props["--humagen-keyboard"], "0px");
  assert.equal("keyboard" in dataset, false);
  vv.height = 508;
  for (const fn of handlers) fn();
  assert.equal(props["--humagen-keyboard"], "336px");
  assert.equal(dataset.keyboard, "");
  assert.deepEqual(scrolls.at(-1), [0, 0]);
  scrolls.length = 0;
  vv.height = 844;
  for (const fn of handlers) fn();
  assert.equal(props["--humagen-keyboard"], "0px");
  assert.equal("keyboard" in dataset, false);
  assert.deepEqual(scrolls, [[0, 0]], "the pan Safari leaves after the keyboard closes is undone");
});

test("standaloneHeight: installed on an iPhone, the app fills the screen, not Safari's short viewport", () => {
  // iPhone 15 Pro Max: a 932pt screen, 59pt of it the status bar Safari leaves out.
  const screen = { width: 430, height: 932 };
  assert.equal(standaloneHeight({ width: 430, height: 873 }, screen), 932);
  // On its side, the screen's short side is the height.
  assert.equal(standaloneHeight({ width: 932, height: 380 }, screen), 430);
  // Where Safari already gets it right, nothing changes.
  assert.equal(standaloneHeight({ width: 430, height: 932 }, screen), null);
});

test("installViewport fills the screen on an iPhone home screen, and hands back to 100dvh for the keyboard", () => {
  const handlers: (() => void)[] = [];
  const vv = {
    height: 873,
    scale: 1,
    addEventListener: (_: string, fn: () => void) => handlers.push(fn),
  };
  const props: Record<string, string> = {};
  const win = {
    innerHeight: 873,
    innerWidth: 430,
    screen: { width: 430, height: 932 },
    navigator: {
      userAgent: "Mozilla/5.0 (iPhone; CPU iPhone OS 26_0 like Mac OS X)",
      standalone: true,
    },
    visualViewport: vv,
    document: {
      documentElement: {
        style: { setProperty: (n: string, v: string) => (props[n] = v) },
        dataset: {},
      },
    },
    scrollTo: () => {},
  };
  installViewport(win);
  assert.equal(props["--humagen-app-height"], "932px");
  vv.height = 537;
  for (const fn of handlers) fn();
  assert.equal(props["--humagen-app-height"], "100dvh");
  // In a Safari tab the height is never touched.
  installViewport({ ...win, navigator: { ...win.navigator, standalone: false } });
  assert.equal(props["--humagen-app-height"], "100dvh");
});

test("the installed app's status bar follows the theme the person picked", () => {
  const meta = () => {
    const m = { content: "", setAttribute: (_: string, v: string) => (m.content = v) };
    return m;
  };
  const metas = [meta(), meta()];
  const asked: string[] = [];
  const doc = {
    querySelectorAll: (selector: string) => {
      asked.push(selector);
      return metas;
    },
  };
  syncThemeColor(doc, "light");
  assert.deepEqual(
    asked,
    ['meta[name="theme-color"][media]'],
    "branding's single color is left alone",
  );
  assert.deepEqual(
    metas.map((m) => m.content),
    [THEME_COLORS.light, THEME_COLORS.light],
  );
  syncThemeColor(doc, "dark");
  assert.deepEqual(
    metas.map((m) => m.content),
    [THEME_COLORS.dark, THEME_COLORS.dark],
  );
});
