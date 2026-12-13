import { useEffect, useSyncExternalStore } from "react";
import { type AgentReadiness, api, type Me } from "./api.ts";
import type { Route } from "./route.ts";
import { noteSetupOpen } from "./settingsLinks.tsx";

/**
 * Whether the workspace's agents can answer, as `ready` on GET /api/v1/me says
 * it (RFC 0019). It is read with the session, again when Home opens while
 * they cannot, and every 30 seconds after that until they can. `fix` is the
 * page that fixes why not, for someone who may fix it there: Set up for a
 * model provider, Health for the sandbox.
 */
export interface Readiness extends AgentReadiness {
  fix?: Route;
}

let known: Readiness | undefined;
let readAt = 0;
const watchers = new Set<() => void>();

/** Keep what GET /api/v1/me said. */
export function knowReadiness(me: Pick<Me, "ready" | "permissions">): void {
  const r = me.ready;
  readAt = Date.now();
  known = r && {
    ...r,
    fix:
      r.ok || !me.permissions?.includes("clients:write")
        ? undefined
        : r.cause === "sandbox_down"
          ? { page: "monitor", tab: "health" }
          : { page: "settings", section: "setup" },
  };
  // A model provider that cannot answer marks a step of Set up open again, so
  // Settings opens there, unless the person left Set up (settingsRoute).
  if (r && !r.ok && r.cause !== "sandbox_down") noteSetupOpen(true);
  for (const tell of watchers) tell();
}

/** Read it again, unless it was read in the last few seconds. */
export function rereadReadiness(now = false): Promise<void> {
  if (!now && Date.now() - readAt < 5_000) return Promise.resolve();
  return api.me().then(knowReadiness, () => {});
}

const now = () => known;

function watch(tell: () => void): () => void {
  watchers.add(tell);
  return () => {
    watchers.delete(tell);
  };
}

/** What is known, kept current while agents cannot answer. Undefined from a server that does not say. */
export function useReadiness(): Readiness | undefined {
  const ready = useSyncExternalStore(watch, now, now);
  const waiting = ready?.ok === false;
  useEffect(() => {
    if (!waiting) return;
    const again = () => {
      if (document.visibilityState !== "hidden") void rereadReadiness();
    };
    again();
    const timer = window.setInterval(again, 30_000);
    return () => window.clearInterval(timer);
  }, [waiting]);
  return ready;
}
