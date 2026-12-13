import assert from "node:assert/strict";
import { afterEach, test } from "node:test";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import type {
  SkillEvidence,
  SkillProposal,
  SkillProposalCheck,
} from "../../../packages/client/src/generated/types.ts";
import { AlertsPage } from "./AlertsPage.tsx";
import { stubFetch } from "./dom.ts";
import type { Route } from "./route.ts";
import { SkillsLibrary } from "./SkillsLibrary.tsx";
import type { Alert } from "./sessionCenter.ts";

/*
 * RFC 0020, phase 1 in the console: a skill's uses on the Skills page,
 * Propose to Workspace for an owner of its project, the suggestion a
 * reviewer gets, and Review Proposal with Approve and Decline.
 */

let net: ReturnType<typeof stubFetch> | undefined;
const initial = window.location.href;
afterEach(() => {
  cleanup();
  net?.restore();
  net = undefined;
  window.history.replaceState(null, "", initial);
});

const me = {
  principal: { kind: "user", subject: "mo", tenant: "acme", roles: ["manager"] },
  permissions: ["projects:read", "projects:write", "runs:read", "runs:write", "agents:read"],
  personal_project: "~mo",
};

const skill = {
  id: "sk-field",
  scope: { kind: "project", project: "field" },
  name: "launch-plan",
  description: "Plan a launch",
  instructions: "List the launch steps.",
  tools: [],
  version: 2,
  by: "mo",
  at: "2026-12-01T12:00:00Z",
  published_at: "2026-12-02T12:00:00Z",
  tests: [],
};

const usage = {
  runs: 12,
  people: 4,
  more_people: false,
  projects: 2,
  more_projects: false,
  named: [
    { project: "field", title: "Field", runs: 9 },
    { project: "platform", title: "Platform", runs: 3 },
  ],
  last_used_at: "2026-12-09T12:00:00Z",
};

const evidence: SkillEvidence = {
  tested: true,
  uses: usage,
  up: 3,
  down: 1,
  sessions: [{ run: "r1", thread: "th-1" }],
  hidden_sessions: 2,
};

/** The Skills page of the project Field, opened on launch-plan, read by an owner of Field. */
function openFieldSkill(more: Record<string, (body: unknown) => unknown> = {}) {
  net = stubFetch({
    "GET /api/v1/me": () => me,
    "GET /api/v1/projects": () => ({ projects: [{ name: "field", title: "Field" }], next: null }),
    "GET /api/v1/agents": () => ({ agents: [] }),
    "GET /api/v1/projects/field": () => ({ project: { name: "field", actions: ["notes"] } }),
    "GET /api/v1/library/skills": () => ({ skills: [skill] }),
    "GET /api/v1/library/skills/sk-field": () => ({ revisions: [skill], usage }),
    ...more,
  });
  window.history.replaceState(
    null,
    "",
    "/library/skills?scope=project&project=field&skill=sk-field",
  );
  render(<SkillsLibrary />);
}

test("The usage line reads Used 12 times in 2 projects by 4 people", async () => {
  openFieldSkill();
  assert.ok(await screen.findByText("Used 12 times in 2 projects by 4 people"));
});

