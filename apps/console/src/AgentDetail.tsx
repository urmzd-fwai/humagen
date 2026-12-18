import { defaultCopy } from "@humagen/components";
import { SettingsIcon } from "@humagen/renderweb";
import { type ReactNode, useEffect, useMemo, useRef, useState } from "react";
import type { AgentEvaluationHealth } from "../../../packages/client/src/generated/types.ts";
import { AgentAlertRules } from "./AgentAlertRules.tsx";
import { BuilderButton } from "./AgentBuilder.tsx";
import { AgentHealth, AgentStats } from "./AgentHealth.tsx";
import { AgentHomeTab } from "./AgentHomeTab.tsx";
import { AgentIntegrations } from "./AgentIntegrations.tsx";
import { AgentLookEditor, AgentStarters } from "./AgentLookEditor.tsx";
import { AgentMemory } from "./AgentMemory.tsx";
import { ReviewSettings } from "./AgentReviewSettings.tsx";
import { AgentGeneral, AgentSettingsNav, type SettingsTab } from "./AgentSettings.tsx";
import { AgentSkills, useAlwaysSkills } from "./AgentSkills.tsx";
import { useActsOn } from "./actsOn.ts";
import {
  type AgentSpec,
  type Alert,
  type AlertRule,
  ApiError,
  api,
  callGovernance,
  type Group,
  type ModelPolicy,
  type ModelRef,
  type Note,
  type ProjectView,
  type Revision,
  type Source,
  type SuiteView,
} from "./api.ts";
import { ApproversField } from "./approvers.tsx";
import { agentShown } from "./branding.ts";
import { follow, Tag } from "./cards.tsx";
import { Evals } from "./Evals.tsx";
import { CallPolicyEditor, useReach } from "./Governance.tsx";
import { chainProblem, defaultModel, ModelChain, POLICY } from "./ModelChain.tsx";
import { ASK_PERSON, approvable, withAsking } from "./people.ts";
import { accessLabel, accessOf, homeName } from "./projects.ts";
import { type AgentTab, href } from "./route.ts";
import { HistoryRow, SettingRow, SettingsGroup } from "./SettingsParts.tsx";
import { TokenField } from "./TokenField.tsx";
import {
  AgentMark,
  ago,
  boxedRows,
  button,
  Chip,
  Count,
  card,
  field,
  Label,
  Menu,
  MoreMenu,
  type Option,
  Page,
  PickMany,
  Problem,
  primary,
  Section,
  textAction,
  textLink,
} from "./ui.tsx";

export type Tab = AgentTab;

/** Approvals on calls to single agents: each holds the agent tool's calls to the agent it names. */
const callApprovals = (spec: AgentSpec) =>
  (spec.approvals ?? []).filter((t) => t.startsWith("tag_"));

/** Whether two specs hold the same fields and values, in whatever order their keys are written. */
function sameSpec(a: AgentSpec, b: AgentSpec): boolean {
  const sorted = (v: unknown): unknown =>
    Array.isArray(v)
      ? v.map(sorted)
      : v && typeof v === "object"
        ? Object.fromEntries(
            Object.entries(v)
              .filter(([, x]) => x !== undefined)
              .sort(([x], [y]) => (x < y ? -1 : x > y ? 1 : 0))
              .map(([k, x]) => [k, sorted(x)]),
          )
        : v;
  return JSON.stringify(sorted(a)) === JSON.stringify(sorted(b));
}

/** A rough size. Models count tokens differently, so this is a guide, not a bill. */
function approxTokens(text: string): number {
  return Math.ceil(text.length / 4);
}

/** Lines only in one side, in order: enough to see what a revision changed. */
function diff(before: string, after: string): { sign: "+" | "-" | " "; line: string }[] {
  const a = before.split("\n");
  const b = after.split("\n");
  // Longest common subsequence, by line.
  const lcs: number[][] = Array.from({ length: a.length + 1 }, () =>
    new Array<number>(b.length + 1).fill(0),
  );
  for (let i = a.length - 1; i >= 0; i--) {
    for (let j = b.length - 1; j >= 0; j--) {
      const row = lcs[i] as number[];
      row[j] =
        a[i] === b[j]
          ? ((lcs[i + 1] as number[])[j + 1] ?? 0) + 1
          : Math.max((lcs[i + 1] as number[])[j] ?? 0, row[j + 1] ?? 0);
    }
  }
  const out: { sign: "+" | "-" | " "; line: string }[] = [];
  let i = 0;
  let j = 0;
  while (i < a.length && j < b.length) {
    if (a[i] === b[j]) {
      out.push({ sign: " ", line: a[i] as string });
      i++;
      j++;
    } else if (((lcs[i + 1] as number[])[j] ?? 0) >= ((lcs[i] as number[])[j + 1] ?? 0)) {
      out.push({ sign: "-", line: a[i++] as string });
    } else {
      out.push({ sign: "+", line: b[j++] as string });
    }
  }
  while (i < a.length) out.push({ sign: "-", line: a[i++] as string });
  while (j < b.length) out.push({ sign: "+", line: b[j++] as string });
  return out;
}

function Diff({ before, after }: { before: string; after: string }) {
  const lines = diff(before, after);
  if (lines.every((l) => l.sign === " "))
    return <p className="text-aui-xs text-aui-muted">The prompt did not change.</p>;
  return (
    <pre className="aui-scroll max-h-72 overflow-auto rounded-aui border border-aui-border p-2 font-aui-mono text-aui-xs">
      {lines.map((l, n) => (
        <div
          key={n}
          className={
            l.sign === "+"
              ? "bg-aui-ok/15 text-aui-fg"
              : l.sign === "-"
                ? "bg-aui-bad/15 text-aui-fg"
                : "text-aui-muted"
          }
        >
          <span className="inline-block w-4 select-none">{l.sign}</span>
          {l.line || " "}
        </div>
      ))}
    </pre>
  );
}

