import assert from "node:assert/strict";
import { test } from "node:test";
import { documentTitle, href, parse, type Route, screenOf } from "./route.ts";

const at = (url: string) => {
  const u = new URL(url, "http://x");
  return parse(u.pathname, u.search);
};

test("canonical session selections survive copied links", () => {
  const routes: Route[] = [
    { page: "new" },
    { page: "new", project: "launch" },
    { page: "conversation", id: "t-1" },
    { page: "conversation", id: "t-1", share: true },
    { page: "conversation", id: "t-1", side: true },
    { page: "conversation", id: "t-1", fork: "m-5" },
    { page: "conversation", id: "t-1", bringBack: "r/1" },
    { page: "conversation", id: "t-1", panel: "context" },
    { page: "conversation", id: "t-1", panel: "overview" },
    { page: "conversation", id: "t-1", panel: "people" },
    { page: "conversation", id: "t-1", panel: "activity" },
    { page: "conversation", id: "t-1", panel: "activity", run: "run/with spaces" },
    { page: "conversation", id: "t-1", panel: "deliverables" },
    { page: "conversation", id: "t-1", panel: "workspace" },
    { page: "conversation", id: "t-1", panel: "workspace", workspaceSection: "sandboxes" },
    {
      page: "conversation",
      id: "t-1",
      panel: "workspace",
      workspaceSection: "sandboxes",
      sandbox: "r/with spaces",
    },
    { page: "conversation", id: "t-1", panel: "workspace", workspaceSection: "artifacts" },
    { page: "conversation", id: "t-1", panel: "workspace", workspaceSection: "scratchpads" },
    { page: "conversation", id: "t-1", panel: "workspace", workspaceSection: "memories" },
    {
      page: "conversation",
      id: "t-1",
      panel: "workspace",
      workspaceSection: "memories",
      memoryRun: "r-1",
    },
    {
      page: "conversation",
      id: "t-1",
      panel: "workspace",
      workspaceSection: "scratchpads",
      scratchpad: "sp-0123",
    },
    {
      page: "conversation",
      id: "t-1",
      panel: "workspace",
      file: "src/a file.ts",
      workspaceTab: "edit",
    },
    {
      page: "conversation",
      id: "t-1",
      panel: "workspace",
      file: "scratchpads/想法.md",
      workspaceTab: "preview",
    },
    {
      page: "conversation",
      id: "t-1",
      panel: "workspace",
      file: "pr #42.diff",
      workspaceTab: "changes",
    },
    { page: "conversation", id: "t-1", panel: "deliverables", artifact: "art-1" },
    { page: "conversation", id: "t-1", panel: "details" },
    { page: "conversation", id: "t-1", panel: "details", bench: "browser" },
    {
      page: "conversation",
      id: "s_1",
      panel: "details",
      bench: "computers",
      benchRef: "c_1.terminal2",
      expanded: true,
    },
    { page: "conversation", id: "t-1", panel: "details", bench: "terminal", expanded: true },
    { page: "conversation", id: "t-1", panel: "details", bench: "changes", benchRef: "src/a b.ts" },
    {
      page: "conversation",
      id: "t-1",
      panel: "deliverables",
      artifact: "art-2",
      artifactTab: "versions",
      compare: "art-1",
    },
    {
      page: "conversation",
      id: "t-1",
      panel: "workspace",
      tabs: ["artifact:art-2"],
      artifactTab: "versions",
      compare: "art-1",
    },
    {
      page: "conversation",
      id: "t-1",
      panel: "deliverables",
      artifact: "art-1",
      artifactTab: "preview",
      slide: 3,
    },
    {
      page: "conversation",
      id: "t-1",
      panel: "deliverables",
      artifact: "art-1",
      artifactTab: "versions",
    },
    {
      page: "conversation",
      id: "t-1",
      panel: "deliverables",
      artifact: "art-1",
      artifactTab: "provenance",
    },
  ];
  for (const route of routes) assert.deepEqual(at(href(route)), route, href(route));
});

test("all connection addresses lead to the shared Connections page", () => {
  assert.deepEqual(at("/connections"), { page: "connections" });
  assert.deepEqual(at("/connections/issues"), { page: "connections", provider: "issues" });
  // The workspace's clients stay a section of Settings, old links included.
  assert.deepEqual(at("/settings/connections"), { page: "connections" });
  assert.deepEqual(at("/?view=connections"), { page: "connections" });
});

