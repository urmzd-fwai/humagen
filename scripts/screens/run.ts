/**
 * Captures canonical console sessions at five responsive widths and fails
 * when one breaks the layout checks in checks.ts. SCREENS_SUITE=legacy retains
 * the historical screen/showcase fixtures for their older interfaces.
 *
 * It starts humagen on a free loopback port with the development sign-in, a
 * local OpenAI-compatible model fixture (there is no offline model), declared
 * as screens-native and as anthropic, which the platform's agents name first,
 * the example agents on it and state in memory, adds a little
 * more through the API (announcements, a failed run whose alert waits in the
 * inbox, a schedule), and serves the built console from apps/console/dist. Run it
 * with `make screens`, which builds both first.
 *
 * Settings, all optional: HUMAGEN_BIN (the humagen binary), HUMAGEN_WEB (the built
 * console), SCREENS_OUT (where screenshots go, .screens at the root),
 * CHROMIUM (a Chromium or Chrome to use instead of the first one found),
 * SCREENS_ONLY (a comma-separated list of screen names), SCREENS_SHOWCASE=1
 * (also write the legacy showcase images to SCREENS_OUT/showcase, and the ui-approval.png
 * upload fixture to showcase/, using the gallery fixtures
 * for primitives and approval; requires all screens). SCREENS_VIEWPORTS can
 * override sizes with comma-separated WIDTHxHEIGHT values; SCREENS_COLOR_SCHEME
 * accepts light (default) or dark for explicit responsive/theme acceptance.
 * SCREENS_SHOWCASE_ONLY=1 exports from an existing complete passing legacy report.
 * SCREENS_REVIEW_BASELINE starts two isolated seeded consoles for Storybook.
 * Canonical runs write incremental reports plus metadata identifying the tested SHA;
 * only metadata.complete=true represents the entire requested width/state set.
 */

import assert from "node:assert/strict";
import { type ChildProcess, execFileSync, spawn } from "node:child_process";
import {
  copyFileSync,
  existsSync,
  mkdirSync,
  mkdtempSync,
  readdirSync,
  readFileSync,
  rmSync,
  writeFileSync,
} from "node:fs";
import { createServer } from "node:net";
import { tmpdir } from "node:os";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { type Browser, chromium, type Page } from "playwright-core";
import { defaultCopy } from "../../packages/components/src/copy.ts";
import { automationScreens } from "./automations.ts";
import { collect, DESKTOP, judge, PHONE, type Problem, type Rules } from "./checks.ts";
import { revealConversationControls } from "./conversation-controls.ts";
import { conversationDeletions } from "./deletions.ts";
import { emailScreens, notificationEmailFixture } from "./email.ts";
import { ideScreens } from "./ide.ts";
import { libraryScreens } from "./library.ts";
import { startNativeModel } from "./native.ts";
import { usageScreens } from "./observability.ts";
import { screenOutput } from "./output.ts";
import { replayScreens } from "./replay.ts";
import { reviewScreens } from "./review.ts";
import { seedDecisionFixtures, seedSessionFixtures } from "./session-fixtures.ts";
import { sessionScreens } from "./sessions.ts";
import { sidebarParticipants } from "./sidebar-participants.ts";
import { sidebarScroll } from "./sidebar-scroll.ts";
import { composerChrome, sidebarViews, wavePreview } from "./sidebar-views.ts";
import { handheld, type Viewport, viewports } from "./viewports.ts";
import { workspaceScreens } from "./workspace.ts";

const here = dirname(fileURLToPath(import.meta.url));
const repo = resolve(here, "../..");
const bin = resolve(process.env.HUMAGEN_BIN ?? join(repo, "bin/humagenctl"));
const web = resolve(process.env.HUMAGEN_WEB ?? join(repo, "apps/console/dist"));
const out = screenOutput(repo, process.env.SCREENS_OUT);
const showcaseOnly = process.env.SCREENS_SHOWCASE_ONLY === "1";
const showcase = process.env.SCREENS_SHOWCASE === "1" || showcaseOnly;
const only = (process.env.SCREENS_ONLY ?? "").split(",").filter(Boolean);

const suite = process.env.SCREENS_SUITE ?? (showcase ? "legacy" : "sessions");
assert.ok(suite === "sessions" || suite === "legacy", "SCREENS_SUITE must be sessions or legacy");
const legacyViewports: Viewport[] = [
  { name: "phone", width: 390, height: 844, rules: PHONE },
  { name: "desktop", width: 1280, height: 800, rules: DESKTOP },
];
let expectedScreens: string[] = [];
const sourceSHA =
  process.env.GITHUB_SHA ??
  execFileSync("git", ["rev-parse", "HEAD"], { cwd: repo, encoding: "utf8" }).trim();
const colorScheme: "light" | "dark" = (() => {
  const value = process.env.SCREENS_COLOR_SCHEME ?? "light";
  if (value !== "light" && value !== "dark")
    throw new Error("SCREENS_COLOR_SCHEME must be light or dark");
  return value;
})();
const VIEWPORTS = process.env.SCREENS_VIEWPORTS
  ? viewports(process.env.SCREENS_VIEWPORTS)
  : suite === "legacy"
    ? legacyViewports
    : viewports();

/**
 * SCREENS_SAFE_AREA="top,bottom" (59,34 is an iPhone with a Dynamic Island)
 * captures a phone as the installed app sees it: the page runs under the
 * status bar and the home indicator, and both are drawn over the capture, so
 * anything of the page under either shows.
 */
const safeArea = (() => {
  const value = process.env.SCREENS_SAFE_AREA;
  if (!value) return null;
  const [top, bottom] = value.split(",").map(Number);
  assert.ok(
    Number.isFinite(top) && Number.isFinite(bottom),
    "SCREENS_SAFE_AREA must be top,bottom",
  );
  return { top: top ?? 0, bottom: bottom ?? 0 };
})();

async function installedPhone(page: Page, insets: { top: number; bottom: number }) {
  const cdp = await page.context().newCDPSession(page);
  await cdp.send(
    "Emulation.setSafeAreaInsetsOverride" as never,
    {
      insets: { top: insets.top, bottom: insets.bottom, left: 0, right: 0 },
    } as never,
  );
  await page.addInitScript((i) => {
    const draw = () => {
      if (document.getElementById("screens-device")) return;
      const el = document.createElement("div");
      el.id = "screens-device";
      el.setAttribute("aria-hidden", "true");
      el.style.cssText = "position:fixed;inset:0;z-index:2147483647;pointer-events:none";
      el.innerHTML =
        `<div style="position:absolute;top:0;left:0;right:0;height:${i.top}px;outline:1px dashed #f0f;outline-offset:-1px">` +
        `<div style="position:absolute;top:11px;left:50%;width:124px;height:36px;margin-left:-62px;border-radius:18px;background:#000"></div>` +
        `<div style="position:absolute;top:20px;left:34px;font:600 16px -apple-system,system-ui;mix-blend-mode:difference;color:#fff">9:41</div>` +
        `<div style="position:absolute;top:22px;right:30px;width:64px;height:13px;border-radius:4px;background:#fff;mix-blend-mode:difference"></div></div>` +
        `<div style="position:absolute;bottom:0;left:0;right:0;height:${i.bottom}px;outline:1px dashed #f0f;outline-offset:-1px">` +
        `<div style="position:absolute;bottom:8px;left:50%;width:134px;height:5px;margin-left:-67px;border-radius:3px;background:#fff;mix-blend-mode:difference"></div></div>`;
      document.documentElement.append(el);
    };
    document.addEventListener("DOMContentLoaded", draw);
    new MutationObserver(draw).observe(document, { childList: true, subtree: false });
  }, insets);
}

interface Screen {
  name: string;
  path: string;
  /** What a person does on the page before it is captured, such as opening a menu. */
  act?: (page: Page) => Promise<void>;
  /** A surface such as an open navigation drawer has its own spacing checks. */
  rules?: Rules;
  /** Release a fixture held open for capture before moving to the next screen. */
  after?: () => Promise<void>;
}

interface Ids {
  task: string;
  artifact: string;
  schedule: string;
  /** Conversations the chat states open: a private one answered, a shared one, and one its selected agents answered. */
  privateChat: string;
  forkChat: string;
  sharedChat: string;
  routedChat: string;
  nativeThread: string;
  nativeArtifact: string;
  /** A conversation whose one turn has words, runs of tool calls and a file written twice, in order. */
  timelineThread: string;
}

/** Opens a page's More menu. */
const more = (page: Page) =>
  page
    .getByRole("main")
    .getByRole("button", { name: "More", exact: true })
    .click({ timeout: 5_000 });

/** The chat bar's textarea. */
const bar = (page: Page) => page.locator("form[aria-label='Message'] textarea");
const plus = (page: Page) => page.getByRole("button", { name: defaultCopy.chat.plus, exact: true });
const settingsMenu = (page: Page) =>
  page.getByRole("dialog", { name: defaultCopy.chat.menu, exact: true });

/** Open an installed-app form without sending credentials to an external service. */
async function connectSystem(page: Page, surface: "slack" | "github" = "slack"): Promise<void> {
  await page.getByRole("button", { name: "Connect a System", exact: true }).click();
  await page.getByRole("combobox", { name: "System", exact: true }).selectOption(surface);
  await page.getByLabel(/^Connection ID/).fill("screens-client");
  await page.getByLabel("Name", { exact: true }).fill("Screen capture connection");
  if (surface === "slack") await page.getByLabel("Slack team ID", { exact: true }).fill("T0123ABC");
  else await page.getByLabel(/^GitHub accounts/).fill("acme");
}

/** These fixture values never reach a real connector. */
async function submitConnection(page: Page): Promise<void> {
  await page.getByLabel("Token", { exact: true }).fill("screen-test-token");
  await page.getByLabel("Signing secret", { exact: true }).fill("screen-test-signing");
  await page.getByRole("button", { name: "Connect", exact: true }).click();
}

/**
 * Checks two agents: on Home in the settings menu's Agents, in a
 * conversation or a channel in the + menu.
 */
async function twoAgents(page: Page): Promise<void> {
  await plus(page).click();
  const menu = page.getByRole("dialog", { name: "Add to this conversation" });
  await menu.getByRole("button", { name: /^Agents\b/ }).click();
  await menu.getByRole("checkbox", { name: /^helper/ }).click();
  await menu.getByRole("checkbox", { name: /^lead/ }).click();
}

/**
 * The + menu's agents are mentions in the box, never chips beside the
 * project, and nothing chooses how they are routed.
 */
async function mentioned(page: Page, text: string): Promise<void> {
  await page.waitForFunction(
    (expected) =>
      document.querySelector<HTMLTextAreaElement>('form[aria-label="Message"] textarea')?.value ===
      expected,
    text,
  );
  assert.equal(await page.getByRole("button", { name: /^Remove (helper|lead)$/ }).count(), 0);
  assert.equal(await page.getByRole("button", { name: /^(Each Decides|All of Them)$/ }).count(), 0);
}

/**
 * The chat's states, each a page and what a person does on it: completion
 * open after @, the / command menu, the + menu with two agents checked, the box
 * with their mentions, a private conversation answered, its Share
 * dialog, a shared conversation, and answers its selected agents were
 * routed to.
 */
/**
 * Opens Context from the header or its compact menu.
 */
async function openContext(page: Page): Promise<void> {
  await revealConversationControls(page);
  await page.getByRole("button", { name: defaultCopy.conversation.context, exact: true }).click();
}

