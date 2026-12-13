package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/urmzd/humagen-sdk/orchestration/event"

	"github.com/urmzd/humagen/internal/platform"
	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/alerts"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/corpora"
	"github.com/urmzd/humagen/pkg/evals"
	"github.com/urmzd/humagen/pkg/journal"
	"github.com/urmzd/humagen/pkg/knowledge"
	"github.com/urmzd/humagen/pkg/projects"
	"github.com/urmzd/humagen/pkg/runs"
)

// maxWindow bounds how far back analytics and the journal may be asked for.
const maxWindow = 30 * 24 * time.Hour

func (s *Server) observeRoutes(mux *routes) {
	s.sourceRuleRoutes(mux)
	s.sourceSuggestionRoutes(mux)
	s.sourceRecoveryRoutes(mux)
	mux.HandleFunc("GET /api/v1/analytics", s.authed(auth.RunsRead, s.analytics))
	mux.HandleFunc("GET /api/v1/journal", s.authed(auth.RunsRead, s.journal))
	mux.HandleFunc("GET /api/v1/runs/{id}/trace", s.authed(auth.RunsRead, s.seenRun(s.trace)))
	mux.HandleFunc("GET /api/v1/runs/{id}/events", s.authed(auth.RunsRead, s.seenRun(s.runEvents)))
	mux.HandleFunc("GET /api/v1/runs/{id}/ag-ui", s.authed(auth.RunsRead, s.seenRun(s.aguiRun)))
	mux.HandleFunc("GET /api/v1/runs/{id}/manifest", s.authed(auth.RunsRead, s.seenRun(s.manifest)))

	mux.HandleFunc("GET /api/v1/alerts", s.authed(auth.AlertsRead, s.listAlerts))
	mux.HandleFunc("GET /api/v1/alerts/count", s.authed(auth.AlertsRead, s.countAlerts))
	mux.HandleFunc("POST /api/v1/alerts/{id}/ack", s.authed(auth.AlertsWrite, s.seenAlert(s.ackAlert)))
	mux.HandleFunc("POST /api/v1/alerts/{id}/triage", s.authed(auth.AlertsWrite, s.seenAlert(s.judgeTriage)))
	mux.HandleFunc("GET /api/v1/alert-rules", s.authed(auth.AlertsRead, s.listRules))
	mux.HandleFunc("POST /api/v1/alert-rules", s.authed(auth.AlertsWrite, s.createRule))
	mux.HandleFunc("PUT /api/v1/alert-rules/{name}", s.authed(auth.AlertsWrite, s.seenRule(s.updateRule)))
	mux.HandleFunc("DELETE /api/v1/alert-rules/{name}", s.authed(auth.AlertsWrite, s.seenRule(s.deleteRule)))

	mux.HandleFunc("GET /api/v1/evals", s.authed(auth.EvalsRead, s.listSuites))
	mux.HandleFunc("POST /api/v1/evals", s.authed(auth.EvalsWrite, s.putSuite(false)))
	mux.HandleFunc("PUT /api/v1/evals/{name}", s.authed(auth.EvalsWrite, s.seenSuite(s.putSuite(true))))
	mux.HandleFunc("DELETE /api/v1/evals/{name}", s.authed(auth.EvalsWrite, s.seenSuite(s.deleteSuite)))
	mux.HandleFunc("POST /api/v1/evals/{name}/run", s.authed(auth.EvalsWrite, s.seenSuite(s.runSuite)))
	mux.HandleFunc("GET /api/v1/evals/{name}/runs", s.authed(auth.EvalsRead, s.seenSuite(s.suiteRuns)))
	mux.HandleFunc("GET /api/v1/eval-candidates", s.authed(auth.EvalsRead, s.listEvalCandidates))
	mux.HandleFunc("POST /api/v1/eval-candidates/{id}/accept", s.authed(auth.EvalsWrite, s.acceptEvalCandidate))
	mux.HandleFunc("DELETE /api/v1/eval-candidates/{id}", s.authed(auth.EvalsWrite, s.dismissEvalCandidate))

	mux.HandleFunc("GET /api/v1/knowledge/{name}/dependencies", s.authed(auth.KnowledgeRead, s.seenSource(s.sourceDependencies)))
	mux.HandleFunc("GET /api/v1/knowledge", s.authed(auth.KnowledgeRead, s.listSources))
	mux.HandleFunc("POST /api/v1/knowledge", s.authed(auth.KnowledgeWrite, s.createSource))
	mux.HandleFunc("GET /api/v1/knowledge/search", s.authed(auth.KnowledgeRead, s.searchKnowledge))
	mux.HandleFunc("DELETE /api/v1/knowledge/{name}", s.authed(auth.KnowledgeWrite, s.seenSource(s.auditedSource("source.delete", s.deleteSource))))
	mux.HandleFunc("GET /api/v1/knowledge/{name}/documents", s.authed(auth.KnowledgeRead, s.seenSource(s.listDocuments)))
	mux.HandleFunc("POST /api/v1/knowledge/{name}/documents", s.authed(auth.KnowledgeWrite, s.seenSource(s.auditedSource("source.document.add", s.addDocument))))
	mux.HandleFunc("DELETE /api/v1/knowledge/{name}/documents/{id}", s.authed(auth.KnowledgeWrite, s.seenSource(s.auditedSource("source.document.remove", s.removeDocument))))
	mux.HandleFunc("PUT /api/v1/knowledge/{name}/documents/{id}/text", s.authed(auth.KnowledgeWrite, s.seenSource(s.auditedSource("source.document.replace", s.replaceDocument))))
	// An import writes a session's document with the session's structure,
	// under its own permission (import_documents.go).
	mux.HandleFunc("POST /api/v1/knowledge/{name}/imports", s.authed(auth.KnowledgeImport, s.seenSource(s.auditedSourceUnder("source.document.import", auth.KnowledgeImport, s.importDocument))))
	// Its audit record is written by the handler, which names a restore
	// of a structure apart from a reimport of the text.
	mux.HandleFunc("PUT /api/v1/knowledge/{name}/imports/{id}", s.authed(auth.KnowledgeImport, s.seenSource(s.reimportDocument)))
	// Continuing an imported document starts a conversation, so it takes
	// runs:write, as a fork does; reading the source also takes
	// knowledge:read, which seenSource checks (import_continue.go).
	mux.HandleFunc("POST /api/v1/knowledge/{name}/documents/{id}/continue", s.authed(auth.RunsWrite, s.seenSource(s.continueImport)))
	mux.HandleFunc("PATCH /api/v1/knowledge/{name}/documents/{id}", s.authed(auth.KnowledgeWrite, s.seenSource(s.auditedSource("source.document.exclude", s.excludeDocument))))
	mux.HandleFunc("POST /api/v1/knowledge/{name}/variants", s.authed(auth.KnowledgeWrite, s.seenSource(s.auditedSource("source.variant.save", s.saveVariant))))
	mux.HandleFunc("DELETE /api/v1/knowledge/{name}/variants/{variant}", s.authed(auth.KnowledgeWrite, s.seenSource(s.auditedSource("source.variant.delete", s.deleteVariant))))
	mux.HandleFunc("PUT /api/v1/knowledge/{name}/configuration", s.authed(auth.KnowledgeWrite, s.seenSource(s.configureSource)))
	mux.HandleFunc("PUT /api/v1/knowledge/{name}/credential", s.authed(auth.KnowledgeRead, s.seenSource(s.connectSource)))
	mux.HandleFunc("POST /api/v1/knowledge/{name}/sync", s.authed(auth.KnowledgeWrite, s.seenSource(s.syncSource)))

}

