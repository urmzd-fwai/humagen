import assert from "node:assert/strict";
import { afterEach, test } from "node:test";
import { defaultCopy } from "@humagen/components";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import type { Me, Preferences, ThreadSummary } from "./api.ts";
import { stubFetch } from "./dom.ts";
import { unreadPrefs } from "./preferences.ts";
import { recentDay, Sidebar } from "./Sidebar.tsx";
import type { Alert } from "./sessionCenter.ts";

let net: ReturnType<typeof stubFetch> | undefined;
afterEach(() => {
  cleanup();
  net?.restore();
  net = undefined;
});

const prefs: Preferences = { ...unreadPrefs, display_name: "Ada", pinned: [] };
const me: Me = {
  principal: { subject: "ada", tenant: "acme", kind: "user", name: "Ada", roles: ["member"] },
  permissions: ["runs:read", "runs:write", "projects:read", "alerts:read"],
};

// Local calendar days, so the test holds in any time zone and at any hour.
const now = new Date();
const startToday = new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime();
const at = (ms: number) => new Date(ms).toISOString();
const newest = at(Math.max(startToday + 2000, now.getTime() - 1000));
const earlierToday = at(startToday + 1000);
const yesterday = at(new Date(now.getFullYear(), now.getMonth(), now.getDate() - 1, 12).getTime());
const lastWeek = at(new Date(now.getFullYear(), now.getMonth(), now.getDate() - 6, 12).getTime());

function session(
  id: string,
  title: string,
  updated_at: string,
  over: Partial<ThreadSummary> = {},
): ThreadSummary {
  return {
    id,
    title,
    named: true,
    origin: "api",
    channel: "general",
    agents: ["lead"],
    people: ["ada"],
    visibility: "private",
    messages: 1,
    turns: 1,
    branches: 0,
    active: 0,
    failed: 0,
    created_at: lastWeek,
    updated_at,
    ...over,
  };
}

test("a day is Today, Yesterday or Earlier by the reader's own calendar", () => {
  assert.equal(recentDay(newest, now), "today");
  assert.equal(recentDay(earlierToday, now), "today");
  assert.equal(recentDay(yesterday, now), "yesterday");
  assert.equal(recentDay(lastWeek, now), "earlier");
});

/** Sessions open filed under their projects; the list by day is a choice in the filter. */
const byDay = async () => {
  fireEvent.click(await screen.findByRole("button", { name: "Filter conversations" }));
  const panel = within(await screen.findByRole("dialog", { name: "Filter conversations" }));
  const disclosure = panel.getByRole("button", { name: /^View / });
  fireEvent.click(disclosure);
  fireEvent.click(
    within(panel.getByRole("group", { name: "View" })).getByRole("button", { name: "By day" }),
  );
  fireEvent.keyDown(disclosure, { key: "Escape" });
};

test("Recents selects a shift range, confirms deletion, and retains only refusals", async () => {
  const rows = [
    session("s_first", "First session", newest),
    session("s_middle", "Middle session", earlierToday),
    session("s_last", "Last session", yesterday),
  ];
  net = stubFetch({
    "GET /api/v1/marks": () => ({ archived: [], read: {}, tips: [] }),
    "GET /api/v1/sessions": () => ({
      sessions: rows.map((t) => ({
        id: t.id,
        parent: `console://${t.id}`,
        agent: "lead",
        project: "",
        status: "done",
        updated_at: t.updated_at,
        conversation: t,
      })),
      next: "",
    }),
    "POST /api/v1/sessions/s_first/archive": () => ({}),
    "POST /api/v1/sessions/s_middle/archive": () =>
      new Response(JSON.stringify({ error: "Only the owner can request deletion." }), {
        status: 403,
      }),
    "POST /api/v1/sessions/s_last/archive": () => ({}),
  });
  const opened: unknown[] = [];
  render(
    <Sidebar
      open
      sessionMode
      onToggle={() => {}}
      route={{ page: "new" }}
      go={(route) => opened.push(route)}
      me={me}
      prefs={prefs}
      can={(p) => me.permissions.includes(p)}
      threads={[]}
      pinned={[]}
      onPin={async () => {}}
      inboxCount={0}
      live
      onSignOut={() => {}}
    />,
  );
  fireEvent.click(await screen.findByRole("link", { name: /First session/ }), { shiftKey: true });
  fireEvent.click(screen.getByRole("link", { name: /Last session/ }), { shiftKey: true });
  const bulk = await screen.findByRole("toolbar", { name: "Session selection" });
  assert.ok(within(bulk).getByText("3 selected"));
  assert.deepEqual(opened, []);
  fireEvent.click(within(bulk).getByRole("button", { name: "More selection actions" }));
  fireEvent.click(await screen.findByRole("menuitem", { name: "Request Deletion for 3" }));
  const dialog = screen.getByRole("dialog", { name: "Request Deletion for 3" });
  assert.equal(net.seen.filter((r) => r.method === "POST").length, 0);
  fireEvent.click(within(dialog).getByRole("button", { name: "Request Deletion" }));
  await waitFor(() => assert.ok(within(bulk).getByText("1 selected")));
  assert.ok(screen.getByText("Requested deletion for 2."));
  assert.ok(screen.getByText(/Only the owner can request deletion/));
  assert.equal(screen.queryByRole("link", { name: /First session/ }), null);
  assert.ok(
    (screen.getByRole("checkbox", { name: "Select Middle session" }) as HTMLInputElement).checked,
  );
  assert.deepEqual(
    net.seen.filter((r) => r.method === "POST").map((r) => r.body),
    [{ delete_now: true }, { delete_now: true }, { delete_now: true }],
  );
});

