import assert from "node:assert/strict";
import { readdirSync, readFileSync } from "node:fs";
import { test } from "node:test";
import { emptyTurn, type Turn } from "@humagen/core";
import { WebSurface } from "@humagen/renderweb";
import { AgentMessage, agentInitials } from "@humagen/web";
import type { ReactElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import ts from "typescript";
import { sampleTrees } from "./activity.fixtures.ts";
import { type Run, turnOf } from "./adapter.ts";
import type { Me, ProjectView, ScheduleView, ThreadSummary } from "./api.ts";
import { Involved } from "./ConversationShell.tsx";
import { CopyAs } from "./CopyAs.tsx";
import { formats } from "./copyas.ts";
import { isEnded } from "./format.ts";
import { itemActions, itemOf } from "./itemActions.tsx";
import { LimitsPanel } from "./Limits.tsx";
import { overLimit, parentBound, sessionBound, unlimited } from "./limits.fixtures.ts";
import { amount, binding, byAgent, byRun, forRun, scopeWords } from "./limits.ts";
import { AskAnalyst, FiredStrip, Monitor } from "./Monitor.tsx";
import { ProjectChoices, projectLabel } from "./ProjectPicker.tsx";
import { RunItem, runManifest, runMarkdown, statusOf } from "./RunItem.tsx";
import { replay } from "./Runs.tsx";
import { Schedules } from "./Schedules.tsx";
import { bindingWords, SessionGauge } from "./SessionGauge.tsx";
import { DrawerButton, Sidebar } from "./Sidebar.tsx";
import { StorageUsed, StoredDetail, StoredList } from "./Storage.tsx";
import { memoryStorage, sampleFiles, sampleUse } from "./storage.fixtures.ts";
import { bytes, contentUrl, matches, showsInline } from "./storage.ts";

const sidebarMe: Me = {
  principal: { subject: "ada", tenant: "acme", name: "Ada", roles: ["member"] },
  permissions: [],
} as unknown as Me;
const task = (id: string, title: string): ThreadSummary => ({
  id,
  title,
  named: true,
  origin: "api",
  channel: "general",
  agents: ["lead"],
  people: ["ada"],
  visibility: "shared",
  messages: 0,
  turns: 1,
  branches: 1,
  active: 0,
  failed: 0,
  created_at: "2026-01-01T00:00:00Z",
  updated_at: "2026-01-01T00:00:00Z",
});
function sidebar(over: Partial<Parameters<typeof Sidebar>[0]> = {}) {
  const all = [
    "runs:read",
    "runs:write",
    "schedules:read",
    "agents:read",
    "knowledge:read",
    "evals:read",
    "alerts:read",
    "artifacts:read",
    "projects:read",
  ];
  return renderToStaticMarkup(
    <Sidebar
      open
      onToggle={() => {}}
      route={{ page: "new" }}
      go={() => {}}
      me={sidebarMe}
      prefs={null}
      can={(p) => all.includes(p)}
      threads={[task("t1", "Quarterly report"), task("t2", "Fix the build")]}
      pinned={[]}
      onPin={async () => {}}
      inboxCount={0}
      live
      onSignOut={() => {}}
      {...over}
    />,
  );
}

test("the sidebar exposes ten canonical destinations, Approvals, Skills, Library and the Store among them, Settings and Connections in the account menu, with distinct icons and current-section state", () => {
  const out = sidebar();
  assert.match(out, /aria-label="Sections"/);
  const nav = out.slice(out.indexOf('aria-label="Sections"'), out.indexOf("</nav>"));
  const routes = [
    "/",
    "/sessions",
    "/alerts",
    "/approvals",
    "/projects",
    "/agents",
    "/library/skills",
    "/files",
    "/automations",
    "/agent-store",
  ];
  for (const route of routes) assert.ok(nav.includes(`href="${route}"`), route);
  assert.ok(!nav.includes('href="/settings/profile"'), "Settings opens from the account row");
  assert.equal([...nav.matchAll(/<a /g)].length, routes.length);
  assert.match(out, /href="\/" aria-current="page"/);
  const glyphs = [...nav.matchAll(/<a [^>]*>(<svg[\s\S]*?<\/svg>)/g)].map((match) => match[1]);
  assert.equal(glyphs.length, routes.length);
  assert.equal(new Set(glyphs).size, routes.length);
  assert.match(
    sidebar({ route: { page: "agent", name: "lead", tab: "model" } }),
    /href="\/agents" aria-current="page"/,
  );
});

test("the sidebar does not expose unreadable destination links", () => {
  const out = sidebar({ can: (permission) => permission === "runs:write" });
  assert.match(out, />New</);
  for (const route of [
    "/projects",
    "/library/skills",
    "/inbox",
    "/customize/agents",
    "/assignments",
    "/operations/audit",
  ])
    assert.ok(!out.includes(`href="${route}"`), route);
});

test("pinned conversations sit in their own section, ahead of the rest", () => {
  const none = sidebar();
  assert.doesNotMatch(none, /aria-label="Pinned"/);
  const out = sidebar({ pinned: ["t2", "gone"] });
  assert.match(out, /aria-label="Pinned"/);
  assert.match(out, /aria-label="Manage Fix the build"/);
  // An id that is not loaded is not drawn, and nothing is listed twice.
  assert.equal(out.match(/Fix the build</g)?.length, 1);
  assert.ok(out.indexOf(">Pinned<") < out.indexOf(">Recent<"));
});

test("project pins work without recent conversations and omit unreadable projects", () => {
  const prefs = {
    display_name: "Ada",
    theme: "dark" as const,
    accent: "purple",
    has_photo: false,
    photo_version: 0,
    pinned: [],
    muted: [],
    pinned_projects: ["Launch", "hidden"],
  };
  const out = sidebar({
    prefs,
    threads: [],
    projects: [{ name: "Launch", title: "Spring launch" } as ProjectView],
    onPinProject: async () => {},
  });
  assert.match(out, /aria-label="Pinned"/);
  assert.match(out, /href="\/projects\/Launch"/);
  assert.match(out, /aria-label="Unpin project Spring launch"/);
  assert.doesNotMatch(out, /href="\/projects\/hidden"/);
  assert.doesNotMatch(
    sidebar({ prefs, can: (permission) => permission === "runs:read" }),
    /aria-label="Pinned"/,
  );
});

test("project selection: an empty directory offers the explicit Workspace home and project creation", () => {
  const actions = { onChange: () => {}, onCreated: () => {}, close: () => {} };
  const out = renderToStaticMarkup(<ProjectChoices projects={[]} value={null} {...actions} />);
  assert.match(out, /Workspace/);
  assert.match(out, /Create Project/);
  assert.match(out, /No projects yet/);
  assert.doesNotMatch(out, /<form/, "the picker must not nest a form inside the message form");
  const loading = renderToStaticMarkup(
    <ProjectChoices projects={null} value={null} {...actions} />,
  );
  assert.match(loading, /Loading projects/);
  assert.doesNotMatch(loading, /No projects yet/);
  assert.equal(projectLabel(null, []), "Select project");
  assert.equal(projectLabel("", []), "Workspace");
  assert.equal(projectLabel("mine", [], "mine"), "Personal");
});

import { ActionId, messageState, messageTemplate, partTarget, type UiAction } from "@humagen/core";
import type { Alert, AlertRule } from "./api.ts";
import { edgeOf, KindFilter, MailboxView } from "./InboxPage.tsx";
import { after, merge } from "./inbox.ts";
import { memoryTransport, sampleMail, wireMail } from "./mail.fixtures.ts";
import { fromServer, type PlatformMessage, reached, toRequest } from "./mail.ts";
import {
  counted,
  LimitField,
  PolicyBadge,
  parseDollars,
  UsageMeter,
  usageOf,
} from "./UsageMeter.tsx";
import {
  AGENT_HUES,
  AgentMark,
  AgentTint,
  button,
  dollars,
  hueOf,
  Menu,
  Page,
  PageActions,
  primary,
  Section,
  Stroke,
  setAgentHues,
  strokeOf,
  textAction,
  textLink,
} from "./ui.tsx";

const M = 1_000_000;

/**
 * The classes a file writes beside the shared `textAction` or `textLink` that
 * pad or space its sides, with or without a variant (`pointer-coarse:px-2`),
 * all round (`p-2`) or on one side: one entry per place that does. A place is
 * the whole class name that composes the control, before it or after it, in a
 * template, a call such as `cn`, a list or a sum, and the strings inside them.
 */
function besideTextControls(file: string, text: string): string[] {
  const source = ts.createSourceFile(file, text, ts.ScriptTarget.Latest, true, ts.ScriptKind.TSX);
  const shared = new Set<string>(file === "ui.tsx" ? ["textAction", "textLink"] : []);
  for (const statement of source.statements) {
    const named = ts.isImportDeclaration(statement) && statement.importClause?.namedBindings;
    if (
      named &&
      ts.isNamedImports(named) &&
      ts.isStringLiteral(statement.moduleSpecifier) &&
      statement.moduleSpecifier.text === "./ui.tsx"
    )
      for (const el of named.elements)
        if (["textAction", "textLink"].includes((el.propertyName ?? el.name).text))
          shared.add(el.name.text);
  }
  const composes = (n: ts.Node) =>
    ts.isTemplateSpan(n) ||
    ts.isTemplateExpression(n) ||
    ts.isParenthesizedExpression(n) ||
    ts.isConditionalExpression(n) ||
    ts.isArrayLiteralExpression(n) ||
    ts.isCallExpression(n) ||
    (ts.isBinaryExpression(n) && n.operatorToken.kind === ts.SyntaxKind.PlusToken);
  const strings = (n: ts.Node, skip: Set<ts.Node>, out: string[] = []): string[] => {
    if (skip.has(n)) return out;
    if (
      ts.isStringLiteral(n) ||
      ts.isNoSubstitutionTemplateLiteral(n) ||
      ts.isTemplateHead(n) ||
      ts.isTemplateMiddle(n) ||
      ts.isTemplateTail(n)
    )
      out.push(n.text);
    else
      ts.forEachChild(n, (c) => {
        strings(c, skip, out);
      });
    return out;
  };
  const sides = /(?:^|\s)(?:[\w-]+:)*-?[pm][xlrse]?-/;
  const places = new Map<ts.Node, Set<ts.Node>>();
  const visit = (n: ts.Node) => {
    if (ts.isIdentifier(n) && shared.has(n.text)) {
      let place: ts.Node = n;
      const skip = new Set<ts.Node>();
      while (place.parent && composes(place.parent)) {
        const up: ts.Node = place.parent;
        // A conditional chooses the control or something else: the rest of it is not beside it.
        if (ts.isConditionalExpression(up))
          for (const other of [up.condition, up.whenTrue, up.whenFalse])
            if (other !== place) skip.add(other);
        place = up;
      }
      if (place !== n && !places.has(place)) places.set(place, skip);
    }
    ts.forEachChild(n, visit);
  };
  visit(source);
  return [...places].flatMap(([place, skip]) => {
    const classes = strings(place, skip).join(" ").trim().replace(/\s+/g, " ");
    return sides.test(classes) ? [classes] : [];
  });
}

const html = (el: ReactElement) => renderToStaticMarkup(el);
/** The value of an attribute on the first element that has it. */
const attr = (markup: string, name: string) => markup.match(new RegExp(`${name}="([^"]*)"`))?.[1];

test("Menu in a pane: an underlined text action on a line of its own, 44px on touch, with no arrow", () => {
  const options = [{ value: "lead", label: "Lead" }];
  const markup = html(
    <Menu
      pane
      label="Hand off this session"
      value=""
      shows="Hand Off"
      options={options}
      onChange={() => {}}
    />,
  );
  const root = markup.match(/^<div class="([^"]*)"/)?.[1] ?? "";
  assert.ok(root.split(" ").includes("w-full"), "its line is as wide as the pane");
  const control = markup.match(/<button[^>]*class="([^"]*)"/)?.[1] ?? "";
  for (const want of ["underline", "pointer-coarse:min-h-11", "font-medium", "text-aui-fg"])
    assert.ok(control.split(" ").includes(want), `the control has ${want}`);
  assert.equal(attr(markup, "aria-label"), "Hand off this session");
  assert.equal(attr(markup, "aria-haspopup"), "listbox");
  assert.ok(!markup.includes("<svg"), "no arrow beside its words (DES-096)");
  // Every other menu keeps its own control.
  const quiet = html(
    <Menu quiet label="Agent" value="lead" options={options} onChange={() => {}} />,
  );
  assert.ok(!quiet.match(/<button[^>]*class="([^"]*)"/)?.[1]?.includes("underline"));
  assert.ok(quiet.startsWith('<div class="relative inline-flex'));
});

