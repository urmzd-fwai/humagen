// Builds llms.txt from the same content module the pages render, so the
// agent-readable summary cannot drift from the site.
import {
  demo,
  deployment,
  doc,
  docs,
  help,
  hero,
  journey,
  ownership,
  pages,
  site,
} from "../content/site.ts";
import { terms, termsDate } from "../content/terms.ts";

const url = (path: string) => new URL(path, site.url).href;

export function llmsTxt(): string {
  const out: string[] = [];
  out.push(`# ${site.name}`, "", `> ${site.summary}`, "", hero.lede, "", hero.status, "");

  out.push("## Pages", "");
  out.push(`- [${pages.home.title}](${url(pages.home.path)}): ${pages.home.description}`);
  out.push(
    `- [Deployment guides](${deployment.href}): local, Compose, Kubernetes and cloud options`,
  );
  out.push(
    `- [Private Google Cloud VM](${deployment.privateVmHref}): a single VM with Tailscale and Vertex AI`,
  );
  out.push(`- [${pages.terms.title}](${url(pages.terms.path)}): ${pages.terms.description}`);
  out.push(`- [Releases](${site.releases}): dated release history`);
  out.push(`- [Source on GitHub](${site.repo}): code, docs and issues, ${site.license}`);
  out.push(`- [Spec reference](${doc("docs/reference/spec.md")}): every setting`);
  out.push(`- [Documentation](${docs.href}): guides, architecture and reference`);
  out.push(`- [${help.label}](${help.href}): questions and bug reports`, "");

  out.push(`## ${journey.heading}`, "", demo.title, demo.body, demo.setup, "");
  for (const chapter of journey.chapters) {
    out.push(`### ${chapter.title}`, chapter.body, "", chapter.outcome, chapter.caption, "");
    out.push(
      chapter.links.map((l) => `[${l.label}](${new URL(l.href, site.url).href})`).join(" · "),
      "",
    );
  }

  out.push(
    `## ${ownership.heading}`,
    "",
    ...ownership.choices.flatMap(({ title, body }) => [`### ${title}`, body, ""]),
    "",
    "### Our vision",
    ownership.vision,
    "",
  );
  out.push(`## ${terms.heading}`, "", `${terms.changed} ${termsDate()}.`, "");
  out.push(...terms.intro.flatMap((p) => [p, ""]));
  for (const t of terms.sections) {
    out.push(`### ${t.title}`, "", ...t.body.flatMap((p) => [p, ""]));
    for (const l of t.links ?? []) out.push(`[${l.label}](${l.href})`, "");
  }
  return out.join("\n");
}
