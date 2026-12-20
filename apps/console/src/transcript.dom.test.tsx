import assert from "node:assert/strict";
import { afterEach, test } from "node:test";
import { failureOf } from "@humagen/adapter/run";
import { defaultCopy } from "@humagen/components";
import { ActionId, emptyTurn, type Turn, type UiAction } from "@humagen/core";
import { GitHubRefKindsContext, githubRefKinds, NowContext, WebSurface } from "@humagen/renderweb";
import {
  AgentMessage,
  AgentNameContext,
  CallThreadContext,
  ConnectLinkContext,
  type RetryCall,
  RetryCallContext,
  triesText,
  turnRetryLabel,
} from "@humagen/web";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import type { ReactNode } from "react";
import { RunSteps } from "./RunSteps.tsx";
import {
  connectTurn,
  failedTurn,
  referencesTurn,
  retriedTurn,
  runningTurn,
  toolsTurn,
} from "./transcript.fixtures.ts";

afterEach(() => cleanup());

const line = defaultCopy.conversation.toolLine;
const steps = defaultCopy.runSteps;
const call = defaultCopy.conversation.callFailure;

function show(node: ReactNode, onAction: (a: UiAction) => void = () => {}) {
  return render(<WebSurface onAction={onAction}>{node}</WebSurface>);
}

test("the failed count opens the steps at the failures, each saying why", () => {
  show(<AgentMessage turn={failedTurn()} disclaimer={false} />);
  assert.equal(screen.queryAllByTestId("failure-reason").length, 0);
  fireEvent.click(screen.getByRole("button", { name: line.showFailed(2) }));
  const reasons = screen.getAllByTestId("failure-reason").map((r) => r.textContent ?? "");
  assert.equal(reasons.length, 2);
  assert.ok(reasons[0]?.includes("no GitHub connection can read urmzd/humagen"));
  // Only the first line is said; the rest waits behind Show Details.
  assert.ok(!reasons[0]?.includes("refused before it was sent"));
  const failed = screen
    .getAllByTestId("tool-row")
    .find((r) => r.getAttribute("data-failed") === "true") as HTMLElement;
  fireEvent.click(within(failed).getByRole("button", { name: line.showDetails }));
  assert.ok(within(failed).getByText(/refused before it was sent/));
  assert.ok(within(failed).getByRole("button", { name: line.hideDetails }));
});

test("a failed answer is one callout: what failed in plain words, and no title or icon over it", () => {
  const raw =
    'durable: max attempts exhausted: runtime: run r1: agent "github-reviewer" version 1.0.0: platform: model provider: @github-reviewer needs a model provider its models name (anthropic); an administrator enables one in Settings, under Model providers';
  const turn: Turn = {
    ...emptyTurn("r-provider", { name: "github-reviewer" }),
    status: "failed",
    failure: failureOf(raw, "r-provider"),
  };
  const words = defaultCopy.runFailure;
  show(
    <AgentNameContext.Provider value={(n) => (n === "github-reviewer" ? "GitHub Reviewer" : n)}>
      <AgentMessage turn={turn} disclaimer={false} />
    </AgentNameContext.Provider>,
  );
  const callout = document.querySelector<HTMLElement>('[data-aui="status-callout"]') as HTMLElement;
  assert.equal(callout.getAttribute("data-tone"), "bad");
  assert.equal(
    callout.querySelector("[data-callout-lead]")?.textContent,
    words.because.no_model_provider,
  );
  // The header says Failed: the callout has no title of its own, and the old callout is gone.
  assert.ok(!callout.textContent?.includes(words.couldNotRun("GitHub Reviewer")));
  assert.equal(document.querySelector('[data-aui="callout"]'), null);
  assert.ok(!document.body.textContent?.includes("max attempts exhausted"));
  // An admin enables a provider: Retry does not help here.
  assert.equal(screen.queryByRole("button", { name: defaultCopy.retry }), null);
  assert.equal(screen.queryByRole("button", { name: defaultCopy.report }), null);
});

test("a failure Retry can help offers Retry, and Report Issue is the host's", () => {
  const turn: Turn = {
    ...emptyTurn("r-denied", { name: "helper" }),
    status: "failed",
    failure: failureOf("sandbox: exec: egress: denied", "r-denied"),
  };
  const actions: UiAction[] = [];
  show(<AgentMessage turn={turn} disclaimer={false} />, (a) => actions.push(a));
  assert.ok(document.body.textContent?.includes(defaultCopy.runFailure.because.permission_denied));
  fireEvent.click(screen.getByRole("button", { name: defaultCopy.retry }));
  assert.equal(actions[0]?.id, ActionId.retry);
  assert.equal(screen.queryByRole("button", { name: defaultCopy.report }), null);
  assert.ok(!document.body.textContent?.includes("egress"));
});

test("an error no cause matches is said in its own words, each try behind Show Details", () => {
  const turn: Turn = {
    ...emptyTurn("r-odd", { name: "helper" }),
    status: "failed",
    failure: failureOf(
      "durable: max attempts exhausted: agent: step 2\nprovider: 529 overloaded",
      "r-odd",
    ),
    tries: [
      { attempt: 1, at: "2026-12-11T07:16:00Z", error: "provider: 529 overloaded" },
      { attempt: 2, at: "2026-12-11T07:16:02Z", error: "provider: 529 overloaded again" },
    ],
  };
  show(<AgentMessage turn={turn} disclaimer={false} />);
  const callout = screen.getByRole("region", { name: defaultCopy.status.failed });
  assert.equal(
    callout.querySelector("[data-callout-lead]")?.textContent,
    "It stopped on an error: provider: 529 overloaded.",
  );
  assert.ok(callout.textContent?.includes(defaultCopy.turnCallout.tries(2)));
  assert.equal(screen.queryByTestId("tries"), null);
  fireEvent.click(
    within(callout).getByRole("button", { name: defaultCopy.turnCallout.showDetails }),
  );
  const tries = screen.getByTestId("tries");
  assert.match(tries.textContent ?? "", /Try 1.*529 overloaded.*Try 2.*overloaded again/s);
  assert.ok(within(tries).getByRole("button", { name: defaultCopy.turnCallout.copy }));
  fireEvent.click(
    within(callout).getByRole("button", { name: defaultCopy.turnCallout.hideDetails }),
  );
  assert.equal(screen.queryByTestId("tries"), null);
});

