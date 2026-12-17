import { defaultCopy } from "@humagen/components";
import {
  type Dispatch,
  type SetStateAction,
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
} from "react";
import type { AgentSession } from "../../../packages/client/src/generated/types.ts";
import { ApiError, call, coworking, type ThreadPage } from "./api.ts";
import { agentShown } from "./branding.ts";
import { coordinatorFrom } from "./SessionPanel.tsx";
import { sessionPage } from "./sessionAdapter.ts";
import { AgentMark, button, Empty, Menu, type Option, primary, textAction } from "./ui.tsx";
import { refusesHandoff } from "./workers.ts";

const words = defaultCopy.whoAnswers;

/** Who may take a session from its coordinator, and why each of the session's own comes first. */
export interface HandoffCandidates {
  /** The agents that may answer in the session's project, with what each does. */
  agents: { name: string; description?: string }[];
  /** The agent that coordinates the session now, which is never offered. */
  coordinator: string;
  /** The session's own agent, as the server names it, which is never offered either. */
  answering?: string;
  /** The agent the session was last handed from. */
  previous?: string;
  /** The agents with specialist threads in the session, in their order. */
  specialists?: string[];
  /** The project's or the workspace's default agent, and where it is set ("project:~"). */
  defaultAgent?: string;
  defaultFrom?: string;
}

/**
 * The menu of agents a session may be handed to. In this session first: the
 * agent it was handed from, then its specialists; then the default; then the
 * other agents by the name people see. A platform role, which takes no
 * messages, is never one. Each row is the agent's mark and name; its second
 * line is why it is first, else what it does, else its handle, and the
 * filter and assistive technology know it by its handle too. The groups are
 * headed only when there are two or more.
 */
export function handoffOptions({
  agents,
  coordinator,
  answering,
  previous,
  specialists = [],
  defaultAgent,
  defaultFrom,
}: HandoffCandidates): Option[] {
  const eligible = new Map(
    agents
      .filter((a) => a.name !== coordinator && a.name !== answering && !refusesHandoff(a.name))
      .map((a) => [a.name, a]),
  );
  const taken = new Set<string>();
  const take = (name: string | undefined) => {
    if (!name || taken.has(name) || !eligible.has(name)) return false;
    taken.add(name);
    return true;
  };
  const rows: { name: string; group: string; reason?: string }[] = [];
  if (take(previous) && previous)
    rows.push({ name: previous, group: words.inSession, reason: words.previousCoordinator });
  for (const name of specialists)
    if (take(name)) rows.push({ name, group: words.inSession, reason: words.specialist });
  const defaultGroup =
    (defaultFrom && coordinatorFrom(defaultFrom)) || defaultCopy.workbench.coordination.default;
  if (take(defaultAgent) && defaultAgent) rows.push({ name: defaultAgent, group: defaultGroup });
  const others = [...eligible.keys()]
    .filter((name) => !taken.has(name))
    .sort((a, b) => agentShown(a).localeCompare(agentShown(b), undefined, { sensitivity: "base" }));
  for (const name of others) rows.push({ name, group: words.otherAgents });
  const headed = new Set(rows.map((r) => r.group)).size > 1;
  return rows.map(({ name, group, reason }) => {
    const label = agentShown(name);
    const handle = `@${name}`;
    const hint = reason ?? eligible.get(name)?.description ?? handle;
    return {
      value: name,
      label,
      hint,
      mark: <AgentMark name={name} size={16} />,
      keywords: handle,
      spoken: hint === handle ? `${label}, ${handle}` : `${label}, ${handle}, ${hint}`,
      ...(headed ? { group } : {}),
    };
  });
}

/** Whether trying again could help: a lost connection, a conflict or the server's own failure. */
const retryable = (error: unknown) =>
  !(error instanceof ApiError) || error.status >= 500 || [408, 409, 429].includes(error.status);

/** Who coordinates a session as its page says. */
const coordinatorOf = (page: ThreadPage) => page.coordinator?.agent ?? page.answers.agent;

/** The agent the session was handed from, to `to`, as the server recorded it. */
const handedFrom = (page: ThreadPage, to: string) =>
  page.turns.findLast((t) => t.message?.handoff?.to === to)?.message?.handoff?.from;

/** A still label that keeps the width of the wider of what it says, so it never jumps while it waits. */
function Steady({ now, other }: { now: string; other: string }) {
  return (
    <span className="grid">
      <span className="col-start-1 row-start-1">{now}</span>
      <span aria-hidden className="invisible col-start-1 row-start-1">
        {other}
      </span>
    </span>
  );
}

const waiting = "aria-disabled:cursor-default aria-disabled:opacity-50";

/**
 * Where a session's handoff stands. The room keeps it (`ThreadRoom`), not
 * the Details tab, so it outlives the tab: someone who moves to Changes
 * while a handoff is sent, or after, comes back to its outcome and Hand Back.
 */
