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
  tagline: "Build your own agent system",
  summary:
    "Humagen is an open-source workspace for building and running agents. Choose your models, set permissions and turn feedback into tests.",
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
  lede: "Give each agent a job, choose what it can access and decide where your AI runs. Turn the routines your team relies on into skills you can use again.",
  status: "Open source under Apache 2.0.",
};

/** A text link in a chapter: sentence case, to the page that owns the detail. */
export type Link = { label: string; href: string };

export const ownership = {
  heading: "Make the next job easier",
  choices: [
    {
      title: "Keep your instructions with the agent",
      body: "Essayist already knows to write short paragraphs. Set that preference once in the agent’s instructions. Next time, bring the new material.",
    },
    {
      title: "Give each job the access it needs",
      body: "Essayist could draft a newsletter without access to a mailing list. You choose which tools to grant and which actions need approval.",
    },
    {
      title: "Choose who processes your data",
      body: "Pay a provider or run a compatible model server yourself. Check where your connected tools send data, too.",
    },
    {
      title: "Put corrections to work",
      body: "When an agent repeats a mistake, a reviewer can turn the flagged question into a test. You define what a good answer must include.",
    },
  ],
  vision:
    "Our goal is a workspace you can improve yourself, from security rules to code. Use traces to spot recurring problems, propose fixes in your own pull requests and check later runs. People connect those steps today. Automatic repair remains a goal.",
};

export const demo = {
  title: "From a few notes to a better ending",
  body: "Pick Essayist, describe a story for the library newsletter and watch the draft take shape. Want a different ending? Ask in the same conversation.",
  setup:
    "We joined two takes from one chat and shortened the second wait. Actual response times vary. Apple’s on-device model streamed both replies through a custom adapter. The notes are fictional.",
  transcript: [
    {
      speaker: "Editor",
      text: "@essayist Write a short essay for our library newsletter about the value of passing on a skill. Open with this scene: a retired tailor teaches a student to mend a coat. End with the student teaching someone else. Aim for 120 words.",
    },
    {
      speaker: "Essayist",
      text: 'A retired tailor leans over his workbench, brushing a stray thread from a coat. He looks up at his young apprentice, who is staring at him with wide eyes.\n\n"You\'re going to have to learn how to mend a coat," he says. "Not just fix it, but make it better. That\'s the real art of tailoring."\n\nThe apprentice nods, taking the coat from the tailor\'s hands. He studies the seam, then starts to work, carefully stitching and mending. The tailor watches, his eyes filled with pride.\n\nAs the apprentice finishes, he hands the coat back to the tailor. The tailor smiles, impressed by his work.\n\n"You\'ve got a good eye for detail," he says. "I\'m glad I could teach you this."\n\nThe apprentice beams, ready to pass on his own skills to the next generation.',
    },
    {
      speaker: "Editor",
      text: "Rewrite only the final paragraph. Show the apprentice teaching a child to sew on a button. End with a line of dialogue. Keep it under 50 words.",
    },
    {
      speaker: "Essayist",
      text: 'A child peers over the apprentice\'s shoulder.\n\n"Now, hold the button steady, and push the needle through."\n\nThe apprentice deftly pushes the needle through, securing the button. The child beams with pride. \n\n"I\'m ready for my first project," the child declares.',
    },
  ],
};

export const journey = {
  heading: "From a scene to a newsletter draft",
  chapters: [
    {
      id: "draft",
      title: "Catch what the draft missed",
      body: "The story was supposed to end with the student teaching someone else. Read the draft as it arrives and check it against your request.",
      alt: "Essayist’s first draft ends with the apprentice ready to teach someone else.",
      outcome: "The first draft stops one scene too soon.",
      caption: "The apprentice is ready to teach. We never see it happen.",
      links: [{ label: "Read the conversation", href: "#transcript" }],
    },
    {
      id: "ending",
      title: "Revise one paragraph without starting over",
      body: "Ask for a child learning to sew on a button. Essayist can use the earlier draft, so you don’t have to paste it again.",
      alt: "The revised ending shows a child learning to sew on a button.",
      outcome: "A new ending in 41 words.",
      caption:
        "The child gets the last line. Both versions stay in the conversation for you to compare.",
      links: [{ label: "See what you control", href: "#workspace" }],
    },
  ],
};
