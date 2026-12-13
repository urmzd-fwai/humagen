import assert from "node:assert/strict";
import { afterEach, test } from "node:test";
import { defaultCopy } from "@humagen/components";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { useContext } from "react";
import type { Me } from "./api.ts";
import { ConversationPage } from "./ConversationShell.tsx";
import { type Column, DataTable } from "./DataTable.tsx";
import { stubFetch } from "./dom.ts";
import { goToPlaces, settingsGroups } from "./navigationLists.ts";
import { PLACE_ICONS } from "./placeIcons.tsx";
import { unreadPrefs } from "./preferences.ts";
import { QuickSwitcher } from "./QuickSwitcher.tsx";
import { documentTitle, href } from "./route.ts";
import { PhoneFolded } from "./SessionViews.tsx";
import { SettingsFrame, SettingsNav } from "./Settings.tsx";
import { ShortcutHelp } from "./ShortcutHelp.tsx";
import { PhoneBarActions, Sidebar } from "./Sidebar.tsx";
import { globalShortcut, keysOf, SHORTCUT_SCOPES, SHORTCUTS, shortcut } from "./shortcuts.ts";

// Navigation (gap register, Navigation): search finds pages and actions, one key
// list, both settings groups, one glyph and one name per place, a project you can
// go back to, and places that stay in view.

let net: ReturnType<typeof stubFetch> | undefined;
afterEach(() => {
  if (!net) return;
  cleanup();
  net.restore();
  net = undefined;
});

const nav = defaultCopy.navigation;
const words = defaultCopy.projectSwitcher;
const keys = defaultCopy.keyboardShortcuts;
const everything = [
  "runs:read",
  "runs:write",
  "alerts:read",
  "projects:read",
  "projects:govern",
  "agents:read",
  "agents:write",
  "schedules:read",
  "artifacts:read",
  "knowledge:read",
  "people:read",
  "clients:write",
];
const allowed = (granted: string[]) => (permission: string) => granted.includes(permission);
const nothingFound = () => stubFetch({ "GET /api/discovery": () => ({ items: [] }) });

test("search offers what the person may do, each action with its keys, before anything is typed", async () => {
  net = nothingFound();
  let shown = 0;
  render(
    <QuickSwitcher
      can={allowed(everything)}
      roles={["admin"]}
      onShortcuts={() => shown++}
      onClose={() => {}}
      onGo={() => {}}
    />,
  );
  const actions = within(screen.getByRole("group", { name: words.actions }));
  assert.equal(actions.getByRole("option", { name: nav.newSession }).getAttribute("href"), "/");
  assert.equal(
    actions.getByRole("option", { name: nav.newAgent }).getAttribute("href"),
    "/agents/new",
  );
  const help = actions.getByRole("option", { name: nav.shortcuts });
  assert.equal(help.querySelector("kbd")?.textContent, keysOf(shortcut("shortcuts")));
  assert.equal(help.getAttribute("aria-keyshortcuts"), "?");
  fireEvent.click(help);
  assert.equal(shown, 1);
  // Places wait for a word: the list stays short until one is typed.
  assert.equal(screen.queryByRole("group", { name: words.goTo }), null);
  await screen.findByRole("option", { name: nav.sessions });
  assert.equal(screen.queryByText(words.empty), null);
});

