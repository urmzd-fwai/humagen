# Lanes in shared sessions, and prompt caching

Status: partially implemented. The [computer decision](../guides/computers.md)
uses on-demand private side threads with explicit release, existing transcript
confinement and a shared coordinator. This supersedes any assumption that
session participants share a runtime. Automatic lanes for everyone, removal
of existing privacy guards and prompt caching remain proposals.

## Goal

A shared session runs **one private lane for each person in it**, plus **one
coordinator**. A lane is that person's own session: their plugins, their
personal memory, their personal skills and their runs. Lanes never read each
other's private context. They reach each other only through the coordinator.
The shared room holds only text that its owner **released**.

The second half of this RFC measures prompt caching today and sets the layer
order that lanes use, so that N lanes do not cost N times as much.

```
              shared session (the room: released text only)
                 ▲ release          ▲ release          ▲ room posts
                 │ (owner)          │ (owner)          │
   ┌─────────────┴──┐   ┌───────────┴────┐   ┌─────────┴──────────┐
   │ Ana's lane     │   │ Ben's lane     │   │ coordinator        │
   │ Ana's plugins, │   │ Ben's plugins, │   │ acts for nobody,   │
   │ memory, skills │   │ memory, skills │   │ reads the room     │
   └───────▲────────┘   └───────▲────────┘   └──┬──────────────▲──┘
           │ brief (Ana approves│it leaving)    │ route         │ propose
           └────────────────────┴───────────────┘ (platform)    │
                    brief arrives in Ben's lane; Ben approves it runs
```

## What exists

