import { defaultCopy } from "@humagen/components";
import { CheckIcon, SearchIcon } from "@humagen/renderweb";
import { toast } from "@humagen/renderweb/ui/sonner";
import { Drawer } from "@humagen/web";
import { type FormEvent, type MouseEvent, useCallback, useEffect, useRef, useState } from "react";
import type { LibrarySkill } from "../../../packages/client/src/generated/types.ts";
import {
  ApiError,
  api,
  type Client,
  type PersonContext,
  type PersonToolServer,
  type ToolCredential,
  type ToolCredentials,
} from "./api.ts";
import { ClientConnect } from "./ClientConnect.tsx";
import { ConnectedAccounts, LinkedPeople } from "./ConnectedAccounts.tsx";
import { ConnectionDetail } from "./ConnectionDetail.tsx";
import { ConnectionHealth } from "./ConnectionHealth.tsx";
import { ConnectionLogo } from "./ConnectionLogo.tsx";
import { ConnectionSection } from "./ConnectionSection.tsx";
import { Pill, type Tone } from "./cards.tsx";
import { type ConnectionPreset, connectionApi } from "./connectionApi.ts";
import {
  cannotConnect,
  destination,
  offers,
  standing,
  startsAllowed,
  type Way,
  ways,
  whereReferences,
} from "./connections.ts";
import { consentReturn } from "./consentReturn.ts";
import { rowFill } from "./DataTable.tsx";
import { GitHubRules } from "./GitHubRules.tsx";
import { InstalledClientSetup } from "./InstalledClientSetup.tsx";
import { href, type Route } from "./route.ts";
import { SplitButton } from "./SplitButton.tsx";
import { AddToolServer, ToolList, YourToolServers } from "./ToolServers.tsx";
import { credentialWords, hostOf, withoutToolServer } from "./toolServers.ts";
import {
  button,
  card,
  Empty,
  field,
  Label,
  MoreMenu,
  Page,
  Problem,
  primary,
  Segmented,
  Tabs,
} from "./ui.tsx";

