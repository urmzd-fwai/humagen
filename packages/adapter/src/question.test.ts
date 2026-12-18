import assert from "node:assert/strict";
import { test } from "node:test";
import { ActionId, type UiAction } from "@humagen/core";
import { follow } from "./fold.ts";
import { fromServer, toRequest } from "./mail.ts";
import { answerOfAction, interruptOf, recordedApproval } from "./question.ts";
import { type Run, type RunEvent, turnOf } from "./run.ts";

let seq = 0;
const ev = (type: string, data: unknown = {}): RunEvent => {
  const n = ++seq;
  return {
    id: `e${n}`,
    source: "humagen:acme",
    type,
    channel: "humagen://acme",
    time: "2026-10-14T00:00:00Z",
    hops: 0,
    tenant: "acme",
    run: "r1",
    seq: n,
    agent: "lead",
    version: "1.0.0",
    data,
  } as RunEvent;
};

const at = "2026-10-14T00:01:00Z";
const questions = {
  approval: {
    id: "q-a",
    kind: "approval",
    agent: "lead",
    prompt: "Allow lead to call file_write?",
    tool: { name: "file_write", call_id: "call-1", arguments: { path: "plan.md" } },
    expires_at: "2026-10-15T00:00:00Z",
  },
  choice: { id: "q-c", kind: "choice", agent: "lead", prompt: "Which colour?", options: ["red", "blue"] },
  reply: { id: "q-r", kind: "reply", agent: "lead", prompt: "What is the ticket?" },
} as const;

// What the platform records for each kind, and what the run resumes with.
const answers = {
  approval: { answer: { question_id: "q-a", decision: "approve", by: "olu", at }, outcome: { action: "approve", by: "olu", at } },
  choice: { answer: { question_id: "q-c", choice: "blue", by: "olu", at }, outcome: { action: "choose", by: "olu", at, note: "blue" } },
  reply: { answer: { question_id: "q-r", text: "OPS-42", by: "olu", at }, outcome: { action: "reply", by: "olu", at, note: "OPS-42" } },
} as const;

const part = (kind: keyof typeof questions, outcome?: unknown) =>
  fromServer({
    id: "m-1",
    kind: kind === "approval" ? "approval" : "clarification",
    subject: "lead asks",
    from: { kind: "agent", name: "lead" },
    at: "2026-10-14T00:00:00Z",
    updated_at: "2026-10-14T00:00:00Z",
    severity: "info",
    state: outcome ? "resolved" : "open",
    unread: true,
    source: { run: "r1" },
    parts: [
      {
        id: "p1",
        type: kind,
        state: outcome ? "resolved" : "open",
        actions: outcome ? [] : kind === "approval" ? ["approve", "deny"] : kind === "choice" ? ["choose"] : ["reply"],
        question: { ...questions[kind], run: "r1" },
        ...(outcome ? { outcome } : {}),
      },
    ],
  });

for (const kind of ["approval", "choice", "reply"] as const) {
  test(`a ${kind} question waits on the run, and its answer settles it in place`, () => {
    const f = follow({ id: "r1", agent: "lead" });
    for (const e of [ev("run.accepted.v1"), ev("run.started.v1", { attempt: 1 })]) f.apply(e);
    if (kind === "approval") f.apply(ev("run.delta.tool.call.v1", { id: "call-1", name: "file_write", phase: "requested" }));
    let turn = f.apply(ev("run.parked.v1", { reason: "waiting on a person", question: questions[kind] }));
    assert.equal(turn.status, "waiting");
    assert.equal(turn.activity, "waiting");
    assert.equal(turn.interrupts.length, 1);
    assert.deepEqual(turn.interrupts[0], interruptOf(questions[kind]));
    if (kind === "approval") {
      const call = turn.tasks.find((t) => t.id === "call-1");
      assert.equal(call?.status, "waiting", "the held call reads waiting, not running");
    }

    turn = f.apply(ev("run.resumed.v1", { attempt: 2, answer: answers[kind].answer }));
    assert.notEqual(turn.status, "waiting");
    const settled = turn.interrupts[0];
    if (settled?.type === "approval") assert.deepEqual(settled.decision, { kind: "approved", by: "olu", at });
    else if (kind === "choice") assert.deepEqual(settled?.answer, { kind: "answered", by: "olu", at, optionIds: ["blue"] });
    else assert.deepEqual(settled?.answer, { kind: "answered", by: "olu", at, optionIds: [], other: "OPS-42" });
  });

  test(`a ${kind} question reads the same on the run and in the inbox`, () => {
    // Open: the inbox part carries the run's own card.
    const open = part(kind).parts[0];
    const card = interruptOf(questions[kind]);
    if (open?.type === "approval") assert.deepEqual(open.approval, card);
    else if (open?.type === "choice") assert.deepEqual(open.clarification, card);
    else assert.equal(open?.type === "reply" && open.prompt, questions.reply.prompt);
    // Settled: the run's resumed event and the inbox's outcome say the same.
    const f = follow({ id: "r1", agent: "lead" });
    f.apply(ev("run.parked.v1", { question: questions[kind] }));
    const onRun = f.apply(ev("run.resumed.v1", { answer: answers[kind].answer })).interrupts[0];
    const inMail = part(kind, answers[kind].outcome).parts[0];
    if (inMail?.type === "approval") assert.deepEqual(inMail.approval, onRun);
    else if (inMail?.type === "choice") assert.deepEqual(inMail.clarification, onRun);
    else assert.deepEqual(inMail?.type === "reply" && inMail.resolution, { outcome: "replied", by: "olu", at, detail: "OPS-42" });
  });
}

