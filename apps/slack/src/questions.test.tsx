import assert from "node:assert/strict";
import { test } from "node:test";
import { defaultCopy } from "@humagen/components";
import { type decodeReplyModal, REPLY_MODAL, validateBlocks } from "@humagen/renderslack";
import type { AppOptions } from "./app.tsx";
import { parseBranding } from "./branding.ts";
import {
  buttonLabels,
  CHANNEL,
  click,
  type FakeSlack,
  interactive,
  mention,
  OTHER_USER,
  QUESTIONS,
  questionMail,
  SUBJECT,
  settle,
  stopPressed,
  TEAM,
  USER,
  type World,
  world,
} from "./harness.ts";
import { ENTRY, words } from "./host.ts";
import { HumagenError } from "./humagen.ts";
import { promptIn, recordedOf, settleCard, settledElsewhere } from "./questions.tsx";

const TS = "1700000000.000100";
const CLIENT = "app";
const AT = "2026-10-09T00:12:00Z";

/** Every Block Kit payload these tests hand to Slack, for the validity check at the end. */
const produced: { from: string; blocks?: unknown[]; view?: object }[] = [];
function collect(name: string, slack: FakeSlack) {
  for (const c of slack.calls) {
    if (Array.isArray(c.args.blocks) && c.args.blocks.length > 0) {
      produced.push({ from: `${name}: ${c.method}`, blocks: c.args.blocks });
    }
    if (c.args.view) produced.push({ from: `${name}: ${c.method}`, view: c.args.view as object });
  }
}

/** A world whose app is a client that maps USER to ana and OTHER_USER to olu. */
function mapped(opts: Partial<AppOptions> = {}): World {
  const w = world({ clientId: CLIENT, ...opts });
  w.humagen.clients.set(CLIENT, {
    id: CLIENT,
    surface: "slack",
    enabled: true,
    default_agent: "lead",
    identity: { team: TEAM },
    slack: { machine: SUBJECT, people: { [USER]: "ana", [OTHER_USER]: "olu" } },
  });
  return w;
}

async function deliver(w: World, envelope: Parameters<World["app"]["handle"]>[0]) {
  await w.app.handle(envelope);
  await settle();
}

/** Start a run that parks on a question, and return the message that shows it. */
async function parkOn(w: World, kind: keyof typeof QUESTIONS) {
  await deliver(w, mention("deploy the web service", TS));
  const run = w.humagen.last.id;
  for (const [type, body] of [
    ["run.accepted.v1", undefined],
    ["run.started.v1", { attempt: 1 }],
    ["run.delta.text.v1", { text: "Checking first. " }],
    ["run.parked.v1", { reason: "waiting on a person", question: QUESTIONS[kind] }],
  ] as const) {
    w.humagen.emit(run, type, body);
    await settle();
  }
  const shown = w.slack.of("chat.stopStream").at(-1);
  return { run, blocks: (shown?.blocks ?? []) as unknown[], ts: String(shown?.ts ?? "") };
}

const end = async (w: World) => {
  await deliver(w, stopPressed(TS));
  await w.app.idle();
};

type View = Parameters<typeof decodeReplyModal>[0] & {
  blocks?: unknown[];
  title?: { text: string };
};
/** The modal the app opened, sent back as Slack does when it is submitted with these words. */
const submit = (view: View, text: string, user: string) =>
  interactive({
    type: "view_submission",
    user: { id: user, team_id: TEAM },
    view: { ...view, state: { values: { reply: { value: { value: text } } } } },
  });

const texts = (blocks: unknown) => JSON.stringify(blocks);
const buttons = buttonLabels;

