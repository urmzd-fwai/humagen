import { defaultCopy } from "@humagen/components";
import { ArchiveIcon, PinIcon, ProjectIcon, TrashIcon } from "@humagen/renderweb";
import { Modal } from "@humagen/web";
import { useRef, useState } from "react";
import type { ProjectView } from "./api.ts";
import { ProjectChoices } from "./ProjectPicker.tsx";
import { StopMark } from "./sessionStops.tsx";
import { button, MoreMenu, Problem, textAction } from "./ui.tsx";

const words = defaultCopy.sessionSelection;
type Action = "archive" | "restore" | "pin" | "move" | "delete" | "stop";

export type BulkSessionAction = (
  action: Action,
  id: string,
  destination?: string,
) => Promise<unknown>;

/** The selection count and the same session actions on either list. */
export function SessionBulkControls({
  visible,
  picked,
  all,
  projects,
  canWrite,
  canPin,
  onAll,
  onClear,
  onComplete,
  onBusy,
  act,
  live,
}: {
  visible: boolean;
  picked: string[];
  all: boolean;
  projects: ProjectView[];
  canWrite: boolean;
  canPin: boolean;
  onAll: () => void;
  onClear: () => void;
  onComplete: (ids: string[]) => void;
  onBusy: (busy: boolean) => void;
  act: BulkSessionAction;
  /**
   * Which sessions still have work going. Given, with `canWrite`, the menu
   * offers Stop for the picked ones that do; each row says Stopping itself.
   */
  live?: (id: string) => boolean;
}) {
  const [busy, setBusy] = useState(false);
  const inFlight = useRef(false);
  const [prompt, setPrompt] = useState<{ action: "move" | "delete"; ids: string[] }>();
  const [notice, setNotice] = useState<string>();
  const [problem, setProblem] = useState<string>();
  const [undo, setUndo] = useState<string[]>([]);
  const run = async (action: Action, ids = picked, destination?: string) => {
    if (inFlight.current || ids.length === 0) return;
    inFlight.current = true;
    setBusy(true);
    onBusy(true);
    setPrompt(undefined);
    setNotice(undefined);
    setProblem(undefined);
    setUndo([]);
    const succeeded: string[] = [];
    const failed: string[] = [];
    let reason = "";
    for (const id of ids) {
      try {
        await act(action, id, destination);
        succeeded.push(id);
      } catch (error) {
        failed.push(id);
        if (!reason && error instanceof Error) reason = error.message;
      }
    }
    if (action !== "restore") onComplete(succeeded);
    if (action === "archive") setUndo(succeeded);
    if (action === "restore") setUndo(failed);
    if (succeeded.length) setNotice(words.result[action](succeeded.length));
    if (failed.length) setProblem(words.failed(failed.length, reason));
    inFlight.current = false;
    setBusy(false);
    onBusy(false);
  };
  const count = picked.length;
  const going = live && canWrite ? picked.filter(live) : [];
  const buttonClass = `${button} min-h-11 gap-1.5`;
  return (
    <>
      {visible && (
        <div
          role="toolbar"
          aria-label={words.actions}
          aria-busy={busy}
          className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1 rounded-aui border border-aui-border bg-aui-bg px-2 py-1"
        >
          <span className="block grow whitespace-nowrap text-aui-xs font-medium tabular-nums">
            {busy ? words.updating : words.selected(count)}
          </span>
          <button type="button" className={buttonClass} disabled={busy} onClick={onAll}>
            {all ? words.deselect : words.selectLoaded}
          </button>
          <button
            type="button"
            className={buttonClass}
            disabled={busy || !count}
            onClick={() => void run("archive")}
          >
            <ArchiveIcon size={14} /> {words.archive}
          </button>
          {(canPin || canWrite) && (
            <MoreMenu
              label={words.more}
              items={[
                ...(going.length
                  ? [
                      {
                        label: words.stop(going.length),
                        disabled: busy,
                        icon: <StopMark />,
                        onSelect: () => void run("stop", going),
                      },
                    ]
                  : []),
                ...(canPin
                  ? [
                      {
                        label: words.pin(count),
                        disabled: busy || !count,
                        icon: <PinIcon size={14} />,
                        onSelect: () => void run("pin"),
                      },
                    ]
                  : []),
                ...(canWrite && projects.length
                  ? [
                      {
                        label: words.move(count),
                        disabled: busy || !count,
                        icon: <ProjectIcon size={14} />,
                        onSelect: () => setPrompt({ action: "move", ids: picked }),
                      },
                    ]
                  : []),
                ...(canWrite
                  ? [
                      {
                        label: words.remove(count),
                        disabled: busy || !count,
                        icon: <TrashIcon size={14} />,
                        destructive: true,
                        onSelect: () => setPrompt({ action: "delete", ids: picked }),
                      },
                    ]
                  : []),
              ]}
            />
          )}
          <button
            type="button"
            className={`${textAction} min-h-11`}
            disabled={busy}
            onClick={onClear}
          >
            {words.done}
          </button>
        </div>
      )}
      {notice && (
        <output className="flex flex-wrap items-center gap-x-2 text-aui-xs text-aui-muted">
          {notice}
          {undo.length > 0 && (
            <button
              type="button"
              className={`${textAction} min-h-11`}
              disabled={busy}
              onClick={() => void run("restore", undo)}
            >
              {words.undo}
            </button>
          )}
        </output>
      )}
      <Problem message={problem ?? null} />
      {prompt?.action === "move" && (
        <Modal title={words.move(prompt.ids.length)} onClose={() => setPrompt(undefined)}>
          <div className="p-4">
            <ProjectChoices
              projects={projects}
              value={null}
              canCreate={false}
              onCreated={() => {}}
              close={() => setPrompt(undefined)}
              onChange={(project) => void run("move", prompt.ids, project)}
            />
          </div>
        </Modal>
      )}
      {prompt?.action === "delete" && (
        <Modal title={words.remove(prompt.ids.length)} onClose={() => setPrompt(undefined)}>
          <div className="flex flex-col gap-4 p-5">
            <p className="text-aui-sm">{words.deletionApproval}</p>
            <div className="flex flex-wrap justify-end gap-2">
              <button type="button" className={buttonClass} onClick={() => setPrompt(undefined)}>
                {words.cancel}
              </button>
              <button
                type="button"
                className={`${buttonClass} text-aui-bad`}
                onClick={() => void run("delete", prompt.ids)}
              >
                {words.confirmDelete}
              </button>
            </div>
          </div>
        </Modal>
      )}
    </>
  );
}
