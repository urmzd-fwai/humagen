import "./react.ts";
import { type Copy, defaultCopy, type TurnCapabilities, TurnView } from "@humagen/components";
import type { Interrupt, Judgement, Turn, TurnStatus } from "@humagen/core";
import {
  type Block,
  emptyBudget,
  LIMITS,
  lifecycle,
  reactionChanges,
  renderToSlack,
  type SessionStatus,
  type StreamChunk,
  streamHeader,
  streamLink,
  streamPages,
  streamStart,
  streamStopTitle,
  streamTrailer,
  streamUpdate,
} from "@humagen/renderslack";
import { bridgeOutcome } from "./bridge.ts";
import { type SlackApi, SlackError } from "./slack.ts";

/**
 * One turn on Slack, kept in step with the turn's state as it changes.
 *
 * This is the host loop from humagen's Slack sandbox (`apps/slacksandbox`,
 * `run.tsx`), driven by a live turn instead of a recorded one: a reaction on
 * the message that asked, the session's status, `chat.startStream`, ordered
 * `chat.appendStream` calls, and `chat.stopStream` with the final blocks. A
 * turn that outgrows one message continues in the next, in the same thread.
 * Every block and every chunk comes from `@humagen/renderslack`.
 *
 * The presenter is the only writer of the session's status, and it says the
 * status on every call that changes it. Slack changes it on three calls:
 * `agents.sessions.setStatus`, `chat.startStream` (processing) and
 * `chat.stopStream` (its `session_status`, active when left out). A stream
 * opens only when there is something to show: until then the session's own
 * "Working" indicator says the run has begun.
 *
 * Where native streaming is not available the turn is posted once and edited
 * in place, from the same components.
 */

// Keep a shared reply free of tool progress and unfinished text. A question
// carries its controls, and only a completed answer carries the draft's words.
function threadReply(turn: Turn): Turn {
  return {
    ...turn,
    tasks: [],
    planTitle: undefined,
    ...(turn.status === "done" ? {} : { text: "", citations: [] }),
  };
}

export interface Target {
  channel: string;
  /** The thread the turn answers in. */
  threadTs: string;
  /** The message that asked. Lifecycle reactions go on it. */
  triggerTs: string;
  recipientUser: string;
  recipientTeam: string;
}

/**
 * Who a message is posted as: the agent answering, by the name people call
 * it and its drawn picture. Slack shows these on a message the app posts
 * when the app holds `chat:write.customize`; every message stays the app's.
 */
export interface Author {
  username?: string;
  icon_url?: string;
}

export interface Presented {
  /** The message that holds the final blocks, for a later `chat.update`. */
  ts: string;
  /** Every message the turn used, in order. */
  messages: string[];
}

/**
 * How long one streamed message stays open. Slack ends a stream 10 minutes
 * after `chat.startStream`, however busy it is: it marks the running steps
 * failed, sets the session active and refuses every later append. The
 * presenter closes the message first and goes on in a new one.
 */
export const STREAM_OPEN_MS = 9 * 60_000;

/** How long Slack keeps a stream open. A message it closed sooner was closed for Stop. */
const SLACK_STREAM_MS = 10 * 60_000;

/** Slack closed the streamed message itself: its time ran out, or a person pressed Stop. */
const closedBySlack = (e: unknown) =>
  e instanceof SlackError && e.code === "message_not_in_streaming_state";

/**
 * A question as the run now has it, keeping what the approval agent said
 * that the card was shown (`Presenter.judge`) when the run's own copy has none.
 */
function keepJudgement(shown: Interrupt, now: Interrupt): Interrupt {
  if (shown.type !== "approval" || now.type !== "approval") return now;
  return !now.judgement && shown.judgement ? { ...now, judgement: shown.judgement } : now;
}

/** Codes that mean the place itself is unusable, so falling back to a plain post would fail too. */
const NO_PLACE =
  /^(not_in_channel|channel_not_found|is_archived|invalid_auth|not_authed|account_inactive|token_revoked|token_expired|missing_scope|ratelimited)$/;

