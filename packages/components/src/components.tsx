import {
  ActionId,
  type Approval,
  type Approval as ApprovalT,
  type Attachment,
  budgetPressure,
  type Citation,
  type Clarification,
  canDecide,
  contextPressure,
  type Failure,
  type FailureCause,
  type Field,
  fileEdits,
  formatAmount,
  formatTokens,
  type InboxItem,
  type Interrupt,
  isRetryable,
  type Judgement,
  type Notice,
  paragraphsAtSteps,
  readAgentChange,
  readLegacyReview,
  recoveredCalls,
  SERVICE_TONE,
  type Segment,
  type SessionState,
  type SystemAlert,
  submittedReviews,
  type Task as TaskT,
  type Turn,
  timeline,
  timeToken,
} from "@humagen/core";
import {
  type ActionRef,
  Actions,
  Amount,
  Button,
  Callout,
  Checkboxes,
  Code,
  Context,
  type DecisionPanelProps,
  Divider,
  Feedback,
  Fields,
  File,
  Header,
  Markdown,
  Menu,
  Only,
  overridable,
  Plan,
  Request,
  Row,
  Sources,
  Summary,
  Task,
  Terminal,
  Text,
  useSurface,
} from "@humagen/primitives";
import { createContext, type ReactNode, useContext } from "react";
import { AgentChangeCards } from "./agent-change";
import { type Copy, defaultCopy } from "./copy";
import { AnswerText, reviewCountLine, SubmittedReviewCard, submittedPoint } from "./review";
import { endedCall, leftUnfinished, toolsLine } from "./timeline";
import { ChangedFiles, turnSettled } from "./turn-changes";
import { FailedCommands, workSummary } from "./work";

/** Conversation decisions can offer choices and reply fields directly. */
export const DirectDecisionControls = createContext(false);

const DecisionPanel = overridable(
  "DecisionPanel",
  ({ heading, children, controls, meta }: DecisionPanelProps) => (
    <>
      {heading}
      {children}
      {controls}
      {meta}
    </>
  ),
);

interface WithCopy {
  copy?: Copy;
}

/**
 * What the host can act on, so a surface never offers a control that leads
 * nowhere. Leave a key out (or true) to offer it; false hides it on every surface.
 */
export interface TurnCapabilities {
  /** Rating the answer (Helpful / Not helpful) and commenting on it. */
  feedback?: boolean;
  /** Regenerate on an answered turn, where a surface offers it. */
  regenerate?: boolean;
  /** Report Issue on an internal failure. */
  report?: boolean;
  /** Ask Follow-up on a review's findings, which puts words in the host's composer. */
  followUp?: boolean;
  /**
   * Continue in a Code Channel on a finished answer. Unlike the others it is
   * left out unless a host turns it on: only Slack has the place, and only
   * where the workspace opted in.
   */
  codeChannel?: boolean;
  /**
   * "Let the approval agent decide in this thread" in a menu on an approval
   * that waits for a person. Offered only when a host says it can (`true`):
   * the console sets the mode with its own toggle under the composer.
   */
  approvalAgent?: boolean;
}

/**
 * One value of a call, as an approval shows it. A field is a label and a
 * short value. A value one field cannot hold (text too long or on several
 * lines, or a structure nested past what fields show) is a `block` under its
 * label: words, or pretty-printed JSON. Shown whole; a surface may fold it.
 */
export interface PreviewItem extends Field {
  block?: "text" | "json";
}

/** What an approval shows of its call, in the order of its arguments. */
export interface ApprovalPreview {
  items: PreviewItem[];
}

/** The longest value a field shows; a longer one, or one with a line break, is a block of text. */
const FIELD_CHARS = 120;
/** How deep a call's objects and arrays are opened into fields: `edits.1.old`, `suite.cases.1`. */
const OPENED_DEPTH = 2;
/** The most fields and blocks one argument opens into; past that it is one block of JSON. */
const OPENED_PARTS = 12;
/**
 * The longest line of fields an approval may show in a batch's list. Slack
 * cuts a checkbox's description past this, so an approval that needs more is
 * decided on its own card on every surface.
 */
const BATCH_LINE_CHARS = 150;

const isScalar = (v: unknown): v is string | number | boolean =>
  typeof v === "string" || typeof v === "number" || typeof v === "boolean";

/** Characters that reorder the text around them. Each shows as its code point. */
const BIDI_CONTROLS = /[\u202A-\u202E\u2066-\u2069]/g;
const visible = (text: string) =>
  text.replace(BIDI_CONTROLS, (c) => `<U+${c.charCodeAt(0).toString(16).toUpperCase()}>`);

