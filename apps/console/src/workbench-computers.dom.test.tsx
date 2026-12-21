import assert from "node:assert/strict";
import { afterEach, test } from "node:test";
import { defaultCopy } from "@humagen/components";
import { act, cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { useState } from "react";
import { computerSelection, nextTab, sshCommand } from "./computer.ts";
import { stubFetch } from "./dom.ts";
import { PrivateWork } from "./privateWork.tsx";
import { forgetSessionOptions } from "./sessionOptions.ts";
import { WorkbenchComputers } from "./WorkbenchComputers.tsx";

const words = defaultCopy.computers;
const machine = {
  id: "pc-1234567",
  name: "Dev",
  image: "dev",
  digest: "sha256:fixture",
  createdAt: new Date().toISOString(),
  expiresAt: new Date(Date.now() + 3600000).toISOString(),
  sshHostKey: "ssh-ed25519 AQID",
  agent: false,
};
const options = { images: [{ id: "dev", name: "Cloud development", status: "ready" }], repos: [] };
const path = "/api/v1/sessions/s_ui/computers";

function Panel({ selection, canPost = true }: { selection?: string; canPost?: boolean }) {
  const [value, setValue] = useState(selection);
  return (
    <WorkbenchComputers
      canPost={canPost}
      selection={value}
      onSelection={setValue}
      thread="s_ui"
      runs={[]}
      responses={[]}
      summary={undefined}
      openTab={() => {}}
      record={() => assert.fail("computer activity was shared")}
      expanded={false}
    />
  );
}

afterEach(() => {
  cleanup();
  forgetSessionOptions();
  sessionStorage.removeItem(`computer-tabs:${machine.id}`);
});

test("private computers validate links, tab limits and the SSH command", () => {
  assert.equal(computerSelection("pc-x.terminal9").tab, undefined);
  assert.equal(computerSelection("pc-x.browser2").tab, "browser2");
  assert.equal(nextTab("terminal", ["terminal1", "terminal3"]), "terminal2");
  assert.equal(
    nextTab(
      "browser",
      Array.from({ length: 8 }, (_, i) => `browser${i + 1}`),
    ),
    undefined,
  );
  assert.equal(sshCommand("s_ui", machine), "humagen-ssh s_ui pc-1234567 AQID");
  assert.equal(sshCommand("s_ui", { ...machine, sshHostKey: "ssh-ed25519 AA;whoami" }), undefined);
  assert.equal(sshCommand("s_ui $HOME", machine), undefined);
});

test("computer creation asks for a ready image and grants no agent access in the room", async () => {
  const api = stubFetch({
    "GET /api/v1/sessions/options": () => options,
    [`GET ${path}`]: () => ({
      computers: [],
      classes: [{ name: "small", cpuMillis: 2000, memoryMiB: 1024, diskMiB: 256, pids: 128 }],
    }),
    [`POST ${path}`]: () => machine,
    [`DELETE ${path}/${machine.id}`]: () => undefined,
  });
  try {
    render(<Panel />);
    fireEvent.click(await screen.findByRole("button", { name: words.add }));
    const drawer = await screen.findByRole("dialog", { name: words.add });
    assert.equal(within(drawer).queryByRole("checkbox"), null);
    fireEvent.change(within(drawer).getByLabelText(words.name), {
      target: { value: machine.name },
    });
    fireEvent.change(within(drawer).getByRole("combobox", { name: words.environment }), {
      target: { value: "dev" },
    });
    fireEvent.change(within(drawer).getByRole("combobox", { name: words.size }), {
      target: { value: "small" },
    });
    fireEvent.click(within(drawer).getByRole("button", { name: words.start }));
    const ssh = await screen.findByRole("button", { name: words.tab.ssh });
    assert.deepEqual(api.seen.find((e) => e.method === "POST")?.body, {
      name: "Dev",
      image: "dev",
      class: "small",
      agent: false,
    });
    fireEvent.click(ssh);
    assert.ok(await screen.findByText("humagen-ssh s_ui pc-1234567 AQID"));
    fireEvent.click(screen.getByRole("tab", { name: words.settings }));
    fireEvent.click(screen.getByRole("button", { name: words.stop }));
    assert.equal(
      api.seen.some((e) => e.method === "DELETE"),
      false,
    );
    fireEvent.click(screen.getByRole("button", { name: words.stop }));
    assert.ok(await screen.findByText(words.empty));
    assert.equal(api.seen.at(-1)?.method, "DELETE");
  } finally {
    api.restore();
  }
});

test("agent access is opt-in inside a side thread and requires its own computer", async () => {
  const api = stubFetch({
    "GET /api/v1/sessions/options": () => options,
    [`GET ${path}`]: () => ({ computers: [] }),
    [`POST ${path}`]: () => ({ ...machine, agent: true }),
  });
  try {
    render(
      <PrivateWork.Provider value={{ side: true }}>
        <Panel />
      </PrivateWork.Provider>,
    );
    fireEvent.click(await screen.findByRole("button", { name: words.add }));
    const drawer = await screen.findByRole("dialog", { name: words.add });
    const grant = within(drawer).getByRole("checkbox") as HTMLInputElement;
    assert.equal(grant.checked, false);
    fireEvent.click(grant);
    fireEvent.change(within(drawer).getByLabelText(words.name), {
      target: { value: machine.name },
    });
    fireEvent.click(within(drawer).getByRole("button", { name: words.start }));
    assert.ok(await screen.findByText(machine.id));
    assert.deepEqual(api.seen.find((e) => e.method === "POST")?.body, {
      name: "Dev",
      image: "",
      agent: true,
    });
  } finally {
    api.restore();
  }
});

test("a link to another person's computer cannot select a different one", async () => {
  const api = stubFetch({
    "GET /api/v1/sessions/options": () => options,
    [`GET ${path}`]: () => ({ computers: [machine] }),
  });
  try {
    const panel = render(<Panel canPost={false} />);
    assert.ok(screen.getByText(words.restricted));
    assert.equal(api.seen.length, 0);
    panel.unmount();
    render(<Panel selection="pc-elsewhere.desktop" />);
    assert.ok(await screen.findByText(words.unknown));
    assert.equal(screen.queryByRole("img"), null);
  } finally {
    api.restore();
  }
});

test("two browser windows reconnect by tab ID and close only on request", async () => {
  const api = stubFetch({
    "GET /api/v1/sessions/options": () => options,
    [`GET ${path}`]: () => ({ computers: [machine] }),
  });
  const real = globalThis.WebSocket;
  const sockets: Socket[] = [];
  class Socket {
    static OPEN = 1;
    readyState = 1;
    sent: unknown[] = [];
    closed = false;
    onopen?: () => void;
    constructor(readonly url: string) {
      sockets.push(this);
    }
    send(data: string) {
      this.sent.push(JSON.parse(data));
    }
    close() {
      this.closed = true;
    }
  }
  globalThis.WebSocket = Socket as unknown as typeof WebSocket;
  try {
    render(<Panel selection={`${machine.id}.browser1`} />);
    assert.ok(await screen.findByRole("tab", { name: "Browser 1" }));
    assert.equal(
      sockets[0]?.url,
      `ws://localhost:5173${path}/${machine.id}/connect?kind=browser&tab=browser1`,
    );
    fireEvent.click(screen.getByRole("button", { name: words.newTab }));
    fireEvent.click(await screen.findByRole("option", { name: words.tab.browser }));
    assert.ok(await screen.findByRole("tab", { name: "Browser 2" }));
    assert.equal(sockets[0]?.closed, true);
    assert.equal(sockets[0]?.sent.length, 0);
    assert.ok(sockets[1]?.url.endsWith("tab=browser2"));
    act(() => sockets[1]?.onopen?.());
    fireEvent.click(screen.getByRole("button", { name: words.close(words.tab.browser) }));
    assert.deepEqual(sockets[1]?.sent, [{ type: "close" }]);
    assert.equal(sockets[2]?.url, sockets[0]?.url);
  } finally {
    globalThis.WebSocket = real;
    api.restore();
  }
});
