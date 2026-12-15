package platform

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/alerts"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/evals"
	"github.com/urmzd/humagen/pkg/projects"
	"github.com/urmzd/humagen/pkg/spec"
)

// Workspace maintenance notices what could be better in a workspace and tells
// the person who can act, as a suggestion (RFC 0019): an alert of kind
// suggestion, Low, with no session, raised by key with Engine.Raise. It calls
// no model and writes nothing but alerts and dismissals. A suggestion applies
// nothing: its action opens the page that does the job, and that page's own
// control and permission act there.
//
// A pass decides, for each key it looks at, whether a suggestion should be
// open, and makes it so:
//
//   - a cause it finds raises one, unless a dismissal of the key holds it back
//     (the kind decides what returns it), or its recipient already has
//     maxOpenEach open, or the workspace maxOpenAll;
//   - an open one whose cause is gone is resolved as Done, by the entry agent;
//   - an open one whose count or recipient changed is restated;
//   - one open for suggestionLife expires: it is resolved, and its key is
//     kept quiet as for a dismissal;
//   - a kind the workspace's settings turn off has its open ones resolved.
//
// A pass for one target runs in the background after the write that gave it
// cause (a rating with a reason, a failed online check, a decided
// candidate), so it never slows or fails that write. The leader passes over
// every workspace every maintainEvery. One workspace's passes in one process
// take turns.
//
// A kind of suggestion is a suggester: what a pass over a workspace looks at,
// what one target needs now, and when a dismissed key returns. A later kind
// adds a suggester and its name in spec.SuggestionKinds.

const (
	// suggestionPrefix starts a suggestion's key: suggestion/<kind>/<target>,
	// such as suggestion/agent.flagged/humagen-writer.
	suggestionPrefix = "suggestion/"
	// maintainEvery is how often the leader passes over every workspace.
	maintainEvery = 15 * time.Minute
	// maintainTimeout bounds one pass for one target.
	maintainTimeout = time.Minute
	// suggestionLife is how long a suggestion stays open before it expires.
	suggestionLife = 28 * 24 * time.Hour
	// maxOpenEach and maxOpenAll cap the open suggestions of one recipient,
	// a person or a role, and of one workspace.
	maxOpenEach = 3
	maxOpenAll  = 20
	// maxMaintainedAgents bounds the agents a pass over a workspace reads.
	maxMaintainedAgents = 200
	// maxFlaggedCandidates and maxFlaggedChecks bound what agent.flagged
	// counts of one agent: its newest rated-down answers and its check results.
	maxFlaggedCandidates = 200
	maxFlaggedChecks     = 200
	// flaggedWindow is how far back a failed check counts.
	flaggedWindow = 7 * 24 * time.Hour
	// failedCheck is what agent.flagged calls an answer that failed its
	// online checks, in a suggestion's counts by reason.
	failedCheck = "Failed check"
)

// Suggestions is whether workspace maintenance raises suggestions in a
// workspace, and which kinds it leaves out (workspace.suggestions). Settings
// always hold it: a workspace that never set it has every kind on.
type Suggestions struct {
	// Enabled turns every kind on or off.
	Enabled bool `json:"enabled"`
	// Off names the kinds that are not raised (spec.SuggestionKinds).
	Off []string `json:"off"`
}

// DefaultSuggestions is every kind on.
func DefaultSuggestions() *Suggestions { return &Suggestions{Enabled: true, Off: []string{}} }

// validate refuses a kind there is not, or one named twice.
func (s *Suggestions) validate() error {
	if s == nil {
		return nil
	}
	if err := spec.CheckSuggestionKinds(s.Off); err != nil {
		return fmt.Errorf("%w: suggestions.%w", ErrSettings, err)
	}
	return nil
}

// on reports whether a kind is raised. Settings that hold none have every
// kind on.
func (s *Suggestions) on(kind string) bool {
	return s == nil || s.Enabled && !slices.Contains(s.Off, kind)
}

