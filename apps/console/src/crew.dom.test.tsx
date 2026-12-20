import assert from "node:assert/strict";
import { afterEach, test } from "node:test";
import { defaultCopy } from "@humagen/components";
import { ListChecksIcon, WebSurface } from "@humagen/renderweb";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import type {
  AgentEvaluationHealth,
  GitHubRepository,
  StorePackage,
} from "../../../packages/client/src/generated/types.ts";
import { Agents } from "./Agents.tsx";
import { type AgentJob, keepCrew } from "./agentJobs.ts";
import type { Client, Group, Revision, Settings } from "./api.ts";
import { stubFetch } from "./dom.ts";
import { GitHubRepositories } from "./GitHubRepositories.tsx";
import { GitHubRules } from "./GitHubRules.tsx";
import { InstalledClientSetup } from "./InstalledClientSetup.tsx";
import type { Route } from "./route.ts";
import { ScheduleForm } from "./Schedules.tsx";
import { coordinatorFrom, DetailsTab } from "./SessionPanel.tsx";
import { SessionHandoff } from "./WhoAnswers.tsx";
import { SessionWorkbench } from "./Workbench.tsx";

// RFC 0019 slice 4 in the console: the Agents table, the pickers, Agent
// assignments, Who coordinates and the repository's Review warning.

const table = defaultCopy.agentOperations.table;
const assignments = defaultCopy.preferences.platformAgents;

let net: ReturnType<typeof stubFetch> | undefined;
afterEach(() => {
  cleanup();
  net?.restore();
  net = undefined;
  keepCrew({ jobs: {}, builtin: [] });
  keepCrew({ fallback: "" });
});

const agent = (name: string, pkg?: string, extra: Partial<Revision["spec"]> = {}): Revision => ({
  rev: 1,
  spec: {
    name,
    description: `${name} does its job.`,
    provider: "offline",
    model: "offline",
    system_prompt: "Do it.",
    access: { spawn: [] },
    ...extra,
  },
  created_at: "2026-12-01T00:00:00Z",
  created_by: "humagen",
  hash: name,
  ...(pkg ? { package: { name: pkg, version: "v1", latest: "v1" } } : {}),
});

/** A workspace's crew, each with its job as GET /api/v1/agents marks it. */
const crew: [Revision, AgentJob][] = [
  [agent("humagen", "humagen/entry"), "coordinator"],
  [agent("approver", "humagen/system"), "approval"],
  [agent("housekeeper", "humagen/system"), "housekeeper"],
  [agent("skill-runner", "humagen/review"), "skill_runner"],
  [agent("humagen-writer", "humagen/core"), "specialist"],
  [agent("field-notes"), "custom"],
];
const agents = crew.map(([r]) => r);
const jobs = Object.fromEntries(crew.map(([r, job]) => [r.spec.name, job]));
const roles = ["approver", "housekeeper", "skill-runner"];
/**
 * The same crew as a current server lists it: the platform roles are
 * `specialist`, as its reviewers are, and its `builtin` names them.
 */
const currentJobs: Record<string, AgentJob> = {
  ...jobs,
  ...Object.fromEntries(roles.map((role) => [role, "specialist" as const])),
};
const builtin = [...roles, "humagen-writer", "humagen"];

const untested = (name: string): AgentEvaluationHealth => ({
  agent: name,
  status: "untested",
  samples: 0,
  passed: 0,
  pass_rate: 0,
  results: [],
  flagged: 0,
});

/** The card that opens an agent's home, by its handle. */
const rowOf = (name: string) =>
  document.querySelector(`a[href="/agents/${name}"]`)?.closest("article") ?? null;

