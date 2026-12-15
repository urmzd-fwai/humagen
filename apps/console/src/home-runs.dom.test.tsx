import assert from "node:assert/strict";
import { afterEach, test } from "node:test";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { App } from "./App.tsx";
import { stubFetch } from "./dom.ts";

// Home's first load reads the list of runs once. The console reads it on
// arrival, the workspace's stream then connects and replays the run events
// the bus still holds, and neither the connection nor the replay reads the
// list again, since it already shows them.

type Source = {
  url: string;
  onopen: (() => void) | null;
  onmessage: ((m: { data: string }) => void) | null;
};

/** An EventSource a test opens and delivers to by hand. */
function handSources(): { open: Source[]; restore: () => void } {
  const g = globalThis as { EventSource?: unknown };
  const real = g.EventSource;
  const open: Source[] = [];
  g.EventSource = class {
    url: string;
    onopen: (() => void) | null = null;
    onerror: (() => void) | null = null;
    onmessage: ((m: { data: string }) => void) | null = null;
    constructor(url: string) {
      this.url = url;
      open.push(this);
    }
    addEventListener() {}
    close() {
      const at = open.indexOf(this);
      if (at >= 0) open.splice(at, 1);
    }
  };
  return {
    open,
    restore: () => {
      g.EventSource = real;
    },
  };
}

const run = {
  citations: [],
  id: "r1",
  tag_id: "t1",
  tenant: "acme",
  agent: "lead",
  rev: 1,
  origin: "api",
  text: "Summarize the launch plan",
  root: "r1",
  depth: 0,
  thread: "r1",
  lease: 0,
  granted: 0,
  spent: 0,
  calls: 0,
  status: "completed",
  answer: "Done.",
  created_at: "2026-10-01T09:00:00Z",
  updated_at: "2026-10-01T09:00:05Z",
};

const event = (id: string, type: string, time: string) => ({
  data: JSON.stringify({
    id: `${id}:${type}`,
    source: `humagen://run/${id}`,
    type,
    channel: "humagen://acme",
    time,
    hops: 1,
    tenant: "acme",
    run: id,
    agent: "lead",
    data: {},
  }),
});

let net: ReturnType<typeof stubFetch> | undefined;
let sources: ReturnType<typeof handSources> | undefined;
afterEach(() => {
  cleanup();
  net?.restore();
  sources?.restore();
  net = undefined;
  sources = undefined;
});

const settle = (ms: number) => act(() => new Promise<void>((done) => setTimeout(done, ms)));
const runsRead = () => (net?.seen ?? []).filter((s) => s.path === "/api/v1/runs").length;
const workspaceStream = () =>
  sources?.open.find((s) => s.url.includes("run.accepted.v1") && !s.url.includes("thread="));

async function openHome(permissions = ["runs:read", "runs:write"]) {
  window.history.replaceState(null, "", "/");
  sources = handSources();
  net = stubFetch({
    "GET /api/v1/me": () => ({
      principal: { subject: "ada", tenant: "acme", kind: "user", name: "Ada", roles: ["member"] },
      permissions,
    }),
    "GET /api/v1/branding": () => ({ name: "Humagen", title: "Humagen" }),
    "GET /api/v1/runs": () => ({ runs: [run] }),
  });
  render(<App />);
  await waitFor(() => assert.equal(runsRead(), 1));
  await waitFor(() => assert.ok(workspaceStream()));
  return workspaceStream() as Source;
}

test("Home's first load reads the list of runs once, through the stream's connection and replay", async () => {
  const stream = await openHome();
  await act(async () => {
    stream.onopen?.();
    // The replay: the events of the run the list already shows.
    stream.onmessage?.(event("r1", "run.accepted.v1", "2026-10-01T09:00:00Z"));
    stream.onmessage?.(event("r1", "run.completed.v1", "2026-10-01T09:00:05Z"));
  });
  // Longer than the wait an event's read is coalesced over.
  await settle(400);
  assert.equal(runsRead(), 1);
});

test("the console reads the reader's marks once, for Home and the sidebar together", async () => {
  await openHome();
  await settle(400);
  const marksRead = (net?.seen ?? []).filter(
    (s) => s.method === "GET" && s.path === "/api/v1/marks",
  );
  assert.equal(marksRead.length, 1);
});