test("a control drawn as text rings clear of its letters, and its letters stay where they were", () => {
  for (const [name, classes] of [
    ["textAction", textAction],
    ["textLink", textLink],
  ] as const) {
    const list = classes.split(" ");
    // Padding each side, so the ring is not drawn against the first and last letter...
    const pad = list.find((c) => /^px-\d/.test(c));
    assert.ok(pad, `${name} pads its sides`);
    // ...given back as margin, so the words do not move.
    assert.ok(list.includes(`-mx-${pad.slice(3)}`), `${name} gives its padding back as margin`);
    // And the ring outside the box, so it clears the underline under a 24px line.
    const offset = list.find((c) => /^(?:focus-visible:)?outline-offset-[1-9]/.test(c));
    assert.ok(offset, `${name}'s ring stands outside its box`);
    assert.ok(list.includes("focus-visible:outline-2"), `${name} draws a ring`);
    // Padding, offset and the ring's own 2px, from the letters out: at most
    // 5px, so a neighbour a row's gap-2 (8px) away stays 3px clear of it.
    const reach = Number(pad.slice(3)) * 4 + Number(offset.split("-").at(-1)) + 2;
    assert.ok(reach <= 5, `${name}'s ring reaches ${reach}px past its letters`);
  }
  // A place that adds its own side padding or margin to one would move its
  // words, or take back the room the ring stands in.
  const dir = new URL("./", import.meta.url);
  const found: string[] = [];
  for (const file of readdirSync(dir).filter((f) => /\.tsx$/.test(f) && !f.includes(".test."))) {
    const text = readFileSync(new URL(file, dir), "utf8");
    if (/\btext(?:Action|Link)\b/.test(text))
      for (const classes of besideTextControls(file, text)) found.push(`${file}: ${classes}`);
  }
  assert.deepEqual(found, []);
});

test("the guard finds side padding or margin wherever a place writes it beside a text control", () => {
  const source = (body: string) =>
    `import { textAction, textLink as link } from "./ui.tsx";\nconst on = true;\n${body}`;
  // biome-ignore-start lint/suspicious/noTemplateCurlyInString: source to parse, not templates
  for (const bad of [
    "const a = `${textAction} px-2`;",
    "const a = `px-2 ${textAction}`;",
    "const a = `${textAction} pointer-coarse:px-2`;",
    "const a = `${link} sm:-mx-1`;",
    "const a = `${textAction} p-2`;",
    "const a = `${textAction} m-1`;",
    "const a = `${textAction} ms-1 pe-1`;",
    'const a = `${textAction} ${on ? "pl-1" : ""}`;',
    'const a = `${textAction} ${on ? `mr-1` : ""}`;',
    'const a = cn(textAction, "mx-2");',
    'const a = [textAction, "px-1"].join(" ");',
    'const a = textAction + " px-1";',
    "const a = `${on ? textAction : link} px-2`;",
  ])
    assert.equal(besideTextControls("bad.tsx", source(bad)).length, 1, bad);
  for (const good of [
    "const a = `${textAction} min-h-11 mt-2 py-2.5 self-start`;",
    "const a = `${link} pointer-coarse:py-2.5 max-w-[32ch] truncate`;",
    'const a = `${textAction} ${on ? "opacity-50" : ""}`;',
    "const b = `px-2 ${on}`;",
    'const a = on ? `${textAction} opacity-50` : "h-7 px-1.5";',
  ])
    assert.deepEqual(besideTextControls("good.tsx", source(good)), [], good);
  // A file's own control of the same name is not the shared one.
  assert.deepEqual(
    besideTextControls(
      "own.tsx",
      "const textAction = 'h-6 px-2';\nconst a = `${textAction} px-1`;",
    ),
    [],
  );
  // biome-ignore-end lint/suspicious/noTemplateCurlyInString: source to parse, not templates
});

test("usageOf: none without a limit", () => {
  assert.equal(usageOf(5 * M, 0), "none");
  assert.equal(usageOf(5 * M, null), "none");
  assert.equal(usageOf(5 * M, undefined), "none");
});

test("usageOf: the warning starts exactly at the threshold", () => {
  assert.equal(usageOf(79.99 * M, 100 * M), "under");
  assert.equal(usageOf(80 * M, 100 * M), "warning");
  assert.equal(usageOf(50 * M, 100 * M, 0.5), "warning");
  assert.equal(usageOf(49 * M, 100 * M, 0.5), "under");
});

test("usageOf: at the limit is a warning, past it is over", () => {
  assert.equal(usageOf(100 * M, 100 * M), "warning");
  assert.equal(usageOf(100 * M + 1, 100 * M), "over");
});

test("UsageMeter: a real meter with its values", () => {
  const out = html(
    <UsageMeter label="Project Launch" spent={12 * M} limit={50 * M} period="month" />,
  );
  assert.equal(attr(out, "role"), "meter");
  assert.equal(attr(out, "aria-label"), "Project Launch");
  assert.equal(attr(out, "aria-valuemin"), "0");
  assert.equal(attr(out, "aria-valuemax"), String(50 * M));
  assert.equal(attr(out, "aria-valuenow"), String(12 * M));
  assert.match(
    attr(out, "aria-valuetext") ?? "",
    /12\.00 of .*50\.00 a month, 24%\. Under limit\./,
  );
  assert.equal(attr(out, "data-testid"), "usage-meter");
});

test("UsageMeter: each state is a data attribute and is written out", () => {
  const state = (spent: number, limit?: number) =>
    html(<UsageMeter label="x" spent={spent} limit={limit} />);
  assert.equal(attr(state(1 * M, 10 * M), "data-usage"), "under");
  assert.match(state(1 * M, 10 * M), /Under limit/);
  assert.equal(attr(state(9 * M, 10 * M), "data-usage"), "warning");
  assert.match(state(9 * M, 10 * M), /Near limit/);
  assert.equal(attr(state(12 * M, 10 * M), "data-usage"), "over");
  assert.match(state(12 * M, 10 * M), /Over by .*2\.00/);
  assert.equal(attr(state(3 * M), "data-usage"), "none");
  assert.match(state(3 * M), /No limit/);
});

test("UsageMeter: exactly at the limit says so, and is still the warning state", () => {
  const out = html(<UsageMeter label="Runs" spent={10} limit={10} format={counted("runs")} />);
  assert.equal(attr(out, "data-usage"), "warning");
  assert.match(out, />At limit</);
  assert.match(attr(out, "aria-valuetext") ?? "", /100%\. At limit\./);
  assert.doesNotMatch(out, /Near limit/);
});

test("UsageMeter: a row shows its label only when asked", () => {
  assert.doesNotMatch(
    html(<UsageMeter label="Launch spend" spent={1 * M} limit={5 * M} />),
    />Launch spend</,
  );
  assert.match(
    html(<UsageMeter labelled label="Launch spend" spent={1 * M} limit={5 * M} />),
    />Launch spend</,
  );
});

test("UsageMeter: over the limit, the value stops at the limit and the limit line is drawn", () => {
  const out = html(<UsageMeter label="x" spent={12 * M} limit={10 * M} />);
  assert.equal(attr(out, "aria-valuenow"), String(10 * M));
  assert.match(out, /humagen-meter-limit/);
  assert.match(attr(out, "aria-valuetext") ?? "", /Over limit by .*2\.00/);
});

test("UsageMeter: no limit draws no fill", () => {
  assert.doesNotMatch(html(<UsageMeter label="x" spent={3 * M} />), /humagen-meter-fill/);
});

test("UsageMeter: a projected value is drawn and read out only when it is ahead of what is spent", () => {
  const ahead = html(<UsageMeter label="x" spent={40 * M} limit={50 * M} projected={58 * M} />);
  assert.match(ahead, /data-testid="usage-meter-projected"/);
  assert.match(attr(ahead, "aria-valuetext") ?? "", /Heading for .*58\.00/);
  assert.match(ahead, /humagen-meter-limit/);
  const behind = html(<UsageMeter label="x" spent={40 * M} limit={50 * M} projected={30 * M} />);
  assert.doesNotMatch(behind, /usage-meter-projected/);
});

test("UsageMeter: counts are written with their unit", () => {
  const out = html(<UsageMeter label="Runs" spent={840} limit={1000} format={counted("runs")} />);
  assert.equal(attr(out, "data-usage"), "warning");
  assert.match(attr(out, "aria-valuetext") ?? "", /^840 runs of 1,000 runs, 84%\. Near limit\./);
});

test("strokeOf: every run status has a stroke state", () => {
  const want: Record<Run["status"], string> = {
    accepted: "working",
    running: "working",
    parked: "waiting",
    completed: "done",
    failed: "failed",
    // Stopped from outside: at rest, not working and not a failure.
    stopped: "idle",
  };
  for (const [status, state] of Object.entries(want))
    assert.equal(strokeOf(status as Run["status"]), state);
});

test("Stroke: an agent's stroke carries its hue and state", () => {
  const out = html(
    <Stroke agent="oncall" state="waiting" edge="around">
      x
    </Stroke>,
  );
  assert.equal(attr(out, "data-agent"), "oncall");
  assert.equal(attr(out, "data-state"), "waiting");
  assert.equal(attr(out, "data-edge"), "around");
  assert.match(out, /--humagen-hue:\d+/);
});

test("Stroke: without an agent it is neutral and has no state", () => {
  const out = html(<Stroke state="working">x</Stroke>);
  assert.doesNotMatch(out, /data-agent|data-state|--humagen-hue/);
  assert.equal(attr(out, "data-edge"), "start");
});

test("Stroke: waiting never animates, in markup or in the stylesheet", () => {
  const out = html(
    <Stroke agent="oncall" state="waiting">
      x
    </Stroke>,
  );
  assert.doesNotMatch(out, /animate|aui-shimmer|aui-spinner/);
  const css = readFileSync(new URL("./styles.css", import.meta.url), "utf8");
  const rules = [...css.matchAll(/([^{}]+)\{([^{}]*)\}/g)].filter(([, selector]) =>
    selector?.includes(".humagen-stroke"),
  );
  assert.ok(rules.length > 5, "the stroke rules were found");
  for (const [, selector = "", body = ""] of rules) {
    if (selector.includes('"waiting"'))
      assert.doesNotMatch(body, /animation/, `waiting animates in: ${selector.trim()}`);
  }
  assert.ok(
    rules.some(
      ([, selector = "", body = ""]) =>
        selector.includes('"working"') && /animation:\s*humagen-stroke-work/.test(body),
    ),
    "working is the state that animates",
  );
});

test("run waiting and approval use warning amber, and questions use the info color", () => {
  const rulesOf = (file: string) =>
    [...readFileSync(new URL(file, import.meta.url), "utf8").matchAll(/([^{}]+)\{([^{}]*)\}/g)].map(
      ([, selector = "", body = ""]) => ({ selector, body }),
    );
  // The edge of what an agent owns: its hue, until it waits on a person.
  const edge = rulesOf("./styles.css").filter(
    ({ selector }) => selector.trim() === '.humagen-stroke[data-state="waiting"]',
  );
  assert.equal(edge.length, 1);
  assert.match(edge[0]?.body ?? "", /--humagen-stroke-color:\s*var\(--aui-warn\)/);
  const decision = rulesOf("../../../packages/renderweb/src/theme.css");
  const approval = decision.find(
    ({ selector }) => selector.trim() === ".aui-decision-status > span",
  );
  const question = decision.find(
    ({ selector }) =>
      selector.trim() === '[data-aui-decision="question"] .aui-decision-status > span',
  );
  assert.match(approval?.body ?? "", /background:\s*var\(--aui-warn\)/);
  assert.match(question?.body ?? "", /background:\s*var\(--aui-info\)/);
});

test("parseDollars: amounts become micro-USD", () => {
  assert.equal(parseDollars("49.50"), 49_500_000);
  assert.equal(parseDollars("49.5"), 49_500_000);
  assert.equal(parseDollars(" $1,250 "), 1_250_000_000);
  assert.equal(parseDollars(".5"), 500_000);
  assert.equal(parseDollars("0"), 0);
  assert.equal(parseDollars("0.07"), 70_000);
});

test("parseDollars: empty is no limit, and anything else is refused", () => {
  assert.equal(parseDollars(""), null);
  assert.equal(parseDollars("   "), null);
  for (const bad of ["abc", "1.234", "-5", "1e3", "12 dollars", "."])
    assert.equal(parseDollars(bad), undefined, bad);
});

test("dollars and parseDollars round-trip", () => {
  for (const micro of [0, 70_000, 49_500_000, 1_250_000_000])
    assert.equal(parseDollars(dollars(micro)), micro);
  assert.match(dollars(0), /0\.00/);
});

