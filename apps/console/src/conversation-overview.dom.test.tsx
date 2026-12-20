import assert from "node:assert/strict";
import { afterEach, test } from "node:test";
import { defaultCopy } from "@humagen/components";
import { WebSurface } from "@humagen/renderweb";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { useState } from "react";
import type { Run } from "./adapter.ts";
import type { Thread } from "./api.ts";
import { ConversationOverview } from "./ConversationOverview.tsx";
import { ConversationPage } from "./ConversationShell.tsx";
import { stubFetch } from "./dom.ts";
import type { ConversationPanel } from "./route.ts";

let net: ReturnType<typeof stubFetch> | undefined;
afterEach(() => {
  cleanup();
  net?.restore();
});
const thread = { id: "c1", project: "launch" } as Thread;
const run = {
  id: "r1",
  agent: "code-reviewer",
  status: "completed",
  text: "Review https://github.com/acme/api/pull/12",
  calls: 1,
  usage: { own: {}, total: {}, context: { tokens: 44, window: 100 } },
} as Run;
const sandbox = {
  run: "r1",
  agent: "code-reviewer",
  status: "completed",
  files: [{ path: "a.go", size: 4 }],
  mounts: [],
  depth: 0,
};
const base = {
  "GET /api/v1/sessions/c1/sandboxes": () => ({ session: {}, runs: [sandbox] }),
  "GET /api/v1/runs/r1/trace": () => ({
    runs: [run, { ...run, id: "r2", agent: "security-reviewer", parent: "r1", status: "parked" }],
  }),
  "GET /api/v1/runs/r1/events": () => ({
    events: [
      {
        type: "run.delta.tool.call.v1",
        data: {
          id: "edit",
          name: "edit_file",
          arguments: { path: "a.go", old_string: "old", new_string: "new\nline" },
        },
      },
      { type: "run.delta.tool.done.v1", data: { id: "edit", name: "edit_file", result: "done" } },
    ],
  }),
  "GET /api/v1/runs/r2/events": () => ({ events: [] }),
  "GET /api/v1/github/pull": () => ({
    subject: { title: "Repair lease", state: "merged", head: { ref: "fix/lease" } },
    files: [],
    comments: [],
    workflows: [],
  }),
};

