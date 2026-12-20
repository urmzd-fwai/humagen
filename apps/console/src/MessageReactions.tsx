import { defaultCopy } from "@humagen/components";
import { ForkIcon, SmilePlusIcon } from "@humagen/renderweb";
import { messageActionButton } from "@humagen/web";
import { useCallback, useEffect, useRef, useState } from "react";
import type { MessageReaction } from "../../../packages/client/src/generated/types.ts";
import { call } from "./api.ts";
import { agentShown } from "./branding.ts";
import { Popover, Problem } from "./ui.tsx";

const words = defaultCopy.reactions;
const emojis = [
  ["👍", words.like],
  ["👀", words.seen],
  ["🎉", words.celebrate],
  ["❤️", words.love],
  ["✅", words.confirmed],
  ["🚩", words.flag],
] as const;

const reactionPath = (thread: string) => `/api/v1/sessions/${encodeURIComponent(thread)}/reactions`;
function readReactions(thread: string, turns: string[]) {
  const query = new URLSearchParams();
  for (const turn of turns) query.append("turn", turn);
  return call<Record<string, MessageReaction[]>>("GET", `${reactionPath(thread)}?${query}`);
}

export function useMessageReactions(thread: string, targets: string[]) {
  const key = targets.filter(Boolean).slice(-100).join(",");
  const [state, setState] = useState<{
    thread: string;
    items: Record<string, MessageReaction[]>;
  }>();
  const [revision, refresh] = useState(0);
  const writes = useRef(0);
  useEffect(() => {
    if (!thread || !key) return;
    let live = true;
    let reading = false;
    const read = () => {
      if (reading || document.hidden) return;
      reading = true;
      const version = writes.current;
      readReactions(thread, key.split(","))
        .then((items) => {
          if (live && version === writes.current) setState({ thread, items });
        })
        .catch(() => {})
        .finally(() => {
          reading = false;
        });
    };
    read();
    const interval = window.setInterval(read, 6000);
    document.addEventListener("visibilitychange", read);
    return () => {
      live = false;
      window.clearInterval(interval);
      document.removeEventListener("visibilitychange", read);
    };
  }, [thread, key, revision]);
  const change = useCallback(
    async (id: string, emoji: string, present: boolean) => {
      await call<void>("PUT", reactionPath(thread), { turn: id, emoji, present });
      writes.current += 1;
      setState((value) => {
        const items = value?.thread === thread ? value.items : {};
        const others = (items[id] ?? []).filter(
          (reaction) => !reaction.mine || reaction.emoji !== emoji,
        );
        const mine: MessageReaction = { emoji, by: "", kind: "person", mine: true };
        return { thread, items: { ...items, [id]: present ? [...others, mine] : others } };
      });
      refresh((n) => n + 1);
    },
    [thread],
  );
  return { items: state?.thread === thread ? state.items : {}, change };
}

export function MessageReactions({
  id,
  items = [],
  canReact,
  onChange,
  onFork,
  forkLabel = defaultCopy.forking.fromHere,
}: {
  id: string;
  items?: MessageReaction[];
  canReact: boolean;
  onChange: (id: string, emoji: string, present: boolean) => Promise<void>;
  onFork?: () => void;
  forkLabel?: string;
}) {
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");
  const set = async (emoji: string, close?: () => void) => {
    if (pending || !canReact) return;
    setPending(true);
    setError("");
    try {
      const present = !items.some((reaction) => reaction.emoji === emoji && reaction.mine);
      await onChange(id, emoji, present);
      close?.();
    } catch {
      setError(words.failed);
    } finally {
      setPending(false);
    }
  };
  return (
    <>
      {emojis.map(([emoji, name]) => {
        const group = items.filter((reaction) => reaction.emoji === emoji);
        if (!group.length) return null;
        const mine = group.some((reaction) => reaction.mine);
        const by = group
          .map((reaction) =>
            reaction.mine
              ? "You"
              : reaction.kind === "agent"
                ? agentShown(reaction.by)
                : reaction.by,
          )
          .join(", ");
        const label = `${name}, ${group.length}, ${by}`;
        const content = (
          <>
            <span aria-hidden>{emoji}</span>
            <span aria-hidden>{group.length}</span>
          </>
        );
        const className =
          "inline-flex min-h-7 items-center gap-1 rounded-full border border-aui-border px-2 text-aui-xs text-aui-muted pointer-coarse:min-h-9";
        return canReact ? (
          <button
            key={emoji}
            type="button"
            aria-label={label}
            aria-pressed={mine}
            title={by}
            disabled={pending}
            onClick={() => void set(emoji)}
            className={`${className} hover:bg-aui-hover aria-pressed:bg-aui-hover`}
          >
            {content}
          </button>
        ) : (
          <span key={emoji} role="img" aria-label={label} title={by} className={className}>
            {content}
          </span>
        );
      })}
      {canReact && (
        <Popover
          label={words.add}
          tooltip={words.add}
          tooltipSide="top"
          button={<SmilePlusIcon size={16} />}
          className={messageActionButton}
          onOpen={() => setError("")}
          narrow
          up
        >
          {(close) => (
            <div className="flex flex-wrap items-center justify-center gap-0.5">
              {emojis.map(([emoji, name], index) => (
                <button
                  key={emoji}
                  type="button"
                  aria-label={name}
                  aria-pressed={items.some((reaction) => reaction.emoji === emoji && reaction.mine)}
                  title={name}
                  // biome-ignore lint/a11y/noAutofocus: an explicit action opened this keyboard-accessible picker
                  autoFocus={index === 0}
                  disabled={pending}
                  onClick={() => void set(emoji, close)}
                  className={`${messageActionButton} text-base aria-pressed:bg-aui-hover`}
                >
                  {emoji}
                </button>
              ))}
            </div>
          )}
        </Popover>
      )}
      {onFork && (
        <button
          type="button"
          className={messageActionButton}
          aria-label={forkLabel}
          title={forkLabel}
          onClick={onFork}
        >
          <ForkIcon size={16} aria-hidden />
        </button>
      )}
      {error && <Problem message={error} />}
    </>
  );
}
