import { defaultCopy } from "@humagen/components";
import { CheckIcon, ChevronDownIcon } from "@humagen/renderweb";
import { NativeSelect, NativeSelectOption } from "@humagen/renderweb/ui/native-select";
import { type FormEvent, type MouseEvent, type ReactNode, useEffect, useId, useState } from "react";
import { Step } from "./AgentIntegrations.tsx";
import {
  type AgentReadiness,
  ApiError,
  api,
  type Client,
  type Me,
  type ModelProviderKind,
  type ModelProviderSetup,
  type Policy,
  type Preferences,
  type StorePackage,
} from "./api.ts";
import { agentShown, titled } from "./branding.ts";
import { Pill } from "./cards.tsx";
import { type ConnectionPreset, connectionApi } from "./connectionApi.ts";
import { forgetConfiguredProviders, ProviderMark } from "./ModelChain.tsx";
import { knowReadiness } from "./readiness.ts";
import { href, type Route, SETUP_STEPS, type SetupStep } from "./route.ts";
import { SetupIntegrations } from "./SetupIntegrations.tsx";
import { noteSetupLeft, noteSetupOpen } from "./settingsLinks.tsx";
import {
  button,
  dollars,
  Empty,
  field,
  Label,
  Problem,
  pageTitle,
  primary,
  SkeletonRows,
} from "./ui.tsx";
import { SPEND_DRAFT } from "./usage.ts";

const words = defaultCopy.workspaceSetup;

/** Quiet text, no underline, a full hit area on touch: Skip and a step's way elsewhere. */
const quietAction =
  "inline-flex min-h-9 pointer-coarse:min-h-11 items-center rounded-aui px-2 text-aui-sm text-aui-muted transition-colors hover:text-aui-fg focus-visible:outline-2 focus-visible:outline-aui-accent motion-reduce:transition-none";

/** Rows on hairlines in one box, as a step's choices are listed. */
const choiceList =
  "flex flex-col divide-y divide-aui-border rounded-aui-lg border border-aui-border";
/** One box around a step's one line and its action. */
const box = "flex flex-col gap-3 rounded-aui-lg border border-aui-border px-4 py-3";
/** The numbered parts of a choice's form, under the choice. */
const stepList = "flex flex-col divide-y divide-aui-border border-aui-border border-t";

/** A plain click goes in place; a modified one is left to the browser. */
const plain = (event: MouseEvent<HTMLAnchorElement>) =>
  event.button === 0 && !event.metaKey && !event.ctrlKey && !event.shiftKey && !event.altKey;

/** A link to another page, followed in place on a plain click. */
function PageLink({
  to,
  onNavigate,
  className,
  children,
}: {
  to: Route;
  onNavigate?: (route: Route) => void;
  className: string;
  children: ReactNode;
}) {
  return (
    <a
      href={href(to)}
      className={className}
      onClick={(event) => {
        if (!onNavigate || !plain(event)) return;
        event.preventDefault();
        onNavigate(to);
      }}
    >
      {children}
    </a>
  );
}

/**
 * One step of Set up: worked out from the workspace as it is, done or not,
 * with no record of its own, and its form.
 */
interface SetupItem {
  key: SetupStep;
  title: string;
  hint: string;
  done: boolean;
  body: ReactNode;
}

/** A read for one step: undefined while it is read, null when it cannot be or may not be, which leaves the step out. */
function useRead<T>(
  read: () => Promise<T>,
  allowed: boolean,
  again = 0,
): [T | null | undefined, (v: T) => void] {
  const [value, setValue] = useState<T | null | undefined>(allowed ? undefined : null);
  // biome-ignore lint/correctness/useExhaustiveDependencies: read as the section opens, and when a step changed what it reads
  useEffect(() => {
    if (!allowed) return;
    let live = true;
    read().then(
      (v) => live && setValue(v),
      // A read that fails after one that worked keeps what was read.
      () => live && setValue((was) => (was === undefined ? null : was)),
    );
    return () => {
      live = false;
    };
  }, [again]);
  return [value, setValue];
}