// workspaceMaintenance is what one process keeps for maintenance.
type workspaceMaintenance struct {
	// running counts the passes going on, which WaitMaintenance waits for.
	running sync.WaitGroup
	// locks has one workspace's passes take turns.
	locks threadLocks
	// waiting holds, by workspace, kind and target, the pass after a write
	// that waits for its turn (maintainSoon).
	waiting sync.Map
	// noAdmin holds the workspaces told once that role:admin names nobody.
	noAdmin sync.Map
	// broken, when set, fails every pass. Only tests set it.
	broken atomic.Pointer[error]
	// passing, when set, is told when a pass over a workspace begins, and
	// what it returns when the pass ends. Only tests set it.
	passing func(tenant string) (done func())
	// housekeeping is where housekeeping's tallies are kept
	// (housekeeping.go).
	housekeeping housekeepingMeter
	// heldDays holds, by workspace/date, why the day's ceiling held
	// housekeeping when the day's tally could not keep it. Only today's
	// are kept.
	heldDays sync.Map
}

// WaitMaintenance returns once every pass of workspace maintenance going on
// has finished.
func (p *Platform) WaitMaintenance() { p.maintenance.running.Wait() }

// suggestion is what a pass wants open for one key.
type suggestion struct {
	kind, key string
	// who is whom it is for: a person's subject, or role:admin.
	who string
	// alert is the suggestion as it is raised, or restated when open.
	alert alerts.Alert
	// count is how many answers or things it rests on, and oldest and
	// newest when the evidence for it was given: the caps rank by count,
	// then by age, and agent.flagged returns a dismissed key only on
	// evidence newer than the dismissal.
	count          int
	oldest, newest time.Time
}

// suggester is one kind of suggestion.
type suggester interface {
	// kind is the kind's name, as settings and keys write it.
	kind() string
	// targets are what a pass over the workspace looks at, bounded by the
	// kind.
	targets(ctx context.Context, tenant string) ([]string, error)
	// find is what a target needs now: a suggestion, or false for none.
	find(ctx context.Context, tenant, target string) (suggestion, bool, error)
	// returns reports whether a key a person dismissed with d is raised
	// again for s. A kind that never returns one keeps it quiet until the
	// dismissal is dropped, after alerts.DismissalLife.
	returns(s suggestion, d alerts.Dismissal) bool
}

// suggesters are the kinds of suggestion, one for each of
// spec.SuggestionKinds.
func (p *Platform) suggesters() []suggester {
	return []suggester{flaggedAnswers{p}, unusedAgents{p}, unmanagedAgents{p}, weeklyUpdates{p}, skillProposals{p}}
}

func suggestionKey(kind, target string) string { return suggestionPrefix + kind + "/" + target }

// suggestionParts are the kind and the target a suggestion's key names.
func suggestionParts(key string) (kind, target string) {
	rest, _ := strings.CutPrefix(key, suggestionPrefix)
	kind, target, _ = strings.Cut(rest, "/")
	return kind, target
}

// isSuggestion reports whether an alert is a suggestion, which only its
// recipients read: no list for anyone else names it.
func isSuggestion(a alerts.Alert) bool { return a.Kind == alerts.Suggestion }

// recipientOf is whom an open suggestion is for, as the caps count them.
func recipientOf(a alerts.Alert) string { return strings.Join(a.Who, ",") }

