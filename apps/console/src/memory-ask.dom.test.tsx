import assert from "node:assert/strict";
import { afterEach, test } from "node:test";
import { defaultCopy } from "@humagen/components";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { AgentMemory } from "./AgentMemory.tsx";
import type { MemoryAnswer, Note, Preferences } from "./api.ts";
import { stubFetch } from "./dom.ts";
import { PersonalMemorySettings } from "./MemorySettings.tsx";

const words = defaultCopy.memoryKeeping;
const path = "/api/v1/agents/lead/memory";

afterEach(() => cleanup());

const note = (over: Partial<Note>): Note =>
  ({
    id: "m_1",
    text: "Deploys run from the old script.",
    kind: "decision",
    source: "person",
    status: "approved",
    at: "2026-12-01T00:00:00Z",
    ...over,
  }) as Note;

/** The agent's Memory section as its page draws it, reading the notes again on a change. */
function renderAgentMemory(read: () => Note[]) {
  let notes = read();
  const view = render(
    <AgentMemory name="lead" notes={notes} canWrite onChanged={() => undefined} />,
  );
  const reload = () => {
    notes = read();
    view.rerender(<AgentMemory name="lead" notes={notes} canWrite onChanged={reload} />);
  };
  view.rerender(<AgentMemory name="lead" notes={notes} canWrite onChanged={reload} />);
  return view;
}

test("Ask or update answers from the notes it used and files changes as proposals to keep", async () => {
  let notes = [note({}), note({ id: "m_2", text: "Sam owns the checklist.", kind: "person" })];
  const answer: MemoryAnswer = {
    answer: "Deploys run from the old script. I proposed the change.",
    used: [notes[0] as Note],
    proposals: [],
    run: "r1",
  };
  const { seen, restore } = stubFetch({
    [`GET ${path}/settings`]: () => ({ on: true, writer: "housekeeper" }),
    [`POST ${path}/ask`]: () => {
      const change = note({
        id: "m_3",
        text: "Deploys run from the pipeline.",
        status: "pending",
        replaces: "m_1",
      });
      notes = [...notes, change];
      return { ...answer, proposals: [change] };
    },
    [`POST ${path}/approve`]: () => {
      notes = notes
        .filter((n) => n.id !== "m_3")
        .map((n) => (n.id === "m_1" ? { ...n, text: "Deploys run from the pipeline." } : n));
      return { approved: 1 };
    },
  });
  try {
    renderAgentMemory(() => notes);
    const box = await screen.findByRole("textbox", { name: words.ask.label });
    fireEvent.change(box, { target: { value: "Deploys now run from the pipeline." } });
    fireEvent.submit(box.closest("form") as HTMLFormElement);
    const card = await screen.findByRole("region", { name: words.ask.label });
    assert.ok(within(card).getByText(answer.answer));
    assert.ok(within(card).getByText(words.ask.used(1)), "it says which notes it used");
    assert.ok(within(card).getByText(words.ask.proposed(1)));
    assert.deepEqual(seen.find((s) => s.path === `${path}/ask`)?.body, {
      text: "Deploys now run from the pipeline.",
    });
    // The change waits as a proposal: the note is still as it was.
    const was = `${words.proposal.was}: Deploys run from the old script.`;
    await screen.findByText(was);
    assert.ok(screen.getByDisplayValue("Deploys run from the old script."));

    fireEvent.click(
      screen.getByRole("button", {
        name: `Keep: ${words.proposal.change} Deploys run from the pipeline.`,
      }),
    );
    await waitFor(() => assert.ok(screen.getByDisplayValue("Deploys run from the pipeline.")));
    // The section fades out after its last proposal.
    await waitFor(() => assert.equal(screen.queryByText(was), null));
    assert.deepEqual(seen.find((s) => s.path === `${path}/approve`)?.body, { ids: ["m_3"] });
  } finally {
    restore();
  }
});

test("a proposal that is discarded leaves at once and comes back if the discard fails", async () => {
  const notes = [note({ id: "m_9", text: "Releases happen on Tuesdays.", status: "pending" })];
  const { restore } = stubFetch({
    [`GET ${path}/settings`]: () => ({ on: true, writer: "housekeeper" }),
    [`DELETE ${path}/m_9`]: () =>
      new Response(JSON.stringify({ error: "the note could not be removed" }), { status: 500 }),
  });
  try {
    renderAgentMemory(() => notes);
    const discard = await screen.findByRole("button", {
      name: "Discard: Releases happen on Tuesdays.",
    });
    fireEvent.click(discard);
    const row = discard.closest("li") as HTMLElement;
    assert.equal(row.dataset.leaving, "true", "the row starts to leave at once");
    await screen.findByText("the note could not be removed");
    await waitFor(() => assert.equal(row.dataset.leaving, undefined, "it comes back"));
  } finally {
    restore();
  }
});