export class Presenter {
  private sent: Turn | null = null;
  private ts = "";
  private readonly messages: string[] = [];
  private page = 1;
  private budget = emptyBudget();
  /** The status already shown as a reaction and a session status. */
  private shown: TurnStatus | null = null;
  /** Native streaming until Slack refuses it, then post and update. */
  private native: boolean;
  private closed = false;
  /** A write failed mid-turn. Nothing more is written until the turn ends. */
  private degraded = false;
  /** Words already in the open stream were retracted; finish replaces the message. */
  private rewritten = false;
  /** The end of the turn is in Slack: the streamed message was closed with it, or it was posted. */
  private landed = false;
  /**
   * The session status Slack has now, as this presenter last set it by any
   * call, or null when Slack may have changed it on its own.
   */
  private session: SessionStatus | null = null;
  /** A session in a code channel is the channel itself, with no thread. */
  private threadless = false;
  /**
   * The message a question was shown in, closed with its buttons while the
   * run waits, and the turn it showed. The answer, when it comes, settles the
   * card there; the rest of the turn continues in a new message.
   */
  private paused: { ts: string; turn: Turn; linked: boolean; after: number } | null = null;
  /** When the streamed message now open was opened. */
  private openedAt = 0;
  /** The turn was shown working, so its end streams as any answer does. A turn refused before it began is a notice. */
  private begun = false;
  /**
   * A person pressed Stop and Slack closed the streamed message for it. No
   * new one is opened for the rest of the turn: its end is a message of its own.
   */
  private halted = false;
  /** The messages Slack closed for Stop, as `agent_session_stopped` named them. */
  private readonly closedForStopTs = new Set<string>();
  /** The name the session's "Working" indicator was last given, empty for none. */
  private sessionBy = "";
  /** The agent the turn is answered by, whose name and picture its messages carry. */
  private agent = "";
  /** Slack refused a message posted as an agent, so the rest are the app's. */
  private authorOff = false;
  /** Slack refused the session shown as an agent, so it is the app's for the rest of the turn. */
  private sessionAuthorOff = false;

  constructor(
    private readonly slack: SlackApi,
    private readonly target: Target,
    private readonly opts: {
      native?: boolean;
      outcomesOnly?: boolean;
      /** Shared threads keep status and Stop, but never publish draft answers. */
      quietThread?: boolean;
      canDeliver?: () => Promise<boolean>;
      log?: (line: string) => void;
      /** A status the message that asked already shows, such as the reaction for a queued message. */
      shown?: TurnStatus;
      /** The copy a turn is rendered with, for a branded disclaimer. */
      copy?: Copy;
      /** Whether the finished answer offers Continue in a Code Channel. Left out, it never does. */
      codeChannel?: () => boolean;
      /** Slack said the session here is the channel itself, as in a code channel. */
      onCodeChannel?: () => void;
      /** What this app can act on. A bridged outcome offers none of it. */
      capabilities?: TurnCapabilities;
      /** The clock a streamed message's age is read from. */
      now?: () => number;
      /** How long one streamed message stays open before the turn goes on in a new one. */
      streamOpenMs?: number;
      /** Who a message is posted as, by the agent answering. Left out, every message is the app's. */
      authorOf?: (agent: string) => Author | undefined;
      /** The name people see an agent by, where it has one besides its handle. */
      nameOf?: (agent: string) => string | undefined;
      /**
       * The app's own name, given to the session's "Working" indicator when
       * the agent has no look: Slack keeps an earlier turn's name otherwise.
       */
      appName?: string;
    } = {},
  ) {
    this.native = opts.outcomesOnly ? false : (opts.native ?? true);
    this.shown = opts.shown ?? null;
  }

  private log(line: string) {
    this.opts.log?.(line);
  }

  /** The name a turn's sentences call its agent by, or nothing for its handle. */
  private named(turn: Turn): string | undefined {
    return this.opts.nameOf?.(turn.agent.name);
  }

  /** The name and picture this turn's messages, or its session, carry, or nothing. */
  private byline(on: "message" | "session" = "message"): Author {
    if (on === "message" ? this.authorOff : this.sessionAuthorOff) return {};
    const a = this.agent ? this.opts.authorOf?.(this.agent) : undefined;
    const out: Author = {};
    if (a?.username) out.username = a.username.slice(0, 80);
    if (a?.icon_url) out.icon_url = a.icon_url;
    // Slack keeps a session's name until a call gives another, so a turn
    // without a look gives the app's, or a styled turn before it would stay.
    if (on === "session" && !out.username && !out.icon_url && this.opts.appName) {
      out.username = this.opts.appName.slice(0, 80);
    }
    return out;
  }

