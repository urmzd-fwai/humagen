import { defaultCopy } from "@humagen/components";
import { CheckIcon, XIcon } from "@humagen/renderweb";
import { type ReactNode, useEffect, useRef, useState } from "react";
import { ApiError, type Note } from "./api.ts";
import { ago, daysAgo } from "./format.ts";
import { boxedRows, Empty, Presence, Problem, SearchField, Section, Segmented } from "./ui.tsx";

export type Kind = NonNullable<Note["kind"]>;

/** The kinds a note may be, in the order the document lists them, each with its heading. */
const KINDS: { kind: Kind | "other"; heading: string; add: string }[] = [
  { kind: "decision", heading: "Decisions", add: "Add a decision" },
  { kind: "fact", heading: "Facts", add: "Add a fact" },
  { kind: "preference", heading: "Preferences", add: "Add a preference" },
  { kind: "person", heading: "People", add: "Add a person" },
  { kind: "risk", heading: "Risks", add: "Add a risk" },
  { kind: "other", heading: "Notes", add: "Add a note" },
];

const kindOf = (n: Note): Kind | "other" => n.kind ?? "other";

/** What a note is as a row: the same note, kept or changed, is another row. */
const rowKey = (n: Note) => `${n.id}:${n.status}:${n.text}`;

/** What a memory document does to its notes, wherever they are kept. */
export interface MemoryAccess {
  add: (text: string, kind?: Kind) => Promise<unknown>;
  edit: (n: Note, text: string) => Promise<unknown>;
  /** Forget a note, or discard a proposal. */
  remove: (n: Note) => Promise<unknown>;
  /** Keep a proposal. */
  keep: (n: Note) => Promise<unknown>;
}

/**
 * Notes as one document a person reads and edits in place: what is kept,
 * under a heading for each kind (Decisions, Facts, People...), each note a
 * line that saves when it is changed and left, and a line at the end of each
 * heading to add another. The Journal shows the same notes by the day they
 * were written. Proposals wait on top, each kept or discarded on its own
 * line; one that changes or forgets a note says so. Search narrows both,
 * since a memory grows.
 *
 * A note that arrives rises in, and one that leaves (forgotten, discarded or
 * kept) closes up, so a person sees where it went. The first read draws
 * everything still.
 */