test("a batch of waiting calls parks once on every question, and one resume settles them all", () => {
  const f = follow({ id: "r1", agent: "lead" });
  for (const e of [ev("run.accepted.v1"), ev("run.started.v1", { attempt: 1 })]) f.apply(e);
  f.apply(ev("run.delta.tool.call.v1", { id: "call-1", name: "file_write", phase: "requested" }));
  const all = [questions.choice, questions.reply, questions.approval];
  let turn = f.apply(ev("run.parked.v1", { reason: "waiting on a person", question: all[0], questions: all }));
  assert.equal(turn.status, "waiting");
  assert.deepEqual(
    turn.interrupts,
    all.map((q) => interruptOf(q)),
    "every question of the batch is shown, in the order the calls asked them",
  );
  assert.equal(turn.tasks.find((t) => t.id === "call-1")?.status, "waiting");

  const given = [answers.choice.answer, answers.reply.answer, answers.approval.answer];
  turn = f.apply(ev("run.resumed.v1", { attempt: 2, answer: given[0], answers: given }));
  assert.notEqual(turn.status, "waiting");
  assert.equal(turn.interrupts.length, 3);
  const [choice, reply, approval] = turn.interrupts;
  assert.deepEqual(choice?.type === "clarification" && choice.answer, { kind: "answered", by: "olu", at, optionIds: ["blue"] });
  assert.deepEqual(reply?.type === "clarification" && reply.answer, { kind: "answered", by: "olu", at, optionIds: [], other: "OPS-42" });
  assert.deepEqual(approval?.type === "approval" && approval.decision, { kind: "approved", by: "olu", at });
});

test("a parked run's record shows every question it waits on to a reader who missed the park", () => {
  const all = [questions.choice, questions.approval];
  const base = { id: "r1", agent: "lead", text: "Go", calls: 0, created_at: at, updated_at: at };
  const batch = turnOf({ ...base, status: "parked", question: all[0], questions: all } as unknown as Run);
  assert.deepEqual(batch.interrupts, all.map((q) => interruptOf(q)));
  const one = turnOf({ ...base, status: "parked", question: questions.choice } as unknown as Run);
  assert.deepEqual(one.interrupts, [interruptOf(questions.choice)]);
});

