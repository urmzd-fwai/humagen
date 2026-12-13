/**
 * Records the README and website demo from a live local preview on real
 * models, and the gallery stills beside it.
 *
 *   make dev-live            # in one terminal, after building the console
 *   make showcase            # in another
 *
 * Writes, for each of light and dark:
 *   showcase/demo-<scheme>.gif           the README hero (1200 wide)
 *   apps/site/src/assets/demo/demo-<scheme>.mp4 and .jpg   the website's film and its poster
 *   apps/site/src/assets/demo/demo-<scheme>-phone.mp4 and .jpg   the same at phone width
 *   (the site's build gives each a name with its content hash, since its
 *   media is cached as immutable)
 *   apps/site/src/assets/console/answer-<scheme>.png   the answer the demo ends on
 *   showcase/<page>-<scheme>.png and the site's copy   agents, usage, policies
 *
 * Records one live session on real models in light and dark, at desktop and
 * phone width, at once, so every film shows the same run: the first page
 * types and sends, and the others type the same words and are given its
 * session when they send. Shortens idle stretches longer than MAX_GAP and holds a still of the
 * completed session at the end. Needs Chrome and ffmpeg. HUMAGEN_URL
 * defaults to http://127.0.0.1:8080.
 *
 * SHOWCASE_PARTS picks what to make: films (both themes, both widths) and stills, comma
 * separated (both by default). The films should start from an empty Recent
 * list, so restart the preview before each run:
 *   SHOWCASE_PARTS=films make showcase       # then restart make dev-live
 *   SHOWCASE_PARTS=stills make showcase      # stills show the completed run
 */