export function MemoryDocument({
  notes,
  canWrite,
  access,
  onChanged,
}: {
  notes: Note[];
  canWrite: boolean;
  access: MemoryAccess;
  /** Read the notes again after a change. */
  onChanged: () => void;
}) {
  const [view, setView] = useState<"notes" | "journal">("notes");
  const [query, setQuery] = useState("");
  const [problem, setProblem] = useState("");
  // The rows on their way out, while the change is made.
  const [leaving, setLeaving] = useState<ReadonlySet<string>>(new Set());
  // The rows that arrived with the last read: they rise in.
  const [last, setLast] = useState(notes);
  const [fresh, setFresh] = useState<ReadonlySet<string>>(new Set());
  if (notes !== last) {
    const before = new Set(last.map(rowKey));
    setLast(notes);
    setFresh(
      last.length === 0 ? new Set() : new Set(notes.map(rowKey).filter((k) => !before.has(k))),
    );
  }
  // A row that left the notes is no longer leaving.
  useEffect(() => {
    setLeaving((cur) => {
      const ids = new Set(notes.map((n) => n.id));
      const next = new Set([...cur].filter((id) => ids.has(id)));
      return next.size === cur.size ? cur : next;
    });
  }, [notes]);

  const q = query.trim().toLowerCase();
  const matches = (n: Note) =>
    !q || [n.text, n.by_name ?? "", n.source_name ?? ""].join(" ").toLowerCase().includes(q);
  const kept = notes.filter((n) => n.status === "approved");
  const proposed = notes.filter((n) => n.status === "pending" && matches(n));
  const shown = kept.filter(matches);
  const byId = new Map(kept.map((n) => [n.id, n]));

  const failed = (what: string) => (e: unknown) =>
    setProblem(e instanceof ApiError ? e.message : what);
  /** Whether the server kept it: a refused edit or add says why, and is not shown as kept. */
  const settled = (done: Promise<unknown>, what: string) =>
    done.then(
      () => {
        onChanged();
        return true;
      },
      (e: unknown) => {
        failed(what)(e);
        // A conflict may mean another person changed the note.
        if (e instanceof ApiError && e.status === 409) onChanged();
        return false;
      },
    );
  const save = (n: Note, text: string) => {
    setProblem("");
    return settled(access.edit(n, text), "The note could not be saved.");
  };
  const add = (kind: Kind | "other", text: string) => {
    setProblem("");
    return settled(
      access.add(text, kind === "other" ? undefined : kind),
      "The note could not be saved.",
    );
  };
  // The row starts to leave at once; it comes back if the change fails.
  const away = (n: Note, change: (n: Note) => Promise<unknown>, what: string) => {
    setProblem("");
    setLeaving((cur) => new Set(cur).add(n.id));
    // The list is read again once the row has closed, so its leaving is seen.
    Promise.all([change(n), new Promise((done) => setTimeout(done, leaveMs()))])
      .then(onChanged)
      .catch((e: unknown) => {
        setLeaving((cur) => {
          const next = new Set(cur);
          next.delete(n.id);
          return next;
        });
        failed(what)(e);
      });
  };
  const remove = (n: Note) => away(n, access.remove, "The note could not be removed.");
  const keep = (n: Note) => away(n, access.keep, "The note could not be kept.");
  const row = (n: Note) => ({
    leaving: leaving.has(n.id),
    arriving: fresh.has(rowKey(n)),
  });

  return (
    <div className="flex flex-col gap-8">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <SearchField
          label="Search memory"
          placeholder={kept.length ? `Search ${kept.length} notes` : "Search notes"}
          className="w-72 min-w-0 max-w-full"
          value={query}
          onChange={setQuery}
        />
        <Segmented
          label="Show"
          value={view}
          options={[
            { id: "notes", label: "Notes" },
            { id: "journal", label: "Journal" },
          ]}
          onChange={setView}
        />
      </div>
      <Problem message={problem} />

      {/* The section rises in with its first proposal and fades out after its last. */}
      <Presence when={proposed.length > 0} ms={110}>
        {(going) => (
          <div
            data-leaving={going || undefined}
            className={`humagen-note ${proposed.length > 0 && !proposed.every((n) => fresh.has(rowKey(n))) ? "[animation:none]" : ""}`}
          >
            <Section
              title="Proposed"
              count={proposed.length}
              hint="Not used until someone keeps it."
            >
              <ul className={boxedRows}>
                {proposed.map((n) => (
                  <ProposalLine
                    key={rowKey(n)}
                    note={n}
                    replaces={n.replaces ? byId.get(n.replaces) : undefined}
                    editable={canWrite}
                    {...row(n)}
                    onKeep={() => keep(n)}
                    onDiscard={() => remove(n)}
                  />
                ))}
              </ul>
            </Section>
          </div>
        )}
      </Presence>

      {/* The two views are one document read two ways: the swap fades. */}
      <div key={view} className="humagen-fade">
        {view === "notes" ? (
          <div className="flex flex-col gap-6">
            {KINDS.map(({ kind, heading, add: addLabel }) => {
              const rows = shown.filter((n) => kindOf(n) === kind);
              // A heading with nothing under it shows only where a note can be added,
              // and never while searching.
              if (rows.length === 0 && (q || !canWrite)) return null;
              return (
                <section key={kind} aria-label={heading} className="flex flex-col gap-1">
                  <h3 className="text-aui-sm font-medium text-aui-fg">{heading}</h3>
                  <ul className="flex flex-col">
                    {rows.map((n) => (
                      <NoteLine
                        key={rowKey(n)}
                        note={n}
                        editable={canWrite}
                        {...row(n)}
                        onSave={(text) => save(n, text)}
                        onRemove={() => remove(n)}
                      />
                    ))}
                    {canWrite && !q && <AddLine label={addLabel} onAdd={(t) => add(kind, t)} />}
                  </ul>
                </section>
              );
            })}
            {q && shown.length === 0 && proposed.length === 0 && (
              <Empty inline title={`No note matches “${query.trim()}”.`} />
            )}
          </div>
        ) : (
          <Journal
            notes={shown}
            query={query.trim()}
            editable={canWrite}
            row={row}
            onSave={save}
            onRemove={remove}
          />
        )}
      </div>
    </div>
  );
}

