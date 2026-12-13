import { defaultCopy } from "@humagen/components";
import { Button } from "@humagen/renderweb/ui/button";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@humagen/renderweb/ui/select";
import { useEffect, useId, useState } from "react";
import type {
  ProjectActionItems as Page,
  ProjectActionItem,
} from "../../../packages/client/src/generated/types.ts";
import { api, call, projectPath } from "./api.ts";
import { availableOf } from "./availability.ts";
import { agentShown } from "./branding.ts";
import { Pill } from "./cards.tsx";
import { ago } from "./format.ts";
import { href } from "./route.ts";
import { AgentMark, Empty, Problem, SkeletonRows } from "./ui.tsx";

const words = defaultCopy.projects.actionItems;

function actionItemsPath(project: string) {
  return `/api/v1/projects/${projectPath(project)}/action-items`;
}

function readActionItems(project: string, before?: string) {
  const query = before ? `?${new URLSearchParams({ before })}` : "";
  return call<Page>("GET", `${actionItemsPath(project)}${query}`);
}

function statusOf(item: ProjectActionItem) {
  switch (item.state) {
    case "result":
      return words.status.done;
    case "blocked":
      return words.status.blocked;
    case "cancelled":
      return words.status.cancelled;
    case "in_progress":
      return item.run_status === "parked" ? words.status.waiting : words.status.active;
    case "needs_person":
      return words.status.waiting;
    case "requested":
    case "accepted":
      return words.status.ready;
    default:
      // Not started: one its agent proposed among further follow-ups says so.
      return item.proposed ? words.status.proposed : words.status.open;
  }
}

/** A bug's report: who filed it and when, their note, and the details behind Show Details. */
function BugReport({ item }: { item: ProjectActionItem }) {
  const [open, setOpen] = useState(false);
  const id = useId();
  return (
    <div className="flex min-w-0 flex-col gap-1 text-aui-xs text-aui-muted">
      {item.note && <p className="whitespace-pre-line break-words text-aui-fg">{item.note}</p>}
      <p className="flex flex-wrap items-baseline gap-x-1.5">
        <span>
          {words.reportedBy(item.reported_by ?? "", item.reported_at ? ago(item.reported_at) : "")}
        </span>
        {item.details && (
          <>
            <span aria-hidden>·</span>
            <button
              type="button"
              aria-expanded={open}
              aria-controls={id}
              onClick={() => setOpen(!open)}
              className="rounded-sm underline-offset-2 hover:text-aui-fg hover:underline focus-visible:outline-2 focus-visible:outline-aui-accent pointer-coarse:min-h-11"
            >
              {open ? words.hideDetails : words.showDetails}
            </button>
          </>
        )}
      </p>
      {open && item.details && (
        <pre
          id={id}
          className="m-0 max-h-56 overflow-auto whitespace-pre-wrap rounded-aui-sm bg-aui-hover px-2.5 py-2 font-aui-mono text-aui-2xs text-aui-fg/85 [overflow-wrap:anywhere]"
        >
          {item.details}
        </pre>
      )}
    </div>
  );
}