test("LimitField: empty shows what it inherits", () => {
  const out = html(
    <LimitField
      label="Project limit"
      value={null}
      period="month"
      inherits={{ scope: "the workspace", value: 50 * M, period: "month" }}
      onChange={() => {}}
    />,
  );
  assert.equal(attr(out, "data-empty"), "true");
  assert.match(out, /Inherits .*50\.00 a month from the workspace\./);
  assert.equal(attr(out, "aria-invalid"), "false");
});

test("LimitField: empty with nothing to inherit says there is no limit", () => {
  const out = html(
    <LimitField label="Workspace limit" value={null} period="day" onChange={() => {}} />,
  );
  assert.match(out, /No limit\./);
  assert.doesNotMatch(out, /Inherits/);
});

test("LimitField: a set limit shows its dollars and period, and no inherits line", () => {
  const out = html(
    <LimitField
      label="Project limit"
      value={250 * M}
      period="day"
      inherits={{ scope: "the workspace", value: 50 * M, period: "month" }}
      onChange={() => {}}
    />,
  );
  assert.equal(attr(out, "data-empty"), "false");
  assert.match(out, /value="250"/);
  assert.match(out, /a day/);
  assert.doesNotMatch(out, /Inherits/);
});

test("PolicyBadge: says the scope and what happens at the limit", () => {
  const block = html(<PolicyBadge scope="Project" name="Launch" action="block" />);
  assert.equal(attr(block, "data-action"), "block");
  assert.match(block, /Project Launch/);
  assert.match(block, /blocks at the limit/);
  const approve = html(<PolicyBadge scope="Workspace" action="approve" />);
  assert.equal(attr(approve, "data-action"), "approve");
  assert.match(approve, /asks for approval/);
});

const mailOf = (id: string): PlatformMessage => {
  const found = sampleMail().find((m) => m.id === id);
  assert.ok(found, id);
  return found;
};
const click = (
  message: PlatformMessage,
  id: UiAction["id"],
  target: string,
  extra: Partial<UiAction["payload"]> = {},
): UiAction => ({
  id,
  payload: { turnId: message.id, target, ...extra },
});
const mailbox = (selected: string | null, messages = sampleMail()) =>
  html(
    <MailboxView
      messages={messages}
      selectedId={selected}
      onSelect={() => {}}
      onAction={() => {}}
      onOpen={() => {}}
      viewer="Ada"
    />,
  );

test("fromServer: the platform's alert becomes a mailbox message", () => {
  const mail = mailOf("m-alert");
  assert.equal(mail.unread, true);
  assert.equal(mail.severity, "bad");
  assert.equal(mail.kind, "alert");
  assert.deepEqual(
    mail.about.map((s) => `${s.kind}:${s.id}`),
    ["rule:oncall-failure-rate", "agent:oncall"],
  );
  assert.equal(mail.source?.kind, "rule");
  const [part] = mail.parts;
  assert.ok(part?.type === "alert");
  assert.deepEqual(
    part.allowed,
    [ActionId.acknowledge],
    "what this reader may do rides on the part",
  );
  assert.equal(part.alert.title, "6 of 10 runs failed in the last 15 minutes");
  assert.equal(part.alert.service, "oncall-failure-rate");
  assert.equal(part.alert.status, "down");
  assert.equal(messageState(mail), "open");
});

test("fromServer: failure, memory and a limit, and an outcome as a resolution", () => {
  const failure = mailOf("m-failure").parts[1];
  assert.ok(
    failure?.type === "failure" &&
      failure.failure.reference === "api-7f3k" &&
      failure.failure.retryable === true,
  );
  const memory = mailOf("m-memory").parts[0];
  assert.ok(memory?.type === "memory" && memory.proposals.length === 3);
  const limit = mailOf("m-budget");
  const budget = limit.parts[0];
  assert.ok(budget?.type === "budget");
  assert.deepEqual(budget.meter, { used: 100, limit: 100, unit: "runs", period: "day" });
  assert.deepEqual(budget.allowed, [ActionId.raiseBudget, ActionId.acknowledge]);
  assert.equal(limit.template, "limit", "laid out by what it is about");
  const data = limit.budgets.p1;
  assert.ok(data);
  assert.deepEqual(reached(data), { field: "max_runs", value: 100 });
  assert.deepEqual(data.scope, { kind: "project", name: "Launch" });
  assert.equal(data.refused, true);

  // A warning says how much is used, and that nothing was turned away.
  const [raw] = wireMail().filter((m) => m.id === "m-budget");
  const warning = fromServer({
    ...raw,
    parts: [
      {
        id: "p1",
        type: "budget",
        actions: ["acknowledge"],
        budget: {
          scope_kind: "project",
          scope_name: "Launch",
          limit: "runs",
          period: "day",
          version: 2,
          current: { max_runs: 100 },
          used: 82,
          max: 100,
          refused: false,
        },
      },
    ],
  });
  const [soft] = warning.parts;
  assert.ok(soft?.type === "budget");
  assert.deepEqual(soft.meter, { used: 82, limit: 100, unit: "runs", period: "day" });
  assert.equal(warning.budgets.p1?.refused, false);
  const drawn = html(
    <MailboxView
      messages={[warning]}
      selectedId={warning.id}
      onSelect={() => {}}
      onAction={() => {}}
      onOpen={() => {}}
    />,
  );
  assert.match(drawn, /close to its limit on runs\. Nothing has been refused yet\./);
  assert.match(drawn, /82 runs of 100 runs a day, 82%\. Near limit\./);

  const done = mailOf("m-done");
  assert.equal(messageState(done), "resolved");
  const [part] = done.parts;
  assert.ok(
    part?.type === "alert" &&
      part.resolution?.outcome === "acknowledge" &&
      part.resolution.by === "Ada",
  );
});

test("an approval of a call that acts as the person says only they may change it, and offers nobody an edit", () => {
  const [raw] = wireMail().filter((m) => m.id === "m-approval");
  assert.ok(raw);
  const own = (p: unknown) => {
    const part = p as Record<string, unknown>;
    if (part.type !== "approval") return part;
    const question = part.question as Record<string, unknown>;
    return {
      ...part,
      question: { ...question, tool: { ...(question.tool as object), acts_for_person: true } },
    };
  };
  const mail = fromServer({ ...raw, parts: (raw.parts as unknown[]).map(own) });
  const asked = mail.parts.find((p) => p.type === "approval");
  assert.ok(
    asked?.type === "approval" && asked.id === "p1" && asked.approval.actsForPerson === true,
  );
  const plain = mailOf("m-approval");
  const unmarked = plain.parts.find((p) => p.type === "approval");
  assert.ok(unmarked?.type === "approval" && unmarked.approval.actsForPerson === undefined);

  // Were an approval ever offered with an edit, no card would offer one on a
  // call that acts as the person.
  const editable = (m: PlatformMessage): PlatformMessage => ({
    ...m,
    parts: m.parts.map((p) =>
      p.type === "approval" ? { ...p, approval: { ...p.approval, editable: true } } : p,
    ),
  });
  const drawn = html(
    <MailboxView
      messages={[editable(mail)]}
      selectedId={mail.id}
      onSelect={() => {}}
      onAction={() => {}}
      onOpen={() => {}}
      viewer="Ada"
    />,
  );
  assert.match(
    drawn,
    /Uses the credentials of the person this run acts for\. Only they may change its arguments\./,
  );
  assert.match(drawn, />Approve</);
  assert.doesNotMatch(drawn, />Edit</);
  const other = html(
    <MailboxView
      messages={[editable(plain)]}
      selectedId={plain.id}
      onSelect={() => {}}
      onAction={() => {}}
      onOpen={() => {}}
      viewer="Ada"
    />,
  );
  assert.doesNotMatch(other, /Only they may change its arguments/);
  assert.match(other, />Edit</, "an approval that does not act as the person is drawn as it was");
});

test("an approval the approval agent judged shows its decision, reason and the workspace's own fields", () => {
  const [raw] = wireMail().filter((m) => m.id === "m-approval");
  assert.ok(raw);
  const withQuestion = (change: (q: Record<string, unknown>) => Record<string, unknown>) =>
    fromServer({
      ...raw,
      parts: (raw.parts as Record<string, unknown>[]).map((p) =>
        p.type === "approval"
          ? { ...p, question: change(p.question as Record<string, unknown>) }
          : p,
      ),
    });

  // Left for a person: the agent's view sits above the buttons, which stay.
  const asked = mailbox("m-approval");
  assert.match(asked, /<strong>Approval agent:<\/strong> Asked a person: &quot;A tag starts/);
  for (const [label, value] of [
    ["Risk", "high"],
    ["Conditions", "only on main"],
    ["Expires in", "3600"],
  ] as const)
    assert.match(asked, new RegExp(`<strong>${label}:</strong> ${value}`), label);
  assert.match(asked, /Based on: Policy: releases need a person; git_push_tag pushes v2\.4\.1/);
  assert.ok(asked.indexOf("Approval agent:") < asked.indexOf(">Approve<"), "read before deciding");

  // Allowed by the agent: the record says who and when, and the reason is said once.
  const reason = "The person asked for the 2.4.1 release.";
  const allowed = withQuestion(({ judgement, ...q }) => ({
    ...q,
    judgement: { ...(judgement as object), decision: "allow", reason },
  }));
  const settled = {
    ...allowed,
    parts: allowed.parts.map((p) =>
      p.type === "approval"
        ? {
            ...p,
            approval: {
              ...p.approval,
              decision: {
                kind: "approved" as const,
                by: "Ada",
                at: "2026-11-08T10:00:00Z",
                reason: `Allowed by the approval agent: ${reason}`,
              },
            },
          }
        : p,
    ),
  };
  const done = mailbox(settled.id, [settled]);
  assert.match(done, /Allowed: &quot;The person asked for the 2\.4\.1 release\.&quot;/);
  assert.equal(done.split("The person asked for the 2.4.1 release.").length - 1, 1);
  assert.match(done, /<strong>Risk:<\/strong> high/);

  // Without a judgement the card is as it was.
  const bare = withQuestion(({ judgement: _, ...q }) => q);
  const plain = mailbox(bare.id, [bare]);
  assert.match(plain, />Approve</);
  assert.doesNotMatch(plain, /Approval agent|Asked a person|Risk|Expires in|Based on/);
});

