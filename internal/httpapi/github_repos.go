package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/urmzd/humagen/internal/platform"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/reposettings"
)

// A GitHub client's repositories each have settings of their own, kept in
// the workspace: automatic review, the agent that answers a mention naming
// none, instructions, and what is read before a run starts. Anyone who may
// read clients may read them; only someone who may change clients may change
// them. A repository the client does not cover, and a client of another
// workspace, are not found.
func (s *Server) githubRepoRoutes(mux *routes) {
	mux.HandleFunc("GET /api/v1/clients/{id}/repositories", s.authed(auth.ClientsRead, s.listGitHubRepositories))
	mux.HandleFunc("GET /api/v1/clients/{id}/repositories/{owner}/{repo}", s.authed(auth.ClientsRead, s.getGitHubRepository))
	mux.HandleFunc("GET /api/v1/clients/{id}/repositories/{owner}/{repo}/context", s.authed(auth.ClientsRead, s.getGitHubRepositoryContext))
	mux.HandleFunc("POST /api/v1/clients/{id}/repositories/{owner}/{repo}/skill-imports", s.authed(auth.ProjectsWrite, s.importGitHubRepositorySkill))
	mux.HandleFunc("PUT /api/v1/clients/{id}/repositories/{owner}/{repo}", s.authed(auth.ClientsWrite, s.putGitHubRepository))
	mux.HandleFunc("DELETE /api/v1/clients/{id}/repositories/{owner}/{repo}", s.authed(auth.ClientsWrite, s.deleteGitHubRepository))
}

// githubRepoBody is a repository's settings as a caller writes them, with
// the version they read: 0 while it follows its client.
type githubRepoBody struct {
	AutoReview        *reposettings.AutoReview `json:"auto_review"`
	Agent             string                   `json:"agent"`
	Instructions      string                   `json:"instructions"`
	Reads             []string                 `json:"reads"`
	CrossSurfaceReads *bool                    `json:"cross_surface_reads"`
	// RepoContext left out keeps what was set; null removes it.
	RepoContext json.RawMessage `json:"repo_context"`
	// Approve left out keeps what was set; "" removes it.
	Approve *string `json:"approve"`
	Version int64   `json:"version"`
}

func repoPath(r *http.Request) string { return r.PathValue("owner") + "/" + r.PathValue("repo") }

func (s *Server) listGitHubRepositories(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	out, err := s.P.GitHubRepositories(r.Context(), who.Tenant, r.PathValue("id"))
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, out)
}

func (s *Server) getGitHubRepository(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	out, err := s.P.GitHubRepository(r.Context(), who.Tenant, r.PathValue("id"), repoPath(r))
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, out)
}

func (s *Server) getGitHubRepositoryContext(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	out, err := s.P.GitHubRepositoryContext(r.Context(), who.Tenant, r.PathValue("id"), repoPath(r))
	if errors.Is(err, platform.ErrRepositoryGuidanceUnavailable) {
		fail(w, http.StatusServiceUnavailable, platform.ErrRepositoryGuidanceUnavailable.Error())
		return
	}
	if err != nil {
		s.problem(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	ok(w, http.StatusOK, out)
}

// repositorySkillImport is a skill import as a caller sends it: the skill's
// name and what was previewed. The legacy route names the skill in its path
// and its body names none.
type repositorySkillImport struct {
	Name string `json:"name,omitempty"`
	platform.RepositorySkillImport
}

func (s *Server) importGitHubRepositorySkill(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	var in repositorySkillImport
	if !decode(w, r, &in) {
		return
	}
	name := in.Name
	if inPath := r.PathValue("name"); inPath != "" {
		// The legacy route names the skill in its path, and refuses a body
		// that names one as it always did: a field it does not know.
		if in.Name != "" {
			failCode(w, http.StatusBadRequest, codeInvalidJSON, "request body is not the expected JSON")
			return
		}
		name = inPath
	}
	row, err := s.P.ImportGitHubRepositorySkill(r.Context(), who, r.PathValue("id"), repoPath(r), name, in.RepositorySkillImport)
	if errors.Is(err, platform.ErrRepositoryGuidanceUnavailable) {
		fail(w, http.StatusServiceUnavailable, platform.ErrRepositoryGuidanceUnavailable.Error())
		return
	}
	if err != nil {
		s.problem(w, err)
		return
	}
	view := s.skillView(who, row)
	view.Files = nil
	ok(w, http.StatusCreated, view)
}

func (s *Server) putGitHubRepository(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	var body githubRepoBody
	if !decode(w, r, &body) {
		return
	}
	in := reposettings.Settings{AutoReview: body.AutoReview, Agent: body.Agent, Instructions: body.Instructions, Reads: body.Reads, CrossSurfaceReads: body.CrossSurfaceReads}
	if body.RepoContext != nil {
		dec := json.NewDecoder(bytes.NewReader(body.RepoContext))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&in.RepoContext); err != nil {
			fail(w, http.StatusBadRequest, "repo_context must contain repository guidance settings or null")
			return
		}
		in.ClearRepoContext = in.RepoContext == nil
	}
	if body.Approve != nil {
		in.Approve, in.ClearApprove = *body.Approve, *body.Approve == ""
	}
	out, err := s.P.SetGitHubRepository(r.Context(), who, r.PathValue("id"), repoPath(r), in, body.Version)
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, out)
}

// deleteGitHubRepository returns a repository to its client's defaults. The
// version read is given as ?version=.
func (s *Server) deleteGitHubRepository(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	// Another workspace's client, or a repository it does not cover, is not
	// found before the version is read.
	if _, err := s.P.GitHubRepository(r.Context(), who.Tenant, r.PathValue("id"), repoPath(r)); err != nil {
		s.problem(w, err)
		return
	}
	version, err := strconv.ParseInt(r.URL.Query().Get("version"), 10, 64)
	if err != nil || version <= 0 {
		fail(w, http.StatusBadRequest, "name the version of the settings you read as ?version=")
		return
	}
	out, err := s.P.ResetGitHubRepository(r.Context(), who, r.PathValue("id"), repoPath(r), version)
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, out)
}
