import { defaultCopy } from "@humagen/components/copy";
import type {
  AgentSession,
  AgentSessionPage,
  AgentSessionSummary,
  Alert,
  AlertCount,
  ChangeAlertStateBody,
  ListAlertsResponse,
} from "../../../packages/client/src/generated/types.ts";
import { call, named, type ThreadSummary } from "./api.ts";
import { parse, type Route } from "./route.ts";
export type { AgentSessionSummary, Alert };
// Keep mine=true so older servers fall back to personal sessions.
export const recentRoots = { roots: "true", mine: "true", include_shared: "true" };
export const sessionCenter = {
  sessions: (filters: Record<string, string> = {}) =>
    call<AgentSessionPage>(
      "GET",
      `/api/v1/sessions?${new URLSearchParams({ limit: "50", ...filters })}`,
    ),
  /**
   * Only the sessions named, at most 50, that the filters keep, as a page
   * with the same filters shows them: what an event named, read again.
   */
  named: (filters: Record<string, string>, ids: readonly string[]) =>
    call<AgentSessionPage>("GET", `/api/v1/sessions?${named(ids, filters)}`).then(
      (r) => r.sessions,
    ),
  alerts: (filters: Record<string, string> = {}) =>
    call<ListAlertsResponse>("GET", `/api/v1/alerts?${new URLSearchParams(filters)}`).then(
      (r) => r.alerts,
    ),
  /** How many alerts wait on the reader: the count alone, which answers before the alerts do. */
  waiting: () => call<AlertCount>("GET", "/api/v1/alerts/count").then((r) => r.waiting),
  change: (id: string, body: ChangeAlertStateBody) =>
    call<Alert>("PATCH", `/api/v1/alerts/${encodeURIComponent(id)}`, body),
  /** Use an alert's triage priority, or say its triage is not right. */
  judgeTriage: (id: string, verdict: "applied" | "wrong") =>
    call<Alert>("POST", `/api/v1/alerts/${encodeURIComponent(id)}/triage`, { verdict }),
  /** Open the session where the reader reviews an alert: it starts with the agent's recap. */
  review: (id: string) =>
    call<AgentSession>("POST", `/api/v1/alerts/${encodeURIComponent(id)}/review`),
};
export const isRootSession = (s: AgentSessionSummary) => !s.parent.startsWith("s_");
/**
 * A session nobody asked anything in: one opened to hold a system alert,
 * such as an agent's health. It is reached from Alerts, not listed with
 * people's sessions.
 */
export const holdsAnAlertOnly = (t: Pick<ThreadSummary, "messages" | "turns">) =>
  t.messages === 0 && t.turns === 0;
export const alertPriority = (a: Alert): "urgent" | "normal" | "low" => a.priority ?? "normal";
/**
 * The name of an alert's main button. The action is a word the alert's rule
 * or agent chose ("review", "reconnect"); a button is Title Case like every
 * other, and "Open" when the alert names none.
 */
export const alertAction = (a: Pick<Alert, "action">) =>
  (a.action ?? "")
    .trim()
    .split(/[\s_]+/)
    .filter(Boolean)
    .map((word) => `${word[0]?.toUpperCase() ?? ""}${word.slice(1)}`)
    .join(" ") || "Open";
export const openAlert = (a: Alert) => a.state === "open" || (!a.state && !a.acked_at);
export const attentionAlerts = (alerts: Alert[]) =>
  alerts.filter((a) => !!a.session && openAlert(a) && alertPriority(a) !== "low");
export const priorityRank = (priority?: string) =>
  priority === "urgent" ? 0 : priority === "low" ? 2 : 1;
export const orderAlerts = (alerts: Alert[]) =>
  [...alerts].sort(
    (a, b) => priorityRank(a.priority) - priorityRank(b.priority) || b.at.localeCompare(a.at),
  );
