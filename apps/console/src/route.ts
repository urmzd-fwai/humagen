import { defaultCopy } from "@humagen/components/copy";
import { useCallback, useEffect, useRef, useState } from "react";
import { swap } from "./transition.ts";

/**
 * Where the console is, as an address. Every page, tab and selection a person
 * can reach has one, so a reload, a copied link and the back button all land in
 * the same place.
 *
 * Pages are paths; a selection inside a page (an alert, an inbox message) is a
 * query parameter. Old `?view=` links still open the page they named.
 */

export type AgentTab =
  | "home"
  | "overview"
  | "general"
  | "prompt"
  | "starters"
  | "look"
  | "model"
  | "access"
  | "calls"
  | "integrations"
  | "slack"
  | "queue"
  | "skills"
  | "context"
  | "review"
  | "memory"
  | "evals"
  | "alerts"
  | "revisions";
export const AGENT_TABS: AgentTab[] = [
  "home",
  "overview",
  "general",
  "prompt",
  "starters",
  "look",
  "model",
  "access",
  "calls",
  "integrations",
  "slack",
  "queue",
  "skills",
  "context",
  "review",
  "memory",
  "evals",
  "alerts",
  "revisions",
];

export type SourceTab = "documents" | "search" | "variants" | "evals";
export const SOURCE_TABS: SourceTab[] = ["documents", "search", "variants", "evals"];

/**
 * A corpus's tabs: the sources it holds (the default, at the corpus's own
 * address), a search to try, with its words as `?q=`, its slice of the
 * workspace graph, the types its ontology adds, and who may read it. A source
 * opened from a corpus sits under it, at `/knowledge/{corpus}/sources/{source}`.
 */
export type CorpusTab = "sources" | "search" | "graph" | "types" | "evals" | "access";
export const CORPUS_TABS: CorpusTab[] = ["sources", "search", "graph", "types", "evals", "access"];

/** Monitor: how runs are going (overview), the rules that watch them, and the health of what the deployment runs on. What a rule fires lands in the inbox. */
export type MonitorTab = "overview" | "rules" | "health";
export const MONITOR_TABS: MonitorTab[] = ["overview", "rules", "health"];

/** The Directory: who and what is in the workspace, for everyone in it. */
export type DirectoryTab = "people" | "agents" | "projects";
export const DIRECTORY_TABS: DirectoryTab[] = ["people", "agents", "projects"];

/**
 * What a project is for, as the Projects page narrows to it with `?kind=`:
 * one of humagen's kinds, or one the workspace defines, which has the same
 * shape. A value of any other shape falls back to every kind.
 */
export type ProjectKindFilter = string;
const KIND_SHAPE = /^[a-z][a-z0-9-]{0,31}$/;
/** A kind as an address names it, or nothing when it is not shaped as one. */
export const kindParam = (value: string | null | undefined): ProjectKindFilter | undefined =>
  value && KIND_SHAPE.test(value) ? value : undefined;

/** How the Projects page orders its cards besides last activity, the default, which the address leaves out. */
export type ProjectSort = "name" | "created";
export const PROJECT_SORTS: ProjectSort[] = ["name", "created"];

export type SettingsSection =
  | "notifications"
  | "profile"
  | "appearance"
  | "setup"
  | "workspace"
  | "events"
  | "providers"
  | "models"
  | "images"
  | "limits"
  | "voice"
  | "connections"
  | "deletions"
  | "memory";
export const SETTINGS_SECTIONS: SettingsSection[] = [
  "notifications",
  "profile",
  "appearance",
  "memory",
  "setup",
  "workspace",
  "events",
  "providers",
  "models",
  "images",
  "limits",
  "voice",
  "connections",
  "deletions",
];
/** The steps of Set up, the first-run flow, in their order. A step shows only where it applies. */
export type SetupStep =
  | "name"
  | "provider"
  | "agents"
  | "spend"
  | "notifications"
  | "integrations"
  | "people";
export const SETUP_STEPS: SetupStep[] = [
  "name",
  "provider",
  "agents",
  "spend",
  "notifications",
  "integrations",
  "people",
];

export type ConversationPanel =
  | "overview"
  | "activity"
  /** One response's activity: every run behind it, flat and in time order. Needs `run`. */
  | "response"
  /** The session's Details: progress, agents, outputs, environment, and what it used. */
  | "details"
  | "context"
  | "people"
  | "deliverables"
  | "workspace";
const CONVERSATION_PANELS: ConversationPanel[] = [
  "overview",
  "activity",
  "response",
  "details",
  "context",
  "people",
  "deliverables",
  "workspace",
];
/** The Workspace panel's sections. Files is the default, at the panel's own address. */
export type WorkspaceSection = "sandboxes" | "files" | "scratchpads" | "memories" | "artifacts";
export const WORKSPACE_SECTIONS: WorkspaceSection[] = [
  "sandboxes",
  "files",
  "scratchpads",
  "memories",
  "artifacts",
];
/**
 * The tabs of a session's workbench, the pane the Details panel opens
 * (workbench.ts declares what each shows). Details is the default, at the
 * panel's own address; every other tab is `?bench=`. All five are addresses
 * from the start, so a tab's own change adds no route.
 */
export const WORKBENCH_TAB_IDS = [
  "details",
  "computers",
  "changes",
  "terminal",
  "browser",
] as const;
export type WorkbenchTabId = (typeof WORKBENCH_TAB_IDS)[number];
/** The most characters of a workbench tab's own selection an address carries. */
export const MAX_BENCH_REF = 512;
export type ArtifactTab = "preview" | "versions" | "provenance";
const ARTIFACT_TABS: ArtifactTab[] = ["preview", "versions", "provenance"];
export interface ConversationView {
  contextTab?: "sources" | "instructions";
  panel?: ConversationPanel;
  /** The workbench tab open in Details; absent is Details itself. */
  bench?: WorkbenchTabId;
  /** What that tab has selected: its own business, such as a terminal, a file or a query. */
  benchRef?: string;
  filter?: "all" | "handoffs" | "tools" | "decisions";
  showTools?: boolean;
  run?: string;
  step?: string;
  artifact?: string;
  artifactTab?: ArtifactTab;
  /** The Workspace section; absent is Files. */
  workspaceSection?: WorkspaceSection;
  /** The run whose nested sandbox is open in Sandboxes. */
  sandbox?: string;
  /** The scratchpad open in Scratchpads. */
  scratchpad?: string;
  /** The run whose memory is open in Memories. */
  memoryRun?: string;
  /** The Workspace pane's open tabs (pane.ts), oldest first, and the active one. */
  tabs?: string[];
  active?: string;
  /** The artifact version the selected one is compared with. */
  compare?: string;
  /** The pane fills the page, or shows two tabs side by side. */
  expanded?: boolean;
  split?: boolean;
  file?: string;
  workspaceTab?: "edit" | "preview" | "changes";
  /** One-based slide selection. */
  slide?: number;
}

