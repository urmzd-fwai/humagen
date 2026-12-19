import { defaultCopy, failureLead } from "@humagen/components";
import { ActionId, isRetryable, type Try, type Turn } from "@humagen/core";
import { ActionContext, RefreshIcon } from "@humagen/renderweb";
import { calloutButton, type FailureHost, Modal, triesText } from "@humagen/web";
import { type ReactNode, useContext, useEffect, useState } from "react";
import type { ProjectActionItem } from "../../../packages/client/src/generated/types.ts";
import { actedFor, type Run, tryOf } from "./adapter.ts";
import { ApiError, call } from "./api.ts";
import { follow } from "./cards.tsx";
import { href } from "./route.ts";
import { rebuildTurn, rebuiltTurn } from "./runTurns.ts";
import type { SessionAttention } from "./SessionAlerts.tsx";
import { type Alert, openAlert } from "./sessionCenter.ts";
import { button, field, MoreMenu, type PageAction, Problem, primary } from "./ui.tsx";

const words = defaultCopy.turnCallout;

/**
 * Who may ask a failed turn again here, as the server decides it
 * (`mayRetry`, `retryable` in internal/platform/inbox.go): only a turn a
 * person asked through the API, by the person it acted for, or, for one
 * that acted for nobody, by anyone who may start runs. `line` says who may,
 * to anyone else.
 */
export function retryRight(
  run: Run,
  me: string,
  canRun: boolean,
): { allowed: boolean; line?: string } {
  if (run.origin !== "api" || run.parent) return { allowed: false };
  const person = actedFor(run);
  if (person)
    return person === me
      ? { allowed: canRun }
      : { allowed: false, line: words.onlyPerson(run.actor?.display || person) };
  return canRun ? { allowed: true } : { allowed: false, line: words.onlyRunners };
}

/**
 * The runs of a conversation that ask a failed run again, as chains: each
 * failed run that a later run retried is drawn as that later run, which
 * carries the failed ones (`earlier`), oldest first. `hidden` are the runs
 * drawn that way.
 */
export function retryChains(runs: Run[]): { hidden: Set<string>; earlier: Map<string, Run[]> } {
  const byId = new Map(runs.map((r) => [r.id, r]));
  const hidden = new Set<string>();
  const parents = new Map<string, Run>();
  for (const run of runs) {
    const prior = run.retry_of && byId.get(run.retry_of);
    if (prior && prior.status === "failed") {
      hidden.add(prior.id);
      parents.set(run.id, prior);
    }
  }
  const earlier = new Map<string, Run[]>();
  for (const run of runs) {
    if (hidden.has(run.id)) continue;
    const chain: Run[] = [];
    const seen = new Set<string>();
    let parent = parents.get(run.id);
    while (parent && !seen.has(parent.id)) {
      seen.add(parent.id);
      chain.push(parent);
      parent = parents.get(parent.id);
    }
    if (chain.length) earlier.set(run.id, chain.reverse());
  }
  return { hidden, earlier };
}

/** A failed run's tries, from its journal, or its error as one try when the journal has none. */
function triesOf(run: Run, turn: Turn | undefined): Try[] {
  return turn?.tries?.length ? turn.tries : [tryOf(1, run.updated_at, run.error)];
}

/**
 * The tries of earlier runs. `counted` is false when a journal no longer
 * held a run's tries: its record then stands as one try, and how many it
 * made is not known.
 */
export interface EarlierTries {
  tries: Try[];
  counted: boolean;
}

function earlierOf(runs: Run[], turns: (Turn | undefined)[]): EarlierTries {
  return {
    tries: runs.flatMap((r, i) => triesOf(r, turns[i])),
    counted: turns.every((turn) => !!turn?.tries?.length),
  };
}

/**
 * The tries of the failed runs a run asks again, read from their journals,
 * oldest first. Undefined while a journal is still being read: until then
 * how many tries came before is not known, and is not guessed.
 */
export function useEarlierTries(runs: Run[]): EarlierTries | undefined {
  const key = runs.map((r) => r.id).join(",");
  const [tries, setTries] = useState<EarlierTries | undefined>(() => {
    const read = runs.map(rebuiltTurn);
    return read.every(Boolean) ? earlierOf(runs, read) : undefined;
  });
  // biome-ignore lint/correctness/useExhaustiveDependencies: read again only when the chain changes
  useEffect(() => {
    if (!runs.length) return setTries({ tries: [], counted: true });
    let live = true;
    Promise.all(runs.map((r) => rebuildTurn(r).catch(() => undefined))).then((turns) => {
      if (live) setTries(earlierOf(runs, turns));
    });
    return () => {
      live = false;
    };
  }, [key]);
  return tries;
}

/** Clip a report field at the last complete code point within its server byte limit. */
export function reportText(value: string, bytes: number): string {
  const { read } = new TextEncoder().encodeInto(value, new Uint8Array(bytes));
  return value.slice(0, read);
}

