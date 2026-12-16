import assert from "node:assert/strict";
import { afterEach, test } from "node:test";
import { defaultCopy } from "@humagen/components";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { ALERTS_SHOWN, AlertsPage } from "./AlertsPage.tsx";
import { ItemCard } from "./cards.tsx";
import { sessionGroups } from "./conversationList.ts";
import { stubFetch } from "./dom.ts";
import { unreadPrefs } from "./preferences.ts";
import { HomeStarted, useSessionAttention } from "./SessionCenter.tsx";
import { SessionsPage } from "./SessionsPage.tsx";
import { Sidebar } from "./Sidebar.tsx";
import type { AgentSessionSummary, Alert } from "./sessionCenter.ts";

let net: ReturnType<typeof stubFetch> | undefined;
afterEach(() => {
  cleanup();
  net?.restore();
  net = undefined;
});
const now = new Date().toISOString();
const session = (id: string, parent = "console:p"): AgentSessionSummary => ({
  id,
  parent,
  agent: "reviewer",
  project: "Personal",
  title: `Work ${id}`,
  status: "working",
  updated_at: now,
  conversation: {
    id,
    title: `Work ${id}`,
    named: true,
    origin: "api",
    project: "Personal",
    channel: "",
    agents: ["reviewer"],
    people: ["ada"],
    visibility: "private",
    messages: 1,
    turns: 1,
    branches: 0,
    waiting_on_you: false,
    active: 1,
    waiting: 0,
    failed: 0,
    created_at: now,
    updated_at: now,
    last_agent: true,
    last_by: "reviewer",
    last: "Working",
  },
});
const alert = (
  id: string,
  priority: Alert["priority"] = "normal",
  state: Alert["state"] = "open",
): Alert => ({
  id,
  priority,
  state,
  session: "s_root",
  message: "msg1",
  title: `Alert ${id}`,
  rule: "",
  kind: "run_failed",
  severity: "warning",
  at: now,
});
test("Home keeps the composer clear with no decisions", async () => {
  const asked: string[] = [];
  net = stubFetch({
    "GET /api/v1/sessions": () => ({ sessions: [session("s_root")], next: "" }),
    "GET /api/v1/artifacts": () => {
      asked.push("artifacts");
      return { artifacts: [], next: null };
    },
  });
  let has: boolean | undefined;
  const { container } = render(
    <HomeStarted
      onHasSessions={(h) => {
        has = h;
      }}
    />,
  );
  await waitFor(() => assert.equal(has, true));
  assert.equal(container.textContent, "");
  assert.equal(screen.queryByRole("link"), null);
  assert.equal(screen.queryByRole("region"), null);
  assert.deepEqual(asked, [], "no artifacts are read for Home");
});

test("the badge's count comes from the count alone, before the alerts are read", async () => {
  // The alerts never answer here: the badge's number still shows.
  net = stubFetch({
    "GET /api/v1/alerts/count": () => ({ waiting: 4 }),
    "GET /api/v1/alerts": () => new Promise(() => {}),
    "GET /api/v1/sessions": () => ({ sessions: [], next: "" }),
  });
  function Badge() {
    const attention = useSessionAttention(true, null);
    return <output aria-label="badge">{attention.count}</output>;
  }
  render(<Badge />);
  await waitFor(() => assert.equal(screen.getByLabelText("badge").textContent, "4"));
  await waitFor(() => assert.ok(net?.seen.some((r) => r.path.startsWith("/api/v1/alerts?"))));
  const asked = net.seen.map((r) => r.path);
  assert.ok(asked.includes("/api/v1/alerts/count"), `asked ${asked.join(", ")}`);
  // The count is asked for before the alerts, so it is first in line for a connection.
  assert.ok(
    asked.indexOf("/api/v1/alerts/count") < asked.indexOf("/api/v1/alerts?mine=true&state=open"),
  );
});

test("once the alerts are read the count is theirs, and the count alone is not asked for again", async () => {
  let listed = 0;
  net = stubFetch({
    "GET /api/v1/alerts/count": () => ({ waiting: 9 }),
    "GET /api/v1/alerts": () => {
      listed++;
      return { alerts: [alert("a"), alert("b", "urgent"), alert("low", "low")] };
    },
  });
  let again = () => {};
  function Badge() {
    const attention = useSessionAttention(true, null);
    again = attention.refresh;
    return <output aria-label="badge">{attention.count}</output>;
  }
  render(<Badge />);
  await waitFor(() => assert.equal(screen.getByLabelText("badge").textContent, "2"));
  again();
  await waitFor(() => assert.equal(listed, 2));
  assert.equal(screen.getByLabelText("badge").textContent, "2");
  assert.equal(net.seen.filter((r) => r.path === "/api/v1/alerts/count").length, 1);
});

