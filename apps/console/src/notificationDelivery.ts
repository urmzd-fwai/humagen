import { useCallback, useEffect, useRef, useState } from "react";
import type { NativeNotification } from "../../../packages/client/src/generated/types.ts";
import { api } from "./api.ts";
import { browserNotifications } from "./browserReach.ts";
import { HIDDEN_GRACE_MS, SLOTLESS_POLL_MS } from "./stream.ts";

/*
 * The hook lives apart from the Notifications page so the console, which
 * holds one projection for the navigation, does not load the page with it.
 */

/**
 * How long deliveries go unread while nothing says they changed. Some change
 * with time alone: a snooze ends, retention passes, and the server builds an
 * hourly digest only when a read runs. The stream can also miss an event.
 * The read is slow on the server, so it is not made more often.
 */
export const NOTIFICATIONS_FALLBACK_MS = 60_000;

/**
 * How often a hidden tab reads when the person turned browser notifications
 * on, since showing a delivery while the tab is in the background is what
 * they are for. A hidden tab's stream is closed after HIDDEN_GRACE_MS
 * (stream.ts), so the first timed read waits that long, and the next come at
 * the pace stream.ts gives a tab with no stream. One hidden tab on the origin
 * makes these reads for all of them (NOTIFICATIONS_HIDDEN_LOCK). A hidden tab
 * with browser notifications off makes no timed reads.
 */
export const NOTIFICATIONS_HIDDEN_MS = SLOTLESS_POLL_MS;

/** The Web Lock held by the one hidden tab that makes the timed hidden reads. */
export const NOTIFICATIONS_HIDDEN_LOCK = "humagen-notifications-hidden";

/** After a failed read the next comes this soon, twice as long after each failure, up to the fallback. */
export const NOTIFICATIONS_RETRY_MS = 10_000;

/** A reconnect this soon after a read began is covered by that read. */
export const NOTIFICATIONS_RESUME_COVERED_MS = 2_000;

/**
 * What the console's one event stream says about deliveries: the inbox
 * changed, or the stream connected again after it missed what was sent.
 */
export type NotificationNews = "inbox" | "resumed";

/**
 * Where the hook hears the stream's word. It is told outside React state, so
 * an event renders nothing until a read brings something back.
 */
export interface NotificationNewsSource {
  subscribe(hear: (news: NotificationNews) => void): () => void;
}

/** A source the stream's handlers tell (App.tsx holds the workspace's stream). */
export function notificationNews(): NotificationNewsSource & {
  tell: (news: NotificationNews) => void;
} {
  const listeners = new Set<(news: NotificationNews) => void>();
  return {
    subscribe(hear) {
      listeners.add(hear);
      return () => {
        listeners.delete(hear);
      };
    },
    tell(news) {
      for (const hear of [...listeners]) hear(news);
    },
  };
}

/** The part of `navigator.locks` the hidden reads use: a lock waited for, until withdrawn. */
type HiddenLocks = {
  request(
    name: string,
    options: { signal: AbortSignal },
    held: () => Promise<void>,
  ): Promise<unknown>;
};

/** Why a read is asked for. Only a change queues one more read behind a read in flight. */
type Why = "change" | "resumed" | "shown" | "timer";

/**
 * One reader's delivery projection, shared by navigation and its page. It is
 * read when the reader arrives, when `news` says it may have changed (hidden
 * or not), when the tab is shown again, and on a timer after the last read:
 * NOTIFICATIONS_FALLBACK_MS while the tab is on view, sooner after a failed
 * read, and while it is hidden as NOTIFICATIONS_HIDDEN_MS says.
 */