// window reads ?window= as a duration ending now. It defaults to an hour.
func window(r *http.Request) (since, until time.Time, ok bool) {
	d := time.Hour
	if raw := r.URL.Query().Get("window"); raw != "" {
		parsed, err := time.ParseDuration(raw)
		if err != nil || parsed <= 0 || parsed > maxWindow {
			return since, until, false
		}
		d = parsed
	}
	until = time.Now()
	return until.Add(-d), until, true
}

// analyticsInterval also accepts a bounded exact interval for a selected day.
func analyticsInterval(r *http.Request) (since, until time.Time, valid bool) {
	q := r.URL.Query()
	if q.Get("since") == "" && q.Get("until") == "" {
		return window(r)
	}
	if q.Get("since") == "" || q.Get("until") == "" || q.Get("window") != "" {
		return since, until, false
	}
	var err error
	if since, err = time.Parse(time.RFC3339Nano, q.Get("since")); err != nil {
		return since, until, false
	}
	if until, err = time.Parse(time.RFC3339Nano, q.Get("until")); err != nil {
		return since, until, false
	}
	return since, until, until.After(since) && until.Sub(since) <= maxWindow
}

func (s *Server) analytics(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	since, until, valid := analyticsInterval(r)
	if !valid {
		fail(w, http.StatusBadRequest, "use a window up to 720h, or both since and until within 30 days")
		return
	}
	bucket := until.Sub(since) / 60
	if raw := r.URL.Query().Get("bucket"); raw != "" {
		parsed, err := time.ParseDuration(raw)
		if err != nil || parsed <= 0 {
			fail(w, http.StatusBadRequest, "bucket is a duration, such as 1m")
			return
		}
		bucket = parsed
	}
	// Only what the caller may read is counted. A run names the agent that
	// ran it, so by_agent and slowest name it, even one moved since into a
	// project the caller may not read.
	summary, err := s.P.Runs.SummarizeWhere(who.Tenant, runs.SummaryQuery{
		Since: since, Until: until, Bucket: bucket, AllProjects: true, Keep: s.P.Seer(who).Run,
	})
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, summary)
}