test("alert source filters reach the server and do not expose another source", async () => {
  let source: string | null = null;
  net = stubFetch({
    "GET /api/v1/alerts": (_body, query) => {
      source = query.get("source");
      return { alerts: [alert("failure"), { ...alert("eval"), kind: "eval_regression" }] };
    },
  });
  render(
    <AlertsPage
      route={{ page: "alerts", source: "eval_regression" }}
      go={() => {}}
      canWrite={false}
      onChanged={() => {}}
      tick={0}
    />,
  );
  await screen.findByText("Alert eval");
  assert.equal(source, "eval_regression");
  assert.equal(screen.queryByText("Alert failure"), null);
});

test("Sessions keeps a failure distinct from routine alert priority and shows urgent alerts", async () => {
  const failed = { ...session("s_root"), status: "failed" };
  net = stubFetch({ "GET /api/v1/sessions": () => ({ sessions: [failed], next: "" }) });
  const props = { route: { page: "sessions" as const }, go: () => {}, tick: 0 };
  const { rerender } = render(<SessionsPage {...props} alerts={[alert("a")]} />);
  const link = await screen.findByRole("link", { name: /Work s_root/ });
  const status = () => link.closest("tr")?.querySelector("[data-status-cell]")?.textContent;
  assert.equal(status(), "Failed");
  rerender(<SessionsPage {...props} alerts={[alert("a"), alert("b", "urgent")]} />);
  assert.match(status() ?? "", /Urgent/);
});

test("session rows retain readable project context and age on narrow surfaces", async () => {
  net = stubFetch({
    "GET /api/v1/sessions": () => ({
      sessions: [
        { ...session("s_private"), project: "personal-7e5222" },
        { ...session("s_launch"), project: "launch" },
      ],
      next: "",
    }),
  });
  render(
    <SessionsPage
      route={{ page: "sessions" }}
      go={() => {}}
      projects={[{ name: "launch", title: "Spring launch" } as never]}
      tick={0}
    />,
  );
  const personal = await screen.findByRole("link", { name: /Work s_private/ });
  assert.match(personal.closest("tr")?.textContent ?? "", /Personal/);
  assert.doesNotMatch(personal.closest("tr")?.textContent ?? "", /personal-7e5222/);
  assert.match(
    screen.getByRole("link", { name: /Work s_launch/ }).closest("tr")?.textContent ?? "",
    /Spring launch/,
  );
  assert.ok(personal.closest("tr")?.querySelector("time[datetime]"));
});
test("Alerts opens the decision for review", async () => {
  net = stubFetch({
    "GET /api/v1/alerts": () => ({ alerts: [{ ...alert("approval"), action: "approve" }] }),
  });
  const went: unknown[] = [];
  render(
    <AlertsPage
      route={{ page: "alerts" }}
      go={(route) => went.push(route)}
      canWrite
      onChanged={() => {}}
      tick={0}
    />,
  );
  fireEvent.click(await screen.findByRole("button", { name: "Review Approval" }));
  assert.deepEqual(went, [{ page: "conversation", id: "s_root", message: "msg1" }]);
  assert.equal(
    net.seen.some(({ method }) => method === "PATCH"),
    false,
  );
});

test("an alert's suggested triage shows on its row and opens under it, at an address", async () => {
  const triage: Alert["triage"] = {
    source: "agent",
    agent: "triager",
    cause: "The model's context window was exceeded.",
    severity: "critical",
    next_step: "Shorten the history the agent is sent.",
    related: [{ id: "al-1", title: "lead failed" }],
    at: now,
  };
  net = stubFetch({
    "GET /api/v1/alerts": () => ({ alerts: [{ ...alert("al-2"), triage }, alert("al-3")] }),
  });
  const went: unknown[] = [];
  const { rerender } = render(
    <AlertsPage
      route={{ page: "alerts" }}
      go={(route) => went.push(route)}
      canWrite
      onChanged={() => {}}
      tick={0}
    />,
  );
  const line = await screen.findByRole("button", { name: "Show suggested triage for Alert al-2" });
  // The row's one Pill is its priority: the triage's severity is said in its panel.
  assert.doesNotMatch(line.textContent ?? "", /Critical/);
  assert.match(line.textContent ?? "", /context window was exceeded/);
  assert.equal(line.getAttribute("aria-expanded"), "false");
  // An alert not yet labelled has no line.
  assert.equal(
    screen.queryByRole("button", { name: "Show suggested triage for Alert al-3" }),
    null,
  );
  fireEvent.click(line);
  assert.deepEqual([...went], [{ page: "alerts", alert: "al-2" }]);
  rerender(
    <AlertsPage
      route={{ page: "alerts", alert: "al-2" }}
      go={(route) => went.push(route)}
      canWrite
      onChanged={() => {}}
      tick={0}
    />,
  );
  const panel = await screen.findByRole("region", { name: "Suggested triage" });
  within(panel).getByText("Suggested by triager");
  within(panel).getByText("Critical");
  within(panel).getByText("Shorten the history the agent is sent.");
  const related = within(panel).getByRole("link", { name: "lead failed" });
  assert.equal(related.getAttribute("href"), "/alerts?alert=al-1");
  // Opening the triage changes nothing on the alert.
  assert.equal(
    net.seen.some(({ method }) => method !== "GET"),
    false,
  );
});

