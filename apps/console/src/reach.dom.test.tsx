import assert from "node:assert/strict";
import { afterEach, test } from "node:test";
import { defaultCopy } from "@humagen/components";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import type { NativeNotification } from "../../../packages/client/src/generated/types.ts";
import { AlertsPage } from "./AlertsPage.tsx";
import type { Preferences } from "./api.ts";
import { useBrowserNotifications, useBrowserZone } from "./browserReach.ts";
import { DirectoryPage } from "./Directory.tsx";
import { stubFetch } from "./dom.ts";
import type { PlatformMessage, Transport } from "./mail.ts";
import { NotificationsPage } from "./Notifications.tsx";
import { PersonalPreferences } from "./PersonalPreferences.tsx";
import type { PrefsRead } from "./preferences.ts";
import { href, type Route } from "./route.ts";

// The loader runs this file in a process of its own (reach.test.ts); a hook
// still acts only on what this file set up.
let net: ReturnType<typeof stubFetch> | undefined;
const undo: (() => void)[] = [];
afterEach(() => {
  if (!net && undo.length === 0) return;
  cleanup();
  net?.restore();
  net = undefined;
  for (const put of undo.splice(0)) put();
  localStorage.clear();
});

const copy = defaultCopy.personalPreferences;
const at = "2026-12-09T10:00:00Z";

/** A browser's Notification, as a test sets its permission and sees what was shown. */
function browser(permission: NotificationPermission, answer: NotificationPermission = permission) {
  const shown: { title: string; body?: string; tag?: string; click: () => void }[] = [];
  const g = globalThis as { Notification?: unknown };
  const real = g.Notification;
  class Shown {
    static permission = permission;
    static requestPermission = async () => {
      Shown.permission = answer;
      return answer;
    };
    onclick: (() => void) | null = null;
    constructor(title: string, options: NotificationOptions = {}) {
      shown.push({ title, body: options.body, tag: options.tag, click: () => this.onclick?.() });
    }
    close() {}
  }
  g.Notification = Shown;
  undo.push(() => {
    g.Notification = real;
  });
  return shown;
}

/** Whether the console is in the background: its tab hidden, or its window not focused. */
function away(yes: boolean) {
  const real = document.hasFocus.bind(document);
  document.hasFocus = () => !yes;
  undo.push(() => {
    document.hasFocus = real;
  });
}

const personal = (over: Record<string, unknown> = {}) => ({
  briefing: "",
  notifications: {},
  quiet_start: "",
  quiet_end: "",
  timezone: "UTC",
  remember: false,
  use_personal_memory_in_projects: false,
  ...over,
});
const profile = (over: Partial<Preferences> = {}): Preferences => ({
  display_name: "Ada",
  theme: "system",
  accent: "purple",
  has_photo: false,
  photo_version: 0,
  pinned: [],
  muted: [],
  ...over,
});

function settings(prefs: Preferences) {
  net = stubFetch({
    "GET /api/v1/me": () => ({
      principal: { kind: "user", subject: "ada", tenant: "acme", roles: ["member"] },
      permissions: ["runs:read"],
    }),
    "GET /api/v1/preferences": () => prefs,
    "PATCH /api/v1/preferences": (body) => ({ ...prefs, ...(body as object) }),
  });
  render(<PersonalPreferences section="notifications" />);
}

test("Notifications shows a new person's defaults, with approvals and questions beside the priorities", async () => {
  settings(
    profile({
      timezone_set: true,
      personal: personal({
        timezone: "Europe/Paris",
        notifications: {
          urgent: "immediate",
          normal: "digest",
          approval: "immediate",
          clarification: "immediate",
        },
      }),
    }),
  );
  const mode = async (label: string) =>
    ((await screen.findByLabelText(label)) as HTMLSelectElement).value;
  assert.equal(await mode(copy.priorities.urgent), "immediate");
  assert.equal(await mode(copy.priorities.normal), "digest");
  assert.equal(await mode(copy.priorities.low), "off");
  assert.equal(await mode(copy.events.approval), "immediate");
  assert.equal(await mode(copy.events.clarification), "immediate");
  // The saved zone, not this browser's.
  assert.equal((screen.getByLabelText(copy.timezone) as HTMLInputElement).value, "Europe/Paris");
});

