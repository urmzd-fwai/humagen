import { defaultCopy } from "@humagen/components";
import { NativeSelect, NativeSelectOption } from "@humagen/renderweb/ui/native-select";
import { type FormEvent, useCallback, useEffect, useState } from "react";
import {
  ApiError,
  api,
  type Policy,
  type PolicyChange,
  type PolicyScope,
  type ScopeUsage,
} from "./api.ts";
import { LimitField, PolicyBadge, UsageMeter } from "./UsageMeter.tsx";
import {
  ago,
  button,
  card,
  dollars,
  Empty,
  FlashNote,
  field,
  Label,
  Menu,
  Problem,
  pageLede,
  pageTitle,
  primary,
  SkeletonRows,
  useFlash,
} from "./ui.tsx";
import { money, SPEND_DRAFT } from "./usage.ts";

const approval = defaultCopy.limitApproval;

const kindWord: Record<PolicyScope["kind"], string> = {
  tenant: "Workspace",
  project: "Project",
  agent: "Agent",
  client: "Client",
};
const same = (a: PolicyScope, b: PolicyScope) =>
  a.kind === b.kind && (a.name ?? "") === (b.name ?? "");
const keyOf = (s: PolicyScope) => `${s.kind}:${s.name ?? ""}`;
const plain = (n: number) => n.toLocaleString();

/** A scope in words: "Workspace", "Project Launch". */
export function scopeName(s: PolicyScope): string {
  return s.name ? `${kindWord[s.kind]} ${s.name}` : kindWord[s.kind];
}

/** A policy's limits in one line, for lists and history. */
function brief(p: Policy): string {
  const parts = [
    p.max_runs ? `${plain(p.max_runs)} runs a ${p.period}` : "",
    p.max_concurrent ? `${plain(p.max_concurrent)} at once` : "",
    p.spend_limit ? `${dollars(p.spend_limit)} a ${p.period}` : "",
    p.max_lease ? `${dollars(p.max_lease)} a run` : "",
    p.max_tokens ? `${plain(p.max_tokens)} tokens a ${p.period}` : "",
    p.action === "approve"
      ? p.max_grant
        ? approval.approvesUpTo(dollars(p.max_grant))
        : p.max_grant_tokens
          ? approval.approvesTokensUpTo(plain(p.max_grant_tokens))
          : approval.asks
      : "",
  ].filter(Boolean);
  return parts.join(", ") || "no limits";
}

/** Every policy in the workspace and where each scope stands. Reloads with `tick`. */
export function useBilling(tick = 0) {
  const [policies, setPolicies] = useState<Policy[]>([]);
  const [usage, setUsage] = useState<ScopeUsage[]>([]);
  const [changes, setChanges] = useState<PolicyChange[]>([]);
  const [loaded, setLoaded] = useState(false);
  const reload = useCallback(() => {
    Promise.all([api.policies(), api.usage(), api.policyHistory()])
      .then(([p, u, h]) => {
        setPolicies(p);
        setUsage(u);
        setChanges(h);
        setLoaded(true);
      })
      .catch(() => setLoaded(true));
  }, []);
  // biome-ignore lint/correctness/useExhaustiveDependencies: tick is the signal to load again
  useEffect(reload, [reload, tick]);
  return { policies, usage, changes, loaded, reload };
}

