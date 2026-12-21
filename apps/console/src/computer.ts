import type { Computer } from "../../../packages/client/src/generated/types.ts";

export type Connection = "desktop" | "browser" | "terminal" | "ssh";

export const computerPath = (thread: string) =>
  `/api/v1/sessions/${encodeURIComponent(thread)}/computers`;

// Only the opaque computer and window IDs belong in a link. The server
// resolves the session's owner before any connection is made.
export function computerSelection(selection?: string) {
  const [id, tab] = selection?.split(".") ?? [];
  return { id, tab: tab && validTab(tab) ? tab : undefined };
}

export function validTab(tab: string) {
  return /^(desktop|ssh|(?:browser|terminal)[1-8])$/.test(tab);
}

export function connection(tab: string): Connection {
  return tab.replace(/\d$/, "") as Connection;
}

export function nextTab(kind: Connection, tabs: string[]): string | undefined {
  if (kind === "desktop" || kind === "ssh") return kind;
  for (let i = 1; i <= 8; i++) {
    const tab = kind + i;
    if (!tabs.includes(tab)) return tab;
  }
}

export function connectAddress(thread: string, computer: string, tab: string) {
  const url = new URL(
    `${computerPath(thread)}/${encodeURIComponent(computer)}/connect`,
    location.origin,
  );
  url.protocol = location.protocol === "https:" ? "wss:" : "ws:";
  url.searchParams.set("kind", connection(tab));
  url.searchParams.set("tab", tab);
  return url.href;
}

// This command will be pasted into a shell. Accept only opaque identifiers
// and a public host key. A copied command never contains an access token.
export function sshCommand(thread: string, computer: Computer) {
  const key = /^ssh-ed25519 ([A-Za-z0-9+/]+={0,2})$/.exec(computer.sshHostKey.trim())?.[1];
  const safe = /^[A-Za-z0-9_-]+$/;
  if (key && safe.test(thread) && safe.test(computer.id)) {
    return `humagen-ssh ${thread} ${computer.id} ${key}`;
  }
}
