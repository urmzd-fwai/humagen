import { defaultCopy } from "@humagen/components";
import { useEffect, useRef, useState } from "react";
import { coworking, type ProjectView } from "./api.ts";
import { agentShown } from "./branding.ts";
import { AgentCell, FilterSelect } from "./cards.tsx";
import { type Column, DataTable } from "./DataTable.tsx";
import { age } from "./format.ts";
import { useMarks } from "./marks.ts";
import { type ProjectRef, readableProject } from "./projects.ts";
import { href, type Route, SESSION_PLACES, type SessionPlaceFilter } from "./route.ts";
import { applyNamed, type SessionNews } from "./runNews.ts";
import { type BulkSessionAction, SessionBulkControls } from "./SessionBulkControls.tsx";
import { AlertMark } from "./SessionRow.tsx";
import {
  type AgentSessionSummary,
  type Alert,
  alertPriority,
  holdsAnAlertOnly,
  isRootSession,
  openAlert,
  orderAlerts,
  sessionCenter,
  sessionSource,
} from "./sessionCenter.ts";
import { useSessionSelection } from "./sessionSelection.ts";
import { needsYou, SessionRowMenu, SessionStatus, sessionLive } from "./sessionStatus.tsx";
import { useSessionStops } from "./sessionStops.tsx";
import { sessionSourceLink } from "./sourceLink.ts";
import { referenceOf } from "./trace.ts";
import {
  ago,
  button,
  Empty,
  LoadMore,
  Page,
  Problem,
  primary,
  SearchField,
  Segmented,
  SkeletonRows,
  textAction,
} from "./ui.tsx";

const places = defaultCopy.places;
const selectWords = defaultCopy.sessionSelection;
const supervision = defaultCopy.supervision;

/** Where a root session started, as the place filter names it. */
export function placeOfSession(s: AgentSessionSummary): SessionPlaceFilter | undefined {
  const where = sessionSource(s);
  return where === "Slack"
    ? "slack"
    : where === "GitHub"
      ? "github"
      : where === "Scheduled"
        ? "schedule"
        : where === "Console"
          ? "console"
          : s.parent.startsWith("slack://")
            ? "slack"
            : s.parent.startsWith("github://")
              ? "github"
              : s.parent.startsWith("schedule://")
                ? "schedule"
                : undefined;
}

const failure = (error: unknown) =>
  error instanceof Error ? error.message : "This could not be loaded. Try again.";
type SessionState = "working" | "waiting" | "done" | "failed" | "stopped" | "needs";

/**
 * Where a session started. A GitHub one links to its issue or pull request,
 * above the row's own link, so it opens GitHub and not the session.
 */
function SessionWhere({ session }: { session: AgentSessionSummary }) {
  const where = sessionSource(session);
  const link = sessionSourceLink(session.parent);
  if (!link?.url) return <>{where}</>;
  return (
    <a
      href={link.url}
      target="_blank"
      rel="noreferrer"
      title={link.label}
      aria-label={`${where}: ${link.label}`}
      className="relative z-10 rounded-aui-sm underline underline-offset-4 hover:text-aui-fg focus-visible:outline-2 focus-visible:outline-aui-accent"
    >
      {where}
    </a>
  );
}
/**
 * The Sessions table's columns: what it is, who answered, how it stands, where, when.
 * The title is the whole first cell, so the table's own width (DataTable) keeps it
 * readable; how a session stands, with any urgent alert, is Status.
 */
