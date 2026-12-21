import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { afterEach, test } from "node:test";
import { defaultCopy } from "@humagen/components";
import type { ResponseState, ResponseTool } from "@humagen/core";
import { UsersIcon } from "@humagen/renderweb";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import type { ComponentProps } from "react";
import type { GitHubPull } from "../../../packages/client/src/generated/types.ts";
import { App } from "./App.tsx";
import type { Run } from "./adapter.ts";
import type { TraceNode } from "./api.ts";
import { ConversationPage } from "./ConversationShell.tsx";
import { stubEventSource, stubFetch } from "./dom.ts";
import type { PaneTab } from "./pane.ts";
import type { ConversationView, WorkbenchTabId } from "./route.ts";
import { SessionActions } from "./SessionActions.tsx";
import { SessionPlace } from "./SessionPlace.tsx";
import {
  ConnectorsSection,
  ContextSection,
  EnvironmentSection,
  PanelChanges,
  PULLS_SHOWN,
} from "./SessionSections.tsx";
import { HEADER_FOLD_PX, PhoneFolded, type SessionView, SessionViews } from "./SessionViews.tsx";
import {
  checkoutOf,
  contextUse,
  localChanges,
  pullFacts,
  pullsOf,
  repoChoice,
  reposOf,
  sandboxState,
} from "./sessionContext.ts";
import { type SessionSummary, summarize } from "./sessionSummary.ts";
import { SESSION_RAIL_BELOW, SIDEBAR_KEY, SIDEBAR_WIDTH } from "./sidebarState.ts";
import { SessionWorkbench } from "./Workbench.tsx";
import type { ConversationSandboxes } from "./workspace-files.ts";

/** The session's menu: its title, a button in the header's heading. */
function sessionMenu(): HTMLElement {
  const el = document.querySelector<HTMLElement>('h1 button[aria-haspopup="menu"]');
  if (!el) throw new Error("no session menu in the header");
  return el;
}
const findSessionMenu = () => waitFor(sessionMenu);

const words = defaultCopy.sessionPanel;
const thread = "th-panel";

const initialWidth = window.innerWidth;
function setWidth(width: number) {
  Object.defineProperty(window, "innerWidth", { value: width, configurable: true, writable: true });
  fireEvent(window, new Event("resize"));
}
afterEach(() => {
  cleanup();
  setWidth(initialWidth);
});

const run = (over: Partial<Run>): Run =>
  ({
    id: "r1",
    agent: "billing-dev",
    text: "Fix the rounding",
    status: "completed",
    lease: 0,
    granted: 0,
    created_at: "2026-11-20T00:00:00Z",
    ...over,
  }) as Run;

const usageRun = run({
  usage: {
    own: {},
    total: {
      model_calls: 6,
      prompt_tokens: 535004,
      cached_prompt_tokens: 1200,
      completion_tokens: 2520,
      cost: { micros: 1362711, currency: "USD" },
    },
    context: { model: "gpt-4o", window: 128000, tokens: 89688 },
  },
});

const pull = (over: Partial<GitHubPull> = {}): GitHubPull => ({
  subject: {
    number: 41,
    title: "fix(billing): round invoice totals to the cent",
    body: "",
    state: "open",
    html_url: "https://github.com/acme/billing/pull/41",
    head: { sha: "1".repeat(40), ref: "fix/invoice-rounding" },
  },
  files: [
    {
      filename: "billing/invoice.go",
      status: "modified",
      patch: "@@ -1,2 +1,3 @@\n-old\n+new\n+more\n context\n",
      blob_url: "",
    },
  ],
  comments: [],
  workflows: [
    {
      id: 1,
      name: "test",
      head_sha: "1".repeat(40),
      run_attempt: 1,
      status: "completed",
      conclusion: "failure",
      html_url: "",
    },
    {
      id: 2,
      name: "test",
      head_sha: "1".repeat(40),
      run_attempt: 2,
      status: "completed",
      conclusion: "failure",
      html_url: "",
    },
    {
      id: 3,
      name: "lint",
      head_sha: "1".repeat(40),
      run_attempt: 1,
      status: "completed",
      conclusion: "failure",
      html_url: "",
    },
    {
      id: 4,
      name: "build",
      head_sha: "1".repeat(40),
      run_attempt: 1,
      status: "completed",
      conclusion: "success",
      html_url: "",
    },
  ],
  ...over,
});

/** A summary with two pull requests and a saved file, as the panel is given it. */
function summaryWithPulls(n = 2): SessionSummary {
  const s = summarize([], {
    files: [{ id: "a1", title: "rounding-cases.csv", kind: "data", mime: "text/csv" }],
  });
  for (let i = 0; i < n; i++)
    s.outputs.push({
      key: `p${i}`,
      kind: "pr",
      type: "PR",
      title: `acme/billing #${41 + i}`,
      url: `https://github.com/acme/billing/pull/${41 + i}`,
    });
  s.used.connections.push({ label: "GitHub" });
  return s;
}

const boxes = (
  over: Partial<ConversationSandboxes["session"]> = {},
  runs = 1,
): ConversationSandboxes =>
  ({
    session: {
      isolated: true,
      files: 2,
      bytes: 135,
      retention_days: 7,
      writable: true,
      commands: true,
      ...over,
    },
    runs: Array.from({ length: runs }, (_, i) => ({
      run: `r${i}`,
      agent: "billing-dev",
      depth: 0,
      status: "completed",
      created_at: "2026-11-20T00:00:00Z",
      isolated: true,
      mounts: [],
      files: [],
    })),
    more: false,
  }) as ConversationSandboxes;

