/**
 * The one seam between the platform's inbox and humagen's mailbox, for every
 * surface.
 *
 * The model is humagen's (`InboxMessage`, its parts, its actions). The routes
 * and the wire shape are the platform's. `fromServer` turns one into the
 * other, `toRequest` turns a click back into a call, and `mailTransport` makes
 * the calls through whatever a surface authenticates with: the console's
 * session cookie, or a machine's bearer token. When either side changes, this
 * file is what changes.
 */

import {
  ActionId,
  type ArtifactKind,
  type HomeNotification,
  type HomeUpdate,
  type InboxMessage,
  isAnnouncement,
  type MessagePart,
  messageState,
  orderUpdates,
  partMatches,
  partTarget,
  type Resolution,
  type TemplateId,
  type Tone,
  type UiAction,
} from "@humagen/core";
import { defaultCopy } from "@humagen/components/copy";
import {
  interruptOf,
  settledFromOutcome,
  type WireBudget,
  type WireJudgement,
  type WireQuestion,
} from "./question.ts";

/** Something a message is about, which the console can open. */
export type Source = {
  kind: "run" | "thread" | "rule" | "agent" | "project" | "artifact";
  id: string;
  label: string;
};

/** A mailbox message, plus what only the platform knows about it. */
export type PlatformMessage = InboxMessage & {
  /** What the message is, for the server's kind filter: alert, failure, memory, budget, artifact, announcement. */
  kind: string;
  /** Everything it is about, as things the console can open by kind and id. */
  about: Source[];
  /** For each part that is a limit that was reached: which limit, on what, by part id. */
  budgets: Record<string, BudgetData>;
  /**
   * Who sent it as the platform keeps them: a person's subject, a mention's
   * poster by handle (a thread's artefact names nobody by subject), or the
   * agent's, rule's or system part's name. `from.name` is what they are
   * called, which is what is shown; this tells the reader's own apart.
   */
  sender: string;
};

/** The server's kinds, in the order the inbox offers them as filters. */
export const kinds: { id: string; label: string }[] = [
  { id: "approval", label: "Approvals" },
  { id: "clarification", label: "Questions" },
  { id: "alert", label: "Alerts" },
  { id: "source", label: "Sources" },
  { id: "failure", label: "Failed runs" },
 {id:"operation",label:"Agent work"},
  { id: "memory", label: "Memory" },
  { id: "budget", label: "Limits" },
  { id: "artifact", label: "Artifacts" },
  { id: "result", label: "Results" },
  { id: "mention", label: "Mentions" },
  { id: "announcement", label: "Announcements" },
];

/**
 * The template each server kind is laid out with. The kind says what a
 * message is about better than its first part does: a limit leads with an
 * alert part, but it is a limit.
 */
const templateOf: Record<string, TemplateId> = {
  alert: "alert",
  failure: "failure",
 operation:"note",
  memory: "memory",
  budget: "limit",
  approval: "approval",
  clarification: "question",
  result: "result",
  artifact: "artifact",
  mention: "mention",
  announcement: "announcement",
};

const artifactKinds: ArtifactKind[] = [
  "document",
  "spreadsheet",
  "presentation",
  "image",
  "pdf",
  "html",
  "code",
  "data",
  "archive",
];

export type LimitKind = "runs" | "concurrent" | "spend" | "lease" | "tokens";
export type Limits = {
  max_runs?: number;
  max_concurrent?: number;
  spend_limit?: number;
  max_tokens?: number;
};
export type BudgetData = {
  scope: { kind: string; name?: string };
  which: LimitKind;
  period: "day" | "month";
  /** The limits in force when the message was raised. Spend is micro-USD. */
  current: Limits;
  /** Where the scope stood against the limit then, when the platform says. */
  used?: number;
  /** True when a run was turned away, false when this is only a warning. */
  refused: boolean;
};

