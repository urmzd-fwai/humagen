import assert from "node:assert/strict";
import { afterEach, test } from "node:test";
import { defaultCopy } from "@humagen/components";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import type { Me, Preferences } from "./api.ts";
import { BillingSettings } from "./Billing.tsx";
import { stubFetch } from "./dom.ts";
import { HomePage } from "./HomePage.tsx";
import { knowReadiness } from "./readiness.ts";
import { settingsRoute, setupLeft } from "./settingsLinks.tsx";
import { corePackage } from "./store.fixtures.ts";
import { WorkspaceSetup } from "./WorkspaceSetup.tsx";

// The loader runs this file in a process of its own (workspace-setup.test.ts);
// a hook still acts only on what this file set up.
let net: ReturnType<typeof stubFetch> | undefined;
afterEach(() => {
  if (!net) return;
  cleanup();
  net.restore();
  net = undefined;
  knowReadiness({ permissions: [] });
  localStorage.clear();
});

const home = defaultCopy.home;
const tell = defaultCopy.supervision.fix;
const words = defaultCopy.workspaceSetup;
const at = "2026-12-09T10:00:00Z";

const who = (roles: string[], permissions: string[]): Me => ({
  principal: { subject: "ada", tenant: "acme", kind: "user", name: "Ada", roles },
  permissions,
});
const member = who(["member"], ["runs:read", "runs:write", "agents:read"]);
const admin = who(
  ["admin"],
  [
    "runs:read",
    "runs:write",
    "agents:read",
    "agents:write",
    "billing:read",
    "billing:write",
    "clients:read",
    "clients:write",
    "people:read",
  ],
);

function homePage() {
  render(
    <HomePage greeting={home.askLabel} canRun hasAgents>
      <form aria-label="Message" />
    </HomePage>,
  );
}

test("Home: while agents cannot answer, the composer's slot says so, and Set Up opens Set up for someone who may fix it", async () => {
  net = stubFetch({});
  knowReadiness({ ...admin, ready: { ok: false, cause: "no_provider" } });
  homePage();
  assert.ok(await screen.findByText(home.notReady));
  const setUp = screen.getByRole("link", { name: home.setUp });
  assert.equal(setUp.getAttribute("href"), "/settings/setup");
  assert.equal(screen.queryByRole("form", { name: "Message" }), null);
  // One title and one action, and nothing else on Home.
  assert.equal(screen.queryAllByRole("button").length, 0);
  assert.equal(net.seen.length, 0, "what the session read is not read again at once");
});

test("Home: a sandbox that cannot start sends someone who may fix it to Health", async () => {
  net = stubFetch({});
  knowReadiness({ ...admin, ready: { ok: false, cause: "sandbox_down" } });
  homePage();
  assert.equal(
    (await screen.findByRole("link", { name: home.setUp })).getAttribute("href"),
    "/settings/health",
  );
});

test("Home: anyone else may Tell an Admin, and is told once it is done", async () => {
  net = stubFetch({ "POST /api/v1/me/tell-admin": () => ({ cause: "key_unreadable", at }) });
  knowReadiness({ ...member, ready: { ok: false, cause: "key_unreadable" } });
  homePage();
  assert.ok(await screen.findByText(home.notReady));
  assert.equal(screen.queryByRole("link", { name: home.setUp }), null);
  fireEvent.click(screen.getByRole("button", { name: tell.tellAdmin }));
  await screen.findByText(tell.told);
  assert.equal(screen.queryByRole("button", { name: tell.tellAdmin }), null);
  assert.deepEqual(
    net.seen.map((r) => `${r.method} ${r.path}`),
    ["POST /api/v1/me/tell-admin"],
  );
});

test("Home: agents that can answer by the time someone tells the admins give the composer back", async () => {
  net = stubFetch({
    "POST /api/v1/me/tell-admin": () =>
      new Response(JSON.stringify({ error: "agents can answer" }), { status: 409 }),
    "GET /api/v1/me": () => ({ ...member, ready: { ok: true } }),
  });
  knowReadiness({ ...member, ready: { ok: false, cause: "no_provider" } });
  homePage();
  fireEvent.click(await screen.findByRole("button", { name: tell.tellAdmin }));
  await screen.findByRole("form", { name: "Message" });
  assert.equal(screen.queryByText(home.notReady), null);
});

