import { defaultCopy } from "@humagen/components";
import { LayersIcon, PlusIcon } from "@humagen/renderweb";
import { Modal } from "@humagen/web";
import { type FormEvent, useCallback, useEffect, useState } from "react";
import { ApiError, call } from "./api.ts";
import { Pill, type Tone } from "./cards.tsx";
import { EnvironmentRecipe } from "./EnvironmentRecipe.tsx";
import { forgetSessionOptions } from "./sessionOptions.ts";
import { button, Empty, field, Label, Problem, pageTitle, primary, Segmented } from "./ui.tsx";

const words = defaultCopy.images;

/** An image a workspace added for its sessions to run in (`GET /api/v1/images`). */
export interface WorkspaceImage {
  id: string;
  name: string;
  description?: string;
  repos?: string[];
  ref: string;
  digest?: string;
  status: "checking" | "ready" | "failed";
  /** Why its latest check failed. A ready image with one still runs the digest it had. */
  problem?: string;
  /** A ready image is being checked again. */
  rechecking?: boolean;
  credential?: boolean;
  createdBy: string;
  createdAt: string;
  checkedAt?: string;
}

type EnvironmentDetails = { name: string; description?: string; repos?: string[] };
type ImageInput = EnvironmentDetails & { ref: string; credential?: string };

interface WorkspaceImages {
  images: WorkspaceImage[];
  registries: string[];
}

/** The calls this page makes, so a test can stand in for the server. */
export interface ImagesApi {
  list: () => Promise<WorkspaceImages>;
  add: (input: ImageInput) => Promise<WorkspaceImage>;
  change: (
    id: string,
    change: Partial<EnvironmentDetails> & { check?: boolean },
  ) => Promise<WorkspaceImage>;
  remove: (id: string) => Promise<void>;
  /** The deployment's own image, as the session options name it. */
  defaultRef: () => Promise<string>;
  availableRepos?: () => Promise<string[]>;
}

export const imagesApi: ImagesApi = {
  list: () => call<WorkspaceImages>("GET", "/api/v1/images"),
  add: (input) => call<WorkspaceImage>("POST", "/api/v1/images", input),
  change: (id, change) =>
    call<WorkspaceImage>("PATCH", `/api/v1/images/${encodeURIComponent(id)}`, change),
  remove: (id) => call<void>("DELETE", `/api/v1/images/${encodeURIComponent(id)}`),
  availableRepos: () =>
    call<{ repos: string[] }>("GET", "/api/v1/sessions/options").then((options) => options.repos),
  defaultRef: () =>
    call<{ images: { default: boolean; ref: string }[] }>("GET", "/api/v1/sessions/options").then(
      (o) => o.images.find((i) => i.default)?.ref ?? "",
    ),
};

const tone: Record<WorkspaceImage["status"], Tone> = {
  checking: "neutral",
  ready: "ok",
  failed: "bad",
};

const said = (e: unknown, fallback: string) => (e instanceof ApiError ? e.message : fallback);

/** A digest in a few characters: sha256:0f3a9c1d2b4e. */
export function shortDigest(digest: string | undefined): string {
  const hex = digest?.match(/@sha256:([0-9a-f]{12})/)?.[1];
  return hex ? `sha256:${hex}` : "";
}

/** How often a checking image is read again. */
const POLL_MS = 2000;

/**
 * Settings → Images: the deployment's default, which everyone has, then the
 * workspace's own, each checked when added. Someone who may change clients
 * adds, checks for updates and removes; anyone else reads.
 */
