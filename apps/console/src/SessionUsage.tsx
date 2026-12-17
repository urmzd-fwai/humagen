import { defaultCopy } from "@humagen/components";
import { useCallback, useEffect, useId, useRef, useState } from "react";
import { ApiError, api, type ScopeUsage, type ThreadUsage } from "./api.ts";
import { usd } from "./format.ts";
import { PaneMenu } from "./PaneMenu.tsx";
import { AgentMark, composerIconControl, Empty } from "./ui.tsx";

/*
 * The quiet row under a conversation's composer: the agent answering (and
 * its model), the approval mode, and a usage meter that opens what the session
 * has used and the limits that hold it. The meter shows the most constraining
 * number, the context's fill or a limit's, and takes a color only when that
 * number is near its end.
 */

const words = defaultCopy.dock.usage;
/** How full a context gets before the meter says so. */
const CONTEXT_NEAR = 0.8;

export interface LimitRow {
  key: string;
  /** "Workspace", "Project Launch", "Agent lead": whom it holds. */
  scope: string;
  /** "Monthly tokens". */
  label: string;
  fraction: number;
  used: string;
  resets: string;
  near: boolean;
  over: boolean;
  action: ScopeUsage["action"];
}

const MEASURES = ["tokens", "spend", "runs", "concurrent"] as const;

function count(n: number): string {
  return new Intl.NumberFormat(undefined, { notation: "compact", maximumFractionDigits: 1 }).format(
    n,
  );
}

/** "Tue 5:00 AM", in the reader's own time. */
export function resetTime(iso: string): string {
  const at = new Date(iso);
  if (Number.isNaN(at.getTime())) return iso;
  return new Intl.DateTimeFormat(undefined, {
    weekday: "short",
    hour: "numeric",
    minute: "2-digit",
  }).format(at);
}

function scopeName(s: ScopeUsage["scope"]): string {
  const kind = words.scope[s.kind];
  return s.name ? `${kind} ${s.name}` : kind;
}

/**
 * The limits that hold this session: the workspace's, its project's and the
 * projects above it, and those of the agents in it. Each measure with a limit
 * is a row, the fullest first.
 */
export function limitsFor(
  scopes: ScopeUsage[],
  where: { project?: string; agents: string[] },
): LimitRow[] {
  const project = where.project ?? "";
  const holds = (s: ScopeUsage["scope"]) =>
    s.kind === "tenant" ||
    (s.kind === "project" &&
      !!s.name &&
      (project === s.name || project.startsWith(`${s.name}/`))) ||
    (s.kind === "agent" && !!s.name && where.agents.includes(s.name));
  const rows: LimitRow[] = [];
  for (const s of scopes) {
    if (!holds(s.scope)) continue;
    const warn = (s.warn_at || 80) / 100;
    for (const m of MEASURES) {
      const measure = s[m];
      if (!measure || !(measure.limit > 0)) continue;
      const fraction = measure.used / measure.limit;
      rows.push({
        key: `${s.scope.kind}:${s.scope.name ?? ""}:${m}`,
        scope: scopeName(s.scope),
        label: `${words.period[s.period]} ${words.measure[m].toLowerCase()}`,
        fraction,
        used:
          m === "spend"
            ? `${usd(measure.used)} of ${usd(measure.limit)}`
            : `${count(measure.used)} of ${count(measure.limit)}`,
        resets: resetTime(s.period_end),
        near: fraction >= warn,
        over: fraction >= 1,
        action: s.action,
      });
    }
  }
  return rows.sort((a, b) => b.fraction - a.fraction);
}