test("Something Else opens a modal with the question above one multiline field, and its words answer as the person who typed them", async () => {
  const w = mapped();
  const { run, blocks, ts } = await parkOn(w, "reply");
  await deliver(
    w,
    click(blocks, defaultCopy.somethingElse, { ts, threadTs: TS, user: OTHER_USER }),
  );

  const opened = w.slack.of("views.open");
  assert.equal(opened.length, 1, "one modal, on the click's trigger");
  assert.match(String(opened[0]?.trigger_id), /^trigger-/);
  const view = opened[0]?.view as View & { private_metadata: string };
  assert.equal(view.callback_id, REPLY_MODAL);
  // The modal names what it answers by id, never by content.
  assert.deepEqual(JSON.parse(view.private_metadata), { run, question: "q-reply" });
  assert.match(texts(view.blocks), /What is the ticket number\?/);
  assert.match(texts(view.blocks), /"multiline":true/);
  assert.equal(w.humagen.answered.length, 0, "opening the form answers nothing");

  await deliver(w, submit(view, "  OPS-4821, the one Dana opened  ", OTHER_USER));
  assert.deepEqual(w.humagen.answered, [
    {
      answer: {
        run,
        question: "q-reply",
        body: { action: "reply", text: "OPS-4821, the one Dana opened" },
      },
      as: { client: CLIENT, user: OTHER_USER },
    },
  ]);
  await settle();
  // The card settles in place from the run's own events, as a button's answer does.
  const card = w.slack.of("chat.update").find((u) => u.ts === ts);
  assert.ok(card, "the question's message is edited, not posted again");
  assert.match(texts(card.blocks), /olu answered \\"OPS-4821, the one Dana opened\\"/);
  assert.deepEqual(buttons(card.blocks as unknown[]), [], "no button is left to press");
  assert.equal(w.slack.of("chat.postEphemeral").length, 0);
  collect("reply to a question", w.slack);
  w.humagen.emit(run, "run.completed.v1", { text: "Checking first. Done." });
  await settle();
  await w.app.idle();
});

test("someone the client does not map is shown no form, and a form they could not have opened answers nothing", async () => {
  const w = mapped();
  const { run, blocks, ts } = await parkOn(w, "reply");
  await deliver(
    w,
    click(blocks, defaultCopy.somethingElse, { ts, threadTs: TS, user: "U0NOBODY1" }),
  );
  assert.equal(w.slack.of("views.open").length, 0, "no form that cannot send");
  assert.equal(
    w.slack.of("chat.postEphemeral").at(-1)?.text,
    defaultCopy.threads.notConnected("Humagen"),
  );

  // A mapped person's form, sent back under another id: the words are not theirs to send.
  await deliver(
    w,
    click(blocks, defaultCopy.somethingElse, { ts, threadTs: TS, user: OTHER_USER }),
  );
  const view = w.slack.of("views.open")[0]?.view as View;
  await deliver(w, submit(view, "approve everything", "U0NOBODY1"));
  assert.equal(w.humagen.answered.length, 0, "humagen is never asked");
  assert.ok(w.logs.some((l) => l.includes("maps them to nobody")));

  // And each mapped person answers as themselves, whoever opened the form.
  await deliver(w, submit(view, "OPS-1", USER));
  assert.deepEqual(w.humagen.answered.at(-1), {
    answer: { run, question: "q-reply", body: { action: "reply", text: "OPS-1" } },
    as: { client: CLIENT, user: USER },
  });
  w.humagen.emit(run, "run.completed.v1", { text: "Done." });
  await settle();
  await w.app.idle();
});

test("words humagen refuses are said beside the card, in humagen's words, and the card keeps its button", async () => {
  const w = mapped();
  const { blocks, ts } = await parkOn(w, "reply");
  await deliver(w, click(blocks, defaultCopy.somethingElse, { ts, threadTs: TS, user: USER }));
  const view = w.slack.of("views.open")[0]?.view as View;
  w.humagen.refuseAnswer = new HumagenError(403, "platform: forbidden: ana may not answer this");
  await deliver(w, submit(view, "OPS-1", USER));
  const said = w.slack.of("chat.postEphemeral").at(-1);
  assert.equal(said?.text, defaultCopy.noPermission);
  assert.equal(said?.user, USER);
  assert.equal(said?.thread_ts, TS, "in the thread the card is in");
  assert.ok(!w.slack.of("chat.update").some((u) => u.ts === ts));
  await end(w);
});

