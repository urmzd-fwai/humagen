import { ChevronDownIcon } from "@humagen/renderweb";
import { Drawer } from "@humagen/web";
import { type MouseEvent, type ReactNode, useEffect, useRef, useState } from "react";
import { settingHint, settingName } from "./SettingsFormRow.tsx";
import { boxedRow, boxedRows, dropPointerFocus, Section } from "./ui.tsx";

/** One entry of a settings list: its name, its address and, where the list draws them, its glyph and count. */
export interface NavSection {
  id: string;
  label: string;
  href: string;
  glyph?: ReactNode;
  count?: number;
}

/** A titled group of a settings list. `bare` draws no title, for a group that is its one section. */
export interface NavGroup {
  id: string;
  title: string;
  sections: NavSection[];
  bare?: boolean;
}

/**
 * The sections of a settings page, grouped: a list beside them on a wide
 * screen, and one labelled picker above them on a phone. An agent's settings
 * and Settings both use it, so the two lists read and work the same way.
 */
export function SectionNav({
  label,
  picker,
  groups,
  current,
  onPick,
  className = "",
}: {
  /** The list's accessible name. */
  label: string;
  /** The phone's picker's label. */
  picker: string;
  groups: NavGroup[];
  /** The id of the section on screen. */
  current?: string;
  onPick: (section: NavSection) => void;
  className?: string;
}) {
  const trigger = useRef<HTMLButtonElement>(null);
  const [open, setOpen] = useState(false);
  const selected = groups.flatMap((g) => g.sections).find((s) => s.id === current);
  useEffect(() => {
    if (!open) return;
    const close = () => setOpen(false);
    const wide = window.matchMedia("(min-width: 64rem)");
    window.addEventListener("popstate", close);
    wide.addEventListener("change", close);
    return () => {
      window.removeEventListener("popstate", close);
      wide.removeEventListener("change", close);
    };
  }, [open]);
  // A plain click opens the section in place; a modified one is left to the browser.
  const follow = (section: NavSection) => (e: MouseEvent<HTMLAnchorElement>) => {
    if (e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    e.preventDefault();
    dropPointerFocus(e);
    setOpen(false);
    onPick(section);
  };
  const links = (
    <nav
      aria-label={label}
      className={`flex flex-col gap-4 ${open ? "" : `max-lg:hidden ${className}`}`}
    >
      {groups.map((g) => (
        <div key={g.id} className="flex flex-col gap-0.5">
          {!g.bare && (
            <h2 className="px-2.5 pb-1 text-aui-2xs font-medium uppercase tracking-wide text-aui-muted">
              {g.title}
            </h2>
          )}
          {g.sections.map((s) => (
            <a
              key={s.id}
              href={s.href}
              aria-current={current === s.id ? "page" : undefined}
              data-section={s.id}
              onClick={follow(s)}
              className={`flex min-h-8 pointer-coarse:min-h-11 items-center justify-between gap-2 rounded-aui px-2.5 text-aui-sm transition-colors focus-visible:outline-2 focus-visible:outline-aui-accent ${
                current === s.id
                  ? "bg-aui-hover font-medium text-aui-fg"
                  : "text-aui-muted hover:bg-aui-hover hover:text-aui-fg"
              }`}
            >
              <span className="flex min-w-0 items-center gap-2.5">
                {s.glyph}
                <span className="truncate">{s.label}</span>
              </span>
              {!!s.count && (
                <span className="rounded-full bg-aui-hover px-1.5 text-aui-2xs tabular-nums text-aui-muted">
                  {s.count}
                </span>
              )}
            </a>
          ))}
        </div>
      ))}
    </nav>
  );
  return (
    <>
      <button
        type="button"
        ref={trigger}
        aria-haspopup="dialog"
        aria-expanded={open}
        onClick={() => setOpen(true)}
        className="flex min-h-11 w-full items-center gap-3 rounded-aui border border-aui-border px-3 py-2 text-left text-aui-sm hover:bg-aui-hover focus-visible:outline-2 focus-visible:outline-aui-accent lg:hidden"
      >
        <span className="text-aui-muted">{picker}</span>
        <span className="ml-auto truncate font-medium">{selected?.label}</span>
        <ChevronDownIcon size={16} />
      </button>
      {!open && links}
      <Drawer
        fullWidth
        open={open}
        title={label}
        returnFocus={trigger}
        onClose={() => setOpen(false)}
      >
        {links}
      </Drawer>
    </>
  );
}

/**
 * The parts every settings page is built from, so each reads the same way
 * (owner, 2026-12-10), in the type `SettingsFormRow` names settings with: a
 * group is a title, an optional one-line hint and its
 * rows in one box; a row is what it is at the left and its control at the
 * right, or a field across the box when the field needs the width.
 */

/** A titled group of settings: its rows in one box, under the title. */
export function SettingsGroup({
  title,
  hint,
  count,
  actions,
  list = false,
  children,
}: {
  title: ReactNode;
  hint?: ReactNode;
  count?: number;
  actions?: ReactNode;
  /** Its rows are list items (`li`): the box is the list. */
  list?: boolean;
  children: ReactNode;
}) {
  return (
    <Section title={title} hint={hint} count={count} actions={actions}>
      {list ? (
        <ul className={boxedRows}>{children}</ul>
      ) : (
        <div className={boxedRows}>{children}</div>
      )}
    </Section>
  );
}

/**
 * One setting: its label and a hint at the left, its control at the right
 * (DES-166). `wide` puts the control under the label across the row, for a
 * field that needs the width (a description, a list); `field` gives a select
 * or a short text field a column of its own at the right, under the label on
 * a phone. With `id`, the label names the control that has that id and the
 * hint describes it as `<id>-hint`, so the control needs no aria-label of its
 * own. This replaces `SettingsFormRow`.
 */
export function SettingRow({
  id,
  label,
  hint,
  icon,
  control,
  wide = false,
  field = false,
  muted = false,
}: {
  /** The control's id: the label is then a `<label for>`, and the hint is `<id>-hint`. */
  id?: string;
  label: ReactNode;
  hint?: ReactNode;
  /** A small icon before the label. */
  icon?: ReactNode;
  control?: ReactNode;
  wide?: boolean;
  /** A field (a select, a short input) in a column of its own at the right. */
  field?: boolean;
  /** Its label in the quieter color, for a setting that is off. */
  muted?: boolean;
}) {
  const name = muted ? `${settingName} text-aui-muted` : settingName;
  return (
    <div
      className={`${boxedRow} ${wide ? "flex-col items-stretch" : field ? "max-sm:flex-col max-sm:items-stretch" : ""}`}
    >
      <span className="flex min-w-0 flex-1 items-start gap-3">
        {icon && <span className="mt-0.5 shrink-0 text-aui-muted">{icon}</span>}
        <span className="flex min-w-0 flex-1 flex-col">
          {id ? (
            <label htmlFor={id} className={name}>
              {label}
            </label>
          ) : (
            <span className={name}>{label}</span>
          )}
          {hint && (
            <span id={id ? `${id}-hint` : undefined} className={settingHint}>
              {hint}
            </span>
          )}
        </span>
      </span>
      {control && (
        <span
          className={
            wide
              ? "min-w-0"
              : field
                ? "w-full min-w-0 sm:w-[min(48%,22rem)] sm:shrink-0"
                : "flex max-w-full shrink-0 items-center gap-2"
          }
        >
          {control}
        </span>
      )}
    </div>
  );
}

/**
 * One entry of a history, as a row: a mark on the timeline, its title and
 * tags, who and when at the right, its ⋯, and what it holds folded under it.
 */
export function HistoryRow({
  title,
  tags,
  meta,
  menu,
  current = false,
  children,
}: {
  title: ReactNode;
  tags?: ReactNode;
  meta?: ReactNode;
  menu?: ReactNode;
  /** The entry in use now: a filled mark. */
  current?: boolean;
  /** What opens under it, such as a diff. */
  children?: ReactNode;
}) {
  const head = (
    <span className="flex min-w-0 flex-1 flex-wrap items-center gap-x-3 gap-y-1">
      <span
        aria-hidden
        className={`size-2 shrink-0 rounded-full ${current ? "bg-aui-fg" : "border border-aui-muted"}`}
      />
      <span className="text-aui-sm font-medium text-aui-fg">{title}</span>
      {tags}
    </span>
  );
  return (
    <div className="flex flex-col px-4 py-3">
      <div className="flex min-w-0 items-center gap-3">
        {children ? (
          <details className="group min-w-0 flex-1">
            <summary className="flex cursor-pointer list-none items-center gap-3 rounded-aui focus-visible:outline-2 focus-visible:outline-aui-accent [&::-webkit-details-marker]:hidden">
              {head}
              {meta && (
                <span className="shrink-0 text-aui-xs text-aui-muted tabular-nums">{meta}</span>
              )}
            </summary>
            <div className="pt-3 pl-5">{children}</div>
          </details>
        ) : (
          <>
            {head}
            {meta && (
              <span className="shrink-0 text-aui-xs text-aui-muted tabular-nums">{meta}</span>
            )}
          </>
        )}
        {/* The menu's place is kept on every row, so who and when line up down the history. */}
        <span className="flex w-8 shrink-0 justify-end self-start">{menu}</span>
      </div>
    </div>
  );
}
