import { defaultCopy } from "@humagen/components";
import { ChevronRightIcon, DatabaseIcon, EyeOffIcon, FileIcon } from "@humagen/renderweb";
import { NativeSelect, NativeSelectOption } from "@humagen/renderweb/ui/native-select";
import { toast } from "@humagen/renderweb/ui/sonner";
import { Drawer, DrawerFooter } from "@humagen/web";
import {
  type FormEvent,
  type ReactNode,
  type RefObject,
  useCallback,
  useEffect,
  useId,
  useRef,
  useState,
} from "react";
import {
  ApiError,
  api,
  type CatalogConnectorView,
  type Corpus,
  type CorpusHit,
  type CorpusMember,
  type CorpusMemberRef,
  type CorpusSearch,
  type GraphNodeView,
  type GraphView,
  type OwnerAction,
  type ProjectView,
  type Source,
} from "./api.ts";
import { BigQueryConnection } from "./BigQueryConnection.tsx";
import { ConnectionLogo } from "./ConnectionLogo.tsx";
import { CorpusEvals } from "./CorpusEvals.tsx";
import { ItemCard, itemGrid, Pill, Reference, type ReferenceKind, Tag } from "./cards.tsx";
import { connectionApi } from "./connectionApi.ts";
import {
  type CorpusLabel,
  holds,
  isDocumentNode,
  LABELS,
  memberOfNode,
  namedReaders,
  nameFromTitle,
  nameOf,
  type OntologyType,
  ontologyTypes,
  ownerChoices,
  providerItems,
  providerOfSource,
  type ReaderMode,
  readerMode,
  readersOf,
  safeLink,
  titleOf,
  unfiledSources,
} from "./corpora.ts";
import {
  corpusFreshness,
  freshnessTone,
  type MemberFreshness,
  memberFreshness,
} from "./freshness.ts";
import { GraphNodeCards, graphHealthParts } from "./GraphNodes.tsx";
import { ConnectSource } from "./Integrations.tsx";
import { reachOf } from "./materials.ts";
import { type CorpusTab, href } from "./route.ts";
import { addTextFiles } from "./sourceUpload.ts";
import { type Token, TokenField } from "./TokenField.tsx";
import {
  AgentMark,
  ago,
  button,
  Confirm,
  card,
  Empty,
  field,
  Label,
  Page,
  type Pickable,
  PickMany,
  Problem,
  primary,
  rows,
  SkeletonRows,
  Switch,
} from "./ui.tsx";

const words = defaultCopy.corpora;
/** A corpus or source name (corpora.ts NAME) as an input's pattern, which is read with the `v` flag: a literal dash is escaped. */
const NAME_PATTERN = "[a-z0-9][a-z0-9\\-]{0,62}";

const conflict = (e: unknown) => e instanceof ApiError && e.status === 409;
const message = (e: unknown) => (e instanceof ApiError ? e.message : words.failed);

export function providerLabel(provider: string): string {
  return words.providers[provider] ?? provider;
}

/** A source's chip mark: uploads read as files; any other provider shows its own logo. */
function sourceMark(provider: string): { kind: ReferenceKind; provider?: string } {
  return provider === "manual" ? { kind: "file" } : { kind: "provider", provider };
}

/** The Reference mark for what a member holds. */
const holdsKind: Record<NonNullable<CorpusMember["holds"]>, ReferenceKind> = {
  files: "file",
  references: "url",
  records: "corpus",
};

/** A provider's mark: its logo, or a neutral one where a brand has none. */
export function ProviderMark({ provider, small }: { provider?: string; small?: boolean }) {
  const size = small ? 14 : 20;
  if (!provider) return <EyeOffIcon size={size} className="text-aui-muted" />;
  if (provider === "manual") return <FileIcon size={size} className="text-aui-muted" />;
  if (provider === "s3" || provider === "gcs")
    return <DatabaseIcon size={size} className="text-aui-muted" />;
  return (
    <span
      aria-hidden="true"
      className={`inline-flex shrink-0 ${small ? "[&>*]:size-3.5 [&>span]:text-aui-2xs [&>span]:leading-none" : "[&>*]:size-5"}`}
    >
      <ConnectionLogo id={provider} name={providerLabel(provider)} />
    </span>
  );
}

/**
 * The projects a corpus can be shared with, and their titles. People are not
 * listed here: each person field searches the directory as the person types
 * (TokenField), so anyone in a workspace of any size can be picked, and the
 * corpus names its own people (`owner_name`, a reader's `display`).
 */
function useDirectory() {
  const [projects, setProjects] = useState<ProjectView[]>([]);
  useEffect(() => {
    let live = true;
    api.projects().then(
      (all) => live && setProjects(all),
      () => {},
    );
    return () => {
      live = false;
    };
  }, []);
  const projectName = (name: string) => {
    const p = projects.find((x) => x.name === name);
    return p?.title || name;
  };
  const projectOptions: Pickable[] = projects
    .filter((p) => p.name !== "")
    .map((p) => ({ value: p.name, label: p.title || p.name }));
  return { projectOptions, projectName };
}

interface ReadersDraft {
  mode: ReaderMode;
  /** Each person by @handle, or by subject where the directory has no handle for them. */
  people: string[];
  projects: string[];
}

/** A corpus's person readers as the people field holds them: by @handle where known, named as the corpus names them. */
const personTokens = (corpus?: Corpus): Token[] =>
  (corpus?.readers ?? [])
    .filter((r) => r.kind === "person" && r.name)
    .map((r) => ({
      value: r.handle ? `@${r.handle}` : (r.name as string),
      label: r.display || (r.handle ? `@${r.handle}` : (r.name as string)),
      hint: r.handle ? `@${r.handle}` : undefined,
    }));

const draftOf = (corpus?: Corpus): ReadersDraft => ({
  mode: readerMode(corpus?.readers ?? []),
  people: personTokens(corpus).map((t) => t.value),
  projects: namedReaders(corpus?.readers ?? [], "project"),
});

/** Who can read a corpus: its owner alone, the workspace, or people and projects. */
function ReadersField({
  value,
  onChange,
  directory,
  named = [],
}: {
  value: ReadersDraft;
  onChange: (next: ReadersDraft) => void;
  directory: ReturnType<typeof useDirectory>;
  /** The people who read it now, named as the corpus names them. */
  named?: Token[];
}) {
  const group = useId();
  const choices: [ReaderMode, string][] = [
    ["me", words.form.onlyMe],
    ["workspace", words.form.workspace],
    ["chosen", words.form.chosen],
  ];
  return (
    <fieldset className="flex min-w-0 flex-col gap-1">
      <legend className="pb-1 text-aui-xs font-medium text-aui-muted">{words.form.readers}</legend>
      {choices.map(([mode, label]) => (
        <label key={mode} className="flex min-h-8 items-center gap-2 text-aui-sm text-aui-fg">
          <input
            type="radio"
            className="accent-aui-fg"
            name={group}
            checked={value.mode === mode}
            onChange={() => onChange({ ...value, mode })}
          />
          {label}
        </label>
      ))}
      {value.mode === "chosen" && (
        <div className="flex flex-col gap-3 pt-2 pl-6">
          <div className="flex flex-col gap-1">
            <span className="text-aui-xs font-medium text-aui-muted">{words.form.people}</span>
            <TokenField
              label={words.form.people}
              people
              empty={words.form.none}
              options={named}
              value={value.people}
              onChange={(people) => onChange({ ...value, people })}
            />
          </div>
          <div className="flex flex-col gap-1">
            <span className="text-aui-xs font-medium text-aui-muted">{words.form.projects}</span>
            <PickMany
              label={words.form.projects}
              add={words.form.add}
              empty={words.form.none}
              options={directory.projectOptions}
              value={value.projects}
              onChange={(projects) => onChange({ ...value, projects })}
            />
          </div>
        </div>
      )}
    </fieldset>
  );
}

/**
 * One person, found by searching the directory as the name or handle is
 * typed: a pick replaces the one before, so the field holds at most one.
 */
function OnePerson({
  label,
  value,
  disabled,
  onChange,
}: {
  label: string;
  value: string[];
  disabled?: boolean;
  onChange: (next: string[]) => void;
}) {
  return (
    <TokenField
      label={label}
      people
      value={value}
      disabled={disabled}
      onChange={(next) => onChange(next.slice(-1))}
    />
  );
}

