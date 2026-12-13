import { defaultCopy } from "@humagen/components";
import { NativeSelect, NativeSelectOption } from "@humagen/renderweb/ui/native-select";
import { useId, useRef, useState } from "react";
import type {
  GitHubRepositoryContextPreview,
  LibrarySkill,
  RepositorySkillImport,
} from "../../../packages/client/src/generated/types.ts";
import { Reference } from "./cards.tsx";
import { button, Empty, Label, Problem, SkeletonRows } from "./ui.tsx";

const words = defaultCopy.githubRepos.preview;

type Preview = GitHubRepositoryContextPreview;
export type ImportProject = { name: string; label: string };
type Importer = {
  projects: ImportProject[];
  create: (name: string, input: Omit<RepositorySkillImport, "name">) => Promise<LibrarySkill>;
  open: (draft: LibrarySkill) => void;
};

export function RepositoryGuidancePreview({
  load,
  importer,
}: {
  load: () => Promise<Preview>;
  importer?: Importer;
}) {
  const id = useId();
  const [open, setOpen] = useState(false);
  const [result, setResult] = useState<Preview | null>(null);
  const [failed, setFailed] = useState(false);
  const request = useRef(0);
  const read = () => {
    const current = ++request.current;
    setResult(null);
    setFailed(false);
    load().then(
      (preview) => {
        if (current === request.current) setResult(preview);
      },
      () => {
        if (current === request.current) setFailed(true);
      },
    );
  };
  return (
    <div className="flex min-w-0 flex-col gap-3">
      <button
        type="button"
        className={`${button} self-start`}
        aria-expanded={open}
        aria-controls={open ? id : undefined}
        onClick={() => {
          setOpen(!open);
          if (!open) read();
        }}
      >
        {open ? words.hide : words.open}
      </button>
      {open && (
        <div id={id} className="flex min-w-0 flex-col gap-3 border-t border-aui-border pt-3">
          {failed ? (
            <Problem
              message={words.failed}
              action={
                <button type="button" className={button} onClick={read}>
                  {words.retry}
                </button>
              }
            />
          ) : result ? (
            <PreviewFiles result={result} importer={importer} />
          ) : (
            <SkeletonRows count={3} height="1.5rem" />
          )}
        </div>
      )}
    </div>
  );
}

function previewURL(result: Preview): string | undefined {
  if (!result.sha || !/^(?:[a-f0-9]{40}|[a-f0-9]{64})$/i.test(result.sha)) return undefined;
  const [owner, repo] = result.repository.split("/");
  if (!owner || !repo) return undefined;
  return `https://github.com/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}`;
}

function PreviewFiles({ result, importer }: { result: Preview; importer?: Importer }) {
  const [selected, setSelected] = useState<string>();
  if (!result.enabled) {
    return <p className="text-aui-sm text-aui-muted">{words.disabled}</p>;
  }
  const url = previewURL(result);
  return (
    <>
      {result.sha && (
        <div>
          <Reference
            kind="github"
            label={words.commit(result.sha.slice(0, 8))}
            href={url ? `${url}/commit/${result.sha}` : undefined}
            title={result.sha}
          />
        </div>
      )}
      {result.files.length === 0 ? (
        <Empty inline title={words.empty} />
      ) : (
        <ul className="flex min-w-0 flex-col gap-2" aria-label={words.files}>
          {result.files.map((file) => (
            <li
              key={`${file.kind}:${file.path}:${file.format ?? ""}:${file.hash ?? file.reason ?? ""}`}
              className="flex min-w-0 flex-wrap items-center justify-between gap-x-3 gap-y-1"
            >
              <Reference
                kind="file"
                label={file.path}
                title={file.hash ? `${file.path}\n${file.hash}` : file.path}
                href={
                  url && file.hash
                    ? `${url}/blob/${result.sha}/${file.path.split("/").map(encodeURIComponent).join("/")}`
                    : undefined
                }
              />
              <span className="text-aui-xs text-aui-muted">
                {file.reason
                  ? (words.reasons[file.reason as keyof typeof words.reasons] ??
                    words.kinds.skipped)
                  : words.kinds[file.kind]}
              </span>
              {importer && file.name && file.hash && result.sha && (
                <div className="basis-full">
                  {selected === file.name ? (
                    <DraftImport
                      key={file.name}
                      importer={importer}
                      name={file.name}
                      sha={result.sha}
                      hash={file.hash}
                      cancel={() => setSelected(undefined)}
                    />
                  ) : (
                    <button type="button" className={button} onClick={() => setSelected(file.name)}>
                      {words.importSkill.open}
                    </button>
                  )}
                </div>
              )}
            </li>
          ))}
        </ul>
      )}
      {result.truncated && <p className="text-aui-xs text-aui-muted">{words.truncated}</p>}
    </>
  );
}

function DraftImport({
  importer,
  name,
  sha,
  hash,
  cancel,
}: {
  importer: Importer;
  name: string;
  sha: string;
  hash: string;
  cancel: () => void;
}) {
  const [project, setProject] = useState("");
  const [draft, setDraft] = useState<LibrarySkill>();
  const [problem, setProblem] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const create = async () => {
    if (!project || busy) return;
    setProblem(null);
    setBusy(true);
    try {
      setDraft(await importer.create(name, { project, sha, hash }));
    } catch (error) {
      setProblem(error instanceof Error ? error.message : words.importSkill.failed);
    } finally {
      setBusy(false);
    }
  };
  if (draft) {
    return (
      <button type="button" className={button} onClick={() => importer.open(draft)}>
        {words.importSkill.view}
      </button>
    );
  }
  return (
    <div className="flex max-w-md flex-col gap-2 pt-1">
      <Problem message={problem} />
      <Label text={words.importSkill.project}>
        <NativeSelect
          value={project}
          disabled={busy}
          onChange={(event) => setProject(event.target.value)}
        >
          <NativeSelectOption value="">{words.importSkill.choose}</NativeSelectOption>
          {importer.projects.map((item) => (
            <NativeSelectOption key={item.name} value={item.name}>
              {item.label}
            </NativeSelectOption>
          ))}
        </NativeSelect>
      </Label>
      <div className="flex flex-wrap gap-2">
        <button
          type="button"
          className={button}
          disabled={!project || busy}
          onClick={() => void create()}
        >
          {busy ? words.importSkill.saving : words.importSkill.create}
        </button>
        <button type="button" className={button} disabled={busy} onClick={cancel}>
          {words.importSkill.cancel}
        </button>
      </div>
    </div>
  );
}
