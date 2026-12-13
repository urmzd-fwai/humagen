/**
 * Reading an API error body: RFC 9457 problem details. Plain TypeScript, so
 * a module tested without the console's API layer can use it.
 */

/**
 * What an error body says: the problem's `detail`, or the `error` of a
 * server older than problem details.
 */
export function problemDetail(body: unknown): string | undefined {
  if (typeof body !== "object" || body === null) return undefined;
  const { detail, error } = body as { detail?: unknown; error?: unknown };
  if (typeof detail === "string" && detail) return detail;
  return typeof error === "string" && error ? error : undefined;
}

/** Which failure an error body names: the problem's `code`. */
export function problemCode(body: unknown): string | undefined {
  if (typeof body !== "object" || body === null) return undefined;
  const { code } = body as { code?: unknown };
  return typeof code === "string" ? code : undefined;
}