/** A new corpus, or a change to one: its description and who can read it. */
function CorpusForm({
  corpus,
  sources = [],
  onSaved,
  onCancel,
  onConflict,
}: {
  /** The corpus being changed; absent for a new one. */
  corpus?: Corpus;
  /** The workspace's sources, offered to a new corpus to start with. */
  sources?: Source[];
  onSaved: (corpus: Corpus) => void;
  onCancel: () => void;
  onConflict: () => void;
}) {
  const directory = useDirectory();
  const [title, setTitle] = useState(corpus ? titleOf(corpus) : "");
  // A title with no letter or digit a name can hold still makes a corpus.
  const [spare] = useState(() => `corpus-${Math.random().toString(36).slice(2, 8)}`);
  const name = corpus?.name ?? (nameFromTitle(title) || spare);
  const [description, setDescription] = useState(corpus?.description ?? "");
  const [readers, setReaders] = useState(draftOf(corpus));
  const [label, setLabel] = useState<CorpusLabel>(corpus?.label || "internal");
  const [purpose, setPurpose] = useState(corpus?.purpose ?? "");
  const [graphSearch, setGraphSearch] = useState(corpus?.graph_search ?? false);
  // A new corpus is made with what it searches, chosen here: sources already in the
  // workspace and systems already connected. A new system is connected from it after.
  const [connectors, setConnectors] = useState<CatalogConnectorView[]>([]);
  const [chosen, setChosen] = useState<string[]>([]);
  useEffect(() => {
    if (corpus) return;
    api.catalog().then(
      (page) => setConnectors(page.connectors ?? []),
      () => {},
    );
  }, [corpus]);
  const offered: (CorpusMemberRef & { provider?: string })[] = corpus
    ? []
    : [
        ...sources.map((s) => ({
          kind: "source" as const,
          name: s.name,
          provider: providerOfSource(s),
        })),
        ...connectors.map((c) => ({ kind: "catalog" as const, name: c.name, provider: c.system })),
      ];
  const keyOf = (m: CorpusMemberRef) => `${m.kind}:${m.name}`;
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<string | null>(null);
  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (busy) return;
    const chosenReaders = readersOf(readers.mode, readers.people, readers.projects);
    // A new corpus takes the sources chosen for it, one after another; it is made even
    // if one is refused, and says which.
    const createWith = async (made: Corpus) => {
      let last = made;
      for (const m of offered.filter((o) => chosen.includes(keyOf(o)))) {
        try {
          last = await api.addCorpusMember(made.name, { kind: m.kind, name: m.name });
        } catch (e) {
          toast.error(`${m.name}: ${message(e)}`);
        }
      }
      return last;
    };
    const sensitivity = {
      label,
      ...(label === "restricted" ? { purpose: purpose.trim() } : {}),
    };
    setBusy(true);
    setProblem(null);
    try {
      onSaved(
        corpus
          ? await api.updateCorpus(corpus.name, {
              title: title.trim(),
              description,
              readers: chosenReaders,
              ...sensitivity,
              graph_search: graphSearch,
              version: corpus.version,
            })
          : await createWith(
              await api.createCorpus({
                name,
                title: title.trim(),
                description,
                readers: chosenReaders,
                ...sensitivity,
              }),
            ),
      );
    } catch (err) {
      if (corpus && conflict(err)) onConflict();
      else setProblem(refusal(err, label));
    } finally {
      setBusy(false);
    }
  };
  return (
    <form
      aria-label={corpus ? words.form.editTitle(titleOf(corpus)) : words.form.newTitle}
      className="flex min-w-0 flex-col gap-4"
      onSubmit={submit}
    >
      <Problem message={problem} />
      {/* Names never change: a new corpus takes its name from its title. */}
      <Label
        text={words.form.title}
        hint={corpus || !title.trim() ? undefined : words.form.nameIs(name)}
      >
        <input
          className={field}
          required
          // biome-ignore lint/a11y/noAutofocus: the sheet opened to name the corpus
          autoFocus
          maxLength={120}
          value={title}
          onChange={(e) => setTitle(e.target.value)}
        />
      </Label>
      <Label text={words.form.description}>
        <input
          className={field}
          maxLength={500}
          value={description}
          onChange={(e) => setDescription(e.target.value)}
        />
      </Label>
      {!corpus && (
        <fieldset className="m-0 flex min-w-0 flex-col gap-2 border-0 p-0">
          <legend className="pb-1 font-medium text-aui-fg text-aui-sm">{words.form.sources}</legend>
          <p className="text-aui-muted text-aui-xs">{words.form.sourcesHint}</p>
          {offered.length > 0 ? (
            <ul className="flex flex-col rounded-aui border border-aui-border">
              {offered.map((m) => {
                const key = keyOf(m);
                const on = chosen.includes(key);
                return (
                  <li key={key} className="border-aui-border border-t first:border-t-0">
                    <label className="flex min-h-11 cursor-pointer items-center gap-3 px-3 text-aui-sm hover:bg-aui-hover">
                      <input
                        type="checkbox"
                        checked={on}
                        onChange={() =>
                          setChosen((all) => (on ? all.filter((k) => k !== key) : [...all, key]))
                        }
                        className="size-4 accent-[var(--aui-accent)]"
                      />
                      <ProviderMark provider={m.provider} small />
                      <span className="min-w-0 flex-1 truncate text-aui-fg">{m.name}</span>
                    </label>
                  </li>
                );
              })}
            </ul>
          ) : (
            <p className="text-aui-muted text-aui-xs">{words.form.noSources}</p>
          )}
        </fieldset>
      )}
      <ReadersField
        value={readers}
        onChange={setReaders}
        directory={directory}
        named={personTokens(corpus)}
      />
      <LabelField label={label} purpose={purpose} onLabel={setLabel} onPurpose={setPurpose} />
      {corpus && (
        <Switch
          label={words.labels.graphSearch}
          hint={words.labels.graphSearchHint}
          checked={graphSearch}
          onChange={setGraphSearch}
        />
      )}
      <DrawerFooter>
        <button type="button" className={button} onClick={onCancel}>
          {words.form.cancel}
        </button>
        <button type="submit" className={primary} disabled={busy}>
          {corpus ? words.form.save : words.form.create}
        </button>
      </DrawerFooter>
    </form>
  );
}

/** A refusal in words: restricting needs a workspace admin, which the server says as a bare 403. */
function refusal(e: unknown, label?: string): string {
  if (e instanceof ApiError && e.status === 403 && label === "restricted")
    return words.labels.adminNeeded;
  return message(e);
}

/** How sensitive a corpus is, with one line on what that means, and why when it is restricted. */
function LabelField({
  label,
  purpose,
  onLabel,
  onPurpose,
}: {
  label: CorpusLabel;
  purpose: string;
  onLabel: (label: CorpusLabel) => void;
  onPurpose: (purpose: string) => void;
}) {
  return (
    <>
      <Label text={words.labels.title} hint={words.labels.meaning}>
        <NativeSelect value={label} onChange={(e) => onLabel(e.target.value as CorpusLabel)}>
          {LABELS.map((l) => (
            <NativeSelectOption key={l} value={l}>
              {words.labels[l]}
            </NativeSelectOption>
          ))}
        </NativeSelect>
      </Label>
      {label === "restricted" && (
        <Label text={words.labels.purpose} hint={words.labels.purposeHint}>
          <input
            className={field}
            required
            maxLength={500}
            value={purpose}
            onChange={(e) => onPurpose(e.target.value)}
          />
        </Label>
      )}
    </>
  );
}

/** What Knowledge lays out, so the Library page places it among its groups (FilesPage.tsx). */
export interface KnowledgeParts {
  /** New Corpus, for the header's right; null for someone who may not make one. */
  newCorpus: ReactNode;
  /** The workspace graph's link, once there is a corpus to draw. */
  graph: ReactNode;
  /** Every corpus the reader may read; null while they load. */
  corpora: Corpus[] | null;
  /** The corpora `keep` lets through, as cards in `cards`. */
  shown: Corpus[];
  problem: string | null;
  cards: ReactNode;
  /** The row that files sources no corpus holds, when there are any. */
  unfiled: ReactNode;
  /** The New Corpus, Edit and file sheets. */
  sheets: ReactNode;
}

/**
 * Knowledge: one card per corpus the reader may read, a New Corpus action,
 * and the sources no corpus holds yet. With `frame`, the caller lays the
 * parts out in a page of its own.
 */
