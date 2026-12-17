import { defaultCopy } from "@humagen/components";
import type { ResponseState } from "@humagen/core";
import {
  BrainIcon,
  ChevronDownIcon,
  ChevronRightIcon,
  DiffIcon,
  ExternalLinkIcon,
  FolderIcon,
  GitHubIcon,
  LayersIcon,
  MonitorIcon,
  PlugIcon,
  ServerIcon,
  SettingsIcon,
} from "@humagen/renderweb";
import { Input } from "@humagen/renderweb/ui/input";
import { type FormEvent, type ReactNode, useEffect, useId, useState } from "react";
import type { RunRepoCheckout } from "../../../packages/client/src/generated/types.ts";
import type { Run } from "./adapter.ts";
import { api, type Note, type ThreadUsage, type ToolCredential } from "./api.ts";
import { Pill, Reference } from "./cards.tsx";
import type { PaneTab } from "./pane.ts";
import { href, type WorkbenchTabId } from "./route.ts";
import {
  checkoutOf,
  contextUse,
  localChanges,
  type PullFacts,
  type PullRef,
  pullFacts,
  pullKey,
  pullsOf,
  repoChoice,
  reposOf,
  type SandboxState,
  sandboxState,
} from "./sessionContext.ts";
import { sessionMemory } from "./sessionMemory.ts";
import { type SessionOptions, useSessionOptions } from "./sessionOptions.ts";
import type { SessionSummary } from "./sessionSummary.ts";
import type { Reference as Ref } from "./trace.ts";
import { UsageMeter } from "./UsageMeter.tsx";
import { menuRow, SkeletonRows } from "./ui.tsx";
import { costWords, count } from "./usage.ts";
import { type ConversationSandboxes, workspaceFiles } from "./workspace-files.ts";

const words = defaultCopy.sessionPanel;

const row = `${menuRow()} justify-between`;

/** One row of the panel: a mark, what it is, a short value, and where it leads. */
export function Row({
  mark,
  label,
  sub,
  value,
  onOpen,
  href: link,
  testId,
  expanded,
  controls,
}: {
  mark: ReactNode;
  label: ReactNode;
  /** A second line under the label, as a pull request's numbers. */
  sub?: ReactNode;
  value?: ReactNode;
  onOpen?: () => void;
  href?: string;
  testId?: string;
  /** The row opens a part of the panel in place, which is open or not. */
  expanded?: boolean;
  /** The part it opens. */
  controls?: string;
}) {
  const toggles = expanded !== undefined;
  const body = (
    <>
      <span className="flex min-w-0 items-center gap-2">
        <span className="flex size-5 shrink-0 items-center justify-center self-start pt-0.5 text-aui-muted">
          {mark}
        </span>
        <span className="flex min-w-0 flex-col">
          <span className="min-w-0 truncate">{label}</span>
          {sub && (
            <span className="min-w-0 whitespace-normal text-aui-muted text-aui-xs [overflow-wrap:anywhere]">
              {sub}
            </span>
          )}
        </span>
      </span>
      <span className="flex min-w-0 max-w-[55%] shrink-0 items-center gap-1 text-aui-muted text-aui-xs">
        {value !== undefined && <span className="min-w-0 truncate">{value}</span>}
        {toggles ? (
          <ChevronDownIcon
            size={12}
            aria-hidden
            className={`shrink-0 transition-transform motion-reduce:transition-none ${expanded ? "" : "-rotate-90"}`}
          />
        ) : link ? (
          <ExternalLinkIcon size={12} aria-hidden className="shrink-0" />
        ) : (
          onOpen && <ChevronRightIcon size={12} aria-hidden className="shrink-0" />
        )}
      </span>
    </>
  );
  const tall = sub ? "py-1.5" : "";
  if (!link && !onOpen)
    return (
      <li
        className="flex items-center justify-between gap-2 px-2.5 py-1.5 text-aui-sm"
        data-testid={testId}
      >
        {body}
      </li>
    );
  if (link)
    return (
      <li>
        <a
          href={link}
          target="_blank"
          rel="noreferrer"
          className={`${row} ${tall}`}
          data-testid={testId}
        >
          {body}
        </a>
      </li>
    );
  return (
    <li>
      <button
        type="button"
        onClick={onOpen}
        aria-expanded={toggles ? expanded : undefined}
        aria-controls={toggles ? controls : undefined}
        className={`${row} ${tall}`}
        data-testid={testId}
      >
        {body}
      </button>
    </li>
  );
}

/** A titled group of rows. A section with nothing to say is left out by its caller. */
export function Section({
  label,
  children,
  testId,
  quiet = false,
}: {
  label: string;
  children: ReactNode;
  testId?: string;
  /** The rows name the section themselves, so its heading is for assistive technology only. */
  quiet?: boolean;
}) {
  return (
    <section
      aria-label={label}
      className="flex flex-col gap-0.5"
      data-testid="details-section"
      data-section={testId}
    >
      <h3 className={quiet ? "sr-only" : "px-2.5 pb-1 text-aui-muted text-aui-xs"}>{label}</h3>
      <ul className="flex flex-col">{children}</ul>
    </section>
  );
}