- **Side threads** (#617, merged): `OpenSideThread` opens a private child
  session for one person and one agent, seeded from the parent with
  `forkHistory`. Nothing shows in the parent until the person posts an
  edited answer back ("From a side thread with <agent>:"). `memoryConfined`
  keeps its memory proposals to the requester. A lane is a side thread that
  the platform opens for every participant.
- **One call path.** `pkg/call` is the only way one agent starts another
  (`internal/platform/platform.go`, `Call`). The callee sees only the brief.
  A called run acts for nobody and never gets a person's plugins
  (`internal/platform/person_tools.go:172-185`).
- **Private-context gates.**
  - #616 (merged): `leavesTheRun` (`internal/platform/private_tree.go:40-78`)
    names the tools that carry text out of a run. Once a run, its
    conversation or its caller used a person's own account
    (`privateTree`, `private_tree.go:104-135`), each such call waits for
    that person, and a call that also needs someone else's approval is
    refused (`private_tree.go:19-28`). `aloneWith`
    (`person_tools.go:280-305`) offers a person's plugins only in a
    conversation that they alone read and post in.
  - #634 (merged): `withheld` replaces another person's private answer in the
    room with a note, the thread record keeps `PrivateFor` and
    `TranscriptPrivateFor`, and `admitForeign` refuses every outbound call
    from a session turn whose transcript holds another person's private
    answer.
  - `RunRequiresReviewedSummary` (`internal/platform/private_context.go:83-96`)
    requires a reviewed summary before a private run tree publishes to a
    destination.
- **Prompt layering.**
  - The pinned system prefix: platform, workspace, project chain (root
    first), the agent's prompt, then the repository layer
    (`internal/platform/prompt_layers.go:14-51`, `pkg/prompts/prompts.go:79-92`).
    `Snapshot.System` joins them into one string (`prompts.go:154-162`).
  - The turn text, in this order: skills (`internal/platform/skills.go:296-337`),
    personal briefing and personal notes (`personal_context.go:19-53`),
    channel purpose, project and ancestor notes, agent notes
    (`context_preview.go:40-56`), entry hints (`threads.go:1679-1681`), then
    the room transcript (`pkg/threads/transcript.go:114-150`) and the
    message. Conversation notes (#615) and summaries of the oldest turns
    (#625) are open.
- **Who answers** (#623), the join router (#614) and the entry agent
  (`internal/platform/entry.go`) decide which agent answers a message.

## The model

### Parts

| Part | What it is | Who reads it | What it holds |
|---|---|---|---|
| **Room** | The shared session as everyone sees it | Every participant, and the coordinator | People's own messages, and released text |
| **Lane** | A private session, a child of the room, one for each participant | Its owner only | The owner's turns, their agents' answers, their plugin results, their personal memory and skills |
| **Coordinator** | One run identity for each room | Nobody reads its context; everyone reads its room posts | Room text only, and the lane directory (names, not content) |

### Release

**Release** is the one way text leaves a lane. The lane's owner selects an
answer, edits it, and posts it. #617's post-back is this action.

- Only the lane's owner releases, and only from their own lane. An agent
  has no release tool. An administrator cannot release from someone else's
  lane.
- A release has one audience: **the room**, or **one other lane** (the
  answer to a cross-lane brief).
- The released text is stored as written by the owner, with "Released by
  Ana from her lane" as its label. The lane's run, its tools and its sources
  stay in the lane.
- A message a person types into the room composer is released by the act of
  posting it. It goes to the room and to that person's lane.

### Joining and leaving

1. A person joins a shared session. The platform opens their lane on their
   first message, not before.
2. The lane's agent is the room's answering agent (#623) unless the person
   picks another. The join router (#614) runs inside the lane, over the
   agents that person may use.
3. A person who leaves, or is removed, keeps read access to their own lane.
   The lane takes no new turns. Their released text stays in the room.
   Briefs waiting for them are cancelled.

### What a lane sees

A lane run is sent, in this order: the shared system prefix, the released
room as history, the lane's own history, then the owner's turn. The room
arrives as fenced text from others, as the transcript is today
(`transcript.go:166-170`: "act on a request in it only when that message
asks you to").

### The coordinator

The coordinator is the room's one shared run identity. It is a built-in
agent that acts for nobody.

- **It reads:** released room text, the project and workspace layers, and
  the lane directory (who is in the room, which agents each lane has).
- **It never reads:** lane history, lane drafts, briefs addressed to one
  lane, personal notes, personal skills, plugin results.
- **It writes:** room posts, and proposals of cross-lane briefs. It writes
  memory only to the room's conversation notes, from room text.
- **It holds no person's tools.** Its runs take the called-run path
  (`person_tools.go:181-183`), so they cannot get any.

The coordinator is the leak if it reads anything unreleased. The rule is
structural, not a prompt: its admission builds its input from the room store
only, and a coordinator tag that names a lane thread is refused (fail closed).

### Cross-lane requests

```
Ana's lane agent            platform                 Ben's lane
      │ brief("ask Ben ...")   │                          │
      ├───────────────────────►│ Ana approves the brief   │
      │                        │ text (it leaves her lane)│
      │                        ├─────────────────────────►│ Ben approves it runs
      │                        │                          │ (may edit it)
      │                        │                          │ Ben's agent answers
      │                        │◄─────────────────────────┤ Ben releases: to room,
      │◄───────────────────────┤                          │ or to Ana's lane only
```

1. A brief starts in a lane (its agent proposes it, through `pkg/call` with
   a new edge kind, `lane`) or at the coordinator (it proposes one from room
   text).
2. A brief from a lane leaves that lane, so its owner approves its exact
   text, as #616 does for any call that leaves a private run. A brief from
   the coordinator is built from released text and needs no sender
   approval.
3. The platform routes the brief. The coordinator's model does not see a
   lane-to-lane brief.
4. The receiving owner approves the run, and may edit the brief. Nothing
   from another person runs with their plugins until they see it.
5. The receiving owner releases the answer, to the room or to the asking
   lane only.

### Surfaces

| Surface | Room | Lane | Release |
|---|---|---|---|
| Console | The shared session | A side-thread view of the session for its owner | Post to Conversation, editable |
| Slack | The channel thread | The person's direct message with the app (already a direct audience, `person_tools.go:280-295`) | A Post to Thread button in the DM |
| GitHub | The pull request or issue thread | None on GitHub. The person's lane is a console session linked to the thread | Post to the thread from the console |

On GitHub, `@humagen` starts the coordinator. A person who wants their own
context uses their lane in the console and releases to the thread.

### One-person sessions

A session with one participant has no lanes. It is that person's lane, as
today. When the owner shares it, the existing session becomes the owner's
lane, and a new room opens with the title and nothing else. The owner
releases the turns they want others to read.

## What it replaces

| Today | With lanes | Why |
|---|---|---|
| `aloneWith` and `othersPosted` (`person_tools.go:280-330`) | A lane check: the run's thread is a lane and its owner is the person | A lane has one reader and one poster by construction |
| Conversation marks `thread:<id>` and `admittedPrivate` (`private_tree.go:80-102`) | Not needed for lanes | A lane is private from its first turn |
| #634 `withheld`, `PrivateFor`, `TranscriptPrivateFor`, `admitForeign`, `scanPrivateFor` | Removed after migration | The room never holds an unreleased answer, and a lane never holds another person's |
| `privateTree` "refuse when someone else's approval is needed" (`private_tree.go:19-28`) | Dead code in lanes | Only one person can approve in a lane |
| Approval routing ("who approves a private call") | Always the lane owner | There is no other candidate |
| `RunRequiresReviewedSummary` for session posts | The release step | Every release is a reviewed, editable post |
| #617 `memoryConfined` | The lane rule: a lane proposes only to its owner's memory | Shared memory learns only from room text |
| Personal layers in the per-agent journal (see the next paragraph) | Fixed by construction | A lane journal holds one person's turns |

The trigger text that the Humagen SDK journals is the composed turn: `Text:
p.turnContext(...)` (`threads.go:1705-1707`, `converse.go:587-590`) is what
`Input.asked` renders (`SDK orchestration/runtime/input.go:60-66`) and `remember`
stores (`orchestration/runtime/runtime.go:1318-1333`). The journal is keyed by
thread and agent (`orchestration/runtime/session.go:51-56`), so in a shared session
one agent's history holds every asker's personal briefing next to their
words. This is read from the code. A test must confirm it before anyone
relies on it.

**What stays:**

- `leavesTheRun` and the owner's approval of outbound calls. Prompt
  injection through a tool result or through released room text still
  exists inside a lane.
- Called runs act for nobody (`person_tools.go:181-183`).
- `person_tools` is a grant that an agent must hold (default deny).
- `RunRequiresReviewedSummary` for destinations outside sessions:
  placements, background reports and connector deliveries.
- The ReadContext policy (`personal_context.go:77-100`): it is agent and
  project policy, not a rule about people.
- `aloneWith` for conversations that are not lanes, until every shared
  surface has lanes.

## Caching

### How the providers cache

| | Anthropic | Gemini API (implicit) | Gemini (explicit, `cachedContents`) | OpenAI |
|---|---|---|---|---|
| Match | Byte-identical prefix up to a `cache_control` breakpoint, order tools, system, messages | Common prefix, automatic, best effort | A named cache of system, tools and leading contents | Automatic prefix match |
| Breakpoints | At most 4, or top-level automatic caching | None | None | None. `prompt_cache_key` is a routing hint |
| Minimum | 512 tokens on Opus 5.5, Sonnet 5.5, Haiku 5.5; 1,024 on Sonnet 5 and Opus 4.8; up to 4,096 on older models | 4,096 tokens on Gemini 3 and 4; 2,048 on 2.5 (Vertex: 6,144 on 3.0 Flash Preview, 3.1 Pro Preview, 3.7 and 3.8 Flash) | 4,096 on Gemini 3 and 4 (Vertex) | 1,024 visible input tokens on GPT-5.6 and later |
| Lifetime | 5 minutes, or 1 hour; a read refreshes it | Up to 24 hours, no guarantee | Default 60 minutes (Vertex), set per cache | 30 minutes default, or 12 hours, on GPT-5.6 and later |
| Write price | 1.25 times input (5 minutes), 2 times (1 hour) | None | Input price; 1.25 times on Gemini 4; plus storage, $1.00 per million tokens per hour on 3 Flash Preview | 1.25 times (30 minutes), 2.5 times (12 hours) |
| Read price | 0.1 times input; 0.05 on Opus 5.5 and Sonnet 5.5 | 0.1 times on Gemini 3 (90% off); 0.05 on Gemini 4 | 0.1 times on Gemini 3 and 2.5 | 0.1 times on most GPT-5.6 models |
| Reported as | `cache_read_input_tokens`, `cache_creation_input_tokens` | `usageMetadata.cachedContentTokenCount` | the same | `input_tokens_details.cached_tokens`, `cache_write_tokens` |
| Isolation | Per organization, and per workspace on the Claude API | Per project | Per project | Per organization |

Sources:
[Anthropic prompt caching](https://platform.claude.com/docs/en/build-with-claude/prompt-caching),
[Gemini API caching](https://ai.google.dev/gemini-api/docs/caching),
[Gemini API pricing](https://ai.google.dev/gemini-api/docs/pricing),
[Vertex AI context caching](https://cloud.google.com/vertex-ai/generative-ai/docs/context-cache/context-cache-overview),
[OpenAI prompt caching](https://platform.openai.com/docs/guides/prompt-caching).
Gemini 4 has no explicit caching. The Gemini API page does not give the
explicit-cache minimum or default lifetime; the table gives Vertex's.

### What Humagen and the Humagen SDK do today

- **Anthropic:** Humagen sets the Humagen SDK's default cache policy for every model
  that declares cache markers (`internal/app/providers.go:104-105`). It
  places three breakpoints, with a 5-minute lifetime: the last tool, the last
  system block, and the last block of a trailing user message
  (the Humagen SDK `agent/provider/anthropic/prompt_cache.go:37-39`, `:57-100`). The
  fourth breakpoint is unused. The Humagen SDK reads both cache fields
  (`anthropic/stream.go:170-171`).
- **Gemini:** implicit caching only. The Humagen SDK can create explicit caches
  (`google/context_cache.go:34-58`), and Humagen does not call it. The Humagen SDK
  reads `CachedContentTokenCount` (`google/adapter.go:491`) and reports no
  cache write, because implicit caching has none.
- **OpenAI:** the Humagen SDK reads cached tokens (`openai/chat_stream.go:335`,
  `openai/responses_stream.go:400`). Humagen sets no `prompt_cache_key`.
- **Recording:** each run's usage holds `cached_prompt_tokens` and
  `cache_write_tokens` (`api/openapi.yaml`, schema `Usage`). The analytics
  summary does not: `GroupUsage` has calls, tokens and spend only
  (`pkg/runs/stats.go:59-70`). The Prometheus listener (#611) counts no
  tokens.
- **Volatile text:** no timestamp, request id or nonce goes into system text
  or tool descriptions. Tools are sorted by name
  (the Humagen SDK `agent/types/tool.go:232-241`).

### Measured hit rate

**Method.** Read only. On 2026-12-02 from this machine on the tailnet:

1. `GET /api/journal?window=720h&type=run.usage.v1&limit=2000` returned 939
   usage events for 128 runs, from 2026-11-03.
2. `GET /api/runs/{id}` for each run returned 127 records.
3. For each run, sum `usage.own` (the run's own calls, not its children's).
   Hit rate is `cached_prompt_tokens / prompt_tokens`. `prompt_tokens`
   includes cached tokens. The model is `usage.context.model`, the model of
   the run's latest call.

**Result.** Every run's latest recorded model was `gemini-3-flash-preview`.
The run totals do not identify the provider of earlier calls in each run.

| Agent | Runs | Calls | Prompt tokens | Cached | Hit rate |
|---|--:|--:|--:|--:|--:|
| github-reviewer | 50 | 549 | 22,062,822 | 15,459,586 | 70.1% |
| security-reviewer | 2 | 20 | 1,116,209 | 758,642 | 68.0% |
| qa-reviewer | 3 | 37 | 704,862 | 387,664 | 55.0% |
| code-reviewer | 5 | 31 | 438,909 | 219,805 | 50.1% |
| humagen-writer | 6 | 30 | 130,737 | 41,285 | 31.6% |
| humagen (entry) | 35 | 95 | 516,759 | 141,125 | 27.3% |
| humagen-analyst | 7 | 43 | 169,388 | 39,870 | 23.5% |
| plugins | 12 | 76 | 223,683 | 40,939 | 18.3% |
| architect-reviewer | 2 | 12 | 30,891 | 5,419 | 17.5% |
| approver, assistant | 5 | 7 | 10,434 | 0 | 0.0% |
| **All** | **127** | **900** | **25,404,694** | **17,094,335** | **67.3%** |

- Runs with one model call: 16, mean hit rate **0%**. Runs with more: 111,
  mean 35%. This is consistent with reuse within the tool loop. The
  multi-call totals cannot distinguish first-call hits from later hits.
- The 30-day spend is $6.60. Applying the Gemini 3 Flash rates of $0.50
  per million input tokens, $0.05 cached and $3.00 output reproduces that
  total and estimates savings of $7.69 of $14.29 (54%).
- The conversational agents send small prompts. The entry agent's median
  call is 4,983 tokens and the plugins agent's is 1,054. Gemini 3 caches
  nothing below 4,096 tokens.
- The endpoints answered without a credential from this machine.

### Prefix stability today

The request as an Anthropic call sees it. Gemini receives the same parts.

```
tools     agent tools by name
          + the person's plugins (entry agent, entry.go:72)
          + background tools (top-of-tree runs for a person, background.go:90-101)
          + skill_file_read (turns that pin a skill with files, skills.go:334-348)
                                                         ◄ breakpoint 1
system    platform | workspace | project chain | agent prompt | repository
          (one block, prompts.go:154-162)                ◄ breakpoint 2
messages  history: the session agent's journal, text only (runtime.go:1243-1299)
          user: skills | personal briefing | personal notes | channel |
                project notes | agent notes | entry hints |
                room transcript | message               ◄ breakpoint 3
          tool loop: tool calls and results              ◄ breakpoint 3 moves
```

| # | Breaker | Varies by | Where | Effect |
|---|---|---|---|---|
| 1 | The person's plugins in `tools` | Person | Position 0 (`person_tools.go:176-255`) | Every byte after them is per person. Sorted by name, so a plugin can land between shared tools |
| 2 | `skill_file_read` added for one turn | Turn | Position 0 (`skills.go:334-348`) | That turn misses everything. The next turn misses again |
| 3 | Background tools only for top-of-tree runs | Run kind | Position 0 | A called run never shares the agent's prefix |
| 4 | System as one block, project chain before the agent prompt | Project, agent version, repository | System | One entry for each project and agent. No breakpoint after the platform and workspace part |
| 5 | Skills and personal layers ahead of shared notes | Person, turn | Start of the user message (`skills.go:337`, `personal_context.go:39-53`) | The shared notes behind them never match for another person |
| 6 | The room transcript, re-rendered each turn | Turn | User message (`transcript.go:114-150`) | Once the byte limit is reached, the oldest line drops and "(N earlier turns omitted)" changes: everything after it differs. Before that, no breakpoint sits where the next turn could read it |
| 7 | The journal stores the trigger, while the request also carried skills | Turn | History | A turn with skills is not an extension of the previous request at that message, so the read stops before it |
| 8 | Notes expire on the turn clock | Time | User message (`pkg/memory/memory.go:641-660`) | Rare change of the notes text |
| 9 | Model fallback across providers | Availability | All (`builtin.go:169-173`) | Caches are per model. A fallback starts cold |
| 10 | 5-minute lifetime | Gap between turns | Anthropic | A person who replies after 5 minutes misses |

### Can a shared cache entry leak?

**Content, no.** A hit needs the requester to send the same bytes. The
response says only how many tokens matched. Anthropic: "Cache hits require
100 percent identical prompt segments". Isolation is per organization or
project, so every tenant on one provider key shares entries. That is safe for
the platform layer and the built-in prompts, which everyone has.

**Membership, yes, in theory.** Humagen shows `cached_prompt_tokens` to a
run's reader. A person who can rebuild every byte before another person's
private text can guess that text and learn from the count whether someone
sent it in the last minutes. On Anthropic a guess can only match at a
breakpoint, so it must match the whole trailing message.

**Mitigation, at no cost:** a lane salt. The first block after the shared
prefix is one fixed line naming the lane by an opaque id. Every entry past it
is reachable only from that lane. The person's plugins in `tools` already
act as a salt today, by accident.

### The layer order for lanes

N lanes multiply input tokens only if every lane runs on every room message.
The model below runs a lane only for its owner's turn or an approved brief.
The order puts what lanes share first and what one person owns last.

```
tools     shared tools of the agent, by name; skill_file_read and
          background tools always present            ◄ BP1 (shared by all lanes)
          the person's plugins, as a trailing group
system    platform | workspace | project chain | agent prompt | repository
                                                     ◄ BP2
messages  released room, as appended history (never re-rendered)
                                                     ◄ BP3 (shared while
                                                       plugins are not in tools)
          lane salt
          lane history (append-only)
          user: shared notes | personal briefing | personal notes |
                skills | entry hints | message       ◄ BP4 (moves)
```

- **Shared across lanes:** shared tools, the system prefix, the released
  room.
- **Never shared:** the person's plugins, the lane history, personal
  layers, skills, private turns.
- **The plugins problem:** tools render before system on Anthropic. While a
  person's plugins sit in `tools`, the system prefix and the room are per
  person. Two ways out: add them mid-conversation (Anthropic
  `tool_addition` blocks, beta, some models), or expose them through one
  stable tool whose catalog is lane text. This is decision 4.

### Cost per room message

Assumptions, from the measured entry agent (median 4,983 tokens and 2 calls
for each run): shared tools and system 4,000 tokens; shared notes 1,000;
personal layers 500; room transcript or lane history 3,000 to 4,000; message
100; tool results between calls 1,500; output 300 for each call; coordinator
call 1,500 plus the room. In the lazy model, 20% of messages send one brief.
"Cold" assumes hits only inside a turn. "Warm" adds hits across turns and
lanes, inside the lifetime. Prices: Gemini 3 Flash
Preview as above; Sonnet 5.5 at $2.00 input, $0.10 read, $2.50 write
(5 minutes), $10.00 output. USD for 1,000 room messages.

| Model | Shape | k | Input tokens | No cache | Cold | Warm |
|---|---|--:|--:|--:|--:|--:|
| Gemini 3 Flash | Today, one agent | any | 19,000 | $11.30 | 45%, $7.43 | 72%, $5.18 |
| Gemini 3 Flash | Lanes, every lane runs | 2 | 23,800 | $14.60 | 0%, $14.60 | 99%, $4.03 |
| Gemini 3 Flash | Lanes, every lane runs | 5 | 52,600 | $31.70 | 0%, $31.70 | 99%, $8.30 |
| Gemini 3 Flash | Lanes, every lane runs | 10 | 100,600 | $60.20 | 0%, $60.20 | 99%, $15.42 |
| Gemini 3 Flash | Lanes, owner's lane only | any | 28,560 | $17.16 | 35%, $12.61 | 91%, $5.46 |
| Sonnet 5.5 | Today, one agent | any | 19,000 | $44.00 | 45%, $32.86 | 72%, $20.86 |
| Sonnet 5.5 | Lanes, every lane runs | 10 | 100,600 | $234.20 | 0%, $284.50 | 99%, $45.70 |
| Sonnet 5.5 | Lanes, owner's lane only | any | 28,560 | $66.72 | 35%, $56.76 | 91%, $18.60 |

- Running every lane grows linearly with k. Cold, on Anthropic, it costs
  more than no caching, because every write is paid and none is read.
- Running only the owner's lane is flat in k. It costs 1.5 to 1.7 times
  today (the coordinator call and briefs) without cache hits across turns,
  and about the same as today with them.
- The measured entry agent is at 27%, below the 45% in the cold model.
  The 4,096-token Gemini minimum may contribute to the gap.

### Recommendations

Ranked by expected gain in hit rate. Measurement comes first and is not
ranked: PR 1 below.

1. **One tool list for each agent, every turn.** Always offer
   `skill_file_read` and the background tools, and refuse them at call time
   as today. Put the person's plugins after the shared tools, as a trailing
   group, and mark the last shared tool. Gain: removes the full miss on
   every turn that pins a skill with files, and lets top-of-tree and called
   runs share up to 4,000 tokens (about 45% of a first call).
2. **Shared layers first in the turn, with a fourth breakpoint.** Order the
   user message as shared notes, then personal layers, skills, entry hints
   and the message. The Humagen SDK sends it as two blocks and marks the end of the
   shared block. Gain: a first call reads tools, system and shared notes
   for every person in a project: 5,000 of 8,600 tokens, against 0 today.
3. **The room as appended history.** An agent answering in a room is sent
   new room turns as history messages, not a re-rendered transcript. #625
   summarizes in fixed checkpoints, so the prefix changes only at a
   checkpoint. Gain: the room (3,000 tokens and growing) becomes a cache
   read on every turn inside the lifetime.
4. **Journal what was sent.** The Humagen SDK stores the user text as sent, with
   skills, and keeps retrieved passages in a trailing block that the
   history drops. The next turn is then an extension of the last request.
5. **1-hour lifetime where gaps are 5 to 60 minutes** (Anthropic only). Set
   it on breakpoints 1 and 2 for agents whose measured gap between turns
   falls there. The write costs 2 times input, so it pays from the third
   read.
6. **No Gemini explicit caches.** Implicit caching gives the same 90% read
   discount with no storage charge. Gemini 4 has no explicit caching. The
   shared prefixes here are about 4,000 tokens.

## Rollout

Each step is one pull request. Lanes stay behind a spec field until step 8.

1. **Measure.** Add `cached_prompt_tokens` and `cache_write_tokens` to
   `GroupUsage` and to the analytics summary, by agent and by model. Add
   `humagen_model_prompt_tokens_total{provider, model, kind}` with `kind`
   one of `uncached`, `cache_read`, `cache_write`, plus
   `humagen_model_calls_total{provider, model, first_in_turn}` to the #611
   listener. The labels are bounded names (docs/reference/metrics.md).
2. **One tool list** (recommendation 1). Humagen, and the Humagen SDK for the group
   boundary marker.
3. **Turn order and the fourth breakpoint** (recommendation 2). The Humagen SDK
   sends the user turn as blocks. A spec field
   `models.prompt_cache.ttl` (default `5m`) replaces the constant at
   `providers.go:105`.
4. **Journal what was sent** (recommendation 4). The Humagen SDK.
5. **Room as history** (recommendation 3), with #625's checkpoints.
6. **Lanes and release.** `sessions.lanes` (default `off`). A lane is #617's
   side identity, opened for each participant. Release is #617's post-back,
   with an audience. The room store holds released text only.
7. **Coordinator and cross-lane briefs.** A built-in `coordinator` agent
   that acts for nobody, the `lane` edge in `pkg/call`, and approval in the
   receiving lane.
8. **Slack and GitHub.** Lanes in the app's DM, and GitHub mentions to the
   coordinator. Then `sessions.lanes` defaults to `on` for new shared
   sessions.
9. **Remove the gates** that lanes make unnecessary (the table above), for
   lane sessions only. Older shared sessions keep them.

**How to measure.** Run the method above for 7 days before and after each of
steps 2 to 5, by agent and model. Use the new `first_in_turn` label before
step 2 to establish separate first-call and later-call baselines. Steps 2
and 3 pass when the entry agent's first-call and overall hit rates improve
over those baselines. Gemini's 4,096-token minimum caps what small prompts
can gain.

## Decisions

Each has a recommended default, first.

1. **Release:** manual, an edit and a post for every answer. Or: automatic
   for answers whose run tree read nothing private, if the person turns it
   on.
2. **Coordinator:** a dedicated built-in agent on a small model. Or: the
   entry agent in a coordinator mode.
3. **When lanes run:** only for their owner's turn or an approved brief.
   Or: every lane on every room message.
4. **The person's plugins and caching:** keep them in `tools` as a trailing
   group, and accept a per-person prefix after them. Or: one stable proxy
   tool, so the system prefix and the room are shared across lanes.
5. **System order:** keep the project chain before the agent prompt, which
   keeps today's precedence. Or: agent prompt first, so an agent's prefix is
   shared across projects.
6. **Existing shared sessions:** keep today's gates until they close. Or:
   convert them, with the room starting from released text only.

## Alternatives

- **Keep one shared run and add gates.** This is #616 and #634. Each new
  path (side threads, forks, get_context, transcripts) needs its own check,
  and a missed one leaks. Lanes make the room unable to hold private text.
- **A coordinator that reads lanes and filters.** It becomes the leak: any
  room post may carry what it read.
- **One sandbox for each person without a room.** It loses the shared
  conversation, which is the point of a shared session.

## Open questions

- Does Gemini's implicit cache match a prefix shorter than the 4,096-token
  minimum when the request is longer? Step 1's metrics answer it.
- Should a release record which runs it came from, for audit, while showing
  readers none of them?
- Can a lane's agent cite released room text from another lane without a
  brief? This RFC says yes: released text is public to the room.