export function KnowledgePage({
  sources,
  canWrite,
  onOpen,
  keep,
  frame,
}: {
  sources: Source[];
  canWrite: boolean;
  onOpen: (corpus: string) => void;
  /** The corpora to show, for a search or a filter; every one when absent. */
  keep?: (corpus: Corpus) => boolean;
  frame?: (parts: KnowledgeParts) => ReactNode;
}) {
  const [corpora, setCorpora] = useState<Corpus[] | null>(null);
  const [problem, setProblem] = useState<string | null>(null);
  const [sheet, setSheet] = useState<
    { kind: "new" } | { kind: "edit"; name: string } | { kind: "file" } | null
  >(null);
  const [deleting, setDeleting] = useState<string | null>(null);
  const newCorpusButton = useRef<HTMLButtonElement>(null);
  const newCorpusFromFiling = useRef(false);
  const fileSourcesButton = useRef<HTMLButtonElement>(null);

  const load = useCallback(() => {
    api.corpora().then(
      (list) => {
        setCorpora(list);
        setProblem(null);
      },
      () => {
        setCorpora((was) => was ?? []);
        setProblem(words.loadFailed);
      },
    );
  }, []);
  useEffect(() => load(), [load]);

  const reloadAfterConflict = () => {
    toast.error(words.changed);
    load();
  };
  const remove = async (c: Corpus) => {
    setDeleting(null);
    try {
      await api.deleteCorpus(c.name, c.version);
      toast.success(words.deleted(titleOf(c)));
    } catch (e) {
      if (conflict(e)) toast.error(words.changed);
      else toast.error(message(e));
    }
    load();
  };

  const list = corpora ?? [];
  const mine = list.filter((c) => c.mine);
  const unfiled = corpora ? unfiledSources(sources, list) : [];
  const editing = sheet?.kind === "edit" ? list.find((c) => c.name === sheet.name) : undefined;
  const newCorpus = canWrite ? (
    <button
      ref={newCorpusButton}
      type="button"
      className={primary}
      onClick={() => {
        newCorpusFromFiling.current = false;
        setSheet({ kind: "new" });
      }}
    >
      {words.newCorpus}
    </button>
  ) : null;

  const shown = keep ? list.filter(keep) : list;
  const graph =
    list.length > 0 ? (
      <a
        href={href({ page: "knowledge-graph" })}
        className={button}
        onClick={(event) => {
          // A plain click moves the address and tells the router, as Back would.
          if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey) return;
          event.preventDefault();
          window.history.pushState(null, "", event.currentTarget.getAttribute("href"));
          window.dispatchEvent(new PopStateEvent("popstate"));
        }}
      >
        {words.graph.openWorkspace}
      </a>
    ) : null;
  const cards = (
    <ul aria-label={words.title} className={itemGrid}>
      {shown.map((c) => {
        const owner = c.mine && canWrite;
        const title = titleOf(c);
        // The worst state among its sources, said beside what they bring.
        const fresh = corpusFreshness(c, sources);
        const providers = providerItems(c);
        return (
          <li key={c.name} aria-label={title}>
            <ItemCard
              mark={<DatabaseIcon size={16} className="text-aui-muted" />}
              title={title}
              href={href({ page: "corpus", name: c.name, tab: "sources" })}
              onOpen={() => onOpen(c.name)}
              // A corpus made before labels has none: it reads as internal, the default.
              status={<Pill>{words.labels[c.label || "internal"]}</Pill>}
              description={c.description || undefined}
              // Who reads it, then what it holds: every card has both, so cards line up.
              facts={
                <>
                  <Tag>{words.reach[reachOf(c)]}</Tag>
                  {providers.length === 0 && <Tag>{words.noSources}</Tag>}
                  {providers.map(({ provider, items }) => (
                    <Reference
                      key={provider}
                      {...sourceMark(provider)}
                      label={providerLabel(provider)}
                      count={items}
                    />
                  ))}
                  {fresh && (
                    <Pill tone={freshnessTone[fresh]}>{words.freshness.rollup[fresh]}</Pill>
                  )}
                </>
              }
              menu={
                owner
                  ? [
                      {
                        label: words.edit,
                        onSelect: () => {
                          newCorpusFromFiling.current = false;
                          setSheet({ kind: "edit", name: c.name });
                        },
                      },
                      {
                        label: words.delete,
                        destructive: true,
                        onSelect: () => setDeleting(c.name),
                      },
                    ]
                  : undefined
              }
              actions={
                deleting === c.name ? (
                  <Confirm
                    question={words.deleteAsk(title)}
                    action={words.deleteAction}
                    onKeep={() => setDeleting(null)}
                    onConfirm={() => void remove(c)}
                  />
                ) : undefined
              }
            />
          </li>
        );
      })}
    </ul>
  );
  const unfiledRow =
    canWrite && unfiled.length > 0 ? (
      <button
        type="button"
        ref={fileSourcesButton}
        onClick={() => setSheet({ kind: "file" })}
        className="flex min-h-11 w-full items-center justify-between gap-3 rounded-aui px-3 text-left text-aui-sm text-aui-muted hover:bg-aui-hover hover:text-aui-fg focus-visible:outline-2 focus-visible:outline-aui-accent"
      >
        {words.unfiled(unfiled.length)}
        <ChevronRightIcon size={16} />
      </button>
    ) : null;
  const sheets = (
    <>
      <Drawer
        open={sheet?.kind === "new" || !!editing}
        returnFocus={() => (newCorpusFromFiling.current ? newCorpusButton.current : undefined)}
        title={editing ? words.form.editTitle(titleOf(editing)) : words.form.newTitle}
        description={words.title}
        onClose={() => setSheet(null)}
      >
        <CorpusForm
          key={editing ? `${editing.name}:${editing.version}` : "new"}
          corpus={editing}
          sources={sources}
          onCancel={() => setSheet(null)}
          onConflict={reloadAfterConflict}
          onSaved={(c) => {
            setSheet(null);
            if (editing) {
              toast.success(words.form.saved);
              load();
            } else {
              toast.success(words.form.created(titleOf(c)));
              onOpen(c.name);
            }
          }}
        />
      </Drawer>
      <Drawer
        open={sheet?.kind === "file"}
        returnFocus={fileSourcesButton}
        title={words.file.title}
        description={words.unfiled(unfiled.length)}
        onClose={() => setSheet(null)}
      >
        <FileSources
          onCancel={() => setSheet(null)}
          unfiled={unfiled}
          corpora={mine}
          onNew={() => {
            newCorpusFromFiling.current = true;
            setSheet({ kind: "new" });
          }}
          onDone={() => {
            setSheet(null);
            load();
          }}
        />
      </Drawer>
    </>
  );

  if (frame)
    return frame({
      newCorpus,
      graph,
      corpora,
      shown,
      problem,
      cards,
      unfiled: unfiledRow,
      sheets,
    });
  return (
    <Page
      title={words.title}
      // New Corpus is always at the top right, the place every page's main action sits.
      actions={
        graph ? (
          <>
            {graph}
            {newCorpus}
          </>
        ) : (
          newCorpus
        )
      }
    >
      <Problem message={problem} />
      {corpora === null ? (
        <SkeletonRows count={3} height="7rem" />
      ) : list.length === 0 ? (
        // What a corpus is; New Corpus waits at the top right.
        <Empty title={words.empty}>{words.emptyHint}</Empty>
      ) : (
        cards
      )}
      {unfiledRow}
      {sheets}
    </Page>
  );
}

/** Puts sources no corpus holds into one the person owns. */
function FileSources({
  unfiled,
  corpora,
  onNew,
  onDone,
  onCancel,
}: {
  onCancel: () => void;
  unfiled: Source[];
  corpora: Corpus[];
  onNew: () => void;
  onDone: () => void;
}) {
  const [target, setTarget] = useState(corpora[0]?.name ?? "");
  const [picked, setPicked] = useState<string[]>(unfiled.map((s) => s.name));
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<string | null>(null);
  if (corpora.length === 0)
    return (
      <div className="flex flex-col items-start gap-3">
        <p className="text-aui-sm text-aui-muted">{words.file.noCorpus}</p>
        <button type="button" className={primary} onClick={onNew}>
          {words.newCorpus}
        </button>
      </div>
    );
  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (busy || !target || picked.length === 0) return;
    setBusy(true);
    setProblem(null);
    let added = 0;
    try {
      for (const name of picked) {
        await api.addCorpusMember(target, { kind: "source", name });
        added++;
      }
      const into = corpora.find((c) => c.name === target);
      toast.success(words.file.filed(added, into ? titleOf(into) : target));
      onDone();
    } catch (err) {
      setProblem(message(err));
    } finally {
      setBusy(false);
    }
  };
  return (
    <form aria-label={words.file.title} className="flex min-w-0 flex-col gap-4" onSubmit={submit}>
      <Problem message={problem} />
      <Label text={words.file.corpus}>
        <NativeSelect value={target} onChange={(e) => setTarget(e.target.value)}>
          {corpora.map((c) => (
            <NativeSelectOption key={c.name} value={c.name}>
              {titleOf(c)}
            </NativeSelectOption>
          ))}
        </NativeSelect>
      </Label>
      <fieldset className="flex min-w-0 flex-col gap-1">
        <legend className="pb-1 text-aui-xs font-medium text-aui-muted">
          {words.file.sources}
        </legend>
        {unfiled.map((s) => (
          <label key={s.name} className="flex min-h-8 items-center gap-2 text-aui-sm text-aui-fg">
            <input
              type="checkbox"
              className="accent-aui-fg"
              checked={picked.includes(s.name)}
              onChange={(e) =>
                setPicked((was) =>
                  e.target.checked ? [...was, s.name] : was.filter((n) => n !== s.name),
                )
              }
            />
            <ProviderMark provider={providerOfSource(s)} small />
            <span className="min-w-0 truncate">{s.name}</span>
          </label>
        ))}
      </fieldset>
      <DrawerFooter>
        <button type="button" className={button} onClick={onCancel}>
          {words.form.cancel}
        </button>
        <button type="submit" className={primary} disabled={busy || !target || picked.length === 0}>
          {words.file.action}
        </button>
      </DrawerFooter>
    </form>
  );
}

/** Starts the person's own BigQuery connection: Google sign-in, then back to the console. */
function startBigQueryLogin(onError: (message: string) => void) {
  connectionApi
    .authorize("bigquery", { scope: "person" })
    .then((auth) => {
      sessionStorage.setItem("humagen.connection.provider", auth.provider ?? "bigquery");
      window.location.assign(auth.url);
    })
    .catch((e) => onError(message(e)));
}

