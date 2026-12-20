import { RunDetailsView, TurnView } from "@humagen/components";
import type { Task, Turn } from "@humagen/core";
import { delegatingTurn, workingTurn, workTurn } from "@humagen/core/fixtures";
import { describe, expect, it } from "vitest";
import { renderToSlack } from "./index";

// biome-ignore lint/suspicious/noExplicitAny: Block Kit JSON is untyped by design
type Any = any;
const blocks = (turn: Turn, props: Partial<Parameters<typeof TurnView>[0]> = {}) =>
  renderToSlack(<TurnView turn={turn} {...props} />).blocks as Any[];
const contexts = (bs: Any[]) =>
  bs.filter((b) => b.type === "context").map((b) => b.elements.map((e: Any) => e.text).join(" "));
const pre = (bs: Any[]) =>
  bs
    .filter((b) => b.type === "rich_text")
    .map((b) => b.elements.map((e: Any) => e.elements.map((t: Any) => t.text).join("")).join(""));
const buttons = (bs: Any[]) =>
  bs.filter((b) => b.type === "actions").flatMap((b) => b.elements.map((e: Any) => e.text.text));

describe("a finished turn's work in Slack", () => {
  it("is one line counted by kind", () => {
    const lines = contexts(blocks(workTurn));
    expect(lines[0]).toBe(
      "Ran 2 searches, read 3 files, ran 3 commands (2 failed), updated 2 files (+4)",
    );
    // No line per run of calls is left.
    expect(lines.filter((l) => /^(Ran|Read|Updated|Wrote)/.test(l))).toHaveLength(1);
  });

  it("shows what is happening now while the turn is going", () => {
    const lines = contexts(blocks(workingTurn));
    expect(lines[0]).toBe("Running shell");
    expect(lines.some((l) => l.includes("searches"))).toBe(false);
  });

  it("keeps each call to another agent as its own row", () => {
    const turn: Turn = { ...delegatingTurn, planTitle: undefined, status: "done" };
    const bs = blocks(turn);
    const cards = bs.filter((b) => b.type === "task_card").map((b) => b.title);
    expect(cards).toHaveLength(2);
    expect(contexts(bs)[0]).toMatch(/^[A-Z]/);
    expect(bs.findIndex((b) => b.type === "context")).toBeLessThan(
      bs.findIndex((b) => b.type === "task_card"),
    );
  });

  it("still says what a lone call was pointed at", () => {
    const turn: Turn = { ...workTurn, tasks: workTurn.tasks.slice(2, 3) };
    expect(contexts(blocks(turn))[0]).toBe("Read refund.ts");
  });

  it("says a call the turn left unfinished has no result, and counts no file for a write it left so", () => {
    const write: Task = {
      id: "write",
      title: "File write",
      tool: "file_write",
      status: "in_progress",
      input: JSON.stringify({ path: "plan.md", content: "a\nb\nc\nd\n" }),
    };
    const list: Task = { id: "list", title: "File list", tool: "file_list", status: "in_progress" };
    for (const status of ["failed", "stopped", "done"] as const) {
      // Alone, it is named by what it was, never by an outcome it did not reach.
      const lone = contexts(blocks({ ...workTurn, status, failure: undefined, tasks: [write] }));
      expect(lone[0]).toBe("File write plan.md | no result");
      expect(lone.some((l) => /Running|Changed|file changed|\+4/.test(l))).toBe(false);
      const both = contexts(
        blocks({ ...workTurn, status, failure: undefined, tasks: [write, list] }),
      );
      expect(both[0]).toBe("2 steps with no result");
      expect(both.some((l) => /file changed/.test(l))).toBe(false);
    }
  });

  it("draws a call to another agent the turn left unfinished as ended with no result, and one that handed work over as its own status says", () => {
    const write: Task = {
      id: "write",
      title: "File write",
      tool: "file_write",
      status: "in_progress",
      input: JSON.stringify({ path: "plan.md", content: "a\n" }),
    };
    // Waited on: its run ends with its caller, so the caller's ending leaves it with no result.
    const asked: Task = {
      id: "asked",
      title: "Check the budget",
      tool: "agent",
      status: "in_progress",
      input: JSON.stringify({ agent: "scout", title: "Check the budget", brief: "b" }),
      subagent: { name: "scout", runId: "r-asked" },
    };
    // Handed over without waiting, and its run started: that run works on after its caller.
    const handed: Task = {
      ...asked,
      id: "handed",
      title: "Look around",
      input: JSON.stringify({ agent: "scout", title: "Look around", brief: "b", background: true }),
      subagent: { name: "scout", runId: "r-handed" },
    };
    // Handed over, but no run was ever said to start: nothing says it goes on.
    const unstarted: Task = {
      ...handed,
      id: "unstarted",
      title: "Sweep",
      subagent: { name: "scout" },
    };
    // A brief long enough that its input was cut short and does not parse: the platform's
    // word that it started the run delegated still says it goes on.
    const cut: Task = {
      ...asked,
      id: "cut",
      title: "Read everything",
      input: `{"agent":"scout","title":"Read everything","brief":"${"x".repeat(40)}`,
      subagent: { name: "scout", runId: "r-cut", lifecycle: "delegated" },
    };
    const cards = (bs: Any[]) =>
      bs
        .filter((b) => b.type === "task_card")
        .map((b) => ({
          title: b.title,
          status: b.status,
          output: b.output?.elements[0].elements[0].text,
        }));
    for (const status of ["failed", "stopped", "done"] as const) {
      const bs = blocks({
        ...workTurn,
        status,
        failure: undefined,
        tasks: [write, asked, handed, unstarted, cut],
      });
      expect(cards(bs), status).toEqual([
        { title: "scout: Check the budget", status: "error", output: "No result" },
        { title: "scout: Look around", status: "in_progress", output: undefined },
        { title: "scout: Sweep", status: "error", output: "No result" },
        { title: "scout: Read everything", status: "in_progress", output: undefined },
      ]);
      expect(contexts(bs)[0], status).toBe("File write plan.md | no result");
    }
    // While the turn goes, every call runs.
    const going = blocks({ ...workTurn, status: "working", tasks: [write, asked, handed] });
    expect(cards(going).map((c) => c.status)).toEqual(["in_progress", "in_progress"]);
  });
});