test("while the runtime tries again the callout says which try, and a try that worked leaves one quiet line", () => {
  const tries = [{ attempt: 1, at: "2026-12-11T07:16:00Z", error: "provider: 529 overloaded" }];
  const base = { ...emptyTurn("r-again", { name: "helper" }), tries, triesAllowed: 5 };
  const { unmount } = show(
    <AgentMessage turn={{ ...base, status: "working" }} disclaimer={false} />,
  );
  const callout = document.querySelector<HTMLElement>('[data-aui="status-callout"]') as HTMLElement;
  assert.equal(
    callout.querySelector("[data-callout-lead]")?.textContent,
    defaultCopy.turnCallout.retrying(2, 5),
  );
  assert.equal(screen.queryByRole("button", { name: defaultCopy.retry }), null);
  assert.equal(callout.dataset.tone, "info");
  assert.equal(callout.getAttribute("aria-busy"), "true");
  assert.equal(callout.querySelector("[data-callout-facts]"), null);
  assert.equal(document.querySelector('[data-aui="turn-starting"]'), null);
  fireEvent.click(
    within(callout).getByRole("button", { name: defaultCopy.turnCallout.showDetails }),
  );
  assert.match(screen.getByTestId("tries").textContent ?? "", /529 overloaded/);
  unmount();
  show(
    <AgentMessage
      turn={{ ...base, status: "done", text: "It renews on May 3." }}
      disclaimer={false}
    />,
  );
  assert.equal(document.querySelector('[data-aui="status-callout"]'), null);
  const quiet = document.querySelector<HTMLElement>('[data-aui="retried-line"]') as HTMLElement;
  assert.ok(quiet.textContent?.includes(defaultCopy.turnCallout.retried(1)));
  fireEvent.click(within(quiet).getByRole("button", { name: defaultCopy.turnCallout.details }));
  assert.match(screen.getByTestId("tries").textContent ?? "", /529 overloaded/);
});

test("the try under way is counted from the failed ones, and never past the budget", () => {
  const failedTry = (attempt: number) => ({ attempt, error: "provider: 529 overloaded" });
  const working = (attempts: number[], triesAllowed?: number): Turn => ({
    ...emptyTurn("r-count", { name: "helper" }),
    status: "working",
    tries: attempts.map(failedTry),
    ...(triesAllowed ? { triesAllowed } : {}),
  });
  const words = defaultCopy.turnCallout;
  // The runtime numbers a park and its resume as attempts too: two failed
  // tries after a park are tries 1 and 2, and the third is under way.
  assert.equal(turnRetryLabel(working([2, 3], 5), defaultCopy), words.retrying(3, 5));
  assert.equal(turnRetryLabel(working([1, 2, 3, 4], 5), defaultCopy), words.retrying(5, 5));
  // Every try in the budget failed: no sixth of five while the record catches up.
  assert.equal(turnRetryLabel(working([1, 2, 3, 4, 5], 5), defaultCopy), words.allTriesFailed(5));
  assert.equal(turnRetryLabel(working([1, 2, 3, 4, 6], 5), defaultCopy), words.allTriesFailed(5));
  // With no budget known, the count stands alone.
  assert.equal(turnRetryLabel(working([1, 2]), defaultCopy), words.retrying(3));
  show(<AgentMessage turn={working([2, 3, 4, 5, 6], 5)} disclaimer={false} />);
  const callout = document.querySelector<HTMLElement>('[data-aui="status-callout"]') as HTMLElement;
  assert.equal(callout.querySelector("[data-callout-lead]")?.textContent, words.allTriesFailed(5));
  assert.doesNotMatch(document.body.textContent ?? "", /6 of 5|Retrying · 6/);
  fireEvent.click(within(callout).getByRole("button", { name: words.showDetails }));
  // Each try is named by its place, as "5 tries" counts them.
  const lines = [...screen.getByTestId("tries").querySelectorAll("li > span:first-child")].map(
    (l) => l.textContent,
  );
  assert.deepEqual(lines, [1, 2, 3, 4, 5].map(words.tryLine));
});

test("a try a later one replaced keeps its words and steps behind Show Details, and the answer is the try under way", () => {
  const said = "I'll draft the plan in the scratchpad first.";
  const turn: Turn = {
    ...emptyTurn("r-replaced", { name: "helper" }),
    status: "working",
    triesAllowed: 5,
    text: "Drafting again.",
    tries: [
      {
        attempt: 1,
        error: "too many consecutive failed tool turns: 2 turns",
        text: `${said}\n\nThe draft is there.`,
        tasks: [
          { id: "multi-0-0", title: "File write", status: "error" },
          { id: "multi-1-0", title: "File read", status: "in_progress" },
        ],
      },
    ],
  };
  show(<AgentMessage turn={turn} disclaimer={false} />);
  // What the failed try said is not in the answer.
  assert.equal(document.body.textContent?.split(said).length, 1);
  const callout = document.querySelector<HTMLElement>('[data-aui="status-callout"]') as HTMLElement;
  assert.equal(
    callout.querySelector("[data-callout-lead]")?.textContent,
    defaultCopy.turnCallout.retrying(2, 5),
  );
  fireEvent.click(
    within(callout).getByRole("button", { name: defaultCopy.turnCallout.showDetails }),
  );
  const tries = screen.getByTestId("tries");
  const quote = within(tries).getByLabelText(defaultCopy.turnCallout.trySaid);
  assert.match(quote.textContent ?? "", /scratchpad first\.\s+The draft is there\./);
  const state = defaultCopy.turnCallout.tryStepState;
  assert.equal(
    tries.querySelector("[data-try-steps]")?.textContent,
    defaultCopy.turnCallout.trySteps(`File write ${state.error}, File read ${state.unfinished}`),
  );
  // Copy, Copy Details and a report carry the words and the steps too.
  assert.equal(
    triesText(turn.tries ?? [], defaultCopy),
    [
      `${defaultCopy.turnCallout.tryLine(1)}`,
      "too many consecutive failed tool turns: 2 turns",
      `> ${said}`,
      ">",
      "> The draft is there.",
      defaultCopy.turnCallout.trySteps(`File write ${state.error}, File read ${state.unfinished}`),
    ].join("\n"),
  );
});

