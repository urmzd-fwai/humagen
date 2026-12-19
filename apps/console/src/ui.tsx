import { defaultCopy } from "@humagen/components";
import {
  CheckIcon,
  EllipsisIcon,
  EllipsisVerticalIcon,
  PlusIcon,
  SearchIcon,
  Tooltip,
  XIcon,
} from "@humagen/renderweb";
import { AgentInitials, AgentOrb, type OrbState, usePresence } from "@humagen/web";
import { createPortal } from "react-dom";
import { agentHue, requestAgentHue, subscribeHues } from "./agentHues.ts";
import { agentShown, brandShown } from "./branding.ts";

export { Presence, usePresence } from "@humagen/web";

import { buttonVariants } from "@humagen/renderweb/ui/button";
import { inputClass } from "@humagen/renderweb/ui/input";
import { NativeSelect } from "@humagen/renderweb/ui/native-select";
import {
  type CSSProperties,
  createContext,
  Fragment,
  type InputHTMLAttributes,
  type ReactNode,
  type PointerEvent as ReactPointerEvent,
  type RefObject,
  useContext,
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  useSyncExternalStore,
} from "react";
import type { Run } from "./adapter.ts";
import { skillRefs } from "./commands.ts";
import { dollars } from "./format.ts";
import { EDGE_PX, FADE_PX, moreOf, nudgeInto, revealAt } from "./layout.ts";
import { href } from "./route.ts";

// Single-line sizing must not override a multiline editor's rows or minimum on touch.
export const field = `${inputClass} humagen-field`;
export const filterHeight = "h-9";
const picker = defaultCopy.picker;

// A button's label stays on one line: the button is one line tall.
export const button = buttonVariants({ variant: "outline" });

export const primary = buttonVariants();

// Some touch browsers defer :active until the tap ends. Touch pointers
// implicitly capture the target, including when a scroll cancels the tap.
function endPress(event: ReactPointerEvent<HTMLButtonElement>) {
  delete event.currentTarget.dataset.touchPress;
}
export const composerTouchFeedback = {
  onPointerDown(event: ReactPointerEvent<HTMLButtonElement>) {
    if (event.pointerType === "touch") event.currentTarget.dataset.touchPress = "";
  },
  onPointerUp: endPress,
  onPointerCancel: endPress,
  onLostPointerCapture: endPress,
};

/** The composer and its footer use the same icon button geometry. */
export const composerIconControl =
  "inline-flex size-8 shrink-0 items-center justify-center rounded-aui pointer-coarse:size-11 transition-colors hover:bg-aui-hover focus-visible:outline-2 focus-visible:outline-aui-accent";

export function Label({
  text,
  hint,
  children,
}: {
  text: string;
  hint?: string;
  children: ReactNode;
}) {
  return (
    <label className="flex flex-col gap-1">
      <span className="text-aui-xs font-medium text-aui-muted">{text}</span>
      {children}
      {hint && <span className="text-aui-2xs text-aui-muted">{hint}</span>}
    </label>
  );
}

/** A problem said plainly, with a way out beside it when there is one, such as Retry. */
export function Problem({
  message,
  action,
  beside = false,
}: {
  message: string | null;
  action?: ReactNode;
  /** Keep the action on the message's row at any width: for an icon, which never needs a line of its own. */
  beside?: boolean;
}) {
  if (!message) return null;
  return (
    <p
      role="alert"
      className={`rounded-aui border border-aui-bad/40 bg-aui-bad/10 px-3 py-2 text-aui-sm text-aui-fg${action ? ` flex items-center justify-between gap-x-3 gap-y-1${beside ? "" : " flex-wrap"}` : ""}`}
    >
      {action ? <span className="min-w-0">{message}</span> : message}
      {action}
    </p>
  );
}

/**
 * The one empty state (DES-165): a title and at most one action, the way back
 * to filling it. A page or a whole view that holds nothing uses the default,
 * a display title with an optional line under it; a list inside a section, a
 * sheet or a card uses `inline`, one muted line. Never draw an empty state as
 * a bare `<p>`: `consolidation-guard.test.ts` fails on one.
 */
export function Empty({
  title,
  children,
  action,
  inline = false,
}: {
  title: string;
  /** One line under the title, such as what fills it. Not for `inline`. */
  children?: ReactNode;
  /** The one action, such as Add Source: a button or a link styled as one. */
  action?: ReactNode;
  /** One muted line, for a list inside a section rather than a whole view. */
  inline?: boolean;
}) {
  if (inline)
    return action ? (
      <div data-empty className="flex flex-col items-start gap-3">
        <p className="text-aui-sm text-aui-muted">{title}</p>
        {action}
      </div>
    ) : (
      <p data-empty className="text-aui-sm text-aui-muted">
        {title}
      </p>
    );
  return (
    <div data-empty className="flex flex-col items-start gap-1 py-10">
      <p className="humagen-display text-aui-lg font-medium text-aui-fg">{title}</p>
      {children && <p className="max-w-md text-aui-sm text-aui-muted">{children}</p>}
      {action && <div className="pt-3">{action}</div>}
    </div>
  );
}

const statusTone: Record<Run["status"], string> = {
  accepted: "bg-aui-neutral",
  running: "bg-aui-info",
  parked: "bg-aui-warn",
  completed: "bg-[var(--humagen-ink)]",
  failed: "bg-aui-bad",
  // Stopped from outside is not a failure, so it is not red.
  stopped: "bg-[var(--humagen-ink-faint)]",
};

const statusWord: Record<Run["status"], string> = {
  accepted: "Queued",
  running: "Running",
  parked: "Waiting",
  completed: "Done",
  failed: "Failed",
  stopped: "Stopped",
};

/** Status as a dot plus a word, so it never depends on color alone. */
export function Status({ status }: { status: Run["status"] }) {
  return (
    <span className="inline-flex items-center gap-1.5 text-aui-xs text-aui-muted">
      <span aria-hidden className={`size-1.5 rounded-full ${statusTone[status]}`} />
      {statusWord[status]}
    </span>
  );
}

export function Chip({ children }: { children: ReactNode }) {
  return (
    <span className="inline-flex min-h-5 max-w-full shrink-0 items-center rounded-full border border-aui-border px-2 py-0.5 text-aui-2xs text-aui-muted">
      <span className="min-w-0 truncate">{children}</span>
    </span>
  );
}

// Formatting with no React in it lives in format.ts, so plain modules and their tests can use it too.
export { ago, answeredAt, cause, elapsed, isEnded, took, usd } from "./format.ts";

/**
 * Every page sits in the same left-aligned column, so the title and the first
 * row of content start at the same place wherever a person goes.
 */
/** One choice offered by PickMany. */
export interface Pickable {
  value: string;
  label: string;
  hint?: string;
  mark?: ReactNode;
}

/**
 * A set picked from a list that may be long: what is picked shows as chips, and
 * more are added from a searchable list. It stays usable at five options or five
 * hundred, where a switch per option does not.
 */
export function PickMany({
  label,
  add = "Add",
  options,
  value,
  disabled,
  empty,
  onChange,
  aside,
}: {
  label: string;
  /** The add button's words. */
  add?: string;
  options: Pickable[];
  value: string[];
  disabled?: boolean;
  /** What to say when nothing is picked. */
  empty?: string;
  onChange: (next: string[]) => void;
  /** What a picked row shows before its ×, such as a choice it has; it wraps under the name when narrow. */
  aside?: (value: string) => ReactNode;
}) {
  const [query, setQuery] = useState("");
  const byValue = new Map(options.map((o) => [o.value, o]));
  const q = query.trim().toLowerCase();
  const rest = options.filter(
    (o) =>
      !value.includes(o.value) && (!q || `${o.label} ${o.hint ?? ""}`.toLowerCase().includes(q)),
  );
  return (
    <div className="flex flex-col gap-2">
      {value.length === 0 ? (
        <p className="text-aui-sm text-aui-muted">{empty ?? "None yet."}</p>
      ) : (
        <ul aria-label={label} className="flex flex-col">
          {value.map((v) => {
            const o = byValue.get(v);
            return (
              <li
                key={v}
                className={`flex items-center gap-3 border-aui-border border-t py-2 first:border-t-0 ${aside ? "flex-wrap gap-y-1.5" : ""}`}
              >
                {o?.mark}
                <span className={`min-w-0 flex-1 ${aside ? "basis-48" : ""}`}>
                  <span className="block truncate text-aui-sm text-aui-fg">{o?.label ?? v}</span>
                  {o?.hint && (
                    <span className="block truncate text-aui-xs text-aui-muted">{o.hint}</span>
                  )}
                  {!o && (
                    <span className="block text-aui-xs text-aui-muted">No longer exists.</span>
                  )}
                </span>
                {aside && <span className="flex items-center gap-2">{aside(v)}</span>}
                {!disabled && (
                  // A quiet × beside each one: a list of picks is not a column of buttons.
                  <button
                    type="button"
                    className="inline-flex size-7 shrink-0 items-center justify-center rounded-aui text-aui-muted hover:bg-aui-hover hover:text-aui-fg focus-visible:outline-2 focus-visible:outline-aui-accent pointer-coarse:size-11"
                    aria-label={`Remove ${o?.label ?? v}`}
                    title={`Remove ${o?.label ?? v}`}
                    onClick={() => onChange(value.filter((x) => x !== v))}
                  >
                    <XIcon size={14} />
                  </button>
                )}
              </li>
            );
          })}
        </ul>
      )}
      {!disabled && options.some((o) => !value.includes(o.value)) && (
        <Popover
          label={`${add}: ${label}`}
          className={`${button} self-start`}
          button={
            <>
              <PlusIcon size={14} />
              {add}
            </>
          }
        >
          {(close) => (
            <div className="flex max-h-[min(24rem,60vh)] flex-col gap-1">
              <input
                // biome-ignore lint/a11y/noAutofocus: the list opened because the person asked to pick
                autoFocus
                type="search"
                aria-label={picker.findIn(label)}
                placeholder={picker.find}
                className={`${field} h-8`}
                value={query}
                onChange={(e) => setQuery(e.target.value)}
              />
              <ul className="aui-scroll flex flex-col overflow-y-auto">
                {rest.length === 0 && (
                  <li className="px-2.5 py-2 text-aui-xs text-aui-muted">
                    {picker.nothingMatches}
                  </li>
                )}
                {rest.map((o) => (
                  <li key={o.value}>
                    <button
                      type="button"
                      onClick={() => {
                        onChange([...value, o.value]);
                        setQuery("");
                        close();
                      }}
                      className="flex w-full items-center gap-2 rounded-aui px-2.5 py-1.5 text-left hover:bg-aui-hover focus-visible:outline-2 focus-visible:outline-aui-accent"
                    >
                      {o.mark}
                      <span className="min-w-0 flex-1">
                        <span className="block truncate text-aui-sm text-aui-fg">{o.label}</span>
                        {o.hint && (
                          <span className="block truncate text-aui-xs text-aui-muted">
                            {o.hint}
                          </span>
                        )}
                      </span>
                    </button>
                  </li>
                ))}
              </ul>
            </div>
          )}
        </Popover>
      )}
    </div>
  );
}

