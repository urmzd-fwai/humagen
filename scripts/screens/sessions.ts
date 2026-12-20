import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import type { Page, Route } from "playwright-core";
import { defaultCopy } from "../../packages/components/src/copy.ts";
import {
  ALERT_TITLE,
  FINDING_TITLE,
  REVIEW_TITLE,
  type SessionFixtures,
  SIDE_ASK,
  STEP_LIMIT_ANSWER,
} from "./session-fixtures.ts";
import {
  assertCalmFocus,
  assertSources,
  dressSources,
  focusLog,
  hoverRow,
  hoverState,
  previewReason,
  resizeSidebar,
} from "./sidebar-sources.ts";

export interface SessionScreen {
  name: string;
  path: string;
  act?: (page: Page) => Promise<void>;
}

const composer = (page: Page) => page.locator('form[aria-label="Message"] textarea');

async function readySession(page: Page): Promise<void> {
  await composer(page).waitFor();
  // The Details button says how many calls are running ("Details, 1 working").
  await page.getByRole("button", { name: /^Details(, \d+ working)?$/ }).waitFor();
}

async function assertComposerFooterAlignment(page: Page): Promise<void> {
  const footer = page.locator('[data-layer="composer-footer"]');
  const notice = footer.locator('[data-layer="ai-notice"]');
  const meter = footer.locator('[data-layer="usage-meter"]');
  if ((page.viewportSize()?.width ?? 0) < 768) {
    assert.equal(await notice.isVisible(), false, "The notice stays in the phone menu");
    assert.equal(await meter.isVisible(), false, "Context is in Details");
    assert.equal(await footer.boundingBox(), null, "No blank context row");
    return;
  }
  await meter.waitFor();
  const [prompt, usage] = await Promise.all([
    page.locator('form[aria-label="Message"]').boundingBox(),
    meter.boundingBox(),
  ]);
  assert.ok(prompt && usage);
  await notice.waitFor();
  const disclaimer = await notice.boundingBox();
  assert.ok(disclaimer && disclaimer.y >= prompt.y + prompt.height - 1);
  if (prompt.width < 368) {
    assert.ok(disclaimer.y >= usage.y + usage.height - 1, "A narrow pane keeps separate rows");
    return;
  }
  assert.ok(
    Math.abs(disclaimer.y + disclaimer.height / 2 - (usage.y + usage.height / 2)) <= 1,
    "The notice and context meter share the same vertical center",
  );
  assert.ok(usage.x - (disclaimer.x + disclaimer.width) >= 11, "The meter has its own space");
}

/** The session's Files: the Workspace drawer, a dialog on a phone and beside the thread on a wide screen. */
const workspace = (page: Page) => page.getByRole("dialog", { name: "Workspace", exact: true });

async function workspaceReady(page: Page): Promise<void> {
  const panel = workspace(page);
  await panel.waitFor();
  const viewport = page.viewportSize();
  assert.ok(viewport);
  const bounds = await panel.boundingBox();
  assert.ok(bounds && bounds.x >= -1 && bounds.x + bounds.width <= viewport.width + 1);
}

async function filesReady(page: Page): Promise<void> {
  await workspaceReady(page);
  const panel = workspace(page);
  const browser = panel.locator('[data-slot="file-browser"]');
  await browser.waitFor();
  const picker = browser.getByRole("button", {
    name: defaultCopy.workspaceFiles.files,
    exact: true,
  });
  if (await picker.isVisible()) {
    await picker.click();
    await page
      .getByRole("dialog", { name: defaultCopy.workspaceFiles.files, exact: true })
      .getByRole("button", { name: "plan.md", exact: true })
      .click();
  } else {
    await browser.getByRole("button", { name: "plan.md", exact: true }).click();
  }
  const editor = panel.getByRole("textbox", {
    name: defaultCopy.editor.edit("plan.md"),
    exact: true,
  });
  await editor.waitFor();
  assert.equal(
    await editor.inputValue(),
    "# Launch plan\n\n- Keep November 12\n- Developer owns the briefing\n- Review the draft on Monday\n",
    "The native work-session file must contain the completed multi-step draft",
  );
  await panel
    .getByRole("button", { name: defaultCopy.workspaceFiles.preview, exact: true })
    .click();
  await panel.getByRole("heading", { name: "Launch plan", exact: true }).waitFor();
  const owner = panel.getByText("Developer owns the briefing", { exact: true });
  await owner.waitFor();
  await owner.scrollIntoViewIfNeeded();
  if ((page.viewportSize()?.width ?? 0) >= 1024) await assertComposerFooterAlignment(page);
}

/**
 * DES-076: from 1024px a session's pane has one width for every tab, so the
 * header keeps its view buttons beside any of them. Opens Details, then each
 * view the header offers (the Workspace, Terminal, Browser, then Changes, the
 * state captured), and checks the switcher stays wide and neither the pane
 * nor the conversation moves. Under 1024px the pane is a sheet over the page.
 */
async function paneTabsReady(page: Page): Promise<void> {
  await readySession(page);
  await page.getByTestId("session-panel").first().waitFor();
  if ((page.viewportSize()?.width ?? 0) < 1024) return;
  // The dock eases to its width: wait until two reads 100ms apart agree.
  const measure = async () => {
    await page.evaluate(() => {
      (globalThis as { lastDock?: number }).lastDock = undefined;
    });
    await page.waitForFunction(
      () => {
        const g = globalThis as { lastDock?: number };
        const dock = document.querySelector(".humagen-inspector-dock");
        const width = dock?.getBoundingClientRect().width ?? 0;
        const same = width > 0 && width === g.lastDock;
        g.lastDock = width;
        return same;
      },
      undefined,
      { polling: 100 },
    );
    return page.evaluate(() => {
      const width = (selector: string) =>
        Math.round(document.querySelector(selector)?.getBoundingClientRect().width ?? 0);
      return {
        pane: width(".humagen-inspector-dock > .humagen-inspector[open]"),
        conversation: width("[data-docked]"),
        switcher: document
          .querySelector("[data-session-switcher]")
          ?.getAttribute("data-session-switcher"),
      };
    });
  };
  const first = await measure();
  assert.equal(first.switcher, "wide", "Details leaves the header its view buttons");
  assert.ok(first.pane >= 320, "the pane is docked beside the conversation");
  for (const view of ["files", "terminal", "browser", "changes"]) {
    // A view the session cannot open yet (no sandbox) says why instead; it is skipped.
    const button = page.locator(
      `[data-session-switcher] > button[data-session-view="${view}"]:not([aria-disabled="true"])`,
    );
    if (!(await button.count())) continue;
    await button.click();
    await page.waitForURL((url) =>
      view === "files"
        ? url.searchParams.get("panel") === "files"
        : url.searchParams.get("bench") === view,
    );
    assert.deepEqual(
      await measure(),
      first,
      `${view} keeps the pane, the conversation and the header`,
    );
  }
}

/** A bounded acceptance set. Every state is captured at each configured width and theme. */
/**
 * A session's Details with its Memory section in view. Two notes are kept
 * through the session's real memory route; a proposal, which only the memory
 * agent makes, is added in the browser. A console from before the section
 * shows Details as it was, so the same state captures both.
 */
async function memoryReady(page: Page, session: string): Promise<void> {
  await readySession(page);
  const section = page.locator('[data-section="memory"]');
  const details = page.getByTestId("session-panel").first();
  await details.waitFor();
  await page.locator('[data-section="environment"]').first().waitFor();
  if ((await section.count()) === 0) {
    await page.waitForTimeout(500);
    if ((await section.count()) === 0) return;
  }
  const id = session.split("/").pop() ?? "";
  const origin = new URL(page.url()).origin;
  const path = `/api/sessions/${id}/memory`;
  const held = await page.request.get(`${origin}${path}`);
  const notes = ((await held.json()) as { notes: { text: string }[] }).notes;
  for (const text of [
    "We keep the launch on November 12; marketing has booked the press slot.",
    "The developer owns the briefing; review the draft with Lena on Monday.",
  ])
    if (!notes.some((n) => n.text === text)) {
      const r = await page.request.post(`${origin}${path}`, {
        data: { text },
        headers: { origin },
      });
      assert.equal(r.status(), 201, await r.text());
    }
  // The console reads the notes at their v1 path.
  await page.route(new RegExp(`/api/v1/sessions/${id}/memory$`), async (route) => {
    const response = await route.fetch();
    const body = await response.json();
    body.notes.push({
      id: "m_screens_proposal",
      text: "Open question: does the press kit need the pricing page?",
      source: "consolidated",
      status: "pending",
      at: new Date().toISOString(),
    });
    await route.fulfill({ response, json: body });
  });
  // Beside the sidebar and the docked Details at 1024, the session's header
  // has no room left for its title (a fault of the header, not of Memory):
  // the sidebar is folded there, as a person reading Details would.
  const width = page.viewportSize()?.width ?? 0;
  if (width >= 1024 && width < 1280)
    await page.evaluate(() => localStorage.setItem("humagen.sidebar", "0"));
  await page.reload();
  await readySession(page);
  await page.evaluate(() => localStorage.removeItem("humagen.sidebar"));
  await section.getByText(defaultCopy.sessionPanel.memoryProposed, { exact: true }).waitFor();
  await section.scrollIntoViewIfNeeded();
  await page.evaluate(() => document.fonts.ready);
}