/** The session's address, for a report and for Copy Details. */
function sessionLink(run: Run): string {
  return `${window.location.origin}${href({ page: "conversation", id: run.thread })}`;
}

/** What Copy Details copies, and what a report is filed with. */
export function failureDetails(run: Run, turn: Turn): string {
  const lines = [
    `Session: ${sessionLink(run)}`,
    `Run: ${run.id}`,
    `Agent: ${run.agent}`,
    `Error: ${turn.failure ? failureLead(turn.failure) : ""}`,
  ];
  const tries = turn.tries ?? [];
  if (tries.length) lines.push("", triesText(tries, defaultCopy));
  else if (turn.failure?.detail) lines.push("", turn.failure.detail);
  return reportText(lines.join("\n"), 8000);
}

/**
 * A failed answer's part of its callout, in a conversation: Retry for
 * someone who may retry, or who may, and ⋯ with Report Issue, Copy Details,
 * Open Run and Mark Alert Done; the failure's time and its alert's state as
 * facts; and the Report Issue form.
 */
export function useFailureCard({
  run,
  me,
  canRun,
  alerts,
  attention,
  canWriteAlerts,
  fix,
  projectTitle,
  ownRetry = true,
  onChanged,
}: {
  run: Run;
  /** Retry here, by the inbox's rule. Off where the host's own Retry stays. */
  ownRetry?: boolean;
  /** The project's title, for the line a report says. */
  projectTitle?: string;
  me: string;
  canRun: boolean;
  /** The alerts this failure opened. */
  alerts: Alert[];
  attention?: SessionAttention;
  canWriteAlerts: boolean;
  /** What fixes the cause, for a reader who may: beside Retry. */
  fix?: ReactNode;
  onChanged: () => void;
}): { host: (turn: Turn) => FailureHost | null; dialog: ReactNode } {
  const onAction = useContext(ActionContext);
  const [retrying, setRetrying] = useState(false);
  const [problem, setProblem] = useState("");
  const [reporting, setReporting] = useState<Turn | null>(null);
  const [reported, setReported] = useState<ProjectActionItem | null>(null);
  const right = retryRight(run, me, canRun);
  const retry = () => {
    if (retrying) return;
    setRetrying(true);
    setProblem("");
    // The retry counts this run's tries first: its journal is read now, not once the retry shows.
    void rebuildTurn(run).catch(() => {});
    call<Run>("POST", `/api/v1/runs/${encodeURIComponent(run.id)}/retry`)
      .then(() => onChanged())
      .catch((error) => {
        setRetrying(false);
        setProblem(error instanceof ApiError || error instanceof Error ? error.message : "");
      });
  };
  const open = alerts.filter(openAlert);
  const lead = (open[0] ?? alerts[0]) as Alert | undefined;
  const alertFact = lead ? (
    <a
      key="alert"
      href={href({ page: "alerts", alert: lead.id })}
      onClick={(event) => follow(event)}
      // The header's way to the open alert lands here (jumpToOpenAlert).
      data-alert-line=""
      data-alert-state={open.length ? "open" : (lead.state ?? "resolved")}
      className="inline-flex min-h-6 items-center gap-1 rounded-aui-sm underline-offset-2 hover:text-aui-fg hover:underline focus-visible:outline-2 focus-visible:outline-aui-accent pointer-coarse:min-h-11"
    >
      <span
        aria-hidden
        className={`size-1.5 rounded-full ${open.length ? "bg-aui-bad" : "bg-aui-muted/60"}`}
      />
      {open.length
        ? words.alert.open
        : lead.state === "snoozed"
          ? words.alert.snoozed
          : words.alert.done}
    </a>
  ) : null;
  const host = (turn: Turn): FailureHost | null => {
    if (turn.id !== run.id) return null;
    const failed = turn.status === "failed";
    // A failure Retry cannot help (an admin must act first) offers no Retry, and says no one may.
    const retryable = !!turn.failure && isRetryable(turn.failure);
    const isReported = !!run.report || !!reported;
    const menu: PageAction[] = [
      {
        label: isReported ? words.menu.reported : words.menu.report,
        onSelect: () => setReporting(turn),
      },
      {
        label: words.menu.copyDetails,
        onSelect: () => void navigator.clipboard?.writeText(failureDetails(run, turn)),
      },
      {
        label: words.menu.openRun,
        onSelect: () =>
          onAction({ id: ActionId.openRun, payload: { turnId: run.id, target: run.id } }),
      },
    ];
    if (open.length && canWriteAlerts && attention)
      menu.push({
        label: words.menu.markDone,
        disabled: attention.busy,
        onSelect: () => void attention.change(open, "resolved"),
      });
    else if (lead && canWriteAlerts && attention)
      menu.push({
        label: words.menu.reopen,
        disabled: attention.busy,
        onSelect: () => void attention.change(alerts, "open"),
      });
    const controls =
      failed && ownRetry ? (
        <>
          {right.allowed && retryable ? (
            // Busy, not disabled: a disabled button drops the keyboard's focus to the page.
            <button
              type="button"
              className={`${calloutButton} aria-disabled:cursor-default aria-disabled:opacity-50`}
              aria-disabled={retrying || undefined}
              onClick={retry}
            >
              <RefreshIcon size={14} aria-hidden />
              {words.retry}
            </button>
          ) : right.line && retryable ? (
            <span className="text-aui-muted text-aui-xs">{right.line}</span>
          ) : null}
          {fix}
        </>
      ) : undefined;
    const more = failed ? (
      <>
        <MoreMenu label={words.more} items={menu} />
        {problem && (
          <span className="basis-full">
            <Problem message={problem} />
          </span>
        )}
      </>
    ) : undefined;
    return {
      // The message header already carries the keyboard-accessible timestamp.
      facts: [alertFact],
      controls,
      more,
      retrying: retrying && failed,
    };
  };
  const dialog = reporting ? (
    <ReportIssue
      run={run}
      turn={reporting}
      projectTitle={projectTitle}
      before={!!run.report}
      done={!!reported}
      onReported={setReported}
      onClose={() => setReporting(null)}
    />
  ) : null;
  return { host, dialog };
}

