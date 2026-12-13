import { defaultCopy } from "@humagen/components";
import { CheckIcon, FolderPlusIcon, ProjectIcon } from "@humagen/renderweb";
import { useEffect, useRef, useState } from "react";
import type { ProjectKindSpec, ProjectView } from "./api.ts";
import { NewProjectForm } from "./NewProject.tsx";
import { above, kindWord, matches, titleOf } from "./projects.ts";
import { SearchField } from "./ui.tsx";

export { projectLabel } from "./projects.ts";

const words = defaultCopy.projects;
const choice =
  "flex min-h-11 w-full items-center gap-3 rounded-aui px-2.5 py-2 text-left text-aui-sm text-aui-fg hover:bg-aui-hover focus-visible:outline-2 focus-visible:outline-aui-accent aria-pressed:bg-aui-hover";

/** Where a project sits, in words under its title: "Account in Field › Globex". */
export function placeOf(p: ProjectView, kinds: ProjectKindSpec[]): string {
  const path = above(p);
  return [kindWord(p.kind, kinds), p.account?.customer, path.length > 0 ? words.within(path) : null]
    .filter(Boolean)
    .join(" ");
}

export function ProjectChoices({
  projects,
  kinds = [],
  value,
  personalProject,
  canCreate = true,
  onChange,
  onCreated,
  close,
}: {
  /** The tree as GET /api/v1/projects lists it, or null while it loads. */
  projects: ProjectView[] | null;
  /** The workspace's own kinds, so a project of one is called by its title. */
  kinds?: ProjectKindSpec[];
  value: string | null;
  personalProject?: string;
  /** May make a project here. */
  canCreate?: boolean;
  onChange: (name: string) => void;
  onCreated: (project: ProjectView) => void;
  close: () => void;
}) {
  const [query, setQuery] = useState("");
  // The title a new project starts with, taken from what was searched for; null while choosing.
  const [creating, setCreating] = useState<string | null>(null);
  const input = useRef<HTMLInputElement>(null);
  useEffect(() => {
    if (creating === null) input.current?.focus();
  }, [creating]);

  const select = (name: string) => {
    onChange(name);
    close();
  };

  if (creating !== null)
    return (
      // This panel lives inside the composer's form, so the one New Project
      // form is drawn inline: Enter creates the project without sending the
      // message, and Escape goes back to the list.
      <div
        className="flex flex-col gap-3 p-2"
        onKeyDown={(e) => {
          if (e.key === "Escape") {
            e.preventDefault();
            e.stopPropagation();
            setCreating(null);
          }
        }}
      >
        <h2 className="text-aui-sm font-medium">{words.form.heading}</h2>
        <NewProjectForm
          inline
          kinds={kinds}
          initialTitle={creating}
          cancelLabel={words.back}
          onCancel={() => setCreating(null)}
          onCreated={(made) => {
            onCreated(made);
            select(made.name);
          }}
        />
      </div>
    );

  const shown = projects?.filter((p) => p.name !== personalProject && matches(p, query));
  return (
    <div
      className="flex flex-col gap-1"
      onKeyDown={(e) => {
        if (e.nativeEvent.isComposing) return;
        if (e.key === "Enter" && e.target instanceof HTMLInputElement) e.preventDefault();
        if (e.key === "ArrowDown" || e.key === "ArrowUp") {
          const buttons = [
            ...e.currentTarget.querySelectorAll<HTMLButtonElement>("button:not(:disabled)"),
          ];
          if (!buttons.length) return;
          e.preventDefault();
          const at = buttons.indexOf(document.activeElement as HTMLButtonElement);
          if (at === 0 && e.key === "ArrowUp") input.current?.focus();
          else
            buttons[
              at < 0
                ? e.key === "ArrowDown"
                  ? 0
                  : buttons.length - 1
                : (at + (e.key === "ArrowDown" ? 1 : buttons.length - 1)) % buttons.length
            ]?.focus();
        }
      }}
    >
      <div className="p-1">
        <SearchField label={words.search} value={query} onChange={setQuery} inputRef={input} />
      </div>
      {personalProject && (
        <button
          type="button"
          className={choice}
          aria-pressed={value === personalProject}
          onClick={() => select(personalProject)}
        >
          <ProjectIcon size={18} />
          <span className="min-w-0 flex-1">{words.personalTitle}</span>
          {value === personalProject && <CheckIcon size={14} />}
        </button>
      )}
      <button
        type="button"
        className={choice}
        aria-pressed={value === ""}
        onClick={() => select("")}
      >
        <ProjectIcon size={18} className="text-aui-muted" />
        <span className="min-w-0 flex-1">
          <span className="block">{words.companyName}</span>
          <span className="block text-aui-xs text-aui-muted">{words.companyStart}</span>
        </span>
        {value === "" && <CheckIcon size={14} />}
      </button>
      <div className="my-1 h-px bg-aui-border" />
      <ul className="aui-scroll max-h-56 overflow-y-auto" aria-label="Projects">
        {shown?.map((p) => (
          <li key={p.name}>
            <button
              type="button"
              className={choice}
              aria-pressed={p.name === value}
              onClick={() => select(p.name)}
            >
              <ProjectIcon size={18} className="text-aui-muted" />
              <span className="min-w-0 flex-1">
                <span className="block truncate">{titleOf(p)}</span>
                <span className="block truncate text-aui-xs text-aui-muted">
                  {placeOf(p, kinds)}
                </span>
              </span>
              {p.name === value && <CheckIcon size={14} />}
            </button>
          </li>
        ))}
      </ul>
      {(!projects || shown?.length === 0) && (
        <p role="status" className="px-2.5 py-3 text-aui-xs text-aui-muted">
          {!projects
            ? "Loading projects…"
            : projects.length === 0
              ? canCreate
                ? "No projects yet. Create your first one below."
                : words.empty
              : words.noMatch}
        </p>
      )}
      {canCreate && (
        <>
          <div className="my-1 h-px bg-aui-border" />
          <button type="button" className={choice} onClick={() => setCreating(query.trim())}>
            <FolderPlusIcon size={18} />
            {words.createProject}
          </button>
        </>
      )}
    </div>
  );
}
