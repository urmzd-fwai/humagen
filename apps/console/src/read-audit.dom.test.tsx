import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { afterEach, test } from "node:test";
import { defaultCopy } from "@humagen/components";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { Audit } from "./Audit.tsx";
import { stubFetch } from "./dom.ts";
import { ReadAudit } from "./ReadAudit.tsx";

let net: ReturnType<typeof stubFetch> | undefined;
afterEach(() => {
  if (!net) return;
  cleanup();
  net.restore();
  net = undefined;
});
test("recorded reads show the reader, place and route", async () => {
  net = stubFetch({
    "GET /api/v1/read-audit": () => ({
      records: [
        {
          subject: "ana",
          project: "Account",
          thread: "private-1",
          route: "GET /api/v1/sessions/{id}?view=thread",
          at: "2026-10-22T10:00:00Z",
        },
      ],
    }),
  });
  render(<ReadAudit />);
  await screen.findByText("ana");
  assert.ok(screen.getByText("Account / private-1"));
  assert.ok(screen.getByText("GET /api/v1/sessions/{id}?view=thread"));
});
test("the audit names an empty window", async () => {
  net = stubFetch({ "GET /api/v1/read-audit": () => ({ records: [] }) });
  render(<ReadAudit />);
  await screen.findByText(defaultCopy.readAudit.empty);
});

test("Audit loads break-glass records only when authorized", async () => {
  net = stubFetch({
    "GET /api/v1/audit": () => ({ records: [] }),
    "GET /api/v1/read-audit": () => ({ records: [] }),
  });
  render(<Audit />);
  await screen.findByText(defaultCopy.audit.empty);
  assert.ok(!net.seen.some((request) => request.path === "/api/v1/read-audit"));
  assert.equal(screen.queryByRole("heading", { name: defaultCopy.readAudit.title }), null);

  cleanup();
  render(<Audit reads />);
  await screen.findByText(defaultCopy.readAudit.empty);
  // An empty section is headed by its name alone: a count is hidden at zero.
  assert.ok(screen.getByRole("heading", { name: defaultCopy.audit.changes }));
  assert.ok(screen.getByRole("heading", { name: defaultCopy.readAudit.title }));
  assert.equal(screen.queryByText("0"), null);
  assert.equal(screen.queryByText(defaultCopy.audit.limited), null);
});

test("a page with more after it is not counted and offers Load More", async () => {
  const at = Date.parse("2026-10-22T10:00:00Z");
  net = stubFetch({
    "GET /api/v1/audit": () => ({
      records: Array.from({ length: 100 }, (_, n) => ({
        id: `audit-${n}`,
        actor: "ana",
        at: new Date(at - n * 60_000).toISOString(),
        action: "memory.edit",
        resource: "memory",
        resource_id: `note-${n}`,
        scope: "personal",
        outcome: "succeeded",
      })),
      next: "page-2",
    }),
    "GET /api/v1/read-audit": () => ({
      records: Array.from({ length: 100 }, (_, n) => ({
        subject: "governor",
        project: "Secret",
        route: "GET /api/v1/projects/{name}",
        at: new Date(at - n * 60_000).toISOString(),
      })),
    }),
  });
  render(<Audit reads />);
  const changes = await screen.findByRole("region", { name: defaultCopy.audit.changes });
  await within(changes).findByRole("button", { name: "Load More" });
  // The reads are not paged: their section still says it is capped. The changes say nothing.
  await waitFor(() => assert.equal(screen.getAllByText(defaultCopy.audit.limited).length, 1));
  assert.equal(within(changes).queryByText(defaultCopy.audit.limited), null);
  assert.ok(screen.getByRole("heading", { name: defaultCopy.readAudit.title }));
  assert.equal(screen.queryByText("100"), null);
});

const governorRead = {
  subject: "governor",
  project: "Secret",
  route: "GET /api/v1/projects/{name}",
  at: "2026-10-22T10:00:00Z",
};
const changesWithTheRead = [
  {
    id: "read-1",
    actor: "governor",
    at: "2026-10-22T10:00:00Z",
    action: "project.break_glass_read",
    resource: "project",
    resource_id: "Secret",
    scope: "project",
    project: "Secret",
    route: "GET /api/v1/projects/{name}",
    rule: "projects:govern",
    outcome: "succeeded",
  },
  {
    id: "audit-1",
    actor: "ana",
    at: "2026-10-22T09:00:00Z",
    action: "project.created",
    resource: "project",
    resource_id: "Secret",
    scope: "project",
    project: "Secret",
    outcome: "succeeded",
  },
];