test("Agents tags each agent's job, and the workspace's own carries none", async () => {
  keepCrew({ jobs });
  net = stubFetch({
    "GET /api/v1/agent-roster": () => ({ controls: {}, window_days: 31 }),
    ...Object.fromEntries(
      agents.map((a) => [`GET /api/v1/agents/${a.spec.name}/health`, () => untested(a.spec.name)]),
    ),
  });
  render(
    <Agents
      operational
      agents={agents}
      stats={new Map()}
      canWrite
      onOpen={() => {}}
      onNew={() => {}}
    />,
  );
  await waitFor(() => assert.ok(rowOf("field-notes")));
  // A card's tags are outlined (Tag); its health is a Pill, which is not.
  const tags = (name: string) =>
    [...(rowOf(name)?.querySelectorAll("span.rounded-full.border") ?? [])].map(
      (t) => t.textContent,
    );
  assert.deepEqual(tags("humagen"), [table.jobs.coordinator]);
  assert.deepEqual(tags("approver"), [table.jobs.approval]);
  assert.deepEqual(tags("housekeeper"), [table.jobs.housekeeper]);
  assert.deepEqual(tags("skill-runner"), [table.jobs.skill_runner]);
  assert.deepEqual(tags("humagen-writer"), [table.jobs.specialist]);
  assert.deepEqual(tags("field-notes"), []);
  // Names are shown names, never handles.
  assert.ok(screen.getByRole("link", { name: /^Humagen Writer/ }));
});

test("Agents shows a Health Pill on every card, the flagged count and the last day as figures", async () => {
  keepCrew({ jobs });
  const writer = "humagen-writer";
  const day: Group = {
    name: writer,
    runs: 3,
    completed: 2,
    failed: 1,
    stopped: 0,
    active: 0,
    completed_alone: 2,
    needed_person: 0,
    human_help_unknown: 0,
    step_limited: 0,
    avg_ms: 1000,
    handoffs_out: 0,
    p50_ms: 1000,
    p95_ms: 2000,
    usage: {
      model_calls: 3,
      tokens: 100,
      spend: 40_000,
      unpriced_calls: 0,
      other_currency_runs: 0,
    },
  };
  net = stubFetch({
    "GET /api/v1/agent-roster": () => ({
      controls: {
        [writer]: { paused: false, version: 1, manager: "ada", manager_name: "Ada Lovelace" },
        "field-notes": {
          paused: false,
          version: 1,
          last_run_at: new Date(Date.now() - 3 * 86_400_000).toISOString(),
        },
      },
      window_days: 31,
    }),
    ...Object.fromEntries(
      agents.map((a) => [`GET /api/v1/agents/${a.spec.name}/health`, () => untested(a.spec.name)]),
    ),
    [`GET /api/v1/agents/${writer}/health`]: () => ({
      ...untested(writer),
      status: "needs_review",
      samples: 4,
      passed: 2,
      pass_rate: 50,
      flagged: 2,
    }),
    // A health that cannot be read is Unknown, never healthy.
    "GET /api/v1/agents/approver/health": () => new Response("{}", { status: 500 }),
  });
  render(
    <Agents
      operational
      agents={agents}
      stats={new Map([[writer, day]])}
      canWrite
      onOpen={() => {}}
      onNew={() => {}}
    />,
  );
  const health = defaultCopy.agentHealth.status;
  await waitFor(() => {
    // Every card has its Pill once its health is read.
    for (const a of agents) {
      assert.ok(rowOf(a.spec.name), a.spec.name);
      assert.equal(rowOf(a.spec.name)!.querySelector(".aui-skeleton"), null);
    }
  });
  assert.match(rowOf(writer)?.textContent ?? "", new RegExp(`${health.needs_review} 50%`));
  assert.match(rowOf("approver")?.textContent ?? "", new RegExp(table.unknown));
  assert.match(rowOf("field-notes")?.textContent ?? "", new RegExp(health.untested));
  const flagged = within(rowOf(writer)!).getByRole("link", { name: table.flagged(2) });
  assert.equal(flagged.getAttribute("href"), `/agents/${writer}/evals`);
  // The last day is the card's figures: its runs, the share that succeeded and spend.
  const words = defaultCopy.agentOperations;
  const figure = (name: string, label: string) =>
    [...(rowOf(name)?.querySelectorAll("dt") ?? [])].find((dt) => dt.textContent === label)
      ?.nextElementSibling?.textContent;
  assert.equal(figure(writer, words.runs), "3");
  assert.equal(figure(writer, words.success), "67%");
  assert.equal(figure(writer, words.spend), "$0.04");
  // With no run today, when it last ran; with none known, nothing more than its figures.
  assert.match(rowOf("field-notes")?.textContent ?? "", /Last ran 3 days ago/);
  assert.equal(figure("humagen", words.runs), "0");
  assert.doesNotMatch(rowOf("humagen")?.textContent ?? "", /Last ran/);
});