// journal answers "what happened": events in the caller's tenant, narrowed by
// agent, run, type, origin, text and time, newest first. kind is the type
// filter from before the event union.
func (s *Server) journal(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	q := r.URL.Query()
	since, until, valid := window(r)
	if !valid {
		fail(w, http.StatusBadRequest, "window is a duration up to 720h, such as 1h or 24h")
		return
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	// kind is read only when no type is given.
	kind := q.Get("kind")
	if q.Has("type") {
		kind = ""
	}
	entries, err := s.P.Journal.Query(journal.Query{
		Tenant: who.Tenant, Agent: q.Get("agent"), RunID: q.Get("run"), Type: kind, Types: q["type"],
		Origin: q.Get("origin"), Contains: q.Get("q"), Since: since, Until: until, Limit: limit,
		ProjectEvent: func(e event.Envelope) event.Envelope { return s.P.ShownEvent(who, e) },
		Visible: func(e event.Envelope) bool {
			if wire.IsJournalMessage(e.Type) || !s.P.CitationEventVisible(who, e) {
				return false
			}
			seer := s.P.Seer(who)
			if e.Run == "" {
				return seer.Agent(e.Agent)
			}
			return seer.RunID(e.Run)
		},
	})
	if err != nil {
		s.problem(w, err)
		return
	}
	// An event of a run the caller may not read is left out, as is one of
	// an agent that lives in a project they cannot see.
	seer, verdict := s.P.Seer(who), map[string]bool{}
	entries = slices.DeleteFunc(entries, func(e journal.Entry) bool {
		if e.RunID == "" {
			return !seer.Agent(e.Agent)
		}
		seen, known := verdict[e.RunID]
		if !known {
			seen = seer.RunID(e.RunID)
			verdict[e.RunID] = seen
		}
		return !seen
	})
	ok(w, http.StatusOK, map[string]any{"entries": orEmpty(entries)})
}

// trace answers "what happened in this run": the run, every run under the same
// root, and the spans inside each.
func (s *Server) trace(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	tree, err := s.P.Runs.Tree(who.Tenant, r.PathValue("id"))
	if err != nil {
		s.problem(w, err)
		return
	}
	ids := make([]string, len(tree))
	for i, run := range tree {
		ids[i] = run.ID
	}
	spans, err := s.P.Journal.Trace(who.Tenant, ids)
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, map[string]any{"runs": s.P.ShownRunsAs(who, tree), "spans": orEmpty(s.P.ShownSpans(who, spans))})
}

// runEvents returns one run's retained events, oldest first, using the
// public event shape the live stream uses.
func (s *Server) runEvents(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	run, err := s.P.Runs.Get(who.Tenant, r.PathValue("id"))
	if err != nil {
		s.problem(w, err)
		return
	}
	held, err := s.P.Journal.Events(who.Tenant, []string{run.ID})
	if err != nil {
		s.problem(w, err)
		return
	}
	events := s.P.ShownAPIHistory(who, held, true)
	ok(w, http.StatusOK, map[string]any{"events": shownEvents(s.P.Names(who.Tenant), events), "complete": complete(held)})
}

// complete reports whether a run's events are all still held: the first one
// kept is the first one published.
func complete(events []event.Envelope) bool {
	return len(events) > 0 && events[0].Type == event.TypeAccepted
}

// manifest is one document that says everything the platform recorded about a
// run and every run under the same root: who ran, at which revision, what each
// was asked and answered, and every event in order, as the stream sends it.
func (s *Server) manifest(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	tree, err := s.P.Runs.Tree(who.Tenant, r.PathValue("id"))
	if err != nil {
		s.problem(w, err)
		return
	}
	type entry struct {
		Run runs.Run `json:"run"`
		// State is where the run stands, as the platform knows it:
		// queued, running, waiting, stopping, failed, stopped or done.
		// Stopping is a run that was asked to stop and has not ended yet.
		State string `json:"state"`
		// Cause is why a failed run failed, in one line.
		Cause string `json:"cause,omitempty"`
		// Definition is the agent revision the run was pinned to.
		Definition *wire.Revision      `json:"definition,omitempty"`
		DurationMs int64               `json:"duration_ms"`
		Events     []platform.APIEvent `json:"events"`
		// Complete is false when the run's first events are no longer held.
		Complete bool `json:"complete"`
	}
	states := map[runs.Status]string{
		runs.Accepted: "queued", runs.Running: "running", runs.Parked: "waiting", runs.Failed: "failed", runs.Completed: "done", runs.Stopped: "stopped",
	}
	out := make([]entry, 0, len(tree))
	seer := s.P.Seer(who)
	for _, run := range tree {
		e := entry{Run: s.P.ShownRunAs(who, run), State: states[run.Status], DurationMs: run.UpdatedAt.Sub(run.CreatedAt).Milliseconds()}
		if run.Stopping {
			e.State = "stopping"
		}
		if run.Status == runs.Failed {
			e.Cause = journal.Cause(run.Error)
		}
		if run.Status == runs.Stopped {
			e.Cause = run.Cause
		}
		// The definition of an agent the caller may not read, one moved
		// since into a project they may not read, is left out.
		if rev, err := s.P.Catalog().Get(r.Context(), who.Tenant, run.Agent, run.Rev); err == nil && seer.Agent(run.Agent) {
			shown := seer.Revision(rev)
			e.Definition = &shown
		}
		held, err := s.P.Journal.Events(who.Tenant, []string{run.ID})
		if err != nil {
			s.problem(w, err)
			return
		}
		e.Complete = complete(held)
		e.Events = shownEvents(s.P.Names(who.Tenant), s.P.ShownAPIHistory(who, held, false))
		out = append(out, e)
	}
	s.Log.Info("httpapi: run exported", "tenant", who.Tenant, "run", r.PathValue("id"), "runs", len(out), "by", who.Subject)
	ok(w, http.StatusOK, map[string]any{
		// 2: events are the union's RunEvent (type, data), not kind and body.
		"version":      2,
		"generated_at": time.Now().UTC(),
		"root":         tree[0].Root,
		"runs":         out,
		// The whole tree's usage: each run's own calls, once, attached
		// and delegated runs alike.
		"usage": map[string]any{"metered": true, "total": treeUsage(tree)},
	})
}

