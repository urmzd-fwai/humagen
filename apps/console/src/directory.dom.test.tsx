import assert from "node:assert/strict";
import { afterEach, test } from "node:test";
import { defaultCopy } from "@humagen/components";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import type { Me, Person, Preferences } from "./api.ts";
import { DirectoryPage } from "./Directory.tsx";
import { stubFetch, underTitle } from "./dom.ts";

// The loader imports every DOM file into one process, where a top-level hook
// runs after other files' tests too, so it acts only on what this file set up.
let net: ReturnType<typeof stubFetch> | undefined;
afterEach(() => {
  if (!net) return;
  cleanup();
  net.restore();
  net = undefined;
});

const words = defaultCopy.directory;

const dana: Person = {
  subject: "okta|dana",
  name: "Dana Scully",
  handle: "dana-scully",
  roles: ["operator"],
  picture: "/api/v1/people/dana-scully/photo?v=2",
  projects: [
    { name: "field", title: "Field engineering", role: "member" },
    { name: "ops", role: "owner" },
    { name: "launch", title: "Launch", role: "member" },
    { name: "pricing", title: "Pricing", role: "member" },
  ],
  projects_more: 2,
};
const fox: Person = { subject: "okta|fox", handle: "fox", roles: [], picture: null };
const rowan: Person = {
  subject: "dev",
  name: "Developer",
  handle: "developer",
  roles: ["admin"],
  picture: null,
};

const me: Me = {
  principal: { subject: "dev", tenant: "acme", kind: "user", name: "Developer", roles: ["admin"] },
  permissions: ["people:read"],
  handle: "developer",
};
const prefs: Preferences = {
  display_name: "",
  theme: "dark",
  accent: "red",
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
    remember: false,
    use_personal_memory_in_projects: false,
  },
} as unknown as Preferences;

function openPeople(
  opts: {
    can?: string[];
    me?: Me;
    prefs?: Preferences | null;
    onPrefs?: (p: Preferences) => void;
  } = {},
) {
  net = stubFetch({
    "GET /api/v1/people": () => ({ people: [rowan, dana, fox], next: null }),
    "PATCH /api/v1/preferences": (body) => ({ ...prefs, ...(body as object) }),
  });
  const can = opts.can ?? ["people:read"];
  render(
    <DirectoryPage
      can={(p) => can.includes(p)}
      me={opts.me}
      prefs={opts.prefs}
      onPrefs={opts.onPrefs}
    />,
  );
}

const row = (handle: string) => {
  const el = document.querySelector(`[data-person="${handle}"]`);
  assert.ok(el, `${handle} has a row`);
  return el as HTMLElement;
};

test("People: each by picture or initial, name and handle, with the role at the right and no pipe", async () => {
  openPeople({ me, prefs });
  assert.ok(screen.getByRole("heading", { name: "People" }));
  // The title heads the page alone: no line of explanation under it.
  assert.deepEqual(underTitle(), []);
  await screen.findByText("Dana Scully");
  const pictures = document.querySelectorAll("img");
  assert.equal(pictures.length, 1);
  assert.equal(pictures[0]?.getAttribute("src"), "/api/v1/people/dana-scully/photo?v=2");
  // Fox has no picture: his initial, never an empty circle.
  assert.equal(row("fox").querySelector("[aria-hidden]")?.textContent, "F");
  assert.ok(within(row("fox")).getByText("No role"));
  assert.ok(within(row("dana-scully")).getByText("Operator"));
  assert.ok(within(row("dana-scully")).getByText("@dana-scully"));
  assert.ok(!document.body.textContent?.includes(" | "), "no pipe between handle and role");
});

test("People: a role is the server configuration's, so no row offers a control for it", async () => {
  openPeople({ me, prefs });
  await screen.findByText("Dana Scully");
  assert.ok(screen.getByText(words.rolesSet));
  assert.equal(screen.queryByRole("combobox"), null);
  for (const handle of ["dana-scully", "fox"])
    assert.equal(
      within(row(handle)).queryAllByRole("button").length,
      0,
      `${handle} has no control`,
    );
});

test("People: a person's projects are references to them, three and a count of the rest", async () => {
  openPeople({ me, prefs });
  await screen.findByText("Dana Scully");
  const links = within(row("dana-scully")).getAllByRole("link");
  assert.deepEqual(
    links.map((a) => [a.textContent, a.getAttribute("href")]),
    [
      ["Field engineering", "/projects/field"],
      ["ops", "/projects/ops"],
      ["Launch", "/projects/launch"],
    ],
  );
  assert.ok(within(row("dana-scully")).getByText(words.moreProjects(3)));
  assert.equal(within(row("fox")).queryAllByRole("link").length, 0);
});

test("People: the reader's own row says You, and only there they change their own name in place", async () => {
  const saved: Preferences[] = [];
  openPeople({ me, prefs, onPrefs: (p) => saved.push(p) });
  await screen.findByText("Dana Scully");
  assert.ok(within(row("developer")).getByText(words.you));
  assert.equal(within(row("dana-scully")).queryByText(words.you), null);
  assert.equal(screen.getAllByRole("button", { name: words.editName }).length, 1);
  fireEvent.click(within(row("developer")).getByRole("button", { name: words.editName }));
  const field = within(row("developer")).getByLabelText(words.yourName) as HTMLInputElement;
  assert.equal(field.value, "Developer");
  fireEvent.change(field, { target: { value: "  Rowan Vale " } });
  fireEvent.click(within(row("developer")).getByRole("button", { name: words.saveName }));
  await waitFor(() => assert.ok(within(row("developer")).getByText("Rowan Vale")));
  assert.deepEqual(net?.seen.find((r) => r.method === "PATCH")?.body, {
    display_name: "Rowan Vale",
    theme: "dark",
    accent: "red",
  });
  assert.equal(saved[0]?.display_name, "Rowan Vale");
  assert.equal(within(row("developer")).queryByLabelText(words.yourName), null);
});

test("People: Escape puts the name back as it was, and nothing is saved", async () => {
  openPeople({ me, prefs });
  await screen.findByText("Dana Scully");
  fireEvent.click(within(row("developer")).getByRole("button", { name: words.editName }));
  const field = within(row("developer")).getByLabelText(words.yourName);
  fireEvent.change(field, { target: { value: "Someone else" } });
  fireEvent.keyDown(field, { key: "Escape" });
  assert.ok(within(row("developer")).getByText("Developer"));
  assert.ok(!net?.seen.some((r) => r.method === "PATCH"));
});

test("People: until the reader's preferences are read, their name cannot be changed", async () => {
  openPeople({ me, prefs: null });
  await screen.findByText("Dana Scully");
  assert.ok(within(row("developer")).getByText(words.you));
  assert.equal(screen.queryByRole("button", { name: words.editName }), null);
});

test("People is only people: no Agents or Projects tabs repeating their own pages", async () => {
  openPeople();
  await screen.findByText("Dana Scully");
  assert.equal(screen.queryByRole("tab"), null);
  assert.equal(screen.queryByText("@lead"), null);
  // Without the reader, no row is theirs.
  assert.equal(screen.queryByText(words.you), null);
});

test("someone who may not read people is told so, and nothing is fetched", () => {
  net = stubFetch({});
  render(<DirectoryPage can={() => false} />);
  assert.equal(net.seen.length, 0);
  assert.ok(screen.getByRole("heading", { name: "People" }));
});
