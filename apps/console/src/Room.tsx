import { answerOfAction, batchOfAction, answers as isAnswer } from "@humagen/adapter/question";
import { defaultCopy } from "@humagen/components";
import {
  ActionId,
  foldHumanActivity,
  humanActivity,
  postWithHumanActivity,
  type QueuedMessage,
  splitHumanActivity,
  type UiAction,
} from "@humagen/core";
import {
  AudioLinesIcon,
  BellIcon,
  BringBackIcon,
  DownloadIcon,
  GitHubRefKindsContext,
  githubRefKinds,
  WebSurface,
} from "@humagen/renderweb";
import {
  AgentMessage,
  AgentNameContext,
  FailureHostContext,
  FileLinkContext,
  type FileLinks,
  MessageActionRow,
  messageActionButton,
  type RetryCall,
  RetryCallContext,
  type RetryCalls,
  railEntry,
  Thread as ThreadList,
  type TurnRailEntry,
  useQueue,
} from "@humagen/web";
import { Fragment, type ReactNode, useContext, useEffect, useMemo, useRef, useState } from "react";
import {
  ActiveRuns,
  type ReportRetry,
  useActiveRunRetries,
  useReportRetry,
} from "./ActiveRuns.tsx";
import { type ApprovalMode, ApprovalToggle, approvalPane } from "./ApprovalToggle.tsx";
import { AttachedDocument, messageAttachmentPath, opensAsDocument } from "./AttachedDocument.tsx";
import { actedFor, citationOf, type Run, tryOf, turnOf } from "./adapter.ts";
import { besideItsTurn, placeAlerts, turnKey } from "./alertPlacement.ts";
import { useAnswered, withAnswered } from "./answered.ts";
import {
  ApiError,
  api,
  type BackgroundTask,
  type Channel,
  call,
  coworking,
  type ProjectView,
  type Revision,
  type Thread,
  type ThreadAnnouncement,
  type ThreadAnswers,
  type ThreadAsk,
  type ThreadMention,
  type ThreadMessage,
  type ThreadPage,
  type ThreadPosted,
  type ThreadSummary,
  type ThreadTurn,
} from "./api.ts";
import { askedOf, asksOf, copyFor, type Refusal, stillAsks } from "./asks.ts";
import { answersLine } from "./availability.ts";
import {
  bangCommand,
  CommandMessage,
  commandHint,
  commandHold,
  commandsHere,
} from "./BangCommand.tsx";
import { agentShown, brandShown, workspaceCoordinator } from "./branding.ts";
import { Composer, type ComposerSeed } from "./Composer.tsx";
import { ComposerFooter } from "./ComposerFooter.tsx";
import { type ConversationForkActions, ConversationForkPanels } from "./ConversationForkPanels.tsx";
import { ConversationInfo, ConversationPage } from "./ConversationShell.tsx";
import { Reference } from "./cards.tsx";
import { type Completion, useCompletion } from "./completion.ts";
import { deriveTitle } from "./conversationList.ts";
import { Deliverables, revisionPrompt } from "./Deliverables.tsx";
import { useDockArrival } from "./dockArrival.ts";
import { retryChains, retryRight, useEarlierTries, useFailureCard } from "./FailureCard.tsx";
import { useFailureFix } from "./FailureFix.tsx";
import { ForkContext, ImportContext } from "./ForkConversation.tsx";
import { GitHubTab, reviewView } from "./GitHubTab.tsx";
import { HumanActivityList, HumanActivityNote } from "./humanActivity.tsx";
import { itemActions } from "./itemActions.tsx";
import { MessageReactions, useMessageReactions } from "./MessageReactions.tsx";
import { AnswerRefs, CallThreads } from "./MessageRefs.tsx";
import { MessageTime } from "./MessageTime.tsx";
import { useSeenBefore } from "./marks.ts";
import { NewSinceRule, useNewSince } from "./newSince.tsx";
import { OutcomeActions } from "./OutcomeActions.tsx";
import { PaneRadioRow } from "./PaneMenu.tsx";
import { PersonMark } from "./PersonMark.tsx";
import { mentionPicks, PlusMenu } from "./Plus.tsx";
import { LiveVoiceView } from "./pages.ts";
import { activeKey, openPane, parseTab } from "./pane.ts";
import { PrivateWork } from "./privateWork.tsx";
import { ConversationActivity, ResponseActivityPanel } from "./ResponseActivity.tsx";
import { RunFeedbackHost } from "./RunFeedback.tsx";
import { RunSteps } from "./RunSteps.tsx";
import { useRunStop } from "./RunStop.tsx";
import { useOnView, useRunTurn } from "./Runs.tsx";
import { traceSource } from "./responseSource.ts";
import { pullReview } from "./review-pins.ts";
import { followRoom } from "./roomFollow.ts";
import {
  type ConversationPanel,
  type ConversationView,
  href,
  type WorkbenchTabId,
} from "./route.ts";
import { SessionActions } from "./SessionActions.tsx";
import {
  duplicatesInlineDecision,
  foldsIntoFailure,
  jumpToOpenAlert,
  openLines,
  SessionAlerts,
  type SessionAttention,
  useAlertRoots,
  useSessionAlerts,
} from "./SessionAlerts.tsx";
import { SessionDetailsProvider } from "./SessionDetails.tsx";
import { sessionFiles, sessionProgress } from "./SessionPanel.tsx";
import { OriginButton, referenceOfPlace, SessionPlace, usePlace } from "./SessionPlace.tsx";
import { SessionUsageButton } from "./SessionUsage.tsx";
import { type SessionView, SessionViews } from "./SessionViews.tsx";
import { ShareDialog } from "./Share.tsx";
import { offersSideThread } from "./SideThread.tsx";
import { sessionPage } from "./sessionAdapter.ts";
import { type Alert, openAlert } from "./sessionCenter.ts";
import { useSessionOptions } from "./sessionOptions.ts";
import { useSessionStops } from "./sessionStops.tsx";
import { useItemStops, useSessionBackground, useSessionStop } from "./stops.tsx";
import { topicsOf } from "./topics.ts";
import { mergeTurns } from "./turns.ts";
import {
  AgentMark,
  AgentTint,
  ago,
  answeredAt,
  button,
  Checkpoint,
  Empty,
  field,
  isWorking,
  Label,
  Mentioned,
  Page,
  Presence,
  Problem,
  primary,
  textAction,
} from "./ui.tsx";
import { useLiveVoice } from "./useLiveVoice.ts";
import { useVoiceNotes } from "./useVoiceNotes.ts";
import {
  HandoffEvent,
  type HandoffState,
  SessionHandoff,
  unansweredLine,
  WhoAnswersEvent,
} from "./WhoAnswers.tsx";
import { SessionWorkbench } from "./Workbench.tsx";
import { BrowserCard } from "./WorkbenchBrowserCard.tsx";
import { Workspace } from "./Workspace.tsx";
import { openBench, WorkbenchOpen } from "./workbench.ts";

/**
 * Conversations, channels and shared threads: where people and agents work
 * together in a project. A person's message is posted as them and starts no
 * run of its own: an agent runs when the message tags it (`@name` or
 * `$skill`), or, when it tags none, when the agent decides to join.
 */

const words = defaultCopy.threads;

/**
 * Whether the reader posts in a project, as the server holds them to it: a
 * member or an owner of it. A viewer reads its threads and answers only what
 * they were asked, from the inbox. The workspace asks nothing more than
 * starting runs, and a project whose role is not known here is the
 * server's to decide.
 */
/**
 * The wave down a thread's left edge: a tick per message and per answer, as
 * long as what it says. A message previews its own words; an answer, its
 * first line, or what was asked when it has none yet.
 */
export function waveOf(turns: ThreadTurn[]): TurnRailEntry[] {
  return turns.flatMap((t): TurnRailEntry[] => {
    if (t.message) {
      const text = splitHumanActivity(t.message.text).text.replace(/\s+/g, " ").trim();
      return [
        {
          id: t.message.id,
          agent: t.message.name || t.message.by,
          kind: "person",
          preview: text,
          status: "done",
          weight: text.length + 40,
          at: t.message.at,
        },
      ];
    }
    if (t.run) {
      const entry = railEntry(turnOf(t.run), t.run.created_at);
      return [{ ...entry, preview: entry.preview || t.run.text.replace(/\s+/g, " ").trim() }];
    }
    return [];
  });
}

export function postsIn(projects: ProjectView[], name: string): boolean {
  if (name === "") return true;
  const role = projects.find((p) => p.name === name)?.access?.role;
  return role === undefined || role === "member" || role === "owner";
}

/** The title of a project, as a thread's meta line names it. */
function projectTitle(
  projects: ProjectView[],
  name: string,
  workspace: string,
  personalProject?: string,
): string {
  if (name === "") return workspace || defaultCopy.projects.workspace;
  const p = projects.find((x) => x.name === name);
  return p?.title || (name === personalProject ? defaultCopy.projects.personalTitle : name);
}

/** Who answers an untagged message in a channel, as its row in a list says it. */
function answersShort(a: ThreadAnswers | undefined): string {
  return answersLine(a?.agent || undefined);
}

/**
 * A refused tag as the message wrote it: `$review`, `@sme:billing`, or an
 * item of a mention kind with its kind (`@role:finance`, `@team:finance`),
 * read from the message's own words where they name it.
 */
function written(r: ThreadMention, text: string): string {
  if (r.kind === "sme") return `@sme${r.name ? `:${r.name}` : ""}`;
  if (r.kind === "skill") return text.includes(`$${r.name}`) ? `$${r.name}` : `@skill:${r.name}`;
  if (r.kind === "role" || r.kind === "person") {
    const esc = r.name.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
    const kind = new RegExp(`@([a-z][a-z0-9-]{0,31}):${esc}(?![A-Za-z0-9._-])`).exec(text)?.[1];
    if (kind) return `@${kind}:${r.name}`;
    if (r.kind === "role") return `@role:${r.name}`;
  }
  return `@${r.name}`;
}

/**
 * What a posted message did, in one line: who it was sent to, why a tag
 * started nothing, and why the conversation's selected agents did not all
 * answer. A message that tags nobody, where nothing is selected, is just
 * posted, so it says nothing: nobody was meant to answer it.
 */
export function postedLine(p: ThreadPosted): string {
  const parts: string[] = [];
  if (p.notified.length > 0) parts.push(words.notified(p.notified));
  for (const r of p.refused)
    parts.push(words.refused(written(r, p.message?.text ?? ""), r.refused ?? ""));
  if (p.rule === "routed" && p.reason) parts.push(p.reason);
  return parts.join(" ");
}

/**
 * The chat bar of a conversation or a channel: the box, with completion of
 * `@` and `$`, and once a message is posted, what it did. Nothing under it
 * says who answers: nobody does until a message tags an agent.
 */