/** The meter's one number: the fullest of the context and every limit, and what it is. */
export function meterReading(
  usage: ThreadUsage | null,
  limits: LimitRow[],
): { what: string; fraction: number; near: boolean; over: boolean } | null {
  const c = usage?.context;
  const context =
    c?.window && c.tokens !== undefined
      ? {
          what: words.context,
          fraction: c.tokens / c.window,
          near: c.tokens / c.window >= CONTEXT_NEAR,
          over: c.tokens >= c.window,
        }
      : null;
  const top = limits[0]
    ? {
        what: `${limits[0].scope} ${limits[0].label}`,
        fraction: limits[0].fraction,
        near: limits[0].near,
        over: limits[0].over,
      }
    : null;
  // A limit near its end says so before the context does; otherwise the fuller one.
  if (top && (top.near || !context || top.fraction > context.fraction)) return top;
  return context;
}

type Read<T> = { state: "loading" } | { state: "failed" } | { state: "ok"; value: T };

/** Reads the session's usage and the limits the reader may see, again when `version` changes. */
export function useSessionUsage(
  thread: string,
  version: unknown,
): {
  usage: Read<ThreadUsage>;
  limits: Read<ScopeUsage[]> | { state: "hidden" };
  reload: () => void;
} {
  const [usage, setUsage] = useState<Read<ThreadUsage>>({ state: "loading" });
  const [limits, setLimits] = useState<Read<ScopeUsage[]> | { state: "hidden" }>({
    state: "loading",
  });
  const [attempt, setAttempt] = useState(0);
  // biome-ignore lint/correctness/useExhaustiveDependencies: read again as the session moves on
  useEffect(() => {
    let live = true;
    api
      .threadUsage(thread)
      .then((value) => live && setUsage({ state: "ok", value }))
      .catch(() => live && setUsage({ state: "failed" }));
    api
      .usage()
      .then((value) => live && setLimits({ state: "ok", value }))
      .catch(
        (e) =>
          live &&
          setLimits(
            e instanceof ApiError && e.status === 403 ? { state: "hidden" } : { state: "failed" },
          ),
      );
    return () => {
      live = false;
    };
  }, [thread, version, attempt]);
  const reload = useCallback(() => {
    setUsage({ state: "loading" });
    setLimits({ state: "loading" });
    setAttempt((n) => n + 1);
  }, []);
  return { usage, limits, reload };
}

function Bar({ fraction, tone }: { fraction: number; tone: "plain" | "near" | "over" }) {
  return (
    <span aria-hidden className="block h-1 w-full overflow-hidden rounded-full bg-aui-hover">
      <span
        className={`block h-full rounded-full ${tone === "over" ? "bg-aui-bad" : tone === "near" ? "bg-aui-warn" : "bg-aui-fg/50"}`}
        style={{ width: `${Math.max(2, Math.min(100, fraction * 100))}%` }}
      />
    </span>
  );
}

const toneOf = (x: { near: boolean; over: boolean }) =>
  x.over ? "over" : x.near ? "near" : "plain";
const pct = (f: number) => Math.round(f * 100);

const term = "text-aui-muted";
const value = "min-w-0 text-right tabular-nums text-aui-fg";

/**
 * What the session used, as one grid of names and values: context (with its
 * bar), the model, spend or tokens, and the agents that used most. Each fact
 * is one row, so nothing wraps into the next and the popover stays small.
 */