test("Propose shows the findings and keeps Send off while one blocks", async () => {
  let check: SkillProposalCheck = {
    evidence,
    blocked: true,
    findings: [
      { kind: "personal", label: "EMAIL", file: "SKILL.md", line: 3 },
      { kind: "term", label: "customer", word: "Globex", file: "SKILL.md", line: 1 },
    ],
  };
  const sent: unknown[] = [];
  openFieldSkill({
    "POST /api/v1/library/skills/sk-field/versions/2/propose": (body) => {
      if ((body as { preview?: boolean }).preview) return check;
      sent.push(body);
      return { id: "sp-1" };
    },
  });
  fireEvent.click(await screen.findByRole("button", { name: "Propose to Workspace" }));
  const sheet = within(await screen.findByRole("dialog", { name: "Propose to Workspace" }));
  // The evidence, then each finding and where it is.
  assert.ok(await sheet.findByText("A test of this version passed"));
  assert.ok(sheet.getByText("Used 12 times in 2 projects by 4 people"));
  assert.ok(sheet.getByText("3 rated up, 1 rated down"));
  assert.equal(
    sheet.getByRole("link", { name: "Session 1" }).getAttribute("href"),
    "/conversations/th-1",
  );
  assert.ok(sheet.getByText("2 sessions you cannot read"));
  assert.ok(sheet.getByText("Personal data or a secret (EMAIL)"));
  assert.ok(sheet.getByText("Globex is the project's customer"));
  assert.ok(sheet.getAllByText("SKILL.md, line 3").length > 0);
  // Personal data blocks: Send stays off, and nothing is sent.
  const send = sheet.getByRole("button", { name: "Send" }) as HTMLButtonElement;
  assert.equal(send.disabled, true);
  fireEvent.click(send);
  assert.deepEqual(sent, []);

  // Edited and published again: only a word for the reviewer to allow is left, and Send is on.
  check = { evidence, blocked: false, findings: [check.findings[1]!] };
  fireEvent.click(sheet.getByRole("button", { name: "Close" }));
  fireEvent.click(await screen.findByRole("button", { name: "Propose to Workspace" }));
  const again = within(await screen.findByRole("dialog", { name: "Propose to Workspace" }));
  assert.ok(
    await again.findByText(
      "A reviewer must allow this word before approving, or you can remove it.",
    ),
  );
  const on = again.getByRole("button", { name: "Send" }) as HTMLButtonElement;
  await waitFor(() => assert.equal(on.disabled, false));
  fireEvent.click(on);
  assert.ok(await again.findByText("Sent to the workspace's reviewers."));
  assert.deepEqual(sent, [{}]);
});

test("a skill proposed already waits for review, and Send stays off", async () => {
  openFieldSkill({
    "POST /api/v1/library/skills/sk-field/versions/2/propose": () => ({
      evidence,
      blocked: false,
      findings: [],
      open: "sp-1",
    }),
  });
  fireEvent.click(await screen.findByRole("button", { name: "Propose to Workspace" }));
  const sheet = within(await screen.findByRole("dialog", { name: "Propose to Workspace" }));
  assert.ok(await sheet.findByText("This skill is proposed already. It waits for review."));
  assert.equal((sheet.getByRole("button", { name: "Send" }) as HTMLButtonElement).disabled, true);
});

test("a reader who does not own the project is offered no Propose", async () => {
  openFieldSkill({
    "GET /api/v1/projects/field": () => ({ project: { name: "field", actions: [] } }),
  });
  await screen.findByText("Used 12 times in 2 projects by 4 people");
  assert.equal(screen.queryByRole("button", { name: "Propose to Workspace" }), null);
});

/** What workspace maintenance raises for the reviewers of a proposal. */
const proposed: Alert = {
  id: "sg-skill",
  kind: "suggestion",
  rule: "suggestion/skill.proposed/sp-1",
  priority: "low",
  severity: "warning",
  state: "open",
  project: "field",
  title: "Field proposes launch-plan",
  body: "Used 12 times in 2 projects by 4 people.",
  action: "/library/skills?scope=workspace&proposal=sp-1",
  who: ["role:admin"],
  at: new Date().toISOString(),
};

test("The alert's button opens the proposal", async () => {
  net = stubFetch({ "GET /api/v1/alerts": () => ({ alerts: [proposed] }) });
  const went: Route[] = [];
  render(
    <AlertsPage
      route={{ page: "alerts" }}
      go={(route) => went.push(route)}
      canWrite
      onChanged={() => {}}
      tick={0}
    />,
  );
  const row = within((await screen.findByText(proposed.title)).closest("li") as HTMLElement);
  assert.ok(row.getByText("Low"));
  fireEvent.click(row.getByRole("button", { name: "Review Proposal" }));
  assert.deepEqual(went, [
    { page: "library", section: "skills", scope: "workspace", proposal: "sp-1" },
  ]);
});

const proposal: SkillProposal = {
  id: "sp-1",
  source: { scope: { kind: "project", project: "field" }, name: "launch-plan", version: 2 },
  source_id: "sk-field",
  project_title: "Field",
  by: "mo",
  by_name: "Mo Manager",
  at: "2026-12-09T12:00:00Z",
  state: "open",
  allowed: [],
  evidence,
  findings: [{ kind: "term", label: "customer", word: "Globex", file: "SKILL.md", line: 4 }],
  may_review: true,
  skill: { name: "launch-plan", description: "Plan a launch", instructions: "Ask Globex first." },
};

