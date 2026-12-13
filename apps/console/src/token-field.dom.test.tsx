import assert from "node:assert/strict";
import { afterEach, test } from "node:test";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { useState } from "react";
import { stubFetch } from "./dom.ts";
import { CallPolicyEditor } from "./Governance.tsx";
import { TokenField } from "./TokenField.tsx";

let net: ReturnType<typeof stubFetch> | undefined;
afterEach(() => {
  cleanup();
  net?.restore();
  net = undefined;
});

const options = ["Ada", "Bo", "Cy"].map((label) => ({ value: label.toLowerCase(), label }));

function Field({ free = false, start = [] as string[] }) {
  const [value, setValue] = useState<string[]>(start);
  return (
    <>
      <TokenField label="Pick" value={value} options={options} free={free} onChange={setValue} />
      <output data-testid="value">{JSON.stringify(value)}</output>
    </>
  );
}
const picked = () => JSON.parse(screen.getByTestId("value").textContent ?? "[]");
const active = (box: HTMLElement) =>
  document.getElementById(box.getAttribute("aria-activedescendant") ?? "")?.textContent;

test("the suggestions are a listbox of options the arrow keys move through, and Enter picks the marked one", () => {
  render(<Field />);
  const box = screen.getByRole("combobox", { name: "Pick" });
  fireEvent.focus(box);
  const list = screen.getByRole("listbox", { name: "Pick" });
  assert.deepEqual(
    within(list)
      .getAllByRole("option")
      .map((o) => o.textContent),
    ["Ada", "Bo", "Cy"],
  );
  assert.equal(box.getAttribute("aria-expanded"), "true");
  assert.equal(box.getAttribute("aria-controls"), list.id);
  // The first is marked, and the screen reader is told which through the input.
  assert.equal(active(box), "Ada");
  fireEvent.keyDown(box, { key: "ArrowDown" });
  fireEvent.keyDown(box, { key: "ArrowDown" });
  assert.equal(active(box), "Cy");
  assert.equal(
    within(list).getByRole("option", { name: "Cy" }).getAttribute("aria-selected"),
    "true",
  );
  // Down from the last goes round to the first, and Up from the first to the last.
  fireEvent.keyDown(box, { key: "ArrowDown" });
  assert.equal(active(box), "Ada");
  fireEvent.keyDown(box, { key: "ArrowUp" });
  assert.equal(active(box), "Cy");
  fireEvent.keyDown(box, { key: "ArrowUp" });
  fireEvent.keyDown(box, { key: "Enter" });
  assert.deepEqual(picked(), ["bo"]);
  // A picked one is offered no more, and focus stays in the field for the next.
  assert.deepEqual(
    within(screen.getByRole("listbox"))
      .getAllByRole("option")
      .map((o) => o.textContent),
    ["Ada", "Cy"],
  );
  assert.equal(document.activeElement, box);
});

test("Escape closes the suggestions, Down opens them again, and a click on an option picks it", () => {
  render(<Field />);
  const box = screen.getByRole("combobox", { name: "Pick" });
  fireEvent.focus(box);
  fireEvent.keyDown(box, { key: "Escape" });
  assert.equal(screen.queryByRole("listbox"), null);
  assert.equal(box.getAttribute("aria-expanded"), "false");
  assert.equal(box.getAttribute("aria-activedescendant"), null);
  fireEvent.keyDown(box, { key: "ArrowDown" });
  const cy = within(screen.getByRole("listbox")).getByRole("option", { name: "Cy" });
  // Pressing an option picks it and keeps focus in the field.
  assert.equal(fireEvent.mouseDown(cy), false);
  assert.deepEqual(picked(), ["cy"]);
  assert.equal(document.activeElement, box);
  // Nothing in the list is a stop for Tab: the arrow keys reach every option.
  assert.equal(
    document.querySelectorAll("[role=listbox] button, [role=listbox] [tabindex]").length,
    0,
  );
});

