import {
  CalendarIcon,
  DatabaseIcon,
  FileIcon,
  GitHubIcon,
  MessageIcon,
  SlackIcon,
} from "@humagen/renderweb";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@humagen/renderweb/ui/select";
import type { MouseEvent, ReactNode } from "react";
import { ConnectionLogo } from "./ConnectionLogo.tsx";
import { AgentMark, filterHeight, MoreMenu, type PageAction } from "./ui.tsx";

/**
 * How an item's facts are shown: a state is a filled pill, a place or owner is
 * an outlined tag, and an item is a card. Pipes and dashes are only for page
 * level metadata, never inside an item.
 */
export type Tone = "bad" | "warn" | "ok" | "accent" | "neutral";

const toneClass: Record<Tone, string> = {
  bad: "text-aui-bad bg-[color-mix(in_oklab,var(--aui-bad)_14%,transparent)]",
  warn: "text-aui-warn bg-[color-mix(in_oklab,var(--aui-warn)_14%,transparent)]",
  ok: "text-aui-ok bg-[color-mix(in_oklab,var(--aui-ok)_14%,transparent)]",
  accent: "text-aui-accent bg-[color-mix(in_oklab,var(--aui-accent)_14%,transparent)]",
  neutral: "text-aui-muted bg-aui-hover",
};

/** A state: priority, status, health. Filled, so it reads before the text around it. */
export function Pill({
  tone = "neutral",
  size = "default",
  children,
}: {
  tone?: Tone;
  size?: "compact" | "default";
  children: ReactNode;
}) {
  const sizing = size === "compact" ? "h-4 px-1.5" : "h-5 px-2";
  const edge =
    size === "compact" && tone === "neutral" ? "ring-1 ring-inset ring-aui-muted/25" : "";
  return (
    <span
      className={`inline-flex shrink-0 items-center rounded-full font-medium text-aui-2xs ${sizing} ${toneClass[tone]} ${edge}`}
    >
      {children}
    </span>
  );
}

/** A place or an owner: a project, an agent, a source. Outlined, so it stays quiet. */
export function Tag({ icon, children }: { icon?: ReactNode; children: ReactNode }) {
  return (
    <span className="inline-flex h-5 min-w-0 max-w-full shrink items-center gap-1 rounded-full border border-aui-border px-2 text-aui-2xs text-aui-muted">
      {icon}
      <span className="min-w-0 truncate">{children}</span>
    </span>
  );
}

export function AgentTag({ name }: { name: string }) {
  return <Tag icon={<AgentMark name={name} size={12} />}>@{name}</Tag>;
}

const statusTone: Record<string, Tone> = {
  working: "accent",
  waiting: "warn",
  failed: "bad",
  done: "ok",
  stopped: "neutral",
};

export function StatusPill({ status }: { status: string }) {
  return (
    <Pill tone={statusTone[status] ?? "neutral"}>
      {status[0]?.toUpperCase()}
      {status.slice(1)}
    </Pill>
  );
}

export function PriorityPill({ priority }: { priority: "urgent" | "normal" | "low" }) {
  return (
    // Only Urgent is colored: a warning color on the ordinary priority made every alert look like trouble.
    <Pill tone={priority === "urgent" ? "bad" : "neutral"}>
      {priority === "urgent" ? "Urgent" : priority === "normal" ? "Normal" : "Low"}
    </Pill>
  );
}

const dotTone: Record<string, string> = {
  working: "bg-aui-accent motion-safe:animate-pulse",
  waiting: "bg-aui-warn",
  failed: "bg-aui-bad",
  done: "bg-aui-ok",
  stopped: "bg-aui-muted/70",
};

/** A state as a small dot and its word, for a table's status column. */
export function StatusDot({ status }: { status: string }) {
  return (
    <span className="flex items-center gap-2 text-aui-muted text-aui-xs">
      <span
        aria-hidden
        className={`size-2 shrink-0 rounded-full ${dotTone[status] ?? "bg-aui-muted/70"}`}
      />
      {status[0]?.toUpperCase()}
      {status.slice(1)}
    </span>
  );
}

/** An agent as its mark and its proper name, for a table's agent column. */
export function AgentCell({ name, shown }: { name: string; shown: string }) {
  return (
    <span className="flex min-w-0 items-center gap-2 text-aui-xs text-aui-fg">
      <span aria-hidden className="flex size-[18px] shrink-0 items-center">
        <AgentMark name={name} size={18} />
      </span>
      <span className="truncate">{shown}</span>
    </span>
  );
}

/** The grid every entity's cards sit in: as many 20rem columns as fit, one on a phone. */
export const itemGrid =
  "grid min-w-0 grid-cols-[repeat(auto-fill,minmax(min(100%,20rem),1fr))] gap-3";

/** A plain click on an in-app link moves the address and tells the router, as Back would. */
export function follow(event: MouseEvent<HTMLAnchorElement>, onOpen?: () => void) {
  if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey)
    return;
  const to = event.currentTarget.getAttribute("href") ?? "";
  if (onOpen) {
    event.preventDefault();
    onOpen();
  } else if (to.startsWith("/")) {
    event.preventDefault();
    window.history.pushState(null, "", to);
    window.dispatchEvent(new PopStateEvent("popstate"));
  }
}

