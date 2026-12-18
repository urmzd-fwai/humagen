import assert from "node:assert/strict";
import { test } from "node:test";
import type { BatchAnswerRequest, WireBatchAnswer } from "@humagen/adapter/question";
import { defaultCopy } from "@humagen/components";
import { ActionId, type Approval, emptyTurn, reduce, type Turn } from "@humagen/core";
import { answeredIn, noteAnswered, withAnswered } from "./answered.ts";
import { answerBatch } from "./batchAnswers.ts";

const write = (id: string, path: string) => ({
  id,
  kind: "approval",
  prompt: "Allow writer to use file_write?",
  tool: { name: "file_write", arguments: { path, content: "x" } },
});
const questions = [write("q-a", "a.md"), write("q-b", "b.md"), write("q-c", "c.md")];
const message = (q: ReturnType<typeof write>, by: string) => ({
  parts: [
    {
      id: "p",
      type: "approval",
      question: q,
      outcome: { action: "approve", by, by_name: by, at: "2026-11-30T00:00:00Z" },
    },
  ],
});
const pending = (id: string): Approval => ({
  type: "approval",
  id,
  summary: id,
  tool: "file_write",
  decision: { kind: "pending" },
});

test("a batch sends only the calls its action carries, and says which did not go through", async () => {
  const sent: BatchAnswerRequest[] = [];
  const said = await answerBatch(
    {
      id: ActionId.approveAll,
      payload: { turnId: "r1", target: "batch:r1", selection: ["q-a", "q-b"] },
    },
    () => questions,
    async (req) => {
      sent.push(req);
      const answers: WireBatchAnswer[] = [
        { question: "q-a", status: "answered", message: message(questions[0] as never, "Olu") },
        {
          question: "q-b",
          status: "refused",
          reason: "Ada asked for this work, so someone else must approve its calls",
        },
      ];
      return { answers };
    },
  );
  assert.deepEqual(sent, [{ run: "r1", body: { action: "approve", questions: ["q-a", "q-b"] } }]);
  assert.ok(said?.startsWith(defaultCopy.batchAnswers.approved(1, 2)), said ?? "");
  assert.match(said ?? "", /someone else must approve/);
  // Calls of one tool share a summary: the refused one is named by its values too.
  assert.match(said ?? "", /file_write \(path: b\.md, content: x\)/);

  // The answered call is drawn as recorded; the refused one, and the one
  // the batch did not carry, still wait.
  let turn: Turn = emptyTurn("r1", { name: "writer" });
  for (const id of ["q-a", "q-b", "q-c"])
    turn = reduce(turn, { type: "interrupt.raised", interrupt: pending(id) });
  const drawn = withAnswered(turn, [
    { ...pending("q-a"), decision: { kind: "approved", by: "Olu", at: "t" } },
  ]);
  const kinds = drawn.interrupts.map((i) => (i.type === "approval" ? i.decision.kind : ""));
  assert.deepEqual(kinds, ["approved", "pending", "pending"]);
});

test("a batch that carries nothing sends nothing", async () => {
  let called = false;
  const said = await answerBatch(
    { id: ActionId.approveSelected, payload: { turnId: "r1", target: "batch:r1", selection: [] } },
    () => questions,
    async () => {
      called = true;
      return { answers: [] };
    },
  );
  assert.equal(called, false);
  assert.equal(said, null);
  assert.equal(answeredIn("r1").note, defaultCopy.batchAnswers.noneChosen);
});

test("what the stream already settled is not drawn over", () => {
  noteAnswered("r2", []);
  let turn: Turn = emptyTurn("r2", { name: "writer" });
  turn = reduce(turn, {
    type: "interrupt.raised",
    interrupt: { ...pending("q-a"), decision: { kind: "denied", by: "Pat", at: "t" } },
  });
  const drawn = withAnswered(turn, [
    { ...pending("q-a"), decision: { kind: "approved", by: "Olu", at: "t" } },
  ]);
  assert.equal(drawn, turn);
});

test("a batch whose calls all ended approved is a quiet note on the run, not a problem", async () => {
  const said = await answerBatch(
    {
      id: ActionId.approveAll,
      payload: { turnId: "r3", target: "batch:r3", selection: ["q-a", "q-b"] },
    },
    () => questions,
    async () => ({
      answers: [
        { question: "q-a", status: "answered", message: message(questions[0] as never, "Olu") },
        { question: "q-b", status: "settled", message: message(questions[1] as never, "Pat") },
      ],
    }),
  );
  assert.equal(said, null, "nothing for the problem line");
  const { note, recorded } = answeredIn("r3");
  assert.equal(
    note,
    `${defaultCopy.batchAnswers.approved(1, 2)} ${defaultCopy.batchAnswers.settled("file_write (path: b.md, content: x)", defaultCopy.batchAnswers.approvedBy("Pat"))}`,
  );
  assert.deepEqual(
    recorded.map((i) => i.id),
    ["q-a", "q-b"],
  );
});

test("a late inbox response cannot reopen a finished turn", () => {
  const waiting = reduce(emptyTurn("late", { name: "writer" }), {
    type: "interrupt.raised",
    interrupt: pending("q-a"),
  });
  const done = reduce(waiting, { type: "turn.completed" });
  assert.equal(
    withAnswered(done, [{ ...pending("q-a"), decision: { kind: "approved", by: "Ana", at: "t" } }]),
    done,
  );
});
