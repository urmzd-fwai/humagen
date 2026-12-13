import { defaultCopy } from "@humagen/components";
import { useEffect, useRef, useState } from "react";
import { call } from "./api.ts";

/** A skill offered for a draft. */
export interface SuggestedSkill {
  name: string;
  description: string;
}

/** How long typing pauses before the draft is searched, in milliseconds. */
export const SUGGEST_AFTER_MS = 400;

/** The shortest draft worth searching for a skill. */
export const SUGGEST_FROM = 12;

/** The longest draft the server searches. */
const MAX_DRAFT = 4000;

/**
 * Whether a draft is worth asking about: long enough, and not in the middle
 * of naming something with `$`, `/` or `@`, which completion answers.
 */
export function asksForSkills(draft: string): boolean {
  return draft.trim().length >= SUGGEST_FROM && !/(^|\s)[$/@]\S*$/.test(draft);
}

/**
 * The skills that may fit a draft that names none, drawn only for a person
 * who turned suggestions on (Settings, Profile). A pause in typing asks the
 * server, with the draft in the request's body; a person's own skills are
 * offered only where they alone read the conversation.
 * Picking one hands its name to the bar, which writes it into the message:
 * nothing is used until the message names it.
 */
export function SkillSuggestions({
  project,
  thread,
  visibility,
  draft,
  onPick,
}: {
  project: string;
  /** The conversation the draft is posted in; left out for a new one. */
  thread?: string;
  /** How a new conversation starts: the person's own skills are offered only for "private". */
  visibility?: "private" | "shared";
  draft: string;
  onPick: (name: string) => void;
}) {
  const copy = defaultCopy.threads;
  const [skills, setSkills] = useState<SuggestedSkill[]>([]);
  const off = useRef(false);
  useEffect(() => {
    if (off.current || !asksForSkills(draft)) {
      setSkills([]);
      return;
    }
    let live = true;
    const timer = setTimeout(() => {
      call<{ enabled: boolean; skills: SuggestedSkill[] }>("POST", "/api/v1/skills/suggestions", {
        project: project === "" ? "~" : project,
        ...(thread ? { thread } : { visibility }),
        text: draft.slice(0, MAX_DRAFT),
      })
        .then((r) => {
          if (!r.enabled) off.current = true;
          if (live) setSkills(r.skills);
        })
        .catch(() => {
          if (live) setSkills([]);
        });
    }, SUGGEST_AFTER_MS);
    return () => {
      live = false;
      clearTimeout(timer);
    };
  }, [project, thread, visibility, draft]);
  if (skills.length === 0) return null;
  return (
    <span className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
      <span>{copy.skillsSuggested}</span>
      {skills.map((s) => (
        <button
          key={s.name}
          type="button"
          aria-label={copy.pickSkill(s.name)}
          title={s.description}
          className="font-medium text-aui-fg underline-offset-2 hover:underline focus-visible:underline"
          onMouseDown={(e) => e.preventDefault()}
          onClick={() => onPick(s.name)}
        >
          ${s.name}
        </button>
      ))}
    </span>
  );
}
