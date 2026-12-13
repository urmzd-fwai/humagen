import assert from "node:assert/strict";
import { afterEach, test } from "node:test";
import { defaultCopy } from "@humagen/components";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { useState } from "react";
import { AlertsPage } from "./AlertsPage.tsx";
import { AutomationPage, type AutomationView } from "./Automations.tsx";
import { type AgentJob, keepCrew } from "./agentJobs.ts";
import type { Revision, ScheduleView } from "./api.ts";
import { stubFetch } from "./dom.ts";
import { ProjectPage } from "./Projects.tsx";
import { globexDetail, tree } from "./projects.fixtures.ts";
import { href, type Route } from "./route.ts";
import { ScheduleForm } from "./Schedules.tsx";
import type { SchedulePreset } from "./schedulePresets.ts";
import type { Alert } from "./sessionCenter.ts";

/*
 * RFC 0019 slice 5 in the console, the project week: the project's Scheduled
 * sheet offers Weekly Update first, Automations' Examples offer the Weekly
 * Brief as a card, each a whole schedule in the server's words that is made only
 * on Create Schedule; the form shows the zone and the runs a day; and a weekly
 * update suggestion's button opens the Scheduled sheet.
 */

let net: ReturnType<typeof stubFetch> | undefined;
afterEach(() => {
  cleanup();
  net?.restore();
  net = undefined;
  keepCrew({ jobs: {} });
  keepCrew({ fallback: "" });
});

const at = "2026-12-01T00:00:00Z";
const agent = (name: string): Revision => ({
  rev: 1,
  spec: { name, provider: "offline", model: "offline", system_prompt: "Do it." },
  created_at: at,
  created_by: "ada",
  hash: name,
});
const agents = [agent("humagen"), agent("approver"), agent("field-notes")];
const jobs: Record<string, AgentJob> = {
  humagen: "coordinator",
  approver: "approval",
  "field-notes": "custom",
};

/** GET /api/v1/schedules?project=Globex offers this while Globex has no weekly update. */
const weekly: SchedulePreset = {
  kind: "weekly_update",
  schedule: {
    name: "globex-weekly-update-1a2b3c4d",
    expression: "17 8 * * 1",
    agent: "humagen",
    text: "Draft this project's weekly update. Its owners read it before it is posted.",
    project: "Globex",
    description: "Weekly update",
    deliver: "project",
    agent_posts: "review",
  },
};

/** GET /api/v1/schedules offers this while the reader has no weekly brief. */
const brief: SchedulePreset = {
  kind: "weekly_brief",
  schedule: {
    name: "weekly-brief-5e6f7a8b",
    expression: "41 8 * * 1",
    agent: "humagen",
    text: "Write my weekly brief of this workspace for the last 7 days.",
    description: "Weekly brief",
    deliver: "inbox",
  },
};

const clients = () => ({ clients: [], caps: { max: 10, max_per_surface: 5 } });
const posted = () => net?.seen.filter((r) => r.method === "POST").map((r) => r.body) ?? [];
/** A field's value, by its label. When's label also holds its hint, so it is matched by its start. */
const value = (label: string | RegExp, scope: Pick<typeof screen, "getByLabelText"> = screen) =>
  (scope.getByLabelText(label) as HTMLInputElement | HTMLTextAreaElement).value;

/** Automations as App draws it, for a reader with these permissions. */
function automations(permissions: string[], presets: SchedulePreset[], schedules: ScheduleView[]) {
  net = stubFetch({
    "GET /api/v1/schedules": () => ({ schedules, presets }),
    "GET /api/v1/clients": clients,
    "POST /api/v1/schedules": (body) => ({
      ...(body as object),
      paused: false,
      next: [],
      recent: [],
    }),
  });
  // App keeps the open tab in the address; here it is kept in state.
  function Shell() {
    const [view, setView] = useState<AutomationView>();
    return (
      <AutomationPage
        view={view}
        onView={setView}
        agents={agents}
        projects={[]}
        can={(p) => permissions.includes(p)}
        tick={0}
        zone="America/Vancouver"
        onSchedule={() => {}}
        onOpenRun={() => {}}
        onOpenAgent={() => {}}
      />
    );
  }
  render(<Shell />);
}