/** One step of a path: `.name`, `.1`, or `["a.b"]` for a key a dot or bracket would make ambiguous. */
const step = (key: string, first: boolean) =>
  /^[^.[\]\s"]+$/.test(key) ? (first ? key : `.${key}`) : `[${JSON.stringify(key)}]`;

const textOrField = (label: string, value: string): PreviewItem =>
  value.length > FIELD_CHARS || value.includes("\n")
    ? { label, value, block: "text" }
    : { label, value };

/**
 * One argument that is an object or an array, opened into fields by path
 * (`config.platform`, `edits.1.old`), text read as text. A nested null, empty
 * text, list or object shows as `null`, `""`, `[]` or `{}`. Past
 * `OPENED_DEPTH`, or when it would open into more than `OPENED_PARTS`, it is
 * one block of JSON.
 */
function openedItems(label: string, value: unknown, depth: number): PreviewItem[] {
  if (value === null || value === undefined) return [{ label, value: "null" }];
  if (typeof value === "string" && value === "") return [{ label, value: '""' }];
  if (isScalar(value)) return [textOrField(label, String(value))];
  if (typeof value !== "object") return [];
  const entries: [string, unknown][] = Array.isArray(value)
    ? value.map((v, i) => [String(i + 1), v])
    : Object.entries(value);
  if (entries.length === 0) return [{ label, value: Array.isArray(value) ? "[]" : "{}" }];
  if (Array.isArray(value) && value.every(isScalar)) {
    // As JSON, so ["a, b", "c"] and ["a", "b", "c"] read apart.
    const listed = JSON.stringify(value);
    if (listed.length <= FIELD_CHARS) return [{ label, value: listed }];
  }
  if (depth < OPENED_DEPTH) {
    const items = entries.flatMap(([k, v]) => openedItems(label + step(k, false), v, depth + 1));
    if (items.length <= OPENED_PARTS) return items;
  }
  return [{ label, value: JSON.stringify(value, null, 2), block: "json" }];
}

/**
 * Fallback preview when a tool supplies none. A scalar argument is a field,
 * as it always was, whatever its length. An object or an array is opened
 * into fields by path, and a value too long for a field is a block of text,
 * so an approver reads every value without a JSON dump of the whole call.
 * Characters that reorder text show as their code points.
 */
export function approvalPreview(
  approval: Pick<Approval, "budget" | "preview" | "args">,
  copy: Copy = defaultCopy,
): ApprovalPreview {
  if (approval.budget) {
    const b = approval.budget;
    return {
      items: [
        { label: copy.budgetHold.limit, value: `${b.max} (${b.scope})` },
        { label: copy.budgetHold.used, value: b.used },
        ...(b.granted ? [{ label: copy.budgetHold.granted, value: b.granted }] : []),
        { label: copy.budgetHold.grants, value: b.grant },
      ],
    };
  }
  if (approval.preview) return { items: approval.preview };
  const items = Object.entries(approval.args ?? {}).flatMap(([key, value]): PreviewItem[] =>
    isScalar(value)
      ? [{ label: step(key, true), value: String(value) }]
      : value === null || value === undefined
        ? []
        : openedItems(step(key, true), value, 0),
  );
  return {
    items: items.map((i) => ({ ...i, label: visible(i.label), value: visible(i.value) })),
  };
}

/** The fields of an approval's preview, without the values too long for one. */
export function previewFields(approval: Approval, copy: Copy = defaultCopy): Field[] {
  return approvalPreview(approval, copy)
    .items.filter((i) => !i.block)
    .map(({ label, value }) => ({ label, value }));
}

/** An approval's fields on one line, as a batch's list shows it. */
const batchLine = (approval: Approval, copy: Copy) =>
  previewFields(approval, copy)
    .map((f) => `${f.label}: ${f.value}`)
    .join(" ");

/**
 * A call named in a sentence, as a batch's list shows it: its tool, then its
 * values. Calls of one tool share a summary, and a summary is a question.
 */
export function batchName(approval: Approval, copy: Copy = defaultCopy): string {
  const values = previewFields(approval, copy)
    .map((f) => `${f.label}: ${f.value.trim()}`)
    .join(", ");
  const call = approval.tool || approval.summary.replace(/\?$/, "");
  return values ? `${call} (${values})` : call;
}

/**
 * True when a batch's list shows every value of the call: no value needs a
 * block, and its fields fit one line. Any other approval is decided on its
 * own card, so nobody approves a value they were not shown.
 */
export function shownInBatch(approval: Approval, copy: Copy = defaultCopy): boolean {
  return (
    !approvalPreview(approval, copy).items.some((i) => i.block) &&
    batchLine(approval, copy).length <= BATCH_LINE_CHARS
  );
}

/** An approval's preview as one list, in the order of its arguments. */
function PreviewView({ preview, url }: { preview: ApprovalPreview; url?: string }) {
  if (preview.items.length === 0) return null;
  return <Fields items={preview.items} {...(url ? { url } : {})} />;
}

function fileWritePreview(preview: ApprovalPreview, copy: Copy): ApprovalPreview {
  const path = preview.items.find((item) => item.label === "path");
  if (!path) return preview;
  return {
    items: [
      { ...path, label: copy.conversation.decisionCard.file },
      ...preview.items
        .filter((item) => item !== path)
        .map((item) =>
          item.label === "content"
            ? { ...item, label: copy.conversation.decisionCard.contents, block: "text" as const }
            : item,
        ),
    ],
  };
}

export function approvalTitle(approval: Pick<Approval, "tool" | "summary">, copy = defaultCopy) {
  return approval.tool === "file_write" ? copy.conversation.activeRuns.writeFile : approval.summary;
}

function withReason(line: string, reason?: string) {
  return reason ? `${line}: "${reason}"` : line;
}

/**
 * Words a model wrote, made inert for the Text primitive: a link's markup and a
 * time token are broken with a zero-width space, so they show as typed and
 * nothing in them becomes a link. Each renderer already escapes what would
 * ping on its surface.
 */
export function untrusted(text: string): string {
  return text.replaceAll("](", "]\u200B(").replaceAll("{{", "{\u200B{");
}

/**
 * The approval agent's view of a call: what it decided and why, then each
 * field the workspace's schema adds as a label and its value, then what it
 * rests on. Muted lines, so the call itself stays the point of the card.
 */
function JudgementView({ judgement: j, copy }: { judgement: Judgement; copy: Copy }) {
  const words = copy.judgement;
  const fields = (j.fields ?? []).map((f) => `**${untrusted(f.label)}:** ${untrusted(f.value)}`);
  const references = j.references ?? [];
  // Slack reads it as one line under the call: the workspace's fields first
  // (a risk level), then the decision and its reason, then what it rests on.
  if (useSurface().surface === "slack") {
    return (
      <Context
        items={[
          ...fields,
          withReason(`**${words.by}:** ${words.decision[j.decision]}`, untrusted(j.reason)),
          ...(references.length > 0 ? [words.basedOn(references.map(untrusted))] : []),
        ]}
      />
    );
  }
  return (
    <>
      <Context
        items={[withReason(`**${words.by}:** ${words.decision[j.decision]}`, untrusted(j.reason))]}
      />
      {fields.length > 0 && <Context items={fields} />}
      {references.length > 0 && <Context items={[words.basedOn(references.map(untrusted))]} />}
    </>
  );
}

export type ApprovalCardProps = {
  turnId: string;
  approval: Approval;
  /** Who is looking. Non-initiators can ask but never approve. */
  viewer?: string;
  /** Offer to let the approval agent decide the conversation's next actions (`TurnCapabilities.approvalAgent`). */
  offerAgent?: boolean;
  /** Where the whole call can be read (the run or the message), for a surface that cuts a long value. */
  url?: string;
} & WithCopy;

/**
 * Approval gate. Point first, a preview of exactly what will happen, specific
 * verbs, one emphasized button, and a record in place of the controls once decided.
 * Slack draws it as its own card block (renderslack `native.tsx`).
 */
export const ApprovalCard = overridable("ApprovalCard", ApprovalCardBase);

function ApprovalCardBase({
  turnId,
  approval,
  viewer,
  offerAgent = false,
  url,
  copy = defaultCopy,
}: ApprovalCardProps) {
  const directControls = useContext(DirectDecisionControls);
  const web = useSurface().surface === "web";
  const compactWebDecision = web && !approval.budget;
  const { decision } = approval;
  const proposed = approvalPreview(approval, copy);
  const fileWrite = web && approval.tool === "file_write";
  const preview = fileWrite ? fileWritePreview(proposed, copy) : proposed;
  const summary = directControls && web ? approvalTitle(approval, copy) : approval.summary;
  const heading = <Text text={`**${summary}**`} />;
  const detail = <PreviewView preview={preview} {...(url ? { url } : {})} />;
  // A run held at a limit is granted more or stopped, not approved or cancelled.
  const approveLabel = approval.budget
    ? copy.budgetHold.grant(approval.budget.grant)
    : (approval.approveLabel ?? copy.approve);
  const denyLabel = approval.budget ? copy.budgetHold.stop : copy.declineAction;
  const payload = { turnId, target: approval.id };
  const allowed = viewer === undefined || canDecide(approval, viewer);
  const { judgement } = approval;
  const judged = judgement ? <JudgementView judgement={judgement} copy={copy} /> : null;
  const evidence =
    preview.items.length > 0 || judged ? (
      <>
        {detail}
        {judged}
      </>
    ) : undefined;
  // When the approval agent decided, the record's note repeats its reason, which the
  // judgement already shows: the record keeps only who and when.
  const noted = (reason?: string) =>
    reason && judgement?.reason && reason.endsWith(judgement.reason) ? undefined : reason;

  if (decision.kind === "asked") {
    // Asking halts the call; the agent answers, then the gate is raised again.
    return (
      <DecisionPanel
        kind="approval"
        state="pending"
        heading={heading}
        meta={
          <Context
            items={[`${copy.askedBy(decision.by, timeToken(decision.at))}: "${decision.question}"`]}
          />
        }
      >
        {evidence}
      </DecisionPanel>
    );
  }

  if (decision.kind === "pending" && !allowed) {
    return (
      <DecisionPanel
        kind="approval"
        state="pending"
        heading={heading}
        controls={
          <Actions blockId={`approval:${approval.id}:r${approval.revision ?? 0}`}>
            <Button label={copy.askApproval} action={{ id: ActionId.ask, payload }} />
          </Actions>
        }
        meta={
          <Context
            items={[copy.notYours, ...(approval.actsForPerson ? [copy.actsForPerson] : [])]}
          />
        }
      >
        {evidence}
      </DecisionPanel>
    );
  }

  if (decision.kind === "pending") {
    const meta = [
      approval.actingAs ? copy.actingAs(approval.actingAs) : null,
      approval.actsForPerson ? copy.actsForPerson : null,
      approval.expiresAt ? copy.expires(timeToken(approval.expiresAt)) : null,
    ].filter((x): x is string => x !== null);
    return (
      <>
        <Summary text={copy.approvalNeeded(summary)} />
        <DecisionPanel
          kind="approval"
          state="pending"
          status={copy.conversation.decisionCard.approval}
          heading={heading}
          meta={meta.length > 0 && <Context items={meta} />}
          controls={
            <Actions blockId={`approval:${approval.id}:r${approval.revision ?? 0}`}>
              {compactWebDecision && (
                <Button
                  label={copy.decline}
                  action={{ id: ActionId.deny, payload }}
                  accessibilityLabel={`${denyLabel}: ${summary}`}
                  // What to do instead goes with the decline, to the agent. A call that acts as
                  // the person takes words only from them, and a card cannot tell who reads it.
                  note={approval.actsForPerson ? undefined : copy.supervision.declineNote}
                />
              )}
              <Button
                label={approveLabel}
                style={approval.destructive ? "danger" : "primary"}
                action={{ id: ActionId.approve, payload }}
                // A budget question's summary is long: its buttons say enough alone.
                accessibilityLabel={approval.budget ? undefined : `${approveLabel}: ${summary}`}
                confirm={approval.destructive ? copy.confirmDestructive : undefined}
              />
              {approval.editable && !approval.actsForPerson && (
                <Button label={copy.edit} action={{ id: ActionId.edit, payload }} />
              )}
              {!directControls && !approval.budget && (
                <Button label={copy.askApproval} action={{ id: ActionId.ask, payload }} />
              )}
              {approval.rememberable && (
                <Button
                  label={copy.alwaysAllow(approval.tool)}
                  action={{ id: ActionId.remember, payload }}
                />
              )}
              {!compactWebDecision && (
                <Button
                  label={denyLabel}
                  action={{ id: ActionId.deny, payload }}
                  accessibilityLabel={
                    approval.budget ? undefined : `${denyLabel}: ${approval.summary}`
                  }
                />
              )}
              {/* The conversation's mode, not this call: a menu, so it never reads as a decision. */}
              {offerAgent && !approval.budget && (
                <Menu
                  label={copy.moreOptions}
                  items={[
                    {
                      label: copy.approvals.letAgentDecide,
                      action: { id: ActionId.approvalMode, payload: { turnId, target: "auto" } },
                    },
                  ]}
                />
              )}
            </Actions>
          }
        >
          {evidence}
        </DecisionPanel>
      </>
    );
  }

  if (decision.kind === "approved") {
    const record = withReason(
      copy.approvedBy(decision.by, timeToken(decision.at)),
      noted(decision.reason),
    );
    if (web)
      return (
        <DecisionPanel
          kind="approval"
          state="recorded"
          heading={heading}
          meta={<Context items={[record]} />}
          detailsLabel={copy.conversation.decisionCard.details}
        >
          {evidence}
        </DecisionPanel>
      );
    return (
      <>
        <Text text={`**${approval.summary}**`} />
        <PreviewView preview={preview} {...(url ? { url } : {})} />
        {judged}
        <Context items={[record]} />
      </>
    );
  }

  // Record what happened when the action was not approved.
  const outcome = approval.budget
    ? copy.budgetHold.stopped
    : decision.kind === "denied"
      ? copy.rejected
      : decision.kind === "expired"
        ? copy.timedOut
        : copy.cancelled;
  if (web) {
    const record =
      decision.kind === "denied"
        ? withReason(
            (approval.budget ? copy.budgetHold.stoppedBy : copy.declinedBy)(
              decision.by,
              timeToken(decision.at),
            ),
            noted(decision.reason),
          )
        : outcome;
    return (
      <DecisionPanel
        kind="approval"
        state="recorded"
        heading={heading}
        meta={<Context items={[record]} />}
        detailsLabel={copy.conversation.decisionCard.details}
      >
        {evidence}
      </DecisionPanel>
    );
  }
  return (
    <>
      <Text text={`~~${approval.summary}~~ ${outcome}`} />
      {judged}
      {decision.kind === "denied" && (
        <Context
          items={[
            withReason(
              (approval.budget ? copy.budgetHold.stoppedBy : copy.rejectedBy)(
                decision.by,
                timeToken(decision.at),
              ),
              noted(decision.reason),
            ),
          ]}
        />
      )}
    </>
  );
}

export type ApprovalBatchProps = {
  turnId: string;
  approvals: ApprovalT[];
  /** Who is looking. Slack's carousel offers a card they may not decide only Ask. */
  viewer?: string;
  /** Offer letting the approval agent decide from here on, as one approval's card does. */
  offerAgent?: boolean;
  /** Where the whole call can be read, for a card that shows a long value. */
  url?: string;
} & WithCopy;

/**
 * Several gated calls at once: one message, every item listed, all checked by
 * default, one "Approve Selected". Each action answers exactly the calls it
 * carries: Approve Selected and Decline the ticked ones, Approve All and
 * Cancel All the listed ones. An unticked call keeps waiting for its own answer.
 * The list holds only the calls it shows whole (`shownInBatch`). A call with
 * a long or nested value is its own approval card under the list, so nothing
 * in the list approves a value nobody saw; with fewer than two calls left for
 * the list, every call is its own card.
 * Slack draws it as a carousel of approval cards (renderslack `native.tsx`).
 */
export const ApprovalBatch = overridable("ApprovalBatch", ApprovalBatchBase);

function ApprovalBatchBase({
  turnId,
  approvals,
  viewer,
  offerAgent = false,
  url,
  copy = defaultCopy,
}: ApprovalBatchProps) {
  const name = `batch:${turnId}`;
  const listed = approvals.filter((a) => shownInBatch(a, copy));
  const card = (a: ApprovalT) => (
    <ApprovalCard
      key={a.id}
      turnId={turnId}
      approval={a}
      viewer={viewer}
      offerAgent={offerAgent}
      {...(url ? { url } : {})}
      copy={copy}
    />
  );
  if (listed.length < 2) return <>{approvals.map(card)}</>;
  const alone = approvals.filter((a) => !listed.includes(a));
  const acting = listed.filter((a) => a.actsForPerson).map((a) => a.summary);
  return (
    <>
      <Summary text={copy.approvalNeeded(copy.batchTitle(approvals.length))} />
      <DecisionPanel
        kind="approval"
        state="pending"
        status={copy.conversation.decisionCard.approval}
        heading={<Text text={`**${copy.batchTitle(listed.length)}**`} />}
        meta={acting.length > 0 && <Context items={[copy.actsForPersonIn(acting)]} />}
        controls={
          <Actions blockId={`${name}:actions`}>
            <Button
              label={copy.approveSelected}
              style="primary"
              collects={name}
              action={{ id: ActionId.approveSelected, payload: { turnId, target: name } }}
            />
            <Menu
              label={copy.moreOptions}
              items={[
                {
                  label: copy.approveAll(listed.length),
                  action: {
                    id: ActionId.approveAll,
                    payload: { turnId, target: name, selection: listed.map((a) => a.id) },
                  },
                },
                // The conversation's mode, not these calls. A run held at a limit is the person's to decide.
                ...(offerAgent && !approvals.some((a) => a.budget)
                  ? [
                      {
                        label: copy.approvals.letAgentDecide,
                        action: { id: ActionId.approvalMode, payload: { turnId, target: "auto" } },
                      },
                    ]
                  : []),
                {
                  label: copy.denyAll,
                  action: {
                    id: ActionId.denyAll,
                    payload: { turnId, target: name, selection: listed.map((a) => a.id) },
                  },
                  danger: true,
                },
              ]}
            />
            <Button
              label={copy.declineSelected}
              collects={name}
              action={{ id: ActionId.deny, payload: { turnId, target: name } }}
            />
          </Actions>
        }
      >
        <Checkboxes
          name={name}
          options={listed.map((a) => ({
            id: a.id,
            label: a.summary,
            description: batchLine(a, copy),
          }))}
          selected={listed.map((a) => a.id)}
        />
      </DecisionPanel>
      {alone.length > 0 && <Context items={[copy.batchAlone(alone.length)]} />}
      {alone.map(card)}
    </>
  );
}

export type ClarificationCardProps = { turnId: string; clarification: Clarification } & WithCopy;

export function isYesNoChoice(labels: readonly string[]): boolean {
  if (labels.length !== 2) return false;
  const choices = labels.map((label) => label.trim().toLowerCase());
  return choices.includes("yes") && choices.includes("no");
}

/**
 * Clarifying choice: two to four unstyled options, each with a line of context, plus a way out.
 * Slack draws it as its own container block (renderslack `native.tsx`).
 */
export const ClarificationCard = overridable("ClarificationCard", ClarificationCardBase);

function ClarificationCardBase({
  turnId,
  clarification,
  copy = defaultCopy,
}: ClarificationCardProps) {
  const directControls = useContext(DirectDecisionControls);
  const web = useSurface().surface === "web";
  const { answer, options, judgement } = clarification;
  // The approval agent's part, in Auto: an answer it gave, which the person
  // can tell from their own, or why it left the question for them.
  const judged = judgement ? (
    <Context
      items={[
        withReason(
          judgement.decision === "allow"
            ? copy.judgement.answered
            : `**${copy.judgement.by}:** ${copy.judgement.decision[judgement.decision]}`,
          untrusted(judgement.reason),
        ),
      ]}
    />
  ) : null;
  const record = (line: string, note?: ReactNode) => (
    <DecisionPanel
      kind="question"
      state="recorded"
      heading={<Text text={clarification.question} />}
      meta={
        <>
          <Context items={[line]} />
          {note}
        </>
      }
    />
  );
  if (answer.kind === "answered") {
    const picked = options.filter((o) => answer.optionIds.includes(o.id)).map((o) => o.label);
    // Words typed instead of a pick read as an answer, not a choice.
    const line =
      picked.length === 0 && answer.other
        ? copy.repliedBy(answer.by, answer.other, timeToken(answer.at))
        : copy.answeredBy(
            answer.by,
            picked.concat(answer.other ? [`"${answer.other}"`] : []).join(", "),
            timeToken(answer.at),
          );
    return record(line, judged);
  }
  if (answer.kind === "unsure") {
    return record(copy.unsureBy(answer.by, timeToken(answer.at)));
  }
  if (answer.kind === "declined") {
    return record(withReason(copy.declinedBy(answer.by, timeToken(answer.at)), answer.reason));
  }
  if (answer.kind === "expired" || answer.kind === "cancelled") {
    // Nobody answered: say what happened instead, with no way left to answer.
    const line =
      answer.kind === "expired"
        ? (answer.note ?? copy.questionExpired)
        : copy.questionCancelled(answer.note);
    return record(`${line} | ${timeToken(answer.at)}`);
  }
  // Someone it is not for reads it, and is told whom it is for.
  if (clarification.forOthers) {
    return record(clarification.forOthers);
  }
  const immediate =
    web &&
    !clarification.allowOther &&
    !clarification.allowUnsure &&
    isYesNoChoice(options.map((option) => option.label));
  const rows = web && directControls && !immediate;
  const described = rows ? [] : options.filter((o) => o.description);
  const body = [
    `**${clarification.question}**`,
    ...described.map((o) => `• **${o.label}**: ${o.description}`),
  ].join("\n");
  return (
    <>
      <Summary text={copy.inputNeeded(clarification.question)} />
      <DecisionPanel
        kind="question"
        state="pending"
        status={copy.conversation.decisionCard.question}
        heading={<Text text={body} />}
        controls={
          <Actions
            blockId={`clarification:${clarification.id}`}
            confirmChoice={
              immediate || (directControls && !web) || (web && options.length === 0)
                ? undefined
                : {
                    label: copy.conversation.answerChoice,
                    hint: rows ? undefined : copy.conversation.questionHint,
                    rows,
                  }
            }
          >
            {options.map((o) => (
              <Button
                key={o.id}
                label={o.label}
                description={rows ? o.description : undefined}
                action={{
                  id: ActionId.clarify,
                  payload: { turnId, target: clarification.id, option: o.id },
                }}
              />
            ))}
            {clarification.allowUnsure && (
              <Button
                label={copy.unsure}
                action={{ id: ActionId.unsure, payload: { turnId, target: clarification.id } }}
              />
            )}
            {clarification.allowOther && (
              <Button
                label={copy.somethingElse}
                textEntry={
                  directControls && options.length === 0
                    ? copy.conversation.replyPlaceholder
                    : undefined
                }
                action={{
                  id: ActionId.clarifyOther,
                  payload: { turnId, target: clarification.id },
                }}
              />
            )}
          </Actions>
        }
      >
        {judged}
      </DecisionPanel>
    </>
  );
}

export function InterruptCard({
  turnId,
  interrupt,
  viewer,
  offerAgent,
  url,
  copy,
}: {
  turnId: string;
  interrupt: Interrupt;
  viewer?: string;
  offerAgent?: boolean;
  url?: string;
} & WithCopy) {
  return interrupt.type === "approval" ? (
    <ApprovalCard
      turnId={turnId}
      approval={interrupt}
      viewer={viewer}
      offerAgent={offerAgent}
      {...(url ? { url } : {})}
      copy={copy}
    />
  ) : (
    <ClarificationCard turnId={turnId} clarification={interrupt} copy={copy} />
  );
}

/** The controls for questions still open in a turn. */
export function OpenInterrupts({
  turn,
  viewer,
  offerAgent,
  copy = defaultCopy,
}: { turn: Turn; viewer?: string; offerAgent?: boolean } & WithCopy) {
  const owned = taskOwned(turn);
  const open = turn.interrupts.filter(waitingOn);
  const pendingApprovals = open.filter(
    (i): i is ApprovalT => i.type === "approval" && i.decision.kind === "pending",
  );
  const runUrl = turn.sessionUrl ?? turn.source?.url;
  return (
    <>
      {/* Gated tool rows hold their own controls on the web; Slack gets the cards. */}
      {pendingApprovals.length > 1 && owned.size > 0 ? (
        <Only surface="slack">
          <ApprovalBatch
            turnId={turn.id}
            approvals={pendingApprovals}
            viewer={viewer}
            offerAgent={offerAgent}
            {...(runUrl ? { url: runUrl } : {})}
            copy={copy}
          />
        </Only>
      ) : pendingApprovals.length > 1 ? (
        <>
          <ApprovalBatch
            turnId={turn.id}
            approvals={pendingApprovals}
            viewer={viewer}
            offerAgent={offerAgent}
            {...(runUrl ? { url: runUrl } : {})}
            copy={copy}
          />
          {open
            .filter((i) => !pendingApprovals.includes(i as ApprovalT))
            .map((i) => (
              <InterruptCard
                key={i.id}
                turnId={turn.id}
                interrupt={i}
                viewer={viewer}
                offerAgent={offerAgent}
                {...(runUrl ? { url: runUrl } : {})}
                copy={copy}
              />
            ))}
        </>
      ) : (
        open.map((i) =>
          owned.has(i.id) && i.type === "approval" && i.decision.kind === "pending" ? (
            <Only key={i.id} surface="slack">
              <InterruptCard
                turnId={turn.id}
                interrupt={i}
                viewer={viewer}
                offerAgent={offerAgent}
                {...(runUrl ? { url: runUrl } : {})}
                copy={copy}
              />
            </Only>
          ) : (
            <InterruptCard
              key={i.id}
              turnId={turn.id}
              interrupt={i}
              viewer={viewer}
              offerAgent={offerAgent}
              {...(runUrl ? { url: runUrl } : {})}
              copy={copy}
            />
          ),
        )
      )}
    </>
  );
}

/** Severity stated in words, with recovery actions instead of a dead end. */
export function NoticeView({ notice, copy = defaultCopy }: { notice: Notice } & WithCopy) {
  // What the runtime did on its own is a quiet record, not an alert.
  if (notice.kind === "silence" || notice.kind === "model_fallback" || notice.kind === "retried") {
    return <Context items={[notice.title ? `**${notice.title}**: ${notice.body}` : notice.body]} />;
  }
  return (
    <>
      <Callout
        tone={notice.tone}
        title={notice.title ?? copy.tone[notice.tone]}
        text={notice.body}
      />
      {notice.actions && notice.actions.length > 0 && (
        <Actions blockId={`notice:${notice.id}`}>
          {notice.actions.map((a) => (
            <Button key={a.label} label={a.label} action={a.action} />
          ))}
        </Actions>
      )}
    </>
  );
}

function capitalize(text: string) {
  return text.charAt(0).toUpperCase() + text.slice(1);
}

export function failureTitle(failure: Failure, copy: Copy = defaultCopy, agent?: string): string {
  if (failure.cause)
    return causeTitle(failure.cause, agent?.trim() || copy.runFailure.someone, copy);
  return failure.title || capitalize(copy.failure[failure.kind](failure.service));
}

/** What happened to the agent, by what stopped it. */
function causeTitle(cause: FailureCause, agent: string, copy: Copy): string {
  const words = copy.runFailure;
  if (cause === "no_model_provider" || cause === "provider_credential")
    return words.couldNotRun(agent);
  if (cause === "undeliverable") return words.couldNotReply(agent);
  return words.couldNotFinish(agent);
}

/** Why a cause stopped the run. A cause this copy has no sentence for is said as an unknown one. */
function causeSentence(cause: string, copy: Copy): string {
  const because: Record<string, string> = copy.runFailure.because;
  return Object.hasOwn(because, cause)
    ? (because[cause] as string)
    : copy.runFailure.because.unknown;
}

/**
 * What failed, as the one line a surface says first: the adapter's line from
 * the run's real error, or the cause's sentence, and never a credential's
 * path. A web callout says it; Slack says it under its title.
 */
export function failureLead(failure: Failure, copy: Copy = defaultCopy): string {
  const text = failure.message?.trim() ?? "";
  if (CREDENTIAL_PATH.test(text)) return copy.credentialUnavailable;
  if (failure.cause) return text || causeSentence(failure.cause, copy);
  return text || copy.runFailure.because.unknown;
}

const CREDENTIAL_PATH = /(?:op:\/\/|1password|credential|api[_ -]?key|secret reference)/i;

/** Keep credential configuration paths in authorized run details, not the answer body. */
function failureMessage(failure: Failure, copy: Copy): string {
  if (failure.cause) return causeSentence(failure.cause, copy);
  return /(?:op:\/\/|1password|credential|api[_ -]?key|secret reference)/i.test(failure.message) &&
    failure.kind === "internal"
    ? copy.credentialUnavailable
    : failure.message;
}

/**
 * A failed run, by who can fix it: the user (reconnect), time (retry later),
 * or us (report). Severity is in the words, recovery is a button, never a dead end.
 */
export function FailureAlert({
  turnId,
  failure,
  agent,
  report = true,
  copy = defaultCopy,
}: {
  turnId: string;
  failure: Failure;
  /** The name people see the agent by, for the plain sentence. */
  agent?: string;
  /** Offer Report Issue. False when the host has nowhere to send a report. */
  report?: boolean;
} & WithCopy) {
  const lines = [failureMessage(failure, copy)];
  if (failure.retryAfterSeconds) lines.push(copy.retryIn(failure.retryAfterSeconds));
  const payload = { turnId, target: failure.kind };
  const actions =
    failure.kind === "auth_required"
      ? [{ label: copy.reconnect(failure.service ?? "App"), id: ActionId.reconnect }]
      : failure.kind === "forbidden"
        ? []
        : failure.kind === "internal"
          ? [
              { label: copy.retry, id: ActionId.retry, style: "primary" as const },
              { label: copy.report, id: ActionId.report },
            ]
          : [{ label: copy.retry, id: ActionId.retry, style: "primary" as const }];
  // Someone else may retry it: the reader is told why they are not offered it.
  const notOffered = isRetryable(failure) ? failure.retryNotOffered : undefined;
  const offered = actions.filter(
    (a) =>
      (a.id !== ActionId.retry || (isRetryable(failure) && !notOffered)) &&
      (a.id !== ActionId.report || report),
  );
  return (
    <>
      <Callout
        tone={failure.kind === "auth_required" || failure.kind === "forbidden" ? "warn" : "bad"}
        title={failureTitle(failure, copy, agent)}
        text={lines.join(" ")}
        details={
          failure.detail
            ? {
                text: failure.detail,
                show: copy.conversation.toolLine.showDetails,
                hide: copy.conversation.toolLine.hideDetails,
              }
            : undefined
        }
      />
      {/* Always the row, even with no button: a renderer leaves an empty row out, and a host may add its own controls to it. */}
      <Actions blockId={`failure:${turnId}`}>
        {offered.map((a) => (
          <Button
            key={a.id}
            label={a.label}
            action={{ id: a.id, payload }}
            style={"style" in a ? a.style : undefined}
          />
        ))}
      </Actions>
      {/* A failure said by its cause already says what to do next. */}
      {!isRetryable(failure) &&
        !failure.cause &&
        failure.kind !== "auth_required" &&
        copy.cantRetry && <Context items={[copy.cantRetry]} />}
      {notOffered && <Context items={[notOffered]} />}
    </>
  );
}

/** Commands and code the agent ran or produced. */
export function AttachmentView({ attachment }: { attachment: Attachment }) {
  if (attachment.type === "artifact") {
    const { type: _type, ...file } = attachment;
    return <File {...file} />;
  }
  if (attachment.type === "code") {
    return <Code text={attachment.code} language={attachment.language} title={attachment.path} />;
  }
  const { type: _type, id: _id, ...run } = attachment;
  return <Terminal {...run} />;
}

/** Whether a question still waits on a person: not yet answered, or asked about. */
function waitingOn(i: Interrupt): boolean {
  return i.type === "approval"
    ? i.decision.kind === "pending" || i.decision.kind === "asked"
    : i.answer.kind === "pending";
}

/** Plan title tracks where the run is, then ends as the outcome. */
export function planTitle(turn: Turn, copy: Copy = defaultCopy): string {
  switch (turn.status) {
    case "done":
      return turn.durationMs !== undefined
        ? copy.planDone(Math.round(turn.durationMs / 1000))
        : (turn.planTitle ?? copy.planWorking);
    case "failed":
      return copy.planError;
    case "stopped":
      return copy.planStopped;
    default:
      return turn.planTitle ?? copy.planWorking;
  }
}

/** Tasks as one plan when the run is plan-shaped, otherwise as a timeline of task cards. */
/** Inline decision controls for a gated task, so the tool row holds its own options. */
export function taskDecision(turn: Turn, interruptId: string | undefined, copy: Copy) {
  const approval = turn.interrupts.find(
    (i): i is ApprovalT => i.type === "approval" && i.id === interruptId,
  );
  if (!approval || approval.decision.kind !== "pending") return undefined;
  const payload = { turnId: turn.id, target: approval.id };
  // Approve All answers the calls it counts, as they were drawn: those still
  // waiting that a list shows whole, this one among them. A call that comes
  // later, or one with a long value, is approved on its own.
  const listed = turn.interrupts
    .filter(
      (i): i is ApprovalT =>
        i.type === "approval" && i.decision.kind === "pending" && shownInBatch(i, copy),
    )
    .map((i) => i.id);
  const menu = [
    ...(listed.length > 1 && listed.includes(approval.id)
      ? [
          {
            label: copy.approveAll(listed.length),
            action: {
              id: ActionId.approveAll,
              payload: { turnId: turn.id, target: `batch:${turn.id}`, selection: listed },
            },
          },
        ]
      : []),
    ...(approval.rememberable
      ? [{ label: copy.alwaysAllow(approval.tool), action: { id: ActionId.remember, payload } }]
      : []),
    { label: copy.ask, action: { id: ActionId.ask, payload } },
  ];
  return {
    approve: {
      label: approval.budget
        ? copy.budgetHold.grant(approval.budget.grant)
        : (approval.approveLabel ?? copy.approve),
      action: { id: ActionId.approve, payload },
      style: approval.destructive ? ("danger" as const) : ("primary" as const),
      confirm: approval.destructive ? copy.confirmDestructive : undefined,
    },
    decline: {
      label: approval.budget ? copy.budgetHold.stop : copy.decline,
      action: { id: ActionId.deny, payload },
    },
    menu,
  };
}

/** Approvals tied to a task get inline controls on the web; Slack can't, so it shows the card. */
function taskOwned(turn: Turn): Set<string> {
  return new Set(turn.tasks.map((t) => t.interruptId).filter((x): x is string => Boolean(x)));
}

export function TaskList({ turn, copy = defaultCopy }: { turn: Turn } & WithCopy) {
  // The web draws a delegated step as the agent itself; Slack task rows all look alike.
  const inWords = useSurface().surface === "slack";
  if (turn.tasks.length === 0) return null;
  const tasks = turn.tasks.map(({ subagent, interruptId, ...t }) => (
    <Task
      key={t.id}
      {...t}
      output={inWords && readAgentChange(t) ? undefined : t.output}
      sourceLabels={copy.citation}
      title={subagent && inWords ? copy.delegated(subagent.name, t.title) : t.title}
      decision={taskDecision(turn, interruptId, copy)}
      details={
        subagent
          ? [copy.subagent(subagent.name, subagent.steps, subagent.tokens), t.details]
              .filter(Boolean)
              .join(" ")
          : t.details
      }
    />
  ));
  return turn.planTitle ? <Plan title={planTitle(turn, copy)}>{tasks}</Plan> : tasks;
}

/** The most lines a run of steps takes in one Slack message; the rest are counted in the last. */
const MAX_TOOL_LINES = 8;

/** A run of tool calls as one line of words, with its counts and what needs saying after it. */
export function toolsLineText(
  tasks: readonly TaskT[],
  copy: Copy = defaultCopy,
  turnEdits?: ReturnType<typeof fileEdits>,
  recovered?: ReadonlySet<string>,
  /** The calls are a turn's that has ended: one it left unfinished is not running, and only counted. */
  ended = false,
): string {
  const line = toolsLine(tasks, copy, turnEdits, recovered, ended);
  const w = copy.conversation.toolLine;
  return [
    line.counts && line.file && !line.running ? `${line.text} ${line.counts}` : line.text,
    line.failed > 0 ? w.failed(line.failed) : "",
    line.retried > 0 ? w.retried(line.retried) : "",
    line.unfinishedNote ?? "",
    line.waiting ? w.waiting : "",
  ]
    .filter(Boolean)
    .join(" | ");
}

/**
 * A turn's steps where a surface has room for one line each. While the turn
 * is going: every run of tool calls between two parts of the answer as one
 * context line, in the order they came, so the last line says what is
 * happening now. Once it has ended: one line that counts the work by kind
 * (`workSummary`). Each call to another agent keeps its own row either way:
 * one the ended turn left unfinished is drawn as ended, with no result (a
 * task card has no state for it), while one that handed work over keeps its
 * own status, since its run goes on whatever became of its caller.
 * Slack draws this; the web opens each run in place.
 */
export function ToolLines({ turn, copy = defaultCopy }: { turn: Turn } & WithCopy) {
  const { segments, rest } = timeline(turn);
  const ended = turnSettled(turn.status);
  const edits = fileEdits(turn.tasks);
  // A write a turn that has ended left unfinished may not have been made.
  for (const t of turn.tasks) if (leftUnfinished(t, ended)) edits.delete(t.id);
  const recovered = recoveredCalls(turn.tasks);
  const all = [...segments, ...rest].filter(
    (s): s is Extract<Segment, { kind: "tools" | "call" }> =>
      s.kind === "tools" || s.kind === "call",
  );
  if (all.length === 0) return null;
  const own = turn.tasks.filter((t) => !t.subagent);
  // A turn that made one call says what it was pointed at; more are counted.
  const summary =
    ended && own.length > 0
      ? own.length === 1
        ? toolsLineText(own, copy, edits, recovered, true)
        : workSummary(turn.tasks, copy, edits, recovered, true)
      : undefined;
  const runs = ended ? all.filter((s) => s.kind === "call") : all;
  const shown = runs.length > MAX_TOOL_LINES ? runs.slice(0, MAX_TOOL_LINES - 1) : runs;
  const more = runs.slice(shown.length).flatMap((s) => (s.kind === "tools" ? s.tasks : [s.task]));
  return (
    <>
      {summary && <Context key="work" items={[summary]} />}
      {shown.map((s) =>
        s.kind === "call" ? (
          <TaskList
            key={s.key}
            turn={{ ...turn, planTitle: undefined, tasks: [endedCall(s.task, ended, copy)] }}
            copy={copy}
          />
        ) : (
          <Context key={s.key} items={[toolsLineText(s.tasks, copy, edits, recovered)]} />
        ),
      )}
      {more.length > 0 && (
        <Context key="more" items={[copy.conversation.toolLine.tool.many(more.length)]} />
      )}
    </>
  );
}

/** Replace `[[citation-id]]` markers with numbered inline links into the source list. */
export function linkCitations(text: string, citations: Citation[]): string {
  return text.replace(/\[\[([^\]]+)\]\]/g, (_m, id: string) => {
    const i = citations.findIndex((c) => c.id === id);
    if (i === -1) return "";
    const c = citations[i] as Citation;
    return c.url ? `[[${i + 1}]](${c.url})` : `[${i + 1}]`;
  });
}

