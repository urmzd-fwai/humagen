import assert from "node:assert/strict";
import { afterEach, test } from "node:test";
import { defaultCopy } from "@humagen/components";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { AgentDetail } from "./AgentDetail.tsx";
import type { AgentSpec, Revision } from "./api.ts";
import { stubFetch } from "./dom.ts";

const copy = defaultCopy.agentSkills;
const title = copy.title;
const addButton = `${copy.add}: ${title}`;

// Fields the list never touches, which a save must send back as they were.
const others = {
  description: "Reviews pull requests",
  tools: ["github_read_context"],
  access: { spawn: ["helper"] },
  tagged_only: true,
} satisfies Partial<AgentSpec>;

function revisionOf(extra: Partial<AgentSpec> = {}): Revision {
  return {
    spec: {
      name: "reviewer",
      provider: "anthropic",
      model: "claude-sonnet-5-5",
      system_prompt: "Review the change.",
      ...others,
      ...extra,
    },
    rev: 4,
    hash: "revision4",
    created_by: "ada",
    created_at: "2026-11-20T00:00:00Z",
  };
}

const skill = (name: string, scope: object, version = 1, description = `About ${name}`) => ({
  id: `skill-${name}`,
  name,
  description,
  scope,
  version,
  published_at: "2026-11-01T00:00:00Z",
  by: "ada",
  at: "2026-11-01T00:00:00Z",
  tests: [],
});

let net: ReturnType<typeof stubFetch> | undefined;
afterEach(() => {
  cleanup();
  net?.restore();
  net = undefined;
});

function open({
  extra,
  canWrite = true,
  permissions = ["agents:read", "agents:write", "projects:read"],
  home = "platform",
  always = [],
  boundTo = 4,
  workspace,
  personal = [],
  revisions = {},
  callAgents,
  routes = {},
  onChanged = () => {},
}: {
  extra?: Partial<AgentSpec>;
  canWrite?: boolean;
  permissions?: string[];
  home?: string;
  /** The Always references saved. */
  always?: { id: string; version: number }[];
  /** The agent revision the Always skills were kept for. */
  boundTo?: number;
  workspace?: object[];
  personal?: object[];
  /** Each skill's revisions, by id. */
  revisions?: Record<string, object[]>;
  /** The effective action rule for calling agents; unset, the policy is not read. */
  callAgents?: "allow" | "ask" | "never";
  /** Routes answered otherwise than here. */
  routes?: Parameters<typeof stubFetch>[0];
  /** The agent was saved: the page reads it again. */
  onChanged?: (name: string) => void;
}) {
  const revision = revisionOf(extra);
  const saved: { spec: AgentSpec; expected_rev: number }[] = [];
  const bound: unknown[] = [];
  const workspaceRows = workspace ?? [
    skill("secure-review", { kind: "workspace" }),
    skill("go-style", { kind: "workspace" }),
  ];
  const projectRows = [skill("deploy-check", { kind: "project", project: "platform" }, 2)];
  const all = [...workspaceRows, ...projectRows, ...personal] as { id: string }[];
  net = stubFetch({
    "GET /api/v1/agents/reviewer/history": () => ({ revisions: [revision] }),
    "GET /api/v1/agents/reviewer/skills": () => ({
      agent: "reviewer",
      agent_revision: boundTo,
      version: 1,
      skills: always,
    }),
    "PUT /api/v1/agents/reviewer/skills": (body) => {
      bound.push(body);
      const b = body as { agent_revision: number; skills: unknown[] };
      return { agent: "reviewer", agent_revision: b.agent_revision, version: 2, skills: b.skills };
    },
    "GET /api/v1/me": () => ({ principal: { subject: "ada" }, permissions }),
    "GET /api/v1/projects": () => ({
      projects: [
        { name: "platform", title: "Platform", kind: "team" },
        { name: "personal-ada", title: "Personal", kind: "team", personal_owner: "ada" },
        { name: "personal-bo", title: "Personal", kind: "team", personal_owner: "bo" },
      ],
      next: null,
    }),
    "GET /api/v1/library/skills": (_, query) => {
      const scope = query.get("scope");
      return {
        skills: scope === "project" ? projectRows : scope === "personal" ? personal : workspaceRows,
      };
    },
    ...Object.fromEntries(
      all.map((row) => [
        `GET /api/v1/library/skills/${row.id}`,
        () => ({ revisions: revisions[row.id] ?? [row] }),
      ]),
    ),
    ...(callAgents && {
      "GET /api/v1/agents/reviewer/action-policy": () => ({
        scope: { kind: "agent", name: "reviewer" },
        rules: {},
        effective: { call_agents: { level: callAgents, locked: true, sources: [] } },
        version: 0,
        updated_by: "",
        updated_at: "",
      }),
    }),
    "PUT /api/v1/agents/reviewer": (body) => {
      saved.push(body as (typeof saved)[number]);
      return { ...revision, rev: 4 + saved.length, spec: saved.at(-1)?.spec };
    },
    ...routes,
  });
  const noop = () => {};
  const page = (at: Revision) => (
    <AgentDetail
      revision={at}
      tab="skills"
      home={home}
      agents={[revision]}
      sources={[]}
      suites={[]}
      rules={[]}
      alerts={[]}
      stats={undefined}
      canWrite={canWrite}
      builtin={false}
      canEval={false}
      canAlert={false}
      onBack={noop}
      onChanged={onChanged}
      onRulesChanged={noop}
      onSuitesChanged={noop}
      onOpenRun={noop}
    />
  );
  const view = render(page(revision));
  return {
    saved,
    bound,
    section: () => screen.getByRole("region", { name: title }),
    /** The page given the agent as read again. */
    reread: (at: Revision) => view.rerender(page(at)),
  };
}

