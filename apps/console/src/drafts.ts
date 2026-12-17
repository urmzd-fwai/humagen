import type { Principal } from "./api.ts";

const DRAFT_PREFIX = "humagen.draft.";
const DRAFT_OWNER = `${DRAFT_PREFIX}owner`;
let activeOwner: string | undefined;

/** Removes every composer draft and its owner from this tab. */
export function clearDrafts() {
  activeOwner = undefined;
  try {
    const keys: string[] = [];
    for (let i = 0; i < sessionStorage.length; i++) {
      const key = sessionStorage.key(i);
      if (key?.startsWith(DRAFT_PREFIX)) keys.push(key);
    }
    for (const key of keys) sessionStorage.removeItem(key);
  } catch {
    /* Storage may be refused. The cleared active owner still prevents reads. */
  }
}

/**
 * Makes this authenticated principal the only owner whose drafts this tab can
 * read. A different account, or an older unscoped draft, clears the old words.
 */
export function setDraftOwner(principal: Pick<Principal, "tenant" | "kind" | "subject">) {
  const owner = JSON.stringify([principal.tenant, principal.kind, principal.subject]);
  try {
    if (sessionStorage.getItem(DRAFT_OWNER) !== owner) clearDrafts();
    sessionStorage.setItem(DRAFT_OWNER, owner);
  } catch {
    /* Storage may be full or refused: composers continue without persistence. */
  }
  activeOwner = owner;
}

function storageKey(key: string | undefined): string | undefined {
  if (!key || !activeOwner) return undefined;
  return `${DRAFT_PREFIX}${encodeURIComponent(activeOwner)}.${encodeURIComponent(key)}`;
}

/** The authenticated principal's unsent words kept under `key`, or none. */
export function keptDraft(key: string | undefined): string {
  const stored = storageKey(key);
  if (!stored) return "";
  try {
    return sessionStorage.getItem(stored) ?? "";
  } catch {
    return "";
  }
}

/** Keeps the authenticated principal's unsent words; empty words are forgotten. */
export function keepDraft(key: string | undefined, text: string) {
  const stored = storageKey(key);
  if (!stored) return;
  try {
    if (text) sessionStorage.setItem(stored, text);
    else sessionStorage.removeItem(stored);
  } catch {
    /* Storage may be full or refused: the draft still lives in the box. */
  }
}
