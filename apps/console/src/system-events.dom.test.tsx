import assert from "node:assert/strict";
import { afterEach, test } from "node:test";
import { defaultCopy } from "@humagen/components";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import type {
  EventItem,
  HousekeepingEvent,
  HousekeepingRun,
} from "../../../packages/client/src/generated/types.ts";
import type { Settings } from "./api.ts";
import { stubFetch } from "./dom.ts";
import { EventSettings } from "./EventSettings.tsx";
import { Housekeeping } from "./Housekeeping.tsx";
import type { Route } from "./route.ts";

const words = defaultCopy.systemEvents;
const chores = defaultCopy.housekeeping;
let net: ReturnType<typeof stubFetch> | undefined;
afterEach(() => {
  net?.restore();
  net = undefined;
  cleanup();
});

const contract = {
  tools: "none",
  model: "small",
  output: "One line",
  reads: "The first message",
} as const;
const event = (over: Partial<EventItem>): EventItem => ({
  key: "session.started",
  name: "A session starts",
  job: "Session Naming",
  type: "session.started.v1",
  produces: "A title",
  many: false,
  pick: true,
  switch: true,
  bus: true,
  contract,
  setting: { dispatch: "shadow", max_length: 60 },
  agents: ["namer"],
  runs: 4,
  spend_micros: 12_000,
  ...over,
});
const events: EventItem[] = [
  event({ default_note: "A small model of the session's own provider", housekeeping: "naming" }),
  event({
    key: "call.held",
    name: "A call is held",
    job: "Approval",
    switch: false,
    default: "approver",
    produces: "Allow, deny with a reason, or ask a person",
    setting: { agent: "approver", dispatch: "bus" },
    agents: ["approver", "strict-approver"],
    housekeeping: "approval",
    contract: { ...contract, model: "structured" },
  }),
  event({
    key: "turn.ended",
    name: "A turn ends",
    job: "Memory",
    default: "housekeeper",
    setting: { agent: "housekeeper", off: true, dispatch: "shadow" },
    agents: ["housekeeper"],
    housekeeping: "memory",
  }),
];
const workspace: Settings = {
  history: "recent",
  history_limit: 12000,
  title_agent: "",
  memory_agent: "",
  triage_agent: "",
  memory_auto_approve: false,
  router: { enabled: false, provider: "", model: "" },
  events: { "call.held": { dispatch: "bus" } },
};

test("Events lists each system event with its handler and state, and an open event saves through the settings", async () => {
  let put: unknown;
  net = stubFetch({
    "GET /api/v1/settings/events": () => ({ events }),
    "PUT /api/v1/settings": (body) => {
      put = body;
      return body;
    },
  });
  const went: Route[] = [];
  const view = render(
    <EventSettings
      canEdit
      workspace={workspace}
      onWorkspace={() => {}}
      onNavigate={(r) => went.push(r)}
    />,
  );
  const table = await screen.findByRole("table", { name: words.label });
  const [naming, held, memory, ...more] = within(table).getAllByRole("row").slice(1);
  assert.ok(naming && held && memory && more.length === 0, "one row for each event");
  assert.ok(within(naming).getByText("A session starts"));
  assert.ok(
    within(held).getAllByText("Approver").length > 0,
    "the approval agent handles a held call",
  );
  assert.ok(within(memory).getByText(words.off), "memory is off");
  fireEvent.click(within(held).getByRole("link", { name: "A call is held" }));
  assert.deepEqual(went.at(-1), { page: "settings", section: "events", event: "call.held" });

  // Open: the picker lists the default first, then agents that meet the contract.
  view.rerender(
    <EventSettings open="session.started" canEdit workspace={workspace} onWorkspace={() => {}} />,
  );
  await screen.findByRole("heading", { level: 1, name: "A session starts" });
  const rename = screen.getByRole("switch", { name: words.rename });
  assert.equal(
    rename.getAttribute("aria-checked"),
    "true",
    "rename as the topic moves is on by default",
  );
  fireEvent.click(rename);
  await waitFor(() => assert.ok(put));
  const sent = put as Settings;
  assert.equal(sent.events?.["session.started"]?.rename, false);
  assert.equal(sent.events?.["call.held"]?.dispatch, "bus", "the other events are kept");
  assert.equal(
    (put as { router?: unknown }).router,
    undefined,
    "the router is saved on its own route",
  );
  assert.equal(
    (screen.getByRole("spinbutton", { name: words.maxLength }) as HTMLInputElement).value,
    "60",
  );
});