test("Home: agents that can answer, or a server that does not say, leave the composer as it is", () => {
  net = stubFetch({});
  for (const ready of [{ ok: true }, undefined]) {
    knowReadiness({ ...admin, ready });
    homePage();
    assert.ok(screen.getByRole("form", { name: "Message" }));
    assert.equal(screen.queryByText(home.notReady), null);
    cleanup();
  }
});

const prefs = (notifications: Record<string, "immediate" | "digest" | "off">): Preferences => ({
  display_name: "",
  theme: "system",
  accent: "red",
  has_photo: false,
  photo_version: 0,
  pinned: [],
  muted: [],
  personal: {
    briefing: "",
    notifications,
    quiet_start: "",
    quiet_end: "",
    timezone: "America/Vancouver",
    remember: false,
    use_personal_memory_in_projects: false,
  },
});

/** A new workspace as Set up reads it: no provider, Core not installed, no limit, two waiting. */
function newWorkspace(over: Record<string, (body: unknown, q: URLSearchParams) => unknown> = {}) {
  return stubFetch({
    "GET /api/v1/me": () => ({ ...admin, ready: { ok: false, cause: "no_provider" } }),
    "GET /api/v1/model-providers": () => ({
      providers: [],
      kinds: ["anthropic", "openai", "google"],
    }),
    "GET /api/v1/store/packages": () => ({ packages: [corePackage()] }),
    "GET /api/v1/policies": () => ({ policies: [] }),
    "GET /api/v1/preferences": () =>
      prefs({ urgent: "immediate", normal: "digest", approval: "immediate" }),
    "GET /api/v1/clients": () => ({ clients: [], caps: { max: 10, max_per_surface: 10 } }),
    "GET /api/v1/connections/presets": () => [],
    "GET /api/v1/people": (_, q) => ({
      people: [],
      next: null,
      waiting:
        q.get("view") === "waiting"
          ? [
              { subject: "u-1", name: "Fox", first_seen: at, seen_at: at },
              { subject: "u-2", first_seen: at, seen_at: at },
            ]
          : undefined,
      grants: [],
    }),
    ...over,
  });
}

/** The step on screen: its section, named by its heading. */
const shown = () => {
  const el = document.querySelector("[data-setup]");
  assert.ok(el, "a step is on screen");
  return el as HTMLElement;
};
const rail = () => screen.getByRole("navigation", { name: words.steps });

test("Set up: a new workspace opens on its first step not done, one step a screen, and Next goes on", async () => {
  net = newWorkspace();
  const went: unknown[] = [];
  render(<WorkspaceSetup me={admin} onNavigate={(r) => went.push(r)} />);
  assert.ok(await screen.findByText(words.progress(1, 6)));
  assert.ok(screen.getByRole("heading", { level: 1, name: words.title }));
  assert.equal(shown().dataset.setup, "provider");
  assert.ok(screen.getByRole("heading", { level: 2, name: words.provider.title }));
  // Every step that applies is listed, done or not; Notifications is done.
  const listed = [...rail().querySelectorAll("[data-step]")].map(
    (li) => `${(li as HTMLElement).dataset.step}:${(li as HTMLElement).dataset.done}`,
  );
  assert.deepEqual(listed, [
    "provider:false",
    "agents:false",
    "spend:false",
    "notifications:true",
    "integrations:false",
    "people:false",
  ]);
  assert.equal(
    within(rail()).getAllByRole("link")[0]?.getAttribute("aria-current"),
    "step",
    "the rail says where the person is",
  );
  // Opened, it read no more than it shows, and changed nothing.
  assert.ok(net.seen.every((r) => r.method === "GET"));
  // A step is open, so the account menu's Settings opens here.
  assert.deepEqual(
    settingsRoute(() => true),
    { page: "settings", section: "setup" },
  );
  fireEvent.click(screen.getByRole("button", { name: words.next }));
  await waitFor(() => assert.equal(shown().dataset.setup, "agents"));
  assert.ok(screen.getByText(words.progress(2, 6)));
  assert.deepEqual(went, [{ page: "settings", section: "setup", step: "agents" }]);
  // A step in the rail opens in place, at its own address.
  const spend = within(rail()).getByRole("link", { name: new RegExp(words.spend.title) });
  assert.equal(spend.getAttribute("href"), "/settings/setup/spend");
  fireEvent.click(spend);
  await waitFor(() => assert.equal(shown().dataset.setup, "spend"));
});