test("an alert title takes two lines in a stacked row and one in the table", async () => {
  const title = "Spend for launch is a lower bound: some model calls have no price in US dollars";
  net = stubFetch({ "GET /api/v1/alerts": () => ({ alerts: [{ ...alert("long"), title }] }) });
  render(
    <AlertsPage route={{ page: "alerts" }} go={() => {}} canWrite onChanged={() => {}} tick={0} />,
  );
  // A touch screen shows no tooltip, so a stacked row must show the second line itself.
  const link = await screen.findByRole("link", { name: title });
  const classes = link.firstElementChild?.className.split(/\s+/) ?? [];
  assert.ok(classes.includes("line-clamp-2"), `two lines when stacked: ${classes.join(" ")}`);
  assert.ok(
    classes.includes("@3xl:pointer-fine:line-clamp-1"),
    `one line in the table: ${classes.join(" ")}`,
  );
  assert.ok(!classes.includes("truncate"), `not one line everywhere: ${classes.join(" ")}`);
  // A tooltip does not show on keyboard focus, so the table's one line opens while its link has it.
  assert.ok(
    classes.includes("@3xl:pointer-fine:group-focus-visible/title:line-clamp-none"),
    `whole on keyboard focus in the table: ${classes.join(" ")}`,
  );
  assert.ok(
    link.className.split(/\s+/).includes("group/title"),
    "the link is what takes the focus",
  );
});