/** Each warehouse the reader's own login reaches, by connector name, from GET /api/v1/catalog. */
function useConnectors(names: string[]) {
  const [connectors, setConnectors] = useState<Record<string, CatalogConnectorView>>({});
  const key = names.join("\n");
  const load = useCallback(() => {
    if (!key) return;
    api.catalog().then(
      (page) => setConnectors(Object.fromEntries((page.connectors ?? []).map((c) => [c.name, c]))),
      () => {},
    );
  }, [key]);
  useEffect(() => load(), [load]);
  return { connectors, reload: load };
}

/**
 * One corpus: the sources it holds, a search to try and who may read it,
 * each a tab with its own address. Only its owner adds and removes sources,
 * changes its readers and agents and hands it off; anyone else who may read
 * it sees the same page read-only, with their own warehouse logins.
 */
export function CorpusPage({
  name,
  tab,
  q,
  sources,
  agents = [],
  viewer = "",
  canWrite,
  onTab,
  onSearch,
  onBack,
  onOpenSource,
  onMissing,
  onSourcesChanged,
}: {
  name: string;
  tab: CorpusTab;
  /** The words of the search on the Search tab. */
  q?: string;
  sources: Source[];
  /** The agents the reader can see, to grant it to. */
  agents?: string[];
  /** The reader's subject, to tell the documents they own. */
  viewer?: string;
  canWrite: boolean;
  onTab: (tab: CorpusTab) => void;
  onSearch?: (q: string) => void;
  onBack: () => void;
  onOpenSource: (source: string) => void;
  /** An old `/knowledge/{source}` link named a source, not a corpus: open the source instead. */
  onMissing?: (source: string) => void;
  onSourcesChanged?: () => void;
}) {
  // undefined while loading, null when there is no such corpus for this reader.
  const [corpus, setCorpus] = useState<Corpus | null | undefined>(undefined);
  const [problem, setProblem] = useState<string | null>(null);
  const [adding, setAdding] = useState(false);
  const addSourceButton = useRef<HTMLButtonElement>(null);
  const [loginFor, setLoginFor] = useState<string | null>(null);
  const directory = useDirectory();
  const warehouses = (corpus?.members ?? [])
    .filter((m) => m.kind === "catalog" && m.name && m.status !== "hidden")
    .map((m) => m.name);
  const { connectors, reload: reloadConnectors } = useConnectors(warehouses);

  const load = useCallback(() => {
    api.corpus(name).then(
      (c) => {
        setCorpus(c);
        setProblem(null);
      },
      (e) => {
        if (e instanceof ApiError && e.status === 404) setCorpus(null);
        else {
          setCorpus((was) => was ?? null);
          setProblem(words.loadFailed);
        }
      },
    );
  }, [name]);
  useEffect(() => load(), [load]);
  useEffect(() => {
    if (corpus === null && onMissing && sources.some((s) => s.name === name)) onMissing(name);
  }, [corpus, sources, name, onMissing]);

  const reloadAfterConflict = () => {
    toast.error(words.changed);
    load();
  };

  if (corpus === undefined)
    return (
      <Page title={name} back={{ label: words.back, onClick: onBack }}>
        <SkeletonRows count={3} height="5rem" />
      </Page>
    );
  if (corpus === null)
    return (
      <Page title={words.notFound(name)} back={{ label: words.back, onClick: onBack }}>
        <Problem message={problem} />
      </Page>
    );

  const owner = corpus.mine && canWrite;
  const title = titleOf(corpus);
  const addSource = owner ? (
    <button ref={addSourceButton} type="button" className={primary} onClick={() => setAdding(true)}>
      {words.addSource}
    </button>
  ) : null;

  const remove = async (m: CorpusMember) => {
    const ref: CorpusMemberRef = { kind: m.kind, name: m.name };
    try {
      setCorpus(await api.removeCorpusMember(corpus.name, ref));
      toast.success(words.removed(m.name), {
        action: {
          label: words.undo,
          onClick: () =>
            void api
              .addCorpusMember(corpus.name, ref)
              .then(setCorpus, (e) => toast.error(message(e))),
        },
      });
    } catch (e) {
      toast.error(message(e));
    }
  };
  const forget = async (connector: string) => {
    try {
      await api.deleteCatalogLogin(connector);
      toast.success(words.login.forgotten);
      reloadConnectors();
    } catch (e) {
      toast.error(message(e));
    }
  };

  return (
    <Page
      title={title}
      back={{ label: words.back, onClick: onBack }}
      // The title line names it; under it, only what it is for.
      meta={corpus.description ? <span>{corpus.description}</span> : undefined}
      actions={tab === "sources" && corpus.members.length > 0 ? addSource : undefined}
      sections={{
        label: title,
        value: tab,
        onChange: (id) => onTab(id as CorpusTab),
        items: [
          { id: "sources", label: words.tabs.sources, count: corpus.members.length },
          { id: "search", label: words.tabs.search },
          { id: "graph", label: words.tabs.graph },
          { id: "types", label: words.tabs.types },
          { id: "evals", label: words.tabs.evals },
          { id: "access", label: words.tabs.access },
        ],
      }}
    >
      <Problem message={problem} />
      {tab === "sources" &&
        (corpus.members.length === 0 ? (
          <div className="flex flex-col items-start gap-3">
            <Empty title={words.noSources} />
            {addSource}
          </div>
        ) : (
          <ul aria-label={words.tabs.sources} className={itemGrid}>
            {corpus.members.map((m, i) => (
              <MemberCard
                // A member hidden from a reader has no name; its place in the list tells it apart.
                key={m.name ? `${m.kind}:${m.name}` : `hidden:${i}`}
                corpus={corpus.name}
                member={m}
                freshness={memberFreshness(m, sources)}
                mine={corpus.mine}
                owner={owner}
                connector={m.kind === "catalog" ? connectors[m.name] : undefined}
                onOpen={() => onOpenSource(m.name)}
                onRemove={() => void remove(m)}
                onConnect={() =>
                  (connectors[m.name]?.system ?? m.provider) === "bigquery"
                    ? startBigQueryLogin((why) => toast.error(why))
                    : setLoginFor(m.name)
                }
                onForget={() => void forget(m.name)}
              />
            ))}
          </ul>
        ))}
      {tab === "search" && (
        <SearchTab key={corpus.name} corpus={corpus} q={q} onSearch={onSearch} />
      )}
      {tab === "graph" && (
        <GraphTab key={corpus.name} corpus={corpus} owner={owner} viewer={viewer} />
      )}
      {tab === "types" && (
        <TypesTab
          key={corpus.version}
          corpus={corpus}
          owner={owner}
          onChanged={setCorpus}
          onConflict={reloadAfterConflict}
        />
      )}
      {tab === "evals" && <CorpusEvals key={corpus.name} corpus={corpus.name} />}
      {tab === "access" && (
        <Access
          key={corpus.version}
          corpus={corpus}
          owner={owner}
          agents={agents}
          directory={directory}
          onChanged={setCorpus}
          onConflict={reloadAfterConflict}
        />
      )}
      {owner && (
        <AddSource
          open={adding}
          returnFocus={addSourceButton}
          corpus={corpus}
          sources={sources}
          onClose={() => {
            setAdding(false);
            reloadConnectors();
          }}
          onAdded={(next, done) => {
            setCorpus(next);
            if (done) setAdding(false);
          }}
          onSourcesChanged={onSourcesChanged}
        />
      )}
      <Drawer
        open={loginFor !== null}
        title={words.login.title(loginFor ?? "")}
        description={title}
        onClose={() => setLoginFor(null)}
      >
        {loginFor && (
          <LoginForm
            onCancel={() => setLoginFor(null)}
            connector={loginFor}
            onSaved={() => {
              setLoginFor(null);
              reloadConnectors();
            }}
          />
        )}
      </Drawer>
    </Page>
  );
}

