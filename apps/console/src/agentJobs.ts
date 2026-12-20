import type { AgentJob } from "../../../packages/client/src/generated/types.ts";

export type { AgentJob };

/**
 * Each agent's job, as GET /api/v1/agents marks it, the names the platform
 * provides (its `builtin`), and the workspace's default agent (RFC 0019). App
 * keeps them, and every picker reads them (workers.ts).
 */
export const crew: {
  jobs: Readonly<Record<string, AgentJob>>;
  builtin: readonly string[];
  fallback: string;
  actsOn: Readonly<Record<string, readonly string[]>>;
} = {
  jobs: {},
  builtin: [],
  fallback: "",
  actsOn: {},
};
export const crewListeners = new Set<() => void>();

/** Keep what the agents list said, or the workspace's default agent. */
export function keepCrew(next: Partial<typeof crew>): void {
  Object.assign(crew, next);
  for (const listener of crewListeners) listener();
}
