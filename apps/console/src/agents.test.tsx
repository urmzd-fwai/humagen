import assert from "node:assert/strict";
import { test } from "node:test";
import { defaultCopy } from "@humagen/components";
import { renderToStaticMarkup } from "react-dom/server";
import { AgentDetail, BUILTIN_LOCKED, type Tab } from "./AgentDetail.tsx";
import { Agents } from "./Agents.tsx";
import type { Group, Note, ProjectView, Revision } from "./api.ts";
import { policyWords } from "./Governance.tsx";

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
  {
    id: "n2",
    text: "Ada prefers short plans.",
    source: "consolidated",
    status: "pending",
    at: new Date().toISOString(),
  },
];

const personal: ProjectView = {
  ...field,
  name: "personal-ada",
  title: "Personal",
  personal_owner: "ada",
  path: [{ name: "personal-ada", kind: "team" }],
};

const noop = () => {};
const render = (builtin: boolean, canWrite = true, startOn: Tab = "prompt", home?: string) =>
  renderToStaticMarkup(
    <AgentDetail
      revision={writer}
      agents={[writer]}
      sources={[]}
      suites={[]}
      rules={[]}
      alerts={[]}
      stats={undefined}
      workspaceDefault="humagen-writer"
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
      tab={startOn}
      seed={{ history: [writer, older], notes }}
    />,
  );

test("a built-in agent opens read only, and says why", () => {
  const html = render(true);
  assert.ok(html.includes(BUILTIN_LOCKED), "the explanation is on the page");
  assert.doesNotMatch(html, /Save as Revision/);
  // Built-in text stays selectable without allowing changes.
  assert.match(html, /id="agent-prompt"[^>]*readOnly=""|readOnly=""[^>]*id="agent-prompt"/);
  assert.match(render(true, true, "general"), /<textarea[^>]*readOnly=""[^>]*>Writes a document\./);
});

test("the same agent, not built in, is editable by a writer", () => {
  const html = render(false);
  assert.match(html, /Save as Revision 3/);
  assert.doesNotMatch(html, /agent-locked/);
  assert.doesNotMatch(
    render(false, true, "general"),
    /<textarea[^>]*readOnly=""[^>]*>Writes a document\./,
  );
  assert.match(render(false, true, "general"), /<textarea[^>]*>Writes a document\./);
});

test("someone who may not write sees no save, with or without the lock", () => {
  assert.doesNotMatch(render(false, false), /Save as Revision/);
  assert.doesNotMatch(render(false, false), /agent-locked/);
});

const text = (s: string) => s.replace(/<[^>]+>/g, " ").replace(/\s+/g, " ");
// The controls, by what they hold: the model on the Model tab, who can use it on Sharing.
const model = (html: string) =>
  /<button[^>]*aria-label="Model, primary: offline"[^>]*>/.exec(html)?.[0] ?? "";
const access = (html: string) =>
  /<button[^>]*aria-label="Who can use it: [^"]*"[^>]*>/.exec(html)?.[0] ?? "";

test("A built-in's spec is locked, and it is the workspace's", () => {
  assert.match(model(render(true, true, "model")), /disabled=""/);
  // Every switch of the spec's own is locked.
  const locked = render(true, true, "access");
  const specSwitches = locked.match(/<input type="checkbox" class="humagen-switch[^>]*>/g) ?? [];
  assert.ok(
    specSwitches.length > 0 && specSwitches.every((s) => s.includes('disabled=""')),
    "the spec's switches are locked",
  );
  // The platform's own agents are the workspace's, whatever home is stored.
  assert.match(access(locked), /aria-label="Who can use it: Workspace"[^>]*disabled=""/);
  assert.match(
    access(render(true, true, "access", "Field")),
    /aria-label="Who can use it: Workspace"[^>]*disabled=""/,
  );
  assert.doesNotMatch(model(render(false, true, "model")), /\sdisabled(?:=|\s|>)/);
  assert.doesNotMatch(access(render(false, true, "access")), /disabled=""/);
  // Without the right to write, neither changes.
  assert.match(model(render(false, false, "model")), /disabled=""/);
  assert.match(access(render(false, false, "access")), /disabled=""/);
});

test("Access: who sees the agent follows its home, and nothing says where it is enabled", () => {
  const shown = (home?: string) =>
    /aria-label="Who can use it: ([^"]*)"/.exec(render(false, true, "access", home))?.[1];
  assert.equal(shown(), "Workspace");
  assert.equal(shown("~"), "Workspace");
  assert.equal(shown("personal-ada"), "Private");
  assert.equal(shown("~personal-ada"), "Private");
  assert.equal(shown("Field"), "Members of Field");
  const html = text(render(false, true, "access", "Field"));
  assert.match(html, /Who sees it/);
  assert.doesNotMatch(html, /Where it answers|Lives in|Available (in|everywhere)|enabled in/i);
});

test("Access: the workspace default says so", () => {
  assert.match(text(render(false, true, "prompt")), /Workspace Default/);
  assert.doesNotMatch(text(render(false, true, "prompt")), /Baseline/);
});

test("Calls: the agents it hands work to are picked from a list, and approving a call to another agent is not offered", () => {
  const html = text(render(false, true, "calls"));
  assert.match(html, /Agents it hands work to/);
  assert.doesNotMatch(html, /Approve calls to/);
});

test("Revisions: restore is offered for an older revision, never for a built-in", () => {
  // Restore is in the older revision's ⋯ menu.
  const more = /aria-label="More for revision 1"/;
  assert.match(render(false, true, "revisions"), more);
  assert.match(text(render(true, true, "revisions")), /Revision 1/);
  assert.doesNotMatch(render(true, true, "revisions"), more);
  assert.doesNotMatch(render(false, false, "revisions"), more);
  // The current revision has nothing to restore.
  assert.doesNotMatch(render(false, true, "revisions"), /aria-label="More for revision 2"/);
});

