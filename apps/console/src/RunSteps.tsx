import type { Task, Turn } from "@humagen/core";
import { ChevronRightIcon } from "@humagen/renderweb";
import { agentShown } from "./branding.ts";

// Only the published skill identifier belongs here. The task, arguments
// and result stay in the existing detailed view.
function label(task: Task) {
  if (task.subagent) return agentShown(task.subagent.name);
  if (task.tool !== "use_skill") return task.title;
  try {
    const name = JSON.parse(task.input ?? "").name;
    if (typeof name === "string" && /^[\w.-]{1,80}$/.test(name)) return `Skill · ${name}`;
  } catch {
    // A call can still be streaming, or its input may have been clipped.
  }
  return "Skill";
}

function state(task: Task, status: Turn["status"]) {
  switch (task.status) {
    case "complete":
      return task.subagent ? "Call returned" : "Done";
    case "error":
      return "Failed";
    case "denied":
      return "Denied";
  }
  if (status === "stopped" || status === "failed" || status === "done") return "No result";
  if (task.status === "waiting") return "Waiting";
  if (task.status === "pending") return "Pending";
  if (task.subagent) return task.subagent.runId ? "Started" : "Requested";
  return task.startedAt ? "Running" : "Requested";
}

/** Observed calls in adapter order. The console has no future plan feed. */
export function RunSteps({ turn }: { turn: Turn }) {
  const { tasks, status } = turn;
  if (tasks.length < 2 && !tasks.some((t) => t.subagent || t.tool === "use_skill")) return null;
  const current =
    tasks.find((t) => t.status === "waiting") ??
    tasks.findLast((t) => t.status === "in_progress") ??
    tasks.at(-1);
  if (!current) return null;
  const done = tasks.filter((t) => t.status === "complete").length;
  return (
    <details
      data-run-steps=""
      className="group/steps mt-2 min-w-0 rounded-aui-lg border border-aui-border text-aui-xs"
    >
      <summary className="flex min-h-9 pointer-coarse:min-h-11 cursor-pointer list-none items-center gap-2 rounded-aui-lg px-3 hover:bg-aui-hover focus-visible:outline-2 focus-visible:outline-aui-accent [&::-webkit-details-marker]:hidden">
        <ChevronRightIcon aria-hidden size={14} className="shrink-0 group-open/steps:rotate-90" />
        <span className="font-medium">Steps</span>
        <span className="shrink-0 text-aui-muted tabular-nums">
          {done} of {tasks.length} done
        </span>
        <span className="ml-auto truncate group-open/steps:hidden">{label(current)}</span>
        <span className="shrink-0 text-aui-muted group-open/steps:hidden">
          {state(current, status)}
        </span>
      </summary>
      <ol
        aria-label="Recorded steps"
        className="aui-scroll max-h-[35dvh] overflow-y-auto px-3 pb-2"
      >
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
              {state(t, status)}
            </span>
          </li>
        ))}
      </ol>
    </details>
  );
}