test("Alerts resolves selected records and Undo reopens only successful changes", async () => {
  let rows = [alert("one"), alert("two", "urgent")];
  const sent: unknown[] = [];
  net = stubFetch({
    "GET /api/v1/alerts": () => ({ alerts: rows }),
    "PATCH /api/v1/alerts/one": (body) => {
      sent.push(body);
      rows = rows.map((a) => (a.id === "one" ? { ...a, ...(body as object) } : a));
      return rows[0];
    },
  });
  const changed: number[] = [];
  render(
    <AlertsPage
      route={{ page: "alerts" }}
      go={() => {}}
      canWrite
      onChanged={() => changed.push(1)}
      tick={0}
    />,
  );
  fireEvent.click(await screen.findByRole("checkbox", { name: "Select Alert one" }));
  fireEvent.click(screen.getByRole("button", { name: "Mark Selected Done" }));
  fireEvent.click(await screen.findByRole("button", { name: "Undo" }));
  await waitFor(() => assert.deepEqual(sent, [{ state: "resolved" }, { state: "open" }]));
  assert.equal(changed.length, 2);
  assert.ok(net.seen.some((r) => r.path.includes("state=open") && r.path.includes("mine=true")));
});
test("Alerts has one box that selects every row, and the bulk actions show only once a row is selected", async () => {
  const rows = [alert("one"), alert("two", "urgent")];
  const sent: string[] = [];
  net = stubFetch({
    "GET /api/v1/alerts": () => ({ alerts: rows }),
    "PATCH /api/v1/alerts/one": () => {
      sent.push("one");
      return rows[0];
    },
    "PATCH /api/v1/alerts/two": () => {
      sent.push("two");
      return rows[1];
    },
  });
  render(
    <AlertsPage route={{ page: "alerts" }} go={() => {}} canWrite onChanged={() => {}} tick={0} />,
  );
  const all = (await screen.findByRole("checkbox", {
    name: "Select all alerts",
  })) as HTMLInputElement;
  assert.equal(screen.queryByRole("button", { name: "Mark Selected Done" }), null);
  // One row selected: the header box is neither on nor off.
  fireEvent.click(screen.getByRole("checkbox", { name: "Select Alert one" }));
  assert.equal(all.indeterminate, true);
  assert.ok(screen.getByText("1 selected"));
  fireEvent.click(all);
  assert.ok(screen.getByText("2 selected"));
  assert.equal(
    (screen.getByRole("checkbox", { name: "Select Alert two" }) as HTMLInputElement).checked,
    true,
  );
  fireEvent.click(screen.getByRole("button", { name: "Mark Selected Done" }));
  await waitFor(() => assert.deepEqual(sent.sort(), ["one", "two"]));
});
test("a long alert list is drawn a page at a time, and an alert an address opens is drawn", async () => {
  const rows = Array.from({ length: ALERTS_SHOWN * 2 + 5 }, (_, n) => alert(`a${n}`));
  net = stubFetch({ "GET /api/v1/alerts": () => ({ alerts: rows }) });
  const view = render(
    <AlertsPage route={{ page: "alerts" }} go={() => {}} canWrite onChanged={() => {}} tick={0} />,
  );
  const list = await screen.findByRole("list", { name: defaultCopy.attention.table.label });
  assert.equal(within(list).getAllByRole("listitem").length, ALERTS_SHOWN);
  // Select all takes what is drawn, never a row the person cannot see.
  fireEvent.click(screen.getByRole("checkbox", { name: "Select all alerts" }));
  assert.ok(screen.getByText(`${ALERTS_SHOWN} selected`));
  fireEvent.click(screen.getByRole("checkbox", { name: "Select all alerts" }));
  fireEvent.click(screen.getByRole("button", { name: "Load More" }));
  assert.equal(within(list).getAllByRole("listitem").length, ALERTS_SHOWN * 2);
  fireEvent.click(screen.getByRole("button", { name: "Load More" }));
  assert.equal(within(list).getAllByRole("listitem").length, rows.length);
  assert.equal(screen.queryByRole("button", { name: "Load More" }), null);

  // An address that opens an alert far down the list draws as far as it.
  view.unmount();
  render(
    <AlertsPage
      route={{ page: "alerts", alert: "a80" }}
      go={() => {}}
      canWrite
      onChanged={() => {}}
      tick={0}
    />,
  );
  const opened = await screen.findByRole("list", { name: defaultCopy.attention.table.label });
  assert.equal(within(opened).getAllByRole("listitem").length, 81);
  assert.ok(screen.getByRole("button", { name: "Load More" }));
});
test("Sessions fetches personal and shared roots, one card each, with nothing listed beneath a session", async () => {
  net = stubFetch({
    "GET /api/v1/sessions": () => ({ sessions: [session("s_root")], next: "" }),
  });
  render(<SessionsPage route={{ page: "sessions" }} go={() => {}} tick={0} />);
  const card = await screen.findByRole("link", { name: /Work s_root/ });
  assert.equal(card.getAttribute("href"), "/messages/s_root");
  // What an agent did is inside the session, under its response: no second level here.
  assert.equal(screen.queryByRole("button", { name: /child/i }), null);
  assert.equal(screen.queryByText(/child sessions/i), null);
  assert.ok(
    net.seen.some(
      (r) =>
        r.path.includes("roots=true") &&
        r.path.includes("mine=true") &&
        r.path.includes("include_shared=true"),
    ),
  );
  assert.ok(!net.seen.some((r) => r.path.includes("parent=")));
});
test("the main navigation has seven destinations, including Files, Projects and Automations, and one alert count", async () => {
  net = stubFetch({
    "GET /api/v1/sessions": () => ({ sessions: [], next: "" }),
    "GET /api/v1/marks": () => ({ archived: [], read: {}, tips: [] }),
  });
  render(
    <Sidebar
      sessionMode
      open
      onToggle={() => {}}
      route={{ page: "new" }}
      go={() => {}}
      me={{
        principal: { subject: "ada", tenant: "acme", kind: "user", name: "Ada", roles: ["admin"] },
        permissions: [],
      }}
      prefs={unreadPrefs}
      can={() => true}
      threads={[]}
      pinned={[]}
      onPin={async () => {}}
      inboxCount={2}
      live
      onSignOut={() => {}}
    />,
  );
  const links = within(screen.getByRole("navigation", { name: "Sections" })).getAllByRole("link");
  assert.deepEqual(
    links.map((a) => a.getAttribute("href")),
    [
      "/",
      "/sessions",
      "/alerts",
      "/approvals",
      "/projects",
      "/agents",
      "/library/skills",
      "/files",
      "/automations",
      "/agent-store",
    ],
  );
  // The open sidebar names the link by the label and count it shows.
  assert.equal(
    within(screen.getByRole("navigation", { name: "Sections" })).getByRole("link", {
      name: "Alerts 2 need you",
    }),
    links[2],
  );
});