test("an unknown page stays visible as not found while legacy tabs fall back safely", () => {
  assert.deepEqual(at("/nowhere"), { page: "not-found", path: "/nowhere" });
  assert.equal(href(at("/nowhere")), "/nowhere");
  assert.equal(documentTitle(at("/nowhere")), "Page not found - Humagen");
  assert.deepEqual(at("/agents/lead/bogus"), { page: "agent", name: "lead", tab: "home" });
  assert.deepEqual(at("/agents/lead/look"), { page: "agent", name: "lead", tab: "look" });
  // An agent opens on its home, and its prompt has an address of its own.
  assert.deepEqual(at("/agents/lead"), { page: "agent", name: "lead", tab: "home" });
  assert.equal(href({ page: "agent", name: "lead", tab: "home" }), "/agents/lead");
  assert.equal(href({ page: "agent", name: "lead", tab: "prompt" }), "/agents/lead/prompt");
  assert.equal(href({ page: "agent", name: null, tab: "prompt" }), "/agents/new");
  // A new agent starts from its goal, then is given its look; each step has an address.
  assert.deepEqual(at("/agents/new"), { page: "agent-create" });
  assert.deepEqual(at("/agents/new/writer"), { page: "agent-create", template: "writer" });
  assert.equal(href({ page: "agent-create" }), "/agents/new");
  assert.equal(href({ page: "agent-create", template: "writer" }), "/agents/new/writer");
  assert.deepEqual(at("/agents/new/setup"), { page: "agent-setup" });
  // Settings sections keep addresses of their own.
  assert.deepEqual(at("/agents/lead/general"), { page: "agent", name: "lead", tab: "general" });
  assert.deepEqual(at("/agents/lead/slack"), { page: "agent", name: "lead", tab: "slack" });
  assert.equal(href({ page: "agent", name: "lead", tab: "slack" }), "/agents/lead/slack");
  assert.equal(href({ page: "agent", name: "lead", tab: "look" }), "/agents/lead/look");
  // Starters are a Behavior section with an address of their own.
  assert.deepEqual(at("/agents/lead/starters"), { page: "agent", name: "lead", tab: "starters" });
  assert.equal(href({ page: "agent", name: "lead", tab: "starters" }), "/agents/lead/starters");
  assert.deepEqual(at("/agents/lead/review"), { page: "agent", name: "lead", tab: "review" });
  assert.equal(href({ page: "agent", name: "lead", tab: "review" }), "/agents/lead/review");
  // Overview, Calls, Integrations and Skills each have an address too.
  for (const tab of ["overview", "calls", "integrations", "skills"] as const) {
    assert.deepEqual(at(`/agents/lead/${tab}`), { page: "agent", name: "lead", tab });
    assert.equal(href({ page: "agent", name: "lead", tab }), `/agents/lead/${tab}`);
  }
  assert.deepEqual(at("/settings/bogus"), { page: "settings", section: "profile" });
  // General's Assignments moved to Events (RFC 0021): its old address lands there.
  assert.deepEqual(at("/settings/workspace/assignments"), { page: "settings", section: "events" });
  assert.deepEqual(at("/settings/workspace/other"), { page: "settings", section: "workspace" });
});

test("the legacy read audit address opens the shared Audit page", () => {
  assert.equal(href({ page: "settings", section: "voice" }), "/settings/voice");
  assert.deepEqual(at("/settings/voice"), { page: "settings", section: "voice" });
  // The workspace's own sandbox images are a section of the workspace's settings.
  assert.equal(href({ page: "settings", section: "images" }), "/settings/images");
  assert.deepEqual(at("/settings/images"), { page: "settings", section: "images" });
  assert.deepEqual(at("/settings/read-audit"), { page: "audit" });
  assert.deepEqual(at("/settings/deletions"), { page: "settings", section: "deletions" });
  assert.equal(href({ page: "settings", section: "providers" }), "/settings/providers");
  assert.deepEqual(at("/settings/providers"), { page: "settings", section: "providers" });
  assert.deepEqual(at("/settings/routing"), { page: "settings", section: "providers" });
});

test("the tab title names the place, then the product, with unread in front", () => {
  assert.equal(documentTitle({ page: "inbox" }), "Notifications - Humagen");
  assert.equal(documentTitle({ page: "inbox" }, 3), "(3) Notifications - Humagen");
  assert.equal(
    documentTitle({ page: "agent", name: "analyst", tab: "prompt" }),
    "analyst - Humagen",
  );
  assert.equal(documentTitle({ page: "project", name: "" }), "Workspace - Humagen");
  assert.equal(
    documentTitle({ page: "channel", project: "ops", channel: "launch" }),
    "#launch - Humagen",
  );
});

test("an explicit Company composer destination is distinct from the personal Home default", () => {
  assert.equal(href({ page: "new", project: "" }), "/?project=%7E");
  assert.deepEqual(at("/?project=%7E"), { page: "new", project: "" });
  assert.deepEqual(at("/"), { page: "new" });
});

test("Library resource links retain their confined scope and selection", () => {
  for (const route of [
    {
      page: "library",
      section: "skills",
      scope: "project",
      project: "Field engineering",
      skill: "sk-123",
    },
    { page: "library", section: "memory", scope: "agent", owner: "helper" },
    {
      page: "library",
      section: "memory",
      scope: "project",
      owner: "Launch",
      memoryView: "files",
      file: "notes/m-1.md",
    },
  ] as Route[]) {
    const url = new URL(href(route), "http://localhost");
    assert.deepEqual(parse(url.pathname, url.search), route);
  }
  // Only memory has a files view, and only that one view is an address.
  assert.deepEqual(parse("/library/skills", "?view=files"), { page: "library", section: "skills" });
  assert.deepEqual(parse("/library/memory", "?view=other"), { page: "library", section: "memory" });
  assert.deepEqual(parse("/library/skills", `?scope=unexpected&skill=${"x".repeat(161)}`), {
    page: "library",
    section: "skills",
  });
});

test("Company policy links use workspace authority rather than an empty project policy", () => {
  assert.equal(
    href({ page: "action-policy", scope: "project", name: "~" }),
    "/operations/policies",
  );
  assert.equal(href({ page: "action-policy", scope: "project", name: "" }), "/operations/policies");
  assert.equal(
    at(href({ page: "action-policy", scope: "project", name: "Launch" })).page,
    "action-policy",
  );
});

test("exact published skill links preserve the selected immutable version", () => {
  const route: Route = {
    page: "library",
    section: "skills",
    scope: "personal",
    skill: "opaque-skill",
    version: 1,
  };
  assert.deepEqual(at(href(route)), route);
  assert.equal(at("/library/skills?skill=x&version=-1").page, "library");
});