test("Recents is one list by day, today under no heading, then Yesterday and Earlier, newest first, each session once, no alert-only sessions", async () => {
  const research = session("s_research", "@lead Have your researcher check", newest);
  const smoke = session("s_smoke", "Say hello for the smoke test.", earlierToday);
  const deploy = session("s_deploy", "Why did the deploy fail", yesterday);
  const quarter = session("s_quarter", "Summarize the quarter", lastWeek);
  // A session opened only to hold an alert: nothing was asked in it.
  const health = session("s_health", "Agent health: code-reviewer", newest, {
    messages: 0,
    turns: 0,
  });
  net = stubFetch({
    "GET /api/v1/marks": () => ({ archived: [], read: {}, tips: [] }),
    // The page repeats a session, as two pages can when it moves between them.
    "GET /api/v1/sessions": () => ({
      sessions: [deploy, research, health, smoke, research, quarter].map((t) => ({
        id: t.id,
        parent: `console://${t.id}`,
        agent: "lead",
        project: "",
        title: t.title,
        status: "done",
        updated_at: t.updated_at,
        conversation: t,
      })),
      next: "",
    }),
  });
  // An open alert on yesterday's session marks it; it does not lift it above today.
  const alert = {
    id: "al-1",
    title: "deploy needs you",
    session: "s_deploy",
    state: "open",
    priority: "urgent",
    at: newest,
  } as unknown as Alert;
  render(
    <Sidebar
      open
      sessionMode
      onToggle={() => {}}
      route={{ page: "new" }}
      go={() => {}}
      me={me}
      prefs={prefs}
      can={(p) => me.permissions.includes(p)}
      threads={[research, smoke]}
      projects={[]}
      pinned={[]}
      onPin={async () => {}}
      inboxCount={0}
      live
      onSignOut={() => {}}
      sessionAlerts={[alert]}
    />,
  );
  await byDay();
  const list = within(await screen.findByRole("list", { name: defaultCopy.sidebar.recents }));
  await list.findByText("Summarize the quarter");
  const groups = list.getAllByTestId("recents-group");
  assert.deepEqual(
    groups.map((g) => [
      g.getAttribute("data-day"),
      g.querySelector("p")?.textContent,
      [...g.querySelectorAll("li [data-title], li button")]
        .map((b) => b.getAttribute("aria-label") ?? b.textContent ?? "")
        .filter((t) => /researcher|smoke|deploy|quarter/i.test(t))
        .map(
          (t) =>
            t.match(
              /@lead Have your researcher check|Say hello for the smoke test\.|Why did the deploy fail|Summarize the quarter/,
            )?.[0],
        )
        .filter((t, i, all) => t && all.indexOf(t) === i),
    ]),
    [
      [
        "today",
        // Recents already says these are the newest, so today takes no heading.
        undefined,
        ["@lead Have your researcher check", "Say hello for the smoke test."],
      ],
      ["yesterday", defaultCopy.history.yesterday, ["Why did the deploy fail"]],
      ["earlier", defaultCopy.sidebar.earlier, ["Summarize the quarter"]],
    ],
  );
  for (const title of ["@lead Have your researcher check", "Say hello for the smoke test."])
    assert.equal(list.getAllByText(title).length, 1, `${title} is listed once`);
  assert.equal(
    list.queryAllByText("Agent health: code-reviewer").length,
    0,
    "alerts are under Alerts",
  );
});