/** One source or warehouse a corpus holds, as the reader is allowed to see it. */
function MemberCard({
  corpus,
  member,
  freshness,
  mine,
  owner,
  connector,
  onOpen,
  onRemove,
  onConnect,
  onForget,
}: {
  corpus: string;
  member: CorpusMember;
  /** How fresh its syncs are, where that is known; its status is shown otherwise. */
  freshness?: MemberFreshness | null;
  /** The reader owns the corpus, so a member hidden from them still shows its name. */
  mine: boolean;
  /** The reader owns the corpus and may change it. */
  owner: boolean;
  /** The warehouse a catalog member is, with the reader's own login to it. */
  connector?: CatalogConnectorView;
  onOpen: () => void;
  onRemove: () => void;
  onConnect: () => void;
  onForget: () => void;
}) {
  const hidden = member.status === "hidden";
  // Only the owner is told the name of a member hidden from them, so they can remove it.
  const named = !hidden || (mine && !!member.name);
  const title = named ? member.name : words.hidden;
  const login = !hidden && member.kind === "catalog" ? connector?.login : undefined;
  const system = connector?.system ?? member.provider;
  const menu = [
    ...(login === "connected" && system !== "bigquery"
      ? [{ label: words.login.forget, onSelect: onForget }]
      : []),
    ...(owner && named ? [{ label: words.remove, destructive: true, onSelect: onRemove }] : []),
  ];
  const opens = member.kind === "source" && !hidden && member.status !== "missing";
  return (
    <li aria-label={title}>
      <ItemCard
        title={title}
        mark={<ProviderMark provider={hidden ? undefined : (member.provider ?? "manual")} />}
        href={opens ? href({ page: "context", source: member.name, corpus }) : undefined}
        onOpen={opens ? onOpen : undefined}
        status={
          hidden ? undefined : freshness ? (
            <Pill tone={freshnessTone[freshness.state]}>
              {words.freshness.state[freshness.state]}
            </Pill>
          ) : (
            <Pill tone={member.status === "failed" ? "bad" : "neutral"}>
              {words.status[member.status]}
            </Pill>
          )
        }
        description={
          hidden && named
            ? words.hiddenToOwner
            : login === "connected"
              ? words.login.connected
              : login === "unavailable"
                ? words.login.unavailable
                : freshness?.at
                  ? words.freshness.synced(ago(freshness.at))
                  : undefined
        }
        facts={
          !hidden && member.holds ? (
            <Reference
              kind={holdsKind[member.holds]}
              label={words.holds[member.holds]}
              count={member.status === "missing" ? undefined : member.items}
            />
          ) : undefined
        }
        menu={menu.length > 0 ? menu : undefined}
        actions={
          login === "missing" ? (
            <button type="button" className={button} onClick={onConnect}>
              {words.login.connect}
            </button>
          ) : undefined
        }
      />
    </li>
  );
}

/** A failure cause in words, where the console has words for it. */
function causeOf(cause: string): string {
  const known = (defaultCopy.sourceLifecycle.cause as Record<string, string>)[cause];
  return known ? known.charAt(0).toLowerCase() + known.slice(1) : cause;
}

/** Try a search: what an agent granted the corpus would find, with the reader's own access. */
function SearchTab({
  corpus,
  q,
  onSearch,
}: {
  corpus: Corpus;
  q?: string;
  onSearch?: (q: string) => void;
}) {
  const [text, setText] = useState(q ?? "");
  const [state, setState] = useState<
    { busy: true } | { busy: false; result?: CorpusSearch; failed?: string } | null
  >(null);
  const last = useRef<string | null>(null);
  const run = useCallback(
    (query: string) => {
      last.current = query;
      setState({ busy: true });
      api.searchCorpus(corpus.name, query).then(
        (result) => last.current === query && setState({ busy: false, result }),
        (e) =>
          last.current === query &&
          setState({
            busy: false,
            failed: e instanceof ApiError && e.status < 500 ? e.message : words.search.failed,
          }),
      );
    },
    [corpus.name],
  );
  // A search at its address (a reload, a copied link) runs once.
  useEffect(() => {
    if (q && q !== last.current) {
      setText(q);
      run(q);
    }
  }, [q, run]);

  const providerOf = (ref: CorpusMemberRef) =>
    corpus.members.find((m) => m.kind === ref.kind && m.name === ref.name)?.provider;
  const result = state && !state.busy ? state.result : undefined;
  return (
    <div className="flex min-w-0 flex-col gap-4">
      <form
        aria-label={words.search.label}
        className="flex min-w-0 gap-2"
        onSubmit={(e) => {
          e.preventDefault();
          const query = text.trim();
          if (!query) return;
          run(query);
          onSearch?.(query);
        }}
      >
        <input
          type="search"
          aria-label={words.search.label}
          className={field}
          maxLength={1000}
          required
          value={text}
          onChange={(e) => setText(e.target.value)}
        />
        <button type="submit" className={button} disabled={state?.busy}>
          {words.search.action}
        </button>
      </form>
      {state?.busy && (
        <output className="text-aui-sm text-aui-muted">{words.search.searching}</output>
      )}
      {state && !state.busy && state.failed && <Problem message={state.failed} />}
      {result && (
        <>
          {result.warnings.map((w) => (
            <p
              key={w.member ? `${w.member.kind}:${w.member.name}` : "graph"}
              className="text-aui-xs text-aui-muted"
            >
              {words.search.warning(
                w.member ? w.member.name : words.search.graph,
                causeOf(w.cause),
              )}
            </p>
          ))}
          {result.hits.length === 0 ? (
            <p className="text-aui-sm text-aui-muted">{words.search.none}</p>
          ) : (
            <ol aria-label={words.search.label} className={itemGrid}>
              {result.hits.map((hit) => (
                <SearchHit
                  key={`${hit.member.kind}:${hit.member.name}:${hit.document_id ?? hit.title}:${hit.index ?? 0}`}
                  hit={hit}
                  providerOf={providerOf}
                />
              ))}
            </ol>
          )}
        </>
      )}
    </div>
  );
}

function SearchHit({
  hit,
  providerOf,
}: {
  hit: CorpusHit;
  providerOf: (ref: CorpusMemberRef) => string | undefined;
}) {
  const link = safeLink(hit.uri);
  const provider = providerOf(hit.member) ?? "manual";
  return (
    <li aria-label={hit.title}>
      <ItemCard
        title={hit.title}
        mark={<ProviderMark provider={provider} />}
        // A hit opens where it lives, in a new tab, and only on the web.
        href={link}
        onOpen={link ? () => window.open(link, "_blank", "noopener,noreferrer") : undefined}
        status={hit.stale ? <Pill>{words.graph.staleLabel}</Pill> : undefined}
        facts={
          <>
            <Reference {...sourceMark(provider)} label={hit.member.name} />
            {(hit.also ?? []).map((m) => (
              <Reference
                key={`${m.kind}:${m.name}`}
                {...sourceMark(providerOf(m) ?? "manual")}
                label={m.name}
              />
            ))}
            <Tag>{words.holds[hit.holds]}</Tag>
          </>
        }
      >
        <p className="line-clamp-3 text-aui-sm text-aui-muted">{hit.text}</p>
      </ItemCard>
    </li>
  );
}

type NewSource = "manual" | "drive" | "notion" | "s3" | "gcs" | "bigquery" | "snowflake";
const NEW_SOURCES: NewSource[] = [
  "manual",
  "drive",
  "notion",
  "s3",
  "gcs",
  "bigquery",
  "snowflake",
];

/**
 * Add Source: a source or warehouse the owner can already see, or a new one
 * made here and added once it exists. A new Snowflake warehouse then asks for
 * the owner's own login, which every query of theirs runs on.
 */