function chats(ids: Ids, call: ReturnType<typeof api>): Screen[] {
  return [
    {
      name: "conversation-message-actions",
      path: `/conversations/${ids.privateChat}`,
      act: async (page) => {
        const human = page.getByRole("article", { name: /^Message from / }).first();
        const agent = page.getByRole("article", { name: "Helper message", exact: true }).first();
        for (const message of [human, agent]) {
          // Every message shows its actions; there is no Reply among them.
          const actions = message.getByRole("toolbar", { name: "Message actions" });
          await actions.getByRole("button", { name: /^Copy (message|answer)/ }).waitFor();
          assert.equal(
            await actions.getByRole("button", { name: "Reply", exact: true }).count(),
            0,
          );
          assert.equal(await message.getByRole("toolbar", { name: "Message actions" }).count(), 1);
          const fork = actions.getByRole("button", {
            name: defaultCopy.forking.fromHere,
            exact: true,
          });
          await fork.waitFor();
          const sizing = await fork.evaluate((button) => {
            const icon = button.querySelector("svg")?.getBoundingClientRect();
            const box = button.getBoundingClientRect();
            return {
              width: box.width,
              height: box.height,
              minTarget: matchMedia("(pointer: coarse)").matches ? 44 : 28,
              icon: icon?.width ?? 0,
              text: button.textContent?.trim() ?? "",
              title: button.getAttribute("title") ?? "",
            };
          });
          assert.equal(sizing.text, "", "Message actions are icon-only");
          assert.equal(
            sizing.title,
            defaultCopy.forking.fromHere,
            "An icon-only action names itself on hover",
          );
          assert.ok(
            sizing.height >= sizing.minTarget && sizing.width >= sizing.minTarget,
            "Icon-only actions keep comfortable targets",
          );
          assert.equal(sizing.icon, 14, "Message action glyphs share one size");
        }
        await agent.getByRole("button", { name: /^Copy answer/ }).focus();
      },
    },
    {
      // The Not helpful flow: the rating, then a prompt with quick reasons
      // (FEEDBACK_REASONS) and an optional comment, left open for capture.
      name: "conversation-feedback-reasons",
      path: `/conversations/${ids.privateChat}`,
      act: async (page) => {
        const agent = page.getByRole("article", { name: "Helper message", exact: true }).first();
        // An earlier message shows its actions once tapped or hovered (theme.css).
        await agent.click({ position: { x: 4, y: 4 } });
        const rating = agent.getByRole("group", { name: "Rate this answer" });
        const down = rating.getByRole("button", { name: "Not helpful", exact: true });
        await down.waitFor();
        // The rating is stored, so an earlier viewport left it selected:
        // take it back first so the click asks again.
        if ((await down.getAttribute("aria-pressed")) === "true") {
          await down.click();
          await page.waitForFunction(
            (el) => el?.getAttribute("aria-pressed") === "false",
            await down.elementHandle(),
          );
        }
        await down.click();
        const prompt = page.getByRole("dialog", { name: "What went wrong?", exact: true });
        await prompt.waitFor();
        const reasons = prompt.locator("button[aria-pressed]");
        assert.deepEqual(await reasons.allTextContents(), [
          "Wrong",
          "Incomplete",
          "Too slow",
          "Other",
        ]);
        const incomplete = prompt.getByRole("button", { name: "Incomplete", exact: true });
        await incomplete.click();
        assert.equal(await incomplete.getAttribute("aria-pressed"), "true");
        await prompt.getByRole("textbox").fill("It skipped the owner for each step.");
        const box = await prompt.boundingBox();
        assert.ok(
          box && box.x >= 0 && box.x + box.width <= (page.viewportSize()?.width ?? 0),
          "The feedback prompt must stay in the viewport",
        );
      },
    },
    {
      name: "conversation-agent-time",
      path: `/conversations/${ids.privateChat}`,
      act: async (page) => {
        const message = page.getByRole("article", { name: "Helper message", exact: true }).first();
        await message.getByRole("button", { name: /^Posted / }).click();
        const tooltip = message.getByRole("tooltip");
        await tooltip.waitFor();
        const box = await tooltip.boundingBox();
        assert.ok(
          box && box.x >= 0 && box.x + box.width <= (page.viewportSize()?.width ?? 0),
          "Agent timestamp must stay in the viewport",
        );
      },
    },
    {
      name: "conversation-native-deliverable",
      path: `/conversations/${ids.nativeThread}`,
      act: async (page) => {
        await bar(page).fill("Keep my unsent draft.");
        await page
          .getByRole("button", { name: "Open native-launch.pptx", exact: true })
          .first()
          .click();
        await page
          .getByRole("button", { name: "Slide 2: Owner and next action", exact: true })
          .click();
        await page.locator("summary").filter({ hasText: "Speaker notes" }).click();
        await page.getByText("https://example.test/launch-owner", { exact: true }).waitFor();
        const original = page.waitForEvent("download");
        await page.getByRole("link", { name: "Download Original", exact: true }).click();
        const office = await original;
        const officePath = await office.path();
        assert.ok(officePath);
        assert.equal(office.suggestedFilename(), "native-launch.pptx");
        assert.equal(readFileSync(officePath).subarray(0, 2).toString(), "PK");
        const exported = page.waitForEvent("download");
        await page.getByRole("button", { name: "Download PDF", exact: true }).click();
        const pdf = await exported;
        const pdfPath = await pdf.path();
        assert.ok(pdfPath);
        assert.equal(pdf.suggestedFilename(), "native-launch.pdf");
        assert.equal(readFileSync(pdfPath).subarray(0, 5).toString(), "%PDF-");
        await page.getByRole("button", { name: "Present", exact: true }).click();
        await page
          .getByRole("dialog", {
            name: defaultCopy.conversation.artifactPresentation("native-launch.pptx"),
            exact: true,
          })
          .waitFor();
        await page.getByRole("button", { name: "Exit Presentation", exact: true }).click();
        await page.getByRole("button", { name: "Request Changes", exact: true }).click();
        await page.waitForFunction(() =>
          (
            document.querySelector(
              "form[aria-label=Message] textarea",
            ) as HTMLTextAreaElement | null
          )?.value.includes("Requested changes:"),
        );
        const draft = await bar(page).inputValue();
        assert.ok(draft.includes(`artifact:${ids.nativeArtifact}@1`));
        assert.ok(draft.includes("slide 2"));
        assert.ok(draft.includes("Keep my unsent draft."));
      },
    },
    {
      // A turn as a transcript: words, a run of calls as one line, words, a
      // file written as "Updated plan.md +a -b", the answer.
      name: "conversation-timeline",
      path: `/conversations/${ids.timelineThread}`,
      act: async (page) => {
        const message = page.getByRole("article", { name: "Native Writer message", exact: true });
        await message.getByText("The plan now keeps the November 12 date").waitFor();
        const text = (await message.innerText()).replace(/\s+/g, " ");
        const order = [
          "I'll draft the plan",
          "plan.md",
          "The draft is there.",
          "Read 2 files",
          "The owner is missing",
          "Updated plan.md",
          "The plan now keeps",
        ].map((part) => text.indexOf(part));
        assert.ok(
          order.every((i) => i >= 0),
          `every part of the turn shows: ${order} in ${text}`,
        );
        assert.deepEqual(
          [...order].sort((a, b) => a - b),
          order,
          "in the order it happened",
        );
        // Opened, a run lists each call; a call opens to its arguments.
        const run = message.getByTestId("step-group").filter({ hasText: "Read 2 files" });
        await run.getByRole("button", { expanded: false }).first().click();
        await run.getByTestId("tool-row").first().getByRole("button").first().click();
        await run.getByText("Arguments").waitFor();
        // A file written opens in the Workspace at its changes.
        const link = message.getByRole("link", { name: "Open plan.md in the Workspace" }).last();
        const href = await link.getAttribute("href");
        assert.ok(
          href?.endsWith(`/conversations/${ids.timelineThread}/workspace?file=plan.md&tab=changes`),
          String(href),
        );
        // The turn ends with the files it changed, and Review opens them.
        const changes = message.getByTestId("turn-changes");
        await changes.getByText("1 file changed").waitFor();
        assert.equal(await changes.getByTestId("turn-change").count(), 1);
        const review = await changes
          .getByRole("link", { name: defaultCopy.conversation.changes.reviewLabel(1) })
          .getAttribute("href");
        assert.ok(review?.endsWith("workspace?file=plan.md&tab=changes"), String(review));
        await changes.scrollIntoViewIfNeeded();
      },
    },
    {
      name: "conversation-native-revision",
      path: `/conversations/${ids.nativeThread}/deliverables/${ids.nativeArtifact}`,
      act: async (page) => {
        const endpoint = new URL(`/api/artifacts?thread=${ids.nativeThread}`, page.url()).href;
        const sourceVersion = await (
          await page.request.get(new URL(`/api/artifacts/${ids.nativeArtifact}`, page.url()).href)
        ).json();
        const before = await (await page.request.get(endpoint)).json();
        const previous = before.artifacts.find(
          (file: { title: string }) => file.title === "native-launch.pptx",
        );
        assert.ok(previous);
        await page
          .getByRole("button", { name: "Slide 2: Owner and next action", exact: true })
          .click();
        await page.getByRole("button", { name: "Request Changes", exact: true }).click();
        await page.waitForFunction(() =>
          (
            document.querySelector(
              "form[aria-label=Message] textarea",
            ) as HTMLTextAreaElement | null
          )?.value.includes("Requested changes:"),
        );
        await bar(page).fill(
          (await bar(page).inputValue()) +
            " Make Developer the briefing owner. Preserve the launch date and sources.",
        );
        await page.getByRole("button", { name: "Send message", exact: true }).click();
        let revised: { id: string; version: number; sha256: string } | undefined;
        await waitFor(async () => {
          const response = await (await page.request.get(endpoint)).json();
          revised = response.artifacts.find(
            (file: { title: string; version: number }) =>
              file.title === "native-launch.pptx" && file.version > previous.version,
          );
          return Boolean(revised);
        }, "The real revision tool pipeline did not publish a newer version");
        assert.ok(revised);
        assert.notEqual(revised.sha256, sourceVersion.sha256);
        const original = await (
          await page.request.get(new URL(`/api/artifacts/${ids.nativeArtifact}`, page.url()).href)
        ).json();
        assert.equal(original.version, 1);
        assert.equal(original.sha256, sourceVersion.sha256);
        await page.goto(
          new URL(`/conversations/${ids.nativeThread}/deliverables/${revised.id}`, page.url()).href,
        );
        await page
          .getByRole("button", { name: "Slide 2: Owner and next action", exact: true })
          .click();
        await page.getByText("Developer owns the briefing", { exact: true }).first().waitFor();
        await page.locator("summary").filter({ hasText: "Speaker notes" }).click();
        await page.getByText("https://example.test/launch-owner", { exact: true }).waitFor();
      },
    },
    {
      name: "conversation-overview",
      path: `/conversations/${ids.nativeThread}`,
      act: async (page) => {
        await revealConversationControls(page);
        await page.getByRole("button", { name: "Overview", exact: true }).click();
        await page.getByRole("heading", { name: "Environment", exact: true }).waitFor();
        await page.getByRole("heading", { name: "Agents", exact: true }).waitFor();
        // This capture covers environment, context and agent status from the review.
        await page.getByRole("heading", { name: "Changes", exact: true }).locator("..").click();
      },
    },
    {
      name: "conversation-jump-latest",
      path: `/conversations/${ids.timelineThread}`,
      act: async (page) => {
        const log = page.getByRole("log").first();
        await log.waitFor();
        await log.evaluate((node) => {
          node.scrollTop = 0;
          node.dispatchEvent(new Event("scroll"));
        });
        await page.getByRole("button", { name: /^Jump to latest/ }).waitFor();
      },
    },
    {
      // Panel actions remain accessible in the header or its compact menu.
      name: "conversation-header",
      path: `/conversations/${ids.privateChat}`,
      act: async (page) => {
        await page.getByRole("heading", { level: 1 }).first().waitFor();
        await revealConversationControls(page);
        for (const name of ["Overview", "Workspace", "Context", "Activity"])
          await page.getByRole("button", { name, exact: true }).waitFor();
        await page.keyboard.press("Escape");
      },
    },
    {
      name: "workspace-menu",
      path: `/conversations/${ids.nativeThread}`,
      act: async (page) => {
        await revealConversationControls(page);
        for (const name of [
          defaultCopy.workspace.menu,
          defaultCopy.conversation.context,
          defaultCopy.conversation.activity,
        ])
          await page.getByRole("button", { name, exact: true }).waitFor();
      },
    },
    {
      name: "workspace-sandboxes",
      path: `/conversations/${ids.nativeThread}/workspace/sandboxes`,
      act: async (page) => {
        const panel = page.getByRole("dialog", { name: defaultCopy.workspace.title, exact: true });
        await panel.getByText(defaultCopy.workspace.sessionSandbox, { exact: true }).waitFor();
        await panel
          .getByRole("button", { name: /native-writer/ })
          .first()
          .click();
        await panel.getByText(defaultCopy.workspace.filesLeft, { exact: true }).waitFor();
        await panel
          .getByRole("button", { name: /native-launch\.pptx/ })
          .first()
          .waitFor();
      },
    },
    {
      name: "workspace-scratchpads",
      path: `/conversations/${ids.nativeThread}/workspace/scratchpads`,
      act: async (page) => {
        const width = page.viewportSize()?.width ?? 0;
        const pad = await call<{ id: string }>(
          "POST",
          `/api/threads/${ids.nativeThread}/scratchpads`,
          {
            name: `Launch plan ${width}`,
            content:
              "# Launch plan\n\n- Keep the November 12 date\n- Confirm the briefing owner\n- Publish after review\n",
          },
        );
        await call("POST", `/api/threads/${ids.nativeThread}/scratchpads`, {
          name: `Open questions ${width}`,
          content: "# Open questions\n\n- Who signs off?\n",
        });
        await page.reload({ waitUntil: "domcontentloaded" });
        const panel = page.getByRole("dialog", { name: defaultCopy.workspace.title, exact: true });
        await panel.getByRole("button", { name: new RegExp(`Launch plan ${width}`) }).waitFor();
        await page.goto(
          new URL(`/conversations/${ids.nativeThread}/workspace/scratchpads/${pad.id}`, page.url())
            .href,
          { waitUntil: "domcontentloaded" },
        );
        await page
          .getByRole("textbox", { name: `Edit Launch plan ${width}.md`, exact: true })
          .waitFor();
      },
    },
    {
      name: "workspace-memories",
      path: `/conversations/${ids.nativeThread}/workspace/memories`,
      act: async (page) => {
        const panel = page.getByRole("dialog", { name: defaultCopy.workspace.title, exact: true });
        await panel.getByText(defaultCopy.workspace.memories.session, { exact: true }).waitFor();
        await panel
          .getByRole("button", { name: /native-writer/ })
          .first()
          .click();
        await panel.getByText(defaultCopy.workspace.memories.inContext).first().waitFor();
      },
    },
    {
      // The pane's tabs, the artifact and a run's sandbox side by side.
      name: "workspace-pane-split",
      path: `/conversations/${ids.nativeThread}/workspace?tabs=sandboxes,${encodeURIComponent(`artifact:${ids.nativeArtifact}`)}&active=${encodeURIComponent(`artifact:${ids.nativeArtifact}`)}&split=1`,
      act: async (page) => {
        const panel = page.getByRole("dialog", { name: defaultCopy.workspace.title, exact: true });
        await panel.getByRole("tab", { name: defaultCopy.workspace.pane.kind.sandboxes }).waitFor();
        await panel.getByRole("link", { name: "Download Original", exact: true }).first().waitFor();
      },
    },
    {
      name: "workspace-pane-expanded",
      path: `/conversations/${ids.nativeThread}/workspace?tabs=${encodeURIComponent(`artifact:${ids.nativeArtifact}`)}&full=1`,
      act: async (page) => {
        const panel = page.getByRole("dialog", { name: defaultCopy.workspace.title, exact: true });
        await panel.getByRole("link", { name: "Download Original", exact: true }).first().waitFor();
      },
    },
    {
      name: "workspace-artifacts",
      path: `/conversations/${ids.nativeThread}/workspace/artifacts`,
      act: async (page) => {
        const panel = page.getByRole("dialog", { name: defaultCopy.workspace.title, exact: true });
        await panel
          .getByRole("button", { name: /native-launch\.pptx/ })
          .first()
          .waitFor();
      },
    },
    {
      name: "conversation-outcome-redirect",
      path: `/conversations/${ids.nativeThread}`,
      act: async (page) => {
        await page.getByRole("button", { name: "Redirect", exact: true }).last().click();
        await page.waitForFunction(() =>
          (
            document.querySelector(
              "form[aria-label=Message] textarea",
            ) as HTMLTextAreaElement | null
          )?.value.includes("Please change direction: "),
        );
        assert.match(await bar(page).inputValue(), /Please change direction: /);
        await bar(page).fill(`${await bar(page).inputValue()}Keep the date and clarify ownership.`);
      },
    },
    {
      name: "conversation-message-time",
      path: `/conversations/${ids.privateChat}`,
      act: async (page) => {
        const trigger = page.getByRole("button", { name: /^Posted / }).first();
        await trigger.click();
        const tooltip = page.getByRole("tooltip");
        await tooltip.waitFor();
        const box = await tooltip.boundingBox();
        assert.ok(
          box && box.x >= 0 && box.x + box.width <= (page.viewportSize()?.width ?? 0),
          "Message timestamp must fit the viewport",
        );
      },
    },
    {
      name: "workspace-search-modal",
      path: `/conversations/${ids.privateChat}`,
      act: async (page) => {
        const posted = await call<{ thread: { id: string } }>("POST", "/api/threads", {
          project: "Launch",
          visibility: "private",
          text: "Search interaction reference",
          post_only: true,
        });
        await call("POST", `/api/threads/${posted.thread.id}/messages`, {
          text: "Cobalt validation evidence is inside this later message.",
          post_only: true,
        });
        const composer = bar(page);
        await composer.focus();
        await page.keyboard.press("ControlOrMeta+k");
        const modal = page.getByRole("dialog", {
          name: defaultCopy.projectSwitcher.title,
          exact: true,
        });
        const input = modal.getByRole("combobox", { name: defaultCopy.projectSwitcher.search });
        await input.fill("cobalt validation");
        await modal
          .getByRole("button", { name: defaultCopy.projectSwitcher.messages, exact: true })
          .click();
        const match = modal.locator(`a[href="/conversations/${posted.thread.id}?message=m-2"]`);
        await match.waitFor();
        assert.equal(
          await match.getAttribute("href"),
          `/conversations/${posted.thread.id}?message=m-2`,
        );
        await input.focus();
        await page.keyboard.press("ArrowDown");
        assert.ok(await match.evaluate((el) => el === document.activeElement));
        await page.keyboard.press("ArrowUp");
        assert.ok(await input.evaluate((el) => el === document.activeElement));
        assert.ok(await modal.evaluate((el) => el.matches(":modal")));
        const box = await modal.boundingBox();
        const view = page.viewportSize();
        assert.ok(
          box && view && Math.abs(box.x + box.width / 2 - view.width / 2) < 2,
          "Search is centered",
        );
        await page.keyboard.press("Escape");
        await modal.waitFor({ state: "hidden" });
        assert.ok(
          await composer.evaluate((el) => el === document.activeElement),
          "Search restores the original focus",
        );
        await page.keyboard.press("ControlOrMeta+k");
        const again = page.getByRole("dialog", { name: defaultCopy.projectSwitcher.title });
        await again
          .getByRole("combobox", { name: defaultCopy.projectSwitcher.search })
          .fill("cobalt validation");
        await again.locator(`a[href="/conversations/${posted.thread.id}?message=m-2"]`).waitFor();
      },
    },
    {
      name: "conversation-drawer-reflow",
      path: `/conversations/${ids.privateChat}`,
      act: async (page) => {
        const main = page.locator("main");
        const before = await main.boundingBox();
        await openContext(page);
        const drawer = page.getByRole("dialog", {
          name: defaultCopy.conversation.context,
          exact: true,
        });
        await drawer.waitFor();
        const panel = await drawer.boundingBox();
        const after = await main.boundingBox();
        const desktop = (page.viewportSize()?.width ?? 0) >= 1024;
        assert.ok(await drawer.evaluate((el, modal) => el.matches(":modal") === modal, !desktop));
        assert.ok(before && panel && after);
        if (desktop) {
          assert.ok(after.width < before.width, "Opening a drawer reflows the conversation");
          assert.ok(
            after.x + after.width <= panel.x + 1,
            "The drawer cannot cover the conversation",
          );
        }
        await page.keyboard.press("Escape");
        await drawer.waitFor({ state: "hidden" });
        const restored = await main.boundingBox();
        assert.ok(restored && Math.abs(restored.width - before.width) < 1);
        await openContext(page);
        await drawer.waitFor();
      },
    },
    {
      name: "conversation-context",
      path: `/conversations/${ids.privateChat}/context`,
      act: async (page) => {
        await page.locator("summary").filter({ hasText: "launch-context" }).click();
        await page.getByText("Origin: drive://launch/supplier-eta", { exact: true }).waitFor();
      },
    },
    { name: "conversation-fork-context", path: `/conversations/${ids.forkChat}/context` },
    { name: "conversation-fork-people", path: `/conversations/${ids.forkChat}/people` },
    { name: "conversation-people", path: `/conversations/${ids.privateChat}/people` },
    {
      name: "conversation-activity",
      path: `/conversations/${ids.privateChat}/activity`,
      act: async (page) => {
        await page.getByTestId("activity-row").first().click();
        await page.getByTestId("activity-conversation").first().waitFor();
        assert.match(new URL(page.url()).pathname, /\/activity\/.+$/);
        await page.keyboard.press("Escape");
        await page.getByTestId("activity-row").first().waitFor();
        assert.equal(new URL(page.url()).pathname.endsWith("/activity"), true);
      },
    },
    {
      name: "conversation-settings",
      path: `/conversations/${ids.privateChat}`,
      act: async (page) => {
        await revealConversationControls(page);
        await page.getByRole("button", { name: "Activity", exact: true }).waitFor();
      },
    },
    {
      name: "conversation-presentation",
      path: `/conversations/${ids.privateChat}/deliverables/sample-deck-v2`,
      act: async (page) => {
        await artifactFixtures(page, ids.privateChat);
        await page.reload();
        await page.getByRole("button", { name: /^Slide 3:/ }).click();
        assert.equal(new URL(page.url()).searchParams.get("slide"), "3");
        await page.getByRole("button", { name: "Present", exact: true }).click();
        await page.keyboard.press("ArrowRight");
        await page.getByText("Slide 4 of 6 ← →", { exact: true }).waitFor();
        await page.keyboard.press("Escape");
        await page.getByRole("button", { name: "Request Changes", exact: true }).waitFor();
        assert.equal(
          await page.getByRole("button", { name: "Exit Presentation", exact: true }).isVisible(),
          false,
        );
      },
    },
    {
      name: "conversation-document",
      path: `/conversations/${ids.privateChat}/deliverables/sample-plan`,
      act: async (page) => {
        await artifactFixtures(page, ids.privateChat);
        await page.reload();
        await page.getByRole("heading", { name: "Launch plan", exact: true }).waitFor();
      },
    },
    {
      name: "conversation-table",
      path: `/conversations/${ids.privateChat}/deliverables/sample-dependencies`,
      act: async (page) => {
        await artifactFixtures(page, ids.privateChat);
        await page.reload();
        await page.getByRole("table").waitFor();
        assert.equal(await page.getByRole("row").count(), 6);
      },
    },
    {
      name: "conversation-revision",
      path: `/conversations/${ids.privateChat}`,
      act: async (page) => {
        await artifactFixtures(page, ids.privateChat);
        await bar(page).fill("Make the owner clear.");
        await revealConversationControls(page);
        await page.getByRole("button", { name: defaultCopy.workspace.menu, exact: true }).click();
        await page
          .getByRole("button", { name: defaultCopy.workspace.pane.open, exact: true })
          .click();
        await page
          .getByRole("button", { name: defaultCopy.workspace.pane.pick.artifacts, exact: true })
          .click();
        await page
          .getByRole("button", { name: /Launch briefing\.pptx/ })
          .first()
          .click();
        await page.getByRole("button", { name: /^Slide 3:/ }).click();
        await page.getByRole("button", { name: "Request Changes", exact: true }).click();
        await page.waitForFunction(() =>
          document
            .querySelector<HTMLTextAreaElement>("form[aria-label='Message'] textarea")
            ?.value.includes("v2, slide 3"),
        );
        assert.match(await bar(page).inputValue(), /Make the owner clear/);
        assert.equal(new URL(page.url()).pathname.includes("deliverables"), false);
      },
    },
    {
      name: "chat-conversation-plus",
      path: `/conversations/${ids.privateChat}`,
      act: async (page) => {
        await plus(page).click();
        const menu = page.getByRole("dialog", { name: defaultCopy.chat.menu, exact: true });
        await menu.getByRole("button", { name: /^Agents\b/ }).waitFor();
        // The composer picks no project: a session moves from its menu.
        assert.equal(await menu.getByRole("button", { name: /^Projects\b/ }).count(), 0);
      },
    },
    {
      name: "channel-plus",
      path: "/projects/Launch/channels/general",
      act: async (page) => {
        await twoAgents(page);
        await page.keyboard.press("Escape");
        await page.keyboard.press("Escape");
        await mentioned(page, "@helper @lead ");
      },
    },
    {
      name: "chat-at",
      path: "/",
      act: async (page) => {
        await bar(page).fill("@");
        const list = page.getByRole("listbox");
        await list.getByText("@helper").waitFor();
        // Skills are slash commands: @ offers neither them nor @skill: (DES-047).
        assert.equal(await list.getByText(/skill|launch-review/).count(), 0);
      },
    },
    {
      // The `/` command menu (DES-046): skills with their descriptions and
      // kind, the typed letters highlighted.
      name: "chat-slash",
      path: "/",
      act: async (page) => {
        await bar(page).fill("/re");
        const menu = page.getByRole("listbox", { name: defaultCopy.threads.commands });
        await menu.getByText("Reviews a launch plan against the checklist").waitFor();
        assert.equal(await menu.getByRole("option").count(), 2);
        assert.ok((await menu.locator("mark").count()) >= 2, "the typed letters are highlighted");
      },
    },
    {
      // A picked command is written `/name ` and drawn as a token.
      name: "chat-slash-picked",
      path: "/",
      act: async (page) => {
        await bar(page).fill("/re");
        await page.getByRole("listbox", { name: defaultCopy.threads.commands }).waitFor();
        await page.keyboard.press("Enter");
        await page.keyboard.type("for the launch plan");
        assert.equal(await bar(page).inputValue(), "/release-notes for the launch plan");
        await page.locator("[data-tokens] mark").getByText("/release-notes").waitFor();
      },
    },
    {
      // Home opens files and agents from the same + menu.
      name: "chat-plus",
      path: "/",
      act: async (page) => {
        await plus(page).click();
        const chooser = page.waitForEvent("filechooser");
        await page.getByRole("button", { name: defaultCopy.chat.attach, exact: true }).click();
        await chooser;
        await twoAgents(page);
      },
    },
    {
      // The settings menu: a row for each setting, each with its value.
      name: "composer-menu-root",
      path: "/",
      act: async (page) => {
        await plus(page).click();
        const menu = settingsMenu(page);
        for (const id of ["attach", "agents", "project", "repos"])
          await menu.locator(`[data-pane-row="${id}"]`).waitFor();
        // Runs here are not sandboxed, so there is no image to choose and no row for it.
        assert.equal(await menu.locator('[data-pane-row="image"]').count(), 0);
        assert.equal(await menu.locator('[data-pane-row="attach"]').count(), 1);
        // Skills are typed with /, never a row here.
        assert.equal(await menu.getByRole("button", { name: /^Skills\b/ }).count(), 0);
        assert.equal(await menu.getByRole("radio").count(), 0);
        assert.equal(await menu.getByText("#general", { exact: true }).count(), 0);
      },
    },
    ...[false, true].map(
      (choose): Screen => ({
        name: choose ? "composer-menu-skill-selection" : "composer-menu-skills",
        path: "/?project=Launch",
        act: async (page) => {
          const draft = "Keep this launch draft.";
          await bar(page).fill(draft);
          await page.locator('form[aria-label="Message"] input[type="file"]').setInputFiles({
            name: "brief.txt",
            mimeType: "text/plain",
            buffer: Buffer.from("Preserve the launch evidence."),
          });
          let posts = 0;
          const requested = (request: import("playwright-core").Request) => {
            const path = new URL(request.url()).pathname;
            if (request.method() === "POST" && path === "/api/v1/sessions") posts++;
          };
          page.on("request", requested);
          try {
            // A skill is typed with / at the start of the words; its completion offers it.
            await bar(page).focus();
            await bar(page).evaluate((box: HTMLTextAreaElement) => box.setSelectionRange(0, 0));
            await page.keyboard.type("/launch");
            const commands = page.getByRole("listbox", { name: defaultCopy.threads.commands });
            await commands.getByRole("option", { name: /launch-review/ }).waitFor();
            if (choose) {
              await page.keyboard.press("Enter");
              await page.waitForFunction(
                (expected) =>
                  document.querySelector<HTMLTextAreaElement>('form[aria-label="Message"] textarea')
                    ?.value === expected,
                `/launch-review ${draft}`,
              );
              assert.equal(await bar(page).inputValue(), `/launch-review ${draft}`);
            } else {
              // Taking the letters back leaves the draft as it was.
              for (let i = 0; i < "/launch".length; i++) await page.keyboard.press("Backspace");
              assert.equal(await bar(page).inputValue(), draft);
            }
            await page.getByText("brief.txt", { exact: true }).waitFor();
            assert.equal(posts, 0, "Picking a skill must not submit the message");
          } finally {
            page.off("request", requested);
          }
        },
      }),
    ),

    {
      name: "chat-mentions",
      path: "/",
      act: async (page) => {
        await twoAgents(page);
        await page.keyboard.press("Escape");
        await page.keyboard.press("Escape");
        await mentioned(page, "@helper @lead ");
      },
    },
    { name: "chat-private", path: `/conversations/${ids.privateChat}` },
    {
      name: "chat-share",
      path: `/conversations/${ids.privateChat}/share`,
      act: async (page) => {
        // Share opens People & Access (DES-028).
        await page.getByRole("dialog", { name: "People & Access" }).waitFor();
      },
    },
    { name: "chat-shared", path: `/conversations/${ids.sharedChat}` },
    {
      name: "chat-routed",
      path: `/conversations/${ids.routedChat}`,
      act: async (page) => {
        // An answer names its agent; no line says where a message was routed (DES-031).
        await page.getByRole("article").first().waitFor();
        // Reproduce a long conversation whose earlier messages are clipped above the log.
        await page.getByRole("log", { name: "Thread", exact: true }).evaluate((element) => {
          element.scrollTop = element.scrollHeight;
        });
      },
    },
  ];
}