  /**
   * Call Slack as the turn's agent. An app installed before it asked for
   * `chat:write.customize`, or a workspace that refuses it, gets the call
   * again as the app, and every later call is the app's: the answer matters
   * more than whose face is on it. The session's "Working" indicator is
   * refused apart from the messages, so a refusal there leaves them as they are.
   */
  private async authored<T = unknown>(
    method: string,
    args: Record<string, unknown>,
    on: "message" | "session" = "message",
  ): Promise<T> {
    const by = this.byline(on);
    if (!by.username && !by.icon_url) return this.slack.call<T>(method, args);
    try {
      return await this.slack.call<T>(method, { ...args, ...by });
    } catch (e) {
      if (
        !(e instanceof SlackError) ||
        !/^(missing_scope|invalid_arguments|not_allowed|invalid_icon_url|invalid_username)$/.test(
          e.code,
        )
      )
        throw e;
      if (on === "message") this.authorOff = true;
      else this.sessionAuthorOff = true;
      this.log(`${on === "message" ? "posting" : "showing the session"} as the app: ${e.code}`);
      return this.slack.call<T>(method, args);
    }
  }

  /** Remember the agent answering, which can change with a handoff. */
  private by(turn: Turn) {
    if (turn.agent?.name) this.agent = turn.agent.name;
  }

  private get copy(): Copy {
    return this.opts.copy ?? defaultCopy;
  }

  /**
   * What the host can act on beyond the defaults. Continue in a Code Channel
   * is added only where a code channel may be opened here.
   */
  private get caps(): TurnCapabilities | undefined {
    if (this.opts.outcomesOnly) return undefined;
    return this.opts.codeChannel?.()
      ? { ...this.opts.capabilities, codeChannel: true }
      : this.opts.capabilities;
  }

  /** Whether native streaming was still in use, so the caller can remember a refusal. */
  get streaming(): boolean {
    return this.native;
  }

  private async react(next: TurnStatus) {
    const { add, remove } = reactionChanges(this.shown, next);
    const at = { channel: this.target.channel, timestamp: this.target.triggerTs };
    for (const name of remove) {
      await this.slack.call("reactions.remove", { ...at, name }).catch(() => {});
    }
    for (const name of add) {
      await this.slack.call("reactions.add", { ...at, name }).catch(() => {});
    }
  }

  /**
   * Set the session's status when Slack's differs, as the agent answering,
   * so the "Working" indicator and its Stop button carry its name and picture.
   * Queued and working are both "processing" to Slack: it is told once.
   */
  private async status(turn: Turn) {
    const { sessionStatus } = lifecycle(turn);
    // While it works, a handoff to another agent shows on the indicator too.
    const name = this.byline("session").username ?? "";
    const renamed = sessionStatus === "processing" && name !== this.sessionBy;
    if (sessionStatus === this.session && !renamed) return;
    this.session = sessionStatus;
    this.sessionBy = name;
    const args = { channel_id: this.target.channel, status: sessionStatus };
    try {
      await this.authored(
        "agents.sessions.setStatus",
        this.threadless ? args : { ...args, thread_ts: this.target.threadTs },
        "session",
      );
    } catch (e) {
      if (e instanceof SlackError && e.code === "thread_ts_not_allowed" && !this.threadless) {
        this.threadless = true;
        this.opts.onCodeChannel?.();
        await this.authored("agents.sessions.setStatus", args, "session").catch((again: Error) =>
          this.log(`session status skipped: ${again.message}`),
        );
      } else {
        // A refusal here never costs the answer: it is already in the thread.
        this.log(`session status skipped: ${(e as Error).message}`);
      }
    }
    if (this.sessionAuthorOff) this.sessionBy = "";
  }

  private now(): number {
    return this.opts.now?.() ?? Date.now();
  }

  /** The streamed message now open is near the end of the time Slack gives it. */
  private aged(): boolean {
    return this.now() - this.openedAt >= (this.opts.streamOpenMs ?? STREAM_OPEN_MS);
  }

  /**
   * A streamed message is open and near the end of its time, so the host
   * should call `update` now, even with nothing new: a quiet run still loses
   * its stream when the time runs out.
   */
  get due(): boolean {
    return this.native && this.ts !== "" && !this.closed && !this.degraded && this.aged();
  }