export function sessionScreens(ids: SessionFixtures): SessionScreen[] {
  const session = `/messages/${ids.work.id}`;
  return [
    // A shared session's menu, which offers Side Thread; before side threads, without it.
    {
      name: "session-shared",
      path: `/messages/${ids.shared.id}`,
      act: async (page) => {
        await readySession(page);
        const phone = (page.viewportSize()?.width ?? 0) < 768;
        await (phone
          ? page.getByRole("button", { name: "Session actions", exact: true })
          : page.locator('h1 button[aria-haspopup="menu"]')
        ).click();
        await page.getByRole("menu", { name: "Session actions" }).waitFor();
      },
    },
    ...(ids.side ? sideThreadScreens(ids.shared.id, ids.side.id) : []),
    // Share offers #pricing, restricted to its members; before restricted channels, open.
    {
      name: "share-restricted-channel",
      path: `/messages/${ids.draft}?share=1`,
      act: async (page) => {
        const channel = page.locator('select:has(option[value="pricing"])');
        await channel.waitFor();
        await channel.selectOption("pricing");
      },
    },
    {
      name: "session-inline-code",
      path: `/messages/${ids.inlineCode.id}`,
      act: async (page) => {
        await readySession(page);
        const answer = page.getByRole("article", { name: "Screens Writer message", exact: true });
        await answer.getByText("ok example.com/calc", { exact: true }).waitFor();
        await page.evaluate(() => document.fonts.ready);
        const fragments = await answer.locator(".aui-prose code").evaluateAll((nodes) =>
          nodes.flatMap((node) => {
            const parent = node.closest("p")?.getBoundingClientRect();
            if (!parent) throw new Error("Inline code must belong to prose");
            return Array.from(node.getClientRects(), (rect) => ({
              left: rect.left,
              right: rect.right,
              min: parent.left,
              max: parent.right,
            }));
          }),
        );
        assert.ok(fragments.length >= 3, "The recorded short chips and long path must render");
        for (const fragment of fragments)
          assert.ok(
            fragment.left >= fragment.min - 1 && fragment.right <= fragment.max + 1,
            `Inline code escapes its text column: ${JSON.stringify(fragment)}`,
          );
      },
    },
    {
      // A real run that reached its step limit: the runtime asked for its
      // answer with tools withheld, and the console says it may be incomplete.
      name: "session-step-limit",
      path: `/messages/${ids.stepLimit.id}`,
      act: async (page) => {
        await readySession(page);
        await page.getByText(defaultCopy.stepLimit.title, { exact: true }).first().waitFor();
        await page.getByText(STEP_LIMIT_ANSWER, { exact: true }).first().waitFor();
      },
    },
    {
      // The same reader, whose last answer was empty: the run failed at its
      // step limit, and the card says what to do.
      name: "session-step-limit-failed",
      path: `/messages/${ids.stepLimitFailed.id}`,
      act: async (page) => {
        await readySession(page);
        await page.getByText(defaultCopy.runFailure.because.max_iterations).first().waitFor();
      },
    },
    {
      // Usage over the fixtures: the reader's answer at its step limit is
      // its own series, apart from runs completed without help.
      name: "usage-step-limit",
      path: "/settings/usage",
      act: async (page) => {
        const legend = page.getByText(defaultCopy.usagePage.stepLimited, { exact: true }).first();
        await legend.waitFor();
        await page.getByRole("group", { name: defaultCopy.usagePage.chartLabel }).waitFor();
      },
    },
    {
      name: "session-uploads",
      path: session,
      act: async (page) => {
        await readySession(page);
        // Reloaded from the actual session API, rather than the composer's local draft.
        const message = page
          .getByRole("article", { name: "Message from Developer", exact: true })
          .first();
        await message.scrollIntoViewIfNeeded();
        const uploads = message.getByRole("list", { name: defaultCopy.details.used.uploads });
        const capture = uploads.getByRole("link", { name: "capture.png" });
        const [download] = await Promise.all([page.waitForEvent("download"), capture.click()]);
        assert.equal(download.suggestedFilename(), "capture.png");
        await uploads.getByText("launch-notes.txt", { exact: true }).waitFor();
      },
    },
    {
      name: "composer-attachments",
      path: "/",
      act: async (page) => {
        await composer(page).waitFor();
        await page.locator('input[type="file"]').setInputFiles({
          name: "capture.png",
          mimeType: "image/png",
          buffer: readFileSync(new URL("../../showcase/ui-approval.png", import.meta.url)),
        });
        await page.getByText("capture.png", { exact: true }).waitFor();
        await composer(page).fill("Inspect this screenshot.");
      },
    },
    {
      name: "new",
      path: "/",
      act: async (page) => {
        await composer(page).waitFor();
        const width = page.viewportSize()?.width ?? 0;
        await page.evaluate(() => document.fonts.ready);
        if (width >= 768) {
          const project = page.getByRole("button", { name: /^Project:/ });
          await project.waitFor();
          const greeting = await page.getByRole("heading", { level: 1 }).boundingBox();
          const form = await page.getByRole("form", { name: "Message" }).boundingBox();
          const stage = await page.locator(".humagen-home-stage").boundingBox();
          assert.ok(greeting && form && stage);
          // From a tablet up, the mark, the greeting and the prompt are one group a
          // little above the middle; a phone keeps the prompt at the lower edge.
          const gap = form.y - greeting.y - greeting.height;
          assert.ok(gap > 40, "The greeting has room above the prompt");
          assert.ok(gap < 96, "The prompt sits with the greeting");
          assert.ok(
            (greeting.y + form.y + form.height) / 2 < stage.y + stage.height / 2,
            "The greeting and the prompt sit above the middle",
          );
          assert.ok(Math.abs(greeting.x + greeting.width / 2 - form.x - form.width / 2) <= 1);
          await project.click();
          const pane = page.getByRole("dialog", { name: defaultCopy.chat.menu });
          await pane.waitFor();
          const paneBounds = await pane.boundingBox();
          const scopeBounds = await project.boundingBox();
          const height = page.viewportSize()?.height ?? 0;
          assert.ok(paneBounds && scopeBounds);
          // The + menu opens on the side of the prompt with more room (ComposerPaneMenu),
          // clear of the scope it opened from and inside the window.
          const opensUp = scopeBounds.y - 8 > height - form.y - form.height - 8;
          assert.ok(
            opensUp
              ? paneBounds.y + paneBounds.height <= scopeBounds.y + 1
              : paneBounds.y >= form.y + form.height - 1,
            `The project menu opens ${opensUp ? "above the scope" : "below the prompt"}`,
          );
          assert.ok(
            paneBounds.y >= 0 && paneBounds.y + paneBounds.height <= height + 1,
            "The project menu stays inside the window",
          );
          await project.click();
          await pane.waitFor({ state: "hidden" });
          return;
        }
        const shortcut = page.locator("[data-composer-context]:visible").first();
        await shortcut.waitFor();
        const bounds = await shortcut.boundingBox();
        const form = await page.getByRole("form", { name: "Message" }).boundingBox();
        assert.ok(
          bounds && form && Math.abs(bounds.x - form.x) <= 1,
          "Context starts at the composer’s left edge",
        );
        if (width < 390) return;
        const alignment = await composer(page).evaluate((field) => {
          const rect = field.getBoundingClientRect();
          const style = getComputedStyle(field);
          const text = rect.top + parseFloat(style.paddingTop) + parseFloat(style.lineHeight) / 2;
          return [...(field.parentElement?.querySelectorAll("button") ?? [])]
            .filter((b) => b.offsetWidth)
            .map((button) => {
              const bounds = button.getBoundingClientRect();
              return {
                name: button.getAttribute("aria-label"),
                offset: bounds.top + bounds.height / 2 - text,
              };
            });
        });
        assert.ok(alignment.length >= 2, "Idle actions are visible");
        for (const control of alignment)
          assert.ok(
            Math.abs(control.offset) <= 1,
            `${control.name} is ${control.offset}px off center`,
          );
      },
    },
    {
      name: "home-skills",
      path: "/",
      act: async (page) => {
        const field = composer(page);
        await field.waitFor();
        await page.route("**/api/v1/skills?**", (route) =>
          route.fulfill({
            json: {
              skills: [
                {
                  name: "review-change",
                  description: "Check a change before publishing",
                  from: "",
                },
              ],
            },
          }),
        );
        await page.reload();
        await field.fill("Review this draft");
        const picker = page.getByRole("dialog", { name: defaultCopy.chat.menu });
        // Skills are a row of + at every width: no separate control sits above the prompt.
        await page.getByRole("button", { name: defaultCopy.chat.plus, exact: true }).click();
        await picker
          .getByRole("button", { name: defaultCopy.chat.picker.skills, exact: true })
          .click();
        const search = picker.getByRole("searchbox", { name: defaultCopy.chat.picker.findSkill });
        await search.fill("change");
        await search.press("Enter");
        await page.waitForFunction(
          () =>
            (document.getElementById("composer-input") as HTMLTextAreaElement)?.value ===
            "/review-change Review this draft",
        );
        assert.equal(new URL(page.url()).pathname, "/");
        await field.fill("/review-change Review this draft /");
        await field.press("End");
        const command = page.getByRole("option", { name: /review-change/ });
        await command.waitFor();
        assert.equal(await command.getAttribute("aria-disabled"), "true");
        const bounds = await command.boundingBox();
        const composerBounds = await field.boundingBox();
        assert.ok(
          bounds && composerBounds && bounds.y < composerBounds.y,
          "Commands open above the dock",
        );
      },
    },
    {
      name: "home-next-actions",
      path: "/",
      act: async (page) => {
        const origin = new URL(page.url()).origin;
        const me = await (await page.request.get(`${origin}/api/me`)).json();
        const branding = await (await page.request.get(`${origin}/api/branding`)).json();
        await page.route("**/api/v1/runs", async (route) => {
          const response = await route.fetch();
          const body = await response.json();
          const source = body.runs.find(
            (run: { thread: string; parent?: string; status: string }) =>
              run.thread === ids.work.id && !run.parent && run.status === "completed",
          );
          assert.ok(source, "the suggestion has a readable source run");
          body.runs = [
            {
              ...source,
              agent: branding.entry_agent,
              actor: { id: me.principal.subject, user: me.principal.subject },
              outcome: {
                kind: "recommendation",
                summary: "The plan has an owner and a review date.",
                next_action: "Confirm the launch briefing with the owner.",
              },
            },
          ];
          await route.fulfill({ response, json: body });
        });
        await page.reload();
        const preview = page
          .locator("summary")
          .filter({ hasText: defaultCopy.home.suggestedActions });
        await preview.click();
        await page.getByRole("button", { name: defaultCopy.home.draftAction }).waitFor();
        // A next step is dismissed from its ⋯ (RFC 0019 slice 6).
        await page.getByRole("button", { name: defaultCopy.home.stepMore }).waitFor();
      },
    },
    {
      name: "navigation",
      path: "/",
      act: async (page) => {
        const opener = page.getByRole("button", { name: /^Open sidebar/ });
        if (await opener.isVisible()) await opener.click();
        const sections = page.getByRole("navigation", { name: "Sections", exact: true });
        if (
          (await page.getByTestId("drawer-button").count()) &&
          (page.viewportSize()?.width ?? 0) < 768
        ) {
          const drawer = page.getByRole("complementary", { name: "Navigation" });
          await drawer.waitFor();
          assert.equal((await drawer.boundingBox())?.width, page.viewportSize()?.width);
          await sections.getByRole("link", { name: "Agents", exact: true }).click();
          await drawer.waitFor({ state: "hidden" });
          await page.waitForURL("**/agents");
          await page.getByTestId("drawer-button").click();
          await drawer.waitFor();
        }
        // Settings opens from the account row, not from Sections.
        for (const name of [
          "New",
          "Sessions",
          "Alerts",
          "Approvals",
          "Projects",
          "Agents",
          "Skills",
          "Library",
          "Automations",
          "Store",
        ])
          await sections.getByRole("link", { name: new RegExp(`^${name}(?:[ ,]|$)`) }).waitFor();
      },
    },
    {
      name: "composer-menu",
      path: "/",
      act: async (page) => {
        await composer(page).fill("Keep this unsent draft while choosing context.");
        // The session's settings under +: the menu opens with its rows, and the draft stays.
        await page.getByRole("button", { name: defaultCopy.chat.plus, exact: true }).click();
        const menu = page.getByRole("dialog", { name: defaultCopy.chat.menu, exact: true });
        for (const id of ["project", "agents", "repos"])
          await menu.locator(`[data-pane-row="${id}"]`).waitFor();
        // Runs here are not sandboxed, so there is no image to choose and no row for it.
        assert.equal(await menu.locator('[data-pane-row="image"]').count(), 0);
        assert.equal(
          await composer(page).inputValue(),
          "Keep this unsent draft while choosing context.",
        );
      },
    },
    {
      name: "sessions",
      path: "/sessions",
      act: async (page) => {
        await page.getByRole("heading", { name: "Sessions", exact: true }).waitFor();
        await page.locator(`main a[href="${session}"]`).first().waitFor();
      },
    },
    {
      name: "sessions-agent-alignment",
      path: "/sessions",
      act: async (page) => {
        await page.route("**/api/v1/sessions?*", async (route) => {
          // The thread view of the same route is the sidebar's, not this table's.
          if (new URL(route.request().url()).searchParams.get("view")) return route.fallback();
          const response = await route.fetch();
          const json = await response.json();
          const rows = json.sessions ?? [];
          if (rows[1]) rows[1] = { ...rows[1], agent: "legacy-worker" };
          await route.fulfill({ response, json });
        });
        await page.reload();
        const table = page.getByRole("table", { name: "Sessions" });
        await table.getByRole("row").nth(2).waitFor();
        // The Agent column shows by the table's own width (DataTable, 36rem), not the window's.
        const wide = await page
          .locator("[data-table-width]")
          .first()
          .evaluate(
            (element) =>
              element.getBoundingClientRect().width >=
              36 * Number.parseFloat(getComputedStyle(document.documentElement).fontSize),
          );
        const agentHeading = table.locator("thead th").filter({ hasText: /^Agent$/ });
        if (!wide) {
          assert.equal(
            await agentHeading.isVisible(),
            false,
            "a narrow table hides the Agent column",
          );
        } else {
          const legacy = table.getByText("Legacy Worker", { exact: true });
          await legacy.waitFor();
          const labelX = await legacy.evaluate((element) => element.getBoundingClientRect().left);
          const headingX = await agentHeading.evaluate((element) => {
            const range = document.createRange();
            range.selectNodeContents(element);
            return range.getBoundingClientRect().left;
          });
          assert.ok(
            Math.abs(headingX - labelX) <= 1,
            `Agent heading starts at ${headingX}px and agent names at ${labelX}px`,
          );
        }
      },
    },
    {
      name: "sessions-selection",
      path: "/sessions",
      act: async (page) => {
        const table = page.getByRole("table", { name: "Sessions" });
        await table.getByRole("checkbox", { name: "Select All Loaded", exact: true }).check();
        await page
          .getByRole("toolbar", { name: "Session selection" })
          .getByText(/ selected$/)
          .waitFor();
      },
    },
    {
      name: "alerts",
      path: "/alerts",
      act: async (page) => {
        await page.getByRole("heading", { name: "Alerts", exact: true }).waitFor();
        await page.getByText(ALERT_TITLE, { exact: true }).waitFor();
        const alerts = page.getByRole("list", { name: "Alerts", exact: true });
        await alerts.getByRole("button", { name: "Review Approval", exact: true }).waitFor();
        const rows = alerts.getByRole("listitem");
        // The fixture's alert, the parked approval, the failure of the run
        // that failed at its step limit, and the online eval of the run that
        // answered there (step_limit).
        assert.equal(await rows.count(), 4);
        const layout = () =>
          rows.evaluateAll((items) =>
            items.map((item) => {
              const { top, height: rowHeight, right } = item.getBoundingClientRect();
              // The row's actions; the triage line under the title opens a panel, not an action.
              const boxes = [
                ...item.querySelectorAll("button:not([aria-controls^='triage-'])"),
              ].map((button) => button.getBoundingClientRect());
              const lead = boxes[0]?.y ?? top;
              const title = item.querySelector("a > span");
              return {
                // The table has a track for each column; a stacked row has the box and the alert.
                table: getComputedStyle(item).gridTemplateColumns.split(" ").length > 2,
                rowHeight,
                right,
                titleLines: title
                  ? Math.round(
                      title.getBoundingClientRect().height /
                        Number.parseFloat(getComputedStyle(title).lineHeight),
                    )
                  : 0,
                buttons: boxes.map((box) => ({
                  x: box.x,
                  y: box.y - top,
                  fromLead: box.y - lead,
                  width: box.width,
                  right: box.right,
                })),
              };
            }),
          );
        type Row = Awaited<ReturnType<typeof layout>>[number];
        // A stacked title may take a second line, which moves the actions down together.
        const slots = (row: Row) =>
          row.buttons.map(({ x, fromLead, width, right }) => ({ x, fromLead, width, right }));

        const initial = await layout();
        const [first, second] = initial;
        assert.ok(first && second, "the fixture has two alerts");
        const table = first.table;
        assert.equal(second.table, table, "both rows use one layout");
        assert.equal(first.buttons.length, 3, "the fixture can manage alerts");
        if (table) {
          assert.ok(Math.abs(first.rowHeight - second.rowHeight) <= 1, "equal row heights");
          assert.deepEqual(first.buttons, second.buttons, "the same three action slots");
        } else {
          assert.deepEqual(slots(first), slots(second), "the same three action slots");
        }
        assert.ok(
          initial.every(({ buttons, right }) => buttons.every((button) => button.right < right)),
          "every action stays inside the row",
        );

        // Dynamic content can be longer than either fixture, without shifting a control.
        const secondRow = rows.nth(1);
        await secondRow.evaluate((row) => {
          const title = row.querySelector("a > span");
          const action = row.querySelector("button:not([aria-controls^='triage-']) > span");
          if (title)
            title.textContent = "A title for an alert with unusually long details ".repeat(5);
          if (action)
            action.textContent = "Review the very long approval details before continuing";
        });
        const long = await layout();
        const lengthened = long[1];
        assert.ok(lengthened, "the lengthened alert is still listed");
        if (table) {
          assert.deepEqual(long, initial, "long labels do not resize rows or action slots");
        } else {
          // Touch has no tooltip, so a stacked row shows the second line of a long title.
          assert.equal(lengthened.titleLines, 2, "a stacked title takes two lines");
          assert.deepEqual(
            slots(lengthened),
            slots(second),
            "long labels do not move action slots",
          );
        }
        await page.reload();
        await alerts.getByRole("button", { name: "Review Approval", exact: true }).waitFor();
      },
    },
    {
      // Every alert is labelled as it opens: here by the rules, since the
      // fixture's workspace chose no triage agent. Its line opens the panel.
      name: "alerts-triage",
      path: "/alerts",
      act: async (page) => {
        await page.getByText(ALERT_TITLE, { exact: true }).waitFor();
        const toggle = page.getByRole("button", {
          name: `Show suggested triage for ${ALERT_TITLE}`,
          exact: true,
        });
        await toggle.click();
        const panel = page.getByRole("region", { name: "Suggested triage", exact: true });
        await panel.waitFor();
        await panel.getByText("Probable cause", { exact: true }).waitFor();
        assert.equal(await toggle.getAttribute("aria-expanded"), "true");
        assert.match(page.url(), /[?&]alert=al-/, "the open triage has an address");
        // A person who may change the alert says whether the triage is right (slice 6).
        await panel
          .getByRole("button", { name: defaultCopy.attention.triage.notRight, exact: true })
          .waitFor();
      },
    },
    {
      // A kind muted after three dismissals, dressed in the browser only, since
      // the fixture dismisses no suggestions: Notifications lists it with Turn On.
      name: "notifications-muted",
      path: "/settings/notifications",
      act: async (page) => {
        await page.route(/\/api\/v1\/preferences(?:\?|$)/, async (route) => {
          if (route.request().method() !== "GET") return route.fallback();
          const response = await route.fetch();
          const body = await response.json();
          await route.fulfill({
            response,
            json: { ...body, muted_suggestions: ["agent.unused", "project.weekly_update"] },
          });
        });
        await page.reload();
        await page
          .getByRole("heading", { name: defaultCopy.suggestions.mutedTitle, exact: true })
          .waitFor();
        await page.getByRole("button", { name: defaultCopy.suggestions.turnOn }).first().waitFor();
      },
    },
    {
      // A project's Action items with one an agent proposed (record_outcome's
      // next_actions), dressed in the browser only, since the local model
      // proposes none.
      name: "project-action-items",
      path: "/projects/Launch",
      act: async (page) => {
        await page.route(/\/api\/v1\/projects\/Launch\/action-items(?:\?|$)/, async (route) => {
          const base = {
            source_run: "run-screens",
            thread: ids.work.id,
            title: "Launch plan",
            can_start: true,
          };
          await route.fulfill({
            json: {
              items: [
                { ...base, id: "ai-1", text: "Confirm the launch briefing with the owner." },
                {
                  ...base,
                  id: "ai-2",
                  text: "Draft the customer email for November 12.",
                  proposed: true,
                },
              ],
              next: "",
            },
          });
        });
        await page.reload();
        await page
          .getByRole("heading", { name: defaultCopy.projects.actionItems.title, exact: true })
          .waitFor();
        await page
          .getByText(defaultCopy.projects.actionItems.status.proposed, { exact: true })
          .first()
          .waitFor();
      },
    },
    {
      name: "agents",
      path: "/agents",
      act: async (page) => {
        await page.getByRole("heading", { name: "Agents", exact: true }).waitFor();
        await page.getByRole("button", { name: "New Agent", exact: true }).waitFor();
      },
    },
    {
      name: "agent-instructions",
      path: "/agents",
      act: async (page) => {
        const card = page.locator('[data-linked-card]:has(a[href="/agents/approver"])');
        const description = card.locator("p").first();
        await description.waitFor();
        await description.evaluate((el: HTMLElement) => {
          const selection = window.getSelection();
          selection?.selectAllChildren(el);
          el.click();
          selection?.removeAllRanges();
        });
        assert.equal(new URL(page.url()).pathname, "/agents");
        await description.click();
        await page.waitForURL(/\/agents\/approver(?:\/prompt)?$/);
        await page.goto(new URL("/agents/approver/general", page.url()).href);
        const picker = page.getByRole("button", { name: "Section Profile" });
        const compact = await page.evaluate(() => matchMedia("(max-width: 1023px)").matches);
        if (compact) await picker.click();
        await page.getByRole("link", { name: "Instructions", exact: true }).click();
        if (compact) {
          await page.getByRole("dialog", { name: "Agent settings" }).waitFor({ state: "hidden" });
          await page.getByRole("button", { name: "Section Instructions" }).waitFor();
        }
        const prompt = page.locator("#agent-prompt");
        await prompt.waitFor();
        const readable = await prompt.evaluate((el: HTMLTextAreaElement) => {
          el.select();
          const selected = el.selectionEnd === el.value.length && el.value.length > 0;
          el.setSelectionRange(0, 0);
          el.blur();
          return (
            selected &&
            !el.disabled &&
            el.readOnly &&
            el.clientHeight >= 200 &&
            el.clientWidth >= Math.min(window.innerWidth - 60, 300)
          );
        });
        assert.ok(readable, "built-in instructions are readable and selectable");
      },
    },
    {
      // A new agent starts from its goal (DES-081); describing it to the builder stays a choice.
      name: "agent-builder-entry",
      path: "/agents/new",
      act: async (page) => {
        await page.getByRole("heading", { name: "What's it for?", exact: true }).waitFor();
        await page.getByRole("radio", { name: /^Start from scratch/ }).waitFor();
        await page.getByRole("button", { name: /^Describe It to/ }).waitFor();
      },
    },
    {
      // Apps are the workspace's installs, on an administrator's page of their own.
      name: "connections",
      path: "/settings/apps",
      act: async (page) => {
        await page.getByRole("heading", { name: "Apps", exact: true, level: 1 }).waitFor();
        const apps = page.getByRole("list", { name: "Apps", exact: true });
        const slack = apps.getByRole("listitem", { name: "Slack", exact: true });
        const github = apps.getByRole("listitem", { name: "GitHub", exact: true });
        const enable = slack.getByRole("button", { name: "Enable", exact: true });
        // An installed app's status is its control: pressing it manages the app.
        const manage = github.getByRole("button", { name: /^(Installed|Connected)$/ });
        await enable.waitFor();
        await manage.waitFor();
        const first = await slack.boundingBox();
        const second = await github.boundingBox();
        assert.ok(first && second);
        assert.equal(first.x, second.x, "Apps share a column at every width");
        assert.ok(first.y + first.height <= second.y, "Apps are stacked");
        await manage.click();
        const detail = page.getByRole("dialog", { name: "GitHub", exact: true });
        await detail.waitFor();
        await page.keyboard.press("Escape");
        await detail.waitFor({ state: "hidden" });
        await manage.and(page.locator("button:focus")).waitFor();
        await manage.blur();
        await page.mouse.move(0, 0);
        // The fixture's GitHub is installed through a client, a row with no menu. Shown, in
        // the browser only, as installed from this page, it gains the menu an administrator sees.
        await page.route(/\/api\/v1\/connections\/presets(?:\?|$)/, async (route) => {
          const response = await route.fetch();
          const presets = await response.json();
          for (const preset of presets) if (preset.id === "github") preset.connected = true;
          await route.fulfill({ response, json: presets });
        });
        await page.reload();
        const more = github.getByRole("button", { name: "More for GitHub", exact: true });
        await more.waitFor();
        await page.evaluate(() => document.fonts.ready);
        const action = await manage.boundingBox();
        const menu = await more.boundingBox();
        const row = await github.boundingBox();
        // A soft rounded row keeps its controls inside its padding.
        const inset = await github.evaluate((li) =>
          Number.parseFloat(getComputedStyle(li).paddingRight),
        );
        assert.ok(action && menu && row);
        assert.ok(
          Math.abs(menu.y + menu.height / 2 - (action.y + action.height / 2)) <= 1,
          "the menu shares the status button's line at every width",
        );
        assert.ok(menu.x >= action.x + action.width, "the menu follows the status button");
        assert.ok(
          Math.abs(menu.x + menu.width - (row.x + row.width - inset)) <= 1,
          "the menu ends the row",
        );
      },
    },
    {
      name: "connections-mcps",
      path: "/settings/plugins",
      act: async (page) => {
        await page.getByRole("heading", { name: "Plugins", exact: true }).waitFor();
        // The catalog is one region of shelves, each its own list.
        await page.getByRole("region", { name: "MCPs", exact: true }).waitFor();
      },
    },
    // Connected accounts, dressed in the browser only, since nothing links an
    // account offline: GitHub ready to link, then the warning a person whose
    // subject may not start runs sees on the GitHub row, before and after
    // linking.
    ...(
      [
        ["settings-accounts", false, false],
        ["settings-accounts-needs-grant", true, false],
        ["settings-accounts-linked-needs-grant", true, true],
        ["settings-accounts-google-sign-in-failed", false, false, true],
      ] as const
    ).map(([name, needsGrant, linked, googleSignInFailed]) => ({
      name,
      path: "/settings/plugins",
      act: async (page: Page) => {
        await page.route(/\/api\/v1\/connections\/presets(?:\?|$)/, async (route) => {
          const response = await route.fetch();
          const presets = (await response.json()) as { id: string }[];
          const github = {
            id: "github-account",
            name: "GitHub",
            kind: "account_oauth",
            available: true,
            connected: linked,
            scope: "person",
            ...(needsGrant ? { asking_needs_grant: true } : {}),
            ...(linked
              ? {
                  account: {
                    surface: "github",
                    id: "42",
                    login: "octocat",
                    subject: "dev",
                    linked_at: "2026-11-30T10:00:00Z",
                  },
                }
              : {}),
          };
          const slack = {
            id: "slack-account",
            name: "Slack",
            kind: "account_oauth",
            available: true,
            connected: false,
            scope: "person",
          };
          const rest = presets.filter((p) => p.id !== "github-account" && p.id !== "slack-account");
          await route.fulfill({ response, json: [github, slack, ...rest] });
        });
        if (googleSignInFailed) {
          await page.goto(new URL("/settings/plugins?connection_signin=google", page.url()).href);
          await page
            .getByRole("alert")
            .filter({ hasText: defaultCopy.plugins.googleSignInFailed })
            .waitFor();
        } else {
          await page.reload();
        }
        await page.getByRole("list", { name: "Connected accounts", exact: true }).waitFor();
      },
    })),
    {
      name: "artifacts",
      path: "/files?tab=deliverables",
      act: async (page) => {
        // Deliverables are what agents made in Library: the old tab opens that filter.
        const words = defaultCopy.materials;
        await page.getByRole("searchbox", { name: words.search, exact: true }).waitFor();
        await page
          .getByRole("combobox", { name: words.madeBy, exact: true })
          .getByText(words.anyAgent, { exact: true })
          .waitFor();
        // The empty state is its title as text, not a heading. Nothing seeds an
        // artifact here: there is no model to seed one with, so the filter hides all.
        await page
          .getByRole("list", { name: "Deliverables", exact: true })
          .or(page.getByText(words.noMatch, { exact: true }))
          .waitFor();
      },
    },
    {
      name: "artifacts-storage",
      path: "/files?tab=deliverables",
      act: async (page) => {
        const personal = "personal-0123456789abcdef0123456789abcdef";
        await page.route("**/api/v1/artifacts?*", (route) =>
          route.fulfill({
            json: {
              artifacts: [
                { title: "Release notes.md", project: personal, size: 36 * 1024, version: 7 },
                { title: "Launch plan.md", project: "Launch", size: 2 * 1024, version: 1 },
              ].map((artifact, index) => ({
                ...artifact,
                id: `example-artifact-${index}`,
                created_at: new Date(Date.now() - index * 60 * 60_000).toISOString(),
                created_by: "dev",
                agent: "screens-writer",
                kind: "code",
                mime: "text/markdown",
                run: ids.work.id,
                thread: ids.work.id,
                sha256: "a".repeat(64),
              })),
              next: null,
            },
          }),
        );
        await page.route("**/api/v1/storage", (route) =>
          route.fulfill({
            json: {
              used_bytes: 38 * 1024,
              count: 8,
              limit_bytes: null,
              by_project: [
                { name: "Launch", bytes: 2 * 1024, count: 1 },
                { name: personal, bytes: 36 * 1024, count: 7 },
              ],
              by_agent: [],
            },
          }),
        );
        await page.reload();
        const summary = page.getByTestId("storage-use");
        await summary.scrollIntoViewIfNeeded();
        const projects = summary.getByRole("list", { name: "Storage by project" });
        await projects.waitFor();
        await projects
          .getByRole("listitem")
          .first()
          .getByText("Personal", { exact: true })
          .waitFor();
        assert.equal(await projects.getByText(personal, { exact: true }).count(), 0);
        assert.equal(await summary.getByRole("meter").count(), 0);
      },
    },
    {
      name: "settings",
      path: "/settings/appearance",
      act: async (page) => {
        await page.getByRole("heading", { name: "Appearance", exact: true }).waitFor();
      },
    },
    {
      // Generated records, not ones a run made: nothing seeds a break-glass read, so
      // both lists are answered here, as the two audit routes answer. The reads are
      // among the changes too, as the server returns them, and must show once.
      name: "audit",
      path: "/settings/audit",
      act: async (page) => {
        const at = (minutes: number) => new Date(Date.now() - minutes * 60_000).toISOString();
        const generatedReads = [
          { subject: "ana", project: "Launch", route: "GET /api/projects/{name}", at: at(12) },
          {
            subject: "ana",
            project: "Launch",
            thread: ids.work.id,
            route: "GET /api/threads/{id}",
            at: at(95),
          },
        ];
        const change = (
          n: number,
          actor: string,
          action: string,
          resource: string,
          minutes: number,
          rest: Record<string, unknown> = {},
        ) => ({
          id: `generated-audit-${n}`,
          actor,
          at: at(minutes),
          action,
          resource,
          resource_id: `generated-${resource}-${n}`,
          scope: "workspace",
          outcome: "succeeded",
          ...rest,
        });
        const generatedChanges = [
          ...generatedReads.map((read, n) =>
            change(n, read.subject, "project.break_glass_read", "project", 0, {
              ...read,
              resource_id: read.project,
              scope: "project",
              rule: "projects:govern",
            }),
          ),
          change(2, "developer", "memory.edit", "memory", 31, {
            scope: "personal",
            before: { text: "Review the draft on Friday" },
            after: { text: "Review the draft on Monday" },
          }),
          change(3, "ana", "skill.publish", "skill", 48, {
            scope: "project",
            project: "Launch",
          }),
          change(4, "developer", "source.create", "source", 140, { outcome: "failed" }),
          change(5, "ana", "policy.action", "action_policy", 215, { outcome: "pending" }),
          change(6, "developer", "connection.connect", "credential", 380),
        ];
        await page.route(
          (url) => url.pathname === "/api/v1/read-audit",
          (route) => route.fulfill({ json: { records: generatedReads } }),
        );
        await page.route(
          (url) => url.pathname === "/api/v1/audit",
          (route) => route.fulfill({ json: { records: generatedChanges } }),
        );
        await page.reload({ waitUntil: "domcontentloaded" });
        const copy = defaultCopy.audit;
        await page.getByRole("heading", { name: copy.title, exact: true, level: 1 }).waitFor();
        const reads = page.getByRole("region", { name: defaultCopy.readAudit.title });
        const changes = page.getByRole("region", { name: copy.changes });
        const first = changes.getByRole("listitem").first();
        await first.getByRole("heading", { name: "Memory edit", exact: true }).waitFor();
        await reads.getByRole("listitem").first().waitFor();
        assert.equal(await reads.getByRole("listitem").count(), 2);
        assert.equal(await changes.getByRole("listitem").count(), 5, "A read is listed once");
        const fields = changes.getByRole("textbox", { name: copy.actor, exact: true });
        const apply = changes.getByRole("button", { name: copy.apply, exact: true });
        const filter = changes.getByRole("button", { name: copy.filter, exact: true });
        const viewport = page.viewportSize();
        assert.ok(viewport);
        // Settings switches to a picker on tablets. Measure the space left for
        // the full-width section, as the filter-row container query does.
        const columnRem = await changes.evaluate(
          (section) =>
            section.getBoundingClientRect().width /
            parseFloat(getComputedStyle(document.documentElement).fontSize),
        );
        if (viewport.width >= 768 && columnRem >= 26) {
          await fields.waitFor();
          await apply.waitFor();
          await changes.getByRole("button", { name: copy.refresh, exact: true }).waitFor();
          await changes.getByRole("button", { name: copy.export, exact: true }).waitFor();
          assert.equal(await filter.count(), 0, "The filters are not folded");
          assert.equal(
            await changes.getByRole("button", { name: defaultCopy.more, exact: true }).count(),
            0,
            "Refresh and Export CSV are in the header, not under More",
          );
          const columns = await apply.evaluate(
            (button) =>
              getComputedStyle(button.closest("form") as HTMLFormElement).gridTemplateColumns,
          );
          assert.equal(
            columns.split(" ").length,
            columnRem >= 42 ? 4 : 2,
            "The filter row keeps its columns",
          );
          return;
        }
        // Folded, the header holds two controls and the first record is on the first screen.
        await filter.waitFor();
        await changes.getByRole("button", { name: defaultCopy.more, exact: true }).waitFor();
        assert.equal(await fields.count(), 0, "The filters are folded");
        for (const name of [copy.refresh, copy.export])
          assert.equal(
            await changes.getByRole("button", { name, exact: true }).count(),
            0,
            "Folded, Refresh and Export CSV are under More",
          );
        const box = await first.boundingBox();
        assert.ok(
          box && box.y + box.height <= viewport.height,
          "The first record is on the first screen",
        );
        // Apply Filters folds the fields again and hands focus back to Filter.
        await filter.click();
        await fields.waitFor();
        await apply.click();
        await fields.waitFor({ state: "hidden" });
        await filter.and(page.locator("button:focus")).waitFor();
        await filter.blur();
        await page.mouse.move(0, 0);
        await first.waitFor();
      },
    },
    {
      name: "session",
      path: session,
      act: async (page) => {
        await readySession(page);
        const controls = page.locator(".humagen-composer-row > button:visible");
        await assertComposerFooterAlignment(page);
        const measure = (buttons: Element[]) => ({
          target: matchMedia("(pointer: coarse)").matches ? 44 : 32,
          buttons: buttons.map((button) => {
            const { width, height } = button.getBoundingClientRect();
            const icon = button.querySelector("svg")?.getBoundingClientRect();
            return { width, height, icon: icon && { width: icon.width, height: icon.height } };
          }),
        });
        const geometry = await controls.evaluateAll(measure);
        const measureRow = () =>
          composer(page).evaluate((field) => {
            const row = field.closest(".humagen-composer-row");
            const pane = row?.closest("[data-docked]");
            if (!row || !pane) throw new Error("Expected a docked session composer");
            const box = field.getBoundingClientRect();
            return {
              narrow:
                pane.clientWidth <=
                32 * parseFloat(getComputedStyle(document.documentElement).fontSize),
              spare: row.clientWidth - box.width,
              offsets: [...row.querySelectorAll("button")]
                .filter((b) => b.offsetWidth)
                .map((b) => b.getBoundingClientRect().top - box.bottom),
            };
          });
        const idle = await measureRow();
        if (idle.narrow) {
          assert.ok(
            idle.offsets.every((y) => y < 0),
            "Idle controls sit beside the field",
          );
          await composer(page).focus();
          const layout = await measureRow();
          assert.ok(await page.locator(".humagen-composer-submit").isVisible());
          assert.ok(layout.spare <= 1, "The draft takes the full row");
          assert.ok(
            layout.offsets.every((y) => y >= 0),
            "Controls sit below the draft",
          );
          assert.ok(
            Math.max(...layout.offsets) - Math.min(...layout.offsets) <= 1,
            "Controls share a row",
          );
          await composer(page).blur();
          assert.deepEqual(await measureRow(), idle, "An empty composer collapses on blur");
        }
        for (const selector of ["[data-plus-button]", ".humagen-composer-submit"]) {
          const radius = await page
            .locator(selector)
            .evaluate((el) => getComputedStyle(el).borderRadius);
          assert.equal(radius, "50%", "The + and Send controls are circular");
        }
        assert.ok(geometry.buttons.length >= 2, "Attachment and reply controls are visible");
        for (const { width, height, icon } of geometry.buttons) {
          assert.equal(width, geometry.target, "Composer controls share a target width");
          assert.equal(height, geometry.target, "Composer controls share a target height");
          if (icon)
            assert.deepEqual(icon, { width: 18, height: 18 }, "Composer icons share a size");
        }
        assert.equal(await page.getByRole("button", { name: /^Approval mode:/ }).count(), 0);
        assert.equal(await page.getByRole("button", { name: /^Who answers:/ }).count(), 0);
        // An answer shows its steps and called agents in itself: nothing under it opens them again.
        assert.equal(
          await page.getByTestId("worked").count(),
          0,
          "no activity control under an answer",
        );
      },
    },
    {
      name: "session-reply-approval",
      path: session,
      act: async (page) => {
        await readySession(page);
        await page.getByRole("button", { name: defaultCopy.chat.plus, exact: true }).click();
        const menu = page.getByRole("dialog", { name: defaultCopy.chat.menu, exact: true });
        const words = defaultCopy.approvals;
        if ((page.viewportSize()?.width ?? 0) < 768) {
          await menu.getByText(defaultCopy.dock.aiNoticeShort, { exact: true }).waitFor();
          assert.equal(
            await page
              .locator('[data-layer="composer-footer"] [data-layer="ai-notice"]')
              .isVisible(),
            false,
          );
        }
        await menu.locator('[data-pane-row="approval"]').click();
        await menu.getByRole("menu", { name: words.label }).waitFor();
        assert.equal(await menu.getByRole("menuitemradio").count(), 2);
      },
    },
    {
      name: "workbench-coordinator",
      path: `/messages/${ids.whoAgent.id}`,
      act: async (page) => {
        await readySession(page);
        await page.getByRole("button", { name: /^Details(?:,|$)/ }).click();
        await page
          .getByRole("region", { name: defaultCopy.workbench.coordination.title })
          .waitFor();
        // The header and pane share one switcher, even when a wide window
        // leaves a narrow conversation. Wait for the dock resize to settle.
        await page.waitForFunction(() => {
          const count = document.querySelectorAll(
            'button[data-session-view="changes"]:not([role=menuitem]), [role=tab][data-bench="changes"]',
          );
          return [...count].filter((node) => node.getClientRects().length).length === 1;
        });
        if ((page.viewportSize()?.width ?? 0) >= 1024) {
          const conversation = page.locator("[data-docked]").first();
          const bounds = await conversation.boundingBox();
          const rem = await page.evaluate(() =>
            parseFloat(getComputedStyle(document.documentElement).fontSize),
          );
          assert.ok(bounds && bounds.width >= 30 * rem);
          await page.getByRole("button", { name: defaultCopy.workbench.expand }).press("Enter");
          await conversation.waitFor({ state: "hidden" });
          await page.getByRole("button", { name: defaultCopy.workbench.collapse }).press("Enter");
          await conversation.waitFor({ state: "visible" });
        }
      },
    },
    {
      name: "session-legacy-routing",
      path: `/messages/${ids.whoNamed.id}`,
      act: async (page) => {
        await readySession(page);
        await page.locator("[data-unanswered]").first().waitFor();
        await page.locator('[data-who-answers-change="named"]').waitFor();
      },
    },
    {
      name: "session-handoff",
      path: `/messages/${ids.handedOff.id}`,
      // DES-093: Hand Off under the coordinator opens a menu with the previous
      // coordinator first and no platform role; a pick asks before it sends,
      // and Escape in the question or Keep It keeps things as they are, in a
      // phone's sheet too. A held send waits with focus kept, a failure says so
      // and retries, and the retry is handed back; the server's answers to
      // those sends are the scene's own, so the fixture stays as it was. The
      // capture is the question.
      act: async (page) => {
        await readySession(page);
        await page.locator('[data-handoff="screens-reader"]').waitFor();
        await page.getByRole("button", { name: /^Details(?:,|$)/ }).click();
        const words = defaultCopy.whoAnswers;
        let sent = 0;
        page.on("request", (request) => {
          if (request.method() === "POST" && request.url().endsWith("/handoff")) sent++;
        });
        const touch = await page.evaluate(() => matchMedia("(pointer: coarse)").matches);
        const tall = async (control: ReturnType<Page["locator"]>, what: string) => {
          if (touch) assert.ok(((await control.boundingBox())?.height ?? 0) >= 44, what);
        };
        const trigger = page.getByRole("button", { name: words.handOffLabel, exact: true });
        await trigger.waitFor();
        await tall(trigger, "Hand Off touch target");
        await trigger.press("Enter");
        const options = page.getByRole("listbox", { name: words.handOffLabel }).getByRole("option");
        await options.first().waitFor();
        const spoken = await options.evaluateAll((rows) =>
          rows.map((row) => row.getAttribute("aria-label") ?? ""),
        );
        assert.match(spoken[0] ?? "", /^Screens Writer, @screens-writer, /, "previous first");
        for (const handle of ["screens-reader", "approver", "housekeeper", "skill-runner"]) {
          assert.ok(
            !spoken.some((row) => row.includes(`@${handle},`) || row.endsWith(`@${handle}`)),
            handle,
          );
        }
        await tall(options.first(), "handoff option touch target");
        await page.keyboard.press("Enter");
        const ask = page.getByRole("group", { name: words.handOffAsk("Screens Writer") });
        await ask.waitFor();
        const sheets = () => page.locator("dialog[open]").count();
        const open = await sheets();
        await page.keyboard.press("Escape");
        await ask.waitFor({ state: "detached" });
        assert.equal(await sheets(), open, "Escape in the question leaves the pane open");
        assert.ok(await trigger.evaluate((node) => node === document.activeElement));
        await trigger.press("Enter");
        await options.first().waitFor();
        await page.keyboard.press("Enter");
        await ask.waitFor();
        assert.equal(sent, 0, "a pick sends nothing");
        const send = ask.getByRole("button", { name: words.handOffTo("Screens Writer") });
        await tall(send, "Hand Off");
        const keep = ask.getByRole("button", { name: defaultCopy.confirm.keep, exact: true });
        await tall(keep, "Keep It");
        await keep.click();
        await ask.waitFor({ state: "detached" });
        assert.ok(await trigger.evaluate((node) => node === document.activeElement), "Keep It");
        assert.equal(sent, 0, "Keep It sends nothing");

        // Every send from here is answered by the scene, in order.
        const answers: ((route: Route) => Promise<void>)[] = [];
        const handoff = `**/api/v1/sessions/${ids.handedOff.id}/handoff`;
        await page.route(handoff, async (route) => {
          const next = answers.shift();
          await (next ? next(route) : route.abort());
        });
        let release = () => {};
        const held = new Promise<void>((resolve) => {
          release = resolve;
        });
        answers.push(async (route) => {
          await held;
          await route.fulfill({
            status: 500,
            contentType: "application/problem+json",
            body: JSON.stringify({ detail: "The scene failed this send." }),
          });
        });
        const region = page.getByRole("region", { name: defaultCopy.workbench.coordination.title });
        const waiting = ask.locator("[data-hand-to]");
        await trigger.press("Enter");
        await options.first().waitFor();
        await page.keyboard.press("Enter");
        await ask.waitFor();
        await waiting.press("Enter");
        await page.waitForFunction(
          () => document.querySelector("[data-hand-to]")?.getAttribute("aria-disabled") === "true",
        );
        assert.ok(
          await waiting.evaluate((node) => node === document.activeElement),
          "focus stays on Hand Off while it sends",
        );
        assert.equal(
          await waiting.getAttribute("aria-label"),
          words.handingOffTo("Screens Writer"),
        );
        assert.equal(
          await region.getByRole("status").textContent(),
          words.handingOffTo("Screens Writer"),
        );
        release();
        const alert = ask.getByRole("alert");
        await alert.waitFor();
        assert.equal(
          await alert.textContent(),
          words.handOffFailed.split("{agent}").join("Screens Reader"),
        );
        assert.ok(
          await waiting.evaluate(
            (node) => node === document.activeElement && !node.hasAttribute("aria-disabled"),
          ),
          "Hand Off is the retry, with focus",
        );

        // The retry goes through and Hand Back undoes it, answered as the server would.
        const at = `${new URL(page.url()).origin}/api/v1/sessions/${ids.handedOff.id}`;
        const real = (await (await page.request.get(at)).json()) as {
          agent: string;
          coordinator: { agent: string; from: string; previous?: string };
          messages: { message?: { id: string; handoff?: { from: string; to: string } } }[];
        };
        const fixtureHandoff = real.messages.find(
          (m) => m.message?.handoff?.to === "screens-reader",
        );
        assert.ok(fixtureHandoff?.message, "the fixture's own handoff");
        assert.equal(
          real.coordinator.previous,
          "screens-writer",
          "the server says who it came from",
        );
        const handed = {
          ...real,
          agent: "screens-writer",
          // Hand Back's agent is the one the server records the session came from.
          coordinator: { ...real.coordinator, agent: "screens-writer", previous: "screens-reader" },
          messages: [
            ...real.messages,
            {
              ...fixtureHandoff,
              message: {
                ...fixtureHandoff.message,
                id: `${fixtureHandoff.message.id}-scene`,
                handoff: { from: "screens-reader", to: "screens-writer" },
              },
            },
          ],
        };
        const ok = (body: unknown) => (route: Route) =>
          route.fulfill({
            status: 200,
            contentType: "application/json",
            body: JSON.stringify(body),
          });
        answers.push(ok(handed), ok(real));
        await waiting.press("Enter");
        await region.getByText(words.handedTo("Screens Writer"), { exact: true }).waitFor();
        assert.ok(
          await trigger.evaluate((node) => node === document.activeElement),
          "focus returns to Hand Off",
        );
        const back = region.getByRole("button", { name: words.handBackTo("Screens Reader") });
        await tall(back, "Hand Back");
        await back.press("Enter");
        await region.getByText(words.handedTo("Screens Reader"), { exact: true }).waitFor();
        assert.equal(
          await region.locator("[data-hand-back]").count(),
          0,
          "a Hand Back is not offered to undo itself",
        );
        assert.equal(answers.length, 0, "the scene answered every send");
        await page.unroute(handoff);

        // The capture: the session as the server has it, asking about its previous coordinator.
        await page.reload();
        await readySession(page);
        await trigger.waitFor();
        await trigger.press("Enter");
        await options.first().waitFor();
        await page.keyboard.press("Enter");
        await ask.waitFor();
      },
    },
    {
      name: "session-handoff-failed",
      path: `/messages/${ids.handedOff.id}`,
      // DES-093: a handoff that failed keeps its question, says in an alert
      // who still coordinates once the session is read again, and keeps Hand
      // Off, focused, as the retry. The scene answers the send with a server
      // failure, so the fixture stays as it was; the sending state before it
      // is held and checked in session-handoff, not captured.
      act: async (page) => {
        await readySession(page);
        await page.locator('[data-handoff="screens-reader"]').waitFor();
        await page.getByRole("button", { name: /^Details(?:,|$)/ }).click();
        const words = defaultCopy.whoAnswers;
        // One page serves every screen at a width, so the failure answers this
        // one send and is gone: a later screen's handoff reaches the server.
        await page.route(
          `**/api/v1/sessions/${ids.handedOff.id}/handoff`,
          (route) =>
            route.fulfill({
              status: 500,
              contentType: "application/problem+json",
              body: JSON.stringify({ detail: "The scene failed this send." }),
            }),
          { times: 1 },
        );
        const trigger = page.getByRole("button", { name: words.handOffLabel, exact: true });
        await trigger.waitFor();
        await trigger.press("Enter");
        const options = page.getByRole("listbox", { name: words.handOffLabel }).getByRole("option");
        await options.first().waitFor();
        await page.keyboard.press("Enter");
        const ask = page.getByRole("group", { name: words.handOffAsk("Screens Writer") });
        await ask.waitFor();
        const send = ask.locator("[data-hand-to]");
        await send.press("Enter");
        const alert = ask.getByRole("alert");
        await alert.waitFor();
        assert.equal(
          await alert.textContent(),
          words.handOffFailed.split("{agent}").join("Screens Reader"),
        );
        assert.ok(
          await send.evaluate(
            (node) => node === document.activeElement && !node.hasAttribute("aria-disabled"),
          ),
          "Hand Off is the retry, with focus",
        );
        if (await page.evaluate(() => matchMedia("(pointer: coarse)").matches))
          assert.ok(((await send.boundingBox())?.height ?? 0) >= 44, "Hand Off touch target");
      },
    },
    {
      name: "sidebar-sources",
      path: session,
      // DES-054: where each session came from, pinned, selected and hovered rows,
      // with keyboard focus on the conversation beside them.
      act: async (page) => {
        await readySession(page);
        await dressSources(page, ids.work.id);
        await assertSources(page);
        await hoverState(page);
        await previewReason(page);
        if ((page.viewportSize()?.width ?? 0) >= 768) {
          await focusLog(page);
          await assertCalmFocus(page);
        }
        await hoverRow(page);
      },
    },
    {
      name: "sidebar-resized",
      path: session,
      // The sidebar's edge dragged 48px wider; on a phone it stays a drawer.
      act: async (page) => {
        await readySession(page);
        await dressSources(page, ids.work.id);
        await resizeSidebar(page);
        await page.evaluate(() => localStorage.removeItem("humagen.sidebar.width"));
      },
    },
    {
      name: "sidebar-selection",
      path: session,
      act: async (page) => {
        await readySession(page);
        await dressSources(page, ids.work.id);
        const recents = page.getByRole("list", { name: defaultCopy.sidebar.recents, exact: true });
        const links = recents.locator("a[data-thread-row]");
        await links.nth(2).waitFor();
        await links.first().click({ modifiers: ["Shift"] });
        await links.nth(2).click({ modifiers: ["Shift"] });
        await page
          .getByRole("toolbar", { name: "Session selection" })
          .getByText("3 selected")
          .waitFor();
      },
    },
    {
      name: "session-log-focus",
      path: session,
      act: async (page) => {
        await readySession(page);
        await focusLog(page);
        await assertCalmFocus(page);
      },
    },
    {
      name: "session-menu",
      path: session,
      act: async (page) => {
        await readySession(page);
        const phone = (page.viewportSize()?.width ?? 0) < 768;
        await (phone
          ? page.getByRole("button", { name: "Session actions", exact: true })
          : page.locator('h1 button[aria-haspopup="menu"]')
        ).click();
        const menu = page.getByRole("menu", { name: "Session actions", exact: true });
        await menu.getByRole("menuitem", { name: "Rename", exact: true }).waitFor();
        await menu.getByRole("menuitem", { name: "Archive", exact: true }).waitFor();
        if (phone) {
          const start = menu.getByRole("menuitem", { name: "New Session", exact: true });
          await start.waitFor();
          assert.equal(await start.getAttribute("href"), "/");
          assert.equal(await start.evaluate((element) => document.activeElement === element), true);
          await page.keyboard.press("ArrowDown");
          const pin = menu.getByRole("menuitem", { name: "Pin", exact: true });
          assert.equal(await pin.evaluate((element) => document.activeElement === element), true);
          await page.keyboard.press("Escape");
          const trigger = page.getByRole("button", { name: "Session actions", exact: true });
          assert.equal(await trigger.getAttribute("aria-expanded"), "false");
          await menu.waitFor({ state: "hidden" });
          await trigger.click();
          await menu.getByRole("menuitem", { name: "Copy Session ID", exact: true }).waitFor();
          await menu.getByRole("menuitem", { name: "Files", exact: true }).waitFor();
        }
      },
    },
    {
      name: "session-feedback",
      path: session,
      act: async (page) => {
        await readySession(page);
        const answer = page
          .getByRole("article", { name: "Screens Writer message", exact: true })
          .last();
        await answer.click({ position: { x: 4, y: 4 } });
        const down = answer.getByRole("button", { name: "Not helpful", exact: true }).last();
        if ((await down.getAttribute("aria-pressed")) === "true") {
          await down.click();
          await page.waitForFunction(
            (el) => el?.getAttribute("aria-pressed") === "false",
            await down.elementHandle(),
          );
        }
        await down.click();
        const dialog = page.getByRole("dialog", { name: "What went wrong?", exact: true });
        await dialog.getByRole("button", { name: "Incomplete", exact: true }).click();
        await dialog.getByRole("textbox").fill("Include the owner and the next review date.");
      },
    },
    {
      // Sources, Steps and Sessions left the drawer: the conversation shows them in place.
      name: "session-details-files",
      path: `${session}?panel=files`,
      act: filesReady,
    },
    {
      name: "session-pane-tabs",
      path: `${session}?panel=details`,
      act: paneTabsReady,
    },
    {
      // DES-093: a session's own memory, in its Details.
      name: "session-details-memory",
      path: `${session}?panel=details`,
      act: (page) => memoryReady(page, session),
    },
    {
      name: "session-approval",
      path: `/messages/${ids.approval.id}`,
      act: async (page) => {
        await readySession(page);
        await page
          .getByRole("button", { name: /^Approve(?::|$)/ })
          .first()
          .waitFor();
      },
    },
    {
      name: "session-review",
      path: `/messages/${ids.review.id}`,
      act: async (page) => {
        await readySession(page);
        await page.getByText(REVIEW_TITLE, { exact: true }).waitFor();
        await page.getByText(FINDING_TITLE, { exact: true }).waitFor();
        assert.equal(await page.getByText('"format"', { exact: true }).count(), 0);
      },
    },
  ];
}