function RoomComposer({
  thread,
  relay,
  hasMessages = false,
  queuePlace,
  placeholder,
  tags,
  autoFocus,
  seed,
  plus,
  onDraft,
  onPost,
  runs = [],
  sessionRuns = [],
  background = [],
  onBackgroundChanged,
  footer,
  sessionAgents,
  commands,
  liveVoiceEnabled,
}: {
  /**
   * Whether a "!" message may run its command here: null when it may, else
   * why not. Left out, "!" is plain text.
   */
  commands?: string | null;
  liveVoiceEnabled?: boolean;
  runs?: Run[];
  /** Every run in the session, whoever asked for it: the composer's Stop stops them all. */
  sessionRuns?: Run[];
  /** The reader's background work started from this session, which Stop also ends. */
  background?: BackgroundTask[];
  onBackgroundChanged?: () => void;
  /** The row under the box. */
  footer?: ReactNode;
  sessionAgents?: string[];
  thread?: string;
  relay?: { destination: NonNullable<Thread["surface"]>; label: string; url: string };
  hasMessages?: boolean;
  placeholder: string;
  tags: Completion;
  autoFocus?: boolean;
  seed?: ComposerSeed;
  /** Called as the text changes, so the + menu shows the agents it mentions. */
  onDraft?: (text: string) => void;
  plus?: Parameters<typeof Composer>[0]["plus"];
  /** Where the conversation shows the messages that wait (Composer's queuePlace). */
  queuePlace?: HTMLElement | null;
  onPost: (
    text: string,
    pick?: QueuedMessage["pick"],
    uploads?: QueuedMessage["uploads"],
    command?: boolean,
    mirror?: { destination: NonNullable<Thread["surface"]>; text: string; key: string },
  ) => Promise<ThreadPosted>;
}) {
  const [problem, setProblem] = useState<string | null>(null);
  type Copy = { destination: NonNullable<Thread["surface"]>; text: string; key: string };
  type Failure = { room: string; mid: string; copy: Copy; status: string };
  const [failures, setFailures] = useState<Failure[]>([]);
  const track = async (room: string, mid: string, copy: Copy, initial?: string, retry = false) => {
    const path = "/api/v1/sessions/" + encodeURIComponent(room);
    let status = initial;
    try {
      if (retry)
        status = (
          await call<{ delivery?: string }>("POST", path + "/messages", {
            text: copy.text,
            relay: { ...copy, retry: mid },
          })
        ).delivery;
      for (let i = 0; status === "pending" && i < 8; i++) {
        await new Promise((resolve) => setTimeout(resolve, Math.min(400 * 2 ** i, 4000)));
        status = (
          await call<{ delivery?: string }>(
            "GET",
            path + "?summary=true&delivery=" + encodeURIComponent(mid),
          )
        ).delivery;
      }
    } catch {
      status = "unconfirmed";
    }
    setFailures((previous) => {
      const next = previous.filter((f) => f.room !== room || f.mid !== mid);
      if (status !== "sent") next.push({ room, mid, copy, status: status ?? "unconfirmed" });
      return next;
    });
  };
  const [waiting, setWaiting] = useState<string[]>([]);
  const waitingNow = useRef<string[]>([]);
  // What is typed so far, for the room it leaves what the person did by hand.
  const [draft, setDraft] = useState("");
  // People's messages never wait for an agent: each is posted as it is sent.
  const voice = useVoiceNotes();
  const [talking, setTalking] = useState<{ fallback?: () => void }>();
  const session = useSessionStop({
    session: thread,
    runs: sessionRuns,
    background,
    onBackgroundChanged,
  });
  const stopAll = session.stopAll;
  const [reviewed, setReviewed] = useState<readonly string[]>([]);
  const queue = useQueue({
    takeActivity: (text) => {
      if (!thread || !reviewed.length || (commands !== undefined && bangCommand(text) !== null))
        return;
      setReviewed([]);
      const { included, bare } = foldHumanActivity(
        text,
        humanActivity.list(thread).filter((r) => reviewed.includes(r.id)),
      );
      return { included, bare };
    },
    onStart: (m) => {
      setProblem(null);

      // A "!" message runs its command and starts no run. Where none may
      // run, it is not sent to the agent: it waits in the box, saying why.
      const command = commands !== undefined && bangCommand(m.text) !== null;
      if (command && commands) {
        setProblem(commands);
        queue.reject();
        return;
      }
      // A relay carries only the text the person wrote.
      const mirror =
        relay && m.text.trim() && !command
          ? { destination: relay.destination, text: m.text, key: m.id }
          : undefined;
      const post = (text: string) => onPost(text, m.pick, m.uploads, undefined, mirror);
      (command
        ? onPost(m.text, undefined, undefined, true)
        : thread
          ? postWithHumanActivity(thread, m.text, post, humanActivity, m.activity)
          : post(m.text)
      )
        .then((p) => {
          if (mirror && thread) void track(thread, p.message.id, mirror, p.originDelivery);
          setProblem(postedLine(p) || null);
          const ids = p.runs.filter((run) => isWorking(run.status)).map((run) => run.id);
          waitingNow.current = ids;
          setWaiting(ids);
          if (!ids.length) queue.turnEnded("done");
        })
        .catch((e) => {
          setProblem(e instanceof ApiError ? e.message : words.failed.post);
          queue.reject();
        });
    },
    // Stop and a message sent now stop everything in the session, not
    // only the reply to this person's last message.
    onInterrupt: () => {
      if (thread) void stopAll();
      else
        void Promise.all(waitingNow.current.map((id) => api.stopRun(id))).catch((error) =>
          setProblem(error instanceof Error ? error.message : "Stop failed."),
        );
    },
  });
  useEffect(() => {
    if (waiting.length) {
      const current = waiting.map((id) => runs.find((run) => run.id === id));
      if (current.every((run) => run && !isWorking(run.status))) {
        waitingNow.current = [];
        setWaiting([]);
        queue.turnEnded(
          current.some((run) => run?.status === "failed")
            ? "failed"
            : current.some((run) => run?.status === "stopped")
              ? "stopped"
              : "done",
        );
      }
    } else if (!queue.running) {
      const active = runs.filter((run) => isWorking(run.status));
      if (active.length) {
        waitingNow.current = active.map((run) => run.id);
        setWaiting(waitingNow.current);
        queue.adopt(active[0]?.text || "Agent reply");
      }
    }
  }, [runs, waiting, queue.running, queue.adopt, queue.turnEnded]);
  return (
    <div className="flex flex-col gap-2">
      <Problem message={problem ?? session.problem} />
      {thread && (
        <HumanActivityList
          conversation={thread}
          draft={draft}
          reviewed={reviewed}
          onReview={setReviewed}
        />
      )}
      {relay &&
        failures
          .filter((f) => f.room === thread)
          .map((f) => (
            <p
              key={f.mid}
              role="status"
              className="px-2 text-aui-sm text-aui-muted [overflow-wrap:anywhere]"
            >
              {f.status === "connect"
                ? words.relay.connect
                : f.status === "blocked"
                  ? words.relay.blocked
                  : words.relay.uncertain}
              <a className="underline" href={relay.url} target="_blank" rel="noreferrer">
                {relay.label}
              </a>
              {(f.status === "blocked" || f.status === "connect") && (
                <>
                  {" · "}
                  <button
                    type="button"
                    className={textAction}
                    onClick={() => {
                      setFailures((old) => old.filter((x) => x !== f));
                      void track(f.room, f.mid, f.copy, undefined, true);
                    }}
                  >
                    {words.relay.retry}
                  </button>
                </>
              )}
            </p>
          ))}
      <Composer
        hasMessages={hasMessages}
        placeholder={placeholder}
        queue={queue}
        queuePlace={queuePlace}
        autoFocus={autoFocus}
        seed={seed}
        onDraft={(text) => {
          setDraft(text);
          onDraft?.(text);
        }}
        draftKey={thread}
        tags={tags}
        sessionAgents={sessionAgents}
        plus={plus}
        voice={voice}
        onLiveVoice={
          thread && liveVoiceEnabled ? (fallback) => setTalking({ fallback }) : undefined
        }
        footer={footer}
        note={commands !== undefined && commandHint(draft, commands)}
        hold={(text, files) => commandHold(text, files, commands)}
        stopAll={
          thread
            ? { busy: session.busy, pending: session.pending, onStop: () => void stopAll() }
            : undefined
        }
      />
      {talking && thread && liveVoiceEnabled && (
        <LiveVoiceView
          session={thread}
          agent={sessionRuns.at(-1)?.agent ?? tags.defaultAgent}
          live={liveVoiceEnabled}
          onFallback={talking.fallback}
          onEnd={() => setTalking(undefined)}
        />
      )}
    </div>
  );
}

/**
 * What a message posted while an agent worked did to that work, in a few
 * words: queued until it ran, replacing the answer, or stopping it with its
 * reason. A queued message that has run says nothing more.
 */
export function followupNote(m: ThreadMessage): string {
  const f = m.followup;
  if (!f) return "";
  if (f.outcome === "stop") return words.followup.stopped(f.reason);
  if (f.outcome === "replace") return words.followup.replaced;
  return f.handled ? "" : words.followup.queued;
}

/**
 * A person's message: who posted it, when, and what it says. The reader's own
 * sit on the right as a compact bubble with no mark, as in any chat; everyone
 * else's sit on the left under their mark and name. A message that follows
 * one from the same person leaves the mark and name out, but still says what
 * it did to work going on (followupNote).
 */
