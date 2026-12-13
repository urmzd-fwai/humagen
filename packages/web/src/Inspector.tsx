import { XIcon } from "@humagen/renderweb";
import { type ReactNode, useEffect, useId, useLayoutEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { LatestButton, useLatest } from "./Latest.tsx";
import { usePresence } from "./Presence.tsx";

/** A docked inspector on desktop and a native modal on smaller screens. */
export function Inspector({
  open,
  title,
  children,
  onClose,
  onEscape,
  modal = false,
  wide = false,
  expanded = false,
  footer,
  actions,
  lead,
  tabs,
  fill = false,
  working = false,
}: {
  /**
   * What the body shows is still being written. When its end is off view,
   * the control that goes there shows that. The body is never scrolled for
   * the reader.
   */
  working?: boolean;
  /** Controls in the header, before Close. They stay on its one line. */
  actions?: ReactNode;
  open: boolean;
  title: string;
  children: ReactNode;
  onClose: () => void;
  /** A nested selection can step back before closing its inspector. */
  onEscape?: () => void;
  /** A nested picker stays in the native modal layer instead of the desktop dock. */
  modal?: boolean;
  wide?: boolean;
  /** Docked beside the page, it fills the page. */
  expanded?: boolean;
  footer?: ReactNode;
  /** Stays under the header while the body scrolls, such as an intro line. */
  lead?: ReactNode;
  /** A tab strip under the header, which draws its own rule. */
  tabs?: ReactNode;
  /**
   * The body is as tall as the inspector and does not scroll or pad: what is
   * in it lays itself out, as a terminal or a browser view does.
   */
  fill?: boolean;
}) {
  const root = useRef<HTMLDialogElement>(null);
  const heading = useRef<HTMLHeadingElement>(null);
  const label = useId();
  const latest = useLatest({ working, follow: false });
  const [dock, setDock] = useState<HTMLElement | null>(null);
  const { mounted } = usePresence(open);
  const snapshot = useRef({ children, title, footer, lead, tabs });
  if (open) snapshot.current = { children, title, footer, lead, tabs };
  const shown = open ? { children, title, footer, lead, tabs } : snapshot.current;
  useLayoutEffect(() => {
    setDock(modal ? null : document.getElementById("humagen-inspector-dock"));
  }, [modal]);
  useEffect(() => {
    if (!open || !root.current) return;
    const dialog = root.current;
    if (dock && dialog.parentElement !== dock) return;
    const opener = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    const media = window.matchMedia("(max-width: 1023px)");
    const show = () => {
      if (dialog.open) dialog.close();
      if (modal || media.matches) dialog.showModal();
      else dialog.show();
      heading.current?.focus({ preventScroll: true });
    };
    show();
    media.addEventListener("change", show);
    return () => {
      media.removeEventListener("change", show);
      if (dialog.open) dialog.close();
      if (opener?.isConnected) opener.focus({ preventScroll: true });
      else
        document
          .querySelector<HTMLElement>("[data-session-details]")
          ?.focus({ preventScroll: true });
    };
  }, [open, dock, modal]);
  if (!mounted) return null;
  const content = (
    <dialog
      ref={root}
      data-layer="inspector"
      data-wide={wide || undefined}
      data-expanded={expanded || undefined}
      data-fill={fill || undefined}
      inert={!open}
      aria-hidden={!open || undefined}
      aria-labelledby={label}
      onCancel={(event) => {
        if (event.target !== event.currentTarget) return;
        event.preventDefault();
        (onEscape ?? onClose)();
      }}
      onKeyDown={(event) => {
        // A nonmodal desktop dialog also closes with Escape.
        if (event.key === "Escape") {
          event.preventDefault();
          event.stopPropagation();
          (onEscape ?? onClose)();
        }
      }}
      className={`humagen-inspector fixed inset-y-0 right-0 left-auto z-40 aui-glass m-0 h-dvh max-h-none max-w-full flex-col border-y-0 border-r-0 p-0 text-aui-fg open:flex pointer-events-none open:pointer-events-auto translate-x-6 opacity-0 open:translate-none open:opacity-100 starting:open:translate-x-6 starting:open:opacity-0 transition-[opacity,translate,display,overlay] transition-discrete duration-(--aui-dur-overlay) ease-(--aui-ease-overlay) motion-reduce:transition-none backdrop:pointer-events-none open:backdrop:pointer-events-auto backdrop:bg-black/25 backdrop:opacity-0 open:backdrop:opacity-100 starting:open:backdrop:opacity-0 backdrop:transition-opacity backdrop:duration-(--aui-dur-overlay) backdrop:ease-(--aui-ease-overlay) motion-reduce:backdrop:transition-none ${wide ? "w-[min(44rem,100vw)] lg:w-[min(44rem,45vw)]" : "w-[min(24rem,100vw)]"}`}
    >
      <header className="flex min-h-16 shrink-0 items-center justify-between gap-3 border-aui-border border-b px-5 py-3 lg:h-[var(--humagen-header-h,4.5rem)] lg:min-h-0">
        <h2
          ref={heading}
          tabIndex={-1}
          id={label}
          className="min-w-0 truncate font-medium text-aui-sm outline-none"
        >
          {shown.title}
        </h2>
        <span className="ml-auto flex shrink-0 items-center gap-1">{actions}</span>
        <button
          type="button"
          aria-label={`Close ${shown.title}`}
          onClick={onClose}
          className="inline-flex size-9 shrink-0 items-center justify-center rounded-aui text-aui-muted hover:bg-aui-hover hover:text-aui-fg focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-aui-accent"
        >
          <XIcon size={16} />
        </button>
      </header>
      {shown.lead && (
        <div className="shrink-0 border-aui-border border-b px-5 py-4">{shown.lead}</div>
      )}
      {/* On a phone the tabs keep the 16px side gutter every control keeps. */}
      {shown.tabs && <div className="shrink-0 px-2 max-sm:px-4">{shown.tabs}</div>}
      {fill ? (
        <div className="flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden">{shown.children}</div>
      ) : (
        <div className="relative flex min-h-0 min-w-0 flex-1 flex-col">
          <div
            ref={latest.scroller}
            onScroll={latest.onScroll}
            tabIndex={-1}
            className="aui-scroll min-h-0 min-w-0 flex-1 overflow-y-auto p-5 outline-none"
          >
            <div ref={latest.content} className="min-h-full">
              {shown.children}
            </div>
          </div>
          <LatestButton look={latest.look} onJump={latest.jump} scroller={latest.scroller} />
        </div>
      )}
      {shown.footer && (
        <footer className="flex shrink-0 flex-wrap items-center justify-end gap-2 border-aui-border border-t px-5 py-4">
          {shown.footer}
        </footer>
      )}
    </dialog>
  );
  return !modal && dock ? createPortal(content, dock) : content;
}