test("context is the latest answer's fill, with what every answer used added up", () => {
  const use = contextUse([run({ id: "r0" }), usageRun, run({ id: "child", parent: "r1" })]);
  assert.equal(use?.percent, 70);
  assert.equal(use?.used, 89688);
  assert.equal(use?.window, 128000);
  assert.equal(use?.model, "gpt-4o");
  assert.equal(use?.total.prompt_tokens, 535004);
  assert.equal(use?.total.cost?.micros, 1362711);
  assert.equal(contextUse([run({})]), undefined);
});

test("a pull request reads its title, branch, lines and checks, each check by its latest attempt", () => {
  const f = pullFacts(pull());
  assert.equal(f.title, "fix(billing): round invoice totals to the cent");
  assert.equal(f.branch, "fix/invoice-rounding");
  assert.equal(f.additions, 2);
  assert.equal(f.deletions, 1);
  assert.deepEqual(f.checks, { state: "failing", failing: 2, total: 3 });
  const green = pullFacts(
    pull({
      workflows: [
        {
          id: 9,
          name: "test",
          head_sha: "1".repeat(40),
          run_attempt: 1,
          status: "completed",
          conclusion: "success",
          html_url: "",
        },
      ],
    }),
  );
  assert.equal(green.checks.state, "passing");
  const busy = pullFacts(
    pull({
      workflows: [
        {
          id: 9,
          name: "test",
          head_sha: "1".repeat(40),
          run_attempt: 1,
          status: "in_progress",
          conclusion: "",
          html_url: "",
        },
      ],
    }),
  );
  assert.equal(busy.checks.state, "running");
  assert.equal(pullFacts(pull({ workflows: [] })).checks.state, "none");
});

test("repositories and branches come from the session's pull requests, each once", () => {
  const pulls = pullsOf(summaryWithPulls());
  assert.deepEqual(
    pulls.map((p) => [p.repo, p.number]),
    [
      ["acme/billing", 41],
      ["acme/billing", 42],
    ],
  );
  const repos = reposOf(pulls, {
    "acme/billing#41": pullFacts(pull()),
    "acme/billing#42": { ...pullFacts(pull()), branch: "docs/rounding" },
  });
  assert.deepEqual(repos, [
    { repo: "acme/billing", branches: ["fix/invoice-rounding", "docs/rounding"] },
  ]);
});

test("the sandbox says whether it is isolated, not started, on the server, unreachable or still read", () => {
  assert.equal(sandboxState(boxes(), false), "isolated");
  assert.equal(sandboxState(boxes({ files: 0 }, 0), false), "none");
  assert.equal(sandboxState(boxes({ isolated: false }, 0), false), "host");
  assert.equal(sandboxState(undefined, true), "unreachable");
  assert.equal(sandboxState(undefined, false), "loading");
});

test("local changes count the files the session wrote and their lines", () => {
  assert.deepEqual(localChanges(undefined), { files: 0, additions: 0, deletions: 0 });
});

test("a chosen repository reads as owner/name, its pin apart, and the newest run's checkout wins", () => {
  assert.deepEqual(repoChoice("acme/web"), { repo: "acme/web" });
  assert.deepEqual(repoChoice("acme/web@release/1.0"), { repo: "acme/web", ref: "release/1.0" });
  const answer = boxes({}, 2);
  answer.runs[0]!.repos = [
    { repo: "acme/web", status: "failed", reason: "it could not be downloaded" },
  ];
  answer.runs[1]!.repos = [{ repo: "Acme/Web", status: "checked_out", commit: "a".repeat(40) }];
  assert.equal(checkoutOf(answer, "acme/web")?.status, "failed");
  assert.equal(checkoutOf(answer, "acme/api"), undefined);
  assert.equal(checkoutOf(undefined, "acme/web"), undefined);
});

test("Environment: each chosen repository says the commit its sandbox has, or why it has none", async () => {
  const answer = () => {
    const b = boxes();
    b.runs[0]!.repos = [
      {
        repo: "acme/web",
        status: "checked_out",
        commit: "0123456789abcdef0123456789abcdef01234567",
        dir: "/project/repos/acme/web",
      },
      {
        repo: "acme/api",
        status: "refused",
        reason: "no GitHub client of this workspace reads it",
      },
    ];
    return b;
  };
  const fetch = stubFetch({ [`GET /api/v1/sessions/${thread}/sandboxes`]: answer });
  render(
    <ul>
      <EnvironmentSection
        thread={thread}
        summary={summarize([], {})}
        pulls={[]}
        facts={{}}
        open={{ tab: () => {} }}
        chosen={{ repos: ["acme/web", "acme/api@release/1.0", "acme/docs@v2"] }}
      />
    </ul>,
  );
  await waitFor(() => assert.match(document.body.textContent ?? "", /Checked out at 0123456/));
  const rows = screen.getAllByTestId("panel-repo");
  assert.deepEqual(
    rows.map((r) => [r.getAttribute("href"), r.textContent]),
    [
      ["https://github.com/acme/web", "acme/webChecked out at 0123456"],
      [
        "https://github.com/acme/api",
        "acme/apiNot checked out: no GitHub client of this workspace reads it",
      ],
      ["https://github.com/acme/docs", "acme/docsPinned to v2"],
    ],
  );
  fetch.restore();
});