describe("a command that failed", () => {
  it("shows its command, exit code and output, and a passed one stays a count", () => {
    const bs = blocks(workTurn);
    const lines = contexts(bs);
    expect(lines).toContain("*Failed* · exit 2 · 0.6s");
    const shown = pre(bs);
    expect(shown).toHaveLength(1);
    expect(shown[0]).toContain("$ pnpm exec biome check src");
    expect(shown[0]).toContain("Found 1 error.");
    // The exit line is said once, in the line above, not repeated in the output.
    expect(shown[0]).not.toContain("exit 2");
    // The test run that later passed is in the count only.
    expect(shown[0]).not.toContain("pnpm test");
    expect(lines.some((l) => l.includes("Passed"))).toBe(false);
  });

  it("is in the final blocks of a streamed turn too, where the steps were streamed", () => {
    const bs = blocks(workTurn, { streamed: true });
    expect(contexts(bs)).toContain("*Failed* · exit 2 · 0.6s");
    expect(contexts(bs).some((l) => l.includes("searches"))).toBe(false);
    expect(pre(bs)[0]).toContain("$ pnpm exec biome check src");
  });

  it("shows the newest three and counts the earlier ones", () => {
    const tasks: Task[] = Array.from({ length: 5 }, (_, i) => ({
      id: `c${i}`,
      title: "Shell",
      tool: "shell",
      status: "complete",
      input: JSON.stringify({ command: `make step-${i}` }),
      output: `exit 1\nstep ${i} broke`,
    }));
    const bs = blocks({ ...workTurn, tasks });
    expect(pre(bs).map((t) => t.split("\n")[0])).toEqual([
      "$ make step-2",
      "$ make step-3",
      "$ make step-4",
    ]);
    expect(contexts(bs)).toContain("2 earlier failed commands not shown");
  });

  it("keeps a long output to its end, within Slack's limits", () => {
    const output = `exit 1\n${Array.from({ length: 400 }, (_, i) => `line ${i}`).join("\n")}`;
    const tasks: Task[] = [
      {
        id: "c",
        title: "Shell",
        tool: "shell",
        status: "complete",
        input: '{"command":"make"}',
        output,
      },
    ];
    const out = renderToSlack(<TurnView turn={{ ...workTurn, tasks }} />);
    expect(out.warnings).toEqual([]);
    const shown = pre(out.blocks as Any[])[0] as string;
    expect(shown).toContain("line 399");
    expect(shown).not.toContain("line 10\n");
    expect(shown).toMatch(/… \d+ earlier lines/);
  });

  it("says no exit code for a command that passed", () => {
    const view = renderToSlack(
      <TurnView
        turn={{
          ...workTurn,
          tasks: [],
          attachments: [
            {
              type: "command",
              id: "a",
              command: "make",
              status: "complete",
              exitCode: 0,
              durationMs: 1200,
            },
          ],
        }}
      />,
    );
    expect(contexts(view.blocks as Any[])).toContain("*Passed* · 1.2s");
  });
});