// maintainSoon runs a pass for one target of a kind in the background, after
// the write that gave it cause. A pass that fails is logged: it never fails
// that write, and the leader's next pass tries again.
//
// At most one pass waits for each target: a write that finds one waiting
// leaves it to that pass, which has not read anything yet. So a burst of
// ratings costs one pass going and one waiting, not one each.
func (p *Platform) maintainSoon(tenant string, k suggester, target string) {
	if tenant == "" || target == "" {
		return
	}
	waiting := tenant + "\x00" + k.kind() + "\x00" + target
	if _, queued := p.maintenance.waiting.LoadOrStore(waiting, struct{}{}); queued {
		return
	}
	p.maintenance.running.Add(1)
	go func() {
		defer p.maintenance.running.Done()
		lock := p.maintenance.locks.of(tenant, "")
		lock.Lock()
		defer lock.Unlock()
		// From here a new write queues the next pass.
		p.maintenance.waiting.Delete(waiting)
		// The pass's time starts once it has its turn.
		ctx, cancel := context.WithTimeout(context.Background(), maintainTimeout)
		defer cancel()
		if err := p.maintainHeld(ctx, tenant, k, target); err != nil {
			p.log.Warn("platform: a suggestion could not be brought up to date; the next pass tries again", "tenant", tenant, "kind", k.kind(), "target", target, "error", err)
		}
	}()
}

// maintainHeld is one pass for one target of a kind, by a caller holding
// the workspace's maintenance lock.
func (p *Platform) maintainHeld(ctx context.Context, tenant string, k suggester, target string) error {
	if err := p.maintenanceBroken(); err != nil {
		return err
	}
	ctx = withActivity(ctx)
	cfg := p.Settings(tenant).Suggestions
	key := suggestionKey(k.kind(), target)
	var want []suggestion
	if cfg.on(k.kind()) {
		s, found, err := k.find(ctx, tenant, target)
		if errors.Is(err, errUndecided) {
			// The leader's pass decides it, or leaves it as it is.
			return nil
		}
		if err != nil {
			return err
		}
		if found {
			want = append(want, s)
		}
	}
	all, err := p.Alerts.Alerts(tenant)
	if err != nil {
		return err
	}
	return p.settleSuggestions(tenant, cfg, all, want, func(have string) bool { return have == key })
}

// runWorkspaceMaintenance is the leader's loop: a pass over every workspace
// every maintainEvery. Passes after a write keep a suggestion current
// between them.
func (p *Platform) runWorkspaceMaintenance(ctx context.Context) error {
	tick := time.NewTicker(maintainEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
		p.maintenance.running.Add(1)
		err := p.MaintainWorkspace(ctx)
		p.maintenance.running.Done()
		if err != nil && ctx.Err() == nil {
			p.log.Warn("platform: workspace maintenance did not finish; the next pass tries again", "error", err)
		}
	}
}