test("a skill proposal has an address on the workspace's Skills, which its suggestion opens", () => {
  const route: Route = {
    page: "library",
    section: "skills",
    scope: "workspace",
    proposal: "sp-abc",
  };
  assert.equal(href(route), "/library/skills?scope=workspace&proposal=sp-abc");
  assert.deepEqual(at(href(route)), route);
  // The suggestion's action is that address.
  assert.deepEqual(at("/library/skills?scope=workspace&proposal=sp-abc"), route);
  // Only Skills holds a proposal, and an id past 64 characters is no address.
  assert.deepEqual(parse("/library/memory", "?proposal=sp-abc"), {
    page: "library",
    section: "memory",
  });
  assert.deepEqual(parse("/library/skills", `?proposal=${"x".repeat(65)}`), {
    page: "library",
    section: "skills",
  });
  assert.equal(
    (parse("/customize/skills", "?scope=workspace&proposal=sp-abc") as { proposal?: string })
      .proposal,
    "sp-abc",
  );
});

test("a change of screen is told from a change on the same screen", () => {
  const same = (a: Route, b: Route) => screenOf(a) === screenOf(b);
  // Another page, or the same page about another thing, is another screen.
  assert.ok(!same({ page: "agents" }, { page: "projects" }));
  assert.ok(!same({ page: "conversation", id: "a" }, { page: "conversation", id: "b" }));
  assert.ok(!same({ page: "library", section: "skills" }, { page: "library", section: "memory" }));
  // A tab, a panel or a filter on the same screen is not.
  assert.ok(
    same({ page: "project", name: "launch" }, { page: "project", name: "launch", fork: true }),
  );
  assert.ok(
    same({ page: "conversation", id: "a" }, { page: "conversation", id: "a", share: true }),
  );
  assert.ok(same({ page: "conversation", id: "a" }, { page: "conversation", id: "a", side: true }));
  assert.ok(same({ page: "projects" }, { page: "projects", q: "launch" }));
  // The old inbox address is the Notifications screen.
  assert.ok(same({ page: "inbox" }, { page: "notifications" }));
});

test("catalog search has an address", () => {
  const route = { page: "library", section: "catalog", catalogQuery: "customer" } as const;
  assert.equal(href(at(href(route))), href(route));
});

