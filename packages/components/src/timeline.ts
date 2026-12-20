import {
  type FileEdit,
  fileEdits,
  formatBytes,
  recoveredCalls,
  type Task,
  type ToolKind,
  toolArgs,
  toolFailed,
  toolKind,
  toolTarget,
} from "@humagen/core";
import { type Copy, defaultCopy } from "./copy";

/**
 * Words for a run of tool calls, the same on every surface. Each is a pure
 * function of the calls' names and arguments, so a line reads the same on a
 * reload, in Slack and in a test.
 */

/** How a call reads in a line: a read of a file, or a look at something else. */
export type LineKind = Exclude<ToolKind, "read"> | "read" | "lookup";

/** The kind a call reads as: a read of a file is "read", any other read is "lookup". */
export function lineKind(task: Pick<Task, "tool" | "title" | "input">): LineKind {
  const kind = toolKind(task);
  if (kind !== "read") return kind;
  const name = `${task.tool ?? ""} ${task.title}`.toLowerCase();
  return /file|view|open|cat\b|list/.test(name) ? "read" : "lookup";
}

const MAX_TARGET = 60;

/** A target short enough for one line: a path by its last parts, other text cut with an ellipsis. */
export function clipTarget(target: string, max = MAX_TARGET): string {
  const one = target.replace(/\s+/g, " ").trim();
  if (one.length <= max) return one;
  if (!one.includes(" ") && one.includes("/")) {
    const parts = one.split("/");
    let out = parts.pop() as string;
    while (parts.length && out.length + (parts[parts.length - 1] as string).length + 1 <= max - 2)
      out = `${parts.pop()}/${out}`;
    return `…/${out}`;
  }
  return `${one.slice(0, max - 1)}…`;
}

/**
 * A call that has not finished: it runs while its try goes on, and once that
 * try or its turn has ended it was left unfinished, with no result.
 */
export const callOpen = (t: Pick<Task, "status">) =>
  t.status === "in_progress" || t.status === "pending";
const live = callOpen;

/**
 * A call to another agent that handed the work over without waiting, whose
 * run the platform said it started. That run is delegated: it works on
 * whatever becomes of its caller, so the caller's ending does not end it.
 * The platform's own word decides (`Subagent.lifecycle`); a record without
 * it falls back to the call (the agent tool with `background`, or
 * `delegate_task` on runs recorded before), whose input may have been cut
 * short. One whose run was never reported may never have started.
 */
export function handedOver(t: Pick<Task, "tool" | "input" | "subagent">): boolean {
  const lifecycle = t.subagent?.lifecycle;
  if (lifecycle) return lifecycle === "delegated";
  if (!t.subagent?.runId) return false;
  return t.tool === "delegate_task" || toolArgs(t)?.background === true;
}

/**
 * A call a try or turn that has `ended` left unfinished: it is not running
 * and has no result. A call that handed work over is not: its run goes on.
 */
export function leftUnfinished(
  t: Pick<Task, "status" | "tool" | "input" | "subagent">,
  ended: boolean,
): boolean {
  return ended && callOpen(t) && !handedOver(t);
}

/**
 * A call a turn that has ended left unfinished, as a surface draws it that
 * knows only running, done and failed (a Slack task card): ended, with the
 * words that say it has no result, never as running. Any other call is as it is.
 */
export function endedCall(task: Task, ended: boolean, copy: Copy = defaultCopy): Task {
  return leftUnfinished(task, ended)
    ? { ...task, status: "error", output: copy.conversation.toolLine.noResult }
    : task;
}

/** A tool name as words, with a lower-case start, for "Used github comment". */
function toolWords(t: Pick<Task, "tool" | "title">): string {
  if (t.tool === "use_skill") return "a skill";
  const w = t.title || (t.tool ?? "").replace(/[._-]+/g, " ");
  return w.charAt(0).toLowerCase() + w.slice(1);
}