export interface HandoffState {
  /** The agent picked, which the question asks about; nothing is sent until its Hand Off. */
  asking?: string;
  /** Which request is on its way: the question's Hand Off or Hand Back. */
  busy?: "off" | "back";
  problem?: { text: string; retry: boolean };
  backProblem?: { text: string; retry: boolean };
  /**
   * The last handoff the server answered: the agent that coordinates since,
   * the agent it came from, which Hand Back returns to, and whether someone
   * else's handoff landed in its place.
   */
  done?: { to: string; back?: string; elsewhere?: boolean };
  /**
   * Where focus goes once an answer is drawn, for whichever Details tab shows
   * it: the request may have been sent from a tab since left and opened again.
   * `at` orders it after that tab opened, so a tab opened after the answer
   * does not take focus for a request it never showed.
   */
  focus?: { to: "trigger" | "keep"; at: number };
}

/** Orders a tab's opening and an answer's focus: see `HandoffState.focus`. */
let focusOrder = 0;

/**
 * Hands a session to another agent from now on, without changing the
 * workspace default (DES-093). Hand Off opens the console's `Menu` of the
 * agents it may go to; picking one only asks "Hand to <name>?", and the
 * question's Hand Off sends it. `Menu`, not a `Popover`: below 1024px the
 * Details pane is a modal dialog, which makes anything a popover portals to
 * the page's body inert, while a menu's panel stays inside the pane.
 *
 * The question is a deliberate exception to `Confirm`'s rule that an action
 * that can be undone acts at once: a handoff can be handed back, yet a tap on
 * a long list is easy to make by mistake, and the question says what changes.
 * Nothing looks done before the server answers. While it is sent the
 * controls are aria-disabled, so focus stays on them; a failure says so and
 * keeps the question to try again, unless the server refused it. Once it went
 * through, a status says so and Hand Back offers the way back, until the next
 * handoff: a Hand Back is not offered to undo itself. All of that is `kept`
 * by the room when it gives it, so leaving the tab loses none of it.
 */
