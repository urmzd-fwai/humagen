import assert from "node:assert/strict";
import { afterEach, test } from "node:test";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import type { ProjectDetail, ProjectTemplate, Revision } from "./api.ts";
import { stubFetch } from "./dom.ts";
import { ProjectChoices } from "./ProjectPicker.tsx";
import { ProjectPage, ProjectsPage } from "./Projects.tsx";
import { ProjectPeople } from "./ProjectTabs.tsx";
import { globex, globexDetail, projectView, tree, view, workspace } from "./projects.fixtures.ts";

// The project gaps of the December 2026 register, in the console: Start From
// and Private in both New Project places, People by name, owners on the
// access line, Post Update and History, ways on from an empty Context or
// External references, how a project stands, and its Files.

let net: ReturnType<typeof stubFetch> | undefined;
afterEach(() => {
  cleanup();
  net?.restore();
  net = undefined;
});

const at = "2026-10-01T09:00:00Z";
const templates: ProjectTemplate[] = [
  {
    name: "delivery",
    title: "Delivery Project",
    description: "Plan work, record decisions and track delivery.",
    kind: "team",
    initiative: false,
  },
  {
    name: "account",
    title: "Customer Account",
    description: "Keep customer context, plans and renewal work together.",
    kind: "account",
    initiative: false,
  },
];
const lead: Revision = {
  rev: 1,
  spec: {
    name: "lead",
    description: "",
    provider: "offline",
    model: "offline",
    system_prompt: ".",
  },
  created_at: at,
  created_by: "ada",
  hash: "lead",
};
const everything = [
  "projects:read",
  "projects:write",
  "runs:read",
  "runs:write",
  "knowledge:read",
  "knowledge:write",
  "schedules:read",
  "schedules:write",
  "clients:read",
  "clients:write",
];
type Routes = Record<string, (body: unknown, query: URLSearchParams) => unknown>;

/** A project's page as App draws it, its requests answered in memory. */
function page(detail: ProjectDetail, opts: { can?: string[]; routes?: Routes } = {}) {
  const address = detail.project.name === "" ? "~" : encodeURIComponent(detail.project.name);
  net = stubFetch({
    [`GET /api/v1/projects/${address}`]: () => detail,
    "GET /api/v1/sessions": () => ({ sessions: [], next: "" }),
    [`GET /api/v1/projects/${address}/corpora`]: () => ({
      version: detail.project.version,
      corpora: [],
      given: [],
    }),
    "GET /api/v1/corpora": () => ({ corpora: [{ name: "pricing" }] }),
    [`GET /api/v1/projects/${address}/memory`]: () => ({ notes: [] }),
    "GET /api/v1/schedules": () => ({ schedules: [] }),
    [`GET /api/v1/projects/${address}/channels`]: () => ({ channels: [] }),
    "GET /api/v1/clients": () => ({ clients: [], caps: { max: 10, max_per_surface: 5 } }),
    "GET /api/v1/memory/files": () => ({ entries: [], proposals: [], version: 0, can_write: true }),
    ...opts.routes,
  });
  const can = opts.can ?? everything;
  const noop = () => {};
  render(
    <ProjectPage
      composer={() => <form aria-label="Home composer" />}
      name={detail.project.name}
      workspaceName="Acme"
      projects={tree}
      agents={[lead]}
      can={(p) => can.includes(p)}
      onOpen={noop}
      onOpenAll={noop}
      onOpenThread={noop}
      onChanged={noop}
      onSchedulesChanged={noop}
      onDeleted={noop}
    />,
  );
}

/** A row of the project's setup, by its name. */
const row = async (title: string) =>
  (await screen.findByRole("listitem", { name: title })) as HTMLElement;

/** The Projects page with New Project, as App draws it. */
function list(root = workspace) {
  const made: string[] = [];
  render(
    <ProjectsPage
      projects={tree}
      root={root}
      canCreate
      canGovern={false}
      me="ada"
      onFilter={() => {}}
      onOpen={() => {}}
      onCreated={(p) => made.push(p.name)}
    />,
  );
  fireEvent.click(screen.getByRole("button", { name: "New Project" }));
  return { made, form: screen.getByRole("form", { name: "New project" }) };
}