  /** Show a status change: the reaction once for each status, and the session whenever Slack's differs. */
  private async sync(turn: Turn) {
    if (this.opts.outcomesOnly) return;
    if (this.shown !== turn.status) {
      await this.react(turn.status);
      this.shown = turn.status;
    }
    await this.status(turn);
  }

  private async open(turn: Turn) {
    const args = {
      channel: this.target.channel,
      thread_ts: this.target.threadTs,
      recipient_user_id: this.target.recipientUser,
      recipient_team_id: this.target.recipientTeam,
      ...streamStart(turn),
    };
    const header = streamHeader(turn, { page: this.page });
    let started: { ts: string };
    try {
      started = await this.authored<{ ts: string }>("chat.startStream", {
        ...args,
        ...(header.length > 0 ? { chunks: header } : {}),
      });
    } catch (e) {
      const rejected = e instanceof SlackError && /^invalid_(chunks|blocks)$/.test(e.code);
      if (!rejected || header.length === 0) throw e;
      // The workspace does not take block chunks yet: the continuation opens without its header.
      this.log(`continuation header left out: ${e.message}`);
      started = await this.authored<{ ts: string }>("chat.startStream", args);
    }
    this.ts = started.ts;
    this.rewritten = false;
    this.messages.push(this.ts);
    this.openedAt = this.now();
    // Slack sets the session processing when a stream opens in it.
    this.session = "processing";
  }

  /**
   * Close the streamed message, leaving the session as `status` says. Slack
   * sets the session on every close, to active when it is not told, so the
   * status is always given.
   */
  private async stopStream(status: SessionStatus, extra: Record<string, unknown> = {}) {
    await this.slack.call("chat.stopStream", {
      channel: this.target.channel,
      ts: this.ts,
      ...extra,
      session_status: status,
    });
    this.session = status;
  }

  /**
   * Slack closed the streamed message itself. What it shows stays as it is.
   * A message closed before its time was closed for Stop, and the event
   * saying so may not have arrived yet: the turn writes nothing more. One
   * whose time ran out goes on in a new message. The session is set again on
   * the next change, since a stream whose time ran out leaves it active.
   */
  private lapse() {
    if (this.now() - this.openedAt < SLACK_STREAM_MS) this.halted = true;
    this.ts = "";
    this.rewritten = false;
    this.page += 1;
    this.budget = emptyBudget();
    this.session = null;
  }

  /**
   * Let go of the open message when Stop closed it, before anything is sent
   * to it. The Stop event only marks messages; this is where the turn acts
   * on it, between its own calls, so no call goes out half changed.
   */
  private closedForStop() {
    if (!this.ts || !this.closedForStopTs.has(this.ts)) return;
    this.lapse();
    this.halted = true;
  }

  /**
   * Close the current message while the turn goes on, after `chunks`. The
   * session stays processing, and the next message opens when there is more
   * to show.
   */
  private async closePage(chunks: StreamChunk[]) {
    this.closedForStop();
    if (!this.ts) return;
    const at = { channel: this.target.channel, ts: this.ts };
    if (chunks.length > 0) {
      await this.slack.call("chat.appendStream", { ...at, chunks }).catch(() => {});
    }
    try {
      await this.slack.call("chat.stopStream", { ...at, session_status: "processing" });
      this.session = "processing";
    } catch (e) {
      if (!closedBySlack(e)) throw e;
      this.lapse();
      return;
    }
    this.ts = "";
    this.rewritten = false;
    this.page += 1;
    this.budget = emptyBudget();
  }

  /** Close the current message and continue in a new one, unless Stop ended the turn. */
  private async turnPage(turn: Turn, trailer: boolean) {
    await this.closePage(trailer ? [streamTrailer()] : []);
    if (!this.halted) await this.open(turn);
  }

  /**
   * Close a message that has been open nearly as long as Slack allows. Its
   * running steps are settled first, as at any page break, so none spins on
   * a closed message.
   */
  private async rotate() {
    const settle: StreamChunk[] = Object.values(this.budget.open).map((t) => ({
      type: "task_update",
      id: t.id,
      title: t.title,
      status: "complete",
    }));
    this.log(
      `closing a streamed message after ${Math.round((this.now() - this.openedAt) / 1000)}s, before Slack's limit: the turn goes on in a new one`,
    );
    await this.closePage([...settle, streamTrailer()]);
  }