/**
 * The image a session runs in, as the panel names it: the workspace image it
 * chose, or the deployment's default, with the reference it is pinned to (the
 * digest, shortened) when the options say.
 */
export function chosenImage(
  id: string | undefined,
  options: SessionOptions | null | undefined,
): { name: string; pin: string } {
  const all = options?.images ?? [];
  const img =
    all.find((i) => i.id === (id && id !== "default" ? id : "default")) ??
    all.find((i) => i.default);
  if (!img)
    return { name: id && id !== "default" ? id : defaultCopy.sessionSetup.defaultImage, pin: "" };
  const digest = img.digest?.match(/@sha256:([0-9a-f]{12})/)?.[1];
  const repo = img.ref.replace(/@.*$/, "").replace(/:[^/:]+$/, "");
  return {
    name: img.default ? defaultCopy.sessionSetup.defaultImage : img.name,
    pin: digest ? `${repo}@${digest}` : img.ref,
  };
}

/** What a session was set up with before its first message (SettingsMenu.tsx). */
export interface SessionChoice {
  /** The image's id; "default" or none is the deployment's own. */
  image?: string;
  repos?: string[];
}

/** Where the panel's rows lead: a workbench tab, or a tab of the Workspace pane. */
export interface PanelOpen {
  tab: (id: WorkbenchTabId, ref?: string) => void;
  workspace?: (tab: PaneTab) => void;
}

/** The session's sandbox as its API reports it, read again on Try Again. */
export function useSandboxes(thread: string | undefined): {
  boxes: ConversationSandboxes | undefined;
  state: SandboxState;
  retry: () => void;
} {
  const [boxes, setBoxes] = useState<ConversationSandboxes>();
  const [failed, setFailed] = useState(false);
  const [tick, setTick] = useState(0);
  // biome-ignore lint/correctness/useExhaustiveDependencies: tick reads it again.
  useEffect(() => {
    if (!thread) return;
    let on = true;
    setFailed(false);
    setBoxes(undefined);
    workspaceFiles
      .sandboxes(thread)
      .then((b) => on && setBoxes(b))
      .catch(() => on && setFailed(true));
    return () => {
      on = false;
    };
  }, [thread, tick]);
  return { boxes, state: sandboxState(boxes, failed), retry: () => setTick((t) => t + 1) };
}

const stateTone: Record<SandboxState, string> = {
  isolated: "bg-aui-ok",
  host: "bg-aui-muted",
  none: "bg-aui-muted",
  unreachable: "bg-aui-bad",
  loading: "bg-aui-muted",
};

/** Each pull request's facts, read once per page from the GitHub API through the platform. */
function usePulls(pulls: readonly PullRef[]): Record<string, PullFacts | null | undefined> {
  const key = pulls.map(pullKey).join(",");
  const [facts, setFacts] = useState<Record<string, PullFacts | null | undefined>>({});
  // biome-ignore lint/correctness/useExhaustiveDependencies: keyed by the pulls' keys.
  useEffect(() => {
    let on = true;
    for (const p of pulls) {
      const k = pullKey(p);
      api
        .githubPull(p.repo, p.number)
        .then((pull) => on && setFacts((f) => ({ ...f, [k]: pullFacts(pull) })))
        .catch(() => on && setFacts((f) => ({ ...f, [k]: null })));
    }
    return () => {
      on = false;
    };
  }, [key]);
  return facts;
}

/**
 * Environment: the sandbox and where it stands, its files, the browser when
 * the session used one, and the repositories and branches its pull requests
 * are on. The sandbox explains isolation before offering the Terminal.
 */