const FENCE_LINE = /^ {0,3}(`{3,}|~{3,})(.*)$/;
/** A table's delimiter row, with or without pipes at its edges. */
const TABLE_DELIMITER = /^\s*\|?\s*:?-+:?\s*(\|\s*:?-+:?\s*)+\|?\s*$/;

/**
 * Room for markdown in one Slack message, as renderslack counts it
 * (`LIMITS.markdownTotal`): the arrow never makes an answer need another.
 */
const SLACK_MARKDOWN = 12_000;

/**
 * Whether markdown can end with a link on its last line, as Slack ends an
 * answer with the arrow to its conversation: not when it ends in code (a
 * fence, or a line indented as code), a table (with or without pipes at its
 * edges), a rule, a heading's underline or a link reference definition, where
 * a link would be swallowed or would change what is drawn.
 */
export function answerTakesLink(markdown: string): boolean {
  const lines = markdown.trimEnd().split("\n");
  const last = lines.at(-1) ?? "";
  if (!last.trim()) return false;
  let open: { ch: string; len: number } | null = null;
  for (const line of lines) {
    const m = FENCE_LINE.exec(line);
    if (!m) continue;
    const mark = m[1] as string;
    if (!open) open = { ch: mark[0] as string, len: mark.length };
    else if (mark[0] === open.ch && mark.length >= open.len && !(m[2] ?? "").trim()) open = null;
  }
  if (open || FENCE_LINE.test(last)) return false;
  if (/^( {4}|\t)/.test(last)) return false;
  // The last block is a table when any of its lines is a delimiter row.
  const block = lines.slice(lines.findLastIndex((l) => !l.trim()) + 1);
  if (block.some((l) => TABLE_DELIMITER.test(l)) || /^\s*\|.*\|\s*$/.test(last)) return false;
  // A setext underline (and a rule, which three or more dashes also are).
  if (/^ {0,3}(=+|-+)[ \t]*$/.test(last) && block.length > 1) return false;
  if (/^\s*([-*_])(\s*\1){2,}\s*$/.test(last)) return false;
  return !/^ {0,3}\[[^\]]+\]:\s*\S/.test(last);
}

/** The point of the turn in one line, for notifications and screen readers. */
export function summarizeTurn(turn: Turn, copy: Copy = defaultCopy, agent?: string): string {
  const pending = turn.interrupts.find((i) =>
    i.type === "approval" ? i.decision.kind === "pending" : i.answer.kind === "pending",
  );
  if (pending) {
    return pending.type === "approval"
      ? copy.approvalNeeded(pending.summary)
      : copy.inputNeeded(pending.question);
  }
  if (turn.status === "failed" && turn.failure) {
    return `${failureTitle(turn.failure, copy, agent?.trim() || turn.agent.name)}: ${failureMessage(turn.failure, copy)}`;
  }
  if (turn.status === "stopped") return copy.stopped;
  const submitted = submittedReviews(turn.tasks).at(-1);
  if (submitted) return submittedPoint(submitted, copy);
  const review = readLegacyReview(turn.text);
  if (review.kind === "review") {
    return copy.reviewReport.point(reviewCountLine(review.report, copy), review.report.summary);
  }
  const answer = turn.text.replace(/\[\[[^\]]+\]\]/g, "").trim();
  if (answer) return answer.length > 300 ? `${answer.slice(0, 299)}…` : answer;
  return planTitle(turn, copy);
}

/**
 * A full agent turn, in Slack's recommended order: progress, then the answer
 * (which stands on its own), then sources, decisions, notices, and finally
 * feedback and the footer.
 */
export function TurnView({
  turn,
  copy = defaultCopy,
  streamed = false,
  viewer,
  capabilities,
  hideTasks = false,
  linked = false,
  agentName,
}: {
  turn: Turn;
  /** The name people see the agent by, where it differs from its handle. */
  agentName?: string;
  /**
   * Slack: the streamed answer already ends with the arrow to the
   * conversation (`streamLink`), so the final blocks do not repeat it.
   */
  linked?: boolean;
  /** What the host can act on. Controls it can't act on are left out. */
  capabilities?: TurnCapabilities;
  /** A web message frame may group these same tasks above the answer. */
  hideTasks?: boolean;
  /** Who is looking, for approval gating. */
  viewer?: string;
  /**
   * The progress and answer were already streamed (Slack chat.appendStream), so
   * render only what belongs in the final chat.stopStream call.
   */
  streamed?: boolean;
} & WithCopy) {
  const final = turn.status === "done";
  // Settled interruptions are part of the transcript.
  const settled = turn.interrupts.filter((i) => !waitingOn(i));
  const offerAgent = capabilities?.approvalAgent === true;
  // One link: the session, where a person goes to see the run. The source's own page
  // stands in only when there is no session.
  const runUrl = turn.sessionUrl ?? turn.source?.url;
  const guidance = final && !!turn.text.trim() && turn.repositoryGuidance;
  const context =
    guidance && copy.repositoryGuidance(guidance.files, guidance.repository, guidance.ref);
  const disclaimer = turn.disclaimer ?? copy.disclaimer(turn.agent.name);
  const footer = disclaimer && turn.status !== "queued";
  // A guidance line links to the session. Other Slack answers use the arrow.
  const slack = useSurface().surface === "slack";
  const guidanceLink = slack && context && turn.sessionUrl;
  // Slack shows the answer as one text with its steps above it: words said
  // before a call and after it are kept apart as paragraphs, as a stream does.
  const words = slack ? paragraphsAtSteps(turn.text, turn.tasks) : turn.text;
  const arrow =
    slack && turn.sessionUrl && !guidanceLink
      ? `[${copy.conversationLink}](${turn.sessionUrl})`
      : "";
  const answerDrawn =
    !streamed &&
    !!turn.text.trim() &&
    turn.text.trim() !== turn.outcome?.summary.trim() &&
    readLegacyReview(turn.text, turn.status === "working" && !turn.detached).kind === "text";
  const answer = linkCitations(words, turn.citations).trimEnd();
  // Markdown the message holds before the answer (the outcome), counted toward Slack's room.
  const before = turn.outcome
    ? turn.outcome.summary.length +
      (turn.outcome.decisions ?? []).reduce((n, d) => n + d.length + 3, 0) +
      (turn.outcome.nextAction?.length ?? 0)
    : 0;
  const inAnswer =
    !!arrow &&
    (streamed
      ? linked
      : answerDrawn &&
        (turn.status === "done" || turn.status === "waiting") &&
        answerTakesLink(answer) &&
        // Where the arrow would push the answer into another message, the disclaimer has it.
        before + answer.length + arrow.length + 1 <= SLACK_MARKDOWN);
  const inFooter = !!arrow && !inAnswer && !!footer;
  const session = guidanceLink ? null : arrow ? (
    !inAnswer && !inFooter ? (
      <Context items={[arrow]} />
    ) : null
  ) : runUrl ? (
    <Context
      items={[turn.sessionUrl ? `[${copy.openConversation}](${runUrl})` : copy.runLink(runUrl)]}
    />
  ) : null;

  return (
    <>
      <Summary text={summarizeTurn(turn, copy, agentName)} />
      {/* Slack shows status as a reaction and the session status (see renderslack lifecycle). */}
      <Only surface="web">
        <Context items={[`**${turn.agent.name}**: ${copy.status[turn.status]}`]} />
      </Only>
      {turn.handoff && (
        <Context
          items={[
            [`→ ${copy.handoff(turn.handoff.to)}`, turn.handoff.reason].filter(Boolean).join(" "),
          ]}
        />
      )}
      {!streamed &&
        !hideTasks &&
        (turn.planTitle ? (
          <TaskList turn={turn} copy={copy} />
        ) : (
          <>
            <Only surface="web">
              <TaskList turn={turn} copy={copy} />
            </Only>
            <Only surface="slack">
              <ToolLines turn={turn} copy={copy} />
            </Only>
          </>
        ))}
      {settled.map((i) => (
        <InterruptCard key={i.id} turnId={turn.id} interrupt={i} viewer={viewer} copy={copy} />
      ))}
      {turn.outcome && (
        <>
          <Header text={copy.conversation.outcomeKind[turn.outcome.kind]} />
          <Markdown text={linkCitations(turn.outcome.summary, turn.citations)} />
          {!!turn.outcome.decisions?.length && (
            <>
              <Header text={copy.conversation.outcomeDecisions} />
              <Markdown
                text={turn.outcome.decisions.map((decision) => `- ${decision}`).join("\n")}
              />
            </>
          )}
          {turn.outcome.nextAction && (
            <>
              <Header text={copy.conversation.outcomeNext} />
              <Markdown text={turn.outcome.nextAction} />
            </>
          )}
        </>
      )}
      {/*
        A review the agent submitted with submit_review, as its card. A host
        that draws the tasks itself (hideTasks) draws the card with them.
      */}
      {!hideTasks &&
        submittedReviews(turn.tasks).map((review, i) => (
          // biome-ignore lint/suspicious/noArrayIndexKey: a turn's accepted reviews keep their order
          <SubmittedReviewCard key={i} turnId={turn.id} review={review} copy={copy} />
        ))}
      {/*
        Legacy: an answer in an old review format is never streamed as words
        (renderslack holds it back), so it is drawn here: as a card, or as the
        text it was if it did not parse.
      */}
      {(!streamed || readLegacyReview(turn.text, true).kind !== "text") &&
        turn.text &&
        turn.text.trim() !== turn.outcome?.summary.trim() && (
          <AnswerText
            turnId={turn.id}
            agent={turn.agent.name}
            text={turn.text}
            markdown={
              inAnswer && !streamed ? `${answer} ${arrow}` : linkCitations(words, turn.citations)
            }
            streaming={turn.status === "working" && !turn.detached}
            pullRequestHint={turn.source?.url}
            followUp={capabilities?.followUp !== false}
            copy={copy}
          />
        )}
      {slack && context && (
        <Context items={[turn.sessionUrl ? `[${context}](${turn.sessionUrl})` : context]} />
      )}
      {turn.attachments?.map((a) => (
        <AttachmentView key={a.id} attachment={a} />
      ))}
      {/* A command that failed is shown with its output; one that passed is a count in the steps. */}
      <Only surface="slack">
        <FailedCommands turn={turn} copy={copy} />
      </Only>
      {/* The web shows what a turn changed as its own card (`TurnChanges` in `@humagen/web`). */}
      {turnSettled(turn.status) && (
        <Only surface="slack">
          <ChangedFiles tasks={turn.tasks} copy={copy} />
        </Only>
      )}
      <Only surface="slack">
        <AgentChangeCards tasks={turn.tasks} />
      </Only>
      <OpenInterrupts turn={turn} viewer={viewer} offerAgent={offerAgent} copy={copy} />
      {turn.notices.map((n) => (
        <NoticeView key={n.id} notice={n} copy={copy} />
      ))}
      {turn.detached && (turn.status === "working" || turn.status === "queued") && (
        <Context items={[copy.stillWorking(turn.agent.name)]} />
      )}
      {turn.status === "failed" && turn.failure && (
        <FailureAlert
          turnId={turn.id}
          failure={turn.failure}
          agent={agentName?.trim() || turn.agent.name}
          report={capabilities?.report !== false}
          copy={copy}
        />
      )}
      {turn.status === "stopped" && <Text text={copy.stopped} />}
      {turn.status === "stopped" && turn.stop && <Context items={[copy.stopPhase[turn.stop]]} />}
      {turn.status === "stopped" && turn.stop === "confirmed" && (
        <Actions blockId={`resume:${turn.id}`}>
          <Button
            label={copy.resume}
            action={{ id: ActionId.resume, payload: { turnId: turn.id, target: turn.id } }}
          />
        </Actions>
      )}
      {final && capabilities?.codeChannel === true && (
        <Actions blockId={`code-channel:${turn.id}`}>
          <Button
            label={copy.continueInCodeChannel}
            action={{ id: ActionId.codeChannel, payload: { turnId: turn.id, target: turn.id } }}
          />
        </Actions>
      )}
      {final && capabilities?.feedback !== false && (
        <Feedback
          up={{ id: ActionId.feedback, payload: { turnId: turn.id, target: "up" } }}
          down={{ id: ActionId.feedback, payload: { turnId: turn.id, target: "down" } }}
          selected={turn.feedback}
          labels={{ up: copy.helpful, down: copy.notHelpful, rated: copy.rated }}
          prompt={copy.feedbackPrompt}
          blockId={`feedback:${turn.id}`}
        />
      )}
      {/*
        Every message ends the same way, whatever happened in it: the references, then the
        one link to the run, then the disclaimer. Nothing sits between them and nothing
        comes after, so cards, notices and feedback all go above. On Slack the link is the
        arrow at the end of the answer or of the disclaimer, and a line only with neither.
      */}
      {turn.citations.length > 0 && (
        <Sources items={turn.citations} labels={copy.citation} scope={turn.id} />
      )}
      {session}
      {footer && <Context items={[inFooter ? `${disclaimer} ${arrow}` : disclaimer]} />}
    </>
  );
}

/**
 * What a person asked, in their own words. The web draws it as their chat
 * bubble; on Slack it is the message a turn's thread hangs from (post it,
 * then answer in its thread). `by` is a name, or on Slack a mention (`<@U123>`).
 */
export function RequestView({ by, text }: { by: string; text: string }) {
  return <Request by={by} text={text} />;
}

/**
 * A directory of agents with their handles and descriptions.
 */
export function AgentList({
  agents,
  copy = defaultCopy,
}: { agents: { name: string; description?: string }[] } & WithCopy) {
  if (agents.length === 0) {
    return (
      <>
        <Summary text={copy.agentList.empty} />
        <Text text={copy.agentList.empty} />
      </>
    );
  }
  return (
    <>
      <Summary text={copy.agentList.title} />
      <Text text={`**${copy.agentList.title}**`} />
      {agents.map((a) => (
        <Row
          key={a.name}
          text={`\`${copy.agentList.handle(a.name)}\``}
          detail={a.description || copy.agentList.noDescription}
        />
      ))}
      <Context items={[copy.agentList.hint]} />
    </>
  );
}