test("Notifications lists the muted kinds of suggestion, and Turn On saves at once", async () => {
  settings(profile({ timezone_set: true, muted_suggestions: ["agent.unused", "agent.flagged"] }));
  const list = await screen.findByRole("region", { name: defaultCopy.suggestions.mutedTitle });
  const rows = within(list).getAllByRole("listitem");
  assert.deepEqual(
    rows.map((r) => r.firstChild?.textContent),
    ["Unused agents", "Flagged answers"],
  );
  fireEvent.click(within(rows[0] as HTMLElement).getByRole("button", { name: "Turn On" }));
  await waitFor(() =>
    assert.ok(
      net?.seen.some(
        (r) =>
          r.method === "PATCH" &&
          JSON.stringify((r.body as { unmute_suggestions?: string[] }).unmute_suggestions) ===
            JSON.stringify(["agent.unused"]),
      ),
    ),
  );
});

test("Notifications draws no muted list while nothing is muted", async () => {
  settings(profile({ timezone_set: true }));
  await screen.findByLabelText(copy.timezone);
  assert.equal(screen.queryByRole("region", { name: defaultCopy.suggestions.mutedTitle }), null);
});

test("a zone saved as UTC stays UTC; only a zone never saved starts from the browser's", async () => {
  settings(profile({ timezone_set: true, personal: personal() }));
  const field = (await screen.findByLabelText(copy.timezone)) as HTMLInputElement;
  assert.equal(field.value, "UTC");
  cleanup();
  net?.restore();
  settings(profile({ personal: personal() }));
  const fresh = (await screen.findByLabelText(copy.timezone)) as HTMLInputElement;
  assert.equal(fresh.value, Intl.DateTimeFormat().resolvedOptions().timeZone);
});

test("Browser notifications ask the browser when turned on, and are kept on this device alone", async () => {
  browser("default", "granted");
  settings(profile({ personal: personal() }));
  const toggle = await screen.findByRole("switch", { name: copy.browser });
  assert.equal(toggle.getAttribute("aria-checked"), "false");
  fireEvent.click(toggle);
  await waitFor(() => assert.equal(toggle.getAttribute("aria-checked"), "true"));
  assert.equal(localStorage.getItem("humagen:browser-notifications"), "on");
  fireEvent.click(toggle);
  await waitFor(() => assert.equal(toggle.getAttribute("aria-checked"), "false"));
  assert.equal(localStorage.getItem("humagen:browser-notifications"), null);
  assert.ok(!net?.seen.some((r) => r.method === "PATCH"), "nothing is saved with the preferences");
});

test("a browser that blocks notifications says so, and its switch cannot be turned", async () => {
  browser("denied");
  settings(profile({ personal: personal() }));
  const toggle = (await screen.findByRole("switch", { name: copy.browser })) as HTMLButtonElement;
  assert.equal(toggle.disabled, true);
  assert.ok(screen.getByText(copy.browserBlocked));
});

const delivery = (id: string, subjects: string[]): NativeNotification => ({
  id,
  mode: subjects.length > 1 ? "digest" : "immediate",
  at,
  items: subjects.map((subject, i) => ({ inbox: `${id}-m${i}`, kind: "result", subject, at })),
});

function Deliveries(props: {
  rows: NativeNotification[];
  loading: boolean;
  onOpen: (row: NativeNotification) => void;
}) {
  useBrowserNotifications(props.rows, props.loading, "Humagen", props.onOpen);
  return null;
}

