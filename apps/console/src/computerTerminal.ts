import { FitAddon } from "@xterm/addon-fit";
import { Terminal } from "@xterm/xterm";
import "@xterm/xterm/css/xterm.css";

// Loaded only when a person connects to a shell. Feed the binary stream
// directly to xterm so a UTF-8 character can straddle websocket frames.
export function terminal(root: HTMLElement, send: (event: object) => void) {
  const term = new Terminal({
    fontSize: 14,
    cursorBlink: false,
    scrollback: 1500,
    allowProposedApi: false,
    allowTransparency: false,
  });
  const fit = new FitAddon();
  term.loadAddon(fit);
  term.open(root);
  term.attachCustomKeyEventHandler((event) => {
    if (event.key === "Escape" && event.shiftKey) {
      event.stopPropagation();
      term.blur();
      return false;
    }
    return true;
  });
  // A paste can exceed one websocket frame. JSON can expand a control
  // character to six bytes, and an astral character must stay intact.
  term.onData((text) => {
    let input = "";
    for (const ch of text) {
      input += ch;
      if (input.length >= 4096) {
        send({ input });
        input = "";
      }
    }
    if (input) send({ input });
  });
  fit.fit();
  send({ cols: term.cols, rows: term.rows });
  term.onResize(({ cols, rows }) => send({ cols, rows }));
  let frame = 0;
  const observer = new ResizeObserver(() => {
    cancelAnimationFrame(frame);
    frame = requestAnimationFrame(() => fit.fit());
  });
  observer.observe(root);
  term.focus();
  return {
    receive(data: ArrayBuffer) {
      term.write(new Uint8Array(data));
    },
    dispose() {
      observer.disconnect();
      cancelAnimationFrame(frame);
      term.dispose();
    },
  };
}