/**
 * Which models an agent runs on, in order, and when it moves to the next. Each
 * agent owns its chain. An agent saved while following an old workspace policy
 * shows that policy's models here, and saving makes them its own.
 */
function ModelTab({
  spec,
  editable,
  policies,
  onChange,
}: {
  spec: AgentSpec;
  editable: boolean;
  policies: ModelPolicy[];
  onChange: (patch: Partial<AgentSpec>) => void;
  onManage?: () => void;
}) {
  const onPolicy = spec.provider === POLICY;
  const followed = onPolicy ? policies.find((p) => p.name === spec.model) : undefined;
  const chain: ModelRef[] = onPolicy
    ? (followed?.models ?? [{ provider: "anthropic", model: defaultModel.anthropic ?? "" }])
    : [
        { provider: spec.provider, model: spec.model, effort: spec.effort },
        ...(spec.fallbacks ?? []),
      ];
  const fallbackOn = onPolicy ? (followed?.fallback_on ?? []) : (spec.fallback_on ?? []);
  const writeChain = (models: ModelRef[], when: string[]) => {
    const [primary, ...rest] = models;
    if (!primary) return;
    onChange({
      provider: primary.provider,
      model: primary.model,
      // The primary's effort is the agent's; each fallback keeps its own.
      effort: primary.effort || undefined,
      fallbacks: rest.length > 0 ? rest : undefined,
      fallback_on: rest.length > 0 && when.length > 0 ? when : undefined,
    });
  };

  return (
    <div className="flex flex-col gap-8">
      <Section
        title="Models"
        hint="Each model with its own effort, tried in order: when one cannot answer, the next one does."
      >
        {onPolicy && (
          <p className="text-aui-xs text-aui-muted">
            {followed
              ? `These models come from the shared chain "${spec.model}" this agent used to follow. Saving keeps them as its own.`
              : `This agent followed a shared chain named "${spec.model}" that no longer exists. Pick its models below.`}
          </p>
        )}
        <ModelChain
          models={chain}
          fallbackOn={fallbackOn}
          editable={editable}
          onChange={writeChain}
        />
      </Section>
    </div>
  );
}

/** What is wrong with an agent's models, before the server says so. */
export function policyProblem(spec: AgentSpec, policies: ModelPolicy[] = []): string | null {
  if (spec.provider === POLICY)
    return policies.some((p) => p.name === spec.model)
      ? null
      : `The workspace has no policy named ${spec.model}.`;
  return chainProblem(
    [{ provider: spec.provider, model: spec.model }, ...(spec.fallbacks ?? [])],
    spec.fallback_on ?? [],
  );
}

/** Why a built-in agent's editor is read only. */
export const BUILTIN_LOCKED =
  "This agent is built in. The platform provides it, so its prompt and setup cannot be changed. Create a new agent to make your own.";