test("an event with no switch is always on, and a read-only reader is told why", async () => {
  net = stubFetch({ "GET /api/v1/settings/events": () => ({ events }) });
  render(
    <EventSettings open="call.held" canEdit={false} workspace={workspace} onWorkspace={() => {}} />,
  );
  await screen.findByRole("heading", { level: 1, name: "A call is held" });
  assert.equal(screen.queryByRole("switch", { name: words.switchLabel }), null);
  assert.ok(screen.getByText(words.readOnly));
  assert.ok((screen.getByRole("combobox", { name: words.handler }) as HTMLSelectElement).disabled);
});

const run = (over: Partial<HousekeepingRun>): HousekeepingRun => ({
  id: "r1",
  job: "naming",
  event: "session.started",
  at: new Date().toISOString(),
  model: "claude-haiku-5-5",
  produced: "Harbour festival budget",
  outcome: "done",
  session: "th-1",
  ...over,
});
const rows: HousekeepingEvent[] = [
  {
    key: "session.started",
    name: "A session starts",
    job: "Session Naming",
    housekeeping: "naming",
    runs: 4,
    last: run({}),
  },
  {
    key: "call.held",
    name: "A call is held",
    job: "Approval",
    housekeeping: "approval",
    agent: "approver",
    runs: 1,
    group: {
      group: "event:call-held",
      dispatch: "bus",
      pending: 0,
      behind: false,
      dead_count: 1,
      dead: [
        {
          id: "event:call-held~7",
          type: "run.parked.v1",
          error: "the run index has not reached this event yet",
          tries: 5,
          at: new Date().toISOString(),
        },
      ],
    },
  },
];

test("Housekeeping lists each default handler, and an admin sees what its group set aside and links to Events", async () => {
  net = stubFetch({ "GET /api/v1/housekeeping/events": () => ({ events: rows }) });
  const went: Route[] = [];
  render(<Housekeeping canAdmin onNavigate={(r) => went.push(r)} />);
  const table = await screen.findByRole("table", { name: chores.label });
  const [, naming, approval] = within(table).getAllByRole("row");
  assert.ok(naming && approval, "one row for each handler");
  assert.ok(within(naming).getByText("Session Naming"));
  assert.ok(within(approval).getByText(chores.setAside(1)));
  fireEvent.click(within(approval).getByRole("link", { name: `${chores.edit}: Approval` }));
  assert.deepEqual(went.at(-1), { page: "settings", section: "events", event: "call.held" });
  fireEvent.click(within(naming).getByRole("link", { name: "Session Naming" }));
  assert.deepEqual(went.at(-1), { page: "automations", view: "housekeeping", job: "naming" });
});

test("a handler's runs list what each produced, and Send Again sends a dead event once more", async () => {
  let retried = "";
  net = stubFetch({
    "GET /api/v1/housekeeping/events": () => ({ events: rows }),
    "GET /api/v1/housekeeping/runs": (_, q) => ({
      runs:
        q.get("job") === "approval"
          ? [
              run({
                job: "approval",
                agent: "approver",
                produced: "allow: Checked",
                model: undefined,
              }),
            ]
          : [],
      next: "",
    }),
    "POST /api/v1/housekeeping/events/event%3Acall-held~7/retry": () => {
      retried = "event:call-held~7";
      return undefined;
    },
  });
  render(<Housekeeping job="approval" canAdmin />);
  const table = await screen.findByRole("table", { name: chores.runsLabel("Approval") });
  assert.ok(within(table).getByText("allow: Checked"));
  fireEvent.click(await screen.findByRole("button", { name: chores.sendAgain }));
  await screen.findByText(chores.sent);
  assert.equal(retried, "event:call-held~7");
});

test("someone who is no admin sees no group state and no link to Events", async () => {
  net = stubFetch({
    "GET /api/v1/housekeeping/events": () => ({ events: rows.map(({ group: _, ...r }) => r) }),
  });
  render(<Housekeeping canAdmin={false} />);
  const table = await screen.findByRole("table", { name: chores.label });
  assert.equal(within(table).queryByText(chores.setAside(1)), null);
  assert.equal(within(table).queryByRole("link", { name: `${chores.edit}: Approval` }), null);
});