/** Every main screen: each page, and each tab of the pages that have them, and the chat's states. */
function screens(ids: Ids, call: Call): Screen[] {
  type AgentSelection = { version: number; enable?: string[]; allow?: string[]; default?: string };
  let badgeDefault: AgentSelection | undefined;
  let badgePage: Page | undefined;
  let releasePending: (() => Promise<void>) | undefined;
  const list: Screen[] = [
    { name: "home", path: "/" },
    { name: "sidebar-scroll", path: "/settings/profile", act: sidebarScroll },
    sidebarParticipants(call, ids.routedChat),
    ...sidebarViews(),
    wavePreview(`/conversations/${ids.privateChat}`),
    ...composerChrome(ids.privateChat),
    ...replayScreens(ids.privateChat),
    conversationDeletions(call),
    { name: "task", path: `/conversations/${ids.task}` },
    ...chats(ids, call),
    { name: "projects", path: "/projects" },
    {
      name: "project-new",
      path: "/projects",
      act: async (page) => {
        await page.getByRole("button", { name: "New Project", exact: true }).click();
        await page.getByRole("textbox", { name: "Name", exact: true }).fill("Q4 launch");
      },
    },
    { name: "project-initiative", path: "/projects/Strategy" },
    { name: "project-fork-ready", path: "/projects/Launch%20Copy" },
    // A project is one page: its old tabs open it too, so each is captured once.
    { name: "project", path: "/projects/Launch" },
    ...[
      ["project-instructions", /^(Add|Edit) Instructions$/, "Instructions"],
      ["project-memory", /^View Memory$/, "Memory"],
      ["project-access", /^Change Access$/, "Who can see this project"],
    ].map(
      ([name, action, sheet]): Screen => ({
        name: name as string,
        path: "/projects/Launch",
        act: async (page) => {
          await page
            .getByRole("complementary", { name: "Project settings" })
            .getByRole("button", { name: action as RegExp })
            .click();
          await page.getByRole("dialog", { name: sheet as string }).waitFor();
        },
      }),
    ),
    { name: "project-more", path: "/projects/Launch", act: more },
    { name: "schedule-more", path: `/schedules/${ids.schedule}`, act: more },
    {
      name: "project-delete",
      path: "/projects/Support",
      act: async (page) => {
        await more(page);
        await page.getByRole("menuitem", { name: "Delete Project" }).click();
      },
    },
    { name: "workspace", path: "/projects/~" },
    { name: "inbox", path: "/inbox" },
    ...[false, true].map(
      (expanded): Screen => ({
        name: expanded ? "inbox-alert-recovery-details" : "inbox-alert-recovery",
        path: "/inbox",
        act: async (page) => {
          const inbox = await call<{ messages: { id: string; parts: { type: string }[] }[] }>(
            "GET",
            "/api/inbox?limit=50&state=open",
          );
          const message = inbox.messages.find(
            (item) =>
              item.parts.some((part) => part.type === "alert") &&
              item.parts.some((part) => part.type === "failure"),
          );
          assert.ok(message, "The seeded failed run must have its real alert and recovery parts");
          await page.goto(
            new URL(`/inbox?message=${encodeURIComponent(message.id)}`, page.url()).href,
          );
          const details = page.getByTestId("part-alert").locator("details");
          await details.locator("summary").waitFor();
          assert.equal(await details.getAttribute("open"), null);
          const recovery = page.locator('[data-aui-part="failure"]');
          await recovery.waitFor();
          assert.equal(
            await recovery.evaluate((element) => element.classList.contains("aui-stack")),
            true,
          );
          await page.getByRole("button", { name: "Retry", exact: true }).waitFor();
          if (expanded) await details.locator("summary").click();
        },
      }),
    ),
    { name: "schedules", path: "/schedules" },
    { name: "schedule", path: `/schedules/${ids.schedule}` },
    { name: "monitor", path: "/monitor" },
    { name: "monitor-rules", path: "/monitor/rules" },
    { name: "context", path: "/context" },
    {
      name: "source-citation-indexed",
      path: `/conversations/${ids.privateChat}`,
      act: async (page) => {
        const facts = page.getByText("Indexed Copy", { exact: true }).last();
        await facts.waitFor();
        await facts.scrollIntoViewIfNeeded();
      },
    },
    { name: "source-available", path: "/context/launch-context" },
    {
      name: "source-used-by",
      path: "/context/launch-context",
      act: async (page) => {
        await page
          .getByRole("heading", { name: "What relies on this source", exact: true })
          .scrollIntoViewIfNeeded();
        await page
          .getByRole("link", { name: /^Conversations:/ })
          .first()
          .waitFor();
      },
    },
    {
      name: "source-attachments",
      path: "/context/launch-context",
      act: async (page) => {
        await page
          .getByRole("heading", { name: "Context Placement", exact: true })
          .scrollIntoViewIfNeeded();
        await page.getByRole("link", { name: "Launch / #deals", exact: true }).waitFor();
      },
    },
    { name: "source-attention", path: "/context/source-attention" },
    {
      name: "source-configuration",
      path: "/context/source-attention",
      act: async (page) => {
        await page.getByText("Configure Source", { exact: true }).click();
      },
    },
    {
      name: "source-resources-denied",
      path: "/context/source-attention",
      act: async (page) => {
        await page.getByRole("button", { name: "Load Remote Resources", exact: true }).click();
        await page.getByRole("alert").last().waitFor();
      },
    },
    {
      name: "source-sync-settings",
      path: "/context/source-attention",
      act: async (page) => {
        await page
          .getByRole("heading", { name: "Sync Settings", exact: true })
          .scrollIntoViewIfNeeded();
      },
    },
    {
      name: "source-reference-denied",
      path: "/context/source-attention",
      act: async (page) => {
        await page
          .getByRole("textbox", { name: "Your credential reference", exact: true })
          .fill("op://Screens/not-allowed/token");
        await page.getByRole("button", { name: "Save Reference", exact: true }).click();
        await page.getByText(/that reference cannot be used/).waitFor();
      },
    },
    { name: "agents", path: "/agents" },
    {
      name: "agent-status-badges",
      path: "/agents",
      act: async (page) => {
        badgePage = page;
        badgeDefault = await call<AgentSelection>("GET", "/api/projects/~/agents");
        const { version, enable, allow } = badgeDefault;
        await call("PUT", "/api/projects/~/agents", {
          version,
          enable,
          allow,
          default: "humagen-analyst",
        });
        await page.reload({ waitUntil: "domcontentloaded" });
        await page.emulateMedia({ colorScheme: "dark" });
        const agent = page.getByRole("button", { name: /^humagen-analyst(?:\s|$)/ });
        await agent.waitFor();
        await agent.getByText("Workspace default", { exact: true }).waitFor();
        const packageLabel = agent.getByText("humagen/core", { exact: true });
        await packageLabel.waitFor();
        const labels = packageLabel.or(agent.getByText("Workspace default", { exact: true }));
        // The row now uses muted labels rather than outlined status badges.
        await labels.evaluateAll((items) => {
          for (const item of items) {
            (item as HTMLElement).style.fontSize = "20px";
            (item as HTMLElement).style.lineHeight = "28px";
          }
        });
        assert.equal(
          await agent.evaluate((el) => el.scrollWidth <= el.clientWidth),
          true,
          "Enlarged package and workspace labels stay within the agent row",
        );
      },
      after: async () => {
        if (badgeDefault) {
          const { version } = await call<AgentSelection>("GET", "/api/projects/~/agents");
          const { enable, allow, default: fallback } = badgeDefault;
          await call("PUT", "/api/projects/~/agents", {
            version,
            enable,
            allow,
            default: fallback,
          });
        }
        await badgePage?.emulateMedia({ colorScheme });
      },
    },
    {
      name: "humagen-builtins",
      path: "/agents",
      act: async (page) => {
        await page.getByRole("searchbox", { name: "Find an agent" }).fill("humagen");
        // The entry agent, humagen, builds agents: the builder is folded into it.
        for (const name of ["humagen-analyst", "humagen-writer", "humagen"])
          await page.getByText(name, { exact: true }).first().waitFor();
      },
    },
    {
      name: "agent-colors",
      path: "/agents",
      act: async (page) => {
        await page.getByRole("searchbox", { name: "Find an agent" }).fill("z-color");
        await page.getByText("z-color-0", { exact: true }).first().waitFor();
        const hues = await page
          .locator("main ul > li span[data-accent='agent']")
          .evaluateAll((marks) =>
            marks.map((mark) => (mark as HTMLElement).style.getPropertyValue("--aui-accent-h")),
          );
        if (hues.length < 13 || new Set(hues).size !== hues.length)
          throw new Error(`Agent hues collide: ${hues.join(",")}`);
      },
    },
    ...[
      "prompt",
      "model",
      "access",
      "queue",
      "context",
      "memory",
      "evals",
      "alerts",
      "revisions",
    ].map((tab) => ({
      name: `agent-${tab}`,
      path: tab === "prompt" ? "/agents/lead" : `/agents/lead/${tab}`,
    })),
    { name: "agent-new", path: "/agents/new" },
    { name: "artifacts", path: "/files?tab=deliverables" },
    { name: "artifact", path: `/files?tab=deliverables&artifact=${ids.artifact}` },
    { name: "connections", path: "/connections" },
    {
      name: "settings-connect-slack",
      path: "/settings/connections",
      act: async (page) => connectSystem(page),
    },
    {
      name: "settings-connect-github",
      path: "/settings/connections",
      act: async (page) => {
        await connectSystem(page, "github");
        await page.getByLabel(/^Token source/).selectOption("reference");
        await page.getByLabel(/^Signing secret source/).selectOption("reference");
      },
    },
    {
      name: "settings-connect-refused",
      path: "/settings/connections",
      act: async (page) => {
        await connectSystem(page);
        await page.route("**/api/v1/clients", (route) =>
          route.fulfill({ status: 409, json: { error: "Connection limit reached." } }),
        );
        await submitConnection(page);
        await page.getByText("Connection limit reached.", { exact: true }).waitFor();
        assert.equal(await page.getByLabel("Token", { exact: true }).inputValue(), "");
      },
    },
    {
      name: "settings-connect-pending",
      path: "/settings/connections",
      act: async (page) => {
        await connectSystem(page);
        await page.route("**/api/v1/clients", (route) => {
          releasePending = () => route.abort();
        });
        await submitConnection(page);
        await page.getByRole("button", { name: "Connecting…", exact: true }).waitFor();
        assert.equal(
          await page.getByRole("button", { name: "Connecting…", exact: true }).isDisabled(),
          true,
        );
        assert.equal(await page.getByLabel("Token", { exact: true }).inputValue(), "");
      },
      after: async () => {
        await releasePending?.();
        releasePending = undefined;
      },
    },
    ...["people", "agents", "projects"].map((tab) => ({
      name: `directory-${tab}`,
      path: tab === "people" ? "/directory" : `/directory/${tab}`,
    })),
    {
      name: "settings-read-audit-records",
      path: "/settings/read-audit",
      act: async (page) => {
        await page.route("**/api/v1/read-audit", (route) =>
          route.fulfill({
            json: {
              records: [
                {
                  subject: "mock-admin",
                  project: "Customer renewal",
                  thread: "private-renewal",
                  route: "GET /api/threads/{id}",
                  at: "2026-10-22T10:00:00Z",
                },
              ],
            },
          }),
        );
        await page.reload();
        await page.getByText("Customer renewal / private-renewal").waitFor();
      },
    },
    ...[
      "profile",
      "appearance",
      "workspace",
      "providers",
      "models",
      "limits",
      "connections",
      "access",
      "read-audit",
    ].map((s) => ({
      name: `settings-${s}`,
      path: `/settings/${s}`,
    })),
  ];
  list.push(
    ...ideScreens(call),
    ...libraryScreens(call),
    ...workspaceScreens(call),
    ...automationScreens(),
    ...reviewScreens(call),
    ...usageScreens(),
    ...emailScreens(call),
  );
  return only.length ? list.filter((s) => only.includes(s.name)) : list;
}