test("Automations with none yet offers Browse Examples; the brief's card fills the form and makes nothing until Create Schedule", async () => {
  automations(["schedules:read", "schedules:write"], [brief], []);
  const browse = await screen.findByRole("link", { name: "Browse Examples" });
  // A title and one action: no line of explanation beside them.
  const empty = browse.closest("div") as HTMLElement;
  assert.equal(within(empty).getByText("No automations yet").tagName, "P");
  assert.deepEqual(
    [...empty.querySelectorAll("a, button")].map((b) => b.textContent),
    ["Browse Examples"],
  );
  fireEvent.click(browse);
  // The whole card is the control: no Use This.
  const card = within(await screen.findByRole("list", { name: "Examples" })).getByRole("button", {
    name: "Weekly brief",
  });
  assert.equal(screen.queryByRole("button", { name: "Use This" }), null);
  fireEvent.click(card);

  assert.equal(value("Name"), brief.schedule.name);
  assert.equal(value(/^When/), "41 8 * * 1");
  assert.ok(screen.getByText("Mondays at 8:41, 1 run a day"));
  assert.equal(value("Time zone"), "America/Vancouver");
  assert.equal(value("What to ask"), brief.schedule.text);
  assert.equal(value("Description"), "Weekly brief");
  assert.ok(screen.getByRole("button", { name: "Agent: humagen" }));
  const mine = await screen.findByRole("button", { name: "My Updates" });
  assert.equal(mine.getAttribute("aria-pressed"), "true");
  // The cards give way to the form, and nothing is made yet.
  assert.equal(screen.queryByRole("list", { name: "Examples" }), null);
  assert.deepEqual(posted(), []);

  fireEvent.click(screen.getByRole("button", { name: "Create Schedule" }));
  await waitFor(() => assert.equal(posted().length, 1));
  assert.deepEqual(posted()[0], {
    ...brief.schedule,
    timezone: "America/Vancouver",
  });
  // The new automation is on the list, so that is the tab open.
  await waitFor(() =>
    assert.equal(
      screen.getByRole("tab", { name: "Automations" }).getAttribute("aria-selected"),
      "true",
    ),
  );
});

test("Automations with none yet is its title alone for a reader, or once the brief is made", async () => {
  automations(["schedules:read"], [brief], []);
  assert.ok(await screen.findByText("No automations yet"));
  assert.equal(screen.queryByRole("link", { name: "Browse Examples" }), null);
  assert.equal(screen.queryByRole("tablist"), null);
  cleanup();
  net?.restore();

  automations(["schedules:read", "schedules:write"], [], []);
  assert.ok(await screen.findByText("No automations yet"));
  assert.equal(screen.queryByRole("link", { name: "Browse Examples" }), null);
  const toolbar = document.querySelector<HTMLElement>('[data-layer="sticky"]') as HTMLElement;
  assert.ok(within(toolbar).getByRole("button", { name: "New Automation" }));
});

test("the schedule form shows the zone, the saved one first, and the runs a day under When; its quick picks start on weekdays at 9:00 and end on every minute", async () => {
  keepCrew({ jobs });
  net = stubFetch({
    "GET /api/v1/clients": clients,
    "POST /api/v1/schedules": (body) => body,
  });
  render(
    <ScheduleForm
      agents={agents}
      projects={[]}
      zone="America/Vancouver"
      onClose={() => {}}
      onSaved={() => {}}
    />,
  );
  assert.equal(value("Time zone"), "America/Vancouver");
  assert.equal(value(/^When/), "0 9 * * 1-5");
  assert.ok(screen.getByText("Weekdays at 9:00, 1 run a day"));
  const picks = ["Weekdays at 9:00", "Daily at 9:00", "Hourly", "Every minute"];
  const shown = screen
    .getAllByRole("button")
    .map((b) => b.textContent ?? "")
    .filter((text) => picks.includes(text));
  assert.deepEqual(shown, picks);
  assert.equal(
    screen.getByRole("button", { name: "Weekdays at 9:00" }).getAttribute("aria-pressed"),
    "true",
  );

  fireEvent.click(screen.getByRole("button", { name: "Every minute" }));
  assert.ok(screen.getByText("Every minute, 1,440 runs a day"));
  fireEvent.click(screen.getByRole("button", { name: "Hourly" }));
  assert.ok(screen.getByText("Hourly, 24 runs a day"));

  // The Agent menu lists no platform role, and starts on the entry agent.
  fireEvent.click(screen.getByRole("button", { name: "Agent: humagen" }));
  const offered = within(await screen.findByRole("listbox", { name: "Agent" }))
    .getAllByRole("option")
    .map((o) => o.textContent);
  assert.deepEqual(offered, ["humagen", "field-notes"]);
  fireEvent.click(screen.getByRole("option", { name: "humagen" }));

  fireEvent.change(screen.getByLabelText("Time zone"), { target: { value: "Europe/Paris" } });
  fireEvent.change(screen.getByLabelText("Name"), { target: { value: "hourly" } });
  fireEvent.change(screen.getByLabelText("What to ask"), { target: { value: "What failed?" } });
  fireEvent.click(screen.getByRole("button", { name: "Create Schedule" }));
  await waitFor(() => assert.equal(posted().length, 1));
  assert.deepEqual(posted()[0], {
    name: "hourly",
    expression: "0 * * * *",
    agent: "humagen",
    text: "What failed?",
    timezone: "Europe/Paris",
  });
});

