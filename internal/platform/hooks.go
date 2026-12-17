package platform

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/urmzd/humagen-sdk/orchestration/event"
	"github.com/urmzd/humagen-sdk/orchestration/runtime"
	"github.com/urmzd/humagen/pkg/toolprovider"

	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/memory"
	"github.com/urmzd/humagen/pkg/operations"
	"github.com/urmzd/humagen/pkg/projects"
	"github.com/urmzd/humagen/pkg/runs"
	"github.com/urmzd/humagen/pkg/threads"
	"github.com/urmzd/humagen/pkg/usage"
)

// Housekeeping the platform does around a conversation, by asking an agent.
//
// A workspace can name an agent to title conversations and an agent to keep
// each agent's memory. After a turn ends, the platform sends that agent a
// request of its own, as a run with origin "system", and files the answer when
// it comes back. They are ordinary runs: they show on the Runs page, they are
// traced, and they can fail without affecting the conversation they serve.
// Each is read where the turn it serves is, and an agent that lives in a
// project is asked only about the turns there and below.
//
// Both are off until a workspace chooses an agent for them, and neither runs on
// the offline provider, whose answer is a notice and not a title or a fact.
//
// A housekeeping run only answers: it gets none of its agent's tools, calls
// or tool servers, whatever agent holds the job. It is held to the
// workspace's spend and token limits and to the daily housekeeping ceiling
// (housekeeping.go); a job held there does without its model.
const (
	metaHook = "humagen.hook"
	metaFor  = "humagen.for"
	// metaKeepsNotes names the project whose notes the person a turn was
	// for may change, on the turn and on the memory run after it.
	metaKeepsNotes = "humagen.keeps_notes"
	// metaHookTurn is, on a housekeeping run, the turn it is about.
	metaHookTurn = "_humagen.hook.turn"
	// metaHookDay is, on a housekeeping run whose start the day's tally
	// keeps, the UTC date it is kept on (startHousekeeping).
	metaHookDay = "_humagen.hook.day"

	hookTitle  = "title"
	hookMemory = "memory"
	// hookConversation proposes what a turn settled for its conversation's
	// own notes.
	hookConversation = "conversation-memory"
)

// maxTitle bounds a conversation's name.
const maxTitle = 80

const titlePrompt = "Write a title for a conversation that starts with the message below. " +
	"Reply with the title only: at most six words, no quotes, no full stop.\n\nMessage: %s"

const memoryPrompt = "Below is one exchange between a person and the agent %q. " +
	"List what that agent should remember for later conversations: lasting facts about the person, " +
	"their work or their preferences. One per line, at most three lines, each a full sentence. " +
	"Leave out anything that only mattered in this exchange. Reply NONE if there is nothing.\n\n" +
	"Person: %s\n%s: %s"

// conversationMemoryPrompt asks what one exchange settled for the rest of
// its conversation: the agents answering later in it are sent the notes a
// person keeps.
const conversationMemoryPrompt = "Below is one exchange in a conversation, between a person and the agent %q. " +
	"List what anyone answering later in this same conversation should keep in mind: decisions made, " +
	"constraints agreed, open questions, names of things being worked on. One per line, at most three lines, " +
	"each a full sentence. Leave out what the conversation's own text already makes plain and anything " +
	"about the people themselves. Reply NONE if there is nothing.\n\n" +
	"Person: %s\n%s: %s"

// ended acts on a run's ending: it hands the run to this process's endings
// (endings.go), so a fold or a reconcile pass goes on at once, or acts on it
// here when they are not running or are full.
func (p *Platform) ended(ctx context.Context, run runs.Run) {
	if p.endings.add(run) {
		return
	}
	p.endNow(ctx, run)
}

