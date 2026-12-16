/**
 * Captures the transcript gallery (apps/console/transcript-gallery.html) for each
 * scene at phone and desktop width, in light and dark: the evidence for the
 * transcript's failures, connections, references and step cards. Run it
 * against a dev server already serving the console:
 *
 *   cd apps/console && pnpm exec vite --port 5391
 *   TRANSCRIPT_URL=http://127.0.0.1:5391 TRANSCRIPT_OUT=out \
 *     node --experimental-strip-types scripts/screens/transcript.ts
 *
 * Each scene names the interaction that shows it: a failed count opened to its
 * steps, a step group opened to its card.
 */
import assert from "node:assert/strict";
import { existsSync, mkdirSync } from "node:fs";
import { join } from "node:path";
import { chromium, type Page } from "playwright-core";

const base = process.env.TRANSCRIPT_URL ?? "http://127.0.0.1:5391";
const out = process.env.TRANSCRIPT_OUT ?? "transcript-screens";
const only = process.env.TRANSCRIPT_ONLY?.split(",").filter(Boolean);
const viewportOnly = process.env.TRANSCRIPT_VIEWPORT;
const themeOnly = process.env.TRANSCRIPT_THEME;
const viewports = [
  { width: 1280, height: 800 },
  { width: 390, height: 844 },
  { width: 320, height: 430 },
];

type Scene = { name: string; scene: string; act?: (page: Page) => Promise<void> };

/** Opens the first step group whose line matches, when it has a button that opens it. */
async function openGroup(page: Page, text: RegExp) {
  const line = page.getByRole("button", { name: text }).first();
  if ((await line.count()) && (await line.getAttribute("aria-expanded")) === "false")
    await line.click();
}

async function assertRetryDock(page: Page) {
  const list = page.getByRole("list", { name: "Active runs" });
  const row = list.getByRole("button", { name: /Retrying · attempt 13/ });
  const label = row.getByText("Retrying · attempt 13", { exact: true });
  await label.waitFor();
  const stop = list.getByRole("button", { name: "Stop GitHub Reviewer" });
  const [rowBox, labelBox, stopBox, listBox] = await Promise.all([
    row.boundingBox(),
    label.boundingBox(),
    stop.boundingBox(),
    list.boundingBox(),
  ]);
  assert.ok(rowBox && labelBox && stopBox && listBox);
  assert.ok(labelBox.x >= rowBox.x && labelBox.x + labelBox.width <= rowBox.x + rowBox.width);
  assert.ok(
    stopBox.x >= rowBox.x + rowBox.width && stopBox.x + stopBox.width <= listBox.x + listBox.width,
  );
  assert.equal(await label.evaluate((el) => getComputedStyle(el).whiteSpace), "nowrap");
  assert.ok(await list.evaluate((el) => el.scrollWidth <= el.clientWidth), "No sideways scroll");
  if ((page.viewportSize()?.width ?? 0) <= 390 && (page.viewportSize()?.height ?? 0) >= 640) {
    // Exercise the CSS hook Safari's visual viewport uses when its keyboard covers the page.
    await page.evaluate(() => {
      document.documentElement.dataset.keyboard = "";
    });
    const keyboard = await list.boundingBox();
    assert.ok(keyboard && keyboard.height <= 45, "The keyboard also limits the dock to one row");
    await page.evaluate(() => {
      delete document.documentElement.dataset.keyboard;
    });
  }
  if ((page.viewportSize()?.height ?? 0) < 640) {
    assert.ok(listBox.height <= 45, "A short phone keeps just one row visible");
    assert.ok(rowBox.height <= 45, "Retry stays on one line");
    assert.ok(stopBox.height >= 44, "Stop keeps its touch target");
    const agent = row.locator(".humagen-run-label > :first-child");
    const task = row.locator(".humagen-run-label > :nth-child(2)");
    const agentBox = await agent.boundingBox();
    assert.ok(agentBox && agentBox.width >= 35, "The agent has room before the status");
    assert.equal(await task.isVisible(), false, "Only the task yields its space");
    assert.match(
      (await row.getAttribute("aria-label")) ?? "",
      /Check the PR and write a long report/,
    );
  }
}

