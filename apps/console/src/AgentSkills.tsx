import { defaultCopy } from "@humagen/components";
import { useEffect, useState } from "react";
import type {
  AgentSkillDefaults,
  AgentSkillRef,
  LibraryScope,
  LibrarySkill,
} from "../../../packages/client/src/generated/types.ts";
import { skillHref } from "./AgentDefaultSkills.tsx";
import { withLoadable } from "./AgentReviewSettings.tsx";
import { type AgentSpec, api } from "./api.ts";
import { Tag } from "./cards.tsx";
import {
  button,
  type Pickable,
  PickMany,
  Problem,
  Section,
  Segmented,
  SkeletonRows,
} from "./ui.tsx";

// One list of the skills an agent uses. Each row is a library skill and one
// choice of how it is used:
//
//   Always       its exact revision is pinned on every turn (the agent's
//                default skills, PUT /api/v1/agents/{name}/skills), at most 4.
//   When needed  its name is in the spec's skills.loadable, and a run loads
//                the latest published revision as a sub-agent (use_skill).
//
// The two are kept in different places, so the page's one Save writes both:
// the spec as a new revision, then the Always skills for that revision
// (AgentDetail). What the list offers is what the server takes:
//
//   Workspace  either choice, on any agent.
//   Project    either choice, from the agent's home project and the projects
//              above it. A When needed name is looked up again where a run is.
//   Personal   Always only, and only on the owner's private agents: a run never
//              loads a Personal skill by name.

/** At most this many skills are Always (library.MaxDefaultSkills). */
export const MAX_ALWAYS = 4;
/** The tool a When needed skill runs through. The server gives it to an agent with one. */
const USE_SKILL = "use_skill";
/** In `skills.loadable`, alone: any published skill of the run's project chain. */
export const ANY = "*";
const REPO = "repo:";

export type Owner = "workspace" | "project" | "personal";
export type Mode = "always" | "needed";
/** A published library skill the agent may use, and whose library it is in. */
export type Offer = { skill: LibrarySkill; owner: Owner; place?: string };

/** One row of the list. */
export type SkillRow = {
  /** `id:<skill id>` for a library skill, `name:<name>` for a name only. */
  key: string;
  mode: Mode;
  name: string;
  /** The revision the row stands for: the pinned one, or the one a run loads. */
  skill?: LibrarySkill;
  owner?: Owner;
  place?: string;
  /** What the row says in place of the skill's description. */
  note?: string;
  /** Its choice cannot change: any skill, a repository's, or one not found here. */
  fixed?: boolean;
};

const ownerOf = (scope: LibraryScope): Owner => scope.kind;

/**
 * The rows for the Always references and the When needed names, by name, so
 * a row keeps its place when its choice changes.
 */
export function skillRows(
  refs: AgentSkillRef[],
  loadable: string[],
  offers: Offer[],
  revisions: Map<string, LibrarySkill[]>,
  readable: boolean,
): SkillRow[] {
  const copy = defaultCopy.agentSkills;
  const rows: SkillRow[] = [];
  for (const ref of refs) {
    const offer = offers.find((o) => o.skill.id === ref.id);
    const skill =
      revisions.get(ref.id)?.find((r) => r.version === ref.version) ??
      (offer?.skill.version === ref.version ? offer.skill : undefined);
    rows.push({
      key: `id:${ref.id}`,
      mode: "always",
      name: skill?.name ?? defaultCopy.agentSkillDefaults.savedRevision,
      skill,
      owner: skill ? ownerOf(skill.scope) : undefined,
      place: offer?.place ?? skill?.scope.project,
    });
  }
  for (const name of loadable) {
    if (name === ANY) {
      rows.push({
        key: `name:${ANY}`,
        mode: "needed",
        name: copy.any,
        note: copy.anyHint,
        fixed: true,
      });
      continue;
    }
    if (name.startsWith(REPO)) {
      rows.push({ key: `name:${name}`, mode: "needed", name, note: copy.repository, fixed: true });
      continue;
    }
    // A run loads a name from its project chain, never from a person's own library.
    const offer = offers.find((o) => o.owner !== "personal" && o.skill.name === name);
    const key = offer ? `id:${offer.skill.id}` : `name:${name}`;
    if (offer && !rows.some((r) => r.key === key)) {
      rows.push({
        key,
        mode: "needed",
        name,
        skill: offer.skill,
        owner: offer.owner,
        place: offer.place,
      });
      continue;
    }
    rows.push({
      key: `name:${name}`,
      mode: "needed",
      name,
      skill: offer?.skill,
      owner: offer?.owner,
      place: offer?.place,
      note: offer || !readable ? undefined : copy.elsewhere,
      fixed: true,
    });
  }
  const last = (r: SkillRow) => (r.key === `name:${ANY}` || r.name.startsWith(REPO) ? 1 : 0);
  return rows.sort((a, b) => last(a) - last(b) || a.name.localeCompare(b.name));
}