// endNow resumes the durable completion actions for a terminal run.
func (p *Platform) endNow(ctx context.Context, run runs.Run) {
	if p.beforeEnding != nil {
		p.beforeEnding(run)
	}
	completion, err := p.Runs.ClaimCompletion(ctx, run, p.now())
	if err != nil {
		p.log.Error("platform: completion could not be claimed", "run", run.ID, "error", err)
		return
	}
	if completion == nil {
		return
	}
	finished := false
	defer func() {
		if !finished {
			release, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = completion.Release(release)
		}
	}()
	steps := []struct {
		name  string
		apply func() error
	}{
		{"release", func() error {
			if run.Parent == "" {
				if err := p.roomGate.Release(run.Tenant, personOfTag(run.Tag()), run.ID); err != nil {
					return err
				}
			}
			if countsUsage(run) {
				_, _, err := p.Usage.Record(usage.Entry{Kind: usage.Ended, Tenant: run.Tenant, RunID: run.ID, At: run.UpdatedAt})
				return err
			}
			return nil
		}},
		{"output", func() error {
			var err error
			run, err = p.keepOutput(run)
			return err
		}},
		{"operation", func() error { return p.settleRunOperations(ctx, run) }},
		{"usage", func() error { return p.settleUsage(ctx, run) }},
		// A housekeeping run's job keeps it, with what it spent
		// (housekeeping.go).
		{"housekeeping_meter", func() error { return p.meterHousekeepingRun(run) }},
		// And it is listed under its job in Automations › Housekeeping
		// (housekeeping_records.go).
		{"housekeeping_record", func() error { return p.keepHousekeepingRun(run) }},
		{"alerts", func() error { return p.raise(run) }},
		{"online_eval", func() error { return p.scoreOnline(run) }},
		{"skill_test", func() error { return p.recordSkillTest(run) }},
		{"spoken", func() error { return p.speakToSurface(ctx, run) }},
		{"questions", func() error { return p.settleQuestionsOf(run) }},
		{"session_alerts", func() error { return p.settleSessionAlerts(run.Tenant, run.Thread) }},
		{"background", func() error { return p.settleBackgroundRun(ctx, run) }},
		{"cascade", func() error { return p.cascade(ctx, run) }},
		{"answer", func() error { return p.deliverAnswer(ctx, run) }},
		{"listening", func() error { return p.listenOnAnswer(run) }},
		{"followups", func() error {
			if run.Parent != "" {
				return nil
			}
			return p.releaseFollowups(ctx, run.Tenant, run.Thread)
		}},
		{"housekeeping", func() error {
			if IsEvaluation(run) {
				return nil
			}
			switch {
			case run.Origin == runs.OriginSystem:
				return p.fileHook(run)
			case run.Origin == runs.OriginAPI && run.Parent == "" && run.Status == runs.Completed && wire.Meta(run.Tag())[metaBackground] == "":
				// A job on the bus is its group's (system_event_groups.go);
				// the hook returns.
				mode, err := p.dispatchAt(run.Tenant, EventSessionStarted, run.CreatedAt)
				if err != nil {
					return err
				}
				if mode != DispatchBus {
					if err := p.nameAfterTurnHook(ctx, run); err != nil {
						return err
					}
				}
				if err := p.queueSummary(ctx, run); err != nil {
					return err
				}
				mode, err = p.dispatchAt(run.Tenant, EventTurnEnded, run.CreatedAt)
				if err != nil {
					return err
				}
				if mode == DispatchBus {
					return nil
				}
				return p.afterTurn(ctx, run)
			}
			return nil
		}},
	}
	if p.sharedWorkingFiles() {
		steps = append(steps, struct {
			name  string
			apply func() error
		}{"working_files", func() error { return p.releaseWorkingFiles(ctx, run) }})
	}
	// What answers noted for the run is not needed once it has ended, on
	// any process (answer_notes.go).
	steps = append(steps, struct {
		name  string
		apply func() error
	}{"answer_notes", func() error { return p.forgetAnswerNotes(run.Tenant, run.ID) }})
	failed := false
	for _, step := range steps {
		if completion.Done(step.name) {
			continue
		}
		if err := completion.Renew(ctx, p.now()); err != nil {
			p.log.Error("platform: completion lease could not be renewed", "run", run.ID, "error", err)
			return
		}
		if err := step.apply(); err != nil {
			level := slog.LevelError
			if errors.Is(err, errSkillTestWait) || errors.Is(err, errWorkingRunPending) {
				// Bounded by the step itself, which says once when it stops.
				level = slog.LevelDebug
			}
			p.log.Log(ctx, level, "platform: completion action will retry", "run", run.ID, "action", step.name, "error", err)
			failed = true
			continue
		}
		if err := completion.Ack(ctx, step.name); err != nil {
			p.log.Error("platform: completion action could not be acknowledged", "run", run.ID, "action", step.name, "error", err)
			return
		}
	}
	if !failed {
		if err := completion.Finish(ctx); err != nil {
			p.log.Error("platform: completion could not be finished", "run", run.ID, "error", err)
			return
		}
		finished = true
	}
}

