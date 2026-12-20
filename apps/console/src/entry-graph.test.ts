import assert from "node:assert/strict";
import { existsSync, readFileSync, statSync } from "node:fs";
import { dirname, join, resolve } from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";
import ts from "typescript";

// What Home loads is what its files import, so the pages read on demand
// (pages.ts) stay out of it only while nothing Home draws imports one of
// them directly. This walks the imports the bundler follows, from the
// console's entry through the linked humagen packages, and fails when a lazy
// page or one of its heavy dependencies is reached without an `import()`.

const src = dirname(fileURLToPath(import.meta.url));
const repo = resolve(src, "../../..");

/** The file a linked humagen package answers a specifier with, from its exports. */
function packageFile(name: string, sub: string | undefined): string | null {
  const dir = join(repo, "packages", name);
  if (!existsSync(join(dir, "package.json"))) return null;
  const pkg = JSON.parse(readFileSync(join(dir, "package.json"), "utf8")) as {
    exports?: Record<string, string | { default?: string; import?: string }>;
    main?: string;
  };
  const exports = pkg.exports ?? { ".": pkg.main ?? "./src/index.ts" };
  const key = sub ? `./${sub}` : ".";
  let target = exports[key];
  if (!target)
    for (const [pattern, to] of Object.entries(exports)) {
      const [before, after] = pattern.split("*");
      if (after === undefined || before === undefined || typeof to !== "string") continue;
      if (key.startsWith(before) && key.endsWith(after))
        target = to.replace("*", key.slice(before.length, key.length - after.length));
    }
  if (target && typeof target === "object") target = target.default ?? target.import;
  return typeof target === "string" ? join(dir, target) : null;
}

/** Where a specifier leads: a file, or `npm:<package>` for a dependency. */
function resolveImport(from: string, spec: string): string | null {
  if (spec.startsWith(".")) {
    const base = resolve(dirname(from), spec);
    for (const file of [
      base,
      `${base}.ts`,
      `${base}.tsx`,
      join(base, "index.ts"),
      join(base, "index.tsx"),
    ])
      if (existsSync(file) && statSync(file).isFile()) return file;
    return null;
  }
  const own = spec.match(/^@humagen\/([^/]+)(?:\/(.*))?$/);
  if (own) return packageFile(own[1] ?? "", own[2]);
  return `npm:${spec.startsWith("@") ? spec.split("/").slice(0, 2).join("/") : spec.split("/")[0]}`;
}

/** The specifiers a file imports when it loads, and those it imports on demand. */
function importsOf(file: string): { now: string[]; later: string[] } {
  const source = ts.createSourceFile(file, readFileSync(file, "utf8"), ts.ScriptTarget.Latest);
  const now: string[] = [];
  const later: string[] = [];
  for (const statement of source.statements) {
    // `import type` is erased. `import { type A }` is kept as an import of the
    // module (verbatimModuleSyntax), so it counts.
    if (ts.isImportDeclaration(statement) && ts.isStringLiteral(statement.moduleSpecifier)) {
      if (!statement.importClause?.isTypeOnly) now.push(statement.moduleSpecifier.text);
    } else if (
      ts.isExportDeclaration(statement) &&
      statement.moduleSpecifier &&
      ts.isStringLiteral(statement.moduleSpecifier) &&
      !statement.isTypeOnly
    )
      now.push(statement.moduleSpecifier.text);
  }
  const visit = (node: ts.Node) => {
    if (
      ts.isCallExpression(node) &&
      node.expression.kind === ts.SyntaxKind.ImportKeyword &&
      node.arguments[0] &&
      ts.isStringLiteral(node.arguments[0])
    )
      later.push(node.arguments[0].text);
    ts.forEachChild(node, visit);
  };
  visit(source);
  return { now, later };
}

