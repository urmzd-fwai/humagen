import { createHash } from "node:crypto";
import { readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import tailwindcss from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { defineConfig, type Plugin, type Rollup } from "vite";
import { defaultCopy } from "../../packages/components/src/copy.ts";
import { MarkIntro } from "../../packages/web/src/MarkIntro.tsx";
import { bootMarkup } from "./src/bootPage.ts";
import { offlinePage } from "./src/offlinePage.ts";
import { type BuiltScript, precacheList, shellFiles, shellPreloads } from "./src/swPolicy.ts";

// The server from `make dev`. The console never talks to it cross-origin: the
// dev server proxies, so the session cookie and the cross-origin check behave
// exactly as they do when the server serves the built console itself.
const api = process.env.HUMAGEN_API?.trim() || "http://127.0.0.1:8080";

/**
 * The installed app's service worker (src/sw.ts), built to /sw.js beside the
 * offline screen. Once the build is written, the worker gets the list of
 * files to precache (the shell, not the pages read on demand) and a version
 * derived from them, so a build that
 * changes any asset installs as a new version and one that changes nothing
 * does not.
 */
function serviceWorker(): Plugin {
  return {
    name: "humagen-service-worker",
    apply: "build",
    buildStart() {
      this.emitFile({ type: "chunk", id: "src/sw.ts", fileName: "sw.js" });
    },
    generateBundle() {
      this.emitFile({
        type: "asset",
        fileName: "offline.html",
        source: offlinePage(defaultCopy.app),
      });
    },
    writeBundle(options, bundle) {
      const dir = options.dir ?? "dist";
      // The shell alone is precached: a page's script is kept when it is first opened.
      const shell = shellFiles(builtScripts(bundle));
      const precache = precacheList(Object.keys(bundle), shell);
      const hash = createHash("sha256");
      for (const url of precache) hash.update(url).update(readFileSync(join(dir, url)));
      const manifest = { version: hash.digest("hex").slice(0, 16), precache };
      const file = join(dir, "sw.js");
      const code = readFileSync(file, "utf8");
      // The minifier may quote the marker with any of the three quotes.
      const marker = /(["'`])__HUMAGEN_SW_MANIFEST__\1/;
      if (!marker.test(code)) throw new Error("sw.js has no manifest marker");
      writeFileSync(
        file,
        code.replace(marker, () => JSON.stringify(JSON.stringify(manifest))),
      );
    },
  };
}

/** The scripts a build wrote, as swPolicy.ts describes them. */
function builtScripts(
  bundle: Record<string, Rollup.OutputAsset | Rollup.OutputChunk>,
): BuiltScript[] {
  return Object.values(bundle).flatMap((file) =>
    file.type === "chunk"
      ? [
          {
            fileName: file.fileName,
            isEntry: file.isEntry,
            imports: file.imports,
            dynamicImports: file.dynamicImports,
            css: [...(file.viteMetadata?.importedCss ?? [])],
          },
        ]
      : [],
  );
}

/**
 * The page names the shell's scripts and stylesheets for the browser to
 * fetch at once (swPolicy.ts `shellPreloads`), beside the entry, the branding
 * and the first reads, rather than after them.
 */
function shellPreload(): Plugin {
  return {
    name: "humagen-shell-preload",
    apply: "build",
    transformIndexHtml: {
      order: "post",
      handler(_html, ctx) {
        if (!ctx.bundle) return;
        const { scripts, styles } = shellPreloads(
          builtScripts(ctx.bundle),
          shellFiles(builtScripts(ctx.bundle)),
        );
        return [
          ...scripts.map((href) => ({
            tag: "link",
            attrs: { rel: "modulepreload", crossorigin: "", href },
            injectTo: "head" as const,
          })),
          ...styles.map((href) => ({
            tag: "link",
            attrs: { rel: "preload", as: "style", crossorigin: "", href },
            injectTo: "head" as const,
          })),
        ];
      },
    },
  };
}

/**
 * Humagen's mark at the first paint (src/boot.ts): the landing alone, which
 * reads well however soon the console takes over, written into index.html
 * as markup and a stylesheet before any script has run.
 */
function bootMark(): Plugin {
  const marker = "<!--humagen-boot-->";
  return {
    name: "humagen-boot-mark",
    transformIndexHtml: {
      order: "pre",
      handler(html) {
        if (!html.includes(marker)) return html;
        const mark = renderToStaticMarkup(createElement(MarkIntro, { landing: true }));
        return html.replace(marker, () => bootMarkup(mark, defaultCopy.app.loading));
      },
    },
  };
}

export default defineConfig({
  plugins: [react(), tailwindcss(), serviceWorker(), bootMark(), shellPreload()],
  resolve: {
    // Shared workspace packages use the console's React instance.
    dedupe: ["react", "react-dom"],
  },
  build: {
    // Vite warns past 500 kB of minified script in one chunk. The shell's
    // shared chunk (assets/ui-*.js, named after ui.tsx: what Home and most
    // pages share, the agents' mascots among it) is 503 kB. What Home loads is
    // budgeted in src/entry-graph.test.ts; this is a tripwire just above the
    // chunk as it is, so growth past it is seen and decided, not a budget.
    // Splitting a library out of it pulls React along into a new chunk.
    chunkSizeWarningLimit: 520,
  },
  server: {
    host: "127.0.0.1",
    port: 5173,
    fs: { allow: ["../.."] },
    proxy: {
      // ws: live voice is a WebSocket under /api.
      "/api": { target: api, changeOrigin: false, ws: true },
      "/auth": { target: api, changeOrigin: false },
    },
  },
});