const PRIORITIES = ["urgent", "normal", "low", "approval", "clarification"] as const;

/** The providers a first workspace starts on, each with where its keys are made. */
const PROVIDERS: { kind: ModelProviderKind; name: string; keys: string }[] = [
  { kind: "anthropic", name: "Anthropic", keys: "https://console.anthropic.com/settings/keys" },
  { kind: "openai", name: "OpenAI", keys: "https://platform.openai.com/api-keys" },
  { kind: "google", name: "Google", keys: "https://aistudio.google.com/apikey" },
];

/** How a provider is named: Anthropic, OpenAI and Google by their own names. */
const providerTitle = (name: string) =>
  PROVIDERS.find((p) => p.kind === name)?.name ?? titled(name);

/**
 * Settings > Workspace > Set up (RFC 0019): the first-run flow. One step per
 * screen, each worked out from the workspace as it is, in a numbered list
 * that shows where the person is. A step shows only where it applies: to
 * what the person may change, Your name only to someone with no name of
 * their own (`ask_name`), and People only while someone waits. Next goes
 * on, done or not; Skip, and Finish on the last step, lead to the app, and
 * Set up stops opening by itself (settingsLinks.tsx). Settings opens it
 * again.
 */
export function WorkspaceSetup({
  me,
  step,
  onNavigate,
  onAgentsChanged,
  onPrefs,
}: {
  me: Me;
  /** The step on screen, from the address. Without it, the first step not done. */
  step?: SetupStep;
  onNavigate?: (route: Route) => void;
  onAgentsChanged?: () => void;
  /** Your name saved the person's preferences: the rest of the console shows the name. */
  onPrefs?: (next: Preferences) => void;
}) {
  const can = (p: string) => me.permissions.includes(p);
  // Bumped when a step changed the workspace: what it shows is read again.
  const [again, setAgain] = useState(0);
  const changed = () => setAgain((n) => n + 1);
  const [ready] = useRead<AgentReadiness | null>(
    () =>
      api.me().then((fresh) => {
        knowReadiness(fresh);
        return fresh.ready ?? null;
      }),
    true,
    again,
  );
  const [providers] = useRead<ModelProviderSetup>(
    api.modelProviderSetup,
    can("clients:write"),
    again,
  );
  const [packages, setPackages] = useRead<StorePackage[]>(api.storePackages, can("agents:write"));
  const [policies, setPolicies] = useRead<Policy[]>(
    api.policies,
    can("billing:read") && can("billing:write"),
  );
  const [prefs, setPrefs] = useRead<Preferences>(api.preferences, me.principal.kind === "user");
  // Asked once, as the preferences are first read: a name saved here leaves
  // the step listed, done, until Set up opens again.
  const [asksName, setAsksName] = useState<boolean>();
  useEffect(() => {
    if (prefs !== undefined)
      setAsksName((was) => was ?? (!!me.ask_name && !!prefs && !prefs.display_name));
  }, [prefs, me.ask_name]);
  const [clients] = useRead(
    () => api.clients().then((r) => r.clients),
    can("clients:read") && can("clients:write"),
    again,
  );
  const [presets] = useRead<ConnectionPreset[]>(connectionApi.presets, can("clients:write"));
  const [waiting] = useRead(
    () => api.peopleWaiting().then((r) => r.total ?? r.waiting?.length ?? 0),
    can("people:read"),
  );

  const items: (SetupItem | null | undefined)[] = [
    asksName === undefined
      ? undefined
      : asksName && prefs
        ? {
            key: "name" as const,
            title: words.name.title,
            hint: words.name.hint,
            done: prefs.display_name !== "",
            body: (
              <YourName
                prefs={prefs}
                suggested={me.suggested_name}
                onSaved={(saved) => {
                  setPrefs(saved);
                  onPrefs?.(saved);
                }}
              />
            ),
          }
        : null,
    providers === undefined || ready === undefined
      ? undefined
      : providers &&
        (() => {
          const named = providers.providers.find((p) => p.declared)?.name;
          const unreadable = ready?.cause === "key_unreadable";
          const done = ready ? ready.ok || ready.cause === "sandbox_down" : named !== undefined;
          return {
            key: "provider" as const,
            title: words.provider.title,
            hint: words.provider.hint,
            done,
            body:
              done && named ? (
                <div className={box}>
                  <div className="flex min-h-8 items-center gap-3">
                    <ProviderMark provider={named} size={20} />
                    <span className="min-w-0 flex-1 text-aui-sm text-aui-fg">
                      {words.provider.answers(providerTitle(named))}
                    </span>
                    <PageLink
                      to={{ page: "settings", section: "providers" }}
                      onNavigate={onNavigate}
                      className={quietAction}
                    >
                      {words.change}
                    </PageLink>
                  </div>
                </div>
              ) : (
                <ProviderPick
                  found={providers.key_refs ?? []}
                  problem={unreadable ? words.provider.unreadable : null}
                  onSaved={changed}
                />
              ),
          };
        })(),
    packages &&
      (() => {
        const core = packages.find((p) => p.name === "humagen/core");
        if (!core) return null;
        return {
          key: "agents" as const,
          title: words.core.title,
          hint: words.core.hint,
          done: core.installed,
          body: (
            <InstallCore
              core={core}
              onInstalled={(pkg) => {
                setPackages(packages.map((p) => (p.name === pkg.name ? pkg : p)));
                onAgentsChanged?.();
              }}
            />
          ),
        };
      })(),
    policies &&
      (() => {
        const tenant = policies.find((p) => p.scope.kind === "tenant");
        return {
          key: "spend" as const,
          title: words.spend.title,
          hint: tenant?.action === "block" ? words.spend.blockHint : words.spend.hint,
          done: (tenant?.spend_limit ?? 0) > 0,
          body: (
            <SpendLimit
              tenant={tenant}
              onSaved={(saved) =>
                setPolicies([...policies.filter((p) => p.scope.kind !== "tenant"), saved])
              }
            />
          ),
        };
      })(),
    prefs &&
      (() => {
        const p = defaultCopy.personalPreferences;
        const kinds = { ...p.priorities, ...p.events } as Record<string, string>;
        const on = PRIORITIES.flatMap((kind) => {
          const mode = prefs.personal?.notifications[kind] ?? "off";
          return mode === "off" ? [] : [`${kinds[kind]}: ${p[mode]}`];
        });
        return {
          key: "notifications" as const,
          title: words.notifications.title,
          hint: words.notifications.hint,
          done: on.length > 0,
          body: (
            <div className={box}>
              <div className="flex min-h-8 flex-wrap items-center justify-between gap-x-4 gap-y-2">
                <span className="min-w-0 text-aui-sm text-aui-fg">
                  {on.length ? words.notifications.on(on) : words.notifications.off}
                </span>
                <PageLink
                  to={{ page: "settings", section: "notifications" }}
                  onNavigate={onNavigate}
                  className={button}
                >
                  {words.notifications.action}
                </PageLink>
              </div>
            </div>
          ),
        };
      })(),
    clients === undefined || presets === undefined
      ? undefined
      : clients && {
          key: "integrations" as const,
          title: words.integrations.title,
          hint: words.integrations.hint,
          done: clients.length > 0,
          body: (
            <SetupIntegrations
              clients={clients as Client[]}
              presets={presets}
              onConnected={changed}
            />
          ),
        },
    waiting === undefined
      ? undefined
      : waiting
        ? {
            key: "people" as const,
            title: words.people.title,
            hint: words.people.hint,
            done: false,
            body: (
              <div className={box}>
                <div className="flex min-h-8 flex-wrap items-center justify-between gap-x-4 gap-y-2">
                  <span className="text-aui-sm text-aui-fg">{words.people.waiting(waiting)}</span>
                  <PageLink
                    to={{ page: "directory", tab: "people", view: "waiting" }}
                    onNavigate={onNavigate}
                    className={button}
                  >
                    {words.people.action}
                  </PageLink>
                </div>
              </div>
            ),
          }
        : null,
  ];
  const reading = items.some((item) => item === undefined);
  const steps = items
    .filter((item): item is SetupItem => !!item)
    .sort((a, b) => SETUP_STEPS.indexOf(a.key) - SETUP_STEPS.indexOf(b.key));
  const open = steps.filter((s) => !s.done);

  // The step on screen stays put while the person works in it: it is chosen
  // once, from the address or the first step not done, and changes only when
  // they move.
  const [chosen, setChosen] = useState<SetupStep | undefined>(step);
  useEffect(() => {
    if (step) setChosen(step);
  }, [step]);
  const current =
    steps.find((s) => s.key === chosen) ?? (reading ? undefined : (open[0] ?? steps[0]));
  useEffect(() => {
    if (!reading && current && current.key !== chosen) {
      // Initial reads can finish just as Next is pressed. Keep a newer navigation.
      setChosen((latest) => (latest === chosen ? current.key : latest));
    }
  }, [reading, current, chosen]);

  // Settings opens here again only while a step is open.
  useEffect(() => {
    if (!reading) noteSetupOpen(open.length > 0);
  }, [reading, open.length]);

  const at = current ? steps.indexOf(current) : -1;
  const go = (key: SetupStep) => {
    setChosen(key);
    onNavigate?.({ page: "settings", section: "setup", step: key });
  };
  const leave = () => {
    noteSetupLeft();
    onNavigate?.({ page: "new" });
  };
  const headingId = useId();

  return (
    <>
      <header className="flex flex-wrap items-baseline justify-between gap-3 pb-2">
        <h1 className={pageTitle}>{words.title}</h1>
        {current && (
          <span data-progress className="text-aui-xs text-aui-muted tabular-nums">
            {words.progress(at + 1, steps.length)}
          </span>
        )}
      </header>
      {reading ? (
        <SkeletonRows count={4} />
      ) : !current ? (
        <div className="py-6">
          <Empty
            inline
            title={words.nothing}
            action={
              <button type="button" className={primary} onClick={leave}>
                {words.finish}
              </button>
            }
          />
        </div>
      ) : (
        <div className="flex flex-col gap-6">
          <nav aria-label={words.steps}>
            <ol className="flex flex-wrap items-center gap-x-1 gap-y-2">
              {steps.map((s, i) => {
                const here = s === current;
                return (
                  <li key={s.key} data-step={s.key} data-done={String(s.done)}>
                    <a
                      href={href({ page: "settings", section: "setup", step: s.key })}
                      aria-current={here ? "step" : undefined}
                      onClick={(event) => {
                        if (!plain(event)) return;
                        event.preventDefault();
                        go(s.key);
                      }}
                      className={`flex min-h-9 pointer-coarse:min-h-11 items-center gap-2 rounded-aui py-1 pr-2.5 pl-1 text-aui-sm transition-colors hover:bg-aui-hover focus-visible:outline-2 focus-visible:outline-aui-accent motion-reduce:transition-none ${here ? "text-aui-fg" : "text-aui-muted hover:text-aui-fg"}`}
                    >
                      <span
                        aria-hidden
                        className={`flex size-6 shrink-0 items-center justify-center rounded-full border text-aui-xs tabular-nums ${
                          here
                            ? "border-aui-fg bg-aui-fg text-aui-bg"
                            : s.done
                              ? "border-aui-accent text-aui-accent"
                              : "border-aui-border"
                        }`}
                      >
                        {s.done && !here ? <CheckIcon size={14} /> : i + 1}
                      </span>
                      <span className={here ? "" : "max-md:sr-only"}>{s.title}</span>
                      <span className="sr-only">{s.done ? words.done : words.notDone}</span>
                    </a>
                  </li>
                );
              })}
            </ol>
          </nav>
          <section
            aria-labelledby={headingId}
            data-setup={current.key}
            data-done={String(current.done)}
            className="flex min-w-0 flex-col gap-4"
          >
            <div className="flex flex-col gap-1">
              <h2 id={headingId} className="font-medium text-aui-base text-aui-fg">
                {current.title}
              </h2>
              <p className="text-aui-sm text-aui-muted">{current.hint}</p>
            </div>
            {current.body}
          </section>
          <div className="flex items-center justify-between gap-3 border-aui-border border-t pt-4">
            <button type="button" className={`${quietAction} -ml-2`} onClick={leave}>
              {words.skip}
            </button>
            {at < steps.length - 1 ? (
              <button
                type="button"
                // One primary at a time: the step's own action until it is done, then Next.
                className={current.done ? primary : button}
                onClick={() => {
                  const next = steps[at + 1];
                  if (next) go(next.key);
                }}
              >
                {words.next}
              </button>
            ) : (
              <button type="button" className={current.done ? primary : button} onClick={leave}>
                {words.finish}
              </button>
            )}
          </div>
        </div>
      )}
    </>
  );
}

