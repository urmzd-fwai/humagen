import { defaultCopy } from "@humagen/components";
import { type ReactNode, useEffect, useState } from "react";
import type { AgentEvaluationHealth } from "../../../packages/client/src/generated/types.ts";
import { BuilderButton } from "./AgentBuilder.tsx";
import { healthLabel, healthStatus, healthTone } from "./AgentHealth.tsx";
import type { Run } from "./adapter.ts";
import {
  type AgentControl,
  api,
  call,
  type Group,
  type ProjectView,
  type Revision,
} from "./api.ts";
import { agentShown } from "./branding.ts";
import { follow, ItemCard, itemGrid, Pill, Tag } from "./cards.tsx";
import { ago, dollars, took } from "./format.ts";
import { accessLabel, accessOf } from "./projects.ts";
import { href, type Route } from "./route.ts";
import { AgentMark, AgentTint, button, Empty, Page, Problem, primary, SearchField } from "./ui.tsx";
import { useAgentJobs } from "./workers.ts";

const words = defaultCopy.agentOperations;
const table = words.table;

/**
 * A link inside a row, above the row's own link. Its padding makes it 24px
 * tall to press (WCAG 2.5.8) and moves nothing: it is inline.
 */
function RowLink({ to, children }: { to: Route; children: ReactNode }) {
  return (
    <a
      href={href(to)}
      onClick={(event) => follow(event)}
      className="relative z-10 py-1.5 text-aui-fg underline-offset-2 hover:underline focus-visible:outline-2 focus-visible:outline-aui-accent"
    >
      {children}
    </a>
  );
}

/**
 * An agent's health as a Pill, on every row: a skeleton while it is read,
 * Unknown when it cannot be, never Healthy over no checked runs. Answers
 * rated down with a reason follow it, opening the agent's Evals.
 */
function HealthCell({ name, health }: { name: string; health?: AgentEvaluationHealth | null }) {
  if (health === undefined)
    return <span aria-hidden className="aui-skeleton inline-block h-5 w-20 rounded-full" />;
  if (health === null) return <Pill>{table.unknown}</Pill>;
  const status = healthStatus(health);
  return (
    <span className="inline-flex items-center gap-3">
      <Pill tone={healthTone[status]}>
        {healthLabel(status)}
        {health.samples > 0 ? ` ${Math.round(health.pass_rate)}%` : ""}
      </Pill>
      {!!health.flagged && (
        // In a span, so the link stays inline and its padding moves nothing.
        <span>
          <RowLink to={{ page: "agent", name, tab: "evals" }}>
            {table.flagged(health.flagged, health.flagged_more)}
          </RowLink>
        </span>
      )}
    </span>
  );
}

/**
 * An agent's last day as the figures on its card, read like the stats on a
 * player's card: who it is working for and waiting on now (each count opens
 * those sessions), then its runs, the share that succeeded, how long half of
 * them took and what they spent. A figure with nothing to count is a dash.
 */
function Figures({
  name,
  day,
  own,
  lastRun,
}: {
  name: string;
  day?: Group;
  own: Run[];
  lastRun?: string;
}) {
  const none = defaultCopy.agentStats.none;
  const working = own.filter((r) => r.status === "running" || r.status === "accepted").length;
  const waiting = own.filter((r) => r.status === "parked").length;
  const ended = day ? day.completed + day.failed : 0;
  const cells: { label: string; value: ReactNode }[] = [
    {
      label: words.working,
      value: working ? (
        <RowLink to={{ page: "sessions", agent: name, status: "working" }}>{working}</RowLink>
      ) : (
        "0"
      ),
    },
    {
      label: words.waiting,
      value: waiting ? (
        <RowLink to={{ page: "sessions", agent: name, status: "waiting" }}>{waiting}</RowLink>
      ) : (
        "0"
      ),
    },
    { label: words.runs, value: String(day?.runs ?? 0) },
    {
      label: words.success,
      value: ended ? `${Math.round((100 * (day?.completed ?? 0)) / ended)}%` : none,
    },
    { label: words.median, value: day?.p50_ms ? took(day.p50_ms) : none },
    { label: words.spend, value: day?.usage?.spend ? dollars(day.usage.spend) : none },
  ];
  return (
    <div className="flex flex-col gap-2 border-t border-[var(--humagen-rule)] pt-3">
      <dl className="grid grid-cols-3 gap-x-3 gap-y-2.5">
        {cells.map((cell) => (
          <div key={cell.label} className="flex min-w-0 flex-col">
            <dt className="truncate text-aui-2xs text-aui-muted">{cell.label}</dt>
            <dd className="text-aui-base font-semibold tabular-nums text-aui-fg">{cell.value}</dd>
          </div>
        ))}
      </dl>
      {!day?.runs && lastRun && (
        <p className="text-aui-2xs text-aui-muted">{table.lastRan(ago(lastRun))}</p>
      )}
    </div>
  );
}

