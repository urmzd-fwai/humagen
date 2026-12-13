package httpapi

import (
	"net/http"
	"path"

	"github.com/urmzd/humagen/internal/platform"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/drive"
)

func (s *Server) workspaceFileRoutes(mux *routes) {
	mux.HandleFunc("GET /api/v1/sessions/{id}/sandboxes", s.authed(auth.RunsRead, s.seenThread(s.sandboxes)))
	mux.HandleFunc("POST /api/v1/sessions/{id}/sandboxes/commands", s.authed(auth.RunsWrite, s.seenThread(s.runPersonCommand)))
	mux.HandleFunc("GET /api/v1/sessions/{id}/memory-use", s.authed(auth.RunsRead, s.seenThread(s.conversationMemory)))
	mux.HandleFunc("GET /api/v1/sessions/{id}/files", s.authed(auth.RunsRead, s.seenThread(s.workspaceFiles)))
	mux.HandleFunc("GET /api/v1/sessions/{id}/files/content", s.authed(auth.RunsRead, s.seenThread(s.workspaceFile)))
	mux.HandleFunc("GET /api/v1/sessions/{id}/files/raw", s.authed(auth.RunsRead, s.seenThread(s.workspaceFileBytes)))
	mux.HandleFunc("GET /api/v1/sessions/{id}/files/conflict", s.authed(auth.RunsRead, s.seenThread(s.workspaceConflictBytes)))
	mux.HandleFunc("GET /api/v1/sessions/{id}/files/history", s.authed(auth.RunsRead, s.seenThread(s.workspaceHistory)))
	mux.HandleFunc("POST /api/v1/sessions/{id}/files/restore", s.authed(auth.RunsWrite, s.seenThread(s.restoreWorkspaceFile)))
	mux.HandleFunc("PUT /api/v1/sessions/{id}/files/content", s.authed(auth.RunsWrite, s.seenThread(s.writeWorkspaceFile)))
	mux.HandleFunc("DELETE /api/v1/sessions/{id}/files/content", s.authed(auth.RunsWrite, s.seenThread(s.deleteWorkspaceFile)))
	mux.HandleFunc("POST /api/v1/sessions/{id}/files/publish", s.authed(auth.ArtifactsWrite, s.seenThread(s.publishWorkspaceFile)))
	mux.HandleFunc("POST /api/v1/sessions/{id}/artifacts", s.authed(auth.ArtifactsWrite, s.seenThread(s.saveArtifact)))
}

func (s *Server) sandboxes(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	out, err := s.P.Sandboxes(r.Context(), who, r.PathValue("id"))
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, out)
}

// runPersonCommand runs one command a person typed, in the conversation's
// sandbox, and answers when it has ended.
func (s *Server) runPersonCommand(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	if !s.workspaceFileThread(w, r, who) {
		return
	}
	var in platform.PersonCommand
	if !decode(w, r, &in) {
		return
	}
	out, err := s.P.RunPersonCommand(r.Context(), who, r.PathValue("id"), in)
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, out)
}

func (s *Server) conversationMemory(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	out, err := s.P.ConversationMemories(r.Context(), who, r.PathValue("id"))
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, out)
}

func (s *Server) workspaceFiles(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	out, err := s.P.WorkspaceFiles(r.Context(), who, r.PathValue("id"))
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, out)
}

func (s *Server) workspaceFile(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	out, err := s.P.WorkspaceFile(r.Context(), who, r.PathValue("id"), r.URL.Query().Get("path"))
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, out)
}

func (s *Server) workspaceHistory(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	before, okBefore := queryInt(r, "before")
	limit, okLimit := queryInt(r, "limit")
	if !okBefore || !okLimit || before < 0 || limit < 0 || limit > drive.MaxPage {
		fail(w, http.StatusBadRequest, "before is a version and limit is at most 100")
		return
	}
	out, err := s.P.WorkspaceHistory(r.Context(), who, r.PathValue("id"), r.URL.Query().Get("path"), before, int(limit))
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, out)
}

func (s *Server) restoreWorkspaceFile(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	if !s.workspaceFileThread(w, r, who) {
		return
	}
	var in drive.WorkingRestore
	if !decode(w, r, &in) {
		return
	}
	if err := s.P.RestoreWorkspaceFile(r.Context(), who, r.PathValue("id"), in); err != nil {
		s.problem(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// workspaceFileBytes serves a working file as it is kept, text or not, under
// the rules a published file is served by: a download unless an inert type
// is asked for inline, and never in a form a browser would run.
func (s *Server) workspaceFileBytes(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	file, err := s.P.WorkspaceFileBytes(r.Context(), who, r.PathValue("id"), r.URL.Query().Get("path"))
	if err != nil {
		s.problem(w, err)
		return
	}
	serveBytes(w, path.Base(file.Path), file.Mime, file.Revision, file.Data, r.URL.Query().Get("inline") == "1")
}

func (s *Server) workspaceConflictBytes(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	q := r.URL.Query()
	file, err := s.P.WorkspaceConflictBytes(r.Context(), who, r.PathValue("id"), q.Get("run"), q.Get("conflict"), q.Get("path"))
	if err != nil {
		s.problem(w, err)
		return
	}
	serveBytes(w, path.Base(file.Path), file.Mime, file.Revision, file.Data, false)
}

func (s *Server) writeWorkspaceFile(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	if !s.workspaceFileThread(w, r, who) {
		return
	}
	var in platform.WorkspaceFileWrite
	if !decode(w, r, &in) {
		return
	}
	out, err := s.P.WriteWorkspaceFile(r.Context(), who, r.PathValue("id"), in)
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, out)
}

func (s *Server) deleteWorkspaceFile(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	if !s.workspaceFileThread(w, r, who) {
		return
	}
	if err := s.P.DeleteWorkspaceFile(r.Context(), who, r.PathValue("id"), r.URL.Query().Get("path"), r.URL.Query().Get("revision")); err != nil {
		s.problem(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) publishWorkspaceFile(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	if !s.workspaceFileThread(w, r, who) {
		return
	}
	var in platform.WorkspaceFilePublish
	if !decode(w, r, &in) {
		return
	}
	out, err := s.P.PublishWorkspaceFile(r.Context(), who, r.PathValue("id"), in)
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusCreated, s.P.ShownArtifact(who.Tenant, out))
}

func (s *Server) saveArtifact(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	if !s.workspaceFileThread(w, r, who) {
		return
	}
	var in platform.ArtifactSave
	if !decode(w, r, &in) {
		return
	}
	out, err := s.P.SaveArtifact(r.Context(), who, r.PathValue("id"), in)
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusCreated, s.P.ShownArtifact(who.Tenant, out))
}

func (s *Server) workspaceFileThread(w http.ResponseWriter, r *http.Request, who auth.Principal) bool {
	th, err := s.P.ThreadRecord(who.Tenant, r.PathValue("id"))
	if err != nil || !s.P.Seer(who).Conversation(th.ID, th.Project) {
		notFound(w)
		return false
	}
	return true
}