// over marks a run ended with change and frees its place under any
// concurrency limit in the one critical section admission takes. A new run
// is then never refused for a place a run that has already ended still held.
//
// A run that ends is told to the watchers of its thread, a session's stream
// among them, which read it again. The ledger can end a run with nothing
// published: one whose every try failed is failed there after its last
// failure, which the runtime reports as one more try (settleFromLedger).
// Without this notice, a watcher that heard only that try learns the run
// ended only when something else writes to the thread, such as the answer's
// delivery or an alert, and that write may be late or may not come at all.
func (p *Platform) over(change func() (runs.Run, bool)) (runs.Run, bool) {
	run, ended := func() (runs.Run, bool) {
		p.admission.Lock()
		defer p.admission.Unlock()
		run, ended := change()
		if ended {
			p.free(run)
		}
		return run, ended
	}()
	if ended && p.Threads != nil {
		p.Threads.Notify(run.Tenant, run.Thread, run.UpdatedAt)
	}
	return run, ended
}

// free gives an ended run's place back. The caller holds p.admission.
func (p *Platform) free(run runs.Run) {
	p.releaseRoom(run)
	if countsUsage(run) {
		p.appendUsage(usage.Entry{Kind: usage.Ended, Tenant: run.Tenant, RunID: run.ID, At: p.now()})
	}
}

// countsUsage reports whether admission counted a run, so its end is counted
// too: every run but housekeeping, and a triage run among housekeeping.
func countsUsage(run runs.Run) bool {
	return run.Origin != runs.OriginSystem || wire.Meta(run.Tag())[metaHook] == hookTriage
}

// afterTurn starts the housekeeping a finished turn calls for.
// privateTurn reports that what a turn said is its conversation's
// participants' alone, for what memory learns from it. A GitHub session is
// private only so the console shows it to the people who asked; what was
// said there is on GitHub, and is remembered as it was before such runs
// were filed: never as anyone's personal memory.
func (p *Platform) privateTurn(run runs.Run) (bool, error) {
	thread, err := p.Threads.Get(run.Tenant, run.Thread)
	if err != nil && !errors.Is(err, threads.ErrNotFound) {
		return false, err
	}
	return err == nil && p.confined(run.Tenant, thread) && !p.onItsGitHubSession(run), nil
}