export type LibrarySection = "sources" | "catalog" | "skills" | "memory";
/** The Approvals page's status filter. Waiting, the default, is left out of the address. */
export type ApprovalsState = "waiting" | "answered";
/** Where a file or corpus lives: yours, shared with you, shared by you, or a project's. */
export type FilesWhere = "mine" | "shared" | "sent" | "project";
export const FILES_WHERE: FilesWhere[] = ["mine", "shared", "sent", "project"];
/** The filter an older Files tab became. */
const tabWhere = (tab: string | null | undefined): FilesWhere | undefined =>
  tab === "mine" || tab === "shared" || tab === "project" ? tab : undefined;
/** The reader's own views of their notifications, besides the Inbox, which is the default. */
export const NOTIFICATION_VIEWS = ["unread", "hidden", "done"] as const;
export type NotificationView = (typeof NOTIFICATION_VIEWS)[number];

export type YouSection = "profile" | "notifications" | "privacy" | "agents" | "connections";
/** Where a conversation came from, as History filters it. */
export type HistorySource = "all" | "chat" | "github" | "slack" | "scheduled" | "assignments";
/** What History keeps by what a conversation is doing. */
export type HistoryStatus = "needs" | "running" | "failed";
export type CustomizeSection = "agents" | "skills" | "connections" | "tools";
/**
 * A session state the Sessions list filters by. `needs` is a waiting session
 * whose question is the reader's to answer (`waiting_on_you`).
 */
export type SessionStatus = "working" | "waiting" | "done" | "failed" | "stopped" | "needs";
/** Where a session started, as the Sessions list filters it. */
export const SESSION_PLACES = ["slack", "github", "schedule", "console"] as const;
export type SessionPlaceFilter = (typeof SESSION_PLACES)[number];
export type Route =
  | { page: "not-found"; path: string }
  | {
      page: "sessions";
      status?: SessionStatus;
      agent?: string;
      project?: string;
      q?: string;
      place?: SessionPlaceFilter;
      /** An item's address, such as `github://o/r/pull/5`: the sessions that worked on it. */
      item?: string;
    }
  /** An item people pointed at (a PR, an issue, a Slack thread, a URL), by its address. */
  | { page: "item"; address: string }
  /** One message inside a session, focused: it and its direct children, under a breadcrumb back to the root. */
  | { page: "message"; id: string }
  | {
      page: "alerts";
      /** Updates is the mailbox: results, files and mentions, at `message`, narrowed by `kind` and `view`. */
      tab?: "watching" | "updates";
      state?: "open" | "snoozed" | "resolved";
      priority?: "urgent" | "normal" | "low";
      mine?: boolean;
      source?: string;
      alert?: string;
      message?: string;
      kind?: string;
      view?: NotificationView;
    }
  | {
      page: "history";
      q?: string;
      source?: HistorySource;
      status?: HistoryStatus;
    }
  | {
      page: "customize";
      section: CustomizeSection;
      provider?: string;
      scope?: "personal" | "workspace" | "project" | "agent";
      project?: string;
      skill?: string;
      version?: number;
      file?: string;
      libraryTab?: "overview" | "contents" | "versions";
      /** A skill proposal open in its review sheet (RFC 0020). */
      proposal?: string;
    }
  | {
      page: "library";
      section: LibrarySection;
      scope?: "personal" | "workspace" | "project" | "agent";
      project?: string;
      owner?: string;
      skill?: string;
      version?: number;
      file?: string;
      catalogQuery?: string;
      libraryTab?: "overview" | "contents" | "versions";
      /** A skill proposal open in its review sheet (RFC 0020). */
      proposal?: string;
      /** Memory shown as its files instead of its notes. */
      memoryView?: "files";
    }
  | {
      page: "operations";
      section: "context" | "integrations";
      selected?: string;
      tab?: "connect" | "resources" | "links" | "access" | "events" | "actions";
    }
  /** Work Items, reached from Automations; `agent` starts a new one for that agent. */
  | { page: "assignments"; id?: string; agent?: string }
  /** Held calls waiting for a person, across agents, or one `agent`'s; `answered` lists the settled ones. */
  | { page: "approvals"; agent?: string; state?: ApprovalsState }
  /** The handoffs between agents, or one agent's (`agent`), opened from that agent's page. */
  | { page: "agent-network"; handoff?: string; agent?: string }
  /** Agents › Store: the catalog of packages, or one package's page by its name (`humagen/review`). */
  | { page: "agent-store"; package?: string }
  | { page: "agent-control"; agent?: string }
  | { page: "action-policy"; scope?: "workspace" | "agent" | "project" | "personal"; name?: string }
  | {
      page: "notifications";
      message?: string;
      alert?: string;
      kind?: string;
      /** The reader's view; the Inbox, the default, is left out of the address. */
      view?: NotificationView;
    }
  | { page: "audit" }
  | { page: "usage"; days?: 7 | 14 | 30; day?: string; display?: "chart" | "table" }
  | { page: "you"; section: YouSection; provider?: string }
  | { page: "agent-setup"; name?: string }
  /** A new agent: its goal, then with `template` how it looks. */
  | { page: "agent-create"; template?: string }
  /** A new conversation, optionally with an agent picked and a first message written for it. */
  | {
      page: "new";
      project?: string;
      channel?: string;
      agent?: string;
      ask?: string;
      verify?: { file: string; version: number; project?: string };
    }
  /**
   * A conversation, at one of its people's messages when `message` is set,
   * or with its Share dialog open (`/conversations/{id}/share`) when
   * `share` is. Links from when they were called tasks, `/tasks/{id}`,
   * open the same conversation.
   */
  | ({
      page: "conversation";
      id: string;
      message?: string;
      share?: boolean;
      side?: boolean;
      fork?: string;
      bringBack?: string;
    } & ConversationView)
  /** Every project, searched with `q`, narrowed to one kind and ordered by `sort`, last activity when absent. */
  | { page: "projects"; q?: string; kind?: ProjectKindFilter; sort?: ProjectSort }
  /**
   * One project: a page of its own, with no tabs. The workspace itself is the
   * project named "", written `~`. `fork` opens the Fork Project sheet over it,
   * and `sheet` the Scheduled sheet (`?sheet=scheduled`), as a weekly update
   * suggestion's button does.
   */
  | {
      page: "project";
      name: string;
      fork?: boolean;
      /** A tab an older link named. Projects have one page now, so it is ignored. */
      tab?: string;
      sheet?: "scheduled";
    }
  /** One of a project's channels, with its shared threads. */
  | { page: "channel"; project: string; channel: string }
  | { page: "schedules"; name?: string }
  /** Automations: work an agent starts without being asked, each on a schedule. `examples` is the tab of examples to start from. */
  | { page: "automations"; view?: "examples" | "housekeeping"; job?: string }
  | { page: "monitor"; tab: MonitorTab }
  /** The inbox, at a message, at the message an alert raised, or narrowed to one kind. */
  | { page: "inbox"; message?: string; alert?: string; kind?: string; view?: NotificationView }
  /** Agents › Knowledge: the corpora the reader may read. */
  | { page: "knowledge" }
  /** One corpus, at a tab. */
  | { page: "corpus"; name: string; tab: CorpusTab; q?: string }
  /** The workspace graph across every corpus the reader may read. */
  | { page: "knowledge-graph" }
  /** One knowledge source, under the corpus it was opened from when `corpus` is set. */
  | { page: "context"; source?: string; tab?: SourceTab; corpus?: string }
  | { page: "agents"; state?: string }
  | { page: "agent"; name: string | null; tab: AgentTab }
  /**
   * Files, deliverables and knowledge in one list (`navigation.files`), by a
   * search and three filters. An older link's `tab` reads as the filter it
   * became. `file` opens one of My Files, or of `project`'s with `where: "project"`.
   */
  | {
      page: "files";
      tab?: "mine" | "shared" | "project" | "deliverables" | "sources";
      where?: FilesWhere;
      project?: string;
      /** `me`, `agents`, or one agent as `agent:<name>`. */
      by?: string;
      /** `knowledge`, or a kind of file (storage.ts `kindWord`). */
      kind?: string;
      q?: string;
      file?: string;
      artifact?: string;
    }
  /**
   * Plugins: what a person adds for their own agents (MCPs and skills). With
   * `scope: "apps"` it is Apps, the workspace's installs, which an administrator
   * manages. `provider` opens one in the side sheet.
   */
  | { page: "connections"; provider?: string; scope?: "apps" }
  /** A GitHub app's repositories, or one ("owner/name") with `repo`. */
  | { page: "repositories"; client: string; repo?: string }
  /** People; `view: "waiting"` is who signed in holding no role. */
  | { page: "directory"; tab: DirectoryTab; view?: "waiting" }
  /**
   * A section of Settings, the one page of yours and the workspace's
   * settings. `/settings` opens its first section, Profile. `draft: "spend"`
   * opens Limits with a spend limit filled in, saved only on Save. `step`
   * is the step of Set up on screen; without it Set up opens on the first
   * step not done.
   */
  | {
      page: "settings";
      section: SettingsSection;
      draft?: "spend";
      step?: SetupStep;
      event?: string;
    };

