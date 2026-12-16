// Every fact the site states lives here, so the pages, their metadata and
// llms.txt say the same thing. Inline code is written in backticks and
// rendered by src/lib/inline.ts. The repository is the source of truth:
// README.md, docs/guides/deploy.md, docs/reference/spec.md and the status
// table in docs/architecture/overview.md. The terms page's text is in
// terms.ts, beside this file, so its history is its own.

export const site = {
  name: "Humagen",
  url: "https://withhumagen.com",
  repo: "https://github.com/urmzd/humagen",
  license: "Apache-2.0",
  releases: "https://github.com/urmzd/humagen/releases",
  tagline: "Your work. Your agents. Your rules.",
  summary:
    "Build agents around your team’s work with Humagen. Control their instructions, tools, permissions and models in one open-source workspace.",
};

/** A link into the repository's docs on GitHub. */
export const doc = (path: string) => `${site.repo}/blob/main/${path}`;

/** A page's social preview card (src/lib/og.ts): a title and one line. */
export type Card = { title: string; line: string };

export type Page = { path: string; title: string; description: string; card?: Card };

export const pages = {
  home: {
    path: "/",
    title: `Humagen | ${site.tagline}`,
    description: site.summary,
    card: {
      title: site.tagline,
      line: "Choose who does the work, what they can access and where your AI runs.",
    },
  },
  terms: {
    path: "/terms",
    title: "Terms | Humagen",
    description:
      "What the Apache License 2.0 gives you, what an AI answer is, and who answers for a Humagen deployment.",
    card: {
      title: "Terms",
      line: "Open source under the Apache License 2.0, self-hosted. AI answers can be wrong.",
    },
  },
} satisfies Record<string, Page>;

/** The published guides, and where questions go. */
export const docs = { label: "Docs", href: "https://docs.withhumagen.com/" };
export const deployment = {
  href: `${docs.href}guides/deploy/`,
  privateVmHref: `${docs.href}guides/deploy-gcp-vm/`,
};
export const help = { label: "Ask on GitHub", href: `${site.repo}/issues` };

export const hero = {
  title: site.tagline,
  lede: "Build agents around the way your team works. You decide how they work together, what data they can use and where their models run.",
  status: "Open source under Apache 2.0.",
};

export const ownership = {
  heading: "Own the system behind your agents",
  choices: [
    {
      title: "Decide who does what",
      body: "Give each agent a job. Choose which specialists your main agent can call and which tools each one can use.",
    },
    {
      title: "Keep your team’s know-how",
      body: "Turn a checklist or review process into a reusable skill. Compare agent revisions to see how your instructions changed.",
    },
    {
      title: "Choose where your data goes",
      body: "Use a hosted provider or run a compatible model server yourself. Check what each connected tool sends outside your workspace.",
    },
    {
      title: "Change the code",
      body: "Humagen is open source. When your workflow changes, you can change the software that runs it.",
    },
  ],
  vision:
    "We want teams to turn the lessons in each run into better skills, tests and code. Today, people review the evidence and make those changes. Automatic repair is a goal.",
};

export const demo = {
  title: "Build an agent for shift changes",
  body: "A task without an owner can slip through a shift change. Watch how to create Shift Lead, set the rules and try it on the morning notes.",
  setup:
    "Three clips from a local workspace with sample notes. We edited the pauses. Apple’s on-device model streamed the reply through a custom adapter we built for this recording.",
};

export const journey = {
  heading: "Build a shift handoff agent",
  chapters: [
    {
      id: "setup",
      title: "Set the rule once",
      body: "Start with a blank agent. Tell it to list open tasks with an owner and a deadline. If nobody has claimed a task, write “Unassigned.”",
      alt: "Shift Lead’s saved instructions in revision 2, with the rule for unassigned work.",
      outcome: "The rule stays with Shift Lead.",
      caption: "The next person can paste their notes without repeating the instructions.",
      links: [{ label: "See the checklist", href: "#result" }],
    },
    {
      id: "result",
      title: "See what still needs a decision",
      body: "Leo is counting boxes. Mia is calling the supplier. The notes say nobody has claimed the noon freezer check.",
      alt: "Shift Lead lists Leo and Mia’s tasks and marks the noon freezer check as unassigned.",
      outcome: "Unassigned: Noon freezer check",
      caption:
        "The team can see the gap and choose who takes it. The agent didn’t assign work or send a message.",
      links: [{ label: "See what you control", href: "#workspace" }],
    },
  ],
};