// Keep text selectable and the title the only keyboard stop for opening a card.
function openCard(e: MouseEvent<HTMLElement>) {
  const card = e.currentTarget;
  const target = e.target;
  if (e.defaultPrevented || e.button || e.metaKey || e.ctrlKey || e.altKey || e.shiftKey) return;
  if (
    !(target instanceof Element) ||
    !card.contains(target) ||
    target.closest('a,button,input,select,textarea,label,summary,[role="button"],[contenteditable]')
  )
    return;
  const selection = window.getSelection();
  if (selection && !selection.isCollapsed && card.contains(selection.anchorNode)) return;
  card.querySelector<HTMLElement>(".linked-card-title")?.click();
}

export function ItemCard({
  title,
  media,
  current,
  mark,
  status,
  description,
  descriptionLines = 1,
  facts,
  time,
  menu,
  menuLabel,
  figures,
  actions,
  onOpen,
  href,
  children,
}: {
  title: ReactNode;
  media?: ReactNode;
  /** The item open beside the list. */
  current?: boolean;
  mark?: ReactNode;
  status?: ReactNode;
  description?: ReactNode;
  descriptionLines?: 1 | 2;
  facts?: ReactNode;
  /** Bottom-aligned numbers with their own optional links. */
  figures?: ReactNode;
  time?: ReactNode;
  menu?: PageAction[];
  /** Distinguish each card's menu, e.g. "More for GitHub". */
  menuLabel?: string;
  actions?: ReactNode;
  onOpen?: () => void;
  href?: string;
  children?: ReactNode;
}) {
  // On a touch screen a linked card's title is as tall as a finger needs, with its
  // first line centered in that height. The space under it is a clear border, not
  // padding: a clamped third line would show through padding.
  const titleClass =
    "line-clamp-2 min-h-6 min-w-0 flex-[1_1_7rem] text-left font-medium text-aui-sm text-aui-fg leading-6 outline-none [overflow-wrap:anywhere] linked-card-title pointer-coarse:border-transparent pointer-coarse:border-b-[10px] pointer-coarse:pt-2.5";
  const linked = !!href || !!onOpen;
  // That first line is then a 44px band, and every slot beside the title centers in it.
  const band = linked ? "pointer-coarse:flex pointer-coarse:h-11 pointer-coarse:items-center" : "";
  return (
    <article
      // The hover fill is important: humagen-glass sets its panel outside Tailwind's layers, which would win.
      className={`humagen-glass relative isolate flex h-full min-w-0 flex-col gap-3 rounded-aui-lg p-4 ${linked ? "cursor-pointer hover:!bg-aui-hover" : ""} ${current ? "outline-2 outline-aui-accent -outline-offset-1" : ""}`}
      data-current={current ? "true" : undefined}
      data-linked-card={linked || undefined}
      onClick={linked ? openCard : undefined}
    >
      {media && <div className="-mx-4 -mt-4 overflow-hidden rounded-t-aui-lg">{media}</div>}
      <header className="flex min-w-0 flex-wrap items-start gap-x-2 gap-y-1">
        {mark && (
          <span
            className={`flex size-6 shrink-0 items-center justify-center ${linked ? "pointer-coarse:h-11" : ""}`}
          >
            {mark}
          </span>
        )}
        {href ? (
          <a
            href={href}
            onClick={(event) => follow(event, onOpen)}
            aria-current={current ? "true" : undefined}
            className={titleClass}
          >
            {title}
          </a>
        ) : onOpen ? (
          <button
            type="button"
            onClick={onOpen}
            aria-current={current ? "true" : undefined}
            className={titleClass}
          >
            {title}
          </button>
        ) : (
          <h3 className="line-clamp-2 min-w-0 flex-1 font-medium text-aui-sm text-aui-fg leading-6">
            {title}
          </h3>
        )}
        {status && <span className={`relative z-10 shrink-0 ${band}`}>{status}</span>}
        {time && (
          <span
            className={`relative z-10 shrink-0 text-aui-2xs text-aui-muted tabular-nums ${band}`}
          >
            {time}
          </span>
        )}
        {menu && menu.length > 0 && (
          <span
            className={`relative z-10 -my-1.5 -mr-1.5 shrink-0 ${linked ? "pointer-coarse:my-0" : ""}`}
          >
            <MoreMenu items={menu} label={menuLabel} />
          </span>
        )}
      </header>
      {description && (
        <p
          className={`${descriptionLines === 2 ? "line-clamp-2" : "line-clamp-1"} min-w-0 [overflow-wrap:anywhere] text-aui-muted text-aui-xs max-sm:text-aui-sm`}
        >
          {description}
        </p>
      )}
      {facts && (
        <div className="relative z-10 flex min-w-0 flex-wrap items-center gap-1.5 self-start">
          {facts}
        </div>
      )}
      {children && <div className="relative z-10 min-w-0">{children}</div>}
      {figures && <div className="mt-auto min-w-0">{figures}</div>}
      {actions && (
        <footer className="relative z-10 mt-auto flex flex-wrap items-center gap-2 pt-1">
          {actions}
        </footer>
      )}
    </article>
  );
}

