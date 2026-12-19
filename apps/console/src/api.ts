import { type AnswerRequest, answerPath, recordedApproval } from "@humagen/adapter/question";
import type {
  AgentHome,
  AgentJob,
  AgentLook,
  AgentLookView,
  AgentMemorySettings,
  AgentReadiness,
  AgentSession,
  AgentSetup,
  AgentSetupPlan,
  AgentSkillDefaults,
  AgentSkillDefaultsUpdate,
  AgentSlackApp,
  AnalyticsBucket,
  AnalyticsGroup,
  AuditRecord,
  AutomationRules,
  Branding,
  ContextLoaded,
  ContinueImportedDocumentBody,
  DriveVersion,
  EvalCandidate,
  EvalCandidatePage,
  EventSetting,
  Note as GeneratedNote,
  GitHubAutomation,
  Health as HealthReport,
  KnowledgeLifecycle,
  KnowledgeSourceConfig,
  LibraryScope,
  LibrarySkill,
  LibrarySkillDefinition,
  MemoryAnswer,
  MemoryFile,
  MemoryFiles,
  MemoryRestoreInput,
  MentionItem,
  MentionKind,
  NativeNotification,
  NoteInput,
  Person,
  PersonalPreferences,
  PersonContext,
  PersonContextInput,
  PersonToolServer,
  PlacementPreview,
  ProjectAgentsInput,
  ProjectAgentsView,
  ProjectChange,
  ProjectContext,
  ProjectDetail,
  ProjectEntry,
  ProjectInput,
  ProjectKnowledge,
  ProjectLimitInput,
  ProjectMembers,
  ProjectRollup,
  ProjectSkillRef,
  ProjectTemplate,
  ProjectUpdate,
  ProjectView,
  RoleGrant,
  RoomPage,
  SessionPostInput,
  SkillUsage,
  SourceDependencies,
  StoreInstall,
  StorePackage,
  StoreRemoval,
  ThreadCommand,
  ThreadFollowup,
  ThreadImport,
  ThreadShare,
  ThreadUsage,
  VoiceSettings,
  VoiceTranscript,
  WaitingPerson,
} from "../../../packages/client/src/generated/types.ts";
import type { Run, RunEvent } from "./adapter.ts";
import { takeEarly } from "./early.ts";
import { problemCode, problemDetail } from "./problem.ts";
import { sessionPage, sessionPosted } from "./sessionAdapter.ts";
import { track } from "./transition.ts";

// The project tree's shapes are the generated client's own, from
// api/openapi.yaml, so this file cannot drift from the contract on them.
export type {
  AgentHome,
  AgentLook,
  AgentLookView,
  AgentOffer,
  AgentPlace,
  AgentSlackApp,
  Branding,
  ContextLayer,
  DefaultResolved,
  EventSetting,
  Person,
  PersonContext,
  PersonContextInput,
  PersonToolServer,
  Project,
  ProjectAccess,
  ProjectAccount,
  ProjectAgentsInput,
  ProjectAgentsView,
  ProjectChange,
  ProjectContext,
  ProjectDetail,
  ProjectEntry,
  ProjectInput,
  ProjectKind,
  ProjectKindSpec,
  ProjectKnowledge,
  ProjectKnowledgeSource,
  ProjectLimit,
  ProjectLimitInput,
  ProjectMember,
  ProjectMembers,
  ProjectRole,
  ProjectRollup,
  ProjectStep,
  ProjectTemplate,
  ProjectUpdate,
  ProjectView,
  SourceDependencies,
  StoreAgent,
  StorePackage,
  ThreadFollowup,
} from "../../../packages/client/src/generated/types.ts";

import { openStream } from "./stream.ts";

/** What the caller may do on a project: their permission and their role together. */
export type ProjectAction = ProjectView["actions"][number];

/** Which memory tree a files request is about: your own, a project's or an agent's. */
export type MemoryTreeRef = Pick<MemoryRestoreInput, "scope" | "project" | "agent">;

/** A memory tree and the rest of a request's query. A zero or empty value is left out. */
function memoryTreeQuery(at: MemoryTreeRef, rest: Record<string, string | number>): string {
  const q = new URLSearchParams({ scope: at.scope });
  if (at.project) q.set("project", at.project);
  if (at.agent) q.set("agent", at.agent);
  for (const [key, value] of Object.entries(rest)) if (value) q.set(key, String(value));
  return q.toString();
}

export class ApiError extends Error {
  constructor(
    readonly status: number,
    message: string,
    /** Which failure it is: the problem's `code`. The words may change, this does not. */
    readonly code?: string,
  ) {
    super(message);
  }
}

/** The ApiError of a failed response, from its body. */
export function apiError(
  status: number,
  body: unknown,
  fallback = `Request failed (${status})`,
): ApiError {
  return new ApiError(status, problemDetail(body) ?? fallback, problemCode(body));
}

export interface Principal {
  subject: string;
  tenant: string;
  kind: "user" | "machine";
  name?: string;
  email?: string;
  roles?: string[];
}

export interface Me {
  personal_project?: string;
  welcome_announcement?: string;
  email_notifications_available?: boolean;
  principal: Principal;
  permissions: string[];
  /** The caller is an admin in a workspace nobody has set up yet. */
  first_admin?: boolean;
  /** How threads and participants name the caller: their handle, or a subject holding no address. */
  handle?: string;
  /** The caller has no name of their own, and Set up asks for one. */
  ask_name?: boolean;
  /** Under development sign-in, the server's `git config user.name`, offered while `ask_name`. */
  suggested_name?: string;
  /** Whether the workspace's agents can answer now, and if not the first thing in the way. */
  ready?: AgentReadiness;
}

export type { AgentReadiness, RoleGrant, WaitingPerson };

export interface ModelRef {
  provider: string;
  model: string;
  /** The reasoning effort this model answers at; none runs it at its default. */
  effort?: string;
}

/** A workspace's named, ordered list of models and when a call moves down it. */
export interface ModelPolicy {
  name: string;
  description?: string;
  models: ModelRef[];
  fallback_on?: string[];
}

export interface AgentSpec {
  name: string;
  description?: string;
  model: string;
  provider: string;
  /** Tried in order when the primary model fails with an error another model could get past. */
  fallbacks?: ModelRef[];
  /** Which errors move a call to the next fallback. Absent means any recoverable error. */
  fallback_on?: string[];
  /** How hard the first model thinks, such as low, medium or high. Sent only where that model takes it. */
  effort?: string;
  system_prompt: string;
  tools?: string[];
  sources?: { name: string; uri: string }[];
  access?: { spawn?: string[]; workspace_areas?: string[] };
  /** Tools whose every call waits for a person to approve it. */
  approvals?: string[];
  /** When set, the only people who may approve: subjects, or roles as `role:<name>`. */
  approvers?: string[];
  /** Lets the person who asked approve their own call. */
  self_approval?: boolean;
  /** Runs only when a message names it; never asked about untagged messages. */
  tagged_only?: boolean;
  /** When set, the only people who may answer a question the agent asks. */
  answerers?: string[];
  /** Library skills it may load as sub-agents. */
  skills?: { loadable?: string[] };
  /** How its reviews decide; absent is never and error. */
  review?: { approve?: "never" | "when_clean"; block_on?: "error" | "warning" | "info" };
}

export interface Revision {
  /** The platform package it comes from, the version it is based on, and the latest. */
  package?: { name: string; version: string; latest: string };
  /** Someone in the workspace changed it from its package's version. */
  customized?: boolean;
  /** It was customized from an older version of its package than the latest. */
  update_available?: boolean;
  spec: AgentSpec;
  rev: number;
  hash: string;
  created_at: string;
  created_by: string;
  /** What whoever saved it is called. Shown in place of `created_by`, the subject. */
  created_by_name?: string;
}

export interface Schedule {
  name: string;
  expression: string;
  agent: string;
  text: string;
  /** Files every run the schedule raises under a project. */
  project?: string;
  /** What the schedule is for, at most 500 characters. The agent is not shown it. */
  description?: string;
  /**
   * Where the answer of each run goes: a Slack channel or a GitHub issue,
   * through the connection deliver_client names, at deliver_to. Older
   * schedules may say inbox or project. Absent, it stays in its session.
   */
  deliver?: "slack" | "github" | "inbox" | "project";
  /** The Slack or GitHub connection a slack or github delivery goes out through. */
  deliver_client?: string;
  /** A Slack channel id, or a GitHub issue as owner/repo#number. */
  deliver_to?: string;
  /** The IANA zone the expression is read in. */
  timezone?: string;
  agent_posts?: string;
}

/**
 * The body of PUT /api/v1/schedules/{name}: everything but the name, which
 * cannot change. Fields left out are cleared, not kept.
 */
export type ScheduleEdit = Omit<Schedule, "name">;

/** A schedule plus what makes it trustworthy: state, next fires, recent runs. */
export interface ScheduleView extends Schedule {
  paused: boolean;
  /** "file" while the platform file declares it: run and pause it here, change it in the file. */
  managed?: "file";
  created_by?: string;
  /** What the person who made it is called. Shown in place of `created_by`, the subject. */
  created_by_name?: string;
  /** Who last edited the schedule, and when. Absent until it is edited. */
  updated_by?: string;
  updated_at?: string;
  next: string[];
  recent: Run[];
}

/** Analytics fields come directly from the generated contract. */
export type Group = Omit<AnalyticsGroup, "usage"> & { usage?: AnalyticsGroup["usage"] };
export type Bucket = AnalyticsBucket;

export interface Summary {
  since: string;
  until: string;
  bucket_ns: number;
  total: Group;
  buckets: Bucket[];
  by_agent: Group[];
  by_origin: Group[];
  slowest: Run[] | null;
  delegated: number;
}

export interface Entry {
  seq: number;
  run_id: string;
  agent: string;
  rev: number;
  origin: string;
  /** The event's type, such as `run.completed.v1`. */
  type: string;
  at: string;
  detail?: string;
}

export interface Span {
  run_id: string;
  agent: string;
  kind: "run" | "attempt" | "tool" | "output" | "parked";
  name: string;
  start: string;
  end?: string;
  error?: string;
}

/** Every kind a rule can have. `budget` alerts come from billing policies, never from a rule. */
export type AlertKind = "run_failed" | "failure_rate" | "slow_run" | "eval_below" | "spend";

/** A rule: what it watches, how serious it is, and who hears about it. */
export interface AlertRule {
  name: string;
  kind: AlertKind;
  /** What the rule is for, at most 500 characters. */
  description?: string;
  /** Only this agent's runs. Absent means every agent. */
  agent?: string;
  /** Only runs filed under this project. Narrows together with agent. Not for eval_below. */
  project?: string;
  severity: "warning" | "critical";
  /** A percentage for failure_rate and eval_below, seconds for slow_run. Not for spend. */
  threshold?: number;
  /** For spend only, and required by it: the cost in micro-USD at which it fires. */
  threshold_micros?: number;
  /** How far back failure_rate and spend look, up to 30 days. */
  window_seconds?: number;
  min_runs?: number;
  /** Quiet for this long after raising, acknowledged or not, up to 30 days. */
  cooldown_seconds?: number;
  /** A paused rule is not evaluated. Absent means enabled. */
  paused?: boolean;
  /**
   * Who the inbox message is for: subjects, and roles as "role:<name>".
   * Absent or empty means everyone who may read alerts.
   */
  notify?: string[];
  created_by?: string;
  /** What the person who made it is called. Shown in place of `created_by`, the subject. */
  created_by_name?: string;
  created_at?: string;
  /** Who last replaced the rule, and when. Absent until it is replaced. */
  updated_by?: string;
  updated_at?: string;
}

/** Kept for callers: a rule of any kind is an AlertRule. */
export type AlertRuleConfig = AlertRule;

/**
 * The body of PUT /api/v1/alert-rules/{name}: the whole rule but its name, which
 * cannot change. Fields left out are cleared, not kept. The server sets who
 * created and updated it.
 */
export type AlertRuleEdit = Omit<
  AlertRuleConfig,
  "name" | "created_by" | "created_by_name" | "created_at" | "updated_by" | "updated_at"
>;

export interface Alert {
  id: string;
  rule: string;
  kind: AlertRule["kind"];
  severity: AlertRule["severity"];
  agent?: string;
  /** The project of the run that raised the alert, if any. */
  project?: string;
  run_id?: string;
  suite?: string;
  title: string;
  body?: string;
  at: string;
  acked_by?: string;
  /** What whoever acknowledged it is called. Shown in place of `acked_by`, the subject. */
  acked_by_name?: string;
  acked_at?: string;
}

import type {
  DecideSourceLinkSuggestionBody,
  SourceLinkRule as GeneratedSourceLinkRule,
  SourceLinkSuggestion as GeneratedSourceLinkSuggestion,
  KnowledgeAttachment,
  KnowledgeResource,
  ListKnowledgeAttachmentsResponse,
  ListKnowledgeResourcesResponse,
  ListSourceLinkSuggestionsResponse,
  SourceLinkMatch,
  SourceLinkResource,
} from "../../../packages/client/src/generated/types.ts";
export type SourceResource = KnowledgeResource;
export type SourceConfiguration = KnowledgeSourceConfig;
export type SourceLinkRule = GeneratedSourceLinkRule;
export type SourceRuleResource = SourceLinkResource;
export type SourceRuleMatch = SourceLinkMatch;

import type {
  ClientCapabilityPolicy,
  InstallationCapabilities,
  ListClientBindingsResponse,
  PutClientCapabilitiesBodyPart2,
  SlackBinding,
} from "../../../packages/client/src/generated/types.ts";
export type BridgeDirection = NonNullable<SlackBinding["direction"]>;
export type ClientCapabilities = InstallationCapabilities;
export type ClientCapabilityInput = ClientCapabilityPolicy & PutClientCapabilitiesBodyPart2;

export type SourceLinkSuggestion = GeneratedSourceLinkSuggestion;

export type SourceAttachment = KnowledgeAttachment;

export interface Source {
  lifecycle?: KnowledgeLifecycle;
  name: string;
  description?: string;
  documents: number;
  passages: number;
  /** Documents held but left out of search. */
  excluded: number;
  variants: { name: string; excluded: string[] }[];
  updated_at: string;
}

export interface Doc {
  id: string;
  title: string;
  uri?: string;
  bytes: number;
  passages: number;
  excluded: boolean;
  added_by?: string;
  added_at: string;
  /** The revision's digest; absent on a document kept before digests were. */
  digest?: string;
  /** The size of the imported session's structure kept with this revision. */
  structure_bytes?: number;
  /** That structure's digest, when the write that kept it recorded one. */
  structure_digest?: string;
}

export interface Hit {
  mode?: "indexed" | "live";
  source: string;
  document_id: string;
  title: string;
  uri?: string;
  index: number;
  text: string;
  score: number;
}