export type Page = Route["page"];

const enc = encodeURIComponent;
function dec(s: string): string {
  try {
    return decodeURIComponent(s);
  } catch {
    return s;
  }
}
const oneOf = <T extends string>(
  value: string | null | undefined,
  allowed: readonly T[],
): T | undefined =>
  value && (allowed as readonly string[]).includes(value) ? (value as T) : undefined;
const pick = <T extends string>(value: string | undefined, allowed: readonly T[], fallback: T): T =>
  oneOf(value, allowed) ?? fallback;

const PAGE_TITLES: Record<Page, string> = {
  "not-found": "Page not found",
  message: "Message",
  item: "Item",
  sessions: "Sessions",
  alerts: "Alerts",
  history: defaultCopy.history.title,
  customize: "Customize",
  library: "Library",
  operations: "Operations",
  assignments: defaultCopy.automations.workItems,
  approvals: "Approvals",
  "agent-network": "Agent Network",
  "agent-store": defaultCopy.agentStore.title,
  "agent-control": "Agent Controls",
  "action-policy": "Action Policies",
  audit: "Audit",
  usage: "Usage",
  you: "You",
  "agent-setup": "New Agent",
  "agent-create": "New Agent",
  notifications: "Notifications",
  new: "New",
  conversation: "Session",
  projects: "Projects",
  project: "Project",
  channel: "Channel",
  schedules: "Schedules",
  automations: "Automations",
  monitor: "Monitor",
  inbox: "Notifications",
  knowledge: "Knowledge",
  corpus: "Knowledge",
  context: "Knowledge",
  "knowledge-graph": defaultCopy.corpora.graph.workspaceTitle,
  agents: "Agents",
  agent: "Agent",
  files: "Files",
  connections: "Plugins",
  repositories: "Repositories",
  directory: "Directory",
  settings: "Settings",
};

/**
 * The pages titled as the sidebar names them, so a title follows the
 * workspace's own words for them (branding.copy).
 */
const NAVIGATION_TITLES: Partial<Record<Page, keyof typeof defaultCopy.navigation>> = {
  library: "library",
  operations: "operations",
  approvals: "approvals",
  "agent-network": "network",
  "agent-control": "controls",
  "action-policy": "policies",
  audit: "audit",
  usage: "usage",
  you: "you",
  notifications: "notifications",
  inbox: "notifications",
  projects: "projects",
  schedules: "schedules",
  agents: "agents",
  sessions: "sessions",
  alerts: "alerts",
  automations: "automations",
  files: "files",
  directory: "people",
};

function pageTitle(page: Page): string {
  const key = NAVIGATION_TITLES[page];
  const named = key ? defaultCopy.navigation[key] : undefined;
  return typeof named === "string" ? named : PAGE_TITLES[page];
}

/** A settings section by the name its page and the settings list both give it. */
export function settingsSectionTitle(section: SettingsSection): string {
  const nav = defaultCopy.navigation;
  switch (section) {
    case "profile":
    case "notifications":
    case "appearance":
    case "limits":
    case "memory":
      return nav[section];
    // The workspace's own section, under the Workspace group, keeps its first address.
    case "workspace":
      return nav.general;
    case "events":
      return defaultCopy.systemEvents.title;
    case "providers":
      return defaultCopy.modelProviders.title;
    case "setup":
      return defaultCopy.workspaceSetup.title;
    case "images":
      return defaultCopy.images.title;
    case "voice":
      return defaultCopy.voiceSettings.title;
    case "deletions":
      return defaultCopy.deletions.title;
    default:
      return nav.settings;
  }
}

/** The browser tab's title for a route: the place first, then the product, with the unread count in front. */
export function documentTitle(r: Route, unread = 0, product = "Humagen"): string {
  let place = pageTitle(r.page);
  const nav = defaultCopy.navigation;
  if (r.page === "monitor" && r.tab === "health") place = nav.health;
  // Skills is a sidebar place of its own, so its tab says Skills, not Library.
  else if (r.page === "library" && r.section === "skills") place = nav.skills;
  else if (r.page === "connections") place = r.scope === "apps" ? nav.apps : nav.plugins;
  else if (r.page === "settings") place = settingsSectionTitle(r.section);
  else if (r.page === "agent" && r.name) place = r.name;
  else if (r.page === "project") place = r.name === "" ? "Workspace" : r.name;
  else if (r.page === "corpus") place = r.name;
  else if (r.page === "context" && r.source) place = r.source;
  else if (r.page === "channel") place = `#${r.channel}`;
  else if (r.page === "repositories" && r.repo) place = r.repo;
  return `${unread > 0 ? `(${unread}) ` : ""}${place} - ${product}`;
}