test("Set up: someone with no name of their own is asked for one first, filled in with the server's offer", async () => {
  const saved: Preferences[] = [];
  net = newWorkspace({
    "PATCH /api/v1/preferences": (body) => ({ ...prefs({}), ...(body as object) }),
  });
  const developer: Me = { ...admin, ask_name: true, suggested_name: "Rowan Vale" };
  render(<WorkspaceSetup me={developer} onPrefs={(p) => saved.push(p)} />);
  assert.ok(await screen.findByText(words.progress(1, 7)));
  assert.equal(shown().dataset.setup, "name");
  assert.equal(shown().dataset.done, "false");
  assert.ok(screen.getByRole("heading", { level: 2, name: words.name.title }));
  const name = screen.getByLabelText(words.name.label) as HTMLInputElement;
  assert.equal(name.value, "Rowan Vale");
  assert.ok(!net.seen.some((r) => r.method === "PATCH"), "nothing is saved before Save Name");
  fireEvent.click(screen.getByRole("button", { name: words.name.save }));
  await waitFor(() => assert.equal(shown().dataset.done, "true"));
  // The same override Profile writes, with the saved theme and accent.
  assert.deepEqual(net.seen.find((r) => r.method === "PATCH")?.body, {
    display_name: "Rowan Vale",
    theme: "system",
    accent: "red",
  });
  assert.equal(saved[0]?.display_name, "Rowan Vale");
  // Saved, the step stays in the rail, done, and Next is the one primary.
  assert.equal(document.querySelector('[data-step="name"]')?.getAttribute("data-done"), "true");
});

test("Set up: with nothing offered the name starts empty, and Next goes on with the name from sign-in", async () => {
  net = newWorkspace();
  render(<WorkspaceSetup me={{ ...admin, ask_name: true }} />);
  const name = (await screen.findByLabelText(words.name.label)) as HTMLInputElement;
  assert.equal(name.value, "");
  assert.ok((screen.getByRole("button", { name: words.name.save }) as HTMLButtonElement).disabled);
  fireEvent.click(screen.getByRole("button", { name: words.next }));
  await waitFor(() => assert.equal(shown().dataset.setup, "provider"));
  assert.ok(!net.seen.some((r) => r.method === "PATCH"));
});

test("Set up: a name from sign-in, or one saved since, is never asked for", async () => {
  net = newWorkspace({
    "GET /api/v1/preferences": () => ({ ...prefs({}), display_name: "Rowan" }),
  });
  render(<WorkspaceSetup me={{ ...admin, ask_name: true }} />);
  assert.ok(await screen.findByText(words.progress(1, 6)));
  assert.equal(document.querySelector('[data-step="name"]'), null);
  cleanup();
  net.restore();
  net = newWorkspace();
  render(<WorkspaceSetup me={admin} />);
  assert.ok(await screen.findByText(words.progress(1, 6)));
  assert.equal(document.querySelector('[data-step="name"]'), null);
});

test("Set up: a provider is chosen from a list, and only then its form opens under it", async () => {
  let ready = false;
  net = newWorkspace({
    "GET /api/v1/me": () => ({
      ...admin,
      ready: ready ? { ok: true } : { ok: false, cause: "no_provider" },
    }),
    "GET /api/v1/model-providers": () => ({
      providers: ready ? [{ name: "anthropic", declared: true, kind: "anthropic" }] : [],
      kinds: ["anthropic", "openai", "google", "fireworks"],
      key_refs: [],
    }),
    "PUT /api/v1/model-providers/anthropic": (body) => {
      ready = true;
      return { name: "anthropic", ...(body as object), key_stored: true };
    },
  });
  render(<WorkspaceSetup me={admin} step="provider" />);
  const anthropic = await screen.findByRole("button", { name: "Anthropic" });
  assert.equal(
    screen.queryByRole("button", { name: "Fireworks" }),
    null,
    "an opt-in provider cannot start the built-in agent",
  );
  assert.equal(screen.queryByLabelText(words.provider.key), null, "no form before a choice");
  assert.equal(anthropic.getAttribute("aria-expanded"), "false");
  fireEvent.click(anthropic);
  assert.equal(anthropic.getAttribute("aria-expanded"), "true");
  const form = screen.getByRole("form", { name: "Anthropic" });
  assert.ok(within(form).getByRole("link", { name: words.provider.openKeys("Anthropic") }));
  const save = within(form).getByRole("button", { name: words.provider.save("Anthropic") });
  assert.ok((save as HTMLButtonElement).disabled, "nothing to save without a key");
  fireEvent.change(within(form).getByLabelText(words.provider.key), {
    target: { value: "sk-ant-1" },
  });
  fireEvent.click(save);
  await waitFor(() => assert.ok(screen.getByText(words.provider.answers("Anthropic"))));
  assert.deepEqual(net.seen.find((r) => r.method === "PUT")?.body, {
    kind: "anthropic",
    key: "sk-ant-1",
  });
  assert.equal(shown().dataset.done, "true");
});

