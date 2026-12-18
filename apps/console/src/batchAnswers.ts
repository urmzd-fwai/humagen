import {
  type BatchAnswerRequest,
  batchOfAction,
  batchPath,
  batchReport,
  interruptOf,
  recordedApproval,
  type WireBatchAnswer,
  type WireQuestion,
} from "@humagen/adapter/question";
import { batchName, defaultCopy } from "@humagen/components";
import type { Interrupt, UiAction } from "@humagen/core";
import { noteAnswered } from "./answered.ts";
import { ApiError, call } from "./api.ts";

type Send = (req: BatchAnswerRequest) => Promise<{ answers: WireBatchAnswer[] }>;
const post: Send = (req) => call("POST", batchPath(req), req.body);

/** The calls a batch's answers record, as their cards draw them. */
function recorded(got: readonly WireBatchAnswer[]): Interrupt[] {
  const out: Interrupt[] = [];
  for (const a of got) {
    if (a.status !== "answered" && a.status !== "settled") continue;
    const shown = recordedApproval(a.message, a.question);
    if (shown) out.push(shown);
  }
  return out;
}

/**
 * Send a batch card's action: exactly the calls it carries, as one request.
 * The cards then show what was recorded for each. What to tell the person is
 * returned when a call did not end as they asked, for the page's problem
 * line; when every call did, it is a quiet note under the run instead
 * (`useAnswered`), and null is returned. `questions` names the run's calls
 * as their cards do.
 */
export async function answerBatch(
  action: UiAction,
  questions: (run: string) => readonly WireQuestion[] | undefined,
  send: Send = post,
): Promise<string | null> {
  const req = batchOfAction(action);
  if (!req) return null;
  if (req.body.questions.length === 0) {
    noteAnswered(req.run, [], defaultCopy.batchAnswers.noneChosen);
    return null;
  }
  try {
    const { answers } = await send(req);
    const named = (id: string) => {
      const q = questions(req.run)?.find((x) => x.id === id);
      const shown = q ? interruptOf(q) : null;
      return shown?.type === "approval" ? batchName(shown) : undefined;
    };
    const report = batchReport(req, answers, named);
    noteAnswered(req.run, recorded(answers), report && !report.problem ? report.text : undefined);
    return report?.problem ? report.text : null;
  } catch (e) {
    return e instanceof ApiError && e.status === 403
      ? defaultCopy.noPermission
      : e instanceof ApiError
        ? e.message
        : defaultCopy.failure.internal();
  }
}