function MessageView({
  m,
  focused,
  mine = false,
  continued = false,
  origin,
  refs,
  actions,
}: {
  m: ThreadMessage;
  focused: boolean;
  /** Its references, as chips under it: the root message's origin. */
  refs?: ReactNode;
  origin?: "slack" | "github";
  /** Posted by the reader. */
  mine?: boolean;
  /** Follows a message from the same person. */
  continued?: boolean;
  actions?: ReactNode;
}) {
  const command = m.command;
  if (command) return <CommandMessage m={{ ...m, command }} mine={mine} focused={focused} />;
  if (m.handoff)
    return <HandoffEvent id={m.id} who={m.name || m.by} from={m.handoff.from} to={m.handoff.to} />;
  if (m.who_answers)
    return (
      <WhoAnswersEvent
        id={m.id}
        who={m.name || m.by}
        from={m.who_answers.from}
        to={m.who_answers.to}
      />
    );
  const unanswered = unansweredLine(m);
  const who = m.name || m.by;
  const followup = followupNote(m);
  // What the person did by hand before sending is drawn closed, apart from their words.
  const { text: said, activity } = splitHumanActivity(m.text);
  const byHand = activity ? <HumanActivityNote activity={activity} mine={mine} /> : null;
  // A text file opens as a document; other retained files download directly.
  const uploads = m.attachments?.length ? (
    <ul
      className={`flex max-w-full flex-wrap gap-1 ${mine ? "justify-end" : ""}`}
      aria-label={defaultCopy.details.used.uploads}
    >
      {m.attachments.map((file, index) => {
        const downloadable = file.digest && !file.unread;
        return (
          // biome-ignore lint/suspicious/noArrayIndexKey: A retained message's files are immutable and may share both name and bytes.
          <li key={index} className="min-w-0 max-w-full">
            {!file.unread && opensAsDocument(file) ? (
              <AttachedDocument session={m.thread} message={m.id} index={index} file={file} />
            ) : (
              <Reference
                kind="file"
                label={file.name || file.alt || file.media_type}
                mark={downloadable ? <DownloadIcon size={12} aria-hidden /> : undefined}
                title={
                  downloadable
                    ? defaultCopy.attachedDocument.download
                    : file.unread || file.media_type
                }
                href={
                  downloadable
                    ? `${messageAttachmentPath(m.thread, m.id, index)}/content`
                    : undefined
                }
                download={downloadable ? "" : undefined}
              />
            )}
          </li>
        );
      })}
    </ul>
  ) : null;
  const notes = (
    <>
      {origin && <span>{origin === "slack" ? words.fromSlack : words.fromGitHub}</span>}
      {m.from_session && (
        <a
          data-from-session=""
          href={href({ page: "conversation", id: m.from_session.session })}
          className="underline-offset-2 hover:underline"
        >
          {words.fromSession(m.from_session.agent)}
        </a>
      )}
      {m.answers && <span>{words.answered}</span>}
      {followup && <span data-followup={m.followup?.outcome}>{followup}</span>}
      {unanswered && <span data-unanswered="">{unanswered}</span>}
    </>
  );
  const row = (
    <MessageActionRow text={m.text} copyLabel={defaultCopy.conversation.copyMessage}>
      {actions}
    </MessageActionRow>
  );
  if (mine)
    return (
      <article
        id={`message-${m.id}`}
        data-turn-id={m.id}
        data-side="mine"
        aria-label={`Message from ${who}`}
        tabIndex={-1}
        className={`group/message flex flex-col items-end gap-0.5 rounded-aui ${continued ? "-mt-2" : ""} ${focused ? "outline-2 outline-offset-4 outline-aui-accent" : ""}`}
      >
        <p className="humagen-said max-w-[85%] whitespace-pre-wrap break-words rounded-aui-lg px-3.5 py-2 text-base text-aui-fg sm:max-w-[70%]">
          <Mentioned text={said} />
        </p>
        {byHand}
        {uploads}
        {/* Its actions are always there, against the right edge where the message is.
            Only its time shows on hover, at the row's far (left) end, so nothing
            between two actions comes or goes. */}
        <div className="flex max-w-full flex-wrap items-center justify-end gap-x-2">
          <p className="flex flex-wrap items-baseline justify-end gap-x-2 text-aui-2xs text-aui-muted">
            <span className="opacity-0 transition-opacity group-hover/message:opacity-100 group-focus-within/message:opacity-100 motion-reduce:transition-none pointer-coarse:opacity-100">
              <MessageTime at={m.at} />
            </span>
            {notes}
          </p>
          {row}
        </div>
        {refs && <div className="flex justify-end">{refs}</div>}
      </article>
    );
  return (
    <article
      id={`message-${m.id}`}
      data-turn-id={m.id}
      data-side="theirs"
      aria-label={`Message from ${who}`}
      // A tap focuses the message, which shows its actions (theme.css).
      tabIndex={-1}
      className={`group/message flex gap-3 rounded-aui ${continued ? "-mt-2" : ""} ${focused ? "outline-2 outline-offset-4 outline-aui-accent" : ""}`}
    >
      {continued ? <span aria-hidden className="w-7 shrink-0" /> : <PersonMark name={who} />}
      <div className="min-w-0 flex-1">
        {!continued ? (
          <p className="flex flex-wrap items-baseline gap-x-2 text-aui-xs text-aui-muted">
            <span className="font-medium text-aui-fg">{who}</span>
            <MessageTime at={m.at} />
            {notes}
          </p>
        ) : (
          (followup || unanswered || m.from_session) && (
            <p className="flex flex-wrap items-baseline gap-x-2 text-aui-xs text-aui-muted">
              {notes}
            </p>
          )
        )}
        <p className="whitespace-pre-wrap text-base text-aui-fg">
          <Mentioned
            text={said}
            skills={m.mentions.filter((t) => t.kind === "skill" && !t.refused).map((t) => t.name)}
          />
        </p>
        {byHand}
        {uploads}
        {refs}
        {row}
      </div>
    </article>
  );
}

/**
 * The announcement a thread was started from, ahead of its first message:
 * from the person who posted it, the agent a schedule ran, or humagen itself
 * for a release's notes, never from whoever replied. A withdrawn one says
 * only that. Humagen needs no mark, as in the inbox, so its column stays empty.
 */
/** Identifies messages posted by Humagen. */
const PRODUCT_SENDERS = ["humagen"];

function AnnouncementView({ a }: { a: ThreadAnnouncement }) {
  // A release's notes are from the product, using its system identity.
  const who =
    a.kind === "person"
      ? a.name || a.by
      : a.kind === "system" && PRODUCT_SENDERS.includes(a.by)
        ? defaultCopy.product
        : a.by;
  return (
    <article aria-label={`${defaultCopy.template.announcement} from ${who}`} className="flex gap-3">
      {a.kind === "agent" ? (
        <AgentMark name={a.by} size={28} />
      ) : a.kind === "person" ? (
        <PersonMark name={who} />
      ) : (
        <span aria-hidden className="w-7 shrink-0" />
      )}
      <div className="min-w-0 flex-1">
        <p className="flex flex-wrap items-baseline gap-x-2 text-aui-xs text-aui-muted">
          <span className="font-medium text-aui-fg">{who}</span>
          <span>{defaultCopy.template.announcement}</span>
          <MessageTime at={a.at} />
        </p>
        {a.withdrawn ? (
          <p className="text-aui-sm text-aui-muted">{defaultCopy.announcements.seedWithdrawn}</p>
        ) : (
          <>
            <p className="text-aui-sm font-medium text-aui-fg">{a.subject}</p>
            <p className="whitespace-pre-wrap text-base text-aui-fg">{a.text}</p>
          </>
        )}
      </div>
    </article>
  );
}

/**
 * An agent's turn: what it answered, as the conversation view shows it. A
 * question it waits on is offered to the reader only when it is theirs
 * (ask), and an answer the platform refused says why under it, where it was
 * given.
 */
function AnswerView({
  run: originalRun,
  reportRetry,
  me,
  ask,
  refused,
  onAsk,
  onRedirect,
  actions,
  canStop = false,
  focused = false,
  background = [],
  onBackgroundChanged,
  failureAlerts = [],
  attention,
  canWriteAlerts = false,
  canRun = false,
  earlier = [],
  projectTitle: inProject,
  onChanged = () => {},
}: {
  run: Run;
  reportRetry: ReportRetry;
  /** The alerts this answer's failure opened, said in its callout, with Mark Alert Done in its menu. */
  failureAlerts?: Alert[];
  attention?: SessionAttention;
  canWriteAlerts?: boolean;
  /** The reader may start runs: Retry on a turn that acted for nobody. */
  canRun?: boolean;
  /** Failed runs this one asks again, oldest first: their tries come before its own. */
  earlier?: Run[];
  projectTitle?: string;
  onChanged?: () => void;
  canStop?: boolean;
  focused?: boolean;
  /** The reader's background work from this session, which a step's own Stop ends. */
  background?: BackgroundTask[];
  onBackgroundChanged?: () => void;
  me: string;
  live: boolean;
  ask?: ThreadAsk[];
  refused?: Refusal;
  onAsk?: () => void;
  onRedirect?: () => void;
  actions?: ReactNode;
}) {
  const { run, stop } = useRunStop(originalRun, canStop);
  // What a run of someone else's needed, and asking its calls again, are theirs:
  // another reader sees neither the Connect card nor Retry on it.
  const ownsRun = !!me && actedFor(originalRun) === me;
  const retryCalls = useContext(RetryCallContext);
  const itemStops = useItemStops({
    run,
    allowed: canStop,
    background,
    onBackgroundChanged,
    agentStop: stop ? { onStop: stop.onStop, pending: !!stop.pending } : undefined,
  });
  // An answer's journal is read when the answer comes on view.
  const { at, seen } = useOnView<HTMLElement>();
  const turn = useRunTurn(run, seen);
  const answered = useAnswered(run.id);
  // The entry agent answers under the workspace's name; its mark is drawn from that name.
  const name = brandShown(run.agent);
  const drawn = useMemo(() => {
    const read = withAnswered(turn ?? turnOf(run), answered.recorded);
    const base = read.agent.name === name ? read : { ...read, agent: { ...read.agent, name } };
    return run.citations !== undefined
      ? { ...base, citations: run.citations.map(citationOf) }
      : base;
  }, [turn, run, name, answered]);
  const earlierTries = useEarlierTries(earlier);
  const shown = useMemo(() => {
    const asked = askedOf(drawn, ask);
    // A run that asks failed ones again counts their tries first, so the
    // failure is one callout that grows, and a retry that works says how
    // many tries failed before it. Each run writes its own answer afresh.
    if (!earlier.length) return asked;
    // Until the failed runs' journals are read, no count is said rather than a wrong one.
    if (!earlierTries) return { ...asked, tries: undefined, triesAllowed: undefined };
    // A failed run whose journal is not read yet is still a try.
    const own = asked.tries?.length
      ? asked.tries
      : run.status === "failed"
        ? [tryOf(1, run.updated_at, run.error)]
        : [];
    const tries = [...earlierTries.tries, ...own].map((t, i) => ({ ...t, attempt: i + 1 }));
    // The person's Retry gave the turn a budget of its own: the tries already
    // made, then this run's. "Retrying · 6 of 10" names the try of the turn.
    // Where a failed run's journal no longer held its tries, how many it made
    // is not known, and no budget is said rather than a wrong one.
    const triesAllowed =
      earlierTries.counted && asked.triesAllowed
        ? earlierTries.tries.length + asked.triesAllowed
        : undefined;
    return { ...asked, tries, triesAllowed };
  }, [drawn, ask, earlier.length, earlierTries, run]);
  useReportRetry(shown, reportRetry);
  // What fixes the failure, for a reader who may do it: beside Retry.
  const fix = useFailureFix(shown.failure, run.agent);
  const card = useFailureCard({
    run,
    me,
    canRun,
    alerts: failureAlerts,
    attention,
    canWriteAlerts,
    fix,
    projectTitle: inProject,
    onChanged,
  });
  return (
    <article
      ref={at}
      id={`turn-${run.id}`}
      data-turn-id={run.id}
      className={`flex flex-col gap-2 ${focused ? "rounded-aui outline-2 outline-offset-4 outline-aui-accent" : ""}`}
      aria-label={words.answeredBy(agentShown(run.agent))}
    >
      {/* A run from before threads carries what was asked; one that answers a message does not repeat it. */}
      {!run.message && (
        <p className="humagen-said max-w-[80%] self-end whitespace-pre-wrap rounded-aui-lg px-3.5 py-2 text-base text-aui-fg">
          <Mentioned text={run.text} />
        </p>
      )}
      {/* The answer names its agent, so where a message was routed is not said again. Why an agent joined is. */}
      {run.picked && <Checkpoint agent={run.agent}>{run.picked}</Checkpoint>}
      <AgentTint name={run.agent}>
        <RunFeedbackHost turn={shown}>
          {(rated) => (
            <RetryCallContext.Provider value={ownsRun ? retryCalls : null}>
              <CallThreads run={run} calls={rated.tasks.some((t) => t.subagent)}>
                <FailureHostContext.Provider value={card.host}>
                  <AgentMessage
                    coordinator={run.agent === workspaceCoordinator()}
                    DelegateMark={AgentMark}
                    actions={actions}
                    stop={stop}
                    itemStops={itemStops}
                    disclaimer={false}
                    activity={false}
                    timestamp={<MessageTime at={answeredAt(run)} />}
                    turn={ownsRun ? rated : { ...rated, needsConnection: undefined }}
                    copy={copyFor(ask)}
                    decisionProblem={
                      refused && stillAsks(shown, refused.question)
                        ? {
                            question: refused.question,
                            message: <Problem message={refused.why} />,
                          }
                        : undefined
                    }
                    decisionAllowed={(i) =>
                      !ask?.some((question) => question.question === i.id && !question.yours)
                    }
                    itemActions={itemActions(run)}
                    capabilities={{ regenerate: false }}
                    onAskAgent={onAsk}
                    onRedirect={onRedirect}
                  />
                </FailureHostContext.Provider>
              </CallThreads>
            </RetryCallContext.Provider>
          )}
        </RunFeedbackHost>
        <RunSteps turn={shown} />
      </AgentTint>
      {card.dialog}
      <AnswerRefs run={run} />
      <BrowserCard tasks={shown.tasks} tries={shown.tries} />
      {answered.note && (
        <p role="status" className="text-aui-xs text-aui-muted">
          {answered.note}
        </p>
      )}
    </article>
  );
}

