import assert from "node:assert/strict";
import { afterEach, test } from "node:test";
import { defaultCopy } from "@humagen/components";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { AgentDetail } from "./AgentDetail.tsx";
import type { AgentSpec, Revision } from "./api.ts";
import { stubFetch } from "./dom.ts";

const review = defaultCopy.agentReview;

// Fields the two controls never touch, which a save must send back as they were.
const others = {
  description: "Reviews pull requests",
  tools: ["github_read_context"],
  access: { spawn: ["helper"] },
  approvals: ["github_read_context"],
  tagged_only: true,
} satisfies Partial<AgentSpec>;

function revisionOf(extra: Partial<AgentSpec> = {}, lead: Partial<AgentSpec> = {}): Revision {
  return {
    spec: {
      ...lead,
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

const skill = (name: string, description: string, scope: object) => ({
  id: `skill-${name}`,
  name,
  description,
  scope,
  version: 1,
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
  tab,
  extra,
  lead,
  canWrite = true,
  permissions = ["agents:read", "agents:write", "projects:read"],
  workspace,
  revisions = {},
}: {
  tab: "review" | "context";
  extra?: Partial<AgentSpec>;
  /** Fields written before the rest of the spec, to hold their place. */
  lead?: Partial<AgentSpec>;
  canWrite?: boolean;
  permissions?: string[];
  /** The workspace library's rows, in place of the two published ones. */
  workspace?: object[];
  /** Each skill's revisions, by id. */
  revisions?: Record<string, object[]>;
}) {
  const revision = revisionOf(extra, lead);
  const saved: { spec: AgentSpec; expected_rev: number }[] = [];
  const scopes: string[] = [];
  net = stubFetch({
    "GET /api/v1/agents/reviewer/history": () => ({ revisions: [revision] }),
    "GET /api/v1/agents/reviewer/skills": () => ({
      agent: "reviewer",
      agent_revision: 4,
      version: 1,
      skills: [],
    }),
    "GET /api/v1/me": () => ({ principal: { subject: "ada" }, permissions }),
    "GET /api/v1/projects": () => ({
      projects: [{ name: "platform", title: "Platform", kind: "team" }],
      next: null,
    }),
    "GET /api/v1/library/skills": (_, query) => {
      scopes.push(`${query.get("scope")}:${query.get("project") ?? ""}`);
      return query.get("scope") === "project"
        ? { skills: [skill("deploy-check", "Check a deploy", { kind: "project" })] }
        : {
            skills: workspace ?? [
              skill("secure-review", "Read a change for unsafe patterns", { kind: "workspace" }),
              skill("go-style", "Go conventions", { kind: "workspace" }),
            ],
          };
    },
    ...Object.fromEntries(
      Object.entries(revisions).map(([id, rows]) => [
        `GET /api/v1/library/skills/${id}`,
        () => ({ revisions: rows }),
      ]),
    ),
    "PUT /api/v1/agents/reviewer": (body) => {
      saved.push(body as (typeof saved)[number]);
      return { ...revision, rev: 5, spec: saved.at(-1)?.spec };
    },
  });
  const noop = () => {};
  render(
    <AgentDetail
      revision={revision}
      tab={tab}
      home="platform"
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
      onChanged={noop}
      onRulesChanged={noop}
      onSuitesChanged={noop}
      onOpenRun={noop}
    />,
  );
  return { saved, scopes };
}

const save = () => fireEvent.click(screen.getByRole("button", { name: "Save as Revision 5" }));
const select = (label: string) => screen.getByLabelText(label) as HTMLSelectElement;

test("review settings default to never approving and blocking on errors", () => {
  open({ tab: "review" });
  assert.equal(select(review.approve).value, "never");
  assert.equal(select(review.blockOn).value, "error");
  assert.ok(screen.getByText(review.approveHint.never));
  assert.ok(screen.getByText(review.blockOnHint));
  assert.equal(
    (screen.getByRole("button", { name: "Save as Revision 5" }) as HTMLButtonElement).disabled,
    true,
    "nothing is unsaved until a choice changes",
  );
});

test("review settings save approve and block_on with the revision and keep every other field", async () => {
  const { saved } = open({ tab: "review", extra: { skills: { loadable: ["go-style"] } } });
  fireEvent.change(select(review.approve), { target: { value: "when_clean" } });
  assert.ok(screen.getByText(review.approveHint.when_clean));
  fireEvent.change(select(review.blockOn), { target: { value: "warning" } });
  save();
  await waitFor(() => assert.equal(saved.length, 1));
  assert.equal(saved[0]?.expected_rev, 4);
  assert.deepEqual(saved[0]?.spec, {
    ...revisionOf().spec,
    skills: { loadable: ["go-style"] },
    review: { approve: "when_clean", block_on: "warning" },
  });
});

const saveButton = () =>
  screen.getByRole("button", { name: "Save as Revision 5" }) as HTMLButtonElement;

test("choosing the defaults saves them as chosen and keeps the rest", async () => {
  const { saved } = open({
    tab: "review",
    extra: { review: { approve: "when_clean", block_on: "info" } },
  });
  assert.equal(select(review.approve).value, "when_clean");
  assert.equal(select(review.blockOn).value, "info");
  fireEvent.change(select(review.approve), { target: { value: "never" } });
  fireEvent.change(select(review.blockOn), { target: { value: "error" } });
  save();
  await waitFor(() => assert.equal(saved.length, 1));
  assert.deepEqual(saved[0]?.spec, {
    ...revisionOf().spec,
    review: { approve: "never", block_on: "error" },
  });
});

test("changing a review choice and changing it back leaves nothing unsaved", () => {
  open({
    tab: "review",
    lead: { review: { block_on: "warning" }, skills: { loadable: ["go-style"] } },
  });
  fireEvent.change(select(review.approve), { target: { value: "when_clean" } });
  assert.equal(saveButton().disabled, false);
  fireEvent.change(select(review.approve), { target: { value: "never" } });
  fireEvent.change(select(review.blockOn), { target: { value: "info" } });
  fireEvent.change(select(review.blockOn), { target: { value: "warning" } });
  assert.equal(saveButton().disabled, true);
  assert.equal(screen.queryByText("Unsaved changes"), null);
});

test("changing block_on keeps an approve the spec writes out", async () => {
  const { saved } = open({ tab: "review", extra: { review: { approve: "never" } } });
  fireEvent.change(select(review.blockOn), { target: { value: "warning" } });
  save();
  await waitFor(() => assert.equal(saved.length, 1));
  assert.deepEqual(saved[0]?.spec.review, { approve: "never", block_on: "warning" });
});

test("without the right to change the agent, its review settings are shown and cannot change", () => {
  open({ tab: "review", canWrite: false, extra: { review: { approve: "when_clean" } } });
  assert.equal(select(review.approve).value, "when_clean");
  assert.ok(select(review.approve).disabled);
  assert.ok(select(review.blockOn).disabled);
});

test("a new agent lists Integrations, where its GitHub review rules are set before its first save", async () => {
  net = stubFetch({
    "GET /api/v1/me": () => ({
      principal: { subject: "ada" },
      permissions: ["agents:read", "agents:write"],
    }),
  });
  const noop = () => {};
  const tabs: string[] = [];
  const view = (tab: "integrations" | "review") => (
    <AgentDetail
      revision={null}
      tab={tab}
      onTab={(t) => tabs.push(t)}
      agents={[]}
      sources={[]}
      suites={[]}
      rules={[]}
      alerts={[]}
      stats={undefined}
      canWrite
      canEval={false}
      canAlert={false}
      onBack={noop}
      onChanged={noop}
      onRulesChanged={noop}
      onSuitesChanged={noop}
      onOpenRun={noop}
    />
  );
  const shown = render(view("review"));
  const nav = screen.getByRole("navigation", { name: "Agent settings" });
  const integrations = screen.getByRole("link", { name: "Integrations" });
  assert.ok(nav.contains(integrations));
  // The old GitHub address is Integrations, and the list says so.
  assert.equal(integrations.getAttribute("aria-current"), "page");
  assert.equal(select(review.approve).value, "never");
  shown.rerender(view("integrations"));
  assert.equal(select(review.approve).value, "never");
  fireEvent.click(screen.getByRole("link", { name: "Instructions" }));
  assert.deepEqual(tabs, ["prompt"]);
});