/**
 * Choose a provider, then its form opens under it: where to get a key, and
 * the key. A key the server's configuration already names for it is offered
 * first, and then no key is needed.
 */
function ProviderPick({
  found,
  problem: told,
  onSaved,
}: {
  /** The model key variables the server lets the workspace name, such as `env:ANTHROPIC_API_KEY`. */
  found: string[];
  problem: string | null;
  onSaved: () => void;
}) {
  const [kind, setKind] = useState<ModelProviderKind | null>(null);
  return (
    <div className="flex flex-col gap-3">
      <Problem message={told} />
      <ul aria-label={words.provider.choose} className={choiceList}>
        {PROVIDERS.map((p) => {
          const open = kind === p.kind;
          return (
            <li key={p.kind} data-provider={p.kind} className="flex flex-col">
              <button
                type="button"
                aria-expanded={open}
                className="flex min-h-12 w-full items-center gap-3 rounded-aui-lg px-4 py-2.5 text-left transition-colors hover:bg-aui-hover focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-aui-accent motion-reduce:transition-none"
                onClick={() => setKind(open ? null : p.kind)}
              >
                <ProviderMark provider={p.kind} size={20} />
                <span className="min-w-0 flex-1 text-aui-sm text-aui-fg">{p.name}</span>
                <ChevronDownIcon
                  size={16}
                  aria-hidden
                  className={`shrink-0 text-aui-muted ${open ? "rotate-180" : ""}`}
                />
              </button>
              {open && (
                <ProviderForm
                  provider={p}
                  found={found.filter((ref) => ref.toLowerCase().includes(p.kind))}
                  onSaved={onSaved}
                />
              )}
            </li>
          );
        })}
      </ul>
    </div>
  );
}