function SessionSection({ usage }: { usage: Read<ThreadUsage> }) {
  if (usage.state === "loading") return <Skeleton rows={2} />;
  if (usage.state === "failed") return null;
  const u = usage.value;
  const tokens = (u.usage.prompt_tokens ?? 0) + (u.usage.completion_tokens ?? 0);
  const cost = u.usage.cost?.currency === "USD" ? u.usage.cost.micros : 0;
  const c = u.context;
  const top = u.agents.slice(0, 2);
  if (u.runs === 0 || (!tokens && !c)) return <Empty inline title={words.nothingYet} />;
  return (
    <>
      <dl
        data-layer="usage-facts"
        className="grid grid-cols-[auto_minmax(0,1fr)] items-baseline gap-x-4 gap-y-1.5 text-aui-xs"
      >
        {c?.window && c.tokens !== undefined && (
          <>
            <dt className={term}>{words.context}</dt>
            <dd className={value}>
              {words.contextUsed(count(c.tokens), count(c.window))}
              <span className="pl-2">{pct(c.tokens / c.window)}%</span>
            </dd>
            <dd className="col-span-2 pb-1">
              <Bar
                fraction={c.tokens / c.window}
                tone={toneOf({
                  near: c.tokens / c.window >= CONTEXT_NEAR,
                  over: c.tokens >= c.window,
                })}
              />
            </dd>
            {c.model && (
              <>
                <dt className={term}>{words.model}</dt>
                <dd className={`${value} truncate`} title={c.model}>
                  {c.model}
                </dd>
              </>
            )}
          </>
        )}
        <dt className={term}>{cost ? words.spent : words.tokens}</dt>
        <dd className={value}>
          {cost ? usd(cost) : words.tokenCount(count(tokens))}
          <span className="pl-2 text-aui-muted">{words.runs(u.runs)}</span>
        </dd>
        {top.length > 0 && (
          <>
            <dt className={term}>{words.topAgents}</dt>
            <dd className={`${value} flex flex-col items-end gap-1`}>
              {top.map((a) => (
                <span key={a.agent} className="inline-flex max-w-full items-baseline gap-1.5">
                  <span className="self-center">
                    <AgentMark name={a.agent} size={14} />
                  </span>
                  <span className="truncate">{a.agent}</span>
                  <span className="text-aui-muted">
                    {a.usage.cost?.currency === "USD" && a.usage.cost.micros
                      ? usd(a.usage.cost.micros)
                      : count((a.usage.prompt_tokens ?? 0) + (a.usage.completion_tokens ?? 0))}
                  </span>
                </span>
              ))}
            </dd>
          </>
        )}
      </dl>
      {u.truncated && <p className="text-aui-2xs text-aui-muted">{words.atLeast}</p>}
    </>
  );
}

function Skeleton({ rows }: { rows: number }) {
  return (
    <div role="status" aria-label={words.loading} className="flex flex-col gap-2.5">
      {Array.from({ length: rows }, (_, i) => `row-${i}`).map((k) => (
        <span key={k} aria-hidden className="flex flex-col gap-1">
          <span className="aui-skeleton block h-3 w-2/3" />
          <span className="aui-skeleton block h-1 w-full" />
        </span>
      ))}
    </div>
  );
}

function LimitsSection({
  limits,
  rows,
}: {
  limits: Read<ScopeUsage[]> | { state: "hidden" };
  rows: LimitRow[];
}) {
  if (limits.state === "loading") return <Skeleton rows={1} />;
  if (limits.state === "failed") return null;
  // No limit to show is one row of the same grid, not a section of its own.
  if (limits.state === "hidden" || rows.length === 0)
    return (
      <p className="grid grid-cols-[auto_minmax(0,1fr)] items-baseline gap-x-4 text-aui-xs">
        <span className={term}>{words.limits}</span>
        <span className="min-w-0 text-right text-aui-muted">
          {limits.state === "hidden" ? words.limitsHidden : words.noLimits}
        </span>
      </p>
    );
  return (
    <ul
      aria-label={words.limits}
      className="flex flex-col gap-3 border-[var(--humagen-rule)] border-t pt-3"
    >
      {rows.map((row) => (
        <li
          key={row.key}
          className="flex flex-col gap-1"
          data-limit={row.over ? "over" : row.near ? "near" : "ok"}
        >
          <p className="flex items-baseline justify-between gap-3 text-aui-xs">
            <span className="min-w-0 truncate text-aui-fg">{row.label}</span>
            <span className="shrink-0 tabular-nums text-aui-fg">{pct(row.fraction)}%</span>
          </p>
          <Bar fraction={row.fraction} tone={toneOf(row)} />
          <p className="flex flex-wrap items-baseline justify-between gap-x-3 text-aui-2xs text-aui-muted">
            <span className="min-w-0 truncate">{row.scope}</span>
            <span className="shrink-0">{words.resets(row.resets)}</span>
          </p>
          {row.over && (
            <p role="alert" className="text-aui-xs text-aui-bad">
              {(row.action === "approve" ? words.overApprove : words.over)(
                `${row.scope} ${row.label.toLowerCase()}`,
                row.resets,
              )}
            </p>
          )}
        </li>
      ))}
    </ul>
  );
}