// treeUsage is what every run in a tree used of its own. Each run's own calls
// are counted in it once, so the sum is the tree's, attached and delegated
// runs alike, with nothing counted twice.
func treeUsage(tree []runs.Run) event.Usage {
	var total event.Usage
	for _, r := range tree {
		if r.Usage != nil {
			total = total.Add(r.Usage.Own)
		}
	}
	return total
}

// alertView is an alert and what whoever acknowledged it is called. The
// alert names them by subject; the console shows the name.
type alertView struct {
	alerts.Alert
	AckedByName string `json:"acked_by_name,omitempty"`
}

// ruleView is a rule and what the person who made it is called.
type ruleView struct {
	alerts.Rule
	CreatedByName string `json:"created_by_name,omitempty"`
}

func ruleNotify(r alerts.Rule) ruleRecipients {
	stamp := r.UpdatedAt
	if stamp.IsZero() {
		stamp = r.CreatedAt
	}
	return ruleRecipients{r.Notify, stamp.UnixNano()}
}

func viewRule(names platform.Names, r alerts.Rule) ruleView {
	r.Notify = ruleNotify(r).shown(names)
	return ruleView{Rule: r, CreatedByName: names.Of(r.CreatedBy)}
}

func (s *Server) listAlerts(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	q := r.URL.Query()
	if v := q.Get("state"); v != "" && v != "open" && v != "snoozed" && v != "resolved" {
		fail(w, http.StatusBadRequest, "unknown alert state")
		return
	}
	if v := q.Get("priority"); v != "" && v != "urgent" && v != "normal" && v != "low" {
		fail(w, http.StatusBadRequest, "unknown alert priority")
		return
	}
	if v := q.Get("source"); len(v) > 64 || strings.ContainsAny(v, "\x00\r\n") {
		fail(w, http.StatusBadRequest, "invalid alert source")
		return
	}
	if v := q.Get("mine"); v != "" && v != "true" && v != "false" {
		fail(w, http.StatusBadRequest, "mine must be true or false")
		return
	}
	// One snapshot answers for every alert: a session's record is read
	// once, not once an alert in it.
	seer := s.P.Seer(who).Snapshot()
	names := s.P.Names(who.Tenant)
	out := []alertView{}
	all, err := s.P.Alerts.Alerts(who.Tenant)
	if err != nil {
		s.problem(w, err)
		return
	}
	sessions, raised := make([]string, 0, len(all)), make([]string, 0, len(all))
	for _, a := range all {
		sessions, raised = append(sessions, a.Session), append(raised, a.RunID)
	}
	seer.Read(sessions...)
	seer.ReadRuns(raised...)
	// A triage names only the related alerts the reader may read. A
	// suggestion is read by the people it is for alone.
	visible := make(map[string]bool, len(all))
	for _, a := range all {
		visible[a.ID] = !suggestionHidden(a, who) && seer.Alert(a)
	}
	sees := func(id string) bool { return visible[id] }
	// A kind of suggestion the reader muted stays out of their list; it is
	// still theirs to open by its address.
	muted := s.P.PreferencesOf(who.Tenant, who.Subject).MutedSuggestions
	for _, a := range all {
		a = a.View(time.Now().UTC())
		if v := q.Get("state"); v != "" && string(a.State) != v {
			continue
		}
		if v := q.Get("priority"); v != "" && string(a.Priority) != v {
			continue
		}
		if v := q.Get("source"); v != "" && string(a.Kind) != v {
			continue
		}
		if v := q.Get("session"); v != "" && a.Session != v {
			continue
		}
		if q.Get("mine") == "true" && !alertFor(a, who) {
			continue
		}
		if kind := platform.SuggestionKind(a); kind != "" && slices.Contains(muted, kind) {
			continue
		}
		if visible[a.ID] {
			out = append(out, viewAlert(names, seenTriage(a, sees)))
		}
	}
	rank := func(p alerts.Priority) int {
		switch p {
		case alerts.Urgent:
			return 0
		case alerts.Normal:
			return 1
		default:
			return 2
		}
	}
	slices.SortStableFunc(out, func(a, b alertView) int { return rank(a.Priority) - rank(b.Priority) })
	ok(w, http.StatusOK, map[string]any{"alerts": out})
}