function ProviderForm({
  provider,
  found,
  onSaved,
}: {
  provider: (typeof PROVIDERS)[number];
  found: string[];
  onSaved: () => void;
}) {
  // A variable the server names for this provider, or "" to paste a key.
  const [way, setWay] = useState(found[0] ?? "");
  const [key, setKey] = useState("");
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<string | null>(null);
  const paste = way === "";
  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (busy || (paste && !key.trim())) return;
    setBusy(true);
    setProblem(null);
    api
      .setModelProvider(
        provider.kind,
        paste ? { kind: provider.kind, key: key.trim() } : { kind: provider.kind, key_ref: way },
      )
      .then(() => {
        forgetConfiguredProviders();
        onSaved();
      })
      .catch((e) => {
        setBusy(false);
        setProblem(e instanceof ApiError ? e.message : words.provider.failed);
      });
  };
  return (
    <form aria-label={provider.name} className="flex flex-col gap-3 pb-3" onSubmit={submit}>
      <ol className={stepList}>
        {paste && (
          <Step n={1} title={words.provider.getKey} hint={words.provider.getKeyHint(provider.name)}>
            <a className={button} href={provider.keys} target="_blank" rel="noreferrer">
              {words.provider.openKeys(provider.name)}
            </a>
          </Step>
        )}
        <Step n={paste ? 2 : 1} title={words.provider.paste} hint={words.provider.pasteHint}>
          <div className="grid w-full min-w-0 gap-3 sm:grid-cols-2">
            {found.length > 0 && (
              <Label text={words.provider.key}>
                <NativeSelect value={way} onChange={(e) => setWay(e.target.value)}>
                  {found.map((ref) => (
                    <NativeSelectOption key={ref} value={ref}>
                      {words.provider.fromServer(ref.replace(/^env:/, ""))}
                    </NativeSelectOption>
                  ))}
                  <NativeSelectOption value="">{words.provider.pasteKey}</NativeSelectOption>
                </NativeSelect>
              </Label>
            )}
            {paste && (
              <Label text={found.length ? words.provider.pasteKey : words.provider.key}>
                <input
                  className={field}
                  type="password"
                  autoComplete="off"
                  value={key}
                  onChange={(e) => setKey(e.target.value)}
                />
              </Label>
            )}
          </div>
          <button type="submit" className={primary} disabled={busy || (paste && !key.trim())}>
            {busy ? words.provider.saving : words.provider.save(provider.name)}
          </button>
        </Step>
      </ol>
      <div className="px-4">
        <Problem message={problem} />
      </div>
    </form>
  );
}