  /** Stream `chunks`. False when Stop left some of them unsent. */
  private async append(turn: Turn, chunks: StreamChunk[]): Promise<boolean> {
    const plan = streamPages(this.budget, chunks);
    for (const [i, part] of plan.pages.entries()) {
      if (i > 0) await this.turnPage(turn, true);
      if (part.length === 0) continue;
      this.closedForStop();
      if (!this.ts) {
        // After Stop, no new message opens for what is left.
        if (this.halted) return false;
        await this.open(turn);
      }
      try {
        // Each append is awaited in order, so no task finishes after the stream stops.
        await this.slack.call("chat.appendStream", {
          channel: this.target.channel,
          ts: this.ts,
          chunks: part,
        });
      } catch (e) {
        if (e instanceof SlackError && e.code === "msg_too_long") {
          // The estimate was off and the message is full: it cannot take a trailer either.
          await this.turnPage(turn, false);
        } else if (closedBySlack(e)) {
          // Slack closed the message itself. What it shows stays.
          this.lapse();
          if (this.halted) return false;
          this.log("a streamed message ran out of time in Slack, the turn goes on in a new one");
          await this.open(turn);
        } else {
          throw e;
        }
        if (!this.ts) return false;
        await this.slack.call("chat.appendStream", {
          channel: this.target.channel,
          ts: this.ts,
          chunks: part,
        });
        plan.budget = streamPages(emptyBudget(), part).budget;
      }
    }
    this.budget = plan.budget;
    return true;
  }

  /**
   * End the streamed answer with the arrow to its conversation when its last
   * line can take it. Whether it did decides where the final blocks put it.
   */
  private async link(turn: Turn): Promise<boolean> {
    const chunk = streamLink(turn, this.budget, this.copy);
    if (!chunk) return false;
    return this.append(turn, [chunk]);
  }

  private async post(blocks: Block[], text: string) {
    const posted = await this.authored<{ ts: string }>("chat.postMessage", {
      channel: this.target.channel,
      thread_ts: this.target.threadTs,
      text: text.slice(0, LIMITS.fallbackText),
      blocks,
    });
    this.ts = posted.ts;
    this.messages.push(this.ts);
  }

  private async edit(blocks: Block[], text: string) {
    await this.slack.call("chat.update", {
      channel: this.target.channel,
      ts: this.ts,
      text: text.slice(0, LIMITS.fallbackText),
      blocks,
    });
  }

  /** Streaming is not available here: carry on by posting and editing. Nothing was streamed yet. */
  private refused(e: unknown): boolean {
    if (!(e instanceof SlackError) || NO_PLACE.test(e.code)) return false;
    if (this.ts || this.messages.length > 0) return false;
    this.log(`native streaming is not available (${e.code}), posting and updating instead`);
    this.native = false;
    return true;
  }

  /**
   * Bring Slack up to a turn that is still going. A write Slack refuses does
   * not end the turn: the presenter stops writing as it goes, and `finish`
   * still ends it.
   */
  async update(turn: Turn): Promise<void> {
    this.by(turn);
    if (this.opts.outcomesOnly) return;
    if (this.opts.canDeliver && !(await this.opts.canDeliver())) return;
    if (this.closed || this.degraded) return;
    await this.sync(turn);
    this.begun = true;
    if (this.opts.quietThread) {
      if (turn.status !== "waiting") return;
      turn = threadReply(turn);
    }
    // The question's message is closed and nothing new has been said: the
    // next message opens once the run carries on.
    if (this.paused && !this.ts && turn.status === "waiting") return;
    try {
      if (this.native) {
        try {
          // Slack ends a stream 10 minutes after it opens: it is closed first.
          if (this.ts && this.aged()) await this.rotate();
          this.closedForStop();
          // After Stop, nothing more is streamed: the end is a message of its own.
          if (this.halted && !this.ts) return;
          const { chunks, rewritten } = streamUpdate(this.sent, turn, this.copy, this.budget);
          if (rewritten && this.ts) this.rewritten = true;
          // Words already in this open stream were retracted: keep settling
          // cards, but do not append new text onto the old draft.
          const out = this.rewritten ? chunks.filter((c) => c.type !== "markdown_text") : chunks;
          // A message opens with its first content, so none is ever empty.
          if (out.length > 0) await this.append(turn, out);
          this.sent = turn;
          return;
        } catch (e) {
          if (!this.refused(e)) throw e;
        }
      }
      const view = renderToSlack(
        <TurnView
          copy={this.copy}
          capabilities={this.caps}
          turn={turn}
          agentName={this.named(turn)}
        />,
      );
      const [first = []] = view.pages;
      if (first.length === 0) return;
      if (!this.ts) await this.post(first, view.text);
      else await this.edit(first, view.text);
      this.sent = turn;
    } catch (e) {
      // The rest is written once, whole, when the turn ends.
      this.degraded = true;
      this.log(`writing the turn failed, it will be posted when it ends: ${(e as Error).message}`);
    }
  }