// afterTurn starts the memory work a finished turn calls for.
func (p *Platform) afterTurn(ctx context.Context, run runs.Run) error {
	stored, err := p.settings.get(run.Tenant)
	if err != nil {
		return err
	}
	cfg := stored.withDefaults()
	cfg.MemoryAgent = ""
	if v := stored.Event(EventTurnEnded); !v.Off {
		cfg.MemoryAgent = v.Agent
	}
	private := false
	if cfg.MemoryAgent != "" {
		if private, err = p.privateTurn(run); err != nil {
			return err
		}
	}
	remember := false
	if cfg.MemoryAgent != "" && private && run.Actor.User != "" && !run.Actor.Bot {
		pref, err := p.Prefs.Get(run.Tenant, run.Actor.User)
		if err != nil {
			return err
		}
		// A turn that reached outside the workspace with tools teaches a
		// person's memory only when they chose it.
		remember = pref.Personal.Remember && (pref.Personal.RememberFromTools || !p.usedOutsideTools(ctx, run))
	}
	tree, err := p.Projects.Read(run.Tenant)
	if err != nil {
		return err
	}
	// What a turn settled is proposed for its session's own notes, in a
	// private session as in a shared one: they are read only by whoever
	// reads the session, and sent only to the runs answering in it. So
	// nothing said in a private thread reaches project memory this way. A
	// thread that is not a session keeps no notes: nothing could list or
	// remove them.
	if cfg.MemoryAgent != "" && run.Thread != "" {
		th, err := p.Threads.Get(run.Tenant, run.Thread)
		if err != nil && !errors.Is(err, threads.ErrNotFound) {
			return err
		}
		if err == nil && th.Session != nil {
			learn, err := p.conversationNotesMayLearn(ctx, run)
			if err != nil {
				return err
			}
			if learn {
				if err := p.startHook(ctx, run, cfg.MemoryAgent, hookConversation, memory.ConversationOwner(run.Thread),
					fmt.Sprintf(conversationMemoryPrompt, run.Agent, clip(run.Text, 4000), run.Agent, clip(run.Answer, 4000))); err != nil {
					return err
				}
			}
		}
	}
	// A person's opt-in to remember how they work creates private proposals,
	// never shared project memory. Review is still required.
	if cfg.MemoryAgent != "" && run.Actor.User != "" && !run.Actor.Bot && private && remember {
		if err := p.startHook(ctx, run, cfg.MemoryAgent, hookMemory, memory.PersonalOwner(run.Actor.User), fmt.Sprintf(memoryPrompt, run.Agent, clip(run.Text, 4000), run.Agent, clip(run.Answer, 4000))); err != nil {
			return err
		}
	}
	// What is said in a private thread is its participants' alone: nothing
	// in it becomes a note anyone else would be sent.
	if cfg.MemoryAgent != "" && !private {
		// Every note is sent to other people's runs, so what a person's
		// own credential reached is not taught at all.
		sensitive, err := p.completionPersonData(ctx, run)
		if err != nil {
			return err
		}
		if sensitive {
			p.log.Info("platform: the memory agent is not asked about a turn that may carry what a person's own credential reached",
				"tenant", run.Tenant, "run", run.ID)
			return nil
		}
		// In a project, what is learned is the project's: every agent and
		// every conversation there shares it. Outside one, it is the agent's.
		owner := run.Agent
		meta := map[string]string{}
		if run.Project != "" && tree.Has(run.Project) {
			owner = memory.ProjectOwner(run.Project)
			if keeps := wire.Meta(run.Tag())[metaKeepsNotes]; keeps != "" {
				meta[metaKeepsNotes] = keeps
			}
		} else if p.agentMemoryOff(run.Tenant, run.Agent) {
			// An agent whose memory is turned off is proposed nothing.
			return nil
		}
		return p.startHook(ctx, run, cfg.MemoryAgent, hookMemory, owner,
			fmt.Sprintf(memoryPrompt, run.Agent, clip(run.Text, 4000), run.Agent, clip(run.Answer, 4000)), meta)
	}
	return nil
}

// conversationNotesMayLearn reports whether the memory agent may be asked
// what a turn settled for its session's notes. A session's notes reach every
// agent answering there, whoever it acts for, so a turn is not taught when
// it, or a turn before it on its branch, acted with a person's own
// credential (completionPersonData) or carried anything private
// (carriesPrivate).
func (p *Platform) conversationNotesMayLearn(ctx context.Context, run runs.Run) (bool, error) {
	sensitive, err := p.completionPersonData(ctx, run)
	if err != nil || sensitive {
		return false, err
	}
	// The same turns completionPersonData reads: the branch, and in a
	// shared thread every turn before it. One that cannot be read counts.
	path, known, err := p.turnsBefore(run)
	if err != nil || !known {
		return false, err
	}
	for _, turn := range path {
		if p.carriesPrivate(ctx, turn) {
			return false, nil
		}
	}
	return true, nil
}

