import assert from "node:assert/strict";
import { afterEach, test } from "node:test";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { AgentAlertRules } from "./AgentAlertRules.tsx";
import type { AlertRule } from "./api.ts";
import { stubFetch } from "./dom.ts";

let net: ReturnType<typeof stubFetch> | undefined;
afterEach(() => {
  cleanup();
  net?.restore();
  net = undefined;
});

const RULES: AlertRule[] = [
  {
    name: "lead-failure-rate-warning",
    kind: "failure_rate",
    agent: "lead",
    severity: "warning",
    threshold: 10,
    window_seconds: 3600,
    min_runs: 5,
  },
  { name: "lead-fails", kind: "run_failed", agent: "lead", severity: "critical", paused: true },
  {
    name: "lead-failure-rate-critical",
    kind: "failure_rate",
    agent: "lead",
    severity: "critical",
    threshold: 25,
    window_seconds: 3600,
    min_runs: 5,
  },
];

const FAILS = "A run fails";
const RATE_25 = "Failure rate reaches 25% over 1 hour, with at least 5 runs";
const RATE_10 = "Failure rate reaches 10% over 1 hour, with at least 5 runs";
const SLOW = "A run takes longer than 5 minutes";
const EVAL = "An eval passes under 80% of its cases";

function draw(canWrite = true, rules = RULES) {
  let changed = 0;
  render(
    <AgentAlertRules name="lead" rules={rules} canWrite={canWrite} onChanged={() => changed++} />,
  );
  return { changed: () => changed };
}

const items = () => [...document.querySelectorAll<HTMLLIElement>("section li[data-rule]")];
/** Each item's sentence, in the order the list shows them. */
const sentences = () => items().map((li) => li.querySelector("span[id]")?.textContent ?? "");
const itemOf = (text: string) => {
  const li = items().find((x) => x.querySelector("span[id]")?.textContent === text);
  assert.ok(li, `no item says ${text}`);
  return li;
};
const switchOf = (text: string) => within(itemOf(text)).getByRole<HTMLInputElement>("checkbox");

test("each rule is an item grouped by condition, with its severity as a pill and no native select", () => {
  net = stubFetch({});
  draw();
  // Critical before Warning on the same condition; conditions with no rule are offered, off.
  assert.deepEqual(sentences(), [FAILS, RATE_25, RATE_10, SLOW, EVAL]);
  assert.deepEqual(
    items().map((li) => (li.textContent?.includes("Critical") ? "Critical" : "Warning")),
    ["Critical", "Critical", "Warning", "Warning", "Warning"],
  );
  assert.deepEqual(
    [FAILS, RATE_25, RATE_10, SLOW, EVAL].map((t) => switchOf(t).checked),
    [false, true, true, false, false],
  );
  // Rules have a ⋯; an offered condition, not made yet, has none.
  assert.equal(screen.getAllByRole("button", { name: "More" }).length, 3);
  assert.equal(document.querySelector("select"), null);
  assert.equal(document.querySelector("form"), null);
});

test("selecting an item opens it in place; Save sends only what its condition uses", async () => {
  net = stubFetch({
    "PUT /api/v1/alert-rules/lead-failure-rate-warning": (body) => ({
      ...(body as object),
      name: "lead-failure-rate-warning",
      updated_at: "2026-12-10T12:00:00Z",
    }),
  });
  const page = draw();
  fireEvent.click(screen.getByRole("button", { name: RATE_10 }));
  const form = screen.getByRole("form", { name: "Edit rule" });
  assert.ok(itemOf(RATE_10).contains(form), "the form opens inside its item");
  const f = within(form);
  f.getByRole("button", { name: "Alert when: Failure rate passes a threshold" });
  const severity = f.getByRole("group", { name: "Severity" });
  assert.deepEqual(
    within(severity)
      .getAllByRole("button")
      .map((b) => `${b.textContent}:${b.getAttribute("aria-pressed")}`),
    ["Warning:true", "Critical:false"],
  );
  for (const label of ["Failure rate at or above", "Over the last", "With at least"])
    f.getByLabelText(label);
  f.getByLabelText("Quiet after it fires");
  f.getByRole("combobox", { name: "Notify" });

  fireEvent.change(f.getByLabelText("Failure rate at or above"), { target: { value: "15" } });
  fireEvent.click(within(severity).getByRole("button", { name: "Critical" }));
  // The sentence reads what the fields say.
  itemOf("Failure rate reaches 15% over 1 hour, with at least 5 runs");

  fireEvent.click(f.getByRole("button", { name: "Save" }));
  await waitFor(() => assert.equal(document.querySelector("form"), null));
  const put = net.seen.find((s) => s.method === "PUT");
  assert.deepEqual(put?.body, {
    kind: "failure_rate",
    agent: "lead",
    severity: "critical",
    threshold: 15,
    window_seconds: 3600,
    min_runs: 5,
  });
  assert.equal(page.changed(), 1);
  // Saved, it is Critical now, so it sits with the other Critical one, after it.
  assert.deepEqual(sentences(), [
    FAILS,
    RATE_25,
    "Failure rate reaches 15% over 1 hour, with at least 5 runs",
    SLOW,
    EVAL,
  ]);
});

