package httpapi

import (
	"net/http"

	"github.com/urmzd/humagen/pkg/audit"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/memory"
)

// conversationMemoryRoutes are a session's own memory: what everyone
// answering in it is sent (internal/platform/conversation_memory.go). Each
// is behind seenSession, so a session the caller does not read is 404.
func (s *Server) conversationMemoryRoutes(mux *routes) {
	mux.HandleFunc("GET /api/v1/sessions/{id}/memory", s.authed(auth.RunsRead, s.seenSession(s.listConversationMemory)))
	mux.HandleFunc("POST /api/v1/sessions/{id}/memory", s.authed(auth.RunsWrite, s.seenSession(s.addConversationMemory)))
	mux.HandleFunc("POST /api/v1/sessions/{id}/memory/approve", s.authed(auth.RunsWrite, s.seenSession(s.approveConversationMemory)))
	mux.HandleFunc("DELETE /api/v1/sessions/{id}/memory/{note}", s.authed(auth.RunsWrite, s.seenSession(s.forgetConversationMemory)))
}

func (s *Server) listConversationMemory(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	v, err := s.P.ConversationNotes(who, r.PathValue("id"))
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, map[string]any{"notes": s.viewNotesAs(who, v.Notes), "can_write": v.CanWrite})
}

// conversationChange is the audit record of a change to a session's notes:
// filed under the project the session is in, naming the session, or as
// personal under the person whose own project it is.
func (s *Server) conversationChange(w http.ResponseWriter, r *http.Request, who auth.Principal, action, id, route string) (*audit.Change, bool) {
	th, err := s.P.SessionRecord(r.Context(), who, r.PathValue("id"))
	if err != nil {
		s.problem(w, err)
		return nil, false
	}
	change := &audit.Change{Action: action, Resource: "memory", ID: id, Scope: "project", Project: th.Project, Thread: th.ID, Route: route, Rule: string(auth.RunsWrite)}
	if pr, ok := s.P.Projects.Tree(who.Tenant).Get(th.Project); ok && pr.PersonalOwner != "" {
		change.Scope, change.Subject = "personal", pr.PersonalOwner
	}
	return change, true
}

func (s *Server) addConversationMemory(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	var body struct {
		Text string `json:"text"`
		memory.Details
	}
	if !decode(w, r, &body) {
		return
	}
	id := r.PathValue("id")
	change, found := s.conversationChange(w, r, who, "memory.remember", memory.ConversationOwner(id), "POST /api/sessions/{id}/memory")
	if !found {
		return
	}
	attempt, err := s.P.BeginAudit(who, *change)
	if err != nil {
		s.problem(w, err)
		return
	}
	note, err := s.P.RememberInConversation(who, id, body.Text, body.Details)
	if auditErr := attempt.Finish(err); auditErr != nil {
		s.P.LogAuditCompletionFailure(auditErr)
	}
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusCreated, s.viewNoteAs(who, note))
}

func (s *Server) approveConversationMemory(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	var body struct {
		IDs []string `json:"ids"`
	}
	if !decode(w, r, &body) {
		return
	}
	change, found := s.conversationChange(w, r, who, "memory.review", memory.ConversationOwner(r.PathValue("id")), "POST /api/sessions/{id}/memory/approve")
	if !found {
		return
	}
	attempt, err := s.P.BeginAudit(who, *change)
	if err != nil {
		s.problem(w, err)
		return
	}
	n, err := s.P.ApproveConversationNotes(who, r.PathValue("id"), body.IDs)
	if auditErr := attempt.Finish(err); auditErr != nil {
		s.P.LogAuditCompletionFailure(auditErr)
	}
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, map[string]int{"approved": n})
}

func (s *Server) forgetConversationMemory(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	note := r.PathValue("note")
	change, found := s.conversationChange(w, r, who, "memory.forget", note, "DELETE /api/sessions/{id}/memory/{note}")
	if !found {
		return
	}
	attempt, err := s.P.BeginAudit(who, *change)
	if err != nil {
		s.problem(w, err)
		return
	}
	err = s.P.ForgetConversationNote(who, r.PathValue("id"), note)
	if auditErr := attempt.Finish(err); auditErr != nil {
		s.P.LogAuditCompletionFailure(auditErr)
	}
	if err != nil {
		s.problem(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