/** The address of a route, path and query. */
export function href(r: Route): string {
  switch (r.page) {
    case "not-found":
      return r.path;
    case "sessions": {
      const q = new URLSearchParams();
      for (const key of ["q", "status", "agent", "project", "place", "item"] as const)
        if (r[key]) q.set(key, r[key]);
      return `/sessions${q.size ? `?${q}` : ""}`;
    }
    case "message":
      return `/messages/${enc(r.id)}`;
    case "item":
      return `/items/${enc(r.address)}`;
    case "alerts": {
      const q = new URLSearchParams();
      for (const key of [
        "state",
        "priority",
        "source",
        "alert",
        "message",
        "kind",
        "view",
      ] as const)
        if (r[key]) q.set(key, r[key]);
      if (r.mine === false) q.set("mine", "false");
      return `/alerts${r.tab ? `/${r.tab}` : ""}${q.size ? `?${q}` : ""}`;
    }
    case "history":
      return href({
        page: "sessions",
        q: r.q,
        status:
          r.status === "needs"
            ? "waiting"
            : r.status === "running"
              ? "working"
              : r.status === "failed"
                ? "failed"
                : undefined,
      });
    case "library": {
      if (r.section === "sources") return "/connections";
      if (r.section === "catalog")
        return `/connections/catalog${r.catalogQuery ? `?q=${enc(r.catalogQuery)}` : ""}`;
      const q = new URLSearchParams();
      if (r.scope) q.set("scope", r.scope);
      if (r.project !== undefined) q.set("project", r.project);
      if (r.owner !== undefined) q.set("owner", r.owner);
      if (r.skill) q.set("skill", r.skill);
      if (r.version && Number.isSafeInteger(r.version) && r.version > 0)
        q.set("version", String(r.version));
      if (r.file) q.set("file", r.file);
      if (r.catalogQuery) q.set("q", r.catalogQuery);
      if (r.libraryTab) q.set("tab", r.libraryTab);
      if (r.section === "skills" && r.proposal) q.set("proposal", r.proposal);
      if (r.section === "memory" && r.memoryView) q.set("view", r.memoryView);
      return `/library/${r.section}${q.size ? `?${q}` : ""}`;
    }
    case "operations":
      return r.section === "integrations" && r.selected
        ? `/operations/integrations/${enc(r.selected)}${r.tab ? `/${r.tab}` : ""}`
        : "/connections";
    case "assignments":
      return `${r.id ? `/assignments/${enc(r.id)}` : "/assignments"}${r.agent ? `?agent=${enc(r.agent)}` : ""}`;
    case "approvals": {
      const q = new URLSearchParams();
      if (r.agent) q.set("agent", r.agent);
      if (r.state === "answered") q.set("state", r.state);
      return q.size ? `/approvals?${q}` : "/approvals";
    }
    case "agent-network":
      return r.handoff
        ? `/agent-network/handoffs/${enc(r.handoff)}`
        : `/agent-network${r.agent ? `?agent=${enc(r.agent)}` : ""}`;
    case "agent-store":
      // A package's name has a slash of its own, kept as one in the path.
      return r.package ? `/agent-store/${r.package.split("/").map(enc).join("/")}` : "/agent-store";
    case "agent-control":
      return r.agent ? `/agents/${enc(r.agent)}/control` : "/agent-controls";
    case "agent-setup":
      return r.name ? `/agents/${enc(r.name)}/setup` : "/agents/new/setup";
    case "agent-create":
      return r.template ? `/agents/new/${enc(r.template)}` : "/agents/new";
    case "action-policy":
      return r.scope &&
        r.scope !== "workspace" &&
        !(r.scope === "project" && (!r.name || r.name === "~"))
        ? `/operations/policies/${r.scope}${r.name ? `/${enc(r.name)}` : ""}`
        : "/operations/policies";
    case "audit":
      return "/settings/audit";
    case "usage": {
      const q = new URLSearchParams();
      if (r.days && r.days !== 14) q.set("days", String(r.days));
      if (r.day) q.set("day", r.day);
      if (r.display === "table") q.set("display", "table");
      return `/settings/usage${q.size ? `?${q}` : ""}`;
    }
    case "you":
      return r.section === "connections"
        ? href({ page: "connections", provider: r.provider })
        : r.section === "notifications"
          ? "/settings/notifications"
          : r.section === "agents"
            ? "/agents"
            : "/settings/profile";
    case "new": {
      const q = new URLSearchParams();
      if (r.project !== undefined) q.set("project", r.project === "" ? "~" : r.project);
      if (r.channel) q.set("channel", r.channel);
      if (r.agent) q.set("agent", r.agent);
      if (r.ask) q.set("ask", r.ask);
      if (r.verify) {
        q.set("verifyFile", r.verify.file);
        q.set("verifyVersion", String(r.verify.version));
        if (r.verify.project) q.set("verifyProject", r.verify.project);
      }
      const query = q.toString();
      return query ? `/?${query}` : "/";
    }
    case "conversation": {
      const q = new URLSearchParams();
      const panels = {
        workspace: "files",
        context: "sources",
        activity: "steps",
        response: "activity",
        details: "details",
        overview: "sessions",
        people: "people",
        deliverables: "files",
      };
      if (r.panel) q.set("panel", panels[r.panel]);
      if (r.panel === "deliverables") q.set("legacy_panel", "deliverables");
      for (const key of [
        "message",
        "fork",
        "bringBack",
        "contextTab",
        "filter",
        "run",
        "step",
        "artifact",
        "artifactTab",
        "workspaceSection",
        "sandbox",
        "scratchpad",
        "memoryRun",
        "active",
        "compare",
        "file",
        "workspaceTab",
      ] as const)
        if (r[key]) q.set(key, r[key]);
      // A workbench tab is an address of Details alone, and Details is its default.
      if (r.panel === "details" && r.bench && r.bench !== "details") {
        q.set("bench", r.bench);
        if (r.benchRef) q.set("benchRef", r.benchRef);
      }
      if (r.share) q.set("share", "1");
      if (r.side) q.set("side", "1");
      if (r.showTools === false) q.set("tools", "0");
      if (r.tabs?.length) q.set("tabs", r.tabs.map(encodeURIComponent).join(","));
      if (r.expanded) q.set("full", "1");
      if (r.split) q.set("split", "1");
      if (r.slide) q.set("slide", String(r.slide));
      return `/messages/${enc(r.id)}${q.size ? `?${q}` : ""}`;
    }
    case "projects": {
      const q = new URLSearchParams();
      if (r.q) q.set("q", r.q);
      if (r.kind) q.set("kind", r.kind);
      if (r.sort) q.set("sort", r.sort);
      const query = q.toString();
      return query ? `/projects?${query}` : "/projects";
    }
    case "project": {
      // Names never hold "/", so nesting lives in the tree, never in the path.
      const base = `/projects/${r.name === "" ? "~" : enc(r.name)}`;
      if (r.fork) return `${base}/fork`;
      return r.sheet ? `${base}?sheet=${r.sheet}` : base;
    }
    case "channel":
      return href({ page: "sessions", project: r.project });
    case "automations":
      if (r.view === "housekeeping")
        return r.job ? `/automations/housekeeping/${enc(r.job)}` : "/automations/housekeeping";
      return r.view ? "/automations/examples" : "/automations";
    case "schedules":
      return r.name ? `/schedules/${enc(r.name)}` : "/schedules";
    case "monitor":
      return r.tab === "rules"
        ? "/alerts/watching"
        : r.tab === "health"
          ? "/settings/health"
          : "/sessions";
    case "notifications":
    case "inbox":
      // The mailbox is Alerts > Updates; an alert's link stays on Alerts.
      return href(
        r.alert
          ? { page: "alerts", alert: r.alert }
          : { page: "alerts", tab: "updates", message: r.message, kind: r.kind, view: r.view },
      );
    // Knowledge is a kind in the one list of files, deliverables and corpora.
    case "knowledge":
      return href({ page: "files", kind: "knowledge" });
    case "corpus":
      if (r.tab === "search")
        return `/knowledge/${enc(r.name)}/search${r.q ? `?q=${enc(r.q)}` : ""}`;
      return r.tab === "sources"
        ? `/knowledge/${enc(r.name)}`
        : `/knowledge/${enc(r.name)}/${r.tab}`;
    // Its own first segment: under `/knowledge/` it would take a corpus's name.
    case "knowledge-graph":
      return "/knowledge-graph";
    case "context": {
      if (!r.source)
        return r.corpus
          ? `/knowledge/${enc(r.corpus)}`
          : href({ page: "files", kind: "knowledge" });
      const tab = !r.tab || r.tab === "documents" ? "" : `/${r.tab}`;
      // A source opened from a corpus sits under it; one opened elsewhere keeps its own address.
      return r.corpus
        ? `/knowledge/${enc(r.corpus)}/sources/${enc(r.source)}${tab}`
        : `/connections/sources/${enc(r.source)}${tab}`;
    }
    case "agents":
      return r.state ? `/agents?state=${enc(r.state)}` : "/agents";
    case "agent": {
      const base = r.name === null ? "/agents/new" : `/agents/${enc(r.name)}`;
      return r.tab === (r.name === null ? "prompt" : "home") ? base : `${base}/${r.tab}`;
    }
    case "files": {
      // Connected Sources held no files: it opens where connections live.
      if (r.tab === "sources") return href({ page: "connections" });
      const params = new URLSearchParams();
      const where = r.where ?? tabWhere(r.tab);
      const by = r.by ?? (r.tab === "deliverables" ? "agents" : undefined);
      if (r.q) params.set("q", r.q);
      if (where) params.set("where", where);
      if (where === "project" && r.project) params.set("project", r.project);
      if (by) params.set("by", by);
      if (r.kind) params.set("kind", r.kind);
      if (r.file) params.set("file", r.file);
      if (r.artifact) params.set("artifact", r.artifact);
      return params.size ? `/files?${params}` : "/files";
    }
    case "customize":
      if (r.section === "skills") return href({ ...r, page: "library", section: "skills" });
      if (r.section === "agents") return "/agents";
      return href({ page: "connections", provider: r.section === "tools" ? "other" : r.provider });
    case "connections": {
      const base = r.scope === "apps" ? "/settings/apps" : "/settings/plugins";
      return r.provider ? `${base}/${enc(r.provider)}` : base;
    }
    case "repositories": {
      const base = `/settings/apps/github/${enc(r.client)}/repositories`;
      const [owner, name] = (r.repo ?? "").split("/");
      return owner && name ? `${base}/${enc(owner)}/${enc(name)}` : base;
    }
    case "directory":
      return r.tab === "agents"
        ? "/agents"
        : r.tab === "projects"
          ? "/projects"
          : r.view === "waiting"
            ? "/settings/people/waiting"
            : "/settings/people";
    case "settings": {
      if (r.section === "connections") return "/settings/plugins";
      if (r.section === "limits" && r.draft) return `/settings/limits?draft=${r.draft}`;
      if (r.section === "setup" && r.step) return `/settings/setup/${r.step}`;
      if (r.section === "events" && r.event) return `/settings/events/${enc(r.event)}`;
      return `/settings/${r.section}`;
    }
  }
}

