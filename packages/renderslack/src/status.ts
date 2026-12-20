import type { TaskStatus } from "@humagen/core";

/**
 * Slack has fewer task states than humagen. Plans accept `pending`; task cards
 * and stream task_update chunks accept only in_progress/complete/error
 * (verified with blocks.validate). `waiting` is blocked on a person, so in a
 * plan it shows as pending (no spinner); `denied` is an outcome, shown as error
 * with the reason in output. A step or call that a turn which ended, or a
 * held try, left unfinished has no state either: where Slack can still change
 * its card (posted, or on the message still streaming), it reaches here as
 * error with "No result" as its output (`endedCall` in components), never as
 * running; a card on a message already closed is not sent again. Streamed
 * chunks are never `inPlan`, so a plan's step that never started streams as
 * in progress, and an ended plan is left as it was streamed; posted, its steps
 * reach here as their tasks say.
 */
export function slackTaskStatus(status: TaskStatus, inPlan: boolean): string {
  switch (status) {
    case "waiting":
      return inPlan ? "pending" : "in_progress";
    case "pending":
      return inPlan ? "pending" : "in_progress";
    case "denied":
      return "error";
    default:
      return status;
  }
}

/** Words that replace a state Slack can't show natively. */
export function slackTaskNote(status: TaskStatus): string | undefined {
  if (status === "waiting") return "Waiting for approval";
  if (status === "denied") return "Not run: approval denied";
  return undefined;
}
