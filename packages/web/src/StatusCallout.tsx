import { type Copy, failureLead } from "@humagen/components";
import { ActionId, heldTry, isRetryable, type Try, type Turn } from "@humagen/core";
import {
  ActionContext,
  ActionsExtraContext,
  buttonClass,
  CopyButton,
  RefreshIcon,
} from "@humagen/renderweb";
import { cn } from "@humagen/renderweb/lib/utils";
import {
  createContext,
  type ReactNode,
  useContext,
  useEffect,
  useId,
  useRef,
  useState,
} from "react";

/**
 * What a callout in a conversation is about: a failure (red), work that went
 * on without something it wanted (amber), or a limit or a notice (blue).
 */
export type CalloutTone = "bad" | "warn" | "info";

const toned: Record<CalloutTone, string> = {
  bad: "border-l-aui-bad bg-aui-bad/[0.06]",
  warn: "border-l-aui-warn bg-aui-warn/[0.08]",
  info: "border-l-aui-info bg-aui-info/[0.07]",
};

/**
 * One callout inside a message: a thin edge in its tone's color over a faint
 * tint, its first line saying what happened, then a line of facts, what
 * opens on request, and its actions. No icon and no title: the message's
 * header already says the turn's state.
 */
export function StatusCallout({
  tone,
  lead,
  facts,
  actions,
  children,
  label,
  busy = false,
  blockId,
  compact = false,
}: {
  tone: CalloutTone;
  /** What happened, in one plain line. */
  lead: ReactNode;
  /** Short facts, said one after another: how many tries, when, an alert's state. */
  facts?: ReactNode[];
  actions?: ReactNode;
  /** What opens on request, such as each try's error. */
  children?: ReactNode;
  /** The callout as a screen reader names it. */
  label?: string;
  /** Work is under way: the callout says so to a screen reader. */
  busy?: boolean;
  /** Names its actions as a row of the turn, as `Actions` names one (`failure:<turn>`). */
  blockId?: string;
  /** Keep the turn summary, facts and disclosure in one wrapping row. */
  compact?: boolean;
}) {
  const shown = (facts ?? []).filter(
    (f) => f !== null && f !== undefined && f !== false && f !== "",
  );
  return (
    <section
      data-aui="status-callout"
      data-tone={tone}
      aria-label={label}
      aria-busy={busy || undefined}
      className={cn(
        "flex min-w-0 text-aui-sm",
        compact ? "flex-wrap items-center gap-x-3 gap-y-1" : "flex-col gap-1.5",
        compact && busy
          ? "text-aui-muted"
          : cn("rounded-r-aui border-l-2 px-3", compact ? "py-1.5" : "py-2.5", toned[tone]),
      )}
    >
      <p data-callout-lead="" className="min-w-0 break-words text-aui-fg leading-relaxed">
        {lead}
      </p>
      {shown.length > 0 && (
        <p
          data-callout-facts=""
          className="flex min-w-0 flex-wrap items-center gap-x-1.5 gap-y-0.5 text-aui-muted text-aui-xs"
        >
          {shown.map((fact, i) => (
            // biome-ignore lint/suspicious/noArrayIndexKey: facts keep their order
            <span key={i} className="inline-flex min-w-0 items-center gap-1.5">
              {i > 0 && <span aria-hidden>·</span>}
              {fact}
            </span>
          ))}
        </p>
      )}
      {children}
      {actions && (
        <div
          data-callout-actions=""
          data-aui-block-id={blockId}
          // Compact, the actions join the callout's own row: a problem a host adds
          // (basis-full) then takes a line of its own under them, not inside them.
          className={compact ? "contents" : "flex min-w-0 flex-wrap items-center gap-2 pt-1"}
        >
          {actions}
        </div>
      )}
    </section>
  );
}

/** A callout's button: Retry, and any other action a host puts beside its ⋯. */
export const calloutButton = cn(
  buttonClass("default"),
  "h-7 gap-1.5 px-2.5 py-0 text-aui-xs pointer-coarse:h-11",
);

/** A try's time of day, for the list of tries. */
function clock(at?: string): string {
  if (!at) return "";
  const d = new Date(at);
  return Number.isNaN(d.getTime())
    ? ""
    : d.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", second: "2-digit" });
}

/**
 * Every try as text, for Copy and for a report. Tries are counted by their
 * place, as the turn's "N tries" counts them: the runtime's attempt number
 * also counts a park and its resume. A try a later one replaced carries its
 * words, quoted, and its steps, as Show Details shows them.
 */
export function triesText(tries: Try[], copy: Copy): string {
  return tries
    .map((t, i) => {
      const lines = [`${copy.turnCallout.tryLine(i + 1)}${t.at ? ` (${t.at})` : ""}`, t.error];
      const said = t.text?.trim();
      if (said)
        lines.push(
          said
            .split("\n")
            .map((line) => (line.trim() ? `> ${line.trimEnd()}` : ">"))
            .join("\n"),
        );
      if (t.tasks?.length) lines.push(tryStepsLine(t.tasks, copy));
      return lines.join("\n");
    })
    .join("\n\n");
}