export function useNotifications(
  enabled: boolean,
  subject?: string,
  news?: NotificationNewsSource,
) {
  const [owner, setOwner] = useState(subject);
  const [rows, setRows] = useState<NativeNotification[]>([]);
  const [loading, setLoading] = useState(enabled);
  const [failed, setFailed] = useState(false);
  const [dismissFailed, setDismissFailed] = useState(false);
  const [busy, setBusy] = useState<string>();
  const [tick, setTick] = useState(0);
  const epoch = useRef(0);
  const serial = useRef(0);
  // Asks the current reader for a read.
  const ask = useRef<(why: Why) => void>(() => {});
  // The stream's word waits a microtask; a reader that starts first covers it with its first read.
  const waiting = useRef<NotificationNews | undefined>(undefined);
  // biome-ignore lint/correctness/useExhaustiveDependencies: tick asks for a fresh read
  useEffect(() => {
    const reader = ++epoch.current;
    waiting.current = undefined;
    let active = false;
    let again = false;
    // When the last read that answered began: what it brought covers a reconnect soon after.
    let covered = Number.NEGATIVE_INFINITY;
    let failures = 0;
    let timer: ReturnType<typeof setTimeout> | undefined;
    // While hidden: since when, and whether this tab makes the timed reads.
    let hiddenAt: number | undefined;
    let leader = false;
    let wanted: AbortController | undefined;
    let release: (() => void) | undefined;
    ask.current = () => {};
    setRows([]);
    setOwner(subject);
    setLoading(enabled);
    setFailed(false);
    setDismissFailed(false);
    setBusy(undefined);
    if (!enabled) return;
    const live = () => epoch.current === reader;
    // The next timed read, counted from now, for the tab as it is now.
    const schedule = () => {
      clearTimeout(timer);
      let wait: number | undefined;
      if (document.visibilityState !== "hidden")
        wait = failures
          ? Math.min(NOTIFICATIONS_FALLBACK_MS, NOTIFICATIONS_RETRY_MS * 2 ** (failures - 1))
          : NOTIFICATIONS_FALLBACK_MS;
      else if (leader && browserNotifications() === "on")
        wait = Math.max(NOTIFICATIONS_HIDDEN_MS, (hiddenAt ?? 0) + HIDDEN_GRACE_MS - Date.now());
      // Browser notifications turned off, in another tab: the hidden reads stop and the lock is let go.
      else if (leader) follow();
      timer = wait === undefined ? undefined : setTimeout(() => read("timer"), wait);
    };
    // Hidden with browser notifications on, the tab waits its turn to make the timed reads.
    const lead = () => {
      if (leader || wanted || browserNotifications() !== "on") return;
      const locks = (navigator as { locks?: HiddenLocks }).locks;
      if (!locks) {
        leader = true;
        return;
      }
      const want = new AbortController();
      wanted = want;
      locks
        .request(
          NOTIFICATIONS_HIDDEN_LOCK,
          { signal: want.signal },
          () =>
            new Promise<void>((done) => {
              wanted = undefined;
              if (!live() || want.signal.aborted) return done();
              leader = true;
              release = done;
              schedule();
            }),
        )
        .catch(() => {});
    };
    const follow = () => {
      wanted?.abort();
      wanted = undefined;
      release?.();
      release = undefined;
      leader = false;
    };
    const refresh = async () => {
      active = true;
      again = false;
      const began = Date.now();
      clearTimeout(timer);
      timer = undefined;
      const request = ++serial.current;
      try {
        const delivered = await api.notifications();
        if (live() && request === serial.current) {
          failures = 0;
          covered = began;
          setRows(delivered);
          setFailed(false);
          setDismissFailed(false);
        }
      } catch {
        if (live() && request === serial.current) {
          failures++;
          setRows([]);
          setFailed(true);
        }
      } finally {
        active = false;
        if (live()) {
          setLoading(false);
          if (again) void refresh();
          else schedule();
        }
      }
    };
    const read = (why: Why) => {
      if (!live()) return;
      if (active) {
        again ||= why === "change";
        return;
      }
      if (why === "resumed" && Date.now() - covered < NOTIFICATIONS_RESUME_COVERED_MS) return;
      // A timer set while browser notifications were on does not read once they are off.
      if (
        why === "timer" &&
        document.visibilityState === "hidden" &&
        browserNotifications() !== "on"
      )
        return schedule();
      void refresh();
    };
    // Shown again, the tab reads at once; hidden, its timer follows the hidden pace.
    const shown = () => {
      if (document.visibilityState !== "hidden") {
        hiddenAt = undefined;
        follow();
        read("shown");
        return;
      }
      hiddenAt = Date.now();
      lead();
      schedule();
    };
    ask.current = read;
    document.addEventListener("visibilitychange", shown);
    // A tab opened in the background is hidden from the start.
    if (document.visibilityState === "hidden") {
      hiddenAt = Date.now();
      lead();
    }
    void refresh();
    return () => {
      epoch.current++;
      clearTimeout(timer);
      document.removeEventListener("visibilitychange", shown);
      follow();
    };
  }, [enabled, subject, tick]);
  useEffect(() => {
    if (!news) return;
    return news.subscribe((word) => {
      const queued = waiting.current !== undefined;
      if (word === "inbox" || !queued) waiting.current = word;
      if (queued) return;
      queueMicrotask(() => {
        const heard = waiting.current;
        waiting.current = undefined;
        if (heard) ask.current(heard === "inbox" ? "change" : "resumed");
      });
    });
  }, [news]);
  const dismiss = useCallback(
    async (id: string) => {
      if (!enabled || busy) return;
      const reader = epoch.current;
      serial.current++;
      setBusy(id);
      try {
        await api.acknowledgeNotification(id);
        if (epoch.current === reader) {
          serial.current++;
          setRows((current) => current.filter((row) => row.id !== id));
          setFailed(false);
          setDismissFailed(false);
        }
      } catch {
        if (epoch.current === reader) {
          setFailed(true);
          setDismissFailed(true);
        }
      } finally {
        if (epoch.current === reader) setBusy(undefined);
      }
    },
    [enabled, busy],
  );
  return {
    rows: enabled && owner === subject ? rows : [],
    loading: enabled && (loading || owner !== subject),
    failed: enabled && owner === subject && failed,
    dismissFailed: enabled && owner === subject && dismissFailed,
    busy,
    dismiss,
    retry: () => setTick((value) => value + 1),
  };
}