function AddSource({
  open,
  returnFocus,
  corpus,
  sources,
  onClose,
  onAdded,
  onSourcesChanged,
}: {
  open: boolean;
  returnFocus: RefObject<HTMLButtonElement | null>;
  corpus: Corpus;
  sources: Source[];
  onClose: () => void;
  /** The corpus after an add; `done` closes the sheet. */
  onAdded: (corpus: Corpus, done: boolean) => void;
  onSourcesChanged?: () => void;
}) {
  const [step, setStep] = useState<NewSource | { login: string } | null>(null);
  const [connectors, setConnectors] = useState<CatalogConnectorView[]>([]);
  const [problem, setProblem] = useState<string | null>(null);
  const [busy, setBusy] = useState<string | null>(null);

  const loadConnectors = useCallback(() => {
    api.catalog().then(
      (page) => setConnectors(page.connectors ?? []),
      () => {},
    );
  }, []);
  useEffect(() => {
    if (!open) {
      setStep(null);
      setProblem(null);
      return;
    }
    loadConnectors();
  }, [open, loadConnectors]);

  const add = async (ref: CorpusMemberRef, done: boolean) => {
    setBusy(`${ref.kind}:${ref.name}`);
    setProblem(null);
    try {
      onAdded(await api.addCorpusMember(corpus.name, ref), done);
      toast.success(words.added(ref.name));
      return true;
    } catch (e) {
      setProblem(message(e));
      return false;
    } finally {
      setBusy(null);
    }
  };
  const created = (ref: CorpusMemberRef, done = true) => {
    onSourcesChanged?.();
    return add(ref, done);
  };

  const existing = [
    ...sources.map((s) => ({
      kind: "source" as const,
      name: s.name,
      provider: providerOfSource(s),
    })),
    ...connectors.map((c) => ({ kind: "catalog" as const, name: c.name, provider: c.system })),
  ].filter((m) => !holds(corpus, m));

  const back = (
    <button
      type="button"
      className="inline-flex min-h-6 items-center self-start rounded-aui text-aui-xs text-aui-muted hover:text-aui-fg focus-visible:outline-2 focus-visible:outline-aui-accent"
      onClick={() => {
        setStep(null);
        setProblem(null);
      }}
    >
      ‹ {words.add.back}
    </button>
  );
  const login = step && typeof step === "object" ? step.login : null;

  return (
    <Drawer
      open={open}
      returnFocus={returnFocus}
      wide
      title={
        login
          ? words.login.title(login)
          : typeof step === "string"
            ? step === "manual"
              ? words.add.upload
              : providerLabel(step)
            : words.add.title
      }
      description={titleOf(corpus)}
      onClose={onClose}
    >
      <div className="flex min-w-0 flex-col gap-5 [&>form]:grow">
        <Problem message={problem} />
        {step === null && (
          <>
            {existing.length > 0 && (
              <section aria-label={words.add.existing} className="flex flex-col gap-1">
                <h3 className="text-aui-xs font-medium text-aui-muted">{words.add.existing}</h3>
                <ul className="flex flex-col">
                  {existing.map((m) => (
                    <li
                      key={`${m.kind}:${m.name}`}
                      className="flex min-w-0 items-center gap-3 border-aui-border border-t py-2 first:border-t-0"
                    >
                      <ProviderMark provider={m.provider} />
                      <span className="min-w-0 flex-1 truncate text-aui-sm text-aui-fg">
                        {m.name}
                      </span>
                      <button
                        type="button"
                        className={button}
                        aria-label={words.add.addTo(m.name)}
                        disabled={busy !== null}
                        onClick={() => void add({ kind: m.kind, name: m.name }, false)}
                      >
                        {words.add.addOne}
                      </button>
                    </li>
                  ))}
                </ul>
              </section>
            )}
            <section aria-label={words.add.new} className="flex flex-col gap-1">
              <h3 className="text-aui-xs font-medium text-aui-muted">{words.add.new}</h3>
              <ul className="flex flex-col gap-2">
                {NEW_SOURCES.map((p) => (
                  <li key={p}>
                    <button
                      type="button"
                      onClick={() => setStep(p)}
                      className="flex min-h-11 w-full items-center gap-3 rounded-aui border border-aui-border px-3 text-left text-aui-sm text-aui-fg hover:bg-aui-hover focus-visible:outline-2 focus-visible:outline-aui-accent"
                    >
                      <ProviderMark provider={p} />
                      <span className="min-w-0 flex-1 truncate">
                        {p === "manual" ? words.add.upload : providerLabel(p)}
                      </span>
                      <ChevronRightIcon size={16} className="text-aui-muted" />
                    </button>
                  </li>
                ))}
              </ul>
            </section>
          </>
        )}
        {step === "manual" && (
          <>
            {back}
            <UploadFiles
              onCancel={() => setStep(null)}
              corpus={corpus.name}
              onCreated={(source) => void created({ kind: "source", name: source })}
            />
          </>
        )}
        {(step === "drive" || step === "notion" || step === "s3" || step === "gcs") && (
          <>
            {back}
            <ConnectSource
              key={step}
              initialProvider={step}
              onCancel={() => setStep(null)}
              onCreated={(source) => void created({ kind: "source", name: source })}
            />
          </>
        )}
        {step === "bigquery" && (
          <BigQueryConnection
            canWrite
            onCancel={() => setStep(null)}
            // Added once saved; the sheet stays open to verify and publish it.
            onSaved={(connector) => void created({ kind: "catalog", name: connector }, false)}
            onAuthorize={() => startBigQueryLogin(setProblem)}
          />
        )}
        {step === "snowflake" && (
          <>
            {back}
            <SnowflakeSetup
              onCancel={() => setStep(null)}
              corpus={corpus.name}
              onCreated={async (connector) => {
                if (await created({ kind: "catalog", name: connector }, false)) {
                  loadConnectors();
                  setStep({ login: connector });
                }
              }}
            />
          </>
        )}
        {login &&
          (connectors.find((c) => c.name === login)?.login === "unavailable" ? (
            <>
              <p className="text-aui-sm text-aui-muted">{words.login.unavailable}</p>
              <DrawerFooter>
                <button type="button" className={button} onClick={onClose}>
                  {words.login.done}
                </button>
              </DrawerFooter>
            </>
          ) : (
            <LoginForm connector={login} onSaved={onClose} onCancel={onClose} />
          ))}
      </div>
    </Drawer>
  );
}

/** A Snowflake warehouse that holds no credential, made inside the corpus. */
function SnowflakeSetup({
  corpus,
  onCreated,
  onCancel,
}: {
  onCancel: () => void;
  corpus: string;
  onCreated: (connector: string) => Promise<void>;
}) {
  const sf = words.snowflake;
  const [draft, setDraft] = useState({
    name: nameOf(words.add.snowflakeName(corpus)),
    account: "",
    database: "",
    warehouse: "",
    role: "",
    token: "OAUTH" as "OAUTH" | "PROGRAMMATIC_ACCESS_TOKEN",
  });
  const group = useId();
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<string | null>(null);
  const set = (key: keyof typeof draft) => (e: { target: { value: string } }) =>
    setDraft((d) => ({ ...d, [key]: key === "name" ? nameOf(e.target.value) : e.target.value }));
  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (busy) return;
    setBusy(true);
    setProblem(null);
    try {
      const connector = await api.createSnowflakeConnector({
        name: draft.name,
        account: draft.account.trim(),
        database: draft.database.trim(),
        warehouse: draft.warehouse.trim(),
        ...(draft.role.trim() ? { role: draft.role.trim() } : {}),
        token_type: draft.token,
      });
      await onCreated(connector.name);
    } catch (err) {
      setProblem(message(err));
    } finally {
      setBusy(false);
    }
  };
  return (
    <form
      aria-label={providerLabel("snowflake")}
      className="flex min-w-0 flex-col gap-4"
      onSubmit={submit}
    >
      <Problem message={problem} />
      <Label text={words.form.name} hint={words.form.nameHint}>
        <input
          className={field}
          required
          pattern={NAME_PATTERN}
          value={draft.name}
          onChange={set("name")}
        />
      </Label>
      <Label text={sf.account} hint={sf.accountHint}>
        <input className={field} required value={draft.account} onChange={set("account")} />
      </Label>
      <Label text={sf.database}>
        <input className={field} required value={draft.database} onChange={set("database")} />
      </Label>
      <Label text={sf.warehouse}>
        <input className={field} required value={draft.warehouse} onChange={set("warehouse")} />
      </Label>
      <Label text={sf.role}>
        <input className={field} value={draft.role} onChange={set("role")} />
      </Label>
      <fieldset className="flex min-w-0 flex-col gap-1">
        <legend className="pb-1 text-aui-xs font-medium text-aui-muted">{sf.tokenType}</legend>
        {(
          [
            ["OAUTH", sf.oauth],
            ["PROGRAMMATIC_ACCESS_TOKEN", sf.pat],
          ] as const
        ).map(([value, label]) => (
          <label key={value} className="flex min-h-8 items-center gap-2 text-aui-sm text-aui-fg">
            <input
              type="radio"
              className="accent-aui-fg"
              name={group}
              checked={draft.token === value}
              onChange={() => setDraft((d) => ({ ...d, token: value }))}
            />
            {label}
          </label>
        ))}
      </fieldset>
      <DrawerFooter>
        <button type="button" className={button} onClick={onCancel}>
          {words.form.cancel}
        </button>
        <button type="submit" className={primary} disabled={busy}>
          {sf.create}
        </button>
      </DrawerFooter>
    </form>
  );
}

/**
 * The reader's own login to a warehouse: a reference to their token, or the
 * token itself where the workspace keeps values. A refusal says why, in the
 * server's words, since the workspace decides which it takes.
 */
function LoginForm({
  connector,
  onSaved,
  onCancel,
}: {
  connector: string;
  onSaved: () => void;
  onCancel: () => void;
}) {
  const lw = words.login;
  const group = useId();
  const [kind, setKind] = useState<"ref" | "value">("ref");
  const [ref, setRef] = useState("");
  const [value, setValue] = useState("");
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<string | null>(null);
  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (busy) return;
    setBusy(true);
    setProblem(null);
    try {
      await api.putCatalogLogin(connector, kind === "ref" ? { ref: ref.trim() } : { value });
      toast.success(lw.saved);
      onSaved();
    } catch (err) {
      setProblem(message(err));
    } finally {
      setBusy(false);
    }
  };
  return (
    <form
      aria-label={lw.title(connector)}
      className="flex min-w-0 flex-col gap-4"
      onSubmit={submit}
    >
      <Problem message={problem} />
      <fieldset className="flex min-w-0 flex-col gap-1">
        <legend className="pb-1 text-aui-xs font-medium text-aui-muted">{lw.kind}</legend>
        {(
          [
            ["ref", lw.ref],
            ["value", lw.value],
          ] as const
        ).map(([id, label]) => (
          <label key={id} className="flex min-h-8 items-center gap-2 text-aui-sm text-aui-fg">
            <input
              type="radio"
              className="accent-aui-fg"
              name={group}
              checked={kind === id}
              onChange={() => setKind(id)}
            />
            {label}
          </label>
        ))}
      </fieldset>
      {kind === "ref" ? (
        <Label text={lw.refLabel} hint={lw.refHint}>
          <input
            className={field}
            required
            maxLength={512}
            spellCheck={false}
            value={ref}
            onChange={(e) => setRef(e.target.value)}
          />
        </Label>
      ) : (
        <Label text={lw.valueLabel}>
          <input
            className={field}
            type="password"
            autoComplete="off"
            required
            maxLength={8192}
            value={value}
            onChange={(e) => setValue(e.target.value)}
          />
        </Label>
      )}
      <DrawerFooter>
        <button type="button" className={button} onClick={onCancel}>
          {words.form.cancel}
        </button>
        <button type="submit" className={primary} disabled={busy}>
          {lw.save}
        </button>
      </DrawerFooter>
    </form>
  );
}

