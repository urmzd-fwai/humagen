import assert from "node:assert/strict";
import { afterEach, test } from "node:test";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { useState } from "react";
import { AgentMemory } from "./AgentMemory.tsx";
import type { Note } from "./api.ts";
import { stubFetch } from "./dom.ts";

let net: ReturnType<typeof stubFetch> | undefined;
afterEach(() => {
  cleanup();
  net?.restore();
  net = undefined;
});

const now = new Date().toISOString();
const note = (id: string, text: string, extra: Partial<Note> = {}): Note =>
  ({ id, text, kind: "fact", status: "approved", at: now, by_name: "Ana", ...extra }) as Note;
const refuse = (status: number, error: string) => () =>
  new Response(JSON.stringify({ error }), { status });
const settle = () => new Promise((r) => setTimeout(r, 50));
const line = () => (screen.getAllByLabelText("Note")[0] as HTMLTextAreaElement).value;

/** The page as it is used: a change reads the notes again. */
function Host({ start, reads }: { start: Note[]; reads?: { n: number } }) {
  const [notes, setNotes] = useState(start);
  return (
    <AgentMemory
      name="lead"
      notes={notes}
      canWrite
      onChanged={() => {
        if (reads) reads.n++;
        setNotes([...start]);
      }}
    />
  );
}

test("an edit saves when the line is left, and Escape puts the line back and saves nothing", async () => {
  net = stubFetch({
    "PUT /api/v1/agents/lead/memory/n1": (b) => note("n1", (b as { text: string }).text),
  });
  render(<Host start={[note("n1", "Ships on Fridays")]} />);
  const box = screen.getByDisplayValue("Ships on Fridays") as HTMLTextAreaElement;
  box.focus();
  fireEvent.change(box, { target: { value: "Ships on Mondays" } });
  fireEvent.keyDown(box, { key: "Escape" });
  await settle();
  assert.equal(net.seen.filter((s) => s.method === "PUT").length, 0);
  assert.equal(line(), "Ships on Fridays");
  // Changed and left with Enter, it is saved.
  const again = screen.getByDisplayValue("Ships on Fridays") as HTMLTextAreaElement;
  again.focus();
  fireEvent.change(again, { target: { value: "Ships on Mondays" } });
  fireEvent.keyDown(again, { key: "Enter" });
  await waitFor(() =>
    assert.deepEqual(
      net?.seen.filter((s) => s.method === "PUT").map((s) => s.body),
      [{ text: "Ships on Mondays", kind: "fact" }],
    ),
  );
});

test("a refused edit says why, and the line goes back to what is kept", async () => {
  const reads = { n: 0 };
  net = stubFetch({ "PUT /api/v1/agents/lead/memory/n1": refuse(409, "version conflict") });
  render(<Host start={[note("n1", "Ships on Fridays")]} reads={reads} />);
  const box = screen.getByDisplayValue("Ships on Fridays") as HTMLTextAreaElement;
  box.focus();
  fireEvent.change(box, { target: { value: "Ships on Mondays" } });
  fireEvent.keyDown(box, { key: "Enter" });
  await screen.findByText("version conflict");
  await waitFor(() => assert.equal(line(), "Ships on Fridays"));
  // What is kept may have changed since: it is read again.
  assert.equal(reads.n, 1);
});

test("a new note is cleared from its line once it is kept, and a refused one stays to try again", async () => {
  let refusing = true;
  net = stubFetch({
    "POST /api/v1/agents/lead/memory": (b) =>
      refusing ? refuse(400, "too many notes")() : note("n2", (b as { text: string }).text),
  });
  render(<Host start={[]} />);
  const add = screen.getByLabelText("Add a fact") as HTMLInputElement;
  fireEvent.change(add, { target: { value: "A long careful note" } });
  fireEvent.keyDown(add, { key: "Enter" });
  await screen.findByText("too many notes");
  assert.equal(
    (screen.getByLabelText("Add a fact") as HTMLInputElement).value,
    "A long careful note",
  );
  refusing = false;
  fireEvent.keyDown(screen.getByLabelText("Add a fact"), { key: "Enter" });
  await waitFor(() =>
    assert.equal((screen.getByLabelText("Add a fact") as HTMLInputElement).value, ""),
  );
  assert.deepEqual(
    net.seen.filter((s) => s.method === "POST").map((s) => s.body),
    [
      { text: "A long careful note", kind: "fact" },
      { text: "A long careful note", kind: "fact" },
    ],
  );
});

test("the Journal files each note under the day it was last written, one heading a day, newest first", async () => {
  const errors: string[] = [];
  const real = console.error;
  console.error = (...a: unknown[]) => errors.push(String(a[0]));
  try {
    const day = 86_400_000;
    const ago = (days: number) => new Date(Date.now() - days * day).toISOString();
    render(
      <AgentMemory
        name="lead"
        notes={[
          note("a", "newest written", { at: ago(0) }),
          note("b", "old note edited today", { at: ago(30), edited_at: ago(0) }),
          note("c", "middle note", { at: ago(10) }),
          note("d", "older one edited today", { at: ago(40), edited_at: ago(0) }),
        ]}
        canWrite={false}
        onChanged={() => {}}
      />,
    );
    fireEvent.click(screen.getByText("Journal"));
    await settle();
    const headings = [...document.querySelectorAll("section h3")].map((h) => h.textContent);
    assert.equal(headings.length, 2);
    assert.equal(headings[0], "Today");
    assert.equal(new Set(headings).size, headings.length);
    const today = screen.getByRole("region", { name: "Today" });
    assert.equal(today.querySelectorAll("li").length, 3);
    assert.equal(
      errors.filter((e) => /same key/i.test(e)).length,
      0,
      "each day is one group, with a key of its own",
    );
  } finally {
    console.error = real;
  }
});