/** The one style for a page's title and the line under it, wherever a page draws its own header. */
export const pageTitle =
  "humagen-display truncate text-[1.875rem] leading-[1.15] font-semibold text-aui-fg";
export const pageLede = "max-w-[62ch] pt-1.5 text-aui-sm text-aui-muted";

/**
 * The one look of a tab strip, for a page's own tabs (Tabs) and a hub's
 * (WorkspaceTabs): the strip sits at the top of the page's column on a rule
 * as wide as the column, and the open tab is underlined in the accent.
 */
export const tabStrip = "humagen-strip humagen-tabs aui-scroll relative flex gap-1 overflow-x-auto";
export const tabRule = "pointer-events-none absolute inset-x-0 bottom-0 border-aui-border border-b";
/**
 * A page's tabs and its actions on one row. The row draws the one rule under both, as the
 * hub's tab row does, and hides the rule `Tabs` draws for itself, so the line does not
 * stop where the actions begin. The row does not wrap: the tabs scroll instead, so the
 * chosen tab's line always sits on the rule.
 */
const tabRowWithActions = "relative flex min-w-0 items-center [&_[data-tab-rule]]:hidden";
export const tabItem =
  "inline-flex h-10 pointer-coarse:h-11 shrink-0 items-center gap-1.5 whitespace-nowrap border-transparent border-b-2 px-3 text-aui-sm text-aui-muted transition-colors hover:text-aui-fg focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-aui-accent aria-selected:border-aui-accent aria-selected:text-aui-fg aria-[current=page]:border-aui-accent aria-[current=page]:text-aui-fg";
/**
 * A pointer's click on a tab or a navigation item leaves no focus on it: the
 * item stays on screen, and Chrome draws its keyboard ring at the next key
 * pressed. Enter and Space click with no detail, so a keyboard keeps focus.
 */
export const dropPointerFocus = (e: { detail: number; currentTarget: HTMLElement }) => {
  if (e.detail > 0) e.currentTarget.blur();
};
/** A conversation's or a project's title row, as the shell's bar holds it on a phone. */
export const barHeader = "humagen-conversation-header grid items-center gap-x-2";
/** The page column a hub's tab strip shares with the page under it. */
export const pageColumn = "mx-auto w-full max-w-[68rem] px-5 md:px-10";

/** The open hub tab and the phone shell's host for page headers. */
export const PageChrome = createContext<{
  hubLabel?: string;
  hubActions?: HTMLElement | null;
  bar?: HTMLElement | null;
}>({});

/** What heads a page: in the shell's bar on a phone (`phone`), in the page itself anywhere else. */
export function InBar({ phone, children }: { phone: ReactNode; children?: ReactNode }) {
  const { bar } = useContext(PageChrome);
  return bar && phone != null ? createPortal(phone, bar) : children;
}

/** One step of a page's path: its name and the way there. */
export type Crumb = { label: string; onClick: () => void };
export function Page({
  title,
  lede,
  icon,
  meta,
  crumbs,
  back,
  actions,
  tabs,
  sections,
  layout,
  start,
  narrow,
  wide,
  children,
}: {
  title: ReactNode;
  /** One or two lines on what the page is for. */
  lede?: ReactNode;
  /** Drawn before the title: an agent's orb, a folder. */
  icon?: ReactNode;
  /** A short line under the title: a revision, a status, who made it. */
  meta?: ReactNode;
  /** Where the page sits in a tree, as plain links from the top down, under the meta line. */
  crumbs?: ReactNode;
  /**
   * Where the page sits: a link back to the list it came from, or the whole
   * path to it (Agents / Humagen), each step a link, then the title.
   */
  back?: Crumb | readonly Crumb[];
  /** The page's own actions. The primary one goes last. */
  actions?: ReactNode;
  /** The page's own sticky tabs. */
  tabs?: ReactNode;
  /** Item sections, shown beside the content or in a phone menu. */
  sections?: PageSections;
  /** Conversation controls share a row with its left-aligned title. */
  layout?: "conversation";
  /** The project control, at the leading edge of a conversation. */
  start?: ReactNode;
  /** A reading width, for forms and settings. */
  narrow?: boolean;
  /** Kept for callers. Pages share one width now. */
  wide?: boolean;
  children: ReactNode;
}) {
  const { hubLabel, hubActions } = useContext(PageChrome);
  if (layout === "conversation") {
    const head = (
      <>
        <div className="humagen-conversation-title min-w-0">
          <div className="flex min-w-0 items-center gap-2">
            {start}
            <h1
              className="min-w-0 flex-1 truncate text-aui-base font-semibold leading-6 text-aui-fg"
              title={typeof title === "string" ? title : undefined}
            >
              {title}
            </h1>
          </div>
          {meta && (
            // On a phone the header is one line; where it is and who is in it move to its menu.
            <div className="mt-1 flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1 text-aui-xs text-aui-muted empty:hidden max-md:hidden">
              {meta}
            </div>
          )}
        </div>
        <div className="humagen-conversation-actions flex min-w-0 items-center justify-end gap-1">
          {actions}
        </div>
      </>
    );
    return (
      <div className="flex min-h-0 min-w-0 flex-1 flex-col">
        <InBar phone={<header className={`@container/conversation ${barHeader}`}>{head}</header>}>
          <header className="@container/conversation humagen-conversation-header relative z-10 grid shrink-0 items-center gap-x-4 gap-y-2 border-aui-border border-b px-4 py-3 md:px-6 lg:h-[var(--humagen-header-h,4.5rem)]">
            {head}
          </header>
        </InBar>
        {children}
      </div>
    );
  }
  const width = narrow ? "max-w-3xl" : wide ? "max-w-[82rem]" : "max-w-[68rem]";
  const underHub = title === hubLabel;
  const tabbed = !!tabs || (underHub && !back);
  // Keep a heading for assistive technology when tabs supply the visible header.
  const bare = tabbed && !back && !icon && !meta && !crumbs;
  const actionHost = underHub && !back && !tabs ? hubActions : null;
  return (
    <div className="humagen-page aui-scroll min-h-0 flex-1 overflow-y-auto">
      <div
        className={`humagen-page-column @container humagen-fade mx-auto flex w-full ${width} flex-col gap-6 px-5 ${underHub ? "pt-6" : "pt-8"} pb-12 md:px-10`}
      >
        {bare && <h1 className="sr-only">{title}</h1>}
        {actions && actionHost && createPortal(actions, actionHost)}
        {bare && !tabs && !actionHost && actions && (
          <div className="flex min-w-0 max-w-full flex-wrap items-center justify-end gap-2">
            {actions}
          </div>
        )}
        <header className={bare ? "hidden" : "flex flex-col gap-3"}>
          <div className="flex flex-wrap items-start justify-between gap-x-6 gap-y-3">
            <div className="flex min-w-0 items-center gap-3">
              {icon}
              <div className="min-w-0">
                {back && !bare ? (
                  <div className="flex min-w-0 flex-wrap items-baseline gap-x-2">
                    <nav aria-label="Breadcrumb" className="flex shrink-0 items-baseline gap-2">
                      {(Array.isArray(back) ? back : [back as Crumb]).map((crumb, i) => (
                        <span key={`${i}:${crumb.label}`} className="flex items-baseline gap-2">
                          <button
                            type="button"
                            onClick={crumb.onClick}
                            className={`${pageTitle} rounded-aui font-medium text-aui-muted transition-colors hover:text-aui-fg focus-visible:outline-2 focus-visible:outline-aui-accent pointer-coarse:min-h-11`}
                          >
                            {crumb.label}
                          </button>
                          <span
                            aria-hidden
                            className={`${pageTitle} font-normal text-aui-muted/60`}
                          >
                            /
                          </span>
                        </span>
                      ))}
                    </nav>
                    <h1 className={`${pageTitle} min-w-0`}>{title}</h1>
                  </div>
                ) : (
                  !bare && <h1 className={tabbed ? "sr-only" : pageTitle}>{title}</h1>
                )}
                {meta && (
                  <div className="flex flex-wrap items-center gap-x-3 pt-1 text-aui-xs text-aui-muted">
                    {meta}
                  </div>
                )}
                {crumbs && <div className="pt-1.5">{crumbs}</div>}
                {lede && !tabbed && <p className={pageLede}>{lede}</p>}
              </div>
            </div>
            {actions && !actionHost && (
              <div className="flex min-w-0 max-w-full flex-wrap items-center gap-2">{actions}</div>
            )}
          </div>
        </header>
        {tabs && (
          <InBar
            phone={
              bare ? (
                <div className="flex min-w-0 items-center gap-2">
                  <div className="min-w-0 flex-1">{tabs}</div>
                  {actions && <div className="flex shrink-0 items-center gap-2">{actions}</div>}
                </div>
              ) : null
            }
          >
            <div
              data-layer="sticky"
              className="aui-chrome humagen-sticky sticky top-0 z-10 -mx-1 px-1"
            >
              {bare && actions ? (
                <div className={`${tabRowWithActions} gap-x-4`}>
                  <span aria-hidden className={tabRule} />
                  <div className="min-w-0 flex-1">{tabs}</div>
                  <div className="flex min-w-0 shrink items-center justify-end gap-2">
                    {actions}
                  </div>
                </div>
              ) : (
                tabs
              )}
            </div>
          </InBar>
        )}
        {/* The tab strip supplies the divider above its content. */}
        {sections ? (
          <SectionLayout sections={sections}>{children}</SectionLayout>
        ) : tabs ? (
          <div className="flex min-w-0 flex-col gap-6">{children}</div>
        ) : (
          children
        )}
      </div>
    </div>
  );
}