/** The labels of a choice's radios, in order, and which is chosen. */
const radios = (group: HTMLElement) =>
  within(group)
    .getAllByRole("radio")
    .map((r) => [
      r.closest("label")?.querySelector("span span")?.textContent,
      (r as HTMLInputElement).checked,
    ]);

test("New Project starts from Blank or a template the server offers, and a template carries its own kind", async () => {
  const posts: unknown[] = [];
  let release = () => {};
  const read = new Promise<void>((done) => {
    release = done;
  });
  net = stubFetch({
    "GET /api/v1/project-templates": () => read.then(() => ({ templates })),
    "POST /api/v1/projects": (body) => (posts.push(body), view("Globex", { kind: "account" })),
  });
  const root = {
    ...workspace,
    kinds: [{ name: "partner", title: "Partners", like: "account" as const }],
  };
  const { form, made } = list(root);
  // While the templates are read, Blank stands first and rows hold their place.
  const start = within(form).getByRole("group", { name: "Start from" });
  assert.deepEqual(radios(start), [["Blank Project", true]]);
  assert.ok(within(start).getByTestId("skeleton"));
  release();
  await within(start).findByRole("radio", { name: /^Delivery Project/ });
  assert.deepEqual(radios(start), [
    ["Blank Project", true],
    ["Delivery Project", false],
    ["Customer Account", false],
  ]);
  assert.ok(within(start).getByText("Plan work, record decisions and track delivery."));
  assert.ok(!within(start).queryByTestId("skeleton"));
  // The workspace's kinds are asked for a blank project, never for a template.
  assert.ok(within(form).getByRole("combobox", { name: "Kind" }));
  fireEvent.click(within(start).getByRole("radio", { name: /^Customer Account/ }));
  assert.ok(!within(form).queryByRole("combobox", { name: "Kind" }));
  fireEvent.change(within(form).getByRole("textbox", { name: "Name" }), {
    target: { value: "Globex" },
  });
  fireEvent.click(within(form).getByRole("button", { name: "Create Project" }));
  await waitFor(() => assert.equal(posts.length, 1));
  assert.deepEqual(posts[0], { name: "Globex", template: "account", visibility: "private" });
  await waitFor(() => assert.deepEqual(made, ["Globex"]));
});

