import {
  type FormEvent,
  type ReactNode,
  type RefObject,
  useCallback,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
} from "react";
import {
  api,
  type Bucket,
  type Entry,
  type Group,
  type Revision,
  runStateTypes,
  type Summary,
} from "./api.ts";
import { Burn } from "./Billing.tsx";
import {
  agentOptions,
  button,
  Chip,
  card,
  Empty,
  field,
  figures,
  Menu,
  Page,
  Segmented,
  SkeletonRows,
  Stat,
  textLink,
  took,
} from "./ui.tsx";
import { money } from "./usage.ts";

const usd = (micros: number) => money({ micros, currency: "USD" });

const windows = [
  { id: "15m", label: "15 minutes" },
  { id: "1h", label: "1 hour" },
  { id: "24h", label: "24 hours" },
  { id: "168h", label: "7 days" },
];

// Finished work is ink, as it is on the run tape. Only what is in flight or
// failed takes a color, each paired with a label wherever it appears. Failed
// sits on top of the stack and completed at the base, so the two are told
// apart by position as well as hue.
const series = [
  { key: "completed", label: "Completed", fill: "var(--humagen-ink)" },
  { key: "active", label: "In flight", fill: "var(--aui-accent)" },
  { key: "failed", label: "Failed", fill: "var(--aui-bad)" },
  { key: "stopped", label: "Stopped", fill: "var(--humagen-ink-faint)" },
] as const;

/** What a spend figure leaves out, in words: calls with no price and money in other currencies are never counted as dollars. */
export function spendNote(g: Group): string {
  const u = g.usage;
  const parts = [
    u?.unpriced_calls
      ? `${u.unpriced_calls} ${u.unpriced_calls === 1 ? "call" : "calls"} with no price`
      : "",
    u?.other_currency_runs
      ? `${u.other_currency_runs} ${u.other_currency_runs === 1 ? "run" : "runs"} in another currency`
      : "",
  ].filter(Boolean);
  return parts.length > 0
    ? `At least this: ${parts.join(", ")} not counted`
    : "Priced in US dollars";
}

function rate(g: Group): string {
  const ended = g.completed + g.failed;
  return ended === 0 ? "No data" : `${Math.round((100 * g.completed) / ended)}%`;
}

function clock(iso: string, wide: boolean): string {
  const d = new Date(iso);
  return wide
    ? d.toLocaleDateString(undefined, { month: "short", day: "numeric" })
    : d.toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit" });
}

/** Round a maximum up to a tick the eye can read: 1, 2, 5, 10, 20, 50. */
function ceiling(n: number): number {
  if (n <= 4) return Math.max(n, 1);
  const pow = 10 ** Math.floor(Math.log10(n));
  for (const m of [1, 2, 5, 10]) if (n <= m * pow) return m * pow;
  return 10 * pow;
}

/** The size of every label in the chart, in CSS pixels: the type scale's floor. */
export const CHART_TEXT_PX = 12;
/** The room one character of a label takes at that size, rounded up, digits and capitals included. */
const CHART_CHAR_PX = 7.5;
/** The clear space kept between two labels on the time axis. */
const CHART_LABEL_GAP_PX = 12;
/** Narrower than this the chart scrolls sideways instead of squeezing its columns. */
const CHART_MIN_WIDTH_PX = 240;

const labelWidth = (text: string) => Math.ceil(text.length * CHART_CHAR_PX);

/** Where everything in the runs chart goes, for a chart drawn `width` CSS pixels wide. */
export interface ChartLayout {
  width: number;
  height: number;
  pad: { top: number; right: number; bottom: number; left: number };
  plotW: number;
  plotH: number;
  slot: number;
  bar: number;
  max: number;
  ticks: number[];
  /** The time labels that fit: the bucket each names, its center and its estimated width. */
  labels: { index: number; x: number; text: string; width: number }[];
}

/**
 * Lays the chart out at the width it is drawn, one unit to one CSS pixel, so
 * its labels are the size they say they are on a phone as on a desktop. The
 * count axis is as wide as its longest number. The time axis shows at most six
 * labels and fewer when they would touch: every label keeps a gap from the
 * next and stays inside the chart.
 */
