import { defaultCopy } from "@humagen/components";
import { ChevronRightIcon, ExternalLinkIcon } from "@humagen/renderweb";
import { useEffect, useMemo, useRef } from "react";
import { type BrowserStep, browserNow, browserSteps, callsOfResponses } from "./browserSteps.ts";
import { button } from "./ui.tsx";
import type { WorkbenchTabProps } from "./workbench.ts";

const words = defaultCopy.workbenchBrowser;
const quiet = "text-aui-base text-aui-muted";
const heading = "font-medium text-aui-base text-aui-fg";

// A connector transcript is evidence of agent work. Never attach a
// participant's computer or replay a captured address from this view.
export function WorkbenchBrowser({
  responses,
  selection,
  onSelection,
  canPost,
  isSession,
  openTab,
}: WorkbenchTabProps) {
  const steps = useMemo(() => browserSteps(callsOfResponses(responses ?? [])), [responses]);
  return (
    <div className="aui-scroll flex min-h-0 flex-col gap-4 overflow-y-auto p-5">
      {canPost && isSession && (
        <button type="button" className={button} onClick={() => openTab("computers")}>
          {defaultCopy.workbench.tab.computers}
        </button>
      )}
      {steps.length ? (
        <>
          <PageLine {...browserNow(steps)} />
          <Steps steps={steps} selection={selection} onSelection={onSelection} />
        </>
      ) : (
        <p>{words.none}</p>
      )}
    </div>
  );
}

function PageLine({ title, url, provider }: { title?: string; url?: string; provider?: string }) {
  if (!title && !url && !provider) return null;
  return (
    <div className="flex min-w-0 flex-col">
      <h3 className={`${heading} truncate`}>{title || url || words.untitled}</h3>
      <p className={`${quiet} flex min-w-0 flex-wrap items-center gap-x-2`}>
        {url && /^https?:\/\//.test(url) ? (
          <a
            href={url}
            target="_blank"
            rel="noreferrer"
            className="inline-flex min-w-0 items-center gap-1 underline-offset-2 hover:text-aui-fg hover:underline focus-visible:outline-2 focus-visible:outline-aui-accent"
          >
            <span className="min-w-0 truncate">{url}</span>
            <ExternalLinkIcon size={14} />
          </a>
        ) : (
          url && <span className="min-w-0 truncate">{url}</span>
        )}
        {provider && <span className="shrink-0">{words.card.on(provider)}</span>}
      </p>
    </div>
  );
}
function Steps({
  steps,
  selection,
  onSelection,
}: {
  steps: BrowserStep[];
  selection?: string;
  onSelection: (ref?: string) => void;
}) {
  const found = steps.findIndex((s) => s.id === selection);
  const at = found < 0 ? steps.length - 1 : found;
  const open = useRef<HTMLLIElement>(null);
  useEffect(() => {
    if (found >= 0) open.current?.scrollIntoView?.({ block: "nearest" });
  }, [found]);
  const move = (to: number) => onSelection(steps[to]?.id);
  const arrow =
    "inline-flex size-9 items-center justify-center rounded-aui text-aui-muted hover:bg-aui-hover hover:text-aui-fg focus-visible:outline-2 focus-visible:outline-aui-accent disabled:opacity-40 pointer-coarse:size-11";
  return (
    <section
      aria-label={words.steps}
      className="flex min-w-0 flex-col gap-2"
      data-testid="browser-steps"
    >
      <div className="flex min-w-0 items-center justify-between gap-3">
        <h3 className={heading}>{words.steps}</h3>
        <div className="flex shrink-0 items-center gap-1">
          <span className={`${quiet} tabular-nums`}>{words.stepOf(at + 1, steps.length)}</span>
          <button
            type="button"
            aria-label={words.earlier}
            title={words.earlier}
            disabled={at <= 0}
            onClick={() => move(at - 1)}
            className={arrow}
          >
            <span className="inline-flex rotate-180">
              <ChevronRightIcon size={16} />
            </span>
          </button>
          <button
            type="button"
            aria-label={words.later}
            title={words.later}
            disabled={at >= steps.length - 1}
            onClick={() => move(at + 1)}
            className={arrow}
          >
            <ChevronRightIcon size={16} />
          </button>
        </div>
      </div>
      <ol className="flex min-w-0 flex-col divide-y divide-[var(--humagen-rule)] border-[var(--humagen-rule)] border-y">
        {steps.map((step, i) => {
          const current = i === at;
          return (
            <li
              key={step.id}
              ref={current ? open : undefined}
              data-step={step.id}
              className="min-w-0"
            >
              <button
                type="button"
                aria-current={current ? "step" : undefined}
                onClick={() => onSelection(step.id)}
                className="flex min-h-11 w-full min-w-0 items-start gap-3 px-1 py-2 text-left hover:bg-aui-hover focus-visible:outline-2 focus-visible:outline-aui-accent aria-[current=step]:bg-aui-hover"
              >
                <span className={`${quiet} w-6 shrink-0 text-right tabular-nums`}>{i + 1}</span>
                <span className="flex min-w-0 flex-1 flex-col">
                  <span className="min-w-0 break-words text-aui-base text-aui-fg">
                    {step.label}
                  </span>
                  {(step.title || step.url) && (
                    <span className={`${quiet} min-w-0 truncate`}>{step.title || step.url}</span>
                  )}
                </span>
                {(step.failed || step.running) && (
                  <span className="flex shrink-0 items-center gap-1.5 text-aui-base text-aui-fg">
                    <span
                      aria-hidden
                      className={`size-2 rounded-full ${step.failed ? "bg-aui-bad" : "bg-aui-info"}`}
                    />
                    {step.failed ? words.failed : words.running}
                  </span>
                )}
              </button>
              {current && (step.url || step.error) && (
                <div
                  className="flex min-w-0 flex-col items-start gap-2 pb-3 pl-10"
                  data-testid="browser-step-open"
                >
                  {step.error && (
                    <p className="min-w-0 break-words text-aui-base text-aui-fg">{step.error}</p>
                  )}
                  {step.url && (
                    <p className={`${quiet} min-w-0 max-w-full break-all`}>{step.url}</p>
                  )}
                </div>
              )}
            </li>
          );
        })}
      </ol>
    </section>
  );
}
