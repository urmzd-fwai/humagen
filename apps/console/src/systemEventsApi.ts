import type {
  EventItem,
  HousekeepingEvent,
  HousekeepingRun,
} from "../../../packages/client/src/generated/types.ts";
import { call } from "./api.ts";

/**
 * The reads and the one write of Settings › Events and Automations ›
 * Housekeeping (RFC 0021). Kept apart from api.ts so only those pages load
 * them.
 */
export const eventsApi = {
  /** Every system event, the workspace's choice for it and its picker's agents (RFC 0021). */
  settingsEvents: () => call<{ events: EventItem[] }>("GET", "/api/v1/settings/events"),
  /** Each default handler's row in Automations › Housekeeping. */
  housekeepingEvents: () =>
    call<{ events: HousekeepingEvent[] }>("GET", "/api/v1/housekeeping/events"),
  /** One page of a housekeeping job's runs, newest first. */
  housekeepingRuns: (job: string, before?: string) =>
    call<{ runs: HousekeepingRun[]; next: string }>(
      "GET",
      `/api/v1/housekeeping/runs?job=${encodeURIComponent(job)}${before ? `&before=${encodeURIComponent(before)}` : ""}`,
    ),
  /** Send a dead event to its handler again. */
  retryDeadEvent: (id: string) =>
    call<void>("POST", `/api/v1/housekeeping/events/${encodeURIComponent(id)}/retry`),
};