describe("Run Details", () => {
  it("is not offered on a finished turn, which links its conversation instead", () => {
    const sessionUrl = "https://humagen.example.com/conversations/c1";
    const turn: Turn = { ...workTurn, sessionUrl };
    // Posted; streamed with the arrow left to the final blocks; streamed with it in the answer.
    for (const props of [{}, { streamed: true }, { streamed: true, linked: true }]) {
      const bs = blocks(turn, props);
      expect(buttons(bs)).not.toContain("Run Details");
      expect(JSON.stringify(bs)).not.toContain("aui.run.details");
    }
    // The arrow: in the answer's markdown when posted, in the disclaimer's mrkdwn when streamed.
    expect(JSON.stringify(blocks(turn))).toContain(`](${sessionUrl})`);
    expect(JSON.stringify(blocks(turn, { streamed: true }))).toContain(`<${sessionUrl}|`);
  });

  it("puts no tokens or cost on the turn itself", () => {
    const turn: Turn = {
      ...workTurn,
      usage: { model: "m", inputTokens: 10, outputTokens: 5, costUsd: 1.5 },
    };
    const text = JSON.stringify(blocks(turn));
    expect(text).not.toMatch(/token|\$1\.5|Cost/i);
  });

  it("reads as the run's agent, model, tokens, cost and elapsed time", () => {
    const view = renderToSlack(
      <RunDetailsView
        details={{
          agent: "lead",
          model: "claude-sonnet-4-5",
          inputTokens: 48210,
          cachedTokens: 39000,
          outputTokens: 1840,
          cost: { micros: 42100, currency: "USD", atLeast: true },
          elapsedMs: 52000,
        }}
      />,
    );
    expect(view.warnings).toEqual([]);
    const fields = (view.blocks as Any[]).flatMap((b) => b.fields ?? []).map((f: Any) => f.text);
    expect(fields).toEqual([
      "*Agent*\nlead",
      "*Model*\nclaude-sonnet-4-5",
      "*Input tokens*\n48,210 (39,000 from cache)",
      "*Output tokens*\n1,840",
      "*Cost*\nAt least $0.0421",
      "*Elapsed*\n52s",
    ]);
    expect(contexts(view.blocks as Any[])).toEqual(["Only you can see this."]);
  });

  it("never shows tokens with no price as a cost of zero, and says when nothing was recorded", () => {
    const unpriced = renderToSlack(
      <RunDetailsView details={{ inputTokens: 900, outputTokens: 120 }} />,
    );
    expect(JSON.stringify(unpriced.blocks)).toContain("*Cost*\\nNot priced");
    const none = renderToSlack(<RunDetailsView details={{ agent: "lead", elapsedMs: 800 }} />);
    expect(contexts(none.blocks as Any[])).toEqual([
      "This run recorded no model usage.",
      "Only you can see this.",
    ]);
  });
});