// carriesPrivate reports whether a turn carried anything private: what
// privateTree reads as a person's private context (its own reads with their
// account, its conversation's mark), what privateRun reads (a person's own
// skill or notes pinned on it, a context flag, private context), and a
// person's own sources, as a reviewed summary asks (runNeedsSummary).
func (p *Platform) carriesPrivate(ctx context.Context, turn runs.Run) bool {
	if _, private := p.privateTree(turn.Tenant, turn.ID); private {
		return true
	}
	return p.privateRun(turn) || p.RunUsesPersonalSources(ctx, turn)
}

// mayCarryPersonData reports whether a turn's answer may carry what a
// person's own credential reached. No memory is read by one person alone: an
// agent's notes are sent to every run of that agent, and a project's to every
// run in it and below it, whoever the run acts for. So a turn may carry it
// when it, or any turn before it on its branch, acted for a person and was
// answered by an agent revision granted a person-scoped tool provider. The
// whole branch counts because the next agent is sent the conversation so far,
// and one with no tools of its own can repeat what an earlier turn found.
//
// A turn that answers a person's message in a shared thread, or follows one
// that did, is sent the room up to that message, and the room holds what
// every earlier message's agents answered, whoever those runs acted for. So
// there every turn of the conversation made before it counts as one before
// it, not only its branch.
//
// What cannot be read now counts as such a turn: a branch whose start the
// index no longer holds, a revision or a granted provider that cannot be
// found, and a provider changed since the turn, whose scope then is not kept.
func (p *Platform) mayCarryPersonData(ctx context.Context, run runs.Run) bool {
	sensitive, err := p.completionPersonData(ctx, run)
	return sensitive || err != nil
}

// turnsBefore is a turn and every turn whose words it is sent, oldest first:
// its branch, and in a shared thread every turn of the conversation made
// before it (mayCarryPersonData). known is false when they cannot all be
// read: a branch whose start the index no longer holds, or a run or a
// conversation it cannot find. err is a read that failed and may succeed
// later.
func (p *Platform) turnsBefore(run runs.Run) (path []runs.Run, known bool, err error) {
	path, err = p.Runs.Path(run.Tenant, run.ID)
	if err != nil {
		if errors.Is(err, runs.ErrNotFound) {
			return nil, false, nil
		}
		return nil, false, err
	}
	if len(path) == 0 {
		return nil, false, nil
	}
	if head := path[0]; head.Prev != "" {
		if !strings.HasPrefix(head.Prev, "m-") {
			return nil, false, nil
		}
		room, err := p.Runs.Conversation(run.Tenant, head.Thread)
		if err != nil {
			if errors.Is(err, runs.ErrNotFound) {
				return nil, false, nil
			}
			return nil, false, err
		}
		for _, r := range room {
			if r.CreatedAt.Before(run.CreatedAt) {
				path = append(path, r)
			}
		}
		// Oldest first, as a branch is, so each revision counts from its
		// earliest turn.
		slices.SortStableFunc(path, func(a, b runs.Run) int { return a.CreatedAt.Compare(b.CreatedAt) })
	}
	return path, true, nil
}

