import assert from "node:assert/strict";
import { afterEach, test } from "node:test";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import {
  AgentGeneral,
  AgentSettingsNav,
  groupOf,
  SETTINGS_GROUPS,
  sectionOf,
} from "./AgentSettings.tsx";
import { configureAgentHues, setAgentLooks } from "./agentHues.ts";
import type { AgentControl, Revision } from "./api.ts";
import { stubFetch } from "./dom.ts";

let net: ReturnType<typeof stubFetch> | undefined;
afterEach(() => {
  cleanup();
  net?.restore();
  net = undefined;
  configureAgentHues(undefined);
});

const barbara = {
  spec: {
    name: "barbara",
    description: "Customer performance reports.",
    provider: "anthropic",
    model: "claude-sonnet-5-5",
    system_prompt: "Keep the reports current.",
  },
  rev: 3,
  hash: "h",
  created_by: "ada",
  created_at: "2026-11-20T00:00:00Z",
} as Revision;
const control = { paused: false, version: 2, updated_by: "ada" } as AgentControl;

test("every section is in exactly one group, and each keeps its own address", () => {
  const all = SETTINGS_GROUPS.flatMap((g) => g.tabs);
  assert.equal(new Set(all).size, all.length);
  assert.deepEqual(
    SETTINGS_GROUPS.map((g) => g.id),
    ["overview", "identity", "behavior", "capabilities", "access", "quality"],
  );
  // Appearance is part of Profile, and Starters are a Behavior section (owner, 2026-12-10).
  assert.deepEqual(SETTINGS_GROUPS.find((g) => g.id === "identity")?.tabs, ["general"]);
  assert.deepEqual(SETTINGS_GROUPS.find((g) => g.id === "behavior")?.tabs, [
    "prompt",
    "starters",
    "model",
    "memory",
  ]);
  assert.equal(sectionOf("look"), "general");
  assert.equal(groupOf("look"), "identity");
  assert.equal(groupOf("starters"), "behavior");
  assert.equal(groupOf("slack"), "access");
  assert.equal(groupOf("review"), "access");
  // Integrations sits under Access, so no group stands headless with only a gap above it.
  assert.deepEqual(SETTINGS_GROUPS.find((g) => g.id === "access")?.tabs, [
    "access",
    "calls",
    "queue",
    "integrations",
  ]);
  assert.equal(groupOf("memory"), "behavior");
  const picked: string[] = [];
  render(
    <AgentSettingsNav
      name="barbara"
      tab="look"
      onTab={(t) => picked.push(t)}
      has={(t) => t !== "memory"}
      counts={{ queue: 2 }}
    />,
  );
  const nav = screen.getByRole("navigation", { name: "Agent settings" });
  assert.ok(nav.textContent?.includes("Behavior"));
  assert.ok(!nav.textContent?.includes("Memory"));
  assert.ok(!nav.textContent?.includes("Appearance"));
  // The old Appearance address opens Profile, and the list says so.
  assert.equal(screen.getByRole("link", { name: "Profile" }).getAttribute("aria-current"), "page");
  const starters = screen.getByRole("link", { name: "Starters" }) as HTMLAnchorElement;
  assert.equal(starters.getAttribute("href"), "/agents/barbara/starters");
  fireEvent.click(starters);
  // On a phone the sections are one picker.
  const picker = screen.getByRole("button", { name: "Section Profile" });
  fireEvent.click(picker);
  assert.equal(picker.getAttribute("aria-expanded"), "true");
  fireEvent.click(screen.getByRole("link", { name: "Instructions" }));
  assert.equal(picker.getAttribute("aria-expanded"), "false");
  assert.deepEqual(picked, ["starters", "prompt"]);
});

test("Profile shows the agent's name and handle, then what else says who it is", () => {
  setAgentLooks({ barbara: { display_name: "Barbara" } });
  render(
    <AgentGeneral revision={barbara} canWrite onRetired={() => {}} seed={{ control }}>
      <p>How it looks</p>
    </AgentGeneral>,
  );
  assert.equal(screen.getByTestId("general-name").textContent, "Barbara");
  assert.ok(screen.getByText("@barbara"));
  assert.ok(screen.getByText("How it looks"));
});

test("the name is renamed in place, and a taken one is said plainly", async () => {
  setAgentLooks({ barbara: { display_name: "Barbara", character: "detective" } });
  const sent: unknown[] = [];
  net = stubFetch({
    "PUT /api/v1/agents/barbara/look": (body) => {
      sent.push(body);
      const b = body as { look: { display_name?: string } };
      if (b.look.display_name === "Lead")
        return new Response(JSON.stringify({ error: "taken" }), { status: 409 });
      return { agent: "barbara", look: b.look, hue: 0, taken: [], choices: {} };
    },
  });
  render(
    <AgentGeneral
      revision={barbara}
      canWrite
      onRetired={() => {}}
      seed={{ completed: 0, control, slack: null }}
    />,
  );
  fireEvent.click(screen.getByRole("button", { name: "Rename" }));
  const box = screen.getByRole("textbox", { name: "Display name" });
  fireEvent.change(box, { target: { value: "Lead" } });
  fireEvent.click(screen.getByRole("button", { name: "Save" }));
  assert.ok(await screen.findByText("Another agent is called that. Pick another name."));
  fireEvent.change(box, { target: { value: "Barb" } });
  fireEvent.click(screen.getByRole("button", { name: "Save" }));
  await waitFor(() => assert.equal(screen.getByTestId("general-name").textContent, "Barb"));
  assert.deepEqual(sent[1], { look: { display_name: "Barb", character: "detective" } });
});

