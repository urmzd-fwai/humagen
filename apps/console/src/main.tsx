import { defaultCopy } from "@humagen/components/copy";
import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import type { Branding } from "./api.ts";
import { plainBoot } from "./boot.ts";
import { brandCopy } from "./branding.ts";
import { takeConsentReturn } from "./consentReturn.ts";
import { readAhead } from "./early.ts";
import { browserUpdates, noUpdates } from "./pwa.ts";
import { takeSignInProblem } from "./signInProblem.ts";
import { installViewport } from "./viewport.ts";
import "@humagen/renderweb/fonts.css";
import "./styles.css";

/**
 * The workspace's branding, read before the console's modules load, so its
 * words are in place for text a module reads once as it loads, as well as
 * for every page. Signed out, or unreachable, it is null and App reads it
 * after sign-in.
 */
async function preload(): Promise<Branding | null> {
  try {
    const res = await fetch("/api/v1/branding", { credentials: "same-origin" });
    return res.ok ? ((await res.json()) as Branding) : null;
  } catch {
    return null;
  }
}

/**
 * Resolves once the page has loaded and no read has been in flight for a
 * second, or after half a minute at most.
 */
async function firstScreen(): Promise<void> {
  if (document.readyState !== "complete")
    await new Promise((done) => window.addEventListener("load", done, { once: true }));
  const { settled } = await import("./transition.ts");
  await settled(30_000, 1000);
}

async function start() {
  // A consent's return leaves the address before anything else reads it.
  takeConsentReturn(window);
  // So does why a sign-in did not finish (signInProblem.ts).
  const problem = takeSignInProblem(window);
  installViewport(window);
  const root = document.getElementById("root");
  if (!root) throw new Error("missing #root");
  // Who the reader is, and the session this address opens, travel beside the
  // branding and the console's code rather than after them.
  readAhead(window.location);
  const branding = await preload();
  if (branding) brandCopy(defaultCopy, branding);
  // A workspace with a logo of its own does not keep Humagen's mark up while the rest loads.
  if (branding?.logo) plainBoot(document);
  // Loaded together: one after another, each waits a round trip on a slow link.
  const [{ App }, { UpdatePrompt }, { api }, { MentionContext, SourceContext }, { MentionLink }] =
    await Promise.all([
      import("./App.tsx"),
      import("./UpdatePrompt.tsx"),
      import("./api.ts"),
      import("@humagen/renderweb"),
      import("./ui.tsx"),
    ]);
  // A name an agent wrote as `@name` in its answer. The link leaves a name
  // that is no agent's as the text it was.
  const mention = (name: string) => <MentionLink name={name} shown />;
  // The installed app's worker, in a build only: the dev server's modules change by the second.
  // It registers once the first screen's reads are done, so installing never
  // shares a slow link with them.
  const updates = import.meta.env.PROD ? browserUpdates(firstScreen()) : noUpdates;
  createRoot(root).render(
    <StrictMode>
      {/* A review's evidence reads the lines it cites through the API. */}
      <SourceContext.Provider value={api.githubSource}>
        <MentionContext.Provider value={mention}>
          <App preloaded={branding} problem={problem} />
        </MentionContext.Provider>
      </SourceContext.Provider>
      <UpdatePrompt updates={updates} />
    </StrictMode>,
  );
  // What this tab measures of itself, told to the server (vitals.ts).
  void import("./vitals.ts").then((m) => m.startVitals());
}

void start();