/** The Chromium to drive: one already installed, never a download. */
function chromiumPath(): string {
  const given = process.env.CHROMIUM;
  if (given) return given;
  const pw = process.env.PLAYWRIGHT_BROWSERS_PATH ?? "/opt/pw-browsers";
  const candidates = [
    join(pw, "chromium"),
    ...(existsSync(pw)
      ? readdirSync(pw)
          .filter((d) => /^chromium-\d+$/.test(d))
          .map((d) => join(pw, d, "chrome-linux/chrome"))
      : []),
    "/usr/bin/google-chrome",
    "/usr/bin/google-chrome-stable",
    "/usr/bin/chromium",
    "/usr/bin/chromium-browser",
    "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
  ];
  const found = candidates.find((c) => existsSync(c));
  if (!found)
    throw new Error("No Chromium found. Install Chrome or Chromium, or set CHROMIUM to one.");
  return found;
}

function freePort(): Promise<number> {
  return new Promise((ok, fail) => {
    const s = createServer();
    s.once("error", fail);
    s.listen(0, "127.0.0.1", () => {
      const a = s.address();
      s.close(() => (a && typeof a === "object" ? ok(a.port) : fail(new Error("no port"))));
    });
  });
}

const sleep = (ms: number) => new Promise((ok) => setTimeout(ok, ms));

