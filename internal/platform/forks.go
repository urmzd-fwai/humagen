package platform

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/urmzd/humagen/pkg/audit"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/locks"
	"github.com/urmzd/humagen/pkg/runs"
	"github.com/urmzd/humagen/pkg/threads"
)

// ForkInput chooses a saved branch point and routing for future messages.
type ForkInput struct {
	Sources *[]string `json:"sources,omitempty"`
	Through string    `json:"through"`
	Title   string    `json:"title,omitempty"`
	Agents  []string  `json:"agents,omitempty"`
	Mode    string    `json:"mode,omitempty"`
}

// ForkThread saves passive history. It does not invoke any agent or copy actions.
func (p *Platform) ForkThread(ctx context.Context, who auth.Principal, id string, in ForkInput) (threads.Thread, error) {
	ctx, unlockThread, err := p.lockThreadFor(ctx, who.Tenant, id, locks.Shared)
	if err != nil {
		return threads.Thread{}, err
	}
	defer unlockThread()
	source, err := p.ThreadRecord(who.Tenant, id)
	if err != nil || !p.SeesThread(who, id) {
		return threads.Thread{}, threads.ErrNotFound
	}
	if _, _, _, _, err := p.author(who, nil); err != nil {
		return threads.Thread{}, err
	}
	person, err := p.poster(who, nil)
	if err != nil {
		return threads.Thread{}, err
	}
	if err = p.MayPost(person, Place{Project: source.Project, Thread: id}); err != nil {
		return threads.Thread{}, err
	}
	// A fork of a continuation keeps what it carries, so it is started only
	// as a continuation is (ContinueImport).
	if importHistoryCut(source, p.Settings(who.Tenant)) {
		return threads.Thread{}, ErrImportNoHistory
	}
	agents, mode, err := p.checkRouting(ctx, who.Tenant, source.Project, in.Agents, in.Mode, p.Seer(who).Agent)
	if err != nil {
		return threads.Thread{}, err
	}
	if in.Sources == nil && source.Fork != nil && source.Fork.Sources != nil {
		names := slices.Clone(*source.Fork.Sources)
		in.Sources = &names
	}
	if in.Sources != nil {
		if len(*in.Sources) > 16 || len(p.Seer(who).Sources(*in.Sources)) != len(*in.Sources) {
			return threads.Thread{}, fmt.Errorf("%w: selected sources are not available", threads.ErrInvalid)
		}
		known := map[string]bool{}
		sources, err := p.Knowledge.List(who.Tenant)
		if err != nil {
			return threads.Thread{}, err
		}
		for _, source := range sources {
			known[source.Name] = true
		}
		for _, name := range *in.Sources {
			if !known[name] || !p.SourceVisible(who, name) {
				return threads.Thread{}, threads.ErrNotFound
			}
		}
	}
	history, err := p.forkHistory(ctx, who, source, in.Through, source.Project)
	if err != nil {
		return threads.Thread{}, err
	}
	now := p.now()
	attempt, err := p.BeginAudit(who, audit.Change{Action: "conversation.fork", Resource: "conversation", Scope: "personal", Subject: who.Subject, ID: id, Project: source.Project, Thread: id, After: map[string]string{"through": in.Through}})
	if err != nil {
		return threads.Thread{}, err
	}
	// A fork of a conversation continued from an imported one keeps its
	// imported origin: its context, ahead of the fork's own history, and
	// the rule that its readers still see the origin source.
	result, err := p.Threads.Create(who.Tenant, threads.Thread{Project: source.Project, Channel: source.Channel, Title: in.Title, Visibility: threads.Private, CreatedBy: person.Subject, Agents: agents, Mode: mode, Fork: &threads.Fork{Sources: in.Sources, SourceThread: id, Through: in.Through, By: person.Subject, At: now, Context: history}, Import: source.Import}, now)
	_ = attempt.Finish(err)
	return result, err
}

// MaxForksListed caps one listing of a conversation's forks.
const MaxForksListed = 50