/** An item's sections: which there are, which is open, and how to open another. */
export interface PageSections {
  /** What the list is called for assistive technology: the item's name. */
  label: string;
  value: string;
  items: { id: string; label: string; count?: number }[];
  onChange: (id: string) => void;
}

/**
 * An item's sections beside its content: a list down the left on a wide
 * screen, one menu above the content on a phone. It is navigation, not a
 * second row of tabs: the section open is the page's address.
 */
function SectionLayout({ sections, children }: { sections: PageSections; children: ReactNode }) {
  const open = sections.items.find((i) => i.id === sections.value);
  return (
    <div className="flex min-w-0 flex-col gap-6 md:flex-row md:items-start md:gap-10">
      <nav aria-label={sections.label} className="md:sticky md:top-4 md:w-44 md:shrink-0">
        <ul className="flex flex-col gap-0.5 max-md:hidden">
          {sections.items.map((i) => (
            <li key={i.id}>
              <button
                type="button"
                aria-current={i.id === sections.value ? "page" : undefined}
                onClick={(e) => {
                  dropPointerFocus(e);
                  sections.onChange(i.id);
                }}
                className="flex min-h-8 w-full items-center justify-between gap-2 rounded-aui px-2.5 text-left text-aui-sm text-aui-muted transition-colors hover:bg-aui-hover hover:text-aui-fg focus-visible:outline-2 focus-visible:outline-aui-accent aria-[current=page]:bg-aui-hover aria-[current=page]:font-medium aria-[current=page]:text-aui-fg"
              >
                <span className="truncate">{i.label}</span>
                {i.count !== undefined && i.count > 0 && <Count n={i.count} />}
              </button>
            </li>
          ))}
        </ul>
        <div className="md:hidden">
          <NativeSelect
            aria-label={sections.label}
            value={sections.value}
            onChange={(e) => sections.onChange(e.target.value)}
            className="h-11 rounded-aui bg-transparent text-aui-sm text-aui-fg"
          >
            {sections.items.map((i) => (
              <option key={i.id} value={i.id}>
                {i.count ? `${i.label} (${i.count})` : i.label}
              </option>
            ))}
          </NativeSelect>
        </div>
      </nav>
      <section aria-label={open?.label} className="flex min-w-0 flex-1 flex-col gap-6">
        {children}
      </section>
    </div>
  );
}

/**
 * A count beside a label: a tab's, a section's heading. Read with its label,
 * never on its own, and never a status color.
 */
export function Count({ n }: { n: number }) {
  // Read as "Needs you, 3": a pause, so the number is heard as the heading's count.
  return (
    <>
      <span className="sr-only">, </span>
      <CountBadge n={n} />
    </>
  );
}

function CountBadge({ n }: { n: number }) {
  return (
    <span className="inline-flex h-5 min-w-5 items-center justify-center rounded-full bg-aui-hover px-1.5 text-aui-2xs font-normal tabular-nums text-aui-muted">
      {n}
    </span>
  );
}

/** Rings clear of the letters, which stay put, and 3px clear of a neighbour 8px away. */
const textRing =
  "px-0.5 -mx-0.5 outline-offset-1 focus-visible:outline-2 focus-visible:outline-aui-accent";

/**
 * A control drawn as text: a section's way to see the rest ("See All"), a link
 * back. Its label is Title Case, its hit area at least 24px tall, and it is
 * underlined, so it reads as something to press, not as a line of text, on a
 * phone too, where nothing hovers.
 */
export const textAction = `inline-flex min-h-6 pointer-coarse:min-h-11 items-center gap-1 rounded-aui text-aui-sm font-medium text-aui-fg underline underline-offset-4 hover:no-underline ${textRing}`;

/**
 * A control inside a line of text, a row's details or a table cell: "Open the
 * run", an agent's name, Download. Underlined, so it never reads as plain text,
 * and a line 24px tall, so it is never too small to press.
 */
export const textLink = `inline-block min-h-6 rounded-aui-sm leading-6 text-aui-fg underline underline-offset-2 hover:no-underline ${textRing}`;

/**
 * A titled part of a page: a heading, its count, an optional line on it, and
 * its own actions. `box` draws it as a panel: a group that stands on its own,
 * such as Home's Needs you, rather than one part of a longer page.
 */
export function Section({
  title,
  count,
  hint,
  actions,
  box,
  children,
}: {
  title: ReactNode;
  /** How many there are in all, beside the title. Hidden at zero. */
  count?: number;
  hint?: ReactNode;
  actions?: ReactNode;
  box?: boolean;
  children: ReactNode;
}) {
  const id = useId();
  return (
    <section aria-labelledby={id} className={`flex min-w-0 flex-col gap-3 ${box ? card : ""}`}>
      <div className="flex flex-wrap items-end justify-between gap-x-4 gap-y-2">
        <div className="min-w-0">
          <h2 id={id} className="flex items-center gap-2 text-aui-base font-medium text-aui-fg">
            {title}
            {count !== undefined && count > 0 && <Count n={count} />}
          </h2>
          {hint && <p className="max-w-[62ch] text-aui-xs text-aui-muted">{hint}</p>}
        </div>
        {actions && (
          <div className="flex min-w-0 max-w-full flex-wrap items-center gap-2">{actions}</div>
        )}
      </div>
      {children}
    </section>
  );
}

/**
 * One row of a list that opens something: what it is on the first line, and
 * a quieter line under it (who, where, when). The whole row is the control.
 * `lead` is drawn before the text in a column of its own, so marked and
 * unmarked rows line up.
 */
export function RowButton({
  title,
  detail,
  lead,
  label,
  onClick,
}: {
  title: ReactNode;
  detail?: ReactNode;
  lead?: ReactNode;
  /** What a screen reader says for the row, when the visible text is not enough. */
  label?: string;
  onClick: () => void;
}) {
  return (
    <button
      type="button"
      onClick={onClick}
      aria-label={label}
      className="flex min-h-11 w-full min-w-0 items-start gap-2 rounded-aui px-2 py-2 text-left transition-colors hover:bg-aui-hover focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-aui-accent"
    >
      {lead !== undefined && (
        <span className="flex w-2 shrink-0 justify-center self-stretch pt-[0.45rem]">{lead}</span>
      )}
      <span className="flex min-w-0 flex-1 flex-col">
        <span className="min-w-0 truncate text-aui-sm text-aui-fg">{title}</span>
        {detail && <span className="min-w-0 truncate text-aui-xs text-aui-muted">{detail}</span>}
      </span>
    </button>
  );
}

export const card = "humagen-glass rounded-aui-lg p-4";

/** A settings group's body: its rows in one box, on hairlines. Put it under a `Section` title. */
export const boxedRows =
  "flex flex-col divide-y divide-aui-border rounded-aui border border-aui-border";

/** One row in `boxedRows`: what it is at the left, its control at the right. */
export const boxedRow = "flex flex-wrap items-center justify-between gap-x-4 gap-y-2 px-4 py-3";

/** A list of rows on hairlines, with no box around it. */
export const rows = "divide-y divide-[var(--humagen-rule)] border-[var(--humagen-rule)] border-y";

/** Figures side by side on one rule. Wrap a row of `Stat`s in it. */
export const figures =
  "grid grid-cols-2 gap-x-8 gap-y-5 border-[var(--humagen-rule)] border-y py-5 sm:grid-cols-3 lg:grid-cols-5";

/** A figure with its label. The value is ink, never a status color. */
export function Stat({ label, value, note }: { label: string; value: string; note?: string }) {
  return (
    <div className="flex min-w-0 flex-col">
      <span className="text-aui-xs text-aui-muted">{label}</span>
      <span className="humagen-display pt-0.5 text-[1.75rem] leading-9 font-semibold text-aui-fg">
        {value}
      </span>
      {note && <span className="text-aui-2xs text-aui-muted">{note}</span>}
    </div>
  );
}

/** The original palette, retained as the fallback before the agent list arrives. */
export const AGENT_HUES = 12;
export { setAgentHues } from "./agentHues.ts";

function useAgentHue(name: string): number | undefined {
  const hue = useSyncExternalStore(
    subscribeHues,
    () => agentHue(name),
    () => agentHue(name),
  );
  useEffect(() => {
    requestAgentHue(name);
  }, [name]);
  return hue;
}

/** A server-reserved hue, with the original mapping while loading. */
export function hueOf(name: string): number {
  const assigned = agentHue(name);
  if (assigned !== undefined) return assigned;
  // Use the same preferred colors as the server's agent color store.
  switch (name) {
    case "humagen-writer":
      return 120;
    case "humagen-analyst":
      return 240;
    case "humagen":
      return 30;
  }
  let h = 186;
  for (const c of name) h = (h * 31 + c.charCodeAt(0)) % 1000003;
  return (h % AGENT_HUES) * (360 / AGENT_HUES);
}

/**
 * Gives everything inside it an agent's color. humagen draws its accent from
 * one hue, so setting that hue here recolors the orb, and any accent, for this
 * agent alone.
 */
export function AgentTint({
  name,
  className,
  children,
}: {
  name: string;
  className?: string;
  children: ReactNode;
}) {
  useAgentHue(name);
  return (
    <div
      data-accent="agent"
      className={className}
      style={{ "--aui-accent-h": hueOf(name) } as CSSProperties}
    >
      {children}
    </div>
  );
}

/**
 * An agent's mark is its bot in its own color. The same mark sits beside its
 * answers, where it moves while the agent works, so the mark in a list and
 * the presence in a conversation are one thing. Below 16px there is no room
 * for a bot, and the mark is the orb alone, in the agent's color. The entry
 * agent is the product itself: its mark is Humagen's at every size, in the
 * theme's own black or white, or the workspace's logo when it has one.
 * Humagen's mark moves only by the `state` it is given: with none it is
 * still. `hop` asks for its idle hop, where the mark is the subject.
 */