export interface ThreadSummary {
  id: string;
  title: string;
  /** The title is a name, not just the first message. */
  named: boolean;
  /** Who gave the title: the start of the first message until a short generated name replaces it, or a person. */
  title_source?: TitleSource;
  origin: string;
  project?: string;
  /** The project's channel it is in, `general` when its runs name none. */
  channel: string;
  agents: string[];
  /** The people who asked or posted in it, by subject. */
  people: string[];
  visibility: "shared" | "private";
  /** How many messages people have posted in it. */
  messages: number;
  /** Where it started when not the console or the API; its runs' origin cannot say a Slack thread. */
  source?: "slack" | "slack_dm" | "github" | "scheduled";
  /** On a session listing: the reader takes part in a session someone else started. */
  joined?: boolean;
  /**
   * On a session listing: what the latest parked run waits on, and whether it
   * asks the reader. waiting_on_you is always sent; a missing one reads as not.
   * waiting_unknown says it waits and the listing could not tell whether on
   * the reader: neither "you" nor "someone else" is then said.
   */
  waiting_for?: string;
  waiting_kind?: "approval" | "question";
  waiting_on_you?: boolean;
  waiting_unknown?: boolean;
  /** On a session listing: why the latest turn failed, when it did. */
  failure?: string;
  turns: number;
  branches: number;
  active: number;
  /** How many of its runs are parked on a person: an approval or a question. Counted in active too. */
  waiting?: number;
  failed: number;
  /** The first line of the latest thing said in it. */
  last?: string;
  /** Who said it: an agent's name when last_agent, else a person's handle. */
  last_by?: string;
  last_agent?: boolean;
  created_at: string;
  updated_at: string;
}

/**
 * What one person marked on the conversations they read: archived for them
 * alone, when they last read each, and the tips they dismissed.
 */
export interface Marks {
  archived: string[];
  read: Record<string, string>;
  tips: string[];
  /** Home next steps dismissed, by run. */
  steps?: string[];
  /** When they first marked anything. A conversation unchanged since reads as read. */
  since?: string;
}

/** A provider kind an administrator may set up. */
export type ModelProviderKind = "anthropic" | "fireworks" | "google" | "openai";

/** A provider agents may run on: the deployment's, or one the workspace set up. */
export interface ModelProviderChoice {
  name: string;
  declared: boolean;
  kind?: ModelProviderKind;
  source?: "deployment" | "workspace";
}

/** Where a google provider's calls go on Vertex AI. */
export interface VertexLocation {
  project: string;
  location: string;
}

/** A model provider the workspace's administrators set up. Its key is never returned. */
export interface ModelProvider {
  name: string;
  kind: ModelProviderKind;
  /** Configured and kept with its key, but unavailable to agents. */
  disabled?: boolean;
  base_url?: string;
  vertex?: VertexLocation;
  /** The key's env:NAME reference, when it is one. */
  key_ref?: string;
  /** A value is kept for it in the secret store. */
  key_stored?: boolean;
  added_by?: string;
  added_at?: string;
}

/** A provider as an administrator writes it: a key as a value or a reference, or neither to keep it. */
export interface ModelProviderInput {
  kind: ModelProviderKind;
  base_url?: string;
  vertex?: VertexLocation;
  key_ref?: string;
  key?: string;
}

export interface ModelProviderSetup {
  providers: ModelProviderChoice[];
  kinds: ModelProviderKind[];
  /** The workspace's own providers, for someone who may manage them. */
  workspace?: ModelProvider[];
  /** For someone who may manage them, the model key variables a provider may name, such as `env:ANTHROPIC_API_KEY`. */
  key_refs?: string[];
}

/** A provider's answer to a check, as a health component. */
export interface ModelProviderCheck {
  id: string;
  name: string;
  status: "operational" | "degraded" | "down";
  detail?: string;
  latency_ms: number;
}

/** One agent's answer to whether it would take a message that names no agent. */
export interface JoinDecision {
  agent: string;
  join: boolean;
  reason: string;
}

/**
 * Workspace settings. Who answers a message that tags no agent is not one of
 * them: it is the workspace's default, on the root's agents.
 */
/** Who asks agents to join a message naming none. */
export interface RouterSettings {
  enabled: boolean;
  provider: string;
  model: string;
}

export interface Settings {
  history: "recent" | "none";
  history_limit: number;
  title_agent: string;
  memory_agent: string;
  triage_agent: string;
  automation_rules?: AutomationRules;
  memory_auto_approve: boolean;
  workspace_name?: string;
  /** Named model lists agents run on with provider "policy". */
  model_policies?: ModelPolicy[];
  /** The model providers the workspace's administrators set up, with no key. */
  model_providers?: ModelProvider[];
  router: RouterSettings;
  /** Set once by the server when an admin first saves settings. */
  setup_at?: string;
  setup_by?: string;
  events?: Record<string, EventSetting>;
}

/** A proposed memory, for an agent or for a project. */
export interface Proposal {
  agent?: string;
  project?: string;
  note: Note;
}

export interface PolicyScope {
  kind: "tenant" | "project" | "agent" | "client";
  name?: string;
}

/** The limits for one scope. A limit of 0 or absent means the scope sets none. */
export interface Policy {
  scope: PolicyScope;
  period: "day" | "month";
  max_runs?: number;
  max_concurrent?: number;
  /** Micro-USD a period, enforced. Only money priced in US dollars counts. */
  spend_limit?: number;
  max_lease?: number;
  /** Model tokens a period, enforced, priced or not. */
  max_tokens?: number;
  warn_at?: number;
  action: "block" | "approve";
  /** Maximum micro-USD over-budget grant when action is "approve". */
  max_grant?: number;
  /** Maximum model tokens over-budget grant when action is "approve". */
  max_grant_tokens?: number;
  /** Who set it. Absent is an admin; "owner" is a tighten-only limit a project's owner set. */
  authority?: "admin" | "owner";
  version: number;
  updated_by?: string;
  /** What whoever last changed it is called. Shown in place of `updated_by`, the subject. */
  updated_by_name?: string;
  updated_at: string;
}

/** Where one of a client's secrets is. The secret itself is never sent. */
export interface SecretRef {
  set: boolean;
  /** "env:NAME" when the secret lives in the server's environment. */
  ref?: string;
}

/** A Slack app or GitHub installation the workspace answers through. */
export interface Client {
  id: string;
  name: string;
  surface: "slack" | "github";
  identity: { app_id?: string; team?: string; installation?: string; owners?: string[] };
  credentials: { token: SecretRef; signing_secret: SecretRef };
  default_agent?: string;
  /** The agents it may route to besides its default. "*" alone means any. */
  agents?: string[];
  bots?: Record<string, string>;
  slack?: {
    sessions?: boolean;
    commands?: { name: string; description: string; argument_hint?: string }[];
    people?: Record<string, string>;
  };
  github?: {
    automations?: GitHubAutomation[];
    /** Automatic review of pull requests: on unless switched off, per repository too. */
    auto_review?: { enabled?: boolean; repositories?: Record<string, boolean> };
    checks?: boolean;
    guides?: boolean;
    mutations?: boolean;
    read_repositories?: string[];
    action_repositories?: string[];
    /** The app's own login. Once humagen's GitHub connector reads it, a comment that mentions it and names no agent is answered by the default; until then it changes nothing. */
    login?: string;
    people?: Record<string, string>;
  };
  /** Where the client files threads it starts outside a bound channel. Absent, the workspace's general. */
  home?: { project: string; channel?: string };
  enabled: boolean;
  /** Set on a client the server's configuration owns and the API cannot change. */
  managed?: string;
  version: number;
  /** The client's own policy, set through the policies API with a client scope. */
  limits?: Policy;
}

export interface ClientCaps {
  max: number;
  max_per_surface: number;
}

/** A new workspace client. Credential values are written once and never returned. */
export type ClientCreateInput = Pick<
  Client,
  "id" | "name" | "surface" | "identity" | "default_agent" | "agents" | "enabled"
> & {
  slack?: Client["slack"];
  github?: Client["github"];
  credentials: { token: ToolCredentialInput; signing_secret: ToolCredentialInput };
};

import type {
  CatalogConnector,
  CatalogConnectorView,
  CatalogEntry,
  CatalogLoginInput,
  CatalogPage,
  Corpus,
  CorpusChange,
  CorpusCreate,
  CorpusHit,
  CorpusMember,
  CorpusMemberRef,
  CorpusReader,
  CorpusSearch,
  CorpusSearchWarning,
  GraphNodeView,
  GraphView,
  OwnerAction,
  SnowflakeSetupInput,
} from "../../../packages/client/src/generated/types.ts";
export type { CatalogConnector, CatalogConnectorView, CatalogEntry, CatalogPage };
export type {
  CatalogLoginInput,
  Corpus,
  CorpusChange,
  CorpusCreate,
  CorpusHit,
  CorpusMember,
  CorpusMemberRef,
  CorpusReader,
  CorpusSearch,
  CorpusSearchWarning,
  GraphNodeView,
  GraphView,
  OwnerAction,
  SnowflakeSetupInput,
};

const corpusPath = (name: string) => `/api/v1/corpora/${encodeURIComponent(name)}`;

export interface Measure {
  used: number;
  limit: number;
  projected?: number;
}

/** One policy and where its scope stands against it. */
export interface ScopeUsage {
  scope: PolicyScope;
  period: "day" | "month";
  period_start: string;
  period_end: string;
  version: number;
  warn_at: number;
  action: "block" | "approve";
  runs: Measure;
  concurrent: Measure;
  /** Micro-USD priced in US dollars. A lower bound when calls had no price or another currency. */
  spend: Measure & {
    metered: boolean;
    unpriced_calls: number;
    other_costs?: { micros: number; currency: string }[];
  };
  tokens: Measure;
  max_lease: number;
  state: "ok" | "warn" | "over";
}

export interface PolicyChange {
  scope: PolicyScope;
  by: string;
  /** What whoever made the change is called. Shown in place of `by`, the subject. */
  by_name?: string;
  at: string;
  before?: Policy;
  after?: Policy;
}

export type Note = GeneratedNote;
export type { AgentMemorySettings, MemoryAnswer };
export type { ThreadUsage };

/**
 * A tool that acts as you: an MCP provider reached with each person's own
 * credential. A value you stored is never sent back; a reference is shown,
 * since it names where the secret is kept and not the secret.
 */
export interface ToolCredential {
  provider: string;
  transport: "http" | "stdio";
  /** Where an http provider is reached, so you see where your credential goes. */
  endpoint?: string;
  /** How many of its tools the workspace accepted. */
  tools: number;
  connected: boolean;
  kind?: "reference" | "value";
  ref?: string;
  updated_at?: string;
  last_used_at?: string;
}

/** The tools that act as you, and what this workspace lets people give for them. */
/** One watch, goal or task an agent keeps at for you (`GET /api/v1/me/background`). */
export interface BackgroundTask {
  id: string;
  kind: "watch" | "goal" | "task";
  /** What to watch for, the goal, or the task's ask. */
  text: string;
  how?: string;
  state: "active" | "done" | "expired" | "stopped" | "failed";
  agent: string;
  project?: string;
  every?: string;
  until: string;
  next?: string;
  working: boolean;
  latest_run?: string;
  runs: number;
  limit: number;
  /** The conversation that asked. */
  session: string;
  /** The conversation its runs are in. */
  thread?: string;
  result?: string;
  created_at: string;
  ended_at?: string;
}

export interface ToolCredentials {
  allowed_hosts?: string[];
  oauth_available?: boolean;
  providers: ToolCredential[];
  /** Whether you may store the credential itself with humagen. */
  values: boolean;
  /** How the references you may give start. Empty means none can be given. */
  references: string[];
}

/** What you give for one tool: a reference or a value, exactly one. */
export type ToolCredentialInput = { ref: string } | { value: string };

export interface Preferences {
  personal?: PersonalPreferences;
  display_name: string;
  theme: "system" | "light" | "dark";
  accent: string;
  has_photo: boolean;
  photo_version: number;
  /** When the person finished or skipped the first-run questions. Absent means not yet. */
  onboarded_at?: string;
  /** Conversations kept at the top of the sidebar, most recently pinned first. */
  pinned: string[];
  /** Project shortcuts, independent of conversation pins. The workspace is `~`. */
  pinned_projects?: string[];
  /** Projects whose announcements stay out of this person's own inbox. */
  muted: string[];
  /** Their time zone was saved, by them or from their browser at first sign-in. */
  timezone_set?: boolean;
  /** Suggestion kinds muted after three dismissals. */
  muted_suggestions?: string[];
}

export type { EvalCandidate, EvalCandidatePage };

export interface Check {
  kind: "contains" | "not_contains" | "matches" | "equals" | "within_ms";
  value: string;
}

export interface EvalCase {
  id: string;
  input: string;
  checks?: Check[];
  expect?: string[];
}

export interface EvalResult {
  case_id: string;
  input: string;
  passed: boolean;
  output?: string;
  verdicts?: { check: string; passed: boolean; reason?: string }[];
  hits?: { title: string; score: number; expected: boolean }[];
  rank?: number;
  run_id?: string;
  duration_ms: number;
  error?: string;
}

export interface EvalRun {
  id: string;
  suite: string;
  target: "agent" | "knowledge" | "corpus";
  subject: string;
  rev?: number;
  status: "running" | "passed" | "failed" | "errored";
  passed: number;
  total: number;
  pass_rate: number;
  threshold: number;
  metrics?: Record<string, number>;
  results: EvalResult[];
  /** Why the run could not be scored, when it errored. */
  error?: string;
  started_by?: string;
  started_at: string;
  ended_at?: string;
}

export interface Suite {
  name: string;
  description?: string;
  /** A corpus suite scores the corpus's search; its cases name the documents, by title, a query should return. */
  target: "agent" | "knowledge" | "corpus";
  subject: string;
  cases: EvalCase[];
  k?: number;
  pass_rate?: number;
  /** How often the schedule runs the suite, from an hour to thirty days; 0 or absent is no schedule. */
  every_seconds?: number;
  /** Set by the server: who saved the suite last, the person its schedule acts for. */
  created_by?: string;
  updated_at?: string;
}

export interface SuiteView extends Suite {
  runs: EvalRun[];
  /** What the person who saved the suite last is called. */
  created_by_name?: string;
  /** When the schedule next starts the suite; absent without a schedule. */
  next_run_at?: string;
  /** A run of the scheduled suite is going; the next starts after it ends. */
  schedule_busy?: boolean;
}

/** A suite as it is saved: what a listing adds to it left off, as the server takes no unknown field. */
function suiteBody(s: Suite): Suite {
  const {
    runs: _runs,
    created_by_name: _name,
    next_run_at: _next,
    schedule_busy: _busy,
    ...body
  } = s as Partial<SuiteView> & Suite;
  return body;
}

/**
 * How widely a project is read: by one person, by named people or roles, or
 * by everyone in the workspace. The server sends it on a project as
 * `visibility`; until the client is regenerated it is declared here.
 */
export type ProjectVisibility = "private" | "shared" | "workspace";

/**
 * One corpus a project attaches, as `GET /api/v1/projects/{name}/corpora` reads
 * it: its title when it has one, and how many of its sources the reader sees.
 * Declared here until the client is regenerated.
 */
export interface ProjectCorpus {
  name: string;
  title?: string;
  sources: number;
}