// ForkSummary is one fork of a conversation at a glance. It never carries the
// fork's saved history: that is read with the fork itself.
type ForkSummary struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Through   string    `json:"through"`
	At        time.Time `json:"at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// ForksOf lists the forks of a conversation the reader may read, the most
// recently active first, at most MaxForksListed. A fork is private to whoever
// started it, so this is the reader's own way back to theirs: an archived
// fork and a read-only archive are left out. It answers ErrNotFound for a
// conversation the reader does not see.
func (p *Platform) ForksOf(who auth.Principal, id string) ([]ForkSummary, error) {
	if _, err := p.ThreadRecord(who.Tenant, id); err != nil || !p.SeesThread(who, id) {
		return nil, threads.ErrNotFound
	}
	found, err := p.Threads.Records(who.Tenant, func(th threads.Thread) bool {
		// A side thread is listed with the session's children, to its
		// starter alone, not as a fork.
		return th.Fork != nil && th.Fork.SourceThread == id && th.Archive == nil && !th.ReadOnly && !threads.Side(th)
	})
	if err != nil {
		return nil, err
	}
	seer := p.Seer(who)
	out := []ForkSummary{}
	for _, th := range found {
		if seer.Place(Place{Project: th.Project, Thread: th.ID}) {
			out = append(out, ForkSummary{ID: th.ID, Title: th.Title, Through: th.Fork.Through, At: th.Fork.At, UpdatedAt: th.UpdatedAt})
		}
	}
	slices.SortFunc(out, func(a, b ForkSummary) int {
		if n := b.UpdatedAt.Compare(a.UpdatedAt); n != 0 {
			return n
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out[:min(len(out), MaxForksListed)], nil
}

// BringBackInput selects an outcome. Text, if present, is the caller's edit.
type BringBackInput struct {
	Run  string `json:"run"`
	Text string `json:"text,omitempty"`
}

// BringBackResult posts one explicit human message, with no tag interpretation,
// tool execution, pending approvals or automatic agent invocation.
func (p *Platform) BringBackResult(ctx context.Context, who auth.Principal, id string, in BringBackInput) (threads.Message, error) {
	fork, err := p.ThreadRecord(who.Tenant, id)
	if err != nil || !p.SeesThread(who, id) || fork.Fork == nil {
		return threads.Message{}, threads.ErrNotFound
	}
	run, err := p.Runs.Get(who.Tenant, in.Run)
	if err != nil || run.Thread != id || run.Status != runs.Completed || !p.Seer(who).Run(run) {
		return threads.Message{}, threads.ErrNotFound
	}
	ctx, unlockThread, err := p.lockThreadFor(ctx, who.Tenant, fork.Fork.SourceThread, locks.Shared)
	if err != nil {
		return threads.Message{}, err
	}
	defer unlockThread()
	parent, err := p.ThreadRecord(who.Tenant, fork.Fork.SourceThread)
	if err != nil || !p.SeesThread(who, parent.ID) {
		return threads.Message{}, threads.ErrNotFound
	}
	if threads.Side(fork) {
		// Recheck ordinary access after acquiring the parent lock. A
		// governed read does not confer the authority to release a result.
		view := p.Seer(who).Ordinary()
		if !view.Session(id) || !view.Session(parent.ID) {
			return threads.Message{}, threads.ErrNotFound
		}
		// Only the owner can author a release. An omitted summary must
		// never turn into the raw answer, which can contain machine output.
		if who.Kind != auth.User || who.Subject != fork.CreatedBy || strings.TrimSpace(in.Text) == "" {
			return threads.Message{}, fmt.Errorf("%w: only the side thread owner can post a summary", ErrForbidden)
		}
	}
	if p.RunRequiresReviewedSummary(ctx, run, parent.Project) &&
		(!threads.Side(fork) || strings.TrimSpace(in.Text) == strings.TrimSpace(run.Answer)) {
		return threads.Message{}, fmt.Errorf("%w: private-context results require a reviewed summary", ErrForbidden)
	}
	if _, _, _, _, err := p.author(who, nil); err != nil {
		return threads.Message{}, err
	}
	person, err := p.poster(who, nil)
	if err != nil {
		return threads.Message{}, err
	}
	if err = p.MayPost(person, Place{Project: parent.Project, Thread: parent.ID}); err != nil {
		return threads.Message{}, err
	}
	text := in.Text
	if text == "" {
		text = run.Answer
	}
	if threads.Side(fork) {
		// A side thread is its starter's alone: what they post back names
		// the agent, and nothing the others cannot open.
		text = "From a side thread with " + run.Agent + ":\n\n" + text
	} else {
		text = "Result brought back from " + id + " (" + run.Agent + ", " + run.ID + "):\n\n" + text
	}
	if err = threads.CheckText(text); err != nil {
		return threads.Message{}, err
	}
	if err = p.posts.take(who.Tenant, person.Subject, parent.Project, p.now()); err != nil {
		return threads.Message{}, err
	}
	if _, err = p.recordOf(who.Tenant, parent.ID, p.claimant(person, parent.Project)); err != nil {
		return threads.Message{}, err
	}
	prev, err := p.prevOf(who.Tenant, parent, "")
	if err != nil {
		return threads.Message{}, err
	}
	after := map[string]string{"fork": id, "run": run.ID}
	if threads.Side(fork) {
		after = map[string]string{"source": "side_thread"}
	}
	attempt, err := p.BeginAudit(who, audit.Change{Action: "conversation.bring_back", Resource: "conversation", ID: parent.ID, Project: parent.Project, Thread: parent.ID, After: after})
	if err != nil {
		return threads.Message{}, err
	}
	m, _, err := p.Threads.Post(who.Tenant, parent.ID, threads.Message{By: person.Subject, Name: p.NameOf(who.Tenant, person.Subject), Text: text, Prev: prev, Via: threads.ViaConsole}, p.now())
	_ = attempt.Finish(err)
	return m, err
}

// forkSourcesVisible checks every source without recursive Place calls. The
// callback grants ordinary access or records each governed read as usual.
// A conversation continued from an imported one, and each fork above it,
// is seen only by a reader who still sees the source it was imported from
// (importSourceVisible).
func (s *Seer) forkSourcesVisible(at Place, direct func(Place) bool) bool {
	seen := map[string]bool{}
	for depth := 0; at.Thread != ""; depth++ {
		if depth > threads.MaxForkDepth || seen[at.Thread] {
			return false
		}
		seen[at.Thread] = true
		th, err := s.record(at.Thread)
		if err != nil {
			// A lifecycle notice can precede the run index. Only recorded
			// threads can carry fork history; retain the ordinary read rule
			// for unrecorded conversations and their early events.
			return true
		}
		if th.Import != nil && !s.importSourceVisible(th.Import) {
			return false
		}
		if th.Fork == nil {
			return true
		}
		parent, err := s.p.ThreadRecord(s.who.Tenant, th.Fork.SourceThread)
		if err != nil {
			return false
		}
		at = Place{Project: parent.Project, Thread: parent.ID}
		if !direct(at) {
			return false
		}
	}
	return true
}

// forkSeed preserves immutable history inside the same fenced, untrusted
// transcript used for live turns. Snapshot text is never interpreted as tags.
func forkSeed(th threads.Thread) []threads.Turn {
	if th.Fork == nil {
		return nil
	}
	out := make([]threads.Turn, 0, len(th.Fork.Context))
	for i, c := range th.Fork.Context {
		out = append(out, threads.AnnouncementTurn(threads.Announcement{ID: fmt.Sprintf("fork-%d", i), Kind: c.Kind, By: c.By, Name: c.Name, Subject: "Read-only fork context", Text: strings.TrimSpace(c.Text), At: c.At}))
	}
	return out
}

// forkSourceSelection returns a fresh optional allowlist for an admitted run.
func (p *Platform) forkSourceSelection(tenant, thread string) *[]string {
	th, err := p.ThreadRecord(tenant, thread)
	if err != nil || th.Fork == nil || th.Fork.Sources == nil {
		return nil
	}
	names := slices.Clone(*th.Fork.Sources)
	return &names
}

// forkHistory is the passive snapshot used by interactive forks and read-only
// project archives. The caller holds the source placement lock.
func (p *Platform) forkHistory(ctx context.Context, who auth.Principal, source threads.Thread, through, destination string) ([]threads.ForkTurn, error) {
	history, _, err := p.forkHistoryOf(ctx, who, source, through, destination, false)
	return history, err
}

// forkHistoryOf is forkHistory. For a side thread (side), it keeps the
// newest turns that fit a fork's bounds (threads.MaxForkTurns,
// threads.MaxForkBytes) where forkHistory refuses a longer history, and
// reports how many it left out; and a turn that used private context is
// carried when it is the opener's own, since the side thread is theirs
// alone. Every run is carried as the reader is shown it where the
// conversation lives now (ShownRun).
func (p *Platform) forkHistoryOf(ctx context.Context, who auth.Principal, source threads.Thread, through, destination string, side bool) ([]threads.ForkTurn, int, error) {
	if err := p.checkForkDepth(who.Tenant, source); err != nil {
		return nil, 0, err
	}
	var turns []threads.Turn
	if strings.HasPrefix(through, "m-") {
		message, err := p.Threads.Message(who.Tenant, source.ID, through)
		if err != nil {
			return nil, 0, threads.ErrNotFound
		}
		turns = append(p.roomBefore(who.Tenant, source, message), threads.MessageTurn(message))
	} else {
		run, err := p.Runs.Get(who.Tenant, through)
		if err != nil || run.Thread != source.ID || !p.Seer(who).Run(run) {
			return nil, 0, threads.ErrNotFound
		}
		if !run.Status.Terminal() {
			return nil, 0, fmt.Errorf("%w: fork from a completed turn", threads.ErrInvalid)
		}
		path, err := p.Runs.Path(who.Tenant, run.ID)
		if err != nil {
			return nil, 0, threads.ErrNotFound
		}
		turns = p.branchBefore(who.Tenant, source, path)
	}
	// A fork's history goes to runs the forker asks for: an answer that
	// used someone else's own account is a note there (withheld).
	turns = p.withheld(who.Tenant, turns, who.Subject)
	history := []threads.ForkTurn{}
	seer := p.Seer(who)
	for _, turn := range turns {
		switch {
		case turn.Message != nil:
			m := turn.Message
			if m.Thread != source.ID {
				return nil, 0, threads.ErrNotFound
			}
			history = append(history, threads.ForkTurn{Kind: threads.Person, By: m.By, Name: m.Name, Text: m.Text, At: m.At})
		case turn.Run != nil:
			if turn.Run.Thread != source.ID {
				return nil, 0, threads.ErrNotFound
			}
			if !seer.Run(*turn.Run) {
				continue
			}
			if p.RunRequiresReviewedSummary(ctx, *turn.Run, destination) {
				switch {
				case !side:
					return nil, 0, fmt.Errorf("%w: private-context results require a reviewed summary", threads.ErrInvalid)
				case runs.AskedBy(*turn.Run) != who.Subject:
					return nil, 0, fmt.Errorf("%w: a turn here used another person's private context, which is theirs to share; it is not carried into your side thread", threads.ErrInvalid)
				}
			}
			shown := p.ShownRun(who.Tenant, *turn.Run)
			r := &shown
			if !r.Status.Terminal() {
				continue
			}
			if r.Message == "" {
				by, kind := runs.AskedBy(*r), threads.Person
				if by == "" {
					by, kind = "system", threads.System
				}
				history = append(history, threads.ForkTurn{Kind: kind, By: by, Text: r.Text, At: r.CreatedAt})
			}
			history = append(history, threads.ForkTurn{Kind: threads.Agent, By: r.Agent, Text: threads.PassiveReply(*r), At: r.CreatedAt})
		case turn.Announcement != nil:
			ann := turn.Announcement
			history = append(history, threads.ForkTurn{Kind: ann.Kind, By: ann.By, Name: ann.Name, Text: ann.Text, At: ann.At})
		}
		if len(history) > threads.MaxForkTurns && !side {
			return nil, 0, fmt.Errorf("%w: fork history exceeds %d turns", threads.ErrInvalid, threads.MaxForkTurns)
		}
	}
	if side {
		kept := newestFitting(history)
		return kept, len(history) - len(kept), nil
	}
	return history, 0, nil
}

// newestFitting is the newest turns of a history that fit a fork's bounds.
func newestFitting(history []threads.ForkTurn) []threads.ForkTurn {
	start, size := len(history), 0
	for start > 0 && len(history)-start < threads.MaxForkTurns {
		t := history[start-1]
		if size += len(t.Text) + len(t.By) + len(t.Name); size > threads.MaxForkBytes {
			break
		}
		start--
	}
	return history[start:]
}

func (p *Platform) checkForkDepth(tenant string, source threads.Thread) error {
	parent := source
	for depth := 1; parent.Fork != nil; depth++ {
		if depth >= threads.MaxForkDepth {
			return fmt.Errorf("%w: fork lineage is at most %d deep", threads.ErrInvalid, threads.MaxForkDepth)
		}
		next, err := p.ThreadRecord(tenant, parent.Fork.SourceThread)
		if err != nil {
			return threads.ErrNotFound
		}
		parent = next
	}
	return nil
}

// Passive inherited context cannot be published as an independent raw history:
// a fork's, and an imported conversation's a continuation holds. A reviewed
// summary deliberately copies only the person's selected text.
type forkPublicationGuard struct{ p *Platform }

func (g forkPublicationGuard) ConversationOperationsSettled(tenant, thread string) bool {
	th, err := g.p.Threads.Get(tenant, thread)
	return err == nil && !th.ReadOnly && (th.Fork == nil || len(th.Fork.Context) == 0) && th.Import == nil
}