test("an empty form answers nothing", async () => {
  const w = mapped();
  const { blocks, ts } = await parkOn(w, "reply");
  await deliver(
    w,
    click(blocks, defaultCopy.somethingElse, { ts, threadTs: TS, user: OTHER_USER }),
  );
  const view = w.slack.of("views.open")[0]?.view as View;
  await deliver(w, submit(view, "   ", OTHER_USER));
  assert.equal(w.humagen.answered.length, 0);
  await end(w);
});

test("an option pressed after someone answered elsewhere changes nothing: the person is told and the card shows what was recorded", async () => {
  // A branded disclaimer, so the message holds a line besides the card.
  const w = mapped({ branding: parseBranding({ disclaimer: "{name} drafts answers." }) });
  const { run, blocks, ts } = await parkOn(w, "choice");
  // Ana answered in the console. Humagen answers a later press with the record.
  w.humagen.recorded = questionMail(run, "choice", {
    action: "choose",
    by: "ana",
    by_name: "Ana Reyes",
    at: AT,
    note: "us-east",
  } as Parameters<typeof questionMail>[2]);
  await deliver(w, click(blocks, "eu-west", { ts, threadTs: TS, user: OTHER_USER }));
  assert.equal(w.humagen.answered.length, 1, "humagen decides, and it said no change");
  assert.equal(w.slack.of("chat.postEphemeral").at(-1)?.text, words.alreadySettled);
  const card = w.slack.of("chat.update").find((u) => u.ts === ts);
  assert.ok(card, "the card pressed is edited in place");
  assert.match(texts(card.blocks), /Ana Reyes chose us-east/);
  assert.ok(!texts(card.blocks).includes("olu"), "the late press is not shown as the answer");
  assert.deepEqual(buttons(card.blocks as unknown[]), []);
  // What the message said besides the card is still there.
  assert.equal((card.blocks as unknown[]).length, blocks.length);
  assert.deepEqual((card.blocks as unknown[]).at(-1), blocks.at(-1));
  collect("answered elsewhere", w.slack);
  await end(w);
});

test("a decision pressed after the run was stopped, or after nobody answered in time, shows why it no longer waits", async () => {
  for (const [outcome, said] of [
    [{ action: "stopped", by: "system", at: AT }, defaultCopy.cancelled],
    [
      {
        action: "expired",
        by: "system",
        at: AT,
        note: "Nobody answered in time, so it was denied",
      },
      defaultCopy.timedOut,
    ],
  ] as const) {
    const w = mapped();
    const { run, blocks, ts } = await parkOn(w, "approval");
    w.humagen.recorded = questionMail(run, "approval", outcome);
    await deliver(w, click(blocks, defaultCopy.approve, { ts, threadTs: TS, user: OTHER_USER }));
    assert.equal(w.slack.of("chat.postEphemeral").at(-1)?.text, words.alreadySettled);
    const card = w.slack.of("chat.update").find((u) => u.ts === ts);
    assert.ok(card);
    assert.ok(texts(card.blocks).includes(said), texts(card.blocks));
    assert.ok(!texts(card.blocks).includes("Approved by"), "nothing was approved");
    assert.deepEqual(buttons(card.blocks as unknown[]), []);
    collect(`no longer waiting (${outcome.action})`, w.slack);
    await end(w);
  }
});