/** The corpora a project attaches, at the project's version, and what a session filed there searches. */
export interface ProjectCorpora {
  version: number;
  corpora: ProjectCorpus[];
  given: { name: string; from: string }[];
}

/** A corpus as `GET /api/v1/corpora` lists it, by what a project page needs of it. */
export interface CorpusBrief {
  name: string;
  title?: string;
}

/** A project in a path: `~` is the workspace, which is the project named "". */
export function projectPath(name: string): string {
  return name === "" ? "~" : encodeURIComponent(name);
}

// Same-origin only. The session is an HttpOnly cookie the page cannot read,
// so there is no token here to leak.
// Reads are tracked, so a change of screen can wait for the next one's (transition.ts).
export type VoiceKindName = "groq" | "openai";
/** What voice mode adds to the voice settings. */
export type VoiceModeSettings = { speak?: boolean; provider?: VoiceKindName };

/** How long a read that has arrived may still serve a view that opens (`opening`). */
export const OPENING_REUSE_MS = 5000;

/**
 * The last read of each path: in flight (`at` undefined), or when it arrived.
 * A write forgets the reads of what it writes to (`/api/v1/<collection>`), so
 * nothing a person changed is read from here.
 */
const reading = new Map<string, { read: Promise<unknown>; at?: number }>();

/** Forgets every read kept for `opening`, as a new server (a test's) needs. */
export function forgetReads(): void {
  reading.clear();
}

/** The collection a path is in: `/api/v1/agents/x/skills` is in `/api/v1/agents`. */
const collectionOf = (path: string) => path.split(/[/?]/, 4).join("/");

/**
 * The collections a write changes: its own, and the agents where it makes
 * or removes them elsewhere, as installing or removing a store package and
 * activating an agent's setup do.
 */
export function writtenBy(path: string): string[] {
  const own = collectionOf(path);
  return own === "/api/v1/store" || /^\/api\/v1\/agent-setups\/[^/?]+\/activate\b/.test(path)
    ? [own, "/api/v1/agents"]
    : [own];
}

/** Forgets the reads of what a write changes. */
function forgetWritten(path: string): void {
  const written = writtenBy(path);
  for (const read of reading.keys()) if (written.includes(collectionOf(read))) reading.delete(read);
}

export function call<T>(
  method: string,
  path: string,
  json?: unknown,
  /** Abandons the request; the server stops what it started for it. */
  signal?: AbortSignal,
): Promise<T> {
  if (method !== "GET") {
    // Before it is sent, and again once it settles: a read begun while it
    // was in flight may hold what it replaced.
    forgetWritten(path);
    const write = send<T>(method, path, json, signal);
    const settled = () => forgetWritten(path);
    write.then(settled, settled);
    return write;
  }
  const read = track(send<T>(method, path, json));
  if (json === undefined) {
    const entry: { read: Promise<unknown>; at?: number } = { read };
    // What arrived a while ago is let go, so the list stays as short as the moment.
    const now = Date.now();
    for (const [p, e] of reading)
      if (e.at !== undefined && now - e.at > OPENING_REUSE_MS) reading.delete(p);
    reading.set(path, entry);
    read.then(
      () => {
        entry.at = Date.now();
      },
      () => {
        if (reading.get(path) === entry) reading.delete(path);
      },
    );
  }
  return read;
}

/**
 * A read a view makes as it opens, sharing the same read when one is in
 * flight or arrived a moment ago: views that open together, such as the
 * parts of one page, read once. A read made because something changed uses
 * `call`, never this, so it cannot take an answer begun before the change.
 */
export function opening<T>(path: string): Promise<T> {
  const last = reading.get(path);
  if (last && (last.at === undefined || Date.now() - last.at <= OPENING_REUSE_MS))
    return last.read as Promise<T>;
  return call<T>("GET", path);
}

async function send<T>(
  method: string,
  path: string,
  json?: unknown,
  signal?: AbortSignal,
): Promise<T> {
  // The first screen's reads may have started before this code loaded (early.ts).
  const ahead = method === "GET" && json === undefined ? takeEarly(path) : undefined;
  const res = await (ahead ??
    fetch(path, {
      method,
      credentials: "same-origin",
      headers: json === undefined ? undefined : { "Content-Type": "application/json" },
      body: json === undefined ? undefined : JSON.stringify(json),
      signal,
    }));
  if (res.status === 204) return undefined as T;
  const data: unknown = await res.json().catch(() => ({}));
  if (!res.ok) throw apiError(res.status, data);
  return data as T;
}

/** The editable part of a rule, for sending back with PUT /api/v1/alert-rules/{name}. */
export function alertRuleEdit(rule: AlertRuleConfig): AlertRuleEdit {
  const edit: AlertRuleEdit & Partial<AlertRuleConfig> = { ...rule };
  delete edit.name;
  delete edit.created_by;
  delete edit.created_by_name;
  delete edit.created_at;
  delete edit.updated_by;
  delete edit.updated_at;
  return edit;
}

export type {
  ActionPolicy,
  ActionPolicyInput,
  AgentControl,
  AgentControlInput,
  AgentNetwork,
  Assignment,
  AssignmentInput,
  HandoffContract,
} from "../../../packages/client/src/generated/types.ts";

import type {
  ActionPolicy,
  ActionPolicyInput,
  AgentControl,
  AgentControlInput,
  AgentNetwork,
  AgentTemplateCatalog,
  Assignment,
  AssignmentInput,
  HandoffContract,
} from "../../../packages/client/src/generated/types.ts";

export type {
  AgentTemplate,
  AgentTemplateCatalog,
} from "../../../packages/client/src/generated/types.ts";