/**
 * Every agent in the tenant, one row each in the shared table: who it is and
 * its job (Coordinator, Approval, Housekeeper, Skill runner, Specialist, or
 * none for the workspace's own), its health, its last day, and who looks
 * after it. An agent has no state of its own; its sessions do, and a count
 * opens them. The row opens the agent.
 */
export function Agents({
  agents,
  stats,
  runs = [],
  workspaceDefault = "",
  homes = {},
  tree = [],
  personalProject,
  canWrite,
  onOpen,
  onNew,
  onBuild,
  onBuilderSession,
  operational = false,
}: {
  /** Describe an agent to the built-in builder instead of writing it by hand, when the workspace has it. */
  onBuild?: () => void;
  onBuilderSession?: (id: string) => void;
  /** Reads each agent's controls and health: the health on each card and its figures. */
  operational?: boolean;
  agents: Revision[];
  /** The last 24 hours, by agent name. */
  stats: Map<string, Group>;
  /** Recent runs across the tenant: each agent's sessions working and waiting now. */
  runs?: Run[];
  /** Who answers a message that tags no agent in the workspace itself. */
  workspaceDefault?: string;
  /** The project each agent is homed in, which says who sees it. */
  homes?: Record<string, string>;
  /** The project tree, for the title of the project whose members see an agent. */
  tree?: ProjectView[];
  /** The signed-in person's Personal project: an agent homed there is private to them. */
  personalProject?: string;
  canWrite: boolean;
  onOpen: (name: string) => void;
  onNew: () => void;
}) {
  const jobs = useAgentJobs();
  const [roster, setRoster] = useState<Record<string, AgentControl>>({});
  const [problem, setProblem] = useState("");
  // Undefined while an agent's health is read, null when it cannot be.
  const [health, setHealth] = useState<Record<string, AgentEvaluationHealth | null>>({});
  const names = agents.map((agent) => agent.spec.name).join(",");
  useEffect(() => {
    if (!operational) return;
    let active = true;
    const read = async () => {
      try {
        const wanted = names ? names.split(",") : [];
        const pages = [];
        for (let i = 0; i < wanted.length; i += 100)
          pages.push(await api.agentRoster(wanted.slice(i, i + 100)));
        if (active) {
          setRoster(Object.assign({}, ...pages));
          setProblem("");
        }
      } catch {
        if (active) setProblem(words.failed);
      }
    };
    void read();
    const timer = setInterval(() => void read(), 5000);
    return () => {
      active = false;
      clearInterval(timer);
    };
  }, [names, operational]);
  useEffect(() => {
    if (!operational) return;
    let live = true;
    const wanted = names ? names.split(",") : [];
    setHealth({});
    const read = async () => {
      for (let start = 0; live && start < wanted.length; start += 4) {
        await Promise.all(
          wanted.slice(start, start + 4).map(async (name) => {
            let next: AgentEvaluationHealth | null = null;
            try {
              next = await call<AgentEvaluationHealth>(
                "GET",
                `/api/v1/agents/${encodeURIComponent(name)}/health`,
              );
            } catch {
              /* A missing evaluation stays unknown, never healthy. */
            }
            if (live) setHealth((current) => ({ ...current, [name]: next }));
          }),
        );
      }
    };
    void read();
    return () => {
      live = false;
    };
  }, [names, operational]);
  const [query, setQuery] = useState("");
  const q = query.trim().toLowerCase();
  const jobOf = (name: string) => {
    const job = jobs[name];
    return job && job !== "custom" ? table.jobs[job] : undefined;
  };
  // The coordinator, who answers when nobody is tagged, leads; every other
  // agent follows by the name people see (owner, 2026-12-10).
  const leads = (name: string) => name === workspaceDefault || jobs[name] === "coordinator";
  const ordered = [...agents].sort(
    (a, b) =>
      Number(leads(b.spec.name)) - Number(leads(a.spec.name)) ||
      agentShown(a.spec.name).localeCompare(agentShown(b.spec.name)),
  );
  const shown = q
    ? ordered.filter((a) =>
        [
          a.spec.name,
          agentShown(a.spec.name),
          jobOf(a.spec.name) ?? "",
          a.spec.description ?? "",
          a.spec.model,
        ]
          .join(" ")
          .toLowerCase()
          .includes(q),
      )
    : ordered;
  const tagsOf = (name: string): ReactNode[] => {
    const control = operational ? roster[name] : undefined;
    const access = accessOf(homes[name], personalProject, tree);
    const job = jobOf(name);
    const tags: ReactNode[] = [];
    if (job) tags.push(<Tag key="job">{job}</Tag>);
    if (control?.pause_reason === "setup") tags.push(<Tag key="draft">{words.draft}</Tag>);
    if (control?.effective_paused && control.pause_reason !== "setup")
      tags.push(<Tag key="paused">{words.pausedByAdmin}</Tag>);
    if (name === workspaceDefault) tags.push(<Tag key="default">{words.workspaceDefault}</Tag>);
    if (access.kind !== "workspace") tags.push(<Tag key="access">{accessLabel(access)}</Tag>);
    return tags;
  };
  const create =
    canWrite || onBuild || onBuilderSession ? (
      onBuilderSession ? (
        <BuilderButton onOpen={onBuilderSession} />
      ) : (
        <button type="button" className={primary} onClick={onBuild ?? onNew}>
          {words.newAgent}
        </button>
      )
    ) : undefined;
  return (
    <Page
      title={defaultCopy.navigation.agents}
      actions={
        agents.length > 0 || create ? (
          // Finding an agent and making one sit together, at the right of the title.
          <div className="flex min-w-0 flex-wrap items-center justify-end gap-2">
            {agents.length > 0 && (
              <SearchField
                label={words.search}
                placeholder={words.searchAmong(agents.length)}
                className="w-72 min-w-0 max-w-full"
                value={query}
                onChange={setQuery}
              />
            )}
            {create}
          </div>
        ) : undefined
      }
    >
      <Problem message={problem} />
      {agents.length === 0 ? (
        <Empty title={table.empty} />
      ) : shown.length === 0 ? (
        <Empty
          title={table.noMatch(query.trim())}
          action={
            <button type="button" className={button} onClick={() => setQuery("")}>
              Show All Agents
            </button>
          }
        />
      ) : (
        <ul className={itemGrid} aria-label={defaultCopy.navigation.agents}>
          {shown.map((a) => {
            const name = a.spec.name;
            const tags = tagsOf(name);
            return (
              <li key={name} className="min-w-0">
                <ItemCard
                  href={href({ page: "agent", name, tab: "home" })}
                  onOpen={() => onOpen(name)}
                  media={
                    // The agent's portrait, in its own color: the top of its card.
                    <AgentTint
                      name={name}
                      className="flex h-24 items-center justify-center bg-[color-mix(in_oklab,var(--aui-accent)_12%,transparent)]"
                    >
                      <AgentMark name={name} size={56} />
                    </AgentTint>
                  }
                  title={agentShown(name)}
                  status={
                    operational ? <HealthCell name={name} health={health[name]} /> : undefined
                  }
                  description={a.spec.description || words.noDescription}
                  descriptionLines={2}
                  facts={tags.length > 0 ? tags : undefined}
                  figures={
                    <Figures
                      name={name}
                      day={stats.get(name)}
                      own={runs.filter((r) => r.agent === name)}
                      lastRun={roster[name]?.last_run_at}
                    />
                  }
                />
              </li>
            );
          })}
        </ul>
      )}
    </Page>
  );
}
