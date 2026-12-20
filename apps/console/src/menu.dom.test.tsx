import assert from "node:assert/strict";
import { afterEach, test } from "node:test";
import { act, cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { Menu, type Option } from "./ui.tsx";

// The shared Menu once open: its filter is a combobox over the list, its
// groups are labelled, the row the keys reached is ringed, and a pane's menu
// fits the pane it is in.

const undo: (() => void)[] = [];
afterEach(() => {
  cleanup();
  for (const put of undo.splice(0).reverse()) put();
});

const many: Option[] = Array.from({ length: 10 }, (_, i) => ({
  value: `agent-${i}`,
  label: `Agent ${i}`,
  keywords: `@agent-${i}`,
  hint: `What agent ${i} does`,
  ...(i < 2 ? { group: "In this session" } : { group: "Other agents" }),
}));
const few: Option[] = [
  { value: "lead", label: "Lead" },
  { value: "helper", label: "Helper" },
];

const openMenu = (name: string) => fireEvent.click(screen.getByRole("button", { name }));

/** Says the pointer is coarse, as a phone's is, until the test ends. */
function touch() {
  const real = window.matchMedia;
  window.matchMedia = ((query: string) =>
    ({
      matches: query === "(pointer: coarse)",
      media: query,
      addEventListener() {},
      removeEventListener() {},
    }) as unknown as MediaQueryList) as typeof window.matchMedia;
  undo.push(() => {
    window.matchMedia = real;
  });
}

/** Gives elements the boxes a laid-out page would, by a test of each. */
function boxes(of: (el: HTMLElement) => { top: number; bottom: number } | undefined) {
  const real = HTMLElement.prototype.getBoundingClientRect;
  HTMLElement.prototype.getBoundingClientRect = function (this: HTMLElement) {
    const box = of(this);
    if (!box) return real.call(this);
    return {
      top: box.top,
      bottom: box.bottom,
      y: box.top,
      height: box.bottom - box.top,
      left: 0,
      right: 300,
      x: 0,
      width: 300,
      toJSON() {},
    } as DOMRect;
  };
  undo.push(() => {
    HTMLElement.prototype.getBoundingClientRect = real;
  });
}

test("a long menu's filter is a combobox that owns the list and names the row the keys reached", () => {
  render(<Menu label="Agent" value="" shows="Pick" options={many} onChange={() => {}} />);
  openMenu("Agent");
  const filter = screen.getByRole("combobox", { name: "Filter agent" });
  const list = screen.getByRole("listbox", { name: "Agent" });
  assert.equal(document.activeElement, filter);
  assert.equal(filter.getAttribute("aria-controls"), list.id);
  assert.equal(filter.getAttribute("aria-expanded"), "true");
  assert.equal(filter.getAttribute("aria-autocomplete"), "list");
  const first = within(list).getAllByRole("option")[0];
  assert.equal(filter.getAttribute("aria-activedescendant"), first?.id);
  // The list is not focused, so it does not claim the active row.
  assert.equal(list.hasAttribute("aria-activedescendant"), false);
  fireEvent.keyDown(filter, { key: "ArrowDown" });
  const second = within(list).getAllByRole("option")[1];
  assert.equal(filter.getAttribute("aria-activedescendant"), second?.id);
  // The filter matches an option's own words, such as its handle.
  fireEvent.change(filter, { target: { value: "@agent-4" } });
  assert.deepEqual(
    within(list)
      .getAllByRole("option")
      .map((o) => o.textContent),
    ["Agent 4What agent 4 does"],
  );
});

test("a menu's groups are labelled for assistive technology, and a menu without groups has none", () => {
  render(<Menu label="Agent" value="" shows="Pick" options={many} onChange={() => {}} />);
  openMenu("Agent");
  const groups = within(screen.getByRole("listbox")).getAllByRole("group");
  assert.deepEqual(
    groups.map(
      (g) => document.getElementById(g.getAttribute("aria-labelledby") ?? "")?.textContent,
    ),
    ["In this session", "Other agents"],
  );
  assert.deepEqual(
    groups.map((g) => within(g).getAllByRole("option").length),
    [2, 8],
  );
  cleanup();
  render(<Menu label="Agent" value="lead" options={few} onChange={() => {}} />);
  openMenu("Agent: Lead");
  assert.equal(within(screen.getByRole("listbox")).queryAllByRole("group").length, 0);
});

test("the row the keys reached is ringed, and the pointer only tints it", () => {
  render(<Menu label="Agent" value="lead" options={few} onChange={() => {}} />);
  fireEvent.keyDown(screen.getByRole("button", { name: "Agent: Lead" }), { key: "ArrowDown" });
  const [lead, helper] = within(screen.getByRole("listbox")).getAllByRole("option");
  assert.equal(lead?.getAttribute("data-via"), "keys", "opened from the keyboard");
  fireEvent.keyDown(screen.getByRole("listbox"), { key: "ArrowDown" });
  assert.equal(helper?.getAttribute("data-via"), "keys");
  assert.ok(helper?.className.includes("data-[via=keys]:outline-aui-accent"));
  fireEvent.mouseMove(lead as HTMLElement);
  assert.equal(lead?.getAttribute("data-active"), "true");
  assert.equal(lead?.hasAttribute("data-via"), false);
  assert.equal(helper?.hasAttribute("data-via"), false);
});

test("Escape in a filled filter clears it without closing a sheet; on an empty one it closes the menu only", () => {
  render(<Menu label="Agent" value="" shows="Pick" options={many} onChange={() => {}} />);
  openMenu("Agent");
  const filter = screen.getByRole("combobox");
  fireEvent.change(filter, { target: { value: "4" } });
  assert.equal(
    fireEvent.keyDown(filter, { key: "Escape" }),
    false,
    "the sheet is not asked to close",
  );
  assert.equal((filter as HTMLInputElement).value, "");
  assert.ok(screen.getByRole("listbox"));
  assert.equal(fireEvent.keyDown(filter, { key: "Escape" }), false);
  assert.equal(
    screen.getByRole("button", { name: "Agent" }).getAttribute("aria-expanded"),
    "false",
  );
});

test("a pane's menu is as wide as its line, and on a touch screen opens on the list, not the filter", () => {
  touch();
  render(
    <Menu pane label="Hand off" value="" shows="Hand Off" options={many} onChange={() => {}} />,
  );
  openMenu("Hand off");
  const list = screen.getByRole("listbox", { name: "Hand off" });
  const panel = list.closest<HTMLElement>(".humagen-glass-pop");
  assert.ok(panel?.className.split(" ").includes("w-full"));
  assert.ok(!panel?.className.includes("w-max"));
  // However wide the pane: no cap that other menus keep leaves it short of its line.
  assert.ok(!panel?.className.includes("max-w-"), panel?.className ?? "no panel");
  assert.equal(document.activeElement, list, "the screen's keyboard does not cover the list");
  assert.ok(list.getAttribute("aria-activedescendant"));
  assert.ok(list.className.includes("overscroll-contain"));
  for (const row of within(list).getAllByRole("option"))
    assert.ok(row.className.includes("pointer-coarse:min-h-11"), "each row is 44px on touch");
  // A long description stops at two lines: nothing else may set its display.
  const hint = within(list).getByText("What agent 0 does");
  assert.ok(hint.className.split(" ").includes("line-clamp-2"));
  assert.ok(!hint.className.split(" ").includes("block"), hint.className);
  // Typing on the list goes to the filter.
  fireEvent.keyDown(list, { key: "a" });
  assert.equal(document.activeElement, screen.getByRole("combobox"));
});

test("a pane's menu opens in the room its scroller has, never taller than that room", () => {
  // The pane scrolls from 100 to 600; its Hand Off sits at 480 to 500, so 100px are left below.
  boxes((el) =>
    el.dataset.scroller !== undefined
      ? { top: 100, bottom: 600 }
      : el.dataset.line !== undefined
        ? { top: 480, bottom: 500 }
        : undefined,
  );
  render(
    <div data-scroller style={{ overflowY: "auto" }}>
      <Menu pane label="Hand off" value="" shows="Hand Off" options={many} onChange={() => {}} />
    </div>,
  );
  const line = screen.getByRole("button", { name: "Hand off" }).parentElement as HTMLElement;
  line.dataset.line = "";
  openMenu("Hand off");
  const panel = screen.getByRole("listbox").closest<HTMLElement>(".humagen-glass-pop");
  assert.ok(panel?.className.includes("bottom-full"), "it opens up, where the room is");
  assert.equal(panel?.style.maxHeight, "320px");
  cleanup();
  // Low in a short pane: no taller than the room above it.
  boxes((el) =>
    el.dataset.scroller !== undefined
      ? { top: 300, bottom: 600 }
      : el.dataset.line !== undefined
        ? { top: 500, bottom: 520 }
        : undefined,
  );
  render(
    <div data-scroller style={{ overflowY: "auto" }}>
      <Menu pane label="Hand off" value="" shows="Hand Off" options={many} onChange={() => {}} />
    </div>,
  );
  (screen.getByRole("button", { name: "Hand off" }).parentElement as HTMLElement).dataset.line = "";
  openMenu("Hand off");
  const low = screen.getByRole("listbox").closest<HTMLElement>(".humagen-glass-pop");
  assert.ok(low?.className.includes("bottom-full"));
  assert.equal(low?.style.maxHeight, `${500 - 300 - 12}px`);
});

test("a long menu's list, once clicked into, names the row the keys reach; the filter names it once it has focus again", () => {
  render(<Menu label="Agent" value="" shows="Pick" options={many} onChange={() => {}} />);
  openMenu("Agent");
  const filter = screen.getByRole("combobox");
  const list = screen.getByRole("listbox");
  assert.equal(list.hasAttribute("aria-activedescendant"), false);
  // A click on a heading, the padding or the scrollbar moves focus to the list.
  act(() => list.focus());
  assert.equal(document.activeElement, list);
  fireEvent.keyDown(list, { key: "ArrowDown" });
  const second = within(list).getAllByRole("option")[1];
  assert.equal(list.getAttribute("aria-activedescendant"), second?.id);
  assert.equal(second?.getAttribute("data-via"), "keys");
  act(() => filter.focus());
  assert.equal(list.hasAttribute("aria-activedescendant"), false);
  assert.equal(filter.getAttribute("aria-activedescendant"), second?.id);
});

test("a pane's menu that waits is aria-disabled, so it keeps focus, and opens on nothing", () => {
  render(
    <Menu
      pane
      disabled
      label="Hand off"
      value=""
      shows="Hand Off"
      options={few}
      onChange={() => {}}
    />,
  );
  const control = screen.getByRole("button", { name: "Hand off" }) as HTMLButtonElement;
  assert.equal(control.disabled, false, "a disabled button would drop focus to the page");
  assert.equal(control.getAttribute("aria-disabled"), "true");
  control.focus();
  assert.equal(document.activeElement, control);
  fireEvent.click(control);
  fireEvent.keyDown(control, { key: "ArrowDown" });
  assert.equal(control.getAttribute("aria-expanded"), "false");
  assert.equal(screen.queryByRole("listbox"), null);
  cleanup();
  // Any other menu that waits is disabled, as before.
  render(<Menu disabled label="Agent" value="lead" options={few} onChange={() => {}} />);
  assert.equal(
    (screen.getByRole("button", { name: "Agent: Lead" }) as HTMLButtonElement).disabled,
    true,
  );
});