/** Which of a refusal's limits is the one that was reached, and its value. */
export function reached(data: BudgetData): { field: keyof Limits; value: number } {
  const field =
    data.which === "spend"
      ? "spend_limit"
      : data.which === "concurrent"
        ? "max_concurrent"
        : data.which === "tokens"
          ? "max_tokens"
          : "max_runs";
  return { field, value: data.current[field] ?? 0 };
}

/** A scope in words: "Project Launch", "Agent oncall", "The workspace". */
export function scopeName(scope: { kind: string; name?: string }): string {
  if (scope.kind === "tenant" || !scope.name)
    return scope.kind === "tenant" ? "The workspace" : scope.kind;
  return `${scope.kind[0]?.toUpperCase()}${scope.kind.slice(1)} ${scope.name}`;
}

export const limitWord: Record<LimitKind, string> = {
  runs: "runs",
  concurrent: "runs at once",
  spend: "spend",
  lease: "time per run",
  tokens: "tokens",
};

type Wire = Record<string, unknown>;
const str = (v: unknown) => (typeof v === "string" ? v : "");
const obj = (v: unknown): Wire => (v && typeof v === "object" ? (v as Wire) : {});
const list = (v: unknown): unknown[] => (Array.isArray(v) ? v : []);

/** The approval agent's judgement on a question part, read field by field. */
const wireJudgement = (j: Wire): WireJudgement => ({
  decision: str(j.decision),
  reason: str(j.reason),
  references: list(j.references).map(str),
  fields: list(j.fields).map((f) => {
    const o = obj(f);
    return { name: str(o.name), label: str(o.label), value: str(o.value) };
  }),
  ...(str(j.run) ? { run: str(j.run) } : {}),
});

const sourceKinds = ["run", "thread", "rule", "agent", "project"] as const;
const sourceWord: Record<(typeof sourceKinds)[number], string> = {
  run: "Run",
  thread: "Conversation",
  rule: "Rule",
  agent: "Agent",
  project: "Project",
};
const tone: Record<string, Tone> = { critical: "bad", warning: "warn", info: "info" };

/**
 * The platform's name for an action as the mailbox's. What this reader may do to a part is a list of these.
 * A mention's `done` is the API's: the mailbox sets a message aside with Dismiss.
 */
const actionIds: Record<string, ActionId> = {
  acknowledge: ActionId.acknowledge,
  retry: ActionId.retry,
  keep: ActionId.keepMemories,
  discard: ActionId.discardMemories,
  raise_limit: ActionId.raiseBudget,
  reply: ActionId.reply,
  approve: ActionId.approve,
  deny: ActionId.deny,
  choose: ActionId.clarify,
};

/** A reached limit as it arrives: flat scope fields, and the limits in force. */
function budgetOf(raw: unknown): BudgetData {
  const b = obj(obj(raw).budget);
  return {
    scope: { kind: str(b.scope_kind), name: str(b.scope_name) || undefined },
    which: (str(b.limit) || "runs") as LimitKind,
    period: str(b.period) === "day" ? "day" : "month",
    current: obj(b.current) as Limits,
    ...(typeof b.used === "number" ? { used: b.used } : {}),
    // Older messages do not say. They were only ever raised on a refusal.
    refused: b.refused !== false,
  };
}

/** The unit a limit is counted in. Spend is shown as dollars, so its micro-USD are divided down. */
export const unitOf = (which: LimitKind) =>
  which === "spend"
    ? "usd"
    : which === "concurrent"
      ? "runs at once"
      : which === "tokens"
        ? "tokens"
        : "runs";
const inUnit = (which: LimitKind, value: number) => (which === "spend" ? value / 1_000_000 : value);
const fromUnit = (which: LimitKind, value: number) =>
  which === "spend" ? Math.round(value * 1_000_000) : Math.floor(value);

/**
 * Who decided a part, as a person reads it: what the platform calls them
 * (`by_name`), never the subject it keeps them by, which can hold an address.
 * The system keeps its word, which the mailbox reads as nobody.
 */