/** The old inbox's addresses: an alert opens on Alerts, anything else on Alerts > Updates. */
function inboxAt(q: URLSearchParams): Route {
  const alert = queryText(q, "alert", 512);
  return alert
    ? { page: "alerts", alert }
    : {
        page: "alerts",
        tab: "updates",
        message: queryText(q, "message", 512),
        kind: kindParam(q.get("kind")),
        view: oneOf(q.get("view"), NOTIFICATION_VIEWS),
      };
}

/** Links from before pages had paths: `/?view=agents`, `/?view=alerts&alert=…`. */
function legacy(q: URLSearchParams): Route | null {
  const v = q.get("view");
  if (!v) return q.has("message") ? inboxAt(q) : null;
  switch (v) {
    case "home":
    case "chat":
    case "runs":
      return { page: "new" };
    // An emailed link to a message (`?view=inbox&message=`) opens it in Updates.
    case "inbox":
      return inboxAt(q);
    case "projects":
    case "schedules":
    case "agents":
      return { page: v };
    case "knowledge":
    case "context":
      return { page: "files", kind: "knowledge" };
    case "storage":
      return { page: "files", tab: "deliverables", artifact: queryText(q, "artifact", 160) };
    case "evals":
      return { page: "agents" };
    case "analytics":
    case "monitor":
      return { page: "monitor", tab: "overview" };
    // What fired belongs in the inbox; an alert's link opens the message it raised.
    case "alerts":
      return {
        page: "alerts",
        alert: q.get("alert") ?? undefined,
      };
    case "connections":
    case "limits":
      return { page: "settings", section: v };
    case "access":
      return { page: "settings", section: "profile" };
    case "settings":
      return { page: "settings", section: "profile" };
    default:
      return null;
  }
}

/** The route an address names. Unknown addresses keep an explicit missing-page state. */
export function parse(pathname: string, search = ""): Route {
  // An absent selection is left out, so two routes to one place are equal.
  return Object.fromEntries(
    Object.entries(
      (() => {
        const route = read(pathname, search);
        const url = new URL(href(route), "http://localhost");
        return read(url.pathname, url.search);
      })(),
    ).filter(([, v]) => v !== undefined),
  ) as Route;
}

/** A run's id: `r` and 32 hex digits. */
const RUN_ID = /^r[0-9a-f]{32}$/;

function queryText(q: URLSearchParams, key: string, max: number): string | undefined {
  const value = q.get(key);
  // biome-ignore lint/suspicious/noControlCharactersInRegex: a NUL in a query value is refused on purpose
  return value !== null && value.length <= max && !/[\u0000\r\n]/.test(value) ? value : undefined;
}

/** The workbench tab an address names, and its selection: read for Details only. */
function benchOf(
  panel: ConversationPanel | undefined,
  q: URLSearchParams,
): Pick<ConversationView, "bench" | "benchRef"> {
  const bench = panel === "details" ? oneOf(q.get("bench"), WORKBENCH_TAB_IDS) : undefined;
  if (!bench || bench === "details") return {};
  const benchRef = queryText(q, "benchRef", MAX_BENCH_REF);
  return benchRef ? { bench, benchRef } : { bench };
}

