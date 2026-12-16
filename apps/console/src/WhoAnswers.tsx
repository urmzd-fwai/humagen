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
  const [selected, setSelected] = useState("");
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const disclosure = useRef<HTMLDetailsElement>(null);
  // A platform role takes no work, so a session is never handed to one.
  const others = (agents ?? []).filter(
    (candidate) => candidate.name !== agent && !isPlatformRole(candidate.name),
  );
  const target = others.find((candidate) => candidate.name === selected);
  const handOff = (to: string) => {
    setProblem("");
    setBusy(true);
    call<AgentSession>("POST", `/api/v1/sessions/${encodeURIComponent(thread)}/handoff`, {
      agent: to,
    })
      .then((result) => {
        setSelected("");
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
      <summary className="cursor-pointer rounded-aui py-2 pointer-coarse:min-h-11 pointer-coarse:py-3 text-aui-fg focus-visible:outline-2 focus-visible:outline-aui-accent">
        <span>{words.handOff}</span>
        {agents && (
          <span className="ml-2 text-aui-muted text-aui-xs">{words.available(others.length)}</span>
        )}
      </summary>
      <div className="min-w-0" aria-busy={busy}>
        {agents === null ? (
          <p role="status" className="text-aui-xs text-aui-muted">
            {defaultCopy.chat.agentsLoading}
          </p>
        ) : others.length === 0 ? (
          <p className="text-aui-xs text-aui-muted">{words.handOffNone}</p>
        ) : (
          <>
            <fieldset
              aria-label={words.handOff}
              className="flex min-w-0 max-h-36 flex-wrap gap-1 overflow-y-auto p-1"
              disabled={busy}
            >
              {others.map(({ name }) => (
                <label
                  key={name}
                  className="inline-flex cursor-pointer min-h-9 max-w-full items-center gap-1.5 rounded-aui border border-aui-border px-2 hover:bg-aui-hover has-checked:border-aui-fg focus-within:outline-2 focus-within:outline-aui-accent pointer-coarse:min-h-11"
                >
                  <input
                    type="radio"
                    name={`handoff-${thread}`}
                    value={name}
                    checked={target?.name === name}
                    onChange={() => {
                      setSelected(name);
                      setProblem("");
                    }}
                  />
                  <AgentMark name={name} size={16} />
                  <span className="break-all">@{name}</span>
                </label>
              ))}
            </fieldset>
            {target && (
              <button
                type="button"
                data-hand-to={target.name}
                disabled={busy}
                className="mt-1 min-h-9 max-w-full break-all rounded-aui bg-aui-fg px-3 text-aui-bg focus-visible:outline-2 focus-visible:outline-aui-accent pointer-coarse:min-h-11"
                onClick={() => handOff(target.name)}
              >
                {words.handOffTo(target.name)}
              </button>
            )}
          </>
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