/** humagen with seeded agents, no sign-in and nothing kept, in a directory of its own. */
async function startHumagen(
  port: number,
  browserBuild = web,
): Promise<{ base: string; proc: ChildProcess; dir: string; closeModel: () => Promise<void> }> {
  if (suite !== "sessions" && !existsSync(bin))
    throw new Error(`No humagen binary at ${bin}. Run make build, or set HUMAGEN_BIN.`);
  if (!existsSync(join(browserBuild, "index.html")))
    throw new Error(
      `No built console at ${browserBuild}. Run pnpm --filter @humagen/console build, or set HUMAGEN_WEB.`,
    );
  const dir = mkdtempSync(join(tmpdir(), "humagen-screens-"));
  // The canonical review fixture uses the normal host with an in-memory GitHub
  // API seam. Its tool result still passes through grants, the runtime journal
  // and production provenance projection. No live provider is contacted.
  const host = suite === "sessions" ? join(dir, "humagen-screens-host") : bin;
  if (suite === "sessions")
    execFileSync("go", ["build", "-p", "2", "-o", host, "./scripts/screens/fixture-host"], {
      cwd: repo,
      stdio: "inherit",
    });
  const model = await startNativeModel();
  const email = await notificationEmailFixture(dir, `http://127.0.0.1:${port}`, "default", "dev");
  const spec = join(dir, "screens-native.yaml");
  writeFileSync(
    spec,
    `api_version: humagen/v1
kind: Platform
metadata: {name: default}
spec:
  models:
    - name: screens-native
      kind: openai
      openai: {base_url: "${model.base}", key: {ref: env:HUMAGEN_SCREENS_MODEL_KEY}}
    # The platform's agents name anthropic first; here it is the same fixture.
    - name: anthropic
      kind: openai
      openai: {base_url: "${model.base}", key: {ref: env:HUMAGEN_SCREENS_MODEL_KEY}}
    # Nothing answers here, so a run on it fails: what needs a person on Home.
    - name: screens-broken
      kind: openai
      openai: {base_url: "http://127.0.0.1:9/v1", key: {ref: env:HUMAGEN_SCREENS_MODEL_KEY}}
`,
  );
  const env: NodeJS.ProcessEnv = {
    ...process.env,
    HUMAGEN_SCREENS_MODEL_KEY: "screens-fixture-only",
  };
  // A model key would let the agents seeded to fail succeed.
  for (const k of Object.keys(env)) if (/_API_KEY$/.test(k)) delete env[k];
  const proc = spawn(
    host,
    [
      "serve",
      "-f",
      spec,
      "-f",
      email.file,
      "-auth=dev",
      "-seed",
      "-state=memory",
      "-storage=memory",
      `-addr=127.0.0.1:${port}`,
      `-web=${browserBuild}`,
      // The fixture's file tools run on this host, as they did before the
      // sandbox; CI has Docker but not gVisor.
      "-sandbox=unisolated",
    ],
    { cwd: dir, env, stdio: ["ignore", "pipe", "pipe"] },
  );
  let log = "";
  const keep = (d: Buffer) => {
    log += d;
  };
  proc.stdout?.on("data", keep);
  proc.stderr?.on("data", keep);
  const base = `http://127.0.0.1:${port}`;
  for (let i = 0; i < 100; i++) {
    if (proc.exitCode !== null) throw new Error(`humagen exited with ${proc.exitCode}:\n${log}`);
    try {
      const r = await fetch(`${base}/api/me`);
      if (r.ok) {
        await seedModels(api(base));
        return {
          base,
          proc,
          dir,
          closeModel: async () => {
            await model.close();
            await email.close();
          },
        };
      }
    } catch {
      // Not listening yet.
    }
    await sleep(100);
  }
  proc.kill();
  throw new Error(`humagen did not start:\n${log}`);
}