  /**
   * The turn is waiting on a person. A streamed message cannot show buttons
   * until it is closed, so it is closed now with the question's card, and the
   * turn continues in a new message once it is answered. With no stream open,
   * the card opens a message of its own. A posted message already carries it.
   * The session is suspended, and the close says so.
   */
  async pause(turn: Turn): Promise<void> {
    this.by(turn);
    if (this.opts.canDeliver && !(await this.opts.canDeliver())) return;
    if (this.opts.quietThread) turn = threadReply(turn);
    if (this.opts.outcomesOnly) turn = bridgeOutcome(turn);
    if (this.closed || this.degraded || this.paused) return;
    await this.update(turn);
    // A posted message is edited with the whole turn, buttons included.
    if (!this.native || this.degraded) return;
    try {
      const linked = this.ts ? await this.link(turn) : false;
      const final = renderToSlack(
        <TurnView
          copy={this.copy}
          capabilities={this.caps}
          turn={turn}
          agentName={this.named(turn)}
          streamed
          linked={linked}
        />,
      );
      const [first = []] = final.pages;
      let shown = "";
      this.closedForStop();
      // With no message open, the card opens one, closed at once with its buttons.
      if (!this.ts && !this.halted) {
        try {
          await this.open(turn);
        } catch (e) {
          if (!this.refused(e)) throw e;
          // Streaming is refused here: the turn is posted whole, its card with it.
          await this.update(turn);
          return;
        }
      }
      if (this.ts) {
        try {
          await this.stopStream(lifecycle(turn).sessionStatus, { blocks: first });
          shown = this.ts;
        } catch (e) {
          if (!closedBySlack(e)) throw e;
          this.lapse();
        }
      }
      if (!shown) {
        await this.post(first, final.text);
        shown = this.ts;
      }
      this.paused = { ts: shown, turn, linked, after: this.messages.length };
      // What follows the answer opens a message of its own.
      this.ts = "";
      this.rewritten = false;
      this.page += 1;
      this.budget = emptyBudget();
    } catch (e) {
      this.degraded = true;
      this.log(
        `the question could not be shown, it will be posted when the turn ends: ${(e as Error).message}`,
      );
    }
  }

  /** Settle a question's card where it was shown, with how it was answered. */
  async settleQuestion(turn: Turn): Promise<void> {
    this.by(turn);
    if (this.opts.canDeliver && !(await this.opts.canDeliver())) return;
    if (this.opts.outcomesOnly) turn = bridgeOutcome(turn);
    const paused = this.paused;
    if (!paused) return;
    const now = new Map(turn.interrupts.map((i) => [i.id, i]));
    const shown: Turn = {
      ...paused.turn,
      interrupts: paused.turn.interrupts.map((i) => keepJudgement(i, now.get(i.id) ?? i)),
    };
    await this.redrawPaused(shown);
  }

  /**
   * Show what the approval agent said about a call on its card, once the
   * inbox has it: the run's own events do not carry it, and an approval the
   * agent handed to a person changes nothing on the run. The card keeps
   * its buttons while it waits, and the judgement stays once it settles.
   */
  async judge(question: string, judgement: Judgement): Promise<void> {
    if (this.opts.canDeliver && !(await this.opts.canDeliver())) return;
    const paused = this.paused;
    if (!paused) return;
    const shown: Turn = {
      ...paused.turn,
      interrupts: paused.turn.interrupts.map((i) =>
        i.id === question && i.type === "approval" ? { ...i, judgement } : i,
      ),
    };
    await this.redrawPaused(this.opts.outcomesOnly ? bridgeOutcome(shown) : shown);
  }