/** A new source of uploaded text files, made inside the corpus. */
function UploadFiles({
  corpus,
  onCreated,
  onCancel,
}: {
  onCancel: () => void;
  corpus: string;
  onCreated: (source: string) => void;
}) {
  const [name, setName] = useState(nameOf(words.add.uploadName(corpus)));
  const [description, setDescription] = useState("");
  const [files, setFiles] = useState<File[]>([]);
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<string | null>(null);
  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (busy || files.length === 0) return;
    setBusy(true);
    setProblem(null);
    try {
      await api.createSource(name, description);
      const skipped = await addTextFiles(name, files);
      if (skipped.length > 0) toast.error(words.add.skipped(skipped.join(". ")));
      onCreated(name);
    } catch (err) {
      setProblem(message(err));
    } finally {
      setBusy(false);
    }
  };
  return (
    <form aria-label={words.add.upload} className="flex min-w-0 flex-col gap-4" onSubmit={submit}>
      <Problem message={problem} />
      <Label text={words.form.name} hint={words.form.nameHint}>
        <input
          className={field}
          required
          pattern={NAME_PATTERN}
          value={name}
          onChange={(e) => setName(nameOf(e.target.value))}
        />
      </Label>
      <Label text={words.form.description}>
        <input
          className={field}
          maxLength={500}
          value={description}
          onChange={(e) => setDescription(e.target.value)}
        />
      </Label>
      <Label text={words.add.files}>
        <input
          type="file"
          multiple
          required
          className="text-aui-sm"
          onChange={(e) => setFiles(Array.from(e.target.files ?? []))}
        />
      </Label>
      <DrawerFooter>
        <button type="button" className={button} onClick={onCancel}>
          {words.form.cancel}
        </button>
        <button type="submit" className={primary} disabled={busy || files.length === 0}>
          {words.add.uploadAction}
        </button>
      </DrawerFooter>
    </form>
  );
}

/** Who owns a corpus, who may read it and which agents it is granted to; its owner changes each. */
function Access({
  corpus,
  owner,
  agents,
  directory,
  onChanged,
  onConflict,
}: {
  corpus: Corpus;
  owner: boolean;
  agents: string[];
  directory: ReturnType<typeof useDirectory>;
  onChanged: (corpus: Corpus) => void;
  onConflict: () => void;
}) {
  const [readers, setReaders] = useState(draftOf(corpus));
  // Who the corpus goes to: one person, by @handle, found by search.
  const [handTo, setHandTo] = useState<string[]>([]);
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<string | null>(null);
  const initial = JSON.stringify(draftOf(corpus));
  const dirty = JSON.stringify(readers) !== initial;

  const change = async (
    body: Parameters<typeof api.updateCorpus>[1],
    done: (next: Corpus) => void,
  ) => {
    setBusy(true);
    setProblem(null);
    try {
      const next = await api.updateCorpus(corpus.name, { ...body, version: corpus.version });
      onChanged(next);
      done(next);
    } catch (e) {
      if (conflict(e)) onConflict();
      else setProblem(refusal(e, corpus.label));
    } finally {
      setBusy(false);
    }
  };

  const ownerName = corpus.mine ? words.access.you : corpus.owner_name || corpus.owner;
  const readerRows = corpus.readers.map((r) => ({
    key: `${r.kind}:${r.name ?? ""}`,
    label:
      r.kind === "workspace"
        ? words.form.workspace
        : r.kind === "project"
          ? directory.projectName(r.name ?? "")
          : r.display || r.name || "",
  }));
  const granted = corpus.agents ?? [];
  const agentOptions: Pickable[] = [...new Set([...agents, ...granted])].map((a) => ({
    value: a,
    label: a,
    mark: <AgentMark name={a} size={16} />,
  }));
  const heading = "text-aui-xs font-medium text-aui-muted";

  return (
    <div className="flex min-w-0 flex-col gap-4">
      <Problem message={problem} />
      <section aria-label={words.access.owner} className={`${card} flex flex-col gap-3`}>
        <h2 className={heading}>{words.access.owner}</h2>
        <p className="text-aui-sm text-aui-fg">{ownerName}</p>
        {owner && (
          <form
            className="flex flex-wrap items-end gap-2"
            onSubmit={(e) => {
              e.preventDefault();
              const to = handTo[0];
              if (!to) return;
              void change({ owner: to }, (next) => {
                setHandTo([]);
                toast.success(words.access.handedOff(next.owner_name || to));
              });
            }}
          >
            <div className="flex min-w-48 max-w-xs flex-1 flex-col gap-1">
              <span className={heading}>{words.access.handOffTo}</span>
              <OnePerson
                label={words.access.handOffTo}
                value={handTo}
                disabled={busy}
                onChange={setHandTo}
              />
            </div>
            <button type="submit" className={button} disabled={busy || handTo.length === 0}>
              {words.access.handOff}
            </button>
          </form>
        )}
      </section>
      <section aria-label={words.access.readers} className={`${card} flex flex-col gap-3`}>
        {owner ? (
          <form
            className="flex flex-col gap-3"
            onSubmit={(e) => {
              e.preventDefault();
              void change(
                { readers: readersOf(readers.mode, readers.people, readers.projects) },
                () => toast.success(words.form.saved),
              );
            }}
          >
            <ReadersField
              value={readers}
              onChange={setReaders}
              directory={directory}
              named={personTokens(corpus)}
            />
            <div>
              <button type="submit" className={primary} disabled={busy || !dirty}>
                {words.form.save}
              </button>
            </div>
          </form>
        ) : (
          <>
            <h2 className={heading}>{words.access.readers}</h2>
            <ul className="flex flex-col gap-1">
              {(readerRows.length > 0
                ? readerRows
                : [{ key: "owner", label: words.access.onlyOwner }]
              ).map((r) => (
                <li key={r.key} className="text-aui-sm text-aui-fg">
                  {r.label}
                </li>
              ))}
            </ul>
          </>
        )}
      </section>
      <section aria-label={words.agents.title} className={`${card} flex flex-col gap-3`}>
        <h2 className={heading}>{words.agents.title}</h2>
        {owner ? (
          <>
            <PickMany
              label={words.agents.title}
              add={words.agents.add}
              empty={words.agents.none}
              disabled={busy}
              options={agentOptions}
              value={granted}
              onChange={(next) =>
                void change({ agents: next }, () => toast.success(words.form.saved))
              }
            />
            <p className="text-aui-xs text-aui-muted">{words.agents.hint}</p>
          </>
        ) : granted.length === 0 ? (
          <p className="text-aui-sm text-aui-muted">{words.agents.none}</p>
        ) : (
          <ul className="flex flex-col gap-1">
            {granted.map((a) => (
              <li key={a} className="flex items-center gap-2 text-aui-sm text-aui-fg">
                <AgentMark name={a} size={16} />
                {a}
              </li>
            ))}
          </ul>
        )}
      </section>
      <section aria-label={words.links.title} className={`${card} flex flex-col gap-3`}>
        <div className="flex items-center gap-2">
          <h2 className={heading}>{words.links.title}</h2>
          <Pill>{corpus.links === "shared" ? words.shared : words.isolated}</Pill>
        </div>
        {owner && (
          <Switch
            label={words.links.shared}
            hint={words.links.sharedHint}
            checked={corpus.links === "shared"}
            disabled={busy}
            onChange={(on) =>
              void change({ links: on ? "shared" : "isolated" }, () =>
                toast.success(words.form.saved),
              )
            }
          />
        )}
      </section>
    </div>
  );
}

/**
 * A corpus's slice of the workspace graph: one line on its health, then its
 * documents and tables with who owns each and whether it is stale. Whoever
 * owns a row confirms, declines or hands it off; the corpus's owner claims or
 * hands on one nobody owns.
 */
