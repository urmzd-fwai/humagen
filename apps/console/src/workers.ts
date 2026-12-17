import { useSyncExternalStore } from "react";
import { type AgentJob, crew, crewListeners, keepCrew } from "./agentJobs.ts";
import { opening, type Revision } from "./api.ts";
import { workspaceCoordinator } from "./branding.ts";

/** Older servers mark the platform roles by these jobs. */
const ROLES: ReadonlySet<AgentJob> = new Set<AgentJob>(["approval", "housekeeper", "skill_runner"]);

/**
 * The platform roles by name: the approval agent, the housekeeper and
 * skill-runner (internal/platform/builtin.go, use_skill.go). Current servers
 * mark them `specialist`, as they mark the platform's reviewers, so a role is
 * known by its name while the server's `builtin` list holds that name. Not
 * every built-in is a role: architect-reviewer takes work like any agent.
 */
const ROLE_NAMES: ReadonlySet<string> = new Set(["approver", "housekeeper", "skill-runner"]);

/** An agent's job, or undefined while the list has not said. */
export const agentJob = (name: string): AgentJob | undefined =>
  Object.hasOwn(crew.jobs, name) ? crew.jobs[name] : undefined;

/**
 * Whether an agent is a platform role, which takes no work: by its job on an
 * older server, by its built-in name on a current one. A workspace's own
 * agent that held the housekeeper's name first is `custom`, and takes work.
 */
export function isPlatformRole(name: string): boolean {
  const job = agentJob(name);
  if (job !== undefined && ROLES.has(job)) return true;
  return ROLE_NAMES.has(name) && crew.builtin.includes(name) && job !== "custom";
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
  const list = await opening<{
    agents: Revision[];
    jobs?: Record<string, AgentJob>;
    builtin?: string[];
  }>("/api/v1/agents");
  if (list.jobs) keepCrew({ jobs: list.jobs });
  if (list.builtin) keepCrew({ builtin: list.builtin });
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
