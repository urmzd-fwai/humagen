import assert from "node:assert/strict";
import { afterEach, test } from "node:test";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { AutomationPage, Automations } from "./Automations.tsx";
import type { ScheduleView } from "./api.ts";
import { stubFetch } from "./dom.ts";
import type { SchedulePreset } from "./schedulePresets.ts";

const can = () => true;
const agents = [
  {
    rev: 1,
    spec: {
      name: "lead",
      provider: "anthropic",
      model: "claude-haiku-5-5",
      system_prompt: "Help.",
    },
    created_at: "2026-11-01T00:00:00Z",
    created_by: "owner",
    hash: "one",
  },
];
const connection = (id: string, surface: "slack" | "github") => ({
  id,
  name: id,
  surface,
  identity: surface === "slack" ? { team: "T0TEAM1" } : { owners: ["acme"] },
  enabled: true,
  version: 1,
  created_at: "2026-11-01T00:00:00Z",
  updated_at: "2026-11-01T00:00:00Z",
});
afterEach(cleanup);

/**
 * The toolbar at the right of the tabs. Page also keeps a hidden copy of a
 * page's actions in its title row, which the browser does not show.
 */
const toolbar = () =>
  within(document.querySelector<HTMLElement>('[data-layer="sticky"]') as HTMLElement);

test("Automations is three tabs, Automations, Examples and Housekeeping, with one New Automation; no GitHub event rules and no inline links", () => {
  const { restore } = stubFetch({});
  try {
    render(
      <Automations
        schedules={[]}
        agents={[]}
        projects={[]}
        can={can}
        onChanged={() => {}}
        onSchedule={() => {}}
      />,
    );
    assert.ok(screen.getByRole("heading", { name: "Automations", level: 1 }));
    assert.ok(toolbar().getByRole("button", { name: "New Automation" }));
    // Background work is in its session, so it has no tab here. Housekeeping
    // lists what the system events' default handlers did (RFC 0021).
    assert.deepEqual(
      screen.getAllByRole("tab").map((t) => t.textContent),
      ["Automations", "Examples", "Housekeeping"],
    );
    assert.equal(screen.queryByRole("button", { name: /GitHub/ }), null);
    assert.equal(screen.queryByRole("link", { name: "Open Sessions" }), null);
    assert.ok(screen.getByText("No automations yet"));
  } finally {
    restore();
  }
});

/** The reader's Weekly Brief, as GET /api/v1/schedules offers it until it is made. */
const brief: SchedulePreset = {
  kind: "weekly_brief",
  schedule: {
    name: "weekly-brief-5e6f7a8b",
    expression: "41 8 * * 1",
    agent: "lead",
    text: "Write my weekly brief of this workspace for the last 7 days.\n\n1. Call runs_summary.",
    description: "Weekly brief",
    deliver: "inbox",
  },
};

test("an example is one card: the whole card opens the form filled with it, and there is no Use This", () => {
  const { restore } = stubFetch({});
  try {
    render(
      <Automations
        schedules={[]}
        presets={[brief]}
        view="examples"
        agents={agents}
        projects={[]}
        can={can}
        onChanged={() => {}}
        onSchedule={() => {}}
      />,
    );
    const examples = screen.getByRole("list", { name: "Examples" });
    // The card's title is a button, so Enter opens it and it takes the focus ring.
    const card = within(examples).getByRole("button", { name: "Weekly brief" });
    assert.equal(card.tagName, "BUTTON");
    assert.deepEqual(
      within(examples)
        .getAllByRole("button")
        .map((b) => b.textContent),
      ["Weekly brief"],
    );
    assert.equal(screen.queryByRole("button", { name: "Use This" }), null);
    // Its request's first paragraph, and when it runs.
    assert.ok(within(examples).getByText(/^Write my weekly brief/));
    assert.equal(within(examples).queryByText(/runs_summary/), null);
    assert.ok(within(examples).getByText("Mondays at 8:41 UTC"));

    fireEvent.click(card);
    assert.equal((screen.getByLabelText("Name") as HTMLInputElement).value, brief.schedule.name);
    assert.equal(
      (screen.getByLabelText("What to ask") as HTMLTextAreaElement).value,
      brief.schedule.text,
    );
    // The form takes the cards' place; the toolbar stays.
    assert.equal(screen.queryByRole("list", { name: "Examples" }), null);
    assert.ok(toolbar().getByRole("button", { name: "New Automation" }));
  } finally {
    restore();
  }
});

