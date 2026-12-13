import { defaultCopy } from "@humagen/components";
import { type ReactNode, useState } from "react";
import type {
  AgentSession,
  AgentSessionSummary,
  SessionPostInput,
} from "../../../packages/client/src/generated/types.ts";
import { call } from "./api.ts";
import { agentShown } from "./branding.ts";
import { Page, Problem, primary } from "./ui.tsx";

/** The helper that builds agents with you: the entry agent, which took over from the builder. */
export const BUILDER_AGENT = "humagen";

const words = defaultCopy.agentSettings;

/**
 * An agent's named builder session, which stays available for later changes
 * and evals. A brief is the person's own message to the builder (Draft a
 * Fix): it is posted in the session when the session exists, and starts it
 * when it does not.
 */
export async function builderSession(name?: string, brief?: string): Promise<string> {
  const label = name ? `manage-${name}` : undefined;
  if (label) {
    let after: string | undefined;
    do {
      const query = new URLSearchParams({ agent: BUILDER_AGENT, mine: "true", limit: "100" });
      if (after) query.set("after", after);
      const page = await call<{ sessions: AgentSessionSummary[]; next?: string }>(
        "GET",
        `/api/v1/sessions?${query}`,
      );
      const existing = page.sessions.find((session) => session.label === label);
      if (existing) {
        if (brief)
          await call<AgentSession>(
            "POST",
            `/api/v1/sessions/${encodeURIComponent(existing.id)}/messages`,
            { text: brief } satisfies SessionPostInput,
          );
        return existing.id;
      }
      if (page.next === after) break;
      after = page.next;
    } while (after);
  }
  const session = await call<AgentSession>("POST", "/api/v1/sessions", {
    agent: BUILDER_AGENT,
    ...(label ? { label } : {}),
    text:
      brief ??
      (name
        ? `Help me manage @${name}. Review its current health and eval results. Ask what I want to change before proposing edits; apply changes only after approval.`
        : "Help me create an agent. Ask me what its job should be, one question at a time. Preview the prompt, tools, connections and eval results before asking for approval."),
  });
  return session.id;
}

/**
 * Start, or open again, the session in which the builder changes an agent
 * with the person (Edit with Humagen), or makes a new one (New agent). The
 * builder is named as the workspace shows the entry agent.
 */
export function BuilderButton({
  name,
  onOpen,
  children,
  className = primary,
}: {
  name?: string;
  onOpen: (id: string) => void;
  children?: ReactNode;
  className?: string;
}) {
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const builder = agentShown(BUILDER_AGENT);
  const start = async () => {
    if (busy) return;
    setBusy(true);
    setProblem("");
    try {
      onOpen(await builderSession(name));
    } catch (error) {
      setProblem(error instanceof Error ? error.message : words.editFailed(builder));
    } finally {
      setBusy(false);
    }
  };
  return (
    <div className="flex min-w-0 flex-col gap-2">
      <button type="button" className={className} disabled={busy} onClick={() => void start()}>
        {busy
          ? words.opening(builder)
          : (children ?? (name ? words.editWith(builder) : "New agent"))}
      </button>
      <Problem message={problem} />
    </div>
  );
}

/** Compatibility addresses remain explicit entry points and never save an agent on navigation. */
export function AgentBuilderStart({
  name,
  onOpen,
}: {
  name?: string;
  onOpen: (id: string) => void;
}) {
  return (
    <Page
      title={name ? words.editTitle(name) : "New agent"}
      lede={words.editLede(agentShown(BUILDER_AGENT))}
    >
      <BuilderButton name={name} onOpen={onOpen} />
    </Page>
  );
}