/**
 * Why the agent's When needed skills cannot run, or null when they can. The
 * server gives use_skill to an agent with a When needed skill, and two things
 * still take it away on every turn: the action policy that holds the agent
 * forbids calling agents (`callAgents`, its effective level), or an Always
 * skill limits the turn's tools to a list without use_skill. The row `except`
 * does not count: making it When needed takes its limit away.
 */
export function neededOff(
  callAgents: string | undefined,
  rows: SkillRow[],
  except?: string,
): string | null {
  const copy = defaultCopy.agentSkills;
  if (callAgents === "never") return copy.offByPolicy;
  const limit = rows.find(
    (r) =>
      r.mode === "always" &&
      r.key !== except &&
      r.skill?.tools !== undefined &&
      !r.skill.tools.includes(USE_SKILL),
  );
  return limit ? copy.offByAlways(limit.name) : null;
}

/**
 * The library an agent homed in `home` may take skills from: the projects of
 * its home chain, nearest first, then the workspace, then the reader's own
 * Personal skills when the home is the reader's private project. Each skill
 * once, at its latest published revision. Null when the reader may not read
 * projects.
 */
async function readLibrary(home: string): Promise<Offer[] | null> {
  const me = await api.me();
  if (!me.permissions.includes("projects:read")) return null;
  const projects: { scope: LibraryScope; owner: Owner; place?: string }[] = [];
  const personal: typeof projects = [];
  let at = home.replace(/^~/, "");
  const all = at ? await api.projects() : [];
  const seen = new Set<string>();
  for (let depth = 0; at && depth < 32 && !seen.has(at); depth++) {
    seen.add(at);
    const project = all.find((p) => p.name === at);
    if (!project) break;
    if (project.personal_owner) {
      if (project.personal_owner === me.principal.subject)
        personal.push({ scope: { kind: "personal" }, owner: "personal" });
      break;
    }
    projects.push({
      scope: { kind: "project", project: project.name },
      owner: "project",
      place: project.title || project.name,
    });
    at = project.parent ?? "";
  }
  const chain = [
    ...projects,
    { scope: { kind: "workspace" } as LibraryScope, owner: "workspace" as const },
    ...personal,
  ];
  const lists = await Promise.all(
    chain.map((c) => api.librarySkills(c.scope).then((rows) => rows.map((row) => ({ row, c })))),
  );
  const flat = lists.flat();
  // A row is a skill's latest revision. A draft stands for the newest
  // revision before it that was published, if any was.
  const published = new Map<string, LibrarySkill>();
  await Promise.all(
    flat
      .filter(({ row }) => !row.published_at)
      .slice(0, 32)
      .map(({ row }) =>
        api
          .librarySkill(row.id)
          .then((revisions) => {
            const newest = revisions
              .filter((r) => r.published_at)
              .sort((a, b) => b.version - a.version)[0];
            if (newest) published.set(row.id, newest);
          })
          .catch(() => {}),
      ),
  );
  return flat.flatMap(({ row, c }) => {
    const skill = row.published_at ? row : published.get(row.id);
    return skill ? [{ skill, owner: c.owner, place: c.place }] : [];
  });
}

/** The agent's Always skills as saved and as changed, which the page's Save writes. */
export type AlwaysSkills = {
  saved: AgentSkillDefaults | null;
  refs: AgentSkillRef[];
  setRefs: (refs: AgentSkillRef[]) => void;
  /** Changed from what was saved. */
  dirty: boolean;
  /** Kept for an earlier revision of the agent: turns stop until they are kept again. */
  stale: boolean;
  problem: string | null;
  busy: boolean;
  reset: () => void;
  /**
   * Save them for the agent's revision `rev`: null when saved, else why the
   * server refused. A refusal keeps what was picked and reads what is saved
   * again, so the next try sends its current version. `quiet` leaves the
   * reason for the caller to say.
   */
  save: (rev: number, quiet?: boolean) => Promise<string | null>;
  /**
   * After the agent was put back as revision `rev`, keep the skills that were
   * kept for revision `before` again, for `rev`, so its turns go on. What was
   * picked stays.
   */
  rekeep: (before: number, rev: number) => Promise<void>;
};