test("the schedule form offers no platform role and starts on the workspace default, else the entry agent", async () => {
  keepCrew({ jobs });
  keepCrew({ fallback: "field-notes" });
  net = stubFetch({
    "GET /api/v1/clients": () => ({ clients: [], caps: { max: 10, max_per_surface: 10 } }),
    "POST /api/v1/schedules": (body) => body,
  });
  const form = render(
    <ScheduleForm agents={agents} projects={[]} onClose={() => {}} onSaved={() => {}} />,
  );
  const menu = screen.getByRole("button", { name: "Agent: field-notes" });
  fireEvent.click(menu);
  const offered = within(await screen.findByRole("listbox", { name: "Agent" }))
    .getAllByRole("option")
    .map((o) => o.textContent);
  assert.deepEqual(offered, ["humagen", "humagen-writer", "field-notes"]);
  form.unmount();
  // No workspace default: the entry agent, never the approval agent first by name.
  keepCrew({ fallback: "" });
  render(<ScheduleForm agents={agents} projects={[]} onClose={() => {}} onSaved={() => {}} />);
  assert.ok(screen.getByRole("button", { name: "Agent: humagen" }));
  fireEvent.change(screen.getByLabelText("Name"), { target: { value: "daily" } });
  fireEvent.change(screen.getByLabelText("What to ask"), { target: { value: "Sum up." } });
  fireEvent.click(screen.getByRole("button", { name: "Create Schedule" }));
  await waitFor(() =>
    assert.equal(
      (net?.seen.find((r) => r.method === "POST")?.body as { agent: string } | undefined)?.agent,
      "humagen",
    ),
  );
});

const githubClient = {
  id: "gh",
  name: "GitHub",
  surface: "github",
  agents: ["*"],
  default_agent: "humagen",
  enabled: true,
  github: { automations: [] },
} as unknown as Client;

/** The agents a GitHub rule's picker offers, once the list it reads is in. */
async function ruleAgents(): Promise<string[]> {
  render(<GitHubRules client={githubClient} canWrite onChanged={() => {}} />);
  // The jobs come with the list the rules read.
  await waitFor(() =>
    assert.equal(
      net?.seen.some((r) => r.path === "/api/v1/agents"),
      true,
    ),
  );
  fireEvent.click(await screen.findByRole("button", { name: "Add Rule" }));
  const pick = (await screen.findByLabelText("Agent")) as HTMLSelectElement;
  await waitFor(() => assert.ok([...pick.options].some((o) => o.value === "field-notes")));
  assert.equal(pick.value, "field-notes", "the workspace default is chosen first");
  const offered = [...pick.options].map((o) => o.value);
  cleanup();
  return offered;
}

/** The agents a session's handoff menu offers, by handle, in its order. */
function handoffAgents(): (string | undefined)[] {
  render(
    <SessionHandoff
      thread="s_1"
      coordinator="humagen"
      agents={agents.map((a) => ({ name: a.spec.name }))}
      onHandedOff={() => {}}
    />,
  );
  // The agents a person may pick to hand to, by the name people see, before Hand Off asks.
  fireEvent.click(screen.getByRole("button", { name: defaultCopy.whoAnswers.handOffLabel }));
  const offered = within(screen.getByRole("listbox"))
    .getAllByRole("option")
    .map((o) => o.getAttribute("aria-label")?.match(/@([\w-]+)/)?.[1]);
  cleanup();
  return offered;
}

