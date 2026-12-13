import assert from "node:assert/strict";
import { afterEach, test } from "node:test";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { useState } from "react";
import type { Run } from "./adapter.ts";
import type { Revision } from "./api.ts";
import { Chat } from "./Chat.tsx";
import { stubEventSource, stubFetch } from "./dom.ts";
import { ThreadRoom } from "./pages.ts";
import { forgetStarted } from "./started.ts";

/*
 * Send on Home opens the conversation it started: the conversation's code is
 * read as the person turns to the bar, and the conversation's first frame is
 * the session as the post answered it, with no loading state and no read.
 */

const at = "2026-12-02T09:00:00Z";
const ID = "s_0123456789abcdef";
const agents: Revision[] = [
  {
    rev: 1,
    spec: {
      name: "lead",
      description: "",
      provider: "offline",
      model: "offline",
      system_prompt: "",
    },
    created_at: at,
    created_by: "ada",
    hash: "lead",
  },
];
const workspace = {
  version: 1,
  enable: ["*"],
  available: { all: true, names: [] },
  offers: [{ agent: "*", from: "~" }],
  homes: [],
  default_resolved: { agent: "lead", from: "project:~" },
};

const thread = {
  id: ID,
  project: "",
  channel: "general",
  title: "Plan the launch",
  visibility: "private",
  participants: [],
  session: { agent: "lead", parent: "console://tab" },
  version: 1,
  created_by: "ada",
  created_at: at,
  updated_at: at,
};
const run: Run = {
  id: "r1",
  tag_id: "api-r-1",
  tenant: "acme",
  agent: "lead",
  rev: 1,
  origin: "api",
  text: "Plan the launch",
  root: "r1",
  depth: 0,
  thread: ID,
  lease: 0,
  granted: 0,
  calls: 0,
  status: "running",
  created_at: at,
  updated_at: at,
};
/** The session as `POST /api/v1/sessions` answers: the person's message and the run answering it. */
const session = (text: string) => ({
  id: ID,
  agent: "lead",
  parent: "console://tab",
  project: "",
  title: text,
  status: "working",
  updated_at: at,
  thread,
  children: [],
  links: [],
  people: [],
  cursor: "cursor",
  messages: [
    {
      id: "m-1",
      session: ID,
      author: { kind: "person", name: "Ada" },
      status: "done",
      parts: [{ type: "text", text }],
      at,
      message: {
        id: "m-1",
        thread: ID,
        by: "ada",
        name: "Ada",
        text,
        mentions: [],
        via: "console",
        at,
      },
    },
    {
      id: run.id,
      session: ID,
      author: { kind: "agent", name: "lead" },
      status: "working",
      parts: [],
      at,
      run,
    },
  ],
});

let net: ReturnType<typeof stubFetch> | undefined;
let restore: (() => void)[] = [];
afterEach(() => {
  cleanup();
  net?.restore();
  net = undefined;
  for (const undo of restore) undo();
  restore = [];
  forgetStarted();
});

/** Home, opening the conversation its first message starts at its own key, as App does. */
function Host({ tick = 0, away = false }: { tick?: number; away?: boolean }) {
  const [open, setOpen] = useState<string | null>(null);
  const noop = () => {};
  // Another page, such as Agents: the conversation is gone until Back.
  if (away) return null;
  return (
    <Chat
      key={open ?? "new"}
      threadId={open}
      me="ada"
      handle="ada"
      summary={undefined}
      tick={tick}
      agents={agents}
      homes={{}}
      projects={[]}
      canRun
      canCreateProject={false}
      greeting="Good morning"
      onThread={setOpen}
      onChanged={noop}
      onProjectCreated={noop}
    />
  );
}

function serve(routes: Parameters<typeof stubFetch>[0] = {}) {
  restore.push(stubEventSource());
  net = stubFetch({
    "GET /api/v1/projects/~/agents": () => workspace,
    "GET /api/v1/skills": () => ({ skills: [] }),
    "GET /api/v1/mentions": () => ({ kinds: [] }),
    "GET /api/v1/people": () => ({ people: [] }),
    "POST /api/v1/sessions": (body) => session((body as { text: string }).text),
    [`GET /api/v1/sessions/${ID}`]: () => session("Plan the launch"),
    ...routes,
  });
  return net;
}

const box = () => screen.getByLabelText("Message", { selector: "textarea" }) as HTMLTextAreaElement;
const sessionReads = () =>
  net?.seen.filter((s) => s.method === "GET" && s.path === `/api/v1/sessions/${ID}`).length ?? 0;

/** Counts reads of the conversation's code, in place of reading it. */
function countPreloads(): { count: () => number } {
  const real = ThreadRoom.preload;
  let n = 0;
  ThreadRoom.preload = () => {
    n++;
    return Promise.resolve();
  };
  restore.push(() => {
    ThreadRoom.preload = real;
  });
  return { count: () => n };
}