test("a question the approval agent answered in Auto says so, and one it left says why", () => {
  const [raw] = wireMail().filter((m) => m.id === "m-question");
  assert.ok(raw);
  const withQuestion = (change: (part: Record<string, unknown>) => Record<string, unknown>) =>
    fromServer({ ...raw, parts: (raw.parts as Record<string, unknown>[]).map(change) });
  const judged = (decision: string, reason: string) => (p: Record<string, unknown>) => ({
    ...p,
    question: { ...(p.question as object), judgement: { decision, reason, run: "api-j" } },
  });

  // Answered as the person: the record says what was chosen, and that the approval agent chose it.
  const answered = withQuestion((p) => ({
    ...judged("allow", "Ada asked for #launch.")(p),
    state: "resolved",
    actions: [],
    outcome: { action: "choose", by: "ada", at: "2026-11-08T10:00:00Z", note: "#launch" },
  }));
  const done = mailbox(answered.id, [answered]);
  assert.match(done, /chose #launch/);
  assert.match(done, /Answered by the approval agent: &quot;Ada asked for #launch\.&quot;/);

  // Left for the person: why, above the options, which stay.
  const left = withQuestion(judged("ask", "Ada has not said which channel."));
  const open = mailbox(left.id, [left]);
  assert.match(open, /<strong>Approval agent:<\/strong> Asked a person: &quot;Ada has not said/);
  assert.match(open, />#general</);

  // Without a judgement the card is as it was.
  const plain = mailbox("m-question");
  assert.doesNotMatch(plain, /approval agent|Approval agent/);
});

test("the run's own approval of a call that acts as the person says so too, from its events and from its record", () => {
  const question = (acts: boolean) => ({
    id: "q1",
    kind: "approval",
    agent: "lead",
    prompt: "Create the issue?",
    tool: {
      name: "issues.create",
      call_id: "c1",
      arguments: { title: "Flaky test" },
      ...(acts ? { acts_for_person: true } : {}),
    },
  });
  const draw = (turn: Turn) =>
    html(
      <WebSurface onAction={() => {}}>
        <AgentMessage turn={turn} />
      </WebSurface>,
    );
  for (const acts of [true, false]) {
    const run = runOf({ status: "parked", question: question(acts) as Run["question"] });
    const parked = {
      id: "e1",
      source: "humagen:t",
      type: "run.parked.v1",
      channel: "humagen://t",
      time: run.created_at,
      hops: 0,
      run: run.id,
      seq: 1,
      agent: run.agent,
      data: { reason: "waiting on a person", question: question(acts) },
    } as never;
    const streamed = replay(run, [parked]);
    assert.ok(streamed);
    for (const turn of [streamed, turnOf(run)]) {
      const [card] = turn.interrupts;
      assert.ok(card?.type === "approval");
      assert.equal(card.actsForPerson, acts ? true : undefined);
      const drawn = draw(turn);
      assert.match(drawn, />Approve</);
      assert.doesNotMatch(drawn, />Edit</);
      if (acts)
        assert.match(
          drawn,
          /Uses the credentials of the person this run acts for\. Only they may change its arguments\./,
        );
      else assert.doesNotMatch(drawn, /credentials of the person this run acts for/);
    }
  }
});

test("fromServer: dismissed and snoozed states, and parts it does not know", () => {
  const [wire] = wireMail();
  const base = {
    ...wire,
    parts: [...(wire?.parts as unknown[]), { id: "x", type: "hologram", actions: [] }],
  };
  assert.equal(fromServer(base).parts.length, 1, "a part of an unknown type is left out");
  assert.equal(messageState(fromServer({ ...base, state: "dismissed" })), "dismissed");
  const later = new Date(Date.now() + 3_600_000).toISOString();
  assert.equal(
    messageState(
      fromServer({ ...base, state: "snoozed", snoozed_until: later }),
      new Date().toISOString(),
    ),
    "snoozed",
  );
});

test("toRequest: each click becomes the platform's call", () => {
  const alert = mailOf("m-alert");
  assert.deepEqual(toRequest(alert, click(alert, ActionId.read, alert.id)), { call: "read" });
  assert.deepEqual(toRequest(alert, click(alert, ActionId.dismiss, alert.id)), { call: "dismiss" });
  assert.deepEqual(toRequest(alert, click(alert, ActionId.acknowledge, "p1")), {
    call: "resolve",
    partId: "p1",
    action: "acknowledge",
    values: undefined,
  });
  assert.equal(
    toRequest(alert, click(alert, ActionId.snooze, "p1"))?.call,
    "snooze",
    "snoozing is never sent as a part's action",
  );
  assert.deepEqual(
    toRequest(alert, click(alert, ActionId.snooze, alert.id, { option: "2026-10-11T00:00:00Z" })),
    { call: "snooze", until: "2026-10-11T00:00:00Z" },
  );

  const failure = mailOf("m-failure");
  const part = failure.parts[1];
  assert.ok(part);
  assert.deepEqual(toRequest(failure, click(failure, ActionId.retry, partTarget(part))), {
    call: "resolve",
    partId: "p2",
    action: "retry",
    values: undefined,
  });

  const memory = mailOf("m-memory");
  assert.deepEqual(
    toRequest(memory, click(memory, ActionId.keepMemories, "p1", { selection: ["n1", "n3"] })),
    {
      call: "resolve",
      partId: "p1",
      action: "keep",
      values: { ids: ["n1", "n3"] },
    },
  );
  assert.equal(
    (toRequest(memory, click(memory, ActionId.discardMemories, "p1")) as { action: string }).action,
    "discard",
  );

  const budget = mailOf("m-budget");
  assert.deepEqual(
    toRequest(budget, click(budget, ActionId.raiseBudget, "p1", { option: "250" })),
    {
      call: "resolve",
      partId: "p1",
      action: "raise_limit",
      values: { limits: { max_runs: 250 } },
    },
  );
  assert.equal(
    (toRequest(budget, click(budget, ActionId.acknowledge, "p1")) as { action: string }).action,
    "acknowledge",
  );
  assert.equal(
    toRequest(budget, click(budget, ActionId.raiseBudget, "p1")),
    null,
    "a raise with no amount is not sent",
  );

  // A spend limit is shown in dollars and sent in micro-USD.
  const [wire] = wireMail().filter((m) => m.id === "m-budget");
  const spend = fromServer({
    ...wire,
    parts: [
      {
        id: "p1",
        type: "budget",
        actions: ["raise_limit"],
        budget: {
          scope_kind: "tenant",
          limit: "spend",
          period: "month",
          version: 1,
          current: { spend_limit: 50_000_000 },
        },
      },
    ],
  });
  const [money] = spend.parts;
  assert.ok(money?.type === "budget");
  assert.deepEqual(money.meter, { used: 50, limit: 50, unit: "usd", period: "month" });
  assert.deepEqual(toRequest(spend, click(spend, ActionId.raiseBudget, "p1", { option: "75.5" })), {
    call: "resolve",
    partId: "p1",
    action: "raise_limit",
    values: { limits: { spend_limit: 75_500_000 } },
  });

  assert.equal(
    toRequest(alert, click(budget, ActionId.acknowledge, "p1")),
    null,
    "an action for another message is not sent",
  );
  assert.equal(
    toRequest(alert, click(alert, ActionId.approve, "p1")),
    null,
    "an action the platform has no call for is not sent",
  );
});

test("after: a click shows at once, and resolving the last part resolves the message", () => {
  const alert = mailOf("m-alert");
  const shown = after(alert, click(alert, ActionId.acknowledge, "p1"), "Ada");
  assert.equal(messageState(shown), "resolved");
  assert.equal(shown.unread, false);
  assert.equal(shown.kind, "alert", "what only the platform knows is kept");
  assert.deepEqual(shown.about, alert.about);

  const budget = mailOf("m-budget");
  const raised = after(budget, click(budget, ActionId.raiseBudget, "p1", { option: "250" }), "Ada");
  const [part] = raised.parts;
  assert.ok(
    part?.type === "budget" &&
      part.resolution?.outcome === "raised" &&
      part.resolution.by === "Ada",
  );
  assert.deepEqual(raised.budgets, budget.budgets);

  // What the reader may not do is refused before it is shown.
  const [only] = alert.parts;
  assert.ok(only);
  const reader = { ...alert, parts: [{ ...only, allowed: [] }] };
  assert.equal(
    messageState(after(reader, click(reader, ActionId.acknowledge, "p1"), "Ada")),
    "open",
  );
});

test("inbox merge: a fresh first page keeps older pages, drops what it re-lists, and shows nothing twice", () => {
  const m = (id: string, at: string) => ({ ...mailOf("m-alert"), id, at });
  const loaded = [m("a", "5"), m("b", "4"), m("c", "3"), m("d", "2"), m("e", "1")];
  // d became active and moved to the top. c fell out of the first page's range without being re-listed.
  const fresh = [m("d", "9"), m("a", "5"), m("b", "4")];
  assert.deepEqual(
    merge(loaded, fresh, false).map((x) => x.id),
    ["d", "a", "b", "c", "e"],
  );
  assert.deepEqual(
    merge(loaded, fresh, true).map((x) => x.id),
    ["d", "a", "b"],
    "a first page that is the whole list replaces everything",
  );
});

test("memoryTransport: filters, pages, resolves, and refuses on demand", async () => {
  const via = memoryTransport(sampleMail(), 2);
  const first = await via.list({ limit: 30, state: "all" });
  assert.equal(first.messages.length, 2);
  assert.ok(first.next);
  // Open is everything not yet put away or resolved: updates such as an artifact count too.
  assert.equal(first.open, 8);
  assert.equal(first.unread, 5);
  const second = await via.list({ limit: 30, state: "all", before: first.next ?? undefined });
  assert.equal(new Set([...first.messages, ...second.messages].map((m) => m.id)).size, 4);
  assert.deepEqual(
    (await via.list({ limit: 30, state: "resolved" })).messages.map((m) => m.id),
    ["m-done"],
  );
  assert.deepEqual(
    (await via.list({ limit: 30, state: "all", kind: "memory" })).messages.map((m) => m.id),
    ["m-memory"],
  );

  const alert = mailOf("m-alert");
  const request = toRequest(alert, click(alert, ActionId.acknowledge, "p1"));
  assert.ok(request);
  via.fail.add("resolve");
  await assert.rejects(via.send(alert, request));
  assert.equal(messageState(await via.send(alert, request)), "resolved");
  assert.equal((await via.list({ limit: 30 })).open, 7);
});

test("edgeOf: an agent's message carries its edge, a rule's and the platform's stay neutral", () => {
  assert.deepEqual(edgeOf(mailOf("m-memory")), { agent: "oncall", state: "waiting" });
  assert.deepEqual(edgeOf(mailOf("m-failure")), { agent: "releaser", state: "failed" });
  assert.deepEqual(edgeOf(mailOf("m-alert")), { agent: undefined, state: "waiting" });
  assert.equal(edgeOf(mailOf("m-budget")).agent, undefined);
  assert.equal(edgeOf(mailOf("m-done")).state, "done");
});

test("MailboxView: hosts humagen's mailbox with every message listed", () => {
  const out = mailbox(null);
  for (const m of sampleMail().filter((x) => messageState(x) === "open"))
    assert.ok(out.includes(m.subject), m.subject);
  assert.equal(out.match(/data-message="/g)?.length, 8, "one row per open message");
  // Decisions come first, then what is only there to be read.
  assert.ok(out.indexOf(">Needs you<") < out.indexOf(">What&#x27;s new<"));
  assert.ok(out.indexOf('data-message="m-approval"') < out.indexOf(">What&#x27;s new<"));
  assert.ok(out.indexOf('data-message="m-artifact"') > out.indexOf(">What&#x27;s new<"));
});

test("MailboxView: an agent's message is framed in that agent's stroke, a rule's is neutral", () => {
  const memory = mailbox("m-memory");
  assert.match(memory, /data-testid="mail-frame"[^>]*data-agent="oncall"[^>]*data-state="waiting"/);
  assert.match(memory, /data-from-kind="agent"/);
  const alert = mailbox("m-alert");
  assert.match(alert, /data-testid="mail-frame"/);
  assert.doesNotMatch(alert, /data-testid="mail-frame"[^>]*data-agent=/);
});

test("MailboxView: the platform draws the alert, with its rule and what this reader may do", () => {
  const out = mailbox("m-alert");
  assert.match(out, /data-testid="part-alert"/);
  assert.match(out, /6 of 10 runs failed in the last 15 minutes/);
  assert.match(out, />Critical</);
  assert.match(out, /Raised by the rule/);
  assert.match(out, />Acknowledge</);
  // Snoozing is the whole message's, in the reading pane's header, not the alert's.
  assert.doesNotMatch(out, />Snooze for a Day</);
  assert.match(out, />Snooze</);
  assert.match(out, /Rule oncall-failure-rate/, "what the message is about can be opened");
  assert.match(out, /Agent oncall/);
});

test("MailboxView: an alert with recovery keeps diagnostic text behind a closed disclosure", () => {
  const alert = mailOf("m-alert");
  const failure = mailOf("m-failure").parts.find((part) => part.type === "failure");
  assert.ok(failure);
  const out = mailbox(alert.id, [{ ...alert, parts: [...alert.parts, failure] }]);
  const details = out.match(/<details\b([^>]*)>([\s\S]*?)<\/details>/);
  assert.ok(details, "long diagnostic text should not crowd out the available recovery");
  assert.doesNotMatch(details[1] ?? "", /\bopen(?:=|\s|$)/);
  assert.match(details[2] ?? "", /<summary[^>]*>Technical Details<\/summary>/);
  assert.match(details[2] ?? "", /The provider returned 529 for each failed run\./);
  assert.match(out, />Retry</, "the explicit recovery remains available without opening details");
  assert.doesNotMatch(mailbox(alert.id), /<details/, "standalone alert bodies remain readable");
});

test("MailboxView: severity and failure recovery use spacing rather than decorative dot separators", () => {
  for (const id of ["m-alert", "m-failure"]) {
    assert.doesNotMatch(mailbox(id), /<span[^>]*aria-hidden[^>]*>\|<\/span>/);
  }
});

test("MailboxView: the platform draws a reached limit with the meter and a way to raise it", () => {
  const out = mailbox("m-budget");
  assert.match(out, /data-testid="part-budget"/);
  assert.match(out, /role="meter"/);
  assert.match(out, /100 runs of 100 runs a day, 100%\. At limit\./);
  assert.match(out, />Raise Limit</);
  assert.match(out, /value="200"/, "the new limit starts at double");
});

test("MailboxView: failures and memory to review are humagen's own parts", () => {
  const failure = mailbox("m-failure");
  assert.match(failure, /data-aui-part="text"/);
  assert.match(failure, /data-aui-part="failure"/);
  assert.match(failure, /already exists/);
  const memory = mailbox("m-memory");
  assert.match(memory, /data-aui-part="memory"/);
  assert.match(memory, /Checkout pages go to the payments rota/);
});

test("MailboxView: a failure the reader is not offered Retry on draws no Retry, and does not say it can't be retried", () => {
  // As humagen sends ana's failed turn to ben: he may acknowledge it, but only ana may retry it.
  const [raw] = wireMail().filter((m) => m.id === "m-failure");
  assert.ok(raw);
  const theirs = (p: unknown) => {
    const part = p as Record<string, unknown>;
    return part.type === "failure" ? { ...part, actions: ["acknowledge"] } : part;
  };
  const mail = fromServer({ ...raw, parts: (raw.parts as unknown[]).map(theirs) });
  const drawn = mailbox(mail.id, [mail]);
  assert.match(drawn, /already exists/);
  assert.doesNotMatch(drawn, />Retry</);
  assert.match(drawn, /Only the person this turn acted for can retry it\./);
  assert.doesNotMatch(drawn, /can't be retried/);
  // Offered it, the reader sees Retry as before.
  assert.match(mailbox("m-failure"), />Retry</);
});

test("MailboxView: a resolved part shows its record and offers nothing", () => {
  const out = mailbox("m-done");
  assert.match(out, /Acknowledged by Ada/);
  assert.doesNotMatch(out, />Acknowledge</);
});

test("MailboxView: a reader with no right to act is told so, and a message put away offers nothing", () => {
  const [alert, ...rest] = sampleMail();
  assert.ok(alert);
  const reader = mailbox("m-alert", [
    { ...alert, parts: alert.parts.map((p) => ({ ...p, allowed: [] })) },
    ...rest,
  ]);
  assert.match(reader, /someone with more access has to act on it/);
  assert.doesNotMatch(reader, />Acknowledge</);
  const away = mailbox("m-alert", [{ ...alert, dismissedAt: new Date().toISOString() }, ...rest]);
  assert.doesNotMatch(away, />Acknowledge<|someone with more access/);
});

test("fromServer: an artifact arrives as a file to open, laid out as an artifact", () => {
  const m = mailOf("m-artifact");
  assert.equal(m.template, "artifact");
  assert.equal(messageTemplate(m), "artifact");
  const part = m.parts[0];
  assert.ok(part && part.type === "artifact");
  assert.equal(part.artifact.title, "launch-checklist.md");
  assert.equal(part.artifact.kind, "document");
  assert.equal(part.artifact.version, 2);
  assert.equal(part.artifact.sizeBytes, 97);
  assert.equal(part.artifact.downloadUrl, "/api/v1/artifacts/art-2/content");
  // The file is the first thing the message is about, so it can be opened from the footer too.
  assert.deepEqual(m.about[0], { kind: "artifact", id: "art-2", label: "launch-checklist.md" });
  // A run's answer is a result, a limit leads with its own template.
  assert.equal(messageTemplate(mailOf("m-result")), "result");
  assert.equal(messageTemplate(mailOf("m-budget")), "limit");
});

test("MailboxView: a run and the thread it is in are one conversation under About, though the message keeps both", () => {
  // The run stays in what the message is about, where a surface finds it.
  assert.deepEqual(
    mailOf("m-result").about.map((s) => `${s.kind}:${s.id}`),
    ["run:api-9c3a", "thread:th-signups", "agent:helper", "project:Launch"],
  );
  const out = mailbox("m-result");
  const about = out.slice(out.indexOf('aria-label="About"'));
  const row = about.slice(0, about.indexOf("</ul>"));
  assert.equal(row.match(/<li/g)?.length, 3, row);
  assert.equal(row.match(/>Conversation</g)?.length, 1, "the conversation is drawn once");
  assert.match(row, />Agent helper</);
});

test("MailboxView: an artifact shows the file, opens it in Artifacts, and offers a download", () => {
  const out = mailbox("m-artifact");
  assert.match(out, /data-template="artifact"/);
  assert.match(out, /data-testid="part-artifact"/);
  assert.match(out, /Document | 97 B | Version 2/);
  assert.match(out, />Open in Artifacts</);
  assert.match(out, /href="\/api\/v1\/artifacts\/art-2\/content" download="launch-checklist.md"/);
  assert.match(out, /This replaces version 1/);
  assert.match(out, /Nothing to decide/);
});

test("MailboxView: the compact native kind filter retains selection, and there is no j/k hint", () => {
  const out = mailbox(null);
  assert.doesNotMatch(out, /j\/k|<kbd/);
  const chips = html(<KindFilter value="artifact" onChange={() => {}} />);
  assert.match(chips, /value="artifact" selected=""/);
  assert.match(chips, />Everything</);
  assert.match(chips, /<select[^>]*aria-label="Filter updates"/);
});

test("MailboxView: nothing in the inbox animates", () => {
  for (const m of sampleMail())
    assert.doesNotMatch(mailbox(m.id), /aui-shimmer|aui-spinner|animate-/, m.id);
});

const rule: AlertRule = {
  name: "any-run-fails",
  kind: "run_failed",
  severity: "critical",
  created_by: "ada",
};
const quiet: AlertRule = {
  name: "slow-oncall",
  kind: "slow_run",
  severity: "warning",
  agent: "oncall",
  threshold: 60,
};
const fired: Alert[] = [
  {
    id: "al-1",
    rule: "any-run-fails",
    kind: "run_failed",
    severity: "critical",
    title: "lead failed",
    at: "2026-10-09T10:00:00Z",
  },
  {
    id: "al-2",
    rule: "any-run-fails",
    kind: "run_failed",
    severity: "critical",
    title: "oncall failed",
    at: "2026-10-09T11:00:00Z",
    acked_by: "ada",
    acked_at: "2026-10-09T11:05:00Z",
  },
];
const monitor = (over: Partial<Parameters<typeof Monitor>[0]> = {}) =>
  html(
    <Monitor
      tab="rules"
      alerts={fired}
      rules={[rule, quiet]}
      agents={[]}
      canWrite
      onChanged={() => {}}
      onOpenAlert={() => {}}
      onOpenFired={() => {}}
      {...over}
    />,
  );

test("Monitor: each rule says what it watches, how loud it is, and where its message goes", () => {
  const out = monitor();
  assert.match(out, />Monitor</);
  assert.equal(out.match(/data-testid="alert-rule"/g)?.length, 2);
  assert.match(out, /When a run of any agent fails\./);
  assert.match(
    out,
    /Watches every agent\. Raises a critical message for everyone who can see alerts\. Made by ada\./,
  );
  assert.match(out, /Watches oncall\. Raises a warning message for everyone who can see alerts\./);
  assert.match(out, />Critical</);
  assert.match(out, />Warning</);
});

test("Monitor and Schedules name a project by its title, in a rule's words and in their pickers", () => {
  const benefits = { name: "Benefits", title: "Benefits and leave" };
  const scoped: AlertRule = {
    name: "benefits-fails",
    kind: "run_failed",
    severity: "warning",
    project: "Benefits",
    created_by: "priya",
    created_by_name: "Priya Nair",
  };
  const out = monitor({ rules: [scoped], alerts: [], projects: [benefits] });
  assert.match(out, /When a run of any agent in Benefits and leave fails\./);
  assert.match(
    out,
    /Watches every agent in Benefits and leave\. Raises a warning message for everyone who can see alerts\. Made by Priya Nair\./,
  );
  assert.doesNotMatch(out, /in Benefits\./);
  // A project the reader does not have is named as the rule names it.
  assert.match(monitor({ rules: [scoped], alerts: [] }), /Watches every agent in Benefits\./);

  const nightly: ScheduleView = {
    name: "leave-digest",
    expression: "0 9 * * 1",
    agent: "hr",
    text: "Sum up leave.",
    project: "Benefits",
    paused: false,
    next: [],
    recent: [],
  };
  const list = html(
    <Schedules
      schedules={[nightly]}
      agents={[]}
      projects={[benefits]}
      canWrite={false}
      onChanged={() => {}}
      onOpenRun={() => {}}
    />,
  );
  assert.match(list, />in Benefits and leave</);
  const detail = html(
    <Schedules
      schedules={[nightly]}
      agents={[]}
      projects={[benefits]}
      selected="leave-digest"
      onSelect={() => {}}
      canWrite={false}
      onChanged={() => {}}
      onOpenRun={() => {}}
    />,
  );
  assert.match(detail, /<dd[^>]*>Benefits and leave<\/dd>/);
});

test("Monitor: a rule's recent firings are listed newest first, as links into the inbox", () => {
  // The rules, after the strip that counts what fired.
  const out = monitor().split('aria-label="Rules"')[1] ?? "";
  assert.match(out, /Fired 2 times, 1 still open\./);
  assert.ok(out.indexOf("oncall failed") < out.indexOf("lead failed"), "newest first");
  assert.match(out, /<button[^>]*>lead failed<\/button>/);
  assert.match(out, /acknowledged by ada/);
  assert.match(out, /Has not fired\./);
});

test("Monitor: what fired is counted and sent to the inbox, never listed or acknowledged here", () => {
  const out = monitor();
  assert.match(out, /1 fired alert is open/);
  assert.match(out, /Latest: lead failed/);
  assert.match(out, />Open Notifications</);
  assert.doesNotMatch(out, />Acknowledge<|>Fired</);
  assert.match(html(<FiredStrip alerts={[]} />), /Nothing that fired is still open/);
});

test("Monitor: the overview is for who may read runs, and offers the analyst when there is one", () => {
  assert.doesNotMatch(
    monitor({ tab: "overview" }),
    /Ask the analyst/,
    "no run statistics: only the rules",
  );
  assert.match(monitor({ tab: "overview" }), /data-testid="alert-rule"/);
  const asks = html(<AskAnalyst onAsk={() => {}} />);
  assert.match(asks, /How did my agents do today\?/);
  assert.match(asks, /What did we spend in the last 7 days, by agent\?/);
});

test("Monitor: with no rules, it says nothing is watched, and who can change that", () => {
  assert.match(monitor({ rules: [], alerts: [] }), /Add one with New Rule\./);
  const reader = monitor({ rules: [], alerts: [], canWrite: false });
  assert.match(reader, /Ask someone who can change alerts/);
  assert.doesNotMatch(reader, />New Rule</);
});

test("Monitor: a reader who cannot write sees rules but cannot delete them", () => {
  assert.doesNotMatch(monitor({ canWrite: false }), />Delete</);
  assert.match(monitor(), /aria-label="Delete the rule any-run-fails"/);
});

test("on a phone, one small button opens the sidebar, and there is no bottom bar", () => {
  const closed = renderToStaticMarkup(
    <DrawerButton open={false} inboxCount={0} onOpen={() => {}} />,
  );
  assert.match(closed, /aria-label="Open sidebar"/);
  assert.match(closed, /md:hidden/, "only on a narrow screen");
  assert.doesNotMatch(closed, /bottom-0|Quick navigation/);
  assert.match(
    renderToStaticMarkup(<DrawerButton open={false} inboxCount={2} onOpen={() => {}} />),
    /aria-label="Open sidebar, 2 unread"/,
  );
  assert.equal(
    renderToStaticMarkup(<DrawerButton open inboxCount={2} onOpen={() => {}} />),
    "",
    "hidden while the drawer is open",
  );
});

const second = () => {
  const tree = sampleTrees()[1];
  assert.ok(tree);
  const root = tree.runs[0];
  assert.ok(root);
  return { tree, root };
};
const runOf = (over: Partial<Run>): Run => ({ ...second().root, ...over });

test("statusOf: every state a run can be in has its own words and stroke", () => {
  assert.deepEqual(statusOf(runOf({ status: "accepted" })), { word: "Queued", state: "idle" });
  assert.deepEqual(statusOf(runOf({ status: "running", calls: 0 })), {
    word: "Running",
    state: "working",
  });
  assert.deepEqual(statusOf(runOf({ status: "running", calls: 2 })), {
    word: "Running, calling others",
    state: "working",
  });
  assert.deepEqual(statusOf(runOf({ status: "parked" })), {
    word: "Waiting on you",
    state: "waiting",
  });
  assert.deepEqual(statusOf(runOf({ status: "parked", reason: "approval to deploy" })), {
    word: "Waiting: approval to deploy",
    state: "waiting",
  });
  assert.deepEqual(statusOf(runOf({ status: "failed" })), { word: "Failed", state: "failed" });
  assert.deepEqual(statusOf(runOf({ status: "completed" })), { word: "Done", state: "done" });
});

test("RunItem: the outline is the run's status in the agent's color, and the words say it", () => {
  const done = html(<RunItem run={runOf({})} onActivity={() => {}} />);
  assert.match(
    done,
    /data-testid="run-item"[^>]*data-agent="lead"[^>]*data-state="done"[^>]*data-edge="around"/,
  );
  assert.match(done, />Done</);
  assert.match(done, /1m 00s/);
  assert.match(html(<RunItem run={runOf({ status: "parked" })} />), /data-state="waiting"/);
  assert.match(html(<RunItem run={runOf({ status: "failed" })} />), /data-state="failed"/);
  assert.match(html(<RunItem run={runOf({ status: "running" })} />), /data-state="working"/);
});

test("RunItem: a budget fill appears only for a run that has a budget", () => {
  assert.doesNotMatch(html(<RunItem run={runOf({ lease: 0 })} />), /run-item-budget/);
  const metered = html(<RunItem run={runOf({ lease: 2_000_000, granted: 500_000 })} />);
  assert.match(metered, /data-testid="run-item-budget"/);
  assert.match(metered, /role="meter"/);
  assert.match(metered, /0\.50 of .*2\.00, 25%\. Under limit\./);
});

test("runManifest: the run, its call tree, agents with revisions, tools, timings and statuses", () => {
  const { tree, root } = second();
  const m = runManifest(root, tree);
  assert.equal(m.manifest, 1);
  assert.equal(m.run, "r2");
  assert.deepEqual(m.agents.map((a) => a.name).sort(), ["helper", "lead", "oncall", "releaser"]);
  assert.ok(m.agents.every((a) => a.revision === 1));
  assert.equal(m.runs.length, 4);
  const releaser = m.runs.find((r) => r.id === "r2a");
  assert.ok(releaser);
  assert.equal(releaser.parent, "r2");
  assert.equal(releaser.mode, "subagent");
  assert.equal(releaser.status, "failed");
  assert.match(releaser.error ?? "", /already exists/);
  assert.equal(releaser.duration_ms, 38_000);
  assert.equal(m.spans.length, 3);
  assert.doesNotThrow(() => JSON.parse(JSON.stringify(m)));
  assert.equal(
    runManifest(root, { runs: [], spans: [] }).runs.length,
    1,
    "with no tree, the run itself is still exported",
  );
});

test("runMarkdown: the request, the answer and every call, nested by who called whom", () => {
  const { tree, root } = second();
  const md = runMarkdown(root, tree);
  assert.match(md, /^# lead\n/);
  assert.match(md, /> Cut the 2\.4 release and tell the on-call/);
  assert.match(md, /\*\*Answered\*\*\n\n2\.4 could not be tagged/);
  assert.match(md, /\n## releaser \(subagent\)\n/);
  assert.match(md, /\n### helper \(delegate\)\n/);
  assert.match(md, /\n## oncall \(handoff\)\n/);
  assert.ok(
    md.indexOf("## releaser") < md.indexOf("### helper") &&
      md.indexOf("### helper") < md.indexOf("## oncall"),
  );
  assert.match(md, /- Status: Failed/);
  assert.match(md, /\*\*Failed\*\*\n\ngit: tag 'v2\.4\.0' already exists/);
  assert.match(md, /- `git_tag`, failed: git: tag 'v2\.4\.0' already exists/);
  assert.match(md, /- `post_message`, 10s/);
  assert.ok(md.endsWith("\n") && !md.endsWith("\n\n"));
});

test("itemOf: a turn's answer, a tool call and a failed call become things to copy", () => {
  const run = runOf({});
  const turn = { ...emptyTurn(run.id, { name: run.agent }), text: "The streamed answer." };
  const answer = itemOf(run, { kind: "answer", turn });
  assert.ok(answer?.kind === "answer");
  assert.equal(answer.run.answer, "The streamed answer.", "what is on screen is what is copied");

  const done = itemOf(run, {
    kind: "task",
    turn,
    task: { id: "t1", title: "Git log", status: "complete", tool: "git_log", output: "14 commits" },
  });
  assert.ok(done?.kind === "tool");
  assert.deepEqual(done.tool, { name: "git_log", run: "r2", agent: "lead", result: "14 commits" });
  assert.deepEqual(
    formats(done).map((f) => f.id),
    ["call", "result", "both", "json"],
  );

  const failed = itemOf(run, {
    kind: "task",
    turn,
    task: { id: "t2", title: "Git tag", status: "error", tool: "git_tag", output: "tag exists" },
  });
  assert.ok(
    failed?.kind === "tool" &&
      failed.tool.error === "tag exists" &&
      failed.tool.result === undefined,
  );

  const running = itemOf(run, {
    kind: "task",
    turn,
    task: { id: "t3", title: "Search", status: "in_progress", tool: "search" },
  });
  assert.ok(running?.kind === "tool");
  assert.deepEqual(
    formats(running).map((f) => f.id),
    ["call", "both", "json"],
    "nothing has come back yet, so no result is offered",
  );

  const agent = itemOf(run, {
    kind: "subagent",
    turn,
    task: {
      id: "t4",
      title: "Tag oncall",
      status: "complete",
      tool: "tag_oncall",
      output: "Posted.",
      subagent: { name: "oncall" },
    },
  });
  assert.ok(
    agent?.kind === "tool" && agent.tool.name === "tag_oncall" && agent.tool.result === "Posted.",
  );
  assert.equal(itemOf(run, { kind: "task", turn }), null);
});

test("replay: a finished run is rebuilt from its events, and stays undefined when there are none", () => {
  const run = runOf({});
  assert.equal(replay(run, []), undefined);
  const ev = (seq: number, type: string, data: unknown) =>
    ({
      id: `e${seq}`,
      source: "humagen:t",
      type,
      channel: "humagen://t",
      time: run.created_at,
      hops: 0,
      run: run.id,
      seq,
      agent: run.agent,
      data,
    }) as never;
  const turn = replay(run, [
    ev(1, "run.delta.tool.call.v1", { id: "c1", name: "git_log", phase: "call" }),
    ev(2, "run.delta.tool.done.v1", { id: "c1", name: "git_log", result: "14 commits" }),
    ev(3, "run.delta.text.v1", { text: "Done." }),
  ]);
  assert.ok(turn);
  assert.equal(turn.id, "r2");
  assert.equal(turn.text, "Done.");
  assert.equal(turn.tasks.length, 1);
  assert.equal(turn.tasks[0]?.output, "14 commits");
});

const fileOf = (id: string) => {
  const f = sampleFiles().find((x) => x.id === id);
  assert.ok(f, id);
  return f;
};
const detail = (id: string, over: Partial<Parameters<typeof StoredDetail>[0]> = {}) =>
  html(
    <StoredDetail
      file={fileOf(id)}
      versions={[fileOf(id)]}
      canDelete
      onClose={() => {}}
      onDelete={() => {}}
      onOpenRun={() => {}}
      onOpenThread={() => {}}
      {...over}
    />,
  );

test("storage: sizes, search and what may be shown inline", () => {
  assert.equal(bytes(512), "512 B");
  assert.equal(bytes(1536), "1.5 KB");
  assert.equal(bytes(18_240), "18 KB");
  assert.equal(bytes(1_240_000), "1.2 MB");
  assert.equal(bytes(3 * 1024 ** 3), "3.0 GB");
  assert.ok(matches(fileOf("a1"), "Launch-PLAN"));
  assert.ok(!matches(fileOf("a1"), "refunds"));
  assert.ok(showsInline(fileOf("a3")));
  assert.ok(!showsInline(fileOf("a4")), "HTML is never shown inline");
  assert.equal(contentUrl("a 1"), "/api/v1/artifacts/a%201/content");
  assert.equal(contentUrl("a1", true), "/api/v1/artifacts/a1/content?inline=1");
});

test("memoryStorage: filters, pages and deletes", async () => {
  const via = memoryStorage(sampleFiles(), sampleUse(), 3);
  const first = await via.list({ project: "", agent: "", kind: "", q: "", limit: 30 });
  assert.deepEqual(
    first.artifacts.map((f) => f.id),
    ["a1", "a2", "a3"],
    "newest first",
  );
  assert.equal(first.next, "a3");
  assert.deepEqual(
    (
      await via.list({ project: "", agent: "", kind: "", q: "", limit: 30, before: "a3" })
    ).artifacts.map((f) => f.id),
    ["a4"],
  );
  assert.deepEqual(
    (await via.list({ project: "Launch", agent: "", kind: "", q: "", limit: 30 })).artifacts.map(
      (f) => f.id,
    ),
    ["a1", "a3"],
  );
  assert.deepEqual(
    (
      await via.list({ project: "", agent: "billing", kind: "spreadsheet", q: "", limit: 30 })
    ).artifacts.map((f) => f.id),
    ["a2"],
  );
  assert.deepEqual(
    (await via.list({ project: "", agent: "", kind: "", q: "release", limit: 30 })).artifacts.map(
      (f) => f.id,
    ),
    ["a4"],
  );
  assert.equal((await via.versions("a1")).length, 3);
  await via.remove("a2");
  assert.equal((await via.use()).count, 3);
});

test("StorageUsed: a meter for capped storage and an amount for uncapped storage", () => {
  const under = html(<StorageUsed use={sampleUse()} />);
  assert.match(under, /role="meter"/);
  assert.match(under, /data-usage="under"/);
  assert.match(under, /1\.7 MB of 5\.0 MB, 33%\. Under limit\./);
  assert.match(under, /Stored, 4 deliverables/);
  assert.match(under, /Launch/);
  assert.match(under, /Workspace/);
  const over = html(<StorageUsed use={sampleUse({ used_bytes: 6 * 1024 ** 2 })} />);
  assert.match(over, /data-usage="over"/);
  assert.match(over, /Over by 1\.0 MB/);
  const none = html(<StorageUsed use={sampleUse({ limit_bytes: null, by_project: [] })} />);
  assert.doesNotMatch(none, /role="meter"/);
  assert.match(none, /No limit/);
});

test("StoredList: each row says what the file is, who made it and when", () => {
  const out = html(
    <StoredList
      files={sampleFiles()}
      selected="a2"
      state="ready"
      narrowed={false}
      onSelect={() => {}}
    />,
  );
  assert.equal(out.match(/data-testid="stored-row"/g)?.length, 4);
  assert.match(out, /launch-plan\.md/);
  assert.match(out, />Spreadsheet</);
  assert.match(out, />v3</);
  assert.match(out, /471 KB/);
  assert.match(out, /aria-current="true"[^>]*>(?:(?!<\/button>).)*refunds-q3\.xlsx/s);
});

test("StoredList: empty, no match, loading and failed each say what is going on", () => {
  const list = (state: "ready" | "loading" | "failed", narrowed = false) =>
    html(
      <StoredList
        files={[]}
        selected={null}
        state={state}
        narrowed={narrowed}
        onSelect={() => {}}
      />,
    );
  assert.match(list("ready"), /No deliverables yet/);
  assert.match(list("ready", true), /No deliverables match/);
  assert.match(list("loading"), />Loading</);
  assert.match(list("failed"), /Deliverables could not be loaded/);
});

test("StoredDetail: a text file shows its preview, its versions, and where it came from", () => {
  const out = detail("a1", {
    versions: [fileOf("a1"), { ...fileOf("a1"), id: "a1-v2", version: 2 }],
  });
  assert.match(out, /<h2[^>]*>launch-plan\.md<\/h2>/);
  assert.match(out, /Version 3/);
  assert.match(out, /data-testid="stored-preview"/);
  assert.match(out, /Freeze scope on the 14th/);
  assert.match(
    out,
    /href="\/api\/v1\/artifacts\/a1\/content"[^>]*download="launch-plan\.md"|download="launch-plan\.md"[^>]*href="\/api\/v1\/artifacts\/a1\/content"/,
  );
  assert.match(out, /Version 2/);
  assert.match(out, />Open the conversation</);
  assert.match(out, />Open the run</);
  assert.match(out, /SHA-256 9f2c1e7ab04d/);
});

test("StoredDetail: an image is shown inline, HTML never is, and a file with neither says so", () => {
  assert.match(detail("a3"), /<img[^>]*src="\/api\/v1\/artifacts\/a3\/content\?inline=1"/);
  const page = detail("a4");
  assert.doesNotMatch(page, /<img|<iframe/);
  assert.match(page, /&lt;h1&gt;2\.4&lt;\/h1&gt;/, "its preview is text, escaped");
  assert.match(detail("a2"), /Download this file to open it/);
});

test("StoredDetail: delete is offered only to those who may, and asks first", () => {
  assert.match(detail("a1"), />Delete</);
  assert.doesNotMatch(detail("a1"), />Delete Version</, "nothing is deleted on the first press");
  assert.doesNotMatch(detail("a1", { canDelete: false }), />Delete</);
  assert.match(detail("a1", { versions: null }), />Loading</);
});

test("motion: every class moves only transform and opacity, and reduced motion removes the travel", () => {
  const css = readFileSync(new URL("./styles.css", import.meta.url), "utf8");
  const frames = [...css.matchAll(/@keyframes (humagen-[a-z-]+) \{((?:[^{}]|\{[^{}]*\})*)\}/g)];
  assert.ok(frames.length >= 7, "the motion keyframes were found");
  for (const [, name, body = ""] of frames) {
    const props = [...body.matchAll(/([a-z-]+)\s*:/g)].map((m) => m[1]);
    for (const prop of props)
      assert.ok(prop === "opacity" || prop === "transform", `${name} animates ${prop}`);
  }
  const reduced = css.slice(css.indexOf("/* With motion reduced, nothing travels."));
  for (const cls of [".humagen-enter", ".humagen-pop", ".humagen-drawer", ".humagen-note"])
    assert.ok(reduced.includes(cls), `${cls} is covered when motion is reduced`);
  assert.match(reduced, /animation: humagen-fade /, "what arrives only fades");
  assert.doesNotMatch(
    css,
    /animation:[^;]*infinite[^;]*;[^}]*\}\s*(?=[\s\S]*\.humagen-(enter|pop|drawer|note|fade)\b)(?!)/,
    "no motion class loops",
  );
  for (const cls of [
    "humagen-enter",
    "humagen-fade",
    "humagen-pop",
    "humagen-drawer",
    "humagen-note",
  ]) {
    const rule = css.match(new RegExp(`\\.${cls} \\{([^}]*)\\}`))?.[1] ?? "";
    assert.doesNotMatch(rule, /infinite/, `${cls} plays once`);
  }
});

test("motion: overlays and their backdrops share one symmetric timing", () => {
  const theme = readFileSync(
    new URL("../../../packages/renderweb/src/theme.css", import.meta.url),
    "utf8",
  );
  const consoleCSS = readFileSync(new URL("./styles.css", import.meta.url), "utf8");
  const timing = "var(--aui-dur-overlay) var(--aui-ease-overlay)";
  for (const name of [
    "drawer-in",
    "drawer-out",
    "scrim-in",
    "scrim-out",
    "pop-in",
    "pop-out",
    "pane-in",
    "pane-back",
  ]) {
    assert.ok(theme.includes("aui-" + name + " " + timing), name);
  }
  for (const name of [
    "humagen-composer-in",
    "humagen-sheet-in",
    "humagen-fade-out",
    "aui-pop-out",
  ]) {
    assert.ok(consoleCSS.includes("animation: " + name + " " + timing), name);
  }
  const stops =
    theme
      .match(/--aui-ease-overlay: linear\(([^)]+)\)/)?.[1]
      ?.split(",")
      .map(Number) ?? [];
  assert.ok(stops.length > 2);
  for (const [i, stop] of stops.entries()) {
    const t = i / (stops.length - 1);
    const expected = t <= 0.5 ? 2 * t ** 2 : 1 - 2 * (1 - t) ** 2;
    assert.ok(Math.abs(stop - expected) < 0.001, "quadratic ease-in-out at " + t);
  }
});

test("motion: what arrives lets go of its last frame, so glass inside it keeps its blur", () => {
  // A finished animation that still holds its end (fill both or forwards) keeps the element
  // a backdrop root, as if it were still fading, so a blur behind anything inside it is lost:
  // a tooltip over a chart in a page that faded in showed the chart's lines through it.
  // What arrives ends on the element's own style, so it needs to hold nothing.
  const sheets = {
    console: readFileSync(new URL("./styles.css", import.meta.url), "utf8"),
    shared: readFileSync(
      new URL("../../../packages/renderweb/src/theme.css", import.meta.url),
      "utf8",
    ),
  };
  for (const [sheet, css] of Object.entries(sheets)) {
    const arrives = new Set(
      [...css.matchAll(/@keyframes ([a-z-]+) \{((?:[^{}]|\{[^{}]*\})*)\}/g)]
        .filter(([, , body = ""]) => {
          const stops = [...body.matchAll(/([^{}]+)\{/g)].flatMap((m) =>
            (m[1] ?? "").split(",").map((stop) => stop.trim()),
          );
          return stops.every((stop) => stop === "from" || stop === "0%");
        })
        .map(([, name]) => name),
    );
    assert.ok(arrives.size >= 4, `${sheet}: the keyframes for what arrives were found`);
    const uses = [...css.matchAll(/animation:\s*([^;]+);/g)].map((m) =>
      (m[1] ?? "").trim().split(/\s+/),
    );
    const arriving = uses.filter((words) => words.some((w) => arrives.has(w)));
    assert.ok(arriving.length >= 4, `${sheet}: the animations that arrive were found`);
    for (const words of arriving) {
      assert.ok(
        !words.includes("both") && !words.includes("forwards"),
        `${sheet}: ${words.join(" ")} holds its last frame`,
      );
    }
  }
});

test("motion: a copy control keeps its label, and its confirmation is a live region beside it", () => {
  const out = html(<CopyAs item={{ kind: "answer", run: runOf({}) }} />);
  assert.match(out, />Copy as</);
  assert.doesNotMatch(
    out,
    />Copied</,
    "nothing reads Copied until something is copied, and then it is a note, not the label",
  );
  assert.match(out, /role="status"[^>]*aria-live="polite"/);
  const item = html(<RunItem run={runOf({})} />);
  assert.match(item, />Done</);
  assert.match(item, /role="status"[^>]*aria-live="polite"/);
});

test("motion: loading lists are skeletons that still say Loading to a screen reader", () => {
  const out = html(
    <StoredList files={[]} selected={null} state="loading" narrowed={false} onSelect={() => {}} />,
  );
  assert.match(out, /data-testid="skeleton"/);
  assert.match(out, /role="status"/);
  assert.match(out, /class="sr-only">Loading</);
  assert.ok((out.match(/aui-skeleton/g)?.length ?? 0) >= 3);
});

test("an answer has exactly one copy control: humagen's button, which copies at once", () => {
  const run = runOf({ answer: "2.4 could not be tagged." });
  const turn = {
    ...emptyTurn(run.id, { name: run.agent }),
    status: "done" as const,
    text: "2.4 could not be tagged.",
  };
  for (const withSlot of [true, false]) {
    const out = html(
      <WebSurface onAction={() => {}}>
        <AgentMessage turn={turn} itemActions={withSlot ? itemActions(run) : undefined} />
      </WebSurface>,
    );
    assert.equal(out.match(/aria-label="Copy answer"/g)?.length, 1, "one button, no menu");
    assert.doesNotMatch(out, /data-testid="item-copy"/);
    assert.doesNotMatch(out, /aria-haspopup="listbox"/);
  }
});

test("a stopped run is over, is not a failure, and says why when the platform does", () => {
  const stopped = runOf({ status: "stopped", cause: "Stopped by Ada" });
  assert.equal(isEnded(stopped), true);
  assert.equal(isEnded(runOf({ status: "running" })), false);
  assert.deepEqual(statusOf(stopped), { word: "Stopped", state: "idle" });
  const item = html(<RunItem run={stopped} />);
  assert.match(item, /data-state="idle"/);
  assert.match(item, />Stopped</);
  assert.match(item, /1m 00s/, "it has a duration, because it ended");
  const md = runMarkdown(stopped, { runs: [stopped], spans: [] });
  assert.match(md, /- Status: Stopped/);
  assert.match(md, /\*\*Stopped\*\*\n\nStopped by Ada/);
  assert.doesNotMatch(md, /\*\*Failed\*\*/);
});

const panel = (
  data: Parameters<typeof LimitsPanel>[0]["data"],
  over: Partial<Parameters<typeof LimitsPanel>[0]> = {},
) => html(<LimitsPanel data={data} onAnalytics={() => {}} onRaise={() => {}} {...over} />);

test("limits: the fullest limit is the one that binds, and each scope has its words", () => {
  const b = binding(sessionBound().limits);
  assert.ok(b);
  assert.deepEqual([b.scope.kind, b.measure], ["session", "spend"]);
  assert.equal(binding([]), null);
  assert.equal(scopeWords({ kind: "session" }), "Session limit");
  assert.equal(scopeWords({ kind: "run", name: "lead" }), "From lead");
  assert.equal(scopeWords({ kind: "project", name: "Launch" }), "Project Launch");
  assert.equal(scopeWords({ kind: "agent", name: "oncall" }), "Agent oncall");
  assert.equal(scopeWords({ kind: "tenant" }), "Workspace limit");
  assert.equal(bindingWords(b), "Session limit: $2.25 of $3.00, 75%");
  assert.equal(amount("runs", 1), "1 run");
  assert.equal(amount("concurrent", 4), "4 at once");
  assert.equal(amount("tokens", 18_400), "18.4k tokens");
  assert.equal(amount("storage", 1536), "1.5 KB");
});

test("limits: usage by agent and by run, largest first, and one run's share of it", () => {
  const { by_run } = sessionBound();
  assert.deepEqual(
    byAgent(by_run, "spend").map((a) => [a.agent, a.runs]),
    [
      ["releaser", 1],
      ["lead", 2],
      ["oncall", 1],
      ["helper", 1],
    ],
  );
  assert.equal(byAgent(by_run, "spend")[1]?.used, 670_000);
  assert.deepEqual(
    byRun(by_run, "spend").map((r) => r.run),
    ["r2a", "r2", "r2b", "r3", "r2a1"],
  );
  assert.deepEqual(byAgent(by_run, "storage"), [], "a measure nothing used has no rows");
  assert.deepEqual(
    forRun(sessionBound(), "r2a").by_run.map((r) => r.run),
    ["r2a", "r2a1"],
    "a run and the runs under it",
  );
});

test("LimitsPanel: a session limit binds, and says so", () => {
  const out = panel(sessionBound());
  assert.equal(attr(out, "data-binding"), "session:spend");
  assert.equal(out.match(/data-testid="limit-row"/g)?.length, 3);
  assert.ok(
    out.indexOf('data-measure="spend"') < out.indexOf('data-measure="concurrent"'),
    "fullest first",
  );
  assert.match(out, /Session limit, spend/);
  assert.match(out, /Project Launch, runs/);
  assert.match(out, /Workspace limit, runs at once/);
  assert.match(out, /\$2\.25 of \$3\.00, 75%\. Under limit\./);
  assert.match(
    out,
    /Session limit on spend is the fullest, so it is the one that stops things first\./,
  );
  assert.match(out, /data-testid="limits-raise"/, "this reader may raise it");
  assert.match(out, />Raise Limit</);
});

test("LimitsPanel: where the usage went, by agent then by run", () => {
  const out = panel(sessionBound());
  assert.match(out, /Where the spend went/);
  assert.equal(out.match(/data-testid="limits-agent"/g)?.length, 4);
  assert.ok(out.indexOf(">releaser<") < out.indexOf(">oncall<"), "largest first");
  assert.match(out, /\$1\.10/);
  assert.match(out, /By run \(5\)/);
  assert.match(out, /Attached, failed/);
  assert.match(out, /Delegated, done/);
  assert.match(out, />Open in Analytics</);
  assert.doesNotMatch(panel(sessionBound(), { onAnalytics: undefined }), />Open in Analytics</);
});

test("LimitsPanel: a child with no limit of its own shows its parent's", () => {
  const out = panel(parentBound());
  assert.equal(attr(out, "data-binding"), "run:spend");
  assert.match(out, /From lead, spend/);
  assert.match(out, /\$1\.28 of \$1\.50, 85%\. Near limit\./);
  assert.doesNotMatch(out, /limits-raise/, "there is no session limit here to raise");
  assert.equal(out.match(/data-testid="limits-agent"/g)?.length, 2);
});

test("LimitsPanel: with no limits it says so, shows no meter, and still shows what ran", () => {
  const out = panel(unlimited());
  assert.equal(attr(out, "data-binding"), "none");
  assert.match(out, /Nothing limits this\./);
  assert.doesNotMatch(out, /role="meter"/, "never an empty meter");
  assert.match(out, /Where the runs went/);
  const bare = panel({ limits: [], by_run: [] });
  assert.doesNotMatch(bare, /Where the/);
});

test("LimitsPanel: over the limit is said in words, and who can raise it when this reader cannot", () => {
  const out = panel(overLimit());
  assert.match(out, /data-usage="over"/);
  assert.match(out, /Over by \$0\.60/);
  assert.match(out, /data-testid="limits-raise-by"/);
  assert.match(out, /An admin can raise the session limit\./);
  assert.doesNotMatch(out, />Raise Limit</);
});

test("SessionGauge: the bottom edge follows the binding limit, and without one it is the turn's budget as before", () => {
  const bound = html(<SessionGauge limits={sessionBound()} />);
  assert.equal(attr(bound, "data-binding"), "session:spend");
  assert.match(bound, /Budget: Session limit: \$2\.25 of \$3\.00, 75%/);
  const child = html(<SessionGauge limits={parentBound()} />);
  assert.match(child, /From lead: \$1\.28 of \$1\.50, 85%/);
  const none = html(<SessionGauge limits={unlimited()} />);
  assert.equal(attr(none, "data-binding"), "none");
  assert.match(none, /The latest turn holds no budget\./);
  const plain = html(<SessionGauge budget={{ used: 500_000, limit: 2_000_000 }} />);
  assert.match(plain, /\$0\.50 of \$2\.00 spent or handed to calls, 25%/);
});

test("every custom property the console reads is one it defines", () => {
  const dir = new URL("./", import.meta.url);
  const css = ["./styles.css", "../../../packages/renderweb/src/foundation.css"]
    .map((file) => readFileSync(new URL(file, dir), "utf8"))
    .join("\n");
  const sources = readdirSync(dir).filter((f) => /\.(tsx|ts)$/.test(f) && !f.includes(".test."));
  const code = sources.map((f) => readFileSync(new URL(f, dir), "utf8")).join("\n");
  // Defined in the stylesheet, or set inline on an element as a custom property.
  const defined = new Set(
    [
      ...css.matchAll(/(--[a-z][a-z0-9-]*)\s*:/g),
      ...code.matchAll(/"(--[a-z][a-z0-9-]*)"\s*:/g),
    ].map((m) => m[1]),
  );
  const read = new Set(
    [
      ...code.matchAll(/var\((--[a-z][a-z0-9-]*)/g),
      ...css.matchAll(/var\((--[a-z][a-z0-9-]*)/g),
    ].map((m) => m[1]),
  );
  // humagen owns these: its theme defines the --aui-* tokens and Tailwind the --tw-* ones.
  const missing = [...read].filter(
    (name) =>
      name && !defined.has(name) && !/^--(aui|tw|color|radius|text|font|shadow)-/.test(name),
  );
  assert.deepEqual(missing, [], "read but never defined");
  assert.doesNotMatch(code, /\boap-/, "the old prefix is gone");
});

test("a page's actions shrink to its column and wrap there, so none runs off a phone's edge", () => {
  const actions = (
    <>
      <button type="button">Mute Project</button>
      <button type="button">New Task</button>
    </>
  );
  // The wrapper's classes, for the page header and for a section of the page.
  const wrapper = (markup: string) =>
    markup.match(/<div class="([^"]*)"><button type="button">Mute Project/)?.[1] ?? "";
  for (const markup of [
    html(
      <Page title="Globex" actions={actions}>
        {null}
      </Page>,
    ),
    html(
      <Section title="Scheduled" actions={actions}>
        {null}
      </Section>,
    ),
  ]) {
    const classes = wrapper(markup).split(/\s+/);
    assert.ok(classes.includes("flex-wrap"), "they wrap onto another line");
    assert.ok(
      classes.includes("min-w-0") && classes.includes("max-w-full"),
      "they may be narrower than all of them in a row",
    );
    assert.ok(!classes.includes("shrink-0"), "a wrapper that may not shrink never wraps");
  }
});

test("a page's header shows two actions as buttons, and with more, one primary and a More menu", () => {
  const noop = () => {};
  const two = html(
    <PageActions
      primary={{ label: "Run Now", onSelect: noop }}
      actions={[{ label: "Edit", onSelect: noop }]}
    />,
  );
  assert.match(two, />Edit<\/button>/);
  assert.doesNotMatch(two, /aria-haspopup="menu"/);
  const many = html(
    <PageActions
      primary={{ label: "Run Now", onSelect: noop }}
      actions={[
        { label: "Edit", onSelect: noop },
        { label: "Delete", destructive: true, onSelect: noop },
      ]}
    />,
  );
  assert.match(many, /aria-haspopup="menu"[^>]*aria-label="More"/);
  // The three-dot control comes after the primary action.
  assert.ok(many.indexOf(">Run Now</button>") < many.indexOf('aria-haspopup="menu"'));
  assert.doesNotMatch(many, />Edit<\/button>|>Delete<\/button>/);
  assert.match(many, />Run Now<\/button>/);
});

test("a button's label stays on one line, as tall as the button", () => {
  for (const style of [button, primary]) assert.match(style, /\bwhitespace-nowrap\b/);
});

test("what floats above the page is opaque, so nothing under a menu shows through its rows", () => {
  const css = readFileSync(new URL("./styles.css", import.meta.url), "utf8");
  // Each rule's selector, without the comment before it.
  const rules = [...css.matchAll(/([^{}]+)\{([^{}]*)\}/g)]
    .map(
      ([, selector = "", body = ""]) => [selector.split("*/").at(-1)?.trim() ?? "", body] as const,
    )
    .filter(([selector]) => /\.humagen-glass-pop\b/.test(selector));
  assert.ok(rules.length > 0, "the floating surface was found");
  const own = rules.find(([selector]) => selector === ".humagen-glass-pop")?.[1] ?? "";
  assert.match(
    own,
    /background:\s*var\(--aui-pop\)/,
    "the theme's popover surface, which is opaque",
  );
  for (const [selector, body] of rules) {
    assert.doesNotMatch(body, /backdrop-filter/, `no blur is relied on in ${selector}`);
    assert.doesNotMatch(
      body,
      /background:[^;]*\/\s*\d+%/,
      `no see-through background in ${selector}`,
    );
  }
  assert.doesNotMatch(css, /--humagen-glass-strong/, "the see-through surface is gone");
});

test("agents shown together are told apart by color: humagen's own and the seeded agents each take a hue of their own", () => {
  const builtin = ["humagen-analyst", "humagen", "humagen-writer"];
  const seeded = ["helper", "lead", "intake", "triage"];
  const hues = [...builtin, ...seeded].map(hueOf);
  assert.equal(new Set(hues).size, hues.length, JSON.stringify(hues));
  // Every hue is one of twelve, 30 degrees apart.
  for (const h of hues) assert.equal(h % (360 / AGENT_HUES), 0, String(h));
  // humagen's own agents sit side by side as Home's suggestions, so they are far apart.
  const apart = (a: number, b: number) => Math.min(Math.abs(a - b), 360 - Math.abs(a - b));
  for (const [i, a] of builtin.entries())
    for (const b of builtin.slice(i + 1))
      assert.ok(apart(hueOf(a), hueOf(b)) >= 90, `${a} and ${b}`);
  // A name keeps its hue.
  assert.equal(hueOf("helper"), hueOf("helper"));
});

test("server hue reservations color marks, tints and strokes consistently", () => {
  assert.doesNotMatch(html(<AgentMark name="never-loaded" />), /aui-orb|--aui-accent-h/);
  setAgentHues({ custom: 15, second: 45 });
  try {
    assert.match(html(<AgentMark name="custom" />), /--aui-accent-h:15/);
    assert.match(html(<AgentTint name="custom">Content</AgentTint>), /--aui-accent-h:15/);
    assert.equal(hueOf("custom"), 15);
    assert.equal(hueOf("second"), 45);
    assert.notEqual(hueOf("custom"), hueOf("second"));
    setAgentHues({ custom: 15, second: 45, third: 75 });
    assert.equal(hueOf("custom"), 15);
  } finally {
    setAgentHues({ custom: hueOf("custom"), second: hueOf("second") });
  }
});

test("operation notices use canonical links on every mailbox host", () => {
  for (const kind of ["assignment", "handoff"] as const) {
    const id = "review/a b";
    const message = fromServer({
      id: `notice-${kind}`,
      kind: "operation",
      subject: "Work needs review",
      from: { kind: "agent", name: "oncall" },
      at: "2026-10-25T12:00:00Z",
      updated_at: "2026-10-25T12:00:00Z",
      severity: "warning",
      state: "open",
      unread: true,
      source: { agent: "oncall" },
      parts: [
        {
          id: "p1",
          type: "operation",
          state: "open",
          actions: ["acknowledge"],
          operation: { kind, id, reason: "Review this work" },
        },
      ],
    });
    const out = mailbox(message.id, [message]);
    const route = kind === "assignment" ? "/assignments/" : "/agent-network/handoffs/";
    assert.ok(
      out.includes(`href="${route}${encodeURIComponent(id)}"`),
      `${kind} must navigate without an inbox mutation dispatcher`,
    );
  }
});

test("credential failures give an actionable answer without exposing debug references or configuration paths", () => {
  const turn: Turn = {
    ...emptyTurn("r-credential", { name: "helper" }),
    status: "failed",
    failure: {
      kind: "internal",
      message:
        "durable: max attempts: resolve op://Private/provider/api_key: credential unavailable",
      reference: "r-credential",
    },
  };
  const markup = html(
    <WebSurface>
      <AgentMessage turn={turn} />
    </WebSurface>,
  );
  assert.match(markup, /The model credential is unavailable/);
  assert.doesNotMatch(markup, /Reference: r-credential/);
  assert.doesNotMatch(markup, /op:\/\/|max attempts|Private\/provider/);
});

test("Involved: the first three agents by mark and name, then how many more, every name in the label", () => {
  const out = html(<Involved agents={["lead", "researcher", "writer", "helper", "oncall"]} />);
  assert.match(out, /aria-label="Agents involved: lead, researcher, writer, helper, oncall"/);
  assert.match(out, />lead</);
  assert.match(out, />writer</);
  assert.doesNotMatch(out, />helper</);
  assert.match(out, />\+2</);
  assert.doesNotMatch(html(<Involved agents={["lead"]} />), /\+\d/);
});

test("an agent's initials use two word initials or the first two letters of one word", () => {
  assert.equal(agentInitials("lead"), "LE");
  assert.equal(agentInitials("helper"), "HE");
  assert.equal(agentInitials("humagen-analyst"), "HA");
  assert.equal(agentInitials("code-reviewer"), "CR");
  assert.equal(agentInitials("dataAnalyst"), "DA");
  assert.equal(agentInitials("research_writer"), "RW");
  assert.equal(agentInitials("--"), "A");
});

test("a run held at a limit reads in the mailbox as a grant or a stop, with the limit, for whoever may decide", () => {
  const held = (actions: string[]) =>
    fromServer({
      id: "m-budget",
      kind: "approval",
      subject: "lead is held at the spend limit of the workspace",
      from: { kind: "system", name: "Limits" },
      at: "2026-10-30T00:00:00Z",
      updated_at: "2026-10-30T00:00:00Z",
      severity: "warning",
      state: "open",
      unread: true,
      source: { run: "r1" },
      parts: [
        {
          id: "p1",
          type: "approval",
          state: "open",
          actions,
          question: {
            run: "r1",
            id: "q-b",
            kind: "budget",
            prompt:
              "lead is held: the workspace has reached its limit of spend a day. Grant this run $10.00 more, or stop it.",
            default: "deny",
            budget: {
              scope_kind: "tenant",
              limit: "spend",
              period: "day",
              version: 1,
              used: 9_000_000,
              max: 5_000_000,
              grant: 10_000_000,
            },
          },
        },
      ],
    } as unknown as Parameters<typeof fromServer>[0]);
  const view = (m: PlatformMessage) =>
    html(
      <MailboxView
        messages={[m]}
        selectedId={m.id}
        onSelect={() => {}}
        onAction={() => {}}
        onOpen={() => {}}
        viewer="Ada"
      />,
    );

  const billing = view(held(["approve", "deny"]));
  assert.match(billing, />Grant \$10\.00</);
  assert.match(billing, />Stop Run</);
  assert.match(billing, /\$5\.00 \(the workspace\)/);
  assert.match(billing, /\$9\.00/);
  assert.doesNotMatch(
    billing,
    />Ask</,
    "a hold is granted or stopped, not discussed with an agent",
  );

  const other = view(held([]));
  assert.doesNotMatch(other, />Grant /, "a reader without billing:write is offered no grant");
  assert.doesNotMatch(other, />Stop Run</);
});

test("under a hub's tabs, a page whose title repeats the open tab says it once", async () => {
  const { PageChrome, Page } = await import("./ui.tsx");
  const hub = renderToStaticMarkup(
    <PageChrome.Provider value={{ hubLabel: "Agents" }}>
      <Page title="Agents">body</Page>
    </PageChrome.Provider>,
  );
  assert.match(hub, /<h1 class="sr-only">Agents<\/h1>/);
  // A page inside the hub with its own name keeps its visible title.
  const detail = renderToStaticMarkup(
    <PageChrome.Provider value={{ hubLabel: "Agents" }}>
      <Page title="lead">body</Page>
    </PageChrome.Provider>,
  );
  assert.doesNotMatch(detail, /class="sr-only">lead/);
  assert.match(detail, />lead<\/h1>/);
});