/** The look of a quiet text control in the tries: Show Details, Show More. */
const quietToggle =
  "min-h-6 w-fit rounded-aui-sm text-aui-muted text-aui-xs underline-offset-2 hover:text-aui-fg hover:underline focus-visible:outline-2 focus-visible:outline-aui-accent pointer-coarse:min-h-11";

/**
 * What a replaced try said, quoted under its error. Its first lines show,
 * and Show More opens the rest where it runs past them, so a try's words
 * can always be read whole.
 */
function TrySaid({ text, copy }: { text: string; copy: Copy }) {
  const words = copy.turnCallout;
  const [open, setOpen] = useState(false);
  const [cut, setCut] = useState(false);
  const quote = useRef<HTMLQuoteElement>(null);
  const id = useId();
  // Whether the clamp hides anything is measured, at every width it is drawn at.
  // biome-ignore lint/correctness/useExhaustiveDependencies: new words are measured again, though the effect reads them from the page.
  useEffect(() => {
    const el = quote.current;
    if (!el || open) return;
    const measure = () => setCut(el.scrollHeight > el.clientHeight + 1);
    measure();
    if (typeof ResizeObserver === "undefined") return;
    const sized = new ResizeObserver(measure);
    sized.observe(el);
    return () => sized.disconnect();
  }, [text, open]);
  return (
    <>
      <blockquote
        ref={quote}
        id={id}
        aria-label={words.trySaid}
        data-try-said=""
        className={cn(
          "m-0 mt-0.5 whitespace-pre-line border-aui-border border-l-2 pl-2 text-aui-2xs text-aui-muted [overflow-wrap:anywhere]",
          !open && "line-clamp-3",
        )}
      >
        {text.trim().replace(/\n\s*\n/g, "\n")}
      </blockquote>
      {(cut || open) && (
        <button
          type="button"
          aria-expanded={open}
          aria-controls={id}
          onClick={() => setOpen(!open)}
          className={cn(quietToggle, "pl-2.5")}
        >
          {open ? words.trySaidLess : words.trySaidMore}
        </button>
      )}
    </>
  );
}

/** The steps a replaced try took, each with how it ended, in one line. */
function tryStepsLine(tasks: NonNullable<Try["tasks"]>, copy: Copy): string {
  const state = copy.turnCallout.tryStepState;
  return copy.turnCallout.trySteps(
    tasks
      .map((task) => {
        const ended =
          task.status === "complete" || task.status === "error" || task.status === "denied"
            ? state[task.status]
            : state.unfinished;
        return `${task.title} ${ended}`;
      })
      .join(", "),
  );
}

/**
 * Each try, behind Show Details: its number, its time and its error as the
 * runtime said it, in monospace, with one Copy for all of them. A try a later
 * one replaced also shows what it said and the steps it took: the answer
 * shows only the try under way.
 */
export function TriesDetails({
  tries,
  copy,
  quiet,
  inline = false,
}: {
  tries: Try[];
  copy: Copy;
  /** Drawn in a quiet line rather than a callout: the line's words, before Details. */
  quiet?: ReactNode;
  inline?: boolean;
}) {
  const [open, setOpen] = useState(false);
  const id = useId();
  const words = copy.turnCallout;
  if (tries.length === 0) return quiet ? <span>{quiet}</span> : null;
  const toggle = (
    <button
      type="button"
      aria-expanded={open}
      aria-controls={id}
      onClick={() => setOpen(!open)}
      className={quietToggle}
    >
      {quiet ? words.details : open ? words.hideDetails : words.showDetails}
    </button>
  );
  return (
    <div className={inline ? "contents" : "flex min-w-0 flex-col gap-1.5"}>
      {quiet ? (
        <span className="flex min-w-0 flex-wrap items-baseline gap-x-1.5">
          <span>{quiet}</span>
          <span aria-hidden>·</span>
          {toggle}
        </span>
      ) : (
        toggle
      )}
      {open && (
        <div
          id={id}
          data-testid="tries"
          className={cn(
            "relative flex min-w-0 flex-col gap-2 rounded-aui-sm bg-aui-hover px-2.5 py-2",
            // Last in the row, so opening the tries leaves Retry and ⋯ where they were.
            inline && "order-last basis-full",
          )}
        >
          <span className="absolute top-1 right-1">
            <CopyButton text={triesText(tries, copy)} label={words.copy} />
          </span>
          <ol className="m-0 flex min-w-0 list-none flex-col gap-2 p-0 pr-9">
            {tries.map((t, i) => (
              <li key={t.attempt} className="flex min-w-0 flex-col gap-0.5">
                <span className="text-aui-2xs text-aui-muted">
                  {words.tryLine(i + 1)}
                  {t.at && <> · {clock(t.at)}</>}
                </span>
                <code className="whitespace-pre-wrap font-aui-mono text-aui-2xs text-aui-fg/85 [overflow-wrap:anywhere]">
                  {t.error}
                </code>
                {t.text?.trim() && <TrySaid text={t.text} copy={copy} />}
                {t.tasks && t.tasks.length > 0 && (
                  <span
                    data-try-steps=""
                    className="text-aui-2xs text-aui-muted [overflow-wrap:anywhere]"
                  >
                    {tryStepsLine(t.tasks, copy)}
                  </span>
                )}
              </li>
            ))}
          </ol>
        </div>
      )}
    </div>
  );
}