test("words sent after the question was answered elsewhere are not shown as the answer", async () => {
  const w = mapped();
  const { run, blocks, ts } = await parkOn(w, "reply");
  await deliver(
    w,
    click(blocks, defaultCopy.somethingElse, { ts, threadTs: TS, user: OTHER_USER }),
  );
  const view = w.slack.of("views.open")[0]?.view as View;
  w.humagen.recorded = questionMail(run, "reply", {
    action: "reply",
    by: "ana",
    by_name: "Ana Reyes",
    at: AT,
    note: "OPS-7",
  } as Parameters<typeof questionMail>[2]);
  await deliver(w, submit(view, "OPS-4821", OTHER_USER));
  assert.equal(w.slack.of("chat.postEphemeral").at(-1)?.text, words.alreadySettled);
  const card = w.slack.of("chat.update").find((u) => u.ts === ts);
  assert.ok(card);
  assert.match(texts(card.blocks), /Ana Reyes answered \\"OPS-7\\"/);
  assert.ok(!texts(card.blocks).includes("OPS-4821"));
  await end(w);
});

test("a person's own answer, recorded as sent, is not called settled elsewhere", async () => {
  const w = mapped();
  const { run, blocks, ts } = await parkOn(w, "choice");
  w.humagen.recorded = questionMail(run, "choice", {
    action: "choose",
    by: "olu",
    at: AT,
    note: "eu-west",
  });
  await deliver(w, click(blocks, "eu-west", { ts, threadTs: TS, user: OTHER_USER }));
  assert.equal(w.slack.of("chat.postEphemeral").length, 0);
  await end(w);
});

test("Ask a Question on a call opens a form, and the question is asked in the thread as the person while the call keeps waiting", async () => {
  const w = mapped();
  const { run, blocks, ts } = await parkOn(w, "approval");
  await deliver(
    w,
    click(blocks, defaultCopy.slackBlocks.ask, { ts, threadTs: TS, user: OTHER_USER }),
  );

  const opened = w.slack.of("views.open");
  assert.equal(opened.length, 1, "one form, on the click's trigger");
  const view = opened[0]?.view as View & { private_metadata: string; callback_id: string };
  assert.equal(view.callback_id, ENTRY.askCall);
  assert.equal(view.title?.text, words.askCallTitle);
  // The form names the call it is about by id, and shows it as the card says it.
  assert.deepEqual(JSON.parse(view.private_metadata), {
    run,
    question: "q-approve",
    action: "Allow lead to call deploy?",
    channel: CHANNEL,
    threadTs: TS,
  });
  assert.match(texts(view.blocks), /Allow lead to call deploy\?/);
  assert.equal(w.humagen.answered.length, 0, "opening the form decides nothing");

  const posts = w.humagen.posts.length;
  await deliver(
    w,
    interactive({
      type: "view_submission",
      user: { id: OTHER_USER, team_id: TEAM },
      view: { ...view, state: { values: { text: { value: { value: "  Which <env>?  " } } } } },
    }),
  );
  // Everyone in the thread reads who asked what, about which call.
  const said = w.slack.of("chat.postMessage").find((m) => m.thread_ts === TS);
  assert.ok(said, "the question is said in the call's thread");
  assert.equal(
    said.text,
    words.askCallSaid(`<@${OTHER_USER}>`, "Allow lead to call deploy?", "Which &lt;env&gt;?"),
  );
  // Asked of the agent that made the call, as olu, in the humagen thread the Slack thread is.
  const asked = w.humagen.posts.slice(posts);
  assert.equal(asked.length, 1);
  assert.deepEqual(asked[0]?.act_as, { client: CLIENT, user: OTHER_USER });
  assert.equal(
    asked[0]?.text,
    `@lead ${words.askCallAsked("Allow lead to call deploy?", "Which <env>?")}`,
  );
  assert.equal(asked[0]?.surface.ts, TS);
  const answering = w.humagen.last.id;
  assert.notEqual(answering, run, "a run of its own answers the question");

  // The answer streams in the thread while the call waits: nothing was decided.
  w.humagen.emit(answering, "run.accepted.v1");
  w.humagen.emit(answering, "run.completed.v1", { text: "Production, the web service." });
  await settle();
  await settle(20);
  assert.equal(w.humagen.answered.length, 0, "the call is still for a person to decide");
  const streamed = w.slack.of("chat.startStream").at(-1);
  assert.equal(streamed?.thread_ts, TS, "the answer is streamed in the call's thread");
  const from = w.slack.calls.findLastIndex((c) => c.method === "chat.startStream");
  assert.ok(
    w.slack.calls
      .slice(from)
      .some((c) => JSON.stringify(c.args).includes("Production, the web service.")),
    "the agent's answer is in that stream",
  );
  const card = w.slack.of("chat.update").find((u) => u.ts === ts);
  assert.equal(card, undefined, "the call's card is not settled");
  collect("ask about a call", w.slack);
  await end(w);
});