export function EnvironmentSection({
  thread,
  summary,
  pulls,
  facts,
  open,
  chosen,
}: {
  thread: string | undefined;
  summary: SessionSummary;
  pulls: readonly PullRef[];
  facts: Readonly<Record<string, PullFacts | null | undefined>>;
  open: PanelOpen;
  /** What the session was set up with before its first message. */
  chosen?: SessionChoice;
}) {
  const { boxes, state, retry } = useSandboxes(thread);
  const browser = summary.environment.some((e) => e.kind === "browser");
  const fromPulls = reposOf(
    pulls,
    Object.fromEntries(Object.entries(facts).map(([k, v]) => [k, v ?? undefined])),
  );
  // The repositories chosen for the session come first, then those its pull requests name.
  const repos: { repo: string; ref?: string; branches: string[] }[] = [
    ...(chosen?.repos ?? [])
      .map(repoChoice)
      .filter((c) => !fromPulls.some((p) => p.repo === c.repo))
      .map((c) => ({ ...c, branches: [] as string[] })),
    ...fromPulls,
  ];
  const [expanded, setExpanded] = useState(false);
  const id = useId();
  const files = boxes?.session.files;
  const options = useSessionOptions();
  const image = chosenImage(chosen?.image, options);
  const runtime = words.imageSub(image.pin, options?.sandbox ?? "");
  const managesImages = !!options?.imageRegistries?.length;
  return (
    <>
      {open.workspace && files !== 0 && state !== "unreachable" && (
        <Section label={words.workingFiles} testId="working-files" quiet>
          <Row
            testId="panel-files"
            mark={<FolderIcon size={16} />}
            label={words.workingFiles}
            sub={
              boxes && boxes.session.files > 0 ? words.bytes(count(boxes.session.bytes)) : undefined
            }
            value={files === undefined ? words.checking : defaultCopy.details.files(files)}
            onOpen={() => open.workspace?.({ kind: "files" })}
          />
        </Section>
      )}
      <Section label={defaultCopy.details.environment} testId="environment">
        <Row
          testId="panel-image"
          mark={<LayersIcon size={16} />}
          label={
            image.name === defaultCopy.sessionSetup.defaultImage
              ? defaultCopy.sessionSetup.defaultImageValue
              : image.name
          }
          sub={runtime && <span title={runtime}>{runtime}</span>}
          value={
            managesImages ? <SettingsIcon size={14} aria-label={words.manageImages} /> : undefined
          }
          href={managesImages ? href({ page: "settings", section: "images" }) : undefined}
        />
        <Row
          testId="panel-sandbox"
          mark={<ServerIcon size={16} />}
          label={words.sandbox}
          sub={
            state === "none"
              ? words.sandboxHint.none
              : state === "unreachable"
                ? words.sandboxHint.unreachable
                : undefined
          }
          value={
            <span className="inline-flex items-center gap-1.5" data-state={state}>
              <span aria-hidden className={`size-2 rounded-full ${stateTone[state]}`} />
              {words.sandboxState[state]}
            </span>
          }
          controls={id}
          expanded={expanded}
          onOpen={() => setExpanded(!expanded)}
        />
        {expanded && (
          <li id={id} className="px-2.5 pb-2 pl-9.5 text-aui-xs text-aui-muted">
            {runtime && <p className="mb-1 break-all">{runtime}</p>}
            <p>
              {boxes
                ? boxes.session.isolated
                  ? words.isolation.isolated
                  : words.isolation.shared
                : state === "loading"
                  ? words.isolation.checking
                  : words.isolation.unknown}
            </p>
            {boxes?.session.commands && (
              <p className="mt-1">{defaultCopy.workbenchTerminal.fresh}</p>
            )}
            {(boxes?.session.isolated || boxes?.session.commands) && (
              <button type="button" className={textAction} onClick={() => open.tab("terminal")}>
                {words.openTerminal}
              </button>
            )}
          </li>
        )}
        {state === "unreachable" && (
          <li className="flex justify-end px-2.5">
            <button type="button" onClick={retry} className={textAction}>
              {words.retry}
            </button>
          </li>
        )}
        {browser && (
          <Row
            testId="panel-browser"
            mark={<MonitorIcon size={16} />}
            label={words.browser}
            onOpen={() => open.tab("browser")}
          />
        )}
        {repos.map((r) => (
          <RepoRows
            key={r.repo}
            repo={r.repo}
            pin={r.ref}
            checkout={checkoutOf(boxes, r.repo)}
            branches={r.branches}
          />
        ))}
      </Section>
    </>
  );
}

/**
 * A repository the session works on, and under it what its latest run did
 * with it: the commit checked out into the sandbox, or why it was not.
 */
function RepoRows({
  repo,
  pin,
  checkout,
  branches,
}: {
  repo: string;
  pin?: string;
  checkout?: RunRepoCheckout;
  branches: string[];
}) {
  const sub = checkout
    ? checkout.status === "checked_out" && checkout.commit
      ? words.checkedOut(checkout.commit)
      : words.notCheckedOut(checkout.reason ?? checkout.status)
    : pin
      ? words.pinnedTo(pin)
      : undefined;
  return (
    <>
      <Row
        testId="panel-repo"
        mark={<GitHubIcon size={16} />}
        label={words.repo(repo)}
        sub={sub && <span title={sub}>{sub}</span>}
        href={`https://github.com/${repo}`}
      />
      {branches.map((b) => (
        <Row
          key={b}
          testId="panel-branch"
          mark={<BranchMark />}
          label={b}
          href={`https://github.com/${repo}/tree/${encodeURIComponent(b).replace(/%2F/g, "/")}`}
        />
      ))}
    </>
  );
}

/** A branch, drawn as two commits joined. */
function BranchMark() {
  return (
    <svg
      aria-hidden="true"
      focusable="false"
      width={16}
      height={16}
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth={2}
      strokeLinecap="round"
      strokeLinejoin="round"
    >
      <circle cx="6" cy="6" r="2.5" />
      <circle cx="6" cy="18" r="2.5" />
      <circle cx="18" cy="8" r="2.5" />
      <path d="M6 8.5v7M18 10.5c0 4-6 3.5-10.5 6" />
    </svg>
  );
}