test("New Automation starts a blank form, and its arrow starts one from an example", async () => {
  const { restore } = stubFetch({});
  try {
    render(
      <Automations
        schedules={[]}
        presets={[brief]}
        agents={agents}
        projects={[]}
        can={can}
        onChanged={() => {}}
        onSchedule={() => {}}
      />,
    );
    fireEvent.click(toolbar().getByRole("button", { name: "New Automation" }));
    assert.equal((screen.getByLabelText("Name") as HTMLInputElement).value, "");
    fireEvent.keyDown(toolbar().getByRole("button", { name: "Start from an example" }), {
      key: "ArrowDown",
    });
    fireEvent.click(await screen.findByRole("menuitem", { name: "Weekly brief" }));
    await waitFor(() =>
      assert.equal((screen.getByLabelText("Name") as HTMLInputElement).value, brief.schedule.name),
    );
  } finally {
    restore();
  }
});

test("with none yet, Automations is one line and Browse Examples, which opens the Examples tab", () => {
  const { restore } = stubFetch({});
  const opened: (string | undefined)[] = [];
  try {
    render(
      <Automations
        schedules={[]}
        presets={[brief]}
        agents={agents}
        projects={[]}
        can={can}
        onView={(view) => opened.push(view)}
        onChanged={() => {}}
        onSchedule={() => {}}
      />,
    );
    const browse = screen.getByRole("link", { name: "Browse Examples" });
    assert.equal(browse.getAttribute("href"), "/automations/examples");
    const empty = screen.getByText("No automations yet").parentElement as HTMLElement;
    assert.deepEqual(
      [...empty.querySelectorAll("a, button")].map((b) => b.textContent),
      ["Browse Examples"],
    );
    fireEvent.click(browse);
    fireEvent.click(screen.getByRole("tab", { name: "Automations" }));
    assert.deepEqual(opened, ["examples", undefined]);
  } finally {
    restore();
  }
});

test("search narrows the open tab and says when nothing matches", () => {
  const { restore } = stubFetch({});
  const schedule = (name: string, agent: string): ScheduleView => ({
    name,
    expression: "0 9 * * *",
    agent,
    text: "Report.",
    paused: false,
    next: [],
    recent: [],
  });
  try {
    render(
      <Automations
        schedules={[schedule("nightly", "lead"), schedule("standup", "scribe")]}
        presets={[brief]}
        agents={agents}
        projects={[]}
        can={can}
        onChanged={() => {}}
        onSchedule={() => {}}
      />,
    );
    const search = toolbar().getByRole("searchbox", { name: "Search automations" });
    fireEvent.change(search, { target: { value: "scribe" } });
    assert.ok(screen.getByRole("link", { name: "standup" }));
    assert.equal(screen.queryByRole("link", { name: "nightly" }), null);
    fireEvent.change(search, { target: { value: "nothing like it" } });
    assert.ok(screen.getByText("Nothing matches that search."));
  } finally {
    restore();
  }
});

test("readers see no New Automation", () => {
  const { restore } = stubFetch({});
  try {
    render(
      <Automations
        schedules={[]}
        agents={[]}
        projects={[]}
        can={() => false}
        onChanged={() => {}}
        onSchedule={() => {}}
      />,
    );
    assert.equal(screen.queryByRole("button", { name: "New Automation" }), null);
    // Examples are for a person who may make one, so a reader sees no tabs.
    assert.equal(screen.queryByRole("tablist"), null);
  } finally {
    restore();
  }
});