const button = (name: string) => screen.getByRole("button", { name }) as HTMLButtonElement;
const rowOf = async (name: string) => {
  const list = await screen.findByRole("list", { name: title });
  const row = (await within(list).findByText(name)).closest("li");
  assert.ok(row);
  return row as HTMLElement;
};
const mode = (row: HTMLElement, label: string) =>
  within(row).getByRole("button", { name: label }) as HTMLButtonElement;

test("one list holds Always and When needed skills, each with its owner and version", async () => {
  const { section } = open({
    always: [{ id: "skill-go-style", version: 1 }],
    extra: { skills: { loadable: ["deploy-check"] } },
  });
  const go = await rowOf("go-style");
  assert.ok(within(go).getByText(copy.owners.workspace));
  assert.ok(
    within(go).getByRole("link", { name: defaultCopy.agentSkillDefaults.inspect("go-style", 1) }),
  );
  assert.equal(mode(go, copy.always).getAttribute("aria-pressed"), "true");
  const deploy = await rowOf("deploy-check");
  assert.ok(within(deploy).getByText(copy.owners.project));
  assert.ok(within(deploy).getByText(defaultCopy.agentSkillDefaults.version(2)));
  assert.equal(mode(deploy, copy.needed).getAttribute("aria-pressed"), "true");
  // No checkboxes, no scope choice, no Save or Reload of its own.
  assert.equal(within(section()).queryAllByRole("checkbox").length, 0);
  assert.equal(within(section()).queryAllByRole("combobox").length, 0);
  assert.equal(screen.queryByRole("button", { name: defaultCopy.agentSkillDefaults.save }), null);
  assert.equal(screen.queryByRole("button", { name: defaultCopy.agentSkillDefaults.reload }), null);
});

test("an added Workspace or Project skill is When needed and saves with the revision", async () => {
  const { saved, bound } = open({ extra: { review: { approve: "when_clean" } } });
  fireEvent.click(await screen.findByRole("button", { name: addButton }));
  await screen.findByRole("button", { name: /^deploy-check/ });
  fireEvent.click(screen.getByRole("button", { name: /^secure-review/ }));
  const row = await rowOf("secure-review");
  assert.equal(mode(row, copy.needed).getAttribute("aria-pressed"), "true");
  fireEvent.click(button("Save as Revision 5"));
  await waitFor(() => assert.equal(saved.length, 1));
  assert.deepEqual(saved[0]?.spec, {
    ...revisionOf().spec,
    review: { approve: "when_clean" },
    skills: { loadable: ["secure-review"] },
  });
  assert.equal(bound.length, 0);
});

test("switching a skill to Always saves the revision, then pins its exact version to it", async () => {
  const { saved, bound } = open({ extra: { skills: { loadable: ["deploy-check"] } } });
  fireEvent.click(mode(await rowOf("deploy-check"), copy.always));
  fireEvent.click(button("Save as Revision 5"));
  await waitFor(() => assert.equal(bound.length, 1));
  assert.deepEqual(saved[0]?.spec, revisionOf().spec);
  assert.deepEqual(bound[0], {
    agent_revision: 5,
    version: 1,
    skills: [{ id: "skill-deploy-check", version: 2 }],
  });
});