/** Only explicit MCP tool names in visible branches. Never infer a server from a connector. */
function visibleMcpTools(responses: readonly ResponseState[] | undefined) {
  const names = new Set<string>();
  function visit(blocks: ResponseState["content"]) {
    for (const block of blocks) {
      if (block?.type !== "tool" || block.hidden) continue;
      if (block.kind === "tool" && /^mcp__[^_].*__.+/.test(block.name)) names.add(block.name);
      visit(block.content);
    }
  }
  for (const reply of responses ?? []) visit(reply.content);
  return Array.from(names);
}

/** The latest reported call is one agent's window. Session totals include delegated work. */
export function ContextSection({
  runs,
  thread,
  responses,
}: {
  runs: readonly Run[];
  thread?: string;
  responses?: readonly ResponseState[];
}) {
  const [report, setReport] = useState<ThreadUsage | null>();
  const [attempt, reload] = useState(0);
  const version = JSON.stringify(runs.map((r) => [r.id, r.status, r.usage]));
  // biome-ignore lint/correctness/useExhaustiveDependencies: refresh when usage changes or the reader retries
  useEffect(() => {
    if (!thread) return;
    let live = true;
    setReport(undefined);
    api.threadUsage(thread).then(
      (data) => {
        if (live) setReport(data?.usage && Array.isArray(data.agents) ? data : null);
      },
      () => {
        if (live) setReport(null);
      },
    );
    return () => {
      live = false;
    };
  }, [thread, version, attempt]);
  const fallback = report ? undefined : contextUse(runs);
  const latest = report?.context;
  const visible = [...runs].reverse().find((r) => r.usage?.context);
  const current = latest ?? (report ? undefined : visible?.usage?.context);
  const agent = latest?.agent ?? (!report ? visible?.agent : undefined);
  const tokens = current?.tokens;
  const window = current?.window;
  const percent =
    tokens != null && window && window > 0
      ? Math.min(100, Math.round((100 * tokens) / window))
      : null;
  const total = report?.usage ?? fallback?.total;
  const tools = visibleMcpTools(responses);
  const [expanded, setExpanded] = useState(false);
  const id = useId();
  const show =
    !!current ||
    !!(total && Object.keys(total).length) ||
    !!report?.agents.length ||
    !!tools.length;
  const calls = total?.model_calls;
  const models = new Map<string, Set<string>>();
  for (const run of runs) {
    const model = run.usage?.context?.model;
    if (!model) continue;
    const seen = models.get(run.agent) ?? new Set<string>();
    seen.add(model);
    models.set(run.agent, seen);
  }
  return (
    <Section label={words.context} testId="context" quiet>
      <Row
        testId="panel-context"
        mark={<GaugeMark percent={percent} />}
        label={words.context}
        sub={current && [agent && "@" + agent, current.model].filter(Boolean).join(" · ")}
        value={
          percent !== null && window && tokens != null ? (
            <span className="inline-flex items-center gap-2">
              <span className="tabular-nums">{words.contextOf(percent)}</span>
              <span className="w-14">
                <UsageMeter
                  size="mini"
                  label={words.context}
                  spent={tokens}
                  limit={window}
                  format={count}
                  testId="panel-context-meter"
                />
              </span>
            </span>
          ) : tokens != null ? (
            words.contextTokens(count(tokens))
          ) : calls != null ? (
            words.contextCalls(calls, count(calls))
          ) : thread && report === undefined ? (
            words.checking
          ) : (
            words.contextNone
          )
        }
        expanded={show ? expanded : undefined}
        controls={id}
        onOpen={show ? () => setExpanded(!expanded) : undefined}
      />
      {report === null && (
        <li className="flex items-center justify-between gap-2 px-2.5 text-aui-sm">
          <span className="text-aui-muted">{words.usageUnavailable}</span>
          <button type="button" className={textAction} onClick={() => reload((n) => n + 1)}>
            {words.retry}
          </button>
        </li>
      )}
      {show && expanded && (
        <li
          id={id}
          data-testid="panel-context-breakdown"
          className="space-y-2 px-2.5 pb-2 text-aui-sm [overflow-wrap:anywhere]"
        >
          {current && (
            <div>
              <p className="font-medium">{words.contextLatest(agent || undefined)}</p>
              {current.model && (
                <p>
                  {words.contextRows.model} · {current.model}
                </p>
              )}
              <p className="text-aui-muted">
                {tokens == null
                  ? words.contextUnreported
                  : window
                    ? words.contextUsed(count(tokens), count(window))
                    : words.contextNoWindow(count(tokens))}
              </p>
              {tokens != null && window != null && window > 0 && (
                <p>{words.contextLeft(count(Math.max(0, window - tokens)))}</p>
              )}
            </div>
          )}
          {total && (
            <div>
              <p className="font-medium">
                {report
                  ? report.truncated
                    ? words.usageTitle.partial
                    : words.usageTitle.full
                  : words.usageTitle.visible}
              </p>
              <UsageFacts usage={total} />
            </div>
          )}
          {!!report?.agents.length && (
            <div>
              <p className="font-medium">Each agent’s own calls</p>
              {report.agents.map((a) => (
                <details key={a.agent} className="group/agent">
                  {/* The console's chevron, not the browser's triangle (DES-096). */}
                  <summary
                    data-agent-usage={a.agent}
                    className="-mx-1 flex min-h-9 cursor-pointer list-none items-center gap-1.5 rounded-aui px-1 hover:bg-aui-hover focus-visible:outline-2 focus-visible:outline-aui-accent pointer-coarse:min-h-11 [&::-webkit-details-marker]:hidden"
                  >
                    <ChevronRightIcon
                      size={14}
                      aria-hidden
                      className="shrink-0 text-aui-muted group-open/agent:rotate-90"
                    />
                    <span className="min-w-0">
                      @{a.agent} ·{" "}
                      {a.usage.model_calls != null
                        ? words.contextCalls(a.usage.model_calls, count(a.usage.model_calls))
                        : words.contextNone}
                    </span>
                  </summary>
                  {models.has(a.agent) && (
                    <p className="text-aui-xs">
                      Models reported in visible runs ·{" "}
                      {Array.from(models.get(a.agent) ?? []).join(", ")}
                    </p>
                  )}
                  <UsageFacts usage={a.usage} />
                </details>
              ))}
              {report.agents.length >= 20 && <p>{words.agentsCapped(20)}</p>}
            </div>
          )}
          {tools.length > 0 && (
            <div>
              <p className="font-medium">MCP tools in the trace</p>
              {tools.map((name) => (
                <p key={name}>{name}</p>
              ))}
            </div>
          )}
        </li>
      )}
    </Section>
  );
}