test("a field that takes typed names keeps what is typed as it is, last among the suggestions", () => {
  render(<Field free />);
  const box = screen.getByRole("combobox", { name: "Pick" });
  fireEvent.focus(box);
  fireEvent.change(box, { target: { value: "slack:U1" } });
  assert.deepEqual(
    within(screen.getByRole("listbox"))
      .getAllByRole("option")
      .map((o) => o.textContent),
    ["Add “slack:U1”"],
  );
  fireEvent.keyDown(box, { key: "Enter" });
  fireEvent.change(box, { target: { value: "a" } });
  // A match comes first; what is typed is the last option, reached with Down.
  assert.deepEqual(
    within(screen.getByRole("listbox"))
      .getAllByRole("option")
      .map((o) => o.textContent),
    ["Ada", "Add “a”"],
  );
  fireEvent.keyDown(box, { key: "ArrowDown" });
  fireEvent.keyDown(box, { key: "Enter" });
  assert.deepEqual(picked(), ["slack:U1", "a"]);
  // A chip already kept is not offered again.
  fireEvent.change(box, { target: { value: "slack:U1" } });
  assert.equal(screen.queryByRole("listbox"), null);
});

test("a field that takes no typed names offers nothing for a name no list holds", () => {
  render(<Field />);
  const box = screen.getByRole("combobox", { name: "Pick" });
  fireEvent.focus(box);
  fireEvent.change(box, { target: { value: "slack:U1" } });
  assert.equal(screen.queryByRole("listbox"), null);
  fireEvent.keyDown(box, { key: "Enter" });
  assert.deepEqual(picked(), []);
});

const policy = (extra: object = {}) => ({
  agent: "boss",
  callers: "anyone",
  approval: "always",
  approvers: [],
  expires_seconds: 86400,
  version: 3,
  ...extra,
});

test("who approves a call waits for a known directory handle and preserves existing subjects", async () => {
  net = stubFetch({
    "GET /api/v1/agents/boss/call-policy": () => policy({ approvers: ["slack:U1", "role:viewer"] }),
    "GET /api/v1/people": () => ({
      people: [
        {
          name: "Pat",
          handle: "pat",
          roles: [],
          picture: null,
        },
        { name: "Sam", handle: "sam", roles: [], picture: null },
      ],
    }),
    "PUT /api/v1/agents/boss/call-policy": (b) => ({ ...(b as object), agent: "boss", version: 4 }),
  });
  render(<CallPolicyEditor agent="boss" agents={[]} canWrite />);
  const box = await screen.findByRole("combobox", { name: "Who approves a call" });
  // What was saved, a custom role and a host's name among them, is shown and kept.
  assert.ok(screen.getByText("slack:U1"));
  assert.ok(screen.getByText("role:viewer"));
  fireEvent.focus(box);
  fireEvent.change(box, { target: { value: "Pat" } });
  fireEvent.keyDown(box, { key: "Enter" });
  const pat = await screen.findByRole("option", { name: /Pat/ });
  assert.equal(screen.queryByRole("option", { name: /Sam/ }), null);
  fireEvent.mouseDown(pat);
  fireEvent.change(box, { target: { value: "slack:U2" } });
  fireEvent.keyDown(box, { key: "Enter" });
  fireEvent.click(screen.getByText("Save Call Policy"));
  await waitFor(() => assert.ok(net?.seen.some((s) => s.method === "PUT")));
  const put = net?.seen.find((s) => s.method === "PUT");
  assert.deepEqual((put?.body as { approvers: unknown }).approvers, [
    "slack:U1",
    "role:viewer",
    "@pat",
  ]);
});

test("a saved wait the list does not offer is shown as it is, not as the first choice", async () => {
  net = stubFetch({
    "GET /api/v1/agents/boss/call-policy": () => policy({ expires_seconds: 7200 }),
  });
  render(<CallPolicyEditor agent="boss" agents={[]} canWrite />);
  const wait = (await screen.findByLabelText("Deny if nobody answers within")) as HTMLSelectElement;
  assert.equal(wait.value, "7200");
  assert.equal(wait.options[wait.selectedIndex]?.textContent, "2 hours");
  assert.match(screen.getByTestId("call-policy-words").textContent ?? "", /2 hours/);
  // One hour is said in the singular, and choosing it is a change.
  const hour = [...wait.options].find((o) => o.value === "3600");
  assert.equal(hour?.textContent, "1 hour");
  fireEvent.change(wait, { target: { value: "3600" } });
  assert.match(screen.getByTestId("call-policy-words").textContent ?? "", /1 hour\b/);
});