/** No agent lives in a project, for a page not told where any does. */
const noHomes: Record<string, string> = {};

/**
 * What an answer in the conversation reads from around it: where a file it
 * wrote opens, what each GitHub number named in the session is, and how a
 * failed call to another agent is asked again.
 */
function TranscriptContexts({
  fileLinks,
  refKinds,
  retryCalls,
  children,
}: {
  fileLinks: FileLinks;
  refKinds: ReadonlyMap<string, "pull" | "issue">;
  retryCalls: RetryCalls | null;
  children: ReactNode;
}) {
  return (
    <FileLinkContext.Provider value={fileLinks}>
      <GitHubRefKindsContext.Provider value={refKinds}>
        <RetryCallContext.Provider value={retryCalls}>{children}</RetryCallContext.Provider>
      </GitHubRefKindsContext.Provider>
    </FileLinkContext.Provider>
  );
}

/** The most characters a message holds (threads.MaxText on the server). */
const MESSAGE_MAX = 8000;

/** What Retry posts: the call's agent, tagged, then its brief with every other tag made a word. */
export function retryText({ agent, text }: RetryCall): string {
  return `@${agent} ${text.replace(/(^|[^\w@])@(?=[\w.-])/g, "$1")}`;
}

/**
 * A shared thread: its people's messages and its agents' answers in the
 * order they were made, who takes part, and a composer that tags with @.
 */
