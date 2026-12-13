import type {
  ConversationMemory,
  ConversationSandboxes,
  RunSandbox,
  Scratchpad,
  ScratchpadList,
  WorkspaceFileContent,
  WorkspaceFileHistory,
  WorkspaceFileList,
  WorkspaceFileRestore,
  WorkspaceFileWrite,
} from "../../../packages/client/src/generated/types.ts";
import { ApiError, apiError } from "./api.ts";
import type { Stored } from "./storage.ts";

export type {
  ConversationMemory,
  ConversationSandboxes,
  RunSandbox,
  Scratchpad,
  ScratchpadList,
  WorkspaceFileContent,
  WorkspaceFileHistory,
  WorkspaceFileList,
  WorkspaceFileRestore,
  WorkspaceFileWrite,
};
export const MAX_WORKSPACE_FILE_BYTES = 2 * 1024 * 1024;

const at = (thread: string) => `/api/v1/sessions/${encodeURIComponent(thread)}/files`;
async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  const response = await fetch(path, {
    method,
    credentials: "same-origin",
    ...(body === undefined
      ? {}
      : { headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) }),
  });
  if (response.status === 204) return undefined as T;
  const value = await response.json().catch(() => ({}));
  if (!response.ok) throw apiError(response.status, value);
  return value as T;
}

const pads = (thread: string) => `/api/v1/sessions/${encodeURIComponent(thread)}/scratchpads`;
export const scratchpadApi = {
  list: (thread: string) => request<ScratchpadList>("GET", pads(thread)),
  read: (thread: string, id: string) =>
    request<Scratchpad>("GET", `${pads(thread)}/${encodeURIComponent(id)}`),
  create: (thread: string, name: string, content = "") =>
    request<Scratchpad>("POST", pads(thread), { name, content }),
  update: (thread: string, id: string, pad: { name: string; content: string; version: number }) =>
    request<Scratchpad>("PUT", `${pads(thread)}/${encodeURIComponent(id)}`, pad),
  remove: (thread: string, id: string, version: number) =>
    request<void>(
      "DELETE",
      `${pads(thread)}/${encodeURIComponent(id)}?${new URLSearchParams({ version: String(version) })}`,
    ),
};

export interface ArtifactSave {
  source: "run" | "message" | "scratchpad";
  id: string;
  title?: string;
}

export const workspaceFiles = {
  save: (thread: string, what: ArtifactSave) =>
    request<Stored>("POST", `/api/v1/sessions/${encodeURIComponent(thread)}/artifacts`, what),
  memory: (thread: string) =>
    request<ConversationMemory>("GET", `/api/v1/sessions/${encodeURIComponent(thread)}/memory-use`),
  sandboxes: (thread: string) =>
    request<ConversationSandboxes>(
      "GET",
      `/api/v1/sessions/${encodeURIComponent(thread)}/sandboxes`,
    ),
  artifacts: (thread: string) =>
    request<{ artifacts: Stored[]; next?: string | null }>(
      "GET",
      `/api/v1/artifacts?${new URLSearchParams({ thread, limit: "100" })}`,
    ),
  list: (thread: string) => request<WorkspaceFileList>("GET", at(thread)),
  history: (thread: string, path: string, before: number, limit: number) =>
    request<WorkspaceFileHistory>(
      "GET",
      `${at(thread)}/history?${new URLSearchParams({ path, before: String(before), limit: String(limit) })}`,
    ),
  restore: (thread: string, file: WorkspaceFileRestore) =>
    request<void>("POST", `${at(thread)}/restore`, file),
  read: (thread: string, path: string) =>
    request<WorkspaceFileContent>("GET", `${at(thread)}/content?${new URLSearchParams({ path })}`),
  write: (thread: string, file: WorkspaceFileWrite) =>
    request<WorkspaceFileContent>("PUT", `${at(thread)}/content`, file),
  remove: (thread: string, path: string, revision: string) =>
    request<void>("DELETE", `${at(thread)}/content?${new URLSearchParams({ path, revision })}`),
  publish: (thread: string, path: string, revision: string, title?: string) =>
    request<Stored>("POST", `${at(thread)}/publish`, { path, revision, title }),
};

/** Where a working file's bytes are. A download, unless `inline` is asked for and the type is safe to show. */
export const workspaceFileUrl = (thread: string, path: string, inline = false) =>
  `${at(thread)}/raw?${new URLSearchParams(inline ? { path, inline: "1" } : { path })}`;

export const workspaceConflictUrl = (thread: string, run: string, conflict: string, path: string) =>
  `${at(thread)}/conflict?${new URLSearchParams({ path, run, conflict })}`;

const OFFICE = "application/vnd.openxmlformats-officedocument";
const ODF = "application/vnd.oasis.opendocument";
const DOCUMENT_TYPES: Record<string, string> = {
  docx: `${OFFICE}.wordprocessingml.document`,
  pptx: `${OFFICE}.presentationml.presentation`,
  xlsx: `${OFFICE}.spreadsheetml.sheet`,
  odt: `${ODF}.text`,
  odp: `${ODF}.presentation`,
  ods: `${ODF}.spreadsheet`,
  pdf: "application/pdf",
  png: "image/png",
  jpg: "image/jpeg",
  jpeg: "image/jpeg",
  gif: "image/gif",
  webp: "image/webp",
};
/**
 * What a working file that is not text is, by its name: the documents and
 * pictures the console previews. Undefined for a type it only downloads.
 * The name chooses the preview; the server alone decides what is served inline.
 */
export const documentType = (path: string): string | undefined =>
  DOCUMENT_TYPES[path.split(".").at(-1)?.toLowerCase() ?? ""];

/**
 * Whether a read was refused because the file's bytes are not text. The
 * refusal's code says so; its words quote the file's path and are not read.
 */
export const notText = (error: unknown): boolean =>
  error instanceof ApiError && error.code === "file_not_text";

export function validWorkspacePath(path: string): boolean {
  return (
    new TextEncoder().encode(path).length <= 240 &&
    path.length > 0 &&
    !path.startsWith("/") &&
    !path.includes("\\") &&
    [...path].every((char) => char.charCodeAt(0) >= 32) &&
    path.split("/").every((part) => part !== "" && part !== "." && part !== "..")
  );
}

/** Static HTML only: no scripts, forms, navigation, embedded documents or network resources. */
export function staticWorkspaceHTML(source: string): string {
  // Template contents stay inert while remote URLs and active elements are removed.
  const template = document.createElement("template");
  template.innerHTML = source;
  for (const node of template.content.querySelectorAll(
    "script,meta,base,iframe,frame,frameset,object,embed,link,form,template,animate,set,animateMotion,animateTransform",
  ))
    node.remove();
  for (const node of template.content.querySelectorAll("*")) {
    for (const attribute of [...node.attributes]) {
      const name = attribute.name.toLowerCase();
      if (
        name.startsWith("on") ||
        /^(href|xlink:href|action|formaction|srcdoc|srcset|ping|target|background|poster|data|codebase|manifest)$/.test(
          name,
        ) ||
        (name === "src" &&
          !(
            node.tagName === "IMG" &&
            /^data:image\/(png|gif|jpeg|webp);base64,/i.test(attribute.value)
          ))
      )
        node.removeAttribute(attribute.name);
    }
  }
  return `<!doctype html><html><head><meta http-equiv="Content-Security-Policy" content="default-src 'none'; script-src 'none'; style-src 'unsafe-inline'; img-src data:; font-src 'none'; connect-src 'none'; base-uri 'none'; form-action 'none'"></head><body>${template.innerHTML}</body></html>`;
}