// completionPersonData retains uncertainty as an error for durable work. It
// sends nothing while metadata is unavailable and retries after recovery.
func (p *Platform) completionPersonData(ctx context.Context, run runs.Run) (bool, error) {
	path, known, err := p.turnsBefore(run)
	if err != nil {
		return true, err
	}
	if !known {
		// Failing closed keeps this conversation out of shared memory for
		// good. Say so once, so an operator can see why.
		if _, seen := p.unknownTurns.LoadOrStore(run.Tenant+"\x00"+run.Thread, struct{}{}); !seen {
			p.log.Warn("platform: a turn before this one cannot be read, so the conversation is treated as carrying a person's private data and nothing in it is taught to shared memory",
				"tenant", run.Tenant, "thread", run.Thread, "run", run.ID)
		}
		return true, nil
	}
	checked := map[string]bool{}
	for _, turn := range path {
		// A turn that used a tool acting with a person's own account
		// (a person's plugins, a source search), or was told a person's
		// own skill or memory (privateRun), carries what it read, whatever
		// its revision grants.
		if p.privateRun(turn) {
			return true, nil
		}
		// As personCredential reads the actor: a bot or no person is nobody.
		if turn.Actor.Bot || turn.Actor.User == "" {
			continue
		}
		// The earliest turn of a revision is the one a change counts from.
		key := fmt.Sprintf("%s@%d", turn.Agent, turn.Rev)
		if checked[key] {
			continue
		}
		checked[key] = true
		rev, err := p.Catalog().Get(ctx, turn.Tenant, turn.Agent, turn.Rev)
		if err != nil {
			if errors.Is(err, wire.ErrNotFound) {
				return true, nil
			}
			return true, err
		}
		sensitive, err := p.completionPersonGrant(ctx, turn.Tenant, rev.Spec.Tools, turn.CreatedAt)
		if err != nil || sensitive {
			return sensitive, err
		}
	}
	return false, nil
}

// grantsPersonScoped reports whether tools grant a provider that takes each
// person's own credential. A granted provider that cannot be found counts as
// one, and so does one changed after since, when since is set, whose scope
// then is not kept.
func (p *Platform) grantsPersonScoped(ctx context.Context, tenant string, tools []string, since time.Time) bool {
	sensitive, err := p.completionPersonGrant(ctx, tenant, tools, since)
	return sensitive || err != nil
}

func (p *Platform) completionPersonGrant(ctx context.Context, tenant string, tools []string, since time.Time) (bool, error) {
	for _, grant := range tools {
		if grant == ToolSourceSearch {
			return true, nil
		}
		// As orchestration expands a grant: anything else is not a provider's.
		parsed, ok, err := wire.ParseMCPGrant(grant)
		if !ok || err != nil || !toolprovider.ValidName(parsed.Provider) {
			continue
		}
		prov, err := p.ToolProviders.GetProvider(ctx, tenant, parsed.Provider)
		if err != nil {
			if errors.Is(err, toolprovider.ErrNotFound) {
				return true, nil
			}
			return true, err
		}
		if prov.Scope() == toolprovider.ScopePerson || (!since.IsZero() && prov.UpdatedAt.After(since)) {
			return true, nil
		}
	}
	return false, nil
}