function read(pathname: string, search: string): Route {
  const q = new URLSearchParams(search);
  const parts = pathname.split("/").filter(Boolean).map(dec);
  const [head, a, b, c] = parts;
  // Every message has one address, a session's root included: `/messages/<id>`.
  // A run's id (`r` and 32 hex digits) opens that message on its own; any other
  // id is a session's root. `/sessions/<id>` links from before still open it.
  if (head === "messages") {
    if (!a) return { page: "sessions" };
    if (RUN_ID.test(a) && !b) return { page: "message", id: a };
    return read(`/sessions/${parts.slice(1).map(enc).join("/")}`, search);
  }
  switch (head) {
    case "sessions": {
      if (!a)
        return {
          page: "sessions",
          status: oneOf(q.get("status"), [
            "working",
            "waiting",
            "done",
            "failed",
            "stopped",
            "needs",
          ] as const),
          agent: queryText(q, "agent", 200),
          project: queryText(q, "project", 200),
          q: queryText(q, "q", 200),
          place: oneOf(q.get("place"), SESSION_PLACES),
          item: queryText(q, "item", 2048),
        };
      if (b) return read(`/conversations/${enc(a)}/${parts.slice(2).map(enc).join("/")}`, search);
      const panels: Record<string, ConversationPanel> = {
        files: "workspace",
        sources: "context",
        steps: "activity",
        sessions: "overview",
        people: "people",
        workspace: "workspace",
        context: "context",
        activity: "response",
        details: "details",
        overview: "overview",
        deliverables: "deliverables",
      };
      const slide = Number(q.get("slide"));
      return {
        page: "conversation",
        id: a,
        panel:
          q.get("legacy_panel") === "deliverables" ? "deliverables" : panels[q.get("panel") ?? ""],
        message: queryText(q, "message", 512),
        fork: queryText(q, "fork", 512),
        bringBack: queryText(q, "bringBack", 512),
        share: q.get("share") === "1" || undefined,
        side: q.has("side") || undefined,
        contextTab: oneOf(q.get("contextTab"), ["sources", "instructions"] as const),
        filter: oneOf(q.get("filter"), ["all", "handoffs", "tools", "decisions"] as const),
        showTools: q.get("tools") === "0" ? false : undefined,
        run: queryText(q, "run", 512),
        step: queryText(q, "step", 512),
        artifact: queryText(q, "artifact", 512),
        artifactTab: oneOf(q.get("artifactTab"), ARTIFACT_TABS),
        workspaceSection: oneOf(q.get("workspaceSection"), WORKSPACE_SECTIONS),
        sandbox: queryText(q, "sandbox", 512),
        scratchpad: queryText(q, "scratchpad", 512),
        memoryRun: queryText(q, "memoryRun", 512),
        tabs: q.get("tabs")?.split(",").map(dec),
        active: queryText(q, "active", 512),
        compare: queryText(q, "compare", 512),
        file: queryText(q, "file", 4096),
        expanded: q.get("full") === "1" || undefined,
        split: q.get("split") === "1" || undefined,
        workspaceTab: oneOf(q.get("workspaceTab"), ["edit", "preview", "changes"] as const),
        slide: Number.isInteger(slide) && slide >= 1 && slide <= 80 ? slide : undefined,
        ...benchOf(panels[q.get("panel") ?? ""], q),
      };
    }
    case "history":
    case "pull-requests":
      return {
        page: "sessions",
        q: queryText(q, "q", 200),
        status:
          q.get("status") === "needs"
            ? "waiting"
            : q.get("status") === "running"
              ? "working"
              : q.get("status") === "failed"
                ? "failed"
                : undefined,
      };
    case "notifications":
      return inboxAt(q);
    case "library":
      if (a === "deliverables")
        return { page: "files", tab: "deliverables", artifact: queryText(q, "artifact", 160) };
      return {
        file: queryText(q, "file", 256),
        catalogQuery: queryText(q, "q", 1000),
        libraryTab: oneOf(q.get("tab"), ["overview", "contents", "versions"] as const),
        memoryView: a === "memory" ? oneOf(q.get("view"), ["files"] as const) : undefined,
        page: "library",
        section: pick(a, ["sources", "catalog", "skills", "memory"] as const, "sources"),
        scope: oneOf(q.get("scope"), ["personal", "workspace", "project", "agent"] as const),
        project: queryText(q, "project", 63),
        owner: queryText(q, "owner", 512),
        skill: queryText(q, "skill", 160),
        proposal: a === "skills" ? queryText(q, "proposal", 64) : undefined,
        version:
          Number.isSafeInteger(Number(q.get("version"))) && Number(q.get("version")) > 0
            ? Number(q.get("version"))
            : undefined,
      };
    case "operations":
      if (a === "audit") return { page: "audit" };
      if (a === "usage") {
        const days = Number(q.get("days"));
        const day = q.get("day");
        const validDay =
          day &&
          /^\d{4}-\d{2}-\d{2}$/.test(day) &&
          !Number.isNaN(Date.parse(`${day}T00:00:00Z`)) &&
          new Date(`${day}T00:00:00Z`).toISOString().slice(0, 10) === day;
        return {
          page: "usage",
          days: days === 7 || days === 30 ? days : 14,
          day: validDay ? day : undefined,
          display: q.get("display") === "table" ? "table" : "chart",
        };
      }
      if (a === "policies")
        return {
          page: "action-policy",
          scope: oneOf(b, ["workspace", "agent", "project", "personal"] as const),
          name: parts[3],
        };
      return {
        page: "operations",
        section: a === "integrations" ? "integrations" : "context",
        selected: b,
        tab:
          a === "integrations" && b
            ? oneOf(c, ["connect", "resources", "links", "access", "events", "actions"] as const)
            : undefined,
      };
    // Work Items opens from Automations, and the network opens from an agent's handoffs.
    case "assignments":
      return { page: "assignments", id: a, agent: queryText(q, "agent", 200) || undefined };
    case "approvals":
      return {
        page: "approvals",
        agent: queryText(q, "agent", 200) || undefined,
        state: q.get("state") === "answered" ? "answered" : undefined,
      };
    case "agent-network":
      return a === "handoffs" && b
        ? { page: "agent-network", handoff: b }
        : { page: "agent-network", agent: queryText(q, "agent", 200) || undefined };
    case "agent-store": {
      const name = parts.slice(1).join("/");
      return { page: "agent-store", package: name && name.length <= 200 ? name : undefined };
    }
    case "agent-controls":
      return { page: "agent-control" };
    case "agent-models":
      // Shared model chains are gone; every agent sets its own.
      return { page: "agents" };
    case "you":
      return {
        page: "you",
        section: pick(
          a,
          ["profile", "notifications", "privacy", "agents", "connections"] as const,
          "profile",
        ),
        provider: a === "connections" ? b : undefined,
      };
    case undefined: {
      const file = queryText(q, "verifyFile", 512);
      const version = Number(q.get("verifyVersion"));
      return (
        legacy(q) ?? {
          page: "new",
          project: q.get("project") === "~" ? "" : (q.get("project") ?? undefined),
          channel: q.get("channel") ?? undefined,
          agent: q.get("agent") ?? undefined,
          ask: q.get("ask") ?? undefined,
          verify:
            file && Number.isSafeInteger(version) && version > 0
              ? {
                  file,
                  version,
                  ...(q.get("verifyProject") ? { project: q.get("verifyProject")! } : {}),
                }
              : undefined,
        }
      );
    }
    // Conversations were called tasks; their old addresses open them.
    case "conversations":
    case "tasks":
      if (!a) return { page: "new" };
      if (b === "fork" && c) return { page: "conversation", id: a, fork: c };
      if (b === "bring-back" && c) return { page: "conversation", id: a, bringBack: c };
      if (b === "share") return { page: "conversation", id: a, share: true };
      if (oneOf(b, CONVERSATION_PANELS)) {
        const slide = Number(q.get("slide"));
        return {
          page: "conversation",
          id: a,
          panel: b as ConversationPanel,
          ...(b === "workspace"
            ? {
                workspaceSection:
                  parts[3] === "files" ? undefined : oneOf(parts[3], WORKSPACE_SECTIONS),
                sandbox: parts[3] === "sandboxes" ? parts[4] : undefined,
                scratchpad: parts[3] === "scratchpads" ? parts[4] : undefined,
                memoryRun: parts[3] === "memories" ? parts[4] : undefined,
                tabs: q.get("tabs")
                  ? (q.get("tabs") as string).split(",").flatMap((t) => {
                      try {
                        return t ? [decodeURIComponent(t)] : [];
                      } catch {
                        return [];
                      }
                    })
                  : undefined,
                active: q.get("active") || undefined,
                expanded: q.get("full") === "1" || undefined,
                split: q.get("split") === "1" || undefined,
                compare: q.get("compare") || undefined,
                artifactTab: oneOf(q.get("artifact_tab"), ARTIFACT_TABS),
                slide: Number.isInteger(slide) && slide >= 1 && slide <= 80 ? slide : undefined,
                file: q.get("file") || undefined,
                workspaceTab: oneOf(q.get("tab"), ["edit", "preview", "changes"] as const),
              }
            : {}),
          ...(b === "context" && parts[3] === "instructions"
            ? { contextTab: "instructions" as const }
            : {}),
          ...benchOf(b as ConversationPanel, q),
          ...(b === "details" && q.get("full") === "1" ? { expanded: true } : {}),
          ...(b === "activity"
            ? {
                run: parts[3],
                step: queryText(q, "step", 512),
                filter: oneOf(q.get("filter"), ["all", "handoffs", "tools", "decisions"] as const),
                showTools: q.get("tools") === "0" ? false : undefined,
              }
            : {}),
          ...(b === "deliverables" && parts[3]
            ? {
                artifact: parts[3],
                artifactTab: oneOf(parts[4], ARTIFACT_TABS),
                compare: q.get("compare") || undefined,
                slide: Number.isInteger(slide) && slide >= 1 && slide <= 80 ? slide : undefined,
              }
            : {}),
        };
      }
      return { page: "conversation", id: a, message: q.get("message") || undefined };
    case "items":
      // An address holds slashes, so it is one encoded segment; a raw one is joined back.
      return a ? { page: "item", address: parts.slice(1).join("/") } : { page: "sessions" };
    case "projects": {
      if (!a)
        return {
          page: "projects",
          q: q.get("q") || undefined,
          kind: kindParam(q.get("kind")),
          sort: oneOf(q.get("sort"), PROJECT_SORTS),
        };
      // A project is one page. Its old tabs (context, agents, people, limits,
      // inbox, overview, schedules, history) and its old channel pages open it.
      if (b === "fork") return { page: "project", name: a === "~" ? "" : a, fork: true };
      return {
        page: "project",
        name: a === "~" ? "" : a,
        sheet: q.get("sheet") === "scheduled" ? ("scheduled" as const) : undefined,
      };
    }
    // Automations was called Scheduled for a while, and had a Background tab:
    // both old addresses open the list. A schedule without a name is the list.
    case "scheduled":
      return { page: "automations" };
    case "automations":
      if (a === "housekeeping")
        return b
          ? { page: "automations", view: "housekeeping", job: dec(b) }
          : { page: "automations", view: "housekeeping" };
      return a === "examples" ? { page: "automations", view: "examples" } : { page: "automations" };
    case "schedules":
      return a ? { page: "schedules", name: a } : { page: "automations" };
    case "monitor":
      return { page: "monitor", tab: pick(a, MONITOR_TABS, "overview") };
    case "alerts":
      if (a === "updates")
        return {
          page: "alerts",
          tab: "updates",
          message: queryText(q, "message", 512),
          kind: kindParam(q.get("kind")),
          view: oneOf(q.get("view"), NOTIFICATION_VIEWS),
        };
      return {
        page: "alerts",
        tab: a === "watching" || a === "rules" ? "watching" : undefined,
        state: oneOf(q.get("state"), ["open", "snoozed", "resolved"] as const),
        priority: oneOf(q.get("priority"), ["urgent", "normal", "low"] as const),
        mine: q.get("mine") === "false" ? false : undefined,
        source: queryText(q, "source", 200),
        alert: queryText(q, "alert", 512),
      };
    case "inbox":
      return inboxAt(q);
    // Knowledge lists corpora, and a corpus is `/knowledge/{corpus}`. Knowledge
    // was called Context: `/context/{source}` and the old
    // `/knowledge/{source}/{tab}` still open the source.
    case "context":
      return a
        ? { page: "context", source: a, tab: pick(b, SOURCE_TABS, "documents") }
        : { page: "files", kind: "knowledge" };
    case "knowledge-graph":
      return { page: "knowledge-graph" };
    case "knowledge": {
      // The list of corpora is Knowledge among files and deliverables.
      if (!a) return { page: "files", kind: "knowledge" };
      if (b === "sources" && c)
        return {
          page: "context",
          corpus: a,
          source: c,
          tab: pick(parts[4], SOURCE_TABS, "documents"),
        };
      // A corpus's own tabs come first: an old `/knowledge/{source}/search`
      // opens a corpus, which opens the source when no corpus has that name.
      const tab = oneOf(b, CORPUS_TABS);
      if (!tab && oneOf(b, SOURCE_TABS)) return { page: "context", source: a, tab: b as SourceTab };
      return {
        page: "corpus",
        name: a,
        tab: tab ?? "sources",
        q: tab === "search" ? queryText(q, "q", 1000) : undefined,
      };
    }
    case "agents":
      if (b === "setup") return { page: "agent-setup", name: a === "new" ? undefined : a };
      // A new agent starts from its goal, then is given its look.
      if (a === "new") return { page: "agent-create", template: b || undefined };
      if (b === "control") return { page: "agent-control", agent: a };
      if (!a) return { page: "agents", state: queryText(q, "state", 80) };
      return {
        page: "agent",
        name: a === "new" ? null : a,
        // An agent opens on its home; a new one, which has none yet, on its prompt.
        tab: a === "new" ? "prompt" : pick(b === "knowledge" ? "context" : b, AGENT_TABS, "home"),
      };
    case "files": {
      // Files had tabs. Each older one opens the filter it became, and
      // Connected Sources, which held no files, opens where connections live.
      const tab = q.get("tab");
      if (tab === "sources") return { page: "connections" };
      const where = oneOf(q.get("where") ?? tabWhere(tab), FILES_WHERE);
      return {
        page: "files",
        q: queryText(q, "q", 200) || undefined,
        where,
        project: where === "project" ? queryText(q, "project", 200) : undefined,
        by: queryText(q, "by", 200) ?? (tab === "deliverables" ? "agents" : undefined),
        kind: queryText(q, "kind", 40),
        artifact: queryText(q, "artifact", 160),
        file: q.get("file") ?? undefined,
      };
    }
    case "artifacts":
      return { page: "files", tab: "deliverables", artifact: a ?? queryText(q, "artifact", 160) };
    case "customize":
      if (a === "skills")
        return {
          ...(parse("/library/skills", search) as Extract<Route, { page: "library" }>),
          page: "customize",
          section: "skills",
        };
      return {
        page: "customize",
        section: pick(a, ["agents", "skills", "connections", "tools"] as const, "agents"),
        provider: q.get("provider") || undefined,
      };
    case "connections":
      if (a === "sources" && b)
        return { page: "context", source: b, tab: pick(c, SOURCE_TABS, "documents") };
      if (a === "catalog")
        return { page: "library", section: "catalog", catalogQuery: queryText(q, "q", 1000) };
      return { page: "connections", provider: a };
    case "directory":
      // People is the directory; agents and projects have pages of their own.
      if (a === "agents") return { page: "agents" };
      if (a === "projects") return { page: "projects" };
      return { page: "directory", tab: "people" };
    case "settings":
      // Settings opens on its first section; the list is beside it, or a picker above it on a phone.
      if (!a) return { page: "settings", section: "profile" };
      if (a === "people")
        return { page: "directory", tab: "people", view: b === "waiting" ? "waiting" : undefined };
      if (a === "limits")
        return {
          page: "settings",
          section: "limits",
          draft: oneOf(q.get("draft"), ["spend"] as const),
        };
      if (a === "setup") return { page: "settings", section: "setup", step: oneOf(b, SETUP_STEPS) };
      if (a === "events")
        return b
          ? { page: "settings", section: "events", event: dec(b) }
          : { page: "settings", section: "events" };
      if (a === "workspace" && b === "assignments") return { page: "settings", section: "events" };
      // Plugins is a section of Settings' You group, with a path of its own. It was Connections.
      if (a === "plugins" || a === "connections") return { page: "connections", provider: b };
      // Apps are the workspace's installs, in Settings' Workspace group.
      if (a === "apps" && b === "github" && c && parts[4] === "repositories")
        return {
          page: "repositories",
          client: c,
          repo: parts[5] && parts[6] ? `${parts[5]}/${parts[6]}` : undefined,
        };
      if (a === "apps") return { page: "connections", provider: b, scope: "apps" };
      if (a === "health") return { page: "monitor", tab: "health" };
      if (a === "audit" || a === "read-audit") return { page: "audit" };
      if (a === "usage") return read("/operations/usage", search);
      // Models are chosen per agent now; an old link lands on the agents.
      if (a === "models") return { page: "agents" };
      // Routing has only its model left, which sits with the model providers.
      if (a === "routing") return { page: "settings", section: "providers" };
      return {
        page: "settings",
        section: pick(a, SETTINGS_SECTIONS, "profile"),
      };
    default:
      return { page: "not-found", path: `/${parts.map(enc).join("/")}` };
  }
}