export const api = {
  githubPull: (repo: string, number: number, page = 1) =>
    call<import("../../../packages/client/src/generated/types.ts").GitHubPull>(
      "GET",
      `/api/v1/github/pull?${new URLSearchParams({ repo, number: String(number), page: String(page) })}`,
    ),
  githubIssue: (repo: string, number: number, page = 1) =>
    call<import("../../../packages/client/src/generated/types.ts").GitHubIssue>(
      "GET",
      `/api/v1/github/issue?${new URLSearchParams({ repo, number: String(number), page: String(page) })}`,
    ),
  reviewedPulls: (query: string) =>
    call<{ pulls: import("../../../packages/client/src/generated/types.ts").ReviewedPull[] }>(
      "GET",
      `/api/v1/pull-requests${query ? `?${query}` : ""}`,
    ),
  /** Lines a review's evidence cites, read on the server through the workspace's GitHub client. */
  githubSource: (ref: { repo: string; sha: string; path: string; start: number; end: number }) =>
    call<import("../../../packages/client/src/generated/types.ts").SourceExcerpt>(
      "GET",
      `/api/v1/github/source?${new URLSearchParams({
        repo: ref.repo,
        sha: ref.sha,
        file: ref.path,
        start: String(ref.start),
        end: String(ref.end),
        context: "3",
      })}`,
    ),
  outcomeLearning: (id: string, scope: "personal" | "project" = "personal") =>
    call<import("../../../packages/client/src/generated/types.ts").OutcomeLearningPreview>(
      "GET",
      `/api/v1/runs/${encodeURIComponent(id)}/learning?${new URLSearchParams({ scope })}`,
    ),
  draftOutcomeSkill: (
    id: string,
    input: { snapshot: string; scope?: LibraryScope; definition: LibrarySkillDefinition },
  ) => call<LibrarySkill>("POST", `/api/v1/runs/${encodeURIComponent(id)}/skill-draft`, input),
  rememberOutcomeDecision: (
    id: string,
    input: { snapshot: string; scope?: LibraryScope; decision: number; text: string },
  ) => call<GeneratedNote>("POST", `/api/v1/runs/${encodeURIComponent(id)}/decision-memory`, input),

  projectRollup: (name: string) => call<ProjectRollup>("GET", `${projectAt(name)}/rollup`),

  agentControl: (agent = "") =>
    call<AgentControl>(
      "GET",
      agent ? `/api/v1/agents/${encodeURIComponent(agent)}/control` : "/api/v1/agent-control",
    ),
  saveAgentControl: (agent: string, input: AgentControlInput) =>
    call<AgentControl>(
      "PUT",
      agent ? `/api/v1/agents/${encodeURIComponent(agent)}/control` : "/api/v1/agent-control",
      input,
    ),
  actionPolicy: (scope: "workspace" | "agent" | "project" | "personal", name = "") =>
    call<ActionPolicy>("GET", operationPolicyPath(scope, name)),
  saveActionPolicy: (
    scope: "workspace" | "agent" | "project" | "personal",
    name: string,
    input: ActionPolicyInput,
  ) => call<ActionPolicy>("PUT", operationPolicyPath(scope, name), input),
  assignment: (id: string) =>
    call<Assignment>("GET", `/api/v1/assignments/${encodeURIComponent(id)}`),
  agentRoster: (names: string[]) =>
    call<{ controls: Record<string, AgentControl>; window_days: number }>(
      "GET",
      `/api/v1/agent-roster?${new URLSearchParams({ names: names.join(",") })}`,
    ).then((r) => r.controls),
  assignments: (agent?: string) =>
    call<Assignment[]>(
      "GET",
      `/api/v1/assignments?${new URLSearchParams({ limit: "200", ...(agent ? { agent } : {}) })}`,
    ),
  saveAssignment: (input: AssignmentInput) =>
    call<Assignment>(
      input.version === 0 ? "POST" : "PUT",
      input.version === 0
        ? "/api/v1/assignments"
        : `/api/v1/assignments/${encodeURIComponent(input.id)}`,
      input,
    ),
  runAssignment: (id: string) =>
    call<Run>("POST", `/api/v1/assignments/${encodeURIComponent(id)}/run`),
  handoff: (id: string) =>
    call<HandoffContract>("GET", `/api/v1/handoffs/${encodeURIComponent(id)}`),
  saveHandoff: (
    id: string,
    input: import("../../../packages/client/src/generated/types.ts").HandoffUpdate,
  ) => call<HandoffContract>("PUT", `/api/v1/handoffs/${encodeURIComponent(id)}`, input),
  handoffs: () => call<HandoffContract[]>("GET", "/api/v1/handoffs?limit=200"),
  agentNetwork: () => call<AgentNetwork>("GET", "/api/v1/agent-network"),
  editPersonalMemory: (id: string, input: NoteInput) =>
    call<GeneratedNote>("PUT", `/api/v1/me/memory/${encodeURIComponent(id)}`, input),
  editProjectMemory: (project: string, id: string, input: NoteInput) =>
    call<GeneratedNote>(
      "PUT",
      `/api/v1/projects/${projectPath(project)}/memory/${encodeURIComponent(id)}`,
      input,
    ),
  editAgentMemory: (agent: string, id: string, input: NoteInput) =>
    call<GeneratedNote>(
      "PUT",
      `/api/v1/agents/${encodeURIComponent(agent)}/memory/${encodeURIComponent(id)}`,
      input,
    ),
  notifications: () =>
    call<{ notifications: NativeNotification[] }>("GET", "/api/v1/me/notifications").then(
      (r) => r.notifications ?? [],
    ),
  acknowledgeNotification: (id: string) =>
    call<void>("POST", `/api/v1/me/notifications/${encodeURIComponent(id)}/ack`),
  agentSkillDefaults: (agent: string) =>
    call<AgentSkillDefaults>("GET", `/api/v1/agents/${encodeURIComponent(agent)}/skills`),
  setAgentSkillDefaults: (agent: string, input: AgentSkillDefaultsUpdate) =>
    call<AgentSkillDefaults>("PUT", `/api/v1/agents/${encodeURIComponent(agent)}/skills`, input),
  librarySkills: (scope: LibraryScope) =>
    call<{ skills: LibrarySkill[] }>(
      "GET",
      `/api/v1/library/skills?${new URLSearchParams({ scope: scope.kind, ...(scope.project ? { project: scope.project } : {}) })}`,
    ).then((r) => r.skills),
  skillAgents: (id: string, version: number) =>
    call<SkillUsage>(
      "GET",
      `/api/v1/library/skills/${encodeURIComponent(id)}/versions/${version}/agents?limit=100`,
    ),
  librarySkill: (id: string) =>
    call<{ revisions: LibrarySkill[] }>(
      "GET",
      `/api/v1/library/skills/${encodeURIComponent(id)}`,
    ).then((r) => r.revisions),
  draftSkill: (scope: LibraryScope, definition: LibrarySkillDefinition, version: number) =>
    call<LibrarySkill>("POST", "/api/v1/library/skills", { scope, definition, version }),
  testSkill: (id: string, version: number, agent: string, project: string, text: string) =>
    call<Run>("POST", `/api/v1/library/skills/${encodeURIComponent(id)}/versions/${version}/test`, {
      agent,
      project,
      text,
    }),
  publishSkill: (id: string, version: number) =>
    call<LibrarySkill>(
      "POST",
      `/api/v1/library/skills/${encodeURIComponent(id)}/versions/${version}/publish`,
    ),
  promoteSkill: (id: string, version: number, scope: LibraryScope, expected: number) =>
    call<LibrarySkill>(
      "POST",
      `/api/v1/library/skills/${encodeURIComponent(id)}/versions/${version}/promote`,
      { scope, version: expected },
    ),
  promoteMemory: (
    scope: "personal" | "workspace" | "project" | "agent",
    owner: string,
    id: string,
    destination: string,
  ) => call<GeneratedNote>("POST", "/api/v1/memory/promote", { scope, owner, id, destination }),
  memoryFolders: (q = "", selected = "") =>
    call<{ folders: import("../../../packages/client/src/generated/types.ts").MemoryFolder[] }>(
      "GET",
      `/api/v1/library/memory?${new URLSearchParams({ q, selected, limit: "50" })}`,
    ).then((r) => r.folders),
  // Memory as files: one tree per scope, read at a version, restored whole.
  memoryFiles: (at: MemoryTreeRef, version = 0) =>
    call<MemoryFiles>("GET", `/api/v1/memory/files?${memoryTreeQuery(at, { version })}`),
  memoryFile: (at: MemoryTreeRef, file: string, version = 0) =>
    call<MemoryFile>(
      "GET",
      `/api/v1/memory/files/content?${memoryTreeQuery(at, { file, version })}`,
    ),
  // With a file, only the versions in which that file changed.
  memoryHistory: (at: MemoryTreeRef, before = 0, limit = 20, file = "") =>
    call<{ versions: DriveVersion[] }>(
      "GET",
      `/api/v1/memory/files/history?${memoryTreeQuery(at, { file, before, limit })}`,
    ).then((r) => r.versions),
  // base_version is the tree version the file was read at. A newer change to the file answers 409.
  writeMemoryFile: (at: MemoryTreeRef, file: string, content: string, base_version: number) =>
    call<MemoryFiles>("PUT", "/api/v1/memory/files/content", {
      ...at,
      file,
      content,
      base_version,
    }),
  // Deleting follows the write's rule: a file changed since base_version answers 409.
  deleteMemoryFile: (at: MemoryTreeRef, file: string, base_version: number) =>
    call<MemoryFiles>(
      "DELETE",
      `/api/v1/memory/files/content?${memoryTreeQuery(at, { file, base_version })}`,
    ),
  restoreMemoryFiles: (at: MemoryTreeRef, version: number) =>
    call<MemoryFiles>("POST", "/api/v1/memory/files/restore", { ...at, version }),
  decideMemoryProposal: (at: MemoryTreeRef, id: string, decision: "approve" | "discard") =>
    call<MemoryFiles>("POST", `/api/v1/memory/files/proposals/${encodeURIComponent(id)}`, {
      ...at,
      decision,
    }),
  personalMemory: () =>
    call<{ notes: GeneratedNote[] }>("GET", "/api/v1/me/memory").then((r) => r.notes),
  rememberPersonal: (note: NoteInput) => call<GeneratedNote>("POST", "/api/v1/me/memory", note),
  approvePersonal: (ids: string[]) =>
    call<{ approved: number }>("POST", "/api/v1/me/memory/approve", { ids }),
  forgetPersonal: (id: string) =>
    call<void>("DELETE", `/api/v1/me/memory/${encodeURIComponent(id)}`),
  /** Ask your own memory, or ask it to change: changes come back as proposals. */
  askPersonalMemory: (text: string, signal?: AbortSignal) =>
    call<MemoryAnswer>("POST", "/api/v1/me/memory/ask", { text }, signal),
  /** Delete every note and proposal of your own memory. */
  forgetAllPersonal: () => call<void>("DELETE", "/api/v1/me/memory"),
  audit: (filters: Record<string, string> = {}) =>
    call<{ records: AuditRecord[]; next: string | null }>(
      "GET",
      `/api/v1/audit?${new URLSearchParams(filters)}`,
    ),
  readAudit: () =>
    call<{ records: ReadAuditRecord[] }>("GET", "/api/v1/read-audit").then((r) => r.records),
  me: () => call<Me>("GET", "/api/v1/me"),
  agents: () => opening<{ agents: Revision[] }>("/api/v1/agents").then((r) => r.agents),
  /** Every agent, and the names of those the platform provides, which cannot be edited. */
  agentHues: (names: string[], path = "/api/v1/agent-hues") =>
    call<{ hues: Record<string, number>; looks?: Record<string, AgentLook> }>(
      "GET",
      `${path}?names=${encodeURIComponent(names.join(","))}`,
    ),
  agentSetup: (name: string) =>
    call<AgentSetup>("GET", `/api/v1/agent-setups/${encodeURIComponent(name)}`),
  createAgentSetup: (plan: AgentSetupPlan) =>
    call<AgentSetup>("POST", "/api/v1/agent-setups", plan),
  resumeAgentSetup: (name: string) =>
    call<AgentSetup>("POST", `/api/v1/agent-setups/${encodeURIComponent(name)}/resume`),
  amendAgentSetup: (name: string, version: number, plan: AgentSetupPlan) =>
    call<AgentSetup>("PUT", `/api/v1/agent-setups/${encodeURIComponent(name)}`, { version, plan }),
  testAgentSetup: (name: string, text: string) =>
    call<AgentSetup>("POST", `/api/v1/agent-setups/${encodeURIComponent(name)}/test`, { text }),
  activateAgentSetup: (name: string) =>
    call<AgentSetup>("POST", `/api/v1/agent-setups/${encodeURIComponent(name)}/activate`),
  modelProviders: () =>
    opening<ModelProviderSetup>("/api/v1/model-providers").then((response) => response.providers),
  /** What agents may run on, the kinds an admin may add, and, for an admin, the workspace's own. */
  modelProviderSetup: () => call<ModelProviderSetup>("GET", "/api/v1/model-providers"),
  setModelProvider: (name: string, input: ModelProviderInput) =>
    call<ModelProvider>("PUT", `/api/v1/model-providers/${encodeURIComponent(name)}`, input),
  setModelProviderEnabled: (name: string, enabled: boolean) =>
    call<ModelProvider>("PATCH", `/api/v1/model-providers/${encodeURIComponent(name)}`, {
      enabled,
    }),
  deleteModelProvider: (name: string) =>
    call<void>("DELETE", `/api/v1/model-providers/${encodeURIComponent(name)}`),
  checkModelProvider: (name: string) =>
    call<ModelProviderCheck>("POST", `/api/v1/model-providers/${encodeURIComponent(name)}/check`),
  /** The reasoning efforts one model takes, as the catalog lists them: none means it has no setting. */
  modelEfforts: (provider: string, model: string) =>
    call<{ provider: string; model: string; efforts: string[] }>(
      "GET",
      `/api/v1/model-providers/${encodeURIComponent(provider)}/efforts?model=${encodeURIComponent(model)}`,
    ),
  /**
   * Every agent, the platform's own by name, and the project each is homed in,
   * which says who sees it. `enabled_in` is always empty now.
   */
  agentList: () =>
    call<{
      agents: Revision[];
      builtin?: string[];
      homes?: Record<string, string>;
      enabled_in?: Record<string, string[]>;
      hues?: Record<string, number>;
      looks?: Record<string, AgentLook>;
      /** The agents the builder's tools may not change, which Agent > Evals offers no Draft a Fix. */
      protected?: string[];
      /** Each agent's job (agentJobs.ts). */
      jobs?: Record<string, AgentJob>;
      acts_on?: Record<string, string[]>;
    }>("GET", "/api/v1/agents"),
  /** How an agent looks, its color, the colors others hold, and every choice. */
  agentLook: (name: string) =>
    call<AgentLookView>("GET", `/api/v1/agents/${encodeURIComponent(name)}/look`),
  /** Keep how an agent looks, and with `hue` move it to that color. */
  setAgentLook: (name: string, look: AgentLook, hue?: number) =>
    call<AgentLookView>("PUT", `/api/v1/agents/${encodeURIComponent(name)}/look`, {
      look,
      ...(hue === undefined ? {} : { hue }),
    }),
  /** The agent store's packages, and what the workspace has of each. */
  storePackages: () =>
    call<{ packages: StorePackage[] }>("GET", "/api/v1/store/packages").then((r) => r.packages),
  /** Adds a package's missing agents. Installing an installed package adds nothing. */
  installStorePackage: (name: string) =>
    call<StoreInstall>("POST", `/api/v1/store/packages/${encodeURIComponent(name)}/install`),
  /** Retires a package's agents; `force` retires those changed in the workspace too. */
  removeStorePackage: (name: string, force = false) =>
    call<StoreRemoval>(
      "DELETE",
      `/api/v1/store/packages/${encodeURIComponent(name)}${force ? "?force=true" : ""}`,
    ),
  /** Says who sees an agent: a project's members, Private in a Personal project, or "~" for the workspace. */
  setAgentHome: (agent: string, project: string) =>
    call<AgentHome>("PUT", `/api/v1/agents/${encodeURIComponent(agent)}/home`, { project }),
  createAgent: (spec: AgentSpec) => call<Revision>("POST", "/api/v1/agents", spec),
  /** The goals a new agent can start from, blank first, and the model it starts on. */
  agentTemplates: () => call<AgentTemplateCatalog>("GET", "/api/v1/agent-templates"),
  /** Retires an agent: it leaves the workspace; its sessions and revisions stay readable. */
  retireAgent: (name: string, rev?: number) =>
    call<void>("DELETE", `/api/v1/agents/${encodeURIComponent(name)}${rev ? `?rev=${rev}` : ""}`),
  reviseAgent: (spec: AgentSpec, expectedRev: number, restoreFromRev?: number) =>
    call<Revision>("PUT", `/api/v1/agents/${encodeURIComponent(spec.name)}`, {
      spec,
      expected_rev: expectedRev,
      restore_from_rev: restoreFromRev,
    }),
  runs: () => call<{ runs: Run[] }>("GET", "/api/v1/runs").then((r) => r.runs),
  /** Only the runs named, at most 50, that the reader may see: what an event named, read again. */
  runsNamed: (ids: readonly string[]) =>
    call<{ runs: Run[] }>("GET", `/api/v1/runs?${named(ids)}`).then((r) => r.runs),
  run: (id: string) => call<Run>("GET", `/api/v1/runs/${encodeURIComponent(id)}`),
  tree: (id: string) =>
    call<{ runs: Run[] }>("GET", `/api/v1/runs/${encodeURIComponent(id)}/tree`).then((r) => r.runs),
  /** `agent` "" leaves it out, so the default the conversation's place inherits answers. */
  createRun: (agent: string, text: string, opts: { after?: string; project?: string } = {}) =>
    call<Run>("POST", "/api/v1/runs", { ...(agent ? { agent } : {}), text, ...opts }),
  threads: () =>
    call<{ threads: ThreadSummary[] }>("GET", "/api/v1/sessions?view=thread").then(
      (r) => r.threads,
    ),
  /** Only the conversations named, at most 50, as the list shows them: what an event named, read again. */
  threadsNamed: (ids: readonly string[]) =>
    call<{ threads: ThreadSummary[] }>(
      "GET",
      `/api/v1/sessions?${named(ids, { view: "thread" })}`,
    ).then((r) => r.threads),
  /**
   * One page of conversations, newest first. `next` is the cursor for the page after it, null at the end, and absent from a server that does not page.
   * `project` keeps one project's own (`~` for the workspace's), and `within` a project and everything below it.
   */
  threadsPage: (q: {
    limit: number;
    before?: string;
    origin?: string;
    agent?: string;
    standing?: string;
    project?: string;
    within?: string;
  }) => {
    const params = new URLSearchParams({ view: "thread", limit: String(q.limit) });
    for (const k of ["before", "origin", "agent", "standing", "project", "within"] as const)
      if (q[k]) params.set(k, q[k]);
    return call<{ threads: ThreadSummary[]; next?: string | null }>(
      "GET",
      `/api/v1/sessions?${params}`,
    );
  },
  /** The agents' turns of a conversation, its newest page. `coworking.thread` reads people's messages too. */
  thread: (id: string) =>
    call<ThreadPage>("GET", `/api/v1/sessions/${encodeURIComponent(id)}?view=thread`).then((r) =>
      r.turns.flatMap((t) => (t.run ? [t.run] : [])),
    ),
  /** Which agents would join a message that names none, in a project, "" for the workspace. Nothing is started. */
  join: (q: string, project = "") =>
    call<{ decisions: JoinDecision[] }>(
      "POST",
      "/api/v1/routing-previews",
      project ? { q, project } : { q },
    ).then((r) => r.decisions),
  settings: () => call<Settings>("GET", "/api/v1/settings"),
  saveSettings: (s: Omit<Settings, "router">) => call<Settings>("PUT", "/api/v1/settings", s),
  history: (name: string) =>
    call<{ revisions: Revision[] }>(
      "GET",
      `/api/v1/agents/${encodeURIComponent(name)}/history`,
    ).then((r) => r.revisions),

  memory: (agent: string) =>
    call<{ notes: Note[] }>("GET", `/api/v1/agents/${encodeURIComponent(agent)}/memory`).then(
      (r) => r.notes,
    ),
  addMemory: (agent: string, text: string, details: Partial<NoteInput> = {}) =>
    call<Note>("POST", `/api/v1/agents/${encodeURIComponent(agent)}/memory`, { ...details, text }),
  /** Correct a note in place; it keeps who wrote it and where it came from. */
  editMemory: (agent: string, id: string, input: NoteInput) =>
    call<Note>(
      "PUT",
      `/api/v1/agents/${encodeURIComponent(agent)}/memory/${encodeURIComponent(id)}`,
      input,
    ),
  /** Ask an agent's memory, or ask it to change: changes come back as proposals. */
  askMemory: (agent: string, text: string, signal?: AbortSignal) =>
    call<MemoryAnswer>(
      "POST",
      `/api/v1/agents/${encodeURIComponent(agent)}/memory/ask`,
      { text },
      signal,
    ),
  /** Delete every note and proposal an agent keeps across the workspace. */
  forgetAllMemory: (agent: string) =>
    call<void>("DELETE", `/api/v1/agents/${encodeURIComponent(agent)}/memory`),
  memorySettings: (agent: string) =>
    call<AgentMemorySettings>("GET", `/api/v1/agents/${encodeURIComponent(agent)}/memory/settings`),
  setMemoryOn: (agent: string, on: boolean) =>
    call<AgentMemorySettings>(
      "PUT",
      `/api/v1/agents/${encodeURIComponent(agent)}/memory/settings`,
      {
        on,
      },
    ),
  approveMemory: (agent: string, ids: string[]) =>
    call<{ approved: number }>(
      "POST",
      `/api/v1/agents/${encodeURIComponent(agent)}/memory/approve`,
      {
        ids,
      },
    ),
  pendingMemory: () =>
    call<{ proposals: Proposal[] }>("GET", "/api/v1/memory/pending").then((r) => r.proposals),
  /** Stop a run and everything attached to it. Runs it delegated keep going. */
  stopRun: (id: string) => call<Run>("POST", `/api/v1/runs/${encodeURIComponent(id)}/stop`),
  /** What a conversation's runs have used so far. */
  threadUsage: (id: string) =>
    call<ThreadUsage>("GET", `/api/v1/sessions/${encodeURIComponent(id)}/usage`),
  /** Stop every run in a session and in its child sessions. */
  stopSession: (id: string) =>
    call<void>("POST", `/api/v1/sessions/${encodeURIComponent(id)}/stop`, { children: true }),
  /** Answer the question a run is waiting on. Returns the question's inbox message, settled. */
  answer: async (r: AnswerRequest) => {
    const { noteAnswered } = await import("./answered.ts");
    const message = await call<unknown>("POST", answerPath(r), r.body);
    const approval = recordedApproval(message, r.question);
    if (approval) noteAnswered(r.run, [approval]);
    return message;
  },
  /** A message alone, without its children: who its root's place was asked in front of. */
  messageNode: (id: string) =>
    call<MessageNode>("GET", `/api/v1/messages/${encodeURIComponent(id)}?depth=0`),
  /** What ran to answer a message (`session`, `session:message` or `session:run`). */
  messageTrace: (id: string) =>
    call<MessageTrace>("GET", `/api/v1/messages/${encodeURIComponent(id)}/trace`),
  /** A run's events as they were published, for a run that is no longer streaming. */
  runEvents: (id: string) =>
    call<{ events: RunEvent[]; complete: boolean }>(
      "GET",
      `/api/v1/runs/${encodeURIComponent(id)}/events`,
    ),
  /** Everything recorded about a run and the runs under it, as one document. */
  manifest: (id: string) => call<unknown>("GET", `/api/v1/runs/${encodeURIComponent(id)}/manifest`),
  /** Open and unread count what may need the reader; updates are announcements they have not read, which never grow the badge. */
  findHelp: (q: string) =>
    call<{
      suggestions: import("../../../packages/client/src/generated/types.ts").HelpSuggestion[];
    }>("GET", `/api/v1/help-suggestions?${new URLSearchParams({ q })}`).then(
      (response) => response.suggestions,
    ),
  inboxCount: () =>
    call<{ open: number; unread: number; updates: number }>("GET", "/api/v1/inbox/count"),
  /** The id of the message an alert raised, or null when it raised none. */
  inboxFor: (alert: string) =>
    call<{ messages: { id: string }[] }>(
      "GET",
      `/api/v1/inbox?alert=${encodeURIComponent(alert)}`,
    ).then((r) => r.messages[0]?.id ?? null),
  clients: () => call<{ clients: Client[]; caps: ClientCaps }>("GET", "/api/v1/clients"),
  createClient: (input: ClientCreateInput) => call<Client>("POST", "/api/v1/clients", input),
  /** Replace a client's record. Secrets are not sent, so the server keeps the ones it has. */
  saveClient: (c: Client, enabled: boolean) =>
    call<Client>("PUT", `/api/v1/clients/${encodeURIComponent(c.id)}`, {
      name: c.name,
      surface: c.surface,
      identity: c.identity,
      default_agent: c.default_agent ?? "",
      agents: c.agents ?? [],
      bots: c.bots ?? {},
      slack: c.slack ?? null,
      github: c.github ?? null,
      home: c.home ?? null,
      enabled,
    }),
  deleteClient: (id: string) => call<void>("DELETE", `/api/v1/clients/${encodeURIComponent(id)}`),
  /** Your own background work: watches, goals and tasks, running first. */
  background: () =>
    call<{ items: BackgroundTask[] }>("GET", "/api/v1/me/background").then((r) => r.items ?? []),
  stopBackground: (id: string) =>
    call<BackgroundTask>("POST", `/api/v1/me/background/${encodeURIComponent(id)}/stop`),
  /** Your own credentials for the tools that act as you. Nobody else's can be named. */
  toolCredentials: () => call<ToolCredentials>("GET", "/api/v1/me/credentials"),
  connectTool: (provider: string, input: ToolCredentialInput) =>
    call<ToolCredential>("PUT", `/api/v1/me/credentials/${encodeURIComponent(provider)}`, input),
  disconnectTool: (provider: string) =>
    call<void>("DELETE", `/api/v1/me/credentials/${encodeURIComponent(provider)}`),
  /** Your own run context: your run settings and the tool servers you added. */
  reviewPersonTools: (server: PersonToolServer) =>
    call<PersonToolServer>("POST", "/api/v1/me/tool-servers/review", server),
  personContext: () => call<PersonContext>("GET", "/api/v1/me/context"),
  setPersonContext: (input: PersonContextInput) =>
    call<PersonContext>("PUT", "/api/v1/me/context", input),
  policies: () => call<{ policies: Policy[] }>("GET", "/api/v1/policies").then((r) => r.policies),
  savePolicy: (
    p: Omit<Policy, "version" | "updated_at" | "updated_by" | "action"> & {
      action?: Policy["action"];
    },
  ) => call<Policy>("PUT", "/api/v1/policies", p),
  deletePolicy: (scope: PolicyScope) =>
    call<void>(
      "DELETE",
      `/api/v1/policies?${new URLSearchParams({ kind: scope.kind, name: scope.name ?? "" })}`,
    ),
  policyHistory: () =>
    call<{ changes: PolicyChange[] }>("GET", "/api/v1/policies/history").then((r) => r.changes),
  usage: () => call<{ scopes: ScopeUsage[] }>("GET", "/api/v1/usage").then((r) => r.scopes),
  /** The workspace's projects in tree order, each before its sub-projects. The workspace itself is not one of them. */
  discover: (
    q: string,
    options: { limit?: number; kinds?: string[]; project?: string; content?: boolean } = {},
  ) => {
    const query = new URLSearchParams({ q, limit: String(options.limit ?? 20) });
    if (options.kinds?.length) query.set("kinds", options.kinds.join(","));
    if (options.content) query.set("content", "true");
    if (options.project !== undefined)
      query.set("project", options.project === "" ? "~" : options.project);
    return call<{ items: DiscoveryItem[] }>("GET", `/api/discovery?${query}`).then(
      (result) => result.items,
    );
  },
  projectTemplates: () =>
    call<{ templates: ProjectTemplate[] }>("GET", "/api/v1/project-templates").then(
      (result) => result.templates,
    ),
  forkProject: (
    source: string,
    input: {
      name: string;
      parent?: string;
      title?: string;
      memory?: string[];
      sources?: string[];
      archive_conversations?: boolean;
    },
  ) => call<ProjectForkOperation>("POST", `/api/v1/projects/${projectPath(source)}/fork`, input),
  projectFork: (name: string) =>
    call<ProjectForkOperation>("GET", `/api/v1/projects/${encodeURIComponent(name)}/fork`),
  findProjects: (q: string) =>
    call<{ projects: ProjectView[]; next: string | null }>(
      "GET",
      `/api/v1/projects?${new URLSearchParams({ q, limit: "20" })}`,
    ).then((page) => page.projects),
  projects: async () => {
    // Read a page at a time, at most the 500 a workspace holds.
    const all: ProjectView[] = [];
    let before: string | null = null;
    for (let page = 0; page < 5; page++) {
      const q = new URLSearchParams({ limit: "100" });
      if (before) q.set("before", before);
      const r: { projects: ProjectView[]; next: string | null } = await call(
        "GET",
        `/api/v1/projects?${q}`,
      );
      all.push(...r.projects);
      before = r.next;
      if (!before) break;
    }
    return all;
  },
  /** One project, "" for the workspace: where it sits, its sub-projects and the limits that hold it. */
  project: (name: string) => call<ProjectDetail>("GET", `/api/v1/projects/${projectPath(name)}`),
  createProject: (p: ProjectInput) => call<ProjectView>("POST", "/api/v1/projects", p),
  /** Replace a project's title, description, account and instructions, as a whole, from the version read. */
  updateProject: (name: string, u: ProjectUpdate) =>
    call<ProjectView>("PATCH", `/api/v1/projects/${projectPath(name)}`, u),
  /** What a project turns on, what is available there, and who answers untagged messages. "" is the workspace. */
  projectContext: (name: string, agent: string, channel: string) => {
    const query = new URLSearchParams({ agent });
    if (channel) query.set("channel", channel);
    return call<ProjectContext>("GET", `/api/v1/projects/${projectPath(name)}/context?${query}`);
  },
  projectAgents: (name: string) =>
    call<ProjectAgentsView>("GET", `/api/v1/projects/${projectPath(name)}/agents`),
  setProjectAgents: (name: string, input: ProjectAgentsInput) =>
    call<ProjectAgentsView>("PUT", `/api/v1/projects/${projectPath(name)}/agents`, input),
  /**
   * One page of who signed in holding no role, newest first, how many wait in
   * all, and the groups that grant each role (people:read). `next` is the
   * cursor for the page after, null at the end.
   */
  peopleWaiting: (before?: string) =>
    call<{
      waiting?: WaitingPerson[];
      grants?: RoleGrant[];
      next?: string | null;
      total?: number;
    }>(
      "GET",
      `/api/v1/people?view=waiting${before ? `&before=${encodeURIComponent(before)}` : ""}`,
    ),
  /** Tell the workspace's admins its agents cannot answer: once a day for each person, 409 once they can. */
  tellAdmin: () => call<{ cause: string; at: string }>("POST", "/api/v1/me/tell-admin"),
  /** One page of the directory, by handle. `next` is the cursor for the page after, null at the end. */
  people: (q: { q?: string; before?: string; limit?: number } = {}) => {
    const params = new URLSearchParams();
    if (q.q) params.set("q", q.q);
    if (q.before) params.set("before", q.before);
    if (q.limit) params.set("limit", String(q.limit));
    const query = params.toString();
    return call<{ people: Person[]; next: string | null }>(
      "GET",
      `/api/v1/people${query ? `?${query}` : ""}`,
    );
  },
  deleteProject: (name: string) => call<void>("DELETE", `/api/v1/projects/${projectPath(name)}`),
  /** Who holds a role in a project, and who owns it from above. "" is the workspace. */
  projectMembers: (name: string) =>
    call<ProjectMembers>("GET", `/api/v1/projects/${projectPath(name)}/members`),
  setProjectMembers: (name: string, version: number, members: ProjectEntry[]) =>
    call<ProjectMembers>("PUT", `/api/v1/projects/${projectPath(name)}/members`, {
      version,
      members,
    }),
  /** Put a project under another, "" for the top level. The parent is a name in the body, never encoded as a path is. */
  moveProject: (name: string, version: number, parent: string) =>
    call<ProjectView>("POST", `/api/v1/projects/${projectPath(name)}/move`, {
      version,
      parent: parent === "" ? "~" : parent,
    }),
  projectHistory: (name: string, before?: string) =>
    call<{ changes: ProjectChange[]; next: string | null }>(
      "GET",
      `/api/v1/projects/${projectPath(name)}/history?${new URLSearchParams(before ? { limit: "50", before } : { limit: "50" })}`,
    ),
  /** A tighten-only limit, as an owner of a project above. */
  setProjectLimit: (name: string, limits: ProjectLimitInput) =>
    call<Policy>("PUT", `/api/v1/projects/${projectPath(name)}/limits`, limits),
  deleteProjectLimit: (name: string) =>
    call<void>("DELETE", `/api/v1/projects/${projectPath(name)}/limits`),
  postAnnouncement: (
    name: string,
    a: { subject: string; text: string; severity?: "info" | "warning" },
  ) => call<unknown>("POST", `/api/v1/projects/${projectPath(name)}/announcements`, a),
  withdrawAnnouncement: (name: string, id: string) =>
    call<void>(
      "DELETE",
      `/api/v1/projects/${projectPath(name)}/announcements/${encodeURIComponent(id)}`,
    ),
  /** The corpora a project attaches, its context. "" is the workspace. */
  projectCorpora: (name: string) =>
    call<ProjectCorpora>("GET", `/api/v1/projects/${projectPath(name)}/corpora`),
  /** Replaces the corpora a project attaches, as a whole, from the version read. */
  setProjectCorpora: (name: string, version: number, corpora: string[]) =>
    call<ProjectCorpora>("PUT", `/api/v1/projects/${projectPath(name)}/corpora`, {
      version,
      corpora,
    }),
  /**
   * The schedules filed in one project, "" for the workspace. A server that
   * does not filter by project lists every schedule, so the list is narrowed
   * here as well.
   */
  projectSchedules: (project: string) =>
    call<{ schedules: ScheduleView[] }>(
      "GET",
      `/api/v1/schedules?${new URLSearchParams({ project: project === "" ? "~" : project })}`,
    ).then((r) =>
      r.schedules.filter((s) => (s.project === "~" ? "" : (s.project ?? "")) === project),
    ),
  /** Starts a session filed in a project, "" for the workspace, from its first message. */
  startSession: (input: { text: string; project: string }) =>
    call<AgentSession>("POST", "/api/v1/sessions", {
      text: input.text,
      project: input.project === "" ? "~" : input.project,
    }),
  projectMemory: (project: string) =>
    call<{ notes: Note[] }>("GET", `/api/v1/projects/${projectPath(project)}/memory`).then(
      (r) => r.notes,
    ),
  addProjectMemory: (project: string, text: string, details: Partial<NoteInput> = {}) =>
    call<Note>("POST", `/api/v1/projects/${projectPath(project)}/memory`, { ...details, text }),
  approveProjectMemory: (project: string, ids: string[]) =>
    call<{ approved: number }>("POST", `/api/v1/projects/${projectPath(project)}/memory/approve`, {
      ids,
    }),
  removeProjectMemory: (project: string, id: string) =>
    call<void>(
      "DELETE",
      `/api/v1/projects/${projectPath(project)}/memory/${encodeURIComponent(id)}`,
    ),
  removeMemory: (agent: string, id: string) =>
    call<void>(
      "DELETE",
      `/api/v1/agents/${encodeURIComponent(agent)}/memory/${encodeURIComponent(id)}`,
    ),

  branding: () => call<Branding>("GET", "/api/v1/branding"),
  preferences: () => call<Preferences>("GET", "/api/v1/preferences"),
  savePreferences: (
    p: Pick<Preferences, "display_name" | "theme" | "accent"> & {
      onboarded?: boolean;
      pinned?: string[];
      pinned_projects?: string[];
      muted?: string[];
      /** A kind left out is turned on. */
      muted_suggestions?: string[];
      /** Turns these kinds on again and leaves every other kind as it is on the server. */
      unmute_suggestions?: string[];
      personal?: PersonalPreferences;
      /** The browser's IANA zone, saved only while the person has set none (`timezone_set`). */
      browser_timezone?: string;
    },
  ) => call<Preferences>("PATCH", "/api/v1/preferences", p),
  /** What voice the workspace has: whether recordings are heard, voice mode, the largest recording. */
  voice: (fresh = false) =>
    fresh
      ? call<VoiceSettings & VoiceModeSettings>("GET", "/api/v1/voice")
      : opening<VoiceSettings & VoiceModeSettings>("/api/v1/voice"),
  /** A recording's words. It is sent as its own bytes; the server decides what it is and keeps nothing. */
  transcribeVoice: async (audio: Blob) => {
    const res = await fetch("/api/v1/voice/transcriptions", {
      method: "POST",
      credentials: "same-origin",
      headers: { "Content-Type": "application/octet-stream" },
      body: audio,
    });
    const data = (await res.json().catch(() => ({}))) as VoiceTranscript;
    if (!res.ok) throw apiError(res.status, data);
    return data as VoiceTranscript;
  },
  /** An agent's own Slack app: its manifest, the link that creates it, and the client it is linked as. */
  agentSlackApp: (name: string) =>
    call<AgentSlackApp>("GET", `/api/v1/agents/${encodeURIComponent(name)}/slack-app`),
  /** Connect an agent's own Slack app from its bot token and signing secret. */
  linkAgentSlackApp: (name: string, token: string, signing: string) =>
    call<AgentSlackApp>("POST", `/api/v1/agents/${encodeURIComponent(name)}/slack-app`, {
      token: { value: token },
      ...(signing ? { signing_secret: { value: signing } } : {}),
    }),
  /** Keep the picture the console drew of an agent, for surfaces that need an image, such as Slack. */
  setAgentMark: async (name: string, png: Blob) => {
    const res = await fetch(`/api/v1/agents/${encodeURIComponent(name)}/mark`, {
      method: "PUT",
      credentials: "same-origin",
      headers: { "Content-Type": "image/png" },
      body: png,
    });
    const data = (await res.json().catch(() => ({}))) as AgentLookView;
    if (!res.ok) throw apiError(res.status, data);
    return data as AgentLookView;
  },
  removePhoto: () => call<Preferences>("DELETE", "/api/v1/preferences/photo"),
  // The picture is sent as its own bytes. The server decides what it is.
  uploadPhoto: async (file: Blob) => {
    const res = await fetch("/api/v1/preferences/photo", {
      method: "PUT",
      credentials: "same-origin",
      body: file,
    });
    const data = (await res.json().catch(() => ({}))) as Preferences;
    if (!res.ok) throw apiError(res.status, data, "The picture could not be uploaded.");
    return data as Preferences;
  },

  suites: () => call<{ suites: SuiteView[] }>("GET", "/api/v1/evals").then((r) => r.suites),
  createSuite: (s: Suite) => call<Suite>("POST", "/api/v1/evals", suiteBody(s)),
  saveSuite: (s: Suite) =>
    call<Suite>("PUT", `/api/v1/evals/${encodeURIComponent(s.name)}`, suiteBody(s)),
  deleteSuite: (name: string) => call<void>("DELETE", `/api/v1/evals/${encodeURIComponent(name)}`),
  runSuite: (name: string) =>
    call<EvalRun>("POST", `/api/v1/evals/${encodeURIComponent(name)}/run`),
  /** A page of the questions behind answers rated down, awaiting review, newest first. */
  evalCandidates: (agent: string, after = "") =>
    call<EvalCandidatePage>(
      "GET",
      `/api/v1/eval-candidates?${new URLSearchParams({ agent, limit: "20", ...(after ? { after } : {}) })}`,
    ),
  /** Adds a candidate's question to a suite as a case with these checks. The answer is never copied. */
  acceptEvalCandidate: (id: string, suite: string, checks: Check[]) =>
    call<Suite>("POST", `/api/v1/eval-candidates/${encodeURIComponent(id)}/accept`, {
      suite,
      checks,
    }),
  dismissEvalCandidate: (id: string) =>
    call<void>("DELETE", `/api/v1/eval-candidates/${encodeURIComponent(id)}`),
  schedules: () =>
    call<{ schedules: ScheduleView[] }>("GET", "/api/v1/schedules").then((r) => r.schedules),
  createSchedule: (s: Schedule) => call<ScheduleView>("POST", "/api/v1/schedules", s),
  /** Change a schedule. Its pause state, creator and recent runs are kept. */
  updateSchedule: (name: string, s: ScheduleEdit) =>
    call<ScheduleView>("PUT", `/api/v1/schedules/${encodeURIComponent(name)}`, s),
  deleteSchedule: (name: string) =>
    call<void>("DELETE", `/api/v1/schedules/${encodeURIComponent(name)}`),
  pauseSchedule: (name: string, paused: boolean) =>
    call<ScheduleView>(
      "POST",
      `/api/v1/schedules/${encodeURIComponent(name)}/${paused ? "pause" : "resume"}`,
    ),
  runSchedule: (name: string) =>
    call<Run>("POST", `/api/v1/schedules/${encodeURIComponent(name)}/run`),

  analytics: (window: string, interval?: { since?: string; until?: string; bucket?: string }) => {
    const params = new URLSearchParams();
    for (const [name, value] of Object.entries(
      interval?.since ? interval : { window, ...interval },
    )) {
      if (value !== undefined) params.set(name, value);
    }
    return call<Summary>("GET", `/api/v1/analytics?${params}`);
  },
  /** The journal, newest first. A list value, such as `type`, is sent once per item. */
  journal: (params: Record<string, string | string[]>) => {
    const query = new URLSearchParams();
    for (const [k, v] of Object.entries(params)) for (const one of [v].flat()) query.append(k, one);
    return call<{ entries: Entry[] }>("GET", `/api/v1/journal?${query}`).then((r) => r.entries);
  },
  trace: (id: string) =>
    call<{ runs: Run[]; spans: Span[] }>("GET", `/api/v1/runs/${encodeURIComponent(id)}/trace`),

  /** Each component the deployment runs on, as last checked. */
  health: () => call<HealthReport>("GET", "/api/health"),
  alerts: () => call<{ alerts: Alert[] }>("GET", "/api/v1/alerts").then((r) => r.alerts),
  ackAlert: (id: string) => call<Alert>("POST", `/api/v1/alerts/${encodeURIComponent(id)}/ack`),
  alertRules: () => call<{ rules: AlertRule[] }>("GET", "/api/v1/alert-rules").then((r) => r.rules),
  createAlertRule: (r: AlertRule) => call<AlertRule>("POST", "/api/v1/alert-rules", r),
  /** Every rule, of every kind, spend included. */
  alertRuleConfigs: () =>
    call<{ rules: AlertRuleConfig[] }>("GET", "/api/v1/alert-rules").then((r) => r.rules),
  /** Create a rule of any kind, spend included. */
  createAlertRuleConfig: (r: AlertRuleConfig) =>
    call<AlertRuleConfig>("POST", "/api/v1/alert-rules", r),
  /** Replace a rule. Its creator, its alerts and its cooldown are kept. */
  updateAlertRule: (name: string, r: AlertRuleEdit) =>
    call<AlertRuleConfig>("PUT", `/api/v1/alert-rules/${encodeURIComponent(name)}`, r),
  /** Pause or resume a rule, keeping everything else about it. */
  setAlertRulePaused: (rule: AlertRuleConfig, paused: boolean) =>
    call<AlertRuleConfig>("PUT", `/api/v1/alert-rules/${encodeURIComponent(rule.name)}`, {
      ...alertRuleEdit(rule),
      paused,
    }),
  deleteAlertRule: (name: string) =>
    call<void>("DELETE", `/api/v1/alert-rules/${encodeURIComponent(name)}`),

  sources: () => call<{ sources: Source[] }>("GET", "/api/v1/knowledge").then((r) => r.sources),
  createSource: (name: string, description: string, configuration?: SourceConfiguration) =>
    call<Source>("POST", "/api/v1/knowledge", {
      name,
      description,
      ...(configuration ? { configuration } : {}),
    }),
  sourceAttachments: (name: string) =>
    call<ListKnowledgeAttachmentsResponse>(
      "GET",
      `/api/v1/knowledge/${encodeURIComponent(name)}/attachments`,
    ).then((result) => result.attachments),
  detachSource: (name: string, target: SourceAttachment) =>
    call<void>(
      "DELETE",
      `/api/v1/knowledge/${encodeURIComponent(name)}/attachment?${new URLSearchParams({ project: target.project || "~", ...(target.channel ? { channel: target.channel } : {}) })}`,
    ),
  attachSource: (name: string, target: { project: string; channel?: string }) =>
    call<SourceAttachment>(
      "PUT",
      `/api/v1/knowledge/${encodeURIComponent(name)}/attachment`,
      target,
    ),
  sourceResources: (name: string) =>
    call<ListKnowledgeResourcesResponse>(
      "GET",
      `/api/v1/knowledge/${encodeURIComponent(name)}/resources`,
    ),
  snapshotSource: (name: string) =>
    call<Source>("POST", `/api/v1/knowledge/${encodeURIComponent(name)}/snapshot`),
  replaceSource: (name: string) =>
    call<Source>("POST", `/api/v1/knowledge/${encodeURIComponent(name)}/replace`),
  sourceSyncSettings: (
    name: string,
    input: { every_seconds: number; stop_after_seconds: number },
  ) => call<Source>("PUT", `/api/v1/knowledge/${encodeURIComponent(name)}/sync-settings`, input),
  sourceLinkRules: () => call<SourceLinkRule[]>("GET", "/api/v1/source-link-rules"),
  saveSourceLinkRule: (rule: SourceLinkRule, creating = false) => {
    const { id, copied_from, ...input } = rule;
    return call<SourceLinkRule>(
      creating ? "POST" : "PUT",
      creating
        ? "/api/v1/source-link-rules"
        : `/api/v1/source-link-rules/${encodeURIComponent(id)}`,
      input,
    );
  },
  deleteSourceLinkRule: (id: string) =>
    call<void>("DELETE", `/api/v1/source-link-rules/${encodeURIComponent(id)}`),
  previewSourceLinkRules: (resource: SourceRuleResource) =>
    call<{ matches: SourceRuleMatch[] }>("POST", "/api/v1/source-link-rules/preview", resource),
  clientCapabilities: (id: string) =>
    call<ClientCapabilities>("GET", `/api/v1/clients/${encodeURIComponent(id)}/capabilities`),
  saveClientCapabilities: (id: string, input: ClientCapabilityInput) =>
    call<ClientCapabilities>(
      "PUT",
      `/api/v1/clients/${encodeURIComponent(id)}/capabilities`,
      input,
    ),
  setSlackDirection: (project: string, channel: Channel, direction: BridgeDirection) =>
    call<Channel>("PATCH", `${projectAt(project)}/channels/${encodeURIComponent(channel.name)}`, {
      version: channel.version,
      title: channel.title ?? "",
      purpose: channel.purpose ?? "",
      default: channel.default ?? "",
      slack: { ...channel.slack, direction },
    }),
  clientBindings: (id: string) =>
    call<ListClientBindingsResponse>(
      "GET",
      `/api/v1/clients/${encodeURIComponent(id)}/bindings`,
    ).then((result) => result.bindings),

  sourceLinkSuggestions: (
    client?: string,
    knowledge?: string,
    state: SourceLinkSuggestion["state"] = "suggested",
  ) =>
    call<ListSourceLinkSuggestionsResponse>(
      "GET",
      `/api/v1/source-link-suggestions?${new URLSearchParams({ state, limit: "200", ...(client ? { client } : {}), ...(knowledge ? { knowledge } : {}) })}`,
    ).then((result) => result.suggestions),
  decideSourceLink: (
    id: string,
    action: DecideSourceLinkSuggestionBody["action"],
    version: number,
  ) =>
    call<SourceLinkSuggestion>(
      "POST",
      `/api/v1/source-link-suggestions/${encodeURIComponent(id)}/decision`,
      { action, version },
    ),
  sourceDependencies: (name: string) =>
    call<SourceDependencies>("GET", `/api/v1/knowledge/${encodeURIComponent(name)}/dependencies`),
  configureSource: (name: string, config: SourceConfiguration) =>
    call<Source>("PUT", `/api/v1/knowledge/${encodeURIComponent(name)}/configuration`, config),
  connectSource: (name: string, ref: string) =>
    call<Source>("PUT", `/api/v1/knowledge/${encodeURIComponent(name)}/credential`, { ref }),
  syncSource: (name: string) =>
    call<Source>("POST", `/api/v1/knowledge/${encodeURIComponent(name)}/sync`),
  deleteSource: (name: string) =>
    call<void>("DELETE", `/api/v1/knowledge/${encodeURIComponent(name)}`),
  documents: (name: string) =>
    call<{ documents: Doc[] }>(
      "GET",
      `/api/v1/knowledge/${encodeURIComponent(name)}/documents`,
    ).then((r) => r.documents),
  addDocument: (name: string, d: { title: string; uri: string; text: string }) =>
    call<Doc>("POST", `/api/v1/knowledge/${encodeURIComponent(name)}/documents`, d),
  /** Starts a private conversation that continues an imported document, as it was listed. */
  continueImport: (name: string, id: string, body: ContinueImportedDocumentBody) =>
    call<Thread>(
      "POST",
      `/api/v1/knowledge/${encodeURIComponent(name)}/documents/${encodeURIComponent(id)}/continue`,
      body,
    ),
  removeDocument: (name: string, id: string) =>
    call<void>(
      "DELETE",
      `/api/v1/knowledge/${encodeURIComponent(name)}/documents/${encodeURIComponent(id)}`,
    ),
  excludeDocument: (name: string, id: string, excluded: boolean) =>
    call<Doc>(
      "PATCH",
      `/api/v1/knowledge/${encodeURIComponent(name)}/documents/${encodeURIComponent(id)}`,
      { excluded },
    ),
  saveVariant: (name: string, variant: string) =>
    call<{ name: string }>("POST", `/api/v1/knowledge/${encodeURIComponent(name)}/variants`, {
      name: variant,
    }),
  deleteVariant: (name: string, variant: string) =>
    call<void>(
      "DELETE",
      `/api/v1/knowledge/${encodeURIComponent(name)}/variants/${encodeURIComponent(variant)}`,
    ),
  searchKnowledgeDetailed: (q: string, source: string, variant = "") =>
    call<{ hits: Hit[]; warnings?: { source: string; cause: string }[] }>(
      "GET",
      `/api/v1/knowledge/search?${new URLSearchParams(variant ? { q, source, variant } : { q, source })}`,
    ),
  searchKnowledge: (q: string, source: string, variant = "") =>
    call<{ hits: Hit[] }>(
      "GET",
      `/api/v1/knowledge/search?${new URLSearchParams(variant ? { q, source, variant } : { q, source })}`,
    ).then((r) => r.hits),
  catalog: (q?: string) =>
    call<CatalogPage>("GET", `/api/v1/catalog${q ? `?${new URLSearchParams({ q })}` : ""}`),
  /** The corpora the caller may read, by name (docs/architecture/sources.md#corpora). */
  corpora: () => call<{ corpora: Corpus[] }>("GET", "/api/v1/corpora").then((r) => r.corpora),
  corpus: (name: string) => call<Corpus>("GET", corpusPath(name)),
  createCorpus: (input: CorpusCreate) => call<Corpus>("POST", "/api/v1/corpora", input),
  /** Only the owner changes a corpus; with `version`, a change after someone else's is refused (409). */
  updateCorpus: (name: string, change: CorpusChange) =>
    call<Corpus>("PATCH", corpusPath(name), change),
  deleteCorpus: (name: string, version?: number) =>
    call<void>("DELETE", `${corpusPath(name)}${version ? `?version=${version}` : ""}`),
  addCorpusMember: (name: string, member: CorpusMemberRef) =>
    call<Corpus>("POST", `${corpusPath(name)}/members`, member),
  /** The search an agent's corpus_search runs, with the caller's own access. */
  searchCorpus: (name: string, q: string) =>
    call<CorpusSearch>("GET", `${corpusPath(name)}/search?${new URLSearchParams({ q })}`),
  /** A corpus's slice of the workspace graph, as the caller may see it, and its health. */
  corpusGraph: (name: string) => call<GraphView>("GET", `${corpusPath(name)}/graph`),
  /** The owner rebuilds the slice now. */
  buildCorpusGraph: (name: string) => call<GraphView>("POST", `${corpusPath(name)}/graph/build`),
  /** Confirm, decline or hand off who owns a document or table. */
  /** The workspace graph across every corpus the caller may read, and its health. */
  workspaceGraph: () => call<GraphView>("GET", "/api/v1/graph"),
  decideGraphOwner: (id: string, action: OwnerAction) =>
    call<GraphNodeView>("POST", `/api/v1/graph/nodes/${encodeURIComponent(id)}/owner`, action),
  /** Propose types from the warehouse tables a corpus holds; kept as `proposed_ontology`. */
  inferOntology: (name: string) => call<Corpus>("POST", `${corpusPath(name)}/ontology/infer`),
  /** Accept the proposed types named, or every one when none is named. */
  acceptOntology: (name: string, types?: string[]) =>
    call<Corpus>("POST", `${corpusPath(name)}/ontology/accept`, types ? { types } : {}),
  discardOntology: (name: string) => call<Corpus>("POST", `${corpusPath(name)}/ontology/discard`),
  /** A Snowflake connector that holds no credential: each reader gives their own login. */
  createSnowflakeConnector: (input: SnowflakeSetupInput) =>
    call<CatalogConnector>("POST", "/api/v1/catalog/connectors/snowflake", input),
  /** Your own login to a warehouse: a reference, or the token where the workspace keeps values. */
  putCatalogLogin: (name: string, login: CatalogLoginInput) =>
    call<void>("PUT", `/api/v1/catalog/connectors/${encodeURIComponent(name)}/login`, login),
  deleteCatalogLogin: (name: string) =>
    call<void>("DELETE", `/api/v1/catalog/connectors/${encodeURIComponent(name)}/login`),
  removeCorpusMember: (name: string, member: CorpusMemberRef) =>
    call<Corpus>(
      "DELETE",
      `${corpusPath(name)}/members/${member.kind}/${encodeURIComponent(member.name)}`,
    ),
  crawlCatalogConnector: (name: string) =>
    call<CatalogConnector>("POST", `/api/v1/catalog/connectors/${encodeURIComponent(name)}/crawl`),
  publishCatalogConnector: (name: string) =>
    call<CatalogConnector>(
      "POST",
      `/api/v1/catalog/connectors/${encodeURIComponent(name)}/publish`,
    ),
  withdrawCatalogConnector: (name: string) =>
    call<CatalogConnector>(
      "DELETE",
      `/api/v1/catalog/connectors/${encodeURIComponent(name)}/publish`,
    ),
  logout: () => call<void>("POST", "/auth/logout"),
};