export function ThreadRoom({
  id,
  me,
  handle = "",
  initial,
  tick,
  agents,
  homes = noHomes,
  projects,
  root,
  workspaceName,
  canRun,
  artifactActions,
  canLearn = false,
  alertAccess,
  forkActions,
  manageEnvironments = false,
  sessionPin,
  personalProject,
  focus,
  sharing = false,
  onSharing,
  view,
  onView,
  onOpenChannel,
  onOpenThread,
  footerStart,
  initialDraft,
  agentsFailed = false,
  onRetryAgents,
  onChanged,
}: {
  id: string;
  /** The reader's subject: a failed answer is theirs to retry when it acted for them. */
  me: string;
  /** How the platform names the reader (GET /api/v1/me handle), which a thread names its starter by. */
  handle?: string;
  /** The page already read, so the room shows at once. */
  initial: ThreadPage;
  tick: number;
  agents: Revision[];
  /** Where each agent that lives in a project lives, by name. */
  homes?: Record<string, string>;
  projects: ProjectView[];
  root: ProjectView | null;
  workspaceName: string;
  canRun: boolean;
  canLearn?: boolean;
  alertAccess?: { write: boolean };
  artifactActions?: { knowledge: boolean; memory: boolean };
  forkActions?: ConversationForkActions;
  manageEnvironments?: boolean;
  sessionPin?: { pinned: boolean; toggle: () => Promise<void> };
  personalProject?: string;
  /** A message to open at, as `?message=` names it. */
  focus?: string;
  /** Whether the Share dialog is open, as `/conversations/{id}/share` says. */
  sharing?: boolean;
  /** Opens or closes the Share dialog, at its address. */
  onSharing?: (open: boolean) => void;
  view?: ConversationView;
  onView?: (view: ConversationView) => void;
  onOpenThread?: (id: string) => void;
  /** The left of the row under the composer: where the session runs (its image). */
  footerStart?: ReactNode;
  initialDraft?: string;
  /** The workspace's agents could not be read, and a way to read them again. */
  agentsFailed?: boolean;
  onRetryAgents?: () => void;
  onOpenChannel: (project: string, channel: string) => void;
  onChanged: () => void;
}) {
  const [page, setPage] = useState<ThreadPage>(initial);
  // The session's handoff, kept here so leaving the Details tab loses none of it.
  const handoffKept = useState<HandoffState>({});
  const { retryLabels, reportRetry } = useActiveRunRetries();
  const [phone, setPhone] = useState(() => window.innerWidth < 768);
  useEffect(() => {
    const update = () => setPhone(window.innerWidth < 768);
    window.addEventListener("resize", update);
    return () => window.removeEventListener("resize", update);
  }, []);
  const attention = useSessionAlerts(id, !!alertAccess, tick, onChanged);
  // A session opened to review an alert never repeats that alert: it belongs
  // on the conversation it came from.
  const alertRows = attention.rows.filter((a) => a.id !== page.thread.session?.source_alert);
  // Whether a "!" message may run a command in this session's sandbox.
  const sessionOptions = useSessionOptions(id.startsWith("s_"));
  // Every turn read so far, oldest first. A refresh reads the newest page,
  // which moves on as the thread grows; the turns it no longer holds stay.
  const [turns, setTurns] = useState<ThreadTurn[]>(initial.turns);
  const reactions = useMessageReactions(
    id,
    turns.flatMap((turn) =>
      turn.message ? [turn.message.id] : turn.run?.status === "completed" ? [turn.run.id] : [],
    ),
  );
  // Only on first open; subsequent arrivals and manual scrolling keep their usual behavior.
  const [initialApproval] = useState(
    () =>
      [...initial.turns].reverse().flatMap((t) => {
        if (!t.run) return [];
        const asks = asksOf(t);
        const approval = [...turnOf(t.run).interrupts]
          .reverse()
          .find(
            (i) =>
              i.type === "approval" &&
              i.decision.kind === "pending" &&
              (!asks.some((a) => a.question === i.id) ||
                asks.some((a) => a.question === i.id && a.yours)),
          );
        return approval ? [{ run: t.run.id, question: approval.id }] : [];
      })[0],
  );
  // A returning reader's new part: the rule above it, and where the thread opens
  // when no decision waits and no message is named.
  const seenBefore = useSeenBefore(id);
  const newSince = useNewSince(
    id,
    turns,
    seenBefore,
    (by) => by === me || (!!handle && by === handle),
  );
  // The thread's wave: a tick per message and per answer, previewing what each says.
  const wave = useMemo(() => waveOf(turns), [turns]);
  // A pull request or issue named by its address anywhere in the session reads that way in every answer.
  const refKinds = useMemo(
    () => githubRefKinds(turns.map((t) => t.run?.answer ?? "").join("\n")),
    [turns],
  );
  // The cursor for the turns before the oldest one read.
  const [before, setBefore] = useState<string | null>(initial.next);
  // Each alert sits in the transcript where it happened: after the answer it
  // is about, or at its own time.
  // A failed answer's own alert is drawn in that answer's failure card.
  const calledBy = useAlertRoots(alertRows, turns);
  // A failed answer someone asked again is drawn as the run that asks it.
  const chains = retryChains(turns.flatMap((t) => (t.run ? [t.run] : [])));
  const shownAs = new Map<string, string>();
  for (const [run, earlier] of chains.earlier) for (const e of earlier) shownAs.set(e.id, run);
  const folded = new Map<string, Alert[]>();
  const inline: Alert[] = [];
  for (const a of alertRows) {
    // An alert whose run is still being looked up is placed once it is known, not moved.
    if (duplicatesInlineDecision(a, turns) || (a.run_id && calledBy.waiting.has(a.run_id)))
      continue;
    const failed = foldsIntoFailure(a, turns);
    const run = failed && (shownAs.get(failed) ?? failed);
    if (run) folded.set(run, [...(folded.get(run) ?? []), a]);
    else inline.push(a);
  }
  const placed = placeAlerts(turns, inline, !!before, calledBy.roots);
  // What the header counts is what is drawn: a line each, and a failure card each.
  const waiting =
    openLines(placed.lead) +
    openLines(placed.earlier) +
    [...placed.after.values()].reduce((n, slot) => n + openLines(slot), 0) +
    [...folded.values()].filter((slot) => slot.some(openAlert)).length;
  const [problem, setProblem] = useState<string | null>(null);
  const [localView, setLocalView] = useState<ConversationView>({});
  const [seed, setSeed] = useState<ComposerSeed | undefined>(() =>
    initialDraft ? { text: initialDraft } : undefined,
  );
  // The end of the conversation, where messages that wait are shown.
  const [queuePlace, setQueuePlace] = useState<HTMLElement | null>(null);
  const background = useSessionBackground(id);
  // Arriving from Home's first message, the bar slides down to its place.
  const dock = useRef<HTMLDivElement>(null);
  useDockArrival(dock);
  const th = page.thread;
  const posts = canRun && !th.read_only && postsIn(projects, th.project);
  const requested = onView ? (view ?? {}) : localView;
  // Old unscoped Browser bookmarks open the owner's picker. A step ID
  // still addresses the agent's history and is never a computer ID.
  const shownView =
    requested.bench === "browser" && !requested.benchRef && posts && th.session
      ? openBench(requested, "computers")
      : requested;
  const openPanel = (
    panel?: ConversationPanel,
    selection: Omit<ConversationView, "panel"> = {},
  ) => {
    const next = {
      ...selection,
      panel,
    };
    if (onView) onView(next);
    else setLocalView(next);
  };
  // Opens a workbench tab, as a card in the thread does for the work it shows.
  const openWorkbench = (tab: WorkbenchTabId, ref?: string) =>
    openPanel("details", openBench(shownView, tab, ref));
  // The header's views: the panel, a workbench tab, the Workspace pane, the progress.
  const openView = (v: SessionView) => {
    if (v === "details") return openPanel("details", openBench(shownView, "details"));
    if (v === "files" || v === "artifacts")
      return openPanel("workspace", openPane(shownView, { kind: v }));
    // A session carries its own background work: it is a section of its Details.
    if (v === "background") return openPanel("details", openBench(shownView, "details"));
    openWorkbench(v);
  };
  // A file named in the thread opens at its changes in the workbench beside it,
  // so a changed file can be opened without leaving the session.
  const fileLinks: FileLinks = {
    href: (path) =>
      href({
        page: "conversation",
        id,
        ...openBench(shownView, "changes", path),
        panel: "details",
      }),
    open: (path) => openWorkbench("changes", path),
  };
  // Why an answer to a run's question was not taken, by run: said under it
  // while that question still waits, and gone once anyone settles it.
  const [refusals, setRefusals] = useState<Record<string, Refusal>>({});

  // What the conversation's own stream heard (roomFollow.ts): in a large
  // room, a page every few seconds rather than each message.
  const [heard, setHeard] = useState(0);
  // A session's stream brings the session itself when it opens and each time
  // it changes, so that is shown as it comes, and nothing is read again.
  useEffect(
    () =>
      followRoom(
        id,
        () => setHeard((n) => n + 1),
        undefined,
        (session) => {
          const p = sessionPage(session);
          setPage(p);
          setTurns((t) => mergeTurns(t, p.turns));
        },
      ),
    [id],
  );

  // The page opened this room with the session it had just read, and the
  // stream brings it up to date, so a session is not read again on arrival.
  const arrived = useRef(id.startsWith("s_"));
  // biome-ignore lint/correctness/useExhaustiveDependencies: tick and heard are the refresh signals
  useEffect(() => {
    if (arrived.current) {
      arrived.current = false;
      return;
    }
    let live = true;
    coworking
      .thread(id)
      .then((p) => {
        if (!live) return;
        setPage(p);
        setTurns((t) => mergeTurns(t, p.turns));
      })
      .catch(() => {});
    return () => {
      live = false;
    };
  }, [id, tick, heard]);

  const loadEarlier = () => {
    if (!before) return;
    coworking
      .thread(id, before)
      .then((p) => {
        setTurns((t) => mergeTurns(p.turns, t));
        setBefore(p.next);
      })
      .catch(() => setProblem(defaultCopy.failure.internal()));
  };

  useEffect(() => {
    if (
      !id.startsWith("s_") ||
      !focus ||
      turns.some((turn) => (turn.message?.id ?? turn.run?.id) === focus)
    )
      return;
    let live = true;
    coworking.thread(id, undefined, focus).then(
      (page) => {
        if (!live) return;
        setTurns((current) => mergeTurns(page.turns, current));
        setBefore(page.next);
      },
      (error) => {
        if (live)
          setProblem(
            error instanceof ApiError && error.status === 404
              ? "That message is unavailable."
              : "The linked message could not be loaded.",
          );
      },
    );
    return () => {
      live = false;
    };
  }, [id, focus]);

  const [approvalSaving, setApprovalSaving] = useState<ApprovalMode>();
  const approvalSaved = (approval: ThreadPage["thread"]["approval"]) =>
    setPage((p) => (p.thread.id === th.id ? { ...p, thread: { ...p.thread, approval } } : p));
  const place = usePlace(th);
  const relay =
    id.startsWith("s_") &&
    th.id === id &&
    th.surface &&
    th.session &&
    place?.url &&
    ((place.kind === "slack" && th.session.parent.startsWith("slack://")) ||
      (place.kind === "github" && th.session.parent.startsWith("github://")))
      ? {
          destination: th.surface,
          url: place.url,
          label:
            place.kind === "slack" ? "Slack · " + th.surface.channel : "GitHub · " + place.label,
        }
      : undefined;
  // The next message is posted only: chosen under the composer, cleared once sent.
  // The root message: the first a person posted. Its sender and origin head the session.
  const rootMessage = turns.find((t) => t.message)?.message;
  const tags = useCompletion(
    th.project,
    agents,
    homes,
    topicsOf(projects, root, th.project),
    me,
    handle,
  );
  // A thread names its starter as the platform names people elsewhere: by handle, which a subject holding an address is not.
  const started = th.created_by === me || (!!handle && th.created_by === handle);
  // A private conversation is published from its header by its starter, or
  // an owner of its project, as the server holds them to it.
  const owner =
    (th.project === "" ? root : projects.find((p) => p.name === th.project))?.access?.role ===
    "owner";
  const shareable =
    posts && th.visibility === "private" && !th.surface && !!onSharing && (started || owner);
  const hasRuns = turns.some((t) => t.run);
  const fixedWhy = hasRuns
    ? defaultCopy.threads.shareProjectFixed
    : th.surface
      ? place?.kind === "github"
        ? defaultCopy.chat.projectFromGitHub
        : defaultCopy.chat.projectFromSlack
      : th.visibility === "shared"
        ? defaultCopy.chat.projectShared
        : !started && !owner
          ? defaultCopy.chat.projectStarter
          : undefined;
  const shareButton = useRef<HTMLButtonElement>(null);
  // What sharing did: who was told, and who was not added and why.
  const [shareNote, setShareNote] = useState("");
  // The Share address of a conversation that can't be shared is the conversation's.
  useEffect(() => {
    if (sharing && !shareable) onSharing?.(false);
  }, [sharing, shareable, onSharing]);
  const answering = th.participants.filter((p) => p.kind === "agent").map((p) => p.name);
  // Unnamed, a conversation is titled from its first message as the server titles it.
  const title =
    th.title ||
    turns.find((t) => t.announcement)?.announcement?.subject ||
    deriveTitle(turns.find((t) => t.message)?.message?.text || turns[0]?.run?.text || "") ||
    words.channel(th.channel);
  const last = turns[turns.length - 1];
  // A run a message in the room answers asked someone something: its steps
  // and its question are read from its journal, though turns came after it.
  const asked = new Set(turns.flatMap((t) => (t.message?.answers ? [t.message.answers.run] : [])));
  // A run waiting on a person, such as an expert's answer, is shown still.
  const busy = turns.some((t) => t.run && isWorking(t.run.status));
  const sessionRuns = turns.flatMap((turn) => (turn.run ? [turn.run] : []));
  // The title menu's Stop, while work goes, waiting on a person too: Stopping until the runs end.
  const going = sessionRuns.some((run) => isWorking(run.status) || run.status === "parked");
  const titleStops = useSessionStops((session) => session === id && going);
  const activeAsks = new Map(
    turns.flatMap((turn) => (turn.run ? [[turn.run.id, asksOf(turn)]] : [])),
  );
  // A delegated call that failed is asked again as the next message, tagging
  // its own agent alone: other agents its brief names are words, not tags, so
  // Retry wakes nobody the call did not. A refusal is said under the
  // conversation, and Retry can be pressed again.
  const retryCalls: RetryCalls = {
    ask: async (call) => {
      setProblem(null);
      try {
        const original = sessionRuns.find((run) => run.id === call.turnId);
        await coworking.post(id, {
          text: retryText(call),
          ...(original?.force_ask ? { force_ask: true } : {}),
        });
        onChanged();
      } catch (error) {
        setProblem(
          error instanceof Error ? error.message : defaultCopy.conversation.callFailure.retryFailed,
        );
        throw error;
      }
    },
    allows: (call) => [...retryText(call)].length <= MESSAGE_MAX,
  };
  const onAction = (a: UiAction) => {
    if (a.id === ActionId.openRun)
      return openPanel("activity", { run: a.payload.target, step: a.payload.option });
    if (a.id === ActionId.openReview && a.payload.target) {
      openPanel("workspace", reviewView(shownView, a.payload.target));
      return;
    }
    // A review's Ask Follow-up puts its words, tagging the agent, in the box. Nothing is sent.
    if (a.id === ActionId.reviewFollowUp) {
      if (posts && a.payload.text) setSeed({ text: `${a.payload.text} `, mode: "prepend" });
      return;
    }
    // A failed answer is asked again where it failed, as the inbox's Retry
    // asks it: for the person it acted for, or for nobody (retryRight).
    if (a.id === ActionId.retry) {
      const run = turns.find((turn) => turn.run?.id === a.payload.turnId)?.run;
      if (!run || !retryRight(run, me, canRun).allowed) return;
      setProblem(null);
      call<Run>("POST", `/api/v1/runs/${encodeURIComponent(run.id)}/retry`)
        .then(() => onChanged())
        .catch((error) => setProblem(error instanceof Error ? error.message : "Retry failed."));
      return;
    }
    // A batch card's calls go as one request; what did not go through is said in the room.
    if (batchOfAction(a)) {
      setProblem(null);
      import("./batchAnswers.ts").then(
        (m) =>
          m
            .answerBatch(a, (run) => turns.find((t) => t.run?.id === run)?.run?.questions)
            .then((said) => {
              setProblem(said);
              onChanged();
            }),
        () => setProblem(defaultCopy.failure.internal()),
      );
      return;
    }
    if (!isAnswer(a)) return;
    const answer = answerOfAction(a);
    if (!answer) return;
    setProblem(null);
    setRefusals(({ [answer.run]: _, ...rest }) => rest);
    // A reply in words is said in the room, as the person's message, and
    // recorded as the question's answer. A choice or an approval is a click.
    // It answers the question on the card it was given in: the run's
    // stream draws that card, and moves on before the room's record of the
    // run does.
    const text = answer.body.action === "reply" ? answer.body.text : undefined;
    const run = turns.find((t) => t.run && t.run.id === answer.run)?.run;
    const done =
      text && run
        ? coworking.post(id, {
            text,
            answers: { run: run.id, question: answer.question },
          })
        : api.answer(answer);
    // A refusal is said under the question, where the words typed for it
    // are still in its box.
    done.then(onChanged).catch((e) =>
      setRefusals((r) => ({
        ...r,
        [answer.run]: {
          question: answer.question,
          why:
            e instanceof ApiError && e.status === 403
              ? defaultCopy.noPermission
              : e instanceof ApiError
                ? e.message
                : defaultCopy.failure.internal(),
        },
      })),
    );
  };

  // The Workspace's Artifacts, or one of them, is a view of its own; Files stands for the rest.
  const workspaceKind = parseTab(activeKey(shownView))?.kind;
  const activeView: SessionView | undefined =
    shownView.panel === "details"
      ? shownView.bench === "browser" || shownView.bench === "terminal"
        ? "details"
        : (shownView.bench ?? "details")
      : shownView.panel === "workspace"
        ? workspaceKind === "artifacts" || workspaceKind === "artifact"
          ? "artifacts"
          : "files"
        : undefined;
  const runs = turns.flatMap((turn) => (turn.run ? [turn.run] : []));
  const usageVersion = `${runs.length}:${runs.filter((run) => isWorking(run.status)).length}`;
  const duplex = useLiveVoice();
  const [voiceEnabled, setVoiceEnabled] = useState(true);
  const talkLive = duplex === true && voiceEnabled;
  const composerSettings = [
    approvalPane(
      <ApprovalToggle
        inPane
        thread={th}
        me={handle || me}
        onApprovalSaved={approvalSaved}
        savingMode={approvalSaving}
        onSavingMode={setApprovalSaving}
      />,
    ),
    ...(duplex !== undefined
      ? [
          {
            id: "live-voice-settings",
            label: defaultCopy.liveVoice.open,
            inline: (
              <>
                <PaneRadioRow
                  label={defaultCopy.liveVoice.open}
                  icon={<AudioLinesIcon size={16} className="text-aui-muted" />}
                  value={talkLive ? "on" : "off"}
                  options={[
                    { value: "off", label: defaultCopy.liveVoice.pill.off },
                    {
                      value: "on",
                      label: defaultCopy.voiceSettings.on,
                      disabled: !duplex,
                    },
                  ]}
                  onChange={(value) => setVoiceEnabled(value === "on")}
                />
                {!duplex && (
                  <a
                    className="ml-10 inline-flex min-h-9 items-center rounded-aui px-1 text-aui-xs text-aui-muted underline focus-visible:outline-2 focus-visible:outline-aui-accent"
                    data-pane-item="action"
                    href={href({ page: "settings", section: "voice" })}
                  >
                    {defaultCopy.liveVoice.enableInSettings}
                  </a>
                )}
              </>
            ),
          },
        ]
      : []),
  ];
  const hasSessionControls = !!page.whoAnswers && id.startsWith("s_");
  // A child session keeps the agent it was opened for: the server refuses to hand it off.
  const childSession = /^(s_|th-)/.test(th.session?.parent ?? "");
  // Who coordinates, and the agent it was handed from, as the server records
  // them: not from the turns read, which may not reach back to the handoff.
  const coordinating = page.coordinator?.agent ?? page.answers.agent;
  const handedFrom = page.coordinator?.previous;
  const hiddenViews: SessionView[] = [];
  if (!background.items.length) hiddenViews.push("background");
  if (!posts || !th.session) hiddenViews.push("computers");
  const sessionActions = {
    thread: th,
    canManage:
      posts &&
      (started ||
        owner ||
        th.participants.some(
          (p) => p.kind === "person" && p.owner && [me, handle].includes(p.name),
        )),
    onChanged,
    onUpdated: (thread: Thread) => setPage((p) => ({ ...p, thread })),
    onShare: shareable ? () => onSharing?.(!sharing) : undefined,
    onSide:
      posts && forkActions?.onSide && offersSideThread(th, me) ? forkActions.onSide : undefined,
    projects,
    personalProject,
    stop:
      posts && going
        ? {
            stopping: titleStops.stopping(id),
            onStop: () =>
              void titleStops
                .stop(id)
                .catch((e) =>
                  setProblem(
                    defaultCopy.supervision.stopFailed(e instanceof Error ? e.message : String(e)),
                  ),
                ),
          }
        : undefined,
  };
  return (
    <SessionDetailsProvider panel={shownView.panel} onPanel={(panel) => openPanel(panel)}>
      <WorkbenchOpen.Provider value={openWorkbench}>
        <TranscriptContexts
          fileLinks={fileLinks}
          refKinds={refKinds}
          retryCalls={posts ? retryCalls : null}
        >
          <section className="flex min-h-0 min-w-0 flex-1">
            <ConversationPage
              views={
                <SessionViews
                  active={activeView}
                  progress={posts ? undefined : sessionProgress(sessionRuns)}
                  onOpen={openView}
                  onClose={() => openPanel()}
                  hidden={hiddenViews}
                  phoneMenu={
                    phone
                      ? (views) => (
                          <SessionActions
                            {...sessionActions}
                            phone={{ canStart: canRun, manageEnvironments, pin: sessionPin, views }}
                          />
                        )
                      : undefined
                  }
                />
              }
              titleControl={
                phone ? undefined : <SessionActions {...sessionActions} shownTitle={title} />
              }
              title={title}
              phoneActions={
                waiting > 0
                  ? [
                      {
                        id: "open-alert",
                        label: defaultCopy.attention.jump(waiting),
                        icon: BellIcon,
                        onSelect: () => jumpToOpenAlert(),
                        phoneOnly: true,
                      },
                    ]
                  : undefined
              }
              actions={
                waiting > 0 ? (
                  <button
                    type="button"
                    data-alert-jump=""
                    className="max-md:hidden inline-flex h-9 pointer-coarse:h-11 shrink-0 items-center gap-1 rounded-aui px-1.5 text-aui-muted hover:bg-aui-hover hover:text-aui-fg focus-visible:outline-2 focus-visible:outline-aui-accent"
                    aria-label={defaultCopy.attention.jump(waiting)}
                    title={defaultCopy.attention.jump(waiting)}
                    onClick={() => jumpToOpenAlert()}
                  >
                    <span className="relative inline-flex">
                      <BellIcon size={18} aria-hidden />
                      <span
                        aria-hidden
                        className="absolute -top-0.5 -right-0.5 size-2 rounded-full bg-aui-warn ring-2 ring-aui-bg"
                      />
                    </span>
                    <span className="text-aui-xs tabular-nums">{waiting}</span>
                  </button>
                ) : undefined
              }
              // The reader's own Personal project is not named: a session is there unless it was filed elsewhere.
              project={
                th.project === personalProject
                  ? ""
                  : projectTitle(projects, th.project, workspaceName, personalProject)
              }
              projectName={th.project}
              private={th.visibility === "private"}
              agents={answering}
              people={th.participants.filter((p) => p.kind === "person").map((p) => p.name)}
              origin={<OriginButton place={place} />}
              progress={sessionProgress(turns.flatMap((t) => (t.run ? [t.run] : [])))}
              location={
                <>
                  {th.visibility !== "private" && !id.startsWith("s_") && (
                    <button
                      type="button"
                      aria-label={words.sharedIn(
                        projectTitle(projects, th.project, workspaceName, personalProject),
                        th.channel,
                      )}
                      onClick={() => onOpenChannel(th.project, th.channel)}
                      className="min-h-6 rounded-aui hover:text-aui-fg focus-visible:outline-2 focus-visible:outline-aui-accent"
                    >
                      {words.channel(th.channel)}
                    </button>
                  )}
                  {place && (
                    <SessionPlace place={place} sender={rootMessage?.name || rootMessage?.by} />
                  )}
                </>
              }
              projectRef={shareButton}
              onPanel={(next) => openPanel(next)}
              panel={shownView.panel}
              onClosePanel={() => openPanel()}
              onArtifact={(id) =>
                openPanel("workspace", openPane(shownView, { kind: "artifact", ref: id }))
              }
            >
              <Presence when={!!shareable && !!sharing}>
                {(leaving) => (
                  <div data-layer="share" className="relative z-10 px-4 pb-2">
                    <ShareDialog
                      open={!leaving}
                      thread={th}
                      hasRuns={hasRuns}
                      onPublished={
                        onOpenThread
                          ? (next) => {
                              onSharing?.(false);
                              onChanged();
                              onOpenThread(next.id);
                            }
                          : undefined
                      }
                      projects={projects.filter((p) => postsIn(projects, p.name))}
                      workspaceName={workspaceName}
                      me={me}
                      handle={handle}
                      onClose={() => {
                        onSharing?.(false);
                        shareButton.current?.focus();
                      }}
                      onShared={(p, asked) => {
                        // Say who was told, and who was not added and why, as the platform decided.
                        const missed = new Set((p.not_added ?? []).map((n) => n.handle));
                        const told = asked.filter((h) => !missed.has(h));
                        // Why someone was not added, in the console's own words, never the server's.
                        const cannot = (p.not_added ?? [])
                          .filter((n) => /cannot read this project/.test(n.reason))
                          .map((n) => n.handle);
                        const other = (p.not_added ?? [])
                          .filter((n) => !cannot.includes(n.handle))
                          .map((n) => n.handle);
                        const lines = [
                          words.sharedTold(told),
                          words.notAdded(cannot, other),
                        ].filter(Boolean);
                        setShareNote(lines.join(" "));
                        setPage(p);
                        setTurns((t) => mergeTurns(t, p.turns));
                        onSharing?.(false);
                        onChanged();
                      }}
                    />
                  </div>
                )}
              </Presence>
              {shareNote && (
                <p
                  role="status"
                  className="mx-auto w-full max-w-4xl px-4 pb-2 text-aui-xs text-aui-muted"
                >
                  {shareNote}
                </p>
              )}
              {th.fork && (
                <div className="mx-auto w-full max-w-4xl px-4 py-4">
                  <ForkContext thread={th} />
                </div>
              )}
              {th.import && (
                <div className="mx-auto w-full max-w-4xl px-4 py-4">
                  {/* A continuation just started has no turns yet: focus goes to where it came from. */}
                  <ImportContext thread={th} autoFocus={turns.length === 0} />
                </div>
              )}
              {posts && (
                <ConversationForkPanels
                  thread={th}
                  runs={turns.flatMap((turn) => (turn.run ? [turn.run] : []))}
                  actions={forkActions}
                />
              )}
              <AgentNameContext.Provider value={agentShown}>
                <WebSurface onAction={onAction} className="flex min-h-0 flex-1 flex-col">
                  <ThreadList
                    className="w-full flex-1"
                    column="mx-auto w-full max-w-4xl px-4"
                    busy={busy}
                    label="Thread"
                    turns={wave}
                    focus={focus ?? (initialApproval ? undefined : newSince)}
                    initialApproval={initialApproval}
                    directDecisions={posts}
                    footer={
                      <div
                        ref={dock}
                        className="mx-auto flex w-full max-w-4xl flex-col gap-2 px-4 pb-3"
                      >
                        <Problem message={problem} />
                        {/* An alert changed anywhere in the transcript is undone here, beside the composer. */}
                        <Problem message={attention.problem ?? null} />
                        {attention.problem && (
                          <button
                            type="button"
                            className={`${button} self-start`}
                            onClick={attention.refresh}
                          >
                            Reload alerts
                          </button>
                        )}
                        {/* Mounted while empty, so what it says next is announced. */}
                        <p role="status" data-alert-undo="" className="text-aui-xs empty:hidden">
                          {attention.undo && (
                            <>
                              Alert updated.{" "}
                              <button
                                type="button"
                                className="underline"
                                disabled={attention.busy}
                                onClick={() => void attention.change(attention.undo!, "open")}
                              >
                                Undo
                              </button>
                            </>
                          )}
                        </p>
                        {canRun && !posts && (
                          <p className="text-aui-xs text-aui-muted">{words.viewerOnly}</p>
                        )}
                        {posts && (
                          <ActiveRuns
                            runs={sessionRuns}
                            asks={activeAsks}
                            retryLabels={retryLabels}
                            canStop
                            drawnAbove
                          />
                        )}
                        {posts && (
                          <RoomComposer
                            relay={relay}
                            hasMessages={turns.some(
                              (turn) => turn.kind === "message" || turn.kind === "run",
                            )}
                            queuePlace={queuePlace}
                            sessionAgents={page.sessionAgents}
                            sessionRuns={sessionRuns}
                            background={background.items}
                            onBackgroundChanged={background.refresh}
                            runs={turns.flatMap((turn) =>
                              turn.run && actedFor(turn.run) === me ? [turn.run] : [],
                            )}
                            thread={id}
                            liveVoiceEnabled={talkLive}
                            footer={
                              <ComposerFooter
                                start={footerStart}
                                usage={
                                  <SessionUsageButton
                                    thread={id}
                                    project={th.project}
                                    agents={answering}
                                    version={usageVersion}
                                  />
                                }
                              />
                            }
                            seed={seed}
                            placeholder={words.message}
                            tags={tags}
                            plus={{
                              // The draft's mentions are the + menu's agents.
                              shortcuts: [
                                {
                                  token: "agents",
                                  hint: defaultCopy.chat.slashAgents,
                                  pane: "agents",
                                },
                                {
                                  token: "approval",
                                  hint: defaultCopy.approvals.label,
                                  pane: "approval",
                                },
                              ],
                              menu: (close, attach, leave, draft, pane, attachSaved) => (
                                <PlusMenu
                                  initialPane={pane}
                                  onLeave={leave}
                                  agents={tags.agents}
                                  {...mentionPicks(draft, tags.agents, setSeed)}
                                  settings={composerSettings}
                                  onAttach={attach}
                                  onAttachSaved={attachSaved}
                                  savedProject={
                                    page.thread.project === personalProject
                                      ? undefined
                                      : page.thread.project
                                  }
                                  onClose={close}
                                />
                              ),
                            }}
                            autoFocus={sharing ? false : undefined}
                            commands={commandsHere(sessionOptions?.terminal, id.startsWith("s_"))}
                            onPost={(text, pick, uploads, command, mirror) =>
                              // It follows the newest message, so a run it starts reads the conversation so far.
                              coworking
                                .post(id, {
                                  text,
                                  ...pick,
                                  ...(mirror ? { relay: mirror } : {}),
                                  uploads,
                                  ...(command ? { command } : {}),
                                })
                                .then((p) => {
                                  // What was posted shows at once: the message, and any run its tags started.
                                  setTurns((t) =>
                                    mergeTurns(t, [
                                      { kind: "message", message: p.message },
                                      ...p.runs.map((run) => ({ kind: "run" as const, run })),
                                    ]),
                                  );
                                  onChanged();
                                  return p;
                                })
                            }
                          />
                        )}
                      </div>
                    }
                  >
                    {before && (
                      <button
                        type="button"
                        className={`${button} self-center`}
                        onClick={loadEarlier}
                      >
                        {words.olderTurns}
                      </button>
                    )}
                    {placed.earlier.length > 0 && (
                      <div className="flex min-w-0 flex-col">
                        <p className="px-1 text-aui-2xs text-aui-muted">
                          {defaultCopy.attention.earlier}
                        </p>
                        <SessionAlerts
                          alerts={placed.earlier}
                          attention={attention}
                          canWrite={!!alertAccess?.write}
                          agents={posts ? agents.map((a) => a.spec.name) : []}
                          onOpen={onOpenThread}
                        />
                      </div>
                    )}
                    <SessionAlerts
                      alerts={placed.lead}
                      attention={attention}
                      canWrite={!!alertAccess?.write}
                      agents={posts ? agents.map((a) => a.spec.name) : []}
                      onOpen={onOpenThread}
                    />
                    {turns.map((t, i) => (
                      <Fragment key={t.announcement?.id ?? t.message?.id ?? t.run?.id}>
                        {newSince !== undefined && newSince === turnKey(t) && <NewSinceRule />}
                        {t.announcement ? (
                          <AnnouncementView key={`a:${t.announcement.id}`} a={t.announcement} />
                        ) : t.message ? (
                          <MessageView
                            key={t.message.id}
                            m={t.message}
                            mine={t.message.by === me || (!!handle && t.message.by === handle)}
                            continued={turns[i - 1]?.message?.by === t.message.by}
                            focused={focus === t.message.id}
                            origin={
                              t.message.via !== "console" &&
                              t.message.via === th.surface?.client &&
                              (place?.kind === "github" || place?.kind === "slack")
                                ? place.kind
                                : undefined
                            }
                            actions={
                              <MessageReactions
                                id={t.message.id}
                                items={reactions.items[t.message.id]}
                                canReact={posts}
                                onChange={reactions.change}
                                forkLabel={defaultCopy.forking.fromHere}
                                onFork={
                                  posts && forkActions?.onFork && !th.session?.side
                                    ? () => forkActions.onFork?.(t.message!.id)
                                    : undefined
                                }
                              />
                            }
                          />
                        ) : t.run ? (
                          chains.hidden.has(t.run.id) ? null : (
                            <AnswerView
                              focused={focus === t.run.id}
                              key={t.run.id}
                              run={t.run}
                              reportRetry={reportRetry}
                              failureAlerts={folded.get(t.run.id)}
                              attention={attention}
                              canWriteAlerts={!!alertAccess?.write}
                              canRun={canRun}
                              earlier={chains.earlier.get(t.run.id)}
                              projectTitle={projectTitle(
                                projects,
                                t.run.project ?? th.project,
                                workspaceName,
                                personalProject,
                              )}
                              onChanged={onChanged}
                              canStop={posts}
                              background={background.items}
                              onBackgroundChanged={background.refresh}
                              actions={
                                t.run.status === "completed" ? (
                                  <>
                                    {!th.read_only && (
                                      <OutcomeActions run={t.run} canWrite={canLearn} />
                                    )}
                                    {posts && th.session?.side && forkActions?.onBringBack && (
                                      <button
                                        type="button"
                                        className={messageActionButton}
                                        aria-label={defaultCopy.sideThread.postBack}
                                        title={defaultCopy.sideThread.postBack}
                                        onClick={() => forkActions.onBringBack?.(t.run!.id)}
                                      >
                                        <BringBackIcon size={16} />
                                      </button>
                                    )}
                                    <MessageReactions
                                      id={t.run.id}
                                      items={reactions.items[t.run.id]}
                                      canReact={posts}
                                      onChange={reactions.change}
                                      forkLabel={defaultCopy.forking.fromHere}
                                      onFork={
                                        posts && !th.session?.side && forkActions?.onFork
                                          ? () => forkActions.onFork?.(t.run!.id)
                                          : undefined
                                      }
                                    />
                                  </>
                                ) : undefined
                              }
                              onAsk={
                                posts
                                  ? () => setSeed({ text: `@${t.run?.agent} `, mode: "prepend" })
                                  : undefined
                              }
                              onRedirect={
                                posts
                                  ? () =>
                                      setSeed({
                                        text: defaultCopy.conversation.redirectPrompt(
                                          t.run!.agent,
                                          href({
                                            page: "conversation",
                                            id,
                                            panel: "activity",
                                            run: t.run!.id,
                                          }),
                                        ),
                                        mode: "prepend",
                                      })
                                  : undefined
                              }
                              me={me}
                              ask={asksOf(t)}
                              refused={refusals[t.run.id]}
                              live={
                                t === last ||
                                asked.has(t.run.id) ||
                                (t.run.status !== "completed" && t.run.status !== "failed")
                              }
                            />
                          )
                        ) : null}
                        <SessionAlerts
                          alerts={placed.after.get(turnKey(t)) ?? []}
                          attention={attention}
                          canWrite={!!alertAccess?.write}
                          agents={posts ? agents.map((a) => a.spec.name) : []}
                          onOpen={onOpenThread}
                          beside={(a) => besideItsTurn(a, turns)}
                        />
                      </Fragment>
                    ))}
                    {/* Messages that wait behind the running turn, drawn by the composer. */}
                    <div ref={setQueuePlace} data-layer="queued-place" className="empty:hidden" />
                  </ThreadList>
                </WebSurface>
              </AgentNameContext.Provider>
            </ConversationPage>
            <ConversationInfo
              origin={referenceOfPlace(place)}
              canWrite={canRun}
              runs={turns.flatMap((turn) => (turn.run ? [turn.run] : []))}
              view={shownView}
              panel={shownView.panel}
              contextTab={shownView.contextTab}
              onContextTab={(contextTab) => openPanel("context", { contextTab })}
              thread={th}
              project={projectTitle(projects, th.project, workspaceName, personalProject)}
              onClose={() => openPanel()}
            />
            <Workspace
              extraTab={(tab) =>
                ["review", "pull", "issue"].includes(tab.kind) ? (
                  <GitHubTab
                    tab={tab}
                    review={pullReview(
                      turns.flatMap((t) => (t.run ? [t.run] : [])),
                      tab.ref,
                    )}
                  />
                ) : undefined
              }
              key={id}
              thread={id}
              open={shownView.panel === "workspace"}
              view={shownView}
              onView={(next) => openPanel("workspace", next)}
              onClose={() => openPanel()}
              onRequest={
                posts
                  ? (text) => {
                      setSeed({ text, mode: "prepend" });
                      openPanel();
                    }
                  : undefined
              }
              promotion={
                artifactActions
                  ? { project: th.project, shared: th.visibility === "shared", ...artifactActions }
                  : undefined
              }
              onRevise={
                posts
                  ? (file, slide) => {
                      setSeed({ text: revisionPrompt(file, slide), mode: "prepend" });
                      openPanel();
                    }
                  : undefined
              }
              onRun={(run) => openPanel("activity", { run })}
            />
            <Presence when={shownView.panel === "deliverables"}>
              {(leaving) => (
                <Deliverables
                  open={!leaving}
                  promotion={
                    artifactActions
                      ? {
                          project: th.project,
                          shared: th.visibility === "shared",
                          ...artifactActions,
                        }
                      : undefined
                  }
                  thread={id}
                  view={shownView}
                  onView={(next) => openPanel("deliverables", next)}
                  onEditCopy={(file) => openPanel("workspace", { file, workspaceTab: "edit" })}
                  onClose={() => openPanel()}
                  onRevise={
                    posts
                      ? (file, slide) => {
                          setSeed({ text: revisionPrompt(file, slide), mode: "prepend" });
                          openPanel();
                        }
                      : undefined
                  }
                />
              )}
            </Presence>
            <Presence when={shownView.panel === "details"}>
              {(leaving) => (
                <PrivateWork.Provider
                  value={{
                    side: !!th.session?.side,
                    open:
                      posts && th.session && !th.session.side && turns.length
                        ? forkActions?.onSide
                        : undefined,
                  }}
                >
                  <SessionWorkbench
                    runs={turns.flatMap((t) => (t.run ? [t.run] : []))}
                    thread={th.id}
                    uploads={turns.flatMap((t) =>
                      (t.message?.attachments ?? []).map((a) => a.name || a.alt || a.media_type),
                    )}
                    origin={referenceOfPlace(place)}
                    canPost={posts}
                    view={shownView}
                    onView={(next) => openPanel("details", next)}
                    files={sessionFiles}
                    leaving={leaving}
                    onClose={() => openPanel()}
                    onOpenFile={(id) =>
                      openPanel("workspace", openPane(shownView, { kind: "artifact", ref: id }))
                    }
                    onOpenWorkspace={(tab) => openPanel("workspace", openPane(shownView, tab))}
                    chosen={th.session}
                    specialists={page.specialists}
                    coordinator={page.coordinator}
                    handoff={
                      hasSessionControls && posts && (started || owner) && !childSession ? (
                        <SessionHandoff
                          thread={th.id}
                          coordinator={coordinating}
                          answering={page.answers.agent}
                          agents={tags.agents}
                          previous={handedFrom}
                          specialists={page.specialists?.map((s) => s.agent)}
                          defaultAgent={tags.defaultAgent}
                          defaultFrom={tags.defaultFrom}
                          failed={agentsFailed || tags.agentsFailed}
                          onRetry={() => {
                            if (agentsFailed) onRetryAgents?.();
                            if (tags.agentsFailed) tags.retryAgents();
                          }}
                          onHandedOff={(next) => {
                            setPage(next);
                            setTurns((current) => mergeTurns(current, next.turns));
                          }}
                          kept={handoffKept}
                        />
                      ) : undefined
                    }
                    onAsk={posts ? (text) => setSeed({ text, mode: "prepend" }) : undefined}
                  />
                </PrivateWork.Provider>
              )}
            </Presence>
            <Presence when={shownView.panel === "response" && !!shownView.run}>
              {(leaving) => {
                const run = turns.find((t) => t.run?.id === shownView.run)?.run;
                return run ? (
                  <ResponseActivityPanel
                    source={traceSource(run)}
                    leaving={leaving}
                    onClose={() => openPanel()}
                  />
                ) : null;
              }}
            </Presence>
            <Presence when={shownView.panel === "activity"}>
              {(leaving) => (
                <ConversationActivity
                  step={shownView.step}
                  leaving={leaving}
                  turns={turns.flatMap((turn) => (turn.run ? [turn.run] : []))}
                  focus={shownView.run ?? null}
                  onClose={() => openPanel()}
                  onFocus={(run) => openPanel("activity", run ? { run } : {})}
                />
              )}
            </Presence>
          </section>
        </TranscriptContexts>
      </WorkbenchOpen.Provider>
    </SessionDetailsProvider>
  );
}