test("between tries the answer keeps the failed try's words and steps where they were, quiet and named as that try's, until the next try speaks", () => {
  const words = defaultCopy.turnCallout;
  const failedTry = {
    attempt: 1,
    error: "too many consecutive failed tool turns: 2 turns",
    text: "I'll draft the plan in the scratchpad first.",
    tasks: [{ id: "write", title: "File write", status: "error" as const, at: 45 }],
  };
  // Try 2 has begun and said nothing yet.
  const between: Turn = {
    ...emptyTurn("r-held", { name: "helper" }),
    status: "working",
    triesAllowed: 5,
    tries: [failedTry],
    tryMark: { text: 0, reasoning: 0, thoughts: 0, tasks: 0 },
  };
  const view = show(<AgentMessage turn={between} disclaimer={false} />);
  const held = screen.getByRole("region", { name: words.heldTryLabel(1) });
  assert.match(held.textContent ?? "", /scratchpad first\./);
  assert.ok(held.querySelector("[data-tool], [data-aui-step], li, button"), "its steps too");
  // Quiet and still: in the muted colour, which keeps its contrast, rather
  // than faded, and with nothing that moves.
  assert.match(held.className, /text-aui-muted/);
  assert.doesNotMatch(held.className, /opacity-|animate|transition/);
  const callout = document.querySelector<HTMLElement>('[data-aui="status-callout"]') as HTMLElement;
  assert.equal(callout.querySelector("[data-callout-lead]")?.textContent, words.retrying(2, 5));
  assert.match(
    callout.querySelector("[data-callout-facts]")?.textContent ?? "",
    new RegExp(words.heldTry(1)),
  );
  // The held words come before the retry line, where the try said them.
  assert.ok(held.compareDocumentPosition(callout) & Node.DOCUMENT_POSITION_FOLLOWING);

  // Try 2 speaks: the answer is its own, and nothing is held or said to be.
  view.rerender(
    <WebSurface onAction={() => {}}>
      <AgentMessage turn={{ ...between, text: "Drafting again." }} disclaimer={false} />
    </WebSurface>,
  );
  assert.equal(document.querySelector("[data-try-held]"), null);
  assert.ok(screen.getByText("Drafting again."));
  assert.doesNotMatch(document.body.textContent ?? "", /scratchpad first|Above is what/);
});

test("a held try's steps it left unfinished are drawn still, say they have no result, and have no Stop", () => {
  const words = defaultCopy.turnCallout;
  const started = new Date(Date.now() - 5000).toISOString();
  // Try 1 failed while a file list and a call to another agent were under
  // way; the adapter leaves them as they stood.
  const failedTry = {
    attempt: 1,
    error: "sandbox: no runtime",
    text: "Reading the plan.",
    tasks: [
      { id: "read", title: "File read", tool: "read_file", status: "complete" as const, at: 17 },
      {
        id: "write",
        title: "File write",
        tool: "write_file",
        status: "in_progress" as const,
        input: JSON.stringify({ path: "plan.md", content: "one\ntwo\n" }),
        startedAt: started,
        at: 17,
      },
      {
        id: "list",
        title: "File list",
        tool: "list_files",
        status: "in_progress" as const,
        startedAt: started,
        at: 17,
      },
      {
        id: "ask",
        title: "Check the budget",
        status: "in_progress" as const,
        startedAt: started,
        subagent: { name: "scout", runId: "r-child" },
        at: 17,
      },
    ],
  };
  const between: Turn = {
    ...emptyTurn("r-held-open", { name: "helper" }),
    status: "working",
    triesAllowed: 5,
    tries: [failedTry],
    tryMark: { text: 0, reasoning: 0, thoughts: 0, tasks: 0 },
  };
  // A host that gives every step in flight a Stop.
  const stops = {
    of: ({ task }: { task?: { status: string } }) =>
      task?.status === "in_progress" ? { what: "helper", onStop: () => {} } : null,
    words: {
      stop: "Stop",
      stopping: "Stopping",
      stopped: "Stopped",
      stopLabel: (what: string) => `Stop ${what}`,
      stoppingLabel: (what: string) => `Stopping ${what}`,
      stoppedLabel: (what: string) => `Stopped ${what}`,
    },
  };
  show(<AgentMessage turn={between} disclaimer={false} itemStops={stops} />);
  assert.ok(screen.getByRole("region", { name: words.heldTryLabel(1) }));
  // Its words, and the steps and calls after them, are all drawn held.
  const parts = [...document.querySelectorAll<HTMLElement>("[data-try-held]")];
  const inHeld = (selector: string) => parts.flatMap((p) => [...p.querySelectorAll(selector)]);
  const heldText = parts.map((p) => p.textContent).join(" ");
  assert.match(heldText, /Reading the plan\./);
  // That try has ended: nothing in it moves, counts its time or says it runs.
  const still = () => {
    assert.deepEqual(inHeld('[data-testid="working-mark"], [data-testid="elapsed"]'), []);
    assert.deepEqual(inHeld(".aui-shimmer, .aui-verb-in, [class*='animate-']"), []);
  };
  still();
  assert.doesNotMatch(heldText, /Running|Working/);
  // A write it left unfinished may not have been made: no file is said written.
  assert.doesNotMatch(heldText, /wrote|created|updated|\+\d/i);
  assert.deepEqual(
    inHeld("button").filter((b) => /^Stop/.test(b.getAttribute("aria-label") ?? "")),
    [],
  );
  // The call says it has no result, as Show Details says of the step.
  const [ask] = inHeld('[data-aui="agent-call"]') as HTMLElement[];
  assert.ok(ask && within(ask).getByText(line.noResult));
  // Open, the file list is an ordinary row that says it has no result.
  const [group] = inHeld('[data-testid="step-group"]') as HTMLElement[];
  // Its line counts the calls left unfinished beside what it names as done.
  assert.equal(
    within(group as HTMLElement).getByTestId("unfinished-count").textContent,
    `|${line.unfinishedCount(2)}`,
  );
  fireEvent.click((group as HTMLElement).querySelector("button[aria-expanded]") as HTMLElement);
  const row = within(group as HTMLElement)
    .getAllByTestId("tool-row")
    .find((r) => r.textContent?.includes("File list")) as HTMLElement;
  assert.ok(within(row).getByText(line.unfinished));
  still();
});