test("a delivery that arrives while Humagen is in the background is shown by the browser, once", () => {
  const shown = browser("granted");
  localStorage.setItem("humagen:browser-notifications", "on");
  away(true);
  const opened: string[] = [];
  const onOpen = (row: NativeNotification) => opened.push(row.id);
  const waiting = delivery("d1", ["Waiting since before"]);
  const { rerender } = render(<Deliveries rows={[]} loading onOpen={onOpen} />);
  // What was waiting when the console opened is not shown again.
  rerender(<Deliveries rows={[waiting]} loading={false} onOpen={onOpen} />);
  assert.equal(shown.length, 0);
  const result = delivery("d2", ["Launch plan published"]);
  const digest = delivery("d3", ["One", "Two", "Three"]);
  rerender(<Deliveries rows={[waiting, result, digest]} loading={false} onOpen={onOpen} />);
  assert.deepEqual(
    shown.map(({ title, body, tag }) => ({ title, body, tag })),
    [
      { title: "Humagen", body: "Launch plan published", tag: "d2" },
      { title: "Humagen", body: copy.browserUpdates(3), tag: "d3" },
    ],
  );
  shown[0]?.click();
  assert.deepEqual(opened, ["d2"]);
  // The same deliveries read again are not shown again.
  rerender(<Deliveries rows={[waiting, result, digest]} loading={false} onOpen={onOpen} />);
  assert.equal(shown.length, 2);
});

test("nothing is shown while the person is looking, or when they have not turned it on", () => {
  const shown = browser("granted");
  const { rerender } = render(<Deliveries rows={[]} loading={false} onOpen={() => {}} />);
  away(false);
  localStorage.setItem("humagen:browser-notifications", "on");
  rerender(
    <Deliveries
      rows={[delivery("d1", ["Seen in the console"])]}
      loading={false}
      onOpen={() => {}}
    />,
  );
  away(true);
  localStorage.removeItem("humagen:browser-notifications");
  rerender(
    <Deliveries
      rows={[delivery("d1", ["Seen in the console"]), delivery("d2", ["Not turned on"])]}
      loading={false}
      onOpen={() => {}}
    />,
  );
  assert.equal(shown.length, 0);
});

function Zone(props: { prefs: Preferences; read: PrefsRead; onSaved: (p: Preferences) => void }) {
  useBrowserZone(props.prefs, props.read, props.onSaved);
  return null;
}

test("the browser's zone is saved once, at first sign-in, and never over a zone that was set", async () => {
  const zone = Intl.DateTimeFormat().resolvedOptions().timeZone;
  const saved: Preferences[] = [];
  net = stubFetch({
    "PATCH /api/v1/preferences": (body) => ({
      ...profile(),
      ...(body as object),
      timezone_set: true,
    }),
  });
  const unread = profile();
  const { rerender } = render(
    <Zone prefs={unread} read="reading" onSaved={(p) => saved.push(p)} />,
  );
  assert.equal(net.seen.length, 0, "nothing is sent before the saved preferences are read");
  rerender(<Zone prefs={unread} read="read" onSaved={(p) => saved.push(p)} />);
  await waitFor(() => assert.equal(saved.length, 1));
  assert.deepEqual(net.seen.find((r) => r.method === "PATCH")?.body, {
    display_name: "Ada",
    theme: "system",
    accent: "purple",
    browser_timezone: zone,
  });
  cleanup();
  net.restore();
  net = stubFetch({});
  render(<Zone prefs={profile({ timezone_set: true })} read="read" onSaved={() => {}} />);
  await act(() => new Promise<void>((done) => setTimeout(done, 10)));
  assert.equal(net.seen.length, 0);
});

const mail = (id: string, subject: string): PlatformMessage => ({
  id,
  subject,
  from: { kind: "agent", name: "lead" },
  at,
  parts: [{ id: "body", type: "text", text: `${subject} body.` }],
  kind: "artifact",
  about: [],
  budgets: {},
  sender: "lead",
  unread: true,
});