/** The Always skills of a saved agent (none for a new one). */
export function useAlwaysSkills(agent: string | null, agentRevision?: number): AlwaysSkills {
  const copy = defaultCopy.agentSkills;
  const [saved, setSaved] = useState<AgentSkillDefaults | null>(null);
  const [refs, setRefs] = useState<AgentSkillRef[]>([]);
  const [problem, setProblem] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    setSaved(null);
    setRefs([]);
    setProblem(null);
    if (!agent) return;
    let live = true;
    api
      .agentSkillDefaults(agent)
      .then((bindings) => {
        if (!live) return;
        setSaved(bindings);
        setRefs(bindings.skills);
      })
      .catch((e) => {
        if (live) setProblem(e instanceof Error ? e.message : copy.failed);
      });
    return () => {
      live = false;
    };
  }, [agent, copy.failed]);
  const dirty = !!saved && JSON.stringify(refs) !== JSON.stringify(saved.skills);
  const stale =
    !!saved &&
    saved.skills.length > 0 &&
    agentRevision !== undefined &&
    saved.agent_revision < agentRevision;
  // What is saved, read again; what was picked stays.
  const reread = async () => {
    if (!agent) return null;
    try {
      const fresh = await api.agentSkillDefaults(agent);
      // Replay our edits on the current list. Another editor's additions,
      // removals and changed pins win if both changed the same skill.
      if (saved) {
        const old = new Map(saved.skills.map((ref) => [ref.id, ref.version]));
        const chosen = new Map(refs.map((ref) => [ref.id, ref.version]));
        const current = new Set(fresh.skills.map((ref) => ref.id));
        setRefs([
          ...fresh.skills.flatMap((ref) => {
            if (old.get(ref.id) !== ref.version) return [ref];
            const version = chosen.get(ref.id);
            return version === undefined ? [] : [{ ...ref, version }];
          }),
          ...refs.filter((ref) => !old.has(ref.id) && !current.has(ref.id)),
        ]);
      }
      setSaved(fresh);
      return fresh;
    } catch {
      return null;
    }
  };
  const save = async (rev: number, quiet = false) => {
    if (!agent || !saved) return copy.saveFailed;
    setBusy(true);
    setProblem(null);
    try {
      const next = await api.setAgentSkillDefaults(agent, {
        agent_revision: rev,
        version: saved.version,
        skills: refs,
      });
      setSaved(next);
      setRefs(next.skills);
      return null;
    } catch (e) {
      const why = e instanceof Error ? e.message : copy.saveFailed;
      if (!quiet) setProblem(why);
      // A version that moved on, or a list another person changed, is read
      // again, so trying again can succeed.
      await reread();
      return why;
    } finally {
      setBusy(false);
    }
  };
  const rekeep = async (before: number, rev: number) => {
    if (!agent) return;
    const fresh = await reread();
    if (!fresh || fresh.skills.length === 0 || fresh.agent_revision !== before) return;
    try {
      setSaved(
        await api.setAgentSkillDefaults(agent, {
          agent_revision: rev,
          version: fresh.version,
          skills: fresh.skills,
        }),
      );
    } catch {
      // Skills says they were kept for an earlier revision, and offers Keep.
    }
  };
  const reset = () => {
    if (saved) setRefs(saved.skills);
    setProblem(null);
  };
  return { saved, refs, setRefs, dirty, stale, problem, busy, reset, save, rekeep };
}

/**
 * The agent's Skills: one list with search and Add, as Knowledge has. Each
 * row shows whose library the skill is in, its version, and whether it is
 * used Always or When needed. Changes wait for the page's Save.
 */