/** Where one scope stands against each limit it sets. Limits it does not set are left out. */
export function Meters({ usage, size = "row" }: { usage: ScopeUsage; size?: "row" | "header" }) {
  const warnAt = usage.warn_at / 100;
  // A limit that blocks cannot be passed, so a projection beyond it would promise something that will not happen.
  const ahead = (m: { limit: number; projected?: number }) =>
    usage.action === "block" && m.projected !== undefined && m.projected > m.limit
      ? undefined
      : m.projected;
  const named = (label: string) =>
    size === "row" ? <span className="text-aui-xs text-aui-muted">{label}</span> : null;
  const tokens = usage.tokens;
  if (
    usage.runs.limit <= 0 &&
    usage.concurrent.limit <= 0 &&
    usage.spend.limit <= 0 &&
    tokens.limit <= 0
  )
    return null;
  const lower = lowerBound(usage.spend);
  return (
    <div className="grid grid-cols-1 gap-x-6 gap-y-3 @lg:grid-cols-2 @4xl:grid-cols-3">
      {usage.runs.limit > 0 && (
        <div className="flex flex-col gap-1">
          {named(`Runs a ${usage.period}`)}
          <UsageMeter
            label="Runs"
            size={size}
            spent={usage.runs.used}
            limit={usage.runs.limit}
            projected={ahead(usage.runs)}
            warnAt={warnAt}
            period={usage.period}
            format={plain}
          />
        </div>
      )}
      {usage.concurrent.limit > 0 && (
        <div className="flex flex-col gap-1">
          {named("Running now")}
          <UsageMeter
            label="Running now"
            size={size}
            spent={usage.concurrent.used}
            limit={usage.concurrent.limit}
            warnAt={warnAt}
            format={plain}
          />
        </div>
      )}
      {usage.spend.limit > 0 && (
        <div className="flex flex-col gap-1">
          {named(`Spend a ${usage.period}`)}
          <UsageMeter
            label="Spend"
            size={size}
            spent={usage.spend.used}
            limit={usage.spend.limit}
            projected={usage.spend.metered ? ahead(usage.spend) : undefined}
            warnAt={warnAt}
            period={usage.period}
          />
          {lower && (
            <span data-testid="spend-lower-bound" className="text-aui-2xs text-aui-muted">
              {lower}
            </span>
          )}
        </div>
      )}
      {tokens.limit > 0 && (
        <div className="flex flex-col gap-1">
          {named(`Tokens a ${usage.period}`)}
          <UsageMeter
            label="Tokens"
            size={size}
            spent={tokens.used}
            limit={tokens.limit}
            projected={ahead(tokens)}
            warnAt={warnAt}
            period={usage.period}
            format={plain}
          />
        </div>
      )}
    </div>
  );
}

/**
 * Why a spend figure is a lower bound, in words, or null when it is exact:
 * calls with no price, and money in other currencies, are never counted as
 * dollars against the limit.
 */
export function lowerBound(spend: ScopeUsage["spend"]): string | null {
  const parts = [
    spend.unpriced_calls > 0
      ? `${plain(spend.unpriced_calls)} ${spend.unpriced_calls === 1 ? "call" : "calls"} had no price`
      : "",
    ...(spend.other_costs ?? []).map((c) => `${money(c)} was not in US dollars`),
  ].filter(Boolean);
  return parts.length > 0
    ? `At least this much: ${parts.join(", ")}. A token limit bounds every call.`
    : null;
}

const count = (text: string) => (text.trim() === "" ? 0 : Number(text));

/**
 * The limits one scope sets: how it stands against them, and a form to change
 * them. A narrower scope can only tighten what the workspace allows, and the
 * server says so when a change would loosen it.
 */
