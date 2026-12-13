import assert from "node:assert/strict";
import { afterEach, test } from "node:test";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { PublishedSkillPicker } from "./AgentDefaultSkills.tsx";
import { stubFetch } from "./dom.ts";

let net: ReturnType<typeof stubFetch> | undefined;
afterEach(() => {
  cleanup();
  net?.restore();
  net = undefined;
});
const published = {
  id: "skill-checklist",
  name: "checklist",
  description: "Review releases",
  instructions: "Use checks",
  tools: [],
  scope: { kind: "workspace" },
  version: 1,
  published_at: "2026-10-26T12:00:00Z",
  by: "ada",
  at: "2026-10-26T12:00:00Z",
  tests: [],
};
const draft = { ...published, version: 2, published_at: undefined, instructions: "Draft only" };
function routes(extra: Parameters<typeof stubFetch>[0] = {}) {
  return {
    "GET /api/v1/me": () => ({
      principal: { subject: "ada" },
      permissions: ["agents:read", "agents:write", "projects:read"],
    }),
    "GET /api/v1/projects": () => ({ projects: [], next: null }),
    "GET /api/v1/agents/lead/skills": () => ({
      agent: "lead",
      agent_revision: 3,
      version: 2,
      skills: [],
    }),
    "GET /api/v1/library/skills": () => ({ skills: [draft] }),
    "GET /api/v1/library/skills/skill-checklist": () => ({ revisions: [draft, published] }),
    ...extra,
  };
}
test("unsaved-agent picker only reads published skills and emits exact references", async () => {
  let selected: unknown;
  net = stubFetch(routes());
  render(
    <PublishedSkillPicker
      home=""
      refs={[]}
      onChange={(refs) => {
        selected = refs;
      }}
    />,
  );
  fireEvent.click(await screen.findByRole("checkbox", { name: /checklist Version 1/ }));
  assert.deepEqual(selected, [{ id: "skill-checklist", version: 1 }]);
  assert.equal(
    net.seen.some((r) => r.path.startsWith("/api/v1/agents/") || r.method !== "GET"),
    false,
  );
});