const scenes: Scene[] = [
  { name: "active-runs", scene: "active-runs", act: assertRetryDock },
  {
    name: "failed-delegated",
    scene: "failed",
    act: async (page) => {
      // After: the failed count opens straight to the failed steps.
      const failed = page.getByRole("button", { name: /2 failed/ }).first();
      if (await failed.count()) await failed.click();
      else await openGroup(page, /Read 2 files/);
    },
  },
  { name: "connect-card", scene: "connect" },
  { name: "pr-chips", scene: "refs" },
  {
    name: "tool-card",
    scene: "tools",
    act: async (page) => {
      const line = page.locator('[data-testid="step-group"] button[aria-expanded="false"]').first();
      if (await line.count()) await line.click();
      // Open the command's row and the tool search's row to their input and output.
      for (const tool of ["bash", "tool_search"]) {
        const row = page.locator(`[data-testid="tool-row"][data-tool="${tool}"] button`).first();
        if (await row.count()) await row.click();
      }
    },
  },
  { name: "running-step", scene: "running" },
  // A graph search drawn in its call: three paths, and a long best path whose caption is cut.
  { name: "result-graph", scene: "graph" },
  { name: "result-graph-long", scene: "graph-long" },
  // A source refused and then read at its full address: the line says retried, not failed.
  { name: "retried-source", scene: "retried" },
  {
    name: "retried-source-open",
    scene: "retried",
    act: async (page) => {
      await openGroup(page, /Checked 2 sources/);
      const row = page.locator('[data-testid="failure-reason"] button').first();
      if (await row.count()) await row.click();
    },
  },
];

function chrome(): string {
  const found = [
    process.env.CHROMIUM,
    "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
    "/usr/bin/google-chrome",
    "/usr/bin/chromium",
  ].find((c) => c && existsSync(c));
  if (!found) throw new Error("No Chrome found; set CHROMIUM.");
  return found;
}

const browser = await chromium.launch({ executablePath: chrome(), args: ["--no-sandbox"] });
try {
  for (const theme of ["light", "dark"] as const)
    for (const vp of viewports) {
      if (themeOnly && theme !== themeOnly) continue;
      if (viewportOnly && viewportOnly !== `${vp.width}x${vp.height}`) continue;
      const context = await browser.newContext({
        viewport: vp,
        deviceScaleFactor: 2,
        colorScheme: theme,
        reducedMotion: "reduce",
        hasTouch:
          vp.height < 640 || (only?.length === 1 && only[0] === "active-runs" && vp.width <= 390),
        isMobile:
          vp.height < 640 || (only?.length === 1 && only[0] === "active-runs" && vp.width <= 390),
      });
      const page = await context.newPage();
      // Gallery data is local; a retry dock's nested-call trace is empty.
      await page.route("**/api/v1/**", (route) =>
        route.fulfill({
          json: { nodes: [], hidden: 0, truncated: false },
        }),
      );
      for (const s of scenes) {
        if (only && !only.includes(s.name)) continue;
        if (vp.height < 640 && s.name !== "active-runs") continue;
        await page.goto(`${base}/transcript-gallery.html?scene=${s.scene}&theme=${theme}`, {
          waitUntil: "networkidle",
        });
        await page.locator("article").first().waitFor();
        await s.act?.(page);
        await page.waitForTimeout(400);
        const dir = join(out, theme, `${vp.width}x${vp.height}`);
        mkdirSync(dir, { recursive: true });
        await page.screenshot({ path: join(dir, `${s.name}.png`) });
      }
      await context.close();
    }
} finally {
  await browser.close();
}
