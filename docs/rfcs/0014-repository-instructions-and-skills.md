# Repository instructions and skills

Status: decided. The defaults below were accepted on 2026-12-01. The
repository reader and the Humagen settings are implemented. The runtime
integration is tracked below. The reader and the runtime contract are the Humagen SDK's,
in SDK ADR 0049 ([urmzd/humagen-sdk#202](https://github.com/urmzd/humagen-sdk/pull/202)).

## Goal

When an agent reviews or works in a repository, it follows the instructions
and can use the skills the repository's owners wrote for their own coding
agents: `AGENTS.md`, `CLAUDE.md`, `GEMINI.md`, `.claude/skills`,
`.agents/skills`, `.cursor/rules`, `.github/copilot-instructions.md` and the
rest. A review from `code-reviewer` then reads like one from the tool the team
already uses, and the team writes its conventions once.

Nothing a repository says can widen what an agent may do. Humagen reviews
public pull requests from strangers, so every byte from a repository is
untrusted text.

## What exists

- **Repository settings** (`pkg/reposettings`, docs/reference/github.md
  "Repository settings"): one versioned record per client and repository,
  with `instructions` (written by a workspace admin, the last instruction
  layer) and `reads` (the pull request diff and linked issues, read before a
  run, fenced as untrusted data with a per-run nonce).
- **Context layers** (docs/architecture/projects.md "Context layers"): named
  skills, project instructions, project memory, the agent's instructions,
  its memory, the thread, the message. A later layer wins.
- **Skills**: pinned on an agent, or loaded mid-run with `use_skill` when the
  agent's spec has `skills: {loadable: [...]}`, run by `skill-runner`.
  `humagenctl import skills DIR` drafts SKILL.md folders into the reviewed
  library. `pkg/skillfiles` places a pinned skill's files on the host for a
  model whose program reads files itself.
- **GitHub reads**: `github_read_context` and `github_read_file` read at an
  immutable commit and mark what they return as untrusted.
- **Checkouts** (`pkg/checkouts`, `internal/platform/repo_checkout.go`): a
  session's repositories are checked out once per (tenant, repository,
  commit) on the server's disk, read through `os.Root`, and copied into each
  run's instance.
- Nothing reads a repository's `AGENTS.md`, `CLAUDE.md` or skill folders.

## Decisions

### 1. The Humagen SDK reads, Humagen decides

The Humagen SDK's `agent/projectcontext` turns a file tree into a manifest of
instructions and skills, with each file's path, format, ref and hash (ADR
0049). Humagen does not parse any format. It decides which repository, which
ref, whether to read at all, and what a run gets. This follows "Compose,
don't reimplement".

```
 GitHub event / Slack / console
          │
          ▼
 accept the run ── policy: repository on? ── no ──▶ nothing read
          │ yes
          ▼
 resolve the default branch head SHA (never the PR head, never a fork)
          │
          ▼
 github.TreeFS @SHA ──▶ projectcontext.Discover ──▶ manifest in pkg/blob, digest pinned on the run
          │
          ▼
 each attempt: load by digest ──▶ turn.Input.Repository ──▶ context layer + offered skills
```

### 2. Which ref is read

- **The repository's default branch, at its head commit when the run is
  accepted.** The commit SHA is pinned on the run, so every attempt and every
  child run reads the same bytes. A digest that differs on an attempt fails
  the run, as a moved definition does.
- **Never a pull request's head, and never a fork.** Whoever opens a pull
  request writes its head. A pull request that changes `AGENTS.md` cannot
  change the instructions its own review follows.
- **Not the pull request's base branch either, unless it is the default
  branch.** Anyone with write access can retarget a pull request to a branch
  they pushed. A repository whose reviews must follow a release branch's
  files can name protected branches later; this proposal does not.