function decidedBy(out: Record<string, unknown>): string {
  const by = str(out.by);
  return by === "system" ? by : str(out.by_name) || by;
}

/** A part of a message raised at `at` and last changed at `updated`. */
function partFrom(raw: unknown, at: string, updated: string): MessagePart | null {
  const p = obj(raw);
  const id = str(p.id);
  const out = obj(p.outcome);
  // What this reader may do. An empty list is read only, which is also what a settled part returns.
  const allowed = list(p.actions)
    .map((a) => actionIds[str(a)])
    .filter((a): a is ActionId => a !== undefined);
  const resolution: { resolution?: Resolution } = out.action
    ? {
        resolution: {
          outcome: str(out.action),
          by: decidedBy(out),
          at: str(out.at),
          ...(str(out.note) ? { detail: str(out.note) } : {}),
        },
      }
    : {};
  switch (p.type) {
    case "source": {
      const source = obj(p.source);
      return {
        id,
        type: "failure",
        failure: {
          kind: "internal",
          message: defaultCopy.sourceLifecycle.attention(
            str(source.name),
            defaultCopy.sourceLifecycle.cause[
              str(source.cause) as keyof typeof defaultCopy.sourceLifecycle.cause
            ] ?? defaultCopy.sourceLifecycle.failed,
          ),
          retryable: true,
        },
        allowed,
        ...resolution,
      };
    }
    case "operation": {
      const operation=obj(p.operation);const kind=str(operation.kind);const target=str(operation.id);const reason=str(operation.reason);
      if ((kind!=="assignment"&&kind!=="handoff")||!target) return null;
      return {id,type:"custom",name:"operation",data:{kind,id:target,reason},fallback:reason,resolvable:true,allowed,...resolution};
    }
    case "text":
      return { id, type: "text", text: str(p.text) };
    case "alert": {
      const a = obj(p.alert);
      return {
        id,
        type: "alert",
        alert: {
          id: str(a.id) || id,
          service: str(a.rule),
          status: out.action ? "resolved" : str(a.severity) === "critical" ? "down" : "degraded",
          title: str(a.title),
          ...(str(a.body) ? { body: str(a.body) } : {}),
          startedAt: at,
          updatedAt: str(out.at) || updated,
        },
        allowed,
        ...resolution,
      };
    }
    case "failure": {
      const f = obj(p.failure);
      return {
        id,
        type: "failure",
        failure: {
          kind: "internal",
          message: str(f.error) || "The run failed without saying why.",
          reference: str(f.run) || undefined,
          retryable: f.retryable === true,
        },
        allowed,
        ...resolution,
      };
    }
    case "memory": {
      const m = obj(p.memory);
      return {
        id,
        type: "memory",
        proposals: list(m.notes).map((n) => ({ id: str(obj(n).id), text: str(obj(n).text) })),
        allowed,
        ...resolution,
      };
    }
    case "budget": {
      const data = budgetOf(p);
      const limit = reached(data).value;
      return {
        id,
        type: "budget",
        // When the platform does not say how much is used, a refusal means the limit was reached.
        meter: {
          used: inUnit(data.which, data.used ?? limit),
          limit: inUnit(data.which, limit),
          unit: unitOf(data.which),
          ...(data.which === "concurrent" ? {} : { period: data.period }),
        },
        allowed,
        ...resolution,
      };
    }
    case "draft": {
      const d = obj(p.draft);
      // "discard" names the memory part's action too; on a draft it drops the draft.
      const draftActions: Record<string, ActionId> = {
        publish: ActionId.publishDraft,
        discard: ActionId.discardDraft,
      };
      const drafts = list(p.actions)
        .map((a) => draftActions[str(a)])
        .filter((a): a is ActionId => a !== undefined);
      return {
        id,
        type: "draft",
        draft: {
          subject: str(d.subject),
          ...(str(d.text) ? { text: str(d.text) } : {}),
          agent: str(d.agent),
          project: str(d.project) || "the workspace",
        },
        allowed: drafts,
        ...resolution,
      };
    }
    case "artifact": {
      const a = obj(p.artifact);
      const kind = str(a.kind) as ArtifactKind;
      const fileId = str(a.id);
      return {
        id,
        type: "artifact",
        artifact: {
          type: "artifact",
          id: fileId,
          title: str(a.title) || "Untitled",
          kind: artifactKinds.includes(kind) ? kind : "data",
          phase: "ready",
          ...(str(a.mime) ? { mimeType: str(a.mime) } : {}),
          ...(typeof a.size === "number" ? { sizeBytes: a.size } : {}),
          ...(typeof a.version === "number" ? { version: a.version } : {}),
          ...(str(a.description) ? { description: str(a.description) } : {}),
          ...(fileId
            ? { downloadUrl: `/api/v1/artifacts/${encodeURIComponent(fileId)}/content` }
            : {}),
        },
        allowed,
      };
    }
    case "approval":
    case "choice":
    case "reply": {
      // A question a run is parked on: the same card the run shows, built by
      // the same function, settled with what was recorded.
      const q = obj(p.question);
      const question: WireQuestion = {
        id: str(q.id),
        kind: str(q.kind) || str(p.type),
        agent: str(q.agent),
        prompt: str(q.prompt),
        options: list(q.options).map(str),
        ...(q.tool
          ? {
              tool: {
                name: str(obj(q.tool).name),
                arguments: obj(q.tool).arguments,
                ...(obj(q.tool).acts_for_person === true ? { acts_for_person: true } : {}),
              },
            }
          : {}),
        ...(str(q.expires_at) ? { expires_at: str(q.expires_at) } : {}),
        ...(q.budget ? { budget: q.budget as WireBudget } : {}),
        ...(q.judgement ? { judgement: wireJudgement(obj(q.judgement)) } : {}),
      };
      const settled = settledFromOutcome(out);
      if (p.type === "reply") {
        return {
          id,
          type: "reply",
          prompt: question.prompt,
          allowed,
          ...(settled
            ? {
                resolution: {
                  outcome: settled.action === "reply" ? "replied" : settled.action,
                  by: settled.by && settled.by !== "system" ? settled.by : "",
                  at: settled.at,
                  ...(settled.note ? { detail: settled.note } : {}),
                },
              }
            : {}),
        };
      }
      const card = interruptOf(question, settled);
      if (!card) return null;
      return card.type === "approval"
        ? { id, type: "approval", approval: card, allowed }
        : { id, type: "choice", clarification: card, allowed };
    }
    case "mention": {
      // A message in a shared thread that tags the reader is one to reply
      // to: the reply posts in the thread as them, and starts no run.
      const mn = obj(p.mention);
      return {
        id,
        type: "reply",
        prompt: str(mn.excerpt),
        allowed,
        ...(out.action
          ? {
              resolution: {
                outcome: str(out.action) === "reply" ? "replied" : str(out.action),
                by: decidedBy(out),
                at: str(out.at),
                ...(str(out.note) ? { detail: str(out.note) } : {}),
              },
            }
          : {}),
      };
    }
    default:
      // A part this console does not know is left out rather than guessed at.
      return null;
  }
}