export function Limits({
  scope,
  policy,
  usage,
  canWrite,
  onChanged,
  draft,
}: {
  scope: PolicyScope;
  policy?: Policy;
  usage?: ScopeUsage;
  canWrite: boolean;
  onChanged: () => void;
  /** A spend limit filled in while none is set, saved only on Save. */
  draft?: typeof SPEND_DRAFT;
}) {
  // A draft fills in only a spend limit that is not set; a saved one is shown as it is.
  const fill = policy?.spend_limit ? undefined : draft;
  const [runs, setRuns] = useState(policy?.max_runs ? String(policy.max_runs) : "");
  const [atOnce, setAtOnce] = useState(policy?.max_concurrent ? String(policy.max_concurrent) : "");
  const [tokens, setTokens] = useState(policy?.max_tokens ? String(policy.max_tokens) : "");
  const [spend, setSpend] = useState<number | null>(
    fill?.spend_limit || policy?.spend_limit || null,
  );
  const [period, setPeriod] = useState<Policy["period"]>(policy?.period ?? fill?.period ?? "day");
  const initialAction = policy?.action ?? fill?.action ?? "block";
  const [action, setAction] = useState<Policy["action"]>(initialAction);
  const initialGrant =
    initialAction === "approve" ? policy?.max_grant || fill?.max_grant || null : null;
  const [maxGrant, setMaxGrant] = useState<number | null>(initialGrant);
  const [maxGrantTokens, setMaxGrantTokens] = useState(
    policy?.max_grant_tokens ? String(policy.max_grant_tokens) : "",
  );
  const [problem, setProblem] = useState<string | null>(null);
  const { flash, say } = useFlash();

  // Follow the saved policy when it changes underneath the form.
  // biome-ignore lint/correctness/useExhaustiveDependencies: the version is what says it changed
  useEffect(() => {
    setRuns(policy?.max_runs ? String(policy.max_runs) : "");
    setAtOnce(policy?.max_concurrent ? String(policy.max_concurrent) : "");
    setTokens(policy?.max_tokens ? String(policy.max_tokens) : "");
    setSpend(fill?.spend_limit || policy?.spend_limit || null);
    setPeriod(policy?.period ?? fill?.period ?? "day");
    setAction(initialAction);
    setMaxGrant(initialGrant);
    setMaxGrantTokens(policy?.max_grant_tokens ? String(policy.max_grant_tokens) : "");
  }, [policy?.version]);

  const fail = (fallback: string) => (e: unknown) =>
    setProblem(e instanceof ApiError ? e.message : fallback);
  const empty = count(runs) === 0 && count(atOnce) === 0 && count(tokens) === 0 && !spend;
  const invalidGrant =
    action === "approve" &&
    ((!spend && !count(tokens)) ||
      Boolean(spend) !== Boolean(maxGrant) ||
      Boolean(count(tokens)) !== Boolean(count(maxGrantTokens)));
  const dirty =
    count(runs) !== (policy?.max_runs ?? 0) ||
    count(atOnce) !== (policy?.max_concurrent ?? 0) ||
    count(tokens) !== (policy?.max_tokens ?? 0) ||
    (spend ?? 0) !== (policy?.spend_limit ?? 0) ||
    action !== (policy?.action ?? "block") ||
    (action === "approve" ? (maxGrant ?? 0) : 0) !== (policy?.max_grant ?? 0) ||
    (action === "approve" ? count(maxGrantTokens) : 0) !== (policy?.max_grant_tokens ?? 0) ||
    (policy !== undefined && period !== policy.period);

  const save = (e: FormEvent) => {
    e.preventDefault();
    if (invalidGrant) return;
    setProblem(null);
    api
      .savePolicy({
        scope,
        period,
        max_runs: count(runs),
        max_concurrent: count(atOnce),
        max_tokens: count(tokens),
        spend_limit: spend ?? 0,
        max_lease: policy?.max_lease,
        warn_at: policy?.warn_at,
        action,
        max_grant: action === "approve" ? (maxGrant ?? 0) : 0,
        max_grant_tokens: action === "approve" ? count(maxGrantTokens) : 0,
      })
      .then(() => {
        say("Saved");
        onChanged();
      })
      .catch(fail("The limits could not be saved."));
  };

  return (
    <div className="flex flex-col gap-4">
      <Problem message={problem} />
      {usage && <Meters usage={usage} />}
      {canWrite ? (
        <form onSubmit={save} className="flex flex-col gap-3">
          <div className="grid grid-cols-1 gap-3 @lg:grid-cols-2 @3xl:grid-cols-[1fr_1fr_1fr_1.6fr]">
            <Label text={`Runs a ${period}`}>
              <input
                className={field}
                type="number"
                min={0}
                step={1}
                placeholder="No limit"
                value={runs}
                onChange={(e) => setRuns(e.target.value)}
              />
            </Label>
            <Label text="Running at once">
              <input
                className={field}
                type="number"
                min={0}
                step={1}
                placeholder="No limit"
                value={atOnce}
                onChange={(e) => setAtOnce(e.target.value)}
              />
            </Label>
            <Label text={`Tokens a ${period}`}>
              <input
                className={field}
                type="number"
                min={0}
                step={1000}
                placeholder="No limit"
                value={tokens}
                onChange={(e) => setTokens(e.target.value)}
              />
            </Label>
            <div>
              <LimitField
                label="Spend"
                value={spend}
                period={period}
                onChange={(v, p) => {
                  setSpend(v);
                  setPeriod(p);
                }}
              />
            </div>
          </div>
          <div className="grid grid-cols-1 gap-3 @lg:grid-cols-3">
            <Label text={approval.whenReached}>
              <NativeSelect
                value={action}
                onChange={(e) => setAction(e.target.value as Policy["action"])}
              >
                <NativeSelectOption value="block">{approval.block}</NativeSelectOption>
                <NativeSelectOption value="approve">{approval.approve}</NativeSelectOption>
              </NativeSelect>
            </Label>
            {action === "approve" && (
              <>
                <Label text={approval.maxGrant}>
                  <input
                    className={field}
                    type="number"
                    min={0}
                    step="any"
                    placeholder={approval.maxGrantPlaceholder}
                    value={maxGrant ? String(maxGrant / 1_000_000) : ""}
                    onChange={(e) => {
                      const n = Number(e.target.value);
                      setMaxGrant(
                        e.target.value.trim() === "" || Number.isNaN(n) || n <= 0
                          ? null
                          : Math.round(n * 1_000_000),
                      );
                    }}
                  />
                </Label>
                <Label text={approval.maxGrantTokens}>
                  <input
                    className={field}
                    type="number"
                    min={0}
                    step={1000}
                    placeholder={approval.maxGrantTokensPlaceholder}
                    value={maxGrantTokens}
                    onChange={(e) => setMaxGrantTokens(e.target.value)}
                  />
                </Label>
              </>
            )}
          </div>
          {invalidGrant && <Problem message={approval.grantHint} />}
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span className="text-aui-xs text-aui-muted">
              {policy
                ? `Version ${policy.version}, ${ago(policy.updated_at)}${policy.updated_by ? ` by ${policy.updated_by_name || policy.updated_by}` : ""}`
                : "No limits set."}
            </span>
            <span className="flex gap-2">
              {policy && (
                <button
                  type="button"
                  className={button}
                  onClick={() => {
                    setProblem(null);
                    api
                      .deletePolicy(scope)
                      .then(onChanged)
                      .catch(fail("The limits could not be removed."));
                  }}
                >
                  Remove Limits
                </button>
              )}
              <span className="relative">
                <FlashNote flash={flash} align="right" />
                <button
                  type="submit"
                  className={primary}
                  disabled={!dirty || empty || invalidGrant}
                >
                  Save Limits
                </button>
              </span>
            </span>
          </div>
        </form>
      ) : (
        !policy && <Empty inline title="No limits set." />
      )}
    </div>
  );
}

