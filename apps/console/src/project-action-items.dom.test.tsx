import assert from "node:assert/strict";
import { afterEach, test } from "node:test";
import { defaultCopy } from "@humagen/components";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { stubFetch } from "./dom.ts";
import { ProjectActionItems } from "./ProjectActionItems.tsx";

/*
 * RFC 0019 slice 6: an agent proposes further next actions, which a project
 * lists as action items marked Proposed, each started on its own.
 */

let net: ReturnType<typeof stubFetch> | undefined;
afterEach(() => {
  cleanup();
  net?.restore();
  net = undefined;
});

const words = defaultCopy.projects.actionItems;

test("a proposed next action says Proposed, and Send names the item it starts", async () => {
  const sent: unknown[] = [];
  const base = {
    source_run: "run-1",
    thread: "th-1",
    title: "Launch",
    can_start: true,
    agent: "helper",
  };
  net = stubFetch({
    "GET /api/v1/projects/Field/action-items": () => ({
      items: [
        { ...base, id: "a-1", text: "Book the venue." },
        { ...base, id: "a-2", text: "Order the badges.", proposed: true },
      ],
      next: "",
    }),
    "POST /api/v1/projects/Field/action-items/run-1/assign": (body) => {
      sent.push(body);
      return { ...base, id: "a-2", text: "Order the badges.", proposed: true, state: "requested" };
    },
  });
  render(<ProjectActionItems project="Field" tick={0} onOpenThread={() => {}} />);
  const badges = (await screen.findByText("Order the badges.")).closest("li") as HTMLElement;
  const venue = screen.getByText("Book the venue.").closest("li") as HTMLElement;
  assert.ok(within(badges).getByText(words.status.proposed));
  assert.ok(within(venue).getByText(words.status.open));
  fireEvent.click(within(badges).getByRole("button", { name: words.send }));
  const form = within(badges).getAllByRole("button", { name: words.send }).at(-1) as HTMLElement;
  fireEvent.click(form);
  await waitFor(() => assert.deepEqual(sent, [{ agent: "helper", item: "a-2" }]));
});
