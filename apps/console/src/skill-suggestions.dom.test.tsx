import assert from "node:assert/strict";
import { afterEach, test } from "node:test";
import { defaultCopy } from "@humagen/components";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { stubFetch } from "./dom.ts";
import { asksForSkills, SkillSuggestions } from "./SkillSuggestions.tsx";

let net: ReturnType<typeof stubFetch> | undefined;
afterEach(() => {
  cleanup();
  net?.restore();
  net = undefined;
});

const copy = defaultCopy.threads;
const draft = "Look for leaked tokens in the login handler";
const secure = {
  name: "secure-review",
  description: "Checks secure-review",
  argument_hint: "",
  from: "",
};

test("a draft that names something, or is short, is not searched", () => {
  assert.equal(asksForSkills(draft), true);
  assert.equal(asksForSkills("hi there"), false);
  assert.equal(asksForSkills(`${draft} $sec`), false);
  assert.equal(asksForSkills(`${draft} @ops`), false);
  assert.equal(asksForSkills("/rev"), false);
});

test("the skills that may fit are offered, and picking one hands its name to the bar", async () => {
  const asked: { project?: string; thread?: string; visibility?: string; text?: string }[] = [];
  net = stubFetch({
    "POST /api/v1/skills/suggestions": (body) => {
      asked.push(body as { project?: string; thread?: string; visibility?: string; text?: string });
      return { enabled: true, skills: [secure] };
    },
  });
  const picked: string[] = [];
  render(
    <SkillSuggestions
      visibility="private"
      project=""
      draft={draft}
      onPick={(name) => picked.push(name)}
    />,
  );
  const pick = await screen.findByRole("button", { name: copy.pickSkill("secure-review") });
  assert.equal(pick.textContent, "$secure-review");
  assert.ok(screen.getByText(copy.skillsSuggested));
  assert.deepEqual(asked[0], { project: "~", visibility: "private", text: draft });
  fireEvent.click(pick);
  assert.deepEqual(picked, ["secure-review"]);
});

test("a person who has not turned suggestions on is asked once and shown nothing", async () => {
  let asked = 0;
  net = stubFetch({
    "POST /api/v1/skills/suggestions": () => {
      asked++;
      return { enabled: false, skills: [] };
    },
  });
  const { container, rerender } = render(
    <SkillSuggestions visibility="private" project="Field" draft={draft} onPick={() => {}} />,
  );
  await waitFor(() => assert.equal(asked, 1));
  rerender(
    <SkillSuggestions
      visibility="private"
      project="Field"
      draft={`${draft} again`}
      onPick={() => {}}
    />,
  );
  await new Promise((resolve) => setTimeout(resolve, 600));
  assert.equal(asked, 1);
  assert.equal(container.textContent, "");
});

test("a failed read shows nothing", async () => {
  net = stubFetch({
    "POST /api/v1/skills/suggestions": () => new Response("{}", { status: 500 }),
  });
  const { container } = render(
    <SkillSuggestions visibility="private" project="" draft={draft} onPick={() => {}} />,
  );
  await new Promise((resolve) => setTimeout(resolve, 600));
  assert.equal(container.textContent, "");
});

test("a draft in a conversation names the conversation, and not how a new one starts", async () => {
  const asked: unknown[] = [];
  net = stubFetch({
    "POST /api/v1/skills/suggestions": (body) => {
      asked.push(body);
      return { enabled: true, skills: [secure] };
    },
  });
  render(
    <SkillSuggestions
      thread="s_1"
      visibility="private"
      project=""
      draft={draft}
      onPick={() => {}}
    />,
  );
  await screen.findByRole("button", { name: copy.pickSkill("secure-review") });
  assert.deepEqual(asked[0], { project: "~", thread: "s_1", text: draft });
});