/**
 * What a message is about, as a list of things to open: a run and the
 * thread it is in are one conversation, so the run is left out beside its
 * thread, which opens the whole of it.
 */
export function shownAbout(about: Source[]): Source[] {
  return about.some((s) => s.kind === "thread") ? about.filter((s) => s.kind !== "run") : about;
}

/** The platform's message as a mailbox message. */
export function fromServer(raw: unknown): PlatformMessage {
  const m = obj(raw);
  const from = obj(m.from);
  const source = obj(m.source);
  // A message keeps the time it was raised. Resolving or setting it aside
  // later says when on its own record, never in place of this.
  const at = str(m.at) || str(m.updated_at);
  const updated = str(m.updated_at) || at;
  // A run and the thread it is in are one conversation, named by what the
  // thread is called and never by an id. Both stay in about: surfaces find
  // the run there, and the console draws the conversation once (shownAbout).
  const conversation = str(source.thread_title) || sourceWord.thread;
  const labelOf = (k: (typeof sourceKinds)[number]) =>
    k === "run" || k === "thread" ? conversation : `${sourceWord[k]} ${str(source[k])}`;
  const sources: Source[] = sourceKinds
    .filter((k) => str(source[k]))
    .map((k) => ({ kind: k, id: str(source[k]), label: labelOf(k) }));
  // A published file is something to open too, by the version the message is about.
  for (const p of list(m.parts)) {
    const a = obj(obj(p).artifact);
    if (obj(p).type === "artifact" && str(a.id)) {
      sources.unshift({ kind: "artifact", id: str(a.id), label: str(a.title) || "Artifact" });
    }
  }
  const first = sources.find((s) => s.kind === "run" || s.kind === "rule" || s.kind === "project");
  const state = str(m.state);
  return {
    id: str(m.id),
    subject: str(m.subject),
    // A person is shown by what the platform calls them, never by subject.
    from: {
      kind: (str(from.kind) || "system") as InboxMessage["from"]["kind"],
      name: str(from.display) || str(from.name),
    },
    sender: str(from.name),
    at,
    unread: m.unread === true,
    severity: tone[str(m.severity)] ?? "neutral",
    ...(first
      ? {
          source: {
            kind: first.kind as "run" | "rule" | "project",
            id: first.id,
            label: first.label,
          },
        }
      : {}),
    parts: list(m.parts)
      .map((p) => partFrom(p, at, updated))
      .filter((p): p is MessagePart => p !== null),
    ...(state === "dismissed" ? { dismissedAt: updated } : {}),
    ...(state === "snoozed" ? { snoozedUntil: str(m.snoozed_until) || updated } : {}),
    // Set aside by this reader alone, so theirs to bring back.
    ...(m.hidden === true ? { hidden: true } : {}),
    // Deleted by this reader alone: no view of theirs lists it, and an undo brings it back.
    ...(m.deleted === true ? { deleted: true } : {}),
    // A message about a limit leads with an alert part, so it is laid out by what it is about.
    ...(templateOf[str(m.kind)] ? { template: templateOf[str(m.kind)] } : {}),
    kind: str(m.kind),
    about: sources,
    budgets: Object.fromEntries(
      list(m.parts)
        .filter((p) => obj(p).type === "budget")
        .map((p) => [str(obj(p).id), budgetOf(p)]),
    ),
  };
}

