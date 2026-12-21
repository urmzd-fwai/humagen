import { defaultCopy } from "@humagen/components";
import {
  CheckIcon,
  DiffIcon,
  EllipsisIcon,
  FolderIcon,
  LayersIcon,
  ListChecksIcon,
  MonitorIcon,
  ServerIcon,
  TerminalIcon,
  ZapIcon,
} from "@humagen/renderweb";
import {
  type ComponentType,
  createContext,
  type ReactNode,
  useContext,
  useEffect,
  useRef,
  useState,
} from "react";
import { ApiError, call } from "./api.ts";
import { menuRow, Popover } from "./ui.tsx";
import { workspaceFiles } from "./workspace-files.ts";

const words = defaultCopy.sessionPanel;

/**
 * A header control that folds into ⋯ on a phone, where the header keeps its
 * title and two controls (docs/reference/ui-review.md, Page actions). The
 * header still draws it on a wider screen.
 */
export interface FoldedControl {
  id: string;
  label: string;
  /** Drawn at the header's size there, and at the menu's in ⋯. */
  icon: ComponentType<{ size?: number }>;
  onSelect: () => void;
  /** Keep this row out of the menu on desktop, even beside a narrow pane. */
  phoneOnly?: boolean;
}

/** The header's controls that ⋯ also lists on a phone. */
export const PhoneFolded = createContext<readonly FoldedControl[]>([]);

/**
 * A view of the session a person can open from its header: the panel
 * (Details), a workbench tab, a tab of the Workspace pane, the session's
 * or the background work it carries.
 */
export type SessionView =
  | "details"
  | "terminal"
  | "changes"
  | "browser"
  | "files"
  | "computers"
  | "artifacts"
  | "background";

type Icon = ComponentType<{ size?: number }>;

const icon: Record<SessionView, Icon> = {
  details: ListChecksIcon,
  terminal: TerminalIcon,
  changes: DiffIcon,
  browser: MonitorIcon,
  files: FolderIcon,
  computers: ServerIcon,
  artifacts: LayersIcon,
  background: ZapIcon,
};

/** The views with a button of their own in the header, after Details, on a wide header. */
export const PRIMARY_VIEWS = ["files", "changes", "terminal", "browser"] as const;
/** The views in the More Views menu. On a phone the primary ones join them there. */
export const SECONDARY_VIEWS = ["computers", "artifacts", "background"] as const;
/** The views that are tabs of the workbench, which a folded header's Details stands for. */
const WORKBENCH_VIEWS: readonly SessionView[] = [
  "details",
  "computers",
  "changes",
  "terminal",
  "browser",
];

/**
 * The header's width, inside its padding, under which it folds to Details and
 * More Views. A docked session pane leaves the conversation room for it
 * (`--conversation-floor` in styles.css).
 */
export const HEADER_FOLD_PX = 520;

const focus =
  "rounded-aui text-aui-muted hover:bg-aui-hover hover:text-aui-fg focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-aui-accent aria-pressed:bg-aui-hover aria-pressed:text-aui-fg";
const headerIcon = `inline-flex size-9 shrink-0 pointer-coarse:size-11 items-center justify-center ${focus}`;

/**
 * The header's view controls, in a fixed order: Details, then Files,
 * Changes, Terminal and Browser, then More Views with the rest. Each is pressed
 * while its view is open, and pressing it again closes the pane. In a narrow header
 * only Details and More Views show, and the menu holds every view; there Details
 * stands for the whole workbench, so it is pressed while any of its tabs is open
 * (the pane's own strip shows which) and pressing it closes the pane. A view
 * open with no control of its own in the header, such as the Workspace's
 * Files in a narrow header or its Artifacts at any width, is held by More
 * Views: it reads pressed and is named for it ("More Views: Artifacts"), and
 * its row in the menu is marked current, as on a phone in the session's menu.
 */
