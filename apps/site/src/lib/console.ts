// The console's own pieces, rendered to static markup at build time: its
// icons (lucide geometry, 24px grid, 2px stroke), the Humagen mark, agent
// initials and button classes. Nothing here ships JavaScript to the page.
import {
  BotIcon,
  ChevronRightIcon,
  DatabaseIcon,
  ExternalLinkIcon,
  HistoryIcon,
  LayersIcon,
  MaximizeIcon,
  MessageIcon,
  ScrollTextIcon,
  ServerIcon,
  ShieldIcon,
  UsersIcon,
  WrenchIcon,
} from "@humagen/renderweb/icons";
import { cn } from "@humagen/renderweb/lib/utils";
import { buttonVariants } from "@humagen/renderweb/ui/button";
import { agentInitials } from "@humagen/web/AgentOrb";
import { HumagenMark } from "@humagen/web/HumagenMark";
import { MarkIntro } from "@humagen/web/MarkIntro";
import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";

const icons = {
  bot: BotIcon,
  chevron: ChevronRightIcon,
  database: DatabaseIcon,
  external: ExternalLinkIcon,
  history: HistoryIcon,
  layers: LayersIcon,
  maximize: MaximizeIcon,
  message: MessageIcon,
  scroll: ScrollTextIcon,
  server: ServerIcon,
  shield: ShieldIcon,
  users: UsersIcon,
  wrench: WrenchIcon,
};

export type IconName = keyof typeof icons;

export function icon(name: IconName, size = 16, className = ""): string {
  return renderToStaticMarkup(createElement(icons[name], { size, className }));
}

export function mark(size = 23): string {
  return renderToStaticMarkup(createElement(HumagenMark, { size }));
}

export function markIntro(): string {
  return renderToStaticMarkup(createElement(MarkIntro));
}

export { agentInitials };

/** The console's neutral primary action. */
export const primaryButton = cn(buttonVariants({ size: "lg" }), "site-btn");

/** The console's everyday button (`button` in apps/console/src/ui.tsx). */
export const outlineButton = cn(buttonVariants({ variant: "outline", size: "lg" }), "site-btn");
