import assert from "node:assert/strict";
import { afterEach, test } from "node:test";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import type { PersonContext, PersonContextInput } from "./api.ts";
import { stubFetch } from "./dom.ts";
import { YourToolServers } from "./ToolServers.tsx";

// The loader imports every DOM file into one process, so the hook acts only
// on what this file set up.
let net: ReturnType<typeof stubFetch> | undefined;
afterEach(() => {
  if (!net) return;
  cleanup();
  net.restore();
  net = undefined;
});

const starts = ["op://People/lee/"];

function serve(initial: PersonContext) {
  let cur = initial;
  return {
    "GET /api/v1/me/context": () => cur,
    "POST /api/v1/me/tool-servers/review": (body: unknown) => ({ ...(body as object), tools: [] }),
    "PUT /api/v1/me/context": (body: unknown) => {
      const input = body as PersonContextInput;
      if (input.version !== cur.version)
        return new Response(JSON.stringify({ error: "changed since it was read" }), {
          status: 409,
        });
      cur = {
        ...cur,
        run: input.run ?? {},
        tool_servers: input.tool_servers ?? [],
        version: cur.version + 1,
      };
      return cur;
    },
  };
}

test("a person adds a server by its address and a reference, and the write keeps their run settings", async () => {
  net = stubFetch(
    serve({ run: { preferences: { model: "offline/echo" } }, tool_servers: [], version: 2 }),
  );
  render(<YourToolServers references={starts} />);
  fireEvent.click(await screen.findByRole("button", { name: "Add MCP" }));
  const form = await screen.findByRole("form", { name: "New MCP" });
  fireEvent.change(screen.getByLabelText(/^Name/), { target: { value: "issues" } });
  fireEvent.change(screen.getByLabelText(/^URL/), {
    target: { value: "https://issues.example.com/mcp" },
  });
  fireEvent.change(screen.getByLabelText(/^Credential reference/), {
    target: { value: "op://People/lee/issues" },
  });
  fireEvent.submit(form);
  assert.ok(await screen.findByText("No tools offered."));
  assert.ok(!net.seen.some((r) => r.method === "PUT"));
  fireEvent.click(screen.getByRole("button", { name: "Approve Tool List" }));
  assert.ok(await screen.findByRole("listitem", { name: "issues" }));
  assert.ok(screen.getByText(/reads op:\/\/People\/lee\/issues/));
  const put = net.seen.find((r) => r.method === "PUT");
  assert.deepEqual(put?.body, {
    run: { preferences: { model: "offline/echo" } },
    tool_servers: [
      {
        name: "issues",
        url: "https://issues.example.com/mcp",
        credential: "op://People/lee/issues",
        tools: [],
      },
    ],
    version: 2,
  });
});

test("a reference outside the person's own starts is refused before anything is sent", async () => {
  net = stubFetch(serve({ run: {}, tool_servers: [], version: 0 }));
  render(<YourToolServers references={starts} />);
  fireEvent.click(await screen.findByRole("button", { name: "Add MCP" }));
  const form = await screen.findByRole("form", { name: "New MCP" });
  fireEvent.change(screen.getByLabelText(/^Name/), { target: { value: "issues" } });
  fireEvent.change(screen.getByLabelText(/^URL/), {
    target: { value: "https://issues.example.com/mcp" },
  });
  fireEvent.change(screen.getByLabelText(/^Credential reference/), {
    target: { value: "op://Shared/team/x" },
  });
  fireEvent.submit(form);
  assert.ok(await screen.findByText(/not somewhere this workspace lets references live/));
  assert.ok(!net.seen.some((r) => r.method === "PUT"));
});