/**
 * The agents every screen expects, on the local model fixture: the example lead and
 * helper, and the lead answering the workspace's untagged messages. The entry and
 * approval agents exist already; the store's Core and Review packages are installed, so
 * the writer, the analyst and the reviewers are there, on the chain they ship with,
 * which anthropic answers here.
 */
async function seedModels(call: Call): Promise<void> {
  // The project the screens file their work in. -seed adds an alert rule only.
  await call("POST", "/api/projects", {
    name: "Launch",
    description: "Everything for the Q4 launch",
  });
  for (const name of ["core", "review"]) await call("POST", `/api/store/packages/${name}/install`);
  const fixture = { provider: "screens-native", model: "screens-native" };
  for (const a of [
    {
      name: "helper",
      description: "Does one piece of work for the lead.",
      system_prompt: "You do one task well.",
    },
    {
      name: "lead",
      description: "Takes a request and may call the helper.",
      system_prompt: "You coordinate work.",
      access: { spawn: ["helper"] },
    },
  ])
    await call("POST", "/api/agents", { ...a, ...fixture });
  const root = await call<{ version: number; enable: string[] }>("GET", "/api/projects/~/agents");
  await call("PUT", "/api/projects/~/agents", {
    version: root.version,
    enable: root.enable,
    default: "lead",
  });
}

/** One call to the API, failing loudly: a seed that did not land would make every screen lie. */
function api(base: string) {
  return async <T>(method: string, path: string, body?: unknown): Promise<T> => {
    const r = await fetch(`${base}${path}`, {
      method,
      headers: { "content-type": "application/json", origin: base },
      ...(body === undefined ? {} : { body: JSON.stringify(body) }),
    });
    const text = await r.text();
    if (!r.ok) throw new Error(`${method} ${path}: ${r.status} ${text}`);
    return (text ? JSON.parse(text) : undefined) as T;
  };
}

type Call = ReturnType<typeof api>;

/** Office files are visual fixtures; the surrounding conversation runs on the seeded platform. */
async function artifactFixtures(page: Page, thread: string): Promise<void> {
  const exports = join(repo, "docs/assets/workspace-prototype/exports");
  const source = [
    {
      id: "sample-deck-v2",
      title: "Launch briefing.pptx",
      kind: "presentation",
      version: 2,
      mime: "application/vnd.openxmlformats-officedocument.presentationml.presentation",
      file: "Launch-briefing-project-team.pptx",
    },
    {
      id: "sample-deck-v1",
      title: "Launch briefing.pptx",
      kind: "presentation",
      version: 1,
      mime: "application/vnd.openxmlformats-officedocument.presentationml.presentation",
      file: "Launch-briefing-leadership.pptx",
    },
    {
      id: "sample-plan",
      title: "Launch plan.docx",
      kind: "document",
      version: 4,
      mime: "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
      file: "Launch-plan-v4.docx",
    },
    {
      id: "sample-dependencies",
      title: "Launch dependencies.csv",
      kind: "spreadsheet",
      version: 1,
      mime: "text/csv",
      file: "Launch-dependencies.csv",
    },
  ].map((item) => ({ ...item, bytes: readFileSync(join(exports, item.file)) }));
  const metadata = (item: (typeof source)[number]) => ({
    id: item.id,
    title: item.title,
    kind: item.kind,
    version: item.version,
    mime: item.mime,
    size: item.bytes.length,
    thread,
    run: "sample-run",
    agent: "lead",
    project: "Launch",
    created_by: "dev",
    created_at: "2026-10-23T10:00:00Z",
    sha256: "a".repeat(64),
  });
  await page.route("**/api/v1/artifacts**", async (route) => {
    const url = new URL(route.request().url());
    const parts = url.pathname.split("/").filter(Boolean);
    if (parts.length === 2)
      return route.fulfill({
        json: {
          artifacts: source.filter((item) => item.id !== "sample-deck-v1").map(metadata),
          next: null,
        },
      });
    const item = source.find((item) => item.id === parts[2]);
    if (!item) return route.continue();
    if (parts[3] === "versions")
      return route.fulfill({
        json: { versions: source.filter((other) => other.title === item.title).map(metadata) },
      });
    if (parts[3] === "pdf") return route.continue();
    if (parts[3] === "content")
      return route.fulfill({
        body: item.bytes,
        contentType: "application/octet-stream",
        headers: { "content-disposition": `attachment; filename="${item.title}"` },
      });
    return route.fulfill({ json: metadata(item) });
  });
}

interface Inbox {
  messages: { id: string }[];
}

async function emptied(call: Call): Promise<void> {
  let quiet = 0;
  for (let i = 0; i < 100 && quiet < 5; i++) {
    const page = await call<Inbox & { open: number }>("GET", "/api/inbox?limit=50&state=open");
    for (const m of page.messages) await call("POST", `/api/inbox/${m.id}/dismiss`, {});
    quiet = page.messages.length === 0 && page.open === 0 ? quiet + 1 : 0;
    await sleep(200);
  }
  if (quiet < 5) throw new Error("the inbox did not stay empty");
}

/** Ids the screen list is checked against before anything is seeded. */
const ids0: Ids = {
  task: "",
  artifact: "",
  schedule: "",
  privateChat: "",
  forkChat: "",
  sharedChat: "",
  routedChat: "",
  nativeThread: "",
  nativeArtifact: "",
  timelineThread: "",
};

interface Posted {
  thread: { id: string };
  runs: { id: string }[];
}

/**
 * The chat's states: skills for $ to complete, a private conversation with
 * two untagged messages and a tagged one answered, one shared in Launch, and
 * one whose two selected agents each answered an untagged message.
 */
async function seedChats(
  call: Call,
): Promise<Pick<Ids, "privateChat" | "sharedChat" | "routedChat" | "forkChat">> {
  // No token is supplied: this exercises a real denied credential lookup,
  // without calling Drive or simulating a successful external connection.
  await call("POST", "/api/knowledge", {
    name: "source-attention",
    description: "A configured Drive source awaiting the reader’s own access",
  });
  await call("PUT", "/api/knowledge/source-attention/configuration", {
    mode: "indexed",
    provider: "drive",
    origin: "folder1",
    project: "~",
  });
  try {
    await call("POST", "/api/knowledge/source-attention/sync");
  } catch (error) {
    if (
      !(error instanceof Error) ||
      !/^POST \/api\/knowledge\/source-attention\/sync: (401|403|503) /.test(error.message)
    )
      throw error;
  }
  const failedSources = await call<{ sources: { name: string; lifecycle?: { status: string } }[] }>(
    "GET",
    "/api/knowledge",
  );
  if (
    failedSources.sources.find((source) => source.name === "source-attention")?.lifecycle
      ?.status !== "needs_attention"
  )
    throw new Error("Expected the real missing-credential refresh to require attention");
  await call("POST", "/api/knowledge", {
    name: "launch-context",
    description: "Imported supplier updates for the launch",
  });
  await call("POST", "/api/knowledge/launch-context/documents", {
    title: "Supplier ETA",
    uri: "drive://launch/supplier-eta",
    text: "Packaging arrives on November 8. Keep the November 12 press embargo and review November 19 retail availability.",
  });
  const knowledge = await call<{ version: number }>("GET", "/api/projects/Launch/knowledge");
  await call("PUT", "/api/projects/Launch/knowledge", {
    version: knowledge.version,
    knowledge: ["launch-context"],
  });
  const skills = await call<{ version: number }>("GET", "/api/projects/~/skills");
  await call("PUT", "/api/projects/~/skills", {
    version: skills.version,
    skills: [
      {
        name: "launch-review",
        description: "Reviews a launch plan against the checklist",
        argument_hint: "<plan>",
        instructions: "Review the plan.",
      },
      {
        name: "release-notes",
        description: "Drafts release notes from what changed",
        argument_hint: "",
        instructions: "Draft the notes.",
      },
    ],
  });
  // A second channel, so the + menu's channel row has a choice.
  await call("POST", "/api/projects/Launch/channels", { name: "deals", purpose: "Partner deals" });
  await call("PUT", "/api/knowledge/launch-context/attachment", {
    project: "Launch",
    channel: "deals",
  });
  const answered = async (p: Posted) => {
    for (const r of p.runs) await settled(call, r.id);
  };
  const mine = await call<Posted>("POST", "/api/threads", {
    project: "Launch",
    text: "Thinking about the launch plan for next week.",
    visibility: "private",
  });
  await call("POST", `/api/threads/${mine.thread.id}/messages`, {
    text: "The budget is the open question.",
  });
  await answered(
    await call<Posted>("POST", `/api/threads/${mine.thread.id}/messages`, {
      text: "@helper what would you check first?",
    }),
  );
  // This goes through native retained-document retrieval and the local model fixture.
  // The capture is refused unless the API returns durable retrieval evidence.
  const requestedScreens = process.env.SCREENS_ONLY?.split(",");
  if (
    !requestedScreens ||
    requestedScreens.includes("source-citation-indexed") ||
    requestedScreens.includes("source-used-by")
  ) {
    const grounded = await call<Posted>("POST", `/api/threads/${mine.thread.id}/messages`, {
      text: "@helper When does packaging arrive, and what are the November press embargo and retail availability dates?",
    });
    await answered(grounded);
    const run = await call<{ citations?: { mode?: string; copy_at?: string }[] }>(
      "GET",
      `/api/runs/${grounded.runs[0]?.id}`,
    );
    if (!run.citations?.some((citation) => citation.mode === "indexed"))
      throw new Error("The native grounded screen run did not record indexed citation evidence");
  }
  const shared = await call<Posted>("POST", "/api/threads", {
    project: "Launch",
    text: "@lead draft the launch checklist with me",
    visibility: "private",
  });
  await answered(shared);
  const sharedPreview = await call<{ token: string }>(
    "GET",
    `/api/threads/${shared.thread.id}/placement?project=Launch&channel=general`,
  );
  await call("POST", `/api/threads/${shared.thread.id}/share`, {
    channel: "general",
    placement_token: sharedPreview.token,
  });

  const routed = await call<Posted>("POST", "/api/threads", {
    project: "Launch",
    text: "What should we check before the launch?",
    visibility: "private",
    agents: ["helper", "lead"],
    mode: "all",
  });
  await answered(routed);
  await call("POST", "/api/projects", { name: "Strategy", template: "initiative" });
  await call("POST", "/api/projects", {
    name: "Strategy-Launch",
    parent: "Strategy",
    template: "delivery",
    title: "Launch Readiness",
  });
  await call("POST", "/api/projects/Strategy-Launch/memory", {
    text: "Launch remains gated on the security review.",
    kind: "risk",
  });
  await call("POST", "/api/projects/Launch/fork", { name: "Launch Copy", sources: [] });
  const fork = await call<{ id: string }>("POST", `/api/threads/${mine.thread.id}/fork`, {
    through: "m-1",
    title: "Launch alternative",
    agents: ["helper"],
    sources: [],
  });
  return {
    forkChat: fork.id,
    privateChat: mine.thread.id,
    sharedChat: shared.thread.id,
    routedChat: routed.thread.id,
  };
}