test("a change to Always skills alone saves them for the current revision", async () => {
  const { saved, bound } = open({ always: [{ id: "skill-go-style", version: 1 }] });
  const row = await rowOf("go-style");
  fireEvent.click(within(row).getByRole("button", { name: "Remove go-style" }));
  fireEvent.click(button(copy.save));
  await waitFor(() => assert.equal(bound.length, 1));
  assert.deepEqual(bound[0], { agent_revision: 4, version: 1, skills: [] });
  assert.equal(saved.length, 0);
});

test("Discard puts back both the When needed and the Always skills", async () => {
  open({
    always: [{ id: "skill-go-style", version: 1 }],
    extra: { skills: { loadable: ["secure-review"] } },
  });
  fireEvent.click(mode(await rowOf("secure-review"), copy.always));
  assert.ok(screen.getByText("Unsaved changes"));
  fireEvent.click(button("Discard"));
  assert.equal(
    mode(await rowOf("secure-review"), copy.needed).getAttribute("aria-pressed"),
    "true",
  );
  assert.equal(screen.queryByText("Unsaved changes"), null);
});

test("at most four skills are Always", async () => {
  const four = ["a-one", "a-two", "a-three", "a-four"].map((n) => skill(n, { kind: "workspace" }));
  open({
    workspace: [...four, skill("go-style", { kind: "workspace" })],
    always: four.map((s) => ({ id: s.id, version: 1 })),
    extra: { skills: { loadable: ["go-style"] } },
  });
  const always = mode(await rowOf("go-style"), copy.always);
  assert.ok(always.disabled);
  assert.equal(always.title, copy.full);
});

test("Personal skills are offered only on the owner's private agent, and only as Always", async () => {
  const mine = skill("my-notes", { kind: "personal", subject: "ada" });
  const { bound } = open({ home: "personal-ada", personal: [mine] });
  fireEvent.click(await screen.findByRole("button", { name: addButton }));
  fireEvent.click(await screen.findByRole("button", { name: /^my-notes/ }));
  const row = await rowOf("my-notes");
  assert.ok(within(row).getByText(copy.owners.personal));
  assert.equal(mode(row, copy.always).getAttribute("aria-pressed"), "true");
  assert.ok(mode(row, copy.needed).disabled);
  assert.equal(mode(row, copy.needed).title, copy.personalOnly);
  fireEvent.click(button(copy.save));
  await waitFor(() => assert.equal(bound.length, 1));
  assert.deepEqual(bound[0], {
    agent_revision: 4,
    version: 1,
    skills: [{ id: mine.id, version: 1 }],
  });
});

test("another person's private project offers no Personal skills", async () => {
  open({
    home: "personal-bo",
    personal: [skill("my-notes", { kind: "personal", subject: "ada" })],
  });
  fireEvent.click(await screen.findByRole("button", { name: addButton }));
  await screen.findByRole("button", { name: /^go-style/ });
  assert.equal(screen.queryByRole("button", { name: /^my-notes/ }), null);
});

test("Always skills kept for an earlier revision say so, and Keep saves them for this one", async () => {
  const { bound } = open({ always: [{ id: "skill-go-style", version: 1 }], boundTo: 3 });
  fireEvent.click(await screen.findByRole("button", { name: copy.keep }));
  await waitFor(() => assert.equal(bound.length, 1));
  assert.deepEqual(bound[0], {
    agent_revision: 4,
    version: 1,
    skills: [{ id: "skill-go-style", version: 1 }],
  });
  await waitFor(() => assert.equal(screen.queryByText(copy.stale), null));
});

test("without the right to change the agent, the list is shown and cannot change", async () => {
  const { section } = open({
    canWrite: false,
    always: [{ id: "skill-go-style", version: 1 }],
    extra: { skills: { loadable: ["secure-review"] } },
  });
  const row = await rowOf("go-style");
  assert.ok(within(row).getByText(copy.always));
  assert.equal(within(section()).queryByRole("button", { name: addButton }), null);
  assert.equal(within(section()).queryByRole("button", { name: "Remove go-style" }), null);
  assert.equal(within(row).queryByRole("button", { name: copy.needed }), null);
});

