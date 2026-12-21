import { defaultCopy } from "@humagen/components";
import {
  CodeIcon,
  CopyIcon,
  LayersIcon,
  MonitorIcon,
  PlusIcon,
  RefreshIcon,
  TerminalIcon,
  XIcon,
} from "@humagen/renderweb";
import { NativeSelect, NativeSelectOption } from "@humagen/renderweb/ui/native-select";
import { Drawer, DrawerFooter } from "@humagen/web";
import { type FormEvent, useEffect, useRef, useState } from "react";
import type {
  Computer,
  ComputerClass,
  ComputerInput,
  SessionComputers,
} from "../../../packages/client/src/generated/types.ts";
import { ApiError, call } from "./api.ts";
import { ComputerStream } from "./ComputerStream.tsx";
import { Pill } from "./cards.tsx";
import {
  type Connection,
  computerPath,
  computerSelection,
  connectAddress,
  connection,
  nextTab,
  sshCommand,
  validTab,
} from "./computer.ts";
import { usePrivateWork } from "./privateWork.tsx";
import { useSessionOptions } from "./sessionOptions.ts";
import {
  button,
  Empty,
  field,
  Label,
  Menu,
  menuRow,
  moveChoice,
  Problem,
  primary,
  SkeletonRows,
  tabItem,
  tabStrip,
  useStrip,
} from "./ui.tsx";
import type { WorkbenchTabProps } from "./workbench.ts";

const words = defaultCopy.computers;
const tool =
  "inline-flex size-10 shrink-0 items-center justify-center rounded-aui text-aui-muted hover:text-aui-fg hover:bg-aui-hover focus-visible:outline-2 focus-visible:outline-aui-accent disabled:opacity-50";
const message = (err: unknown) => (err instanceof ApiError ? err.message : words.failed);
const describe = (c: ComputerClass) =>
  words.resources(c.name, c.cpuMillis / 1000, c.memoryMiB, c.diskMiB, c.pids);
const icons = { desktop: MonitorIcon, browser: LayersIcon, terminal: TerminalIcon, ssh: CodeIcon };
const kinds: Connection[] = ["desktop", "browser", "terminal", "ssh"];

export function WorkbenchComputers({ thread, canPost, selection, onSelection }: WorkbenchTabProps) {
  if (!canPost) return <Empty inline title={words.restricted} />;
  return (
    <MyComputers key={thread} thread={thread} selection={selection} onSelection={onSelection} />
  );
}

