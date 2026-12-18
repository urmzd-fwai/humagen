import assert from "node:assert/strict";
import { afterEach, test } from "node:test";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { AgentDetail } from "./AgentDetail.tsx";
import type { Run } from "./adapter.ts";
import type { Note, ProjectView, Revision } from "./api.ts";
import { stubFetch } from "./dom.ts";

const writer: Revision = {
  rev: 2,
  spec: {
    name: "humagen-writer",
    description: "Writes a document.",
    provider: "offline",
    model: "offline",
    system_prompt: "Write it.",
    access: { spawn: [] },
  },
  created_at: new Date().toISOString(),
  created_by: "humagen",
  hash: "h2",
};
const field: ProjectView = {
  name: "Field",
  kind: "team",
  members: [{ who: "*", role: "member" }],
  visibility: "workspace",
  experts: [],
  agents: { enable: [] },
  access: { role: "owner", from: "", via: "projects:govern" },
  actions: [],
  version: 1,
  created_at: new Date().toISOString(),
  updated_at: new Date().toISOString(),
  depth: 1,
  path: [{ name: "Field", kind: "team" }],
  children: 0,
  conversations: 0,
  active: 0,
  schedules: 0,
  notes: 0,
  proposed: 0,
  unread: 0,
  row_agents: [],
  mine: false,
};
const personal: ProjectView = {
  ...field,
  name: "personal-ada",
  title: "Personal",
  personal_owner: "ada",
  path: [{ name: "personal-ada", kind: "team" }],
};
const older: Revision = {
  ...writer,
  rev: 1,
  hash: "h1",
  spec: { ...writer.spec, system_prompt: "Write." },
};
const notes: Note[] = [
  {
    id: "n1",
    text: "Releases go out on Tuesdays.",
    source: "person",
    status: "approved",
    by: "ada",
    at: new Date().toISOString(),
  },
];

let net: ReturnType<typeof stubFetch> | undefined;
afterEach(() => {
  cleanup();
  net?.restore();
  net = undefined;
});

function open(
  builtin: boolean,
  onHomed: () => void = () => {},
  revision = writer,
  canWrite = true,
  home?: string,
) {
  net = stubFetch({
    "PUT /api/v1/agents/humagen-writer": (body) => ({
      ...revision,
      rev: revision.rev + 1,
      spec: (body as { spec: Revision["spec"] }).spec,
    }),
    "PUT /api/v1/agents/humagen-writer/home": (body) => ({
      agent: "humagen-writer",
      home: (body as { project: string }).project,
      enabled_in: [],
    }),
    "GET /api/v1/agents/humagen-writer/history": () => ({ revisions: [writer, older] }),
    "GET /api/v1/agents/humagen-writer/memory": () => ({ notes }),
    "POST /api/v1/agents/humagen-writer/memory": () => ({ id: "n2" }),
    "DELETE /api/v1/agents/humagen-writer/memory/n1": () => undefined,
  });
  const noop = () => {};
  render(
    <AgentDetail
      revision={revision}
      agents={[revision]}
      sources={[]}
      suites={[]}
      rules={[]}
      alerts={[]}
      stats={undefined}
      tree={[field, personal]}
      home={home}
      personalProject="personal-ada"
      canWrite={canWrite}
      builtin={builtin}
      canEval={false}
      canAlert={false}
      onBack={noop}
      onChanged={noop}
      onRulesChanged={noop}
      onSuitesChanged={noop}
      onOpenRun={noop}
      onHomed={onHomed}
    />,
  );
}

// An agent's settings are sections in a grouped list (DES-081); who can use it is Sharing.
const tab = (name: string) =>
  fireEvent.click(
    screen.getByRole("link", {
      name: new RegExp(`^${name === "Access" ? "Sharing" : name}`),
    }),
  );