/** Whether two routes name the same address. */
export const same = (x: Route, y: Route) => href(x) === href(y);

/**
 * The route on screen and a way to go elsewhere. Going somewhere adds a history
 * entry unless `replace` is set; back and forward move between them.
 */
/**
 * Which screen a route draws: its page and the one thing the page is about.
 * Going to another screen is drawn as a transition; a tab, a filter or a
 * selection on the same screen changes in place.
 */
export function screenOf(r: Route): string {
  switch (r.page) {
    case "conversation":
      return `conversation:${r.id}`;
    case "project":
      return `project:${r.name}`;
    case "corpus":
      return `corpus:${r.name}`;
    case "channel":
      return `channel:${r.project}/${r.channel}`;
    case "agent":
    case "agent-setup":
      return `${r.page}:${r.name ?? ""}`;
    case "agent-create":
      return "agent-create";
    case "agent-control":
      return `agent-control:${r.agent ?? ""}`;
    case "action-policy":
      return `action-policy:${r.scope ?? ""}:${r.name ?? ""}`;
    case "settings":
      return `settings:${r.section}`;
    case "library":
    case "operations":
    case "you":
      return `${r.page}:${r.section}`;
    case "inbox":
      return "notifications";
    default:
      return r.page;
  }
}

export function useRoute(): [Route, (next: Route, opts?: { replace?: boolean }) => void] {
  const [route, setRoute] = useState<Route>(() =>
    parse(window.location.pathname, window.location.search),
  );
  // The route on view, read by `go` without making it change on every route.
  const shown = useRef(route);
  shown.current = route;
  // A change of screen is a transition; anything on the same screen, or put in
  // place of the address (typing in a filter), is applied at once. The address
  // changes in the same step as the screen, so the two always agree.
  const show = useCallback((next: Route, transition: boolean, address?: () => void) => {
    if (screenOf(next) !== screenOf(shown.current)) {
      const leaving = new CustomEvent("humagen:before-navigate", {
        cancelable: true,
        detail: { from: shown.current, to: next },
      });
      if (!window.dispatchEvent(leaving)) {
        // Back/Forward already changed the address before popstate was sent.
        if (!address) window.history.replaceState(null, "", href(shown.current));
        return;
      }
    }
    const apply = () => {
      address?.();
      shown.current = next;
      setRoute(next);
    };
    if (transition && screenOf(next) !== screenOf(shown.current)) swap(apply);
    else apply();
  }, []);
  useEffect(() => {
    const back = () => show(parse(window.location.pathname, window.location.search), true);
    window.addEventListener("popstate", back);
    // An old `?view=` link is rewritten to the page's own address.
    const canonical = href(parse(window.location.pathname, window.location.search));
    if (
      window.location.pathname !== "/connections/callback" &&
      canonical !== window.location.pathname + window.location.search
    ) {
      try {
        window.history.replaceState(null, "", canonical);
      } catch {
        // The address just does not follow.
      }
    }
    return () => window.removeEventListener("popstate", back);
  }, [show]);
  const go = useCallback(
    (next: Route, opts?: { replace?: boolean }) => {
      const to = href(next);
      const url = new URL(to, window.location.origin);
      show(parse(url.pathname, url.search), !opts?.replace, () => {
        try {
          if (to !== window.location.pathname + window.location.search) {
            if (opts?.replace) window.history.replaceState(null, "", to);
            else window.history.pushState(null, "", to);
          }
        } catch {
          // The address just does not follow.
        }
      });
      window.scrollTo?.(0, 0);
    },
    [show],
  );
  return [route, go];
}
