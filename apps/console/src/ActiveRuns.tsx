import { approvalTitle, defaultCopy } from "@humagen/components";
import { allTools, foldAll, type ResponseState, type ResponseTool, type Turn } from "@humagen/core";
import { ChevronRightIcon, ItemStopControl } from "@humagen/renderweb";
import { stopWords, turnRetryLabel } from "@humagen/web";
import { useCallback, useEffect, useLayoutEffect, useState } from "react";
import { type Run, turnOf } from "./adapter.ts";
import { type Answered, useRunAnswers, withAnswered } from "./answered.ts";
import type { ThreadAsk } from "./api.ts";
import { agentShown } from "./branding.ts";
import { useRunStops } from "./RunStop.tsx";
import { defaultTraceLoader, followTraces, readTrace, traceEvents } from "./responseSource.ts";
import { AgentMark } from "./ui.tsx";

const words = defaultCopy.conversation.activeRuns;
const stopNames = stopWords(defaultCopy);
type Status = keyof typeof words.status;

interface ActiveRun {
  id: string;
  root: string;
  agent: string;
  task: string;
  status: Status;
  retryLabel?: string;
  question?: string;
  tool?: string;
}

const priority: Record<Status, number> = {
  approval: 0,
  input: 1,
  working: 2,
  queued: 3,
  waiting: 4,
};
const live = (run: Run) =>
  run.status === "running" || run.status === "accepted" || run.status === "parked";

function rootRow(
  run: Run,
  answered: Answered | undefined,
  asks?: ThreadAsk[],
  retryLabel?: string,
): ActiveRun {
  const interrupts = withAnswered(turnOf(run), answered?.recorded ?? []).interrupts;
  const approval = interrupts.find(
    (i) =>
      i.type === "approval" &&
      i.decision.kind === "pending" &&
      !asks?.some((ask) => ask.question === i.id && !ask.yours),
  );
  const question = interrupts.find(
    (i) =>
      i.type === "clarification" &&
      i.answer.kind === "pending" &&
      !asks?.some((ask) => ask.question === i.id && !ask.yours),
  );
  const status = approval
    ? "approval"
    : question
      ? "input"
      : run.status === "parked"
        ? "waiting"
        : run.status === "accepted"
          ? "queued"
          : "working";
  return {
    id: run.id,
    root: run.id,
    agent: run.agent,
    task:
      approval?.type === "approval"
        ? approvalTitle(approval)
        : question?.type === "clarification"
          ? question.question
          : run.text,
    status,
    retryLabel: status === "working" || status === "queued" ? retryLabel : undefined,
    question: approval?.id ?? question?.id,
  };
}

function ownWait(call: ResponseTool, status: "awaiting_approval" | "awaiting_input") {
  return call.content.find(
    (part): part is ResponseTool =>
      part.type === "tool" && part.kind !== "agent" && !part.hidden && part.status === status,
  );
}

function callRows(root: string, state: ResponseState): ActiveRun[] {
  return allTools(state).flatMap((call) => {
    if (call.hidden || call.kind !== "agent" || !call.agent || !call.runId) return [];
    if (
      call.status === "done" ||
      call.status === "error" ||
      call.status === "stopped" ||
      call.status === "denied"
    )
      return [];
    const approval = ownWait(call, "awaiting_approval");
    const input = ownWait(call, "awaiting_input");
    const status = approval
      ? "approval"
      : input
        ? "input"
        : call.status === "running"
          ? "working"
          : call.status === "queued"
            ? "queued"
            : "waiting";
    return [
      {
        id: call.runId,
        root,
        agent: call.agent,
        task:
          approval?.question?.prompt ||
          input?.question?.prompt ||
          call.title ||
          call.progress ||
          "",
        status,
        tool: approval?.id ?? input?.id,
      },
    ];
  });
}

