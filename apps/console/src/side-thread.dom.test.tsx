import assert from "node:assert/strict";
import { afterEach, test } from "node:test";
import { defaultCopy } from "@humagen/components";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import type { Thread } from "./api.ts";
import { stubFetch } from "./dom.ts";
import { BringBackResult, ForkContext } from "./ForkConversation.tsx";
import { offersSideThread, SideThreadSheet } from "./SideThread.tsx";

const words = defaultCopy.sideThread;
const at = "2026-12-01T12:00:00Z";
const session: Thread = {
  id: "s_00000000000000000000000000000001",
  project: "Field",
  channel: "general",
  title: "Renewal plan",
  visibility: "shared",
  participants: [
    { kind: "person", name: "ana", owner: true, at },
    { kind: "person", name: "bo", at },
  ],
  default: "lead",
  agents: ["lead"],
  session: { agent: "lead", parent: "console://x" },
  version: 2,
  created_by: "ana",
  created_at: at,
  updated_at: at,
};
const side: Thread = {
  ...session,
  id: "s_00000000000000000000000000000002",
  visibility: "private",
  participants: [{ kind: "person", name: "ana", owner: true, at }],
  session: { agent: "helper", parent: session.id, side: true },
  fork: {
    source_thread: session.id,
    through: "m-1",
    by: "ana",
    at,
    context: [{ kind: "person", by: "ana", text: "Plan", at }],
  },
};
let net: ReturnType<typeof stubFetch> | undefined;
afterEach(() => {
  cleanup();
  net?.restore();
  net = undefined;
});

test("a side thread is offered from a session others read, never from a side thread or one's own", () => {
  assert.equal(offersSideThread(session, "ana"), true);
  assert.equal(offersSideThread({ ...session, visibility: "private" }, "ana"), true);
  assert.equal(
    offersSideThread(
      { ...session, visibility: "private", participants: session.participants.slice(0, 1) },
      "ana",
    ),
    false,
  );
  assert.equal(offersSideThread(side, "ana"), false);
  assert.equal(offersSideThread({ ...session, session: undefined }, "ana"), false);
  assert.equal(offersSideThread({ ...session, read_only: true }, "ana"), false);
});

test("the sheet opens a side thread with the agent picked and the message written", async () => {
  let posted: unknown;
  let opened = "";
  net = stubFetch({
    "GET /api/v1/projects/Field/agents": () => ({
      available: { all: true, names: [] },
      homes: [],
      version: 1,
    }),
    "GET /api/v1/agents": () => ({
      agents: [{ spec: { name: "lead" } }, { spec: { name: "helper" } }],
    }),
    [`POST /api/v1/sessions/${session.id}/side`]: (body) => {
      posted = body;
      return { id: side.id, thread: side, messages: [] };
    },
  });
  render(
    <SideThreadSheet
      thread={session}
      onClose={() => {}}
      onOpened={(id) => {
        opened = id;
      }}
    />,
  );
  await screen.findByRole("option", { name: "helper" });
  const start = screen.getByRole("button", { name: words.start }) as HTMLButtonElement;
  assert.equal(start.disabled, true, "nothing is sent without a message");
  fireEvent.change(screen.getByLabelText(words.agent), { target: { value: "helper" } });
  fireEvent.change(screen.getByLabelText(words.message), { target: { value: "Between us?" } });
  fireEvent.click(start);
  await waitFor(() => assert.equal(opened, side.id));
  assert.deepEqual(posted, { text: "Between us?", agent: "helper" });
});

test("a side thread says it is the reader's own and leads back, and posts back in its own words", async () => {
  render(<ForkContext thread={side} />);
  assert.ok(screen.getByText(words.only));
  assert.ok(screen.getByText(words.seeded));
  cleanup();
  render(<ForkContext thread={{ ...side, fork: { ...side.fork!, cut: 3 } }} />);
  assert.ok(screen.getByText(`${words.seeded} ${words.cut(3)}`));
  assert.equal(
    screen.getByRole("link", { name: words.from }).getAttribute("href"),
    `/messages/${session.id}`,
  );
  cleanup();
  render(<ForkContext thread={{ ...side, session: { agent: "helper", parent: session.id } }} />);
  assert.equal(screen.queryByText(words.only), null);
  assert.ok(screen.getByText(defaultCopy.forking.context));
  cleanup();
  let posted: unknown;
  net = stubFetch({
    [`POST /api/v1/sessions/${side.id}/bring-back`]: (body) => {
      posted = body;
      return { id: "m-9", thread: session.id, text: "x" };
    },
  });
  let done = false;
  render(
    <BringBackResult
      thread={side}
      run="r1"
      text="PRIVATE-COMPUTER-OUTPUT"
      onClose={() => {}}
      onPosted={() => {
        done = true;
      }}
    />,
  );
  assert.ok(screen.getByText(words.postHint));
  const field = screen.getByRole("textbox") as HTMLTextAreaElement;
  assert.equal(field.value, "");
  assert.ok((screen.getByRole("button", { name: words.postBack }) as HTMLButtonElement).disabled);
  fireEvent.change(field, { target: { value: "The price holds." } });
  fireEvent.click(screen.getByRole("button", { name: words.postBack }));
  await waitFor(() => assert.ok(done));
  assert.deepEqual(posted, { run: "r1", text: "The price holds." });
});
