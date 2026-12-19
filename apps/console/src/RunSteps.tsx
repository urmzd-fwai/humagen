import { defaultCopy, handedOver } from "@humagen/components";
import { heldTry, type Task, type Turn } from "@humagen/core";
import { ChevronRightIcon } from "@humagen/renderweb";
import { agentShown } from "./branding.ts";

const words = defaultCopy.runSteps;

// Only the published skill identifier belongs here. The task, arguments
// and result stay in the existing detailed view.
function label(task: Task) {
  if (task.subagent) return agentShown(task.subagent.name);
  if (task.tool !== "use_skill") return task.title;
  try {
    const name = JSON.parse(task.input ?? "").name;
    if (typeof name === "string" && /^[\w.-]{1,80}$/.test(name)) return words.skill(name);
  } catch {
    // A call can still be streaming, or its input may have been clipped.
  }
  return words.skill();
}

/**
 * How a step stands. One a held try or an ended turn left unfinished has no
 * result, except a call whose run was handed over: that run works on after
 * its caller ends, so the call says what it last said, as its row does. A
 * held try ends everything it holds.
 */
function state(task: Task, status: Turn["status"], held: boolean) {
  switch (task.status) {
    case "complete":
      return task.subagent ? words.state.returned : words.state.done;
    case "error":
      return words.state.failed;
    case "denied":
      return words.state.denied;
  }
  const ended = status === "stopped" || status === "failed" || status === "done";
  if (ended && (held || !handedOver(task))) return words.state.noResult;
  if (task.status === "waiting") return words.state.waiting;
  if (task.status === "pending") return words.state.pending;
  if (task.subagent) return task.subagent.runId ? words.state.started : words.state.requested;
  return task.startedAt ? words.state.running : words.state.requested;
}

/**
 * Observed calls in adapter order. The console has no future plan feed.
 * Between tries, until the try under way calls anything, they are the last
 * failed try's, quiet, as its words are (`heldTry`): that try has ended, so
 * none of its steps is running.
 *
 * The summary names the step at work while the turn goes, and the last step
 * and how it ended once the turn has ended. A step that ended while the turn
 * goes on, failed or not, is not the turn's outcome: the summary says only
 * how many are done, and the list says how each ended.
 */
export function RunSteps({ turn }: { turn: Turn }) {
  const held = heldTry(turn);
  const { tasks } = held?.turn ?? turn;
  const status = held ? "failed" : turn.status;
  if (tasks.length < 2 && !tasks.some((t) => t.subagent || t.tool === "use_skill")) return null;
  const goes = turn.status === "queued" || turn.status === "working" || turn.status === "waiting";
  const current = held
    ? undefined
    : (tasks.find((t) => t.status === "waiting") ??
      tasks.findLast((t) => t.status === "in_progress" || t.status === "pending") ??
      (goes ? undefined : tasks.at(-1)));
  const done = tasks.filter((t) => t.status === "complete").length;
  return (
    <details
      data-run-steps=""
      data-try-held={held ? "" : undefined}
      // Held, in the muted colour at full contrast, as the answer's held try is.
      className={`group/steps mt-2 min-w-0 rounded-aui-lg border border-aui-border text-aui-xs ${held ? "text-aui-muted [--aui-fg:var(--aui-muted)]" : ""}`}
    >
      <summary className="flex min-h-9 pointer-coarse:min-h-11 cursor-pointer list-none items-center gap-2 rounded-aui-lg px-3 hover:bg-aui-hover focus-visible:outline-2 focus-visible:outline-aui-accent [&::-webkit-details-marker]:hidden">
        <ChevronRightIcon aria-hidden size={14} className="shrink-0 group-open/steps:rotate-90" />
        <span className="font-medium">{words.title}</span>
        <span className="shrink-0 text-aui-muted tabular-nums">
          {words.done(done, tasks.length)}
        </span>
        {current && (
          <>
            <span className="ml-auto truncate group-open/steps:hidden">{label(current)}</span>
            <span className="shrink-0 text-aui-muted group-open/steps:hidden">
              {state(current, status, !!held)}
            </span>
          </>
        )}
      </summary>
      <ol aria-label={words.list} className="aui-scroll max-h-[35dvh] overflow-y-auto px-3 pb-2">
        {tasks.map((t) => (
          <li key={t.id} className="flex items-baseline gap-2 py-1">
            <span aria-hidden className="w-3 shrink-0 text-center text-aui-muted">
              {t.status === "complete"
                ? "✓"
                : t.status === "error" || t.status === "denied"
                  ? "!"
                  : "○"}
            </span>
            <span className="min-w-0 flex-1 text-aui-sm [overflow-wrap:anywhere]">{label(t)}</span>
            <span className={t.status === "error" ? "text-aui-bad" : "text-aui-muted"}>
              {state(t, status, !!held)}
            </span>
          </li>
        ))}
      </ol>
    </details>
  );
}