/**
 * How long a row takes to leave: the shared row length (--humagen-dur), or
 * nothing with motion reduced, where it only fades.
 */
function leaveMs(): number {
  if (
    typeof window === "undefined" ||
    window.matchMedia?.("(prefers-reduced-motion: reduce)").matches
  )
    return 0;
  const value = getComputedStyle(document.documentElement).getPropertyValue("--humagen-dur").trim();
  const ms = value.endsWith("ms") ? Number.parseFloat(value) : Number.parseFloat(value) * 1000;
  return Number.isFinite(ms) ? ms : 0;
}

/** Today, Yesterday, or the date, for the heading a journal entry sits under. */
function dayOf(iso: string, now: Date): string {
  const days = daysAgo(iso, now.getTime());
  if (days <= 0) return "Today";
  if (days === 1) return "Yesterday";
  return new Date(iso).toLocaleDateString(undefined, {
    month: "long",
    day: "numeric",
    ...(new Date(iso).getFullYear() === now.getFullYear() ? {} : { year: "numeric" }),
  });
}

/** The same notes by the day they were written or last changed, newest first, each with its kind. */
function Journal({
  notes,
  query,
  editable,
  row,
  onSave,
  onRemove,
}: {
  notes: Note[];
  query: string;
  editable: boolean;
  row: (n: Note) => { leaving: boolean; arriving: boolean };
  onSave: (n: Note, text: string) => Promise<boolean>;
  onRemove: (n: Note) => void;
}) {
  const now = new Date();
  // Sorted by the time it is filed under, so each day is one group.
  const when = (n: Note) => n.edited_at ?? n.at;
  const sorted = [...notes].sort((a, b) => Date.parse(when(b)) - Date.parse(when(a)));
  const days: { day: string; rows: Note[] }[] = [];
  for (const n of sorted) {
    const day = dayOf(when(n), now);
    const last = days[days.length - 1];
    if (last?.day === day) last.rows.push(n);
    else days.push({ day, rows: [n] });
  }
  if (days.length === 0)
    return <Empty inline title={query ? `No note matches “${query}”.` : "Nothing written yet."} />;
  return (
    <div className="flex flex-col gap-6">
      {days.map(({ day, rows }) => (
        <section key={day} aria-label={day} className="flex flex-col gap-1">
          <h3 className="text-aui-sm font-medium text-aui-fg">{day}</h3>
          <ul className="flex flex-col">
            {rows.map((n) => (
              <NoteLine
                key={rowKey(n)}
                note={n}
                editable={editable}
                {...row(n)}
                tag={KINDS.find((k) => k.kind === kindOf(n))?.heading}
                onSave={(text) => onSave(n, text)}
                onRemove={() => onRemove(n)}
              />
            ))}
          </ul>
        </section>
      ))}
    </div>
  );
}

/**
 * A row of a list that arrives and leaves: it rises in when `arriving`, and
 * when `leaving` it fades while its height closes, so the rows under it move
 * up rather than jump (`humagen-row` in styles.css).
 */
