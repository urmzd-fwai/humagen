import { lazy, Suspense, useCallback, useEffect, useRef, useState } from "react";
import { needsYou } from "./conversationList.ts";
import { applyNamed, type SessionNews } from "./runNews.ts";
import {
  type AgentSessionSummary,
  type Alert,
  attentionAlerts,
  orderAlerts,
  sessionCenter,
} from "./sessionCenter.ts";

const HomeDecisions = lazy(() => import("./HomeDecisions.tsx"));
const failure = (error: unknown) =>
  error instanceof Error ? error.message : "This could not be loaded. Try again.";
/** How often the alerts are read while the workspace's stream is connected and says when they change. */
export const ATTENTION_LIVE_MS = 5 * 60_000;
/** How often the alerts are read while the stream is away and says nothing. */
export const ATTENTION_AWAY_MS = 30_000;

/**
 * The alerts that wait on the reader, and how many. The count is asked for on
 * its own first, a small bounded read, so Home's line and the badge show it
 * without waiting for the alerts; once they are read the count is theirs.
 *
 * An alert that opens reaches the reader's inbox, and the stream says when
 * the inbox changes, which reads the alerts again (`refresh`). So while the
 * stream is `live` they are read again only now and then, for a snooze that
 * ends by itself; while it is away, every 30 seconds.
 */
export function useSessionAttention(canRead: boolean, tick: unknown, live = false) {
  const [alerts, setAlerts] = useState<Alert[]>([]);
  const [count, setCount] = useState(0);
  const request = useRef(0);
  // Whether the alerts have been read: until then the count comes by itself.
  const listed = useRef(false);
  const [problem, setProblem] = useState<string>();
  const refresh = useCallback(() => {
    const generation = ++request.current;
    if (!canRead) {
      setAlerts([]);
      setCount(0);
      return;
    }
    if (!listed.current)
      sessionCenter.waiting().then(
        (n) => {
          if (generation === request.current && !listed.current) setCount(n);
        },
        () => {},
      );
    sessionCenter.alerts({ mine: "true", state: "open" }).then(
      (rows) => {
        if (generation !== request.current) return;
        const mine = orderAlerts(rows.filter((a) => !!a.session));
        listed.current = true;
        setAlerts(mine);
        setCount(attentionAlerts(mine).length);
        setProblem(undefined);
      },
      (e) => {
        if (generation === request.current) setProblem(failure(e));
      },
    );
  }, [canRead]);
  // biome-ignore lint/correctness/useExhaustiveDependencies: tick asks for a fresh read
  useEffect(() => {
    refresh();
    return () => {
      request.current++;
    };
  }, [refresh, tick]);
  useEffect(() => {
    const timer = window.setInterval(refresh, live ? ATTENTION_LIVE_MS : ATTENTION_AWAY_MS);
    return () => window.clearInterval(timer);
  }, [refresh, live]);
  return { alerts, problem, refresh, count };
}
/** What Home asks for: the reader's own sessions that people started. */
const own = { roots: "true", mine: "true" };
/** How many sessions that need the reader Home shows. */
const SHOWN = 3;

/**
 * Use the same reader-specific waiting rows and session links as Sessions.
 * They are read when Home opens and when the news says Home may have missed
 * a change; other news names the sessions that changed, and only those are
 * read again (runNews.ts).
 */
export function HomeStarted({
  news,
  onHasSessions,
}: {
  news?: SessionNews;
  onHasSessions: (has: boolean) => void;
}) {
  const [waiting, setWaiting] = useState<AgentSessionSummary[]>([]);
  const lastWhole = useRef(0);
  if (news?.whole) lastWhole.current = news.seq;
  const reread = lastWhole.current;
  // biome-ignore lint/correctness/useExhaustiveDependencies: reread asks for a fresh read
  useEffect(() => {
    let live = true;
    sessionCenter.sessions({ ...own, status: "waiting", limit: "30" }).then(
      (page) => {
        // The whole page is held, so one that stops waiting makes room for the next.
        if (live) setWaiting(page.sessions.filter((s) => needsYou(s.conversation)));
      },
      () => {
        if (live) setWaiting([]);
      },
    );
    sessionCenter.sessions({ ...own, limit: "1" }).then(
      (r) => {
        if (live) onHasSessions(r.sessions.length > 0);
      },
      () => {},
    );
    return () => {
      live = false;
    };
  }, [reread, onHasSessions]);
  // biome-ignore lint/correctness/useExhaustiveDependencies: the news is read once per seq
  useEffect(() => {
    if (!news || news.whole || news.sessions.length === 0) return;
    let live = true;
    const asked = news.sessions;
    sessionCenter.named(own, asked).then(
      (found) => {
        if (!live) return;
        if (found.length > 0) onHasSessions(true);
        const needs = found.filter((s) => s.status === "waiting" && needsYou(s.conversation));
        setWaiting((held) => applyNamed(held, asked, needs));
      },
      () => {},
    );
    return () => {
      live = false;
    };
  }, [news?.seq]);
  return waiting.length ? (
    <Suspense fallback={null}>
      <HomeDecisions waiting={waiting.slice(0, SHOWN)} />
    </Suspense>
  ) : null;
}