/** A person saving data: nothing is read ahead for them unless they are about to need it. */
function saveData() {
  const had = Object.getOwnPropertyDescriptor(navigator, "connection");
  Object.defineProperty(navigator, "connection", {
    value: { saveData: true, effectiveType: "4g" },
    configurable: true,
  });
  restore.push(() => {
    if (had) Object.defineProperty(navigator, "connection", had);
    else delete (navigator as { connection?: unknown }).connection;
  });
}

test("the conversation's code is read once as the person turns to Home's bar, even saving data, and once more at Send", async () => {
  saveData();
  const preloads = countPreloads();
  // The send fails, so Home stays, and Send can be pressed again.
  serve({ "POST /api/v1/sessions": () => new Response("{}", { status: 500 }) });
  render(<Host />);
  await waitFor(() => assert.equal(document.activeElement, box()));
  assert.equal(preloads.count(), 0, "the focus Home gives its bar is not the person's");

  fireEvent.pointerDown(box());
  assert.equal(preloads.count(), 1, "pressing in the bar reads it");
  fireEvent.blur(box());
  fireEvent.focus(box());
  for (const typed of ["P", "Pl", "Pla", "Plan", "Plan "])
    fireEvent.change(box(), { target: { value: typed } });
  assert.equal(preloads.count(), 1, "focusing again and each key read nothing more");

  // A read ahead that failed is tried again once, at Send.
  fireEvent.change(box(), { target: { value: "Plan the launch" } });
  await act(async () => {
    fireEvent.keyDown(box(), { key: "Enter" });
  });
  await waitFor(() => assert.equal(box().value, "Plan the launch"));
  assert.equal(preloads.count(), 2, "Send reads it once more");
  await act(async () => {
    fireEvent.keyDown(box(), { key: "Enter" });
  });
  await waitFor(() => assert.equal(net?.seen.filter((r) => r.method === "POST").length, 2));
  assert.equal(preloads.count(), 2, "a second Send does not read it again");
});

test("Send opens the conversation on the session the post answered: no loading state, and the session is not read again", async () => {
  serve();
  // The code was read as the person turned to the bar.
  await ThreadRoom.preload();
  const view = render(<Host />);
  // Anything drawn while the conversation loads would be seen here.
  let loading = false;
  const watch = new MutationObserver(() => {
    if (document.querySelector('[data-testid="skeleton"]')) loading = true;
  });
  watch.observe(document.body, { childList: true, subtree: true });
  restore.push(() => watch.disconnect());

  fireEvent.change(box(), { target: { value: "Plan the launch" } });
  await act(async () => {
    fireEvent.keyDown(box(), { key: "Enter" });
  });
  const said = await screen.findByLabelText(/^Message from/);
  assert.ok(said.textContent?.includes("Plan the launch"), "the person's message is there");
  assert.ok(
    document.querySelector(`[data-turn-id="${run.id}"]`),
    "the answer has its place in the same frame",
  );
  assert.equal(loading, false, "no loading state was drawn between Send and the conversation");
  await new Promise((r) => setTimeout(r, 60));
  assert.equal(sessionReads(), 0, "the session the post answered is not read again on arrival");

  // A refresh reads the session once, in its room, not a second time around it.
  view.rerender(<Host tick={1} />);
  await waitFor(() => assert.equal(sessionReads(), 1));
  await new Promise((r) => setTimeout(r, 60));
  assert.equal(sessionReads(), 1);
});

test("coming back to the conversation after its answer ended reads the session and shows it ended", async () => {
  let ended = false;
  serve({
    [`GET /api/v1/sessions/${ID}`]: () => {
      const s = session("Plan the launch");
      if (!ended) return s;
      return {
        ...s,
        status: "done",
        messages: s.messages.map((m) =>
          m.run
            ? {
                ...m,
                status: "done",
                run: { ...m.run, status: "completed", answer: "Launch planned." },
              }
            : m,
        ),
      };
    },
  });
  await ThreadRoom.preload();
  const view = render(<Host />);
  fireEvent.change(box(), { target: { value: "Plan the launch" } });
  await act(async () => {
    fireEvent.keyDown(box(), { key: "Enter" });
  });
  await screen.findByLabelText(/^Message from/);
  assert.ok(
    screen.queryAllByRole("button", { name: /^Stop/ }).length > 0,
    "the answer is under way",
  );
  assert.equal(sessionReads(), 0);

  // The answer ends while the person is on another page; then Back.
  ended = true;
  view.rerender(<Host away />);
  view.rerender(<Host />);
  await waitFor(() => assert.equal(sessionReads(), 1, "the session is read as it is now"));
  await waitFor(() => assert.equal(screen.queryAllByRole("button", { name: /^Stop/ }).length, 0));
});