/** The counts after a file's name: "+17 -2", "+42". */
export function editCounts(edit: Pick<FileEdit, "added" | "removed" | "change">): string {
  return edit.change === "updated" || edit.removed > 0
    ? `+${edit.added} -${edit.removed}`
    : `+${edit.added}`;
}

/**
 * A call by what it was, as its opened row names it: its title and what it
 * was pointed at ("File write plan.md"). A call that never finished is named
 * so, never by an outcome it did not reach.
 */
export function callAsked(task: Pick<Task, "tool" | "title" | "input">): string {
  const name = task.title || toolWords(task);
  const target = toolTarget(task);
  return target ? `${name} ${clipTarget(target)}` : name;
}

/** What one call did, as a row reads it: "Ran npm test", "Read docker.go", "Updated notes.md". */
export function callLine(task: Task, edit?: FileEdit, copy: Copy = defaultCopy): string {
  const w = copy.conversation.toolLine;
  if (edit) return w[edit.change](clipTarget(edit.path));
  const kind = lineKind(task);
  const target = toolTarget(task);
  // A tool of no known kind is named by its own title.
  if (kind === "tool") {
    const name = task.title || toolWords(task);
    return target ? `${name} ${clipTarget(target, 40)}` : name;
  }
  if (!target) return w[kind].a;
  const shown = kind === "read" ? (target.split("/").pop() ?? target) : target;
  return w[kind].one(clipTarget(shown));
}

/** The run of calls as one line, with what needs saying after it. */
export interface ToolsLine {
  /** "Read 3 files, ran 2 commands"; "Running npm test" while a call runs. */
  text: string;
  /** Calls that failed and that no later call recovered. Zero when the line itself says all failed. */
  failed: number;
  /** Calls that failed and that a later call in the turn recovered (`recoveredCalls`), said quietly. */
  retried: number;
  /** A call is waiting on a person. */
  waiting: boolean;
  /** A call is running now. */
  running: boolean;
  /** The one file the run wrote, when that is all it did: the line opens it. */
  file?: FileEdit;
  /** Lines added and removed across every file the run wrote, for "+17 -2". */
  counts?: string;
  /** Calls an ended try left unfinished, said beside the line. Zero when the line itself says all had none. */
  unfinished?: number;
  /**
   * The words for `unfinished` beside the line: "no result" beside the one
   * call it names by what it was, or how many of the calls had none.
   */
  unfinishedNote?: string;
}

const lower = (s: string) => s.charAt(0).toLowerCase() + s.slice(1);

/**
 * A run of tool calls as one line. While a call runs, the line says which.
 * Once done: a lone call says what it was pointed at ("Read docker.go"), a
 * run of one kind counts ("Ran 3 commands"), a mix names each kind in the
 * order it came ("Read 2 files, ran a command"), and more than three kinds
 * count calls ("Used 6 tools"). Files written are said as files. Once the
 * try has ended, a call it left unfinished did nothing known: the line names
 * the rest as it would name them alone and counts it beside them, and a lone
 * one is named by what it was ("File write plan.md", "no result" beside it).
 */