// Private activity never enters the conversation's manual activity store.
// Read the owner's list before opening a deep link, even on reload.
function MyComputers({
  thread,
  selection,
  onSelection,
}: Pick<WorkbenchTabProps, "thread" | "selection" | "onSelection">) {
  const { open, side } = usePrivateWork();
  const path = computerPath(thread);
  const [classes, setClasses] = useState<ComputerClass[]>([]);
  const [computers, setComputers] = useState<Computer[]>();
  const [problem, setProblem] = useState<string | null>(null);
  const [refresh, setRefresh] = useState(0);
  const container = useRef<HTMLDivElement>(null);
  const [create, setCreate] = useState(false);
  const [busy, setBusy] = useState(false);
  const [stopping, setStopping] = useState<string>();
  const { id, tab } = computerSelection(selection);
  const computer = id ? computers?.find((c) => c.id === id) : computers?.[0];
  const options = useSessionOptions();
  const mounted = useRef(false);
  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
    };
  }, []);
  // biome-ignore lint/correctness/useExhaustiveDependencies: Refresh reads the current owner’s live leases.
  useEffect(() => {
    let current = true;
    setProblem(null);
    call<SessionComputers>("GET", path).then(
      (data) => {
        if (current) {
          setClasses(data.classes ?? []);
          setComputers(data.computers ?? []);
        }
      },
      (err) => {
        if (current) setProblem(message(err));
      },
    );
    return () => {
      current = false;
    };
  }, [path, refresh]);

  useEffect(() => {
    if (!computers?.length) return;
    const first = Math.min(...computers.map((c) => Date.parse(c.expiresAt)));
    const timer = setTimeout(
      () => {
        setComputers(undefined);
        setRefresh((n) => n + 1);
      },
      Math.max(1000, first - Date.now() + 100),
    );
    return () => clearTimeout(timer);
  }, [computers]);

  const start = async (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    const form = new FormData(e.currentTarget);
    const input: ComputerInput = {
      name: String(form.get("name") ?? "").trim(),
      image: String(form.get("image") ?? ""),
      class: String(form.get("class") ?? "") || undefined,
      agent: side && form.has("agent"),
    };
    setBusy(true);
    setProblem(null);
    try {
      const item = await call<Computer>("POST", path, input);
      if (!mounted.current) return;
      setComputers((items) => [...(items ?? []), item]);
      setCreate(false);
      onSelection(item.id);
    } catch (err) {
      setProblem(message(err));
    } finally {
      setBusy(false);
    }
  };
  const stop = async (item: Computer) => {
    setBusy(true);
    setProblem(null);
    try {
      await call<void>("DELETE", `${path}/${encodeURIComponent(item.id)}`);
      if (!mounted.current) return;
      saveTabs(item.id, []);
      setComputers((items) => items?.filter((c) => c.id !== item.id));
      setStopping(undefined);
      onSelection();
    } catch (err) {
      setProblem(message(err));
    } finally {
      setBusy(false);
    }
  };
  const reload = () => {
    setComputers(undefined);
    setStopping(undefined);
    setRefresh((n) => n + 1);
  };
  const add = (
    <button className={button} type="button" onClick={() => setCreate(true)}>
      <PlusIcon size={16} />
      {words.add}
    </button>
  );
  if (!computers)
    return problem ? (
      <Problem
        message={problem}
        action={
          <button className={button} type="button" onClick={reload}>
            {words.retry}
          </button>
        }
      />
    ) : (
      <SkeletonRows count={4} />
    );
  return (
    <div ref={container} className="flex min-h-0 min-w-0 flex-1 flex-col text-aui-base">
      {computers.length > 0 && (
        <div className="flex min-w-0 items-center gap-1 border-b border-aui-border px-2 py-1.5">
          <div className="min-w-0 flex-1">
            <NativeSelect
              aria-label={words.mine}
              value={computer?.id ?? ""}
              disabled={busy}
              onChange={(e) => {
                setProblem(null);
                setStopping(undefined);
                onSelection(e.target.value);
              }}
            >
              {!computer && (
                <NativeSelectOption value="" disabled>
                  {words.mine}
                </NativeSelectOption>
              )}
              {computers.map((c) => (
                <NativeSelectOption key={c.id} value={c.id}>
                  {c.name} · {c.id.slice(-6)}
                </NativeSelectOption>
              ))}
            </NativeSelect>
          </div>
          <button
            type="button"
            aria-label={words.refresh}
            title={words.refresh}
            className={tool}
            disabled={busy}
            onClick={reload}
          >
            <RefreshIcon size={16} />
          </button>
          <button
            type="button"
            aria-label={words.add}
            title={computers.length >= 4 ? words.limit : words.add}
            className={tool}
            disabled={busy || computers.length >= 4}
            onClick={() => setCreate(true)}
          >
            <PlusIcon size={18} />
          </button>
        </div>
      )}
      {!create && <Problem message={problem} />}
      {!computer ? (
        <div className="aui-scroll overflow-y-auto p-4">
          <Empty
            title={id ? words.unknown : words.empty}
            action={
              computers.length ? (
                <button type="button" className={button} onClick={() => onSelection()}>
                  {words.manage}
                </button>
              ) : (
                add
              )
            }
          >
            {words.private}
          </Empty>
          {open && <PrivateLink open={open} />}
        </div>
      ) : (
        <Connections
          key={computer.id}
          computer={computer}
          thread={thread}
          active={tab}
          select={(key) => {
            setStopping(undefined);
            onSelection(key ? `${computer.id}.${key}` : computer.id);
          }}
        >
          <div className="flex flex-col gap-4">
            <div className="flex flex-col gap-1">
              <div className="flex flex-wrap items-center gap-2">
                <h3 className="break-all font-medium">
                  {options?.images.find((i) => i.id === computer.image)?.name ?? computer.image}
                </h3>
                {computer.agent && <Pill tone="ok">{words.agentOn}</Pill>}
              </div>
              {computer.digest && (
                <code className="break-all text-aui-base text-aui-muted">{computer.digest}</code>
              )}
              {computer.resources && <p>{describe(computer.resources)}</p>}
              <time className="text-aui-muted" dateTime={computer.expiresAt}>
                {words.expiry(new Date(computer.expiresAt).toLocaleString())}
              </time>
              <p>{computer.agent ? words.agentUse : words.private}</p>
              <p className="text-aui-muted">{words.shared}</p>
              {computer.agent && <CopyValue value={computer.id} />}
            </div>
            {open && <PrivateLink open={open} />}
            {stopping === computer.id ? (
              <div className="flex flex-wrap items-center gap-2">
                <p className="w-full break-words">{words.confirm(computer.name)}</p>
                <button
                  className={button}
                  type="button"
                  disabled={busy}
                  onClick={() => setStopping(undefined)}
                >
                  {words.cancel}
                </button>
                <button
                  className={button}
                  type="button"
                  disabled={busy}
                  onClick={() => stop(computer)}
                >
                  {busy ? words.stopping : words.stop}
                </button>
              </div>
            ) : (
              <button
                className={`${button} self-start`}
                type="button"
                onClick={() => setStopping(computer.id)}
              >
                {words.stop}
              </button>
            )}
          </div>
        </Connections>
      )}
      <Drawer
        portalContainer={container.current?.closest("dialog")}
        title={words.add}
        open={create}
        onClose={() => {
          if (!busy) {
            setProblem(null);
            setCreate(false);
          }
        }}
      >
        <form className="flex flex-col gap-4" onSubmit={start}>
          <Label text={words.name}>
            <input className={field} name="name" maxLength={60} required />
          </Label>
          <Label text={words.environment}>
            <NativeSelect name="image">
              <NativeSelectOption value="">{words.selected}</NativeSelectOption>
              {options?.images
                .filter((i) => i.status === "ready")
                .map((i) => (
                  <NativeSelectOption key={i.id} value={i.id}>
                    {i.name}
                  </NativeSelectOption>
                ))}
            </NativeSelect>
          </Label>
          {classes.length > 0 && (
            <Label text={words.size}>
              <NativeSelect name="class">
                <NativeSelectOption value="">{words.standard}</NativeSelectOption>
                {classes.map((size) => (
                  <NativeSelectOption key={size.name} value={size.name}>
                    {describe(size)}
                  </NativeSelectOption>
                ))}
              </NativeSelect>
            </Label>
          )}
          <p>{words.isolation}</p>
          {side && (
            <label className="flex gap-2">
              <input className="mt-1 size-4 shrink-0" name="agent" type="checkbox" />
              <span>
                {words.agent}
                <span className="mt-1 block text-aui-muted">{words.agentRisk}</span>
              </span>
            </label>
          )}
          <Problem message={problem} />
          <DrawerFooter>
            <button
              type="button"
              className={button}
              disabled={busy}
              onClick={() => {
                setProblem(null);
                setCreate(false);
              }}
            >
              {words.cancel}
            </button>
            <button type="submit" className={primary} disabled={busy}>
              {busy ? words.starting : words.start}
            </button>
          </DrawerFooter>
        </form>
      </Drawer>
    </div>
  );
}