/** A query naming records by id, as a read of only those takes them: `id` once for each. */
export function named(
  ids: readonly string[],
  params: Record<string, string> = {},
): URLSearchParams {
  const q = new URLSearchParams(params);
  for (const id of ids) q.append("id", id);
  return q;
}

/** The types that change a run's state. Its text, tools, usage and actions do not. */
export const runStateTypes = [
  "run.accepted.v1",
  "run.started.v1",
  "run.parked.v1",
  "run.child.parked.v1",
  "run.resumed.v1",
  "run.completed.v1",
  "run.failed.v1",
  "run.stopped.v1",
] as const satisfies readonly RunEvent["type"][];

/**
 * Subscribe to the tenant's run events, narrowed to one run and to some type
 * prefixes when given. `onOpen` fires on every (re)connect, and the stream
 * then replays what the bus still holds, so a caller that folds events into
 * state resets that state in `onOpen`. The stream is closed while its tab is
 * hidden and reconnects, with `onOpen`, when the tab is shown; while the
 * browser has no connection to spare, `onOpen` is called now and then
 * instead (stream.ts).
 */
export function subscribe(
  /** `thread` follows one conversation as its room, and takes `type` alone. */
  filter: { run?: string; thread?: string; type?: readonly string[] },
  handlers: {
    /**
     * The stream connected. `resumed` is false for the first connection made
     * without waiting, which has missed nothing, and true for every other: a
     * reconnect, a return from a hidden tab, or a read made in a stream's place.
     */
    onOpen?: (resumed: boolean) => void;
    onEvent: (e: RunEvent) => void;
    onState?: (live: boolean) => void;
    /** The inbox changed. It arrives as a named event, apart from run events. */
    onInbox?: () => void;
    /** Something happened in a shared thread, named by id: a message was posted, or its record changed. */
    onThread?: (id: string) => void;
    /** A large conversation's tail: how much happened, to be read from the conversation. */
    onPage?: (page: RoomPage) => void;
  },
): () => void {
  const query = new URLSearchParams();
  for (const t of filter.type ?? []) query.append("type", t);
  if (filter.run) query.set("run", filter.run);
  if (filter.thread) query.set("thread", filter.thread);
  const qs = query.toString();
  return openStream(
    `/api/v1/events${qs ? `?${qs}` : ""}`,
    (source, resumed) => {
      // A source reconnects by itself after an error, and opens again when it does.
      let again = resumed;
      source.onopen = () => {
        handlers.onOpen?.(again);
        again = true;
        handlers.onState?.(true);
      };
      source.onerror = () => handlers.onState?.(false);
      source.onmessage = (m) => {
        try {
          handlers.onEvent(JSON.parse(m.data as string) as RunEvent);
        } catch {
          // A frame that is not an event is ignored rather than fatal.
        }
      };
      source.addEventListener("inbox", () => handlers.onInbox?.());
      source.addEventListener("thread", (m) => {
        try {
          const notice = JSON.parse((m as MessageEvent).data as string) as { id?: unknown };
          handlers.onThread?.(typeof notice.id === "string" ? notice.id : "");
        } catch {
          handlers.onThread?.("");
        }
      });
      source.addEventListener("page", (m) => {
        try {
          handlers.onPage?.(JSON.parse((m as MessageEvent).data as string) as RoomPage);
        } catch {
          // A page that does not read is ignored, as a frame is.
        }
      });
      // With no connection to spare, the caller reads again as it would on a reconnect.
    },
    { poll: () => handlers.onOpen?.(true), onPause: () => handlers.onState?.(false) },
  );
}