export function ImageSettings({
  canEdit,
  api = imagesApi,
  pollMs = POLL_MS,
}: {
  canEdit: boolean;
  api?: ImagesApi;
  pollMs?: number;
}) {
  const [data, setData] = useState<WorkspaceImages | null>(null);
  const [defaultRef, setDefaultRef] = useState("");
  const [problem, setProblem] = useState<string | null>(null);
  const [adding, setAdding] = useState(false);
  const [editing, setEditing] = useState<WorkspaceImage>();
  const [tab, setTab] = useState<"registry" | "setup">("registry");
  const [repos, setRepos] = useState<string[] | null>(null);
  const [repoProblem, setRepoProblem] = useState(false);
  const [confirming, setConfirming] = useState<string | null>(null);

  const load = useCallback(() => {
    api
      .list()
      .then((d) => {
        setData(d);
        setProblem(null);
      })
      .catch((e) => setProblem(said(e, "The images could not be read.")));
  }, [api]);
  useEffect(load, [load]);
  useEffect(() => {
    api.defaultRef().then(setDefaultRef, () => setDefaultRef(""));
  }, [api]);

  useEffect(() => {
    if ((!adding && !editing) || !api.availableRepos) return;
    let live = true;
    setRepos(null);
    setRepoProblem(false);
    api.availableRepos().then(
      (list) => {
        if (live) setRepos(list);
      },
      () => {
        if (live) setRepoProblem(true);
      },
    );
    return () => {
      live = false;
    };
  }, [adding, editing, api]);

  const checking = data?.images.some((i) => i.status === "checking" || i.rechecking) ?? false;
  useEffect(() => {
    if (!checking) return;
    const t = setInterval(load, pollMs);
    return () => clearInterval(t);
  }, [checking, load, pollMs]);

  const changed = () => {
    forgetSessionOptions();
    load();
  };
  const act = (p: Promise<unknown>, fallback: string) =>
    p.then(changed).catch((e) => setProblem(said(e, fallback)));

  const registries = data?.registries ?? [];
  const row = "flex min-w-0 flex-wrap items-center gap-3 px-3 py-2.5";

  return (
    <div className="flex min-w-0 flex-col gap-4" data-testid="image-settings">
      <header className="flex flex-wrap items-center justify-between gap-2 pb-2">
        <h1 className={`${pageTitle} max-sm:text-[1.625rem]`}>{words.title}</h1>
        {canEdit && registries.length > 0 && (
          <button
            type="button"
            className={`${primary} ml-auto shrink-0`}
            onClick={() => {
              setTab("registry");
              setAdding(true);
            }}
          >
            <PlusIcon size={16} />
            {words.add}
          </button>
        )}
      </header>
      <Problem message={problem} />
      {data && (
        <ul
          aria-label={words.title}
          className="flex min-w-0 flex-col divide-y divide-aui-border rounded-aui-lg border border-aui-border"
        >
          <li className={row} data-image="default">
            <LayersIcon size={16} className="shrink-0 text-aui-muted" />
            <div className="flex min-w-0 flex-1 flex-col">
              <span className="truncate font-medium text-aui-fg text-aui-sm">
                {words.defaultRow}
              </span>
              <span className="truncate text-aui-muted text-aui-xs">
                {words.defaultSub(defaultRef || "…")}
              </span>
            </div>
            <Pill tone="ok">{words.status.ready}</Pill>
          </li>
          {data.images.map((img) => (
            <li key={img.id} className={row} data-image={img.id} data-status={img.status}>
              <LayersIcon size={16} className="shrink-0 text-aui-muted" />
              <div className="flex min-w-40 flex-1 flex-col">
                <span className="truncate font-medium text-aui-fg text-aui-sm">{img.name}</span>
                <span className="truncate text-aui-muted text-aui-xs">{img.ref}</span>
                {img.description && (
                  <span className="break-words text-aui-sm text-aui-muted">{img.description}</span>
                )}
                {!!img.repos?.length && (
                  <span className="truncate text-aui-muted text-aui-xs">
                    {img.repos.join(", ")}
                  </span>
                )}
                {shortDigest(img.digest) && (
                  <span className="truncate font-mono text-aui-2xs text-aui-muted">
                    {words.pinned(shortDigest(img.digest))}
                  </span>
                )}
                {img.problem && (
                  <span
                    className="break-words text-aui-bad text-aui-xs"
                    data-testid="image-problem"
                  >
                    {img.status === "ready" ? words.stillRuns(img.problem) : img.problem}
                  </span>
                )}
              </div>
              {img.rechecking ? (
                <Pill tone="neutral">{words.rechecking}</Pill>
              ) : (
                <Pill tone={tone[img.status]}>{words.status[img.status]}</Pill>
              )}
              {canEdit &&
                (confirming === img.id ? (
                  <span className="flex items-center gap-2">
                    <button type="button" className={button} onClick={() => setConfirming(null)}>
                      Keep
                    </button>
                    <button
                      type="button"
                      className={primary}
                      onClick={() => {
                        setConfirming(null);
                        act(api.remove(img.id), "The image could not be removed.");
                      }}
                    >
                      {words.remove} {img.name}
                    </button>
                  </span>
                ) : (
                  <span className="ml-auto flex flex-wrap items-center gap-1">
                    <button type="button" className={button} onClick={() => setEditing(img)}>
                      {words.editNamed(img.name)}
                    </button>
                    <button
                      type="button"
                      className={button}
                      title={words.updateHint}
                      disabled={img.status === "checking" || !!img.rechecking}
                      onClick={() =>
                        act(api.change(img.id, { check: true }), "The image could not be checked.")
                      }
                    >
                      {words.checkAgain}
                    </button>
                    <button type="button" className={button} onClick={() => setConfirming(img.id)}>
                      {words.remove}
                    </button>
                  </span>
                ))}
            </li>
          ))}
        </ul>
      )}
      {data &&
        (registries.length === 0 ? (
          <p className="text-aui-muted text-aui-sm" data-testid="images-off">
            {words.off}
          </p>
        ) : (
          <>
            {data.images.length === 0 && !adding && <Empty inline title={words.empty} />}
            {canEdit && adding && (
              <Modal compact title={words.add} onClose={() => setAdding(false)}>
                <div className="flex min-w-0 flex-col gap-4 overflow-y-auto p-5 [--ring:var(--aui-fg)]">
                  <h3 className="text-aui-lg font-medium">{words.add}</h3>
                  <Segmented
                    label="Environment source"
                    value={tab}
                    options={[
                      { id: "registry", label: "Registry image" },
                      { id: "setup", label: "Setup script" },
                    ]}
                    onChange={setTab}
                  />
                  <div hidden={tab !== "registry"}>
                    <EnvironmentForm
                      registries={registries}
                      repos={repos}
                      repoProblem={repoProblem}
                      onCancel={() => setAdding(false)}
                      onSave={(input) =>
                        api.add(input).then(() => {
                          setAdding(false);
                          changed();
                        })
                      }
                    />
                  </div>
                  {tab === "setup" && (
                    <EnvironmentRecipe defaultRef={defaultRef} registries={registries} />
                  )}
                </div>
              </Modal>
            )}
          </>
        ))}
      {canEdit && editing && (
        <Modal compact title={words.edit} onClose={() => setEditing(undefined)}>
          <div className="flex flex-col gap-4 p-5">
            <h3 className="text-aui-lg font-medium">{words.edit}</h3>
            <EnvironmentForm
              image={editing}
              registries={registries}
              repos={repos}
              repoProblem={repoProblem}
              onCancel={() => setEditing(undefined)}
              onSave={async (input) => {
                const update: Partial<EnvironmentDetails> = {};
                const description = input.description ?? "";
                const previous = editing.repos ?? [];
                const selected = input.repos ?? [];
                if (input.name !== editing.name) update.name = input.name;
                if (description !== (editing.description ?? "")) update.description = description;
                if (
                  previous.length !== selected.length ||
                  previous.some((repo) => !selected.includes(repo))
                ) {
                  update.repos = selected;
                }
                if (Object.keys(update).length > 0) {
                  await api.change(editing.id, update);
                  changed();
                }
                setEditing(undefined);
              }}
            />
          </div>
        </Modal>
      )}
      {data && <p className="text-aui-muted text-aui-xs">{words.lifecycle}</p>}
    </div>
  );
}