test("a schedule being changed keeps its own zone, and lists say each schedule's zone", async () => {
  const tokyo: ScheduleView = {
    name: "tokyo-standup",
    expression: "30 9 * * 1-5",
    agent: "field-notes",
    text: "Sum up.",
    timezone: "Asia/Tokyo",
    paused: false,
    next: [],
    recent: [],
  };
  net = stubFetch({
    "GET /api/v1/clients": clients,
    "PUT /api/v1/schedules/tokyo-standup": (body) => ({ ...tokyo, ...(body as object) }),
  });
  render(
    <ScheduleForm
      editing={tokyo}
      agents={agents}
      projects={[]}
      zone="America/Vancouver"
      onClose={() => {}}
      onSaved={() => {}}
    />,
  );
  assert.equal(value("Time zone"), "Asia/Tokyo");
  fireEvent.click(screen.getByRole("button", { name: "Save Changes" }));
  await waitFor(() => assert.equal(net?.seen.filter((r) => r.method === "PUT").length, 1));
  const put = net?.seen.find((r) => r.method === "PUT")?.body as { timezone?: string };
  assert.equal(put.timezone, "Asia/Tokyo");
  cleanup();
  net?.restore();

  automations(["schedules:read"], [], [tokyo]);
  assert.ok(await screen.findByText("Weekdays at 9:30 Asia/Tokyo"));
});

type Routes = Record<string, (body: unknown, query: URLSearchParams) => unknown>;

/** Globex's page as App draws it, with its Scheduled sheet's address and the reader's zone. */
function globexPage(
  routes: Routes,
  sheet?: "scheduled",
  onSheet?: (sheet: "scheduled" | undefined) => void,
) {
  net = stubFetch({
    "GET /api/v1/projects/Globex": () => globexDetail,
    "GET /api/v1/sessions": () => ({ sessions: [], next: "" }),
    "GET /api/v1/projects/Globex/corpora": () => ({ version: 4, corpora: [], given: [] }),
    "GET /api/v1/corpora": () => ({ corpora: [] }),
    "GET /api/v1/projects/Globex/memory": () => ({ notes: [] }),
    "GET /api/v1/projects/Globex/channels": () => ({ channels: [] }),
    "GET /api/v1/clients": clients,
    "GET /api/v1/memory/files": () => ({ entries: [], proposals: [], version: 0, can_write: true }),
    ...routes,
  });
  const can = [
    "projects:read",
    "projects:write",
    "runs:read",
    "runs:write",
    "schedules:read",
    "schedules:write",
    "clients:read",
  ];
  render(
    <ProjectPage
      name="Globex"
      workspaceName="Acme"
      projects={tree}
      agents={[agent("lead")]}
      can={(p) => can.includes(p)}
      zone="America/Vancouver"
      sheet={sheet}
      onSheet={onSheet}
      onOpen={() => {}}
      onOpenAll={() => {}}
      onOpenThread={() => {}}
      onChanged={() => {}}
      onSchedulesChanged={() => {}}
      onDeleted={() => {}}
    />,
  );
}

test("the project's Scheduled sheet offers Weekly Update first; one press fills the Automations form, and nothing is made until Create Schedule", async () => {
  let made = false;
  globexPage({
    "GET /api/v1/schedules": (_body, query) => {
      assert.equal(query.get("project"), "Globex");
      return { schedules: [], presets: made ? [] : [weekly] };
    },
    "POST /api/v1/schedules": (body) => {
      made = true;
      return { ...(body as object), paused: false, next: [], recent: [] };
    },
  });
  const row = await screen.findByRole("listitem", { name: "Scheduled" });
  fireEvent.click(within(row).getByRole("button", { name: "Add Schedule" }));
  const sheet = await screen.findByRole("dialog", { name: "Scheduled" });
  const first = await within(sheet).findByRole("button", { name: "Weekly Update" });
  const name = within(sheet).getByLabelText("Name");
  assert.ok(
    first.compareDocumentPosition(name) & Node.DOCUMENT_POSITION_FOLLOWING,
    "Weekly Update comes before the form",
  );
  // The form is the Automations form, filed in this project: it has no Project field.
  assert.equal(within(sheet).queryByRole("button", { name: /^Project/ }), null);
  assert.equal((name as HTMLInputElement).value, "");

  fireEvent.click(first);
  assert.equal(first.getAttribute("aria-pressed"), "true");
  const filled = (label: string | RegExp) => value(label, within(sheet));
  assert.equal(filled("Name"), weekly.schedule.name);
  assert.equal(filled(/^When/), "17 8 * * 1");
  assert.ok(within(sheet).getByText("Mondays at 8:17, 1 run a day"));
  assert.equal(filled("Time zone"), "America/Vancouver");
  assert.equal(filled("What to ask"), weekly.schedule.text);
  const project = await within(sheet).findByRole("button", { name: "Its Project" });
  assert.equal(project.getAttribute("aria-pressed"), "true");
  assert.ok(within(sheet).getByText(defaultCopy.schedules.heldForOwners));
  assert.deepEqual(posted(), []);

  fireEvent.click(within(sheet).getByRole("button", { name: "Create Schedule" }));
  await waitFor(() => assert.equal(posted().length, 1));
  assert.deepEqual(posted()[0], {
    ...weekly.schedule,
    timezone: "America/Vancouver",
  });
  // Made, the sheet closes and the project reads its schedules again.
  await waitFor(() => assert.equal(screen.queryByRole("dialog", { name: "Scheduled" }), null));
});