function sessionColumns(
  alerts: Alert[],
  projects: ProjectRef[],
  workspaceName?: string,
  stopping: (id: string) => boolean = () => false,
): Column<AgentSessionSummary>[] {
  return [
    {
      name: "Session",
      cell: (s) => s.title || agentShown(s.agent),
    },
    {
      name: "Agent",
      headingClassName: "!pl-[calc(1rem+26px)]",
      hide: "sm",
      cell: (s) => <AgentCell name={s.agent} shown={agentShown(s.agent)} />,
    },
    {
      name: "Status",
      cell: (s) => {
        const attention = orderAlerts(alerts.filter((a) => a.session === s.id && openAlert(a)))[0];
        return (
          // The table keeps the name's share (DataTable), so Status holds only what fits:
          // how the session stands, and on a wide table an urgent alert. One
          // Pill a row: a session that waits on the reader says so in its own Pill.
          <span data-status-cell className="flex min-w-0 items-center gap-2 overflow-hidden">
            <SessionStatus session={s} stopping={stopping(s.id)} />
            {attention && alertPriority(attention) === "urgent" && !needsYou(s.conversation) && (
              <span className="hidden @min-[52rem]:inline-flex">
                <AlertMark alert={attention} />
              </span>
            )}
          </span>
        );
      },
    },
    {
      name: "Project",
      hide: "md",
      cell: (s) => readableProject(s.project, projects, workspaceName),
    },
    { name: "Where", hide: "lg", cell: (s) => <SessionWhere session={s} /> },
    {
      name: "Updated",
      // In the fewest characters while the table is narrow (DES-096), in words once it is wide.
      cell: (s) => (
        <time dateTime={s.updated_at} title={ago(s.updated_at)}>
          <span className="@min-[60rem]:hidden">{age(s.updated_at)}</span>
          <span className="hidden @min-[60rem]:inline">{ago(s.updated_at)}</span>
        </time>
      ),
    },
  ];
}