// ---------------------------------------------------------------------------
// Call governance: which agents may call an agent, and its approval queue.
// The callee decides. These mirror CallPolicy, CallPolicyInput and Reach in
// api/openapi.yaml.
// ---------------------------------------------------------------------------

/** Which agents may call an agent: anyone its spec allows, only those listed, or none. */
export type CallCallers = "anyone" | "listed" | "none";
/** Which admitted calls wait for a person. `unlisted` holds every caller not in `trusted`. */
export type CallApproval = "never" | "always" | "unlisted";

export interface CallPolicyInput {
  callers: CallCallers;
  /** The callers admitted when `callers` is `listed`. */
  allow?: string[];
  approval: CallApproval;
  /** Callers whose calls skip approval when `approval` is `unlisted`. */
  trusted?: string[];
  /** Subjects, and roles as "role:<name>". Empty means managers and admins. */
  approvers?: string[];
  self_approval?: boolean;
  /** How long a held call waits before it is denied. 0 means a day. */
  expires_seconds?: number;
}

export interface CallPolicy extends Required<CallPolicyInput> {
  agent: string;
  /** 0 is the default of an agent with no stored policy. */
  version: number;
  updated_by?: string;
  /** What whoever last saved it is called. Shown in place of `updated_by`, the subject. */
  updated_by_name?: string;
  updated_at?: string;
}