function PrivateLink({ open }: { open: () => void }) {
  return (
    <div className="flex flex-wrap items-center gap-2 border-t border-aui-border pt-3">
      <p className="text-aui-muted">{words.privateWork}</p>
      <button type="button" className={button} onClick={open}>
        {defaultCopy.sideThread.open}
      </button>
    </div>
  );
}

function CopyValue({ value }: { value: string }) {
  const [status, setStatus] = useState<"copy" | "copied" | "copyError">("copy");
  return (
    <div className="flex flex-wrap items-center gap-2">
      <code className="select-all break-all text-aui-base">{value}</code>
      <button
        className={button}
        type="button"
        onClick={async () => {
          try {
            await navigator.clipboard.writeText(value);
            setStatus("copied");
          } catch {
            setStatus("copyError");
          }
        }}
      >
        <CopyIcon size={14} />
        {words[status]}
      </button>
    </div>
  );
}

function tabsOf(id: string) {
  try {
    return [...new Set(sessionStorage.getItem(`computer-tabs:${id}`)?.split(".").filter(validTab))];
  } catch {
    return [];
  }
}
function saveTabs(id: string, tabs: string[]) {
  try {
    if (tabs.length) sessionStorage.setItem(`computer-tabs:${id}`, tabs.join("."));
    else sessionStorage.removeItem(`computer-tabs:${id}`);
  } catch {
    /* Storage may be disabled. The current selection lives in the URL. */
  }
}