/** One thread in a channel's list: its title, who answered and who posted. */
function ThreadRow({ t, onOpen }: { t: ThreadSummary; onOpen: () => void }) {
  return (
    <li>
      <button
        type="button"
        onClick={onOpen}
        className="flex w-full items-center gap-3 rounded-aui px-3 py-2.5 text-left transition-colors hover:bg-aui-hover focus-visible:outline-2 focus-visible:outline-aui-accent"
      >
        <span className="min-w-0 flex-1">
          <span className="block truncate text-aui-sm text-aui-fg">{t.title}</span>
          <span className="flex flex-wrap gap-x-3 text-aui-xs text-aui-muted">
            {t.visibility === "private" && <span>{words.private}</span>}
            <span>{ago(t.updated_at)}</span>
          </span>
        </span>
        <span className="flex shrink-0 items-center gap-1" aria-label="Agents">
          {t.agents.slice(0, 4).map((a) => (
            <AgentMark key={a} name={a} size={16} />
          ))}
        </span>
        <span className="flex shrink-0 items-center -space-x-1" aria-label="People">
          {t.people.slice(0, 4).map((p) => (
            <PersonMark key={p} name={p} size={20} />
          ))}
        </span>
      </button>
    </li>
  );
}

/**
 * A channel: its threads the reader may read, newest first, and a composer that starts
 * a new one.
 */
