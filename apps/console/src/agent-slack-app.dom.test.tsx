import assert from "node:assert/strict";
import { afterEach, test } from "node:test";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { AgentSlackApp } from "./AgentSlackApp.tsx";
import { stubFetch } from "./dom.ts";

let net: ReturnType<typeof stubFetch> | undefined;
afterEach(() => {
  cleanup();
  net?.restore();
  net = undefined;
});

const unlinked = {
  manifest: { display_information: { name: "Barbara" } },
  create_url: "https://api.slack.com/apps?new_app=1&manifest_json=%7B%7D",
};

test("an agent's own Slack app is created from its manifest and connected from its token", async () => {
  let sent: unknown;
  net = stubFetch({
    "GET /api/v1/agents/barbara/slack-app": () => unlinked,
    "POST /api/v1/agents/barbara/slack-app": (body) => {
      sent = body;
      return { ...unlinked, client: "slack-barbara", bot_user: "U0BARB" };
    },
  });
  render(<AgentSlackApp name="barbara" canLink />);
  const create = (await screen.findByText("Create in Slack")) as HTMLAnchorElement;
  assert.equal(create.getAttribute("href"), unlinked.create_url);
  const connect = screen.getByText("Connect") as HTMLButtonElement;
  assert.ok(connect.disabled, "nothing to connect without a bot token");
  fireEvent.change(screen.getByLabelText("Bot token"), { target: { value: "xoxb-1" } });
  fireEvent.change(screen.getByLabelText("Signing secret"), { target: { value: "sig" } });
  fireEvent.click(connect);
  await screen.findByText(/Connected as slack-barbara/);
  assert.deepEqual(sent, { token: { value: "xoxb-1" }, signing_secret: { value: "sig" } });
});

test("someone who may not connect clients sees whether the agent has its own app, and whom to ask", async () => {
  net = stubFetch({ "GET /api/v1/agents/barbara/slack-app": () => unlinked });
  render(<AgentSlackApp name="barbara" canLink={false} />);
  await screen.findByText("Ask a workspace admin to connect one.");
  assert.equal(screen.queryByText("Create in Slack"), null);
});

test("an old Slack address shows the bot's setup only to someone who may connect one", async () => {
  const { AgentIntegrations } = await import("./AgentIntegrations.tsx");
  net = stubFetch({ "GET /api/v1/agents/barbara/slack-app": () => unlinked });
  const view = render(
    <AgentIntegrations
      name="barbara"
      canLink={false}
      open="slack"
      github={<p>rules</p>}
      githubSet={false}
    />,
  );
  await screen.findByText("Ask a workspace admin to connect one.");
  assert.equal(screen.queryByLabelText("Bot token"), null);
  assert.equal(screen.queryByLabelText("Signing secret"), null);
  view.rerender(
    <AgentIntegrations
      name="barbara"
      canLink
      open="slack"
      github={<p>rules</p>}
      githubSet={false}
    />,
  );
  assert.ok(await screen.findByLabelText("Bot token"));
});

test("Add Integration offers only what the reader may set up", async () => {
  const { AgentIntegrations } = await import("./AgentIntegrations.tsx");
  net = stubFetch({ "GET /api/v1/agents/barbara/slack-app": () => unlinked });
  const view = render(
    <AgentIntegrations
      name="barbara"
      canLink={false}
      canEdit={false}
      github={<p>rules</p>}
      githubSet={false}
    />,
  );
  await screen.findByText("None yet");
  // Neither a Slack bot nor GitHub review rules: nothing to add.
  assert.equal(screen.queryByRole("button", { name: "Add Integration" }), null);
  view.rerender(
    <AgentIntegrations
      name="barbara"
      canLink={false}
      canEdit
      github={<p>rules</p>}
      githubSet={false}
    />,
  );
  fireEvent.click(await screen.findByRole("button", { name: "Add Integration" }));
  assert.ok(screen.getByRole("button", { name: "GitHub reviews" }));
  assert.equal(screen.queryByRole("button", { name: "Slack bot" }), null);
});
