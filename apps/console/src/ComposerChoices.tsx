import { defaultCopy } from "@humagen/components";
import { BotIcon, CheckIcon } from "@humagen/renderweb";
import { type KeyboardEvent, type ReactNode, useState } from "react";
import { AUTO } from "./availability.ts";
import { type PaneMenuRow, paneMenuRow } from "./PaneMenu.tsx";
import { AgentMark, SearchField, SearchIcon } from "./ui.tsx";

const setup = defaultCopy.chat.setup;

/** The words a row says for the agents: those mentioned, else who answers. */
function agentsValue(mentioned: readonly string[], defaultAgent?: string): string {
  // Auto is no agent: each available one decides whether it answers.
  const named = defaultAgent && defaultAgent !== AUTO ? defaultAgent : undefined;
  return mentioned.length === 0 ? (named ?? setup.anyAgent) : mentioned.join(", ");
}

/** A choice in a picker: its label, a line of detail, and whether it is picked. */
interface SetupChoice {
  id: string;
  label: string;
  hint?: string;
  /** A mark ahead of the label, such as an agent's. */
  mark?: ReactNode;
  checked?: boolean;
  /** It is listed but cannot be picked now. */
  disabled?: boolean;
}

const quiet = "px-2.5 py-3 text-aui-xs text-aui-muted";
/** The label with what was searched for marked in it. */
function Highlight({ text, query }: { text: string; query: string }) {
  const at = query ? text.toLowerCase().indexOf(query) : -1;
  if (at < 0) return <>{text}</>;
  return (
    <>
      {text.slice(0, at)}
      <mark className="rounded-sm bg-aui-accent-soft text-aui-accent">
        {text.slice(at, at + query.length)}
      </mark>
      {text.slice(at + query.length)}
    </>
  );
}

/**
 * One setting's picker, inside the settings menu: a search field that has
 * focus when it opens (for a list that can be long), then the choices, with
 * what was searched for marked. Enter in the field picks the first match.
 * The menu's own keys move between them and step back.
 */
export function SetupChoices({
  name,
  choices,
  multi = false,
  actions = false,
  search,
  loading,
  empty,
  note,
  onPick,
}: {
  name: string;
  /** Null while they load. */
  choices: SetupChoice[] | null;
  multi?: boolean;
  actions?: boolean;
  search?: { label: string; none: string };
  loading?: string;
  /** What the picker says when there is nothing to choose. */
  empty?: ReactNode;
  /** A line over the choices, such as who answers with no mention. */
  note?: ReactNode;
  onPick: (id: string) => void;
}) {
  const [query, setQuery] = useState("");
  const q = query.trim().toLowerCase();
  const shown = (choices ?? []).filter(
    (c) => !q || c.label.toLowerCase().includes(q) || (c.hint ?? "").toLowerCase().includes(q),
  );
  const first = shown.find((c) => !c.disabled);
  return (
    <div className="flex min-w-0 flex-col" data-setup-picker={name}>
      {search && choices !== null && choices.length > 0 && (
        // biome-ignore lint/a11y/noNoninteractiveElementInteractions: Enter in the field inside picks
        <div
          className="p-1"
          onKeyDown={(e: KeyboardEvent<HTMLDivElement>) => {
            // Enter picks the first match and never sends the message the menu sits in.
            if (e.key !== "Enter" || e.nativeEvent.isComposing) return;
            e.preventDefault();
            if (first) onPick(first.id);
          }}
        >
          <SearchField label={search.label} value={query} onChange={setQuery} />
        </div>
      )}
      {note && <p className="px-2.5 pt-1 pb-1.5 text-aui-xs text-aui-muted">{note}</p>}
      {choices === null ? (
        <p role="status" className={quiet}>
          {loading}
        </p>
      ) : choices.length === 0 ? (
        <div className={quiet}>{empty}</div>
      ) : shown.length === 0 ? (
        <p role="status" className={quiet}>
          {search?.none}
        </p>
      ) : (
        <div
          role={multi || actions ? "group" : "radiogroup"}
          aria-label={name}
          className="flex flex-col"
        >
          {shown.map((c) => (
            <button
              key={c.id}
              type="button"
              role={actions ? undefined : multi ? "checkbox" : "radio"}
              aria-checked={actions ? undefined : c.checked}
              aria-disabled={c.disabled || undefined}
              data-pane-item={actions ? "action" : "choice"}
              data-setup-choice={c.id}
              className={`${paneMenuRow} aria-disabled:cursor-not-allowed aria-disabled:opacity-60 aria-disabled:hover:bg-transparent`}
              onClick={() => {
                if (!c.disabled) onPick(c.id);
              }}
            >
              {c.mark}
              <span className="flex min-w-0 flex-1 flex-col gap-0.5">
                <span className="truncate">
                  <Highlight text={c.label} query={q} />
                </span>
                {c.hint && <span className="truncate text-aui-xs text-aui-muted">{c.hint}</span>}
              </span>
              {!actions && (
                <CheckIcon
                  size={16}
                  aria-hidden
                  className={`shrink-0 text-aui-fg ${c.checked ? "" : "invisible"}`}
                />
              )}
            </button>
          ))}
        </div>
      )}
    </div>
  );
}

/** Home and existing conversations use the same draft-backed selection. */
export function agentPickerRow({
  available,
  mentioned,
  onMention,
  defaultAgent,
  showDefault,
  finder,
  note,
}: {
  available: readonly { name: string; description?: string; modelLabel?: string }[] | null;
  mentioned: readonly string[];
  onMention?: (name: string) => void;
  defaultAgent?: string;
  showDefault?: boolean;
  finder?: ReactNode;
  note?: string;
}): PaneMenuRow {
  const c = defaultCopy.chat;
  const summary = mentioned.length
    ? c.picker.selected(mentioned.length)
    : showDefault
      ? defaultAgent && defaultAgent !== AUTO
        ? setup.defaultAnswers(defaultAgent)
        : setup.bestAnswers
      : c.picker.selected(0);
  return {
    id: "agents",
    label: c.agents,
    icon: <BotIcon size={16} className="shrink-0 text-aui-muted" />,
    value: mentioned.length || showDefault ? agentsValue(mentioned, defaultAgent) : undefined,
    note,
    pane: {
      title: c.agents,
      done: c.picker.done,
      body: (
        <SetupChoices
          name={c.agents}
          multi
          search={{ label: c.findAgent, none: c.noAgentMatch }}
          loading={c.agentsLoading}
          empty={c.noAgents}
          note={summary && <span aria-live="polite">{summary}</span>}
          choices={
            available?.map((a) => ({
              id: a.name,
              label: a.name,
              hint: [a.modelLabel, a.description].filter(Boolean).join(" · "),
              mark: <AgentMark name={a.name} size={20} />,
              checked: mentioned.includes(a.name),
            })) ?? null
          }
          onPick={(name) => onMention?.(name)}
        />
      ),
      rows: finder
        ? [
            {
              id: "finder",
              label: defaultCopy.home.findHelp.title,
              icon: <SearchIcon size={16} className="text-aui-muted" />,
              pane: { ownKeys: true, body: <div data-plus-discovery>{finder}</div> },
            },
          ]
        : undefined,
    },
  };
}