/** What a click asks of the platform. */
export type Request =
  | { call: "read" }
  | { call: "dismiss" }
  | { call: "unhide" }
  | { call: "snooze"; until: string }
  | { call: "resolve"; partId: string; action: string; values?: Record<string, unknown> };

const HOUR = 3_600_000;

/**
 * A mailbox action as a platform call, or null when the platform has nothing
 * for it.
 */
export function toRequest(message: PlatformMessage, action: UiAction): Request | null {
  const { id, payload } = action;
  if (payload.turnId !== message.id) return null;
  if (id === ActionId.read) return { call: "read" };
  if (id === ActionId.dismiss) return { call: "dismiss" };
  if (id === ActionId.unhide) return message.hidden ? { call: "unhide" } : null;
  // The shared failure card names its part by the failure's kind, which partMatches knows.
  const part =
    message.parts.find((p) => partTarget(p) === payload.target) ??
    message.parts.find((p) => partMatches(p, payload.target));
  // Snoozing puts the whole message away until a time. It is never a part's own action.
  if (id === ActionId.snooze)
    return {
      call: "snooze",
      until: payload.option || new Date(Date.now() + 24 * HOUR).toISOString(),
    };
  if (!part) return null;
  const resolve = (name: string, values?: Record<string, unknown>): Request => ({
    call: "resolve",
    partId: part.id,
    action: name,
    values,
  });
  if (part.type === "budget" && id === ActionId.raiseBudget) {
    const data = message.budgets[part.id];
    if (!data || !payload.option) return null;
    // The new limit arrives in the meter's unit, and goes to the platform in its own.
    return resolve("raise_limit", {
      limits: { [reached(data).field]: fromUnit(data.which, Number(payload.option)) },
    });
  }
  switch (id) {
    case ActionId.acknowledge:
      return resolve("acknowledge");
    case ActionId.retry:
      return resolve("retry");
    case ActionId.keepMemories:
      return resolve("keep", { ids: payload.selection ?? [] });
    case ActionId.discardMemories:
      return resolve("discard");
    case ActionId.publishDraft:
      return part.type === "draft" ? resolve("publish") : null;
    case ActionId.discardDraft:
      return part.type === "draft" ? resolve("discard") : null;
    case ActionId.reply:
      return payload.text?.trim() ? resolve("reply", { text: payload.text.trim() }) : null;
    case ActionId.approve:
      return part.type === "approval" ? resolve("approve") : null;
    case ActionId.deny:
      return part.type === "approval" ? resolve("deny") : null;
    case ActionId.clarify:
      return part.type === "choice" && payload.option
        ? resolve("choose", { choice: payload.option })
        : null;
    default:
      return null;
  }
}