test("Set up: Core lists each agent's tools, and Install Core installs it", async () => {
  let changed = 0;
  net = newWorkspace({
    "POST /api/v1/store/packages/humagen%2Fcore/install": () => ({
      package: { ...corePackage(), installed: true, missing: [] },
      added: ["humagen-writer", "humagen-analyst"],
    }),
  });
  render(<WorkspaceSetup me={admin} step="agents" onAgentsChanged={() => changed++} />);
  await screen.findByRole("heading", { level: 2, name: words.core.title });
  assert.match(shown().textContent ?? "", /file_write, file_read/);
  assert.ok(!net.seen.some((r) => r.method === "POST"), "nothing is installed before Install Core");
  fireEvent.click(screen.getByRole("button", { name: words.core.install }));
  await waitFor(() => assert.equal(shown().dataset.done, "true"));
  assert.ok(within(shown()).getByText(words.core.installed));
  assert.equal(changed, 1);
  assert.deepEqual(
    net.seen.filter((r) => r.method === "POST").map((r) => r.path),
    ["/api/v1/store/packages/humagen%2Fcore/install"],
  );
});

test("Set up: the spend limit starts at $50 a month, asks for approval when reached, and saves on Save Limit", async () => {
  net = newWorkspace({
    "PUT /api/v1/policies": (body) => ({ ...(body as object), version: 1, updated_at: at }),
  });
  render(<WorkspaceSetup me={admin} step="spend" />);
  const amount = (await screen.findByLabelText(words.spend.amount("month"))) as HTMLInputElement;
  assert.equal(amount.value, "50");
  fireEvent.click(screen.getByRole("button", { name: words.spend.save }));
  await waitFor(() => assert.equal(shown().dataset.done, "true"));
  const saved = net.seen.find((r) => r.method === "PUT")?.body as Record<string, unknown>;
  assert.equal(saved.max_grant, 5_000_000);
  assert.deepEqual(
    { spend: saved.spend_limit, period: saved.period, action: saved.action, scope: saved.scope },
    { spend: 50_000_000, period: "month", action: "approve", scope: { kind: "tenant" } },
  );
});

test("Set up: a positive dollar cap is required and a custom cap is saved in micro-USD", async () => {
  net = newWorkspace({
    "PUT /api/v1/policies": (body) => ({ ...(body as object), version: 1, updated_at: at }),
  });
  render(<WorkspaceSetup me={admin} step="spend" />);
  const cap = (await screen.findByLabelText(
    defaultCopy.limitApproval.maxGrant,
  )) as HTMLInputElement;
  assert.equal(cap.value, "5");
  const save = screen.getByRole("button", { name: words.spend.save }) as HTMLButtonElement;
  for (const value of ["", "0", "-1", "1e999"]) {
    fireEvent.change(cap, { target: { value } });
    assert.equal(save.disabled, true);
  }
  assert.ok(!net.seen.some((r) => r.method === "PUT"));
  fireEvent.change(cap, { target: { value: "2.75" } });
  fireEvent.click(save);
  await waitFor(() => assert.equal(shown().dataset.done, "true"));
  const saved = net.seen.find((r) => r.method === "PUT")?.body as Record<string, unknown>;
  assert.equal(saved.max_grant, 2_750_000);
});