export function chartLayout(buckets: Bucket[], width: number, wide: boolean): ChartLayout {
  const W = Math.max(Math.round(width), CHART_MIN_WIDTH_PX);
  const H = W < 480 ? 180 : 220;
  const max = ceiling(
    Math.max(...buckets.map((b) => b.completed + b.failed + b.stopped + b.active), 1),
  );
  const ticks = max <= 4 ? Array.from({ length: max + 1 }, (_, i) => i) : [0, max / 2, max];
  const pad = {
    top: 8,
    right: 8,
    // Room for the time labels with clear space under the zero of the count axis.
    bottom: 28,
    left: Math.max(30, Math.max(...ticks.map((t) => labelWidth(String(t)))) + 10),
  };
  const plotW = W - pad.left - pad.right;
  const plotH = H - pad.top - pad.bottom;
  const slot = plotW / Math.max(buckets.length, 1);
  const bar = Math.max(Math.min(slot - 2, 24), 1);
  const texts = buckets.map((b) => clock(b.start, wide));
  const place = (every: number) =>
    texts.flatMap((text, index) => {
      if (index % every !== 0) return [];
      const w = labelWidth(text);
      // A label near an edge moves in so that none of it is cut off.
      const x = Math.min(Math.max(pad.left + index * slot + slot / 2, w / 2), W - w / 2);
      return [{ index, x, text, width: w }];
    });
  const fits = (labels: ChartLayout["labels"]) =>
    labels.every((l, i) => {
      const next = labels[i + 1];
      return !next || next.x - l.x >= (l.width + next.width) / 2 + CHART_LABEL_GAP_PX;
    });
  let every = Math.max(1, Math.ceil(buckets.length / 6));
  let labels = place(every);
  while (!fits(labels) && every < buckets.length) {
    every += 1;
    labels = place(every);
  }
  return { width: W, height: H, pad, plotW, plotH, slot, bar, max, ticks, labels };
}

/** An element's width in CSS pixels, kept current as it resizes. 0 until it is measured. */
function useWidth<T extends Element>(): [RefObject<T | null>, number] {
  const ref = useRef<T>(null);
  const [width, setWidth] = useState(0);
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return;
    const read = () => setWidth(Math.round(el.getBoundingClientRect().width));
    read();
    if (typeof ResizeObserver === "undefined") {
      window.addEventListener("resize", read);
      return () => window.removeEventListener("resize", read);
    }
    const watch = new ResizeObserver(read);
    watch.observe(el);
    return () => watch.disconnect();
  }, []);
  return [ref, width];
}

/**
 * Runs started per interval, stacked by how they ended. Drawn at the width of
 * its container, never scaled to it: a scaled drawing shrinks its labels with
 * it, to a third of their size on a phone.
 */
