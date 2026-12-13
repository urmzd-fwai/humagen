import assert from "node:assert/strict";
import { test } from "node:test";
import { api, call, forgetReads, opening, writtenBy } from "./api.ts";

function counting(): { asked: string[]; restore: () => void } {
  const real = globalThis.fetch;
  const asked: string[] = [];
  globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
    asked.push(`${init?.method ?? "GET"} ${String(input)}`);
    return new Response(JSON.stringify({ providers: [], agents: [] }));
  }) as typeof fetch;
  forgetReads();
  return { asked, restore: () => (globalThis.fetch = real) };
}

test("views that open together read once", async () => {
  const net = counting();
  try {
    await Promise.all([api.voice(), api.voice(), api.modelProviders(), api.modelProviders()]);
    // One that opens a moment later takes the read that just arrived.
    await api.voice();
    assert.deepEqual(net.asked, ["GET /api/v1/voice", "GET /api/v1/model-providers"]);
  } finally {
    net.restore();
  }
});

test("a view opening shares a read the console made, but a read for a change never shares", async () => {
  const net = counting();
  try {
    const first = call("GET", "/api/v1/agents");
    const mounted = api.agents();
    const changed = call("GET", "/api/v1/agents");
    await Promise.all([first, mounted, changed]);
    assert.deepEqual(net.asked, ["GET /api/v1/agents", "GET /api/v1/agents"]);
  } finally {
    net.restore();
  }
});

test("a write forgets what was read of what it wrote to, and nothing else", async () => {
  const net = counting();
  try {
    await opening("/api/v1/voice");
    await opening("/api/v1/agents");
    await call("PUT", "/api/v1/voice", {});
    await opening("/api/v1/voice");
    await opening("/api/v1/agents");
    assert.deepEqual(net.asked, [
      "GET /api/v1/voice",
      "GET /api/v1/agents",
      "PUT /api/v1/voice",
      "GET /api/v1/voice",
    ]);
  } finally {
    net.restore();
  }
});

test("installing or removing a package and activating a setup change the agents", () => {
  assert.deepEqual(writtenBy("/api/v1/store/packages/core/install"), [
    "/api/v1/store",
    "/api/v1/agents",
  ]);
  assert.deepEqual(writtenBy("/api/v1/store/packages/core?force=true"), [
    "/api/v1/store",
    "/api/v1/agents",
  ]);
  assert.deepEqual(writtenBy("/api/v1/agent-setups/lead/activate"), [
    "/api/v1/agent-setups",
    "/api/v1/agents",
  ]);
  assert.deepEqual(writtenBy("/api/v1/agent-setups/lead/test"), ["/api/v1/agent-setups"]);
  assert.deepEqual(writtenBy("/api/v1/voice"), ["/api/v1/voice"]);
});

test("a read begun while a write is in flight is not shared after it settles", async () => {
  const real = globalThis.fetch;
  const asked: string[] = [];
  let finish = () => {};
  globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
    const method = init?.method ?? "GET";
    asked.push(`${method} ${String(input)}`);
    if (method !== "GET") await new Promise<void>((done) => (finish = done));
    return new Response(JSON.stringify({ agents: [] }));
  }) as typeof fetch;
  forgetReads();
  try {
    const write = call("POST", "/api/v1/store/packages/core/install");
    await api.agents();
    finish();
    await write;
    await api.agents();
    assert.deepEqual(asked, [
      "POST /api/v1/store/packages/core/install",
      "GET /api/v1/agents",
      "GET /api/v1/agents",
    ]);
  } finally {
    globalThis.fetch = real;
  }
});
