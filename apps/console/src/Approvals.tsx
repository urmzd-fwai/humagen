import { defaultCopy } from "@humagen/components";
import { useCallback, useEffect, useRef, useState } from "react";
import { ApiError, api, call, type Judgement, type QueuedApproval } from "./api.ts";
import { agentShown } from "./branding.ts";
import { FilterSelect, follow, Pill, type Tone } from "./cards.tsx";
import { rowFill } from "./DataTable.tsx";
import { type ApprovalsState, href } from "./route.ts";
import {
  AgentMark,
  ago,
  button,
  Empty,
  field,
  LoadMore,
  Page,
  Problem,
  primary,
  Segmented,
  SkeletonRows,
  textLink,
} from "./ui.tsx";

/** How many held calls one read asks for. */
const PAGE = 50;

type Held = QueuedApproval;

/** One page of held calls: every agent's, or one agent's, waiting or answered. */
export function readApprovals(
  state: ApprovalsState,
  agent?: string,
  before?: string,
): Promise<{ messages: Held[]; next: string | null }> {
  const q = new URLSearchParams({
    kind: "approval",
    state: state === "answered" ? "resolved" : "open",
    limit: String(PAGE),
  });
  if (agent) q.set("agent", agent);
  if (before) q.set("before", before);
  return call("GET", `/api/v1/inbox?${q}`);
}

/** How a held call was settled, as its pill says it. */
const settled: Record<string, [string, Tone]> = {
  approve: ["Approved", "ok"],
  deny: ["Denied", "bad"],
  expired: ["Expired", "neutral"],
  stopped: ["Stopped", "neutral"],
  closed: ["Closed", "neutral"],
};

function statusOf(m: Held): [string, Tone] {
  const part = m.parts.find((p) => p.question);
  if (m.state === "open" && part?.outcome === undefined) return ["Waiting", "warn"];
  return settled[part?.outcome?.action ?? ""] ?? ["Answered", "neutral"];
}

/**
 * What the approval agent said about a call: its decision and reason, each
 * field the workspace's schema adds as a label and value, and what it rests on.
 */
function JudgementNote({ judgement: j }: { judgement: Judgement }) {
  const words = defaultCopy.judgement;
  const label = "font-medium text-aui-fg";
  return (
    <div className="flex flex-col gap-1 text-aui-xs text-aui-muted">
      <p>
        <span className={label}>{words.by}:</span> {words.decision[j.decision]}: "{j.reason}"
      </p>
      {j.fields?.length ? (
        <p className="flex flex-wrap gap-x-3 gap-y-1">
          {j.fields.map((f) => (
            <span key={f.name} className="min-w-0 break-words">
              <span className={label}>{f.label}:</span> {f.value}
            </span>
          ))}
        </p>
      ) : null}
      {j.references?.length ? <p className="break-words">{words.basedOn(j.references)}</p> : null}
    </div>
  );
}

/**
 * Every held call waiting for a person, across agents: calls an agent wants
 * to make, and calls that would reach one. Answering here, in the
 * conversation or in the inbox settles it everywhere. Only what the reader
 * may see is listed, and Approve and Deny show only where they may answer.
 * viewer is the signed-in person's subject: a run whose answers may reach
 * someone's own credentials takes a note only from them (`steered_for`).
 */