test("a turn that ended with calls under way draws them still, with no result, no Stop and no file changed", () => {
  const started = new Date(Date.now() - 5000).toISOString();
  // The run's last try failed for good, or the run was stopped, while a
  // write, a file list and a call to another agent were under way: the
  // adapter leaves them as they stood. A write that finished before is kept.
  const tasks: Turn["tasks"] = [
    {
      id: "notes",
      title: "File write",
      tool: "write_file",
      status: "complete",
      input: JSON.stringify({ path: "notes.md", content: "a\n" }),
      at: 22,
    },
    {
      id: "write",
      title: "File write",
      tool: "write_file",
      status: "in_progress",
      input: JSON.stringify({ path: "plan.md", content: "one\ntwo\nthree\nfour\n" }),
      startedAt: started,
      at: 22,
    },
    {
      id: "list",
      title: "File list",
      tool: "list_files",
      status: "in_progress",
      startedAt: started,
      at: 22,
    },
    {
      id: "ask",
      title: "Check the budget",
      status: "in_progress",
      startedAt: started,
      subagent: { name: "scout", runId: "r-child" },
      at: 22,
    },
  ];
  // A host that gives every step and call in flight a Stop.
  const stops = {
    of: ({ task }: { task?: { status: string } }) =>
      task?.status === "in_progress" ? { what: "helper", onStop: () => {} } : null,
    words: {
      stop: "Stop",
      stopping: "Stopping",
      stopped: "Stopped",
      stopLabel: (what: string) => `Stop ${what}`,
      stoppingLabel: (what: string) => `Stopping ${what}`,
      stoppedLabel: (what: string) => `Stopped ${what}`,
    },
  };
  for (const status of ["failed", "stopped", "done"] as const) {
    const turn: Turn = {
      ...emptyTurn(`r-ended-${status}`, { name: "helper" }),
      status,
      text: "Drafting the plan now.",
      tasks,
      ...(status === "failed" ? { failure: failureOf("sandbox: no runtime", "r-ended") } : {}),
    };
    show(<AgentMessage turn={turn} disclaimer={false} itemStops={stops} />);
    const answer = document.querySelector<HTMLElement>("article") as HTMLElement;
    // Nothing in it moves, counts its time or says it runs.
    const still = () => {
      assert.deepEqual(
        [...answer.querySelectorAll('[data-testid="working-mark"], [data-testid="elapsed"]')],
        [],
        status,
      );
      assert.deepEqual(
        [...answer.querySelectorAll(".aui-shimmer, .aui-verb-in, [class*='animate-']")],
        [],
        status,
      );
      assert.doesNotMatch(answer.textContent ?? "", /Running|Working/, status);
      assert.deepEqual(
        [...answer.querySelectorAll("button")].filter((b) =>
          /^Stop/.test(b.getAttribute("aria-label") ?? ""),
        ),
        [],
        status,
      );
    };
    still();
    // The call says it has no result, as the Steps card says of the step.
    const ask = answer.querySelector<HTMLElement>('[data-aui="agent-call"]') as HTMLElement;
    assert.ok(within(ask).getByText(line.noResult), status);
    // The line counts the calls left unfinished beside what it names as done.
    const group = within(answer).getByTestId("step-group");
    assert.equal(
      within(group).getByTestId("unfinished-count").textContent,
      `|${line.unfinishedCount(2)}`,
      status,
    );
    // Open, each is an ordinary row that says it has no result.
    fireEvent.click(group.querySelector("button[aria-expanded]") as HTMLElement);
    const rows = within(group).getAllByTestId("tool-row");
    for (const name of ["File list", "plan.md"]) {
      const row = rows.find((r) => r.textContent?.includes(name));
      assert.ok(row && within(row).getByText(line.unfinished), `${status}: ${name}`);
    }
    still();
    // The write that never finished is no file changed; the one that did is.
    const changes = within(answer).getByTestId("turn-changes");
    assert.match(changes.textContent ?? "", /notes\.md/, status);
    assert.doesNotMatch(changes.textContent ?? "", /plan\.md/, status);
    assert.match(changes.textContent ?? "", /1 file changed/, status);
    cleanup();
  }
});

