import { defaultCopy } from "@humagen/components";
import { ChevronRightIcon, DownloadIcon, RefreshIcon } from "@humagen/renderweb";
import { Badge } from "@humagen/renderweb/ui/badge";
import { Button } from "@humagen/renderweb/ui/button";
import { DateRangePicker } from "@humagen/renderweb/ui/date-range-picker";
import { Input } from "@humagen/renderweb/ui/input";
import { Label } from "@humagen/renderweb/ui/label";
import { NativeSelect } from "@humagen/renderweb/ui/native-select";
import { useEffect, useId, useRef, useState } from "react";
import type { AuditRecord } from "../../../packages/client/src/generated/types.ts";
import { api, type ReadAuditRecord } from "./api.ts";
import { auditCSV, changesBeside } from "./audit.ts";
import { ReadAudit } from "./ReadAudit.tsx";
import { href } from "./route.ts";
import { Count, Empty, LoadMore, MoreMenu, Page, Problem, Section, SkeletonRows } from "./ui.tsx";

/**
 * Workspace changes and authorized break-glass reads on one Audit page.
 */
export function Audit({
  reads = false,
}: {
  /** Shows break-glass reads, for an admin. */
  reads?: boolean;
}) {
  const [rows, setRows] = useState<AuditRecord[] | null>(null);
  // The cursor of the page after the rows on view, null when they are all the window holds.
  const [next, setNext] = useState<string | null>(null);
  const [more, setMore] = useState(false);
  const [moreFailed, setMoreFailed] = useState(false);
  // Which read the rows on view came from: a page read for an older query or refresh is dropped.
  const read = useRef(0);
  const [listed, setListed] = useState<ReadAuditRecord[]>([]);
  const [failed, setFailed] = useState(false);
  const [query, setQuery] = useState<Record<string, string>>({});
  const [actor, setActor] = useState("");
  const [domain, setDomain] = useState("");
  const [from, setFrom] = useState("");
  const [to, setTo] = useState("");
  const [invalidRange, setInvalidRange] = useState(false);
  const [refresh, setRefresh] = useState(0);
  // On a phone, or in a column too narrow for two fields side by side, the filters fold behind
  // one control, so the first record is on the first screen. `filter-row` (styles.css) is the
  // one rule for where they stand open: the fields, Filter and More all follow it.
  const [unfolded, setUnfolded] = useState(false);
  const filter = useRef<HTMLButtonElement>(null);
  const fields = useId();
  const copy = defaultCopy.audit;
  useEffect(() => {
    let live = true;
    const n = ++read.current;
    setFailed(false);
    setRows(null);
    setNext(null);
    setMore(false);
    setMoreFailed(false);
    api
      .audit(query)
      .then((page) => {
        if (!live) return;
        setRows(page.records);
        setNext(page.next ?? null);
      })
      .catch(() => {
        if (live && n === read.current) setFailed(true);
      });
    return () => {
      live = false;
    };
  }, [query, refresh]);
  // The page after the rows on view, in the same window and filters.
  const loadMore = () => {
    if (!next || more) return;
    const n = read.current;
    setMore(true);
    setMoreFailed(false);
    api
      .audit({ ...query, before: next })
      .then((page) => {
        if (n !== read.current) return;
        // A record already on view is not listed twice.
        setRows((was) => {
          const seen = new Set((was ?? []).map((row) => row.id));
          return [...(was ?? []), ...page.records.filter((row) => !seen.has(row.id))];
        });
        setNext(page.next ?? null);
      })
      .catch(() => {
        if (n === read.current) setMoreFailed(true);
      })
      .finally(() => {
        if (n === read.current) setMore(false);
      });
  };
  const apply = () => {
    try {
      const end = to ? new Date(to) : new Date();
      const start = from ? new Date(from) : new Date(end.getTime() - 24 * 60 * 60 * 1000);
      const duration = end.getTime() - start.getTime();
      if (!Number.isFinite(duration) || duration <= 0 || duration > 31 * 24 * 60 * 60 * 1000)
        throw new Error("range");
      setInvalidRange(false);
      setQuery({
        ...(actor.trim() ? { actor: actor.trim() } : {}),
        ...(domain ? { resource: domain } : {}),
        ...(from ? { from: start.toISOString() } : {}),
        ...(to ? { to: end.toISOString() } : {}),
      });
      // Applying folds the fields again and hands focus back to the control that opened them,
      // which takes it only where it shows.
      setUnfolded(false);
      filter.current?.focus();
    } catch {
      setInvalidRange(true);
    }
  };
  // A read the section above lists is not a second row here. The export keeps every row.
  const changes = rows && reads ? changesBeside(rows, listed) : rows;
  // How many filters the list on view was read with: an actor, a domain, a date range.
  const applied =
    Number("actor" in query) +
    Number("resource" in query) +
    Number("from" in query || "to" in query);
  // More of the window follows the rows on view: they are not counted, and Load More reads on.
  const paged = next !== null;
  const download = () => {
    if (!rows) return;
    const url = URL.createObjectURL(
      new Blob([auditCSV(rows, copy.csvColumns)], { type: "text/csv;charset=utf-8" }),
    );
    const anchor = document.createElement("a");
    anchor.href = url;
    anchor.download = "humagen-audit.csv";
    anchor.click();
    URL.revokeObjectURL(url);
  };
  const reload = () => setRefresh((value) => value + 1);
  const exportable = !!rows?.length && !failed;
  const resource = (row: AuditRecord) =>
    row.resource === "memory"
      ? `/library/memory?${new URLSearchParams({ scope: row.scope === "agent" ? "agent" : row.scope === "project" ? (row.project ? "project" : "workspace") : "personal", owner: row.agent ?? row.project ?? "" })}`
      : row.thread
        ? href({ page: "conversation", id: row.thread })
        : row.agent
          ? href({ page: "agent", name: row.agent, tab: "prompt" })
          : row.resource === "source"
            ? href({ page: "context", source: row.resource_id, tab: "documents" })
            : row.resource === "skill"
              ? `/library/skills?${new URLSearchParams({ scope: row.scope, project: row.project ?? "", skill: row.resource_id })}`
              : row.scope === "project"
                ? href({ page: "project", name: row.project ?? "" })
                : undefined;
  const humanize = (value: string) =>
    value.replace(/[_.:-]+/g, " ").replace(/^./, (letter) => letter.toUpperCase());
  return (
    <Page title={copy.title}>
      {reads && <ReadAudit onListed={setListed} tick={refresh} />}
      <Section
        box
        title={copy.changes}
        count={paged ? undefined : changes?.length}
        actions={
          <>
            <span className="flex items-center gap-2 filter-row:hidden">
              <Button
                ref={filter}
                variant="outline"
                size="sm"
                aria-expanded={unfolded}
                aria-controls={fields}
                className="aria-expanded:bg-accent aria-expanded:text-accent-foreground dark:aria-expanded:bg-input/50"
                onClick={() => setUnfolded((value) => !value)}
              >
                {copy.filter}
                {applied > 0 && <Count n={applied} />}
              </Button>
              <MoreMenu
                items={[
                  { label: copy.refresh, icon: <RefreshIcon size={16} />, onSelect: reload },
                  {
                    label: copy.export,
                    icon: <DownloadIcon size={16} />,
                    disabled: !exportable,
                    onSelect: download,
                  },
                ]}
              />
            </span>
            <span className="hidden items-center gap-2 filter-row:flex">
              <Button variant="ghost" size="sm" onClick={reload}>
                <RefreshIcon aria-hidden="true" />
                {copy.refresh}
              </Button>
              <Button variant="outline" size="sm" disabled={!exportable} onClick={download}>
                <DownloadIcon aria-hidden="true" />
                {copy.export}
              </Button>
            </span>
          </>
        }
      >
        <form
          id={fields}
          onSubmit={(event) => {
            event.preventDefault();
            apply();
          }}
          className={`${unfolded ? "grid" : "hidden filter-row:grid"} grid-cols-1 gap-3 filter-row:grid-cols-2 filter-row:@2xl:grid-cols-[1fr_1fr_1.5fr_auto] filter-row:@2xl:items-end`}
        >
          <div className="space-y-2">
            <Label htmlFor="audit-actor">{copy.actor}</Label>
            <Input
              id="audit-actor"
              maxLength={512}
              value={actor}
              onChange={(event) => setActor(event.target.value)}
            />
          </div>
          <div className="space-y-2">
            <Label htmlFor="audit-domain">{copy.domain}</Label>
            <NativeSelect
              id="audit-domain"
              value={domain}
              onChange={(event) => setDomain(event.target.value)}
            >
              <option value="">{copy.allDomains}</option>
              {Object.entries(copy.domains).map(([value, label]) => (
                <option key={value} value={value}>
                  {label}
                </option>
              ))}
            </NativeSelect>
          </div>
          <div className="space-y-2">
            <Label>{copy.dateRange}</Label>
            <DateRangePicker
              from={from}
              to={to}
              onChange={(start, end) => {
                setFrom(start);
                setTo(end);
                setInvalidRange(false);
              }}
              labels={{
                label: copy.dateRange,
                empty: copy.rangeDefault,
                from: copy.from,
                to: copy.to,
                time: copy.time,
                clear: copy.clearRange,
              }}
            />
          </div>
          <Button type="submit">{copy.apply}</Button>
        </form>
        {invalidRange && <Problem message={copy.invalidRange} />}
        {failed ? (
          <Problem message={copy.failed} />
        ) : !changes ? (
          <SkeletonRows count={3} />
        ) : changes.length === 0 ? (
          // Every record read so far is a read listed above; older ones may be changes.
          <Empty inline title={paged ? copy.hiddenByReads : copy.empty} />
        ) : (
          <ol className="-mx-4 divide-y divide-[var(--humagen-rule)] border-[var(--humagen-rule)] border-t">
            {changes.map((row) => (
              <li key={row.id} className="min-w-0 break-words px-4 py-3">
                <div className="flex flex-wrap items-start justify-between gap-2 @md:flex-nowrap">
                  <div className="min-w-48 flex-1 @md:min-w-0">
                    <h3 className="text-sm font-medium">{humanize(row.action)}</h3>
                    <div className="mt-1 flex min-w-0 flex-wrap gap-x-3 gap-y-1 text-sm text-aui-muted [&>span]:min-w-0 [&>span]:[overflow-wrap:anywhere]">
                      <span>{row.actor}</span>
                      {row.project && <span>{row.project}</span>}
                      <time dateTime={row.at}>{new Date(row.at).toLocaleString()}</time>
                    </div>
                  </div>
                  <div className="flex shrink-0 items-center gap-2">
                    <Badge
                      variant="outline"
                      className={
                        row.outcome === "failed"
                          ? "text-aui-bad"
                          : row.outcome === "pending"
                            ? "text-aui-warn"
                            : "text-aui-muted"
                      }
                    >
                      {copy.outcomes[row.outcome] ?? row.outcome}
                    </Badge>
                    {resource(row) && (
                      <Button asChild variant="ghost" size="sm">
                        <a href={resource(row)}>
                          {copy.open}
                          <ChevronRightIcon aria-hidden="true" />
                        </a>
                      </Button>
                    )}
                  </div>
                </div>
                <details className="group mt-1">
                  <summary className="flex w-fit cursor-pointer list-none items-center rounded-md text-xs text-aui-muted focus-visible:outline-2 focus-visible:outline-aui-accent">
                    <span className="inline-flex min-h-9 items-center gap-1 pointer-coarse:min-h-11">
                      <ChevronRightIcon
                        aria-hidden="true"
                        className="size-3.5 transition-transform group-open:rotate-90"
                      />
                      {copy.details}
                    </span>
                  </summary>
                  <dl className="mt-1 grid gap-2 rounded-lg bg-aui-muted/5 p-3 text-xs sm:grid-cols-2">
                    {[
                      [copy.eventID, row.id],
                      [copy.resourceID, row.resource_id],
                      [copy.domain, `${row.resource} / ${row.scope}`],
                      [copy.route, row.route],
                      [copy.rule, row.rule],
                    ].map(([label, value]) =>
                      value ? (
                        <div key={label} className="min-w-0">
                          <dt className="text-aui-muted">{label}</dt>
                          <dd className="mt-1 break-all font-aui-mono">{value}</dd>
                        </div>
                      ) : null,
                    )}
                  </dl>
                  {(
                    [
                      [copy.before, row.before],
                      [copy.after, row.after],
                    ] as const
                  ).map(([label, fields]) =>
                    fields && Object.keys(fields).length > 0 ? (
                      <details
                        key={label}
                        className="mt-2 rounded-lg border border-aui-border px-3"
                      >
                        <summary className="cursor-pointer py-3 text-xs font-medium focus-visible:outline-2 focus-visible:outline-aui-accent">
                          {label}
                        </summary>
                        <dl className="space-y-2 pb-3">
                          {Object.entries(fields).map(([key, value]) => (
                            <div key={key}>
                              <dt className="text-xs text-aui-muted">{key}</dt>
                              <dd className="mt-1 whitespace-pre-wrap text-sm">{value}</dd>
                            </div>
                          ))}
                        </dl>
                      </details>
                    ) : null,
                  )}
                </details>
              </li>
            ))}
          </ol>
        )}
        {moreFailed && <Problem message={copy.failed} />}
        {paged && !failed && changes && <LoadMore busy={more} onMore={loadMore} />}
      </Section>
    </Page>
  );
}
