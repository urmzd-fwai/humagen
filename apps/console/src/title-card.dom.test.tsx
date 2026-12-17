import assert from "node:assert/strict";
import { afterEach, test } from "node:test";
import { defaultCopy } from "@humagen/components";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { App } from "./App.tsx";
import { BOOT_ID } from "./boot.ts";
import { servedBranding } from "./branding.ts";
import { stubFetch } from "./dom.ts";
import { clearDrafts } from "./drafts.ts";
import { Splash, TitleIntro } from "./pages.ts";

/*
 * The first paint's mark (boot.ts) and the title cards, in a DOM: the mark
 * goes on every screen the console can end on, and the cards are branded
 * from what the server serves to anyone.
 */

let net: ReturnType<typeof stubFetch> | undefined;
const realPreload = Splash.preload;
const realIntroPreload = TitleIntro.preload;
afterEach(() => {
  cleanup();
  net?.restore();
  net = undefined;
  Splash.preload = realPreload;
  TitleIntro.preload = realIntroPreload;
  document.getElementById(BOOT_ID)?.remove();
  for (const m of document.head.querySelectorAll('meta[name^="humagen-logo"]')) m.remove();
  clearDrafts();
  sessionStorage.removeItem("humagen.connection.provider");
});

/** The first paint's overlay, as the build writes it into index.html. */
function boot() {
  const el = document.createElement("div");
  el.id = BOOT_ID;
  el.setAttribute("role", "status");
  document.body.append(el);
}

const gone = () =>
  waitFor(() => assert.equal(document.getElementById(BOOT_ID), null), { timeout: 2000 });
const nobody = {
  principal: { subject: "nell", tenant: "acme", kind: "user", name: "Nell" },
  permissions: null,
};

test("the first paint's mark goes when Splash's code cannot be read", async () => {
  window.history.replaceState(null, "", "/");
  boot();
  // The chunk answers 404: its read fails, and the page's own failure shows.
  Splash.preload = () => Promise.reject(new Error("404 /assets/Splash.js"));
  net = stubFetch({
    "GET /api/v1/me": () => nobody,
    "GET /api/v1/branding": () => servedBranding("Humagen"),
  });
  render(<App />);
  await gone();
});

test("the first paint's mark goes on Splash, the sign-in card and the unreachable card", async () => {
  for (const [name, me, path] of [
    ["splash", () => nobody, "/"],
    ["sign-in problem", () => new Response("{}", { status: 401 }), "/"],
    ["unreachable", () => new Response("bad gateway", { status: 502 }), "/"],
  ] as const) {
    window.history.replaceState(null, "", path);
    boot();
    net = stubFetch({
      "GET /api/v1/me": me,
      "GET /api/v1/branding": () => servedBranding("Humagen"),
    });
    render(<App problem={name === "sign-in problem" ? "Sign in again." : undefined} />);
    await gone();
    cleanup();
    net.restore();
    net = undefined;
  }
});

test("signed out, a deployment's own logo brands the card, and Humagen's mark is never drawn", async () => {
  window.history.replaceState(null, "", "/");
  for (const [name, content] of [
    ["humagen-logo", "/branding/logo"],
    ["humagen-logo-alt", "Acme"],
  ]) {
    const m = document.createElement("meta");
    m.name = name ?? "";
    m.content = content ?? "";
    document.head.append(m);
  }
  const b = servedBranding("Acme");
  assert.equal(b.logo, "/branding/logo");
  assert.equal(b.logo_dark, null);
  assert.equal(b.logo_vector, false, "a logo the server does not call a vector is a raster");
  net = stubFetch({ "GET /api/v1/me": () => new Response("{}", { status: 401 }) });
  render(<App problem={defaultCopy.splash.problems.expired} />);
  await screen.findByText(defaultCopy.splash.problems.expired);
  const logo = document.querySelector("main img") as HTMLImageElement | null;
  assert.equal(logo?.getAttribute("src"), "/branding/logo");
  assert.ok(logo?.classList.contains("max-h-full"), "the logo does not fill the mark's place");
  assert.equal(document.querySelector("main svg.hm-mark"), null, "Humagen's mark is drawn");
});