test("typing finds pages by their names: Usage and New Agent, as the gap register asked", async () => {
  net = nothingFound();
  const went: unknown[] = [];
  render(
    <QuickSwitcher
      can={allowed(everything)}
      roles={["admin"]}
      onClose={() => {}}
      onGo={(route) => went.push(route)}
    />,
  );
  const box = screen.getByRole("combobox", { name: words.search });
  fireEvent.change(box, { target: { value: "usage" } });
  const goTo = within(screen.getByRole("group", { name: words.goTo }));
  const usage = goTo.getByRole("option", { name: nav.usage });
  assert.equal(usage.getAttribute("href"), "/settings/usage");
  fireEvent.click(usage);
  assert.deepEqual(went, [{ page: "usage" }]);
  fireEvent.change(box, { target: { value: "new agent" } });
  assert.ok(
    within(screen.getByRole("group", { name: words.actions })).getByRole("option", {
      name: nav.newAgent,
    }),
  );
  // A found place counts: the empty line is not said over it.
  fireEvent.change(box, { target: { value: "approv" } });
  assert.ok(
    within(screen.getByRole("group", { name: words.goTo })).getByRole("option", {
      name: nav.approvals,
    }),
  );
  await waitFor(() => assert.equal(screen.queryByText(words.empty), null));
  // The arrow keys move from the field through the places too.
  fireEvent.keyDown(box, { key: "ArrowDown" });
  assert.equal(document.activeElement?.textContent, nav.approvals);
});

test("Enter in search opens the first result, which is shown chosen while the person types", async () => {
  net = stubFetch({
    "GET /api/discovery": () => ({
      items: [
        { kind: "message", id: "th-a:m-2", thread: "th-a", message: "m-2", title: "Launch plan" },
        { kind: "file", id: "art-a", title: "launch.docx" },
      ],
    }),
  });
  const went: unknown[] = [];
  let closed = 0;
  render(
    <QuickSwitcher
      can={allowed(everything)}
      roles={["admin"]}
      onClose={() => closed++}
      onGo={(route) => went.push(route)}
    />,
  );
  const box = screen.getByRole("combobox", { name: words.search });
  box.focus();
  // Nothing typed: Enter opens nothing, and nothing is shown chosen.
  await screen.findByRole("option", { name: /^Launch plan/ });
  assert.equal(document.querySelector("[data-preselected]"), null);
  assert.equal(box.hasAttribute("aria-activedescendant"), false);
  assert.equal(document.querySelector("[aria-selected]"), null);
  fireEvent.keyDown(box, { key: "Enter" });
  assert.deepEqual(went, []);
  // A place found by its name comes first, so Enter opens it.
  fireEvent.change(box, { target: { value: "usage" } });
  const usage = within(screen.getByRole("group", { name: words.goTo })).getByRole("option", {
    name: nav.usage,
  });
  assert.ok(usage.hasAttribute("data-preselected"));
  assert.equal(document.querySelectorAll("[data-preselected]").length, 1);
  // The field names the chosen row as its active descendant, so it is announced.
  assert.equal(box.getAttribute("aria-activedescendant"), usage.id);
  assert.equal(usage.getAttribute("aria-selected"), "true");
  assert.equal(document.querySelectorAll("[aria-selected]").length, 1);
  fireEvent.keyDown(box, { key: "Enter" });
  assert.deepEqual(went, [{ page: "usage" }]);
  assert.equal(closed, 1);
  // With no place or action found, the first record is the one.
  fireEvent.change(box, { target: { value: "launch" } });
  const plan = await screen.findByRole("option", { name: /^Launch plan/ });
  assert.ok(plan.hasAttribute("data-preselected"));
  assert.equal(box.getAttribute("aria-activedescendant"), plan.id);
  assert.equal(plan.getAttribute("aria-selected"), "true");
  fireEvent.keyDown(box, { key: "Enter" });
  assert.deepEqual(went.at(-1), { page: "conversation", id: "th-a", message: "m-2" });
  // The field is a combobox over a listbox: groups of options, each out of the tab order,
  // still a link a person may open in a new tab, and holding nothing else to press.
  const list = screen.getByRole("listbox", { name: words.results });
  assert.equal(box.getAttribute("aria-controls"), list.id);
  assert.equal(box.getAttribute("aria-autocomplete"), "list");
  assert.equal(box.getAttribute("aria-expanded"), "true");
  assert.ok(within(list).getByRole("group", { name: words.results }));
  const options = within(list).getAllByRole("option");
  assert.ok(options.length > 0);
  for (const row of options) {
    assert.equal(row.tabIndex, -1, row.textContent ?? "");
    assert.equal(row.querySelector("a, button, input, [tabindex]"), null, row.textContent ?? "");
  }
  assert.equal(
    plan.getAttribute("href"),
    href({ page: "conversation", id: "th-a", message: "m-2" }),
  );
  for (const child of list.children) assert.equal(child.getAttribute("role"), "group");
  // Once the arrows move into the results, the focused row is the one, not the first: it is
  // chosen, and focus names it, so the field names no active descendant.
  fireEvent.keyDown(box, { key: "ArrowDown" });
  fireEvent.blur(box);
  const [top, next] = options;
  assert.equal(document.activeElement, top);
  assert.equal(document.querySelector("[data-preselected]"), null);
  assert.equal(box.hasAttribute("aria-activedescendant"), false);
  assert.deepEqual([...document.querySelectorAll("[aria-selected]")], [top]);
  // The chosen row follows the arrows.
  fireEvent.keyDown(top as HTMLElement, { key: "ArrowDown" });
  assert.equal(document.activeElement, next);
  assert.deepEqual([...document.querySelectorAll("[aria-selected]")], [next]);
  assert.equal(box.hasAttribute("aria-activedescendant"), false);
  // Back up past the first row, the field has focus and the first result is chosen again.
  fireEvent.keyDown(next as HTMLElement, { key: "ArrowUp" });
  fireEvent.keyDown(top as HTMLElement, { key: "ArrowUp" });
  assert.equal(document.activeElement, box);
  assert.equal(box.getAttribute("aria-activedescendant"), top?.id);
  assert.deepEqual([...document.querySelectorAll("[aria-selected]")], [top]);
});