test("a click on a question asks for the answer it means, on the run and in the inbox", () => {
  const click = (id: UiAction["id"], turnId: string, target: string, extra: Partial<UiAction["payload"]> = {}): UiAction => ({
    id,
    payload: { turnId, target, ...extra },
  });
  assert.deepEqual(answerOfAction(click(ActionId.approve, "r1", "q-a")), { run: "r1", question: "q-a", body: { action: "approve" } });
  assert.deepEqual(answerOfAction(click(ActionId.deny, "r1", "q-a")), { run: "r1", question: "q-a", body: { action: "deny" } });
  // A Decline may carry what to do instead, which the agent reads with the denial; blank words carry none.
  assert.deepEqual(answerOfAction(click(ActionId.deny, "r1", "q-a", { text: " Draft it in the doc instead " })), {
    run: "r1",
    question: "q-a",
    body: { action: "deny", note: "Draft it in the doc instead" },
  });
  assert.deepEqual(answerOfAction(click(ActionId.deny, "r1", "q-a", { text: "  " })), { run: "r1", question: "q-a", body: { action: "deny" } });
  assert.deepEqual(answerOfAction(click(ActionId.clarify, "r1", "q-c", { option: "red" })), {
    run: "r1",
    question: "q-c",
    body: { action: "choose", choice: "red" },
  });
  assert.deepEqual(answerOfAction(click(ActionId.clarifyOther, "r1", "q-r", { text: " OPS-42 " })), {
    run: "r1",
    question: "q-r",
    body: { action: "reply", text: "OPS-42" },
  });
  assert.equal(answerOfAction(click(ActionId.clarifyOther, "r1", "q-r")), null, "a reply with no words is not an answer");
  assert.equal(answerOfAction(click(ActionId.ask, "r1", "q-a", { text: "why?" })), null);

  const approval = part("approval");
  assert.deepEqual(toRequest(approval, click(ActionId.approve, "m-1", "q-a")), { call: "resolve", partId: "p1", action: "approve", values: undefined });
  assert.deepEqual(toRequest(approval, click(ActionId.deny, "m-1", "q-a")), { call: "resolve", partId: "p1", action: "deny", values: undefined });
  assert.deepEqual(toRequest(part("choice"), click(ActionId.clarify, "m-1", "q-c", { option: "blue" })), {
    call: "resolve",
    partId: "p1",
    action: "choose",
    values: { choice: "blue" },
  });
  assert.deepEqual(toRequest(part("reply"), click(ActionId.reply, "m-1", "p1", { text: "OPS-42" })), {
    call: "resolve",
    partId: "p1",
    action: "reply",
    values: { text: "OPS-42" },
  });
  // What the reader may do comes from the platform, in humagen's ids.
  assert.deepEqual(approval.parts[0]?.allowed, [ActionId.approve, ActionId.deny]);
  assert.deepEqual(part("choice").parts[0]?.allowed, [ActionId.clarify]);
});

test("a question nobody answered, or whose run was stopped, says so", () => {
  const expired = part("approval", { action: "expired", by: "system", at, note: "Nobody answered in time, so it was denied" }).parts[0];
  assert.deepEqual(expired?.type === "approval" && expired.approval.decision, { kind: "expired", at });
  const f = follow({ id: "r1", agent: "lead" });
  f.apply(ev("run.parked.v1", { question: questions.choice }));
  const stopped = f.apply(ev("run.stopped.v1", { reason: "Stopped by ada", by: "ada" }));
  const i = stopped.interrupts[0];
  assert.deepEqual(i?.type === "clarification" && i.answer.kind === "cancelled" && i.answer.note, "The run was stopped");
  const g = follow({ id: "r1", agent: "lead" });
  g.apply(ev("run.parked.v1", { question: questions.choice }));
  const late = g.apply(ev("run.resumed.v1", { answer: { question_id: "q-c", choice: "blue", expired: true, at } })).interrupts[0];
  assert.deepEqual(late?.type === "clarification" && late.answer, {
    kind: "expired",
    at,
    note: "Nobody answered in time, so it went with blue",
  });
  // A run that ended without an answer closes its question in the inbox.
  const closed = part("choice", { action: "closed", by: "system", at, note: "The run ended without an answer" }).parts[0];
  assert.deepEqual(closed?.type === "choice" && closed.clarification.answer, {
    kind: "cancelled",
    at,
    note: "The run ended without an answer",
  });
});

// The platform keeps who answered by subject, which can hold an address, and
// sends what they are called beside it. Both the run and the inbox show the
// name, and never the subject.
test("whoever answered is shown by name, on the run and in the inbox, never by subject", () => {
  const subject = "tailscale:olu@example.com";
  const f = follow({ id: "r1", agent: "lead" });
  f.apply(ev("run.parked.v1", { question: questions.choice }));
  const onRun = f.apply(ev("run.resumed.v1", { answer: { ...answers.choice.answer, by: subject, by_name: "Olu Ade" } })).interrupts[0];
  assert.equal(onRun?.type === "clarification" && onRun.answer.kind === "answered" && onRun.answer.by, "Olu Ade");
  const inMail = part("choice", { ...answers.choice.outcome, by: subject, by_name: "Olu Ade" }).parts[0];
  assert.deepEqual(inMail?.type === "choice" && inMail.clarification, onRun);
  const replied = part("reply", { ...answers.reply.outcome, by: subject, by_name: "Olu Ade" }).parts[0];
  assert.equal(replied?.type === "reply" && replied.resolution?.by, "Olu Ade");
  // The system is still nobody, whatever it is called.
  const closed = part("reply", { action: "closed", by: "system", by_name: "system", at }).parts[0];
  assert.equal(closed?.type === "reply" && closed.resolution?.by, "");
});

