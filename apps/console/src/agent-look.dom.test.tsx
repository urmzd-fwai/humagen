import assert from "node:assert/strict";
import { afterEach, test } from "node:test";
import { defaultCopy } from "@humagen/components";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { AgentLookEditor, AgentStarters, starterTitle } from "./AgentLookEditor.tsx";
import { agentLook, configureAgentHues, setAgentLooks } from "./agentHues.ts";
import type { AgentLook, AgentLookView } from "./api.ts";
import { stubFetch } from "./dom.ts";

// The server still lists the old bot choices; the editor no longer offers them.
const choices = { shapes: [], faces: [], finishes: [], hats: [], glasses: [] };
const view = (look: AgentLook, hue = 60): AgentLookView => ({
  agent: "barbara",
  look,
  hue,
  taken: [0, 120],
  choices,
});

const copy = defaultCopy.agentLook;
let net: ReturnType<typeof stubFetch> | undefined;
afterEach(() => {
  cleanup();
  net?.restore();
  net = undefined;
  configureAgentHues(undefined);
});

test("Appearance picks a character, a color and a greeting, and keeps the name and starters", async () => {
  const saved: { look: AgentLook; hue?: number }[] = [];
  const kept = {
    display_name: "Barbara",
    starters: [{ title: "Summarize", prompt: "Summarize the latest reports." }],
  };
  net = stubFetch({
    "GET /api/v1/agents/barbara/look": () => view(kept),
    "PUT /api/v1/agents/barbara/look": (body) => {
      const b = body as { look: AgentLook; hue?: number };
      saved.push(b);
      return view(b.look, b.hue ?? 60);
    },
  });
  render(<AgentLookEditor name="barbara" canWrite />);
  const save = (await screen.findByRole("button", { name: copy.save })) as HTMLButtonElement;
  assert.ok(save.disabled, "nothing to save before a change");
  // Its name is Profile's Name: Appearance does not ask for it again.
  assert.equal(screen.queryByDisplayValue("Barbara"), null);

  fireEvent.click(screen.getByRole("button", { name: copy.characters.detective }));
  const taken = screen.getByLabelText("Hue 120") as HTMLButtonElement;
  assert.ok(taken.disabled, "another agent's color cannot be picked");
  fireEvent.click(screen.getByLabelText("Hue 270"));
  fireEvent.change(screen.getByLabelText(copy.greeting), {
    target: { value: " I keep customer performance reports current. " },
  });
  assert.ok(!save.disabled);
  fireEvent.click(save);

  await screen.findByText(copy.saved);
  assert.deepEqual(saved, [
    {
      look: {
        ...kept,
        character: "detective",
        greeting: "I keep customer performance reports current.",
      },
      hue: 270,
    },
  ]);
  assert.equal(agentLook("barbara")?.character, "detective");
});

test("a rename made on Profile since the page was read is kept when Appearance saves", async () => {
  const saved: AgentLook[] = [];
  net = stubFetch({
    "GET /api/v1/agents/barbara/look": () => view({ display_name: "Barbara" }),
    "PUT /api/v1/agents/barbara/look": (body) => {
      saved.push((body as { look: AgentLook }).look);
      return view((body as { look: AgentLook }).look);
    },
  });
  render(<AgentLookEditor name="barbara" canWrite />);
  await screen.findByRole("button", { name: copy.save });
  setAgentLooks({ barbara: { display_name: "Barb" } }, ["barbara"]);
  fireEvent.click(screen.getByRole("button", { name: copy.characters.writer }));
  fireEvent.click(screen.getByRole("button", { name: copy.save }));
  await screen.findByText(copy.saved);
  assert.deepEqual(saved, [{ display_name: "Barb", character: "writer" }]);
});

test("saving starters keeps the name and greeting the editor read, not older ones read with the agent list", async () => {
  const saved: AgentLook[] = [];
  // The agent list was read earlier; another admin has changed the name and greeting since.
  setAgentLooks({ barbara: { greeting: "Hello.", display_name: "Barb" } }, ["barbara"]);
  net = stubFetch({
    "GET /api/v1/agents/barbara/look": () =>
      view({ greeting: "Welcome to billing.", display_name: "Billing Bot" }),
    "PUT /api/v1/agents/barbara/look": (body) => {
      saved.push((body as { look: AgentLook }).look);
      return view((body as { look: AgentLook }).look);
    },
  });
  render(<AgentStarters name="barbara" canWrite />);
  await screen.findByText(copy.noStarters);
  fireEvent.click(screen.getByRole("button", { name: copy.addStarter }));
  fireEvent.change(screen.getByLabelText(copy.starter(1)), {
    target: { value: "Which invoices failed?" },
  });
  fireEvent.click(screen.getByRole("button", { name: copy.saveStarters }));
  await screen.findByText(copy.startersSaved);
  assert.equal(saved[0]?.display_name, "Billing Bot");
  assert.equal(saved[0]?.greeting, "Welcome to billing.");
  assert.equal(agentLook("barbara")?.display_name, "Billing Bot");
});

test("Use Default Appearance clears the character and greeting, and Discard brings them back", async () => {
  net = stubFetch({
    "GET /api/v1/agents/barbara/look": () =>
      view({ character: "writer", greeting: "I write the reports." }),
  });
  render(<AgentLookEditor name="barbara" canWrite />);
  const greeting = (await screen.findByLabelText(copy.greeting)) as HTMLTextAreaElement;
  assert.equal(greeting.value, "I write the reports.");
  fireEvent.click(screen.getByRole("button", { name: copy.reset }));
  assert.equal(greeting.value, "");
  assert.ok(
    (screen.getByRole("button", { name: copy.reset }) as HTMLButtonElement).disabled,
    "nothing left to reset",
  );
  fireEvent.click(screen.getByRole("button", { name: copy.discard }));
  assert.equal(greeting.value, "I write the reports.");
  assert.equal(
    screen.getByRole("button", { name: copy.characters.writer }).getAttribute("aria-pressed"),
    "true",
  );
});

