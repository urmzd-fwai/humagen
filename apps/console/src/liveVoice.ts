/**
 * Live voice's state, kept apart from the browser so it is tested in node.
 * The server says what is happening (GET /api/v1/sessions/{id}/voice/live,
 * LiveVoiceMessage); this folds what it says into what the view shows, and
 * names why live voice cannot start when it cannot.
 */

/** Why live voice cannot start: each has a title and a line in the copy. */
export type Unavailable =
  | "off"
  | "insecure"
  | "unsupported"
  | "frame"
  | "blocked"
  | "missing"
  | "busy"
  | "spend"
  | "provider"
  | "failed";

/** What live voice is doing. */
export type Phase =
  | "connecting"
  | "listening"
  | "hearing"
  | "thinking"
  | "speaking"
  | "waiting"
  | "ended";

/** One message the server sends, as JSON. Audio arrives as its own bytes. */
export interface LiveMessage {
  type: "ready" | "state" | "heard" | "said" | "interrupted" | "usage" | "problem" | "ended";
  state?: Exclude<Phase, "connecting" | "ended">;
  text?: string;
  message?: string;
  run?: string;
  reason?: "closed" | "time_limit" | "cost_limit" | "spend_limit" | "provider";
  max_seconds?: number;
  max_cost_micros?: number;
  cost_micros?: number;
}

export interface LiveState {
  phase: Phase;
  /** Why it cannot start; set, the view says only that. */
  unavailable?: Unavailable;
  /** What the person said last, and what the agent is saying. */
  heard: string;
  said: string;
  /** The conversation's bounds and what it has spent. */
  maxSeconds: number;
  micros: number;
  /** When the server said ready, in ms, for the time left. */
  readyAt?: number;
  problem?: string;
  /** Why it ended, when it did not end by End. */
  ended?: string;
}

export const initialLive: LiveState = {
  phase: "connecting",
  heard: "",
  said: "",
  maxSeconds: 0,
  micros: 0,
};

/** The state after the server said m, at now (ms). */
export function liveReduce(s: LiveState, m: LiveMessage, now: number): LiveState {
  switch (m.type) {
    case "ready":
      return { ...s, maxSeconds: m.max_seconds ?? 0, readyAt: now };
    case "state": {
      const phase = m.state ?? s.phase;
      // A new turn of the person's clears what the agent said before.
      return phase === "hearing" ? { ...s, phase, said: "", problem: undefined } : { ...s, phase };
    }
    case "heard":
      return { ...s, heard: m.text ?? "", said: "" };
    case "said":
      return { ...s, said: s.said ? `${s.said} ${m.text ?? ""}` : (m.text ?? "") };
    case "interrupted":
      return s;
    case "usage":
      return { ...s, micros: m.cost_micros ?? s.micros };
    case "problem":
      return { ...s, problem: m.text };
    case "ended":
      return { ...s, phase: "ended", ended: m.reason === "closed" ? undefined : m.reason };
  }
  return s;
}

/** What the browser can say before it asks for the microphone. */
export interface MicEnvironment {
  secure: boolean;
  /** navigator.mediaDevices.getUserMedia, AudioContext and WebSocket exist. */
  capable: boolean;
  /** The page's permissions policy allows the microphone, when the browser says. */
  allowedHere?: boolean;
  /** The microphone permission, when the browser says. */
  permission?: "granted" | "denied" | "prompt";
}

/** Why live voice cannot start in this browser, before asking for the microphone. */
export function micUnavailable(env: MicEnvironment): Unavailable | undefined {
  if (!env.secure) return "insecure";
  if (!env.capable) return "unsupported";
  if (env.allowedHere === false) return "frame";
  if (env.permission === "denied") return "blocked";
  return undefined;
}

/** Why the browser refused the microphone, from getUserMedia's error. */
export function micRefused(error: unknown, allowedHere?: boolean): Unavailable {
  const name = error instanceof Error || isNamed(error) ? (error as { name: string }).name : "";
  switch (name) {
    case "NotAllowedError":
    case "SecurityError":
      return allowedHere === false ? "frame" : "blocked";
    case "NotFoundError":
    case "OverconstrainedError":
    case "NotReadableError":
    case "AbortError":
      return "missing";
  }
  return "failed";
}

function isNamed(v: unknown): v is { name: string } {
  return typeof v === "object" && v !== null && typeof (v as { name?: unknown }).name === "string";
}

/** Why the server would not open live voice, from its answer to the first ask. */
export function serverRefused(status: number): Unavailable | undefined {
  switch (status) {
    case 204:
      return undefined;
    case 409:
      return "off";
    case 402:
      return "spend";
    case 429:
      return "busy";
    case 503:
      return "provider";
  }
  return "failed";
}

/** What is left of the conversation, as m:ss. */
export function timeLeft(s: LiveState, now: number): string | undefined {
  if (!s.readyAt || !s.maxSeconds) return undefined;
  const left = Math.max(
    0,
    Math.min(s.maxSeconds, Math.ceil(s.maxSeconds - (now - s.readyAt) / 1000)),
  );
  return `${Math.floor(left / 60)}:${String(left % 60).padStart(2, "0")}`;
}

/** Micro-USD as dollars, to the cent, or below a cent as "<$0.01". */
export function dollars(micros: number): string {
  if (micros > 0 && micros < 10_000) return "<$0.01";
  return `$${(micros / 1_000_000).toFixed(2)}`;
}

/** Float samples from the microphone as 16-bit little-endian PCM, which the server takes. */
export function toPcm16(samples: Float32Array): ArrayBuffer {
  const out = new DataView(new ArrayBuffer(samples.length * 2));
  for (let i = 0; i < samples.length; i++) {
    const v = Math.max(-1, Math.min(1, samples[i] ?? 0));
    out.setInt16(i * 2, v < 0 ? v * 0x8000 : v * 0x7fff, true);
  }
  return out.buffer;
}

/** 16-bit little-endian PCM from the server as float samples to play. */
export function fromPcm16(bytes: ArrayBuffer): Float32Array<ArrayBuffer> {
  const view = new DataView(bytes);
  const out = new Float32Array(Math.floor(bytes.byteLength / 2));
  for (let i = 0; i < out.length; i++) out[i] = view.getInt16(i * 2, true) / 0x8000;
  return out;
}

/** The address of a session's live voice, as a WebSocket on this page's origin. */
export function liveAddress(session: string, location: { protocol: string; host: string }): string {
  const scheme = location.protocol === "https:" ? "wss:" : "ws:";
  return `${scheme}//${location.host}/api/v1/sessions/${encodeURIComponent(session)}/voice/live`;
}

/** Whether a phase moves: anything waiting on a person, or over, is still. */
export function moves(p: Phase): boolean {
  return p === "hearing" || p === "speaking" || p === "thinking";
}
