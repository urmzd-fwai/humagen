import { defaultCopy } from "@humagen/components";
import { NativeSelect, NativeSelectOption } from "@humagen/renderweb/ui/native-select";
import { Inspector } from "@humagen/web";
import { type FormEvent, useEffect, useState } from "react";
import { api, call, coworking, type Thread } from "./api.ts";
import { button, field, Label, Problem, primary } from "./ui.tsx";

const words = defaultCopy.sideThread;

/** Whether a conversation offers a side thread: a session others read, which is not one itself. */
export function offersSideThread(thread: Thread, me: string): boolean {
  if (!thread.session || thread.session.side || thread.read_only) return false;
  const others = thread.participants.some((p) => p.kind === "person" && p.name !== me);
  return thread.visibility === "shared" || others;
}

/**
 * Opens a private side thread from a session: the person picks one agent and
 * writes the first message. The host navigates to the new session.
 */
export function SideThreadSheet({
  thread,
  open = true,
  onClose,
  onOpened,
}: {
  thread: Thread;
  open?: boolean;
  onClose: () => void;
  onOpened: (id: string) => void;
}) {
  const own = thread.session?.agent ?? "";
  const [agents, setAgents] = useState<string[] | null>(null);
  const [agent, setAgent] = useState(own);
  const [text, setText] = useState("");
  const [saving, setSaving] = useState(false);
  const [problem, setProblem] = useState<string | null>(null);
  useEffect(() => {
    let live = true;
    Promise.all([coworking.available(thread.project), api.agentList()])
      .then(([result, visible]) => {
        if (!live) return;
        const names = visible.agents
          .map((a) => a.spec.name)
          .filter(
            (name) =>
              result.available.names.includes(name) ||
              (result.available.all && (!visible.homes?.[name] || visible.homes[name] === "~")),
          );
        setAgents(own && !names.includes(own) ? [own, ...names] : names);
      })
      .catch(() => {
        if (live) setAgents(own ? [own] : []);
      });
    return () => {
      live = false;
    };
  }, [thread.project, own]);
  const submit = (event: FormEvent) => {
    event.preventDefault();
    setSaving(true);
    setProblem(null);
    call<{ id: string }>("POST", `/api/v1/sessions/${encodeURIComponent(thread.id)}/side`, {
      text,
      ...(agent && agent !== own ? { agent } : {}),
    })
      .then((opened) => onOpened(opened.id))
      .catch((error: unknown) => setProblem(error instanceof Error ? error.message : words.failed))
      .finally(() => setSaving(false));
  };
  return (
    <Inspector open={open} title={words.title} onClose={onClose}>
      <form onSubmit={submit} className="flex min-w-0 flex-col gap-5" data-side-thread-form>
        <p className="text-aui-sm text-aui-muted">{words.hint}</p>
        <Label text={words.agent}>
          <NativeSelect
            value={agent}
            disabled={agents === null}
            onChange={(event) => setAgent(event.target.value)}
          >
            {(agents ?? [own]).map((name) => (
              <NativeSelectOption key={name} value={name}>
                {name}
              </NativeSelectOption>
            ))}
          </NativeSelect>
        </Label>
        <Label text={words.message}>
          <textarea
            className={`${field} min-h-32`}
            value={text}
            maxLength={8000}
            onChange={(event) => setText(event.target.value)}
          />
        </Label>
        <Problem message={problem} />
        <div className="flex flex-wrap gap-2">
          <button type="submit" className={primary} disabled={saving || !text.trim()}>
            {words.start}
          </button>
          <button type="button" className={button} onClick={onClose}>
            {defaultCopy.forking.cancel}
          </button>
        </div>
      </form>
    </Inspector>
  );
}