func (p *Platform) startHook(ctx context.Context, turn runs.Run, agent, hook, target, prompt string, extra ...map[string]string) error {
	rev, err := p.Catalog().Get(ctx, turn.Tenant, agent, 0)
	if err != nil {
		if !errors.Is(err, wire.ErrNotFound) {
			return err
		}
		p.log.Warn("platform: housekeeping agent is missing", "hook", hook, "agent", agent)
		return nil
	}
	cfg, err := p.settings.get(turn.Tenant)
	if err != nil {
		return err
	}
	if !cfg.AutomationRules.forHook(hook).allows(rev.Spec) {
		p.log.Warn("platform: agent does not meet the automation requirements", "hook", hook, "agent", agent)
		return nil
	}
	if rev.Spec.Provider == "offline" && !p.cfg.OfflineHooks {
		return nil
	}
	// The run is read where the turn is, so an agent that lives in a project
	// is asked only about the turns there and below. Everyone who reads such
	// a turn reads the project the agent lives in, so its run is never shown
	// to someone who may not read the agent. It runs as the agent's own name,
	// whatever spelling the settings hold.
	agent = rev.Spec.Name
	tree, err := p.Projects.Read(turn.Tenant)
	if err != nil {
		return err
	}
	if home, homed := tree.Home(agent); homed && home != projects.Root && !onChain(tree, turn.Project, home) {
		return nil
	}
	// A hook done again, as a turn's completion is when a later step fails,
	// joins the run it already started: that run is not started or counted
	// again.
	id := fmt.Sprintf("sys-%s-%s", hook, turn.ID)
	// A group in shadow records the run it would start, and starts nothing
	// (system_event_groups.go).
	if starts := shadowing(ctx); starts != nil {
		starts.ids = append(starts.ids, runtime.RunID(turn.Tenant, id))
		return nil
	}
	if _, err := p.Runs.Get(turn.Tenant, runtime.RunID(turn.Tenant, id)); err == nil {
		return nil
	}
	// Triage is admitted under the limits like any run (alert_triage.go);
	// every other job is held here, before it starts.
	// The start is kept as it is let through, and given back if the run
	// does not start, or if another call started it first.
	release := func() {}
	day := ""
	if job := jobOfHook(hook); capped(job) {
		var why string
		if why, day, release = p.startHousekeeping(turn.Tenant, turn.Project, agent, job); why != "" {
			p.log.Info("platform: housekeeping is held, so the job does without its model", "tenant", turn.Tenant, "hook", hook, "turn", turn.ID, "why", why)
			return nil
		}
	}
	// Every housekeeping run only answers: no tool of its agent's is
	// offered (operations.MetaTools, an empty list), and skills pinned on
	// it can only narrow that.
	contextMeta := map[string]string{operations.MetaTools: "[]"}

	for _, key := range []string{MetaPersonalMemoryContext, MetaPrivateLibraryContext} {
		if wire.Meta(turn.Tag())[key] == "true" {
			contextMeta[key] = "true"
		}
	}

	if _, personal := memory.OwnerPerson(target); personal {
		contextMeta["_humagen.context.personal_memory"] = "true"
	}
	if day != "" {
		contextMeta[metaHookDay] = day
	}
	_, started, err := p.invoke(ctx, wire.NewEvent(wire.Raise{
		ID:     id,
		Tenant: turn.Tenant,
		Agent:  agent,
		Origin: runs.OriginSystem,
		Actor:  event.Actor{ID: "system:" + hook, Display: "platform " + hook, Bot: true},
		// The housekeeping run is sent the turn's words, so it is read
		// where the turn is: in its project and its conversation.
		Context: hookMeta(hook, target, append([]map[string]string{{metaPlaceProject: turn.Project, metaPlaceThread: turn.Thread, metaHookTurn: turn.ID}, contextMeta}, extra...)...),
		Text:    prompt,
	}))
	if err != nil || !started {
		release()
	}
	return err
}

// hookMeta is what a housekeeping run carries: which hook it is, what it is
// for, and whatever else the turn passes on.
func hookMeta(hook, target string, extra ...map[string]string) map[string]string {
	meta := map[string]string{metaHook: hook, metaFor: target}
	for _, m := range extra {
		for k, v := range m {
			meta[k] = v
		}
	}
	return meta
}