/** A plain click goes there in place; a modified one is the browser's. */
const follow = (go: () => void) => (e: MouseEvent<HTMLAnchorElement>) => {
  if (e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
  e.preventDefault();
  go();
};

/**
 * MCPs that take your own key: those the workspace offers, reached with
 * your own credential, and whether you have given one. Everything here is
 * yours alone; nobody else's credential is shown or used for you.
 */
export function YourConnections({
  open,
  section,
  onOpen,
  canConnect = true,
  embedded = false,
}: {
  embedded?: boolean;
  open?: string;
  section?: "connections" | "tools";
  onOpen: (provider?: string) => void;
  /** May give or remove a credential, which the server holds to CONNECT_PERMISSION. */
  canConnect?: boolean;
}) {
  const [state, setState] = useState<ToolCredentials | null>(null);
  const [problem, setProblem] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  const fail = (fallback: string) => (e: unknown) =>
    setProblem(e instanceof ApiError ? e.message : fallback);
  const reload = useCallback(() => {
    api.toolCredentials().then(setState).catch(fail("MCPs could not be loaded."));
  }, []);
  useEffect(reload, [reload]);

  const save = (provider: string, way: Way, text: string) => {
    setProblem(null);
    setBusy(true);
    api
      .connectTool(provider, way === "value" ? { value: text } : { ref: text.trim() })
      .then(() => {
        onOpen(undefined);
        reload();
      })
      .catch(fail("The credential could not be saved."))
      .finally(() => setBusy(false));
  };
  const remove = (provider: string) => {
    setProblem(null);
    api.disconnectTool(provider).then(reload).catch(fail("The credential could not be removed."));
  };

  return (
    <ConnectionSection embedded={embedded} title="MCPs" narrow>
      <Problem message={problem} />
      {section !== "tools" && !canConnect && state && state.providers.length > 0 && (
        <p className="text-aui-sm text-aui-muted">{cannotConnect}</p>
      )}
      {section !== "tools" &&
        state?.providers.map((c) => (
          <ConnectionCard
            key={c.provider}
            connection={c}
            ways={ways(state)}
            references={state.references}
            canConnect={canConnect}
            open={canConnect && open === c.provider}
            busy={busy}
            onOpen={() => onOpen(c.provider)}
            onCancel={() => onOpen(undefined)}
            onSave={(way, text) => save(c.provider, way, text)}
            onRemove={() => remove(c.provider)}
          />
        ))}
      {section !== "connections" && state && (
        <YourToolServers
          references={state.references}
          allowedHosts={state.allowed_hosts}
          canConnect={canConnect}
        />
      )}
    </ConnectionSection>
  );
}

/** One tool that acts as you, and what you gave for it. */
export function ConnectionCard({
  connection: c,
  ways,
  references,
  canConnect = true,
  open,
  busy = false,
  onOpen,
  onCancel,
  onSave,
  onRemove,
}: {
  connection: ToolCredential;
  ways: Way[];
  references: string[];
  /** May give or remove a credential. One who may not is shown where they stand, and nothing to press. */
  canConnect?: boolean;
  open: boolean;
  busy?: boolean;
  onOpen: () => void;
  onCancel: () => void;
  onSave: (way: Way, text: string) => void;
  onRemove: () => void;
}) {
  return (
    <section className={`${card} flex flex-col gap-2`} aria-label={c.provider}>
      <div className="flex flex-wrap items-baseline justify-between gap-2">
        <h2 className="text-aui-sm font-medium text-aui-fg">
          {c.provider} <span className="font-normal text-aui-muted">{offers(c)}</span>
        </h2>
        <span className={`text-aui-xs ${c.connected ? "text-aui-fg" : "text-aui-muted"}`}>
          {c.connected ? "Connected" : "Not connected"}
        </span>
      </div>
      <p className="text-aui-sm text-aui-muted">{standing(c)}</p>
      <p className="text-aui-xs text-aui-muted">{destination(c)}</p>
      {c.connected && (
        <dl className="text-aui-xs text-aui-muted">
          <div>
            <dt>{defaultCopy.personalPreferences.lastAgentUse}</dt>
            <dd>
              {c.last_used_at
                ? new Date(c.last_used_at).toLocaleString()
                : defaultCopy.personalPreferences.neverUsed}
            </dd>
          </div>
          <div className="mt-2">
            <dt>{defaultCopy.personalPreferences.grantedScopes}</dt>
            <dd>{defaultCopy.personalPreferences.scopesUnknown}</dd>
          </div>
        </dl>
      )}
      {!canConnect ? null : open ? (
        <ConnectForm
          ways={ways}
          references={references}
          replacing={c.connected}
          busy={busy}
          onSave={onSave}
          onCancel={onCancel}
        />
      ) : (
        <div className="flex flex-wrap items-center gap-2">
          {ways.length > 0 && (
            <button type="button" className={c.connected ? button : primary} onClick={onOpen}>
              {c.connected ? "Replace" : "Connect"}
            </button>
          )}
          {c.connected && (
            <button type="button" className={button} onClick={onRemove}>
              Remove
            </button>
          )}
          {ways.length === 0 && !c.connected && (
            <p className="text-aui-xs text-aui-muted">
              This workspace lets nobody connect a credential yet: the operator has listed nowhere
              references may live, and stored values are off.
            </p>
          )}
        </div>
      )}
    </section>
  );
}

/**
 * Give a credential: a reference to where it is kept, or, where the workspace
 * keeps them, the value. A value is typed once and never shown again.
 */
export function ConnectForm({
  ways,
  references,
  replacing,
  busy = false,
  onSave,
  onCancel,
}: {
  ways: Way[];
  references: string[];
  replacing: boolean;
  busy?: boolean;
  onSave: (way: Way, text: string) => void;
  onCancel: () => void;
}) {
  const [way, setWay] = useState<Way>(ways[0] ?? "reference");
  const [text, setText] = useState("");
  const outside = way === "reference" && text.trim() !== "" && !startsAllowed(text, references);
  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (text.trim() === "" || outside) return;
    onSave(way, text);
  };
  return (
    <form className="flex flex-col gap-3" onSubmit={submit}>
      {ways.length > 1 && (
        <Segmented<Way>
          label="How to give it"
          value={way}
          options={[
            { id: "reference", label: "Reference" },
            { id: "value", label: "Value" },
          ]}
          onChange={(next) => {
            setWay(next);
            setText("");
          }}
        />
      )}
      {way === "reference" ? (
        <Label
          text="Reference"
          hint={
            outside
              ? "That is not somewhere this workspace lets references live."
              : whereReferences(references)
          }
        >
          <input
            className={field}
            value={text}
            onChange={(e) => setText(e.target.value)}
            placeholder={references[0] ? `${references[0]}…` : "op://VAULT/ITEM/FIELD"}
            autoComplete="off"
            spellCheck={false}
          />
        </Label>
      ) : (
        <Label
          text="Value"
          hint="Stored with Humagen, in the store client secrets are kept in. It is never shown again."
        >
          <input
            className={field}
            type="password"
            value={text}
            onChange={(e) => setText(e.target.value)}
            autoComplete="off"
            spellCheck={false}
          />
        </Label>
      )}
      <div className="flex flex-wrap items-center gap-2">
        <button type="submit" className={primary} disabled={busy || text.trim() === "" || outside}>
          {replacing ? "Replace" : "Connect"}
        </button>
        <button type="button" className={button} onClick={onCancel}>
          Cancel
        </button>
      </div>
    </form>
  );
}

/** The groups a connection belongs to. */
type Group = "apps" | "mcps" | "skills";
const words = defaultCopy.plugins;

/** The shelves of the catalog, in the order the page shows them. */
type Family = "google" | "work" | "yours";
const GOOGLE = new Set([
  "gmail",
  "google-calendar",
  "google-drive",
  "google-docs",
  "google-sheets",
  "google-slides",
]);
/** Verbs that add something, which a row shows as a plus rather than a word. */
const ADDS = new Set(["Connect", "Enable", "Install"]);

/** One item on the page: a logo, one status, one action, and the rest in a menu and the sheet. */
type Item = {
  id: string;
  group: Group;
  name: string;
  logo: string;
  /** One short fact under the name, such as the host a tool reaches. */
  note?: string;
  pill?: { text: string; tone: Tone };
  action?: { label: string; run: () => void; disabled?: boolean };
  /** Where the row goes instead of opening the sheet: a skill opens in the skill library. */
  go?: () => void;
  /** Already yours: connected, added or written by you. The Installed tab lists these. */
  installed?: boolean;
  /** Which shelf of the catalog it sits on. */
  family?: Family;
  menu: { label: string; run: () => void; destructive?: boolean }[];
};

/** Why an item is not available, as one pill. */
function unavailable(reason?: string): { text: string; tone: Tone } {
  return reason?.includes("MCP hosts")
    ? { text: "Host not allowed", tone: "neutral" }
    : { text: "Not enabled", tone: "neutral" };
}