test("without access to projects, saved skills are shown and kept", async () => {
  open({
    permissions: ["agents:read", "agents:write"],
    extra: { skills: { loadable: ["go-style"] } },
  });
  await screen.findByText(copy.unreadable);
  assert.ok(await rowOf("go-style"));
  assert.equal(screen.queryByText(copy.elsewhere), null);
});

test("a name outside these libraries is kept and can be removed", async () => {
  const { saved } = open({ extra: { skills: { loadable: ["go-style", "release-notes"] } } });
  const row = await rowOf("release-notes");
  assert.ok(within(row).getByText(copy.elsewhere));
  fireEvent.click(within(row).getByRole("button", { name: "Remove release-notes" }));
  fireEvent.click(button("Save as Revision 5"));
  await waitFor(() => assert.equal(saved.length, 1));
  assert.deepEqual(saved[0]?.spec.skills, { loadable: ["go-style"] });
});

test("choosing any published skill replaces the named When needed skills", async () => {
  const { saved } = open({ extra: { skills: { loadable: ["go-style"] } } });
  fireEvent.click(await screen.findByRole("button", { name: addButton }));
  fireEvent.click(await screen.findByRole("button", { name: new RegExp(`^${copy.any}`) }));
  assert.ok(await rowOf(copy.any));
  fireEvent.click(button("Save as Revision 5"));
  await waitFor(() => assert.equal(saved.length, 1));
  assert.deepEqual(saved[0]?.spec.skills, { loadable: ["*"] });
});

test("changing a skill and changing it back leaves nothing unsaved", async () => {
  open({ extra: { skills: { loadable: ["go-style"] } } });
  const row = await rowOf("go-style");
  fireEvent.click(within(row).getByRole("button", { name: "Remove go-style" }));
  assert.equal(button("Save as Revision 5").disabled, false);
  fireEvent.click(await screen.findByRole("button", { name: addButton }));
  fireEvent.click(await screen.findByRole("button", { name: /^go-style/ }));
  assert.equal(button("Save as Revision 5").disabled, true);
});

test("only skills with a published revision are offered, at that revision", async () => {
  const { published_at: _, ...draft } = skill("draft-only", { kind: "workspace" });
  const { published_at: __, ...newer } = skill("go-style", { kind: "workspace" }, 2);
  open({
    workspace: [draft, newer],
    revisions: { "skill-go-style": [newer, skill("go-style", { kind: "workspace" })] },
  });
  fireEvent.click(await screen.findByRole("button", { name: addButton }));
  const offered = await screen.findByRole("button", { name: /^go-style/ });
  assert.equal(screen.queryByRole("button", { name: /^draft-only/ }), null);
  fireEvent.click(offered);
  assert.ok(within(await rowOf("go-style")).getByText(defaultCopy.agentSkillDefaults.version(1)));
});

test("an action policy that forbids calling agents turns When needed off and says why", async () => {
  open({ callAgents: "never", extra: { skills: { loadable: ["deploy-check"] } } });
  await rowOf("deploy-check");
  assert.ok(await screen.findByText(copy.offByPolicy));
});

test("an Always skill whose tool limit leaves out use_skill turns When needed off", async () => {
  const limited = { ...skill("go-style", { kind: "workspace" }), tools: ["file_read"] };
  open({
    workspace: [limited, skill("secure-review", { kind: "workspace" })],
    always: [{ id: limited.id, version: 1 }],
    extra: { skills: { loadable: ["deploy-check"] } },
  });
  await rowOf("deploy-check");
  assert.ok(await screen.findByText(copy.offByAlways("go-style")));
  // Its own row may still become When needed: that takes the limit away.
  const go = await rowOf("go-style");
  assert.equal(mode(go, copy.needed).title, "");
});

