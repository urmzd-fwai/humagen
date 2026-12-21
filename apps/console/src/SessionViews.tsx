import { defaultCopy } from "@humagen/components";
import {
  CheckIcon,
  DiffIcon,
  EllipsisIcon,
  FolderIcon,
  LayersIcon,
  ListChecksIcon,
  MonitorIcon,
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
import { menuRow, Popover } from "./ui.tsx";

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
  | "changes"
  | "files"
  | "computers"
  | "artifacts"
  | "background";

type Icon = ComponentType<{ size?: number }>;

const icon: Record<SessionView, Icon> = {
  details: ListChecksIcon,
  changes: DiffIcon,
  files: FolderIcon,
  computers: MonitorIcon,
  artifacts: LayersIcon,
  background: ZapIcon,
};

/** The views with a button of their own in the header, after Details, on a wide header. */
export const PRIMARY_VIEWS = ["files", "changes", "computers"] as const;
/** The views in the More Views menu. On a phone the primary ones join them there. */
export const SECONDARY_VIEWS = ["artifacts", "background"] as const;
/** The views that are tabs of the workbench, which a folded header's Details stands for. */
const WORKBENCH_VIEWS: readonly SessionView[] = ["details", "computers", "changes"];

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
 * Changes and Computers, then More Views with the rest. Each is pressed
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
  phoneMenu,
}: {
  phoneMenu?: (views: (close: () => void) => ReactNode) => ReactNode;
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
    const on = v === "details" ? detailsOn : active === v;
    return on ? onClose() : onOpen(v);
  };
  const viewRows = (close: () => void) => (
    <>
      {[...(compact ? PRIMARY_VIEWS : []), ...SECONDARY_VIEWS].filter(shows).map((v) => {
        const Mark = icon[v];
        const body = (
          <>
            <Mark size={16} />
            <span className="flex min-w-0 flex-1 flex-col">
              <span>{words.view[v]}</span>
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
            className={cls}
            aria-current={v === held ? "true" : undefined}
            onClick={() => {
              close();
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
              className={headerIcon}
              aria-label={words.view[v]}
              title={words.view[v]}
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
