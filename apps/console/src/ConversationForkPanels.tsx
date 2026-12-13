import { defaultCopy } from "@humagen/components";
import { Inspector, Presence } from "@humagen/web";
import { useEffect, useState } from "react";
import type { Run } from "./adapter.ts";
import { api, type Thread } from "./api.ts";
import { BringBackResult, ForkConversation } from "./ForkConversation.tsx";
import { SideThreadSheet } from "./SideThread.tsx";
import { Problem } from "./ui.tsx";

export interface ConversationForkActions {
  point?: string;
  bringBack?: string;
  onFork?: (point: string) => void;
  /** Whether the Side Thread sheet is open, and how to open it. */
  side?: boolean;
  onSide?: () => void;
  onBringBack?: (run: string) => void;
  onClose?: () => void;
  onOpenThread?: (id: string) => void;
}
/** Route-selected review panels. A loaded result must belong to this thread. */
export function ConversationForkPanels({
  thread,
  runs,
  actions,
}: {
  thread: Thread;
  runs: Run[];
  actions?: ConversationForkActions;
}) {
  const [selected, setSelected] = useState<Run>();
  const [failed, setFailed] = useState(false);
  const runID = actions?.bringBack;
  useEffect(() => {
    let live = true;
    setSelected(undefined);
    setFailed(false);
    if (!runID) return;
    const found = runs.find((run) => run.id === runID);
    Promise.resolve(found ?? api.run(runID))
      .then((run) => {
        if (!live) return;
        if (run.thread !== thread.id || run.status !== "completed") {
          setFailed(true);
          return;
        }
        setSelected(run);
      })
      .catch(() => {
        if (live) setFailed(true);
      });
    return () => {
      live = false;
    };
  }, [runID, thread.id, runs]);
  if (!actions || thread.read_only) return null;
  return (
    <>
      <Presence when={!!actions.side && !!thread.session && !thread.session.side}>
        {(leaving) => (
          <SideThreadSheet
            open={!leaving}
            thread={thread}
            onClose={() => actions.onClose?.()}
            onOpened={(id) => actions.onOpenThread?.(id)}
          />
        )}
      </Presence>
      <Presence when={!!actions.point}>
        {(leaving) => (
          <ForkConversation
            open={!leaving}
            thread={thread}
            through={actions.point ?? ""}
            onClose={() => actions.onClose?.()}
            onForked={(next) => actions.onOpenThread?.(next.id)}
            onBringBack={
              thread.fork &&
              actions.onBringBack &&
              runs.some((run) => run.id === actions.point && run.status === "completed")
                ? () => actions.onBringBack?.(actions.point!)
                : undefined
            }
          />
        )}
      </Presence>
      <Presence when={!!runID && !!thread.fork}>
        {(leaving) =>
          selected ? (
            <BringBackResult
              open={!leaving}
              thread={thread}
              run={selected.id}
              text={selected.answer ?? ""}
              onClose={() => actions.onClose?.()}
              onPosted={() => actions.onOpenThread?.(thread.fork!.source_thread)}
            />
          ) : (
            <Inspector
              open={!leaving}
              title={
                thread.session?.side
                  ? defaultCopy.sideThread.postBack
                  : defaultCopy.forking.bringBack
              }
              onClose={() => actions.onClose?.()}
            >
              {failed ? (
                <Problem message={defaultCopy.forking.bringFailed} />
              ) : (
                <p className="text-aui-sm text-aui-muted">{defaultCopy.forking.loading}</p>
              )}
            </Inspector>
          )
        }
      </Presence>
    </>
  );
}