// countAlerts counts what waits on the caller: the open session alerts
// addressed to them, urgent or normal, that they may read. It is the number
// Home's line and the console's badge show, without the alerts themselves:
// one read of the tenant's alerts, which hold at most a thousand, and one of
// the sessions the open ones name.
func (s *Server) countAlerts(w http.ResponseWriter, _ *http.Request, who auth.Principal) {
	all, err := s.P.Alerts.Alerts(who.Tenant)
	if err != nil {
		s.problem(w, err)
		return
	}
	now := time.Now().UTC()
	open := all[:0]
	var sessions, raised []string
	for _, a := range all {
		a = a.View(now)
		if a.Session == "" || a.State != alerts.OpenState || a.Priority == alerts.Low || !alertFor(a, who) {
			continue
		}
		open = append(open, a)
		sessions, raised = append(sessions, a.Session), append(raised, a.RunID)
	}
	// A count states a fact of every alert in it, so a reader who reads one
	// by exception is recorded for it as it is counted.
	seer := s.P.Seer(who).Snapshot()
	seer.Read(sessions...)
	seer.ReadRuns(raised...)
	waiting := 0
	for _, a := range open {
		if seer.Alert(a) {
			waiting++
		}
	}
	ok(w, http.StatusOK, map[string]any{"waiting": waiting})
}

func (s *Server) ackAlert(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	id := r.PathValue("id")
	var a alerts.Alert
	current, err := s.P.Alerts.Alert(who.Tenant, id)
	switch {
	case err == nil && suggestionHidden(current, who):
		notFound(w)
		return
	case err == nil && current.Kind == alerts.Suggestion:
		// Acknowledging a suggestion dismisses it, as resolving it does.
		a, err = s.P.ChangeSuggestion(who.Tenant, current, who.Subject, alerts.Resolved, time.Time{})
	default:
		a, err = s.P.AckAlert(who.Tenant, id, who.Subject)
	}
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, viewAlert(s.P.Names(who.Tenant), seenTriage(a.View(time.Now().UTC()), s.seesAlert(who))))
}

// judgeTriage records what the caller said of an alert's triage: Use This
// Priority sets the alert's priority to the triage's, and Not Right says it
// is wrong. A suggestion has no triage; one not for the caller is not there.
func (s *Server) judgeTriage(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	id := r.PathValue("id")
	current, err := s.P.Alerts.Alert(who.Tenant, id)
	if err != nil {
		s.problem(w, err)
		return
	}
	if suggestionHidden(current, who) {
		notFound(w)
		return
	}
	if current.Session != "" {
		if err := s.P.MayPost(who, platform.Place{Project: current.Project, Thread: current.Session}); err != nil {
			s.problem(w, err)
			return
		}
	}
	var body struct {
		Verdict alerts.TriageVerdict `json:"verdict"`
	}
	if !decode(w, r, &body) {
		return
	}
	a, err := s.P.JudgeTriage(who.Tenant, id, who.Subject, body.Verdict)
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, viewAlert(s.P.Names(who.Tenant), seenTriage(a.View(time.Now().UTC()), s.seesAlert(who))))
}

func (s *Server) listRules(w http.ResponseWriter, _ *http.Request, who auth.Principal) {
	seer := s.P.Seer(who)
	names := s.P.Names(who.Tenant)
	out := []ruleView{}
	rules, err := s.P.Alerts.Rules(who.Tenant)
	if err != nil {
		s.problem(w, err)
		return
	}
	for _, r := range rules {
		if seer.Rule(r) {
			out = append(out, viewRule(names, r))
		}
	}
	ok(w, http.StatusOK, map[string]any{"rules": out})
}

func (s *Server) createRule(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	// A rule as it was read can be sent back: what its maker is called is
	// ignored, as who made it is.
	var body ruleView
	if !decode(w, r, &body) {
		return
	}
	rule := body.Rule
	if !s.ruleScopeExists(w, r, who, &rule) || !(ruleRecipients{}).resolve(s, w, who.Tenant, rule.Notify) {
		return
	}
	rule.CreatedBy, rule.CreatedAt = who.Subject, time.Now().UTC()
	rule.UpdatedBy, rule.UpdatedAt = "", time.Time{}
	if err := s.filed(who.Tenant, rule.Project, func() error { return s.P.Alerts.AddRule(who.Tenant, rule) }); err != nil {
		s.problem(w, err)
		return
	}
	stored, err := s.P.Alerts.Rule(who.Tenant, rule.Name)
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusCreated, viewRule(s.P.Names(who.Tenant), stored))
}

// updateRule replaces a rule. Its name cannot change, and who created it is
// kept. The body is checked exactly as a new rule is.
func (s *Server) updateRule(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	name := r.PathValue("name")
	var body ruleView
	if !decode(w, r, &body) {
		return
	}
	rule := body.Rule
	// Another workspace's rule, or one that does not exist, is not found
	// before what the body names is looked up.
	prior, err := s.P.Alerts.Rule(who.Tenant, name)
	if err != nil {
		s.problem(w, err)
		return
	}
	if rule.Name == "" {
		rule.Name = name
	}
	if rule.Name != name {
		fail(w, http.StatusBadRequest, "a rule's name cannot change; delete it and create another")
		return
	}
	var expected *alerts.Rule
	if hasSavedRecipient(rule.Notify) {
		expected = &prior
	}
	if !s.ruleScopeExists(w, r, who, &rule) || !ruleNotify(prior).resolve(s, w, who.Tenant, rule.Notify) {
		return
	}
	rule.UpdatedBy, rule.UpdatedAt = who.Subject, time.Now().UTC()
	var stored alerts.Rule
	err = s.filed(who.Tenant, rule.Project, func() error {
		var err error
		stored, err = s.P.Alerts.ReplaceRuleAt(who.Tenant, rule, expected)
		return err
	})
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, viewRule(s.P.Names(who.Tenant), stored))
}