/** The agents a client's default agent may be. */
async function clientDefaults(): Promise<string[]> {
  render(
    <InstalledClientSetup client={{ ...githubClient, default_agent: "" }} onChanged={() => {}} />,
  );
  const defaults = (await screen.findByLabelText("Default agent")) as HTMLSelectElement;
  await waitFor(() => assert.equal(defaults.disabled, false));
  const offered = [...defaults.options].map((o) => o.value);
  cleanup();
  return offered;
}

test("on an older server, a GitHub rule, a session's handoff and a client's default never offer a platform role", async () => {
  keepCrew({ jobs: {} });
  keepCrew({ fallback: "field-notes" });
  net = stubFetch({
    "GET /api/v1/agents": () => ({ agents, jobs }),
    "GET /api/v1/projects": () => ({ projects: [] }),
  });
  assert.deepEqual(await ruleAgents(), ["humagen", "humagen-writer", "field-notes"]);
  assert.deepEqual(handoffAgents(), ["field-notes", "humagen-writer"]);
  const named = await clientDefaults();
  for (const role of roles) assert.ok(!named.includes(role), `${role} is not offered`);
  assert.ok(named.includes("field-notes"));
});

test("on a current server, a GitHub rule and a client's default offer the platform roles, and a session's handoff never does", async () => {
  // RFC 0021: a role may take other work, so a worker picker offers it; the
  // server refuses to hand a session to one, so the handoff leaves it out.
  keepCrew({ jobs: {} });
  keepCrew({ fallback: "field-notes" });
  net = stubFetch({
    "GET /api/v1/agents": () => ({ agents, jobs: currentJobs, builtin }),
    "GET /api/v1/projects": () => ({ projects: [] }),
  });
  assert.deepEqual(await ruleAgents(), [
    "humagen",
    "approver",
    "housekeeper",
    "skill-runner",
    "humagen-writer",
    "field-notes",
  ]);
  assert.deepEqual(handoffAgents(), ["field-notes", "humagen-writer"]);
  const named = await clientDefaults();
  for (const role of roles) assert.ok(named.includes(role), `${role} is offered`);
});

const settings: Settings = {
  history: "recent",
  history_limit: 20000,
  title_agent: "",
  memory_agent: "",
  triage_agent: "",
  memory_auto_approve: false,
  router: { enabled: false, provider: "", model: "" },
};

const week = {
  housekeeping: {
    daily_runs: 2000,
    daily_spend_micros: 5_000_000,
    today_runs: 3,
    today_spend_micros: 1_000,
    jobs: [
      { job: "naming", runs: 40, spend_micros: 20_000, capped: true },
      { job: "memory", runs: 2, spend_micros: 10_000, capped: true },
      { job: "summaries", runs: 1, spend_micros: 5_000, capped: true },
      { job: "approval", runs: 6, spend_micros: 30_000, capped: true },
      { job: "triage", runs: 0, spend_micros: 0, capped: false },
    ],
  },
  scopes: [],
};