/** One agent: its prompt, its setup, how it is measured, and its history. */
export function AgentDetail({
  onBuilderSession,
  revision,
  tab: wanted = "prompt",
  onTab,
  agents,
  sources,
  suites,
  rules,
  alerts,
  stats,
  workspaceDefault = "",
  tree = [],
  home,
  personalProject,
  canWrite,
  canGovern = false,
  canLinkSlack = false,
  builtin = false,
  builderProtected = false,
  canEval,
  canAlert,
  canKnowledge = false,
  onBack,
  onChanged,
  onRulesChanged,
  onSuitesChanged,
  onSourcesChanged,
  onOpenRun,
  onOpenSource,
  onOpenAlerts,
  onHomed,
  policies = [],
  onManagePolicies,
  seed,
  onRetired,
  onOpenThread,
  operations,
}: {
  /**
   * How the agent is running, at the top of its Overview: its state, its
   * last run, its handoffs and, for a Draft, Resume Setup (AgentOperations).
   */
  operations?: ReactNode;
  onBuilderSession?: (id: string) => void;
  /** null creates a new agent. */
  revision: Revision | null;
  /** The tab on screen. The address holds it, so a link can open any tab. */
  tab?: Tab;
  onTab?: (next: Tab) => void;
  agents: Revision[];
  sources: Source[];
  suites: SuiteView[];
  rules: AlertRule[];
  alerts: Alert[];
  stats: Group | undefined;
  /** Who answers a message that tags no agent in the workspace itself. */
  workspaceDefault?: string;
  /** The project tree, for the title of the project whose members see the agent. */
  tree?: ProjectView[];
  /** The project a saved agent is homed in, which says who sees it. None, or "~", is the workspace. */
  home?: string;
  /** The signed-in person's Personal project: an agent homed there is private to them. */
  personalProject?: string;
  canWrite: boolean;
  /** Holds projects:govern, which homing out of a company project needs. */
  canGovern?: boolean;
  /** clients:write: may connect the agent's own Slack app. */
  canLinkSlack?: boolean;
  /** Provided by the platform. It can be read and run, and its memory kept, but its spec is not saved here. */
  builtin?: boolean;
  /**
   * The builder's tools may not change it (`protected` on `GET /api/v1/agents`):
   * the entry agent, the analyst and the approval agent. Its Evals tab offers
   * no Draft a Fix.
   */
  builderProtected?: boolean;
  canEval: boolean;
  canAlert: boolean;
  /** May create knowledge sources, to attach a new one from here. */
  canKnowledge?: boolean;
  /** Kept for callers; projects scope alert rules once rules take one. */
  projects?: string[];
  onBack: () => void;
  onChanged: (name: string) => void;
  onRulesChanged: () => void;
  onSuitesChanged: () => void;
  onSourcesChanged?: () => void;
  onOpenRun: (id: string) => void;
  onOpenSource?: (name: string) => void;
  onOpenAlerts?: () => void;
  /** Kept for callers: approvals waiting are answered on the Approvals page now. */
  onOpenTask?: (thread: string) => void;
  /** Who sees the agent changed. */
  onHomed?: () => void;
  /** The workspace's model policies an agent can follow. */
  policies?: ModelPolicy[];
  onManagePolicies?: () => void;
  /** What to show before the revisions and memory are fetched, for the gallery and tests. */
  seed?: { history?: Revision[]; notes?: Note[] };
  /** Kept for callers: the Approvals page offers notes by the signed-in person now. */
  viewer?: string;
  /** The agent was retired from its settings. */
  onRetired?: () => void;
  /** Open a session started from its home. */
  onOpenThread?: (id: string) => void;
}) {
  const saved: AgentSpec = revision?.spec ?? {
    name: "",
    description: "",
    // No model until one is picked: an agent runs only on a provider someone set up.
    provider: "",
    model: "",
    system_prompt: "",
    access: { spawn: [] },
  };
  const [spec, setSpec] = useState<AgentSpec>(saved);
  // A tab that needs a saved agent falls back to the prompt until there is one.
  const [own, setOwn] = useState<Tab>(wanted);
  const asked = onTab ? wanted : own;
  const tab: Tab =
    revision ||
    [
      "prompt",
      "model",
      "access",
      "calls",
      "queue",
      "skills",
      "context",
      "integrations",
      "review",
    ].includes(asked)
      ? asked
      : "prompt";
  const setTab = (next: Tab) => (onTab ? onTab(next) : setOwn(next));
  const [newSource, setNewSource] = useState("");
  const [problem, setProblem] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);
  const [history, setHistory] = useState<Revision[]>(seed?.history ?? []);
  // Read by Overview's health block and shown among its figures.
  const [health, setHealth] = useState<AgentEvaluationHealth | null>();
  const [notes, setNotes] = useState<Note[]>(seed?.notes ?? []);
  const set = (patch: Partial<AgentSpec>) => setSpec((s) => ({ ...s, ...patch }));
  const name = revision?.spec.name ?? "";
  const actsOn = useActsOn()[name] ?? [];
  // The server refuses a built-in's revision, so the editor does not offer one.
  const editable = canWrite && !(builtin && revision);

  // A new revision of the same agent replaces the draft with what was saved,
  // except the one a refused save put back: the draft waits to be saved again.
  const keepDraft = useRef(false);
  // biome-ignore lint/correctness/useExhaustiveDependencies: reset when the saved revision changes
  useEffect(() => {
    if (keepDraft.current) {
      keepDraft.current = false;
      return;
    }
    setSpec(saved);
    setProblem(null);
  }, [revision?.spec.name, revision?.rev]);

  // biome-ignore lint/correctness/useExhaustiveDependencies: reload when a revision lands
  useEffect(() => {
    if (!name) return setHistory([]);
    let live = true;
    api
      .history(name)
      .then((h) => live && setHistory(h))
      .catch(() => live && setHistory([]));
    return () => {
      live = false;
    };
  }, [name, revision?.rev]);

  const noteRequest = useRef(0);
  const noteAgent = useRef(name);
  const loadNotes = () => {
    const request = ++noteRequest.current;
    if (noteAgent.current !== name) {
      noteAgent.current = name;
      setNotes([]);
    }
    if (name)
      api
        .memory(name)
        .then((fresh) => {
          if (request === noteRequest.current) setNotes(fresh);
        })
        .catch(() => {});
  };
  // biome-ignore lint/correctness/useExhaustiveDependencies: reload when the agent changes or its tab is opened
  useEffect(loadNotes, [name, tab]);

  const proposed = notes.filter((n) => n.status === "pending");

  const dirty = useMemo(() => sameSpec(spec, saved) === false, [spec, saved]);
  // Always skills are kept apart from the spec, for one revision; Save writes both.
  const always = useAlwaysSkills(revision ? name : null, revision?.rev);
  const pending = dirty || always.dirty;
  const myRules = rules.filter((r) => r.agent === name);
  const myOpen = alerts.filter((a) => a.agent === name && !a.acked_by).length;
  const mySuites = suites.filter((s) => s.target === "agent" && s.subject === name);
  const spawn = spec.access?.spawn ?? [];
  const reads = spec.sources ?? [];
  // A caller is only offered the agents whose own policy would take its call.
  const reach = useReach(revision ? name : null, revision?.rev);
  const reachOf = new Map((reach ?? []).map((r) => [r.agent, r]));
  const callable = agents.filter(
    (a) =>
      a.spec.name !== spec.name && (reach === null || reachOf.get(a.spec.name)?.admits !== false),
  );
  const refusing =
    reach === null
      ? []
      : agents.filter(
          (a) => a.spec.name !== spec.name && reachOf.get(a.spec.name)?.admits === false,
        );
  const [waiting, setWaiting] = useState(0);
  // The queue's count shows on its tab before the tab is opened.
  useEffect(() => {
    if (!name) return;
    let live = true;
    callGovernance
      .approvalQueue(name, "open")
      .then((r) => live && setWaiting(r.messages.length))
      .catch(() => {});
    return () => {
      live = false;
    };
  }, [name]);
  const heldCalls = callApprovals(spec);
  // The tools approval can be required for, as the Approvals section lists them.
  const approvalTools = approvable(spec).filter(
    (t) => !t.startsWith("tag_") && t !== "person_tools" && t !== "mcp:person_tools:write",
  );

  const save = async () => {
    setSaving(true);
    setProblem(null);
    try {
      // Message choices are the workspace's now (Settings, Model providers); an agent's
      // own, from before, are kept as they are for one release.
      const draft = spec;
      const next = revision
        ? dirty
          ? await api.reviseAgent(draft, revision.rev)
          : revision
        : await api.createAgent(draft);
      // Then the Always skills, for the revision just saved: they name the
      // revision, so they can only follow it.
      const refused = always.dirty ? await always.save(next.rev, true) : null;
      if (refused !== null) {
        // Half a save would leave a skill moved to Always in neither list, so
        // a revision written for this Save is put back, and the Always skills
        // kept before are kept for it. What was changed waits to be saved again.
        const end = (line: string) => line.replace(/[.\s]*$/, ".");
        let said = end(`The Always skills could not be saved: ${refused}`);
        if (revision && next !== revision) {
          // The message stays when the revisions are read again.
          keepDraft.current = true;
          try {
            const back = await api.reviseAgent(revision.spec, next.rev);
            await always.rekeep(revision.rev, back.rev);
            said += " Nothing was changed, and your changes wait to be saved again.";
            onChanged(back.spec.name);
          } catch (e) {
            said += ` ${end(`The rest of the agent was saved and could not be put back: ${e instanceof ApiError ? e.message : "try again"}`)}`;
            onChanged(next.spec.name);
          }
        }
        setProblem(said);
        return;
      }
      if (dirty || !revision) onChanged(next.spec.name);
    } catch (e) {
      setProblem(e instanceof ApiError ? e.message : "The agent could not be saved.");
    } finally {
      setSaving(false);
    }
  };

  const restore = async (old: Revision) => {
    if (!revision) return;
    setProblem(null);
    try {
      const next = await api.reviseAgent(old.spec, revision.rev, old.rev);
      onChanged(next.spec.name);
    } catch (e) {
      setProblem(e instanceof ApiError ? e.message : "The revision could not be restored.");
    }
  };

  // A new agent has only the sections its spec holds; a saved one has them all.
  // Its Integrations are its GitHub review rules alone: a Slack bot needs it saved.
  const has = (t: SettingsTab) =>
    !!revision ||
    t === "prompt" ||
    t === "model" ||
    t === "access" ||
    t === "calls" ||
    t === "queue" ||
    t === "skills" ||
    t === "context" ||
    t === "integrations" ||
    t === "review";
  const counts: Partial<Record<SettingsTab, number>> = {
    calls: spawn.length,
    queue: waiting,
    context: reads.length,
    memory: proposed.length,
    evals: mySuites.length,
    alerts: myRules.length,
    revisions: history.length,
  };
  const atHome = !!revision && tab === "home";
  const shownName = revision ? agentShown(name) : spec.name || "New agent";
  // How it is picked for a message that names no agent: part of who it is, on
  // Profile, and with the instructions while a new agent has no Profile yet.
  const pickedHow = (
    <>
      <SettingRow
        wide
        label="Description"
        hint="One or two lines on what this agent is for. It reads this first when deciding whether to take a message that names no agent, the way a skill's description is read."
        control={
          <textarea
            aria-label="Description"
            className={`${field} min-h-14`}
            value={spec.description ?? ""}
            readOnly={!editable}
            maxLength={400}
            onChange={(e) => set({ description: e.target.value })}
          />
        }
      />
      <SettingRow
        label="Only when tagged"
        hint="On, it answers only a message that names it, and is never asked about one that names no agent."
        control={
          <input
            type="checkbox"
            className="humagen-switch"
            aria-label="Only when tagged"
            checked={spec.tagged_only === true}
            disabled={!editable}
            onChange={(e) => set({ tagged_only: e.target.checked || undefined })}
          />
        }
      />
    </>
  );

  return (
    <Page
      // Where the page sits, as a path: Agents / its name / the section open.
      back={
        atHome || !revision
          ? { label: defaultCopy.navigation.agents, onClick: onBack }
          : [
              { label: defaultCopy.navigation.agents, onClick: onBack },
              { label: shownName, onClick: () => setTab("home") },
            ]
      }
      icon={atHome ? undefined : <AgentMark name={spec.name || "?"} size={32} />}
      title={
        atHome
          ? shownName
          : revision
            ? defaultCopy.agentSettings.sections[tab as SettingsTab]
            : shownName
      }
      meta={
        atHome ? (
          <>
            <span>@{name}</span>
            {workspaceDefault === name && <Chip>{defaultCopy.workspaceDefault}</Chip>}
            {actsOn.length > 0 && <ActsOn events={actsOn} />}
          </>
        ) : revision ? (
          <>
            <span>Revision {revision.rev}</span>
            <span>
              {revision.spec.provider} / {revision.spec.model}
            </span>
            <span>
              Saved {ago(revision.created_at)} by {revision.created_by_name || revision.created_by}
            </span>
            {workspaceDefault === name && <Chip>{defaultCopy.workspaceDefault}</Chip>}
          </>
        ) : (
          <span>Not saved yet</span>
        )
      }
      actions={
        atHome ? (
          <>
            {editable && onBuilderSession && (
              <BuilderButton name={name} onOpen={onBuilderSession} className={button} />
            )}
            <button
              type="button"
              className={editable ? primary : button}
              onClick={() => setTab("overview")}
            >
              <SettingsIcon aria-hidden className="size-4" />
              {defaultCopy.agentSettings.settings}
            </button>
          </>
        ) : editable || always.dirty ? (
          <>
            {editable && revision && onBuilderSession && (
              <BuilderButton name={name} onOpen={onBuilderSession} />
            )}
            {pending && <span className="text-aui-xs text-aui-muted">Unsaved changes</span>}
            {pending && revision && (
              <button
                type="button"
                className={button}
                onClick={() => {
                  setSpec(saved);
                  always.reset();
                }}
              >
                Discard
              </button>
            )}
            <button
              type="button"
              className={primary}
              disabled={!pending || saving || always.busy || policyProblem(spec, policies) !== null}
              onClick={save}
            >
              {!revision
                ? "Create Agent"
                : !dirty && always.dirty
                  ? defaultCopy.agentSkills.save
                  : `Save as Revision ${revision.rev + 1}`}
            </button>
          </>
        ) : undefined
      }
    >
      {atHome ? (
        <AgentHomeTab
          revision={revision}
          // The platform's own agents are the workspace's.
          home={builtin ? undefined : home}
          stats={stats}
          canWrite={canWrite}
          onLook={() => setTab("starters")}
          onOpenThread={onOpenThread}
        />
      ) : (
        <div className="grid min-w-0 gap-6 lg:grid-cols-[12rem_minmax(0,1fr)]">
          <AgentSettingsNav
            name={name}
            tab={tab as SettingsTab}
            onTab={setTab}
            has={has}
            counts={counts}
          />
          <div className="flex min-w-0 flex-col gap-6" data-section-body={tab}>
            {revision && tab === "overview" && (
              // How it is running, then the analytics: the figures first, health
              // among them, then each list in a block of its own.
              <>
                {operations}
                <AgentStats
                  stats={stats}
                  openAlerts={myOpen}
                  suites={mySuites.length}
                  health={health}
                />
                <AgentHealth
                  name={name}
                  headless
                  onHealth={setHealth}
                  suites={mySuites}
                  canRun={canEval}
                  onSuitesChanged={onSuitesChanged}
                />
              </>
            )}
            {revision && (tab === "general" || tab === "look") && (
              <AgentGeneral
                revision={revision}
                canWrite={editable || (canWrite && builtin)}
                // The platform writes it again (its own, a Store package's, the
                // platform file's), so it is paused, never retired.
                builtin={
                  builtin ||
                  !!revision.package ||
                  [revision, ...history].some(
                    (r) => r.created_by === "file" || r.created_by === "startup",
                  )
                }
                onRetired={() => onRetired?.()}
              >
                {/* Appearance is part of who it is (owner, 2026-12-10); its old address opens here. */}
                <AgentLookEditor name={name} canWrite={canWrite} />
                <Section title={defaultCopy.agentSettings.picked}>
                  <div className={boxedRows}>{pickedHow}</div>
                </Section>
              </AgentGeneral>
            )}
            {revision && tab === "starters" && <AgentStarters name={name} canWrite={canWrite} />}
            {revision && (tab === "integrations" || tab === "slack" || tab === "review") && (
              <AgentIntegrations
                name={name}
                canLink={canLinkSlack}
                canEdit={editable}
                open={tab === "slack" ? "slack" : tab === "review" ? "github" : null}
                githubSet={!!spec.review}
                github={
                  <ReviewSettings
                    spec={spec}
                    saved={saved}
                    editable={editable}
                    onChange={setSpec}
                  />
                }
              />
            )}

            {builtin && revision && (
              <p data-testid="agent-locked" className={`${card} text-aui-sm text-aui-muted`}>
                {BUILTIN_LOCKED}
              </p>
            )}

            {heldCalls.length > 0 && (
              <div
                data-testid="agent-held-calls"
                className={`${card} flex flex-wrap items-center justify-between gap-3`}
              >
                <p className="min-w-0 flex-1 text-aui-sm text-aui-fg">
                  This agent asks for approval before calling{" "}
                  {heldCalls.map((t) => t.slice(4)).join(", ")}. Each of those calls waits until a
                  person approves it.
                </p>
                {editable && (
                  <button
                    type="button"
                    className={button}
                    onClick={() =>
                      set({
                        approvals: (spec.approvals ?? []).filter((t) => !t.startsWith("tag_")),
                      })
                    }
                  >
                    Remove It
                  </button>
                )}
              </div>
            )}

            <Problem message={problem} />

            {tab === "prompt" && (
              <section className="flex flex-col gap-3">
                {!revision && (
                  <Label text="Name" hint="Letters, digits and dashes. It cannot change later.">
                    <input
                      className={field}
                      value={spec.name}
                      required
                      onChange={(e) => set({ name: e.target.value })}
                    />
                  </Label>
                )}
                {!revision && <div className={boxedRows}>{pickedHow}</div>}
                <div className="flex flex-col gap-1">
                  <div className="flex flex-wrap items-baseline justify-between gap-x-3 gap-y-1">
                    <label
                      htmlFor="agent-prompt"
                      className="text-aui-xs font-medium text-aui-muted"
                    >
                      System prompt
                    </label>
                    <span className="text-aui-2xs tabular-nums text-aui-muted">
                      {spec.system_prompt.split("\n").length}{" "}
                      {spec.system_prompt.includes("\n") ? "lines" : "line"},{" "}
                      {spec.system_prompt.length.toLocaleString()} characters, about{" "}
                      {approxTokens(spec.system_prompt).toLocaleString()} tokens
                    </span>
                  </div>
                  <textarea
                    id="agent-prompt"
                    className={`${field} humagen-glass resize-y font-aui-mono text-aui-sm leading-relaxed`}
                    value={spec.system_prompt}
                    readOnly={!editable}
                    spellCheck={false}
                    placeholder="Who the agent is, what it is for, how it should answer, and what it must never do."
                    onChange={(e) => set({ system_prompt: e.target.value })}
                  />
                </div>
                {revision && dirty && spec.system_prompt !== saved.system_prompt && (
                  <details className={card} open>
                    <summary className="cursor-pointer text-aui-sm text-aui-fg">
                      Changes since revision {revision.rev}
                    </summary>
                    <div className="pt-2">
                      <Diff before={saved.system_prompt} after={spec.system_prompt} />
                    </div>
                  </details>
                )}
                {revision && (
                  <p className="text-aui-xs text-aui-muted">
                    Runs and evals use the saved revision. Save your changes, then run the evals to
                    compare this revision with the last.
                  </p>
                )}
              </section>
            )}

            {tab === "model" && (
              <ModelTab
                spec={spec}
                editable={editable}
                policies={policies}
                onChange={(patch) => set(patch)}
                onManage={onManagePolicies}
              />
            )}

            {tab === "access" && (
              <div className="flex flex-col gap-8">
                {revision && (
                  <SettingsGroup title={defaultCopy.agentSettings.sections.access}>
                    <WhoSeesIt
                      name={name}
                      home={home}
                      personalProject={personalProject}
                      tree={tree}
                      builtin={builtin}
                      canChange={canWrite && !builtin}
                      canGovern={canGovern}
                      onChanged={() => onHomed?.()}
                    />
                  </SettingsGroup>
                )}
                <SettingsGroup title="Connections">
                  <SettingRow
                    label="Use the requester's connections"
                    hint={
                      <>
                        Only the tools the person asking has connected and approved. Their
                        credentials are never shared.{" "}
                        <a href="/connections" className={textLink}>
                          Review Plugins
                        </a>
                      </>
                    }
                    control={
                      <input
                        type="checkbox"
                        className="humagen-switch"
                        aria-label="Use the requester's connections"
                        checked={(spec.tools ?? []).some(
                          (tool) => tool === "person_tools" || tool === "mcp:person_tools:write",
                        )}
                        disabled={!editable}
                        onChange={(e) => {
                          const on = e.target.checked;
                          setSpec((current) => ({
                            ...current,
                            tools: [
                              ...(current.tools ?? []).filter(
                                (tool) =>
                                  tool !== "person_tools" && tool !== "mcp:person_tools:write",
                              ),
                              ...(on ? ["person_tools"] : []),
                            ],
                            ...(!on
                              ? {
                                  approvals: current.approvals?.filter(
                                    (tool) =>
                                      tool !== "person_tools" && tool !== "mcp:person_tools:write",
                                  ),
                                }
                              : {}),
                          }));
                        }}
                      />
                    }
                  />
                </SettingsGroup>
              </div>
            )}

            {tab === "calls" && (
              <div className="flex flex-col gap-8">
                <SettingsGroup
                  title="Agents it hands work to"
                  hint="Only agents that take its calls are offered."
                  count={spawn.length}
                >
                  <SettingRow
                    wide
                    label="Agents"
                    control={
                      <TokenField
                        label="Agents it hands work to"
                        value={spawn}
                        options={callable.map((a) => ({
                          value: a.spec.name,
                          label: agentShown(a.spec.name),
                          hint:
                            reachOf.get(a.spec.name)?.approval === "required"
                              ? "Each call waits for approval"
                              : a.spec.description || undefined,
                          mark: <AgentMark name={a.spec.name} size={16} />,
                        }))}
                        placeholder="Add an agent"
                        empty="It hands work to no one"
                        disabled={!editable}
                        onChange={(next) => set({ access: { ...spec.access, spawn: next } })}
                      />
                    }
                  />
                  {refusing.length > 0 && (
                    <SettingRow
                      muted
                      label="Not open to it"
                      hint={`${refusing.map((a) => agentShown(a.spec.name)).join(", ")}. Their own call policy decides.`}
                    />
                  )}
                </SettingsGroup>
                {revision && <CallPolicyEditor agent={name} agents={agents} canWrite={canWrite} />}
              </div>
            )}

            {tab === "queue" && (
              <div className="flex flex-col gap-8">
                <SettingsGroup title="Asking people">
                  <SettingRow
                    label="It can ask a person"
                    hint="It asks someone to choose or reply, and waits for the answer."
                    control={
                      <input
                        type="checkbox"
                        className="humagen-switch"
                        aria-label="It can ask a person"
                        checked={(spec.tools ?? []).includes(ASK_PERSON)}
                        disabled={!editable}
                        onChange={(e) => {
                          const on = e.target.checked;
                          setSpec((s) => withAsking(s, on));
                        }}
                      />
                    }
                  />
                  <SettingRow
                    wide
                    label="Who answers its questions"
                    control={
                      <ApproversField
                        label="Who answers its questions"
                        value={spec.answerers}
                        disabled={!editable}
                        emptyRoles="Anyone in the workspace"
                        onChange={(next) =>
                          setSpec((s) => ({ ...s, answerers: next.length > 0 ? next : undefined }))
                        }
                      />
                    }
                  />
                </SettingsGroup>
                <SettingsGroup
                  title="Approvals"
                  hint="A use that needs approval waits for one. Nobody answering in time denies it."
                  actions={
                    // The calls waiting are answered on the Approvals page, narrowed to this agent.
                    revision ? (
                      <a
                        className={textAction}
                        href={href({ page: "approvals", agent: name })}
                        onClick={(e) => follow(e)}
                      >
                        See Waiting Calls
                        {waiting > 0 && <Count n={waiting} />}
                      </a>
                    ) : undefined
                  }
                >
                  <SettingRow
                    wide
                    label="Tools that need approval"
                    control={
                      <TokenField
                        label="Tools that need approval"
                        value={(spec.approvals ?? []).filter((t) => approvalTools.includes(t))}
                        options={approvalTools.map((t) => ({ value: t, label: t }))}
                        placeholder="Add a tool"
                        empty="No tool waits for approval"
                        disabled={!editable}
                        onChange={(next) =>
                          setSpec((s) => ({
                            ...s,
                            approvals: [
                              ...(s.approvals ?? []).filter((t) => !approvalTools.includes(t)),
                              ...next,
                            ],
                          }))
                        }
                      />
                    }
                  />
                  <SettingRow
                    wide
                    label="Who approves"
                    control={
                      <ApproversField
                        label="Who approves"
                        value={spec.approvers}
                        disabled={!editable}
                        emptyRoles="Anyone but the person who asked"
                        onChange={(next) =>
                          setSpec((s) => ({ ...s, approvers: next.length > 0 ? next : undefined }))
                        }
                      />
                    }
                  />
                  <SettingRow
                    label="The person who asked can approve"
                    control={
                      <input
                        type="checkbox"
                        className="humagen-switch"
                        aria-label="The person who asked can approve"
                        checked={spec.self_approval === true}
                        disabled={!editable}
                        onChange={(e) => set({ self_approval: e.target.checked || undefined })}
                      />
                    }
                  />
                </SettingsGroup>
              </div>
            )}

            {tab === "skills" && (
              <AgentSkills
                spec={spec}
                saved={saved}
                home={builtin ? "" : (home ?? "")}
                editable={editable}
                canWrite={canWrite}
                agentRevision={revision?.rev}
                always={revision ? always : null}
                onChange={setSpec}
              />
            )}
            {!revision && (tab === "integrations" || tab === "review") && (
              <ReviewSettings spec={spec} saved={saved} editable={editable} onChange={setSpec} />
            )}
            {tab === "context" && (
              <Section
                title="Sources it reads"
                hint="A source is shared: attaching it here does not copy it."
              >
                <PickMany
                  label="Sources it reads"
                  add="Attach Source"
                  disabled={!editable}
                  empty={sources.length === 0 ? "No sources exist yet." : "It reads no sources."}
                  value={reads.map((r) => r.name)}
                  options={sources.map((k) => ({
                    value: k.name,
                    label: k.name,
                    hint:
                      k.description ||
                      `${k.documents} ${k.documents === 1 ? "document" : "documents"}`,
                  }))}
                  onChange={(next) =>
                    set({
                      sources: next.map(
                        (n) =>
                          reads.find((r) => r.name === n) ?? { name: n, uri: `knowledge://${n}` },
                      ),
                    })
                  }
                />
                {onOpenSource && reads.length > 0 && (
                  <p className="flex flex-wrap gap-x-3 text-aui-xs text-aui-muted">
                    Open:
                    {reads.map((r) => (
                      <button
                        key={r.name}
                        type="button"
                        className="underline hover:text-aui-fg"
                        onClick={() => onOpenSource(r.name)}
                      >
                        {r.name}
                      </button>
                    ))}
                  </p>
                )}
                {editable && canKnowledge && (
                  <form
                    className="flex flex-wrap gap-2"
                    onSubmit={(e) => {
                      e.preventDefault();
                      const chosen = newSource.trim();
                      setProblem(null);
                      api
                        .createSource(chosen, "")
                        .then(() => {
                          setNewSource("");
                          onSourcesChanged?.();
                          set({
                            sources: [...reads, { name: chosen, uri: `knowledge://${chosen}` }],
                          });
                        })
                        .catch((err) =>
                          setProblem(
                            err instanceof ApiError
                              ? err.message
                              : "The source could not be created.",
                          ),
                        );
                    }}
                  >
                    <input
                      aria-label="New source name"
                      className={`${field} h-8 max-w-xs flex-1`}
                      placeholder="Or name a new source"
                      value={newSource}
                      onChange={(e) => setNewSource(e.target.value)}
                    />
                    <button type="submit" className={button} disabled={!newSource.trim()}>
                      Create and Attach
                    </button>
                  </form>
                )}
                <p className="text-aui-xs text-aui-muted">
                  Attaching a source records the intent and its evals run against it. Retrieval
                  inside a run is not wired yet. Save the agent to keep a change.
                </p>
              </Section>
            )}

            {tab === "memory" && revision && (
              <AgentMemory name={name} notes={notes} canWrite={canWrite} onChanged={loadNotes} />
            )}

            {tab === "evals" && revision && (
              <Evals
                target="agent"
                subject={name}
                suites={suites}
                canWrite={canEval}
                onChanged={onSuitesChanged}
                onOpenRun={onOpenRun}
                // Draft a Fix: for a person who may change agents, on one the builder may change.
                onDraftFix={canWrite && !builderProtected ? onBuilderSession : undefined}
              />
            )}

            {tab === "alerts" && revision && (
              <AgentAlertRules
                name={name}
                rules={myRules}
                canWrite={canAlert}
                onChanged={onRulesChanged}
                onOpenAlerts={onOpenAlerts}
              />
            )}

            {tab === "revisions" && revision && (
              <SettingsGroup title="History" count={history.length}>
                {history.map((h, i) => {
                  const older = history[i + 1];
                  const changed = older ? changedParts(older.spec, h.spec) : [];
                  return (
                    <HistoryRow
                      key={h.rev}
                      current={h.rev === revision.rev}
                      title={`Revision ${h.rev}`}
                      tags={
                        <>
                          {h.rev === revision.rev && <Chip>Current</Chip>}
                          {older ? (
                            changed.map((part) => <Tag key={part}>{part}</Tag>)
                          ) : (
                            <span className="text-aui-xs text-aui-muted">First revision</span>
                          )}
                        </>
                      }
                      meta={
                        // Who and when, each a field of its own (DES-002).
                        <span className="flex gap-3">
                          <span>{h.created_by_name || h.created_by}</span>
                          <span>{ago(h.created_at)}</span>
                        </span>
                      }
                      menu={
                        editable && h.rev !== revision.rev ? (
                          <MoreMenu
                            label={`More for revision ${h.rev}`}
                            items={[
                              {
                                label: `Restore as Revision ${revision.rev + 1}`,
                                onSelect: () => restore(h),
                              },
                            ]}
                          />
                        ) : undefined
                      }
                    >
                      {older && older.spec.system_prompt !== h.spec.system_prompt ? (
                        <Diff before={older.spec.system_prompt} after={h.spec.system_prompt} />
                      ) : older ? (
                        <p className="text-aui-xs text-aui-muted">
                          The instructions did not change. {h.spec.provider} / {h.spec.model}
                        </p>
                      ) : undefined}
                    </HistoryRow>
                  );
                })}
              </SettingsGroup>
            )}
          </div>
        </div>
      )}
    </Page>
  );
}