function environment(answer: () => unknown, summary = summaryWithPulls()) {
  const opened: { tab: [WorkbenchTabId, string | undefined][]; pane: PaneTab[] } = {
    tab: [],
    pane: [],
  };
  const fetch = stubFetch({ [`GET /api/v1/sessions/${thread}/sandboxes`]: answer });
  render(
    <ul>
      <EnvironmentSection
        thread={thread}
        summary={summary}
        pulls={pullsOf(summary)}
        facts={{ "acme/billing#41": pullFacts(pull()) }}
        open={{
          tab: (id, ref) => opened.tab.push([id, ref]),
          workspace: (tab) => opened.pane.push(tab),
        }}
      />
    </ul>,
  );
  return { opened, fetch };
}

test("Environment: the sandbox explains isolation before opening Terminal, its files the Workspace, and the repo and branch link out", async () => {
  const { opened, fetch } = environment(() => boxes());
  const sandbox = await screen.findByTestId("panel-sandbox");
  await waitFor(() => assert.match(sandbox.textContent ?? "", /Isolated/));
  fireEvent.click(sandbox);
  assert.deepEqual(opened.tab, []);
  assert.ok(screen.getByText(/Each run gets its own/));
  fireEvent.click(screen.getByRole("button", { name: words.openTerminal }));
  assert.deepEqual(opened.tab, [["terminal", undefined]]);
  const files = screen.getByTestId("panel-files");
  assert.match(files.textContent ?? "", /2 files/);
  fireEvent.click(files);
  assert.deepEqual(opened.pane, [{ kind: "files" }]);
  assert.equal(
    screen.getByTestId("panel-repo").getAttribute("href"),
    "https://github.com/acme/billing",
  );
  assert.equal(
    screen.getByTestId("panel-branch").getAttribute("href"),
    "https://github.com/acme/billing/tree/fix/invoice-rounding",
  );
  fetch.restore();
});

test("Terminal follows command access independently of sandbox isolation", async () => {
  for (const commands of [true, false]) {
    const { fetch } = environment(() => boxes({ isolated: false, commands }));
    const row = await screen.findByTestId("panel-sandbox");
    await waitFor(() =>
      assert.equal(row.querySelector("[data-state]")?.getAttribute("data-state"), "host"),
    );
    fireEvent.click(row);
    assert.equal(!!screen.queryByRole("button", { name: words.openTerminal }), commands);
    cleanup();
    fetch.restore();
  }
});

test("Environment: a sandbox not started yet says it starts with the first tool that needs it", async () => {
  const { fetch } = environment(() => boxes({ files: 0 }, 0), summarize([], {}));
  const sandbox = await screen.findByTestId("panel-sandbox");
  await waitFor(() => assert.match(sandbox.textContent ?? "", /Not started/));
  assert.match(sandbox.textContent ?? "", new RegExp(words.sandboxHint.none));
  assert.equal(screen.queryByTestId("panel-files"), null);
  assert.equal(screen.queryByTestId("panel-repo"), null);
  fetch.restore();
});

test("Environment: an unreachable sandbox says so and reads it again on Try Again", async () => {
  let calls = 0;
  const { fetch } = environment(() => {
    calls++;
    return calls === 1
      ? new Response(JSON.stringify({ error: "sandbox unreachable" }), { status: 503 })
      : boxes();
  });
  const sandbox = await screen.findByTestId("panel-sandbox");
  await waitFor(() => assert.match(sandbox.textContent ?? "", /Unreachable/));
  assert.equal(screen.queryByTestId("panel-files"), null);
  fireEvent.click(screen.getByRole("button", { name: words.retry }));
  await waitFor(() =>
    assert.match(screen.getByTestId("panel-sandbox").textContent ?? "", /Isolated/),
  );
  assert.equal(calls, 2);
  fetch.restore();
});

test("Context: the fill in a percent and a meter, opening to its breakdown", () => {
  render(<ContextSection runs={[usageRun]} />);
  const row = screen.getByTestId("panel-context");
  assert.match(row.textContent ?? "", /70%/);
  assert.equal(row.getAttribute("aria-expanded"), "false");
  assert.equal(screen.queryByTestId("panel-context-breakdown"), null);
  fireEvent.click(row);
  assert.equal(row.getAttribute("aria-expanded"), "true");
  const breakdown = screen.getByTestId("panel-context-breakdown");
  assert.match(breakdown.textContent ?? "", /89,688 of 128,000 tokens/);
  assert.match(breakdown.textContent ?? "", /38,312 tokens remaining/);
  assert.match(breakdown.textContent ?? "", /gpt-4o/);
  assert.match(breakdown.textContent ?? "", /535,004/);
});

test("Context: a session that has reported nothing says so and opens nothing", () => {
  render(<ContextSection runs={[run({})]} />);
  const row = screen.getByTestId("panel-context") as HTMLButtonElement;
  assert.match(row.textContent ?? "", new RegExp(words.contextNone));
  assert.equal(row.tagName, "LI");
});

test("Connectors: how many are connected, opening to each and whether this session used it", async () => {
  const fetch = stubFetch({
    "GET /api/v1/me/credentials": () => ({
      providers: [
        { provider: "linear", transport: "http", tools: 1, connected: true },
        { provider: "jira", transport: "http", tools: 1, connected: false },
      ],
      values: true,
      references: [],
    }),
  });
  render(<ConnectorsSection summary={summaryWithPulls()} />);
  const row = await screen.findByTestId("panel-connectors");
  // Linear is the reader's; GitHub reached this session through the workspace's app.
  await waitFor(() => assert.match(row.textContent ?? "", /2 connected/));
  fireEvent.click(row);
  const list = screen.getByTestId("panel-connector-list");
  const rows = within(list)
    .getAllByTestId("panel-connector")
    .map((r) => r.textContent);
  assert.deepEqual(rows, ["GitHubUsed here", "linearConnected", "jiraNot connected"]);
  assert.ok(within(list).getByRole("link", { name: words.manageConnectors }));
  fetch.restore();
});