test("a signed-out visitor can choose Sign In and keep their destination", async () => {
  const path = "/messages/session-123?tab=history";
  window.history.replaceState(null, "", path);
  boot();
  net = stubFetch({ "GET /api/v1/me": () => new Response("{}", { status: 401 }) });
  render(<App />);

  const signIn = await screen.findByRole<HTMLAnchorElement>("link", {
    name: defaultCopy.splash.signIn,
  });
  const target = new URL(signIn.href);
  assert.equal(target.pathname, "/auth/login");
  assert.equal(target.searchParams.get("return_to"), path);
  assert.equal(window.location.pathname, "/messages/session-123");
  await gone();
});

test("an authentication failure clears composer drafts but leaves other tab state", async () => {
  sessionStorage.setItem("humagen.draft.legacy", "not for the next account");
  sessionStorage.setItem("humagen.connection.provider", "github-account");
  net = stubFetch({ "GET /api/v1/me": () => new Response("{}", { status: 401 }) });
  render(<App />);

  await screen.findByRole("link", { name: defaultCopy.splash.signIn });
  assert.equal(sessionStorage.getItem("humagen.draft.legacy"), null);
  assert.equal(sessionStorage.getItem("humagen.connection.provider"), "github-account");
});

test("sign-out shows its card without waiting on the intro and keeps focus if it loads late", async () => {
  window.history.replaceState(null, "", "/");
  let finish = () => {};
  const chunk = new Promise<void>((resolve) => {
    finish = resolve;
  });
  TitleIntro.preload = () => chunk.then(realIntroPreload);
  net = stubFetch({
    "GET /api/v1/me": () => nobody,
    "GET /api/v1/branding": () => servedBranding("Humagen"),
    "POST /auth/logout": () => undefined,
  });
  render(<App />);
  const signOut = await screen.findByRole("button", { name: defaultCopy.splash.signOut });
  sessionStorage.setItem("humagen.draft.scoped", "not after logout");
  assert.equal(screen.queryByText(/Signed in as|Nell/), null);
  fireEvent.click(signOut);

  const signIn = await screen.findByRole("link", { name: defaultCopy.splash.signIn });
  assert.ok(net.seen.some((request) => request.path === "/auth/logout"));
  assert.equal(sessionStorage.getItem("humagen.draft.scoped"), null);
  assert.equal(document.querySelector("main .mark-intro"), null);
  signIn.focus();

  await act(async () => {
    finish();
    await TitleIntro.preload();
  });
  assert.ok(TitleIntro.loaded());
  assert.ok(document.activeElement === signIn, "the focused Sign In link was replaced");
  assert.equal(document.querySelector("main .mark-intro"), null);
});

test("the platform not reachable draws the logo it can, and an empty place where it cannot", async () => {
  window.history.replaceState(null, "", "/");
  const m = document.createElement("meta");
  m.name = "humagen-logo";
  m.content = "/branding/logo";
  document.head.append(m);
  net = stubFetch({ "GET /api/v1/me": () => new Response("bad gateway", { status: 502 }) });
  render(<App />);
  await screen.findByText(defaultCopy.splash.unreachable);
  assert.equal(document.querySelector("main svg.hm-mark"), null, "Humagen's mark is drawn");
  const logo = document.querySelector("main img") as HTMLImageElement | null;
  assert.equal(logo?.getAttribute("src"), "/branding/logo");
  assert.notEqual(logo?.style.visibility, "hidden");
  // The platform cannot serve it: the place is kept, empty, not a broken picture.
  logo?.dispatchEvent(new Event("error"));
  assert.equal(logo?.style.visibility, "hidden");
  assert.ok(screen.getByRole("button", { name: defaultCopy.splash.tryAgain }));
});