const reviewer = {
  ...me,
  principal: { ...me.principal, subject: "ada", roles: ["admin"] },
  permissions: [...me.permissions, "projects:govern"],
};

test("Approve waits for each word to be allowed, sends them, and opens the workspace draft", async () => {
  const approved: unknown[] = [];
  const draft = {
    ...skill,
    id: "sk-ws",
    scope: { kind: "workspace" },
    version: 1,
    published_at: undefined,
    from: { ...proposal.source, proposal: "sp-1" },
  };
  net = stubFetch({
    "GET /api/v1/me": () => reviewer,
    "GET /api/v1/projects": () => ({ projects: [], next: null }),
    "GET /api/v1/agents": () => ({ agents: [] }),
    "GET /api/v1/library/skills": () => ({ skills: [] }),
    "GET /api/v1/library/proposals": () => ({ proposals: [proposal], may_review: true }),
    "GET /api/v1/library/proposals/sp-1": () => proposal,
    "POST /api/v1/library/proposals/sp-1/approve": (body) => {
      approved.push(body);
      return {
        ...proposal,
        state: "approved",
        allowed: ["globex"],
        draft: { id: "sk-ws", version: 1 },
        may_review: false,
      };
    },
    "GET /api/v1/library/skills/sk-ws": () => ({
      revisions: [draft],
      usage: { ...usage, runs: 0, people: 0, projects: 0, named: [] },
    }),
  });
  window.history.replaceState(null, "", "/library/skills?scope=workspace&proposal=sp-1");
  let location: unknown;
  render(<SkillsLibrary proposal="sp-1" onLocationChange={(next) => (location = next)} />);
  const sheet = within(await screen.findByRole("dialog", { name: "Field proposes launch-plan" }));
  assert.match(
    (await sheet.findByText(/Proposed by Mo Manager/)).textContent ?? "",
    /^Proposed by Mo Manager, /,
  );
  assert.ok(sheet.getByText("Ask Globex first."));
  const approve = sheet.getByRole("button", { name: "Approve" }) as HTMLButtonElement;
  assert.equal(approve.disabled, true);
  fireEvent.click(sheet.getByRole("checkbox", { name: "Allow globex" }));
  await waitFor(() => assert.equal(approve.disabled, false));
  fireEvent.click(approve);
  await waitFor(() => assert.deepEqual(approved, [{ allow: ["globex"] }]));
  // The draft opens on its versions, where it is tested and published.
  await waitFor(() =>
    assert.deepEqual(location, {
      scope: "workspace",
      skill: "sk-ws",
      version: 1,
      libraryTab: "versions",
    }),
  );
  assert.ok(await screen.findByText("Approved. Test the workspace draft, then publish it."));
  // The open proposal was also listed for the reviewer on the workspace's skills.
  assert.ok(net.seen.some((r) => r.method === "GET" && r.path === "/api/v1/library/proposals"));
});

test("Decline needs a reason, and sends it", async () => {
  const declined: unknown[] = [];
  net = stubFetch({
    "GET /api/v1/me": () => reviewer,
    "GET /api/v1/projects": () => ({ projects: [], next: null }),
    "GET /api/v1/agents": () => ({ agents: [] }),
    "GET /api/v1/library/skills": () => ({ skills: [] }),
    "GET /api/v1/library/proposals": () => ({ proposals: [proposal], may_review: true }),
    "GET /api/v1/library/proposals/sp-1": () => proposal,
    "POST /api/v1/library/proposals/sp-1/decline": (body) => {
      declined.push(body);
      return {
        ...proposal,
        state: "declined",
        reason: "Too close to one customer",
        may_review: false,
      };
    },
  });
  window.history.replaceState(null, "", "/library/skills?scope=workspace&proposal=sp-1");
  render(<SkillsLibrary proposal="sp-1" />);
  const sheet = within(await screen.findByRole("dialog", { name: "Field proposes launch-plan" }));
  const decline = (await sheet.findByRole("button", { name: "Decline" })) as HTMLButtonElement;
  assert.equal(decline.disabled, true);
  fireEvent.change(sheet.getByLabelText("Reason"), {
    target: { value: "Too close to one customer" },
  });
  await waitFor(() => assert.equal(decline.disabled, false));
  fireEvent.click(decline);
  await waitFor(() => assert.deepEqual(declined, [{ reason: "Too close to one customer" }]));
  assert.ok(await screen.findByText("Declined. The proposer was told why."));
});
