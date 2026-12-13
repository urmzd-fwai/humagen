import type {
  LibrarySkill,
  LibrarySkillUses,
  SkillProposal,
  SkillProposalCheck,
} from "../../../packages/client/src/generated/types.ts";
import { call } from "./api.ts";

/*
 * Share a skill (RFC 0020): a skill's uses, and the proposals that offer a
 * project's skill to the workspace. Read only with the Skills page, so Home
 * loads none of it.
 */

const skillPath = (id: string) => `/api/v1/library/skills/${encodeURIComponent(id)}`;
const proposalPath = (id: string) => `/api/v1/library/proposals/${encodeURIComponent(id)}`;

export const skillProposalApi = {
  /** A skill's revisions and its uses in the last 13 weeks, by every revision. */
  read: (id: string) =>
    call<{ revisions: LibrarySkill[]; usage?: LibrarySkillUses }>("GET", skillPath(id)),
  /** What proposing a revision to the workspace would send. Nothing is written. */
  check: (id: string, version: number) =>
    call<SkillProposalCheck>("POST", `${skillPath(id)}/versions/${version}/propose`, {
      preview: true,
    }),
  propose: (id: string, version: number) =>
    call<SkillProposal>("POST", `${skillPath(id)}/versions/${version}/propose`, {}),
  list: () =>
    call<{ proposals: SkillProposal[]; may_review: boolean }>("GET", "/api/v1/library/proposals"),
  get: (id: string) => call<SkillProposal>("GET", proposalPath(id)),
  approve: (id: string, allow: string[]) =>
    call<SkillProposal>("POST", `${proposalPath(id)}/approve`, { allow }),
  decline: (id: string, reason: string) =>
    call<SkillProposal>("POST", `${proposalPath(id)}/decline`, { reason }),
};
