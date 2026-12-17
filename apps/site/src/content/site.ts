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
  tagline: "Build AI agents on your terms.",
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
      line: "Choose the tools, the data and where your models run.",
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
  lede: "Give each agent a job. You choose how agents work together, what data they can use and where their models run.",
  status: "Open source under Apache 2.0.",
};

export const ownership = {
  heading: "Your workspace, your rules",
  choices: [
    {
      icon: "shield",
      title: "Set permissions",
      body: "Choose which tools each agent can use and when it must ask for approval.",
    },
    {
      icon: "server",
      title: "Choose where AI runs",
      body: "Use a hosted model or run a compatible one yourself. Connected tools can still send data elsewhere.",
    },
    {
      icon: "layers",
      title: "Change the workflow",
      body: "Review a run, then adjust the instructions or edit the open source code before the next one.",
    },
  ] as const,
  vision: "Our goal is a workspace that learns from each run. Today, you decide what to change.",
};

export const demo = {
  title: "Build a shift handoff agent",
  setup:
    "Apple’s on-device model streamed the reply through a custom adapter. We joined three clips and shortened pauses. The notes are fictional.",
};

export const journey = {
  heading: "How Shift Lead catches a missed task",
  chapters: [
    {
      id: "setup",
      title: "Set the rule once",
      body: "Tell Shift Lead to list each task with its owner and deadline. If nobody has claimed it, mark it “Unassigned.”",
      alt: "Shift Lead’s saved instructions in revision 2, including the rule for unassigned work.",
    },
    {
      id: "result",
      title: "Spot the gap at handoff",
      body: "The team pastes its notes. Shift Lead flags the noon freezer check as unassigned. A person still decides who takes it.",
      alt: "Shift Lead lists Leo and Mia’s tasks and marks the noon freezer check as unassigned.",
    },
  ],
};