test("a built-in agent: the spec cannot be changed or saved, nor its access; its memory can", async () => {
  open(true);
  assert.ok(screen.getByTestId("agent-locked"));
  assert.ok(!screen.queryByRole("button", { name: /Save as Revision/ }));
  const prompt = screen.getByLabelText("System prompt") as HTMLTextAreaElement;
  assert.ok(prompt.readOnly);
  assert.equal(prompt.disabled, false);
  prompt.select();
  assert.equal(prompt.selectionEnd, prompt.value.length);

  tab("Access");
  assert.equal(
    (
      screen.getByRole("checkbox", {
        name: "Use the requester's connections",
      }) as HTMLInputElement
    ).disabled,
    true,
  );
  const access = screen.getByRole("button", {
    name: "Who can use it: Workspace",
  }) as HTMLButtonElement;
  assert.ok(access.disabled, "the platform's own agents are the workspace's");

  tab("Model");
  const model = screen.getByRole("button", {
    name: "Model, primary: offline",
  }) as HTMLButtonElement;
  assert.ok(model.disabled);

  tab("Revisions");
  await screen.findByText("Revision 1");
  assert.ok(!screen.queryByRole("button", { name: /^More for revision/ }));
  assert.ok(!screen.queryByRole("menuitem", { name: /Restore as Revision/ }));

  tab("Memory");
  await screen.findByDisplayValue("Releases go out on Tuesdays.");
  const add = screen.getByRole("textbox", { name: "Add a note" });
  fireEvent.change(add, { target: { value: "Ship on Fridays." } });
  fireEvent.keyDown(add, { key: "Enter" });
  await waitFor(() =>
    assert.ok(
      net!.seen.some(
        (r) => r.method === "POST" && r.path === "/api/v1/agents/humagen-writer/memory",
      ),
    ),
  );
  fireEvent.click(screen.getByRole("button", { name: "Forget: Releases go out on Tuesdays." }));
  await waitFor(() =>
    assert.ok(
      net!.seen.some(
        (r) => r.method === "DELETE" && r.path === "/api/v1/agents/humagen-writer/memory/n1",
      ),
    ),
  );
  assert.ok(!net!.seen.some((r) => r.method === "PUT"), "nothing revised the agent");
});

test("personal connection access stays off until the agent revision is explicitly saved", async () => {
  open(false, () => {}, { ...writer, spec: { ...writer.spec, tools: ["file_read"] } });
  tab("Access");
  const grant = screen.getByRole("checkbox", {
    name: "Use the requester's connections",
  }) as HTMLInputElement;
  assert.equal(grant.checked, false);
  fireEvent.click(grant);
  assert.equal(
    net!.seen.some((request) => request.method === "PUT"),
    false,
  );
  assert.equal(screen.queryByText("Approve person_tools first"), null);
  fireEvent.click(screen.getByRole("button", { name: "Save as Revision 3" }));
  await waitFor(() => assert.ok(net!.seen.some((request) => request.method === "PUT")));
  const body = net!.seen.find((request) => request.method === "PUT")?.body as {
    expected_rev: number;
    spec: Revision["spec"];
  };
  assert.equal(body.expected_rev, 2);
  assert.deepEqual(body.spec.tools, ["file_read", "person_tools"]);
  assert.equal(
    screen.getByRole("link", { name: "Review Plugins" }).getAttribute("href"),
    "/connections",
  );
});

test("readers cannot grant personal connection access", () => {
  open(false, () => {}, writer, false);
  tab("Access");
  assert.equal(
    (
      screen.getByRole("checkbox", {
        name: "Use the requester's connections",
      }) as HTMLInputElement
    ).disabled,
    true,
  );
  assert.equal(screen.queryByRole("button", { name: /Save as Revision/ }), null);
});

test("the same agent, not built in: editing makes a save, and an older revision can be restored", async () => {
  open(false);
  assert.ok(!screen.queryByTestId("agent-locked"));
  const save = screen.getByRole("button", { name: "Save as Revision 3" }) as HTMLButtonElement;
  assert.ok(save.disabled, "nothing to save yet");
  fireEvent.change(screen.getByLabelText("System prompt"), { target: { value: "Write it well." } });
  assert.ok(!save.disabled);

  tab("Model");
  assert.ok(
    !(screen.getByRole("button", { name: "Model, primary: offline" }) as HTMLButtonElement)
      .disabled,
  );
  tab("Revisions");
  fireEvent.click(await screen.findByRole("button", { name: "More for revision 1" }));
  assert.ok(await screen.findByRole("menuitem", { name: "Restore as Revision 3" }));
});

test("Access shows Workspace, Private or Members of its project, from the agent's home", () => {
  for (const [home, shown] of [
    [undefined, "Who can use it: Workspace"],
    ["~", "Who can use it: Workspace"],
    ["personal-ada", "Who can use it: Private"],
    ["Field", "Who can use it: Members of Field"],
  ] as const) {
    open(false, () => {}, writer, true, home);
    tab("Access");
    assert.ok(screen.getByRole("button", { name: shown }), `home ${home}`);
    cleanup();
    net?.restore();
  }
});