function Connections({
  computer,
  thread,
  active,
  select,
  children,
}: {
  computer: Computer;
  thread: string;
  active?: string;
  select: (next?: string) => void;
  children: React.ReactNode;
}) {
  const [tabs, setTabs] = useState(() => tabsOf(computer.id));
  const closeRef = useRef<(() => void) | null>(null);
  const strip = useStrip<HTMLDivElement>(active ?? "overview");
  const command = sshCommand(thread, computer);
  useEffect(() => {
    if (active) setTabs((old) => (old.includes(active) ? old : [...old, active]));
  }, [active]);
  useEffect(() => saveTabs(computer.id, tabs), [computer.id, tabs]);

  const launch = () =>
    kinds.map((kind) => {
      const Icon = icons[kind];
      const next = nextTab(kind, tabs);
      return (
        <button
          type="button"
          key={kind}
          className={menuRow()}
          disabled={!next}
          onClick={() => {
            select(next);
          }}
        >
          <Icon size={18} />
          {words.tab[kind]}
        </button>
      );
    });
  return (
    <>
      <div className="flex min-w-0 items-center border-b border-aui-border">
        <div
          ref={strip}
          className={`${tabStrip} min-w-0 flex-1`}
          role="tablist"
          aria-label={words.mine}
        >
          <button
            className={tabItem}
            type="button"
            role="tab"
            onKeyDown={moveChoice}
            aria-selected={!active}
            onClick={() => select()}
          >
            {words.settings}
          </button>
          {tabs.map((key) => {
            const kind = connection(key);
            const title = words.tab[kind] + key.slice(kind.length).replace(/\d/, " $&");
            const Icon = icons[kind];
            return (
              <button
                type="button"
                key={key}
                role="tab"
                className={tabItem}
                onKeyDown={moveChoice}
                aria-selected={active === key}
                onClick={() => select(key)}
              >
                <Icon size={16} />
                {title}
              </button>
            );
          })}
        </div>
        {active && (
          <button
            type="button"
            className={tool}
            aria-label={words.close(words.tab[connection(active)])}
            onClick={() => {
              closeRef.current?.();
              const others = tabs.filter((t) => t !== active);
              setTabs(others);
              select(others.at(-1));
            }}
          >
            <XIcon size={16} />
          </button>
        )}
        <Menu
          label={words.newTab}
          value=""
          quiet
          align="right"
          className="[&>button]:size-10"
          shows={<PlusIcon size={18} />}
          options={kinds.flatMap((kind) => {
            const value = nextTab(kind, tabs);
            const Icon = icons[kind];
            return value ? [{ value, label: words.tab[kind], mark: <Icon size={16} /> }] : [];
          })}
          onChange={select}
        />
      </div>
      {!active ? (
        <div className="aui-scroll flex min-h-0 flex-col gap-4 overflow-y-auto p-4">
          <div className="border-b border-aui-border pb-3">{launch()}</div>
          {children}
        </div>
      ) : active === "ssh" ? (
        <div className="aui-scroll flex flex-col gap-4 overflow-y-auto p-4">
          {command ? (
            <>
              <p>{words.sshHelp}</p>
              <code className="break-all">{location.origin}</code>
              <CopyValue value={command} />
            </>
          ) : (
            <Empty inline title={words.sshMissing} />
          )}
        </div>
      ) : (
        <ComputerStream
          key={active}
          closeRef={closeRef}
          tab={active}
          address={connectAddress(thread, computer.id, active)}
        />
      )}
    </>
  );
}