test("a break-glass read is listed once when both sections show", async () => {
  net = stubFetch({
    "GET /api/v1/audit": () => ({ records: changesWithTheRead }),
    "GET /api/v1/read-audit": () => ({ records: [governorRead] }),
  });
  render(<Audit reads />);
  await screen.findByText("Project created");
  await waitFor(() => assert.equal(screen.queryByText("Project break glass read"), null));
  // The reader is named by the reads section alone, and the changes hold the one change.
  assert.equal(screen.getAllByText("governor").length, 1);
  assert.equal(screen.getAllByText("GET /api/v1/projects/{name}").length, 1);
  // Each heading carries its own count, read after a pause: "Workspace changes, 1".
  assert.ok(screen.getByRole("heading", { name: `${defaultCopy.readAudit.title} , 1` }));
  assert.ok(screen.getByRole("heading", { name: `${defaultCopy.audit.changes} , 1` }));
  const changes = screen.getByRole("region", { name: `${defaultCopy.audit.changes} , 1` });
  assert.equal(within(changes).getAllByRole("listitem").length, 1);
});

test("a break-glass read the reads section does not list stays among the changes", async () => {
  net = stubFetch({
    "GET /api/v1/audit": () => ({ records: changesWithTheRead }),
    "GET /api/v1/read-audit": () => ({ records: [] }),
  });
  render(<Audit reads />);
  await screen.findByText(defaultCopy.readAudit.empty);
  await screen.findByText("Project break glass read");
  assert.ok(screen.getByText("Project created"));

  // Without the reads section nothing is taken out.
  cleanup();
  render(<Audit />);
  await screen.findByText("Project break glass read");
});

const readsAsChanges = (reads: (typeof governorRead)[]) =>
  reads.map((read, n) => ({
    id: `read-${n}`,
    actor: read.subject,
    at: read.at,
    action: "project.break_glass_read",
    resource: "project",
    resource_id: read.project,
    scope: "project",
    project: read.project,
    route: read.route,
    rule: "projects:govern",
    outcome: "succeeded",
  }));

test("when every record read so far is a read listed above, the page says so and reads on", async () => {
  const at = Date.parse("2026-10-22T10:00:00Z");
  const reads = Array.from({ length: 100 }, (_, n) => ({
    ...governorRead,
    at: new Date(at - n * 60_000).toISOString(),
  }));
  let next: string | null = "page-2";
  net = stubFetch({
    "GET /api/v1/audit": () => ({ records: readsAsChanges(reads), next }),
    "GET /api/v1/read-audit": () => ({ records: reads }),
  });
  render(<Audit reads />);
  await screen.findByText(defaultCopy.audit.hiddenByReads);
  assert.equal(screen.queryByText(defaultCopy.audit.empty), null);
  const changes = screen.getByRole("region", { name: defaultCopy.audit.changes });
  assert.ok(within(changes).getByRole("button", { name: "Load More" }));

  // With nothing after them, the window holds no other change.
  next = null;
  fireEvent.click(screen.getByRole("button", { name: defaultCopy.audit.refresh }));
  await screen.findByText(defaultCopy.audit.empty);
  assert.equal(screen.queryByText(defaultCopy.audit.hiddenByReads), null);
  assert.equal(screen.queryByRole("button", { name: "Load More" }), null);
});

test("Load More reads the page after with the same filters and adds it", async () => {
  const at = Date.parse("2026-10-22T10:00:00Z");
  const change = (n: number) => ({
    id: `audit-${n}`,
    actor: "ana",
    at: new Date(at - n * 60_000).toISOString(),
    action: "memory.edit",
    resource: "memory",
    resource_id: `note-${n}`,
    scope: "personal",
    outcome: "succeeded",
  });
  const queries: URLSearchParams[] = [];
  net = stubFetch({
    "GET /api/v1/audit": (_body, query) => {
      queries.push(query);
      return query.get("before") === "page-2"
        ? // The record the page before ended on is not listed twice.
          { records: [change(2), change(3), change(4)], next: null }
        : { records: [change(0), change(1), change(2)], next: "page-2" };
    },
  });
  render(<Audit />);
  const copy = defaultCopy.audit;
  await screen.findAllByText("Memory edit");
  fireEvent.change(screen.getByLabelText(copy.actor), { target: { value: "ana" } });
  fireEvent.change(screen.getByLabelText(copy.domain), { target: { value: "memory" } });
  fireEvent.click(screen.getByRole("button", { name: copy.apply }));
  await waitFor(() => assert.equal(queries.length, 2));
  const changes = screen.getByRole("region", { name: copy.changes });
  await waitFor(() => assert.equal(within(changes).getAllByRole("listitem").length, 3));
  fireEvent.click(within(changes).getByRole("button", { name: "Load More" }));
  await waitFor(() => assert.equal(within(changes).getAllByRole("listitem").length, 5));
  const more = queries.at(-1);
  assert.equal(more?.get("before"), "page-2");
  assert.equal(more?.get("actor"), "ana");
  assert.equal(more?.get("resource"), "memory");
  // The end of the window: nothing more to read, and the changes are counted.
  assert.equal(within(changes).queryByRole("button", { name: "Load More" }), null);
  assert.ok(screen.getByRole("heading", { name: `${copy.changes} , 5` }));
});