// MaintainWorkspace runs one pass over every workspace. It finishes the pass
// whatever fails, and answers every failure joined.
//
// Workspaces are maintained at once, at most Config.MaintenanceWorkers of
// them (maintenance.workers), each under its own lock, so a pass over many
// workspaces takes the time of the slowest few, not of all of them in turn.
func (p *Platform) MaintainWorkspace(ctx context.Context) error {
	workers := cmp.Or(p.cfg.MaintenanceWorkers, spec.DefaultMaintenanceWorkers)
	tenants := make(chan string)
	var (
		mu     sync.Mutex
		failed []error
		wg     sync.WaitGroup
	)
	for range workers {
		wg.Go(func() {
			for tenant := range tenants {
				if err := p.maintainTenant(ctx, tenant); err != nil {
					mu.Lock()
					failed = append(failed, fmt.Errorf("workspace %s: %w", tenant, err))
					mu.Unlock()
				}
			}
		})
	}
	err := p.Projects.EachTenant(func(tenant string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		select {
		case tenants <- tenant:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	close(tenants)
	wg.Wait()
	return errors.Join(append(failed, err)...)
}

// maintainTenant is one pass over a workspace: every kind's targets, and the
// targets of its open suggestions, so one about something gone is resolved.
// A kind whose targets cannot be read, or a target whose need cannot, keeps
// its open suggestions as they are.
func (p *Platform) maintainTenant(ctx context.Context, tenant string) error {
	lock := p.maintenance.locks.of(tenant, "")
	lock.Lock()
	defer lock.Unlock()
	if seen := p.maintenance.passing; seen != nil {
		defer seen(tenant)()
	}
	if err := p.maintenanceBroken(); err != nil {
		return err
	}
	// One read of who ran serves every kind and the workspace alerts.
	ctx = withActivity(ctx)
	cfg := p.Settings(tenant).Suggestions
	all, err := p.Alerts.Alerts(tenant)
	if err != nil {
		return err
	}
	covered, unread := map[string]bool{}, map[string]bool{}
	var want []suggestion
	var failed []error
	for _, k := range p.suggesters() {
		if !cfg.on(k.kind()) {
			continue
		}
		targets, err := k.targets(ctx, tenant)
		if err != nil {
			failed = append(failed, fmt.Errorf("%s: %w", k.kind(), err))
			continue
		}
		for _, a := range all {
			if kind, target := suggestionParts(a.Rule); a.Kind == alerts.Suggestion && a.Open() && kind == k.kind() && !slices.Contains(targets, target) {
				targets = append(targets, target)
			}
		}
		for _, target := range targets {
			if err := ctx.Err(); err != nil {
				return err
			}
			s, found, err := k.find(ctx, tenant, target)
			switch {
			case errors.Is(err, errUndecided):
				// What its reads covered cannot say: it stays as it is.
				unread[suggestionKey(k.kind(), target)] = true
			case err != nil:
				unread[suggestionKey(k.kind(), target)] = true
				failed = append(failed, fmt.Errorf("%s %s: %w", k.kind(), target, err))
			case found:
				want = append(want, s)
			}
		}
		covered[k.kind()] = true
	}
	decided := func(key string) bool {
		kind, _ := suggestionParts(key)
		return covered[kind] && !unread[key]
	}
	failed = append(failed, p.settleSuggestions(tenant, cfg, all, want, decided))
	// The workspace's own machinery (workspace_maintenance_alerts.go).
	failed = append(failed, p.settleWorkspaceAlerts(ctx, tenant, all))
	return errors.Join(failed...)
}

// maintenanceBroken is the error tests fail every pass with, nil otherwise.
func (p *Platform) maintenanceBroken() error {
	if err := p.maintenance.broken.Load(); err != nil {
		return *err
	}
	return nil
}

// settleSuggestions makes a workspace's open suggestions what a pass decided.
// all are the workspace's alerts as the pass read them, want the
// suggestions it found a cause for, and decided reports the keys it looked
// at: one it did not look at stays as it is, unless it expired or its kind
// is off.
func (p *Platform) settleSuggestions(tenant string, cfg *Suggestions, all []alerts.Alert, want []suggestion, decided func(key string) bool) error {
	now, by := p.now(), p.cfg.EntryAgent
	wanted := map[string]suggestion{}
	for _, s := range want {
		if cfg.on(s.kind) && !p.mutedFor(tenant, s.who, s.kind) {
			wanted[s.key] = s
		}
	}
	var failed []error
	open := map[string]alerts.Alert{}
	for _, a := range all {
		if a.Kind != alerts.Suggestion || !a.Open() {
			continue
		}
		kind, _ := suggestionParts(a.Rule)
		_, still := wanted[a.Rule]
		switch {
		case now.Sub(a.At) >= suggestionLife:
			failed = append(failed, p.expireSuggestion(tenant, a, now))
		case !cfg.on(kind) || decided(a.Rule) && !still || p.mutedFor(tenant, recipientOf(a), kind):
			// Done: the cause is gone, the kind is off, or its person muted it.
			_, err := p.AckAlert(tenant, a.ID, by)
			failed = append(failed, err)
		default:
			open[a.Rule] = a
		}
	}
	each, total := map[string]int{}, len(open)
	for _, a := range open {
		each[recipientOf(a)]++
	}
	// An open suggestion whose recipient changed moves to the new one, when
	// they have room; otherwise it waits, resolved, until they do.
	for _, key := range slices.Sorted(maps.Keys(open)) {
		a := open[key]
		s, ok := wanted[key]
		if !ok || !decided(key) {
			continue
		}
		if was := recipientOf(a); was != s.who {
			each[was]--
			if each[s.who] >= maxOpenEach {
				_, err := p.AckAlert(tenant, a.ID, by)
				failed = append(failed, err)
				delete(open, key)
				total--
				continue
			}
			each[s.who]++
		}
		if a.Title != s.alert.Title || a.Body != s.alert.Body || !slices.Equal(a.Who, s.alert.Who) {
			_, err := p.Alerts.Restate(tenant, a.ID, s.alert.Title, s.alert.Body, s.alert.Who)
			failed = append(failed, err)
		}
	}
	// What is not open yet is raised, best first: the most evidence, then the
	// oldest. A dismissal holds a key back until its kind says it returns.
	kinds := map[string]suggester{}
	for _, k := range p.suggesters() {
		kinds[k.kind()] = k
	}
	var fresh []suggestion
	for key, s := range wanted {
		if _, isOpen := open[key]; isOpen || !decided(key) {
			continue
		}
		d, dismissed, err := p.Alerts.Dismissal(tenant, key, now)
		if err != nil {
			failed = append(failed, err)
			continue
		}
		if dismissed && (kinds[s.kind] == nil || !kinds[s.kind].returns(s, d)) {
			continue
		}
		fresh = append(fresh, s)
	}
	slices.SortFunc(fresh, func(x, y suggestion) int {
		return cmp.Or(cmp.Compare(y.count, x.count), x.oldest.Compare(y.oldest), strings.Compare(x.key, y.key))
	})
	for _, s := range fresh {
		if total >= maxOpenAll {
			break
		}
		if each[s.who] >= maxOpenEach {
			continue
		}
		a := s.alert
		a.At = now
		if _, raised, err := p.Alerts.Raise(tenant, s.key, a); err != nil {
			failed = append(failed, err)
		} else if raised {
			total++
			each[s.who]++
		}
	}
	return errors.Join(failed...)
}

// expireSuggestion resolves a suggestion open for suggestionLife, and keeps
// its key quiet as a dismissal does, by the entry agent.
func (p *Platform) expireSuggestion(tenant string, a alerts.Alert, now time.Time) error {
	if err := p.Alerts.KeepDismissal(tenant, alerts.Dismissal{Key: a.Rule, By: p.cfg.EntryAgent, At: now}); err != nil {
		return err
	}
	_, err := p.AckAlert(tenant, a.ID, p.cfg.EntryAgent)
	return err
}

// ChangeSuggestion is a person's change to a suggestion they are one of the
// people for, which the caller checks. Resolving it dismisses it: the
// dismissal is kept before the alert lets its key go, so no pass raises it
// again in between. Opening it again (Undo) forgets the dismissal once the
// alert holds its key again. A snooze changes the alert alone.
func (p *Platform) ChangeSuggestion(tenant string, a alerts.Alert, by string, next alerts.AlertState, until time.Time) (alerts.Alert, error) {
	if a.Kind != alerts.Suggestion {
		return alerts.Alert{}, fmt.Errorf("%w: alert %s is not a suggestion", alerts.ErrInvalid, a.ID)
	}
	now := p.now()
	switch {
	case next == alerts.Resolved && until.IsZero():
		kept := a.Open()
		if kept {
			if err := p.Alerts.KeepDismissal(tenant, alerts.Dismissal{Key: a.Rule, By: by, At: now}); err != nil {
				return alerts.Alert{}, err
			}
		}
		out, err := p.AckAlert(tenant, a.ID, by)
		if err != nil && kept {
			if forget := p.Alerts.ForgetDismissal(tenant, a.Rule); forget != nil {
				p.log.Warn("platform: a dismissal of a suggestion that stayed open could not be forgotten", "tenant", tenant, "alert", a.ID, "error", forget)
			}
		}
		if err == nil && kept {
			p.muteAfterDismissals(tenant, by, a.Rule)
		}
		return out, err
	case next == alerts.OpenState:
		out, err := p.Alerts.ChangeState(tenant, a.ID, by, next, until, now)
		if err != nil {
			return out, err
		}
		return out, p.Alerts.ForgetDismissal(tenant, a.Rule)
	}
	return p.Alerts.ChangeState(tenant, a.ID, by, next, until, now)
}

// muteAfter is how many suggestions of one kind a person dismisses, within
// alerts.DismissalLife and since they last turned the kind on, before it is
// muted for them.
const muteAfter = 3

// SuggestionKind is the kind of a suggestion, from its key, and "" for any
// other alert.
func SuggestionKind(a alerts.Alert) string {
	if a.Kind != alerts.Suggestion {
		return ""
	}
	kind, _ := suggestionParts(a.Rule)
	return kind
}

// muteAfterDismissals mutes a kind for a person once they have dismissed
// muteAfter of it. A failure is logged: muting never fails the dismissal.
func (p *Platform) muteAfterDismissals(tenant, by, key string) {
	kind, _ := suggestionParts(key)
	if kind == "" || p.Prefs == nil {
		return
	}
	pref, err := p.Prefs.Get(tenant, by)
	if err != nil || slices.Contains(pref.MutedSuggestions, kind) {
		return
	}
	now := p.now()
	since := now.Add(-alerts.DismissalLife)
	// Only dismissals after the kind was last turned on count.
	if on := pref.SuggestionsOn[kind]; !on.Before(since) {
		since = on.Add(time.Nanosecond)
	}
	kept, err := p.Alerts.DismissalsBy(tenant, by, suggestionKey(kind, ""), since, now)
	if err == nil && len(kept) >= muteAfter {
		_, err = p.Prefs.MuteSuggestion(tenant, by, kind)
	}
	if err != nil {
		p.log.Warn("platform: whether a kind of suggestion is muted could not be kept", "tenant", tenant, "kind", kind, "error", err)
	}
}

// mutedFor reports whether a suggestion's recipient is a person who muted its
// kind. A role is never muted: each person in it hides the kind for
// themselves when their Alerts are listed.
func (p *Platform) mutedFor(tenant, who, kind string) bool {
	if who == "" || strings.HasPrefix(who, alerts.RolePrefix) || p.Prefs == nil {
		return false
	}
	pref, err := p.Prefs.Get(tenant, who)
	return err == nil && slices.Contains(pref.MutedSuggestions, kind)
}

// recipient is whom a suggestion is for, and which runs its counts may hold.
type recipient struct {
	who   string
	reads func(runIDs []string) (map[string]bool, error)
}

// agentRecipient is whom a suggestion about an agent is for: the manager its
// controls name, when they may approve changes to agents, read alerts and
// see the agent in their own right; else role:admin, when everyone in the
// workspace sees the agent. A person's counts hold the runs they read in
// their own right; role:admin's hold no run in a private conversation or a
// members-only project. false is nobody: a role:admin the workspace's policy
// does not have, which is logged once, or an agent kept to a project's
// members with no manager who may act.
func (p *Platform) agentRecipient(tenant, agent string) (recipient, bool) {
	if c, err := p.AgentControl(tenant, agent); err == nil && c.Manager != "" {
		m := p.invitationReader(tenant, c.Manager)
		if m.Subject != "" && m.Can(auth.AlertsRead) && mayApproveChanges(m) && p.Seer(m).Ordinary().Agent(agent) {
			return recipient{who: c.Manager, reads: func(ids []string) (map[string]bool, error) { return p.runsReadInOwnRight(m, ids) }}, true
		}
	}
	pol := p.cfg.Policy
	if pol == nil {
		pol = auth.DefaultPolicy()
	}
	if !pol.HasRole(auth.Admin) {
		if _, told := p.maintenance.noAdmin.LoadOrStore(tenant, true); !told {
			p.log.Warn("platform: a suggestion for role:admin is not raised: the policy has no admin role", "tenant", tenant, "agent", agent)
		}
		return recipient{}, false
	}
	if !p.agentsEveryoneReads(tenant, projects.Root)(agent) {
		return recipient{}, false
	}
	return recipient{who: alerts.RolePrefix + string(auth.Admin), reads: func(ids []string) (map[string]bool, error) {
		found, err := p.Runs.Many(tenant, slices.Compact(slices.Sorted(slices.Values(ids))))
		if err != nil {
			return nil, err
		}
		open, out := p.openWork(tenant, projects.Root), map[string]bool{}
		for id, r := range found {
			out[id] = open(r)
		}
		return out, nil
	}}, true
}

// mayApproveChanges reports whether a person holds a role the approval of a
// change to an agent names (builderApproval).
func mayApproveChanges(who auth.Principal) bool {
	return slices.ContainsFunc(builderApproval().Approvers, func(approver string) bool {
		role, ok := strings.CutPrefix(approver, alerts.RolePrefix)
		return ok && slices.Contains(who.Roles, auth.Role(role))
	})
}

// shownAgent is what people call an agent: its look's display name, else
// its handle in title case, so humagen-writer is Humagen Writer.
func (p *Platform) shownAgent(tenant, agent string) string {
	if looks, err := p.AgentLooks.Get(tenant, []string{agent}); err == nil {
		if name := strings.TrimSpace(looks[agent].DisplayName); name != "" {
			return name
		}
	}
	words := strings.FieldsFunc(agent, func(r rune) bool { return r == '-' || r == '_' || r == '.' })
	for i, w := range words {
		r, size := utf8.DecodeRuneInString(w)
		words[i] = string(unicode.ToUpper(r)) + w[size:]
	}
	return strings.Join(words, " ")
}

// flaggedAnswers is agent.flagged: an agent whose answers were rated down
// with a reason and wait on Agent > Evals, or failed their online checks on
// its current revision in the last flaggedWindow. It is for the agent's
// manager, else role:admin, and opens Agent > Evals. It is done once no
// rated-down answer waits and no check failed.
type flaggedAnswers struct{ p *Platform }

func (flaggedAnswers) kind() string { return spec.SuggestionFlagged }

// targets are the workspace's agents, at most maxMaintainedAgents.
func (f flaggedAnswers) targets(ctx context.Context, tenant string) ([]string, error) {
	var out []string
	page := wire.Page{Size: 100}
	for {
		rows, next, err := f.p.Catalog().List(ctx, tenant, page)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			out = append(out, r.Spec.Name)
			if len(out) == maxMaintainedAgents {
				return out, nil
			}
		}
		if next == "" {
			return out, nil
		}
		page.Token = next
	}
}

// returns a dismissed key only for a rating or a failed check newer than the
// dismissal.
func (flaggedAnswers) returns(s suggestion, d alerts.Dismissal) bool { return s.newest.After(d.At) }

// find counts an agent's flagged answers, of the runs its recipient may read:
// each rating with a reason that waits, by its reason, and each answer on
// the current revision that failed its checks in flaggedWindow. Its title
// names the agent and how many answers; its body, the counts by reason. It
// quotes nothing a person or an agent wrote.
func (f flaggedAnswers) find(ctx context.Context, tenant, agent string) (suggestion, bool, error) {
	p := f.p
	rev, err := p.Catalog().Get(ctx, tenant, agent, 0)
	if errors.Is(err, wire.ErrNotFound) {
		return suggestion{}, false, nil
	}
	if err != nil {
		return suggestion{}, false, err
	}
	// The store lists candidates by key, a hash, so the newest are found by
	// reading the review queue's own window and sorting it, never by cutting
	// the listing short: a dismissal returns on the newest evidence.
	candidates, err := p.Evals.OpenCandidates(tenant, agent)
	if err != nil {
		return suggestion{}, false, err
	}
	slices.SortStableFunc(candidates, func(a, b evals.Candidate) int { return b.At.Compare(a.At) })
	if len(candidates) > maxFlaggedCandidates {
		candidates = candidates[:maxFlaggedCandidates]
	}
	results, err := p.Evals.OnlineFor(tenant, agent, maxFlaggedChecks)
	if err != nil {
		return suggestion{}, false, err
	}
	type evidence struct {
		run, reason string
		at          time.Time
	}
	var found []evidence
	for _, c := range candidates {
		found = append(found, evidence{c.Run, reasonLabel(c.Reason), c.At})
	}
	since := p.now().Add(-flaggedWindow)
	for _, r := range results {
		if r.Version == rev.Rev && failedAnswer(r) && r.At.After(since) {
			found = append(found, evidence{r.Run, failedCheck, r.At})
		}
	}
	if len(found) == 0 {
		return suggestion{}, false, nil
	}
	to, ok := p.agentRecipient(tenant, agent)
	if !ok {
		return suggestion{}, false, nil
	}
	ids := make([]string, 0, len(found))
	for _, e := range found {
		ids = append(ids, e.run)
	}
	readable, err := to.reads(ids)
	if err != nil {
		return suggestion{}, false, err
	}
	s := suggestion{kind: spec.SuggestionFlagged, key: suggestionKey(spec.SuggestionFlagged, agent), who: to.who}
	reasons, answers := map[string]int{}, map[string]bool{}
	for _, e := range found {
		if !readable[e.run] {
			continue
		}
		reasons[e.reason]++
		answers[e.run] = true
		if s.oldest.IsZero() || e.at.Before(s.oldest) {
			s.oldest = e.at
		}
		if e.at.After(s.newest) {
			s.newest = e.at
		}
	}
	if len(answers) == 0 {
		return suggestion{}, false, nil
	}
	s.count = len(answers)
	home, _ := p.ProjectTree(tenant).Home(agent)
	s.alert = alerts.Alert{
		Kind: alerts.Suggestion, Priority: alerts.Low, Severity: alerts.Warning, State: alerts.OpenState,
		Agent: agent, Project: home,
		Title:       fmt.Sprintf("%s: %d flagged %s", p.shownAgent(tenant, agent), s.count, plural(s.count, "answer", "answers")),
		Body:        byReason(reasons),
		Action:      "/agents/" + url.PathEscape(agent) + "/evals",
		ResolveWhen: "No rated-down answer waits, and no answer on the current revision fails its checks.",
		Who:         []string{to.who},
	}
	return s, true, nil
}

// failedAnswer reports whether a check result is an answer that failed its
// checks. A run that did not complete gave no answer to flag.
func failedAnswer(r evals.Online) bool {
	return !r.Passed && !slices.ContainsFunc(r.Verdicts, func(v evals.Verdict) bool { return v.Check == "completed" && !v.Passed })
}

// reasonLabel is a rating's reason in a person's words. A reason outside the
// ones the console offers is Other, so no free text reaches a suggestion.
func reasonLabel(reason string) string {
	switch strings.ToLower(strings.TrimSpace(reason)) {
	case "wrong":
		return "Wrong"
	case "incomplete":
		return "Incomplete"
	case "slow":
		return "Too slow"
	}
	return "Other"
}

// byReason is counts by reason, the most first: "Incomplete 1, Wrong 1".
func byReason(counts map[string]int) string {
	reasons := make([]string, 0, len(counts))
	for r := range counts {
		reasons = append(reasons, r)
	}
	slices.SortFunc(reasons, func(a, b string) int { return cmp.Or(cmp.Compare(counts[b], counts[a]), strings.Compare(a, b)) })
	parts := make([]string, len(reasons))
	for i, r := range reasons {
		parts[i] = fmt.Sprintf("%s %d", r, counts[r])
	}
	return strings.Join(parts, ", ")
}