test("someone who may not change the agent sees its appearance, read only", async () => {
  net = stubFetch({ "GET /api/v1/agents/barbara/look": () => view({ character: "writer" }) });
  render(<AgentLookEditor name="barbara" canWrite={false} />);
  const writer = await screen.findByRole("button", { name: copy.characters.writer });
  assert.ok(writer.closest("fieldset[disabled]"));
  assert.equal(screen.queryByRole("button", { name: copy.save }), null);
  assert.equal(screen.queryByRole("button", { name: copy.shuffle }), null);
});

test("starters are added, edited, reordered and removed, each saved as the message it sends", async () => {
  const saved: AgentLook[] = [];
  net = stubFetch({
    "GET /api/v1/agents/barbara/look": () =>
      view({
        display_name: "Barbara",
        greeting: "Hi.",
        starters: [{ title: "Summarize", prompt: "Summarize the latest reports." }],
      }),
    "PUT /api/v1/agents/barbara/look": (body) => {
      saved.push((body as { look: AgentLook }).look);
      return view((body as { look: AgentLook }).look);
    },
  });
  render(<AgentStarters name="barbara" canWrite />);
  const first = (await screen.findByLabelText(copy.starter(1))) as HTMLTextAreaElement;
  assert.equal(first.value, "Summarize the latest reports.");
  const save = screen.getByRole("button", { name: copy.saveStarters }) as HTMLButtonElement;
  assert.ok(save.disabled, "nothing to save before a change");

  // Add puts a new field at the end and focuses it.
  fireEvent.click(screen.getByRole("button", { name: copy.addStarter }));
  const second = screen.getByLabelText(copy.starter(2)) as HTMLTextAreaElement;
  await waitFor(() => assert.equal(document.activeElement, second));
  fireEvent.change(second, { target: { value: "Which reports are late?" } });
  fireEvent.click(screen.getByRole("button", { name: copy.addStarter }));
  fireEvent.change(screen.getByLabelText(copy.starter(3)), {
    target: { value: "Draft the weekly note." },
  });
  // Three is the most an agent offers.
  assert.ok((screen.getByRole("button", { name: copy.addStarter }) as HTMLButtonElement).disabled);

  // The second moves up, and focus stays on its arrow.
  fireEvent.click(screen.getByRole("button", { name: copy.moveUp(2) }));
  assert.equal(
    (screen.getByLabelText(copy.starter(1)) as HTMLTextAreaElement).value,
    "Which reports are late?",
  );
  await waitFor(() =>
    assert.equal(document.activeElement, screen.getByRole("button", { name: copy.moveDown(1) })),
  );
  assert.ok((screen.getByRole("button", { name: copy.moveUp(1) }) as HTMLButtonElement).disabled);
  // The last is removed.
  fireEvent.click(screen.getByRole("button", { name: copy.removeStarter(3) }));
  assert.equal(screen.queryByLabelText(copy.starter(3)), null);

  fireEvent.click(save);
  await screen.findByText(copy.startersSaved);
  assert.deepEqual(saved, [
    {
      display_name: "Barbara",
      greeting: "Hi.",
      starters: [
        { title: "Which reports are late?", prompt: "Which reports are late?" },
        { title: "Summarize", prompt: "Summarize the latest reports." },
      ],
    },
  ]);
  assert.deepEqual(agentLook("barbara")?.starters?.length, 2);
});

test("a blank starter is left out, and Discard brings back the saved list", async () => {
  net = stubFetch({
    "GET /api/v1/agents/barbara/look": () =>
      view({ starters: [{ title: "Summarize", prompt: "Summarize the latest reports." }] }),
  });
  render(<AgentStarters name="barbara" canWrite />);
  await screen.findByLabelText(copy.starter(1));
  fireEvent.click(screen.getByRole("button", { name: copy.addStarter }));
  assert.ok(
    (screen.getByRole("button", { name: copy.saveStarters }) as HTMLButtonElement).disabled,
    "a blank starter is nothing to save",
  );
  fireEvent.click(screen.getByRole("button", { name: copy.removeStarter(1) }));
  fireEvent.click(screen.getByRole("button", { name: copy.discard }));
  assert.equal(
    (screen.getByLabelText(copy.starter(1)) as HTMLTextAreaElement).value,
    "Summarize the latest reports.",
  );
  assert.equal(screen.queryByLabelText(copy.starter(2)), null);
});

test("an agent with no starters says so, and a reader cannot change them", async () => {
  net = stubFetch({ "GET /api/v1/agents/barbara/look": () => view({}) });
  render(<AgentStarters name="barbara" canWrite={false} />);
  await screen.findByText(copy.noStarters);
  assert.equal(screen.queryByRole("button", { name: copy.addStarter }), null);
  assert.equal(screen.queryByRole("button", { name: copy.saveStarters }), null);
});

test("a starter's title is its message, cut at a word when it is long", () => {
  assert.equal(starterTitle("  Summarize   the reports. "), "Summarize the reports.");
  const long =
    "Draft a one-page brief on this week's incidents, with owners and next steps for each one.";
  const title = starterTitle(long);
  assert.ok([...title].length <= 60, title);
  assert.equal(title, "Draft a one-page brief on this week's incidents, with…");
});