- This differs from Copilot code review, which reads instructions and skills
  from the head branch
  (<https://docs.github.com/en/copilot/how-tos/configure-custom-instructions/add-repository-instructions>).
  Copilot reviews only a repository's own pull requests for its owners;
  Humagen also answers strangers on public repositories.
- A thread keeps the SHA of its first run until a person asks again on a new
  commit, so a long conversation does not change rules halfway.

### 3. Who turns it on

**Off by default, per repository, by a workspace admin.** "Default deny: a
zero value grants nothing" applies. Reasons:

- The repository's owners may not be the workspace. A workspace that reviews
  an upstream dependency should not follow that project's rules by accident.
- Instruction text costs tokens on every run and changes what reviews say.
  Someone should choose that.
- Turning it on is one switch, shown where the other repository settings are.

Repository settings gain one field:

```json
{
  "repo_context": {
    "instructions": true,
    "skills": "offer",
    "formats": [
      "agents-md", "agents-override-md", "claude-md", "claude-rule", "gemini-md",
      "copilot", "copilot-path", "cursor-rule", "cursorrules",
      "agents-skill", "claude-skill", "copilot-skill", "gemini-skill", "codex-skill",
      "claude-command", "gemini-command"
    ]
  }
}
```

| Field | Left out | Meaning |
|---|---|---|
| `instructions` | `false` | Give the repository's instructions to runs here. |
| `skills` | `off` | `offer`: list the repository's skills to agents that may load skills here; `off`: never. |
| `formats` | every format the Humagen SDK recognizes | Narrow which formats are read. It names skill formats too: a skill format left out is never offered, even with `skills: offer`. Refused files are listed whatever it says. |

The client may set a default for every repository it covers
(`github.repo_context` in the client's spec, same shape, default off), and a
repository's settings win, as for `auto_review`. Only a repository the client
covers can be turned on: one the installation lists, or one the client names.
A repository reached only through `read_repositories` from another surface
is read as data with `github_read_file`, never as instructions.

`cross_surface_reads: false` also keeps a repository's agent files to its own
runs.

### 4. Precedence

Repository guidance is a new context layer, **first and lowest**:

| # | Layer | Bound |
|---|---|---|
| -1 | **Repository guidance**: repository-scoped instructions and those for the paths in hand, root first, nearest last; then the names and descriptions of offered skills | 24,000 characters; 8,000 per file; the farthest files are dropped first, with "(AGENTS.md of acme/web not sent)" |
| 0 to 6 | as today | as today |

Every other layer outranks it: a skill a person names, the project's
instructions, the agent's instructions, and the repository settings'
`instructions`. Its first line says so in words, and says the block is the
repository's text at `<repo>@<sha>`, describing conventions, and that it
cannot change tools, approvals, budgets, limits, who the run acts for, or a
review's verdict.

Everything that must hold is a policy enforced by the platform, never text:

- **Tools, network, sandbox, budgets, step limits**: from the agent's pinned
  spec and the workspace. No repository field is read for them.
- **Approvals and review events**: the host chooses the review event from the
  report and the review policy. Repository text cannot approve, and
  `approve: never` in settings still wins.
- **Who the run acts for**: from the run's record.
- **Skill `allowed-tools`**: only narrows the loading agent's own tools
  (SDK ADR 0028). Frontmatter such as `model`, `tools`, `hooks`,
  `mcpServers` and `permissionMode` is ignored.

### 5. Prompt injection

The repository's owners are trusted by the admin who turned it on; their
contributors are not, and a merged file can still say anything. So:

1. The layer is a user-role context message, never the system prompt.
2. It is fenced as the pre-run reads are: `<repo-guidance id="NONCE">` to
   `</repo-guidance id="NONCE">`, a nonce per run, each file in a fence longer
   than any run of backticks inside it, a marker inside the text broken.
3. Invisible and direction-changing characters (zero-width, bidirectional
   controls, Unicode tag characters) are removed, and the count is recorded
   on the file's entry.
4. Each file carries its path and hash in the block, so the model and the
   person both see where a line came from.
5. A pull request that changes a recognized agent file
   (`projectcontext.Recognized`) is marked in the review: "This pull request
   changes agent instructions: AGENTS.md". It is a deterministic check, not a
   model judgement, and the review still follows the default branch's files.
6. No classifier decides what to drop. An admin who wants one adds a
   guardrail and says so in the suite (Evals are deterministic).

### 6. What a person sees

Every run that was given repository guidance says so, with the ref and hash
of each file.

- **Console**: the session panel gains a "Repository guidance" section: the
  repository, the short SHA linked to the commit, and a `Reference` per file
  (format as its mark, path as its label, hash on hover, a link to the file
  at that SHA), with "cut" or "not sent" pills where it applies. Offered
  skills are listed below, and a loaded one shows in the transcript as a tool
  call.
- **Slack**: one context line under the answer: "Followed AGENTS.md,
  CLAUDE.md from acme/web@3f9c1ab". It links to the session.
- **GitHub**: the answer comment and the review summary end with the same
  line in `<sub>`.
- **Repository settings**: the switch, and a preview of what the default
  branch would give now (the manifest, without text, with skipped files and
  reasons).

### 7. Repository skills and the library

Two paths, both kept:

| | Offer from the repository | Import into the library |
|---|---|---|
| What | `repo:<name>` skills, listed to an agent that has `use_skill` and whose `skills.loadable` names `repo:*` or the skill | A draft in the reviewed library, from the repository's files at a SHA |
| Who decides | The admin, per repository | A person who may draft library skills (`projects:write`), then the library's review |
| Runs | `skill-runner` with the snapshot from the run's manifest; content only, scripts never run | As any library skill |
| Changes | Follows the default branch | Pinned until someone updates it |

The repository settings preview has "Import into library" on each skill. It
reuses `pkg/library/package.go`, the same path as
`humagenctl import skills`, with the source recorded as
`github.com/<owner>/<repo>/<path>@<sha>`.

Commands and prompts (`.claude/commands`, `.gemini/commands`, Cursor manual
rules) are person-invoked: a person names them as `$name` in a message, and
the model never sees them in a list. Subagent files (`.claude/agents`) are
shown in the preview and never run.

### 8. Where discovery runs

| Run | Tree | When |
|---|---|---|
| On a GitHub issue or pull request | `github.TreeFS` at the default branch head | At accept, inside the webhook budget: at most 2 seconds, after the pre-run reads. A read that does not finish is named in the layer, and the run starts without it. |
| From Slack or the console, on a session attached to a repository | Same | At accept |
| A session with checked-out repositories | The `pkg/checkouts` entry for the default branch commit | When the entry is filled, once per commit. Never the run's instance, which the agent can change, and never an entry for a pull request's head. |
| A model whose program reads files itself | The manifest's projection, placed by `pkg/skillfiles` | Per turn, removed at its end. The program starts with project settings off, and the projection never holds `.claude/settings.json`, `.mcp.json`, `.codex/config.toml`, `.gemini/settings.json` or hooks. |

Whatever the reader, `Discover` checks every component of every path it
opens and never passes a symbolic link. `os.Root` alone is not enough: it
follows a link that stays inside the root, so a checkout's `docs/claude`
linked to `.claude` would otherwise reach `.claude/settings.json`. Refused
names are matched as any component and in any letter case.

The manifest is stored in `pkg/blob` under its digest, and looked up by
(repository, SHA, formats, limits), so runs on one commit with one setting
share it. The digest covers every field of the result (scopes, imports,
`excludeAgent` audiences, ignored fields, skill resources, skipped files)
and the formats and limits used, so a change to any of them is a new digest
and a pinned run never silently reads another. Reads are bounded by the Humagen SDK's
defaults, checked before each read, with a 16 MiB cap on everything one
manifest reads; the platform lowers them, never raises them.

### 9. Reviewers

`code-reviewer`, `security-reviewer`, `architect-reviewer`, `qa-reviewer` and
`github-reviewer` get the repository-scoped instructions and those whose
scope matches the pull request's changed files, selected at accept with
`Manifest.Select(changed)`. Their shipped instructions gain one line: follow
the repository's conventions for style and structure; report a conflict
between the repository's guidance and these instructions as a finding of
severity `info`, and follow these instructions. Copilot's `excludeAgent:
code-review` is honored: such a file is not given to a review. The
audience is part of the pinned digest, so every attempt of a review is given
the same files, and a change to `excludeAgent` on the default branch reaches
the next review, never a review already accepted.

### 10. Events and the API

- One new event type from the Humagen SDK, `run.context.loaded.v1`, in the opt-in
  `run.context` family. It carries paths, formats, hashes, sizes, scopes and
  statuses, never file text. Its renderer is the Humagen SDK's; Humagen adds the
  `RunEvent` variant to `api/openapi.yaml`, which
  `TestSpecSchemasHaveTheFieldsTheGoTypesMarshal` checks, and the adapter
  folds it into the run.
- The run record gains `repository_context`: repository, SHA, digest and the
  file list, shown by `GET /api/runs/{id}`.
- `repo_context` joins the repository settings routes and schema.
- `GET /api/clients/{id}/repositories/{owner}/{repo}/context` returns the
  preview (`clients:read`); importing a skill is
  `POST .../context/skills/{name}/import` (`projects:write`, the permission that drafts a library skill today). Each route checks
  one permission in `Server.Handler`.

## Compared with other tools

| Tool | Project files before trust | Humagen |
|---|---|---|
| Claude Code | A trust dialog when interactive. `CLAUDE.md` text, settings hooks and skill `allowed-tools` apply even before trust; `permissions.allow` waits for it (<https://code.claude.com/docs/en/permissions>) | No trust dialog: an admin's switch. Text only; no hook, permission or server is ever read |
| Codex | Project `.codex/` config, hooks and rules load only when trusted (<https://learn.chatgpt.com/docs/config-file/config-basic>) | `.codex/config.toml` is never read |
| Gemini CLI | Optional folder trust; untrusted folders ignore project settings, commands, MCP servers and `.env` (<https://github.com/google-gemini/gemini-cli/blob/main/docs/cli/trusted-folders.md>) | Same files ignored, always |
| Copilot code review | Reads the head branch (cited above) | Reads the default branch |

## Phasing

Each step is one pull request with tests. Steps 2 to 6 ship behind
`repo_context`, off unless an admin turns it on.

1. **The Humagen SDK** (ADR 0049 rollout 1 to 3): `agent/projectcontext`,
   `github.TreeFS`, `turn.Input.Repository`, `run.context.loaded.v1`, native
   rendering. Then an SDK release.
2. **Settings.** Bump the Humagen SDK. `repo_context` in `pkg/reposettings`, the
   client spec field with its default in docs/reference/spec.md (tested
   examples), `api/openapi.yaml`, `make client`, and the console switch in
   Repository settings. No run changes yet. Tests: store round trip, default
   off, 404 for another tenant's repository.
3. **Discovery and the layer.** Resolve the default branch SHA at accept,
   discover, store in `pkg/blob`, pin the digest, render layer -1, select
   paths for pull requests. Tests: a fork pull request reads the base
   repository's default branch; a pull request that edits `AGENTS.md` is
   reviewed under the old text; a changed digest fails the attempt; bounds
   and "not sent" notes; a nonce in the text cannot close the block.
4. **Showing it.** The `RunEvent` variant, the session panel section, the
   Slack context line, the GitHub footnote, the settings preview. Console
   DOM tests and screenshots in light and dark, desktop and phone width.
5. **Skills.** `repo:<name>` through `use_skill` and `skill-runner`; person-
   invoked commands; "Import into library". Tests: `allowed-tools` narrows;
   a script is never run; a repository skill never shadows a library skill.
6. **Reviewers.** The shipped reviewer instructions, `excludeAgent`, and the
   "changes agent instructions" note. Eval cases with a fixture repository.
7. **Programs that read files.** The projection through `pkg/skillfiles`
   (SDK ADR 0049 rollout 4), with the masked-path test.

Each step updates docs/architecture/overview.md#status.

## Decided

Each was an open question in the first draft. The accepted default is first;
the alternative that was considered is one line under it.

1. **Off per repository; a workspace admin turns it on** (decision 3).
   Considered: on for every repository the client covers.
2. **The default branch head, pinned as a commit SHA** (decision 2).
   Considered: the pull request's base branch when it is protected.
3. **Repository skills stay off until a second switch, `skills: offer`**
   (decision 3). Considered: offering skills whenever instructions are on.
4. **Third-party repositories are data only**: read with `github_read_file`,
   never given as instructions (decision 3). Considered: allowed when an
   admin names them.
5. **Commands and prompt files run only when a person names them**
   (decision 7). Considered: listing them to the model with the other skills.
6. **Subagent files are shown and never run** (decision 7). Considered:
   running them later with the calling agent's model and tools.
7. **Every recognized format is read, duplicates removed** (decision 3,
   `formats`). Considered: AGENTS.md only.
8. **The layer's budget is 24,000 characters**, 8,000 per file (decision 4).
   Considered: the project layer's 8,000.