export function AgentSkills({
  spec,
  saved,
  home = "",
  editable,
  canWrite,
  agentRevision,
  always,
  onChange,
}: {
  spec: AgentSpec;
  /** The spec as saved, which a list changed back returns to. */
  saved?: AgentSpec;
  /** The project the agent is homed in. */
  home?: string;
  /** The spec may change: When needed skills. */
  editable: boolean;
  /** The Always skills may change. */
  canWrite: boolean;
  agentRevision?: number;
  /** A saved agent's Always skills; null for a new agent. */
  always: AlwaysSkills | null;
  onChange: (next: AgentSpec) => void;
}) {
  const copy = defaultCopy.agentSkills;
  const [offers, setOffers] = useState<Offer[] | null>(null);
  const [readable, setReadable] = useState(true);
  const [problem, setProblem] = useState<string | null>(null);
  const [revisions, setRevisions] = useState<Map<string, LibrarySkill[]>>(new Map());
  useEffect(() => {
    let live = true;
    setProblem(null);
    setOffers(null);
    readLibrary(home)
      .then((found) => {
        if (!live) return;
        setReadable(found !== null);
        setOffers(found ?? []);
      })
      .catch((e) => {
        if (!live) return;
        setProblem(e instanceof Error ? e.message : copy.failed);
        setOffers([]);
      });
    return () => {
      live = false;
    };
  }, [home, copy.failed]);

  const refs = always?.refs ?? [];
  // The exact revision each Always skill is pinned to, which may be older
  // than the one the library offers now.
  const refIds = refs.map((r) => r.id).join(",");
  useEffect(() => {
    const ids = refIds ? refIds.split(",") : [];
    const missing = ids.filter((id) => !revisions.has(id));
    if (!missing.length) return;
    let live = true;
    Promise.all(
      missing.map((id) =>
        api
          .librarySkill(id)
          .then((r) => [id, r] as const)
          .catch(() => [id, [] as LibrarySkill[]] as const),
      ),
    ).then((pairs) => {
      if (live) setRevisions((known) => new Map([...known, ...pairs]));
    });
    return () => {
      live = false;
    };
  }, [refIds, revisions]);

  // Whether the action policy that holds every run of a saved agent lets it
  // call agents, which a When needed skill is. Unread, nothing is said.
  const agent = saved?.name ?? "";
  const [callAgents, setCallAgents] = useState<string | undefined>();
  useEffect(() => {
    setCallAgents(undefined);
    if (!agent) return;
    let live = true;
    api
      .actionPolicy("agent", agent)
      .then((p) => {
        if (live) setCallAgents(p.effective?.call_agents?.level);
      })
      .catch(() => {});
    return () => {
      live = false;
    };
  }, [agent]);

  const loadable = spec.skills?.loadable ?? [];
  const anyOn = loadable.includes(ANY);
  const canSpec = editable;
  const canAlways = !!always?.saved && canWrite;
  const rows = skillRows(refs, loadable, offers ?? [], revisions, readable);
  const room = canAlways && refs.length < MAX_ALWAYS;
  const off = neededOff(callAgents, rows);

  const write = (nextRefs: AgentSkillRef[], nextNames: string[]) => {
    if (always && nextRefs !== refs) always.setRefs(nextRefs);
    if (nextNames !== loadable) onChange(withLoadable(spec, nextNames, saved));
  };
  // How a skill picked from the library is used: When needed where it can be,
  // since Always costs every turn.
  const addedAs = (o: Offer): Mode | null => {
    if (o.owner === "personal" || anyOn || !canSpec || off) return room ? "always" : null;
    return "needed";
  };
  const offered: Pickable[] = (offers ?? [])
    .filter(
      (o) =>
        !rows.some((r) => r.key === `id:${o.skill.id}`) &&
        !(o.owner !== "personal" && loadable.includes(o.skill.name)) &&
        addedAs(o) !== null,
    )
    .map((o) => ({
      value: `id:${o.skill.id}`,
      label: o.skill.name,
      hint: [copy.owners[o.owner], o.skill.description].filter(Boolean).join(" · "),
    }))
    .sort((a, b) => a.label.localeCompare(b.label));
  if (canSpec && readable && !anyOn && !off)
    offered.push({ value: `name:${ANY}`, label: copy.any, hint: copy.anyHint });

  const pick = (next: string[]) => {
    const keys = rows.map((r) => r.key);
    let nextRefs = refs;
    let nextNames = loadable;
    for (const key of keys.filter((k) => !next.includes(k))) {
      const row = rows.find((r) => r.key === key);
      if (row?.mode === "always" && canAlways)
        nextRefs = nextRefs.filter((r) => `id:${r.id}` !== key);
      if (row?.mode === "needed" && canSpec)
        nextNames = nextNames.filter((n) => n !== (key === `name:${ANY}` ? ANY : row.name));
    }
    for (const key of next.filter((k) => !keys.includes(k))) {
      if (key === `name:${ANY}`) {
        // Any skill covers every name, which it may not be listed with.
        nextNames = [ANY, ...nextNames.filter((n) => n.startsWith(REPO))];
        continue;
      }
      const offer = offers?.find((o) => `id:${o.skill.id}` === key);
      if (!offer) continue;
      if (addedAs(offer) === "always")
        nextRefs = [...nextRefs, { id: offer.skill.id, version: offer.skill.version }];
      else if (!nextNames.includes(offer.skill.name)) nextNames = [...nextNames, offer.skill.name];
    }
    write(nextRefs, nextNames);
  };
  const choose = (row: SkillRow, mode: Mode) => {
    if (mode === row.mode || !row.skill) return;
    if (mode === "always")
      write(
        [...refs, { id: row.skill.id, version: row.skill.version }],
        loadable.filter((n) => n !== row.name),
      );
    else
      write(
        refs.filter((r) => `id:${r.id}` !== row.key),
        anyOn || loadable.includes(row.name) ? loadable : [...loadable, row.name],
      );
  };

  const aside = (key: string) => {
    const row = rows.find((r) => r.key === key);
    if (!row) return null;
    const changeable = !row.fixed && (canSpec || canAlways);
    const alwaysWhyNot =
      row.mode === "always"
        ? undefined
        : !always
          ? copy.saveFirst
          : refs.length >= MAX_ALWAYS
            ? copy.full
            : undefined;
    // Making this row When needed takes its own tool limit away.
    const rowOff = neededOff(callAgents, rows, row.key);
    const neededWhyNot =
      row.mode === "needed"
        ? undefined
        : row.owner === "personal"
          ? copy.personalOnly
          : anyOn
            ? copy.covered
            : (rowOff ?? undefined);
    return (
      <>
        {row.owner && (
          <span title={row.owner === "project" ? row.place : undefined} className="flex">
            <Tag>{copy.owners[row.owner]}</Tag>
          </span>
        )}
        {row.skill && (
          <a
            className="whitespace-nowrap rounded-aui-sm text-aui-xs text-aui-muted underline-offset-2 hover:text-aui-fg hover:underline focus-visible:outline-2 focus-visible:outline-aui-accent"
            href={skillHref(row.skill, row.skill.id, row.skill.version)}
            target="_blank"
            rel="noreferrer"
            aria-label={defaultCopy.agentSkillDefaults.inspect(row.name, row.skill.version)}
          >
            {defaultCopy.agentSkillDefaults.version(row.skill.version)}
          </a>
        )}
        {changeable ? (
          <Segmented<Mode>
            label={copy.use(row.name)}
            value={row.mode}
            options={[
              {
                id: "always",
                label: copy.always,
                disabled: row.mode !== "always" && (!canAlways || !canSpec || !room),
                title: alwaysWhyNot,
              },
              {
                id: "needed",
                label: copy.needed,
                disabled:
                  row.mode !== "needed" &&
                  (!canSpec || !canAlways || row.owner === "personal" || anyOn || !!rowOff),
                title: neededWhyNot,
              },
            ]}
            onChange={(mode) => choose(row, mode)}
          />
        ) : (
          <span className="whitespace-nowrap px-2.5 text-aui-xs text-aui-muted">
            {row.mode === "always" ? copy.always : copy.needed}
          </span>
        )}
      </>
    );
  };

  const loading = offers === null || (!!always && !always.saved && !always.problem);
  return (
    <Section title={copy.title} hint={copy.hint}>
      <Problem message={problem ?? always?.problem ?? null} />
      {!readable && <p className="text-aui-xs text-aui-muted">{copy.unreadable}</p>}
      {off && rows.some((r) => r.mode === "needed") && <p className="text-aui-sm">{off}</p>}
      {always?.stale && !always.dirty && (
        <div className="flex flex-wrap items-center gap-3">
          <p className="text-aui-sm">{copy.stale}</p>
          {canAlways && agentRevision !== undefined && (
            <button
              type="button"
              className={button}
              disabled={always.busy}
              onClick={() => void always.save(agentRevision)}
            >
              {copy.keep}
            </button>
          )}
        </div>
      )}
      {loading ? (
        <SkeletonRows count={3} />
      ) : (
        <PickMany
          label={copy.title}
          add={copy.add}
          disabled={!(canSpec || canAlways)}
          empty={copy.empty}
          value={rows.map((r) => r.key)}
          options={[
            ...rows.map((r) => ({
              value: r.key,
              label: r.name,
              hint: r.note ?? r.skill?.description,
            })),
            ...offered,
          ]}
          aside={aside}
          onChange={pick}
        />
      )}
    </Section>
  );
}