  /** Draw the card a question was shown on again, as `shown` has it, when anything changed. */
  private async redrawPaused(shown: Turn): Promise<void> {
    const paused = this.paused;
    if (!paused) return;
    if (JSON.stringify(shown.interrupts) === JSON.stringify(paused.turn.interrupts)) return;
    const view = renderToSlack(
      <TurnView
        copy={this.copy}
        capabilities={this.caps}
        turn={shown}
        agentName={this.named(shown)}
        streamed={this.native}
        linked={paused.linked}
      />,
    );
    await this.slack
      .call("chat.update", {
        channel: this.target.channel,
        ts: paused.ts,
        text: view.text.slice(0, LIMITS.fallbackText),
        blocks: view.pages[0] ?? [],
      })
      .catch((e: Error) =>
        this.log(`the answered question could not be settled in place: ${e.message}`),
      );
    this.paused = { ...paused, turn: shown };
  }

  /**
   * End the turn on Slack with its final layout, and settle the reaction and
   * the session. It always gets as far as the session: when the message being
   * written cannot take the end of the turn, the stream is closed and the
   * whole turn is posted again as a new message. When Slack closed the last
   * streamed message itself, what it shows stays and only the end follows it.
   */
  async finish(turn: Turn): Promise<Presented> {
    this.by(turn);
    if (this.opts.canDeliver && !(await this.opts.canDeliver())) return { ts: "", messages: [] };
    if (this.opts.quietThread) {
      if (turn.status === "working" || turn.status === "queued") return { ts: "", messages: [] };
      turn = threadReply(turn);
    }
    if (this.opts.outcomesOnly) {
      if (turn.status === "working" || turn.status === "queued") return { ts: "", messages: [] };
      turn = bridgeOutcome(turn);
    }
    if (this.closed) return { ts: this.ts, messages: this.messages };
    this.closed = true;
    this.closedForStop();
    // Nothing was shown after the question: the run ended while it waited.
    const waited =
      this.paused && !this.ts && this.native && this.messages.length === this.paused.after;
    if (waited && this.paused) {
      // Its card settles where it was shown.
      await this.settleQuestion(turn);
      // A step still running on the question's message stays as that message has it:
      // Slack takes nothing more there, so it is no reason to open another.
      if (streamUpdate(this.sent, turn, this.copy, this.budget).chunks.length === 0) {
        // Nothing new either: the question's message is where it stands.
        await this.sync(turn);
        return { ts: this.paused.ts, messages: this.messages };
      }
    }
    try {
      if (this.degraded) throw new Error("an earlier write failed");
      if (this.native && this.begun) {
        // Flush what was not yet appended, then stop with the final layout.
        const { chunks, rewritten } = streamUpdate(this.sent, turn, this.copy, this.budget);
        // Words Slack already has were changed: a stream cannot take that back.
        if (rewritten || this.rewritten)
          throw new Error("the answer was rewritten after it streamed");
        const sent = chunks.length === 0 || (await this.append(turn, chunks));
        // Stop left words unsent. A run that finished anyway shows its whole answer
        // again; a stopped one keeps what was streamed, as the person asked.
        const whole =
          !sent &&
          turn.status !== "stopped" &&
          chunks.some((c) => c.type === "markdown_text" && c.text.trim() !== "");
        const linked = this.ts ? await this.link(turn) : false;
        const title = streamStopTitle(turn);
        // A question shown in its own message is not shown again under the answer.
        const shown =
          waited && this.paused
            ? {
                ...turn,
                interrupts: turn.interrupts.filter(
                  (i) => !this.paused?.turn.interrupts.some((p) => p.id === i.id),
                ),
              }
            : turn;
        const final = renderToSlack(
          <TurnView
            copy={this.copy}
            capabilities={this.caps}
            turn={shown}
            agentName={this.named(turn)}
            streamed={!whole}
            linked={linked}
          />,
        );
        const [first = [], ...rest] = final.pages;
        // A run still working (a quiet one) has no end to show yet: its session stays
        // processing, and its end is posted when it comes.
        const ending = turn.status !== "working" && turn.status !== "queued";
        this.closedForStop();
        // The end opens a message of its own when none is open, and is closed at once,
        // so an answer looks the same however quickly it came. Not after Stop: a new
        // stream would show the session working again.
        if (!this.ts && !this.halted && ending && first.length > 0) await this.open(turn);
        if (this.ts) {
          try {
            // A run still working (a quiet one) keeps its session processing, and Stop with it.
            await this.stopStream(lifecycle(turn).sessionStatus, {
              ...(title ? { chunks: [{ type: "plan_update", title }] } : {}),
              blocks: first,
            });
            this.landed = true;
          } catch (e) {
            if (!closedBySlack(e)) throw e;
            this.lapse();
          }
        }
        // Slack closed the message: what it shows stays, and the end is a message of its own.
        if (!this.landed && ending && first.length > 0) {
          await this.post(first, final.text);
          this.landed = true;
        }
        if (this.landed) await this.overflow(rest, final.text, final.pages.length);
        for (const w of final.warnings) this.log(`render warning: ${w}`);
      } else {
        // Posted and edited, or never shown working (a refusal): the message carries the whole turn.
        const final = renderToSlack(
          <TurnView
            copy={this.copy}
            capabilities={this.caps}
            turn={turn}
            agentName={this.named(turn)}
          />,
        );
        const [first = [], ...rest] = final.pages;
        if (!this.ts) await this.post(first, final.text);
        else await this.edit(first, final.text);
        await this.overflow(rest, final.text, final.pages.length);
        for (const w of final.warnings) this.log(`render warning: ${w}`);
      }
    } catch (e) {
      this.log(`ending the turn as streamed failed: ${(e as Error).message}`);
      const final = renderToSlack(
        <TurnView
          copy={this.copy}
          capabilities={this.caps}
          turn={turn}
          agentName={this.named(turn)}
        />,
      );
      const [first = [], ...rest] = final.pages;
      // The streamed message is closed with the whole turn as its final layout, so the
      // answer and its controls stay in one message.
      let closed = false;
      if (this.native && this.ts && !this.landed) {
        closed = await this.stopStream(lifecycle(turn).sessionStatus, { blocks: first }).then(
          () => true,
          () => false,
        );
        if (!closed) {
          // A bare close, which any open stream takes. It leaves the session active, so it is set again below.
          await this.slack
            .call("chat.stopStream", { channel: this.target.channel, ts: this.ts })
            .catch(() => {});
          this.session = null;
        }
      }
      try {
        // Only a message that could not take the turn at all is followed by a new one.
        if (!closed && !this.landed) await this.post(first, final.text);
        await this.overflow(rest, final.text, final.pages.length);
      } catch (again) {
        this.log(`the turn could not be posted: ${(again as Error).message}`);
      }
    }
    // Reactions and the session status are each tried, whatever happened above.
    await this.sync(turn);
    return { ts: this.ts, messages: this.messages };
  }