function reveal(root: ParentNode | null, row: ActiveRun) {
  const turn = root?.querySelector<HTMLElement>(`[data-turn-id="${CSS.escape(row.root)}"]`);
  if (!turn) return;
  const call =
    row.root !== row.id
      ? turn.querySelector<HTMLElement>(`[data-call-run="${CSS.escape(row.id)}"]`)
      : undefined;
  const card = row.tool
    ? (call?.querySelector<HTMLElement>(`[data-run-question="${CSS.escape(row.tool)}"]`) ??
      call?.querySelector<HTMLElement>(`[data-tool="${CSS.escape(row.tool)}"]`))
    : row.question
      ? turn.querySelector<HTMLElement>(
          `[data-aui-block-id^="approval:${CSS.escape(row.question)}:r"], ` +
            `[data-aui-block-id="clarification:${CSS.escape(row.question)}"], ` +
            `[data-aui-block-id="batch:${CSS.escape(row.root)}:actions"]`,
        )
      : undefined;
  const target =
    card?.closest<HTMLElement>("[data-aui-decision]") ??
    card?.querySelector<HTMLElement>("[data-aui-decision]") ??
    card?.closest<HTMLElement>("[data-inline-decision]") ??
    card ??
    call ??
    turn;
  const log = target.closest<HTMLElement>('[role="log"]');
  const dock = root?.querySelector<HTMLElement>('[data-layer="composer-dock"]');
  if (log && dock) {
    // Leave room for Jump to latest, which can appear when this moves the log.
    const logTop = log.getBoundingClientRect().top;
    const visible = dock.getBoundingClientRect().top - logTop - 48;
    const box = target.getBoundingClientRect();
    const offset = Math.max(8, (visible - box.height) / 2);
    log.scrollTo({ top: log.scrollTop + box.top - logTop - offset, behavior: "auto" });
  } else {
    target.scrollIntoView?.({ block: "center" });
  }
  // The existing controls keep their tab order. The card itself takes programmatic focus.
  target.tabIndex = -1;
  target.focus({ preventScroll: true });
}

/** Each conversation owns the retry labels of the turns it actually draws. */
export function useActiveRunRetries() {
  const [retryLabels, setRetryLabels] = useState<ReadonlyMap<string, string>>(() => new Map());
  const reportRetry = useCallback((id: string, label: string | undefined) => {
    setRetryLabels((current) => {
      if (current.get(id) === label) return current;
      const next = new Map(current);
      if (label) next.set(id, label);
      else next.delete(id);
      return next;
    });
  }, []);
  return { retryLabels, reportRetry };
}

export type ReportRetry = ReturnType<typeof useActiveRunRetries>["reportRetry"];

/** Publish only a changed retry label, not every streamed transcript delta.
 * The transcript is already following the run; the dock need not follow it again.
 * It is published before the page is painted, so the turn and its Active runs
 * row never show two different tries.
 */
export function useReportRetry(turn: Turn, report: ReportRetry) {
  const label = turnRetryLabel(turn, defaultCopy);
  const id = turn.id;
  useLayoutEffect(() => {
    if (!label) return;
    report(id, label);
    return () => report(id, undefined);
  }, [id, label, report]);
}

/**
 * The work still open in this conversation, immediately before the person
 * writes. With `canStop`, each row has its own Stop, also while the run waits
 * on a person, when the composer offers none: it stops that run alone, and
 * reads Stopping until the run ledger records the end (useRunStops).
 *
 * With `drawnAbove`, one answer that works alone is not listed again: its
 * turn above says how it goes, its mark stops it, and so does the composer's
 * Stop. The list is there once two things go or one waits on a person.
 */