test("overview reads environment, latest context, delegated agents and changes with a pull destination", async () => {
  net = stubFetch(base);
  render(
    <WebSurface>
      <ConversationOverview thread={thread} project="Launch" runs={[run]} />
    </WebSurface>,
  );
  await screen.findByText("Repair lease");
  assert.ok(
    screen.getByRole("link", { name: "Launch" }).getAttribute("href")?.includes("/projects/launch"),
  );
  assert.ok(screen.getByText("Connected"));
  assert.ok(screen.getByText("44%"));
  assert.ok(screen.getByText("security-reviewer"));
  assert.ok(screen.getByText("waiting"));
  assert.ok(screen.getByText("fix/lease", { exact: false }));
  assert.ok(screen.getAllByText("+2 -1").length >= 1);
  assert.ok(screen.getByText("Merged"));
  const link = screen.getByRole("link", { name: /Merged acme\/api #12 Repair lease/ });
  assert.ok(link.getAttribute("href")?.includes("/messages/c1?panel=files"));
  assert.ok(link.getAttribute("href")?.includes("pull%3Aacme%2Fapi%2312"));
  const context = screen.getByRole("heading", { name: "Context" }).closest("details")!;
  fireEvent.click(within(context).getByText("Context"));
  assert.equal(within(context).getAllByText("44%").length, 1);
  assert.ok(within(context).getByText("44 of 100 tokens"));
  const environment = screen.getByRole("heading", { name: "Environment" }).closest("details")!;
  assert.equal(
    within(environment).queryByText(defaultCopy.conversation.overviewSections.sandbox),
    null,
  );
  const agents = screen.getByRole("heading", { name: "Agents" }).closest("details")!;
  const workspace = within(agents).getByRole("link", {
    name: defaultCopy.conversation.overviewSections.sandbox,
  });
  assert.equal(
    new URL(workspace.getAttribute("href")!, window.location.origin).searchParams.get("sandbox"),
    "r1",
  );
  assert.equal(screen.queryByText("r1", { exact: true }), null);
});

test("overview shows calm empty states and retries failed reads", async () => {
  let fail = true;
  net = stubFetch({
    "GET /api/v1/sessions/c1/sandboxes": () =>
      fail ? new Response("{}", { status: 500 }) : { session: {}, runs: [] },
  });
  render(
    <WebSurface>
      <ConversationOverview thread={thread} project="Launch" runs={[]} />
    </WebSurface>,
  );
  await screen.findByRole("alert");
  fail = false;
  fireEvent.click(screen.getByRole("button", { name: "Retry" }));
  await screen.findByText("No repositories yet");
  for (const text of [
    "Not connected",
    "Context usage not reported yet",
    "No agents yet",
    "No changes yet",
    "No pull requests yet",
  ])
    assert.ok(screen.getByText(text));
  assert.equal(screen.queryByRole("button", { name: "Create PR" }), null);
});

test("one Details control opens and closes the session inspector", async () => {
  function Header() {
    const [panel, setPanel] = useState<ConversationPanel>();
    return (
      <ConversationPage
        title="Review"
        project="Launch"
        private
        agents={[]}
        panel={panel}
        onPanel={setPanel}
        onClosePanel={() => setPanel(undefined)}
        onProject={() => {}}
      >
        {null}
      </ConversationPage>
    );
  }
  render(
    <WebSurface>
      <Header />
    </WebSurface>,
  );
  const button = screen.getByRole("button", { name: "Details" });
  assert.equal(button.getAttribute("aria-expanded"), "false");
  fireEvent.click(button);
  await waitFor(() => assert.equal(button.getAttribute("aria-expanded"), "true"));
  fireEvent.click(button);
  assert.equal(button.getAttribute("aria-expanded"), "false");
  assert.ok(!screen.queryByRole("button", { name: "Overview" }));
});

// One try of a run: an edit and a pull request that each finished, then the
// try failed and the runtime tried again.
function failedTry(n: number, path: string, pull?: string) {
  const edit = `edit-${path}`;
  return [
    n === 1
      ? { type: "run.started.v1", seq: n * 10, data: { attempt: 1 } }
      : { type: "run.resumed.v1", seq: n * 10, data: { attempt: n } },
    {
      type: "run.delta.tool.call.v1",
      seq: n * 10 + 1,
      data: { id: edit, name: "edit_file", arguments: { path, old_string: "a", new_string: "b" } },
    },
    {
      type: "run.delta.tool.done.v1",
      seq: n * 10 + 2,
      data: { id: edit, name: "edit_file", result: "done" },
    },
    ...(pull
      ? [
          {
            type: "run.delta.tool.call.v1",
            seq: n * 10 + 3,
            data: { id: "pr", name: "github_create_pull_request", arguments: { repo: "acme/app" } },
          },
          {
            type: "run.delta.tool.done.v1",
            seq: n * 10 + 4,
            data: { id: "pr", name: "github_create_pull_request", result: pull },
          },
        ]
      : []),
    { type: "run.failed.v1", seq: n * 10 + 5, data: { attempt: n, error: "boom" } },
  ];
}

test("overview keeps what a failed try did: a run that failed on every try and one retried to success", async () => {
  const asked = { ...run, text: "Fix the lease" };
  const failed = {
    ...asked,
    id: "f1",
    status: "failed",
    error: "durable: max attempts exhausted: boom",
  } as Run;
  const retried = { ...asked, id: "s1", status: "completed", answer: "Done." } as Run;
  net = stubFetch({
    "GET /api/v1/sessions/c1/sandboxes": () => ({ session: {}, runs: [] }),
    "GET /api/v1/runs/f1/trace": () => ({ runs: [failed] }),
    "GET /api/v1/runs/s1/trace": () => ({ runs: [retried] }),
    // Every try failed after it opened the pull request, and the ledger ended the run.
    "GET /api/v1/runs/f1/events": () => ({
      events: [1, 2, 3, 4, 5].flatMap((n) =>
        failedTry(n, "b.go", "https://github.com/acme/app/pull/7"),
      ),
    }),
    // The first try's edit stands, though the second try answered without it.
    "GET /api/v1/runs/s1/events": () => ({
      events: [
        ...failedTry(1, "c.go"),
        { type: "run.resumed.v1", seq: 20, data: { attempt: 2 } },
        { type: "run.delta.text.v1", seq: 21, data: { text: "Done." } },
        { type: "run.completed.v1", seq: 22, data: { text: "Done." } },
      ],
    }),
    "GET /api/v1/github/pull": () => ({
      subject: { title: "Fix lease", state: "open", head: { ref: "fix/lease" } },
      files: [],
      comments: [],
      workflows: [],
    }),
  });
  render(
    <WebSurface>
      <ConversationOverview thread={thread} project="Launch" runs={[failed, retried]} />
    </WebSurface>,
  );
  await screen.findByText("Fix lease");
  assert.ok(screen.getByText("acme/app #7"));
  const changes = screen.getByRole("heading", { name: "Changes" }).closest("details")!;
  assert.ok(within(changes).getByText("b.go"));
  assert.ok(within(changes).getByText("c.go"));
  // A step a later try took again is counted once.
  assert.equal(within(changes).getAllByText("+1 -1").length, 2);
});