async function seedNative(call: Call): Promise<Pick<Ids, "nativeThread" | "nativeArtifact">> {
  await call("POST", "/api/agents", {
    name: "native-writer",
    description: "Deterministic local model fixture for native deliverable browser validation",
    model: "screens-native",
    provider: "screens-native",
    system_prompt: "Produce only the requested native deliverable using the granted sandbox tools.",
    tools: ["file_read", "file_write", "file_list", "publish_artifact", "record_outcome"],
  });
  const posted = await call<Posted>("POST", "/api/threads", {
    project: "Launch",
    visibility: "private",
    text: "@native-writer Create the native launch briefing.",
  });
  assert.equal(posted.runs.length, 1);
  for (const run of posted.runs) await settled(call, run.id);
  const page = await call<{ artifacts: { id: string; mime: string; version: number }[] }>(
    "GET",
    `/api/artifacts?thread=${posted.thread.id}`,
  );
  const file = page.artifacts.find((item) => item.mime.includes("presentationml"));
  assert.ok(file, "The actual model/tool pipeline must publish a native presentation");
  assert.equal(file.version, 1);
  return { nativeThread: posted.thread.id, nativeArtifact: file.id };
}

/** A turn over several model steps, through the real runtime and sandbox tools. */
async function seedTimeline(call: Call): Promise<Pick<Ids, "timelineThread">> {
  const posted = await call<Posted>("POST", "/api/threads", {
    project: "Launch",
    visibility: "private",
    text: "@native-writer Write the multi-step plan in the scratchpad.",
  });
  for (const run of posted.runs) await settled(call, run.id);
  return { timelineThread: posted.thread.id };
}

async function waitFor(ok: () => Promise<boolean>, failure: string): Promise<void> {
  for (let i = 0; i < 100; i++) {
    if (await ok()) return;
    await sleep(100);
  }
  throw new Error(failure);
}

async function settled(call: Call, id: string): Promise<void> {
  for (let i = 0; i < 100; i++) {
    const r = await call<{ status: string }>("GET", `/api/runs/${id}`);
    if (r.status === "completed" || r.status === "failed" || r.status === "stopped") return;
    await sleep(100);
  }
  throw new Error(`run ${id} did not end`);
}

/** Capture one screen, then measure it. */
async function shoot(
  page: Page,
  base: string,
  vp: Viewport,
  s: Screen,
): Promise<{ problems: Problem[]; full: boolean }> {
  const errors: string[] = [];
  const onError = (error: Error) => errors.push(error.message);
  page.on("pageerror", onError);
  await page.unrouteAll({ behavior: "wait" });
  await page.goto(`${base}${s.path}`, { waitUntil: "domcontentloaded" });
  // Ready when the page has drawn its title and the loading placeholders are gone.
  await page.waitForSelector("h1", { timeout: 15_000 }).catch(() => {});
  await page
    .waitForFunction(
      () => !document.querySelector("[aria-busy='true'], .humagen-skeleton"),
      undefined,
      { timeout: 5_000 },
    )
    .catch(() => {});
  await page.evaluate(() => document.fonts.ready);
  if (process.env.SCREENS_COLOR_SCHEME) {
    await page.waitForFunction(
      (expected) => document.documentElement.dataset.theme === expected,
      colorScheme,
    );
  }
  if (s.act) {
    try {
      await s.act(page);
    } catch (error) {
      await page.screenshot({ path: join(out, vp.name, `${s.name}.failure.png`) });
      writeFileSync(
        join(out, `${vp.name}-${s.name}.failure.json`),
        JSON.stringify(
          { url: page.url(), errors, text: await page.locator("body").innerText() },
          null,
          2,
        ),
      );
      page.off("pageerror", onError);
      throw new Error(
        `${vp.name} ${s.name}: ${error instanceof Error ? error.message : String(error)}${errors.length ? `\nRuntime errors: ${errors.join("; ")}` : ""}`,
      );
    }
  }
  if (errors.length) {
    page.off("pageerror", onError);
    throw new Error(`${vp.name} ${s.name}: ${errors.join("; ")}`);
  }
  // Inspectors must sit above page controls, including the conversation header.
  // Close is the header's last button; a drawer may put its own actions before it.
  const inspectorClose = page
    .locator("dialog[data-layer='inspector'][open] > header button")
    .last();
  if (await inspectorClose.count()) await inspectorClose.click({ trial: true, timeout: 5_000 });
  await sleep(300);
  const file = join(out, vp.name, `${s.name}.png`);
  await page.screenshot({ path: file });
  const problems = judge(await page.evaluate(collect), s.rules ?? vp.rules);
  // The page scrolls inside its own column, so a screenshot of the window
  // shows only the first screen. For review, the window is made as tall as
  // the column's content once more, and that is kept beside it.
  const extra = await page.evaluate(() => {
    let most = 0;
    for (const el of document.querySelectorAll("main *")) {
      const st = getComputedStyle(el);
      if (st.overflowY !== "auto" && st.overflowY !== "scroll") continue;
      most = Math.max(most, el.scrollHeight - el.clientHeight);
    }
    return most;
  });
  if (extra > 8) {
    await page.setViewportSize({ width: vp.width, height: Math.min(vp.height + extra, 8000) });
    await sleep(200);
    await page.screenshot({ path: join(out, vp.name, `${s.name}.full.png`) });
    await page.setViewportSize({ width: vp.width, height: vp.height });
  }
  await s.after?.();
  page.off("pageerror", onError);
  return { problems, full: extra > 8 };
}

interface Result {
  screen: string;
  path: string;
  viewport: Viewport["name"];
  /** The first screen, as a person sees it on arrival. */
  file: string;
  /** The whole page, when it scrolls. */
  full?: string;
  problems: Problem[];
}

async function capture(
  browser: Browser,
  base: string,
  list: Screen[],
  tag = "",
): Promise<Result[]> {
  const results: Result[] = [];
  for (const vp of VIEWPORTS) {
    mkdirSync(join(out, vp.name), { recursive: true });
    const phone = handheld(vp.width, vp.height);
    const context = await browser.newContext({
      viewport: { width: vp.width, height: vp.height },
      deviceScaleFactor: phone ? 2 : 1,
      isMobile: phone,
      hasTouch: vp.width < 1024,
      reducedMotion: "reduce",
      colorScheme,
      locale: "en-US",
      timezoneId: "UTC",
    });
    const page = await context.newPage();
    if (phone && safeArea) await installedPhone(page, safeArea);
    for (const s of list) {
      const screen = `${s.name}${tag}`;
      const { problems, full } = await shoot(page, base, vp, { ...s, name: screen });
      results.push({
        screen,
        path: s.path,
        viewport: vp.name,
        file: `${vp.name}/${screen}.png`,
        ...(full ? { full: `${vp.name}/${screen}.full.png` } : {}),
        problems,
      });
      report(results);
      const mark = problems.length ? `FAIL ${problems.length}` : "ok";
      console.log(`${mark.padEnd(7)} ${vp.name.padEnd(8)} ${screen}`);
      for (const p of problems) console.log("   ", p.check, p.detail);
    }
    await context.close();
  }
  return results;
}

function report(results: Result[], complete = false): void {
  writeFileSync(
    join(out, "metadata.json"),
    `${JSON.stringify(
      {
        complete,
        passed: complete && results.every((result) => result.problems.length === 0),
        source_sha: sourceSHA,
        head_sha: process.env.SCREENS_HEAD_SHA ?? sourceSHA,
        suite,
        color_scheme: colorScheme,
        viewports: VIEWPORTS.map(({ name, width, height }) => ({ name, width, height })),
        expected_screens: expectedScreens,
        captured: results.length,
        captured_at: new Date().toISOString(),
      },
      null,
      2,
    )}\n`,
  );
  writeFileSync(join(out, "report.json"), `${JSON.stringify(results, null, 2)}\n`);
  const esc = (t: string) => t.replace(/&/g, "&amp;").replace(/</g, "&lt;");
  const names = [...new Set(results.map((r) => r.screen))];
  const rows = names
    .map((name) => {
      const cells = VIEWPORTS.map((vp) => {
        const r = results.find((x) => x.screen === name && x.viewport === vp.name);
        if (!r) return "<td></td>";
        const list = r.problems.map((p) => `<li>${p.check}: ${esc(p.detail)}</li>`).join("");
        const whole = r.full ? `<br><a href="${r.full}">The whole page</a>` : "";
        return `<td><a href="${r.file}"><img src="${r.file}" loading="lazy" width="${vp.name === "phone" ? 195 : 400}"></a>${whole}${list ? `<ul>${list}</ul>` : ""}</td>`;
      }).join("");
      return `<tr><th>${esc(name)}</th>${cells}</tr>`;
    })
    .join("\n");
  writeFileSync(
    join(out, "index.html"),
    `<!doctype html><meta charset="utf-8"><title>Console screens</title><style>body{font:14px system-ui;margin:16px}th{text-align:left;vertical-align:top;padding-right:12px}td{vertical-align:top;padding:0 12px 24px 0}img{border:1px solid #ccc}li{color:#b00020;max-width:400px}</style><h1>${esc(suite)} · ${colorScheme}</h1><p>Tested commit ${esc(sourceSHA)} · ${complete ? "Complete" : "Partial capture"}</p><table><thead><tr><th>State</th>${VIEWPORTS.map((vp) => `<th>${vp.width} × ${vp.height}</th>`).join("")}</tr></thead><tbody>\n${rows}\n</tbody></table>\n`,
  );
}

/**
 * Export seeded console screens and the console's existing component gallery
 * to the output folder. Only ui-approval.png goes to the repository's
 * showcase/, because the session suite uploads it as a fixture.
 */
async function exportShowcase(browser: Browser, base: string): Promise<void> {
  const target = join(out, "showcase");
  const fixtures = join(repo, "showcase");
  mkdirSync(target, { recursive: true });
  for (const [name, screen] of Object.entries({
    agents: "agents",
    analytics: "usage-chart",
    home: "home",
    onboarding: "agent-setup-role",
    runs: "conversation-native-deliverable",
    "ui-agent-turn": "conversation-outcome-redirect",
  })) {
    const full = join(out, "desktop", `${screen}.full.png`);
    const image =
      name === "runs" && existsSync(full) ? full : join(out, "desktop", `${screen}.png`);
    copyFileSync(image, join(target, `${name}.png`));
  }
  // The gallery is deliberately outside the production build. Serve its
  // existing fixtures with Vite, alongside the same isolated seeded server.
  const port = await freePort();
  const gallery = `http://127.0.0.1:${port}`;
  const vite = spawn(
    process.execPath,
    [
      join(repo, "apps/console/node_modules/vite/bin/vite.js"),
      "--host",
      "127.0.0.1",
      "--port",
      String(port),
      "--strictPort",
    ],
    {
      cwd: join(repo, "apps/console"),
      env: { ...process.env, HUMAGEN_API: base },
      stdio: ["ignore", "pipe", "pipe"],
    },
  );
  let log = "";
  vite.stdout?.on("data", (d: Buffer) => {
    log += d;
  });
  vite.stderr?.on("data", (d: Buffer) => {
    log += d;
  });
  const context = await browser.newContext({
    viewport: { width: 1280, height: 800 },
    reducedMotion: "reduce",
    colorScheme,
    locale: "en-US",
    timezoneId: "UTC",
  });
  try {
    await waitFor(async () => {
      if (vite.exitCode !== null) throw new Error(`gallery exited: ${log}`);
      try {
        return (await fetch(`${gallery}/gallery.html`)).ok;
      } catch {
        return false;
      }
    }, "the gallery did not start");
    const page = await context.newPage();
    // The standalone gallery has no signed-in host to load reservations.
    // Give its finite fixture roster explicit hues, without a runtime fallback.
    const fixtureHues = async () => {
      await page.evaluate(async () => {
        const modulePath = "/src/agentHues.ts";
        const { setAgentHues } = await import(modulePath);
        setAgentHues({
          lead: 240,
          oncall: 330,
          releaser: 180,
          helper: 120,
          billing: 30,
          triage: 0,
        });
      });
      await page.locator("[data-accent='agent']").first().waitFor();
    };
    await page.goto(`${gallery}/gallery.html`, { waitUntil: "networkidle" });
    await fixtureHues();
    await page.evaluate(() => document.fonts.ready);
    await page.getByRole("heading", { name: "Console primitives" }).waitFor();
    await page.evaluate(() => window.scrollTo(0, 0));
    await page.screenshot({
      path: join(target, "primitives.png"),
      fullPage: true,
      animations: "disabled",
    });
    await page.goto(`${gallery}/gallery.html?message=m-approval`, { waitUntil: "networkidle" });
    await fixtureHues();
    const inbox = page.getByTestId("gallery-inbox");
    await inbox.getByRole("button", { name: /^Approve:/ }).waitFor();
    await inbox.screenshot({ path: join(fixtures, "ui-approval.png"), animations: "disabled" });
    console.log(`Showcase images written to ${target}, and ui-approval.png to ${fixtures}`);
  } finally {
    await context.close();
    vite.kill();
  }
}

