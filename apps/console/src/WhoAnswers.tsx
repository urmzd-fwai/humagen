import { defaultCopy } from "@humagen/components";
import { useRef, useState } from "react";
import type { AgentSession } from "../../../packages/client/src/generated/types.ts";
import { ApiError, call, type ThreadPage } from "./api.ts";
import { sessionPage } from "./sessionAdapter.ts";
import { AgentMark } from "./ui.tsx";
import { isPlatformRole } from "./workers.ts";

/** Hands this session to a particular agent, without changing the workspace default. */
export function SessionHandoff({
  thread,
  agent,
  agents,
  onHandedOff,
}: {
  thread: string;
  agent: string;
  agents: { name: string }[] | null;
  onHandedOff: (page: ThreadPage) => void;
}) {
  const words = defaultCopy.whoAnswers;
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const disclosure = useRef<HTMLDetailsElement>(null);
  // A platform role takes no work, so a session is never handed to one.
  const others = (agents ?? []).filter(
    (candidate) => candidate.name !== agent && !isPlatformRole(candidate.name),
  );
  const handOff = (to: string) => {
    setProblem("");
    setBusy(true);
    call<AgentSession>("POST", `/api/v1/sessions/${encodeURIComponent(thread)}/handoff`, {
      agent: to,
    })
      .then((result) => {
        onHandedOff(sessionPage(result));
        if (disclosure.current) {
          disclosure.current.open = false;
          disclosure.current.querySelector("summary")?.focus();
        }
      })
      .catch((error) =>
        setProblem(
          error instanceof ApiError && error.status < 500 ? error.message : words.handOffFailed,
        ),
      )
      .finally(() => setBusy(false));
  };
  return (
    <details ref={disclosure} className="min-w-0 text-aui-sm">
      <summary className="cursor-pointer rounded-aui py-2 text-aui-fg focus-visible:outline-2 focus-visible:outline-aui-accent">
        {words.handOff}
      </summary>
      <div className="max-h-56 overflow-y-auto" aria-busy={busy}>
        {agents === null ? (
          <p role="status" className="text-aui-xs text-aui-muted">
            {defaultCopy.chat.agentsLoading}
          </p>
        ) : others.length === 0 ? (
          <p className="text-aui-xs text-aui-muted">{words.handOffNone}</p>
        ) : (
          others.map((candidate) => (
            <button
              key={candidate.name}
              type="button"
              disabled={busy}
              data-hand-to={candidate.name}
              onClick={() => handOff(candidate.name)}
              className="flex min-h-11 w-full items-center gap-2 rounded-aui px-2 text-left text-aui-sm text-aui-fg hover:bg-aui-hover focus-visible:outline-2 focus-visible:outline-aui-accent"
            >
              <AgentMark name={candidate.name} size={16} />
              <span className="min-w-0 truncate">{words.handOffTo(candidate.name)}</span>
            </button>
          ))
        )}
      </div>
      {problem && (
        <p role="alert" className="text-aui-xs text-aui-bad">
          {problem}
        </p>
      )}
    </details>
  );
}

/**
 * A handoff in the transcript: one quiet line across the column, the person
 * who handed the session and the agent it went to, as an event, not a message.
 */
export function HandoffEvent({
  id,
  who,
  from,
  to,
}: {
  id: string;
  who: string;
  from: string;
  to: string;
}) {
  return (
    <div
      id={`message-${id}`}
      data-turn-id={id}
      data-handoff={to}
      role="note"
      className="flex items-center justify-center gap-2 py-1 text-aui-xs text-aui-muted"
    >
      <AgentMark name={to} size={16} />
      <span>{defaultCopy.whoAnswers.handedOff(who, from, to)}</span>
    </div>
  );
}

/**
 * A change of who answers in the transcript: one quiet line, as a handoff is,
 * naming the person who made it and the mode it is now.
 */
export function WhoAnswersEvent({
  id,
  who,
  to,
}: {
  id: string;
  who: string;
  from: string;
  to: string;
}) {
  return (
    <div
      id={`message-${id}`}
      data-turn-id={id}
      data-who-answers-change={to}
      role="note"
      className="flex items-center justify-center gap-2 py-1 text-aui-xs text-aui-muted"
    >
      <span>{defaultCopy.whoAnswers.changed(who, to)}</span>
    </div>
  );
}

/** What a message nothing answered, because it named no agent where one must be named, says under it. */
export function unansweredLine(m: { unanswered?: string }): string {
  return m.unanswered === "named" ? defaultCopy.whoAnswers.unanswered : "";
}