export function SessionViews({
  active,
  progress,
  onOpen,
  onClose,
  hidden = [],
  disabled = {},
  phoneMenu,
}: {
  phoneMenu?: (views: (close: () => void) => ReactNode) => ReactNode;
  /** Views that cannot open here, with why: said on hover and read out, and the control does nothing. */
  disabled?: Partial<Record<SessionView, string>>;
  /** The view open beside the thread, if one of these is. */
  active?: SessionView;
  /** Calls running or waiting on a person, shown on Details; highlighted while working. */
  progress?: { open: number; working: boolean };
  onOpen: (view: SessionView) => void;
  onClose: () => void;
  /** Views the reader cannot use here, left out. */
  hidden?: readonly SessionView[];
}) {
  const shows = (v: SessionView) => !hidden.includes(v);
  const folded = useContext(PhoneFolded);
  const group = useRef<HTMLDivElement>(null);
  const [compact, setCompact] = useState(() => window.innerWidth < 768);
  useEffect(() => {
    const header = group.current?.closest(".humagen-conversation-header");
    if (!header) return;
    const update = (width: number) =>
      setCompact((width > 0 && width < HEADER_FOLD_PX) || window.innerWidth < 768);
    // The width inside the padding, as the observer reports it, so a resize
    // that leaves the header's width alone does not fold it the other way.
    const onResize = () => {
      const style = getComputedStyle(header);
      update(
        header.clientWidth -
          (parseFloat(style.paddingLeft) || 0) -
          (parseFloat(style.paddingRight) || 0),
      );
    };
    onResize();
    const observer = new ResizeObserver(([entry]) => {
      if (entry) update(entry.contentRect.width);
    });
    observer.observe(header);
    window.addEventListener("resize", onResize);
    return () => {
      observer.disconnect();
      window.removeEventListener("resize", onResize);
    };
  }, []);
  // A control that cannot open says why when pressed, as a touch screen has no hover.
  const [said, setSaid] = useState<string>();
  useEffect(() => {
    if (!said) return;
    const t = setTimeout(() => setSaid(undefined), 6000);
    return () => clearTimeout(t);
  }, [said]);
  // Folded, the strip in the pane switches tabs and Details stands for them all.
  const detailsOn = compact ? !!active && WORKBENCH_VIEWS.includes(active) : active === "details";
  // The view open that has no control of its own in the header: More Views holds it.
  const held =
    active &&
    shows(active) &&
    !detailsOn &&
    (compact || !(PRIMARY_VIEWS as readonly SessionView[]).includes(active))
      ? active
      : undefined;
  const toggle = (v: SessionView) => {
    const off = disabled[v];
    if (off) return setSaid(off);
    setSaid(undefined);
    const on = v === "details" ? detailsOn : active === v;
    return on ? onClose() : onOpen(v);
  };
  const viewRows = (close: () => void) => (
    <>
      {[...(compact ? PRIMARY_VIEWS : []), ...SECONDARY_VIEWS].filter(shows).map((v) => {
        const Mark = icon[v];
        const off = disabled[v];
        const body = (
          <>
            <Mark size={16} />
            <span className="flex min-w-0 flex-1 flex-col">
              <span>{words.view[v]}</span>
              {off && (
                <span className={phoneMenu ? "sr-only" : "text-aui-muted text-aui-xs"}>{off}</span>
              )}
            </span>
            {v === held && <CheckIcon size={16} aria-hidden className="shrink-0" />}
          </>
        );
        const cls = menuRow();
        return (
          <button
            key={v}
            type="button"
            role="menuitem"
            data-session-view={v}
            className={`${cls} aria-disabled:opacity-60`}
            aria-current={v === held ? "true" : undefined}
            aria-disabled={off ? true : undefined}
            onClick={() => {
              close();
              if (off) return setSaid(off);
              onOpen(v);
            }}
          >
            {body}
          </button>
        );
      })}
      {compact &&
        folded.map((f) => (
          <button
            key={f.id}
            type="button"
            role="menuitem"
            data-folded-control={f.id}
            className={`${menuRow()} ${f.phoneOnly ? "md:hidden" : ""}`}
            onClick={() => {
              close();
              f.onSelect();
            }}
          >
            <f.icon size={16} />
            <span className="min-w-0 flex-1">{f.label}</span>
          </button>
        ))}
    </>
  );
  return (
    // biome-ignore lint/a11y/useSemanticElements: a fieldset would restyle the header; the group names the controls
    <div
      ref={group}
      data-session-switcher={compact ? "folded" : "wide"}
      role="group"
      aria-label={words.views}
      className="relative flex items-center gap-0.5"
    >
      <p
        role="status"
        data-testid="view-unavailable"
        className={
          said
            ? "absolute top-full right-0 z-30 mt-2 w-72 max-w-[calc(100vw-2rem)] rounded-aui border border-aui-border bg-aui-bg px-3 py-2 text-aui-sm text-aui-fg shadow-lg"
            : "sr-only"
        }
      >
        {said}
      </p>
      <button
        type="button"
        data-session-details
        data-working={progress?.working ? "" : undefined}
        className={`${headerIcon} gap-0.5 ${progress?.working ? "text-aui-accent" : ""}`}
        aria-label={defaultCopy.details.open(progress?.open ?? 0)}
        title={defaultCopy.details.open(progress?.open ?? 0)}
        aria-pressed={detailsOn}
        onClick={() => toggle("details")}
      >
        <ListChecksIcon size={18} />
        {!!progress?.open && <span className="text-aui-xs tabular-nums">{progress.open}</span>}
      </button>
      {!compact &&
        PRIMARY_VIEWS.filter(shows).map((v) => {
          const Mark = icon[v];
          return (
            <button
              key={v}
              type="button"
              data-session-view={v}
              className={`${headerIcon} aria-disabled:cursor-not-allowed aria-disabled:opacity-40 aria-disabled:hover:bg-transparent`}
              aria-label={words.view[v]}
              title={disabled[v] ?? words.view[v]}
              aria-description={disabled[v]}
              aria-disabled={disabled[v] ? true : undefined}
              aria-pressed={active === v}
              onClick={() => toggle(v)}
            >
              <Mark size={18} />
            </button>
          );
        })}
      {phoneMenu ? (
        phoneMenu(viewRows)
      ) : (
        <Popover
          // Named and drawn pressed for the view it holds, as that view's own control would be.
          label={held ? `${words.more}: ${words.view[held]}` : words.more}
          popup="menu"
          align="right"
          narrow
          className={`${headerIcon} ${held ? "bg-aui-hover text-aui-fg" : ""}`}
          button={<EllipsisIcon size={18} />}
        >
          {(close) => (
            <div role="menu" aria-label={words.more} className="flex min-w-52 flex-col">
              {viewRows(close)}
            </div>
          )}
        </Popover>
      )}
    </div>
  );
}