async function startReviewConsole(browserBuild: string) {
  const host = await startHumagen(await freePort(), browserBuild);
  let preview: ChildProcess | undefined;
  const close = async () => {
    preview?.kill();
    host.proc.kill();
    await host.closeModel();
    rmSync(host.dir, { recursive: true, force: true });
  };
  try {
    const call = api(host.base);
    const fixtures = await seedSessionFixtures(call);
    const questions = await seedDecisionFixtures(call);
    const port = await freePort();
    // Vite serves the console in the local Storybook frame. The normal Go
    // server keeps its frame policy, and the console still uses its own API.
    preview = spawn(
      "pnpm",
      [
        "exec",
        "vite",
        "preview",
        "--host",
        "127.0.0.1",
        "--port",
        String(port),
        "--strictPort",
        "--outDir",
        browserBuild,
      ],
      {
        cwd: join(repo, "apps/console"),
        env: { ...process.env, HUMAGEN_API: host.base },
        stdio: "inherit",
      },
    );
    const origin = `http://127.0.0.1:${port}`;
    for (let attempt = 0; attempt < 100; attempt++) {
      if (preview.exitCode !== null)
        throw new Error(`Console preview exited with ${preview.exitCode}`);
      try {
        if ((await fetch(`${origin}/api/me`)).ok) {
          return {
            origin,
            close,
            paths: {
              session: fixtures.work.id,
              approval: fixtures.approval.id,
              review: fixtures.review.id,
              ...questions,
            },
          };
        }
      } catch {
        // The console is starting.
      }
      await sleep(100);
    }
    throw new Error(`Console preview did not start at ${origin}`);
  } catch (error) {
    await close();
    throw error;
  }
}

async function serveReview(baseline: string) {
  assert.equal(suite, "sessions", "Storybook review uses canonical session fixtures");
  const dir = resolve(repo, "node_modules/.cache/humagen-storybook");
  mkdirSync(dir, { recursive: true });
  const manifest = join(dir, "review.json");
  const inventory = readFileSync(
    join(repo, "docs/plans/humagen-experience-audit-2026-12-04/routes.csv"),
    "utf8",
  );
  const routes = [
    ...inventory.matchAll(/^(agents|conversation|library|settings|work),([\w-]+),(\/[^,\r\n]*),/gm),
  ].map(([, group, name, route]) => ({ group, name, route }));
  const before = await startReviewConsole(resolve(baseline));
  try {
    const after = await startReviewConsole(web);
    try {
      writeFileSync(
        manifest,
        JSON.stringify({
          before: { origin: before.origin, paths: before.paths },
          after: { origin: after.origin, paths: after.paths },
          routes,
        }),
      );
      console.log(`Storybook fixtures ready at ${manifest}`);
      await new Promise<void>((done) => {
        process.once("SIGINT", done);
        process.once("SIGTERM", done);
      });
    } finally {
      rmSync(manifest, { force: true });
      await after.close();
    }
  } finally {
    await before.close();
  }
}

async function main(): Promise<void> {
  if (process.env.SCREENS_REVIEW_BASELINE) {
    await serveReview(process.env.SCREENS_REVIEW_BASELINE);
    return;
  }
  if (showcase && only.length)
    throw new Error("SCREENS_SHOWCASE requires every screen; unset SCREENS_ONLY.");
  // Only a folder this script wrote, or a new one, is cleared.
  if (existsSync(out) && readdirSync(out).length > 0 && !existsSync(join(out, "report.json"))) {
    throw new Error(
      `${out} is not empty and holds no report.json, so it is not cleared. Set SCREENS_OUT to another folder.`,
    );
  }
  if (!showcaseOnly) {
    rmSync(out, { recursive: true, force: true });
    mkdirSync(out, { recursive: true });
    writeFileSync(join(out, "report.json"), "[]\n");
  }
  const executablePath = chromiumPath();
  const { base, proc, dir, closeModel } = await startHumagen(await freePort());
  let browser: Browser | undefined;
  try {
    if (suite === "sessions") {
      assert.ok(!showcase, "Showcase export uses SCREENS_SUITE=legacy");
      // Keep the server, development sign-in and local model fixtures shared.
      // Only the page scenarios and their seed API are canonical-session specific.
      const call = api(base);
      const fixtures = await seedSessionFixtures(call);
      const all = sessionScreens(fixtures);
      const unknown = only.filter((name) => !all.some((screen) => screen.name === name));
      assert.deepEqual(unknown, [], "SCREENS_ONLY names no canonical screen");
      const list = only.length ? all.filter((screen) => only.includes(screen.name)) : all;
      expectedScreens = list.map((screen) => screen.name);
      report([]);
      browser = await chromium.launch({ executablePath, args: ["--no-sandbox"] });
      const results = await capture(browser, base, list);
      assert.equal(
        results.length,
        list.length * VIEWPORTS.length,
        "Every requested state and width must be captured",
      );
      report(results, true);
      const failing = results.filter((result) => result.problems.length > 0);
      console.log(
        `\n${results.length} canonical screenshots in ${out}; ${failing.length} failed layout checks.`,
      );
      if (failing.length) process.exitCode = 1;
      return;
    }
    // A mistyped name would otherwise capture nothing and pass.
    const names = screens(ids0, async () => {
      throw new Error("Screen discovery cannot call the API.");
    }).map((screen) => screen.name);
    expectedScreens = only.length ? only : ["home-new", ...names];
    const unknown = only.filter((n) => n !== "home-new" && !names.includes(n));
    if (unknown.length) throw new Error(`SCREENS_ONLY names no screen: ${unknown.join(", ")}`);
    browser = await chromium.launch({ executablePath, args: ["--no-sandbox"] });
    const call = api(base);
    if (showcaseOnly) {
      const recorded = JSON.parse(readFileSync(join(out, "report.json"), "utf8")) as Result[];
      assert.ok(
        recorded.length > 0 && recorded.every((item) => item.problems.length === 0),
        "Showcase-only export requires a completed passing screen report",
      );
      for (const viewport of VIEWPORTS) {
        for (const screen of ["home-new", ...names]) {
          assert.ok(
            recorded.some((item) => item.viewport === viewport.name && item.screen === screen),
            `Missing recorded capture: ${viewport.name} ${screen}`,
          );
        }
      }
      await exportShowcase(browser, base);
      return;
    }
    const results: Result[] = [];

    // A person with nothing waiting and nothing new: Home's welcome. The
    // seeded files reach the inbox just after humagen starts listening, so it
    // is cleared until it stays empty.
    await emptied(call);
    if (only.length === 0 || only.includes("home-new")) {
      results.push(...(await capture(browser, base, [{ name: "home", path: "/" }], "-new")));
    }

    // Something in every list: announcements, a conversation, a failed run
    // whose alert waits on the person, and a schedule.
    // Knowledge sources, so the Context pages show them, and Launch names one.
    for (const [name, description] of [
      ["handbook", "How the company works"],
      ["release-notes", "Every release, newest first"],
    ]) {
      await call("POST", "/api/knowledge", { name, description });
    }
    const launch = await call<{ version: number }>("GET", "/api/projects/Launch/knowledge");
    await call("PUT", "/api/projects/Launch/knowledge", {
      version: launch.version,
      knowledge: ["handbook"],
    });
    await call("POST", "/api/projects", {
      name: "Support",
      description: "Customer tickets and escalations",
    });
    await call("POST", "/api/projects/~/announcements", {
      subject: "Office closed on Friday",
      text: "Agents keep running.",
    });
    await call("POST", "/api/projects/Launch/announcements", {
      subject: "Launch moves to November 4, after the smoke tests on every supported platform",
      text: "One more week for the smoke tests.",
    });
    // Agents on a provider with no key fail, and the seeded rule raises an
    // alert for each into the inbox: what needs the person on Home.
    const broken = [
      { name: "triage", description: "Sorts new tickets.", text: "Sort the backlog" },
      { name: "intake", description: "Reads the support queue.", text: "Read the new tickets" },
      {
        name: "billing",
        description: "Answers invoice questions.",
        text: "Check the open invoices",
      },
    ];
    for (const a of broken) {
      await call("POST", "/api/agents", {
        name: a.name,
        description: a.description,
        model: "unavailable",
        provider: "screens-broken",
        system_prompt: a.description,
      });
    }
    // More than twelve agents exercises the palette beyond the original hash.
    for (let i = 0; i < 13; i++) {
      await call("POST", "/api/agents", {
        name: `z-color-${i}`,
        description: "Color reservation example.",
        model: "screens-native",
        provider: "screens-native",
        system_prompt: "Help.",
      });
    }
    const ran = await call<{ id: string; thread?: string }>("POST", "/api/runs", {
      agent: "lead",
      text: "Summarize the launch plan",
    });
    await settled(call, ran.id);
    for (const a of broken) {
      const r = await call<{ id: string }>("POST", "/api/runs", { agent: a.name, text: a.text });
      await settled(call, r.id);
    }
    // Each failure's alert reaches the inbox after its run ends.
    await waitFor(
      async () => (await call<{ open: number }>("GET", "/api/inbox/count")).open >= broken.length,
      "the alerts did not reach the inbox",
    );
    await call("POST", "/api/schedules", {
      name: "weekly-summary",
      expression: "0 9 * * 1",
      agent: "lead",
      text: "Summarize the week",
      description: "A summary every Monday morning",
    });
    // Project rows cover empty and populated agent marks, plus read and unread inboxes.
    for (const name of ["triage", "intake"]) {
      await call("PUT", `/api/agents/${name}/home`, { project: "Support" });
    }
    const supportRun = await call<{ id: string }>("POST", "/api/runs", {
      agent: "triage",
      project: "Support",
      text: "Check new tickets",
    });
    await settled(call, supportRun.id);
    await waitFor(async () => {
      const p = await call<{ project: { unread: number; row_agents: string[] } }>(
        "GET",
        "/api/projects/Support",
      );
      return p.project.unread > 0 && p.project.row_agents.length === 2;
    }, "Support's project row has no agents or unread update");
    const files = await call<{ artifacts?: { id: string }[] }>("GET", "/api/artifacts");
    const ids: Ids = {
      task: ran.thread ?? ran.id,
      artifact: files.artifacts?.[0]?.id ?? "art-1",
      schedule: "weekly-summary",
      ...(await seedChats(call)),
      ...(await seedNative(call)),
      ...(await seedTimeline(call)),
    };
    results.push(...(await capture(browser, base, screens(ids, call))));

    report(results, true);
    if (showcase && results.every((r) => r.problems.length === 0)) {
      await exportShowcase(browser, base);
    }
    const failing = results.filter((r) => r.problems.length > 0);
    console.log(`\n${results.length} screenshots in ${out}, index.html shows them side by side.`);
    if (failing.length) {
      console.log(`\n${failing.length} failed a layout check:`);
      for (const r of failing) {
        for (const p of r.problems)
          console.log(`  ${r.viewport} ${r.screen} (${r.path}): ${p.check}: ${p.detail}`);
      }
      process.exitCode = 1;
    }
  } finally {
    await browser?.close();
    proc.kill();
    await closeModel();
    rmSync(dir, { recursive: true, force: true });
  }
}

main().catch((e) => {
  console.error(e instanceof Error ? e.message : e);
  process.exit(1);
});