function UsageFacts({ usage: t }: { usage: ThreadUsage["usage"] }) {
  const r = words.contextRows;
  const rows: [string, number | undefined][] = [
    [r.prompt, t.prompt_tokens],
    [r.cached, t.cached_prompt_tokens],
    [r.output, t.completion_tokens],
    [r.calls, t.model_calls],
  ];
  return (
    <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-1 text-aui-xs">
      {rows.map(
        ([key, value]) =>
          value != null && (
            <div key={key} className="contents">
              <dt className="text-aui-muted">{key}</dt>
              <dd className="text-right tabular-nums">{count(value)}</dd>
            </div>
          ),
      )}
      {t.cost || t.other_costs?.length || t.unpriced_calls ? (
        <>
          <dt className="text-aui-muted">{r.cost}</dt>
          <dd className="text-right">{costWords(t)}</dd>
        </>
      ) : null}
    </dl>
  );
}

function GaugeMark({ percent }: { percent: number | null }) {
  return (
    <span aria-hidden className="text-aui-muted">
      <svg
        width={16}
        height={16}
        viewBox="0 0 24 24"
        fill="none"
        stroke="currentColor"
        strokeWidth={2}
      >
        <circle cx="12" cy="12" r="9" opacity={0.35} />
        {percent != null && percent > 0 && (
          <circle
            cx="12"
            cy="12"
            r="9"
            strokeDasharray={`${(percent / 100) * 56.5} 56.5`}
            transform="rotate(-90 12 12)"
          />
        )}
      </svg>
    </span>
  );
}

/**
 * Connectors: the tools that act as the reader and whether each is
 * connected, with those this session used marked. It opens to the list; the
 * list ends with the way to manage them.
 */
/**
 * Where a session is attached, as references that open where they live: the
 * Slack thread it is, then the Slack posts and GitHub issues it made. Pull
 * requests are Changes, not here.
 */
export function attachedTo(origin: Ref | undefined, summary: SessionSummary): Ref[] {
  const out: Ref[] = [];
  if (origin && (origin.kind === "slack" || origin.kind === "github"))
    out.push({ ...origin, label: origin.kind === "slack" ? words.slackThread : origin.label });
  for (const o of summary.outputs) {
    if ((o.kind !== "slack" && o.kind !== "issue") || !o.url) continue;
    if (out.some((r) => r.url === o.url)) continue;
    out.push({ kind: o.kind === "slack" ? "slack" : "github", label: o.title, url: o.url });
  }
  return out;
}

/** How many rows of a list show before Show More. */
export const ROWS_SHOWN = 5;