/** Core's agents, each with the tools it is granted, and Install Core while it is not installed. */
function InstallCore({
  core,
  onInstalled,
}: {
  core: StorePackage;
  onInstalled: (pkg: StorePackage) => void;
}) {
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<string | null>(null);
  return (
    <div className="flex min-w-0 flex-col gap-3">
      <ul className={choiceList}>
        {core.agents.map((agent) => (
          <li key={agent.name} className="flex min-w-0 flex-col gap-0.5 px-4 py-3">
            <span className="text-aui-sm text-aui-fg">{agentShown(agent.name)}</span>
            <span className="break-words text-aui-xs text-aui-muted">
              {words.core.tools(agent.tools)}
            </span>
          </li>
        ))}
      </ul>
      <Problem message={problem} />
      <div className="flex items-center justify-end gap-3">
        {core.installed ? (
          <Pill tone="ok">{words.core.installed}</Pill>
        ) : (
          <button
            type="button"
            className={primary}
            disabled={busy}
            onClick={() => {
              setBusy(true);
              setProblem(null);
              api.installStorePackage(core.name).then(
                (out) => {
                  setBusy(false);
                  onInstalled(out.package);
                },
                (error) => {
                  setBusy(false);
                  setProblem(error instanceof ApiError ? error.message : words.core.failed);
                },
              );
            }}
          >
            {busy ? words.core.installing : words.core.install}
          </button>
        )}
      </div>
    </div>
  );
}