  /**
   * A person pressed Stop, and Slack closed the streamed messages it names.
   * Nothing more is appended to them, and no new message opens for the rest
   * of the turn: its end is posted as a message of its own, under what was
   * streamed.
   */
  stoppedInSlack(streams: readonly string[]): void {
    const mine = streams.filter((ts) => this.messages.includes(ts));
    if (mine.length === 0) return;
    for (const ts of mine) this.closedForStopTs.add(ts);
    this.halted = true;
  }

  /**
   * The end of a turn whose message was already closed while it was still
   * working: the whole turn is posted as a new message in the thread, and the
   * reaction and the session settle.
   */
  async conclude(turn: Turn): Promise<void> {
    this.by(turn);
    if (this.opts.canDeliver && !(await this.opts.canDeliver())) return;
    if (this.opts.quietThread) turn = threadReply(turn);
    if (this.opts.outcomesOnly) turn = bridgeOutcome(turn);
    const final = renderToSlack(
      <TurnView
        copy={this.copy}
        capabilities={this.caps}
        turn={turn}
        agentName={this.named(turn)}
      />,
    );
    try {
      const [first = [], ...rest] = final.pages;
      await this.post(first, final.text);
      await this.overflow(rest, final.text, final.pages.length);
    } catch (e) {
      this.log(`the end of the turn could not be posted: ${(e as Error).message}`);
    }
    await this.sync(turn);
  }

  /** Final blocks that outgrew one message follow it. Each needs its own fallback text. */
  private async overflow(rest: Block[][], text: string, total: number) {
    for (const [i, blocks] of rest.entries()) {
      // humagen: needs a fallback-text helper for continued pages, such as copy.continued(page, of, text).
      await this.post(blocks, `(${i + 2}/${total}) ${text}`);
    }
  }
}
