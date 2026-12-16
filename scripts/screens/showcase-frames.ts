/**
 * Freeze chapter frames from four real runs so anyshot can reproduce their exact
 * state, including an approval waiting for a person. No prompts or actions are sent.
 */
import { createServer } from "node:http";
import { chromium } from "playwright-core";

const chapters = ["request", "parallel", "approval", "record"] as const;
const sizes = {
  wide: { width: 800, height: 500 },
  phone: { width: 350, height: 430 },
} as const;
const themes = ["light", "dark"] as const;
const gallery = [
  { name: "agents", path: "/agents", ready: "Agents" },
  { name: "usage", path: "/settings/usage", ready: "Work by day" },
  { name: "policies", path: "/operations/policies", ready: "Action policy" },
];
const consoleUrl = process.env.HUMAGEN_CONSOLE_URL ?? "http://127.0.0.1:5173";
const sessions = JSON.parse(process.env.SHOWCASE_SESSIONS ?? "{}") as Record<string, unknown>;
for (const chapter of chapters) {
  const id = sessions[chapter];
  if (typeof id !== "string" || !/^(s_|th-)[a-z\d-]+$/i.test(id)) {
    throw new Error(`SHOWCASE_SESSIONS needs the conversation ID for ${chapter}`);
  }
}

const frames = new Map<string, Buffer>();
const executablePath = process.env.CHROMIUM;
const browser = await chromium.launch(executablePath ? { executablePath } : { channel: "chrome" });
try {
  for (const chapter of chapters) {
    for (const theme of themes) {
      for (const size of ["wide", "phone"] as const) {
        const viewport = sizes[size];
        const page = await browser.newPage({
          viewport,
          deviceScaleFactor: 1,
          hasTouch: size === "phone",
          colorScheme: theme,
          reducedMotion: "reduce",
        });
        try {
          await page.goto(`${consoleUrl}/messages/${sessions[chapter]}`);
          const thread = page.getByRole("log", { name: "Thread", exact: true });
          await thread.waitFor();
          const sidebar = page.getByRole("button", { name: "Close sidebar", exact: true });
          if (await sidebar.isVisible()) await sidebar.click();
          await page.evaluate(() => document.fonts.ready);
          // The capture is of the run record. Give it the space of the idle composer.
          await page.addStyleTag({
            content: '[data-layer="composer-dock"], [data-layer="thread-jump"] { display: none }',
          });
          if (chapter === "request") {
            const request = thread.getByRole("article", { name: /^Message from / }).first();
            await request.scrollIntoViewIfNeeded();
          } else if (chapter === "parallel") {
            await page
              .getByRole("button", { name: /^Details(,|$)/ })
              .first()
              .click();
            const agents = page.getByRole("region", { name: "Agents", exact: true });
            await agents.getByRole("button", { name: /call/ }).nth(1).waitFor();
          } else if (chapter === "approval") {
            const approve = thread.getByRole("button", { name: /^Approve:/ }).first();
            await approve.evaluate((button) => button.scrollIntoView({ block: "end" }));
          } else if (chapter === "record") {
            const result = thread.getByRole("article", { name: /^Answered by / }).last();
            await result.evaluate((article) => article.scrollIntoView({ block: "end" }));
          }
          const name = `${chapter}-${theme}-${size}`;
          frames.set(name, await page.screenshot({ animations: "disabled", scale: "css" }));
          console.log(`Captured ${name}`);
        } finally {
          await page.close();
        }
      }
    }
  }
  for (const theme of themes) {
    const page = await browser.newPage({
      viewport: { width: 1280, height: 800 },
      deviceScaleFactor: 1,
      colorScheme: theme,
      reducedMotion: "reduce",
    });
    try {
      for (const { name, path, ready } of gallery) {
        await page.goto(consoleUrl + path);
        await page
          .getByRole("heading", { name: ready, exact: true })
          .first()
          .waitFor({ state: "attached" });
        await page.locator("#boot").waitFor({ state: "hidden" });
        await page.evaluate(() => document.fonts.ready);
        frames.set(
          `${name}-${theme}`,
          await page.screenshot({ animations: "disabled", scale: "css" }),
        );
      }
    } finally {
      await page.close();
    }
  }
} finally {
  await browser.close();
}

createServer((request, response) => {
  const name = request.url?.slice(1) ?? "";
  const frame = frames.get(name.replace(/\.png$/, ""));
  if (!frame) {
    response.writeHead(404).end();
  } else if (name.endsWith(".png")) {
    response.writeHead(200, { "Content-Type": "image/png" }).end(frame);
  } else {
    response
      .writeHead(200, { "Content-Type": "text/html; charset=utf-8" })
      .end(
        `<!doctype html><meta charset="utf-8"><style>body{margin:0}img{display:block}</style><img src="/${name}.png" alt="">`,
      );
  }
}).listen(4174, "127.0.0.1", () => console.log("Run anyshot run in another terminal."));
