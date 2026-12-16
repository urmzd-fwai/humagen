import { createContext, useCallback, useContext, useEffect, useRef, useState } from "react";
import { coworking, type Marks } from "./api.ts";
import { NO_MARKS } from "./conversationList.ts";

/** Keep header and sidebar marks in sync after an accepted mutation. */
export function publishMarks(marks: Marks) {
  window.dispatchEvent(new CustomEvent("humagen:marks", { detail: marks }));
}

/**
 * When the reader had last read the session they opened, as it stood before
 * opening it marked it read: the thread draws a divider above
 * what came after. It is kept once a visit, when a session is opened, so an
 * answer that arrives while it is open does not move it.
 */
const opened: { id: string; before?: string } = { id: "" };
const openedWatchers = new Set<() => void>();

function keepOpened(id: string, before: string | undefined) {
  opened.id = id;
  opened.before = before;
  for (const watch of openedWatchers) watch();
}

/**
 * When the reader last read this session before they opened it this time,
 * or nothing: before their first mark, and while it is not known yet. The
 * visit ends when the session's view goes, so coming back to it later waits
 * for that visit's own, never the last one's.
 */
export function useSeenBefore(id: string): string | undefined {
  const [at, setAt] = useState(() => (opened.id === id ? opened.before : undefined));
  useEffect(() => {
    const look = () => {
      if (opened.id === id) setAt(opened.before);
    };
    look();
    openedWatchers.add(look);
    return () => {
      openedWatchers.delete(look);
      if (opened.id === id) {
        opened.id = "";
        opened.before = undefined;
      }
    };
  }, [id]);
  return at;
}

/**
 * The reader's own marks on conversations: archived for them, when they last
 * read each, and the tips they dismissed. Archiving shows at once and is
 * taken back when the server refuses it.
 */
export function useMarks(enabled: boolean) {
  const [marks, setMarks] = useState<Marks>(NO_MARKS);
  // Whether the saved marks have been read: a one-time tip waits for them,
  // so one already dismissed never flashes in.
  const [loaded, setLoaded] = useState(false);
  // The marks as last read, and the first read, for what an opened session had been read up to.
  const latest = useRef<Marks>(NO_MARKS);
  const first = useRef<Promise<void>>(undefined);
  const keep = useCallback((m: Marks) => {
    latest.current = m;
    setMarks(m);
  }, []);
  useEffect(() => {
    if (!enabled) return;
    const changed = (event: Event) => keep((event as CustomEvent<Marks>).detail);
    window.addEventListener("humagen:marks", changed);
    first.current = coworking
      .marks()
      .then((m) => {
        keep(m);
        setLoaded(true);
      })
      .catch(() => {});
    return () => window.removeEventListener("humagen:marks", changed);
  }, [enabled, keep]);
  const archive = useCallback(
    (id: string, on: boolean) => {
      let was: Marks = NO_MARKS;
      setMarks((m) => {
        was = m;
        const rest = m.archived.filter((a) => a !== id);
        return { ...m, archived: on ? [id, ...rest] : rest };
      });
      return coworking.markThread(id, { archived: on }).then(
        (next) => {
          keep(next);
          publishMarks(next);
        },
        (err) => {
          setMarks(was);
          throw err;
        },
      );
    },
    [keep],
  );
  /**
   * Mark a session read. `opening` says the reader has just opened it: what
   * they had read up to is kept first (useSeenBefore), once the saved marks
   * are in, so the thread can show where the new part starts.
   */
  const read = useCallback(
    (id: string, opening = false) => {
      const mark = () =>
        coworking
          .markThread(id, { read: true })
          .then(keep)
          .catch(() => {});
      // On a direct link the sidebar's effect can run before the parent
      // starts loading marks. Wait for that effect, then for the saved values.
      // A concurrent update must not overwrite the opening mark first.
      void Promise.resolve()
        .then(() => first.current)
        .then(() => {
          // "since" dates the first mark anywhere. Only read[id] belongs
          // to this conversation. Keep the sidebar's separate dot policy.
          if (opening) keepOpened(id, latest.current.read[id]);
          return mark();
        });
    },
    [keep],
  );
  const dismissTip = useCallback(
    (name: string) => {
      setMarks((m) => (m.tips.includes(name) ? m : { ...m, tips: [...m.tips, name] }));
      coworking
        .dismissTip(name)
        .then(keep)
        .catch(() => {});
    },
    [keep],
  );
  const dismissStep = useCallback(
    (run: string) => {
      setMarks((m) => ({ ...m, steps: [...(m.steps ?? []), run] }));
      // Refused, the step comes back, and the caller says so.
      return coworking.dismissStep(run).then(keep, (err) => {
        setMarks((m) => ({ ...m, steps: m.steps?.filter((s) => s !== run) }));
        throw err;
      });
    },
    [keep],
  );
  return { marks, loaded, archive, read, dismissTip, dismissStep };
}

/** The console's one reading of the marks (App), so each view does not read them again. */
export const SharedMarks = createContext<ReturnType<typeof useMarks> | undefined>(undefined);

/** The console's marks where App shares them, else this view's own. */
export function useSharedMarks(enabled: boolean): ReturnType<typeof useMarks> {
  const shared = useContext(SharedMarks);
  const own = useMarks(enabled && !shared);
  return shared ?? own;
}