export function ChannelPage({
  project,
  channel,
  me = "",
  handle = "",
  tick,
  agents,
  homes = noHomes,
  projects,
  root,
  workspaceName,
  canRun,
  onOpenProject,
  onOpenProjects,
  onOpenThread,
}: {
  project: string;
  channel: string;
  /** The reader's subject, whom the typeahead leaves out. */
  me?: string;
  /** How the platform names the reader, whom completion leaves out. */
  handle?: string;
  tick: number;
  agents: Revision[];
  /** Where each agent that lives in a project lives, by name. */
  homes?: Record<string, string>;
  projects: ProjectView[];
  root: ProjectView | null;
  workspaceName: string;
  canRun: boolean;
  onOpenProject: () => void;
  /** Every project: where a channel of a project that is not there leads back to. */
  onOpenProjects: () => void;
  onOpenThread: (id: string) => void;
}) {
  const [info, setInfo] = useState<Channel | null>(null);
  const [threads, setThreads] = useState<ThreadSummary[] | null>(null);
  const [next, setNext] = useState<string | null>(null);
  const [problem, setProblem] = useState<string | null>(null);
  // What is not there: the project, for the reader (a project they may not
  // see answers as one that does not exist), or the channel in it.
  const [missing, setMissing] = useState<"project" | "channel" | null>(null);
  const tags = useCompletion(project, agents, homes, topicsOf(projects, root, project), me, handle);
  const [seed, setSeed] = useState<ComposerSeed>();

  // biome-ignore lint/correctness/useExhaustiveDependencies: tick is the refresh signal
  useEffect(() => {
    let live = true;
    const gone = (e: unknown) => e instanceof ApiError && e.status === 404;
    coworking
      .channels(project)
      .then((cs) => {
        if (!live) return;
        const found = cs.find((c) => c.name === channel) ?? null;
        setInfo(found);
        setMissing(found ? null : "channel");
      })
      .catch((e) => {
        if (live && gone(e)) setMissing("project");
      });
    coworking
      .threads(project, channel)
      .then((p) => {
        if (!live) return;
        setThreads(p.threads);
        setNext(p.next);
      })
      .catch((e) => {
        if (!live) return;
        if (gone(e)) setMissing("project");
        else setProblem(e instanceof ApiError ? e.message : defaultCopy.failure.internal());
      });
    return () => {
      live = false;
    };
  }, [project, channel, tick]);

  const more = () => {
    if (!next) return;
    coworking
      .threads(project, channel, next)
      .then((p) => {
        setThreads((t) => [...(t ?? []), ...p.threads]);
        setNext(p.next);
      })
      .catch(() => {});
  };

  const where = projectTitle(projects, project, workspaceName);
  // Said as the project's own page says it, and nothing more: no channel,
  // no threads, no composer.
  if (missing === "project") {
    const p = defaultCopy.projects;
    return (
      <Page
        title={p.missing(project === "" ? "~" : project)}
        lede={p.missingHint}
        back={{ label: p.allProjects, onClick: onOpenProjects }}
      >
        {null}
      </Page>
    );
  }
  if (missing === "channel") {
    return (
      <Page
        title={words.missingChannel}
        lede={words.missingChannelHint(channel)}
        back={{ label: where, onClick: onOpenProject }}
      >
        {null}
      </Page>
    );
  }
  return (
    <Page
      title={words.channel(channel)}
      meta={
        <span className="inline-flex flex-wrap gap-x-3">
          {info?.title && <span>{info.title}</span>}
          <span>{where}</span>
        </span>
      }
      lede={info?.purpose}
      back={{ label: where, onClick: onOpenProject }}
    >
      <Problem message={problem} />
      {info?.archived && <p className="text-aui-xs text-aui-muted">{words.archived}</p>}
      {threads && threads.length === 0 && <Empty inline title={words.noThreads} />}
      {threads && threads.length > 0 && (
        <ul className="flex flex-col" aria-label="Threads">
          {threads.map((t) => (
            <ThreadRow key={t.id} t={t} onOpen={() => onOpenThread(t.id)} />
          ))}
        </ul>
      )}
      {next && (
        <button type="button" className={`${button} self-start`} onClick={more}>
          {words.moreThreads}
        </button>
      )}
      {/* Only a channel known to be there is posted in. */}
      {canRun && info && !info.archived && !postsIn(projects, project) && (
        <p className="text-aui-xs text-aui-muted">{words.viewerOnly}</p>
      )}
      {canRun && info && !info.archived && postsIn(projects, project) && (
        <RoomComposer
          seed={seed}
          placeholder={words.startThread}
          tags={tags}
          plus={{
            // The draft's mentions are the + menu's agents.
            shortcuts: [{ token: "agents", hint: defaultCopy.chat.slashAgents, pane: "agents" }],
            menu: (close, attach, leave, draft, pane, attachSaved) => (
              <PlusMenu
                initialPane={pane}
                agents={tags.agents}
                {...mentionPicks(draft, tags.agents, setSeed)}
                onAttach={attach}
                onAttachSaved={attachSaved}
                savedProject={project}
                onClose={close}
                onLeave={leave}
              />
            ),
          }}
          onPost={(text, _pick, uploads) =>
            // Started in a channel, a thread is shared there: the channel is where it was posted.
            coworking
              .start({
                project,
                channel,
                text,
                uploads,
                visibility: "shared",
              })
              .then((p) => {
                onOpenThread(p.thread.id);
                return p;
              })
          }
        />
      )}
    </Page>
  );
}

