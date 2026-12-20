import assert from "node:assert/strict";
import { afterEach, test } from "node:test";
import { defaultCopy } from "@humagen/components";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import type { Note } from "./api.ts";
import { stubFetch } from "./dom.ts";
import { MemorySection } from "./SessionSections.tsx";

const words = defaultCopy.sessionPanel;
const path = "/api/v1/sessions/s_1/memory";

afterEach(() => cleanup());

const note = (over: Partial<Note>): Note =>
  ({
    id: "m_1",
    text: "We chose the blue design.",
    source: "person",
    status: "approved",
    at: "2026-11-30T00:00:00Z",
    ...over,
  }) as Note;

test("the Memory section shows the session's notes and decides its proposals", async () => {
  let notes = [
    note({}),
    note({ id: "m_2", text: "Ship on Friday.", status: "pending", source: "consolidated" }),
  ];
  const { seen, restore } = stubFetch({
    [`GET ${path}`]: () => ({ notes, can_write: true }),
    [`POST ${path}/approve`]: (body) => {
      const ids = (body as { ids: string[] }).ids;
      notes = notes.map((n) => (ids.includes(n.id) ? { ...n, status: "approved" } : n));
      return { approved: ids.length };
    },
    [`POST ${path}`]: (body) => {
      const added = note({ id: "m_3", text: (body as { text: string }).text });
      notes = [...notes, added];
      return added;
    },
    [`DELETE ${path}/m_1`]: () => {
      notes = notes.filter((n) => n.id !== "m_1");
      return undefined;
    },
  });
  try {
    render(<MemorySection thread="s_1" />);
    await screen.findByText("We chose the blue design.");
    assert.ok(screen.getByText(words.memoryProposed), "a proposal is marked");
    fireEvent.click(screen.getByRole("button", { name: words.memoryApprove }));
    await waitFor(() => assert.equal(screen.queryByText(words.memoryProposed), null));
    assert.ok(seen.some((s) => s.method === "POST" && s.path === `${path}/approve`));

    const input = screen.getByRole("textbox", { name: words.memoryPlaceholder });
    fireEvent.change(input, { target: { value: "  The budget is fixed.  " } });
    fireEvent.click(screen.getByRole("button", { name: words.memoryAdd }));
    await screen.findByText("The budget is fixed.");
    assert.deepEqual(seen.find((s) => s.method === "POST" && s.path === path)?.body, {
      text: "The budget is fixed.",
    });
    assert.equal((input as HTMLInputElement).value, "");

    const [remove] = screen.getAllByRole("button", { name: words.memoryRemove });
    assert.ok(remove, "a kept note can be removed");
    fireEvent.click(remove);
    await waitFor(() => assert.equal(screen.queryByText("We chose the blue design."), null));
  } finally {
    restore();
  }
});

test("someone who may not post reads the notes and changes nothing", async () => {
  const { restore } = stubFetch({
    [`GET ${path}`]: () => ({ notes: [note({})], can_write: false }),
  });
  try {
    render(<MemorySection thread="s_1" />);
    await screen.findByText("We chose the blue design.");
    assert.equal(screen.queryByRole("textbox"), null);
    assert.equal(screen.queryByRole("button", { name: words.memoryRemove }), null);
  } finally {
    restore();
  }
});

test("an empty memory says so, and one that cannot be read offers to try again", async () => {
  let fail = true;
  const { restore } = stubFetch({
    [`GET ${path}`]: () =>
      fail ? new Response("{}", { status: 500 }) : { notes: [], can_write: true },
  });
  try {
    render(<MemorySection thread="s_1" />);
    await screen.findByText(words.memoryFailed);
    fail = false;
    fireEvent.click(screen.getByRole("button", { name: words.retry }));
    await screen.findByText(words.memoryEmpty);
  } finally {
    restore();
  }
});

test("proposals waiting on a decision are listed first, before the kept notes they would hide", async () => {
  const kept = [1, 2, 3, 4].map((i) => note({ id: `m_${i}`, text: `Kept note ${i}.` }));
  const { restore } = stubFetch({
    [`GET ${path}`]: () => ({
      notes: [
        ...kept,
        note({ id: "m_p", text: "Ship on Friday.", status: "pending", source: "consolidated" }),
      ],
      can_write: true,
    }),
  });
  try {
    render(<MemorySection thread="s_1" />);
    await screen.findByText("Ship on Friday.");
    const shown = screen.getAllByTestId("memory-note");
    // Three are shown before Show More: the proposal first, then the kept notes in their order.
    assert.deepEqual(
      shown.map((n) => n.getAttribute("data-status")),
      ["pending", "approved", "approved"],
    );
    assert.match(shown[1]?.textContent ?? "", /Kept note 1\./);
    assert.ok(screen.getByRole("button", { name: words.memoryApprove }));
  } finally {
    restore();
  }
});

test("every proposal is shown, however many: Show More folds only kept notes", async () => {
  const proposals = [1, 2, 3, 4].map((i) =>
    note({ id: `m_p${i}`, text: `Proposal ${i}.`, status: "pending", source: "consolidated" }),
  );
  const kept = [1, 2].map((i) => note({ id: `m_${i}`, text: `Kept note ${i}.` }));
  const { restore } = stubFetch({
    [`GET ${path}`]: () => ({ notes: [...kept, ...proposals], can_write: true }),
  });
  try {
    render(<MemorySection thread="s_1" />);
    await screen.findByText("Proposal 4.");
    assert.deepEqual(
      screen.getAllByTestId("memory-note").map((n) => n.getAttribute("data-status")),
      ["pending", "pending", "pending", "pending"],
    );
    assert.equal(screen.getAllByRole("button", { name: words.memoryApprove }).length, 4);
    fireEvent.click(screen.getByRole("button", { name: words.showMore(2) }));
    assert.match(screen.getAllByTestId("memory-note")[5]?.textContent ?? "", /Kept note 2\./);
  } finally {
    restore();
  }
});