test("a new session shows its placeholder title at once, then its generated title, with nothing spinning in the title", async () => {
  const placeholder = "Write four short sentences about the…";
  const generated = "Sea and harbour sentences";
  let title = placeholder;
  let source: ThreadSummary["title_source"] = "placeholder";
  const row = () => session("s_sea", title, newest, { title_source: source, active: 1 });
  net = stubFetch({
    "GET /api/v1/marks": () => ({ archived: [], read: {}, tips: [] }),
    "GET /api/v1/sessions": () => ({
      sessions: [row()].map((t) => ({
        id: t.id,
        parent: `console://${t.id}`,
        agent: "lead",
        project: "",
        title: t.title,
        status: "working",
        updated_at: t.updated_at,
        conversation: t,
      })),
      next: "",
    }),
  });
  const sidebar = (threads: ThreadSummary[]) => (
    <Sidebar
      open
      sessionMode
      onToggle={() => {}}
      route={{ page: "new" }}
      go={() => {}}
      me={me}
      prefs={prefs}
      can={(p) => me.permissions.includes(p)}
      threads={threads}
      projects={[]}
      pinned={[]}
      onPin={async () => {}}
      inboxCount={0}
      live
      onSignOut={() => {}}
      sessionAlerts={[]}
    />
  );
  const view = render(sidebar([row()]));
  const list = within(await screen.findByRole("list", { name: defaultCopy.sidebar.recents }));
  // The placeholder is the title itself, whole: no spinner and no loading words beside it.
  const shown = await list.findByText(placeholder);
  assert.equal(shown.textContent, placeholder);
  assert.equal(shown.querySelector("svg, [role='progressbar'], [aria-busy='true']"), null);
  assert.equal(list.queryByText(generated), null);
  // The generated title is kept; the thread's notice reads the list again.
  title = generated;
  source = "generated";
  view.rerender(sidebar([row()]));
  const named = await list.findByText(generated);
  assert.equal(named.textContent, generated);
  assert.equal(list.queryByText(placeholder), null, "the placeholder is replaced");
  assert.equal(list.getAllByText(generated).length, 1, "listed once");
});

test("an agent's session under a listed one is shown as that row, not as a second with its title", async () => {
  const asked = session("s_asked", "Is MD5 fine for passwords?", yesterday, { agents: [] });
  // The agent that answered works in a session of its own, under the one the person started.
  const answering = session("s_answering", "Is MD5 fine for passwords?", newest);
  net = stubFetch({
    "GET /api/v1/marks": () => ({ archived: [], read: {}, tips: [] }),
    "PUT /api/v1/marks/read/s_answering": () => undefined,
    "GET /api/v1/sessions": () => ({
      sessions: [
        {
          id: asked.id,
          parent: "console://ada",
          agent: "humagen",
          project: "",
          title: asked.title,
          status: "done",
          updated_at: asked.updated_at,
          conversation: asked,
        },
      ],
      next: "",
    }),
    "GET /api/v1/sessions/s_answering": () => ({ id: "s_answering", parent: "s_asked" }),
    "GET /api/v1/sessions/s_asked": () => ({ id: "s_asked", parent: "console://ada" }),
  });
  render(
    <Sidebar
      open
      sessionMode
      onToggle={() => {}}
      route={{ page: "conversation", id: "s_answering" }}
      go={() => {}}
      me={me}
      prefs={prefs}
      can={(p) => me.permissions.includes(p)}
      threads={[answering, asked]}
      projects={[]}
      pinned={[]}
      onPin={async () => {}}
      inboxCount={0}
      live
      onSignOut={() => {}}
      sessionAlerts={[]}
    />,
  );
  await byDay();
  const list = within(await screen.findByRole("list", { name: defaultCopy.sidebar.recents }));
  const row = await list.findByRole("link", { current: "page" });
  assert.match(row.textContent ?? "", /Is MD5 fine for passwords\?/);
  assert.equal(list.getAllByText("Is MD5 fine for passwords?").length, 1, "listed once");
});

