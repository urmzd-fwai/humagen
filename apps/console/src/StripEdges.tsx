import { ChevronRightIcon } from "@humagen/renderweb";
import type { RefObject } from "react";

/** The frame a strip (`tabStrip` with `useStrip`, ui.tsx) and its `StripEdges` share. */
export const stripFrame = "humagen-strip-frame relative";

/**
 * The edges of a strip whose tabs go on past it: a chevron at each edge the
 * strip can scroll toward, shown while `useStrip` marks that side
 * (`data-more`), so a tab out of view is not just a fade over empty space.
 * A pointer scrolls the strip most of its width that way; the keyboard
 * already reaches every tab with the arrow keys, and a screen reader reads
 * them all, so the chevrons stay out of both. A press leaves focus where it
 * was (a tab, the pane's heading), never on a chevron that is hidden from
 * assistive technology or about to hide, so Escape still closes the pane.
 * On a touch screen each reaches 44px in, over the strip's fade, with the
 * chevron where a mouse sees it.
 */
export function StripEdges({ strip }: { strip: RefObject<HTMLElement | null> }) {
  const scroll = (by: 1 | -1) => {
    const el = strip.current;
    if (!el) return;
    const still = !!globalThis.matchMedia?.("(prefers-reduced-motion: reduce)").matches;
    el.scrollBy({ left: by * el.clientWidth * 0.75, behavior: still ? "auto" : "smooth" });
  };
  return (
    <>
      {([-1, 1] as const).map((by) => (
        <button
          key={by}
          type="button"
          tabIndex={-1}
          aria-hidden
          data-strip-edge={by < 0 ? "start" : "end"}
          onMouseDown={(event) => event.preventDefault()}
          onClick={() => scroll(by)}
          className={`humagen-strip-edge w-8 pointer-coarse:w-11 ${by < 0 ? "left-0 pointer-coarse:pr-3" : "right-0 pointer-coarse:pl-3"}`}
        >
          <ChevronRightIcon size={16} className={by < 0 ? "rotate-180" : undefined} />
        </button>
      ))}
    </>
  );
}