test("search lists no place or action the person may not use, and a kind narrows it to records", async () => {
  net = nothingFound();
  render(<QuickSwitcher can={allowed(["runs:read"])} onClose={() => {}} onGo={() => {}} />);
  const box = screen.getByRole("combobox", { name: words.search });
  assert.equal(screen.queryByRole("group", { name: words.actions }), null);
  fireEvent.change(box, { target: { value: "audit" } });
  assert.equal(screen.queryByRole("group", { name: words.goTo }), null);
  fireEvent.change(box, { target: { value: "sessions" } });
  assert.ok(screen.getByRole("group", { name: words.goTo }));
  // Sessions is named as the sidebar names it.
  fireEvent.click(screen.getByRole("button", { name: nav.sessions }));
  assert.equal(screen.queryByRole("group", { name: words.goTo }), null);
});

test("Go To is built from the navigation a person has, once each, by the names their pages use", () => {
  const can = allowed(everything);
  const places = goToPlaces(can, ["admin"]);
  const labels = places.map((p) => p.label);
  assert.equal(new Set(labels).size, labels.length, "each place once");
  // The events and their agents are in Settings > Events, so Go To lists the places around it.
  for (const label of [
    nav.sessions,
    nav.alerts,
    nav.approvals,
    nav.skills,
    nav.files,
    nav.usage,
    nav.profile,
  ])
    assert.ok(labels.includes(label), label);
  // Each label is the browser tab's name for that page.
  for (const place of places) {
    if (place.route.page === "knowledge") continue;
    assert.equal(documentTitle(place.route), `${place.label} - Humagen`, place.id);
  }
  // A member who cannot change the workspace sees only the groups holding a page they may read.
  const member = settingsGroups(allowed(["runs:read"]), ["member"]);
  assert.deepEqual(
    member.map((g) => g.title),
    [nav.you, nav.records],
  );
  assert.deepEqual(
    member[1]?.items.map((i) => i.label),
    [nav.usage],
  );
  // Someone who may see none of the workspace's sees You alone, with no empty heading.
  assert.deepEqual(
    settingsGroups(() => false).map((g) => g.title),
    [nav.you],
  );
  // You holds what is the person's own; the workspace's sections are split by what they set.
  const everyone = settingsGroups(allowed(everything), ["admin"]);
  assert.deepEqual(
    everyone.map((g) => [g.title, g.items.map((i) => i.label)]),
    [
      [nav.you, [nav.profile, nav.notifications, nav.appearance, nav.memory, nav.plugins]],
      [
        nav.workspace,
        [
          defaultCopy.workspaceSetup.title,
          nav.general,
          defaultCopy.systemEvents.title,
          nav.people,
          nav.apps,
        ],
      ],
      [
        nav.modelsAndTools,
        [
          defaultCopy.modelProviders.title,
          defaultCopy.voiceSettings.title,
          defaultCopy.images.title,
        ],
      ],
      [nav.rulesAndLimits, [nav.limits, nav.policies, nav.controls]],
      [nav.records, [nav.usage, nav.health, nav.audit, defaultCopy.deletions.title]],
    ],
  );
});