/** The first rows of a list, and a Show More that shows the rest. */
export function ShowMoreList<T>({
  items,
  children,
  shown = ROWS_SHOWN,
}: {
  items: readonly T[];
  children: (item: T) => ReactNode;
  shown?: number;
}) {
  const [all, setAll] = useState(false);
  return (
    <>
      {(all ? items : items.slice(0, shown)).map(children)}
      {!all && items.length > shown && (
        <li>
          <button
            type="button"
            onClick={() => setAll(true)}
            data-testid="panel-show-more"
            className="inline-flex min-h-9 items-center rounded-aui px-2.5 text-aui-muted text-aui-sm hover:text-aui-fg focus-visible:outline-2 focus-visible:outline-aui-accent"
          >
            {words.showMore(items.length - shown)}
          </button>
        </li>
      )}
    </>
  );
}

export function ConnectorsSection({
  summary,
  origin,
}: {
  summary: SessionSummary;
  /** Where the session started, when that is a Slack thread or a GitHub item. */
  origin?: Ref;
}) {
  const attached = attachedTo(origin, summary);
  const [list, setList] = useState<ToolCredential[] | null>();
  const [expanded, setExpanded] = useState(false);
  const id = useId();
  useEffect(() => {
    let on = true;
    api
      .toolCredentials()
      .then((c) => on && setList(c.providers))
      .catch(() => on && setList(null));
    return () => {
      on = false;
    };
  }, []);
  const used = summary.used.connections.map((c) => c.label);
  const connected = (list ?? []).filter((c) => c.connected);
  // A connector the session used that is not one of the reader's own, as GitHub through the workspace's app.
  const others = used.filter(
    (u) => !(list ?? []).some((c) => c.provider.toLowerCase() === u.toLowerCase()),
  );
  const total = connected.length + others.length;
  const none = used.length === 0 && attached.length === 0;
  if (list === undefined && none) return null;
  if (list !== null && list !== undefined && list.length === 0 && none) return null;
  return (
    <Section label={words.connectors} testId="connectors" quiet>
      {attached.length > 0 && (
        <li>
          <span className="block px-2.5 pt-1 text-aui-muted text-aui-xs">{words.attached}</span>
          <ul className="flex flex-col gap-1 px-2.5 py-1" data-testid="panel-attached">
            <ShowMoreList items={attached}>
              {(r) => (
                <li key={r.url ?? r.label} className="flex min-w-0">
                  <Reference
                    kind={r.kind === "other" ? "url" : r.kind}
                    label={r.label}
                    href={r.url}
                  />
                </li>
              )}
            </ShowMoreList>
          </ul>
        </li>
      )}
      <Row
        testId="panel-connectors"
        mark={<PlugIcon size={16} />}
        label={words.connectors}
        value={list === null ? words.connectorsFailed : words.connected(total)}
        expanded={expanded}
        controls={id}
        onOpen={() => setExpanded((e) => !e)}
      />
      {expanded && (
        <li id={id}>
          <ul className="flex flex-col pl-7" data-testid="panel-connector-list">
            {others.map((name) => (
              <ConnectorRow key={name} name={name} state={words.connectorUsed} tone="ok" />
            ))}
            {(list ?? []).map((c) => (
              <ConnectorRow
                key={c.provider}
                name={c.provider}
                state={
                  used.some((u) => u.toLowerCase() === c.provider.toLowerCase())
                    ? words.connectorUsed
                    : c.connected
                      ? words.connectorReady
                      : words.connectorOff
                }
                tone={c.connected ? "ok" : "off"}
              />
            ))}
            <li>
              <a
                href={href({ page: "connections" })}
                className="inline-flex min-h-9 items-center rounded-aui px-2.5 text-aui-sm text-aui-fg underline underline-offset-4 focus-visible:outline-2 focus-visible:outline-aui-accent"
              >
                {words.manageConnectors}
              </a>
            </li>
          </ul>
        </li>
      )}
    </Section>
  );
}

function ConnectorRow({ name, state, tone }: { name: string; state: string; tone: "ok" | "off" }) {
  return (
    <li
      className="flex min-h-9 items-center justify-between gap-2 px-2.5 text-aui-sm"
      data-testid="panel-connector"
    >
      <span className="inline-flex min-w-0 items-center gap-2">
        <span
          aria-hidden
          className={`size-2 shrink-0 rounded-full ${tone === "ok" ? "bg-aui-ok" : "border border-aui-muted"}`}
        />
        <span className="truncate capitalize">{name}</span>
      </span>
      <span className="shrink-0 text-aui-muted text-aui-xs">{state}</span>
    </li>
  );
}

/** A session's own memory as the panel holds it: undefined while read, null when it could not be. */
type SessionMemory = { notes: Note[]; canWrite: boolean } | null | undefined;

const textAction =
  "inline-flex min-h-7 pointer-coarse:min-h-11 items-center rounded-aui px-1 text-aui-xs text-aui-muted underline-offset-4 hover:text-aui-fg hover:underline focus-visible:outline-2 focus-visible:outline-aui-accent disabled:opacity-50";

/**
 * Memory: what this session keeps for every agent answering in it, kept by
 * the people who read it. Proposals from the memory agent wait here, and are
 * sent to no agent until someone approves them.
 */