test("a failed Load More says so and keeps the changes on view", async () => {
  net = stubFetch({
    "GET /api/v1/audit": (_body, query) =>
      query.get("before")
        ? new Response(null, { status: 500 })
        : { records: changesWithTheRead, next: "page-2" },
  });
  render(<Audit />);
  await screen.findByText("Project created");
  fireEvent.click(screen.getByRole("button", { name: "Load More" }));
  await screen.findByText(defaultCopy.audit.failed);
  assert.ok(screen.getByText("Project created"));
  assert.ok(screen.getByRole("button", { name: "Load More" }));
});

test("Filter unfolds the same fields, says how many were applied and takes focus back", async () => {
  const queries: URLSearchParams[] = [];
  net = stubFetch({
    "GET /api/v1/audit": (_body, query) => {
      queries.push(query);
      return { records: [] };
    },
  });
  render(<Audit />);
  const copy = defaultCopy.audit;
  await screen.findByText(copy.empty);
  const filter = screen.getByRole("button", { name: copy.filter });
  const fields = screen.getByLabelText(copy.actor).closest("form");
  assert.ok(fields);
  assert.equal(filter.getAttribute("aria-controls"), fields.id);
  // Folded on a phone or in a narrow column; the stylesheet's `filter-row` shows the row
  // anywhere else, and the fields, Filter's header and the wide header all follow that one rule.
  assert.equal(filter.getAttribute("aria-expanded"), "false");
  assert.ok(fields.classList.contains("hidden"));
  assert.ok(fields.classList.contains("filter-row:grid"));
  assert.ok(filter.parentElement?.classList.contains("filter-row:hidden"));
  const wide = screen.getByRole("button", { name: copy.refresh }).parentElement;
  assert.ok(wide?.classList.contains("hidden"));
  assert.ok(wide?.classList.contains("filter-row:flex"));
  // No other breakpoint shows or hides any of the three.
  for (const element of [fields, filter.parentElement, wide])
    assert.deepEqual(
      [...(element?.classList ?? [])].filter((name) => /:(hidden|grid|flex)$/.test(name)),
      [...(element?.classList ?? [])].filter((name) =>
        /^filter-row:(hidden|grid|flex)$/.test(name),
      ),
    );

  fireEvent.click(filter);
  assert.equal(filter.getAttribute("aria-expanded"), "true");
  assert.ok(!fields.classList.contains("hidden"));
  fireEvent.change(screen.getByLabelText(copy.actor), { target: { value: "ana" } });
  fireEvent.change(screen.getByLabelText(copy.domain), { target: { value: "memory" } });
  fireEvent.click(screen.getByRole("button", { name: copy.apply }));
  await waitFor(() => assert.equal(queries.length, 2));
  assert.equal(queries[1]?.get("actor"), "ana");
  // Applied, the fields fold again, focus is back on Filter and it counts the two set.
  assert.equal(filter.getAttribute("aria-expanded"), "false");
  assert.ok(fields.classList.contains("hidden"));
  assert.ok(document.activeElement === filter);
  assert.match(filter.textContent ?? "", /^Filter\s*,\s*2$/);

  // A window that is not valid keeps the fields open, where the reason shows.
  fireEvent.click(filter);
  fireEvent.click(screen.getByRole("button", { name: copy.dateRange }));
  fireEvent.change(await screen.findByLabelText(copy.from), { target: { value: "2026-10-20" } });
  fireEvent.change(screen.getByLabelText(copy.to), { target: { value: "2026-10-19" } });
  fireEvent.click(screen.getByRole("button", { name: copy.apply }));
  await screen.findByText(copy.invalidRange);
  assert.equal(filter.getAttribute("aria-expanded"), "true");
});