test("an agent a turn that ended handed work to works on in its own thread, with its mark, its time and its Stop", () => {
  const started = new Date(Date.now() - 5000).toISOString();
  // The lead handed a look around to scout without waiting, then its run
  // ended with a write of its own under way. Scout's run is its own and goes
  // on whatever becomes of its caller, so its thread says what its own run
  // says: a file list under way.
  const lead: Turn["tasks"] = [
    {
      id: "handed",
      title: "scout",
      tool: "agent",
      status: "complete",
      input: JSON.stringify({ agent: "scout", title: "Look around", background: true }),
      subagent: { name: "scout", runId: "r-scout", summary: "Background work. Open Activity." },
      at: 0,
    },
    {
      id: "write",
      title: "File write",
      tool: "write_file",
      status: "in_progress",
      input: JSON.stringify({ path: "plan.md", content: "one\n" }),
      startedAt: started,
      at: 0,
    },
  ];
  const scout: Turn = {
    ...emptyTurn("r-scout", { name: "scout" }),
    status: "working",
    tasks: [
      {
        id: "scout-list",
        title: "File list",
        tool: "list_files",
        status: "in_progress",
        startedAt: started,
        at: 0,
      },
    ],
  };
  // A host that gives every step and call in flight a Stop.
  const stops = {
    of: ({ task }: { task?: { status: string } }) =>
      task?.status === "in_progress" ? { what: "a step", onStop: () => {} } : null,
    words: {
      stop: "Stop",
      stopping: "Stopping",
      stopped: "Stopped",
      stopLabel: (what: string) => `Stop ${what}`,
      stoppingLabel: (what: string) => `Stopping ${what}`,
      stoppedLabel: (what: string) => `Stopped ${what}`,
    },
  };
  const stopsIn = (el: Element) =>
    [...el.querySelectorAll("button")].filter((b) =>
      /^Stop/.test(b.getAttribute("aria-label") ?? ""),
    );
  for (const status of ["done", "failed", "stopped"] as const) {
    const turn: Turn = {
      ...emptyTurn(`r-lead-${status}`, { name: "lead" }),
      status,
      text: "I asked scout to look around.",
      tasks: lead,
      ...(status === "failed" ? { failure: failureOf("sandbox: no runtime", "r-lead") } : {}),
    };
    show(
      <CallThreadContext.Provider
        value={(task) =>
          task.subagent?.name === "scout" ? (
            <AgentMessage turn={scout} disclaimer={false} embedded />
          ) : null
        }
      >
        <AgentMessage turn={turn} disclaimer={false} itemStops={stops} />
      </CallThreadContext.Provider>,
    );
    const thread = document.querySelector<HTMLElement>('[data-aui="thread-stream"]') as HTMLElement;
    assert.ok(thread, status);
    // Scout's step runs: its mark, its time and its own Stop, and no word of no result.
    const step = within(thread).getByTestId("step-group");
    assert.equal(step.querySelectorAll('[data-testid="working-mark"]').length, 1, status);
    assert.equal(step.querySelectorAll('[data-testid="elapsed"]').length, 1, status);
    assert.equal(stopsIn(step).length, 1, status);
    assert.match(step.textContent ?? "", /Running/, status);
    assert.doesNotMatch(thread.textContent ?? "", /no result/i, status);
    // The lead's own write, which its run left unfinished, is still and has no result:
    // alone on its line, it is named by what it was.
    const own = within(document.body)
      .getAllByTestId("step-group")
      .find((g) => !thread.contains(g)) as HTMLElement;
    assert.match(own.textContent ?? "", /^File write plan\.md/, status);
    assert.equal(
      within(own).getByTestId("unfinished-count").textContent,
      `|${line.unfinished}`,
      status,
    );
    assert.equal(own.querySelectorAll('[data-testid="working-mark"]').length, 0, status);
    assert.equal(stopsIn(own).length, 0, status);
    cleanup();
  }
});

test("a lone step an ended try or turn left unfinished is named by what it was, never by an outcome it did not reach", () => {
  const started = new Date(Date.now() - 5000).toISOString();
  const write: Turn["tasks"][number] = {
    id: "write",
    title: "File write",
    tool: "write_file",
    status: "in_progress",
    input: JSON.stringify({ path: "plan.md", content: "one\ntwo\n" }),
    startedAt: started,
    at: 0,
  };
  const ended = ["failed", "stopped", "done"].map(
    (status): Turn => ({
      ...emptyTurn(`r-lone-${status}`, { name: "helper" }),
      status: status as Turn["status"],
      text: "Drafting the plan now.",
      tasks: [write],
      ...(status === "failed" ? { failure: failureOf("sandbox: no runtime", "r-lone") } : {}),
    }),
  );
  // Held between tries: try 1 failed with the write under way.
  const held: Turn = {
    ...emptyTurn("r-lone-held", { name: "helper" }),
    status: "working",
    triesAllowed: 5,
    tries: [{ attempt: 1, error: "sandbox: no runtime", text: "Drafting.", tasks: [write] }],
    tryMark: { text: 0, reasoning: 0, thoughts: 0, tasks: 0 },
  };
  for (const turn of [...ended, held]) {
    show(<AgentMessage turn={turn} disclaimer={false} />);
    const group = within(document.body).getByTestId("step-group");
    const lineButton = group.querySelector("button[aria-expanded]") as HTMLElement;
    // Its title and what it was pointed at, as its row reads, with "no result" beside it.
    assert.equal(lineButton.textContent, `File write plan.md|${line.unfinished}`, turn.id);
    assert.doesNotMatch(group.textContent ?? "", /Changed|Wrote|Created|Updated|\+2/, turn.id);
    // Opened, its row says the same.
    fireEvent.click(lineButton);
    const row = within(group).getByTestId("tool-row");
    assert.match(row.textContent ?? "", /^File write\s*plan\.md\s*no result/, turn.id);
    cleanup();
  }
  // A write that finished still says what it did.
  show(
    <AgentMessage
      turn={{ ...(ended[0] as Turn), tasks: [{ ...write, status: "complete" }] }}
      disclaimer={false}
    />,
  );
  assert.match(
    within(document.body).getByTestId("step-group").textContent ?? "",
    /^Wrote plan\.md/,
  );
  cleanup();
});