test("the keyboard shortcuts list every key in the registry, by where it works", () => {
  let closed = 0;
  render(<ShortcutHelp onClose={() => closed++} />);
  const dialog = screen.getByRole("dialog", { name: keys.title });
  for (const scope of SHORTCUT_SCOPES)
    assert.ok(within(dialog).getByRole("region", { name: keys.scopes[scope] }), scope);
  for (const s of SHORTCUTS) {
    const row = dialog.querySelector(`[data-shortcut="${s.id}"]`);
    assert.ok(row, s.id);
    assert.match(row?.textContent ?? "", new RegExp(keys.labels[s.id].replace("+", "\\+")));
    assert.equal(row?.querySelector("kbd")?.textContent, keysOf(s));
  }
  fireEvent.click(within(dialog).getByRole("button", { name: keys.close }));
  assert.equal(closed, 1);
  cleanup();
});

test("? opens the list from the page, never from a field or over another dialog", () => {
  const field = document.createElement("input");
  const dialog = document.createElement("dialog");
  const inDialog = document.createElement("button");
  dialog.append(inDialog);
  document.body.append(field, dialog);
  const press = (target: EventTarget) => {
    const event = new KeyboardEvent("keydown", { key: "?", shiftKey: true, bubbles: true });
    Object.defineProperty(event, "target", { value: target });
    return globalShortcut(event);
  };
  assert.equal(press(document.body), "shortcuts");
  assert.equal(press(field), null);
  assert.equal(press(inDialog), null);
  // Search's keys work from a field, as they always have.
  const search = new KeyboardEvent("keydown", { key: "k", ctrlKey: true, bubbles: true });
  Object.defineProperty(search, "target", { value: field });
  assert.equal(globalShortcut(search), "search");
  field.remove();
  dialog.remove();
});

const admin: Me = {
  principal: { subject: "ada", tenant: "acme", kind: "user", name: "Ada", roles: ["admin"] },
  permissions: everything,
};

test("Settings is one list in labelled groups, You and the workspace's, so each reaches the other", () => {
  net = stubFetch({});
  const went: string[] = [];
  render(
    <SettingsNav
      me={admin}
      section="profile"
      onSection={(s) => went.push(s)}
      onNavigate={(r) => went.push(r.page)}
    />,
  );
  const list = screen.getByRole("navigation", { name: "Settings sections" });
  assert.deepEqual(
    within(list)
      .getAllByRole("heading", { level: 2 })
      .map((h) => h.textContent),
    [nav.you, nav.workspace, nav.modelsAndTools, nav.rulesAndLimits, nav.records],
  );
  const profile = within(list).getByRole("link", { name: nav.profile });
  assert.equal(profile.getAttribute("aria-current"), "page");
  assert.equal(profile.getAttribute("href"), "/settings/profile");
  // Each section is a link to its own address.
  assert.equal(
    within(list).getByRole("link", { name: nav.general }).getAttribute("href"),
    "/settings/workspace",
  );
  fireEvent.click(within(list).getByRole("link", { name: nav.limits }));
  fireEvent.click(within(list).getByRole("link", { name: nav.audit }));
  assert.deepEqual(went, ["limits", "audit"]);
});