/** Every scope with limits, as meters. For a page that reports rather than edits. */
export function Burn({ tick }: { tick?: number }) {
  const { usage, loaded } = useBilling(tick);
  if (!loaded || usage.length === 0) return null;
  return (
    <section className={`${card} flex flex-col gap-4`}>
      <h2 className="text-aui-base font-medium text-aui-fg">Usage against limits</h2>
      <ul className="flex flex-col gap-4">
        {usage.map((u) => (
          <li
            key={keyOf(u.scope)}
            data-state={u.state}
            className="flex flex-col gap-2 border-aui-border border-t pt-3 first:border-t-0 first:pt-0"
          >
            <div className="flex flex-wrap items-center justify-between gap-2">
              <PolicyBadge scope={kindWord[u.scope.kind]} name={u.scope.name} action={u.action} />
              <span className="text-aui-xs text-aui-muted">
                Resets{" "}
                {new Date(u.period_end).toLocaleString(undefined, {
                  month: "short",
                  day: "numeric",
                  hour: "2-digit",
                  minute: "2-digit",
                })}
              </span>
            </div>
            <Meters usage={u} />
          </li>
        ))}
      </ul>
    </section>
  );
}

/** The settings section: workspace limits, the narrower ones, and who changed what. */
export function BillingSettings({
  projects,
  agents,
  canWrite,
  draft,
}: {
  projects: string[];
  agents: string[];
  canWrite: boolean;
  /** Opened from Set up: the workspace's spend limit is filled in, saved only on Save. */
  draft?: "spend";
}) {
  const { policies, usage, changes, loaded, reload } = useBilling();
  const [adding, setAdding] = useState<PolicyScope | null>(null);
  const tenant: PolicyScope = { kind: "tenant" };
  const narrower = policies.filter((p) => p.scope.kind !== "tenant");
  const open: PolicyScope[] = [
    ...projects.map((name): PolicyScope => ({ kind: "project", name })),
    ...agents.map((name): PolicyScope => ({ kind: "agent", name })),
  ].filter((s) => !narrower.some((p) => same(p.scope, s)));
  const shown =
    adding && !narrower.some((p) => same(p.scope, adding))
      ? [...narrower.map((p) => p.scope), adding]
      : narrower.map((p) => p.scope);
  const changed = () => {
    setAdding(null);
    reload();
  };

  return (
    <div className="@container flex flex-col gap-4">
      <header className="pb-2">
        <h1 className={pageTitle}>Limits</h1>
        {/* Not a description of the page: why it has no forms. */}
        {!canWrite && <p className={pageLede}>Only an admin can change these.</p>}
      </header>
      {!loaded && <SkeletonRows count={4} height="4rem" />}
      {loaded && (
        <>
          <section className={`${card} flex flex-col gap-3`}>
            <h2 className="text-aui-sm font-medium text-aui-fg">Workspace</h2>
            <Limits
              scope={tenant}
              policy={policies.find((p) => p.scope.kind === "tenant")}
              usage={usage.find((u) => u.scope.kind === "tenant")}
              canWrite={canWrite}
              onChanged={changed}
              draft={draft === "spend" ? SPEND_DRAFT : undefined}
            />
          </section>

          <section className={`${card} flex flex-col gap-3`}>
            <div className="flex flex-wrap items-center justify-between gap-2">
              <h2 className="text-aui-sm font-medium text-aui-fg">Projects and agents</h2>
              {canWrite && open.length > 0 && (
                <Menu
                  label="Add limits for"
                  className="w-52"
                  value=""
                  options={[
                    { value: "", label: "Add limits for" },
                    ...open.map((s) => ({
                      value: keyOf(s),
                      label: scopeName(s),
                    })),
                  ]}
                  onChange={(k) => setAdding(open.find((s) => keyOf(s) === k) ?? null)}
                />
              )}
            </div>
            {shown.length === 0 ? (
              <Empty inline title="None. Everything shares the workspace limits." />
            ) : (
              <ul className="flex flex-col">
                {shown.map((s) => (
                  <li
                    key={keyOf(s)}
                    className="flex flex-col gap-3 border-aui-border border-t py-3 first:border-t-0 first:pt-0 last:pb-0"
                  >
                    <h3 className="text-aui-sm text-aui-fg">{scopeName(s)}</h3>
                    <Limits
                      scope={s}
                      policy={policies.find((p) => same(p.scope, s))}
                      usage={usage.find((u) => same(u.scope, s))}
                      canWrite={canWrite}
                      onChanged={changed}
                    />
                  </li>
                ))}
              </ul>
            )}
          </section>

          <section className={`${card} flex flex-col gap-2`}>
            <h2 className="text-aui-sm font-medium text-aui-fg">Changes</h2>
            {changes.length === 0 ? (
              <Empty inline title="No changes yet." />
            ) : (
              <ul>
                {changes.slice(0, 30).map((c) => (
                  <li
                    key={`${keyOf(c.scope)}:${c.at}:${c.after?.version ?? "x"}`}
                    className="humagen-enter border-aui-border border-t py-2 text-aui-sm first:border-t-0"
                  >
                    <span className="text-aui-fg">
                      {scopeName(c.scope)}: {c.after ? brief(c.after) : "limits removed"}
                    </span>
                    <span className="block text-aui-xs text-aui-muted">
                      {c.before && c.after ? `Was ${brief(c.before)}. ` : ""}
                      {c.by_name || c.by}, {ago(c.at)}
                    </span>
                  </li>
                ))}
              </ul>
            )}
          </section>
        </>
      )}
    </div>
  );
}