/**
 * Raise a limit to an amount the reader types, in the meter's unit. Sends
 * `ActionId.raiseBudget` (the `action` given) with the new limit as `option`.
 * The web draws a number field; Slack a button whose click opens `amountModal`.
 */
export function RaiseLimit({
  unit,
  limit,
  max,
  action,
  copy = defaultCopy,
}: {
  /** The meter's unit: "usd" for money, otherwise what is counted ("runs"). */
  unit: string;
  /** The limit in force. The new one must be more. */
  limit: number;
  /** The most it may be raised to. */
  max?: number;
  /** Usually `partAction(message, part, ActionId.raiseBudget)`. */
  action: ActionRef;
} & WithCopy) {
  return (
    <Amount
      label={copy.newLimit}
      unit={unit}
      above={limit}
      {...(max !== undefined ? { max } : {})}
      hint={copy.moreThan(formatAmount(limit, unit))}
      submit={{ label: copy.raiseLimit, action }}
    />
  );
}

/**
 * Conversation-level notices for surfaces without a status line (Slack).
 * The web shows the same state continuously in its status line instead.
 */
export function SessionNotices({
  session,
  copy = defaultCopy,
}: { session: SessionState } & WithCopy) {
  const c = session.context ? contextPressure(session.context) : null;
  const b = session.budget ? budgetPressure(session.budget) : null;
  const compaction = session.compaction;
  return (
    <>
      {compaction?.kind === "compacting" && <Context items={[copy.compacting]} />}
      {compaction?.kind === "compacted" && (
        <Context
          items={[
            [copy.compacted(formatTokens(compaction.savedTokens)), compaction.summary]
              .filter(Boolean)
              .join(" "),
          ]}
        />
      )}
      {compaction?.kind === "failed" && (
        <Callout
          tone="warn"
          title={copy.compactFailed(compaction.reason)}
          text={c ? copy.contextNearlyFull(Math.round(c.ratio * 100)) : ""}
        />
      )}
      {c &&
        c.pressure !== "ok" &&
        compaction?.kind !== "compacting" &&
        compaction?.kind !== "failed" && (
          <Callout
            tone={c.pressure === "critical" ? "bad" : "warn"}
            title={copy.contextNearlyFull(Math.round(c.ratio * 100))}
            text="Older messages will be summarized to make room."
          />
        )}
      {c && c.pressure !== "ok" && (
        <Actions blockId="session:context">
          <Button
            label={copy.compactNow}
            action={{ id: ActionId.compact, payload: { turnId: "session", target: "compact" } }}
          />
          <Button
            label={copy.startFresh}
            action={{ id: ActionId.retry, payload: { turnId: "session", target: "fresh" } }}
          />
        </Actions>
      )}
      {b?.blocked && session.budget && (
        <Callout
          tone="warn"
          title={
            session.budget.spentUsd >= session.budget.limitUsd
              ? "Spend cap reached"
              : "Next turn would pass the spend cap"
          }
          text={`$${session.budget.spentUsd.toFixed(2)} of $${session.budget.limitUsd.toFixed(2)} this ${session.budget.period}.`}
        />
      )}
    </>
  );
}

