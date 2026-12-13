import assert from "node:assert/strict";
import { afterEach, test } from "node:test";
import { defaultCopy } from "@humagen/components";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import type { Corpus, Source } from "./api.ts";
import { stubFetch } from "./dom.ts";
import { FilesPage } from "./FilesPage.tsx";
import type { Route } from "./route.ts";

// Library: files, deliverables and knowledge in one place, found by a
// search and three filters, each item tagged with where it lives.

const words = defaultCopy.materials;
const nav = defaultCopy.navigation;
type FilesRoute = Extract<Route, { page: "files" }>;

let net: ReturnType<typeof stubFetch> | undefined;
afterEach(() => {
  cleanup();
  net?.restore();
  net = undefined;
});

const corpus = (c: Partial<Corpus>): Corpus => ({
  name: "handbook",
  title: "Team handbook",
  owner: "dev",
  readers: [{ kind: "workspace" }],
  members: [],
  agents: [],
  label: "internal",
  links: "isolated",
  created_at: "2026-12-01T09:00:00Z",
  updated_at: "2026-12-01T09:00:00Z",
  version: 1,
  mine: true,
  ...c,
});
const tree = (paths: string[]) => ({
  tree: { scope: "my-files", owner: "dev" },
  mount: "/files",
  version: 3,
  entries: paths.map((path) => ({ path, hash: path, size: 2048 })),
  proposals: [],
  can_write: true,
});
const deliverable = {
  id: "a1",
  title: "Board update.pptx",
  kind: "presentation",
  mime: "application/vnd.openxmlformats-officedocument.presentationml.presentation",
  size: 230000,
  sha256: "1".repeat(64),
  version: 2,
  run: "r1",
  thread: "t1",
  agent: "writer",
  created_by: "dev",
  created_at: "2026-12-09T09:00:00Z",
};

function serve({
  corpora = [corpus({}), corpus({ name: "notes", title: "My notes", readers: [] })],
  files = ["notes/plan.md", "Q4 budget.xlsx"],
  artifacts = [deliverable],
}: {
  corpora?: Corpus[];
  files?: string[];
  artifacts?: unknown[];
} = {}) {
  net = stubFetch({
    "GET /api/v1/corpora": () => ({ corpora }),
    "GET /api/v1/memory/files": () => tree(files),
    "GET /api/v1/files/shares": (_, q) =>
      q.get("outgoing")
        ? { shares: [], next: "" }
        : {
            shares: [
              { id: "s1", owner: "alice", recipient: "dev", file: "pricing.pdf", version: 2 },
            ],
            next: "",
          },
    "GET /api/v1/artifacts": (_, q) => ({
      artifacts: q.get("q") ? [] : artifacts,
      next: null,
    }),
    "GET /api/v1/storage": () => ({
      used_bytes: 0,
      count: 0,
      limit_bytes: null,
      by_project: [],
      by_agent: [],
    }),
  });
}

function page(
  route: FilesRoute = { page: "files" },
  went: FilesRoute[] = [],
  more: { sources?: Source[]; onStart?: (ask: string) => void } = {},
) {
  return render(
    <FilesPage
      route={route}
      projects={[]}
      viewer="dev"
      can={() => true}
      agents={["writer"]}
      onNavigate={(next) => went.push(next)}
      onOpenCorpus={() => {}}
      onOpenRun={() => {}}
      onOpenThread={() => {}}
      {...more}
    />,
  );
}

const wiki: Source = {
  name: "wiki",
  documents: 3,
  passages: 9,
  excluded: 0,
  variants: [],
  updated_at: "2026-12-01T09:00:00Z",
};

test("one page holds knowledge, files and deliverables, each item tagged with where it lives", async () => {
  serve();
  page();
  assert.ok(screen.getByRole("heading", { level: 1, name: nav.files }));
  const knowledge = await screen.findByRole("region", { name: new RegExp(`^${words.knowledge}`) });
  const handbook = within(knowledge).getByRole("listitem", { name: "Team handbook" });
  assert.ok(within(handbook).getByText(defaultCopy.corpora.reach.everyone));
  const notes = within(knowledge).getByRole("listitem", { name: "My notes" });
  assert.ok(within(notes).getByText(defaultCopy.corpora.reach.onlyYou));
  assert.ok(within(notes).getByText(defaultCopy.corpora.noSources));

  const files = await screen.findByRole("table", { name: words.files });
  const rows = within(files).getAllByRole("row").slice(1);
  assert.deepEqual(
    rows.map((row) => within(row).getAllByRole("cell")[0]?.textContent),
    ["notes/plan.md", "Q4 budget.xlsx", "pricing.pdf"],
  );
  assert.ok(within(rows[0]!).getByText(words.mine));
  assert.ok(within(rows[1]!).getByText("Spreadsheet"));
  assert.ok(within(rows[2]!).getByText(words.from("alice")));
  // A file of yours opens in My Files.
  assert.equal(
    within(rows[0]!).getByRole("link").getAttribute("href"),
    "/files?where=mine&file=notes%2Fplan.md",
  );

  const deliverables = await screen.findByRole("region", {
    name: new RegExp(`^${words.deliverables}`),
  });
  assert.ok(within(deliverables).getByText("Board update.pptx"));
  // No tabs: a search and three filters.
  assert.equal(screen.queryByRole("tablist"), null);
  assert.ok(screen.getByRole("searchbox", { name: words.search }));
  for (const label of [words.where, words.madeBy, words.kind])
    assert.ok(screen.getByRole("combobox", { name: label }), label);
});

