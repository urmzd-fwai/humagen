import { useSyncExternalStore } from "react";
import { type AgentJob, crew, crewListeners, keepCrew } from "./agentJobs.ts";
import { opening, type Revision } from "./api.ts";
import { workspaceCoordinator } from "./branding.ts";

/** Older servers still reject these jobs as workers. Current servers return specialist. */
const ROLES: ReadonlySet<AgentJob> = new Set<AgentJob>(["approval", "housekeeper", "skill_runner"]);

/** An agent's job, or undefined while the list has not said. */
export const agentJob = (name: string): AgentJob | undefined =>
  Object.hasOwn(crew.jobs, name) ? crew.jobs[name] : undefined;

/** Whether an agent is a platform role, which takes no work. */
export function isPlatformRole(name: string): boolean {
  const job = agentJob(name);
  return job !== undefined && ROLES.has(job);
}

/** The agents of `names` that may be given work: every one but a platform role, in order. */
export function workers(names: readonly string[]): string[] {
  return names.filter((name) => !isPlatformRole(name));
}

/** The entry agent: the one the list marks as the coordinator, else the branding's. */
export function entryOf(): string {
  return (
    Object.keys(crew.jobs).find((name) => crew.jobs[name] === "coordinator") ??
    workspaceCoordinator()
  );
}

/**
 * The agent a picker of `names` starts on: the workspace's default, else the
 * entry agent, else the first it offers. A platform role is never one.
 */
export function preferredWorker(names: readonly string[]): string {
  const offered = workers(names);
  for (const want of [crew.fallback, entryOf()]) if (want && offered.includes(want)) return want;
  return offered[0] ?? "";
}

/** Reads the agents list for a picker that reads its own: the names that may be given work. */
export async function readWorkers(): Promise<string[]> {
  const list = await opening<{ agents: Revision[]; jobs?: Record<string, AgentJob> }>(
    "/api/v1/agents",
  );
  if (list.jobs) keepCrew({ jobs: list.jobs });
  return workers(list.agents.map((agent) => agent.spec.name));
}

/** Each agent's job, kept current. */
export function useAgentJobs(): Readonly<Record<string, AgentJob>> {
  return useSyncExternalStore(
    (listener) => {
      crewListeners.add(listener);
      return () => crewListeners.delete(listener);
    },
    () => crew.jobs,
    () => crew.jobs,
  );
}