export function AgentMark({
  name,
  size = 18,
  state = "idle",
  hop,
}: {
  name: string;
  size?: number;
  state?: OrbState;
  hop?: boolean;
}) {
  const hue = useAgentHue(name);
  if (hue === undefined)
    return (
      <span aria-hidden className="inline-block shrink-0" style={{ width: size, height: size }} />
    );
  return (
    <span
      data-accent="agent"
      className="inline-flex shrink-0 items-center align-middle"
      style={{ "--aui-accent-h": hueOf(name) } as CSSProperties}
    >
      {size >= 16 ? (
        <AgentInitials name={brandShown(name)} lookOf={name} state={state} size={size} hop={hop} />
      ) : (
        <AgentOrb state={state} size={size} label="" hop={hop} agent={name} />
      )}
    </span>
  );
}

/**
 * A checkpoint in a conversation: a quiet line with a small icon saying
 * something happened between messages, such as where a router sent one.
 * Said only when the conversation does not already show it.
 */
export function Checkpoint({ agent, children }: { agent?: string; children: ReactNode }) {
  return (
    <div
      role="note"
      className="flex min-w-0 items-center gap-2 text-aui-2xs text-aui-muted"
      data-testid="checkpoint"
    >
      <span aria-hidden className="h-px flex-1 bg-[var(--humagen-rule)]" />
      <span className="inline-flex min-w-0 items-center gap-1.5">
        <svg
          aria-hidden="true"
          focusable="false"
          width={12}
          height={12}
          viewBox="0 0 24 24"
          fill="none"
          stroke="currentColor"
          strokeWidth={2}
          strokeLinecap="round"
          strokeLinejoin="round"
          className="shrink-0"
        >
          <path d="M15 10l5 5-5 5M4 4v7a4 4 0 0 0 4 4h12" />
        </svg>
        {agent && <AgentMark name={agent} size={12} />}
        <span className="min-w-0 truncate">{children}</span>
      </span>
      <span aria-hidden className="h-px flex-1 bg-[var(--humagen-rule)]" />
    </div>
  );
}

/**
 * Text with each `@name` of an agent as a link to its profile, so anyone
 * reading can follow it, and each skill it names as a `/name` chip, however
 * it was written (`$name` and `@skill:name` are aliases the platform still
 * reads). skills are the names the message's tags resolved to; without
 * them a `/name` stays text (commands.ts, skillRefs). A name that is not an
 * agent stays as written.
 */
export function Mentioned({ text, skills }: { text: string; skills?: string[] }) {
  const out: ReactNode[] = [];
  let at = 0;
  const agents = (chunk: string) => {
    for (const part of chunk.split(/(@[a-z0-9][a-z0-9_-]*)/gi))
      out.push(
        part.startsWith("@") && part.length > 1 ? (
          <MentionLink key={out.length} name={part.slice(1)} />
        ) : (
          part
        ),
      );
  };
  for (const ref of skillRefs(text, skills)) {
    agents(text.slice(at, ref.start));
    out.push(
      <span
        key={out.length}
        data-skill={ref.name}
        title={defaultCopy.threads.commandKind}
        className="rounded-sm bg-aui-accent-soft px-0.5 font-medium"
      >
        /{ref.name}
      </span>,
    );
    at = ref.end;
  }
  agents(text.slice(at));
  return <>{out}</>;
}

/** What a mention's hover card says about an agent. */
export interface AgentProfile {
  name: string;
  description?: string;
  model?: string;
  provider?: string;
}

/** How a mention looks up the agent it names. The app provides it; without it, a mention is a plain link. */
export const AgentProfiles = createContext<
  ((name: string) => Promise<AgentProfile | undefined>) | null
>(null);

/**
 * An agent named in text: a link to its profile that, on hover or focus,
 * shows who the agent is, so a reader can tell without leaving the page.
 * `shown` writes the agent's shown name, as an agent's own answer names the
 * agents it calls; a person's message keeps the name as they typed it.
 */
export function MentionLink({ name, shown }: { name: string; shown?: boolean }) {
  const hue = useAgentHue(name);
  const lookup = useContext(AgentProfiles);
  const [open, setOpen] = useState(false);
  const [profile, setProfile] = useState<AgentProfile | undefined>();
  const timer = useRef<ReturnType<typeof setTimeout> | null>(null);
  const id = useId();
  useEffect(
    () => () => {
      if (timer.current) clearTimeout(timer.current);
    },
    [],
  );
  if (hue === undefined) return <>@{name}</>;
  const show = () => {
    if (timer.current) clearTimeout(timer.current);
    timer.current = setTimeout(() => {
      setOpen(true);
      if (!profile && lookup) lookup(name).then(setProfile, () => {});
    }, 250);
  };
  const hide = () => {
    if (timer.current) clearTimeout(timer.current);
    timer.current = setTimeout(() => setOpen(false), 120);
  };
  const tint = { "--aui-accent-h": hue } as CSSProperties;
  return (
    <span className="relative inline-block" onMouseEnter={show} onMouseLeave={hide}>
      <a
        href={href({ page: "agent", name, tab: "prompt" })}
        data-accent="agent"
        style={tint}
        aria-describedby={open ? id : undefined}
        onFocus={show}
        onBlur={hide}
        className="font-medium text-aui-accent underline-offset-2 hover:underline focus-visible:outline-2 focus-visible:outline-aui-accent"
      >
        @{shown ? agentShown(name) : name}
      </a>
      {open && (
        <span
          id={id}
          role="tooltip"
          data-accent="agent"
          style={tint}
          className="aui-pop-in absolute top-full left-0 z-30 mt-1.5 flex w-72 flex-col gap-2 rounded-aui border border-aui-border bg-aui-bg p-3 text-left text-aui-sm font-normal text-aui-fg shadow-lg"
        >
          <span className="flex items-center gap-2.5">
            <AgentInitials name={name} size={32} />
            <span className="flex min-w-0 flex-col">
              <span className="truncate font-semibold">{name}</span>
              {profile?.model && (
                <span className="truncate text-aui-2xs text-aui-muted">
                  {profile.provider === "policy" ? `Policy ${profile.model}` : profile.model}
                </span>
              )}
            </span>
          </span>
          {profile?.description && (
            <span className="text-aui-xs text-aui-muted">{profile.description}</span>
          )}
          <span className="text-aui-2xs text-aui-muted">
            {defaultCopy.conversation.openProfile}
          </span>
        </span>
      )}
    </span>
  );
}

/** A labelled on/off choice. */
export function Switch({
  label,
  hint,
  checked,
  disabled,
  onChange,
}: {
  label: string;
  hint?: string;
  checked: boolean;
  disabled?: boolean;
  onChange: (next: boolean) => void;
}) {
  return (
    <label className="flex min-h-6 pointer-coarse:min-h-11 items-start justify-between gap-4">
      <span className="min-w-0">
        <span className="block text-aui-sm text-aui-fg">{label}</span>
        {hint && <span className="block text-aui-xs text-aui-muted">{hint}</span>}
      </span>
      <input
        type="checkbox"
        className="humagen-switch mt-0.5"
        checked={checked}
        disabled={disabled}
        onChange={(e) => onChange(e.target.checked)}
      />
    </label>
  );
}

/** Move and activate only within this choice group, skipping disabled items. */
export function moveChoice(event: React.KeyboardEvent<HTMLButtonElement>) {
  if (event.altKey || event.ctrlKey || event.metaKey || event.shiftKey) return;
  const row = event.currentTarget.parentElement;
  if (!row) return;
  const items = [...row.querySelectorAll<HTMLButtonElement>(":scope > button:not(:disabled)")];
  const at = items.indexOf(event.currentTarget);
  const next =
    event.key === "ArrowRight"
      ? (at + 1) % items.length
      : event.key === "ArrowLeft"
        ? (at + items.length - 1) % items.length
        : event.key === "Home"
          ? 0
          : event.key === "End"
            ? items.length - 1
            : -1;
  if (next < 0) return;
  event.preventDefault();
  event.stopPropagation();
  const target = items[next];
  target?.focus({ preventScroll: true });
  if (target !== event.currentTarget) target?.click();
}

/** One of a few choices, shown together. */
export function Segmented<T extends string>({
  label,
  value,
  options,
  onChange,
}: {
  label: string;
  value: T;
  /** A choice that cannot be made says why in its title. */
  options: { id: T; label: string; icon?: ReactNode; disabled?: boolean; title?: string }[];
  onChange: (next: T) => void;
}) {
  const strip = useStrip<HTMLDivElement>(value);
  // A fieldset is as wide as its content unless told otherwise, so min-w-0 lets it
  // fit the column; its choices then scroll inside the box, each on one line.
  return (
    <fieldset
      className={`inline-flex ${filterHeight} pointer-coarse:h-auto min-w-0 max-w-full w-fit rounded-aui border border-input p-0.5`}
    >
      <legend className="sr-only">{label}</legend>
      <div
        ref={strip}
        className="humagen-strip humagen-segments flex min-w-0 overflow-x-auto [scrollbar-width:none]"
      >
        {options.map((o) => (
          <button
            key={o.id}
            type="button"
            aria-pressed={value === o.id}
            onKeyDown={moveChoice}
            disabled={o.disabled}
            title={o.title}
            onClick={() => onChange(o.id)}
            className="inline-flex h-[30px] pointer-coarse:h-11 pointer-coarse:min-w-11 justify-center shrink-0 items-center gap-1.5 whitespace-nowrap rounded-aui-sm px-2.5 text-aui-xs text-aui-muted transition-colors hover:text-aui-fg focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-aui-accent aria-pressed:bg-aui-hover aria-pressed:text-aui-fg disabled:cursor-not-allowed disabled:opacity-50 disabled:hover:text-aui-muted motion-reduce:transition-none"
          >
            {o.icon}
            {o.label}
          </button>
        ))}
      </div>
    </fieldset>
  );
}

/**
 * A row that scrolls sideways inside itself when it does not fit: tabs, chips,
 * a segmented choice. Whenever `chosen` changes, whenever items are added to
 * or taken from the row, and whenever the row or what is in it changes size,
 * it brings the chosen item (aria-selected, aria-pressed or aria-current) into
 * view. It marks which ends have more as data-more, which humagen-strip fades, so
 * an item cut off at the edge reads as more to scroll to.
 */