export interface Page {
  messages: PlatformMessage[];
  /** The cursor for the next page, null at the end. */
  next: string | null;
  /** Open and unread messages across the whole inbox, not only this page. */
  open: number;
  unread: number;
  /** The reader's whole inbox: announcements unread, the Inbox view, and the Hidden view. */
  updates?: number;
  inbox?: number;
  hidden?: number;
}

/** One of a reader's own views of their inbox, drawn from their own marks. */
export type MailView = "inbox" | "unread" | "hidden" | "done";

/** A mark a reader sets on their own copy of messages. Nobody else's changes. */
export type MailMark = "read" | "unread" | "hide" | "unhide" | "delete" | "restore";

/** A reader's counts, as the platform keeps them. */
export interface MailCounts {
  open: number;
  unread: number;
  updates: number;
  inbox: number;
  hidden: number;
}

/** What a mark did: the messages as the reader now sees them, those left as they were, and the counts. */
export interface Marked {
  messages: PlatformMessage[];
  skipped: { id: string; reason: string }[];
  counts: MailCounts;
}

const countsOf = (raw: unknown): MailCounts => {
  const c = obj(raw);
  const n = (v: unknown) => (typeof v === "number" ? v : 0);
  return {
    open: n(c.open),
    unread: n(c.unread),
    updates: n(c.updates),
    inbox: n(c.inbox),
    hidden: n(c.hidden),
  };
};

export interface Query {
  limit: number;
  before?: string;
  state?: "open" | "resolved" | "all";
  /** One of the reader's own views, in place of `state`. Only the person's own inbox takes it. */
  view?: MailView;
  kind?: string;
  /**
   * Only posted announcements, never an agent's draft (`news=true`). Only the
   * person's own inbox (`mailTransport`) takes it; a project's inbox does not.
   */
  news?: boolean;
  /**
   * Only what may need the person, which `open` counts (`needs=true`): never a
   * posted announcement, but an agent's draft waiting on its owners. Only the
   * person's own inbox (`mailTransport`) takes it; a project's inbox does not.
   */
  needs?: boolean;
}

/** Everything the inbox asks of the platform. Tests and the gallery pass their own. */
export interface Transport {
  list(q: Query): Promise<Page>;
  get(id: string): Promise<PlatformMessage>;
  send(message: PlatformMessage, request: Request): Promise<PlatformMessage>;
  /** Set one of the reader's own marks on up to 200 messages. Each changes only the reader's own copy. */
  mark?(ids: string[], mark: MailMark): Promise<Marked>;
  /** Mark read what is unread in one of the reader's views, narrowed by kind. */
  readAll?(view: MailView, kind?: string): Promise<{ marked: number; more: boolean; counts: MailCounts }>;
}

