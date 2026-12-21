import {
  Sheet,
  SheetBar,
  SheetBody,
  SheetDescription,
  SheetFooter,
  SheetPanel,
  SheetTitle,
} from "@humagen/renderweb/ui/sheet";
import {
  createContext,
  type ReactNode,
  type RefObject,
  useContext,
  useLayoutEffect,
  useRef,
} from "react";

/** Whether what is drawn sits in a drawer, so its actions know where to stand. */
const InDrawer = createContext(false);

/**
 * The one drawer: a form or a picker opened from a page, beside it (DES-164).
 * It slides in from the right (200ms, quadratic ease-in-out; still under reduced motion),
 * heads itself with its title and Close, scrolls its body, keeps focus inside
 * while open, closes on Escape, and gives focus back to what opened it. A form
 * in it ends with `DrawerFooter`, which holds Cancel and the primary action on
 * the drawer's bottom edge.
 *
 * What it holds is kept on view while it slides away, and dropped once it
 * has gone, so a form starts fresh each time it opens. A panel that docks beside a conversation is the `Inspector`, not a drawer.
 */
export function Drawer({
  open,
  title,
  description,
  wide = false,
  fullWidth = false,
  returnFocus,
  portalContainer,
  onClose,
  children,
}: {
  open: boolean;
  title: string;
  /** Read by assistive technology when the drawer opens; not shown. */
  description?: string;
  /** For a picker that lists things side by side. */
  wide?: boolean;
  /** A navigation menu that temporarily replaces the entire page. */
  fullWidth?: boolean;
  /**
   * Where focus goes on close, such as the button that opened the drawer
   * from a menu that has since closed, or a function that finds it then.
   * Without it, or when it is gone, focus goes back to what had it.
   */
  returnFocus?: RefObject<HTMLElement | null> | (() => HTMLElement | null | undefined);
  /** Stay in a native modal inspector when the rest of the page is inert. */
  portalContainer?: HTMLElement | null;
  onClose: () => void;
  children: ReactNode;
}) {
  const shown = useRef({ title, children });
  if (open) shown.current = { title, children };
  const body = useRef<HTMLDivElement>(null);
  const opener = useRef<HTMLElement | null>(null);
  useLayoutEffect(() => {
    if (!open) return;
    // The portal mounts its fields after the drawer opens. Save focus
    // before a React autoFocus field or the dialog takes it.
    const active = document.activeElement;
    if (active instanceof HTMLElement && !body.current?.contains(active)) {
      opener.current = active;
    }
  }, [open]);
  return (
    <Sheet open={open} onOpenChange={(next) => !next && onClose()}>
      <SheetPanel
        portalContainer={portalContainer}
        {...(description ? {} : { "aria-describedby": undefined })}
        className={fullWidth ? "sm:max-w-none" : wide ? "sm:max-w-xl" : undefined}
        onOpenAutoFocus={(event) => {
          // Focus starts in the body, on a field that asked for it or else the
          // first control, not on Close; a drawer with none focuses itself.
          const inside = body.current;
          if (!inside) return;
          if (inside.contains(document.activeElement)) {
            event.preventDefault();
            return;
          }
          const first = inside.querySelector<HTMLElement>(FIRST_CONTROL);
          if (first) {
            event.preventDefault();
            first.focus();
          }
        }}
        onCloseAutoFocus={(event) => {
          const preferred =
            typeof returnFocus === "function" ? returnFocus() : returnFocus?.current;
          const target = preferred?.isConnected ? preferred : opener.current;
          if (target?.isConnected) {
            event.preventDefault();
            target.focus();
          }
        }}
      >
        <SheetBar>
          <SheetTitle className="min-w-0 truncate text-aui-base">{shown.current.title}</SheetTitle>
          {description && <SheetDescription className="sr-only">{description}</SheetDescription>}
        </SheetBar>
        <SheetBody ref={body}>
          <InDrawer.Provider value={true}>{shown.current.children}</InDrawer.Provider>
        </SheetBody>
      </SheetPanel>
    </Sheet>
  );
}

/** Where focus starts in a drawer: the first control that takes typing or a press. */
const FIRST_CONTROL = [
  "input:not([type=hidden]):not(:disabled)",
  "select:not(:disabled)",
  "textarea:not(:disabled)",
  "button:not(:disabled)",
  "a[href]",
  '[tabindex]:not([tabindex="-1"])',
].join(", ");

/**
 * A form's actions, at the right: Cancel, then the primary one. Put it last inside
 * the `<form>`, whose root is a flex column. In a drawer it stays on the
 * drawer's bottom edge while the fields scroll; a form that is also drawn
 * elsewhere, such as in a popover, gets the same actions as a plain row there.
 */
export function DrawerFooter({ children }: { children: ReactNode }) {
  return useContext(InDrawer) ? (
    <SheetFooter>{children}</SheetFooter>
  ) : (
    <div className="flex flex-wrap items-center justify-end gap-2">{children}</div>
  );
}