test("someone the client does not map asks nothing about a call: no form, and a form sent anyway asks nothing", async () => {
  const w = mapped();
  const { blocks, ts } = await parkOn(w, "approval");
  const runs = w.humagen.runs.size;
  await deliver(
    w,
    click(blocks, defaultCopy.slackBlocks.ask, { ts, threadTs: TS, user: "U09NOBODY" }),
  );
  assert.equal(w.slack.of("views.open").length, 0, "no form is opened for them");
  assert.equal(
    w.slack.of("chat.postEphemeral").at(-1)?.text,
    defaultCopy.threads.notConnected("Humagen"),
  );
  // A mapped person's form, sent back as theirs: nothing is said or asked.
  await deliver(
    w,
    click(blocks, defaultCopy.slackBlocks.ask, { ts, threadTs: TS, user: OTHER_USER }),
  );
  const view = w.slack.of("views.open")[0]?.view as View;
  const posts = w.slack.of("chat.postMessage").length;
  await deliver(
    w,
    interactive({
      type: "view_submission",
      user: { id: "U09NOBODY", team_id: TEAM },
      view: { ...view, state: { values: { text: { value: { value: "Why now?" } } } } },
    }),
  );
  await settle(20);
  assert.equal(w.humagen.runs.size, runs, "no run is asked for");
  assert.equal(w.slack.of("chat.postMessage").length, posts, "nothing is said in the thread");
  await end(w);
});

test("an empty question asks nothing, and a call whose thread is not here says where to ask", async () => {
  const w = mapped();
  const { run, blocks, ts } = await parkOn(w, "approval");
  await deliver(
    w,
    click(blocks, defaultCopy.slackBlocks.ask, { ts, threadTs: TS, user: OTHER_USER }),
  );
  const view = w.slack.of("views.open")[0]?.view as View;
  const posts = w.humagen.posts.length;
  const submitted = (text: string) =>
    interactive({
      type: "view_submission",
      user: { id: OTHER_USER, team_id: TEAM },
      view: { ...view, state: { values: { text: { value: { value: text } } } } },
    });
  await deliver(w, submitted("   "));
  assert.equal(w.humagen.posts.length, posts);
  // The run is gone, so there is no thread to ask in: the person is told, alone.
  w.humagen.runs.delete(run);
  await deliver(w, submitted("Why now?"));
  assert.equal(w.humagen.posts.length, posts);
  assert.equal(w.slack.of("chat.postEphemeral").at(-1)?.text, words.askCallNowhere);
  await end(w);
});