test("a person who may see none of the workspace's sees You alone, with no Workspace heading", () => {
  net = stubFetch({});
  render(
    <SettingsNav
      me={{ ...admin, principal: { ...admin.principal, roles: ["member"] }, permissions: [] }}
      section="profile"
      onSection={() => {}}
      onNavigate={() => {}}
    />,
  );
  const list = screen.getByRole("navigation", { name: "Settings sections" });
  assert.deepEqual(
    within(list)
      .getAllByRole("heading", { level: 2 })
      .map((h) => h.textContent),
    [nav.you],
  );
  assert.equal(within(list).queryByText(nav.workspace), null);
  const picker = screen.getByRole("combobox", { name: nav.section });
  assert.deepEqual(
    [...picker.querySelectorAll("optgroup")].map((g) => g.getAttribute("label")),
    [nav.you],
  );
});

test("on a phone Settings' list is one labelled picker, grouped as the list is, above every section", () => {
  net = stubFetch({});
  const went: unknown[] = [];
  render(
    <SettingsFrame
      me={admin}
      active={nav.usage}
      onSection={(s) => went.push(s)}
      onNavigate={(route) => went.push(route)}
    >
      <p>Usage</p>
    </SettingsFrame>,
  );
  // The list hides on a phone and the picker shows there, as an agent's settings do.
  const list = screen.getByRole("navigation", { name: "Settings sections" });
  assert.ok(list.className.includes("max-md:hidden"));
  const picker = screen.getByRole("combobox", { name: nav.section }) as HTMLSelectElement;
  const box = screen.getByText(nav.section, { selector: "label" }).parentElement;
  assert.ok(box?.className.split(" ").includes("md:hidden"));
  assert.ok(box?.contains(picker));
  assert.deepEqual(
    [...picker.querySelectorAll("optgroup")].map((g) => g.getAttribute("label")),
    [nav.you, nav.workspace, nav.modelsAndTools, nav.rulesAndLimits, nav.records],
  );
  // A linked page on screen is the picker's value.
  assert.equal(picker.selectedOptions[0]?.textContent, nav.usage);
  fireEvent.change(picker, { target: { value: "limits" } });
  fireEvent.change(picker, { target: { value: "audit" } });
  assert.deepEqual(went, ["limits", { page: "audit" }]);
  // No way back to a list: the picker is on every section.
  assert.equal(screen.queryByRole("navigation", { name: "Breadcrumb" }), null);
});

test("every place has its own glyph, and no two look alike", () => {
  const glyphs = Object.values(PLACE_ICONS);
  assert.equal(new Set(glyphs).size, glyphs.length, "a glyph means one place");
  const names = glyphs.map((g) => (g as { displayName?: string }).displayName ?? "");
  // The project is the one folder; the lightning is Automations alone (DES-088).
  assert.equal(names.filter((n) => /Folder|Project/.test(n)).length, 1);
  assert.equal(names.filter((n) => n === "ZapIcon").length, 1);
  assert.equal(PLACE_ICONS.automations.displayName, "ZapIcon");
  assert.notEqual(PLACE_ICONS.automations, PLACE_ICONS.skills);
  assert.equal(PLACE_ICONS.files.displayName, "LibraryIcon");
  assert.notEqual(PLACE_ICONS.files, PLACE_ICONS.projects);
  // Every place a person goes to has one.
  for (const place of goToPlaces(allowed(everything), ["admin"]))
    assert.ok(place.id in PLACE_ICONS, place.id);
  // The settings list draws a different glyph on each of its rows.
  net = stubFetch({});
  render(<SettingsNav me={admin} section="profile" onSection={() => {}} onNavigate={() => {}} />);
  const drawn = [
    ...screen.getByRole("navigation", { name: "Settings sections" }).querySelectorAll("svg"),
  ].map((svg) => svg.innerHTML);
  assert.equal(new Set(drawn).size, drawn.length);
});