/** What a reference points at, which picks its mark. */
export type ReferenceKind =
  | "slack"
  | "github"
  | "schedule"
  | "file"
  | "corpus"
  | "agent"
  | "session"
  | "url"
  /** A connected provider (Snowflake, BigQuery, Drive, S3…): its own logo, from `provider`. */
  | "provider";

function referenceMark(
  kind: ReferenceKind | undefined,
  label: string,
  provider?: string,
): ReactNode {
  switch (kind) {
    case "provider":
      // Any provider ConnectionLogo knows draws its logo; one it does not, its initial.
      return provider ? (
        <span
          aria-hidden="true"
          className="inline-flex shrink-0 [&>*]:size-3 [&>span]:rounded-sm [&>span]:text-aui-2xs [&>span]:leading-none"
        >
          <ConnectionLogo id={provider} name={provider} />
        </span>
      ) : (
        <DatabaseIcon size={12} aria-hidden />
      );
    case "slack":
      return <SlackIcon size={12} aria-hidden />;
    case "github":
      return <GitHubIcon size={12} aria-hidden />;
    case "schedule":
      return <CalendarIcon size={12} aria-hidden />;
    case "file":
      return <FileIcon size={12} aria-hidden />;
    case "corpus":
      return <DatabaseIcon size={12} aria-hidden />;
    case "agent":
      return <AgentMark name={label.replace(/^@/, "")} size={12} />;
    case "session":
      return <MessageIcon size={12} aria-hidden />;
    default:
      return null;
  }
}

/**
 * The one chip for every reference in the console: an origin (the Slack
 * thread or PR a session started in), what an agent pulled in, an item or a
 * backlink, a knowledge source ("Uploads · 1 item"), a search hit, a child
 * session. A leading mark for what it points at, a label, an optional count,
 * and a link when it has a target: a web address opens in a new tab, a
 * console path opens here. Pill stays for status; Tag for plain facts.
 */
export function Reference({
  kind,
  mark,
  provider,
  label,
  count,
  href,
  download,
  onOpen,
  title,
}: {
  kind?: ReferenceKind;
  /** A more specific mark for this reference when the kind has several formats. */
  mark?: ReactNode;
  /** With `kind: "provider"`, the provider's id, such as `snowflake`, `bigquery`, `drive` or `s3`. */
  provider?: string;
  label: string;
  count?: number;
  href?: string;
  download?: string;
  onOpen?: () => void;
  /** A longer line on hover. */
  title?: string;
}) {
  const body = (
    <>
      {mark ?? referenceMark(kind, label, provider)}
      <span className="min-w-0 truncate">{label}</span>
      {count !== undefined && <span className="shrink-0 tabular-nums">· {count}</span>}
    </>
  );
  const shape =
    "inline-flex h-5 min-w-0 max-w-full shrink items-center gap-1 rounded-full border border-aui-border px-2 text-aui-2xs text-aui-muted";
  const hint = title ?? label;
  if (href) {
    const external = /^https?:\/\//.test(href);
    return (
      <a
        href={href}
        title={hint}
        data-reference={kind ?? "url"}
        onClick={external || download !== undefined ? undefined : (event) => follow(event, onOpen)}
        download={download}
        {...(external ? { target: "_blank", rel: "noreferrer" } : {})}
        className={`${shape} ${download === undefined ? "" : "min-h-11 min-w-11"} hover:bg-aui-hover hover:text-aui-fg focus-visible:outline-2 focus-visible:outline-aui-accent`}
      >
        {body}
      </a>
    );
  }
  if (onOpen)
    return (
      <button
        type="button"
        title={hint}
        data-reference={kind ?? "url"}
        onClick={onOpen}
        className={`${shape} hover:bg-aui-hover hover:text-aui-fg focus-visible:outline-2 focus-visible:outline-aui-accent`}
      >
        {body}
      </button>
    );
  return (
    <span title={hint} data-reference={kind ?? "url"} className={shape}>
      {body}
    </span>
  );
}

const ALL = "__all";

/**
 * A filter beside a search box: shadcn Select, sized to its value, the same
 * height as the search and segmented controls. An empty value means "all".
 */
export function FilterSelect<T extends string>({
  label,
  value,
  options,
  onChange,
}: {
  label: string;
  value: T | "";
  options: { value: T | ""; label: string }[];
  onChange: (next: T | "") => void;
}) {
  return (
    <Select
      value={value === "" ? ALL : value}
      onValueChange={(v) => onChange(v === ALL ? "" : (v as T))}
    >
      <SelectTrigger aria-label={label} className={`${filterHeight} min-w-32`}>
        <SelectValue />
      </SelectTrigger>
      <SelectContent align="end">
        {options.map((o) => (
          <SelectItem key={o.value || ALL} value={o.value === "" ? ALL : o.value}>
            {o.label}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  );
}