export function RunsChart({ buckets, wide }: { buckets: Bucket[]; wide: boolean }) {
  const [hover, setHover] = useState<number | null>(null);
  const [frame, measured] = useWidth<HTMLDivElement>();
  const {
    width: W,
    height: H,
    pad,
    plotH,
    slot,
    bar,
    max,
    ticks,
    labels,
  } = chartLayout(buckets, measured, wide);
  const y = (v: number) => (v / max) * plotH;
  const hovered = hover === null ? undefined : buckets[hover];

  return (
    <div className="relative">
      <div ref={frame} className="aui-scroll overflow-x-auto" style={{ minHeight: H }}>
        {/* Nothing is drawn until the width is known: there is no right size to guess. */}
        {measured > 0 && (
          <svg
            width={W}
            height={H}
            viewBox={`0 0 ${W} ${H}`}
            className="block max-w-none"
            role="img"
            aria-label="Runs started over time, by outcome"
          >
            {ticks.map((t) => (
              <g key={t}>
                <line
                  x1={pad.left}
                  x2={W - pad.right}
                  y1={pad.top + plotH - y(t)}
                  y2={pad.top + plotH - y(t)}
                  stroke="var(--aui-border)"
                  strokeWidth={1}
                />
                <text
                  x={pad.left - 6}
                  y={pad.top + plotH - y(t) + 4}
                  textAnchor="end"
                  fontSize={CHART_TEXT_PX}
                  fill="var(--aui-muted)"
                  style={{ fontVariantNumeric: "tabular-nums" }}
                >
                  {t}
                </text>
              </g>
            ))}
            {buckets.map((b, i) => {
              const x = pad.left + i * slot + (slot - bar) / 2;
              let base = pad.top + plotH;
              const parts = series.filter((s) => b[s.key] > 0);
              return (
                // biome-ignore lint/a11y/noStaticElementInteractions: hover reveals a tooltip; the same values are in the table below
                <g
                  key={b.start}
                  onMouseEnter={() => setHover(i)}
                  onMouseLeave={() => setHover(null)}
                >
                  {/* The hit target is the whole slot, not the thin bar. */}
                  <rect
                    x={pad.left + i * slot}
                    y={pad.top}
                    width={slot}
                    height={plotH}
                    fill="transparent"
                  />
                  {parts.map((s, n) => {
                    // A 2px gap in the surface color separates touching segments.
                    const h = Math.max(y(b[s.key]) - (n > 0 ? 2 : 0), 1);
                    base -= h + (n > 0 ? 2 : 0);
                    const top = n === parts.length - 1;
                    return (
                      <path
                        key={s.key}
                        d={segment(x, base, bar, h, top ? Math.min(4, h, bar / 2) : 0)}
                        fill={s.fill}
                        opacity={hover === null || hover === i ? 1 : 0.45}
                      />
                    );
                  })}
                </g>
              );
            })}
            {labels.map((l) => (
              <text
                key={l.index}
                x={l.x}
                y={H - 6}
                textAnchor="middle"
                fontSize={CHART_TEXT_PX}
                fill="var(--aui-muted)"
                style={{ fontVariantNumeric: "tabular-nums" }}
              >
                {l.text}
              </text>
            ))}
          </svg>
        )}
      </div>
      {hovered && hover !== null && (
        <div
          className="aui-glass pointer-events-none absolute top-1 rounded-aui px-2.5 py-1.5 text-aui-xs text-aui-fg shadow-aui-pop"
          style={{
            left: `${((pad.left + hover * slot + slot / 2) / W) * 100}%`,
            transform: hover > buckets.length / 2 ? "translateX(-105%)" : "translateX(8px)",
          }}
        >
          <div className="pb-0.5 font-medium">
            {new Date(hovered.start).toLocaleString(undefined, {
              month: "short",
              day: "numeric",
              hour: "2-digit",
              minute: "2-digit",
            })}
          </div>
          {series.map((s) => (
            <div key={s.key} className="flex items-center gap-1.5">
              <span aria-hidden className="size-2 rounded-sm" style={{ background: s.fill }} />
              {s.label}
              <span className="ml-auto pl-3 tabular-nums">{hovered[s.key]}</span>
            </div>
          ))}
        </div>
      )}
      <ul className="flex flex-wrap gap-x-4 gap-y-1 pt-2">
        {series.map((s) => (
          <li key={s.key} className="flex items-center gap-1.5 text-aui-xs text-aui-muted">
            <span aria-hidden className="size-2 rounded-sm" style={{ background: s.fill }} />
            {s.label}
          </li>
        ))}
      </ul>
    </div>
  );
}

/** A column segment: square at the bottom, rounded at the top when r > 0. */
function segment(x: number, y: number, w: number, h: number, r: number): string {
  return `M${x},${y + h} V${y + r} Q${x},${y} ${x + r},${y} H${x + w - r} Q${x + w},${y} ${x + w},${y + r} V${y + h} Z`;
}