const me: Me = {
  principal: { subject: "ada", tenant: "acme", kind: "user", name: "Ada", roles: ["member"] },
  permissions: ["runs:read", "runs:write", "projects:read", "schedules:read", "alerts:read"],
};

test("New, Search and the places stay above the scroll area, and Search shows this device's keys", () => {
  net = stubFetch({
    "GET /api/v1/marks": () => ({ archived: [], read: {}, tips: [] }),
    "GET /api/v1/sessions?view=thread": () => ({ threads: [], next: null }),
  });
  render(
    <Sidebar
      open
      onToggle={() => {}}
      route={{ page: "new" }}
      go={() => {}}
      me={me}
      prefs={{ ...unreadPrefs, display_name: "Ada", pinned: [] }}
      can={(p) => me.permissions.includes(p)}
      threads={[]}
      pinned={[]}
      onPin={async () => {}}
      inboxCount={0}
      live
      onSearch={() => {}}
      onSignOut={() => {}}
    />,
  );
  const places = screen.getByRole("navigation", { name: "Sections" });
  const search = within(places).getByRole("button", { name: nav.search });
  assert.equal(search.querySelector("kbd")?.textContent, keysOf(shortcut("search")));
  assert.ok(!search.querySelector("kbd")?.className.includes("opacity-0"), "shown, not on hover");
  const scroll = document.querySelector("[data-sidebar-scroll]");
  assert.ok(scroll && !places.contains(scroll));
  // Each place by its one name.
  assert.deepEqual(
    within(places)
      .getAllByRole("link")
      .map((a) => a.textContent),
    [
      nav.newConversation,
      nav.sessions,
      nav.alerts,
      nav.approvals,
      nav.projects,
      nav.skills,
      nav.files,
      nav.automations,
    ],
  );
});

test("the account menu holds one Settings, which opens Settings", async () => {
  net = stubFetch({
    "GET /api/v1/marks": () => ({ archived: [], read: {}, tips: [] }),
    "GET /api/v1/sessions?view=thread": () => ({ threads: [], next: null }),
  });
  const went: unknown[] = [];
  render(
    <Sidebar
      open
      onToggle={() => {}}
      route={{ page: "new" }}
      go={(route) => went.push(route)}
      me={me}
      prefs={{ ...unreadPrefs, display_name: "Ada", pinned: [] }}
      can={(p) => me.permissions.includes(p)}
      threads={[]}
      pinned={[]}
      onPin={async () => {}}
      inboxCount={0}
      live
      onSearch={() => {}}
      onSignOut={() => {}}
    />,
  );
  fireEvent.click(screen.getByRole("button", { name: /^Ada\b/ }));
  const menu = await screen.findByRole("dialog");
  const items = within(menu)
    .getAllByRole("button")
    .map((b) => b.textContent);
  assert.equal(items.filter((t) => /settings/i.test(t ?? "")).length, 1, "one Settings");
  fireEvent.click(within(menu).getByRole("button", { name: nav.settings }));
  assert.deepEqual(went, [{ page: "settings", section: "profile" }]);
});

test("a phone's bar offers Search and New Session without the drawer", () => {
  let searched = 0;
  let started = 0;
  const { rerender } = render(
    <PhoneBarActions onSearch={() => searched++} onNew={() => started++} />,
  );
  fireEvent.click(screen.getByRole("button", { name: nav.search }));
  const start = screen.getByRole("link", { name: nav.newSession });
  assert.equal(start.getAttribute("href"), "/");
  fireEvent.click(start);
  assert.deepEqual([searched, started], [1, 1]);
  // Where the page is New, New is not offered again.
  rerender(<PhoneBarActions onSearch={() => searched++} />);
  assert.equal(screen.queryByRole("link", { name: nav.newSession }), null);
  cleanup();
});