test("choosing Private sends the Personal project, Workspace sends ~, and no move warns of losing the agent", async () => {
  let homed = 0;
  open(false, () => homed++, writer, true, "Field");
  tab("Access");
  fireEvent.click(screen.getByRole("button", { name: "Who can use it: Members of Field" }));
  // The settings' Section picker is a select of its own; only the access menu's options count.
  const offered = (await screen.findAllByRole("option"))
    .filter((o) => !o.closest("select"))
    .map((o) => o.textContent ?? "");
  assert.equal(offered.length, 3);
  assert.match(offered[0]!, /^Private/);
  assert.match(offered[1]!, /^Workspace/);
  assert.match(offered[2]!, /^Members of Field/);
  assert.equal(screen.queryByText(/will lose|places? will|Available in/), null);
  fireEvent.click(screen.getByRole("option", { name: /^Private/ }));
  const homes = () =>
    net!.seen
      .filter((r) => r.method === "PUT" && r.path === "/api/v1/agents/humagen-writer/home")
      .map((r) => r.body);
  await waitFor(() => assert.deepEqual(homes(), [{ project: "personal-ada" }]));
  await waitFor(() => assert.equal(homed, 1));
  // The pick shows until the agent list is read again.
  fireEvent.click(screen.getByRole("button", { name: "Who can use it: Private" }));
  fireEvent.click(await screen.findByRole("option", { name: /^Workspace/ }));
  await waitFor(() => assert.deepEqual(homes(), [{ project: "personal-ada" }, { project: "~" }]));
  await waitFor(() => assert.equal(homed, 2));
});

test("a reader sees who sees the agent and cannot change it", () => {
  open(false, () => {}, writer, false, "personal-ada");
  tab("Access");
  const access = screen.getByRole("button", {
    name: "Who can use it: Private",
  }) as HTMLButtonElement;
  assert.ok(access.disabled);
});

test("the agent directory shows health on every row, no agent state, and offers agent changes through the builder", async () => {
  const { Agents } = await import("./Agents.tsx");
  const { defaultCopy } = await import("@humagen/components");
  net = stubFetch({
    "GET /api/v1/agent-roster": () => ({
      controls: { "humagen-writer": { paused: false, version: 3, state: "watching" } },
      window_days: 31,
    }),
    "GET /api/v1/agents/humagen-writer/health": () => ({
      agent: "humagen-writer",
      status: "untested",
      samples: 0,
      passed: 0,
      pass_rate: 0,
      results: [],
    }),
  });
  let building = false;
  render(
    <Agents
      operational
      agents={[writer]}
      stats={new Map()}
      canWrite
      onOpen={() => {}}
      onNew={() => {}}
      onBuild={() => {
        building = true;
      }}
    />,
  );
  // Health always shows: an agent with no checked runs says so, never Healthy.
  assert.ok(await screen.findByRole("link", { name: /Humagen Writer/ }));
  assert.ok(await screen.findByText(defaultCopy.agentHealth.status.untested));
  assert.equal(screen.queryByText(defaultCopy.agentHealth.status.healthy), null);
  // An agent has no state: the roster's "watching" is not shown and cannot be filtered on.
  assert.equal(screen.queryByRole("combobox", { name: defaultCopy.agentOperations.filter }), null);
  assert.equal(screen.queryByText(defaultCopy.agentOperations.directoryStates.watching), null);
  assert.equal(screen.queryByRole("button", { name: defaultCopy.agentOperations.pauseAll }), null);
  assert.equal(screen.queryByRole("button", { name: defaultCopy.agentOperations.build }), null);
  fireEvent.click(screen.getByRole("button", { name: defaultCopy.agentOperations.newAgent }));
  assert.equal(building, true);
  assert.equal(
    net.seen.some((request) => request.method !== "GET"),
    false,
  );
});

test("an agent's row counts its working and waiting sessions, each opening them, and shows no state", async () => {
  const { Agents } = await import("./Agents.tsx");
  const state = {
    paused: false,
    version: 1,
    updated_at: "2026-10-01T00:00:00Z",
    updated_by: "ada",
  };
  net = stubFetch({
    "GET /api/v1/agent-roster": () => ({
      controls: { "humagen-writer": { ...state, state: "needs_review", effective_paused: false } },
      window_days: 31,
    }),
  });
  const at = "2026-10-26T10:00:00Z";
  const run = (id: string, status: Run["status"]): Run => ({
    id,
    tag_id: id,
    tenant: "test",
    agent: "humagen-writer",
    rev: 1,
    origin: "api",
    text: id,
    root: id,
    depth: 0,
    thread: id,
    lease: 0,
    granted: 0,
    spent: 0,
    calls: 0,
    status,
    created_at: at,
    updated_at: at,
  });
  render(
    <Agents
      operational
      agents={[writer]}
      stats={new Map()}
      runs={[
        run("r1", "running"),
        run("r2", "parked"),
        run("r3", "parked"),
        run("r4", "completed"),
      ]}
      canWrite
      onOpen={() => {}}
      onNew={() => {}}
    />,
  );
  const row = (await screen.findByRole("link", { name: /Humagen Writer/ })).closest("article");
  await waitFor(() => assert.ok(net?.seen.some((r) => r.path.includes("agent-roster"))));
  assert.doesNotMatch(row?.textContent ?? "", /Needs review/);
  const links = [...(row?.querySelectorAll("a") ?? [])].map((a) => [
    a.textContent,
    a.getAttribute("href"),
  ]);
  // The card opens the agent's home; each count, under its label, opens those sessions.
  assert.deepEqual(links, [
    ["Humagen Writer", "/agents/humagen-writer"],
    ["1", "/sessions?status=working&agent=humagen-writer"],
    ["2", "/sessions?status=waiting&agent=humagen-writer"],
  ]);
  const figure = (label: string) =>
    [...(row?.querySelectorAll("dt") ?? [])].find((dt) => dt.textContent === label)
      ?.nextElementSibling?.textContent;
  assert.equal(figure("Working"), "1");
  assert.equal(figure("Waiting"), "2");
});