/**
 * What a host adds to a failed turn's callout: facts after the tries (when,
 * an alert's state), its own controls in place of the built-in Retry (Retry
 * and a ⋯ menu, or who may retry), and whether a Retry it started is under way.
 */
export interface FailureHost {
  facts?: ReactNode[];
  /** In place of the built-in Retry: the host's Retry, or who may retry. */
  controls?: ReactNode;
  /** After Retry: the host's ⋯ menu. */
  more?: ReactNode;
  retrying?: boolean;
}

/** The host's part of each failed turn's callout. Leave it out for the built-in Retry alone. */
export const FailureHostContext = createContext<((turn: Turn) => FailureHost | null) | null>(null);

/** A turn that failed, is being tried again, or worked after some tries failed. */
export function turnCalloutState(turn: Turn): "failed" | "retrying" | "retried" | null {
  if (turn.status === "failed" && turn.failure) return "failed";
  const tried = (turn.tries?.length ?? 0) > 0;
  if (tried && (turn.status === "working" || turn.status === "queued")) return "retrying";
  if (tried && turn.status === "done") return "retried";
  return null;
}

/**
 * The retry status used both in the transcript and a run's compact summary.
 * The try under way is counted from the failed ones, because the runtime's
 * budget counts failures and its attempt numbers count every time it took
 * the run up, a park and its resume included. Once every try in the budget
 * has failed no other comes, and the label says so until the record ends
 * the turn: it never names a try past the budget.
 */
export function turnRetryLabel(turn: Turn, copy: Copy): string | undefined {
  if (turnCalloutState(turn) !== "retrying") return undefined;
  const failed = turn.tries?.length ?? 0;
  const of = turn.triesAllowed;
  if (of && failed >= of) return copy.turnCallout.allTriesFailed(of);
  return copy.turnCallout.retrying(failed + 1, of);
}

/**
 * A failed turn as one callout: what failed in plain words, how many tries
 * and the host's facts, each try behind Show Details, and Retry, or the
 * host's controls. While the runtime tries again it says which try it is on;
 * once a try works, it is one quiet line.
 */
export function TurnCallout({ turn, copy }: { turn: Turn; copy: Copy }) {
  const host = useContext(FailureHostContext)?.(turn) ?? null;
  const onAction = useContext(ActionContext);
  // A host without a failure host of its own adds controls the way it adds them to any row.
  const extra = useContext(ActionsExtraContext)?.(`failure:${turn.id}`);
  const state = turnCalloutState(turn);
  const words = copy.turnCallout;
  const tries = turn.tries ?? [];
  if (!state) return null;
  if (state === "retried")
    return (
      <div data-aui="retried-line" className="min-w-0 text-aui-muted text-aui-xs">
        <TriesDetails tries={tries} copy={copy} quiet={words.retried(tries.length)} />
      </div>
    );
  const retryLabel = turnRetryLabel(turn, copy);
  if (retryLabel) {
    // Until the try under way speaks, the answer above is the last failed try's.
    const held = heldTry(turn);
    return (
      <StatusCallout
        tone="info"
        compact
        busy
        label={retryLabel}
        lead={retryLabel}
        facts={[held ? words.heldTry(held.place) : null, ...(host?.facts ?? [])]}
      >
        <TriesDetails inline tries={tries} copy={copy} />
      </StatusCallout>
    );
  }
  const failure = turn.failure!;
  const retrying = !!host?.retrying;
  const lead = retrying ? words.retryingNow : failureLead(failure, copy);
  const builtIn =
    isRetryable(failure) && !failure.retryNotOffered ? (
      <button
        type="button"
        className={calloutButton}
        onClick={() =>
          onAction({ id: ActionId.retry, payload: { turnId: turn.id, target: failure.kind } })
        }
      >
        <RefreshIcon size={14} aria-hidden />
        {words.retry}
      </button>
    ) : failure.retryNotOffered ? (
      <span className="text-aui-muted text-aui-xs">{failure.retryNotOffered}</span>
    ) : null;
  const retry = host?.controls !== undefined ? host.controls : builtIn;
  const controls =
    retry || extra || host?.more ? (
      <>
        {retry}
        {extra}
        {host?.more}
      </>
    ) : null;
  return (
    <StatusCallout
      tone={retrying ? "info" : "bad"}
      compact
      busy={retrying}
      label={copy.status.failed}
      lead={lead}
      facts={[tries.length > 0 ? words.tries(tries.length) : null, ...(host?.facts ?? [])]}
      actions={controls}
      blockId={`failure:${turn.id}`}
    >
      <TriesDetails inline tries={tries.length > 0 ? tries : fallbackTries(turn)} copy={copy} />
    </StatusCallout>
  );
}

/** A failure read from its record alone: its error, as the one try it knows of. */
function fallbackTries(turn: Turn): Try[] {
  const detail = turn.failure?.detail;
  return detail ? [{ attempt: 1, error: detail }] : [];
}