export function ActiveRuns({
  runs,
  asks,
  retryLabels,
  canStop = false,
  drawnAbove = false,
}: {
  runs: Run[];
  asks?: ReadonlyMap<string, ThreadAsk[]>;
  retryLabels?: ReadonlyMap<string, string>;
  canStop?: boolean;
  /** Each run's turn is drawn in the conversation above, and stops from its mark. */
  drawnAbove?: boolean;
}) {
  const answers = useRunAnswers();
  const stops = useRunStops();
  const active = runs.filter(live);
  const key = active.map((run) => `${run.id}:${run.status}`).join("|");
  const [calls, setCalls] = useState<Map<string, readonly ActiveRun[]>>(() => new Map());
  // biome-ignore lint/correctness/useExhaustiveDependencies: only the run ids and states change which traces to follow.
  useEffect(() => {
    if (!active.length) return;
    let current = true;
    const read = () =>
      Promise.all(
        active.map(async (run) => {
          try {
            const trace = await readTrace(run);
            return [run.id, callRows(run.id, foldAll(traceEvents(trace)))] as const;
          } catch {
            return [run.id, []] as const;
          }
        }),
      ).then((rows) => {
        if (current) setCalls(new Map<string, readonly ActiveRun[]>(rows));
      });
    void read();
    const thread = active[0]?.thread;
    const follow = defaultTraceLoader.follow;
    const stop = thread && follow ? followTraces(thread, () => true, read, follow) : undefined;
    return () => {
      current = false;
      stop?.();
    };
  }, [key]);

  const rows = new Map(
    active.map((run) => [
      run.id,
      rootRow(run, answers.get(run.id), asks?.get(run.id), retryLabels?.get(run.id)),
    ]),
  );
  for (const run of active)
    for (const call of calls.get(run.id) ?? []) if (!rows.has(call.id)) rows.set(call.id, call);
  if (!rows.size) return null;
  const ordered = [...rows.values()].sort((a, b) => priority[a.status] - priority[b.status]);
  // An answer at work alone, no call of it open, nobody waited on, and no
  // Stop asked of its row that has still to say how it went.
  const [alone] = ordered;
  const goes = alone?.status === "working" || alone?.status === "queued";
  const asked = !!alone && (!!stops.state(alone.id) || !!stops.problem);
  if (drawnAbove && ordered.length === 1 && alone?.id === alone?.root && goes && !asked)
    return null;
  return (
    <section
      data-layer="active-runs"
      className="min-w-0 rounded-aui-lg border border-aui-border bg-aui-bg px-2 py-1"
    >
      <p
        className={
          ordered.length === 1 ? "sr-only" : "px-2 pt-1 font-medium text-aui-xs text-aui-muted"
        }
      >
        {words.label}
      </p>
      <ul
        aria-label={words.label}
        className="aui-scroll max-h-[min(18dvh,7rem)] overflow-y-auto overscroll-contain"
      >
        {ordered.map((row) => {
          const agent = agentShown(row.agent);
          const statusLabel = row.retryLabel ?? words.status[row.status];
          const needsDecision = row.status === "approval" || row.status === "input";
          const stopped = stops.state(row.id);
          return (
            <li key={row.id} className="flex min-w-0 items-center gap-1">
              <button
                type="button"
                data-retrying={row.retryLabel ? "" : undefined}
                aria-label={[agent, row.task, statusLabel].filter(Boolean).join(" ")}
                onClick={(event) => reveal(event.currentTarget.closest("[data-docked]"), row)}
                className="grid min-h-7 min-w-0 flex-1 grid-cols-[auto_minmax(0,1fr)_auto_auto] items-center gap-x-2 rounded-aui px-2 py-1 text-left hover:bg-aui-hover focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-aui-accent pointer-coarse:min-h-11"
              >
                <AgentMark name={row.agent} size={16} />
                <span className="humagen-run-label flex min-w-0 items-baseline gap-2">
                  <span className="shrink-0 max-w-[55%] truncate font-medium text-aui-xs text-aui-fg">
                    {agent}
                  </span>
                  {row.task && (
                    <span className="min-w-0 truncate text-aui-xs text-aui-muted" title={row.task}>
                      {row.task}
                    </span>
                  )}
                </span>
                <span
                  className={`whitespace-nowrap text-aui-xs ${needsDecision ? "text-aui-warn" : "text-aui-muted"}`}
                >
                  {statusLabel}
                </span>
                <ChevronRightIcon aria-hidden size={12} className="text-aui-muted" />
              </button>
              {canStop && (
                <ItemStopControl
                  words={stopNames}
                  stop={{
                    what: agent,
                    pending: stopped === "pending",
                    stopped: stopped === "stopped",
                    onStop: () => stops.stop(row.id),
                  }}
                />
              )}
            </li>
          );
        })}
      </ul>
      {stops.problem && (
        <p role="alert" className="px-2 pb-1 text-aui-xs text-aui-bad">
          {stops.problem}
        </p>
      )}
    </section>
  );
}