test("Pause stops it and Resume undoes it; Retire asks first and then retires it", async () => {
  setAgentLooks({ barbara: { display_name: "Barbara" } });
  const calls: { method: string; path: string; body?: unknown }[] = [];
  net = stubFetch({
    "PUT /api/v1/agents/barbara/control": (body) => {
      calls.push({ method: "PUT", path: "control", body });
      return { ...control, paused: (body as { paused: boolean }).paused, version: 3 };
    },
    "DELETE /api/v1/agents/barbara": (_b, q) => {
      calls.push({ method: "DELETE", path: `barbara?rev=${q.get("rev")}` });
      return undefined;
    },
  });
  let retired = 0;
  render(
    <AgentGeneral
      revision={barbara}
      canWrite
      onRetired={() => retired++}
      seed={{ completed: 0, control, slack: "slack-barbara" }}
    />,
  );
  assert.ok(screen.getByText(/Stop Barbara from answering/));
  fireEvent.click(screen.getByRole("button", { name: "Pause" }));
  assert.ok(await screen.findByRole("button", { name: "Resume" }));
  assert.ok(screen.getByText(/Barbara is paused and answers nobody/));
  fireEvent.click(screen.getByRole("button", { name: "Retire" }));
  assert.ok(screen.getByText("Retire Barbara?"));
  fireEvent.click(screen.getByRole("button", { name: "Keep It" }));
  assert.equal(retired, 0);
  fireEvent.click(screen.getByRole("button", { name: "Retire" }));
  fireEvent.click(screen.getByRole("button", { name: "Retire" }));
  await waitFor(() => assert.equal(retired, 1));
  assert.deepEqual(calls, [
    { method: "PUT", path: "control", body: { paused: true, version: 2 } },
    { method: "DELETE", path: "barbara?rev=3" },
  ]);
});

test("the platform's own agent can be paused but never retired, and a reader changes nothing", () => {
  const view = render(
    <AgentGeneral
      revision={barbara}
      canWrite
      builtin
      onRetired={() => {}}
      seed={{ completed: 0, control, slack: null }}
    />,
  );
  assert.ok(
    screen.getByText("The platform writes this agent again, so it can be paused, not retired."),
  );
  assert.equal(screen.queryByRole("button", { name: "Retire" }), null);
  assert.ok(screen.getByRole("button", { name: "Pause" }));
  view.rerender(
    <AgentGeneral
      revision={barbara}
      canWrite={false}
      onRetired={() => {}}
      seed={{ completed: 0, control, slack: null }}
    />,
  );
  assert.equal(screen.queryByRole("button", { name: "Pause" }), null);
  assert.equal(screen.queryByRole("button", { name: "Rename" }), null);
  assert.ok(screen.getByText("Only the agent's owners can change these."));
});

test("Retire's confirmation takes keyboard focus, and Keep It gives it back", () => {
  render(
    <AgentGeneral
      revision={barbara}
      canWrite
      onRetired={() => {}}
      seed={{ completed: 0, control, slack: null }}
    />,
  );
  // Nothing takes focus until the confirmation is asked for.
  assert.equal(document.activeElement, document.body);
  const retire = screen.getByRole("button", { name: "Retire" });
  retire.focus();
  fireEvent.click(retire);
  // The answer that changes nothing holds focus, so Enter twice retires nothing.
  assert.equal(document.activeElement, screen.getByRole("button", { name: "Keep It" }));
  fireEvent.click(screen.getByRole("button", { name: "Keep It" }));
  assert.equal(document.activeElement, screen.getByRole("button", { name: "Retire" }));
});

test("a failed read of whether it is paused says so, and Retry reads it again", async () => {
  let reads = 0;
  net = stubFetch({
    "GET /api/v1/agents/barbara/control": () =>
      ++reads === 1 ? new Response(JSON.stringify({ error: "boom" }), { status: 503 }) : control,
    "GET /api/v1/agents/barbara/slack-app": () => ({ agent: "barbara" }),
    "GET /api/v1/analytics": () => ({ by_agent: [] }),
  });
  render(<AgentGeneral revision={barbara} canWrite onRetired={() => {}} />);
  const said = await screen.findByRole("alert");
  assert.match(
    said.textContent ?? "",
    /^Whether barbara is paused could not be read, so it cannot be paused or resumed yet\./i,
  );
  assert.equal((screen.getByRole("button", { name: "Pause" }) as HTMLButtonElement).disabled, true);
  fireEvent.click(screen.getByRole("button", { name: "Retry" }));
  await waitFor(() =>
    assert.equal(
      (screen.getByRole("button", { name: "Pause" }) as HTMLButtonElement).disabled,
      false,
    ),
  );
  assert.equal(screen.queryByRole("alert"), null);
  assert.equal(reads, 2);
});