const accessWords = defaultCopy.agentAccess;

/**
 * Who sees an agent: Private (homed in the person's Personal project), the
 * workspace, or the members of the project it is homed in. Where it answers is
 * the allow lists' business, so a change here strands nothing.
 */
function WhoSeesIt({
  name,
  home,
  personalProject,
  tree,
  builtin,
  canChange,
  canGovern,
  onChanged,
}: {
  name: string;
  home?: string;
  personalProject?: string;
  tree: ProjectView[];
  builtin: boolean;
  canChange: boolean;
  canGovern: boolean;
  onChanged: () => void;
}) {
  const [problem, setProblem] = useState<string | null>(null);
  // A pick shows at once, until the agent list says where the agent is now.
  const [pending, setPending] = useState<{ from: string; to: string } | null>(null);
  // The platform's own agents are the workspace's.
  const access = accessOf(builtin ? undefined : home, personalProject, tree);
  const current = access.kind === "workspace" ? "" : access.project;
  const mine = homeName(personalProject);
  const options: Option[] = [];
  if (mine && !builtin) {
    options.push({ value: mine, label: accessWords.private, hint: accessWords.privateHint });
  }
  options.push({ value: "~", label: accessWords.workspace, hint: accessWords.workspaceHint });
  // Another project's members, or someone else's Personal project, is kept as it is.
  if (access.kind !== "workspace" && access.project !== mine) {
    options.push({
      value: access.project,
      label: accessLabel(access),
      hint:
        access.kind === "members" ? accessWords.membersHint(access.title) : accessWords.privateHint,
    });
  }
  const value = pending?.from === current ? pending.to : current || "~";
  const change = (to: string) => {
    if (to === value) return;
    setProblem(null);
    setPending({ from: current, to });
    api
      .setAgentHome(name, to)
      .then(onChanged)
      .catch((e) => {
        setPending(null);
        setProblem(e instanceof ApiError ? e.message : accessWords.failed);
      });
  };
  return (
    <>
      <SettingRow
        label={accessWords.label}
        hint={accessWords.hint}
        control={
          <span className="block w-60 max-w-full">
            <Menu
              label={accessWords.label}
              value={value}
              // Taking an agent out of a company project needs projects:govern.
              disabled={
                !canChange ||
                (!canGovern && tree.find((p) => p.name === current)?.kind === "company")
              }
              options={options}
              onChange={change}
            />
          </span>
        }
      />
      {problem && (
        <div className="px-4 pb-3">
          <Problem message={problem} />
        </div>
      )}
    </>
  );
}