/** A mailbox in memory: two unread results, as the platform counts them. */
const mailbox: Transport = {
  list: async () => ({
    messages: [mail("m1", "Launch plan published"), mail("m2", "Mentioned in Pricing")],
    next: null,
    open: 2,
    unread: 2,
    updates: 0,
    inbox: 2,
    hidden: 0,
  }),
  get: async (id) => mail(id, "One"),
  send: async (message) => message,
};

function alerts(route: Extract<Route, { page: "alerts" }>, went: Route[] = []) {
  render(
    <AlertsPage
      route={route}
      go={(to) => went.push(to)}
      canWrite
      onChanged={() => {}}
      tick={0}
      signal={0}
      updates={(tabs, onCounts) => (
        <NotificationsPage
          tabs={tabs}
          onGo={(to) => went.push(to)}
          signal={0}
          onOpen={() => {}}
          onCounts={onCounts}
          via={mailbox}
          viewer="Ada"
        />
      )}
    />,
  );
  return went;
}

test("Alerts > Updates shows the mailbox under Alerts' tabs, with its unread count on its own tab", async () => {
  net = stubFetch({});
  const went = alerts({ page: "alerts", tab: "updates" });
  assert.ok(await screen.findByText("Launch plan published"));
  const tabs = screen.getByRole("tablist", { name: defaultCopy.attention.tabs.label });
  assert.deepEqual(
    within(tabs)
      .getAllByRole("tab")
      .map((t) => [t.textContent?.replace(/\d|,\s/g, ""), t.getAttribute("aria-selected")]),
    [
      ["Alerts", "false"],
      ["Updates", "true"],
      ["Watching", "false"],
    ],
  );
  await waitFor(() =>
    assert.match(within(tabs).getByRole("tab", { name: /^Updates/ }).textContent ?? "", /2/),
  );
  // The rules are the Watching tab beside it; the page keeps its settings link.
  assert.equal(
    screen.queryAllByRole("link", { name: defaultCopy.notifications.alertRules }).length,
    0,
  );
  assert.ok(screen.getAllByRole("link", { name: defaultCopy.notifications.settings }).length > 0);
  // Updates reads no alerts of its own.
  assert.ok(!net.seen.some((r) => r.path.startsWith("/api/v1/alerts")));
  fireEvent.click(within(tabs).getByRole("tab", { name: /^Alerts/ }));
  assert.equal(href(went.at(-1) as Route), "/alerts");
});

test("on the Alerts tab, the Updates tab still says how many are unread, read from the mailbox", async () => {
  net = stubFetch({
    "GET /api/v1/alerts": () => ({ alerts: [] }),
    "GET /api/v1/inbox": () => ({ messages: [], next: null, open: 1, unread: 2, updates: 1 }),
  });
  const went = alerts({ page: "alerts", state: "snoozed" });
  const tab = await screen.findByRole("tab", { name: /^Updates/ });
  await waitFor(() => assert.match(tab.textContent ?? "", /3/));
  assert.ok(net.seen.some((r) => r.path === "/api/v1/inbox?limit=1&view=inbox"));
  // Updates opens on its own, with none of Alerts' filters.
  fireEvent.click(tab);
  assert.deepEqual(went.at(-1), { page: "alerts", tab: "updates" });
});

test("an Updates address for a reader with no mailbox reads the Alerts list in its place", async () => {
  net = stubFetch({ "GET /api/v1/alerts": () => ({ alerts: [] }) });
  render(
    <AlertsPage
      route={{ page: "alerts", tab: "updates" }}
      go={() => {}}
      canWrite
      onChanged={() => {}}
      tick={0}
      signal={0}
    />,
  );
  await waitFor(() => assert.ok(net?.seen.some((r) => r.path.startsWith("/api/v1/alerts"))));
  const tabs = screen.getByRole("tablist", { name: defaultCopy.attention.tabs.label });
  assert.equal(
    within(tabs).getByRole("tab", { selected: true }).textContent?.replace(/\d/g, ""),
    "Alerts",
  );
});