import { execFileSync } from "node:child_process";
import { copyFileSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import {
  type Browser,
  type BrowserContext,
  type CDPSession,
  chromium,
  type Page,
} from "playwright-core";

const base = process.env.HUMAGEN_URL ?? "http://127.0.0.1:8080";
const repo = new URL("../../", import.meta.url).pathname;
const showcase = join(repo, "showcase");
const siteAssets = join(repo, "apps/site/src/assets/console");
const siteFilms = join(repo, "apps/site/src/assets/demo");
const viewport = { width: 1280, height: 800 };
const MAX_GAP = 0.9;
const parts = (process.env.SHOWCASE_PARTS ?? "films,stills").split(",");
const HOLD = 2.5;
const schemes = ["light", "dark"] as const;
type Scheme = (typeof schemes)[number];

const mention = "@lea";
const prompt =
  "Draft a release handoff from two notes: staging passed; maintainer approval is pending. Pass both notes to researcher and writer. Return the blocker and next step.";

const stills = [
  { name: "agents", path: "/agents", heading: "Agents" },
  { name: "usage", path: "/settings/usage", heading: "Work by day" },
  { name: "policies", path: "/operations/policies", heading: "Action policy" },
];

type Frame = { name: string; t: number };

const ffmpeg = (...args: string[]) => execFileSync("ffmpeg", ["-loglevel", "error", "-y", ...args]);

type Created = { status: number; body: string };
type Take = { ctx: BrowserContext; page: Page; cdp: CDPSession; frames: Frame[]; dir: string };

/** Lead's own answer, after the replies it asked for: the run's last message. */
const leadAnswer = (page: Page) =>
  page
    .getByRole("article", { name: "Answered by Lead", exact: true })
    .getByRole("button", { name: "Helpful", exact: true })
    .last();

/** One film of the run: a theme at a size. The first take types and sends. */
type Spec = { key: string; scheme: Scheme; viewport: { width: number; height: number } };
const phone = { width: 390, height: 520 };
const films: Spec[] = [
  { key: "light", scheme: "light", viewport },
  { key: "dark", scheme: "dark", viewport },
  { key: "light-phone", scheme: "light", viewport: phone },
  { key: "dark-phone", scheme: "dark", viewport: phone },
];

async function open(browser: Browser, spec: Spec, dir: string, created: Promise<Created> | null) {
  const { viewport: size, scheme } = spec;
  const ctx = await browser.newContext({
    viewport: size,
    deviceScaleFactor: 2,
    colorScheme: scheme,
  });
  const page = await ctx.newPage();
  if (created) {
    // This page sends the same words; it is given the first page's session
    // so that no second run starts.
    await page.route("**/api/v1/sessions", async (route) => {
      if (route.request().method() !== "POST") return route.continue();
      const { status, body } = await created;
      await route.fulfill({ status, contentType: "application/json", body });
    });
  }
  await page.goto(base, { waitUntil: "load" });
  await page.getByRole("textbox", { name: "Message", exact: true }).waitFor();
  await page.locator("#boot").waitFor({ state: "hidden" });
  await page.evaluate(() => document.fonts.ready);
  const cdp = await ctx.newCDPSession(page);
  const frames: Frame[] = [];
  cdp.on("Page.screencastFrame", async (f) => {
    const png = Buffer.from(f.data, "base64");
    const width = png.readUInt32BE(16);
    const height = png.readUInt32BE(20);
    // Chrome can send a frame from before the viewport override took effect.
    if (width * size.height === height * size.width) {
      const name = `f${String(frames.length).padStart(5, "0")}.png`;
      writeFileSync(join(dir, name), png);
      frames.push({ name, t: f.metadata.timestamp ?? 0 });
    }
    await cdp.send("Page.screencastFrameAck", { sessionId: f.sessionId }).catch(() => {});
  });
  // The screencast sees the window, not Playwright's emulated viewport, so it
  // is given the same size and scale here; otherwise frames come out at 1x
  // and cropped to the window.
  await cdp.send("Emulation.setDeviceMetricsOverride", {
    width: size.width,
    height: size.height,
    deviceScaleFactor: 2,
    mobile: false,
  });
  return { ctx, page, cdp, frames, dir } satisfies Take;
}

async function type(page: Page) {
  const box = page.getByRole("textbox", { name: "Message", exact: true });
  await box.click();
  await box.pressSequentially(mention, { delay: 90 });
  await page.getByRole("option", { name: /^@lead / }).click();
  await box.pressSequentially(prompt, { delay: 22 });
}

/** Records every film of one session: each theme, at desktop and phone width. */
async function record(browser: Browser, dirs: Record<string, string>) {
  let give: (created: Created) => void = () => {};
  const created = new Promise<Created>((resolve) => {
    give = resolve;
  });
  const takes: Record<string, Take> = {};
  const take = (key: string) => {
    const found = takes[key];
    if (!found) throw new Error(`${key}: no take`);
    return found;
  };
  try {
    for (const [i, spec] of films.entries())
      takes[spec.key] = await open(browser, spec, dirs[spec.key] ?? "", i === 0 ? null : created);
    for (const spec of films) {
      await take(spec.key).cdp.send("Page.startScreencast", {
        format: "png",
        maxWidth: spec.viewport.width * 2,
        maxHeight: spec.viewport.height * 2,
        everyNthFrame: 1,
      });
    }
    const all = Object.values(takes);
    const first = take("light");
    await first.page.waitForTimeout(1200);
    await Promise.all(all.map((other) => type(other.page)));
    const send = (page: Page) =>
      page.getByRole("button", { name: "Send message", exact: true }).click();
    const [response] = await Promise.all([
      first.page.waitForResponse(
        (r) => new URL(r.url()).pathname === "/api/v1/sessions" && r.request().method() === "POST",
      ),
      ...all.map((other) => send(other.page)),
    ]);
    const body = await response.text();
    if (!response.ok()) throw new Error(`showcase session creation: HTTP ${response.status()}`);
    give({ status: response.status(), body });
    const { id } = JSON.parse(body);
    // A session can read done between Lead's call and Lead's answer, so wait
    // for the answer itself on every page, then for the session to be done.
    await leadAnswer(first.page).waitFor({ timeout: 180_000 });
    for (const other of all) await leadAnswer(other.page).waitFor({ timeout: 60_000 });
    // The films end when the answer is drawn. The composer's meter
    // keeps sending frames after that, which would only lengthen the hold.
    const settled = Date.now() / 1000;
    await first.page.waitForFunction(
      async (sessionId) => {
        const r = await fetch(`/api/sessions/${encodeURIComponent(sessionId)}`);
        if (!r.ok) return false;
        const { status } = await r.json();
        if (["failed", "stopped"].includes(status)) {
          throw new Error(`showcase session ended in ${status}`);
        }
        return status === "done";
      },
      id,
      { polling: 250, timeout: 60_000 },
    );
    await first.page.waitForTimeout(1000);
    for (const spec of films) {
      const shot = take(spec.key);
      await shot.cdp.send("Page.stopScreencast");
      shot.frames.splice(0, shot.frames.length, ...shot.frames.filter((f) => f.t <= settled));
      if (!shot.frames.length) throw new Error(`${spec.key}: no full-viewport frames recorded`);
    }

    // Open the completed session independently of the live stream. Its
    // persisted answers make the final frame and poster.
    for (const spec of films) {
      const finished = await browser.newContext({
        viewport: spec.viewport,
        deviceScaleFactor: 2,
        colorScheme: spec.scheme,
        reducedMotion: "reduce",
      });
      try {
        const answer = await finished.newPage();
        await answer.goto(`${base}/messages/${encodeURIComponent(id)}`);
        await answer.locator("#boot").waitFor({ state: "hidden" });
        await leadAnswer(answer).waitFor();
        await answer.evaluate(() => document.fonts.ready);
        const jump = answer.locator('[data-layer="thread-jump"]');
        if (await jump.isVisible()) await jump.click();
        const { dir, frames } = take(spec.key);
        const raw = join(dir, "answer.png");
        await answer.screenshot({ path: raw, animations: "disabled" });
        frames.push({ name: "answer.png", t: frames.at(-1)?.t ?? 0 });
        if (spec.viewport === viewport) {
          ffmpeg(
            "-i",
            raw,
            "-vf",
            "scale=1600:-1:flags=lanczos",
            join(siteAssets, `answer-${spec.scheme}.png`),
          );
        }
      } finally {
        await finished.close();
      }
    }
    return takes;
  } finally {
    for (const other of Object.values(takes)) await other.ctx.close();
  }
}

/**
 * A film and its poster for the site. A keyframe every half second lets the
 * page move through the film as the reader scrolls. The desktop film is also
 * the README's GIF.
 */
function encode(spec: Spec, dir: string, frames: Frame[]) {
  const lines = frames.map((f, i) => {
    const next = frames[i + 1];
    const dur = next ? Math.max(0.02, Math.min(next.t - f.t, MAX_GAP)) : HOLD;
    return `file '${f.name}'\nduration ${dur.toFixed(3)}`;
  });
  lines.push(`file '${frames.at(-1)?.name}'`);
  writeFileSync(join(dir, "concat.txt"), `${lines.join("\n")}\n`);
  mkdirSync(siteFilms, { recursive: true });
  const mp4 = join(siteFilms, `demo-${spec.key}.mp4`);
  const width = spec.viewport.width * (spec.viewport === viewport ? 1.25 : 2);
  ffmpeg(
    ...["-f", "concat", "-safe", "0", "-i", join(dir, "concat.txt")],
    ...["-vf", `scale=${width}:-2:flags=lanczos,fps=30,format=yuv420p`],
    ...["-c:v", "libx264", "-crf", "20", "-preset", "slow", "-g", "15"],
    ...["-movflags", "+faststart", mp4],
  );
  if (spec.viewport === viewport) {
    ffmpeg(
      ...["-i", mp4, "-vf"],
      "fps=12,scale=1200:-1:flags=lanczos,split[a][b];[a]palettegen=max_colors=128:stats_mode=diff[p];[b][p]paletteuse=dither=bayer:bayer_scale=4:diff_mode=rectangle",
      join(showcase, `demo-${spec.scheme}.gif`),
    );
  }
  ffmpeg(
    ...["-sseof", "-0.1", "-i", mp4],
    ...["-frames:v", "1", "-update", "1", "-q:v", "3"],
    join(siteFilms, `demo-${spec.key}.jpg`),
  );
}

async function capture(browser: Browser) {
  for (const scheme of ["light", "dark"] as const) {
    const ctx = await browser.newContext({
      viewport,
      deviceScaleFactor: 1.25,
      colorScheme: scheme,
      reducedMotion: "reduce",
    });
    const page = await ctx.newPage();
    for (const { name, path, heading } of stills) {
      await page.goto(base + path, { waitUntil: "load" });
      await page.getByRole("heading", { name: heading, exact: true }).first().waitFor();
      await page.locator("#boot").waitFor({ state: "hidden" });
      await page.evaluate(() => document.fonts.ready);
      const out = join(showcase, `${name}-${scheme}.png`);
      await page.screenshot({ path: out });
      copyFileSync(out, join(siteAssets, `${name}-${scheme}.png`));
    }
    await ctx.close();
  }
}

const browser = await chromium.launch({
  channel: "chrome",
  args: ["--window-size=1536,1000"],
});
try {
  if (parts.includes("films")) {
    const dirs = Object.fromEntries(
      films.map((spec) => [spec.key, mkdtempSync(join(tmpdir(), `humagen-demo-${spec.key}-`))]),
    );
    try {
      const takes = await record(browser, dirs);
      for (const spec of films) {
        const shot = takes[spec.key];
        const dir = dirs[spec.key];
        if (!shot || !dir) throw new Error(`${spec.key}: not recorded`);
        encode(spec, dir, shot.frames);
        console.log(`${spec.key}: ${shot.frames.length} frames`);
      }
    } finally {
      for (const dir of Object.values(dirs)) rmSync(dir, { recursive: true, force: true });
    }
  }
  if (parts.includes("stills")) await capture(browser);
} finally {
  await browser.close();
}
