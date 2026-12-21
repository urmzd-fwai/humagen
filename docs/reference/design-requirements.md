# Humagen design requirements

This file tracks the console requirements agreed in the design review on
October 25, 2026. Read it before changing presentation or integrations. Keep
requirement IDs stable and update implementation evidence in the same change
that satisfies a requirement.

The design boards were interaction references; they and their GitHub Pages
site were removed on October 30, 2026, and the evidence below that names them
records checks made at the time. The detailed [control-plane spec](../rfcs/0001-agentic-workspace-control-plane.md),
[board rules](board-design-rules.md), and
[gap analysis](control-plane-gap-analysis.md) provide the
larger design. The gap analysis records its own review revision; recheck code
before treating it as current. Repository rules in [AGENTS.md](https://github.com/urmzd/humagen/blob/main/AGENTS.md) still
govern implementation, including shared presentation and agent identity.

The [workspace principles](workspace-principles.md) apply the
[designer and portfolio research](design-reference-research.md): Harvey II
for project structure, Codex for human control, Linear for restraint, and Dust
for testing working interactions. These references inform Humagen's identity rather than replacing it.
The [task queue](../plans/2026-10-ui-task-queue.md) tracks the active delivery. The
[conversation-first design](../rfcs/0003-conversation-first-delivery.md) separates
planned collections, browser, protocol and improvement work from this UI pass.

## Requirements

| ID | Requirement | Status |
| --- | --- | --- |
| DES-096 | Controls of one kind look one way on every screen of the console: a menu's button carries no arrow beside its words (a session's title), the + menu contains Approval mode on New and in a session, the + menu leaves out the image row where runs are not sandboxed, every setting is named in body text with its hint in secondary text, a session's header on a phone keeps its title and two controls with People & Access under ⋯, a list on a phone says when in the fewest characters so the name keeps its width, and New's mark stands above its question on the composer's center line | Implemented: `SessionActions.tsx` (no arrow beside the title), `SettingsMenu.tsx` and `Plus.tsx` (the approval mode), `noImages` in `SettingsMenu.tsx`, `HomePage.tsx` (the mark above the question), `PhoneFolded` in `SessionViews.tsx` and `ConversationShell.tsx`, `settingName` and `settingHint` in `SettingsFormRow.tsx` (Profile, Notifications, Appearance and the workspace router rows), the Updated column in `Projects.tsx`. Evidence: `session-context-panel.dom.test.tsx` and `projects.test.tsx`; before and after captures at 1280, 390 and 320 wide, light and dark, described in the pull request. The owner's call on 2026-12-02: "I hate how the arrows look (drop down)". The Sessions list's Updated column (`SessionCenter.tsx`) was deferred. PR #575 is closed. The + menu shows Approval mode and Talk Live as inline radios. Workspace shows one list with the coordinator, approval, and automation settings first. [Live comparisons](../plans/humagen-side-by-side/README.md#live-comparison). Dropdowns carry no arrow either: `SelectTrigger` and `NativeSelect` in renderweb and `Menu` in `ui.tsx` (DES-160). A disclosure in Details draws the console's chevron, not the browser's triangle: the Context row's calls by agent (`ContextSection` in `SessionSections.tsx`, `session-context-panel.dom.test.tsx`). |
| DES-080 | A transcript says why work failed and what to do next: a failed turn is one callout (a thin edge and tint in its tone, no title or icon) whose first line is the cause in plain words from the run's real error, then its tries, when, and the alert it opened, each try with its time and error behind Show Details with Copy, Retry only for someone who may retry (who may is said to anyone else), and ⋯ with Report Issue (a bug in the project's action items), Copy Details, Open Run and Mark Alert Done; while the runtime tries again it says which try of the budget is under way, counted from the failed tries and never past the budget (a person's Retry counts on from the failed run's tries, with a budget of its own), each try writes the answer afresh while a failed try's words and steps stay with it behind Show Details (and, until the next try speaks, in place, quiet and named as that try's), a step or call that a held try or a turn whose run has ended (failed, stopped or done) left unfinished is drawn still, with no result and no Stop, never named by an outcome it did not reach (alone it is named by what it was, "File write plan.md | no result"; beside others it is counted and the line names the rest), and a write it never finished is no file changed, and on Slack such a call's card ends with "No result" rather than staying in progress where Slack can still change it, posted or on the message still streaming (a task card has only in progress, complete and error, so it is drawn as error), while a card on a message already closed is left as that message shows it, however the ending changed it, and no message is opened only to settle it, and a plan is not settled: posted, its steps are drawn as its tasks say, and streamed they stay as they were sent (a streamed card has no pending, so a step that never started streams as in progress); a call that handed work over without waiting, which the platform says by starting its run delegated (a record that does not say, such as a called agent's thread read from its trace, falls back to the call's `background`), is not ended by its caller's ending: its thread says what that agent's own run says (a delegated run works on after its caller, with its running step's mark, time and Stop), and its row, its line in the Steps card and its Slack card keep the call's own status; the Steps summary and the Active runs row follow the try under way, a run whose last try failed reads failed as soon as the ledger ends it, and a turn that worked after failed tries is one quiet line; a failed step or delegated run shows its error's first line with Show Details, the failed count opens the steps at the failures, a failed call that a later call in the turn recovered (the same tool at the same target, or a repository read narrowed to one of its items; never a different write) is said quietly as retried rather than failed, a failed delegated run offers Retry, a connection the run needed is a card with Connect, GitHub pull requests, issues and commits in an answer are chips, and an open run of steps is a card with each call's input as a table, a command with Copy and a running step's live time | Implemented: `StatusCallout` and `TurnCallout` in `packages/web/src/StatusCallout.tsx`, `failureLine` and `tryOf` in `packages/adapter/src/run.ts`, `useFailureCard` and `retryChains` in `apps/console/src/FailureCard.tsx`, `POST /api/v1/runs/{id}/retry` and `POST /api/v1/runs/{id}/report` (`internal/httpapi/run_failure.go`, `runs.Report`), bugs with Mark Done in `ProjectActionItems.tsx`; `StepGroup`, `ToolRow`, `Elapsed` and `WorkingMark` in `packages/web/src/WorkSteps.tsx`; `AgentCall` and `ConnectCards` in `packages/web/src/AgentMessage.tsx`; `packages/renderweb/src/github-refs.tsx`; `ActionId.retryCall`, handled in `Room.tsx`; `needs_connection` on a run (`pkg/runs/connections.go`, recorded by `noteConnectionNeed` in `internal/platform/connection_need.go` when a tool group needs the person's own credential); `Task.startedAt` from the adapter. `recoveredCalls` in `packages/core/src/command.ts`. Evidence: `alerts-transcript.dom.test.tsx` (the callout's alert, Report Issue, retry chains and who may retry, and no budget said where a failed run's journal is gone), `room.dom.test.tsx`, adapter `run.test.ts` (causes, lines and tries), `TestAFailedTurnIsReportedOnceAsABugInItsProjectsActionItems`, `TestAFailedTurnIsRetriedInItsConversationOnlyByWhomTheInboxAllows`, `TestRunTriesMatchTheConsole`, live captures in PR #832; tries: core `events.test.ts` (tries), adapter `run.test.ts` ("each try after a failed one writes the answer afresh, and the failed try keeps its words and steps", "a run whose every try failed ends from its record showing the last try, with each try's error"), `transcript.dom.test.tsx` ("the try under way is counted from the failed ones, and never past the budget", "a try a later one replaced keeps its words and steps behind Show Details, and the answer is the try under way"), `active-runs.dom.test.tsx` ("while a run is tried again, its steps and its Active runs row follow the try under way"), adapter `run.test.ts` ("a try that replays a failed one's finished work brings back what that try said and did", "a terminal failure while a step is being written keeps the try's words and steps as the answer"), `transcript.dom.test.tsx` ("a failed try's words that run past their first lines open in full with Show More"), `conversation-overview.dom.test.tsx` ("overview keeps what a failed try did: a run that failed on every try and one retried to success"), `TestARunTheLedgerFailedIsToldToItsThreadsWatchers`, `retry-chain.dom.test.tsx` ("a retry whose every try fails is counted the same live and read again, and its turn and Active runs say the same try": also a person's Retry's budget, "Retrying · 7 of 10", and each try's answer afresh), `session-stream.test.ts` (a run's backlog, let go once the run ends, and its bounds), core `events.test.ts` ("holds the last failed try that said anything until the try under way speaks"), `transcript.dom.test.tsx` ("between tries the answer keeps the failed try's words and steps where they were, quiet and named as that try's, until the next try speaks", and "a held try's steps it left unfinished are drawn still, say they have no result, and have no Stop", with components `timeline.test.ts` "counts the calls an ended try left unfinished beside the line, and names none of them alone as done"; for a turn that ended, "a turn that ended with calls under way draws them still, with no result, no Stop and no file changed", with core `timeline.test.ts` "counts only a write that finished", components `work.test.ts` and renderslack `work.test.tsx` for Slack's line and changed files, and a failed Home send seen at 1024x664 and 390x844 with the stream's tool results dropped; for the agents it called, `transcript.dom.test.tsx` "an agent a turn that ended handed work to works on in its own thread, with its mark, its time and its Stop" and `message-refs.dom.test.tsx` "an agent handed work goes on in its own thread after the answer that handed it ended", live and read again, through `callThreadsOf`; for how a step or call left unfinished is named and how Slack draws it, components `timeline.test.ts` "names a lone call an ended try left unfinished by what it was, and no unfinished call by an outcome" and `work.test.ts`, renderslack `work.test.tsx` "draws a call to another agent the turn left unfinished as ended with no result, and one that handed work over as its own status says" and `stream.test.ts` "settles the cards of steps and calls a turn that ended left unfinished, with no result, but not a call that handed work over", humagen-slack `present.test.tsx` "a turn that ended with steps under way settles their cards on the message it streams, before that message closes", "a run that ends while it waits on its question, with a step under way, opens no message to settle that step's card" and "a step whose message was closed at Slack's limit is not drawn again when the turn ends", "a step approved just before the run ended, while its question's message was the last, opens no message for its card", "a step whose message was closed at Slack's limit is not drawn again when the ending changes it", "a step's card on a message near Slack's limit is settled on that message, and none opens for it" and "a step a failed try left running is settled on the message it streams, with no result", renderslack `stream.test.ts` "leaves a card on a message already closed as that message has it, and draws one not yet sent as ended", "sends nothing, once the turn has ended, for a card on a message already closed, even when the ending changed it", "draws every card it sends once the turn has ended as ended, one already settled on this message too", "settles a card a failed try left running on the message being streamed, as its held try is drawn", "keeps an update to a card on the message it is on, however full that message is" and "sends nothing more for a plan's steps once the turn has ended: an ended plan is not settled", slackhost `turn.test.tsx` "settles a step's card a turn that ended left running on the message it streams, with no result", "settles a step's card on a message near Slack's limit there, and opens no message for it" and "does not draw a step again in the next message when the ending changes a card on a message closed at a page turn", in a called agent's thread `message-refs.dom.test.tsx` "an agent a called agent handed work to keeps its own status in that agent's thread after it ended", for which runs outlive their caller components `timeline.test.ts` "takes the platform's word for whether a called run outlives its caller, over the call's input" with adapter `run.test.ts` (`Subagent.lifecycle`) and a delegated call whose input was cut short in renderslack `work.test.tsx`, `transcript.dom.test.tsx` "a lone step an ended try or turn left unfinished is named by what it was, never by an outcome it did not reach" and "a call that handed work over is not left without a result by its caller's ending, while one waited on is" (its row and the Steps card, and a held try ending both), core's `unfinishedTurn` fixture accepted by Slack's `blocks.validate` in `pnpm validate:slack`, and a failed Home send seen at 1024x664 and 390x844 reading "File write plan.md | no result"), `active-runs.dom.test.tsx` ("between tries the Steps card keeps the failed try's steps, quiet, until the next try calls one", also that no step that ended reads as the turn's outcome while it goes, and "steps reflect observed calls, separate requests from starts and keep arguments out"); `transcript.dom.test.tsx`, `timeline.dom.test.tsx`, `workspace.dom.test.tsx`, core `command.test.ts`, components `timeline.test.ts` and `work.test.ts`, adapter `fold.test.ts` and `run.test.ts`, `TestARunRecordsEachConnectionItNeededOnceWithinBounds`, `TestAToolGroupWithoutThePersonsConnectionIsRecordedOnTheRunAndItsTurn`, `TestOtherExpansionFailuresNameNoConnection`; before and after captures of `transcript-gallery.html` at 1280x800 and 390x844, light and dark (`scripts/screens/transcript.ts`). Not built: Retry on a single tool call (no route runs one call again), the platform's word on a call in a called agent's thread (its trace carries no run lifecycle, so the call's `background` decides), a step still waiting on a person when its turn ended (it keeps reading as waiting, on the web and on Slack), a pull request's state and checks on its chip, a connection named only in the agent's words, and, on Slack: the state of a run a call handed over (Slack does not follow that run, so its card keeps the status the call last reported); settling an ended plan's unfinished task, and a pending step in a streamed plan (the adapter starts no plan, so only fixtures have one); and a card a step left running on a message already closed (on the question's message, when the run ends while it waits, it stays in progress; on a message closed at Slack's 10-minute limit it reads complete, as every running step does at a page break), since Slack takes no more chunks on a closed message and whether `chat.update` can redraw a streamed task card is not known here. Not seen: a live run that records `needs_connection`, and the error card with "No result" drawn in a real Slack workspace (Slack's `blocks.validate` accepts the posted card; a streamed `task_update` is not checked by it). |
| DES-082 | A project's page is a chat landing page: one surface with a trail back to Projects and its menu at the top, its title and one-line description, and the conversation's floating composer pinned at the bottom. A project with no sessions leads with its setup as steps to get started, each done or not, with how many are done; once it has sessions it leads with Recents, and the setup is a summary beside them, folded above them on a phone. Setup and Recents are plain rows on hairlines, never boxed cards or "No ..." lines | Implemented: `ProjectPage`, `Setup`, `SetupRow`, `Recents` (`apps/console/src/Projects.tsx`), `ComposerDock` and `useComposerDock` shared with `Thread` (`packages/web/src/Thread.tsx`). Evidence: `projects.dom.test.tsx`; before and after captures at 1280x800 and 390x844, light and dark, on the pull request. |
| DES-080 | A session has one panel, reached from its header, that shows where it runs, how full its context is, the connectors it may reach, what it made and what it changed, and only actionable rows open another view; the header opens the workbench's views directly and the rest from More Views, and its title is the session's menu | Implemented: `SessionViews.tsx` (Details, Files, Changes, Terminal and Browser in the header, Artifacts and session-specific Background Tasks in More Views), `SessionSections.tsx` and `sessionContext.ts` (Environment, Context, Connectors, Changes), the title menu with Rename in place (`SessionActions.tsx`), the meta line said once (`SessionPlace.tsx`), and session titles without a leading mention, retitled after a greeting (`runs.SessionTitle`, `runs.Greeting`). No new route: the panel reads `GET /api/v1/sessions/{id}/sandboxes`, `GET /api/v1/me/credentials`, `GET /api/v1/github/pull` and each run's usage. Evidence: `session-context-panel.dom.test.tsx`, `TestSessionTitle*`, `TestGreeting`; before and after captures at 1280x800 and 390x844, light and dark, against a docker sandbox. |
| DES-080 | A conversation is one surface with the composer floating over it, on a named z-index scale, and Stop works at two levels: the composer stops everything in the session, each running agent, call to another agent, step and background task stops from its own row; the composer's + menu holds approval. Workbench shows who coordinates. Its footer holds a usage bar that opens the session's usage and the limits that hold it | Implemented: `Thread` `footer` (`packages/web/src/Thread.tsx`), the `--aui-z-*` scale (`packages/renderweb/src/theme.css`), `ItemStopControl` and `ItemStopsContext` (renderweb `stop.tsx`, `meta.tsx`), `Composer` `stopAll` and `footer`, `stops.tsx`, `SessionUsage.tsx`, `GET /api/v1/sessions/{id}/usage` (`internal/platform/session_usage.go`). Evidence: `composer-overlay.dom.test.tsx`, `TestThreadUsage*` and `foldUsage` tests; before and after captures at 1280x800 and 390x844, light and dark, on PR #474. Not done: Run in Background for a call already running (the runtime starts a call in the background only when the model asks, with `background: true`); a real iOS keyboard. |
| DES-080 | A conversation is one surface with the composer floating over it, on a named z-index scale, and Stop works at two levels: the composer stops everything in the session, each running agent, call to another agent, step and background task stops from its own row; the composer's + menu holds approval. Workbench shows who coordinates. Its footer holds a usage bar that opens the session's usage and the limits that hold it | Implemented: `Thread` `footer` (`packages/web/src/Thread.tsx`), the `--aui-z-*` scale (`packages/renderweb/src/theme.css`), `ItemStopControl` and `ItemStopsContext` (renderweb `stop.tsx`, `meta.tsx`), `Composer` `stopAll` and `footer`, `stops.tsx`, `SessionUsage.tsx`, `GET /api/v1/sessions/{id}/usage` (`internal/platform/session_usage.go`). Evidence: `composer-overlay.dom.test.tsx`, `TestThreadUsage*` and `foldUsage` tests; before and after captures at 1280x800 and 390x844, light and dark, on PR #474. Not done: Run in Background for a call already running (the runtime starts a call in the background only when the model asks, with `background: true`); a real iOS keyboard. |
| DES-077 | Background work asked in Slack reports back where it was asked: a watch that fires or runs out, a goal or task that ends, and `notify` reply once in the app's Slack thread that asked, naming the person, with the result's one line and Open Session; anywhere else, or when a run behind it read private context, the person is told in their direct messages; work someone stopped tells nobody | Implemented: `SurfaceNoticesFor` forwards `result` notices only for background work and `notify` (`internal/platform/background_report.go`), with `reply_in` on the event stream (`InboxNotice.reply_in`, `InboxNoticeReply`); the Slack app's `report` in `app.tsx`. Evidence: `TestBackgroundWorkAskedInSlackRepliesInTheThread`, `TestABackgroundResultFromPrivateContextIsSentToThePersonAlone`, `TestBackgroundWorkAskedElsewhereIsSentToTheirDirectMessages`, and the three background tests in `apps/slack/src/dm.test.tsx`. Not yet seen in a live Slack workspace. |
| DES-078 | An agent in a conversation, a Slack thread among them, proposes a schedule on a clear approval card ("Create a schedule: plaud-new, every 15 minutes, posts in this Slack channel (C0PLAUD) only when something fires", with what it checks, how often, the agent, where it posts and its next run), confirms the next run once approved, and Run once now is itself an approved action | Implemented: run tools `create_schedule`, `update_schedule`, `pause_schedule`, `resume_schedule` and `run_schedule` (`schedule_tools.go`) call the API's own routes as the person, every call asked of that person whatever the policy allows; the card's fields come from `schedulePreview` (`packages/adapter/src/schedule.ts`), words in `copy.schedules.proposal`. Evidence: `TestAnAgentSchedulesWorkForThePersonItWorksFor`, `TestEveryScheduleCallIsAskedOfThePerson`, `TestScheduleToolsRefuseRunsThatActForNoPerson`, adapter `schedule.test.ts`. Not checked: the card in a live Slack workspace or against Slack's validator (no network here), and a live model proposing one. See [schedules from a conversation](../guides/schedules-from-a-conversation.md) |
| DES-079 | Run and Answer: in a session set to it, the approval agent also answers a question an agent asks a person when the session already settles it, as the person who chose it, and hands them the rest | Implemented: `threads.ApprovalDecide` (`pkg/threads/approval.go`), `internal/platform/approval_questions.go`, the `answer` field and `DescribeQuestion` in `pkg/approve`, `PUT /api/v1/sessions/{id}/approval` with `decide`, Answer Questions beside Run in `ApprovalToggle.tsx`, and the judgement on a question's card (`ClarificationCard`). Evidence: `TestRunAndAnswerAnswersAChoiceTheSessionSettles`, `TestRunAndAnswerAnswersAReply`, `TestWhatRunAndAnswerDoesNotSettleWaitsForAPerson`, `TestRunAndAnswerNeverAnswersForSomeoneElse`, `TestRunAndAnswerLeavesWhatSomeoneElseAskedFor`, `TestRunLeavesQuestionsForAPerson`, `TestRunAndAnswerIsAModeAPersonChooses`, `TestApprovalModeIsSetOnItsOwnAndKept`, `TestAQuestionsAnswerIsReadBesideTheDecision`; `approval-toggle.dom.test.tsx`, `ui.test.tsx`. Not run: `pnpm validate:slack` (needs the Slack bench) and a screen check in a running console. |
| DES-081 | An agent is made goal first and is met on its home: a new agent starts from a searchable list of outcomes (Start from scratch first), is given a name, a shape and a color with its bot drawn as it will be, and opens on a home where it introduces itself, offers jobs to hand it and takes a message addressed to it; its settings are grouped as General, Access, Tools and Behavior, and General shows what it completed this week, how it answers in Slack, Pause and Retire | Implemented: see [DES-081](#des-081-goal-first-agents-a-home-and-grouped-settings). |
| DES-084 | An agent's health says what is checked and what to do next: one row (status pill, recent pass rate, a How evaluation works icon with the docs, an icon Refresh health that spins while it reads and says when it last read), checks on recent runs beside each eval suite's last result, schedule and Run Now, runs flagged for review linking to the queue, a schedule editor with presets inside the one hour to thirty day bound that says who the schedule runs as, and figures that show a value or an explained dash | Implemented: `AgentHealth.tsx` (`AgentHealth`, `AgentStats`), `evalHealth.ts`, the schedule editor in `Evals.tsx`, `next_run_at` and `created_by_name` on `GET /api/v1/evals` and `flagged` on agent health, words in `copy.agentHealth`, `copy.agentStats` and `copy.evalSchedule`. Composes with #480's health row: one header row with an actions slot, pills, no separators and no explanatory paragraph. Evidence: `TestNextRunCountsFromTheLatestStart`, `TestAgentHealthCountsTheRunsFlaggedForReview`, `TestASuiteListingSaysWhenItsScheduleNextRunsAndForWhom`, `agent-health.dom.test.tsx`, `evalHealth.test.tsx`; before and after captures at 1280 and 390, light and dark, in pull request 482. Pass-rate bars are neutral when a run reached its threshold, warn below it and bad only when it could not run, each labelled by how long ago it ran; the schedule presets wrap rather than scroll at phone width. The refresh glyph turning is the one spinner on the page; it is a control's own state, and the content it refreshes stays on view. |
| DES-090 | An agent's mascot feels alive and says what it is doing without drawing the eye: a small idle mark makes a rare blink or glance, finishes its move on open eyes when the pointer leaves or its work stops, and from 24px holds a prop that names its activity; a mascot never carries the orb | Implemented: `useIdleGlance`, `useSettle`, `eyesOpen`, `AgentProp`, `agentPropOf` and `PropMark` in `packages/web/src/AgentOrb.tsx`, `.aui-prop` in `packages/renderweb/src/theme.css`. Evidence: `agent-props.dom.test.tsx`; gallery and transcript captures at 2x, light and dark, before and after, in the pull request text; in Chrome, 30 seconds sampled showed glances of 1.2 to 2 seconds and none under reduced motion, and frames after the pointer left a mark showed it land its hop and hold still with open eyes. The orb stays only where no mascot is drawn: an `AgentMark` under 16px, a host's avatar picture and the status line. Since DES-094 the status line and a host avatar's small mark are Humagen's own mark, and so is the entry agent's mark under 16px; every other agent's mark under 16px is still the orb. |
| DES-091 | One component vocabulary (shadcn/ui) and one layout rule for every page: one row of tabs at most, an item's sections as a side list, the path on the title line, rows for things to compare and act on, cards only for things browsed by picture, one control per row (a split button for the rest), and drawers with one job | Implemented for the parts and the pages named in its section: `packages/renderweb/src/ui/` (item, card, field, button-group, breadcrumb, table), `SplitButton.tsx`, `Page` `sections` and the breadcrumb title line in `ui.tsx`; Knowledge, a source, a skill, the Store, Connections, the People drawer and the session drawers follow it; web tests pass; checked in the browser at 1280 and 390, light and dark. The pages listed under "Not yet" in its section still use their own parts |
| DES-093 | Default coordination is visible in the Workbench. The workspace coordinator reads context and decides which specialists to call. Each specialist continues its own thread within the session. | Implemented in the Workbench, the built-in entry agent and the existing agent call path. A scripted two-turn test verifies that the same specialist receives its prior answer and an uncalled agent stays idle. [Workbench comparison](../assets/ui-refresh/workbench-coordination.png). |
| DES-092 | A GitHub app lists its repositories, and each repository has its own settings: automatic review and on which events, the agent that answers a mention naming none, instructions, reads made before a run, and whether runs elsewhere may read it; the app's settings are the defaults | Implemented: `apps/console/src/GitHubRepositories.tsx` (a `DataTable` at `/settings/apps/github/<client>/repositories`, one repository's form at `.../<owner>/<repo>`), linked from the app's sheet under Apps; `pkg/reposettings`, `internal/platform/github_repo_settings.go`, `internal/httpapi/github_repos.go`. Evidence: `github-repositories.dom.test.tsx`, `route.test.ts`, `pkg/reposettings` store tests, `TestARepositorysSettingsDecideItsAutomaticReview`, `TestAMentionFollowsTheRepositorysAgentInstructionsAndReads`, `TestARepositoryKeptToItsOwnRunsIsNotReadElsewhere`; browser captures at 1440x900 and 390x844, light and dark, list, form, empty and loading. Not seen: the list from a real App installation (a local token client has none, so the page shows its "not listed" line). |
| DES-093 | A session's Details has a Memory section: the notes every agent answering in the session is sent, proposals listed first and marked and approved or discarded in place, a note added in one line, and for someone who may only read, the notes alone | Implemented: `MemorySection` in `apps/console/src/SessionSections.tsx`, `GET`, `POST /api/v1/sessions/{id}/memory`, `POST .../approve`, `DELETE .../{note}`. Proposals come before the kept notes and every one is shown; Show More folds only kept notes, past the first three rows. Evidence: `session-memory.dom.test.tsx`, `TestASessionsMemoryIsItsReadersAlone`; captures of the section before and after at 1280 and 390, light and dark, in the pull request text. |
| DES-094 | The product's mark is the mark of work under way: the entry agent, which answers when a person names no agent, is drawn as Humagen's mark wherever an avatar is shown (see DES-171 for messages), and the status line and a host avatar's small mark are that mark too; the mark is always the theme's own black or white, never an agent's color and never an outcome's; every other agent keeps its mascot, and under 16px its orb in its own color; its four squares grade round while the agent thinks and hop in turn while it works, and it is still at rest, while waiting on a person, when ended, and under reduced motion; a mark given no state does not move; the default agent's own mark at rest makes one small hop about every 7 seconds only where it is the subject, on Home and on its own pages, and Home's headline mark thinks from Send until the conversation opens; an agent with a character of its own keeps it, and a workspace with a logo of its own shows that logo, still, and never Humagen's squares | Implemented: `HumagenMark` with `motion` (`packages/web/src/HumagenMark.tsx`), `markMotionOf`, `AgentOrb` and `AgentInitials` (`packages/web/src/AgentOrb.tsx`), `configureEntryAgent` (`packages/web/src/entryAgent.ts`) told by `brandCopy` (`apps/console/src/branding.ts`), `.hm-mark` in `packages/renderweb/src/theme.css`. `BrandMark` with `motion` and `HomePage`'s `sending` (`apps/console/src/BrandMark.tsx`, `HomePage.tsx`, `Chat.tsx`). Evidence: `entry-mark.dom.test.tsx` and the Home test in `chat.dom.test.tsx`; gallery and transcript captures, light and dark, at 1280 and 390 wide, before and after, with frames of thinking and working held at 0.5 s and of the idle hop held 0.3 s in, in the pull request text; in Chrome, the running animations counted per state, with and without reduced motion, and counted on Home, an agent list and a transcript; Home at rest and thinking after Send, light and dark, at 1280 and 390 wide. Not seen: a run of the entry agent thinking on a real model; the frames are driven from fixtures. |
| DES-095 | Humagen is never a blank page: its mark lands from the first paint, where a title card's mark stands, while the console loads; every page in place of the console (no role yet, signed out, a sign-in that did not finish, the platform not reachable) is one title card, still and continuing from that frame, except that the no-role card and the card after Sign Out play the friendly intro once (owner, 2026-12-02), the mark, the name and one line on one centre line with what to do right under them (owner, 2026-12-10), at one size and spacing, light and dark, desktop and phone; a deployment or workspace with a logo of its own never shows Humagen's mark | Implemented: `apps/console/src/bootPage.ts` written into `index.html` by `vite.config.ts`, `boot.ts`, `TitleCard.tsx` (`TitleCard`, `SignedOut`), `Splash.tsx`, `signInProblem.ts`; `signInProblem` in `internal/httpapi/session.go`; `bootPlain` and `publicLogo` in `internal/branding`. Evidence: `splash.test.tsx`, `title-card.dom.test.tsx`, `mark-intro.test.tsx`, `TestASignInThatDidNotFinishShowsWhyOnTheConsole`, `TestALogoOfItsOwnHidesHumagensMarkWhileTheConsoleLoads`; captures before and after, light and dark, at 1280 and 390, in the pull request text. Not seen: Google's own sign-in page under IAP, which Humagen does not draw |
| DES-089 | A session has no Side Chat: a second line of questions is a new session that refers to this one | Implemented: `WorkbenchSidechat.tsx`, `sidechat.ts`, the `sidechat` tab id, its header view and its key are removed; `session-context-panel.dom.test.tsx` and `route.test.ts` pass; checked in the browser that More Views and the workbench strip no longer list it |
| DES-088 | The destination for work an agent starts without being asked is Automations, with a lightning mark, and has no Background tab: a session's background work is a section of that session's Details | Implemented: `Automations.tsx`, the entry in `Sidebar.tsx`, `/automations` in `route.ts` (old `/scheduled` addresses open it), `SessionBackground` in `Background.tsx` shown by `SessionPanel.tsx`; `automations.dom.test.tsx`, `background.dom.test.tsx`, `route.test.ts` and the sidebar tests pass; the page and the sidebar checked in the browser, the Background section by DOM tests only |
| DES-087 | The composer is flat: the AI notice is in the middle of the footer row, the sentence is the link to the terms, messages that wait show greyed at the end of the conversation with Send now, and the box keeps its placeholder while agents work | Implemented: `NoticeSlotContext` and `queuePlace` in `Composer.tsx`, `ComposerFooter` in `SessionUsage.tsx`, `QueuedMessages` in `packages/web`, `.humagen-composer-footer` in `styles.css`; `composer-notice.dom.test.tsx`, `queued-messages.dom.test.tsx` and `composer-overlay.dom.test.tsx` pass; checked in the browser in a session and on Home, light and dark, at 1280 and 390 wide, with a real run and two waiting messages |
| DES-085 | Under every composer, one line says the product is AI and can make mistakes, with a Terms link when the workspace's branding names a page of terms | Implemented: `AiNotice` in `Composer.tsx`, `branding.terms_url` in `pkg/spec`, `terms_url` on `GET /api/v1/branding`; `composer-notice.dom.test.tsx`, `pkg/spec` and `internal/httpapi` tests pass; checked in the browser on Home and in a session, light and dark, at 1280 and 390 wide, with and without a terms address |
| DES-079 | Auto answers questions: in a session set to Auto, the approval agent also answers a question an agent asks a person when the session already settles it, as the person who chose it, and hands them the rest. Two modes, Ask and Auto; Run and Answer folded into Auto | Implemented: `threads.ApprovalAuto` and `threads.ApprovalModeOf`, which reads a stored `decide` as `auto` (`pkg/threads/approval.go`), `internal/platform/approval_questions.go`, the `answer` field and `DescribeQuestion` in `pkg/approve`, `PUT /api/v1/sessions/{id}/approval` with `auto` (`decide` still taken as `auto`), the Ask and Auto menu in `ApprovalToggle.tsx`, and the judgement on a question's card (`ClarificationCard`). Evidence: `TestAutoAnswersAChoiceTheSessionSettles`, `TestAutoAnswersAReply`, `TestWhatAutoDoesNotSettleWaitsForAPerson`, `TestAutoNeverAnswersForSomeoneElse`, `TestAutoLeavesWhatSomeoneElseAskedFor`, `TestAskLeavesQuestionsForAPerson`, `TestDecideIsTakenAsAuto`, `TestAutoIsAModeAPersonChooses`, `TestApprovalModeIsSetOnItsOwnAndKept`, `TestStoredApprovalModesReadAsAuto`, `TestAQuestionsAnswerIsReadBesideTheDecision`; `approval-toggle.dom.test.tsx`, `ui.test.tsx`. Not run: `pnpm validate:slack` (needs the Slack bench) and a screen check in a running console. |
| DES-076 | A session's Details pane is a workbench of tabs, and people can include reviewed activity in their next message | Implemented in `workbench.ts`, `Workbench.tsx` and `humanActivity.tsx`. The header or the pane shows the switcher. Details, Computers, Changes, Terminal and Browser follow the same order where available. From 1024px every tab and the Workspace share one pane width taken from the room the sidebar leaves, with a 36rem conversation floor, so the header does not fold at 1024, 1280 or 1440, and the pane reaches 44rem on a wide window (`--session-pane` in `styles.css`); through 1271px the open sidebar folds to its rail while the pane is open, so a wider window never leaves the pane narrower than at 1024 (`SESSION_RAIL_BELOW` in `sidebarState.ts`); under 1024px the sheet keeps Details at 24rem; folded, Details reads pressed for any workbench tab, and More Views holds a view the header has no control of its own for: drawn pressed, named for it ("More Views: Files" folded on the Workspace's files, "More Views: Artifacts" on its artifacts at any width, as the room reads the Workspace's open tab) and its row marked current (`aria-current`, a check), in the session's menu on a phone too; under 1024px the pane is a modal sheet that covers the header until it closes. See `workbench.dom.test.tsx`, `session-context-panel.dom.test.tsx`, `room.dom.test.tsx`, `workspace-hub.dom.test.tsx`, `pane.test.ts`, `workspace-files.dom.test.tsx` and the `session-pane-tabs` screen. |
| DES-069 | Conversation overview and visible work controls | Implemented: Overview, Workspace, Context and Activity header controls collapse into the menu below the conversation's 3xl breakpoint. The addressed overview folds environment, latest context, agents and run changes from existing APIs; delegated transcript calls share one collapsed disclosure. Evidence: `conversation-overview.dom.test.tsx`, `timeline.dom.test.tsx` and route round-trip tests. Live browser verification unavailable in this session. |
| DES-059 | PR review evidence in two panes, with GitHub issue and pull request Workspace tabs | Implemented: `GitHubTab.tsx`, `github-ref.ts`, tenant-scoped `GET /api/v1/github/pull` and `/api/v1/github/issue`, bounded repository/SHA patch cache, workflow status, labels and comments; unit, DOM and endpoint regressions added; `conversation-review-workspace` screen registered for CI. |
| DES-061 | Automations gather schedules and signed GitHub event rules with agent instructions | Implemented; focused Go/DOM tests and phone/desktop screen definitions; CI screens pending |
| DES-001 | Integration controls use the existing system and report real results | Slack/GitHub configuration form implemented. Slack's `/agent` form takes a question and submits to the channel that opened it. The app tests cover a bound channel and a channel that stops accepting requests before submission. Connected accounts separates linking from posting consent. The session header identifies the origin. Only failed or uncertain copies need a notice. Console relay tests use isolated Slack and GitHub clients; restart and signed echo fixtures cover interrupted receipts and no duplicate turns. Live delivery is unverified. |
| DES-152 | A user with primary sign-in can ask in a DM after linking Slack. The run stays in their Personal project and replies in the original Slack thread. | Covered by `TestPrimarySlackDMUsesOnlyTheLinkedPersonalProject` and `TestPrimarySlackDMRunCanBeDeliveredWithoutExposingTheSession`. Delivery requires the original thread and a current account link. |
| DES-153 | A suggestion is a row in Alerts, never a page or tab of its own: Low, from the source Suggestion, with one button named by its kind (Review Feedback for `agent.flagged`, and Review Agent, Assign Manager and Add Weekly Update for the kinds that follow), a check mark that reads Dismiss on every screen, Snooze a Week in its ⋯, and no triage; Undo opens it again. Agent > Evals offers Draft a Fix at the right of the From feedback heading to a person with `agents:write`, never on an agent the builder's tools may not change, and Draft a Fix posts the person's own brief in the agent's manage session | Implemented (RFC 0019 slice 1, console; gap register `crew-feedback-misrouted`, `crew-no-fix-proposals`, `crew-declines-not-remembered`): `isSuggestion`, `suggestionKind` and `suggestionButton` in `sessionCenter.ts`, read by `alertActionLabel`, with the buttons by kind in `copy.ts` `suggestions`, the table later kinds extend. A suggestion's row in `AlertsPage.tsx` keeps its priority Pill and the shared row: its check mark (`RowAction`) is Dismiss, written beside the icon where nothing hovers, its ⋯ holds Snooze a Week (`suggestionSnooze`, `snoozed_until` a week on), and it shows no triage line or panel. Dismiss sends `state: resolved`, which keeps the dismissal on the server, and Undo in the existing notice sends `state: open` (`undoChange`), which forgets it, also for a suggestion dismissed while snoozed. The list of suggestions is `/alerts?source=suggestion`. Draft a Fix is `onDraftFix` on `EvalCandidates.tsx`, which `AgentDetail.tsx` gives a person with `agents:write` on an agent not in `protected` from `GET /api/v1/agents` (kept in `App.tsx`; a list the server did not send counts every agent as protected), and only where the builder session opens (`runs:write` and the entry agent). `builderSession(name, brief)` (`AgentBuilder.tsx`) posts the brief in the existing `manage-<agent>` session, or starts that session with it. The brief (`copy.ts` `evalCandidates.brief`) asks for the four steps of the RFC (`read_agent_evals`, `write_eval_suite` with explicit checks, `preview_agent_change` with the change card, and applying only after approval) and names the agent in code, never with an @, which would route the message to that agent. Evidence: `suggestions.dom.test.tsx` (loaded by `suggestions.test.ts`) and `route.test.ts`. Not done: captures of Alerts and Agent > Evals before and after at 1280x800 and 390x844, light and dark, as this step ran no server; the demo on real models; Draft a Fix for an agent whose only evidence is failed checks, as From feedback shows only while a rated answer waits. |
| DES-154 | Day one tells the truth: while agents cannot answer, Home's composer slot says "Agents cannot answer yet" with one action, Set Up for someone who may fix it and Tell an Admin for anyone else, and nothing else is added to Home; Settings > Workspace > Set up is the first-run flow, one step a screen with a numbered list of the steps and Step n of m, each step worked out from the workspace, done or not, and shown only where the person may take it (Your name only for someone with no name of their own (DES-163), Model provider, Writer and analyst, Spend limit, Notifications, Integrations, and People only while someone waits); Next goes on, and Skip, or Finish on the last step, lead to New and stop Set up opening by itself; the account menu's Settings opens on Set up while a step is open and the person has not left it; a provider is picked from a list and its key form opens under it; Install Core lists each agent's tools; the spend draft starts at $50 a month with an editable $5 cap per approval and saves on Save Limit; integrations are listed by category (Chat: Slack, Code: GitHub), each opening numbered steps; Limits also takes a spend draft and saves only on Save; the + menu starts with the entry agent's starters; Model providers offer the key variables the server found; Health names the sandbox and a store lost on restart | Implemented (RFC 0019, slice 2): `NotReady` (`NotReady.tsx`, read on demand from `pages.ts`, which `HomePage.tsx` draws) and `readiness.ts` (`ready` on `GET /api/v1/me`, read with the session, again when Home opens and every 30 seconds while agents cannot answer; Tell an Admin is `POST /api/v1/me/tell-admin`); `WorkspaceSetup.tsx` at `/settings/setup` and `/settings/setup/<step>`, with `SetupIntegrations.tsx` (numbered steps from `Step` in `AgentIntegrations.tsx`), and `noteSetupOpen` and `noteSetupLeft` in `settingsLinks.tsx`, which `settingsRoute` reads; the provider redirect in `App.tsx` reads `ready` and lands on Set up unless the person left it; `Limits` and `BillingSettings` (`Billing.tsx`) take a draft at `/settings/limits?draft=spend`, $50 a month and Ask for approval; `defaultStarters` in `Chat.tsx` (Build an Agent, Connect My Tools, What Can Agents Do Here); `key_refs` in `ModelProviders.tsx`; Health's banner says a degraded system needs attention. Words in `copy.ts` (`home`, `workspaceSetup`, `chat.starters`). Evidence: `workspace-setup.dom.test.tsx`, `chat.dom.test.tsx`, `model-providers.dom.test.tsx`, `health.test.tsx`, `route.test.ts`, `navigation.dom.test.tsx`, `entry-graph.test.ts`. Screenshots of each step at 1440 and 390, light and dark, in the local screenshot library (2026-12-10). Not done: the project page keeps its own `Setup` and `SetupRow` in `Projects.tsx`. |
| DES-155 | Reach the person: Settings > You > Notifications shows a new person's defaults (Urgent Immediately, Normal Digest, Low Off, Approvals and Questions Immediately), the zone as saved, and a Browser notifications switch kept on the device; deliveries are read on every page, and one that arrives while Humagen is in the background is shown by the browser when the person turned that on; the browser's zone is saved once at first sign-in; Alerts has an Updates tab, the mailbox of results, files and mentions, whose unread count stays on its tab and never reaches the sidebar's badge, and every old inbox link opens it; People has a Waiting tab of who signed in holding no role, with the groups that grant each role | Implemented (RFC 0019, slice 3): `BrowserNotificationsRow`, the Approvals and Questions rows and `withBrowserZone` in `PersonalPreferences.tsx`; `useBrowserNotifications` and `useBrowserZone` in `browserReach.ts`; `canNotify` in `App.tsx`, on every page; the Updates tab in `AlertsPage.tsx`, drawing the mailbox (`mailbox` in `App.tsx`, `tabs` on `InboxPage`) at `/alerts/updates`, and `inboxAt` in `route.ts` for `/inbox`, `/notifications` and `?view=inbox` links; the Waiting tab in `Directory.tsx` at `/settings/people/waiting` (`GET /api/v1/people?view=waiting`). Evidence: `reach.dom.test.tsx`, `notifications.dom.test.tsx`, `route.test.ts`, `entry-graph.test.ts`. Not done: screenshots, as this step ran no server; a browser that shows notifications only from a service worker, such as Chrome on Android, shows none; copy elsewhere that still says inbox. |
| DES-156 | Crew hygiene: Agents is the shared table, each agent by its shown name with its job as a Tag (Coordinator, Approval, Housekeeper, Skill runner, Specialist, and none for the workspace's own), a Health Pill on every row with its flagged answers beside it, one Last 24h cell in place of five columns, and its manager; no picker of an agent to give work to offers a platform role (a schedule, a project's schedule, a GitHub rule, a repository's agent, an app's default agent, a session's handoff), and each starts on the workspace's default, else the entry agent; Agent assignments reads Automatic for Session naming, turns Memory and Alert triage on with a switch that chooses the Housekeeper, and says each job's runs and spend over 7 days; Session Details, Who coordinates, names the agent that answers the session with a Tag for where that is set; a repository with automatic review on says Review not installed, with Install Review | RFC 0021 supersedes the platform-role picker exclusions and job tags. Current servers return Specialist for platform-written handlers, and ordinary worker choices follow their existing access rules. Older servers keep their original role restrictions. The one exception is a session's handoff: `Platform.HandOff` refuses a platform role, so `SessionHandoff` leaves out the approver, the housekeeper and skill-runner on current servers too, by built-in name (`refusesHandoff` in `workers.ts`, DES-093), while a schedule, a GitHub rule, a repository's agent and an app's default agent still offer them (`crew.dom.test.tsx`, "on a current server"). Implemented (RFC 0019 slice 4, console; gap register `crew-roster-hides-jobs`, `nav-agents-empty-columns`, `crew-agents-list-breaks-rules`, and the console halves of `crew-system-agents-offered-as-workers`, `crew-coordinator-shows-wrong-agent`, `project-schedule-defaults` and `first-housekeeping-off`): `Agents.tsx` on `DataTable`, with no lede, the name's Tags in its first column, `HealthCell` (a skeleton while the agent's health is read, Unknown when it cannot be, never Healthy over no checked runs, and the flagged count opening Agent > Evals), `DayCell` (runs, the share that succeeded and spend from the day's analytics, else when it last ran from the roster, else No runs, and the sessions working or waiting now, each opening them) and the roster's manager, else None; Last 24h hides below 36rem of the table and Manager below 44rem. `jobs` from `GET /api/v1/agents` and the workspace's default (`GET /api/v1/projects/~/agents`) are kept by `App.tsx` in `agentJobs.ts` (`keepCrew`, the only part Home loads) and read by `workers.ts` (`workers`, `preferredWorker`, `readWorkers`, `isPlatformRole`, `refusesHandoff`, `useAgentJobs`) in `ScheduleForm` (`Schedules.tsx`, which keeps showing a role a schedule already names so it can be changed), the project's `ScheduleForm` (`Projects.tsx`), `GitHubRules.tsx`, `GitHubRepositories.tsx`, `InstalledClientSetup.tsx` and `SessionHandoff` (`WhoAnswers.tsx`). `WorkspaceAgentSettings.tsx`: the naming menu's empty choice reads Automatic; Memory and Alert triage are switches, and turning one on saves the Housekeeper, else the first agent that meets its requirements, with the agent's menu in the row below while it is on; each job's runs and spend over 7 days are read from `housekeeping` on `GET /api/v1/usage` for a reader with `billing:read` (the memory agent's history summaries count with Memory, and the Approval row says its decisions); the approval agent and the skill runner are never offered for housekeeping. `coordinator` on a session's view reaches `DetailsTab` (`SessionPanel.tsx`) through `sessionAdapter.ts`, `Room.tsx` and `Workbench.tsx`, with its Tag from `coordinatorFrom` (This session, App default, Project default, Workspace default, Built-in); with no coordinator nobody is named in its place. `missingPackage` in `GitHubRepositories.tsx` reads `GET /api/v1/store/packages` and warns while automatic review is on as the form stands and the agent that reviews is a store agent the workspace has not installed; Install Review opens `/agent-store/<package>`, as the workspace alert does, for someone who may change the repository. Words in `copy.ts` (`agentOperations.table`, `preferences.platformAgents.week`, `agentFor` and `roles.housekeeper`, `workbench.coordination.from`, `githubRepos.notInstalled` and `install`). Evidence: `crew.dom.test.tsx` (loaded by `crew.test.ts`), `agents.dom.test.tsx`, `agents.test.tsx`, `entry-graph.test.ts`. Not done: screenshots, as this step ran no server; the Assignments tab still offers every agent, as its route refuses no platform role; a reader without `billing:read` sees no week under a job; the Skill runner Tag is in sentence case, as Tags are. |
| DES-157 | The project week: a project's Scheduled sheet offers Weekly Update as its first action, and one press fills the schedule form with the project's weekly update as the server words it (the entry agent each Monday at a minute past 8:00, posted in the project and held for its owners to publish), made only on Create Schedule; adding a schedule in that sheet is the Automations form, filed in the project; Automations with no automation yet is its title and one action, Start a Weekly Brief, which fills the form with the reader's brief the same way; the schedule form shows the time zone, the reader's saved zone at first, and under When how many times the schedule runs on a day it runs; its quick picks start on Weekdays at 9:00 and end on Every minute; it lists no platform role; a schedule's times are said in its own zone; and a weekly update suggestion's Add Weekly Update opens the project with its Scheduled sheet | Implemented (RFC 0019 slice 5, console; gap register `project-weekly-update`, `crew-no-brief-by-default`, `project-schedule-defaults`, and the schedule form's half of `first-timezone-utc`): `scheduleList` (`schedulePresets.ts`, read only by the pages that offer a preset, so Home does not load it) reads `presets` from `GET /api/v1/schedules`, with `?project=` for the project's Weekly Update, and an older server's answer without them offers none. `ScheduledSheet` in `Projects.tsx` lists the project's schedules, then Weekly Update while the server offers it, which remounts `ScheduleForm` from `Schedules.tsx` with the preset as `initial` (`aria-pressed` once pressed); the project's own form is gone, so the sheet's form is the Automations form with `project` fixed and `sheet` drawn without a card or a title. `Automations.tsx` draws Start a Weekly Brief in `Empty` for a reader with `schedules:write` while the server offers a `weekly_brief` preset. `ScheduleForm` shows Time zone beside When, from `timezone` when changing a schedule, else `zone` (`prefs.personal.timezone`, passed by `App.tsx` to Automations and the project page), and sends it; under When, `whenHint` joins the expression in words and `runsADay` (`cron.ts`, the minutes times the hours by the server's cron grammar, none for an expression the server refuses); `presets` in `cron.ts` are Weekdays at 9:00, Daily at 9:00, Hourly and Every minute, named with no zone; `SendTo` keeps a preset's delivery as a toggle (My Updates for the reader's own brief, Its Creator when changing one, Its Project) and says `heldForOwners` while `agent_posts` is review, which is sent only with `deliver: project`. `inWords(expression, zone)` says the hour as people say it and names the schedule's `timezone` after a time of day on Automations cards, a schedule's page and the Scheduled sheet, whose upcoming and recent times are in that zone too. The sheet's address is `/projects/<name>?sheet=scheduled` (`sheet` on the project route in `route.ts`): `SetupRow` opens a row's sheet from `open` and `onOpenChange` on its item, which `ProjectPage` sets from `sheet` and `onSheet` (`App.tsx` puts it in the address, or takes it out, in place), so the suggestion's button (`alertPage`) opens it. Words in `copy.ts`: `automations.startBrief`, `projects.page.scheduled.weeklyUpdate`, `schedules.zone`, `runsADay`, `whenHint`, `sendMine` and `heldForOwners`; `sendInbox` and `sendProject` no longer say older; `schedules.when` takes the zone, UTC when it is left out, so the approval card's words do not change. Evidence: `project-week.dom.test.tsx` (loaded by `project-week.test.ts`), `cron.test.tsx`, `route.test.ts`, `projects.dom.test.tsx`, `automations.dom.test.tsx`, `crew.dom.test.tsx`, `suggestions.dom.test.tsx`, `entry-graph.test.ts` (Home's budget raised by 1 kB for the address and the zones), adapter `schedule.test.ts`. Looked at in static renders of the server-side markup with the built CSS: Automations empty and with the brief filled in, the new form, and the Scheduled sheet's content filled with a Weekly Update, at 1280, 448 and 390 wide, light and dark. Not done: captures of the running console before and after, as this step ran no server, so the sheet opening from its address, its focus, and the agents' marks were not seen; the zone is typed as an IANA name, as in Notifications, and one the server cannot read is refused with its message on Save; the approval card for a schedule an agent proposes (`schedulePreview` in `packages/adapter/src/schedule.ts`) still words its cron and next run in UTC, though the server now reads that cron in the person's saved zone unless the agent names one. |
| DES-160 | Navigation reaches every place: search finds pages and actions as well as records, one list of keys opens with ?, either settings group reaches the other, each place has one glyph and one name, the Sessions table keeps its titles at any width, New, Search and the places scroll with sessions, and a phone reaches Search and New Session without the drawer | Implemented (gap register, Navigation): Go To and Actions in `QuickSwitcher.tsx`, built by `navigationLists.ts` from the sidebar's places, the Agents hub's tabs and the settings list the person may use, with an action's keys printed beside it from the one registry (`shortcuts.ts`). ? opens Keyboard Shortcuts (`ShortcutHelp.tsx`); Search shows this device's keys (⌘ K or Ctrl K) at rest. The inbox's j/k line is gone from its empty pane. Assignments is a tab of the Agents hub at `/assignments`, and an agent's Open Handoffs (`AgentOperations.tsx`) opens the agent network at `/agent-network?agent=`. Settings is one place: the account menu holds one Settings item, and SettingsNav lists You, then the workspace's sections in four groups (Workspace: Set up, General, People, Apps; Models and tools: Model providers, Voice, Environments; Rules and limits: Limits, Action Policies, Agent Controls; Records: Usage, Health, Audit, Deletion queue), each group only for someone who may see one of its sections; `/settings` opens Profile, and on a phone the list is one labelled picker (`SectionNav`, shared with an agent's settings) above every section (owner, 2026-12-10: "consolidate these or properly split it up"). One glyph per place (`placeIcons.tsx`): Automations keeps the lightning (DES-088), Skills the bookmark, Files the file, Notifications the inbox, Audit the scroll, Environments the cloud. One name per place in `copy.ts` `navigation`, read by the sidebar, settings, search and the browser tab: Health and People no longer open as Monitor and Directory, and search says Sessions. DataTable hides columns by its own width (container queries) and keeps a share for the name as the name cell's own minimum, so the name never runs under the next column, and a row's control may hide by the same widths (`controlHide`); the Sessions priority Pill is in Status from 52rem of table, and Updated says when in words from 60rem. New, Search and the places scroll with sessions (DES-006). The phone bar adds Search and New Session, except in a session, whose header keeps its title and two controls (DES-111). A session's project is a link, with Open Project in its phone menu, and the composer's Project chip shows on phones. Dropdowns carry no arrow (DES-096). Evidence: `navigation.dom.test.tsx`, `shortcuts.test.ts`, `route.test.ts`, `workspace-navigation.test.ts`, the `sidebar-views`, `sidebar-recents` and `notification-views` DOM tests, and `scripts/screens/sidebar-scroll.ts`. Not done: screenshots, as this step ran no server; the inbox's keys in the list, as no inbox is reachable before RFC 0019 slice 3; the lightning still marks Background Tasks in a session's views. |
| DES-161 | A person supervises running work from where it is listed: a list says whether a session waits on them and for what, with a Needs you Pill, and filters by Needs you and Stopped; a session's row, its title menu, a selection and each Active runs row stop its work, also while it waits on a person, and say Stopping until the run ledger records the end; a failed answer whose cause names its fix offers the page that does it to a reader who may act there; Decline carries an optional note of what to do instead; Alerts names an agent by its shown name and a source in plain words, with one Pill on a row; and a returning reader sees where new messages start, and the session opens there | Implemented (gap register, Supervision): the Status column, Needs you and Stopped (`status=needs` asks for waiting sessions and keeps those `waiting_on_you`) in `SessionsPage.tsx`, with `SessionStatus` and `SessionRowMenu` in `sessionStatus.tsx`; so the session's name keeps its room, what a session waits for shows beside its Pill from 60rem of table (5rem at most), a row that waits on the reader carries no priority Pill, and a row's ⋯ hides below 36rem, where a selection's Stop still ends work; the sidebar row's Needs you Pill in place of its dot (`Sidebar.tsx`), which `scripts/screens/sidebar-sources.ts` checks. Stop: `useRunStops` (`RunStop.tsx`) on each Active runs row with the shared `ItemStopControl` (`ActiveRuns.tsx`), and `useSessionStops` (`sessionStops.tsx`) for a Sessions row's ⋯, a sidebar row's menu, the selection's ⋯ (`SessionBulkControls.tsx`) and the title menu (`SessionActions.tsx`), through `POST /api/v1/runs/{id}/stop` and `POST /api/v1/sessions/{id}/stop` with child sessions; the composer's Stop hint no longer promises Esc. A failure's next action is `useFailureFix` (`FailureFix.tsx`) in its row (`Room.tsx`, `ChatConversation.tsx`): Open Model Providers with `clients:write`, Open Limits with `billing:write`, Open Apps with `clients:write` and Open Agent Access with `agents:write`; where no model provider answers, anyone else may Tell an Admin (`POST /api/v1/me/tell-admin`), once a day; Retry stays only where the adapter says it can succeed. Decline's note is `note` on the Button contract (`packages/primitives`), a note box in the web Button (`packages/renderweb/src/buttons.tsx`), the approval card's Decline (`ApprovalCard`) and `note` in `answerOfAction` (`packages/adapter/src/question.ts`); a call that acts as the person declines with none, as the server lets only that person add one, and Slack sends Decline alone. Alerts: `alertTitle` and `alertSource` (`alertWords.ts`) in `AlertsPage.tsx`, whose row keeps its priority Pill, the triage's severity staying in its panel. New since you looked: `useSeenBefore` (`marks.ts`), kept as the sidebar marks a newly opened session read, and `useNewSince` and `NewSinceRule` (`newSince.tsx`), drawn in the reader's unread color, still. All words are in `copy.ts` `supervision`. Evidence: `supervision.dom.test.tsx`, `active-runs.dom.test.tsx`, `sidebar-views.dom.test.tsx`, `session-center.dom.test.tsx`, `route.test.ts`, adapter `question.test.ts`; `pnpm validate:slack` passes. Not done: Stop Run in a pending card's ⋯ (each Active runs row stops a waiting run); telling an admin about a spending limit, a refused sign-in or an agent's access, which no route takes yet; alert titles built from shown names on the server (`raiseOnlineHealth`) and check names such as step_limit in plain words; screenshots, as this step ran no server. |
| DES-162 | A project says how it stands and who owns it, and every way into it leads somewhere: New Project starts from Blank or one of the server's templates and offers Private first, from the Projects page and the composer alike, as one form; People adds a member by name, email address or a person found in the directory, keeps `role:<name>` as typed, and the access line names the project's owners; the project's ⋯ holds Post Update and History, each a sheet; an empty Context sheet offers Add Source and an empty External references sheet offers Connect Slack; one muted line under the title says what runs, what is unread and how many sessions and sub-projects it holds, each fact a field of its own (DES-002), and its row in Projects carries one still dot, Working or else Unread; Setup lists the project's Files | Implemented (gap register, Projects: `project-templates-unused`, `first-project-templates-hidden`, `project-create-access-split`, `project-people-subject`, `project-announce-history-hidden`, `project-context-dead-end`, `project-state-at-a-glance`, and the console half of `project-files-unseen`): `NewProjectForm` in `NewProject.tsx`, which reads `GET /api/v1/project-templates` when it opens and holds the templates' place with skeleton rows until they arrive, sends `template` with no kind of its own, and sends `visibility: private`, which makes the creator its one owner on the server; `ProjectsPage` draws it in its sheet, and the composer's `ProjectChoices` (`ProjectPicker.tsx`) draws it inline inside the message's form, where Enter makes the project and never sends the message, so the picker's second form is gone. `ProjectPeople` (`ProjectTabs.tsx`) searches `GET /api/v1/people` as Who is typed (`usePeopleSearch`) and adds a person found by `@handle`, which the server keeps by subject, as it does a name or an address typed in; a role or everyone is never searched for. `AccessLine` in `Projects.tsx` reads `owners` from `GET /api/v1/projects/{name}/members` and names them (`ownerNames`), never by subject. Post Update (`PostUpdate`, which the project's inbox shares) and History (`ProjectHistory`) open from `ProjectPage`'s ⋯; Post Update is offered only where the project lets the reader announce. `EmptySheet` gives the empty Context sheet Add Source, a link to Knowledge for someone with `knowledge:write`, and the empty Slack form Connect Slack, a link to Slack in Apps. `standingOf` and `StandingDot` read the project's own counts, so the line and the dot cost no request. The Files row (`useProjectFiles`, `FilesSheet`) reads `GET /api/v1/memory/files?scope=project-files` for a project other than the workspace and a Personal one, for a reader with `runs:read`, and its sheet lists the first 20 paths with Open Files, the project's tab under Files. Words in `copy.ts` (`projects.form`, `projects.page.standing`, `update`, `history`, `files`, `context.addSource`, `slack.connect`, `visibility.ownedBy`, and `project.whoHint`, `whoFound` and `addOne`). Evidence: `project-gaps.dom.test.tsx` (loaded by `project-gaps.test.ts`), `projects.dom.test.tsx`, `projects.test.tsx`, `roles.dom.test.tsx`. Not done: screenshots, as this step ran no server; project runs reading the project's files, which is the platform's half of `project-files-unseen` (`saved_file_context` reads My Files only); `ProjectRollup` stays unmounted, so an initiative's risks, decisions and attention items across its sub-projects are not shown; the composer offers New Project to someone without `projects:write`, which the server refuses, as `Chat.tsx` does not pass `canCreateProject` to the picker. |
| DES-163 | A row in People shows the person's picture or initial, never an empty circle, their name, their handle, You on the reader's own row, their own projects as references (a personal project is never one), and their role at the right; the reader changes their own name in place on their row and nobody else's; a role is the server configuration's, shown read-only with one line saying so, and no row has a control the reader cannot use; Set up asks someone with no name of their own for one as its first step, filled in under development sign-in with the server's `git config user.name`, and never asks someone whose sign-in gave a name | Implemented: `PersonRow` in `Directory.tsx` and `PersonMark` (`PersonMark.tsx`), which takes the person's `picture`; `projectsOf` in `internal/httpapi/people.go` leaves personal projects out; `ask_name` and `suggested_name` on `GET /api/v1/me` (`askName` in `internal/httpapi/server.go`; `DevName`, read once at start by `gitUserName` in `internal/app/authn.go`); `YourName` in `WorkspaceSetup.tsx` at `/settings/setup/name`, which saves the display name Profile saves. Words in `copy.ts` (`directory`, `workspaceSetup.name`). Evidence: `directory.dom.test.tsx`, `workspace-setup.dom.test.tsx`, `route.test.ts`, `ask_name_test.go`, `directory_test.go`, `authn_test.go`; captures at 1440 and 390, light and dark, in the local screenshot library (2026-12-10). Not done: changing a role, as no API grants one (roles come from `auth.groups.roles` or `policy_file`); a ⋯ menu with Remove From Workspace, as no API removes a person. |
| DES-164 | Every form or picker opened from a page opens in one drawer, `Drawer` from `@humagen/web`: it slides in from the right and leaves on the same 200ms quadratic ease-in-out curve as menus and dialogs, the page behind it dims, and under reduced motion it neither slides nor fades. Its header holds the title on one line and Close, on the page header's line (DES-027); its body scrolls; a form in it ends with `DrawerFooter`, which keeps Cancel and the primary action on the drawer's bottom edge. Focus stays inside while it is open, Escape closes it, and focus goes back to what opened it. `Inspector` stays for a panel that docks beside a conversation. The owner asked for "proper drawers with standard animations" and for components "so we can use the same underlying principles consistency throughout" (2026-12-10). | Implemented: `packages/web/src/Drawer.tsx` on the Radix sheet primitive (`SheetPanel`, `SheetBar`, `SheetBody`, `SheetFooter` in `packages/renderweb/src/ui/sheet.tsx`) and the `aui-drawer-in`, `aui-drawer-out` and `aui-scrim-*` animations in `theme.css`. Moved to it: New Project, Edit Project, Post Update, the project history and every project setup row and access sheet (`Projects.tsx`), model providers, the Connections MCP sheet, New Source (`Knowledge.tsx`, was an Inspector), New Folder and Add File (`SkillsLibrary.tsx`, were Inspectors), the memory editor (`MemoryLibrary.tsx`), Add MCP (`ToolServers.tsx`) and Fork Project. `consolidation-guard.test.ts` fails on a new import of the sheet primitive, a side panel drawn by hand, a native `<dialog>`, or an Inspector outside the conversation panels. Corpus forms and pickers use the same Drawer, including New Corpus, source filing, source setup and hand-off. Workspace setup presents its steps inline. |
| DES-165 | An empty state is `Empty` from `apps/console/src/ui.tsx`: a title and at most one action, the way to fill it. A whole view that holds nothing uses the default, a display title with an optional line; a list inside a section, a sheet or a card uses `inline`, one muted line, with the action under it. Never a bare paragraph. The owner asked for components "so we can use the same underlying principles consistency throughout" (2026-12-10). | Implemented: `Empty` gained `action` and `inline`; `EmptySheet` (Projects), the composable shadcn Empty (Context health) and about 90 ad hoc muted paragraphs across the console moved to it. `consolidation-guard.test.ts` fails on a new empty-state paragraph or an import of `@humagen/renderweb/ui/empty`, and names each one that stays with its reason. |
| DES-166 | Every settings page is built from `SettingsGroup` and `SettingRow` (`apps/console/src/SettingsParts.tsx`): a titled box of rows, each row its name and hint at the left and its control at the right, a field in a column of its own (`field`) or across the row (`wide`). With `id`, the name is the control's label and the hint its description. The owner asked for components "so we can use the same underlying principles consistency throughout" (2026-12-10). | Implemented: `SettingRow` gained `id`, `icon` and `field`; `SettingsFormRow` is retired and its call sites in Your settings (profile, notifications, memory), Workspace settings (suggested skills, conversation history), workspace agents and the router moved to boxed `SettingRow`s. `consolidation-guard.test.ts` fails if `SettingsFormRow` comes back. |
| DES-167 | A form's choice from a list is `NativeSelect` (no arrow, DES-096); a choice in a toolbar or a page's header is `Menu`, and so is one agent chosen to act on in a pane (`Menu` with `pane`, as Hand Off is, DES-093). People, roles and agents are picked in one `TokenField` or `ApproversField`, as reviewers are; `PickMany` stays for attaching things that each carry a line of their own (sources, skills). The owner asked for components "so we can use the same underlying principles consistency throughout" (2026-12-10). | Implemented: raw `<select>`s across the console moved to `NativeSelect`. `consolidation-guard.test.ts` fails on a new raw select or a `PickMany` of people, roles or agents. Left: two selects inline in a sentence (`AgentAlertRules.tsx`, `GitHubTab.tsx`); follow-ups in files another change owns (`Assignments.tsx`, `AgentDefaultSkills.tsx`, `FilesPage.tsx`, `Governance.tsx`, and the corpus readers and agents in `Corpora.tsx`). |
| DES-168 | One of a few choices is `Segmented` from `apps/console/src/ui.tsx`, never a row of toggle buttons drawn by hand. The owner asked for components "so we can use the same underlying principles consistency throughout" (2026-12-10). | Implemented: Usage's range, Analytics' time range, a scratchpad's Edit and Preview, a workspace file's Edit, Preview and Changes, and Changes' compare choice moved to it. `consolidation-guard.test.ts` fails on a new literal list mapped to pressed buttons. Left, each named in the test: the approval queue's Waiting and Answered (`Governance.tsx`, follow-up once its owner lands), an artifact's view tabs (`Deliverables.tsx`, a follow-up to `Tabs`), the eval schedule presets and the search kind filters, which wrap so every choice stays in view, and the look editor's picture grid. |
| DES-170 | A shared session shares conversation context. Each computer belongs to one person. Its terminals, browser windows, desktop and SSH use the same guest. | Implemented in `WorkbenchComputers`, `internal/computer` and the platform computer registry. [Access rules and release checks](../guides/computers.md). |
| DES-171 | The coordinator speaks as flat text. Name the specialists it delegates to, group adjacent delegations and keep decisions and failures visible. | Implemented in `AgentMessage`, `Room` and `ChatConversation`. Covered by `chat.dom.test.tsx`. Supersedes the answer mark in DES-094. |
| DES-169 | Memory you can ask and settle: an agent's Memory section keeps its document of notes by kind and gains an Ask or update bar pinned at its bottom; a question is answered from the notes with the notes it used, and a change asked in words (add, change, forget) comes back as proposals kept or discarded in place, never applied on the answer's word; the agent's memory settings and a person's own (Settings > Memory) are built from the same rows: on or off, who writes it, learning from conversations that used tools, use in projects, Manage (the notes in a large modal with the same bar), and Delete All with a confirm step in the row; a row that arrives rises in, one that leaves closes up, on the shared motion lengths, and only fades with motion reduced | Implemented: `AgentMemory.tsx`, `MemoryDocument.tsx`, `MemoryAsk.tsx` (the `Composer` without attachments), `MemorySettings.tsx`, `humagen-row` in `styles.css`; `POST /api/v1/agents/{name}/memory/ask`, `POST /api/v1/me/memory/ask`, `DELETE /api/v1/agents/{name}/memory`, `DELETE /api/v1/me/memory`, `GET` and `PUT /api/v1/agents/{name}/memory/settings`, `remember_from_tools` on personal preferences; `memory.Store.Propose`, `SetOff` and `Off`. Evidence: `memory-ask.dom.test.tsx`, `navigation.dom.test.tsx`, `route.test.ts`, `propose_test.go`, `memory_ask_test.go` and the contract test, `TestAnAgentWhoseMemoryIsOffIsSentNoneOfIt`; captures before and after at 1440 and 390, light and dark, with a real model answering, in `~/humagen-screenshot-library/2026-12-10-memory-ask/` and as text in the pull request. The memory window fills the phone viewport and editable notes wrap. Delete All takes focus only when returning from confirmation. Not done: how long notes are kept (no retention on the server); which agent writes memory is the workspace's one memory agent, changed in Settings > General, not per agent. |
| DES-002 | Use spacing instead of dots between words in UI metadata | All boards and touched console metadata implemented and checked; audit other console screens when changing them |
| DES-003 | Reveal the message Fork action on hover and keyboard focus | Native saved-fork API, immutable lineage, source checks and inspector built; shared action wiring pending |
| DES-004 | Reveal full message date and time on hover and keyboard focus | Human messages and announcements implemented, DOM-tested and browser-checked; agent-message timestamps pending |
| OPS-001 | Durable assignments, scoped autonomy, agent pause and recorded coordination | Domain stores, admission/tool guards, OpenAPI routes and console components implemented. Restart tests cover memory and Postgres; UI DOM tests cover saved and refused actions, inherited policy provenance, effective pause, typed contract inputs and reviewed deadlines. Native reminders survive restart on the same confined inbox item. Done checks and continuation are shown on the assignment's card, and its recorded run opens the message page of the run that answered, which shows the recorded answer when the run has no session trace: DOM tests cover a card with and without checks, and all eight light, dark, desktop and phone before and after captures of the card and the run page are in pull request 343. Not seen in a browser: a card without checks and a count above one. Global navigation, screenshots and source-health integration belong to the following stack layers. |
| DES-005 | Keep this requirements record discoverable and accurate | Documented; AGENTS.md references this file |
| DES-006 | Keep sidebar and main content scrolling independent | Implemented; Chromium wheel regression covers phone and desktop |
| DES-007 | Agent badge text remains contained at narrow widths and enlarged text sizes | Fixed; dark phone/desktop containment regression passes |
| DES-008 | Agent/project discovery belongs in the new-conversation picker | Implemented; search and selection preserve drafts/files and cannot submit work |
| DES-009 | Use consistent action icons and readable inbox recovery groups | Implemented; semantic shared icons, touch targets, collapsed companion diagnostics and native recovery captures |
| DES-010 | Notifications consolidates actionable work and delivered updates | Implemented; one Notifications feed, one status/type filter panel and a permission-aware Alert Rules companion tab |
| DES-011 | Conversation drawers reflow desktop content, with a compact header and consistent controls | Implemented; shared inspector dock, mobile native dialogs and responsive browser regressions |
| DES-012 | Workspace search is a centered modal with indexed content and native destinations | Implemented; permission-confined content indexes, API contract, replay and search interaction tests |
| DES-013 | Project selection is directly editable before starting work; every starter suggestion remains available | Implemented; searchable project selection and draft-preserving prompts in the + menu |
| DES-014 | Composer context choices use named categories and scoped subpanes | Implemented; Agents, Projects and Skills preserve the draft, and channel choices stay inside their project |
| DES-015 | Shared web controls use one semantic theme, font and responsive sizing | Implemented; standard shadcn Radix controls, renderer adapters and foundation stories |
| DES-016 | Skills packages and managed Memory chains have browsable, scoped files | Implemented; immutable packages, folder import/editor, native memory review and private contextual chat |
| DES-017 | Related destinations use tabs and compact operational screens | Implemented; permission-aware Library, Agents and Operations hubs, bounded policy rows and actionable source health |
| DES-018 | Motion and metadata make navigation changes easy to follow | Implemented; Tailwind drawer/menu states, retained inert exits, reduced-motion behavior, named project pills and + New above search |
| DES-019 | Project work has readable states, scoped filters and honest recovery | Implemented; automated delivery checks pass; final browser/CI verification pending |
| DES-020 | Workspace previews reuse console controls, fonts and consolidated navigation | Implemented; automated delivery checks pass; final browser/CI verification pending |
| DES-021 | Sidebar conversations show their title; projects and conversations can be pinned independently | Implemented; saved preferences, access checks, restart and DOM regressions, and responsive sidebar captures |
| DES-022 | Conversation actions support rename, archive and admin-reviewed deletion | Included in the consolidated branch; bounded API, durable lifecycle and review UI checks |
| DES-023 | A deployment and each workspace brand the console from the spec, without a fork or a rebuild | Implemented; spec, server, API and console tests pass; browser check of a branded build pending |
| DES-024 | An agent calling another agent reads as a message, nested under its caller | Implemented in `AgentMessage` (`AgentCall`); checked live: `@lead` called researcher, then writer, with real providers |
| DES-025 | Stop lives on the working agent's mark; the composer sends and queues | Superseded in part by DES-080 (2026-11-20): the mark still stops its agent, and the composer now has a Stop for the whole session and every running item a Stop of its own. Implemented: `StoppableMark`, `useRunStop`, queue `adopt`, Esc; room, core queue and web tests pass |
| DES-026 | Activity lists every agent run in time order, each opening a replayable conversation | Implemented; `activity.dom.test.tsx` and `ui.test.tsx` pass; checked in the browser |
| DES-027 | Drawer headers align with the page header | Implemented with `--humagen-header-h`; measured equal in the browser at desktop width |
| DES-028 | Share and People & Access are one panel | Implemented: the Share drawer is People & Access; room tests pass |
| DES-029 | A turn shows a status only when it adds information | Implemented; checked in the browser |
| DES-030 | No AI disclaimer in the console; the terms of service say it | Superseded by DES-085 (2026-11-21): the composer shows one line again. An agent's answer in the console still adds none |
| DES-031 | A message names no agent under it; a router's pick is a checkpoint | Implemented: `Checkpoint` in Chat and Room for a run the dynamic router joined. In a root session a message gets one answer, and why it came from where it did (a mentioned agent, a search match) is in the answer's activity, never a line of the conversation (`traceEvents` in `responseSource.ts`, `session-answers.dom.test.tsx`, `message-refs.dom.test.tsx`); not rechecked in the browser since |
| DES-032 | The conversation header shows which agents took part, not a count | Implemented: `Involved` in `ConversationShell.tsx`; `ui.test.tsx` passes; checked in the browser |
| DES-033 | A turn shows its thinking and steps inline, where they happened, with what each was given and returned | Implemented in `WorkSteps.tsx` and renderweb `StepIO`; web and core tests pass; checked live |
| DES-034 | A finished turn says how long it worked | Superseded by DES-086 (2026-11-21): the console shows no "Worked" line and no control under an answer. `turn.completed` still carries `durationMs`, which Slack's plan title uses |
| DES-086 | A turn is its own activity: steps and called agents in time order where they happened, each called agent a full message of its own with its stream and its own rating, and no line or control that sums the turn | Implemented: `CallThreadContext` and the `embedded` form in `AgentMessage.tsx`, `CallThreads` in `MessageRefs.tsx`, `turnOfCall` in `callTurn.ts`; core, web and console tests pass; checked in the browser on a real run with two agents in parallel |
| DES-097 | Keep active runs in a compact, scrollable list above the composer. Open a run's question or approval in the conversation, where its request, full details and controls appear together. Keep each agent's Stop on its mark. On a session's page, one answer at work alone, with no call of it open and nobody waited on, is not listed again: its turn just above says how it goes (its mark, its retry line and Steps), its mark stops it and the composer's Stop stops it too (DES-080, DES-025). On a touch screen the mark's Stop is then the one per-run Stop, so it takes 44 by 44px: drawn at 28px with the invisible margin every control has there (DES-040), and the agent's name beside it at least 44px wide, so the name's own margin no longer reaches over the mark. The list is there once two things go or one waits on a person, when the composer offers no Stop and the row keeps its own (DES-161), and while a Stop asked of its row has still to say how it went. | Agent replies keep their place under DES-086. The [OpenBot](https://openbot.run/) example informed the run list. [AI UX Playground's Human in the loop pattern](https://aiuxplayground.com/pattern/human-in-the-loop) informed the inline review. A shared card groups the request, evidence and controls. It retains a receipt with the decision and the proposed action. A confirmed approval or decline replaces the buttons without a reload, including when the session opened already waiting (see `room.dom.test.tsx`). Yes and No submit on click. Other choices have a Send Answer button. A failed written answer keeps its draft. [Implemented comparison and evidence](../plans/humagen-side-by-side/README.md#conversation-decisions). One answer at work alone: `drawnAbove` on `ActiveRuns` (`ActiveRuns.tsx`), set by the session's page (`Room.tsx`); a run-only conversation (`ChatConversation.tsx`) keeps its row. Evidence: `active-runs.dom.test.tsx` ("with its turn drawn above, one answer at work alone is not listed again; two, or one waiting on a person, are"), `room.dom.test.tsx` ("Active runs matches each transcript's live retry count, yields to approval, and is not drawn for one answer at work alone"), `retry-chain.dom.test.tsx`; seen after a Home send at 1024x664. At 390x844 with a touch screen, the mark's Stop measured 28 by 28px drawn and, by where a touch lands, 44px tall but only about 39px wide, the name's margin covering all but 3px to its right; now about 44 by 44px (8px of margin each side, the name starting where the margin ends). Measured there: from send through five tries to the end the composer did not move (before, the card's coming and going moved it 46px at the start and at the end). The card still comes and goes when what it lists changes (a decision asked or answered, a second run): each row moves the composer by its height, 46px for one row at that size; a reader scrolled up stays where they were, and one at the end keeps the last line clear of the composer (DES-080), so the words move with it. |
| DES-098 | Use the shared picker for Workspace automation assignments. Let admins require agent instructions or declared tools for session naming, memory and alert triage. | The picker filters eligible agents. The server validates assignments and checks the published agent revision before starting its automation. Platform roles and automations share the Agent assignments section and align their controls. Each automation keeps its picker and requirements together. Platform role rows open their model and profile settings. From RFC 0019 slice 4, Session naming reads Automatic, Memory and Alert triage are turned on by a switch that chooses the Housekeeper, and each job says its runs and spend over 7 days (DES-156). |
| DES-099 | Offer quick composer actions through slash commands. Attachment, agent selection and approval open the existing controls. | The + menu uses the same controls. Published skills keep their commands. The one-message Post Only option was removed from the + menu. |
| DES-100 | Workspace settings contain workspace controls. The personal Profile holds account access and a collapsed permissions list. | Workspace uses the existing Projects navigation and omits the deployment introduction. The old Access address opens Profile. |
| DES-101 | Every readable project can show recorded next actions from its conversations. A member can send an action item to an available agent in its source thread. | Action items use structured run outcomes. Durable assignments provide progress and results. The source conversation and its existing access rules govern each item. |
| DES-102 | Project names in the sidebar open the project. The adjacent control expands the conversations. | Both controls work by keyboard or pointer. The same conversation links work in Pinned and Recent. |
| DES-103 | Deleting a standing alert uses a compact modal with the safe action focused first. | Escape returns focus to Delete. A failed request leaves the modal open and reports the error. |
| DES-104 | The editable artifact starters use OpenDocument for documents, slides and sheets. | Humagen creates and previews .odt, .odp and .ods. Office files remain available when requested. |
| DES-105 | Message menus include Fork and emoji reactions, including a flag. | People can add or remove their own reactions. Authorized agent tools can react to visible turns in their current conversation. |
| DES-106 | Workspace owners can prepare a cloud environment from a registry image or export files for an approved build. | A build uses a pinned base and keeps its setup script offline. Registration checks and pins the resulting image. An environment can suggest repositories already available to the workspace. Workspace editors can rename a registered environment, add a description, or change its default repositories for new sessions. The build recipe accepts a setup script from a local file. |
| DES-107 | The composer shows Talk Live when duplex is available. | When it is off, the composer menu links to Voice settings. The ordinary microphone follows its own availability. |
| DES-108 | Environments places New environment at the right of the page heading. | The list shows the pinned image and update action. It explains on-demand sandboxes and the image layer cache. |
| DES-109 | The message action bar opens an anchored reaction picker. | Pick an emoji to post it. Keep the count under the message. Fork is a direct button in the same bar, after the picker, not an item in More actions. Show the Add reaction tooltip above its button to fit narrow screens, checked by `side-thread`. |
| DES-110 | Opening the Browser pane shows a connected browser immediately. | Capture on open when there is no recent local screenshot. Keep navigation and refresh in the pane. |
| DES-111 | Keep the session title and two action controls in the phone header. | Details stays visible. Session actions collects New Session, personal pinning, copy ID, session management, and workspace views. If the deployment accepts registered images, the menu also opens Environments. |
| DES-112 | A person can publish a private cloud environment and control what its sessions can access. | Partial. Private computers implement image and size selection, expiry, SSH and stop. Remaining environment controls are proposed in [RFC 0013](../rfcs/0013-reusable-environments.md#secure-cloud-sessions). Cover repositories, setup, outbound internet, SSH, HTTP previews, HTTP secrets, variables, workload identity federation, private networking, and sharing. Show effective access and expiry. Verify denial and revocation against a running sandbox. |
| DES-035 | Agents are told apart by a bot in their color; a mention opens a profile on hover | Implemented: `AgentInitials` (drawn by `bot-avatars`, initials where there is no canvas), `MentionLink`; `ui.test.tsx` passes; marks checked in the browser on `/gallery.html`, dark and light. In an agent's answer: `remarkMentions` (`packages/renderweb/src/mentions.tsx`), `mentions.test.ts` passes, checked in the browser on a local run, dark and light |
| DES-036 | The composer holds what is picked, and the first message posts before anything else runs | Implemented in `Composer.tsx` and `Chat.tsx`; web tests and the `home` screens pass |
| DES-037 | Health reports active model providers and dependencies. Workspace settings group configured and available providers, put Add in the header and offer a reversible switch for workspace-managed providers | Implemented: `GET /api/health`, `Health.tsx`, `ModelProviders.tsx`, `PATCH /api/v1/model-providers/{name}`; platform, HTTP and web DOM coverage. Fireworks shows under available providers, checked in the browser at 1100 and 390 wide, light and dark |
| DES-038 | Screens open ready to read, filter once, and keep message actions quiet at rest | Implemented in #112; web, core and Slack tests pass; phone and desktop screens pass |
| DES-039 | Changing screens never blanks or jumps; chrome is glass on one app frame | Implemented: `transition.ts`, delayed skeletons, frame and chrome glass; web tests and Console screens pass; navigation CLS measured 0 at no added latency. Revised 2026-12-01: a change of screen waits on its own reads alone, drops the hold where reads are too slow for it to bridge, and pictures only the content area, so a press on the sidebar during the fade is taken; the hold measured about 95ms where it was about 350ms at 250ms a read. Revised 2026-12-02: a session's page reads its session first and draws its last answers whole, with what the agents they called answered, so nothing jumps into the thread; layout shift 0.0001 to 0.0009 where it was 0.037 to 0.11 |
| DES-040 | The console works on a phone and installs as an app: touch targets, the keyboard, safe areas, a modal drawer, an Inspector sheet, an offline screen and a prompt for new versions | Implemented: `styles.css`, `viewport.ts`, `pwa.ts`, `sw.ts`; web and Go tests pass; Console screens pass at 320, 375, 390, 430 and 844x390 with 44px touch targets and 16px fields; iOS keyboard and install need a real device |
| DES-041 | Agents a message goes to are its @mentions, never chips beside the project; a message has no cap on mentioned agents | Implemented: `mentionsIn`, `withMention`, `withoutMention` in `tags.ts`, `mentionPicks` in `Plus.tsx`; `pkg/threads.Decide` runs every tagged agent; web, tags and platform tests pass; `chat-mentions`, `channel-plus` and `workspace-find-help-selection` screens pass |
| DES-042 | On a phone the console fills the installed app's screen, the navigation bar keeps page controls clear of the drawer button, and Home keeps the chat bar in reach of a thumb | Implemented: `App.tsx`, `viewport.ts`, `styles.css`, `HomePage.tsx`, `PaneMenu.tsx`; the screen harness rejects drawer overlap; Chromium captures use simulated device insets; installed iOS needs device verification |
| DES-043 | The brand's colors edge the page round its corners and glow round the chat bar, turning while a reply is in flight | Implemented: `styles.css`, `Composer.tsx`; web tests pass; screens pass light and dark at 1280x800 and 390x844 |
| DES-044 | A conversation has a wave down its left edge to scan and scrub through its turns, and the keyboard opens and closes cleanly on a phone | Implemented: `TurnRail.tsx`, `Thread.tsx`, `Chat.tsx`, `Room.tsx`, `viewport.ts`; web tests pass (`wave.dom.test.tsx`, `pwa.test.ts`); screens pass at 390x844 and 1280x800; the keyboard on iOS needs a real device |
| DES-045 | A phone reads like a native chat app: quiet message actions, a one-line chat bar and header, Chat and Work at the top of Home, a swipe from the edge for the drawer, and the installed app opening on Chat | Implemented: `theme.css`, `styles.css`, `Composer.tsx`, `ConversationShell.tsx`, `ModeSwitch.tsx`, `Sidebar.tsx`, `manifest.webmanifest`; web tests pass; screens pass at 390x844 and 1280x800 |
| DES-046 | A structured review reads as a card with its evidence in place, the same in Slack | Implemented: core `readReview`, components `ReviewCard`, the `Review` primitive in renderweb and renderslack, `GET /api/v1/github/source`; core, Slack, web DOM and Go tests pass; `pnpm validate:slack` passes; `conversation-review-*` screens pass at phone and desktop |
| DES-047 | Skills are slash commands, the only way the console offers them: `/` opens a menu of the skills a message here can name, fuzzy filtered with the match highlighted; `@` offers no skill or `@skill:`, `$` opens nothing, and a posted `$name` or `@skill:name` shows as a `/name` chip | Implemented: `commands.ts`, `tags.ts`, `Composer.tsx`, `ui.tsx` (`Mentioned`), `pkg/threads/tags.go`; web, threads and platform tests pass; `chat-at`, `chat-slash`, `chat-slash-picked` and `composer-menu-skill-selection` screens at 390x844 and 1280x800 |
| DES-048 | A turn reads as a transcript: words and runs of tool calls in the order they came, each run one line that names what it did, a file written opening in the Workspace, and the reader's messages on the right | Implemented: `packages/core/src/timeline.ts`, `packages/components/src/timeline.ts`, `WorkSteps.tsx`, `ToolLines` for Slack, `Room.tsx` message sides; core, components, adapter, renderslack and web DOM tests pass; `pnpm validate:slack` passes; screen `conversation-timeline` passes at 390x844 and 1280x800 |
| DES-049 | The sidebar lists Recents newest first, Pinned on top, Projects and Archived as views; each row says its project, its age or an unread dot, and whether it waits on a person, runs or failed | Implemented: `conversationList.ts`, `marks.ts`, `Sidebar.tsx`, `pkg/marks`, `PATCH /api/v1/sessions/{id}/marks`, `waiting` and `last` on thread summaries; Go, web and DOM tests pass; `sidebar-recents`, `sidebar-row-actions`, `sidebar-projects` and `sidebar-archived` screens pass at 390x844 and 1280x800 |
| DES-049 | A finished turn that changed files ends with a card of them: how many and their lines, a Review, and a row per file that opens its changes | Implemented: core `turnChanges`, web `TurnChanges`, `ChangedFiles` for Slack (`packages/components/src/turn-changes.tsx`); core, web DOM, renderslack and Slack app tests pass; screen `conversation-timeline` passes at 390x844 and 1280x800; the Slack fixtures `changesTurn` and `manyChangesTurn` pass `blocks.validate` |
| DES-050 | The Workspace is a pane of tabs beside the conversation: + opens items, tabs close, Expand and Show Two Tabs, tabs in the address, a full-screen sheet on a phone | Implemented: `Workspace.tsx`, `pane.ts`, `Inspector` `expanded`; web, pane and route tests pass; `workspace-pane-split`, `workspace-pane-expanded` and the other Workspace screens pass at 390x844 and 1280x800. Show Two Tabs needs a 42rem pane: docked beside the conversation, whose 36rem floor keeps the header from folding, that is from 1626px wide with the default sidebar (1605px before), and expanded at any desktop width (DES-076) |
| DES-051 | Memories by scope: what a conversation, its session and each message used and wrote, read only | Implemented: `Memories.tsx`, `GET /api/v1/sessions/{id}/memory-use`, `Run.memory`; web, route and Go tests pass; `workspace-memories` screens pass at 390x844 and 1280x800 |
| DES-052 | Conversation files, scratchpads, code editing, change review and artifact publication, in one Workspace panel opened from Conversation Settings beside a compact header | Implemented: `WorkspaceFiles.tsx`, `Workspace.tsx`, `ConversationShell.tsx`, `/api/v1/sessions/{id}/files`, `GET /api/v1/sessions/{id}/sandboxes`; web, route, Go race and confinement suites pass; `conversation-header`, `workspace-*` and `ide-*` screens pass at 390x844 and 1280x800 |
| DES-053 | Notifications sort into the reader's own views: Inbox, Unread, Hidden and Done, with per-reader hide and delete | Implemented; per-reader marks and counters, bulk API with isolation tests, DOM and route tests, phone/desktop captures |
| DES-060 | Pull requests across workspace repositories, with board/list views and filters | Implemented; `pull_requests.go`, `History.tsx`, endpoint and DOM tests; `history-all` and `history-github` screens registered for CI |
| DES-054 | The sidebar lists Participated, Pinned and Recent with counts, Recent newest first with By project, By day and Archived as groupings; each row is its title, then its age and where it started (Slack, GitHub, a schedule, the console), with its status as a compact badge on that same line; red means failure only; the sidebar's edge resizes it | Implemented: `conversationList.ts`, `marks.ts`, `Sidebar.tsx`, `pkg/marks`, `PATCH /api/v1/sessions/{id}/marks`, `waiting` and `last` on thread summaries; Go, web and DOM tests pass; `sidebar-sources`, `sidebar-recents`, `sidebar-row-actions`, `sidebar-projects` and `sidebar-archived` screens pass at 390x844 and 1280x800 |
| DES-055 | A sidebar row previews itself on hover, a long press or keyboard focus, with its status in words, and the wave's preview carries its author's mark | Implemented: `RowPreview.tsx`, `peek.ts`, `TurnRail.tsx`; web, DOM and screens pass (`sidebar-preview` checks the card is centred on its row, `conversation-wave-preview`) at 390x844 and 1280x800 |
| DES-056 | A one-time tip teaches search, dismissed once per person | Evidence: `sidebar-search` checks the replacement Search navigation button; the tip card was removed |
| DES-057 | Home files a new conversation from over its chat bar; a conversation's approval mode is Manual or Auto in the composer's + menu, within policy and audited | Implemented: `ApprovalModePicker.tsx`, `HomePage.tsx`, `pkg/threads/approval.go`, `internal/platform/approval_mode.go`, `PUT /api/v1/sessions/{id}/approval`; Go, DOM and screens pass (`home-project-above`, `composer-approval-mode`). Per-message model and effort were removed (DES-067). In Slack: an approval's menu lets the approval agent decide the thread, set as the person through the same route with `act_as` and said in the thread with the way back; an agent-decided card shows its reason; Ask a Question asks the agent in the thread while the call waits. Go, adapter, renderslack and Slack app tests pass; live Slack not yet checked |
| DES-053 | Notifications sort into the reader's own views: Inbox, Unread, Hidden and Done, with per-reader hide and delete | Implemented; per-reader marks and counters, bulk API with isolation tests, DOM and route tests, phone/desktop captures |
| DES-050 | The Workspace is a pane of tabs beside the conversation: + opens items, tabs close, Expand and Show Two Tabs, tabs in the address, a full-screen sheet on a phone | Implemented: `Workspace.tsx`, `pane.ts`, `Inspector` `expanded`; web, pane and route tests pass; `workspace-pane-split`, `workspace-pane-expanded` and the other Workspace screens pass at 390x844 and 1280x800. Show Two Tabs needs a 42rem pane: docked beside the conversation, whose 36rem floor keeps the header from folding, that is from 1626px wide with the default sidebar (1605px before), and expanded at any desktop width (DES-076) |
| DES-051 | Memories by scope: what a conversation, its session and each message used and wrote, read only | Implemented: `Memories.tsx`, `GET /api/v1/sessions/{id}/memory-use`, `Run.memory`; web, route and Go tests pass; `workspace-memories` screens pass at 390x844 and 1280x800 |
| DES-052 | Conversation files, scratchpads, code editing, change review and artifact publication, in one Workspace panel opened from Conversation Settings beside a compact header | Implemented: `WorkspaceFiles.tsx`, `Workspace.tsx`, `ConversationShell.tsx`, `/api/v1/sessions/{id}/files`, `GET /api/v1/sessions/{id}/sandboxes`; web, route, Go race and confinement suites pass; `conversation-header`, `workspace-*` and `ide-*` screens pass at 390x844 and 1280x800 |
| DES-064 | A connection maps its Slack members or GitHub logins to people, and a GitHub connection can be given its App's private key so the server mints installation tokens | Implemented: `ClientConnect.tsx`, `Clients.tsx`, `pkg/integrations/github/app_token.go`, `seeMapped` in `internal/platform/people.go`; web DOM, `pkg/integrations/github`, `pkg/people` and platform tests pass; live GitHub minting not yet tried |
| DES-065 | Sources shows the data catalog a reader sees: connectors, tables and columns, never data, with Crawl, Publish and Withdraw for the owner | Implemented: `CatalogBrowser` in `SourceCatalog.tsx`, on `GET /api/v1/catalog` and the connector routes; web DOM test passes; screens not yet captured |
| DES-066 | A spend limit says what happens when it is reached, block or ask for approval with a grant cap, and the Directory names a person's projects | Implemented: `Billing.tsx` (`action`, `max_grant`, `max_grant_tokens`), `Directory.tsx` (`projects`, `projects_more`); web typecheck and tests pass; screens not yet captured |
| DES-068 | The agent editor controls the models and reasoning efforts people may choose per message | Removed 2026-11-07: people pick agents, not models; see DES-067 |
| DES-076 | An imported session's document is continued from its row's menu, and the new conversation says where it came from and what it carries | Implemented: `Knowledge.tsx`, `ImportContext` in `ForkConversation.tsx`, `packages/adapter/src/imported.ts`, copy in `continueImport`; adapter and web DOM tests pass; before and after captures at 1280x800 and 390x844, light and dark |

### DES-001: Working integrations

The public-web profile in `examples/public-web/humagen.yaml` grants a native
agent `web_search` and `web_fetch` only. Supporting URLs are model-reported
answer text, not verified citations. The earlier search/open/version check
ran on the Claude Code profile removed with #383; the native profile has not
been run with a live model. See [public-source research](../guides/public-web.md)
for identity, permissions and unsupported browser operations. No console
connection control is implied.

- Build on the existing client, connector, credentials, project-binding, and
  generated API client paths. Keep API calls and identity in surface hosts and
  the platform. Use the existing tenant and permission checks.
- The console must display saved connection state, expose only actions backed
  by a supported API, show in-progress requests and actionable failures, and
  refresh the saved state after a successful mutation. A successful local UI
  update alone is not a successful connection.
- Preserve credential references and secret storage conventions. Never return
  saved credentials to the browser or include secrets in logs or error text.
- Existing GitHub and Slack connector behavior is described in
  [integrations.md](../guides/integrations.md) and [clients.md](clients.md).
  Automatic resource linking, Drive, Notion, live search, and other board
  features require their own implementation evidence before being offered as
  working capabilities.
- Source lifecycle foundation: bounded durable refresh attempts, last-good
  copies, typed failures, stale stop rules and publication access predicates
  are implemented. Native Drive/Notion boundaries, personal reference resolution,
  scoped lifecycle APIs, source dependency views and connection controls are
  implemented. Automated transport tests, memory/Postgres replay, HTTP contract
  tests, source integration DOM states and phone/desktop source-state captures
  pass. Atomic scoped creation, real resource selection, frozen-copy replacement,
  sync settings, current-policy scheduled refresh and confined unsaved rule
  previews are implemented. Live provider accounts, verified connector rule
  application and durable link suggestions remain pending. See [sources](../architecture/sources.md) for supported formats and limits.
- Per-installation event subscriptions and actual registered native actions now
  have versioned saved controls. They tighten current adapter and action-policy
  grants and are rechecked at execution. Slack bridge directions are durable:
  inbound mirrors mapped human messages without waking an agent; outcomes sends
  permitted final outcomes and decisions; two-way supports both. Activity and
  retained source metadata are withheld, and private-context delivery is refused
  by the server. Native-host, contract, confinement and memory/Postgres replay
  tests exercise these paths. Live external delivery remains unverified.
- Acceptance: exercise each newly wired control through its real host/API
  boundary, including a saved success, a visible failure, and denied access.
  Distinguish automated or simulated API checks from a live external-service
  trial. Record which services and actions were actually verified.
- Managed Slack and GitHub delivery now retain message handles, accumulated
  answers and sequence cursors across client rebuilds and replica takeover.
  `TestClientDeliverySurvivesReseatingAndReplicaChanges` passes with the race
  detector on memory and two Postgres pools, using simulated Slack/GitHub APIs.
  It checks full-answer recovery, duplicate events and tenant/client isolation.
  Live external failover remains unverified; an external create followed by a
  crash before the database commit can still duplicate a new message.

### DES-002: No dots between words

- Remove middle-dot or bullet punctuation used solely to separate titles,
  statuses, timestamps, source modes, counts, or other adjacent metadata.
  Use layout gaps and clear labels while retaining readable text order.
- The review screenshot's evidence examples should read as separate spaced
  fields: `Supplier ETA` `live 9:42`, `Launch plan v3` `snapshot Oct 18`, and
  `Retail calendar` `live 9:30`.
- A semantic status indicator beside text, such as the green live-source
  indicator, may remain. This requirement concerns separators between words;
  it does not remove punctuation inside content, dates, or code.
- Acceptance: evidence pills and message metadata have no decorative text
  separators; labels remain understandable at narrow widths and when read by
  assistive technology. This requirement replaces separator examples in older
  boards where they conflict.

### DES-003: Fork on hover or focus

- Working interpretation of the review note "fork/date time hovering": show
  the message-level Fork action when its message is hovered or keyboard focus
  is within the message. Keep the control available on touch devices through
  a visible action or an accessible message menu.
- Use a native button for operations and a link for navigation, with an
  accessible name, visible focus, and adequate target size. Pointer movement
  from the message to the action must not hide
  the action. Do not depend on a tooltip to make the action usable.
- A conversation fork must preserve history through the chosen message as
  read-only context and retain lineage to the original conversation, subject
  to the control-plane spec's access and policy rules. Regenerating a sibling
  answer is a different operation and must not be labelled as a completed fork.
- Acceptance: pointer, keyboard, and touch can find and invoke the action;
  unsupported or denied operations cannot appear successful. A functional fork
  is verified against the saved new conversation and its lineage.

### DES-004: Date and time on hover or focus

- Under the same working interpretation, reveal the message's full date and
  time on hover or keyboard focus without crowding its resting presentation.
  Provide a touch-accessible equivalent.
- Use the recorded message timestamp, not a fabricated or latest-render time.
  Make the date and timezone unambiguous and retain machine-readable time
  semantics. Assistive technology must have access to the same information.
- Acceptance: the displayed detail matches the stored timestamp, works across
  date boundaries, and remains available without a mouse. Showing or hiding
  detail must not make the action target move away from the pointer.

### DES-006: Independent sidebar scrolling

- The console fills the dynamic viewport. Main content scrolls inside its own
  column without moving the sidebar or the document.
- New, Search, section links and sessions scroll together at every height.
  Reaching either boundary leaves the main content in place.
- Keep the sidebar header and account controls visible while its lists scroll,
  including in the phone drawer. On phones, navigation gaps are removed and
  section spacing is reduced without reducing touch targets. The last row
  must scroll fully into view above the account controls.
- Evidence: `App.tsx`, `Sidebar.tsx`, and `styles.css` constrain the shell and
  contain sidebar overscroll. `scripts/screens/sidebar-scroll.ts`, run through
  the `sidebar-scroll` screen fixture, checks real wheel input, long lists,
  fixed header/account geometry and independent content scroll in Chromium at
  phone and desktop widths. Long content is inserted only for the layout test.

### DES-052: Conversation files, scratchpads and the Workspace

- Give conversation files, scratchpads, previews and change review one native
  workbench with direct header access and reloadable selections.
- Share the bounded scratch directory with agent file tools. Require current
  conversation access, explicit saves and content-hash conflict detection.
- Preserve unsaved drafts across drawer changes. Show busy, denied, binary,
  stale and failed operations honestly. Explain scratch retention.
- Support code editing, imported unified patches and contextual review comments
  that prepare the composer. Publish exact saved revisions as immutable
  deliverables, and edit saved text artifacts through a working copy.
- Implementation: `WorkspaceFiles.tsx`, reusable `CodeEditor` and `ChangeReview`,
  and the confined `/api/v1/sessions/{id}/files` API. See
  [conversation-workspace.md](../architecture/conversation-workspace.md#files-scratchpads-and-change-review).
- Evidence: 739 console tests pass, including editor shortcuts, selected-code
  feedback, unsaved draft navigation, immutable copies, active-run refusal,
  conflict recovery and scratch-only sharing consent. Platform race tests cover
  concurrent saves, isolated copyback and publication consent. Client typecheck
  and 21 transport tests pass. `scripts/screens/ide.ts` verifies five real API
  flows: editing/reload, patch comments, scratchpad publication, stale saves and
  inert HTML previews. All 27 light/dark captures pass at 320, 390, 768 and
  1280px widths, with tablet and narrow-phone reflow. Captures are reproducible
  under `.screens-ide/`, `.screens-ide-dark/` and `.screens-ide-focused/`.
  Full platform, HTTP, artifact and thread race suites pass, including the
  required-query confinement sweeps and real-file mutation canaries. Go lint
  reports zero issues; console, renderer, web and client typechecks and the
  production console build pass.

#### Save as Artifact and diffs

- A message (a structured review kept as its JSON), a scratchpad or a file
  saves as a versioned artifact and opens in a Workspace tab. Artifact
  versions and a file's saved and edited state diff side by side on a
  desktop and in one column on a phone, with review findings pinned to
  their lines.
- Evidence: `TestSaveAsArtifactKeepsAnswersMessagesAndScratchpadsAsVersions`,
  `TestAStructuredReviewIsToldFromText`, the HTTP contract,
  `artifact-save.dom.test.tsx`, `review-pins.test.ts`, `code-diff.test.ts`,
  and the `workspace-diff` and `workspace-save-message` screens.

#### Scratchpads

- A conversation has up to 50 named scratchpads, created, renamed, deleted
  and edited in the Workspace, read by its agents as `scratch:<name>`.
- Evidence: `pkg/scratchpads` store tests (versions, names, bounds, tenant
  and conversation isolation, deletion with the conversation), platform and
  HTTP contract and confinement tests, `scratchpads.dom.test.tsx` and the
  `workspace-scratchpads` screens.

#### One Workspace panel

- Files, Context and Activity leave the conversation header for Conversation
  Settings. The header keeps the people facepile, Share and Conversation
  Settings: icon-sized controls, one 4px gap, no side padding, an accessible
  name and a tooltip on each, and Share's label only on a wide conversation.
- Workspace holds the session's items as tabs: Sandboxes (the session sandbox
  and a nested sandbox per agent run), Files and Artifacts. Each section and
  run selection has an address. It is the shared inspector on a desktop and a
  sheet on a phone.
- Evidence: `workspace-hub.dom.test.tsx` (sections, nesting, mounts, files a
  run left, refused copyback, empty and failed states, opening a file, a run
  and an artifact), `workspace.dom.test.tsx` (the menu), `route.test.ts`,
  `pkg/runs/sandbox_test.go` (merge, bounds, write-through, tenant),
  `internal/platform/workspace_files_test.go` (isolated copyback and unisolated
  writes are recorded; another tenant gets 404) and the HTTP contract and
  confinement sweeps. Screens: `conversation-header`, `workspace-menu`,
  `workspace-sandboxes` and `workspace-artifacts`.

| DES-058 | Replay a finished turn with a chosen agent in a saved fork | Implemented; replay unit and DOM tests; `conversation-replay-agent` screen registered for CI |

### DES-064: People maps and GitHub App keys on a connection

- The connection form takes an optional people map, one `login=subject` (or
  Slack `member=subject`) per line or separated by commas. Blank and malformed
  lines are left out, never sent. It is sent as `slack.people` or
  `github.people`, which the server already bounds and validates.
- A connection's card says how many people it maps.
- Saving a GitHub client records each subject it maps in the workspace's people
  with the source `github`, as a Slack client's map already did.
- A GitHub token may be the App's private key PEM (PKCS#1 or PKCS#8). With
  `identity.app_id` and `identity.installation` the server signs an RS256 App
  JWT, exchanges it for an installation token and refreshes it two minutes
  before it expires. Without them the client is refused when it is created.
- Evidence: `settings.dom.test.tsx` (`maps a GitHub client's logins to people
  and counts them`), `TestAppTokenSourceMintsAndRefreshesInstallationTokens`,
  `TestAClientsPeopleAndThePolicysSubjectsAreRecorded`,
  `TestASightingIsValidated`. A live installation has not been tried.

### DES-065: The data catalog in Sources

- With no source selected, Sources shows the catalog of connected systems the
  reader sees (`GET /api/v1/catalog`): each connector with its system, whether it
  is published, how many tables it holds, when it was crawled and its last
  error; and each entry by title or path, opening to its columns.
- Only a connector's owner (`mine`) sees Crawl and Publish or Withdraw.
  Withdraw is `DELETE /api/v1/catalog/connectors/{name}/publish`. A refusal is
  said in words. Nothing renders while the reader sees no connector.
- Evidence: `integrations.dom.test.tsx` (`the data catalog lists what the
  reader sees`). Screens are not yet captured.

### DES-066: Approval limits and a person's projects

- A spend limit's form sets what happens when it is reached: Block, or Ask
  for approval with a positive grant cap for each active spend or token limit, sent as
  `action`, `max_grant` and `max_grant_tokens`. The summary line says it.
  `workspace-setup.dom.test.tsx` checks the draft on both forms and preservation of existing policies.
- The Directory's person row names the projects the server lists for them,
  as references, and how many more there are. A personal project is never
  listed (DES-163).
- Evidence: web typecheck and the console suite. Screens are not yet captured.

### DES-067: Model and effort for one message

Removed 2026-11-07: people pick agents, not models. Each
agent's definition sets its model chain, and nothing overrides it per message.
The picker, `model` and `effort` on posted messages, and `choices` on agent
specs are gone.

## Review and implementation evidence

The approved implementation pass covers supported Slack and GitHub workspace
connection controls through the existing clients API, removal of separator dots
in the boards and touched console metadata, accessible native human-message
timestamps, and Fork hover/focus behavior in the board. Native conversation forking now has a persisted operation, bounded passive history,
source-chain confinement, selected sources applied to real turns, and an explicit
bring-back action that posts without executing tags or tools. Shared message action
wiring remains tracked separately.
Creating a configured client is not evidence that external credentials work or
that a live Slack or GitHub delivery has succeeded.
For GitHub default-agent routing, configure the app's own bot login so native
mentions reach that agent. The form requires the login when a default agent
is supplied; naming an agent explicitly remains a separate routing path.

| Requirement | Implementation and evidence | Remaining work |
| --- | --- | --- |
| DES-001 | `apps/console/src/ClientConnect.tsx`, `Clients.tsx`, and `api.ts` use the existing `POST /api/v1/clients` contract, including `slack.people` and `github.people` maps (DES-064). Settings DOM tests cover Slack values, GitHub references and routing, server refusal, permission gating, secret clearing, and default-deny reach. Reproducible phone/desktop captures cover Slack and GitHub forms, pending requests and server refusal; new copy lives in `packages/components/src/copy.ts`. | Supply installed-app credentials and a reachable signed webhook listener, then observe real replies. Native Slack/GitHub installation backend and offline API tests now pass, with disabled clients and pinned credentials. Live registration, consent and delivery trials remain pending. |
| DES-002 | All 26 board HTML files render in Chromium without separator dots. Main evidence fields wrap without horizontal overflow at 390px. `ConversationShell.tsx`, `Room.tsx`, `Clients.tsx`, and web `AgentMessage.tsx` use gaps or readable phrases. The `Mailbox.tsx` row says "N to decide" as its own label beside the preview (DES-038). | Older untouched console and shared presentation copy needs review as it changes. |
| DES-003 | `boards/ForkConversation.html` and `assets/boards.css` reveal actions on hover/focus, retain touch availability, and navigate to the existing prototype panel. Chromium checked hover, focus, target focus, and stable message dimensions. | A native fork needs a saved conversation operation, lineage, permissions, routes, and isolation tests. The board action is a prototype. |
| DES-004 | Human messages and announcements in `Room.tsx` use recorded timestamps with full local date, time, and timezone on hover, focus, and tap. Room DOM tests cover the recorded instant, accessible description, and dismissal. A Chromium phone regression reproduced tooltip overflow before the fix; phone and desktop captures verify placement through the existing panel-gutter helper. | Carry real recorded timestamps through agent-message presentation. |
| DES-005 | Root `AGENTS.md` links this record and requires keeping it current. | Update evidence with each subsequent implementation. |

Validation for this pass: console production build, workspace typechecks and
JavaScript tests, phone and desktop screen checks, and `git diff --check`. DOM
tests and connection screen fixtures use simulated API responses; the board and
console layout checks use local Chromium. Neither establishes live external delivery.

The screenshot supplied in this review is the source for DES-002. The hover
behavior in DES-003 and DES-004 is an explicit working interpretation of the
review note and can be refined here as the interaction is reviewed.

[ChatGPT](https://chatgpt.com/) and [Claude](https://claude.ai/) may be consulted
as interaction references when accessible. No inspection of those sites is
claimed by this document, and they are not integration providers or a new
dependency of the console.

For each implementation, record the relevant requirement ID, code paths,
automated checks, manual interaction checks, and any remaining external setup.
Mark a requirement verified only when its acceptance evidence is recorded.
Keep [docs/architecture/overview.md](../architecture/overview.md#status) current when a capability
lands. The documentation entry for DES-005 does not imply DES-001 through
DES-004 have been implemented or live-validated.

### Built-in handles and Slack conversation navigation

New agent choices and starter actions use `humagen-analyst`, `humagen-writer`
and `humagen`, the entry agent, which builds agents. `code-reviewer`,
`security-reviewer`, `architect-reviewer` and `qa-reviewer` review in an
ordinary conversation. Every workspace has `humagen` and `approver`; the
writer and the analyst come with the Core package and the reviewers with the
Review package, which a workspace installs from the Store tab under Agents.
The optional Code package provides `humagen-coder`. It reuses the conversation
workspace and isolated shell from DES-052, so a follow-up can continue from
saved working files. An explicit GitHub App action allows a private coding session
to open a draft from its pinned checkout. The requester approves the exact
manifest and destination in the existing conversation approval card.
Evidence: `TestGitHubDraftPublishesOnlyTheApprovedManifest`.
A starter is offered only for an agent the workspace has. Compatibility registry definitions preserve saved
revisions, old schedules and existing grants. The `humagen-builtins` screen
checks all three names at phone and desktop widths.

A Slack answer links to its conversation when the host has configured
`HUMAGEN_PUBLIC_URL`. The link is one arrow (↗, `copy.conversationLink`, held
to text so Slack does not draw an emoji) on no line of its own: it ends the
last line of a finished answer, streamed or posted, after any trailing blank
lines are dropped. It ends the disclaimer instead when the answer ends in
code, a table (with or without edge pipes), a rule, a heading's underline or
a link reference definition, when a task card came after its words, when the
turn failed, stopped or is still working, or when the arrow would push the
answer into another message (past 12,000 characters of markdown). Only a
queued turn, which has no disclaimer yet, shows it as a line. It points to
the run's conversation, including a later run in an existing conversation.
The fallback text never carries it. Slack gives a link no accessible label
of its own, so a screen reader reads the arrow itself; whether Slack keeps a
markdown link title (`[text](url "title")`) is not verified, so none is
sent. Adapter and Slack rendering regressions cover the link.

### DES-007: Agent badge containment

Agent names and status badges wrap as whole items, and badge height follows
its text. Long scope labels truncate within the badge without losing their
accessible text. The `agent-status-badges` browser state makes the analyst the
workspace default and checks both badges in dark mode with enlarged text.
The containment assertion reproduces the reported failure before the fix.

### Library subsystem implementation evidence

- `pkg/audit`, `internal/platform/audit_view.go`: durable pending/succeeded/failed change attempts,
  bounded redacted snapshots, retained legacy adapters and exact-owner personal filtering.
- `pkg/memory`, `internal/httpapi/personal_memory.go`: private personal owner namespace,
  reviewed kind/provenance, expiry at composition, immediate audited forget and persisted use counts.
- `pkg/prefs/personal.go`: persisted briefing, notification delivery policy, midnight/DST quiet
  hours and privacy choices. Native delivery is implemented in `pkg/notifications` and the authenticated console worker, with restart/dedupe, current-reader confinement, hourly digests, quiet hours and projection-only acknowledgements. Email remains unavailable.
- `apps/console/src/Audit.tsx`, `MemoryLibrary.tsx`, `PersonalPreferences.tsx`: standalone views for
  shared navigation integration. Versioned skill draft/test/publish/promotion workflows use real configured agents and the existing pinned runtime, with explicit tool intersections and forced Ask on tests.

### DES-008: Contextual agent and project discovery

Offer Find an Agent or Project inside the new-conversation composer's picker.
Home keeps its message composer and actual updates. Searching matches readable
projects and available agents through the existing bounded API. Choosing a
match updates the current selection, preserving the draft and attached files;
an empty draft receives the search description. Search Enter does not send a
message. Escape returns to the picker before closing it. Existing conversations
keep their fixed project and have no global discovery action.

The composer DOM regressions cover search, selection, attachment preservation,
explicit submission, empty-draft seeding and keyboard focus. The native
`workspace-find-help` and `workspace-find-help-selection` screen states exercise
matching and selection without creating a conversation.


### DES-009: Action vocabulary and inbox recovery

Message actions use the shared 24px-grid icon set, with a reply arrow for Reply
and semantic glyphs beside Fork, Bring Back, skill, memory and Redirect labels.
Footer icons share a 16px size and coarse-pointer targets are at least 44px.
Existing callbacks, action names and keyboard behavior are preserved.

An inbox failure groups its callout, recovery actions and reference using the
shared stack layout. Alert diagnostics that accompany an actionable failure
sit under Technical Details; standalone alert bodies remain visible. Titles,
metadata and About links wrap with separate spacing for each section. Render
regressions cover the failing layout and native `inbox-alert-recovery` states
capture collapsed and expanded diagnostics on phone and desktop.
The native `conversation-feedback-reasons` state captures the turn footer's
Not helpful prompt with its quick reasons (`FEEDBACK_REASONS`), a picked reason
and a comment on phone and desktop, and fails if the prompt leaves the viewport.

On 2026-12-04, the feedback prompt adopted the shared glass surface and
neutral reason pills. Its native dialog keeps focus inside and returns
focus to the rating on Escape. The same glass surface is used by
settings sheets. See [feedback before and after](../assets/ui-refresh/feedback-390-light.png)
and [provider sheet before and after](../assets/ui-refresh/sheet-1280-dark.png).


### DES-010: Top-level notifications

Notifications has one bell navigation entry and a single feed of requests and
updates. There is no Needs You or Updates tab or separate list section. The feed
starts with all messages; one Filter popover combines status (All, Open,
Resolved) and type, with an active-filter count and Reset. Search stays in the
same toolbar. Filtering preserves the selected reading pane and server paging.
Alert Rules is the only companion tab, visible with `alerts:read`, and uses the
existing native rule editor without another Overview/Rules strip.

Both `/notifications` and existing `/inbox` links open the same feed. Message,
alert and kind selections remain addressable. The navigation badge counts
actionable work and always opens Notifications. Machine readers with `runs:read`
use the same feed without human delivery polling. Notification preferences
remain at `/you/notifications`.

The host retains one authenticated delivery reader. Projection acknowledgements
remain separate from resolving the original message and never add duplicate
feed rows. Reader changes clear stale delivery rows; polling and acknowledgement
failures retain recovery. A delivery-status failure leaves the feed usable.
The Workspace/Notifications Storybook stories exercise the real feed, combined
filters, empty/failure states, phone layout and Alert Rules navigation.
Validation: 30 route/navigation checks and 43 focused DOM checks pass. Both
production builds and console/Storybook typechecks pass. The Notifications browser
journey passes 20 light/dark states at 320, 390, 768 and 1440 pixels, including the
combined filter panel, Alert Rules, errors, empty states, message dismissal and a
selected reader retained outside the filtered list. That journey ran against
the Storybook stories, which were removed on October 30, 2026.
The concurrent full console run reports 636/637 passing; its remaining failure is
`the tree at depth 4 indents one level at 390px, and deeper rows say where they sit`
(`ok(indents.length > 0)`) in the other session's project layout work.

### DES-053: Notification views and a reader's own marks

Every notification stays in one list no longer. The page opens on **Inbox**,
what is open for the reader and not hidden by them, read or not, unread rows
with a dot and stronger weight. A segmented control beside it switches to
**Unread**, **Hidden** (the hidden box) and **Done** (resolved or dismissed for
everyone), each with its count; Done is not counted, since no counter keeps
what is settled. The view is in the address (`/notifications?view=hidden`;
the Inbox is left out). Rows carry no state word: the view says it.

Opening a message marks it read. Each row offers Mark Read or Unread, Hide or
Unhide and Delete on hover and keyboard focus, and the reading pane offers the
same. Rows are picked with a checkbox, or `x` on the focused row, and the
toolbar then marks them read or unread, hides, unhides or deletes them; with
nothing picked it offers Mark All Read for the view. Hide and Delete ask no
confirmation: a toast says what moved and offers Undo for eight seconds.

Each mark is the reader's own (`pkg/inbox`: `mark.Hide`, `mark.Deleted`):
nobody else's inbox, views or counts change, and a shared message is never
removed from the record. Delete takes it out of every view of the reader's;
Restore brings it back. A run's open question can be hidden but not deleted.
The sidebar badge is the Unread view's count, announcements included, and what was hidden or deleted leaves
Home's and Slack Home's Needs you and its total, which read the same open
state. API: `view` on `GET /api/v1/inbox`, `POST /api/v1/inbox/marks` (1 to 200
ids), `POST /api/v1/inbox/read-all` (the newest 600), with `inbox` and `hidden`
in the counts. Acceptance: `TestViewsArePerReader`, `TestMarksStayInTheirTenant`,
`TestViewsAreBounded`, `TestCountsAgreeWithAScan` (hides, deletes and restores
among its random steps), `TestInboxMarksArePerReader`,
`notification-views.dom.test.tsx`, the route tests for `view`, and the
`notifications-inbox`, `notifications-hidden` and `notifications-bulk`
captures at phone and desktop width.

### DES-011: Docked conversation workspace

Context, People & Access, Activity, Share and Deliverables use the shared
inspector dock. At 1024px and above the drawer occupies its own flex column,
reflowing the conversation and composer. At smaller widths it is a native modal
edge drawer with contained focus. Closing returns focus and restores the main
column. The header has one left-aligned title, project/channel metadata and a
compact action row. Share owns project placement; People & Access lists and
changes participants and can make a shared conversation private, but does not
offer a second Share. More contains Activity and Deliverables. Control geometry
uses the existing shared icon family. Message actions below a message are
icon-only, with the action's name as their accessible name and hover label.

Dark console surfaces use neutral charcoal planes, IBM Plex Sans for reading and headings, with
IBM Plex Mono for editors and technical text. Agent hues and focus use the existing
accent tokens. The `conversation-drawer-reflow` browser state asserts geometry
and desktop/mobile modality. Existing DES-010 removes the boxed Notifications
disclosure and retains the canonical bell destination.

### DES-012: Indexed workspace search

Search Workspace opens a centered native modal from navigation or Cmd/Ctrl+K.
Filters cover projects, agents, conversations, messages, files and sources.
Results keep native links, contextual excerpts and keyboard navigation. The
field is an ARIA 1.2 combobox (`role="combobox"`, `aria-expanded`,
`aria-autocomplete="list"`, `aria-controls` naming the results) over a
`listbox`. Go To, Actions and the records are each a `group` named by its
heading, and every result is an `option`: a link (or, for an action with no
address, a button) with the option role, out of the tab order, so Enter,
click and opening in a new tab work as before, and no control sits inside an
option. The arrow keys move from the field through the options and back.
While the person types, the first result is shown chosen and Enter opens it,
and the field names it as its active descendant (`aria-activedescendant`,
with `aria-selected` on that option) so a screen reader announces it; Escape
restores the opener. Pending requests clear previous results, and failures
show an explicit error. Search never starts an agent.

`GET /api/discovery?content=true` adds saved human messages and original agent
requests/answers, published file text and authored local source passages. Current
permissions, project placement and private/fork access confine every result.
Message/run search covers the past year. It reads the store's text index of
whole words (a GIN index on Postgres), newest first, at most 4,000 hits per
kind, and checks each hit in full; the modal returns 20 results. File text is capped at 65536 characters at
publication. Older files retain title, description and existing preview lookup
until republished. Source search uses the existing BM25 index, at most 50
readable local sources. Retained external source passages are withheld pending
current-reader file authorization. Private prepared context, reasoning and tool
payloads are excluded. Live providers are not queried on each keystroke. This
does not rewrite previously retained conversation text; its existing access
rules continue to apply.

Indexes derive from authoritative records and rebuild after restart. Go tests
cover indexing, replay, tenant confinement, current file versions and deletion;
platform tests exercise readable and hidden content. Console DOM tests exercise
native result destinations and request failures. The `workspace-search-modal`
browser state checks centering, keyboard traversal and focus return.

### DES-013: Project selection and starter suggestions

The + menu opens the project picker before a session starts. It shows the
current project. Choosing a different project preserves the draft and its files.
An existing conversation keeps its project.

On the first visit, + offers Suggested prompts when a starter agent is available
in the selected project. Choosing a prompt appends its agent and text, closes
the menu and returns focus to the draft. Sending requires a separate action.
The `home-starters` screen checks that each choice fits at phone width.

Validation for DES-011 through DES-013: production build; 15 workspace
typechecks; 593 console tests; complete text-index, thread, run and artifact
store suites with `-race`; focused platform access/projection/replay and HTTP
contract tests; shared Slack validation (79 tests). Dark Chromium captures
passed 18 phone/desktop states and 12 states at 320, 390 and 1280px, including
project switching, all starter suggestions, search focus return and drawer
reflow. Local captures live under `.screens/ui-cleanup` and
`.screens/project-selection` in the cleanup worktree. No live deployment is
claimed. This layer builds on main after PR #91 and retains the merged stack's action,
notification, native-file, source and fork-lock changes.


### DES-014: Hierarchical composer context

Home and existing conversations share the agent picker in `ComposerChoices.tsx`.
The draft owns the mentions. Enter toggles the first search match without sending.
Done returns to the draft. Escape clears a query, backs out one pane, then closes.
The host supplies its eligible agents and discovery permissions.
A fixed agent prompt and a memory question keep their own scope.

The composer opens once. Only nested navigation slides sideways.
Filtering keeps the search field in place within the available viewport.
Reduced motion removes panel travel. Home grows upward as files and lines arrive.
See `composer-menu.dom.test.tsx`, `session-setup.dom.test.tsx` and `room.dom.test.tsx` for interaction checks.

The plus menu has consistent root actions for files, Agents, Projects and
Skills. Each category opens a named pane with Back and predictable keyboard
focus. Agent search and discovery stay in Agents. Project choices include
Personal, Company and readable projects, with the existing project lock for
started conversations. A lone internal General channel does not appear as a
loose control. Real channel choices use full-width selected rows within their
project context.

Skills come from the existing project-scoped completion resolver. Choosing one
prepends its normal skill tag to the current draft, preserving text and files,
and sends nothing. A project change immediately withholds old skill rows and
completion options while the new project loads; refused reads offer no skill.
DOM and native browser states cover root categories, nested choices, keyboard
Back/Escape, draft and file preservation, and explicit message submission.

Validation: 607 console tests passed; all 292 phone/desktop screen captures
passed, plus 15 dark captures at 320, 768 and 1440px. The eight showcase images
were refreshed from the reproducible screen fixtures.

### DES-015: Shared web component foundation

Keep React, Vite and Tailwind. Standard shadcn Radix controls belong in
`packages/renderweb/src/ui`, with one semantic theme and the actual bundled
IBM Plex Sans Variable font for reading and headings. IBM Plex Mono serves
file editors and technical text. Both fonts are self-hosted with their licenses.
Neutral light and charcoal surfaces use red as the default interaction accent,
with real yellow and green presets. Existing purple, blue and teal preferences
remain valid. Gold attention, green success and agent identity colors retain
their separate meanings. Glass and a thin static color streak belong to chrome;
content and popovers keep opaque readable surfaces with restrained bevel/shadow.
Existing button and field helpers share the same variants and sizing.
Wrapped inline code repeats its padding and rounded background for each fragment,
and long tokens stay inside the text column. The `session-inline-code` browser
fixture replays the confirmed message and a long path, checking every fragment.
Web-only resource browsers remain controlled presentation components;
the shared surface-neutral contracts and Slack renderer remain intact.

Acceptance: production builds, workspace typechecks, standard
format/lint checks, dense shared controls, correct loaded font, keyboard focus,
reduced motion and phone/desktop reflow. The Controls and ResourceWorkspace
stories provide a repeatable design review surface.

### DES-016: Skills packages and managed Memory chains

Skills is a folder manager with import, file navigation, preview/source editing,
new immutable drafts and ZIP download. SKILL.md and resource bytes use the native
library revision store and the Humagen SDK's parser/snapshot. Existing testing, publication,
promotion and agent bindings remain. Frontmatter grants no tools; supporting
files are read only from the exact package pinned to a run.

Memory is organized by real authorized owners. Retained entries have file
addresses, projected provenance and native review/correction/forget operations.
Management status reflects actual configuration. Chat opens a private native
conversation draft without putting note text in the URL. Pending and expired
memory remain excluded from automatic context. Searching a scope rail preserves
the current chain and any correction draft. Dirty Skills drafts require Save or
explicit Discard before changing scope.

Acceptance: package bounds, malformed paths, immutable versions, replay, tenant
and personal boundaries, current promotion capabilities, separate failure/empty
states, native folder import/save/download, scoped deep links, draft preservation
and private chat placement. Details and limits: [managed Library](../architecture/managed-library.md).

### DES-017: Consolidated navigation and compact operational screens

Library is one sidebar link with Sources, Skills, Memory and Deliverables tabs.
Agents groups directory, network, assignments and controls. Operations groups
context health, integrations, action policies, schedules, usage and
audit. Notifications combines requests and updates in one feed, with Alert Rules
as its only companion tab and one status/type filter panel.
Native routes remain usable, and permissions control destinations and tabs
through one shared definition. Search and a single status/type Filter popover
replace the long inbox category strip; local search covers loaded updates and states when
older pages need to be loaded.

Action policy uses a readable width, compact labeled rows, descriptions,
inherited/effective values and one aligned save action. Context Health replaces
zero-filled dashboards with one source action when empty; populated views have
aligned filters, a compact status strip and details after selection. Development
fixture disclaimers are kept out of product copy.

When hub tabs head the page, the current page's actions sit at the end of the
tab row, including in the phone bar. The tabs can scroll independently of the
actions. Search, segmented choices, selects and menus used as boxed filters
share a 36px height on desktop and keep at least 44px targets on touch devices. Controls use
the input edge token. Borders with no named color use the divider token, and
informational status uses its own blue in each theme. `layout.dom.test.tsx`
covers action placement in the desktop header and phone bar.

Profile, Notifications, Privacy and workspace administration share compact
`SettingsFormRow` controls. Privacy uses icons and labeled switches with hints,
a direct Memory link and one aligned save action. Audit uses a shared
Radix/react-day-picker calendar with local date/time inputs, host conversion to
ISO timestamps and positive-range validation capped at 31 days. Compact event
rows expand retained details. Resource, Refresh and Export actions carry icons.
Workspace changes and administrator-only break-glass reads share the Audit
destination, and the former Read Audit address opens it. A break-glass read the
reads section lists is left out of the changes list, so it shows once; a read
that section does not list stays among the changes, and the CSV export keeps
every row. Both are boxed `Section`s: a heading's count is hidden at zero, and a
list as long as the server's 100-record cap says so in place of a count. Route
and DOM tests cover the legacy address, the permission-gated read request, the
single listing, the empty headings and the cap.
In a phone's window (narrower than 768px), or in a page column narrower than
26rem (416px), the filters fold behind one Filter control in the changes header,
so the first record is on the first screen. The column rule is what folds a 768
window, whose column beside the sidebar and the settings list is 214px; a 1024
window beside the default 296px sidebar has a 430px column and does not fold,
and a sidebar dragged wide enough to leave less than 26rem folds it. One
Tailwind variant, `filter-row` in `apps/console/src/styles.css`, states the rule
for the fields, Filter and More together. Filter opens the
same fields in place, Apply Filters folds them again and returns focus to
Filter, and Filter counts the filters the list was read with ("Filter, 2").
Refresh and Export CSV are under More there, so the header holds two controls.
Where they do not fold the filter row is unchanged: two columns, and four in a
column of 42rem or more, with Refresh and Export CSV in the header. The lines that say reads fill the
100 records suggest a domain only when none is chosen: with Projects chosen they
say to narrow the date range, since reads are project records. When a Refresh
cannot read the reads again, the reads section says so, counts nothing, and the
changes stop leaving out the reads it listed. DOM tests cover the fold, the
count, focus, More, both lines and the failed refresh; the `audit` state in
`scripts/screens/sessions.ts` captures the page over generated records.
A settings page, yours or the workspace's, is headed by its title alone, with
no line of explanation under it: Profile, Notifications, Appearance, General,
Model providers, Limits, Voice, Access, Deletion queue, Connections, Apps,
People, Usage, Health, Policies and Audit. What such a line said is in the
page's rows and controls. Two lines stay because they are not descriptions of
the page: General and Limits say "Only an admin can change these." to a
reader who cannot change them, and Agent controls says what a pause does to
work that is running. `settings.dom.test.tsx` covers every settings section
and the read-only line; the Directory, Usage, action policy and Apps tests
cover their pages.
Announcements use a compact card, one Open
Announcement action and a labeled eye-with-slash Hide button with a busy guard.

Acceptance: route and permission regressions, existing operational mutations,
phone/desktop navigation, policy and Context Health captures, narrow reflow and
keyboard selection. Automated delivery checks pass; final browser/CI verification for DES-015
through DES-018 remains pending. Current evidence is recorded below.

### DES-018: Motion, visibility and named project metadata

Tabs and segmented controls keep labels still as the selection moves. Arrow keys, Home and End move between enabled choices. Reduced motion removes the slide. Empty lists distinguish a first visit from a filter with no matches. Search offers permitted destinations before the first query. The public demo supports direct links, step navigation and an enlarged view that closes with Escape.

Native drawers and the search modal enter and exit with short Tailwind transitions.
Outgoing content is inert and hidden from assistive technology immediately; its
visual shell survives only long enough to finish leaving. Reopening cancels
pending removal. Desktop drawer width animates while the panel keeps its width,
so the conversation reflows without scaling text. Nested composer panes have
directional reveals and Radix folders expand and collapse. Reduced motion removes
travel and delays. Waiting states remain still.

Project rows show up to two named agent pills and useful nonzero activity.
Descriptions and additional agents expand under Details; long names wrap.
The sidebar starts with + New, followed by Search Work, with appropriate
workspace/operations separators. Home's project control opens a drawer using
its project icon and name, with no dropdown caret.

Acceptance: rapid drawer close/reopen, immediate focus return, nested keyboard
navigation, reduced motion, desktop dock reflow and narrow project metadata.

Conversation pin writes are serialized while the display updates optimistically.
Confirmed saves replay later pending operations; a refused save rolls back only
its own operation. Focus recovery and visibility of the active older
conversation are preserved after unpinning. Focused concurrency and recovery
regressions cover these cases.

### Source access in the current delivery

New Source distinguishes native text, Drive and Notion paths from providers
that need a connector. Configuration saves refresh cadence with project scope.
Live query, collected copy and copy plus live query describe acquisition,
not a broader reader grant. Selected resources constrain fresh provider reads.
Frozen snapshots and external saved variants fail closed rather than query a
broader or newer collection. External retained content and per-file metadata
remain withheld without current-file authorization; provider failures never
fall back to retained external text.

New evidence records native source authority. Network-free reader projections
withhold external, unknown and missing-source citations pending an authorizer.
This does not erase historical conversation text. See [sources.md](../architecture/sources.md)
for that limitation and the separate reviewed-summary publication path. Source
access and final integration checks remain in the active task queue until their
regressions pass.


### DES-019: Readable project work

The overview uses `apps/console/src/ProjectWork.tsx` for the real paged conversation
records. Rows keep agent, title, last activity and explicit state together.
All, In progress, Needs attention and Finished filters describe the loaded
rows only; when an older page exists, that boundary is stated beside the list.
Failure counts are not described as approval counts or outcomes awaiting review.
Metadata uses gaps rather than separator dots. On phones, status moves below
the title and filters wrap. Supporting notes and schedules share a quiet plane.

`ProjectTasks` in `Projects.tsx` owns the API requests. Initial read failures
offer Try Again instead of appearing as an empty project. Pagination failures
retain the current rows and offer See More again. Responses from a previous
scope cannot overwrite the current list. DOM tests cover filtering and native
conversation selection, failure/retry and obsolete-scope responses.

### DES-020: Shared workspace design previews

The Storybook app this requirement used was removed on October 30, 2026. The
evidence below records checks made before then; `make screens` checks the
console itself.

The newer consolidated Library, Agents, Notifications and Operations hubs remain
owned by the shared permission-aware navigation definition. This pass does not
restore the older expanded sidebar. The console and Storybook share the native
navigation item renderer and the same semantic controls and fonts.

The [workspace principles](workspace-principles.md) and
[reference research](design-reference-research.md) record the adopted
direction and public portfolio credits. `Workspace/Project work` in Storybook
renders production `ProjectWork`, navigation, `Page` and `Tabs` components with
isolated fixtures, the shared renderer font entry and console CSS. Its
workbench mounts the console's own `Sidebar` (New, Search Work and Notifications
above the grouped sections, pinned projects and conversations, conversations
grouped by project with agent and people participants), the phone
`DrawerButton`, and the project header with Lead, breadcrumb, More menu and
every project tab. The sidebar's one conversation-list request is answered from
the story fixtures.
Overview, light, phone, empty, loading, read failure, paging failure, filter/open
and navigation stories exercise the design. Story actions are local previews,
not saved workspace mutations.

Integration evidence: all 619 console tests pass on the committed managed-library
base. The active branch's project-work filter, read-retry and stale-scope tests
also pass, as do console and Storybook typechecks, both builds and 20 light/dark
Storybook browser states with the newer shared typography and controls.

Current delivery checks pass: all 15 workspace typechecks; all nine workspace
test tasks, including 647 console, 18 client, 193 Slack, 58 adapter, eight screen
helper and 46 core tests; the full Go suite with `-race`; Go lint with zero
issues; Biome; API lint with five existing ignored findings; and production
and Storybook builds. Earlier focused calendar/preferences and source-access
regressions also pass. All 74 focused native browser captures pass with zero
layout findings across dark phone/desktop and light 320px/desktop. The complete
CI matrix and merge status are tracked in [PR #99](https://github.com/urmzd/humagen/pull/99).
Live provider-account trials and a production deployment are not claimed here.

### DES-021: Conversation participants and independent pins

A conversation's row is its title alone. Who took part shows in the
conversation: its agents in the header (DES-032) and its people as overlapping
faces on Share. A project group is a disclosure; collapsed, it still marks the
conversation that is open.

Project headings and individual conversations each have a pin control. A
project's actions menu also offers Pin Project, including before it has any
recent conversations. Both
appear under Pinned and save independently through personal preferences. The
`pinned_projects` API field holds up to 50 project addresses, most recently pinned
first; the workspace is `~`. New pins require project read access. Existing
unreadable shortcuts stay hidden without blocking changes to other pins. Pin
controls remain visible when pinned, on keyboard focus and on touch pointers.
Save failures restore the previous list and report the failure beside its row.

Evidence: `Sidebar.tsx`, `Projects.tsx`, `preferences.ts`, `pkg/prefs`, the preferences HTTP route
and the regenerated client contract. DOM tests cover participants, pin/unpin,
reopening, concurrent saves and refusal. Store tests cover bounded private lists,
memory restart, older records and write failure. HTTP tests cover unreadable
projects, revoked access and independent conversation pins. The
`sidebar-participants` browser fixture checks save/reload, independent unpinning,
rows that name no participants, and touch targets at 320, 390 and 1280px in dark mode. Its
multi-person roster is a simulated list response; pin persistence uses the native
API. The open drawer uses its own bounds checks rather than page-content gutters.


### DES-022: Conversation lifecycle in the consolidated workspace

Conversation actions offer Pin, Rename, Archive and Delete. Since DES-054 the
sidebar's Archive is the reader's own and is undone from its Archived view;
Delete still queues the conversation for an admin. Existing participant
identity, project pins and keyboard focus are retained when rows move or disappear.
An archive is hidden from conversation lists and becomes eligible for deletion
after 30 days. Delete requests immediate eligibility; neither action removes
messages before admin approval. Settings > Deletion queue offers Restore and
Approve Deletion, with approval disabled until due. The API requires workspace
governance and confines every row and mutation to the current reader.

The server returns at most 100 queued conversations, due ones first, and the
console refreshes the batch after each review. Approval atomically removes stored
messages and search entries, retaining a hidden tombstone. Run journals retain
their existing history; this feature does not erase journal retention.

Evidence: `pkg/threads/archive.go`, `internal/platform/thread_archive.go`, the
archive/deletion HTTP routes, `DeletionQueue.tsx` and sidebar actions. Store
regressions cover restart and tombstones; API regressions cover admin authority,
eligibility, queue bounds and batch refill. DOM regressions cover explicit
approval, disabled early approval, restoration, refusal and the combined menu.

### DES-023: Branding from the spec

- The console's name, tab title, sidebar logo and wordmark, icons, installable
  app manifest, palette and typefaces come from `branding` in the spec
  ([spec.md](spec.md#branding)): the System document's for the
  deployment and what is served before sign-in, and a Platform document's for
  its workspace once its people sign in. Everything left out stays Humagen's.
- The server writes the deployment's branding into the page and manifest it
  serves, and serves replaced icons by the console's own names, so a branded
  deployment needs no rebuild and leaves the checkout clean.
- Colors are checked when the spec is: text at 4.5:1 and the accent at 3:1 on
  their surface in each theme. The accent is the console's default, `workspace`
  in a person's settings, and a person may still pick their own.
- Files are read at start. A missing file, an SVG with a script and an icon
  under an unknown name fail the start.
- The text is the spec's too: the welcome announcement, the suggestions on
  an empty conversation, notification emails and any of the console's own
  text by key (`branding.copy`, keys from `humagenctl config copy-keys`). Humagen's
  own welcome and email text say the product's name in place of Humagen.
- The console reads the workspace's branding before its modules load, so its
  text, tab titles and logo are in place from the first frame and one brand
  never flashes in for another. The product's own inbox messages are shown
  from its name.
- Fonts may be files the server serves (`fonts.files`), the deployment's in
  public like its icons and a workspace's behind sign-in.
- Evidence: `TestBrandingReads`, `TestBrandingRefuses` (`pkg/spec`),
  `TestLoadReadsFilesAndMergesWorkspaces`, `TestLoadRefusesWhatCannotBeServed`
  (`internal/branding`), `TestTheConsoleIsServedBranded`,
  `TestAWorkspaceSeesItsOwnBranding` (`internal/httpapi`),
  `TestBrandingTextReads`, `TestBrandingTextRefuses` (`pkg/spec`),
  `TestTheWelcomeIsTheBrandings`, `TestNotificationEmailsSayTheBrandingsWords`,
  `TestTheProductsOwnSenderIsShownByItsBrandedName`, `TestFontFilesAreServedAndNamedInTheStylesheet`
  (`internal/platform`) and `apps/console/src/branding.test.ts`.

The site and console use IBM Plex and the interface values in
`packages/renderweb/src/foundation.css`. The stylesheet defines type, spacing,
border width and control sizes for the Humagen and O4VE public interfaces.
O4VE keeps a checked-in copy for its static build.

### DES-024: Agent calls read as messages

The console now keeps ordinary calls inside the coordinator turn. Select
the agent to read its message in the shared drawer. Pending decisions,
failed calls and delegations retain the full conversation controls.
See `MessageRefs.tsx`, `ResponseActivity.tsx` and `message-refs.dom.test.tsx`.
The original requirements for the expanded message follow.

- A call from one agent to another (subagent, handoff or delegation, all
  through `pkg/call`) is drawn as a message: the caller's mark, an arrow, the
  callee's mark and the text the callee was given. The callee's answer follows
  as its own message.
- Calls nest under the caller's turn, not flat in the thread. While a call
  works it is open; once it ends it collapses to one line, which opens again on
  click or Enter.
- A call is not drawn as a task row with a work step count.
- Acceptance: a turn with a subagent shows the call as a message with both
  agents' marks and the prompt, the answer under it, and collapses when ended.

### DES-082: A project's page is a chat landing page

Owner request: "keep the project page like a normal chat landing page with
the different steps/items in the top area with the prompt bar in the bottom
so the users can either start by sending a message or by updating their
project settings", with a clean outlook.

- The page has the conversation's shape: a title row at the top (a trail,
  Projects / the project, and the ⋯ menu), one background under it, and the
  composer floating over its bottom through the same `ComposerDock` a
  conversation uses, on `--aui-z-composer`. Whatever scrolls under it clears
  it by `--aui-thread-dock-h`. Under the title row: the project's title and
  its description in one muted line. The composer's placeholder is "New
  session in <project>". Its footer is Home's: the project picker, set to
  this project, and the approval mode at its left. It offers no model or
  effort (DES-067).
- The setup is one row per part: Instructions, Context, Memory, Scheduled and
  External references, each with its mark, its name, a muted line on what it
  holds ("2 corpora", "1 schedule", the instructions' first line) and one
  action at the right (Add, Edit, View) that opens a sheet beside the page.
  A part that holds nothing has no line; its row says Add. Who can see the
  project is one muted line under the rows, with Change. Rows sit on
  hairlines with no box, and the whole row is the action's target.
- What leads depends on whether there is anything to resume. A project with
  no sessions leads with its setup as **Get started**: each row's mark is a
  ring or a check, and the heading says how many are done ("2 of 5 set up").
  A project with sessions leads with **Recents** in the main column, and its
  setup is a summary in a narrow column beside them, with the count only
  while something is not set up. Below 48rem the summary comes first and
  folds under its heading until Show opens it, so Recents stays in view; the
  steps never fold. Recents leads once sessions exist because returning to
  work is what a person comes back for, while the setup is changed rarely.
- A row in Recents is the session's title and, at the right, when it last
  changed. Its state is said in words before the time only when it needs a
  look (Working, Waiting, Failed). Rows carry no marks, chips or origins; the
  sidebar's rows say where a session started (DES-054).
- On a phone the composer stays pinned at the bottom above the home
  indicator and rises with the keyboard, as in a conversation; its footer
  is Home's footer, as on Home's own page.
- The page is not drawn with `Page`'s plain layout: like a conversation, it
  needs a surface of its own under the title row for the composer to float
  over. Its loading and missing states still use `Page`.

### DES-080: One surface, a floating composer, Stop at two levels

- The conversation is one background with no box round it. The composer
  floats over the bottom of it (`Thread` `footer`), and the messages scroll
  underneath through a short fade. The list keeps room at its end for the
  last message to clear the composer however tall it grows: a ResizeObserver
  on the composer writes `--aui-thread-dock-h`, and a reader at the end stays
  there. The dock stops short of the scrollbar. Reached by keyboard, the log
  shows a line along its top, not a ring round the page.
- Layers are named once in `theme.css`, lowest first: `--aui-z-content`,
  `--aui-z-sticky` (busy bar, turn rail, jump control), `--aui-z-composer`,
  `--aui-z-popover` (the @ and / lists, the + menu, preview cards, the usage
  popover), `--aui-z-sheet` (drawers, the usage sheet on a phone) and
  `--aui-z-toast`. Code touched uses these, never a bare number.
- The box is one lean row: + (attach, and the + menu) on the left, the words,
  then the transcription microphone and a circular Send button with an upward
  arrow at the right. Attach, Send, microphone, approval mode and usage share 18px icons
  and 32px targets on desktop or 44px targets on touch. The project
  and image controls under Home's bar have the same icons
  and are as tall, with their words beside them. The row grows upward
  with the words and the buttons stay centred beside them. Where the
  composer is 32rem wide or less, an empty box without focus is one line with
  no dimmed Send (DES-040); once it has focus or words, the words take the
  whole first line and the buttons sit on a line under them: + at the left,
  the microphone and Send at the right. Otherwise both buttons are always
  there: empty, Send is dimmed and the microphone is the action; with words, Send is ready and the
  microphone stays, so a person can switch between talking and typing. While
  it records or dictates, the microphone shows it live and is the stop in the
  same place; the words land in the box to edit before sending, and Send stays
  ready if there are words. Shift+Enter adds a line.
- While anything in the session runs, whoever started it, Send is Stop (a
  square) and the box keeps its placeholder (DES-087). Stop, or Esc in an empty box, stops every run in the
  session and its child sessions (`POST /api/v1/sessions/{id}/stop` with
  `children`) and the reader's background work started from it
  (`POST /api/v1/me/background/{id}/stop`). Enter queues behind what runs;
  Cmd+Enter (Ctrl+Enter) sends now (DES-087, which reversed these two keys).
- Each running item has its own Stop, a square and the word at the top of its
  row, never in a menu or behind hover: the agent (beside its mark, which still
  stops it), a call to another agent (`POST /api/v1/runs/{child}/stop`),
  background work a step started, and a step in flight (which stops its run).
  A stopped item says Stopped in muted text, never Failed.
- Under the box in a conversation, one quiet line, and under it the AI
  notice (DES-085). On the left, in order: the image and repositories
  (`footerStart`, from the session panel), then the Post Only cue when it
  applies. On the right is the usage bar.
  On a phone the left items are icons only, their words hidden but still
  their names. Home has no line under its box since the landing page was
  flattened (#629): + holds the project, repositories and image. The
  + menu holds Approval mode on Home and in a conversation. It also holds
  Who answers in a session (DES-093, DES-096).
- Home's first message opens its conversation, and the bar and its footer
  move down into it as one piece while the conversation's skeletons show:
  Home remembers where they were and draws the same picture, inert, in the
  loading screen's place, sliding with `--aui-dur-page` and
  `--aui-ease-arrive` (`dockArrival.ts`). The footer never disappears, jumps
  or reflows. With reduced motion it arrives in place. The bar shows the fullest of the context and every
  limit that holds the session, and takes a color only near a limit (amber)
  or over one (red); its name says which. It opens This Session (context,
  tokens or spend, runs, the agents that used most, from
  `GET /api/v1/sessions/{id}/usage`), then Limits (each limit's label, scope,
  local reset time and a bar, from `GET /api/v1/usage`), then See All. Loading
  is skeleton bars; no limits says No Limits Set; a reader without billing
  sees the session alone; a failure offers Retry; over a limit says what is
  blocked and until when. Esc, a press outside and Close put it away and
  give focus back to the ring. On a phone it is a sheet.

### DES-025: Stop on the agent's mark

DES-080 replaces the composer rules below (2026-11-20): the composer now has
a Stop for the whole session, and each running item has a Stop in words.

- While an agent works, its mark animates. Hover, keyboard focus or a tap
  shows a stop square in its place. The mark is a button named
  `Stop <agent>`, at least 24px, with visible focus.
- Stopping asks the runtime (`POST /api/v1/runs/{id}/stop`). The mark shows
  stopping until the run ledger records an end; it never claims the run ended
  first. orchestration stops runs attached to it; runs it delegated keep going.
- A run waiting on a person is not working: its mark is still and offers no
  stop by hover. Anything waiting on a person must not animate.
- The composer only sends. While the reply to the last message works, a new
  message queues behind it and waits at the end of the conversation (DES-087). Esc in an
  empty composer stops the agents the last message started.
- Nothing else about the composer changes while agents work: no list of
  threads at work in the box, no Stop button in the bar, no moving border.
  (A working strip, a bar Stop and a border beam had crept back in; they are
  gone. Each answer's mark is where its agent is seen working and stopped.)
- There is no separate Stop Turn button on an answer.
- Acceptance: a working run's mark stops it with the pointer, the keyboard and
  touch; the composer queues a message sent while a reply works and sends it
  when the reply ends.

### DES-026: Activity is every agent run, in time order

- The Activity drawer opens on every agent run in the conversation, oldest
  first, one row each: the agent's mark (stoppable as DES-025), its name, who
  asked it, the last thing it said and when. There is no count line, no
  filter (All, Handoffs, Tool Calls, Decisions) and no Hide Tools.
- A row opens that agent's conversation, replayed as a chat in time order:
  each message it was given and by whom, the exact input a helper was given,
  its answers, its tool steps as one line each that open on click, and its
  calls to other agents as messages that open that agent's conversation.
  Several calls to one agent read as one conversation with a divider for each
  call, scrolled to the call picked.
- A trail at the top names the path (`All runs › lead › researcher`); each
  part opens its level. Each level has an address in `route.ts`.
- One Copy Conversation in the header copies what is on screen as Markdown.
  There is no per-item Copy As.
- Acceptance: from the list, a reader reaches any run's conversation and back
  by the trail, and Copy Conversation copies what is on screen.

### DES-027: Drawer headers align

- A drawer's header has the page header's height and divider, so their lines
  meet. Controls in a drawer header never wrap to a second line; what does not
  fit goes below the line.
- Acceptance: at desktop width with a drawer open, the divider under the page
  title and the divider under the drawer header are at the same height.

### DES-028: Share is People & Access

- The header's Share opens the People & Access panel: who is in the
  conversation, its visibility and its project, with the audience review
  inline. There is no separate Share dialog. The old address
  `/conversations/{id}/share` opens the panel.
- Acceptance: one Share control, one panel; the old link opens it.

### DES-029: Status only when it adds information

- A turn that completed shows no status chip: a still mark and an answer say
  it. Status shows for working (the mark moves), waiting on a person, failed
  and stopped.
- Waiting on a person is one amber everywhere, the warning color (`--aui-warn`),
  never the accent or an agent's hue: the dot beside the agent's name, a step
  line's "waiting for you", a waiting step's mark and its "Waiting for
  approval", a waiting call to another agent, a file waiting for approval, the
  inset edge of an approval, a batch of approvals and a question, the wave's tick,
  and the dashed edge of a message or run that waits (`Stroke`). The sidebar,
  Sessions, Home and a session's Details already used it. An agent's own color
  stays on its mark, its name and its working state; failed stays red. Amber
  text measures 6.03:1 on the page and 5.86:1 on a card in light, and 10.01:1
  and 8.99:1 in dark, against the 4.5:1 that text needs.
- Acceptance: a completed turn has no Done label; the other states still read.
  `timeline.dom.test.tsx` checks the amber in a waiting turn of an agent with
  its own hue, and that a working call keeps that hue; `ui.test.tsx` checks the
  rails and the waiting edge in the stylesheets.

### DES-030: No AI disclaimer in the console

Owner request: drop the "can make mistakes" line, as the Claude app does. The
terms of service carry it, and the console is plainly a place to talk to
agents, so a line under the prompt bar only cost a phone its height.

- Neither Home nor a conversation shows a disclaimer under the prompt bar, and
  an agent's answer in the console does not add one (`disclaimer={false}` on
  `AgentMessage`).
- The Slack app keeps the disclaimer its branding file sets; that is the
  deployment's choice in a shared channel.
- Acceptance: Home and a conversation with answers render no disclaimer.

Superseded by DES-085 on 2026-11-21: the session's composer shows the line
again, so the acceptance above no longer holds. Two things stay: an agent's
answer in the console adds no disclaimer, and the Slack app keeps its own.

### DES-085: The composer says the product is AI

Owner request, 2026-11-21: add "Humagen is AI and can make mistakes." under the
composer, as the Claude app shows it, with a link to the terms where there are
any. This reverses the first point of DES-030.

- An unsent first draft has no notice. After the first posted message or run, the composer shows one line: "{name} is AI and can make mistakes.", where
  {name} is the product's name from the branding (`branding.name`), not the
  copy key `product`, which names the sender of the product's own messages.
  A workspace may reword the sentence with the copy key `dock.aiNotice`.
- It is in the footer row's muted text size. Where the composer has a footer
  row on desktop, the notice shares that row with the context meter when
  the meter is the only control and the row has enough room (DES-087).
  A narrower footer puts the notice on a separate centered line.
- Every composer shows it. No composer has an option to turn it off.
- The console links to no page unless one is named: the terms a person uses a
  deployment under are its operator's. A deployment or a workspace names its page
  in `branding.terms_url`, an `https` address in plain ASCII; the sentence is
  then itself the link, which opens the page in a new tab, underlines on hover
  and focus, and is titled "Terms" (DES-087). Left out, the line has no link.
- The line is 24px high with or without the link. A long name, or a long
  sentence a workspace wrote, wraps at a narrow width and makes it taller.
- The place kept for the composer while a session loads (DES-080) keeps this
  line's height too where the line is a row of its own, so the bar does not
  jump when the composer arrives.
- An agent's answer in the console still adds no disclaimer of its own
  (`disclaimer={false}` on `AgentMessage`), and the Slack app keeps its own.
- Acceptance: Home and a session show the line under the composer at phone and
  desktop width in both themes; with `branding.terms_url` set, the sentence
  links to that address, and an address that is not `https` is refused by the
  spec and never drawn as a link.

### DES-094: The product's mark is the mark of work under way

Owner request, 2026-12-01: "make the humagen logo the orb for thinking, etc..
wherever applicable (where no mascot is present or where the default
exists)". An agent is one call a person makes. When a person names no agent,
the entry agent answers, and that agent is the product itself.

- The entry agent (`branding.entry_agent`, `humagen` unless the spec names
  another) uses Humagen's mark in lists. The coordinator's own answers
  have no avatar or visible name header (DES-171). It holds no prop and is no mascot. Drawn under the name
  people see (the workspace's), it is the same agent.
- Humagen's mark is always the system's own ink: the theme's foreground,
  black on light and white on dark (owner request, 2026-12-01: "lets keep the
  colours black/white (the native colours for our system like whats in the
  humagen logo in motion document; with the different animations) - we should
  have that in our code"). It is never drawn in an agent's color, at rest or
  moving, and never in an outcome's color. A failed or stopped default agent
  keeps a black or white, still mark: what says it failed is beside the mark,
  the row's pill, dot or words. Under 16px no place in the console passes a
  state, so a 12px mark never said it; the status line says it in words
  ("Failed", "Stopped").
- An entry agent whose look picks a character is drawn as that character, as
  any agent is. Reset on its Look tab brings the mark back. Every other agent
  is unchanged from 16px.
- Where the product itself is meant and no mascot is drawn, Humagen's mark
  replaces the orb: the status line and a host avatar's small mark, moving by
  state.
- Every other agent under 16px is the orb in its own color, as before. If
  every agent wore black or white squares there, they would all look alike,
  and all look like the default agent, so the squares belong to the default
  agent alone. The owner has not yet confirmed this reading of the request;
  the gallery's "Under 16px" list shows it. An entry agent that picked a
  character is the orb there too.
- The mark stays as drawn. Only its four squares move, each about its own
  centre:

  | State | Motion |
  | --- | --- |
  | thinking | each square is one degree larger than the one before it, and the largest place goes round clockwise, once in 1.6 s; at 24px and under the range is narrower, so the smallest square stays a square |
  | searching, calling, delegating, composing | the squares hop in turn, with a squash before and after, once in 1.5 s |
  | idle, waiting, done, error, stopped | none |
  | idle, where the hop is asked for | the mark rests, and once in 7 s its squares make one small hop in the same order: half the working hop's height and a lighter squash, over in the first second |

- A mark moves only by a state it is given. A mark given no state is still.
  Only the answer's header, live voice, the status line and a host avatar's
  small mark pass a state, so these are still: agent lists, cards and tables,
  the quick switcher, the sidebar's agent filter, the composer's @ list and
  Who answers menu, speaker and subagent lines, the turn rail, hand-off and
  checkpoint lines, @ tags and references, the session header, Details and
  Activity, the inbox, alerts and usage. A mark under 16px is still unless a
  state is passed.
- The idle hop (owner request, 2026-12-01: "idle should actually periodically
  move, just like a little jump from all of them in order") is not a mark's
  default. The place that draws the mark asks for it (`hop` on `AgentMark`,
  `AgentInitials` and `AgentOrb`, `motion` on `BrandMark`), and only the
  product's own mark takes it: a mascot and a workspace's logo do not.
  It is allowed in exactly these places, where the default agent's mark is
  the subject, and a test names them:
  - Home's headline mark.
  - The default agent's own pages: its home (`AgentHomeTab`), its settings
    (`AgentSettings`) and its Look tab (`AgentLookEditor`).
  - The gallery's Idle column (`/gallery.html`), so the state can be seen.

  It is not allowed anywhere else: not in a list, a menu, a transcript, a
  session's header or panels, the inbox, or any mark under 16px in the
  console.
- This is an exception to "Anything waiting on a person must not animate",
  made by the owner. Home waits on a person, and its headline mark hops.
  Nothing else that waits on a person moves. A mark in the `waiting` state,
  or one that has ended, never hops, even where the hop is asked for. Reduced
  motion stops the hop too.
- Home's headline mark is the default agent at rest. It keeps the brand's own
  ink (black or white, not an agent's color) and its 36px. At rest it hops.
  From Send until the conversation opens it thinks, whichever agent the
  person named, because work is then under way. If the send fails it goes
  back to rest. Naming an agent in the composer does not change it. Opening
  the conversation is never delayed to show it.
- A mark that waits on a person has no animation. Under reduced motion the
  mark is still in every state.
- A workspace with a logo of its own (`branding.logo`) never shows Humagen's
  squares. Its entry agent is drawn as that logo, always still, in the dark
  theme's variant when it has one, and the orb is drawn as before where no
  mascot is. Home's headline is that logo, with no hop and no thinking. A
  slide or document preview's mark is drawn through `BrandMark` too.
- One component owns the motion: `HumagenMark` takes a `motion`, and its
  keyframes are written once, in `theme.css`.
- Acceptance: `entry-mark.dom.test.tsx` passes; in the gallery
  (`/gallery.html`, and `?brand=own` for a workspace with its own logo) and
  the transcript gallery (`?scene=thinking`, `?scene=running`), light and
  dark, at 1280 and 390 wide, the mark reads at 12px, is black on light and
  white on dark in every state, and moves as the table says; a waiting or ended mark runs no animation, and no mark runs one under
  reduced motion. An agent list and a transcript run no animation of
  Humagen's mark at rest; Home runs four (its headline's squares).

### DES-095: Never a blank page, and one title card

Owner request, 2026-12-02: "can we please have the splash page as things
load - our animated page", and the same day: make every sign-in and sign-out
surface look professional throughout, one family on one centre line.

- From the first paint, before any script has run, Humagen's mark plays its
  landing alone and then stands still, at the title card's size and where a
  title card's mark stands (`CARD_MARK`, `CARD_LIFT` in `boot.ts`). It is
  markup and a stylesheet the build writes into `index.html`
  (`bootPage.ts`); the console's content security policy allows no inline
  script. The page follows the device's theme until the console reads the
  person's own. The mark stays over the console's loading frame and goes in
  160 ms on every screen the console can end on: the console, a title card,
  the platform not reachable, or a page whose code could not be read. The
  console never waits for it.
- Superseded in part on 2026-12-03 by the owner's call of 2026-12-02 (the
  friendly intro, below): the unreachable card and the card for a sign-in
  that did not finish continue from the landing's last frame with the still
  mark, in the same place. The no-role card and the card after Sign Out play
  the whole act once.
- Every page in place of the console is one `TitleCard`: no role yet
  (Splash), signed out, a sign-in that did not finish, and the platform not
  reachable. The mark, the name and one line stand on the page's centre line
  at one size and spacing, the line keeps room for two lines so the mark
  never moves, and what to do is at its foot in one control style.
- The friendly intro (owner, 2026-12-02, restoring #642): on the no-role
  card (Splash) and the signed-out card, Humagen's mark arrives once with
  `MarkIntro`'s whole act. The cubes keep their eyes, fly in, look at each
  other and go round clockwise, turn so the blank face lands, and flatten
  into the mark as the shadows fade. No optical flare. The mark stays black
  and white. On 2026-12-03 the owner asked for the name to fly in and land
  with the mark, with less space between them. The owner rejected the
  panels behind the name. When the last cube lands, the mark lifts and the
  name approaches its plane and comes into focus. The line appears once
  they settle. Nothing moves after that,
  and nothing at all under reduced motion: the mark stands still. The way
  out or in (Sign Out, Sign In) is at the foot from the first frame, below
  anywhere the cubes fly, so nobody waits for the act. The act and the
  reveal are in `TitleIntro.tsx`, read on demand (`pages.ts`), so the shell
  carries none of it. The account menu and Sign Out start reading it
  (`preloadSignOutIntro`). Sign-out draws the card as soon as logout
  settles, and the card stays still if the intro has yet to load or could
  not be read. A sign-in that did not finish says why at once on the
  still card. The unreachable card, a logo of the workspace's own and a mark
  that cannot be drawn stay still.
- On 2026-12-10 the owner asked for a better sign-in page ("does this look
  like a good signin page?"). What to do (Sign In, Sign Out, Try Again) moved
  from the foot to right under the line, one group with the mark and the
  name. It stays outside the card the intro moves, so it is still and
  clickable from the first frame, and it stands above that card, whose
  unseen name and line pass over it during the act. The signed-out card
  lost its line, "You’re not signed in.": Sign In says it. A card with no
  line keeps the line's room under what to do, so the mark stands where it
  does on every card. `CARD_LIFT` counts what to do (1.5rem and a 2.25rem
  button), so the first paint's mark still lands where the card's stands.
  The mark and the name keep their size: the friendly intro is built on it.
  The button still says Sign In, not the provider: the page is not told
  which provider signs people in.
- On 2026-12-03 the owner asked to remove the account name from the splash.
  The no-role card explains how to get access and offers Sign Out. When
  there is no session, the card offers Sign In (until 2026-12-10 it also
  said “You’re not signed in.”). Sign In opens the identity provider and keeps the requested page as the return
  destination.
- A deployment with a logo of its own never shows Humagen's mark: the server
  hides the first paint's mark as it serves the page, and names the logo at
  the addresses that serve it to anyone (`/branding/logo`), so a card drawn
  before sign-in shows that logo, still. On every card a logo fills the
  mark's place, centred and in its own proportions: an SVG at the mark's
  size, a raster no larger than its pixels, each logo (light and dark) by
  its own type. A workspace's own logo is behind
  sign-in: signed out of such a workspace on a deployment without one, and
  whenever a logo cannot be read (the platform not reachable), its place is
  kept empty. Humagen's mark is never drawn in its stead.
- A sign-in that does not finish, or a person Tailscale or IAP did not
  vouch for, sends a browser to the console's root with `?signin=` and the
  reason, never back to the page it came from (which might send it to
  sign-in again), and the card says why with Sign In, instead of a
  page of plain text or another sign-in that would end the same way. A
  caller that is not a browser still reads the reason in plain text.
- Google's own sign-in page, under IAP sign-in, is Google's and outside this.

### DES-090: A mark that feels alive and says what it is doing

Owner request, 2026-11-21: make the agents' mascots feel alive, "not often so
it's distracting", show what an agent is doing with a small prop, "a little
microscope when investigating", and "on hover it starts; off hover, let it
complete the cycle".

- A mark under 32px that is idle, done, failed or stopped holds still, but
  every 12 to 25 seconds it moves for 1.2 to 2 seconds: a blink, a glance or
  a small turn of the head, never a hop. The first wait is set by the
  agent's name, so a list of agents does not move in unison.
- A mark that waits on a person never moves of its own accord. Under reduced
  motion no mark moves of its own accord. A mark off screen schedules
  nothing, and a mark that goes clears its timers.
- Under the pointer a mark moves at once. When the pointer leaves, or the
  agent stops working, it does not freeze: it keeps moving for 1.4 seconds,
  so its hop lands and it eases back to rest, then until its eyes are open
  (read from its canvas, for at most 1.2 seconds more), and then holds
  still. A glance ends on open eyes the same way. A pointer that comes back
  meanwhile keeps it moving.
- From 24px a mark holds a prop at its top right, clear of the face, at
  about 40% of its size, in the muted text color:

  | State | Prop | Motion |
  | --- | --- | --- |
  | searching | a microscope | the tube moves a little, as if focusing |
  | thinking | two dots rising to a cloud | the dots rise and fade in turn |
  | calling | a wrench | turns a few degrees each way |
  | composing | a pencil | a small writing stroke |
  | delegating | two overlapping bubbles | the back bubble fades in and out |
  | waiting | an hourglass | none |

- A mascot never carries the orb (owner request, 2026-11-21: "remove the
  orbs if the mascots exist"), in the drawn bot or in its initials ring.
  Under 24px a working mascot shows its work by its own hop alone. The orb
  stays where no mascot is drawn: an `AgentMark` under 16px, a host's avatar
  picture and the status line.
  Since DES-094 the status line and a host avatar's small mark are Humagen's
  own mark, and so is the entry agent's under 16px. Every other agent's mark
  under 16px is still the orb.
- A prop fades in and out in 150 ms, and its loop stops under reduced
  motion.
- The bot's shape, color and look do not change: only its motion and the
  prop do.
- Acceptance: `agent-props.dom.test.tsx` passes; in the gallery at 2x, light
  and dark, each prop reads at 24px and 32px and covers no face.

The props are drawn as the objects themselves, in their own colors and
shading: a lab microscope (base, lamp, stage with a slide, arm, a tube that
eases down to focus, a turning knob), a cloud with three dots that come in
turn, a steel wrench that turns, a yellow pencil that writes a line, a grey
message and a blue answer that types, and a wooden hourglass that holds
still. A thought or a message floats above the head; a thing the bot uses
stands at its side. `/mascot-gallery.html` on the dev server shows every
state at 28, 48 and 96px, with `?theme=light` for the light theme.

### DES-091: One component vocabulary, one layout rule

Owner request, 2026-11-21: "use the best interfaces for those specific
things as references and then consolidate them so our UI, components and
items have consistent behaviour across", after shadcn/ui
(https://ui.shadcn.com) was named as the reference. The console takes its
parts from shadcn/ui, styled with the console's own tokens, and puts each
kind of thing in one kind of part:

| A thing | Is drawn with | Not with |
|---|---|---|
| Something a person compares and acts on (a package, a source, a connection, an automation) | a row: `Item` in an `ItemGroup`, with its media, title, description and one control | a card in a grid |
| Records compared by column | `Table` | rows of cards |
| Something browsed by its picture (an artifact, a file) | `Card` | a row |
| Nothing here yet | `Empty`, with the one action inside it | a heading and a button apart |
| A form | `FieldSet`, `Field`, with its label and hint | a loose label over an input |
| An action and the choices that go with it | a split button: `ButtonGroup` and `DropdownMenu` (`SplitButton`) | a second row of buttons |
| A hub's areas (Agents, Skills, Knowledge, Store) | one row of `Tabs` | |
| An item's sections | a list beside its content (`Page` `sections`); one menu on a phone | a second row of tabs |
| Where a page sits | its path on the title line: "Knowledge / HR policies" | a back link over a small title |
| A status | a `Badge`, or the control itself once it is the person's ("Connected") | a pill beside a button that says the same |

- A page has at most one row of tabs. A page under a hub's tabs puts its own
  sections in a side list.
- A row ends with one control. Before a thing is the person's, the control
  is the verb that makes it theirs (Install, Connect, Enable). Once it is,
  the control is its state (Installed, Connected), which opens it to manage,
  and the arrow beside it holds the rest (Review Tools, Replace, Remove,
  with Remove last, after a rule, in the failure color).
- A drawer has one job and no row of tabs of its own. What a session did,
  read and linked is in the conversation, where each step and each
  reference opens; no drawer repeats it. The People drawer lists people and
  invites them; agents come from the project.
- Something new is made with what it needs in the same form: a knowledge
  base with its sources.

Not yet: the Files drawer still opens files as chips with their own close
buttons; Alerts, Monitor and the Memory library keep their own row of tabs
(each is the page's only row); `Pill` and `Tag` are not yet `Badge`, and
some pages still draw buttons and boxes by hand.

People drawer: a search field ("Search by name or @handle") reads the
workspace directory as the person types and lists matches with their mark,
name and handle; a press adds one, and someone already in shows Added. The
people in the conversation follow under "In this conversation · N", each
with their mark, Owner or a Remove icon. Invite adds a handle as typed.

Sidebar sessions: Recent has no count beside its name. A session's status
is one small dot where the unread dot sits, never a boxed icon: amber when
it needs you, red when it failed, a soft pulse while it works, grey
otherwise. The reason is the dot's title and is read out with the row.


### Platform agents and workspace assignments

Workspace Settings lists the installed platform agents by role and the model
or profile each uses. Each row opens the existing model editor. The
automation assignments for session naming, memory and alert triage can use
platform agents or agents created in the workspace. The selectors show the
two groups. [Settings comparison](../assets/ui-refresh/workspace-platform-agents.png).

### DES-093: Who coordinates

Owner request, 2026-12-04: put the workspace default in Workbench. One
coordinator gathers context, chooses which specialists to call and returns
the combined result. A specialist keeps its own thread inside the session.
This replaces the composer routing picker and the workspace join controls.

- Explicit agent mentions keep their direct path. The workspace coordinator
  owns the default path for untagged work.
- The coordinator calls specialists through the existing agent tool. The call
  stays subject to its normal permission, approval and budget checks.
- Each specialist has one stable thread per parent session. A second active
  call to that specialist is refused until the first call ends. Other
  specialists may work concurrently.
- Workbench shows the default and links to the specialist threads. An
  explicit session handoff is available there to the people who could
  already make it, and not in a specialist's own thread or to someone who
  may only read.
- Hand Off is an underlined text action on its own line directly under the
  coordinator's hint, 44px tall on touch (DES-040). Its keyboard focus ring,
  like Hand Back's, Retry's and every text action's, stands clear of its
  letters and underline without moving them (`textRing` in `ui.tsx`). It opens the shared
  `Menu` in its `pane` form, not a `Popover`: below 1024px the inspector is
  a modal dialog and a popover's portal would be inert under it. The menu is
  as wide as the section, measured against the pane's scroller so it opens
  without moving the sections below it, and on touch it opens on the list,
  not the filter, so no keyboard covers it.
- The menu lists the agents that can coordinate, each with its mark, its
  display name and one line (why it is offered, else its description, else
  its handle). "In this session" comes first, the previous coordinator then
  the session's specialists; then the workspace default under its source;
  then "Other agents" by name. The previous coordinator, and Hand Back's
  agent, are the server's `coordinator.previous`: the agent the newest
  handoff came from, read from the whole transcript, never from the turns
  the console holds, which for a long session or a page read around a
  linked message may not reach back to that handoff, or may hold an older
  one. Without it the menu tags no previous coordinator and no Hand Back is
  offered, so neither ever names a wrong agent. The current coordinator, a named answerer and
  platform roles (Approver, Housekeeper, Skill Runner) are left out: by
  their job on an older server, by built-in name on a current one, unless
  the workspace made an agent of that name first. On a current server only
  the handoff leaves them out; the other agent pickers offer them (RFC 0021,
  DES-156). The server refuses a platform role too, and fails
  closed: an agent whose revisions it cannot read is not handed the
  session. Past eight agents a filter
  matches name or handle as a combobox; Escape there clears it and nothing
  else. A pick sends nothing.
- A pick asks in place, "Hand to <name>?", with what changes and Hand Off
  (primary) and Keep It. This is a deliberate exception to `Confirm`'s rule
  that an act that can be undone acts at once: the owner kept the question
  (2026-12-17) because a handoff changes who answers every untagged message
  that follows and the list is long. Escape or Keep It drops the question
  and returns focus to Hand Off.
- While it sends, Hand Off reads Handing Off… and stays focused but
  `aria-disabled`, and a polite status says only that. On success the
  status says Handed to <name>., focus returns to Hand Off, and Hand Back
  offers the agent the server says it was handed from (`coordinator.previous`
  on the session it answers with), until the next
  handoff: a Hand Back that went through is not offered to undo itself. A
  success whose session another agent coordinates, because someone else's
  handoff landed after it, says who coordinates now and offers no Hand
  Back. A failure the server may still have applied is re-read before it is
  reported: if the session moved to the agent asked for, it counts as done;
  if not, an alert says who still coordinates, or, when someone else moved
  it meanwhile, who coordinates now, and Hand Off tries again. A refusal
  (400, 403) is reported with the server's reason and no retry; focus moves
  to Keep It. Hand Back fails the same way: an alert it describes, with focus
  kept on Hand Back to try again, or, refused, Hand Back goes and focus
  moves to Hand Off.
- Where the handoff stands (the question, a request on its way, a failure,
  the outcome and Hand Back) is the room's, not the Details tab's: someone
  who moves to Changes while it is sent, or after, finds it as it is when
  they come back, and a request answered while they were away still lands.
- While the agents load, Hand Off is `aria-disabled`, so it can hold focus.
  Agents that could not be read show a line and Retry; focus goes from Retry
  to Hand Off while they are read again, and back to Retry if they still
  cannot be.
  See `who-answers.dom.test.tsx` (with the room's own: no Hand Off in a
  child session, a read-only archive, or for someone who may only read, a
  handoff kept across a change of tab, and the previous coordinator the
  server records whatever turns were read),
  `TestASessionsPreviousCoordinatorHoldsOnEveryPage`,
  `menu.dom.test.tsx`, `crew.dom.test.tsx`,
  `TestASessionIsNeverHandedToAPlatformRole` and
  `TestPlatformRoleFailsClosedOnARevisionItCannotRead`. The
  `session-handoff` screen checks the order, no platform role, 44px targets,
  that a pick sends nothing, Escape and Keep It, a held send (aria-disabled,
  focus kept), a failure with its alert, and a retry that goes through and is
  handed back, then captures the question. `session-handoff-failed` captures
  the failure at rest: the question, its alert and Hand Off focused as the
  retry. The sending state is checked there and not captured: it lasts only
  while a request is held, and the canonical suite captures no held request
  (a screen has no step to release one before the next).
- Existing audit entries and API settings still read. A saved automatic
  mode in a session owned by the coordinator uses the coordinator.

### DES-092: Repositories of a GitHub app

Owner request, 2026-11-22: mentions start work and automatic review is off by
default; a Repositories view for a GitHub app lists the installed repositories,
and each opens its settings, kept to what the platform can enforce with one
control per job.

- The path names the app (`GitHub / Repositories`, `GitHub / acme/site`), so
  two GitHub apps are told apart, and both pages share the settings column's
  left edge.
- The list is a `DataTable`: the repository (with Custom when it has settings),
  its automatic review, the agent that answers there and whether other surfaces
  may read it. The last two hide on a phone. A search field appears past eight
  repositories. Loading is `SkeletonRows`; the empty state is a title and Check
  Again.
- The form has one control per setting: a select for automatic review (the
  app's default named first, then Off, When opened, On each push, When opened
  and on each push), a select for the agent, a text box for instructions, a
  switch per read, and a switch for reads from other surfaces. Save sends the
  version read; a conflict asks to reload. Use App Defaults removes the
  settings.
- Someone without `clients:write` sees the settings with the controls disabled.
- Repository guidance has separate switches for reading instructions and
  offering skills. Both default to Off when the app has no guidance policy.
  Follow App Guidance clears only the guidance override. Evidence: the
  repository settings DOM test and [desktop](../assets/repo-guidance/after-light-1280x800.png)
  and [phone](../assets/repo-guidance/after-dark-390x844.png) captures using a
  local GitHub fixture. Both themes were checked at both sizes.
- Preview Guidance opens the saved policy's default-branch commit and file
  metadata. The preview is available to readers of repository settings.
  The [desktop](../assets/repo-guidance-preview/open-light-1280x800.png) and
  [phone](../assets/repo-guidance-preview/open-dark-390x844.png) captures use
  a local GitHub fixture. Both themes and sizes were checked. The phone
  captures also show [loading](../assets/repo-guidance-preview/loading-dark-390x844.png),
  [empty](../assets/repo-guidance-preview/empty-dark-390x844.png), and
  [failure](../assets/repo-guidance-preview/failure-dark-390x844.png).
- Import into Library creates a draft in a project where the person can
  edit skills. The [phone capture](../assets/repository-skill-import/choose-dark-390x844.png)
  shows the project choice. [View Draft](../assets/repository-skill-import/draft-dark-390x844.png)
  opens the new revision. The API checks the previewed commit and package
  hash and refuses an existing name in the destination library.

Completed Slack answers with recorded repository instructions link to the
session from one context line. GitHub answers and review summaries carry a
footnote with the same names and pinned revision. GitHub limits the footnote
to the destination repository. Outcome bridges omit the context line.
The integration tests cover a streamed Slack answer and native GitHub
review recovery. See the local [phone](../assets/repository-guidance-attribution/after-phone.png)
and [desktop](../assets/repository-guidance-attribution/after-desktop.png)
previews of the rendered output.

### DES-089: No Side Chat

Owner request, 2026-11-21: "remove the side chat". A chat nested in the
session's panel put one conversation inside another. If a second line of
questions becomes a feature of its own, it is a thread or a new session that
refers to the first, not a tab.

- The workbench has no Side Chat tab, the header's More Views has no Side
  Chat row, and Command ; (Control ;) opens nothing.
- An old address that names it (`?bench=sidechat`) opens Details.
- A person who wants a second conversation starts a new session and pastes
  the first one's link, or uses Fork on a message.
- More Views lists Artifacts and, when present, Background Tasks.
  The folded header adds Files, Changes, Terminal and Browser in that order.
  Search, Progress and Side Chat have no entries here.

### DES-088: Automations, and background work in its session

Owner request, 2026-11-21: rename Scheduled to Automations and improve its
icon, since an automation can have triggers other than a clock; and show
background tasks per session, "since each session carries it as needed", not
in one global list beside the automations.

- The sidebar entry and the page are named Automations. The mark is a
  lightning bolt. The address is `/automations`; `/scheduled` and
  `/scheduled/background` open it.
- An automation is work an agent starts without being asked. What starts it
  is its trigger. A schedule is the one trigger there is today, shown on each
  card with a calendar mark. The page's button is New Automation.
- The page has no tabs. Background work is not listed on it.
- A session's Details has a Background section when the session carries
  background work: the watches, goals and tasks asked for in it or running in
  it, still running first. A row shows what it is, its kind, agent and
  progress, and its state. A running row has Stop. Expand a row to see the
  agents on its latest run, their assignments, run states and recorded errors.
- More Views offers Background Tasks only for sessions with background work.
  The action opens that session's Details.
- A session's own source still reads "Scheduled" where a schedule started it:
  that names the trigger, not the page.
- Acceptance: the sidebar links Automations to `/automations`; the page shows
  schedules and no tablist; a session that asked for a watch lists it under
  Background in its Details with Stop, and another session does not.

The Automations page shows a skeleton until schedules load. With no automation
yet it is its title and one action, Start a Weekly Brief, while the server
offers the reader's brief (DES-157). A schedule has one
switch for its enabled state, with a status pill for readers. Run Now stays a
separate action. Empty Upcoming and Recent runs sections stay hidden.
`Automations.tsx` and `Schedules.tsx` implement these states. The UI pass
captures the list, loading, empty, enabled, paused and failed updates at 1440
and 390 in both themes.

### DES-087: A flat composer: one footer line, and waiting messages in the conversation

Owner request, 2026-11-21: put "Humagen is AI" in the middle of the row with
the permissions, make the sentence itself the link to the terms, and show
messages that wait in the chat, greyed, where each can be sent now, so the
box is only its placeholder. This changes where DES-085 puts the line and
which key DES-080 gives to Send now.

- The row under the box is one line of three groups: on the left where the
  session runs and its approval mode, in the middle the AI notice, on the
  right the usage bar. The bar warns about the fullest context or limit. It names no agent and no model (owner request,
  2026-11-21): a session is not one agent's, each answer names who gave it,
  and an agent's model is the agent's own.
- A message's actions are always shown, on every message, at 28px with a
  14px mark for a mouse and a 44px target for a finger. Nothing about them
  changes on hover. Only a message's time shows on hover, at the far end of
  its row (the left end under a person's message, which sits on the right),
  so nothing between two actions comes or goes.
- No message has a Reply action (owner request, 2026-11-21): the composer
  is the one place to answer. The notice is centered on
  the row, whatever the widths of the two sides.
- The row measures the composer, not the window. Narrower than 44rem (a
  session beside an open panel), desktop keeps the notice on the meter
  row down to 23rem when the meter is the only control. The row keeps a
  gap between the notice and meter. A narrower pane puts the notice
  on a separate centered line. On phones, the notice is in the plus menu
  and context usage is available in Details.
  [Desktop before and after in light and dark](../assets/composer-decisions/notice-context-alignment.webp).
- With `branding.terms_url` set, the sentence is the link. No word is added
  for it.
- A message sent while a turn of the reader's runs waits at the end of the
  conversation, where it will be sent: the person's own message, right
  aligned, greyed, in a dashed outline, with "Queued", Send now, Edit and
  Remove under it. More than one has Clear queue under the last. A queue held
  after a failure or a Stop says why there, with Resume.
- The box says nothing about keys while agents work: its placeholder does not
  change, and no strip of waiting messages is in it. A composer with no
  conversation beside it (Home, an agent's page) keeps the
  strip in the box.
- While a turn of the reader's runs, Enter queues the message behind it and
  Cmd+Enter (Ctrl+Enter) sends it now, which stops the work in flight. With
  none running, Enter sends at once, also past messages a failure or a Stop
  left held. Send now on a waiting message does what Cmd+Enter does.
- Not kept in the conversation: the Auto-send switch and reordering by drag
  or arrow keys. The strip still has both.
- Acceptance: with a turn running, two messages sent with Enter show greyed
  at the end of the conversation in the order sent and the box shows its
  placeholder; when the turn ends the first one is sent and leaves the queue;
  Send now on one stops the turn and sends it next.

### DES-031: Checkpoints, not agent lines

- A person's message has no line under it naming the agent: the answer below
  names it.
- When an agent joined for a reason of its own (a router's pick, a match), a
  checkpoint says why between the message and the answer: a rule, a small
  route icon, the agent's mark and the reason. Nothing else is drawn for a
  plain answer.
- An answer that came from the conversation's selection has no "Routed to
  <agent>" line (owner request, 2026-11-21): the answer names its agent, so
  the line said it twice.
- Acceptance: a direct answer and an answer the selection routed have no line
  under the message; an agent that joined for a reason has one checkpoint
  with its mark and the reason.

### DES-032: Who took part, by name

- The conversation header shows the first three agents that took part, each
  by mark and name, then `+N` for the rest. It does not say a count such as
  "1 agent took part". Every name is in the group's label and on hover.
- Acceptance: one agent shows its mark and name; five show three and `+2`.

### DES-033: Thinking and steps inline

- A turn reads in the order it happened: words, thinking, steps and calls to
  other agents, each where it began in the answer (`Task.at`, `Thought.at`).
  Steps recorded before they had a place follow the answer.
- A run of steps is one quiet line with an icon that says what they did
  ("Read plan.md", "Searched the web, read files"). Open, each step shows the
  input it was given and the output it returned. A step waiting on a person
  keeps its group open; a failed one is counted in the line (DES-048).
- A finished turn keeps its steps where they happened (DES-086). No line
  folds the whole turn.
- Acceptance: a turn that read, wrote, then answered shows the read and the
  write between the words they came between, each with its input and output.

### DES-034: How long a turn worked

Superseded by DES-086 on 2026-11-21 for the console. What stays:

- `turn.completed` carries `durationMs`. The time runs from the run's
  acceptance to its completion on the stream, or from the run record's
  creation to its last change when the stream is gone.
- Slack's plan card still ends as "Worked for 32s" (`planDone`).

### DES-086: A turn is its own activity

Owner request, 2026-11-21: "Worked for 32s" says nothing the timestamps do
not, the work should read in the order it happened, each called agent should
own its thread in the turn, and a control under the answer that opens the
same activity again makes no sense.

- A turn reads top to bottom in time order: its words, its runs of steps and
  the agents it called, each where it happened.
- An agent is shown by a proper name (owner request, 2026-11-21): its
  look's display name, else the workspace's name for its entry agent, else
  its handle written as a name ("security-reviewer" is "Security
  Reviewer"). A handle is still what a person types to tag an agent. Its
  mark is drawn from the name it is known by, so a shown name never changes
  its face.
- A turn that brought in other agents reads as a conversation between them,
  as people's messages read in a group chat (owner request, 2026-11-21): no
  agent's part is folded, set in or summed up.
- What an agent asked another is that agent's own words in the conversation:
  the agent it turned to, tagged, then the whole of what it gave it. A long
  ask shows four lines and opens to the rest. Nothing an agent was told is
  hidden behind a title.
- Each called agent answers as a message of its own, at full size and as wide
  as its caller's: its mark in its own color, its name, then its whole
  stream, drawn with the parts any answer is drawn with (`turnOfCall`): its
  thinking, its words, each step with what it was given and returned.
- An agent's message has its own actions: Copy, and Helpful or Not helpful,
  which rate that agent's run (`/api/v1/runs/{id}/feedback`) apart from the
  answer that called it. It has no Regenerate: it answered its caller.
- When an agent speaks again after others have, its mark and name are said
  again before its words, so every word has its speaker. An agent that a
  called agent called is one more participant, drawn the same way.
- An agent's thinking is shown where it thought, when the model returned
  any. None is made up for a run that recorded none.
- Agents asked next to each other are asked first, all of them, then each
  answers, in the order they were asked, also when they ran at the same
  time. No label counts them, no chevron folds them and
  no line says how long a call took; Details has the durations.
- While an agent works its mark moves and stops it, as an answer's does. One
  that failed, was denied or was stopped says so beside its task. A question
  that waits on a person keeps its controls under the agent's message. Steps
  the reader may not see are counted, not shown.
- No line sums how long the turn took, and nothing under the answer opens its
  activity a second time. The message says when; each step and each call says
  how long it took. Under the answer are its references and its actions only.
- Details still shows a response's activity, reached from search and from the
  session panel, with how long it worked: "Worked 14s · 2 agents · 3 tools".
- Acceptance: a run that called `researcher` and `writer` together shows the
  caller's two asks, each tagged, then a message from each agent with its
  stream and its own Helpful and Not helpful, then the caller named again
  before its last words, no "Worked" text and no button
  under the answer besides the message's actions.

The [composer comparison](../assets/ui-refresh/composer-1280-dark.png) shows
the context limit indicator at 86% using the same fixture before and after.

### DES-035: Initials and mention profiles

- An agent's mark at 16px or more is a small bot in its color, its shape
  drawn from its name. A working agent's bot hops, and from 24px the orb on
  its corner moves with what it is doing. Where there is no canvas the mark is
  its initials on its color: two words give two letters, one word adds A for
  agent ("LA" for lead).
- A mention of an agent is a link to its profile. Hover or focus shows a card
  with its initials, name, model or model policy and description.
- An agent that names an agent as `@name` in its own answer is linked the
  same way, by the agent's shown name, while the answer is still arriving. A
  name that is no agent's, and an `@` inside code, a link, an address, a
  scoped package or a file name, stay as written.
- Acceptance: `@lead` in a message links to lead, and hovering it shows lead's
  description and policy. In an agent's answer, `@humagen-writer` reads
  `@Humagen Writer` and links to it, and `@humagen/core` stays text.

### DES-036: The composer holds the pick; the first message goes first

- The composer has one + menu. Attach Files and Agents come first in new
  and existing conversations. A new conversation also offers Project,
  Repositories and Image. Each choice opens in the same scrollable menu.
  Manual and Auto remain visible beside the input on New.

- A project picked from the plus menu shows inside the prompt bar, not under
  it, so the bar keeps its height. Nothing is below it. An agent
  picked there is a mention in the box (DES-041).
- Suggested prompts open inside + on demand. Selecting a prompt appends its agent and text to the draft.
- A new conversation's first message posts before anything queued behind it.
  If it fails, its words return to the composer and nothing queued is sent.
- Images, documents, media, archives and other files travel as bounded uploads,
  with original bytes and names retained through queue editing, waiting and retry.
  A failed first send restores its files beside its text. MIME types are sniffed
  on the server; metadata never grants a model a modality it cannot read.
- Posted messages retain a file reference for each upload, for the author and
  other readers, after reloading the conversation. A file without a name uses
  its alternative text or media type. Readers can download a retained file
  from its reference or the text preview. A reference without stored bytes
  shows why the file is unavailable.
- Acceptance: a failed first message leaves its text and files in the composer
  and an empty queue. Evidence: `attachments.test.ts`, queue regression tests,
  `TestUploadedImageReachesModelAndLaterHistory`, and the phone/desktop
  `composer-attachments` screen. Live model and connected browser acceptance are
  tracked separately in the session audit ledger.
- Retained upload references are checked for both message authors and other
  readers in `room.dom.test.tsx`, and from actual session API records by the
  `session-uploads` browser state at phone and desktop widths in both themes.

### DES-037: Health

- The Health tab (`/monitor/health`, behind `alerts:read`) is a status page: a banner for
  the whole deployment, then each model provider and dependency by group, with
  its status, latency, a bar per recent check and its uptime.
- With no model provider enabled, the workspace reads as down.
- **Model providers** in Workspace settings lists configured providers above
  the providers that need setup. Its primary **Add OpenAI-Compatible Server**
  action sits in the header and opens the same sheet as preset setup and
  editing.
- A workspace-managed provider stays in the configured list when switched
  off. Its settings and key are kept. Off providers are unavailable to new
  turns and excluded from Health checks. A provider in use by an explicit
  agent model chain or model policy stays on and the row says what uses it.
  Deployment-managed providers show their source without an editable switch.
  Removing a provider is a separate action in the row's menu. It asks again
  in place on the row, saying that it also deletes the stored key, with focus
  on Keep It; a refusal is said on the row.
- The page asks again every 30 seconds; the server reuses a report for 30
  seconds.
- Acceptance: with Anthropic, OpenAI and Gemini keys set, each reads
  operational; with none, the banner says the deployment is down.

### DES-038: Ready to read, quiet at rest

- Notifications on a wide screen shows the first message in the reading pane
  instead of an empty one (`Mailbox` `previewFirst`, set only by the
  Notifications page). A preview is not a read: `ActionId.read` is sent only
  when a row is picked or deep linked. Narrow screens keep the list until a
  row is picked.
- A row that asks for more than one decision says "N to decide" as its own
  label, with a gap and no dot before the preview (DES-002).
- A screen filters one way. Context Health keeps its count-bearing status
  pills, labelled as one group, and drops the dropdown that repeated them.
  Agents puts its state filter and search on one row, and the header holds
  only actions: Review Drafts is the filter's Drafts option.
- Message action rows (`MessageActionRow`) rest at 40% opacity on a fine
  pointer and come up when their message (`group/message` on `Room.tsx`
  `MessageView` and web `AgentMessage`) is hovered or holds focus. Touch,
  keyboard focus and a pressed control keep the row at full strength. Only
  opacity changes, so the thread never shifts. This is the reveal DES-003
  needs; the Fork action itself is still pending there.
- Home's Needs you box opens Notifications and says so (Open Notifications,
  copy key `home.openInbox` kept). Its urgency word keeps coming first, in
  words, with the same tint as the Notifications list.
- Acceptance: `/notifications` at 1280px shows a message without a click and
  sends no read; Context Health has no `Filter Sources` select; `home.test.tsx`
  checks the tinted urgency word before the time.

### DES-039: Smooth screen changes and a glass frame

Owner feedback: moving between pages made "big jumps without loading". The
content blanked or snapped when a route changed and its data loaded, and the
sidebar looked like a separate block beside the page.

Found before the change (desktop 1280px, dev server, `make dev`):

- Opening a conversation replaced the whole screen with three bars and no
  header or composer (`Chat.tsx` reading branch), then snapped the header,
  messages and composer in: layout shift 0.04 on every open.
- Home said "An agent needs to be configured" until the agents were read
  (`hasAgents={agents.length > 0}`), then swapped in the composer, the
  suggestions, the welcome banner and the Home boxes one by one around a
  vertically centered column: 0.09 to 0.11 on load.
- The session read drew a centered "Loading" on a blank page before the
  console appeared all at once (`App.tsx`).
- Every route change was an instant swap with nothing to bridge it, and
  `SkeletonRows` showed on the first frame, so a fast read flashed a skeleton.
- An agent opened before the agents were read showed the title Agents, then
  the agent's name.

Rules:

- A change of screen (`screenOf` in `route.ts`: a page and the one thing it
  is about) runs through `swap` in `transition.ts`. The current screen stays
  on view while the next one's reads are in flight, up to `HOLD_MS` (320ms),
  then the content area cross-fades and rises into place with the View
  Transitions API. Only the content area (`humagen-content`) and the page's
  title (`humagen-title`) are pictured, so only the content moves. A tab, a
  filter or anything written with `replace` changes in place, and the address
  changes in the same step as the screen. Without view transitions the swap
  is instant.
- The hold is for the next screen's reads, and only where it can bridge them
  (revised 2026-12-01). A read already in flight when the screen changes, a
  poll or a list being reloaded, is another screen's and holds nothing: a
  screen that starts no read shows after one quiet moment. Where a read takes
  half the hold or more, as on a slow connection, a screen's reads outlast
  the hold and it is only a delay, so the hold is dropped (`holdFor`): the
  next screen shows after a moment with its skeleton, which still waits its
  own `--aui-skeleton-delay`.
- A press during the fade is taken (revised 2026-12-01). An element pictured
  by a view transition takes no press until the transition ends, so the page
  itself and the sidebar are not pictured (`:root` has no transition name):
  they stay the live page under the pictures, which let a press through.
  The sidebar shows its new selection at once in place of a cross-fade.
- Reads are counted where they are made (`call` in `api.ts`, `mail.ts`,
  `storage.ts`). The first screen is drawn hidden until they land, up to
  `FIRST_HOLD_MS`, then fades in once; the session read draws the empty
  frame, not a blank page.
- A skeleton has the shape of what it stands for and is shown only after
  `--aui-skeleton-delay` (150ms), with its space held from the first frame.
  A conversation being read draws its header with the title the sidebar
  knows, message-shaped rows and the composer's height
  (`--humagen-composer-h`). Home holds the composer until the agents are read.
  Home's boxes keep their still "Loading" text: they wait on a person.
- On a tablet or desktop the sidebar sits on the app frame
  (`--humagen-plane`) and the page is one opaque panel inset in it, edged
  with a hairline (`--aui-stroke`); a docked Inspector is a panel on the same
  frame, with its header level with the page's (DES-027).
- Glass (`aui-chrome`: translucent surface, blur and saturation, a sheen and
  a soft shadow) is limited to chrome: the sidebar, sticky tabs, the
  sidebar's sticky Conversations header, the search modal and the Inspector
  (`aui-glass`). Menus and popovers keep the opaque surface DES-015 requires,
  with a hairline edge and shadow. Without `backdrop-filter`, or with
  `prefers-reduced-transparency`, glass is solid.
- The durations, rise, skeleton delay, hairline and glass tokens are in
  `packages/renderweb/src/theme.css`, shared with the product site. Reduced
  motion turns the transition into a short fade with no travel. Nothing that
  waits on a person animates.

Evidence: navigation through Home, a conversation, Library, Agents and
Projects, recorded with Playwright, with layout shift summed from
`PerformanceObserver`:

| Case | Before | After |
|------|--------|-------|
| Navigation, no added latency | CLS 0.08; 2 blank frames | CLS 0; 0 blank frames |
| Navigation, 300ms per read | CLS 0.10; 38 blank frames | CLS 0.006; 0 blank frames |
| Load `/`, no added latency | 0.106 | 0 |
| Load `/`, 300ms per read | 0.090 | 0 |
| Load a conversation | 0.04 | 0 |

The remaining 0.006 at 300ms per read is the Agents roster's state chip,
which arrives after two sequential reads, past the hold. `cd apps/console &&
pnpm test` and `make screens` pass.

Evidence for the 2026-12-01 revision: six changes of screen (Sessions, a
conversation, Home, Agents, Projects) in Chrome at 1280px, on a workspace of
360 sessions and 4,000 runs, timed from `startViewTransition` to its `ready`
(the next screen's first frame) and to `finished`:

| Case | Before | After |
|------|--------|-------|
| Held, 250ms added to each read | 337 to 371ms on all six | 57 to 110ms |
| Fade finished, 250ms added to each read | 593 to 652ms | 315 to 406ms |
| Held, no added latency, a screen with no read of its own (Home) | 87ms | 81ms |
| Held, no added latency, a screen whose reads outlast the hold (Agents) | 356ms | 360ms |
| Layout shift, no added latency | 0 on four, 0.023 on two | 0 on five, 0.023 on one |
| A press on the sidebar 60ms into the fade | lost | taken |

With no added latency the hold is as it was: fast reads keep it. The shift
of 0.023 is opening a conversation, in both. A frame
from the middle of the fade, slowed to four seconds, is the same in the
content area before and after on a desktop and a phone, light and dark; the
sidebar shows its new selection at once where it cross-faded.
`apps/console/src/transition.test.ts` holds that a change of screen waits on the
reads it starts and not on one already in flight, that a read its own read
starts is waited for too, and that the hold is kept where reads are fast and
dropped where they outlast it.

Revised 2026-12-02: a session's page loads first and whole. Production, on a
link of about 550ms a round trip, showed the thread after 7 seconds, behind
about 25 reads at once, and the answer of an agent the answer called pushed
into the middle of it seconds later.

- The first screen's reads start with the page's entry (`early.ts`), before
  the console's code: who the reader is, and on `/messages/<id>` the session,
  then the journal and trace of its last three finished answers. The first
  call for the same path takes the read in flight; leaving the first screen
  drops the rest.
- The page names the shell's scripts for the browser to fetch beside the
  entry (`shellPreloads` in `swPolicy.ts`), and the entry reads them
  together.
- A conversation's first screen waits, up to `JOURNAL_WAIT_MS`, for its last
  answers' journals and traces (`runTurns.ts`), and an answer whose trace is
  on hand draws it in its first frame (`useResponse`, `ResponseSource.now`).
- The workspace's lists are read on the pages that show them
  (`shellLists.ts`), not on every page. A view that opens reads with
  `opening` in `api.ts`, sharing the same read in flight or arrived in the
  last few seconds; a write forgets the reads of its collection.
- An answer shows the time it ended (`answeredAt`), not the time of the
  message it answers.
- The service worker registers once the first screen's reads are done, and
  its install takes a built asset from the HTTP cache (`precacheMode`).

Evidence: the session page at 1280x800 and 390x844, light and dark, behind a
local HTTP/2 link adding 550ms to each request and sharing 10 Mbit/s
(`ReadSession` on memory state), timed with a MutationObserver from the
navigation:

| Case | Before | After |
|------|--------|-------|
| Cold load, thread on screen | 4.5 to 4.6s | 2.8 to 3.0s |
| Cold load, called agent's answer on screen | 5.1 to 5.2s | with the thread |
| Warm reload, thread on screen | 2.4s | 1.8 to 1.9s |
| Warm reload, called agent's answer on screen | 3.0s | with the thread |
| Layout shift, desktop / phone | 0.037 / 0.11 | 0.0001 / 0.0009 |
| API requests, duplicates | 50 to 51, 21 duplicates | 33 to 34, none |


### DES-040: A phone, and an installed app

On phones the empty composer starts on one line. Focusing the field gives
the draft its own row until it is empty and blurred. The browser session
check in `scripts/screens/sessions.ts` measures both states.
The conversation scrolls behind a floating jump button and fade. Showing
the button keeps the viewport and composer height stable. On phones, context usage is in Details and occupies no footer space.
The breakdown includes remaining tokens for a known window. Covered by
`composer-overlay.dom.test.tsx` and `session-context-panel.dom.test.tsx`.

Owner request: the console should work well on a phone and behave like an
installed app.

Found before the change (Playwright, Chromium phone emulation with touch, the
`make screens` fixtures at 320x568, 375x667, 390x844, 430x932 and 844x390):

- 1,257 controls were under 44 by 44px at 390px: the drawer button (36px),
  the composer's +, Dictate and Send, every tab strip (36px), starters,
  message actions and list links (24px). The screens checked only 24px.
- Every field drew 13 or 14px text, so Safari zooms the page when one takes
  focus.
- The phone drawer (`Sidebar.tsx`) had no Escape, did not take focus or
  return it, and left the page under it reachable by Tab. Opening it saved
  "open" (`App.tsx` `toggle`), so the next launch on a phone opened with the
  drawer over the page (`sidebarState.ts`).
- The viewport did not resize for the on-screen keyboard: on iOS the
  composer sat under the keyboard. Nothing kept clear of the home indicator
  or of a notch on a phone held sideways.
- The Inspector on a phone was a 24rem panel from the right, 6px short of
  the screen's width at 390px.
- At 320px a starter wider than the screen could not be scrolled into view:
  the row snapped back to its first item (`Scroller.tsx`), and its smooth
  scroll ignored reduced motion.
- There was no service worker: no offline screen, nothing to install beyond
  the manifest, and the page and the manifest were served without a cache
  rule, so a browser could keep an old page after a deploy.

Rules:

- On a touch screen (`pointer: coarse`) every control is at least 44 by 44px
  (WCAG 2.5.5). A small control keeps its look and gets an invisible margin
  (`::after` in `styles.css`, in the base layer so a control's own `::after`
  wins); where a scrolling or clipping parent would cut the margin (tab
  strips, starters, truncated links) the control is drawn 44px tall. Fields
  have 16px text and are at least 44px tall. `scripts/screens/checks.ts`
  measures the margin too and fails a phone screen on a target under 44px or
  field text under 16px.
- The phone drawer is modal: it takes focus, the page under it is `inert`,
  Escape or a swipe toward the left edge closes it, and focus returns to the
  drawer button. A phone always starts with it closed; only a wide window
  remembers the sidebar's state.
- The console is as tall as what shows of the window. `index.html` sets
  `interactive-widget=resizes-content` for Chrome; for Safari, `viewport.ts`
  writes the height the keyboard covers to `--humagen-keyboard` and the root
  subtracts it, so the composer stays above the keyboard.
- Chrome that meets an edge keeps clear of the safe areas: the drawer, the
  drawer button, the page's foot, the Inspector sheet, the update prompt,
  and the frame on a phone held sideways.
- On a phone the Inspector is a sheet from the bottom, as tall as its
  contents up to the top safe area, and scrolls inside itself.
- The installed app: `sw.ts` (built to `/sw.js` by `vite.config.ts`)
  precaches the build's scripts and styles and an offline screen made from
  the copy table. A page is always fetched from the network; offline, the
  offline screen answers instead. `/api`, `/auth`, `/branding`,
  `/connectors` and `/healthz` are never touched. The server sends the page,
  `/sw.js` and the manifest with `Cache-Control: no-cache`.
- A new version installs and waits. "A new version is ready" (`UpdatePrompt`)
  offers Reload and Later; only Reload activates it and reloads. It waits on
  a person, so it does not animate. The console checks for a version hourly
  and when it is shown again.
- The manifest has an `id`, a scope, shortcuts and install screenshots taken
  from the console; a branded deployment's manifest drops the screenshots.
  The status bar follows the theme the person picked (`standalone.ts`). The
  page never rubber-bands or pulls to refresh.

Evidence: `cd apps/console && pnpm test` covers the worker's rules
(`swPolicy.ts`), registration and the update flow (`pwa.ts`), the keyboard
inset, the status bar, the offline screen, the drawer (Escape, focus, inert,
swipe) and the prompt; `go test ./internal/httpapi ./internal/branding` covers
the cache headers and the branded manifest. `make screens` passes at
390x844 and 1280x800, and with `SCREENS_VIEWPORTS=320x568,375x667,430x932,844x390`.
Offline: the production build served by `humagenctl serve`, loaded once, then
the network cut: a reload shows the offline screen, and Try Again with the
network back loads the console.

Needs a real device: Safari's keyboard (the visual viewport inset), Add to
Home Screen on iOS, the standalone status bar, and the install prompt on
Android.

### DES-041: Agents are mentioned, not chips

- The plus menu, a starter suggestion, Find Help's choice and an agent link
  (`?agent=`) write `@name ` into the box, at the cursor or at the start of
  an empty draft, as `@` completion writes it. Nothing about agents shows in
  the row under the box: only where the conversation is filed.
- The draft is the one place a message's agents are kept. The plus menu
  checks the agents the draft mentions; deleting a mention's words takes the
  agent off, and picking a mentioned agent again takes its mention out.
- A message is sent as its text. Its mentions route it by the platform's tag
  rule: every agent it tags answers, with no per-message cap. Budgets,
  admission and room limits still bound what the runs spend. Agent tags are
  resolved in one bounded read of the tenant's agents, so they hold no
  place and only the text's length bounds them; people, experts, roles and
  skills, which each need a lookup, hold at most 10 places
  (`threads.MaxMentions`). There is no Each Decides or All of Them toggle in the composer.
- An untagged follow-up runs nothing. A thread's saved `agents` and `mode`
  from before keep routing its untagged messages; the console no longer
  changes them.
- In the box a mention is the plain `@name` text the completion writes; in a
  posted message it renders as `MentionLink` with the agent's hue (DES-035).
- Acceptance: picking two agents from the plus menu leaves `@helper @lead `
  in the box and no chip or routing control; sending it posts the text alone,
  and each mentioned agent answers.

Evidence: `cd apps/console && pnpm test` (`tags.test.ts` for the helpers;
`chat.dom.test.tsx` and `room.dom.test.tsx` for each entry point, removal by
editing the words, and the posted body); `go test -race ./pkg/threads
./internal/platform ./internal/httpapi`
(`TestEveryAgentAMessageTagsAnswers`,
`TestEveryAgentAConsoleMessageTagsAnswers`,
`TestABudgetStillRefusesTagsPastItsLimit`); `make screens` with
`chat-mentions` (was `chat-chips`), `channel-plus`, `chat-plus`,
`home-project-picker` and `workspace-find-help-selection`.

### DES-042: A phone, closer to a native app

Owner request: improve the console on a phone, after a screenshot of the
installed app on an iPhone showed an empty strip under the composer.

Found before the change (the `make screens` fixtures at 390x844):

- Installed on an iPhone with the status bar drawn over the page, Safari
  sizes `100dvh` short by the status bar's height, so the console ended that
  far above the bottom of the screen.
- The drawer button took a row of its own at the top of every page: 48px
  holding one 44px button, above a conversation's own header.
- Home put the chat bar in the upper middle of the screen, out of a thumb's
  reach, with the bottom half empty before the first message.

Rules:

- Installed on iOS, `viewport.ts` writes the screen's height to
  `--humagen-app-height`, which the console, the drawer and the Inspector
  sheet are sized from. While the keyboard is up it hands back to `100dvh`,
  which the keyboard's height is measured against.
- The phone shell owns a navigation bar outside the scroll pane. The drawer
  button shares that bar with conversation headers and workspace tabs.
  Pages with their own title put that title in the scroll pane.
- Home docks the chat bar against the bottom of the visible app. The greeting
  and updates can scroll above it.
- The composer's add menu opens as a bottom sheet on phones. The sheet stops
  at the keyboard or the home indicator and scrolls if its choices need room.

Before the navigation bar, the drawer button covered the first Sessions
filter after scrolling. The composer menu could also extend behind the
software keyboard. The screen harness rejects overlaps between the drawer
button and page controls.

Evidence: `cd apps/console && pnpm test` covers the installed-app height and the
handover to the keyboard (`pwa.test.ts`). `make screens` passes with
`SCREENS_VIEWPORTS=390x844,320x568,844x390`.

Needs a real device: the installed app's height on an iPhone.

Found on a device afterwards: the installed app still showed a blank strip
under the composer, the status bar's 59pt, with the disclaimer's second line
cut off. `#root` took the screen's height, but `html` and `body` stayed
`height: 100%` with `overflow: hidden`, so they kept Safari's short viewport
and clipped the console. All three now take `--humagen-app-height`
(`styles.css`). Checked in Chromium at 430x873 with the height set to 932px:
`html`, `body` and `#root` each measure 932, where before `body` stopped at 873.

### DES-043: The brand's glow

Owner request: the colored streak along the top had rough ends at the
rounded corners; carry it round, and into the chat bar, so the system reads
as glowing.

Found before the change: the streak was a 1px background line along the
sidebar's top only. It stopped where the page's rounded panel began and did
not follow any corner.

Rules:

- Wider than a phone, the page's border is the streak: the brand's red,
  yellow and green along the top, bending with the 0.75rem corners and fading
  into the neutral rule down the sides. The phone drawer, square at the top,
  keeps its flat streak.
- The chat bar has a 1px ring in the brand's sweep (red, yellow, green, the
  accent) and a soft halo under it: quiet at rest, brighter while the person
  writes. While a reply is in flight the sweep turns round the bar, by
  transform only; reduced motion stills it. Nothing waiting on a person moves.

### DES-044: The conversation's wave, and the keyboard

Owner request: a sound-wave strip down the left of a conversation, with
previews of what was said, to scan through it on the web and on a phone; and
the keyboard's open and close fixed on a phone.

Found before the change: `TurnRail` in `@humagen/web` drew such a rail, but
no conversation passed it any turns, it was hidden on a phone, and each tick
was an 8px button. After the keyboard closed, Safari could leave the page
panned up, with a strip of nothing under the console, and the message list
did not keep the latest message in view as the keyboard shrank it.

Rules:

- On wide screens the left locator shows a stack of horizontal bars,
  one per turn, wider for longer turns. The current turn is emphasized.
  Below 48rem the locator is hidden and leaves the edge free for swipes.
- A person's own message is one flat fill, with no edge and no bevel (owner
  request, 2026-11-21), so only its words catch the eye.
- It is one vertical slider. Hover previews a turn: a person's own words, an
  answer's first line. Press, or on a touch screen press and drag, to scrub
  through the conversation; arrows, Home and End step through it.
- Whenever the keyboard opens or closes, the page's pan is undone, and the
  height is checked again once focus settles. The list keeps the latest
  message in view as it shrinks. While the keyboard is up the chat bar sits
  right on it.

### DES-045: A phone that reads like a native chat app

Owner request: carry out the design follow-ups (quiet message actions, a
one-line chat bar, a one-line header, Chat and Work, a swipe for the drawer),
put the wave at the far left, clear of the messages, and open the installed
app on Chat.

Rules:

- Message actions: the latest message in a thread keeps its row. An earlier
  one shows its row while hovered, focused or tapped (a tap focuses the
  message), or while one of its actions is pressed. On a phone an earlier row
  takes no room until then; with a mouse it keeps its room.
- The wave sits at the conversation pane's far left: the message list spans
  the pane and its messages read in a centered column (`Thread`'s `column`).
  On a phone the rail stays in the 16px gutter at the screen's edge.
- On a phone the chat bar is one line: +, the project picker as its folder,
  the field and Dictate or Send. Agents are @mentions in the field
  (DES-041). A conversation's fixed project is in its header's menu.
- On a phone a conversation's header is one line: its title and its Share
  and menu controls. Its project, who is in it and Context are in the menu.
- On a phone Home's top center has Chat and Work, on glass beside the drawer
  button: Chat is the new conversation, Work the person's Notifications,
  with how many wait on them.
- On a phone a swipe from within 24px of the left edge, at least 56px right
  and more sideways than up or down, opens the drawer. A touch on the wave
  waits to see which way it goes: down scrubs, a tap jumps, sideways is left
  to the swipe.
- The installed app opens on `/`, the new conversation. Notifications stays
  a shortcut.

### DES-046: A structured review reads as a card

Owner request: an agent's `humagen.github.review.v1` answer showed in the
console as raw JSON, and its evidence links were bare URLs. Only the GitHub
sink turned it into Markdown.

Rules:

- An answer that is a valid report (the GitHub formatter's checks) is a card:
  the pull request and the reviewed commit, the summary, counts per severity
  computed by the client, findings grouped as errors, warnings and info, each
  with its suggestion, evidence and follow-up, then notes and related links.
  Anything else, including a report that does not parse once the run ends,
  is the text it was.
- While a review streams, the card shows its summary once it has arrived and
  holds still. Slack holds the JSON back and posts the card at the end.
- **Ask Follow-up** puts `@<agent> <prompt>` in the composer through the
  mention seed the composer already takes, and sends nothing. Where the reader
  may not ask the agent, and on Slack, the prompt is shown as words.
- **Copy as Markdown** copies the layout the GitHub sink posts, computed in
  the client, since the API does not expose the formatter's output. The answer's
  Copy as menu does the same for a review.
- Evidence pinned to lines at a full commit SHA reads as `path:a-b` and opens
  those lines in place with context, line numbers, simple highlighting and
  Open on GitHub, read through `GET /api/v1/github/source` with the token kept on
  the server (docs/reference/github.md#reviews-in-the-console-and-slack).

Evidence: `cd packages/core && pnpm test` (`review.test.ts`: fenced,
unfenced, streaming and invalid reports, sources, commit and pull request);
`cd packages/renderslack && pnpm test` (`review.test.tsx`); `cd apps/console &&
pnpm test` (`chat.dom.test.tsx` review tests, `copyas.test.ts`); `go test
-race ./internal/platform ./internal/httpapi -run GitHubSource`; `pnpm
validate:slack`; `make screens` with `conversation-review-card`,
`conversation-review-follow-up` and `conversation-review-source`.

### DES-047: Skills are slash commands

Owner request: invoke skills the way Copilot does, with `/` in the composer,
in place of remembering `$name`; then make `/` the only way skills are
offered, with no `@skill` and no `$` menu.

Rules:

- `/` at the start of a message or after a space opens the command menu.
  It lists the skills a message here can name, from `GET /api/v1/skills`. A
  slash inside a word, a path, a URL or code opens nothing.
- `/` is the only way the console offers a skill. `@` offers agents,
  people and mention kinds over people or roles: never a skill, never
  `@skill:` or another kind that resolves to skills. `$` opens nothing.
  The + menu's Skills write `/name `.
- Each row is `/name`, the skill's one-line description and, on the right,
  its kind (Skill). Typing filters the list: a name that starts with the
  query first, then one with a word that does, then one that holds it, then
  one with its letters in order, then a description that holds it. The
  matched letters are highlighted in the name and the description.
- The arrow keys move, Enter or Tab picks, Esc closes, and a tap picks on a
  phone. A command that cannot be picked here is greyed with the reason in
  place of its description and the highlight skips it: a skill the message
  already names ("Already in this message"), and every other once the
  message names 4 (`threads.MaxSkills`).
- A pick writes `/name ` into the box, drawn as a token behind its words.
  The message is sent as its text. The platform reads `/name` as a skill in
  a message posted through the API or the console, at the start or after a
  space, before a skill's whole name that is on the chain. Anything else
  after a `/` is text and refuses nothing.
- `$name` and `@skill:name` stay quiet aliases on the server, so older
  messages, Slack and GitHub text and agents' instructions keep working. A
  posted message in the console shows each skill it names as a `/name`
  chip, however it was written. Slack and GitHub read a `/` only as one of
  their client's commands.
- No built-in commands. `/new` would need the conversation's navigation and
  `/review <PR URL>` an agent name that differs per workspace, so neither
  maps cleanly to existing behavior yet. The kind label is there for them.
- Acceptance: typing `/rev` lists `/review` then `/security-review` with
  `rev` highlighted; Enter leaves `/review ` in the box as a token; sending
  `/review the launch` pins the review skill on the runs it starts; typing
  `@` lists no skill and `$` opens nothing; a posted `$review` reads
  `/review`.

Evidence: `cd apps/console && pnpm test` (`commands.test.ts` for matching,
greying, tokens and chips; `tags.test.ts` for `@` without skills;
`slash-commands.dom.test.tsx`, `chat.dom.test.tsx` and `room.dom.test.tsx`
for the menu, keys, tap, greyed rows, `$` and `@`, the + menu's pick, chips
and the posted text); `go test -race ./pkg/threads ./internal/platform`
(`TestASlashCommandNamesASkill`, `TestSlashCommandsCostBoundedLookups`,
`TestASlashCommandIsPinnedAsItsSkill`, `TestASlackCommandNamedForASkillUsesIt`,
`TestSkillsAndMentionKinds` for the aliases); `make screens` with `chat-at`,
`chat-slash`, `chat-slash-picked` and `composer-menu-skill-selection`.

### DES-054: Participated, Pinned, Recent and Archived

Owner request: a flat list of conversations across projects, each row its
title, its project under it and its age or an unread dot, with Pinned on
top; Projects kept as another view; pin and archive from the row; an
Archived view; and dots for what is running and what needs the reader. A later request: show where each session came from (Slack, GitHub and so
on) instead of unexplained red dots, make Recents, Pinned and the project
groups easier to read, and calm the red hover, selection and focus. Then: rows like
another product's, the title over "2 hours ago" and its source, sections for
Participated, Pinned and Recent with counts, state in words instead of
marks, and a wider sidebar that can be resized. The latest request keeps every row at two lines
and shows status with a distinct badge.
Archived view; and dots for what is running and what needs the reader. A later request: show where each session came from (Slack, GitHub and so
on) instead of unexplained red dots, make Recents, Pinned and the project
groups easier to read, and calm the red hover, selection and focus.

Rules:

- Recent and Sessions list the reader's own and joined roots, shared
  sessions available without an administrator exception, and readable
  ownerless automation. An unmapped person does not count as automation.
  The same filters apply to pages and live updates. Automatic GitHub
  reviews file under the PR, with a separate model context for each commit.
  See `TestRecentRootsKeepOtherPeoplePrivate`,
  `TestAPullRequestIsReviewedAutomaticallyOncePerCommit` and
  `sidebar-recents.dom.test.tsx`. [Before](images/session-sources/before.png)
  and [after](images/session-sources/after.png) use synthetic session rows.
- **Sections**, each headed by its name and how many it holds:
  **Participated** (sessions someone else started that the reader joined: they
  posted, were mentioned or were added), **Pinned**, then **Recent** (the
  rest, newest first; "30+" while more pages are left). A session is listed
  in one section only.
- Recent's grouping is picked from its filter menu: **Recent** (the default,
  one list newest first), **By project** (under each project's header), **By
  day** (Today, Yesterday, Earlier) and **Archived**. Projects are a grouping
  rather than always-on folders, since each row now says when and where it
  started and the project is the conversation's own context. A project's
  header is small, set in the foreground's weight with a chevron that folds
  it; a group that started empty opens when its rows arrive, unless the
  reader folded it.
- A row has two lines: its **title** (cut with an ellipsis), then how long
  ago it moved ("5m ago", "Just now"), **where it started**, and its badge
  when it has a status. Sources have a glyph and a label: Slack, Slack DM,
  GitHub, Schedule, Assignment or Console. The tooltip says it in full ("From a Slack DM") and a
  screen reader hears it after the title. Spacing, not a dot, separates them
  (DES-002). The thread summary's `source` names a Slack thread or direct
  message, a pull request or a schedule; a run's origin is the fallback,
  since a Slack message posts through the API.
- A compact **status badge** stays on the second line when the row menu
  appears, one badge for the most pressing status: waiting, then a failure,
  then work, then an open alert. Its glyph tells approval, question, other
  waits, failure, work and alerts apart. The row's preview (DES-055) says the
  full reason in words, on hover, a held finger or keyboard focus, so it does
  not need a mouse; the badge's tooltip and the row's accessible description
  carry it too: **Waiting for you: approve file_write** or **Waiting for you:
  <the question>**, waiting for someone, **Failed: <why>**, **Working**,
  **Alert: <its title>**. Waiting on the reader and urgent alerts use the
  warning color; every other wait, work and a lesser alert are neutral.
  **Red means failure only**; nothing in a row uses the accent.
- A session listing carries `waiting_for`, `waiting_kind`, `waiting_on_you`,
  `waiting_unknown` and `failure` for this; `failure` is set only while the
  latest turn failed, so a failure a later turn answered is not shown.
  **Waiting for you** is said, and the badge takes the warning color, only
  when the listing says so (`waiting_on_you` is true; a listing that leaves
  it out waits on no one in particular, never on the reader by default): an
  open question one of the session's runs waits on is the reader's to answer,
  by the one rule answering holds them to (`mayAnswer`): it is addressed to
  them as it was raised (`Message.For`, the requester excluded), they may
  write runs, and for a run held at a spend limit they hold `billing:write`.
  The thread and the inbox offer an answer by the same rule, so a row never
  says it waits on someone answering would refuse. The row reports the run,
  not the reader's notifications: hiding, snoozing or deleting the inbox
  message does not change whom the run waits on. A question a called agent
  raises is filed under the calling session and counts there. The listing
  reads this in one statement against the inbox for a whole page, and for one
  session read alone: the workspace's newest 1000 live inbox messages
  (`inbox.MaxAsking`), with no lookup for any message, and nothing at all when
  no row waits. The inbox keeps no index by session, so the read cannot be
  narrowed to one. When the workspace holds more live messages than that and
  no question of the reader's about a waiting session was among those read,
  the listing sets `waiting_unknown` and the badge is neutral and reads
  **Waiting: <what it waits for>**: it says it waits and does not say on
  whom. Anything else parked reads as waiting for someone, neutral, with what
  it waits for when the run says it.
- **Unread** sets the title in a heavier weight. A quiet dot marks an
  unread row when it has no status badge; beside a badge the heavier title
  and the row's description ("Failed: <why>, Unread") say it, so a wait on
  the reader is the warning badge and an unread failure the red one.
- Hover tints a row. The open row is filled and marked by a bar at its left
  edge, so hover and selection never read as one. Keyboard focus anywhere in
  the sidebar is a neutral ring drawn inside the control, never the accent.
  The conversation's scrolling log, reachable by keyboard so it can be
  scrolled, shows focus as a 1px neutral line inside its edge rather than a
  2px accent frame around the page.
- **Width**: the open sidebar is 296px on a wide screen. Its right edge is a
  focusable separator: drag it, or use the arrow keys (16px), Home and End,
  between 240px and 440px, and it is never drawn wider than a third of the
  window, so a tablet's page keeps its room; a double click puts it back. The width is kept in
  the browser beside whether the sidebar is open, since it follows the screen
  it was set on. Only a width the person changed is kept: on a window too
  narrow to draw the kept width, a press on the edge that moves nothing, a
  key toward the bound it is already held at, or a drag let go where it
  started leaves the kept width as it was, so it is drawn again on a wider
  window. On a phone the sidebar stays a drawer.
- **Alerts** stays a section of the sidebar with its count, which opens the
  Alerts page: Waiting, Snoozed and Done, each alert's title, source,
  priority, time and its action. A row with an open alert shows its badge
  when the session has no more pressing status.
- The list's views are picked from its filter menu: **Recents** (the
  default: every project, newest first), **Projects** (the conversations
  under their project's header) and **Archived**. Pinned sits above
  whichever view is on and holds pinned projects and conversations.
- Hierarchy: a section label (Pinned, Recents) is small and muted; a
  project's header is small, set in the foreground's weight with a chevron
  that folds it, and carries no icon; rows carry the icons. A group that
  started empty opens when its rows arrive, unless the reader folded it.
- A row is one line at one height (36px, 44px on a touch screen): a mark
  for where the session started, its title cut with an ellipsis, then what
  it asks of the reader and how long ago it moved (`now`, `5m`, `3h`, `2d`,
  `3w`, `9mo`, `2y`).
- **Where it started** leads every row, in the muted ink: Slack (a thread or
  a direct message), GitHub, a schedule, an assignment, or the console. Its
  tooltip says it in words ("From a Slack DM") and a screen reader hears it
  after the title. The thread summary's `source` names a Slack thread or
  direct message, a pull request or a schedule; a run's origin is the
  fallback, since a Slack message posts through the API.
- **State** sits beside the age, most urgent first, each an icon with its
  words as tooltip and for a screen reader: **needs you** (a hand in the
  warning color, still), **running** (a neutral ring whose arc turns, still
  with reduced motion) and **a reply failed** (a warning triangle in red).
  **Red means failure only**: nothing else in a row uses it or the accent.
  Unread sets the title in a heavier weight and the age in the foreground,
  with no dot. An open alert on the session is a bell, in the warning color
  when urgent.
- Hover tints a row. The open row is filled, set in medium weight and marked
  by a bar at its left edge, so hover and selection never read as one.
  Keyboard focus anywhere in the sidebar is a neutral ring drawn inside the
  control, never the accent. The conversation's scrolling log, reachable by
  keyboard so it can be scrolled, shows focus as a thin neutral line along
  its top edge (DES-080), never a frame around the page.
- Unread: an agent said the last thing, after the reader last opened the
  conversation. Opening a conversation reads it, and so does staying in it
  while it moves. Before a reader's first mark nothing reads as unread, so
  the first release does not light up every older conversation.
- Hover or focus trades the dot for the ⋮ menu (Pin, Rename, Archive,
  Delete); the row's words stay in view. On a touch screen the ⋮ menu stays and holds
  them all; every control is at least 32px, 44px on a touch screen.
- **Archive is the reader's own**: the conversation leaves their Pinned and
  Recents and is listed under Archived, where Unarchive brings it back.
  Anyone else still sees it. A note offers **Undo**. Delete still asks once
  more and queues it for an admin (DES-022).
- In Projects, a project with nothing loaded starts folded and opens to "No
  conversations"; a group shows five rows, then **See All (N)** and **Show
  Fewer**. The reader's projects beyond those with conversations are listed,
  at most 12.
- The server keeps each person's marks per request on `pkg/state`, tenant
  scoped: at most 500 archived, the last read of 500 conversations (the
  oldest is forgotten) and 32 dismissed tips. `GET /api/v1/marks` and `PATCH
  /api/v1/sessions/{id}/marks` take `runs:read`; a conversation the caller cannot
  read is not found. A thread summary carries `waiting` (runs parked on a
  person) and `last`, `last_by` and `last_agent` (the first line of the
  latest message or answer, at most 160 bytes, and who said it, a person by
  handle).

Evidence: `go test -race ./pkg/marks ./pkg/runs ./internal/httpapi` (`TestArchiveIsPerPersonAndReversible`,
`TestArchivedIsBounded`, `TestReadKeepsTheLatestAndForgetsTheOldest`,
`TestMarksOutliveAProcess` on memory and Postgres,
`TestAThreadSaysWhatWaitsAndWhatWasSaidLast`, `TestMarksArePerPersonAndConfined`,
`TestMarksTakeRunsRead`, the contract tests); `cd apps/console && pnpm test`
(`conversationList.test.ts`, `sidebar-views.dom.test.tsx`,
`preferences.dom.test.tsx`); `go test ./internal/platform -run
TestAThreadSaysWhereItStarted`; `make screens` with `sidebar-sources` and
`session-log-focus` (canonical suite), `sidebar-recents`,
`sidebar-row-actions`, `sidebar-projects`, `sidebar-archived` and
`sidebar-participants`.

### DES-055: Previews of a conversation and of a turn

Owner request: a preview card when hovering a sidebar row, as Claude's app
does (its whole title and how long ago it moved), and on the conversation's
turn rail, as ChatGPT does. An earlier card also carried the project and the
latest line said; the owner asked for the shorter card.

Rules:

- Resting a mouse on a row for 450ms opens a card beside the sidebar,
  centred on the row: the whole title (up to three lines) and how long ago
  the conversation moved ("5h ago", "Just now"). Leaving, scrolling or Escape
  closes it. The row names the card with `aria-describedby` while it shows.
- A row with a status (DES-054) adds it to the card in words, between the
  title and the age ("Failed: provider: rate limited (429)"), since the
  row's badge is a glyph alone. A screen reader hears the status from the
  row's own description, so the card's line is hidden from it.
- Keyboard focus resting on a row for 450ms opens the same card; a click or
  a tap, which focus the row too, does not. Moving focus away, or opening
  the conversation, closes it. One card shows at a time.
- On a touch screen a 500ms hold opens the card under the row, across the
  screen, or over it near the bottom. The hold does not also open the
  conversation, and the browser's own menu does not open; the next tap does.
- The card is drawn over the page on the same surface as other popovers, so
  the sidebar's scrolling list never clips it, and it is kept inside the
  window. It is measured before it paints, so a wrapped title stays centred.
- The wave's preview of a turn (DES-044) leads with its author's mark: a
  person's initial for a message, an agent's initials for an answer.
- Hovering a row on a wide screen keeps its title clear of its actions.

Evidence: `cd apps/console && pnpm test` (`peek.test.ts`,
`sidebar-peek.dom.test.tsx`, `wave.dom.test.tsx`); `make screens` with
`sidebar-preview` (a hover on desktop, a held finger on a phone),
`sidebar-sources` (the failed row's reason in its card: a held finger on a
phone, keyboard focus on a wider screen) and `conversation-wave-preview`.

### DES-056: A one-time tip for search

Owner request: a dismissible tip card for search across conversations, as
Antigravity shows once.

Rules:

- The sidebar shows "Search across conversations" above Pinned, with
  **Search** (opens search and dismisses it) and **Dismiss**, both text
  controls.
- It waits for the person's marks to be read, so a tip already dismissed
  never flashes in, and once dismissed it stays away on every device:
  `POST /api/v1/marks/tips` keeps the name in the person's marks (DES-054).

Evidence: `sidebar-search` checks the replacement Search navigation button and
sidebar destinations; the tip card was removed.

### DES-048: A turn as a transcript

- A turn is an ordered list of segments built from the stream
  (`timeline` in `@humagen/core`): text, thinking, runs of tool calls between
  two pieces of text, and calls to other agents. Order comes from `Task.at`
  and `Thought.at`, set by the reducer when each first appears, so it holds
  across model steps and across a replay from the journal.
- A run of tool calls is one muted line, written from the calls' names and
  arguments alone (`toolsLine`): a lone call says what it was pointed at
  ("Read docker.go", "Checked urmzd/humagen#178", "Ran go test ./..."), one
  kind counts ("Read 3 files", "Ran 2 commands"), a mix names each kind in
  order ("Read 2 files, ran a command"), and more than three kinds count
  calls ("Used 6 tools"). A failed call adds "1 failed" in the same tone. A
  call waiting on a person adds "waiting for you" in the warning amber
  (DES-029) and does not animate.
- While a call runs, its run says "Running <tool>".
- Open, each call is one compact row: an icon for its kind, its name, and
  its command or target in muted monospace, cut with an ellipsis, then its
  duration. A row opens to its arguments (the command, or indented JSON) and
  its result, cut to ten lines with Show More.
- A call that writes a workspace file reads "Updated <path> +a -b",
  "Created <path> +a" or, when the earlier content is not known, "Wrote
  <path> +a". It links to `/conversations/<id>/workspace?file=<path>&tab=changes`.
- A connector action the runtime hands back to the model as "action failed:"
  text is a failed call.
- Slack draws each run as one context line while the turn is going, in
  order, at most eight a message, the rest counted in the last. Once the
  turn has ended the lines become one, counted by kind (`workSummary`):
  "Ran 3 commands (1 failed), read 2 files, updated 4 files (+120 -18)". A
  command that exited non-zero and was not run again with success is shown
  under the answer with its exit code and the end of its output
  (`FailedCommands`, from `commandResult` in `@humagen/core`); a command that
  passed stays a count. See docs/reference/slack.md, Steps, command output
  and run details.
- In a conversation the reader's own messages sit on the right as a compact
  bubble without a mark, decided by comparing the author with the signed-in
  person, so another person's are on the left under their mark and name. A
  person's consecutive messages show their name once.
- Acceptance: a turn of words, two reads, words, a file written, an answer
  shows those in that order, the reads as "Read 2 files", the file as a link
  to its Changes, and Slack shows the same runs as context lines.

### DES-049: What a turn changed

- A finished turn that created or edited workspace files ends with a card
  under it: "N files changed +a −b", open by default and folding to that line.
- Each file is one row: an icon for its type, its name, its folder in muted
  text cut from the start, and its lines added and removed. A row opens the
  file's Changes in the Workspace (`/conversations/<id>/workspace?file=<path>&tab=changes`).
- Review opens the Workspace at the turn's first changed file, since the
  Workspace reviews one file at a time.
- The totals come from the same detection as each call's own line
  (`fileEdits`), one row per path: a file written whole more than once counts
  from what the turn started with to what it left; edits add up.
- No card while the turn runs, or when it changed no file.
- Slack draws the same files as one muted block under the answer, in every
  place a turn is shown: "N files changed +a -b", then a line per file with
  its path as code and its own lines, at most eight lines of files, the rest
  counted in the last as "and N more". One file is named without repeating
  its counts. A turn that failed or was stopped after it wrote shows it too;
  a bridge that carries outcomes only does not.
- The chat bar's prompt is "Ask anything, @ to mention, / for actions".

### DES-057: The composer's chrome: project, approvals

Owner request: a project picker over the composer on Home ("No project" is
personal), a model and effort picker for agents that allow an override, and
an approval mode per conversation, Default or Approve for Me, as
Antigravity and ChatGPT show them.

Rules:

- Home holds its project picker in the composer toolbar at every width. The
  person's own project reads **No project** on desktop and uses its folder on
  a phone (DES-045). One picker is drawn at a time.
- A conversation's composer has one approval mode control, **Manual** or
  **Auto**, as a text button. Its menu, headed **Approval mode**,
  says what each does (DES-079). Someone else's choice reads "Auto, chosen
  by <name>". A refused change puts it back and says so.
- **Approve for Me** answers, as the person who chose it, an approval of a
  tool action the policy asks about, through the path every answer takes:
  the approvers the question names, self-approval and the runtime's checks
  all hold, so it never approves what that person could not. It never
  answers a budget request or any other question, an action the agent's own
  spec always asks about, a run forced to ask, or an action the policy
  refuses. What it may not approve stays in the inbox for a person.
- It answers with the roles the person held when they chose it, less any
  they no longer hold when last seen. Each automatic approval is audited as
  `approval.auto`, naming the tool and who enabled it; each change of mode
  as `conversation.approval_mode`. Only a person may choose it, and only one
  who may post in the conversation; a read-only or archived conversation
  keeps asking.
- No model or effort picker: an agent spec has no field that allows a
  per-message override, and the runtime takes none, so the control stays
  hidden until one does.
- The placeholder stays in copy (`chat.placeholder`).

Evidence: `go test -race ./pkg/threads ./internal/platform ./internal/httpapi`
(`TestApprovalModeIsSetOnItsOwnAndKept` on memory and Postgres,
`TestAutoApprovableIsOnlyAPolicyAskAboutATool`,
`TestApproveForMeAnswersAPolicyAskAndIsAudited`,
`TestApproveForMeLeavesWhatTheAgentAlwaysAsksAbout`,
`TestOnlyAPersonChoosesApproveForMe`, the contract tests); `cd apps/console &&
pnpm test` (`approval-mode.dom.test.tsx`, `chat.dom.test.tsx`); `make
screens` with `home-project-above` and `composer-approval-mode`.

In Slack (the Slack app, `apps/slack`):

- An approval waiting in a run's thread has a menu (Slack's overflow, after
  its buttons) with one row, "Set this thread to Auto".
  It is offered only where the app's client maps people
  (`TurnCapabilities.approvalAgent`), never on a run held at a limit, and
  never as a button, so it never reads as a decision on the call. It sets
  the conversation through `PUT /api/v1/sessions/{id}/approval` with `act_as`,
  so every check is the console's, made as the person who pressed; a
  person the client maps to nobody is told so and Humagen is not asked, and
  a refusal is said to the presser alone in Humagen's words. The change is
  said in the thread, naming who made it, that the approval agent now
  approves and answers what the thread settles and that the action already
  waiting still waits, with one button back (Switch to Manual, or Switch to
  Auto).
- An approval the approval agent decided says so on its card in the
  thread, with its reason, as the inbox does: the run's answer carries the
  agent's note (`judgementOfNote` in `packages/adapter/src/question.ts`).
  What it said about a call it handed to a person reaches the card from the
  inbox, while the app follows the run, and stays once a person decides.
- Ask a Question on an approval in the thread opens a form; the question
  is said in the thread and asked of the agent that made the call, as the
  person's message in the conversation (as a message typed in the console
  while a run waits), beside the waiting run: the call's card keeps its
  buttons and the answer streams below it.

Evidence (Slack): `go test -race ./internal/httpapi`
(`TestASurfaceSetsApprovalModeOnlyAsTheMappedPerson`); `cd apps/slack &&
pnpm test` (`questions.test.tsx`: the form, the question asked as the
person and beside the waiting call, the menu, the note and its way back,
refusals, the judgement on a waiting card); `packages/renderslack`
`question-cards.test.tsx`; `packages/adapter` `question.test.ts`. Not yet
checked in a live Slack workspace.

### DES-059: Review GitHub changes in context

A finished review opens a Workspace review tab with its findings pinned to changed
lines. Changes and findings share two columns on a desktop; phone tabs select one
column. Findings jump to their file and line. The pane shows the reviewed summary,
head revision's workflow results, GitHub description and bounded comments.
The + picker accepts a public GitHub issue or pull URL, or #number with a repository.
Issue tabs render Markdown, labels and comments. Repository access is checked through
an enabled workspace client before reading or consulting the immutable patch cache.
Pages hold at most 30 files/comments and requests stop at page 10. Large patches
are unavailable rather than silently shown as complete.

Evidence: `github-ref.test.ts`, `github-tab.dom.test.tsx`,
`TestGitHubPullEvidenceAndTenantBounds`,
`TestGitHubItemsAreTenantScopedPermissionCheckedAndBounded`,
`TestConsoleLabelsUseServerTokenAndBoundedRead`; screenshot fixture
`conversation-review-workspace` runs in CI at phone and desktop sizes.

### DES-060: Pull requests across repositories

A top-level Pull requests page collects agent review answers visible to the
reader in the last 30 days. Board and list views preserve search, status,
repository and agent filters in the route. Cards open the conversation with
its pull tab selected, using the DES-059 tab reference.

Evidence: `History.tsx`, `pull_requests.go`, scoped endpoint and DOM tests;
`history-all` and `history-github` check the History heading and review row link.

### DES-059: Review GitHub changes in context

A finished review opens a Workspace review tab with its findings pinned to changed
lines. Changes and findings share two columns on a desktop; phone tabs select one
column. Findings jump to their file and line. The pane shows the reviewed summary,
head revision's workflow results, GitHub description and bounded comments.
The + picker accepts a public GitHub issue or pull URL, or #number with a repository.
Issue tabs render Markdown, labels and comments. Repository access is checked through
an enabled workspace client before reading or consulting the immutable patch cache.
Pages hold at most 30 files/comments and requests stop at page 10. Large patches
are unavailable rather than silently shown as complete.

Evidence: `github-ref.test.ts`, `github-tab.dom.test.tsx`,
`TestGitHubPullEvidenceAndTenantBounds`,
`TestGitHubItemsAreTenantScopedPermissionCheckedAndBounded`,
`TestConsoleLabelsUseServerTokenAndBoundedRead`; screenshot fixture
`conversation-review-workspace` runs in CI at phone and desktop sizes.


### DES-058: Replay with an agent

- A completed turn's message actions include **Replay With**, opening an agent
  picker with `AgentMark`. The agent that answered is listed last.
- Picking an agent saves a fork through that finished turn using the existing
  Fork API, then posts the same prompt addressed to the chosen agent and opens
  the new conversation. First turns also keep their fork lineage. Earlier
  turns and answers remain passive context; no prior tools execute again.
- Posting permission is required; read-only conversations have no replay action.
  A refused fork or post reports an error and does not navigate. The picker
  blocks repeat submissions while a replay is in flight.

Evidence: `replay.test.ts`, `replay.dom.test.tsx`; the phone and desktop
`conversation-replay-agent` screen is registered in `scripts/screens` for CI.

### DES-061: Automations

- `/automations` is a permission-aware sidebar destination. Schedules reuse
  the existing schedule form and CRUD API; existing GitHub label triggers are
  listed beside signed webhook rules.
- A rule names its installation, repository, event, action, optional conclusion
  or label, target agent and plain-language instructions. Rules may be paused
  and edited. They use the installation's existing client API and state store.
- At most 50 rules per client, 64 bytes per name and 16,000 bytes of
  instructions. Repository owners and target agents must be granted to that
  installation. Event capabilities remain enforced. Hidden agents and their
  rules are filtered by the existing client visibility boundary.
- Only signature-verified webhooks dispatch a rule. Delivery IDs deduplicate
  retries through the existing run ledger. Rule runs act for nobody and file
  in the installation's home through the standard stamping path.
- Own bot events and bot-authored commits are ignored. Push and check-run
  events missing commit author evidence fail closed. Only bounded identifiers
  accompany instructions; webhook body text is never injected into prompts.
- Evidence: `TestAutomationsMatchOnlyTheirInstallationConditions`,
  `TestAutomationBoundsAndCopies`, `automations.dom.test.tsx`, route round-trip
  tests and the `scheduled` and `automation-builder` screen definitions.
  Full screens run in CI.

### DES-062: Customize and personal tool servers

The native Mac connection in `examples/desktop/` pins an explicit tool set with foreground authority for the
named fixture. `docs/guides/desktop.md` documents worker placement, permissions, exact
window/snapshot targeting, and an opt-in native fixture test. A locked session
is a connection blocker, not a successful desktop-control result.

The browser worker configuration and connection instructions are in
`examples/browser/` and `docs/guides/browser.md`. Browser tool schemas are pinned;
navigation and interaction require a write grant. The real connector acceptance
is opt-in (`TestBrowserLive`). The separate CDP helper,
`examples/browser/connected-acceptance.mjs`, runs an actual model on the native
profile against the same signed-in local fixture tab: screenshot pixels, an
authorized action and an exact-byte download at both widths and themes, with
wire receipts for PNG blocks and separated artifact and download directories.
It passed on the Claude Code profile before #383 and has not been rerun on the
native one. Existing tabs require an explicit extension or CDP connection;
third-party SSO/MFA and extension handoff remain unverified. No console
control implies an authenticated browser connection.

- Customize groups the existing Agents, Skills, Connected Accounts and Your tool
  servers sections at `/customize/{section}`, with permission-filtered tabs.
- Personal MCP clients run in the trusted worker using the existing credential
  resolver and person-scoped MCP session path. Agents need an explicit
  `person_tools` registry grant; the entry agent ships with it. A run another
  agent called acts for nobody and gets none. Workspace and project host
  ceilings still apply.
- A person previews and approves the exact tool list. Schema, description,
  tool additions/removals or readOnlyHint changes stop the server's tools until
  approved again. Revocation also stops admitted runs. Only a readOnlyHint
  classifies a tool as read; every other tool requires that person's approval.
- Evidence: `customize.test.ts`, `tool-servers.dom.test.tsx`,
  `internal/platform/person_tools_test.go`, and the Customize states in
  `scripts/screens/library.ts`. Screens are judged in CI.

### DES-063: Connectors and catalog

The managed BigQuery backend now saves private bounded definitions, verifies
metadata through an explicit crawl, and binds renewed consent to the same owned
configuration. API/platform race tests and actual PostgreSQL name-reservation
and cross-process catalog tests pass. The dedicated OAuth mode exposes metadata
only; connection-form browser validation belongs to the console layer.

Browse and search warehouse and object metadata in Library > Catalog. Search
text has an address. Show columns and descriptions without copying
rows or file content. Owners can crawl, publish metadata to the connector's
project, and withdraw it. Readers do not receive owner controls. New Source
groups collection, storage collection/catalog, and warehouse catalog/live
capabilities, and storage collection requires the reader's own credential.

Implemented in `Catalog.tsx`, `SourceCatalog.tsx`, and the connector kinds in
`pkg/catalog`. Evidence: catalog DOM tests, route round-trip regression,
Snowflake/object-storage race tests, and `library-catalog` phone/desktop screen
fixture. The Catalog and New Source captures pass at phone and desktop widths
(4 captures). The full screen suite is intentionally deferred to CI.

### DES-068: Agent message choices

Removed 2026-11-07 with DES-067: agents no longer offer per-message choices.

### November 7 console design review

DES-017 and DES-062 retain page h1 headings across Customize, Library and
Operations; the current hub link is visually hidden until focused, retaining
its accessible name and destination. Agent metrics have one shared header.
At that review, DES-013 and DES-057 kept starters immediately after the composer, with
the project picker inside the toolbar.
DES-069 groups sandbox workspace links under each agent without raw IDs and
shows context percentage once. Thread content reserves space beneath the
jump control and its gradient scrim. Evidence: console DOM and usage tests,
hub title regression; console typecheck and 883 tests pass. Seven focused screens
pass at phone and desktop widths (14 captures): `customize-agents`,
`library-catalog`, `operations-context-health`, `home-project-above`,
`home-project-picker`, `conversation-overview` and `conversation-jump-latest`.
Overview captures Environment, Context and Agents with Changes collapsed;
its existing small file-link target remains outside this review's fixes.

### DES-070: One connections page with truthful authorization states

The Connections page lists service presets and reuses the existing personal
credential, tool-review and workspace-integration flows without nested page
titles. OAuth accounts have Connect/Reconnect, explicit tool review and
Disconnect. A preset explains why secure authorization or host access is
unavailable. Saved messaging credentials remain visibly unverified. Refused
forms keep their input and show errors next to the submit control. Tool forms
show allowed hosts and report an empty submission.

Implemented by `Connections.tsx`, `ConnectionSection.tsx`, `ToolServers.tsx`,
`ClientConnect.tsx`, and `pkg/connectionauth`. OAuth unit/race evidence covers
identity, replay, expiry, encryption, refresh and unsafe discovery metadata.
Other supports an issuer-bound registered application when DCR is unavailable.
The connection detail shows actual reported scopes and authorized configuration
mappings. Check observations persist and are invalidated by renewed consent;
confirmed credential rejection marks Reconnect required and targets a private
owner alert. Five connection DOM checks cover input retention, explicit source
consent, native setup, persisted observation display and actual scope mapping.
Native failure regressions cover Slack HTTP 200 authentication errors, exact
token/consent rejection fences and GitHub mint HTTP 401 attention to the current
verified consenting person. Delayed failures after reconnect and ordinary
permission/network failures do not raise reconnect attention.
Slack private reconnect alerts use one service heading and Open Connections.
Old Acknowledge buttons direct the recipient to Connections. The Slack DM
regression covers the new link, the old button and the closed state. The
[desktop](../assets/slack-connection-alert/desktop.png) and
[phone](../assets/slack-connection-alert/phone.png) fixture previews compare
the blocks in light and dark. Live Slack rendering was unavailable.
Real OAuth, browser layout and full end-to-end delivery remain unverified.

The BigQuery preset obtains dedicated Google read-only consent, saves a bounded
private connector, verifies metadata through owner-only crawl, and offers
separate publication. Definitions survive restart without operator handoff.
Failed verification retains the last successful count/time. Renewed Google
consent is explicitly rebound to the existing connector. ADC/reference fallback
is administrator-only and remains within deployment or personal reference
grants. OAuth connectors expose metadata only, not unsupported live SQL.
Evidence: `bigqueryConnection.test.ts`, `bigquery-connection.dom.test.tsx`,
managed catalog and platform setup race tests; no live BigQuery or visual
validation. See [the BigQuery guide](../guides/bigquery-connection.md).

### DES-071: Sessions and a single alert center

The primary navigation is New, Sessions, Alerts, Agents, Connections, Artifacts
and Settings. Sessions reads `/api/v1/sessions?mine=true&roots=true`, expands children
under their parent, and keeps state, project and agent filters in the address.
Canonical details use `/sessions/{id}?panel=files|sources|steps|sessions`; old
conversation paths retain their selections. Project inbox, history and channel
addresses migrate to project context or filtered Sessions.

Agents groups the directory, Skills, Knowledge and Memory while retaining their
existing addresses. Connections groups Agent tools, Data sources and permitted
Workspace apps. Artifacts opens published work at `/artifacts`. Generic network
and controls addresses open Agents; addressed handoffs and agent-filtered
assignments retain their specific decisions and filters.

The Sessions table aligns agent names under the Agent header, including historical
names without an avatar. Artifacts uses project titles in filters, cards and
storage totals. Storage lists projects by bytes used and shows a meter when it
has a limit. The `sessions-agent-alignment` and `artifacts-storage` fixtures verify
these layouts.

The alert center reads session alerts, with Mine/Everyone, priority, state and
source filters, bulk Resolve/Snooze, and Undo for successful changes.
The backend filters source by alert kind and orders sessions using only visible
open attention. Per-priority preferences govern delivery; an unset preference
grants no delivery. Recorded answers settle question alerts, while reading or
a terminal run without an answer does not. Connection authentication failures
join a private owner session with sanitized reconnect attention. See
[session alerts](../guides/session-alerts.md).
Watching lists standing rules with Pause/Resume and confirmed Delete. The shared badge
counts only the person's open Urgent and Normal alerts. What Home shows beneath
the composer is DES-075. Sidebar hover controls contain one menu.

Evidence: `session-center.dom.test.tsx` checks the seven destinations, attention
priority and three-row cap, resolve/undo, and nested child reads. `route.test.ts`
checks canonical paths, old panel aliases and project migration. The connection
HTTP contract test uses an offline OAuth transport and passes with `-race`.
Visual responsive checks and real provider authorizations remain unverified.
Session summaries carry the retained conversation's origin, last-message author
and last agent message. Sidebar unread dots use that metadata and do not infer
an agent reply from a generic session update.

### DES-072: Builder sessions and evaluation health

New Agent opens a session with `humagen`, the entry agent, which took over
from `humagen-builder`. An existing agent's Manage
with builder action resumes its labeled management session, without sending
another prompt merely to open it. Compatibility setup addresses provide the
same explicit builder entry. The directory has one creation action, with no
separate Pause All or Build With the Builder controls.

The directory includes actual evaluation health and keeps its state filter in
the URL. Needs review includes failed operational runs and eval regressions;
inactive setup agents read as Draft. Agent detail shows recent failed checks,
retained before/after suite scores and recorded override reasons. Missing health
is not presented as healthy. The operational panel reads draft state from the
roster instead of probing a setup endpoint that returns 404 for ordinary agents.

A recorded `preview_agent_change` or `preview_workspace_prompt` result renders a shared change card: the web shows a prompt diff, while native surfaces show explicit before/after prompts. Both show proposed tools and per-suite scores. Incomplete evaluation is blocked;
regression requires an authorized override reason. The card has no independent
Apply operation: the runtime's governed approval remains authoritative.
Optional authorized connection and listening summaries show current routing, not proposed installation or live health. Omitted metadata reads as not included; an empty authorized list means none. Configured or disabled status is preserved.

Evidence: `agent-builder.dom.test.tsx` covers accepted session creation,
management-session reuse without another message, refused health reads and
refresh, actual eval regression filtering, and gated change previews.
`agents.dom.test.tsx` covers the single creation action and existing permissions.
`packages/renderslack/src/agent-change.test.tsx` checks both preview tools, prompt evidence, score regressions, placement status and the absence of an independent Apply action. Native preview JSON is replaced by the structured card. Live responsive acceptance remains unverified.

### DES-073: Session continuation, attention and management

Selecting an agent with an existing session offers Continue or Start fresh before
sending. The choice stays attached to its queued message through wait/retry;
removing its mention drops the draft choice. Canonical sessions use the generated
post contract.

Session alerts sit in the transcript where they happened: right after the
answer or message they are about, after the answer that called the run they
are about (its root run, read once), else at their own time (after the last
turn that began before them, or before every turn). While earlier turns are
unread, an open alert about a turn not loaded, or older than every loaded turn,
is listed under "Earlier in this session" with a View to its turn; a done one
waits for its turn to load. Each is one quiet line: a status dot in a fixed slot
(red for a failure or urgency, amber otherwise, muted once settled), the agent's
mark and shown name, the reason, one small action button like a failed
answer's Retry, Mark Done as a check icon, and the rest (View, Fix with the
agent, Snooze) in its ⋯ menu. A done or snoozed line keeps its slot and shows
a Done or Snoozed pill at the right. On a phone the action moves into the menu,
so each line is one row. The line's name is the text it shows. A failed
answer's own alert (`run_failed` or a retry) is not a line: its Mark Done and
menu join that answer's failure card beside Retry. The same alert raised again
on one answer is one line with a count, and Mark Done settles every copy and
keeps focus on the line. The header's bell counts what is drawn and moves focus
to the first open one. Undo sits beside the composer in a live region that is
always mounted, and expires after eight seconds. Reading does not resolve
alerts. Resolve and Snooze are permission-gated and offer Undo. Known actions
lead to existing approval, answer, retry or connection controls; unknown
actions open the session. A line right after its own answer omits the link
back to it; page and connection links stay, and an answer not on view, such as
a specialist's, opens at its own address. A reviewed fix
request carries `source_alert`, uses a permitted agent, and inherits its source
audience. Alert-only sessions render before their first human message. An
addressed older message uses a bounded `around` page read and scrolls only the
transcript once, without pulling a reader back on later stream updates.

The header has stable People and Details controls. Its action menu offers Share,
Rename, personal Archive/Undo and governed deletion according to access. Rename
preserves routing; Delete requests administrator review and does not remove the
record directly. Canonical sharing uses project access without a channel picker.
Bring Back is offered inside Fork for a completed fork result and retains the
existing consent review. Approval controls say Ask a Question and Decline on
both surfaces. The console puts Approve and Decline together, then Ask a
Question; its Decline names the request in its accessible name.
Approve reads the request's own verb on both surfaces when it has one.
Failure debug references are kept out of the everyday response and remain in the
explicit issue-report draft.

Evidence: `session-ux.dom.test.tsx` covers continuation metadata, header writes,
archive synchronization, explicit deletion review, alert resolution/undo, the
alert line beside its own message without a link back to the session, fix
review, canonical sharing and bounded old-anchor reads. `alerts-transcript.dom.test.tsx`
covers placement after the answer, after the calling answer and by time, the
earlier list, the repeated-alert count, done lines, the header count and jump,
Mark Done on every copy with focus kept and Undo, Review, Snooze, the failure
card's Mark Done and the phone menu; `alert-placement.dom.test.tsx` covers the
placement and grouping rules. `wave.dom.test.tsx` checks
that addressed history scrolls only the transcript once. Existing fork, share,
room and Slack interaction suites retain their governed approval checks. Browser
host access was unavailable; real responsive layout, live OAuth and user-visible
provider behavior are not claimed by these automated tests.

### DES-074: Navigation recovery, readable context and priority preferences

Unknown addresses stay on a Page not found screen with a Home link; compatibility
routes retain their canonical destination. New and Search scroll with
the sidebar's sessions (DES-160). Recents, Projects and Archived are directly
selectable, and Failed has the same meaning in the sidebar and Sessions. A touch
row reveals its menu when selected or previewed; keyboard focus keeps it usable.
Appearance owns theme changes; the account menu links there. Normal navigation
counts use neutral color, while Urgent alerts retain their priority mark.

On phones the main navigation fills the screen and closes on navigation.
On phones and tablets below 1024 CSS pixels, the Section button in Agents
and Settings opens a full-height list with the current page marked. Choosing
a destination closes it. Escape dismisses it, and Back returns to the previous
section. Built-in instructions and descriptions are read-only and selectable.
A tap on a card's body opens its title link unless the reader selected text
or used a control inside the card. Covered by `patterns.dom.test.tsx`,
`agent-settings.dom.test.tsx`, `navigation.dom.test.tsx`, `agents.dom.test.tsx`
and the `agent-instructions` screen.

Session and alert cards retain native destination links, including opening in a
new tab, with explicit touch targets. Sidebar filter choices return focus to
their disclosure. Connection details return focus to the provider opener and
show review or approval errors inside the active sheet. A pending tool review
stays bound to its provider when the reader changes or closes that sheet.

Search and session rows show project titles or Personal, preserving opaque IDs
only in addresses. Sessions retains the age at narrow widths; Home Continue adds
project and state. Schedules uses one label and links to Sessions. Empty Catalog
links to Connections. Missing-provider health guidance names Models in Settings
and the administrator who can configure it. Access shows human capabilities,
with technical permission names in a disclosure. Workspace default appearance
explains that it follows the workspace brand; fixed color choices do not.
Agent Access distinguishes revision saves from independent immediate saves. Its
Personal connections capability starts off and is saved only with the next
agent revision, using requester-approved tools under existing workspace policy.
Built-in agents and readers cannot grant it. Existing tools are preserved, and
the grant is described as Personal connection tools in both preview renderers.

Alert source filters are sent to the server. Delivery preferences use Urgent,
Normal and Low keys; unset preferences remain off, and existing legacy keys are
preserved during saves. Canonical pages no longer poll the dormant legacy
notification feed.

Evidence: route tests cover unknown-path retention and canonical aliases;
workspace-search checks readable context with exact destinations; session-center
checks server source filtering and context/age; sidebar/preferences tests cover
visible view selection, independent scroll regions and keyboard pin/archive
focus; catalog and automations tests cover next-step links; email-preferences
checks priority defaults and saved quiet hours.
Browser checks were unavailable during source validation. Phone, short-screen
and split-pane visual acceptance, live provider behavior and measured browser
request totals remain open.

### DES-075: A calm Home and states that say whose move it is

New centers the workspace logo and one question above the composer. The approval mode sits beside the input.
Available first-visit prompts open on demand inside +. The AI notice first appears after a message is posted.
The returning view keeps the prompt in the same place.
[Light and dark phone and desktop captures](../assets/flat-landing/) cover the ready, loading, failed and empty agent states.

Home is the greeting and the composer, with nothing listed under them (owner
request, 2026-11-21: "no need to show projects or anything"). The Projects
strip and the Recently made strip that were here are removed. Projects,
Artifacts and Sessions are each one entry of the sidebar. Alerts owns
approvals and its sidebar badge carries the count. Recent sessions are in the
sidebar's Recents and on Sessions.

The alert center lists alerts as one table: a box to select, the alert and its
agent, then its source, priority, age and actions in columns. The header holds
one box that selects every row shown, and once a row is selected the header
names how many and offers Mark Selected Done and Snooze Selected. Primary
actions stay on one line, and so do alert titles in the table; both keep their
full names for tooltips and assistive technology. A tooltip does not show on
keyboard focus, so a title cut to one line shows whole while its link has it.
Each row reserves the same
space for its actions. At narrow widths or on touch, the row stacks, labels
Mark Done and Snooze next to their icons, and gives a title up to two lines,
because a touch screen shows no tooltip. Review Approval opens the decision in
its session. The Skills list sits in the same column as the tabs above it, as a
bordered list, and an empty scope says what to do next. The `alerts` browser
check compares action positions and widths with short and long labels at
desktop and phone widths, holds table rows to one height, and expects a long
title to take two lines in a stacked row.

An alert is named by whose move it is: Waiting, Snoozed or Done, with Mark Done
in place of Resolve, in the alert center, on a session's alert card and in bulk
actions. A project's inbox switch reads Waiting, Done and All. The API, the
stored states and the addresses keep `open`, `snoozed` and `resolved`, so
existing links hold. The words are in `copy.ts` (`attention`, `show`, `home`).

Evidence: `session-center.dom.test.tsx` checks that Home draws nothing under
the composer and reads no artifacts for it; `session-ux.dom.test.tsx` and
`roles.dom.test.tsx` check the words. Console screens `new` and `alerts`
pass at 1280x800 and 390x844 in light and dark.

### DES-076: Continue an imported conversation

A document an import wrote from a session of another tool (its uri is
`claude:`, `codex:`, `chatgpt:` or `claude-ai:` and an id) has a More menu on
its row in the source's Documents tab with Continue Conversation, for a reader
who may start runs. A document with no digest is not offered, and an excluded
one's row cannot be chosen. A source filed in more than one project offers
one row per project, Continue in NAME. Choosing it sends the document's
digest, its structure's digest only when the listing records one, and the
project the source is filed in (`~` for the workspace itself), says that the
conversation is starting while it waits, and opens the new conversation.
A narrow row puts its controls under the title rather than cutting the title
short.

A refusal is shown as an alert under the Documents heading. The route
answers a status and a sentence with no stable reason, and 409 and 400 each
have several causes, so for those the server's sentence is shown as given,
and a 409 (something changed since the page was read) offers Reload
Documents, which reads the documents and the source's projects again. A
status with one meaning has the console's own words: not allowed (403), gone
or no longer visible (404, with Reload Documents) and too large (413). No
copy depends on the server's wording.

The conversation shows, above its own turns and in Details, a heading naming
the tool ("Imported from ChatGPT"), a `Reference` to the source and one to the
document, and one row of facts with no separators between them: how many
turns were sent of how many the import kept, Main path, how many were
shortened to fit, the branches not continued, the turns whose files were not
imported, and what the import itself left out. For a document whose structure
was not kept it says the text was sent as one block, that the speakers are not
known, and that what the import left out is not known. A second row gives the
conversation's start and last turn in its tool and the pinned revision. When
the source's listing now has another digest for the document, or no longer has
it, one plain line says so. The imported turns use the fork's read-only
rendering, each named as its speaker and the tool ("User, imported from
ChatGPT"), never as a person or agent here. A continuation with no turns of
its own yet takes focus at its heading when it opens.

Evidence: `continue-import.dom.test.tsx` covers the row shown and hidden, the
keyboard path, the request's digests and project, the omitted structure
digest, a source filed nowhere, scoped or in two projects, the starting and
disabled states, refusals mapped by status only (an unknown 409 or 400
sentence is shown as given, with the reload only for a 409), the origin's
references and facts, a
structure not kept, the changed and removed document lines and the focus;
`packages/adapter/src/imported.test.ts` covers the uri schemes, the body and
the arithmetic. Captures of the source page with the menu open, the new
conversation at its start and end, the document-changed refusal and a
continuation whose document changed since, before and after, at 1280x800 and
390x844 in light and dark, ran against a local server with development
sign-in, memory state, no reachable model and generated ChatGPT and claude.ai
exports. The other refusals were not captured in a browser.

### DES-076: The session workbench and what a person did by hand

Details opens the workbench. The header offers direct access on wide layouts.
The pane shows its tabs when the header folds, the pane expands or a phone
shows the sheet. In a folded header Details stands for the whole workbench: it
reads pressed while any workbench tab is open (the pane's strip says which),
and pressing it closes the pane. The Workspace is two views in the header:
Artifacts while its open tab is the artifacts or one of them, and Files for
any other tab. A view open with no control of its own in the header, such
as Files in a folded header or Artifacts at any width, is held by More
Views, so one control always says what the pane shows: More Views is drawn
pressed and named for it ("More Views: Artifacts"), and in its menu that
view's row is marked current, with `aria-current` and a check. On a wide
header Files then reads not pressed, and pressing it turns the Workspace to
its files. More Views stays a menu button, not a toggle: its row opens that
view again, and the pane's own Close closes it. Under 1024px the pane is a
modal sheet over the header, and its own tab strip says what it shows: More
Views, or on a phone the session's menu, carries the same name and marks,
but the sheet covers them until it closes. Changes includes an empty state. Terminal uses
the session’s reported capabilities. The address retains `bench` and `benchRef`.

From 1024px a session's pane has one width for Details, every other workbench
tab and the Workspace, so switching tabs moves neither the pane nor the
conversation. The width comes from the room the sidebar leaves. The
conversation (the page's border box) takes three fifths of it, never under
36rem and, past 40rem, no more until the pane reaches 44rem; the pane takes
the rest, from 20rem to 44rem. The 36rem floor keeps the session's header
520px wide inside its padding, the width it folds under, so the header keeps
its view buttons beside any tab. Measured with the default sidebar, pane and
conversation: 384 and 576px at 1024x664, 387 and 581px at 1280x800, 488 and
640px at 1440x900, the header unfolded in each; 704 and 664px at 1680x1000
and 704 and 904px at 1920x1080. Below about 1640px that is narrower than
before for a terminal, a browser, Changes and the Workspace (42% of the
window before, which folded the header: 605px at 1440), and Details is wider
at every width (20rem to 26rem before). From 1024 through 1271px the sidebar
temporarily becomes a rail (`SESSION_RAIL_BELOW`). Below 1208px the default
sidebar, the floor and the narrowest pane do not fit side by side; from 1208
they fit, but the open sidebar would leave the pane 320 to 383px, narrower
than the 384px it has beside the rail at 1024, so the rail stays until the
open sidebar leaves the same room. On a wider window than 1024 the pane is
therefore never narrower than there: 384 to 567px over the rail, back to
384px at 1272 where the sidebar opens, and wider from there. A sidebar dragged
wide narrows, to 15rem at the least. A sidebar opened over the rail narrows
the pane to 20rem at the least, still one width for every tab; below 1208px
the sidebar narrows too, to 15rem, and below 1152px the conversation falls
under its floor, so the header folds while the sidebar is open (at 1024x664:
pane 320 and conversation 448px). Closing the pane restores the saved
preference.
Under 1024px the pane is a sheet over the conversation, as before: Details
reads in 24rem and any other tab and the Workspace take 44rem, at most the
window's width, so the sheet's edge moves when its tab does. Expand hides the
conversation from view, keyboard navigation and assistive technology. Reading
content is limited to 56rem. Show Conversation restores the column. A file or
section opened from an expanded pane opens the Workspace expanded. Every tab
offers Expand, Details included: the owner kept it there on 2026-12-19, and
expanded Details lays its sections out in two columns.

Workspace lists files before selection. Files, Scratchpads, Artifacts, Sandboxes
and Memories share one scrolling tab strip. Arrow keys, Home and End move
between sections. Docked, all five fit the pane: under 33rem of pane their
marks are hidden and under 27rem their padding narrows. A pane strip that still
overflows (the narrowest pane, a phone) draws a chevron at each edge with tabs
past it, over a fade, and a pointer on the chevron scrolls the strip that way;
on a touch screen the chevron takes 44px. The chevrons stay out of the tab
order and of what is read out, and pressing one leaves focus where it was, so
Escape still closes the pane. Show Two Tabs requires a pane at least 42rem
wide inside its border: docked with the default sidebar that is from 1626px
(1605px before), and expanded at any desktop width.

A private computer sends no activity to the composer. The older workspace
Browser and Terminal can queue activity above the composer. Each line can
be removed. Only the activity the sender chooses to include goes at the end
of their next message. A successful post clears only the sent items. A failed
post keeps the list. The API has no field for it, so
it rides in the text, its entries in a code block that the platform never reads
for tags. A thread draws the section closed under the person's words. At most
50 records are kept per conversation; a summary is 200 characters, a detail 600,
and the section 4000 or what the person's words leave of the API's 8000. What
does not fit stays available for review. A line
with a detail opens in place, by a press or from the keyboard, so all of what
is sent can be read first. A record that goes without its detail is marked in
the list and counted under it, and the section says in the detail's place that
it was left out. The list shows its newest four lines and counts the earlier
ones on a button that shows them, and says how many of the oldest were dropped
when it was full. A browser action whose answer never arrived is recorded as
outcome unknown, not as failed.

Text in the workbench and in both lists is 14px or larger, and secondary text
is `text-aui-muted`. Details' own rows keep the sizes they had.

#### Terminal tab

The Terminal tab is a log of every shell command the session's agents ran:
who ran it, the command, its output and how it ended, read from each answer's
own stream (the `shell` tool's call and result, at every depth) and live while
an answer works. Output longer than 40 lines is folded to its last 24 and
opens. The log opens on its last line and follows it; it is one focusable
scrolling region that Tab leaves, named for assistive technology, and it is
not a live region: only the outcome of the reader's own command is announced.
It is dark in both schemes, as the console's terminal tokens are, with every
line 14px or larger and secondary text above 7:1.

Where the deployment's sandbox is contained (the `docker` kind) and the reader
may post, the tab has a command line. A command runs with `sh -c` in an
instance started for it alone, with the session's files, no network, no
memory and no tool servers, for at most 15 seconds, and only while no agent
is working; what it changed is written back under the rules a run's copyback
follows. Each command is recorded once it ends (the command, its exit status,
the files it changed and the end of its output). The reader chooses what to
include in their message. A `local` or
`unisolated` deployment, whose commands would run on the server, has no
command line and its route refuses. The tab is in the strip once a session
has run a command or has a sandbox. A reader's commands are kept in the page
and are gone on reload; the message that carried them keeps them.

Evidence: `workbench-terminal.dom.test.tsx`, `TestAPersonsCommand*`
(`internal/platform`), `TestSandboxCommandRouteRunsForItsPosterAndNobodyElse`
and the contract test (`internal/httpapi`), `TestOnlyTheDockerSandboxIsContained`;
seen in a browser against a docker sandbox at 1280x800 and 390x844, light and
dark: empty, the agents' log, a reader's command running and ended, the list
above the composer, the sent message, and an agent's command running.

Evidence: `workbench.dom.test.tsx` covers the registry, the strip, addresses,
lazy tabs, the list and the collapsed note; `room.dom.test.tsx` posts a message
that carries what was done, checks a failed post keeps it and that the posted
message shows it closed; `route.test.ts` round-trips the addresses; core
`human-activity.test.ts` covers the store, the fold, the limits and the reader;
`TestWhatWasDoneByHandTagsNobody` checks the platform reads no tag from the
section. Seen in Chrome against a local server at 1440x900 and 390x844, light
and dark: Details with no strip as shipped, and with a stand-in second tab (not
committed) the strip, the wide and filled pane, the list above the composer, and
the posted message closed and open. Not seen: a tab's failure to load, the
overflow line, and Details before this change at the same size. The five tabs
are separate changes. The contract for them is
[workbench.md](../architecture/workbench.md).

**Browser tab.** Built (`WorkbenchBrowser.tsx`, `WorkbenchBrowserCard.tsx`,
`browserSteps.ts`, `browserShots.ts`). An answer that used browser tools has
one card under it: where the browser was left, how many steps, and the tool
provider it runs on; it opens the tab on the answer's last step. The card
counts every try's steps, a failed try's included, once each, as the tab and
the overview do: the browser is the session's and the next try takes it up
where a failed one left it, so a browser a failed try opened stays reachable
from the answer the next try gave. A step a failed try left unfinished does
not read as running. The tab lists
the agent's steps from its tool calls, each with the page it left the browser
on, and steps back through them at `?benchRef=<step>`. A person who may post
acts on the same browser by hand through `POST /api/v1/sessions/{id}/browser`
(`runs:write`, `internal/platform/browser_view.go`): a screenshot, an address,
back, and a click or typed text on an element picked on the screenshot or from
the list under it. Actions are staged for optional sharing. Typed text
is recorded as a count. The agent's own screenshots are not kept by the
platform, since a tool result reaches a run's events as text only, so the tab
shows no picture of an earlier step and the card shows one only after the
console has been given one. No live video. The empty state is a title and one
action.

Evidence: `workbench-browser.dom.test.tsx` (23 tests: steps, addresses,
actions and what each records, refusals, the empty state, the card, a failed
try's steps on the card); `retry-chain.dom.test.tsx` ("a browser a failed try
opened stays reachable from the answer the next try gave");
`TestAPersonActsOnTheSessionsBrowserByHand`,
`TestABrowserActionIsRefusedBeforeItReachesTheBrowser` and the contract test
in `internal/httpapi`. Seen in Chrome against a local server, a stand-in model
and the pinned Playwright MCP worker driving a real headless browser, at
1280x800 and 390x844, light and dark: the card, the steps, a screenshot, an
element picked, the page after typing and clicking, the earlier screenshots,
the pane filling the page, the list above the composer, the posted message
open, the empty state, and a session with no browser. Smallest text measured
14px; lowest contrast measured 8.3:1 (dark) and 10.6:1 (light). Not seen: a
step still running, a browser that cannot be reached (502), a policy refusal
(403), and a reader who may not post.

Changes tab (`WorkbenchChanges.tsx`, `workbenchChanges.ts`): implemented. It
lists the files the session's runs wrote or removed in its working files, from
what each run recorded (`GET /api/v1/sessions/{id}/sandboxes`) and the files as they
are now (`GET /api/v1/sessions/{id}/files`). A file opens at
`?bench=changes&benchRef=<path>` on its comparison: old and new line numbers, a
plus or minus sign and a tint on each changed line, three unchanged lines around
a change and longer runs folded to one row, 300 rows at a time. The platform
keeps no copy of a file from before a write, so the text before is the one an
earlier `file_write` of the same session wrote (Last Change), and otherwise
nothing, in which case the whole file is drawn as added and the tab says so. A
file over 256 KB is read only on request, a binary file says so with its size,
and a comparison past the bound of `compareText` says why. A file that is there
with no text drawn, binary or large, offers Download File, its bytes from
`GET /api/v1/sessions/{id}/files/raw`; when it is a document or a picture the
console previews (`.docx`, `.pptx`, `.xlsx`, `.pdf`, PNG, JPEG, GIF, WebP) it
also offers Open File, to the file's address in the Workspace pane, where Files
draws it with the previewer an artifact is drawn by. A removed file offers
neither. Where the files are
writable the reader can delete a file, or put it back to its earlier text when
that text's hash is one a run recorded leaving there; both ask first, write at
the revision read, and are recorded as `changes`. Edit File opens the Workspace
pane's editor, whose saves and deletes are recorded as `files`
(`fileActivity.ts`), one record per file against its text before the first
unsent save. Not built: keeping a change (nothing on the server would hold it),
comparisons of edits made by fragments or patches, and restoring a file a run
or a person removed. Evidence: `workbench-changes.dom.test.tsx`,
`workspace-files.dom.test.tsx`, `TestWorkspaceFileRoutesSavePublishAndConfine`; seen in Chrome
against a local server with a stand-in model at 1280x800 and 390x844, light and
dark: the list, a comparison, the whole file, a large file before and after it
is compared, a binary file, the empty state, both confirmations, a removed file,
and the list above the composer after a restore, a delete and a save in the
editor, and the pane filling the page. Not seen: a refused write and a file
that cannot be read. Seen again on 2026-11-28 against a local server with real
models, at the same sizes and themes: a document an agent wrote with Open File
and Download File, its preview in Files, a deck and a picture previewed there,
a file with no preview with Download File alone, a large picture, and a removed
deck with neither. A PDF's frame stayed blocked in headless Chrome, in Files and
for the same PDF saved as an artifact; Download File gave the PDF.

#### Side Chat tab (removed)

Removed on 2026-11-21 (DES-089). A chat nested in a session's panel was a
second conversation inside the first. A second line of questions is a new
session that refers to this one: paste its link, or use Fork on a message.
`GET /api/v1/sessions/{id}/forks`, added for the tab, still answers and has no
caller in the console.

#### Search tab (removed)

Historical design only. The former search field found
what belongs to the session and opens each thing where it lives. Results are
grouped: files (the Workspace pane), pull requests and issues (their own
address, in a new browser tab), links (Slack posts, where the session started,
pages it read, the sessions it started or is linked to), commands, browser
steps, tools and agents (the answer's activity at that call), and attachments
(the message they came with). A command opens in the Terminal tab and a browser
step in the Browser tab, on the call's id as the tab's selection, once those
tabs are built; until then they open in the answer's activity. It searches what
the page already holds (the session's summary and each answer's calls) and one
read of `GET /api/v1/sessions/{id}` for links and attachments; it asks the server
to search nothing and adds no route. Ranking is the composer's (`fuzzy` in
`commands.ts`), with letters in order counted only when nothing holds the query
whole. The query is the tab's `benchRef`, written when the field is left or
Enter is pressed. Command or Control with Shift and F puts the cursor in the
field while the tab is open, and the field shows the keys; the arrow keys, Home
and End move through the results, Enter opens one, and Escape returns to the
field. With nothing to find the tab offers Details; with no match it offers to
clear. If the session cannot be read it says so with Retry and still searches
the rest. All text is 14px and secondary text is `text-aui-muted`. Search
records nothing as done by hand: opening a thing is not an outcome an agent
needs to read.

Evidence: `workbench-search.dom.test.tsx` (the index and where each thing
opens, ranking, the shortcut, keyboard movement, the address, the long group,
the empty, no-match, loading and failed-read states). Seen in Chrome at 1280x800
and 390x844, light and dark: against a local server with a stand-in model, a
session with one real tool call and one real attachment, an empty session, a
result opening the answer's activity, and the pane filling the page; and with
fixture data in a harness that was not committed, every group, a query, no
match, the failed read, and Terminal and Browser standing in as built. Not seen:
a real pull request, file or browser step from a live run, and the real
Terminal and Browser tabs taking a result.

### DES-080: Failures, connections and references in a transcript

- A failed step says why under its row: the first line of its error, without
  the runtime's "action failed:" lead, in the bad tone, with Show Details for
  the rest. A run of steps counts its failures beside its line; the count is
  its own button that opens the run at the first failed step.
- A failed call to another agent says why under its item, with Show Details,
  which opens its run, and Retry where the host can post (`RetryCallContext`):
  it asks the same agent the same brief as the conversation's next message,
  tagging that agent alone (other agents the brief names become plain words).
  Retry is offered only to the person the run acted for, and never for a brief
  too long for one message. A refused post leaves Retry ready again; a sent
  one reads "Asked again". There is no Retry on a single tool call, since no
  route runs one call again.
- The Connect card shows only to the person the run acted for: the
  connection it needed is theirs.
- A connection a run needed is said by the platform, not read from the
  answer: when a tool group needs the person's own credential and they have
  none (`ErrNoPersonCredential`), the run and the turn it belongs to record
  `needs_connection`. A finished turn then ends with a card per connection:
  "GitHub is not connected", a line on what to do, and Connect GitHub, which
  opens `/settings/plugins/<provider>`.
- A pull request, issue or commit address in an answer, and a written
  `owner/repo#123`, is a chip: its mark and its short name, still a link. One
  number reads one way: once an address anywhere in the answer, or in the
  session around it, says it is a pull request or an issue
  (`githubRefKinds`, `GitHubRefKindsContext`), every chip for it carries that
  mark; named both ways, it is a pull request. A number nothing says the kind
  of carries one neutral mark everywhere. Inline code is left as code.
- Open, a run of steps is a card with one row per call. A call's input is a
  table of names and values; a command is a block of its own with Copy. A
  running step has a working mark that takes turns (still when motion is
  reduced) and counts its time each second; a running command shows what it
  runs. A finished step says how long it took.
- The one-line summaries stay muted and the agent's words primary.
- While the runtime tries a turn again, the callout says which try is under
  way out of the turn's budget, counted from the tries that failed
  ("Retrying · 3 of 5"). The runtime's attempt numbers also count a park and
  its resume, so they are not a try's place: Show Details names each try by
  its place (Try 1, Try 2), as "5 tries" counts them. Once every try in the
  budget has failed, no other comes: the line says "All 5 tries failed" until
  the run's record ends the turn, and never names a try past the budget.
  With no budget known it says "Retrying · attempt 3". The Active runs row
  shows the same words, taken from the turn before the page is painted, so
  the two never name different tries.
- A person's Retry is a new run with a budget of its own (vocabulary: try),
  drawn as one turn with the failed run it asks again: its tries are counted
  after the failed run's, and the turn's budget is the tries already made
  plus the new run's, so the line reads "Retrying · 6 of 10" after five
  failed tries, as an automatic retry reads "Retrying · 2 of 5", and "All 10
  tries failed" once the new run's budget is spent too. It never says
  "attempt N" for a chain while its tries are known. Until the failed run's
  journal is read (it is read when Retry is pressed), the turn names no try
  rather than a wrong one. Where that journal no longer holds the run's
  tries, its record stands as one try and how many it made is not known, so
  no budget is said ("Retrying · attempt 2") rather than one guessed from
  that one try.
  Each run writes its own answer afresh, as each try does: the failed run's
  words stay with its tries behind Show Details.
- An answer drawn after its run began, as a person's Retry is (its first
  try can fail before the session lists the run), is handed first what the
  session's stream already brought of that run (`backlog` in
  `sessionStream.ts`), so it counts every try live as it does when it is
  read again. The stream keeps only runs still going: what it brought of a
  run is let go once the session lists the run ended (its answer then reads
  its journal), and it keeps at most 4,000 events for one run and 10,000
  across a session's runs, letting the oldest go first. A run let go before
  it ended is handed none and starts from its record, as before.
- Each try writes the answer afresh. When a try fails, what it said and the
  steps it took go with it, under its error behind Show Details: its words
  as a quoted block (its first three lines, with Show More where they run
  longer), then its steps on one line ("Steps: File write failed, File list
  failed"). Copy, Copy Details and Report Issue carry the same words and
  steps. The answer goes back to where the try began: words said before a
  park the try resumed from stay. The answer, the Steps summary and the
  Active runs row follow the try under way, so a step a later try calls
  again starts as requested, not failed. A turn that ends with nothing said
  since its last try failed shows the last try that said or did anything as
  its answer, and so does a try that replays a failed one's finished work
  without publishing it again (the runtime takes a try up past work it
  recorded), so a run retried to success keeps its steps. What a session
  did (its overview's changes, pull requests and agents) counts every try's
  steps, a failed try's included.
- Between a failed try and the next try's first word, step or thought, the
  answer neither empties nor jumps: it keeps the last failed try that said
  or did anything where it was, its words and steps drawn quiet (in the
  muted text colour, which keeps them at 4.5:1 or more, rather than faded
  over steps that still open; still, with no motion) and named as that
  try's ("What try 2 said" for assistive technology, "Above is what try 2
  said" in the retry line), and the Steps card does the same. That try has
  ended, so a step or a call it left unfinished is not drawn running: it
  neither moves nor counts its time, says it has no result, as Show Details
  and the Steps card do, and has no Stop, and a write it left unfinished is
  not said to have written its file. A step it left unfinished is never
  named by an outcome it did not reach. The line over a run of its steps
  names the rest as it would name them alone and says how many it left
  unfinished beside them ("Read notes.md | 1 with no result"), names a lone
  one by what it was, as its opened row does ("File write plan.md", with
  "no result" beside it, where it read "Changed plan.md | 1 with no
  result"), or says only the count when it left all of them so ("2 steps
  with no result"), as a failed count is said (`TryEndedContext` in
  `WorkSteps.tsx`, `toolsLine` and `callAsked` in `timeline.ts`). As soon as the try under way speaks, the
  answer and the card are its own. It claims no more than is known: the
  turn itself holds only the try under way (`heldTry` in core is what the
  web view draws, `HeldTry` in `AgentMessage.tsx`), so Copy and Slack are
  unchanged. A try that began after words kept from before a park is not
  held over them: those words stay the answer, and the failed try's go
  behind Show Details as before.
- A turn whose run has ended (failed on its last try, stopped, or done)
  has ended its last try too, and draws a step or a call it left
  unfinished as a held try does: still, with no time counted, saying it has
  no result, with no Stop, and counted beside the line that names the rest.
  The answer under the failure callout no longer reads "Running plan.md 1s"
  beside a working mark while the Steps card says "No result". A write the
  run never finished is no file changed: the card under the answer counts
  only the calls that finished (`turnChanges` in core), as the overview
  does. Slack's ended turn says the same in its one line ("File write
  plan.md | no result", "Read a file | 2 with no result", "2 steps with no
  result", `workSummary`) and in its changed files. On Slack a call to
  another agent that the turn left unfinished keeps its own card, which
  ends with "No result" instead of staying in progress: a task card takes
  only in progress, complete and error (Slack's `blocks.validate` refuses
  any other status, and a card needs one), so it is drawn as error with
  those words, the way a denied call is drawn (`endedCall` in
  `timeline.ts`, used by `ToolLines`). A streamed answer does the same
  before its stream stops: every card of a step or call the ended turn left
  unfinished is updated to error with "No result" (`streamUpdate` in
  renderslack), where it was left spinning on the closed message. Its
  ending does not reach the threads of the agents it called: each is a run
  of its own, and a delegated one works on after its caller, so its thread
  says what its own run says (a running step keeps its mark, its time and
  its Stop). Only a held try ends what it holds, their threads too
  (`HeldTryContext` in `AgentMessage.tsx`). The call itself is told apart
  the same way on every surface (`handedOver` and `leftUnfinished` in
  `timeline.ts`): a call made without waiting (the agent tool's
  `background`, or `delegate_task` on runs recorded before) whose run the
  platform said it started (its run id, sent on the caller's stream once
  the run exists) is not left unfinished by its caller's ending, so its row
  on the web and its Slack card keep the call's own status; a call waited
  on ends with its caller (an attached run is stopped with it), and is left
  with no result. Slack does not follow the run a call handed over (its
  answer reaches Slack on its own, from the inbox), so that card keeps the
  status the call last reported even after the run ends; and a call made
  without waiting whose run was never reported cannot be told apart from
  one that never started, so it is drawn with no result.
- The Steps summary names a step at work while the turn goes ("Steps 1 of 3
  done · File read Running") and the last step and how it ended once the
  turn has ended. A step that ended while the turn goes on, failed or not,
  and the held steps of a failed try are not the turn's outcome: the summary
  then says only how many are done ("Steps 0 of 3 done"), and the open list
  says how each ended. It never reads "File list Failed" while a later try
  is under way.
- A failure that ends the turn while a step is still being written closes
  that step before the try is said, so the answer keeps the try's words and
  steps.
- The ledger decides that a turn is over. A run whose every try failed is
  failed in the ledger with nothing more on the bus (the runtime reports the
  last failure as one more try), so whenever the run index ends a run the
  platform tells the watchers of its thread (`over` in
  `internal/platform/hooks.go`, `threads.Store.Notify`), and a session's
  stream reads the session again: the turn reads failed within the
  reconciler's pass, without waiting on a later write to the thread, which
  may be late or may not come.

### DES-079: Run and Answer
### DES-079: Auto answers questions

Owner request: the approval agent that decides tool calls in a session set to
Auto can decide the questions an agent puts to a person too: "anything that
the agent's tool states it needs a human, or the agent thinks it does." It
first shipped as a third mode, Run and Answer, beside Run. The owner then
asked for two clear choices, as other agent tools offer: "run and answer
doesn't make sense; we have Auto / run or Ask". Run and Answer folded into
Auto, the most useful of the three.

Rules:

- There are two approval modes: `ask` (**Manual**, the default), where a person
  approves every gated action, and `auto` (**Auto**), where the approval agent
  decides gated actions, answers what the session already settles, and asks a
  person when unsure. Auto is chosen by a person who may post in the session,
  keeps the roles they held then, answers as them, and is audited as
  `conversation.approval_mode`. It is never on by default, and it is not a
  spec field: it is one person's choice for one session, stored on the
  session.
- Stored data stays readable: a session stored as `auto` (Run) or `decide`
  (Run and Answer) reads as Auto, and a write stores `auto`. The API still
  takes `decide` as `auto`, deprecated, for at least one release, and never
  returns it.
- With tool calls, Auto does what Run did and nothing more: an action the
  agent always asks about, a budget request and an action the policy refuses
  still go to a person.
- It also hands the approval agent a choice or a reply an agent asks with
  `ask_person`, in a run of its own, with the question, its options, whom it
  asked and the session so far. The agent answers (`allow` with `answer`) only
  when the session already settles it, and asks a person otherwise: always
  for a preference not yet given, money, a credential or secret, consent to
  anything that cannot be undone, and anything asked of someone else. A denial
  of a question hands it to a person.
- The platform hands a question over without asking the approval agent when
  it is asked of anyone but the person who chose the mode (a named person, a
  role or the experts), when someone else asked for the work, when that person
  could not answer it themselves (the same `checkAnswer` their own answer
  takes), or when a choice offers no options.
- An answer goes through the path every answer takes, as that person. A choice
  must be one of the options (a unique case-insensitive match is taken as it);
  anything else, no answer, a run that failed and an answer that cannot be
  read leave the question for a person. Each answer and each hand-off is
  audited as `approval.judged` with `mode`, `kind`, `verdict`, `reason` and
  `answer`.
- The question's card says **Answered by the approval agent** with the reason
  under the answer, or **Approval agent: Asked a person** with the reason
  above the options. The answer is recorded as the person's, so they see it
  and can correct the agent in the session.
- The composer’s + menu shows the current approval mode in its Approval mode row.
  Its menu describes Manual and Auto and checks the selected mode.
  The Auto row explains when a person still handles approvals.
  The menu identifies another person who selected Auto.
  Slack sets a thread to Auto from a waiting call's menu and back with
  **Switch to Manual** (DES-057).
- A workspace's own output schema for the approval agent keeps working: the
  `answer` field is optional, and a schema without it decides calls only, so
  every question goes to a person.

Evidence: `go test -race ./pkg/threads ./pkg/approve ./internal/platform
./internal/httpapi` (`TestAutoAnswersAChoiceTheSessionSettles`,
`TestAutoAnswersAReply`, `TestWhatAutoDoesNotSettleWaitsForAPerson`,
`TestAutoNeverAnswersForSomeoneElse`, `TestAutoLeavesWhatSomeoneElseAskedFor`,
`TestAskLeavesQuestionsForAPerson`, `TestDecideIsTakenAsAuto`,
`TestAutoIsAModeAPersonChooses`, `TestApprovalModeIsSetOnItsOwnAndKept` and
`TestStoredApprovalModesReadAsAuto` on memory and Postgres,
`TestAQuestionsAnswerIsReadBesideTheDecision`,
`TestAQuestionIsDescribedWithItsOptionsAndWhoItIsFor`); `cd apps/console && pnpm
test` (`approval-toggle.dom.test.tsx`, `ui.test.tsx`). Not run:
`pnpm validate:slack`, which needs the Slack bench, and a screen check.

### Focused Home composer and approval for one reply

Home links to up to three waiting sessions that name the reader as a
decision maker. The default sidebar groups the loaded sessions by who
needs to act, then by running and recent work. See `SessionCenter.tsx`
and `session-center.dom.test.tsx` for the reader check and selection order.

- On desktop, the greeting sits in the space above the prompt. New places the
  prompt at the lower edge of the first view. Project, available environment
  and repositories open their existing setup panes from the composer's left edge.
- Skills opens a searchable list for the selected project. Typing a slash opens
  command completion above the dock. Choosing a skill adds its command to
  the editable draft. Skills already in the draft and the four-skill limit
  are respected by both entry points.

- On phones, Home gives the greeting and composer the first screen. Home updates
  remain below it, and environment and repository shortcuts open the same pickers
  as the + menu. The shortcuts line up with the left edge of the composer, and
  its single line of text aligns vertically with the controls. In a session,
  the alert jump is in More Views.
- The repository picker explains on-demand downloads where runs are sandboxed.
  Picking a repository sets the session's inputs for later runs.
- Keep one visual focus at a time. When the + menu opens, soften the
  composer border and the + button. Pointer input focuses the dialog.
  Keyboard input highlights the first action. Keep file actions together.
  Match the circular + and Send targets. Keep + transparent at rest.
  Rotate the glyph 45 degrees into a close icon as the menu opens.
  Open from the button over 160 ms on desktop. Respect reduced motion.
- The + menu opens one Approvals pane on desktop and phone. The
  compact AI notice and its configured terms link live at the bottom of the sheet.
- New web sessions and new linked personal Slack DM sessions start in **Auto** unless the person prefers **Manual** in Profile.
  The composer choice applies to that session from its first message. Auto delegates eligible
  requests to the approval agent. The tool or agent determines who can
  approve each call. The composer cannot change the reviewers.
- Home can show up to three recent recommendations recorded by the coordinator
  in replies to the current reader. The preview expands to show the rationale.
  Draft a reply opens the original session with editable text.

Evidence: `TestTheCoordinatorRecordsAnOptionalNextAction`, the coordinator
recommendation scenario in `home-runs.dom.test.tsx`,
`TestMessageApprovalOverrideHoldsToolActionsInAnAutoSession`, the
one-message approval test in `chat.dom.test.tsx`, the repository picker in
`session-setup.dom.test.tsx`, and the `new`, `home-next-actions` and
`session-reply-approval` Chromium fixtures. The `home-skills` screen
checks keyboard selection, a duplicate selection and a draft that stays unsent.

### DES-081: Goal-first agents, a home and grouped settings

**Creation is goal first.** New Agent opens `/agents/new`: the outcomes a new
agent can start from, each a title and what a person gets from it ("Document
Writer: Documents you can publish"), searchable, with Start from scratch first
and always listed. The templates come from `GET /api/v1/agent-templates`
(`internal/platform/agent_templates.go`), so the builder and any API client
read the same list; each carries a description, a greeting, a shape, its
instructions, the tools it grants (each one the builder may grant) and up to
three starters. Describe It to the entry agent stays as the way to build one
in a session. Continue opens `/agents/new/{template}`: a name (the handle
people tag is derived and shown), the shape and color pickers of the Look tab
(`ShapePicker`, `HuePicker`), Shuffle, and the bot drawn beside them as it
will be. Create Agent makes an ordinary agent with `POST /api/v1/agents` on the
entry agent's model chain and keeps its look, greeting and starters with
`PUT /api/v1/agents/{name}/look`. A color another agent holds cannot be picked; a
taken name is said plainly; a template the catalog no longer has falls back to
the goal step; a failed read of the templates says so with Retry.

**An agent opens on its home.** Its bot, then the agent introducing itself in
its own voice ("Hi, I'm Lead." and its greeting, else its description), then
Put {name} to work: its starters, or else one per skill it uses by default, run
as that skill's slash command. Each starter opens a session with the agent and
the message written. The composer under them is `Composer`, addressed to the
agent ("Ask Lead to…"), and starts a session with it. A paused agent says so.
There is no model picker: people pick agents, not models (DES-067). Settings
and Edit with Humagen are the page's actions.

**Settings are grouped.** An agent's settings are one page headed by one title
(Settings, with the agent's mark and revision), with its sections in a grouped
list beside them, and on a phone one Section picker: General (General, Look,
Instructions), Access (Sharing and Calls, Slack, Approvals), Tools (Skills and
Knowledge, Model) and Behavior (Memory, Evals, Rules, Revisions). Each section
keeps the address its tab had (`/agents/{name}/{section}`); General and Slack
are new (`/agents/{name}/general`, `/agents/{name}/slack`). This replaces the
strip of eleven tabs: an agent's page is not headed by tabs.

**General** shows the agent's bot and name, renamed in place (its look's
display name), the runs it completed in the last seven days with a link to
those sessions, how it answers in Slack (through the workspace's app, or its
own app from #467) with Set Up, its instructions at a glance with Edit, and
Stop or remove: Pause (reversible, `PUT /api/v1/agents/{name}/control`, which
admission already enforces) and Retire (`DELETE /api/v1/agents/{name}`, the same
as the builder's `retire_agent`). Retire asks first. A retired agent leaves the
workspace, its sessions and revisions stay readable, and **its name stays
taken**: a create with it is 409. Everything the platform keeps by an agent's
name (memory, schedules, action policies, its Slack app, look and home
project) would otherwise pass to whatever agent took the name next, so the
name is kept rather than each store being detached one by one, which a new
store could forget. Its schedules are paused on retiring, and Run Now or
Resume on one is 409 until it is pointed at another agent; a schedule never
runs a different agent unless someone chose that agent. The platform's own
agents, a Store package's (removed with the package, which may install it
again) and the platform file's (written again at every start) can be paused,
never retired by a person (409). Pull requests merged are not shown: no route
records them per agent.

If the look, greeting and starters cannot be saved after the agent is made,
Customize keeps the draft, says so, and offers Save Look Again (for the agent
already made, never a second one) or Open Without Look.

Evidence: `agent-create.dom.test.tsx`, `agent-home.dom.test.tsx`,
`agent-settings.dom.test.tsx`, `route.test.ts`; `TestAgentTemplatesAreListed`,
`TestRetireAgent`, `TestAgentTemplatesAreWellFormed` and the contract checks
in `TestResponsesMatchTheSpec`. Before and after screens at 1280x800 and
390x844, light and dark, in PR #476.


### DES-080: One session panel, reached from the header

The panel a session's header opens (the workbench's Details tab, DES-076)
starts with coordination and shows the facts available to the session.
Facts without actions are plain text. Progress stays in the conversation.

- **Environment.** The sandbox and where it stands: Isolated (its runs
  lease an instance), Not started (an isolated deployment whose runs have
  not started one, "Starts when a tool needs it"), On this
  server (a `local` or `unisolated` deployment), Checking, or Unreachable
  with Try Again. The sandbox row explains isolation. It offers Open Terminal
  when the session reports isolation or command access. Working files opens
  Workspace and is omitted for a known empty list. Browser, when the session used
  one, opens the Browser tab. The repositories chosen for the session come
  first, then those its pull requests are in, with their branches, each
  linking to GitHub. A chosen repository's second line says what its
  newest run did with it: "Checked out at" and the commit's first seven
  characters, "Not checked out:" and why, or, before any run, the ref it is
  pinned to (`owner/name@ref`).
- **Context.** How full the context was at the latest model call, as a
  percent and a meter (`run.usage.context`). It opens in place to the window
  and model, and what all of the session's answers used: prompt, cached and
  output tokens, model calls and cost. A session that has reported nothing
  says Not reported.
- **Connectors.** How many are connected: the reader's own tool
  credentials (`GET /api/v1/me/credentials`) and the connectors this session
  used that are not theirs, such as GitHub through the workspace's app. It
  opens in place to each, marked Used here, Connected or Not connected,
  and ends with Manage Connectors.
- **Outputs.** What the session saved, each opening in the Workspace pane.
- **Changes.** The files the session's calls wrote with the lines added and
  removed, opening the Changes tab; then each pull request it made or read,
  by its title, its repository and number, its lines, and how its checks
  stand on the head commit (failing with a count, running, passing, no
  checks, or CI unavailable when GitHub cannot be asked). Five show, then
  Show More. A pull request opens on GitHub.

Context and Connectors are rows that open in place, between rules; the
other sections are headed. Rows that leave the console show an external
mark; rows that open a view show a chevron.

**Repository guidance.** When a visible run records repository guidance,
Details names its agent, links the pinned commit and files, and shows each
file's hash on hover. It marks files the runtime cut or skipped and lists
the skills the runtime offered. The existing message trace supplies metadata.
A session without recorded guidance leaves the section out.

The header shows Details, Files, Changes, Terminal, Browser and More Views.
When it folds, Details remains beside the menu, pressed while any workbench
tab is open, and pressing it then closes the pane. The menu adds the other
primary views in the same order, followed by Artifacts and any Background
Tasks. A phone uses the session menu. The pane takes over tab navigation
when the header controls are hidden. See DES-076, DES-088 and DES-089.

The title is the session's menu (Share, Rename, Move to Project, Archive,
Delete), opened from the title with a chevron. Rename edits the title in
place: Enter or leaving the field saves, Escape keeps the old name.

The meta line under the title says the project, then where the session
started by its mark and name, then who sent it, each once and separated by
a middle dot. Who could read it there is in the name's tooltip and read out.
The line has no Item link, and the first message no longer repeats the
origin as a chip under it.

A session takes its title from the message that starts it, as
`runs.SessionTitle`: the first line without the agents and people it tags
at the start (Slack's `<@U…>` markup too), capitalized and cut at a word
under 60 characters. A session that starts with only a greeting ("howdy",
"hi there", "good morning") takes its title from the first later message
that asks for something, unless someone renamed it first.

Terminal and Browser are in the header on every session, a new one
included. Where they cannot open they say why, on hover and read out, and do
nothing when pressed: the Terminal where the deployment runs tools on the
server or the sandbox cannot be reached, the Browser where the session's
agent has no browser (`GET /api/v1/sessions/{id}/browser`). A terminal opened on
a session whose sandbox has not started starts it first with a command that
does nothing, saying Starting environment… and then Environment ready, and
records nothing for the next message; a failure to start says why.

A new private session is set up beside the composer's plus, before its first
message: the image its tools run in (Default, the deployment's own, or one
the workspace added in Settings, Images, `GET /api/v1/sessions/options`) and
the repositories it works in, from those the workspace's GitHub apps may
read (none to ten). Only a ready image may be chosen: one still checking or
failed is listed with why, and the options are read again while an image is
checking, so it can be chosen as soon as it is ready. They go with the first
message (`image` and `repos` on `POST /api/v1/sessions`), are kept on the
session (`session.image`, `session.repos`), and show in the panel's
Environment section. `environment` is no longer taken: a request that sends
it is refused. The pickers sit in the composer's `leading` slot; the composer's
footer layout belongs to #474, and they move to its left footer slot when
that lands.

Evidence: `session-setup.dom.test.tsx` (the pickers, what a new session is started with, the panel showing it, the header saying why Terminal or Browser cannot open, the terminal starting a new session's sandbox); `session-context-panel.dom.test.tsx` (each section, the rows that
open Terminal, Files and Changes, the header's views and More Views, the
keys, the title menu and Rename, the meta line);
`TestSessionTitleDropsLeadingMention`,
`TestSessionTitleSubstantiveFirstMessageKeepsItsTitle`,
`TestSessionTitleGreetingIsRetitledByFirstRequest`,
`TestSessionTitleRenamedSessionIsNeverRetitled`, `TestSessionTitle` and
`TestGreeting`. Seen in Chrome against a local server with a docker (runc)
sandbox, an in-memory GitHub API holding two pull requests and their checks,
and a scripted model that wrote files, ran a command in the sandbox, read
both pull requests and published a file, at 1280x800 and 390x844, light and
dark. The loading and unreachable states were captured with the sandboxes
request held and refused in the browser, since the route reads records and
does not fail when Docker does. Not seen: a session started in Slack (no
Slack client locally), so the meta line was checked in tests only.

test` (`approval-toggle.dom.test.tsx`, `chat.dom.test.tsx`, `ui.test.tsx`);
`cd apps/slack && pnpm test` (`questions.test.tsx`); `packages/renderslack`
`question-cards.test.tsx`. Not run: `pnpm validate:slack` against a real
Slack bench.

### Workflow showcase for the README and guides

| Date | Variant | Source | State |
| --- | --- | --- | --- |
| 2026-12-04 | Workflow-first quickstart | [Docs home](../README.md), [README](https://github.com/urmzd/humagen#render-a-review), [capture recipe](https://github.com/urmzd/humagen/blob/main/showcase/record-github-review.sh) | Pending review |

Keep the recorded release handoff as the product view. Introduce a second, runnable view with the offline GitHub review. Give readers direct paths to local use, integrations, and deployment. Keep Humagen’s mark and guide palette, per DES-094. Regenerate the terminal capture with `sh showcase/record-github-review.sh`.

### Files across sessions

| View | Decision |
| --- | --- |
| Files | Consolidated on 2026-12-10 under the destination now called Library. Older artifact links select the same published version. |
| Library | One sidebar entry, named by `navigation.files` ("Library"), replaces Knowledge and Files at `/files` (`FilesPage.tsx`, `materials.ts`). A search and three filters, Where (Mine, Shared with me, Shared by me, a project), Made by (me, agents, one agent) and Kind (Knowledge or a kind of file), replace the five tabs; each old tab and `/knowledge` open the filter they became. Knowledge, Files and Deliverables are groups, and each item carries a tag for where it lives or who reads it. New Corpus is the header's main action, after Upload File. Connected Sources held no files and opens Connections. Nothing yet ("Nothing here yet") and nothing matching ("Nothing matches", with Clear Filters) read differently. Default personal and organization corpora need server work and are not built. |
| Composer | Put Choose Saved File in the existing plus menu. Show the attachment before sending. |
| Workspace | Use Save to My Files on a selected scratchpad, working file or artifact. Browse Saved Files meets the click and touch target sizes checked by `session-details-files`. |
| Verification | Open a new draft with the selected version. The person sends it when ready. |
