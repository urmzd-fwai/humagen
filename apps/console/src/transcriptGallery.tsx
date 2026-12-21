import { emptyTurn, type ResponseState, type Task, type Turn } from "@humagen/core";
import { responseStreams } from "@humagen/core/fixtures/responses";
import { WebSurface } from "@humagen/renderweb";
import {
  AgentMessage,
  CallThreadContext,
  InlineCallContext,
  RetryCallContext,
  Thread,
  turnRetryLabel,
  UserMessage,
} from "@humagen/web";
import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import events from "./agentsTrial.jsonl?raw";
import deploy from "./deployTrace.json?raw";
import { traceEvents } from "./responseSource.ts";
import "@humagen/renderweb/fonts.css";
import "./styles.css";
import { defaultCopy } from "@humagen/components";
import { ActiveRuns } from "./ActiveRuns.tsx";
import type { Run } from "./adapter.ts";
import { setEntryAgent, workspaceCoordinator } from "./branding.ts";
import { callThreadsOf, inlineCallsOf } from "./MessageRefs.tsx";
import { galleryResponse, type TranscriptScene, transcriptScenes } from "./transcript.fixtures.ts";
import { AgentMark, AgentTint, setAgentHues } from "./ui.tsx";

/**
 * A conversation transcript, one scene at a time, drawn from fixtures alone:
 * `?scene=failed|connect|refs|tools|running|thinking|retried|graph|graph-long|parallel|nested|trace|agents` and
 * `?theme=light|dark`. The last four replay recorded responses.
 * `?scene=active-runs` checks the compact retry row in a dock.
 * Select an ordinary call to open its drawer. Open
 * /transcript-gallery.html on the dev server. It calls nothing on the
 * platform and is not part of the built console; the screen captures of
 * this change are taken from it.
 */
setAgentHues({
  humagen: 12,
  "github-reviewer": 48,
  ops: 202,
  scout: 32,
  forge: 290,
  scribe: 180,
  pulse: 345,
  quill: 85,
  atlas: 235,
});
// The default agent, as the workspace's branding names it.
setEntryAgent("humagen", "Humagen");

const params = new URLSearchParams(window.location.search);
const theme = params.get("theme") === "light" ? "light" : "dark";
document.documentElement.dataset.theme = theme;
const sceneName = params.get("scene") ?? "failed";
const scene = sceneName as TranscriptScene;

/**
 * A recorded response as the turn a session shows: the answering agent's own
 * words and steps in order, and a call for each agent it brought in. Calls
 * with no words or steps between them started together.
 */
function turnOf(state: ResponseState, base: Turn): Turn {
  let text = "";
  const tasks: Task[] = [];
  const started = Date.parse("2026-11-21T15:00:00Z");
  let wave = 0;
  let last: "call" | "other" = "other";
  for (const b of state.content) {
    if (b.type === "text") {
      text += (text ? "\n\n" : "") + b.text;
      last = "other";
      continue;
    }
    if (b.type !== "tool") continue;
    const done = b.status === "done";
    const status: Task["status"] =
      b.status === "error"
        ? "error"
        : done
          ? "complete"
          : b.status === "running"
            ? "in_progress"
            : "waiting";
    if (b.kind === "agent") {
      if (last !== "call") wave++;
      last = "call";
      tasks.push({
        id: b.id,
        title: b.agent ?? b.name,
        tool: "call_agent",
        status,
        input: JSON.stringify({
          agent: b.agent,
          title: b.title,
          brief: sceneName === "agents" ? b.title : undefined,
        }),
        output: b.result?.text,
        durationMs: b.elapsedMs,
        startedAt: new Date(started + wave * 600_000).toISOString(),
        subagent: { name: b.agent ?? b.name, runId: b.runId, durationMs: b.elapsedMs },
        at: text.length,
      });
      continue;
    }
    last = "other";
    tasks.push({
      id: b.id,
      title: b.title ?? b.name,
      tool: b.name,
      status,
      input: JSON.stringify(b.input),
      output: b.result?.text,
      durationMs: b.elapsedMs,
      at: text.length,
    });
  }
  return {
    ...base,
    id: state.id || "recorded",
    agent: { ...base.agent, name: state.agent ?? base.agent.name },
    text,
    tasks,
    thoughts: [],
    status: state.status === "running" ? "working" : "done",
    durationMs: state.tMs,
  };
}

