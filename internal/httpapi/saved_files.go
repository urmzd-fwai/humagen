package httpapi

import (
	"errors"
	"io"
	"net/http"
	"path"

	"github.com/urmzd/humagen/internal/platform"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/drive"
)

func (s *Server) savedFileRoutes(mux *routes) {
	mux.HandleFunc("GET /api/v1/files/raw", s.authed(auth.RunsRead, s.readSavedFile))
	mux.HandleFunc("PUT /api/v1/files/raw", s.authed(auth.RunsWrite, s.uploadSavedFile))
	mux.HandleFunc("POST /api/v1/files/copy", s.authed(auth.RunsWrite, s.copySavedFile))
	mux.HandleFunc("GET /api/v1/files/shares", s.authed(auth.RunsRead, s.listFileShares))
	mux.HandleFunc("POST /api/v1/files/shares", s.authed(auth.RunsWrite, s.shareSavedFile))
	mux.HandleFunc("GET /api/v1/files/shares/{id}/raw", s.authed(auth.RunsRead, s.readFileShare))
	mux.HandleFunc("DELETE /api/v1/files/shares/{id}", s.authed(auth.RunsWrite, s.revokeFileShare))
}

func (s *Server) readSavedFile(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	q := r.URL.Query()
	tree, err := s.P.SavedFilesTree(who, q.Get("scope"), q.Get("project"))
	if err != nil {
		s.driveProblem(w, err)
		return
	}
	version, valid := queryInt(r, "version")
	if !valid {
		fail(w, http.StatusBadRequest, "version must be a whole number")
		return
	}
	file, err := s.P.ReadSavedFile(r.Context(), who, tree, version, q.Get("file"))
	if err != nil {
		s.driveProblem(w, err)
		return
	}
	serveBytes(w, path.Base(file.Path), file.Mime, file.Revision, file.Data, q.Get("inline") == "1")
}

func (s *Server) uploadSavedFile(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	q := r.URL.Query()
	tree, err := s.P.SavedFilesTree(who, q.Get("scope"), q.Get("project"))
	if err != nil {
		s.driveProblem(w, err)
		return
	}
	base, valid := queryInt(r, "base_version")
	if !valid || !q.Has("base_version") {
		fail(w, http.StatusBadRequest, "base_version must be the version read")
		return
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		fail(w, http.StatusBadRequest, "could not read file within the upload limit")
		return
	}
	if _, err := s.P.SaveFile(r.Context(), who, tree, q.Get("file"), base, body, nil); err != nil {
		s.savedFilesProblem(w, err)
		return
	}
	s.viewMemoryTree(w, r, who, tree, 0)
}

type savedFileCopy struct {
	Scope       string                   `json:"scope"`
	Project     string                   `json:"project,omitempty"`
	File        string                   `json:"file"`
	BaseVersion int64                    `json:"base_version"`
	Source      platform.SavedFileSource `json:"source"`
}

func (s *Server) copySavedFile(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	var in savedFileCopy
	if !decode(w, r, &in) {
		return
	}
	tree, err := s.P.SavedFilesTree(who, in.Scope, in.Project)
	if err == nil {
		_, err = s.P.SaveFile(r.Context(), who, tree, in.File, in.BaseVersion, nil, &in.Source)
	}
	if err != nil {
		s.savedFilesProblem(w, err)
		return
	}
	s.viewMemoryTree(w, r, who, tree, 0)
}

func (s *Server) listFileShares(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	q := r.URL.Query()
	shares, next, err := s.P.FileShares(r.Context(), who, q.Get("outgoing") == "1", q.Get("after"))
	if err != nil {
		s.driveProblem(w, err)
		return
	}
	ok(w, http.StatusOK, map[string]any{"shares": shares, "next": next})
}

func (s *Server) shareSavedFile(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	var in struct {
		Recipient string `json:"recipient"`
		File      string `json:"file"`
		Version   int64  `json:"version"`
	}
	if !decode(w, r, &in) {
		return
	}
	share, err := s.P.ShareSavedFile(r.Context(), who, in.Recipient, in.File, in.Version)
	if err != nil {
		s.driveProblem(w, err)
		return
	}
	ok(w, http.StatusCreated, share)
}

func (s *Server) readFileShare(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	file, err := s.P.OpenFileShare(r.Context(), who, r.PathValue("id"))
	if err != nil {
		s.driveProblem(w, err)
		return
	}
	serveBytes(w, path.Base(file.Path), file.Mime, file.Revision, file.Data, r.URL.Query().Get("inline") == "1")
}

func (s *Server) revokeFileShare(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	if err := s.P.RevokeFileShare(r.Context(), who, r.PathValue("id")); err != nil {
		s.driveProblem(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) savedFilesProblem(w http.ResponseWriter, err error) {
	if errors.Is(err, drive.ErrInvalid) || errors.Is(err, drive.ErrNotFound) ||
		errors.Is(err, drive.ErrForbidden) || errors.Is(err, drive.ErrConflict) ||
		errors.Is(err, drive.ErrTooLarge) || errors.Is(err, drive.ErrRefused) {
		s.driveProblem(w, err)
		return
	}
	s.problem(w, err)
}
