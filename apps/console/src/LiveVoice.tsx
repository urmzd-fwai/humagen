import { defaultCopy } from "@humagen/components";
import { MicIcon } from "@humagen/renderweb";
import type { OrbState } from "@humagen/web";
import { type KeyboardEvent, useEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { Pill } from "./cards.tsx";
import {
  dollars,
  fromPcm16,
  initialLive,
  type LiveMessage,
  type LiveState,
  liveAddress,
  liveReduce,
  type MicEnvironment,
  micRefused,
  micUnavailable,
  moves,
  type Phase,
  serverRefused,
  timeLeft,
  type Unavailable,
} from "./liveVoice.ts";
import { AgentMark, button, Problem, primary } from "./ui.tsx";

const words = defaultCopy.liveVoice;

/** A live conversation the view holds open. */
export interface LiveLink {
  interrupt(): void;
  end(): void;
  /** The sound's level now, 0 to 1: the agent's while it speaks, else the person's. */
  level(): number;
}

/** A refusal that says why. */
export class LiveRefusal extends Error {
  constructor(readonly reason: Unavailable) {
    super(reason);
  }
}

/** What the view needs of the browser, so a test can stand in for it. */
export interface LiveBrowser {
  environment(): Promise<MicEnvironment>;
  /** Asks the server, without opening anything, whether live voice would open: its status. */
  ask(session: string): Promise<number>;
  open(
    session: string,
    on: { message(m: LiveMessage): void; closed(lost: boolean): void },
  ): Promise<LiveLink>;
}

type Policy = { allowsFeature?: (feature: string) => boolean };

/** The real browser: the microphone, a WebSocket to this server, and Web Audio to play the answer. */
export const liveBrowser: LiveBrowser = {
  async environment() {
    const doc = document as Document & { permissionsPolicy?: Policy; featurePolicy?: Policy };
    const policy = doc.permissionsPolicy ?? doc.featurePolicy;
    let permission: MicEnvironment["permission"];
    try {
      permission = (await navigator.permissions?.query({ name: "microphone" as PermissionName }))
        ?.state;
    } catch {
      // Not every browser says.
    }
    return {
      secure: globalThis.isSecureContext !== false,
      capable:
        !!navigator.mediaDevices?.getUserMedia &&
        typeof AudioContext !== "undefined" &&
        typeof AudioWorkletNode !== "undefined" &&
        typeof WebSocket !== "undefined",
      allowedHere: policy?.allowsFeature?.("microphone"),
      permission,
    };
  },
  async ask(session) {
    const res = await fetch(`/api/v1/sessions/${encodeURIComponent(session)}/voice/live`, {
      credentials: "same-origin",
    });
    return res.status;
  },
  async open(session, on) {
    let stream: MediaStream;
    try {
      stream = await navigator.mediaDevices.getUserMedia({
        audio: { echoCancellation: true, noiseSuppression: true, autoGainControl: true },
      });
    } catch (error) {
      const doc = document as Document & { permissionsPolicy?: Policy; featurePolicy?: Policy };
      const policy = doc.permissionsPolicy ?? doc.featurePolicy;
      throw new LiveRefusal(micRefused(error, policy?.allowsFeature?.("microphone")));
    }
    const ctx = new AudioContext();
    const release = () => {
      for (const track of stream.getTracks()) track.stop();
      void ctx.close().catch(() => undefined);
    };
    try {
      // A file of its own on this origin: the page's policy runs no script from a data: address.
      await ctx.audioWorklet.addModule("/pcm-capture.worklet.js");
    } catch {
      release();
      throw new LiveRefusal("unsupported");
    }
    const tap = new AudioWorkletNode(ctx, "pcm-capture");
    ctx.createMediaStreamSource(stream).connect(tap);
    const ws = new WebSocket(liveAddress(session, location));
    ws.binaryType = "arraybuffer";
    let heard = 0;
    let said = 0;
    let playAt = 0;
    let ended = false;
    let over = false;
    const playing = new Set<AudioBufferSourceNode>();
    const hush = () => {
      for (const s of playing) {
        try {
          s.stop();
        } catch {
          // Already over.
        }
      }
      playing.clear();
      playAt = 0;
      said = 0;
    };
    tap.port.onmessage = (e: MessageEvent<{ pcm: ArrayBuffer; level: number }>) => {
      heard = e.data.level;
      if (ws.readyState === WebSocket.OPEN) ws.send(e.data.pcm);
    };
    ws.onmessage = (e: MessageEvent<string | ArrayBuffer>) => {
      if (typeof e.data === "string") {
        const m = JSON.parse(e.data) as LiveMessage;
        // Talking over the agent stops it here at once, not when the server's
        // audio runs out.
        if (m.type === "interrupted" || (m.type === "state" && m.state === "hearing")) hush();
        if (m.type === "ended") over = true;
        on.message(m);
        return;
      }
      const samples = fromPcm16(e.data);
      if (!samples.length) return;
      const buffer = ctx.createBuffer(1, samples.length, 24_000);
      buffer.copyToChannel(samples, 0);
      const src = ctx.createBufferSource();
      src.buffer = buffer;
      src.connect(ctx.destination);
      playAt = Math.max(playAt, ctx.currentTime + 0.05);
      src.start(playAt);
      playAt += buffer.duration;
      playing.add(src);
      src.onended = () => playing.delete(src);
      said = samples.reduce((peak, v) => Math.max(peak, Math.abs(v)), 0);
    };
    await new Promise<void>((resolve, reject) => {
      ws.onopen = () => resolve();
      ws.onerror = () => reject(new LiveRefusal("failed"));
    }).catch((error) => {
      release();
      throw error;
    });
    ws.onclose = () => {
      hush();
      release();
      if (!ended) on.closed(!over);
    };
    return {
      interrupt() {
        hush();
        if (ws.readyState === WebSocket.OPEN) ws.send(JSON.stringify({ type: "interrupt" }));
      },
      end() {
        ended = true;
        if (ws.readyState === WebSocket.OPEN) ws.send(JSON.stringify({ type: "end" }));
        ws.close();
        hush();
        release();
      },
      level: () => (playing.size ? said : heard),
    };
  },
};

/** What the agent's mark shows in each phase: it works only on its own turn. */
const markState: Record<Phase, OrbState> = {
  connecting: "idle",
  listening: "idle",
  hearing: "idle",
  thinking: "thinking",
  speaking: "composing",
  waiting: "waiting",
  ended: "done",
};

const reducedMotion = () => !!globalThis.matchMedia?.("(prefers-reduced-motion: reduce)").matches;

/**
 * Live voice: a focused view over a session, full height on a phone. The person talks; what
 * they say is posted in the session as their spoken message and the agent's answer is read
 * aloud as it is written. Talking over it stops it. When live voice cannot start, the view
 * says why, and offers the microphone's voice note where that still works.
 */
export function LiveVoice({
  session,
  agent,
  live,
  onFallback,
  onEnd,
  browser = liveBrowser,
}: {
  session: string;
  /** The session's agent, named in the captions. */
  agent?: string;
  /** The server has a realtime voice provider. */
  live: boolean;
  /** Records a voice note instead, one message at a time. */
  onFallback?: () => void;
  onEnd: () => void;
  browser?: LiveBrowser;
}) {
  const [state, setState] = useState<LiveState>(initialLive);
  const [attempt, setAttempt] = useState(0);
  const [now, setNow] = useState(() => Date.now());
  const link = useRef<LiveLink | null>(null);
  const dialog = useRef<HTMLDivElement>(null);
  const orb = useRef<HTMLDivElement>(null);

  useEffect(() => {
    let gone = false;
    const unavailable = (reason: Unavailable) => {
      if (!gone) setState({ ...initialLive, unavailable: reason });
    };
    setState(initialLive);
    void (async () => {
      if (!live) return unavailable("off");
      const before = micUnavailable(await browser.environment());
      if (before) return unavailable(before);
      let status: number;
      try {
        status = await browser.ask(session);
      } catch {
        return unavailable("failed");
      }
      const refused = serverRefused(status);
      if (refused) return unavailable(refused);
      try {
        const opened = await browser.open(session, {
          message: (m) => {
            if (!gone) setState((s) => liveReduce(s, m, Date.now()));
          },
          closed: (lost) => {
            if (!gone && lost)
              setState((s) => (s.phase === "ended" ? s : { ...s, phase: "ended", ended: "lost" }));
          },
        });
        if (gone) opened.end();
        else link.current = opened;
      } catch (error) {
        unavailable(error instanceof LiveRefusal ? error.reason : "failed");
      }
    })();
    return () => {
      gone = true;
      link.current?.end();
      link.current = null;
    };
  }, [session, live, browser, attempt]);

  useEffect(() => {
    dialog.current?.focus();
  }, []);

  // The time left counts down while the conversation is open.
  const open = !state.unavailable && state.phase !== "ended";
  useEffect(() => {
    if (!open) return;
    const t = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(t);
  }, [open]);

  // The orb follows the sound while someone speaks; it is still while live voice waits on the
  // person, and always under reduced motion.
  const still = !moves(state.phase) || reducedMotion();
  useEffect(() => {
    const el = orb.current;
    if (!el) return;
    if (still) {
      el.style.transform = "";
      return;
    }
    let frame = 0;
    const step = () => {
      el.style.transform = `scale(${(1 + (link.current?.level() ?? 0) * 0.5).toFixed(3)})`;
      frame = requestAnimationFrame(step);
    };
    frame = requestAnimationFrame(step);
    return () => cancelAnimationFrame(frame);
  }, [still]);

  const end = () => {
    link.current?.end();
    link.current = null;
    onEnd();
  };
  const again = () => {
    link.current?.end();
    link.current = null;
    setAttempt((n) => n + 1);
  };
  const onKeyDown = (e: KeyboardEvent<HTMLDivElement>) => {
    if (e.key === "Escape") {
      e.preventDefault();
      end();
    }
  };

  // An open default ("*") names no one agent.
  const named = agent && agent !== "*" ? agent : undefined;
  const who = named ? `@${named}` : "Agent";
  const label = words.state[state.phase] ?? "";
  const left = timeLeft(state, now);
  const reason = state.unavailable ? words.unavailable[state.unavailable] : undefined;
  const retryable =
    state.unavailable !== undefined &&
    !["off", "insecure", "unsupported", "frame"].includes(state.unavailable);

  // On the page itself, above the shell: the composer that opens it is a stacking context of its own.
  return createPortal(
    <div
      ref={dialog}
      role="dialog"
      aria-modal="true"
      aria-label={words.title}
      tabIndex={-1}
      onKeyDown={onKeyDown}
      data-live-phase={state.unavailable ? `unavailable-${state.unavailable}` : state.phase}
      className="fixed inset-0 z-(--aui-z-sheet) flex bg-aui-bg text-aui-fg outline-none"
    >
      <div className="mx-auto flex h-full w-full max-w-lg min-w-0 flex-col items-center justify-between gap-6 px-4 py-6 sm:py-10">
        <header className="flex w-full min-w-0 items-center justify-between gap-3">
          <p className="min-w-0 truncate text-aui-sm text-aui-muted">
            <span className="font-medium text-aui-fg">{words.title}</span>
            {who !== "Agent" && ` · ${who}`}
          </p>
          <Pill tone={open ? "ok" : state.unavailable ? "warn" : "neutral"}>
            {open
              ? words.pill.live
              : state.unavailable === "off"
                ? words.pill.off
                : state.unavailable
                  ? words.pill.unavailable
                  : words.pill.ended}
          </Pill>
        </header>

        {reason ? (
          <section className="flex w-full min-w-0 flex-col items-center gap-4 text-center">
            <div
              aria-hidden
              className="flex size-20 items-center justify-center rounded-full border border-aui-border bg-aui-hover text-aui-muted"
            >
              <MicIcon size={28} />
            </div>
            <h2 className="humagen-display text-balance font-medium text-aui-xl">{reason[0]}</h2>
            <p className="max-w-sm text-pretty text-aui-sm text-aui-muted">{reason[1]}</p>
          </section>
        ) : (
          <section className="flex w-full min-w-0 flex-col items-center gap-6">
            <div
              aria-hidden
              className={`flex size-40 items-center justify-center rounded-full border border-aui-border bg-aui-hover ${
                !still && state.phase === "thinking" ? "motion-safe:animate-pulse" : ""
              }`}
            >
              {named ? (
                // The answering agent, as its own mark: it works while it thinks and speaks.
                <div ref={orb} data-phase={state.phase} data-live-mark={named}>
                  <AgentMark name={named} size={96} state={markState[state.phase]} />
                </div>
              ) : (
                <div
                  ref={orb}
                  data-phase={state.phase}
                  data-live-disc
                  className={`size-24 rounded-full transition-colors ${
                    state.phase === "ended" || state.phase === "connecting"
                      ? "bg-aui-muted/40"
                      : state.phase === "waiting"
                        ? "bg-aui-warn"
                        : "bg-aui-accent"
                  }`}
                />
              )}
            </div>
            <div className="flex flex-col items-center gap-2 text-center">
              <p aria-hidden className="humagen-display font-medium text-2xl">
                {label}
              </p>
              {words.hint[state.phase] && (
                <p className="max-w-sm text-pretty text-aui-sm text-aui-muted">
                  {words.hint[state.phase]}
                </p>
              )}
              <output aria-live="polite" className="sr-only">
                {state.phase === "hearing" || state.phase === "speaking" ? "" : label}
              </output>
            </div>
            {state.ended && (
              <p className="max-w-sm text-center text-aui-sm text-aui-muted">
                {words.ended[state.ended]}
              </p>
            )}
            <div className="flex w-full min-w-0 flex-col gap-2 text-aui-sm">
              {state.heard && (
                <p className="line-clamp-3 min-w-0 break-words">
                  <span className="font-medium text-aui-fg">{words.you}: </span>
                  <span className="text-aui-muted">{state.heard}</span>
                </p>
              )}
              {state.said && (
                <p className="line-clamp-4 min-w-0 break-words">
                  <span className="font-medium text-aui-fg">{who}: </span>
                  <span className="text-aui-muted">{state.said}</span>
                </p>
              )}
            </div>
            <Problem message={state.problem ?? null} />
          </section>
        )}

        <footer className="flex w-full flex-wrap items-center justify-center gap-3">
          {state.unavailable === "off" && onFallback && (
            <button
              type="button"
              className={primary}
              onClick={() => {
                onEnd();
                onFallback();
              }}
            >
              {words.useMic}
            </button>
          )}
          {(retryable || (state.phase === "ended" && state.ended)) && (
            <button type="button" className={button} onClick={again}>
              {words.retry}
            </button>
          )}
          {state.phase === "speaking" && (
            <button type="button" className={button} onClick={() => link.current?.interrupt()}>
              {words.stop}
            </button>
          )}
          <button
            type="button"
            className={
              open ? primary : state.unavailable === "off" && onFallback ? button : primary
            }
            onClick={end}
          >
            {open ? words.end : words.close}
          </button>
          {open && state.phase !== "connecting" && (
            <p className="w-full text-center text-aui-xs text-aui-muted tabular-nums">
              {[left && words.left(left), words.spent(dollars(state.micros))]
                .filter(Boolean)
                .join(" · ")}
            </p>
          )}
        </footer>
      </div>
    </div>,
    document.body,
  );
}