// ruleScopeExists checks that the agent and the project a rule is scoped to
// exist in the caller's tenant now, and that the caller may read them, and
// answers 404 when one does not, or is hidden from them, alike. A rule filed
// in a project takes a member of it, as other work filed there does
// (MayFileIn). A rule on "~", the workspace, watches no one project, as one
// with no project does, so it is stored with none.
func (s *Server) ruleScopeExists(w http.ResponseWriter, r *http.Request, who auth.Principal, rule *alerts.Rule) bool {
	rule.Project = projects.NameOf(rule.Project)
	seer := s.P.Seer(who)
	if rule.Agent != "" {
		if _, err := s.P.Catalog().Get(r.Context(), who.Tenant, rule.Agent, 0); err != nil || !seer.Agent(rule.Agent) {
			notFound(w)
			return false
		}
	}
	if rule.Project != "" && (!s.P.HasProject(who.Tenant, rule.Project) || !seer.Project(rule.Project)) {
		s.problem(w, platform.ErrProjectNotFound)
		return false
	}
	if err := s.P.MayFileIn(who, rule.Project); err != nil {
		s.problem(w, err)
		return false
	}
	return true
}

func (s *Server) deleteRule(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	if err := s.P.Alerts.RemoveRule(who.Tenant, r.PathValue("name")); err != nil {
		s.problem(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) listSources(w http.ResponseWriter, _ *http.Request, who auth.Principal) {
	sources, err := s.P.SourcesAs(who)
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, map[string]any{"sources": sources})
}

func (s *Server) createSource(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	var body struct {
		Name          string                  `json:"name"`
		Description   string                  `json:"description"`
		Configuration *knowledge.SourceConfig `json:"configuration,omitempty"`
	}
	if !decode(w, r, &body) {
		return
	}
	source, err := s.P.CreateSource(who, body.Name, body.Description, body.Configuration)
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusCreated, platform.ShownSource(source))
}

func (s *Server) deleteSource(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	source, err := s.sourceSnapshot(who, r)
	if err != nil {
		s.problem(w, err)
		return
	}
	if err := s.P.DeleteSourceForScope(who, r.PathValue("name"), sourceConfigOf(source)); err != nil {
		s.problem(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) listDocuments(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	src, err := s.sourceSnapshot(who, r)
	if err != nil {
		s.problem(w, err)
		return
	}
	docs, err := s.P.Knowledge.DocumentsForScope(who.Tenant, r.PathValue("name"), sourceConfigOf(src))
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, map[string]any{"documents": docs})
}

func (s *Server) addDocument(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	var body struct {
		Title string `json:"title"`
		URI   string `json:"uri"`
		Text  string `json:"text"`
	}
	if !decode(w, r, &body) {
		return
	}
	src, err := s.sourceSnapshot(who, r)
	if err != nil {
		s.problem(w, err)
		return
	}
	if src.Lifecycle != nil && (src.Lifecycle.Provider != "manual" || src.Lifecycle.Mode != knowledge.Indexed) {
		s.problem(w, fmt.Errorf("%w: managed copies are changed by Refresh Copy", knowledge.ErrInvalid))
		return
	}
	doc, err := s.P.Knowledge.AddForScope(who.Tenant, r.PathValue("name"), body.Title, body.URI, body.Text, who.Subject, time.Now(), sourceConfigOf(src))
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusCreated, doc)
}