test("Sessions lists newest first; an alert marks its row without moving it; alert-only sessions are left out", async () => {
  const { SessionsPage } = await import("./SessionsPage.tsx");
  const rows = [
    session("s_old", "Why did the deploy fail", yesterday),
    session("s_new", "In one line: is MD5 acceptable", newest),
    session("s_health", "Agent health: code-reviewer", newest, { messages: 0, turns: 0 }),
  ];
  net = stubFetch({
    "GET /api/v1/sessions": () => ({
      sessions: rows.map((t) => ({
        id: t.id,
        parent: `console://${t.id}`,
        agent: "lead",
        project: "",
        title: t.title,
        status: "done",
        updated_at: t.updated_at,
        conversation: t,
      })),
      next: "",
    }),
  });
  const alerts = [
    {
      id: "al-1",
      title: "deploy needs you",
      session: "s_old",
      state: "open",
      priority: "urgent",
      at: newest,
    },
    {
      id: "al-2",
      title: "code-reviewer needs review",
      session: "s_health",
      state: "open",
      priority: "normal",
      at: newest,
    },
  ] as unknown as Alert[];
  render(<SessionsPage route={{ page: "sessions" }} go={() => {}} alerts={alerts} tick={0} />);
  await screen.findByRole("link", { name: /In one line: is MD5 acceptable/ });
  const titles = screen
    .getAllByRole("link")
    .map((a) => a.textContent ?? "")
    .filter((t) => /MD5|deploy|Agent health/.test(t));
  // The title is the whole first cell; the alert's priority is with how the session stands.
  assert.deepEqual(titles, ["In one line: is MD5 acceptable", "Why did the deploy fail"]);
  const deploy = screen.getByRole("link", { name: /Why did the deploy fail/ }).closest("tr");
  assert.match(deploy?.textContent ?? "", /Urgent/, "the alert still marks its row");
  assert.match(
    deploy?.querySelector("[data-status-cell]")?.textContent ?? "",
    /Urgent/,
    "in the Status column",
  );
});

test("an open session is marked read when it is first listed with a newer answer, and not again for the time it was opened at", async () => {
  const marked: string[] = [];
  net = stubFetch({
    "GET /api/v1/marks": () => ({ archived: [], read: {}, tips: [] }),
    "GET /api/v1/sessions": () => ({ sessions: [], next: "" }),
    "PATCH /api/v1/sessions/s_old/marks": () => {
      marked.push("s_old");
      return { archived: [], read: {}, tips: [] };
    },
    "PATCH /api/v1/sessions/s_quiet/marks": () => {
      marked.push("s_quiet");
      return { archived: [], read: {}, tips: [] };
    },
  });
  const sidebar = (id: string, threads: ThreadSummary[]) => (
    <Sidebar
      open
      sessionMode
      changes={0}
      onToggle={() => {}}
      route={{ page: "conversation", id }}
      go={() => {}}
      me={me}
      prefs={prefs}
      can={(p) => me.permissions.includes(p)}
      threads={threads}
      projects={[]}
      pinned={[]}
      onPin={async () => {}}
      inboxCount={0}
      live
      onSignOut={() => {}}
      sessionAlerts={[]}
    />
  );
  const settle = () => new Promise((done) => setTimeout(done, 20));
  // An older session, on no page of the list yet: opening it reads it.
  const view = render(sidebar("s_old", []));
  await settle();
  assert.deepEqual(marked, ["s_old"]);
  // An agent answers: the session is listed for the first time, newer than when it was opened.
  view.rerender(sidebar("s_old", [session("s_old", "Old", at(Date.now() + 5000), { agents: [] })]));
  await settle();
  assert.deepEqual(marked, ["s_old", "s_old"], "the answer on screen is read");

  // Listed for the first time at the time it already had when opened: nothing new to read.
  view.rerender(sidebar("s_quiet", []));
  await settle();
  view.rerender(sidebar("s_quiet", [session("s_quiet", "Quiet", lastWeek, { agents: [] })]));
  await settle();
  assert.deepEqual(marked, ["s_old", "s_old", "s_quiet"]);
  view.unmount();
  await new Promise((done) => setTimeout(done, 600));
});