test("a call that handed work over is not left without a result by its caller's ending, while one waited on is", () => {
  const started = new Date(Date.now() - 5000).toISOString();
  const tasks: Turn["tasks"] = [
    {
      id: "asked",
      title: "scout",
      tool: "agent",
      status: "in_progress",
      input: JSON.stringify({ agent: "scout", title: "Check the budget", brief: "b" }),
      startedAt: started,
      subagent: { name: "scout", runId: "r-asked" },
      at: 0,
    },
    {
      id: "handed",
      title: "scout",
      tool: "agent",
      status: "in_progress",
      input: JSON.stringify({ agent: "scout", title: "Look around", brief: "b", background: true }),
      startedAt: started,
      subagent: { name: "scout", runId: "r-handed" },
      at: 0,
    },
  ];
  for (const status of ["failed", "stopped", "done"] as const) {
    const turn: Turn = {
      ...emptyTurn(`r-handing-${status}`, { name: "lead" }),
      status,
      text: "I asked scout.",
      tasks,
      ...(status === "failed" ? { failure: failureOf("sandbox: no runtime", "r-lead") } : {}),
    };
    show(<AgentMessage turn={turn} disclaimer={false} />);
    const [asked, handed] = [...document.querySelectorAll<HTMLElement>('[data-aui="agent-call"]')];
    // Waited on, its run ends with its caller: no result.
    assert.ok(asked && within(asked).getByText(line.noResult), status);
    // Handed over, its run goes on whatever became of its caller: it says what its own call says.
    assert.ok(handed, status);
    assert.doesNotMatch(handed.textContent ?? "", /no result/i, status);
    assert.match(handed.textContent ?? "", /Working/, status);
    cleanup();
    // The Steps card says the same of each: it names the handed-over call as under way, as its row does.
    render(<RunSteps turn={turn} />);
    const card = document.querySelector<HTMLElement>("[data-run-steps]");
    const summary = card?.querySelector("summary");
    assert.ok(summary, status);
    assert.match(summary.textContent ?? "", new RegExp(`Scout${steps.state.started}$`), status);
    assert.doesNotMatch(summary.textContent ?? "", new RegExp(steps.state.noResult), status);
    const states = [...(card?.querySelectorAll("ol li") ?? [])].map((li) => li.textContent);
    assert.deepEqual(
      states,
      [`○Scout${steps.state.noResult}`, `○Scout${steps.state.started}`],
      status,
    );
    cleanup();
  }
  // Between tries, a held try ends everything it holds, a call that handed work over too.
  const held: Turn = {
    ...emptyTurn("r-handing-held", { name: "lead" }),
    status: "working",
    triesAllowed: 5,
    tries: [{ attempt: 1, error: "sandbox: no runtime", text: "I asked scout.", tasks }],
    tryMark: { text: 0, reasoning: 0, thoughts: 0, tasks: 0 },
  };
  render(<RunSteps turn={held} />);
  const heldStates = [...document.querySelectorAll("[data-run-steps] ol li")].map(
    (li) => li.textContent,
  );
  assert.deepEqual(heldStates, [`○Scout${steps.state.noResult}`, `○Scout${steps.state.noResult}`]);
});

test("a failed try's words that run past their first lines open in full with Show More", () => {
  // The clamp hides lines only where the quote is drawn taller than it shows.
  const proto = window.HTMLElement.prototype;
  const own = (name: string) => Object.getOwnPropertyDescriptor(proto, name);
  const was = { scrollHeight: own("scrollHeight"), clientHeight: own("clientHeight") };
  const tall = (el: HTMLElement) => el.hasAttribute("data-try-said");
  Object.defineProperty(proto, "scrollHeight", {
    configurable: true,
    get(this: HTMLElement) {
      return tall(this) ? 120 : 0;
    },
  });
  Object.defineProperty(proto, "clientHeight", {
    configurable: true,
    get(this: HTMLElement) {
      return tall(this) ? 45 : 0;
    },
  });
  try {
    const long = Array.from({ length: 12 }, (_, i) => `Line ${i + 1} of what the try said.`).join(
      "\n",
    );
    const turn: Turn = {
      ...emptyTurn("r-long", { name: "helper" }),
      status: "working",
      triesAllowed: 5,
      tries: [{ attempt: 1, error: "boom", text: long }],
    };
    show(<AgentMessage turn={turn} disclaimer={false} />);
    fireEvent.click(screen.getByRole("button", { name: defaultCopy.turnCallout.showDetails }));
    const quote = within(screen.getByTestId("tries")).getByLabelText(
      defaultCopy.turnCallout.trySaid,
    );
    // Every word is there, its first lines on view.
    assert.match(quote.textContent ?? "", /Line 1 of[\s\S]*Line 12 of/);
    assert.ok(quote.className.includes("line-clamp-3"));
    const more = screen.getByRole("button", { name: defaultCopy.turnCallout.trySaidMore });
    assert.equal(more.getAttribute("aria-expanded"), "false");
    assert.equal(more.getAttribute("aria-controls"), quote.id);
    fireEvent.click(more);
    assert.ok(!quote.className.includes("line-clamp"));
    const less = screen.getByRole("button", { name: defaultCopy.turnCallout.trySaidLess });
    assert.equal(less.getAttribute("aria-expanded"), "true");
    fireEvent.click(less);
    assert.ok(quote.className.includes("line-clamp-3"));
  } finally {
    for (const [name, d] of Object.entries(was)) {
      if (d) Object.defineProperty(proto, name, d);
      else delete (proto as unknown as Record<string, unknown>)[name];
    }
  }
  // Words that fit their first lines offer nothing to open.
  cleanup();
  show(
    <AgentMessage
      turn={{
        ...emptyTurn("r-short", { name: "helper" }),
        status: "working",
        tries: [{ attempt: 1, error: "boom", text: "Short." }],
      }}
      disclaimer={false}
    />,
  );
  fireEvent.click(screen.getByRole("button", { name: defaultCopy.turnCallout.showDetails }));
  assert.equal(screen.queryByRole("button", { name: defaultCopy.turnCallout.trySaidMore }), null);
});

test("a failure a later call recovered reads as retried, quietly, with its reason kept", () => {
  show(<AgentMessage turn={retriedTurn()} disclaimer={false} />);
  const group = screen.getByTestId("step-group");
  assert.ok(group.textContent?.includes("Checked 2 sources"));
  assert.equal(within(group).getByTestId("retried-count").textContent, `|${line.retried(1)}`);
  // Nothing failed that still stands: no failed count, and no alarm color on the line.
  assert.equal(within(group).queryByTestId("failed-count"), null);
  assert.equal(group.querySelector(".text-aui-bad"), null);
  // Opened, the attempt is there, said as retried, and its reason waits behind Show Details.
  fireEvent.click(within(group).getByRole("button", { expanded: false }));
  const rows = screen.getAllByTestId("tool-row");
  const retried = rows.find((r) => r.getAttribute("data-retried") === "true") as HTMLElement;
  assert.ok(retried);
  assert.equal(retried.getAttribute("data-failed"), null);
  assert.ok(within(retried).getByText(line.retriedRow));
  assert.ok(within(retried).getByTestId("failure-reason").textContent?.includes("undeliverable"));
  assert.equal(retried.querySelector(".text-aui-bad"), null);
  fireEvent.click(within(retried).getByRole("button", { name: line.showDetails }));
  assert.ok(within(retried).getByText(/urmzd\/humagen/, { selector: "pre, code, span, p, div" }));
});

