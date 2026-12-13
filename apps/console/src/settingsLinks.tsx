import type { Preferences } from "./api.ts";
import type { Route } from "./route.ts";

/*
 * What the sidebar's account row needs of settings: the person's picture and
 * where Settings opens. They live apart from Settings.tsx so the sidebar,
 * which every page shows, does not load the settings pages.
 */

/** A person's picture, or their initial when they have none. */
export function Avatar({
  name,
  prefs,
  size = 28,
}: {
  name: string;
  prefs: Preferences | null;
  size?: number;
}) {
  if (prefs?.has_photo) {
    return (
      <img
        src={`/api/v1/preferences/photo?v=${prefs.photo_version}`}
        alt=""
        width={size}
        height={size}
        className="shrink-0 rounded-full object-cover"
        style={{ width: size, height: size }}
      />
    );
  }
  return (
    <span
      aria-hidden
      className="inline-flex shrink-0 items-center justify-center rounded-full bg-aui-hover font-medium text-aui-fg"
      style={{
        width: size,
        height: size,
        fontSize: Math.max(12, Math.round(size * 0.42)),
        lineHeight: 1,
      }}
    >
      {(name.trim()[0] ?? "?").toUpperCase()}
    </span>
  );
}

const SETUP_DONE = "humagen:setup-done";
const SETUP_LEFT = "humagen:setup-left";

/** The person left Set up by Skip or Finish: it no longer opens by itself. Settings still opens it. */
export function noteSetupLeft(): void {
  try {
    localStorage.setItem(SETUP_LEFT, "1");
  } catch {}
}

/** Whether the person left Set up in this browser. */
export function setupLeft(): boolean {
  try {
    return localStorage.getItem(SETUP_LEFT) === "1";
  } catch {
    return false;
  }
}

/** Whether Set up has a row open, as it was last seen: until it is seen with none, it has. */
export function noteSetupOpen(open: boolean): void {
  try {
    if (open) localStorage.removeItem(SETUP_DONE);
    else localStorage.setItem(SETUP_DONE, "1");
  } catch {}
}

/**
 * Where the account menu's Settings opens: Set up while a step is open there,
 * for someone who may change agents and has not left it; else the first
 * section, Profile.
 */
export function settingsRoute(can: (permission: string) => boolean): Route {
  let done = false;
  try {
    done = localStorage.getItem(SETUP_DONE) === "1";
  } catch {}
  if (can("agents:write") && !done && !setupLeft()) return { page: "settings", section: "setup" };
  return { page: "settings", section: "profile" };
}