test("Recents reads again only the sessions the news names, and its first page only when it may have missed some", async () => {
  const row = (id: string, title: string, updated_at: string, status = "done") => ({
    id,
    parent: "console:p",
    agent: "lead",
    project: "",
    title,
    status,
    updated_at,
    conversation: session(id, title, updated_at),
  });
  const pages: string[] = [];
  const named: string[][] = [];
  net = stubFetch({
    "GET /api/v1/marks": () => ({ archived: [], read: {}, tips: [] }),
    "GET /api/v1/sessions": (_body, q) => {
      if (q.has("id")) {
        named.push(q.getAll("id"));
        assert.equal(q.get("roots"), "true", "read with the list's own filters");
        assert.equal(q.get("mine"), "true", "read with the list's own filters");
        assert.equal(q.get("include_shared"), "true");
        // s_gone is no longer readable.
        return {
          sessions: [
            row("s_kept", "Kept, renamed", newest, "working"),
            row("s_new", "Newly started", newest, "working"),
          ],
          next: "",
        };
      }
      pages.push(q.toString());
      return {
        sessions: [
          row("s_kept", "Kept", earlierToday),
          row("s_gone", "Gone", earlierToday),
          row("s_other", "Untouched", yesterday),
        ],
        next: "",
      };
    },
  });
  const sidebar = (news: { seq: number; sessions: string[]; whole: boolean }) => (
    <Sidebar
      open
      sessionMode
      changes={news}
      onToggle={() => {}}
      route={{ page: "sessions" }}
      go={() => {}}
      me={me}
      prefs={prefs}
      can={(p) => me.permissions.includes(p)}
      threads={[]}
      projects={[]}
      pinned={[]}
      onPin={async () => {}}
      inboxCount={0}
      live
      onSignOut={() => {}}
      sessionAlerts={[]}
    />
  );
  const view = render(sidebar({ seq: 0, sessions: [], whole: false }));
  await screen.findByRole("link", { name: /Gone/ });
  assert.equal(pages.length, 1);
  view.rerender(sidebar({ seq: 1, sessions: ["s_kept", "s_gone", "s_new"], whole: false }));
  await screen.findByRole("link", { name: /Newly started/ });
  await screen.findByRole("link", { name: /Kept, renamed/ });
  assert.equal(screen.queryByRole("link", { name: /Gone/ }), null, "a session not sent leaves");
  assert.ok(screen.getByRole("link", { name: /Untouched/ }), "a session not named stays");
  assert.deepEqual(named, [["s_kept", "s_gone", "s_new"]]);
  assert.equal(pages.length, 1, "the first page is not read again for named sessions");
  // News that the list may have missed some reads its first page again.
  view.rerender(sidebar({ seq: 2, sessions: [], whole: true }));
  await waitFor(() => assert.equal(pages.length, 2));
  assert.equal(named.length, 1);
  view.unmount();
});

test("Recent includes readable GitHub reviews beside Slack on load and when news arrives", async () => {
  const review = (id: string, title: string, source: "github" | "slack") => ({
    id,
    parent: source === "github" ? "github://sample/library/pull/24" : "slack://demo/events/123",
    agent: "lead",
    project: "",
    title,
    status: "done",
    updated_at: newest,
    conversation: session(id, title, newest, {
      origin: source,
      source,
      people: source === "github" ? [] : ["ada"],
    }),
  });
  const slack = review("s_slack", "Plan the library event", "slack");
  const github = review("s_review", "Review the accessibility fix", "github");
  net = stubFetch({
    "GET /api/v1/marks": () => ({ archived: [], read: {}, tips: [] }),
    "GET /api/v1/sessions": (_body, q) => {
      const rows = q.has("id")
        ? [{ ...github, conversation: { ...github.conversation, title: "Review updated" } }]
        : [slack, github];
      return {
        sessions:
          q.get("include_shared") !== "true" ? rows.filter((s) => s.id === "s_slack") : rows,
        next: "",
      };
    },
  });
  const sidebar = (news: { seq: number; sessions: string[]; whole: boolean }) => (
    <Sidebar
      open
      sessionMode
      changes={news}
      onToggle={() => {}}
      route={{ page: "sessions" }}
      go={() => {}}
      me={me}
      prefs={prefs}
      can={(p) => me.permissions.includes(p)}
      threads={[]}
      projects={[]}
      pinned={[]}
      onPin={async () => {}}
      inboxCount={0}
      live
      onSignOut={() => {}}
      sessionAlerts={[]}
    />
  );

  const view = render(sidebar({ seq: 0, sessions: [], whole: false }));
  await screen.findByRole("link", { name: /Plan the library event.*Slack/ });
  const pr = screen.getByRole("link", { name: /Review the accessibility fix.*GitHub/ });
  assert.equal(pr.getAttribute("href"), "/messages/s_review");
  view.rerender(sidebar({ seq: 1, sessions: ["s_review"], whole: false }));
  await screen.findByRole("link", { name: /Review updated.*GitHub/ });
  assert.equal(screen.queryByRole("link", { name: /Review the accessibility fix/ }), null);
  assert.ok(screen.getByRole("link", { name: /Plan the library event.*Slack/ }));
});