test("only one item is open at a time", () => {
  net = stubFetch({});
  draw();
  fireEvent.click(screen.getByRole("button", { name: RATE_10 }));
  fireEvent.click(screen.getByRole("button", { name: SLOW }));
  assert.equal(document.querySelectorAll("form").length, 1);
  assert.ok(itemOf(SLOW).querySelector("form"));
});

test("New Rule adds an open item at the top, and several rules may watch one condition", async () => {
  net = stubFetch({ "POST /api/v1/alert-rules": (body) => body });
  draw();
  fireEvent.click(screen.getByRole("button", { name: "New Rule" }));
  const form = screen.getByRole("form", { name: "New rule" });
  assert.ok(items()[0]?.contains(form), "the new item is first");
  assert.equal(sentences()[0], "Failure rate reaches 20% over 1 hour, with at least 5 runs");
  fireEvent.click(within(form).getByRole("button", { name: "Cancel" }));
  assert.deepEqual(sentences(), [FAILS, RATE_25, RATE_10, SLOW, EVAL]);

  fireEvent.click(screen.getByRole("button", { name: "New Rule" }));
  const again = within(screen.getByRole("form", { name: "New rule" }));
  // Another condition starts from what that condition needs.
  fireEvent.click(
    again.getByRole("button", { name: "Alert when: Failure rate passes a threshold" }),
  );
  fireEvent.click(await screen.findByRole("option", { name: "A run takes too long" }));
  assert.equal(sentences()[0], SLOW);
  fireEvent.click(again.getByRole("button", { name: "Alert when: A run takes too long" }));
  fireEvent.click(await screen.findByRole("option", { name: "Failure rate passes a threshold" }));
  fireEvent.change(again.getByLabelText("Failure rate at or above"), { target: { value: "40" } });
  fireEvent.click(
    within(again.getByRole("group", { name: "Severity" })).getByRole("button", {
      name: "Warning",
    }),
  );
  fireEvent.click(again.getByRole("button", { name: "Save" }));
  await waitFor(() => assert.equal(document.querySelector("form"), null));
  const post = net.seen.find((s) => s.method === "POST");
  assert.deepEqual(post?.body, {
    name: "lead-failure-rate-warning-2",
    kind: "failure_rate",
    agent: "lead",
    severity: "warning",
    threshold: 40,
    window_seconds: 3600,
    min_runs: 5,
  });
  assert.deepEqual(sentences(), [
    FAILS,
    RATE_25,
    RATE_10,
    "Failure rate reaches 40% over 1 hour, with at least 5 runs",
    SLOW,
    EVAL,
  ]);
});

test("an offered condition's switch makes its rule; a rule's switch pauses or resumes it", async () => {
  net = stubFetch({
    "POST /api/v1/alert-rules": (body) => body,
    "PUT /api/v1/alert-rules/lead-fails": (body) => ({ ...(body as object), name: "lead-fails" }),
  });
  draw();
  fireEvent.click(switchOf(SLOW));
  await waitFor(() => assert.ok(net?.seen.some((s) => s.method === "POST")));
  assert.deepEqual(net.seen.find((s) => s.method === "POST")?.body, {
    name: "lead-slow",
    kind: "slow_run",
    agent: "lead",
    severity: "warning",
    threshold: 300,
  });
  await waitFor(() => assert.equal(switchOf(SLOW).checked, true));
  // Made, it is a rule with a ⋯ of its own.
  within(itemOf(SLOW)).getByRole("button", { name: "More" });

  fireEvent.click(switchOf(FAILS));
  await waitFor(() => assert.ok(net?.seen.some((s) => s.method === "PUT")));
  assert.deepEqual(net.seen.find((s) => s.method === "PUT")?.body, {
    kind: "run_failed",
    agent: "lead",
    severity: "critical",
    paused: false,
  });
  await waitFor(() => assert.equal(switchOf(FAILS).checked, true));
});

test("Duplicate opens a copy under its original; Delete asks first", async () => {
  net = stubFetch({ "DELETE /api/v1/alert-rules/lead-failure-rate-critical": () => undefined });
  draw();
  const menu = () => {
    fireEvent.click(within(itemOf(RATE_25)).getByRole("button", { name: "More" }));
    return screen.getByRole("menu");
  };
  assert.deepEqual(
    within(menu())
      .getAllByRole("menuitem")
      .map((m) => m.textContent),
    ["Edit", "Duplicate", "Delete"],
  );
  fireEvent.click(within(screen.getByRole("menu")).getByRole("menuitem", { name: "Duplicate" }));
  const copy = screen.getByRole("form", { name: "New rule" });
  assert.ok(items()[2]?.contains(copy), "the copy sits under its original");
  assert.deepEqual(sentences().slice(1, 3), [RATE_25, RATE_25]);
  fireEvent.click(within(copy).getByRole("button", { name: "Cancel" }));

  fireEvent.click(within(menu()).getByRole("menuitem", { name: "Delete" }));
  const ask = screen.getByRole("group", { name: "Delete this rule? Alerts it raised stay." });
  assert.equal(net.seen.length, 0, "nothing is deleted before the person confirms");
  fireEvent.click(within(ask).getByRole("button", { name: "Delete" }));
  await waitFor(() => assert.deepEqual(sentences(), [FAILS, RATE_10, SLOW, EVAL]));
  assert.ok(net.seen.some((s) => s.method === "DELETE"));
});