export const sessionSource = (s: AgentSessionSummary) => {
  const origin = s.conversation.origin;
  return origin === "github"
    ? "GitHub"
    : origin === "slack"
      ? "Slack"
      : ["cron", "manual"].includes(origin)
        ? "Scheduled"
        : s.parent.startsWith("s_")
          ? "Agent"
          : s.parent.startsWith("console:")
            ? "Console"
            : "System";
};
export function sessionThread(s: AgentSessionSummary): ThreadSummary {
  return s.conversation;
}

/**
 * The console page an alert's action names, such as `/knowledge/hr-policies`
 * from knowledge maintenance, or nothing when its action is a word (retry,
 * answer) or names no page.
 */
export function alertPage(a: Alert): Route | undefined {
  const action = a.action ?? "";
  if (!action.startsWith("/") || action.startsWith("//")) return undefined;
  const url = new URL(action, "http://localhost");
  const route = parse(url.pathname, url.search);
  return route.page === "not-found" ? undefined : route;
}

/**
 * A health alert from before kept a session of its own and named only its
 * run. The run's own address opens the answer it is about.
 */
const heldApart = (a: Alert) => a.kind === "eval" && !a.message && !!a.run_id;

/** Where opening an alert goes: the answer it is about, its session, or the page its action names. */
export function alertDestination(a: Alert): Route | undefined {
  if (heldApart(a)) return { page: "message", id: a.run_id! };
  if (a.session) return { page: "conversation", id: a.session, message: a.message };
  return alertPage(a);
}

/** Where an alert's View goes from its card: the message it is about, in its session. */
export function alertOrigin(a: Alert): Route {
  if (heldApart(a)) return { page: "message", id: a.run_id! };
  const anchor = a.message || a.run_id;
  return { page: "conversation", id: a.session!, ...(anchor ? { message: anchor } : {}) };
}

/** Whether a person may ask an agent about an alert: one raised for review, on a session. */
export const reviewable = (a: Alert) => !!a.session && a.action === "review";

/**
 * Whether an alert is a suggestion: Low, with no session, raised by workspace
 * maintenance for the people it names alone (RFC 0019).
 */
export const isSuggestion = (a: Pick<Alert, "kind">) => a.kind === "suggestion";

/** How long Snooze a Week puts a suggestion off. */
export const suggestionSnooze = 7 * 24 * 60 * 60 * 1000;

/**
 * What Undo sends for an alert it puts back. A suggestion opens again, which
 * forgets its dismissal, even one dismissed while snoozed: put back as
 * snoozed, its dismissal would stay. Any other alert returns as it was.
 */
export function undoChange(a: Alert): ChangeAlertStateBody {
  if (isSuggestion(a)) return { state: "open" };
  return {
    state: a.state ?? "open",
    ...(a.snoozed_until ? { snoozed_until: a.snoozed_until } : {}),
  };
}

/**
 * A suggestion's kind, from its key `suggestion/<kind>/<target>`, such as
 * `agent.flagged`. Empty for any other alert.
 */
export function suggestionKind(a: Pick<Alert, "kind" | "rule">): string {
  if (!isSuggestion(a)) return "";
  const [prefix, kind = ""] = (a.rule ?? "").split("/");
  return prefix === "suggestion" ? kind : "";
}

/** What a suggestion's button says, by its kind, such as Review Feedback for `agent.flagged`. */
export function suggestionButton(a: Pick<Alert, "kind" | "rule">): string {
  const words = defaultCopy.suggestions;
  const kind = suggestionKind(a);
  return Object.hasOwn(words.buttons, kind) ? (words.buttons[kind] as string) : words.open;
}

/** What an alert's action button says: the page it opens, or the action's own name. */
export function alertActionLabel(a: Alert): string {
  if (a.action === "approve") return defaultCopy.attention.reviewApproval;
  // A suggestion's button names the job its page does.
  if (isSuggestion(a)) return suggestionButton(a);
  const page = alertPage(a);
  const words = defaultCopy.corpora;
  if (!page) return alertAction(a);
  if (page.page === "corpus" && page.tab === "graph") return words.openGraph;
  if (page.page === "corpus" && page.tab === "types") return words.openTypes;
  if (page.page === "corpus" || page.page === "knowledge" || page.page === "context")
    return words.openCorpus;
  return "Open";
}