test("canonical sessions and alerts retain filters and anchors", () => {
  const routes: Route[] = [
    { page: "sessions" },
    { page: "sessions", q: "code review", project: "a b", agent: "reviewer", status: "waiting" },
    // What waits on the reader, and what was stopped, are filters of their own.
    { page: "sessions", status: "needs" },
    { page: "sessions", status: "stopped" },
    { page: "alerts" },
    { page: "alerts", tab: "watching" },
    {
      page: "alerts",
      state: "snoozed",
      priority: "urgent",
      mine: false,
      source: "run_failed",
      alert: "a1",
    },
    { page: "conversation", id: "s_a/b", panel: "activity", step: "step/1", run: "r1" },
    { page: "conversation", id: "s_a", panel: "context", contextTab: "instructions" },
    { page: "project", name: "Q4 launch" },
    { page: "project", name: "" },
    { page: "library", section: "catalog", catalogQuery: "warehouse" },
    { page: "connections", provider: "callback" },
  ];
  for (const route of routes) assert.deepEqual(at(href(route)), route);
  assert.equal(
    href({ page: "conversation", id: "s_a", panel: "activity", step: "step1" }),
    "/messages/s_a?panel=steps&step=step1",
  );
  assert.deepEqual(at("/sessions/s_a?panel=steps&step=step1"), {
    page: "conversation",
    id: "s_a",
    panel: "activity",
    step: "step1",
  });
});
test("suggestions are the Alerts list under the source suggestion, with no tab of their own", () => {
  const suggestions: Route = { page: "alerts", source: "suggestion" };
  assert.equal(href(suggestions), "/alerts?source=suggestion");
  assert.deepEqual(at("/alerts?source=suggestion"), suggestions);
  assert.deepEqual(at("/alerts?source=suggestion&state=resolved&mine=false"), {
    ...suggestions,
    state: "resolved",
    mine: false,
  });
  // A suggestion's button opens the page that does the job, such as Agent > Evals.
  assert.deepEqual(at("/agents/humagen-writer/evals"), {
    page: "agent",
    name: "humagen-writer",
    tab: "evals",
  });
});
test("old conversation and panel URLs retain selections under canonical sessions", () => {
  const links: [string, Route][] = [
    ["/conversations/abc?message=m1", { page: "conversation", id: "abc", message: "m1" }],
    ["/tasks/abc/share", { page: "conversation", id: "abc", share: true }],
    [
      "/conversations/abc/activity/r1?tools=0&step=st1&filter=tools",
      {
        page: "conversation",
        id: "abc",
        panel: "activity",
        run: "r1",
        step: "st1",
        filter: "tools",
        showTools: false,
      },
    ],
    [
      "/conversations/abc/context/instructions",
      { page: "conversation", id: "abc", panel: "context", contextTab: "instructions" },
    ],
    [
      "/conversations/abc/workspace/scratchpads/sp1?file=note.md",
      {
        page: "conversation",
        id: "abc",
        panel: "workspace",
        workspaceSection: "scratchpads",
        scratchpad: "sp1",
        file: "note.md",
      },
    ],
  ];
  for (const [url, route] of links) {
    assert.deepEqual(at(url), route);
    assert.match(href(at(url)), /^\/messages\//);
  }
});
test("every old project tab, chat and channel address opens the one project page", () => {
  for (const tab of [
    "",
    "/context",
    "/agents",
    "/people",
    "/limits",
    "/inbox?message=old",
    "/history",
    "/overview",
    "/schedules",
    "/channels",
    "/channels/deals",
    "/unknown",
  ]) {
    assert.deepEqual(at(`/projects/Launch${tab}`), { page: "project", name: "Launch" }, tab);
    assert.deepEqual(at(`/projects/~${tab}`), { page: "project", name: "" }, tab);
  }
});
test("a project page is written as its name alone, the workspace as ~, and Fork stays an address", () => {
  assert.equal(href({ page: "project", name: "Launch" }), "/projects/Launch");
  assert.equal(href({ page: "project", name: "Q4 launch" }), "/projects/Q4%20launch");
  assert.equal(href({ page: "project", name: "" }), "/projects/~");
  const fork = { page: "project", name: "Launch", fork: true } as const;
  assert.equal(href(fork), "/projects/Launch/fork");
  assert.deepEqual(at(href(fork)), fork);
  assert.deepEqual(at("/projects/~/fork"), { page: "project", name: "", fork: true });
});
test("a project's Scheduled sheet has an address, the one a weekly update suggestion names", () => {
  const scheduled = { page: "project", name: "Q4 launch", sheet: "scheduled" } as const;
  assert.equal(href(scheduled), "/projects/Q4%20launch?sheet=scheduled");
  assert.deepEqual(at(href(scheduled)), scheduled);
  // The server writes the address with Go's path escaping; it opens the same sheet.
  assert.deepEqual(at("/projects/Globex?sheet=scheduled"), {
    page: "project",
    name: "Globex",
    sheet: "scheduled",
  });
  // A sheet no page opens is no sheet, and opening one stays on the same screen.
  assert.deepEqual(at("/projects/Globex?sheet=other"), { page: "project", name: "Globex" });
  assert.equal(screenOf(scheduled), screenOf({ page: "project", name: "Q4 launch" }));
});
test("the Projects page keeps its search, kind and sort in its address, last activity left out", () => {
  const routes: Route[] = [
    { page: "projects" },
    { page: "projects", q: "globex", kind: "partner", sort: "name" },
    { page: "projects", sort: "created" },
  ];
  for (const route of routes) assert.deepEqual(at(href(route)), route, href(route));
  assert.equal(href({ page: "projects" }), "/projects");
  assert.equal(href({ page: "projects", sort: "name" }), "/projects?sort=name");
  // Last activity is the default, so naming it, or an order there is not, reads as the default.
  assert.equal((at("/projects?sort=activity") as { sort?: string }).sort, undefined);
  assert.equal((at("/projects?sort=size") as { sort?: string }).sort, undefined);
});
test("the Projects page keeps its search, kind and sort in its address, last activity left out", () => {
  const routes: Route[] = [
    { page: "projects" },
    { page: "projects", q: "globex", kind: "partner", sort: "name" },
    { page: "projects", sort: "created" },
  ];
  for (const route of routes) assert.deepEqual(at(href(route)), route, href(route));
  assert.equal(href({ page: "projects" }), "/projects");
  assert.equal(href({ page: "projects", sort: "name" }), "/projects?sort=name");
  // Last activity is the default, so naming it, or an order there is not, reads as the default.
  assert.equal((at("/projects?sort=activity") as { sort?: string }).sort, undefined);
  assert.equal((at("/projects?sort=size") as { sort?: string }).sort, undefined);
});
test("old hubs resolve to the seven-entry information architecture", () => {
  const links: [string, Route][] = [
    ["/history?status=needs&q=review", { page: "sessions", status: "waiting", q: "review" }],
    ["/notifications?message=old", { page: "alerts", tab: "updates", message: "old" }],
    ["/inbox?alert=a1", { page: "alerts", alert: "a1" }],
    ["/alerts/rules", { page: "alerts", tab: "watching" }],
    ["/?view=alerts", { page: "alerts" }],
    ["/customize/agents", { page: "agents" }],
    ["/customize/tools", { page: "connections", provider: "other" }],
    ["/library/sources", { page: "connections" }],
    ["/operations/integrations", { page: "connections" }],
    ["/you/profile", { page: "settings", section: "profile" }],
    ["/directory", { page: "directory", tab: "people" }],
  ];
  for (const [url, route] of links) assert.deepEqual(at(url), route, url);
  assert.equal(href({ page: "directory", tab: "people" }), "/settings/people");
  assert.equal(documentTitle({ page: "sessions" }), "Sessions - Humagen");
  assert.equal(documentTitle({ page: "alerts" }, 2), "(2) Alerts - Humagen");
});

test("an installation keeps its selected actions tab in its address", () => {
  const route = {
    page: "operations",
    section: "integrations",
    selected: "client:github-app",
    tab: "actions",
  } as const;
  assert.equal(href(route), "/operations/integrations/client%3Agithub-app/actions");
  assert.deepEqual(at(href(route)), route);
});

test("agent health filters have a bounded canonical address", () => {
  const route = { page: "agents", state: "needs-attention" } as const;
  assert.equal(href(route), "/agents?state=needs-attention");
  assert.deepEqual(at(href(route)), route);
  assert.deepEqual(at(`/agents?state=${"a".repeat(81)}`), { page: "agents" });
});

test("consolidated hubs preserve addressed handoffs and filtered assignments", () => {
  const handoff = { page: "agent-network", handoff: "handoff-one" } as const;
  assert.deepEqual(at(href(handoff)), handoff);
  const assignments = { page: "assignments", agent: "helper" } as const;
  assert.deepEqual(at(href(assignments)), assignments);
});

test("Assignments is a place of its own, and the network opens at one agent's handoffs", () => {
  // A tab of the Agents hub: its bare address is the list, not Sessions.
  assert.deepEqual(at("/assignments"), { page: "assignments" });
  assert.equal(href({ page: "assignments" }), "/assignments");
  // The network, everyone's or one agent's, as that agent's page opens it.
  assert.deepEqual(at("/agent-network"), { page: "agent-network" });
  const theirs = { page: "agent-network", agent: "humagen-writer" } as const;
  assert.equal(href(theirs), "/agent-network?agent=humagen-writer");
  assert.deepEqual(at(href(theirs)), theirs);
  assert.deepEqual(at(`/agent-network?agent=${"a".repeat(201)}`), { page: "agent-network" });
  assert.equal(documentTitle({ page: "assignments" }), "Work Items - Humagen");
  assert.equal(documentTitle(theirs), "Agent Network - Humagen");
});

test("Approvals is a page of its own, narrowed to one agent and to the answered by its address", () => {
  // Waiting, the default, is left out of the address.
  assert.deepEqual(at("/approvals"), { page: "approvals" });
  assert.equal(href({ page: "approvals", state: "waiting" }), "/approvals");
  // An agent's Approvals section links here, narrowed to that agent.
  const theirs = { page: "approvals", agent: "helper", state: "answered" } as const;
  assert.equal(href(theirs), "/approvals?agent=helper&state=answered");
  assert.deepEqual(at(href(theirs)), theirs);
  assert.deepEqual(at("/approvals?state=everything"), { page: "approvals" });
  assert.deepEqual(at(`/approvals?agent=${"a".repeat(201)}`), { page: "approvals" });
  assert.equal(documentTitle(theirs), "Approvals - Humagen");
  // The agent's own section keeps its address: its rules.
  assert.deepEqual(at("/agents/helper/queue"), { page: "agent", name: "helper", tab: "queue" });
});

test("Settings opens on Profile, and each section of You and Workspace keeps its own address", () => {
  const profile = { page: "settings", section: "profile" } as const;
  assert.deepEqual(at("/settings"), profile);
  assert.equal(href(at("/settings")), "/settings/profile");
  // You: what is the person's own.
  for (const [url, route, title] of [
    ["/settings/profile", profile, "Profile"],
    ["/settings/notifications", { page: "settings", section: "notifications" }, "Notifications"],
    ["/settings/appearance", { page: "settings", section: "appearance" }, "Appearance"],
    ["/settings/memory", { page: "settings", section: "memory" }, "Memory"],
    ["/settings/plugins", { page: "connections" }, "Plugins"],
    // Workspace: what an admin sets for everyone. General keeps the address the server's alerts link to.
    ["/settings/setup", { page: "settings", section: "setup" }, "Set up"],
    ["/settings/workspace", { page: "settings", section: "workspace" }, "General"],
    ["/settings/providers", { page: "settings", section: "providers" }, "Model providers"],
    ["/settings/images", { page: "settings", section: "images" }, "Environments"],
    ["/settings/limits", { page: "settings", section: "limits" }, "Limits"],
    ["/settings/voice", { page: "settings", section: "voice" }, "Voice"],
    ["/settings/deletions", { page: "settings", section: "deletions" }, "Deletion queue"],
    ["/settings/apps", { page: "connections", scope: "apps" }, "Apps"],
    ["/settings/people", { page: "directory", tab: "people" }, "People"],
    ["/settings/usage", { page: "usage", days: 14, display: "chart" }, "Usage"],
    ["/settings/health", { page: "monitor", tab: "health" }, "Health"],
    ["/settings/audit", { page: "audit" }, "Audit"],
  ] as const) {
    assert.deepEqual(at(url), route, url);
    assert.equal(href(at(url)), url, url);
    assert.equal(documentTitle(at(url)), `${title} - Humagen`, url);
  }
});

test("every address of the old Your settings and Workspace settings opens its section in Settings", () => {
  const redirects: [string, Route][] = [
    // Your settings: its list, its old names and the You hub.
    ["/settings", { page: "settings", section: "profile" }],
    ["/settings/access", { page: "settings", section: "profile" }],
    ["/settings/connections", { page: "connections" }],
    ["/settings/connections/notion", { page: "connections", provider: "notion" }],
    ["/you", { page: "settings", section: "profile" }],
    ["/you/profile", { page: "settings", section: "profile" }],
    ["/you/privacy", { page: "settings", section: "profile" }],
    ["/you/notifications", { page: "settings", section: "notifications" }],
    ["/you/connections", { page: "connections" }],
    ["/you/connections/notion", { page: "connections", provider: "notion" }],
    ["/?view=settings", { page: "settings", section: "profile" }],
    ["/?view=access", { page: "settings", section: "profile" }],
    ["/?view=connections", { page: "connections" }],
    // Workspace settings: its old sections and the pages it listed.
    ["/?view=limits", { page: "settings", section: "limits" }],
    ["/settings/routing", { page: "settings", section: "providers" }],
    ["/settings/read-audit", { page: "audit" }],
    ["/operations/audit", { page: "audit" }],
    ["/operations/usage", { page: "usage", days: 14, display: "chart" }],
    ["/settings/bogus", { page: "settings", section: "profile" }],
  ];
  for (const [url, route] of redirects) {
    assert.deepEqual(at(url), route, url);
    // The address bar is rewritten to the section's own address.
    assert.equal(href(at(url)), href(route), url);
  }
});

test("Set up, Limits with a spend limit filled in, and People waiting have addresses of their own", () => {
  const setup = { page: "settings", section: "setup" } as const;
  assert.equal(href(setup), "/settings/setup");
  assert.deepEqual(at("/settings/setup"), setup);
  assert.equal(documentTitle(setup), "Set up - Humagen");
  // Each step of Set up has an address; an unknown one opens Set up on its first open step.
  const step = { page: "settings", section: "setup", step: "integrations" } as const;
  assert.equal(href(step), "/settings/setup/integrations");
  assert.deepEqual(at("/settings/setup/integrations"), step);
  assert.equal(screenOf(step), screenOf(setup), "a step changes in place");
  assert.deepEqual(at("/settings/setup/nothing"), setup);
  // Your name, asked first of someone with none of their own, has an address too.
  const name = { page: "settings", section: "setup", step: "name" } as const;
  assert.equal(href(name), "/settings/setup/name");
  assert.deepEqual(at("/settings/setup/name"), name);
  const draft = { page: "settings", section: "limits", draft: "spend" } as const;
  assert.equal(href(draft), "/settings/limits?draft=spend");
  assert.deepEqual(at(href(draft)), draft);
  // Only a known draft is read, and Limits stays Limits without one.
  assert.deepEqual(at("/settings/limits?draft=all"), { page: "settings", section: "limits" });
  assert.equal(href({ page: "settings", section: "limits" }), "/settings/limits");
  const waiting = { page: "directory", tab: "people", view: "waiting" } as const;
  assert.equal(href(waiting), "/settings/people/waiting");
  assert.deepEqual(at(href(waiting)), waiting);
  assert.deepEqual(at("/settings/people/elsewhere"), { page: "directory", tab: "people" });
  assert.equal(documentTitle(waiting), "People - Humagen");
});

test("the mailbox is Alerts > Updates, and every old inbox address opens it", () => {
  const updates = { page: "alerts", tab: "updates" } as const;
  assert.equal(href(updates), "/alerts/updates");
  for (const route of [
    updates,
    { page: "alerts", tab: "updates", message: "m 1", kind: "result", view: "hidden" },
  ] as Route[])
    assert.deepEqual(at(href(route)), route, href(route));
  // What the mailbox was reached by, and emailed links, land on it, at the message they name.
  for (const [url, route] of [
    ["/inbox", updates],
    ["/notifications", updates],
    ["/inbox?message=m-1", { ...updates, message: "m-1" }],
    ["/?message=m-1", { ...updates, message: "m-1" }],
    ["/?view=inbox&message=m-1", { ...updates, message: "m-1" }],
    ["/inbox?kind=alert&view=unread", { ...updates, kind: "alert", view: "unread" }],
    // An alert's link stays on Alerts.
    ["/?view=inbox&alert=al-3", { page: "alerts", alert: "al-3" }],
  ] as [string, Route][])
    assert.deepEqual(at(url), route, url);
  // A route the console still holds for the mailbox is written as Updates.
  assert.equal(href({ page: "notifications", message: "m-1" }), "/alerts/updates?message=m-1");
  assert.equal(href({ page: "inbox", alert: "a1" }), "/alerts?alert=a1");
  // A tab is the same screen as its siblings.
  assert.equal(screenOf(updates), screenOf({ page: "alerts" }));
});

test("the browser tab names a place as its navigation does", () => {
  assert.equal(documentTitle(at("/settings/health")), "Health - Humagen");
  assert.equal(documentTitle(at("/settings/people")), "People - Humagen");
  assert.equal(documentTitle(at("/settings/apps")), "Apps - Humagen");
  assert.equal(documentTitle(at("/settings/plugins")), "Plugins - Humagen");
  assert.equal(documentTitle(at("/settings/notifications")), "Notifications - Humagen");
  assert.equal(documentTitle(at("/settings/images")), "Environments - Humagen");
  assert.equal(documentTitle({ page: "files" }), "Library - Humagen");
  assert.equal(documentTitle({ page: "automations" }), "Automations - Humagen");
});

test("the store and each of its packages has an address", () => {
  assert.equal(href({ page: "agent-store" }), "/agent-store");
  assert.deepEqual(at("/agent-store"), { page: "agent-store" });
  // A package's name keeps its slash in the path.
  const review = { page: "agent-store", package: "humagen/review" } as const;
  assert.equal(href(review), "/agent-store/humagen/review");
  assert.deepEqual(at(href(review)), review);
  assert.deepEqual(at(`/agent-store/${"a".repeat(201)}`), { page: "agent-store" });
  assert.equal(documentTitle(review), "Store - Humagen");
});

test("models are chosen per agent: old shared-chain addresses land on the agents", () => {
  assert.deepEqual(parse("/agent-models"), { page: "agents" });
  assert.deepEqual(parse("/settings/models"), { page: "agents" });
});

test("a GitHub app's repositories, and one repository's settings, have addresses under Apps", () => {
  const list: Route = { page: "repositories", client: "gh" };
  const one: Route = { page: "repositories", client: "gh", repo: "acme/site" };
  assert.equal(href(list), "/settings/apps/github/gh/repositories");
  assert.equal(href(one), "/settings/apps/github/gh/repositories/acme/site");
  assert.deepEqual(parse(href(list)), list);
  assert.deepEqual(parse(href(one)), one);
  assert.equal(
    href({ page: "repositories", client: "a b", repo: "acme/my.site" }),
    "/settings/apps/github/a%20b/repositories/acme/my.site",
  );
  // A half repository name opens the list, and the app's sheet keeps its address.
  assert.deepEqual(parse("/settings/apps/github/gh/repositories/acme"), list);
  assert.deepEqual(parse("/settings/apps/github/gh"), {
    page: "connections",
    provider: "github",
    scope: "apps",
  });
  assert.match(documentTitle(list), /^Repositories - /);
});

test("Plugins is a section of your settings and Apps one of the workspace's; old Connections links still open", () => {
  assert.equal(href({ page: "connections" }), "/settings/plugins");
  assert.equal(href({ page: "connections", provider: "notion" }), "/settings/plugins/notion");
  assert.equal(href({ page: "connections", scope: "apps" }), "/settings/apps");
  assert.equal(
    href({ page: "connections", scope: "apps", provider: "github" }),
    "/settings/apps/github",
  );
  assert.deepEqual(parse("/settings/apps/github"), {
    page: "connections",
    provider: "github",
    scope: "apps",
  });
  for (const path of ["/settings/plugins", "/settings/connections", "/connections"]) {
    const route = parse(path);
    assert.equal(route.page, "connections", path);
    assert.equal("provider" in route ? route.provider : undefined, undefined, path);
  }
  assert.deepEqual(parse("/settings/connections/notion"), {
    page: "connections",
    provider: "notion",
  });
});

test("the workspace graph has its own address, apart from any corpus's name", () => {
  assert.equal(href({ page: "knowledge-graph" }), "/knowledge-graph");
  assert.deepEqual(at("/knowledge-graph"), { page: "knowledge-graph" });
  assert.equal(documentTitle({ page: "knowledge-graph" }), "Knowledge graph - Humagen");
  // Under Knowledge the same word is a corpus's name.
  assert.deepEqual(at("/knowledge/graph"), { page: "corpus", name: "graph", tab: "sources" });
});

test("Knowledge and each corpus have addresses, with tabs as paths, and old links still open", () => {
  const routes: Route[] = [
    { page: "corpus", name: "hr-policies", tab: "sources" },
    { page: "corpus", name: "hr-policies", tab: "access" },
    { page: "corpus", name: "hr-policies", tab: "search" },
    { page: "corpus", name: "hr-policies", tab: "search", q: "parental leave & pay" },
    { page: "corpus", name: "hr-policies", tab: "graph" },
    { page: "corpus", name: "hr-policies", tab: "types" },
    { page: "corpus", name: "hr-policies", tab: "evals" },
    { page: "context", corpus: "hr-policies", source: "handbook", tab: "documents" },
    { page: "context", corpus: "hr-policies", source: "handbook", tab: "search" },
    { page: "context", source: "handbook", tab: "evals" },
  ];
  for (const route of routes) assert.deepEqual(at(href(route)), route, href(route));
  // Knowledge is a kind in Library: its list opens there, filtered to it, never Connections.
  assert.equal(href({ page: "knowledge" }), "/files?kind=knowledge");
  assert.equal(href({ page: "context" }), "/files?kind=knowledge");
  assert.equal(
    href({ page: "corpus", name: "hr-policies", tab: "sources" }),
    "/knowledge/hr-policies",
  );
  assert.equal(
    href({ page: "corpus", name: "hr-policies", tab: "access" }),
    "/knowledge/hr-policies/access",
  );
  assert.equal(
    href({ page: "context", corpus: "hr-policies", source: "handbook" }),
    "/knowledge/hr-policies/sources/handbook",
  );
  assert.equal(href({ page: "context", corpus: "hr-policies" }), "/knowledge/hr-policies");
  assert.equal(
    href({ page: "corpus", name: "hr-policies", tab: "search", q: "leave" }),
    "/knowledge/hr-policies/search?q=leave",
  );
  assert.equal(
    href({ page: "corpus", name: "hr-policies", tab: "graph" }),
    "/knowledge/hr-policies/graph",
  );
  assert.equal(
    href({ page: "corpus", name: "hr-policies", tab: "types" }),
    "/knowledge/hr-policies/types",
  );
  // The words of a search belong to the search tab alone.
  assert.deepEqual(at("/knowledge/hr-policies/access?q=leave"), {
    page: "corpus",
    name: "hr-policies",
    tab: "access",
  });
  const links: [string, Route][] = [
    ["/knowledge", { page: "files", kind: "knowledge" }],
    ["/context", { page: "files", kind: "knowledge" }],
    ["/?view=knowledge", { page: "files", kind: "knowledge" }],
    ["/?view=context", { page: "files", kind: "knowledge" }],
    ["/context/handbook", { page: "context", source: "handbook", tab: "documents" }],
    ["/context/handbook/variants", { page: "context", source: "handbook", tab: "variants" }],
    // Before corpora, `/knowledge/{source}/{tab}` was a source's tab. Search is now a
    // corpus's tab too; the corpus page opens the source when no corpus has its name.
    ["/knowledge/handbook/variants", { page: "context", source: "handbook", tab: "variants" }],
    ["/knowledge/handbook/search", { page: "corpus", name: "handbook", tab: "search" }],
    ["/connections/sources/handbook", { page: "context", source: "handbook", tab: "documents" }],
    ["/knowledge/hr-policies/sources", { page: "corpus", name: "hr-policies", tab: "sources" }],
    ["/knowledge/hr-policies/bogus", { page: "corpus", name: "hr-policies", tab: "sources" }],
    [
      "/knowledge/hr-policies/sources/handbook/evals",
      { page: "context", corpus: "hr-policies", source: "handbook", tab: "evals" },
    ],
  ];
  for (const [url, route] of links) assert.deepEqual(at(url), route, url);
  assert.equal(documentTitle({ page: "knowledge" }), "Knowledge - Humagen");
  assert.equal(
    documentTitle({ page: "corpus", name: "hr-policies", tab: "access" }),
    "hr-policies - Humagen",
  );
  // A corpus is a screen of its own; its tabs change in place.
  assert.notEqual(
    screenOf({ page: "corpus", name: "a", tab: "sources" }),
    screenOf({ page: "corpus", name: "b", tab: "sources" }),
  );
  assert.equal(
    screenOf({ page: "corpus", name: "a", tab: "sources" }),
    screenOf({ page: "corpus", name: "a", tab: "access" }),
  );
});

test("a workbench tab is an address of Details, and Details is its default", () => {
  assert.equal(
    href({ page: "conversation", id: "t-1", panel: "details", bench: "terminal" }),
    "/messages/t-1?panel=details&bench=terminal",
  );
  // Details itself keeps the address it had before the pane had tabs.
  assert.equal(
    href({ page: "conversation", id: "t-1", panel: "details", bench: "details" }),
    "/messages/t-1?panel=details",
  );
  // A tab is not carried by another panel, nor a selection without its tab.
  assert.equal(
    href({ page: "conversation", id: "t-1", panel: "context", bench: "terminal" }),
    "/messages/t-1?panel=sources",
  );
  assert.deepEqual(at("/messages/t-1?panel=sources&bench=terminal"), {
    page: "conversation",
    id: "t-1",
    panel: "context",
  });
  assert.deepEqual(at("/messages/t-1?panel=details&benchRef=x"), {
    page: "conversation",
    id: "t-1",
    panel: "details",
  });
  // A tab that does not exist opens Details, and an overlong selection is dropped.
  assert.deepEqual(at("/messages/t-1?panel=details&bench=nope"), {
    page: "conversation",
    id: "t-1",
    panel: "details",
  });
  assert.deepEqual(at(`/messages/t-1?panel=details&bench=changes&benchRef=${"q".repeat(513)}`), {
    page: "conversation",
    id: "t-1",
    panel: "details",
    bench: "changes",
  });
  // The Search tab was removed: its old address opens Details.
  assert.deepEqual(at("/messages/t-1?panel=details&bench=search&benchRef=pull"), {
    page: "conversation",
    id: "t-1",
    panel: "details",
  });
  // The path form of the panel reads the same tab.
  assert.deepEqual(at("/conversations/t-1/details?bench=browser&full=1"), {
    page: "conversation",
    id: "t-1",
    panel: "details",
    bench: "browser",
    expanded: true,
  });
});

test("Automations has one address, and its old ones (Scheduled, its Background tab) open it", () => {
  assert.equal(href({ page: "automations" }), "/automations");
  assert.deepEqual(at("/automations"), { page: "automations" });
  assert.deepEqual(at("/scheduled"), { page: "automations" });
  assert.deepEqual(at("/scheduled/background"), { page: "automations" });
  assert.deepEqual(at("/scheduled/other"), { page: "automations" });
  // Its Examples tab has an address of its own.
  assert.equal(href({ page: "automations", view: "examples" }), "/automations/examples");
  assert.deepEqual(at("/automations/examples"), { page: "automations", view: "examples" });
  // Housekeeping is the third tab, and a handler's runs have an address of their own.
  assert.equal(href({ page: "automations", view: "housekeeping" }), "/automations/housekeeping");
  assert.deepEqual(at("/automations/housekeeping"), { page: "automations", view: "housekeeping" });
  assert.equal(
    href({ page: "automations", view: "housekeeping", job: "naming" }),
    "/automations/housekeeping/naming",
  );
  assert.deepEqual(at("/automations/housekeeping/naming"), {
    page: "automations",
    view: "housekeeping",
    job: "naming",
  });
  // Settings › Workspace › Events, and one event open by its key.
  assert.equal(href({ page: "settings", section: "events" }), "/settings/events");
  assert.deepEqual(at("/settings/events"), { page: "settings", section: "events" });
  assert.equal(
    href({ page: "settings", section: "events", event: "call.held" }),
    "/settings/events/call.held",
  );
  assert.deepEqual(at("/settings/events/call.held"), {
    page: "settings",
    section: "events",
    event: "call.held",
  });
  assert.deepEqual(at("/automations/other"), { page: "automations" });
});

test("old Access links resolve to the personal profile", () => {
  assert.deepEqual(parse("/settings/access"), { page: "settings", section: "profile" });
});

test("a saved file and a validation draft preserve the selected project, path, and version", () => {
  const file = "evidence/Release notes.md";
  const saved: Route = { page: "files", where: "project", project: "Release", file };
  const verify: Route = { page: "new", verify: { file, version: 7, project: "Release" } };
  assert.deepEqual(at(href(saved)), saved);
  // A link made before the filters names the Project Files tab.
  assert.deepEqual(at(href({ page: "files", tab: "project", project: "Release", file })), saved);
  assert.deepEqual(at(href(verify)), verify);
  assert.deepEqual(at("/?verifyFile=notes.md&verifyVersion=-1"), { page: "new" });
});

test("existing artifact addresses open the exact deliverable inside Library", () => {
  const canonical: Route = { page: "files", by: "agents", artifact: "older-version" };
  for (const url of [
    "/artifacts/older-version",
    "/library/deliverables?artifact=older-version",
    "/?view=storage&artifact=older-version",
    "/files?tab=deliverables&artifact=older-version",
  ]) {
    assert.deepEqual(at(url), canonical);
  }
  assert.equal(href(canonical), "/files?by=agents&artifact=older-version");
  assert.equal(screenOf(canonical), screenOf({ page: "files" }));
});

test("Library filters are its address, and each old Files tab opens the filter it became", () => {
  const routes: Route[] = [
    { page: "files" },
    { page: "files", q: "budget" },
    { page: "files", where: "mine" },
    { page: "files", where: "sent" },
    { page: "files", where: "project" },
    { page: "files", where: "project", project: "Sales" },
    { page: "files", by: "me" },
    { page: "files", by: "agent:writer", kind: "spreadsheet" },
    { page: "files", kind: "knowledge" },
    { page: "files", where: "mine", file: "notes/plan.md" },
  ];
  for (const route of routes) assert.deepEqual(at(href(route)), route, href(route));
  const links: [string, Route][] = [
    ["/files?tab=mine", { page: "files", where: "mine" }],
    ["/files?tab=shared", { page: "files", where: "shared" }],
    ["/files?tab=project&project=Globex", { page: "files", where: "project", project: "Globex" }],
    ["/files?tab=deliverables", { page: "files", by: "agents" }],
    // Connected Sources held no files: it opens where connections live.
    ["/files?tab=sources", { page: "connections" }],
    ["/files?where=nowhere", { page: "files" }],
    // A project names where only under a project.
    ["/files?where=mine&project=Globex", { page: "files", where: "mine" }],
  ];
  for (const [url, route] of links) assert.deepEqual(at(url), route, url);
  assert.equal(href({ page: "files", tab: "sources" }), href({ page: "connections" }));
});