export function MemorySection({ thread }: { thread: string | undefined }) {
  const [memory, setMemory] = useState<SessionMemory>();
  const [text, setText] = useState("");
  const [busy, setBusy] = useState(false);
  const [failed, setFailed] = useState(false);
  const [tick, setTick] = useState(0);
  // biome-ignore lint/correctness/useExhaustiveDependencies: tick reads it again.
  useEffect(() => {
    if (!thread) return;
    let on = true;
    sessionMemory
      .read(thread)
      .then((m) => on && setMemory({ notes: m.notes, canWrite: m.can_write }))
      .catch(() => on && setMemory(null));
    return () => {
      on = false;
    };
  }, [thread, tick]);
  if (!thread) return null;
  const change = async (act: () => Promise<unknown>) => {
    setBusy(true);
    setFailed(false);
    try {
      await act();
      setTick((t) => t + 1);
      return true;
    } catch {
      setFailed(true);
      return false;
    } finally {
      setBusy(false);
    }
  };
  const keep = async (e: FormEvent) => {
    e.preventDefault();
    const note = text.trim();
    if (!note) return;
    if (await change(() => sessionMemory.keep(thread, { text: note }))) setText("");
  };
  // Proposals wait on a decision, so they come first and every one is shown:
  // Show More folds only kept notes, past the first three rows. Each group
  // keeps the order the server gave.
  const notes = [...(memory?.notes ?? [])].sort(
    (a, b) => Number(b.status === "pending") - Number(a.status === "pending"),
  );
  const kept = notes.filter((n) => n.status === "approved").length;
  const proposed = notes.filter((n) => n.status === "pending").length;
  return (
    <Section label={words.memory} testId="memory">
      <li className="px-2.5 pb-1 text-aui-xs text-aui-muted">
        Agents answering here receive kept notes. Proposals need approval.
      </li>
      {memory === undefined ? (
        <li className="px-2.5">
          <SkeletonRows count={2} />
        </li>
      ) : memory === null ? (
        <li className="flex items-center justify-between gap-2 px-2.5 text-aui-sm">
          <span className="text-aui-muted">{words.memoryFailed}</span>
          <button type="button" className={textAction} onClick={() => setTick((t) => t + 1)}>
            {words.retry}
          </button>
        </li>
      ) : (
        <>
          {notes.length === 0 && (
            <li className="px-2.5 py-1 text-aui-muted text-aui-sm" data-testid="memory-empty">
              {words.memoryEmpty}
            </li>
          )}
          <ShowMoreList items={notes} shown={Math.max(3, proposed)}>
            {(n) => (
              <li
                key={n.id}
                className="flex gap-2 px-2.5 py-1.5 text-aui-sm"
                data-testid="memory-note"
                data-status={n.status}
              >
                <span className="flex size-5 shrink-0 items-start justify-center pt-0.5 text-aui-muted">
                  <BrainIcon size={16} aria-hidden />
                </span>
                <span className="flex min-w-0 flex-1 flex-col gap-1">
                  <span className="whitespace-pre-wrap break-words text-aui-fg">{n.text}</span>
                  {(n.status === "pending" || memory.canWrite) && (
                    <span className="-ml-1 flex flex-wrap items-center gap-1">
                      {n.status === "pending" && (
                        <span className="ml-1">
                          <Pill size="compact">{words.memoryProposed}</Pill>
                        </span>
                      )}
                      {memory.canWrite && n.status === "pending" && (
                        <button
                          type="button"
                          className={textAction}
                          disabled={busy}
                          onClick={() => void change(() => sessionMemory.approve(thread, [n.id]))}
                        >
                          {words.memoryApprove}
                        </button>
                      )}
                      {memory.canWrite && (
                        <button
                          type="button"
                          className={textAction}
                          disabled={busy}
                          onClick={() => void change(() => sessionMemory.forget(thread, n.id))}
                        >
                          {n.status === "pending" ? words.memoryDiscard : words.memoryRemove}
                        </button>
                      )}
                    </span>
                  )}
                </span>
              </li>
            )}
          </ShowMoreList>
          {memory.canWrite && (
            <li className="px-2.5 pt-1">
              <form className="flex items-center gap-2" onSubmit={(e) => void keep(e)}>
                <Input
                  aria-label={words.memoryPlaceholder}
                  placeholder={words.memoryPlaceholder}
                  value={text}
                  maxLength={1000}
                  disabled={busy}
                  onChange={(e) => setText(e.target.value)}
                  className="h-8 min-w-0 flex-1 text-aui-sm"
                />
                <button type="submit" className={textAction} disabled={busy || !text.trim()}>
                  {words.memoryAdd}
                </button>
              </form>
            </li>
          )}
          {failed && (
            <li role="alert" className="px-2.5 pt-1 text-aui-bad text-aui-xs">
              {words.memorySaveFailed}
            </li>
          )}
          <li className="sr-only" aria-live="polite">
            {words.memoryCount(kept)}
          </li>
        </>
      )}
    </Section>
  );
}

