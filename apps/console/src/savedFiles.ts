import type {
  FileShare,
  FileShareList,
  MemoryFiles,
  SavedFileCopyInput,
} from "../../../packages/client/src/generated/types.ts";
import { ApiError, api, apiError, call, type MemoryTreeRef } from "./api.ts";

export type SavedSource = SavedFileCopyInput["source"];

export function savedFileURL(at: MemoryTreeRef, file: string, version: number, inline = false) {
  const params = new URLSearchParams({ scope: at.scope, file, version: String(version) });
  if (at.project) params.set("project", at.project);
  if (inline) params.set("inline", "1");
  return `/api/v1/files/raw?${params}`;
}

export const sharedFileURL = (id: string) => `/api/v1/files/shares/${encodeURIComponent(id)}/raw`;

export const savedFiles = {
  async upload(at: MemoryTreeRef, file: File, base: number): Promise<MemoryFiles> {
    const params = new URLSearchParams({
      scope: at.scope,
      file: file.name,
      base_version: String(base),
    });
    if (at.project) params.set("project", at.project);
    const res = await fetch(`/api/v1/files/raw?${params}`, {
      method: "PUT",
      headers: { "Content-Type": "application/octet-stream" },
      body: file,
    });
    const data = await res.json();
    if (!res.ok) throw apiError(res.status, data, "Upload failed");
    return data;
  },
  async copy(at: Pick<SavedFileCopyInput, "scope" | "project">, file: string, source: SavedSource) {
    const head = await api.memoryFiles(at);
    if ((head.entries ?? []).some((entry) => entry.path === file)) {
      throw new ApiError(409, "A file with that name already exists.");
    }
    return call<MemoryFiles>("POST", "/api/v1/files/copy", {
      ...at,
      file,
      base_version: head.version,
      source,
    } satisfies SavedFileCopyInput);
  },
  listShares(outgoing: boolean, after = "") {
    const params = new URLSearchParams({ after });
    if (outgoing) params.set("outgoing", "1");
    return call<FileShareList>("GET", `/api/v1/files/shares?${params}`);
  },
  share(recipient: string, file: string, version: number) {
    return call<FileShare>("POST", "/api/v1/files/shares", { recipient, file, version });
  },
  revoke(id: string) {
    return call<void>("DELETE", `/api/v1/files/shares/${encodeURIComponent(id)}`);
  },
};
