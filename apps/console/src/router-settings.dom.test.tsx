import assert from "node:assert/strict";
import { afterEach, test } from "node:test";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import type { Me, Preferences, RouterSettings as Router, Settings as Workspace } from "./api.ts";
import { stubFetch } from "./dom.ts";
import { RouterSettings } from "./RouterSettings.tsx";
import { Settings } from "./Settings.tsx";

// Workspace settings › Workspace › Routing: the model that asks agents
// whether to take a message that names none. Off until turned on, and saved
// on its own route.

let net: ReturnType<typeof stubFetch> | undefined;
afterEach(() => {
  if (!net) return;
  cleanup();
  net.restore();
  net = undefined;
});

const setup = {
  providers: [
    { name: "anthropic", declared: true, source: "deployment" },
    { name: "small", declared: true, source: "workspace", kind: "openai" },
    { name: "openai", declared: false },
  ],
  kinds: ["anthropic", "google", "openai"],
};

const toggle = () =>
  screen.getByRole("switch", { name: "Let agents join on their own" }) as HTMLButtonElement;
const provider = () => screen.getByLabelText("Router provider") as HTMLSelectElement;
const model = () => screen.getByLabelText("Router model") as HTMLInputElement;

/** The router bodies sent to its route, in order. */
const sent = () =>
  (net?.seen ?? [])
    .filter((r) => r.method === "PUT" && r.path === "/api/v1/settings/router")
    .map((r) => r.body as Router);

test("the router is off, cannot be turned on until a provider and a model are chosen, and saves on its own route", async () => {
  net = stubFetch({
    "GET /api/v1/model-providers": () => setup,
    "PUT /api/v1/settings/router": (body) => body,
  });
  let shown: Router | undefined;
  const view = () => (
    <RouterSettings router={shown} canEdit onSaved={(r) => (shown = r)} onProblem={() => {}} />
  );
  const { rerender } = render(view());
  assert.equal(toggle().getAttribute("aria-checked"), "false");
  assert.ok(toggle().disabled, "on with nothing to run on");
  // Only providers that are set up are offered.
  await waitFor(() => assert.ok(screen.getByRole("option", { name: "small" })));
  assert.equal(screen.queryByRole("option", { name: "openai" }), null);

  fireEvent.change(provider(), { target: { value: "small" } });
  await waitFor(() => assert.deepEqual(shown, { enabled: false, provider: "small", model: "" }));
  rerender(view());
  fireEvent.blur(model(), { target: { value: " tiny-1 " } });
  await waitFor(() => assert.equal(shown?.model, "tiny-1"));
  rerender(view());
  assert.ok(!toggle().disabled);
  fireEvent.click(toggle());
  await waitFor(() => assert.equal(shown?.enabled, true));

  // Taking the provider away turns it off.
  rerender(view());
  fireEvent.change(provider(), { target: { value: "" } });
  await waitFor(() => assert.deepEqual(shown, { enabled: false, provider: "", model: "tiny-1" }));
  assert.equal(sent().length, 4);
});

test("a refused save says why", async () => {
  net = stubFetch({
    "GET /api/v1/model-providers": () => setup,
    "PUT /api/v1/settings/router": () =>
      new Response(JSON.stringify({ error: "the router's provider is not set up" }), {
        status: 400,
      }),
  });
  let problem: string | null = null;
  render(
    <RouterSettings
      router={{ enabled: false, provider: "", model: "" }}
      canEdit
      onSaved={() => assert.fail("saved")}
      onProblem={(m) => (problem = m)}
    />,
  );
  await waitFor(() => assert.ok(screen.getByRole("option", { name: "small" })));
  fireEvent.change(provider(), { target: { value: "small" } });
  await waitFor(() => assert.match(problem ?? "", /not set up/));
});

test("someone who cannot manage model providers sees the router and is told why it is off", async () => {
  net = stubFetch({ "GET /api/v1/model-providers": () => setup });
  render(
    <RouterSettings
      router={{ enabled: true, provider: "gone", model: "tiny-1" }}
      canEdit={false}
      onSaved={() => assert.fail("saved")}
      onProblem={() => {}}
    />,
  );
  assert.equal(toggle().getAttribute("aria-checked"), "true");
  assert.ok(toggle().disabled && provider().disabled && model().disabled);
  // A saved provider no longer offered is still shown as saved.
  assert.equal(provider().value, "gone");
  assert.ok(screen.getByText(/Only someone who can manage model providers can change routing/));
  await waitFor(() => assert.ok(net?.seen.some((r) => r.path === "/api/v1/model-providers")));
  assert.equal(sent().length, 0);
});

const admin: Me = {
  principal: { subject: "ada", tenant: "acme", kind: "user", name: "Ada", roles: ["admin"] },
  permissions: ["agents:read", "agents:write", "clients:write"],
};
const prefs: Preferences = {
  display_name: "Ada",
  theme: "system",
  accent: "red",
  has_photo: false,
  photo_version: 0,
  pinned: [],
  muted: [],
};
const workspace: Workspace = {
  history: "recent",
  history_limit: 12000,
  title_agent: "",
  memory_agent: "",
  triage_agent: "",
  memory_auto_approve: false,
  router: { enabled: true, provider: "small", model: "tiny-1" },
};

test("a workspace settings save never carries the router, so it cannot put back another admin's", async () => {
  net = stubFetch({
    "GET /api/v1/model-providers": () => setup,
    "PUT /api/v1/settings": (body) => ({ ...workspace, ...(body as object) }),
  });
  const noop = () => {};
  render(
    <Settings
      me={admin}
      prefs={prefs}
      workspace={workspace}
      agents={[]}
      projects={[]}
      canAdmin
      section="workspace"
      onSection={noop}
      onPrefs={noop}
      onWorkspace={noop}
    />,
  );
  fireEvent.click(screen.getByRole("switch", { name: "Carry the conversation forward" }));
  await waitFor(() => assert.ok(net?.seen.some((r) => r.method === "PUT")));
  const put = net.seen.find((r) => r.method === "PUT" && r.path === "/api/v1/settings");
  assert.ok(put, "the settings were saved");
  assert.equal((put.body as Record<string, unknown>).history, "none");
  assert.ok(!("router" in (put.body as object)), "a settings save sent the router");
  assert.equal(sent().length, 0);
});