/** Whether one agent (the caller in the path) may call another. */
export interface Reach {
  agent: string;
  /** The callee's policy accepts calls from the caller. */
  admits: boolean;
  /** The caller's spec lists the callee in its spawn allowlist. */
  in_spawn: boolean;
  approval: "never" | "required";
  reason: string;
}

/** One message of an approval queue, with the fields the queue needs. */
export interface QueuedApproval {
  id: string;
  subject: string;
  state: string;
  /** When it was raised. */
  at?: string;
  source: {
    run?: string;
    agent?: string;
    target?: string;
    thread?: string;
    /** The conversation's title, for a reader who may see it. */
    thread_title?: string;
    project?: string;
  };
  parts: {
    id: string;
    /** What the reader may do with it: approve and deny, or nothing. */
    actions?: string[] | null;
    /** How it was settled, once it was. */
    outcome?: { action: string; by?: string; by_name?: string; at?: string; note?: string };
    question?: {
      run: string;
      id: string;
      prompt: string;
      approvers?: string[];
      expires_at?: string;
      tool?: { name: string; acts_for_person?: boolean };
      /** The person whose own credentials an answer may reach, by subject: only they add a note. */
      steered_for?: string;
      /** What that person is called. Shown in place of `steered_for`, the subject. */
      steered_for_name?: string;
      /** What the approval agent said about the call, whatever it decided. */
      judgement?: Judgement;
    };
  }[];
}

/** The approval agent's view of one approval. Mirrors InboxJudgement in api/openapi.yaml. */
export interface Judgement {
  decision: "allow" | "ask" | "deny";
  reason: string;
  references?: string[];
  /** What the workspace's own schema adds, such as a risk level, in the order the agent gave them. */
  fields?: { name: string; label: string; value: string }[];
  /** The approval agent's run that decided. */
  run?: string;
}

const agentPath = (name: string) => `/api/v1/agents/${encodeURIComponent(name)}`;

export const callGovernance = {
  /** An agent's call policy, or its default (version 0). Needs agents:read. */
  policy: (agent: string) => call<CallPolicy>("GET", `${agentPath(agent)}/call-policy`),
  /** Replace an agent's call policy. Needs agents:write. */
  setPolicy: (agent: string, policy: CallPolicyInput) =>
    call<CallPolicy>("PUT", `${agentPath(agent)}/call-policy`, policy),
  /** For an agent as a caller, every other agent and whether it may call it. Needs agents:read. */
  reachable: (agent: string) =>
    call<{ agents: Reach[]; truncated: boolean }>("GET", `${agentPath(agent)}/reachable`),
  /**
   * An agent's queue of calls waiting for approval: approvals it raised, or
   * that would call it. Only what the caller may see and answer is listed.
   */
  approvalQueue: (agent: string, state: "open" | "resolved" | "all" = "open") =>
    call<{ messages: QueuedApproval[]; next: string | null }>(
      "GET",
      `/api/v1/inbox?${new URLSearchParams({ kind: "approval", agent, state })}`,
    ),
};

/** Who answers an untagged message in a place, and where that is set: `thread`, `client`, `channel`, or `project:<name>`. An empty agent is nobody. */
export interface ThreadAnswers {
  agent: string;
  from: string;
  /** Why the default cannot answer, when it has stopped being available. */
  unavailable?: string;
}

export interface ThreadParticipant {
  kind: "person" | "agent";
  /** A person's subject or an agent's name. */
  name: string;
  owner?: boolean;
  added_by?: string;
  at: string;
}

/** A shared thread's record. A conversation from before threads reads at version 0. */
/** Who gave a session its title. The server replaces only a placeholder, so a person's title stays. */
export type TitleSource = "placeholder" | "generated" | "person";

export interface Thread {
  id: string;
  project: string;
  channel: string;
  title?: string;
  title_source?: TitleSource;
  visibility: "shared" | "private";
  participants: ThreadParticipant[];
  default?: string;
  /** The agents an untagged message goes to, from the + menu, and how: each that decides to join, or every one. */
  agents?: string[];
  mode?: "join" | "all";
  read_only?: boolean;
  fork?: {
    source_thread: string;
    through: string;
    by: string;
    at: string;
    sources?: string[];
    cut?: number;
    context: {
      kind: "person" | "agent" | "system";
      by: string;
      name?: string;
      text: string;
      at: string;
    }[];
  };
  /** The imported conversation it continues: the pinned revision and the turns its agent is sent. */
  import?: ThreadImport;
  /**
   * How its gated tool actions are approved: absent is Ask, a person; auto is Auto, where the
   * approval agent approves and answers what the session settles for `by` (DES-057, DES-079).
   */
  approval?: { mode: "auto"; by: string; roles?: string[]; at: string };
  /** The inbox id of the announcement a reply to which, in Slack, started the thread. */
  announcement?: string;
  /** The Slack thread this thread is, when it was started from Slack. It never changes. */
  surface?: { client: string; channel: string; ts: string };
  /** A session's own: its agent, and what it was set up with before its first message. */
  session?: {
    agent: string;
    parent: string;
    label?: string;
    source_alert?: string;
    image?: string;
    repos?: string[];
    side?: boolean;
  };
  version: number;
  created_by: string;
  created_at: string;
  updated_at: string;
}

export interface ThreadMention {
  kind: "agent" | "person" | "sme" | "skill" | "role";
  /** The agent, the person's subject, or the experts' topic. */
  name: string;
  run?: string;
  refused?: string;
}

/** A person's turn in a thread. It starts no run of its own. */
export interface ThreadMessage {
  id: string;
  thread: string;
  prev?: string;
  by: string;
  name: string;
  text: string;
  mentions: ThreadMention[];
  answers?: { run: string; question: string };
  /** Set on a message posted while agents worked: queued, replacing that work, or stopping it. */
  followup?: ThreadFollowup;
  via: string;
  surface_id?: string;
  /** Files posted with it, by name where the poster gave one. */
  attachments?: {
    name?: string;
    alt?: string;
    media_type: string;
    digest?: string;
    unread?: string;
  }[];
  /** A command its author ran in the session's sandbox ("!" and the command), and how it came out. */
  command?: ThreadCommand;
  handoff?: { from: string; to: string };
  who_answers?: { from: string; to: string };
  unanswered?: string;
  /** Sent by an agent from another session (`message_session`), for the person in `by`: that session's ID, never its project or title. */
  from_session?: { session: string; agent: string; run: string; hops: number };
  at: string;
}

/**
 * The announcement a thread was started from, as it stands now: who posted
 * it, a person by handle, an agent by name, or humagen itself (`system`, by
 * `humagen`) for a release's notes, and what it says. A withdrawn one says
 * nothing more.
 */
export interface ThreadAnnouncement {
  id: string;
  kind: "person" | "agent" | "system";
  by: string;
  name?: string;
  subject?: string;
  text?: string;
  withdrawn?: boolean;
  at: string;
}

/** Something a run cited or a context read drew on. */
export interface TraceSource {
  title: string;
  url?: string;
}

/** One tool call in a trace. Input and output are left out when withheld. */
export interface TraceTool {
  /** `htu_<run>_<seq>`, as the response stream names the call. */
  id: string;
  name: string;
  at: string;
  /** How long it ran; absent while it runs. */
  ms?: number;
  input?: Record<string, unknown>;
  output?: string;
  error?: string;
  withheld: boolean;
}

/** One get_context call in a trace. */
export interface TraceContext {
  id: string;
  at: string;
  ms?: number;
  request: string;
  /** The place it read, such as slack://team/channel/ts. */
  reference: string;
  summary: string;
  sources: TraceSource[];
  truncated: boolean;
  error?: string;
  withheld: boolean;
}

/** An action a run waited on a person for. `ask` is one still waiting. */
export interface TraceApproval {
  /** The question's own id: what the run's answer route takes. */
  id: string;
  /** The id of the call it gates, when it gates one. */
  tool?: string;
  action: string;
  decision: "allow" | "deny" | "ask";
  by?: string;
  note?: string;
  at?: string;
}

/** A question a run asked a person with ask_person: a choice among options, or a reply in words. */
export interface TraceQuestion {
  id: string;
  /** The call that asked it, `htu_<run>_<n>`: what an answer names. */
  tool?: string;
  kind: "choice" | "reply";
  prompt: string;
  options: string[];
  /** asked while it waits; expired when nobody answered in time; closed when its run ended first. */
  status: "asked" | "answered" | "expired" | "closed";
  answer?: string;
  by?: string;
  at?: string;
}

/** Why a message's answer came from where it did, on the root run the platform chose: the agents it mentioned, or a search match. */
export interface TracePick {
  decision: "answer_myself" | "delegate";
  agents: string[];
  reason: string;
  matched: string[];
}

/** One run in a trace and what it did, with the runs it called beneath it. */
export interface TraceNode {
  run: string;
  agent: string;
  status: "accepted" | "running" | "parked" | "completed" | "failed" | "stopped";
  started_at: string;
  ended_at?: string;
  ms: number;
  /** Micro-USD, what it called included once they ended. */
  cost?: number;
  pick?: TracePick;
  model?: string;
  answer?: string;
  error?: string;
  tools: TraceTool[];
  context: TraceContext[];
  repository_context?: ContextLoaded;
  sources: TraceSource[];
  approvals: TraceApproval[];
  /** Absent from a server older than questions in traces. */
  questions?: TraceQuestion[];
  children: TraceNode[];
}