/** Every file and dependency loaded with `entries`, each with the file that imported it. */
function loadedWith(entries: string[]): Map<string, string> {
  const seen = new Map<string, string>();
  const walk = (file: string, via: string) => {
    if (seen.has(file)) return;
    seen.set(file, via);
    if (file.startsWith("npm:") || !/\.tsx?$/.test(file)) return;
    for (const spec of importsOf(file).now) {
      const to = resolveImport(file, spec);
      if (to) walk(to, file);
    }
  };
  for (const entry of entries) walk(entry, "entry");
  return seen;
}

/** How a file came to be loaded, from the entry down, for a failure's message. */
function chain(seen: Map<string, string>, file: string): string {
  const steps: string[] = [];
  for (let at: string | undefined = file; at && at !== "entry"; at = seen.get(at))
    steps.unshift(at.replace(`${repo}/`, ""));
  return steps.join(" -> ");
}

/**
 * The most source of the console's own that Home may load, in bytes: about a
 * tenth over what it loaded when set. Raised by 2.5 kB for pwa.ts, which must
 * count writes and follow the worker from the first moment; the rules for
 * when to take a new version (updateMoment.ts) are read only once one waits.
 * Raised by 1 kB for dropPointerFocus, which every tab strip and settings item
 * shares so a pointer's click leaves no keyboard ring behind.
 * Raised by 7 kB for vitals.ts, which measures the load itself and each
 * change of screen, so it cannot wait for a page to ask for it.
 * Raised by 0.5 kB for who answers a session (DES-093): the message and page
 * types every conversation reads declare its fields, and a session's post
 * says what it did.
 * Raised by 1 kB for the composer's Talk Live button and the lazy live voice view's entry;
 * the view itself, its hook and its audio code are read only when a session opens it.
 * Raised by 2.9 kB for the composer's inline approval and Talk Live choices,
 * including accessible radio controls in the shared pane menu.
 * Raised by 1 kB for transition.ts, which numbers the reads in flight so a
 * change of screen waits on its own and not on every read there is.
 * Raised by 8.5 kB for what the console does with the first paint's mark
 * (boot.ts; the mark itself is written into index.html by the build) and for
 * the still title cards (TitleCard.tsx): the card that says the platform is
 * not reachable must be in the installed app's shell, or it could not load
 * when the server cannot be reached.
 * Raised by 11.5 kB for navigation (DES-160), which the shell holds on every
 * page: the one registry of keys and ? (shortcuts.ts), one glyph per place
 * (placeIcons.tsx), the sidebar's places by their one name, Search and New
 * Session in a phone's bar, and the addresses of Assignments, the agent
 * network and the settings list. Search's places and the key list itself
 * are read on demand.
 * Raised by 8 kB for day one (RFC 0019): whether agents can answer, read with
 * the session and said in the composer's slot with Set Up or Tell an Admin
 * (readiness.ts), Workspace settings opening on Set up while a row is open,
 * and the addresses of Set up, Limits filled in, People waiting and Alerts >
 * Updates, which every old inbox link now opens. Set up itself, and the
 * slot's own view (NotReady.tsx), are read on demand.
 * Raised by 4.6 kB for reaching the person (RFC 0019): deliveries read on
 * every page and shown by the browser while Humagen is in the background,
 * when the person turned that on, and the browser's zone saved at first
 * sign-in (browserReach.ts). The mailbox itself is read on demand.
 * Raised by 1 kB for the project week (RFC 0019): the Scheduled sheet's
 * address, which a weekly update suggestion opens, a schedule's zone, and
 * the reader's saved zone handed to Automations and the project page. The
 * presets (schedulePresets.ts) and the schedule form are read on demand.
 * Raised by 1 kB for sharing a skill (RFC 0020): a skill proposal's address,
 * which a skill.proposed suggestion opens. Its sheets and its calls
 * (SkillProposals.tsx, skillProposalApi.ts) are read with the Skills page.
 * Raised by 5 kB for the conversation fixes (#920): an unsent reply kept per
 * conversation (Composer.tsx), the jump control beside the column and the
 * narrow composer's rows (styles.css), and the saved read marker (marks.ts).
 * Raised by 1 kB for the note on a message an agent sent from another
 * session (Room.tsx, #964), beside the words moved to copy.
 * Raised by 6 kB for the handoff menu (DES-093): the shared Menu's combobox
 * filter, labelled groups, keyboard ring and pane placement (ui.tsx), the
 * platform roles current servers send (workers.ts), and the default's origin
 * and a failed read of a project's agents (completion.ts).
 * Raised by 4 kB for steady session panes: one pane width for every tab, from
 * the room the sidebar leaves, and the chevrons at a tab strip's cut edge
 * (styles.css), and the rail's bound (sidebarState.ts). The chevrons
 * themselves (StripEdges.tsx) are read with the panes.
 */