function Folded() {
  const folded = useContext(PhoneFolded);
  return (
    <ul aria-label="Folded">
      {folded.map((f) => (
        <li key={f.id}>{f.label}</li>
      ))}
    </ul>
  );
}

test("a session's project is a link back to it, and on a phone its menu opens it", () => {
  render(
    <ConversationPage
      title="Draft the launch plan"
      project="Spring launch"
      projectName="launch"
      private={false}
      agents={[]}
      onPanel={() => {}}
      views={<Folded />}
    >
      <p>Thread</p>
    </ConversationPage>,
  );
  const link = screen.getByRole("link", { name: "Spring launch" });
  const heading = screen.getByRole("heading", { name: "Draft the launch plan" });
  assert.equal(heading.parentElement?.textContent, "Spring launch/Draft the launch plan");
  assert.ok(heading.parentElement?.contains(link));
  assert.equal(link.getAttribute("href"), "/projects/launch");
  const folded = within(screen.getByRole("list", { name: "Folded" }));
  assert.ok(folded.getByText(defaultCopy.conversation.openProject));
  cleanup();
  // Without its name, as an older chat passes it, the project stays words.
  render(
    <ConversationPage
      title="Older chat"
      project="Spring launch"
      private={false}
      agents={[]}
      onPanel={() => {}}
      views={<Folded />}
    >
      <p>Thread</p>
    </ConversationPage>,
  );
  assert.equal(screen.queryByRole("link", { name: "Spring launch" }), null);
  assert.equal(screen.queryByText(defaultCopy.conversation.openProject), null);
  cleanup();
});

test("a table hides columns by its own width, never the window's, and its name keeps a share", () => {
  type Row = { id: string };
  const columns: Column<Row>[] = [
    { name: "Name", cell: (r) => r.id },
    { name: "Small", hide: "sm", cell: () => "s" },
    { name: "Medium", hide: "md", cell: () => "m" },
    { name: "Large", hide: "lg", cell: () => "l" },
    { name: "Always", cell: () => "a" },
  ];
  const { container } = render(
    <DataTable
      label="Things"
      rows={[{ id: "one" }]}
      rowKey={(r) => r.id}
      columns={columns}
      link={() => ({ href: "/one" })}
    />,
  );
  assert.match(container.firstElementChild?.className ?? "", /@container/);
  const cells = [...container.querySelectorAll("tbody td")].map((td) => td.className);
  assert.match(cells[1] ?? "", /hidden @min-\[36rem\]:table-cell/);
  assert.match(cells[2] ?? "", /hidden @min-\[44rem\]:table-cell/);
  assert.match(cells[3] ?? "", /hidden @min-\[52rem\]:table-cell/);
  assert.ok(!cells.some((c) => /(^|\s)(sm|md|lg):table-cell/.test(c)), "no window breakpoints");
  // The share is the name cell's own minimum, which the table keeps; the link
  // fills that cell and so never runs under the next column.
  assert.match(cells[0] ?? "", /min-w-\[min\(10rem,22cqw\)\]/);
  const name = screen.getByRole("link", { name: "one" });
  assert.doesNotMatch(name.className, /min-w-/);
  cleanup();
  // A control can hide by the table's width too, and the row then ends on its last column.
  const { container: withControl } = render(
    <DataTable
      label="Things"
      rows={[{ id: "one" }]}
      rowKey={(r) => r.id}
      columns={[columns[0] as Column<Row>, columns[4] as Column<Row>]}
      link={() => ({ href: "/one" })}
      control={() => "⋯"}
      controlHide="sm"
    />,
  );
  const row = [...withControl.querySelectorAll("tbody td")].map((td) => td.className);
  assert.match(row[2] ?? "", /hidden @min-\[36rem\]:table-cell/);
  assert.match(row[1] ?? "", /@max-\[36rem\]:rounded-r-aui-lg/);
  cleanup();
});