function EnvironmentForm({
  image,
  registries,
  repos,
  repoProblem,
  onSave,
  onCancel,
}: {
  image?: WorkspaceImage;
  registries: string[];
  repos: string[] | null;
  repoProblem: boolean;
  onSave: (input: ImageInput) => Promise<void>;
  onCancel: () => void;
}) {
  const [name, setName] = useState(image?.name ?? "");
  const [description, setDescription] = useState(image?.description ?? "");
  const [ref, setRef] = useState(image?.ref ?? "");
  const [credential, setCredential] = useState("");
  const [selectedRepos, setSelectedRepos] = useState(image?.repos ?? []);
  const [query, setQuery] = useState("");
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<string | null>(null);
  const submit = (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setProblem(null);
    onSave({
      name: name.trim(),
      ref: ref.trim(),
      ...(description.trim() ? { description: description.trim() } : {}),
      ...(credential ? { credential } : {}),
      ...(selectedRepos.length ? { repos: selectedRepos } : {}),
    })
      .catch((err) =>
        setProblem(said(err, image ? words.saveFailed : "The image could not be added.")),
      )
      .finally(() => setBusy(false));
  };
  return (
    <form
      onSubmit={submit}
      aria-label={image ? words.edit : words.add}
      className="flex min-w-0 flex-col gap-3"
    >
      <Label text={words.name}>
        <input
          className={field}
          value={name}
          required
          maxLength={60}
          placeholder={words.namePlaceholder}
          onChange={(e) => setName(e.currentTarget.value)}
        />
      </Label>
      <Label text={words.description}>
        <textarea
          className={field}
          value={description}
          maxLength={500}
          rows={3}
          onChange={(e) => setDescription(e.currentTarget.value)}
        />
      </Label>
      {image ? (
        <p className="break-all text-aui-xs text-aui-muted">{image.digest ?? image.ref}</p>
      ) : (
        <Label text={words.ref} hint={words.refHint(registries.join(", "))}>
          <input
            className={field}
            value={ref}
            required
            maxLength={512}
            spellCheck={false}
            autoCapitalize="off"
            placeholder={`${registries[0] ?? "ghcr.io"}/acme/agent:1.4`}
            onChange={(e) => setRef(e.currentTarget.value)}
          />
        </Label>
      )}
      {repos?.length || selectedRepos.length || repoProblem ? (
        <fieldset className="flex min-w-0 flex-col gap-2">
          <legend className="text-aui-sm">Default repositories</legend>
          {repoProblem ? (
            <Problem message="Could not load repositories." />
          ) : (
            <>
              <input
                className={field}
                type="search"
                aria-label="Search repositories"
                value={query}
                onChange={(event) => setQuery(event.currentTarget.value)}
              />
              <div className="max-h-36 overflow-y-auto rounded-aui border border-aui-border p-2">
                {[...new Set([...(repos ?? []), ...selectedRepos])]
                  .filter(
                    (repo) =>
                      selectedRepos.includes(repo) ||
                      repo.toLowerCase().includes(query.trim().toLowerCase()),
                  )
                  .map((repo) => (
                    <label
                      className="flex min-h-9 items-center gap-2 break-all text-aui-sm"
                      key={repo}
                    >
                      <input
                        type="checkbox"
                        checked={selectedRepos.includes(repo)}
                        disabled={selectedRepos.length >= 10 && !selectedRepos.includes(repo)}
                        onChange={(event) =>
                          setSelectedRepos(
                            event.currentTarget.checked
                              ? [...selectedRepos, repo]
                              : selectedRepos.filter((name) => name !== repo),
                          )
                        }
                      />
                      {repo}
                    </label>
                  ))}
              </div>
            </>
          )}
        </fieldset>
      ) : null}
      {image ? (
        <p className="text-aui-xs text-aui-muted">{words.newSessionDefaults}</p>
      ) : (
        <>
          <Label text={words.credential} hint={words.credentialHint}>
            <input
              className={field}
              type="password"
              autoComplete="off"
              value={credential}
              onChange={(e) => setCredential(e.currentTarget.value)}
            />
          </Label>
          <a
            href="/settings/plugins"
            className="self-start text-aui-xs text-aui-muted underline underline-offset-2"
          >
            Manage personal connections
          </a>
        </>
      )}
      <Problem message={problem} />
      <div className="flex gap-2">
        <button type="submit" className={primary} disabled={busy || !name.trim() || !ref.trim()}>
          {image ? words.save : words.add}
        </button>
        <button type="button" className={button} onClick={onCancel}>
          Cancel
        </button>
      </div>
    </form>
  );
}