/** A dependency incident, stated in words, updated in place as it develops. */
export function SystemAlertView({ alert, copy = defaultCopy }: { alert: SystemAlert } & WithCopy) {
  const status = copy.serviceStatus[alert.status];
  const meta = [
    copy.started(timeToken(alert.startedAt)),
    alert.updatedAt !== alert.startedAt ? copy.updated(timeToken(alert.updatedAt)) : null,
    alert.url ? `[${copy.statusPage}](${alert.url})` : null,
  ].filter((x): x is string => x !== null);
  if (alert.status === "resolved" || alert.status === "operational") {
    return <Context items={[`**${alert.service}**: ${status}. ${alert.title}`, ...meta]} />;
  }
  const body = [alert.body, alert.affects?.length ? copy.affects(alert.affects.join(", ")) : null]
    .filter(Boolean)
    .join(" ");
  return (
    <>
      <Summary text={`${alert.service} ${status.toLowerCase()}: ${alert.title}`} />
      <Callout
        tone={SERVICE_TONE[alert.status]}
        title={`${alert.service} ${status.toLowerCase()}: ${alert.title}`}
        text={body}
      />
      <Context items={meta} />
    </>
  );
}

function itemActions(item: InboxItem, copy: Copy) {
  const payload = { turnId: item.source.turnId ?? "inbox", target: item.id };
  return (
    <Actions blockId={`inbox:${item.id}`}>
      {item.source.url && <Button label={copy.openConversation} url={item.source.url} />}
      <Menu
        label={copy.moreOptions}
        items={[
          { label: copy.snooze, action: { id: ActionId.snooze, payload } },
          { label: copy.dismiss, action: { id: ActionId.dismiss, payload } },
        ]}
      />
    </Actions>
  );
}