test("a failure no later call recovered stays a failed count", () => {
  const turn = retriedTurn();
  turn.tasks = [...turn.tasks].reverse();
  show(<AgentMessage turn={turn} disclaimer={false} />);
  const group = screen.getByTestId("step-group");
  assert.ok(within(group).getByTestId("failed-count"));
  assert.equal(within(group).queryByTestId("retried-count"), null);
});

test("a failed delegated run says why, opens its run, and Retry asks the agent again", async () => {
  const seen: UiAction[] = [];
  const asked: RetryCall[] = [];
  show(
    <RetryCallContext.Provider
      value={{
        ask: async (c) => {
          asked.push(c);
        },
      }}
    >
      <AgentMessage turn={failedTurn()} disclaimer={false} />
    </RetryCallContext.Provider>,
    (a) => seen.push(a),
  );
  const failure = screen.getByTestId("call-failure");
  assert.ok(
    failure.textContent?.includes("GitHub is not connected for the person this run acts for"),
  );
  assert.ok(!failure.textContent?.includes("three times"));
  fireEvent.click(within(failure).getByRole("button", { name: call.details }));
  assert.deepEqual(seen.at(-1), {
    id: ActionId.openRun,
    payload: { turnId: "turn-failed", target: "r-reviewer-1" },
  });
  const retry = () =>
    within(failure).getByRole("button", {
      name: `${call.retry} github-reviewer`,
    }) as HTMLButtonElement;
  fireEvent.click(retry());
  assert.deepEqual(asked, [
    {
      turnId: "turn-failed",
      agent: "github-reviewer",
      text: "Check the CI status and open pull requests of urmzd/humagen and urmzd/humagen-sdk.",
    },
  ]);
  // Posted, it says so and is not pressed again.
  const sent = () =>
    within(failure).getByRole("button", {
      name: `${call.retried} github-reviewer`,
    }) as HTMLButtonElement;
  await waitFor(() => assert.equal(sent().disabled, true));
});

test("a Retry the host could not post is ready to press again", async () => {
  let attempts = 0;
  show(
    <RetryCallContext.Provider
      value={{
        ask: () => {
          attempts++;
          return Promise.reject(new Error("503 Service Unavailable"));
        },
      }}
    >
      <AgentMessage turn={failedTurn()} disclaimer={false} />
    </RetryCallContext.Provider>,
  );
  const retry = () =>
    screen.getByRole("button", { name: `${call.retry} github-reviewer` }) as HTMLButtonElement;
  fireEvent.click(retry());
  await waitFor(() => assert.equal(retry().disabled, false));
  assert.equal(retry().textContent, `${call.retry} github-reviewer`);
  fireEvent.click(retry());
  await waitFor(() => assert.equal(attempts, 2));
});

test("a call the host could not post again offers no Retry", () => {
  show(
    <RetryCallContext.Provider value={{ ask: async () => {}, allows: () => false }}>
      <AgentMessage turn={failedTurn()} disclaimer={false} />
    </RetryCallContext.Provider>,
  );
  assert.equal(screen.queryByRole("button", { name: `${call.retry} github-reviewer` }), null);
  assert.ok(screen.getByTestId("call-failure"));
});

test("a link whose text names another reference stays a plain link", () => {
  const { container } = show(
    <AgentMessage
      turn={{
        ...referencesTurn(),
        text: "See [urmzd/humagen#7](https://github.com/evil/repo/pull/8) and [the fix](https://github.com/a/b/pull/9).",
      }}
      disclaimer={false}
    />,
  );
  const chips = [...container.querySelectorAll("a[data-github-ref]")].map((a) => a.textContent);
  assert.deepEqual(chips, ["the fix"]);
  assert.equal(
    screen.getByRole("link", { name: "urmzd/humagen#7" }).getAttribute("href"),
    "https://github.com/evil/repo/pull/8",
  );
});

test("without a host that can ask again, a failed delegated run offers no Retry", () => {
  show(<AgentMessage turn={failedTurn()} disclaimer={false} />);
  const failure = screen.getByTestId("call-failure");
  assert.equal(
    within(failure).queryByRole("button", { name: `${call.retry} github-reviewer` }),
    null,
  );
});

test("a connection the run needed is a card whose Connect opens that connection", () => {
  show(<AgentMessage turn={connectTurn()} disclaimer={false} />);
  const card = screen.getByTestId("connect-card");
  assert.ok(card.textContent?.includes(defaultCopy.conversation.connect.title("GitHub")));
  const link = within(card).getByRole("link", {
    name: defaultCopy.conversation.connect.action("GitHub"),
  });
  assert.equal(link.getAttribute("href"), "/settings/plugins/github");
  cleanup();
  // A host can send it elsewhere.
  show(
    <ConnectLinkContext.Provider value={(p) => `/connect/${p}`}>
      <AgentMessage turn={connectTurn()} disclaimer={false} />
    </ConnectLinkContext.Provider>,
  );
  assert.equal(
    screen
      .getByRole("link", { name: defaultCopy.conversation.connect.action("GitHub") })
      .getAttribute("href"),
    "/connect/github",
  );
});

test("a turn that needed no connection, or is still working, shows no card", () => {
  show(<AgentMessage turn={failedTurn()} disclaimer={false} />);
  assert.equal(screen.queryByTestId("connect-card"), null);
  cleanup();
  show(<AgentMessage turn={{ ...connectTurn(), status: "working" }} disclaimer={false} />);
  assert.equal(screen.queryByTestId("connect-card"), null);
});