func (s *Server) removeDocument(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	src, scopeErr := s.sourceSnapshot(who, r)
	if scopeErr != nil {
		s.problem(w, scopeErr)
		return
	}
	if err := s.P.Knowledge.RemoveForScope(who.Tenant, r.PathValue("name"), r.PathValue("id"), time.Now(), sourceConfigOf(src)); err != nil {
		s.problem(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// replaceDocument replaces a document's title and text in place, if they are
// still the title and text the caller names by digest. The store checks the digest
// and writes in one step, so the document keeps its id and whether it is
// left out of search, and a refused replacement changes nothing. It takes
// no session structure: one an import kept with the document is marked
// edited in the same write and is not trusted again until an import writes
// the document (import_documents.go).
func (s *Server) replaceDocument(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	var body struct {
		Title  string  `json:"title"`
		Text   string  `json:"text"`
		Digest *string `json:"digest"`
	}
	if !decode(w, r, &body) {
		return
	}
	if body.Digest == nil {
		s.problem(w, fmt.Errorf("%w: digest is required: the digest the document was last read with, or \"\" for a document that has none", knowledge.ErrInvalid))
		return
	}
	src, err := s.sourceSnapshot(who, r)
	if err != nil {
		s.problem(w, err)
		return
	}
	if src.Lifecycle != nil && (src.Lifecycle.Provider != "manual" || src.Lifecycle.Mode != knowledge.Indexed) {
		s.problem(w, fmt.Errorf("%w: managed copies are changed by Refresh Copy", knowledge.ErrInvalid))
		return
	}
	doc, err := s.P.Knowledge.ReplaceForScopeBy(who.Tenant, r.PathValue("name"), r.PathValue("id"), body.Title, body.Text, *body.Digest, who.Subject, time.Now(), sourceConfigOf(src))
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, doc)
}

func (s *Server) excludeDocument(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	var body struct {
		Excluded bool `json:"excluded"`
	}
	if !decode(w, r, &body) {
		return
	}
	src, scopeErr := s.sourceSnapshot(who, r)
	if scopeErr != nil {
		s.problem(w, scopeErr)
		return
	}
	doc, err := s.P.Knowledge.SetExcludedForScope(who.Tenant, r.PathValue("name"), r.PathValue("id"), body.Excluded, time.Now(), sourceConfigOf(src))
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, doc)
}

func (s *Server) saveVariant(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	var body struct {
		Name string `json:"name"`
	}
	if !decode(w, r, &body) {
		return
	}
	src, scopeErr := s.sourceSnapshot(who, r)
	if scopeErr != nil {
		s.problem(w, scopeErr)
		return
	}
	v, err := s.P.Knowledge.SaveVariantForScope(who.Tenant, r.PathValue("name"), body.Name, time.Now(), sourceConfigOf(src))
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusCreated, v)
}