/**
 * The person's display name, the one Profile sets: filled in with the name
 * the server offers under development sign-in, else empty. Leaving it keeps
 * the name from sign-in.
 */
function YourName({
  prefs,
  suggested,
  onSaved,
}: {
  prefs: Preferences;
  suggested?: string;
  onSaved: (saved: Preferences) => void;
}) {
  const [name, setName] = useState(prefs.display_name || suggested || "");
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<string | null>(null);
  const typed = name.trim();
  return (
    <form
      className={box}
      onSubmit={(event) => {
        event.preventDefault();
        if (!typed || busy) return;
        setBusy(true);
        setProblem(null);
        api
          .savePreferences({ display_name: typed, theme: prefs.theme, accent: prefs.accent })
          .then(onSaved)
          .catch((e) => setProblem(e instanceof ApiError ? e.message : words.name.failed))
          .finally(() => setBusy(false));
      }}
    >
      <div className="flex flex-wrap items-end justify-between gap-3">
        <div className="min-w-0 flex-1 sm:max-w-sm">
          <Label text={words.name.label}>
            <input
              className={field}
              value={name}
              maxLength={80}
              autoComplete="name"
              onChange={(e) => setName(e.target.value)}
            />
          </Label>
        </div>
        <button
          type="submit"
          className={primary}
          disabled={!typed || busy || typed === prefs.display_name}
        >
          {busy ? words.name.saving : words.name.save}
        </button>
      </div>
      <Problem message={problem} />
    </form>
  );
}