const HOME_SOURCE_BUDGET = 938_000;

// main.tsx reads the console, the update prompt and the API once the branding is in.
const main = join(src, "main.tsx");
const home = loadedWith([
  main,
  ...importsOf(main).later.flatMap((spec) => resolveImport(main, spec) ?? []),
]);
const lazy = [
  ...new Set(
    importsOf(join(src, "pages.ts")).later.flatMap(
      (spec) => resolveImport(join(src, "pages.ts"), spec) ?? [],
    ),
  ),
];

test("Home's entry holds the shell, the sidebar, the composer and the session line", () => {
  for (const file of [
    "App.tsx",
    "Sidebar.tsx",
    "Chat.tsx",
    "Composer.tsx",
    "HomePage.tsx",
    "SessionCenter.tsx",
    "pages.ts",
  ])
    assert.ok(home.has(join(src, file)), `${file} is not loaded with Home`);
});

test("no page read on demand is imported by what Home loads", () => {
  assert.ok(lazy.length >= 30, `pages.ts names ${lazy.length} files`);
  for (const file of lazy)
    assert.ok(!home.has(file), `Home loads a page it should read on demand: ${chain(home, file)}`);
});

test("the settings pages, the conversation and the page-only views stay out of Home", () => {
  for (const file of [
    "Settings.tsx",
    "Room.tsx",
    "ChatConversation.tsx",
    "Workspace.tsx",
    "Deliverables.tsx",
    "ResponseActivity.tsx",
    "InboxPage.tsx",
    "Billing.tsx",
    "Analytics.tsx",
    "ComposerLight.tsx",
    "readAttached.ts",
  ])
    assert.ok(!home.has(join(src, file)), `Home loads ${file}: ${chain(home, join(src, file))}`);
});

test("the composer's light and the date picker are not dependencies of Home", () => {
  for (const dependency of ["metal-fx", "voice-glow", "react-day-picker"])
    assert.ok(
      !home.has(`npm:${dependency}`),
      `Home loads ${dependency}: ${chain(home, `npm:${dependency}`)}`,
    );
});

test("the composer footer does not load session usage on Home", () => {
  assert.ok(home.has(join(src, "ComposerFooter.tsx")));
  assert.ok(!home.has(join(src, "SessionUsage.tsx")));
});

test("Home's own source stays within its budget", () => {
  // The console's own files loaded with Home, as written. A new page imported
  // straight into the shell shows here even before it is listed in pages.ts:
  // read it on demand (pages.ts) rather than raising the budget.
  const own = [...home.keys()].filter((file) => file.startsWith(`${src}/`));
  const bytes = own.reduce((sum, file) => sum + statSync(file).size, 0);
  assert.ok(
    bytes < HOME_SOURCE_BUDGET,
    `Home loads ${bytes} bytes of apps/console/src in ${own.length} files; the budget is ${HOME_SOURCE_BUDGET}`,
  );
});

test("an import made directly would be caught", () => {
  // The walk itself: a page reached only through pages.ts is loaded once it is an entry.
  const room = join(src, "Room.tsx");
  assert.ok(loadedWith([room]).has(join(src, "Workspace.tsx")));
  assert.ok(loadedWith([join(src, "ComposerLight.tsx")]).has("npm:metal-fx"));
});
