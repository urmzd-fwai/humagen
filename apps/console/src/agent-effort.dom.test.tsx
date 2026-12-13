import assert from "node:assert/strict";
import { afterEach, test } from "node:test";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { AgentDetail } from "./AgentDetail.tsx";
import type { AgentSpec, Revision } from "./api.ts";
import { stubFetch } from "./dom.ts";

const revision: Revision = {
  spec: {
    name: "thinker",
    provider: "anthropic",
    model: "claude-sonnet-5-5",
    system_prompt: "Think it through.",
  },
  rev: 2,
  hash: "revision2",
  created_by: "ada",
  created_at: "2026-11-07T00:00:00Z",
};
let net: ReturnType<typeof stubFetch> | undefined;
afterEach(() => {
  if (!net) return;
  cleanup();
  net.restore();
  net = undefined;
});

function open(canWrite: boolean) {
  const saved: { spec: AgentSpec; expected_rev: number }[] = [];
  net = stubFetch({
    "GET /api/v1/agents/thinker/history": () => ({ revisions: [revision] }),
    "GET /api/v1/model-providers": () => ({
      providers: [{ name: "anthropic", declared: true, kind: "anthropic", source: "deployment" }],
      kinds: ["anthropic", "google", "openai"],
    }),
    // What the model takes, which its row offers.
    "GET /api/v1/model-providers/anthropic/efforts": () => ({
      provider: "anthropic",
      model: "claude-sonnet-5-5",
      efforts: ["low", "medium", "high"],
    }),
    "PUT /api/v1/agents/thinker": (body) => {
      saved.push(body as (typeof saved)[number]);
      return { ...revision, rev: 3, spec: saved.at(-1)?.spec };
    },
  });
  const noop = () => {};
  render(
    <AgentDetail
      revision={revision}
      tab="model"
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
  return saved;
}

// Each model in the chain has its own effort, offered as the model takes it;
// the primary's is saved as the agent's, with its revision.
test("the Model tab sets each model's effort, saved with its revision", async () => {
  const saved = open(true);
  const effort = (await screen.findByLabelText("Effort, primary")) as HTMLSelectElement;
  assert.equal(effort.value, "", "a model with none runs at its default");
  assert.deepEqual(
    [...effort.options].map((o) => o.value),
    ["", "low", "medium", "high"],
    "only what the model takes is offered",
  );
  fireEvent.change(effort, { target: { value: "high" } });
  fireEvent.click(screen.getByRole("button", { name: "Save as Revision 3" }));
  await waitFor(() => assert.equal(saved.length, 1));
  assert.equal(saved[0]?.spec.effort, "high");
});

test("without the right to change the agent, each model's effort is shown and cannot change", async () => {
  open(false);
  assert.ok(((await screen.findByLabelText("Effort, primary")) as HTMLSelectElement).disabled);
});