/** The project's page, at its action items. */
function actionItemsHref(project: string) {
  return `${href({ page: "project", name: project })}#action-items`;
}

/**
 * Report Issue: a bug in the session's project's action items, filed with
 * the session link, the run id, the error and each try, and a note.
 */
function ReportIssue({
  run,
  turn,
  projectTitle,
  before,
  done,
  onReported,
  onClose,
}: {
  run: Run;
  turn: Turn;
  projectTitle?: string;
  /** Someone reported the run before this form opened. */
  before: boolean;
  /** This person reported it now. */
  done: boolean;
  onReported: (item: ProjectActionItem) => void;
  onClose: () => void;
}) {
  const w = words.report;
  const [note, setNote] = useState("");
  const [sending, setSending] = useState(false);
  const [problem, setProblem] = useState("");
  const [already, setAlready] = useState(before);
  const details = failureDetails(run, turn);
  const project = run.project ?? "";
  const projectName = projectTitle || project || w.workspace;
  const submit = () => {
    if (sending) return;
    setSending(true);
    setProblem("");
    call<ProjectActionItem>("POST", `/api/v1/runs/${encodeURIComponent(run.id)}/report`, {
      summary: reportText(
        turn.failure ? failureLead(turn.failure) : defaultCopy.status.failed,
        300,
      ),
      ...(note.trim() ? { note: note.trim() } : {}),
      details,
    })
      .then((item) => {
        onReported(item);
        setAlready(false);
      })
      .catch((error) => setProblem(error instanceof Error ? error.message : w.failed))
      .finally(() => setSending(false));
  };
  const filed = done || already;
  return (
    <Modal title={w.title} onClose={onClose} compact={filed}>
      <form
        className="flex flex-col gap-4 p-5"
        data-testid="report-issue"
        onSubmit={(event) => {
          event.preventDefault();
          submit();
        }}
      >
        <h2 className="font-medium text-aui-base">{w.title}</h2>
        {filed ? (
          <output className="block text-aui-sm">
            {already ? w.already(projectName) : w.done(projectName)}{" "}
            <a
              href={actionItemsHref(project)}
              onClick={(event) => {
                follow(event);
                onClose();
              }}
              className="underline underline-offset-2"
            >
              {w.open}
            </a>
          </output>
        ) : (
          <>
            <label className="flex flex-col gap-1.5 text-aui-sm">
              {w.note}
              <textarea
                className={`${field} min-h-24`}
                value={note}
                placeholder={w.notePlaceholder}
                onChange={(event) => setNote(reportText(event.target.value, 2000))}
              />
            </label>
            <div className="flex min-w-0 flex-col gap-1.5 text-aui-sm">
              <span>{w.details}</span>
              <pre className="m-0 max-h-48 overflow-auto whitespace-pre-wrap rounded-aui-sm bg-aui-hover px-2.5 py-2 font-aui-mono text-aui-2xs text-aui-fg/85 [overflow-wrap:anywhere]">
                {details}
              </pre>
            </div>
            <Problem message={problem || null} />
          </>
        )}
        <div className="flex justify-end gap-2">
          <button type="button" className={button} onClick={onClose}>
            {filed ? w.close : w.cancel}
          </button>
          {!filed && (
            <button type="submit" className={primary} disabled={sending}>
              {sending ? w.sending : w.submit}
            </button>
          )}
        </div>
      </form>
    </Modal>
  );
}