test("People: Waiting lists who signed in holding no role, with the groups that grant one", async () => {
  net = stubFetch({
    "GET /api/v1/people": (_, q) =>
      q.get("view") === "waiting"
        ? {
            people: [],
            next: null,
            waiting: [
              { subject: "okta|fox", name: "Fox Mulder", first_seen: at, seen_at: at },
              { subject: "okta|dana", first_seen: at, seen_at: at },
            ],
            grants: [
              { role: "admin", groups: ["humagen-admins"] },
              { role: "member", groups: ["eng", "sales"] },
              { role: "viewer", groups: [] },
            ],
          }
        : { people: [], next: null },
  });
  const views: (string | undefined)[] = [];
  render(
    <DirectoryPage can={(p) => p === "people:read"} view="waiting" onView={(v) => views.push(v)} />,
  );
  assert.ok(await screen.findByText("Fox Mulder"));
  const w = defaultCopy.directory.waiting;
  assert.ok(screen.getByText(new RegExp(w.id("okta|fox").replace("|", "\\|"))));
  // One who gave no name is named by their person ID.
  assert.ok(screen.getByText("okta|dana"));
  const grants = screen.getByRole("region", { name: w.grants });
  assert.deepEqual(
    within(grants)
      .getAllByRole("listitem")
      .map((li) => li.textContent),
    [w.grant("admin", ["humagen-admins"]), w.grant("member", ["eng", "sales"])],
  );
  const waitingTab = screen.getByRole("tab", { name: /^Waiting/ });
  assert.equal(waitingTab.getAttribute("aria-selected"), "true");
  assert.match(waitingTab.textContent ?? "", /2/);
  fireEvent.click(screen.getByRole("tab", { name: /^People/ }));
  assert.deepEqual(views, [undefined]);
});

test("People: Waiting reads one page at a time, and its tab counts everyone waiting", async () => {
  net = stubFetch({
    "GET /api/v1/people": (_, q) =>
      q.get("before") === "c1"
        ? {
            people: [],
            next: null,
            total: 3,
            waiting: [
              { subject: "okta|walt", name: "Walter Skinner", first_seen: at, seen_at: at },
            ],
            grants: [],
          }
        : {
            people: [],
            next: "c1",
            total: 3,
            waiting: [
              { subject: "okta|fox", name: "Fox Mulder", first_seen: at, seen_at: at },
              { subject: "okta|dana", name: "Dana Scully", first_seen: at, seen_at: at },
            ],
            grants: [],
          },
  });
  render(<DirectoryPage can={(p) => p === "people:read"} view="waiting" onView={() => {}} />);
  assert.ok(await screen.findByText("Fox Mulder"));
  assert.match(screen.getByRole("tab", { name: /^Waiting/ }).textContent ?? "", /3/);
  assert.equal(screen.queryByText("Walter Skinner"), null);
  fireEvent.click(screen.getByRole("button", { name: "Load More" }));
  assert.ok(await screen.findByText("Walter Skinner"));
  assert.ok(screen.getByText("Fox Mulder"));
  assert.equal(screen.queryByRole("button", { name: "Load More" }), null);
  assert.ok(net.seen.some((r) => r.path === "/api/v1/people?view=waiting&before=c1"));
});

test("People: nobody waiting says so, and People stays the list of everyone", async () => {
  net = stubFetch({
    "GET /api/v1/people": (_, q) =>
      q.get("view") === "waiting"
        ? { people: [], next: null, waiting: [], grants: [] }
        : { people: [], next: null },
  });
  render(<DirectoryPage can={(p) => p === "people:read"} view="waiting" onView={() => {}} />);
  assert.ok(await screen.findByText(defaultCopy.directory.waiting.empty));
});