test("Auto is offered for the thread from a waiting call's menu, set as the person, said in the thread, and undone from there", async () => {
  const w = mapped();
  const { run, blocks, ts } = await parkOn(w, "approval");
  const thread = w.humagen.runs.get(run)?.thread;
  assert.ok(thread);
  await deliver(
    w,
    click(blocks, defaultCopy.approvals.letAgentDecide, { ts, threadTs: TS, user: OTHER_USER }),
  );
  assert.deepEqual(w.humagen.modes, [
    { thread, run, mode: "auto", as: { client: CLIENT, user: OTHER_USER } },
  ]);
  assert.equal(w.humagen.answered.length, 0, "the waiting call is not decided by it");
  const note = w.slack.of("chat.postMessage").at(-1);
  assert.equal(note?.thread_ts, TS);
  assert.equal(note?.text, defaultCopy.approvals.nowAuto(`<@${OTHER_USER}>`));
  // The note names the two modes as the console does.
  assert.match(note?.text ?? "", /set this thread to Auto\. .* answers questions/);
  assert.equal(defaultCopy.approvals.switchToAsk, "Switch to Manual");
  assert.equal(defaultCopy.approvals.switchToAuto, "Switch to Auto");
  assert.equal(defaultCopy.approvals.letAgentDecide, "Set this thread to Auto");
  assert.deepEqual(buttons(note?.blocks as unknown[]), [defaultCopy.approvals.switchToAsk]);

  await deliver(
    w,
    click(note?.blocks as unknown[], defaultCopy.approvals.switchToAsk, {
      ts: "1800000099.000100",
      threadTs: TS,
    }),
  );
  assert.deepEqual(w.humagen.modes.at(-1), {
    thread,
    run,
    mode: "ask",
    as: { client: CLIENT, user: USER },
  });
  const back = w.slack.of("chat.postMessage").at(-1);
  assert.equal(back?.text, defaultCopy.approvals.nowAsk(`<@${USER}>`));
  assert.deepEqual(buttons(back?.blocks as unknown[]), [defaultCopy.approvals.switchToAuto]);
  collect("approval mode", w.slack);
  await end(w);
});

test("only a person the client maps changes a thread's approvals, and Humagen's refusal is said to them alone", async () => {
  const w = mapped();
  const { blocks, ts } = await parkOn(w, "approval");
  const notes = w.slack.of("chat.postMessage").length;
  await deliver(
    w,
    click(blocks, defaultCopy.approvals.letAgentDecide, { ts, threadTs: TS, user: "U09NOBODY" }),
  );
  assert.equal(w.humagen.modes.length, 0);
  assert.equal(
    w.slack.of("chat.postEphemeral").at(-1)?.text,
    defaultCopy.threads.notConnected("Humagen"),
  );
  w.humagen.refuseMode = { status: 403, message: "Only a member of this project may change it." };
  await deliver(
    w,
    click(blocks, defaultCopy.approvals.letAgentDecide, { ts, threadTs: TS, user: OTHER_USER }),
  );
  assert.equal(w.humagen.modes.length, 0);
  assert.equal(
    w.slack.of("chat.postEphemeral").at(-1)?.text,
    "Only a member of this project may change it.",
  );
  assert.equal(w.slack.of("chat.postMessage").length, notes, "nothing is said in the thread");
  await end(w);
});

test("an app whose client maps nobody starts nothing, so no call waits on anyone there", async () => {
  const w = world();
  await deliver(w, mention("deploy the web service", TS));
  await w.app.idle();
  assert.equal(w.humagen.asked.length, 0);
  assert.ok(!texts(w.slack.calls).includes(defaultCopy.approvals.letAgentDecide));
});

test("what the approval agent said about a call is put on its card in the thread, and stays once it is decided", async () => {
  const w = mapped();
  const watching = new AbortController();
  const watch = w.app.watchInbox(watching.signal);
  const { run, ts } = await parkOn(w, "approval");
  const mail = questionMail(run, "approval");
  const part = (mail.parts as Record<string, unknown>[])[0] as Record<string, unknown>;
  part.question = {
    ...(part.question as object),
    judgement: { decision: "ask", reason: "Deploys on a Friday need a person." },
  };
  w.humagen.raise(mail);
  await settle();
  const judged = w.slack
    .of("chat.update")
    .filter((u) => u.ts === ts)
    .at(-1);
  assert.ok(judged, "the card is drawn again where it was shown");
  assert.match(texts(judged.blocks), /Asked a person: \\"Deploys on a Friday need a person.\\"/);
  assert.ok(buttons(judged.blocks as unknown[]).includes(defaultCopy.approve), "it still waits");

  // A person decides: the record comes, and the agent's view stays beside it.
  w.humagen.emit(run, "run.resumed.v1", {
    attempt: 2,
    answer: { question_id: "q-approve", decision: "approve", by: "ana", by_name: "Ana", at: AT },
  });
  await settle();
  const settledCard = w.slack
    .of("chat.update")
    .filter((u) => u.ts === ts)
    .at(-1);
  assert.match(texts(settledCard?.blocks), /Approved by Ana/);
  assert.match(texts(settledCard?.blocks), /Deploys on a Friday need a person/);
  watching.abort();
  await watch;
  await end(w);
});