export function Approvals({
  agents,
  agent,
  state,
  viewer,
  signal,
  onFilter,
  onOpenTask,
}: {
  /** Every agent's name, for the filter. */
  agents: string[];
  /** Only the calls this agent raised, or that would reach it. */
  agent?: string;
  state: ApprovalsState;
  viewer?: string;
  /** Changes when the inbox does, so the list is read again. */
  signal?: unknown;
  onFilter: (next: { agent?: string; state: ApprovalsState }) => void;
  onOpenTask?: (thread: string) => void;
}) {
  // The filters a list was read for: a list read for others is not shown.
  const asked = `${state}\0${agent ?? ""}`;
  const [list, setList] = useState<{ asked: string; rows: Held[]; next: string | null } | null>(
    null,
  );
  const items = list?.asked === asked ? list.rows : null;
  const next = list?.asked === asked ? list.next : null;
  const [more, setMore] = useState(false);
  const [problem, setProblem] = useState<string | null>(null);
  const [busy, setBusy] = useState<string | null>(null);
  const [notes, setNotes] = useState<Record<string, string>>({});
  // A read answered after the filters changed is dropped.
  const current = useRef(asked);
  current.current = asked;

  const load = useCallback(() => {
    const was = asked;
    readApprovals(state, agent)
      .then((r) => {
        if (current.current !== was) return;
        setList({ asked: was, rows: r.messages, next: r.next });
        setProblem(null);
      })
      .catch((e) => {
        if (current.current !== was) return;
        setList((old) => (old?.asked === was ? old : { asked: was, rows: [], next: null }));
        setProblem(e instanceof ApiError ? e.message : "The approvals could not be read.");
      });
  }, [asked, state, agent]);
  // biome-ignore lint/correctness/useExhaustiveDependencies: signal is the reason to read again
  useEffect(load, [load, signal]);

  const loadMore = () => {
    if (!next) return;
    const was = asked;
    setMore(true);
    readApprovals(state, agent, next)
      .then((r) =>
        setList((old) =>
          old?.asked === was
            ? { asked: was, rows: [...old.rows, ...r.messages], next: r.next }
            : old,
        ),
      )
      .catch((e) =>
        setProblem(e instanceof ApiError ? e.message : "More approvals could not be read."),
      )
      .finally(() => setMore(false));
  };

  // Anyone may add a note, unless the run takes words only from its person.
  const mayNote = (q: { steered_for?: string }) => !q.steered_for || q.steered_for === viewer;

  const decide = (m: Held, action: "approve" | "deny") => {
    const q = m.parts.find((p) => p.question)?.question;
    if (!q) return;
    setBusy(m.id);
    setProblem(null);
    const note = mayNote(q) ? notes[m.id]?.trim() || undefined : undefined;
    api
      .answer({ run: q.run, question: q.id, body: { action, note } })
      .then(load)
      .catch((e) => setProblem(e instanceof ApiError ? e.message : "The answer was not taken."))
      .finally(() => setBusy(null));
  };

  const waiting = state === "waiting";
  // The agent asked for stays a choice even before the list of agents is read.
  const names = agent && !agents.includes(agent) ? [agent, ...agents] : agents;

  return (
    <Page title={defaultCopy.navigation.approvals}>
      <div className="flex flex-col gap-3 sm:flex-row sm:flex-wrap sm:items-center">
        <Segmented<ApprovalsState>
          label="Approval status"
          value={state}
          options={[
            { id: "waiting", label: "Waiting" },
            { id: "answered", label: "Answered" },
          ]}
          onChange={(s) => onFilter({ agent, state: s })}
        />
        <div className="flex gap-2 sm:ml-auto">
          <FilterSelect
            label="Agent"
            value={agent ?? ""}
            onChange={(a) => onFilter({ agent: a || undefined, state })}
            options={[
              { value: "", label: "All agents" },
              ...names.map((n) => ({ value: n, label: agentShown(n) })),
            ]}
          />
        </div>
      </div>
      <Problem message={problem} />
      {items === null ? (
        <SkeletonRows count={3} height="4.5rem" />
      ) : items.length === 0 ? (
        problem ? (
          <div>
            <button type="button" className={button} onClick={load}>
              Try Again
            </button>
          </div>
        ) : (
          <Empty
            title={waiting ? "Nothing is waiting for you" : "Nothing answered yet"}
            action={
              agent ? (
                <button type="button" className={button} onClick={() => onFilter({ state })}>
                  Show All Agents
                </button>
              ) : undefined
            }
          >
            {waiting
              ? "When an agent needs approval, you can review the request here."
              : "Completed requests show the decision and who made it."}
          </Empty>
        )
      ) : (
        <ul aria-label="Approvals" className="flex min-w-0 flex-col gap-1.5">
          {items.map((m) => {
            const part = m.parts.find((p) => p.question);
            const q = part?.question;
            const caller = m.source.agent;
            const callee = m.source.target;
            const thread = m.source.thread;
            const [status, tone] = statusOf(m);
            const open = waiting && q && status === "Waiting";
            // An older server sends no actions; it then decides on the answer.
            const may = (a: string) => !part?.actions || part.actions.includes(a);
            const answerable = open && (may("approve") || may("deny"));
            // A run held at a spend or token limit is answered as an approval is,
            // through the same answer, by someone who may also change limits.
            const held = (q as { kind?: string } | undefined)?.kind === "budget";
            const outcome = part?.outcome;
            return (
              <li
                key={m.id}
                className={`${rowFill} flex min-w-0 flex-col gap-2 rounded-aui-lg px-4 py-3`}
              >
                <div className="flex min-w-0 items-start justify-between gap-3">
                  <p className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1 text-aui-sm text-aui-fg">
                    {caller && <AgentMark name={caller} size={16} />}
                    <span className="font-medium">{caller ? agentShown(caller) : "An agent"}</span>
                    {callee && (
                      <>
                        <span className="text-aui-muted">would call</span>
                        <AgentMark name={callee} size={16} />
                        <span className="font-medium">{agentShown(callee)}</span>
                      </>
                    )}
                    {thread && (
                      <>
                        <span className="text-aui-muted">in</span>
                        <a
                          href={href({ page: "conversation", id: thread })}
                          onClick={(e) =>
                            follow(e, onOpenTask ? () => onOpenTask(thread) : undefined)
                          }
                          className={`${textLink} min-w-0 max-w-[32ch] truncate align-bottom`}
                        >
                          {m.source.thread_title || "its conversation"}
                        </a>
                      </>
                    )}
                    {m.at && <span className="text-aui-xs text-aui-muted">{ago(m.at)}</span>}
                  </p>
                  <Pill tone={tone}>{status}</Pill>
                </div>
                <p className="whitespace-pre-wrap break-words text-aui-sm text-aui-muted">
                  {q?.prompt ?? m.subject}
                </p>
                {q?.judgement && <JudgementNote judgement={q.judgement} />}
                {answerable && (
                  <div className="flex flex-wrap items-center gap-2">
                    {mayNote(q) && (
                      <input
                        aria-label="Note with the answer"
                        // On a phone the note takes its own line, and the two answers stay together.
                        className={`${field} h-8 w-full sm:w-auto sm:min-w-40 sm:max-w-xs sm:flex-1`}
                        placeholder="Note (optional)"
                        value={notes[m.id] ?? ""}
                        onChange={(e) => setNotes((n) => ({ ...n, [m.id]: e.target.value }))}
                      />
                    )}
                    <span className="flex gap-2">
                      {may("deny") && (
                        <button
                          type="button"
                          className={button}
                          disabled={busy === m.id}
                          onClick={() => decide(m, "deny")}
                        >
                          {held ? "Keep Stopped" : "Deny"}
                        </button>
                      )}
                      {may("approve") && (
                        <button
                          type="button"
                          className={primary}
                          disabled={busy === m.id}
                          onClick={() => decide(m, "approve")}
                        >
                          {held ? "Allow More" : "Approve"}
                        </button>
                      )}
                    </span>
                    {q.expires_at && (
                      <span className="text-aui-xs text-aui-muted">
                        {held ? "Stops" : "Denied"} {ago(q.expires_at)} if nobody answers
                      </span>
                    )}
                  </div>
                )}
                {open && !answerable && (
                  // Answering needs runs:write, and a held run billing:write too.
                  <p className="text-aui-xs text-aui-muted">
                    {held
                      ? "Only someone who can change limits can answer this."
                      : "Only its approvers can answer this."}
                  </p>
                )}
                {!waiting && outcome && (
                  <p className="text-aui-xs text-aui-muted">
                    {[
                      // A person by what they are called, never by subject.
                      outcome.by !== "system" && outcome.by_name ? `By ${outcome.by_name}` : "",
                      outcome.at ? ago(outcome.at) : "",
                    ]
                      .filter(Boolean)
                      .join(", ")}
                    {outcome.note && <span className="block break-words">{outcome.note}</span>}
                  </p>
                )}
                {q?.tool?.acts_for_person && (
                  <p className="text-aui-xs text-aui-muted">{defaultCopy.actsForPerson}</p>
                )}
                {answerable && !mayNote(q) && (
                  <p className="text-aui-xs text-aui-muted">
                    Only {q.steered_for_name || "the person it acts for"} may add a note: this run
                    uses their own credentials. Approve or deny it as asked.
                  </p>
                )}
              </li>
            );
          })}
        </ul>
      )}
      {items !== null && next && <LoadMore busy={more} onMore={loadMore} />}
    </Page>
  );
}