/** Whether a session's browser can be acted on (`GET /api/v1/sessions/{id}/browser`). */
export interface BrowserAvailability {
  available: boolean;
  providers?: string[];
  reason?: string;
}

/**
 * Which of the header's views cannot open for this session, and why: the
 * Terminal where the deployment runs tools on the server or the sandbox
 * cannot be reached, and the Browser where the session's agent has none.
 * Read when the session's page opens.
 */
export function useUnavailableViews(
  thread: string,
  isSession: boolean,
  api: {
    sandboxes: (thread: string) => Promise<{ session: { isolated: boolean; commands: boolean } }>;
    browser: (thread: string) => Promise<BrowserAvailability>;
  } = {
    sandboxes: workspaceFiles.sandboxes,
    browser: (id) =>
      call<BrowserAvailability>("GET", `/api/v1/sessions/${encodeURIComponent(id)}/browser`),
  },
): Partial<Record<SessionView, string>> {
  const [off, setOff] = useState<Partial<Record<SessionView, string>>>({});
  const u = words.unavailable;
  // biome-ignore lint/correctness/useExhaustiveDependencies: read once per session.
  useEffect(() => {
    let on = true;
    setOff({});
    api.sandboxes(thread).then(
      (b) =>
        on &&
        setOff((o) => ({
          ...o,
          terminal: !b.session.isolated && !b.session.commands ? u.terminalHost : undefined,
        })),
      () => on && setOff((o) => ({ ...o, terminal: u.terminalUnreachable })),
    );
    if (!isSession) setOff((o) => ({ ...o, browser: u.browser }));
    else
      api.browser(thread).then(
        (b) => on && setOff((o) => ({ ...o, browser: b.available ? undefined : u.browser })),
        (e) =>
          on &&
          setOff((o) => ({
            ...o,
            browser: e instanceof ApiError && e.status === 404 ? u.browser : u.browserUnknown,
          })),
      );
    return () => {
      on = false;
    };
  }, [thread, isSession]);
  return off;
}