test("a person removes a server, and one who may not change them sees them with nothing to press", async () => {
  const one: PersonContext = {
    run: {},
    tool_servers: [{ name: "notes", url: "https://mcp.example.com/notes" }],
    version: 4,
  };
  net = stubFetch(serve(one));
  const { unmount } = render(<YourToolServers references={starts} />);
  fireEvent.click(await screen.findByRole("button", { name: "Remove notes" }));
  // Settle on plain timers: a DOM wait started while the write is in flight can stall happy-dom.
  for (let i = 0; i < 200 && !net.seen.some((r) => r.method === "PUT"); i++)
    await new Promise((done) => setTimeout(done, 5));
  await new Promise((done) => setTimeout(done, 30));
  assert.equal(screen.queryByRole("listitem", { name: "notes" }), null);
  assert.deepEqual(net.seen.find((r) => r.method === "PUT")?.body, {
    run: {},
    tool_servers: [],
    version: 4,
  });
  unmount();
  net.restore();

  net = stubFetch(serve(one));
  render(<YourToolServers references={starts} canConnect={false} />);
  assert.ok(await screen.findByRole("listitem", { name: "notes" }));
  assert.ok(screen.getByText("Reached without a credential."));
  for (const name of ["Add MCP", "Remove notes"])
    assert.ok(!screen.queryByRole("button", { name }), `${name} is offered`);
  await waitFor(() => assert.ok(!net?.seen.some((r) => r.method !== "GET")));
});

test("an existing server's changed list is reviewed before a new snapshot is saved", async () => {
  const initial: PersonContext = {
    run: {},
    version: 2,
    tool_servers: [{ name: "notes", url: "https://mcp.example.com" }],
  };
  net = stubFetch({
    ...serve(initial),
    "POST /api/v1/me/tool-servers/review": (body: unknown) => ({
      ...(body as object),
      tools: [
        {
          name: "delete_note",
          description: "Delete a note",
          schema_hash: "abc",
          class: "write",
          input_schema: { type: "object" },
        },
      ],
    }),
  });
  render(<YourToolServers references={starts} />);
  fireEvent.click(await screen.findByRole("button", { name: "Review Tools" }));
  assert.ok(await screen.findByText("delete_note"));
  assert.ok(screen.getByText("Write, approval required"));
  assert.ok(!net.seen.some((r) => r.method === "PUT"));
  fireEvent.click(screen.getByRole("button", { name: "Approve Tool List" }));
  await waitFor(() => assert.equal(net?.seen.filter((r) => r.method === "PUT").length, 1));
  const saved = net.seen.find((r) => r.method === "PUT")?.body as PersonContextInput;
  assert.equal(saved.version, 2);
  assert.equal(saved.tool_servers?.[0]?.tools?.[0]?.name, "delete_note");
});

test("tool connections name allowed hosts and refuse unknown hosts before discovery", async () => {
  net = stubFetch(serve({ run: {}, tool_servers: [], version: 0 }));
  render(<YourToolServers references={[]} allowedHosts={["allowed.example.com"]} />);
  fireEvent.click(await screen.findByRole("button", { name: "Add MCP" }));
  // The allowed hosts are said where an MCP is added, not on the page.
  assert.ok(await screen.findByText("Allowed hosts: allowed.example.com."));
  fireEvent.change(screen.getByLabelText(/^Name/), { target: { value: "notes" } });
  fireEvent.change(screen.getByLabelText(/^URL/), {
    target: { value: "https://other.example.com/mcp" },
  });
  fireEvent.submit(screen.getByRole("form", { name: "New MCP" }));
  await screen.findByText("This host is not allowed. Allowed hosts: allowed.example.com.");
  assert.equal(net.seen.filter((r) => r.method === "POST").length, 0);
});

test("empty tool connection submission explains the missing name", async () => {
  net = stubFetch(serve({ run: {}, tool_servers: [], version: 0 }));
  render(<YourToolServers references={[]} />);
  fireEvent.click(await screen.findByRole("button", { name: "Add MCP" }));
  fireEvent.submit(screen.getByRole("form", { name: "New MCP" }));
  await screen.findByText("A name is lower case letters, digits and dashes, at most 63.");
  assert.equal(net.seen.filter((r) => r.method === "POST").length, 0);
});
