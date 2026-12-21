import { Dialog as SheetPrimitive } from "radix-ui";
import type * as React from "react";
import { XIcon } from "../icons.tsx";
import { cn } from "../lib/utils.ts";

/**
 * shadcn/ui Sheet on Radix Dialog: details slide in beside the page, not under it.
 * Radix keeps focus inside while it is open, closes it on Escape and gives
 * focus back on close. The console opens it only through `Drawer`
 * (`@humagen/web`), which lays out its header, body and footer (DES-164).
 */
function Sheet({ ...props }: React.ComponentProps<typeof SheetPrimitive.Root>) {
  return <SheetPrimitive.Root data-slot="sheet" {...props} />;
}

/**
 * How every sheet moves: it slides in from the right over 200ms on a
 * quadratic ease-in-out curve and leaves the same way, the page behind it dims, and under
 * reduced motion it neither slides nor fades.
 */
const sheetMotion =
  "motion-safe:data-[state=open]:animate-aui-drawer-in motion-safe:data-[state=closed]:animate-aui-drawer-out";

function SheetOverlay() {
  return (
    <SheetPrimitive.Overlay
      data-slot="sheet-overlay"
      className="fixed inset-0 z-(--aui-z-sheet) bg-black/35 motion-safe:data-[state=open]:animate-aui-scrim-in motion-safe:data-[state=closed]:animate-aui-scrim-out"
    />
  );
}

/**
 * The drawer's panel: a column of `SheetBar`, `SheetBody` and, inside a form
 * in the body, `SheetFooter`. It does not scroll itself; its body does.
 */
function SheetPanel({
  portalContainer,
  className,
  children,
  ...props
}: React.ComponentProps<typeof SheetPrimitive.Content> & { portalContainer?: HTMLElement | null }) {
  return (
    <SheetPrimitive.Portal container={portalContainer}>
      <SheetOverlay />
      <SheetPrimitive.Content
        data-slot="sheet-panel"
        className={cn(
          "aui-glass fixed inset-y-0 right-0 z-(--aui-z-sheet) flex h-dvh w-full flex-col overflow-hidden border-y-0 border-r-0 text-aui-fg outline-none sm:max-w-md",
          sheetMotion,
          className,
        )}
        {...props}
      >
        {children}
      </SheetPrimitive.Content>
    </SheetPrimitive.Portal>
  );
}

/**
 * The drawer's header: the title on one line and Close at the right, as tall
 * as the page header and on the same divider (DES-027).
 */
function SheetBar({ className, children, ...props }: React.ComponentProps<"div">) {
  return (
    <div
      data-slot="sheet-bar"
      className={cn(
        "flex min-h-16 shrink-0 items-center justify-between gap-3 border-aui-border border-b px-5 py-3 lg:h-[var(--humagen-header-h,4.5rem)] lg:min-h-0",
        className,
      )}
      {...props}
    >
      {children}
      <SheetPrimitive.Close className="ml-auto inline-flex size-9 shrink-0 items-center justify-center rounded-aui text-aui-muted hover:bg-aui-hover hover:text-aui-fg focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-aui-accent pointer-coarse:size-11">
        <XIcon size={16} />
        <span className="sr-only">Close</span>
      </SheetPrimitive.Close>
    </div>
  );
}

/**
 * What scrolls. Its one child grows to the bottom of the panel, so a footer
 * at the end of a short form still sits on the bottom edge.
 */
function SheetBody({ className, children, ...props }: React.ComponentProps<"div">) {
  return (
    <div
      data-slot="sheet-body"
      className={cn("aui-scroll min-h-0 flex-1 overflow-y-auto overscroll-contain", className)}
      {...props}
    >
      <div className="flex min-h-full flex-col p-5 *:grow">{children}</div>
    </div>
  );
}

/**
 * The actions at the right: Cancel, then the primary one at the edge. Put it
 * last inside the form it submits, whose root is a flex column: it stays on
 * the panel's bottom edge while the form scrolls under it, and stays inside
 * the form, so Enter and the submit button still reach it. Its ground is the
 * panel's own color made opaque, so nothing scrolling under it shows through.
 */
function SheetFooter({ className, ...props }: React.ComponentProps<"div">) {
  return (
    <div
      data-slot="sheet-footer"
      className={cn(
        "sticky bottom-0 z-(--aui-z-sticky) -mx-5 -mb-5 mt-auto flex shrink-0 flex-wrap items-center justify-end gap-2 border-aui-border border-t bg-[oklch(from_var(--aui-glass-bg)_l_c_h_/_1)] px-5 pt-4 pb-[max(1rem,env(safe-area-inset-bottom))]",
        className,
      )}
      {...props}
    />
  );
}

/**
 * The older padded sheet, kept only for the call sites not yet on `Drawer`
 * (Corpora.tsx and WorkspaceSetup.tsx, a follow-up). It moves as a drawer
 * does. `drawer-guard.test.ts` names who may still use it.
 */
function SheetContent({
  className,
  children,
  ...props
}: React.ComponentProps<typeof SheetPrimitive.Content>) {
  return (
    <SheetPrimitive.Portal>
      <SheetOverlay />
      <SheetPrimitive.Content
        data-slot="sheet-content"
        className={cn(
          "aui-glass fixed inset-y-0 right-0 z-(--aui-z-sheet) flex h-full w-full flex-col gap-4 overflow-y-auto p-6 sm:max-w-md",
          sheetMotion,
          className,
        )}
        {...props}
      >
        {children}
        <SheetPrimitive.Close className="absolute top-4 right-4 inline-flex min-h-6 min-w-6 items-center justify-center rounded-sm p-1 opacity-70 transition-opacity hover:opacity-100 focus-visible:outline-2 focus-visible:outline-ring pointer-coarse:min-h-11 pointer-coarse:min-w-11">
          <XIcon className="size-4" />
          <span className="sr-only">Close</span>
        </SheetPrimitive.Close>
      </SheetPrimitive.Content>
    </SheetPrimitive.Portal>
  );
}

/** The older sheet's header, with `SheetContent`. */
function SheetHeader({ className, ...props }: React.ComponentProps<"div">) {
  return (
    <div
      data-slot="sheet-header"
      className={cn("flex flex-col gap-1 pr-8", className)}
      {...props}
    />
  );
}

function SheetTitle({ className, ...props }: React.ComponentProps<typeof SheetPrimitive.Title>) {
  return (
    <SheetPrimitive.Title
      data-slot="sheet-title"
      className={cn("font-semibold text-foreground", className)}
      {...props}
    />
  );
}

function SheetDescription({
  className,
  ...props
}: React.ComponentProps<typeof SheetPrimitive.Description>) {
  return (
    <SheetPrimitive.Description
      data-slot="sheet-description"
      className={cn("text-muted-foreground text-sm", className)}
      {...props}
    />
  );
}

export {
  Sheet,
  SheetBar,
  SheetBody,
  SheetContent,
  SheetDescription,
  SheetFooter,
  SheetHeader,
  SheetPanel,
  SheetTitle,
};