export function toolsLine(
  tasks: readonly Task[],
  copy: Copy = defaultCopy,
  /** Files written across the whole turn (`fileEdits(turn.tasks)`), so a later write counts against an earlier one. */
  turnEdits?: Map<string, FileEdit>,
  /** Failed calls a later call recovered, across the whole turn (`recoveredCalls(turn.tasks)`), so a retry in a later run counts. */
  recovered: ReadonlySet<string> = recoveredCalls(tasks),
  /** The calls are a try's that has ended: one it left unfinished is not running, and only counted. */
  ended = false,
): ToolsLine {
  const w = copy.conversation.toolLine;
  const all = turnEdits ?? fileEdits(tasks);
  // What an ended try left unfinished did nothing known, so its count goes
  // beside what is named, and a write of it is no file written.
  const left = tasks.filter((t) => leftUnfinished(t, ended));
  if (left.length > 0 && left.length < tasks.length) {
    const rest = toolsLine(
      tasks.filter((t) => !left.includes(t)),
      copy,
      new Map([...all].filter(([id]) => !left.some((t) => t.id === id))),
      recovered,
    );
    return { ...rest, unfinished: left.length, unfinishedNote: w.unfinishedCount(left.length) };
  }
  const edits = new Map(
    tasks.flatMap((t) =>
      all.has(t.id) && !left.includes(t) ? [[t.id, all.get(t.id) as FileEdit]] : [],
    ),
  );
  const retried = tasks.filter((t) => toolFailed(t) && recovered.has(t.id)).length;
  const failed = tasks.filter((t) => toolFailed(t) && !recovered.has(t.id)).length;
  const waiting = tasks.some((t) => t.status === "waiting");
  const running = ended ? undefined : [...tasks].reverse().find(live);
  const unfinished = left.length;
  const fileList = [...edits.values()];
  const added = fileList.reduce((n, e) => n + e.added, 0);
  const removed = fileList.reduce((n, e) => n + e.removed, 0);
  const counts = fileList.length
    ? editCounts({
        added,
        removed,
        change: fileList.some((e) => e.change === "updated") ? "updated" : "created",
      })
    : undefined;
  const base = { failed, retried, waiting, running: running !== undefined, counts, unfinished };
  if (waiting) {
    const pending = tasks.find((task) => task.status === "waiting");
    // The line names the call; "waiting for you" beside it says whose move it is.
    return { ...base, text: pending?.title || w.waitingCall };
  }
  if (running) {
    const edit = edits.get(running.id);
    const what = edit ? clipTarget(edit.path) : toolWords(running);
    return {
      ...base,
      text: running.writtenBytes
        ? w.writing(what, formatBytes(running.writtenBytes))
        : w.running(what),
    };
  }
  if (tasks.length === 1) {
    const only = tasks[0] as Task;
    // A lone call left unfinished is named by what it was, never by an outcome it did not reach.
    if (unfinished === 1) return { ...base, text: callAsked(only), unfinishedNote: w.unfinished };
    const edit = edits.get(only.id);
    return { ...base, text: callLine(only, edit, copy), ...(edit ? { file: edit } : {}) };
  }
  // Nothing was done, so nothing is named as done; the count is the whole line.
  if (failed === tasks.length) return { ...base, failed: 0, text: w.allFailed(failed) };
  if (unfinished === tasks.length)
    return { ...base, unfinished: 0, text: w.allUnfinished(unfinished) };
  // A failure a later call recovered still counts as a step of its kind.
  // Calls by kind, in the order each kind first came. Files written count as one kind.
  const order: string[] = [];
  const count = new Map<string, number>();
  for (const t of tasks) {
    const k = edits.has(t.id) ? "file" : lineKind(t);
    if (!count.has(k)) order.push(k);
    count.set(k, (count.get(k) ?? 0) + 1);
  }
  const uniquePaths = new Set(fileList.map((e) => e.path));
  if (order.length === 1 && order[0] === "file" && uniquePaths.size === 1) {
    const last = fileList[fileList.length - 1] as FileEdit;
    return { ...base, text: w.updated(clipTarget(last.path)), file: { ...last, added, removed } };
  }
  if (order.length > 3) return { ...base, text: w.tool.many(tasks.length) };
  const phrases = order.map((k) => {
    const n = count.get(k) as number;
    if (k === "file")
      return n === 1
        ? w[fileList[0]?.change ?? "updated"](clipTarget(fileList[0]?.path ?? ""))
        : w.files(uniquePaths.size);
    const kind = k as LineKind;
    if (n === 1) {
      const t = tasks.find((x) => !edits.has(x.id) && lineKind(x) === kind) as Task;
      return kind === "tool" ? w.tool.one(toolWords(t)) : w[kind].a;
    }
    return w[kind].many(n);
  });
  return { ...base, text: phrases.map((p, i) => (i === 0 ? p : lower(p))).join(", ") };
}