for (const action of ["block", "approve"]) {
  test(`Set up: editing spend preserves an existing ${action} policy`, async () => {
    const policy = {
      scope: { kind: "tenant" },
      period: "day",
      action,
      spend_limit: 20_000_000,
      max_tokens: 10000,
      version: 2,
      updated_at: at,
      ...(action === "approve" ? { max_grant: 750_000, max_grant_tokens: 1000 } : {}),
    };
    net = newWorkspace({
      "GET /api/v1/policies": () => ({ policies: [policy] }),
      "PUT /api/v1/policies": (body) => ({ ...(body as object), version: 3, updated_at: at }),
    });
    render(<WorkspaceSetup me={admin} step="spend" />);
    const spend = await screen.findByLabelText(words.spend.amount("day"));
    const cap = screen.queryByLabelText(
      defaultCopy.limitApproval.maxGrant,
    ) as HTMLInputElement | null;
    assert.equal(cap?.value, action === "approve" ? "0.75" : undefined);
    fireEvent.change(spend, { target: { value: "25" } });
    fireEvent.click(screen.getByRole("button", { name: words.spend.save }));
    await waitFor(() => assert.ok(net?.seen.some((r) => r.method === "PUT")));
    const saved = net.seen.find((r) => r.method === "PUT")?.body as Record<string, unknown>;
    assert.equal(saved.spend_limit, 25_000_000);
    assert.equal(saved.action, action);
    assert.equal(saved.max_grant, policy.max_grant);
    assert.equal(saved.max_grant_tokens, policy.max_grant_tokens);
    assert.equal(saved.max_tokens, policy.max_tokens);
  });
}

test("Set up: integrations are listed by category, and Slack's numbered form opens only when chosen", async () => {
  let clients: unknown[] = [];
  net = newWorkspace({
    "GET /api/v1/agents": () => ({ agents: [{ spec: { name: "humagen" } }], jobs: {} }),
    "GET /api/v1/clients": () => ({ clients, caps: { max: 10, max_per_surface: 10 } }),
    "POST /api/v1/clients": (body) => {
      clients = [{ ...(body as object), version: 1, enabled: true }];
      return clients[0];
    },
  });
  render(<WorkspaceSetup me={admin} step="integrations" />);
  await screen.findByRole("heading", { level: 2, name: words.integrations.title });
  assert.ok(screen.getByRole("heading", { level: 3, name: words.integrations.categories.chat }));
  assert.ok(screen.getByRole("heading", { level: 3, name: words.integrations.categories.code }));
  assert.equal(screen.queryByRole("form"), null, "no form before a choice");
  fireEvent.click(screen.getByRole("button", { name: new RegExp(`^${words.integrations.slack}`) }));
  const form = screen.getByRole("form", { name: words.integrations.slack });
  assert.deepEqual(
    within(form)
      .getAllByRole("listitem")
      .map((li) => li.textContent?.slice(0, 1)),
    ["1", "2", "3", "4"],
  );
  assert.equal(screen.queryByRole("form", { name: words.integrations.github }), null);
  const connect = within(form).getByRole("button", { name: words.integrations.connect });
  assert.ok((connect as HTMLButtonElement).disabled);
  const fill = (label: string, value: string) =>
    fireEvent.change(within(form).getByLabelText(label), { target: { value } });
  fill(words.integrations.team, "T0123ABC");
  fill(words.integrations.token, "xoxb-1");
  fill(words.integrations.signing, "s3cret");
  // The select shows its first option before the form takes it as the agent,
  // and a click on Connect while it is still disabled does nothing. Wait for
  // Connect, not for the select.
  await waitFor(() => assert.equal((connect as HTMLButtonElement).disabled, false));
  assert.equal(
    (within(form).getByLabelText(words.integrations.agent) as HTMLSelectElement).value,
    "humagen",
  );
  fireEvent.click(connect);
  await waitFor(() => assert.ok(screen.getByText(words.integrations.connected)));
  const sent = net.seen.find((r) => r.method === "POST")?.body as Record<string, unknown>;
  assert.deepEqual(
    { surface: sent.surface, identity: sent.identity, agent: sent.default_agent },
    { surface: "slack", identity: { team: "T0123ABC" }, agent: "humagen" },
  );
  assert.equal(shown().dataset.done, "true");
});

test("Set up: where the workspace may install Slack itself, its form is the one Install step", async () => {
  net = newWorkspace({
    "GET /api/v1/connections/presets": () => [
      {
        id: "slack",
        name: "Slack",
        kind: "client_oauth",
        available: true,
        connected: false,
        scope: "workspace",
      },
    ],
  });
  render(<WorkspaceSetup me={admin} step="integrations" />);
  fireEvent.click(
    await screen.findByRole("button", { name: new RegExp(`^${words.integrations.slack}`) }),
  );
  assert.ok(screen.getByRole("button", { name: words.integrations.install("Slack") }));
  assert.equal(screen.queryByLabelText(words.integrations.token), null);
});