test("Memory: a writer keeps a built-in's memory, as the server allows; a reader cannot", () => {
  for (const builtin of [true, false]) {
    const html = render(builtin, true, "memory");
    // Each note is edited where it stands, a line adds one, and a proposal is kept or discarded.
    assert.match(
      html,
      /<textarea\b[^>]*aria-label="Note"[^>]*>Releases go out on Tuesdays\.<\/textarea>/,
      `builtin ${builtin}`,
    );
    assert.match(html, /aria-label="Forget: Releases go out on Tuesdays\."/, `builtin ${builtin}`);
    assert.match(html, /aria-label="Add a note"/, `builtin ${builtin}`);
    assert.match(html, /aria-label="Keep: Ada prefers short plans\."/, `builtin ${builtin}`);
    assert.match(html, /aria-label="Discard: Ada prefers short plans\."/, `builtin ${builtin}`);
  }
  const reader = render(false, false, "memory");
  assert.match(text(reader), /Releases go out on Tuesdays\./);
  assert.doesNotMatch(reader, /aria-label="(Note"|Forget: |Add a |Keep: |Discard: )/);
});

test("a call policy reads as a sentence about who may call and who approves", () => {
  assert.equal(
    policyWords({ callers: "anyone", approval: "never" }),
    "Any agent that lists it may call it. Calls run without asking anyone.",
  );
  assert.equal(
    policyWords({ callers: "none", approval: "always" }),
    "No agent may call it. Calls run without asking anyone.",
  );
  assert.equal(
    policyWords({
      callers: "listed",
      allow: ["lead"],
      approval: "always",
      approvers: ["role:manager", "ada"],
      expires_seconds: 14400,
    }),
    "Only lead may call it. Every call waits for Managers, ada to approve it, for up to 4 hours.",
  );
  assert.equal(
    policyWords({
      callers: "anyone",
      approval: "unlisted",
      trusted: ["lead"],
      approvers: [],
      expires_seconds: 86400,
    }),
    "Any agent that lists it may call it. A call from anyone but lead waits for a manager or an admin to approve it, for up to 1 day.",
  );
});

test("each agent's card shows its last day as figures: its runs, the share that succeeded and spend, else a dash", () => {
  const group: Group = {
    name: writer.spec.name,
    runs: 4,
    completed: 3,
    failed: 1,
    stopped: 0,
    active: 0,
    completed_alone: 3,
    needed_person: 0,
    human_help_unknown: 0,
    step_limited: 0,
    avg_ms: 2000,
    handoffs_out: 0,
    p50_ms: 2000,
    p95_ms: 3000,
    usage: {
      model_calls: 4,
      tokens: 900,
      spend: 120_000,
      unpriced_calls: 0,
      other_currency_runs: 0,
    },
  };
  const directory = (stats: Map<string, Group>) =>
    renderToStaticMarkup(
      <Agents
        agents={[writer]}
        stats={stats}
        homes={{ [writer.spec.name]: "~" }}
        canWrite
        onOpen={noop}
        onNew={noop}
      />,
    );
  const empty = directory(new Map());
  const active = directory(new Map([[writer.spec.name, group]]));
  // The figures on a card, by their label.
  const figures = (html: string) =>
    [...html.matchAll(/<dt[^>]*>([^<]*)<\/dt><dd[^>]*>([\s\S]*?)<\/dd>/g)].map(
      (m) => [m[1], text(m[2]!).trim()] as const,
    );
  const label = defaultCopy.agentOperations;
  const none = defaultCopy.agentStats.none;
  for (const html of [empty, active]) {
    // Every card has the same figures in the same order, so cards read alike side by side.
    assert.deepEqual(
      figures(html).map(([name]) => name),
      [label.working, label.waiting, label.runs, label.success, label.median, label.spend],
    );
    // The shown name, not the handle, and no tape or stroke.
    assert.match(html, />Humagen Writer<\/a>/);
    assert.doesNotMatch(html, />humagen-writer</);
    assert.doesNotMatch(html, /Lives in|Members of|Private/);
    assert.doesNotMatch(html, /humagen-tape|humagen-stroke/);
  }
  assert.deepEqual(
    new Map(figures(empty)),
    new Map([
      [label.working, "0"],
      [label.waiting, "0"],
      [label.runs, "0"],
      [label.success, none],
      [label.median, none],
      [label.spend, none],
    ]),
  );
  const day = new Map(figures(active));
  assert.equal(day.get(label.runs), "4");
  assert.equal(day.get(label.success), "75%");
  assert.equal(day.get(label.spend), "$0.12");
});

test("the directory tags an agent with who sees it: Private, or the members of its project", () => {
  const named = (name: string): Revision => ({ ...writer, spec: { ...writer.spec, name } });
  const html = renderToStaticMarkup(
    <Agents
      agents={[named("shared"), named("mine"), named("everyone")]}
      stats={new Map()}
      homes={{ shared: "Field", mine: "personal-ada", everyone: "~" }}
      tree={[field, personal]}
      personalProject="personal-ada"
      canWrite
      onOpen={noop}
      onNew={noop}
    />,
  );
  // Each card opens its agent's home.
  const row = (name: string) =>
    text(html.split("<li").find((r) => r.includes(`href="/agents/${name}"`)) ?? "");
  assert.match(row("shared"), /Members of Field/);
  assert.match(row("mine"), /Private/);
  assert.doesNotMatch(row("everyone"), /Members of|Private|Workspace/);
  assert.doesNotMatch(html, /Lives in/);
});