test("session card links preserve native modified clicks and intercept only ordinary navigation", () => {
  let opened = 0;
  render(<ItemCard title="Review session" href="/sessions/s_review" onOpen={() => opened++} />);
  const link = screen.getByRole("link", { name: "Review session" });
  assert.equal(link.getAttribute("href"), "/sessions/s_review");
  for (const modifiers of [
    { metaKey: true },
    { ctrlKey: true },
    { shiftKey: true },
    { altKey: true },
    { button: 1 },
  ]) {
    const event = new MouseEvent("click", { bubbles: true, cancelable: true, ...modifiers });
    fireEvent(link, event);
    assert.equal(event.defaultPrevented, false);
    assert.equal(opened, 0);
  }
  const ordinary = new MouseEvent("click", { bubbles: true, cancelable: true, button: 0 });
  fireEvent(link, ordinary);
  assert.equal(ordinary.defaultPrevented, true);
  assert.equal(opened, 1);
});

test("Home links only to decisions the reader can answer", async () => {
  const mine = session("s_mine");
  Object.assign(mine.conversation, {
    waiting: 1,
    waiting_on_you: true,
    waiting_for: "Publish the briefing?",
  });
  const other = session("s_other");
  other.conversation.waiting = 1;
  net = stubFetch({ "GET /api/v1/sessions": () => ({ sessions: [other, mine], next: "" }) });
  render(<HomeStarted onHasSessions={() => {}} />);
  const link = await screen.findByRole("link", { name: /Publish the briefing/ });
  assert.equal(link.getAttribute("href"), "/messages/s_mine");
  assert.equal(screen.queryByText(other.title), null);
  assert.equal(
    screen.getByRole("link", { name: "Needs you" }).getAttribute("href"),
    "/sessions?status=needs",
  );
});

test("session groups keep reader decisions first and never repeat a running row", () => {
  const rows = ["other", "running", "mine", "done"].map((id) => session(id).conversation);
  const [other, , mine, done] = rows;
  assert.ok(other && mine && done);
  other.waiting = 1;
  mine.waiting = 1;
  mine.waiting_on_you = true;
  done.active = 0;
  assert.deepEqual(
    sessionGroups(rows).map((g) => [g.id, g.items.map((t) => t.id)]),
    [
      ["needs", ["mine"]],
      ["active", ["running"]],
      ["recent", ["other", "done"]],
    ],
  );
});

test("Sessions reads again only the sessions the news names, with the page's filters", async () => {
  const pages: string[] = [];
  const named: URLSearchParams[] = [];
  net = stubFetch({
    "GET /api/v1/marks": () => ({ archived: [], read: {}, tips: [] }),
    "GET /api/v1/sessions": (_body, q) => {
      if (q.has("id")) {
        named.push(q);
        // s_done stopped working, so the working filter no longer keeps it.
        return { sessions: [{ ...session("s_started"), title: "Just started" }], next: "" };
      }
      pages.push(q.toString());
      return { sessions: [session("s_done"), session("s_left")], next: "" };
    },
  });
  const page = (news: { seq: number; sessions: string[]; whole: boolean }) => (
    <SessionsPage route={{ page: "sessions", status: "working" }} go={() => {}} news={news} />
  );
  const view = render(page({ seq: 0, sessions: [], whole: false }));
  await screen.findByRole("link", { name: /Work s_done/ });
  view.rerender(page({ seq: 1, sessions: ["s_done", "s_started"], whole: false }));
  await screen.findByRole("link", { name: /Just started/ });
  assert.equal(screen.queryByRole("link", { name: /Work s_done/ }), null);
  assert.ok(screen.getByRole("link", { name: /Work s_left/ }));
  assert.equal(pages.length, 1, "the first page is not read again");
  assert.deepEqual(named[0]?.getAll("id"), ["s_done", "s_started"]);
  assert.equal(named[0]?.get("status"), "working");
  assert.equal(named[0]?.get("mine"), "true");
  assert.equal(named[0]?.get("include_shared"), "true");
  view.rerender(page({ seq: 2, sessions: [], whole: true }));
  await waitFor(() => assert.equal(pages.length, 2));
});