export function useStrip<E extends HTMLElement>(chosen: unknown): RefObject<E | null> {
  const ref = useRef<E>(null);
  // biome-ignore lint/correctness/useExhaustiveDependencies: a new choice is the signal to bring it into view
  useLayoutEffect(() => {
    if (ref.current) fit(ref.current);
  }, [chosen]);
  useEffect(() => {
    const strip = ref.current;
    if (!strip) return;
    const marked = () => mark(strip);
    strip.addEventListener("scroll", marked, { passive: true });
    // Widths settle late, when a face loads or the window turns, so the place is found again.
    const sized =
      typeof ResizeObserver === "undefined" ? null : new ResizeObserver(() => fit(strip));
    sized?.observe(strip);
    for (const item of strip.children) sized?.observe(item);
    // Items come and go after the strip shows, as an agent's tabs do once it loads. The new
    // ones are watched too, and the place is found again: what fitted may no longer.
    const changed =
      typeof MutationObserver === "undefined"
        ? null
        : new MutationObserver((records) => {
            for (const r of records) {
              for (const node of r.addedNodes) if (node instanceof Element) sized?.observe(node);
              for (const node of r.removedNodes)
                if (node instanceof Element) sized?.unobserve(node);
            }
            fit(strip);
          });
    changed?.observe(strip, { childList: true });
    return () => {
      strip.removeEventListener("scroll", marked);
      sized?.disconnect();
      changed?.disconnect();
    };
  }, []);
  return ref;
}

/** The strip's own measurements: how far it is scrolled, how wide it is, and how wide its content is. */
const viewOf = (strip: HTMLElement) => ({
  scroll: strip.scrollLeft,
  width: strip.clientWidth,
  content: strip.scrollWidth,
});

function fit(strip: HTMLElement) {
  const item = strip.querySelector<HTMLElement>(
    '[aria-selected="true"], [aria-pressed="true"], [aria-current="page"]',
  );
  if (item) {
    const box = strip.getBoundingClientRect();
    const r = item.getBoundingClientRect();
    // Where the item sits in the strip's content, which starts inside its border.
    const start = r.left - box.left - strip.clientLeft + strip.scrollLeft;
    // Keep the indicator in content coordinates so it travels with the scroll.
    if (r.width && strip.matches(".humagen-segments, .humagen-tabs")) {
      strip.style.setProperty("--choice-left", `${start}px`);
      strip.style.setProperty("--choice-width", `${r.width}px`);
      strip.dataset.indicator = "";
    }
    // A framed strip's ends hold a chevron as well as the fade (StripEdges.tsx).
    const pad = strip.parentElement?.classList.contains("humagen-strip-frame") ? EDGE_PX : FADE_PX;
    const at = revealAt({ start, end: start + r.width }, viewOf(strip), pad);
    if (at !== strip.scrollLeft) strip.scrollLeft = at;
  } else delete strip.dataset.indicator;
  mark(strip);
}

function mark(strip: HTMLElement) {
  const more = moreOf(viewOf(strip));
  if (more === "none") delete strip.dataset.more;
  else strip.dataset.more = more;
}

/** Tabs for the sections of one thing. */
export function Tabs<T extends string>({
  label,
  value,
  tabs,
  onChange,
}: {
  label: string;
  value: T;
  tabs: { id: T; label: string; count?: number }[];
  onChange: (next: T) => void;
}) {
  const strip = useStrip<HTMLDivElement>(value);
  // The rule under the tabs is drawn beside the strip rather than on it, so it runs the
  // full width while the strip's ends fade, and the chosen tab's line sits on it.
  return (
    <div className="relative">
      <span aria-hidden data-tab-rule className={tabRule} />
      <div ref={strip} role="tablist" aria-label={label} className={tabStrip}>
        {tabs.map((t) => (
          <button
            key={t.id}
            type="button"
            role="tab"
            aria-selected={value === t.id}
            onKeyDown={moveChoice}
            onClick={(e) => {
              dropPointerFocus(e);
              onChange(t.id);
            }}
            className={tabItem}
          >
            {t.label}
            {t.count !== undefined && t.count > 0 && <Count n={t.count} />}
          </button>
        ))}
      </div>
    </div>
  );
}

/**
 * How far to move an open panel sideways so it stays inside its main content
 * column, or the screen gutter outside a main column, when the control it hangs from sits near an edge, as the composer's
 * agent menu does on a phone. It is measured from the panel's laid-out box,
 * which its opening scale does not change, and again when the window resizes.
 */
export function useInsideGutter(
  panel: RefObject<HTMLElement | null>,
  root: RefObject<HTMLElement | null>,
  open: boolean,
): number {
  const [shift, setShift] = useState(0);
  useLayoutEffect(() => {
    if (!open) return;
    const column = root.current?.closest<HTMLElement>("main, [role=main]");
    const place = () => {
      const p = panel.current;
      const r = root.current;
      if (!p || !r) return;
      const left = r.getBoundingClientRect().left + r.clientLeft + p.offsetLeft;
      const viewport = document.documentElement.clientWidth || window.innerWidth;
      const box = column?.getBoundingClientRect();
      const start = Math.max(0, box?.left ?? 0);
      const end = Math.min(viewport, box?.right ?? viewport);
      // An unmeasured or off-screen column falls back to the viewport.
      const origin = end > start ? start : 0;
      const width = end > start ? end - start : viewport;
      setShift(nudgeInto({ left: left - origin, width: p.offsetWidth }, width));
    };
    place();
    window.addEventListener("resize", place);
    const observer =
      column && typeof ResizeObserver !== "undefined" ? new ResizeObserver(place) : undefined;
    if (column) observer?.observe(column);
    return () => {
      window.removeEventListener("resize", place);
      observer?.disconnect();
    };
  }, [open, panel, root]);
  return shift;
}

/**
 * The second step of an action that cannot be undone, in place on the page:
 * what will happen in words, the action itself, and Keep It. It takes focus,
 * on Keep It, and Escape or moving focus away from it keeps things as they
 * are. An action that can be undone (Archive, Mute) acts at once instead.
 */
export function Confirm({
  question,
  action,
  onConfirm,
  onKeep,
}: {
  question: string;
  action: string;
  onConfirm: () => void;
  onKeep: () => void;
}) {
  const root = useRef<HTMLDivElement>(null);
  useEffect(() => {
    root.current?.querySelector<HTMLButtonElement>("[data-keep]")?.focus();
  }, []);
  return (
    <div
      ref={root}
      role="group"
      aria-label={question}
      className="flex flex-wrap items-center gap-3"
      onKeyDown={(e) => {
        if (e.key === "Escape") {
          e.stopPropagation();
          onKeep();
        }
      }}
      onBlur={(e) => {
        if (!root.current?.contains(e.relatedTarget as Node | null)) onKeep();
      }}
    >
      <span className="text-aui-sm text-aui-fg">{question}</span>
      <button type="button" className={button} onClick={onConfirm}>
        {action}
      </button>
      <button type="button" data-keep className={button} onClick={onKeep}>
        {defaultCopy.confirm.keep}
      </button>
    </div>
  );
}

/** One of a page's own actions, for `PageActions`. */
export interface PageAction {
  label: string;
  /** A leading icon in a menu row. */
  icon?: ReactNode;
  onSelect: () => void;
  /** Archive, Delete: last in the menu, after a rule. What it does is the same in the menu as on a button. */
  destructive?: boolean;
  /** Shown but not pressable, such as while the page is busy. */
  disabled?: boolean;
}

/**
 * A page's actions in its header: at most one primary action, as a button,
 * and the rest beside it. Two in all are drawn as buttons. With more, the
 * rest are one More menu, a text control, with the destructive ones last
 * after a rule, so the header on a phone is its title, its meta and two
 * controls on one line. `note` sits beside them, such as a flash that says
 * an action did not take.
 */
export function PageActions({
  primary: main,
  actions,
  note,
}: {
  primary?: PageAction;
  actions: PageAction[];
  note?: ReactNode;
}) {
  const few = actions.length + (main ? 1 : 0) <= 2;
  return (
    <span className="relative inline-flex flex-wrap items-center gap-2">
      {few &&
        actions.map((a) => (
          <button key={a.label} type="button" className={button} onClick={a.onSelect}>
            {a.label}
          </button>
        ))}
      {main && (
        <button type="button" className={primary} onClick={main.onSelect}>
          {main.label}
        </button>
      )}
      {!few && actions.length > 0 && <MoreMenu items={actions} />}
      {note}
    </span>
  );
}

/** The More control: a square icon button with three vertical dots, after a page's other actions. */
const moreControl =
  "inline-flex size-9 pointer-coarse:size-11 items-center justify-center rounded-aui text-aui-muted hover:bg-aui-hover hover:text-aui-fg focus-visible:outline-2 focus-visible:outline-aui-accent aria-expanded:bg-aui-hover aria-expanded:text-aui-fg";

/**
 * One row of a menu: plain and left-aligned, with an optional leading icon, a
 * hover background and no border. A destructive row is in the danger colour,
 * last, after a `MenuSeparator`.
 */
export function menuRow(danger = false): string {
  return `flex min-h-9 pointer-coarse:min-h-11 w-full items-center gap-2 rounded-aui px-2.5 text-left text-aui-sm outline-none hover:bg-aui-hover focus-visible:bg-aui-hover disabled:pointer-events-none disabled:opacity-50 ${danger ? "text-aui-bad" : "text-aui-fg"}`;
}

/** The rule before a menu's destructive rows. */
export function MenuSeparator() {
  return <hr className="my-1 border-0 border-[var(--humagen-rule)] border-t" />;
}

/**
 * The More menu: a three-dot control that opens a list of actions. Arrow keys,
 * Home and End move through it; Escape, Tab or a click outside close it and
 * put focus back on the control. Destructive actions come last, after a rule.
 */