// fileHook puts a housekeeping run's answer where it belongs. The answer is a
// model's words about text a person supplied, so it is treated as untrusted:
// trimmed to one line, bounded, and stored only as a title or as notes people
// can read and remove.
func (p *Platform) fileHook(run runs.Run) error {
	meta := wire.Meta(run.Tag())
	switch meta[metaHook] {
	case hookApproval:
		// An approval run that failed still says so: its question is left
		// for a person, and the hand-off is audited.
		return p.fileApproval(context.Background(), run)
	case hookTriage:
		// A triage run that failed leaves the rules' suggestion, with a note.
		return p.fileTriage(run)
	}
	if run.Status != runs.Completed {
		return nil
	}
	target := meta[metaFor]
	switch meta[metaHook] {
	case hookTitle:
		if title := oneLine(run.Answer, maxTitle); title != "" {
			return p.Runs.SetTitleChecked(run.Tenant, target, title)
		}
	case hookHistory:
		return p.fileSummary(run, target)
	case hookMemory, hookConversation:
		kept := 0
		var proposed []memory.Note
		_, personal := memory.OwnerPerson(target)
		_, projectMemory := memory.OwnerProject(target)
		_, conversation := memory.OwnerConversation(target)
		if meta[metaHook] == hookConversation && !conversation || meta[metaHook] == hookMemory && conversation {
			// Each hook writes only where it is for.
			return nil
		}
		if conversation {
			// A session deleted since the turn keeps nothing: filing would
			// bring back the tree its deletion removed.
			thread, _ := memory.OwnerConversation(target)
			th, err := p.Threads.Get(run.Tenant, thread)
			if err != nil || th.Session == nil {
				return nil
			}
			// What the turn carried is checked again before anything is
			// kept: a private result or person data found since it ended
			// keeps it out of the session's notes.
			turn, err := p.Runs.Get(run.Tenant, meta[metaHookTurn])
			if err != nil {
				return nil
			}
			learn, err := p.conversationNotesMayLearn(context.Background(), turn)
			if err != nil {
				return err
			}
			if !learn || p.RunRequiresReviewedSummary(context.Background(), turn, p.RunPlace(run.Tenant, turn).Project) {
				p.log.Info("platform: a session's proposed notes were not kept: the turn carried private context", "tenant", run.Tenant, "run", turn.ID)
				return nil
			}
		}
		if _, agent, isAgent := memory.OwnerAgent(target); isAgent && p.agentMemoryOff(run.Tenant, agent) {
			// Turned off since the turn: nothing is proposed for it.
			return nil
		}
		cfg, err := p.settings.get(run.Tenant)
		if err != nil {
			return err
		}
		unasked := !personal && !projectMemory && cfg.withDefaults().MemoryAutoApprove && p.mayKeepUnasked(run.Tenant, target, meta[metaKeepsNotes])
		for _, line := range strings.Split(run.Answer, "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.EqualFold(strings.Trim(line, ".-* "), "none") || kept == 3 {
				continue
			}
			if utf8.RuneCountInString(line) > memory.MaxChars {
				continue
			}
			// A proposal waits for a person unless the workspace chose
			// otherwise; for a project's notes, unless the turn was one
			// of its owners' as well; and always for the workspace's
			// and a company project's notes, which need projects:govern.
			// Text that carries personal data is not kept at all.
			status := memory.Pending
			if unasked {
				status = memory.Approved
			}
			if note, err := p.Memory.Add(run.Tenant, target, line, memory.Consolidated, status, run.ID, run.UpdatedAt); err == nil {
				kept++
				if status == memory.Pending {
					proposed = append(proposed, note)
				}
			} else {
				if !errors.Is(err, memory.ErrInvalid) && !errors.Is(err, memory.ErrSensitive) {
					return err
				}
				p.log.Info("platform: a proposed memory was not kept", "agent", target, "reason", err)
			}
		}
		// A conversation's proposals wait in its Memory, where the people
		// who read it decide them; the inbox reaches people who may not.
		if !personal && !conversation {
			return p.inboxMemoryCompletion(run, target, proposed)
		}
	}
	return nil
}

// oneLine reduces text to its first line, without wrapping quotes, bounded.
func oneLine(text string, limit int) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	line = strings.Trim(strings.Join(strings.Fields(line), " "), "\"'`.")
	return clip(line, limit)
}

// clip shortens text to a limit in bytes, on a rune boundary.
func clip(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	for limit > 0 && s[limit]&0xC0 == 0x80 {
		limit--
	}
	return strings.TrimSpace(s[:limit])
}