function Row({
  arriving,
  leaving,
  label,
  children,
}: {
  arriving: boolean;
  leaving: boolean;
  label?: string;
  children: ReactNode;
}) {
  return (
    <li
      aria-label={label}
      data-leaving={leaving || undefined}
      inert={leaving || undefined}
      className={`humagen-row ${arriving ? "humagen-enter" : ""}`}
    >
      {children}
    </li>
  );
}

/** A proposal: what it would add, change or forget, with Keep and Discard. */
function ProposalLine({
  note,
  replaces,
  editable,
  arriving,
  leaving,
  onKeep,
  onDiscard,
}: {
  note: Note;
  /** The note it changes or forgets, while it is kept. */
  replaces?: Note;
  editable: boolean;
  arriving: boolean;
  leaving: boolean;
  onKeep: () => void;
  onDiscard: () => void;
}) {
  const words = defaultCopy.memoryKeeping.proposal;
  const what = note.forget ? words.forget : note.replaces ? words.change : "";
  return (
    <Row arriving={arriving} leaving={leaving}>
      <div className="flex items-start gap-2 px-3 py-2">
        <Bullet />
        <span className="flex min-w-0 flex-1 flex-col gap-0.5 wrap-anywhere text-aui-sm text-aui-fg">
          <span>
            {what && <span className="mr-2 font-medium">{what}</span>}
            <span className={note.forget ? "text-aui-muted line-through" : ""}>{note.text}</span>
          </span>
          {replaces && !note.forget && (
            <span className="text-aui-xs text-aui-muted">
              {words.was}: {replaces.text}
            </span>
          )}
          <Meta note={note} />
        </span>
        {editable && (
          <span className="flex shrink-0 gap-1">
            <IconButton label={`Keep: ${what ? `${what} ` : ""}${note.text}`} onClick={onKeep}>
              <CheckIcon size={14} />
            </IconButton>
            <IconButton
              label={`Discard: ${what ? `${what} ` : ""}${note.text}`}
              onClick={onDiscard}
            >
              <XIcon size={14} />
            </IconButton>
          </span>
        )}
      </div>
    </Row>
  );
}

/** One note as a bullet whose text is edited where it stands, saved when it is left changed. */
function NoteLine({
  note,
  editable,
  tag,
  arriving,
  leaving,
  onSave,
  onRemove,
}: {
  note: Note;
  editable: boolean;
  /** Its kind, where the list does not already say it. */
  tag?: string;
  arriving: boolean;
  leaving: boolean;
  /** Save the new text; false when the server refused it. */
  onSave: (text: string) => Promise<boolean>;
  onRemove: () => void;
}) {
  const [text, setText] = useState(note.text);
  // Escape puts the text back, and the blur that follows saves nothing.
  const cancelled = useRef(false);
  const commit = () => {
    if (cancelled.current) {
      cancelled.current = false;
      return;
    }
    const next = text.trim();
    if (!next) setText(note.text);
    else if (next !== note.text)
      // A refused edit goes back to what is kept, so the line never shows what was not saved.
      void onSave(next).then((ok) => !ok && setText(note.text));
  };
  return (
    <Row arriving={arriving} leaving={leaving}>
      <div className="group flex items-start gap-2 rounded-aui py-0.5 pl-1 hover:bg-aui-hover/50">
        <Bullet />
        <span className="flex min-w-0 flex-1 items-center gap-3">
          {editable ? (
            <textarea
              rows={1}
              aria-label="Note"
              className="w-full min-w-0 resize-none field-sizing-content rounded-aui-sm bg-transparent px-1 py-0.5 text-aui-sm text-aui-fg outline-none focus-visible:bg-aui-bg focus-visible:outline-2 focus-visible:outline-aui-accent"
              value={text}
              maxLength={300}
              onChange={(e) => setText(e.target.value)}
              onBlur={commit}
              onKeyDown={(e) => {
                if (e.key === "Enter" && !e.nativeEvent.isComposing) {
                  e.preventDefault();
                  e.currentTarget.blur();
                }
                if (e.key === "Escape") {
                  cancelled.current = true;
                  setText(note.text);
                  e.currentTarget.blur();
                }
              }}
            />
          ) : (
            <span className="wrap-anywhere px-1 py-0.5 text-aui-sm text-aui-fg">{note.text}</span>
          )}
          {/* Who wrote it and when, at the line's end on hover or focus: the list reads as one document. */}
          <span className="shrink-0 opacity-0 transition-opacity group-focus-within:opacity-100 group-hover:opacity-100 motion-reduce:transition-none max-sm:hidden">
            <Meta note={note} tag={tag} />
          </span>
        </span>
        {editable && (
          <span className="opacity-0 transition-opacity group-focus-within:opacity-100 group-hover:opacity-100 pointer-coarse:opacity-100">
            <IconButton label={`Forget: ${note.text}`} onClick={onRemove}>
              <XIcon size={14} />
            </IconButton>
          </span>
        )}
      </div>
    </Row>
  );
}

