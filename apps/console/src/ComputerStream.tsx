import { defaultCopy } from "@humagen/components";
import { useEffect, useRef, useState } from "react";
import { connection } from "./computer.ts";
import { button } from "./ui.tsx";

const words = defaultCopy.computers;
type Send = (event: object) => void;

// The image is fitted to the panel by its own aspect ratio. Letterboxing
// belongs to the surrounding panel so clicks never include its margins.
function display(image: HTMLImageElement, send: Send) {
  const events = new AbortController();
  const signal = events.signal;
  let last = 0;
  const pointer = (e: PointerEvent) => {
    if (!e.isPrimary || e.button > 2) return;
    const type = e.type.slice("pointer".length);
    if (type === "move" && e.timeStamp - last < 40) return;
    if (type === "move") last = e.timeStamp;
    if (type === "down") {
      image.focus();
      image.setPointerCapture(e.pointerId);
    }
    const r = image.getBoundingClientRect();
    const x = Math.max(0, Math.min(1279, Math.floor(((e.clientX - r.left) * 1280) / r.width)));
    const y = Math.max(0, Math.min(799, Math.floor(((e.clientY - r.top) * 800) / r.height)));
    send(type === "move" ? { type, x, y } : { type, x, y, button: e.button });
  };
  image.addEventListener("pointermove", pointer, { signal });
  image.addEventListener("pointerdown", pointer, { signal });
  image.addEventListener("pointerup", pointer, { signal });
  image.addEventListener(
    "wheel",
    (e) => {
      e.preventDefault();
      if (e.deltaY) send({ type: "wheel", deltaY: Math.sign(e.deltaY) });
    },
    { signal, passive: false },
  );
  image.addEventListener("contextmenu", (e) => e.preventDefault(), { signal });
  const pressed = new Set<string>();
  const key = (e: KeyboardEvent) => {
    e.stopPropagation();
    e.preventDefault();
    if (e.shiftKey && e.key === "Escape") {
      image.blur();
      return;
    }
    if (e.type === "keydown") pressed.add(e.key);
    else pressed.delete(e.key);
    send({ type: e.type, key: e.key });
  };
  image.addEventListener("keydown", key, { signal });
  image.addEventListener("keyup", key, { signal });
  image.addEventListener(
    "blur",
    () => {
      for (const key of pressed) send({ type: "keyup", key });
      pressed.clear();
    },
    { signal },
  );
  let frame: string | undefined;
  return {
    receive(data: ArrayBuffer) {
      const previous = frame;
      frame = URL.createObjectURL(new Blob([data], { type: "image/jpeg" }));
      image.src = frame;
      if (previous) URL.revokeObjectURL(previous);
    },
    dispose() {
      events.abort();
      image.removeAttribute("src");
      if (frame) URL.revokeObjectURL(frame);
    },
  };
}

export function ComputerStream({
  address,
  tab,
  closeRef,
}: {
  address: string;
  tab: string;
  closeRef: { current: (() => void) | null };
}) {
  const [attempt, setAttempt] = useState(0);
  const [state, setState] = useState<"connecting" | "connected" | "disconnected">("connecting");
  const consoleRoot = useRef<HTMLDivElement>(null);
  const screen = useRef<HTMLImageElement>(null);
  const kind = connection(tab);

  // biome-ignore lint/correctness/useExhaustiveDependencies: Reconnect starts a new attempt.
  useEffect(() => {
    let closed = false;
    let socket: WebSocket | undefined;
    let renderer: ReturnType<typeof display> | undefined;
    const send: Send = (event) => {
      if (socket?.readyState === WebSocket.OPEN) socket.send(JSON.stringify(event));
    };
    const shutdown = () => {
      if (closed) return;
      closed = true;
      closeRef.current = null;
      socket?.close();
      renderer?.dispose();
    };
    const disconnected = () => {
      if (closed) return;
      shutdown();
      setState("disconnected");
    };
    const connect = async () => {
      const tty = kind === "terminal" ? await import("./computerTerminal.ts") : null;
      if (closed) return;
      const ws = new WebSocket(address);
      socket = ws;
      ws.binaryType = "arraybuffer";
      ws.onopen = () => {
        if (closed) return;
        try {
          if (tty && consoleRoot.current) renderer = tty.terminal(consoleRoot.current, send);
          else if (screen.current) renderer = display(screen.current, send);
          else return disconnected();
          closeRef.current = () => {
            if (tty) send({ close: true });
            else if (kind === "browser") send({ type: "close" });
          };
          setState("connected");
        } catch {
          disconnected();
        }
      };
      ws.onmessage = (event) => {
        if (!closed && event.data instanceof ArrayBuffer) renderer?.receive(event.data);
      };
      ws.onclose = disconnected;
      ws.onerror = disconnected;
    };
    setState("connecting");
    void connect().catch(disconnected);
    return shutdown;
  }, [kind, address, attempt, closeRef]);

  return (
    <>
      <div className="flex min-h-0 flex-1 items-center justify-center overflow-hidden bg-black">
        {kind === "terminal" ? (
          <div className="h-full w-full p-2" ref={consoleRoot} />
        ) : (
          <img
            tabIndex={state === "connected" ? 0 : undefined}
            alt={words.tab[kind]}
            draggable={false}
            ref={screen}
            className="max-h-full max-w-full touch-none select-none focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-aui-accent"
          />
        )}
      </div>
      <div className="flex flex-wrap items-center justify-between gap-2 p-2 text-aui-base text-aui-muted">
        <output>{words[state]}</output>
        {state === "disconnected" ? (
          <button type="button" className={button} onClick={() => setAttempt(attempt + 1)}>
            {words.reconnect}
          </button>
        ) : (
          <span>{words.release}</span>
        )}
      </div>
    </>
  );
}