test("the composer's New Project is the same form, Private first, and Enter makes the project without sending the message", async () => {
  const posts: unknown[] = [];
  net = stubFetch({
    "GET /api/v1/project-templates": () => ({ templates }),
    "POST /api/v1/projects": (body) => (posts.push(body), view("Launch")),
  });
  const chosen: string[] = [];
  const created: string[] = [];
  let closed = 0;
  render(
    // The picker sits inside the message's own form, as in the composer.
    <form aria-label="Message">
      <ProjectChoices
        projects={tree}
        value={null}
        onChange={(name) => chosen.push(name)}
        onCreated={(p) => created.push(p.name)}
        close={() => closed++}
      />
    </form>,
  );
  fireEvent.change(screen.getByRole("searchbox", { name: "Search projects" }), {
    target: { value: "Launch" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Create Project" }));
  const message = screen.getByRole("form", { name: "Message" });
  assert.equal(message.querySelectorAll("form").length, 0, "no form inside the message's form");
  assert.ok(screen.getByRole("heading", { name: "New project" }));
  const access = screen.getByRole("group", { name: "Access" });
  assert.deepEqual(radios(access), [
    ["Private", true],
    ["Workspace", false],
  ]);
  await screen.findByRole("radio", { name: /^Delivery Project/ });
  const name = screen.getByRole("textbox", { name: "Name" }) as HTMLInputElement;
  assert.equal(name.value, "Launch", "what was searched for is its name");
  assert.ok(document.activeElement === name, "the name has focus");
  // Enter makes the project, and its default is stopped, so the message is not sent.
  assert.equal(fireEvent.keyDown(name, { key: "Enter" }), false);
  await waitFor(() => assert.equal(posts.length, 1));
  assert.deepEqual(posts[0], { name: "Launch", visibility: "private" });
  await waitFor(() => assert.deepEqual(created, ["Launch"]));
  assert.deepEqual(chosen, ["Launch"]);
  assert.equal(closed, 1);
});

test("the composer's New Project goes back to the list with Back or Escape", async () => {
  net = stubFetch({});
  render(
    <ProjectChoices
      projects={tree}
      value={null}
      onChange={() => {}}
      onCreated={() => {}}
      close={() => {}}
    />,
  );
  fireEvent.click(screen.getByRole("button", { name: "Create Project" }));
  fireEvent.click(screen.getByRole("button", { name: "Back" }));
  assert.ok(screen.getByRole("searchbox", { name: "Search projects" }));
  fireEvent.click(screen.getByRole("button", { name: "Create Project" }));
  fireEvent.keyDown(screen.getByRole("textbox", { name: "Name" }), { key: "Escape" });
  assert.ok(screen.getByRole("searchbox", { name: "Search projects" }));
  assert.ok(!net.seen.some((r) => r.method === "POST"), "nothing was made");
});

test("People adds a member by name, email address or a person found in the directory, and the server keeps each by subject", async () => {
  net = stubFetch({
    "GET /api/v1/projects/Field/members": () => ({
      version: 3,
      members: [{ who: "maya.chen", role: "owner", name: "Maya Chen" }],
      inherited: [],
      owners: [{ who: "maya.chen", name: "Maya Chen", from: "Field" }],
    }),
    "GET /api/v1/people": (_, q) =>
      q.get("q") === "Ana"
        ? { people: [{ subject: "oidc|00u1", name: "Ana Lima", handle: "ana", picture: null }] }
        : { people: [] },
    "PUT /api/v1/projects/Field/members": (body) => ({
      ...(body as object),
      inherited: [],
      owners: [],
    }),
  });
  const owner = projectView({
    name: "Field",
    access: { role: "owner", from: "Field", via: "maya.chen" },
    actions: ["edit"],
  });
  render(<ProjectPeople project={owner} onChanged={() => {}} />);
  await screen.findByText("Maya Chen");
  const who = screen.getByRole("textbox", { name: /^Who/ });
  assert.match(
    who.closest("label")?.textContent ?? "",
    /A name, email address or @handle, or role:<name>/,
  );
  fireEvent.change(who, { target: { value: "Ana" } });
  const found = await screen.findByRole("list", { name: "People who match" });
  fireEvent.click(within(found).getByRole("button", { name: "Add Ana Lima (@ana)" }));
  assert.equal((who as HTMLInputElement).value, "");
  assert.ok(screen.getByText("Ana Lima"), "the person is shown by name until saved");
  assert.ok(!screen.queryByText("oidc|00u1"), "never by subject");
  // A role is typed as it is, and is not looked up.
  fireEvent.change(who, { target: { value: "role:field-eng" } });
  fireEvent.click(screen.getByRole("button", { name: "Add Person" }));
  fireEvent.change(who, { target: { value: "bo@example.com" } });
  fireEvent.click(screen.getByRole("button", { name: "Add Person" }));
  fireEvent.click(screen.getByRole("button", { name: "Save Members" }));
  await waitFor(() => assert.ok(net?.seen.some((s) => s.method === "PUT")));
  assert.deepEqual(net?.seen.find((s) => s.method === "PUT")?.body, {
    version: 3,
    members: [
      { who: "maya.chen", role: "owner" },
      { who: "@ana", role: "member" },
      { who: "role:field-eng", role: "member" },
      { who: "bo@example.com", role: "member" },
    ],
  });
  assert.ok(
    !net?.seen.some((s) => s.path.startsWith("/api/v1/people") && s.path.includes("role")),
    "a role is never searched for",
  );
});

test("the access line says who owns the project, by name and never by subject", async () => {
  page(globexDetail, {
    routes: {
      "GET /api/v1/projects/Globex/members": () => ({
        version: 4,
        members: [
          { who: "*", role: "viewer" },
          { who: "maya.chen", role: "owner", name: "Maya Chen" },
        ],
        inherited: [{ who: "role:field-leads", from: "" }],
        owners: [
          { who: "maya.chen", name: "Maya Chen", from: "Globex" },
          { who: "role:field-leads", from: "" },
        ],
      }),
    },
  });
  const access = (await screen.findByRole("heading", { level: 3, name: "Access" }))
    .parentElement as HTMLElement;
  assert.ok(
    await within(access).findByText("Owned by Maya Chen and everyone who holds field-leads"),
  );
  assert.ok(within(access).getByText("Workspace"), "who can see it stays first");
  assert.doesNotMatch(access.textContent ?? "", /·/, "fields apart by a gap, never a dot");
  assert.ok(!within(access).queryByText(/maya\.chen/));
});

test("Post Update and History open from the project's ⋯, each in a sheet", async () => {
  const posts: unknown[] = [];
  page(globexDetail, {
    routes: {
      "POST /api/v1/projects/Globex/announcements": (body) => (posts.push(body), { id: "m-1" }),
      "GET /api/v1/projects/Globex/history": () => ({
        changes: [
          {
            seq: "2",
            at,
            by: "maya.chen",
            by_name: "Maya Chen",
            project: "Globex",
            what: "members",
          },
        ],
        next: null,
      }),
    },
  });
  fireEvent.click(await screen.findByRole("button", { name: "More" }));
  fireEvent.click(screen.getByRole("menuitem", { name: "Post Update" }));
  const sheet = await screen.findByRole("dialog", { name: "Post update" });
  fireEvent.change(within(sheet).getByLabelText("Subject"), {
    target: { value: "Renewal signed" },
  });
  fireEvent.change(within(sheet).getByLabelText("What to say"), {
    target: { value: "Globex renewed for two years." },
  });
  fireEvent.click(within(sheet).getByRole("button", { name: "Post Update" }));
  await waitFor(() => assert.equal(posts.length, 1));
  assert.deepEqual(posts[0], {
    subject: "Renewal signed",
    text: "Globex renewed for two years.",
    severity: "info",
  });
  await waitFor(() => assert.ok(!screen.queryByRole("dialog")));
  assert.ok(await screen.findByText("Update posted"));
  fireEvent.click(screen.getByRole("button", { name: "More" }));
  fireEvent.click(screen.getByRole("menuitem", { name: "History" }));
  const history = await screen.findByRole("dialog", { name: "History" });
  assert.ok(await within(history).findByText("Members changed"));
  assert.match(history.textContent ?? "", /Maya Chen, /);
  assert.ok(!within(history).queryByText(/maya\.chen/));
});

test("Post Update is offered only to someone the project lets announce", async () => {
  page({ ...globexDetail, project: { ...globex, actions: ["edit", "propose"] } });
  fireEvent.click(await screen.findByRole("button", { name: "More" }));
  const items = screen.getAllByRole("menuitem").map((m) => m.textContent);
  assert.ok(items.includes("History"));
  assert.ok(!items.includes("Post Update"));
});

test("an empty Context sheet offers Add Source, which opens Knowledge, to someone who may add knowledge", async () => {
  page(globexDetail, { routes: { "GET /api/v1/corpora": () => ({ corpora: [] }) } });
  fireEvent.click(await within(await row("Context")).findByRole("button", { name: "Add Context" }));
  const sheet = await screen.findByRole("dialog", { name: "Context" });
  assert.ok(within(sheet).getByText("No corpora to attach"));
  const add = within(sheet).getByRole("link", { name: "Add Source" });
  assert.equal(add.getAttribute("href"), "/files?kind=knowledge");
  cleanup();
  net?.restore();
  page(globexDetail, {
    can: everything.filter((p) => p !== "knowledge:write"),
    routes: { "GET /api/v1/corpora": () => ({ corpora: [] }) },
  });
  fireEvent.click(await within(await row("Context")).findByRole("button", { name: "Add Context" }));
  const read = await screen.findByRole("dialog", { name: "Context" });
  assert.ok(within(read).getByText("No corpora to attach"));
  assert.ok(!within(read).queryByRole("link"), "nothing to add without the right to");
});

test("External references with no Slack app offers Connect Slack, which opens Slack in Apps", async () => {
  page(globexDetail);
  fireEvent.click(await screen.findByRole("button", { name: "Add External Reference" }));
  const sheet = await screen.findByRole("dialog", { name: "External references" });
  assert.ok(await within(sheet).findByText("No Slack app is connected"));
  const connect = within(sheet).getByRole("link", { name: "Connect Slack" });
  assert.equal(connect.getAttribute("href"), "/settings/apps/slack");
});

test("a project says how it stands in one line under its title, and a new one says nothing", async () => {
  page({
    ...globexDetail,
    project: { ...globex, active: 2, unread: 1, conversations: 14, children: 2 },
  });
  await screen.findByRole("heading", { level: 1, name: "Globex" });
  const line = document.querySelector("p[data-standing]") as HTMLElement | null;
  // Each fact is a field of its own, apart by a gap, never by a dot (DES-002).
  const facts = [...(line?.children ?? [])]
    .filter((field) => !field.classList.contains("sr-only"))
    // Between fields, assistive technology alone hears a comma.
    .map((field) => field.textContent?.replace(/^, /, ""));
  assert.deepEqual(facts, ["2 running", "1 unread", "14 sessions", "2 sub-projects"]);
  assert.doesNotMatch(line?.textContent ?? "", /·/);
  assert.match(line?.textContent ?? "", /^How it stands: 2 running, 1 unread, 14 sessions/);
  assert.match(line?.className ?? "", /text-aui-muted/);
  cleanup();
  net?.restore();
  page({
    ...globexDetail,
    project: { ...globex, active: 0, unread: 0, conversations: 0, children: 0 },
  });
  await screen.findByRole("heading", { level: 1, name: "Globex" });
  assert.equal(document.querySelector("p[data-standing]"), null);
});

test("Files: the row counts the project's files, and its sheet lists them with Open Files", async () => {
  page(globexDetail, {
    routes: {
      "GET /api/v1/memory/files": (_, q) => {
        assert.equal(q.get("scope"), "project-files");
        assert.equal(q.get("project"), "Globex");
        return {
          entries: [
            { path: "/renewal-plan.md", hash: "b", size: 10 },
            { path: "/contract.pdf", hash: "a", size: 20 },
          ],
          proposals: [],
          version: 2,
          can_write: true,
        };
      },
    },
  });
  const files = await row("Files");
  await within(files).findByText("2 files");
  fireEvent.click(within(files).getByRole("button", { name: "View Files" }));
  const sheet = await screen.findByRole("dialog", { name: "Files" });
  assert.deepEqual(
    within(sheet)
      .getAllByRole("listitem")
      .map((li) => li.textContent),
    ["contract.pdf", "renewal-plan.md"],
  );
  const open = within(sheet).getByRole("link", { name: "Open Files" });
  assert.equal(open.getAttribute("href"), "/files?where=project&project=Globex");
});

test("the workspace and a reader who may not read runs are shown no Files row, and nothing is read for one", async () => {
  page({ project: workspace, ancestors: [], children: [], limits: [] });
  await screen.findByRole("heading", { level: 1, name: "Acme" });
  await waitFor(() => assert.ok(net?.seen.some((r) => r.path.startsWith("/api/v1/schedules"))));
  assert.ok(!document.querySelector('[data-setup="files"]'));
  assert.ok(!net?.seen.some((r) => r.path.startsWith("/api/v1/memory/files")));
  cleanup();
  net?.restore();
  page(globexDetail, { can: everything.filter((p) => p !== "runs:read") });
  await screen.findByRole("heading", { level: 1, name: "Globex" });
  await waitFor(() => assert.ok(net?.seen.some((r) => r.path.startsWith("/api/v1/schedules"))));
  assert.ok(!document.querySelector('[data-setup="files"]'));
  assert.ok(!net?.seen.some((r) => r.path.startsWith("/api/v1/memory/files")));
});