/** One measure per row, on one scale, so rows compare by length. */
function Breakdown({
  title,
  groups,
  onPick,
}: {
  title: string;
  groups: Group[];
  onPick?: (name: string) => void;
}) {
  const max = Math.max(...groups.map((g) => g.runs), 1);
  return (
    <section className={card}>
      <h2 className="pb-2 text-aui-sm font-medium text-aui-fg">{title}</h2>
      {groups.length === 0 ? (
        <Empty inline title="Nothing ran in this window." />
      ) : (
        <table className="w-full text-aui-sm">
          <thead>
            <tr className="text-left text-aui-2xs text-aui-muted">
              <th className="pb-1 font-medium">Name</th>
              <th className="w-2/5 pb-1 font-medium">Runs</th>
              <th className="pb-1 text-right font-medium">Success</th>
              <th className="pb-1 text-right font-medium">p50</th>
              <th className="pb-1 text-right font-medium">p95</th>
              <th className="pb-1 text-right font-medium">Spend</th>
            </tr>
          </thead>
          <tbody>
            {groups.map((g) => (
              <tr key={g.name} className="border-aui-border border-t">
                <td className="py-1.5 pr-2">
                  {onPick ? (
                    <button type="button" onClick={() => onPick(g.name)} className={textLink}>
                      {g.name}
                    </button>
                  ) : (
                    g.name
                  )}
                </td>
                <td className="py-1.5 pr-3">
                  <span className="flex items-center gap-2">
                    <span
                      aria-hidden
                      className="h-2 rounded-r-aui-sm bg-[var(--humagen-ink)]"
                      style={{
                        width: `${Math.max((100 * g.runs) / max, 1.5)}%`,
                        maxWidth: "calc(100% - 2.5rem)",
                      }}
                    />
                    <span className="tabular-nums text-aui-fg">{g.runs}</span>
                    {g.failed > 0 && (
                      <span className="text-aui-xs text-aui-muted">{g.failed} failed</span>
                    )}
                  </span>
                </td>
                <td className="py-1.5 text-right tabular-nums">{rate(g)}</td>
                <td className="py-1.5 text-right tabular-nums text-aui-muted">
                  {g.p50_ms ? took(g.p50_ms) : "–"}
                </td>
                <td className="py-1.5 text-right tabular-nums text-aui-muted">
                  {g.p95_ms ? took(g.p95_ms) : "–"}
                </td>
                <td className="py-1.5 text-right tabular-nums text-aui-muted" title={spendNote(g)}>
                  {g.usage?.model_calls
                    ? `${usd(g.usage.spend)}${g.usage.unpriced_calls || g.usage.other_currency_runs ? "+" : ""}`
                    : "–"}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </section>
  );
}

/** The type filters, each a list of type prefixes. "" is every event. */
const typeFilters: { value: string; label: string; prefixes: readonly string[] }[] = [
  { value: "", label: "All events", prefixes: [] },
  { value: "run.state", label: "Run state changes", prefixes: runStateTypes },
  ...[
    "run.failed.v1",
    "run.completed.v1",
    "run.delta.tool",
    "run.delta.text",
    "run.action.taken",
  ].map((t) => ({
    value: t,
    label: t,
    prefixes: [t],
  })),
];

/** Ask the journal what happened. */
function Journal({
  window,
  agents,
  agent,
  onAgent,
  onOpenRun,
}: {
  window: string;
  agents: Revision[];
  agent: string;
  onAgent: (name: string) => void;
  onOpenRun: (id: string) => void;
}) {
  const [type, setType] = useState("run.state");
  const [text, setText] = useState("");
  const [entries, setEntries] = useState<Entry[] | null>(null);

  const search = useCallback(() => {
    const params: Record<string, string | string[]> = { window, limit: "100" };
    if (agent) params.agent = agent;
    const prefixes = typeFilters.find((f) => f.value === type)?.prefixes ?? [];
    if (prefixes.length > 0) params.type = [...prefixes];
    if (text.trim()) params.q = text.trim();
    api
      .journal(params)
      .then(setEntries)
      .catch(() => setEntries([]));
  }, [window, agent, type, text]);

  // Filters apply as they change. Free text waits for Enter, so a search is
  // not sent per keystroke.
  // biome-ignore lint/correctness/useExhaustiveDependencies: text is applied on submit
  useEffect(search, [window, agent, type]);

  const submit = (e: FormEvent) => {
    e.preventDefault();
    search();
  };

  return (
    <section className={card}>
      <h2 className="text-aui-sm font-medium text-aui-fg">What happened</h2>
      <p className="pb-3 text-aui-xs text-aui-muted">
        Every event agents published in this window, newest first. Held in memory, so it starts
        empty after a restart.
      </p>
      <form onSubmit={submit} className="flex flex-wrap items-center gap-2 pb-3">
        <Menu
          label="Agent"
          className="w-44"
          value={agent}
          options={agentOptions(
            agents.map((a) => a.spec.name),
            "All agents",
          )}
          onChange={onAgent}
        />
        <Menu
          label="Event type"
          className="w-48"
          value={type}
          options={typeFilters.map(({ value, label }) => ({ value, label }))}
          onChange={setType}
        />
        <input
          aria-label="Contains"
          className={`${field} min-w-40 flex-1`}
          placeholder="Contains text, such as an error"
          value={text}
          onChange={(e) => setText(e.target.value)}
        />
        <button type="submit" className={button}>
          Search
        </button>
      </form>
      {entries === null ? null : entries.length === 0 ? (
        <Empty inline title="No events match." />
      ) : (
        // Out into the card's padding, so the last column's Open run has room for its focus ring
        // inside the scroller, and the table stays where it was.
        <div className="aui-scroll -mx-2 max-h-96 overflow-y-auto px-2">
          <table className="w-full text-aui-xs">
            <thead className="sticky top-0 bg-aui-surface">
              <tr className="text-left text-aui-2xs text-aui-muted">
                <th className="pb-1 font-medium">When</th>
                <th className="pb-1 font-medium">Agent</th>
                <th className="pb-1 font-medium">Event</th>
                <th className="pb-1 font-medium">Detail</th>
                <th className="pb-1" />
              </tr>
            </thead>
            <tbody>
              {entries.map((e) => (
                <tr key={`${e.run_id}:${e.seq}`} className="border-aui-border border-t align-top">
                  <td className="whitespace-nowrap py-1.5 pr-3 tabular-nums text-aui-muted">
                    {new Date(e.at).toLocaleTimeString(undefined, { hour12: false })}
                  </td>
                  <td className="py-1.5 pr-3 text-aui-fg">{e.agent}</td>
                  <td className="whitespace-nowrap py-1.5 pr-3 font-aui-mono text-aui-muted">
                    {e.type}
                  </td>
                  <td className="max-w-0 w-full truncate py-1.5 pr-3 text-aui-fg" title={e.detail}>
                    {e.detail}
                  </td>
                  <td className="py-1.5 text-right">
                    <button
                      type="button"
                      onClick={() => onOpenRun(e.run_id)}
                      className={`${textLink} whitespace-nowrap`}
                    >
                      Open run
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </section>
  );
}

export function Analytics({
  agents,
  openAlerts,
  tick,
  onOpenRun,
  embedded = false,
}: {
  agents: Revision[];
  openAlerts: number;
  /** Changes whenever a run starts or ends, so the page stays current. */
  tick: number;
  onOpenRun: (id: string) => void;
  /** Drawn inside another page, which already has the title. */
  embedded?: boolean;
}) {
  const [win, setWin] = useState("1h");
  const [agent, setAgent] = useState("");
  const [summary, setSummary] = useState<Summary | null>(null);
  const [table, setTable] = useState(false);

  // biome-ignore lint/correctness/useExhaustiveDependencies: tick is the refresh signal
  useEffect(() => {
    let live = true;
    api
      .analytics(win)
      .then((s) => live && setSummary(s))
      .catch(() => {});
    return () => {
      live = false;
    };
  }, [win, tick]);

  const wide = win === "168h";
  const t = summary?.total;

  const Shell = embedded ? Inline : Page;
  return (
    <Shell
      title="Analytics"
      lede="How runs are going: volume, outcomes and duration, then the events behind them."
      actions={<Segmented label="Time range" value={win} options={windows} onChange={setWin} />}
    >
      {!summary || !t ? (
        <SkeletonRows count={5} height="3rem" />
      ) : (
        <>
          <div className={figures}>
            <Stat
              label="Runs"
              value={String(t.runs)}
              note={`${summary.delegated} called by another agent`}
            />
            <Stat
              label="Success rate"
              value={rate(t)}
              note={`${t.failed} failed, ${t.stopped} stopped, ${t.active} in flight`}
            />
            <Stat
              label="Median duration"
              value={t.p50_ms ? took(t.p50_ms) : "–"}
              note="Of runs that ended"
            />
            <Stat
              label="95th percentile"
              value={t.p95_ms ? took(t.p95_ms) : "–"}
              note="Of runs that ended"
            />
            <Stat label="Spend" value={usd(t.usage?.spend ?? 0)} note={spendNote(t)} />
            <Stat
              label="Tokens"
              value={(t.usage?.tokens ?? 0).toLocaleString()}
              note={`Over ${(t.usage?.model_calls ?? 0).toLocaleString()} model calls`}
            />
            <Stat label="Open alerts" value={String(openAlerts)} note="Across all time" />
          </div>

          <Burn tick={tick} />

          <section className={card}>
            <div className="flex items-center justify-between pb-2">
              <h2 className="text-aui-sm font-medium text-aui-fg">Runs started, by outcome</h2>
              <button
                type="button"
                className={`${button} h-7 px-2 text-aui-xs`}
                aria-pressed={table}
                onClick={() => setTable(!table)}
              >
                {table ? "Show Chart" : "Show Table"}
              </button>
            </div>
            {t.runs === 0 ? (
              <div className="py-8 text-center">
                <Empty inline title="Nothing ran in this window." />
              </div>
            ) : table ? (
              <div className="aui-scroll max-h-64 overflow-y-auto">
                <table className="w-full text-aui-xs tabular-nums">
                  <thead className="sticky top-0 bg-aui-surface text-left text-aui-2xs text-aui-muted">
                    <tr>
                      <th className="pb-1 font-medium">Interval</th>
                      <th className="pb-1 text-right font-medium">Completed</th>
                      <th className="pb-1 text-right font-medium">In flight</th>
                      <th className="pb-1 text-right font-medium">Failed</th>
                      <th className="pb-1 text-right font-medium">Stopped</th>
                    </tr>
                  </thead>
                  <tbody>
                    {summary.buckets
                      .filter((b) => b.completed + b.active + b.failed + b.stopped > 0)
                      .map((b) => (
                        <tr key={b.start} className="border-aui-border border-t">
                          <td className="py-1">{new Date(b.start).toLocaleString()}</td>
                          <td className="py-1 text-right">{b.completed}</td>
                          <td className="py-1 text-right">{b.active}</td>
                          <td className="py-1 text-right">{b.failed}</td>
                          <td className="py-1 text-right">{b.stopped}</td>
                        </tr>
                      ))}
                  </tbody>
                </table>
              </div>
            ) : (
              <RunsChart buckets={summary.buckets} wide={wide} />
            )}
          </section>

          <div className="grid grid-cols-1 gap-3 lg:grid-cols-2">
            <Breakdown title="By agent" groups={summary.by_agent} onPick={setAgent} />
            <Breakdown title="By origin" groups={summary.by_origin} />
          </div>

          {(summary.slowest ?? []).length > 0 && (
            <section className={card}>
              <h2 className="pb-2 text-aui-sm font-medium text-aui-fg">Slowest runs</h2>
              <ul>
                {(summary.slowest ?? []).map((r) => (
                  <li key={r.id} className="border-aui-border border-t first:border-t-0">
                    <button
                      type="button"
                      onClick={() => onOpenRun(r.id)}
                      className="flex w-full items-center gap-3 py-1.5 text-left text-aui-sm hover:bg-aui-hover focus-visible:outline-2 focus-visible:outline-aui-accent"
                    >
                      <span className="w-24 shrink-0 truncate font-medium text-aui-fg">
                        {r.agent}
                      </span>
                      <span className="min-w-0 flex-1 truncate text-aui-muted">{r.text}</span>
                      <Chip>{r.status === "failed" ? "Failed" : "Done"}</Chip>
                      <span className="w-16 shrink-0 text-right tabular-nums text-aui-fg">
                        {took(Date.parse(r.updated_at) - Date.parse(r.created_at))}
                      </span>
                    </button>
                  </li>
                ))}
              </ul>
            </section>
          )}

          <Journal
            window={win}
            agents={agents}
            agent={agent}
            onAgent={setAgent}
            onOpenRun={onOpenRun}
          />
        </>
      )}
    </Shell>
  );
}

/** The page's parts without its header, for when another page holds it. */
function Inline({
  actions,
  children,
}: {
  title: string;
  lede?: string;
  actions?: ReactNode;
  children: ReactNode;
}) {
  return (
    <div className="flex flex-col gap-6">
      {actions && <div className="flex justify-end">{actions}</div>}
      {children}
    </div>
  );
}