/** The workspace's spend limit a period, filled in with $50 while none is set. */
function SpendLimit({ tenant, onSaved }: { tenant?: Policy; onSaved: (saved: Policy) => void }) {
  const period = tenant?.period ?? SPEND_DRAFT.period;
  const action = tenant?.action ?? SPEND_DRAFT.action;
  const set = tenant?.spend_limit ?? 0;
  const [amount, setAmount] = useState(String((set || SPEND_DRAFT.spend_limit) / 1_000_000));
  const [cap, setCap] = useState(String((tenant?.max_grant || SPEND_DRAFT.max_grant) / 1_000_000));
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<string | null>(null);
  const micro = Math.round(Number(amount) * 1_000_000);
  const grant = Math.round(Number(cap) * 1_000_000);
  const valid =
    Number.isSafeInteger(micro) &&
    micro > 0 &&
    (action === "block" || (Number.isSafeInteger(grant) && grant > 0));
  const unchanged = micro === set && (action === "block" || grant === tenant?.max_grant);
  return (
    <form
      className={box}
      onSubmit={(event) => {
        event.preventDefault();
        if (!valid || busy || unchanged) return;
        setBusy(true);
        setProblem(null);
        const {
          version: _v,
          updated_at: _a,
          updated_by: _b,
          updated_by_name: _n,
          ...kept
        } = tenant ?? ({} as Partial<Policy>);
        api
          .savePolicy({
            ...kept,
            scope: { kind: "tenant" },
            period,
            action,
            ...(action === "approve" ? { max_grant: grant } : {}),
            spend_limit: micro,
          })
          .then(onSaved)
          .catch((e) => setProblem(e instanceof ApiError ? e.message : words.spend.failed))
          .finally(() => setBusy(false));
      }}
    >
      <div className="flex flex-wrap items-end justify-between gap-3">
        <div className="w-40">
          <Label text={words.spend.amount(period)}>
            <input
              className={`${field} tabular-nums`}
              inputMode="decimal"
              value={amount}
              onChange={(e) => setAmount(e.target.value)}
            />
          </Label>
        </div>
        {action === "approve" && (
          <div>
            <Label text={defaultCopy.limitApproval.maxGrant}>
              <input
                className={`${field} tabular-nums`}
                type="number"
                min="0.000001"
                step="any"
                inputMode="decimal"
                required
                value={cap}
                onChange={(e) => setCap(e.target.value)}
              />
            </Label>
          </div>
        )}
        <span className="flex items-center gap-3">
          {set > 0 && (
            <span className="text-aui-xs text-aui-muted">
              {words.spend.set(dollars(set), period)}
            </span>
          )}
          <button type="submit" className={primary} disabled={!valid || busy || unchanged}>
            {busy ? words.spend.saving : words.spend.save}
          </button>
        </span>
      </div>
      <Problem message={problem} />
    </form>
  );
}