test("Who coordinates names the agent that answers the session and where that is set", () => {
  const from = defaultCopy.workbench.coordination.from;
  assert.equal(coordinatorFrom("thread"), from.thread);
  assert.equal(coordinatorFrom("client"), from.client);
  assert.equal(coordinatorFrom("project:Field"), from.project);
  assert.equal(coordinatorFrom("project:~"), from.workspace);
  assert.equal(coordinatorFrom("entry"), from.entry);
  assert.equal(coordinatorFrom("elsewhere"), undefined);
  const details = (coordinator?: { agent: string; from: string }) =>
    render(
      <SessionWorkbench
        runs={[]}
        thread="s_coord"
        view={{ panel: "details" }}
        onView={() => {}}
        onClose={() => {}}
        coordinator={coordinator}
        tabs={[
          {
            id: "details",
            label: defaultCopy.workbench.tab.details,
            icon: ListChecksIcon,
            view: DetailsTab,
          },
        ]}
      />,
    );
  details({ agent: "lead", from: "thread" });
  const section = screen.getByRole("region", { name: defaultCopy.workbench.coordination.title });
  assert.match(section.textContent ?? "", new RegExp(`Lead${from.thread}`));
  // Not the entry agent from the branding: the session's own answer.
  assert.doesNotMatch(section.textContent ?? "", /Humagen/);
  cleanup();
  details({ agent: "humagen", from: "project:~" });
  assert.match(
    screen.getByRole("region", { name: defaultCopy.workbench.coordination.title }).textContent ??
      "",
    new RegExp(from.workspace),
  );
  cleanup();
  // Nobody coordinates: no agent is named in its place.
  details(undefined);
  assert.equal(
    screen.queryByRole("region", { name: defaultCopy.workbench.coordination.title }),
    null,
  );
});

test("a repository with automatic review on warns when Review is not installed, and Install Review opens it in the Store", async () => {
  const words = defaultCopy.githubRepos;
  const on = { opened: true, pushes: false };
  const repo: GitHubRepository = {
    repository: "acme/api",
    version: 0,
    installed: true,
    auto_review: on,
    repo_context: {},
    agent: "code-reviewer",
    cross_surface_reads: true,
  };
  const review: StorePackage = {
    name: "humagen/review",
    title: "Review",
    description: "Reviews pull requests.",
    version: "v1",
    installed: false,
    missing: ["code-reviewer"],
    agents: [
      {
        name: "code-reviewer",
        description: "Leads reviews.",
        installed: false,
        customized: false,
        update_available: false,
        taken: false,
        provider: "anthropic",
        model: "claude",
        fallbacks: [],
        tools: [],
        access: { spawn: [] },
        surfaces: [],
      } as unknown as StorePackage["agents"][number],
    ],
  };
  net = stubFetch({
    "GET /api/v1/clients/gh/repositories": () => ({
      repositories: [repo],
      defaults: { auto_review: on, agent: "code-reviewer", repo_context: {} },
      listed: true,
    }),
    "GET /api/v1/clients/gh/repositories/acme/api": () => repo,
    "GET /api/v1/clients": () => ({
      clients: [
        {
          id: "gh",
          name: "GitHub",
          surface: "github",
          agents: ["*"],
          default_agent: "code-reviewer",
        },
      ],
      caps: { max: 10, max_per_surface: 10 },
    }),
    "GET /api/v1/agents": () => ({ agents, jobs }),
    "GET /api/v1/store/packages": () => ({ packages: [review] }),
  });
  const opened: Route[] = [];
  render(
    <WebSurface>
      <GitHubRepositories
        client="gh"
        repo="acme/api"
        canWrite
        onNavigate={(route) => opened.push(route)}
      />
    </WebSurface>,
  );
  assert.ok(await screen.findByText(words.notInstalled("Review")));
  const install = screen.getByRole("link", { name: words.install("Review") });
  assert.equal(install.getAttribute("href"), "/agent-store/humagen/review");
  fireEvent.click(install);
  assert.deepEqual(opened, [{ page: "agent-store", package: "humagen/review" }]);
  // Automatic review off: nothing reviews, so nothing is missing.
  fireEvent.change(screen.getByLabelText(words.form.review), { target: { value: "off" } });
  await waitFor(() => assert.equal(screen.queryByText(words.notInstalled("Review")), null));
  assert.equal(screen.queryByRole("link", { name: words.install("Review") }), null);
});