test("a schedule is a session, and picking Slack also posts its answer through the connection picked", async () => {
  let saved: Record<string, unknown> | undefined;
  const { restore } = stubFetch({
    "GET /api/v1/clients": () => ({
      clients: [connection("team-slack", "slack"), connection("acme-github", "github")],
      caps: {},
    }),
    "POST /api/v1/schedules": (body) => {
      saved = body as Record<string, unknown>;
      return saved;
    },
  });
  try {
    render(
      <Automations
        schedules={[]}
        agents={agents}
        projects={[]}
        can={can}
        onChanged={() => {}}
        onSchedule={() => {}}
      />,
    );
    fireEvent.click(toolbar().getByRole("button", { name: "New Automation" }));
    fireEvent.change(screen.getByLabelText("Name"), { target: { value: "nightly" } });
    fireEvent.change(screen.getByLabelText("What to ask"), {
      target: { value: "What failed overnight?" },
    });
    // No Send to field: a schedule is a session unless Slack or GitHub is picked.
    assert.equal(screen.queryByRole("button", { name: /^Send to:/ }), null);
    fireEvent.click(await screen.findByRole("button", { name: "Slack" }));
    fireEvent.change(screen.getByLabelText("Slack channel id"), { target: { value: "c0alerts1" } });
    fireEvent.click(screen.getByRole("button", { name: "Create Schedule" }));
    await waitFor(() => assert.ok(saved));
    assert.equal(saved?.deliver, "slack");
    assert.equal(saved?.deliver_client, "team-slack");
    assert.equal(saved?.deliver_to, "C0ALERTS1");
  } finally {
    restore();
  }
});

test("a schedule's card says where its answer goes", () => {
  const { restore } = stubFetch({});
  try {
    render(
      <Automations
        schedules={[
          {
            name: "nightly",
            expression: "0 9 * * *",
            agent: "lead",
            text: "Report.",
            deliver: "github",
            deliver_client: "acme-github",
            deliver_to: "acme/app#12",
            paused: false,
            next: [],
            recent: [],
          },
        ]}
        agents={agents}
        projects={[]}
        can={can}
        onChanged={() => {}}
        onSchedule={() => {}}
      />,
    );
    assert.ok(screen.getByText("GitHub acme/app#12"));
    assert.ok(screen.getByText("Active"));
  } finally {
    restore();
  }
});

test("a pending pause refreshes Automations after the page remounts", async () => {
  let schedule: ScheduleView = {
    name: "nightly",
    expression: "0 9 * * *",
    agent: "lead",
    text: "Report.",
    paused: false,
    next: [],
    recent: [],
  };
  let finishWrite = () => {};
  const write = new Promise<void>((resolve) => {
    finishWrite = resolve;
  });
  const { restore, seen } = stubFetch({
    "GET /api/v1/schedules": () => ({ schedules: [schedule] }),
    "POST /api/v1/schedules/nightly/pause": async () => {
      await write;
      schedule = { ...schedule, paused: true };
      return schedule;
    },
  });
  const props = {
    agents,
    projects: [],
    can,
    tick: 0,
    onSchedule: () => {},
    onOpenRun: () => {},
    onOpenAgent: () => {},
  };
  try {
    const detail = render(<AutomationPage {...props} selected="nightly" />);
    fireEvent.click(await screen.findByRole("switch", { name: "Schedule enabled" }));
    await waitFor(() => assert.ok(seen.some(({ path }) => path.endsWith("/pause"))));
    detail.unmount();

    render(<AutomationPage {...props} />);
    assert.ok(await screen.findByText("Active"));
    finishWrite();
    assert.ok(await screen.findByText("Paused"));
  } finally {
    finishWrite();
    restore();
  }
});