/** A project's channels, each opening its page, and a form for a new one. */
export function ChannelsTab({
  project,
  canWrite,
  onOpenChannel,
}: {
  project: string;
  canWrite: boolean;
  onOpenChannel: (channel: string) => void;
}) {
  const [channels, setChannels] = useState<Channel[] | null>(null);
  const [adding, setAdding] = useState(false);
  const [draft, setDraft] = useState({ name: "", title: "", purpose: "" });
  const [problem, setProblem] = useState<string | null>(null);
  const [reads, setReads] = useState(0);

  // biome-ignore lint/correctness/useExhaustiveDependencies: reads is the signal to read again
  useEffect(() => {
    let live = true;
    coworking
      .channels(project)
      .then((cs) => live && setChannels(cs))
      .catch(
        (e) =>
          live && setProblem(e instanceof ApiError ? e.message : defaultCopy.failure.internal()),
      );
    return () => {
      live = false;
    };
  }, [project, reads]);

  const create = () => {
    setProblem(null);
    coworking
      .createChannel(project, {
        name: draft.name.trim(),
        title: draft.title.trim() || undefined,
        purpose: draft.purpose.trim() || undefined,
      })
      .then(() => {
        setAdding(false);
        setDraft({ name: "", title: "", purpose: "" });
        setReads((n) => n + 1);
      })
      .catch((e) => setProblem(e instanceof ApiError ? e.message : words.failed.channel));
  };

  return (
    <section className="flex flex-col gap-4" aria-label={words.channels}>
      <div className="flex flex-wrap items-center justify-between gap-3">
        <p className="text-aui-sm text-aui-muted">{words.channelsLede}</p>
        {canWrite && !adding && (
          <button type="button" className={button} onClick={() => setAdding(true)}>
            {words.newChannel}
          </button>
        )}
      </div>
      <Problem message={problem} />
      {adding && (
        <form
          className="flex flex-col gap-3 rounded-aui border border-aui-border p-4"
          aria-label={words.channelForm.heading}
          onSubmit={(e) => {
            e.preventDefault();
            create();
          }}
        >
          <Label text={words.channelForm.name} hint={words.channelForm.nameHint}>
            <input
              className={field}
              value={draft.name}
              required
              maxLength={40}
              onChange={(e) => setDraft({ ...draft, name: e.target.value })}
            />
          </Label>
          <Label text={words.channelForm.title}>
            <input
              className={field}
              value={draft.title}
              maxLength={80}
              onChange={(e) => setDraft({ ...draft, title: e.target.value })}
            />
          </Label>
          <Label text={words.channelForm.purpose} hint={words.channelForm.purposeHint}>
            <input
              className={field}
              value={draft.purpose}
              maxLength={200}
              onChange={(e) => setDraft({ ...draft, purpose: e.target.value })}
            />
          </Label>
          <div className="flex gap-2">
            <button type="submit" className={primary} disabled={!draft.name.trim()}>
              {words.createChannel}
            </button>
            <button type="button" className={button} onClick={() => setAdding(false)}>
              {defaultCopy.projects.cancel}
            </button>
          </div>
        </form>
      )}
      {channels && (
        <ul className="flex flex-col" aria-label={words.channels}>
          {channels.map((c) => (
            <li key={c.name} className="flex items-center gap-3">
              <button
                type="button"
                onClick={() => onOpenChannel(c.name)}
                className="flex min-w-0 flex-1 flex-col rounded-aui px-3 py-2.5 text-left transition-colors hover:bg-aui-hover focus-visible:outline-2 focus-visible:outline-aui-accent"
              >
                <span className="text-aui-sm font-medium text-aui-fg">
                  {words.channel(c.name)}
                  {c.title && <span className="pl-2 font-normal text-aui-muted">{c.title}</span>}
                  {c.archived && (
                    <span className="pl-2 font-normal text-aui-muted">{words.archived}</span>
                  )}
                </span>
                {c.purpose && (
                  <span className="truncate text-aui-xs text-aui-muted">{c.purpose}</span>
                )}
                <span className="text-aui-xs text-aui-muted">{answersShort(c.answers)}</span>
                {c.slack && (
                  <span className="text-aui-xs text-aui-muted">
                    {words.boundTo(c.slack.client, c.slack.channel)}
                  </span>
                )}
              </button>
              {canWrite && c.name !== "general" && !c.archived && !c.managed && (
                <button
                  type="button"
                  className={button}
                  onClick={() =>
                    coworking
                      .archiveChannel(project, c.name)
                      .then(() => setReads((n) => n + 1))
                      .catch((e) =>
                        setProblem(
                          e instanceof ApiError ? e.message : defaultCopy.failure.internal(),
                        ),
                      )
                  }
                >
                  {words.archiveChannel}
                </button>
              )}
            </li>
          ))}
        </ul>
      )}
      {channels && channels.length <= 1 && <Empty inline title={words.noChannels} />}
    </section>
  );
}