/** The Side Thread sheet over a shared session, and a side thread opened from it. */
function sideThreadScreens(shared: string, side: string): SessionScreen[] {
  const words = defaultCopy.sideThread;
  return [
    {
      name: "side-thread-sheet",
      path: `/messages/${shared}?side=1`,
      act: async (page) => {
        await readySession(page);
        const sheet = page.getByRole("dialog", { name: words.title, exact: true });
        await sheet.getByRole("option", { name: "screens-writer" }).waitFor({ state: "attached" });
        await sheet.getByLabel(words.message).fill(SIDE_ASK);
      },
    },
    {
      name: "side-thread",
      path: `/messages/${side}`,
      act: async (page) => {
        await readySession(page);
        await page.getByText(words.only, { exact: true }).waitFor();
        await page.getByRole("link", { name: words.from, exact: true }).waitFor();
        const message = page
          .getByRole("article", { name: "Message from Developer", exact: true })
          .last();
        const reaction = message.getByRole("button", { name: "Add reaction", exact: true });
        await reaction.scrollIntoViewIfNeeded();
        await reaction.focus();
        const tooltip = message.getByRole("tooltip").filter({ hasText: "Add reaction" });
        await tooltip.waitFor();
        const bounds = await tooltip.boundingBox();
        const viewport = page.viewportSize();
        assert.ok(
          bounds && viewport && bounds.x >= 0 && bounds.x + bounds.width <= viewport.width,
          "The reaction tooltip stays inside the viewport",
        );
        await reaction.evaluate((button) => button.blur());
      },
    },
  ];
}