test("a duplicate keeps its original's project and description, which its form does not show", async () => {
  const posted: unknown[] = [];
  net = stubFetch({
    "POST /api/v1/alert-rules": (body) => {
      posted.push(body);
      return { ...(body as object), created_at: "2026-12-01T00:00:00Z" };
    },
  });
  draw(true, [
    {
      name: "lead-slow",
      kind: "slow_run",
      agent: "lead",
      project: "billing",
      description: "Billing runs only",
      severity: "warning",
      threshold: 60,
    },
  ]);
  const slow = "A run takes longer than 1 minute";
  fireEvent.click(within(itemOf(slow)).getByRole("button", { name: "More" }));
  fireEvent.click(within(screen.getByRole("menu")).getByRole("menuitem", { name: "Duplicate" }));
  fireEvent.click(
    within(screen.getByRole("form", { name: "New rule" })).getByRole("button", { name: "Save" }),
  );
  await waitFor(() => assert.equal(posted.length, 1));
  assert.deepEqual(posted[0], {
    name: "lead-slow-run-warning",
    kind: "slow_run",
    agent: "lead",
    project: "billing",
    description: "Billing runs only",
    severity: "warning",
    threshold: 60,
  });
});

test("a rule this page changed, then deleted elsewhere, leaves the list when the rules are read again", async () => {
  const rule: AlertRule = {
    name: "lead-fails",
    kind: "run_failed",
    agent: "lead",
    severity: "critical",
    paused: true,
    created_at: "2026-11-01T00:00:00Z",
  };
  net = stubFetch({
    "PUT /api/v1/alert-rules/lead-fails": (body) => ({
      ...(body as object),
      name: "lead-fails",
      created_at: "2026-11-01T00:00:00Z",
      updated_at: "2026-12-01T00:00:00Z",
    }),
    "POST /api/v1/alert-rules": (body) => ({
      ...(body as object),
      created_at: "2026-12-01T00:00:00Z",
    }),
  });
  const view = render(<AgentAlertRules name="lead" rules={[rule]} canWrite onChanged={() => {}} />);
  fireEvent.click(switchOf(FAILS));
  await waitFor(() => assert.equal(switchOf(FAILS).checked, true));
  // A rule this page makes shows before any read holds it.
  fireEvent.click(switchOf(SLOW));
  await waitFor(() => assert.ok(within(itemOf(SLOW)).getByRole("button", { name: "More" })));
  // Another admin deleted lead-fails; the read that says so is not the one that holds lead-slow yet.
  view.rerender(<AgentAlertRules name="lead" rules={[]} canWrite onChanged={() => {}} />);
  assert.equal(
    items().some((li) => li.dataset.rule === "lead-fails"),
    false,
  );
  assert.ok(items().some((li) => li.dataset.rule === "lead-slow"));
});

test("a save that fails keeps the item open with the reason; a wrong number is caught first", async () => {
  net = stubFetch({
    "PUT /api/v1/alert-rules/lead-failure-rate-warning": () =>
      new Response(JSON.stringify({ error: "The workspace is read only." }), { status: 409 }),
  });
  draw();
  fireEvent.click(screen.getByRole("button", { name: RATE_10 }));
  const f = within(screen.getByRole("form", { name: "Edit rule" }));
  fireEvent.change(f.getByLabelText("Failure rate at or above"), { target: { value: "" } });
  fireEvent.click(f.getByRole("button", { name: "Save" }));
  assert.equal(f.getByRole("alert").textContent, "Set a percentage from 1 to 100.");
  assert.equal(net.seen.length, 0);

  fireEvent.change(f.getByLabelText("Failure rate at or above"), { target: { value: "12" } });
  fireEvent.click(f.getByRole("button", { name: "Save" }));
  await waitFor(() =>
    assert.equal(f.getByRole("alert").textContent, "The workspace is read only."),
  );
  assert.ok(screen.getByRole("form", { name: "Edit rule" }), "the item stays open");
  assert.equal(
    (f.getByLabelText("Failure rate at or above") as HTMLInputElement).value,
    "12",
    "what the person typed is kept",
  );
});

test("someone who cannot change rules reads them: no New Rule, no offers, no menus", () => {
  net = stubFetch({});
  draw(false);
  assert.equal(screen.queryByRole("button", { name: "New Rule" }), null);
  assert.deepEqual(sentences(), [FAILS, RATE_25, RATE_10]);
  assert.equal(screen.queryByRole("button", { name: RATE_10 }), null);
  assert.equal(screen.queryByRole("button", { name: "More" }), null);
  assert.ok(items().every((li) => li.querySelector<HTMLInputElement>("input")?.disabled));
});

test("with no rule and no right to make one, the list says so", () => {
  net = stubFetch({});
  draw(false, []);
  screen.getByText("No rules watch this agent.");
});