function AssignAction({
  item,
  project,
  onStarted,
}: {
  item: ProjectActionItem;
  project: string;
  onStarted: (item: ProjectActionItem) => void;
}) {
  const [agents, setAgents] = useState<string[] | null>(item.agent ? [item.agent] : null);
  const [agent, setAgent] = useState(item.agent ?? "");
  const [problem, setProblem] = useState("");
  const [sending, setSending] = useState(false);

  useEffect(() => {
    if (item.agent) return;
    let live = true;
    Promise.all([api.projectAgents(project), api.agentList()])
      .then(([view, visible]) => {
        if (live) {
          setAgents(
            availableOf(
              visible.agents.map((a) => a.spec.name),
              view,
              visible.homes ?? {},
            ),
          );
        }
      })
      .catch(() => {
        if (live) setProblem(words.agentsFailed);
      });
    return () => {
      live = false;
    };
  }, [project, item.agent]);

  return (
    <form
      className="flex min-w-0 flex-col gap-2 pt-1"
      onSubmit={(event) => {
        event.preventDefault();
        if (!agent || sending) return;
        setSending(true);
        setProblem("");
        call<ProjectActionItem>(
          "POST",
          `${actionItemsPath(project)}/${encodeURIComponent(item.source_run)}/assign`,
          // The run's item by its id: a run can record several.
          { agent, item: item.id },
        )
          .then(onStarted)
          .catch((error) => {
            setProblem(error instanceof Error ? error.message : words.sendFailed);
          })
          .finally(() => setSending(false));
      }}
    >
      <div className="flex flex-wrap items-start gap-2">
        <Select
          value={agent}
          onValueChange={setAgent}
          disabled={!agents?.length || sending || !!item.agent}
        >
          <SelectTrigger aria-label={words.agent} className="min-w-0 flex-1">
            <SelectValue placeholder={words.agent} />
          </SelectTrigger>
          <SelectContent>
            {agents?.map((name) => (
              <SelectItem key={name} value={name}>
                <AgentMark name={name} size={16} />
                {agentShown(name)}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        <Button type="submit" disabled={!agent || sending}>
          {words.send}
        </Button>
      </div>
      {agents?.length === 0 && <p className="text-aui-xs text-aui-muted">{words.unavailable}</p>}
      {problem && <Problem message={problem} />}
    </form>
  );
}

export function ProjectActionItems({
  project,
  tick,
  onOpenThread,
}: {
  project: string;
  tick: number;
  onOpenThread: (id: string) => void;
}) {
  const [page, setPage] = useState<Page | null>(null);
  const [problem, setProblem] = useState("");
  const [loadingMore, setLoadingMore] = useState(false);
  const [selected, setSelected] = useState<string>();
  const [reads, setReads] = useState(0);
  // biome-ignore lint/correctness/useExhaustiveDependencies: tick and reads refresh recorded run outcomes.
  useEffect(() => {
    let live = true;
    readActionItems(project)
      .then((result) => {
        if (live) {
          setPage(result);
          setProblem("");
        }
      })
      .catch(() => {
        if (live) setProblem(words.failed);
      });
    return () => {
      live = false;
    };
  }, [project, tick, reads]);

  const addPage = () => {
    if (!page?.next || loadingMore) return;
    const cursor = page.next;
    setProblem("");
    setLoadingMore(true);
    readActionItems(project, cursor)
      .then((next) => {
        setPage((current) => {
          if (!current || current.next !== cursor) return current;
          const ids = new Set(current.items.map((item) => item.id));
          return {
            items: [...current.items, ...next.items.filter((item) => !ids.has(item.id))],
            next: next.next,
          };
        });
      })
      .catch(() => setProblem(words.failed))
      .finally(() => setLoadingMore(false));
  };

  async function closeBug(item: ProjectActionItem) {
    try {
      await call(
        "POST",
        `${actionItemsPath(project)}/${encodeURIComponent(item.source_run)}/close`,
      );
      setReads((n) => n + 1);
      setSelected(undefined);
    } catch (error) {
      setProblem(error instanceof Error ? error.message : words.failed);
    }
  }

  const renderItems = (items: ProjectActionItem[]) => (
    <ul className="divide-y divide-aui-border" aria-label={words.title}>
      {items.map((item) => (
        <li className="flex min-w-0 flex-col gap-1.5 py-2.5" key={item.id}>
          <div className="flex min-w-0 flex-wrap items-baseline justify-between gap-x-3 gap-y-1">
            <p className="min-w-0 flex-1 whitespace-pre-line break-words text-aui-sm text-aui-fg">
              {item.kind === "bug" && (
                <span className="mr-2 inline-flex align-[1px]">
                  <Pill tone="bad" size="compact">
                    {words.bug}
                  </Pill>
                </span>
              )}
              {item.text}
            </p>
            <span
              className={
                item.state === "blocked" || item.run_status === "parked"
                  ? "text-aui-xs text-aui-warn"
                  : "text-aui-xs text-aui-muted"
              }
            >
              {statusOf(item)}
            </span>
          </div>
          {item.kind === "bug" && <BugReport item={item} />}
          <div className="flex min-w-0 items-center gap-3">
            <a
              aria-label={`${words.source}: ${item.title}`}
              className="min-w-0 truncate rounded-sm py-[3px] text-aui-xs text-aui-muted underline-offset-2 pointer-coarse:py-[13px] hover:underline focus-visible:outline-2 focus-visible:outline-aui-accent"
              href={href({ page: "conversation", id: item.thread })}
              onClick={(event) => {
                if (
                  event.button !== 0 ||
                  event.metaKey ||
                  event.ctrlKey ||
                  event.shiftKey ||
                  event.altKey
                )
                  return;
                event.preventDefault();
                onOpenThread(item.thread);
              }}
            >
              {item.title}
            </a>
            {item.agent && (
              <span className="ml-auto truncate text-aui-xs text-aui-muted">
                {agentShown(item.agent)}
              </span>
            )}
            {item.kind === "bug" && item.can_start && (
              <Button size="sm" variant="ghost" onClick={() => closeBug(item)}>
                {defaultCopy.attention.markDone}
              </Button>
            )}
            {item.can_start && (
              <Button
                size="sm"
                variant="ghost"
                onClick={() => setSelected(selected === item.id ? undefined : item.id)}
                aria-expanded={selected === item.id}
              >
                {item.agent ? words.send : words.assign}
              </Button>
            )}
          </div>
          {item.can_start && selected === item.id && (
            <AssignAction
              item={item}
              project={project}
              onStarted={(updated) => {
                setSelected(undefined);
                setPage(
                  (current) =>
                    current && {
                      ...current,
                      items: current.items.map((i) => (i.id === updated.id ? updated : i)),
                    },
                );
              }}
            />
          )}
        </li>
      ))}
    </ul>
  );
  const open = page?.items.filter((i) => i.state !== "result" && i.state !== "cancelled") ?? [];
  const completed =
    page?.items.filter((i) => i.state === "result" || i.state === "cancelled") ?? [];

  return (
    <section id="action-items" aria-label={words.title} className="min-w-0 scroll-mt-4">
      <h2 className="mb-2 text-aui-base font-medium">{words.title}</h2>
      {problem && (
        <div className="flex flex-wrap items-center gap-2">
          <Problem message={problem} />
          <Button size="sm" variant="ghost" onClick={() => setReads((n) => n + 1)}>
            {defaultCopy.retry}
          </Button>
        </div>
      )}
      {!page && !problem && <SkeletonRows count={2} />}
      {page && page.items.length === 0 && <Empty inline title={words.empty} />}
      {open.length > 0 && renderItems(open)}
      {completed.length > 0 && (
        <details className="text-aui-sm text-aui-muted">
          <summary className="cursor-pointer py-2">
            {words.completed} ({completed.length})
          </summary>
          {renderItems(completed)}
        </details>
      )}
      {page?.next && (
        <Button variant="ghost" size="sm" onClick={addPage} disabled={loadingMore}>
          {words.more}
        </Button>
      )}
    </section>
  );
}