/**
 * The meter and what it opens. The popover sits over the composer (the
 * popover layer); on a phone it is a sheet along the bottom. Esc, a press
 * outside and Close put it away and give focus back to the meter.
 */
export function SessionUsageButton({
  thread,
  project,
  agents,
  version,
}: {
  thread: string;
  project?: string;
  agents: string[];
  /** Changes as the session moves on, to read again. */
  version: unknown;
}) {
  const { usage, limits, reload } = useSessionUsage(thread, version);
  const [open, setOpen] = useState(false);
  const trigger = useRef<HTMLButtonElement>(null);
  const id = useId();
  const rows = limits.state === "ok" ? limitsFor(limits.value, { project, agents }) : [];
  const shown = meterReading(usage.state === "ok" ? usage.value : null, rows);
  const failed = usage.state === "failed" && limits.state === "failed";
  const close = useCallback((refocus = true) => {
    setOpen(false);
    if (refocus) trigger.current?.focus();
  }, []);
  const leave = useCallback(() => close(false), [close]);
  const label = shown ? words.ring(shown.what, pct(shown.fraction)) : words.ringIdle;
  return (
    <span className="relative inline-flex">
      <button
        ref={trigger}
        type="button"
        data-layer="usage-meter"
        data-tone={shown ? toneOf(shown) : "plain"}
        aria-label={label}
        title={shown?.near ? words.near(shown.what) : label}
        aria-haspopup="dialog"
        aria-expanded={open}
        aria-controls={open ? id : undefined}
        onClick={() => (open ? close() : setOpen(true))}
        className={`${composerIconControl} min-w-11 px-1.5 text-aui-muted`}
      >
        <span aria-hidden className="humagen-usage-label hidden text-aui-xs tabular-nums">
          {shown
            ? `${shown.what === words.context ? words.context : words.open} ${pct(shown.fraction)}%`
            : words.open}
        </span>
        <span
          aria-hidden
          className="humagen-meter-track block w-9 overflow-hidden ring-1 ring-aui-border [--humagen-meter-h:4px]"
          data-usage={shown?.over ? "over" : shown?.near ? "warning" : "under"}
        >
          {shown && (
            <span
              className="humagen-meter-fill"
              style={{ width: `${Math.max(0, Math.min(100, shown.fraction * 100))}%` }}
            />
          )}
        </span>
      </button>
      {open && (
        <PaneMenu
          sheet
          anchor={trigger}
          id={id}
          label={words.title}
          data-layer="usage-popover"
          onClose={close}
          onLeave={leave}
          className="p-4 sm:right-0 sm:bottom-full sm:mb-2 sm:w-80"
        >
          <div className="flex flex-col gap-3">
            {/* Esc, a press outside and the meter itself put it away: it has no button of its own. */}
            <h2 className="text-aui-sm font-medium text-aui-fg">{words.title}</h2>
            {failed ? (
              <p className="flex items-center justify-between gap-3 text-aui-xs text-aui-muted">
                {words.failed}
                <button
                  type="button"
                  onClick={reload}
                  className="rounded-aui px-1.5 py-0.5 text-aui-fg underline hover:bg-aui-hover focus-visible:outline-2 focus-visible:outline-aui-accent"
                >
                  {words.retry}
                </button>
              </p>
            ) : (
              <>
                <SessionSection usage={usage} />
                <LimitsSection limits={limits} rows={rows} />
              </>
            )}
          </div>
        </PaneMenu>
      )}
    </span>
  );
}