export function SessionHandoff({
  thread,
  agents,
  coordinator,
  answering,
  previous,
  specialists,
  defaultAgent,
  defaultFrom,
  failed = false,
  onRetry,
  onHandedOff,
  kept,
}: Omit<HandoffCandidates, "agents"> & {
  thread: string;
  /** The agents that may answer in the session's project, null while they load. */
  agents: { name: string; description?: string }[] | null;
  /** The agents could not be read, so the menu would be wrong or empty. */
  failed?: boolean;
  onRetry?: () => void;
  onHandedOff: (page: ThreadPage) => void;
  /** Where the handoff stands, kept by the room so it outlives the tab; else the tab keeps it. */
  kept?: [HandoffState, Dispatch<SetStateAction<HandoffState>>];
}) {
  const own = useState<HandoffState>({});
  const [state, setState] = kept ?? own;
  const [opened] = useState(() => ++focusOrder);
  const { asking, busy, problem, backProblem, done } = state;
  const set = (next: HandoffState) => setState((was) => ({ ...was, ...next }));
  const box = useRef<HTMLDivElement>(null);
  const handOffButton = useRef<HTMLButtonElement>(null);
  const keepButton = useRef<HTMLButtonElement>(null);
  const backButton = useRef<HTMLButtonElement>(null);
  const retryButton = useRef<HTMLButtonElement>(null);
  // Retry was pressed ("asked"), and the agents are read again ("reading"):
  // focus goes with it to Hand Off, and back to Retry if they still cannot be read.
  const rereading = useRef<"asked" | "reading">(undefined);
  // Where focus goes once the next render is drawn.
  const focusNext = useRef<"trigger" | "handOff" | "keep" | null>(null);
  // Only the newest request may answer. One sent before the tab was left
  // still does: what it comes to is the room's (`kept`), and so is the page.
  const asked = useRef(0);
  // Whether a Space came down on the question's Hand Off: one that came down on the menu picked.
  const spaceDown = useRef(false);
  const ids = useId();
  const question = `${ids}-question`;
  const consequence = `${ids}-what`;
  const alert = `${ids}-problem`;

  const options = agents
    ? handoffOptions({
        agents,
        coordinator,
        answering,
        previous,
        specialists,
        defaultAgent,
        defaultFrom,
      })
    : [];
  const offered = new Set(options.map((o) => o.value));
  const back =
    done && done.to === coordinator && !done.elsewhere && done.back && offered.has(done.back)
      ? done.back
      : undefined;

  // Changed from elsewhere: a question about the agent that now coordinates,
  // or one no longer offered, goes away, and focus in it goes to Hand Off.
  useEffect(() => {
    if (!asking || busy || (asking !== coordinator && offered.has(asking))) return;
    if (box.current?.querySelector("[data-handoff-question]")?.contains(document.activeElement))
      focusNext.current = "trigger";
    set({ asking: undefined, problem: undefined });
  });

  useLayoutEffect(() => {
    const menu = box.current?.querySelector<HTMLButtonElement>("button[aria-haspopup=listbox]");
    const stage = rereading.current;
    if (stage && failed) {
      // Read again and failed again: Retry is back, and so is focus.
      if (stage === "reading") {
        rereading.current = undefined;
        retryButton.current?.focus();
      }
    } else if (stage) {
      // Hand Off, aria-disabled while the agents load, holds focus until they are read.
      rereading.current = agents === null ? "reading" : undefined;
      if (menu && document.activeElement !== menu) menu.focus();
    }
    // An answer's focus, set by whichever tab sent it, is taken once: by this
    // tab if it was open when the answer came and focus was in the handoff,
    // or went with what the answer removed.
    const answered = state.focus;
    if (answered) setState((was) => (was.focus === answered ? { ...was, focus: undefined } : was));
    const at = document.activeElement;
    const held = !at || at === document.body || !at.isConnected || box.current?.contains(at);
    const want =
      focusNext.current ?? (answered && answered.at > opened && held ? answered.to : null);
    if (!want) return;
    focusNext.current = null;
    const trigger = menu ?? backButton.current;
    ({ trigger, handOff: handOffButton.current, keep: keepButton.current })[want]?.focus();
  });

  /**
   * The page the server gave back: the session went to `to`, or someone
   * else's handoff landed in its place. A Hand Back that went through is not
   * offered to be undone in turn.
   */
  const landed = (page: ThreadPage, to: string, kind: "off" | "back") => {
    const now = coordinatorOf(page);
    set({
      busy: undefined,
      asking: undefined,
      problem: undefined,
      backProblem: undefined,
      done:
        now === to
          ? { to, back: kind === "off" ? handedFrom(page, to) : undefined }
          : { to: now, elsewhere: true },
      focus: { to: "trigger", at: ++focusOrder },
    });
  };

  const fail = (kind: "off" | "back", text: string, retry: boolean) => {
    if (kind === "off") {
      // Retrying cannot help a refusal: the way on is Keep It.
      set({
        busy: undefined,
        problem: { text, retry },
        ...(retry ? {} : { focus: { to: "keep" as const, at: ++focusOrder } }),
      });
      return;
    }
    if (retry) {
      set({ busy: undefined, backProblem: { text, retry } });
      return;
    }
    setState((was) => ({
      ...was,
      busy: undefined,
      backProblem: { text, retry },
      done: was.done && { to: was.done.to },
      focus: { to: "trigger", at: ++focusOrder },
    }));
  };

  const send = (to: string, kind: "off" | "back") => {
    if (busy) return;
    const n = ++asked.current;
    // Who coordinated when it was sent, so a failure says "still" only when nobody else moved it.
    const before = coordinator;
    set({ busy: kind, problem: undefined, backProblem: undefined });
    call<AgentSession>("POST", `/api/v1/sessions/${encodeURIComponent(thread)}/handoff`, {
      agent: to,
    })
      .then((result) => {
        if (n !== asked.current) return;
        const page = sessionPage(result);
        onHandedOff(page);
        landed(page, to, kind);
      })
      .catch(async (error: unknown) => {
        if (n !== asked.current) return;
        if (!retryable(error)) {
          fail(kind, error instanceof Error ? error.message : words.handOffUnconfirmed, false);
          return;
        }
        // The answer may have been lost after the handoff was made: the
        // session read again says who coordinates before anything is said.
        try {
          const page = await coworking.thread(thread);
          if (n !== asked.current) return;
          onHandedOff(page);
          const now = coordinatorOf(page);
          if (now === to) landed(page, to, kind);
          else
            fail(
              kind,
              now === before
                ? words.handOffFailed.split("{agent}").join(agentShown(now))
                : words.handOffFailedMoved(agentShown(now)),
              true,
            );
        } catch {
          if (n === asked.current) fail(kind, words.handOffUnconfirmed, true);
        }
      });
  };

  const keep = () => {
    if (busy) return;
    set({ asking: undefined, problem: undefined });
    focusNext.current = "trigger";
  };

  const name = asking ? agentShown(asking) : "";
  const backName = back ? agentShown(back) : "";
  const said =
    busy === "off"
      ? words.handingOffTo(name)
      : busy === "back"
        ? words.handingBackTo(backName)
        : "";

  return (
    <div ref={box} className="mt-1 mb-2 flex min-w-0 flex-col items-start gap-1">
      {/* One polite status, always there: what is being sent, then what went through. */}
      <div className="flex min-w-0 flex-wrap items-center gap-x-2">
        <p role="status" className="text-aui-xs text-aui-muted">
          {done && done.to === coordinator && (
            // Kept in sight while a request is sent, so nothing moves, but only the request is said.
            <span aria-hidden={busy ? true : undefined}>
              {done.elsewhere
                ? words.coordinatesNow(agentShown(done.to))
                : words.handedTo(agentShown(done.to))}
            </span>
          )}
          {said && <span className="sr-only">{said}</span>}
        </p>
        {back && (
          <button
            ref={backButton}
            type="button"
            data-hand-back={back}
            aria-label={
              busy === "back" ? words.handingBackTo(backName) : words.handBackTo(backName)
            }
            aria-disabled={busy ? true : undefined}
            aria-describedby={backProblem ? `${alert}-back` : undefined}
            onClick={() => {
              if (!busy) send(back, "back");
            }}
            className={`${textAction} ${waiting}`}
          >
            <Steady
              now={busy === "back" ? words.handingBack : words.handBack}
              other={busy === "back" ? words.handBack : words.handingBack}
            />
          </button>
        )}
      </div>
      {backProblem && (
        <p id={`${alert}-back`} role="alert" className="text-aui-xs text-aui-bad">
          {backProblem.text}
        </p>
      )}
      {asking ? (
        // biome-ignore lint/a11y/useSemanticElements: a fieldset would restyle the question; the group names it
        // biome-ignore lint/a11y/noNoninteractiveElementInteractions: Escape anywhere in the question keeps things as they are
        <div
          role="group"
          aria-labelledby={question}
          data-handoff-question={asking}
          className="mt-2 flex w-full min-w-0 flex-col gap-2"
          onKeyDown={(e) => {
            if (e.key !== "Escape") return;
            // Not the pane's: on a phone the pane is a sheet that Escape would close.
            e.preventDefault();
            e.stopPropagation();
            keep();
          }}
        >
          <p id={question} className="flex min-w-0 items-center gap-2 text-aui-sm text-aui-fg">
            <AgentMark name={asking} size={18} />
            <span className="min-w-0 [overflow-wrap:anywhere]">{words.handOffAsk(name)}</span>
          </p>
          <p id={consequence} className="text-aui-xs text-aui-muted">
            {words.handOffWhat}
          </p>
          <div className="flex flex-wrap gap-2">
            {(!problem || problem.retry) && (
              <button
                ref={handOffButton}
                type="button"
                data-hand-to={asking}
                aria-label={busy === "off" ? words.handingOffTo(name) : words.handOffTo(name)}
                aria-describedby={`${question} ${consequence}${problem ? ` ${alert}` : ""}`}
                aria-disabled={busy ? true : undefined}
                onKeyDown={(e) => {
                  // A held Enter that picked in the menu repeats here: it does not send.
                  if (e.key === "Enter" && e.repeat) e.preventDefault();
                  if (e.key === " ") spaceDown.current = true;
                }}
                onKeyUp={(e) => {
                  // A Space that picked in the menu comes up here: it does not send.
                  if (e.key === " " && !spaceDown.current) e.preventDefault();
                  if (e.key === " ") spaceDown.current = false;
                }}
                onClick={() => {
                  if (!busy) send(asking, "off");
                }}
                className={`${primary} ${waiting} aria-disabled:hover:bg-primary`}
              >
                <Steady
                  now={busy === "off" ? words.handingOff : words.handOff}
                  other={busy === "off" ? words.handOff : words.handingOff}
                />
              </button>
            )}
            <button
              ref={keepButton}
              type="button"
              aria-disabled={busy ? true : undefined}
              onClick={keep}
              className={`${button} ${waiting}`}
            >
              {defaultCopy.confirm.keep}
            </button>
          </div>
          {problem && (
            <p id={alert} role="alert" className="text-aui-xs text-aui-bad">
              {problem.text}
            </p>
          )}
        </div>
      ) : failed ? (
        <Empty
          inline
          title={words.handOffUnread}
          action={
            onRetry && (
              <button
                ref={retryButton}
                type="button"
                className={textAction}
                onClick={() => {
                  rereading.current = "asked";
                  onRetry();
                }}
              >
                {defaultCopy.retry}
              </button>
            )
          }
        />
      ) : agents && options.length === 0 ? (
        <Empty inline title={words.handOffNone} />
      ) : (
        <Menu
          pane
          label={words.handOffLabel}
          value=""
          options={options}
          shows={words.handOff}
          filterLabel={words.handOffFilter}
          disabled={agents === null}
          onChange={(to) => {
            set({ asking: to, problem: undefined, done: undefined, backProblem: undefined });
            spaceDown.current = false;
            focusNext.current = "handOff";
          }}
        />
      )}
    </div>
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