export class MailError extends Error {
  status: number;
  constructor(status: number, message: string) {
    super(message);
    this.status = status;
  }
}

/** One authenticated JSON call to the platform. A surface supplies it: a cookie in the console, a bearer token for a machine. */
export type Http = <T>(method: string, path: string, json?: unknown) => Promise<T>;

const at = (id: string) => `/api/v1/inbox/${encodeURIComponent(id)}`;

/** The inbox's routes, over a surface's own way of calling the platform. */
export function mailTransport(http: Http): Transport {
  return {
    list: async (q) => {
      const params = new URLSearchParams({ limit: String(q.limit), state: q.state ?? "open" });
      if (q.before) params.set("before", q.before);
      if (q.kind) params.set("kind", q.kind);
      if (q.news) params.set("news", "true");
      if (q.needs) params.set("needs", "true");
      if (q.view) {
        params.set("view", q.view);
        params.delete("state");
      }
      const page = await http<{
        messages: unknown[];
        next: string | null;
        open: number;
        unread: number;
        updates?: number;
        inbox?: number;
        hidden?: number;
      }>("GET", `/api/v1/inbox?${params}`);
      return {
        messages: (page.messages ?? []).map(fromServer),
        next: page.next ?? null,
        open: page.open ?? 0,
        unread: page.unread ?? 0,
        updates: page.updates ?? 0,
        inbox: page.inbox ?? 0,
        hidden: page.hidden ?? 0,
      };
    },
    mark: async (ids, mark) => {
      const out = await http<{ messages?: unknown[]; skipped?: unknown[]; counts?: unknown }>(
        "POST",
        "/api/v1/inbox/marks",
        { ids, mark },
      );
      return {
        messages: (out.messages ?? []).map(fromServer),
        skipped: (out.skipped ?? []).map((x) => ({ id: str(obj(x).id), reason: str(obj(x).reason) })),
        counts: countsOf(out.counts),
      };
    },
    readAll: async (view, kind) => {
      const out = await http<{ marked?: number; more?: boolean; counts?: unknown }>(
        "POST",
        "/api/v1/inbox/read-all",
        kind ? { view, kind } : { view },
      );
      return { marked: out.marked ?? 0, more: out.more === true, counts: countsOf(out.counts) };
    },
    get: async (id) => fromServer((await http<{ message: unknown }>("GET", at(id))).message),
    send: async (message, r) => {
      const to = at(message.id);
      if (r.call === "read") return fromServer(await http("POST", `${to}/read`, { read: true }));
      if (r.call === "dismiss") return fromServer(await http("POST", `${to}/dismiss`, {}));
      if (r.call === "unhide") return fromServer(await http("POST", `${to}/unhide`, {}));
      if (r.call === "snooze")
        return fromServer(await http("POST", `${to}/snooze`, { until: r.until }));
      // What a part needs to be resolved travels beside the action: ids to keep, new limits, a note.
      return fromServer(
        await http("POST", `${to}/parts/${encodeURIComponent(r.partId)}/resolve`, {
          action: r.action,
          ...r.values,
        }),
      );
    },
  };
}

/** A project's address in a route: `~` is the workspace. */
const projectAt = (project: string) =>
  `/api/v1/projects/${project === "" || project === "~" ? "~" : encodeURIComponent(project)}`;

/** The project a message is filed in, "" for the workspace: where it is announced, and withdrawn. */
export function projectOf(message: PlatformMessage): string {
  return message.about.find((s) => s.kind === "project")?.id ?? "";
}

/**
 * A project's inbox, over the inbox's own calls: it lists what is filed in the
 * project (and, with `children`, in the projects below it), and reads and
 * answers each message as the inbox does. Everyone who can see the project
 * reads it, so its totals are counted from what is loaded, not the reader's
 * whole inbox. Resolved is read as everything, less what is still open. A
 * message read by its id is one filed in this project: any other is not
 * found here, as a link to a message names the project it is filed in.
 */
