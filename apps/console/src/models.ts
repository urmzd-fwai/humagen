import type { ModelPolicy, ModelRef } from "./api.ts";

/** The provider an agent names to run on a workspace model policy. */
export const POLICY = "policy";

/** The most fallbacks a chain may hold. The platform refuses more. */
export const MAX_FALLBACKS = 4;

const fireworksFlash = "glm-5p3-flash";

/** A model each provider kind starts on when picked. */
export const defaultModel: Record<string, string> = {
  anthropic: "claude-sonnet-5-5",
  openai: "gpt-6.2-sol",
  fireworks: fireworksFlash,
};

/** A provider as a person picks it: its name, the models offered under it, and a note. */
export type ProviderInfo = {
  id: string;
  name: string;
  hint?: string;
  models: { id: string; name: string }[];
};

/**
 * The providers and models the picker groups, in the order shown. Any other model id is
 * still accepted through "Another model", so a new release needs no console change first.
 */
export const providerCatalog: ProviderInfo[] = [
  {
    id: "anthropic",
    name: "Anthropic",
    models: [
      { id: "claude-opus-5-5", name: "Claude Opus 5.5" },
      { id: "claude-sonnet-5-5", name: "Claude Sonnet 5.5" },
      { id: "claude-haiku-5-5", name: "Claude Haiku 5.5" },
      { id: "claude-fable-5-1", name: "Claude Fable 5.1" },
    ],
  },
  {
    id: "openai",
    name: "OpenAI",
    hint: "Or a server that speaks its API",
    models: [{ id: "gpt-6.2-sol", name: "GPT-6.2 Sol" }],
  },
  {
    id: "fireworks",
    name: "Fireworks",
    models: [
      { id: fireworksFlash, name: "GLM 5.3 Flash" },
      { id: "kimi-k3p1-pro", name: "Kimi K3.1 Pro" },
    ],
  },
  {
    id: "google",
    name: "Google",
    models: [{ id: "gemini-4-hydrogen", name: "Gemini 4 Hydrogen" }],
  },
];

/** The catalog entry for a provider kind, when the console lists models for it. */
export const catalogFor = (kind?: string) => providerCatalog.find((p) => p.id === kind);

/** A provider set up for agents: its name, and its kind where the server knows it. */
export type ConfiguredProvider = { name: string; kind?: string };

/**
 * The kind of the provider an agent names: the one the server reports for it, else the
 * name itself when that is a kind (a deployment that names its provider "anthropic").
 */
export function kindOf(name: string, configured: ConfiguredProvider[] = []): string | undefined {
  return configured.find((c) => c.name === name)?.kind ?? catalogFor(name)?.id;
}

/** A provider's display name, falling back to its id. */
export const providerName = (id: string) => providerCatalog.find((p) => p.id === id)?.name ?? id;

/** A model's display name within its provider, falling back to its id. */
export const modelName = (provider: string, model: string) =>
  providerCatalog.find((p) => p.id === provider)?.models.find((m) => m.id === model)?.name ?? model;

export const providers = [
  { value: "anthropic", label: "anthropic" },
  {
    value: "openai",
    label: "openai",
    hint: "OpenAI, or a server that speaks its API.",
  },
];

/** When a call moves to the next model, in words. `any` is the default and stands alone. */
export const conditions: { value: string; label: string; hint: string }[] = [
  { value: "unavailable", label: "Outages", hint: "A 5xx, or an overloaded provider." },
  { value: "rate_limit", label: "Rate limits", hint: "A rate limit or an exhausted quota." },
  {
    value: "transient",
    label: "Timeouts and resets",
    hint: "Any error a retry could fix, outages and rate limits included.",
  },
  { value: "auth", label: "Credential errors", hint: "A refused or missing key." },
  {
    value: "context_length",
    label: "Prompt too long",
    hint: "The next model may have a larger window.",
  },
  {
    value: "content_filter",
    label: "Blocked by a safety filter",
    hint: "The next provider may have another policy.",
  },
];

const same = (a: ModelRef, b: ModelRef) =>
  a.provider.toLowerCase() === b.provider.toLowerCase() && a.model.trim() === b.model.trim();

/** What is wrong with a chain, before the server says so. */
export function chainProblem(models: ModelRef[], fallbackOn: string[] = []): string | null {
  if (models.length === 0) return "Name at least one model.";
  for (const [i, m] of models.entries()) {
    if (!m.model.trim())
      return i === 0 ? "The primary model needs a name." : `Fallback ${i} needs a model.`;
    if (m.provider === POLICY) return "A chain names models, not a policy.";
    if (models.slice(0, i).some((x) => same(x, m)))
      return `Fallback ${i} repeats a model above it.`;
  }
  if (models.length - 1 > MAX_FALLBACKS) return `At most ${MAX_FALLBACKS} fallbacks.`;
  if (fallbackOn.length > 0 && models.length < 2)
    return "Choose when to fall back only once there is a fallback.";
  return null;
}

/** A policy's chain in a few words: `sonnet, then llama3.2, on outages`. */
export function chainWords(models: ModelRef[], fallbackOn: string[] = []): string {
  const names = models.map((m) => m.model).join(", then ");
  if (models.length < 2) return names;
  const when =
    fallbackOn.length === 0
      ? "on any recoverable error"
      : `on ${fallbackOn.map((c) => conditions.find((x) => x.value === c)?.label.toLowerCase() ?? c).join(", ")}`;
  return `${names}, ${when}`;
}

/** A new, sensible policy to start from. */
export function starterPolicy(taken: string[]): ModelPolicy {
  let name = "standard";
  for (let n = 2; taken.includes(name); n++) name = `standard-${n}`;
  return {
    name,
    description: "",
    models: [
      { provider: "anthropic", model: "claude-sonnet-5-5" },
      { provider: "anthropic", model: "claude-haiku-5-5" },
    ],
    fallback_on: ["unavailable", "rate_limit"],
  };
}