test("a run event reads again only the runs and conversations it named, and a reconnect reads the lists whole", async () => {
  const stream = await openHome(["runs:read", "runs:write", "projects:read"]);
  await act(async () => {
    stream.onopen?.();
  });
  const started = { ...run, status: "running", updated_at: "2026-10-01T09:02:00Z" };
  const accepted = {
    ...run,
    id: "r2",
    thread: "s_r2",
    project: "Field",
    status: "accepted",
    created_at: "2026-10-01T09:01:00Z",
    updated_at: "2026-10-01T09:01:00Z",
  };
  const asked: string[] = [];
  // The server from here on says which records each read named.
  net?.restore();
  net = stubFetch({
    "GET /api/v1/me": () => ({
      principal: { subject: "ada", tenant: "acme", kind: "user", name: "Ada", roles: ["member"] },
      permissions: ["runs:read", "runs:write", "projects:read"],
    }),
    "GET /api/v1/runs": (_body, q) => {
      asked.push(`runs ${q.getAll("id").join(",")}`);
      return { runs: q.has("id") ? [accepted, started] : [run] };
    },
    "GET /api/v1/sessions?view=thread": (_body, q) => {
      asked.push(`threads ${q.getAll("id").join(",")}`);
      return { threads: [], next: null };
    },
    "GET /api/v1/sessions": (_body, q) => {
      asked.push(`sessions ${q.getAll("id").join(",")}`);
      return { sessions: [], next: "" };
    },
    "GET /api/v1/projects": () => {
      asked.push("projects");
      return { projects: [], next: null };
    },
    "GET /api/v1/projects/Field": () => {
      asked.push("project Field");
      return { project: { name: "Field" }, ancestors: [], children: [], limits: [] };
    },
  });
  await act(async () => {
    stream.onmessage?.(event("r2", "run.accepted.v1", "2026-10-01T09:01:00Z"));
    stream.onmessage?.(event("r1", "run.started.v1", "2026-10-01T09:02:00Z"));
  });
  await waitFor(() => assert.ok(asked.includes("threads s_r2,r1"), asked.join("; ")));
  await settle(400);
  // The runs the events named, and their conversations, by id. A list is
  // not read whole, and the project tree is not read: only the project a
  // new run is filed in, whose counts changed.
  assert.ok(asked.includes("runs r2,r1"), asked.join("; "));
  assert.ok(!asked.includes("runs "), `a list of runs was read: ${asked.join("; ")}`);
  assert.ok(!asked.includes("threads "), `a list of conversations was read: ${asked.join("; ")}`);
  assert.ok(!asked.includes("projects"), `the project tree was read: ${asked.join("; ")}`);
  await waitFor(() => assert.ok(asked.includes("project Field"), asked.join("; ")));
  // The same events again, as a replay sends them, are old news.
  asked.length = 0;
  await act(async () => {
    stream.onmessage?.(event("r1", "run.started.v1", "2026-10-01T09:02:00Z"));
  });
  await settle(400);
  assert.equal(asked.length, 0, asked.join("; "));
  // The source reconnected by itself: what was sent meanwhile was missed.
  await act(async () => {
    stream.onopen?.();
  });
  await waitFor(() => assert.ok(asked.includes("runs "), asked.join("; ")));
  await waitFor(() => assert.ok(asked.includes("threads "), asked.join("; ")));
});

test("a coordinator recommendation opens an unsent draft in its source session", async () => {
  window.history.replaceState(null, "", "/");
  sources = handSources();
  const suggestion = {
    ...run,
    thread: "s_suggestion",
    agent: "coordinator",
    actor: { id: "ada", user: "ada" },
    outcome: {
      kind: "recommendation",
      summary: "The build passed.",
      next_action: "Verify the rollout.",
    },
  };
  net = stubFetch({
    "GET /api/v1/me": () => ({
      principal: { subject: "ada", tenant: "acme", kind: "user", name: "Ada", roles: ["member"] },
      permissions: ["runs:read", "runs:write"],
    }),
    "GET /api/v1/branding": () => ({ title: "Humagen", entry_agent: "coordinator" }),
    "GET /api/v1/runs": () => ({
      runs: [
        suggestion,
        {
          ...suggestion,
          id: "r2",
          thread: "s_other",
          actor: { id: "ana", user: "ana" },
          outcome: { ...suggestion.outcome, next_action: "Another person's next step" },
        },
      ],
    }),
    "GET /api/v1/sessions/s_suggestion": () => ({
      id: suggestion.thread,
      agent: suggestion.agent,
      thread: {
        id: suggestion.thread,
        project: "",
        channel: "general",
        visibility: "private",
        title: "Rollout",
        created_by: "ada",
        participants: [],
      },
      messages: [],
      children: [],
      links: [],
      people: [],
    }),
  });
  render(<App />);
  const preview = await screen.findByText("Suggested next steps");
  assert.equal(preview.closest("details")?.open, false);
  fireEvent.click(preview);
  assert.equal(screen.queryByText("Another person's next step"), null);
  fireEvent.click(screen.getByRole("button", { name: "Draft a reply" }));
  await waitFor(() => assert.equal(window.location.pathname, "/messages/s_suggestion"));
  await waitFor(() => {
    const draft = screen.getByRole<HTMLTextAreaElement>("textbox", { name: "Message" });
    assert.match(draft.value, /^Continue with this next step:\s+Verify the rollout\.$/);
  });
  assert.ok(!net.seen.some((request) => request.method === "POST"));
});