/**
 * What changed between two revisions, as the sections that hold it, so a
 * history says what each revision did before anyone opens it.
 */
function changedParts(before: AgentSpec, after: AgentSpec): string[] {
  const same = (keys: (keyof AgentSpec)[]) =>
    keys.every((k) => JSON.stringify(before[k] ?? null) === JSON.stringify(after[k] ?? null));
  const s = defaultCopy.agentSettings.sections;
  const parts: [string, (keyof AgentSpec)[]][] = [
    [s.prompt, ["system_prompt"]],
    [s.model, ["provider", "model", "fallbacks", "fallback_on", "effort"]],
    [defaultCopy.agentSettings.picked, ["description", "tagged_only"]],
    [s.skills, ["skills"]],
    [s.context, ["sources"]],
    [s.access, ["access", "tools"]],
    [s.queue, ["approvals", "approvers", "self_approval", "answerers"]],
    [s.review, ["review"]],
  ];
  const out = parts.filter(([, keys]) => !same(keys)).map(([name]) => name);
  return out.length > 0 ? out : ["No setting changed"];
}

/**
 * The system events an agent acts on, read-only, each a link to its item in
 * Settings › Workspace › Events (RFC 0021): "Acts on: A call is held".
 */
function ActsOn({ events }: { events: readonly string[] }) {
  const words = defaultCopy.systemEvents;
  return (
    <span data-acts-on>
      {words.actsOn}:{" "}
      {events.map((key, i) => (
        <span key={key}>
          {i > 0 && ", "}
          <a
            className="underline-offset-2 hover:underline"
            href={href({ page: "settings", section: "events", event: key })}
          >
            {words.names[key] ?? key}
          </a>
        </span>
      ))}
    </span>
  );
}