test("the filters fold in a phone's window or a narrow column, and not beside the default sidebar", () => {
  const css = readFileSync(new URL("./styles.css", import.meta.url), "utf8");
  const rule = css.match(
    /@custom-variant filter-row \{\s*@media \(width >= ([\d.]+)rem\) \{\s*@container \(width >= ([\d.]+)rem\) \{\s*@slot;/,
  );
  assert.ok(rule, "filter-row is a window width and a column width together");
  // Tailwind's md: under it the window is a phone's.
  assert.equal(Number(rule[1]) * 16, 768);
  const column = Number(rule[2]) * 16;
  // A 1024 window beside the default sidebar and the settings list leaves a 430px column,
  // which keeps the row; the 214px one a 768 window leaves does not.
  const sidebar = Number(css.match(/--humagen-sidebar-w: (\d+)px/)?.[1]);
  assert.equal(sidebar, 296);
  assert.ok(column <= 430 - 8, "the default 1024 window keeps the row, with room to spare");
  assert.ok(column > 214, "a 768 window beside the sidebar folds");
});

test("folded, Refresh and Export CSV are under More", async () => {
  net = stubFetch({ "GET /api/v1/audit": () => ({ records: [] }) });
  render(<Audit />);
  const copy = defaultCopy.audit;
  await screen.findByText(copy.empty);
  const more = screen.getByRole("button", { name: defaultCopy.more });
  // The folded header holds two controls: Filter and More.
  assert.equal(more.parentElement?.parentElement?.querySelectorAll(":scope > button").length, 1);
  fireEvent.click(more);
  const menu = screen.getByRole("menu", { name: defaultCopy.more });
  assert.deepEqual(
    within(menu)
      .getAllByRole("menuitem")
      .map((item) => item.textContent),
    [copy.refresh, copy.export],
  );
  // Nothing to export yet, as on the wide header.
  const exportRow = within(menu).getByRole("menuitem", { name: copy.export }) as HTMLButtonElement;
  assert.equal(exportRow.disabled, true);
  fireEvent.click(within(menu).getByRole("menuitem", { name: copy.refresh }));
  await waitFor(() =>
    assert.equal(net?.seen.filter((request) => request.path.startsWith("/api/v1/audit")).length, 2),
  );
  assert.equal(screen.queryByRole("menu"), null);
});

test("Refresh reads the break-glass reads again with the changes", async () => {
  net = stubFetch({
    "GET /api/v1/audit": () => ({ records: changesWithTheRead }),
    "GET /api/v1/read-audit": () => ({ records: [governorRead] }),
  });
  render(<Audit reads />);
  await screen.findByText("Project created");
  const count = (path: string) => net?.seen.filter((request) => request.path === path).length;
  assert.equal(count("/api/v1/read-audit"), 1);
  fireEvent.click(screen.getByRole("button", { name: defaultCopy.audit.refresh }));
  await waitFor(() => assert.equal(count("/api/v1/read-audit"), 2));
  await waitFor(() => assert.equal(count("/api/v1/audit"), 2));
});

test("a failed refresh of the reads says so and stops leaving them out of the changes", async () => {
  let refuse = false;
  net = stubFetch({
    "GET /api/v1/audit": () => ({ records: changesWithTheRead }),
    "GET /api/v1/read-audit": () =>
      refuse ? new Response(null, { status: 500 }) : { records: [governorRead] },
  });
  render(<Audit reads />);
  await screen.findByText("Project created");
  await waitFor(() => assert.equal(screen.queryByText("Project break glass read"), null));
  refuse = true;
  fireEvent.click(screen.getByRole("button", { name: defaultCopy.audit.refresh }));
  await screen.findByText(defaultCopy.readAudit.failed);
  // The list read earlier is not shown as if current: its heading counts nothing.
  assert.ok(screen.getByRole("heading", { name: defaultCopy.readAudit.title }));
  // The read is among the changes again, so it is still on the page.
  await screen.findByText("Project break glass read");
  assert.ok(screen.getByText("Project created"));
});

test("a failed read says the audit could not load", async () => {
  net = stubFetch({});
  render(<ReadAudit />);
  await screen.findByText(defaultCopy.readAudit.failed);
});

test("Audit applies local calendar times as ISO filters only on submission", async () => {
  const queries: URLSearchParams[] = [];
  net = stubFetch({
    "GET /api/v1/audit": (_body, query) => {
      queries.push(query);
      return { records: [] };
    },
  });
  render(<Audit />);
  await screen.findByText(defaultCopy.audit.empty);
  fireEvent.change(screen.getByLabelText(defaultCopy.audit.actor), { target: { value: " ana " } });
  fireEvent.change(screen.getByLabelText(defaultCopy.audit.domain), {
    target: { value: "memory" },
  });
  fireEvent.click(screen.getByRole("button", { name: defaultCopy.audit.dateRange }));
  fireEvent.change(await screen.findByLabelText(defaultCopy.audit.from), {
    target: { value: "2026-10-20" },
  });
  fireEvent.change(screen.getByLabelText(defaultCopy.audit.to), {
    target: { value: "2026-10-21" },
  });
  fireEvent.change(screen.getByLabelText(`${defaultCopy.audit.from} ${defaultCopy.audit.time}`), {
    target: { value: "09:30" },
  });
  fireEvent.change(screen.getByLabelText(`${defaultCopy.audit.to} ${defaultCopy.audit.time}`), {
    target: { value: "17:00" },
  });
  assert.equal(queries.length, 1);
  fireEvent.click(screen.getByRole("button", { name: defaultCopy.audit.apply }));
  await waitFor(() => assert.equal(queries.length, 2));
  const applied = queries[1];
  assert.ok(applied);
  assert.equal(applied.get("actor"), "ana");
  assert.equal(applied.get("resource"), "memory");
  assert.equal(applied.get("from"), new Date(2026, 9, 20, 9, 30).toISOString());
  assert.equal(applied.get("to"), new Date(2026, 9, 21, 17).toISOString());
});

test("Audit rejects reversed or overlong windows without fetching", async () => {
  net = stubFetch({ "GET /api/v1/audit": () => ({ records: [] }) });
  render(<Audit />);
  await screen.findByText(defaultCopy.audit.empty);
  fireEvent.click(screen.getByRole("button", { name: defaultCopy.audit.dateRange }));
  fireEvent.change(await screen.findByLabelText(defaultCopy.audit.from), {
    target: { value: "2026-10-20" },
  });
  fireEvent.change(screen.getByLabelText(defaultCopy.audit.to), {
    target: { value: "2026-10-19" },
  });
  fireEvent.click(screen.getByRole("button", { name: defaultCopy.audit.apply }));
  await screen.findByText(defaultCopy.audit.invalidRange);
  assert.equal(net.seen.length, 1);
  fireEvent.change(screen.getByLabelText(defaultCopy.audit.to), {
    target: { value: "2026-12-19" },
  });
  fireEvent.click(screen.getByRole("button", { name: defaultCopy.audit.apply }));
  await screen.findByText(defaultCopy.audit.invalidRange);
  assert.equal(net.seen.length, 1);
});

test("Audit retains event evidence and disables export after a refused refresh", async () => {
  let refuse = false;
  net = stubFetch({
    "GET /api/v1/audit": () =>
      refuse
        ? new Response(null, { status: 403 })
        : {
            records: [
              {
                id: "audit-1",
                actor: "ana",
                at: "2026-10-22T10:00:00Z",
                action: "memory.edit",
                resource: "memory",
                resource_id: "note-1",
                scope: "personal",
                outcome: "succeeded",
                before: { text: "Old" },
                after: { text: "Revised" },
              },
            ],
          },
  });
  render(<Audit />);
  await screen.findByText("Memory edit");
  assert.ok(screen.getByText(defaultCopy.audit.outcomes.succeeded));
  fireEvent.click(screen.getByText(defaultCopy.audit.details));
  fireEvent.click(screen.getByText(defaultCopy.audit.before));
  assert.ok(screen.getByText("Old"));
  fireEvent.click(screen.getByText(defaultCopy.audit.after));
  assert.ok(screen.getByText("Revised"));
  assert.equal(
    (screen.getByRole("button", { name: defaultCopy.audit.export }) as HTMLButtonElement).disabled,
    false,
  );
  refuse = true;
  fireEvent.click(screen.getByRole("button", { name: defaultCopy.audit.refresh }));
  await screen.findByText(defaultCopy.audit.failed);
  assert.equal(
    (screen.getByRole("button", { name: defaultCopy.audit.export }) as HTMLButtonElement).disabled,
    true,
  );
});
