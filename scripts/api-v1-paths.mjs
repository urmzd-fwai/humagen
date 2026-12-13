// Fails on a first-party use of a legacy /api route (RFC 0022). Every client
// in this repository calls /api/v1, or one of the stable routes that callers
// outside Humagen hold; the server's own words and the docs name v1 too. The
// legacy routes still answer, as deprecated aliases, for clients outside this
// repository.
//
//   node scripts/api-v1-paths.mjs
import { readdir, readFile } from "node:fs/promises";
import { join, relative } from "node:path";

const root = new URL("..", import.meta.url).pathname;
// Every first-party client of the API, every line.
const clients = ["apps", "packages", "pkg/client", "internal/app"];
// The server's string literals: an error or a link a caller reads. A route
// label, a whole literal such as "PUT /api/me/memory/{id}", names the route
// an audit record was made on and is not checked. Its tests call the legacy
// routes on purpose, and legacy_routes.go is the legacy table.
const server = ["internal/httpapi"];
// The docs, apart from RFCs and plans, which record what was.
const docs = ["docs"];
const skipDirs = new Set(["node_modules", "dist", ".turbo", "coverage", "__snapshots__", "rfcs", "plans"]);
// Not checked: scripts/screens. Its seed calls set a workspace up through the
// legacy aliases, which still answer; the matchers it holds for the console's
// own requests are v1, or its screens fail.
const exts = /\.(ts|tsx|js|mjs|cjs|go|md|html|json|yaml|yml)$/;

// A path of ours: /api/ after a quote, a space, a bracket, a template's end or
// a host of ours, so https://slack.com/api/ and ../api/index.md are not.
const ours = /(?:^|[\s"'`(}=,[<|>]|127\.0\.0\.1(?::\d+)?|localhost(?::\d+)?|\.example(?:\.com)?(?::\d+)?|\.test(?::\d+)?|\$HUMAGEN)\/api\/([a-z][\w.-]*)(\/[^\s"'`)]*)?/g;
// The stable routes keep their URL, with no version.
const stable = (seg, rest = "") =>
  (["a2a", "mcp", "discovery", "health"].includes(seg) && !/^\/\w/.test(rest)) ||
  (seg === "connections" && /^\/[^/]+\/callback\b/.test(rest));

async function* walk(dir, keep) {
  for (const entry of await readdir(dir, { withFileTypes: true })) {
    if (skipDirs.has(entry.name)) continue;
    const path = join(dir, entry.name);
    if (entry.isDirectory()) yield* walk(path, keep);
    else if (keep(entry.name)) yield path;
  }
}

/** The legacy paths a text names, each with what follows its segment. */
function legacy(text) {
  const out = [];
  for (const m of text.matchAll(ours)) {
    const [, seg] = m;
    const rest = text
      .slice((m.index ?? 0) + m[0].indexOf("/api/") + `/api/${seg}`.length)
      .split(/[\s"'`]/)[0];
    // Another major version, and the docs site's copy of the contract
    // (docs/api/openapi.yaml), are not legacy routes.
    if (!/^v\d+$/.test(seg) && seg !== "openapi.yaml" && !stable(seg, rest)) out.push(m[0]);
  }
  return out;
}

// A Go string literal, interpreted or raw, on a line that is not a comment.
const goString = /"(?:[^"\\]|\\.)*"|`[^`]*`/g;
const routeLabel = /^["`](GET|HEAD|POST|PUT|PATCH|DELETE) \/api\/\S+["`]$/;

const found = [];
async function check(dirs, keep, linesOf) {
  for (const dir of dirs) {
    for await (const path of walk(join(root, dir), keep)) {
      const file = relative(root, path);
      const lines = (await readFile(path, "utf8")).split("\n");
      lines.forEach((line, i) => {
        for (const text of linesOf(line)) {
          if (legacy(text).length) found.push(`${file}:${i + 1}: ${line.trim()}`);
        }
      });
    }
  }
}
await check(clients, (name) => exts.test(name), (line) => [line]);
await check(
  server,
  (name) => name.endsWith(".go") && !name.endsWith("_test.go") && name !== "legacy_routes.go",
  (line) =>
    line.trim().startsWith("//")
      ? []
      : [...line.matchAll(goString)].map((m) => m[0]).filter((s) => !routeLabel.test(s)),
);
await check(docs, (name) => name.endsWith(".md"), (line) => [line]);

if (found.length) {
  console.error(
    `A first-party use names a legacy /api route; use /api/v1 (RFC 0022, docs/rfcs/0022-api-conventions.md):\n${found.join("\n")}`,
  );
  process.exit(1);
}
console.log("Every first-party API path is under /api/v1 or a stable route.");