test("a Weekly Update whose Its Project is turned off keeps its answer in the session and holds nothing", async () => {
  globexPage({
    "GET /api/v1/schedules": () => ({ schedules: [], presets: [weekly] }),
    "POST /api/v1/schedules": (body) => ({
      ...(body as object),
      paused: false,
      next: [],
      recent: [],
    }),
  });
  const row = await screen.findByRole("listitem", { name: "Scheduled" });
  fireEvent.click(within(row).getByRole("button", { name: "Add Schedule" }));
  const sheet = await screen.findByRole("dialog", { name: "Scheduled" });
  fireEvent.click(await within(sheet).findByRole("button", { name: "Weekly Update" }));
  const project = await within(sheet).findByRole("button", { name: "Its Project" });
  fireEvent.click(project);
  assert.equal(project.getAttribute("aria-pressed"), "false");
  assert.equal(within(sheet).queryByText(defaultCopy.schedules.heldForOwners), null);
  fireEvent.click(within(sheet).getByRole("button", { name: "Create Schedule" }));
  await waitFor(() => assert.equal(posted().length, 1));
  const { deliver: _deliver, agent_posts: _held, ...kept } = weekly.schedule;
  assert.deepEqual(posted()[0], { ...kept, timezone: "America/Vancouver" });
});

test("without its Weekly Update to add, the Scheduled sheet is the form alone", async () => {
  globexPage({
    "GET /api/v1/schedules": () => ({ schedules: [], presets: [] }),
  });
  const row = await screen.findByRole("listitem", { name: "Scheduled" });
  fireEvent.click(within(row).getByRole("button", { name: "Add Schedule" }));
  const sheet = await screen.findByRole("dialog", { name: "Scheduled" });
  await within(sheet).findByLabelText("Name");
  assert.equal(within(sheet).queryByRole("button", { name: "Weekly Update" }), null);
});

test("a weekly update suggestion's button opens its project with the Scheduled sheet, which its address opens and closing takes out", async () => {
  const now = new Date().toISOString();
  const suggestion: Alert = {
    id: "sg9",
    kind: "suggestion",
    rule: "suggestion/project.weekly_update/Globex",
    priority: "low",
    severity: "warning",
    state: "open",
    project: "Globex",
    title: "Globex has no weekly update",
    body: "5 sessions from 2 people in 14 days.",
    action: "/projects/Globex?sheet=scheduled",
    who: ["ada"],
    at: now,
  };
  net = stubFetch({ "GET /api/v1/alerts": () => ({ alerts: [suggestion] }) });
  const went: Route[] = [];
  render(
    <AlertsPage
      route={{ page: "alerts" }}
      go={(route) => went.push(route)}
      canWrite
      onChanged={() => {}}
      tick={0}
    />,
  );
  const row = (await screen.findByText(suggestion.title)).closest("li") as HTMLElement;
  fireEvent.click(within(row).getByRole("button", { name: "Add Weekly Update" }));
  const scheduled: Route = { page: "project", name: "Globex", sheet: "scheduled" };
  assert.deepEqual(went, [scheduled]);
  assert.equal(
    within(row).getByRole("link", { name: suggestion.title }).getAttribute("href"),
    href(scheduled),
  );
  cleanup();
  net?.restore();

  const sheets: ("scheduled" | undefined)[] = [];
  globexPage(
    {
      "GET /api/v1/schedules": () => ({ schedules: [], presets: [weekly] }),
    },
    "scheduled",
    (sheet) => sheets.push(sheet),
  );
  const sheet = await screen.findByRole("dialog", { name: "Scheduled" });
  assert.ok(await within(sheet).findByRole("button", { name: "Weekly Update" }));
  fireEvent.click(within(sheet).getByRole("button", { name: "Cancel" }));
  assert.deepEqual(sheets, [undefined]);
});
