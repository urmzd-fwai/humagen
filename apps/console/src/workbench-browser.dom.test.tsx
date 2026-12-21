import assert from "node:assert/strict";
import { afterEach, test } from "node:test";
import { defaultCopy } from "@humagen/components";
import { emptyResponse, type ResponseState, type ResponseTool, type Task } from "@humagen/core";
import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import {
  type BrowserCall,
  browserNow,
  browserSteps,
  browserTool,
  callsOfResponses,
  callsOfTasks,
  pageOf,
} from "./browserSteps.ts";
import { WorkbenchBrowser } from "./WorkbenchBrowser.tsx";
import { BrowserCard } from "./WorkbenchBrowserCard.tsx";
import { WorkbenchOpen } from "./workbench.ts";

const tabWords = defaultCopy.workbenchBrowser;
const words = tabWords.step;
const thread = "s_browser";

afterEach(cleanup);

const tool = (id: string, name: string, more: Partial<ResponseTool> = {}): ResponseTool => ({
  type: "tool",
  id,
  name,
  kind: "tool" as ResponseTool["kind"],
  input: {},
  depth: 0,
  status: "done",
  content: [],
  ...more,
});
const page = (url: string, title: string) =>
  `### Ran Playwright code\n### Page\n- Page URL: ${url}\n- Page Title: ${title}\n### Snapshot\n- [Snapshot](out/page.yml)`;

/** A session whose agent went to a page, clicked, and failed to type. */
const worked: ResponseState[] = [
  {
    ...emptyResponse(),
    status: "done",
    content: [
      tool("c1", "browser__browser_navigate", {
        input: { url: "https://example.com" },
        result: {
          text: page("https://example.com/", "Example Domain"),
          sources: [],
          isError: false,
        },
      }),
      tool("c2", "browser__browser_click", {
        input: { element: "Learn more link", target: "e13" },
        result: { text: page("https://iana.org/help", "IANA help"), sources: [], isError: false },
      }),
      tool("c3", "browser__browser_type", {
        input: { element: "Search box", text: "secret" },
        status: "error",
        result: { text: "Error: Ref e99 not found", sources: [], isError: true },
      }),
    ],
  },
];

function tab(opts: { canPost?: boolean; selection?: string } = {}) {
  const selections: (string | undefined)[] = [];
  const opened: string[] = [];
  render(
    <WorkbenchBrowser
      thread={thread}
      runs={[]}
      responses={worked}
      summary={undefined}
      canPost={opts.canPost ?? true}
      isSession
      selection={opts.selection}
      onSelection={(ref) => selections.push(ref)}
      openTab={(id) => opened.push(id)}
      record={() => {
        throw Error("history is read-only");
      }}
      expanded={false}
    />,
  );
  return { selections, opened };
}

test("connector steps are read-only and live access opens Computers", () => {
  const { opened } = tab();
  assert.equal(screen.queryByRole("textbox"), null);
  fireEvent.click(screen.getByRole("button", { name: defaultCopy.workbench.tab.computers }));
  assert.deepEqual(opened, ["computers"]);
});

test("the steps are what the agent did, in order, with where each left the browser", () => {
  tab({ canPost: false });
  const steps = within(screen.getByTestId("browser-steps"));
  assert.deepEqual(
    steps.getAllByRole("listitem").map((li) => li.getAttribute("data-step")),
    ["c1", "c2", "c3"],
  );
  assert.ok(steps.getByText(words.navigate("https://example.com")));
  assert.ok(steps.getByText(words.click("Learn more link")));
  assert.ok(steps.getByText(tabWords.failed));
  // With no step named, the last is the open one, and says why it failed.
  assert.ok(steps.getByText(tabWords.stepOf(3, 3)));
  assert.ok(within(screen.getByTestId("browser-step-open")).getByText("Error: Ref e99 not found"));
  // The page the browser was left on heads the tab, with where it runs.
  assert.ok(screen.getByRole("heading", { name: "IANA help" }));
  assert.ok(screen.getByText(tabWords.card.on("browser")));
  // What the agent typed is not shown.
  assert.ok(!document.body.textContent?.includes("secret"));
});