test("Set up: Skip and Finish lead to the app, and Set up stops opening by itself", async () => {
  for (const [step, press] of [
    ["provider", words.skip],
    ["people", words.finish],
  ] as const) {
    net = newWorkspace();
    const went: unknown[] = [];
    render(<WorkspaceSetup me={admin} step={step} onNavigate={(r) => went.push(r)} />);
    fireEvent.click(await screen.findByRole("button", { name: press }));
    assert.deepEqual(went, [{ page: "new" }]);
    assert.ok(setupLeft());
    // Settings opens on its first section now, and still lists Set up.
    assert.deepEqual(
      settingsRoute(() => true),
      { page: "settings", section: "profile" },
    );
    cleanup();
    net.restore();
    localStorage.clear();
  }
  net = undefined;
});

test("Set up: shows only the steps a person may take, and People only while someone waits", async () => {
  const reader = who(["manager"], ["runs:read", "agents:read", "agents:write", "people:read"]);
  net = newWorkspace();
  render(<WorkspaceSetup me={reader} />);
  assert.ok(await screen.findByText(words.progress(1, 3)));
  const listed = [...rail().querySelectorAll("[data-step]")].map(
    (li) => (li as HTMLElement).dataset.step,
  );
  assert.deepEqual(listed, ["agents", "notifications", "people"]);
  assert.ok(
    !net.seen.some((r) =>
      ["/api/v1/policies", "/api/v1/clients", "/api/v1/model-providers"].includes(r.path),
    ),
  );
  cleanup();
  net.restore();
  net = newWorkspace({
    "GET /api/v1/people": () => ({ people: [], next: null, waiting: [], grants: [] }),
  });
  render(<WorkspaceSetup me={reader} />);
  assert.ok(await screen.findByText(words.progress(1, 2)));
  assert.equal(document.querySelector('[data-step="people"]'), null);
});

test("Limits from Set up: $50 a month, asking for approval when reached, saved only on Save", async () => {
  net = stubFetch({
    "GET /api/v1/policies": () => ({ policies: [] }),
    "GET /api/v1/usage": () => ({ scopes: [] }),
    "GET /api/v1/policies/history": () => ({ changes: [] }),
    "PUT /api/v1/policies": (body) => ({ ...(body as object), version: 1, updated_at: at }),
  });
  render(<BillingSettings projects={[]} agents={[]} canWrite draft="spend" />);
  const spend = (await screen.findAllByLabelText("Spend"))[0] as HTMLInputElement;
  assert.equal(spend.value, "50");
  assert.equal(
    (screen.getByLabelText(defaultCopy.limitApproval.whenReached) as HTMLSelectElement).value,
    "approve",
  );
  assert.ok(!net.seen.some((r) => r.method === "PUT"), "nothing is saved before Save");
  const cap = screen.getByLabelText(defaultCopy.limitApproval.maxGrant) as HTMLInputElement;
  const save = screen.getByRole("button", { name: "Save Limits" }) as HTMLButtonElement;
  assert.equal(cap.value, "5");
  fireEvent.change(cap, { target: { value: "" } });
  assert.equal(save.disabled, true);
  assert.ok(screen.getByText(defaultCopy.limitApproval.grantHint));
  fireEvent.change(cap, { target: { value: "5" } });
  fireEvent.click(save);
  await waitFor(() => assert.ok(net?.seen.some((r) => r.method === "PUT")));
  const saved = net.seen.find((r) => r.method === "PUT")?.body as Record<string, unknown>;
  assert.equal(saved.max_grant, 5_000_000);
  assert.deepEqual(
    { spend: saved.spend_limit, period: saved.period, action: saved.action, scope: saved.scope },
    { spend: 50_000_000, period: "month", action: "approve", scope: { kind: "tenant" } },
  );
});

test("Limits: a spend limit already set is shown as it is, not the draft", async () => {
  net = stubFetch({
    "GET /api/v1/policies": () => ({
      policies: [
        {
          scope: { kind: "tenant" },
          period: "day",
          spend_limit: 20_000_000,
          action: "block",
          version: 3,
          updated_at: at,
        },
      ],
    }),
    "GET /api/v1/usage": () => ({ scopes: [] }),
    "GET /api/v1/policies/history": () => ({ changes: [] }),
  });
  render(<BillingSettings projects={[]} agents={[]} canWrite draft="spend" />);
  const spend = (await screen.findAllByLabelText("Spend"))[0] as HTMLInputElement;
  assert.equal(spend.value, "20");
  assert.equal(
    (screen.getByLabelText(defaultCopy.limitApproval.whenReached) as HTMLSelectElement).value,
    "block",
  );
});