export function MoreMenu({
  items,
  label = defaultCopy.more,
  describedBy,
}: {
  items: PageAction[];
  label?: string;
  /** What the menu is for, where the same ⋯ repeats: one row's title or text. */
  describedBy?: string;
}) {
  const [open, setOpen] = useState(false);
  const root = useRef<HTMLSpanElement>(null);
  const list = useRef<HTMLDivElement>(null);
  const id = useId();
  const shift = useInsideGutter(list, root, open);
  const everyday = items.filter((i) => !i.destructive);
  const destructive = items.filter((i) => i.destructive);

  useEffect(() => {
    if (!open) return;
    const away = (e: MouseEvent) => {
      if (root.current && !root.current.contains(e.target as Node)) setOpen(false);
    };
    document.addEventListener("mousedown", away);
    return () => document.removeEventListener("mousedown", away);
  }, [open]);

  const entries = () =>
    Array.from(list.current?.querySelectorAll<HTMLButtonElement>("[role=menuitem]") ?? []);
  const focusAt = (i: number) => {
    const all = entries();
    if (all.length) all[(i + all.length) % all.length]?.focus();
  };
  const show = (at = 0) => {
    setOpen(true);
    requestAnimationFrame(() => focusAt(at));
  };
  const close = () => {
    setOpen(false);
    root.current?.querySelector<HTMLButtonElement>("button")?.focus();
  };
  const entry = (item: PageAction) => (
    <button
      key={item.label}
      type="button"
      role="menuitem"
      tabIndex={-1}
      disabled={item.disabled}
      onClick={() => {
        close();
        item.onSelect();
      }}
      className={menuRow(item.destructive)}
    >
      {item.icon}
      {item.label}
    </button>
  );

  return (
    <span ref={root} className="relative inline-flex">
      <button
        type="button"
        aria-haspopup="menu"
        aria-expanded={open}
        aria-controls={open ? id : undefined}
        aria-label={label}
        aria-describedby={describedBy}
        title={label}
        className={moreControl}
        onClick={() => (open ? close() : show())}
        onKeyDown={(e) => {
          if (e.key === "ArrowDown") {
            e.preventDefault();
            show();
          } else if (e.key === "ArrowUp") {
            e.preventDefault();
            show(-1);
          }
        }}
      >
        <EllipsisIcon size={18} />
      </button>
      {open && (
        <div
          ref={list}
          id={id}
          role="menu"
          aria-label={label}
          tabIndex={-1}
          style={shift ? { translate: `${shift}px 0` } : undefined}
          onKeyDown={(e) => {
            const i = entries().indexOf(document.activeElement as HTMLButtonElement);
            if (e.key === "ArrowDown") {
              e.preventDefault();
              focusAt(i + 1);
            } else if (e.key === "ArrowUp") {
              e.preventDefault();
              focusAt(i - 1);
            } else if (e.key === "Home") {
              e.preventDefault();
              focusAt(0);
            } else if (e.key === "End") {
              e.preventDefault();
              focusAt(-1);
            } else if (e.key === "Escape" || e.key === "Tab") {
              e.preventDefault();
              e.stopPropagation();
              close();
            }
          }}
          className="humagen-glass-pop absolute top-full right-0 z-40 mt-2 flex w-56 max-w-[calc(100vw-2rem)] flex-col rounded-aui-lg p-1.5"
        >
          {everyday.map(entry)}
          {everyday.length > 0 && destructive.length > 0 && <MenuSeparator />}
          {destructive.map(entry)}
        </div>
      )}
    </span>
  );
}

/**
 * A button that opens a small panel. It closes on Escape, on a click outside,
 * and when focus leaves it, and returns focus to the button.
 */
export function Popover({
  label,
  button: trigger,
  className,
  align = "left",
  up = false,
  narrow = false,
  side,
  tooltip,
  tooltipSide,
  popup = "dialog",
  children,
  onOpen,
}: {
  onOpen?: () => void;
  /** What the panel holds, said on the trigger: a menu of actions, or anything else. */
  popup?: "dialog" | "menu";
  /** The trigger's name. Leave it out when the button's own text names it. */
  label?: string;
  button: ReactNode;
  className?: string;
  align?: "left" | "right";
  up?: boolean;
  /** A slimmer panel, for a button in a tight column such as the sidebar. */
  narrow?: boolean;
  /** A rail flyout opens alongside its trigger instead of above or below. */
  side?: "right";
  tooltip?: string;
  /** Where the tooltip shows: beside the trigger (a rail), or above it (a bar at the page's edge). */
  tooltipSide?: "right" | "top";
  children: (close: () => void) => ReactNode;
}) {
  const [open, setOpen] = useState(false);
  const present = usePresence(open);
  const root = useRef<HTMLDivElement>(null);
  const panel = useRef<HTMLDivElement>(null);
  const id = useId();
  // A flyout is placed by hand beside its trigger; anything else hangs from it and is kept inside the gutter.
  const [position, setPosition] = useState({ left: 16, top: 16, maxHeight: 320 });
  useLayoutEffect(() => {
    if (!open || !present.mounted) return;
    const place = () => {
      const anchor = root.current?.getBoundingClientRect();
      const menu = panel.current?.getBoundingClientRect();
      if (!anchor || !menu) return;
      const gutter = 12;
      const viewport = document.documentElement.clientWidth || window.innerWidth;
      const preferredLeft =
        side === "right"
          ? anchor.right + 8
          : align === "right"
            ? anchor.right - menu.width
            : anchor.left;
      const left = Math.max(gutter, Math.min(preferredLeft, viewport - menu.width - gutter));
      const below = window.innerHeight - anchor.bottom - gutter - 8;
      const above = anchor.top - gutter - 8;
      const useAbove =
        side !== "right" &&
        (up ? above >= Math.min(menu.height, below) : below < menu.height && above > below);
      const maxHeight = Math.max(
        80,
        side === "right" ? window.innerHeight - 2 * gutter : useAbove ? above : below,
      );
      const desiredTop =
        side === "right"
          ? anchor.top
          : useAbove
            ? anchor.top - Math.min(menu.height, maxHeight) - 8
            : anchor.bottom + 8;
      const top = Math.max(
        gutter,
        Math.min(desiredTop, window.innerHeight - Math.min(menu.height, maxHeight) - gutter),
      );
      setPosition({ left, top, maxHeight });
    };
    place();
    window.addEventListener("resize", place);
    window.addEventListener("scroll", place, true);
    // A panel that grows or shrinks, as a list loads or a search narrows it,
    // stays against its control.
    const resized = typeof ResizeObserver === "undefined" ? null : new ResizeObserver(place);
    if (panel.current) resized?.observe(panel.current);
    return () => {
      window.removeEventListener("resize", place);
      window.removeEventListener("scroll", place, true);
      resized?.disconnect();
    };
  }, [open, present.mounted, align, up, side]);

  useEffect(() => {
    if (!open) return;
    const away = (e: MouseEvent) => {
      const at = e.target as Node;
      if (root.current && !root.current.contains(at) && !panel.current?.contains(at))
        setOpen(false);
    };
    document.addEventListener("mousedown", away);
    return () => document.removeEventListener("mousedown", away);
  }, [open]);

  const triggerButton = (
    <button
      type="button"
      aria-label={label}
      aria-haspopup={popup}
      aria-expanded={open}
      aria-controls={open ? id : undefined}
      onClick={() => {
        if (!open) onOpen?.();
        setOpen(!open);
      }}
      className={className}
    >
      {trigger}
    </button>
  );
  const flyoutPanel = (
    <div
      ref={panel}
      data-floating-popover
      id={id}
      // A menu's panel is named by the menu inside it.
      role={popup === "menu" ? undefined : "dialog"}
      aria-label={popup === "menu" ? undefined : label}
      inert={present.leaving}
      data-leaving={present.leaving}
      style={
        {
          ...position,
          "--humagen-pop-origin":
            side === "right" ? "top left" : `${up ? "bottom" : "top"} ${align}`,
        } as CSSProperties
      }
      className={`humagen-glass-pop humagen-pop fixed z-[80] max-w-[calc(100vw-1.5rem)] overflow-y-auto rounded-aui-lg p-1.5 ${narrow ? "w-56" : "w-80"}`}
    >
      {children(() => {
        setOpen(false);
        root.current?.querySelector<HTMLButtonElement>("button")?.focus();
      })}
    </div>
  );
  return (
    <div
      ref={root}
      className="relative"
      onKeyDown={(e) => {
        if (e.key === "Escape" && open) {
          e.stopPropagation();
          setOpen(false);
          root.current?.querySelector<HTMLButtonElement>("button")?.focus();
        }
      }}
    >
      {tooltip ? (
        <Tooltip label={tooltip} side={tooltipSide}>
          {triggerButton}
        </Tooltip>
      ) : (
        triggerButton
      )}
      {present.mounted &&
        // A flyout leaves its column: a scrolling or blurred ancestor would clip it.
        createPortal(flyoutPanel, document.body)}
    </div>
  );
}

export { SearchIcon } from "@humagen/renderweb";

/** A search box that filters what is on the page as a person types. */
export function SearchField({
  label,
  value,
  onChange,
  placeholder,
  hint,
  inputRef,
  inputProps,
  className = "",
}: {
  label: string;
  value: string;
  onChange: (next: string) => void;
  placeholder?: string;
  /** A shortcut shown while the box is empty, such as ⌘K. */
  hint?: string;
  inputRef?: React.Ref<HTMLInputElement>;
  /** More for the input, such as a combobox's. */
  inputProps?: Omit<
    InputHTMLAttributes<HTMLInputElement>,
    "type" | "value" | "onChange" | "placeholder" | "aria-label"
  >;
  className?: string;
}) {
  return (
    <div
      className={`flex ${filterHeight} pointer-coarse:h-11 items-center gap-2 rounded-aui border border-input bg-aui-bg px-2.5 text-aui-muted transition-colors focus-within:border-aui-muted focus-within:text-aui-fg ${className}`}
    >
      <SearchIcon />
      <input
        {...inputProps}
        ref={inputRef}
        type="search"
        aria-label={label}
        value={value}
        placeholder={placeholder ?? label}
        onChange={(e) => onChange(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === "Escape" && value) {
            // Only clears: a modal sheet would take it as a close request.
            e.preventDefault();
            e.stopPropagation();
            onChange("");
            return;
          }
          inputProps?.onKeyDown?.(e);
        }}
        className="min-w-0 flex-1 self-stretch bg-transparent text-aui-sm text-aui-fg outline-none placeholder:text-aui-muted [&::-webkit-search-cancel-button]:hidden"
      />
      {value ? (
        <button
          type="button"
          aria-label="Clear search"
          onClick={(event) => {
            event.currentTarget.parentElement?.querySelector("input")?.focus();
            onChange("");
          }}
          className="-mr-1.5 inline-flex size-7 pointer-coarse:size-11 shrink-0 items-center justify-center rounded-full text-aui-muted hover:bg-aui-hover hover:text-aui-fg focus-visible:outline-2 focus-visible:outline-aui-accent"
        >
          <XIcon size={12} />
        </button>
      ) : (
        hint && <kbd className="font-aui-sans text-aui-2xs text-aui-muted">{hint}</kbd>
      )}
    </div>
  );
}