test("Changes: the files written open the Changes tab; a pull request shows its lines and failing checks", () => {
  let opened = 0;
  const pulls = pullsOf(summaryWithPulls());
  render(
    <PanelChanges
      pulls={pulls}
      facts={{ "acme/billing#41": pullFacts(pull()), "acme/billing#42": null }}
      local={{ files: 2, additions: 7, deletions: 0 }}
      onLocal={() => opened++}
    />,
  );
  const local = screen.getByTestId("panel-local-changes");
  assert.match(local.textContent ?? "", /2 files changed\+7−0/);
  fireEvent.click(local);
  assert.equal(opened, 1);
  const [first, second] = screen.getAllByTestId("panel-pull");
  assert.match(first?.textContent ?? "", /round invoice totals/);
  assert.match(first?.textContent ?? "", /billing #41\+2−1/);
  assert.match(first?.textContent ?? "", /2 failing/);
  assert.equal(first?.getAttribute("href"), "https://github.com/acme/billing/pull/41");
  // A pull request GitHub could not be asked about says so, by its number.
  assert.match(second?.textContent ?? "", /billing #42/);
  assert.match(second?.textContent ?? "", new RegExp(words.ci.unknown));
});

test("Changes: past five pull requests the rest wait behind Show More", () => {
  const pulls = pullsOf(summaryWithPulls(PULLS_SHOWN + 2));
  render(
    <PanelChanges
      pulls={pulls}
      facts={{}}
      local={{ files: 0, additions: 0, deletions: 0 }}
      onLocal={() => {}}
    />,
  );
  assert.equal(screen.getAllByTestId("panel-pull").length, PULLS_SHOWN);
  fireEvent.click(screen.getByRole("button", { name: words.showMore(2) }));
  assert.equal(screen.getAllByTestId("panel-pull").length, PULLS_SHOWN + 2);
});

test("Details in the workbench draws the sections, and their rows open the workbench's views", async () => {
  const fetch = stubFetch({
    [`GET /api/v1/sessions/${thread}/sandboxes`]: () => boxes(),
    "GET /api/v1/me/credentials": () => ({
      providers: [{ provider: "linear", transport: "http", tools: 1, connected: true }],
      values: true,
      references: [],
    }),
    "GET /api/v1/github/pull": () => pull(),
  });
  const views: ConversationView[] = [];
  const panes: PaneTab[] = [];
  render(
    <SessionWorkbench
      runs={[usageRun]}
      thread={thread}
      view={{ panel: "details" }}
      onView={(v) => views.push(v)}
      onClose={() => {}}
      onOpenWorkspace={(tab) => panes.push(tab)}
      loader={{
        trace: async () =>
          ({
            message: "s_1:r1",
            nodes: [
              {
                run: "r1",
                agent: "billing-dev",
                status: "completed",
                started_at: "2026-11-20T00:00:00Z",
                ended_at: "2026-11-20T00:00:05Z",
                answer: "Done.",
                ms: 5000,
                tools: [],
                context: [],
              },
            ],
            hidden: 0,
            truncated: false,
          }) as never,
      }}
      files={async () => ({
        files: [],
        sandbox: "2 files",
      })}
    />,
  );
  const sandbox = await screen.findByTestId("panel-sandbox");
  fireEvent.click(sandbox);
  fireEvent.click(screen.getByRole("button", { name: words.openTerminal }));
  assert.deepEqual(views.at(-1), { panel: "details", bench: "terminal" });
  await waitFor(() => assert.ok(screen.getByTestId("panel-files")));
  fireEvent.click(screen.getByTestId("panel-files"));
  assert.deepEqual(panes, [{ kind: "files" }]);
  assert.match(screen.getByTestId("panel-context").textContent ?? "", /70%/);
  await waitFor(() =>
    assert.deepEqual(
      [...document.querySelectorAll("[data-section]")].map((s) => s.getAttribute("data-section")),
      ["context", "connectors", "working-files", "environment", "memory"],
    ),
  );
  fetch.restore();
});

test("Details reads pinned repository guidance from the run's trace", async () => {
  const fetch = stubFetch({
    [`GET /api/v1/sessions/${thread}/sandboxes`]: () => boxes(),
    "GET /api/v1/me/credentials": () => ({ providers: [], values: true, references: [] }),
  });
  const sha = "a".repeat(40);
  const root: TraceNode = {
    run: "r1",
    agent: "billing-dev",
    status: "completed",
    started_at: usageRun.created_at,
    ms: 5000,
    tools: [],
    context: [],
    sources: [],
    approvals: [],
    children: [],
    repository_context: {
      repository: "github.com/acme/billing",
      ref: sha,
      digest: "fixture",
      files: [
        {
          path: "docs/Shared rules.md",
          format: "agents-md",
          hash: "abc",
          bytes: 812,
          status: "given",
        },
        {
          path: ".claude/rules/payments.md",
          format: "claude-rule",
          hash: "def",
          bytes: 8800,
          status: "cut",
        },
        {
          path: "docs/AGENTS.md",
          format: "agents-md",
          hash: "ghi",
          bytes: 4211,
          status: "skipped",
        },
      ],
      offered_skills: ["repo:invoice-review"],
    },
  };
  try {
    render(
      <SessionWorkbench
        runs={[usageRun]}
        thread={thread}
        view={{ panel: "details" }}
        onView={() => {}}
        onClose={() => {}}
        loader={{
          trace: async () => ({ message: "r1", nodes: [root], hidden: 1, truncated: false }),
        }}
      />,
    );
    const guidance = within(await screen.findByRole("region", { name: "Repository guidance" }));
    assert.equal(
      guidance.getByRole("link", { name: "acme/billing @ aaaaaaa" }).getAttribute("href"),
      `https://github.com/acme/billing/commit/${sha}`,
    );
    const file = guidance.getByRole("link", { name: "docs/Shared rules.md" });
    assert.equal(
      file.getAttribute("href"),
      `https://github.com/acme/billing/blob/${sha}/docs/Shared%20rules.md`,
    );
    assert.match(file.title, /abc/);
    assert.ok(guidance.getByText("Cut"));
    assert.ok(guidance.getByText("Not sent"));
    assert.ok(guidance.getByText("repo:invoice-review"));
    assert.ok(!guidance.queryByRole("button"));
  } finally {
    fetch.restore();
  }
});

function views(
  active?: SessionView,
  hidden: SessionView[] = [],
  {
    header,
    phoneMenu,
  }: {
    /** Drawn in a session header this wide inside its padding. */
    header?: number;
    phoneMenu?: ComponentProps<typeof SessionViews>["phoneMenu"];
  } = {},
) {
  const opened: SessionView[] = [];
  let closed = 0;
  const switcher = (
    <SessionViews
      active={active}
      progress={{ open: 0, working: false }}
      onOpen={(v) => opened.push(v)}
      onClose={() => closed++}
      hidden={hidden}
      phoneMenu={phoneMenu}
    />
  );
  render(
    header === undefined ? (
      switcher
    ) : (
      <div
        className="humagen-conversation-header"
        ref={(el) => {
          if (el) Object.defineProperty(el, "clientWidth", { configurable: true, value: header });
        }}
      >
        {switcher}
      </div>
    ),
  );
  return { opened, closed: () => closed };
}

test("the header opens Details, Terminal, Changes, Browser and Files, each pressed while open", () => {
  const { opened, closed } = views("terminal");
  const group = screen.getByRole("group", { name: words.views });
  const buttons = within(group).getAllByRole("button");
  assert.equal(buttons[0]?.getAttribute("aria-label"), defaultCopy.details.open(0));
  assert.equal(buttons[1]?.getAttribute("aria-label"), words.view.files);
  for (const v of ["terminal", "changes", "browser", "files"] as const)
    fireEvent.click(within(group).getByRole("button", { name: words.view[v] }));
  fireEvent.click(within(group).getByRole("button", { name: defaultCopy.details.open(0) }));
  // Terminal was open, so pressing it closed the pane.
  assert.deepEqual(opened, ["changes", "browser", "files", "details"]);
  assert.equal(closed(), 1);
  assert.equal(
    within(group).getByRole("button", { name: words.view.terminal }).getAttribute("aria-pressed"),
    "true",
  );
});

test("folded, Details stands for the whole workbench: pressed on any of its tabs, and pressing it closes the pane", () => {
  setWidth(390);
  for (const tab of ["details", "computers", "changes", "terminal", "browser"] as const) {
    const { opened, closed } = views(tab);
    const group = screen.getByRole("group", { name: words.views });
    assert.equal(group.getAttribute("data-session-switcher"), "folded");
    const details = within(group).getByRole("button", { name: defaultCopy.details.open(0) });
    assert.equal(details.getAttribute("aria-pressed"), "true", tab);
    fireEvent.click(details);
    assert.deepEqual(opened, [], tab);
    assert.equal(closed(), 1, tab);
    cleanup();
  }
  // The Workspace is not a workbench tab: Details opens the workbench beside it.
  const { opened, closed } = views("files");
  const details = screen.getByRole("button", { name: defaultCopy.details.open(0) });
  assert.equal(details.getAttribute("aria-pressed"), "false");
  fireEvent.click(details);
  assert.deepEqual(opened, ["details"]);
  assert.equal(closed(), 0);
});

test("folded, More Views holds the view open that has no control of its own: drawn pressed, named for it, its row marked current", async () => {
  // 1024 wide with the sidebar open beside the pane: the header folds, the window is no phone.
  setWidth(1024);
  const folded = { header: HEADER_FOLD_PX - 40 };
  const { opened } = views("files", [], folded);
  const group = screen.getByRole("group", { name: words.views });
  assert.equal(group.getAttribute("data-session-switcher"), "folded");
  // Details does not stand for the Workspace, so More Views says what the pane shows.
  const more = within(group).getByRole("button", { name: `${words.more}: ${words.view.files}` });
  assert.ok(more.className.split(" ").includes("bg-aui-hover"), "drawn as a pressed control");
  fireEvent.click(more);
  const menu = await screen.findByRole("menu", { name: words.more });
  const files = within(menu).getByRole("menuitem", { name: words.view.files });
  assert.equal(files.getAttribute("aria-current"), "true");
  assert.ok(files.querySelector("svg[aria-hidden]:last-child"), "a check marks the row");
  for (const row of within(menu).getAllByRole("menuitem"))
    if (row !== files) assert.equal(row.getAttribute("aria-current"), null);
  fireEvent.click(files);
  assert.deepEqual(opened, ["files"]);
  cleanup();
  // A workbench tab is Details': More Views holds nothing then, and marks no row.
  views("changes", [], folded);
  const plain = screen.getByRole("button", { name: words.more });
  assert.ok(!plain.className.split(" ").includes("bg-aui-hover"));
  fireEvent.click(plain);
  const rows = within(await screen.findByRole("menu", { name: words.more })).getAllByRole(
    "menuitem",
  );
  assert.ok(rows.every((row) => !row.hasAttribute("aria-current")));
  cleanup();
  // Wide, Files has its own control, pressed, and More Views holds nothing.
  setWidth(1280);
  views("files", [], { header: 900 });
  assert.equal(
    screen.getByRole("group", { name: words.views }).getAttribute("data-session-switcher"),
    "wide",
  );
  assert.equal(
    screen.getByRole("button", { name: words.view.files }).getAttribute("aria-pressed"),
    "true",
  );
  assert.ok(screen.getByRole("button", { name: words.more }));
  cleanup();
  // The Artifacts have no control of their own at any width: wide, More Views holds them.
  views("artifacts", [], { header: 900 });
  assert.ok(
    screen.getAllByRole("button").every((b) => b.getAttribute("aria-pressed") !== "true"),
    "no control of the header's own reads pressed",
  );
  fireEvent.click(screen.getByRole("button", { name: `${words.more}: ${words.view.artifacts}` }));
  const wide = await screen.findByRole("menu", { name: words.more });
  assert.equal(
    within(wide).getByRole("menuitem", { name: words.view.artifacts }).getAttribute("aria-current"),
    "true",
  );
});

test("on a phone the session's menu lists the views, and marks the one open as More Views would", async () => {
  setWidth(390);
  const fetch = stubFetch({ "GET /api/v1/marks": () => ({ archived: [], read: {}, tips: [] }) });
  // As the room passes it on a phone: the session's menu, with the views among its rows.
  const phoneMenu: ComponentProps<typeof SessionViews>["phoneMenu"] = (rows) => (
    <SessionActions
      thread={{ id: "th-1", title: "Phone", visibility: "private" } as never}
      canManage
      onChanged={() => {}}
      onUpdated={() => {}}
      phone={{ canStart: false, manageEnvironments: false, views: rows }}
    />
  );
  try {
    const { opened } = views("files", [], { phoneMenu });
    // No More Views on a phone: the session's menu holds the views.
    assert.equal(screen.queryByRole("button", { name: new RegExp(`^${words.more}`) }), null);
    fireEvent.click(screen.getByRole("button", { name: words.actions.label }));
    const menu = await screen.findByRole("menu", { name: words.actions.label });
    const marked = within(menu)
      .getAllByRole("menuitem")
      .filter((row) => row.getAttribute("aria-current") === "true");
    assert.deepEqual(
      marked.map((row) => row.getAttribute("data-session-view")),
      ["files"],
    );
    assert.ok(marked[0]?.querySelector("svg[aria-hidden]:last-child"), "a check marks the row");
    fireEvent.click(marked[0] as HTMLElement);
    assert.deepEqual(opened, ["files"]);
    cleanup();
    // A workbench tab is Details', which the header keeps on a phone: no row is marked.
    views("terminal", [], { phoneMenu });
    fireEvent.click(screen.getByRole("button", { name: words.actions.label }));
    const plain = await screen.findByRole("menu", { name: words.actions.label });
    assert.ok(
      within(plain)
        .getAllByRole("menuitem")
        .every((row) => !row.hasAttribute("aria-current")),
    );
  } finally {
    fetch.restore();
  }
});

test("wide, Details is pressed only on its own tab, and pressing it there opens Details", () => {
  const { opened } = views("changes");
  const group = screen.getByRole("group", { name: words.views });
  assert.equal(group.getAttribute("data-session-switcher"), "wide");
  const details = within(group).getByRole("button", { name: defaultCopy.details.open(0) });
  assert.equal(details.getAttribute("aria-pressed"), "false");
  fireEvent.click(details);
  assert.deepEqual(opened, ["details"]);
});

test("beside a session's pane the conversation keeps room for a header that does not fold", () => {
  const css = readFileSync(new URL("./styles.css", import.meta.url), "utf8");
  const rem = (name: string) => {
    const m = css.match(new RegExp(`${name}:\\s*([\\d.]+)rem;`));
    assert.ok(m, `${name} is set in rem`);
    return Number(m[1]) * 16;
  };
  const floor = rem("--conversation-floor");
  const narrowest = rem("--session-pane-min");
  // Past its ample width the conversation leaves the rest to the pane, never short of its floor.
  assert.ok(
    rem("--conversation-ample") >= floor,
    "the conversation's ample width is over its floor",
  );
  // The floor is the page's border box: its 1px border and the header's 24px padding each side.
  assert.ok(floor - 2 - 48 >= HEADER_FOLD_PX, `a ${floor}px page folds the header`);
  // Below the rail's bound the default sidebar leaves less room than the rail leaves at 1024,
  // where the pane is wider than the narrowest: a wider window never narrows the pane.
  const rail = rem("--session-sidebar");
  const at1024 = 1024 - rail - 16 - floor;
  assert.ok(at1024 > narrowest, `the pane at 1024 is ${at1024}px`);
  assert.equal(SESSION_RAIL_BELOW, SIDEBAR_WIDTH.initial + floor + at1024 + 16);
  assert.equal(SESSION_RAIL_BELOW, SIDEBAR_WIDTH.initial + 1024 - rail);
  // One width for every tab: nothing in a session's pane is sized by a wide or narrow tab.
  const session = [...css.matchAll(/([^{}]*data-session-pane[^{}]*)\{/g)].map((m) => m[1] ?? "");
  assert.ok(session.length > 3, "the session pane's rules were found");
  for (const selector of session) assert.doesNotMatch(selector, /data-wide/, selector.trim());
  // The jump control is in the composer's dock: nothing places it beside the column any more.
  assert.doesNotMatch(css, /thread-jump/);
});

test("the shell tells the pane's width how the sidebar is drawn: its rail while a session's pane is open under the rail's bound", async () => {
  const happy = (window as unknown as { happyDOM: { setViewport(v: object): void } }).happyDOM;
  const restoreEvents = stubEventSource();
  const net = stubFetch({
    "GET /api/v1/me": () => ({
      principal: { subject: "ada", tenant: "acme", kind: "user", name: "Ada", roles: ["member"] },
      permissions: ["runs:read", "runs:write"],
    }),
    "GET /api/v1/branding": () => ({ name: "Humagen", title: "Humagen" }),
  });
  window.localStorage.removeItem(SIDEBAR_KEY);
  const shell = () =>
    waitFor(() => {
      const el = document.querySelector<HTMLElement>(".humagen-shell[data-sidebar]");
      assert.ok(el, "the console's shell");
      return el;
    });
  try {
    for (const [width, address, sidebar] of [
      [1024, "?panel=details", "rail"],
      [SESSION_RAIL_BELOW - 1, "?panel=details&bench=changes", "rail"],
      [1100, "?panel=files", "rail"],
      // No pane, or room for the sidebar beside one: the saved choice, open.
      [1100, "", "open"],
      [SESSION_RAIL_BELOW, "?panel=details", "open"],
      [1280, "?panel=files", "open"],
    ] as const) {
      const at = `${width} ${address || "no pane"}`;
      happy.setViewport({ width, height: 800 });
      window.history.replaceState(null, "", `/messages/${thread}${address}`);
      render(<App />);
      const el = await shell();
      assert.equal(el.hasAttribute("data-session-pane"), address !== "", at);
      assert.equal(el.getAttribute("data-sidebar"), sidebar, at);
      cleanup();
    }
    // Opened over the rail, the sidebar is drawn open (the pane narrows, styles.css),
    // and the saved choice is left alone.
    happy.setViewport({ width: 1100, height: 800 });
    window.history.replaceState(null, "", `/messages/${thread}?panel=details`);
    render(<App />);
    const el = await shell();
    fireEvent.click(within(el).getAllByRole("button", { name: /^Open sidebar/ })[0] as HTMLElement);
    await waitFor(() => assert.equal(el.getAttribute("data-sidebar"), "open"));
    assert.equal(window.localStorage.getItem(SIDEBAR_KEY), null);
  } finally {
    cleanup();
    happy.setViewport({ width: 1024, height: 768 });
    window.history.replaceState(null, "", "/");
    net.restore();
    restoreEvents();
  }
});

test("More Views holds Computers, Artifacts and Background Tasks; steps, search and side chats are not views of their own", async () => {
  const { opened } = views();
  fireEvent.click(screen.getByRole("button", { name: words.more }));
  const menu = await screen.findByRole("menu", { name: words.more });
  const items = within(menu)
    .getAllByRole("menuitem")
    .map((i) => i.getAttribute("data-session-view"));
  assert.deepEqual(items, ["computers", "artifacts", "background"]);
  // What a turn did is in the turn itself: there is no Progress, Search or Side Chat to open.
  for (const gone of [/Progress/, /Search/, /Side Chat/])
    assert.equal(within(menu).queryByRole("menuitem", { name: gone }), null);
  // Background is the session's own: the row opens a view of this session, and leads nowhere else.
  const background = within(menu).getByRole("menuitem", { name: words.view.background });
  assert.equal(background.getAttribute("href"), null);
  fireEvent.click(background);
  assert.deepEqual(opened, ["background"]);
});

test("on a phone, More Views also lists the header's People, which the header hides there", async () => {
  setWidth(390);
  const chosen: string[] = [];
  render(
    <PhoneFolded.Provider
      value={[
        { id: "people", label: "People", icon: UsersIcon, onSelect: () => chosen.push("people") },
      ]}
    >
      <SessionViews progress={{ open: 0, working: false }} onOpen={() => {}} onClose={() => {}} />
    </PhoneFolded.Provider>,
  );
  fireEvent.click(screen.getByRole("button", { name: words.more }));
  const menu = await screen.findByRole("menu", { name: words.more });
  const people = within(menu).getByRole("menuitem", { name: "People" });
  assert.ok(within(menu).getByRole("menuitem", { name: words.view.terminal }));
  fireEvent.click(people);
  assert.deepEqual(chosen, ["people"]);
  // The menu closed and gave focus back to its button.
  assert.equal(document.activeElement, screen.getByRole("button", { name: words.more }));
});

test("People remembers the control that opened it when a pointer click leaves focus elsewhere", async () => {
  const opener = { current: null as HTMLButtonElement | null };
  render(
    <ConversationPage
      title="Chat"
      project=""
      private
      agents={[]}
      projectRef={opener}
      onProject={() => {}}
      onPanel={() => {}}
      views={<SessionViews onOpen={() => {}} onClose={() => {}} />}
    >
      <button type="button">Another action</button>
    </ConversationPage>,
  );
  screen.getByRole("button", { name: "Another action" }).focus();
  const direct = screen.getByRole("button", { name: defaultCopy.threads.share });
  fireEvent.click(direct);
  assert.ok(opener.current === direct, "focus would return to a different button");

  setWidth(390);
  const more = screen.getByRole("button", { name: words.more });
  fireEvent.click(more);
  fireEvent.click(await screen.findByRole("menuitem", { name: defaultCopy.threads.share }));
  assert.ok(opener.current === more, "focus would not return to More Views");
});

test("a hidden view is left out of More Views", async () => {
  views(undefined, ["artifacts"]);
  fireEvent.click(screen.getByRole("button", { name: words.more }));
  const menu = await screen.findByRole("menu", { name: words.more });
  assert.equal(
    within(menu).queryByRole("menuitem", { name: new RegExp(words.view.artifacts) }),
    null,
  );
});

test("the title is the session's menu, and Rename edits it in place", async () => {
  const writes: unknown[] = [];
  const fetch = stubFetch({
    "GET /api/v1/sessions/th-1?view=thread": () => ({
      thread: {
        id: "th-1",
        version: 3,
        title: "Before",
        visibility: "private",
        default: "reviewer",
        agents: ["reviewer"],
        mode: "join",
      },
      turns: [],
    }),
    "PATCH /api/v1/sessions/th-1": (body) => {
      writes.push(body);
      return { id: "th-1", title: (body as { title: string }).title };
    },
    "GET /api/v1/marks": () => ({ archived: [] }),
  });
  let updated = "";
  render(
    <h1>
      <SessionActions
        shownTitle="Before"
        thread={{ id: "th-1", title: "Before", visibility: "private" } as never}
        canManage
        onChanged={() => {}}
        onUpdated={(t) => {
          updated = t.title ?? "";
        }}
      />
    </h1>,
  );
  const trigger = sessionMenu();
  assert.match(trigger.textContent ?? "", /^Before/);
  // The title is the menu's button, with no arrow beside it.
  assert.equal(trigger.querySelector("svg"), null);
  fireEvent.click(trigger);
  fireEvent.click(await screen.findByRole("menuitem", { name: "Rename" }));
  const field = await screen.findByRole("textbox", { name: "Session name" });
  fireEvent.change(field, { target: { value: "After" } });
  fireEvent.submit(field.closest("form") as HTMLFormElement);
  await waitFor(() => assert.equal(updated, "After"));
  assert.equal((writes[0] as { title: string }).title, "After");
  // Escape leaves the title as it was.
  fireEvent.click(sessionMenu());
  fireEvent.click(await screen.findByRole("menuitem", { name: "Rename" }));
  fireEvent.keyDown(await screen.findByRole("textbox", { name: "Session name" }), {
    key: "Escape",
  });
  assert.ok(sessionMenu());
  assert.equal(writes.length, 1);
  fetch.restore();
});

test("the header's place says where the session started and who sent it, once, with no Item link", () => {
  render(
    <SessionPlace
      place={{
        kind: "slack",
        label: "Slack DM",
        audience: "dm",
        origin: "slack://T/D1/1.2",
        url: "https://x",
      }}
      sender="Ana"
    />,
  );
  const line = screen.getByTestId("session-place");
  assert.equal((line.textContent ?? "").match(/Slack DM/g)?.length, 1);
  assert.match(line.textContent ?? "", /from Ana/);
  assert.equal(within(line).queryByRole("link"), null);
});

test("Details separates the latest subagent window from rolled-up usage and individual calls", async () => {
  const fetch = stubFetch({
    [`GET /api/v1/sessions/${thread}/usage`]: () => ({
      runs: 2,
      working: 0,
      truncated: true,
      usage: { model_calls: 7 },
      agents: [
        { agent: "lead", runs: 1, usage: { model_calls: 6 } },
        { agent: "editor", runs: 1, usage: { model_calls: 1 } },
      ],
      context: { run: "child", agent: "editor", model: "small-model", tokens: 12, window: 60 },
    }),
  });
  try {
    const tool: ResponseTool = {
      type: "tool",
      name: "mcp__notes__read",
      id: "t",
      input: {},
      depth: 0,
      kind: "tool",
      status: "done",
      content: [],
    };
    const response: ResponseState = {
      status: "done",
      tools: {},
      partial: {},
      content: [
        tool,
        {
          ...tool,
          hidden: true,
          id: "p",
          content: [{ ...tool, id: "c", name: "mcp__private__read" }],
        },
      ],
    };
    render(<ContextSection thread={thread} runs={[usageRun]} responses={[response]} />);
    const row = screen.getByTestId("panel-context");
    await waitFor(() => assert.match(row.textContent ?? "", /@editor.*small-model.*20%/));
    fireEvent.click(row);
    const info = screen.getByTestId("panel-context-breakdown");
    assert.match(info.textContent ?? "", /12 of 60 tokens/);
    assert.match(info.textContent ?? "", /Session usage \(partial\)Model calls7/);
    assert.match(info.textContent ?? "", /@editor · 1 call/);
    // An agent's calls open under the console's chevron; the browser's triangle is hidden (DES-096).
    const agent = info.querySelector<HTMLElement>('summary[data-agent-usage="editor"]');
    assert.ok(agent?.querySelector("svg[aria-hidden]"), "the disclosure draws the chevron");
    assert.match(agent?.className ?? "", /(^| )list-none( |$)/);
    assert.match(agent?.className ?? "", /\[&::-webkit-details-marker\]:hidden/);
    assert.match(info.textContent ?? "", /mcp__notes__read/);
    assert.doesNotMatch(info.textContent ?? "", /compaction|gpt-4o|private/i);
  } finally {
    fetch.restore();
  }
});

test("host-backed files do not imply isolation or offer a new command", async () => {
  const { fetch } = environment(
    () => boxes({ isolated: false, commands: false }),
    summarize([], {}),
  );
  try {
    const row = screen.getByTestId("panel-sandbox");
    await waitFor(() => assert.match(row.textContent ?? "", /On this server/));
    fireEvent.click(row);
    assert.ok(screen.getByText(/no isolated instance/));
    assert.equal(screen.queryByRole("button", { name: words.openTerminal }), null);
  } finally {
    fetch.restore();
  }
});