const recorded = {
  // Captured from tracedDeploy in internal/platform/message_trace_test.go with the offline provider.
  trace: { ask: "Why did the deploy fail last night?", events: traceEvents(JSON.parse(deploy)) },
  agents: {
    ask: "Review the remaining pull requests and fix the conflicts before merging.",
    events: events
      .trim()
      .split("\n")
      .map((line) => JSON.parse(line)),
  },
  parallel: {
    ask: "Plan the launch: research why teams self-host, and draft the note.",
    events: responseStreams.parallelAgents,
  },
  nested: { ask: "Roll the fix out to production.", events: responseStreams.nestedApproval },
} as const;
const record = recorded[sceneName as keyof typeof recorded];
const recordedState = record ? galleryResponse(record.events) : undefined;
const shown = recordedState
  ? {
      ask: record.ask,
      turn: () => turnOf(recordedState, transcriptScenes.tools.turn()),
    }
  : (transcriptScenes[scene] ?? transcriptScenes.failed);

function Transcript() {
  const turn = shown.turn();
  return (
    <main className="h-full overflow-y-auto bg-aui-bg">
      <div className="mx-auto flex w-full max-w-3xl flex-col gap-6 px-4 py-6">
        <div className="self-end">
          <UserMessage text={shown.ask} />
        </div>
        <div>
          <WebSurface>
            <AgentTint name={turn.agent.name}>
              <RetryCallContext.Provider value={{ ask: async () => {} }}>
                <CallThreadContext.Provider
                  value={recordedState ? callThreadsOf(recordedState) : null}
                >
                  <InlineCallContext.Provider
                    value={recordedState ? inlineCallsOf(recordedState) : null}
                  >
                    <AgentMessage
                      turn={turn}
                      coordinator={turn.agent.name === workspaceCoordinator()}
                      DelegateMark={AgentMark}
                      disclaimer={false}
                      activity={false}
                    />
                  </InlineCallContext.Provider>
                </CallThreadContext.Provider>
              </RetryCallContext.Provider>
            </AgentTint>
          </WebSurface>
        </div>
      </div>
    </main>
  );
}

/** A real dock with two active runs, including the longest retry wording. */
function RetryDock() {
  const at = "2026-12-16T12:00:00Z";
  const run: Run = {
    id: "retry-dock",
    root: "retry-dock",
    tenant: "gallery",
    agent: "github-reviewer",
    rev: 1,
    origin: "console",
    text: "Check the PR and write a long report of all remaining issues",
    depth: 0,
    thread: "",
    lease: 0,
    granted: 0,
    calls: 0,
    status: "running",
    created_at: at,
    updated_at: at,
  };
  const turn: Turn = {
    ...emptyTurn(run.id, { name: run.agent }),
    status: "working",
    // Twelve failed tries with no budget known: the longest retry wording.
    tries: Array.from({ length: 12 }, (_, i) => ({
      attempt: i + 1,
      error: "provider unavailable",
    })),
  };
  const label = turnRetryLabel(turn, defaultCopy) ?? "";
  const other = { ...run, id: "other", root: "other", agent: "scout", text: "Read the source" };
  return (
    <main className="@container/conversation flex h-full min-w-0 flex-col bg-aui-bg">
      <WebSurface className="flex min-h-0 flex-1 flex-col">
        <Thread
          className="flex-1"
          column="mx-auto w-full max-w-4xl px-4"
          footer={
            <div className="mx-auto w-full max-w-4xl px-4 pb-3">
              <ActiveRuns runs={[run, other]} retryLabels={new Map([[run.id, label]])} canStop />
            </div>
          }
        >
          <article data-turn-id={run.id}>
            <AgentMessage
              turn={turn}
              coordinator={turn.agent.name === workspaceCoordinator()}
              DelegateMark={AgentMark}
              disclaimer={false}
              activity={false}
            />
          </article>
        </Thread>
      </WebSurface>
    </main>
  );
}

const root = document.getElementById("root");
if (root)
  createRoot(root).render(
    <StrictMode>{sceneName === "active-runs" ? <RetryDock /> : <Transcript />}</StrictMode>,
  );