function GraphTab({ corpus, owner, viewer }: { corpus: Corpus; owner: boolean; viewer: string }) {
  const gw = words.graph;
  const [view, setView] = useState<GraphView | null>(null);
  const [problem, setProblem] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [handing, setHanding] = useState<GraphNodeView | null>(null);
  // Who the document goes to: one person, by @handle, found by search.
  const [to, setTo] = useState<string[]>([]);

  useEffect(() => {
    let live = true;
    api.corpusGraph(corpus.name).then(
      (next) => live && setView(next),
      (e) => {
        if (!live) return;
        setView({
          nodes: [],
          edges: [],
          health: { nodes: 0, edges: 0, by_type: {}, unowned: 0, stale: 0 },
        });
        setProblem(e instanceof ApiError && e.status < 500 ? e.message : gw.failed);
      },
    );
    return () => {
      live = false;
    };
  }, [corpus.name, gw.failed]);

  const rebuild = async () => {
    setBusy(true);
    setProblem(null);
    try {
      setView(await api.buildCorpusGraph(corpus.name));
      toast.success(gw.rebuilt);
    } catch (e) {
      setProblem(message(e));
    } finally {
      setBusy(false);
    }
  };
  const decide = async (node: GraphNodeView, action: OwnerAction) => {
    setBusy(true);
    try {
      const next = await api.decideGraphOwner(node.id, action);
      setView((v) => v && { ...v, nodes: v.nodes.map((n) => (n.id === node.id ? next : n)) });
      toast.success(
        action.action === "confirm"
          ? gw.confirmed(node.name)
          : action.action === "decline"
            ? gw.declined(node.name)
            : gw.handedOff(node.name, next.owner_name || gw.someone),
      );
      return true;
    } catch (e) {
      toast.error(message(e));
      return false;
    } finally {
      setBusy(false);
    }
  };

  if (!view) return <SkeletonRows count={4} />;
  const health = gw.health(graphHealthParts(view.health));
  const rowsShown = view.nodes.filter(isDocumentNode);
  const providerOf = (member?: string) => {
    const ref = memberOfNode(member);
    return ref
      ? corpus.members.find((m) => m.kind === ref.kind && m.name === ref.name)?.provider
      : undefined;
  };

  return (
    <div className="flex min-w-0 flex-col gap-4">
      <div className="flex min-w-0 flex-wrap items-center justify-between gap-3">
        <p className="text-aui-xs text-aui-muted tabular-nums">{health}</p>
        {owner && (
          <button type="button" className={button} disabled={busy} onClick={() => void rebuild()}>
            {gw.rebuild}
          </button>
        )}
      </div>
      <Problem message={problem} />
      {rowsShown.length === 0 ? (
        <Empty title={gw.empty} />
      ) : (
        <GraphNodeCards
          label={words.tabs.graph}
          nodes={rowsShown}
          viewer={viewer}
          mark={(node) => <ProviderMark provider={providerOf(node.member) ?? "manual"} />}
          menu={(node) =>
            ownerChoices(node, viewer, owner).map((c) =>
              c === "confirm"
                ? {
                    label: gw.confirm,
                    onSelect: () => void decide(node, { action: "confirm" }),
                  }
                : c === "hand_off"
                  ? {
                      label: gw.handOff,
                      onSelect: () => {
                        setTo([]);
                        setHanding(node);
                      },
                    }
                  : {
                      label: gw.decline,
                      destructive: true,
                      onSelect: () => void decide(node, { action: "decline" }),
                    },
            )
          }
        />
      )}
      {view.more && <p className="text-aui-xs text-aui-muted">{gw.more}</p>}
      <Drawer
        open={handing !== null}
        title={gw.handOffTitle(handing?.name ?? "")}
        description={titleOf(corpus)}
        onClose={() => setHanding(null)}
      >
        <form
          aria-label={gw.handOffTitle(handing?.name ?? "")}
          className="flex min-w-0 flex-col gap-4"
          onSubmit={(e) => {
            e.preventDefault();
            if (!handing || !to[0]) return;
            void decide(handing, { action: "hand_off", to: to[0] }).then(
              (ok) => ok && setHanding(null),
            );
          }}
        >
          <div className="flex flex-col gap-1">
            <span className="text-aui-xs font-medium text-aui-muted">{gw.to}</span>
            <OnePerson label={gw.to} value={to} disabled={busy} onChange={setTo} />
          </div>
          <DrawerFooter>
            <button type="button" className={button} onClick={() => setHanding(null)}>
              {words.form.cancel}
            </button>
            <button type="submit" className={primary} disabled={busy || to.length === 0}>
              {gw.handOff}
            </button>
          </DrawerFooter>
        </form>
      </Drawer>
    </div>
  );
}

/**
 * The types a corpus's ontology adds to the graph, a proposal from its
 * warehouses waiting to be accepted, and, for its owner, the ontology as JSON.
 */
function TypesTab({
  corpus,
  owner,
  onChanged,
  onConflict,
}: {
  corpus: Corpus;
  owner: boolean;
  onChanged: (corpus: Corpus) => void;
  onConflict: () => void;
}) {
  const tw = words.types;
  const declared = ontologyTypes(corpus.ontology);
  const proposed = ontologyTypes(corpus.proposed_ontology);
  const [picked, setPicked] = useState<string[]>(proposed.map((t) => t.name));
  const [json, setJson] = useState(() => JSON.stringify(corpus.ontology ?? {}, null, 2));
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<string | null>(null);

  const act = async (run: () => Promise<Corpus>, done: string) => {
    setBusy(true);
    setProblem(null);
    try {
      onChanged(await run());
      toast.success(done);
    } catch (e) {
      if (conflict(e)) onConflict();
      else setProblem(message(e));
    } finally {
      setBusy(false);
    }
  };
  const save = (e: FormEvent) => {
    e.preventDefault();
    let ontology: Record<string, unknown>;
    try {
      const parsed = JSON.parse(json);
      if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) throw new Error();
      ontology = parsed;
    } catch {
      setProblem(tw.badJson);
      return;
    }
    void act(() => api.updateCorpus(corpus.name, { ontology, version: corpus.version }), tw.saved);
  };

  const typeRow = (t: OntologyType) => (
    <div className="flex min-w-0 flex-col gap-0.5">
      <span className="font-medium text-aui-sm text-aui-fg">{t.name}</span>
      {t.properties.length > 0 && (
        <span className="text-aui-xs text-aui-muted">
          {tw.properties}: {t.properties.join(", ")}
        </span>
      )}
      {t.relations.length > 0 && (
        <span className="text-aui-xs text-aui-muted">
          {tw.relations}: {t.relations.map((r) => tw.relation(r.name, r.to, r.many)).join(", ")}
        </span>
      )}
    </div>
  );

  return (
    <div className="flex min-w-0 flex-col gap-4">
      <Problem message={problem} />
      <section aria-label={tw.declared} className="flex min-w-0 flex-col gap-2">
        <div className="flex min-w-0 flex-wrap items-center justify-between gap-3">
          <h2 className="text-aui-xs font-medium text-aui-muted">{tw.declared}</h2>
          {owner && (
            <button
              type="button"
              className={button}
              disabled={busy}
              onClick={() => void act(() => api.inferOntology(corpus.name), tw.inferred)}
            >
              {tw.infer}
            </button>
          )}
        </div>
        {declared.length === 0 ? (
          <p className="text-aui-sm text-aui-muted">{tw.none}</p>
        ) : (
          <ul className={rows}>
            {declared.map((t) => (
              <li key={t.name} aria-label={t.name} className="py-2.5">
                {typeRow(t)}
              </li>
            ))}
          </ul>
        )}
      </section>
      {proposed.length > 0 && (
        <section aria-label={tw.proposed} className={`${card} flex min-w-0 flex-col gap-3`}>
          <h2 className="text-aui-xs font-medium text-aui-muted">{tw.proposed}</h2>
          <ul className="flex flex-col gap-2">
            {proposed.map((t) => (
              <li key={t.name}>
                {owner ? (
                  <label className="flex min-w-0 items-start gap-2">
                    <input
                      type="checkbox"
                      className="mt-1 accent-aui-fg"
                      aria-label={t.name}
                      checked={picked.includes(t.name)}
                      onChange={(e) =>
                        setPicked((was) =>
                          e.target.checked ? [...was, t.name] : was.filter((n) => n !== t.name),
                        )
                      }
                    />
                    {typeRow(t)}
                  </label>
                ) : (
                  typeRow(t)
                )}
              </li>
            ))}
          </ul>
          {owner && (
            <div className="flex flex-wrap gap-2">
              <button
                type="button"
                className={primary}
                disabled={busy || picked.length === 0}
                onClick={() => void act(() => api.acceptOntology(corpus.name, picked), tw.accepted)}
              >
                {tw.acceptSelected}
              </button>
              <button
                type="button"
                className={button}
                disabled={busy}
                onClick={() => void act(() => api.acceptOntology(corpus.name), tw.accepted)}
              >
                {tw.acceptAll}
              </button>
              <button
                type="button"
                className={button}
                disabled={busy}
                onClick={() => void act(() => api.discardOntology(corpus.name), tw.discarded)}
              >
                {tw.discard}
              </button>
            </div>
          )}
        </section>
      )}
      {owner && (
        <details className="min-w-0 rounded-aui border border-aui-border p-3">
          <summary className="cursor-pointer text-aui-sm text-aui-fg">{tw.editJson}</summary>
          <form
            aria-label={tw.editJson}
            className="flex min-w-0 flex-col gap-3 pt-3"
            onSubmit={save}
          >
            <Label text={tw.json}>
              <textarea
                className={`${field} min-h-64 font-aui-mono text-aui-xs`}
                spellCheck={false}
                value={json}
                onChange={(e) => setJson(e.target.value)}
              />
            </Label>
            <div>
              <button type="submit" className={primary} disabled={busy}>
                {tw.save}
              </button>
            </div>
          </form>
        </details>
      )}
    </div>
  );
}