test("stepping back through the steps is an address", () => {
  const { selections } = tab({ selection: "c2" });
  const steps = within(screen.getByTestId("browser-steps"));
  assert.ok(steps.getByText(tabWords.stepOf(2, 3)));
  assert.equal(
    steps
      .getByRole("button", { current: "step" })
      .textContent?.includes(words.click("Learn more link")),
    true,
  );
  fireEvent.click(steps.getByRole("button", { name: tabWords.earlier }));
  fireEvent.click(steps.getByRole("button", { name: tabWords.later }));
  fireEvent.click(steps.getByText(words.navigate("https://example.com")));
  assert.deepEqual(selections, ["c1", "c3", "c1"]);
});

const tasks: Task[] = [
  { id: "t1", title: "Thinking", status: "complete" },
  {
    id: "t2",
    title: "Browser navigate",
    status: "complete",
    tool: "browser__browser_navigate",
    input: '{\n  "url": "https://example.com"\n}',
    output: page("https://example.com/", "Example Domain"),
  },
  {
    id: "t3",
    title: "Browser click",
    status: "error",
    tool: "browser__browser_click",
    input: "not json",
  },
];

test("an answer that used the browser has one card, which opens the tab on its last step", () => {
  const opened: string[] = [];
  const { rerender } = render(
    <WorkbenchOpen.Provider value={(id, ref) => opened.push(`${id}:${ref}`)}>
      <BrowserCard tasks={tasks} />
    </WorkbenchOpen.Provider>,
  );
  const card = within(screen.getByTestId("browser-card"));
  const button = card.getByRole("button", { name: `${tabWords.card.open}: Example Domain` });
  assert.ok(card.getByText(tabWords.card.title));
  assert.ok(card.getByText("Example Domain"));
  assert.ok(card.getByText(`${tabWords.card.steps(2)} · ${tabWords.card.on("browser")}`));
  // No screenshot has been given to this console, so none is drawn.
  assert.equal(card.queryByRole("img"), null);
  fireEvent.click(button);
  assert.deepEqual(opened, ["browser:t3"]);

  // Outside a session's page it is the same card and opens nothing.
  rerender(<BrowserCard tasks={tasks} />);
  assert.equal(screen.queryByRole("button"), null);
  assert.ok(screen.getByText("Example Domain"));
});

test("the card counts a failed try's browser steps, once each, and one it left unfinished does not run", () => {
  const navigate = tasks[1] as Task;
  render(
    <BrowserCard
      tasks={[
        {
          ...navigate,
          id: "t4",
          input: '{"url":"https://example.org"}',
          output: page("https://example.org/", "Example Org"),
        },
      ]}
      tries={[
        {
          attempt: 1,
          error: "sandbox: no runtime",
          tasks: [
            navigate,
            {
              id: "t5",
              title: "Browser click",
              status: "in_progress",
              tool: "browser__browser_click",
            },
          ],
        },
        // The next try took the same step again under the same id: it is counted once.
        { attempt: 2, error: "sandbox: no runtime", tasks: [navigate] },
      ]}
    />,
  );
  const card = within(screen.getByTestId("browser-card"));
  assert.ok(card.getByText("Example Org"), "where the last step left the browser");
  assert.ok(card.getByText(`${tabWords.card.steps(3)} · ${tabWords.card.on("browser")}`));
});

const call = (
  id: string,
  name: string,
  input = {},
  more: Partial<BrowserCall> = {},
): BrowserCall => ({
  id,
  name,
  input,
  failed: false,
  running: false,
  ...more,
});
test("a browser tool is known by its name, under any provider, and nothing else is", () => {
  assert.deepEqual(browserTool("browser__browser_navigate"), {
    provider: "browser",
    tool: "browser_navigate",
  });
  assert.deepEqual(browserTool("mcp__work-chrome__browser_click"), {
    provider: "work-chrome",
    tool: "browser_click",
  });
  assert.deepEqual(browserTool("browser_snapshot"), {
    provider: undefined,
    tool: "browser_snapshot",
  });
  assert.deepEqual(browserTool("computer"), { provider: undefined, tool: "computer" });
  // A provider named browser does not make its other tools browser work.
  assert.equal(browserTool("browser__search"), undefined);
  assert.equal(browserTool("github__create_issue"), undefined);
  assert.equal(browserTool("web_fetch"), undefined);
});