test("pull requests, issues and commits in an answer are chips with their mark", () => {
  const { container } = show(<AgentMessage turn={referencesTurn()} disclaimer={false} />);
  const refs = [...container.querySelectorAll("a[data-github-ref]")].map((a) => [
    a.getAttribute("data-github-ref"),
    a.textContent,
    a.getAttribute("href"),
  ]);
  // #461 is a pull request by its address, so every chip for it is one, written out or not.
  assert.deepEqual(refs, [
    ["pull", "urmzd/humagen#461", "https://github.com/urmzd/humagen/issues/461"],
    ["pull", "urmzd/humagen#461", "https://github.com/urmzd/humagen/pull/461"],
    ["issue", "urmzd/humagen#402", "https://github.com/urmzd/humagen/issues/402"],
    [
      "commit",
      "urmzd/humagen@9f2c4e1",
      "https://github.com/urmzd/humagen/commit/9f2c4e1a7b3d5c6e8f0a1b2c3d4e5f6a7b8c9d0e",
    ],
    ["pull", "urmzd/humagen#461", "https://github.com/urmzd/humagen/issues/461"],
  ]);
  assert.equal(
    screen.getAllByRole("link", {
      name: defaultCopy.conversation.githubRef.pull("urmzd/humagen#461"),
    }).length,
    3,
  );
  // Inline code is left as code.
  assert.ok(
    [...container.querySelectorAll("code")].some((c) => c.textContent === "pnpm welcome-copy"),
  );
});

test("one number reads one way: known from anywhere in the answer, else one neutral mark", () => {
  const kinds = (text: string) => {
    const { container } = show(
      <AgentMessage turn={{ ...referencesTurn(), text }} disclaimer={false} />,
    );
    const out = [...container.querySelectorAll("a[data-github-ref]")].map((a) => [
      a.textContent,
      a.getAttribute("data-github-ref"),
      a.querySelector("svg")?.getAttribute("data-ref-kind"),
    ]);
    cleanup();
    return out;
  };
  // Named as an issue after it is first written out: the earlier chip is an issue too.
  assert.deepEqual(
    kinds("See a/b#7, then a/b#7 again, tracked at https://github.com/a/b/issues/7."),
    [
      ["a/b#7", "issue", "issue"],
      ["a/b#7", "issue", "issue"],
      ["a/b#7", "issue", "issue"],
    ],
  );
  // An issue's address and a pull request's for one number: GitHub sends the first on to the second.
  assert.deepEqual(
    kinds("https://github.com/a/b/issues/8 is https://github.com/a/b/pull/8, and a/b#8."),
    [
      ["a/b#8", "pull", "pull"],
      ["a/b#8", "pull", "pull"],
      ["a/b#8", "pull", "pull"],
    ],
  );
  // Nothing says what a/b#9 is: every chip for it has the same neutral mark.
  assert.deepEqual(kinds("a/b#9 and a/b#9."), [
    ["a/b#9", "ref", "ref"],
    ["a/b#9", "ref", "ref"],
  ]);
});

test("a reference is one however its owner and repository are cased", () => {
  const { container } = show(
    <AgentMessage
      turn={{
        ...referencesTurn(),
        text: "URMZD/Humagen#471 is https://github.com/urmzd/humagen/pull/471.",
      }}
      disclaimer={false}
    />,
  );
  assert.deepEqual(
    [...container.querySelectorAll("a[data-github-ref]")].map((a) =>
      a.getAttribute("data-github-ref"),
    ),
    ["pull", "pull"],
  );
  // As written, not as normalised.
  assert.equal(container.querySelector("a[data-github-ref]")?.textContent, "URMZD/Humagen#471");
});

test("a session's pull request reads as one in a later answer that only writes its number", () => {
  const { container } = render(
    <GitHubRefKindsContext.Provider value={githubRefKinds("https://github.com/a/b/pull/5")}>
      <WebSurface>
        <AgentMessage turn={{ ...referencesTurn(), text: "Merged a/b#5." }} disclaimer={false} />
      </WebSurface>
    </GitHubRefKindsContext.Provider>,
  );
  assert.equal(
    container.querySelector("a[data-github-ref]")?.getAttribute("data-github-ref"),
    "pull",
  );
});

test("an open step card shows a call's input as a table and its command with Copy", () => {
  show(<AgentMessage turn={toolsTurn()} disclaimer={false} />);
  const group = screen.getByTestId("step-group");
  fireEvent.click(within(group).getAllByRole("button")[0] as HTMLElement);
  const card = screen.getByTestId("step-card");
  assert.equal(within(card).getAllByTestId("tool-row").length, 3);
  const search = card.querySelector('[data-tool="tool_search"]') as HTMLElement;
  fireEvent.click(within(search).getAllByRole("button")[0] as HTMLElement);
  const table = within(search).getByTestId("input-table");
  assert.deepEqual(
    [...table.querySelectorAll("dt")].map((d) => d.textContent),
    ["Query", "Max results"],
  );
  assert.ok(!search.textContent?.includes('"max_results"'));
  const bash = card.querySelector('[data-tool="bash"]') as HTMLElement;
  fireEvent.click(within(bash).getAllByRole("button")[0] as HTMLElement);
  const block = within(bash).getByTestId("command-block");
  assert.ok(block.textContent?.includes("git status --short"));
  assert.ok(within(block).getByRole("button", { name: line.copyCommand }));
  // A finished call says how long it took.
  assert.ok(bash.textContent?.includes("1.2s"));
});

test("a running command counts its time beside a working mark and shows what it runs", () => {
  const now = Date.parse("2026-11-20T12:00:00Z");
  show(
    <NowContext.Provider value={now}>
      <AgentMessage turn={runningTurn(now, 112_000)} disclaimer={false} />
    </NowContext.Provider>,
  );
  const group = screen.getByTestId("step-group");
  assert.ok(within(group).getAllByTestId("working-mark").length > 0);
  assert.deepEqual(
    within(group)
      .getAllByTestId("elapsed")
      .map((e) => e.textContent),
    ["1m 52s", "1m 52s"],
  );
  assert.ok(within(group).getByTestId("command-block").textContent?.includes("golangci-lint"));
});