export function projectTransport(http: Http, project: string, children = false): Transport {
  const inbox = mailTransport(http);
  const name = project === "~" ? "" : project;
  return {
    ...inbox,
    get: async (id) => {
      const m = await inbox.get(id);
      if (projectOf(m) !== name)
        throw new MailError(404, "That message is not in this project's inbox.");
      return m;
    },
    list: async (q) => {
      const params = new URLSearchParams({
        limit: String(q.limit),
        state: q.state === "open" || q.state === undefined ? "open" : "all",
      });
      if (children) params.set("children", "true");
      if (q.before) params.set("before", q.before);
      if (q.kind) params.set("kind", q.kind);
      const page = await http<{ messages: unknown[]; next: string | null }>(
        "GET",
        `${projectAt(project)}/inbox?${params}`,
      );
      let messages = (page.messages ?? []).map(fromServer);
      if (q.state === "resolved") messages = messages.filter((m) => messageState(m) !== "open");
      const open = messages.filter((m) => messageState(m) === "open");
      return {
        messages,
        next: page.next ?? null,
        open: open.length,
        unread: open.filter((m) => m.unread).length,
      };
    },
  };
}

/**
 * An announcement as posted: news for What's new, which the server counts only
 * in `updates`. An agent's draft, which an owner reads under the same kind, was
 * never posted: it waits on its owners, so it needs them, and counts in `open`.
 */
function isNews(m: PlatformMessage): boolean {
  return m.kind === "announcement" && isAnnouncement(m);
}

/**
 * What's new on Home, from a page of the reader's own announcements: the open
 * ones, unread first and then newest, at most five. An agent's draft is not
 * news (isNews). `titles` names a project as people see it ("" is the
 * workspace), and `url` is where one opens.
 */
export function updatesOf(
  messages: PlatformMessage[],
  titles: (project: string) => string,
  url?: (project: string, id: string) => string | undefined,
): HomeUpdate[] {
  return orderUpdates(
    messages
      .filter((m) => isNews(m) && messageState(m) === "open")
      .map((m) => {
        const project = projectOf(m);
        const kind = m.from.kind === "person" || m.from.kind === "agent" ? m.from.kind : "system";
        const at = url?.(project, m.id);
        return {
          id: m.id,
          project,
          projectTitle: titles(project),
          subject: m.subject,
          from: { kind, name: m.from.name },
          at: m.at,
          unread: Boolean(m.unread),
          ...(at ? { url: at } : {}),
        };
      }),
  );
}

/**
 * What needs the reader on Home, from a page of their own inbox: every open
 * message but posted announcements, which are What's new, so an agent's draft
 * waiting on its owners is here. These are what the server's `open` counts.
 * Most subjects start with who raised them ("lead failed", "Ana mentioned you
 * in #renewals"), so the summary is what follows that name, and the whole
 * subject when it does not start with it. `url` is where one opens.
 */
export function notificationsOf(
  messages: PlatformMessage[],
  url?: (id: string) => string | undefined,
): HomeNotification[] {
  return (
    messages
      // A published announcement is news, not something to do. A draft is
      // kind announcement too, but waits on its owners, so it stays here.
      .filter((m) => !isNews(m) && messageState(m) === "open")
      .map((m) => {
        const name = m.from.name;
        const summary =
          name && m.subject.startsWith(`${name} `) ? m.subject.slice(name.length + 1) : m.subject;
        const at = url?.(m.id);
        // Only what is above normal is said: it changes what a person does first.
        const severity =
          m.severity === "bad"
            ? ("critical" as const)
            : m.severity === "warn"
              ? ("warning" as const)
              : undefined;
        return {
          kind: "inbox" as const,
          id: m.id,
          from: name,
          summary,
          at: m.at,
          ...(severity ? { severity } : {}),
          ...(at ? { url: at } : {}),
        };
      })
  );
}