test("a result says where it left the browser", () => {
  assert.deepEqual(pageOf(page("https://example.com/", "Example Domain")), {
    url: "https://example.com/",
    title: "Example Domain",
  });
  assert.deepEqual(pageOf("### Result\n- [Screenshot of viewport](out/page.png)"), {
    url: undefined,
    title: undefined,
  });
  assert.deepEqual(pageOf(undefined), {});
});

test("each call is a step in words, on the page the browser was left on", () => {
  const steps = browserSteps([
    call("a", "web_search", { query: "docs" }),
    call(
      "1",
      "browser__browser_navigate",
      { url: "https://example.com" },
      {
        output: page("https://example.com/", "Example Domain"),
      },
    ),
    call("2", "browser__browser_snapshot", {}, { output: "### Snapshot\n- link" }),
    call(
      "3",
      "browser__browser_click",
      { element: "Learn more link", target: "e13" },
      {
        output: page("https://iana.org/help", "IANA help"),
      },
    ),
    call("4", "browser__browser_take_screenshot", { scale: "css" }, { output: "### Result" }),
    call(
      "5",
      "browser__browser_type",
      { element: "Search box", text: "secret" },
      {
        output: "Error: Ref e99 not found\n    at step",
        failed: true,
      },
    ),
    call("6", "browser__browser_press_key", { key: "Enter" }, { running: true }),
    call("7", "browser__browser_hover", {}),
  ]);
  assert.deepEqual(
    steps.map((s) => [s.id, s.kind, s.label, s.url, s.title]),
    [
      [
        "1",
        "navigate",
        words.navigate("https://example.com"),
        "https://example.com/",
        "Example Domain",
      ],
      ["2", "snapshot", words.snapshot, "https://example.com/", "Example Domain"],
      ["3", "click", words.click("Learn more link"), "https://iana.org/help", "IANA help"],
      ["4", "screenshot", words.screenshot, "https://iana.org/help", "IANA help"],
      ["5", "type", words.type("Search box"), "https://iana.org/help", "IANA help"],
      ["6", "press", words.press("Enter"), "https://iana.org/help", "IANA help"],
      ["7", "other", "hover", "https://iana.org/help", "IANA help"],
    ],
  );
  // What was typed is not in a step's words.
  assert.ok(!JSON.stringify(steps).includes("secret"));
  assert.equal(steps[4]?.failed, true);
  assert.equal(steps[4]?.error, "Error: Ref e99 not found");
  assert.deepEqual(browserNow(steps), {
    url: "https://iana.org/help",
    title: "IANA help",
    provider: "browser",
    running: true,
  });
  assert.deepEqual(browserNow([]), {
    url: undefined,
    title: undefined,
    provider: undefined,
    running: false,
  });
});

test("a navigation still running is on the address it was sent to, and a failed one is not", () => {
  const steps = browserSteps([
    call("1", "browser_navigate", { url: "https://a.example/" }, { running: true }),
    call(
      "2",
      "browser_navigate",
      { url: "https://b.example/" },
      { failed: true, output: "net::ERR" },
    ),
  ]);
  assert.deepEqual(
    steps.map((s) => s.url),
    ["https://a.example/", "https://a.example/"],
  );
});

test("calls are read from a session's answers and from an answer's steps alike", () => {
  const response: ResponseState = {
    ...emptyResponse(),
    content: [
      tool("1", "browser__browser_navigate", {
        input: { url: "https://example.com" },
        result: {
          text: page("https://example.com/", "Example Domain"),
          sources: [],
          isError: false,
        },
        // A call an agent it brought in made is the session's work too.
        content: [tool("2", "browser__browser_click", { status: "error", depth: 1 })],
      }),
      tool("3", "browser__browser_snapshot", { status: "running" }),
    ],
  };
  assert.deepEqual(
    callsOfResponses([response]).map((c) => [c.id, c.failed, c.running]),
    [
      ["1", false, false],
      ["2", true, false],
      ["3", false, true],
    ],
  );
  assert.deepEqual(
    browserSteps(callsOfTasks(tasks)).map((s) => [s.id, s.label, s.title, s.failed]),
    [
      ["t2", words.navigate("https://example.com"), "Example Domain", false],
      ["t3", words.click(words.thePage), "Example Domain", true],
    ],
  );
});