export function SessionsPage({
  route,
  go,
  projects = [],
  workspaceName,
  alerts = [],
  tick,
  news,
  canWrite = false,
  onPin,
}: {
  route: Extract<Route, { page: "sessions" }>;
  go: (route: Route, opts?: { replace?: boolean }) => void;
  projects?: ProjectView[];
  workspaceName?: string;
  alerts?: Alert[];
  /** Changes when the list should be read again from its first page. */
  tick?: unknown;
  /**
   * Which sessions changed: only those are read again, by id with the
   * page's filters, and put in place. The first page is read again only
   * when the news says the list may have missed some.
   */
  news?: SessionNews;
  canWrite?: boolean;
  onPin?: (id: string, pin: boolean) => Promise<void>;
}) {
  const filtered = !!(
    route.status ||
    route.project ||
    route.q ||
    route.agent ||
    route.item ||
    route.place
  );
  const [retry, setRetry] = useState(0);
  const [sessions, setSessions] = useState<AgentSessionSummary[]>();
  const [next, setNext] = useState("");
  const [problem, setProblem] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [bulkBusy, setBulkBusy] = useState(false);
  const [removed, setRemoved] = useState<Set<string>>(() => new Set());
  const { marks, archive } = useMarks(true);
  const filters = {
    roots: "true",
    mine: "true",
    // What needs the reader is a waiting session whose question is theirs, read from its listing.
    ...(route.status ? { status: route.status === "needs" ? "waiting" : route.status } : {}),
    ...(route.project ? { project: route.project } : {}),
    ...(route.agent ? { agent: route.agent } : {}),
    // An item's sessions are the ones rooted at its address.
    ...(route.item ? { parent: route.item } : {}),
  };
  const key = JSON.stringify(filters);
  const loadedKey = useRef("");
  const currentKey = useRef(key);
  currentKey.current = key;
  const lastWhole = useRef(0);
  if (news?.whole) lastWhole.current = news.seq;
  const reread = lastWhole.current;
  // biome-ignore lint/correctness/useExhaustiveDependencies: the news is read once per seq
  useEffect(() => {
    if (!news || news.whole || news.sessions.length === 0) return;
    const asked = news.sessions;
    const forKey = key;
    sessionCenter
      .named(JSON.parse(forKey), asked)
      .then((found) => {
        if (currentKey.current !== forKey) return;
        setSessions((old) => old && applyNamed(old, asked, found.filter(isRootSession)));
      })
      // A read that failed leaves what is on screen until the next news.
      .catch(() => {});
  }, [news?.seq]);
  // biome-ignore lint/correctness/useExhaustiveDependencies: tick and the last whole news are reasons to read again
  useEffect(() => {
    let live = true;
    if (loadedKey.current !== key) {
      setSessions(undefined);
      setNext("");
    }
    loadedKey.current = key;
    setProblem(undefined);
    sessionCenter.sessions(JSON.parse(key)).then(
      (r) => {
        if (live) {
          setSessions(r.sessions.filter(isRootSession));
          setNext(r.next);
        }
      },
      (e) => {
        if (live) setProblem(failure(e));
      },
    );
    return () => {
      live = false;
    };
  }, [key, tick, reread, retry]);
  const more = async () => {
    setBusy(true);
    try {
      const r = await sessionCenter.sessions({ ...filters, after: next });
      if (currentKey.current !== key) return;
      setSessions((old) => [...(old ?? []), ...r.sessions.filter(isRootSession)]);
      setNext(r.next);
    } catch (e) {
      setProblem(failure(e));
    } finally {
      setBusy(false);
    }
  };
  // Newest first. An alert marks its session's row and does not move it; a
  // session that only holds an alert is in Alerts, not here.
  const shown = (sessions ?? []).filter(
    (s) =>
      !removed.has(s.id) &&
      !marks.archived.includes(s.id) &&
      (!route.project || s.project === route.project) &&
      !holdsAnAlertOnly(s.conversation) &&
      (!route.q || `${s.title} ${s.agent}`.toLowerCase().includes(route.q.toLowerCase())) &&
      (!route.place || placeOfSession(s) === route.place) &&
      (route.status !== "needs" || needsYou(s.conversation)),
  );
  shown.sort((a, b) => Date.parse(b.updated_at) - Date.parse(a.updated_at));
  const bulkScope = JSON.stringify([key, route.q, route.place]);
  const bulk = useSessionSelection(
    shown.map((s) => s.id),
    bulkScope,
  );
  // A row's Stop reads Stopping until the listing, which the run ledger decides, has nothing live.
  const live = (id: string) => {
    const s = sessions?.find((row) => row.id === id);
    return !!s && sessionLive(s);
  };
  const stops = useSessionStops(live);
  const stopOne = (s: AgentSessionSummary) => {
    setProblem(undefined);
    stops
      .stop(s.id)
      .catch((e) => setProblem(supervision.stopFailed(e instanceof Error ? e.message : String(e))));
  };
  const bulkAction: BulkSessionAction = async (action, id, destination) => {
    if (action === "stop") await stops.stop(id);
    else if (action === "archive" || action === "restore") await archive(id, action === "archive");
    else if (action === "pin" && onPin) await onPin(id, true);
    else if (action === "move" && destination !== undefined) {
      const moved = await coworking.move(id, destination);
      setSessions((rows) => rows?.map((s) => (s.id === id ? { ...s, project: moved.project } : s)));
    } else if (action === "delete") {
      await coworking.archive(id, true);
      setRemoved((ids) => new Set(ids).add(id));
    }
  };
  return (
    <Page title="Sessions">
      <div className="flex min-w-0 flex-col gap-2 @min-[55rem]:flex-row @min-[55rem]:items-center">
        <div className="flex min-w-0 flex-col gap-2 @min-[40rem]:flex-row @min-[40rem]:items-center @min-[55rem]:flex-1">
          <SearchField
            label="Search sessions"
            value={route.q ?? ""}
            // Typing replaces the address, so Back leaves the page rather than each letter.
            onChange={(q) => go({ ...route, q: q || undefined }, { replace: true })}
            placeholder="Search by title or agent"
            className="min-w-0 @min-[40rem]:flex-1"
          />
          <Segmented<SessionState | "any">
            label="Session state"
            value={route.status ?? "any"}
            options={[
              { id: "any", label: "Any" },
              { id: "needs", label: supervision.filters.needsYou },
              { id: "working", label: "Working" },
              { id: "waiting", label: "Waiting" },
              { id: "done", label: "Done" },
              { id: "failed", label: "Failed" },
              { id: "stopped", label: supervision.filters.stopped },
            ]}
            onChange={(v) => go({ ...route, status: v === "any" ? undefined : v })}
          />
        </div>
        <div className="flex min-w-0 gap-2 @min-[55rem]:shrink-0 [&>button]:min-w-0 [&>button]:flex-1 @min-[55rem]:[&>button]:w-32 @min-[55rem]:[&>button]:flex-none">
          <FilterSelect
            label={places.label}
            value={route.place ?? ""}
            onChange={(v) =>
              go({
                ...route,
                place: (SESSION_PLACES as readonly string[]).includes(v)
                  ? (v as SessionPlaceFilter)
                  : undefined,
              })
            }
            options={[
              { value: "", label: places.any },
              ...SESSION_PLACES.map((p) => ({ value: p, label: places[p] })),
            ]}
          />
          {projects.length > 1 && (
            <FilterSelect
              label="Session project"
              value={route.project ?? ""}
              onChange={(v) => go({ ...route, project: v || undefined })}
              options={[
                { value: "", label: "All projects" },
                ...projects.map((p) => ({
                  value: p.name,
                  label: readableProject(p.name, projects, workspaceName),
                })),
              ]}
            />
          )}
        </div>
      </div>
      {route.item && (
        <span className="inline-flex items-center gap-2 text-aui-sm">
          <a
            href={href({ page: "item", address: route.item })}
            onClick={(event) => {
              event.preventDefault();
              if (route.item) go({ page: "item", address: route.item });
            }}
            className="rounded-aui underline decoration-aui-border underline-offset-2 hover:text-aui-fg focus-visible:outline-2 focus-visible:outline-aui-accent"
          >
            {places.item(referenceOf(route.item).label)}
          </a>
          <button
            type="button"
            className={textAction}
            onClick={() => go({ ...route, item: undefined })}
          >
            {places.clearItem}
          </button>
        </span>
      )}
      <Problem message={problem ?? stops.problem ?? null} />
      <div className="sticky top-0 z-10 bg-aui-bg empty:hidden">
        <SessionBulkControls
          key={bulkScope}
          visible={bulk.active && shown.length > 0}
          picked={bulk.picked}
          all={bulk.all}
          canWrite={canWrite}
          canPin={!!onPin}
          projects={projects}
          onAll={bulk.selectAll}
          onClear={bulk.clear}
          onComplete={bulk.complete}
          onBusy={setBulkBusy}
          act={bulkAction}
          live={live}
        />
      </div>
      {!sessions && !problem ? (
        <SkeletonRows count={4} />
      ) : shown.length ? (
        <DataTable
          label="Sessions"
          rows={shown}
          rowKey={(s) => s.id}
          columns={sessionColumns(alerts, projects, workspaceName, stops.stopping)}
          control={
            canWrite
              ? (s) =>
                  sessionLive(s) ? (
                    <SessionRowMenu
                      title={s.title || agentShown(s.agent)}
                      stopping={stops.stopping(s.id)}
                      onStop={() => stopOne(s)}
                    />
                  ) : null
              : undefined
          }
          controlLabel={supervision.stop}
          // A narrow table gives the name the room: a selection's Stop still ends work there.
          controlHide="sm"
          selection={{
            selected: (s) => bulk.picked.includes(s.id),
            header: (
              <label className="flex min-h-11 w-11 cursor-pointer items-center justify-center">
                <input
                  type="checkbox"
                  aria-label={selectWords.selectLoaded}
                  checked={bulk.all}
                  disabled={bulkBusy}
                  className="size-4 accent-aui-accent"
                  ref={(box) => {
                    if (box) box.indeterminate = bulk.picked.length > 0 && !bulk.all;
                  }}
                  onChange={bulk.selectAll}
                />
              </label>
            ),
            row: (s) => (
              <label className="flex min-h-11 w-11 cursor-pointer items-center justify-center">
                <input
                  type="checkbox"
                  aria-label={selectWords.select(s.title || agentShown(s.agent))}
                  disabled={bulkBusy}
                  checked={bulk.picked.includes(s.id)}
                  className="size-4 accent-aui-accent"
                  onChange={(event) =>
                    bulk.select(
                      s.id,
                      "shiftKey" in event.nativeEvent && event.nativeEvent.shiftKey === true,
                      event.currentTarget.checked,
                    )
                  }
                />
              </label>
            ),
          }}
          link={(s) => ({
            href: href({ page: "conversation", id: s.id }),
            onOpen: () => go({ page: "conversation", id: s.id }),
          })}
        />
      ) : problem ? (
        <div>
          <button type="button" className={button} onClick={() => setRetry((i) => i + 1)}>
            Try Again
          </button>
        </div>
      ) : filtered ? (
        <Empty
          title="No sessions match these filters."
          action={
            <button
              type="button"
              className={button}
              onClick={() => go({ page: "sessions" }, { replace: true })}
            >
              Clear Filters
            </button>
          }
        />
      ) : (
        <Empty
          title="No sessions yet"
          action={
            canWrite ? (
              <button type="button" className={primary} onClick={() => go({ page: "new" })}>
                {defaultCopy.navigation.newSession}
              </button>
            ) : undefined
          }
        >
          {canWrite
            ? "Start a session to give an agent a task and follow its progress here."
            : "Sessions you can view will appear here."}
        </Empty>
      )}
      {next && <LoadMore busy={busy} onMore={() => void more()} />}
    </Page>
  );
}