export type Flash = { text: string; bad: boolean };

/**
 * A brief confirmation that clears itself. `say("Copied")` shows for `ms` and
 * goes. `say(text, true)` is a failure: it stays until the next `say` or
 * `clear`, because a person needs time to read what went wrong. The timer is
 * cleared when the component goes away.
 */
export function useFlash(ms = 1600): {
  flash: Flash | null;
  say: (text: string, bad?: boolean) => void;
  clear: () => void;
} {
  const [flash, setFlash] = useState<Flash | null>(null);
  useEffect(() => {
    if (!flash || flash.bad) return;
    const timer = window.setTimeout(() => setFlash(null), ms);
    return () => window.clearTimeout(timer);
  }, [flash, ms]);
  return {
    flash,
    say: (text, bad = false) => setFlash({ text, bad }),
    clear: () => setFlash(null),
  };
}

/**
 * The note a `useFlash` shows, floating just above the control it belongs to.
 * It takes no room, so nothing beside the control moves, and the control keeps
 * its own label. Put it inside a `relative` wrapper. It is a live region, so
 * the confirmation is announced as well as seen.
 */
export function FlashNote({
  flash,
  align = "center",
}: {
  flash: Flash | null;
  align?: "center" | "left" | "right";
}) {
  const present = usePresence(flash !== null, 110);
  // Keep the words while the note leaves.
  const last = useRef<Flash | null>(flash);
  if (flash) last.current = flash;
  const shown = flash ?? last.current;
  const place =
    align === "center" ? "left-1/2 -translate-x-1/2" : align === "left" ? "left-0" : "right-0";
  return (
    <span
      role="status"
      aria-live="polite"
      className={`pointer-events-none absolute bottom-full z-50 mb-1.5 ${place}`}
    >
      {present.mounted && shown && (
        <span
          data-testid="flash-note"
          data-bad={shown.bad}
          data-leaving={present.leaving}
          className="humagen-note humagen-glass-pop flex items-center gap-1.5 whitespace-nowrap rounded-aui px-2 py-1 text-aui-xs text-aui-fg"
        >
          {/* A mark as well as the words, so a small notice beside a bare icon still reads as a result. */}
          {shown.bad ? (
            <XIcon size={12} className="text-aui-bad" />
          ) : (
            <CheckIcon size={12} className="text-aui-ok" />
          )}
          {shown.text}
        </span>
      )}
    </span>
  );
}

/**
 * Rows that stand in for a list while it loads, at the height the real rows
 * will have, so nothing jumps when they arrive. Says "Loading" to a screen
 * reader. They show only after a beat (aui-skeleton-delay), so a fast load
 * never flashes them. The shimmer stops when motion is reduced.
 */
/**
 * The control at the end of a paged list. While the next page is read it
 * says so in place, the same way on every list: its label gives way to
 * "Loading", shimmering, and it cannot be pressed twice. A list's first
 * read is SkeletonRows; this is only for more of a list already on view.
 */
export function LoadMore({
  busy,
  onMore,
  label = "Load More",
  className = "self-center",
}: {
  busy: boolean;
  onMore: () => void;
  label?: string;
  className?: string;
}) {
  return (
    <button
      type="button"
      className={`${button} ${className}`}
      disabled={busy}
      aria-busy={busy || undefined}
      onClick={onMore}
    >
      {busy ? <span className="aui-shimmer">Loading</span> : label}
    </button>
  );
}

export function SkeletonRows({
  count = 4,
  height = "2rem",
  className = "",
}: {
  count?: number;
  height?: string;
  className?: string;
}) {
  return (
    <div
      role="status"
      data-testid="skeleton"
      className={`aui-skeleton-delay flex flex-col gap-2 py-2 ${className}`}
    >
      <span className="sr-only">Loading</span>
      {Array.from({ length: count }, (_, i) => (
        <span
          key={i}
          aria-hidden
          className="aui-skeleton block"
          style={{ height, width: `${92 - ((i * 17) % 40)}%` }}
        />
      ))}
    </div>
  );
}

export type Option<T extends string = string> = {
  value: T;
  label: string;
  /** A second line that says what choosing this does. */
  hint?: string;
  /** Drawn before the label, such as an agent's mark. */
  mark?: ReactNode;
  /** A heading the option sits under; consecutive options with the same group share one. */
  group?: string;
  /** More words the filter matches, such as a @handle. */
  keywords?: string;
  /** The row's accessible name, when it says more than its label and hint. */
  spoken?: string;
};

/** Where a pane's menu may open: its scroller's box, within the window. */
function roomIn(root: HTMLElement): { top: number; bottom: number } {
  let top = 0;
  let bottom = window.innerHeight;
  for (let at = root.parentElement; at && at !== document.body; at = at.parentElement) {
    if (!/auto|scroll|hidden|clip/.test(getComputedStyle(at).overflowY)) continue;
    const box = at.getBoundingClientRect();
    top = Math.max(top, box.top);
    bottom = Math.min(bottom, box.bottom);
    break;
  }
  return { top, bottom };
}

const PANE_GAP = 12;

const coarse = () =>
  typeof window.matchMedia === "function" && window.matchMedia("(pointer: coarse)").matches;

/**
 * A menu of choices, used wherever a person picks one thing from a list. It
 * opens toward the side with more room, moves with the arrow keys, jumps to a
 * choice as its name is typed, and grows a filter, a combobox, when the list
 * is long. Its groups are labelled; a row the keys reached is ringed.
 */
