import type { Principal } from "./api.ts";

const prefix = "humagen.draft.";
let owner = "";

export function clearDrafts() {
  owner = "";
  try {
    for (let i = sessionStorage.length - 1; i >= 0; i--) {
      const key = sessionStorage.key(i);
      if (key?.startsWith(prefix)) sessionStorage.removeItem(key);
    }
  } catch {
    // No owner can read drafts after logout.
  }
}

export function setDraftOwner({
  tenant,
  kind,
  subject,
}: Pick<Principal, "tenant" | "kind" | "subject">) {
  const id = JSON.stringify([tenant, kind, subject]);
  owner = "";
  try {
    const key = prefix + "owner";
    if (sessionStorage.getItem(key) !== id) clearDrafts();
    sessionStorage.setItem(key, id);
    owner = id;
  } catch {
    // Keep drafts in memory when storage is unavailable.
  }
}

export function draft(key?: string, text?: string) {
  if (!owner || !key) return "";
  const name = prefix + JSON.stringify([owner, key]);
  try {
    if (text === undefined) return sessionStorage.getItem(name) ?? "";
    if (text) sessionStorage.setItem(name, text);
    else sessionStorage.removeItem(name);
  } catch {
    return "";
  }
  return text;
}
