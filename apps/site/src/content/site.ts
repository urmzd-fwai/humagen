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
  lede: "Shape your workspace around what matters to you. Choose how agents work together, which data they can use and who runs your models.",
  status: "Open source under Apache 2.0.",
};

/** A text link in a chapter: sentence case, to the page that owns the detail. */
export type Link = { label: string; href: string };

export const ownership = {
  heading: "Decide how the work gets done",
  body: "Choose a main agent and the tools each agent can use. Pay a provider to run your model or host a compatible server yourself. Check where connected tools send data.",
  feedback:
    "Review proposed notes before they enter agent memory. Turn a flagged question into a test by adding your own checks. Reuse a routine as a skill.",
  vision:
    "We want you to control the whole system, from security rules to code. Our goal is a workspace that improves with you. Turn scattered ideas into skills, spot patterns in traces and propose fixes in your own pull requests. Today, people connect these steps and verify the results.",
};

export const demo = {
  title: "Give the story a better ending",
  body: "A library needs a short essay about passing on a skill. Watch Essayist draft it from a few notes, then revise one scene in the same conversation.",
  setup:
    "We used fictional notes and a custom adapter to connect Humagen to Apple’s on-device model. This silent recording shows two real prompts and their replies.",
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
      title: "Read the first draft",
      body: "The editor asked for a retired tailor, a student and a lesson passed on. The first draft stopped one scene too soon.",
      alt: "Essayist’s first draft ends with the apprentice ready to teach someone else.",
      outcome: "The apprentice learned to mend a coat.",
      caption: "The editor wanted to see the apprentice teach, too.",
      links: [{ label: "Read the conversation", href: "#transcript" }],
    },
    {
      id: "ending",
      title: "Change just the last paragraph",
      body: "“Show the apprentice teaching a child to sew on a button. End with a line of dialogue. Keep it under 50 words.”",
      alt: "The revised ending shows a child learning to sew on a button.",
      outcome: "A new ending in 41 words.",
      caption: "The child gets the last line. The editor decides whether to use it.",
      links: [{ label: "See what you control", href: "#workspace" }],
    },
  ],
};
