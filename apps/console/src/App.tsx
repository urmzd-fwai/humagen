import { defaultCopy } from "@humagen/components";
import { BellIcon, BotIcon, PlugIcon, ShieldIcon, UserIcon } from "@humagen/renderweb";
import { Toaster } from "@humagen/renderweb/ui/sonner";
import {
  type ContextType,
  type ReactNode,
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import type { Run } from "./adapter.ts";
import { agentHuePath, configureAgentHues, setAgentLooks } from "./agentHues.ts";
import { keepCrew } from "./agentJobs.ts";
import { drawAgentLooks } from "./agentLooks.ts";
import {
  type Alert,
  type AlertRule,
  ApiError,
  api,
  type Branding,
  type Me,
  type Preferences,
  type ProjectView,
  type Revision,
  runStateTypes,
  type Source,
  type SuiteView,
  type Summary,
  subscribe,
  type ThreadSummary,
  type Settings as Workspace,
} from "./api.ts";
import { dismissBoot } from "./boot.ts";
import { accentAttribute, agentShown, brandCopy, servedBranding } from "./branding.ts";
import { useBrowserNotifications, useBrowserZone } from "./browserReach.ts";
import { Chat } from "./Chat.tsx";
import { CONNECT_PERMISSION } from "./connections.ts";
import { signInAddress } from "./consentReturn.ts";
import { clearDrafts, setDraftOwner } from "./drafts.ts";
import { forgetEarly } from "./early.ts";
import { coordinatorSuggestions } from "./HomePage.tsx";
import type { Source as About } from "./mail.ts";
import { SharedMarks, useMarks } from "./marks.ts";
import { notificationNews, useNotifications } from "./notificationDelivery.ts";
import {
  ActionPolicies,
  AgentBuilderStart,
  AgentControls,
  AgentCreate,
  AgentDetail,
  AgentNetwork,
  AgentOperations,
  AgentStore,
  Agents,
  AlertsPage,
  Approvals,
  Assignments,
  Audit,
  Automations,
  Catalog,
  Connections,
  ContextHealth,
  CorpusPage,
  DirectoryPage,
  FilesPage,
  ForkProject,
  GitHubRepositories,
  Health,
  Integrations,
  ItemPage,
  Knowledge,
  KnowledgePage,
  MemoryLibrary,
  MessageFocus,
  Monitor,
  NotificationsPage,
  PersonalPreferences,
  ProjectPage,
  ProjectsPage,
  preloadLink,
  preloadRoute,
  preloadWhenIdle,
  QuickSwitcher,
  SessionsPage,
  Settings,
  SettingsFrame,
  ShortcutHelp,
  SkillsLibrary,
  Splash,
  Usage,
  WorkspaceGraph,
  YourConnections,
} from "./pages.ts";
import { usePreferences } from "./preferences.ts";
import { knowReadiness } from "./readiness.ts";
import {
  type AgentTab,
  documentTitle,
  href,
  kindParam,
  type NotificationView,
  parse,
  type Route,
  type SettingsSection,
  useRoute,
} from "./route.ts";
import {
  countedProjects,
  MAX_BY_ID,
  MAX_PROJECTS,
  mergeRuns,
  mergeThreads,
  Pending,
  type SessionNews,
  threadsOf,
} from "./runNews.ts";
import { HomeStarted, useSessionAttention } from "./SessionCenter.tsx";
import { DrawerButton, PhoneBarActions, Sidebar, useEdgeSwipe } from "./Sidebar.tsx";
import { setupLeft } from "./settingsLinks.tsx";
import { type ShellList, shellLists } from "./shellLists.ts";
import { globalShortcut } from "./shortcuts.ts";
import {
  DRAWER_BELOW,
  SESSION_RAIL_BELOW,
  SIDEBAR_KEY,
  sidebarStartsOpen,
} from "./sidebarState.ts";
import { syncThemeColor } from "./standalone.ts";
import { preloadSignOutIntro, SignedOut, TitleCard } from "./TitleCard.tsx";
import { arrive, FIRST_HOLD_MS, settled } from "./transition.ts";
import {
  type AgentProfile,
  AgentProfiles,
  button,
  Page,
  PageChrome,
  Presence,
  Problem,
  primary,
  SkeletonRows,
  setAgentHues,
} from "./ui.tsx";
import { defaultUsageView } from "./usageView.ts";
import { WorkspaceTabs } from "./WorkspaceTabs.tsx";
import { useWaitingApprovals } from "./waitingApprovals.ts";
import { hubTabs, settingsPageLabel, workspaceHub } from "./workspace-navigation.ts";
import { useBrandingStyle } from "./workspaceBranding.ts";

// Every agent mark draws the look its agent chose.
drawAgentLooks();

type Session =
  | { state: "loading" }
  // branding is the workspace's, when the person was signed in to one.
  // markless: the workspace had a logo of its own that cannot be drawn signed out.
  | { state: "signed-out"; problem?: string; markless?: boolean }
  | { state: "error"; message: string }
  | { state: "ready"; me: Me; branding: Branding };

/** Where sign-in starts, coming back to this page after. */
function signInUrl(): string {
  return signInAddress(window.location);
}

export function App({
  preloaded = null,
  problem,
}: {
  preloaded?: Branding | null;
  /** Why the last sign-in did not finish (signInProblem.ts): shown on the sign-in card. */
  problem?: string;
} = {}) {
  const [session, setSession] = useState<Session>({ state: "loading" });

  useEffect(() => {
    api
      .me()
      // A caller with no permission at all is sent null, not an empty list.
      .then((me) => {
        knowReadiness(me);
        const huePath = agentHuePath(me.permissions ?? []);
        configureAgentHues(huePath ? (names) => api.agentHues(names, huePath) : undefined);
        // The workspace's branding is read before the console draws, so its
        // text is in place from the first frame and one brand never flashes
        // in for another.
        // Read before the console's modules loaded (main.tsx), or now: before
        // the console draws, so one brand never flashes in for another.
        const read = preloaded
          ? Promise.resolve(preloaded)
          : api
              .branding()
              .catch(() => servedBranding())
              .then((branding) => {
                brandCopy(defaultCopy, branding);
                return branding;
              });
        // A person with no role sees Splash, whose code is read first, so the
        // first paint's mark hands over to it with nothing between. If it
        // cannot be read, the page's own failure shows instead.
        const card = noRole(me) ? Splash.preload().catch(() => {}) : Promise.resolve();
        return Promise.all([read, card]).then(([branding]) => {
          setDraftOwner(me.principal);
          setSession({
            state: "ready",
            me: { ...me, permissions: me.permissions ?? [] },
            branding,
          });
        });
      })
      .catch((e) => {
        if (e instanceof ApiError && e.status === 401) {
          // Let a signed-out visitor choose when to go to the identity provider.
          clearDrafts();
          setSession({ state: "signed-out", problem });
          return;
        }
        setSession({ state: "error", message: defaultCopy.splash.unreachable });
      });
  }, [preloaded, problem]);

  // Humagen's mark from the first paint (boot.ts) stays until there is a
  // screen to show, and goes on every one: the console, a title card, the
  // platform not reachable, or a page whose code could not be read.
  useEffect(() => {
    if (session.state !== "loading") dismissBoot(document);
  }, [session.state]);

  if (session.state === "loading") return <ShellLoading />;
  if (session.state === "error") {
    // A logo the browser still holds is drawn; one that cannot be read from a
    // platform that is not reachable leaves its place empty (BrandMark), and
    // Humagen's mark is never drawn in its stead.
    return (
      <TitleCard branding={preloaded ?? servedBranding()} line={session.message}>
        <button type="button" className={primary} onClick={() => window.location.reload()}>
          {defaultCopy.splash.tryAgain}
        </button>
      </TitleCard>
    );
  }
  if (session.state === "signed-out") {
    return (
      <SignedOut
        branding={servedBranding()}
        signIn={signInUrl()}
        line={session.problem}
        markless={session.markless}
      />
    );
  }
  const branding = session.branding;
  const signOut = () => {
    preloadSignOutIntro(branding);
    void api.logout().then(signedOut, signedOut);
  };
  const signedOut = () => {
    clearDrafts();
    configureAgentHues(undefined);
    setSession({ state: "signed-out", markless: Boolean(branding.logo) && !servedBranding().logo });
  };
  // Signed in, and no rule grants a role: there is no console to show.
  if (noRole(session.me)) return <Splash branding={session.branding} onSignOut={signOut} />;
  return (
    <>
      <Console me={session.me} branding={session.branding} onSignOut={signOut} />
      <Toaster position="bottom-right" />
    </>
  );
}

/**
 * The console's frame while the session is read: the sidebar's place and the
 * page's, so the console draws into a frame already there rather than over a
 * blank page. It shows only after a beat, so a fast start never flashes it.
 */
/** Signed in, and no rule grants a role: Splash, in place of the console. */
function noRole(me: Pick<Me, "permissions" | "principal">): boolean {
  return (me.permissions ?? []).length === 0 && me.principal.kind === "user";
}

function ShellLoading() {
  return (
    <div className="humagen-shell flex h-full min-h-0 overflow-hidden" role="status">
      <span className="sr-only">Loading</span>
      <div
        aria-hidden
        className={`aui-chrome humagen-glass-bar shrink-0 max-md:hidden ${sidebarStartsOpen(window.innerWidth) ? "w-[min(var(--humagen-sidebar-w),33.333vw)]" : "w-12"}`}
      />
      <main aria-hidden className="humagen-content flex min-h-0 min-w-0 flex-1 flex-col" />
    </div>
  );
}

/** The platform's own agents the console offers ways into. */
export const BUILTIN_ANALYST = "humagen-analyst";
/** The helper that builds agents with you: the entry agent, which took over from the builder. */
export const BUILTIN_BUILDER = "humagen";

/** Keep layout choices in sync when the window crosses a breakpoint. */
function useMedia(query: string): boolean {
  const [narrow, setNarrow] = useState(() => window.matchMedia(query).matches);
  useEffect(() => {
    const media = window.matchMedia(query);
    const change = () => setNarrow(media.matches);
    change();
    media.addEventListener("change", change);
    return () => media.removeEventListener("change", change);
  }, [query]);
  return narrow;
}

/** Apply a person's theme and accent to the page. System follows the device. */
function useAppearance(prefs: Preferences | null) {
  useEffect(() => {
    const root = document.documentElement;
    const media = window.matchMedia("(prefers-color-scheme: dark)");
    const apply = () => {
      const theme = prefs?.theme ?? "system";
      root.dataset.theme = theme === "system" ? (media.matches ? "dark" : "light") : theme;
      // One accent, the workspace's brand: there are no personal accent presets.
      root.dataset.accent = accentAttribute();
      syncThemeColor(document, root.dataset.theme === "dark" ? "dark" : "light");
    };
    apply();
    media.addEventListener("change", apply);
    return () => media.removeEventListener("change", apply);
  }, [prefs?.theme]);
}

function Console({
  me,
  branding,
  onSignOut,
}: {
  me: Me;
  branding: Branding;
  onSignOut: () => void;
}) {
  const can = useCallback((p: string) => me.permissions.includes(p), [me]);
  const [route, go] = useRoute();
  // One reading of the marks for the whole console, the sidebar's too (SharedMarks).
  const marksHere = useMarks(can("runs:read"));
  const { marks: ownMarks, dismissStep } = marksHere;
  // The workspace lists the page on view shows (shellLists.ts): read when a
  // page that shows them opens, and kept current only while one is open.
  const listKey = [...shellLists(route)].sort().join(",");
  const lists = useRef<ReadonlySet<ShellList>>(new Set());
  lists.current = new Set(listKey.split(",").filter(Boolean) as ShellList[]);
  // Reads started before the console loaded serve the first screen only (early.ts).
  const firstRoute = useRef(true);
  // biome-ignore lint/correctness/useExhaustiveDependencies: on a change of page only
  useEffect(() => {
    if (firstRoute.current) firstRoute.current = false;
    else forgetEarly();
  }, [route]);
  // Deliveries are read on every page, so what reaches a person reaches them
  // wherever they are, and in the browser's own notifications when they chose those.
  const canNotify = can("runs:read") && me.principal.kind === "user";
  // They are read again when the workspace's stream (below) says they may have
  // changed. It tells them outside React state, so an event renders nothing here.
  const [deliveryNews] = useState(notificationNews);
  const notificationDelivery = useNotifications(
    canNotify,
    JSON.stringify([me.principal.tenant, me.principal.subject]),
    deliveryNews,
  );
  const [searchOpen, setSearchOpen] = useState(false);
  // The keyboard shortcuts list. It and search are never open together.
  const [keysOpen, setKeysOpen] = useState(false);
  // The keys that work anywhere, from the one registry (shortcuts.ts).
  useEffect(() => {
    const press = (event: KeyboardEvent) => {
      const id = globalShortcut(event);
      if (!id) return;
      event.preventDefault();
      if (id === "search") {
        setKeysOpen(false);
        setSearchOpen((current) => !current);
      } else {
        setSearchOpen(false);
        setKeysOpen((current) => !current);
      }
    };
    window.addEventListener("keydown", press);
    return () => window.removeEventListener("keydown", press);
  }, []);
  const page = route.page;
  const thread = route.page === "conversation" ? route.id : null;
  // The inbox is the server's. This holds only its totals for the badge, a
  // counter that tells the page to look again, and a message to open first.
  const [, setInboxCounts] = useState({ open: 0, unread: 0, updates: 0 });
  // One count: open Urgent and Normal session alerts addressed to this person.
  // Whether the workspace's stream is connected. It starts true: a stream that
  // has not opened yet has lost nothing, so nothing is said until one fails.
  const [live, setLive] = useState(true);
  const attention = useSessionAttention(can("alerts:read"), thread, live);
  const badge = attention.count;
  const [inboxTick, setInboxTick] = useState(0);
  // Read again whenever the inbox changes, as the Approvals page is.
  const approvalsWaiting = useWaitingApprovals(can("runs:read"), inboxTick);
  useBrandingStyle(branding.style);
  const product = branding.title;
  useEffect(() => {
    document.title = documentTitle(route, badge, product);
  }, [route, badge, product]);
  // The project tree, null until it is read, and the workspace's own view, which heads it.
  const [projects, setProjects] = useState<ProjectView[] | null>(null);
  const [root, setRoot] = useState<ProjectView | null>(null);
  const [open, setOpen] = useState(() => sidebarStartsOpen(window.innerWidth));
  const openDrawer = useCallback(() => setOpen(true), []);
  useEdgeSwipe(!open, openDrawer);
  const [runs, setRuns] = useState<Run[]>([]);
  const [suggestedReply, setSuggestedReply] = useState<{ thread: string; text: string }>();
  useEffect(() => {
    setSuggestedReply((draft) => (draft?.thread === thread ? draft : undefined));
  }, [thread]);
  const [hasSessions, setHasSessions] = useState<boolean>();
  const [threads, setThreads] = useState<ThreadSummary[]>([]);
  const [agents, setAgents] = useState<Revision[]>([]);
  const [agentRead, setAgentRead] = useState<"loading" | "ready" | "error">(
    can("agents:read") ? "loading" : "ready",
  );
  // The agents the platform provides. They run like any other and cannot be edited.
  const [builtin, setBuiltin] = useState<string[]>([]);
  // The agents the builder's tools may not change. Unknown, every agent is one.
  const [builderProtected, setBuilderProtected] = useState<string[]>();
  // The project each agent is homed in, which says who sees it.
  const [homes, setHomes] = useState<Record<string, string>>({});
  const [enabledIn, setEnabledIn] = useState<Record<string, string[]>>({});
  // Who answers a message that tags no agent in the workspace itself: the Workspace Default.
  const [workspaceDefault, setWorkspaceDefault] = useState("");
  const [alerts, setAlerts] = useState<Alert[]>([]);
  const [rules, setRules] = useState<AlertRule[]>([]);
  const [sources, setSources] = useState<Source[]>([]);
  const [suites, setSuites] = useState<SuiteView[]>([]);
  const [workspace, setWorkspace] = useState<Workspace | null>(null);
  // Until the saved preferences are read, defaults only draw the page: a save
  // sends every field, so nothing is saved over values not read yet.
  const { prefs, prefsRead, setPrefs, pin, pinProject } = usePreferences();
  // Never delegate on a guess while the user's preference is unknown.
  const defaultApproval =
    prefsRead === "read" && !prefs.personal?.manual_approvals ? "auto" : "ask";
  useBrowserZone(prefs, me.principal.kind === "user" ? prefsRead : "reading", setPrefs);
  useBrowserNotifications(notificationDelivery.rows, notificationDelivery.loading, product, (row) =>
    go({ page: "alerts", tab: "updates", message: row.items[0]?.inbox }),
  );
  const pinned = thread !== null && prefs.pinned.includes(thread);
  const sessionPin =
    thread && me.principal.kind === "user"
      ? { pinned, toggle: () => pin(thread, !pinned) }
      : undefined;
  const [day, setDay] = useState<Summary | null>(null);
  // Bumped whenever a run starts or ends, so pages that aggregate refetch.
  const [tick, setTick] = useState(0);
  // The first screen is drawn hidden until its reads land (or FIRST_HOLD_MS
  // passes, when it shows with its skeletons), then fades in, so it arrives
  // whole rather than filling in piece by piece under the reader's eyes.
  const content = useRef<HTMLElement>(null);
  const [arrived, setArrived] = useState(false);
  useEffect(() => {
    let live = true;
    void settled(FIRST_HOLD_MS).then(() => {
      if (!live) return;
      setArrived(true);
      arrive(content.current);
    });
    return () => {
      live = false;
    };
  }, []);

  // Pages are read when opened (pages.ts). The one at this address is read at
  // once, beside its data; the sidebar's are read once Home is on screen and
  // the browser idle; and any other when a link to it is pointed at or focused.
  useEffect(() => preloadRoute(route), [route]);
  useEffect(() => (arrived ? preloadWhenIdle() : undefined), [arrived]);
  useEffect(() => {
    const ahead = (event: Event) => {
      const link = event.target instanceof Element ? event.target.closest("a[href]") : null;
      if (link instanceof HTMLAnchorElement && link.origin === window.location.origin)
        preloadLink(parse(link.pathname, link.search));
    };
    document.addEventListener("pointerover", ahead, { passive: true });
    document.addEventListener("focusin", ahead);
    return () => {
      document.removeEventListener("pointerover", ahead);
      document.removeEventListener("focusin", ahead);
    };
  }, []);

  useAppearance(prefs);

  // On a phone the sidebar is a drawer: going somewhere from it puts it away.
  const navigate = (next: Route) => {
    go(next);
    if (window.innerWidth < DRAWER_BELOW) setOpen(false);
  };

  // A phone's drawer is not a setting: only a wide window remembers the choice.
  const toggle = () =>
    setOpen((was) => {
      if (window.innerWidth >= DRAWER_BELOW) {
        try {
          window.localStorage.setItem(SIDEBAR_KEY, was ? "0" : "1");
        } catch {
          // The choice just does not persist.
        }
      }
      return !was;
    });
  const narrow = useMedia(`(max-width: ${DRAWER_BELOW - 1}px)`);
  // Borrow space for the pane without changing the saved sidebar preference.
  const smallDock = useMedia(`(min-width: 1024px) and (max-width: ${SESSION_RAIL_BELOW - 1}px)`);
  const sessionPane =
    route.page === "conversation" && (route.panel === "details" || route.panel === "workspace");
  const temporaryRail = sessionPane && smallDock;
  const [railOpen, setRailOpen] = useState(false);
  useEffect(() => {
    if (!temporaryRail) setRailOpen(false);
  }, [temporaryRail]);
  // Whether the sidebar is drawn open, which the pane's width is taken from (styles.css).
  const sidebarOpen = temporaryRail ? railOpen : open;
  const [phoneBar, setPhoneBar] = useState<HTMLDivElement | null>(null);
  const [hubActions, setHubActions] = useState<HTMLDivElement | null>(null);
  const hub = workspaceHub(route);
  const tabs = hub ? hubTabs(hub, route, can) : [];
  const drawer = open && narrow;
  // Back, Forward and shortcuts can change pages while the phone menu is open.
  useEffect(() => {
    if (!drawer) return;
    const close = () => setOpen(false);
    window.addEventListener("popstate", close);
    window.addEventListener("humagen:before-navigate", close);
    return () => {
      window.removeEventListener("popstate", close);
      window.removeEventListener("humagen:before-navigate", close);
    };
  }, [drawer]);

  // While no model provider answers, nothing can: someone who may set one up
  // lands on Set up, as `ready` on GET /api/v1/me says. Once per load; a person
  // who cannot set one up, or who left Set up with Skip or Finish, is not
  // moved, and later navigation is their own.
  // biome-ignore lint/correctness/useExhaustiveDependencies: on arrival only, not on every route
  useEffect(() => {
    const ready = me.ready;
    const provider = ready && !ready.ok && ready.cause !== "sandbox_down";
    if (provider && can("clients:write") && route.page !== "settings" && !setupLeft())
      go({ page: "settings", section: "setup" }, { replace: true });
  }, [can]);

  const loadAgents = useCallback(() => {
    if (!can("agents:read")) return;
    // Read again after a failure, the agents are loading once more; a refresh of read ones is not.
    setAgentRead((was) => (was === "error" ? "loading" : was));
    api
      .agentList()
      .then((r) => {
        setAgentLooks(
          r.looks ?? {},
          r.agents.map((a) => a.spec.name),
        );
        setAgentHues(r.hues ?? {});
        setAgents(r.agents);
        setAgentRead("ready");
        setBuiltin(r.builtin ?? []);
        setBuilderProtected(r.protected);
        keepCrew({ jobs: r.jobs ?? {}, builtin: r.builtin ?? [], actsOn: r.acts_on ?? {} });
        setHomes(r.homes ?? {});
        setEnabledIn(r.enabled_in ?? {});
      })
      .catch(() => setAgentRead("error"));
    api
      .settings()
      .then(setWorkspace)
      .catch(() => {});
    if (can("projects:read")) {
      api
        .projectAgents("")
        .then((v) => {
          setWorkspaceDefault(v.default ?? "");
          keepCrew({ fallback: v.default ?? "" });
        })
        .catch(() => {});
    }
  }, [can]);
  const loadInbox = useCallback(() => {
    attention.refresh();
    setInboxTick((t) => t + 1);
    if (can("alerts:read") && lists.current.has("alerts"))
      api
        .alerts()
        .then(setAlerts)
        .catch(() => {});
  }, [can, attention.refresh]);
  const loadProjects = useCallback(() => {
    if (!can("projects:read")) return;
    api
      .projects()
      .then(setProjects)
      .catch(() => setProjects((was) => was ?? []));
    api
      .project("")
      .then((d) => setRoot(d.project))
      .catch(() => {});
  }, [can]);
  const loadSources = useCallback(() => {
    if (can("knowledge:read"))
      api
        .sources()
        .then(setSources)
        .catch(() => {});
  }, [can]);
  // An old `/knowledge/{source}` link that names no corpus opens the source it named.
  const corpusTab = route.page === "corpus" ? route.tab : undefined;
  const openOldSource = useCallback(
    (source: string) =>
      go(
        // `/knowledge/{source}/search` was the source's own search.
        { page: "context", source, tab: corpusTab === "search" ? "search" : undefined },
        { replace: true },
      ),
    [go, corpusTab],
  );
  const loadSuites = useCallback(() => {
    if (can("evals:read"))
      api
        .suites()
        .then(setSuites)
        .catch(() => {});
  }, [can]);
  const loadAlerts = useCallback(() => {
    if (!can("alerts:read")) return;
    api
      .alerts()
      .then(setAlerts)
      .catch(() => {});
    api
      .alertRules()
      .then(setRules)
      .catch(() => {});
  }, [can]);
  const loadAnalytics = useCallback(() => {
    if (can("runs:read"))
      api
        .analytics("24h")
        .then(setDay)
        .catch(() => {});
  }, [can]);
  // The runs held, the reads in flight, and the run events since the lists
  // were brought up to date. What the lists show is not read again
  // (runsRead.ts); an event's own records are read and put in place
  // (runNews.ts).
  const runsRead = useRef<{
    held: Run[] | null;
    flying: number;
    pending: Pending;
    again: () => void;
    /** The first read, made on arrival, has been made. */
    arrived: boolean;
  }>({ held: null, flying: 0, pending: new Pending(), again: () => {}, arrived: false });
  // Which sessions changed, for the lists of sessions to read again by id.
  const [sessionNews, setSessionNews] = useState<SessionNews>({
    seq: 0,
    sessions: [],
    whole: false,
  });
  const told = useCallback(
    (sessions: readonly string[], whole: boolean) =>
      setSessionNews((was) => ({ seq: was.seq + 1, sessions, whole })),
    [],
  );
  // What a page that aggregates reads again after any change: its own list.
  const pagesChanged = useCallback(() => {
    setTick((t) => t + 1);
    if (lists.current.has("analytics")) loadAnalytics();
    if (lists.current.has("alerts"))
      api
        .alertRules()
        .then(setRules)
        .catch(() => {});
    if (lists.current.has("suites")) loadSuites();
  }, [loadAnalytics, loadSuites]);
  // A read is over: what arrived during it is judged against what it returned.
  const landed = useCallback(() => {
    const read = runsRead.current;
    read.flying--;
    if (read.flying > 0) return;
    read.pending.prune(read.held);
    if (read.pending.waiting) read.again();
  }, []);
  // Every list a run starting or ending can change, read whole: on arrival,
  // and when the lists may have missed events.
  const loadRuns = useCallback(() => {
    if (!can("runs:read")) return;
    const read = runsRead.current;
    read.flying++;
    api
      .runs()
      .then((list) => {
        read.held = list;
        setRuns(list);
      })
      .catch(() => {
        // A read that failed holds nothing, so whatever arrives next is news.
        read.held = null;
      })
      .finally(landed);
    api
      .threads()
      .then(setThreads)
      .catch(() => {});
    loadProjects();
    // The read made on arrival is no change: the page on view has just read
    // what it shows, and a tick would have it read all of it a second time.
    // Its lists read themselves as it opens, and the alerts that need the
    // reader read theirs (useSessionAttention).
    if (read.arrived) {
      told([], true);
      pagesChanged();
      // What the inbox said while the stream was away was missed too.
      loadInbox();
    }
    read.arrived = true;
  }, [can, landed, pagesChanged, loadInbox, loadProjects, told]);
  // One project read again, its counts changed by a run starting or ending,
  // in place of the whole tree.
  const readProject = useCallback(
    (name: string) => {
      if (!can("projects:read")) return;
      api
        .project(name)
        .then((d) => {
          if (!name) setRoot(d.project);
          else
            setProjects(
              (was) => was?.map((p) => (p.name === d.project.name ? d.project : p)) ?? null,
            );
        })
        .catch(() => {});
    },
    [can],
  );

  // The runs, conversations and projects the events since the last read
  // named, read again and applied to the lists that hold them. The inbox is
  // not read: it says what changed in it on the stream by itself.
  const applyNews = useCallback(() => {
    const read = runsRead.current;
    if (read.flying > 0 || !read.pending.waiting) return;
    const work = read.pending.take();
    if (work.whole || read.held === null) {
      loadRuns();
      return;
    }
    read.flying++;
    void (async () => {
      const found = work.runs.length ? await api.runsNamed(work.runs) : [];
      if (work.runs.length) {
        const held = mergeRuns(read.held ?? [], work.runs, found);
        read.held = held;
        setRuns(held);
      }
      const named = threadsOf(found, work.threads);
      if (named.length > MAX_BY_ID) {
        loadRuns();
        return;
      }
      if (named.length) {
        const summaries = await api.threadsNamed(named);
        setThreads((held) => mergeThreads(held, named, summaries));
        told(named, false);
      }
      const counted = countedProjects(found, work.counted);
      if (counted.length > MAX_PROJECTS) loadProjects();
      else for (const name of counted) readProject(name);
      pagesChanged();
    })()
      .catch(() => {
        // What could not be read is read whole next time, since it is not
        // known which of it the lists show.
        read.pending.all();
      })
      .finally(landed);
  }, [landed, loadRuns, loadProjects, pagesChanged, readProject, told]);
  useEffect(() => {
    loadRuns();
    loadAgents();
  }, [loadRuns, loadAgents]);

  // A page's own lists, read as it opens.
  // biome-ignore lint/correctness/useExhaustiveDependencies: listKey names the lists
  useEffect(() => {
    const open = lists.current;
    if (open.has("analytics")) loadAnalytics();
    if (open.has("alerts")) loadAlerts();
    if (open.has("suites")) loadSuites();
    if (open.has("sources")) loadSources();
  }, [listKey]);

  // One stream of the tenant's run state changes keeps every list current.
  // What it says is gathered for a moment and applied together, rather than
  // read per event. Agents change only through the agents API, so they are
  // read again on every (re)connect, and by whatever changed them.
  const pending = useRef<number | undefined>(undefined);
  useEffect(() => {
    if (!can("runs:read")) return;
    const read = runsRead.current;
    const soon = () => {
      window.clearTimeout(pending.current);
      pending.current = window.setTimeout(applyNews, 150);
    };
    read.again = soon;
    const close = subscribe(
      { type: runStateTypes },
      {
        onOpen: (resumed) => {
          // The first connection follows the read made on arrival, and its
          // replay says what changed since. A later one missed what was sent
          // while it was away, so everything is read again, the agents too.
          if (resumed || (read.held === null && read.flying === 0)) loadRuns();
          if (resumed) {
            loadAgents();
            deliveryNews.tell("resumed");
          }
        },
        onState: setLive,
        onInbox: () => {
          loadInbox();
          loadProjects();
          deliveryNews.tell("inbox");
        },
        // A person's message starts no run, so the stream says so by name.
        onThread: (id) => {
          // A notice that does not say which thread could be any of them.
          if (id) read.pending.thread(id);
          else read.pending.all();
          if (read.flying === 0) soon();
        },
        onEvent: (e) => {
          if (read.pending.run(e, read.held) && read.flying === 0) soon();
        },
      },
    );
    return () => {
      window.clearTimeout(pending.current);
      read.again = () => {};
      close();
    };
  }, [can, applyNews, loadRuns, loadAgents, loadInbox, loadProjects, deliveryNews]);

  // An eval in flight reports progress on its own record, not on the bus.
  const evalRunning = suites.some((s) => s.runs[0]?.status === "running");
  useEffect(() => {
    if (!evalRunning) return;
    const timer = window.setInterval(loadSuites, 700);
    return () => window.clearInterval(timer);
  }, [evalRunning, loadSuites]);

  const openThread = (id: string) => go({ page: "conversation", id });
  // Whether the Share dialog on screen was opened in this tab, so closing it can go back.
  const sharedHere = useRef(false);
  // A built-in can be asked when the workspace has it and the reader may start runs.
  const canAsk = (name: string) => can("runs:write") && agents.some((a) => a.spec.name === name);
  // An alert's link names the alert. What fired is resolved in the inbox, so it opens the message the alert raised.
  const alertLinked =
    route.page === "inbox" || route.page === "notifications" ? route.alert : undefined;
  // biome-ignore lint/correctness/useExhaustiveDependencies: once per linked alert
  useEffect(() => {
    if (!alertLinked) return;
    api
      .inboxFor(alertLinked)
      .then((message) =>
        go(
          {
            page: "notifications",
            message: message ?? undefined,
            kind: message ? undefined : "alert",
          },
          { replace: true },
        ),
      )
      .catch(() => go({ page: "notifications", kind: "alert" }, { replace: true }));
  }, [alertLinked]);
  // Opening a run opens the task it belongs to, where its history is kept.
  const openRun = (id: string) => {
    api
      .run(id)
      .then((r) => openThread(r.thread ?? id))
      .catch(() => openThread(id));
  };
  // "~" is how an address or a message names the workspace, which is the project "".
  // A project is one page, with no tabs.
  const openProject = (name: string) => go({ page: "project", name: name === "~" ? "" : name });
  const projectNames = useMemo(() => (projects ?? []).map((p) => p.name), [projects]);
  const workspaceName = workspace?.workspace_name || defaultCopy.projects.companyName;
  const policyScope =
    route.page === "action-policy" &&
    route.scope === "project" &&
    (!route.name || route.name === "~")
      ? "workspace"
      : route.page === "action-policy"
        ? (route.scope ?? "workspace")
        : "workspace";
  const policyRead =
    policyScope === "personal"
      ? me.principal.kind === "user"
      : can(policyScope === "project" ? "projects:read" : "agents:read");
  const policyWrite =
    policyScope === "personal"
      ? me.principal.kind === "user"
      : can(policyScope === "project" ? "projects:write" : "agents:write");
  const openAgent = (name: string | null, tab: AgentTab = "prompt") =>
    name ? go({ page: "agent", name, tab }) : go({ page: "agent-create" });
  const openSettings = (section: SettingsSection) => go({ page: "settings", section });
  // What a message is about, opened where it lives.
  const openSource = (source: About) =>
    source.kind === "run"
      ? openRun(source.id)
      : source.kind === "thread"
        ? openThread(source.id)
        : source.kind === "agent"
          ? openAgent(source.id)
          : source.kind === "project"
            ? openProject(source.id)
            : source.kind === "artifact"
              ? go({ page: "files", tab: "deliverables", artifact: source.id })
              : go({ page: "monitor", tab: "rules" });
  const stats = useMemo(() => new Map((day?.by_agent ?? []).map((g) => [g.name, g])), [day]);
  const agentName = route.page === "agent" ? route.name : null;
  const editing = agents.find((a) => a.spec.name === agentName) ?? null;
  const shownName = prefs?.display_name || me.principal.name || "";
  // The mailbox, which Alerts > Updates shows under Alerts' tabs: results,
  // files and mentions, at the message, kind and view its address names.
  const mailbox = (
    at: { message?: string; kind?: string; view?: NotificationView },
    tabs?: ReactNode,
    onCounts?: (counts: { open: number; unread: number; updates: number }) => void,
  ) => {
    const to = (message?: string, kind?: string, view?: NotificationView): Route => ({
      page: "notifications",
      message,
      kind,
      view,
    });
    return (
      <NotificationsPage
        tabs={tabs}
        notifications={canNotify ? notificationDelivery : undefined}
        onGo={navigate}
        signal={inboxTick}
        viewer={shownName}
        openId={at.message ?? null}
        onSelection={(message) => go(to(message ?? undefined, at.kind, at.view), { replace: true })}
        kind={at.kind ?? ""}
        onKind={(kind) => go(to(at.message, kind || undefined, at.view), { replace: true })}
        view={at.view ?? "inbox"}
        onView={(view) => go(to(undefined, at.kind, view === "inbox" ? undefined : view))}
        onCounts={(counts) => {
          setInboxCounts(counts);
          onCounts?.(counts);
        }}
        onOpen={openSource}
      />
    );
  };
  // A mention's hover card reads the agents list once, on the first hover.
  const agentList = useRef<Promise<Map<string, AgentProfile>> | null>(null);
  const profileOf = useCallback((name: string) => {
    agentList.current ??= api
      .agents()
      .then((all) => new Map(all.map((r) => [r.spec.name, r.spec as AgentProfile])));
    return agentList.current.then((m) => m.get(name));
  }, []);

  return (
    <Shared profiles={profileOf} marks={marksHere}>
      <div
        data-session-pane={sessionPane || undefined}
        data-sidebar={sidebarOpen ? "open" : "rail"}
        className="humagen-shell flex h-full min-h-0 overflow-hidden text-aui-fg"
      >
        <Sidebar
          sessionMode
          changes={sessionNews}
          sessionAlerts={attention.alerts}
          open={sidebarOpen}
          drawer={drawer}
          onToggle={temporaryRail ? () => setRailOpen((was) => !was) : toggle}
          route={route}
          go={navigate}
          me={me}
          prefs={prefs}
          can={can}
          threads={threads}
          projects={projects ?? []}
          workspaceName={workspaceName}
          branding={branding}
          pinned={prefs.pinned}
          onPin={pin}
          onPinProject={pinProject}
          inboxCount={badge}
          approvalCount={approvalsWaiting}
          live={live}
          onSearch={() => {
            setSearchOpen(true);
            if (window.innerWidth < DRAWER_BELOW) setOpen(false);
          }}
          notificationCount={canNotify ? notificationDelivery.rows.length : undefined}
          onSignOut={onSignOut}
          onTheme={
            prefsRead
              ? (theme) => {
                  const was = prefs;
                  setPrefs({ ...was, theme });
                  api
                    .savePreferences({ display_name: was.display_name, theme, accent: was.accent })
                    .then(setPrefs, () => setPrefs(was));
                }
              : undefined
          }
        />
        <Presence when={searchOpen}>
          {(leaving) => (
            <QuickSwitcher
              projects={projects ?? []}
              personalProject={me.personal_project}
              workspaceName={workspaceName}
              open={!leaving}
              onClose={() => setSearchOpen(false)}
              onUnavailable={() => setSearchOpen(false)}
              onGo={(next) => {
                setSearchOpen(false);
                navigate(next);
              }}
              can={can}
              roles={me.principal.roles ?? []}
              onShortcuts={() => {
                setSearchOpen(false);
                setKeysOpen(true);
              }}
            />
          )}
        </Presence>
        <Presence when={keysOpen}>
          {(leaving) => (
            <ShortcutHelp
              open={!leaving}
              onClose={() => setKeysOpen(false)}
              onUnavailable={() => setKeysOpen(false)}
            />
          )}
        </Presence>
        <main
          ref={content}
          data-side-conversation={sessionPane || undefined}
          data-arriving={arrived ? undefined : ""}
          // Under an open drawer the page can be neither reached nor scrolled.
          inert={drawer || undefined}
          className="humagen-content flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden"
        >
          {narrow && (
            <div className="humagen-phone-bar" data-phone-bar>
              <DrawerButton open={open} inboxCount={badge} onOpen={() => setOpen(true)} />
              <div ref={setPhoneBar} data-phone-slot className="min-w-0 flex-1" />
              {/* A session's header fills the bar with its own title and two controls (DES-096). */}
              {route.page !== "conversation" && (
                <PhoneBarActions
                  onSearch={() => setSearchOpen(true)}
                  onNew={
                    can("runs:write") && route.page !== "new"
                      ? () => go({ page: "new" })
                      : undefined
                  }
                />
              )}
            </div>
          )}
          <PageChrome.Provider
            value={{
              bar: narrow ? phoneBar : null,
              hubActions,
              // A hub with one tab shows no strip; its page keeps its own title.
              hubLabel: tabs.length > 1 ? tabs.find((tab) => tab.active)?.label : undefined,
            }}
          >
            {(() => {
              const pages = (
                <>
                  {route.page === "not-found" && (
                    <Page
                      title="Page not found"
                      lede="This address does not match a page in this workspace."
                    >
                      <a
                        href="/"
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
                          go({ page: "new" });
                        }}
                        className="self-start underline"
                      >
                        Go Home
                      </a>
                    </Page>
                  )}
                  {hub && tabs.length > 1 && (
                    <WorkspaceTabs
                      label={defaultCopy.navigation[hub]}
                      items={tabs}
                      current={href(route)}
                      onGo={go}
                      actionsRef={setHubActions}
                    />
                  )}
                  {((route.page === "library" && route.section === "skills") ||
                    (route.page === "customize" && route.section === "skills")) &&
                    (can("projects:read") ? (
                      <SkillsLibrary
                        key={`${route.scope}:${route.project}:${route.skill}:${route.version}`}
                        file={route.file}
                        libraryTab={route.libraryTab}
                        proposal={route.proposal}
                        onLocationChange={(location) =>
                          go({
                            page: route.page === "customize" ? "customize" : "library",
                            section: "skills",
                            ...location,
                          })
                        }
                      />
                    ) : (
                      <Page title={defaultCopy.navigation.skills}>
                        <Problem message={defaultCopy.noPermission} />
                      </Page>
                    ))}
                  {route.page === "library" &&
                    route.section === "memory" &&
                    (can("runs:read") || can("projects:read") || can("agents:read") ? (
                      <MemoryLibrary
                        key={`${route.scope}:${route.owner}`}
                        file={route.file}
                        onLocationChange={(location) =>
                          go({ page: "library", section: "memory", ...location })
                        }
                      />
                    ) : (
                      <Page title={defaultCopy.navigation.memory}>
                        <Problem message={defaultCopy.noPermission} />
                      </Page>
                    ))}
                  {route.page === "sessions" &&
                    (can("runs:read") ? (
                      <SessionsPage
                        route={route}
                        go={go}
                        projects={projects ?? []}
                        workspaceName={workspaceName}
                        alerts={attention.alerts}
                        news={sessionNews}
                        canWrite={can("runs:write")}
                        onPin={pin}
                      />
                    ) : (
                      <Page title="Sessions">
                        <Problem message={defaultCopy.noPermission} />
                      </Page>
                    ))}
                  {route.page === "message" &&
                    (can("runs:read") ? (
                      <MessageFocus key={route.id} id={route.id} go={go} />
                    ) : (
                      <Page title="Message">
                        <Problem message={defaultCopy.noPermission} />
                      </Page>
                    ))}
                  {route.page === "item" &&
                    (can("runs:read") ? (
                      <ItemPage
                        key={route.address}
                        address={route.address}
                        go={go}
                        alerts={attention.alerts}
                        tick={tick}
                      />
                    ) : (
                      <Page title="Item">
                        <Problem message={defaultCopy.noPermission} />
                      </Page>
                    ))}
                  {route.page === "alerts" &&
                    (can("alerts:read") ? (
                      <AlertsPage
                        route={route}
                        go={go}
                        canWrite={can("alerts:write")}
                        onChanged={attention.refresh}
                        tick={tick}
                        signal={inboxTick}
                        updates={
                          can("runs:read")
                            ? (tabs, onCounts) => mailbox(route, tabs, onCounts)
                            : undefined
                        }
                      />
                    ) : (
                      <Page title="Alerts">
                        <Problem message={defaultCopy.noPermission} />
                      </Page>
                    ))}
                  {route.page === "history" && (
                    <SessionsPage
                      route={{ page: "sessions", q: route.q }}
                      go={go}
                      projects={projects ?? []}
                      workspaceName={workspaceName}
                      alerts={attention.alerts}
                      news={sessionNews}
                      canWrite={can("runs:write")}
                      onPin={pin}
                    />
                  )}
                  {route.page === "assignments" &&
                    (can("runs:read") ? (
                      <Assignments
                        agent={route.agent}
                        selectedId={route.id}
                        agents={agents.map((agent) => agent.spec.name)}
                        sources={sources.map((source) => ({
                          name: source.name,
                          label: source.name,
                        }))}
                        projects={[
                          { name: "", title: workspaceName },
                          ...(projects ?? [])
                            .filter((project) => project.name !== "")
                            .map((project) => ({
                              name: project.name,
                              title: project.title || project.name,
                            })),
                        ]}
                        subject={me.principal.subject}
                        canWrite={can("runs:write")}
                        onRun={openRun}
                        onMessage={(id) => go({ page: "message", id })}
                        onConversation={openThread}
                      />
                    ) : (
                      <Page title={defaultCopy.automations.workItems}>
                        <Problem message={defaultCopy.noPermission} />
                      </Page>
                    ))}
                  {route.page === "approvals" &&
                    (can("runs:read") ? (
                      <Approvals
                        agents={agents.map((agent) => agent.spec.name)}
                        agent={route.agent}
                        state={route.state ?? "waiting"}
                        viewer={me.principal.subject}
                        signal={inboxTick}
                        onFilter={({ agent, state }) =>
                          go(
                            {
                              page: "approvals",
                              agent,
                              state: state === "answered" ? state : undefined,
                            },
                            { replace: true },
                          )
                        }
                        onOpenTask={openThread}
                      />
                    ) : (
                      <Page title={defaultCopy.navigation.approvals}>
                        <Problem message={defaultCopy.noPermission} />
                      </Page>
                    ))}
                  {route.page === "agent-store" && (
                    <AgentStore
                      canWrite={can("agents:write")}
                      selected={route.package}
                      onOpen={(name) => go({ page: "agent-store", package: name })}
                      onChanged={loadAgents}
                    />
                  )}
                  {route.page === "agent-network" &&
                    (can("runs:read") ? (
                      <AgentNetwork
                        selectedId={route.handoff}
                        agent={route.agent}
                        canWrite={can("runs:write")}
                        onAgent={openAgent}
                        onRun={openRun}
                        onAll={() => go({ page: "agent-network" })}
                      />
                    ) : (
                      <Page title={defaultCopy.navigation.network}>
                        <Problem message={defaultCopy.noPermission} />
                      </Page>
                    ))}
                  {route.page === "agent-control" &&
                    (can("agents:read") ? (
                      <AgentControls
                        key={route.agent ?? "workspace"}
                        agent={route.agent}
                        canWrite={can("agents:write")}
                        onChanged={loadAgents}
                      />
                    ) : (
                      <Page title={defaultCopy.navigation.controls}>
                        <Problem message={defaultCopy.noPermission} />
                      </Page>
                    ))}
                  {route.page === "action-policy" &&
                    (policyRead ? (
                      <ActionPolicies
                        key={`${policyScope}:${route.name}`}
                        scope={policyScope}
                        name={policyScope === "workspace" ? undefined : route.name}
                        canWrite={policyWrite}
                      />
                    ) : (
                      <Page title={defaultCopy.navigation.policies}>
                        <Problem message={defaultCopy.noPermission} />
                      </Page>
                    ))}
                  {route.page === "audit" &&
                    (can("projects:govern") ? (
                      <Audit
                        reads={
                          me.principal.kind !== "machine" &&
                          me.principal.roles?.includes("admin") === true
                        }
                      />
                    ) : (
                      <Page title={defaultCopy.navigation.audit}>
                        <Problem message={defaultCopy.noPermission} />
                      </Page>
                    ))}
                  {route.page === "usage" &&
                    (can("runs:read") ? (
                      <Usage
                        agents={agents.map((agent) => agent.spec.name)}
                        tick={tick}
                        onOpenRun={openRun}
                        onOpenAgent={openAgent}
                        view={{
                          days: route.days ?? defaultUsageView.days,
                          day: route.day,
                          display: route.display ?? defaultUsageView.display,
                        }}
                        onViewChange={(view) => go({ page: "usage", ...view }, { replace: true })}
                      />
                    ) : (
                      <Page title={defaultCopy.navigation.usage}>
                        <Problem message={defaultCopy.noPermission} />
                      </Page>
                    ))}
                  {route.page === "operations" &&
                    route.section === "integrations" &&
                    (can("clients:read") || can("knowledge:read") ? (
                      <Integrations
                        selected={route.selected}
                        tab={route.tab}
                        onSelect={(selected, tab) =>
                          go({ page: "operations", section: "integrations", selected, tab })
                        }
                        canWrite={can("clients:write")}
                        canKnowledgeWrite={can("knowledge:write")}
                        onOpenSource={(source) => go({ page: "context", source })}
                        onOpenProject={openProject}
                      />
                    ) : (
                      <Page title={defaultCopy.navigation.integrations}>
                        <Problem message={defaultCopy.noPermission} />
                      </Page>
                    ))}
                  {route.page === "operations" &&
                    route.section === "context" &&
                    (can("knowledge:read") ? (
                      <ContextHealth
                        selected={route.selected}
                        onSelect={(selected) =>
                          go({ page: "operations", section: "context", selected })
                        }
                        canWrite={can("knowledge:write")}
                        onOpenSource={(source) => go({ page: "context", source })}
                        onOpenAgent={openAgent}
                        onOpenProject={openProject}
                      />
                    ) : (
                      <Page title={defaultCopy.sourceOperations.health}>
                        <Problem message={defaultCopy.noPermission} />
                      </Page>
                    ))}
                  {route.page === "you" && (
                    <>
                      <WorkspaceTabs
                        label={defaultCopy.navigation.you}
                        items={(
                          ["profile", "notifications", "agents", "connections", "privacy"] as const
                        ).map((section) => ({
                          icon:
                            section === "profile" ? (
                              <UserIcon size={16} />
                            ) : section === "notifications" ? (
                              <BellIcon size={16} />
                            ) : section === "agents" ? (
                              <BotIcon size={16} />
                            ) : section === "connections" ? (
                              <PlugIcon size={16} />
                            ) : (
                              <ShieldIcon size={16} />
                            ),
                          label:
                            defaultCopy.navigation[
                              section === "agents" ? "personalAgents" : section
                            ],
                          route: { page: "you", section },
                        }))}
                        current={href(route)}
                        onGo={go}
                      />
                      {route.section === "connections" ? (
                        <YourConnections
                          open={route.provider}
                          onOpen={(provider) =>
                            go({ page: "you", section: "connections", provider }, { replace: true })
                          }
                          canConnect={can(CONNECT_PERMISSION)}
                        />
                      ) : (
                        <PersonalPreferences
                          key={route.section}
                          section={route.section}
                          onSaved={setPrefs}
                        />
                      )}
                    </>
                  )}

                  {(page === "new" || page === "conversation") && (
                    <Chat
                      alertAccess={can("alerts:read") ? { write: can("alerts:write") } : undefined}
                      key={
                        thread ??
                        `new:${route.page === "new" ? JSON.stringify([route.project, route.channel, route.agent, route.ask, route.verify]) : ""}`
                      }
                      threadId={thread}
                      sessionPin={sessionPin}
                      branding={branding}
                      starters={hasSessions === false ? branding.starters : []}
                      me={me.principal.subject}
                      handle={me.handle ?? ""}
                      startIn={route.page === "new" ? route.project : undefined}
                      startAgent={route.page === "new" ? route.agent : undefined}
                      startAsk={route.page === "new" ? route.ask : undefined}
                      verify={route.page === "new" ? route.verify : undefined}
                      suggestedReply={
                        suggestedReply?.thread === thread ? suggestedReply?.text : undefined
                      }
                      suggestions={
                        !thread && me.principal.kind === "user"
                          ? coordinatorSuggestions(
                              runs,
                              branding.entry_agent,
                              me.principal.subject,
                              ownMarks.steps ?? [],
                            )
                          : undefined
                      }
                      onDismissSuggestion={({ run }) => dismissStep(run)}
                      onSuggestion={({ thread, action }) => {
                        setSuggestedReply({
                          thread,
                          text: defaultCopy.home.nextActionDraft(action),
                        });
                        openThread(thread);
                      }}
                      startChannel={route.page === "new" ? route.channel : undefined}
                      focus={route.page === "conversation" ? route.message : undefined}
                      sharing={route.page === "conversation" && !!route.share}
                      forkActions={
                        route.page === "conversation"
                          ? {
                              point: route.fork,
                              bringBack: route.bringBack,
                              side: route.side,
                              onSide: () => go({ ...route, side: true }),
                              onFork: (point) =>
                                go({ page: "conversation", id: route.id, fork: point }),
                              onBringBack: (run) =>
                                go({ page: "conversation", id: route.id, bringBack: run }),
                              onClose: () => go({ page: "conversation", id: route.id }),
                              onOpenThread: openThread,
                            }
                          : undefined
                      }
                      view={route.page === "conversation" ? route : undefined}
                      onView={(view) => {
                        if (thread)
                          go(
                            { page: "conversation", id: thread, ...view },
                            {
                              replace:
                                route.page === "conversation" &&
                                route.panel === view.panel &&
                                route.artifact === view.artifact,
                            },
                          );
                      }}
                      onSharing={(open) => {
                        if (!thread) return;
                        // Closing a dialog opened here goes back, so Back does not open it again.
                        if (!open && sharedHere.current) {
                          sharedHere.current = false;
                          window.history.back();
                          return;
                        }
                        sharedHere.current = open;
                        go(
                          { page: "conversation", id: thread, ...(open ? { share: true } : {}) },
                          { replace: !open },
                        );
                      }}
                      root={root}
                      workspaceName={workspaceName}
                      onOpenChannel={(project, channel) =>
                        go({ page: "channel", project, channel })
                      }
                      summary={threads.find((t) => t.id === thread)}
                      tick={tick}
                      agents={agents}
                      agentsRead={agentRead !== "loading"}
                      agentsFailed={agentRead === "error"}
                      onRetryAgents={loadAgents}
                      homes={homes}
                      projects={can("projects:read") ? projects : []}
                      canRun={can("runs:write")}
                      canLearn={me.principal.kind === "user" && can("projects:write")}
                      artifactActions={{
                        knowledge:
                          can("artifacts:read") && can("knowledge:read") && can("knowledge:write"),
                        memory: can("artifacts:read") && can("runs:write"),
                      }}
                      canCreateProject={can("projects:write")}
                      greeting={defaultCopy.home.askLabel}
                      personalProject={me.personal_project}
                      defaultApproval={defaultApproval}
                      suggestSkills={prefs.personal?.suggest_skills === true}
                      findHelp={can("projects:read") ? api.findHelp : undefined}
                      home={<HomeStarted onHasSessions={setHasSessions} news={sessionNews} />}
                      onProjectCreated={(project) => {
                        setProjects((current) => [
                          ...(current ?? []).filter((p) => p.name !== project.name),
                          project,
                        ]);
                        loadProjects();
                      }}
                      onThread={(id) =>
                        go({ page: "conversation", id }, { replace: route.page === "new" })
                      }
                      onChanged={loadRuns}
                    />
                  )}
                  {route.page === "projects" && (
                    <ProjectsPage
                      projects={projects}
                      root={root}
                      q={route.q ?? ""}
                      kind={route.kind}
                      sort={route.sort}
                      onFilter={({ q, kind, sort }) =>
                        go(
                          { page: "projects", q: q || undefined, kind: kindParam(kind), sort },
                          { replace: true },
                        )
                      }
                      canCreate={can("projects:write")}
                      canGovern={can("projects:govern")}
                      me={me.principal.subject}
                      pinned={prefs.pinned_projects ?? []}
                      onPin={pinProject}
                      onOpen={openProject}
                      onCreated={(project) => {
                        loadProjects();
                        openProject(project.name);
                      }}
                    />
                  )}
                  {route.page === "project" && (
                    <ProjectPage
                      key={route.name}
                      self={me.handle ?? ""}
                      composer={(placeholder) => (
                        // Home's own composer, filing what it starts in this project.
                        <Chat
                          key={`project:${route.name}`}
                          composerOnly
                          placeholder={placeholder}
                          threadId={null}
                          me={me.principal.subject}
                          handle={me.handle ?? ""}
                          startIn={route.name}
                          root={root}
                          workspaceName={workspaceName}
                          summary={undefined}
                          tick={tick}
                          agents={agents}
                          agentsRead={agentRead !== "loading"}
                          agentsFailed={agentRead === "error"}
                          onRetryAgents={loadAgents}
                          homes={homes}
                          projects={can("projects:read") ? projects : []}
                          canRun={can("runs:write")}
                          canCreateProject={can("projects:write")}
                          personalProject={me.personal_project}
                          defaultApproval={defaultApproval}
                          suggestSkills={prefs.personal?.suggest_skills === true}
                          findHelp={can("projects:read") ? api.findHelp : undefined}
                          greeting=""
                          onProjectCreated={() => loadProjects()}
                          onThread={(id) => go({ page: "conversation", id })}
                          onChanged={loadRuns}
                        />
                      )}
                      name={route.name}
                      pinned={prefs.pinned_projects?.includes(route.name || "~") ?? false}
                      onPin={pinProject}
                      workspaceName={workspaceName}
                      projects={projects ?? []}
                      agents={agents}
                      can={can}
                      tick={tick}
                      onOpen={openProject}
                      onFork={() => go({ ...route, fork: true })}
                      zone={prefs.personal?.timezone}
                      sheet={route.sheet}
                      onSheet={(sheet) => go({ ...route, sheet }, { replace: true })}
                      onOpenAll={() => go({ page: "projects" })}
                      onOpenThread={openThread}
                      onChanged={() => {
                        loadProjects();
                        loadInbox();
                      }}
                      onSchedulesChanged={loadProjects}
                      onDeleted={() => {
                        loadProjects();
                        go({ page: "projects" }, { replace: true });
                      }}
                    />
                  )}
                  {route.page === "project" && (
                    <Presence when={!!route.fork}>
                      {(leaving) => (
                        <ForkProject
                          open={!leaving}
                          source={route.name}
                          projects={projects ?? []}
                          onClose={() => go({ ...route, fork: undefined })}
                          onUnavailable={() => go({ ...route, fork: undefined }, { replace: true })}
                          onReady={(name) => {
                            loadProjects();
                            openProject(name);
                          }}
                        />
                      )}
                    </Presence>
                  )}
                  {(route.page === "automations" || route.page === "schedules") && (
                    <Automations
                      selected={route.page === "schedules" ? route.name : undefined}
                      view={route.page === "automations" ? route.view : undefined}
                      job={route.page === "automations" ? route.job : undefined}
                      onNavigate={go}
                      onView={(view) => go({ page: "automations", view })}
                      agents={agents}
                      projects={projects ?? []}
                      can={can}
                      tick={tick}
                      zone={prefs.personal?.timezone}
                      onSchedule={(name) =>
                        go(name ? { page: "schedules", name } : { page: "automations" })
                      }
                      onOpenRun={openRun}
                      onOpenAgent={openAgent}
                      // The durable work items were a tab of the Agents hub; this is their way in now.
                      onWorkItems={can("runs:read") ? () => go({ page: "assignments" }) : undefined}
                    />
                  )}
                  {route.page === "monitor" && route.tab === "health" && (
                    <Page title={defaultCopy.health.title}>
                      <Health />
                    </Page>
                  )}
                  {route.page === "monitor" && route.tab !== "health" && (
                    <Monitor
                      tab={route.tab}
                      embeddedRules={route.tab === "rules"}
                      onTab={(tab) => go({ page: "monitor", tab })}
                      alerts={alerts}
                      rules={rules}
                      agents={agents}
                      projects={projects ?? []}
                      canWrite={can("alerts:write")}
                      canAnalytics={can("runs:read")}
                      tick={tick}
                      onChanged={loadAlerts}
                      onOpenRun={openRun}
                      onOpenFired={
                        can("runs:read") ? () => go({ page: "inbox", kind: "alert" }) : undefined
                      }
                      onOpenAlert={
                        can("runs:read")
                          ? (alert) => go({ page: "inbox", alert: alert.id })
                          : undefined
                      }
                      onAsk={
                        canAsk(BUILTIN_ANALYST)
                          ? (ask) => go({ page: "new", agent: BUILTIN_ANALYST, ask })
                          : undefined
                      }
                    />
                  )}
                  {(route.page === "inbox" || route.page === "notifications") &&
                    (can("runs:read") ? (
                      mailbox(route)
                    ) : (
                      <Page title={defaultCopy.notifications.title}>
                        <Problem message={defaultCopy.noPermission} />
                      </Page>
                    ))}
                  {route.page === "library" &&
                    route.section === "catalog" &&
                    can("knowledge:read") && (
                      <Catalog
                        canWrite={can("knowledge:write")}
                        query={route.catalogQuery}
                        onFilter={(catalogQuery) =>
                          go({
                            page: "library",
                            section: "catalog",
                            catalogQuery: catalogQuery || undefined,
                          })
                        }
                      />
                    )}
                  {(route.page === "knowledge" || route.page === "corpus") &&
                    (can("knowledge:read") ? (
                      route.page === "knowledge" ? (
                        <KnowledgePage
                          sources={sources}
                          canWrite={can("knowledge:write")}
                          onOpen={(name) => go({ page: "corpus", name, tab: "sources" })}
                        />
                      ) : (
                        <CorpusPage
                          key={route.name}
                          name={route.name}
                          tab={route.tab}
                          q={route.q}
                          sources={sources}
                          agents={agents.map((agent) => agent.spec.name)}
                          viewer={me.principal.subject}
                          canWrite={can("knowledge:write")}
                          onTab={(tab) => go({ page: "corpus", name: route.name, tab })}
                          onSearch={(q) =>
                            go(
                              { page: "corpus", name: route.name, tab: "search", q },
                              { replace: true },
                            )
                          }
                          onBack={() => go({ page: "knowledge" })}
                          onOpenSource={(source) =>
                            go({ page: "context", source, corpus: route.name })
                          }
                          onMissing={openOldSource}
                          onSourcesChanged={loadSources}
                        />
                      )
                    ) : (
                      <Page title={defaultCopy.corpora.title}>
                        <Problem message={defaultCopy.noPermission} />
                      </Page>
                    ))}
                  {route.page === "knowledge-graph" &&
                    (can("knowledge:read") ? (
                      <WorkspaceGraph
                        viewer={me.principal.subject}
                        onBack={() => go({ page: "knowledge" })}
                        onOpenCorpus={(name) => go({ page: "corpus", name, tab: "graph" })}
                      />
                    ) : (
                      <Page title={defaultCopy.corpora.graph.workspaceTitle}>
                        <Problem message={defaultCopy.noPermission} />
                      </Page>
                    ))}
                  {(route.page === "context" ||
                    (route.page === "library" && route.section === "sources")) && (
                    <Knowledge
                      sources={sources}
                      agents={agents}
                      suites={suites}
                      selected={route.page === "context" ? (route.source ?? null) : null}
                      tab={route.page === "context" ? (route.tab ?? "documents") : "documents"}
                      onSelect={(source, tab) => {
                        const corpus = route.page === "context" ? route.corpus : undefined;
                        go(
                          source
                            ? { page: "context", source, tab, corpus }
                            : corpus
                              ? { page: "corpus", name: corpus, tab: "sources" }
                              : { page: "knowledge" },
                        );
                      }}
                      back={
                        route.page === "context" && route.corpus
                          ? {
                              label: route.corpus,
                              onClick: () =>
                                go({ page: "corpus", name: route.corpus ?? "", tab: "sources" }),
                            }
                          : undefined
                      }
                      canWrite={can("knowledge:write")}
                      canEval={can("evals:write")}
                      canRun={can("runs:write")}
                      onChanged={loadSources}
                      onSuitesChanged={loadSuites}
                      onOpenAgent={(name) => openAgent(name, "context")}
                      onOpenThread={openThread}
                    />
                  )}
                  {(route.page === "agents" ||
                    (route.page === "customize" && route.section === "agents")) && (
                    <Agents
                      operational
                      agents={agents}
                      runs={runs}
                      stats={stats}
                      workspaceDefault={workspaceDefault}
                      homes={homes}
                      tree={projects ?? []}
                      personalProject={me.personal_project}
                      canWrite={can("agents:write")}
                      onOpen={(name) => openAgent(name)}
                      onNew={() => openAgent(null)}
                      onBuild={can("agents:write") ? () => openAgent(null) : undefined}
                    />
                  )}
                  {(route.page === "agent-create" ||
                    (route.page === "agent" && route.name === null)) &&
                    (can("agents:write") ? (
                      <AgentCreate
                        template={route.page === "agent-create" ? route.template : undefined}
                        agents={agents}
                        builder={agentShown(BUILTIN_BUILDER)}
                        onPick={(template) => go({ page: "agent-create", template })}
                        onBack={() => go({ page: "agents" })}
                        onCreated={(made) => {
                          setAgents((all) => [
                            ...all.filter((a) => a.spec.name !== made.spec.name),
                            made,
                          ]);
                          setAgentRead("ready");
                          loadAgents();
                          go({ page: "agent", name: made.spec.name, tab: "home" });
                        }}
                        onDescribe={
                          canAsk(BUILTIN_BUILDER)
                            ? () =>
                                go({
                                  page: "new",
                                  agent: BUILTIN_BUILDER,
                                  ask: "/agent-creator ",
                                })
                            : undefined
                        }
                      />
                    ) : (
                      <Page title={defaultCopy.agentCreate.title}>
                        <Problem message={defaultCopy.noPermission} />
                      </Page>
                    ))}
                  {route.page === "agent-setup" &&
                    (canAsk(BUILTIN_BUILDER) ? (
                      <AgentBuilderStart name={route.name} onOpen={openThread} />
                    ) : (
                      <Page title={defaultCopy.agentSetup.title}>
                        <Problem message={defaultCopy.noPermission} />
                      </Page>
                    ))}
                  {route.page === "agent" &&
                    route.name !== null &&
                    (!editing ? (
                      agentRead === "loading" ? (
                        <Page title={route.name}>
                          <SkeletonRows count={3} />
                        </Page>
                      ) : agentRead === "error" ? (
                        <Page title={defaultCopy.navigation.agents}>
                          <Problem message={defaultCopy.agentOperations.failed} />
                          <button type="button" className={button} onClick={loadAgents}>
                            {defaultCopy.retry}
                          </button>
                        </Page>
                      ) : (
                        <Missing
                          what="agent"
                          name={route.name}
                          onBack={() => go({ page: "agents" })}
                        />
                      )
                    ) : (
                      <AgentDetail
                        operations={
                          route.name ? (
                            <AgentOperations
                              revision={editing?.rev ?? 0}
                              onRun={openRun}
                              name={route.name}
                              canReadRuns={can("runs:read")}
                              canWrite={can("agents:write")}
                            />
                          ) : undefined
                        }
                        key={route.name ?? "new"}
                        revision={editing}
                        tab={route.tab}
                        onTab={(tab) => go({ page: "agent", name: route.name, tab })}
                        agents={agents}
                        sources={sources}
                        suites={suites}
                        rules={rules}
                        alerts={alerts}
                        projects={projectNames}
                        tree={projects ?? []}
                        home={route.name ? homes[route.name] : undefined}
                        personalProject={me.personal_project}
                        stats={route.name ? stats.get(route.name) : undefined}
                        workspaceDefault={workspaceDefault}
                        canWrite={can("agents:write")}
                        canGovern={can("projects:govern")}
                        canLinkSlack={can("clients:write")}
                        builtin={route.name ? builtin.includes(route.name) : false}
                        builderProtected={
                          !route.name || !builderProtected || builderProtected.includes(route.name)
                        }
                        canEval={can("evals:write")}
                        canAlert={can("alerts:write")}
                        canKnowledge={can("knowledge:write")}
                        onBack={() => go({ page: "agents" })}
                        onBuilderSession={canAsk(BUILTIN_BUILDER) ? openThread : undefined}
                        onChanged={(name) => {
                          loadAgents();
                          go({ page: "agent", name, tab: route.tab }, { replace: true });
                        }}
                        onRulesChanged={loadAlerts}
                        onSuitesChanged={loadSuites}
                        onSourcesChanged={loadSources}
                        onOpenRun={openRun}
                        onOpenSource={(source) => go({ page: "context", source })}
                        onOpenAlerts={() => go({ page: "monitor", tab: "rules" })}
                        onOpenTask={openThread}
                        onHomed={loadAgents}
                        policies={workspace?.model_policies ?? []}
                        viewer={me.principal.subject}
                        onOpenThread={openThread}
                        onRetired={() => {
                          setAgents((all) => all.filter((a) => a.spec.name !== route.name));
                          loadAgents();
                          go({ page: "agents" });
                        }}
                      />
                    ))}
                  {route.page === "directory" && (
                    <DirectoryPage
                      can={can}
                      view={route.view}
                      onView={(view) => go({ page: "directory", tab: "people", view })}
                      me={me}
                      prefs={prefsRead === "read" ? prefs : null}
                      onPrefs={setPrefs}
                    />
                  )}
                  {route.page === "files" &&
                    (can("runs:read") || can("artifacts:read") || can("knowledge:read")) && (
                      <FilesPage
                        route={route}
                        projects={projects ?? []}
                        viewer={me.principal.subject}
                        personalProject={me.personal_project}
                        can={can}
                        agents={agents.map((a) => a.spec.name)}
                        sources={sources}
                        workspaceName={workspaceName}
                        signal={tick}
                        onNavigate={(next, opts) => go(next, opts)}
                        onOpenCorpus={(name) => go({ page: "corpus", name, tab: "sources" })}
                        onOpenRun={openRun}
                        onOpenThread={openThread}
                        onOpenArtifact={(file) =>
                          go({
                            page: "conversation",
                            id: file.thread,
                            panel: "deliverables",
                            artifact: file.id,
                          })
                        }
                        onStart={can("runs:write") ? (ask) => go({ page: "new", ask }) : undefined}
                      />
                    )}
                  {(route.page === "connections" ||
                    (route.page === "customize" &&
                      ["connections", "tools"].includes(route.section))) && (
                    <Connections
                      provider={route.provider}
                      scope={route.page === "connections" ? route.scope : undefined}
                      canConnect={can(CONNECT_PERMISSION)}
                      canWrite={can("clients:write")}
                      onOpen={(provider, scope) =>
                        go({ page: "connections", provider, scope }, { replace: true })
                      }
                      onNavigate={go}
                    />
                  )}
                  {route.page === "repositories" && (
                    <GitHubRepositories
                      client={route.client}
                      repo={route.repo}
                      canWrite={can("clients:write")}
                      importProjects={
                        can("projects:write")
                          ? (projects ?? [])
                              .filter((project) => project.actions.includes("notes"))
                              .map((project) => ({
                                name: project.name || "~",
                                label: project.title || project.name || workspaceName,
                              }))
                          : undefined
                      }
                      onNavigate={go}
                    />
                  )}
                  {route.page === "settings" && (
                    <Settings
                      onNavigate={go}
                      me={me}
                      prefs={prefs}
                      prefsRead={prefsRead}
                      workspace={workspace}
                      agents={agents}
                      canAdmin={can("agents:write")}
                      section={route.section}
                      onSection={openSettings}
                      onPrefs={setPrefs}
                      onWorkspace={setWorkspace}
                      projects={projectNames}
                      limitDraft={route.draft}
                      setupStep={route.step}
                      openEvent={route.event}
                      onAgentsChanged={loadAgents}
                    />
                  )}
                </>
              );
              const label = settingsPageLabel(route);
              return label ? (
                <SettingsFrame me={me} active={label} onSection={openSettings} onNavigate={go}>
                  {pages}
                </SettingsFrame>
              ) : (
                pages
              );
            })()}
          </PageChrome.Provider>
        </main>
        <div id="humagen-inspector-dock" className="humagen-inspector-dock" />
      </div>
    </Shared>
  );
}

/** What every view in the console reads once: agents' profiles, and the reader's marks. */
function Shared({
  profiles,
  marks,
  children,
}: {
  profiles: ContextType<typeof AgentProfiles>;
  marks: ContextType<typeof SharedMarks>;
  children: ReactNode;
}) {
  return (
    <AgentProfiles.Provider value={profiles}>
      <SharedMarks value={marks}>{children}</SharedMarks>
    </AgentProfiles.Provider>
  );
}

/** A link to something that is not there: deleted, renamed, or never readable. */
function Missing({ what, name, onBack }: { what: string; name: string; onBack: () => void }) {
  return (
    <Page
      title={`No ${what} named ${name}`}
      lede={`It may have been deleted, or you may not be allowed to see it.`}
      back={{ label: `All ${what === "agent" ? "agents" : "projects"}`, onClick: onBack }}
    >
      {null}
    </Page>
  );
}