test("a call the approval agent decided says so on the run, with its reason, as the inbox does", () => {
  for (const [decision, note, said] of [
    ["approve", "Allowed by the approval agent: Ana asked for the plan.", "allow"],
    ["deny", "Denied by the approval agent: Nobody asked to write files.", "deny"],
  ] as const) {
    const f = follow({ id: "r1", agent: "lead" });
    f.apply(ev("run.parked.v1", { question: questions.approval }));
    const onRun = f.apply(
      ev("run.resumed.v1", { answer: { question_id: "q-a", decision, note, by: "ana", by_name: "Ana", at } }),
    ).interrupts[0];
    const judgement = { decision: said, reason: note.slice(note.indexOf(": ") + 2) };
    assert.ok(onRun?.type === "approval");
    assert.deepEqual(onRun.judgement, judgement);
    // An inbox part settled the same way reads the same.
    const inMail = part("approval", { action: decision, by: "ana", by_name: "Ana", at, note }).parts[0];
    assert.deepEqual(inMail?.type === "approval" && inMail.approval, onRun);
  }
  // A person's own note is theirs, never read as the agent's.
  const own = follow({ id: "r1", agent: "lead" });
  own.apply(ev("run.parked.v1", { question: questions.approval }));
  const mine = own.apply(
    ev("run.resumed.v1", { answer: { question_id: "q-a", decision: "deny", note: "Not on a Friday.", by: "ana", at } }),
  ).interrupts[0];
  assert.ok(mine?.type === "approval" && mine.judgement === undefined && mine.decision.kind === "denied");
  assert.equal(mine.decision.kind === "denied" && mine.decision.reason, "Not on a Friday.");
});

// A run the platform held at a limit: the hold on the run's stream and the
// budget part in the inbox are one approval card, which grants or stops.
const budgetHold = {
  id: "q-b",
  kind: "hold",
  agent: "lead",
  prompt: "lead is held: the workspace has reached its limit of spend a day. Grant this run $0.01 more, or stop it.",
  hold: {
    id: "budget.abc.0",
    topic: "budget",
    data: { scope: { kind: "tenant" }, limit: "spend", period: "day", version: 1, used: 9000, max: 5000, grant: 10000 },
  },
};

test("a budget hold reads as one grant-or-stop card on the run and in the inbox", () => {
  const card = interruptOf(budgetHold);
  assert.ok(card?.type === "approval");
  assert.deepEqual(card.budget, { scope: "the workspace", limit: "spend", used: "$0.00", max: "$0.00", grant: "$0.01" });
  assert.equal(card.tool, "");

  const mail = fromServer({
    id: "m-b",
    kind: "approval",
    subject: "lead is held at the spend limit of the workspace",
    from: { kind: "system", name: "Limits" },
    at,
    updated_at: at,
    severity: "warning",
    state: "open",
    unread: true,
    source: { run: "r1" },
    parts: [
      {
        id: "p1",
        type: "approval",
        state: "open",
        actions: ["approve", "deny"],
        question: {
          run: "r1",
          id: "q-b",
          kind: "budget",
          prompt: budgetHold.prompt,
          default: "deny",
          budget: { scope_kind: "tenant", limit: "spend", period: "day", version: 1, used: 9000, max: 5000, grant: 10000 },
        },
      },
    ],
  });
  const part = mail.parts[0];
  assert.ok(part?.type === "approval");
  assert.deepEqual(part.approval, card);

  const tokens = interruptOf({
    ...budgetHold,
    hold: { ...budgetHold.hold, data: { scope: { kind: "project", name: "Launch" }, limit: "tokens", used: 1200, max: 1000, granted: 500, grant: 500 } },
  });
  assert.ok(tokens?.type === "approval");
  assert.deepEqual(tokens.budget, {
    scope: "project Launch",
    limit: "tokens",
    used: "1,200 tokens",
    max: "1,000 tokens",
    grant: "500 tokens",
    granted: "500 tokens",
  });
  assert.equal(interruptOf({ ...budgetHold, hold: { id: "h", topic: "other" } }), null, "a hold of another topic is no card");
});

test("only the requested approval's recorded outcome settles its card", () => {
  const question = questions.approval;
  const message = { parts: [{ question, outcome: { action: "deny", by: "p1", by_name: "Pat", at } }] };
  const receipt = recordedApproval(message, question.id);
  assert.deepEqual(receipt?.type === "approval" && receipt.decision, { kind: "denied", by: "Pat", at });
  assert.equal(recordedApproval(message, "other"), null);
  assert.equal(recordedApproval({ parts: [{ question }] }, question.id), null);
  assert.equal(recordedApproval({ parts: [{ question, outcome: { action: "unknown" } }] }, question.id), null);
});