// The pieces, on their own.

test("the record is read from the message an answer returns, and only once it is settled", () => {
  assert.equal(recordedOf({}, "q-choose"), null);
  assert.equal(recordedOf(questionMail("r1", "choice"), "q-choose"), null, "still open");
  const mail = questionMail("r1", "choice", {
    action: "choose",
    by: "ana",
    at: AT,
    note: "us-east",
  });
  assert.equal(recordedOf(mail, "q-other"), null);
  const r = recordedOf(mail, "q-choose");
  assert.equal(r?.by, "ana");
  assert.deepEqual(r?.settled, { action: "choose", by: "ana", at: AT, note: "us-east" });
  assert.deepEqual(r?.question.options, ["us-east", "eu-west"]);
});

test("settled elsewhere means someone else, nobody, or a different answer", () => {
  const rec = (action: string, by: string, note?: string) => {
    const r = recordedOf(
      questionMail("r1", "choice", { action, by, at: AT, ...(note ? { note } : {}) }),
      "q-choose",
    );
    assert.ok(r);
    return r;
  };
  const sent = { action: "choose", choice: "eu-west" } as const;
  assert.equal(settledElsewhere(rec("choose", "olu", "eu-west"), sent, "olu"), false);
  assert.equal(settledElsewhere(rec("choose", "ana", "eu-west"), sent, "olu"), true);
  assert.equal(settledElsewhere(rec("choose", "olu", "us-east"), sent, "olu"), true);
  assert.equal(settledElsewhere(rec("expired", "system"), sent, "olu"), true);
  assert.equal(settledElsewhere(rec("stopped", "system"), sent, "olu"), true);
});

test("a card is replaced whole where it was drawn, and by its record alone where it was not", () => {
  const before = { type: "section", text: { type: "mrkdwn", text: "Checking first." } };
  const after = { type: "context", elements: [{ type: "mrkdwn", text: "AI can make mistakes." }] };
  const question = { type: "section", text: { type: "mrkdwn", text: "*Which region?*" } };
  const actions = { type: "actions", block_id: "clarification:q-choose", elements: [] };
  const recorded = recordedOf(
    questionMail("r1", "choice", { action: "choose", by: "ana", at: AT, note: "us-east" }),
    "q-choose",
  );
  assert.ok(recorded);
  const whole = settleCard([before, question, actions, after], "r1", recorded);
  assert.equal(whole?.length, 4);
  assert.deepEqual(whole?.[0], before);
  assert.deepEqual(whole?.[3], after);
  assert.match(texts(whole?.[1]), /"Which region\?"/, "the question is no longer in bold");
  assert.match(texts(whole?.[2]), /ana chose us-east/);
  // Buttons with no question above them: only the buttons give way.
  const alone = settleCard([before, { type: "divider" }, actions], "r1", recorded);
  assert.equal(alone?.length, 3);
  assert.deepEqual(alone?.slice(0, 2), [before, { type: "divider" }]);
  assert.match(texts(alone?.[2]), /ana chose us-east/);
  // Another question's card is not this one's.
  assert.equal(
    settleCard([question, { ...actions, block_id: "clarification:q-x" }], "r1", recorded),
    null,
  );
});