test("a refused Always save puts the agent back, keeps the Always skills it had, and keeps what was picked", async () => {
  let reads = 0;
  const refusals: unknown[] = [];
  const { saved, bound, reread } = open({
    always: [{ id: "skill-go-style", version: 1 }],
    extra: { skills: { loadable: ["deploy-check"] } },
    routes: {
      // The second read sees the version another person's change moved on to.
      "GET /api/v1/agents/reviewer/skills": () => ({
        agent: "reviewer",
        agent_revision: 4,
        version: ++reads === 1 ? 1 : 2,
        skills: [{ id: "skill-go-style", version: 1 }],
      }),
      "PUT /api/v1/agents/reviewer/skills": (body) => {
        const b = body as { agent_revision: number; version: number; skills: unknown[] };
        // The page's pick is refused once, on the version it read first.
        if (b.version === 1) {
          refusals.push(body);
          return new Response(JSON.stringify({ error: "Version changed" }), { status: 409 });
        }
        bound.push(body);
        return {
          agent: "reviewer",
          agent_revision: b.agent_revision,
          version: 3,
          skills: b.skills,
        };
      },
    },
    onChanged: () => {},
  });
  fireEvent.click(mode(await rowOf("deploy-check"), copy.always));
  fireEvent.click(button("Save as Revision 5"));
  await screen.findByText(
    /^The Always skills could not be saved: Version changed\. Nothing was changed/,
  );
  // Revision 5 left deploy-check out of When needed; revision 6 puts the agent back as it was.
  assert.deepEqual(saved[0]?.spec.skills, undefined);
  assert.deepEqual(saved[1], {
    spec: revisionOf({ skills: { loadable: ["deploy-check"] } }).spec,
    expected_rev: 5,
  });
  assert.equal(refusals.length, 1);
  // The Always skills it had are kept for the revision put back, so its turns go on.
  assert.deepEqual(bound[0], {
    agent_revision: 6,
    version: 2,
    skills: [{ id: "skill-go-style", version: 1 }],
  });
  // The page reads the agent again, and the pick waits to be saved again.
  reread({ ...revisionOf({ skills: { loadable: ["deploy-check"] } }), rev: 6 });
  assert.ok(screen.getByText(/^The Always skills could not be saved/));
  assert.ok(screen.getByText("Unsaved changes"));
  assert.equal(mode(await rowOf("deploy-check"), copy.always).getAttribute("aria-pressed"), "true");
  // Trying again saves revision 7 and the Always skills on the version read again.
  fireEvent.click(button("Save as Revision 7"));
  await waitFor(() => assert.equal(bound.length, 2));
  assert.deepEqual(saved[2]?.spec.skills, undefined);
  assert.deepEqual(bound[1], {
    agent_revision: 7,
    version: 3,
    skills: [
      { id: "skill-go-style", version: 1 },
      { id: "skill-deploy-check", version: 2 },
    ],
  });
});

test("a retry preserves another editor’s new Always skill and uses the current version", async () => {
  const versions: number[] = [];
  let reads = 0;
  open({
    always: [{ id: "skill-go-style", version: 1 }],
    routes: {
      "GET /api/v1/agents/reviewer/skills": () => ({
        agent: "reviewer",
        agent_revision: 4,
        version: ++reads,
        skills: [
          { id: "skill-go-style", version: 1 },
          ...(reads > 1 ? [{ id: "skill-deploy-check", version: 2 }] : []),
        ],
      }),
      "PUT /api/v1/agents/reviewer/skills": (body) => {
        const b = body as { version: number; skills: unknown[] };
        versions.push(b.version);
        if (versions.length === 2)
          assert.deepEqual(b.skills, [{ id: "skill-deploy-check", version: 2 }]);
        return versions.length === 1
          ? new Response(JSON.stringify({ error: "Version changed" }), { status: 409 })
          : { agent: "reviewer", agent_revision: 4, version: b.version + 1, skills: b.skills };
      },
    },
  });
  fireEvent.click(within(await rowOf("go-style")).getByRole("button", { name: "Remove go-style" }));
  fireEvent.click(button(copy.save));
  await screen.findByText(/^The Always skills could not be saved: Version changed\.$/);
  // Nothing else was written, so nothing is put back.
  assert.equal(
    net?.seen.filter((r) => r.method === "PUT" && r.path === "/api/v1/agents/reviewer").length,
    0,
  );
  await waitFor(() => assert.equal(button(copy.save).disabled, false));
  fireEvent.click(button(copy.save));
  await waitFor(() => assert.deepEqual(versions, [1, 2]));
  await waitFor(() => assert.equal(screen.queryByText("Unsaved changes"), null));
});

test("removing the last When needed skill leaves skills out of the spec", async () => {
  const { saved } = open({ extra: { skills: { loadable: ["go-style"] } } });
  fireEvent.click(within(await rowOf("go-style")).getByRole("button", { name: "Remove go-style" }));
  fireEvent.click(button("Save as Revision 5"));
  await waitFor(() => assert.equal(saved.length, 1));
  assert.deepEqual(saved[0]?.spec, revisionOf().spec);
  assert.equal("skills" in (saved[0]?.spec ?? {}), false);
});