test("an agent's Overview sends a skill review to its Skills, even with the current revision", async () => {
  const { AgentOperations } = await import("./AgentOperations.tsx");
  net = stubFetch({
    "GET /api/v1/agent-roster": () => ({
      controls: {
        "humagen-writer": {
          paused: false,
          version: 1,
          state: "needs_review",
          needs_skill_review: true,
          effective_paused: false,
        },
      },
      window_days: 31,
    }),
    "GET /api/v1/agents/humagen-writer/skills": () => ({
      agent: "humagen-writer",
      agent_revision: 2,
      version: 1,
      skills: [{ id: "published-exact", version: 1 }],
    }),
    "GET /api/v1/agent-setups/humagen-writer": () => new Response(null, { status: 404 }),
  });
  render(
    <AgentOperations name="humagen-writer" revision={2} canReadRuns canWrite onRun={() => {}} />,
  );
  const review = await screen.findByRole("link", { name: "Review Default Skills" });
  // The Always skills are on Skills; Context holds only the sources it reads.
  assert.equal(review.getAttribute("href"), "/agents/humagen-writer/skills");
  assert.ok(screen.getByText("Needs Review"));
});

test("directory search and the single builder action preserve opening and creation permissions", async () => {
  const { Agents } = await import("./Agents.tsx");
  const agents = Array.from({ length: 7 }, (_, i) => ({
    ...writer,
    spec: { ...writer.spec, name: `writer-${i}`, description: `Document ${i}` },
  }));
  let opened = "";
  let built = 0;
  let created = 0;
  const props = {
    agents,
    stats: new Map(),
    onOpen: (name: string) => {
      opened = name;
    },
    onBuild: () => {
      built++;
    },
    onNew: () => {
      created++;
    },
  };
  const view = render(<Agents {...props} canWrite />);
  fireEvent.change(screen.getByRole("searchbox", { name: "Find an agent" }), {
    target: { value: "Document 3" },
  });
  assert.ok(!screen.queryByRole("link", { name: /Writer 2/ }));
  fireEvent.click(screen.getByRole("link", { name: /Writer 3/ }));
  assert.equal(opened, "writer-3");
  fireEvent.click(screen.getByRole("button", { name: "New Agent" }));
  assert.equal(built, 1);
  assert.equal(created, 0);
  fireEvent.click(screen.getByRole("button", { name: "Clear search" }));
  assert.ok(screen.getByRole("link", { name: /Writer 2/ }));
  view.rerender(<Agents {...props} canWrite={false} />);
  assert.ok(screen.getByRole("button", { name: "New Agent" }));
  assert.ok(!screen.queryByRole("button", { name: "Agent actions" }));
  assert.ok(!screen.queryByRole("button", { name: "Build With the Builder" }));
  view.rerender(<Agents {...props} onBuild={undefined} canWrite={false} />);
  assert.equal(screen.queryByRole("button", { name: "New Agent" }), null);
});

test("a row opens its agent once from its link, and a modified click leaves it to the browser", async () => {
  const { Agents } = await import("./Agents.tsx");
  const opened: string[] = [];
  render(
    <Agents
      agents={[{ ...writer, spec: { ...writer.spec, name: "a" } }]}
      stats={new Map()}
      canWrite={false}
      onOpen={(name) => opened.push(name)}
      onNew={() => {}}
    />,
  );
  const link = screen.getByRole("link", { name: "A" });
  link.focus();
  assert.equal(document.activeElement === link, true);
  assert.equal(link.getAttribute("href"), "/agents/a");
  fireEvent.click(link);
  assert.deepEqual(opened, ["a"]);
  fireEvent.click(link, { metaKey: true });
  assert.deepEqual(opened, ["a"], "a new tab is the browser's to open");
});