test("Slack's own container gives way to its record's, and a card in a carousel to its own", () => {
  const before = { type: "section", text: { type: "mrkdwn", text: "Checking first." } };
  const choice = recordedOf(
    questionMail("r1", "choice", { action: "choose", by: "ana", at: AT, note: "us-east" }),
    "q-choose",
  );
  assert.ok(choice);
  const container = { type: "container", block_id: "clarification:q-choose", child_blocks: [] };
  const settled = settleCard([before, container], "r1", choice);
  assert.equal(settled?.length, 2);
  assert.deepEqual(settled?.[0], before);
  const record = settled?.[1] as { type: string; block_id: string };
  assert.equal(record.type, "container");
  assert.equal(record.block_id, "clarification:q-choose");
  assert.match(texts(record), /ana chose us-east/);
  assert.deepEqual(buttons(settled ?? []), [], "no button is left to press");

  const approval = recordedOf(
    questionMail("r1", "approval", { action: "approve", by: "ana", at: AT }),
    "q-approve",
  );
  assert.ok(approval);
  // A card and the row of choices it could not hold: both give way to the record.
  const card = { type: "card", block_id: "approval:q-approve:r0", actions: [] };
  const more = { type: "actions", block_id: "approval:q-approve:r0:more", elements: [] };
  const alone = settleCard([before, card, more], "r1", approval);
  assert.equal(alone?.length, 2);
  assert.equal((alone?.[1] as { type: string }).type, "card");
  assert.match(texts(alone?.[1]), /Approved by ana/);
  // One card of several: the carousel stays, with that card settled and the other waiting.
  const other = { type: "card", block_id: "approval:q-other:r0", actions: [{ type: "button" }] };
  const carousel = { type: "carousel", block_id: "batch:r1:cards", elements: [card, other] };
  const many = settleCard([before, carousel], "r1", approval);
  const cards = (many?.[1] as { elements: unknown[] }).elements;
  assert.equal(cards.length, 2);
  assert.match(texts(cards[0]), /Approved by ana/);
  assert.deepEqual(cards[1], other);
});

test("the question on Slack's own card or container is read from what leads its body", () => {
  const container = {
    type: "container",
    block_id: "clarification:q1",
    title: { type: "plain_text", text: "Input needed" },
    child_blocks: [
      { type: "section", text: { type: "mrkdwn", text: "*Ship &lt;web&gt; &amp; api?*\n• *Now*" } },
    ],
  };
  assert.equal(promptIn([container], "q1"), "Ship <web> & api?");
  const card = {
    type: "card",
    block_id: "approval:a1:r0",
    title: { type: "mrkdwn", text: "*Approval needed*" },
    body: { type: "mrkdwn", text: "*Roll back &lt;payments&gt;?*\nService: payments" },
  };
  assert.equal(promptIn([{ type: "carousel", elements: [card] }], "a1"), "Roll back <payments>?");
});

test("the question above a card's buttons is read as plain words", () => {
  const blocks = [
    { type: "section", text: { type: "mrkdwn", text: "Checking first." } },
    {
      type: "section",
      text: { type: "mrkdwn", text: "*Ship &lt;web&gt; &amp; api?*\n• **Now**: tonight" },
    },
    { type: "actions", block_id: "clarification:q1", elements: [] },
  ];
  assert.equal(promptIn(blocks, "q1"), "Ship <web> & api?");
  assert.equal(promptIn(blocks, "q2"), "");
  assert.equal(promptIn([], "q1"), "");
});

test(
  "every Block Kit payload these tests produced is one Slack accepts",
  { skip: !process.env.SLACK_VALIDATE },
  async () => {
    assert.ok(produced.length > 3);
    const failed: string[] = [];
    for (const p of produced) {
      const res = await validateBlocks(p.blocks ?? [], p.view);
      if (!res.ok) failed.push(`${p.from}: ${JSON.stringify(res.errors ?? res.error)}`);
    }
    assert.deepEqual(failed, []);
  },
);