export function Menu<T extends string>({
  label,
  value,
  options,
  onChange,
  disabled,
  quiet,
  pane,
  shows,
  header,
  filterLabel,
  align = "left",
  className = "",
}: {
  label: string;
  value: T;
  /** A line above the choices that says what they act on. */
  header?: ReactNode;
  options: Option<T>[];
  onChange: (next: T) => void;
  disabled?: boolean;
  /** Text only, for a menu that sits in a line of other controls. */
  quiet?: boolean;
  /**
   * On a line of its own in a pane: a text action (44px on touch), a panel as
   * wide as the line inside the pane's scroller, and on touch it opens on the
   * list, not the filter, so no keyboard covers it. While `disabled` it is
   * aria-disabled, so it keeps focus that was on it or was moved to it.
   */
  pane?: boolean;
  /** What the button says, when it is not the chosen option's label. */
  shows?: ReactNode;
  /** The filter's name, when "Filter" does not say what it matches. */
  filterLabel?: string;
  align?: "left" | "right";
  className?: string;
}) {
  const [open, setOpen] = useState(false);
  const present = usePresence(open);
  const [up, setUp] = useState(false);
  const [room, setRoom] = useState<number>();
  const [query, setQuery] = useState("");
  const [active, setActive] = useState(0);
  // Whether keys moved to the active row, which is then ringed.
  const [byKeys, setByKeys] = useState(false);
  // Whether the list, not the filter, holds focus: on touch, or once clicked.
  const [onList, setOnList] = useState(false);
  const root = useRef<HTMLDivElement>(null);
  const panel = useRef<HTMLDivElement>(null);
  const list = useRef<HTMLUListElement>(null);
  const filter = useRef<HTMLInputElement>(null);
  const typed = useRef({ text: "", at: 0 });
  const id = useId();
  const shift = useInsideGutter(panel, root, open && !pane);

  const searchable = options.length > 8;
  const listFocused = !searchable || onList;
  const q = query.trim().toLowerCase();
  const shown = q
    ? options.filter((o) =>
        `${o.label} ${o.hint ?? ""} ${o.keywords ?? ""}`.toLowerCase().includes(q),
      )
    : options;
  const chosen = options.find((o) => o.value === value);

  const show = (keys = false) => {
    const box = root.current?.getBoundingClientRect();
    if (box && root.current) {
      // Measured in a pane's scroller, it is not cut off nor makes the pane scroll.
      const { top, bottom } = pane ? roomIn(root.current) : { top: 0, bottom: window.innerHeight };
      const below = bottom - box.bottom;
      const above = box.top - top;
      const upward = below < 300 && above > below;
      setUp(upward);
      setRoom(pane ? Math.max(0, (upward ? above : below) - PANE_GAP) : undefined);
    }
    setQuery("");
    setActive(
      Math.max(
        options.findIndex((o) => o.value === value),
        0,
      ),
    );
    setByKeys(keys);
    setOnList(!!pane && coarse());
    setOpen(true);
  };
  const hide = (refocus = true) => {
    setOpen(false);
    if (refocus) root.current?.querySelector<HTMLButtonElement>("button")?.focus();
  };
  const pick = (o: Option<T> | undefined) => {
    if (!o) return;
    hide();
    if (o.value !== value || shows !== undefined) onChange(o.value);
  };

  useEffect(() => {
    if (!open) return;
    (listFocused ? list.current : filter.current)?.focus();
    const away = (e: MouseEvent) => {
      if (root.current && !root.current.contains(e.target as Node)) setOpen(false);
    };
    document.addEventListener("mousedown", away);
    return () => document.removeEventListener("mousedown", away);
  }, [open, listFocused]);

  // biome-ignore lint/correctness/useExhaustiveDependencies: scroll follows the highlighted row
  useEffect(() => {
    if (open)
      list.current?.querySelector('[data-active="true"]')?.scrollIntoView({ block: "nearest" });
  }, [open, active]);

  const onKey = (e: React.KeyboardEvent) => {
    const last = shown.length - 1;
    const move = (to: (a: number) => number) => {
      setActive(to);
      setByKeys(true);
    };
    if (e.key === "ArrowDown") move((a) => Math.min(a + 1, last));
    else if (e.key === "ArrowUp") move((a) => Math.max(a - 1, 0));
    else if (e.key === "Home") move(() => 0);
    else if (e.key === "End") move(() => last);
    else if (e.key === "Enter" || (e.key === " " && e.target !== filter.current))
      pick(shown[active]);
    else if (e.key === "Escape") {
      e.stopPropagation();
      hide();
    } else if (e.key === "Tab") {
      hide(false);
      return;
    } else {
      const printable = e.key.length === 1 && !e.metaKey && !e.ctrlKey && !e.altKey;
      if (searchable && printable && e.target !== filter.current) filter.current?.focus();
      // Typing a name jumps to it, as a native menu does.
      if (!searchable && printable) {
        const now = Date.now();
        typed.current = {
          text: (now - typed.current.at > 600 ? "" : typed.current.text) + e.key.toLowerCase(),
          at: now,
        };
        const hit = shown.findIndex((o) => o.label.toLowerCase().startsWith(typed.current.text));
        if (hit >= 0) move(() => hit);
      }
      return;
    }
    e.preventDefault();
  };

  const row = (o: Option<T>, i: number) => (
    // biome-ignore lint/a11y/useKeyWithClickEvents: the listbox handles keys for its options
    <li
      key={o.value}
      id={`${id}-${i}`}
      role="option"
      aria-selected={o.value === value}
      aria-label={o.spoken}
      data-active={i === active}
      data-via={i === active && byKeys ? "keys" : undefined}
      onMouseMove={() => {
        setActive(i);
        setByKeys(false);
      }}
      onClick={() => pick(o)}
      className={`flex cursor-pointer items-center gap-2.5 rounded-aui px-2.5 py-1.5 text-aui-sm text-aui-fg data-[active=true]:bg-aui-hover data-[via=keys]:outline-2 data-[via=keys]:-outline-offset-2 data-[via=keys]:outline-aui-accent ${pane ? "pointer-coarse:min-h-11" : ""}`}
    >
      {o.mark}
      <span className="min-w-0 flex-1">
        <span className="block truncate">{o.label}</span>
        {o.hint && (
          <span className={`${pane ? "line-clamp-2" : "block"} text-aui-xs text-aui-muted`}>
            {o.hint}
          </span>
        )}
      </span>
      {o.value === value && shows === undefined && <CheckIcon size={14} className="text-aui-fg" />}
    </li>
  );
  const runs: { group?: string; rows: { o: Option<T>; i: number }[] }[] = [];
  shown.forEach((o, i) => {
    const run = runs.at(-1);
    if (run && run.group === o.group) run.rows.push({ o, i });
    else runs.push({ group: o.group, rows: [{ o, i }] });
  });
  const activeId = shown[active] ? `${id}-${active}` : undefined;

  return (
    <div
      ref={root}
      className={`relative ${pane ? "flex w-full" : quiet ? "inline-flex" : "flex"} ${className}`}
    >
      <button
        type="button"
        aria-label={chosen ? `${label}: ${chosen.label}` : value ? `${label}: ${value}` : label}
        aria-haspopup="listbox"
        aria-expanded={open}
        aria-controls={open ? id : undefined}
        disabled={pane ? undefined : disabled}
        aria-disabled={pane && disabled ? true : undefined}
        // A click from the keyboard (detail 0) opens with the row ringed.
        onClick={(e) => {
          if (pane && disabled) return;
          if (open) hide();
          else show(e.detail === 0);
        }}
        onKeyDown={(e) => {
          if (pane && disabled) return;
          if (!open && (e.key === "ArrowDown" || e.key === "ArrowUp")) {
            e.preventDefault();
            show(true);
          }
        }}
        className={
          pane
            ? `${textAction} aria-disabled:cursor-not-allowed aria-disabled:opacity-50`
            : quiet
              ? "inline-flex h-7 max-w-60 items-center gap-1 rounded-aui px-1.5 text-aui-sm text-aui-muted transition-colors hover:bg-aui-hover hover:text-aui-fg focus-visible:outline-2 focus-visible:outline-aui-accent disabled:cursor-not-allowed disabled:opacity-50 aria-expanded:bg-aui-hover aria-expanded:text-aui-fg"
              : `flex ${filterHeight} pointer-coarse:h-11 w-full min-w-0 items-center gap-2 rounded-aui border border-input bg-aui-bg px-2.5 text-left text-aui-sm text-aui-fg transition-colors hover:border-aui-ring focus-visible:border-aui-accent focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-aui-ring disabled:cursor-not-allowed disabled:opacity-50 aria-expanded:border-aui-accent`
        }
      >
        {shows === undefined && chosen?.mark}
        {/* No arrow beside its words (DES-096): the owner removed the dropdown arrow. */}
        <span className="min-w-0 flex-1 truncate">{shows ?? chosen?.label ?? picker.choose}</span>
      </button>
      {present.mounted && (
        // biome-ignore lint/a11y/noStaticElementInteractions: keys are handled here for the filter and the list together
        <div
          ref={panel}
          onKeyDown={onKey}
          inert={present.leaving}
          data-leaving={present.leaving}
          style={
            {
              ...(shift ? { translate: `${shift}px 0` } : {}),
              ...(room !== undefined ? { maxHeight: Math.min(320, room) } : {}),
              "--humagen-pop-origin": `${up ? "bottom" : "top"} ${align}`,
            } as CSSProperties
          }
          className={`humagen-glass-pop humagen-pop absolute z-40 flex max-h-80 flex-col rounded-aui-lg p-1 ${
            pane
              ? "left-0 w-full"
              : `max-w-[min(22rem,calc(100vw-2rem))] min-w-full ${quiet ? "w-max min-w-44" : ""} ${align === "right" ? "right-0" : "left-0"}`
          } ${up ? "bottom-full mb-1.5" : "top-full mt-1.5"}`}
        >
          {header && (
            <div className="shrink-0 border-[var(--humagen-rule)] border-b px-2.5 pt-1.5 pb-2 text-aui-xs text-aui-muted">
              {header}
            </div>
          )}
          {searchable && (
            <SearchField
              label={filterLabel ?? `Filter ${label.toLowerCase()}`}
              placeholder={filterLabel ?? picker.filter}
              value={query}
              inputRef={filter}
              onChange={(next) => {
                setQuery(next);
                setActive(0);
              }}
              inputProps={{
                role: "combobox",
                "aria-controls": id,
                "aria-expanded": true,
                "aria-autocomplete": "list",
                "aria-activedescendant": activeId,
                // Whichever holds focus names the active row: the filter, or the list once clicked.
                onFocus: () => setOnList(false),
              }}
              className="mb-1 shrink-0"
            />
          )}
          <ul
            ref={list}
            id={id}
            role="listbox"
            aria-label={label}
            aria-activedescendant={listFocused ? activeId : undefined}
            tabIndex={-1}
            onFocus={() => setOnList(true)}
            className={`aui-scroll min-h-0 overflow-y-auto outline-none ${pane ? "overscroll-contain" : ""}`}
          >
            {shown.length === 0 && (
              <li className="px-2.5 py-2 text-aui-sm text-aui-muted">{picker.nothingMatches}</li>
            )}
            {runs.map((run, r) =>
              run.group ? (
                <li
                  key={`${run.group}-${run.rows[0]?.i}`}
                  role="presentation"
                  className="[&:first-child>span]:pt-1"
                >
                  <span
                    id={`${id}-group-${r}`}
                    className="block px-2.5 pt-2 pb-1 text-aui-xs font-medium text-aui-muted"
                  >
                    {run.group}
                  </span>
                  {/* biome-ignore lint/a11y/useSemanticElements: options are grouped in a list, as TokenField's are */}
                  <ul role="group" aria-labelledby={`${id}-group-${r}`}>
                    {run.rows.map(({ o, i }) => row(o, i))}
                  </ul>
                </li>
              ) : (
                <Fragment key={`-${run.rows[0]?.i}`}>
                  {run.rows.map(({ o, i }) => row(o, i))}
                </Fragment>
              ),
            )}
          </ul>
        </div>
      )}
    </div>
  );
}

/** The choices for a menu of agents, each with its mark. */
export function agentOptions(names: string[], none?: string): Option[] {
  const list: Option[] = names.map((n) => ({
    value: n,
    label: n,
    mark: <AgentMark name={n} size={16} />,
  }));
  return none === undefined ? list : [{ value: "", label: none }, ...list];
}

export type StrokeState = "idle" | "working" | "waiting" | "failed" | "done";

/**
 * A surface known by its edge. With no `agent` the edge is the neutral rule,
 * which is right for anything a person or the system made. With an `agent` the
 * edge takes that agent's hue, and `state` says how the agent stands: working
 * breathes, waiting on a person is dashed and still, failed is red.
 */
export function Stroke({
  agent,
  state = "idle",
  edge = "start",
  className = "",
  testId = "stroke",
  children,
}: {
  /** The agent that made or owns what is inside. Leave out for people and the system. */
  agent?: string;
  state?: StrokeState;
  /** Where the line is drawn: the leading side, underneath, or all the way around. */
  edge?: "start" | "under" | "around";
  className?: string;
  testId?: string;
  children: ReactNode;
}) {
  return (
    <div
      data-testid={testId}
      data-agent={agent}
      data-state={agent ? state : undefined}
      data-edge={edge}
      className={`humagen-stroke ${className}`}
      style={agent ? ({ "--humagen-hue": hueOf(agent) } as CSSProperties) : undefined}
    >
      {children}
    </div>
  );
}

/**
 * Whether a run is at work: accepted or running. One waiting on a person is
 * not, so nothing about it animates; nor is one that has ended.
 */
export function isWorking(status: Run["status"]): boolean {
  return strokeOf(status) === "working";
}

/** Which stroke state a run's status is. */
export function strokeOf(status: Run["status"]): StrokeState {
  // A stopped run is at rest: it is neither working nor a failure.
  return status === "failed"
    ? "failed"
    : status === "parked"
      ? "waiting"
      : status === "completed"
        ? "done"
        : status === "stopped"
          ? "idle"
          : "working";
}

export { dollars };
