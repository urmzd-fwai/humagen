import { defaultCopy } from "@humagen/components";
import type { Failure, FailureCause } from "@humagen/core";
import { buttonClass } from "@humagen/renderweb";
import { cn } from "@humagen/renderweb/lib/utils";
import { type ReactNode, useEffect, useState } from "react";
import { ApiError, api, call } from "./api.ts";
import { follow } from "./cards.tsx";
import { href, type Route } from "./route.ts";

const words = defaultCopy.supervision.fix;
type Link = "providers" | "limits" | "apps" | "access";

/**
 * The page that does what a failure's cause says needs doing, and the
 * permission that page takes to do it. A cause missing here names no page:
 * waiting and Retry, or asking for less, is all there is to do.
 */
const FIXES: Partial<
  Record<
    FailureCause,
    {
      label: Link;
      permission: string;
      route: (agent: string) => Route;
      /** Agents cannot answer until it is fixed: anyone else may tell the admins. */
      tell?: boolean;
    }
  >
> = {
  no_model_provider: {
    label: "providers",
    permission: "clients:write",
    route: () => ({ page: "settings", section: "providers" }),
    tell: true,
  },
  provider_credential: {
    label: "providers",
    permission: "clients:write",
    route: () => ({ page: "settings", section: "providers" }),
    tell: true,
  },
  budget: {
    label: "limits",
    permission: "billing:write",
    route: () => ({ page: "settings", section: "limits" }),
  },
  credential: {
    label: "apps",
    permission: "clients:write",
    route: () => ({ page: "connections", scope: "apps" }),
  },
  undeliverable: {
    label: "apps",
    permission: "clients:write",
    route: () => ({ page: "connections", scope: "apps" }),
  },
  permission_denied: {
    label: "access",
    permission: "agents:write",
    route: (agent) => ({ page: "agent", name: agent, tab: "access" }),
  },
};

let held: Promise<readonly string[]> | undefined;

/** The reader's permissions, read once for every failure the page draws. */
function permissions(): Promise<readonly string[]> {
  held ??= api.me().then(
    (me) => me.permissions,
    (error) => {
      held = undefined;
      throw error;
    },
  );
  return held;
}

/** Forget the permissions read, as a new sign-in or a test's new server would. */
export function forgetFailureFixes() {
  held = undefined;
}

const control = cn(buttonClass("default"), "h-6 px-2 py-0 text-aui-xs pointer-coarse:min-h-11");

/**
 * Tell an Admin, for a reader who cannot fix a model provider: one workspace
 * alert to the admins, at most once a day for each person, which says why
 * agents cannot answer. Once asked, it says so in place of the button.
 */
function TellAdmins() {
  const [state, setState] = useState<"idle" | "busy" | "told" | "ready" | "failed">("idle");
  if (state === "told" || state === "ready")
    return (
      <output className="text-aui-muted text-aui-xs">
        {state === "told" ? words.told : words.ready}
      </output>
    );
  return (
    <>
      <button
        type="button"
        className={control}
        disabled={state === "busy"}
        onClick={() => {
          setState("busy");
          call<unknown>("POST", "/api/v1/me/tell-admin").then(
            () => setState("told"),
            (error) =>
              setState(error instanceof ApiError && error.status === 409 ? "ready" : "failed"),
          );
        }}
      >
        {words.tellAdmin}
      </button>
      {state === "failed" && (
        <output className="text-aui-bad text-aui-xs">{words.tellFailed}</output>
      )}
    </>
  );
}

/**
 * A failed answer's next action, for its failure row: a link to the page
 * that does what its cause says needs doing, such as Open Model Providers,
 * shown only to a reader who may do it there. Where agents cannot answer
 * until a model provider is fixed, anyone else may Tell an Admin. Any other
 * reader is told who can by the cause's own sentence, and is offered nothing
 * they could not finish. Null until the reader's permissions are read, and
 * for a cause no page fixes.
 */
export function useFailureFix(failure: Failure | undefined, agent: string): ReactNode {
  const fix = failure?.cause ? FIXES[failure.cause] : undefined;
  const [may, setMay] = useState<"fix" | "tell" | null>(null);
  useEffect(() => {
    setMay(null);
    if (!fix) return;
    let live = true;
    permissions().then(
      (granted) => {
        if (!live) return;
        if (granted.includes(fix.permission)) setMay("fix");
        else if (fix.tell && granted.includes("runs:read")) setMay("tell");
      },
      () => {},
    );
    return () => {
      live = false;
    };
  }, [fix]);
  if (!fix || !may) return null;
  if (may === "tell") return <TellAdmins />;
  const to = fix.route(agent);
  return (
    <a href={href(to)} data-failure-fix="" onClick={(event) => follow(event)} className={control}>
      {words[fix.label]}
    </a>
  );
}