func (s *Server) deleteVariant(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	src, scopeErr := s.sourceSnapshot(who, r)
	if scopeErr != nil {
		s.problem(w, scopeErr)
		return
	}
	if err := s.P.Knowledge.DeleteVariantForScope(who.Tenant, r.PathValue("name"), r.PathValue("variant"), sourceConfigOf(src)); err != nil {
		s.problem(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) searchKnowledge(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	q := r.URL.Query()
	var names []string
	if raw := q.Get("source"); raw != "" {
		names = strings.Split(raw, ",")
	}
	result, err := s.P.SearchSourcesDetailed(r.Context(), who, names, q.Get("q"), q.Get("variant"))
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, result)
}

// suiteView is a suite with its most recent runs, newest first. Results are
// left off all but the latest, so listing suites stays small.
type suiteView struct {
	evals.Suite
	Runs []evals.Run `json:"runs"`
	// CreatedByName is what the person who last saved the suite is called:
	// the person its schedule acts for.
	CreatedByName string `json:"created_by_name,omitempty"`
	// NextRunAt is when the schedule next starts the suite; absent when it
	// has no schedule.
	NextRunAt time.Time `json:"next_run_at,omitzero"`
	// ScheduleBusy is true while a run of a scheduled suite is going: the
	// schedule starts the next one after it ends.
	ScheduleBusy bool `json:"schedule_busy,omitempty"`
}

func (s *Server) listSuites(w http.ResponseWriter, _ *http.Request, who auth.Principal) {
	out := []suiteView{}
	seer := s.P.Seer(who)
	names := s.P.Names(who.Tenant)
	suites, err := s.P.Evals.List(who.Tenant)
	if err != nil {
		s.problem(w, err)
		return
	}
	for _, suite := range suites {
		if !seer.Suite(suite) {
			continue
		}
		runs, schedule, err := s.P.EvalSuiteListing(who, suite)
		if errors.Is(err, evals.ErrNotFound) {
			// Deleted since the list was read: it is gone, not a failure.
			continue
		}
		if err != nil {
			s.problem(w, err)
			return
		}
		if len(runs) > 20 {
			runs = runs[:20]
		}
		for i := range runs {
			if i > 0 {
				runs[i].Results = []evals.Result{}
			}
		}
		view := suiteView{Suite: s.P.EvalSuiteView(suite), Runs: orEmpty(runs), CreatedByName: names.Of(suite.CreatedBy)}
		if schedule.Scheduled {
			view.NextRunAt, view.ScheduleBusy = schedule.Next, schedule.Busy
		}
		out = append(out, view)
	}
	ok(w, http.StatusOK, map[string]any{"suites": out})
}

func (s *Server) putSuite(replace bool) handler {
	return func(w http.ResponseWriter, r *http.Request, who auth.Principal) {
		// A suite that is not there is said so before the body is read, as
		// one the caller may not see is.
		if replace {
			if _, err := s.P.Evals.Get(who.Tenant, r.PathValue("name")); err != nil {
				s.problem(w, err)
				return
			}
		}
		var suite evals.Suite
		if !decode(w, r, &suite) {
			return
		}
		if replace && suite.Name != r.PathValue("name") {
			fail(w, http.StatusBadRequest, "the suite's name must match the suite being changed")
			return
		}
		// What a suite tests must exist in the caller's tenant now.
		var err error
		switch suite.Target {
		case evals.Agent:
			if !s.P.Seer(who).Agent(suite.Subject) {
				notFound(w)
				return
			}
			if err = s.P.MayTry(who, suite.Subject); err == nil {
				_, err = s.P.Catalog().Get(r.Context(), who.Tenant, suite.Subject, 0)
			}
		case evals.Knowledge:
			if !s.P.SourceVisible(who, suite.Subject) {
				s.problem(w, knowledge.ErrNotFound)
				return
			}
			_, err = s.P.Knowledge.Documents(who.Tenant, suite.Subject)
		case evals.Corpus:
			if !s.P.CorpusReadable(who, suite.Subject) {
				s.problem(w, corpora.ErrNotFound)
				return
			}
		}
		if err != nil {
			s.problem(w, err)
			return
		}
		suite, err = s.P.MergeEvalSuiteReplay(who, suite, replace)
		if err != nil {
			s.problem(w, err)
			return
		}
		suite.CreatedBy, suite.UpdatedAt = who.Subject, time.Now()
		if err := s.P.Evals.Put(who.Tenant, suite, replace); err != nil {
			s.problem(w, err)
			return
		}
		status := http.StatusCreated
		if replace {
			status = http.StatusOK
		}
		ok(w, status, s.P.EvalSuiteView(suite))
	}
}

func (s *Server) deleteSuite(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	if err := s.P.Evals.Delete(who.Tenant, r.PathValue("name")); err != nil {
		s.problem(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// runSuite starts a suite's cases. An agent's are filed where it lives, so a
// project agent's take a member of its home (Platform.MayTry).
func (s *Server) runSuite(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	if suite, err := s.P.Evals.Get(who.Tenant, r.PathValue("name")); err == nil && suite.Target == evals.Agent {
		if err := s.P.MayTry(who, suite.Subject); err != nil {
			s.problem(w, err)
			return
		}
	}
	run, err := s.P.StartEval(r.Context(), who.Tenant, r.PathValue("name"), who.Subject)
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusAccepted, run)
}

func (s *Server) suiteRuns(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	runs, err := s.P.EvalRunsView(who, r.PathValue("name"))
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, map[string]any{"runs": orEmpty(runs)})
}

func (s *Server) seenSource(next func(http.ResponseWriter, *http.Request, auth.Principal)) func(http.ResponseWriter, *http.Request, auth.Principal) {
	return func(w http.ResponseWriter, r *http.Request, who auth.Principal) {
		source, err := s.P.SourceAs(who, r.PathValue("name"))
		if err != nil {
			s.problem(w, err)
			return
		}
		r = r.WithContext(context.WithValue(r.Context(), sourceSnapshotKey{}, sourceReadSnapshot{Tenant: who.Tenant, Source: source}))

		next(w, r, who)
	}
}
func (s *Server) configureSource(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	var body knowledge.SourceConfig
	if !decode(w, r, &body) {
		return
	}
	src, err := s.P.ConfigureSource(who, r.PathValue("name"), body)
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, platform.ShownSource(src))
}
func (s *Server) connectSource(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	var body struct {
		Ref   string `json:"ref"`
		OAuth string `json:"oauth"`
	}
	if !decode(w, r, &body) {
		return
	}
	var connectErr error
	if body.OAuth != "" {
		if body.Ref != "" {
			s.problem(w, knowledge.ErrInvalid)
			return
		}
		connectErr = s.P.ConnectSourceOAuth(who, r.PathValue("name"), body.OAuth)
	} else {
		connectErr = s.P.ConnectSource(who, r.PathValue("name"), body.Ref)
	}
	if connectErr != nil {
		s.problem(w, connectErr)
		return
	}
	src, err := s.P.SourceAs(who, r.PathValue("name"))
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, platform.ShownSource(src))
}

func (s *Server) syncSource(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	src, err := s.P.SyncSource(r.Context(), who, r.PathValue("name"))
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, platform.ShownSource(src))
}

func (s *Server) sourceDependencies(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	out, err := s.P.SourceDependenciesAs(r.Context(), who, r.PathValue("name"))
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, out)
}

func sourceConfigOf(src knowledge.Source) *knowledge.SourceConfig {
	if src.Lifecycle == nil {
		return nil
	}
	cfg := src.Lifecycle.SourceConfig
	return &cfg
}

// seenTriage is an alert whose triage names only the related alerts sees
// reports the reader may read.
func seenTriage(a alerts.Alert, sees func(id string) bool) alerts.Alert {
	if a.Triage == nil || len(a.Triage.Related) == 0 {
		return a
	}
	t := *a.Triage
	t.Related = slices.DeleteFunc(slices.Clone(t.Related), func(r alerts.TriageRef) bool { return !sees(r.ID) })
	a.Triage = &t
	return a
}

// seesAlert reports, alert by alert, whether who may read it.
func (s *Server) seesAlert(who auth.Principal) func(id string) bool {
	seer := s.P.Seer(who)
	return func(id string) bool {
		a, err := s.P.Alerts.Alert(who.Tenant, id)
		return err == nil && !suggestionHidden(a, who) && seer.Alert(a)
	}
}

func viewAlert(names platform.Names, a alerts.Alert) alertView {
	return alertView{Alert: names.Alert(a), AckedByName: names.Of(a.AckedBy)}
}