/** How many pull requests show before Show More. */
export const PULLS_SHOWN = 5;

/**
 * Changes: the files the session wrote, which open the Changes tab, and the
 * pull requests it made or read, each with the lines it adds and removes and
 * how its checks stand. A pull request opens on GitHub.
 */
export function PanelChanges({
  pulls,
  facts,
  local,
  onLocal,
}: {
  pulls: readonly PullRef[];
  facts: Readonly<Record<string, PullFacts | null | undefined>>;
  local: { files: number; additions: number; deletions: number };
  onLocal: () => void;
}) {
  const [all, setAll] = useState(false);
  if (pulls.length === 0 && local.files === 0) return null;
  const shown = all ? pulls : pulls.slice(0, PULLS_SHOWN);
  return (
    <Section label={words.changes} testId="changes">
      {local.files > 0 && (
        <Row
          testId="panel-local-changes"
          mark={<DiffIcon size={16} />}
          label={words.filesChanged(local.files)}
          value={<Counts additions={local.additions} deletions={local.deletions} />}
          onOpen={onLocal}
        />
      )}
      {shown.map((p) => {
        const f = facts[pullKey(p)];
        return (
          <Row
            key={pullKey(p)}
            testId="panel-pull"
            mark={<PullMark state={f?.checks.state} />}
            label={f?.title ?? words.pull(p.repo, p.number)}
            sub={
              <span className="inline-flex items-center gap-2">
                <span>{words.pull(p.repo, p.number)}</span>
                {f && <Counts additions={f.additions} deletions={f.deletions} />}
              </span>
            }
            value={<ChecksWords facts={f} />}
            href={p.url}
          />
        );
      })}
      {!all && pulls.length > PULLS_SHOWN && (
        <li>
          <button
            type="button"
            onClick={() => setAll(true)}
            className="inline-flex min-h-9 items-center rounded-aui px-2.5 text-aui-muted text-aui-sm hover:text-aui-fg focus-visible:outline-2 focus-visible:outline-aui-accent"
          >
            {words.showMore(pulls.length - PULLS_SHOWN)}
          </button>
        </li>
      )}
    </Section>
  );
}

function Counts({ additions, deletions }: { additions: number; deletions: number }) {
  return (
    <span className="inline-flex gap-1 tabular-nums">
      <span className="text-aui-ok">+{count(additions)}</span>
      <span className="text-aui-bad">−{count(deletions)}</span>
    </span>
  );
}

function ChecksWords({ facts }: { facts: PullFacts | null | undefined }) {
  if (facts === undefined) return null;
  if (facts === null) return <span data-checks="unknown">{words.ci.unknown}</span>;
  const c = facts.checks;
  return (
    <span
      data-checks={c.state}
      className={
        c.state === "failing" ? "text-aui-bad" : c.state === "passing" ? "text-aui-ok" : ""
      }
    >
      {c.state === "failing" ? words.ci.failing(c.failing) : words.ci[c.state]}
    </span>
  );
}

function PullMark({ state }: { state: PullFacts["checks"]["state"] | undefined }) {
  return (
    <span
      className={state === "failing" ? "text-aui-bad" : state === "passing" ? "text-aui-ok" : ""}
    >
      <GitHubIcon size={16} />
    </span>
  );
}

/** The new sections of the panel, in the reference's order after Progress and Agents. */
export function SessionSections({
  thread,
  runs,
  responses,
  summary,
  open,
  outputs,
  chosen,
  origin,
}: {
  chosen?: SessionChoice;
  thread: string | undefined;
  runs: readonly Run[];
  responses: readonly ResponseState[] | undefined;
  summary: SessionSummary;
  open: PanelOpen;
  /** Details' own Outputs section, drawn between Connectors and Changes. */
  outputs?: ReactNode;
  /** Where the session started, when that is a Slack thread or a GitHub item. */
  origin?: Ref;
}) {
  const pulls = pullsOf(summary);
  const facts = usePulls(pulls);
  return (
    <>
      <div className="@container humagen-details">
        <div className="grid min-w-0 gap-4 @min-[42rem]:grid-cols-2">
          <div className="flex min-w-0 flex-col gap-3">
            <div className="flex flex-col border-b border-aui-border pb-1">
              <ContextSection key={thread} runs={runs} thread={thread} responses={responses} />
              <ConnectorsSection summary={summary} origin={origin} />
            </div>
            <EnvironmentSection
              thread={thread}
              summary={summary}
              pulls={pulls}
              facts={facts}
              open={open}
              chosen={chosen}
            />
          </div>
          <div className="min-w-0">
            <MemorySection key={thread} thread={thread} />
          </div>
        </div>
      </div>
      {outputs}
      <PanelChanges
        pulls={pulls}
        facts={facts}
        local={localChanges(responses)}
        onLocal={() => open.tab("changes")}
      />
    </>
  );
}
