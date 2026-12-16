import assert from "node:assert/strict";
import { afterEach, test } from "node:test";
import { defaultCopy } from "@humagen/components";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import type { ThreadPage } from "./api.ts";
import { stubFetch } from "./dom.ts";
import { HandoffEvent, SessionHandoff, unansweredLine, WhoAnswersEvent } from "./WhoAnswers.tsx";

let net: ReturnType<typeof stubFetch> | undefined;
afterEach(() => {
  cleanup();
  net?.restore();
  net = undefined;
});

const words = defaultCopy.whoAnswers;
const agents = [{ name: "lead" }, { name: "helper" }];

test("handing off posts to the session and gives back the session as it now reads", async () => {
  const page: ThreadPage[] = [];
  net = stubFetch({
    "POST /api/v1/sessions/s_1/handoff": () => ({
      id: "s_1",
      agent: "helper",
      parent: "console://x",
      project: "",
      title: "t",
      status: "done",
      updated_at: "2026-12-01T00:00:00Z",
      conversation: {},
      thread: {
        id: "s_1",
        project: "",
        channel: "general",
        visibility: "private",
        participants: [],
      },
      messages: [],
      children: [],
      links: [],
      people: [],
      cursor: "",
      who_answers: { mode: "agent", chosen: false, default: "agent", router: true },
    }),
  });
  render(
    <SessionHandoff
      thread="s_1"
      agent="lead"
      agents={agents}
      onHandedOff={(next) => page.push(next)}
    />,
  );
  fireEvent.click(screen.getByText(words.handOff));
  assert.equal(screen.queryByRole("button", { name: "@lead" }), null);
  fireEvent.click(screen.getByRole("button", { name: "@helper" }));
  assert.equal(net.seen.length, 0);
  const to = screen.getByRole("button", { name: words.handOffTo("helper") });
  assert.equal(screen.queryByRole("button", { name: words.handOffTo("lead") }), null);
  assert.equal(to.textContent, words.handOffTo("helper"));
  fireEvent.click(to);
  await waitFor(() => assert.equal(page.length, 1));
  assert.equal(page[0]?.answers.agent, "helper");
  assert.deepEqual(net.seen.at(-1)?.body, { agent: "helper" });
});

test("a handoff in the transcript is one quiet line naming who handed it and to whom", () => {
  render(<HandoffEvent id="m-3" who="Ada" from="lead" to="helper" />);
  const note = screen.getByRole("note");
  assert.equal(note.textContent, words.handedOff("Ada", "lead", "helper"));
  assert.equal(note.getAttribute("data-handoff"), "helper");
});

test("a change of who answers is one quiet line in the transcript", () => {
  render(<WhoAnswersEvent id="m-4" who="Grace" from="agent" to="named" />);
  assert.equal(screen.getByRole("note").textContent, words.changed("Grace", "named"));
});

test("a message nothing answered because no agent was named says so", () => {
  assert.equal(unansweredLine({ unanswered: "named" }), words.unanswered);
  assert.equal(unansweredLine({}), "");
});