/**
 * Everything waiting on a person, across conversations. Slack publishes it as
 * the App Home tab (placement "home"); the web wraps it in an inbox panel.
 * Decisions resolve the item in place; the next refresh moves it to Done.
 */
export function InboxView({
  items,
  viewer,
  copy = defaultCopy,
}: { items: InboxItem[]; viewer?: string } & WithCopy) {
  const open = items.filter((i) => i.state === "open");
  const decisions = open.filter((i) => i.kind === "approval" || i.kind === "clarification");
  const alerts = open.filter((i) => i.kind === "alert");
  const failures = open.filter((i) => i.kind === "failure");
  const resolved = items.filter((i) => i.state !== "open").slice(0, 10);
  const from = (i: InboxItem) => <Context items={[copy.from(i.source.label)]} />;
  return (
    <>
      <Summary text={`${copy.inbox}: ${copy.inboxCount(decisions.length + failures.length)}`} />
      <Header text={copy.inbox} />
      <Context items={[copy.inboxCount(decisions.length + failures.length)]} />
      {alerts.length > 0 && (
        <>
          <Header text={copy.alerts} />
          {alerts.map((i) =>
            i.kind === "alert" ? <SystemAlertView key={i.id} alert={i.alert} copy={copy} /> : null,
          )}
        </>
      )}
      {decisions.length > 0 && (
        <>
          <Header text={copy.needsYou} />
          {decisions.map((i) => (
            <InboxEntry key={i.id} item={i} viewer={viewer} copy={copy} from={from(i)} />
          ))}
        </>
      )}
      {failures.length > 0 && (
        <>
          <Header text={copy.failures} />
          {failures.map((i) => (
            <InboxEntry key={i.id} item={i} viewer={viewer} copy={copy} from={from(i)} />
          ))}
        </>
      )}
      {resolved.length > 0 && (
        <>
          <Divider />
          <Context
            items={[
              `**${copy.resolved}**`,
              ...resolved.map((i) => `${inboxTitle(i)}: ${i.source.label}`),
            ]}
          />
        </>
      )}
    </>
  );
}

function inboxTitle(i: InboxItem): string {
  switch (i.kind) {
    case "approval":
      return i.approval.summary;
    case "clarification":
      return i.clarification.question;
    case "failure":
      return i.failure.message;
    case "alert":
      return `${i.alert.service}: ${i.alert.title}`;
  }
}

function InboxEntry({
  item,
  viewer,
  copy,
  from,
}: {
  item: InboxItem;
  viewer?: string;
  copy: Copy;
  from: ReactNode;
}) {
  const turnId = item.source.turnId ?? "inbox";
  return (
    <>
      {item.kind === "approval" && (
        <ApprovalCard turnId={turnId} approval={item.approval} viewer={viewer} copy={copy} />
      )}
      {item.kind === "clarification" && (
        <ClarificationCard turnId={turnId} clarification={item.clarification} copy={copy} />
      )}
      {item.kind === "failure" && (
        <FailureAlert turnId={turnId} failure={item.failure} copy={copy} />
      )}
      {from}
      {itemActions(item, copy)}
    </>
  );
}