/** A message as the messages API reads it with depth: the fields the console uses. */
export interface MessageNode {
  id: string;
  session: string;
  role: "user" | "assistant";
  /** The audience its root's place reported, when one did. */
  audience?: { kind: "public" | "private" | "group" | "direct" };
}

/** What ran to answer a message, as the reader may see it. */
export interface MessageTrace {
  message: string;
  nodes: TraceNode[];
  /** Runs and child sessions left out because the reader may not read them. */
  hidden: number;
  truncated: boolean;
}

/**
 * The question a parked run waits on, as the reader stands to it: whether
 * they may answer it, and whom it is for otherwise.
 */
export interface ThreadAsk {
  question: string;
  yours: boolean;
  for: "anyone" | "person" | "experts" | "answerers" | "owners" | "nobody";
  /** The experts' topic, for `experts`. Absent is every expert. */
  topic?: string;
  /** The person it is for, by handle, for `person`. */
  person?: string;
  /** What the project whose owners it is for is called, for `owners`. Absent for the workspace and a project the reader may not see. */
  owners_of?: string;
}

export interface ThreadTurn {
  kind: "message" | "run" | "announcement";
  message?: ThreadMessage;
  run?: Run;
  announcement?: ThreadAnnouncement;
  /** On a run parked on a question a person answers: the first of `asks`. */
  ask?: ThreadAsk;
  /** Every question a parked run waits on that a person answers. Absent from a server older than batches of questions. */
  asks?: ThreadAsk[];
}

/** An archived conversation waiting on an admin to approve its deletion. */
export interface Deletion {
  id: string;
  title: string;
  project: string;
  archived_by: string;
  archived_at: string;
  delete_after: string;
  requested: boolean;
  due: boolean;
  messages: number;
}

export interface ThreadPage {
  thread: Thread;
  turns: ThreadTurn[];
  next: string | null;
  answers: ThreadAnswers;
  /** Sessions offered for mentions. */
  sessionAgents?: string[];
  specialists?: AgentSession["children"];
  whoAnswers?: AgentSession["who_answers"];
  /** Session coordinator and source. */
  coordinator?: AgentSession["coordinator"];
}

export type ThreadRule =
  | "tagged"
  | "people"
  | "reply"
  | "post_only"
  | "named"
  | "open"
  | "routed"
  | "untagged"
  | "default"
  | "followup";

/** What posting a message did. */
export interface ThreadPosted {
  originDelivery?: AgentSession["delivery"];
  thread: Thread;
  message: ThreadMessage;
  runs: Run[];
  notified: string[];
  refused: ThreadMention[];
  rule: ThreadRule;
  reason?: string;
}

/** Project channel and responders. */
export interface Channel {
  project: string;
  name: string;
  title?: string;
  purpose?: string;
  default?: string;
  /** Bound Slack threads are shared here. */
  slack?: { client: string; channel: string; direction?: BridgeDirection };
  archived?: boolean;
  managed?: string;
  version: number;
  created_by?: string;
  created_at: string;
  updated_by?: string;
  updated_at: string;
  answers: ThreadAnswers;
}

export interface ProjectExpert {
  /** A person's subject, or `role:<name>`. */
  who: string;
  topics: string[];
}

/** One person in the directory, as the typeahead shows them. */
export interface DirectoryPerson {
  subject: string;
  name?: string;
  handle: string;
  picture: string | null;
}

/** A thread after a share, and the people the share named who were not added, each with why. */
export type ThreadShared = ThreadPage & { not_added: { handle: string; reason: string }[] };

/** A skill a `$name` picks for the agent a message tags, or for the agents that join, and the project that declares it. */
export type Skill = ProjectSkillRef;
export type { MentionItem, MentionKind };

/** Which agents may answer in a project. */
export interface ProjectAvailability {
  version: number;
  available: { all: boolean; names: string[] };
  homes: string[];
  default_resolved: { agent: string; from: string } | null;
}

/** A project's API path: `~` is the workspace itself. */
const projectAt = (name: string) => `/api/v1/projects/${projectPath(name)}`;
const threadPath = (id: string) => `/api/v1/sessions/${encodeURIComponent(id)}`;

/** Channels, experts and shared threads: where people and agents work together. */
export const coworking = {
  fork: (
    id: string,
    input: {
      through: string;
      title?: string;
      agents?: string[];
      mode?: "join" | "all";
      sources?: string[];
    },
  ) => call<Thread>("POST", `${threadPath(id)}/forks`, input),
  bringBack: (id: string, input: { run: string; text?: string }) =>
    call<ThreadMessage>("POST", `${threadPath(id)}/bring-back`, input),
  participants: (
    id: string,
    input: {
      version: number;
      add?: { kind: "person" | "agent"; name: string }[];
      remove?: string[];
    },
  ) => call<Thread>("PATCH", `${threadPath(id)}/participants`, input),
  channels: (project: string) =>
    call<{ channels: Channel[] }>("GET", `${projectAt(project)}/channels`).then((r) => r.channels),
  createChannel: (
    project: string,
    c: { name: string; title?: string; purpose?: string; default?: string; slack?: SlackBinding },
  ) => call<Channel>("POST", `${projectAt(project)}/channels`, c),
  updateChannel: (
    project: string,
    name: string,
    c: { version: number; title: string; purpose: string; default: string },
  ) => call<Channel>("PATCH", `${projectAt(project)}/channels/${encodeURIComponent(name)}`, c),
  archiveChannel: (project: string, name: string) =>
    call<void>("DELETE", `${projectAt(project)}/channels/${encodeURIComponent(name)}`),
  experts: (project: string) =>
    call<{ version: number; experts: ProjectExpert[] }>("GET", `${projectAt(project)}/experts`),
  setExperts: (project: string, version: number, experts: ProjectExpert[]) =>
    call<{ version: number; experts: ProjectExpert[] }>("PUT", `${projectAt(project)}/experts`, {
      version,
      experts,
    }),
  /** The knowledge sources a project names, and what a run filed in it is grounded in. */
  knowledge: (project: string) => call<ProjectKnowledge>("GET", `${projectAt(project)}/knowledge`),
  /** Replaces the sources a project names, as a whole, from the version read. */
  setKnowledge: (project: string, version: number, knowledge: string[]) =>
    call<ProjectKnowledge>("PUT", `${projectAt(project)}/knowledge`, { version, knowledge }),
  /** One page of a channel's threads, most recently active first. */
  threads: (project: string, channel: string, before?: string) => {
    const q = new URLSearchParams({
      view: "thread",
      project: project === "" ? "~" : project,
      channel,
      limit: "30",
    });
    if (before) q.set("before", before);
    return call<{ threads: ThreadSummary[]; next: string | null }>("GET", `/api/v1/sessions?${q}`);
  },
  /** A thread and one page of its turns, the newest first; `before` reads the page above. */
  thread: (id: string, before?: string, around?: string) => {
    const query = before
      ? `?${new URLSearchParams({ before })}`
      : around && id.startsWith("s_")
        ? `?${new URLSearchParams({ around })}`
        : "";
    return id.startsWith("s_")
      ? call<AgentSession>("GET", `/api/v1/sessions/${encodeURIComponent(id)}${query}`).then(
          sessionPage,
        )
      : call<ThreadPage>(
          "GET",
          `${threadPath(id)}?${new URLSearchParams(before ? { view: "thread", before } : { view: "thread" })}`,
        );
  },
  /**
   * Starts a thread: private unless `visibility` says shared, read then by
   * the people in it alone until it is shared. A message starts a run only
   * for the agents it tags. `page`: a private session as read.
   */
  start: (t: {
    uploads?: import("@humagen/core").QueuedUpload[];
    project: string;
    channel: string;
    text: string;
    title?: string;
    visibility?: "shared" | "private";
    agents?: string[];
    mode?: "join" | "all";
    /** A private session's image and repositories, chosen before its first message. */
    image?: string;
    repos?: string[];
    /** The text is "!" and a command to run in the new session's sandbox, in place of a message to its agent. */
    command?: boolean;
    approval_mode?: "ask" | "auto";
    force_ask?: boolean;
  }): Promise<ThreadPosted & { page?: ThreadPage }> =>
    t.visibility === "shared"
      ? call<ThreadPosted>("POST", "/api/v1/sessions?view=thread", t)
      : call<AgentSession>("POST", "/api/v1/sessions", {
          text: t.text,
          uploads: t.uploads,
          project: t.project,
          agent: t.agents?.[0],
          ...(t.image && t.image !== "default" ? { image: t.image } : {}),
          ...(t.repos?.length ? { repos: t.repos } : {}),
          ...(t.command ? { command: true } : {}),
          approval_mode: t.approval_mode,
          ...(t.force_ask ? { force_ask: true } : {}),
        }).then((session) => ({ ...sessionPosted(session), page: sessionPage(session) })),
  /**
   * Shares a private thread in a project's channel (general unless named)
   * and adds people by handle. The project may change only while the thread
   * has no runs: the server answers 409 otherwise.
   */
  placement: (id: string, project: string, channel: string) =>
    call<PlacementPreview>(
      "GET",
      `${threadPath(id)}/placement?${new URLSearchParams({ project: project || "~", channel })}`,
    ),
  publishSummary: (
    id: string,
    body: { project: string; channel: string; summary: string; placement_token: string },
  ) => call<Thread>("POST", `${threadPath(id)}/publication`, body),
  share: (id: string, s: ThreadShare) => call<ThreadShared>("POST", `${threadPath(id)}/share`, s),
  /** Sets how a conversation's gated tool actions are approved: ask, or auto or decide for the caller. */
  setApprovalMode: (id: string, mode: "ask" | "auto") =>
    call<Thread>("PUT", `${threadPath(id)}/approval`, { mode }),
  /** The skills a `$name` can pick in a project. */
  skills: (project: string) =>
    call<{ skills: Skill[] }>(
      "GET",
      `/api/v1/skills?${new URLSearchParams({ project: project === "" ? "~" : project })}`,
    ).then((r) => r.skills),
  /** The kinds a `@kind:name` mention can take in a project, such as sme and skill. */
  mentionKinds: (project: string) =>
    call<{ kinds?: MentionKind[] }>(
      "GET",
      `/api/v1/mentions?${new URLSearchParams({ project: project === "" ? "~" : project })}`,
    ).then((r) => r.kinds ?? []),
  /** At most 20 items of one mention kind, whose names start with `q`. */
  mentionItems: (project: string, kind: string, q: string) =>
    call<{ items?: MentionItem[] }>(
      "GET",
      `/api/v1/mentions?${new URLSearchParams({ project: project === "" ? "~" : project, kind, q })}`,
    ).then((r) => r.items ?? []),
  post: (id: string, m: SessionPostInput) =>
    id.startsWith("s_")
      ? call<AgentSession>("POST", `/api/v1/sessions/${encodeURIComponent(id)}/messages`, m).then(
          sessionPosted,
        )
      : call<ThreadPosted>("POST", `${threadPath(id)}/messages?view=thread`, m),
  /** Changes a thread's record: its title, visibility, default, the agents it routes to and how, and while it has no runs, where it lives. */
  update: (
    id: string,
    t: {
      version: number;
      title: string;
      visibility: "shared" | "private";
      default: string;
      agents?: string[];
      mode?: "join" | "all";
      project?: string;
      channel?: string;
    },
  ) => call<Thread>("PATCH", threadPath(id), t),
  /** Renames a conversation, keeping everything else as it stands. */
  rename: (id: string, title: string) =>
    call<ThreadPage>("GET", `${threadPath(id)}?view=thread&limit=1`).then(({ thread: t }) =>
      call<Thread>("PATCH", threadPath(id), {
        version: t.version,
        title,
        visibility: t.visibility,
        default: t.default || "",
        agents: t.agents,
        mode: t.mode,
      }),
    ),
  /** Moves a conversation to another project, keeping everything else as it stands. */
  move: (id: string, project: string) =>
    call<ThreadPage>("GET", `${threadPath(id)}?view=thread&limit=1`).then(({ thread: t }) =>
      call<Thread>("PATCH", threadPath(id), {
        version: t.version,
        title: t.title || "",
        visibility: t.visibility,
        default: t.default || "",
        agents: t.agents,
        mode: t.mode,
        project: project === "" ? "~" : project,
        channel: "general",
      }),
    ),
  /** The caller's own marks on conversations. */
  marks: () => call<Marks>("GET", "/api/v1/marks"),
  /** Archives a conversation for the caller alone, brings it back, or marks it read. */
  markThread: (id: string, mark: { archived?: boolean; read?: boolean }) =>
    call<Marks>("PATCH", `${threadPath(id)}/marks`, mark),
  /** Dismisses a one-time tip for the caller. */
  dismissTip: (name: string) => call<Marks>("POST", "/api/v1/marks/tips", { name }),
  /** Dismisses a Home next step by its run. */
  dismissStep: (run: string) => call<Marks>("POST", "/api/v1/marks/steps", { run }),
  /** Archives a conversation: hidden now, queued for an admin to delete in 30 days, or at once with deleteNow. */
  archive: (id: string, deleteNow = false) =>
    call<Thread>("POST", `${threadPath(id)}/archive`, { delete_now: deleteNow }),
  unarchive: (id: string) => call<Thread>("DELETE", `${threadPath(id)}/archive`),
  deletions: () =>
    call<{ deletions: Deletion[] }>("GET", "/api/v1/deletions").then((r) => r.deletions),
  approveDeletion: (id: string) =>
    call<void>("POST", `/api/v1/deletions/${encodeURIComponent(id)}/approve`),
  rejectDeletion: (id: string) =>
    call<void>("POST", `/api/v1/deletions/${encodeURIComponent(id)}/reject`),
  /** The workspace's people whose name or handle holds `q`, for the @ typeahead. */
  people: (q: string, limit = 8) =>
    call<{ people: DirectoryPerson[] }>(
      "GET",
      `/api/v1/people?${new URLSearchParams({ q, limit: String(limit) })}`,
    ).then((r) => r.people),
  /** Which agents may answer in a project, for the @ typeahead. */
  available: (project: string) => call<ProjectAvailability>("GET", `${projectAt(project)}/agents`),
};

export type ReadAuditRecord = {
  subject: string;
  project: string;
  thread?: string;
  route: string;
  at: string;
};

function operationPolicyPath(scope: "workspace" | "agent" | "project" | "personal", name: string) {
  if (scope === "personal") return "/api/v1/me/action-policy";
  if (scope === "workspace") return "/api/v1/action-policy";
  return `/api/v1/${scope === "agent" ? "agents" : "projects"}/${encodeURIComponent(name || "~")}/action-policy`;
}

export interface ProjectForkOperation {
  id: string;
  source: string;
  destination: string;
  state: "preparing" | "failed" | "ready";
  error?: string;
  projects: number;
  agents: number;
  memory: number;
  archives: number;
}

export interface DiscoveryItem {
  kind: "project" | "agent" | "conversation" | "message" | "file" | "source";
  id: string;
  title: string;
  project?: string;
  channel?: string;
  hue?: number;
  snippet?: string;
  thread?: string;
  message?: string;
  source?: string;
}