/** The last line under a heading: type a new note there and press Enter. */
function AddLine({ label, onAdd }: { label: string; onAdd: (text: string) => Promise<boolean> }) {
  const [text, setText] = useState("");
  const [busy, setBusy] = useState(false);
  return (
    <li className="flex items-start gap-2 py-0.5 pl-1">
      <Bullet faint />
      <input
        aria-label={label}
        placeholder={label}
        className="w-full min-w-0 rounded-aui-sm bg-transparent px-1 py-0.5 text-aui-sm text-aui-fg outline-none placeholder:text-aui-muted focus-visible:bg-aui-bg focus-visible:outline-2 focus-visible:outline-aui-accent"
        value={text}
        maxLength={300}
        onChange={(e) => setText(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === "Enter" && text.trim() && !busy) {
            // Cleared once it is kept: a refused note stays to be tried again.
            const sent = text.trim();
            setBusy(true);
            void onAdd(sent).then((ok) => {
              setBusy(false);
              if (ok) setText((now) => (now.trim() === sent ? "" : now));
            });
          }
          if (e.key === "Escape") setText("");
        }}
      />
    </li>
  );
}

/** Who wrote a note and when, and where it came from, quietly under it. */
function Meta({ note, tag }: { note: Note; tag?: string }) {
  const parts: ReactNode[] = [];
  if (tag) parts.push(tag);
  if (note.by_name) parts.push(note.by_name);
  parts.push(ago(note.edited_at ?? note.at));
  if (note.source_name)
    parts.push(
      note.source_url ? (
        <a className="underline hover:text-aui-fg" href={note.source_url}>
          {note.source_name}
        </a>
      ) : (
        note.source_name
      ),
    );
  return (
    // Each fact a field of its own, apart by spacing (DES-002).
    <span className="flex gap-x-3 whitespace-nowrap text-aui-2xs text-aui-muted">
      {parts.map((p, i) => (
        // biome-ignore lint/suspicious/noArrayIndexKey: the facts keep their order
        <span key={i}>{p}</span>
      ))}
    </span>
  );
}

function Bullet({ faint = false }: { faint?: boolean }) {
  return (
    <span
      aria-hidden
      className={`mt-[11px] size-1.5 shrink-0 rounded-full ${faint ? "bg-aui-muted/40" : "bg-aui-muted"}`}
    />
  );
}

function IconButton({
  label,
  onClick,
  children,
}: {
  label: string;
  onClick: () => void;
  children: ReactNode;
}) {
  return (
    <button
      type="button"
      aria-label={label}
      title={label}
      className="inline-flex size-7 items-center justify-center rounded-aui text-aui-muted hover:bg-aui-hover hover:text-aui-fg focus-visible:outline-2 focus-visible:outline-aui-accent pointer-coarse:size-11"
      onClick={onClick}
    >
      {children}
    </button>
  );
}
