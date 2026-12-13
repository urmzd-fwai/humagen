import "./react.ts";
import { runDetails } from "@humagen/adapter";
import { type Copy, defaultCopy, RunDetailsView } from "@humagen/components";
import { type Block, renderToSlack } from "@humagen/renderslack";
import type { ActAs, ClientRecord, Humagen } from "./humagen.ts";

/**
 * Run details: what a finished run used, on request.
 *
 * A turn in Slack never shows tokens or cost, since a whole channel reads it.
 * Answers no longer offer a Run Details button: the arrow at the end of an
 * answer opens its conversation in the console. Messages posted before then
 * still carry the button, and a click on one answers the person who clicked,
 * alone, in an ephemeral message: the run's agent, model, tokens, cost and
 * elapsed time, read from the run's record (`GET /api/v1/runs/{id}`).
 *
 * Humagen decides who may read. The run is read as the person the app's
 * client maps the Slack user to (`act_as_client`, `act_as_user`), never as
 * the app's own machine, so a person sees a run's usage in Slack only where
 * they may read the run in the console. A Slack user nobody linked and the
 * client maps to nobody is told so, and Humagen is not asked.
 */

/**
 * Whether this app acts for people at all: its client is enabled and names
 * it, so it acts for the people its client maps and the people who linked
 * their Slack account in its team.
 */
export function actsForPeople(client: ClientRecord | null | undefined, subject: string): boolean {
  return !!client?.enabled && client.slack?.machine === subject;
}

export interface DetailsReply {
  /** Why it was refused, for a log line. Absent when the details were read. */
  refused?: "not-connected" | "not-readable" | "unavailable";
  /** The message's text, and its fallback when it has blocks. */
  text: string;
  blocks?: Block[];
}

/** The ephemeral message that answers one person's click on an old Run Details button. */
export async function runDetailsReply(
  deps: {
    humagen: Pick<Humagen, "getRunFor">;
    /** Who the Slack user is to the app's client, or null (see `App.actAs`). */
    actAs: (user: string) => Promise<ActAs | null>;
    copy?: Copy;
    /** Whether the person who clicked may link their own Slack account now. */
    linking?: boolean;
  },
  runId: string,
  user: string,
): Promise<DetailsReply> {
  const copy = deps.copy ?? defaultCopy;
  const as = await deps.actAs(user).catch(() => null);
  if (!as)
    return {
      refused: "not-connected",
      text: deps.linking ? copy.runDetails.notLinked : copy.runDetails.notConnected,
    };
  let run: Awaited<ReturnType<Humagen["getRunFor"]>>;
  try {
    run = await deps.humagen.getRunFor(runId, as);
  } catch {
    return { refused: "unavailable", text: copy.runDetails.unavailable };
  }
  // Humagen answers 404 for a run the person may not read, as for one that does not exist.
  if (!run) return { refused: "not-readable", text: copy.runDetails.notReadable };
  const view = renderToSlack(<RunDetailsView details={runDetails(run)} copy={copy} />);
  return { text: view.text, blocks: view.pages[0] ?? [] };
}