test("an agent's memory settings turn it off and delete it after a confirm step", async () => {
  let on = true;
  let deleted = false;
  const { seen, restore } = stubFetch({
    [`GET ${path}/settings`]: () => ({ on, writer: "housekeeper" }),
    [`PUT ${path}/settings`]: (body) => {
      on = (body as { on: boolean }).on;
      return { on, writer: "housekeeper" };
    },
    [`DELETE ${path}`]: () => {
      deleted = true;
      return undefined;
    },
  });
  try {
    renderAgentMemory(() => [note({})]);
    const toggle = await screen.findByRole("switch", { name: words.agent.on });
    assert.ok(screen.getByText("Housekeeper"), "it names the agent that writes the notes");
    fireEvent.click(toggle);
    await screen.findByText(words.agent.offHint);
    assert.deepEqual(seen.find((s) => s.method === "PUT")?.body, { on: false });

    fireEvent.click(screen.getByRole("button", { name: words.confirm.delete }));
    assert.equal(deleted, false, "the first press only asks");
    assert.ok(screen.getByText(words.confirm.body));
    assert.ok(screen.getByRole("button", { name: words.confirm.cancel }));
    fireEvent.click(screen.getByRole("button", { name: words.confirm.delete }));
    await waitFor(() => assert.equal(deleted, true));
  } finally {
    restore();
  }
});

test("with no memory agent the bar is not offered and says why", async () => {
  const { restore } = stubFetch({
    [`GET ${path}/settings`]: () => ({ on: true, writer: "" }),
  });
  try {
    renderAgentMemory(() => [note({})]);
    await screen.findByText(words.ask.noAgent);
    assert.equal(screen.queryByRole("textbox", { name: words.ask.label }), null);
  } finally {
    restore();
  }
});

const prefs = (personal: Partial<NonNullable<Preferences["personal"]>> = {}): Preferences =>
  ({
    display_name: "",
    theme: "system",
    accent: "",
    has_photo: false,
    photo_version: 0,
    pinned: [],
    muted: [],
    personal: {
      briefing: "",
      notifications: {},
      quiet_start: "",
      quiet_end: "",
      timezone: "UTC",
      remember: true,
      use_personal_memory_in_projects: false,
      ...personal,
    },
  }) as Preferences;

test("personal memory settings save each switch and Manage opens the memory with its bar", async () => {
  const saved: unknown[] = [];
  const { restore } = stubFetch({
    "GET /api/v1/me/memory": () => ({
      notes: [note({ id: "m_p", text: "Prefers short answers.", kind: "preference" })],
    }),
    "PATCH /api/v1/preferences": (body) => {
      saved.push(body);
      return { ...prefs(), ...(body as object) };
    },
  });
  try {
    render(
      <PersonalMemorySettings
        prefs={prefs()}
        read
        memoryAgent="housekeeper"
        onPrefs={() => undefined}
      />,
      { reactStrictMode: true },
    );
    await screen.findByText(words.personal.summaryHint(1, "").split(",")[0] as string, {
      exact: false,
    });
    const remove = screen.getByRole("button", { name: words.confirm.delete });
    assert.ok(document.activeElement !== remove);
    fireEvent.click(remove);
    const cancel = screen.getByRole("button", { name: words.confirm.cancel });
    assert.ok(document.activeElement === cancel);
    fireEvent.click(cancel);
    assert.ok(
      document.activeElement === screen.getByRole("button", { name: words.confirm.delete }),
    );
    fireEvent.click(screen.getByRole("switch", { name: words.personal.tools }));
    await waitFor(() => assert.equal(saved.length, 1));
    const sent = saved[0] as { personal: { remember_from_tools: boolean; remember: boolean } };
    assert.equal(sent.personal.remember_from_tools, true);
    assert.equal(sent.personal.remember, true, "the other choices are sent as they were");

    fireEvent.click(screen.getByRole("button", { name: words.personal.manage }));
    const dialog = await screen.findByRole("dialog", { hidden: true });
    assert.ok(within(dialog).getByDisplayValue("Prefers short answers."));
    assert.ok(within(dialog).getByRole("textbox", { name: words.ask.label, hidden: true }));
  } finally {
    restore();
  }
});

test("with Remember off, learning from tool runs is off and cannot be turned on", async () => {
  const { restore } = stubFetch({ "GET /api/v1/me/memory": () => ({ notes: [] }) });
  try {
    render(
      <PersonalMemorySettings
        prefs={prefs({ remember: false, remember_from_tools: true })}
        read
        memoryAgent=""
        onPrefs={() => undefined}
      />,
    );
    const tools = await screen.findByRole("switch", { name: words.personal.tools });
    assert.equal(tools.getAttribute("aria-checked"), "false");
    assert.ok((tools as HTMLButtonElement).disabled);
    await screen.findByText(words.personal.summaryHint(0, ""));
  } finally {
    restore();
  }
});