/**
 * Connections: apps installed for the workspace and MCPs, each item once. A
 * row shows where it stands and the one thing to do next; its menu and side
 * sheet hold the rest. Data sources are added inside a corpus, not here.
 */
export function Connections({
  provider,
  scope,
  canConnect = true,
  canWrite = false,
  onOpen,
  onNavigate,
}: {
  provider?: string;
  /** "apps" is the workspace's Apps page; without it this is a person's Plugins. */
  scope?: "apps";
  canConnect?: boolean;
  canWrite?: boolean;
  onOpen?: (id?: string, scope?: "apps") => void;
  /** Goes to another page of the console, for links in the sheet. */
  onNavigate?: (route: Route) => void;
}) {
  const [presets, setPresets] = useState<ConnectionPreset[]>([]);
  const [creds, setCreds] = useState<ToolCredentials | null>(null);
  const [context, setContext] = useState<PersonContext | null>(null);
  const [clients, setClients] = useState<Client[]>([]);
  const [skills, setSkills] = useState<LibrarySkill[]>([]);
  const [tab, setTab] = useState<"catalog" | "installed">("catalog");
  const [query, setQuery] = useState("");
  const [kind, setKind] = useState<"mcps" | "skills">("mcps");
  const [problem, setProblem] = useState<string | null>(null);
  const [selected, setSelected] = useState<string | undefined>(
    provider === "callback" ? undefined : provider,
  );
  const [addWay, setAddWay] = useState<"address" | "oauth">("address");
  const [endpoint, setEndpoint] = useState("");
  const [registered, setRegistered] = useState(false);
  const [issuer, setIssuer] = useState("");
  const [clientID, setClientID] = useState("");
  const [clientSecret, setClientSecret] = useState("");
  const [busy, setBusy] = useState(false);
  const [revision, setRevision] = useState(0);
  const [review, setReview] = useState<{ id: string; server: PersonToolServer } | null>(null);
  const selectedRef = useRef(selected);
  const reviewRequest = useRef(0);
  const sheetOpener = useRef<HTMLElement | null>(null);
  const selectConnection = useCallback((id?: string) => {
    if (selectedRef.current === id) return;
    if (id) {
      // Focus goes back to what opened the sheet: the row's button, or, when a
      // menu's item did, the arrow that opened that menu.
      const active = document.activeElement;
      const menu =
        active instanceof HTMLElement ? active.closest<HTMLElement>('[role="menu"]') : null;
      const trigger = menu?.id
        ? document.querySelector<HTMLElement>(`[aria-controls="${CSS.escape(menu.id)}"]`)
        : null;
      sheetOpener.current =
        trigger ??
        (active instanceof HTMLElement && active !== document.body && !menu ? active : null);
    }
    selectedRef.current = id;
    reviewRequest.current++;
    setReview(null);
    setProblem(null);
    setSelected(id);
  }, []);
  const reload = useCallback(() => {
    connectionApi
      .presets()
      .then(setPresets)
      .catch((e: unknown) =>
        setProblem(e instanceof Error ? e.message : "Connections could not be loaded."),
      );
    api
      .toolCredentials()
      .then(setCreds)
      .catch(() => setCreds(null));
    api
      .personContext()
      .then(setContext)
      .catch(() => setContext(null));
    // What the workspace installed; a person who may not read it sees the available apps alone.
    api
      .clients()
      .then((r) => setClients(r.clients))
      .catch(() => setClients([]));
    // A person's own skills, which are theirs alone: an agent's are set on the agent.
    if (scope !== "apps")
      api
        .librarySkills({ kind: "personal" })
        .then(setSkills)
        .catch(() => setSkills([]));
  }, [scope]);
  useEffect(reload, [reload]);
  // An old address named a credential tool by its provider alone.
  const resolve = useCallback(
    (id?: string) =>
      id && !presets.some((p) => p.id === id) && creds?.providers.some((c) => c.provider === id)
        ? `cred:${id}`
        : id,
    [presets, creds],
  );
  // The address decides the sheet when it changes, not every time the data reloads.
  const routed = useRef<string | undefined>(undefined);
  useEffect(() => {
    if (provider === "callback") return;
    const target = resolve(provider);
    if (routed.current === target) return;
    routed.current = target;
    selectConnection(target);
  }, [provider, resolve, selectConnection]);
  const callbackStarted = useRef(false);
  useEffect(() => {
    if (callbackStarted.current) return;
    // Taken from the address when the console started (consentReturn.ts).
    const back = consentReturn();
    if (!back) return;
    callbackStarted.current = true;
    const provider = sessionStorage.getItem("humagen.connection.provider");
    sessionStorage.removeItem("humagen.connection.provider");
    if ("googleSignInFailed" in back) {
      setProblem(defaultCopy.plugins.googleSignInFailed);
      return;
    }
    const nonce = back.params.get("state");
    const code = back.params.get("code");
    const installation = back.params.get("installation_id") ?? undefined;
    if (!provider || !nonce || !code) {
      // A return this tab cannot complete still ends the consent it names,
      // by its state alone.
      if (nonce) connectionApi.endConsent(nonce).catch(() => undefined);
      setProblem("Connection was not authorized. Choose Connect to try again.");
      return;
    }
    setBusy(true);
    connectionApi
      .complete(provider, nonce, code, installation)
      .then(() => {
        reload();
        selectConnection(provider);
        toast.success("Connected");
      })
      .catch((e: unknown) =>
        setProblem(e instanceof Error ? e.message : "Connection could not be completed."),
      )
      .finally(() => setBusy(false));
  }, [reload, selectConnection]);
  const open = (id: string) => {
    selectConnection(id);
    onOpen?.(id, scope);
  };
  const close = () => {
    selectConnection(undefined);
    onOpen?.(undefined, scope);
  };
  const act = async (fn: () => Promise<unknown>) => {
    if (busy) return;
    const target = selectedRef.current;
    setBusy(true);
    setProblem(null);
    try {
      await fn();
    } catch (e) {
      const message = e instanceof Error ? e.message : "The connection could not be changed.";
      // In an open sheet the error belongs beside its form; elsewhere it is a toast.
      if (target && selectedRef.current === target) setProblem(message);
      else toast.error(message);
    } finally {
      setBusy(false);
    }
  };
  const changed = () => {
    reload();
    setRevision((v) => v + 1);
  };
  const connect = (preset: ConnectionPreset, scope: "person" | "workspace", posting = false) =>
    void act(async () => {
      const auth = await connectionApi.authorize(preset.id, {
        ...(posting ? { posting: true } : {}),
        scope,
        ...(preset.endpoint ? { endpoint: preset.endpoint } : {}),
      });
      sessionStorage.setItem("humagen.connection.provider", auth.provider ?? preset.id);
      window.location.assign(auth.url);
    });
  const disconnect = (preset: ConnectionPreset) =>
    void act(async () => {
      await connectionApi.disconnect(preset.id);
      changed();
      toast.success(
        preset.kind === "github_install"
          ? `${preset.name} installations disabled`
          : `${preset.name} disconnected`,
      );
    });
  /** Asks a server for its tools, to approve before an agent may use them. */
  const startReview = (id: string, server: PersonToolServer) => {
    if (busy) return;
    open(id);
    setReview(null);
    const request = ++reviewRequest.current;
    void act(async () => {
      const listed = await api.reviewPersonTools({ ...server, tools: undefined });
      if (request === reviewRequest.current && selectedRef.current === id) {
        setReview({ id, server: listed });
      }
    });
  };
  const approve = () =>
    void act(async () => {
      if (!review || review.id !== selectedRef.current) return;
      const current = await api.personContext();
      const next = await api.setPersonContext({
        run: current.run,
        version: current.version,
        tool_servers: [
          ...current.tool_servers.filter((s) => s.name !== review.server.name),
          review.server,
        ],
      });
      setContext(next);
      setReview(null);
      setRevision((v) => v + 1);
      toast.success(`${review.server.name} tools approved`);
    });
  const removeServer = (name: string) =>
    void act(async () => {
      if (!context) return;
      setContext(await api.setPersonContext(withoutToolServer(context, name)));
      if (selectedRef.current === `server:${name}`) close();
    });

  const presetIds = new Set(presets.map((p) => p.id));
  const credentialWays = creds ? ways(creds) : [];
  const items: Item[] = [];
  for (const preset of presets) {
    const off = !preset.available;
    const live = preset.connected && !preset.reconnect_required;
    const enable = canWrite && off ? { label: "Enable", run: () => open(preset.id) } : undefined;
    if (preset.kind === "client_oauth" || preset.kind === "github_install") {
      const installed =
        preset.connected || clients.some((c) => c.surface === preset.id && c.enabled);
      items.push({
        id: preset.id,
        group: "apps",
        name: preset.name,
        logo: preset.id,
        pill: installed ? { text: "Installed", tone: "ok" } : off ? unavailable() : undefined,
        action: !canWrite
          ? undefined
          : installed
            ? { label: "Manage", run: () => open(preset.id) }
            : (enable ?? {
                label: "Install",
                disabled: busy,
                run: () => connect(preset, "workspace"),
              }),
        menu: [
          ...(installed && canWrite && preset.connected
            ? [
                {
                  label: preset.kind === "github_install" ? "Disable Installations" : "Disconnect",
                  run: () => disconnect(preset),
                  destructive: true,
                },
              ]
            : []),
        ],
      });
    } else if (preset.kind === "oauth") {
      items.push({
        id: preset.id,
        group: "mcps",
        name: preset.name,
        logo: preset.id,
        note: words.about[preset.id] ?? (preset.endpoint ? hostOf(preset.endpoint) : undefined),
        installed: preset.connected,
        family: GOOGLE.has(preset.id) ? "google" : "work",
        pill: preset.reconnect_required
          ? { text: "Reconnect", tone: "warn" }
          : live
            ? { text: "Connected", tone: "ok" }
            : off
              ? unavailable(preset.reason)
              : undefined,
        action: !canConnect
          ? undefined
          : preset.reconnect_required
            ? { label: "Reconnect", disabled: busy, run: () => connect(preset, "person") }
            : live
              ? {
                  label: "Review Tools",
                  disabled: busy || !preset.endpoint,
                  run: () =>
                    startReview(preset.id, {
                      name: preset.id,
                      url: preset.endpoint ?? "",
                      oauth: preset.id,
                    } as PersonToolServer),
                }
              : (enable ??
                (off
                  ? undefined
                  : {
                      label: "Connect",
                      disabled: busy,
                      run: () => connect(preset, "person"),
                    })),
        menu: [
          ...(preset.connected && canConnect
            ? [{ label: "Disconnect", run: () => disconnect(preset), destructive: true }]
            : []),
        ],
      });
    }
    // Data sources (Drive, BigQuery and the rest) are added inside a corpus, not here.
  }
  // MCPs the workspace offers that take a key you give, rather than a sign-in.
  for (const c of creds?.providers ?? []) {
    if (presetIds.has(c.provider)) continue;
    const id = `cred:${c.provider}`;
    const none = credentialWays.length === 0;
    items.push({
      id,
      group: "mcps",
      name: c.provider,
      logo: c.provider,
      note: c.endpoint ? hostOf(c.endpoint) : undefined,
      installed: c.connected,
      family: "yours",
      pill: c.connected
        ? { text: "Connected", tone: "ok" }
        : none
          ? { text: "Not enabled", tone: "neutral" }
          : undefined,
      action:
        canConnect && !none
          ? { label: c.connected ? "Replace" : "Connect", run: () => open(id) }
          : canWrite && none
            ? { label: "Enable", run: () => open(id) }
            : undefined,
      menu: [
        ...(c.connected && canConnect
          ? [
              {
                label: "Remove",
                destructive: true,
                run: () =>
                  void act(async () => {
                    await api.disconnectTool(c.provider);
                    changed();
                  }),
              },
            ]
          : []),
      ],
    });
  }
  // MCPs you added by URL. One you approved through a sign-in card is that card.
  for (const server of context?.tool_servers ?? []) {
    if (presetIds.has(server.name)) continue;
    const id = `server:${server.name}`;
    items.push({
      id,
      group: "mcps",
      name: server.name,
      logo: server.name,
      note: hostOf(server.url),
      installed: true,
      family: "yours",
      pill: { text: "Added", tone: "ok" },
      action: canConnect
        ? { label: "Review Tools", disabled: busy, run: () => startReview(id, server) }
        : undefined,
      menu: [
        ...(canConnect
          ? [{ label: "Remove", destructive: true, run: () => removeServer(server.name) }]
          : []),
      ],
    });
  }
  const other = presets.find((p) => p.id === "other");
  if (scope !== "apps")
    for (const skill of skills)
      items.push({
        id: `skill:${skill.id}`,
        group: "skills",
        name: skill.name,
        logo: "skill",
        note: skill.description,
        installed: true,
        pill: skill.published_at
          ? { text: defaultCopy.skillsLibrary.published, tone: "ok" }
          : { text: defaultCopy.skillsLibrary.draft, tone: "neutral" },
        go: () =>
          onNavigate?.({
            page: "customize",
            section: "skills",
            scope: "personal",
            skill: skill.id,
          }),
        menu: [],
      });
  const mayAdd = canConnect && context !== null;

  const current = items.find((it) => it.id === selected);
  const currentPreset = presets.find((p) => p.id === selected);
  const adding = selected === "other";
  // An old address may name an app under Plugins, or a plugin under Apps: it moves to its own page.
  const home = current ? (current.group === "apps" ? "apps" : undefined) : scope;
  useEffect(() => {
    if (current && home !== scope) onOpen?.(current.id, home);
  }, [current, home, scope, onOpen]);
  const sheetOpen = !!current || adding;
  const link = (route: Route, label: string) => (
    <a
      href={href(route)}
      onClick={onNavigate ? follow(() => onNavigate(route)) : undefined}
      className="rounded-aui text-aui-sm text-aui-fg underline focus-visible:outline-2 focus-visible:outline-aui-accent"
    >
      {label}
    </a>
  );
  /** What an administrator does to enable an item that is off. */
  const enableNote = (reason?: string) => {
    if (!reason) return null;
    // An administrator reads how to turn it on; anyone else, why it is off.
    if (canWrite && reason.includes("MCP hosts"))
      return (
        <p className="text-aui-sm text-aui-muted">
          Its host is not allowed yet.{" "}
          {link({ page: "settings", section: "limits" }, "Allow it in Limits")}
        </p>
      );
    if (canWrite && reason.includes("secure account connections"))
      return (
        <p className="text-aui-sm text-aui-muted">
          Sign-in is off. Turn it on in the server's spec, under service connection authorization.
        </p>
      );
    return <p className="text-aui-sm text-aui-muted">{reason}</p>;
  };

  // A row's one control. Once the item is the person's, its status is the control
  // ("Connected", "Installed"): pressing it manages it, and its arrow holds the rest
  // (the row's own action, such as Review Tools, then Remove). Before that, the verb that
  // makes it theirs (Connect, Enable, Install), with any other choices under its arrow.
  const rowControl = (it: Item) => {
    const choices = it.menu.map((m) => ({
      label: m.label,
      onSelect: m.run,
      destructive: m.destructive,
      disabled: busy && m.destructive,
    }));
    const manage = () => (it.go ? it.go() : open(it.id));
    if (it.pill?.tone === "ok")
      return (
        <SplitButton
          label={it.pill.text}
          icon={<CheckIcon size={14} aria-hidden />}
          onClick={manage}
          menuLabel={`More for ${it.name}`}
          choices={[
            ...(it.action
              ? [{ label: it.action.label, onSelect: it.action.run, disabled: it.action.disabled }]
              : [{ label: "Manage", onSelect: manage }]),
            ...choices,
          ]}
        />
      );
    if (it.action)
      return (
        <SplitButton
          label={it.action.label}
          onClick={it.action.run}
          disabled={it.action.disabled}
          menuLabel={`More for ${it.name}`}
          choices={choices}
        />
      );
    return choices.length > 0 ? <MoreMenu items={choices} label={`More for ${it.name}`} /> : null;
  };

  const rows = (label: string, shown: Item[]) => (
    <ul
      aria-label={label}
      className={`grid min-w-0 grid-cols-1 gap-x-8 gap-y-1.5 ${scope === "apps" ? "" : "@3xl:grid-cols-2"}`}
    >
      {shown.map((it) => (
        <li
          key={it.id}
          aria-label={it.name}
          // In a narrow column the status and the action drop under the name rather than squeeze it out.
          // A row whose menu is open rises over the rows after it, so the menu is not drawn
          // under the next row and its items take the click.
          // A soft rounded row, as DataTable draws one; the row whose sheet is open stays lit.
          data-current={selected === it.id || undefined}
          className={`group/row relative isolate flex min-h-16 min-w-0 flex-wrap items-center gap-x-3 gap-y-1 rounded-aui-lg px-3 py-3 transition-colors hover:bg-aui-hover data-current:bg-aui-hover has-[[aria-expanded=true]]:z-20 motion-reduce:transition-none ${rowFill}`}
        >
          <span className="flex size-9 shrink-0 items-center justify-center rounded-aui-lg border border-aui-border bg-aui-surface">
            <ConnectionLogo id={it.logo} name={it.name} />
          </span>
          {/*
            The whole row opens its details, so its other controls sit above it. The
            button holds the name and the note, so it is itself as wide as its column
            and as tall as a finger needs.
          */}
          <button
            type="button"
            aria-label={it.name}
            onClick={() => (it.go ? it.go() : open(it.id))}
            // Apps keep their actions as words, so the name gives up more room to stay on their line.
            className={`flex min-h-6 ${scope === "apps" ? "min-w-16" : "min-w-28"} flex-1 flex-col justify-center text-left outline-none after:absolute after:inset-0 after:rounded-aui-lg focus-visible:after:outline-2 focus-visible:after:outline-aui-accent pointer-coarse:min-h-11`}
          >
            <span className="w-full min-w-0 truncate font-medium text-aui-sm text-aui-fg">
              {it.name}
            </span>
            {it.note && (
              <span className="w-full min-w-0 truncate text-aui-muted text-aui-xs">{it.note}</span>
            )}
          </button>
          {/*
            An app's status and controls wrap as one, to the row's end, so its menu never
            drops alone under the logo. The group takes no clicks: its gaps still open the row.
            In a column narrower than the group it wraps inside the row, the status first, so the
            menu still ends the row beside its action.
          */}
          {/*
            One control at the row's end, as a person reads it: a verb to do the next thing
            (Connect, Enable, Install), or, once it is theirs, "Connected" with what else they
            can do (Manage, Replace, Remove) under its arrow. A status that needs attention
            stays beside it; "Not enabled" beside an Enable says nothing more.
          */}
          <span className="relative z-10 ml-auto flex max-w-full shrink-0 flex-wrap items-center justify-end gap-x-3 gap-y-1">
            {/* A status that is not the control: why it is off, or what needs attention. "Not
                enabled" beside Enable says nothing more, so it is left out there. */}
            {it.pill && it.pill.tone !== "ok" && !(it.action && it.pill.text === "Not enabled") && (
              <Pill tone={it.pill.tone}>{it.pill.text}</Pill>
            )}
            {rowControl(it)}
          </span>
        </li>
      ))}
    </ul>
  );
  const apps = items.filter((it) => it.group === "apps");

  return (
    <Page
      title={scope === "apps" ? words.apps.title : words.title}
      tabs={
        scope === "apps" ? undefined : (
          <Tabs
            label={words.kinds}
            value={kind}
            tabs={[
              { id: "mcps", label: words.mcps },
              { id: "skills", label: words.skills },
            ]}
            onChange={(next) => setKind(next === "skills" ? "skills" : "mcps")}
          />
        )
      }
    >
      <Problem message={sheetOpen ? null : problem} />
      {busy && <output>Connecting…</output>}
      {scope === "apps" && apps.length > 0 && rows(words.apps.title, apps)}
      {scope !== "apps" && (
        <>
          {kind === "mcps" && (
            <ConnectedAccounts
              presets={presets}
              busy={busy}
              canConnect={canConnect}
              onConnect={(preset, posting) => connect(preset, "person", posting)}
              onDisconnect={disconnect}
            />
          )}
          <div className={kind === "mcps" ? "flex min-w-0 flex-wrap items-center gap-3" : "hidden"}>
            <label className="flex h-9 min-w-0 flex-1 basis-56 items-center gap-2 rounded-aui border border-aui-border bg-aui-bg px-3 text-aui-muted transition-colors focus-within:border-aui-fg pointer-coarse:h-11">
              <SearchIcon size={14} />
              <input
                type="search"
                aria-label={words.search}
                placeholder={words.search}
                value={query}
                onChange={(e) => setQuery(e.target.value)}
                className="min-w-0 flex-1 bg-transparent text-aui-sm text-aui-fg outline-none placeholder:text-aui-muted"
              />
            </label>
            <Segmented<"catalog" | "installed">
              label={words.view}
              value={tab}
              options={[
                { id: "catalog", label: words.catalog },
                { id: "installed", label: words.installed },
              ]}
              onChange={setTab}
            />
          </div>
          {(() => {
            const q = query.trim().toLowerCase();
            const fits = (it: Item) =>
              (tab === "catalog" || it.installed) &&
              (!q || `${it.name} ${it.note ?? ""}`.toLowerCase().includes(q));
            const mcps =
              kind === "mcps" ? items.filter((it) => it.group === "mcps" && fits(it)) : [];
            // Skills are all yours already, so their tab has no catalog to search.
            const mine = kind === "skills" ? items.filter((it) => it.group === "skills") : [];
            const manage = !!onNavigate;
            return (
              <>
                {kind === "mcps" && (mcps.length > 0 || (mayAdd && !q && tab === "catalog")) && (
                  <section
                    aria-labelledby="connections-mcps"
                    className="@container flex min-w-0 flex-col gap-5"
                  >
                    <div className="flex min-w-0 flex-wrap items-center justify-between gap-x-3 gap-y-1">
                      <h2 id="connections-mcps" className="text-aui-base font-medium text-aui-fg">
                        {words.mcps}
                      </h2>
                      {mayAdd && (
                        <button type="button" className={button} onClick={() => open("other")}>
                          Add MCP
                        </button>
                      )}
                    </div>
                    {(["google", "work", "yours"] as const).map((family) => {
                      const shown = mcps.filter((it) => it.family === family);
                      if (shown.length === 0) return null;
                      return (
                        <div key={family} className="flex min-w-0 flex-col gap-1">
                          <h3 className="font-medium text-aui-sm text-aui-fg">
                            {words.families[family].title}
                          </h3>
                          <span className="pb-1 text-aui-muted text-aui-xs">
                            {words.families[family].lede}
                          </span>
                          {rows(words.families[family].title, shown)}
                        </div>
                      );
                    })}
                  </section>
                )}
                {kind === "skills" && (
                  <section
                    aria-labelledby="connections-skills"
                    className="@container flex min-w-0 flex-col gap-3"
                  >
                    <div className="flex min-w-0 flex-wrap items-center justify-between gap-x-3 gap-y-1">
                      <div className="min-w-0">
                        <h2
                          id="connections-skills"
                          className="text-aui-base font-medium text-aui-fg"
                        >
                          {words.skills}
                        </h2>
                        <span className="text-aui-muted text-aui-xs">{words.skillsLede}</span>
                      </div>
                      {manage && (
                        <button
                          type="button"
                          className={button}
                          onClick={() =>
                            onNavigate?.({
                              page: "customize",
                              section: "skills",
                              scope: "personal",
                            })
                          }
                        >
                          {words.manageSkills}
                        </button>
                      )}
                    </div>
                    {mine.length === 0 ? (
                      <div className="humagen-glass rounded-aui-lg px-5">
                        <Empty title={words.noSkills}>{words.noSkillsHint}</Empty>
                      </div>
                    ) : (
                      rows(words.skills, mine)
                    )}
                  </section>
                )}
                {kind === "mcps" && mcps.length === 0 && (q || tab === "installed") && (
                  <span role="status" className="text-aui-muted text-aui-sm">
                    {q ? words.noMatch : words.noneInstalled}
                  </span>
                )}
              </>
            );
          })()}
        </>
      )}
      <Drawer
        open={sheetOpen}
        title={adding ? "Add MCP" : (current?.name ?? "Connection")}
        onClose={close}
        returnFocus={sheetOpener}
      >
        <div className="flex min-w-0 flex-col gap-4">
          <p className="text-aui-muted text-aui-sm">
            {adding
              ? other?.available
                ? "By URL, or by signing in to it."
                : "By URL."
              : current?.group === "apps"
                ? "Installed once for the workspace."
                : (current?.note ?? "MCP")}
          </p>
          <Problem message={problem} />
          {/* Add MCP offers sign-in only when it is on, and says nothing about it otherwise. */}
          {currentPreset && !adding && !currentPreset.available && enableNote(currentPreset.reason)}
          {currentPreset && currentPreset.id !== "other" && currentPreset.connected && (
            <ConnectionDetail key={`${currentPreset.id}:${revision}`} provider={currentPreset.id} />
          )}
          {currentPreset && (currentPreset.connected || currentPreset.reconnect_required) && (
            <ConnectionHealth
              key={`${currentPreset.id}:health:${revision}`}
              provider={currentPreset.id}
              initial={currentPreset.health}
              canCheck={canConnect && (currentPreset.scope !== "workspace" || canWrite)}
            />
          )}
          {review?.id === selected && review && (
            <section className={card} aria-label="Review connection tools">
              <ToolList server={review.server} />
              <div className="mt-3 flex flex-wrap gap-2">
                <button className={button} type="button" onClick={() => setReview(null)}>
                  Cancel
                </button>
                <button className={primary} type="button" disabled={busy} onClick={approve}>
                  Approve Tool List
                </button>
              </div>
            </section>
          )}
          {current?.group === "apps" &&
            (canWrite ? (
              <>
                {clients
                  .filter((c) => c.surface === selected)
                  .map((c) => (
                    <section
                      key={c.id}
                      className={`${card} flex flex-col gap-2`}
                      aria-label={c.name}
                    >
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <h3 className="font-medium">{c.name}</h3>
                        <Pill tone={c.enabled ? "ok" : "neutral"}>
                          {c.enabled ? "Enabled" : "Disabled"}
                        </Pill>
                      </div>
                      {c.managed === "installation" && (
                        <InstalledClientSetup
                          key={`${c.id}:${c.version}`}
                          client={c}
                          onChanged={changed}
                        />
                      )}
                      {c.surface === "github" &&
                        link({ page: "repositories", client: c.id }, defaultCopy.githubRepos.open)}
                      {c.surface === "github" && (
                        <GitHubRules
                          key={`${c.id}:rules:${c.version}`}
                          client={c}
                          canWrite={c.managed !== "file"}
                          onChanged={changed}
                        />
                      )}
                      {(c.surface === "github" || c.surface === "slack") && (
                        <LinkedPeople client={c.id} canUnlink={canWrite} />
                      )}
                      {link(
                        {
                          page: "operations",
                          section: "integrations",
                          selected: `client:${c.id}`,
                        },
                        "Events, links and actions",
                      )}
                    </section>
                  ))}
                {(selected === "slack" || selected === "github") && (
                  <details className="text-aui-sm">
                    <summary className="-mx-1.5 w-fit cursor-pointer rounded-aui px-1.5 py-0.5 text-aui-muted focus-visible:outline-2 focus-visible:outline-aui-accent">
                      Set up by hand
                    </summary>
                    <div className="pt-3">
                      <ClientConnect
                        key={selected}
                        initialSurface={selected}
                        onCancel={close}
                        onCreated={() => {
                          close();
                          changed();
                        }}
                      />
                    </div>
                  </details>
                )}
              </>
            ) : (
              <p className="text-aui-sm">A workspace administrator installs workspace apps.</p>
            ))}
          {selected?.startsWith("cred:") && !canConnect && (
            <p className="text-aui-sm text-aui-muted">{cannotConnect}</p>
          )}
          {selected?.startsWith("cred:") &&
            creds &&
            (() => {
              const c = creds.providers.find((p) => `cred:${p.provider}` === selected);
              return c ? (
                <ConnectionCard
                  connection={c}
                  ways={credentialWays}
                  references={creds.references}
                  canConnect={canConnect}
                  open={canConnect && credentialWays.length > 0}
                  busy={busy}
                  onOpen={() => {}}
                  onCancel={close}
                  onSave={(way, text) =>
                    void act(async () => {
                      await api.connectTool(
                        c.provider,
                        way === "value" ? { value: text } : { ref: text.trim() },
                      );
                      changed();
                      close();
                    })
                  }
                  onRemove={() =>
                    void act(async () => {
                      await api.disconnectTool(c.provider);
                      changed();
                    })
                  }
                />
              ) : null;
            })()}
          {selected?.startsWith("server:") &&
            (() => {
              const s = context?.tool_servers.find((t) => `server:${t.name}` === selected);
              return s ? (
                <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-1 text-aui-sm">
                  <dt className="text-aui-muted">Address</dt>
                  <dd className="break-all">{s.url}</dd>
                  <dt className="text-aui-muted">Credential</dt>
                  <dd className="break-words">{credentialWords(s)}</dd>
                  <dt className="text-aui-muted">Approved tools</dt>
                  <dd>{s.tools?.length ?? 0}</dd>
                </dl>
              ) : null;
            })()}
          {selected === "other" && (
            <>
              {other?.available && (
                <Segmented<"address" | "oauth">
                  label="How to add it"
                  value={addWay}
                  options={[
                    { id: "address", label: "URL" },
                    { id: "oauth", label: "Sign In" },
                  ]}
                  onChange={setAddWay}
                />
              )}
              {(addWay === "address" || !other?.available) && context && (
                <AddToolServer
                  context={context}
                  references={creds?.references ?? []}
                  allowedHosts={creds?.allowed_hosts}
                  onCancel={close}
                  onAdded={(next) => {
                    setContext(next);
                    close();
                    toast.success("MCP added");
                  }}
                />
              )}
              {addWay === "oauth" && other?.available && (
                <form
                  aria-label="Connect MCP with OAuth"
                  className="flex flex-col gap-3"
                  onSubmit={(e) => {
                    e.preventDefault();
                    void act(async () => {
                      const auth = await connectionApi.authorize("other", {
                        endpoint: endpoint.trim(),
                        scope: "person",
                        ...(registered
                          ? {
                              registration: {
                                issuer: issuer.trim(),
                                client_id: clientID.trim(),
                                ...(clientSecret ? { client_secret: clientSecret } : {}),
                              },
                            }
                          : {}),
                      });
                      sessionStorage.setItem(
                        "humagen.connection.provider",
                        auth.provider ?? "other",
                      );
                      window.location.assign(auth.url);
                    });
                  }}
                >
                  <Label text="URL">
                    <input
                      className={field}
                      type="url"
                      required
                      value={endpoint}
                      onChange={(e) => setEndpoint(e.target.value)}
                      placeholder="https://tools.example.com/mcp"
                    />
                  </Label>
                  <label className="flex items-center gap-2 text-aui-sm">
                    <input
                      type="checkbox"
                      checked={registered}
                      onChange={(e) => setRegistered(e.target.checked)}
                    />
                    Use a registered application
                  </label>
                  {registered && (
                    <div className="flex flex-col gap-3">
                      <p className="text-aui-xs text-aui-muted">
                        For a service that does not register clients itself. The issuer must match
                        its authorization server.
                      </p>
                      <Label text="Authorization issuer">
                        <input
                          className={field}
                          type="url"
                          required
                          value={issuer}
                          onChange={(e) => setIssuer(e.target.value)}
                          autoComplete="off"
                        />
                      </Label>
                      <Label text="Client ID">
                        <input
                          className={field}
                          required
                          value={clientID}
                          onChange={(e) => setClientID(e.target.value)}
                          autoComplete="off"
                        />
                      </Label>
                      <Label text="Client secret (if required)">
                        <input
                          className={field}
                          type="password"
                          value={clientSecret}
                          onChange={(e) => setClientSecret(e.target.value)}
                          autoComplete="off"
                        />
                      </Label>
                    </div>
                  )}
                  <button
                    className={`${primary} self-start`}
                    type="submit"
                    disabled={busy || !canConnect}
                  >
                    {busy ? "Connecting…" : "Connect with OAuth"}
                  </button>
                </form>
              )}
            </>
          )}
        </div>
      </Drawer>
    </Page>
  );
}