test("New Corpus is the header's main action, at its right, after Upload File", async () => {
  serve();
  page();
  await screen.findByRole("listitem", { name: "Team handbook" });
  const header = screen.getByRole("heading", { level: 1, name: nav.files }).closest("header");
  const actions = within(header as HTMLElement)
    .getAllByText(/New Corpus|Upload File/)
    .map((el) => el.textContent);
  assert.deepEqual(actions, [defaultCopy.savedFiles.upload, defaultCopy.corpora.newCorpus]);
});

test("a filter keeps what matches: Knowledge shows the corpora alone", async () => {
  serve();
  page({ page: "files", kind: "knowledge" });
  await screen.findByRole("listitem", { name: "Team handbook" });
  await waitFor(() => assert.equal(screen.queryByRole("table", { name: words.files }), null));
  assert.equal(screen.queryByText("Board update.pptx"), null);
  // Deliverables are no kind of knowledge, so none are asked for.
  assert.ok(!net?.seen.some((r) => r.path.startsWith("/api/v1/artifacts?")));
});

test("nothing yet and nothing matching say different things, and only no match offers a way back", async () => {
  serve({ corpora: [], files: [], artifacts: [] });
  net?.restore();
  net = stubFetch({
    "GET /api/v1/corpora": () => ({ corpora: [] }),
    "GET /api/v1/memory/files": () => tree([]),
    "GET /api/v1/files/shares": () => ({ shares: [], next: "" }),
    "GET /api/v1/artifacts": () => ({ artifacts: [], next: null }),
    "GET /api/v1/storage": () => ({
      used_bytes: 0,
      count: 0,
      limit_bytes: null,
      by_project: [],
      by_agent: [],
    }),
  });
  const empty = page();
  await screen.findByText(words.empty);
  assert.equal(screen.queryByRole("button", { name: words.clear }), null);
  empty.unmount();

  serve();
  const went: FilesRoute[] = [];
  page({ page: "files", q: "zzz" }, went);
  await screen.findByText(words.noMatch);
  assert.equal(screen.queryByText(words.empty), null);
  fireEvent.click(screen.getByRole("button", { name: words.clear }));
  assert.deepEqual(went.at(-1), { page: "files" });
});

test("typing replaces the address and keeps the other filters", async () => {
  serve();
  const went: FilesRoute[] = [];
  page({ page: "files", kind: "spreadsheet" }, went);
  fireEvent.change(screen.getByRole("searchbox", { name: words.search }), {
    target: { value: "budget" },
  });
  // An absent filter is left out of the address.
  assert.deepEqual(JSON.parse(JSON.stringify(went.at(-1))), {
    page: "files",
    q: "budget",
    kind: "spreadsheet",
  });
});

test("Knowledge, which the old Knowledge and Context entries open, still lists the sources in no corpus", async () => {
  serve({ corpora: [corpus({})] });
  page({ page: "files", kind: "knowledge" }, [], { sources: [wiki] });
  await screen.findByRole("listitem", { name: "Team handbook" });
  assert.ok(await screen.findByText(defaultCopy.corpora.unfiled(1)));
  cleanup();
  net?.restore();
  // A search still narrows them out.
  serve({ corpora: [corpus({})] });
  page({ page: "files", kind: "knowledge", q: "handbook" }, [], { sources: [wiki] });
  await screen.findByRole("listitem", { name: "Team handbook" });
  assert.equal(screen.queryByText(defaultCopy.corpora.unfiled(1)), null);
});

test("Knowledge with none yet says nothing is here, not that nothing matches", async () => {
  serve({ corpora: [], files: [], artifacts: [] });
  page({ page: "files", kind: "knowledge" });
  await screen.findByText(words.empty);
  assert.equal(screen.queryByText(words.noMatch), null);
});

test("someone who may start a conversation is offered a tile for each file an agent makes", async () => {
  serve();
  const asked: string[] = [];
  page({ page: "files" }, [], { onStart: (ask) => asked.push(ask) });
  const tiles = await screen.findByRole("region", { name: defaultCopy.artifactsPage.makeNew });
  const first = defaultCopy.artifactsPage.starters[0]!;
  fireEvent.click(within(tiles).getByRole("button", { name: new RegExp(`^${first.label}`) }));
  assert.deepEqual(asked, [first.ask]);
  cleanup();
  net?.restore();
  // Narrowed to knowledge, where no deliverable is listed, and for someone who may not start one: none.
  serve();
  page({ page: "files", kind: "knowledge" }, [], { onStart: () => {} });
  await screen.findByRole("listitem", { name: "Team handbook" });
  assert.equal(screen.queryByRole("region", { name: defaultCopy.artifactsPage.makeNew }), null);
  cleanup();
  net?.restore();
  serve();
  page();
  await screen.findByRole("listitem", { name: "Team handbook" });
  assert.equal(screen.queryByRole("region", { name: defaultCopy.artifactsPage.makeNew }), null);
});
